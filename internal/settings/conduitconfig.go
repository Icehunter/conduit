package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const currentConduitConfigSchemaVersion = 1

var conduitConfigMu sync.RWMutex

// ConduitConfig is the typed ~/.conduit/conduit.json shape. It intentionally
// owns Conduit runtime preferences so Claude Code's settings are only an import
// source, not a live dependency after first load.
type ConduitConfig struct {
	// SessionStorage selects local (default) or postgresql. User profile only.
	SessionStorage    string                          `json:"sessionStorage,omitempty"`
	SessionStorageURL string                          `json:"sessionStorageURL,omitempty"`
	ProviderPools     map[string]ProviderPoolSettings `json:"providerPools,omitempty"`
	RolePools         map[string]string               `json:"rolePools,omitempty"`
	DefinitionOfDone  *DefinitionOfDoneSettings       `json:"definitionOfDone,omitempty"`
	Episodes          *EpisodeSettings                `json:"episodes,omitempty"`

	// SchemaURL is the editor-hint "$schema" URL; kept so typed saves do not drop it.
	SchemaURL string `json:"$schema,omitempty"`

	SchemaVersion int `json:"schemaVersion,omitempty"`
	NumStartups   int `json:"numStartups,omitempty"`

	Permissions Permissions       `json:"permissions,omitempty"`
	Hooks       HooksSettings     `json:"hooks,omitempty"`
	Env         map[string]string `json:"env,omitempty"`

	Projects map[string]map[string]json.RawMessage `json:"projects,omitempty"`

	EnabledPlugins     map[string]bool `json:"enabledPlugins,omitempty"`
	OnboardingComplete bool            `json:"onboardingComplete,omitempty"`

	EnabledMcpjsonServers      []string `json:"enabledMcpjsonServers,omitempty"`
	DisabledMcpjsonServers     []string `json:"disabledMcpjsonServers,omitempty"`
	EnableAllProjectMcpServers bool     `json:"enableAllProjectMcpServers,omitempty"`

	Model                       string                            `json:"model,omitempty"`
	Providers                   map[string]ActiveProviderSettings `json:"providers,omitempty"`
	Roles                       map[string]string                 `json:"roles,omitempty"`
	ProviderChains              map[string][]string               `json:"providerChains,omitempty"`
	CouncilProviders            []string                          `json:"councilProviders,omitempty"`
	CouncilMaxRounds            int                               `json:"councilMaxRounds,omitempty"`
	CouncilMemberTimeoutSec     int                               `json:"councilMemberTimeoutSec,omitempty"`
	CouncilSynthesizer          string                            `json:"councilSynthesizer,omitempty"`
	CouncilSynthesizerMaxTokens int                               `json:"councilSynthesizerMaxTokens,omitempty"`
	CouncilConvergenceThreshold float64                           `json:"councilConvergenceThreshold,omitempty"`
	CouncilRoles                map[string]string                 `json:"councilRoles,omitempty"`

	OutputStyle        string                       `json:"outputStyle,omitempty"`
	Theme              string                       `json:"theme,omitempty"`
	UsageStatusEnabled bool                         `json:"usageStatusEnabled,omitempty"`
	MessageThreads     bool                         `json:"messageThreads,omitempty"`
	AgentTeams         bool                         `json:"agentTeams,omitempty"`
	ThemeOverrides     map[string]string            `json:"themeOverrides,omitempty"`
	Themes             map[string]map[string]string `json:"themes,omitempty"`

	// DisableMouse turns off terminal mouse capture so the terminal's native
	// selection works (useful over tmux/ssh). Wheel scroll and click-to-expand
	// are unavailable while it is set; use the keyboard bindings instead.
	DisableMouse bool `json:"disableMouse,omitempty"`

	Accounts *accountStoreSettings `json:"accounts,omitempty"`

	// LSPServers maps langKey (e.g. "go", "typescript") to per-server overrides.
	LSPServers map[string]LSPServerOverride `json:"lspServers,omitempty"`

	// ToolOutput configures tool output truncation limits.
	ToolOutput *ToolOutputConfig `json:"toolOutput,omitempty"`

	// Compaction configures conversation compaction behavior.
	Compaction *CompactionConfig `json:"compaction,omitempty"`

	// RedactSecrets turns masking of secrets (API keys, tokens, private keys,
	// password assignments) in tool results on or off. nil means on.
	RedactSecrets *bool `json:"redactSecrets,omitempty"`
	// TTSR configures mid-stream rules beyond the rule files themselves.
	TTSR *TTSRConfig `json:"ttsr,omitempty"`

	// WebSearch configures the WebSearch tool's provider chain.
	WebSearch *WebSearchConfig `json:"webSearch,omitempty"`
}

