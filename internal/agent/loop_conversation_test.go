package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/compact"
	"github.com/icehunter/conduit/internal/tool"
)

// scriptedLoop is a Loop against a server that records every request and
// answers each with a text reply whose message id is msg_<request number>.
type scriptedLoop struct {
	t   *testing.T
	lp  *Loop
	reg *tool.Registry

	mu   sync.Mutex
	raws [][]byte
	// cutAt, when set, is the request answered with part of a reply. The
	// stream then stays open until the client cancels through cancel.
	cutAt  int
	cancel context.CancelFunc
}

func newScriptedLoop(t *testing.T, cfg LoopConfig) *scriptedLoop {
	t.Helper()
	s := &scriptedLoop{t: t, reg: tool.NewRegistry()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.raws = append(s.raws, raw)
		n := len(s.raws)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		sse := strings.ReplaceAll(textOnlySSE("reply"), "msg_1", fmt.Sprintf("msg_%d", n))
		if n != s.cutAt {
			_, _ = w.Write([]byte(sse))
			return
		}
		head, _, _ := strings.Cut(sse, "event: content_block_stop")
		_, _ = w.Write([]byte(head))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	s.reg.Register(&namedFakeTool{name: "Bash"})
	cfg.MaxTokens = 1024
	s.lp = NewLoop(api.NewClient(api.Config{BaseURL: srv.URL, AuthToken: "t"}, srv.Client()), s.reg, cfg)
	return s
}

func (s *scriptedLoop) run(ctx context.Context, msgs []api.Message) []api.Message {
	s.t.Helper()
	out, err := s.lp.Run(ctx, msgs, func(ev LoopEvent) {
		if ev.Type == EventText && s.cancel != nil {
			s.cancel()
		}
	})
	if err != nil && ctx.Err() == nil {
		s.t.Fatalf("Run: %v", err)
	}
	return out
}

func (s *scriptedLoop) decode(i int, v any) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.raws) {
		s.t.Fatalf("only %d requests were sent, want request %d", len(s.raws), i+1)
	}
	if err := json.Unmarshal(s.raws[i], v); err != nil {
		s.t.Fatal(err)
	}
}

// offers reports whether request i lets the model call a tool, through tools[]
// or a tool_addition.
func (s *scriptedLoop) offers(i int, name string) bool {
	s.t.Helper()
	var req appendOnlyReq
	s.decode(i, &req)
	return hasTool(req.Tools, name) || hasSystemDelta(req.Messages, "tool_addition", name)
}

// TestLoop_LateToolSurvivesConversationChanges verifies a tool that arrived
// mid-conversation stays offered when the message announcing it is lost.
func TestLoop_LateToolSurvivesConversationChanges(t *testing.T) {
	tests := []struct {
		name string
		next func(*Loop, []api.Message) []api.Message
	}{
		{"history kept", func(_ *Loop, h []api.Message) []api.Message { return h }},
		{"manual compaction", func(l *Loop, _ []api.Message) []api.Message {
			l.MarkContextCompacted(compact.KindManual)
			return nil
		}},
		{"history rewritten without notice", func(*Loop, []api.Message) []api.Message { return nil }},
		{"rewind past the announcement", func(l *Loop, h []api.Message) []api.Message {
			l.ForgetContextCompacted()
			return h[:2]
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newScriptedLoop(t, LoopConfig{Model: "claude-opus-5-6"})
			hist := s.run(context.Background(), []api.Message{user("one")})
			s.reg.Register(&namedFakeTool{name: "Late"})
			hist = s.run(context.Background(), append(hist, user("two")))
			s.run(context.Background(), append(tt.next(s.lp, hist), user("three")))
			for i := 1; i <= 2; i++ {
				if !s.offers(i, "Late") {
					t.Errorf("request %d does not offer the late tool", i+1)
				}
			}
		})
	}
}

