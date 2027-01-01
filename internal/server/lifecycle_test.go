package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"
)

// A tool may finish reporting after Run returns. Its callbacks belong to
// that turn, including when an already queued successor starts immediately.
func TestLateTurnCallbacks(t *testing.T) {
	stub := &stubRunner{}
	var late func(Event)
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		if req.Prompt == "first" {
			late = emit
		} else {
			emit(runProgress{RunID: req.MessageID, Phase: "Running"}.event())
			late(runProgress{RunID: "old"}.event())
			late(Event{Type: EventMessageStart, MessageID: "old"})
		}
		req.Ask(ctx, "Read", "{}")
		return ctx.Err()
	})
	srv, ts := newTestServer(t, Options{Runner: stub})
	defer srv.runsWg.Wait()
	defer srv.runCancel()
	id := createSession(t, ts, map[string]string{}, "")
	path := "/api/sessions/" + id
	feed := openSSE(t, ts, id)
	defer feed.cancel()
	post := func(url string, body, out any, want int) {
		t.Helper()
		if status, data := postJSON(t, ts, "POST", path+url, body, "", out); status != want {
			t.Fatalf("%s %d %s", url, status, data)
		}
	}
	post("/messages", postMessageRequest{Content: "first"}, nil, 202)
	first := feed.next(t)
	var next queuedPrompt
	post("/queue", postMessageRequest{Content: "next"}, &next, 202)
	post("/permissions/"+first.RequestID, permissionAnswerRequest{Behavior: "deny"}, nil, 200)
	for _, want := range []string{EventQueueUpdated, EventPermissionResolved, EventQueueUpdated, eventProgress, EventPermissionRequest} {
		if got := feed.next(t); got.Type != want {
			t.Fatalf("want %s, got %+v", want, got)
		}
	}
	rejoin := openSSE(t, ts, id)
	defer rejoin.cancel()
	if got := rejoin.next(t); got.Progress == nil || got.Progress.RunID != next.ID {
		t.Fatalf("stale replay %+v", got)
	}
	post("/stop?runId="+next.ID, nil, nil, 204)
	if feed.next(t).Type != EventPermissionResolved || feed.next(t).Type != EventSessionUpdated {
		t.Fatal("missing cancellation")
	}
}

func TestDeletedSessionClosesStreams(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	id := createSession(t, ts, map[string]string{}, "")
	st := srv.hub.get(id)
	ch := st.subscribe()
	defer st.unsubscribe(ch)
	if code, data := postJSON(t, ts, "DELETE", "/api/sessions/"+id, nil, "", nil); code != 204 {
		t.Fatalf("delete %d %s", code, data)
	}
	stale := st.subscribe()
	defer st.unsubscribe(stale)
	for _, stream := range []chan Event{ch, stale} {
		select {
		case _, ok := <-stream:
			if ok {
				t.Fatal("deleted stream still active")
			}
		default:
			t.Fatal("subscriber stranded after deletion")
		}
	}
}

func TestUnavailableSessionDoesNotRestart(t *testing.T) {
	for _, cause := range []string{"shutdown", "missing transcript"} {
		t.Run(cause, func(t *testing.T) {
			stub := &stubRunner{runs: make(chan RunRequest, 1)}
			srv, ts := newTestServer(t, Options{Runner: stub})
			defer srv.runCancel()
			id := createSession(t, ts, map[string]string{}, "")
			path := sessionPath(srv.cwd, id)
			want := 503
			if cause == "shutdown" {
				srv.runCancel()
			} else {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				want = 404
			}
			code, data := postJSON(t, ts, "POST", "/api/sessions/"+id+"/messages", postMessageRequest{Content: "unwanted"}, "", nil)
			srv.runsWg.Wait()
			if code != want || len(stub.runs) > 0 {
				t.Fatalf("message %d %s, runs=%d", code, data, len(stub.runs))
			}
			if cause == "missing transcript" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("resurrected transcript: %v", err)
				}
			}
		})
	}
}

