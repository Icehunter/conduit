package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/app"
	"github.com/icehunter/conduit/internal/auth"
	"github.com/icehunter/conduit/internal/compact"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/instructions"
	"github.com/icehunter/conduit/internal/lsp"
	"github.com/icehunter/conduit/internal/memdir"
	internalmodel "github.com/icehunter/conduit/internal/model"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/plugins"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/session"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/team"
	"github.com/icehunter/conduit/internal/tool"
	"github.com/icehunter/conduit/internal/tools/agenttool"
	"github.com/icehunter/conduit/internal/tools/skilltool"
	"github.com/icehunter/conduit/internal/ttsr"
)

// RunRequest describes one asynchronous agent run for a session.
type RunRequest struct {
	state     *sessionState
	SessionID string
	Cwd       string
	Prompt    string
	Effort    string
	Plan      bool
	// MessageID is the id of the user message in the transcript — the value
	// POST /api/sessions/{id}/messages recorded and returned to the client
	// in its 202 before the run started.
	MessageID string
	// Ask answers the permission gate for the root loop; AskSubAgent
	// answers decisions bubbled up from sub-agents. Both block until the
	// client answers or ctx ends, exactly as the TUI's prompt blocks on its
	// reply channel.
	Ask         func(ctx context.Context, toolName, toolInput string) (allow, alwaysAllow bool)
	AskSubAgent func(ctx context.Context, label, toolName, toolInput string) agent.SubAgentPermVerdict
	// Alive reports whether the session still exists. When it flips to
	// false mid-run (the session was deleted), the runner stops persisting
	// so the deleted transcript is not resurrected.
	Alive func() bool
}

// Runner executes one prompt turn for a session, streaming contract events
// through emit. AgentRunner is the production implementation; tests inject
// a stub.
type Runner interface {
	Run(ctx context.Context, req RunRequest, emit func(Event)) error
}

// AgentRunner drives internal/agent for real: it builds (once per session)
// and reuses the same agent runtime the headless paths use — an API client
// from the configured role provider or the OAuth account, a tool registry
// from internal/app, a permission gate from the merged settings, and the
// session transcript for persistence.
//
// v1 scope notes, divergences from the full REPL wiring:
//   - MCP servers require explicit, per-project desktop opt-in.
//   - No background-job notification wiring (bgjobs): background Bash jobs
//     still run, but their completion notices are not injected into an idle
//     session.
//   - Compaction provider annotation (the TUI's annotateTurnProvider) is
//     not applied to persisted history.
type AgentRunner struct {
	wireVersion   string
	streamTimeout time.Duration
	credentials   secure.Storage

	mu    sync.Mutex
	loops map[string]*agentLoopEntry
}

type turnPolicy struct {
	allow, deny, ask []string
	hooks            settings.HooksSettings
	trusted          bool
	mode             string
}

// agentLoopEntry is the per-session agent runtime, built on first use and
// reused across the session's runs. The server serializes runs per session
// (POST messages 409s while one is in flight), so entry fields are only
// mutated by one run at a time.
type agentLoopEntry struct {
	coding   *app.CodingOptions
	chain    []settings.ActiveProviderSettings
	policy   *turnPolicy
	review   *editReview
	gate     *permissions.Gate
	reg      *tool.Registry
	builtins []tool.Tool
	lp       *agent.Loop
	sess     *session.Session
	path     string
	model    string // model the entry runs (settings-resolved or session-restored)
	provider string // exact registry key, for sessions sharing model names
	family   string // provider family of that model, for session.SetModel
	// modelKey is the last "model@family" key recorded to the session.
	modelKey string
	window   int
}

