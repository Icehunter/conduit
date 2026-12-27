package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/compact"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
)

// threadServer implements the message-threads rules of the Messages API: it
// stores conversations by response id, rejects misuse with the documented
// error codes, and records the conversation the model sees on each request.
type threadServer struct {
	t   *testing.T
	url *url.URL

	mu      sync.Mutex
	threads map[string]*storedThread
	n       int
	// Accepted conversation requests, in order.
	modes []string
	views [][]api.Message
	model []string

	// fail, when set, may answer request n itself by returning true.
	fail func(w http.ResponseWriter, n int, mode string) bool
	// reply returns the SSE for request n; nil or "" is a plain text reply.
	reply func(n int) string
	// cutAt is a request that gets half a reply, then hangs or, with cutDrops,
	// loses the connection.
	cutAt    int
	cutDrops bool
	started  chan struct{}
}

type storedThread struct {
	msgs      []api.Message
	fixed     string
	createBP  int
	continued bool
}

type threadBody struct {
	Model        string            `json:"model"`
	Thread       *api.ThreadConfig `json:"thread"`
	Thinking     json.RawMessage   `json:"thinking"`
	OutputConfig json.RawMessage   `json:"output_config"`
	System       json.RawMessage   `json:"system"`
	Tools        json.RawMessage   `json:"tools"`
	Messages     []api.Message     `json:"messages"`
}

// redirect sends requests for the first-party host to the test server.
type redirect struct{ to *url.URL }

func (r redirect) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = r.to.Scheme, r.to.Host
	return http.DefaultTransport.RoundTrip(req)
}

func newThreadServer(t *testing.T) *threadServer {
	t.Helper()
	s := &threadServer{t: t, threads: map[string]*storedThread{}, started: make(chan struct{}, 1)}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.url = u
	return s
}

func (s *threadServer) client() *api.Client {
	return api.NewClient(api.Config{BaseURL: "https://api.anthropic.com", AuthToken: "t"}, &http.Client{Transport: redirect{s.url}})
}

func apiError(w http.ResponseWriter, status int, code, msg string) {
	details := ""
	if code != "" {
		details = fmt.Sprintf(`,"details":{"error_code":%q}`, code)
	}
	typ := "invalid_request_error"
	if status == http.StatusNotFound {
		typ = "not_found_error"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":%q,"message":%q%s}}`, typ, msg, details)
}

func (s *threadServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	if strings.Contains(string(raw), "summarizing a coding conversation") {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(textOnlySSE("<summary>SUMMARY</summary>")))
		return
	}
	var body threadBody
	if err := json.Unmarshal(raw, &body); err != nil {
		s.t.Errorf("bad request body: %v", err)
	}
	mode := "stateless"
	if body.Thread != nil {
		mode = body.Thread.Type
	}

	s.mu.Lock()
	s.n++
	n := s.n
	if s.fail != nil && s.fail(w, n, mode) {
		s.mu.Unlock()
		return
	}
	bp := strings.Count(string(body.System)+string(body.Tools), `"cache_control"`)
	th := &storedThread{
		fixed: body.Model + string(body.Thinking) + string(body.OutputConfig),
	}
	th.createBP = bp
	msgBP := 0
	for _, m := range body.Messages {
		for i := range m.Content {
			if m.Content[i].CacheControl != nil {
				msgBP++
				m.Content[i].CacheControl = nil
			}
		}
	}
	th.msgs = body.Messages
	if mode == "continue" {
		prev := s.threads[body.Thread.PreviousMessageID]
		switch {
		case body.System != nil || body.Tools != nil:
			s.t.Errorf("request %d: a continue must not carry system or tools", n)
		case prev == nil:
			s.mu.Unlock()
			apiError(w, http.StatusNotFound, "thread_not_found", "no such thread")
			return
		case prev.continued:
			s.mu.Unlock()
			apiError(w, http.StatusBadRequest, "thread_already_continued", "already continued")
			return
		case prev.fixed != th.fixed:
			s.t.Errorf("request %d: a fixed field changed on a continue", n)
		}
		prev.continued = true
		th.createBP = prev.createBP
		th.msgs = append(slices.Clone(prev.msgs), body.Messages...)
	}
	if total := th.createBP + msgBP; total > 4 {
		s.t.Errorf("request %d: %d cache breakpoints, the limit is 4", n, total)
	}
	s.modes = append(s.modes, mode)
	s.views = append(s.views, th.msgs)
	s.model = append(s.model, body.Model)

	sse := ""
	if s.reply != nil {
		sse = s.reply(n)
	}
	if sse == "" {
		sse = textOnlySSE(fmt.Sprintf("reply %d", n))
	}
	id := fmt.Sprintf("msg_%d", n)
	sse = strings.ReplaceAll(strings.ReplaceAll(sse, "msg_1", id), "toolu_1", fmt.Sprintf("toolu_%d", n))
	cut := n == s.cutAt
	if !cut && mode != "stateless" {
		s.threads[id] = &storedThread{msgs: append(slices.Clone(th.msgs), replyMessage(sse)), fixed: th.fixed, createBP: th.createBP}
	}
	drops := s.cutDrops
	s.mu.Unlock()

	w.Header().Set("Content-Type", "text/event-stream")
	if !cut {
		_, _ = w.Write([]byte(sse))
		return
	}
	head, _, _ := strings.Cut(sse, "event: content_block_stop")
	_, _ = w.Write([]byte(head))
	w.(http.Flusher).Flush()
	if drops {
		return
	}
	s.started <- struct{}{}
	<-r.Context().Done()
}

