package api

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// AnthropicVersion is the value sent for the `anthropic-version` header on
// every request. Hardcoded to match decoded/0168.js:370.
const AnthropicVersion = "2023-06-01"

// SDKPackageVersion is the @anthropic-ai/sdk version we identify as. The
// real CLI bundles SDK 0.128.0 (wire-fingerprint 2.1.292); since Anthropic's
// API rate-limits clients whose Stainless headers don't look like the official
// CLI's, we report the same string.
const SDKPackageVersion = "0.128.0"

// StainlessRuntimeVersion is the Node version the real CLI's Bun runtime
// reports in X-Stainless-Runtime-Version (live-captured 2026-12-25 from
// CC 2.1.358; see scripts/wire-check/history/2.1.358/live-capture.json).
const StainlessRuntimeVersion = "v26.12.1"

// NewUUID returns a random RFC 4122 v4 UUID in canonical lowercase form.
func NewUUID() string {
	var b [16]byte
	_, _ = crand.Read(b[:]) // crypto/rand never fails on supported platforms
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[:4]) + "-" +
		hex.EncodeToString(b[4:6]) + "-" +
		hex.EncodeToString(b[6:8]) + "-" +
		hex.EncodeToString(b[8:10]) + "-" +
		hex.EncodeToString(b[10:])
}

const (
	ProviderKindOpenAICompatible = "openai-compatible"
	ProviderKindOpenAIResponses  = "openai-responses"
)

// Config configures a Client.
type Config struct {
	// ProviderKind selects the request/response wire dialect. Empty means
	// Anthropic Messages API. ProviderKindOpenAICompatible uses
	// /chat/completions. ProviderKindOpenAIResponses uses /responses.
	ProviderKind string
	// BaseURL is the API origin, e.g. https://api.anthropic.com. No trailing slash.
	BaseURL string
	// AuthToken is the OAuth bearer token. Required when APIKey is empty.
	// Mutually exclusive with APIKey at runtime — set exactly one.
	AuthToken string
	// APIKey is the legacy x-api-key. Set this xor AuthToken.
	APIKey string
	// BetaHeaders are joined into the `anthropic-beta` header.
	// For OAuth-Max users include "oauth-2025-04-20".
	BetaHeaders []string
	// SessionID becomes the X-Claude-Code-Session-Id header.
	SessionID string
	// UserAgent overrides the default User-Agent. Leave empty for default.
	UserAgent string
	// ClaudeCodeID is the value of the `x-app` header. Defaults to "cli".
	ClaudeCodeID string
	// OnAuth401 is called when the API returns 401 to refresh credentials.
	// It must update the same Client's AuthToken and return nil to retry,
	// or return an error to surface to the caller. The retry is done at
	// most once per outbound request. Reference: decoded/4500.js:32-44.
	OnAuth401 func(ctx context.Context) error
	// ExtraHeaders are merged into every request after the standard set.
	// Use for headers like `anthropic-dangerous-direct-browser-access` that
	// the real CLI sends but aren't part of the canonical core set.
	ExtraHeaders map[string]string
	// StripCacheControlScope removes the Anthropic prompt-cache `scope` field.
	// GitHub Copilot's /v1/messages shim accepts ephemeral cache_control but
	// rejects the newer scoped cache shape.
	StripCacheControlScope bool
	// OpenAIResponsesSystemAsInstructions sends System blocks as a top-level
	// Responses `instructions` field instead of a developer input item. The
	// ChatGPT/Codex product-account endpoint follows Codex CLI's shape here.
	OpenAIResponsesSystemAsInstructions bool
	// OpenAIResponsesOmitMaxOutputTokens leaves max_output_tokens unset.
	// ChatGPT/Codex applies account-specific defaults and rejects some normal
	// API request shapes.
	OpenAIResponsesOmitMaxOutputTokens bool
	// OpenAIResponsesStore, when non-nil, sends the Responses store flag.
	// ChatGPT/Codex requires this to be explicitly false.
	OpenAIResponsesStore *bool
	// ExtraBody is merged into the outgoing JSON body for the OpenAI-compatible
	// chat transport (ProviderKindOpenAICompatible). Use for vendor/model-
	// specific request fields the core request shape doesn't model, e.g.
	// llama.cpp/LM Studio's `chat_template_kwargs: {"enable_thinking": false}`
	// to stop a reasoning model from spending its whole budget on thinking.
	// It is applied as a JSON merge patch (RFC 7396): objects merge key by
	// key, any other value replaces the generated one, and null deletes it.
	ExtraBody map[string]any
	// RequestHeaders, when set, returns headers computed from the request
	// being sent (e.g. Copilot's x-initiator). It is evaluated once per
	// CreateMessage/StreamMessage call, so retries resend the same values,
	// and applied after every other header on all three transports.
	RequestHeaders func(*MessageRequest) map[string]string
	// ReasoningReplay controls when the OpenAI-compatible chat transport sends
	// an assistant turn's reasoning back as reasoning_content (or reasoning):
	// ReasoningReplayAuto (the default, also used for unknown values),
	// ReasoningReplayOn or ReasoningReplayOff. See reasoningPolicy.
	ReasoningReplay string
	// ToolCallFormat selects how the OpenAI-compatible chat transport carries
	// tool calls: ToolCallFormatNative (the default, also used for unknown
	// values) sends `tools`; ToolCallFormatHermes and ToolCallFormatQwen3 put
	// the tool schemas in the system prompt and parse <tool_call> blocks out
	// of the reply; ToolCallFormatAuto is native until the server rejects
	// tools, then hermes for that model.
	ToolCallFormat string
	// ModelVision reports whether model accepts image input; known is false
	// when the model is not in the caller's catalog. The OpenAI transports
	// replace images with a text note for a model known to lack vision, and
	// send them otherwise.
	ModelVision func(model string) (vision, known bool)
	// OpenAIResponsesPromptCacheKey sends prompt_cache_key on /responses
	// requests: the request's WireHints.SessionID, else SessionID.
	OpenAIResponsesPromptCacheKey bool
	// OpenAIResponsesReplayReasoning makes a /responses request with
	// store=false ask for reasoning.encrypted_content, and replays the
	// encrypted reasoning items of earlier turns (ChatGPT/Codex).
	OpenAIResponsesReplayReasoning bool
	// ResponseHeaderTimeout bounds the wait from sending a request to the
	// first response headers, on every transport. Zero means 5 minutes, or
	// none for a local or LAN base URL; a negative value disables it.
	// Separate from the stream idle timeout.
	ResponseHeaderTimeout time.Duration
}

