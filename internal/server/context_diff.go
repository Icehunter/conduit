package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

type contextDiff struct {
	Staged    string `json:"staged"`
	Unstaged  string `json:"unstaged"`
	Untracked bool   `json:"untracked,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
}

func (s *Server) handleContextDiff(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	cwd, err := s.projectDir(q.Get("cwd"))
	path := q.Get("path")
	if err != nil || !validChangePath(path) {
		writeError(w, http.StatusBadRequest, "invalid_request", "Choose a changed file inside the project")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	// Resolve status here rather than trusting the client to declare an
	// arbitrary path untracked (including ignored and internal Git files).
	view, err := readGitContext(ctx, cwd)
	if err != nil {
		writeGitFailure(w, err)
		return
	}
	for _, file := range view.Changes {
		if file.Path != path {
			continue
		}
		var result contextDiff
		if file.Status == "?" {
			result, err = untrackedPatch(cwd, path)
		} else {
			result, err = trackedPatch(ctx, cwd, path, view.sources[path])
		}
		if err != nil {
			writeGitFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "This file is no longer in the change list. Refresh Git status.")
}

func validChangePath(path string) bool {
	return path != "." && fs.ValidPath(path) && filepath.IsLocal(path) && !strings.ContainsRune(path, 0) && filepath.ToSlash(path) == path
}

func trackedPatch(ctx context.Context, cwd, path, source string) (contextDiff, error) {
	args := make([]string, 0, 11)
	args = append(args, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--relative", "--src-prefix=a/", "--dst-prefix=b/", "--ignore-submodules=all", "--unified=3")
	work, err := runContextGit(ctx, cwd, append(args, "--", path)...)
	if err != nil {
		return contextDiff{}, err
	}
	staged := append(args, "--cached", "--", path)
	if validChangePath(source) {
		staged = append(staged, source)
	}
	index, err := runContextGit(ctx, cwd, staged...)
	if err != nil {
		return contextDiff{}, err
	}
	return contextDiff{Staged: index, Unstaged: work}, nil
}

// Read untracked additions through a rooted handle. Avoid --no-index, which
// accepts directories, special files and paths outside the repository.
func untrackedPatch(cwd, path string) (contextDiff, error) {
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return contextDiff{}, fmt.Errorf("open project: %w", err)
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(path)
	if err != nil {
		return contextDiff{}, fmt.Errorf("inspect addition: %w", err)
	}
	if !info.Mode().IsRegular() {
		return contextDiff{}, fmt.Errorf("untracked file must be regular")
	}
	file, err := root.Open(path)
	if err != nil {
		return contextDiff{}, fmt.Errorf("open addition: %w", err)
	}
	defer file.Close()
	const maxSize = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return contextDiff{}, fmt.Errorf("read addition: %w", err)
	}
	if len(data) > maxSize {
		return contextDiff{}, errLargeGitOutput
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return contextDiff{Untracked: true, Binary: true}, nil
	}
	if len(data) == 0 {
		return contextDiff{Untracked: true}, nil
	}
	text := strings.TrimSuffix(string(data), "\n")
	var patch strings.Builder
	fmt.Fprintf(&patch, "@@ -0,0 +1,%d @@\n", 1+strings.Count(text, "\n"))
	for line := range strings.SplitSeq(text, "\n") {
		patch.WriteByte('+')
		patch.WriteString(line)
		patch.WriteByte('\n')
	}
	if data[len(data)-1] != '\n' {
		patch.WriteString("\\ No newline at end of file\n")
	}
	return contextDiff{Untracked: true, Unstaged: patch.String()}, nil
}
