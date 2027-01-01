package server

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/session"
)

func TestDesktopCommandPreviews(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	for _, tc := range []struct {
		input, want string
		code        int
	}{
		{"/fix failing build", "failing build", 200}, {"/review 812", "812", 200}, {"/init", "AGENTS.md", 200}, {"/commit", "commit", 200}, {"/exit", "", 400}, {"/rtk discover", "", 400}, {"/logout", "", 400}, {"/config set a b", "", 400},
	} {
		var res struct{ Type, Text string }
		code, b := postJSON(t, ts, http.MethodPost, "/api/commands", map[string]string{"input": tc.input}, "", &res)
		if code != tc.code || code == 200 && (res.Type != "prompt" || !strings.Contains(res.Text, tc.want)) {
			t.Fatalf("%q => %d %s", tc.input, code, b)
		}
	}
}

func TestDesktopLocalCompaction(t *testing.T) {
	runner := &AgentRunner{}
	srv, ts := newTestServer(t, Options{Runner: runner})
	defer srv.runCancel()
	writeConduitConfig(t, routingFixture)
	id := createSession(t, ts, map[string]string{"provider": "openai-compatible.no-auth:fixture.fixture", "model": "fixture"}, "")
	req := RunRequest{SessionID: id, Cwd: srv.Cwd(), MessageID: "local", Prompt: "/compact --local preserve draft"}
	path := sessionPath(req.Cwd, id)
	chat := session.FromFile(path)
	for _, pair := range [][2]string{{"user", "prior turn"}, {"assistant", strings.Repeat("context ", 14000)}, {"user", "last question"}, {"assistant", "last answer"}} {
		if err := chat.AppendMessage(api.Message{Role: pair[0], Content: []api.ContentBlock{{Type: "text", Text: pair[1]}}}); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	req.Alive = func() bool { return false }
	if err := runner.Run(t.Context(), req, func(Event) {}); err == nil {
		t.Fatal("committed stopped turn")
	}
	req.Alive = nil
	var observed bool
	if err := runner.Run(t.Context(), req, func(e Event) {
		if e.Progress != nil && e.Progress.Compactions == 1 {
			observed = true
		}
	}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !observed || !strings.HasPrefix(string(after), string(before)) || strings.Count(string(after), session.EntryTypeCompactBoundary) != 1 {
		t.Fatalf("compaction failed %v", err)
	}
	history, err := session.LoadMessages(path)
	if err != nil || len(history) != 2 || history[1].Content[0].Text != "last answer" {
		t.Fatalf("history length %d %v", len(history), err)
	}
}
