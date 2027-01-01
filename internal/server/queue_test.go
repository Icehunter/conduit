package server

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestQueueAcrossChatSwitch(t *testing.T) {
	stub := &stubRunner{runs: make(chan RunRequest, 8)}
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		if req.Prompt == "first" {
			req.Ask(ctx, "Read", "{}")
		}
		emit(Event{Type: EventSessionUpdated})
		return ctx.Err()
	})
	srv, ts := newTestServer(t, Options{Runner: stub})
	defer srv.runCancel()
	writeConduitConfig(t, routingFixture)
	choice := map[string]string{"provider": "openai-compatible.no-auth:fixture.fixture", "model": "fixture"}
	id := createSession(t, ts, choice, "")
	path := "/api/sessions/" + id
	feed := openSSE(t, ts, id)
	request := func(method, endpoint string, body, out any, status int) {
		t.Helper()
		if code, data := postJSON(t, ts, method, path+endpoint, body, "", out); code != status {
			t.Fatalf("%s %d %s", endpoint, code, data)
		}
	}
	request("POST", "/messages", postMessageRequest{Content: "first", Plan: true}, nil, 202)
	permission := feed.next(t)
	if permission.Type != EventPermissionRequest {
		t.Fatalf("missing permission: %+v", permission)
	}
	var second, third, drop queuedPrompt
	request("POST", "/queue", postMessageRequest{Content: "second", Effort: "low"}, &second, 202)
	request("POST", "/queue", postMessageRequest{Content: "cancel me"}, &drop, 202)
	request("POST", "/queue", postMessageRequest{Content: "third", Plan: true}, &third, 202)
	request("POST", "/queue", postMessageRequest{Content: "invalid", Effort: "bogus"}, nil, 400)
	request("POST", "/queue/"+drop.ID+"/cancel", nil, nil, 204)
	request("POST", "/queue/"+drop.ID+"/cancel", nil, nil, 404)
	request("POST", "/model", choice, nil, 409)
	request("POST", "/messages", postMessageRequest{Content: "conflict"}, nil, 409)
	for _, want := range [][]queuedPrompt{{second}, {second, drop}, {second, drop, third}, {second, third}} {
		if ev := feed.next(t); ev.Type != EventQueueUpdated || ev.Queue == nil || !slices.Equal(*ev.Queue, want) || ev.MessageID != "" {
			t.Fatalf("pending event %+v", ev)
		}
	}
	feed.cancel()
	other := createSession(t, ts, choice, "")
	otherFeed := openSSE(t, ts, other)
	defer otherFeed.cancel()
	if status, data := postJSON(t, ts, "POST", "/api/sessions/"+other+"/messages", postMessageRequest{Content: "other"}, "", nil); status != 202 {
		t.Fatalf("other turn %d %s", status, data)
	}
	if ev := otherFeed.next(t); ev.Type != EventSessionUpdated {
		t.Fatalf("other event %+v", ev)
	}
	feed = openSSE(t, ts, id)
	defer feed.cancel()
	if ev := feed.next(t); ev.RequestID != permission.RequestID {
		t.Fatalf("lost pending permission %+v", ev)
	}
	var pending []queuedPrompt
	request("GET", "/queue", nil, &pending, 200)
	if ev := feed.next(t); ev.Type != EventQueueUpdated || ev.Queue == nil || !slices.Equal(*ev.Queue, pending) || ev.MessageID != "" {
		t.Fatalf("queue replay %+v", ev)
	}
	if !slices.Equal(pending, []queuedPrompt{second, third}) || second.Plan || !third.Plan {
		t.Fatalf("pending %+v", pending)
	}
	var history []transcriptMessage
	request("GET", "/messages", nil, &history, 200)
	if len(history) != 1 || history[0].Content != "first" {
		t.Fatalf("pending prompts leaked: %+v", history)
	}
	request("POST", "/permissions/"+permission.RequestID, map[string]string{"behavior": "deny"}, nil, 200)
	if ev := feed.next(t); ev.Type != EventPermissionResolved {
		t.Fatalf("resolve %+v", ev)
	}
	for i, want := range pending {
		if ev := feed.next(t); ev.Type != EventQueueUpdated || ev.Queue == nil || !slices.Equal(*ev.Queue, pending[i+1:]) || !ev.Promoted || ev.MessageID != want.ID || ev.Content != want.Content {
			t.Fatalf("promotion %+v", ev)
		}
	}
	if ev := feed.next(t); ev.Type != EventSessionUpdated || srv.hub.get(id).isRunning() {
		t.Fatalf("completion %+v", ev)
	}
	for _, want := range []string{"first", "other", "second", "third"} {
		select {
		case run := <-stub.runs:
			if run.Prompt != want || want == "second" && run.Effort != "low" || run.Plan != (want == "first" || want == "third") {
				t.Fatalf("unexpected prompt %q effort %q", run.Prompt, run.Effort)
			}
		default:
			t.Fatalf("missing %s", want)
		}
	}
	request("GET", "/messages", nil, &history, 200)
	if len(history) != 3 || history[1].Content != "second" || history[2].Content != "third" {
		t.Fatalf("transcript %+v", history)
	}
}

