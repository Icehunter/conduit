package server

import (
	"net/http"
	"strings"

	"github.com/icehunter/conduit/internal/settings"
)

const councilRole = "council"

type desktopRole struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Providers   []string `json:"providers"`
	Multiple    bool     `json:"multiple"`
}

type routingView struct {
	Groups []providerGroup `json:"groups"`
	Cwd    string          `json:"cwd"`
	Roles  []desktopRole   `json:"roles"`
	Models []desktopModel  `json:"models"`
}

func (s *Server) registerRouting(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/providers/remove", s.handleRemoveProvider)
	mux.HandleFunc("GET /api/routing", s.handleRouting)
	mux.HandleFunc("POST /api/routing", s.handleRouting)
}

func routingRoles(cfg *settings.Merged) []desktopRole {
	roles := []desktopRole{
		{ID: settings.RoleDefault, Label: "Default", Description: "New chats in default permission mode"},
		{ID: settings.RoleMain, Label: "Main", Description: "Primary agent tasks"},
		{ID: settings.RoleBackground, Label: "Background", Description: "Lightweight background tasks"},
		{ID: settings.RolePlanning, Label: "Planning", Description: "Planning and architecture"},
		{ID: settings.RoleImplement, Label: "Implement", Description: "Delegated implementation tasks"},
		{ID: settings.RoleReview, Label: "Review", Description: "Independent code review"},
		{ID: councilRole, Label: "Council", Description: "Models that participate in debates", Multiple: true},
	}
	for i, r := range roles {
		providers := []string{}
		if r.Multiple {
			// The terminal stores picker values (provider:<key>) and may
			// identify an account by email, while the API uses registry keys.
			for _, entry := range cfg.CouncilProviders {
				key := strings.TrimPrefix(entry, "provider:")
				if _, ok := cfg.Providers[key]; !ok {
					for id, p := range cfg.Providers {
						if p.Account == "" {
							continue
						}
						p.Account = desktopAccountName(p.Account)
						if settings.ProviderKey(p) == key {
							key = id
							break
						}
					}
				}
				providers = append(providers, key)
			}
		} else if key := cfg.Roles[r.ID]; key != "" {
			providers = append(providers, key)
		}
		roles[i].Providers = providers
	}
	return roles
}

func (s *Server) handleRouting(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cwd       string   `json:"cwd"`
		Role      string   `json:"role"`
		Providers []string `json:"providers"`
	}
	if r.Method == http.MethodPost {
		if !decodeJSON(w, r, &req) {
			return
		}
	} else {
		req.Cwd = r.URL.Query().Get("cwd")
	}
	cwd, err := s.projectDir(req.Cwd)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	cfg, err := settings.Load(cwd)
	if err == nil {
		err = expandDesktopProviders(cfg)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings", err.Error())
		return
	}
	roles := routingRoles(cfg)
	if r.Method == http.MethodPost {
		valid := false
		for _, role := range roles {
			if role.ID == req.Role && (role.Multiple || len(req.Providers) <= 1) {
				valid = true
				break
			}
		}
		if !valid || req.Providers == nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid role or provider selection")
			return
		}
		selected := make([]settings.ActiveProviderSettings, 0, len(req.Providers))
		seen := map[string]bool{}
		for _, key := range req.Providers {
			p, ok := cfg.Providers[key]
			if !ok || seen[key] || settings.ValidateProviderSettings(p) != nil || (p.Model == "" && p.Kind != settings.ProviderKindMCP) {
				writeError(w, http.StatusBadRequest, "invalid_request", "unknown, invalid or duplicate provider")
				return
			}
			seen[key] = true
			selected = append(selected, p)
		}
		if err := settings.SaveProviderAssignments(req.Role, selected); err != nil {
			writeError(w, http.StatusInternalServerError, "settings", err.Error())
			return
		}
		cfg, err = settings.Load(cwd)
		if err == nil {
			err = expandDesktopProviders(cfg)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "settings", err.Error())
			return
		}
	}
	s.writeRouting(w, cwd, cfg)
}
