package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
)

type stalledCredentials struct {
	secure.Storage
	reads   atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (s *stalledCredentials) Get(service, key string) ([]byte, error) {
	if s.reads.Add(1) == 1 {
		close(s.started)
		<-s.release
	}
	return s.Storage.Get(service, key)
}

func TestDesktopConcurrentSessionStartup(t *testing.T) {
	store := &stalledCredentials{Storage: secure.NewMemoryStorage(), started: make(chan struct{}), release: make(chan struct{})}
	if err := settings.SaveProviderCredential(store, "fixture", "synthetic"); err != nil {
		t.Fatal(err)
	}
	runner := &AgentRunner{credentials: store}
	srv, ts := newTestServer(t, Options{Runner: runner})
	defer srv.runCancel()
	writeConduitConfig(t, `{"providers":{"anthropic-api.fixture.claude-fixture":{"kind":"anthropic-api","baseURL":"http://localhost:5001","model":"claude-fixture","credential":"fixture"}}}`)
	choice := map[string]string{"provider": "anthropic-api.fixture.claude-fixture", "model": "claude-fixture"}
	first, second := createSession(t, ts, choice, ""), createSession(t, ts, choice, "")
	var builds sync.WaitGroup
	defer builds.Wait()
	release := sync.OnceFunc(func() { close(store.release) })
	defer release()
	start := func(ctx context.Context, id string) <-chan error {
		done := make(chan error, 1)
		builds.Go(func() {
			_, err := runner.entryFor(ctx, RunRequest{Cwd: srv.cwd, SessionID: id})
			done <- err
		})
		return done
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	blocked := start(ctx, first)
	select {
	case <-store.started:
	case err := <-blocked:
		t.Fatalf("first session did not read credentials: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("first session never reached the credential store")
	}
	select {
	case err := <-start(t.Context(), second):
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("unrelated session blocked on the first credential read")
	}

	// Deletion cancels the run and evicts its cached entry, in that order.
	cancel()
	runner.Forget(first)
	release()
	if err := <-blocked; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled build returned %v", err)
	}
	if runner.loops[first] != nil || runner.loops[second] == nil {
		t.Fatal("cancelled build repopulated or disturbed the session cache")
	}
}

func TestDesktopStalledProvider(t *testing.T) {
	for _, tc := range []struct {
		name          string
		headers, stop bool
	}{
		{"no response", false, false},
		{"keepalives after partial", true, false},
		{"stop after partial", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limit := time.Second
			if tc.stop {
				limit = time.Minute
			}
			runner := &AgentRunner{streamTimeout: limit}
			srv, ts := newTestServer(t, Options{Runner: runner})
			defer srv.runCancel()
			var calls atomic.Int32
			disconnected := make(chan struct{})
			cleanup := make(chan struct{})
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				if calls.Add(1) > 1 {
					_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"recovered\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
					return
				}
				if tc.headers {
					_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
					w.(http.Flusher).Flush()
				}
				ticks := time.NewTicker(40 * time.Millisecond)
				defer ticks.Stop()
				for {
					select {
					case <-r.Context().Done():
						close(disconnected)
						return
					case <-cleanup:
						return
					case <-ticks.C:
						if tc.headers {
							_, _ = io.WriteString(w, ": ping\n\n")
							w.(http.Flusher).Flush()
						}
					}
				}
			}))
			defer provider.Close()
			defer close(cleanup)
			writeConduitConfig(t, fmt.Sprintf(`{"providers":{"openai-compatible.no-auth:fixture.fixture-model":{"kind":"openai-compatible","baseURL":%q,"credential":"no-auth:fixture","model":"fixture-model"}}}`, provider.URL+"/v1"))
			id := createSession(t, ts, map[string]any{"model": "fixture-model", "provider": "openai-compatible.no-auth:fixture.fixture-model"}, "")
			feed := openSSE(t, ts, id)
			defer feed.cancel()
			path := "/api/sessions/" + id
			turn := func(prompt string) (string, string) {
				t.Helper()
				if code, data := postJSON(t, ts, "POST", path+"/messages", map[string]string{"content": prompt}, "", nil); code != 202 {
					t.Fatalf("send %d %s", code, data)
				}
				var text, problem string
				for {
					ev := feed.next(t)
					switch ev.Type {
					case EventMessageDelta:
						text += ev.Text
						if tc.stop && text == "partial" {
							if code, data := postJSON(t, ts, "POST", path+"/stop", nil, "", nil); code != 204 {
								t.Fatalf("stop %d %s", code, data)
							}
						}
					case EventError:
						problem += ev.Message
					case EventSessionUpdated:
						return text, problem
					}
				}
			}
			text, problem := turn("first")
			if (tc.headers && text != "partial") || (tc.stop && problem != "") || (!tc.stop && !strings.Contains(problem, "provider stopped responding")) || srv.hub.get(id).isRunning() {
				t.Fatalf("first turn %q error %q", text, problem)
			}
			if tc.headers {
				var messages []transcriptMessage
				code, data := postJSON(t, ts, "GET", path+"/messages", nil, "", &messages)
				if code != 200 || len(messages) != 2 || !strings.Contains(messages[1].Content, "partial") {
					t.Fatalf("partial transcript %d %s", code, data)
				}
			}
			select {
			case <-disconnected:
			case <-time.After(2 * time.Second):
				t.Fatal("upstream request still open")
			}
			if text, problem = turn("again"); text != "recovered" || problem != "" {
				t.Fatalf("second turn %q error %q", text, problem)
			}
			writeConduitConfig(t, `{}`)
			if text, problem = turn("disconnected"); text != "" || !strings.Contains(problem, "no longer configured") || calls.Load() != 2 {
				t.Fatalf("removed provider received %d requests, turn %q error %q", calls.Load(), text, problem)
			}
		})
	}
}

func TestCachedSubscriptionRequiresConnectedAccount(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	writeConduitConfig(t, routingFixture)
	var view routingView
	if status, data := postJSON(t, ts, http.MethodGet, "/api/routing", nil, "", &view); status != 200 || len(view.Models) == 0 {
		t.Fatalf("catalog %d %s", status, data)
	}
	choice := view.Models[0]
	req := RunRequest{Cwd: srv.Cwd(), SessionID: createSession(t, ts, map[string]string{"provider": choice.Provider, "model": choice.Model}, "")}
	entry := &agentLoopEntry{provider: choice.Provider, model: choice.Model, family: providerFamilyAnthropic}
	runner := AgentRunner{loops: map[string]*agentLoopEntry{req.SessionID: entry}}
	if got, err := runner.entryFor(t.Context(), req); err != nil || got != entry {
		t.Fatalf("cached account not recognized: %v", err)
	}
	writeConduitConfig(t, `{}`)
	if got, err := runner.entryFor(t.Context(), req); err == nil || got != nil || runner.loops[req.SessionID] != nil {
		t.Fatalf("cached disconnected account: %v", err)
	}
}
