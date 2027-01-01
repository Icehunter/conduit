package server

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/bgjobs"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/tool"
	"github.com/icehunter/conduit/internal/tools/bashtool"
	"github.com/icehunter/conduit/internal/tools/tasktool"
	"github.com/icehunter/conduit/internal/workflow"
)

// A session owns its stores across model changes. Activity reads never take
// the run's admission lock or touch the model connection.
type sessionActivity struct {
	sessionID       string
	cwd             string
	teammates       map[string]teammateMemo
	tasks           *tasktool.Store
	jobs            *bgjobs.Registry
	mu              sync.Mutex
	children        []*activityRow
	workflows       *workflow.Registry
	recentWorkflows []activityRow
	workflowRecord  workflowRecord
	activeWorkflow  *workflow.Run
	cancelWorkflow  context.CancelFunc
	closed          bool
	orchestration   orchestration
}
type activityRow struct {
	ID          string `json:"id"`
	Replayable  bool   `json:"replayable,omitempty"`
	ModelReplay bool   `json:"modelReplay,omitempty"`
	Cached      int    `json:"cached,omitempty"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Detail      string `json:"detail,omitempty"`
	Output      string `json:"output,omitempty"`
	Started     int64  `json:"started,omitempty"`
	stop        context.CancelFunc
}
type activitySnapshot struct {
	Teammates []string      `json:"teammates,omitempty"`
	Modes     orchestration `json:"modes"`
	Trusted   bool          `json:"trusted"`
	Saved     []string      `json:"saved,omitempty"`
	Workflows []activityRow `json:"workflows"`
	Tasks     []activityRow `json:"tasks"`
	Agents    []activityRow `json:"agents"`
	Jobs      []activityRow `json:"jobs"`
}

func newSessionActivity() *sessionActivity {
	return &sessionActivity{tasks: tasktool.NewStore(), jobs: bgjobs.NewRegistry(20), workflows: workflow.NewRegistry(8)}
}
func (a *sessionActivity) register(reg *tool.Registry) {
	tasktool.RegisterSession(reg, a.tasks, a.jobs)
	if runtime.GOOS != "windows" {
		bashtool.RegisterJobs(reg, a.jobs)
	}
}
func (a *sessionActivity) close() {
	a.jobs.KillAll()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	if a.activeWorkflow != nil {
		a.activeWorkflow.Kill()
		a.cancelWorkflow()
	}
	for _, row := range a.children {
		if row.stop != nil {
			row.stop()
		}
	}
}

func (a *sessionActivity) track(id, label, model string, stop context.CancelFunc) (func(agent.LoopEvent), func(error)) {
	row := &activityRow{ID: id, Title: label, Detail: model, Started: time.Now().UnixMilli(), Status: "running", stop: stop}
	a.mu.Lock()
	if len(a.children) >= 32 {
		for i, c := range a.children {
			if c.stop == nil {
				a.children = append(a.children[:i], a.children[i+1:]...)
				break
			}
		}
	}
	a.children = append(a.children, row)
	a.mu.Unlock()
	return func(ev agent.LoopEvent) {
			var line string
			switch ev.Type {
			case agent.EventToolUse:
				line = ev.ToolName
			case agent.EventToolResult:
				line = "Tool completed"
				if ev.IsError {
					line = "Tool failed"
				}
			case agent.EventUsage:
				line = "Model response received"
			default:
				return
			}
			a.mu.Lock()
			row.Output = activityTail(row.Output + line + "\n")
			a.mu.Unlock()
		}, func(err error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			row.stop = nil
			row.Status = "completed"
			if errors.Is(err, context.Canceled) {
				row.Status = "cancelled"
			} else if err != nil {
				row.Status = "failed"
			}
		}
}
func activityTail(v string) string {
	if len(v) > 4096 {
		return "…" + v[len(v)-4096:]
	}
	return v
}
func (a *sessionActivity) snapshot() activitySnapshot {
	out := activitySnapshot{Workflows: a.workflowRows()}
	for _, t := range a.tasks.Snapshot() {
		detail := t.Description
		if t.Assignee != "" {
			detail += "\nOwner · " + t.Assignee
		}
		if len(t.Dependencies) > 0 {
			detail += "\nDepends on · " + strings.Join(t.Dependencies, ", ")
		}
		out.Tasks = append(out.Tasks, activityRow{ID: t.ID, Title: t.Subject, Detail: activityTail(detail), Output: activityTail(t.Output), Status: string(t.Status)})
	}
	for _, j := range a.jobs.Snapshot() {
		label := j.Description
		if label == "" {
			label = "Background command " + j.ID
		}
		output, err := a.jobs.Tail(j.ID, 4096)
		if err != nil {
			output = "Output unavailable"
		}
		out.Jobs = append(out.Jobs, activityRow{ID: j.ID, Title: label, Output: output, Status: string(j.Status), Started: j.StartedAt.UnixMilli()})
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out.Modes = a.orchestration
	out.Teammates = a.teamNamesLocked()
	for _, child := range a.children {
		out.Agents = append(out.Agents, *child)
	}
	return out
}
func (a *sessionActivity) cancel(id string) bool {
	if j, ok := a.jobs.Get(id); ok && j.Running() {
		return a.jobs.Stop(id) == nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeWorkflow != nil && a.activeWorkflow.ID == id {
		a.activeWorkflow.Kill()
		a.cancelWorkflow()
		return true
	}
	for _, row := range a.children {
		if row.ID == id && row.stop != nil {
			row.stop()
			row.stop = nil
			row.Status = "stopping"
			return true
		}
	}
	return false
}
func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	st := s.hub.get(r.PathValue("id"))
	if r.Method == http.MethodPost {
		if st == nil || !st.activity.cancel(r.PathValue("item")) {
			writeError(w, 404, "not_found", "activity is not running in this chat")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if id := r.PathValue("id"); st == nil && validSessionID(id) {
		if cwd, _, exists, _ := s.resolveSession(id); exists {
			st = s.hub.ensure(id, cwd)
		}
	}
	if st == nil {
		writeJSON(w, http.StatusOK, activitySnapshot{})
		return
	}
	out := st.activity.snapshot()
	out.Trusted, _ = globalconfig.IsTrusted(st.cwd)
	if out.Trusted && r.URL.Query().Get("discover") == "1" {
		for _, item := range workflow.Discover(st.cwd) {
			if item.Err == "" {
				out.Saved = append(out.Saved, item.Name)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}
