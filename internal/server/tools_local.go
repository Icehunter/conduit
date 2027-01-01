package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/commands"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/mcp"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/settings"
)

type localReply struct {
	Text     string `json:"text"`
	Identity string `json:"identity,omitempty"`
	Name     string `json:"name,omitempty"`
	Tool     string `json:"tool,omitempty"`
	Mode     string `json:"mode,omitempty"`
}

// Resolve the destination before starting any process. Local prompts never
// enter a hosted conversation or silently fall back to a different provider.
func desktopLocal(ctx context.Context, cwd string, req toolRequest) (localReply, error) {
	var reply localReply
	trusted, _ := globalconfig.IsTrusted(cwd)
	configs, err := mcp.LoadConfigs(cwd, trusted)
	if err != nil {
		return reply, errors.New("could not read MCP configuration")
	}
	state, _, err := settings.LoadConduitProjectState(cwd)
	if err != nil {
		return reply, errors.New("could not read tool settings")
	}
	merged, err := settings.Load(cwd)
	if err != nil {
		return reply, errors.New("could not load providers")
	}
	names := map[string]*mcp.ConnectedServer{}
	for name, cfg := range configs {
		names[name] = &mcp.ConnectedServer{Name: name, Config: cfg, Status: mcp.StatusDisconnected}
	}
	reg := commands.New()
	commands.RegisterLocalCommands(reg, mcp.NewManagerWithServers(names), nil, merged.Providers)
	result, ok := reg.Dispatch(req.Command)
	if !ok || result.Type == "error" {
		return reply, errors.New("use /local [server] prompt, /local-implement [server] prompt or /local-mode [server|off]")
	}
	if result.Type == "text" {
		return localReply{Text: result.Text}, nil
	}
	if result.Type == "local-mode" {
		mode, name, _ := strings.Cut(result.Text, "\t")
		if mode == "off" || mode == "toggle" && req.Name != "" {
			return localReply{Mode: "off", Text: "Local mode off"}, nil
		}
		if !describeServer(cwd, name, configs[name], trusted, state.DesktopTools).Enabled {
			return reply, errors.New("enable the local server in Tools first")
		}
		return localReply{Name: name, Mode: "on", Text: "Local mode on · " + name}, nil
	}
	var call commands.LocalCall
	if result.Type != "local-call" || json.Unmarshal([]byte(result.Text), &call) != nil {
		return reply, errors.New("invalid local call")
	}
	cfg, exists := configs[call.Server]
	row := describeServer(cwd, call.Server, cfg, trusted, state.DesktopTools)
	if !exists || !row.Enabled {
		return reply, errors.New("enable the requested local server in Tools first")
	}
	payload, err := json.Marshal(call.Arguments)
	if err != nil {
		return reply, errors.New("invalid local arguments")
	}
	gate := permissions.New(cwd, nil, permissions.Mode(merged.DefaultMode), merged.Allow, merged.Deny, merged.Ask)
	if gate.Check(call.Tool, string(payload)) == permissions.DecisionDeny {
		return reply, errors.New("local tool denied by permission policy")
	}
	if req.Identity == "" {
		return localReply{Identity: row.Identity, Tool: call.Tool, Name: call.Server, Text: "Send this prompt to " + row.Endpoint + " using " + call.Tool + "?"}, nil
	}
	if req.Identity != row.Identity || req.Name != call.Server || req.Type != call.Tool {
		return reply, errors.New("local target changed. Review the prompt again")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	mgr := mcp.NewManager()
	defer mgr.Close()
	mgr.SetSecureStore(newMCPStore(cwd, configs))
	if err := connectDesktopServer(ctx, mgr, cwd, call.Server, cfg, trusted); err != nil {
		return reply, err
	}
	if !slices.ContainsFunc(mgr.AllTools(), func(t mcp.NamedTool) bool { return t.QualifiedName == call.Tool }) {
		return reply, errors.New("local tool unavailable on this server")
	}
	response, err := mgr.CallTool(ctx, call.Tool, payload)
	if err != nil || response.IsError {
		return reply, errors.New("local tool call failed")
	}
	var parts []string
	for _, b := range response.Content {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	if len(parts) == 0 {
		return reply, errors.New("local tool returned no text")
	}
	return localReply{Text: strings.Join(parts, "\n")}, nil
}