// applyTurnMode may only restrict the project's configured mode. The loop
// and gate are shared across turns, but the session serializes their use.
func (e *agentLoopEntry) applyTurnMode(plan bool) func() {
	base := e.gate.Mode()
	if plan {
		limited := e.gate.Clone()
		limited.SetMode(permissions.ModePlan)
		e.gate.SetMode(limited.Mode())
	}
	var text string
	switch e.gate.Mode() {
	case permissions.ModePlan:
		// Explicit Plan turns may enable interactive exit after tool filtering.
		rules, _, _ := strings.Cut(agent.PlanModeDirective, "When you have a complete plan ready")
		text = rules + "Present the plan in this chat and wait for the next prompt."
	case permissions.ModeCouncil:
		text = "# Council Mode Active\n\nStay read-only. Present a concise proposal in this chat. Do not execute tools or delegate."
	default:
		return func() {}
	}
	overlay, directive := e.lp.SystemOverlay(), e.lp.ModeDirective()
	block := api.SystemBlock{Type: "text", Text: text}
	e.lp.SetSystemOverlay(append(overlay, block))
	e.lp.SetModeDirective([]api.SystemBlock{block})
	return func() {
		e.gate.SetMode(base)
		e.lp.SetSystemOverlay(overlay)
		e.lp.SetModeDirective(directive)
	}
}

// Run executes one prompt turn. The user message is already on disk (the
// server recorded it before acknowledging); Run loads the transcript, runs
// the loop with the contract event mapper attached, persists the returned
// history — including partial history on failure or cancellation, mirroring
// the TUI — and returns the loop's error for the server to report.
func (r *AgentRunner) Run(ctx context.Context, req RunRequest, emit func(Event)) error {
	entry, err := r.entryFor(ctx, req)
	if err != nil {
		return err
	}
	sess, lp := entry.sess, entry.lp
	baseMode := entry.gate.Mode()
	restoreStyle := applyDesktopStyle(entry, req.Cwd)
	defer restoreStyle()
	restoreMode := entry.applyTurnMode(req.Plan)
	defer restoreMode()
	now := time.Now().UnixMilli()
	progress := runProgress{RunID: req.MessageID, Started: now, Updated: now, Phase: "Waiting for model", Model: entry.model, Window: internalmodel.ResolveContextWindow(entry.window, entry.model), Mode: string(entry.gate.Mode())}
	emit(progress.event())
	if instructions, ok := compactCommand(req.Prompt); ok {
		return manualCompact(ctx, entry, req, instructions, progress, emit)
	}
	if question, ok := strings.CutPrefix(strings.TrimSpace(req.Prompt), "/council "); ok {
		return r.runCouncil(ctx, req, entry, strings.TrimSpace(question), progress, emit)
	}
	closeTools, err := entry.prepareTools(ctx, req.Cwd, emit, req)
	if err != nil {
		return fmt.Errorf("server: desktop tools: %w", err)
	}
	defer closeTools()
	if req.Plan && (baseMode == permissions.ModeDefault || baseMode == "") {
		enablePlanDecision(entry)
		defer entry.gate.SetInteractivePlanExit(false)
	} else {
		entry.reg.Unregister("ExitPlanMode")
	}
	if entry.review != nil {
		entry.review.start(ctx, emit)
		defer entry.review.reset()
	}

	// The user message is already on disk: the server recorded it (with
	// req.MessageID as its id) before acknowledging the 202. Load the
	// transcript as the run's starting history.
	history, err := session.LoadMessages(entry.path)
	if err != nil {
		return fmt.Errorf("server: load transcript %s: %w", entry.path, err)
	}
	messages := history
	// persisted counts the transcript messages already on disk (the TUI's
	// persistedCount, tracked per run); it advances as messages are appended
	// and as compaction blocks are written.
	persisted := len(history)

	// The loop is cached. Reset both the level and budget on each turn so
	// an omitted override inherits the launch environment, not the last prompt.
	lp.SetEffort(req.Effort)
	if req.Effort == "" {
		lp.SetThinkingBudget(envThinkingBudget())
	}
	lp.SetSessionID(req.SessionID)
	lp.SetTranscriptPath(func() string { return entry.path })
	lp.SetAskPermission(req.Ask)
	lp.SetAskSubAgentPermission(req.AskSubAgent)
	if entry.coding != nil {
		rt, err := entry.startCoding(ctx)
		if err != nil {
			return err
		}
		defer func() {
			entry.reg.Unregister("CodingTask")
			lp.SetCompletion(nil)
			lp.SetResolveRole(nil)
			if err := rt.Close(); err != nil {
				emit(Event{Type: EventError, Message: "Could not close verified coding storage"})
			}
		}()
	}

	mapper := newEventMapper(req.SessionID)
	activeTools := make(map[string]string)
	var eventMu sync.Mutex
	handler := func(ev agent.LoopEvent) {
		eventMu.Lock()
		defer eventMu.Unlock()
		if ev.Type == agent.EventProviderFailover {
			for _, p := range entry.chain {
				if settings.ProviderKey(p) == ev.FailoverProvider {
					progress.Model = p.Model
					progress.Window = internalmodel.ResolveContextWindow(p.ContextWindow, p.Model)
					break
				}
			}
		}
		if ev.Type == agent.EventUsage && (req.Alive == nil || req.Alive()) {
			// CLI cost entries can mix cumulative totals and child usage. Keep separate
			// per-call desktop samples so a restart never double-counts either source.
			sample := session.CostSnapshot{InputTokens: ev.Usage.PromptInputTokens(), OutputTokens: ev.Usage.OutputTokens, CostUSD: api.CostUSDForModel(progress.Model, ev.Usage)}
			raw, err := json.Marshal(sample)
			if err != nil || sess.Append(session.Entry{Type: "desktop_usage", Message: raw}) != nil {
				emit(Event{Type: EventError, Message: "Could not record desktop usage."})
			}
		}
		if progress.observe(ev, time.Now(), activeTools) {
			emit(progress.event())
		}
		if ev.Type == agent.EventCompacted && len(ev.History) > 0 {
			if err := persistCompaction(sess, ev, &persisted); err != nil {
				emit(Event{Type: EventError, Message: err.Error()})
			}
		}
		for _, e := range mapper.mapEvent(ev) {
			emit(e)
		}
	}

	limit := r.streamTimeout
	if limit <= 0 {
		limit = 90 * time.Second
	}
	turnCtx, cancel := api.WithStreamProgressTimeout(ctx, limit)
	defer cancel()
	// Ending the team cancels its own context. Only the parent turn's cause
	// indicates an interrupted user request.
	newHist, runErr := func() ([]api.Message, error) {
		teamCtx, finishTeam := entry.orchestrate(turnCtx, req)
		defer finishTeam()
		return lp.RunPrompt(teamCtx, agent.UserPrompt{Raw: req.Prompt, Text: req.Prompt, Typed: true}, messages, handler)
	}()
	if runErr == nil && entry.review != nil && entry.coding == nil {
		entry.review.finish()
	}
	if cause := context.Cause(turnCtx); cause != nil {
		runErr = cause
	}
	// Close any message the loop left open before the server emits its
	// terminal events.
	for _, e := range mapper.finish() {
		emit(e)
	}

	if req.Alive == nil || req.Alive() {
		for i := persisted; i < len(newHist); i++ {
			if req.Alive != nil && !req.Alive() {
				break
			}
			if err := sess.AppendMessage(newHist[i]); err != nil {
				return fmt.Errorf("server: persist message %d: %w", i, err)
			}
		}
		entry.recordModel(sess)
	}
	return runErr
}

