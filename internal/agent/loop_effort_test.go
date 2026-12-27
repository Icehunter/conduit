package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/tool"
)

// effortReq captures the thinking and output_config fields of a request body.
type effortReq struct {
	Thinking     *api.ThinkingConfig `json:"thinking,omitempty"`
	OutputConfig *api.OutputConfig   `json:"output_config,omitempty"`
}

// TestLoop_EffortWireForm verifies the /effort wire form per model generation
// on the Anthropic Messages API: adaptive-only models send output_config.effort
// with thinking:{type:"adaptive"}; older models keep the manual budget_tokens
// form; the default level sends neither.
func TestLoop_EffortWireForm(t *testing.T) {
	tests := []struct {
		name          string
		model         string
		effort        string
		wantThinkType string
		wantBudget    int
		wantEffort    string
	}{
		{"adaptive model high", "claude-opus-5-6", "high", "adaptive", 0, "high"},
		{"adaptive model max", "claude-fable-5-2", "max", "adaptive", 0, "max"},
		{"adaptive model low", "claude-sonnet-5-6", "low", "adaptive", 0, "low"},
		{"adaptive model normal", "claude-opus-5-6", "normal", "", 0, ""},
		{"adaptive model empty", "claude-sonnet-5-6", "", "", 0, ""},
		{"legacy opus high", "claude-opus-4-6", "high", "enabled", 8000, ""},
		{"legacy opus low", "claude-opus-4-6", "low", "enabled", 1000, ""},
		{"legacy sonnet high", "claude-sonnet-4-6", "high", "enabled", 8000, ""},
		{"haiku 4.5 high", "claude-haiku-4-5", "high", "enabled", 8000, ""},
		{"claude 3.5 high", "claude-3-5-sonnet", "high", "enabled", 8000, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				mu  sync.Mutex
				req effortReq
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body effortReq
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				req = body
				mu.Unlock()
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte(textOnlySSE("done")))
			}))
			defer srv.Close()

			c := api.NewClient(api.Config{BaseURL: srv.URL, AuthToken: "t"}, srv.Client())
			lp := NewLoop(c, tool.NewRegistry(), LoopConfig{Model: tt.model, MaxTokens: 1024})
			lp.SetEffort(tt.effort)

			if _, err := lp.Run(context.Background(), []api.Message{user("go")}, func(LoopEvent) {}); err != nil {
				t.Fatalf("Run: %v", err)
			}

			mu.Lock()
			defer mu.Unlock()
			gotType, gotBudget := "", 0
			if req.Thinking != nil {
				gotType = req.Thinking.Type
				gotBudget = req.Thinking.BudgetTokens
			}
			gotEffort := ""
			if req.OutputConfig != nil {
				gotEffort = req.OutputConfig.Effort
			}
			if gotType != tt.wantThinkType {
				t.Errorf("thinking.type = %q, want %q", gotType, tt.wantThinkType)
			}
			if gotBudget != tt.wantBudget {
				t.Errorf("thinking.budget_tokens = %d, want %d", gotBudget, tt.wantBudget)
			}
			if gotEffort != tt.wantEffort {
				t.Errorf("output_config.effort = %q, want %q", gotEffort, tt.wantEffort)
			}
		})
	}
}

// TestLoop_EffortGate_OpenAIWire verifies the adaptive form is Anthropic-only.
// On an OpenAI-compatible wire the loop keeps the manual budget, which the
// transport converts to reasoning_effort. Without the provider gate, a current
// Claude model would send thinking:{adaptive} with no budget, and the transport
// would drop the effort entirely.
func TestLoop_EffortGate_OpenAIWire(t *testing.T) {
	var (
		mu   sync.Mutex
		body map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		mu.Lock()
		body = b
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":1}}` + "\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	c := api.NewClient(api.Config{BaseURL: srv.URL, APIKey: "k", ProviderKind: api.ProviderKindOpenAICompatible}, srv.Client())
	lp := NewLoop(c, tool.NewRegistry(), LoopConfig{Model: "claude-opus-5-6", MaxTokens: 1024})
	lp.SetEffort("high")

	if _, err := lp.Run(context.Background(), []api.Message{user("go")}, func(LoopEvent) {}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if got := body["reasoning_effort"]; got != "high" {
		t.Errorf("reasoning_effort = %v, want high (budget path must survive on OpenAI wire)", got)
	}
	if _, ok := body["output_config"]; ok {
		t.Errorf("output_config leaked onto the OpenAI wire: %v", body["output_config"])
	}
}

// TestLoop_ThinkingBudgetWireForm verifies a bare token budget
// (CLAUDE_THINKING_BUDGET) never reaches an adaptive-only model as
// budget_tokens, which those models answer with a 400.
func TestLoop_ThinkingBudgetWireForm(t *testing.T) {
	tests := []struct {
		model, wantType, wantEffort string
		budget, wantBudget          int
	}{
		{"claude-opus-5-6", "adaptive", "high", 10000, 0},
		{"claude-opus-5-6", "adaptive", "medium", 4000, 0},
		{"claude-opus-5-6", "", "", 0, 0},
		{"claude-sonnet-4-6", "enabled", "", 10000, 10000},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s/%d", tt.model, tt.budget), func(t *testing.T) {
			s := newScriptedLoop(t, LoopConfig{Model: tt.model, ThinkingBudget: tt.budget})
			s.run(context.Background(), []api.Message{user("go")})
			var got effortReq
			s.decode(0, &got)
			if got.Thinking == nil {
				got.Thinking = &api.ThinkingConfig{}
			}
			if got.OutputConfig == nil {
				got.OutputConfig = &api.OutputConfig{}
			}
			if got.Thinking.Type != tt.wantType || got.Thinking.BudgetTokens != tt.wantBudget || got.OutputConfig.Effort != tt.wantEffort {
				t.Errorf("thinking = %+v, output_config = %+v", *got.Thinking, *got.OutputConfig)
			}
		})
	}
}
