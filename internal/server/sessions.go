package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/session"
	"github.com/icehunter/conduit/internal/settings"
)

// sessionSummary is the contract’s GET /api/sessions row.
type sessionSummary struct {
	Tag          string                `json:"tag,omitempty"`
	DesktopUsage *session.CostSnapshot `json:"desktopUsage,omitempty"`
	DesktopCalls int                   `json:"desktopCalls,omitempty"`
	Remote       bool                  `json:"remote,omitempty"`
	ID           string                `json:"id"`
	Title        string                `json:"title"`
	UpdatedAt    string                `json:"updatedAt"`
	Cwd          string                `json:"cwd"`
	Model        string                `json:"model"`
	Provider     string                `json:"provider"`
	Running      bool                  `json:"running"`
	ReadOnly     bool                  `json:"readOnly"`
}

// sessionPath returns the transcript path for a session id under cwd.
func sessionPath(cwd, id string) string {
	return filepath.Join(session.ProjectDirInConfig(cwd, settings.ConduitDir()), id+".jsonl")
}

// resolveSession uses the project selected at creation or in the history pane.
// Local Conduit transcripts always take precedence over legacy Claude history.
func (s *Server) resolveSession(id string) (cwd string, path string, fileExists bool, st *sessionState) {
	st = s.hub.get(id)
	cwd = s.cwd
	if st != nil {
		cwd = st.cwd
	}
	path = sessionPath(cwd, id)
	if session.Remote() {
		if st != nil {
			return cwd, path, true, st
		}
		metas, _ := session.List(cwd)
		for _, m := range metas {
			if m.ID == id {
				return cwd, path, true, nil
			}
		}
		return cwd, path, false, nil
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		return cwd, path, true, st
	}
	legacy := filepath.Join(session.LegacyProjectDirInConfig(cwd, settings.ClaudeDir()), id+".jsonl")
	if _, err := os.Stat(legacy); err == nil {
		return cwd, legacy, true, st
	}
	return cwd, path, false, st
}

func (s *Server) projectDir(value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return s.cwd, nil
	}
	abs, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("cwd %s: %w", value, err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("cwd not a directory: %s", abs)
	}
	return abs, nil
}