// recordModel writes the model in use to the session when it changed, so
// /resume can switch back to it (mirrors the TUI's persistNewMessages tail).
func (e *agentLoopEntry) recordModel(sess *session.Session) {
	if e.model == "" {
		return
	}
	key := e.model + "@" + e.family
	if key == e.modelKey {
		return
	}
	if err := sess.Append(session.Entry{Type: "session_settings", SessionModel: e.model, SessionProvider: e.family, Provider: e.provider}); err == nil {
		e.modelKey = key
	}
}

// resolveProvider binds the recorded model to a transport. A removed
// provider must never silently redirect a conversation to a different account.
func resolveProvider(merged *settings.Merged, details session.Details) (string, error) {
	if details.Provider != "" {
		p, ok := merged.Providers[details.Provider]
		if !ok || (p.Model != "" && p.Model != details.Model) || (details.Family != "" && details.Family != providerFamilyOf(p.Kind)) {
			return "", fmt.Errorf("session provider %q is no longer configured for %q", details.Provider, details.Model)
		}
		return details.Provider, nil
	}
	ref := merged.Roles[settings.RoleDefault]
	preferred, configured := merged.ProviderForRole(settings.RoleDefault)
	if !configured {
		ref = ""
	}
	if details.Model == "" {
		return ref, nil
	}
	// TUI sessions predate registry keys. Prefer the configured default if
	// it matches; otherwise accept a unique matching provider.
	matches := func(p settings.ActiveProviderSettings) bool {
		return p.Kind != settings.ProviderKindMCP && p.Model == details.Model && (details.Family == "" || details.Family == providerFamilyOf(p.Kind))
	}
	if configured && matches(*preferred) {
		return ref, nil
	}
	var found string
	for key, p := range merged.Providers {
		if matches(p) {
			if found != "" {
				return "", fmt.Errorf("multiple providers for session model %q", details.Model)
			}
			found = key
		}
	}
	if found != "" {
		return found, nil
	}
	family := providerFamilyAnthropic
	if configured {
		family = providerFamilyOf(preferred.Kind)
	}
	if details.Family != "" && details.Family != family {
		return "", fmt.Errorf("no provider for session model %q", details.Model)
	}
	return ref, nil
}

