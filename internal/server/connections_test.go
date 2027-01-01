package server

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/secure"
)

func TestConnectionAccounts(t *testing.T) {
	s, ts := newTestServer(t, Options{Token: "desktop"})
	s.connections.store = secure.NewMemoryStorage()
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = connectorTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme == "http" {
			return original.RoundTrip(r)
		}
		body := `{"id":1,"login":"alex"}`
		status := http.StatusOK
		switch r.URL.Host + r.URL.Path {
		case "api.github.com/user":
			switch r.Header.Get("Authorization") {
			case "Bearer secret-2":
				body = `{"id":2,"login":"sam"}`
			case "Bearer secret-bad":
				status = http.StatusUnauthorized
				body = "secret-bad"
			case "Bearer secret-1", "Bearer secret-replaced":
			default:
				t.Error("unexpected GitHub authorization")
			}
		case "example.test:8443/git/api/v4/user":
			if r.Header.Get("PRIVATE-TOKEN") != "secret-3" {
				t.Error("missing GitLab credential")
			}
			body = `{"id":1,"username":"alex"}`
		case "gitea.test/api/v1/user":
			if r.Header.Get("Authorization") != "token secret-4" {
				t.Error("missing Gitea credential")
			}
		default:
			t.Error("unexpected service URL")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	request := func(body any, want int) []connectionInfo {
		t.Helper()
		var out any
		var rows []connectionInfo
		method := http.MethodPost
		if body == nil {
			method = http.MethodGet
			out = &rows
		}
		status, data := postJSON(t, ts, method, "/api/connections", body, "desktop", out)
		if status != want || strings.Contains(string(data), "secret-") {
			t.Fatalf("unexpected status %d (want %d) or credential leaked", status, want)
		}
		return rows
	}
	for _, tc := range []struct {
		provider, server, token string
		status                  int
	}{
		{"github", "https://GitHub.com:443/", "secret-1", 200},
		{"github", "https://github.com", "secret-2", 200},
		{"gitlab", "https://example.test:8443/git/", "secret-3", 200},
		{"gitea", "https://gitea.test", "secret-4", 200},
		{"github", "https://github.com", "secret-bad", 400},
		{"gitlab", "http://example.test", "secret-3", 400},
		{"gitea", "https://example.test/../code", "secret-4", 400},
		{"github", "https://user@github.com", "secret-1", 400},
	} {
		request(map[string]string{"action": "add", "provider": tc.provider, "server": tc.server, "token": tc.token}, tc.status)
	}
	rows := request(nil, 200)
	if len(rows) != 4 || rows[1].Login != "sam" || rows[2].Server != "https://example.test:8443/git" {
		t.Fatal("expected four distinct accounts")
	}
	id := rows[0].ID
	request(map[string]string{"action": "add", "provider": "github", "server": "https://github.com", "token": "secret-replaced"}, 200)
	server, token, method, err := s.connections.credential(t.Context(), id, "github")
	if err != nil || server != "https://github.com" || token != "secret-replaced" || method != "token" || len(request(nil, 200)) != 4 {
		t.Fatal("reconnection lost the project binding")
	}
	if _, _, _, err = s.connections.credential(t.Context(), id, "gitlab"); !errors.Is(err, missingConnection) {
		t.Fatal("cross-service credential reuse")
	}
	request(map[string]string{"action": "remove", "id": id}, 200)
	if _, _, _, err = s.connections.credential(t.Context(), id, "github"); !errors.Is(err, missingConnection) || len(request(nil, 200)) != 3 {
		t.Fatal("account removal failed")
	}
}

func TestConnectionRotatesOnce(t *testing.T) {
	newTestServer(t, Options{Token: "desktop"})
	s := connectionStore{store: secure.NewMemoryStorage()}
	calls := 0
	mockConnector(t, func(r *http.Request) (int, string) {
		calls++
		if r.FormValue("refresh_token") != "previous" {
			t.Fatal("invalid refresh")
		}
		return 200, `{"access_token":"renewed","refresh_token":"next","expires_in":3600}`
	})
	err := s.edit(t.Context(), func([]savedConnection) ([]savedConnection, error) {
		return []savedConnection{{connectionInfo: connectionInfo{ID: "a", Server: "https://gitlab.com", Provider: "gitlab", ClientID: "client", Method: "oauth"}, Token: connectionToken{Refresh: "previous", Expiry: time.Now()}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_, token, _, err := s.credential(t.Context(), "a", "gitlab")
		if err != nil || token != "renewed" {
			t.Fatal("refresh failed")
		}
	}
	if calls != 1 {
		t.Fatal("duplicate refresh")
	}
}
