package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/auth"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
)

func TestOnboardingProvider(t *testing.T) {
	_, ts := newTestServer(t, Options{Token: "desktop"})
	checkGate := func(want bool) {
		t.Helper()
		var gate struct{ Usable bool }
		status, data := postJSON(t, ts, http.MethodGet, "/api/onboarding/gate", nil, "desktop", &gate)
		if status != http.StatusOK || gate.Usable != want {
			t.Fatalf("gate %d: %s", status, data)
		}
	}
	checkGate(false)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Errorf("unexpected model request %s", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]string{{"id": "fast"}, {"id": "deep"}}})
	}))
	defer upstream.Close()
	var found struct{ Models []string }
	status, data := postJSON(t, ts, http.MethodPost, "/api/onboarding/models", providerSetup{BaseURL: upstream.URL + "/v1/", APIKey: "synthetic"}, "desktop", &found)
	if status != http.StatusOK || len(found.Models) != 2 {
		t.Fatalf("discovery %d: %s", status, data)
	}
	req := providerSetup{Name: "local", BaseURL: upstream.URL, Models: found.Models, DefaultModel: "deep", ContextWindow: 12345}
	status, data = postJSON(t, ts, http.MethodPost, "/api/onboarding/provider", req, "desktop", nil)
	if status != http.StatusOK {
		t.Fatalf("save %d: %s", status, data)
	}
	checkGate(true)
	cfg, err := settings.LoadConduitConfig()
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Providers[cfg.Roles[settings.RoleDefault]]
	if len(cfg.Providers) != 2 || p.Model != "deep" || cfg.Model != "deep" || p.BaseURL != upstream.URL+"/v1" || p.ContextWindow != 12345 {
		t.Fatalf("active provider %+v", p)
	}
	if key, err := settings.LoadProviderCredential(secure.NewMemoryStorage(), p.Credential); err != nil || key != "" {
		t.Fatalf("anonymous provider key %q, err %v", key, err)
	}
}

func TestOnboardingCredential(t *testing.T) {
	newTestServer(t, Options{})
	store := secure.NewMemoryStorage()
	req := providerSetup{Name: "anthropic", Anthropic: true, SkipValidation: true, APIKey: "synthetic-private-key"}
	if err := req.save(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	if key, err := settings.LoadProviderCredential(store, req.Name); err != nil || key != req.APIKey {
		t.Fatal("credential was not saved to the CLI store")
	}
	raw, err := os.ReadFile(settings.ConduitSettingsPath())
	if err != nil || strings.Contains(string(raw), req.APIKey) {
		t.Fatalf("invalid provider config, err=%v", err)
	}
}

func TestOnboardingOAuthCancel(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	const path = "/api/onboarding/oauth/"
	var started map[string]string
	status, data := postJSON(t, ts, http.MethodPost, path+"start", struct{}{}, "", &started)
	if status != http.StatusOK || started["id"] == "" || started["authUrl"] == started["manualUrl"] {
		t.Fatalf("start %d: %s", status, data)
	}
	status, _ = postJSON(t, ts, http.MethodPost, path+"manual", map[string]string{"id": "wrong", "code": "fake"}, "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("stale attempt accepted: %d", status)
	}
	status, _ = postJSON(t, ts, http.MethodPost, path+"cancel", map[string]string{"id": started["id"]}, "", nil)
	if status != http.StatusOK {
		t.Fatalf("cancel %d", status)
	}
}

func TestOnboardingManualRedirect(t *testing.T) {
	cfg := auth.ProdConfig
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["redirect_uri"] != cfg.ManualRedirectURL || body["code"] != "synthetic" {
			t.Errorf("unexpected manual exchange %v", err)
		}
		writeJSON(w, http.StatusOK, map[string]any{"access_token": "synthetic", "refresh_token": "test", "token_type": "bearer", "expires_in": 3600})
	}))
	defer ts.Close()
	cfg.TokenURL = ts.URL
	ch := make(chan string, 1)
	ch <- "synthetic"
	flow := auth.LoginFlow{Cfg: cfg, Tokens: auth.NewTokenClient(cfg, ts.Client())}
	if _, err := flow.Login(t.Context(), auth.LoginOptions{ManualCode: ch, LoginWithClaudeAI: true}); err != nil {
		t.Fatal(err)
	}
}
