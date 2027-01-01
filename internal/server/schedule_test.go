package server

import (
	"context"
	"testing"
)

func TestDesktopSchedule(t *testing.T) {
	stub := &stubRunner{runs: make(chan RunRequest, 8)}
	stub.setScript(func(ctx context.Context, _ RunRequest, _ func(Event)) error { return ctx.Err() })
	srv, ts := newTestServer(t, Options{Runner: stub})
	defer srv.runCancel()
	writeConduitConfig(t, routingFixture)
	for _, action := range []string{"cancel", "stop", "delete", "dispatch"} {
		t.Run(action, func(t *testing.T) {
			id := createSession(t, ts, map[string]string{"provider": "openai-compatible.no-auth:fixture.fixture", "model": "fixture"}, "")
			path := "/api/sessions/" + id
			request := func(method, url string, body, out any, status int) {
				t.Helper()
				if code, data := postJSON(t, ts, method, path+url, body, "", out); code != status {
					t.Fatalf("%s %d %s", url, code, data)
				}
			}
			body := map[string]any{"content": "follow-up", "plan": true, "delayMinutes": 0}
			request("POST", "/schedule", body, nil, 400)
			body["delayMinutes"] = 5
			var created, seen scheduledPrompt
			request("POST", "/schedule", body, &created, 201)
			request("GET", "/schedule", nil, &seen, 200)
			if seen.ID == "" || seen.ID != created.ID || seen.Content != "follow-up" || seen.Due == 0 {
				t.Fatalf("schedule %+v", seen)
			}
			request("POST", "/schedule", body, nil, 409)
			st := srv.hub.get(id)
			st.admission.Lock()
			item := st.scheduled
			st.admission.Unlock()
			switch action {
			case "cancel":
				request("POST", "/schedule/wrong/cancel", nil, nil, 409)
				request("POST", "/schedule/"+seen.ID+"/cancel", nil, nil, 204)
			case "stop":
				request("POST", "/stop", nil, nil, 204)
			case "delete":
				request("DELETE", "", nil, nil, 204)
			}
			// Simulate an already-woken timer racing Stop or a duplicate delivery.
			srv.dispatchSchedule(st, item)
			srv.dispatchSchedule(st, item)
			srv.runsWg.Wait()
			if action == "dispatch" {
				if len(stub.runs) != 1 {
					t.Fatalf("got %d runs", len(stub.runs))
				}
				req := <-stub.runs
				if req.MessageID != created.ID || !req.Plan || req.Ask == nil || req.Prompt != "follow-up" {
					t.Fatal("lost scheduled request or permission callback")
				}
			} else if len(stub.runs) != 0 {
				t.Fatal("cancelled follow-up ran")
			}
		})
	}
}
