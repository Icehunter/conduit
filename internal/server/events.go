// Package server implements the conduit local server spine
// (docs/DESKTOP-SERVER-API.md, contract v1): an HTTP + SSE API over the
// agent loop, sessions, permission gate and settings that the Tauri desktop
// app and any other local client talk to. The Rust side only manages the
// sidecar process lifecycle; every agent concern lives here in Go.
//
// The server binds 127.0.0.1 only, optionally requires a bearer token, and
// writes {"port":N,"token":"..."} to a port file after listen so the parent
// process can discover the endpoint.
package server

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
)

// SSE event types from the contract. The server maps agent.LoopEvent
// callbacks into exactly these shapes; it does not invent a second event
// vocabulary.
const (
	EventUsage              = "usage.updated"
	EventQueueUpdated       = "queue.updated"
	EventSessionUpdated     = "session.updated"
	EventMessageStart       = "message.start"
	EventMessageDelta       = "message.delta"
	EventMessageComplete    = "message.complete"
	EventToolStart          = "tool.start"
	EventToolComplete       = "tool.complete"
	EventPermissionRequest  = "permission.request"
	EventPermissionResolved = "permission.resolved"
	EventError              = "error"
)

// Event is one SSE event. Per the contract each event is a single JSON
// object with "type" plus the payload fields for that type, serialized flat:
// only the fields belonging to the emitted type are set (the rest are
// omitted). The field groups below follow the contract table in
// docs/DESKTOP-SERVER-API.md.
type Event struct {
	Progress *runProgress `json:"progress,omitempty"`
	Type     string       `json:"type"`
	Usage    *api.Usage   `json:"usage,omitempty"`

	// queue.updated always includes an array, including [] on drain.
	// MessageID and Content identify a newly promoted user prompt.
	Promoted bool            `json:"promoted,omitempty"`
	Media    *mediaList      `json:"media,omitempty"`
	Queue    *[]queuedPrompt `json:"queue,omitempty"`

	// session.updated: {id, title?, updatedAt}
	ID        string `json:"id,omitempty"`
	Title     string `json:"title,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`

	// message.start / message.delta / message.complete:
	// {messageId, role} / {messageId, text} / {messageId, content}
	MessageID string `json:"messageId,omitempty"`
	Role      string `json:"role,omitempty"`
	Text      string `json:"text,omitempty"`
	Content   string `json:"content,omitempty"`

	// tool.start / tool.complete: {toolCallId, name, input} /
	// {toolCallId, name, output?, isError}. IsError is a pointer so an
	// explicit false survives serialization on tool.complete.
	ToolCallID string          `json:"toolCallId,omitempty"`
	Name       string          `json:"name,omitempty"`
	Input      json.RawMessage `json:"input,omitempty"`
	Output     string          `json:"output,omitempty"`
	IsError    *bool           `json:"isError,omitempty"`

	// permission.request / permission.resolved:
	// {requestId, toolName, input, description} / {requestId, behavior}
	Decision    *desktopDecision `json:"decision,omitempty"`
	RequestID   string           `json:"requestId,omitempty"`
	ToolName    string           `json:"toolName,omitempty"`
	Description string           `json:"description,omitempty"`
	Behavior    string           `json:"behavior,omitempty"`

	// error: {message}
	Message string `json:"message,omitempty"`
}

// Permission answer behaviors from the contract.
const (
	BehaviorAllow = "allow"
	BehaviorDeny  = "deny"
)

// eventMapper converts agent.LoopEvent callbacks from one run into contract
// events. It is stateful because the contract's message lifecycle
// (start/delta/complete) is assembled from the loop's per-delta EventText
// stream: the loop emits no explicit "assistant message begins/ends" event.
//
// Mapping (see mapEvent for the per-case notes):
//
//	EventText          → message.start (first non-empty delta) + message.delta
//	EventThinking      → dropped (no contract slot); commits open text
//	EventToolStart     → subsumed by EventToolUse; commits open text
//	EventToolUse       → tool.start
//	EventToolResult    → tool.complete
//	EventSessionTitle  → session.updated {title}
//	EventAPIRetry (RetryStream), EventProviderFailover, EventTTSR,
//	EventPartial       → commit the in-flight message (the response restarts
//	                     or ends mid-stream; the contract has no
//	                     "attempt discarded" event)
//	EventCompacted     → session.updated (history was replaced)
//	EventUsage → usage.updated (only when the provider reports usage)
//
// EventRateLimit, EventAPIRetry (backoff), EventCost,
//
//	EventNotice, EventCompletion → dropped (no contract slot)
type eventMapper struct {
	sessionID string

	// messageID and text track the assistant message currently streaming.
	// Invariant: messageID != "" iff text holds the message's streamed
	// content so far. Both are cleared by commit.
	messageID string
	text      strings.Builder
}

func newEventMapper(sessionID string) *eventMapper {
	return &eventMapper{sessionID: sessionID}
}