// WebSearchConfig holds the WebSearch toggles.
type WebSearchConfig struct {
	// Keyless controls the keyless search tier (Parallel, DuckDuckGo, Mojeek),
	// which sends the query to third parties: "auto" (default) uses it only
	// when no other provider is configured or usable, "always" also falls
	// back to it when a configured provider fails, "never" disables it.
	Keyless string `json:"keyless,omitempty"`
}

// Keyless modes for WebSearchConfig.Keyless.
const (
	WebSearchKeylessAuto   = "auto"
	WebSearchKeylessAlways = "always"
	WebSearchKeylessNever  = "never"
)

// TTSRConfig holds the TTSR toggles.
type TTSRConfig struct {
	// RepetitionGuard interrupts output that has degenerated into a repeating
	// loop. nil means on.
	RepetitionGuard *bool `json:"repetitionGuard,omitempty"`
}

// ToolOutputConfig configures tool output truncation (truncate-to-disk).
type ToolOutputConfig struct {
	// MaxLines is the maximum number of lines before truncating to disk.
	// Default: 2000.
	MaxLines int `json:"maxLines,omitempty"`
	// MaxBytes is the maximum bytes before truncating to disk.
	// Default: 51200 (50KB).
	MaxBytes int `json:"maxBytes,omitempty"`
}

// CompactionConfig configures conversation compaction behavior.
type CompactionConfig struct {
	// KeepRecent is the number of recent tool_results to preserve during
	// micro-compaction. Default: 5.
	KeepRecent int `json:"keepRecent,omitempty"`
	// Reserved is the token budget reserved for model output when calculating
	// usable context. Default: 20000.
	Reserved int `json:"reserved,omitempty"`
	// Auto enables/disables auto-compaction. Default: true.
	Auto *bool `json:"auto,omitempty"`
	// MaxTriggerTokens caps the input-token count at which auto-compaction
	// fires, so a 1M-window model does not wait for 970K tokens. nil uses
	// internalmodel.DefaultAutoCompactTriggerCap; 0 or negative means no cap.
	MaxTriggerTokens *int `json:"maxTriggerTokens,omitempty"`
}

