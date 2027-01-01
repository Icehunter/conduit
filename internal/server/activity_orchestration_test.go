package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/team"
	"github.com/icehunter/conduit/internal/tools/sendmessagetool"
	"github.com/icehunter/conduit/internal/workflow"
)

func TestDesktopWorkflowNamedAndTrust(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	a, b := createSession(t, ts, map[string]string{}, ""), createSession(t, ts, map[string]string{}, "")
	st := srv.hub.get(a)
	dir := filepath.Join(st.cwd, ".claude", "workflows")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{
		"inner": `export const meta = { name: 'inner', description: 'inside' }
return {answer: args.n}`,
		"outer": `export const meta = { name: 'outer', description: 'outside' }
return await workflow('inner', {n:args.n})`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".js"), []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
	}
	host := &chatWorkflow{cwd: st.cwd, activity: st.activity}
	input := json.RawMessage(`{"name":"outer","args":{"n":42}}`)
	if res, err := host.Execute(t.Context(), input); err != nil || !res.IsError {
		t.Fatal("untrusted workflow", res, err)
	}
	path := "/api/sessions/" + a + "/activity/workflows"
	modes := map[string]any{"modes": orchestration{Teams: true, Ultracode: true, Coordinator: true}, "consent": true}
	if code, _ := postJSON(t, ts, "POST", path, modes, "", nil); code != 403 {
		t.Fatal("untrusted modes", code)
	}
	if err := globalconfig.SetTrusted(st.cwd); err != nil {
		t.Fatal(err)
	}
	if code, _ := postJSON(t, ts, "POST", path, modes, "", nil); code != 200 {
		t.Fatal("modes", code)
	}
	if !st.activity.modes().Teams || srv.hub.get(b).activity.modes().Teams {
		t.Fatal("chat isolation")
	}
	if _, err := host.ResolveWorkflow(t.Context(), workflow.WorkflowRef{ScriptPath: "/tmp/no.js"}); err == nil {
		t.Fatal("read arbitrary path")
	}
	if res, err := host.Execute(t.Context(), input); err != nil || res.IsError {
		t.Fatal("nested workflow", res, err)
	}
	rows := st.activity.workflowRows()
	if len(rows) != 1 || rows[0].Status != "completed" || !strings.Contains(rows[0].Output, "42") {
		t.Fatalf("workflow %#v", rows)
	}
}

func TestDesktopTeamScope(t *testing.T) {
	a, b := team.NewTurn(t.Context(), "a"), team.NewTurn(t.Context(), "b")
	msg := sendmessagetool.NewFor("worker", a.Team)
	data := json.RawMessage(`{"recipient":"lead","message":"done"}`)
	if res, err := msg.Execute(b.Context, data); err != nil || !res.IsError {
		t.Fatal("cross-chat access", res, err)
	}
	if res, err := msg.Execute(a.Context, data); err != nil || res.IsError {
		t.Fatal("send", res, err)
	}
	select {
	case m := <-a.Team.LeadInbox():
		if m.Text != "done" {
			t.Fatal(m)
		}
	default:
		t.Fatal("missing response")
	}
}

func TestDesktopTeamAndContractExecution(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	calls := make(chan struct{}, 3)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case calls <- struct{}{}:
		default:
			t.Error("extra call")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"n\\\":42}\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	writeConduitConfig(t, fmt.Sprintf(`{"providers":{"openai-compatible.no-auth:fixture.fixture-model":{"kind":"openai-compatible","baseURL":%q,"credential":"no-auth:fixture","model":"fixture-model"}}}`, provider.URL+"/v1"))
	id := createSession(t, ts, map[string]any{"provider": "openai-compatible.no-auth:fixture.fixture-model", "model": "fixture-model"}, "")
	st := srv.hub.get(id)
	if err := globalconfig.SetTrusted(st.cwd); err != nil {
		t.Fatal(err)
	}
	req := RunRequest{Cwd: st.cwd, SessionID: id, state: st}
	runner, ok := srv.runner.(*AgentRunner)
	if !ok {
		t.Fatal("missing runner")
	}
	entry, err := runner.entryFor(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	st.activity.orchestration = orchestration{Teams: true, Coordinator: true, Ultracode: true}
	req.Prompt = "check the project"
	if err := entry.sess.AppendMessage(api.Message{Role: "user", Content: []api.ContentBlock{{Type: "text", Text: req.Prompt}}}); err != nil {
		t.Fatal(err)
	}
	if err := runner.Run(t.Context(), req, func(Event) {}); err != nil {
		t.Fatalf("team turn failed: %v", err)
	}
	select {
	case <-calls:
	default:
		t.Fatal("missing synchronous provider request")
	}
	ctx, finish := entry.orchestrate(t.Context(), req)
	defer finish()
	task, ok := entry.reg.Lookup("Task")
	if !ok {
		t.Fatal("missing Task")
	}
	structured := json.RawMessage(`{"prompt":"answer","output_schema":{"type":"object","required":["n"]}}`)
	res, err := task.Execute(ctx, structured)
	if err != nil || res.IsError || !strings.Contains(fmt.Sprint(res.Content), "42") {
		t.Fatal(res, err)
	}
	select {
	case <-calls:
	default:
		t.Fatal("missing synchronous provider request")
	}
	res, err = task.Execute(ctx, json.RawMessage(`{"name":"worker","prompt":"review"}`))
	if err != nil || res.IsError || !strings.Contains(fmt.Sprint(res.Content), "launched") {
		t.Fatal(res, err)
	}
	select {
	case <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal("teammate never reached provider")
	}
	if !st.activity.cancel(st.activity.snapshot().Agents[1].ID) {
		t.Fatal("could not stop teammate")
	}
}
