package server

import (
	"context"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/tool"
)

func TestDesktopActivityIsolation(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	a := createSession(t, ts, map[string]string{}, "")
	b := createSession(t, ts, map[string]string{}, "")
	owner := srv.hub.get(a).activity
	reg := tool.NewRegistry()
	owner.register(reg)
	owner.tasks.Create("check tests", "verify", "", nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	observe, finish := owner.track("sub-1", "test", "model", cancel)
	observe(agent.LoopEvent{Type: agent.EventThinking, Text: "private reasoning"})
	observe(agent.LoopEvent{Type: agent.EventToolUse, ToolName: "Read"})
	const path = "/api/sessions/"
	var other, owned activitySnapshot
	for id, out := range map[string]*activitySnapshot{a: &owned, b: &other} {
		if code, data := postJSON(t, ts, "GET", path+id+"/activity", nil, "", out); code != 200 {
			t.Fatalf("snapshot: %d %s", code, data)
		}
	}
	if len(other.Tasks)+len(other.Agents) != 0 || len(owned.Tasks) != 1 || len(owned.Agents) != 1 || strings.TrimSpace(owned.Agents[0].Output) != "Read" {
		t.Fatalf("unexpected snapshot %+v %+v", owned, other)
	}
	for _, id := range []string{b, a} {
		code, _ := postJSON(t, ts, "POST", path+id+"/activity/sub-1/stop", nil, "", nil)
		if id == b && (ctx.Err() != nil || code != 404) || id == a && (ctx.Err() == nil || code != 204) {
			t.Fatalf("cancel %s: %d %v", id, code, ctx.Err())
		}
	}
	finish(ctx.Err())
	if owner.snapshot().Agents[0].Status != "cancelled" {
		t.Fatal("missing cancellation")
	}
}

func TestDesktopQueueEditSteerKeep(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	id := createSession(t, ts, map[string]string{}, "")
	st := srv.hub.get(id)
	st.queue = []queuedPrompt{{ID: "first", Content: "save"}, {ID: "second", Content: "edit"}, {ID: "third", Content: "plan", Plan: true}}
	path := "/api/sessions/" + id
	move := func(item, action string, want int) {
		t.Helper()
		if code, data := postJSON(t, ts, "POST", path+"/queue/"+item+"/move", map[string]string{"action": action, "content": "updated"}, "", nil); code != want {
			t.Fatalf("move: %d %s", code, data)
		}
	}
	move("third", "steer", 409)
	move("second", "edit", 204)
	move("second", "steer", 204)
	if st.takeSteer() != "updated" || st.takeSteer() != "" {
		t.Fatal("steering must deliver only once")
	}
	move("third", "up", 204)
	var saved []queuedPrompt
	code, _ := postJSON(t, ts, "POST", path+"/stop?keep=1", nil, "", &saved)
	if code != 200 || len(saved) != 2 || !saved[0].Plan || saved[1].Content != "save" || len(st.queue) != 0 {
		t.Fatalf("keep: %d %+v", code, saved)
	}
}
