package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/provider/codex"
	"github.com/icehunter/conduit/internal/provider/copilot"
	"github.com/icehunter/conduit/internal/provider/xai"
	"github.com/icehunter/conduit/internal/providerauth"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
)

type oauthModelTransport string

func (body oauthModelTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !strings.HasSuffix(r.URL.Path, "/models") || r.Header.Get("Authorization") != "Bearer synthetic" {
		return nil, errors.New("unexpected model request")
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
}

func TestOAuthProviderDiscovery(t *testing.T) {
	for _, tc := range []struct{ kind, base, endpoint, model, body string }{
		{"copilot", copilot.ProviderID, copilot.ChatBaseURL, "gpt-5-test", `{"data":[{"id":"gpt-5-test","context_window":128000,"supported_endpoints":["/responses"]}]}`},
		{"codex", codex.ProviderID, codex.CodexBaseURL, "gpt-5-test", `{"models":[{"slug":"gpt-5-test","visibility":"list"}]}`},
		{"grok", xai.ProviderID, xai.BaseURL, "grok-test", `{"data":[{"id":"grok-test","completion_text_token_price":1}]}`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			newTestServer(t, Options{Token: "desktop"})
			original := http.DefaultTransport
			http.DefaultTransport = oauthModelTransport(tc.body)
			t.Cleanup(func() { http.DefaultTransport = original })
			staged, store := secure.NewMemoryStorage(), secure.NewMemoryStorage()
			cred := &providerauth.ProviderCredential{AccessToken: "synthetic", RefreshToken: "renew", Expiry: time.Now().Add(time.Hour)}
			if err := settings.SaveStructuredProviderCredential(staged, tc.base, cred); err != nil {
				t.Fatal(err)
			}
			if err := settings.SaveProviderCredential(store, tc.base, "existing"); err != nil {
				t.Fatal(err)
			}
			for _, suffix := range []string{"-2", "-3"} {
				result, err := discoverAndSaveOAuth(t.Context(), tc.kind, staged, store)
				if err != nil || result["ok"] != true || len(result) != 1 {
					t.Fatalf("unexpected result %v %v", result, err)
				}
				cfg, err := settings.LoadConduitConfig()
				if err != nil {
					t.Fatal(err)
				}
				p := cfg.Providers[cfg.Roles[settings.RoleDefault]]
				if !cfg.OnboardingComplete || cfg.Model != tc.model || p.Model != tc.model || p.Credential != tc.base+suffix || p.BaseURL != tc.endpoint || p.ContextWindow <= 0 {
					t.Fatalf("unexpected active provider %+v", p)
				}
				saved, err := settings.LoadStructuredProviderCredential(store, p.Credential)
				if err != nil || saved.RefreshToken != cred.RefreshToken {
					t.Fatalf("missing refresh token %v", err)
				}
				if tc.kind == "copilot" && len(copilot.ModelEndpoints(saved, p.Model)) != 1 {
					t.Fatal("missing Copilot model routes")
				}
			}
			if v, err := settings.LoadProviderCredential(store, tc.base); err != nil || v != "existing" {
				t.Fatal("overwrote existing credential")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := discoverAndSaveOAuth(ctx, tc.kind, staged, store); err == nil {
				t.Fatal("canceled sign-in succeeded")
			}
			if _, err := settings.LoadProviderCredential(store, tc.base+"-4"); !errors.Is(err, secure.ErrNotFound) {
				t.Fatal("canceled sign-in persisted")
			}
		})
	}
}
