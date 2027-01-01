package settings

import (
	"encoding/json"
	"fmt"
)

// DesktopTools is private to this checkout. The approval value is a digest
// of the selected configuration, never a copy of the server's credentials.
type DesktopTools struct {
	Disabled []string          `json:"disabled,omitempty"`
	Approved map[string]string `json:"approved,omitempty"`
}

func UpdateDesktopTools(cwd string, change func(*DesktopTools)) error {
	return updateConduitProjectRaw(cwd, func(project map[string]json.RawMessage) error {
		var prefs DesktopTools
		if data, ok := project["desktopTools"]; ok {
			if err := json.Unmarshal(data, &prefs); err != nil {
				return fmt.Errorf("settings: read desktop tools: %w", err)
			}
		}
		change(&prefs)
		data, err := json.Marshal(prefs)
		if err != nil {
			return fmt.Errorf("settings: encode desktop tools: %w", err)
		}
		project["desktopTools"] = data
		return nil
	})
}
