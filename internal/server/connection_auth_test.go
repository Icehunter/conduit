package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/icehunter/conduit/internal/auth"
)

type connectorTransport func(*http.Request) (*http.Response, error)

func (f connectorTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockConnector(t *testing.T, handler func(*http.Request) (int, string)) {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = connectorTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		if r.Method != http.MethodPost || r.URL.Scheme != "https" || r.FormValue("client_id") != "client" || r.Form.Has("client_secret") {
			t.Error("unexpected connector request")
		}
		status, body := handler(r)
		return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://elsewhere.test/"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
}

func TestConnectionAuthGitHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		count := 0
		mockConnector(t, func(r *http.Request) (int, string) {
			count++
			if count == 1 {
				if r.URL.Path != "/login/device/code" || r.Form.Has("scope") {
					t.Fatal("unexpected device flow")
				}
				return 200, `{"device_code":"private","user_code":"PUBLIC","verification_uri":"https://unexpected.test","expires_in":120,"interval":2}`
			}
			if r.URL.Path != "/login/oauth/access_token" || r.Form.Get("device_code") != "private" {
				t.Fatal("unexpected poll")
			}
			switch count {
			case 2:
				return 200, `{"error":"authorization_pending"}`
			case 3:
				return 200, `{"error":"slow_down"}`
			default:
				return 200, `{"access_token":"approved","expires_in":60}`
			}
		})
		token, err := authorizeConnection(t.Context(), "github", "https://ghe.test", "client", func(raw, code string) {
			if raw != "https://ghe.test/login/device" || code != "PUBLIC" {
				t.Error("unexpected device code or origin")
			}
		})
		if err != nil || token.Access != "approved" || time.Since(start) != 11*time.Second || time.Until(token.Expiry) != time.Minute {
			t.Fatalf("device flow failed: %v", err)
		}
	})
}

func TestConnectionAuthPKCE(t *testing.T) {
	for _, tt := range []struct{ provider, login, exchange, scope string }{
		{"gitlab", "/oauth/authorize", "/oauth/token", "read_api"},
		{"gitea", "/login/oauth/authorize", "/login/oauth/access_token", "read:repository read:user"},
	} {
		t.Run(tt.provider, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			loopback := http.Client{Transport: http.DefaultTransport}
			var challenge string
			const callback = "http://127.0.0.1:17879/callback"
			const server = "https://forge.test:8443/code"
			mockConnector(t, func(r *http.Request) (int, string) {
				if r.URL.String() != server+tt.exchange {
					t.Fatal("wrong token path")
				}
				if r.Form.Get("grant_type") == "refresh_token" {
					if r.Form.Get("refresh_token") != "renew" {
						t.Fatal("wrong refresh token")
					}
					return 200, `{"access_token":"new","refresh_token":"rotated"}`
				}
				if r.Form.Get("code") != "approved" || r.Form.Get("redirect_uri") != callback || auth.S256Challenge(r.Form.Get("code_verifier")) != challenge {
					t.Fatal("invalid exchange")
				}
				return 200, `{"access_token":"access","refresh_token":"renew","expires_in":120}`
			})
			done := make(chan error, 1)
			token, err := authorizeConnection(ctx, tt.provider, server, "client", func(raw, code string) {
				u, err := url.Parse(raw)
				if err != nil {
					t.Fatal(err)
				}
				q := u.Query()
				challenge = q.Get("code_challenge")
				if code != "" || !strings.HasPrefix(raw, server+tt.login+"?") || q.Get("scope") != tt.scope || q.Get("redirect_uri") != callback || q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || challenge == "" {
					t.Fatal("invalid authorization URL")
				}
				go func() {
					req, err := http.NewRequestWithContext(ctx, http.MethodGet, callback+"?code=approved&state="+url.QueryEscape(q.Get("state")), nil)
					if err != nil {
						done <- err
						return
					}
					resp, err := loopback.Do(req)
					if err == nil {
						resp.Body.Close()
					}
					done <- err
				}()
			})
			if err != nil || token.Access != "access" || token.Refresh != "renew" {
				t.Fatalf("authorization failed: %v", err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			renewed, err := refreshConnection(ctx, tt.provider, server, "client", token)
			if err != nil || renewed.Access != "new" || renewed.Refresh != "rotated" {
				t.Fatalf("refresh failed: %v", err)
			}
		})
	}
}

func TestConnectionAuthFailure(t *testing.T) {
	for _, status := range []int{200, 307, 400, 500} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			count := 0
			mockConnector(t, func(r *http.Request) (int, string) {
				count++
				return status, `{"error":"secret","error_description":"secret"}`
			})
			_, err := refreshConnection(t.Context(), "gitlab", "https://gitlab.test", "client", connectionToken{Refresh: "old"})
			if count != 1 || err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatal("redirect or leaked response")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	_, err := authorizeConnection(ctx, "gitlab", "https://gitlab.test", "client", func(string, string) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation result: %v", err)
	}
}
