package server

import (
	"net/http"
	"reflect"
	"slices"

	"github.com/icehunter/conduit/internal/settings"
)

type providerGroup struct {
	Name      string   `json:"name"`
	Providers []string `json:"providers"`
	Account   string   `json:"account,omitempty"`
	Managed   bool     `json:"managed,omitempty"`
}

func providerGroups(cfg *settings.Merged, models []desktopModel, user settings.ConduitConfig) []providerGroup {
	// A display label is not an identity: two endpoints can share a credential.
	type identity struct{ kind, endpoint, url, credential, account, server string }
	groups := []providerGroup{}
	index := map[identity]int{}
	for _, m := range models {
		p := cfg.Providers[m.Provider]
		account := ""
		if user.Accounts != nil && p.Account != "" {
			for id, a := range user.Accounts.Accounts {
				if (id == p.Account || a.Email == p.Account) &&
					(p.Kind == settings.ProviderKindClaudeSubscription && (a.Kind == "" || a.Kind == "claude-ai") || p.Kind == settings.ProviderKindAnthropicAPI && a.Kind == "anthropic-console") {
					account = id
					break
				}
			}
		}
		key := identity{p.Kind, p.EndpointID, p.BaseURL, p.Credential, p.Account, p.Server}
		if account != "" {
			key = identity{kind: p.Kind, account: account}
		}
		i, found := index[key]
		if !found {
			i = len(groups)
			index[key] = i
			groups = append(groups, providerGroup{Name: m.Group, Account: account})
		}
		g := &groups[i]
		g.Providers = append(g.Providers, m.Provider)
		saved, exists := user.Providers[m.Provider]
		if exists && !reflect.DeepEqual(saved, p) || !exists && account == "" {
			g.Managed = true
		}
	}
	return groups
}

func (s *Server) writeRouting(w http.ResponseWriter, cwd string, cfg *settings.Merged) {
	user, err := settings.LoadConduitConfig()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings", err.Error())
		return
	}
	models := desktopModels(cfg, false)
	writeJSON(w, http.StatusOK, routingView{Cwd: cwd, Roles: routingRoles(cfg), Models: models, Groups: providerGroups(cfg, models, user)})
}

func (s *Server) handleRemoveProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cwd               string   `json:"cwd"`
		Providers         []string `json:"providers"`
		DisconnectAccount string   `json:"disconnectAccount"`
	}
	if !decodeJSON(w, r, &req) {
		return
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
	user, err := settings.LoadConduitConfig()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings", err.Error())
		return
	}
	for _, g := range providerGroups(cfg, desktopModels(cfg, false), user) {
		if g.Managed || g.Account != req.DisconnectAccount || !slices.Equal(g.Providers, req.Providers) {
			continue
		}
		selected := map[string]settings.ActiveProviderSettings{}
		for _, key := range g.Providers {
			selected[key] = cfg.Providers[key]
		}
		if err := settings.RemoveProviderGroup(selected, g.Account); err != nil {
			writeError(w, http.StatusConflict, "settings", err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeError(w, http.StatusConflict, "settings", "Provider group changed or managed outside this profile. Reload settings.")
}