// handleListSessions returns one project's sessions, newest first.
func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	cwd, err := s.projectDir(r.URL.Query().Get("cwd"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	metas, err := session.List(cwd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", fmt.Sprintf("list sessions: %v", err))
		return
	}
	out := make([]sessionSummary, 0, len(metas))
	for _, m := range metas {
		if !validSessionID(m.ID) {
			continue
		}
		st := s.hub.ensure(m.ID, cwd)
		if st.cwd != cwd {
			writeError(w, http.StatusConflict, "conflict", "session ID already in use by another project")
			return
		}
		details, err := session.ReadDetails(m.FilePath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			writeError(w, http.StatusInternalServerError, "internal", fmt.Sprintf("read session details: %v", err))
			return
		}
		if m.Title != "" {
			details.Title = m.Title
		}
		out = append(out, sessionSummary{
			ID: m.ID, Title: details.Title, Tag: details.Tag, DesktopUsage: &details.DesktopUsage, DesktopCalls: details.DesktopCalls, Model: details.Model, Provider: details.Provider, Running: st.isRunning(),
			UpdatedAt: m.Modified.UTC().Format(time.RFC3339), Cwd: cwd,
			Remote: session.Remote(), ReadOnly: session.Remote() || m.FilePath != sessionPath(cwd, m.ID),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	writeJSON(w, http.StatusOK, out)
}

type createSessionRequest struct {
	Cwd      string `json:"cwd"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
}

// handleCreateSession implements POST /api/sessions: 201 {id}.
func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	// An empty body is tolerated: cwd defaults to the server's cwd.
	if r.ContentLength != 0 {
		if !decodeJSON(w, r, &req) {
			return
		}
	}
	cwd, err := s.projectDir(req.Cwd)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	selection, ok := sessionSelection(w, cwd, req)
	if !ok {
		return
	}
	id := api.NewUUID()
	sess, err := session.New(cwd, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", fmt.Sprintf("create session: %v", err))
		return
	}
	// Persist the session immediately so empty conversations survive a restart.
	if err := sess.Append(selection); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", fmt.Sprintf("record session settings: %v", err))
		return
	}
	s.hub.ensure(id, cwd)
	writeJSON(w, http.StatusCreated, struct {
		ID     string `json:"id"`
		Remote bool   `json:"remote,omitempty"`
	}{ID: id, Remote: session.Remote()})
}

// handleDeleteSession implements DELETE /api/sessions/{id}: 204. An
// in-flight run is cancelled and its transcript writer drained before unlink.
func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validSessionID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid session id")
		return
	}
	cwd, path, fileExists, st := s.resolveSession(id)
	if st == nil && !fileExists {
		writeError(w, http.StatusNotFound, "not_found", fmt.Sprintf("session %s not found", id))
		return
	}
	if session.Remote() || path != sessionPath(cwd, id) {
		writeError(w, http.StatusConflict, "conflict", "cannot delete remote or legacy sessions")
		return
	}
	// Serialize even cold transcripts against a simultaneous first prompt.
	st = s.hub.ensure(id, cwd)
	st.admission.Lock()
	defer st.admission.Unlock()
	if s.hub.get(id) != st || st.cwd != cwd {
		writeError(w, http.StatusNotFound, "not_found", "session unavailable")
		return
	}
	if st.deleting {
		writeError(w, http.StatusConflict, "conflict", "session deletion already in progress")
		return
	}
	if r.Method == http.MethodPost {
		var req struct {
			Cwd           string `json:"cwd"`
			RemoveUploads bool   `json:"removeUploads"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		if req.Cwd != cwd || !fileExists {
			writeError(w, 404, "not_found", "This chat is unavailable in the selected project.")
			return
		}
		if st.isRunning() {
			writeError(w, 409, "conflict", "Stop this chat before deleting it.")
			return
		}
		if !req.RemoveUploads {
			if err := keepUploads(cwd, id, path); err != nil {
				writeError(w, 500, "history", "Could not save uploads. Chat retained.")
				return
			}
		}
	}
	st.deleting = true
	defer func() { st.deleting = false }()
	st.stopLocked()
	// A final transcript write may already have passed its Alive check.
	// Allow advanceQueue to release the current run, while keeping new
	// submissions out until the writer is drained and the file removed.
	if done := st.runDone; done != nil {
		st.admission.Unlock()
		select {
		case <-done:
			st.admission.Lock()
		case <-r.Context().Done():
			st.admission.Lock()
			return
		case <-time.After(3 * time.Second):
			st.admission.Lock()
			writeError(w, http.StatusConflict, "conflict", "session is still stopping; retry deletion")
			return
		}
	}
	if err := st.activity.deleteTranscript(path); err != nil {
		writeError(w, 500, "internal", err.Error())
		return
	}
	st.activity.close()
	s.hub.remove(id)
	if fr, ok := s.runner.(interface{ Forget(string) }); ok {
		fr.Forget(id)
	}
	w.WriteHeader(http.StatusNoContent)
}

// Serialize removal with both workflow finalization and roster updates. No
// callback may recreate an auxiliary file after a chat has been deleted.
func (a *sessionActivity) deleteTranscript(path string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := os.Remove(a.rosterPath()); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("delete team state: %w", err)
	}
	if err := removeDesktopJournals(a.cwd, a.sessionID); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("delete session file: %w", err)
	}
	a.closed = true
	return nil
}

// handleGetMessages implements GET /api/sessions/{id}/messages: the
// transcript in the contract's shape.
func (s *Server) handleGetMessages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validSessionID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid session id")
		return
	}
	_, path, fileExists, st := s.resolveSession(id)
	if st == nil && !fileExists {
		writeError(w, http.StatusNotFound, "not_found", fmt.Sprintf("session %s not found", id))
		return
	}
	msgs, err := readTranscript(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", fmt.Sprintf("read transcript: %v", err))
		return
	}
	if msgs == nil {
		msgs = []transcriptMessage{}
	}
	writeJSON(w, http.StatusOK, msgs)
}

// postMessageRequest is the POST /api/sessions/{id}/messages body.
type postMessageRequest struct {
	Media   mediaList `json:"media,omitempty"`
	Plan    bool      `json:"plan,omitempty"`
	Effort  string    `json:"effort"`
	Content string    `json:"content"`
}

// handlePostMessage implements POST /api/sessions/{id}/messages: the agent
// run starts asynchronously and the handler returns 202 {messageId} — the
// id of the user message the runner records, so the client can match it in
// the transcript and events.
func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	s.handlePrompt(w, r, false)
}

