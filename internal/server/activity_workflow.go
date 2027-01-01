package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/app"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/workflow"
)

// Prompts are data, never script source. Desktop workflows have no tool registry,
// transcript, workspace, permission overrides or saved workflow resolver.
const parallelPrompts = `export const meta = {name: 'Parallel prompts', description: 'Independent model calls'}
phase('Responses')
return await parallel(args.map((prompt,i) => () => agent(prompt,{label:'Prompt '+(i+1)})))`

type desktopWorkflowHost struct {
	effort   string
	provider settings.ActiveProviderSettings
	model    string
	send     func(context.Context, *api.MessageRequest) (*api.MessageResponse, error)
}

func (h desktopWorkflowHost) input(name, script string, args json.RawMessage) workflowInput {
	return workflowInput{Name: name, Script: script, Args: args, Model: h.model, Effort: h.effort, ProviderTarget: workflowProviderTarget(h.provider)}
}

func (desktopWorkflowHost) ResolveWorkflow(context.Context, workflow.WorkflowRef) (string, error) {
	return "", errors.New("nested desktop workflows are disabled")
}
func (h desktopWorkflowHost) RunAgent(ctx context.Context, req workflow.AgentRequest) workflow.AgentResult {
	if req.Isolation != "" || req.AgentType != "" || req.Model != "" || len(req.Schema) > 0 {
		return workflow.AgentResult{Err: errors.New("desktop workflows only accept plain prompts")}
	}
	message := &api.MessageRequest{RequireCompleted: true, Model: h.model, MaxTokens: 1024, Messages: []api.Message{{Role: "user", Content: []api.ContentBlock{{Type: "text", Text: req.Prompt}}}}}
	if err := h.applyEffort(message, req.Effort); err != nil {
		return workflow.AgentResult{Err: err}
	}
	resp, err := h.send(ctx, message)
	if err != nil || resp == nil || resp.StopReason != "end_turn" {
		return workflow.AgentResult{Err: errors.New("model did not complete the prompt")}
	}
	var b strings.Builder
	for _, c := range resp.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	answer := strings.TrimSpace(b.String())
	if answer == "" || len(answer) > 16384 {
		return workflow.AgentResult{Err: errors.New("no usable response")}
	}
	return workflow.AgentResult{Value: answer, InputTokens: resp.Usage.PromptInputTokens(), OutputTokens: resp.Usage.OutputTokens}
}

