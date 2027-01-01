package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/coordinator"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/plugins"
	"github.com/icehunter/conduit/internal/team"
	"github.com/icehunter/conduit/internal/tool"
	"github.com/icehunter/conduit/internal/tools/sendmessagetool"
	"github.com/icehunter/conduit/internal/workflow"
)

type orchestration struct {
	Isolation   string `json:"isolation,omitempty"`
	Effort      string `json:"effort,omitempty"`
	Coordinator bool   `json:"coordinator"`
	Teams       bool   `json:"teams"`
	Ultracode   bool   `json:"ultracode"`
}

func (a *sessionActivity) modes() orchestration {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.orchestration
}

// Scoped to a single turn: child permissions, transports and edit stagers
// must not outlive the associated user request.
func (e *agentLoopEntry) orchestrate(ctx context.Context, req RunRequest) (context.Context, func()) {
	empty := func() {}
	if req.state == nil {
		return ctx, empty
	}
	opts := req.state.activity.modes()
	trusted, _ := globalconfig.IsTrusted(req.Cwd)
	if !trusted {
		return ctx, empty
	}
	overlay := e.lp.SystemOverlay()
	add := func(text string) {
		e.lp.SetSystemOverlay(append(e.lp.SystemOverlay(), api.SystemBlock{Type: "text", Text: text}))
	}
	if opts.Coordinator {
		add(coordinator.SystemPrompt())
	}
	if opts.Ultracode {
		add("Use the Workflow tool by default for complex tasks. Respect the user's scope and tool permissions.")
	}
	restore := func() { e.lp.SetSystemOverlay(overlay) }
	_, task := e.reg.Lookup("Task")
	_, message := e.reg.Lookup("SendMessage")
	if !opts.Teams || !task || !message || e.gate.Mode() == permissions.ModePlan {
		return ctx, restore
	}
	a := req.state.activity
	a.mu.Lock()
	names := a.teamNamesLocked()
	a.mu.Unlock()
	add(team.LeadSystemPrompt() + "\nDesktop teammates retain their assignment and last response between turns. Use SendMessage to resume a retained teammate. Work pauses at turn end. They cannot change permission modes. Ask them to send findings to lead before ending the turn. Retained teammates: " + strings.Join(names, ", "))
	parent, cancel := context.WithCancel(ctx)
	turn := team.NewTurn(parent, team.SessionName(req.SessionID))
	turn.Checkpoint = a.checkpointTeam
	turn.Wake = func(msg team.Message) (bool, error) {
		if msg.Kind == team.KindShutdownRequest {
			if msg.From != team.ReservedLeadName {
				return false, errors.New("only the lead can request shutdown")
			}
			return a.retireParked(turn, msg.To)
		}
		id, err := a.startTeammate(e.lp, turn, msg.To, fmt.Sprintf("<team-message from=%q>%s</team-message>", msg.From, msg.Text), true)
		return id != "", err
	}
	e.reg.Register(sendmessagetool.New(turn.Team))
	turn.Workers.Go(func() {
		for {
			select {
			case msg := <-turn.Team.LeadInbox():
				e.lp.InjectMessage(fmt.Sprintf("<team-%s from=%q>%s</team-%s>", msg.Kind, msg.From, msg.Text, msg.Kind))
			case <-parent.Done():
				return
			}
		}
	})
	return turn.Context, func() { cancel(); turn.Team.Shutdown(); turn.Workers.Wait(); restore() }
}

// Resolve only named workflows in trusted projects. Never accept arbitrary
// script paths from nested invocations.
type namedHost struct {
	workflow.Host
	cwd string
}

func (h namedHost) ResolveWorkflow(ctx context.Context, ref workflow.WorkflowRef) (string, error) {
	trusted, _ := globalconfig.IsTrusted(h.cwd)
	if !trusted || ctx.Err() != nil || ref.ScriptPath != "" || ref.Name == "" {
		return "", errors.New("choose a saved workflow by name in a trusted project")
	}
	item := workflow.Find(h.cwd, ref.Name)
	if item == nil {
		return "", errors.New("saved workflow unavailable")
	}
	data, err := os.ReadFile(item.Path) //nolint:gosec // path is from trusted workflow discovery
	if err != nil {
		return "", errors.New("cannot read saved workflow")
	}
	return string(data), nil
}

// Model-initiated workflows execute synchronously so every child inherits
// the current approval channel and cancellation. Never use the CLI host's
// bypass-permissions mode or its unrestricted scriptPath resolver.
type chatWorkflow struct {
	providerTarget string
	overrides      orchestration
	tool.NotDeferrable
	activity *sessionActivity
	lp       *agent.Loop
	agents   *plugins.AgentRegistry
	cwd      string
}

