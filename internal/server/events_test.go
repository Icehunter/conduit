package server

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
)

// summarize converts mapped events into a compact comparable form: the
// contract type plus the payload fields, with generated message ids and
// timestamps normalized to placeholders.
func summarize(t *testing.T, evs []Event) []summary {
	t.Helper()
	out := make([]summary, 0, len(evs))
	for _, ev := range evs {
		data, err := json.Marshal(ev)
		if err != nil {
			t.Fatalf("marshal event %+v: %v", ev, err)
		}
		var s summary
		if err := json.Unmarshal(data, &s); err != nil {
			t.Fatalf("unmarshal event %q: %v", data, err)
		}
		if s.MessageID != "" {
			s.MessageID = "<id>"
		}
		if s.UpdatedAt != "" {
			s.UpdatedAt = "<ts>"
		}
		out = append(out, s)
	}
	return out
}

type summary struct {
	Type       string          `json:"type"`
	MessageID  string          `json:"messageId,omitempty"`
	Role       string          `json:"role,omitempty"`
	Text       string          `json:"text,omitempty"`
	Content    string          `json:"content,omitempty"`
	ToolCallID string          `json:"toolCallId,omitempty"`
	Name       string          `json:"name,omitempty"`
	Input      json.RawMessage `json:"input,omitempty"`
	Output     string          `json:"output,omitempty"`
	IsError    *bool           `json:"isError,omitempty"`
	ID         string          `json:"id,omitempty"`
	Title      string          `json:"title,omitempty"`
	UpdatedAt  string          `json:"updatedAt,omitempty"`
	RequestID  string          `json:"requestId,omitempty"`
	ToolName   string          `json:"toolName,omitempty"`
	Behavior   string          `json:"behavior,omitempty"`
	Message    string          `json:"message,omitempty"`
}

func boolPtr(b bool) *bool { return &b }

// assertSummaries compares type+payload summaries. Placeholder values in
// want ("<id>", "<ts>") match any non-empty value of that field.
func assertSummaries(t *testing.T, got, want []summary) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d:\n got: %+v\nwant: %+v", len(got), len(want), got, want)
	}
	for i, expected := range want {
		actual := got[i]
		if actual.Type != expected.Type {
			t.Errorf("event %d type = %q, want %q", i, actual.Type, expected.Type)
			continue
		}
		compareField(t, i, "messageId", actual.MessageID, expected.MessageID)
		compareField(t, i, "role", actual.Role, expected.Role)
		compareField(t, i, "text", actual.Text, expected.Text)
		compareField(t, i, "content", actual.Content, expected.Content)
		compareField(t, i, "toolCallId", actual.ToolCallID, expected.ToolCallID)
		compareField(t, i, "name", actual.Name, expected.Name)
		compareField(t, i, "input", string(actual.Input), string(expected.Input))
		compareField(t, i, "output", actual.Output, expected.Output)
		compareField(t, i, "id", actual.ID, expected.ID)
		compareField(t, i, "title", actual.Title, expected.Title)
		compareField(t, i, "updatedAt", actual.UpdatedAt, expected.UpdatedAt)
		if (actual.IsError == nil) != (expected.IsError == nil) {
			t.Errorf("event %d isError presence = %v, want %v", i, actual.IsError != nil, expected.IsError != nil)
		} else if actual.IsError != nil && *actual.IsError != *expected.IsError {
			t.Errorf("event %d isError = %v, want %v", i, *actual.IsError, *expected.IsError)
		}
	}
}

func compareField(t *testing.T, i int, field, gotVal, wantVal string) {
	t.Helper()
	if wantVal == "<id>" || wantVal == "<ts>" {
		if gotVal == "" {
			t.Errorf("event %d %s is empty, want a generated value", i, field)
		}
		return
	}
	if gotVal != wantVal {
		t.Errorf("event %d %s = %q, want %q", i, field, gotVal, wantVal)
	}
}

// TestEventMapperTextMessage covers the assistant message lifecycle: the
// first non-empty delta opens the message, later deltas extend it, and
// finish commits it. Empty text events (the loop's UI wake signals) carry no
// content and are skipped entirely.
func TestEventMapperTextMessage(t *testing.T) {
	m := newEventMapper("sess-1")

	got := make([]Event, 0, 4)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventText, Text: ""})...)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventText, Text: "Hello"})...)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventText, Text: " world"})...)
	got = append(got, m.finish()...)

	want := []summary{
		{Type: EventMessageStart, MessageID: "<id>", Role: "assistant"},
		{Type: EventMessageDelta, MessageID: "<id>", Text: "Hello"},
		{Type: EventMessageDelta, MessageID: "<id>", Text: " world"},
		{Type: EventMessageComplete, MessageID: "<id>", Content: "Hello world"},
	}
	assertSummaries(t, summarize(t, got), want)
	// finish with nothing open emits nothing.
	if extra := m.finish(); len(extra) != 0 {
		t.Errorf("finish after commit = %+v, want none", extra)
	}
}

