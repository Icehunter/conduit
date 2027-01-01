package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

// ProviderForRole resolves a named role to a provider. Missing roles fall back
// to the default role when configured.
func (m *Merged) ProviderForRole(role string) (*ActiveProviderSettings, bool) {
	if m == nil {
		return nil, false
	}
	if role == "" {
		role = RoleDefault
	}
	if provider, ok := m.providerForRoleRef(role); ok {
		return provider, true
	}
	return nil, false
}

// ImplementCandidates lists, in resolution order, the providers that can serve
// the implement role: the role's own provider first, then the other MCP
// members of its role pool in pool order. It is nil when no implement provider
// is configured.
func (m *Merged) ImplementCandidates() []*ActiveProviderSettings {
	impl, ok := m.ProviderForRole(RoleImplement)
	if !ok {
		return nil
	}
	out := []*ActiveProviderSettings{impl}
	roleRef := m.Roles[RoleImplement]
	pool, ok := m.ProviderPools[m.RolePools[RoleImplement]]
	if !ok {
		return out
	}
	for _, key := range pool.Members {
		if key == roleRef {
			continue
		}
		if p, ok := m.Providers[key]; ok && p.Kind == ProviderKindMCP {
			out = append(out, &p)
		}
	}
	return out
}

func (m *Merged) providerForRoleRef(role string) (*ActiveProviderSettings, bool) {
	if m == nil {
		return nil, false
	}
	ref := m.Roles[role]
	if ref == "" {
		return nil, false
	}
	provider, ok := m.Providers[ref]
	if !ok {
		return nil, false
	}
	if !m.providerAvailable(provider) {
		return nil, false
	}
	cp := provider
	return &cp, true
}

func (m *Merged) providerAvailable(provider ActiveProviderSettings) bool {
	switch provider.Kind {
	case ProviderKindClaudeSubscription, ProviderKindAnthropicAPI:
		if provider.Kind == ProviderKindAnthropicAPI && provider.Credential != "" {
			return ValidateProviderSettings(provider) == nil
		}
		return m.accountProviderAvailable(provider)
	case ProviderKindOpenAICompatible:
		return ValidateProviderSettings(provider) == nil
	default:
		return true
	}
}

func (m *Merged) accountProviderAvailable(provider ActiveProviderSettings) bool {
	if provider.Account == "" {
		return false
	}
	accounts, ok := m.accountStore()
	if !ok || len(accounts.Accounts) == 0 {
		return false
	}
	if entry, ok := accounts.Accounts[provider.Account]; ok {
		return providerKindMatchesAccount(provider.Kind, entry.Kind)
	}
	for _, entry := range accounts.Accounts {
		if entry.Email == provider.Account && providerKindMatchesAccount(provider.Kind, entry.Kind) {
			return true
		}
	}
	return false
}

func (m *Merged) accountStore() (accountStoreSettings, bool) {
	if m == nil {
		return accountStoreSettings{}, false
	}
	path := ConduitSettingsPath()
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return accountStoreSettings{}, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || len(raw["accounts"]) == 0 {
		return accountStoreSettings{}, false
	}
	var accounts accountStoreSettings
	if err := json.Unmarshal(raw["accounts"], &accounts); err != nil {
		return accountStoreSettings{}, false
	}
	return accounts, true
}

type accountStoreSettings struct {
	Active   string                          `json:"active"`
	Accounts map[string]accountEntrySettings `json:"accounts"`
}

type accountEntrySettings struct {
	Email            string    `json:"email"`
	Kind             string    `json:"kind,omitempty"`
	DisplayName      string    `json:"display_name,omitempty"`
	OrganizationName string    `json:"organization_name,omitempty"`
	SubscriptionType string    `json:"subscription_type,omitempty"`
	AddedAt          time.Time `json:"added_at,omitempty"`
}

func providerKindMatchesAccount(providerKind, accountKind string) bool {
	switch providerKind {
	case ProviderKindAnthropicAPI:
		return accountKind == "anthropic-console"
	case ProviderKindClaudeSubscription:
		return accountKind == "" || accountKind == "claude-ai"
	default:
		return false
	}
}

// ProviderChainForRole returns the ordered list of providers for the given role.
// If no chain is configured for role, falls back to the single ProviderForRole
// result. Returns nil, false if no provider is available for the role.
func (m *Merged) ProviderChainForRole(role string) ([]ActiveProviderSettings, bool) {
	if m == nil {
		return nil, false
	}
	if role == "" {
		role = RoleDefault
	}
	chain := m.ProviderChains[role]
	if len(chain) == 0 {
		// No chain configured — fall back to single-provider behaviour.
		if p, ok := m.ProviderForRole(role); ok {
			return []ActiveProviderSettings{*p}, true
		}
		return nil, false
	}
	result := make([]ActiveProviderSettings, 0, len(chain))
	for _, key := range chain {
		p, ok := m.Providers[key]
		if !ok {
			continue
		}
		if !m.providerAvailable(p) {
			continue
		}
		result = append(result, p)
	}
	if len(result) == 0 {
		return nil, false
	}
	return result, true
}

