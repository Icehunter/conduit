package server

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// Use only the fresh Git diff, never a patch constructed by the webview.
// Limit selection to modifications to a single regular file. File creation,
// removal, rename, mode and type changes are whole-file operations.
func applyWorkspaceHunk(ctx context.Context, cwd, current string, number int, reverse bool) error {
	if number < 1 || strings.Contains(current, "\ndiff --git ") {
		return staleWorkspace
	}
	parts := strings.Split(current, "\n@@ -")
	header := strings.Split(parts[0], "\n")
	if number >= len(parts) || len(header) != 4 ||
		!strings.HasPrefix(header[0], "diff --git ") ||
		!strings.HasPrefix(header[1], "index ") ||
		!(strings.HasSuffix(header[1], " 100644") || strings.HasSuffix(header[1], " 100755")) ||
		!strings.HasPrefix(header[2], "--- ") ||
		!strings.HasPrefix(header[3], "+++ ") {
		return staleWorkspace
	}
	// Git locates a patch by its destination offset. Earlier hunks may add or
	// delete lines. When omitted, both sides must use the current index offset.
	oldRange, rest, ok := strings.Cut(parts[number], " +")
	if !ok {
		return staleWorkspace
	}
	newRange, body, ok := strings.Cut(rest, " @@")
	if !ok {
		return staleWorkspace
	}
	oldStart, _, _ := strings.Cut(oldRange, ",")
	newStart, _, _ := strings.Cut(newRange, ",")
	if reverse {
		oldRange = newStart + oldRange[len(oldStart):]
	} else {
		newRange = oldStart + newRange[len(newStart):]
	}
	patch := parts[0] + "\n@@ -" + oldRange + " +" + newRange + " @@" + body
	if number+1 < len(parts) {
		patch += "\n"
	}
	prefix, err := runContextGit(ctx, cwd, "rev-parse", "--show-prefix")
	if err != nil {
		return staleWorkspace
	}
	args := []string{"--no-pager", "-c", "core.fsmonitor=false", "apply", "--cached", "--whitespace=nowarn"}
	if dir := strings.TrimSuffix(strings.TrimSuffix(prefix, "\n"), "/"); dir != "" {
		if !validChangePath(dir) {
			return staleWorkspace
		}
		args = append(args, "--directory="+dir)
	}
	if reverse {
		args = append(args, "--reverse")
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = cwd
	cmd.Stdin = strings.NewReader(patch)
	cmd.WaitDelay = 250 * time.Millisecond
	cmd.Env = append(cmd.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1")
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("cannot apply this hunk. Refresh Git status and try again")
	}
	return nil
}
