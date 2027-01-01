package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/sse"
)

type progressTimeoutKey struct{}

type progressTimeout struct {
	duration time.Duration
	cancel   context.CancelCauseFunc
}

// WithStreamProgressTimeout bounds waits for response headers and parsed SSE
// events. It cancels the turn so the agent cannot retry a stalled request.
// Each stream owns its timer, leaving tools and permission prompts untimed.
func WithStreamProgressTimeout(ctx context.Context, duration time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	return context.WithValue(ctx, progressTimeoutKey{}, progressTimeout{duration, cancel}), func() { cancel(nil) }
}

// Stream is an open SSE connection. Call Next() until io.EOF; always Close().
type Stream struct {
	body   io.ReadCloser
	parser *sse.Parser
	// ResponseHeader holds the HTTP response headers from the initial connection.
	// Use this to read rate-limit headers (anthropic-ratelimit-*).
	ResponseHeader http.Header
	// idle is non-nil for streams built from a live HTTP response; nil for
	// streams built via NewStreamFromReader (test fixtures), which have no
	// idle-timeout behavior.
	idle          *idleTimeoutReadCloser
	progressTimer *time.Timer
	progressLimit time.Duration
}

// Next returns the next non-skipped event, or io.EOF when the stream ends.
// Sentinel: a *sse.Error means the API surfaced an error event mid-stream.
// An idle timeout wraps ErrStreamIdleTimeout, and a stream cut off mid-event
// wraps ErrStreamTruncated.
func (s *Stream) Next() (sse.Event, error) {
	ev, err := s.parser.Next()
	// The SSE parser discards pings and comments, which can otherwise
	// keep a stalled model connected indefinitely.
	if err == nil && s.progressTimer != nil {
		s.progressTimer.Reset(s.progressLimit)
	}
	if err != nil && s.idle != nil && s.idle.TimedOut() {
		return sse.Event{}, fmt.Errorf("api: stream: idle timeout — no data received for %s: %w: %w", streamIdleTimeout, ErrStreamIdleTimeout, err)
	}
	if errors.Is(err, sse.ErrTruncated) {
		return sse.Event{}, fmt.Errorf("%w: %w", ErrStreamTruncated, err)
	}
	return ev, err
}

// Close releases the underlying HTTP connection. Safe to call multiple times.
func (s *Stream) Close() error {
	if s.body == nil {
		return nil
	}
	if s.progressTimer != nil {
		s.progressTimer.Stop()
	}
	err := s.body.Close()
	s.body = nil
	return err
}

// NewStreamFromReader constructs a Stream that reads SSE events from r.
// The reader is adopted; the caller must not use it after this call.
// Intended for unit tests — production code creates Streams via StreamMessage.
func NewStreamFromReader(r io.ReadCloser) *Stream {
	return &Stream{
		body:   r,
		parser: sse.NewParser(r),
	}
}

// StreamMessage opens an event-stream connection using the configured provider
// wire dialect. Headers and 401 retry mirror CreateMessage. The caller is
// responsible for reading until io.EOF and calling Close.
//
// Reference: decoded/0158.js (create), 0137.js (SSE consumption), 4500.js
// (retry semantics). The wire is HTTP+SSE — no protobuf/binary framing.
func (c *Client) StreamMessage(ctx context.Context, req *MessageRequest) (*Stream, error) {
	limit, ok := ctx.Value(progressTimeoutKey{}).(progressTimeout)
	if !ok || limit.duration <= 0 {
		return c.transport.StreamMessage(ctx, c, req)
	}
	timer := time.AfterFunc(limit.duration, func() {
		limit.cancel(fmt.Errorf("provider stopped responding for %s. Try again or choose another model", limit.duration))
	})
	stream, err := c.transport.StreamMessage(ctx, c, req)
	if err != nil {
		timer.Stop()
		return nil, err
	}
	stream.progressTimer, stream.progressLimit = timer, limit.duration
	return stream, nil
}

// StreamMessage opens an Anthropic Messages API SSE stream at
// /v1/messages?beta=true.
func (anthropicMessagesTransport) StreamMessage(ctx context.Context, c *Client, req *MessageRequest) (*Stream, error) {
	// Force stream:true so a forgetful caller doesn't get a non-stream JSON
	// response back from the server (which would fail to parse as SSE and
	// give a confusing error).
	req2 := *sanitizeAnthropicRequest(req, c.cfg)
	req2.Stream = true

	body, err := json.Marshal(&req2)
	if err != nil {
		return nil, fmt.Errorf("api: marshal stream request: %w", err)
	}

	// streamCtx (not ctx) is what the HTTP request is built with below, so the
	// idle-timeout wrapper's cancel can actually interrupt an in-flight read —
	// Go's transport only tears down the connection for the exact context the
	// request was created with.
	streamCtx, cancel := context.WithCancel(ctx)

	// Pass req.Model (original, pre-sanitize) so filterBetasForModel can see any
	// conduit-internal suffixes (e.g. "[1m]") and gate beta headers correctly.
	extra := c.requestHeaders(req)
	resp, err := c.doWithRetryAndAuth(streamCtx, func() (*http.Response, error) {
		return c.doStream(streamCtx, body, req.Model, req.Hints, extra)
	})
	if err != nil {
		cancel()
		return nil, err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := c.decodeError(resp)
		_ = resp.Body.Close()
		cancel()
		return nil, err
	}

	if !strings.Contains(resp.Header.Get("Content-Type"), "event-stream") {
		// Server didn't honor stream:true. Treat as error rather than
		// silently swallowing JSON as SSE garbage.
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("api: stream: server returned non-SSE Content-Type=%q body=%s",
			resp.Header.Get("Content-Type"), strings.TrimSpace(string(raw)))
	}

	idle := newIdleTimeoutReadCloser(resp.Body, streamIdleTimeout, cancel)
	return &Stream{
		body:           idle,
		parser:         sse.NewParser(idle),
		ResponseHeader: resp.Header,
		idle:           idle,
	}, nil
}

// doStream is the streaming counterpart to do(). It uses the same headers
// but does not buffer the response body.
func (c *Client) doStream(ctx context.Context, body []byte, model string, hints *WireHints, extra map[string]string) (*http.Response, error) {
	url := strings.TrimRight(c.cfg.BaseURL, "/") + "/v1/messages?beta=true"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("api: build stream request: %w", err)
	}
	c.applyHeaders(httpReq.Header, model, hints, extra)

	if os.Getenv("CLAUDE_GO_DEBUG_HTTP") == "1" {
		fmt.Fprintf(os.Stderr, "\n[CLAUDE_GO_DEBUG_HTTP] >>> POST %s\n", url)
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
		return nil, fmt.Errorf("api: send stream: %w", err)
	}
	return resp, nil
}