// Client sends message requests through the configured wire transport.
type Client struct {
	mu        sync.Mutex // guards cfg.AuthToken across refresh, and reasoningField
	cfg       Config
	http      *http.Client
	transport messageTransport
	// reasoningField is the delta field ("reasoning_content" or "reasoning")
	// this provider last streamed reasoning in; replayed reasoning uses the
	// same field. Empty until the provider streams any.
	reasoningField string
	// noEffort holds models whose server rejected reasoning_effort, so later
	// requests skip it. Guarded by mu.
	noEffort map[string]bool
	// noTools holds models whose server rejected `tools` under tool format
	// auto, so later requests use in-text tool calling.
	noTools map[string]bool
}

type messageTransport interface {
	CreateMessage(context.Context, *Client, *MessageRequest) (*MessageResponse, error)
	StreamMessage(context.Context, *Client, *MessageRequest) (*Stream, error)
}

type anthropicMessagesTransport struct{}
type openAIChatTransport struct{}
type openAIResponsesTransport struct{}

func transportForProviderKind(kind string) messageTransport {
	switch kind {
	case ProviderKindOpenAICompatible:
		return openAIChatTransport{}
	case ProviderKindOpenAIResponses:
		return openAIResponsesTransport{}
	default:
		return anthropicMessagesTransport{}
	}
}

// NewClient returns a Client. If httpClient is nil, http.DefaultClient is used.
func NewClient(cfg Config, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if cfg.ClaudeCodeID == "" {
		cfg.ClaudeCodeID = "cli"
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = fmt.Sprintf("claude-cli/0.0.0 (%s/%s)", runtime.GOOS, runtime.GOARCH)
	}
	return &Client{cfg: cfg, http: httpClient, transport: transportForProviderKind(cfg.ProviderKind)}
}

// SetAuthToken updates the bearer token used for subsequent requests.
// Safe to call from any goroutine, including from inside an OnAuth401 callback.
func (c *Client) SetAuthToken(tok string) {
	c.mu.Lock()
	c.cfg.AuthToken = tok
	c.mu.Unlock()
}

// ProviderKind returns the wire dialect the client speaks:
// ProviderKindOpenAICompatible, ProviderKindOpenAIResponses, or "" for the
// Anthropic Messages API, which is also what an unrecognised
// Config.ProviderKind falls back to. A nil client returns "".
func (c *Client) ProviderKind() string {
	if c == nil || c.SpeaksAnthropicMessages() {
		return ""
	}
	return c.cfg.ProviderKind
}

