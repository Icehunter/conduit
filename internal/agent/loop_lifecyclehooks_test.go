package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
)

func newLifecycleLoop(t *testing.T, hooks *settings.HooksSettings) *Loop {
	t.Helper()
	c := api.NewClient(api.Config{BaseURL: "http://127.0.0.1:1"}, nil)
	return NewLoop(c, tool.NewRegistry(), LoopConfig{
		Model:     "m",
		SessionID: "sess-9",
		Hooks:     hooks,
	})
}

// TestLoop_RunSessionEnd verifies the exported SessionEnd dispatcher fires the
// configured hook with the session id and reason, and is a safe no-op when no
// hooks are configured.
func TestLoop_RunSessionEnd(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "end.json")
	m := settings.HookMatcher{Hooks: []settings.Hook{{Type: "command", Command: "cat > '" + path + "'"}}}

	lp := newLifecycleLoop(t, &settings.HooksSettings{SessionEnd: []settings.HookMatcher{m}})
	lp.RunSessionEnd(context.Background(), "exit")

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("SessionEnd hook did not run: %v", err)
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("parse hook stdin %q: %v", raw, err)
	}
	if v["session_id"] != "sess-9" || v["reason"] != "exit" || v["hook_event_name"] != "SessionEnd" {
		t.Errorf("payload = %v", v)
	}

	// No hooks configured: must not panic and must not create a file.
	empty := newLifecycleLoop(t, nil)
	empty.RunSessionEnd(context.Background(), "exit")
	nilHooks := newLifecycleLoop(t, &settings.HooksSettings{})
	nilHooks.RunSessionEnd(context.Background(), "exit")
}

// TestLoop_RunPreCompact verifies a hook's additionalContext reaches the
// summarizer instructions, after the user's own.
func TestLoop_RunPreCompact(t *testing.T) {
	m := settings.HookMatcher{Matcher: "manual", Hooks: []settings.Hook{{Type: "command", Command: `echo '{"additionalContext":"keep the ticket id"}'`}}}
	lp := newLifecycleLoop(t, &settings.HooksSettings{PreCompact: []settings.HookMatcher{m}})

	if got, want := lp.RunPreCompact(context.Background(), "manual", "be brief"), "be brief\n\nkeep the ticket id"; got != want {
		t.Errorf("manual instructions = %q, want %q", got, want)
	}
	if got := lp.RunPreCompact(context.Background(), "auto", ""); got != "" {
		t.Errorf("a manual-only hook answered an auto compaction: %q", got)
	}
	if got := newLifecycleLoop(t, nil).RunPreCompact(context.Background(), "manual", "be brief"); got != "be brief" {
		t.Errorf("no hooks: instructions = %q, want them unchanged", got)
	}
}
