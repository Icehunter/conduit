package server

import (
	"net/http"
	"strings"

	"github.com/icehunter/conduit/internal/commands"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/plugins"
)

// Register only handlers that produce text for review in the desktop.
func desktopCommands(cwd string) *commands.Registry {
	reg := commands.New()
	if trusted, _ := globalconfig.IsTrusted(cwd); trusted {
		commands.RegisterCustomCommands(reg, cwd)
		loaded, _ := plugins.LoadAll(cwd)
		commands.RegisterPluginSkillCommands(reg, loaded)
		commands.RegisterFSSkillCommands(reg, cwd)
	}
	commands.RegisterBundledSkillCommands(reg)
	commands.RegisterPromptCommands(reg)
	commands.RegisterRTKCommands(reg)
	return reg
}

func (s *Server) handleCommands(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cwd, err := s.projectDir(r.URL.Query().Get("cwd"))
	if err != nil {
		writeError(w, 400, "project", "Invalid project")
		return
	}
	reg := desktopCommands(cwd)
	if r.Method == http.MethodGet {
		type option struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		list := []option{}
		for _, c := range reg.All() {
			list = append(list, option{c.Name, c.Description})
		}
		writeJSON(w, 200, list)
		return
	}
	var body struct {
		Input string `json:"input"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	input := strings.TrimSpace(body.Input)
	if strings.HasPrefix(strings.ToLower(input), "/rtk ") && input != "/rtk gain" {
		writeError(w, 400, "command", "Use /rtk gain for local savings.")
		return
	}
	res, ok := reg.Dispatch(input)
	if !ok || res.Type == "error" {
		writeError(w, 400, "command", "Command unavailable. Use /help for desktop commands.")
		return
	}
	writeJSON(w, 200, map[string]string{"type": res.Type, "text": res.Text})
}
