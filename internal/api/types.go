package api

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Wire types for /v1/messages.
//
// Reference: https://docs.anthropic.com/en/api/messages, decoded chunks
// 0158.js (creator), 0166.js (alt path).

// MessageRequest is the body of POST /v1/messages.
type MessageRequest struct {
	// RequireCompleted is an opt-in guard for bounded no-tools coding requests.
	// It rejects absent/unknown terminal reasons without changing legacy callers.
	RequireCompleted bool `json:"-"`

	Model     string         `json:"model"`
	MaxTokens int            `json:"max_tokens"`
	System    []SystemBlock  `json:"system,omitempty"`
	Messages  []Message      `json:"messages"`
	Stream    bool           `json:"stream,omitempty"`
	Tools     []ToolDef      `json:"tools,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	// Thinking enables extended thinking (interleaved-thinking-2025-05-14 beta).
	// The manual form is {"type":"enabled","budget_tokens":N}; adaptive-only
	// models take {"type":"adaptive"} with the budget omitted.
	Thinking *ThinkingConfig `json:"thinking,omitempty"`
	// OutputConfig carries response-shaping parameters. Effort controls
	// thinking depth on models where adaptive thinking replaced budget_tokens.
	OutputConfig *OutputConfig `json:"output_config,omitempty"`
	// Thread references a server-side message thread (message-threads-2026-08-12
	// beta). Nil sends the request stateless. A continue request carries only
	// the new messages and omits System and Tools; the thread holds the rest.
	Thread *ThreadConfig `json:"thread,omitempty"`
	// Diagnostics opts into server-side cache comparison: the API names where
	// two requests diverged in the response's diagnostics.cache_miss_reason.
	// Set on every request; PreviousMessageID is null on the first and the
	// previous response's id after that.
	Diagnostics *RequestDiagnostics `json:"diagnostics,omitempty"`
	// Hints are per-request client-hint headers; never part of the body.
	Hints *WireHints `json:"-"`
}

// RequestDiagnostics is the diagnostics object on a request. PreviousMessageID
// is nil on a conversation's first request (sent as JSON null) and the
// previous response's id thereafter.
type RequestDiagnostics struct {
	PreviousMessageID *string `json:"previous_message_id"`
}

// ThinkingConfig enables the extended thinking feature.
// Reference: interleaved-thinking-2025-05-14 beta, effort-2025-11-24 beta.
// Type is "enabled" with a BudgetTokens for the manual form, or "adaptive"
// with the budget omitted on models that removed budget_tokens.
type ThinkingConfig struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

// OutputConfig carries response-shaping parameters. Effort is one of
// "low", "medium", "high" or "max" (some models also accept "xhigh"); it is
// the only thinking-depth control on adaptive-only models. The effort
// parameter is GA on 4.6+; the effort-2025-11-24 beta header is redundant
// there but harmless.
type OutputConfig struct {
	Effort string `json:"effort,omitempty"`
}

// ThreadConfig references a server-side message thread. Type is "create" (the
// first request stores the full conversation under the response id) or
// "continue" (only the new messages are sent; PreviousMessageID is the id of
// the last stored response). Reference: message-threads-2026-08-12 beta.
type ThreadConfig struct {
	Type              string `json:"type"`
	PreviousMessageID string `json:"previous_message_id,omitempty"`
}

// SystemBlock is one block of the multi-block `system` field.
type SystemBlock struct {
	Type         string        `json:"type"`
	Text         string        `json:"text"`
	CacheControl *CacheControl `json:"cache_control,omitempty"`
}

// CacheControl mirrors the prompt-caching directive on system / message blocks.
type CacheControl struct {
	Type  string `json:"type"`            // "ephemeral"
	TTL   string `json:"ttl,omitempty"`   // "5m" | "1h"
	Scope string `json:"scope,omitempty"` // "global" (optional)
}

// ToolDef is a tool declaration in the request `tools` array.
// For standard tools: Name, Description, InputSchema are set; Type is empty (defaults to "custom").
// For native server tools (e.g. web_search_20250305): Type is set; other fields may be empty.
type ToolDef struct {
	// Type is the tool type. Empty means standard custom tool. Examples of
	// native types: "web_search_20250305".
	Type        string         `json:"type,omitempty"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema,omitempty"`

	// CacheControl marks the end of a cacheable tool-list prefix when non-nil.
	// Set on the last ToolDef so the system+tools block is cached as a unit.
	CacheControl *CacheControl `json:"cache_control,omitempty"`

	// EagerInputStreaming asks the API to emit tool-input deltas as the model
	// produces them instead of buffering and validating the whole parameter
	// first. Set on custom tools for streamed requests so large inputs (Write
	// and Edit file bodies) show progress instead of a silent gap.
	EagerInputStreaming bool `json:"eager_input_streaming,omitempty"`

	// DeferLoading declares the tool without expanding its schema until the
	// model references it. A defer_loading tool is excluded from the thinking
	// prefix check until referenced, so it can appear or disappear without
	// invalidating earlier thinking. Used for tools hidden at conversation
	// start (rarely-used or not-yet-enabled) so the tools array stays stable.
	DeferLoading bool `json:"defer_loading,omitempty"`

	// Extra holds additional native-tool fields (e.g. max_uses, allowed_domains).
	// Keys from Extra are merged into the JSON output via custom MarshalJSON.
	Extra map[string]any `json:"-"`
}