// SaveActiveProvider persists the active default provider and mirrors it into
// providers + roles.default.
func SaveActiveProvider(value ActiveProviderSettings) error {
	return SaveRoleProvider(RoleDefault, value)
}

// SaveRoleProvider persists a provider and assigns it to role.
func SaveRoleProvider(role string, value ActiveProviderSettings) error {
	return SaveProviderAssignments(role, []ActiveProviderSettings{value})
}

// SaveProviderAssignments atomically registers the selected providers and
// replaces one role or the ordered council list. An empty list clears it.
func SaveProviderAssignments(role string, selected []ActiveProviderSettings) error {
	if len(selected) > 1 && role != "council" {
		return fmt.Errorf("only the council accepts multiple providers")
	}
	keys := make([]string, 0, len(selected))
	for _, value := range selected {
		if err := ValidateProviderSettings(value); err != nil {
			return err
		}
		keys = append(keys, ProviderKey(value))
	}
	conduitConfigMu.Lock()
	defer conduitConfigMu.Unlock()
	path := ConduitSettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := readRawObject(path)
	if err != nil {
		return err
	}

	if raw == nil {
		return fmt.Errorf("expected a configuration object")
	}
	if role == "" {
		role = RoleDefault
	}

	providers := map[string]ActiveProviderSettings{}
	if existing := raw["providers"]; len(existing) > 0 {
		if err := json.Unmarshal(existing, &providers); err != nil {
			return err
		}
	}
	roles := map[string]string{}
	if existing := raw["roles"]; len(existing) > 0 {
		if err := json.Unmarshal(existing, &roles); err != nil {
			return err
		}
	}
	var pools map[string]ProviderPoolSettings
	if existing := raw["providerPools"]; len(existing) > 0 {
		if err := json.Unmarshal(existing, &pools); err != nil {
			return err
		}
		if canonicalizePoolRefs(providers, pools) {
			encoded, err := json.Marshal(pools)
			if err != nil {
				return err
			}
			raw["providerPools"] = encoded
		}
	}
	// Retain unrecognized provider fields when assigning an existing model.
	var entries map[string]json.RawMessage
	if existing := raw["providers"]; len(existing) > 0 {
		if err := json.Unmarshal(existing, &entries); err != nil {
			return err
		}
	}
	if entries == nil {
		entries = make(map[string]json.RawMessage)
	}
	for key, p := range providers {
		if canonical := ProviderKey(p); canonical != key {
			entries[canonical] = entries[key]
			delete(entries, key)
		}
	}
	_, roles, _ = CanonicalizeProviderRegistry(providers, roles)
	for i, value := range selected {
		key := keys[i]
		if previous, ok := providers[key]; ok && reflect.DeepEqual(previous, value) {
			continue
		}
		entries[key], err = json.Marshal(value)
		if err != nil {
			return err
		}
	}
	encodedProviders, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	raw["providers"] = encodedProviders

	switch {
	case role == "council":
		// Match the /model picker's council roster values.
		for i, key := range keys {
			keys[i] = "provider:" + key
		}
		encoded, err := json.Marshal(keys)
		if err != nil {
			return err
		}
		raw["councilProviders"] = encoded
	case len(keys) == 0:
		delete(roles, role)
	default:
		roles[role] = keys[0]
	}
	encodedRoles, err := json.Marshal(roles)
	if err != nil {
		return err
	}
	raw["roles"] = encodedRoles

	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(out, '\n'))
}

// SaveProviderEntry persists a configured provider without changing any role.
func SaveProviderEntry(value ActiveProviderSettings) error {
	if err := ValidateProviderSettings(value); err != nil {
		return err
	}
	return UpdateConduitConfig(func(cfg *ConduitConfig) {
		if cfg.Providers == nil {
			cfg.Providers = map[string]ActiveProviderSettings{}
		}
		canonicalizePoolRefs(cfg.Providers, cfg.ProviderPools)
		cfg.Providers, cfg.Roles, _ = CanonicalizeProviderRegistry(cfg.Providers, cfg.Roles)
		cfg.Providers[ProviderKey(value)] = value
	})
}

