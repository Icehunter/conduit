package server

import (
	"net/http"
	"testing"
)

func TestRunSnapshot(t *testing.T) {
	s, ts := newTestServer(t, Options{})
	st := s.hub.ensure("live", s.cwd)
	s.hub.ensure("inactive", s.cwd)
	if !st.tryStartRun(func() {}) {
		t.Fatal("could not reserve run")
	}
	check := func(count int) {
		t.Helper()
		var active map[string]struct {
			Pending int `json:"pending"`
		}
		status, raw := postJSON(t, ts, http.MethodGet, "/api/runs", nil, "", &active)
		if _, ok := active["live"]; status != http.StatusOK || len(active) != count || ok != (count > 0) {
			t.Fatalf("%d %s", status, raw)
		}
	}
	check(1)
	st.finishRun(true)
	check(0)
}

func TestRejoinRunningStream(t *testing.T) {
	h := newSessionHub()
	st := h.ensure("chat", "")
	st.tryStartRun(func() {})
	st.queue = []queuedPrompt{{ID: "next", Content: "next"}}
	st.queueChanged(queuedPrompt{})
	h.emit("chat", Event{Type: EventMessageStart, MessageID: "a"})
	for _, text := range []string{"hello", " there"} {
		h.emit("chat", Event{Type: EventMessageDelta, MessageID: "a", Text: text})
	}
	ch := st.subscribe()
	defer st.unsubscribe(ch)
	if len(ch) != 3 {
		t.Fatalf("expected 3 replay events, got %d", len(ch))
	}
	if q := <-ch; q.Queue == nil || (*q.Queue)[0].ID != "next" || q.MessageID != "" {
		t.Fatalf("queue replay %+v", q)
	}
	if start, delta := <-ch, <-ch; start.MessageID != "a" || delta.Text != "hello there" {
		t.Fatal("missing partial response")
	}
	st.finishRun(true)
	after := st.subscribe()
	defer st.unsubscribe(after)
	if len(after) != 0 {
		t.Fatal("stale replay")
	}
}
