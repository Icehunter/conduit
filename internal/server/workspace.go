package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/rtk"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
	"github.com/icehunter/conduit/internal/tools/bashtool"
)

// Shell execution has a distinct action and requires a trusted checkout,
// authenticated sidecar, explicit user decision and the project's tool gate.
type workspaceAction struct {
	Cwd       string  `json:"cwd"`
	Action    string  `json:"action"`
	Path      string  `json:"path"`
	Expected  *string `json:"expected"`
	Text      string  `json:"text"`
	Confirmed bool    `json:"confirmed"`
	Hunk      int     `json:"hunk,omitempty"`
}

func (s *Server) handleWorkspaceAction(w http.ResponseWriter, r *http.Request) {
	var a workspaceAction
	if !decodeJSON(w, r, &a) {
		return
	}
	cwd, err := s.projectDir(a.Cwd)
	if err != nil || a.Cwd == "" || !filepath.IsAbs(a.Cwd) || !a.Confirmed {
		writeError(w, 400, "invalid_request", "Choose a project and confirm the action.")
		return
	}
	if a.Action == "shell" {
		if s.opts.Token == "" {
			writeError(w, 403, "forbidden", "Shell requires an authenticated desktop connection.")
			return
		}
		resolved, resolveErr := filepath.EvalSymlinks(cwd)
		if resolveErr != nil {
			writeError(w, 409, "workspace", "Cannot resolve project.")
			return
		}
		cwd = resolved
	}
	timeout := 10 * time.Second
	if a.Action == "shell" {
		timeout = 65 * time.Second
	}
	if a.Action == "worktree" {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	stop := context.AfterFunc(s.runCtx, cancel)
	defer stop()
	if a.Action != "terminal" {
		if !s.workspaceMu.TryLock() {
			writeError(w, 409, "busy", "Another workspace change is in progress.")
			return
		}
		defer s.workspaceMu.Unlock()
	}
	output, err := a.run(ctx, cwd)
	if err != nil {
		writeError(w, 409, "workspace", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]string{"output": output})
}

func (a workspaceAction) run(ctx context.Context, cwd string) (string, error) {
	cfg, err := settings.Load(cwd)
	if err != nil {
		return "", errors.New("cannot read project policy")
	}
	state, _, err := settings.LoadConduitProjectState(cwd)
	if err != nil {
		return "", errors.New("cannot read tool policy")
	}
	gate := permissions.New(cwd, nil, permissions.Mode(cfg.DefaultMode), cfg.Allow, cfg.Deny, cfg.Ask)
	allowed := func(name, input string) bool {
		return !slices.Contains(state.DesktopTools.Disabled, name) && gate.Check(name, input) != permissions.DecisionDeny
	}
	denied := errors.New("project policy does not allow this action")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if a.Action == "shell" {
		if !a.Confirmed || a.Text == "" || len(a.Text) > 8192 || strings.ContainsRune(a.Text, 0) || !allowed("Bash", a.Text) {
			return "", denied
		}
		trusted, trustErr := globalconfig.IsTrusted(cwd)
		if trustErr != nil || !trusted {
			return "", errors.New("trust this project in the Conduit CLI before running shell commands")
		}
		raw, marshalErr := json.Marshal(bashtool.Input{Command: a.Text, Timeout: 60000})
		if marshalErr != nil {
			return "", fmt.Errorf("encode command: %w", marshalErr)
		}
		result, runErr := bashtool.New(nil).Execute(tool.WithCwd(ctx, cwd), raw)
		if runErr != nil {
			return "", fmt.Errorf("run command: %w", runErr)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var body strings.Builder
		for _, block := range result.Content {
			body.WriteString(block.Text)
		}
		output, _ := rtk.RedactSecrets(body.String())
		if result.IsError {
			return "Command failed\n" + output, nil
		}
		return output, nil
	}
	if a.Action == "terminal" {
		if !allowed("Bash", a.Text) {
			return "", denied
		}
		return inspectProject(ctx, cwd, a.Text)
	}
	if a.Expected == nil {
		return "", errors.New("missing revision")
	}
	if a.Action == "save" {
		if !allowed("Edit", filepath.Join(cwd, a.Path)) || permissions.IsProtectedPath(cwd, a.Path) {
			return "", denied
		}
		return "", saveWorkspaceFile(ctx, cwd, a.Path, *a.Expected, a.Text)
	}
	view, err := readGitContext(ctx, cwd)
	if err != nil || !view.Repository {
		return "", errors.New("cannot inspect repository")
	}
	if a.Action == "worktree" {
		if !allowed("Bash", "git worktree add") || !allowed("EnterWorktree", "") {
			return "", denied
		}
		if view.Head == "" || view.Head != *a.Expected {
			return "", staleWorkspace
		}
		return addWorkspaceTree(ctx, cwd, view.Head)
	}
	if !validChangePath(a.Path) || strings.Contains(a.Path, "\\") {
		return "", errors.New("invalid path")
	}
	action, partial := strings.CutSuffix(a.Action, "-hunk")
	if (partial && a.Hunk <= 0) || (!partial && a.Hunk != 0) {
		return "", staleWorkspace
	}
	var args []string
	switch action {
	case "stage":
		args = []string{"add", "--", a.Path}
	case "unstage":
		args = []string{"restore", "--staged", "--", a.Path}
	default:
		return "", errors.New("unknown workspace action")
	}
	if !allowed("Bash", "git "+strings.Join(args, " ")) {
		return "", denied
	}
	for _, item := range view.Changes {
		if item.Path != a.Path || strings.ContainsAny(item.Status, "URC") {
			continue
		}
		var diff contextDiff
		if item.Status == "?" {
			diff, err = untrackedPatch(cwd, a.Path)
		} else {
			diff, err = trackedPatch(ctx, cwd, a.Path, "")
		}
		current := diff.Unstaged
		if action == "unstage" {
			current = diff.Staged
		}
		if err != nil || current == "" || current != *a.Expected || !utf8.ValidString(current) || strings.Contains(current, "Binary files ") {
			return "", staleWorkspace
		}
		if partial {
			if !allowed("Bash", "git apply --cached") {
				return "", denied
			}
			return "", applyWorkspaceHunk(ctx, cwd, current, a.Hunk, action == "unstage")
		}
		if _, err = runContextGit(ctx, cwd, args...); err != nil {
			return "", errors.New("could not update the index. Refresh and check the repository")
		}
		return "", nil
	}
	return "", staleWorkspace
}

var staleWorkspace = errors.New("this revision changed or is unsupported. Refresh before trying again")

// A command palette backed by a fixed argv set, with no shell expansion.
func inspectProject(ctx context.Context, cwd, command string) (string, error) {
	switch command {
	case "pwd":
		return cwd, nil
	case "ls":
		entries, err := os.ReadDir(cwd)
		if err != nil {
			return "", errors.New("cannot list folder")
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), ".") {
				names = append(names, e.Name())
			}
		}
		return strings.Join(names, "\n"), nil
	case "git status":
		return runContextGit(ctx, cwd, "status", "--short", "--branch", "--", ".")
	case "git log":
		return runContextGit(ctx, cwd, "log", "--oneline", "-20", "--", ".")
	case "git branch":
		return runContextGit(ctx, cwd, "branch", "--list")
	case "git worktree list":
		return runContextGit(ctx, cwd, "worktree", "list")
	default:
		return "", errors.New("use pwd, ls, git status, git log, git branch or git worktree list")
	}
}