// replyMessage is the assistant message an SSE reply of these tests encodes.
func replyMessage(sse string) api.Message {
	m := api.Message{Role: "assistant"}
	if _, rest, ok := strings.Cut(sse, `"type":"tool_use","id":"`); ok {
		id, rest, _ := strings.Cut(rest, `"`)
		_, rest, _ = strings.Cut(rest, `"name":"`)
		name, _, _ := strings.Cut(rest, `"`)
		m.Content = []api.ContentBlock{{Type: "tool_use", ID: id, Name: name, Input: map[string]any{}}}
		return m
	}
	_, rest, _ := strings.Cut(sse, `"text_delta","text":"`)
	text, _, _ := strings.Cut(rest, `"`)
	m.Content = []api.ContentBlock{{Type: "text", Text: text}}
	return m
}

// threadLoop drives a Loop with threads on against a threadServer and checks,
// after every Run, that the model saw exactly the local history.
type threadLoop struct {
	*threadServer
	lp      *Loop
	reg     *tool.Registry
	hist    []api.Message
	clock   time.Time
	retries int
}

func newThreadLoop(t *testing.T, cfg LoopConfig) *threadLoop {
	t.Helper()
	s := &threadLoop{threadServer: newThreadServer(t), reg: tool.NewRegistry(), clock: time.Unix(1_000_000, 0)}
	s.reg.Register(&namedFakeTool{name: "Bash"})
	cfg.Model = cmp.Or(cfg.Model, "claude-opus-5-6")
	cfg.MaxTokens = 1024
	if cfg.System == nil {
		cfg.System = []api.SystemBlock{{Type: "text", Text: "s", CacheControl: &api.CacheControl{Type: "ephemeral"}}}
	}
	if cfg.MessageThreads == nil {
		cfg.MessageThreads = func() bool { return true }
	}
	cfg.Now = func() time.Time { return s.clock }
	cfg.Sleep = func(context.Context, time.Duration) error { return nil }
	s.lp = NewLoop(s.client(), s.reg, cfg)
	return s
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// ask sends a prompt and returns the thread mode of each accepted request.
func (s *threadLoop) ask(prompt string) string {
	s.t.Helper()
	return s.askCtx(context.Background(), prompt)
}

func (s *threadLoop) askCtx(ctx context.Context, prompt string) string {
	s.t.Helper()
	s.mu.Lock()
	from := len(s.modes)
	s.mu.Unlock()
	compacted := false
	out, err := s.lp.Run(ctx, append(slices.Clone(s.hist), user(prompt)), func(ev LoopEvent) {
		switch ev.Type {
		case EventAPIRetry:
			s.retries++
		case EventCompacted:
			compacted = true
		}
	})
	if err != nil && ctx.Err() == nil {
		s.t.Fatalf("Run(%q): %v", prompt, err)
	}
	s.hist = out
	s.mu.Lock()
	defer s.mu.Unlock()
	// A compaction at the end of a Run replaces the history that was sent; the
	// next prompt checks the result.
	if ctx.Err() == nil && !compacted {
		view := s.views[len(s.views)-1]
		if got, want := asJSON(s.t, view), asJSON(s.t, out[:len(out)-1]); got != want {
			s.t.Errorf("after %q the model saw\n%s\nbut the local history is\n%s", prompt, got, want)
		}
	}
	return strings.Join(s.modes[from:], " ")
}

func (s *threadLoop) want(prompt, modes string) {
	s.t.Helper()
	if got := s.ask(prompt); got != modes {
		s.t.Errorf("ask(%q) sent %q, want %q", prompt, got, modes)
	}
}

// expire makes the server forget every thread, d after the last reply.
func (s *threadLoop) expire(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock = s.clock.Add(d)
	clear(s.threads)
}

func toolReplies(until int) func(int) string {
	return func(n int) string {
		if n < until {
			return toolCallOnlySSE("Bash")
		}
		return ""
	}
}

func TestThreads_ToolLoopAndPrompts(t *testing.T) {
	s := newThreadLoop(t, LoopConfig{})
	s.reply = toolReplies(4)
	s.want("one", "create continue continue continue")
	s.want("two", "continue")
	s.want("three", "continue")
	if got := s.lp.ThreadStats(); got.Creates != 1 || got.Continues != 5 || got.Resends != 0 || got.MessageBytes == 0 {
		t.Errorf("stats = %+v, want 1 create and 5 continues", got)
	}
}

// TestThreads_HistoryChanges verifies that whatever happens to the history
// between two prompts, the model sees the history as it is now.
func TestThreads_HistoryChanges(t *testing.T) {
	tests := []struct {
		name   string
		change func(*threadLoop)
		want   string
	}{
		{"none", func(*threadLoop) {}, "continue"},
		{"rewind", func(s *threadLoop) { s.hist = s.hist[:2]; s.lp.ForgetContextCompacted() }, "create"},
		{"resume another session", func(s *threadLoop) {
			s.hist = []api.Message{user("other"), replyMessage(textOnlySSE("other reply"))}
			s.lp.SetSessionID("other")
		}, "create"},
		{"swap without notice", func(s *threadLoop) {
			s.hist = []api.Message{user("a"), replyMessage(textOnlySSE("b")), user("c"), replyMessage(textOnlySSE("d"))}
		}, "create"},
		{"edit without notice", func(s *threadLoop) {
			s.hist = slices.Clone(s.hist)
			s.hist[0] = user("edited")
		}, "create"},
		{"manual compaction", func(s *threadLoop) {
			s.hist = append([]api.Message{user("summary")}, s.hist[3:]...)
			s.lp.MarkContextCompacted(compact.KindManual)
		}, "create"},
		{"clear", func(s *threadLoop) { s.hist = nil; s.lp.ForgetContextCompacted() }, "create"},
		{"shell output appended", func(s *threadLoop) { s.hist = append(s.hist, user("$ ls")) }, "continue"},
		{"assistant message appended", func(s *threadLoop) {
			s.hist = append(s.hist, user("local q"), replyMessage(textOnlySSE("local a")))
		}, "create"},
		{"effort", func(s *threadLoop) { s.lp.SetEffort("high") }, "create"},
		{"model", func(s *threadLoop) { s.lp.SetModel("claude-fable-5-2") }, "create"},
		{"system prompt", func(s *threadLoop) { s.lp.SetSystem([]api.SystemBlock{{Type: "text", Text: "new"}}) }, "create"},
		{"client", func(s *threadLoop) { s.lp.SetClient(s.client()) }, "create"},
		{"tool added", func(s *threadLoop) { s.reg.Register(&namedFakeTool{name: "Late"}) }, "continue"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newThreadLoop(t, LoopConfig{SessionID: "s"})
			s.want("one", "create")
			s.want("two", "continue")
			tt.change(s)
			s.want("three", tt.want)
			s.want("four", "continue")
		})
	}
}