// TestLoop_ToolChangePlacement verifies where a change message goes: last in
// the request that carries it, then between the prompt and the reply in the
// history. A tool_removal anywhere else is a 400.
func TestLoop_ToolChangePlacement(t *testing.T) {
	s := newScriptedLoop(t, LoopConfig{Model: "claude-opus-5-6"})
	hist := s.run(context.Background(), []api.Message{user("one")})
	s.reg.Register(&namedFakeTool{name: "Late"})
	hist = s.run(context.Background(), append(hist, user("two")))

	var req appendOnlyReq
	s.decode(1, &req)
	if last := req.Messages[len(req.Messages)-1]; last.Role != "system" {
		t.Errorf("last message of the request has role %q, want system", last.Role)
	}
	roles := make([]string, 0, len(hist))
	for _, m := range hist {
		roles = append(roles, m.Role)
	}
	if got, want := strings.Join(roles, " "), "user assistant user system assistant"; got != want {
		t.Errorf("history roles = %q, want %q", got, want)
	}
}

// TestLoop_ToolChangesStrippedForOtherModels verifies a switch to a model
// without mid-conversation system messages sends none, and offers every tool in
// tools[] instead.
func TestLoop_ToolChangesStrippedForOtherModels(t *testing.T) {
	s := newScriptedLoop(t, LoopConfig{Model: "claude-opus-5-6"})
	hist := s.run(context.Background(), []api.Message{user("one")})
	s.reg.Register(&namedFakeTool{name: "Late"})
	hist = s.run(context.Background(), append(hist, user("two")))
	s.lp.SetModel("claude-sonnet-4-6")
	s.run(context.Background(), append(hist, user("three")))

	var req appendOnlyReq
	s.decode(2, &req)
	for _, m := range req.Messages {
		if m.Role == "system" {
			t.Errorf("sent a role:system message to a model that does not accept it: %+v", m)
		}
	}
	if !hasTool(req.Tools, "Late") {
		t.Errorf("tools = %v, want Late", toolNames(req.Tools))
	}
}

// TestLoop_CancelKeepsInterruptedPrompt verifies the prompt after a cancelled
// reply still carries the interrupted prompt and the partial answer.
func TestLoop_CancelKeepsInterruptedPrompt(t *testing.T) {
	s := newScriptedLoop(t, LoopConfig{Model: "claude-opus-5-6"})
	s.cutAt = 2
	hist := s.run(context.Background(), []api.Message{user("one")})
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	hist = s.run(ctx, append(hist, user("interrupted")))
	s.cancel = nil
	s.run(context.Background(), append(hist, user("three")))

	var req appendOnlyReq
	s.decode(2, &req)
	if len(req.Messages) != 5 {
		t.Errorf("sent %d messages, want all 5: %+v", len(req.Messages), req.Messages)
	}
}

// TestLoop_DiagnosticsReset verifies previous_message_id follows a conversation
// and does not carry over to the one that replaces it.
func TestLoop_DiagnosticsReset(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Loop)
		want   string
	}{
		{"same conversation", func(*Loop) {}, "msg_1"},
		{"clear or rewind", func(l *Loop) { l.ForgetContextCompacted() }, ""},
		{"manual compaction", func(l *Loop) { l.MarkContextCompacted(compact.KindManual) }, ""},
		{"session switch", func(l *Loop) { l.SetSessionID("other") }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newScriptedLoop(t, LoopConfig{Model: "claude-opus-5-6", SessionID: "s"})
			hist := s.run(context.Background(), []api.Message{user("one")})
			tt.change(s.lp)
			s.run(context.Background(), append(hist, user("two")))
			var req struct {
				Diagnostics struct {
					PreviousMessageID string `json:"previous_message_id"`
				} `json:"diagnostics"`
			}
			s.decode(1, &req)
			if req.Diagnostics.PreviousMessageID != tt.want {
				t.Errorf("previous_message_id = %q, want %q", req.Diagnostics.PreviousMessageID, tt.want)
			}
		})
	}
}
