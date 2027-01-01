package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/settings"
)

// writeConduitConfig seeds conduit.json directly (the typed account store is
// unexported, so tests write the file the same way the CLI does).
func writeConduitConfig(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(os.Getenv("CONDUIT_CONFIG_DIR"), "conduit.json")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("seed conduit.json: %v", err)
	}
	return path
}

func readConduitConfig(t *testing.T) map[string]any {
	t.Helper()
	path := filepath.Join(os.Getenv("CONDUIT_CONFIG_DIR"), "conduit.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read conduit.json: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("parse conduit.json %q: %v", data, err)
	}
	return out
}

// TestSettingsGet covers GET /api/settings: the contract's view shape over
// an empty config and over a seeded conduit.json (accounts, providers,
// model, onboarding, active account and its display name).
func TestSettingsGet(t *testing.T) {
	stub := &stubRunner{}

	t.Run("empty config", func(t *testing.T) {
		_, ts := newTestServer(t, Options{Runner: stub})
		var view settingsView
		status, data := postJSON(t, ts, http.MethodGet, "/api/settings", nil, "", &view)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		if view.Model != "" || view.OnboardingComplete || view.Active != "" || view.DisplayName != "" {
			t.Errorf("empty view = %+v, want zero fields", view)
		}
		if view.Accounts == nil || len(view.Accounts) != 0 {
			t.Errorf("empty view accounts = %+v, want empty list", view.Accounts)
		}
		if view.Providers == nil || len(view.Providers) != 0 {
			t.Errorf("empty view providers = %+v, want empty map", view.Providers)
		}
	})

	t.Run("seeded config", func(t *testing.T) {
		_, ts := newTestServer(t, Options{Runner: stub})
		writeConduitConfig(t, `{
			"model": "claude-seeded",
			"onboardingComplete": true,
			"providers": {
				"claude-subscription.acct.model": {"kind": "claude-subscription", "account": "acct", "model": "claude-seeded"}
			},
			"accounts": {
				"active": "acct",
				"accounts": {
					"acct": {"email": "acct@example.com", "display_name": "Acct Example", "kind": "claude-ai"},
					"other": {"email": "other@example.com"}
				}
			}
		}`)
		var view settingsView
		status, data := postJSON(t, ts, http.MethodGet, "/api/settings", nil, "", &view)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		if view.Model != "claude-seeded" {
			t.Errorf("model = %q, want claude-seeded", view.Model)
		}
		if !view.OnboardingComplete {
			t.Errorf("onboardingComplete = false, want true")
		}
		if view.Active != "acct" {
			t.Errorf("active = %q, want acct", view.Active)
		}
		if view.DisplayName != "Acct Example" {
			t.Errorf("display_name = %q, want the active account's display name", view.DisplayName)
		}
		if len(view.Accounts) != 2 {
			t.Fatalf("accounts = %+v, want two entries", view.Accounts)
		}
		// Accounts are sorted by key.
		if view.Accounts[0].Key != "acct" || view.Accounts[1].Key != "other" {
			t.Errorf("accounts keys = %q,%q, want acct,other", view.Accounts[0].Key, view.Accounts[1].Key)
		}
		if view.Accounts[0].Email != "acct@example.com" {
			t.Errorf("accounts[0] email = %q", view.Accounts[0].Email)
		}
		// settings.Load canonicalizes provider registry keys, so the seeded
		// "claude-subscription.acct.model" surfaces under its canonical key.
		if len(view.Providers) != 1 {
			t.Fatalf("providers = %+v, want the seeded provider", view.Providers)
		}
		for _, p := range view.Providers {
			if p.Kind != settings.ProviderKindClaudeSubscription || p.Account != "acct" || p.Model != "claude-seeded" {
				t.Errorf("provider = %+v, want the seeded claude-subscription entry", p)
			}
		}
	})

	t.Run("active account without display name falls back to email", func(t *testing.T) {
		_, ts := newTestServer(t, Options{Runner: stub})
		writeConduitConfig(t, `{
			"accounts": {
				"active": "only",
				"accounts": {"only": {"email": "only@example.com"}}
			}
		}`)
		var view settingsView
		status, data := postJSON(t, ts, http.MethodGet, "/api/settings", nil, "", &view)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		if view.DisplayName != "only@example.com" {
			t.Errorf("display_name = %q, want the active account's email", view.DisplayName)
		}
	})
}