func TestThreads_Cancel(t *testing.T) {
	tests := []struct {
		name string
		stop func(*threadLoop, context.CancelFunc)
	}{
		{"before the reply starts", func(s *threadLoop, cancel context.CancelFunc) {
			s.fail = func(w http.ResponseWriter, n int, _ string) bool {
				if n != 2 {
					return false
				}
				cancel()
				apiError(w, http.StatusBadRequest, "", "late")
				return true
			}
		}},
		{"mid-reply", func(s *threadLoop, cancel context.CancelFunc) {
			s.cutAt = 2
			go func() { <-s.started; cancel() }()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newThreadLoop(t, LoopConfig{})
			s.want("one", "create")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			tt.stop(s, cancel)
			s.askCtx(ctx, "interrupted")
			s.want("three", "create")
			if !strings.Contains(asJSON(t, s.views[len(s.views)-1]), "interrupted") {
				t.Error("the model never saw the interrupted prompt")
			}
			s.want("four", "continue")
		})
	}
}

// TestThreads_DroppedStream verifies a reply cut off by the network: the same
// continue is resent, and when the server had already moved on, the full
// conversation.
func TestThreads_DroppedStream(t *testing.T) {
	s := newThreadLoop(t, LoopConfig{})
	s.want("one", "create")
	s.cutAt, s.cutDrops = 2, true
	s.want("two", "continue create")
	s.want("three", "continue")
}

