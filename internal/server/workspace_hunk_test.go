package server

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceHunks(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = srv.cwd
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-b", "main")
	cwd := filepath.Join(srv.cwd, "project")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	name := "file [1].txt"
	path := filepath.Join(cwd, name)
	const base = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\neleven\ntwelve"
	first := strings.Replace(base, "two", "added\nreplacement", 1)
	last := strings.Replace(base, "eleven", "other", 1)
	both := strings.Replace(first, "eleven", "other", 1)
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(base)
	git("add", "project")
	git("-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "base")
	git("config", "diff.noprefix", "true")
	write(both)
	diff := func() contextDiff {
		t.Helper()
		d, err := trackedPatch(t.Context(), cwd, name, "")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	check := func(action, expected string, hunk int, status int, want string) {
		t.Helper()
		a := map[string]any{"action": action + "-hunk", "cwd": cwd, "path": name, "expected": expected, "confirmed": true, "hunk": hunk}
		if code, data := postJSON(t, ts, http.MethodPost, "/api/context/action", a, "", nil); code != status {
			t.Fatalf("%s hunk %d got %d want %d %s", action, hunk, code, status, data)
		}
		if got := git("show", ":project/"+name); got != want {
			t.Fatalf("index %q want %q", got, want)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != both {
			t.Fatalf("working copy modified: %v %q", err, data)
		}
	}
	initial := diff().Unstaged
	check("stage", initial, 0, 409, base)
	check("stage", initial, 3, 409, base)
	check("stage", initial+"\n+extra", 1, 409, base)
	check("stage", initial, 2, 200, last)
	check("stage", initial, 1, 409, last)
	check("stage", diff().Unstaged, 1, 200, both)
	staged := diff().Staged
	check("unstage", staged, 2, 200, first)
	check("unstage", staged, 1, 409, first)
	check("unstage", diff().Staged, 1, 200, base)
}
