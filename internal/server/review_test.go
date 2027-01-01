package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/secure"
)

func TestReviewConnection(t *testing.T) {
	s, _ := newTestServer(t, Options{Token: "desktop"})
	const repo = "https://git.example.org/team/project"
	calls := 0
	v := reviewService{store: secure.NewMemoryStorage(), fetch: func(_ context.Context, provider, endpoint, token, method string, number int) (reviewResult, error) {
		calls++
		if endpoint != "https://git.example.org/api/v1/repos/team/project/pulls" || method != "token" || provider != "gitea" {
			t.Fatal("unexpected repository")
		}
		if token == "denied" {
			return reviewResult{}, errors.New("denied")
		}
		if token != "private-value" {
			t.Fatal("missing saved credential")
		}
		if number == 7 {
			return reviewResult{Diff: "diff --git a/file b/file"}, nil
		}
		return reviewResult{Items: []reviewItem{{Number: 7, Title: "Test change"}}}, nil
	}}
	other := t.TempDir()
	for _, tc := range []struct {
		name, action, cwd, target, token string
		number, status                   int
		want                             string
	}{
		{"initial", "", "", "", "", 0, 200, `"connected":false`},
		{"connect", "connect", "", repo, "private-value", 0, 200, "Test change"},
		{"restore", "", "", "", "", 0, 200, repo},
		{"other project", "", other, "", "", 0, 200, `"connected":false`},
		{"reject mismatch", "list", "", "https://other.example/a/b", "", 0, 409, "changed"},
		{"reject bad number", "diff", "", repo, "", 0, 400, "invalid"},
		{"failed replacement", "connect", "", repo, "denied", 0, 502, "denied"},
		{"list", "list", "", repo, "", 0, 200, "Test change"},
		{"diff", "diff", "", repo, "", 7, 200, "diff --git"},
		{"disconnect", "disconnect", "", repo, "", 0, 200, ""},
		{"removed", "list", "", repo, "", 0, 409, "changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/review?cwd="+url.QueryEscape(tc.cwd), nil)
			if tc.action != "" {
				data, err := json.Marshal(map[string]any{"provider": "gitea", "repo": tc.target, "action": tc.action, "token": tc.token, "number": tc.number, "cwd": tc.cwd})
				if err != nil {
					t.Fatal(err)
				}
				r = httptest.NewRequest(http.MethodPost, "/api/review", strings.NewReader(string(data)))
			}
			w := httptest.NewRecorder()
			v.handle(s, w, r)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) || strings.Contains(w.Body.String(), "private-value") {
				t.Fatalf("unexpected review response %d", w.Code)
			}
		})
	}
	if calls != 4 {
		t.Fatalf("unexpected service calls: %d", calls)
	}
}

func TestReviewSavedAccount(t *testing.T) {
	s, _ := newTestServer(t, Options{Token: "desktop"})
	accounts := secure.NewMemoryStorage()
	s.connections.store = accounts
	projects := secure.NewMemoryStorage()
	const host = "https://git.example.org:8443/code"
	const repo = host + "/org/sub/repo"
	add := func(token string) {
		t.Helper()
		entry := savedConnection{connectionInfo: connectionInfo{ID: "test-account", Provider: "gitlab", Server: host, Method: "oauth"}, Token: connectionToken{Access: token}}
		raw, err := json.Marshal([]savedConnection{entry})
		if err != nil {
			t.Fatal(err)
		}
		if err := accounts.Set("connections", connectionKey, raw); err != nil {
			t.Fatal(err)
		}
	}
	add("private-first")
	calls := 0
	v := reviewService{store: projects, fetch: func(_ context.Context, provider, endpoint, token, method string, number int) (reviewResult, error) {
		calls++
		if provider != "gitlab" || method != "oauth" || endpoint != host+"/api/v4/projects/org%2Fsub%2Frepo/merge_requests" || number != 0 {
			t.Fatal("unexpected review destination")
		}
		if (calls == 1 && token != "private-first") || (calls == 2 && token != "private-new") {
			t.Fatal("stale account credential")
		}
		return reviewResult{}, nil
	}}
	check := func(action, target, id, token string, status int) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"provider": "gitlab", "repo": target, "action": action, "connectionId": id, "token": token})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/api/review", strings.NewReader(string(body)))
		if action == "" {
			r = httptest.NewRequest(http.MethodGet, "/api/review", nil)
		}
		w := httptest.NewRecorder()
		v.handle(s, w, r)
		if w.Code != status || strings.Contains(w.Body.String(), "private-") {
			t.Fatalf("unexpected %s status %d", action, w.Code)
		}
		if action == "" && !strings.Contains(w.Body.String(), `"connectionId":"test-account"`) {
			t.Fatal("missing account reference")
		}
	}
	check("connect", repo, "test-account", "private-token", 400)
	check("connect", "https://other.example.org/code/org/repo", "test-account", "", 400)
	check("connect", repo, "test-account", "", 200)
	check("", "", "", "", 200)
	raw, err := projects.Get(reviewServiceName, fmt.Sprintf("review-%x", sha256.Sum256([]byte(s.cwd))))
	if err != nil || !strings.Contains(string(raw), "test-account") || strings.Contains(string(raw), "private-") {
		t.Fatal("expected an account reference only")
	}
	add("private-new")
	check("list", repo, "other-account", "", 409)
	check("list", repo, "test-account", "", 200)
	if err := accounts.Delete("connections", connectionKey); err != nil {
		t.Fatal(err)
	}
	check("list", repo, "test-account", "", 409)
	check("disconnect", repo, "test-account", "", 200)
	if calls != 2 {
		t.Fatalf("unexpected fetch count %d", calls)
	}
}
