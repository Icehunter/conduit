package server

import (
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/settings"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
)

func TestDesktopPreferences(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SANDBOXED", "")
	const token = "fixture"
	srv, ts := newTestServer(t, Options{Token: token})
	writeConduitConfig(t, routingFixture)
	cwd, err := filepath.EvalSymlinks(srv.Cwd())
	if err != nil {
		t.Fatal(err)
	}
	_, revision, err := settings.UserPermissionRules()
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "/api/diagnostics/preference?cwd=" + url.QueryEscape(cwd)
	for _, tc := range []struct {
		kind, value string
		confirmed   bool
		code        int
	}{
		{"trust", cwd, false, 400}, {"trust", "/", true, 400}, {"trust", cwd, true, 204}, {"untrust", cwd, true, 204}, {"mode", "bypassPermissions", true, 400}, {"mode", "plan", true, 204}, {"mode", "default", true, 409}, {"style", "missing", true, 400}, {"style", "Learning", true, 204},
	} {
		code, b := postJSON(t, ts, http.MethodPost, endpoint, map[string]any{"kind": tc.kind, "value": tc.value, "confirmed": tc.confirmed, "revision": revision}, token, nil)
		if code != tc.code {
			t.Fatalf("%s %s => %d %s", tc.kind, tc.value, code, b)
		}
		if tc.kind == "trust" || tc.kind == "untrust" {
			trusted, err := globalconfig.IsTrusted(cwd)
			if err != nil || trusted != (tc.kind == "trust" && tc.code == 204) {
				t.Fatalf("trust %v %v", trusted, err)
			}
		}
	}
	cfg, err := settings.Load(cwd)
	if err != nil || cfg.OutputStyle != "Learning" || cfg.DefaultMode != "plan" {
		t.Fatalf("saved preferences missing: %v", err)
	}
}