func TestQueueStop(t *testing.T) {
	stub := &stubRunner{}
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		req.Ask(ctx, "Read", "{}")
		return ctx.Err()
	})
	srv, ts := newTestServer(t, Options{Runner: stub})
	defer srv.runCancel()
	id := createSession(t, ts, map[string]string{}, "")
	path := "/api/sessions/" + id
	feed := openSSE(t, ts, id)
	defer feed.cancel()
	for _, content := range []string{"active", "pending"} {
		if status, data := postJSON(t, ts, "POST", path+"/queue", postMessageRequest{Content: content}, "", nil); status != 202 {
			t.Fatalf("queue %d %s", status, data)
		}
		ev := feed.next(t)
		if ev.Type != EventQueueUpdated || ev.Queue == nil {
			t.Fatalf("queue event %+v", ev)
		}
		if content == "active" {
			if !ev.Promoted || ev.Content != "active" || ev.MessageID == "" || len(*ev.Queue) != 0 || feed.next(t).Type != EventPermissionRequest {
				t.Fatalf("idle promotion %+v", ev)
			}
		} else if len(*ev.Queue) != 1 {
			t.Fatalf("pending event %+v", ev)
		}
	}
	if status, data := postJSON(t, ts, "POST", path+"/stop", nil, "", nil); status != 204 {
		t.Fatalf("stop %d %s", status, data)
	}
	for _, want := range []string{EventQueueUpdated, EventPermissionResolved, EventSessionUpdated} {
		if ev := feed.next(t); ev.Type != want || want == EventQueueUpdated && (ev.Queue == nil || len(*ev.Queue) != 0) {
			t.Fatalf("expected %s got %+v", want, ev)
		}
	}
	if status, data := postJSON(t, ts, "POST", path+"/queue", postMessageRequest{Content: "late"}, "", nil); status != 409 {
		t.Fatalf("queue after stop %d %s", status, data)
	}
	history, err := readTranscript(sessionPath(srv.cwd, id))
	if err != nil || len(history) != 1 || history[0].Content != "active" {
		t.Fatalf("stopped transcript %+v %v", history, err)
	}
	if status, data := postJSON(t, ts, "POST", path+"/messages", postMessageRequest{Content: "restart"}, "", nil); status != 202 {
		t.Fatalf("restart %d %s", status, data)
	}
	if ev := feed.next(t); ev.Type != EventPermissionRequest {
		t.Fatalf("expected a new run, got %+v", ev)
	}
	if status, data := postJSON(t, ts, "POST", path+"/queue", postMessageRequest{Content: "new pending"}, "", nil); status != 202 {
		t.Fatalf("queue after restart %d %s", status, data)
	}
	if status, data := postJSON(t, ts, "POST", path+"/stop", nil, "", nil); status != 204 {
		t.Fatalf("stop after restart %d %s", status, data)
	}
	srv.runsWg.Wait()
}

func TestDelayedStopAfterPromotion(t *testing.T) {
	stub := &stubRunner{}
	release := make(chan struct{})
	promoted := make(chan struct{})
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		if req.Prompt == "first" {
			emit(runProgress{RunID: req.MessageID}.event())
			emit(Event{Type: EventMessageStart, MessageID: "partial"})
			select {
			case <-release:
			case <-ctx.Done():
			}
			return ctx.Err()
		}
		close(promoted)
		<-ctx.Done()
		return ctx.Err()
	})
	srv, ts := newTestServer(t, Options{Runner: stub})
	defer srv.runCancel()
	id := createSession(t, ts, map[string]string{}, "")
	path := "/api/sessions/" + id
	post := func(endpoint string, body, out any, want int) {
		t.Helper()
		if status, data := postJSON(t, ts, "POST", path+endpoint, body, "", out); status != want {
			t.Fatalf("%s: %d %s", endpoint, status, data)
		}
	}
	var first struct {
		MessageID string `json:"messageId"`
	}
	var second, third queuedPrompt
	post("/messages", postMessageRequest{Content: "first"}, &first, 202)
	post("/queue", postMessageRequest{Content: "second"}, &second, 202)
	post("/queue", postMessageRequest{Content: "third"}, &third, 202)
	close(release)
	select {
	case <-promoted:
	case <-time.After(3 * time.Second):
		t.Fatal("no promotion")
	}
	post("/stop?runId="+first.MessageID+"&keep=1", nil, nil, 409)
	post("/stop?runId=", nil, nil, 409)
	st := srv.hub.get(id)
	ch := st.subscribe()
	defer st.unsubscribe(ch)
	select {
	case ev := <-ch:
		if ev.Type != EventQueueUpdated || ev.Queue == nil || !slices.Equal(*ev.Queue, []queuedPrompt{third}) {
			t.Fatalf("stale replay or changed queue: %+v", ev)
		}
	default:
		t.Fatal("pending queue missing")
	}
	select {
	case ev := <-ch:
		t.Fatalf("unexpected replay %+v", ev)
	default:
	}
	var kept []queuedPrompt
	post("/stop?runId="+second.ID+"&keep=1", nil, &kept, 200)
	if !slices.Equal(kept, []queuedPrompt{third}) {
		t.Fatalf("wrong retained prompts %+v", kept)
	}
	srv.runsWg.Wait()
	post("/stop?runId="+second.ID, nil, nil, 409)
}

func TestSteerPreservesActiveTurn(t *testing.T) {
	st := newSessionState("chat", t.TempDir())
	st.activeRunID = "current"
	st.progress = &runProgress{RunID: "current"}
	st.queue = []queuedPrompt{{Steer: true, ID: "steer", Content: "do this first"}}
	ch := st.subscribe()
	defer st.unsubscribe(ch)
	if st.takeSteer() != "do this first" {
		t.Fatal("steering not delivered")
	}
	select {
	case ev := <-ch:
		if ev.Type != EventQueueUpdated || ev.Promoted || ev.MessageID != "steer" || st.activeRunID != "current" || st.progress == nil {
			t.Fatalf("steering changed turns: %+v", ev)
		}
	default:
		t.Fatal("steer event missing")
	}
}