func (s *Server) handlePrompt(w http.ResponseWriter, r *http.Request, allowQueue bool) {
	id := r.PathValue("id")
	if !validSessionID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid session id")
		return
	}
	var req postMessageRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := validateMedia(req.Content, req.Media); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	if strings.TrimSpace(req.Content) == "" && len(req.Media) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "message content is required")
		return
	}
	cwd, path, fileExists, st := s.resolveSession(id)
	if st == nil && !fileExists {
		writeError(w, http.StatusNotFound, "not_found", fmt.Sprintf("session %s not found", id))
		return
	}
	st = s.hub.ensure(id, cwd)
	item := queuedPrompt{ID: api.NewUUID(), Content: req.Content, Effort: req.Effort, Plan: req.Plan}
	if len(req.Media) > 0 {
		item.Media = &req.Media
	}
	if !s.admitPrompt(w, st, path, item, allowQueue) {
		return
	}
	if allowQueue {
		writeJSON(w, http.StatusAccepted, item)
	} else {
		writeJSON(w, http.StatusAccepted, struct {
			MessageID string `json:"messageId"`
		}{item.ID})
	}
}

// Release the reservation lock before writing a potentially large response.
func (s *Server) admitPrompt(w http.ResponseWriter, st *sessionState, path string, item queuedPrompt, allowQueue bool) bool {
	st.admission.Lock()
	defer st.admission.Unlock()
	if failure := s.admitPromptLocked(st, path, item, allowQueue); failure != nil {
		writeError(w, failure.status, failure.kind, failure.message)
		return false
	}
	return true
}

type admissionFailure struct {
	status        int
	kind, message string
}

// Callers must hold admission through the handoff from timer to queue or run.
func (s *Server) admitPromptLocked(st *sessionState, path string, item queuedPrompt, allowQueue bool) *admissionFailure {
	if st.deleting {
		return &admissionFailure{http.StatusConflict, "conflict", "session deletion in progress"}
	}
	if s.runCtx.Err() != nil {
		return &admissionFailure{http.StatusServiceUnavailable, "unavailable", "server is shutting down"}
	}
	// A concurrent deletion can finish between resolution and acquiring
	// admission. A cached state alone never authorizes recreating a file.
	_, currentPath, exists, current := s.resolveSession(st.id)
	if current != st || !exists || currentPath != path {
		return &admissionFailure{http.StatusNotFound, "not_found", "session deleted"}
	}
	// A slow queue request can arrive after Stop's terminal event. Only a
	// new explicit message may restart a stopped session.
	if allowQueue && st.stopping {
		return &admissionFailure{http.StatusConflict, "conflict", "session stopped; send a new message to restart"}
	}
	busy := st.isRunning()
	if busy && !allowQueue {
		return &admissionFailure{http.StatusConflict, "conflict", "session already has a run in flight"}
	}
	if item.Effort != "" {
		if err := validateDesktopEffort(st.cwd, path, item.Effort); err != nil {
			return &admissionFailure{http.StatusBadRequest, "invalid_request", err.Error()}
		}
	}
	if busy {
		if st.queueFull(item) {
			return &admissionFailure{http.StatusTooManyRequests, "queue_full", "session queue full"}
		}
		st.queue = append(st.queue, item)
		st.queueChanged(queuedPrompt{})
	} else {
		if err := item.record(st.cwd, path); err != nil {
			return &admissionFailure{http.StatusInternalServerError, "internal", err.Error()}
		}
		runCtx, cancel := context.WithCancel(s.runCtx)
		st.tryStartRun(cancel)
		st.activeRunID = item.ID
		st.stopping = false
		if allowQueue {
			st.queueChanged(item)
		}
		s.publishStart(st, item.ID)
		s.startRun(runCtx, st, item)
	}
	return nil
}

func (s *Server) startRun(runCtx context.Context, st *sessionState, item queuedPrompt) {
	id := st.id
	s.runCount.Add(1)
	rr := RunRequest{
		state:       st,
		SessionID:   id,
		Cwd:         st.cwd,
		Prompt:      item.Content,
		Effort:      item.Effort,
		Plan:        item.Plan,
		MessageID:   item.ID,
		Ask:         s.askPermission(st),
		AskSubAgent: s.askSubAgentPermission(st),
		// Alive is false once the session is deleted mid-run, so the runner
		// stops persisting instead of resurrecting the transcript.
		Alive: func() bool { return s.hub.get(id) == st },
	}
	done := make(chan struct{})
	st.runDone = done
	s.runsWg.Add(1)
	go func() {
		defer s.runsWg.Done()
		defer close(done)
		defer s.runCount.Add(-1)
		s.executeRun(runCtx, st, rr)
	}()
}

