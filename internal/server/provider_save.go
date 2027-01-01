package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/catalog"
	"github.com/icehunter/conduit/internal/credlock"
	"github.com/icehunter/conduit/internal/provider/codex"
	"github.com/icehunter/conduit/internal/provider/copilot"
	"github.com/icehunter/conduit/internal/provider/xai"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
)

// Discovery can refresh the staged token or add Copilot's per-model
// routing metadata. Copy the credential only after discovery finishes.
func saveOAuthProvider(ctx context.Context, provider string, staged secure.Storage) (map[string]any, error) {
	return discoverAndSaveOAuth(ctx, provider, staged, secure.NewDefault())
}

func discoverAndSaveOAuth(ctx context.Context, provider string, staged, store secure.Storage) (map[string]any, error) {
	listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var base, endpoint string
	var models []catalog.ModelInfo
	var window func(string, int) int
	switch provider {
	case "copilot":
		base, endpoint, window = copilot.ProviderID, copilot.ChatBaseURL, copilot.ContextWindowForModel
		found, err := copilot.NewAuthorizerForCredential(staged, base).FetchModels(listCtx)
		if err != nil {
			return nil, errors.New("could not list GitHub Copilot models. Check your plan and try again")
		}
		models = found
	case "codex":
		base, endpoint, window = codex.ProviderID, codex.CodexBaseURL, codex.ContextWindowForModel
		ids, err := codex.NewAuthorizerForCredential(staged, base).LiveModelIDs(listCtx)
		if err != nil || len(ids) == 0 {
			models = codex.FallbackModels()
		} else {
			models = make([]catalog.ModelInfo, 0, len(ids))
			for _, id := range ids {
				models = append(models, catalog.ModelInfo{ID: id})
			}
		}
	case "grok":
		base, endpoint, window = xai.ProviderID, xai.BaseURL, xai.ContextWindowForModel
		found, err := xai.NewAuthorizerForCredential(staged, base).LiveModels(listCtx)
		if err != nil || len(found) == 0 {
			found = xai.FallbackModels()
		}
		models = found
	default:
		return nil, errors.New("unsupported OAuth provider")
	}
	entries := make([]settings.ActiveProviderSettings, 0, len(models))
	for _, model := range models {
		id := strings.TrimSpace(model.ID)
		if id != "" {
			entries = append(entries, settings.ActiveProviderSettings{Kind: settings.ProviderKindOpenAICompatible, BaseURL: endpoint, Model: id, ContextWindow: window(id, model.ContextWindow)})
		}
	}
	if err := persistOAuthProvider(ctx, staged, store, base, entries); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func persistOAuthProvider(ctx context.Context, staged, store secure.Storage, base string, entries []settings.ActiveProviderSettings) error {
	if len(entries) == 0 {
		return errors.New("no models available for this account")
	}
	cred, err := settings.LoadStructuredProviderCredential(staged, base)
	if err != nil {
		return fmt.Errorf("read authorized account: %w", err)
	}
	// Two desktop windows can finish sign-in at once. Reserve an unused
	// alias across both settings and secure storage before publishing models.
	release, err := credlock.Acquire(ctx, "desktop:add-provider")
	if err != nil {
		return fmt.Errorf("reserve account: %w", err)
	}
	defer release()
	cfg, err := settings.LoadConduitConfig()
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, p := range cfg.Providers {
		used[p.Credential] = true
	}
	alias := base
	for i := 2; ; i++ {
		if !used[alias] {
			_, e := settings.LoadProviderCredential(store, alias)
			if errors.Is(e, secure.ErrNotFound) {
				break
			}
			if e != nil {
				return fmt.Errorf("check account: %w", e)
			}
		}
		alias = fmt.Sprintf("%s-%d", base, i)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := settings.SaveStructuredProviderCredential(store, alias, cred); err != nil {
		return fmt.Errorf("store account: %w", err)
	}
	err = ctx.Err()
	if err == nil {
		err = settings.UpdateConduitConfig(func(cfg *settings.ConduitConfig) {
			if cfg.Providers == nil {
				cfg.Providers = map[string]settings.ActiveProviderSettings{}
			}
			if cfg.Roles == nil {
				cfg.Roles = map[string]string{}
			}
			for i, p := range entries {
				p.Credential = alias
				key := settings.ProviderKey(p)
				cfg.Providers[key] = p
				if i == 0 {
					cfg.Roles[settings.RoleDefault] = key
					cfg.Model = p.Model
				}
			}
			cfg.OnboardingComplete = true
		})
	}
	if err != nil {
		return errors.Join(err, settings.DeleteProviderCredential(store, alias))
	}
	return nil
}
