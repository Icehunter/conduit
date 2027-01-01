package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/memdir"
	"github.com/icehunter/conduit/internal/session"
	"github.com/icehunter/conduit/internal/settings"
)

type diagnostics struct {
	DirectTrust  bool           `json:"directTrust"`
	UserMode     string         `json:"userMode"`
	Style        string         `json:"style"`
	Styles       []string       `json:"styles"`
	Hooks        []desktopHook  `json:"hooks,omitempty"`
	Rules        []ruleSummary  `json:"rules,omitempty"`
	RuleTools    []string       `json:"ruleTools"`
	RuleRevision string         `json:"ruleRevision"`
	Trusted      bool           `json:"trusted"`
	Remote       bool           `json:"remote"`
	Mode         string         `json:"mode"`
	Cap          int            `json:"cap"`
	Guard        bool           `json:"guard"`
	Chains       map[string]int `json:"chains"`
	Memories     []string       `json:"memories"`
}

func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cwd, err := s.projectDir(r.URL.Query().Get("cwd"))
	if err != nil {
		writeError(w, 400, "invalid_request", "Invalid project")
		return
	}
	if r.Method == http.MethodPost {
		var patch struct {
			Cap   *int  `json:"cap"`
			Guard *bool `json:"guard"`
		}
		if !decodeJSON(w, r, &patch) {
			return
		}
		if patch.Cap == nil || patch.Guard == nil || *patch.Cap < 0 || *patch.Cap > 10000000 {
			writeError(w, 400, "invalid_request", "Choose a whole token limit between 0 and 10,000,000")
			return
		}
		err = settings.SaveAutomation(*patch.Cap, *patch.Guard)
		if err != nil {
			writeError(w, 500, "settings", "Could not save automation settings")
			return
		}
	}
	cfg, err := settings.Load(cwd)
	if err != nil {
		writeError(w, 500, "settings", "Could not read settings")
		return
	}
	trusted, _ := globalconfig.IsTrusted(cwd)
	d := diagnostics{Trusted: trusted, Remote: session.Remote(), Mode: cfg.DefaultMode, Cap: cfg.EffectiveCompactionTriggerCap(), Guard: !cfg.RepetitionGuardOff, Chains: map[string]int{}, Memories: []string{}}
	if state, _, readErr := settings.LoadConduitProjectState(cwd); readErr == nil {
		d.DirectTrust = state.HasTrustDialogAccepted
	}
	d.describePolicy(cwd, cfg)
	d.Style = cfg.OutputStyle
	if d.Style == "" {
		d.Style = "default"
	}
	for _, st := range desktopStyles(cwd, trusted) {
		d.Styles = append(d.Styles, st.Name)
	}
	for role, chain := range cfg.ProviderChains {
		d.Chains[role] = len(chain)
	}
	dir, err := memoryDirectory(cwd)
	if os.IsNotExist(err) {
		writeJSON(w, 200, d)
		return
	}
	if err != nil {
		writeError(w, 422, "memory", "Invalid project memory directory")
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		writeError(w, 500, "memory", "Could not list project memory")
		return
	}
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".md") {
			d.Memories = append(d.Memories, e.Name())
		}
	}
	writeJSON(w, 200, d)
}

// Reject redirected project directories as well as individual symlinked notes.
func memoryDirectory(cwd string) (string, error) {
	dir := memdir.Path(cwd)
	for _, path := range []string{filepath.Dir(filepath.Dir(dir)), filepath.Dir(dir), dir} {
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", os.ErrInvalid
		}
	}
	return dir, nil
}

func (s *Server) handleMemoryNote(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cwd, err := s.projectDir(r.URL.Query().Get("cwd"))
	name := r.URL.Query().Get("name")
	if err != nil || !validChangePath(name) || strings.Contains(name, "\\") || filepath.Base(name) != name || !strings.HasSuffix(name, ".md") {
		writeError(w, 400, "invalid_request", "Invalid project or note")
		return
	}
	dir, err := memoryDirectory(cwd)
	if err != nil {
		writeError(w, 404, "memory", "No memory folder")
		return
	}
	if r.Method == http.MethodPost {
		var patch struct {
			Expected  *string `json:"expected"`
			Text      *string `json:"text"`
			Confirmed bool    `json:"confirmed"`
		}
		if !decodeJSON(w, r, &patch) {
			return
		}
		if !patch.Confirmed || patch.Expected == nil || patch.Text == nil || len(*patch.Text) > 256<<10 || strings.ContainsRune(*patch.Text, 0) {
			writeError(w, 400, "invalid_request", "Confirm a UTF-8 note up to 256 KiB")
			return
		}
		if !s.workspaceMu.TryLock() {
			writeError(w, 409, "busy", "Another edit is in progress")
			return
		}
		defer s.workspaceMu.Unlock()
		rel, relErr := filepath.Rel(settings.ConduitDir(), filepath.Join(dir, name))
		if relErr != nil || saveWorkspaceFile(r.Context(), settings.ConduitDir(), filepath.ToSlash(rel), *patch.Expected, *patch.Text) != nil {
			writeError(w, 409, "stale", "Could not save this note. Check for changes and reload before retrying.")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		writeError(w, 404, "memory", "No memory folder")
		return
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, 404, "memory", "No such note")
		return
	}
	f, err := root.Open(name)
	if err != nil {
		writeError(w, 422, "memory", "Cannot open note")
		return
	}
	defer f.Close()
	const limit = 256 * 1024
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) {
		writeError(w, 422, "memory", "Select a UTF-8 Markdown note up to 256 KiB")
		return
	}
	writeJSON(w, 200, map[string]string{"text": string(data)})
}
