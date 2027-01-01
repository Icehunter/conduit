package server

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/mcp"
	"github.com/icehunter/conduit/internal/mcp/mcptest"
	"github.com/icehunter/conduit/internal/secure"
)

func TestDesktopMCPProjectApproval(t *testing.T) {
	s, ts := newTestServer(t, Options{})
	if err := globalconfig.SetTrusted(s.cwd); err != nil {
		t.Fatal(err)
	}
	view := desktopCatalog(t, ts, map[string]any{"action": "add", "name": "shared", "scope": "project", "type": "stdio", "command": "never-run", "options": map[string]string{"DATA": "sample-private-data"}}, 200)
	row := view.Servers[0]
	if !row.NeedsApproval || row.Enabled {
		t.Fatalf("unexpected state %+v", row)
	}
	desktopCatalog(t, ts, map[string]any{"action": "approve", "name": row.Name, "identity": "old"}, 400)
	view = desktopCatalog(t, ts, map[string]any{"action": "approve", "name": row.Name, "identity": row.Identity}, 200)
	if view.Servers[0].Blocked != "" || view.Servers[0].Enabled {
		t.Fatal("approval must not automatically launch the server")
	}
	desktopCatalog(t, ts, map[string]any{"action": "add", "name": "badheader", "type": "http", "url": "https://example.com", "options": map[string]string{"Key": "value\r\nextra"}}, 400)
}

func TestDesktopMCPCredentialIsolation(t *testing.T) {
	mem := secure.NewMemoryStorage()
	scoped := func(dir, url string) desktopMCPStore {
		store := newMCPStore(dir, map[string]mcp.ServerConfig{"test": {Type: "http", URL: url}})
		store.store = mem
		return store
	}
	first := scoped("/a", "https://example.com/mcp")
	if err := mcp.SaveServerToken(first, "test", &mcp.OAuthTokens{AccessToken: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if tok, err := mcp.LoadServerToken(first, "test"); err != nil || tok.AccessToken != "fixture" {
		t.Fatal("could not restore credential")
	}
	for _, other := range []desktopMCPStore{scoped("/b", "https://example.com/mcp"), scoped("/a", "https://other.example/mcp")} {
		if _, err := mcp.LoadServerToken(other, "test"); !errors.Is(err, secure.ErrNotFound) {
			t.Fatal("credential crossed project or endpoint boundary")
		}
	}
}

func TestDesktopLocalCommands(t *testing.T) {
	s, ts := newTestServer(t, Options{})
	def := func(name string) mcp.ToolDef {
		return mcp.ToolDef{Name: name, InputSchema: json.RawMessage(`{"type":"object"}`)}
	}
	fixture := mcptest.NewServer(t, def("local_direct"), def("local_implement"))
	desktopCatalog(t, ts, map[string]any{"action": "add", "name": "local-router", "type": "http", "url": fixture.URL}, 200)
	if _, err := desktopLocal(t.Context(), s.cwd, toolRequest{Command: "/local hello"}); err == nil {
		t.Fatal("unapproved target")
	}
	desktopCatalog(t, ts, map[string]any{"action": "server", "name": "local-router", "enabled": true}, 200)
	mode, err := desktopLocal(t.Context(), s.cwd, toolRequest{Command: "/local-mode on"})
	if err != nil || mode.Mode != "on" {
		t.Fatalf("mode %+v, %v", mode, err)
	}
	for _, command := range []string{"/local hello", "/local-implement local-router change"} {
		req := toolRequest{Command: command}
		preview, err := desktopLocal(t.Context(), s.cwd, req)
		if err != nil || preview.Identity == "" {
			t.Fatalf("preview %+v, %v", preview, err)
		}
		req.Identity, req.Type, req.Name = "stale", preview.Tool, preview.Name
		if _, err := desktopLocal(t.Context(), s.cwd, req); err == nil {
			t.Fatal("stale identity accepted")
		}
		req.Identity = preview.Identity
		reply, err := desktopLocal(t.Context(), s.cwd, req)
		if err != nil || reply.Text != "ok" {
			t.Fatalf("reply %+v, %v", reply, err)
		}
	}
	reg := desktopBuiltins()
	e := agentLoopEntry{reg: reg, builtins: reg.All()}
	done, err := e.prepareTools(t.Context(), s.cwd, func(ev Event) { t.Error(ev) })
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	for _, name := range []string{"LocalHelper", "LocalImplement"} {
		if _, ok := reg.Lookup(name); !ok {
			t.Errorf("absent %s", name)
		}
	}
}
