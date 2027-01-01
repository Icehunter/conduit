package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
)

func TestProgressReplay(t *testing.T) {
	st := newSessionState("chat", t.TempDir())
	st.tryStartRun(func() {})
	p := runProgress{RunID: "one", Phase: "Waiting for model"}
	active := make(map[string]string)
	now := time.Unix(100, 0)
	p.observe(agent.LoopEvent{Type: agent.EventThinking, Text: "private"}, now, active)
	if p.Phase != "Thinking" {
		t.Fatal(p)
	}
	data, err := json.Marshal(p.event())
	if err != nil || strings.Contains(string(data), "private") {
		t.Fatalf("reasoning leaked or encode failure: %v", err)
	}
	p.observe(agent.LoopEvent{Type: agent.EventAPIRetry, RetryStatus: 429, RetryDelay: 4 * time.Second}, now, active)
	if p.RetryAt != 104000 || p.Status != 429 {
		t.Fatal(p)
	}
	p.observe(agent.LoopEvent{Type: agent.EventUsage, Usage: api.Usage{InputTokens: 22, CacheReadInputTokens: 11, OutputTokens: 2}}, now, active)
	if p.Input != 33 || p.Output != 2 {
		t.Fatal(p)
	}
	p.observe(agent.LoopEvent{Type: agent.EventToolUse, ToolName: "Read"}, now, active)
	if p.RetryAt != 0 || p.Tool != "Read" {
		t.Fatal(p)
	}
	st.mu.Lock()
	st.emitLocked(p.event())
	st.mu.Unlock()
	p.observe(agent.LoopEvent{Type: agent.EventCompacted}, now, active)
	if p.Compactions != 1 || p.Input != 0 || p.Tool != "" {
		t.Fatal(p)
	}
	ch := st.subscribe()
	defer st.unsubscribe(ch)
	select {
	case ev := <-ch:
		if ev.Progress == nil || ev.Progress.Tool != "Read" || ev.Progress.RunID != "one" {
			t.Fatal(ev)
		}
	default:
		t.Fatal("missing progress")
	}
	st.finishRun(false)
	if st.progress != nil {
		t.Fatal("stale state")
	}
}

func TestConcurrentToolsProgress(t *testing.T) {
	var p runProgress
	active := make(map[string]string)
	now := time.Unix(100, 0)
	p.observe(agent.LoopEvent{Type: agent.EventToolUse, ToolID: "a", ToolName: "Read"}, now, active)
	p.observe(agent.LoopEvent{Type: agent.EventToolUse, ToolID: "b", ToolName: "Glob"}, now, active)
	if p.Tool != "2 tools" {
		t.Fatal(p)
	}
	p.observe(agent.LoopEvent{Type: agent.EventToolResult, ToolID: "b"}, now, active)
	if p.Tool != "Read" || p.Phase != "Running" {
		t.Fatal(p)
	}
	p.observe(agent.LoopEvent{Type: agent.EventToolResult, ToolID: "a"}, now, active)
	if p.Tool != "" || p.Phase != "Waiting for model" {
		t.Fatal(p)
	}
}

func TestRefreshDesktopPolicy(t *testing.T) {
	runner := &AgentRunner{}
	srv, ts := newTestServer(t, Options{Runner: runner})
	defer srv.runCancel()
	writeConduitConfig(t, routingFixture)
	id := createSession(t, ts, map[string]string{"provider": "openai-compatible.no-auth:fixture.fixture", "model": "fixture"}, "")
	req := RunRequest{SessionID: id, Cwd: srv.Cwd()}
	old, err := runner.entryFor(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	old.policy.deny = []string{"Write"}
	refreshed, err := runner.entryFor(t.Context(), req)
	if err != nil || refreshed == old {
		t.Fatalf("policy change ignored: %v", err)
	}
}

func TestRunNoticeCountPreservesToolAndPrivacy(t *testing.T) {
	p := runProgress{Phase: "Running", Tool: "Read"}
	active := map[string]string{"1": "Read"}
	if !p.observe(agent.LoopEvent{Type: agent.EventNotice, Notice: "private payload"}, time.Now(), active) || p.Notices != 1 || p.Tool != "Read" || len(active) != 1 {
		t.Fatalf("lost progress: %+v", p)
	}
	body, err := json.Marshal(p.event())
	if err != nil || strings.Contains(string(body), "private payload") || !strings.Contains(string(body), `"notices":1`) {
		t.Fatalf("notice: %s %v", body, err)
	}
}