// desktopRoleProvider distinguishes a missing assignment (inherit) from an
// inaccessible one (stop). Expand generated login entries like the picker.
func desktopRoleProvider(cwd, role string) (*settings.ActiveProviderSettings, error) {
	cfg, err := settings.Load(cwd)
	if err != nil {
		return nil, fmt.Errorf("load desktop role settings: %w", err)
	}
	if err := expandDesktopProviders(cfg); err != nil {
		return nil, fmt.Errorf("load desktop role providers: %w", err)
	}
	if cfg.RolePools[role] != "" {
		return nil, fmt.Errorf("streaming role %q cannot use a provider pool", role)
	}
	if cfg.Roles[role] == "" {
		return nil, nil
	}
	p, ok := cfg.ProviderForRole(role)
	if !ok || p == nil || p.Model == "" {
		return nil, fmt.Errorf("configured provider for role %q is unavailable", role)
	}
	return p, nil
}

func resolveDesktopRole(cwd, role, wire string, store secure.Storage, fallbackModel string, fallback *api.Client) (string, *api.Client, error) {
	p, err := desktopRoleProvider(cwd, role)
	if err != nil {
		return "", nil, err
	}
	if p == nil {
		return fallbackModel, fallback, nil
	}
	client, err := app.NewExecutionClient(*p, store, wire)
	if err != nil {
		return "", nil, fmt.Errorf("create client for desktop role %q: %w", role, err)
	}
	return p.Model, client, nil
}

// Desktop sessions pin an explicit provider and model. A default chain
// only applies when this chat actually starts at that chain's first member.
func desktopChain(cfg *settings.Merged, ref, model string) []settings.ActiveProviderSettings {
	keys := cfg.ProviderChains[settings.RoleDefault]
	if ref == "" || model == "" || len(keys) < 2 || keys[0] != ref || cfg.Roles[settings.RoleDefault] != ref {
		return nil
	}
	primary, ok := cfg.ProviderForRole(settings.RoleDefault)
	if !ok || primary.Model != model {
		return nil
	}
	chain, ok := cfg.ProviderChainForRole(settings.RoleDefault)
	if !ok || len(chain) < 2 || !reflect.DeepEqual(chain[0], *primary) {
		return nil
	}
	return chain
}

// Refresh on cached turns too. Preserve rotation cooldowns while the chain
// remains unchanged, and never carry project instructions across trust changes.
func (r *AgentRunner) refreshRuntime(e *agentLoopEntry, cfg *settings.Merged, cwd string, trusted bool) error {
	if e.lp == nil {
		return nil
	}
	var rules []ttsr.Rule
	if trusted {
		var err error
		rules, err = ttsr.Load(cwd)
		if err != nil {
			return fmt.Errorf("server: load project stopping rules: %w", err)
		}
	}
	e.lp.SetTTSRRules(rules)
	chain := desktopChain(cfg, e.provider, e.model)
	if !reflect.DeepEqual(chain, e.chain) {
		store := r.credentials
		if store == nil {
			store = secure.NewDefault()
		}
		e.chain = chain
		e.lp.SetProviderChain(settings.RoleDefault, func(string) []settings.ActiveProviderSettings { return chain }, func(p settings.ActiveProviderSettings) (*api.Client, error) {
			return app.NewExecutionClient(p, store, r.wireVersion)
		})
	}
	return nil
}

