package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// Project files are read on demand. Nothing goes into an agent message until
// the user attaches a preview and sends the draft.
func (s *Server) handleProjectFiles(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		Name      string `json:"name"`
		Directory bool   `json:"directory"`
	}
	w.Header().Set("Cache-Control", "no-store")
	query := r.URL.Query()
	cwd, err := s.projectDir(query.Get("cwd"))
	if err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	name := query.Get("path")
	if name == "" {
		name = "."
	}
	if !filepath.IsLocal(name) || filepath.ToSlash(filepath.Clean(name)) != name || strings.Contains(name, "\\") {
		writeError(w, 400, "invalid_request", "Choose a path in the project.")
		return
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		writeError(w, 404, "unavailable", "Project unavailable.")
		return
	}
	defer func() { _ = root.Close() }()
	var info os.FileInfo
	var current string
	for _, part := range strings.Split(name, "/") {
		current = filepath.Join(current, part)
		info, err = root.Lstat(current)
		if strings.EqualFold(part, ".git") || err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			writeError(w, 404, "unavailable", "Choose a regular project file or folder.")
			return
		}
	}
	f, err := root.Open(current)
	if err != nil {
		writeError(w, 404, "unavailable", "Cannot open this path.")
		return
	}
	defer func() { _ = f.Close() }()
	if info.IsDir() {
		const limit = 2000
		items, err := f.ReadDir(limit + 1)
		if err != nil && !errors.Is(err, io.EOF) {
			writeError(w, 500, "read", "Could not list files.")
			return
		}
		rows := []entry{}
		for _, item := range items[:min(limit, len(items))] {
			if strings.EqualFold(item.Name(), ".git") || !utf8.ValidString(item.Name()) || (!item.IsDir() && !item.Type().IsRegular()) {
				continue
			}
			rows = append(rows, entry{item.Name(), item.IsDir()})
		}
		slices.SortFunc(rows, func(a, b entry) int {
			if a.Directory != b.Directory {
				if a.Directory {
					return -1
				}
				return 1
			}
			return strings.Compare(a.Name, b.Name)
		})
		writeJSON(w, 200, map[string]any{"entries": rows, "limited": len(items) > limit})
		return
	}
	const limit = 256 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) || slices.Contains(data, byte(0)) {
		writeError(w, 422, "unsupported", "Only UTF-8 text files up to 256 KiB can be previewed.")
		return
	}
	writeJSON(w, 200, map[string]string{"text": string(data)})
}
