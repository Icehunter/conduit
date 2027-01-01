package server

import (
	"context"
	"net/http"
	"time"

	"github.com/icehunter/conduit/internal/auth"
	"github.com/icehunter/conduit/internal/planusage"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
)

// Fetch only on user request, using the account selected for this chat.
// Do not return provider errors, credentials or account identifiers.
func (s *Server) handleQuota(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Cwd      string `json:"cwd"`
		Provider string `json:"provider"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	cwd, err := s.projectDir(req.Cwd)
	if err != nil {
		writeError(w, 400, "project", "Invalid project")
		return
	}
	cfg, err := settings.Load(cwd)
	if err != nil || expandDesktopProviders(cfg) != nil {
		writeError(w, 500, "settings", "Could not read providers")
		return
	}
	p := cfg.Providers[req.Provider]
	if p.Kind != settings.ProviderKindClaudeSubscription || p.Account == "" {
		writeError(w, 400, "provider", "Select a Claude subscription to check plan usage")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	token, err := auth.EnsureFresh(ctx, secure.NewDefault(), auth.NewTokenClient(auth.ProdConfig, nil), auth.AccountID(auth.AccountKindClaudeAI, p.Account), time.Now(), 5*time.Minute)
	if err != nil {
		writeError(w, 401, "account", "Reconnect your Claude account to check usage")
		return
	}
	info, err := planusage.Fetch(ctx, token.AccessToken)
	if err != nil {
		writeError(w, 502, "usage", "Plan usage unavailable. Try again later.")
		return
	}
	writeJSON(w, 200, info)
}
