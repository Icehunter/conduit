package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/mcp"
	"github.com/icehunter/conduit/internal/mcp/mcptest"
)

func desktopCatalog(t *testing.T, ts *httptest.Server, body map[string]any, want int) toolsView {
	t.Helper()
	method := http.MethodPost
	if body == nil {
		method = http.MethodGet
	}
	var view toolsView
	status, raw := postJSON(t, ts, method, "/api/tools", body, "", &view)
	if status != want {
		t.Fatalf("%v status %d: %.200s", body, status, raw)
	}
	if strings.Contains(string(raw), "sample-private-data") {
		t.Fatal("leaked MCP configuration")
	}
	return view
}

func TestDesktopTools(t *testing.T) {
	s, ts := newTestServer(t, Options{})
	view := desktopCatalog(t, ts, nil, 200)
	if len(view.Tools) < 10 || view.Skills == nil || view.Agents == nil || view.Plugins == nil || view.Servers == nil {
		t.Fatal("missing tools catalog")
	}
	reg := desktopBuiltins()
	e := agentLoopEntry{reg: reg, builtins: reg.All()}
	for _, enabled := range []bool{false, true} {
		view = desktopCatalog(t, ts, map[string]any{"action": "tool", "name": "Read", "enabled": enabled}, 200)
		if !slices.ContainsFunc(view.Tools, func(row desktopTool) bool {
			return row.Name == "Read" && row.Enabled == enabled && row.Description != ""
		}) {
			t.Fatal("Read toggle not reflected in tools")
		}
		done, err := e.prepareTools(t.Context(), s.cwd, nil)
		if err != nil {
			t.Fatal(err)
		}
		done()
		if _, ok := reg.Lookup("Read"); ok != enabled {
			t.Fatal("Read toggle not applied to cached runtime")
		}
		other, err := listDesktopTools(t.TempDir())
		if err != nil || !slices.ContainsFunc(other.Tools, func(row desktopTool) bool { return row.Name == "Read" && row.Enabled }) {
			t.Fatal("preference leaked across projects")
		}
	}
}

func TestDesktopToolsMCP(t *testing.T) {
	s, ts := newTestServer(t, Options{})
	fixture := mcptest.NewServer(t, mcp.ToolDef{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)})
	add := map[string]any{"action": "add", "name": "catalog", "type": "http", "url": fixture.URL + "/sample-private-data"}
	view := desktopCatalog(t, ts, add, 200)
	if len(view.Servers) != 1 || !view.Servers[0].Removable || view.Servers[0].Enabled {
		t.Fatalf("unexpected server %+v", view.Servers)
	}
	desktopCatalog(t, ts, add, 400)
	test := map[string]any{"action": "test", "name": "catalog"}
	desktopCatalog(t, ts, test, 400)
	view = desktopCatalog(t, ts, map[string]any{"action": "server", "name": "catalog", "enabled": true}, 200)
	if !view.Servers[0].Enabled {
		t.Fatal("MCP not enabled")
	}
	view = desktopCatalog(t, ts, test, 200)
	if view.Tested == nil || !slices.Equal(view.Tested.Tools, []string{"echo"}) {
		t.Fatalf("test %+v", view.Tested)
	}
	reg := desktopBuiltins()
	e := agentLoopEntry{reg: reg, builtins: reg.All()}
	name := mcp.ToolNamePrefix("catalog") + "echo"
	done, err := e.prepareTools(t.Context(), s.cwd, func(ev Event) { t.Error(ev) })
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	echo, ok := reg.Lookup(name)
	if !ok {
		t.Fatal("missing live MCP tool")
	}
	result, err := echo.Execute(t.Context(), json.RawMessage("{}"))
	if err != nil || result.IsError {
		t.Fatalf("local MCP fixture: %v %v", result, err)
	}
	fixture.SetUnauthorized(true)
	desktopCatalog(t, ts, test, 400)
	fixture.SetUnauthorized(false)
	view = desktopCatalog(t, ts, map[string]any{"action": "remove", "name": "catalog"}, 200)
	if len(view.Servers) != 0 {
		t.Fatal("server not removed")
	}
	closeTurn, err := e.prepareTools(t.Context(), s.cwd, nil)
	if err != nil {
		t.Fatal(err)
	}
	closeTurn()
	if _, ok := reg.Lookup(name); ok {
		t.Fatal("stale MCP tool after removal")
	}
}

