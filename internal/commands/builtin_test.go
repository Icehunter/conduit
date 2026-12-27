package commands

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/catalog"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/settings"
)

func TestPickerResult_RoundTrip(t *testing.T) {
	r := pickerResult("theme", "Pick a theme", "dark",
		[]string{"dark", "light"}, []string{"Dark", "Light mode"})
	if r.Type != "picker" {
		t.Fatalf("Type = %q, want picker", r.Type)
	}
	if r.Model != "theme" {
		t.Fatalf("Model = %q, want theme", r.Model)
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(r.Text), &got); err != nil {
		t.Fatalf("payload unmarshal: %v", err)
	}
	if got.Title != "Pick a theme" || got.Current != "dark" {
		t.Errorf("title/current mismatch: %+v", got)
	}
	if len(got.Items) != 2 {
		t.Fatalf("items len = %d, want 2", len(got.Items))
	}
	if got.Items[0].Value != "dark" || got.Items[0].Label != "Dark" {
		t.Errorf("item[0] = %+v", got.Items[0])
	}
	if got.Items[1].Label != "Light mode" {
		t.Errorf("item[1] label = %q, want 'Light mode'", got.Items[1].Label)
	}
}

func TestPickerResult_LabelsFallbackToValues(t *testing.T) {
	r := pickerResult("model", "Pick", "", []string{"a", "b", "c"})
	var got pickerPayload
	_ = json.Unmarshal([]byte(r.Text), &got)
	for i, it := range got.Items {
		if it.Label != it.Value {
			t.Errorf("item[%d] label %q should fall back to value %q", i, it.Label, it.Value)
		}
	}
}

func TestRegisterPermissionsCommand_NilGate(t *testing.T) {
	r := New()
	RegisterPermissionsCommand(r, nil)

	result, ok := r.Dispatch("/permissions")
	if !ok {
		t.Fatal("expected /permissions to be registered")
	}
	if result.Type != "text" {
		t.Errorf("result type = %q, want 'text'", result.Type)
	}
	if !strings.Contains(result.Text, "no gate") {
		t.Errorf("nil gate message should mention 'no gate', got: %q", result.Text)
	}
}

func TestRegisterBuiltins_CommandPickerCommand(t *testing.T) {
	r := New()
	RegisterBuiltins(r)

	result, ok := r.Dispatch("/commands")
	if !ok {
		t.Fatal("expected /commands to be registered")
	}
	if result.Type != "commands" {
		t.Errorf("result type = %q, want 'commands'", result.Type)
	}
}

func TestRegisterModelCommand_ModelsAliasOpensPicker(t *testing.T) {
	r := New()
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, nil, nil)

	result, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to be registered")
	}
	if result.Type != "picker" {
		t.Errorf("result type = %q, want 'picker'", result.Type)
	}
	if result.Model != "model" {
		t.Errorf("result model = %q, want 'model'", result.Model)
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	if len(got.Items) < 5 {
		t.Fatalf("picker items len = %d, want at least Claude subscription section and models", len(got.Items))
	}
	if !got.Items[0].Section || got.Items[0].Label != "Claude Subscription" {
		t.Fatalf("first picker item = %#v, want Claude Subscription section", got.Items[0])
	}
}

func TestRegisterModelCommand_ModelsOmitsAccountSectionWithoutAccount(t *testing.T) {
	r := New()
	RegisterModelCommand(r, func() string { return "local:local-router" }, func(string) {}, func() []settings.ActiveProviderSettings { return nil }, nil, nil, nil)

	result, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to be registered")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	for _, item := range got.Items {
		if item.Section && (item.Label == "Claude Subscription" || item.Label == "Anthropic API") {
			t.Fatalf("picker items include stale account section: %#v", got.Items)
		}
	}
}

func TestRegisterModelCommand_ModelsUsesConfiguredProviders(t *testing.T) {
	r := New()
	providers := map[string]settings.ActiveProviderSettings{
		"openai-compatible.github-copilot.gpt-5.1-codex-mini": {
			Kind:       settings.ProviderKindOpenAICompatible,
			Credential: "github-copilot",
			BaseURL:    "https://api.githubcopilot.com/",
			Model:      "gpt-5.1-codex-mini",
		},
	}
	RegisterModelCommand(r, func() string { return "gpt-5.1-codex-mini" }, func(string) {}, nil, nil, providers, nil)

	result, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	found := false
	for _, item := range got.Items {
		if item.Value == "provider:openai-compatible.github-copilot.gpt-5.1-codex-mini" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("picker items missing configured copilot model: %#v", got.Items)
	}
}

func TestRegisterModelCommand_LocalSelectionSwitchesProvider(t *testing.T) {
	r := New()
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, nil, nil)

	result, ok := r.Dispatch("/model local")
	if !ok {
		t.Fatal("expected /model local to dispatch")
	}
	if result.Type != "provider-switch" || result.Provider == nil {
		t.Fatalf("/model local = %#v", result)
	}
	if result.Provider.Kind != "mcp" || result.Provider.Server != "local-router" || result.Provider.DirectTool != "local_direct" {
		t.Fatalf("provider = %#v, want local-router MCP provider", result.Provider)
	}
}

