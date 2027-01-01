package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/pendingedits"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/tools/planmodetool"
)

func nextDecision(t *testing.T, feed *sseStream, kind string) Event {
	t.Helper()
	for {
		ev := feed.next(t)
		switch ev.Type {
		case EventPermissionRequest:
			if ev.Decision == nil || ev.Decision.Kind != kind || ev.Decision.RunID == "" {
				t.Fatalf("expected %s, got %+v", kind, ev)
			}
			return ev
		case EventSessionUpdated, EventError:
			t.Fatalf("unexpected event %+v", ev)
		}
	}
}

func TestDesktopDecisions(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sample.txt")
	stub := &stubRunner{runs: make(chan RunRequest, 8)}
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		got := desktopAskUser().Ask(ctx, "Pick two", nil, true)
		if !slices.Equal(got, []string{"one", "two"}) {
			t.Errorf("answers: %v", got)
		}
		return reviewEdit(ctx, pendingedits.Entry{Path: file, NewContent: []byte("hello\n"), ToolName: "Write"})
	})
	srv, ts := newTestServer(t, Options{Runner: stub})
	defer srv.runCancel()
	writeConduitConfig(t, routingFixture)
	id := createSession(t, ts, map[string]string{"provider": "openai-compatible.no-auth:fixture.fixture", "model": "fixture"}, "")
	path := "/api/sessions/" + id
	feed := openSSE(t, ts, id)
	defer feed.cancel()
	post := func(route string, req any, want int) {
		t.Helper()
		if status, data := postJSON(t, ts, "POST", path+route, req, "", nil); status != want {
			t.Fatalf("%s returned %d %s", route, status, data)
		}
	}
	post("/messages", postMessageRequest{Content: "begin"}, 202)
	question := nextDecision(t, feed, "question")
	answer := permissionAnswerRequest{Behavior: "allow", RunID: "stale", Answers: []string{"one", "two"}}
	route := "/permissions/" + question.RequestID
	post(route, answer, 404)
	answer.RunID = question.Decision.RunID
	post(route, answer, 200)
	post(route, answer, 404)
	edit := nextDecision(t, feed, "edit")
	if _, err := os.Stat(file); err == nil || !strings.Contains(edit.Decision.Text, "+hello") {
		t.Fatalf("bad preview %+v", edit)
	}
	post("/permissions/"+edit.RequestID, permissionAnswerRequest{Behavior: "allow", RunID: edit.Decision.RunID}, 200)
	for feed.next(t).Type != EventSessionUpdated {
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "hello\n" {
		t.Fatalf("file=%q err=%v", data, err)
	}
}

func TestDesktopPlanDecision(t *testing.T) {
	runner := &AgentRunner{}
	srv, ts := newTestServer(t, Options{Runner: runner})
	defer srv.runCancel()
	writeConduitConfig(t, routingFixture)
	id := createSession(t, ts, map[string]string{"provider": "openai-compatible.no-auth:fixture.fixture", "model": "fixture"}, "")
	st := srv.hub.get(id)
	req := RunRequest{SessionID: id, Cwd: st.cwd, MessageID: "plan"}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), decisionKey{}, decisionScope{srv, st, req.MessageID}))
	defer cancel()
	entry, err := runner.entryFor(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	defer entry.applyTurnMode(true)()
	enablePlanDecision(entry)
	if entry.gate.Check("ExitPlanMode", "") != permissions.DecisionAllow || entry.gate.Clone().Check("ExitPlanMode", "") != permissions.DecisionDeny || entry.gate.Check("Write", "main.go") != permissions.DecisionDeny {
		t.Fatal("plan review must be root-only and read-only")
	}
	tool, ok := entry.reg.Lookup("ExitPlanMode")
	if !ok {
		t.Fatal("ExitPlanMode missing")
	}
	feed := openSSE(t, ts, id)
	defer feed.cancel()
	result := make(chan planmodetool.PlanApprovalDecision, 1)
	go func() { result <- tool.(*planmodetool.ExitPlanMode).AskApprove(ctx, "First step") }()
	ev := nextDecision(t, feed, "plan")
	if !st.answerPerm(ev.RequestID, permAnswer{runID: "plan", allow: true, behavior: "allow"}) {
		t.Fatal("answer failed")
	}
	if d := <-result; !d.Approved || d.Mode != permissions.ModeDefault {
		t.Fatalf("unexpected mode %+v", d)
	}
	go func() { result <- tool.(*planmodetool.ExitPlanMode).AskApprove(ctx, "Second step") }()
	nextDecision(t, feed, "plan")
	cancel()
	if d := <-result; d.Approved {
		t.Fatal("cancel approved")
	}
}

func TestDesktopCouncil(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"r","object":"chat.completion","model":"fixture","choices":[{"index":0,"message":{"role":"assistant","content":"AGREE with proposal"},"finish_reason":"stop"}]}`))
	}))
	defer provider.Close()
	srv, ts := newTestServer(t, Options{Runner: &AgentRunner{}})
	defer srv.runCancel()
	writeConduitConfig(t, fmt.Sprintf(`{"providers":{
 "openai-compatible.no-auth:fixture.one":{"kind":"openai-compatible","credential":"no-auth:fixture","model":"one","baseURL":%[1]q},
 "openai-compatible.no-auth:fixture.two":{"kind":"openai-compatible","credential":"no-auth:fixture","model":"two","baseURL":%[1]q}
 },"councilProviders":["provider:openai-compatible.no-auth:fixture.one","provider:openai-compatible.no-auth:fixture.two"]}`, provider.URL+"/v1"))
	id := createSession(t, ts, map[string]string{"provider": "openai-compatible.no-auth:fixture.one", "model": "one"}, "")
	feed := openSSE(t, ts, id)
	defer feed.cancel()
	path := "/api/sessions/" + id
	if code, data := postJSON(t, ts, "POST", path+"/messages", postMessageRequest{Content: "/council discuss"}, "", nil); code != 202 {
		t.Fatalf("%d %s", code, data)
	}
	ev := nextDecision(t, feed, "council")
	if !srv.hub.get(id).answerPerm(ev.RequestID, permAnswer{runID: ev.Decision.RunID, behavior: "allow", allow: true}) {
		t.Fatal("consent failed")
	}
	var phases []string
	var text string
	for {
		event := feed.next(t)
		if event.Type == EventSessionUpdated {
			break
		}
		if event.Type == EventError {
			t.Fatal(event.Message)
		}
		if event.Progress != nil {
			phases = append(phases, event.Progress.Phase)
		}
		if event.Type == EventMessageComplete {
			text = event.Content
		}
	}
	if len(phases) < 4 || text != "AGREE with proposal" {
		t.Fatalf("phases=%v text=%s", phases, text)
	}
}
