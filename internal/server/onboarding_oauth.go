package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/app"
	"github.com/icehunter/conduit/internal/auth"
	"github.com/icehunter/conduit/internal/profile"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
)

// The browser and manual paste paths share one verifier. A new attempt
// cancels the previous listener and cannot consume its code or results.
type desktopOAuth struct {
	ctx         context.Context
	wireVersion string
	mu          sync.Mutex
	current     *desktopLogin
}

type desktopLogin struct {
	id     string
	stop   context.CancelFunc
	ready  chan map[string]string
	manual chan string
	done   chan struct{}
	result map[string]any // read only after done closes
}

func (l *desktopLogin) Show(auto, manual string) {
	l.ready <- map[string]string{"id": l.id, "authUrl": auto, "manualUrl": manual}
}
func (*desktopLogin) BrowserOpenFailed(error) {}

func (o *desktopOAuth) start(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	timeout := 5 * time.Minute
	switch req.Provider {
	case "", "claude":
		req.Provider = "claude"
	case "copilot":
		timeout = 15 * time.Minute
	case "codex", "grok":
	default:
		writeError(w, http.StatusBadRequest, "oauth", "unknown OAuth provider")
		return
	}
	if _, err := settings.LoadConduitConfig(); err != nil {
		writeError(w, http.StatusBadRequest, "settings", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(o.ctx, timeout)
	l := &desktopLogin{id: api.NewUUID(), stop: cancel, ready: make(chan map[string]string, 1), done: make(chan struct{})}
	if req.Provider == "claude" {
		l.manual = make(chan string, 1)
	}
	o.mu.Lock()
	if o.current != nil {
		o.current.stop()
	}
	o.current = l
	o.mu.Unlock()
	go func() {
		defer close(l.done)
		defer cancel()
		var result map[string]any
		var err error
		if req.Provider == "claude" {
			result, err = l.login(ctx, o.wireVersion)
		} else {
			result, err = l.providerLogin(ctx, req.Provider)
		}
		if err != nil {
			result = map[string]any{"ok": false, "error": err.Error()}
		}
		l.result = result
	}()
	select {
	case <-r.Context().Done():
		cancel()
	case urls := <-l.ready:
		writeJSON(w, http.StatusOK, urls)
	case <-l.done:
		// A fast callback may finish before the HTTP handler receives ready.
		select {
		case urls := <-l.ready:
			writeJSON(w, http.StatusOK, urls)
		default:
			writeError(w, http.StatusInternalServerError, "oauth", fmt.Sprint(l.result["error"]))
		}
	}
}

func (l *desktopLogin) login(ctx context.Context, wireVersion string) (map[string]any, error) {
	tc := auth.NewTokenClient(auth.ProdConfig, nil)
	flow := auth.LoginFlow{Cfg: auth.ProdConfig, Tokens: tc, Display: l}
	tok, err := flow.Login(ctx, auth.LoginOptions{LoginWithClaudeAI: true, SkipBrowserOpen: true, ManualCode: l.manual})
	if err != nil {
		return nil, err
	}
	persisted := auth.FromTokens(tok, time.Now())
	persisted.AccountKind = auth.AccountKindClaudeAI
	// Subscription accounts can decline API key creation and still use OAuth.
	persisted.APIKey, _ = tc.CreateAPIKey(ctx, tok.AccessToken)
	prof, _ := profile.Fetch(ctx, tok.AccessToken)
	// Discovery is optional for subscriptions that do not expose /v1/models.
	ids, _ := anthropicModels(ctx, app.NewAPIClient(persisted, wireVersion))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	email := tok.Email
	if email == "" {
		email = prof.Email
	}
	if email == "" {
		email = "default"
	}
	const kind = auth.AccountKindClaudeAI
	if err := auth.SaveForEmailKind(secure.NewDefault(), persisted, email, kind); err != nil {
		return nil, err
	}
	if err := auth.SaveAccountProfile(email, kind, prof.DisplayName, prof.OrganizationName, prof.SubscriptionType); err != nil {
		return nil, err
	}
	p := settings.ActiveProviderSettings{Kind: settings.ProviderKindClaudeSubscription, Account: auth.AccountID(kind, email), Model: anthropicDefault(ids)}
	if err := activateProvider(p, ids); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "email": email, "displayName": prof.DisplayName, "subscriptionType": prof.SubscriptionType}, nil
}

func (o *desktopOAuth) lookup(w http.ResponseWriter, id string) *desktopLogin {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.current == nil || o.current.id != id {
		writeError(w, http.StatusNotFound, "oauth", "sign-in expired, start again")
		return nil
	}
	return o.current
}

func (o *desktopOAuth) status(w http.ResponseWriter, r *http.Request) {
	l := o.lookup(w, r.URL.Query().Get("id"))
	if l == nil {
		return
	}
	select {
	case <-l.done:
		writeJSON(w, http.StatusOK, l.result)
	default:
		writeJSON(w, http.StatusOK, nil)
	}
}

func (o *desktopOAuth) submit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	l := o.lookup(w, req.ID)
	if l == nil {
		return
	}
	if l.manual == nil {
		writeError(w, http.StatusBadRequest, "oauth", "this provider completes sign-in in the browser")
		return
	}
	code := strings.TrimSpace(req.Code)
	if u, err := url.Parse(code); err == nil && u.IsAbs() {
		code = u.Query().Get("code")
		if state := u.Query().Get("state"); state != "" && code != "" {
			code += "#" + state
		}
	}
	if code == "" {
		writeError(w, http.StatusBadRequest, "oauth", "enter the code from the manual sign-in page")
		return
	}
	select {
	case l.manual <- code:
		writeJSON(w, http.StatusOK, map[string]bool{"submitted": true})
	default:
		writeError(w, http.StatusConflict, "oauth", "code already submitted")
	}
}

func (o *desktopOAuth) cancel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	l := o.lookup(w, req.ID)
	if l == nil {
		return
	}
	l.stop()
	writeJSON(w, http.StatusOK, map[string]bool{"cancelled": true})
}