func (*chatWorkflow) Name() string { return "Workflow" }
func (*chatWorkflow) Description() string {
	return "Run a saved workflow by name or an inline JavaScript workflow with export const meta = {name:'...', description:'...'}. Use await agent(prompt, options) with optional isolation 'worktree' (trusted main Git root, file tools only) and effort 'low', 'normal', 'high' or 'max'. Chat overrides take priority. Use await parallel([()=>agent('...')]); nested workflow calls take saved names. Return a JSON value. Up to 12 agents, two concurrent, subject to normal permissions. Set resumeFromRunId to replay this chat’s previous workflow and reuse identical calls. Optional new script or name and args replace the originals."
}
func (*chatWorkflow) InputSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"script":{"type":"string"},"args":{},"resumeFromRunId":{"type":"string"}},"additionalProperties":false}`)
}
func (*chatWorkflow) IsReadOnly(json.RawMessage) bool        { return false }
func (*chatWorkflow) IsConcurrencySafe(json.RawMessage) bool { return false }
func (h *chatWorkflow) ResolveWorkflow(ctx context.Context, r workflow.WorkflowRef) (string, error) {
	return namedHost{cwd: h.cwd}.ResolveWorkflow(ctx, r)
}
func (h *chatWorkflow) RunAgent(ctx context.Context, r workflow.AgentRequest) (out workflow.AgentResult) {
	if err := checkWorkflowOverrides(r.Isolation, r.Effort); err != nil {
		return workflow.AgentResult{Err: err}
	}
	spec := agent.SubAgentSpec{SystemPrompt: "Return the requested data to the workflow.", OutputSchema: r.Schema, Model: r.Model, DisableModeTools: true, Workflow: true, AgentType: "general-purpose"}
	if r.AgentType != "" {
		def := h.agents.FindAgent(r.AgentType)
		if def == nil {
			return workflow.AgentResult{Err: errors.New("unknown workflow agent")}
		}
		spec.SystemPrompt = def.SystemPrompt + "\n" + spec.SystemPrompt
		spec.Tools = def.Tools
		spec.Role = def.Role
		spec.AgentType = "custom"
		if spec.Model == "" {
			spec.Model = def.Model
		}
	}
	spec.Effort = r.Effort
	if h.overrides.Effort != "" {
		spec.Effort = h.overrides.Effort
	}
	if h.overrides.Isolation == "worktree" || r.Isolation == "worktree" {
		tree, err := isolateWorkflow(ctx, h.cwd, r.Seq, &spec)
		if err != nil {
			return workflow.AgentResult{Err: err}
		}
		defer tree.finish(ctx, &out)
	}
	res, err := h.lp.RunSubAgentTyped(ctx, r.Prompt, spec)
	out = workflow.AgentResult{Value: res.Text, InputTokens: res.Usage.PromptInputTokens(), OutputTokens: res.Usage.OutputTokens, Err: err}
	if err == nil && len(r.Schema) > 0 {
		if res.OutputError != "" || json.Unmarshal(res.Output, &out.Value) != nil {
			out.Err = errors.New("invalid workflow output")
		}
	}
	return out
}
func (h *chatWorkflow) Execute(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var in struct {
		Name, Script, ResumeFromRunID string
		Args                          json.RawMessage
	}
	trusted, _ := globalconfig.IsTrusted(h.cwd)
	if !trusted {
		return tool.ErrorResult("Trust the project first."), nil
	}
	if json.Unmarshal(raw, &in) != nil {
		return tool.ErrorResult("Invalid workflow."), nil
	}
	if in.ResumeFromRunID != "" {
		prior, err := h.activity.resumeInput(in.ResumeFromRunID, true)
		if err != nil {
			return tool.ErrorResult(err.Error()), nil
		}
		if len(in.Args) == 0 {
			in.Args = prior.Args
		}
		if in.Name == "" && in.Script == "" {
			if prior.Name != "" {
				in.Name = prior.Name
			} else {
				in.Script = prior.Script
			}
		}
	}
	if (in.Name == "") == (strings.TrimSpace(in.Script) == "") {
		return tool.ErrorResult("Provide a saved name or inline script."), nil
	}
	if in.Name != "" {
		src, err := h.ResolveWorkflow(ctx, workflow.WorkflowRef{Name: in.Name})
		if err != nil {
			return tool.ErrorResult(err.Error()), nil
		}
		in.Script = src
	}
	script, err := workflow.Load(in.Script)
	if err != nil {
		return tool.ErrorResult("Cannot load workflow: " + err.Error()), nil
	}
	run := &workflow.Run{ID: "wf-" + api.NewUUID(), Name: script.Meta.Name, StartedAt: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	host := *h
	host.overrides = h.activity.modes()
	input := workflowInput{Script: in.Script, Name: in.Name, Args: in.Args, ModelRun: true, ProviderTarget: h.providerTarget, Isolation: host.overrides.Isolation, Effort: host.overrides.Effort}
	if h.lp != nil {
		input.Model = h.lp.Model()
	}
	journal, err := h.activity.beginWorkflow(run, cancel, input, in.ResumeFromRunID)
	if err != nil {
		return tool.ErrorResult(err.Error()), nil
	}
	defer h.activity.endWorkflow()
	out, err := workflow.Execute(ctx, run, script, workflow.Options{Host: namedHost{Host: &host, cwd: h.cwd}, Journal: journal, Args: in.Args, MaxAgents: 12, MaxConcurrent: 2, MaxItems: 64, BudgetTotal: 32768})
	if err != nil {
		return tool.ErrorResult("Workflow failed (" + run.ID + "): " + err.Error()), nil
	}
	return tool.TextResult(string(out)), nil
}