// entryFor returns the session's agent runtime, building it on first use.
// The server already serializes runs per session. Lock only the cache so
// credential, settings and plugin I/O cannot block unrelated sessions.
func (r *AgentRunner) entryFor(ctx context.Context, req RunRequest) (*agentLoopEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("server: start session: %w", err)
	}

	cwd := req.Cwd
	path := sessionPath(cwd, req.SessionID)
	sess := session.FromFile(path)

	policies, err := settings.LoadCodingPolicies(cwd)
	if err != nil {
		return nil, fmt.Errorf("server: load coding policy: %w", err)
	}
	merged, err := settings.Load(cwd)
	if err != nil {
		return nil, fmt.Errorf("server: load settings: %w", err)
	}

	if err := expandDesktopProviders(merged); err != nil {
		return nil, fmt.Errorf("server: load providers: %w", err)
	}
	trusted, _ := globalconfig.IsTrusted(cwd)
	guard, mainRef, err := desktopCodingGuard(ctx, cwd, trusted, merged, policies)
	if err != nil {
		return nil, err
	}
	policy := turnPolicy{merged.Allow, merged.Deny, merged.Ask, merged.Hooks, trusted, merged.DefaultMode}
	// A cached client can outlive its provider, including a generated
	// subscription model. Validate the exact key on every turn.
	r.mu.Lock()
	e := r.loops[req.SessionID]
	r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("server: load session: %w", err)
	}
	if e != nil {
		if err := e.checkCodingPolicy(policies, merged); err != nil {
			return nil, err
		}
		if e.provider != "" {
			if _, err := resolveProvider(merged, session.Details{Provider: e.provider, Model: e.model, Family: e.family}); err != nil {
				r.Forget(req.SessionID)
				return nil, fmt.Errorf("server: resolve provider: %w", err)
			}
		}
		if (e.coding != nil) == (guard != nil) && (e.policy == nil || reflect.DeepEqual(*e.policy, policy)) {
			if e.gate != nil {
				e.gate.SetMode(permissions.Mode(merged.DefaultMode))
			}
			if err := r.refreshRuntime(e, merged, cwd, trusted); err != nil {
				return nil, err
			}
			return e, nil
		}
		// Rebuild the gate and hook runners when project trust or rules change.
		r.Forget(req.SessionID)
	}
	details, err := session.ReadDetails(path)
	if err != nil {
		return nil, fmt.Errorf("server: read session settings: %w", err)
	}
	ref, err := resolveProvider(merged, details)
	if err != nil {
		return nil, fmt.Errorf("server: resolve provider: %w", err)
	}
	if guard != nil {
		if details.Model == "" && details.Provider == "" {
			ref = mainRef
		}
		if ref != mainRef || (details.Model != "" && details.Model != merged.Providers[mainRef].Model) {
			return nil, fmt.Errorf("verified coding requires selecting the configured main model")
		}
	}
	modelName := internalmodel.Resolve()
	if merged.Model != "" {
		modelName = merged.Model
	}
	providerFamily := providerFamilyAnthropic
	var client *api.Client
	store := r.credentials
	if store == nil {
		store = secure.NewDefault()
	}
	isOAuth := false
	if ref != "" {
		p := merged.Providers[ref]
		if details.Model != "" {
			p.Model = details.Model
		}
		client, err = app.NewExecutionClient(p, store, r.wireVersion)
		if err != nil {
			return nil, fmt.Errorf("server: execution client for provider %s: %w", ref, err)
		}
		modelName = p.Model
		providerFamily = providerFamilyOf(p.Kind)
		isOAuth = p.Kind == settings.ProviderKindClaudeSubscription
	} else {
		tok, authErr := app.LoadAuth(ctx)
		if authErr != nil {
			return nil, fmt.Errorf("server: load auth: %w", authErr)
		}
		client = app.NewAPIClient(tok, r.wireVersion)
		isOAuth = auth.InferAccountKind(tok) == auth.AccountKindClaudeAI
		if details.Model != "" {
			modelName = details.Model
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("server: initialize provider: %w", err)
	}

	// System blocks: memory directory, CLAUDE.md, plugin agents and skills —
	// the same assembly the headless --print path uses.
	_ = memdir.EnsureDir(cwd)
	mem := memdir.BuildPrompt(cwd)
	loadedPlugins, _ := plugins.LoadAll(cwd)
	skillEntries := app.BuildSkillEntries(loadedPlugins)
	agentEntries := app.BuildAgentEntries(loadedPlugins)
	claudeMdFiles, _ := instructions.Load(cwd)
	claudeMdPrompt := instructions.BuildPrompt(claudeMdFiles)
	systemBlocks := agent.BuildSystemBlocks(mem, claudeMdPrompt, sess.ProjectDir, agentEntries, skillEntries...)

	gate := permissions.New(cwd, nil, permissions.Mode(merged.DefaultMode), merged.Allow, merged.Deny, merged.Ask)
	hooksCfg := settings.FilterUntrustedHooks(&merged.Hooks, cwd, trusted)

	// Seed the microcompact gap calculation from the resumed transcript.
	var lastAssistant time.Time
	if act, actErr := session.LoadActivity(path); actErr == nil {
		lastAssistant = act.LastActivity
	}

	review := newEditReview(gate)
	reg := app.BuildRegistry(client, nil, lsp.NewManager(), &app.RegistryOpts{
		ImplGuard: guard,
		Stager:    review.stager,
		AskUser:   desktopAskUser(),
		ExitPlan:  desktopExitPlan(),
		Gate:      gate,
		SessionID: req.SessionID,
	}, func() []*settings.ActiveProviderSettings {
		latest, loadErr := settings.Load(cwd)
		if loadErr != nil {
			return nil
		}
		return latest.ImplementCandidates()
	})

	var activity = newSessionActivity()
	var steer func() string
	if req.state != nil {
		activity = req.state.activity
		steer = req.state.takeSteer
	}
	activity.register(reg)
	lp := agent.NewLoop(client, reg, agent.LoopConfig{
		TaskStore: activity.tasks, TakeSteer: steer, TrackChild: activity.track,
		ImplGuard:           guard,
		OnToolBatchComplete: func(n int) bool { return guard == nil && review.batch(n) },
		Model:               modelName,
		ContextWindow:       merged.Providers[ref].ContextWindow,
		MaxTokens:           internalmodel.MaxTokens,
		System:              systemBlocks,
		Metadata:            app.BuildMetadata(),
		AnnounceModel:       true,
		// Re-read the memory directory each turn so anything extracted during
		// this session reaches the model, not just the next process.
		RebuildSystem: func() []api.SystemBlock {
			return agent.BuildSystemBlocks(memdir.BuildPrompt(cwd), claudeMdPrompt, sess.ProjectDir, agentEntries, skillEntries...)
		},
		MaxTurns:            agent.DefaultMainMaxTurns,
		Gate:                gate,
		Hooks:               hooksCfg,
		Cwd:                 cwd,
		SessionID:           req.SessionID,
		AutoCompact:         true,
		MicroCompact:        true,
		LastAssistantTime:   lastAssistant,
		ThinkingBudget:      envThinkingBudget(),
		NotifyOnComplete:    false, // the server has no desktop notifier of its own
		BackgroundModel:     func() string { return compact.DefaultModel },
		IsOAuthSubscription: isOAuth,
		// Read per prompt so a conduit.json edit applies without a restart.
		AutoCompactTriggerCap: func() int {
			latest, loadErr := settings.Load(cwd)
			if loadErr != nil {
				return internalmodel.DefaultAutoCompactTriggerCap
			}
			return latest.EffectiveCompactionTriggerCap()
		},
		RedactSecrets: func() bool {
			latest, loadErr := settings.Load(cwd)
			return loadErr != nil || !latest.SecretRedactionOff
		},
		MessageThreads: func() bool {
			latest, loadErr := settings.Load(cwd)
			return loadErr == nil && latest.MessageThreads
		},
		RepetitionGuard: func() bool {
			latest, loadErr := settings.Load(cwd)
			return loadErr != nil || !latest.RepetitionGuardOff
		},
		// A child may inherit the session only when its role is unassigned.
		// Compaction still uses the legacy callback, which must never return
		// a configured model without the matching provider's client.
		ResolveRole: func(role string) (string, *api.Client, error) {
			return resolveDesktopRole(cwd, role, r.wireVersion, store, modelName, client)
		},
		RoleResolver: func(role string) (string, *api.Client, bool) {
			model, c, err := resolveDesktopRole(cwd, role, r.wireVersion, store, "", nil)
			return model, c, err == nil && c != nil
		},
		RoleContextWindow: func(role string) int {
			if p, err := desktopRoleProvider(cwd, role); err == nil && p != nil {
				return p.ContextWindow
			}
			return 0
		},
		OnFileAccess: func(op, filePath string) {
			_ = sess.AppendFileAccess(op, filePath) // best-effort transcript metadata
		},
		OnSubAgentUsage: func(subModel string, usage api.Usage) {
			costUSD := api.CostUSDForModel(subModel, usage)
			_ = sess.AppendCost(usage.InputTokens, usage.OutputTokens, costUSD) // best-effort
		},
	})

	// Sub-agent and skill dispatch — the same registrations the headless
	// --print path makes, so server runs can spawn Task sub-agents and run
	// skills.
	agentRegistry := plugins.NewAgentRegistry(loadedPlugins)
	agentRegistry.AddFS(cwd)
	reg.Register(agenttool.New(
		func(ctx context.Context, prompt string) (string, error) {
			res, subErr := lp.RunSubAgentTyped(ctx, prompt, agent.SubAgentSpec{
				AgentType: taskAgentType(""),
			})
			return res.Text, subErr
		},
		agentRegistry,
		func(ctx context.Context, prompt, systemPrompt, model, role string, tools []string) (string, error) {
			res, subErr := lp.RunSubAgentTyped(ctx, prompt, agent.SubAgentSpec{
				SystemPrompt: systemPrompt,
				Model:        model,
				Role:         role,
				Tools:        tools,
				AgentType:    taskAgentType(systemPrompt),
			})
			return res.Text, subErr
		},
	).WithOutputContract(func(ctx context.Context, prompt, systemPrompt, model, role string, tools []string, schema json.RawMessage) (string, error) {
		res, err := lp.RunSubAgentTyped(ctx, prompt, agent.SubAgentSpec{SystemPrompt: systemPrompt, Model: model, Role: role, Tools: tools, OutputSchema: schema, AgentType: taskAgentType(systemPrompt)})
		if err != nil {
			return "", err
		}
		if res.OutputError != "" {
			return "", fmt.Errorf("sub-agent failed output_schema after a retry: %s", res.OutputError)
		}
		return res.Text, nil
	}).WithSpawnTeammate(func(ctx context.Context, name, prompt string) (string, error) {
		turn := team.FromTurn(ctx)
		if turn == nil {
			return "", fmt.Errorf("teams disabled for this turn")
		}
		return activity.startTeammate(lp, turn, name, prompt, false)
	}))
	reg.Register(&chatWorkflow{activity: activity, cwd: cwd, lp: lp, agents: agentRegistry, providerTarget: workflowProviderTarget(merged.Providers[ref])})
	reg.Register(skilltool.New(
		plugins.NewSkillLoader(loadedPlugins, cwd),
		lp.RunBackgroundSubAgent,
		func(ctx context.Context, prompt string, tools []string) (string, error) {
			res, subErr := lp.RunSubAgentTyped(ctx, prompt, agent.SubAgentSpec{Tools: tools})
			return res.Text, subErr
		},
	))

	entry := &agentLoopEntry{policy: &policy, review: review,
		gate: gate,
		reg:  reg, builtins: reg.All(),
		lp:       lp,
		sess:     sess,
		path:     path,
		model:    modelName,
		family:   providerFamily,
		provider: ref,
		window:   merged.Providers[ref].ContextWindow,
	}
	if guard != nil {
		entry.coding = &app.CodingOptions{Root: cwd, SessionID: req.SessionID, WireVersion: r.wireVersion, Model: modelName, Settings: merged, Policies: &policies, Gate: gate, Secure: store, Client: client, ImplGuard: guard, CurrentRoot: func() string { return cwd }}
	}
	if err := r.refreshRuntime(entry, merged, cwd, trusted); err != nil {
		return nil, err
	}
	if details.Model == modelName && details.Family == providerFamily && details.Provider == ref {
		entry.modelKey = modelName + "@" + providerFamily
	}
	// Delete cancels the run before Forget. Check under the same mutex so a
	// build finishing after eviction cannot put the deleted session back.
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("server: cache session: %w", err)
	}
	if r.loops == nil {
		r.loops = map[string]*agentLoopEntry{}
	}
	r.loops[req.SessionID] = entry
	return entry, nil
}

