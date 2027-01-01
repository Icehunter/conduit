package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
)

func TestDesktopFailoverAndStoppingRules(t *testing.T) {
	cwd := t.TempDir()
	dir := filepath.Join(cwd, ".conduit", "ttsr")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.md"), []byte("---\nname: stop-test\npattern: TRIGGER\ncorrection: Use targeted edits.\nmax_fires: 1\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "9999")
		http.Error(w, "rate limit", http.StatusTooManyRequests)
	}))
	defer first.Close()
	var calls atomic.Int32
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		msg := "TRIGGER"
		if calls.Add(1) > 1 {
			msg = "done"
		}
		_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", msg)
	}))
	defer second.Close()
	primary := settings.ActiveProviderSettings{Kind: settings.ProviderKindAnthropicAPI, Model: "primary", Credential: "fixture", BaseURL: first.URL}
	fallback := settings.ActiveProviderSettings{Kind: settings.ProviderKindOpenAICompatible, Model: "secondary", Credential: "no-auth:local", BaseURL: second.URL + "/v1"}
	cfg := &settings.Merged{Roles: map[string]string{"default": "a"}, ProviderChains: map[string][]string{"default": {"a", "b"}}, Providers: map[string]settings.ActiveProviderSettings{"a": primary, "b": fallback, "other": primary}}
	for _, tc := range []struct{ name, provider, model string }{
		{"different model", "a", "other"},
		{"different provider same model", "other", "primary"},
		{"manual fallback", "b", "secondary"},
		{"unconfigured", "", "primary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := desktopChain(cfg, tc.provider, tc.model); len(got) != 0 {
				t.Fatalf("manual choice unexpectedly enabled %d providers", len(got))
			}
		})
	}
	r := &AgentRunner{credentials: secure.NewMemoryStorage()}
	for _, trusted := range []bool{true, false} {
		calls.Store(0)
		c := api.NewClient(api.Config{BaseURL: first.URL, AuthToken: "fixture"}, first.Client())
		e := &agentLoopEntry{model: primary.Model, provider: "a", lp: agent.NewLoop(c, tool.NewRegistry(), agent.LoopConfig{Model: primary.Model, MaxTokens: 1024, Cwd: cwd})}
		if err := r.refreshRuntime(e, cfg, cwd, trusted); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		var switches, rules int
		_, err := e.lp.Run(ctx, []api.Message{{Role: "user", Content: []api.ContentBlock{{Type: "text", Text: "task"}}}}, func(ev agent.LoopEvent) {
			switch ev.Type {
			case agent.EventProviderFailover:
				switches++
			case agent.EventTTSR:
				rules++
			}
		})
		cancel()
		if err != nil || switches != 1 || rules > 1 || trusted != (rules == 1) || calls.Load() != int32(1+rules) {
			t.Fatalf("trusted %v switches %d rules %d fallback calls %d err %v", trusted, switches, rules, calls.Load(), err)
		}
		none := *cfg
		none.ProviderChains = nil
		if err := r.refreshRuntime(e, &none, cwd, false); err != nil || len(e.chain) != 0 {
			t.Fatalf("removed chain retained: %v", err)
		}
	}
}
