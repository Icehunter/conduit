package server

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/icehunter/conduit/internal/settings"
)

type desktopHook struct {
	Event   string `json:"event"`
	Kind    string `json:"kind"`
	Project bool   `json:"project"`
	Blocked bool   `json:"blocked"`
}

type ruleSummary struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Removable bool   `json:"removable"`
}

// Expose event names, types and scopes only. Commands, matchers, permissions
// arguments, URLs, headers, environment values and prompts can contain secrets.
func (d *diagnostics) describePolicy(cwd string, cfg *settings.Merged) {
	h := cfg.Hooks
	for _, group := range []struct {
		event    string
		matchers []settings.HookMatcher
	}{
		{"PreToolUse", h.PreToolUse}, {"PostToolUse", h.PostToolUse}, {"SessionStart", h.SessionStart},
		{"Stop", h.Stop}, {"TeammateIdle", h.TeammateIdle}, {"TaskCreated", h.TaskCreated},
		{"TaskCompleted", h.TaskCompleted}, {"UserPromptSubmit", h.UserPromptSubmit},
		{"SubagentStop", h.SubagentStop}, {"SessionEnd", h.SessionEnd}, {"PreCompact", h.PreCompact},
		{"Notification", h.Notification},
	} {
		for _, matcher := range group.matchers {
			local := matcher.IsProjectLocal(cwd)
			for _, hook := range matcher.Hooks {
				kind := hook.Type
				switch kind {
				case "command", "http", "prompt", "agent":
				default:
					kind = "other"
				}
				d.Hooks = append(d.Hooks, desktopHook{group.event, kind, local, local && !d.Trusted})
			}
		}
	}
	builtins := desktopBuiltins()
	for _, t := range builtins.All() {
		if t.Name() != "AskUserQuestion" {
			d.RuleTools = append(d.RuleTools, t.Name())
		}
	}
	slices.Sort(d.RuleTools)
	user, rev, err := settings.UserPermissionRules()
	if err == nil {
		d.RuleRevision = rev
		d.UserMode = user.DefaultMode
		if d.UserMode == "" {
			d.UserMode = "default"
		}
	}
	for _, group := range []struct {
		kind            string
		rules, editable []string
	}{
		{"deny", cfg.Deny, user.Deny}, {"ask", cfg.Ask, user.Ask}, {"allow", cfg.Allow, nil},
	} {
		for _, rule := range group.rules {
			name, _, conditional := strings.Cut(rule, "(")
			if !slices.Contains(d.RuleTools, name) {
				name = "Custom rule"
			}
			editable := !conditional && name == rule && slices.Contains(group.editable, rule)
			if conditional {
				name += " (conditional)"
			}
			d.Rules = append(d.Rules, ruleSummary{group.kind, name, editable})
		}
	}
}

func (s *Server) handleRuleChange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var patch struct {
		Tool      string   `json:"tool"`
		Tools     []string `json:"tools"`
		Kind      string   `json:"kind"`
		Revision  string   `json:"revision"`
		Remove    bool     `json:"remove"`
		Confirmed bool     `json:"confirmed"`
	}
	if !decodeJSON(w, r, &patch) {
		return
	}
	bulk := patch.Tools != nil
	tools := patch.Tools
	if !bulk {
		tools = []string{patch.Tool}
	}
	validKind := patch.Kind == "ask" || patch.Kind == "deny" || (bulk && patch.Kind == "remove")
	if !patch.Confirmed || patch.Revision == "" || !validKind || len(tools) == 0 || (bulk && (patch.Tool != "" || patch.Remove)) {
		writeError(w, 400, "invalid_request", "Confirm a rule change for one or more built-in tools")
		return
	}
	builtins := desktopBuiltins()
	for i, name := range tools {
		if t, known := builtins.Lookup(name); !known || t.Name() != name || name == "AskUserQuestion" || slices.Contains(tools[:i], name) {
			writeError(w, 400, "invalid_request", "Select distinct built-in tools")
			return
		}
	}
	var err error
	if bulk {
		err = settings.SetUserRules(tools, patch.Kind, patch.Revision)
	} else {
		err = settings.ChangeUserRule(patch.Tool, patch.Kind, patch.Revision, patch.Remove)
	}
	if err != nil {
		if errors.Is(err, settings.ErrStaleRules) {
			writeError(w, 409, "stale", "Rule already set or changed. Reload before trying again.")
			return
		}
		writeError(w, 500, "settings", "Could not save the user rule")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
