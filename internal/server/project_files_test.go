package server

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectFiles(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	root := t.TempDir()
	for key, text := range map[string]string{"a.txt": "hello", "binary": "a\x00b", "big": strings.Repeat("x", 1<<19), ".git": "no"} {
		if err := os.WriteFile(filepath.Join(root, key), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status int
		want   string
	}{
		{"", 200, "src"}, {"a.txt", 200, "hello"}, {"src", 200, "[]"}, {"big", 422, ""}, {"binary", 422, ""}, {".git", 404, ""}, {"../outside", 400, ""}, {"src/../a.txt", 400, ""},
	} {
		code, raw := postJSON(t, ts, http.MethodGet, "/api/context/files?cwd="+url.QueryEscape(root)+"&path="+url.QueryEscape(tc.name), nil, "", nil)
		if code != tc.status || !strings.Contains(string(raw), tc.want) {
			t.Errorf("%q got %d %.120s", tc.name, code, raw)
		}
	}
}