func TestApprovalSurvivesProgressFlood(t *testing.T) {
	st := newSessionState("id", "")
	ch := st.subscribe()
	defer st.unsubscribe(ch)
	st.registerPerm("approval", &permRequest{event: Event{Type: EventPermissionRequest, RequestID: "approval"}})
	st.mu.Lock()
	for i := range 4 * eventBuffer {
		st.emitLocked(runProgress{Updated: int64(i)}.event())
	}
	st.mu.Unlock()
	if got := <-ch; got.RequestID != "approval" {
		t.Fatalf("pending approval overwritten by %s", got.Type)
	}
}

func TestCompactionNeedsSeparateTurn(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	id := createSession(t, ts, map[string]string{}, "")
	st := srv.hub.get(id)
	path := sessionPath(st.cwd, st.id)
	compact := queuedPrompt{ID: "compact", Content: "/compact preserve tests"}
	if err := compact.record(st.cwd, path); err != nil {
		t.Fatal(err)
	}
	if history, err := readTranscript(path); err != nil || len(history) != 0 {
		t.Fatalf("compact recorded as user message: %v %v", history, err)
	}
	st.queue = []queuedPrompt{compact, {ID: "steer", Steer: true, Content: "check settings"}}
	for _, tc := range []struct{ id, action string }{{"compact", "steer"}, {"steer", "edit"}} {
		url := "/api/sessions/" + id + "/queue/" + tc.id + "/move"
		if code, data := postJSON(t, ts, "POST", url, map[string]string{"action": tc.action, "content": compact.Content}, "", nil); code != 409 {
			t.Fatalf("unexpected %s %d %s", tc.action, code, data)
		}
	}
	if st.queue[0].Steer || st.queue[1].Content != "check settings" {
		t.Fatal("rejected request changed queue")
	}
}

// A runner can be between its Alive check and its final append when Delete
// cancels it. Never return a successful deletion before this write finishes.
func TestDeleteDrainsTranscriptWriter(t *testing.T) {
	stub := &stubRunner{runs: make(chan RunRequest, 1)}
	cancelled := make(chan struct{})
	resume := make(chan struct{})
	stub.setScript(func(ctx context.Context, req RunRequest, _ func(Event)) error {
		<-ctx.Done()
		close(cancelled)
		<-resume
		return os.WriteFile(sessionPath(req.Cwd, req.SessionID), []byte("{}\n"), 0600)
	})
	srv, ts := newTestServer(t, Options{Runner: stub})
	defer srv.runsWg.Wait()
	defer srv.runCancel()
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	id := createSession(t, ts, map[string]string{}, "")
	path := "/api/sessions/" + id
	if code, data := postJSON(t, ts, "POST", path+"/messages", postMessageRequest{Content: "start"}, "", nil); code != 202 {
		t.Fatalf("start %d %s", code, data)
	}
	<-stub.runs
	result := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodDelete, path, nil))
		result <- w.Code
	}()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("runner was not cancelled")
	}
	if code, _ := postJSON(t, ts, "POST", path+"/messages", postMessageRequest{Content: "race"}, "", nil); code != 409 {
		t.Errorf("message during delete: %d", code)
	}
	release()
	if status := <-result; status != 204 {
		t.Fatalf("delete status %d", status)
	}
	srv.runsWg.Wait()
	if _, err := os.Stat(sessionPath(srv.cwd, id)); !os.IsNotExist(err) {
		t.Fatalf("transcript survived deletion: %v", err)
	}
}

func TestRunIdentityAvailableBeforeProviderSetup(t *testing.T) {
	srv, _ := newTestServer(t, Options{})
	st := srv.hub.ensure("chat", srv.cwd)
	st.tryStartRun(func() {})
	defer st.finishRun(false)
	srv.publishStart(st, "first")
	ch := st.subscribe()
	defer st.unsubscribe(ch)
	select {
	case ev := <-ch:
		if ev.Progress == nil || ev.Progress.RunID != "first" {
			t.Fatalf("missing active turn: %#v", ev)
		}
	default:
		t.Fatal("no startup replay")
	}
}