// LSPServerOverride holds per-language-server configuration overrides.
type LSPServerOverride struct {
	Cmd      string   `json:"cmd,omitempty"`
	Args     []string `json:"args,omitempty"`
	Env      []string `json:"env,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
}

func conduitConfigFromSettings(s Settings) ConduitConfig {
	return ConduitConfig{
		SchemaVersion: currentConduitConfigSchemaVersion,
		Permissions:   s.Permissions,
		Hooks:         s.Hooks,
		Env:           s.Env,

		EnabledPlugins:     s.EnabledPlugins,
		OnboardingComplete: s.OnboardingComplete,

		EnabledMcpjsonServers:      s.EnabledMcpjsonServers,
		DisabledMcpjsonServers:     s.DisabledMcpjsonServers,
		EnableAllProjectMcpServers: s.EnableAllProjectMcpServers,

		Model:         s.Model,
		Providers:     s.Providers,
		Roles:         s.Roles,
		ProviderPools: s.ProviderPools, RolePools: s.RolePools, DefinitionOfDone: s.DefinitionOfDone, Episodes: s.Episodes,

		OutputStyle:        s.OutputStyle,
		Theme:              s.Theme,
		UsageStatusEnabled: s.UsageStatusEnabled,
		ThemeOverrides:     s.ThemeOverrides,
		Themes:             s.Themes,
	}
}

func LoadConduitConfig() (ConduitConfig, error) {
	data, err := os.ReadFile(ConduitSettingsPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ConduitConfig{}, nil
		}
		return ConduitConfig{}, err
	}
	if len(data) == 0 {
		return ConduitConfig{}, nil
	}
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return ConduitConfig{}, fmt.Errorf("conduit config: expected an object")
	}
	if err := validateCodingFields(data); err != nil {
		return ConduitConfig{}, fmt.Errorf("conduit config: %w", err)
	}
	var cfg ConduitConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		dec := json.NewDecoder(bytes.NewReader(data))
		if decErr := dec.Decode(&cfg); decErr != nil {
			return ConduitConfig{}, err
		}
	}
	return cfg, nil
}

func SaveConduitConfig(cfg ConduitConfig) error {
	conduitConfigMu.Lock()
	defer conduitConfigMu.Unlock()
	return saveConduitConfigUnlocked(cfg)
}

func saveConduitConfigUnlocked(cfg ConduitConfig) error {
	if cfg.SchemaVersion == 0 {
		cfg.SchemaVersion = currentConduitConfigSchemaVersion
	}
	path := ConduitSettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(out, '\n'))
}

func UpdateConduitConfig(fn func(*ConduitConfig)) error {
	conduitConfigMu.Lock()
	defer conduitConfigMu.Unlock()
	cfg, err := LoadConduitConfig()
	if err != nil {
		return err
	}
	fn(&cfg)
	return saveConduitConfigUnlocked(cfg)
}

func ensureConduitConfigImported() error {
	if _, err := os.Stat(ConduitSettingsPath()); err == nil {
		cfg, err := LoadConduitConfig()
		if err != nil {
			return err
		}
		if cfg.SchemaVersion == 0 {
			// A schema stamp must not discard fields from other clients.
			return saveRawKey(ConduitSettingsPath(), "schemaVersion", currentConduitConfigSchemaVersion)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s, err := readFile(UserSettingsPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	cfg := conduitConfigFromSettings(*s)
	if cfg.SchemaVersion == 0 {
		cfg.SchemaVersion = currentConduitConfigSchemaVersion
	}
	return SaveConduitConfig(cfg)
}

func SaveConduitModel(model string) error {
	return UpdateConduitConfig(func(cfg *ConduitConfig) {
		cfg.Model = model
	})
}

func SaveConduitOutputStyle(name string) error {
	return UpdateConduitConfig(func(cfg *ConduitConfig) {
		cfg.OutputStyle = name
	})
}

func SaveConduitTheme(name string) error {
	return UpdateConduitConfig(func(cfg *ConduitConfig) {
		cfg.Theme = name
	})
}

func SaveConduitUsageStatusEnabled(on bool) error {
	return UpdateConduitConfig(func(cfg *ConduitConfig) {
		cfg.UsageStatusEnabled = on
	})
}

func SaveConduitOnboardingComplete(done bool) error {
	return UpdateConduitConfig(func(cfg *ConduitConfig) {
		cfg.OnboardingComplete = done
	})
}

func SaveConduitEnabledPlugin(pluginID string, enabled bool) error {
	if pluginID == "" {
		return fmt.Errorf("settings: plugin id required")
	}
	return UpdateConduitConfig(func(cfg *ConduitConfig) {
		if cfg.EnabledPlugins == nil {
			cfg.EnabledPlugins = map[string]bool{}
		}
		cfg.EnabledPlugins[pluginID] = enabled
	})
}