func TestRegisterModelCommand_ConfiguredLocalTargets(t *testing.T) {
	r := New()
	providers := map[string]settings.ActiveProviderSettings{
		"mcp.fast-router": {
			Kind:          "mcp",
			Server:        "fast-router",
			Model:         "llama-fast",
			DirectTool:    "direct",
			ImplementTool: "implement",
		},
	}
	// getModel returns a local: value → MCP items should appear
	RegisterModelCommand(r, func() string { return "local:fast-router" }, func(string) {}, nil, nil, providers, nil)

	result, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	found := false
	for _, item := range got.Items {
		if item.Value == "local:fast-router" && item.Label == "llama-fast" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("picker items missing configured fast-router: %#v", got.Items)
	}

	result, ok = r.Dispatch("/model local:fast-router")
	if !ok {
		t.Fatal("expected /model local:fast-router to dispatch")
	}
	if result.Provider == nil || result.Provider.Server != "fast-router" || result.Provider.DirectTool != "direct" || result.Provider.ImplementTool != "implement" {
		t.Fatalf("provider = %#v, want configured fast-router provider", result.Provider)
	}
}

func TestRegisterModelCommand_ClaudeSelectionSwitchesProvider(t *testing.T) {
	r := New()
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, nil, nil)

	result, ok := r.Dispatch("/model opus")
	if !ok {
		t.Fatal("expected /model opus to dispatch")
	}
	if result.Type != "provider-switch" || result.Provider == nil {
		t.Fatalf("/model opus = %#v", result)
	}
	if result.Provider.Kind != "claude-subscription" || result.Provider.Model != "claude-opus-5-6" {
		t.Fatalf("provider = %#v, want Claude Opus provider", result.Provider)
	}
}

func TestRegisterModelCommand_AnthropicSelectionSwitchesProvider(t *testing.T) {
	r := New()
	RegisterModelCommand(
		r,
		func() string { return "claude-sonnet-4-6" },
		func(string) {},
		func() []settings.ActiveProviderSettings {
			return []settings.ActiveProviderSettings{{Kind: "anthropic-api", Account: "api@example.com"}}
		},
		nil,
		nil,
		nil,
	)

	result, ok := r.Dispatch("/model opus")
	if !ok {
		t.Fatal("expected /model opus to dispatch")
	}
	if result.Type != "provider-switch" || result.Provider == nil {
		t.Fatalf("/model opus = %#v", result)
	}
	if result.Provider.Kind != "anthropic-api" || result.Provider.Model != "claude-opus-5-6" || result.Provider.Account != "api@example.com" {
		t.Fatalf("provider = %#v, want Anthropic API Opus provider", result.Provider)
	}

	picker, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	if !got.Items[0].Section || got.Items[0].Label != "Anthropic API · api@example.com" {
		t.Fatalf("first picker item = %#v, want Anthropic API section", got.Items[0])
	}
	if got.Items[1].Value != "provider:anthropic-api.api@example.com.claude-opus-5-6" {
		t.Fatalf("first model value = %q, want provider key", got.Items[1].Value)
	}
}

func TestRegisterModelCommand_ModelsShowsAllConfiguredAccountProviders(t *testing.T) {
	r := New()
	RegisterModelCommand(
		r,
		func() string { return "claude-sonnet-4-6" },
		func(string) {},
		func() []settings.ActiveProviderSettings {
			return []settings.ActiveProviderSettings{
				{Kind: "anthropic-api", Account: "api@example.com"},
				{Kind: "claude-subscription", Account: "claude@example.com"},
			}
		},
		nil,
		nil,
		nil,
	)

	picker, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	foundAnthropic := false
	foundClaude := false
	for _, item := range got.Items {
		if item.Section && item.Label == "Anthropic API · api@example.com" {
			foundAnthropic = true
		}
		if item.Section && item.Label == "Claude Subscription · claude@example.com" {
			foundClaude = true
		}
	}
	if !foundAnthropic || !foundClaude {
		t.Fatalf("picker sections anthropic=%v claude=%v items=%#v", foundAnthropic, foundClaude, got.Items)
	}
}

func TestRegisterModelCommand_ModelsShowsMultipleClaudeAccounts(t *testing.T) {
	r := New()
	RegisterModelCommand(
		r,
		func() string { return "claude-sonnet-4-6" },
		func(string) {},
		func() []settings.ActiveProviderSettings {
			return []settings.ActiveProviderSettings{
				{Kind: "claude-subscription", Account: "work@example.com"},
				{Kind: "claude-subscription", Account: "personal@example.com"},
			}
		},
		nil,
		nil,
		nil,
	)

	picker, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	foundWork := false
	foundPersonal := false
	for _, item := range got.Items {
		if item.Section && item.Label == "Claude Subscription · work@example.com" {
			foundWork = true
		}
		if item.Section && item.Label == "Claude Subscription · personal@example.com" {
			foundPersonal = true
		}
	}
	if !foundWork || !foundPersonal {
		t.Fatalf("picker sections work=%v personal=%v items=%#v", foundWork, foundPersonal, got.Items)
	}
}

