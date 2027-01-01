package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Shutdown timings. SIGINT/SIGTERM cancels in-flight runs (their contexts
// derive from the server context) and drains HTTP within these bounds.
const (
	shutdownTimeout = 5 * time.Second
	runDrainTimeout = 10 * time.Second
	readHeaderTo    = 10 * time.Second
	maxBodyBytes    = 32 << 20 // 32 MiB: prompts and settings patches
)

// Options configures a Server. Zero Cwd defaults to the process working
// directory; empty Token disables bearer auth; Port 0 is OS-assigned.
type Options struct {
	Port     int
	PortFile string
	Token    string
	Cwd      string

	// WireVersion is the Claude Code wire version sent in API headers for
	// agent runs (main.Version).
	WireVersion string

	// Runner overrides the agent runner. Nil selects AgentRunner, the
	// production implementation that drives internal/agent. Tests inject a
	// stub.
	Runner Runner
}

// Server is the local HTTP + SSE spine.
type Server struct {
	connections *connectionStore
	workspaceMu sync.Mutex
	opts        Options
	cwd         string
	mux         *http.ServeMux
	hub         *sessionHub
	runner      Runner

	// runCtx bounds every agent run; cancelling it (shutdown, or the parent
	// context passed to Serve) cancels in-flight runs.
	runCtx    context.Context
	runCancel context.CancelFunc
	runsWg    sync.WaitGroup
	runCount  atomic.Int64
}

// New validates the options and builds the server. It does not bind a
// socket; call Listen (or Serve, which listens) for that.
func New(opts Options) (*Server, error) {
	cwd := opts.Cwd
	if cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("server: resolve working directory: %w", err)
		}
		cwd = wd
	} else {
		abs, err := filepath.Abs(cwd)
		if err != nil {
			return nil, fmt.Errorf("server: resolve cwd %s: %w", cwd, err)
		}
		cwd = abs
	}
	if opts.Port < 0 {
		return nil, fmt.Errorf("server: port must not be negative: %d", opts.Port)
	}
	runner := opts.Runner
	if runner == nil {
		runner = &AgentRunner{wireVersion: opts.WireVersion}
	}
	runCtx, runCancel := context.WithCancel(context.Background())
	s := &Server{
		opts:      opts,
		cwd:       cwd,
		hub:       newSessionHub(),
		runner:    runner,
		runCtx:    runCtx,
		runCancel: runCancel,
	}
	s.mux = s.buildMux()
	return s, nil
}

// Cwd returns the server's default working directory.
func (s *Server) Cwd() string { return s.cwd }

// buildMux wires the contract's routes (docs/DESKTOP-SERVER-API.md). Go 1.22
// method+pattern registration keeps the method dispatch declarative.
func (s *Server) buildMux() *http.ServeMux {
	mux := http.NewServeMux()
	s.registerOnboarding(mux)
	s.registerConnections(mux)
	s.registerReview(mux)
	s.registerRouting(mux)
	mux.HandleFunc("GET /api/diagnostics", s.handleDiagnostics)
	mux.HandleFunc("POST /api/usage/plan", s.handleQuota)
	mux.HandleFunc("POST /api/diagnostics", s.handleDiagnostics)
	mux.HandleFunc("GET /api/memory/note", s.handleMemoryNote)
	mux.HandleFunc("POST /api/memory/note", s.handleMemoryNote)
	mux.HandleFunc("POST /api/diagnostics/preference", s.handlePreference)
	mux.HandleFunc("POST /api/diagnostics/rule", s.handleRuleChange)
	mux.HandleFunc("POST /api/lsp/test", s.handleTestLSP)
	mux.HandleFunc("GET /api/tools", s.handleTools)
	mux.HandleFunc("POST /api/tools", s.handleTools)
	s.registerContext(mux)
	mux.HandleFunc("POST /api/context/action", s.handleWorkspaceAction)
	mux.HandleFunc("GET /api/context/files", s.handleProjectFiles)
	mux.HandleFunc("POST /api/suggestions", s.handleSuggestion)
	mux.HandleFunc("GET /api/commands", s.handleCommands)
	mux.HandleFunc("POST /api/commands", s.handleCommands)
	mux.HandleFunc("GET /api/council/history", s.handleCouncilHistory)
	mux.HandleFunc("POST /api/sessions/{id}/btw", s.handleSideQuestion)
	s.registerHistoryActions(mux)
	s.registerQueue(mux)
	mux.HandleFunc("GET /api/runs", s.handleRuns)
	mux.HandleFunc("POST /api/sessions/{id}/model", s.handleSessionModel)
	mux.HandleFunc("GET /api/models", s.handleModels)
	mux.HandleFunc("POST /api/sessions/{id}/stop", s.handleStopSession)
	mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	mux.HandleFunc("POST /api/sessions", s.handleCreateSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", s.handleDeleteSession)
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.handleGetMessages)
	mux.HandleFunc("POST /api/sessions/{id}/messages", s.handlePostMessage)
	mux.HandleFunc("GET /api/sessions/{id}/events", s.handleSessionEvents)
	mux.HandleFunc("POST /api/sessions/{id}/permissions/{requestId}", s.handlePermissionAnswer)
	return mux
}

// Handler returns the server's HTTP handler, with bearer auth applied when
// Options.Token is set.
func (s *Server) Handler() http.Handler {
	var h http.Handler = s.mux
	if s.opts.Token != "" {
		return desktopOrigins(requireBearer(s.opts.Token, h))
	}
	// A local CLI listener without a token must not accept browser-originated writes.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" {
			writeError(w, http.StatusForbidden, "forbidden", "browser access requires a desktop token")
			return
		}
		h.ServeHTTP(w, r)
	})
}

