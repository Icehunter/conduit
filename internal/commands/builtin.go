package commands

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/catalog"
	"github.com/icehunter/conduit/internal/coordinator"
	"github.com/icehunter/conduit/internal/mcp"
	internalmodel "github.com/icehunter/conduit/internal/model"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/provider/codex"
	"github.com/icehunter/conduit/internal/provider/copilot"
	"github.com/icehunter/conduit/internal/provider/xai"
	"github.com/icehunter/conduit/internal/settings"
)

// RegisterBuiltins adds the standard slash commands to r.
// compact and model commands that need external state are wired in the TUI.
func RegisterBuiltins(r *Registry) {
	r.Register(Command{
		Name:        "help",
		Description: "Show available slash commands",
		Handler:     helpHandler(r),
	})
	r.Register(Command{
		Name:        "commands",
		Description: "Open the slash command picker",
		Handler:     func(string) Result { return Result{Type: "commands"} },
	})
	r.Register(Command{
		Name:        "?",
		Description: "Show keyboard shortcut help",
		Handler:     func(args string) Result { return Result{Type: "help_overlay", Text: strings.TrimSpace(args)} },
	})
	r.Register(Command{
		Name:        "clear",
		Description: "Clear the conversation history and start fresh",
		Handler:     func(string) Result { return Result{Type: "clear"} },
	})
	r.Register(Command{
		Name:        "exit",
		Description: "Exit claude",
		Handler:     func(string) Result { return Result{Type: "exit"} },
	})
	r.Register(Command{
		Name:        "quit",
		Description: "Exit claude",
		Handler:     func(string) Result { return Result{Type: "exit"} },
	})
	// Register /bug with an empty version placeholder; callers that have the
	// real binary version (e.g. cmd/conduit) should call RegisterBugCommand.
	RegisterBugCommand(r, "")
}

