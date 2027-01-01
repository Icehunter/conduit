package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/icehunter/conduit/internal/session"
	"github.com/icehunter/conduit/internal/settings"
)

func TestDesktopProviderResume(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	project := t.TempDir()
	requests := make(chan string, 4)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path %s", r.URL.Path)
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		requests <- string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello desktop\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	writeConduitConfig(t, fmt.Sprintf(`{"providers":{"openai-compatible.no-auth:fixture.fixture-model":{"kind":"openai-compatible","baseURL":%q,"credential":"no-auth:fixture","model":"fixture-model"}}}`, provider.URL+"/v1"))
	var catalog struct{ Models []desktopModel }
	status, data := postJSON(t, ts, "GET", "/api/models", nil, "", &catalog)
	if status != 200 || len(catalog.Models) != 1 || catalog.Models[0].Provider == "" {
		t.Fatalf("catalog %d %s", status, data)
	}
	choice := catalog.Models[0]
	id := createSession(t, ts, map[string]any{"cwd": project, "model": choice.Model, "provider": choice.Provider}, "")
	for i, prompt := range []string{"first fixture prompt", "second fixture prompt"} {
		fresh, err := New(Options{Cwd: srv.Cwd()})
		if err != nil {
			t.Fatal(err)
		}
		restarted := httptest.NewServer(fresh.Handler())
		t.Cleanup(restarted.Close)
		var rows []sessionSummary
		status, data = postJSON(t, restarted, "GET", "/api/sessions?cwd="+url.QueryEscape(project), nil, "", &rows)
		if status != 200 || len(rows) != 1 || rows[0].ID != id || rows[0].Model != choice.Model || rows[0].Provider != choice.Provider {
			t.Fatalf("list %d %s", status, data)
		}
		feed := openSSE(t, restarted, id)
		status, data = postJSON(t, restarted, "POST", "/api/sessions/"+id+"/messages", map[string]string{"content": prompt}, "", nil)
		if status != 202 {
			t.Fatalf("send %d %s", status, data)
		}
		var delta string
		for {
			ev := feed.next(t)
			if ev.Type == EventError {
				t.Fatal(ev.Message)
			}
			if ev.Type == EventSessionUpdated {
				break
			}
			if ev.Type == EventMessageDelta {
				delta += ev.Text
			}
		}
		if delta != "hello desktop" {
			t.Fatalf("delta %q", delta)
		}
		select {
		case body := <-requests:
			if !strings.Contains(body, `"model":"fixture-model"`) || strings.Count(body, prompt) != 1 || i == 1 && (!strings.Contains(body, "hello desktop") || strings.Count(body, "first fixture prompt") != 1) {
				t.Fatalf("incorrect provider request: %.800s", body)
			}
		default:
			t.Fatal("no provider request")
		}
		var messages []transcriptMessage
		status, data = postJSON(t, restarted, "GET", "/api/sessions/"+id+"/messages", nil, "", &messages)
		if status != 200 || len(messages) != 2*(i+1) || messages[len(messages)-1].Content != "hello desktop" {
			t.Fatalf("messages %d %s", status, data)
		}
		feed.cancel()
	}
}

func TestDesktopAdmissionAndStop(t *testing.T) {
	stub := &stubRunner{}
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		emit(Event{Type: EventSessionUpdated, Title: "not terminal"})
		<-ctx.Done()
		return ctx.Err()
	})
	srv, ts := newTestServer(t, Options{Runner: stub})
	defer srv.runCancel()
	id := createSession(t, ts, map[string]any{}, "")
	feed := openSSE(t, ts, id)
	path := "/api/sessions/" + id
	const n = 12
	statuses := make(chan int, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			req := httptest.NewRequest(http.MethodPost, path+"/messages", strings.NewReader(`{"content":"fixture"}`))
			w := httptest.NewRecorder()
			srv.Handler().ServeHTTP(w, req)
			statuses <- w.Code
		})
	}
	wg.Wait()
	close(statuses)
	accepted := 0
	for code := range statuses {
		switch code {
		case http.StatusAccepted:
			accepted++
		case http.StatusConflict:
		default:
			t.Fatalf("send status %d", code)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d", accepted)
	}
	code, data := postJSON(t, ts, "POST", path+"/stop", nil, "", nil)
	if code != 204 {
		t.Fatalf("stop %d %s", code, data)
	}
	if e := feed.next(t); e.Type != EventSessionUpdated || e.ID != id || srv.hub.get(id).isRunning() {
		t.Fatalf("terminal update %+v", e)
	}
	messages, err := readTranscript(sessionPath(srv.Cwd(), id))
	if err != nil || len(messages) != 1 {
		t.Fatalf("messages %+v %v", messages, err)
	}
}