// mapEvent converts one loop event into zero or more contract events.
func (m *eventMapper) mapEvent(ev agent.LoopEvent) []Event {
	switch ev.Type {
	case agent.EventText:
		if ev.Text == "" {
			// The loop emits an empty Text event as a UI wake signal
			// (loop.go "wake TUI to reflect history update"); there is no
			// content to deliver.
			return nil
		}
		if m.messageID == "" {
			// First text of an assistant message: the loop has no dedicated
			// "message begins" event, so the first delta opens the message.
			m.messageID = api.NewUUID()
			start := Event{Type: EventMessageStart, MessageID: m.messageID, Role: "assistant"}
			m.text.WriteString(ev.Text)
			return []Event{
				start,
				{Type: EventMessageDelta, MessageID: m.messageID, Text: ev.Text},
			}
		}
		m.text.WriteString(ev.Text)
		return []Event{{Type: EventMessageDelta, MessageID: m.messageID, Text: ev.Text}}

	case agent.EventThinking:
		// The contract vocabulary has no thinking event; the reasoning delta
		// is dropped. Commit any in-flight answer text first so reasoning and
		// answer never share one message (mirrors the TUI's flush order).
		return m.commitText()

	case agent.EventToolStart:
		// tool.start carries the input, which only arrives complete at
		// EventToolUse, so the streaming-start event is subsumed there.
		// Commit any in-flight answer text (the tool row follows it).
		return m.commitText()

	case agent.EventToolUse:
		out := m.commitText()
		return append(out, Event{
			Type:       EventToolStart,
			ToolCallID: ev.ToolID,
			Name:       ev.ToolName,
			Input:      ev.ToolInput,
		})

	case agent.EventToolResult:
		isError := ev.IsError
		return []Event{{
			Type:       EventToolComplete,
			ToolCallID: ev.ToolID,
			Name:       ev.ToolName,
			Output:     ev.ResultText,
			IsError:    &isError,
		}}

	case agent.EventSessionTitle:
		// A UserPromptSubmit hook renamed the session; Notice carries the
		// title.
		return []Event{{
			Type:      EventSessionUpdated,
			ID:        m.sessionID,
			Title:     ev.Notice,
			UpdatedAt: nowRFC3339(),
		}}

	case agent.EventAPIRetry:
		if !ev.RetryStream {
			// Plain retry backoff: the TUI shows a banner; the contract has
			// no slot for it.
			return nil
		}
		// The response restarts from the top. The contract has no "attempt
		// discarded" event, so close the in-flight message with what was
		// streamed; the restarted response opens a fresh message.
		return m.commitText()

	case agent.EventProviderFailover:
		// The new provider restarts the response; same treatment as a
		// streaming retry.
		return m.commitText()

	case agent.EventTTSR:
		// The correction restarts the response; same treatment.
		return m.commitText()

	case agent.EventPartial:
		// Stream errored mid-turn. The loop keeps the partial blocks in the
		// history Run returns (the runner persists them), and the TUI treats
		// this event as a no-op, surfacing failures from the run's return
		// value instead. Commit the in-flight text so the client's open
		// message settles; the runner emits error if the run itself failed.
		return m.commitText()

	case agent.EventCompacted:
		// The contract vocabulary has no compaction event. The runner
		// persists the compaction block to the transcript; the session's
		// state changed, so refresh the client.
		return []Event{{
			Type:      EventSessionUpdated,
			ID:        m.sessionID,
			UpdatedAt: nowRFC3339(),
		}}

	case agent.EventNotice:
		// Informational (hook messages, warnings) — no contract slot;
		// dropped.
		return nil

	case agent.EventUsage:
		if ev.Usage.PromptInputTokens() == 0 && ev.Usage.OutputTokens == 0 {
			return nil
		}
		return []Event{{Type: EventUsage, Usage: &ev.Usage}}
	case agent.EventRateLimit, agent.EventCost, agent.EventCompletion:
		// Cost, rate-limit headers and the optional completion gate
		// have no contract slot; dropped.
		return nil
	}
	return nil
}

// finish commits any message left open when the run ends. The runner calls
// it after RunPrompt returns so the client always sees a message.complete
// for a message.start it received.
func (m *eventMapper) finish() []Event {
	return m.commitText()
}

// commitText finalizes the in-flight assistant message, if any.
func (m *eventMapper) commitText() []Event {
	if m.messageID == "" {
		return nil
	}
	out := []Event{{
		Type:      EventMessageComplete,
		MessageID: m.messageID,
		Content:   m.text.String(),
	}}
	m.messageID = ""
	m.text.Reset()
	return out
}

// nowRFC3339 is the timestamp format used for updatedAt fields.
func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// jsonString encodes s as a JSON string value. The loop's AskPermission
// callback receives the tool input as a display string (toolPermissionInput:
// a command, a file path, ...), not JSON, so permission.request carries it
// as a JSON string in the input field.
func jsonString(s string) json.RawMessage {
	encoded, err := json.Marshal(s)
	if err != nil {
		// json.Marshal of a string only fails on invalid UTF-8, which
		// replaces rather than errors; unreachable in practice.
		return json.RawMessage(`""`)
	}
	return encoded
}
