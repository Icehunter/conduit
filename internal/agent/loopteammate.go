package agent

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/hooks"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/subagent"
	"github.com/icehunter/conduit/internal/team"
	"github.com/icehunter/conduit/internal/tools/automodetool"
	"github.com/icehunter/conduit/internal/tools/planmodetool"
	"github.com/icehunter/conduit/internal/tools/sendmessagetool"
	"github.com/icehunter/conduit/internal/tools/tasktool"
)

// buildChildLoop constructs a child Loop from spec, inheriting the parent's client,
// config, and registry. Does NOT register with any tracker or add mode-change tools —
// callers do that separately so they can inject tracker IDs into notifyMode closures.
// Returns the child loop and the resolved model name.
func (l *Loop) buildChildLoop(spec SubAgentSpec) (child *Loop, model string) {
	model = l.BackgroundModel()
	if spec.Model != "" {
		model = l.resolveModelAlias(spec.Model)
	} else if spec.Role != "" {
		model = l.resolveModelAlias(spec.Role)
	}

	l.mu.RLock()
	childCfg := l.cfg
	modeDirective := l.modeDirective
	childClient := l.client
	parentReg := l.reg
	l.mu.RUnlock()

	switch {
	case spec.Role == settings.RoleBackground && spec.Model == "":
		// Helper work follows the background target, which never sends a
		// Claude ID to a client that cannot serve one.
		childClient, model = l.backgroundTarget(childClient, childCfg.Model)
	case spec.Role != "" && spec.Model == "" && childCfg.RoleResolver != nil:
		if roleModel, roleClient, ok := childCfg.RoleResolver(spec.Role); ok {
			if roleModel != "" {
				model = roleModel
			}
			if roleClient != nil {
				childClient = roleClient
			}
		}
	}
	if spec.Client != nil {
		childClient = spec.Client
	}

	if childCfg.MaxTurns == 0 {
		childCfg.MaxTurns = DefaultSubAgentMaxTurns
	}

	// Strip side-effect callbacks — children must not chain-trigger parent events.
	childCfg.NotifyOnComplete = false
	childCfg.OnEndTurn = nil
	childCfg.Completion = nil
	childCfg.OnToolBatchComplete = nil
	childCfg.OnFileAccess = nil
	childCfg.OnSubAgentUsage = nil
	childCfg.BackgroundReviewer = nil
	childCfg.TaskStore = nil // child loops don't self-claim tasks
	// Children keep the parent's snapshot plus their own blocks; a refresh
	// would rebuild the parent's base and drop those extras.
	childCfg.RebuildSystem = nil
	// The child's gate clamps spec.Mode to the parent's ceiling, so the mode
	// the child ends up in, not the one requested, decides what it inherits.
	var childGate *permissions.Gate
	if childCfg.Gate != nil {
		childGate = childCfg.Gate.Clone()
	} else {
		childGate = permissions.New("", nil, permissions.ModeDefault, nil, nil, nil)
	}
	if spec.Mode != "" {
		childGate.SetMode(spec.Mode)
	}
	childCfg.Gate = childGate
	childCfg.AskPermission = nil
	// The parent's plan/council directive travels with the snapshot, after the
	// base and before the child's own blocks, only when the child's own gate
	// ends up in that mode. Background children and the output style never
	// inherit it.
	if !spec.Background {
		childCfg.System = append(append([]api.SystemBlock(nil), childCfg.System...), inheritedModeBlocks(modeDirective, childGate.Mode())...)
	}
	childCfg.Model = model
	if spec.MaxTokens > 0 {
		childCfg.MaxTokens = spec.MaxTokens
	}
	if spec.SystemPrompt != "" {
		childCfg.System = append(append([]api.SystemBlock(nil), childCfg.System...), api.SystemBlock{
			Type: "text",
			Text: spec.SystemPrompt,
		})
	}
	if spec.Cwd != "" {
		childCfg.Cwd = spec.Cwd
		childCfg.System = append(append([]api.SystemBlock(nil), childCfg.System...), api.SystemBlock{
			Type: "text",
			Text: "Your working directory is an isolated git worktree at " + spec.Cwd +
				". Every relative path and shell command resolves there. Edit files inside it only; the main checkout is not yours to touch.",
		})
	}

	childReg := parentReg
	if len(spec.Tools) > 0 {
		childReg = parentReg.Subset(spec.Tools)
	}
	if len(spec.ExtraTools) > 0 {
		childReg = childReg.WithOverrides(spec.ExtraTools...)
	}

	child = &Loop{client: childClient, reg: childReg, cfg: childCfg, child: true, parentPromptID: l.currentPromptID(), parentServingPromptIdx: l.currentPromptIndex()}
	if spec.ScopeTools != nil {
		child.reg = spec.ScopeTools(child.reg)
	}
	if spec.Effort != "" {
		child.SetEffort(spec.Effort)
		if child.cfg.ThinkingBudget >= child.cfg.MaxTokens && child.cfg.ThinkingBudget > 0 {
			child.cfg.MaxTokens = child.cfg.ThinkingBudget + 1024
		}
	}
	return child, model
}