// TestResolveModelName is a regression test: resolveModelName used to map
// BOTH "opus" and "fable" shorthand to claude-opus-4-8 — "/model fable" gave
// you Opus, not Fable, and neither reached the current flagship of its own
// family. Bare family names now resolve to that family's current flagship;
// explicit version shorthand still names that exact model.
func TestResolveModelName(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"opus", "claude-opus-5-6"},
		{"OPUS", "claude-opus-5-6"},
		{"opus5.6", "claude-opus-5-6"},
		{"opus5", "claude-opus-5"},
		{"opus-5", "claude-opus-5"},
		{"opus5.5", "claude-opus-5-5"},
		{"sonnet-5.6", "claude-sonnet-5-6"},
		{"sonnet-5.5", "claude-sonnet-5-5"},
		{"opus4.8", "claude-opus-4-8"},
		{"opus-4.8", "claude-opus-4-8"},
		{"fable", "claude-fable-5-2"},
		{"fable5.2", "claude-fable-5-2"},
		{"fable-5.2", "claude-fable-5-2"},
		{"fable5.1", "claude-fable-5-1"},
		{"fable-5.1", "claude-fable-5-1"},
		{"fable5", "claude-fable-5"},
		{"fable-5", "claude-fable-5"},
		{"mythos", "claude-mythos-5-2"},
		{"mythos5.2", "claude-mythos-5-2"},
		{"sonnet", "claude-sonnet-5-6"},
		{"sonnet5.6", "claude-sonnet-5-6"},
		{"sonnet5", "claude-sonnet-5"},
		{"sonnet-5", "claude-sonnet-5"},
		{"sonnet4.6", "claude-sonnet-4-6"},
		{"haiku", "claude-haiku-5-5"},
		{"haiku5.5", "claude-haiku-5-5"},
		{"haiku4.5", "claude-haiku-4-5-20251001"},
		{"claude-opus-5", "claude-opus-5"}, // already-full ID passes through unchanged
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := resolveModelName(tt.in); got != tt.want {
				t.Errorf("resolveModelName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestAccountProviderByKey_RecognizesEveryBuiltinModel is a regression test:
// accountProviderByKey used to iterate accountModelNames() (the picker's
// 3-item curated shortlist), so any model not in that shortlist — including
// ones still fully valid and selectable, like claude-opus-4-8 once it was no
// longer the curated "most capable" pick — silently failed to resolve when
// referenced by an explicit provider key (e.g. from a saved council-provider
// list or a persisted role assignment). It must recognize every model in the
// builtin catalog, not just the curated few.
func TestAccountProviderByKey_RecognizesEveryBuiltinModel(t *testing.T) {
	providers := []settings.ActiveProviderSettings{
		{Kind: settings.ProviderKindClaudeSubscription, Account: "personal@example.com"},
	}
	for _, m := range catalog.Builtin().ForProvider("anthropic") {
		key := settings.ProviderKey(settings.ActiveProviderSettings{
			Kind:    settings.ProviderKindClaudeSubscription,
			Account: "personal@example.com",
			Model:   m.ID,
		})
		got, ok := accountProviderByKey(providers, key, nil)
		if !ok {
			t.Errorf("accountProviderByKey did not resolve key for catalog model %q", m.ID)
			continue
		}
		if got.Model != m.ID {
			t.Errorf("resolved model = %q, want %q", got.Model, m.ID)
		}
	}
}

func TestRegisterModelCommand_ProviderKeySelectionCarriesAccount(t *testing.T) {
	r := New()
	RegisterModelCommand(
		r,
		func() string { return "claude-sonnet-4-6" },
		func(string) {},
		func() []settings.ActiveProviderSettings {
			return []settings.ActiveProviderSettings{
				{Kind: "claude-subscription", Account: "work@example.com"},
				{Kind: "claude-subscription", Account: "personal@example.com"},
			}
		},
		nil,
		nil,
		nil,
	)

	result, ok := r.Dispatch("/model --role planning provider:claude-subscription.personal@example.com.claude-opus-4-8")
	if !ok {
		t.Fatal("expected provider key selection to dispatch")
	}
	if result.Type != "provider-switch" || result.Provider == nil {
		t.Fatalf("result = %#v, want provider-switch", result)
	}
	if result.Role != settings.RolePlanning {
		t.Fatalf("role = %q, want planning", result.Role)
	}
	if result.Provider.Kind != "claude-subscription" || result.Provider.Account != "personal@example.com" || result.Provider.Model != "claude-opus-4-8" {
		t.Fatalf("provider = %#v, want personal Claude Opus", result.Provider)
	}
	if key := settings.ProviderKey(*result.Provider); key != "claude-subscription.personal@example.com.claude-opus-4-8" {
		t.Fatalf("provider key = %q, want account-scoped key", key)
	}
}

func TestRegisterModelCommand_ModelsShowsOpenAICompatibleProviders(t *testing.T) {
	r := New()
	provider := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindOpenAICompatible,
		Credential: "gemini-personal",
		BaseURL:    "https://generativelanguage.googleapis.com/v1beta/openai/",
		Model:      "gemini-2.5-pro",
	}
	providers := map[string]settings.ActiveProviderSettings{
		settings.ProviderKey(provider): provider,
	}
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, providers, nil)

	picker, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	foundSection := false
	foundModel := false
	for _, item := range got.Items {
		if item.Section && item.Label == "OpenAI-compatible · credential gemini-personal" {
			foundSection = true
		}
		if item.Value == "provider:openai-compatible.gemini-personal.gemini-2.5-pro" && item.Label == "gemini-2.5-pro" {
			foundModel = true
		}
	}
	if !foundSection || !foundModel {
		t.Fatalf("picker openai-compatible section=%v model=%v items=%#v", foundSection, foundModel, got.Items)
	}
}

