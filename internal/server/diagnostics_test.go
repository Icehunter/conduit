package server

import (
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/memdir"
)

func TestDesktopDiagnostics(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	writeConduitConfig(t, strings.Replace(routingFixture, "{", `{
 "compaction":{"future":{"keep":true},"maxTriggerTokens":999},
 "ttsr":{"future":["keep"],"repetitionGuard":true},`, 1))
	want := readConduitConfig(t)
	want["compaction"].(map[string]any)["maxTriggerTokens"] = float64(12345)
	want["ttsr"].(map[string]any)["repetitionGuard"] = false
	dir := memdir.Path(srv.cwd)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.md"), []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	var view diagnostics
	code, body := postJSON(t, ts, http.MethodPost, "/api/diagnostics", map[string]any{"cap": 12345, "guard": false}, "", &view)
	if code != 200 || view.Cap != 12345 || view.Guard || len(view.Memories) != 1 {
		t.Fatalf("diagnostics %d %s", code, body)
	}
	if got := readConduitConfig(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected automation settings edits: got %#v, want %#v", got, want)
	}
	var note struct{ Text string }
	code, _ = postJSON(t, ts, http.MethodGet, "/api/memory/note?name=test.md", nil, "", &note)
	if code != 200 || note.Text != "example" {
		t.Fatalf("%d %+v", code, note)
	}
	code, _ = postJSON(t, ts, http.MethodGet, "/api/memory/note?name=../test.md", nil, "", nil)
	if code != 400 {
		t.Fatalf("traversal %d", code)
	}
	t.Run("refuse symlink", func(t *testing.T) {
		if err := os.Symlink("test.md", filepath.Join(dir, "alias.md")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		code, body := postJSON(t, ts, http.MethodGet, "/api/memory/note?name=alias.md", nil, "", nil)
		if code != http.StatusNotFound || strings.Contains(string(body), "example") {
			t.Fatalf("symlink %d %s", code, body)
		}
		var listed diagnostics
		code, _ = postJSON(t, ts, http.MethodGet, "/api/diagnostics", nil, "", &listed)
		if code != http.StatusOK || len(listed.Memories) != 1 || listed.Memories[0] != "test.md" {
			t.Fatalf("memory list %d %v", code, listed.Memories)
		}
	})
}

func TestAutomationRejectsInvalidSectionWithoutPartialSave(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	const invalid = `{"compaction":{"maxTriggerTokens":321},"ttsr":[]}`
	path := writeConduitConfig(t, invalid)
	code, _ := postJSON(t, ts, http.MethodPost, "/api/diagnostics", map[string]any{"cap": 123, "guard": true}, "", nil)
	if code != http.StatusInternalServerError {
		t.Fatalf("invalid section %d", code)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != invalid {
		t.Fatalf("config changed after error: %s %v", data, err)
	}
}

func TestPlanQuotaRequiresSubscription(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	writeConduitConfig(t, routingFixture)
	code, body := postJSON(t, ts, http.MethodPost, "/api/usage/plan", map[string]string{"provider": "openai-compatible.no-auth:fixture.fixture"}, "", nil)
	if code != 400 || !strings.Contains(string(body), "Select a Claude subscription") {
		t.Fatalf("quota response %d %s", code, body)
	}
}

func TestDesktopRuleChanges(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	writeConduitConfig(t, `{"permissions":{"allow":["Bash(SECRET)"],"keep":true},"future":123}`)
	dir := filepath.Join(srv.cwd, ".conduit")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	project := `{"permissions":{"deny":["Write"]},"hooks":{"PreToolUse":[{"matcher":"SECRET","hooks":[{"type":"command","command":"SECRET"},{"type":"http","url":"SECRET"}]}]}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(project), 0600); err != nil {
		t.Fatal(err)
	}
	load := func() diagnostics {
		t.Helper()
		var view diagnostics
		code, body := postJSON(t, ts, http.MethodGet, "/api/diagnostics", nil, "", &view)
		if code != 200 || strings.Contains(string(body), "SECRET") || len(view.Hooks) != 2 || !view.Hooks[0].Project || !view.Hooks[0].Blocked || view.RuleRevision == "" {
			t.Fatalf("diagnostics %d %s", code, body)
		}
		return view
	}
	v := load()
	for _, tc := range []struct {
		name, tool, kind string
		confirm, remove  bool
		want             int
	}{
		{"no consent", "Bash", "deny", false, false, 400},
		{"no allows", "Bash", "allow", true, false, 400},
		{"invalid tool", "Bash(*)", "deny", true, false, 400},
		{"immutable project rule", "Write", "deny", true, true, 409},
		{"question", "AskUserQuestion", "ask", true, false, 400},
		{"add restriction", "Bash", "deny", true, false, 204},
		{"stale revision", "Read", "ask", true, false, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := postJSON(t, ts, http.MethodPost, "/api/diagnostics/rule", map[string]any{"tool": tc.tool, "kind": tc.kind, "revision": v.RuleRevision, "confirmed": tc.confirm, "remove": tc.remove}, "", nil)
			if code != tc.want {
				t.Fatalf("change %d %s", code, body)
			}
		})
	}
	updated := load()
	if len(updated.Rules) != 3 || updated.RuleRevision == v.RuleRevision || !updated.Rules[0].Removable || updated.Rules[1].Removable {
		t.Fatal(updated.Rules)
	}
	code, body := postJSON(t, ts, http.MethodPost, "/api/diagnostics/rule", map[string]any{"tool": "Bash", "kind": "deny", "revision": updated.RuleRevision, "confirmed": true, "remove": true}, "", nil)
	if code != 204 || len(load().Rules) != 2 {
		t.Fatalf("remove %d %s", code, body)
	}
	stored := readConduitConfig(t)
	permissions := stored["permissions"].(map[string]any)
	if permissions["keep"] != true || stored["future"] != float64(123) || permissions["allow"].([]any)[0] != "Bash(SECRET)" {
		t.Fatal("unrelated fields lost")
	}
}

func TestDesktopMemoryEdits(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	dir := memdir.Path(srv.cwd)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "test.md")
	if err := os.WriteFile(path, []byte("initial"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, note, expected string
		confirmed            bool
		status               int
	}{
		{"missing consent", "test.md", "initial", false, 400},
		{"nested path", "../test.md", "initial", true, 400},
		{"save", "test.md", "initial", true, 204},
		{"stale", "test.md", "initial", true, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := postJSON(t, ts, http.MethodPost, "/api/memory/note?name="+tc.note, map[string]any{"confirmed": tc.confirmed, "expected": tc.expected, "text": tc.name}, "", nil)
			if code != tc.status {
				t.Fatalf("edit %d %s", code, body)
			}
		})
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "save" {
		t.Fatalf("%q %v", got, err)
	}
	t.Run("symlink", func(t *testing.T) {
		if err := os.Symlink("test.md", filepath.Join(dir, "link.md")); err != nil {
			t.Skip(err)
		}
		code, _ := postJSON(t, ts, http.MethodPost, "/api/memory/note?name=link.md", map[string]any{"confirmed": true, "expected": "save", "text": "corrupted"}, "", nil)
		if code != 409 {
			t.Fatal(code)
		}
	})
}
