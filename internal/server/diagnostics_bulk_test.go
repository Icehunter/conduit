package server

import (
	"net/http"
	"slices"
	"testing"

	"github.com/icehunter/conduit/internal/settings"
)

func TestDesktopBulkRules(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	writeConduitConfig(t, `{"permissions":{"allow":["Read"],"deny":["Edit","Edit(secret)","Write","Edit"],"ask":["Read","Read(pattern)"],"keep":true},"other":true}`)
	read := func() (settings.Permissions, string) {
		t.Helper()
		p, v, err := settings.UserPermissionRules()
		if err != nil {
			t.Fatal(err)
		}
		return p, v
	}
	_, original := read()
	pair := []string{"Edit", "Read"}
	for _, tc := range []struct {
		name    string
		tools   []string
		kind    string
		confirm bool
		status  int
	}{
		{"empty", []string{}, "ask", true, 400},
		{"duplicate", []string{"Read", "Read"}, "deny", true, 400},
		{"bad last tool", []string{"Edit", "Read(*)"}, "remove", true, 400},
		{"question", []string{"Edit", "AskUserQuestion"}, "deny", true, 400},
		{"no allows", pair, "allow", true, 400},
		{"no consent", pair, "remove", false, 400},
		{"ask", pair, "ask", true, 204},
		{"stale", pair, "remove", true, 409},
		{"deny", pair, "deny", true, 204},
		{"remove", pair, "remove", true, 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, before := read()
			rev := before
			if tc.status == 409 {
				rev = original
			}
			code, body := postJSON(t, ts, http.MethodPost, "/api/diagnostics/rule", map[string]any{"tools": tc.tools, "kind": tc.kind, "confirmed": tc.confirm, "revision": rev}, "", nil)
			if code != tc.status {
				t.Fatalf("%d %s", code, body)
			}
			p, after := read()
			if code != 204 {
				if before != after {
					t.Fatal("invalid batch changed permissions")
				}
				return
			}
			wantAsk := []string{"Read(pattern)"}
			wantDeny := []string{"Edit(secret)", "Write"}
			switch tc.kind {
			case "ask":
				wantAsk = append(wantAsk, pair...)
			case "deny":
				wantDeny = append(wantDeny, pair...)
			}
			if !slices.Equal(p.Ask, wantAsk) || !slices.Equal(p.Deny, wantDeny) || !slices.Equal(p.Allow, []string{"Read"}) {
				t.Fatalf("unexpected restrictions: %+v", p)
			}
			stored := readConduitConfig(t)
			if stored["other"] != true || stored["permissions"].(map[string]any)["keep"] != true {
				t.Fatal("unknown fields lost")
			}
		})
	}
}
