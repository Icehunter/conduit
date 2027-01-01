package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/session"
)

// TestSessionLifecycle covers the contract's session endpoints end to end:
// create (201 {id}), list, transcript, and delete (204), including the error
// paths.
func TestSessionLifecycle(t *testing.T) {
	stub := &stubRunner{runs: make(chan RunRequest, 4)}
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		// Simulate what the real runner persists: the assistant reply.
		sess := session.FromFile(sessionPath(req.Cwd, req.SessionID))
		if err := sess.AppendMessage(api.Message{
			Role:    "assistant",
			Content: []api.ContentBlock{{Type: "text", Text: "ok"}},
		}); err != nil {
			return err
		}
		emit(Event{Type: EventMessageStart, MessageID: "assistant-1", Role: "assistant"})
		emit(Event{Type: EventMessageDelta, MessageID: "assistant-1", Text: "ok"})
		emit(Event{Type: EventMessageComplete, MessageID: "assistant-1", Content: "ok"})
		return nil
	})
	srv, ts := newTestServer(t, Options{Runner: stub})

	t.Run("empty list", func(t *testing.T) {
		var out []sessionSummary
		status, data := postJSON(t, ts, http.MethodGet, "/api/sessions", nil, "", &out)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		if len(out) != 0 {
			t.Fatalf("list = %+v, want empty", out)
		}
	})

	t.Run("create and list", func(t *testing.T) {
		id := createSession(t, ts, map[string]any{}, "")
		var out []sessionSummary
		status, data := postJSON(t, ts, http.MethodGet, "/api/sessions", nil, "", &out)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		if len(out) != 1 || out[0].ID != id {
			t.Fatalf("list = %+v, want one session %s", out, id)
		}
		if out[0].UpdatedAt == "" {
			t.Errorf("list row updatedAt is empty")
		}
		if out[0].Cwd == "" {
			t.Errorf("list row cwd is empty")
		}
	})

	t.Run("new session transcript is empty", func(t *testing.T) {
		id := createSession(t, ts, map[string]any{}, "")
		var out []transcriptMessage
		status, data := postJSON(t, ts, http.MethodGet, "/api/sessions/"+id+"/messages", nil, "", &out)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		if len(out) != 0 {
			t.Fatalf("transcript = %+v, want empty", out)
		}
	})

	t.Run("create with explicit cwd", func(t *testing.T) {
		other := t.TempDir()
		var out struct {
			ID string `json:"id"`
		}
		status, data := postJSON(t, ts, http.MethodPost, "/api/sessions", map[string]any{"cwd": other}, "", &out)
		if status != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", status, data)
		}
		path := sessionPath(other, out.ID)
		if _, err := os.Stat(filepath.Dir(path)); err != nil {
			t.Errorf("project dir for %s not created: %v", other, err)
		}
	})

	t.Run("create with missing cwd", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "nope")
		status, data := postJSON(t, ts, http.MethodPost, "/api/sessions", map[string]any{"cwd": missing}, "", nil)
		if status != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", status, data)
		}
	})

	t.Run("message round trip", func(t *testing.T) {
		id := createSession(t, ts, map[string]any{}, "")
		stream := openSSE(t, ts, id)

		var accepted struct {
			MessageID string `json:"messageId"`
		}
		status, data := postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages",
			map[string]any{"content": "hello agent"}, "", &accepted)
		if status != http.StatusAccepted {
			t.Fatalf("post message status = %d, want 202 (body: %s)", status, data)
		}
		if accepted.MessageID == "" {
			t.Fatalf("202 body has no messageId: %s", data)
		}

		// The run's events reach the SSE stream, ending with the server's
		// session.updated.
		for i, want := range []string{EventMessageStart, EventMessageDelta, EventMessageComplete, EventSessionUpdated} {
			ev := stream.next(t)
			if ev.Type != want {
				t.Fatalf("event %d type = %q, want %q", i, ev.Type, want)
			}
		}

		// The transcript carries the user message under the 202's id and the
		// assistant reply after the run persisted it.
		var msgs []transcriptMessage
		status, data = postJSON(t, ts, http.MethodGet, "/api/sessions/"+id+"/messages", nil, "", &msgs)
		if status != http.StatusOK {
			t.Fatalf("transcript status = %d, want 200 (body: %s)", status, data)
		}
		if len(msgs) < 2 {
			t.Fatalf("transcript = %+v, want user + assistant messages", msgs)
		}
		if msgs[0].Role != "user" || msgs[0].Content != "hello agent" {
			t.Errorf("transcript[0] = %+v, want user message %q", msgs[0], "hello agent")
		}
		if msgs[0].ID != accepted.MessageID {
			t.Errorf("transcript[0] id = %q, want the 202 messageId %q", msgs[0].ID, accepted.MessageID)
		}
		if msgs[0].CreatedAt == "" {
			t.Errorf("transcript[0] createdAt is empty")
		}
		if msgs[1].Role != "assistant" {
			t.Errorf("transcript[1] role = %q, want assistant", msgs[1].Role)
		}
	})

	t.Run("post message errors", func(t *testing.T) {
		id := createSession(t, ts, map[string]any{}, "")
		status, data := postJSON(t, ts, http.MethodPost, "/api/sessions/nope-not-here/messages",
			map[string]any{"content": "hi"}, "", nil)
		if status != http.StatusNotFound {
			t.Errorf("unknown session status = %d, want 404 (body: %s)", status, data)
		}
		status, data = postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages",
			map[string]any{"content": "  "}, "", nil)
		if status != http.StatusBadRequest {
			t.Errorf("blank content status = %d, want 400 (body: %s)", status, data)
		}
		status, data = postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages",
			nil, "", nil)
		if status != http.StatusBadRequest {
			t.Errorf("missing body status = %d, want 400 (body: %s)", status, data)
		}
	})

	t.Run("delete", func(t *testing.T) {
		id := createSession(t, ts, map[string]any{}, "")
		status, data := postJSON(t, ts, http.MethodDelete, "/api/sessions/"+id, nil, "", nil)
		if status != http.StatusNoContent {
			t.Fatalf("delete status = %d, want 204 (body: %s)", status, data)
		}
		status, _ = postJSON(t, ts, http.MethodGet, "/api/sessions/"+id+"/messages", nil, "", nil)
		if status != http.StatusNotFound {
			t.Errorf("transcript after delete status = %d, want 404", status)
		}
		status, _ = postJSON(t, ts, http.MethodDelete, "/api/sessions/"+id, nil, "", nil)
		if status != http.StatusNotFound {
			t.Errorf("second delete status = %d, want 404", status)
		}
	})

	t.Run("delete session with transcript file removes it", func(t *testing.T) {
		id := createSession(t, ts, map[string]any{"model": "claude-test"}, "")
		path := sessionPath(srv.Cwd(), id)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("model-recording create did not write a transcript: %v", err)
		}
		status, _ := postJSON(t, ts, http.MethodDelete, "/api/sessions/"+id, nil, "", nil)
		if status != http.StatusNoContent {
			t.Fatalf("delete status = %d, want 204", status)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("transcript file still exists after delete (stat err = %v)", err)
		}
	})
}

