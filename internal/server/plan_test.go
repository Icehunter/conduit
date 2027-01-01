package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/permissions"
)

func TestDesktopPlanTurns(t *testing.T) {
	runner := &AgentRunner{}
	srv, ts := newTestServer(t, Options{Runner: runner})
	defer srv.runCancel()
	type observation struct {
		body     string
		mode     permissions.Mode
		decision permissions.Decision
	}
	observed := make(chan observation, 8)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		runner.mu.Lock()
		for _, entry := range runner.loops {
			observed <- observation{string(body), entry.gate.Mode(), entry.gate.Check("Edit", "example.txt")}
		}
		runner.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"reply\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	configure := func(mode permissions.Mode) {
		t.Helper()
		writeConduitConfig(t, fmt.Sprintf(`{"permissions":{"defaultMode":%q},"providers":{"openai-compatible.no-auth:fixture.fixture":{"kind":"openai-compatible","model":"fixture","credential":"no-auth:fixture","baseURL":%q}}}`, mode, provider.URL+"/v1"))
	}
	configure(permissions.ModeDefault)
	id := createSession(t, ts, map[string]string{"model": "fixture", "provider": "openai-compatible.no-auth:fixture.fixture"}, "")
	feed := openSSE(t, ts, id)
	defer feed.cancel()
	for _, tc := range []struct {
		configured permissions.Mode
		plan       bool
		effective  permissions.Mode
		decision   permissions.Decision
	}{
		{permissions.ModeDefault, true, permissions.ModePlan, permissions.DecisionDeny},
		{permissions.ModeDefault, false, permissions.ModeDefault, permissions.DecisionAsk},
		{permissions.ModePlan, false, permissions.ModePlan, permissions.DecisionDeny},
		{permissions.ModeCouncil, true, permissions.ModeCouncil, permissions.DecisionDeny},
	} {
		configure(tc.configured)
		req := map[string]any{"content": "review this file", "plan": tc.plan}
		if code, data := postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages", req, "", nil); code != 202 {
			t.Fatalf("send %d %s", code, data)
		}
		for {
			ev := feed.next(t)
			if ev.Type == EventError {
				t.Fatal(ev.Message)
			}
			if ev.Type == EventSessionUpdated {
				break
			}
		}
		select {
		case got := <-observed:
			if got.mode != tc.effective || got.decision != tc.decision || strings.Contains(got.body, "# Plan Mode Active") != (tc.effective == permissions.ModePlan) || strings.Contains(got.body, "# Council Mode Active") != (tc.effective == permissions.ModeCouncil) {
				t.Fatalf("config %s plan=%t: mode %s decision %d or unexpected system directive", tc.configured, tc.plan, got.mode, got.decision)
			}
		default:
			t.Fatal("no model request")
		}
		runner.mu.Lock()
		e := runner.loops[id]
		runner.mu.Unlock()
		if e.gate.Mode() != tc.configured || len(e.lp.SystemOverlay()) != 0 || len(e.lp.ModeDirective()) != 0 {
			t.Fatal("turn left a temporary gate mode or system directive behind")
		}
	}
}