func addWorkspaceTree(ctx context.Context, cwd, head string) (string, error) {
	prefix, err := runContextGit(ctx, cwd, "rev-parse", "--show-prefix")
	if err != nil || strings.TrimSpace(prefix) != "" {
		return "", errors.New("choose the repository root before adding a worktree")
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return "", fmt.Errorf("open workspace: %w", err)
	}
	defer func() { _ = root.Close() }()
	for _, folder := range []string{".conduit", ".conduit/worktrees"} {
		if err := root.Mkdir(folder, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("make worktree directory: %w", err)
		}
		info, err := root.Lstat(folder)
		if err != nil || !info.IsDir() {
			return "", errors.New("invalid worktree directory")
		}
	}
	target := filepath.Join(".conduit", "worktrees", api.NewUUID())
	if _, err := runContextGit(ctx, cwd, "-c", "core.hooksPath="+os.DevNull, "worktree", "add", "--detach", target, head); err != nil {
		return "", fmt.Errorf("create worktree: %w", err)
	}
	return filepath.Join(cwd, target), nil
}

// Replace an existing regular text file through a rooted sibling, avoiding
// partial writes and writes through links. Reject stale editor buffers.
func saveWorkspaceFile(ctx context.Context, cwd, path, expected, text string) error {
	const limit = 256 << 10
	if !validChangePath(path) || strings.Contains(path, "\\") || len(text) > limit || strings.ContainsRune(text, 0) {
		return errors.New("choose UTF-8 project text up to 256 KiB")
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return fmt.Errorf("open workspace: %w", err)
	}
	defer func() { _ = root.Close() }()
	var current string
	var info os.FileInfo
	for _, part := range strings.Split(path, "/") {
		current = filepath.Join(current, part)
		info, err = root.Lstat(current)
		if err != nil || strings.EqualFold(part, ".git") || info.Mode()&os.ModeSymlink != 0 {
			return staleWorkspace
		}
	}
	if !info.Mode().IsRegular() || info.Size() > limit || info.Mode().Perm()&0200 == 0 {
		return staleWorkspace
	}
	f, err := root.Open(current)
	if err != nil {
		return staleWorkspace
	}
	old, err := io.ReadAll(io.LimitReader(f, limit+1))
	_ = f.Close()
	if err != nil || len(old) > limit || !utf8.Valid(old) || strings.ContainsRune(expected, 0) || string(old) != expected {
		return staleWorkspace
	}
	tmp := filepath.Join(filepath.Dir(current), ".conduit-edit-"+api.NewUUID())
	out, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("open edit: %w", err)
	}
	defer func() { _ = root.Remove(tmp) }()
	if _, err = out.WriteString(text); err == nil {
		err = out.Chmod(info.Mode().Perm())
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("save edit: %w", err)
	}
	latest, err := root.Lstat(current)
	if err != nil || !os.SameFile(info, latest) || info.Size() != latest.Size() || !info.ModTime().Equal(latest.ModTime()) {
		return staleWorkspace
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err = root.Rename(tmp, current); err != nil {
		return fmt.Errorf("replace file: %w", err)
	}
	return nil
}
