package settings

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
)

// RemoveProviderGroup updates the user registry and all references in one write.
// Account-backed catalogs require a separately confirmed account ID. Stored
// credentials, provider-side accounts and session files are never deleted.
func RemoveProviderGroup(selected map[string]ActiveProviderSettings, disconnectAccount string) error {
	conduitConfigMu.Lock()
	defer conduitConfigMu.Unlock()
	path := ConduitSettingsPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg ConduitConfig
	if err = json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	if err = validateCodingFields(data); err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err = json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if len(selected) == 0 || raw == nil {
		return fmt.Errorf("no provider selected")
	}
	var entries map[string]json.RawMessage
	if raw["providers"] != nil {
		if err = json.Unmarshal(raw["providers"], &entries); err != nil {
			return err
		}
	}
	changes := map[string]any{}
	removed := map[string]bool{}
	linked := false
	for key, p := range selected {
		existing, saved := cfg.Providers[key]
		if saved && !reflect.DeepEqual(existing, p) {
			return fmt.Errorf("provider changed, reload settings")
		}
		if disconnectAccount != "" {
			if cfg.Accounts == nil {
				return fmt.Errorf("account no longer linked")
			}
			acct, ok := cfg.Accounts.Accounts[disconnectAccount]
			if !ok || !providerKindMatchesAccount(p.Kind, acct.Kind) || p.Account == "" || (p.Account != disconnectAccount && p.Account != acct.Email) {
				return fmt.Errorf("account does not match selected provider")
			}
			linked = true
			for _, ref := range []string{acct.Email, disconnectAccount} {
				if ref != "" {
					p.Account = ref
					removed[ProviderKey(p)] = true
				}
			}
		} else if !saved {
			return fmt.Errorf("only providers saved in your profile can be removed")
		}
		removed[key] = true
		delete(entries, key)
		delete(cfg.Providers, key)
	}
	if linked {
		// Never disconnect an account while unconfirmed entries still depend on it.
		acct := cfg.Accounts.Accounts[disconnectAccount]
		for _, p := range cfg.Providers {
			if p.Account != "" && (p.Account == disconnectAccount || p.Account == acct.Email) && providerKindMatchesAccount(p.Kind, acct.Kind) {
				return fmt.Errorf("another provider uses this account")
			}
		}
		var store, accounts map[string]json.RawMessage
		if err = json.Unmarshal(raw["accounts"], &store); err != nil {
			return err
		}
		if err = json.Unmarshal(store["accounts"], &accounts); err != nil {
			return err
		}
		delete(accounts, disconnectAccount)
		store["accounts"], err = json.Marshal(accounts)
		if err != nil {
			return err
		}
		if cfg.Accounts.Active == disconnectAccount || cfg.Accounts.Active == acct.Email {
			delete(store, "active")
		}
		changes["accounts"] = store
	}
	if entries != nil {
		changes["providers"] = entries
	}
	matches := func(ref string) bool { return removed[strings.TrimPrefix(ref, "provider:")] }
	if p, ok := selected[cfg.Roles[RoleDefault]]; ok && p.Model == cfg.Model {
		delete(raw, "model")
	}
	maps.DeleteFunc(cfg.Roles, func(_ string, key string) bool { return matches(key) })
	maps.DeleteFunc(cfg.CouncilRoles, func(key, _ string) bool { return matches(key) })
	if matches(cfg.CouncilSynthesizer) {
		delete(raw, "councilSynthesizer")
	}
	cfg.CouncilProviders = slices.DeleteFunc(cfg.CouncilProviders, matches)
	for role, chain := range cfg.ProviderChains {
		filtered := slices.DeleteFunc(chain, matches)
		if len(filtered) == 0 && len(chain) > 0 {
			delete(cfg.ProviderChains, role)
		} else {
			cfg.ProviderChains[role] = filtered
		}
	}
	for name, pool := range cfg.ProviderPools {
		members := slices.DeleteFunc(pool.Members, matches)
		if len(members) == len(pool.Members) {
			continue
		}
		if len(members) == 0 {
			delete(cfg.ProviderPools, name)
			maps.DeleteFunc(cfg.RolePools, func(_ string, n string) bool { return n == name })
		} else {
			pool.Members = members
			maps.DeleteFunc(pool.MaxConcurrent, func(key string, _ int) bool { return matches(key) })
			cfg.ProviderPools[name] = pool
		}
	}
	for key, val := range map[string]any{"roles": cfg.Roles, "councilRoles": cfg.CouncilRoles, "councilProviders": cfg.CouncilProviders, "providerChains": cfg.ProviderChains, "providerPools": cfg.ProviderPools, "rolePools": cfg.RolePools} {
		if raw[key] != nil {
			changes[key] = val
		}
	}
	for k, v := range changes {
		raw[k], err = json.Marshal(v)
		if err != nil {
			return err
		}
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(out, '\n'))
}
