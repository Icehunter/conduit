package server

import (
	"context"
	"net/http"
	"slices"

	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/lsp"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
	lsptool "github.com/icehunter/conduit/internal/tools/lsp"
)

// Language servers execute local programs. Recheck trust and the tool switch
// before scanning or launching, including when a cached chat resumes.
func (e *agentLoopEntry) prepareLSP(ctx context.Context, cwd string, prefs settings.DesktopTools, emit func(Event)) (tool.Tool, func()) {
	mgr, reason := startLanguageServer(ctx, cwd, prefs)
	if mgr == nil {
		if reason == badLSPConfig {
			emit(Event{Type: EventError, Message: reason})
		}
		return nil, func() {}
	}
	return lsptool.New(mgr), mgr.Close
}

const badLSPConfig = "Language servers unavailable. Check your Conduit settings."

func startLanguageServer(ctx context.Context, cwd string, prefs settings.DesktopTools) (*lsp.Manager, string) {
	if cwd == "" || slices.Contains(prefs.Disabled, "LSP") || ctx.Err() != nil {
		return nil, "Enable LSP in Tools first."
	}
	trusted, err := globalconfig.IsTrusted(cwd)
	if err != nil || !trusted {
		return nil, "Trust this project before starting language servers."
	}
	cfg, err := settings.LoadConduitConfig()
	if err != nil {
		return nil, badLSPConfig
	}
	overrides := make(map[string]lsp.ServerOverride, len(cfg.LSPServers))
	for key, v := range cfg.LSPServers {
		overrides[key] = lsp.ServerOverride{Cmd: v.Cmd, Args: v.Args, Env: v.Env, Disabled: v.Disabled}
	}
	mgr := lsp.WarmWorkspace(ctx, cwd, overrides)
	if !mgr.HasEverConnected() {
		mgr.Close()
		return nil, "No language server connected. Check project file types, installed servers and lspServers in conduit.json."
	}
	return mgr, ""
}

func (s *Server) handleTestLSP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Cwd string `json:"cwd"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	cwd, err := s.projectDir(body.Cwd)
	if err != nil {
		writeError(w, 400, "project", "Choose a project first.")
		return
	}
	state, _, err := settings.LoadConduitProjectState(cwd)
	if err != nil {
		writeError(w, 400, "tools", "Cannot read tool preferences.")
		return
	}
	mgr, reason := startLanguageServer(r.Context(), cwd, state.DesktopTools)
	if mgr == nil {
		writeError(w, 400, "lsp", reason)
		return
	}
	defer mgr.Close()
	for lang, status := range mgr.Statuses() {
		if status == lsp.StatusConnected {
			writeJSON(w, 200, map[string]string{"language": lang})
			return
		}
	}
	writeError(w, 400, "lsp", "Language server exited during startup.")
}