// RegisterModelCommand adds /model with the current model name and a setter.
func RegisterModelCommand(
	r *Registry,
	getModel func() string,
	setModel func(string),
	getAccountProviders func() []settings.ActiveProviderSettings,
	manager *mcp.Manager,
	providers map[string]settings.ActiveProviderSettings,
	modelCatalog *catalog.Catalog,
) {
	modelHandler := func(args string) Result {
		args = strings.TrimSpace(args)

		// --refresh triggers an async catalog fetch, not the picker.
		if args == "--refresh" {
			return Result{Type: "catalog-refresh"}
		}

		role := settings.RoleDefault
		if strings.HasPrefix(args, "--role ") {
			rest := strings.TrimSpace(strings.TrimPrefix(args, "--role "))
			parts := strings.SplitN(rest, " ", 2)
			if len(parts) > 0 && parts[0] != "" {
				role = normalizeProviderRole(parts[0])
			}
			args = ""
			if len(parts) > 1 {
				args = strings.TrimSpace(parts[1])
			}
		}
		if args == "" {
			accountProviders := currentAccountProviders(getAccountProviders)
			provider := firstAccountProvider(accountProviders)
			// Only show MCP items when the current provider is MCP-kind.
			// Detect this by checking if the current model value is a
			// "local:" selector (setModel stores the raw picker value).
			curModel := getModel()
			hasMCP := strings.HasPrefix(curModel, "local:")
			var localItems []PickerOption
			if hasMCP {
				localItems = localModelPickerItems(manager, providers, settings.ProviderKindMCP)
			}
			customItems := customModelPickerItems(providers, modelCatalog)
			items := make([]PickerOption, 0, len(accountProviders)*4+len(localItems)+len(customItems))
			for _, provider := range accountProviders {
				items = append(items, accountModelPickerItems(provider)...)
			}
			items = append(items, customItems...)
			items = append(items, localItems...)
			return pickerResultItems("model", "Switch Model", currentModelValue(getModel(), provider), items)
		}
		if args == "local" {
			args = "local:" + defaultLocalServer
		}
		if strings.HasPrefix(args, "local:") {
			server := strings.TrimSpace(strings.TrimPrefix(args, "local:"))
			if server == "" {
				server = defaultLocalServer
			}
			provider := configuredMCPProviderForServer(providers, server)
			if provider == nil {
				provider = &settings.ActiveProviderSettings{
					Kind:          settings.ProviderKindMCP,
					Server:        server,
					Model:         localModelName(manager, server),
					DirectTool:    defaultLocalDirectTool,
					ImplementTool: defaultLocalImplementTool,
				}
			}
			if provider.Model == "" {
				provider.Model = localModelName(manager, server)
			}
			if provider.DirectTool == "" {
				provider.DirectTool = defaultLocalDirectTool
			}
			if provider.ImplementTool == "" {
				provider.ImplementTool = defaultLocalImplementTool
			}
			return Result{
				Type:     "provider-switch",
				Role:     role,
				Provider: provider,
			}
		}
		// Normalise shorthand names.
		accountProviders := currentAccountProviders(getAccountProviders)
		provider := firstAccountProvider(accountProviders)
		if strings.HasPrefix(args, "provider:") {
			key := strings.TrimSpace(strings.TrimPrefix(args, "provider:"))
			if selected, ok := configuredProviderByKey(providers, key, modelCatalog); ok {
				if selected.Kind == settings.ProviderKindOpenAICompatible {
					selected.Account = ""
				}
				if role == settings.RoleDefault && selected.Model != "" && selected.Kind != settings.ProviderKindOpenAICompatible {
					setModel(selected.Model)
					internalmodel.SetOverride(selected.Model)
				}
				return Result{
					Type:     "provider-switch",
					Model:    selected.Model,
					Role:     role,
					Text:     fmt.Sprintf("Switched to %s", selected.Model),
					Provider: &selected,
				}
			}
			if selected, ok := accountProviderByKey(accountProviders, key, modelCatalog); ok {
				if role == settings.RoleDefault {
					setModel(selected.Model)
					internalmodel.SetOverride(selected.Model)
				}
				return Result{
					Type:     "provider-switch",
					Model:    selected.Model,
					Role:     role,
					Text:     fmt.Sprintf("Switched to %s", selected.Model),
					Provider: &selected,
				}
			}
		}
		if strings.HasPrefix(args, "anthropic-api:") {
			provider.Kind = settings.ProviderKindAnthropicAPI
			args = strings.TrimSpace(strings.TrimPrefix(args, "anthropic-api:"))
		} else if strings.HasPrefix(args, "claude-subscription:") {
			provider.Kind = settings.ProviderKindClaudeSubscription
			args = strings.TrimSpace(strings.TrimPrefix(args, "claude-subscription:"))
		}
		name := resolveModelName(args)
		if role == settings.RoleDefault {
			setModel(name)
			internalmodel.SetOverride(name)
		}
		return Result{
			Type:  "provider-switch",
			Model: name,
			Role:  role,
			Text:  fmt.Sprintf("Switched to %s", name),
			Provider: &settings.ActiveProviderSettings{
				Kind:    provider.Kind,
				Model:   name,
				Account: provider.Account,
			},
		}
	}
	r.Register(Command{
		Name:        "model",
		Description: "Show or switch the active model (/model [name] | --refresh)",
		Handler:     modelHandler,
	})
	r.Register(Command{
		Name:        "models",
		Description: "Open the model picker (/models | --refresh to update catalog)",
		Handler:     modelHandler,
	})
}

func currentAccountProviders(getAccountProviders func() []settings.ActiveProviderSettings) []settings.ActiveProviderSettings {
	if getAccountProviders == nil {
		return []settings.ActiveProviderSettings{{Kind: settings.ProviderKindClaudeSubscription}}
	}
	var out []settings.ActiveProviderSettings
	seen := map[string]bool{}
	for _, provider := range getAccountProviders() {
		switch provider.Kind {
		case settings.ProviderKindAnthropicAPI, settings.ProviderKindClaudeSubscription:
			key := provider.Kind + "\x00" + provider.Account
			if !seen[key] {
				out = append(out, settings.ActiveProviderSettings{
					Kind:    provider.Kind,
					Account: provider.Account,
				})
				seen[key] = true
			}
		}
	}
	return out
}

func firstAccountProvider(providers []settings.ActiveProviderSettings) settings.ActiveProviderSettings {
	if len(providers) == 0 {
		return settings.ActiveProviderSettings{}
	}
	return providers[0]
}

// accountProviderByKey resolves an explicit "provider:kind.account.model-id"
// key (e.g. from a saved council-provider list, or a role assignment
// persisted in conduit.json) against every known Claude model, not just the
// picker's 4-item curated shortlist (AccountModelNames) — a key referencing
// any valid model, old or new, curated-shortlist or not, must still resolve.
func accountProviderByKey(providers []settings.ActiveProviderSettings, key string, modelCatalog *catalog.Catalog) (settings.ActiveProviderSettings, bool) {
	for _, provider := range providers {
		for _, model := range allAnthropicModelIDs(modelCatalog) {
			candidate := provider
			candidate.Model = model
			if settings.ProviderKey(candidate) == key {
				return candidate, true
			}
		}
	}
	return settings.ActiveProviderSettings{}, false
}

