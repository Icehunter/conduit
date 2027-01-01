package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/app"
	"github.com/icehunter/conduit/internal/auth"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/lsp"
	"github.com/icehunter/conduit/internal/model"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/session"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
)

// Ask on a fresh loop. Sharing the active turn would share its usage writer,
// tool registry, queue and permission callbacks with an ephemeral question.
func (s *Server) handleSideQuestion(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Cwd      string `json:"cwd"`
		Question string `json:"question"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	cwd, err := s.projectDir(req.Cwd)
	question := strings.TrimSpace(req.Question)
	if !validSessionID(id) || req.Cwd == "" || err != nil || question == "" || len(question) > 32768 {
		writeError(w, 400, "invalid_request", "Choose a chat and enter a side question up to 32 KiB.")
		return
	}
	project, path, exists, st := s.resolveSession(id)
	if project != cwd || !exists {
		writeError(w, 404, "not_found", "Chat unavailable in this project.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	stop := context.AfterFunc(s.runCtx, cancel)
	defer stop()
	details, err := session.ReadDetails(path)
	if err != nil {
		writeError(w, 409, "history", "Could not read the chat model.")
		return
	}
	history, err := session.LoadMessages(path)
	if err != nil {
		writeError(w, 409, "history", "Could not read the conversation.")
		return
	}
	lp := s.sideQuestionLoop(ctx, cwd, details, history)
	if lp == nil {
		writeError(w, 409, "provider", "Check your chat model and provider connection.")
		return
	}
	if st != nil && s.hub.get(id) != st {
		writeError(w, 404, "not_found", "Chat unavailable.")
		return
	}
	answer, err := lp.SideQuestion(ctx, history, question)
	if ctx.Err() != nil {
		writeError(w, 504, "cancelled", "The side question timed out or was cancelled.")
		return
	}
	if err != nil {
		writeError(w, 502, "provider", "The chat model could not answer this side question.")
		return
	}
	writeJSON(w, 200, map[string]string{"answer": answer})
}

func (s *Server) sideQuestionLoop(ctx context.Context, cwd string, details session.Details, history []api.Message) *agent.Loop {
	cfg, err := settings.Load(cwd)
	if err != nil || expandDesktopProviders(cfg) != nil {
		return nil
	}
	ref, err := resolveProvider(cfg, details)
	if err != nil {
		return nil
	}
	policies, err := settings.LoadCodingPolicies(cwd)
	if err != nil {
		return nil
	}
	trusted, _ := globalconfig.IsTrusted(cwd)
	guard, mainRef, err := desktopCodingGuard(ctx, cwd, trusted, cfg, policies)
	if err != nil {
		return nil
	}
	if guard != nil {
		if details.Model == "" && details.Provider == "" {
			ref = mainRef
		}
		if ref != mainRef || (details.Model != "" && details.Model != cfg.Providers[mainRef].Model) {
			return nil
		}
	}
	name := details.Model
	var client *api.Client
	var subscription bool
	if ref != "" {
		p := cfg.Providers[ref]
		if name == "" {
			name = p.Model
		}
		p.Model = name
		store := secure.NewDefault()
		if runner, ok := s.runner.(*AgentRunner); ok && runner.credentials != nil {
			store = runner.credentials
		}
		client, err = app.NewExecutionClient(p, store, s.opts.WireVersion)
		if err != nil {
			return nil
		}
		subscription = p.Kind == settings.ProviderKindClaudeSubscription
	} else {
		tok, authErr := app.LoadAuth(ctx)
		if authErr != nil {
			return nil
		}
		client = app.NewAPIClient(tok, s.opts.WireVersion)
		subscription = auth.InferAccountKind(tok) == auth.AccountKindClaudeAI
		if name == "" {
			name = cfg.Model
		}
		if name == "" {
			name = model.Resolve()
		}
	}
	// Anthropic needs definitions when replaying a prior tool exchange.
	// SideQuestion always replaces the child's execution registry with an empty one.
	registry := tool.NewRegistry()
	for _, message := range history {
		if hasHistoricalTool(message) {
			registry = app.BuildRegistry(client, nil, lsp.NewManager(), &app.RegistryOpts{}, nil)
			break
		}
	}
	return agent.NewLoop(client, registry, agent.LoopConfig{
		Model: name, Cwd: cwd, IsOAuthSubscription: subscription,
		ContextWindow: cfg.Providers[ref].ContextWindow,
		RedactSecrets: func() bool { return !cfg.SecretRedactionOff },
	})
}

func hasHistoricalTool(message api.Message) bool {
	for _, block := range message.Content {
		if block.Type == "tool_use" {
			return true
		}
	}
	return false
}
