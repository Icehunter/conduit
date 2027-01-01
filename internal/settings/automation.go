package settings

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// SaveAutomation updates both user settings in one write. Keep every other
// value raw, including fields added by newer clients inside the same sections.
func SaveAutomation(maxTriggerTokens int, repetitionGuard bool) error {
	conduitConfigMu.Lock()
	defer conduitConfigMu.Unlock()
	path := ConduitSettingsPath()
	raw, err := readRawObject(path)
	if err != nil {
		return fmt.Errorf("read automation settings: %w", err)
	}
	if raw == nil {
		return fmt.Errorf("expected a configuration object")
	}
	for _, patch := range []struct{ section, key, value string }{
		{"compaction", "maxTriggerTokens", strconv.Itoa(maxTriggerTokens)},
		{"ttsr", "repetitionGuard", strconv.FormatBool(repetitionGuard)},
	} {
		var fields map[string]json.RawMessage
		if current, ok := raw[patch.section]; ok {
			if err := json.Unmarshal(current, &fields); err != nil {
				return fmt.Errorf("read %s settings: %w", patch.section, err)
			}
		}
		if fields == nil {
			fields = make(map[string]json.RawMessage)
		}
		fields[patch.key] = json.RawMessage(patch.value)
		raw[patch.section], err = json.Marshal(fields)
		if err != nil {
			return fmt.Errorf("encode %s settings: %w", patch.section, err)
		}
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return fmt.Errorf("encode automation settings: %w", err)
	}
	return writeFileAtomic(path, append(out, '\n'))
}
