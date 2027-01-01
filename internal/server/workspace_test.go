package server

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/icehunter/conduit/internal/globalconfig"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceActions(t *testing.T) {
	s, ts := newTestServer(t, Options{})
	cwd := s.cwd
	path := filepath.Join(cwd, "note.txt")
	if err := os.WriteFile(path, []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	action := func(a workspaceAction, want int) string {
		t.Helper()
		a.Cwd = cwd
		var result struct {
			Output string `json:"output"`
		}
		status, body := postJSON(t, ts, http.MethodPost, "/api/context/action", a, "", &result)
		if status != want {
			t.Fatalf("%s status %d, want %d: %s", a.Action, status, want, body)
		}
		return result.Output
	}
	if out := action(workspaceAction{Action: "terminal", Text: "pwd", Confirmed: true}, 200); out != cwd {
		t.Fatalf("pwd: %s", out)
	}
	action(workspaceAction{Action: "terminal", Text: "pwd; ls", Confirmed: true}, 409)
	base := "base"
	save := workspaceAction{Path: "note.txt", Expected: &base, Action: "save", Text: "edited"}
	action(save, 400)
	save.Confirmed = true
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := save.run(ctx, cwd); err == nil {
		t.Fatal("allowed canceled edit")
	}
	action(save, 200)
	action(save, 409)
	save.Path = "../note.txt"
	action(save, 409)
	if err := os.Symlink(path, filepath.Join(cwd, "link")); err == nil {
		save.Path = "link"
		value := "edited"
		save.Expected = &value
		action(save, 409)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = cwd
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("add", "note.txt")
	git("-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "base")
	if err := os.WriteFile(path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	diff := func() contextDiff {
		t.Helper()
		var d contextDiff
		status, body := postJSON(t, ts, http.MethodGet, "/api/context/diff?cwd="+url.QueryEscape(cwd)+"&path=note.txt", nil, "", &d)
		if status != 200 {
			t.Fatalf("diff: %s", body)
		}
		return d
	}
	d := diff()
	stage := workspaceAction{Action: "stage", Path: "note.txt", Expected: &d.Unstaged, Confirmed: true}
	action(stage, 200)
	action(stage, 409)
	d = diff()
	stage.Action = "unstage"
	stage.Expected = &d.Staged
	action(stage, 200)
	if git("show", ":note.txt") != "edited" {
		t.Fatal("index did not revert")
	}
	head := git("rev-parse", "HEAD")
	tree := action(workspaceAction{Action: "worktree", Expected: &head, Confirmed: true}, 200)
	data, err := os.ReadFile(filepath.Join(tree, "note.txt"))
	if err != nil || string(data) != "edited" {
		t.Fatalf("worktree: %q, %v", data, err)
	}
}

func TestWorkspaceShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Bash tool is unavailable on Windows")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("Bash unavailable")
	}
	t.Setenv("CLAUDE_CODE_SANDBOXED", "")
	const token = "fixture"
	s, ts := newTestServer(t, Options{Token: token})
	cwd, err := filepath.EvalSymlinks(s.cwd)
	if err != nil {
		t.Fatal(err)
	}
	a := workspaceAction{Action: "shell", Cwd: cwd, Text: "printf 'one-off' > shell-result; cat shell-result", Confirmed: true}
	check := func(want int) string {
		t.Helper()
		var result struct {
			Output string `json:"output"`
		}
		status, body := postJSON(t, ts, http.MethodPost, "/api/context/action", a, token, &result)
		if status != want {
			t.Fatalf("status %d, want %d: %s", status, want, body)
		}
		return result.Output
	}
	check(409)
	if err := globalconfig.SetTrusted(cwd); err != nil {
		t.Fatal(err)
	}
	a.Confirmed = false
	check(400)
	if _, err := os.Stat(filepath.Join(cwd, "shell-result")); !os.IsNotExist(err) {
		t.Fatal("unexpected shell execution")
	}
	a.Confirmed = true
	if out := check(200); out != "one-off" {
		t.Fatalf("command output %q", out)
	}
	if data, err := os.ReadFile(filepath.Join(cwd, "shell-result")); err != nil || string(data) != "one-off" {
		t.Fatalf("working directory: %v %q", err, data)
	}
	a.Text = "sleep 60"
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := a.run(ctx, cwd); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("command cancellation: %v", err)
	}
	a.Text = "printf 'hello'"
	if err := os.MkdirAll(filepath.Join(cwd, ".claude"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".claude", "settings.json"), []byte(`{"permissions":{"deny":["Bash"]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	check(409)
}
