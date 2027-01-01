package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

const maxContextChanges = 100

type contextChange struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type gitContext struct {
	Head       string          `json:"head,omitempty"`
	Repository bool            `json:"repository"`
	Branch     string          `json:"branch"`
	Upstream   string          `json:"upstream,omitempty"`
	Changes    []contextChange `json:"changes"`
	Total      int             `json:"total"`
	sources    map[string]string
}

func (s *Server) registerContext(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/context", s.handleContext)
	mux.HandleFunc("GET /api/context/diff", s.handleContextDiff)
}

func (s *Server) handleContext(w http.ResponseWriter, r *http.Request) {
	cwd, err := s.projectDir(r.URL.Query().Get("cwd"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	view, err := readGitContext(ctx, cwd)
	if err != nil {
		writeGitFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

var errLargeGitOutput = errors.New("git output too large")
var errNoRepository = errors.New("not a git repository")

func writeGitFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		writeError(w, http.StatusGatewayTimeout, "timeout", "Git timed out")
	case errors.Is(err, exec.ErrNotFound):
		writeError(w, http.StatusServiceUnavailable, "git", "Git is not installed")
	case errors.Is(err, errLargeGitOutput):
		writeError(w, http.StatusUnprocessableEntity, "git", "Too many changes to display")
	default:
		writeError(w, http.StatusInternalServerError, "git", "Could not read Git changes")
	}
}

func runContextGit(ctx context.Context, cwd string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "--literal-pathspecs", "--no-pager", "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = cwd
	cmd.WaitDelay = 250 * time.Millisecond
	cmd.Env = append(cmd.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1")
	var stdout, stderr statusBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case stdout.overflow || stderr.overflow:
			return "", errLargeGitOutput
		case strings.Contains(stderr.String(), "not a git repository"):
			return "", errNoRepository
		default:
			return "", fmt.Errorf("read Git changes: %w", err)
		}
	}
	return stdout.String(), nil
}

func readGitContext(ctx context.Context, cwd string) (gitContext, error) {
	// Porcelain paths start at the repository root, even for a nested project.
	prefix, err := runContextGit(ctx, cwd, "rev-parse", "--show-prefix")
	if errors.Is(err, errNoRepository) {
		return gitContext{Changes: []contextChange{}}, nil
	}
	if err != nil {
		return gitContext{}, err
	}
	data, err := runContextGit(ctx, cwd, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all", "--ignore-submodules=all", "--", ".")
	if err != nil {
		return gitContext{}, err
	}
	return parseGitContext(data, strings.TrimSuffix(prefix, "\n")), nil
}

// Limit the child process output as well as the number of visible rows.
type statusBuffer struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *statusBuffer) String() string { return b.buf.String() }

func (b *statusBuffer) Write(data []byte) (int, error) {
	if b.buf.Len()+len(data) > 2<<20 {
		b.overflow = true
		return 0, errLargeGitOutput
	}
	return b.buf.Write(data)
}

// Porcelain v2 -z leaves spaces and newlines in paths intact. A rename or
// copy is followed by its source path, which must not count as another change.
func parseGitContext(data, prefix string) gitContext {
	result := gitContext{Repository: true, Changes: []contextChange{}, sources: make(map[string]string)}
	var oid string
	for data != "" {
		var line string
		line, data, _ = strings.Cut(data, "\x00")
		if strings.HasPrefix(line, "# ") {
			key, value, _ := strings.Cut(line[2:], " ")
			switch key {
			case "branch.head":
				result.Branch = value
			case "branch.oid":
				oid = value
				if oid != "(initial)" {
					result.Head = oid
				}
			case "branch.upstream":
				result.Upstream = value
			}
			continue
		}
		kind, rest, _ := strings.Cut(line, " ")
		var path, status, source string
		switch kind {
		case "?":
			path, status = rest, "?"
		case "1", "2", "u":
			// XY, submodule state, modes, object IDs, optional score, path.
			n := 8
			if kind == "2" {
				n = 9
				source, data, _ = strings.Cut(data, "\x00")
			} else if kind == "u" {
				n = 10
			}
			fields := strings.SplitN(rest, " ", n)
			if len(fields) != n {
				continue
			}
			status, path = strings.Trim(fields[0], "."), fields[n-1]
			if kind == "u" {
				status = "U"
			}
		default:
			continue
		}
		if !strings.HasPrefix(path, prefix) {
			continue
		}
		path = strings.TrimPrefix(path, prefix)
		result.Total++
		if len(result.Changes) < maxContextChanges {
			result.Changes = append(result.Changes, contextChange{Path: path, Status: status})
			if source != "" && strings.HasPrefix(source, prefix) {
				result.sources[path] = strings.TrimPrefix(source, prefix)
			}
		}
	}
	if result.Branch == "(detached)" && len(oid) >= 7 {
		result.Branch = "Detached · " + oid[:7]
	}
	return result
}
