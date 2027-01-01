package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/outputstyles"
	"github.com/icehunter/conduit/internal/settings"
)

func desktopStyles(cwd string, trusted bool) []outputstyles.Style {
	if !trusted {
		cwd = ""
	}
	styles, _ := outputstyles.LoadAll(cwd)
	slices.SortFunc(styles, func(a, b outputstyles.Style) int { return strings.Compare(a.Name, b.Name) })
	return styles
}

func applyDesktopStyle(e *agentLoopEntry, cwd string) func() {
	cfg, err := settings.Load(cwd)
	if err == nil && cfg.OutputStyle != "" {
		for _, st := range desktopStyles(cwd, e.policy != nil && e.policy.trusted) {
			if strings.EqualFold(st.Name, cfg.OutputStyle) && st.Prompt != "" {
				base := e.lp.SystemOverlay()
				e.lp.SetSystemOverlay(append(base, api.SystemBlock{Type: "text", Text: st.Prompt}))
				return func() { e.lp.SetSystemOverlay(base) }
			}
		}
	}
	return func() {}
}

func (s *Server) handlePreference(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind, Value, Revision string
		Confirmed             bool
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	cwd, err := s.projectDir(r.URL.Query().Get("cwd"))
	if err != nil || !req.Confirmed {
		writeError(w, 400, "request", "Choose a project and confirm the setting.")
		return
	}
	switch req.Kind {
	case "trust", "untrust":
		home, homeErr := os.UserHomeDir()
		resolved, pathErr := filepath.EvalSymlinks(cwd)
		if s.opts.Token == "" || req.Value != cwd || r.URL.Query().Get("cwd") != cwd || homeErr != nil || pathErr != nil || resolved != cwd || filepath.Dir(cwd) == cwd || cwd == home {
			writeError(w, 400, "project", "Choose a specific project folder by its real path.")
			return
		}
		if req.Kind == "trust" {
			err = globalconfig.SetTrusted(cwd)
		} else {
			err = settings.ClearConduitProjectTrust(cwd)
		}
	case "mode":
		if !slices.Contains([]string{"default", "plan", "acceptEdits", "acceptEditsLive"}, req.Value) {
			writeError(w, 400, "mode", "Unsupported mode.")
			return
		}
		err = settings.ChangeUserMode(req.Value, req.Revision)
	case "style":
		trusted, _ := globalconfig.IsTrusted(cwd)
		if !slices.ContainsFunc(desktopStyles(cwd, trusted), func(st outputstyles.Style) bool { return st.Name == req.Value }) {
			writeError(w, 400, "style", "Style unavailable.")
			return
		}
		err = settings.SaveConduitRawKey("outputStyle", req.Value)
	default:
		writeError(w, 400, "request", "Unsupported preference.")
		return
	}
	if errors.Is(err, settings.ErrStaleRules) {
		writeError(w, 409, "stale", "Permissions changed. Reload before saving.")
		return
	}
	if err != nil {
		writeError(w, 500, "settings", "Unable to save preference.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
