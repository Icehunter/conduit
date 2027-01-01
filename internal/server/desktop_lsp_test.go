package server

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
)

func TestDesktopLanguageServer(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CONDUIT_CONFIG_DIR", filepath.Join(root, "config"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "legacy"))
	t.Setenv("CLAUDE_CODE_SANDBOXED", "")
	dir := filepath.Join(root, "workspace")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{"go.mod": "module example.org/fixture\n\ngo 1.24\n", "fixture.go": "package fixture\n\nfunc DesktopLanguageProbe() {}\n"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(tool.WithCwd(t.Context(), dir), 15*time.Second)
	defer cancel()
	e := &agentLoopEntry{}
	emit := func(ev Event) { t.Errorf("unexpected event %v", ev) }
	blocked := func(prefs settings.DesktopTools) {
		t.Helper()
		l, closeTools := e.prepareLSP(ctx, dir, prefs, emit)
		defer closeTools()
		if l != nil {
			t.Fatal("unexpected language server")
		}
	}
	blocked(settings.DesktopTools{})
	if err := globalconfig.SetTrusted(dir); err != nil {
		t.Fatal(err)
	}
	blocked(settings.DesktopTools{Disabled: []string{"LSP"}})
	save := func(v settings.LSPServerOverride) {
		t.Helper()
		if err := settings.SaveConduitRawKey("lspServers", map[string]settings.LSPServerOverride{"go": v}); err != nil {
			t.Fatal(err)
		}
	}
	save(settings.LSPServerOverride{Disabled: true})
	blocked(settings.DesktopTools{})
	save(settings.LSPServerOverride{Cmd: filepath.Join(root, "absent")})
	blocked(settings.DesktopTools{})
	t.Run("document symbols", func(t *testing.T) {
		gopls, err := exec.LookPath("gopls")
		if err != nil {
			t.Skip("install gopls for live language server test")
		}
		save(settings.LSPServerOverride{Cmd: gopls, Env: []string{"GOPROXY=off", "GOWORK=off"}})
		l, closeTools := e.prepareLSP(ctx, dir, settings.DesktopTools{}, emit)
		defer closeTools()
		if l == nil {
			t.Fatal("gopls did not start")
		}
		result, err := l.Execute(ctx, json.RawMessage(`{"operation":"documentSymbol","filePath":"fixture.go","line":1,"character":1}`))
		if err != nil || len(result.Content) == 0 || !strings.Contains(result.Content[0].Text, "DesktopLanguageProbe") {
			t.Fatalf("result %+v, err %v", result, err)
		}
	})
}