func TestThreads_Recovery(t *testing.T) {
	failOnce := func(status int, code, msg string) func(*threadLoop) {
		return func(s *threadLoop) {
			failed := false
			s.fail = func(w http.ResponseWriter, _ int, mode string) bool {
				if failed || mode == "stateless" {
					return false
				}
				failed = true
				apiError(w, status, code, msg)
				return true
			}
		}
	}
	tests := []struct {
		name      string
		breakIt   func(*threadLoop)
		want      string // the prompt that hits the failure
		wantAfter string // the prompt after it
		wantRetry bool   // whether the user is shown a retry
	}{
		{"expired after a pause", func(s *threadLoop) { s.expire(6 * time.Minute) }, "create", "continue", false},
		{"lost early", func(s *threadLoop) { s.expire(time.Minute) }, "create", "continue", true},
		{"already continued", failOnce(400, "thread_already_continued", "x"), "create", "continue", true},
		{"in flight", failOnce(400, "thread_continue_in_flight", "x"), "create", "continue", true},
		{"fingerprint mismatch", failOnce(400, "thread_fingerprint_mismatch", "x"), "create", "continue", true},
		{"unsupported", failOnce(400, "thread_unsupported_request", "x"), "stateless", "stateless", true},
		{"400 without a code", failOnce(400, "", "thread: extra inputs are not permitted"), "stateless", "stateless", true},
		{"thinking prefix lock", failOnce(400, "", "messages.0.content.0: thinking block was not created in this conversation"), "create", "continue", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newThreadLoop(t, LoopConfig{})
			s.want("one", "create")
			tt.breakIt(s)
			s.want("two", tt.want)
			if got := s.retries > 0; got != tt.wantRetry {
				t.Errorf("retry shown = %v, want %v", got, tt.wantRetry)
			}
			s.want("three", tt.wantAfter)
		})
	}
}

// TestThreads_LostAfterResend verifies a conversation the API cannot store goes
// stateless, while one that merely expired twice does not, and that a new
// conversation gets a thread again.
func TestThreads_LostAfterResend(t *testing.T) {
	for _, tt := range []struct {
		pause       time.Duration
		want, after string
	}{
		{time.Minute, "stateless", "stateless"},
		{10 * time.Minute, "create", "continue"},
	} {
		t.Run(tt.pause.String(), func(t *testing.T) {
			s := newThreadLoop(t, LoopConfig{})
			s.want("one", "create")
			s.expire(10 * time.Minute)
			s.want("two", "create")
			s.expire(tt.pause)
			s.want("three", tt.want)
			s.want("four", tt.after)
			s.hist = nil
			s.lp.ForgetContextCompacted()
			s.want("new conversation", "create")
		})
	}
}