// SaveDiscoveredProviderModels persists model-specific entries derived from a
// base provider and leaves roles unchanged.
func SaveDiscoveredProviderModels(base ActiveProviderSettings, models []string) error {
	if base.Model != "" {
		base.Model = ""
	}
	if err := ValidateProviderSettings(base); err != nil {
		return err
	}
	if len(models) == 0 {
		return nil
	}
	return UpdateConduitConfig(func(cfg *ConduitConfig) {
		if cfg.Providers == nil {
			cfg.Providers = map[string]ActiveProviderSettings{}
		}
		canonicalizePoolRefs(cfg.Providers, cfg.ProviderPools)
		cfg.Providers, cfg.Roles, _ = CanonicalizeProviderRegistry(cfg.Providers, cfg.Roles)
		for _, model := range models {
			model = strings.TrimSpace(model)
			if model == "" {
				continue
			}
			next := base
			next.Model = model
			cfg.Providers[ProviderKey(next)] = next
		}
	})
}

// DeleteProviderEntry removes a provider and clears any roles that reference it.
func DeleteProviderEntry(key string) error {
	return UpdateConduitConfig(func(cfg *ConduitConfig) {
		if cfg.Providers != nil {
			delete(cfg.Providers, key)
		}
		if cfg.Roles != nil {
			for role, ref := range cfg.Roles {
				if ref == key {
					delete(cfg.Roles, role)
				}
			}
		}
	})
}

// ClearRoleProvider removes the provider assignment for a role.
func ClearRoleProvider(role string) error {
	return SaveProviderAssignments(role, nil)
}

// RepairConduitProviderRegistry canonicalizes provider keys persisted in
// conduit.json and rewrites matching role references. It is intentionally
// narrow: invalid providers and missing refs remain for UI validation.
func RepairConduitProviderRegistry() error {
	cfg, err := LoadConduitConfig()
	if err != nil {
		return err
	}
	if len(cfg.Providers) == 0 && len(cfg.Roles) == 0 {
		return nil
	}
	poolChanged := canonicalizePoolRefs(cfg.Providers, cfg.ProviderPools)
	providers, roles, changed := CanonicalizeProviderRegistry(cfg.Providers, cfg.Roles)
	changed = changed || poolChanged
	cfg.Providers = providers
	cfg.Roles = roles
	if migrated := migrateLegacyProviderKinds(&cfg); migrated {
		changed = true
	}
	if !changed {
		return nil
	}
	return SaveConduitConfig(cfg)
}

func migrateLegacyProviderKinds(cfg *ConduitConfig) bool {
	if cfg == nil || len(cfg.Providers) == 0 {
		return false
	}
	changed := false
	for key, provider := range cfg.Providers {
		if provider.Kind != "openai-responses" {
			continue
		}
		provider.Kind = ProviderKindOpenAICompatible
		if provider.Model == "" {
			provider.Model = "gpt-5.5"
		}
		newKey := ProviderKey(provider)
		if newKey == key {
			cfg.Providers[key] = provider
			changed = true
			continue
		}
		delete(cfg.Providers, key)
		cfg.Providers[newKey] = provider
		for role, ref := range cfg.Roles {
			if ref == key {
				cfg.Roles[role] = newKey
			}
		}
		changed = true
	}
	return changed
}

// ProviderKey returns a deterministic config key for a provider.
func ProviderKey(value ActiveProviderSettings) string {
	kind := value.Kind
	if kind == "" {
		kind = "provider"
	}
	if value.EndpointID != "" {
		key := kind + ".endpoint." + value.EndpointID
		if value.Model != "" {
			key += "." + value.Model
		}
		return key
	}
	switch value.Kind {
	case ProviderKindMCP:
		if value.Server != "" {
			return kind + "." + value.Server
		}
	case ProviderKindClaudeSubscription:
		if value.Account != "" && value.Model != "" {
			return kind + "." + value.Account + "." + value.Model
		}
		if value.Model != "" {
			return kind + "." + value.Model
		}
	case ProviderKindAnthropicAPI:
		if value.Account != "" && value.Model != "" {
			return kind + "." + value.Account + "." + value.Model
		}
		if value.Credential != "" && value.Model != "" {
			return kind + "." + value.Credential + "." + value.Model
		}
		if value.Model != "" {
			return kind + "." + value.Model
		}
		if value.Credential != "" {
			return kind + "." + value.Credential
		}
	case ProviderKindOpenAICompatible:
		if value.Credential != "" && value.Model != "" {
			return kind + "." + value.Credential + "." + value.Model
		}
		if value.Model != "" {
			return kind + "." + value.Model
		}
		if value.Credential != "" {
			return kind + "." + value.Credential
		}
	default:
		if value.Credential != "" {
			return kind + "." + value.Credential
		}
		if value.Model != "" {
			return kind + "." + value.Model
		}
	}
	return kind + ".default"
}