// TestRegisterModelCommand_DiscoversLiveOpenAICompatibleModels reproduces the
// llama.cpp scenario: a provider configured with a /v1-suffixed base URL and
// no configured model. The picker must fetch the live model list and show it.
func TestRegisterModelCommand_DiscoversLiveOpenAICompatibleModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[
			{"id":"dirk-27b","object":"model","owned_by":"llamacpp"},
			{"id":"nail-35b-a3b","object":"model","owned_by":"llamacpp"}
		]}`))
	}))
	defer srv.Close()

	// User's config has a /v1/ suffix, as tools like LM Studio display.
	baseURL := strings.TrimSuffix(srv.URL, "/") + "/v1/"
	provider := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindOpenAICompatible,
		Credential: "5090",
		BaseURL:    baseURL,
	}
	providers := map[string]settings.ActiveProviderSettings{
		settings.ProviderKey(provider): provider,
	}
	reg := New()
	RegisterModelCommand(reg, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, providers, nil)

	picker, ok := reg.Dispatch("/model")
	if !ok {
		t.Fatal("expected /model to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}

	foundDirk, foundNail := false, false
	for _, item := range got.Items {
		switch item.Value {
		case "provider:openai-compatible.5090.dirk-27b":
			foundDirk = true
		case "provider:openai-compatible.5090.nail-35b-a3b":
			foundNail = true
		}
	}
	if !foundDirk || !foundNail {
		t.Fatalf("discovered models missing dirk=%v nail=%v items=%#v", foundDirk, foundNail, got.Items)
	}
}

func TestRegisterModelCommand_ModelsDistinguishesMultipleChatGPTAccounts(t *testing.T) {
	r := New()
	first := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindOpenAICompatible,
		Credential: "chatgpt-codex",
		BaseURL:    "https://chatgpt.com/backend-api/codex/",
		Model:      "gpt-5.5",
	}
	second := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindOpenAICompatible,
		Credential: "chatgpt-codex-2",
		BaseURL:    "https://chatgpt.com/backend-api/codex/",
		Model:      "gpt-5.5",
	}
	providers := map[string]settings.ActiveProviderSettings{
		settings.ProviderKey(first):  first,
		settings.ProviderKey(second): second,
	}
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, providers, nil)

	picker, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	sections := map[string]bool{}
	for _, item := range got.Items {
		if item.Section {
			sections[item.Label] = true
		}
	}
	if !sections["ChatGPT / Codex"] {
		t.Fatalf("expected the default account to keep the bare section label, got %#v", sections)
	}
	if !sections["ChatGPT / Codex · chatgpt-codex-2"] {
		t.Fatalf("expected the second account section to carry its credential nickname, got %#v", sections)
	}
}

func TestRegisterModelCommand_ModelsExpandsGeminiCatalogModels(t *testing.T) {
	r := New()
	provider := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindOpenAICompatible,
		Credential: "gemini-personal",
		BaseURL:    "https://generativelanguage.googleapis.com/v1beta/openai/",
	}
	providers := map[string]settings.ActiveProviderSettings{
		settings.ProviderKey(provider): provider,
	}
	modelCatalog := &catalog.Catalog{Models: []catalog.ModelInfo{{
		ID:       "google/gemini-2.5-pro",
		Name:     "Gemini 2.5 Pro",
		Provider: "google",
	}}}
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, providers, modelCatalog)

	picker, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	foundSection := false
	foundModel := false
	for _, item := range got.Items {
		if item.Section && item.Label == "OpenAI-compatible · credential gemini-personal" {
			foundSection = true
		}
		if item.Value == "provider:openai-compatible.gemini-personal.gemini-2.5-pro" && item.Label == "gemini-2.5-pro" {
			foundModel = true
		}
	}
	if !foundSection || !foundModel {
		t.Fatalf("picker gemini catalog section=%v model=%v items=%#v", foundSection, foundModel, got.Items)
	}
}

func TestRegisterModelCommand_ModelsShowsAllGroupedFallbackModels(t *testing.T) {
	r := New()
	p1 := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindOpenAICompatible,
		Credential: "chatgpt-codex",
		BaseURL:    "https://chatgpt.com/backend-api/codex",
		Model:      "gpt-5.4",
	}
	p2 := p1
	p2.Model = "gpt-5.4-mini"
	providers := map[string]settings.ActiveProviderSettings{
		settings.ProviderKey(p1): p1,
		settings.ProviderKey(p2): p2,
	}
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, providers, nil)

	picker, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	foundSection := false
	found54 := false
	foundMini := false
	for _, item := range got.Items {
		if item.Section && item.Label == "ChatGPT / Codex" {
			foundSection = true
		}
		if item.Value == "provider:openai-compatible.chatgpt-codex.gpt-5.4" {
			found54 = true
		}
		if item.Value == "provider:openai-compatible.chatgpt-codex.gpt-5.4-mini" {
			foundMini = true
		}
	}
	if !foundSection || !found54 || !foundMini {
		t.Fatalf("picker section=%v gpt54=%v mini=%v items=%#v", foundSection, found54, foundMini, got.Items)
	}
}

func TestRegisterModelCommand_ModelsExpandsDirectProviderCatalogModels(t *testing.T) {
	r := New()
	provider := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindOpenAICompatible,
		Credential: "openai",
		BaseURL:    "https://api.openai.com/v1/",
		Model:      "gpt-5.4-mini",
	}
	providers := map[string]settings.ActiveProviderSettings{
		settings.ProviderKey(provider): provider,
	}
	modelCatalog := &catalog.Catalog{Models: []catalog.ModelInfo{{
		ID:       "openai/gpt-5.4-mini",
		Name:     "GPT-5.4 Mini",
		Provider: "openai",
	}}}
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, providers, modelCatalog)

	picker, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	foundMini := false
	for _, item := range got.Items {
		if item.Value == "provider:openai-compatible.openai.gpt-5.4-mini" {
			foundMini = true
		}
	}
	if !foundMini {
		t.Fatalf("picker rows missing configured gpt-5.4-mini: %#v", got.Items)
	}

	result, ok := r.Dispatch("/model --role planning provider:openai-compatible.openai.gpt-5.4-mini")
	if !ok {
		t.Fatal("expected generated provider key selection to dispatch")
	}
	if result.Type != "provider-switch" || result.Provider == nil {
		t.Fatalf("result = %#v, want provider-switch", result)
	}
	if result.Provider.Model != "gpt-5.4-mini" {
		t.Fatalf("provider = %#v, want configured gpt-5.4-mini provider", result.Provider)
	}
}

func TestRegisterModelCommand_ModelsExpandsOpenRouterCatalogModels(t *testing.T) {
	r := New()
	provider := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindOpenAICompatible,
		Credential: "openrouter",
		BaseURL:    "https://openrouter.ai/api/v1/",
		Model:      "openai/gpt-5.5",
	}
	providers := map[string]settings.ActiveProviderSettings{
		settings.ProviderKey(provider): provider,
	}
	modelCatalog := &catalog.Catalog{Models: []catalog.ModelInfo{{
		ID:       "openai/gpt-5.5",
		Name:     "GPT-5.5",
		Provider: "openai",
	}}}
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, providers, modelCatalog)

	picker, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	foundOpenAI := false
	for _, item := range got.Items {
		if item.Value == "provider:openai-compatible.openrouter.openai/gpt-5.5" {
			foundOpenAI = true
		}
	}
	if !foundOpenAI {
		t.Fatalf("openrouter picker rows missing configured model: %#v", got.Items)
	}
}

func TestRegisterModelCommand_ModelsShowsCustomAnthropicAPIProviders(t *testing.T) {
	r := New()
	provider := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindAnthropicAPI,
		Credential: "work-api-key",
		Model:      "claude-custom-deployment",
	}
	providers := map[string]settings.ActiveProviderSettings{
		settings.ProviderKey(provider): provider,
	}
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) {}, nil, nil, providers, nil)

	picker, ok := r.Dispatch("/models")
	if !ok {
		t.Fatal("expected /models to dispatch")
	}
	var got pickerPayload
	if err := json.Unmarshal([]byte(picker.Text), &got); err != nil {
		t.Fatalf("unmarshal picker: %v", err)
	}
	foundSection := false
	foundModel := false
	for _, item := range got.Items {
		if item.Section && item.Label == "Anthropic API · credential work-api-key" {
			foundSection = true
		}
		if item.Value == "provider:anthropic-api.work-api-key.claude-custom-deployment" && item.Label == "claude-custom-deployment" {
			foundModel = true
		}
	}
	if !foundSection || !foundModel {
		t.Fatalf("picker custom Anthropic section=%v model=%v items=%#v", foundSection, foundModel, got.Items)
	}
}

func TestRegisterModelCommand_ConfiguredProviderKeySelection(t *testing.T) {
	r := New()
	provider := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindOpenAICompatible,
		Credential: "gemini-personal",
		BaseURL:    "https://generativelanguage.googleapis.com/v1beta/openai/",
		Model:      "gemini-2.5-pro",
	}
	providers := map[string]settings.ActiveProviderSettings{
		settings.ProviderKey(provider): provider,
	}
	called := false
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) { called = true }, nil, nil, providers, nil)

	result, ok := r.Dispatch("/model --role planning provider:openai-compatible.gemini-personal.gemini-2.5-pro")
	if !ok {
		t.Fatal("expected configured provider key selection to dispatch")
	}
	if result.Type != "provider-switch" || result.Provider == nil {
		t.Fatalf("result = %#v, want provider-switch", result)
	}
	if result.Role != settings.RolePlanning {
		t.Fatalf("role = %q, want planning", result.Role)
	}
	if result.Provider.Kind != settings.ProviderKindOpenAICompatible || result.Provider.BaseURL == "" || result.Provider.Model != "gemini-2.5-pro" {
		t.Fatalf("provider = %#v, want OpenAI-compatible Gemini provider", result.Provider)
	}
	if called {
		t.Fatal("configured OpenAI-compatible provider selection should not update Anthropic model override")
	}
}

func TestRegisterModelCommand_RoleSelection(t *testing.T) {
	r := New()
	called := false
	RegisterModelCommand(r, func() string { return "claude-sonnet-4-6" }, func(string) { called = true }, nil, nil, nil, nil)

	result, ok := r.Dispatch("/model --role planning opus")
	if !ok {
		t.Fatal("expected /model --role planning opus to dispatch")
	}
	if result.Role != settings.RolePlanning {
		t.Fatalf("role = %q, want planning", result.Role)
	}
	if result.Provider == nil || result.Provider.Model != "claude-opus-5-6" {
		t.Fatalf("provider = %#v, want opus provider", result.Provider)
	}
	if called {
		t.Fatal("non-main role selection should not switch the live model")
	}
}

func TestRegisterLocalCommands_DefaultDirect(t *testing.T) {
	r := New()
	RegisterLocalCommands(r, nil, nil, nil)

	result, ok := r.Dispatch("/local explain this")
	if !ok {
		t.Fatal("expected /local to dispatch")
	}
	if result.Type != "local-call" {
		t.Fatalf("result type = %q, want local-call", result.Type)
	}
	var call LocalCall
	if err := json.Unmarshal([]byte(result.Text), &call); err != nil {
		t.Fatalf("unmarshal local call: %v", err)
	}
	if call.Server != "local-router" {
		t.Errorf("server = %q, want local-router", call.Server)
	}
	if call.Tool != "mcp__local_router__local_direct" {
		t.Errorf("tool = %q, want direct local router tool", call.Tool)
	}
	if call.Arguments["prompt"] != "explain this" {
		t.Errorf("prompt = %#v, want explain this", call.Arguments["prompt"])
	}
	if call.Arguments["mode"] != "direct" || call.Arguments["include_review_reminder"] != false {
		t.Errorf("direct args = %#v", call.Arguments)
	}
}

func TestRegisterLocalCommands_DefaultImplementDiff(t *testing.T) {
	r := New()
	RegisterLocalCommands(r, nil, nil, nil)

	result, ok := r.Dispatch("/local-implement fix parser")
	if !ok {
		t.Fatal("expected /local-implement to dispatch")
	}
	if result.Type != "local-call" {
		t.Fatalf("result type = %q, want local-call", result.Type)
	}
	var call LocalCall
	if err := json.Unmarshal([]byte(result.Text), &call); err != nil {
		t.Fatalf("unmarshal local call: %v", err)
	}
	if call.Tool != "mcp__local_router__local_implement" {
		t.Errorf("tool = %q, want implement local router tool", call.Tool)
	}
	if call.Arguments["prompt"] != "fix parser" {
		t.Errorf("prompt = %#v, want fix parser", call.Arguments["prompt"])
	}
	if call.Arguments["output_format"] != "diff" || call.Arguments["include_review_reminder"] != false {
		t.Errorf("implement args = %#v", call.Arguments)
	}
}

func TestRegisterLocalCommands_LocalMode(t *testing.T) {
	r := New()
	RegisterLocalCommands(r, nil, nil, nil)

	result, ok := r.Dispatch("/local-mode on")
	if !ok {
		t.Fatal("expected /local-mode to dispatch")
	}
	if result.Type != "local-mode" || result.Text != "on\tlocal-router" {
		t.Fatalf("local-mode on = %#v", result)
	}

	result, ok = r.Dispatch("/local-mode off")
	if !ok {
		t.Fatal("expected /local-mode off to dispatch")
	}
	if result.Type != "local-mode" || result.Text != "off\t" {
		t.Fatalf("local-mode off = %#v", result)
	}
}

func TestRegisterLocalCommands_HiddenFromDiscovery(t *testing.T) {
	r := New()
	RegisterLocalCommands(r, nil, nil, nil)

	for _, cmd := range r.All() {
		if strings.HasPrefix(cmd.Name, "local") {
			t.Fatalf("local debug command should be hidden from discovery: %#v", cmd)
		}
	}
	if _, ok := r.Dispatch("/local still works"); !ok {
		t.Fatal("hidden /local should still dispatch")
	}
}

func TestRegisterLocalCommands_ConfiguredTargets(t *testing.T) {
	r := New()
	providers := map[string]settings.ActiveProviderSettings{
		"mcp.fast-router": {
			Kind:          "mcp",
			Server:        "fast-router",
			Model:         "llama-fast",
			DirectTool:    "direct",
			ImplementTool: "implement",
		},
	}
	RegisterLocalCommands(r, nil, nil, providers)

	result, ok := r.Dispatch("/local list")
	if !ok {
		t.Fatal("expected /local list to dispatch")
	}
	if result.Type != "text" || !strings.Contains(result.Text, "fast-router") || !strings.Contains(result.Text, "configured") {
		t.Fatalf("/local list = %#v, want configured fast-router", result)
	}

	result, ok = r.Dispatch("/local fast-router explain this")
	if !ok {
		t.Fatal("expected /local fast-router to dispatch")
	}
	var call LocalCall
	if err := json.Unmarshal([]byte(result.Text), &call); err != nil {
		t.Fatalf("unmarshal direct call: %v", err)
	}
	if call.Server != "fast-router" || call.Tool != "mcp__fast_router__direct" || call.Arguments["prompt"] != "explain this" {
		t.Fatalf("direct call = %#v", call)
	}
}

func TestRegisterAccountCommand_AccountsAlias(t *testing.T) {
	r := New()
	RegisterAccountCommand(r)

	result, ok := r.Dispatch("/accounts")
	if !ok {
		t.Fatal("expected /accounts to dispatch")
	}
	if result.Type != "settings-panel" || result.Text != "accounts" {
		t.Fatalf("result = %#v, want accounts settings panel", result)
	}
}

func TestRegisterAccountCommand_ProvidersAlias(t *testing.T) {
	r := New()
	RegisterAccountCommand(r)

	result, ok := r.Dispatch("/providers")
	if !ok {
		t.Fatal("expected /providers to dispatch")
	}
	if result.Type != "settings-panel" || result.Text != "providers" {
		t.Fatalf("result = %#v, want providers settings panel", result)
	}
}

func TestRegisterPermissionsCommand_WithGate(t *testing.T) {
	r := New()
	gate := permissions.New(
		"",
		nil,
		permissions.ModeDefault,
		[]string{"Bash(git log *)", "Edit"},
		[]string{"Bash(rm -rf *)"},
		[]string{"Bash(npm *)"},
	)
	RegisterPermissionsCommand(r, gate)

	result, ok := r.Dispatch("/permissions")
	if !ok {
		t.Fatal("expected /permissions to be registered")
	}
	if result.Type != "text" {
		t.Errorf("result type = %q, want 'text'", result.Type)
	}
	if !strings.Contains(result.Text, "default") {
		t.Errorf("should show mode 'default', got: %q", result.Text)
	}
	if !strings.Contains(result.Text, "Bash(git log *)") {
		t.Errorf("should show allow rule, got: %q", result.Text)
	}
	if !strings.Contains(result.Text, "Bash(rm -rf *)") {
		t.Errorf("should show deny rule, got: %q", result.Text)
	}
	if !strings.Contains(result.Text, "Bash(npm *)") {
		t.Errorf("should show ask rule, got: %q", result.Text)
	}
}

func TestRegisterPermissionsCommand_EmptyLists(t *testing.T) {
	r := New()
	gate := permissions.New("", nil, permissions.ModeBypassPermissions, nil, nil, nil)
	RegisterPermissionsCommand(r, gate)

	result, _ := r.Dispatch("/permissions")
	if !strings.Contains(result.Text, "bypassPermissions") {
		t.Errorf("should show mode, got: %q", result.Text)
	}
	if !strings.Contains(result.Text, "empty") {
		t.Errorf("empty lists should say 'empty', got: %q", result.Text)
	}
}

func TestRegisterHooksCommand_NilHooks(t *testing.T) {
	r := New()
	RegisterHooksCommand(r, nil)

	result, ok := r.Dispatch("/hooks")
	if !ok {
		t.Fatal("expected /hooks to be registered")
	}
	if !strings.Contains(result.Text, "no hooks") {
		t.Errorf("nil hooks message should mention 'no hooks', got: %q", result.Text)
	}
}

func TestRegisterHooksCommand_WithHooks(t *testing.T) {
	r := New()
	hooksConfig := &settings.HooksSettings{
		PreToolUse: []settings.HookMatcher{
			{
				Matcher: "Bash",
				Hooks:   []settings.Hook{{Type: "command", Command: "echo pre-bash"}},
			},
		},
		PostToolUse: []settings.HookMatcher{
			{
				Matcher: "",
				Hooks:   []settings.Hook{{Type: "command", Command: "logger post"}},
			},
		},
	}
	RegisterHooksCommand(r, hooksConfig)

	result, ok := r.Dispatch("/hooks")
	if !ok {
		t.Fatal("expected /hooks to be registered")
	}
	if result.Type != "text" {
		t.Errorf("result type = %q, want 'text'", result.Type)
	}
	if !strings.Contains(result.Text, "PreToolUse") {
		t.Errorf("should show PreToolUse section, got: %q", result.Text)
	}
	if !strings.Contains(result.Text, "echo pre-bash") {
		t.Errorf("should show hook command, got: %q", result.Text)
	}
	if !strings.Contains(result.Text, "PostToolUse") {
		t.Errorf("should show PostToolUse section, got: %q", result.Text)
	}
	if !strings.Contains(result.Text, "(all tools)") {
		t.Errorf("empty matcher should show '(all tools)', got: %q", result.Text)
	}
}

func TestRegisterHooksCommand_EmptyHooks(t *testing.T) {
	r := New()
	hooksConfig := &settings.HooksSettings{}
	RegisterHooksCommand(r, hooksConfig)

	result, _ := r.Dispatch("/hooks")
	if !strings.Contains(result.Text, "none") {
		t.Errorf("empty hooks should show '(none)', got: %q", result.Text)
	}
}

func TestRewindCommand_NoCallback(t *testing.T) {
	r := New()
	state := &SessionState{}
	RegisterSessionCommands(r, state)

	result, ok := r.Dispatch("/rewind")
	if !ok {
		t.Fatal("expected /rewind to be registered")
	}
	if result.Type != "text" {
		t.Errorf("result type = %q, want 'text'", result.Type)
	}
}

func TestRewindCommand_WithCallback_DefaultN(t *testing.T) {
	removed := 0
	r := New()
	state := &SessionState{
		Rewind: func(n int) int {
			removed = n
			return n
		},
	}
	RegisterSessionCommands(r, state)

	result, _ := r.Dispatch("/rewind")
	if result.Type != "rewind" {
		t.Errorf("expected type 'rewind'; got %q", result.Type)
	}
	if removed != 1 {
		t.Errorf("expected Rewind(1) called; got Rewind(%d)", removed)
	}
}

func TestRewindCommand_WithCallback_ExplicitN(t *testing.T) {
	removed := 0
	r := New()
	state := &SessionState{
		Rewind: func(n int) int {
			removed = n
			return n
		},
	}
	RegisterSessionCommands(r, state)

	result, _ := r.Dispatch("/rewind 3")
	if result.Type != "rewind" {
		t.Errorf("expected type 'rewind'; got %q", result.Type)
	}
	if removed != 3 {
		t.Errorf("expected Rewind(3) called; got Rewind(%d)", removed)
	}
}

func TestNormalizeProviderRole(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"default", settings.RoleDefault},
		{"main", settings.RoleMain},
		{"bg", settings.RoleBackground},
		{"plan", settings.RolePlanning},
		{"implementation", settings.RoleImplement},
		{"review", settings.RoleReview},
		{" Review ", settings.RoleReview},
		{"bogus", settings.RoleDefault},
	}
	for _, tt := range tests {
		if got := normalizeProviderRole(tt.in); got != tt.want {
			t.Errorf("normalizeProviderRole(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestCatalogModelIDsForProvider_UnknownSlugReturnsNil(t *testing.T) {
	cat := &catalog.Catalog{Models: []catalog.ModelInfo{
		{ID: "openai/fake-model", Provider: "openai"},
	}}

	// OpenAI-compatible with unknown, unreachable endpoint → the live
	// discovery fallback fails and the result is nil.
	provider := settings.ActiveProviderSettings{
		Kind:    settings.ProviderKindOpenAICompatible,
		BaseURL: "http://127.0.0.1:1/",
	}
	if got := catalogModelIDsForProvider(provider, cat); got != nil {
		t.Errorf("unreachable endpoint = %#v, want nil", got)
	}

	// Known slug → returns from catalog
	provider2 := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindOpenAICompatible,
		Credential: "openai",
		BaseURL:    "https://api.openai.com/v1/",
	}
	if got := catalogModelIDsForProvider(provider2, cat); len(got) != 1 || got[0] != "fake-model" {
		t.Errorf("known openai slug = %#v, want [fake-model]", got)
	}

	// Non-OpenAI-compatible unknown → nil
	provider3 := settings.ActiveProviderSettings{
		Kind:       settings.ProviderKindAnthropicAPI,
		Credential: "custom",
	}
	if got := catalogModelIDsForProvider(provider3, cat); got != nil {
		t.Errorf("unknown non-OpenAI = %#v, want nil", got)
	}

	// Nil catalog with known slug → nil
	if got := catalogModelIDsForProvider(provider2, nil); got != nil {
		t.Errorf("nil catalog = %#v, want nil", got)
	}
}

func TestLocalModelPickerItems_FiltersNonMCP(t *testing.T) {
	providers := map[string]settings.ActiveProviderSettings{
		"openai-compatible.llama.cpp": {
			Kind:    settings.ProviderKindOpenAICompatible,
			BaseURL: "http://192.168.0.71:1234/",
		},
	}

	// Non-MCP provider kind → nil
	items := localModelPickerItems(nil, providers, settings.ProviderKindOpenAICompatible)
	if items != nil {
		t.Errorf("non-MCP kind returned %#v, want nil", items)
	}

	// MCP provider kind → returns default fallback (no manager, no MCP providers)
	items = localModelPickerItems(nil, providers, settings.ProviderKindMCP)
	if items == nil || len(items) == 0 {
		t.Errorf("MCP kind returned nil/empty, want default MCP section")
	} else if !items[0].Section || items[0].Label != "MCP "+defaultLocalServer {
		t.Errorf("first item = %#v, want MCP default section", items[0])
	}

	// With an actual MCP provider configured → returns that provider
	mcpProviders := map[string]settings.ActiveProviderSettings{
		"mcp.fast-router": {
			Kind:          settings.ProviderKindMCP,
			Server:        "fast-router",
			Model:         "llama-fast",
			DirectTool:    "direct",
			ImplementTool: "implement",
		},
	}
	items = localModelPickerItems(nil, mcpProviders, settings.ProviderKindMCP)
	if items == nil {
		t.Fatal("MCP providers should return items")
	}
	foundSection := false
	for _, item := range items {
		if item.Section && item.Label == "MCP fast-router" {
			foundSection = true
		}
	}
	if !foundSection {
		t.Errorf("MCP section for fast-router not found in %#v", items)
	}
}