// executeRun drives one agent run and reports its outcome over SSE. The
// runner persists the transcript (including partial history on failure or
// cancellation, mirroring the TUI); the server emits the terminal events.
func (s *Server) executeRun(ctx context.Context, st *sessionState, rr RunRequest) {
	for {
		// A queue shares cancellation but late callbacks must expire at
		// promotion, before the successor starts publishing its own events.
		turn, endTurn := context.WithCancel(context.WithValue(ctx, decisionKey{}, decisionScope{s, st, rr.MessageID}))
		err := s.runner.Run(turn, rr, func(ev Event) {
			// The mapper also reports metadata changes during compaction.
			// Only the terminal update may release the desktop composer.
			st.mu.Lock()
			defer st.mu.Unlock()
			if ev.Type != EventSessionUpdated && turn.Err() == nil && !st.deleted {
				st.emitLocked(ev)
			}
		})
		endTurn()
		if err != nil && ctx.Err() == nil {
			s.hub.emit(st.id, Event{Type: EventError, Message: err.Error()})
		}
		next, ok := s.advanceQueue(ctx, st)
		if !ok {
			return
		}
		rr.Prompt, rr.Effort, rr.MessageID, rr.Plan = next.Content, next.Effort, next.ID, next.Plan
	}
}

// handleStopSession cancels the current turn without deleting its transcript.
func (s *Server) handleStopSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validSessionID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid session id")
		return
	}
	_, _, exists, st := s.resolveSession(id)
	if st == nil && !exists {
		writeError(w, http.StatusNotFound, "not_found", "session not found")
		return
	}
	query := r.URL.Query()
	if st == nil && query.Has("runId") {
		writeError(w, http.StatusConflict, "stale_run", "The requested turn is no longer active.")
		return
	}
	if st != nil {
		st.admission.Lock()
		// A delayed Stop must not discard a successor's queue or scheduled prompt.
		if query.Has("runId") && (st.activeRunID == "" || st.activeRunID != query.Get("runId")) {
			st.admission.Unlock()
			writeError(w, http.StatusConflict, "stale_run", "The requested turn is no longer active.")
			return
		}
		pending := st.queue
		st.stopLocked()
		st.admission.Unlock()
		if query.Get("keep") == "1" {
			writeJSON(w, http.StatusOK, pending)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionEvents implements GET /api/sessions/{id}/events: the SSE
// stream. Pending approvals are sent on subscription. The rest of the
// transcript is loaded via the messages route.
func (s *Server) handleSessionEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validSessionID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid session id")
		return
	}
	cwd, _, fileExists, st := s.resolveSession(id)
	if st == nil && !fileExists {
		writeError(w, http.StatusNotFound, "not_found", fmt.Sprintf("session %s not found", id))
		return
	}
	st = s.hub.ensure(id, cwd)

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "internal", "streaming unsupported")
		return
	}
	events := st.subscribe()
	defer st.unsubscribe(events)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// No heartbeat: the contract binds loopback only, where idle
	// connections do not need keep-alive pings.
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.runCtx.Done():
			return
		case ev, open := <-events:
			if !open {
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				// The event shapes are plain data; a marshal failure means
				// the event itself is broken. Skip it rather than kill the
				// stream.
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return // client gone
			}
			flusher.Flush()
		}
	}
}

// permissionAnswerRequest is the
// POST /api/sessions/{id}/permissions/{requestId} body:
// {behavior:"allow"|"deny", reason?}.
type permissionAnswerRequest struct {
	RunID    string   `json:"runId"`
	Answers  []string `json:"answers"`
	Behavior string   `json:"behavior"`
	Reason   string   `json:"reason"`
}