func (s *Server) handleStartWorkflow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Resume  string          `json:"resume"`
		Consent bool            `json:"consent"`
		Prompts []string        `json:"prompts"`
		Modes   *orchestration  `json:"modes"`
		Name    string          `json:"name"`
		Args    json.RawMessage `json:"args"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Modes != nil {
		if err := checkWorkflowOverrides(req.Modes.Isolation, req.Modes.Effort); err != nil {
			writeError(w, 400, "invalid_request", err.Error())
			return
		}
	}
	if !req.Consent || (req.Resume != "" && (req.Modes != nil || len(req.Prompts) > 0 || req.Name != "" || len(req.Args) > 0)) {
		writeError(w, 400, "invalid_request", "Confirm a workflow or replay by ID.")
		return
	}
	id := r.PathValue("id")
	if !validSessionID(id) {
		writeError(w, 400, "invalid_request", "Invalid session.")
		return
	}
	cwd, _, exists, st := s.resolveSession(id)
	if st == nil && !exists {
		writeError(w, 404, "not_found", "Chat not found.")
		return
	}
	if st == nil {
		st = s.hub.ensure(id, cwd)
	}
	var prior workflowInput
	if req.Resume != "" {
		var err error
		prior, err = st.activity.resumeInput(req.Resume, false)
		if err != nil {
			writeError(w, 404, "workflow", err.Error())
			return
		}
		req.Name, req.Args = prior.Name, prior.Args
		if req.Name == "" && json.Unmarshal(req.Args, &req.Prompts) != nil {
			writeError(w, 400, "workflow", "Invalid prompts.")
			return
		}
	}
	if (req.Name != "" && len(req.Args) > 8192) || (req.Modes == nil && req.Name == "" && len(req.Prompts) < 1) || len(req.Prompts) > 4 || ((req.Modes != nil || req.Name != "") && len(req.Prompts) > 0) {
		writeError(w, 400, "invalid_request", "Confirm sending one to four prompts.")
		return
	}
	total := 0
	for _, p := range req.Prompts {
		total += len(p)
		if strings.TrimSpace(p) == "" || total > 8192 {
			writeError(w, 400, "invalid_request", "Enter nonempty prompts totaling up to 8192 bytes.")
			return
		}
	}
	if req.Modes != nil || req.Name != "" {
		if ok, _ := globalconfig.IsTrusted(cwd); !ok {
			writeError(w, 403, "trust", "Trust this project before using orchestration.")
			return
		}
	}
	if req.Modes != nil {
		st.admission.Lock()
		defer st.admission.Unlock()
		if st.deleting || st.activity.setModes(*req.Modes) != nil {
			writeError(w, 500, "team", "Could not save orchestration settings.")
			return
		}
		writeJSON(w, 200, req.Modes)
		return
	}
	cfg, err := settings.Load(cwd)
	if err != nil || expandDesktopProviders(cfg) != nil {
		writeError(w, 500, "settings", "Could not read model settings.")
		return
	}
	role := settings.RoleBackground
	if cfg.Roles[role] == "" {
		role = settings.RoleDefault
	}
	p, ok := cfg.ProviderForRole(role)
	if !ok || p.Model == "" || p.Kind == settings.ProviderKindMCP {
		writeError(w, 409, "provider", "Assign a chat model to the "+role+" role in Settings.")
		return
	}
	client, err := app.NewExecutionClient(*p, secure.NewDefault(), s.opts.WireVersion)
	if err != nil {
		writeError(w, 409, "provider", "Check provider credentials in Settings.")
		return
	}
	st.admission.Lock()
	defer st.admission.Unlock()
	if st.deleting || s.hub.get(id) != st {
		writeError(w, 409, "workflow", "Chat unavailable.")
		return
	}
	host := desktopWorkflowHost{model: p.Model, send: client.CreateMessage, provider: *p, effort: st.activity.modes().Effort}
	var runID string
	if req.Name != "" {
		resolved := namedHost{Host: host, cwd: cwd}
		src, resolveErr := resolved.ResolveWorkflow(r.Context(), workflow.WorkflowRef{Name: req.Name})
		if resolveErr != nil {
			writeError(w, 400, "workflow", resolveErr.Error())
			return
		}
		if req.Resume != "" && prior.Script != src {
			writeError(w, 409, "workflow", "The saved workflow changed. Start a new run.")
			return
		}
		runID, err = st.activity.startScript(s.runCtx, resolved, req.Name, host.input(req.Name, src, req.Args), req.Resume)
	} else {
		runID, err = st.activity.startWorkflow(s.runCtx, host, req.Prompts, req.Resume)
	}
	if err != nil {
		writeError(w, 409, "workflow", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"id": runID})
}

func (a *sessionActivity) startWorkflow(parent context.Context, host desktopWorkflowHost, prompts []string, resume string) (string, error) {

	args, err := json.Marshal(prompts)
	if err != nil {
		return "", fmt.Errorf("encode prompts: %w", err)
	}
	return a.startScript(parent, host, "Parallel prompts · "+host.model, host.input("", parallelPrompts, args), resume)
}

func (a *sessionActivity) startScript(parent context.Context, host workflow.Host, name string, in workflowInput, resume string) (string, error) {
	script, err := workflow.Load(in.Script)
	if err != nil {
		return "", fmt.Errorf("load workflow: %w", err)
	}
	run := &workflow.Run{ID: "wf-" + api.NewUUID(), Name: name, StartedAt: time.Now()}
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	if parent.Err() != nil {
		cancel()
		return "", errors.New("chat closed or workflow already running")
	}

	journal, err := a.beginWorkflow(run, cancel, in, resume)
	if err != nil {
		cancel()
		return "", err
	}
	go func() {
		defer cancel()
		// Execute records failures on the run for the activity feed.
		_, _ = workflow.Execute(ctx, run, script, workflow.Options{Host: host, Args: in.Args, Journal: journal, MaxAgents: 4, MaxItems: 4, MaxConcurrent: 2, BudgetTotal: 4096})
		a.endWorkflow()
	}()
	return run.ID, nil
}

func (a *sessionActivity) workflowRows() []activityRow {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.loadWorkflowsLocked()
	rows := make([]activityRow, 0, len(a.recentWorkflows)+1)
	if a.activeWorkflow != nil {
		rows = append(rows, workflowRow(a.activeWorkflow.Snapshot()))
	}
	return append(rows, a.recentWorkflows...)
}
func workflowRow(s workflow.Snapshot) activityRow {
	row := activityRow{ID: s.ID, Title: s.Name, Started: s.StartedAt.UnixMilli(), Status: string(s.Status), Detail: fmt.Sprintf("%d prompts · %d tokens", len(s.Nodes), s.InputTokens+s.OutputTokens)}
	switch s.Status {
	case "":
		row.Status = "running"
	case workflow.RunDone:
		row.Status = "completed"
	}
	var results []string
	var out strings.Builder
	if len(s.Result) > 0 && (json.Unmarshal(s.Result, &results) != nil || len(results) != len(s.Nodes)) {
		results = nil
		out.WriteString(activityTail(string(s.Result)) + "\n")
	}
	for i, n := range s.Nodes {
		if n.Status == workflow.NodeCached {
			row.Cached++
		}
		fmt.Fprintf(&out, "%s · %s\n", n.Label, n.Status)
		if n.Err != "" {
			out.WriteString(n.Err + "\n")
			if row.Status == "completed" {
				row.Status = "failed"
			}
		}
		if i < len(results) && results[i] != "" {
			out.WriteString(results[i] + "\n\n")
		}
	}
	if s.Err != "" {
		out.WriteString("Workflow interrupted or timed out.")
	}
	for _, line := range s.Logs {
		out.WriteString(activityTail(line.Text) + "\n")
	}
	row.Output = out.String()
	return row
}