// MarshalJSON serialises ToolDef, merging Extra fields into the top-level object.
func (td ToolDef) MarshalJSON() ([]byte, error) {
	// Build a map with all non-empty fields.
	m := make(map[string]any, 7+len(td.Extra))
	if td.Type != "" {
		m["type"] = td.Type
	}
	if td.Name != "" {
		m["name"] = td.Name
	}
	if td.Description != "" {
		m["description"] = td.Description
	}
	if td.InputSchema != nil {
		m["input_schema"] = td.InputSchema
	}
	if td.CacheControl != nil {
		m["cache_control"] = td.CacheControl
	}
	if td.EagerInputStreaming {
		m["eager_input_streaming"] = true
	}
	if td.DeferLoading {
		m["defer_loading"] = true
	}
	for k, v := range td.Extra {
		m[k] = v
	}

	type plain map[string]any
	return json.Marshal(plain(m))
}

// Message is one turn in the conversation.
type Message struct {
	Role    string         `json:"role"` // "user" | "assistant" | "system"
	Content []ContentBlock `json:"content"`

	// ClearAt marks a mid-conversation role:"system" message as turn-scoped:
	// it renders for one turn, then stays in the transcript cleared (no input
	// tokens, not cache-eligible; cache_control on it is a 400). Value is
	// "next_user_message". Requires the mid-conversation-system-clear-at beta.
	// Empty for persistent system and tool-change messages.
	ClearAt string `json:"clear_at,omitempty"`

	// ProviderKind/Provider are conduit-only transcript metadata. They are
	// deliberately excluded from API JSON so resumed local/provider turns stay
	// renderable without sending private routing metadata upstream.
	ProviderKind string `json:"-"`
	Provider     string `json:"-"`
}