// SpeaksAnthropicMessages reports whether requests go out on the Anthropic
// Messages API (/v1/messages). That includes non-Anthropic endpoints serving
// the same API, such as Copilot's Messages shim. False for a nil client.
func (c *Client) SpeaksAnthropicMessages() bool {
	if c == nil {
		return false
	}
	_, ok := c.transport.(anthropicMessagesTransport)
	return ok
}

// BaseHost returns the host of the client's base URL, "" when unset or
// unparsable.
func (c *Client) BaseHost() string {
	if c == nil {
		return ""
	}
	u, err := url.Parse(c.cfg.BaseURL)
	if err != nil {
		return ""
	}
	return u.Host
}

// FirstPartyAnthropic reports whether the client speaks the Anthropic Messages
// API to the first-party endpoint: an empty base URL or api.anthropic.com.
func (c *Client) FirstPartyAnthropic() bool {
	return c.SpeaksAnthropicMessages() && isFirstPartyBaseURL(c.cfg.BaseURL)
}

func sanitizeAnthropicRequest(req *MessageRequest, cfg Config) *MessageRequest {
	if req == nil {
		return req
	}
	// Strip conduit-internal model suffixes (e.g. "[1m]") before the model ID
	// reaches the wire. These suffixes control context-window and beta-header
	// behaviour internally but are not valid Anthropic API model identifiers.
	hasSuffix := strings.HasSuffix(strings.ToLower(req.Model), "[1m]")
	msgs, msgsChanged := dropNonAnthropicThinkingBlocks(req.Messages)
	if !cfg.StripCacheControlScope && !hasSuffix && !msgsChanged {
		return req
	}
	out := *req
	if msgsChanged {
		out.Messages = msgs
	}
	if hasSuffix {
		out.Model = req.Model[:len(req.Model)-4]
	}
	if cfg.StripCacheControlScope && len(req.System) > 0 {
		out.System = append([]SystemBlock(nil), req.System...)
		for i := range out.System {
			if out.System[i].CacheControl == nil || out.System[i].CacheControl.Scope == "" {
				continue
			}
			cc := *out.System[i].CacheControl
			cc.Scope = ""
			out.System[i].CacheControl = &cc
		}
	}
	return &out
}

// dropNonAnthropicThinkingBlocks removes thinking blocks Anthropic cannot
// verify: those with no signature, and those signed by the OpenAI Responses
// transport (reasoningSignaturePrefix), which reach history when a session
// moves from Codex to Claude or resumes after a model switch. The API requires `signature` on every thinking block replayed in history;
// an unsigned one only arises when a stream was cut before its
// signature_delta arrived, and replaying it 400s the entire conversation
// rather than just that turn. Messages left with no content are dropped —
// a thinking-only assistant message holds no tool_use, so nothing is orphaned.
//
// The input is returned untouched (changed=false) when every thinking block is
// signed, which is the common case.
func dropNonAnthropicThinkingBlocks(msgs []Message) ([]Message, bool) {
	needsWork := false
	for _, m := range msgs {
		for _, cb := range m.Content {
			if isNonAnthropicThinking(cb) {
				needsWork = true
				break
			}
		}
		if needsWork {
			break
		}
	}
	if !needsWork {
		return msgs, false
	}
	out := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		blocks := make([]ContentBlock, 0, len(m.Content))
		for _, cb := range m.Content {
			if isNonAnthropicThinking(cb) {
				continue
			}
			blocks = append(blocks, cb)
		}
		if len(blocks) == 0 {
			continue
		}
		m.Content = blocks
		out = append(out, m)
	}
	return out, true
}

// isNonAnthropicThinking reports a thinking block that must not be replayed on
// the Anthropic wire: unsigned, or carrying an OpenAI Responses signature.
func isNonAnthropicThinking(cb ContentBlock) bool {
	return cb.Type == "thinking" && (cb.Signature == "" || strings.HasPrefix(cb.Signature, reasoningSignaturePrefix))
}