// TestPostMessageConflict covers the busy rule: a second prompt while a run
// is in flight is a 409, and the first run's permission request is still
// answerable.
func TestPostMessageConflict(t *testing.T) {
	stub := &stubRunner{runs: make(chan RunRequest, 4)}
	release := make(chan struct{})
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		allow, _ := req.Ask(ctx, "Bash", "git status")
		emit(Event{Type: EventMessageComplete, MessageID: req.MessageID, Content: map[bool]string{true: "allowed", false: "denied"}[allow]})
		<-release
		return nil
	})
	_, ts := newTestServer(t, Options{Runner: stub})
	id := createSession(t, ts, map[string]any{}, "")
	stream := openSSE(t, ts, id)

	status, data := postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages",
		map[string]any{"content": "first"}, "", nil)
	if status != http.StatusAccepted {
		t.Fatalf("first post status = %d, want 202 (body: %s)", status, data)
	}
	// The run is now blocked inside the permission gate.
	ev := stream.next(t)
	if ev.Type != EventPermissionRequest {
		t.Fatalf("first event = %+v, want permission.request", ev)
	}
	status, data = postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages",
		map[string]any{"content": "second"}, "", nil)
	if status != http.StatusConflict {
		t.Fatalf("second post status = %d, want 409 (body: %s)", status, data)
	}
	var body struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("decode 409 body %q: %v", data, err)
	}
	if body.Error.Type != "conflict" {
		t.Errorf("409 error type = %q, want conflict", body.Error.Type)
	}
	// Answer the first run's permission request so it can finish, then let
	// the script return.
	status, data = postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/permissions/"+ev.RequestID,
		map[string]any{"behavior": "allow"}, "", nil)
	if status != http.StatusOK {
		t.Fatalf("answer status = %d, want 200 (body: %s)", status, data)
	}
	close(release)
	// The resolved event, the run's completion, then the server's terminal
	// session.updated.
	if ev = stream.next(t); ev.Type != EventPermissionResolved || ev.Behavior != BehaviorAllow {
		t.Fatalf("event after answer = %+v, want permission.resolved allow", ev)
	}
	if ev = stream.next(t); ev.Type != EventMessageComplete {
		t.Fatalf("event after release = %+v, want message.complete", ev)
	}
	if ev = stream.next(t); ev.Type != EventSessionUpdated {
		t.Fatalf("terminal event = %+v, want session.updated", ev)
	}
}