// Forget drops the session's cached runtime (called when the session is
// deleted, so a recreated id does not inherit a stale loop).
func (r *AgentRunner) Forget(sessionID string) {
	r.mu.Lock()
	delete(r.loops, sessionID)
	r.mu.Unlock()
}

// persistCompaction writes a compaction block to the transcript, mirroring
// the TUI's loopEventHandler (internal/tui/runloop.go): the summary entry,
// the boundary marker, then the verbatim tail messages not already on disk.
// persisted is the transcript write cursor; it advances to the compacted
// history length so the run's end-of-turn persistence continues after it.
func persistCompaction(sess *session.Session, ev agent.LoopEvent, persisted *int) error {
	onDisk := *persisted
	history, tailLen := persistableCompaction(ev.History, ev.CompactTailLen)
	copies := tailCopies(ev.CompactPreLen, onDisk, tailLen)
	if err := sess.AppendCompaction(ev.CompactSummary, history, copies); err != nil {
		return fmt.Errorf("server: persist compaction: %w", err)
	}
	*persisted = len(history)
	return nil
}

// persistableCompaction is the part of a compaction's history that goes to
// the session file. A trailing user message is the prompt (or tool result)
// the next request still has to answer; it reaches the file with the turn's
// own messages, like any other, so writing it here would let a failed turn
// leave it behind, and its replacement skipped. tailLen is adjusted to
// match. Copied from internal/tui/runloop.go (kept unexported there).
func persistableCompaction(history []api.Message, tailLen int) ([]api.Message, int) {
	n := len(history)
	if n > 1 && history[n-1].Role == "user" {
		if tailLen > 0 {
			tailLen--
		}
		return history[:n-1], tailLen
	}
	return history, tailLen
}

