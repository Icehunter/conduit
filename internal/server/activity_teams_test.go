package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/team"
)

func TestDesktopTeamPersistence(t *testing.T) {
	s, ts := newTestServer(t, Options{})
	defer s.runCancel()
	requests := make(chan string, 4)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"retained-answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	writeConduitConfig(t, fmt.Sprintf(`{"providers":{"openai-compatible.no-auth:fixture.fixture-model":{"kind":"openai-compatible","baseURL":%q,"credential":"no-auth:fixture","model":"fixture-model"}}}`, provider.URL+"/v1"))
	id := createSession(t, ts, map[string]any{"provider": "openai-compatible.no-auth:fixture.fixture-model", "model": "fixture-model"}, "")
	st := s.hub.get(id)
	if err := globalconfig.SetTrusted(st.cwd); err != nil {
		t.Fatal(err)
	}
	path := "/api/sessions/" + id + "/activity/workflows"
	if code, _ := postJSON(t, ts, "POST", path, map[string]any{"consent": true, "modes": orchestration{Teams: true, Coordinator: true}}, "", nil); code != 200 {
		t.Fatal(code)
	}
	runner := s.runner.(*AgentRunner)
	run := func(name, raw string) string {
		t.Helper()
		req := RunRequest{Cwd: st.cwd, SessionID: id, state: st}
		entry, err := runner.entryFor(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		ctx, finish := entry.orchestrate(t.Context(), req)
		defer finish()
		turn := team.FromTurn(ctx)
		if turn == nil {
			t.Fatal("team was not restored")
		}
		checkpoint := turn.Checkpoint
		done := make(chan error, 1)
		turn.Checkpoint = func(n, a string, r bool) error {
			err := checkpoint(n, a, r)
			done <- err
			return err
		}
		action, ok := entry.reg.Lookup(name)
		if !ok {
			t.Fatal(name)
		}
		res, err := action.Execute(ctx, json.RawMessage(raw))
		if err != nil || res.IsError {
			t.Fatal(res, err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no checkpoint")
		}
		select {
		case b := <-requests:
			return b
		default:
			t.Fatal("missing child request")
			return ""
		}
	}
	run("Task", `{"name":"worker","prompt":"original-assignment"}`)
	if newSessionState(id, t.TempDir()).activity.modes().Teams || newSessionState("other", st.cwd).activity.modes().Teams {
		t.Fatal("cross-project or cross-chat state")
	}
	runner.Forget(id)
	s.hub.remove(id)
	cold := httptest.NewRecorder()
	s.Handler().ServeHTTP(cold, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/sessions/"+id+"/activity", nil))
	if cold.Code != http.StatusOK || !strings.Contains(cold.Body.String(), `"teammates":["worker"]`) || strings.Contains(cold.Body.String(), "retained-answer") {
		t.Fatalf("cold activity: %d %s", cold.Code, cold.Body.String())
	}
	st = s.hub.get(id)
	if got := st.activity.snapshot(); !got.Modes.Coordinator || len(got.Teammates) != 1 || got.Teammates[0] != "worker" {
		t.Fatalf("restore: %+v", got)
	}
	body := run("SendMessage", `{"recipient":"worker","message":"follow-up"}`)
	for _, term := range []string{"original-assignment", "retained-answer", "follow-up"} {
		if !strings.Contains(body, term) {
			t.Fatalf("missing %q from resumed context", term)
		}
	}
	if len(requests) > 0 {
		t.Fatal("unexpected provider call")
	}
	turn := team.NewTurn(t.Context(), team.SessionName(id))
	if retired, err := st.activity.retireParked(turn, "worker"); !retired || err != nil {
		t.Fatal("retire parked teammate", err)
	}
	if len(newSessionState(id, st.cwd).activity.snapshot().Teammates) != 0 {
		t.Fatal("retired teammate restored")
	}
	if err := st.activity.setModes(orchestration{}); err != nil {
		t.Fatal(err)
	}
	if got := newSessionState(id, st.cwd).activity.snapshot(); got.Modes.Teams || len(got.Teammates) != 0 {
		t.Fatal("stale roster after disable")
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, ts.URL+"/api/sessions/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatal(resp.Status)
	}
	if _, err := os.Stat(st.activity.rosterPath()); !os.IsNotExist(err) {
		t.Fatal("team file survived deletion", err)
	}
}
