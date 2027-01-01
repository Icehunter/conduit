package server

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/model"
	"github.com/icehunter/conduit/internal/settings"
)

const routingFixture = `{
 "schemaVersion":1, "unknownFutureField":{"preserve":true},
 "accounts":{"active":"claude-ai:test@example.com","accounts":{"claude-ai:test@example.com":{"kind":"claude-ai","email":"test@example.com"}}},
 "providers":{
 "openai-compatible.no-auth:fixture.fixture":{"kind":"openai-compatible","credential":"no-auth:fixture","model":"fixture","baseURL":"http://127.0.0.1:5000/v1","futureField":42},
 "mcp.local":{"kind":"mcp","server":"local"}
 },
 "councilProviders":["provider:claude-subscription.test@example.com.claude-opus-5-6"], "roles":{"default":"openai-compatible.no-auth:fixture.fixture"}
}`

func TestDesktopRouting(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	writeConduitConfig(t, strings.Replace(routingFixture, `"schemaVersion":1,`, "", 1))
	var view routingView
	status, data := postJSON(t, ts, http.MethodGet, "/api/routing", nil, "", &view)
	if status != http.StatusOK || len(view.Roles) != 7 || len(view.Models) != 6 || view.Cwd != srv.cwd || strings.Contains(string(data), "127.0.0.1") {
		t.Fatalf("routing %d %s", status, data)
	}
	ids := make([]string, 0, len(view.Roles))
	for _, role := range view.Roles {
		if role.Multiple != (role.ID == "council") || role.Providers == nil {
			t.Fatalf("role: %+v", role)
		}
		ids = append(ids, role.ID)
	}
	if !slices.Equal(ids, []string{"default", "main", "background", "planning", "implement", "review", "council"}) {
		t.Fatalf("roles %v", ids)
	}
	first := view.Models[0]
	if first.Model != model.Default || first.Group != "Claude Subscription · test@example.com" || first.Label != "Opus 5.6" || first.Efforts == nil {
		t.Fatalf("first: %+v", first)
	}
	if !slices.Equal(view.Roles[6].Providers, []string{first.Provider}) {
		t.Fatalf("TUI roster: %+v", view.Roles[6])
	}
	if _, exists := readConduitConfig(t)["providers"].(map[string]any)[first.Provider]; exists {
		t.Fatal("reading catalog persisted a provider")
	}
	createSession(t, ts, map[string]string{"provider": first.Provider, "model": first.Model}, "")
	for _, tc := range []struct {
		index int
		keys  []string
	}{
		{1, []string{first.Provider}}, {6, []string{first.Provider, "mcp.local"}}, {0, []string{first.Provider}}, {1, []string{}}, {6, []string{}},
	} {
		status, data = postJSON(t, ts, http.MethodPost, "/api/routing", map[string]any{"cwd": srv.cwd, "role": ids[tc.index], "providers": tc.keys}, "", &view)
		if tc.index == 6 && len(tc.keys) > 0 {
			if roster := readConduitConfig(t)["councilProviders"].([]any); roster[0] != "provider:"+first.Provider {
				t.Fatalf("saved roster %v", roster)
			}
		}
		if status != http.StatusOK || !slices.Equal(view.Roles[tc.index].Providers, tc.keys) {
			t.Fatalf("assign %v: %d %s", tc, status, data)
		}
	}
	cfg, err := settings.Load(srv.cwd)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Roles["default"] != first.Provider || cfg.Providers[first.Provider].Model != first.Model || cfg.Roles["main"] != "" || len(cfg.CouncilProviders) > 0 {
		t.Fatal("assignments did not persist")
	}
	status, data = postJSON(t, ts, http.MethodGet, "/api/models", nil, "", &view)
	if status != 200 || len(view.Models) != 5 || view.Models[0].Provider != first.Provider || strings.Contains(string(data), "mcp.local") {
		t.Fatalf("chat catalog %d %s", status, data)
	}
	raw := readConduitConfig(t)
	if raw["providers"].(map[string]any)["openai-compatible.no-auth:fixture.fixture"].(map[string]any)["futureField"] != float64(42) {
		t.Fatal("lost provider settings")
	}
	if raw["unknownFutureField"] == nil || raw["schemaVersion"] != float64(1) {
		t.Fatal("lost unrelated configuration")
	}
}

func TestDesktopRoutingRejectsInvalidSelection(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	path := writeConduitConfig(t, routingFixture)
	for _, tc := range []struct {
		role string
		keys []string
	}{
		{"unknown", []string{}}, {"main", nil}, {"main", []string{"nothing"}}, {"main", []string{"mcp.local", "openai-compatible.no-auth:fixture.fixture"}}, {"council", []string{"mcp.local", "mcp.local"}},
	} {
		status, data := postJSON(t, ts, http.MethodPost, "/api/routing", map[string]any{"role": tc.role, "providers": tc.keys}, "", nil)
		if status != http.StatusBadRequest {
			t.Errorf("%v: %d %s", tc, status, data)
		}
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != routingFixture {
		t.Fatalf("invalid selection changed config: %v", err)
	}
}