// currentPromptID returns the prompt this loop is serving (its own, or the
// parent's if it is a child) so a spawned child can bill under it.
func (l *Loop) currentPromptID() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.promptID != "" {
		return l.promptID
	}
	return l.parentPromptID
}

// currentPromptIndex returns the cc_prompt_index of the prompt this loop is
// serving, for a spawned child to inherit.
func (l *Loop) currentPromptIndex() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.servingPromptIndex
}

// teammateSeq generates unique childIDs for teammate sub-agent tracker entries.
// An atomic counter avoids collisions when two teammates are spawned within the
// same nanosecond (possible in tests with fast hardware or stubbed clocks).
var teammateSeq atomic.Uint64

// runDeliveryPump reads incoming team messages from inbox and injects them into
// child as programmatic user messages. Exits when inbox is closed or done is closed.
//
// This is the delivery mechanism: teammate inbox → child.InjectMessage.
// Run this in a goroutine; signal done (close it) when the child loop returns
// so the pump does not block on an inbox that will never be re-read.
func runDeliveryPump(child *Loop, inbox <-chan team.Message, done <-chan struct{}) {
	for {
		select {
		case msg, ok := <-inbox:
			if !ok {
				return
			}
			var text string
			if msg.Kind == team.KindShutdownRequest {
				text = fmt.Sprintf("<team-shutdown-request from=%q />", msg.From)
			} else {
				text = fmt.Sprintf("<team-message from=%q>%s</team-message>", msg.From, msg.Text)
			}
			child.InjectMessage(text)
		case <-done:
			return
		}
	}
}

