package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/icehunter/conduit/internal/session"
)

type queuedPrompt struct {
	Media   *mediaList `json:"media,omitempty"`
	Steer   bool       `json:"steer,omitempty"`
	Plan    bool       `json:"plan,omitempty"`
	ID      string     `json:"id"`
	Content string     `json:"content"`
	Effort  string     `json:"effort"`
}

func (s *Server) registerQueue(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sessions/{id}/schedule", s.handleSchedule)
	mux.HandleFunc("POST /api/sessions/{id}/schedule", s.handleSchedule)
	mux.HandleFunc("POST /api/sessions/{id}/schedule/{item}/cancel", s.handleSchedule)
	const path = "/api/sessions/{id}/queue"
	mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) { s.handlePrompt(w, r, true) })
	mux.HandleFunc("GET "+path, s.handleQueue)
	mux.HandleFunc("POST "+path+"/{queueID}/cancel", s.handleQueue)
	mux.HandleFunc("POST "+path+"/{queueID}/move", s.handleQueueEdit)
	mux.HandleFunc("GET /api/sessions/{id}/activity", s.handleActivity)
	mux.HandleFunc("POST /api/sessions/{id}/activity/workflows", s.handleStartWorkflow)
	mux.HandleFunc("POST /api/sessions/{id}/activity/{item}/stop", s.handleActivity)
}

func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validSessionID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid session id")
		return
	}
	_, _, exists, st := s.resolveSession(id)
	if !exists && st == nil {
		writeError(w, http.StatusNotFound, "not_found", "session not found")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		queue := []queuedPrompt{}
		if st != nil {
			st.admission.Lock()
			queue = append(queue, st.queue...)
			st.admission.Unlock()
		}
		writeJSON(w, http.StatusOK, queue)
		return
	}
	if st != nil && st.cancelQueued(r.PathValue("queueID")) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "prompt is no longer queued")
}

func (st *sessionState) cancelQueued(id string) bool {
	st.admission.Lock()
	defer st.admission.Unlock()
	for i, item := range st.queue {
		if item.ID == id {
			st.queue = slices.Delete(st.queue, i, i+1)
			st.queueChanged(queuedPrompt{})
			return true
		}
	}
	return false
}

// The following queue operations require st.admission. Snapshot the slice
// before emitting, since subscribers may encode the event after another edit.
func (st *sessionState) queueChanged(promoted queuedPrompt) {
	snapshot := append([]queuedPrompt{}, st.queue...)
	st.mu.Lock()
	defer st.mu.Unlock()
	// Steering also emits a user message but continues the current turn.
	started := promoted.ID != "" && promoted.ID == st.activeRunID
	if started {
		st.progress = nil
		st.partialID = ""
		st.partial.Reset()
	}
	st.emitLocked(Event{Type: EventQueueUpdated, Promoted: started, Queue: &snapshot, MessageID: promoted.ID, Content: promoted.Content, Media: promoted.Media})
}

func (st *sessionState) queueFull(next queuedPrompt) bool {
	size := next.bytes()
	for _, item := range st.queue {
		size += item.bytes()
	}
	return len(st.queue) >= 32 || size > maxBodyBytes
}

func (st *sessionState) stopLocked() {
	st.stopping = true
	st.cancelScheduleLocked()
	if len(st.queue) > 0 {
		st.queue = nil
		st.queueChanged(queuedPrompt{})
	}
	st.cancelRunCtx()
}

// advanceQueue runs only after the previous turn's history is persisted.
// Keep the same run reservation and server context across promotions so a
// model switch cannot interleave and Stop always reaches the next turn.
func (s *Server) advanceQueue(ctx context.Context, st *sessionState) (queuedPrompt, bool) {
	st.admission.Lock()
	defer st.admission.Unlock()
	alive := s.hub.get(st.id) == st
	for alive && ctx.Err() == nil && len(st.queue) > 0 {
		next := st.queue[0]
		st.queue = slices.Delete(st.queue, 0, 1)
		if err := next.record(st.cwd, sessionPath(st.cwd, st.id)); err != nil {
			s.hub.emit(st.id, Event{Type: EventError, Message: err.Error()})
			st.queueChanged(queuedPrompt{})
			continue
		}
		st.activeRunID = next.ID
		st.queueChanged(next)
		s.publishStart(st, next.ID)
		return next, true
	}
	st.queue = nil
	st.finishRun(alive)
	return queuedPrompt{}, false
}

// Commit a prompt only when it becomes active. Pending and cancelled prompts
// must never appear in the transcript or previous turns' model context.
func (item queuedPrompt) record(cwd, path string) error {
	if _, ok := compactCommand(item.Content); ok {
		return nil
	}
	sess, err := session.ImportForWrite(cwd, path)
	if err != nil {
		return fmt.Errorf("import session: %w", err)
	}
	userMsg := item.userMessage()
	raw, err := json.Marshal(userMsg)
	if err != nil {
		return fmt.Errorf("marshal user message: %w", err)
	}
	if err := sess.Append(session.Entry{Type: "message", Message: raw, UUID: item.ID}); err != nil {
		return fmt.Errorf("append user message: %w", err)
	}
	return nil
}

// An undelivered steer remains a regular queued turn if the model ends without
// another tool boundary. Never let an override silently lose Plan constraints.
func (st *sessionState) takeSteer() string {
	st.admission.Lock()
	defer st.admission.Unlock()
	if st.stopping || len(st.queue) == 0 || !st.queue[0].Steer {
		return ""
	}
	item := st.queue[0]
	st.queue = slices.Delete(st.queue, 0, 1)
	st.queueChanged(item)
	return item.Content
}

func (s *Server) handleQueueEdit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action  string `json:"action"`
		Content string `json:"content"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	st := s.hub.get(r.PathValue("id"))
	if st != nil {
		st.admission.Lock()
		defer st.admission.Unlock()
		for i, item := range st.queue {
			if item.ID != r.PathValue("queueID") {
				continue
			}
			switch body.Action {
			case "steer":
				if _, compact := compactCommand(item.Content); item.Plan || compact || item.Media != nil {
					writeError(w, 409, "conflict", "Attachments, plans and compaction require their own turn")
					return
				}
				item.Steer = true
				copy(st.queue[1:i+1], st.queue[:i])
				st.queue[0] = item
			case "up":
				if i == 0 {
					writeError(w, 409, "conflict", "already first")
					return
				}
				st.queue[i-1], st.queue[i] = item, st.queue[i-1]
			case "edit":
				if item.Media != nil && mediaCommand(body.Content) {
					writeError(w, 409, "conflict", "Attachments require an ordinary message")
					return
				}
				if _, compact := compactCommand(body.Content); item.Steer && compact {
					writeError(w, 409, "conflict", "Compaction requires its own turn")
					return
				}
				if strings.TrimSpace(body.Content) == "" {
					writeError(w, 400, "invalid_request", "empty message")
					return
				}
				size := len(body.Content) - len(item.Content)
				for _, q := range st.queue {
					size += q.bytes()
				}
				if size > maxBodyBytes {
					writeError(w, 400, "invalid_request", "queue too large")
					return
				}
				st.queue[i].Content = body.Content
			default:
				writeError(w, 400, "invalid_request", "unknown queue action")
				return
			}
			st.queueChanged(queuedPrompt{})
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	writeError(w, 404, "not_found", "prompt is no longer queued")
}
