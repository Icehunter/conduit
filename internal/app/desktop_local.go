package app

import (
	"github.com/icehunter/conduit/internal/mcp"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
	"github.com/icehunter/conduit/internal/tools/mcpauthtool"
)

// DesktopMCPTools derives wrappers from the approved turn-scoped manager.
// CLI auth tools reconnect using on-disk configs outside desktop identity
// checks. Keep OAuth an explicit desktop action in Tools.
func DesktopMCPTools(mgr *mcp.Manager, opts *RegistryOpts, providers func() []*settings.ActiveProviderSettings) []tool.Tool {
	reg := tool.NewRegistry()
	SyncMCPTools(reg, mgr, providers, implementOptions(opts)...)
	var out []tool.Tool
	for _, t := range reg.All() {
		if !mcpauthtool.IsAuthTool(t) {
			out = append(out, t)
		}
	}
	return out
}