// SpawnTeammate starts an async teammate loop registered with the given team.
// The teammate is built from spec (a SendMessage tool for tm is always added),
// tracked in the subagent roster, and run in a background goroutine.
//
// When the child loop finishes (for any reason), the teammate:
//  1. Is unregistered from tm.
//  2. Is removed from the subagent tracker.
//  3. Sends a KindCompletion message to the lead inbox.
//
// SpawnTeammate itself is non-blocking; errors during child.Run are reported via
// the completion message, not as a Go error. Returns the teammate's subagent ID
// and any registration error (duplicate name, shut-down team, etc.).
func (l *Loop) SpawnTeammate(ctx context.Context, name, prompt string, spec SubAgentSpec, tm *team.Team) (string, error) {
	var resolveErr error
	spec, resolveErr = l.resolveExplicitRole(spec)
	if resolveErr != nil {
		return "", resolveErr
	}
	tmCtx, cancel := context.WithCancel(ctx)
	member, err := tm.Register(name, cancel)
	if err != nil {
		cancel()
		return "", fmt.Errorf("spawn teammate %q: %w", name, err)
	}

	// Teammates always start in plan mode — they must present a plan and get
	// lead approval before executing side-effecting tools.
	if spec.Mode == "" {
		spec.Mode = permissions.ModePlan
	}

	// Always provide SendMessage so the teammate can send messages back.
	spec.ExtraTools = append(spec.ExtraTools, sendmessagetool.NewFor(name, tm))

	child, _ := l.buildChildLoop(spec)
	// name (the teammate's persistent identity), not a one-off prompt
	// excerpt — a teammate is long-lived and makes many tool calls over its
	// lifetime, so a bubbled ask should say which teammate is asking, not a
	// stale snippet of whatever it was first spawned with.
	child.subAgentLabel = name

	childID := fmt.Sprintf("teammate-%d", teammateSeq.Add(1))
	child.setWireIdentity(childID, l.wireAgentID(), "teammate", requestClassSubagent)
	label := name
	if len(prompt) > 0 {
		s := strings.ReplaceAll(strings.TrimSpace(prompt), "\n", " ")
		if len(s) > 30 {
			s = s[:30]
		}
		label = s
	}
	subagent.Default.Add(subagent.Entry{
		ID:          childID,
		Label:       label,
		StartedAt:   time.Now(),
		TeammateFor: name,
	})

	// Build mode-change tools that update both the child gate and the tracker.
	childGate := child.cfg.Gate
	notifyMode := func(m permissions.Mode) {
		childGate.SetMode(m)
		subagent.Default.UpdateMode(childID, m)
	}
	childEnterPlan := &planmodetool.EnterPlanMode{
		SetMode:     notifyMode,
		CurrentMode: func() permissions.Mode { return childGate.Mode() },
		AskEnter:    nil,
	}
	childExitPlan := &planmodetool.ExitPlanMode{
		SetMode: notifyMode,
		AskApprove: func(ctx context.Context, plan string) planmodetool.PlanApprovalDecision {
			// Inject plan text into the lead's next turn.
			l.InjectMessage(fmt.Sprintf("<team-plan from=%q>\n%s\n</team-plan>", name, plan))
			// Block until the lead sends a decision or the teammate context is cancelled.
			select {
			case d := <-member.PlanReply:
				if d.Approved {
					return planmodetool.PlanApprovalDecision{
						Approved: true,
						Mode:     permissions.ModeAcceptEdits,
					}
				}
				return planmodetool.PlanApprovalDecision{
					Approved: false,
					Feedback: d.Feedback,
				}
			case <-ctx.Done():
				return planmodetool.PlanApprovalDecision{
					Approved: false,
					Feedback: "plan approval cancelled (teammate context done)",
				}
			}
		},
	}
	childEnterAuto := &automodetool.EnterAutoMode{
		SetMode:     notifyMode,
		CurrentMode: func() permissions.Mode { return childGate.Mode() },
		AskEnter:    nil,
	}
	childExitAuto := &automodetool.ExitAutoMode{
		SetMode: notifyMode,
	}
	if !spec.DisableModeTools {
		child.reg = child.reg.WithOverrides(childEnterPlan, childExitPlan, childEnterAuto, childExitAuto)
	}

	store := l.cfg.TaskStore
	if store == nil {
		store = tasktool.GlobalStore()
	}

	turn := team.FromTurn(ctx)
	if turn != nil {
		turn.Workers.Add(2)
	}
	// Monitor ShutdownReply: react to lead-initiated graceful shutdown requests.
	go func() {
		if turn != nil {
			defer turn.Workers.Done()
		}
		for {
			select {
			case approved, ok := <-member.ShutdownReply:
				if !ok {
					return
				}
				if approved {
					if turn != nil && turn.Checkpoint != nil {
						if err := turn.Checkpoint(name, "", true); err != nil {
							_ = tm.Send(team.Message{From: name, To: team.ReservedLeadName, Kind: team.KindMessage, Text: err.Error()})
							continue
						}
					}
					// Notify lead then cancel the teammate context.
					_ = tm.Send(team.Message{
						From: name,
						To:   team.ReservedLeadName,
						Kind: team.KindShutdownApprove,
					})
					cancel()
					return
				}
				// Rejection: notify lead and keep watching.
				_ = tm.Send(team.Message{
					From: name,
					To:   team.ReservedLeadName,
					Kind: team.KindShutdownReject,
				})
			case <-tmCtx.Done():
				return
			}
		}
	}()

	initialMsgs := []api.Message{
		{Role: "user", Content: []api.ContentBlock{{Type: "text", Text: prompt}}},
	}

	go func() {
		if turn != nil {
			defer turn.Workers.Done()
		}
		defer cancel()
		defer child.reg.ReleaseScope(childID) // close the REPL kernels this teammate started
		baseHandler := subAgentEventHandler(childID)
		onEvent := spec.OnEvent
		currentMsgs := initialMsgs
		var lastHistory []api.Message
		var lastErr error
		if track := child.cfg.TrackChild; track != nil {
			observe, finish := track(childID, name, spec.Model, cancel)
			defer func() { finish(lastErr) }()
			original := onEvent
			onEvent = func(ev LoopEvent) {
				observe(ev)
				if original != nil {
					original(ev)
				}
			}
		}

	runLoop:
		for {
			runDone := make(chan struct{})
			go runDeliveryPump(child, member.Inbox, runDone)

			history, runErr := child.Run(tmCtx, currentMsgs, func(ev LoopEvent) {
				baseHandler(ev)
				if onEvent != nil {
					onEvent(ev)
				}
			})
			close(runDone) // stop pump before idle select to avoid inbox contention

			lastHistory = history
			lastErr = runErr

			if runErr != nil {
				break
			}

			if turn != nil && turn.Checkpoint != nil {
				if err := turn.Checkpoint(name, extractLastAssistantText(history), false); err != nil {
					lastErr = err
					break
				}
			}
			// Self-claim: pick up next unblocked task assigned to (or open for) this teammate.
			if task := store.NextClaimable(name); task != nil {
				if claimErr := store.Claim(task.ID, name); claimErr == nil {
					taskPrompt := task.Subject
					if task.Description != "" {
						taskPrompt += "\n\n" + task.Description
					}
					currentMsgs = []api.Message{
						{Role: "user", Content: []api.ContentBlock{{Type: "text", Text: taskPrompt}}},
					}
					continue
				}
			}

			// No claimable task: notify lead and park until a message arrives.
			_ = tm.Send(team.Message{
				From: name,
				To:   team.ReservedLeadName,
				Kind: team.KindIdle,
			})
			if l.cfg.Hooks != nil && len(l.cfg.Hooks.TeammateIdle) > 0 {
				go hooks.RunTeammateIdle(tmCtx, l.cfg.Hooks.TeammateIdle, l.cfg.SessionID, name)
			}

			select {
			case msg, ok := <-member.Inbox:
				if !ok {
					break runLoop
				}
				currentMsgs = []api.Message{
					{Role: "user", Content: []api.ContentBlock{{Type: "text", Text: fmt.Sprintf("<team-message from=%q>%s</team-message>", msg.From, msg.Text)}}},
				}
			case <-tmCtx.Done():
				break runLoop
			}
		}

		// Order matters: Unregister before sending completion so the team roster
		// is already clean when the lead processes the message.
		tm.Unregister(name)
		subagent.Default.Remove(childID)

		completionText := extractLastAssistantText(lastHistory)
		if lastErr != nil {
			completionText = fmt.Sprintf("teammate %q stopped: %v", name, lastErr)
		}
		_ = tm.Send(team.Message{
			From: name,
			To:   team.ReservedLeadName,
			Kind: team.KindCompletion,
			Text: completionText,
		})
	}()

	return childID, nil
}
