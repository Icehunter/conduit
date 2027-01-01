package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/icehunter/conduit/internal/settings"
)

func TestDesktopEfforts(t *testing.T) {
	for _, tc := range []struct {
		model, kind string
		want        []string
	}{
		{"claude-opus-5-6", settings.ProviderKindClaudeSubscription, []string{"low", "normal", "high", "max"}},
		{"claude-fable-5-2", settings.ProviderKindAnthropicAPI, []string{"low", "normal", "high", "max"}},
		{"gpt-5", settings.ProviderKindOpenAICompatible, []string{"low", "normal", "high"}},
		{"gpt-4o", settings.ProviderKindOpenAICompatible, nil},
		{"gpt-5", settings.ProviderKindMCP, nil},
	} {
		t.Run(tc.model+"_"+tc.kind, func(t *testing.T) {
			if got := desktopEfforts(tc.model, tc.kind); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
	local := settings.ActiveProviderSettings{Model: "fixture", Kind: settings.ProviderKindOpenAICompatible, BaseURL: "http://127.0.0.1:1123/v1"}
	if !slices.Contains(desktopProviderEfforts(local), "high") {
		t.Fatal("local model missing effort")
	}
	local.ExtraBody = map[string]any{"enable_thinking": false}
	if got := desktopProviderEfforts(local); len(got) != 0 {
		t.Fatalf("thinking disabled but offered %v", got)
	}
}

func TestUnsupportedEffortDoesNotPersist(t *testing.T) {
	srv, ts := newTestServer(t, Options{Runner: &stubRunner{}})
	writeConduitConfig(t, `{"providers":{"openai-compatible.no-auth:fixture.gpt-4o":{"kind":"openai-compatible","baseURL":"https://example.test/v1","credential":"no-auth:fixture","model":"gpt-4o"}}}`)
	id := createSession(t, ts, map[string]any{"model": "gpt-4o", "provider": "openai-compatible.no-auth:fixture.gpt-4o"}, "")
	for _, effort := range []string{"bogus", "high"} {
		code, data := postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages", map[string]string{"content": "test", "effort": effort}, "", nil)
		if code != http.StatusBadRequest {
			t.Fatalf("effort %q returned %d %s", effort, code, data)
		}
	}
	rows, err := readTranscript(sessionPath(srv.Cwd(), id))
	if err != nil || len(rows) != 0 {
		t.Fatalf("rejected prompts persisted: %+v, %v", rows, err)
	}
}

func TestDesktopEffortPerTurn(t *testing.T) {
	t.Setenv("CLAUDE_THINKING_BUDGET", "3000")
	_, ts := newTestServer(t, Options{})
	requests := make(chan string, 4)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Effort string `json:"reasoning_effort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		requests <- body.Effort
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	writeConduitConfig(t, fmt.Sprintf(`{"providers":{"openai-compatible.no-auth:fixture.fixture":{"kind":"openai-compatible","baseURL":%q,"credential":"no-auth:fixture","model":"fixture"}}}`, provider.URL+"/v1"))
	id := createSession(t, ts, map[string]any{"provider": "openai-compatible.no-auth:fixture.fixture", "model": "fixture"}, "")
	feed := openSSE(t, ts, id)
	for _, tc := range []struct{ effort, wire string }{
		{"high", "high"}, {"normal", ""}, {"low", "low"}, {"", "medium"},
	} {
		body := map[string]string{"content": "synthetic turn"}
		if tc.effort != "" {
			body["effort"] = tc.effort
		}
		code, data := postJSON(t, ts, http.MethodPost, "/api/sessions/"+id+"/messages", body, "", nil)
		if code != http.StatusAccepted {
			t.Fatalf("turn %q: %d %s", tc.effort, code, data)
		}
		for {
			ev := feed.next(t)
			if ev.Type == EventError {
				t.Fatal(ev.Message)
			}
			if ev.Type == EventSessionUpdated {
				break
			}
		}
		select {
		case got := <-requests:
			if got != tc.wire {
				t.Fatalf("effort %q sent %q, want %q", tc.effort, got, tc.wire)
			}
		default:
			t.Fatal("missing provider request")
		}
	}
}
