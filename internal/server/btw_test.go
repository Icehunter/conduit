package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/session"
)

func TestDesktopSideQuestion(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	started := make(chan struct{})
	stopped := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		body := string(data)
		if !strings.Contains(body, `"model":"selected"`) || !strings.Contains(body, "prior answer") || strings.Contains(body, "pending prompt") || !strings.Contains(body, "side question fixture") {
			t.Errorf("wrong side request: %.1000s", body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(body, "stall please") {
			close(started)
			select {
			case <-r.Context().Done():
				close(stopped)
			case <-time.After(4 * time.Second):
				t.Error("provider request not cancelled")
			}
			return
		}
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"answer only"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`+"\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	writeConduitConfig(t, fmt.Sprintf(`{"providers":{"openai-compatible.no-auth:fixture.selected":{"kind":"openai-compatible","model":"selected","credential":"no-auth:fixture","baseURL":%q}}}`, provider.URL+"/v1"))
	id := createSession(t, ts, map[string]string{"provider": "openai-compatible.no-auth:fixture.selected", "model": "selected"}, "")
	path := sessionPath(srv.cwd, id)
	sess := session.FromFile(path)
	for i, text := range []string{"original prompt", "prior answer", "pending prompt"} {
		role := "user"
		if i == 1 {
			role = "assistant"
		}
		if err := sess.AppendMessage(api.Message{Role: role, Content: []api.ContentBlock{{Type: "text", Text: text}}}); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	st := srv.hub.get(id)
	st.tryStartRun(func() {})
	defer st.finishRun(false)
	url := "/api/sessions/" + id + "/btw"
	ask := func(cwd, question string, want int) {
		t.Helper()
		var result struct{ Answer string }
		code, data := postJSON(t, ts, http.MethodPost, url, map[string]string{"cwd": cwd, "question": question}, "", &result)
		if code != want || want == 200 && result.Answer != "answer only" {
			t.Fatalf("side question %d %s", code, data)
		}
	}
	ask(srv.cwd, " ", 400)
	ask(t.TempDir(), "side question fixture", 404)
	ask(srv.cwd, "side question fixture", 200)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(fmt.Sprintf(`{"cwd":%q,"question":"side question fixture stall please"}`, srv.cwd)))
	done := make(chan int, 1)
	go func() { w := httptest.NewRecorder(); srv.Handler().ServeHTTP(w, req); done <- w.Code }()
	select {
	case <-started:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("no side request")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("side request did not stop")
	}
	if code := <-done; code != 504 {
		t.Fatalf("cancel status %d", code)
	}
	writeConduitConfig(t, `{}`)
	ask(srv.cwd, "side question fixture", 409)
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || !st.isRunning() {
		t.Fatalf("side question changed the running chat: %v", err)
	}
}
