package server

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/icehunter/conduit/internal/app"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/lsp"
	"github.com/icehunter/conduit/internal/mcp"
	"github.com/icehunter/conduit/internal/plugins"
	"github.com/icehunter/conduit/internal/rtk"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
	"github.com/icehunter/conduit/internal/tools/agenttool"
	"github.com/icehunter/conduit/internal/tools/skilltool"
)

type toolRequest struct {
	Scope    string            `json:"scope"`
	Options  map[string]string `json:"options"`
	Identity string            `json:"identity"`

	Cwd     string   `json:"cwd"`
	Action  string   `json:"action"`
	Name    string   `json:"name"`
	Enabled *bool    `json:"enabled"`
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	URL     string   `json:"url"`
}

type desktopTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}
type desktopExtension struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}
type desktopMCP struct {
	Identity      string `json:"identity"`
	NeedsApproval bool   `json:"needsApproval,omitempty"`
	OAuth         bool   `json:"oauth,omitempty"`
	Name          string `json:"name"`
	Scope         string `json:"scope"`
	Type          string `json:"type"`
	Endpoint      string `json:"endpoint"`
	Blocked       string `json:"blocked,omitempty"`
	Enabled       bool   `json:"enabled"`
	Removable     bool   `json:"removable"`
}
type desktopTest struct {
	Name  string   `json:"name"`
	Tools []string `json:"tools"`
}
type toolsView struct {
	Tools   []desktopTool      `json:"tools"`
	Servers []desktopMCP       `json:"servers"`
	Skills  []desktopExtension `json:"skills"`
	Agents  []desktopExtension `json:"agents"`
	Plugins []desktopExtension `json:"plugins"`
	Tested  *desktopTest       `json:"tested,omitempty"`
}

// Never serialize ServerConfig: URL paths, arguments, headers and environment
// values may contain credentials. Pin approval to source as well as contents.
func serverIdentity(cfg mcp.ServerConfig) string {
	data, err := json.Marshal(cfg)
	if err != nil {
		return ""
	} // Unrepresentable configurations cannot be approved.
	return fmt.Sprintf("%x", sha256.Sum256(append(data, cfg.Scope+"\x00"+cfg.Source...)))
}

func describeServer(cwd, name string, cfg mcp.ServerConfig, trusted bool, prefs settings.DesktopTools) desktopMCP {
	row := desktopMCP{Identity: serverIdentity(cfg), Name: name, Scope: cfg.Scope, Type: cmp.Or(cfg.Type, "stdio"), Removable: cfg.Scope == mcp.ScopeLocal && cfg.Source == settings.ConduitSettingsPath()}
	if row.Type == "stdio" {
		row.Endpoint = filepath.Base(cfg.Command)
	} else if u, err := url.Parse(cfg.URL); err == nil {
		row.Endpoint = u.Host
		row.OAuth = u.Scheme == "https" && (cfg.Type == "http" || cfg.Type == "sse")
	}
	if gate := mcp.ConnectionGate(name, cfg, cwd, trusted); gate != nil {
		if gate.Disabled {
			row.Blocked = "Disabled by Conduit settings."
		} else {
			row.Blocked = "Trust this workspace before approving project servers."
			if trusted {
				row.NeedsApproval = gate.Status == mcp.StatusNeedsApproval
				row.Blocked = "This project server is denied by policy."
				if row.NeedsApproval {
					row.Blocked = "Review .mcp.json before approving this server for Conduit and the CLI."
				}
			}
		}
	}
	row.Enabled = row.Blocked == "" && approved(prefs, name, cfg)
	return row
}

func approved(prefs settings.DesktopTools, name string, cfg mcp.ServerConfig) bool {
	id := prefs.Approved[name]
	return id != "" && id == serverIdentity(cfg)
}

func shortDescription(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 280 {
		text = string(r[:279]) + "…"
	}
	text, _ = rtk.RedactSecrets(text)
	return text
}

func desktopBuiltins() *tool.Registry {
	reg := app.BuildRegistry(nil, nil, lsp.NewManager(), nil, nil)
	// The runner binds real callbacks once it has an agent loop. Listing the
	// definitions must not load credentials or create a session.
	reg.Register(agenttool.New(nil, nil, nil))
	reg.Register(skilltool.New(nil, nil, nil))
	reg.Register(desktopAskUser())
	reg.Register(&chatWorkflow{})
	reg.Register(desktopExitPlan())
	return reg
}