// ContentBlock is one block of content in a message.
// Union of text | image | document | tool_use | tool_result | thinking |
// server_tool_use | web_search_tool_result | code_execution_tool_result |
// web_fetch_tool_result. Fields are set according to Type.
type ContentBlock struct {
	// Common
	Type string `json:"type"` // "text" | "image" | "document" | "tool_use" | "tool_result" | "thinking" | "server_tool_use" | "web_search_tool_result" | "code_execution_tool_result" | "web_fetch_tool_result"

	// CacheControl marks this block as a prompt-cache breakpoint when non-nil.
	// Anthropic allows up to 4 breakpoints per request across system + messages.
	CacheControl *CacheControl `json:"cache_control,omitempty"`

	// type=text
	Text string `json:"text,omitempty"`

	// type=thinking (extended thinking block — must be round-tripped to the API verbatim)
	Thinking  string `json:"thinking,omitempty"`
	Signature string `json:"signature,omitempty"` // opaque Anthropic signature on the thinking block

	// type=image or type=document (user-sent content — clipboard paste, file attach)
	// For documents: source.media_type = "application/pdf"
	Source *ImageSource `json:"source,omitempty"`

	// type=tool_use (assistant → us)
	ID    string         `json:"id,omitempty"`    // tool use ID, e.g. "toolu_01..."
	Name  string         `json:"name,omitempty"`  // tool name
	Input map[string]any `json:"input,omitempty"` // parsed tool input

	// ThoughtSignature carries the Gemini thought_signature for tool_use blocks.
	// It is NOT sent to the Anthropic API (json:"-") but is round-tripped to
	// Gemini's OpenAI-compatible endpoint on the first tool_call in each turn.
	ThoughtSignature string `json:"-"`

	// type=tool_result (us → assistant, in a user-role message)
	ToolUseID string `json:"tool_use_id,omitempty"` // matches ID from tool_use block
	IsError   bool   `json:"is_error,omitempty"`
	// ResultContent is the string form of tool_result content. Serialized as
	// {"content": "..."} for backward compatibility with simple text results.
	ResultContent string `json:"content,omitempty"`
	// ResultBlocks is the array form of tool_result content, used when the result
	// contains non-text blocks (e.g. images). When set, serialized as
	// {"content": [{...}, ...]} instead of the string form. Takes precedence
	// over ResultContent if both are set.
	ResultBlocks []ContentBlock `json:"-"`

	// type=server_tool_use (assistant messages — server-side tools like web_search).
	// These are NOT dispatched to local tool executors; the server resolves them.
	// Name (above) is reused for the server tool name — both share the "name" JSON key.
	// ServerToolInput holds the raw JSON input; it is serialized via MarshalJSON
	// as "input" when Type == "server_tool_use" (taking precedence over Input).
	ServerToolInput json.RawMessage `json:"-"`

	// type=web_search_tool_result | code_execution_tool_result | web_fetch_tool_result
	// (user-role messages — the API sends these back automatically).
	// ServerContent holds the nested content blocks returned by the server tool.
	// Serialized as "content" by MarshalJSON when IsServerToolResult() is true.
	ServerContent []ContentBlock `json:"-"`

	// type=tool_addition or tool_removal (blocks inside a mid-conversation
	// role:"system" message). Tool is the {"type":"tool_definition",...} or
	// {"type":"tool_reference",...} wrapper. Serialized as "tool".
	Tool *ToolBlock `json:"-"`
}

// ToolBlock is the tool field of a tool_addition or tool_removal content
// block. Type is "tool_definition" (carrying the full Definition that defines
// or replaces a tool) or "tool_reference" (carrying the Name of a tool already
// declared in tools[], used by tool_removal to withdraw it by reference).
type ToolBlock struct {
	Type       string   `json:"type"`
	Name       string   `json:"name,omitempty"`       // tool_reference
	Definition *ToolDef `json:"definition,omitempty"` // tool_definition
}

// IsServerToolResult reports whether the block is one of the API-managed
// server tool result types: web_search_tool_result, code_execution_tool_result,
// or web_fetch_tool_result. These blocks are sent back by the API automatically
// and must be round-tripped verbatim — conduit does not execute them locally.
func (cb ContentBlock) IsServerToolResult() bool {
	switch cb.Type {
	case "web_search_tool_result", "code_execution_tool_result", "web_fetch_tool_result":
		return true
	}
	return false
}

// MarshalJSON serialises ContentBlock, ensuring the `input` field is always
// present for tool_use blocks even when the map is nil or empty.
// encoding/json's omitempty treats nil and empty maps identically (both
// omitted), but the Anthropic API requires `input` on every tool_use block.
//
// server_tool_use blocks emit "name" and "input" (raw JSON).
// *_tool_result blocks (web_search_tool_result, code_execution_tool_result,
// web_fetch_tool_result) emit "tool_use_id" and "content" (nested blocks).
func (cb ContentBlock) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, 10)
	m["type"] = cb.Type
	if cb.CacheControl != nil {
		m["cache_control"] = cb.CacheControl
	}
	if cb.Text != "" && cb.Type != "tool_result" {
		m["text"] = cb.Text
	}
	// The API requires `thinking` on every thinking block. A model can emit a
	// signed thinking block with no visible reasoning text (Fable does this),
	// and omitempty would drop the key entirely — the API then rejects the
	// whole conversation with
	// `messages.N.content.M.thinking.thinking: Field required`.
	if cb.Type == "thinking" || cb.Thinking != "" {
		m["thinking"] = cb.Thinking
	}
	if cb.Signature != "" {
		m["signature"] = cb.Signature
	}
	if cb.Source != nil {
		m["source"] = cb.Source
	}
	if cb.ID != "" {
		m["id"] = cb.ID
	}
	if cb.Name != "" {
		m["name"] = cb.Name
	}
	switch cb.Type {
	case "tool_use":
		if cb.Input != nil {
			m["input"] = cb.Input
		} else {
			m["input"] = map[string]any{}
		}
	case "server_tool_use":
		// Emit raw input JSON; fall back to empty object so the field is always present.
		if len(cb.ServerToolInput) > 0 {
			m["input"] = cb.ServerToolInput
		} else {
			m["input"] = json.RawMessage("{}")
		}
	case "tool_addition", "tool_removal":
		// Both carry a tool field: a definition (addition) or a reference
		// (removal). The top-level name stays empty for both.
		if cb.Tool != nil {
			m["tool"] = cb.Tool
		}
	}
	if cb.ToolUseID != "" {
		m["tool_use_id"] = cb.ToolUseID
	}
	if cb.IsError {
		m["is_error"] = cb.IsError
	}
	switch {
	case cb.IsServerToolResult() && len(cb.ServerContent) > 0:
		// Server tool results carry a nested content array.
		m["content"] = cb.ServerContent
	case len(cb.ResultBlocks) > 0:
		// ResultBlocks (array form) takes precedence over ResultContent (string form)
		// when present, to support tool results that include images or other media.
		m["content"] = cb.ResultBlocks
	case cb.ResultContent != "":
		m["content"] = cb.ResultContent
	}
	return json.Marshal(m)
}