// TestSettingsPut covers the contract's partial merge-write: a subset is
// deep-merged over conduit.json (null deletes), and the response carries the
// new full settings.
func TestSettingsPut(t *testing.T) {
	stub := &stubRunner{}

	t.Run("merge model without dropping other keys", func(t *testing.T) {
		_, ts := newTestServer(t, Options{Runner: stub})
		path := writeConduitConfig(t, `{
			"model": "old-model",
			"onboardingComplete": true,
			"providers": {"p1": {"kind": "openai-compatible", "model": "m1"}}
		}`)
		var view settingsView
		status, data := postJSON(t, ts, http.MethodPut, "/api/settings",
			map[string]any{"model": "new-model"}, "", &view)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		if view.Model != "new-model" {
			t.Errorf("response model = %q, want new-model", view.Model)
		}
		if !view.OnboardingComplete {
			t.Errorf("response onboardingComplete = false, want true (untouched key lost)")
		}
		saved := readConduitConfig(t)
		if saved["model"] != "new-model" {
			t.Errorf("saved model = %v, want new-model", saved["model"])
		}
		// settings.Load canonicalizes provider registry keys when it repairs
		// the file, so the seeded p1 surfaces under its canonical key.
		providers, ok := saved["providers"].(map[string]any)
		if !ok || providers["openai-compatible.m1"] == nil {
			t.Errorf("saved providers = %v, want the seeded provider preserved", saved["providers"])
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("conduit.json missing after put: %v", err)
		}
	})

	t.Run("deep merge nested objects", func(t *testing.T) {
		_, ts := newTestServer(t, Options{Runner: stub})
		writeConduitConfig(t, `{
			"providers": {"p1": {"kind": "openai-compatible", "model": "m1"}},
			"accounts": {"active": "a", "accounts": {"a": {"email": "a@x.com"}}}
		}`)
		var view settingsView
		status, data := postJSON(t, ts, http.MethodPut, "/api/settings", map[string]any{
			"providers": map[string]any{"p2": map[string]any{"kind": "mcp", "model": "m2"}},
			"accounts":  map[string]any{"active": "b"},
		}, "", &view)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		saved := readConduitConfig(t)
		// Provider keys are canonicalized by the settings repair on load; the
		// seeded p1 and the patched p2 both survive under their canonical keys.
		providers, _ := saved["providers"].(map[string]any)
		if providers["openai-compatible.m1"] == nil || providers["mcp.default"] == nil {
			t.Errorf("providers = %v, want the seeded and patched providers preserved", saved["providers"])
		}
		accounts, _ := saved["accounts"].(map[string]any)
		if accounts["active"] != "b" {
			t.Errorf("accounts.active = %v, want b", accounts["active"])
		}
		if inner, ok := accounts["accounts"].(map[string]any); !ok || inner["a"] == nil {
			t.Errorf("accounts.accounts = %v, want entry a preserved", accounts["accounts"])
		}
	})

	t.Run("null deletes a key", func(t *testing.T) {
		_, ts := newTestServer(t, Options{Runner: stub})
		writeConduitConfig(t, `{"model": "gone-soon", "theme": "dark"}`)
		status, data := postJSON(t, ts, http.MethodPut, "/api/settings",
			map[string]json.RawMessage{"model": json.RawMessage("null")}, "", nil)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		saved := readConduitConfig(t)
		if _, ok := saved["model"]; ok {
			t.Errorf("model = %v, want deleted", saved["model"])
		}
		if saved["theme"] != "dark" {
			t.Errorf("theme = %v, want dark preserved", saved["theme"])
		}
	})

	t.Run("replaces an array wholesale", func(t *testing.T) {
		_, ts := newTestServer(t, Options{Runner: stub})
		writeConduitConfig(t, `{"councilProviders": ["a", "b", "c"]}`)
		status, data := postJSON(t, ts, http.MethodPut, "/api/settings", map[string]any{
			"councilProviders": []string{"z"},
		}, "", nil)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		saved := readConduitConfig(t)
		list, _ := saved["councilProviders"].([]any)
		if len(list) != 1 || list[0] != "z" {
			t.Errorf("councilProviders = %v, want [z]", saved["councilProviders"])
		}
	})

	t.Run("bad bodies", func(t *testing.T) {
		_, ts := newTestServer(t, Options{Runner: stub})
		// Not JSON.
		req := mustRequest(t, http.MethodPut, ts.URL+"/api/settings", "not json{")
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("put: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("malformed body status = %d, want 400", resp.StatusCode)
		}
		// JSON array, not an object.
		status, _ := postJSON(t, ts, http.MethodPut, "/api/settings", []any{1, 2}, "", nil)
		if status != http.StatusBadRequest {
			t.Errorf("array body status = %d, want 400", status)
		}
		// Empty object.
		status, _ = postJSON(t, ts, http.MethodPut, "/api/settings", map[string]any{}, "", nil)
		if status != http.StatusBadRequest {
			t.Errorf("empty patch status = %d, want 400", status)
		}
		// Missing body.
		req = mustRequest(t, http.MethodPut, ts.URL+"/api/settings", "")
		resp, err = ts.Client().Do(req)
		if err != nil {
			t.Fatalf("put: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("missing body status = %d, want 400", resp.StatusCode)
		}
	})

	t.Run("put onto a config that does not exist yet", func(t *testing.T) {
		_, ts := newTestServer(t, Options{Runner: stub})
		var view settingsView
		status, data := postJSON(t, ts, http.MethodPut, "/api/settings",
			map[string]any{"model": "first"}, "", &view)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", status, data)
		}
		if view.Model != "first" {
			t.Errorf("model = %q, want first", view.Model)
		}
		if readConduitConfig(t)["model"] != "first" {
			t.Errorf("saved config = %+v, want model first", readConduitConfig(t))
		}
	})
}

func mustRequest(t *testing.T, method, url, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}
