package server

import (
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitContext(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	_, ts := newTestServer(t, Options{})
	dir := t.TempDir()
	query := "/api/context?cwd=" + url.QueryEscape(dir)
	var view gitContext
	get := func() {
		t.Helper()
		view = gitContext{}
		status, body := postJSON(t, ts, http.MethodGet, query, nil, "", &view)
		if status != http.StatusOK {
			t.Fatalf("git context: %d %s", status, body)
		}
	}
	get()
	if view.Repository || view.Changes == nil {
		t.Fatalf("expected no repository: %+v", view)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture: %v, %s", err, out)
		}
	}
	git("init", "-b", "context-test")
	get()
	if !view.Repository || view.Branch != "context-test" || view.Total != 0 {
		t.Fatalf("empty repo: %+v", view)
	}
	for _, name := range []string{"one file", "two"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "one file")
	get()
	if view.Total != 2 || len(view.Changes) != 2 || view.Changes[0] != (contextChange{"one file", "A"}) || view.Changes[1] != (contextChange{"two", "?"}) {
		t.Fatalf("changes: %+v", view)
	}
}

func TestParseGitContext(t *testing.T) {
	raw := "# branch.oid 0123456789\x00# branch.head (detached)\x00" +
		"2 R. N... 100644 100644 100644 hash hash R100 new file\x00? old file\x00" +
		"u UU N... 100644 100644 100644 100644 hash hash hash file\nname\x00" +
		strings.Repeat("? file\x00", 110)
	got := parseGitContext(raw, "")
	if got.Branch != "Detached · 0123456" || got.Total != 112 || len(got.Changes) != maxContextChanges ||
		got.Changes[0] != (contextChange{"new file", "R"}) || got.Changes[1] != (contextChange{"file\nname", "U"}) {
		t.Fatalf("parsed status: %+v", got)
	}
}
