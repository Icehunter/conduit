package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Client wraps a language server subprocess and speaks JSON-RPC 2.0 over
// its stdin/stdout using the Content-Length framing defined by the LSP spec.
type Client struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	mu      sync.Mutex // guards writes to stdin
	nextID  atomic.Int32
	pending sync.Map      // map[int]chan rpcResponse
	diags   sync.Map      // map[string][]Diagnostic (URI → diagnostics cache)
	done    chan struct{} // closed when the read loop exits
	log     tailBuffer    // recent server stderr and protocol errors
}

// NewClient spawns the language server at cmd+args, performs the LSP
// initialize/initialized handshake, and returns a ready Client.
func NewClient(ctx context.Context, cmd string, args ...string) (*Client, error) {
	return newClientWithEnv(ctx, cmd, args, nil)
}

// newClientWithEnv is like NewClient but also sets additional environment
// variables on the subprocess (each entry is "KEY=VALUE").
func newClientWithEnv(ctx context.Context, cmd string, args []string, env []string) (*Client, error) {
	return newWorkspaceClient(ctx, ctx, "", cmd, args, env)
}

// Keep the process alive for the turn even when the startup budget expires.
func newWorkspaceClient(ctx, initCtx context.Context, dir, cmd string, args, env []string) (*Client, error) {
	c := exec.CommandContext(ctx, cmd, args...)
	c.Dir = dir
	if len(env) > 0 {
		c.Env = append(c.Environ(), env...)
	}
	// A child of the server can keep stderr open after it exits.
	c.WaitDelay = time.Second

	stdin, err := c.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("lsp: stdin pipe: %w", err)
	}
	stdout, err := c.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("lsp: stdout pipe: %w", err)
	}
	cl := &Client{
		cmd:   c,
		stdin: stdin,
		done:  make(chan struct{}),
	}
	c.Stderr = &cl.log

	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("lsp: start %q: %w", cmd, err)
	}
	go cl.readLoop(stdout)

	if err := cl.initialize(initCtx); err != nil {
		_ = c.Process.Kill()
		_ = c.Wait() // stderr is complete once this returns
		return nil, cl.withLog(err)
	}
	return cl, nil
}

// maxLogBytes bounds how much of a server's stderr is kept.
const maxLogBytes = 4096

// tailBuffer keeps the last maxLogBytes written to it. Server output must not
// reach conduit's own stderr: the TUI owns the terminal.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if extra := len(t.buf) - maxLogBytes; extra > 0 {
		t.buf = append(t.buf[:0], t.buf[extra:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

// withLog adds what the server printed to stderr, usually the reason it
// failed, to err.
func (c *Client) withLog(err error) error {
	if out := c.log.String(); out != "" {
		return fmt.Errorf("%w: %s", err, out)
	}
	return err
}

// NewClientFromPipes creates a Client using caller-supplied stdin/stdout pipes.
// This is useful for testing with an in-process mock server.
// It performs the same initialize/initialized handshake as NewClient.
func NewClientFromPipes(ctx context.Context, stdin io.WriteCloser, stdout io.ReadCloser) (*Client, error) {
	cl := &Client{
		stdin: stdin,
		done:  make(chan struct{}),
	}
	go cl.readLoop(stdout)

	if err := cl.initialize(ctx); err != nil {
		return nil, err
	}
	return cl, nil
}

// initialize sends the LSP initialize/initialized handshake.
func (c *Client) initialize(ctx context.Context) error {
	cwd, _ := os.Getwd()
	if c.cmd != nil && c.cmd.Dir != "" {
		cwd = c.cmd.Dir
	}
	path := filepath.ToSlash(cwd)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	rootURI := (&url.URL{Scheme: "file", Path: path}).String()

	initParams := InitializeParams{
		ProcessID: pid(),
		RootURI:   rootURI,
		Capabilities: map[string]any{
			"textDocument": map[string]any{
				"hover": map[string]any{
					"contentFormat": []string{"markdown", "plaintext"},
				},
				"publishDiagnostics": map[string]any{},
			},
		},
	}

	raw, err := json.Marshal(initParams)
	if err != nil {
		return fmt.Errorf("lsp: marshal initialize: %w", err)
	}

	if _, err := c.Request(ctx, "initialize", raw); err != nil {
		return fmt.Errorf("lsp: initialize: %w", err)
	}

	// Send initialized notification (fire-and-forget).
	if err := c.Notify("initialized", json.RawMessage("{}")); err != nil {
		return fmt.Errorf("lsp: initialized notify: %w", err)
	}
	return nil
}

// Request sends a JSON-RPC request and blocks until the server responds.
func (c *Client) Request(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	id := int(c.nextID.Add(1))
	ch := make(chan rpcResponse, 1)
	c.pending.Store(id, ch)
	defer c.pending.Delete(id)

	if err := c.send(id, method, params); err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		return nil, c.withLog(errors.New("lsp: server exited"))
	case resp := <-ch:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	}
}

// Notify sends a JSON-RPC notification (no ID, no response expected).
func (c *Client) Notify(method string, params json.RawMessage) error {
	return c.send(0, method, params)
}

// Diagnostics returns the most recently cached diagnostics for uri.
func (c *Client) Diagnostics(uri string) []Diagnostic {
	val, ok := c.diags.Load(uri)
	if !ok {
		return nil
	}
	return val.([]Diagnostic)
}

// StoreDiagnostics manually sets the diagnostics cache for a URI.
// This is primarily useful in tests to simulate server push notifications.
func (c *Client) StoreDiagnostics(uri string, diags []Diagnostic) {
	c.diags.Store(uri, diags)
}

// Close sends the LSP shutdown + exit sequence and waits for the process.
func (c *Client) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _ = c.Request(ctx, "shutdown", json.RawMessage("null"))
	_ = c.Notify("exit", json.RawMessage("null"))
	_ = c.stdin.Close()
	if c.cmd == nil {
		return nil
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- c.cmd.Wait() }()
	select {
	case err := <-waitDone:
		return err
	case <-time.After(2 * time.Second):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		return <-waitDone
	}
}

