package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"

	"github.com/icehunter/conduit/internal/settings"
)

// settingsView is the contract's GET/PUT /api/settings shape:
// {accounts, providers, model, onboardingComplete, display_name, active} —
// the current config as the TUI sees it. providers/model/onboardingComplete
// come from settings.Load (the merged layers the TUI reads); accounts and
// the active-account fields come from conduit.json's account store, which
// is not part of the merged view.
type settingsView struct {
	Accounts           []accountView                              `json:"accounts"`
	Providers          map[string]settings.ActiveProviderSettings `json:"providers"`
	Model              string                                     `json:"model"`
	OnboardingComplete bool                                       `json:"onboardingComplete"`
	DisplayName        string                                     `json:"display_name"`
	Active             string                                     `json:"active"`
}

// accountView is one entry of the account store.
type accountView struct {
	Key              string `json:"key"`
	Email            string `json:"email,omitempty"`
	DisplayName      string `json:"display_name,omitempty"`
	Kind             string `json:"kind,omitempty"`
	OrganizationName string `json:"organization_name,omitempty"`
	SubscriptionType string `json:"subscription_type,omitempty"`
}

// handleGetSettings implements GET /api/settings.
func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	view, err := s.settingsView()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// settingsView builds the contract's settings response from the merged
// settings layers and the conduit.json account store.
func (s *Server) settingsView() (settingsView, error) {
	cfg, err := settings.LoadConduitConfig()
	if err != nil {
		return settingsView{}, fmt.Errorf("server: load conduit config: %w", err)
	}
	merged, err := settings.Load(s.cwd)
	if err != nil {
		return settingsView{}, fmt.Errorf("server: load settings: %w", err)
	}
	view := settingsView{
		Accounts:           []accountView{},
		Providers:          merged.Providers,
		Model:              merged.Model,
		OnboardingComplete: merged.OnboardingComplete,
	}
	if view.Providers == nil {
		view.Providers = map[string]settings.ActiveProviderSettings{}
	}
	if cfg.Accounts != nil {
		view.Active = cfg.Accounts.Active
		keys := make([]string, 0, len(cfg.Accounts.Accounts))
		for key := range cfg.Accounts.Accounts {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			entry := cfg.Accounts.Accounts[key]
			av := accountView{
				Key:              key,
				Email:            entry.Email,
				DisplayName:      entry.DisplayName,
				Kind:             entry.Kind,
				OrganizationName: entry.OrganizationName,
				SubscriptionType: entry.SubscriptionType,
			}
			view.Accounts = append(view.Accounts, av)
			if key == cfg.Accounts.Active && view.DisplayName == "" {
				if av.DisplayName != "" {
					view.DisplayName = av.DisplayName
				} else {
					view.DisplayName = av.Email
				}
			}
		}
	}
	return view, nil
}

// handlePutSettings implements PUT /api/settings: an RFC 7396-style partial
// merge-write of the conduit.json config. The submitted subset is deep-merged
// over the current file (a JSON null deletes its key; anything else
// replaces it), written back atomically, and the response carries the new
// full settings view.
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var patch map[string]json.RawMessage
	if !decodeJSON(w, r, &patch) {
		return
	}
	if len(patch) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "empty settings patch")
		return
	}
	path := settings.ConduitSettingsPath()
	current := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			writeError(w, http.StatusInternalServerError, "internal", fmt.Sprintf("read conduit config: %v", err))
			return
		}
	} else if len(data) > 0 {
		if err := json.Unmarshal(data, &current); err != nil {
			writeError(w, http.StatusInternalServerError, "internal", fmt.Sprintf("parse conduit config: %v", err))
			return
		}
	}
	merged, err := mergePatch(current, patch)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	out, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", fmt.Sprintf("marshal settings: %v", err))
		return
	}
	if err := atomicWriteFile(path, append(out, '\n'), 0o600); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	view, err := s.settingsView()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// mergePatch applies an RFC 7396 merge patch: nested objects are merged
// recursively, a null value deletes the key, and any other value replaces
// it.
func mergePatch(target, patch map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	for key, patchVal := range patch {
		if string(patchVal) == "null" {
			delete(target, key)
			continue
		}
		if targetVal, ok := target[key]; ok {
			var targetObj, patchObj map[string]json.RawMessage
			targetErr := json.Unmarshal(targetVal, &targetObj)
			patchErr := json.Unmarshal(patchVal, &patchObj)
			if targetErr == nil && patchErr == nil && targetObj != nil && patchObj != nil {
				merged, err := mergePatch(targetObj, patchObj)
				if err != nil {
					return nil, err
				}
				encoded, err := json.Marshal(merged)
				if err != nil {
					return nil, fmt.Errorf("server: merge settings patch: %w", err)
				}
				target[key] = encoded
				continue
			}
		}
		target[key] = patchVal
	}
	return target, nil
}