// UnmarshalJSON deserialises ContentBlock. For most types the default struct
// unmarshalling suffices, but server_tool_use needs ServerToolInput captured as
// raw JSON (the "input" field), and *_tool_result types need ServerContent
// decoded as a nested []ContentBlock array.
func (cb *ContentBlock) UnmarshalJSON(data []byte) error {
	// Use a type alias to avoid infinite recursion.
	type plain ContentBlock
	if err := json.Unmarshal(data, (*plain)(cb)); err != nil {
		return err
	}
	switch cb.Type {
	case "server_tool_use":
		// Capture the raw "input" field as ServerToolInput.
		var raw struct {
			Input json.RawMessage `json:"input"`
		}
		if err := json.Unmarshal(data, &raw); err == nil && len(raw.Input) > 0 {
			cb.ServerToolInput = raw.Input
		}
	case "web_search_tool_result", "code_execution_tool_result", "web_fetch_tool_result":
		// Decode the nested "content" field as a []ContentBlock slice.
		var raw struct {
			Content []ContentBlock `json:"content"`
		}
		if err := json.Unmarshal(data, &raw); err == nil {
			cb.ServerContent = raw.Content
		}
	case "tool_addition", "tool_removal":
		// The "tool" field is json:"-" on the struct, so decode it explicitly
		// to round-trip mid-conversation tool-change blocks through saved
		// history.
		var raw struct {
			Tool *ToolBlock `json:"tool"`
		}
		if err := json.Unmarshal(data, &raw); err == nil {
			cb.Tool = raw.Tool
		}
	}
	return nil
}

// ImageSource is the source payload for a type=image content block.
// Mirrors the Anthropic API image source shape.
type ImageSource struct {
	Type      string `json:"type"`       // "base64"
	MediaType string `json:"media_type"` // "image/png" | "image/jpeg" | "image/gif" | "image/webp"
	Data      string `json:"data"`       // base64-encoded bytes
}

// MessageResponse is the JSON response shape from a non-streaming Messages call.
type MessageResponse struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	Role       string         `json:"role"`
	Model      string         `json:"model"`
	Content    []ContentBlock `json:"content"`
	StopReason string         `json:"stop_reason"`
	Usage      Usage          `json:"usage"`
}

// Usage is the token counter block returned with every response.
type Usage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens,omitempty"`
}

// PromptInputTokens returns the total prompt/context size represented by a
// usage block. Anthropic reports cached prompt tokens separately from
// input_tokens, but they still occupy the model context window.
func (u Usage) PromptInputTokens() int {
	return u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
}

// APIErrorEnvelope is the shape Anthropic returns on 4xx/5xx.
type APIErrorEnvelope struct {
	Type  string   `json:"type"`
	Error APIError `json:"error"`
}

// APIError is the inner error body.
type APIError struct {
	Type    string        `json:"type"`
	Message string        `json:"message"`
	Details *ErrorDetails `json:"details,omitempty"`
}

