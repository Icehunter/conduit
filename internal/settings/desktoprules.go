package settings

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
)

// ErrStaleRules means another editor changed the user permissions since display.
var ErrStaleRules = errors.New("Conduit permission rules changed")

// UserPermissionRules returns the Conduit user overlay alone. Caller must
// project the lists onto known tool names before displaying them.
func UserPermissionRules() (Permissions, string, error) {
	conduitConfigMu.Lock()
	defer conduitConfigMu.Unlock()
	_, _, rules, revision, err := readUserRules()
	return rules, revision, err
}

func readUserRules() (map[string]json.RawMessage, map[string]json.RawMessage, Permissions, string, error) {
	var rules Permissions
	raw := make(map[string]json.RawMessage)
	fields := make(map[string]json.RawMessage)
	body, err := os.ReadFile(ConduitSettingsPath())
	if err != nil && !os.IsNotExist(err) {
		return nil, nil, rules, "", fmt.Errorf("read user settings: %w", err)
	}
	if err == nil && (json.Unmarshal(body, &raw) != nil || raw == nil) {
		return nil, nil, rules, "", errors.New("invalid user settings")
	}
	perms := raw["permissions"]
	if len(perms) > 0 && (json.Unmarshal(perms, &fields) != nil || fields == nil || json.Unmarshal(perms, &rules) != nil) {
		return nil, nil, rules, "", errors.New("invalid permissions")
	}
	return raw, fields, rules, fmt.Sprintf("%x", sha256.Sum256(perms)), nil
}

// ChangeUserRule changes a single exact built-in restriction. Never replace
// allow lists, permission modes, project-local rules, or unknown fields.
func ChangeUserRule(tool, kind, revision string, remove bool) error {
	conduitConfigMu.Lock()
	defer conduitConfigMu.Unlock()
	raw, fields, rules, current, err := readUserRules()
	if err != nil {
		return err
	}
	if current != revision {
		return ErrStaleRules
	}
	var list []string
	switch kind {
	case "deny":
		list = rules.Deny
	case "ask":
		list = rules.Ask
	default:
		return errors.New("invalid rule type")
	}
	if slices.Contains(list, tool) != remove {
		return ErrStaleRules
	}
	if remove {
		list = removeFrom(list, tool)
	} else {
		list = append(list, tool)
	}
	fields[kind], err = json.Marshal(list)
	if err != nil {
		return fmt.Errorf("encode permission list: %w", err)
	}
	return saveUserRules(raw, fields)
}

// SetUserRules replaces exact Ask and Deny entries for validated built-ins
// in a single revision-checked user settings write. Other scopes are untouched.
func SetUserRules(tools []string, kind, revision string) error {
	if len(tools) == 0 || (kind != "ask" && kind != "deny" && kind != "remove") {
		return errors.New("invalid bulk rules")
	}
	conduitConfigMu.Lock()
	defer conduitConfigMu.Unlock()
	raw, fields, rules, current, err := readUserRules()
	if err != nil {
		return err
	}
	if current != revision {
		return ErrStaleRules
	}
	for key, list := range map[string][]string{"ask": rules.Ask, "deny": rules.Deny} {
		updated := slices.DeleteFunc(slices.Clone(list), func(entry string) bool { return slices.Contains(tools, entry) })
		if key == kind {
			updated = append(updated, tools...)
		}
		if slices.Equal(list, updated) {
			continue
		}
		fields[key], err = json.Marshal(updated)
		if err != nil {
			return fmt.Errorf("encode %s permission list: %w", key, err)
		}
	}
	return saveUserRules(raw, fields)
}

// ChangeUserMode persists an explicitly confirmed desktop mode.
func ChangeUserMode(mode, revision string) error {
	if mode != "default" && mode != "plan" && mode != "acceptEdits" && mode != "acceptEditsLive" {
		return errors.New("unsupported desktop mode")
	}
	conduitConfigMu.Lock()
	defer conduitConfigMu.Unlock()
	raw, fields, _, current, err := readUserRules()
	if err != nil {
		return err
	}
	if current != revision {
		return ErrStaleRules
	}
	fields["defaultMode"], err = json.Marshal(mode)
	if err != nil {
		return fmt.Errorf("encode mode: %w", err)
	}
	return saveUserRules(raw, fields)
}

func saveUserRules(raw, fields map[string]json.RawMessage) error {
	var err error
	raw["permissions"], err = json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("encode permissions: %w", err)
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	return writeFileAtomic(ConduitSettingsPath(), append(out, '\n'))
}