// CreateMessage performs a non-streaming message request using the configured
// provider wire dialect.
//
// On 401 the Client invokes OnAuth401 to refresh credentials, then retries
// the same request once. Reference: decoded/4500.js:32-44 (single retry on
// 401 after refresh handler runs).
//
// Errors from the API are returned as a fmt.Errorf-wrapped error containing
// the error type and message, so callers can `errors.As` against APIError
// for finer control once we add typed errors in M2.
func (c *Client) CreateMessage(ctx context.Context, req *MessageRequest) (*MessageResponse, error) {
	out, err := c.transport.CreateMessage(ctx, c, req)
	if err == nil && req != nil && req.RequireCompleted && (out == nil || out.StopReason != "end_turn") {
		return nil, fmt.Errorf("api: bounded request did not finish normally")
	}
	return out, err
}

func (c *Client) doWithRetryAndAuth(ctx context.Context, send func() (*http.Response, error)) (*http.Response, error) {
	resp, err := withRetry(ctx, send)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized || c.cfg.OnAuth401 == nil {
		return resp, nil
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if err := c.cfg.OnAuth401(ctx); err != nil {
		return nil, fmt.Errorf("api: refresh on 401: %w", err)
	}
	return withRetry(ctx, send)
}

// nonStreamingTimeout is the per-request deadline applied to CreateMessage
// calls. Streaming calls are excluded — they can take minutes. 5 minutes is
// generous for a non-streaming response; a trickling server won't hang forever.
const nonStreamingTimeout = 5 * time.Minute

// CreateMessage performs a non-streaming POST /v1/messages?beta=true.
func (anthropicMessagesTransport) CreateMessage(ctx context.Context, c *Client, req *MessageRequest) (*MessageResponse, error) {
	// Apply a per-request timeout for non-streaming calls. The caller's ctx
	// may have no deadline (e.g. context.Background()), leaving the request
	// open indefinitely if the server trickles bytes. Streaming calls do not
	// use CreateMessage, so this timeout is safe to apply unconditionally.
	tctx, cancel := context.WithTimeout(ctx, nonStreamingTimeout)
	defer cancel()
	ctx = tctx

	req2 := sanitizeAnthropicRequest(req, c.cfg)
	body, err := json.Marshal(req2)
	if err != nil {
		return nil, fmt.Errorf("api: marshal request: %w", err)
	}

	// withRetry handles 429 with exponential backoff, mirroring StreamMessage.
	// Pass req.Model (original, pre-sanitize) so filterBetasForModel can see any
	// conduit-internal suffixes (e.g. "[1m]") and gate beta headers correctly.
	extra := c.requestHeaders(req)
	resp, err := c.doWithRetryAndAuth(ctx, func() (*http.Response, error) {
		return c.do(ctx, body, req.Model, req.Hints, extra)
	})
	if err != nil {
		return nil, err
	}
	defer func() { _, _ = io.Copy(io.Discard, resp.Body); _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, c.decodeError(resp)
	}

	var out MessageResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("api: decode response: %w", err)
	}
	return &out, nil
}

// do builds and sends the request. The body is buffered, so retries simply
// rebuild a fresh reader from the same bytes. extra is the call's
// requestHeaders result.
func (c *Client) do(ctx context.Context, body []byte, model string, hints *WireHints, extra map[string]string) (*http.Response, error) {
	url := strings.TrimRight(c.cfg.BaseURL, "/") + "/v1/messages?beta=true"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("api: build request: %w", err)
	}
	c.applyHeaders(httpReq.Header, model, hints, extra)

	if os.Getenv("CLAUDE_GO_DEBUG_HTTP") == "1" {
		fmt.Fprintf(os.Stderr, "\n[CLAUDE_GO_DEBUG_HTTP] >>> POST %s\n", url)
		// Print headers in stable alphabetical order. Redact Authorization.
		keys := make([]string, 0, len(httpReq.Header))
		for k := range httpReq.Header {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := httpReq.Header.Get(k)
			if isCredentialHeader(k) {
				v = "(redacted)"
			}
			fmt.Fprintf(os.Stderr, "  %s: %s\n", k, v)
		}
		fmt.Fprintf(os.Stderr, "  body bytes: %d\n", len(body))
	}

	resp, err := c.doWithHeaderTimeout(httpReq)
	if err != nil {
		return nil, fmt.Errorf("api: send: %w", err)
	}
	return resp, nil
}

