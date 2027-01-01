package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
	"github.com/icehunter/conduit/internal/tools/filereadtool"
	"github.com/icehunter/conduit/internal/tools/filewritetool"
	"github.com/icehunter/conduit/internal/workflow"
)

func TestDesktopWorkflowOverrides(t *testing.T) {
	for _, tc := range []struct {
		isolation, effort string
		valid             bool
	}{
		{"", "", true}, {"worktree", "normal", true}, {"worktree", "low", true}, {"worktree", "high", true}, {"worktree", "max", true}, {"docker", "high", false}, {"", "unbounded", false},
	} {
		if got := checkWorkflowOverrides(tc.isolation, tc.effort) == nil; got != tc.valid {
			t.Errorf("override %+v accepted=%v", tc, got)
		}
	}
	h := desktopWorkflowHost{model: "gpt-5", provider: settings.ActiveProviderSettings{Kind: settings.ProviderKindOpenAICompatible, Model: "gpt-5"}, effort: "high"}
	msg := &api.MessageRequest{}
	if err := h.applyEffort(msg, "low"); err != nil || msg.Thinking == nil || api.EffortForBudget(msg.Thinking.BudgetTokens) != "high" {
		t.Fatal("user effort override", msg, err)
	}
	h.effort = ""
	if h.applyEffort(&api.MessageRequest{}, "max") == nil {
		t.Fatal("unsupported max accepted")
	}
	h.provider = settings.ActiveProviderSettings{Kind: settings.ProviderKindAnthropicAPI, Model: "claude-opus-5-6"}
	h.model = h.provider.Model
	msg = &api.MessageRequest{}
	if err := h.applyEffort(msg, "max"); err != nil || msg.OutputConfig == nil || msg.OutputConfig.Effort != "max" {
		t.Fatal("adaptive effort", msg, err)
	}
}

func setupWorkflowGit(t *testing.T, cwd string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "commit.gpgsign=false", "-c", "user.name=test", "-c", "user.email=test@test", "commit", "--allow-empty", "-m", "initial"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = cwd
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
}

func TestDesktopWorkflowWorktree(t *testing.T) {
	srv, _ := newTestServer(t, Options{})
	defer srv.runCancel()
	cwd := srv.opts.Cwd
	setupWorkflowGit(t, cwd)
	var spec agent.SubAgentSpec
	if _, err := isolateWorkflow(t.Context(), cwd, 1, &spec); err == nil {
		t.Fatal("untrusted tree created")
	}
	if err := globalconfig.SetTrusted(cwd); err != nil {
		t.Fatal(err)
	}
	tree, err := isolateWorkflow(t.Context(), cwd, 1, &spec)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Cwd != tree.Path || spec.ScopeTools == nil || !spec.DisableModeTools {
		t.Fatal("child not isolated")
	}
	parent := tool.NewRegistry()
	parent.Register(filewritetool.New())
	parent.Register(filereadtool.New())
	parent.Register(&chatWorkflow{})
	reg := spec.ScopeTools(parent)
	if len(reg.All()) != 2 {
		t.Fatal("unexpected tools", reg.All())
	}
	writer, ok := reg.Lookup("Write")
	if !ok {
		t.Fatal("write missing")
	}
	write := func(path string, wantError bool) {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"file_path": path, "content": "new"})
		res, err := writer.Execute(t.Context(), raw)
		if err != nil || res.IsError != wantError {
			t.Fatalf("write %s: %+v %v", path, res, err)
		}
	}
	write("../outside", true)
	write(filepath.Join(cwd, "main"), true)
	write(".git", true)
	if os.Symlink(cwd, filepath.Join(tree.Path, "out")) == nil {
		write("out/main", true)
	}
	write("result.txt", false)
	var result workflow.AgentResult
	tree.finish(t.Context(), &result)
	if data, err := os.ReadFile(filepath.Join(tree.Path, "result.txt")); err != nil || string(data) != "new" || !strings.Contains(result.Note, tree.Path) {
		t.Fatal("missing changes", err, result)
	}
	if _, err := os.Stat(filepath.Join(cwd, "result.txt")); !os.IsNotExist(err) {
		t.Fatal("changed main checkout")
	}
	clean, err := isolateWorkflow(t.Context(), cwd, 1, &spec)
	if err != nil || clean.Path == tree.Path {
		t.Fatal("collision", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var finished workflow.AgentResult
	clean.finish(ctx, &finished)
	if _, err := os.Stat(clean.Path); !os.IsNotExist(err) || finished.Err != nil || finished.Note != "" {
		t.Fatal("clean worktree retained after cancel", err, finished)
	}
}

func TestDesktopWorkflowOverrideWire(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	setupWorkflowGit(t, srv.opts.Cwd)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Effort string `json:"reasoning_effort"`
			Tools  []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Effort != "high" || len(req.Tools) == 0 {
			t.Errorf("reasoning or tools missing %+v", req)
		}
		for _, def := range req.Tools {
			switch def.Function.Name {
			case "Read", "Write", "Edit":
			default:
				t.Errorf("unscoped tool %s", def.Function.Name)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"isolated\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	writeConduitConfig(t, fmt.Sprintf(`{"providers":{"openai-compatible.no-auth:fixture.fixture":{"kind":"openai-compatible","baseURL":%q,"credential":"no-auth:fixture","model":"fixture"}}}`, provider.URL+"/v1"))
	id := createSession(t, ts, map[string]any{"provider": "openai-compatible.no-auth:fixture.fixture", "model": "fixture"}, "")
	st := srv.hub.get(id)
	if err := globalconfig.SetTrusted(st.cwd); err != nil {
		t.Fatal(err)
	}
	entry, err := srv.runner.(*AgentRunner).entryFor(t.Context(), RunRequest{Cwd: st.cwd, SessionID: id, state: st})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/sessions/" + id + "/activity/workflows"
	modes := orchestration{Isolation: "worktree", Effort: "high"}
	if code, body := postJSON(t, ts, http.MethodPost, path, map[string]any{"modes": modes, "consent": true}, "", nil); code != http.StatusOK {
		t.Fatal(code, string(body))
	}
	inherited := entry.lp.GetThinkingBudget()
	host, ok := entry.reg.Lookup("Workflow")
	if !ok {
		t.Fatal("missing workflow")
	}
	raw, _ := json.Marshal(map[string]string{"script": "export const meta = {name:'isolated',description:'test'}\nreturn await agent('Answer', {effort:'low'})"})
	result, err := host.Execute(t.Context(), raw)
	if err != nil || result.IsError || !strings.Contains(fmt.Sprint(result.Content), "isolated") {
		t.Fatal(result, err)
	}
	if entry.lp.GetThinkingBudget() != inherited {
		t.Fatal("child effort escaped its scope")
	}
}