func TestDesktopLegacyHistory(t *testing.T) {
	srv, ts := newTestServer(t, Options{Runner: &stubRunner{}})
	legacyDir := session.LegacyProjectDirInConfig(srv.Cwd(), settings.ClaudeDir())
	if err := os.MkdirAll(legacyDir, 0700); err != nil {
		t.Fatal(err)
	}
	original := `{"type":"user","message":{"content":"legacy text","role":"user"}}` + "\n"
	path := filepath.Join(legacyDir, "legacy.jsonl")
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	status, _ := postJSON(t, ts, "DELETE", "/api/sessions/legacy", nil, "", nil)
	if status != 409 {
		t.Fatalf("delete %d", status)
	}
	stream := openSSE(t, ts, "legacy")
	status, data := postJSON(t, ts, "POST", "/api/sessions/legacy/messages", map[string]string{"content": "new text"}, "", nil)
	if status != 202 {
		t.Fatalf("resume %d %s", status, data)
	}
	stream.next(t)
	messages, err := readTranscript(sessionPath(srv.Cwd(), "legacy"))
	if err != nil || len(messages) != 2 {
		t.Fatalf("messages %+v %v", messages, err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != original {
		t.Fatalf("legacy changed %q %v", b, err)
	}
}

func TestDesktopControlEvents(t *testing.T) {
	st := newSessionState("session", "dir")
	_, cancel := context.WithCancel(t.Context())
	defer cancel()
	if !st.tryStartRun(cancel) {
		t.Fatal("failed to start run")
	}
	slow := st.subscribe()
	defer st.unsubscribe(slow)
	for range eventBuffer {
		st.emitLocked(Event{Type: EventMessageDelta})
	}
	if !st.registerPerm("req", &permRequest{event: Event{Type: EventPermissionRequest, RequestID: "req"}}) {
		t.Fatal("register permission")
	}
	reconnected := st.subscribe()
	defer st.unsubscribe(reconnected)
	if len(reconnected) != 1 || (<-reconnected).RequestID != "req" {
		t.Fatal("missing pending approval")
	}
	st.finishRun(true)
	for len(slow) > 2 {
		<-slow
	}
	if len(slow) != 2 || (<-slow).Type != EventPermissionRequest || (<-slow).Type != EventSessionUpdated {
		t.Fatal("missing control events")
	}
}

func TestDesktopResolveProvider(t *testing.T) {
	p := settings.ActiveProviderSettings{Kind: settings.ProviderKindOpenAICompatible, Credential: "no-auth:fixture", BaseURL: "http://127.0.0.1/v1", Model: "same"}
	cfg := &settings.Merged{Providers: map[string]settings.ActiveProviderSettings{"alpha": p, "beta": p}, Roles: map[string]string{settings.RoleDefault: "alpha"}}
	for _, tc := range []struct {
		name, provider, family, want string
		fails                        bool
	}{
		{"explicit provider", "beta", p.Kind, "beta", false},
		{"default provider", "", p.Kind, "alpha", false},
		{"missing provider", "removed", p.Kind, "", true},
		{"different family", "", "anthropic", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveProvider(cfg, session.Details{Model: "same", Family: tc.family, Provider: tc.provider})
			if got != tc.want || (err != nil) != tc.fails {
				t.Fatalf("provider=%q err=%v", got, err)
			}
		})
	}
}

func TestChangeChatModel(t *testing.T) {
	_, ts := newTestServer(t, Options{})
	writeConduitConfig(t, `{"providers":{"openai-compatible.no-auth:local.two":{"kind":"openai-compatible","credential":"no-auth:local","model":"two","baseURL":"http://localhost:1234/v1"}}}`)
	id := createSession(t, ts, map[string]string{"model": "one"}, "")
	var catalog struct{ Models []desktopModel }
	postJSON(t, ts, "GET", "/api/models", nil, "", &catalog)
	if len(catalog.Models) != 1 {
		t.Fatal(catalog)
	}
	for _, tc := range []struct {
		name   string
		status int
	}{{"invalid", 400}, {"two", 204}} {
		status, body := postJSON(t, ts, "POST", "/api/sessions/"+id+"/model", map[string]string{"provider": catalog.Models[0].Provider, "model": tc.name}, "", nil)
		if status != tc.status {
			t.Fatalf("%d %s", status, body)
		}
	}
	var rows []sessionSummary
	postJSON(t, ts, "GET", "/api/sessions", nil, "", &rows)
	if len(rows) != 1 || rows[0].Model != "two" || rows[0].Provider != catalog.Models[0].Provider {
		t.Fatal(rows)
	}
}