func (c *Client) applyHeaders(h http.Header, model string, hints *WireHints, extra map[string]string) {
	c.mu.Lock()
	tok := c.cfg.AuthToken
	apiKey := c.cfg.APIKey
	c.mu.Unlock()

	h.Set("Accept", "application/json")
	h.Set("Content-Type", "application/json")
	h.Set("User-Agent", c.cfg.UserAgent)
	h.Set("anthropic-version", AnthropicVersion)
	h.Set("x-app", c.cfg.ClaudeCodeID)
	if c.cfg.SessionID != "" {
		h.Set("X-Claude-Code-Session-Id", c.cfg.SessionID)
	}
	if len(c.cfg.BetaHeaders) > 0 {
		betas := filterBetasForModel(c.cfg.BetaHeaders, model)
		if len(betas) > 0 {
			// Decoded reference joins with comma-no-space via Array.toString
			// (decoded/0158.js:55,67,84). Match exactly for byte equivalence.
			h.Set("anthropic-beta", strings.Join(betas, ","))
		}
	}

	// Stainless SDK fingerprint headers. The official CLI ships these on
	// every request via @anthropic-ai/sdk; the API rate-limits clients
	// missing them, so we replicate them exactly. Reference:
	// decoded/0168.js:362-370 (call site) and decoded/0133.js:47-95
	// (AQK() builder), with version literal D4H="0.81.0".
	h.Set("X-Stainless-Lang", "js")
	h.Set("X-Stainless-Package-Version", SDKPackageVersion)
	h.Set("X-Stainless-OS", stainlessOS())
	h.Set("X-Stainless-Arch", stainlessArch())
	h.Set("X-Stainless-Runtime", "node")
	h.Set("X-Stainless-Runtime-Version", StainlessRuntimeVersion)

	// Per-request correlation ID — new in v133 (CLIENT_REQUEST_ID_HEADER).
	h.Set("x-client-request-id", NewUUID())

	if tok != "" {
		h.Set("Authorization", "Bearer "+tok)
	} else if apiKey != "" {
		h.Set("x-api-key", apiKey)
	}

	applyWireHints(h, hints, isFirstPartyBaseURL(c.cfg.BaseURL), hintHeadersEnabled(c.cfg.BaseURL))

	// Merge caller-supplied extras, then the per-request ones. Identity and
	// authentication headers are locked and cannot be overridden by either,
	// to prevent spoofing.
	for _, set := range []map[string]string{c.cfg.ExtraHeaders, extra} {
		for k, v := range set {
			if !lockedHeaders[strings.ToLower(k)] {
				h.Set(k, v)
			}
		}
	}
}

// requestHeaders evaluates Config.RequestHeaders for req, or returns nil when
// none is configured. Transports call it once per call, before any retry.
func (c *Client) requestHeaders(req *MessageRequest) map[string]string {
	if c.cfg.RequestHeaders == nil || req == nil {
		return nil
	}
	return c.cfg.RequestHeaders(req)
}

// lockedHeaders is the set of header names (lower-cased) that ExtraHeaders
// must not override. These carry identity, auth, and wire-fingerprint
// information that must match what the server expects.
var lockedHeaders = map[string]bool{
	"user-agent":                  true,
	"x-app":                       true,
	"authorization":               true,
	"anthropic-beta":              true,
	"x-api-key":                   true,
	"x-stainless-lang":            true,
	"x-stainless-package-version": true,
	"x-stainless-runtime":         true,
	"x-stainless-runtime-version": true,
	"x-stainless-timeout":         true,
}

// stainlessOS maps GOOS to the value the Stainless SDK reports
// (decoded/0133.js:104-114, function Jg8).
func stainlessOS() string {
	switch runtime.GOOS {
	case "darwin":
		return "MacOS"
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	case "freebsd":
		return "FreeBSD"
	case "openbsd":
		return "OpenBSD"
	default:
		return "Other:" + runtime.GOOS
	}
}

// stainlessArch maps GOARCH to the value the Stainless SDK reports
// (decoded/0133.js:96-103, function jg8).
func stainlessArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "x32"
	case "arm":
		return "arm"
	case "arm64":
		return "arm64"
	default:
		return "other:" + runtime.GOARCH
	}
}

// decodeErrorFromResp is the package-level error decoder used by retry logic
// before the Client is available (e.g. inside withRetry).
func decodeErrorFromResp(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return newStatusError(resp, raw, rateLimitSuffix(resp, []string{
		"anthropic-ratelimit-unified-status",
		"anthropic-ratelimit-requests-remaining",
		"anthropic-ratelimit-input-tokens-remaining",
	}))
}

