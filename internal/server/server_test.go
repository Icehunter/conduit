package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// newTestServer builds a Server over isolated config directories: HOME,
// CLAUDE_CONFIG_DIR and CONDUIT_CONFIG_DIR all point at fresh temp dirs, and
// the server cwd is a separate temp dir. No test reaches the network.
func newTestServer(t *testing.T, opts Options) (*Server, *httptest.Server) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	cwd := filepath.Join(root, "work")
	for _, dir := range []string{home, cwd, filepath.Join(home, ".claude"), filepath.Join(home, ".conduit")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CONDUIT_CONFIG_DIR", filepath.Join(home, ".conduit"))
	opts.Cwd = cwd
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

// stubRunner is a test Runner: it runs a scripted function per run, which
// decides which contract events to emit and whether to exercise the
// permission gate.
type stubRunner struct {
	mu     sync.Mutex
	script func(ctx context.Context, req RunRequest, emit func(Event)) error
	runs   chan RunRequest
}

func (r *stubRunner) Run(ctx context.Context, req RunRequest, emit func(Event)) error {
	r.mu.Lock()
	script := r.script
	r.mu.Unlock()
	if r.runs != nil {
		select {
		case r.runs <- req:
		default:
		}
	}
	if script != nil {
		return script(ctx, req, emit)
	}
	return nil
}

func (r *stubRunner) setScript(script func(ctx context.Context, req RunRequest, emit func(Event)) error) {
	r.mu.Lock()
	r.script = script
	r.mu.Unlock()
}

// sseStream is a client-side view of one GET /api/sessions/{id}/events
// connection. next blocks for the next event (bounded); tryNext reports
// whether one is already buffered.
type sseStream struct {
	events chan Event
	cancel context.CancelFunc
}

// openSSE subscribes to the session's event stream. The handler subscribes
// before writing response headers, so when Do returns the subscription is
// live and every subsequently emitted event is delivered.
func openSSE(t *testing.T, ts *httptest.Server, sessionID string) *sseStream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	url := fmt.Sprintf("%s/api/sessions/%s/events", ts.URL, sessionID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		cancel()
		t.Fatalf("new request: %v", err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		cancel()
		t.Fatalf("open SSE stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := readAll(resp)
		cancel()
		resp.Body.Close()
		t.Fatalf("SSE stream status = %d, want 200 (body: %s)", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		cancel()
		resp.Body.Close()
		t.Fatalf("SSE Content-Type = %q, want text/event-stream", ct)
	}
	ch := make(chan Event, 64)
	t.Cleanup(func() {
		cancel()
		_ = resp.Body.Close()
		<-ch // let the reader goroutine drain and exit
	})
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var ev Event
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
				continue
			}
			select {
			case ch <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return &sseStream{events: ch, cancel: cancel}
}

func (c *sseStream) next(t *testing.T) Event {
	t.Helper()
	select {
	case ev, ok := <-c.events:
		if !ok {
			t.Fatal("SSE stream closed while waiting for an event")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for an SSE event")
	}
	return Event{}
}

func (c *sseStream) tryNext() (Event, bool) {
	select {
	case ev, ok := <-c.events:
		return ev, ok
	default:
		return Event{}, false
	}
}

// postJSON issues a JSON request and decodes the response into out (when
// non-nil and the status is 2xx). It returns the status and raw body.
func postJSON(t *testing.T, ts *httptest.Server, method, path string, body any, token string, out any) (int, []byte) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, ts.URL+path, reader)
	if err != nil {
		t.Fatalf("new %s %s: %v", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := readAll(resp)
	if err != nil {
		t.Fatalf("read %s %s response: %v", method, path, err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("decode %s %s response %q: %v", method, path, data, err)
		}
	}
	return resp.StatusCode, data
}

func readAll(resp *http.Response) ([]byte, error) {
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func createSession(t *testing.T, ts *httptest.Server, body any, token string) string {
	t.Helper()
	var out struct {
		ID string `json:"id"`
	}
	status, data := postJSON(t, ts, http.MethodPost, "/api/sessions", body, token, &out)
	if status != http.StatusCreated {
		t.Fatalf("POST /api/sessions = %d, want 201 (body: %s)", status, data)
	}
	if out.ID == "" {
		t.Fatalf("POST /api/sessions returned empty id (body: %s)", data)
	}
	return out.ID
}

// TestBearerAuth covers the contract's token rule: with --token set every
// request must carry the bearer header, and anything else is a 401 with the
// contract's error shape. Without a token, requests are open.
func TestBearerAuth(t *testing.T) {
	tests := []struct {
		name       string
		serverTok  string
		authHeader string
		want       int
	}{
		{"no token configured", "", "", http.StatusOK},
		{"missing header", "s3cret", "", http.StatusUnauthorized},
		{"wrong token", "s3cret", "Bearer wrong", http.StatusUnauthorized},
		{"wrong scheme", "s3cret", "Token s3cret", http.StatusUnauthorized},
		{"empty bearer", "s3cret", "Bearer ", http.StatusUnauthorized},
		{"correct token", "s3cret", "Bearer s3cret", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := &stubRunner{}
			_, ts := newTestServer(t, Options{Token: tt.serverTok, Runner: stub})
			req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/settings", nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			if tt.authHeader != "" {
				req.Header.Set("Authorization", tt.authHeader)
			}
			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			data, err := readAll(resp)
			if err != nil {
				t.Fatalf("read response: %v", err)
			}
			resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Fatalf("GET /api/settings = %d, want %d (body: %s)", resp.StatusCode, tt.want, data)
			}
			if resp.StatusCode == http.StatusUnauthorized {
				var body struct {
					Error struct {
						Type    string `json:"type"`
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal(data, &body); err != nil {
					t.Fatalf("decode error body %q: %v", data, err)
				}
				if body.Error.Type != "unauthorized" || body.Error.Message == "" {
					t.Errorf("error body = %+v, want type unauthorized with a message", body.Error)
				}
			}
		})
	}
}

// TestBearerAuthCoversAllEndpoints checks the middleware applies beyond
// /api/settings: sessions, messages, events, permissions and settings writes
// all 401 without the token.
func TestBearerAuthCoversAllEndpoints(t *testing.T) {
	stub := &stubRunner{}
	_, ts := newTestServer(t, Options{Token: "s3cret", Runner: stub})
	id := createSession(t, ts, map[string]any{}, "s3cret")

	requests := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/sessions", nil},
		{http.MethodPut, "/api/settings", map[string]any{"model": "x"}},
		{http.MethodDelete, "/api/sessions/" + id, nil},
		{http.MethodGet, "/api/sessions/" + id + "/messages", nil},
		{http.MethodPost, "/api/sessions/" + id + "/messages", map[string]any{"content": "hi"}},
		{http.MethodPost, "/api/sessions/" + id + "/permissions/nope", map[string]any{"behavior": "allow"}},
	}
	for _, rq := range requests {
		t.Run(rq.method+" "+rq.path, func(t *testing.T) {
			status, data := postJSON(t, ts, rq.method, rq.path, rq.body, "", nil)
			if status != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401 (body: %s)", status, data)
			}
		})
	}
	// The events endpoint streams; an unauthenticated GET must still 401.
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/sessions/"+id+"/events", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("events status = %d, want 401", resp.StatusCode)
	}
}

// TestPortFile covers the contract's launch behavior: after listen, the
// port file holds {"port":N,"token":"..."} with the OS-assigned port, and a
// clean shutdown removes it.
func TestPortFile(t *testing.T) {
	tests := []struct {
		name      string
		token     string
		wantToken string
	}{
		{"with token", "s3cret", "s3cret"},
		{"without token", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			portPath := filepath.Join(dir, "sub", "port.json")
			stub := &stubRunner{}
			srv, err := New(Options{Port: 0, PortFile: portPath, Token: tt.token, Cwd: dir, Runner: stub})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			ln, err := srv.Listen(context.Background())
			if err != nil {
				t.Fatalf("Listen: %v", err)
			}
			t.Cleanup(func() { _ = ln.Close() })

			data, err := os.ReadFile(portPath)
			if err != nil {
				t.Fatalf("read port file: %v", err)
			}
			var got struct {
				Port  int    `json:"port"`
				Token string `json:"token"`
			}
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatalf("parse port file %q: %v", data, err)
			}
			addr := ln.Addr().String()
			tcpAddr, ok := ln.Addr().(*net.TCPAddr)
			if !ok {
				t.Fatalf("listener address %s is not TCP", addr)
			}
			if got.Port != tcpAddr.Port {
				t.Errorf("port file port = %d, listener port = %d (%s)", got.Port, tcpAddr.Port, addr)
			}
			if got.Port <= 0 {
				t.Errorf("port file port = %d, want an OS-assigned positive port", got.Port)
			}
			if got.Token != tt.wantToken {
				t.Errorf("port file token = %q, want %q", got.Token, tt.wantToken)
			}
			// Windows uses inherited ACLs and does not report POSIX mode bits.
			if info, err := os.Lstat(portPath); err != nil {
				t.Fatalf("stat port file: %v", err)
			} else if !info.Mode().IsRegular() {
				t.Errorf("expected a regular port file, got %v", info.Mode())
			} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
				t.Errorf("port file mode = %v, want 0600", info.Mode().Perm())
			}

			// Serve on the same listener, then cancel: shutdown removes the
			// port file.
			ctx, cancel := context.WithCancel(context.Background())
			serveDone := make(chan error, 1)
			go func() { serveDone <- srv.serveLn(ctx, ln) }()
			cancel()
			if err := <-serveDone; err != nil {
				t.Fatalf("serveLn: %v", err)
			}
			if _, err := os.Stat(portPath); !os.IsNotExist(err) {
				t.Errorf("port file still exists after shutdown (stat err = %v)", err)
			}
		})
	}
}

// TestShutdownCancelsInFlightRuns covers the contract's clean-shutdown
// rule: SIGINT/SIGTERM cancels in-flight agent runs.
func TestShutdownCancelsInFlightRuns(t *testing.T) {
	stub := &stubRunner{}
	runSawCancel := make(chan struct{}, 1)
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		<-ctx.Done()
		select {
		case runSawCancel <- struct{}{}:
		default:
		}
		return ctx.Err()
	})
	srv, ts := newTestServer(t, Options{Runner: stub})
	id := createSession(t, ts, map[string]any{}, "")

	openSSE(t, ts, id)
	status, data := postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages",
		map[string]any{"content": "long task"}, "", nil)
	if status != http.StatusAccepted {
		t.Fatalf("POST messages = %d, want 202 (body: %s)", status, data)
	}

	// Shut the server down; the run must observe cancellation.
	srvCtx, srvCancel := context.WithCancel(context.Background())
	serveDone := make(chan error, 1)
	ln, err := srv.Listen(context.Background())
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	go func() { serveDone <- srv.serveLn(srvCtx, ln) }()
	srvCancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("serveLn: %v", err)
	}
	select {
	case <-runSawCancel:
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight run did not observe cancellation on shutdown")
	}
}
