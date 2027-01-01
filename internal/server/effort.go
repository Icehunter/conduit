package server

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/catalog"
	"github.com/icehunter/conduit/internal/model"
	"github.com/icehunter/conduit/internal/session"
	"github.com/icehunter/conduit/internal/settings"
)

func desktopEfforts(name, kind string) []string {
	return desktopProviderEfforts(settings.ActiveProviderSettings{Model: name, Kind: kind})
}

// Keep the picker in step with the transport. High and max both map to
// reasoning_effort=high on OpenAI-compatible endpoints, so offer high once.
func desktopProviderEfforts(p settings.ActiveProviderSettings) []string {
	switch p.Kind {
	case settings.ProviderKindOpenAICompatible:
		if api.SupportsReasoningEffort(p.BaseURL, p.Model, p.ExtraBody) {
			return []string{"low", "normal", "high"}
		}
	case settings.ProviderKindClaudeSubscription, settings.ProviderKindAnthropicAPI:
		info, known := catalog.Builtin().Lookup(p.Model)
		if known && info.Thinking || !known && model.AdaptiveThinkingOnly(p.Model) {
			return []string{"low", "normal", "high", "max"}
		}
	}
	return []string{}
}

// Validate before appending the prompt, including legacy sessions that
// identify their model by family rather than by registry key.
func validateDesktopEffort(cwd, path, effort string) error {
	if _, ok := model.ThinkingBudgets[effort]; !ok {
		return fmt.Errorf("unknown effort level %q", effort)
	}
	cfg, err := settings.Load(cwd)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	if err := expandDesktopProviders(cfg); err != nil {
		return fmt.Errorf("load providers: %w", err)
	}
	details, err := session.ReadDetails(path)
	if err != nil {
		return fmt.Errorf("read session: %w", err)
	}
	key, err := resolveProvider(cfg, details)
	if err != nil {
		return fmt.Errorf("resolve provider: %w", err)
	}
	p := cfg.Providers[key]
	if key == "" {
		p.Kind = settings.ProviderKindClaudeSubscription
	}
	p.Model = cmp.Or(details.Model, p.Model, cfg.Model, model.Resolve())
	if !slices.Contains(desktopProviderEfforts(p), effort) {
		return fmt.Errorf("%s does not support %q effort", p.Model, effort)
	}
	return nil
}