// rateLimitSuffix renders retry-after plus the listed rate-limit headers as a
// " [k=v …]" suffix on 429 responses, or "" otherwise. Headers are documented
// at https://docs.anthropic.com/en/api/rate-limits.
func rateLimitSuffix(resp *http.Response, headers []string) string {
	if resp.StatusCode != http.StatusTooManyRequests {
		return ""
	}
	var bits []string
	if v := resp.Header.Get("retry-after"); v != "" {
		bits = append(bits, "retry-after="+v+"s")
	}
	for _, h := range headers {
		if v := resp.Header.Get(h); v != "" {
			bits = append(bits, strings.TrimPrefix(h, "anthropic-ratelimit-")+"="+v)
		}
	}
	if len(bits) == 0 {
		return ""
	}
	return " [" + strings.Join(bits, " ") + "]"
}

// newStatusError builds the APIStatusError for a non-2xx response. The
// flattened text matches the historical fmt.Errorf output byte-for-byte.
func newStatusError(resp *http.Response, raw []byte, rl string) *APIStatusError {
	e := &APIStatusError{
		Status:           resp.StatusCode,
		ThinkingMismatch: ParseThinkingMismatch(resp.Header.Get("anthropic-thinking-prefix-mismatch")),
		RetryAfter:       retryAfterFromHeaders(resp.Header),
		ResetAt:          resetFromHeaders(resp.Header),
		ShouldRetry:      strings.ToLower(strings.TrimSpace(resp.Header.Get("x-should-retry"))),
	}
	var env APIErrorEnvelope
	if err := json.Unmarshal(raw, &env); err == nil && env.Error.Type != "" {
		e.Type = env.Error.Type
		e.Message = env.Error.Message
		e.Details = env.Error.Details
		e.text = fmt.Sprintf("api: %d %s: %s: %s%s",
			resp.StatusCode, http.StatusText(resp.StatusCode), env.Error.Type, env.Error.Message, rl)
		return e
	}
	e.Message = strings.TrimSpace(string(raw))
	e.text = fmt.Sprintf("api: %d %s: %s%s",
		resp.StatusCode, http.StatusText(resp.StatusCode), e.Message, rl)
	return e
}

// isCredentialHeader returns true for any header whose value should be
// redacted in debug output. Covers all common credential header names plus
// any header whose name contains "token", "secret", "api-key", or "auth".
func isCredentialHeader(name string) bool {
	lower := strings.ToLower(name)
	explicit := map[string]bool{
		"authorization":       true,
		"x-api-key":           true,
		"cookie":              true,
		"set-cookie":          true,
		"anthropic-api-key":   true,
		"x-anthropic-api-key": true,
	}
	if explicit[lower] {
		return true
	}
	for _, kw := range []string{"token", "secret", "api-key", "-auth"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func (c *Client) decodeError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	// Debug hatch: when CLAUDE_GO_DEBUG_HTTP=1 dump the raw response body
	// + status line + selected headers to stderr so we can see what the API
	// is actually rejecting. Off by default; never includes Authorization.
	if os.Getenv("CLAUDE_GO_DEBUG_HTTP") == "1" {
		fmt.Fprintf(os.Stderr, "\n[CLAUDE_GO_DEBUG_HTTP] %d %s\n", resp.StatusCode, http.StatusText(resp.StatusCode))
		for _, h := range []string{
			"request-id",
			"x-should-retry",
			"retry-after",
			"anthropic-ratelimit-unified-status",
			"anthropic-ratelimit-unified-reset",
			"anthropic-ratelimit-unified-fallback-percentage",
			"anthropic-ratelimit-unified-overage-status",
			"anthropic-ratelimit-unified-overage-disabled-reason",
			"anthropic-organization-id",
			"cf-ray",
		} {
			if v := resp.Header.Get(h); v != "" {
				fmt.Fprintf(os.Stderr, "  %s: %s\n", h, v)
			}
		}
		fmt.Fprintf(os.Stderr, "  body: %s\n", strings.TrimSpace(string(raw)))
	}

	// Surface rate-limit context when the API tells us we're throttled.
	rl := rateLimitSuffix(resp, []string{
		"anthropic-ratelimit-unified-status",
		"anthropic-ratelimit-unified-reset",
		"anthropic-ratelimit-unified-fallback-percentage",
		"anthropic-ratelimit-requests-remaining",
		"anthropic-ratelimit-requests-reset",
		"anthropic-ratelimit-input-tokens-remaining",
		"anthropic-ratelimit-input-tokens-reset",
		"anthropic-ratelimit-output-tokens-remaining",
		"anthropic-ratelimit-output-tokens-reset",
	})
	return newStatusError(resp, raw, rl)
}