// tailCopies is how many of the tailLen verbatim tail messages of a
// compaction were already in the session file. Copied from
// internal/tui/runloop.go (kept unexported there).
func tailCopies(preLen, onDisk, tailLen int) int {
	return max(0, min(tailLen, onDisk-(preLen-tailLen)))
}

const providerFamilyAnthropic = "anthropic"

// providerFamilyOf names the provider family for a provider kind. The two
// Anthropic kinds and the unconfigured default are one family because they
// share model names (mirrors the TUI's providerFamily).
func providerFamilyOf(kind string) string {
	switch kind {
	case settings.ProviderKindClaudeSubscription, settings.ProviderKindAnthropicAPI, "":
		return providerFamilyAnthropic
	}
	return kind
}

// taskAgentType is the x-claude-code-agent-type for a Task sub-agent: a
// registry agent supplies its own system prompt and is "custom"; a plain
// Task call is CC's built-in general-purpose agent. Mirrors the cmd helper
// of the same name.
func taskAgentType(systemPrompt string) string {
	if systemPrompt != "" {
		return "custom"
	}
	return "general-purpose"
}

// envThinkingBudget returns the token budget for extended thinking from the
// CLAUDE_THINKING_BUDGET env var; 0 means thinking is disabled. Mirrors the
// cmd helper of the same name.
func envThinkingBudget() int {
	v := os.Getenv("CLAUDE_THINKING_BUDGET")
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
