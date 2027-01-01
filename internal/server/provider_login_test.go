package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/provider/codex"
	"github.com/icehunter/conduit/internal/provider/copilot"
	"github.com/icehunter/conduit/internal/provider/xai"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
)

// Only the external provider responses are simulated. Loopback callbacks
// use real listeners, and the CLI authorizers perform the exchanges.
type loginTransport struct{}

func (loginTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	var body string
	switch r.URL.Host + r.URL.Path {
	case "github.com/login/device/code":
		body = `{"user_code":"PUBLIC","device_code":"private","verification_uri":"https://github.com/login/device","interval":1}`
	case "github.com/login/oauth/access_token":
		if r.FormValue("device_code") != "private" {
			return nil, errors.New("missing device code")
		}
		body = `{"access_token":"refresh"}`
	case "api.github.com/copilot_internal/v2/token":
		if r.Header.Get("Authorization") != "Bearer refresh" {
			return nil, errors.New("missing GitHub token")
		}
		body = `{"token":"access"}`
	case "auth.openai.com/oauth/token", "auth.x.ai/oauth2/token":
		if r.FormValue("code") != "approved" || r.FormValue("code_verifier") == "" {
			return nil, errors.New("missing callback or verifier")
		}
		body = `{"access_token":"access","refresh_token":"refresh","expires_in":3600}`
	default:
		return nil, fmt.Errorf("unexpected provider host %s", r.URL.Host)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestDesktopProviderAuthorization(t *testing.T) {
	original := http.DefaultTransport
	http.DefaultTransport = loginTransport{}
	t.Cleanup(func() { http.DefaultTransport = original })
	for _, tc := range []struct{ provider, alias, host string }{
		{"copilot", copilot.ProviderID, "github.com"},
		{"codex", codex.ProviderID, "auth.openai.com"},
		{"grok", xai.ProviderID, "auth.x.ai"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			l := &desktopLogin{id: "test", ready: make(chan map[string]string, 1)}
			store := secure.NewMemoryStorage()
			done := make(chan error, 1)
			go func() { done <- l.authorizeProvider(ctx, tc.provider, store) }()
			select {
			case err := <-done:
				if errors.Is(err, syscall.EADDRINUSE) {
					t.Skip("Codex callback port already in use")
				}
				t.Fatalf("ended before browser handoff: %v", err)
			case info := <-l.ready:
				u, err := url.Parse(info["authUrl"])
				if err != nil || u.Host != tc.host || info["id"] != l.id {
					t.Fatal("invalid handoff")
				}
				if tc.provider == "copilot" {
					if info["userCode"] != "PUBLIC" || len(info) != 3 {
						t.Fatal("expected only user-facing code alongside id and URL")
					}
				} else {
					q := u.Query()
					if q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || len(info) != 2 {
						t.Fatal("invalid PKCE handoff")
					}
					callback := q.Get("redirect_uri") + "?code=approved&state=" + url.QueryEscape(q.Get("state"))
					req, err := http.NewRequestWithContext(ctx, http.MethodGet, callback, nil)
					if err != nil {
						t.Fatal(err)
					}
					client := &http.Client{Transport: original}
					res, err := client.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					res.Body.Close()
				}
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			cred, err := settings.LoadStructuredProviderCredential(store, tc.alias)
			if err != nil || cred.AccessToken != "access" || cred.RefreshToken != "refresh" {
				t.Fatal("missing staged credential")
			}
		})
	}
}

func TestProviderLoginCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	l := &desktopLogin{id: "test", ready: make(chan map[string]string, 1)}
	if result, err := l.providerLogin(ctx, "grok"); !errors.Is(err, context.Canceled) || result != nil {
		t.Fatalf("cancelled login: %v %v", result, err)
	}
}
