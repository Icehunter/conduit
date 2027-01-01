package server

import (
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/icehunter/conduit/internal/settings"
)

func TestRemoveProviderGroup(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	path := writeConduitConfig(t, `{
 "schemaVersion":1, "unknownFutureField":{"preserve":true}, "model":"one",
 "providers":{
 "openai-compatible.shared.one":{"kind":"openai-compatible","credential":"shared","model":"one","baseURL":"http://127.0.0.1:5000/v1"},
 "openai-compatible.shared.two":{"kind":"openai-compatible","credential":"shared","model":"two","baseURL":"http://127.0.0.1:5000/v1"},
 "openai-compatible.shared.three":{"kind":"openai-compatible","credential":"shared","model":"three","baseURL":"http://127.0.0.1:5001/v1","futureField":42}
 },
 "roles":{"default":"openai-compatible.shared.one","review":"openai-compatible.shared.three"},
 "councilProviders":["provider:openai-compatible.shared.two","provider:openai-compatible.shared.three"],
 "councilRoles":{"openai-compatible.shared.one":"writer","openai-compatible.shared.three":"reviewer"},
 "councilSynthesizer":"provider:openai-compatible.shared.two",
 "providerChains":{"default":["openai-compatible.shared.one","openai-compatible.shared.three"]},
 "providerPools":{"keep":{"members":["openai-compatible.shared.one","openai-compatible.shared.three"],"maxConcurrent":{"openai-compatible.shared.one":2}},"drop":{"members":["openai-compatible.shared.two"]}},
 "rolePools":{"main":"drop","review":"keep"}
 }`)
	var view routingView
	status, data := postJSON(t, ts, http.MethodGet, "/api/routing", nil, "", &view)
	if status != 200 || len(view.Groups) != 2 || len(view.Groups[0].Providers) != 2 {
		t.Fatalf("groups %d %s", status, data)
	}
	keys := view.Groups[0].Providers
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{nil, keys[:1], {"unknown"}, {keys[0], keys[0]}} {
		status, data = postJSON(t, ts, http.MethodPost, "/api/providers/remove", map[string]any{"providers": bad}, "", nil)
		if status != 409 {
			t.Fatalf("bad request %d %s", status, data)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatalf("bad request changed config: %v", err)
	}
	status, data = postJSON(t, ts, http.MethodPost, "/api/providers/remove", map[string]any{"providers": keys}, "", nil)
	if status != 204 {
		t.Fatalf("remove %d %s", status, data)
	}
	cfg, err := settings.LoadConduitConfig()
	if err != nil {
		t.Fatal(err)
	}
	const kept = "openai-compatible.shared.three"
	if len(cfg.Providers) != 1 || cfg.Providers[kept].Credential != "shared" || len(cfg.Roles) != 1 || cfg.Roles["review"] != kept || cfg.Model != "" ||
		!slices.Equal(cfg.CouncilProviders, []string{"provider:" + kept}) || len(cfg.CouncilRoles) != 1 || cfg.CouncilRoles[kept] != "reviewer" || cfg.CouncilSynthesizer != "" ||
		!slices.Equal(cfg.ProviderChains["default"], []string{kept}) || len(cfg.ProviderPools) != 1 || len(cfg.RolePools) != 1 || cfg.RolePools["review"] != "keep" ||
		!slices.Equal(cfg.ProviderPools["keep"].Members, []string{kept}) || len(cfg.ProviderPools["keep"].MaxConcurrent) != 0 {
		t.Fatalf("unexpected removal result %+v", cfg)
	}
	raw := readConduitConfig(t)
	if raw["unknownFutureField"] == nil || raw["providers"].(map[string]any)[kept].(map[string]any)["futureField"] != float64(42) {
		t.Fatal("unrelated settings changed")
	}
}

func TestDisconnectLinkedProvider(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	writeConduitConfig(t, routingFixture)
	var view routingView
	status, data := postJSON(t, ts, http.MethodGet, "/api/routing", nil, "", &view)
	if status != 200 || len(view.Groups) != 3 || view.Groups[0].Account == "" {
		t.Fatalf("groups %d %s", status, data)
	}
	group := view.Groups[0]
	req := map[string]any{"providers": group.Providers}
	status, _ = postJSON(t, ts, http.MethodPost, "/api/providers/remove", req, "", nil)
	if status != 409 {
		t.Fatalf("disconnect without confirmation = %d", status)
	}
	req["disconnectAccount"] = group.Account
	status, data = postJSON(t, ts, http.MethodPost, "/api/providers/remove", req, "", nil)
	if status != 204 {
		t.Fatalf("disconnect %d %s", status, data)
	}
	view = routingView{}
	status, data = postJSON(t, ts, http.MethodGet, "/api/routing", nil, "", &view)
	if status != 200 || len(view.Groups) != 2 || len(view.Models) != 2 || len(view.Roles[6].Providers) != 0 {
		t.Fatalf("after disconnect %d %s", status, data)
	}
	cfg, err := settings.LoadConduitConfig()
	if err != nil || cfg.Accounts == nil || len(cfg.Accounts.Accounts) != 0 || cfg.Accounts.Active != "" {
		t.Fatalf("accounts after disconnect: %+v %v", cfg.Accounts, err)
	}
}