// TestPermissionAllowDeny covers the contract's permission endpoints: the
// gate emits permission.request, POST answers it (200), the run unblocks,
// and permission.resolved reports the behavior. Deny maps to the loop's
// denied-tool path; unknown requests are 404; bad behaviors are 400.
func TestPermissionAllowDeny(t *testing.T) {
	tests := []struct {
		name      string
		behavior  string
		wantAllow bool
	}{
		{"allow", BehaviorAllow, true},
		{"deny", BehaviorDeny, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := &stubRunner{runs: make(chan RunRequest, 4)}
			asked := make(chan RunRequest, 4)
			stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
				asked <- req
				allow, always := req.Ask(ctx, "Bash", "git status")
				if always {
					emit(Event{Type: EventError, Message: "alwaysAllow should be false via HTTP"})
				}
				emit(Event{Type: EventMessageComplete, MessageID: req.MessageID, Content: map[bool]string{true: "allowed", false: "denied"}[allow]})
				return nil
			})
			_, ts := newTestServer(t, Options{Runner: stub})
			id := createSession(t, ts, map[string]any{}, "")
			stream := openSSE(t, ts, id)

			status, data := postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages",
				map[string]any{"content": "run git"}, "", nil)
			if status != http.StatusAccepted {
				t.Fatalf("post status = %d, want 202 (body: %s)", status, data)
			}

			reqEv := stream.next(t)
			if reqEv.Type != EventPermissionRequest {
				t.Fatalf("first event = %+v, want permission.request", reqEv)
			}
			if reqEv.RequestID == "" || reqEv.ToolName != "Bash" {
				t.Errorf("permission.request = %+v, want requestId and toolName Bash", reqEv)
			}
			if string(reqEv.Input) != `"git status"` {
				t.Errorf("permission.request input = %s, want the loop's display string as JSON", reqEv.Input)
			}
			if reqEv.Description == "" {
				t.Errorf("permission.request description is empty")
			}

			// The run is blocked: no further events until the answer.
			if ev, ok := stream.tryNext(); ok {
				t.Errorf("unexpected event while unanswered: %+v", ev)
			}

			status, data = postJSON(t, ts, http.MethodPost,
				"/api/sessions/"+id+"/permissions/"+reqEv.RequestID,
				map[string]any{"behavior": tt.behavior, "reason": "test"}, "", nil)
			if status != http.StatusOK {
				t.Fatalf("answer status = %d, want 200 (body: %s)", status, data)
			}

			resolved := stream.next(t)
			if resolved.Type != EventPermissionResolved || resolved.RequestID != reqEv.RequestID || resolved.Behavior != tt.behavior {
				t.Fatalf("resolved event = %+v, want %s for %s", resolved, tt.behavior, reqEv.RequestID)
			}
			done := stream.next(t)
			if done.Type != EventMessageComplete {
				t.Fatalf("event after answer = %+v, want message.complete", done)
			}
			wantContent := "denied"
			if tt.wantAllow {
				wantContent = "allowed"
			}
			if done.Content != wantContent {
				t.Errorf("run saw allow = %v, want %v", done.Content == "allowed", tt.wantAllow)
			}
			// The server's terminal session.updated follows.
			updated := stream.next(t)
			if updated.Type != EventSessionUpdated || updated.ID != id {
				t.Fatalf("terminal event = %+v, want session.updated for %s", updated, id)
			}

			// Answering twice 404s: the request is gone.
			status, _ = postJSON(t, ts, http.MethodPost,
				"/api/sessions/"+id+"/permissions/"+reqEv.RequestID,
				map[string]any{"behavior": "allow"}, "", nil)
			if status != http.StatusNotFound {
				t.Errorf("re-answer status = %d, want 404", status)
			}
		})
	}
}