// TestEventMapperFullTurn covers the sequence a client sees from one run
// that streams text, calls a tool, and streams more text.
func TestEventMapperFullTurn(t *testing.T) {
	m := newEventMapper("sess-1")
	got := make([]Event, 0, 6)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventText, Text: "Let me check."})...)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventToolStart, ToolName: "Bash", ToolID: "t1"})...)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventToolUse, ToolName: "Bash", ToolID: "t1", ToolInput: json.RawMessage(`{"command":"ls"}`)})...)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventToolResult, ToolName: "Bash", ToolID: "t1", ResultText: "file.txt"})...)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventText, Text: "It is there."})...)
	got = append(got, m.finish()...)

	want := []summary{
		{Type: EventMessageStart, MessageID: "<id>", Role: "assistant"},
		{Type: EventMessageDelta, MessageID: "<id>", Text: "Let me check."},
		{Type: EventMessageComplete, MessageID: "<id>", Content: "Let me check."},
		{Type: EventToolStart, ToolCallID: "t1", Name: "Bash", Input: json.RawMessage(`{"command":"ls"}`)},
		{Type: EventToolComplete, ToolCallID: "t1", Name: "Bash", Output: "file.txt", IsError: boolPtr(false)},
		{Type: EventMessageStart, MessageID: "<id>", Role: "assistant"},
		{Type: EventMessageDelta, MessageID: "<id>", Text: "It is there."},
		{Type: EventMessageComplete, MessageID: "<id>", Content: "It is there."},
	}
	assertSummaries(t, summarize(t, got), want)
}

// TestEventMapperToolError covers a failed tool result: isError is present
// and true even though false is the zero value.
func TestEventMapperToolError(t *testing.T) {
	m := newEventMapper("sess-1")
	got := m.mapEvent(agent.LoopEvent{Type: agent.EventToolResult, ToolName: "Bash", ToolID: "t1", ResultText: "exit 1", IsError: true})
	want := []summary{{Type: EventToolComplete, ToolCallID: "t1", Name: "Bash", Output: "exit 1", IsError: boolPtr(true)}}
	assertSummaries(t, summarize(t, got), want)
}

// TestEventMapperRestartCovers the events that commit an open message
// because the response restarts or ends mid-stream, and the events the
// contract vocabulary cannot carry (dropped silently).
func TestEventMapperRestartCovers(t *testing.T) {
	openText := agent.LoopEvent{Type: agent.EventText, Text: "partial answer"}
	commit := summary{Type: EventMessageComplete, MessageID: "<id>", Content: "partial answer"}

	tests := []struct {
		name string
		ev   agent.LoopEvent
		// wantAfter is what the mapper emits for ev after an open message;
		// wantOpen is what it emits with no message open.
		wantAfter []summary
		wantOpen  []summary
	}{
		{
			name:      "thinking delta commits the answer and is dropped",
			ev:        agent.LoopEvent{Type: agent.EventThinking, Text: "reasoning"},
			wantAfter: []summary{commit},
			wantOpen:  nil,
		},
		{
			name:      "tool start commits the answer; tool.start waits for the complete block",
			ev:        agent.LoopEvent{Type: agent.EventToolStart, ToolName: "Bash", ToolID: "t1"},
			wantAfter: []summary{commit},
			wantOpen:  nil,
		},
		{
			name:      "streaming retry commits the discarded attempt",
			ev:        agent.LoopEvent{Type: agent.EventAPIRetry, RetryStream: true, RetryAttempt: 2},
			wantAfter: []summary{commit},
			wantOpen:  nil,
		},
		{
			name:      "provider failover commits the open message",
			ev:        agent.LoopEvent{Type: agent.EventProviderFailover, FailoverProvider: "p2"},
			wantAfter: []summary{commit},
			wantOpen:  nil,
		},
		{
			name:      "ttsr correction commits the open message",
			ev:        agent.LoopEvent{Type: agent.EventTTSR, TTSRRule: "repeat"},
			wantAfter: []summary{commit},
			wantOpen:  nil,
		},
		{
			name:      "mid-stream partial commits the open message",
			ev:        agent.LoopEvent{Type: agent.EventPartial, PartialErr: errors.New("stream broke")},
			wantAfter: []summary{commit},
			wantOpen:  nil,
		},
		{
			name:      "plain retry backoff emits nothing",
			ev:        agent.LoopEvent{Type: agent.EventAPIRetry, RetryAttempt: 1},
			wantAfter: nil,
			wantOpen:  nil,
		},
		{
			name:      "compaction refreshes the session",
			ev:        agent.LoopEvent{Type: agent.EventCompacted, CompactKind: "auto"},
			wantAfter: []summary{{Type: EventSessionUpdated, ID: "sess-1", UpdatedAt: "<ts>"}},
			wantOpen:  []summary{{Type: EventSessionUpdated, ID: "sess-1", UpdatedAt: "<ts>"}},
		},
		{
			name:      "session title renames via session.updated",
			ev:        agent.LoopEvent{Type: agent.EventSessionTitle, Notice: "New title"},
			wantAfter: []summary{{Type: EventSessionUpdated, ID: "sess-1", Title: "New title", UpdatedAt: "<ts>"}},
			wantOpen:  []summary{{Type: EventSessionUpdated, ID: "sess-1", Title: "New title", UpdatedAt: "<ts>"}},
		},
		{
			name:      "notice has no contract slot",
			ev:        agent.LoopEvent{Type: agent.EventNotice, Notice: "hook said hi"},
			wantAfter: nil,
			wantOpen:  nil,
		},
		{
			name:      "empty usage does not replace a previously reported count",
			ev:        agent.LoopEvent{Type: agent.EventUsage},
			wantAfter: nil,
			wantOpen:  nil,
		},
		{
			name:      "cost has no contract slot",
			ev:        agent.LoopEvent{Type: agent.EventCost, CostUSD: 0.01},
			wantAfter: nil,
			wantOpen:  nil,
		},
		{
			name:      "rate limit has no contract slot",
			ev:        agent.LoopEvent{Type: agent.EventRateLimit, RateLimitWarning: "80% used"},
			wantAfter: nil,
			wantOpen:  nil,
		},
		{
			name:      "completion has no contract slot",
			ev:        agent.LoopEvent{Type: agent.EventCompletion},
			wantAfter: nil,
			wantOpen:  nil,
		},
	}
	for _, tt := range tests {
		for _, open := range []bool{false, true} {
			label := "no open message"
			if open {
				label = "with open message"
			}
			t.Run(tt.name+" ["+label+"]", func(t *testing.T) {
				m := newEventMapper("sess-1")
				if open {
					m.mapEvent(openText)
				}
				got := summarize(t, m.mapEvent(tt.ev))
				want := tt.wantOpen
				if open {
					want = tt.wantAfter
				}
				if want == nil {
					want = []summary{}
				}
				assertSummaries(t, got, want)
			})
		}
	}
}