func TestThreads_RepeatedErrorsGiveUp(t *testing.T) {
	s := newThreadLoop(t, LoopConfig{})
	s.fail = func(w http.ResponseWriter, _ int, mode string) bool {
		if mode == "stateless" {
			return false
		}
		apiError(w, http.StatusBadRequest, "thread_fingerprint_mismatch", "x")
		return true
	}
	s.want("one", "stateless")
	if s.n != maxThreadRecoveries+1 {
		t.Errorf("%d requests, want %d", s.n, maxThreadRecoveries+1)
	}
}

// TestThreads_GenuineBadRequest verifies a 400 that has nothing to do with
// threads is still reported, after one attempt without a thread.
func TestThreads_GenuineBadRequest(t *testing.T) {
	s := newThreadLoop(t, LoopConfig{})
	s.fail = func(w http.ResponseWriter, _ int, _ string) bool {
		apiError(w, http.StatusBadRequest, "", "image is corrupt")
		return true
	}
	_, err := s.lp.Run(context.Background(), []api.Message{user("x")}, func(LoopEvent) {})
	if err == nil || !strings.Contains(err.Error(), "image is corrupt") || s.n != 2 {
		t.Errorf("err = %v after %d requests, want the API's error after 2", err, s.n)
	}
	s.fail = nil
	s.want("one", "create")
}

func TestThreads_Compaction(t *testing.T) {
	big := strings.Repeat("word ", 6000)
	bigReply := func(int) string { return textOnlySSE(big) }

	t.Run("reactive", func(t *testing.T) {
		s := newThreadLoop(t, LoopConfig{ContextWindow: 20_000})
		s.reply = bigReply
		s.want("one", "create")
		s.want("two", "continue")
		s.reply = nil
		failed := false
		s.fail = func(w http.ResponseWriter, _ int, _ string) bool {
			if failed {
				return false
			}
			failed = true
			apiError(w, http.StatusBadRequest, "", "prompt is too long: 25000 tokens > 20000 maximum")
			return true
		}
		s.want("three", "create")
		if !strings.Contains(asJSON(t, s.hist), "SUMMARY") {
			t.Error("the history was not compacted")
		}
		s.want("four", "continue")
	})

	t.Run("auto", func(t *testing.T) {
		s := newThreadLoop(t, LoopConfig{ContextWindow: 20_000, AutoCompact: true})
		s.reply = bigReply
		s.want("one", "create")
		s.want("two", "continue")
		s.reply = func(int) string {
			return strings.Replace(textOnlySSE("done"), `"input_tokens":10`, `"input_tokens":19900`, 1)
		}
		s.ask("three")
		if !strings.Contains(asJSON(t, s.hist), "SUMMARY") {
			t.Fatal("the history was not compacted")
		}
		s.reply = nil
		s.want("four", "create")
		s.want("five", "continue")
	})

	t.Run("micro", func(t *testing.T) {
		// Microcompaction leaves everything up to the last history breakpoint
		// alone, so spend all four on system and tools.
		cached := api.SystemBlock{Type: "text", Text: "s", CacheControl: &api.CacheControl{Type: "ephemeral"}}
		s := newThreadLoop(t, LoopConfig{
			System:       []api.SystemBlock{cached, cached, cached},
			MicroCompact: true, MicroCompactKeep: 1, MicroCompactGap: time.Hour, LastAssistantTime: time.Now(),
		})
		s.reg.Register(&fakeTool{name: "Big", result: big, readOnly: true})
		s.reply = func(n int) string {
			if n < 6 {
				return toolCallOnlySSE("Big")
			}
			return ""
		}
		s.want("one", "create continue continue continue continue continue")
		before := asJSON(t, s.hist)
		s.lp.cfg.LastAssistantTime = time.Now().Add(-2 * time.Hour) // the cache has gone cold
		s.want("two", "create")
		if strings.HasPrefix(asJSON(t, s.hist), strings.TrimSuffix(before, "]")) {
			t.Error("old tool results were not cleared")
		}
		s.lp.cfg.LastAssistantTime = time.Now()
		s.want("three", "continue")
	})
}

