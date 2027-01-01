package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/secure"
)

func (s *Server) registerConnections(mux *http.ServeMux) {
	s.connections = &connectionStore{store: secure.NewDefault()}
	mux.HandleFunc("GET /api/connections", s.connections.handle)
	mux.HandleFunc("POST /api/connections", s.connections.handle)

	// Repository login must never replace a pending model-provider sign-in.
	login := &desktopOAuth{ctx: s.runCtx}
	mux.HandleFunc("GET /api/connections/oauth/status", login.status)
	mux.HandleFunc("POST /api/connections/oauth/cancel", login.cancel)
	mux.HandleFunc("POST /api/connections/oauth/start", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req struct{ Provider, Server, ClientID string }
		if !decodeJSON(w, r, &req) {
			return
		}
		server, err := canonicalServer(req.Provider, req.Server)
		if err != nil {
			writeError(w, 400, "connections", err.Error())
			return
		}
		id := strings.TrimSpace(req.ClientID)
		if len(id) > 256 || !reviewSegment.MatchString(id) {
			writeError(w, 400, "connections", "enter the public application client ID")
			return
		}
		ctx, cancel := context.WithTimeout(s.runCtx, 15*time.Minute)
		l := &desktopLogin{id: api.NewUUID(), stop: cancel, ready: make(chan map[string]string, 1), done: make(chan struct{})}
		login.mu.Lock()
		if login.current != nil {
			login.current.stop()
		}
		login.current = l
		login.mu.Unlock()
		go func() {
			defer close(l.done)
			defer cancel()
			token, err := authorizeConnection(ctx, req.Provider, server, id, func(authURL, userCode string) {
				l.ready <- map[string]string{"id": l.id, "authUrl": authURL, "userCode": userCode}
			})
			if err == nil {
				err = s.connections.add(ctx, savedConnection{connectionInfo: connectionInfo{Provider: req.Provider, Server: server, Method: "oauth", ClientID: id}, Token: token})
			}
			if errors.Is(err, context.DeadlineExceeded) {
				err = errors.New("sign-in expired. Try again")
			}
			l.result = map[string]any{"ok": err == nil}
			if err != nil {
				l.result["error"] = err.Error()
			}
		}()
		select {
		case <-r.Context().Done():
			cancel()
		case data := <-l.ready:
			writeJSON(w, 200, data)
		case <-l.done:
			select {
			case data := <-l.ready:
				writeJSON(w, 200, data)
			default:
				writeError(w, 400, "connections", l.result["error"].(string))
			}
		}
	})
}
