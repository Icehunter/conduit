package server

import (
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/auth"
	"github.com/icehunter/conduit/internal/model"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
)

func TestDesktopRoleTransports(t *testing.T) {
	s, _ := newTestServer(t, Options{})
	store := secure.NewMemoryStorage()
	if err := settings.SaveProviderCredential(store, "fixture", "synthetic"); err != nil {
		t.Fatal(err)
	}
	parent := api.NewClient(api.Config{BaseURL: "http://localhost:9999"}, nil)
	for _, tc := range []struct {
		name, config, model, host string
		anthropic, inherit, fail  bool
	}{
		{name: "unassigned", config: `{}`, model: "foreground", host: "localhost:9999", anthropic: true, inherit: true},
		{name: "OpenAI", config: `{"providers":{"local":{"kind":"openai-compatible","baseURL":"http://localhost:5000/v1","model":"local","credential":"no-auth:local"}},"roles":{"review":"local"}}`, model: "local", host: "localhost:5000"},
		{name: "Anthropic", config: `{"providers":{"api":{"kind":"anthropic-api","baseURL":"http://localhost:5001","model":"claude-fixture","credential":"fixture"}},"roles":{"review":"api"}}`, model: "claude-fixture", host: "localhost:5001", anthropic: true},
		{name: "missing provider", config: `{"roles":{"review":"gone"}}`, fail: true},
		{name: "missing credentials", config: `{"providers":{"api":{"kind":"anthropic-api","baseURL":"http://localhost:5002","model":"claude-fixture","credential":"absent"}},"roles":{"review":"api"}}`, fail: true},
		{name: "no model", config: `{"providers":{"local":{"kind":"openai-compatible","baseURL":"http://localhost:5000/v1","credential":"no-auth:local"}},"roles":{"review":"local"}}`, fail: true},
		{name: "MCP", config: `{"providers":{"local":{"kind":"mcp","server":"local","model":"local"}},"roles":{"review":"local"}}`, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConduitConfig(t, tc.config)
			selected, c, err := resolveDesktopRole(s.cwd, settings.RoleReview, "test", store, "foreground", parent)
			if tc.fail {
				if err == nil || c != nil || selected != "" {
					t.Fatalf("invalid assignment inherited a client, error %v", err)
				}
				return
			}
			if err != nil || c == nil || (c == parent) != tc.inherit || selected != tc.model || c.BaseHost() != tc.host || c.SpeaksAnthropicMessages() != tc.anthropic {
				t.Fatalf("selected %q host %q inherited %v, error %v", selected, c.BaseHost(), c == parent, err)
			}
		})
	}
}

func TestDesktopRoleGeneratedSubscription(t *testing.T) {
	s, _ := newTestServer(t, Options{})
	store := secure.NewMemoryStorage()
	writeConduitConfig(t, strings.Replace(routingFixture, `"roles":{`, `"roles":{"planning":"claude-subscription.claude-ai:test@example.com.`+model.Default+`",`, 1))
	if err := auth.SaveForEmailKind(store, auth.PersistedTokens{AccessToken: "synthetic"}, "test@example.com", auth.AccountKindClaudeAI); err != nil {
		t.Fatal(err)
	}
	got, c, err := resolveDesktopRole(s.cwd, settings.RolePlanning, "test", store, "", nil)
	if err != nil || got != model.Default || c == nil || !c.SpeaksAnthropicMessages() {
		t.Fatalf("generated login model=%q err=%v", got, err)
	}
}
