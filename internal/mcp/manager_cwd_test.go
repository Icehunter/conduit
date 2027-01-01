package mcp

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

func TestConfiguredServerDirectory(t *testing.T) {
	t.Setenv("CONDUIT_CONFIG_DIR", t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	parent, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager()
	defer mgr.Close()
	cfg := ServerConfig{Command: exe, Args: []string{"-test.run=^TestConfiguredServerHelper$"}, Env: map[string]string{"CONDUIT_TEST_CWD_SERVER": "1"}, Scope: ScopeLocal}
	for _, name := range []string{"alpha", "beta"} {
		cwd := t.TempDir()
		mgr.ConnectConfigured(t.Context(), name, cfg, cwd, true)
		server, ok := mgr.Server(name)
		if !ok || server.Status != StatusConnected {
			t.Fatalf("server %s failed to initialize: %+v", name, server)
		}
		want, err := os.Stat(cwd)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.Stat(server.Instructions)
		if err != nil || !os.SameFile(want, got) {
			t.Fatalf("server %s started in %q, want %q", name, server.Instructions, cwd)
		}
	}
	if now, err := os.Getwd(); err != nil || now != parent {
		t.Fatalf("sidecar directory changed from %q to %q", parent, now)
	}
}

func TestConfiguredServerHelper(t *testing.T) {
	if os.Getenv("CONDUIT_TEST_CWD_SERVER") != "1" {
		return
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var req jsonrpcRequest
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			t.Fatal(err)
		}
		if req.Method == "notifications/initialized" {
			continue
		}
		res := map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"instructions": cwd, "tools": []ToolDef{}}}
		if err := json.NewEncoder(os.Stdout).Encode(res); err != nil {
			t.Fatal(err)
		}
	}
}
