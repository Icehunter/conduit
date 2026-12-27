package agent

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/tool"
)

func deltaNames(msgs []api.Message) map[string]int {
	counts := map[string]int{}
	for _, m := range msgs {
		for _, b := range m.Content {
			name := ""
			if b.Tool != nil {
				name = b.Tool.Name
				if b.Tool.Definition != nil {
					name = b.Tool.Definition.Name
				}
			}
			counts[b.Type+":"+name]++
		}
	}
	return counts
}

// TestToolChanges verifies the change message is derived from the frozen list
// and the changes already in the history.
func TestToolChanges(t *testing.T) {
	bash, edit, lsp := api.ToolDef{Name: "Bash"}, api.ToolDef{Name: "Edit"}, api.ToolDef{Name: "LSP"}
	cached := edit
	cached.CacheControl = &api.CacheControl{Type: "ephemeral"}
	edited := api.ToolDef{Name: "Edit", Description: "new text"}
	frozen := []api.ToolDef{bash, cached}
	asst := api.Message{Role: "assistant", Content: []api.ContentBlock{{Type: "text", Text: "r"}}}
	announced := func(current ...api.ToolDef) []api.Message {
		msgs := append([]api.Message{user("a")}, toolChanges(frozen, []api.Message{user("a")}, current)...)
		return append(msgs, asst, user("b"))
	}

	tests := []struct {
		name    string
		msgs    []api.Message
		current []api.ToolDef
		want    map[string]int
	}{
		{"unchanged", []api.Message{user("a")}, []api.ToolDef{bash, edit}, nil},
		{"added", []api.Message{user("a")}, []api.ToolDef{bash, edit, lsp}, map[string]int{"tool_addition:LSP": 1}},
		{"already announced", announced(bash, edit, lsp), []api.ToolDef{bash, edit, lsp}, nil},
		{"announcement compacted away", []api.Message{user("summary")}, []api.ToolDef{bash, edit, lsp}, map[string]int{"tool_addition:LSP": 1}},
		{"announced tool withdrawn", announced(bash, edit, lsp), []api.ToolDef{bash}, map[string]int{"tool_removal:Edit": 1, "tool_removal:LSP": 1}},
		{"withdrawn tool returns", announced(bash), []api.ToolDef{bash, edit}, map[string]int{"tool_addition:Edit": 1}},
		{"definition changed", []api.Message{user("a")}, []api.ToolDef{bash, edited}, map[string]int{"tool_addition:Edit": 1}},
		{"history not ending in a user message", []api.Message{user("a"), asst}, []api.ToolDef{bash}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := deltaNames(toolChanges(frozen, tt.msgs, tt.current))
			if !maps.Equal(got, tt.want) {
				t.Errorf("toolChanges() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestFreezeTools_RefreezesOnIdentityChange verifies a model, session or
// explicit reset re-freezes from the current list and drops change blocks that
// describe the previous one.
func TestFreezeTools_RefreezesOnIdentityChange(t *testing.T) {
	base := []api.ToolDef{{Name: "Bash"}}
	grown := []api.ToolDef{{Name: "Bash"}, {Name: "Edit"}}
	tests := []struct {
		name   string
		change func(*Loop, *runState)
		want   int
	}{
		{"same conversation", func(*Loop, *runState) {}, 1},
		{"model", func(_ *Loop, rs *runState) { rs.model = "claude-sonnet-5-6" }, 2},
		{"session", func(l *Loop, _ *runState) { l.SetSessionID("sess-2") }, 2},
		{"reset", func(l *Loop, _ *runState) { l.ResetToolFreeze() }, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := api.NewClient(api.Config{BaseURL: "http://127.0.0.1:1"}, nil)
			lp := NewLoop(c, tool.NewRegistry(), LoopConfig{Model: "claude-opus-5-6", SessionID: "sess-1"})
			rs := &runState{model: "claude-opus-5-6", client: c}
			lp.freezeTools(rs, base, nil)
			msgs := append([]api.Message{user("a")}, toolChanges(base, []api.Message{user("a")}, grown)...)

			tt.change(lp, rs)
			frozen, got := lp.freezeTools(rs, grown, msgs)
			if len(frozen) != tt.want {
				t.Errorf("frozen = %v, want %d tools", toolNames(frozen), tt.want)
			}
			if kept := hasSystemDelta(got, "tool_addition", "Edit"); kept != (tt.want == 1) {
				t.Errorf("change block kept = %v after freezing %d tools", kept, len(frozen))
			}
		})
	}
}

type appendOnlyReq struct {
	Tools    []api.ToolDef `json:"tools,omitempty"`
	Messages []api.Message `json:"messages"`
}

func toolNames(tools []api.ToolDef) []string {
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	return names
}

func hasTool(tools []api.ToolDef, name string) bool {
	for _, t := range tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

func hasSystemDelta(msgs []api.Message, blockType, toolName string) bool {
	for _, m := range msgs {
		if m.Role != "system" {
			continue
		}
		for _, b := range m.Content {
			if b.Type != blockType || b.Tool == nil {
				continue
			}
			n := b.Tool.Name
			if b.Tool.Definition != nil {
				n = b.Tool.Definition.Name
			}
			if n == toolName {
				return true
			}
		}
	}
	return false
}

// TestLoop_AppendOnlyTools_EndToEnd verifies the request-construction
// integration: across two Runs on the Anthropic wire, tools[] stays frozen at
// the conversation's first list and a tool that becomes available mid-conversation
// arrives as a tool_addition delta on a role:"system" message rather than by
// editing the array.
func TestLoop_AppendOnlyTools_EndToEnd(t *testing.T) {
	var (
		mu   sync.Mutex
		reqs []appendOnlyReq
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body appendOnlyReq
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		reqs = append(reqs, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(textOnlySSE("done")))
	}))
	defer srv.Close()

	reg := tool.NewRegistry()
	reg.Register(&namedFakeTool{name: "Bash"})
	c := api.NewClient(api.Config{BaseURL: srv.URL, AuthToken: "t"}, srv.Client())
	lp := NewLoop(c, reg, LoopConfig{
		Model:     "claude-opus-5-6",
		MaxTokens: 1024,
	})

	if _, err := lp.Run(context.Background(), []api.Message{user("go")}, func(LoopEvent) {}); err != nil {
		t.Fatalf("run 1: %v", err)
	}

	// A tool becomes available mid-conversation.
	reg.Register(&namedFakeTool{name: "Edit"})

	if _, err := lp.Run(context.Background(), []api.Message{user("again")}, func(LoopEvent) {}); err != nil {
		t.Fatalf("run 2: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("want 2 requests, got %d", len(reqs))
	}
	if !hasTool(reqs[0].Tools, "Bash") {
		t.Errorf("request 1 tools = %v, want Bash", toolNames(reqs[0].Tools))
	}
	// Request 2's tools[] is still just Bash (frozen); Edit is not appended.
	if !hasTool(reqs[1].Tools, "Bash") || hasTool(reqs[1].Tools, "Edit") {
		t.Errorf("request 2 tools[] must stay frozen at [Bash], got %v", toolNames(reqs[1].Tools))
	}
	// Edit arrives as a tool_addition delta on a role:"system" message.
	if !hasSystemDelta(reqs[1].Messages, "tool_addition", "Edit") {
		t.Errorf("request 2 missing tool_addition delta for Edit: %+v", reqs[1].Messages)
	}
}

// TestAppendOnlyToolsEnabled verifies the gate: the Anthropic wire on a
// supported model, and not on an OpenAI wire or an unsupported model.
func TestAppendOnlyToolsEnabled(t *testing.T) {
	anthropic := api.NewClient(api.Config{BaseURL: "http://127.0.0.1:1"}, nil)
	openai := api.NewClient(api.Config{BaseURL: "http://127.0.0.1:1", ProviderKind: api.ProviderKindOpenAICompatible}, nil)

	tests := []struct {
		name   string
		client *api.Client
		model  string
		want   bool
	}{
		{"anthropic supported model", anthropic, "claude-opus-5-6", true},
		{"anthropic sonnet 5 excluded", anthropic, "claude-sonnet-5", false},
		{"anthropic older model", anthropic, "claude-opus-4-6", false},
		{"openai wire supported model", openai, "claude-opus-5-6", false},
		{"openai wire gpt", openai, "gpt-5", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lp := NewLoop(tt.client, tool.NewRegistry(), LoopConfig{Model: tt.model})
			rs := &runState{model: tt.model, client: tt.client}
			if got := lp.appendOnlyToolsEnabled(rs); got != tt.want {
				t.Errorf("appendOnlyToolsEnabled = %v, want %v", got, tt.want)
			}
		})
	}
}