// send writes a single JSON-RPC message (request or notification) to stdin.
// id == 0 → notification (no "id" field emitted).
func (c *Client) send(id int, method string, params json.RawMessage) error {
	req := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	if id != 0 {
		req.ID = &id
	}

	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("lsp: marshal %s: %w", method, err)
	}

	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(body))

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := io.WriteString(c.stdin, header); err != nil {
		return fmt.Errorf("lsp: write header: %w", err)
	}
	if _, err := c.stdin.Write(body); err != nil {
		return fmt.Errorf("lsp: write body: %w", err)
	}
	return nil
}

// readLoop reads JSON-RPC messages from the server's stdout and dispatches
// responses to pending channels or handles server-push notifications.
func (c *Client) readLoop(r io.Reader) {
	defer close(c.done)
	br := bufio.NewReader(r)
	for {
		msg, err := readMessage(br)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				c.logf("read error: %v", err)
			}
			return
		}
		c.dispatch(msg)
	}
}

// dispatch routes an incoming raw JSON-RPC message.
func (c *Client) dispatch(raw []byte) {
	// Peek: does it have an "id" field? → response. Otherwise → notification.
	var peek struct {
		ID     *int            `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(raw, &peek); err != nil {
		c.logf("dispatch unmarshal: %v", err)
		return
	}

	if peek.ID != nil {
		// Response to one of our requests.
		var resp rpcResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			c.logf("response unmarshal: %v", err)
			return
		}
		if v, ok := c.pending.Load(resp.ID); ok {
			ch := v.(chan rpcResponse)
			ch <- resp
		}
		return
	}

	// Server-push notification.
	switch peek.Method {
	case "textDocument/publishDiagnostics":
		var p PublishDiagnosticsParams
		if err := json.Unmarshal(peek.Params, &p); err == nil {
			c.diags.Store(p.URI, p.Diagnostics)
		}
	default:
		// Unknown notifications are intentionally ignored (log at trace level
		// only to avoid noisy output during normal operation).
	}
}

func (c *Client) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(&c.log, "lsp: "+format+"\n", args...)
}

// readMessage reads one Content-Length-framed message from br.
func readMessage(br *bufio.Reader) ([]byte, error) {
	contentLength := -1
	// Read headers until blank line.
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if strings.HasPrefix(line, "Content-Length:") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "Content-Length:"))
			n, err := strconv.Atoi(val)
			if err != nil {
				return nil, fmt.Errorf("lsp: bad Content-Length %q: %w", val, err)
			}
			contentLength = n
		}
	}
	if contentLength < 0 {
		return nil, fmt.Errorf("lsp: no Content-Length header")
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(br, body); err != nil {
		return nil, fmt.Errorf("lsp: read body: %w", err)
	}
	return body, nil
}

// pid returns the current process ID as a pointer (LSP processId may be null).
func pid() *int {
	p := os.Getpid()
	return &p
}
