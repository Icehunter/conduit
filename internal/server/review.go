package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/icehunter/conduit/internal/secure"
)

// Store the exact user-approved target with its credential. Never resolve a
// saved token's destination through a project's mutable Git configuration.
type reviewConnection struct {
	Provider     string `json:"provider"`
	Repo         string `json:"repo"`
	Token        string `json:"token,omitempty"`
	ConnectionID string `json:"connectionId,omitempty"`
}

type reviewService struct {
	store secure.Storage

	fetch func(context.Context, string, string, string, string, int) (reviewResult, error)
	mu    sync.Mutex
}

func (s *Server) registerReview(mux *http.ServeMux) {
	service := &reviewService{store: secure.NewDefault(), fetch: fetchReview}
	handle := func(w http.ResponseWriter, r *http.Request) { service.handle(s, w, r) }
	mux.HandleFunc("GET /api/review", handle)
	mux.HandleFunc("POST /api/review", handle)
}

func (v *reviewService) handle(s *Server, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		reviewConnection
		Cwd    string `json:"cwd"`
		Action string `json:"action"`
		Number int    `json:"number"`
	}
	if r.Method == http.MethodGet {
		req.Cwd = r.URL.Query().Get("cwd")
	} else if !decodeJSON(w, r, &req) {
		return
	}
	cwd, err := s.projectDir(req.Cwd)
	if err != nil {
		writeError(w, 400, "project", err.Error())
		return
	}
	key := fmt.Sprintf("review-%x", sha256.Sum256([]byte(cwd)))
	var saved reviewConnection
	raw, err := v.store.Get(reviewServiceName, key)
	if (err != nil && !errors.Is(err, secure.ErrNotFound)) || (err == nil && json.Unmarshal(raw, &saved) != nil) {
		writeError(w, 500, "review", "could not read the review connection")
		return
	}
	connected := err == nil
	if r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]any{"connected": connected, "provider": saved.Provider, "repo": saved.Repo, "connectionId": saved.ConnectionID})
		return
	}
	target := saved
	switch req.Action {
	case "connect":
		target = req.reviewConnection
		target.Token = strings.TrimSpace(target.Token)
		if target.ConnectionID != "" && target.Token != "" {
			writeError(w, 400, "review", "choose a saved account or a project token")
			return
		}
		if len(target.Token) > 4096 || strings.ContainsAny(target.Token, "\r\n") {
			writeError(w, 400, "review", "invalid access token")
			return
		}
	case "disconnect", "list", "diff":
		if !connected || saved.Provider != req.Provider || saved.Repo != req.Repo || saved.ConnectionID != req.ConnectionID {
			writeError(w, 409, "review", "connection changed. Reopen Code Review")
			return
		}
		if req.Action == "disconnect" {
			if !v.replace(w, r, key, raw, nil) {
				return
			}
			writeJSON(w, 200, reviewResult{})
			return
		}
	default:
		writeError(w, 400, "review", "unknown review action")
		return
	}
	// Resolve on every request so revocation and OAuth refresh apply immediately.
	// The project record references the account ID only.
	server, token, method := "", target.Token, "token"
	if target.ConnectionID != "" {
		server, token, method, err = s.connections.credential(r.Context(), target.ConnectionID, target.Provider)
		if err != nil || server == "" || token == "" {
			writeError(w, 409, "review", "saved account unavailable. Check Settings → Connections or disconnect this project")
			return
		}
	}
	endpoint, err := reviewEndpoint(target.Provider, target.Repo, server)
	if err != nil {
		writeError(w, 400, "review", err.Error())
		return
	}
	if (req.Action == "diff" && req.Number <= 0) || (req.Action != "diff" && req.Number != 0) {
		writeError(w, 400, "review", "invalid review number")
		return
	}
	result, err := v.fetch(r.Context(), target.Provider, endpoint, token, method, req.Number)
	if err != nil {
		writeError(w, 502, "review", err.Error())
		return
	}
	if req.Action == "connect" {
		data, err := json.Marshal(target)
		if err != nil {
			writeError(w, 500, "review", "could not encode the review connection")
			return
		}
		if !v.replace(w, r, key, raw, data) {
			return
		}
	}
	writeJSON(w, 200, result)
}

const reviewServiceName = "code-review"

// Never hold the lock over a network request. Reject stale setup results if
// the user disconnected or switched repositories while the check was running.
func (v *reviewService) replace(w http.ResponseWriter, r *http.Request, key string, old, data []byte) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if r.Context().Err() != nil {
		return false
	}
	current, lookup := v.store.Get(reviewServiceName, key)
	if (lookup != nil && !errors.Is(lookup, secure.ErrNotFound)) || string(current) != string(old) {
		writeError(w, 409, "review", "connection changed. Reopen Code Review")
		return false
	}
	if data == nil {
		err := v.store.Delete(reviewServiceName, key)
		_, check := v.store.Get(reviewServiceName, key)

		if err != nil || !errors.Is(check, secure.ErrNotFound) {
			writeError(w, 500, "review", "could not remove the connection")
			return false
		}
	} else if err := v.store.Set(reviewServiceName, key, data); err != nil {
		writeError(w, 500, "review", "could not save the review connection")
		return false
	}
	return true
}