func listDesktopTools(cwd string) (toolsView, error) {
	view := toolsView{Tools: []desktopTool{}, Servers: []desktopMCP{}, Plugins: []desktopExtension{}, Skills: []desktopExtension{}, Agents: []desktopExtension{}}
	state, _, err := settings.LoadConduitProjectState(cwd)
	if err != nil {
		return view, fmt.Errorf("read tool preferences: %w", err)
	}
	for _, t := range desktopBuiltins().All() {
		view.Tools = append(view.Tools, desktopTool{t.Name(), shortDescription(t.Description()), !slices.Contains(state.DesktopTools.Disabled, t.Name())})
	}
	slices.SortFunc(view.Tools, func(a, b desktopTool) int { return strings.Compare(a.Name, b.Name) })
	trusted, _ := globalconfig.IsTrusted(cwd) // Fail closed if trust cannot be established.
	configs, err := mcp.LoadConfigs(cwd, trusted)
	if err != nil {
		return view, fmt.Errorf("read MCP servers: %w", err)
	}
	for _, name := range slices.Sorted(maps.Keys(configs)) {
		view.Servers = append(view.Servers, describeServer(cwd, name, configs[name], trusted, state.DesktopTools))
	}
	installed, err := plugins.LoadAll(cwd)
	if err != nil {
		return view, fmt.Errorf("read plugins: %w", err)
	}
	for _, p := range installed {
		view.Plugins = append(view.Plugins, desktopExtension{p.Manifest.Name, shortDescription(p.Manifest.Description)})
	}
	for _, s := range app.BuildSkillEntries(installed) {
		view.Skills = append(view.Skills, desktopExtension{s.Name, shortDescription(s.Description)})
	}
	agents := plugins.NewAgentRegistry(installed)
	agents.AddFS(cwd)
	for _, a := range agents.ListAgents() {
		view.Agents = append(view.Agents, desktopExtension{cmp.Or(a.QualifiedName, a.Name), shortDescription(a.Description)})
	}
	for _, group := range [][]desktopExtension{view.Plugins, view.Skills, view.Agents} {
		slices.SortFunc(group, func(a, b desktopExtension) int { return strings.Compare(a.Name, b.Name) })
	}
	return view, nil
}

func (s *Server) handleTools(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	req := toolRequest{Cwd: r.URL.Query().Get("cwd")}
	if r.Method == http.MethodPost && !decodeJSON(w, r, &req) {
		return
	}
	cwd, err := s.projectDir(req.Cwd)
	if err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	var test *desktopTest
	if r.Method == http.MethodPost {
		if req.Action == "local" {
			result, localErr := desktopLocal(r.Context(), cwd, req)
			if localErr != nil {
				writeError(w, 400, "local", localErr.Error())
				return
			}
			writeJSON(w, 200, result)
			return
		}
		test, err = changeTools(r, cwd, req)
		if err != nil {
			writeError(w, 400, "tools", err.Error())
			return
		}
	}
	view, err := listDesktopTools(cwd)
	if err != nil {
		writeError(w, 500, "tools", "Could not read the Conduit tools configuration.")
		return
	}
	view.Tested = test
	writeJSON(w, http.StatusOK, view)
}