// allAnthropicModelIDs returns every Claude model ID conduit currently knows
// about — the recognition set for parsing an explicit provider key. Distinct
// from AccountModelNames, which is a curated 4-item shortlist for picker
// display. Unions the passed-in (live-fetched/cached, when available)
// catalog with the builtin snapshot rather than picking one: the builtin
// list still carries retired models (claude-3-opus-20240229 and similar)
// that a live model-listing API no longer returns but an old persisted
// provider key might still reference — that recognition must not regress
// just because the live list superseded the picker display.
func allAnthropicModelIDs(modelCatalog *catalog.Catalog) []string {
	seen := make(map[string]bool)
	var ids []string
	add := func(models []catalog.ModelInfo) {
		for _, m := range models {
			if seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
	}
	if modelCatalog != nil {
		add(modelCatalog.ForProvider("anthropic"))
	}
	add(catalog.Builtin().ForProvider("anthropic"))
	return ids
}

func configuredProviderByKey(providers map[string]settings.ActiveProviderSettings, key string, modelCatalog *catalog.Catalog) (settings.ActiveProviderSettings, bool) {
	if len(providers) == 0 || key == "" {
		return settings.ActiveProviderSettings{}, false
	}
	if provider, ok := providers[key]; ok {
		return provider, true
	}
	for _, provider := range providers {
		if settings.ProviderKey(provider) == key {
			return provider, true
		}
	}
	if provider, ok := catalogProviderByKey(providers, key, modelCatalog); ok {
		return provider, true
	}
	// Fallback for discovered-model keys: try stripping the model suffix.
	// A discovered model key looks like "openai-compatible.5090.nail-35b-a3b",
	// and the stored provider key is "openai-compatible.5090".
	if dot := strings.LastIndex(key, "."); dot > 0 {
		parentKey := key[:dot]
		if p, ok := configuredProviderByKey(providers, parentKey, modelCatalog); ok {
			if p.Kind == settings.ProviderKindOpenAICompatible {
				p.Model = key[dot+1:]
				return p, true
			}
		}
	}
	return settings.ActiveProviderSettings{}, false
}

func accountModelPickerItems(provider settings.ActiveProviderSettings) []PickerOption {
	section := "Claude Subscription"
	if provider.Kind == settings.ProviderKindAnthropicAPI {
		section = "Anthropic API"
	}
	if provider.Account != "" {
		section += " · " + provider.Account
	}
	models := AccountModelNames()
	return []PickerOption{
		{Label: section, Section: true},
		{Value: providerPickerValue(provider, models[0]), Label: "Opus 5.6   — default"},
		{Value: providerPickerValue(provider, models[1]), Label: "Fable 5.2  — most capable"},
		{Value: providerPickerValue(provider, models[2]), Label: "Sonnet 5.6 — balanced"},
		{Value: providerPickerValue(provider, models[3]), Label: "Haiku 5.5  — fastest, cheapest"},
	}
}

// AccountModelNames is a curated 4-tier shortlist (default / most capable /
// balanced / fastest), not the full catalog: internal/catalog/builtin.go has
// the rest. models[0] must stay in sync with internalmodel.Default: its label
// above literally says "default", so a mismatch here makes that label a lie.
// CC 2.1.358 split the two: the default model is the current Opus, the most
// capable is the current Fable.
func AccountModelNames() []string {
	return []string{internalmodel.Default, "claude-fable-5-2", "claude-sonnet-5-6", "claude-haiku-5-5"}
}

func customModelPickerItems(providers map[string]settings.ActiveProviderSettings, modelCatalog *catalog.Catalog) []PickerOption {
	if len(providers) == 0 {
		return nil
	}
	keys := make([]string, 0, len(providers))
	for key := range providers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := make([]PickerOption, 0, len(keys)*2)
	type openAIGroup struct {
		label string
		items []PickerOption
		seen  map[string]bool
	}
	openAIGroups := map[string]*openAIGroup{}
	openAIOrder := []string{}
	for _, key := range keys {
		provider := providers[key]
		label, ok := customModelPickerSection(provider)
		if !ok {
			continue
		}
		if provider.Kind == settings.ProviderKindOpenAICompatible {
			accountKey := provider.Credential + "\x00" + provider.BaseURL
			group := openAIGroups[accountKey]
			if group == nil {
				group = &openAIGroup{label: label, seen: map[string]bool{}}
				openAIGroups[accountKey] = group
				openAIOrder = append(openAIOrder, accountKey)
			}
			catalogModels := catalogModelIDsForProvider(provider, modelCatalog)
			for _, modelID := range catalogModels {
				if group.seen[modelID] {
					continue
				}
				next := provider
				next.Model = modelID
				group.items = append(group.items, PickerOption{Value: "provider:" + settings.ProviderKey(next), Label: modelID})
				group.seen[modelID] = true
			}
			if provider.Model != "" {
				if !group.seen[provider.Model] {
					group.items = append(group.items, PickerOption{Value: "provider:" + settings.ProviderKey(provider), Label: provider.Model})
					group.seen[provider.Model] = true
				}
			}
			continue
		}
		// Non-OpenAI-compatible providers.
		if provider.Model == "" {
			continue
		}
		items = append(items, PickerOption{Label: label, Section: true})
		items = append(items, PickerOption{Value: "provider:" + settings.ProviderKey(provider), Label: provider.Model})
	}
	for _, accountKey := range openAIOrder {
		group := openAIGroups[accountKey]
		if group == nil || len(group.items) == 0 {
			continue
		}
		items = append(items, PickerOption{Label: group.label, Section: true})
		items = append(items, group.items...)
	}
	return items
}

func catalogModelIDsForProvider(provider settings.ActiveProviderSettings, modelCatalog *catalog.Catalog) []string {
	slug := catalogSlugForProvider(provider)

	// Known slug: use the catalog.
	if slug != "" {
		if modelCatalog == nil {
			return nil
		}
		return modelIDsFromCatalog(modelCatalog, slug)
	}

	// Unknown endpoint (e.g. local llama.cpp, LM Studio, vLLM).
	// Fall back to the live server to discover models.
	if provider.Kind != settings.ProviderKindOpenAICompatible || provider.BaseURL == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	infos, err := api.ListModelsForOpenAICompatible(ctx, provider.BaseURL, http.DefaultClient)
	if err != nil || len(infos) == 0 {
		return nil
	}
	return modelIDsFromList(infos)
}

func modelIDsFromCatalog(catalog *catalog.Catalog, slug string) []string {
	if catalog == nil {
		return nil
	}
	ids := make([]string, 0, len(catalog.Models))
	seen := map[string]bool{}
	if slug == "openrouter" {
		for _, info := range catalog.Models {
			id := strings.TrimSpace(info.ID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return ids
	}
	for _, info := range catalog.ForProvider(slug) {
		id := strings.TrimSpace(info.ID)
		if id == "" {
			continue
		}
		if _, rest, ok := strings.Cut(id, "/"); ok {
			id = rest
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func modelIDsFromList(infos []catalog.ModelInfo) []string {
	ids := make([]string, 0, len(infos))
	seen := map[string]bool{}
	for _, info := range infos {
		id := strings.TrimSpace(info.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func catalogSlugForProvider(provider settings.ActiveProviderSettings) string {
	baseURL := strings.ToLower(provider.BaseURL)
	credential := strings.ToLower(strings.TrimSpace(provider.Credential))
	switch {
	case strings.Contains(baseURL, "openrouter.ai") || credential == "openrouter":
		return "openrouter"
	case strings.Contains(baseURL, "generativelanguage.googleapis.com") || credential == "gemini" || credential == "google":
		return "google"
	case strings.Contains(baseURL, "api.openai.com") || credential == "openai":
		return "openai"
	default:
		return ""
	}
}

func catalogProviderByKey(providers map[string]settings.ActiveProviderSettings, key string, _ *catalog.Catalog) (settings.ActiveProviderSettings, bool) {
	for _, provider := range providers {
		if provider.Model == "" {
			continue
		}
		if settings.ProviderKey(provider) == key {
			return provider, true
		}
	}
	return settings.ActiveProviderSettings{}, false
}

func customModelPickerSection(provider settings.ActiveProviderSettings) (string, bool) {
	switch provider.Kind {
	case settings.ProviderKindOpenAICompatible:
		if strings.HasPrefix(provider.Credential, "github-copilot") || strings.Contains(strings.ToLower(provider.BaseURL), "api.githubcopilot.com") {
			label := "GitHub Copilot"
			if provider.Credential != "" && provider.Credential != copilot.ProviderID {
				label += " · " + provider.Credential
			}
			return label, true
		}
		if strings.HasPrefix(provider.Credential, "chatgpt-codex") || strings.Contains(strings.ToLower(provider.BaseURL), "chatgpt.com/backend-api/codex") {
			label := "ChatGPT / Codex"
			if provider.Credential != "" && provider.Credential != codex.ProviderID {
				label += " · " + provider.Credential
			}
			return label, true
		}
		if strings.HasPrefix(provider.Credential, xai.ProviderID) {
			label := xai.DisplayName
			if provider.Credential != xai.ProviderID {
				label += " · " + provider.Credential
			}
			return label, true
		}
		label := "OpenAI-compatible"
		if provider.Credential != "" {
			label += " · credential " + provider.Credential
		}
		return label, true
	case settings.ProviderKindAnthropicAPI:
		if provider.Credential == "" || provider.Account != "" {
			return "", false
		}
		return "Anthropic API · credential " + provider.Credential, true
	default:
		return "", false
	}
}

func providerPickerValue(provider settings.ActiveProviderSettings, model string) string {
	if provider.Kind == settings.ProviderKindOpenAICompatible {
		return "provider:" + settings.ProviderKey(provider)
	}
	if provider.Account != "" {
		provider.Model = model
		return "provider:" + settings.ProviderKey(provider)
	}
	if provider.Kind == settings.ProviderKindAnthropicAPI {
		return "anthropic-api:" + model
	}
	return "claude-subscription:" + model
}

func currentModelValue(model string, provider settings.ActiveProviderSettings) string {
	if strings.HasPrefix(model, "local:") {
		return model
	}
	if provider.Kind == "" {
		return model
	}
	return providerPickerValue(provider, model)
}

func normalizeProviderRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case settings.RoleDefault:
		return settings.RoleDefault
	case settings.RoleMain:
		return settings.RoleMain
	case settings.RoleBackground, "bg":
		return settings.RoleBackground
	case settings.RolePlanning, "plan":
		return settings.RolePlanning
	case settings.RoleImplement, "implementation":
		return settings.RoleImplement
	case settings.RoleReview:
		return settings.RoleReview
	default:
		return settings.RoleDefault
	}
}

// RegisterCompactCommand adds /compact that callers implement by returning Type=="compact".
func RegisterCompactCommand(r *Registry) {
	r.Register(Command{
		Name:        "compact",
		Description: "Summarise conversation history to save context",
		Handler:     func(args string) Result { return Result{Type: "compact", Text: args} },
	})
}

func helpHandler(r *Registry) Handler {
	return func(string) Result {
		var sb strings.Builder
		sb.WriteString("Available slash commands:\n\n")
		for _, cmd := range r.All() {
			if cmd.Name == "quit" {
				continue // deduplicate exit/quit
			}
			fmt.Fprintf(&sb, "  %-12s %s\n", "/"+cmd.Name, cmd.Description)
		}
		return Result{Type: "text", Text: strings.TrimRight(sb.String(), "\n")}
	}
}

// RegisterPermissionsCommand adds /permissions showing current mode and allow/deny/ask lists.
func RegisterPermissionsCommand(r *Registry, gate *permissions.Gate) {
	r.Register(Command{
		Name:        "permissions",
		Description: "Show current permission mode and allow/deny/ask rules",
		Handler: func(_ string) Result {
			if gate == nil {
				return Result{Type: "text", Text: "Permissions: no gate configured (all tools allowed)"}
			}
			var sb strings.Builder
			fmt.Fprintf(&sb, "Permission mode: %s\n", gate.Mode())

			allow, deny, ask := gate.Lists()

			if len(allow) == 0 {
				sb.WriteString("\nAllow list: (empty)\n")
			} else {
				sb.WriteString("\nAllow list:\n")
				for _, r := range allow {
					fmt.Fprintf(&sb, "  %s\n", r)
				}
			}

			if len(deny) == 0 {
				sb.WriteString("\nDeny list: (empty)\n")
			} else {
				sb.WriteString("\nDeny list:\n")
				for _, r := range deny {
					fmt.Fprintf(&sb, "  %s\n", r)
				}
			}

			if len(ask) == 0 {
				sb.WriteString("\nAsk list: (empty)\n")
			} else {
				sb.WriteString("\nAsk list:\n")
				for _, r := range ask {
					fmt.Fprintf(&sb, "  %s\n", r)
				}
			}

			return Result{Type: "text", Text: strings.TrimRight(sb.String(), "\n")}
		},
	})
}

// RegisterHooksCommand adds /hooks showing configured hook matchers.
func RegisterHooksCommand(r *Registry, hooksConfig *settings.HooksSettings) {
	r.Register(Command{
		Name:        "hooks",
		Description: "Show configured PreToolUse/PostToolUse/SessionStart/Stop/UserPromptSubmit hooks",
		Handler: func(_ string) Result {
			if hooksConfig == nil {
				return Result{Type: "text", Text: "Hooks: no hooks configured"}
			}

			var sb strings.Builder
			printMatchers := func(label string, matchers []settings.HookMatcher) {
				if len(matchers) == 0 {
					fmt.Fprintf(&sb, "%s: (none)\n", label)
					return
				}
				fmt.Fprintf(&sb, "%s:\n", label)
				for _, m := range matchers {
					matcher := m.Matcher
					if matcher == "" {
						matcher = "(all tools)"
					}
					for _, h := range m.Hooks {
						fmt.Fprintf(&sb, "  [%s] %s\n", matcher, h.Command)
					}
				}
			}

			printMatchers("PreToolUse", hooksConfig.PreToolUse)
			printMatchers("PostToolUse", hooksConfig.PostToolUse)
			printMatchers("SessionStart", hooksConfig.SessionStart)
			printMatchers("Stop", hooksConfig.Stop)
			printMatchers("UserPromptSubmit", hooksConfig.UserPromptSubmit)

			return Result{Type: "text", Text: strings.TrimRight(sb.String(), "\n")}
		},
	})
}

// RegisterCoordinatorCommand adds /coordinator that toggles coordinator mode on/off.
// When active, the agent acts as an orchestrator managing sub-agent workers.
func RegisterCoordinatorCommand(r *Registry) {
	r.Register(Command{
		Name:        "coordinator",
		Description: "Toggle coordinator mode — orchestrate tasks across multiple sub-agent workers",
		Handler: func(_ string) Result {
			coordinator.SetActive(!coordinator.IsActive())
			if coordinator.IsActive() {
				return Result{
					Type: "coordinator-toggle",
					Text: "Coordinator mode enabled. You are now an orchestrator. Use the Task tool to spawn workers and manage parallel workstreams.\n\nType /coordinator again to disable.",
				}
			}
			return Result{
				Type: "coordinator-toggle",
				Text: "Coordinator mode disabled. Back to standard agent mode.",
			}
		},
	})
}

// resolveModelName expands shorthand model names to their full API IDs.
func resolveModelName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	// Bare family name resolves to that family's current flagship — was
	// wrongly mapping both "opus" and "fable" to claude-opus-4-8 (Fable
	// wasn't reachable via its own shorthand at all).
	case "opus":
		return "claude-opus-5-6"
	case "fable":
		return "claude-fable-5-2"
	case "sonnet":
		return "claude-sonnet-5-6"
	case "haiku":
		return "claude-haiku-5-5"
	case "mythos":
		return "claude-mythos-5-2"
	// Explicit version shorthand still names that exact model, not whatever
	// is currently the flagship.
	case "opus5.6", "opus-5.6":
		return "claude-opus-5-6"
	case "opus5.5", "opus-5.5":
		return "claude-opus-5-5"
	case "opus5", "opus-5":
		return "claude-opus-5"
	case "opus4.8", "opus-4.8":
		return "claude-opus-4-8"
	case "opus4", "opus-4":
		return "claude-opus-4-8"
	case "fable5.2", "fable-5.2":
		return "claude-fable-5-2"
	case "mythos5.2", "mythos-5.2":
		return "claude-mythos-5-2"
	case "fable5.1", "fable-5.1":
		return "claude-fable-5-1"
	case "fable5", "fable-5":
		return "claude-fable-5"
	case "sonnet5.6", "sonnet-5.6":
		return "claude-sonnet-5-6"
	case "sonnet5.5", "sonnet-5.5":
		return "claude-sonnet-5-5"
	case "sonnet5", "sonnet-5":
		return "claude-sonnet-5"
	case "sonnet4", "sonnet-4", "sonnet4.6", "sonnet-4.6":
		return "claude-sonnet-4-6"
	case "haiku5.5", "haiku-5.5":
		return "claude-haiku-5-5"
	case "haiku4", "haiku-4", "haiku4.5", "haiku-4.5":
		return "claude-haiku-4-5-20251001"
	}
	return s
}