// handlePermissionAnswer resolves a pending permission request. While
// unanswered the run blocks on the request's reply channel (see
// awaitPermission); this delivers the answer.
func (s *Server) handlePermissionAnswer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	requestID := r.PathValue("requestId")
	if !validSessionID(id) || requestID == "" || len(requestID) > 128 {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid session or request id")
		return
	}
	st := s.hub.get(id)
	if st == nil {
		// Permission requests only exist for live runs.
		writeError(w, http.StatusNotFound, "not_found", fmt.Sprintf("session %s not found", id))
		return
	}
	var req permissionAnswerRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	switch req.Behavior {
	case BehaviorAllow, BehaviorDeny:
	default:
		writeError(w, http.StatusBadRequest, "invalid_request",
			fmt.Sprintf("behavior must be %q or %q, got %q", BehaviorAllow, BehaviorDeny, req.Behavior))
		return
	}
	ans := permAnswer{answers: req.Answers, runID: req.RunID, behavior: req.Behavior, allow: req.Behavior == BehaviorAllow, reason: req.Reason}
	if !st.answerPerm(requestID, ans) {
		writeError(w, http.StatusNotFound, "not_found", fmt.Sprintf("permission request %s not found", requestID))
		return
	}
	w.WriteHeader(http.StatusOK)
}

// readTranscript is a thin wrapper so handlers can be tested against a path
// that may not exist.
func readTranscript(path string) ([]transcriptMessage, error) {
	var messages []transcriptMessage
	err := session.StreamTranscript(path, func(r io.Reader) error {
		var err error
		messages, err = parseTranscriptFile(bufio.NewReader(r))
		return err
	})
	if os.IsNotExist(err) {
		return nil, nil
	}
	return messages, err
}

// sessionSelection checks both ends of a model/provider pair before persisting it.
func sessionSelection(w http.ResponseWriter, cwd string, req createSessionRequest) (session.Entry, bool) {
	selection := session.Entry{Type: "session_settings", SessionModel: strings.TrimSpace(req.Model), Provider: strings.TrimSpace(req.Provider)}
	if selection.Provider != "" {
		merged, err := settings.Load(cwd)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", err.Error())
			return session.Entry{}, false
		}
		if err := expandDesktopProviders(merged); err != nil {
			writeError(w, http.StatusInternalServerError, "settings", err.Error())
			return session.Entry{}, false
		}
		p, ok := merged.Providers[selection.Provider]
		if !ok || p.Kind == settings.ProviderKindMCP || (p.Model != "" && selection.SessionModel != "" && p.Model != selection.SessionModel) {
			writeError(w, http.StatusBadRequest, "invalid_request", "unknown provider or incompatible model")
			return session.Entry{}, false
		}
		if selection.SessionModel == "" {
			selection.SessionModel = p.Model
		}
		if selection.SessionModel == "" {
			writeError(w, http.StatusBadRequest, "invalid_request", "model required for provider")
			return session.Entry{}, false
		}
		selection.SessionProvider = providerFamilyOf(p.Kind)
	}

	return selection, true
}

// Pin a new transport for the next turn. The original transcript is retained.
func (s *Server) handleSessionModel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req createSessionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validSessionID(id) || strings.TrimSpace(req.Provider) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "session and provider required")
		return
	}
	cwd, path, exists, _ := s.resolveSession(id)
	if !exists {
		writeError(w, http.StatusNotFound, "not_found", "session not found")
		return
	}
	selection, ok := sessionSelection(w, cwd, req)
	if !ok {
		return
	}
	st := s.hub.ensure(id, cwd)
	st.admission.Lock()
	defer st.admission.Unlock()
	_, currentPath, exists, current := s.resolveSession(id)
	if current != st || !exists || currentPath != path {
		writeError(w, http.StatusNotFound, "not_found", "session unavailable")
		return
	}
	// The admission lock already excludes new runs. Claiming a fake turn
	// would make a polling client wait for a terminal event that never comes.
	if st.deleting || st.isRunning() {
		writeError(w, http.StatusConflict, "conflict", "stop the current turn before switching models")
		return
	}
	sess, err := session.ImportForWrite(cwd, path)
	if err == nil {
		err = sess.Append(selection)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	if cache, ok := s.runner.(interface{ Forget(string) }); ok {
		cache.Forget(id)
	}
	w.WriteHeader(http.StatusNoContent)
}

// Publish the identity before credential and provider loading. A stop from a
// connecting desktop must never cancel a later queued prompt.
func (s *Server) publishStart(st *sessionState, id string) {
	if _, ok := s.runner.(*AgentRunner); !ok {
		return
	}
	now := time.Now().UnixMilli()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.emitLocked(runProgress{Phase: "Starting", RunID: id, Started: now, Updated: now}.event())
}