// Listen binds 127.0.0.1 on the configured port and writes the port file
// when Options.PortFile is set. The returned listener is owned by the
// caller (Serve).
func (s *Server) Listen(ctx context.Context) (net.Listener, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", s.opts.Port))
	if err != nil {
		return nil, fmt.Errorf("server: listen 127.0.0.1:%d: %w", s.opts.Port, err)
	}
	if s.opts.PortFile != "" {
		addr, ok := ln.Addr().(*net.TCPAddr)
		if !ok {
			_ = ln.Close()
			return nil, fmt.Errorf("server: listener address is not TCP: %v", ln.Addr())
		}
		if err := writePortFile(s.opts.PortFile, addr.Port, s.opts.Token); err != nil {
			_ = ln.Close()
			return nil, err
		}
	}
	return ln, nil
}

// Serve listens, serves HTTP until ctx is cancelled, then shuts down:
// in-flight agent runs are cancelled (their contexts derive from runCtx),
// HTTP connections drain, and the port file is removed on a best-effort
// basis.
func (s *Server) Serve(ctx context.Context) error {
	ln, err := s.Listen(ctx)
	if err != nil {
		return err
	}
	return s.serveLn(ctx, ln)
}

// serveLn serves an already-bound listener until ctx is cancelled, then
// shuts down as Serve describes. Split out so tests can bind the listener
// (and observe the port file) before starting the serve loop.
func (s *Server) serveLn(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: readHeaderTo}
	serveErr := make(chan error, 1)
	go func() {
		// ErrServerClosed is mapped back in the shutdown path.
		serveErr <- srv.Serve(ln)
	}()
	fmt.Fprintf(os.Stderr, "conduit serve: listening on %s\n", ln.Addr())

	select {
	case err := <-serveErr:
		s.shutdownCleanup()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("server: serve: %w", err)
	case <-ctx.Done():
	}

	// Cancelling runCtx cascades into every in-flight agent run.
	s.runCancel()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		// Connections that did not drain in time are torn down.
		_ = srv.Close()
	}
	s.drainRuns()
	s.shutdownCleanup()
	return nil
}

// shutdownCleanup removes the port file on a best-effort basis so a stale
// file cannot mislead the next launcher.
func (s *Server) shutdownCleanup() {
	s.hub.mu.Lock()
	activities := make([]*sessionActivity, 0, len(s.hub.states))
	for _, st := range s.hub.states {
		activities = append(activities, st.activity)
	}
	s.hub.mu.Unlock()
	for _, a := range activities {
		a.close()
	}
	if s.opts.PortFile != "" {
		_ = os.Remove(s.opts.PortFile)
	}
}

// drainRuns waits up to runDrainTimeout for in-flight runs to finish
// persisting after cancellation.
func (s *Server) drainRuns() {
	done := make(chan struct{})
	go func() {
		s.runsWg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(runDrainTimeout):
		fmt.Fprintf(os.Stderr, "conduit serve: shutdown waited %s for %d in-flight run(s)\n",
			runDrainTimeout, s.runCount.Load())
	}
}

// requireBearer enforces `Authorization: Bearer <token>` on every request.
func requireBearer(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "Bearer "
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(h, prefix) ||
			subtle.ConstantTimeCompare([]byte(h[len(prefix):]), []byte(token)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// writePortFile atomically writes the contract's port file:
// {"port":N,"token":"..."}. The token is included even when empty so the
// sidecar's parser always finds both keys.
func writePortFile(path string, port int, token string) error {
	data, err := json.Marshal(struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}{Port: port, Token: token})
	if err != nil {
		return fmt.Errorf("server: marshal port file: %w", err)
	}
	if err := atomicWriteFile(path, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("server: write port file %s: %w", path, err)
	}
	return nil
}

// atomicWriteFile writes data to path via a temporary file in the same
// directory, then renames it over the destination (same pattern as
// settings.writeFileAtomic and session.ReplaceHistory).
func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("server: mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("server: create temp in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // best-effort cleanup after rename or failure

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("server: write %s: %w", tmpName, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("server: chmod %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("server: close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("server: rename %s to %s: %w", tmpName, path, err)
	}
	return nil
}

// writeJSON serializes v as the response body.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// The response is already committed; a serialization or write failure
	// here cannot change the status, so there is nothing to propagate.
	_ = json.NewEncoder(w).Encode(v)
}

// apiError is the contract's error body: {"error":{"type":"...","message":"..."}}.
type apiError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, typ, message string) {
	writeJSON(w, status, struct {
		Error apiError `json:"error"`
	}{Error: apiError{Type: typ, Message: message}})
}

// decodeJSON reads one JSON object from the request body into dst. It
// returns false (having written a 400) when the body is missing, oversized,
// malformed, or holds trailing data.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid_request", "missing JSON body")
		} else {
			writeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("invalid JSON body: %v", err))
		}
		return false
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_request", "unexpected trailing data after JSON body")
		return false
	}
	return true
}

// validSessionID rejects ids that are empty, oversized, or could escape the
// project directory. ServeMux path values never contain a separator, but
// ".." arrives as a single segment and must be rejected.
func validSessionID(id string) bool {
	if id == "" || id == "." || id == ".." || len(id) > 128 {
		return false
	}
	return !strings.ContainsAny(id, `/\`)
}
