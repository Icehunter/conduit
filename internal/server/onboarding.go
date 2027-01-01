package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/auth"
	"github.com/icehunter/conduit/internal/model"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
)

func (s *Server) registerOnboarding(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/onboarding/gate", setupGate)
	mux.HandleFunc("GET /api/onboarding/probes", probeEndpoints)
	mux.HandleFunc("POST /api/onboarding/models", discoverModels)
	mux.HandleFunc("POST /api/onboarding/provider", saveProvider)
	oauth := &desktopOAuth{ctx: s.runCtx, wireVersion: s.opts.WireVersion}
	mux.HandleFunc("POST /api/onboarding/oauth/start", oauth.start)
	mux.HandleFunc("GET /api/onboarding/oauth/status", oauth.status)
	mux.HandleFunc("POST /api/onboarding/oauth/manual", oauth.submit)
	mux.HandleFunc("POST /api/onboarding/oauth/cancel", oauth.cancel)
}

func setupGate(w http.ResponseWriter, _ *http.Request) {
	cfg, err := settings.LoadConduitConfig()
	_, statErr := os.Stat(settings.ConduitSettingsPath())
	accounts := cfg.Accounts != nil && len(cfg.Accounts.Accounts) > 0
	providers := len(cfg.Providers) > 0
	var displayName string
	if accounts {
		entry := cfg.Accounts.Accounts[cfg.Accounts.Active]
		displayName = entry.DisplayName
		if displayName == "" {
			displayName = entry.Email
		}
	}
	var parseError *string
	if err != nil {
		msg := err.Error()
		parseError = &msg
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"configured": statErr == nil && err == nil, "parseError": parseError,
		"onboardingComplete": cfg.OnboardingComplete, "hasAccounts": accounts, "hasProviders": providers,
		"hasDefaultModel": cfg.Model != "", "displayName": displayName,
		"usable": err == nil && cfg.OnboardingComplete && (accounts || providers),
	})
}

type providerSetup struct {
	Name           string   `json:"name"`
	BaseURL        string   `json:"baseUrl"`
	APIKey         string   `json:"apiKey"`
	Anthropic      bool     `json:"anthropic"`
	SkipValidation bool     `json:"skipValidation"`
	Models         []string `json:"models"`
	DefaultModel   string   `json:"defaultModel"`
	ContextWindow  int      `json:"contextWindow"`
}

func endpoint(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("enter an HTTP or HTTPS endpoint without credentials, query or fragment")
	}
	return strings.TrimSuffix(strings.TrimRight(u.String(), "/"), "/v1") + "/v1", nil
}

// Reject redirects so model discovery never sends a provider key to a second host.
type modelTransport struct{ key string }

func (t modelTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.key != "" {
		req = req.Clone(req.Context())
		req.Header.Set("Authorization", "Bearer "+t.key)
	}
	return http.DefaultTransport.RoundTrip(req)
}

func openAIModels(ctx context.Context, base, key string) ([]string, error) {
	base, err := endpoint(base)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Transport: modelTransport{strings.TrimSpace(key)}, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	models, err := api.ListModelsForOpenAICompatible(ctx, base, client)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(models))
	for _, m := range models {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

func discoverModels(w http.ResponseWriter, r *http.Request) {
	var req providerSetup
	if !decodeJSON(w, r, &req) {
		return
	}
	ids, err := openAIModels(r.Context(), req.BaseURL, req.APIKey)
	if err != nil {
		writeError(w, http.StatusBadGateway, "models", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": ids, "error": nil})
}

func probeEndpoints(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	out := make([]map[string]any, 2)
	var group sync.WaitGroup
	for i, p := range []struct{ base, kind string }{{"http://localhost:11434/v1", "ollama"}, {"http://localhost:1234/v1", "lmstudio"}} {
		group.Go(func() {
			models, err := openAIModels(ctx, p.base, "")
			out[i] = map[string]any{"url": p.base + "/models", "kind": p.kind, "ok": err == nil, "models": len(models)}
		})
	}
	group.Wait()
	writeJSON(w, http.StatusOK, out)
}

var providerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,38}$`)

func saveProvider(w http.ResponseWriter, r *http.Request) {
	var req providerSetup
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := req.save(r.Context(), secure.NewDefault()); err != nil {
		writeError(w, http.StatusBadRequest, "provider", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Prefer the CLI default where available. Restricted accounts can have a
// different model list, in which case select the first model they can use.
func anthropicModels(ctx context.Context, client *api.Client) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	models, err := client.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(models))
	for _, m := range models {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

func anthropicDefault(ids []string) string {
	if len(ids) > 0 && !slices.Contains(ids, model.Default) {
		return ids[0]
	}
	return model.Default
}

func (req providerSetup) save(ctx context.Context, store secure.Storage) error {
	name := strings.TrimSpace(req.Name)
	if !providerName.MatchString(name) {
		return errors.New("use a short provider name with letters, numbers, underscores, dots or hyphens")
	}
	if _, err := settings.LoadConduitConfig(); err != nil {
		return err
	}
	key := strings.TrimSpace(req.APIKey)
	p := settings.ActiveProviderSettings{Credential: name, Model: strings.TrimSpace(req.DefaultModel)}
	if req.Anthropic {
		p.Kind = settings.ProviderKindAnthropicAPI
		if key == "" {
			return errors.New("API key required")
		}
		req.Models = nil
		if !req.SkipValidation {
			client := api.NewClient(api.Config{BaseURL: auth.ProdConfig.BaseAPIURL, APIKey: key}, nil)
			ids, err := anthropicModels(ctx, client)
			if err != nil {
				return fmt.Errorf("validate API key: %w", err)
			}
			req.Models = ids
		}
		if p.Model == "" {
			p.Model = anthropicDefault(req.Models)
		}
	} else {
		p.Kind = settings.ProviderKindOpenAICompatible
		base, err := endpoint(req.BaseURL)
		if err != nil {
			return err
		}
		p.BaseURL = base
		if req.ContextWindow < 0 {
			return errors.New("context window must be positive")
		}
		p.ContextWindow = req.ContextWindow
		if key == "" {
			p.Credential = settings.NoAuthCredentialPrefix + name
		}
		if p.Model == "" && len(req.Models) > 0 {
			p.Model = strings.TrimSpace(req.Models[0])
		}
		if p.Model == "" {
			return errors.New("select or enter a model")
		}
	}
	if err := settings.ValidateProviderSettings(p); err != nil {
		return err
	}
	if key != "" {
		if err := settings.SaveProviderCredential(store, name, key); err != nil {
			return fmt.Errorf("save provider: %w", err)
		}
	}
	return activateProvider(p, req.Models)
}

func activateProvider(p settings.ActiveProviderSettings, models []string) error {
	return settings.UpdateConduitConfig(func(cfg *settings.ConduitConfig) {
		if cfg.Providers == nil {
			cfg.Providers = make(map[string]settings.ActiveProviderSettings)
		}
		if cfg.Roles == nil {
			cfg.Roles = make(map[string]string)
		}
		for _, id := range models {
			entry := p
			entry.Model = strings.TrimSpace(id)
			if entry.Model != "" {
				cfg.Providers[settings.ProviderKey(entry)] = entry
			}
		}
		cfg.Providers[settings.ProviderKey(p)] = p
		cfg.Roles[settings.RoleDefault] = settings.ProviderKey(p)
		cfg.Model = p.Model
		cfg.OnboardingComplete = true
	})
}