func TestDesktopToolsApproval(t *testing.T) {
	s, ts := newTestServer(t, Options{})
	cfg := mcp.ServerConfig{Type: "stdio", Command: "unstarted-fixture", Args: []string{"sample-private-data"}, Env: map[string]string{"EXAMPLE": "sample-private-data"}}
	mcptest.WriteProjectServers(t, s.cwd, map[string]mcp.ServerConfig{"blocked": cfg})
	mcptest.WriteUserServers(t, map[string]mcp.ServerConfig{"private": cfg})
	view := desktopCatalog(t, ts, nil, 200)
	if len(view.Servers) != 2 || view.Servers[0].Blocked == "" || view.Servers[1].Removable {
		t.Fatalf("unexpected approval %+v", view.Servers)
	}
	desktopCatalog(t, ts, map[string]any{"action": "server", "name": "blocked", "enabled": true}, 400)
	desktopCatalog(t, ts, map[string]any{"action": "remove", "name": "private"}, 400)
	desktopCatalog(t, ts, map[string]any{"action": "server", "name": "private", "enabled": true}, 200)
	cfg.Command = "different-fixture"
	mcptest.WriteUserServers(t, map[string]mcp.ServerConfig{"private": cfg})
	if desktopCatalog(t, ts, nil, 200).Servers[1].Enabled {
		t.Fatal("stale approval after command change")
	}
}

func TestDesktopToolInput(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	for _, tc := range []map[string]any{
		{"action": "add", "name": "space here", "type": "stdio", "command": "test"},
		{"action": "add", "name": "empty", "type": "stdio"},
		{"action": "add", "name": "bad", "type": "http", "url": "file:///test"},
		{"action": "add", "name": "bad", "type": "http", "url": "https://login:sample-private-data@host"},
		{"action": "tool", "name": "Read"},
		{"action": "tool", "name": "unknown", "enabled": true},
		{"action": "server", "name": "unknown", "enabled": false},
	} {
		desktopCatalog(t, ts, tc, 400)
	}
}

func TestDesktopMCPCancellation(t *testing.T) {
	s, _ := newTestServer(t, Options{})
	fixture := mcptest.NewServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := testDesktopServer(ctx, s.cwd, "fixture", mcp.ServerConfig{Type: "http", URL: fixture.URL}, true); err == nil {
		t.Fatal("cancelled handshake succeeded")
	}
}

// Exercise the real OpenAI-compatible request and the same cached session on
// both sides of a switch. ToolSearch is disabled so MCP schemas go inline.
func TestDesktopToolSelectionOnWire(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	requests := make(chan []string, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tools []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		var tools []string
		for _, def := range body.Tools {
			tools = append(tools, def.Function.Name)
		}
		select {
		case requests <- tools:
		default:
			t.Error("unexpected extra provider call")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"reply\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	writeConduitConfig(t, fmt.Sprintf(`{"providers":{"openai-compatible.no-auth:fixture.fixture-model":{"kind":"openai-compatible","baseURL":%q,"credential":"no-auth:fixture","model":"fixture-model"}}}`, provider.URL+"/v1"))
	fixture := mcptest.NewServer(t, mcp.ToolDef{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)})
	desktopCatalog(t, ts, map[string]any{"action": "add", "name": "catalog", "type": "http", "url": fixture.URL}, 200)
	desktopCatalog(t, ts, map[string]any{"action": "tool", "name": "ToolSearch", "enabled": false}, 200)
	id := createSession(t, ts, map[string]any{"provider": "openai-compatible.no-auth:fixture.fixture-model", "model": "fixture-model"}, "")
	feed := openSSE(t, ts, id)
	defer feed.cancel()
	for _, enabled := range []bool{true, false} {
		desktopCatalog(t, ts, map[string]any{"action": "server", "name": "catalog", "enabled": enabled}, 200)
		desktopCatalog(t, ts, map[string]any{"action": "tool", "name": "Read", "enabled": enabled}, 200)
		if status, data := postJSON(t, ts, "POST", "/api/sessions/"+id+"/messages", map[string]string{"content": "show tools"}, "", nil); status != 202 {
			t.Fatalf("turn %d %s", status, data)
		}
		for {
			ev := feed.next(t)
			if ev.Type == EventError {
				t.Fatal(ev.Message)
			}
			if ev.Type == EventSessionUpdated {
				break
			}
		}
		select {
		case names := <-requests:
			if slices.Contains(names, "Read") != enabled || slices.Contains(names, "mcp__catalog__echo") != enabled || slices.Contains(names, "ToolSearch") {
				t.Fatalf("enabled=%v tools=%v", enabled, names)
			}
		default:
			t.Fatal("missing provider request")
		}
	}
}
