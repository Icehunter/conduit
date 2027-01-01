package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSuggestionsManualRecall(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	var recalls atomic.Int32
	memory := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recalls.Add(1)
		var body map[string]any
		if r.Method != http.MethodPost || r.URL.Path != "/v1/default/banks/coding-agent::project/memories/recall" ||
			r.Header.Get("Authorization") != "Bearer fixture-key" || json.NewDecoder(r.Body).Decode(&body) != nil ||
			body["query"] != "Add tests" || len(body) != 2 {
			t.Error("Unexpected Hindsight request")
		}
		_, _ = io.WriteString(w, `{"results":[{"text":"Prefers short tests","metadata":{"private":"other"}}]}`)
	}))
	defer memory.Close()
	t.Setenv("HINDSIGHT_API_URL", memory.URL)
	t.Setenv("HINDSIGHT_BANK_ID", "coding-agent::project")
	t.Setenv("HINDSIGHT_API_KEY", "fixture-key")
	requests := make(chan string, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- string(data)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Add tests for errors."},"finish_reason":"stop"}]}`)
	}))
	defer provider.Close()
	writeConduitConfig(t, fmt.Sprintf(`{"providers":{
		"openai-compatible.no-auth:fixture.main":{"kind":"openai-compatible","credential":"no-auth:fixture","model":"main","baseURL":%q},
		"openai-compatible.no-auth:fixture.quick":{"kind":"openai-compatible","credential":"no-auth:fixture","model":"quick","baseURL":%q}},
		"roles":{"default":"openai-compatible.no-auth:fixture.main","background":"openai-compatible.no-auth:fixture.quick"}}`, provider.URL+"/v1", provider.URL+"/v1"))
	req := map[string]any{"prompt": "Add tests"}
	for _, recall := range []bool{false, true} {
		if recall {
			req["hindsight"] = true
		}
		var result map[string]string
		status, data := postJSON(t, ts, http.MethodPost, "/api/suggestions", req, "", &result)
		if status != 200 || result["suggestion"] != "Add tests for errors." {
			t.Fatalf("suggestion %d %s", status, data)
		}
		body := <-requests
		if !strings.Contains(body, `"model":"quick"`) || !strings.Contains(body, "Add tests") || strings.Contains(body, "Prefers short tests") != recall ||
			strings.Contains(body, `"tools"`) || strings.Contains(body, "fixture-key") || strings.Contains(body, `"private"`) || (recalls.Load() == 1) != recall {
			t.Fatalf("unexpected provider request %s", body)
		}
	}
	t.Setenv("HINDSIGHT_API_URL", "")
	status, data := postJSON(t, ts, http.MethodPost, "/api/suggestions", req, "", nil)
	if status != 502 || !strings.Contains(string(data), "HINDSIGHT_API_URL") || len(requests) != 0 {
		t.Fatalf("unconfigured memory %d %s", status, data)
	}
}

func TestSuggestionValidation(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	for _, tc := range []struct {
		prompt string
		status int
	}{
		{"  ", 400}, {strings.Repeat("a", 8193), 400}, {"Add tests", 409},
	} {
		status, body := postJSON(t, ts, http.MethodPost, "/api/suggestions", map[string]string{"prompt": tc.prompt}, "", nil)
		if status != tc.status {
			t.Fatalf("got %d %s, want %d", status, body, tc.status)
		}
	}
}

func TestSuggestionHonchoScopedSearch(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	var calls atomic.Int32
	memory := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		if r.Method != http.MethodPost || r.URL.Path != "/v3/workspaces/work/peers/human/search" ||
			r.Header.Get("Authorization") != "Bearer fixture-key" || json.NewDecoder(r.Body).Decode(&body) != nil ||
			body["query"] != "Improve this" || body["limit"] != float64(3) {
			t.Error("Unexpected Honcho request")
		}
		_, _ = io.WriteString(w, `[
			{"peer_id":"human","workspace_id":"work","content":"Add regression tests","metadata":{"note":"private-marker"}},
			{"peer_id":"assistant","workspace_id":"work","content":"private-marker peer"},
			{"peer_id":"human","workspace_id":"other","content":"private-marker workspace"}
		]`)
	}))
	defer memory.Close()
	t.Setenv("HONCHO_URL", memory.URL)
	t.Setenv("HONCHO_WORKSPACE_ID", "work")
	t.Setenv("HONCHO_PEER_ID", "human")
	t.Setenv("HONCHO_API_KEY", "fixture-key")
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		body := string(data)
		if err != nil || !strings.Contains(body, "Add regression tests") || strings.Contains(body, "private-marker") || strings.Contains(body, "fixture-key") {
			t.Errorf("unexpected provider request %v %s", err, body)
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Improve this with regression tests."},"finish_reason":"stop"}]}`)
	}))
	defer provider.Close()
	writeConduitConfig(t, fmt.Sprintf(`{"providers":{"openai-compatible.no-auth:fixture.main":{"kind":"openai-compatible","credential":"no-auth:fixture","model":"main","baseURL":%q}},"roles":{"default":"openai-compatible.no-auth:fixture.main"}}`, provider.URL+"/v1"))
	req := map[string]any{"prompt": "Improve this", "honcho": true, "hindsight": true}
	status, data := postJSON(t, ts, http.MethodPost, "/api/suggestions", req, "", nil)
	if status != 400 || calls.Load() != 0 {
		t.Fatalf("multiple memory services %d %s", status, data)
	}
	delete(req, "hindsight")
	status, data = postJSON(t, ts, http.MethodPost, "/api/suggestions", req, "", nil)
	if status != 200 || calls.Load() != 1 {
		t.Fatalf("honcho %d %s", status, data)
	}
}