// TestPermissionErrors covers the error paths of the answer endpoint:
// unknown request id, invalid behavior, and a session with no live run.
func TestPermissionErrors(t *testing.T) {
	stub := &stubRunner{runs: make(chan RunRequest, 4)}
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error { return nil })
	_, ts := newTestServer(t, Options{Runner: stub})
	id := createSession(t, ts, map[string]any{}, "")

	t.Run("unknown request id", func(t *testing.T) {
		status, data := postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/permissions/nope",
			map[string]any{"behavior": "allow"}, "", nil)
		if status != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", status, data)
		}
	})

	t.Run("invalid behavior", func(t *testing.T) {
		// Start a run that blocks on the gate so a request is pending.
		blocked := &stubRunner{}
		release := make(chan struct{})
		blocked.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
			req.Ask(ctx, "Bash", "ls")
			close(release)
			return nil
		})
		_, ts2 := newTestServer(t, Options{Runner: blocked})
		id2 := createSession(t, ts2, map[string]any{}, "")
		stream := openSSE(t, ts2, id2)
		postJSON(t, ts2, http.MethodPost, "/api/sessions/"+id2+"/messages", map[string]any{"content": "go"}, "", nil)
		ev := stream.next(t)
		if ev.Type != EventPermissionRequest {
			t.Fatalf("first event = %+v, want permission.request", ev)
		}
		status, data := postJSON(t, ts2, http.MethodPost, "/api/sessions/"+id2+"/permissions/"+ev.RequestID,
			map[string]any{"behavior": "maybe"}, "", nil)
		if status != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", status, data)
		}
		// The valid answer still works after the rejected one.
		status, _ = postJSON(t, ts2, http.MethodPost, "/api/sessions/"+id2+"/permissions/"+ev.RequestID,
			map[string]any{"behavior": "allow"}, "", nil)
		if status != http.StatusOK {
			t.Fatalf("valid answer status = %d, want 200", status)
		}
		<-release
	})

	t.Run("unknown session", func(t *testing.T) {
		status, _ := postJSON(t, ts, http.MethodPost, "/api/sessions/nope/permissions/x",
			map[string]any{"behavior": "allow"}, "", nil)
		if status != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", status)
		}
	})
}

// TestSubAgentPermission covers the sub-agent bubble-up path: a deny from
// the HTTP API maps to SubAgentPermDeny and an allow to SubAgentPermAllowOnce.
func TestSubAgentPermission(t *testing.T) {
	stub := &stubRunner{runs: make(chan RunRequest, 4)}
	verdicts := make(chan agent.SubAgentPermVerdict, 4)
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		v := req.AskSubAgent(ctx, "helper", "Bash", "make test")
		verdicts <- v
		emit(Event{Type: EventMessageComplete, MessageID: req.MessageID, Content: "done"})
		return nil
	})
	_, ts := newTestServer(t, Options{Runner: stub})
	id := createSession(t, ts, map[string]any{}, "")
	stream := openSSE(t, ts, id)

	postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages", map[string]any{"content": "go"}, "", nil)
	ev := stream.next(t)
	if ev.Type != EventPermissionRequest {
		t.Fatalf("first event = %+v, want permission.request", ev)
	}
	if ev.ToolName != "Bash" {
		t.Errorf("toolName = %q, want Bash", ev.ToolName)
	}
	postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/permissions/"+ev.RequestID,
		map[string]any{"behavior": "deny"}, "", nil)
	if v := <-verdicts; v != agent.SubAgentPermDeny {
		t.Errorf("deny verdict = %v, want SubAgentPermDeny", v)
	}
	// Drain the first run's remaining events.
	for _, want := range []string{EventPermissionResolved, EventMessageComplete, EventSessionUpdated} {
		if got := stream.next(t); got.Type != want {
			t.Fatalf("first run event = %+v, want %s", got, want)
		}
	}

	// Second run: allow.
	postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages", map[string]any{"content": "go again"}, "", nil)
	ev = stream.next(t)
	if ev.Type != EventPermissionRequest {
		t.Fatalf("first event of second run = %+v, want permission.request", ev)
	}
	postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/permissions/"+ev.RequestID,
		map[string]any{"behavior": "allow"}, "", nil)
	if v := <-verdicts; v != agent.SubAgentPermAllowOnce {
		t.Errorf("allow verdict = %v, want SubAgentPermAllowOnce", v)
	}
}

// TestRunErrorEmitsErrorEvent covers the contract's error event: a run that
// fails reports {"type":"error","message":...} on the stream. (The stub
// runner emits contract events directly; the LoopEvent mapping itself is
// covered by TestEventMapperFullTurn and friends.)
func TestRunErrorEmitsErrorEvent(t *testing.T) {
	stub := &stubRunner{runs: make(chan RunRequest, 4)}
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		emit(Event{Type: EventMessageDelta, MessageID: "m1", Text: "half a sentence"})
		return errStub("provider exploded")
	})
	_, ts := newTestServer(t, Options{Runner: stub})
	id := createSession(t, ts, map[string]any{}, "")
	stream := openSSE(t, ts, id)

	postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages", map[string]any{"content": "go"}, "", nil)
	ev := stream.next(t)
	if ev.Type != EventMessageDelta || ev.Text != "half a sentence" {
		t.Fatalf("first event = %+v, want the emitted delta", ev)
	}
	errEv := stream.next(t)
	if errEv.Type != EventError || errEv.Message != "provider exploded" {
		t.Fatalf("error event = %+v, want error %q", errEv, "provider exploded")
	}
}

type errStub string

func (e errStub) Error() string { return string(e) }
