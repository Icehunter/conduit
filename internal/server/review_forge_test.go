package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type reviewTransport func(*http.Request) (*http.Response, error)

func (f reviewTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReviewForge(t *testing.T) {
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	const pr = `[{"number":12,"title":"Fix","user":{"login":"dev"},"head":{"ref":"topic"},"base":{"ref":"main"}}]`
	const mr = `[{"id":567,"iid":12,"title":"Fix","author":{"username":"dev"},"source_branch":"topic","target_branch":"main"}]`
	for _, tc := range []struct{ provider, repo, endpoint, query, diff, header, value, rows string }{
		{"github", "https://github.com/org/repo.git", "https://api.github.com/repos/org/repo/pulls", "?state=open&per_page=100", "/12", "Authorization", "Bearer abc", pr},
		{"github", "https://ghe.test/org/repo/", "https://ghe.test/api/v3/repos/org/repo/pulls", "?state=open&per_page=100", "/12", "Authorization", "Bearer abc", pr},
		{"gitlab", "https://gitlab.com/team/sub/repo", "https://gitlab.com/api/v4/projects/team%2Fsub%2Frepo/merge_requests", "?state=opened&per_page=100", "/12/raw_diffs", "Private-Token", "abc", mr},
		{"gitea", "https://git.test:8443/code/team/repo", "https://git.test:8443/code/api/v1/repos/team/repo/pulls", "?state=open&limit=100", "/12.diff", "Authorization", "token abc", pr},
	} {
		t.Run(tc.repo, func(t *testing.T) {
			const patch = "diff --git a/test b/test\n+hello"
			for _, n := range []int{0, 12} {
				http.DefaultTransport = reviewTransport(func(req *http.Request) (*http.Response, error) {
					suffix, body := tc.query, tc.rows
					if n > 0 {
						suffix, body = tc.diff, patch
					}
					if req.Method != http.MethodGet || req.URL.String() != tc.endpoint+suffix || req.Header.Get(tc.header) != tc.value {
						t.Errorf("unexpected %s request %s", tc.provider, req.URL)
					}
					if n > 0 && tc.provider == "github" && req.Header.Get("Accept") != "application/vnd.github.diff" {
						t.Error("missing diff accept header")
					}
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Link": {`<https://elsewhere.test>; rel="next"`}}, Body: io.NopCloser(strings.NewReader(body))}, nil
				})
				endpoint, err := reviewEndpoint(tc.provider, tc.repo, "")
				if err != nil {
					t.Fatal(err)
				}
				result, err := fetchReview(t.Context(), tc.provider, endpoint, "abc", "token", n)
				if err != nil {
					t.Fatal(err)
				}
				if n == 0 {
					want := reviewItem{Number: 12, Title: "Fix", Author: "dev", Base: "main", Head: "topic"}
					if len(result.Items) != 1 || result.Items[0] != want || !result.Truncated {
						t.Errorf("unexpected list %+v", result)
					}
				} else if result.Diff != patch || result.Truncated {
					t.Errorf("incorrect diff %+v", result)
				}
			}
		})
	}
}

func TestReviewForgeSafety(t *testing.T) {
	for _, repo := range []string{"https://secret@forge.test/a/b", "http://forge.test/a/b", "https://forge.test/a/%2e%2e", "https://forge.test/../b", "https://forge.test/a/b?token=abc", "https://forge.test/a/b#fragment", "https://forge.test:99999/a/b", "https://forge.test/a"} {
		if _, err := reviewEndpoint("gitlab", repo, ""); err == nil {
			t.Errorf("accepted %s", repo)
		}
	}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	for _, code := range []int{http.StatusFound, http.StatusForbidden, http.StatusOK} {
		calls := 0
		http.DefaultTransport = reviewTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Header.Get("Authorization") != "" {
				t.Error("sent unexpected header")
			}
			body := "secret-response"
			if code == http.StatusOK {
				body = "diff --git a/x b/x\n" + strings.Repeat("x", reviewDiffLimit)
			}
			return &http.Response{StatusCode: code, Header: http.Header{"Location": {"https://elsewhere.test"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		res, err := fetchReview(t.Context(), "gitea", "https://example.test/api/v1/repos/a/b/pulls", "", "token", 3)
		if calls != 1 {
			t.Fatal("unexpected redirect")
		}
		if code == http.StatusOK {
			if err != nil || !res.Truncated || len(res.Diff) != reviewDiffLimit {
				t.Errorf("expected bounded diff: %v", err)
			}
		} else if err == nil || strings.Contains(err.Error(), "secret-response") {
			t.Fatalf("unsafe error: %v", err)
		}
	}
}

func TestReviewAccountScope(t *testing.T) {
	const server = "https://code.example:8443/forge"
	for _, tc := range []struct{ provider, repo, approved, want string }{
		{"github", "https://GitHub.com:443/org/proj", "https://github.com", "https://api.github.com/repos/org/proj/pulls"},
		{"github", server + "/owner/proj", server, server + "/api/v3/repos/owner/proj/pulls"},
		{"gitlab", server + "/team/sub/proj", server, server + "/api/v4/projects/team%2Fsub%2Fproj/merge_requests"},
		{"gitea", server + "/owner/proj", server, server + "/api/v1/repos/owner/proj/pulls"},
		{"gitlab", "https://code.example:8443/forge2/team/proj", server, ""},
		{"gitlab", "https://code.example/forge/team/proj", server, ""},
		{"github", "https://github.com.example.org/team/proj", "https://github.com", ""},
		{"gitea", server + "/other/owner/proj", server, ""},
		{"gitea", server + "/../owner/proj", server, ""},
	} {
		t.Run(tc.provider+tc.repo, func(t *testing.T) {
			got, err := reviewEndpoint(tc.provider, tc.repo, tc.approved)
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}
func TestReviewOAuthHeaders(t *testing.T) {
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = reviewTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("PRIVATE-TOKEN") != "" {
			t.Fatal("incorrect authorization scheme")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("[]"))}, nil
	})
	for _, provider := range []string{"github", "gitlab", "gitea"} {
		if _, err := fetchReview(t.Context(), provider, "https://forge.test/list", "test", "oauth", 0); err != nil {
			t.Fatal(err)
		}
	}
}
