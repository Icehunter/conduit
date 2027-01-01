package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/api"
)

// A session owns one in-memory timer. Stop, deletion and dispatch are serialized
// by admission. Failed prompts remain inspectable but never retry automatically.
type scheduledPrompt struct {
	queuedPrompt
	Due     int64  `json:"due"`
	Failure string `json:"failure,omitempty"`
	cancel  chan struct{}
}

func (st *sessionState) cancelScheduleLocked() {
	if st.scheduled != nil {
		close(st.scheduled.cancel)
		st.scheduled = nil
	}
}

func (s *Server) handleSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validSessionID(id) {
		writeError(w, 400, "invalid_request", "invalid session id")
		return
	}
	var body struct {
		postMessageRequest
		DelayMinutes int `json:"delayMinutes"`
	}
	itemID := r.PathValue("item")
	if r.Method == http.MethodPost && itemID == "" {
		if !decodeJSON(w, r, &body) {
			return
		}
		if body.DelayMinutes < 1 || body.DelayMinutes > 1440 || strings.TrimSpace(body.Content) == "" || len(body.Content) > 32768 {
			writeError(w, 400, "invalid_request", "provide a follow-up up to 32 KiB and a delay of 1 to 1440 minutes")
			return
		}
	}
	cwd, path, exists, st := s.resolveSession(id)
	if !exists && st == nil {
		writeError(w, 404, "not_found", "session not found")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if st == nil && r.Method == http.MethodGet {
		writeJSON(w, 200, nil)
		return
	}
	if st == nil {
		st = s.hub.ensure(id, cwd)
	}
	st.admission.Lock()
	defer st.admission.Unlock()
	if s.hub.get(id) != st || s.runCtx.Err() != nil {
		writeError(w, 404, "not_found", "session unavailable")
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, st.scheduled)
		return
	}
	if itemID != "" {
		if st.scheduled == nil || st.scheduled.ID != itemID {
			writeError(w, 409, "conflict", "follow-up no longer pending")
			return
		}
		st.cancelScheduleLocked()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if st.stopping {
		writeError(w, 409, "conflict", "send a new message to restart this stopped session")
		return
	}
	if st.scheduled != nil {
		writeError(w, 409, "conflict", "this session already has a scheduled follow-up")
		return
	}
	if body.Effort != "" {
		if err := validateDesktopEffort(cwd, path, body.Effort); err != nil {
			writeError(w, 400, "invalid_request", err.Error())
			return
		}
	}
	due := time.Now().Add(time.Duration(body.DelayMinutes) * time.Minute)
	item := &scheduledPrompt{queuedPrompt: queuedPrompt{ID: api.NewUUID(), Content: body.Content, Plan: body.Plan, Effort: body.Effort}, Due: due.UnixMilli(), cancel: make(chan struct{})}
	st.scheduled = item
	s.runsWg.Go(func() {
		timer := time.NewTimer(time.Until(due))
		defer timer.Stop()
		select {
		case <-s.runCtx.Done():
		case <-item.cancel:
		case <-timer.C:
			s.dispatchSchedule(st, item)
		}
	})
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) dispatchSchedule(st *sessionState, item *scheduledPrompt) {
	st.admission.Lock()
	defer st.admission.Unlock()
	if st.scheduled != item || item.Failure != "" || s.runCtx.Err() != nil {
		return
	}
	_, path, exists, current := s.resolveSession(st.id)
	if !exists || current != st {
		item.Failure = "Session no longer available"
		return
	}
	if failure := s.admitPromptLocked(st, path, item.queuedPrompt, true); failure != nil {
		item.Failure = failure.message
		return
	}
	st.cancelScheduleLocked()
}
