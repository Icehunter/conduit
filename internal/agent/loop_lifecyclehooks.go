package agent

import (
	"context"
	"strings"

	"github.com/icehunter/conduit/internal/hooks"
	"github.com/icehunter/conduit/internal/settings"
)

// lifecycleHooks returns the hooks config and session id shared by the
// lifecycle events. A nil config or an empty event list means no hooks fire.
func (l *Loop) lifecycleHooks() (*settings.HooksSettings, string) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.cfg.Hooks, l.cfg.SessionID
}

// RunSessionEnd fires the SessionEnd hooks. reason is "clear", "logout" or
// "exit". Advisory — never blocks.
func (l *Loop) RunSessionEnd(ctx context.Context, reason string) {
	hc, sid := l.lifecycleHooks()
	if hc == nil || len(hc.SessionEnd) == 0 {
		return
	}
	hooks.RunSessionEnd(ctx, hc.SessionEnd, sid, reason)
}

// runSubagentStop fires the SubagentStop hooks when a sub-agent finishes.
func (l *Loop) runSubagentStop(ctx context.Context) {
	hc, sid := l.lifecycleHooks()
	if hc == nil || len(hc.SubagentStop) == 0 {
		return
	}
	hooks.RunSubagentStop(ctx, hc.SubagentStop, sid)
}

// RunPreCompact fires the PreCompact hooks before a compaction runs and returns
// the instructions for the summarizer: customInstructions plus any
// additionalContext the hooks returned. trigger is "manual" or "auto".
func (l *Loop) RunPreCompact(ctx context.Context, trigger, customInstructions string) string {
	hc, sid := l.lifecycleHooks()
	if hc == nil || len(hc.PreCompact) == 0 {
		return customInstructions
	}
	var custom *string
	if customInstructions != "" {
		custom = &customInstructions
	}
	extra := hooks.RunPreCompact(ctx, hc.PreCompact, sid, trigger, custom).AdditionalContext
	return strings.TrimSpace(customInstructions + "\n\n" + extra)
}

// runNotification fires the Notification hooks when conduit asks the user for
// something. message describes the notice.
func (l *Loop) runNotification(ctx context.Context, message string) {
	hc, sid := l.lifecycleHooks()
	if hc == nil || len(hc.Notification) == 0 {
		return
	}
	hooks.RunNotification(ctx, hc.Notification, sid, message)
}
