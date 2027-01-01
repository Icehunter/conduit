package server

import "net/http"

// handleRuns is a lightweight fallback when the terminal SSE frame is lost.
// It never reads transcripts or waits for the model or the storage backend.
func (s *Server) handleRuns(w http.ResponseWriter, _ *http.Request) {
	type activity struct {
		Pending int `json:"pending"`
	}
	active := map[string]activity{}
	s.hub.mu.Lock()
	for id, st := range s.hub.states {
		st.mu.Lock()
		if st.running {
			active[id] = activity{len(st.perms)}
		}
		st.mu.Unlock()
	}
	s.hub.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, active)
}