// TestEventMapperRestartThenNewMessage verifies a restarted response opens
// a fresh message: the discarded attempt is committed and the retry's text
// starts a new message id.
func TestEventMapperRestartThenNewMessage(t *testing.T) {
	m := newEventMapper("sess-1")
	got := make([]Event, 0, 4)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventText, Text: "first attempt"})...)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventAPIRetry, RetryStream: true})...)
	got = append(got, m.mapEvent(agent.LoopEvent{Type: agent.EventText, Text: "second attempt"})...)
	got = append(got, m.finish()...)

	sums := summarize(t, got)
	want := []summary{
		{Type: EventMessageStart, MessageID: "<id>", Role: "assistant"},
		{Type: EventMessageDelta, MessageID: "<id>", Text: "first attempt"},
		{Type: EventMessageComplete, MessageID: "<id>", Content: "first attempt"},
		{Type: EventMessageStart, MessageID: "<id>", Role: "assistant"},
		{Type: EventMessageDelta, MessageID: "<id>", Text: "second attempt"},
		{Type: EventMessageComplete, MessageID: "<id>", Content: "second attempt"},
	}
	assertSummaries(t, sums, want)
	// The two messages must carry distinct ids. Re-run without normalization
	// to check the raw values differ: raw[0] is the first message's start,
	// raw[3] the restarted message's start.
	raw := make([]Event, 0, 4)
	m2 := newEventMapper("sess-1")
	raw = append(raw, m2.mapEvent(agent.LoopEvent{Type: agent.EventText, Text: "a"})...)
	raw = append(raw, m2.mapEvent(agent.LoopEvent{Type: agent.EventAPIRetry, RetryStream: true})...)
	raw = append(raw, m2.mapEvent(agent.LoopEvent{Type: agent.EventText, Text: "b"})...)
	raw = append(raw, m2.finish()...)
	if len(raw) != 6 {
		t.Fatalf("raw events = %+v, want 6", raw)
	}
	if raw[0].MessageID == "" || raw[0].MessageID == raw[3].MessageID {
		t.Errorf("restarted response reused or emptied the message id: %q then %q", raw[0].MessageID, raw[3].MessageID)
	}
}

// TestJSONString covers the permission input encoding: the loop's
// AskPermission receives a display string, which the event carries as a
// JSON string value.
func TestJSONString(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "git status", `"git status"`},
		{"quotes and newline", "say \"hi\"\nnow", "\"say \\\"hi\\\"\\nnow\""},
		{"json-looking", `{"a":1}`, `"{\"a\":1}"`},
		{"empty", "", `""`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(jsonString(tt.in)); got != tt.want {
				t.Errorf("jsonString(%q) = %s, want %s", tt.in, got, tt.want)
			}
		})
	}
}

func TestUsageEvent(t *testing.T) {
	usage := api.Usage{InputTokens: 2, OutputTokens: 3, CacheReadInputTokens: 7}
	events := newEventMapper("id").mapEvent(agent.LoopEvent{Type: agent.EventUsage, Usage: usage})
	if len(events) != 1 || events[0].Type != EventUsage || events[0].Usage == nil || events[0].Usage.PromptInputTokens() != 9 || events[0].Usage.OutputTokens != 3 {
		t.Fatalf("usage event %+v", events)
	}
}
