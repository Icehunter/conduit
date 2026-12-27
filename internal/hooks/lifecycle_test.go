package hooks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/icehunter/conduit/internal/settings"
)

// captureMatcher returns a command hook that writes its stdin JSON to a temp
// file, plus a reader that returns the parsed payload.
func captureMatcher(t *testing.T) (settings.HookMatcher, func() map[string]any) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "in.json")
	m := settings.HookMatcher{Hooks: []settings.Hook{{Type: "command", Command: "cat > '" + path + "'"}}}
	read := func() map[string]any {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read hook stdin: %v", err)
		}
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("parse hook stdin %q: %v", raw, err)
		}
		return v
	}
	return m, read
}

func TestLifecycleHookPayloads(t *testing.T) {
	tests := []struct {
		name  string
		run   func(context.Context, []settings.HookMatcher, string)
		check func(t *testing.T, v map[string]any)
	}{
		{
			name: "SubagentStop",
			run: func(ctx context.Context, m []settings.HookMatcher, sid string) {
				RunSubagentStop(ctx, m, sid)
			},
			check: func(t *testing.T, v map[string]any) {
				if v["hook_event_name"] != "SubagentStop" || v["session_id"] != "sess-1" {
					t.Errorf("payload = %v", v)
				}
			},
		},
		{
			name: "SessionEnd carries reason",
			run: func(ctx context.Context, m []settings.HookMatcher, sid string) {
				RunSessionEnd(ctx, m, sid, "clear")
			},
			check: func(t *testing.T, v map[string]any) {
				if v["hook_event_name"] != "SessionEnd" || v["reason"] != "clear" {
					t.Errorf("payload = %v", v)
				}
			},
		},
		{
			name: "PreCompact carries trigger and instructions",
			run: func(ctx context.Context, m []settings.HookMatcher, sid string) {
				ci := "keep the tests"
				RunPreCompact(ctx, m, sid, "manual", &ci)
			},
			check: func(t *testing.T, v map[string]any) {
				if v["hook_event_name"] != "PreCompact" || v["trigger"] != "manual" ||
					v["custom_instructions"] != "keep the tests" {
					t.Errorf("payload = %v", v)
				}
			},
		},
		{
			name: "Notification carries message",
			run: func(ctx context.Context, m []settings.HookMatcher, sid string) {
				RunNotification(ctx, m, sid, "permission needed")
			},
			check: func(t *testing.T, v map[string]any) {
				if v["hook_event_name"] != "Notification" || v["message"] != "permission needed" {
					t.Errorf("payload = %v", v)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, read := captureMatcher(t)
			tt.run(context.Background(), []settings.HookMatcher{m}, "sess-1")
			tt.check(t, read())
		})
	}
}

// TestSessionEndMatcherFiresOnReason verifies the reason doubles as the
// matcher token: a "logout" matcher fires for reason logout, not for clear.
func TestSessionEndMatcherFiresOnReason(t *testing.T) {
	dir := t.TempDir()
	clearPath, logoutPath := filepath.Join(dir, "clear.json"), filepath.Join(dir, "logout.json")

	clearM := settings.HookMatcher{Matcher: "logout", Hooks: []settings.Hook{{Type: "command", Command: "cat > '" + clearPath + "'"}}}
	RunSessionEnd(context.Background(), []settings.HookMatcher{clearM}, "s", "clear")
	if _, err := os.Stat(clearPath); err == nil {
		t.Error("logout matcher should not fire for reason clear")
	}

	logoutM := settings.HookMatcher{Matcher: "logout", Hooks: []settings.Hook{{Type: "command", Command: "cat > '" + logoutPath + "'"}}}
	RunSessionEnd(context.Background(), []settings.HookMatcher{logoutM}, "s", "logout")
	if _, err := os.Stat(logoutPath); err != nil {
		t.Errorf("logout matcher should fire for reason logout: %v", err)
	}
}

// TestPreCompactMatcherFiresOnTrigger verifies the trigger doubles as the
// matcher token.
func TestPreCompactMatcherFiresOnTrigger(t *testing.T) {
	dir := t.TempDir()
	manualPath, autoPath := filepath.Join(dir, "manual.json"), filepath.Join(dir, "auto.json")

	manualM := settings.HookMatcher{Matcher: "manual", Hooks: []settings.Hook{{Type: "command", Command: "cat > '" + manualPath + "'"}}}
	RunPreCompact(context.Background(), []settings.HookMatcher{manualM}, "s", "auto", nil)
	if _, err := os.Stat(manualPath); err == nil {
		t.Error("manual matcher should not fire for trigger auto")
	}

	autoM := settings.HookMatcher{Matcher: "auto", Hooks: []settings.Hook{{Type: "command", Command: "cat > '" + autoPath + "'"}}}
	RunPreCompact(context.Background(), []settings.HookMatcher{autoM}, "s", "auto", nil)
	if _, err := os.Stat(autoPath); err != nil {
		t.Errorf("auto matcher should fire for trigger auto: %v", err)
	}
}