// ErrorDetails is the error.details object on an API error. error_code names
// one cause inside error.type with a stable string ("enforced_spend_limit_reached"
// on a 429 that is the monthly spend cap, "thread_not_found" on an expired
// message thread). The set grows; callers fall back to Type on a missing or
// unknown code. Unsupported names the feature a thread_unsupported_request
// rejected; treat an unrecognized value as "send without thread".
type ErrorDetails struct {
	ErrorCode   string `json:"error_code,omitempty"`
	Unsupported string `json:"unsupported,omitempty"`
}

// ThinkingMismatch is the parsed `anthropic-thinking-prefix-mismatch` response
// header. The API sets it on a 400 when a replayed thinking block's signature
// is bound to a different conversation, pointing at the first offending block
// so the client can strip from there rather than discarding all thinking.
type ThinkingMismatch struct {
	// MessageIndex/BlockIndex locate the failing block in the request's
	// messages array. HasBlock is false when the header only carried a kind.
	MessageIndex int
	BlockIndex   int
	HasBlock     bool
	// Kind is the server's mismatch classification, when present.
	Kind string
}

// APIStatusError is a non-2xx response decoded into a Go error. Error()
// keeps the same flattened string as before, so text checks written against
// it still match; callers that need structure use errors.As or Classify.
type APIStatusError struct {
	Status  int
	Type    string
	Message string
	// Details is the error.details object when the response carried one.
	Details *ErrorDetails
	// ThinkingMismatch is non-nil when the response carried a parseable
	// anthropic-thinking-prefix-mismatch header.
	ThinkingMismatch *ThinkingMismatch
	// RetryAfter is the delay the server asked for in retry-after-ms or
	// retry-after; zero when absent or unusable.
	RetryAfter time.Duration
	// ResetAt is when the unified rate limit resets
	// (anthropic-ratelimit-unified-reset); zero when absent.
	ResetAt time.Time
	// ShouldRetry is the lowercased x-should-retry header: "true", "false",
	// or "" when the server sent none.
	ShouldRetry string

	text string
}

func (e *APIStatusError) Error() string { return e.text }

// ErrorCode returns error.details.error_code, or "" when the response carried
// no details or no code. Mirrors the Go SDK's apierr.ErrorCode().
func (e *APIStatusError) ErrorCode() string {
	if e == nil || e.Details == nil {
		return ""
	}
	return e.Details.ErrorCode
}

// IsPrefixLockRejection reports whether the error is the strict prefix-lock
// 400 — a replayed thinking block whose signature belongs to another
// conversation. Message phrases mirror CC 2.1.266's detector.
func (e *APIStatusError) IsPrefixLockRejection() bool {
	if e == nil || e.Status != 400 {
		return false
	}
	m := strings.ToLower(e.Message)
	return strings.Contains(m, "not created in this conversation") ||
		strings.Contains(m, "bound to a different conversation")
}

var thinkingMismatchBlockRe = regexp.MustCompile(`^messages\.(\d{1,6})\.content\.(\d{1,6})$`)
var thinkingMismatchKindRe = regexp.MustCompile(`^[a-z_]{1,40}$`)

// ParseThinkingMismatch parses the anthropic-thinking-prefix-mismatch header
// value (`block=messages.N.content.M;kind=word`). Returns nil when the value
// is empty, oversized, or carries neither a well-formed block nor a kind —
// the same acceptance rules CC applies. Only the first occurrence of a key
// is honoured.
func ParseThinkingMismatch(v string) *ThinkingMismatch {
	if v == "" || len(v) > 2048 {
		return nil
	}
	fields := map[string]string{}
	for part := range strings.SplitSeq(v, ";") {
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(part[:eq])
		if _, dup := fields[k]; !dup {
			fields[k] = strings.TrimSpace(part[eq+1:])
		}
	}
	out := &ThinkingMismatch{}
	if m := thinkingMismatchBlockRe.FindStringSubmatch(fields["block"]); m != nil {
		// Bounded to 6 digits by the regexp, so Atoi cannot fail.
		out.MessageIndex, _ = strconv.Atoi(m[1])
		out.BlockIndex, _ = strconv.Atoi(m[2])
		out.HasBlock = true
	}
	if k := fields["kind"]; thinkingMismatchKindRe.MatchString(k) {
		out.Kind = k
	}
	if !out.HasBlock && out.Kind == "" {
		return nil
	}
	return out
}
