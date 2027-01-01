package server

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/icehunter/conduit/internal/app"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/mcp"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
	"github.com/icehunter/conduit/internal/tools/mcpresourcetool"
)

// Report connection status without returning a server's raw handshake error.
// Errors can contain expanded commands or HTTP URLs with credentials.
func connectDesktopServer(ctx context.Context, mgr *mcp.Manager, cwd, name string, cfg mcp.ServerConfig, trusted bool) error {
	mgr.ConnectConfigured(ctx, name, cfg, cwd, trusted)
	if ctx.Err() != nil {
		return fmt.Errorf("connect MCP server: %w", ctx.Err())
	}
	srv, ok := mgr.Server(name)
	if ok && srv.Status == mcp.StatusConnected {
		return nil
	}
	if ok && srv.Status == mcp.StatusNeedsAuth {
		return fmt.Errorf("authentication required for MCP server %q", name)
	}
	return fmt.Errorf("could not connect to MCP server %q. Check the server and its Conduit configuration", name)
}

func testDesktopServer(ctx context.Context, cwd, name string, cfg mcp.ServerConfig, trusted bool) (*desktopTest, error) {
	mgr := mcp.NewManager()
	defer mgr.Close()
	mgr.SetSecureStore(newMCPStore(cwd, map[string]mcp.ServerConfig{name: cfg}))
	if err := connectDesktopServer(ctx, mgr, cwd, name, cfg, trusted); err != nil {
		return nil, err
	}
	report := &desktopTest{Name: name, Tools: []string{}}
	for _, t := range mgr.AllTools() {
		report.Tools = append(report.Tools, t.Def.Name)
	}
	slices.Sort(report.Tools)
	return report, nil
}

// Reconcile on every turn so toggles take effect in resumed sessions while
// preserving the loop, its permission gate, and the read-before-edit tracker.
// Transports belong to a turn and are closed on cancellation and completion.
func (e *agentLoopEntry) prepareTools(ctx context.Context, cwd string, emit func(Event), request ...RunRequest) (func(), error) {
	state, _, err := settings.LoadConduitProjectState(cwd)
	if err != nil {
		return nil, fmt.Errorf("load desktop tool preferences: %w", err)
	}
	prefs := state.DesktopTools
	mgr := mcp.NewManager()
	if len(prefs.Approved) > 0 {
		trusted, _ := globalconfig.IsTrusted(cwd) // Fail closed.
		configs, err := mcp.LoadConfigs(cwd, trusted)
		if err != nil {
			return nil, fmt.Errorf("load MCP configuration: %w", err)
		}
		mgr.SetSecureStore(newMCPStore(cwd, configs))
		errors := make(chan error, len(prefs.Approved))
		var wg sync.WaitGroup
		for name := range prefs.Approved {
			cfg, ok := configs[name]
			if !ok || !approved(prefs, name, cfg) {
				continue
			}
			wg.Go(func() {
				if err := connectDesktopServer(ctx, mgr, cwd, name, cfg, trusted); err != nil {
					errors <- err
				}
			})
		}
		wg.Wait()
		close(errors)
		if ctx.Err() != nil {
			mgr.Close()
			return nil, fmt.Errorf("start desktop tools: %w", ctx.Err())
		}
		for err := range errors {
			emit(Event{Type: EventError, Message: err.Error()})
		}
	}
	languageTool, closeLSP := e.prepareLSP(ctx, cwd, prefs, emit)
	active := make([]tool.Tool, 0, len(e.builtins))
	for _, t := range e.builtins {
		if slices.Contains(prefs.Disabled, t.Name()) {
			continue
		}
		if t.Name() == "LSP" {
			if languageTool == nil {
				continue
			}
			t = languageTool
		}
		switch t.(type) {
		case *mcpresourcetool.ListMcpResources:
			t = &mcpresourcetool.ListMcpResources{Manager: mgr}
		case *mcpresourcetool.ReadMcpResource:
			t = &mcpresourcetool.ReadMcpResource{Manager: mgr}
		}
		active = append(active, t)
	}
	if len(mgr.AllTools()) > 0 {
		opts := &app.RegistryOpts{Gate: e.gate}
		if e.coding != nil {
			opts.ImplGuard = e.coding.ImplGuard
		}
		if len(request) > 0 && request[0].Ask != nil {
			opts.AskPermission = func(ctx context.Context, name, input string) (bool, error) {
				ok, _ := request[0].Ask(ctx, name, input)
				return ok, ctx.Err()
			}
		}
		active = append(active, app.DesktopMCPTools(mgr, opts, func() []*settings.ActiveProviderSettings {
			merged, err := settings.Load(cwd)
			if err != nil {
				return nil
			}
			return merged.ImplementCandidates()
		})...)
	}
	e.reg.Reconcile(func(tool.Tool) bool { return true }, active)
	return func() { closeLSP(); mgr.Close() }, nil
}
