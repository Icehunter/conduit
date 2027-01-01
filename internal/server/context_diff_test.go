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

func TestContextDiff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	_, ts := newTestServer(t, Options{})
	repo := t.TempDir()
	cwd := filepath.Join(repo, "project")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = repo
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, output)
		}
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cwd, path), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	diff := func(path string, want int) contextDiff {
		t.Helper()
		query := "/api/context/diff?" + url.Values{"cwd": {cwd}, "path": {path}}.Encode()
		var view contextDiff
		status, body := postJSON(t, ts, http.MethodGet, query, nil, "", &view)
		if status != want {
			t.Fatalf("%s: got %d, want %d: %.200s", path, status, want, body)
		}
		return view
	}
	git("init", "-b", "main")
	write("file [1]", "before\n")
	write("deleted", "gone\n")
	write("old", "rename me\n")
	write("clean", "unchanged")
	write(".gitignore", "ignored\n")
	git("add", ".")
	if got := diff("deleted", 200); !strings.Contains(got.Staged, "+gone") {
		t.Fatalf("unborn repository: %+v", got)
	}
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "initial")
	git("config", "diff.external", "not-a-real-command")
	write("file [1]", "index\n")
	git("add", "project/file [1]")
	write("file [1]", "worktree\n")
	git("mv", "project/old", "project/new")
	if err := os.Remove(filepath.Join(cwd, "deleted")); err != nil {
		t.Fatal(err)
	}
	write("../outside", "outside")
	write("ignored", "hidden")
	write("untouched item", "demo")
	write("binary", "test\x00data")
	write("large", strings.Repeat("a", 1<<20+1))
	status, err := readGitContext(t.Context(), cwd)
	if err != nil || status.Total != 6 {
		t.Fatalf("status %v %+v", err, status)
	}
	if got := diff("file [1]", 200); !strings.Contains(got.Staged, "-before\n+index") || !strings.Contains(got.Unstaged, "-index\n+worktree") {
		t.Fatalf("tracked: %+v", got)
	}
	if got := diff("new", 200); !strings.Contains(got.Staged, "rename from old") {
		t.Fatalf("renamed: %+v", got)
	}
	if got := diff("deleted", 200); !strings.Contains(got.Unstaged, "-gone") {
		t.Fatalf("deleted: %+v", got)
	}
	if got := diff("untouched item", 200); !got.Untracked || !strings.Contains(got.Unstaged, "+demo\n\\ No newline") {
		t.Fatalf("untracked: %+v", got)
	}
	if got := diff("binary", 200); !got.Binary || got.Unstaged != "" {
		t.Fatalf("binary: %+v", got)
	}
	diff("large", 422)
	for _, path := range []string{"ignored", "clean", "outside", "*", ".git/config"} {
		diff(path, 404)
	}
	for _, path := range []string{"", ".", "/absolute", "../outside", "dir/../outside", "a\x00b"} {
		diff(path, 400)
	}
	if os.Symlink(filepath.Join(repo, "outside"), filepath.Join(cwd, "link")) == nil {
		diff("link", 500)
	}
}
