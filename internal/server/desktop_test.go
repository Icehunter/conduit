package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/settings"
)

func TestDesktopOAuthGroups(t *testing.T) {
	for credential, want := range map[string]string{
		"github-copilot":  "GitHub Copilot",
		"chatgpt-codex":   "ChatGPT / Codex",
		"chatgpt-codex-2": "ChatGPT / Codex · 2",
		"grok-xai":        "Grok / xAI",
		"other":           "OpenAI-compatible · other",
	} {
		p := settings.ActiveProviderSettings{Kind: settings.ProviderKindOpenAICompatible, Credential: credential}
		if got := desktopProviderGroup(p); got != want {
			t.Errorf("group for %q = %q, want %q", credential, got, want)
		}
	}
}

func TestDesktopOrigins(t *testing.T) {
	srv, _ := newTestServer(t, Options{Token: "secret"})
	for _, tc := range []struct {
		origin, method, token string
		status                int
	}{
		{"tauri://localhost", "OPTIONS", "", 204},
		{"tauri://localhost", "GET", "", 401},
		{"http://localhost:1420", "GET", "secret", 200},
		{"https://tauri.localhost", "GET", "secret", 200},
		{"https://untrusted.test", "GET", "secret", 403},
	} {
		req := httptest.NewRequest(tc.method, "/api/models", http.NoBody)
		req.Header.Set("Origin", tc.origin)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != tc.status || (w.Code != 403 && w.Header().Get("Access-Control-Allow-Origin") != tc.origin) {
			t.Errorf("%s %s: %d %v", tc.method, tc.origin, w.Code, w.Header())
		}
	}
}

func TestDesktopModels(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	writeConduitConfig(t, `{"providers":{"claude-subscription.acct.model":{"kind":"claude-subscription","account":"acct","model":"claude-seeded","extraBody":{"secret":"sensitive"}}}}`)
	var out struct {
		Models []desktopModel
		Cwd    string
	}
	status, data := postJSON(t, ts, http.MethodGet, "/api/models", nil, "", &out)
	if status != 200 || out.Cwd != srv.cwd || len(out.Models) != 1 || out.Models[0].Model != "claude-seeded" || strings.Contains(string(data), "sensitive") {
		t.Fatalf("models: %d %s", status, data)
	}
}

func TestDesktopWorkspace(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	req := httptest.NewRequest(http.MethodPost, "/api/onboarding/provider", http.NoBody)
	req.Header.Set("Origin", "http://localhost:1420")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("without token: %d", w.Code)
	}
	dir := t.TempDir()
	var out struct{ Cwd string }
	status, data := postJSON(t, ts, http.MethodGet, "/api/models?cwd="+url.QueryEscape(dir), nil, "", &out)
	if status != http.StatusOK || out.Cwd != dir {
		t.Fatalf("workspace: %d %s", status, data)
	}
}