func TestThreads_ProviderRotation(t *testing.T) {
	s := newThreadLoop(t, LoopConfig{})
	other := newThreadServer(t)
	chain := []settings.ActiveProviderSettings{
		{Kind: settings.ProviderKindAnthropicAPI, Model: "claude-opus-5-6"},
		{Kind: settings.ProviderKindAnthropicAPI, Model: "claude-sonnet-4-6"},
	}
	s.lp.SetProviderChain(settings.RoleDefault,
		func(string) []settings.ActiveProviderSettings { return chain },
		func(p settings.ActiveProviderSettings) (*api.Client, error) {
			// The fallback is a gateway, not the first-party API.
			return api.NewClient(api.Config{BaseURL: other.url.String(), AuthToken: "t"}, nil), nil
		})
	s.want("one", "create")
	s.reg.Register(&namedFakeTool{name: "Late"})
	s.want("two", "continue")

	s.fail = func(w http.ResponseWriter, _ int, _ string) bool {
		w.Header().Set("Retry-After", "9999")
		http.Error(w, "429 rate limit exceeded", http.StatusTooManyRequests)
		return true
	}
	out, err := s.lp.Run(context.Background(), append(s.hist, user("three")), func(LoopEvent) {})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(other.modes, " "); got != "stateless" {
		t.Fatalf("the gateway got %q, want one stateless request", got)
	}
	if got, want := asJSON(t, other.views[0]), asJSON(t, stripToolChanges(out[:len(out)-1])); got != want {
		t.Errorf("the gateway saw\n%s\nwant\n%s", got, want)
	}
	s.hist, s.fail = out, nil
	s.lp.SetProviderChain(settings.RoleDefault, nil, nil)
	s.want("four", "create")
}

// TestThreads_WhereTheyApply verifies the setting, the first-party gate and the
// one-request exemption.
func TestThreads_WhereTheyApply(t *testing.T) {
	off := func() bool { return false }
	tests := []struct {
		name    string
		cfg     LoopConfig
		gateway bool
		want    string
	}{
		{"on", LoopConfig{}, false, "create"},
		{"off", LoopConfig{MessageThreads: off}, false, "stateless"},
		{"gateway", LoopConfig{}, true, "stateless"},
		{"one-request loop", LoopConfig{MaxTurns: 1}, false, "stateless"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newThreadLoop(t, tt.cfg)
			if tt.gateway {
				s.lp.SetClient(api.NewClient(api.Config{BaseURL: s.url.String(), AuthToken: "t"}, nil))
			}
			s.want("one", tt.want)
		})
	}
	t.Run("unset", func(t *testing.T) {
		s := newThreadLoop(t, LoopConfig{})
		s.lp.cfg.MessageThreads = nil
		s.want("one", "stateless")
	})
}

// TestThreads_SubAgent verifies a sub-agent keeps its own thread and leaves the
// parent's alone.
func TestThreads_SubAgent(t *testing.T) {
	s := newThreadLoop(t, LoopConfig{})
	s.want("one", "create")
	s.reply = func(n int) string {
		if n == 2 {
			return toolCallOnlySSE("Bash")
		}
		return ""
	}
	if _, err := s.lp.RunSubAgentTyped(context.Background(), "sub task", SubAgentSpec{Model: "claude-opus-5-6"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(s.modes[1:], " "); got != "create continue" {
		t.Errorf("sub-agent sent %q, want its own create and continue", got)
	}
	s.want("two", "continue")
}

func TestThreadFingerprint(t *testing.T) {
	sys := []api.SystemBlock{{Type: "text", Text: "base"}}
	tools := []api.ToolDef{{Name: "Bash"}}
	base := threadFingerprint("m", nil, nil, sys, tools)
	if base == "" || base != threadFingerprint("m", nil, nil, sys, tools) {
		t.Error("fingerprint is not stable for identical inputs")
	}
	for name, got := range map[string]string{
		"model":    threadFingerprint("m2", nil, nil, sys, tools),
		"thinking": threadFingerprint("m", &api.ThinkingConfig{Type: "adaptive"}, nil, sys, tools),
		"output":   threadFingerprint("m", nil, &api.OutputConfig{Effort: "high"}, sys, tools),
		"system":   threadFingerprint("m", nil, nil, append(slices.Clone(sys), sys...), tools),
		"tools":    threadFingerprint("m", nil, nil, sys, append(slices.Clone(tools), api.ToolDef{Name: "Edit"})),
	} {
		if got == base {
			t.Errorf("a %s change did not change the fingerprint", name)
		}
	}
}
