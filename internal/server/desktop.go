package server

import (
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/icehunter/conduit/internal/auth"
	"github.com/icehunter/conduit/internal/catalog"
	"github.com/icehunter/conduit/internal/commands"
	"github.com/icehunter/conduit/internal/model"
	"github.com/icehunter/conduit/internal/provider/codex"
	"github.com/icehunter/conduit/internal/provider/copilot"
	"github.com/icehunter/conduit/internal/provider/xai"
	"github.com/icehunter/conduit/internal/settings"
)

// Only bearer-protected listeners accept requests from the desktop webview.
func desktopOrigins(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		switch origin {
		case "":
		case "tauri://localhost", "http://tauri.localhost", "https://tauri.localhost", "http://localhost:1420":
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		default:
			writeError(w, http.StatusForbidden, "forbidden", "unknown origin")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type desktopModel struct {
	PlanUsage bool     `json:"planUsage,omitempty"`
	Provider  string   `json:"provider"`
	Model     string   `json:"model"`
	Label     string   `json:"label"`
	Group     string   `json:"group"`
	Efforts   []string `json:"efforts"`
}

// Expose model names and registry keys only. Configuration stays in Go.
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	cwd, err := s.projectDir(r.URL.Query().Get("cwd"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	cfg, err := settings.Load(cwd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings", err.Error())
		return
	}
	if err := expandDesktopProviders(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "settings", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": desktopModels(cfg, true), "cwd": cwd})
}

// The TUI exposes a curated model list for each account even before the
// account has any registry entries. Materialize it in memory only, so simply
// opening a picker never assigns a model or rewrites a user's preferences.
func expandDesktopProviders(merged *settings.Merged) error {
	cfg, err := settings.LoadConduitConfig()
	if err != nil {
		return fmt.Errorf("load accounts: %w", err)
	}
	if cfg.Accounts == nil {
		return nil
	}
	if merged.Providers == nil {
		merged.Providers = make(map[string]settings.ActiveProviderSettings)
	}
	for id, account := range cfg.Accounts.Accounts {
		kind := settings.ProviderKindClaudeSubscription
		switch account.Kind {
		case "", auth.AccountKindClaudeAI:
		case auth.AccountKindAnthropicConsole:
			kind = settings.ProviderKindAnthropicAPI
		default:
			continue
		}
		for _, name := range commands.AccountModelNames() {
			// TUI-authored entries may identify this account by email.
			p := settings.ActiveProviderSettings{Kind: kind, Account: account.Email, Model: name}
			if _, ok := merged.Providers[settings.ProviderKey(p)]; account.Email != "" && ok {
				continue
			}
			p.Account = id
			key := settings.ProviderKey(p)
			if _, ok := merged.Providers[key]; !ok {
				merged.Providers[key] = p
			}
		}
	}
	return nil
}

func desktopAccountName(account string) string {
	return strings.TrimPrefix(strings.TrimPrefix(account, "claude-ai:"), "anthropic-console:")
}

func desktopProviderGroup(p settings.ActiveProviderSettings) string {
	name := ""
	switch p.Kind {
	case settings.ProviderKindClaudeSubscription:
		name = "Claude Subscription"
	case settings.ProviderKindAnthropicAPI:
		name = "Anthropic API"
	case settings.ProviderKindOpenAICompatible:
		// OAuth accounts use the compatible transport but have their own
		// provider names. Keep additional accounts distinct in the picker.
		for _, oauth := range []struct{ id, label string }{
			{copilot.ProviderID, copilot.DisplayName},
			{codex.ProviderID, codex.DisplayName},
			{xai.ProviderID, xai.DisplayName},
		} {
			if p.Credential == oauth.id {
				return oauth.label
			}
			if n, ok := strings.CutPrefix(p.Credential, oauth.id+"-"); ok {
				return oauth.label + " · " + n
			}
		}
		name = "OpenAI-compatible"
	case settings.ProviderKindMCP:
		name = "MCP"
	default:
		name = p.Kind
	}
	for _, suffix := range []string{p.EndpointID, desktopAccountName(p.Account), strings.TrimPrefix(p.Credential, settings.NoAuthCredentialPrefix), p.Server} {
		if suffix != "" {
			return name + " · " + suffix
		}
	}
	return name
}

func desktopModels(cfg *settings.Merged, chatOnly bool) []desktopModel {
	builtin := catalog.Builtin()
	choices := make([]desktopModel, 0, len(cfg.Providers))
	for key, p := range cfg.Providers {
		if p.Kind == settings.ProviderKindMCP {
			if chatOnly {
				continue
			}
		} else if p.Model == "" {
			continue
		}
		label := p.Model
		if label == "" {
			label = p.Server
		}
		if p.Kind == settings.ProviderKindClaudeSubscription || p.Kind == settings.ProviderKindAnthropicAPI {
			if info, ok := builtin.Lookup(p.Model); ok {
				label = strings.TrimPrefix(info.Name, "Claude ")
			}
		}
		choices = append(choices, desktopModel{PlanUsage: p.Kind == settings.ProviderKindClaudeSubscription && p.Account != "", Provider: key, Model: p.Model, Label: label, Group: desktopProviderGroup(p), Efforts: desktopProviderEfforts(p)})
	}
	def := cfg.Roles[settings.RoleDefault]
	curated := commands.AccountModelNames()
	rank := func(id string) int {
		if i := slices.Index(curated, id); i >= 0 {
			return i
		}
		return len(curated)
	}
	sort.Slice(choices, func(i, j int) bool {
		a, b := choices[i], choices[j]
		if chatOnly && (a.Provider == def || b.Provider == def) {
			return a.Provider == def && b.Provider != def
		}
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		if ai, bi := rank(a.Model), rank(b.Model); ai != bi {
			return ai < bi
		}
		return a.Provider < b.Provider
	})
	if len(choices) == 0 && chatOnly {
		name := model.Resolve()
		choices = append(choices, desktopModel{Model: name, Label: name, Group: "Default", Efforts: desktopEfforts(name, settings.ProviderKindClaudeSubscription)})
	}
	return choices
}