var serverName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,79}$`)

func addDesktopServer(cwd string, req toolRequest) error {
	if !serverName.MatchString(req.Name) {
		return fmt.Errorf("use a short server name with letters, digits, dots, underscores or hyphens")
	}
	scope := cmp.Or(req.Scope, mcp.ScopeLocal)
	if scope == mcp.ScopeProject {
		if trusted, _ := globalconfig.IsTrusted(cwd); !trusted {
			return fmt.Errorf("trust the workspace before changing .mcp.json")
		}
	}
	for k, v := range req.Options {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, "= \t\r\n\x00:") || strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("invalid environment or header entry")
		}
	}
	cfg := mcp.ServerConfig{Type: req.Type}
	switch req.Type {
	case "stdio":
		if strings.TrimSpace(req.Command) == "" || strings.ContainsAny(req.Command, "\r\n\x00") {
			return fmt.Errorf("enter the executable separately from its arguments")
		}
		cfg.Command = strings.TrimSpace(req.Command)
		cfg.Args = req.Args
		cfg.Env = req.Options
	case "http", "sse":
		u, err := url.Parse(req.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("enter an HTTP or HTTPS URL without user credentials")
		}
		cfg.URL = req.URL
		cfg.Headers = req.Options
	default:
		return fmt.Errorf("choose stdio, http or sse")
	}
	if err := mcp.AddServer(req.Name, cfg, scope, cwd); err != nil {
		return fmt.Errorf("save MCP server: %w", err)
	}
	return nil
}

func changeTools(r *http.Request, cwd string, req toolRequest) (*desktopTest, error) {
	if (req.Action == "tool" || req.Action == "server") && req.Enabled == nil {
		return nil, fmt.Errorf("specify enabled or disabled")
	}
	if req.Action == "tool" {
		if _, ok := desktopBuiltins().Lookup(req.Name); !ok {
			return nil, fmt.Errorf("unknown built-in tool")
		}
		return nil, settings.UpdateDesktopTools(cwd, func(p *settings.DesktopTools) {
			p.Disabled = slices.DeleteFunc(p.Disabled, func(v string) bool { return v == req.Name })
			if !*req.Enabled {
				p.Disabled = append(p.Disabled, req.Name)
			}
		})
	}
	trusted, _ := globalconfig.IsTrusted(cwd) // Project and plugin servers require proven trust.
	configs, err := mcp.LoadConfigs(cwd, trusted)
	if err != nil {
		return nil, fmt.Errorf("load MCP configuration: %w", err)
	}
	cfg, exists := configs[req.Name]
	if req.Action == "add" {
		if exists {
			return nil, fmt.Errorf("a server already uses this name")
		}
		return nil, addDesktopServer(cwd, req)
	}
	if !exists {
		return nil, fmt.Errorf("server not found")
	}
	state, _, err := settings.LoadConduitProjectState(cwd)
	if err != nil {
		return nil, fmt.Errorf("read MCP preferences: %w", err)
	}
	row := describeServer(cwd, req.Name, cfg, trusted, state.DesktopTools)
	if req.Identity != "" && req.Identity != row.Identity {
		return nil, fmt.Errorf("configuration changed. Refresh tools first")
	}
	approval := ""
	switch req.Action {
	case "approve", "deny":
		if !trusted || !row.NeedsApproval || req.Identity == "" {
			return nil, fmt.Errorf("refresh pending approvals in a trusted workspace")
		}
		choice := "no"
		if req.Action == "approve" {
			choice = "yes"
		}
		if err := settings.ApproveMcpjsonServer(req.Name, choice, cwd); err != nil {
			return nil, fmt.Errorf("could not save MCP approval")
		}
	case "login":
		if !row.Enabled || req.Identity == "" {
			return nil, fmt.Errorf("enable the current server before signing in")
		}
		return desktopMCPLogin(r.Context(), cwd, req.Name, cfg, trusted)
	case "remove":
		if !row.Removable {
			return nil, fmt.Errorf("only private Conduit servers for this checkout can be removed here")
		}
		if _, err := mcp.RemoveServer(req.Name, mcp.ScopeLocal, cwd); err != nil {
			return nil, fmt.Errorf("remove server: %w", err)
		}
	case "server":
		if *req.Enabled {
			if row.Blocked != "" {
				return nil, fmt.Errorf("%s", row.Blocked)
			}
			approval = serverIdentity(cfg)
		}
	case "test":
		if !row.Enabled {
			return nil, fmt.Errorf("enable this server before testing it")
		}
		return testDesktopServer(r.Context(), cwd, req.Name, cfg, trusted)
	default:
		return nil, fmt.Errorf("unknown tools action")
	}
	return nil, settings.UpdateDesktopTools(cwd, func(p *settings.DesktopTools) {
		if approval == "" {
			delete(p.Approved, req.Name)
			return
		}
		if p.Approved == nil {
			p.Approved = map[string]string{}
		}
		p.Approved[req.Name] = approval
	})
}
