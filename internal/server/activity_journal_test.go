package server

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/settings"
)

func TestDesktopJournalResumesAfterRestart(t *testing.T) {
	t.Setenv("CONDUIT_CONFIG_DIR", t.TempDir())
	cwd := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		owner := newSessionState("owner", cwd).activity
		calls := 0
		provider := settings.ActiveProviderSettings{Kind: settings.ProviderKindAnthropicAPI, Account: "fixture"}
		host := desktopWorkflowHost{model: "test", provider: provider, send: func(_ context.Context, _ *api.MessageRequest) (*api.MessageResponse, error) {
			calls++
			return &api.MessageResponse{StopReason: "end_turn", Content: []api.ContentBlock{{Type: "text", Text: "saved"}}}, nil
		}}
		id, err := owner.startWorkflow(t.Context(), host, []string{"one"}, "")
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		owner.close()
		fresh := newSessionState("owner", cwd).activity
		rows := fresh.workflowRows()
		if len(rows) != 1 || !rows[0].Replayable || rows[0].ModelReplay || !strings.Contains(rows[0].Output, "saved") {
			t.Fatalf("restored %#v", rows)
		}
		for _, other := range []*sessionActivity{newSessionState("other", cwd).activity, newSessionState("owner", cwd+"2").activity} {
			if _, err := other.resumeInput(id, false); err == nil || len(other.workflowRows()) > 0 {
				t.Fatal("out of scope journal")
			}
		}
		if _, err := fresh.resumeInput(id, true); err == nil {
			t.Fatal("model accessed UI journal")
		}
		if _, err := fresh.resumeInput("../"+id, false); err == nil {
			t.Fatal("accepted path")
		}
		changed := host
		changed.effort = "high"
		if _, err := fresh.startWorkflow(t.Context(), changed, []string{"one"}, id); err == nil {
			t.Fatal("reused journal across effort change")
		}
		if _, err := fresh.startWorkflow(t.Context(), host, []string{"one"}, id); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		row := fresh.workflowRows()[0]
		if row.ID == id || row.Cached != 1 || !strings.Contains(row.Output, "saved") || calls != 1 {
			t.Fatalf("replay %#v calls %d", row, calls)
		}
		legacy, err := fresh.readWorkflow(id)
		if err != nil {
			t.Fatal(err)
		}
		legacy.Input.ProviderTarget = ""
		if err := legacy.save(filepath.Join(journalDir(cwd, "owner"), id)); err != nil {
			t.Fatal(err)
		}
		restored := newSessionState("owner", cwd).activity
		for _, r := range restored.workflowRows() {
			if r.ID == id && (r.Replayable || !strings.Contains(r.Output, "saved")) {
				t.Fatalf("legacy journal should be readable only: %#v", r)
			}
		}
		if _, err := restored.startWorkflow(t.Context(), host, []string{"one"}, id); err == nil {
			t.Fatal("reused journal without provider identity")
		}
		if err := removeDesktopJournals(cwd, "owner"); err != nil {
			t.Fatal(err)
		}
		if len(newSessionState("owner", cwd).activity.workflowRows()) > 0 {
			t.Fatal("retained deleted chat journal")
		}
	})
}

func TestDesktopJournalModelReplay(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	id := createSession(t, ts, map[string]string{}, "")
	st := srv.hub.get(id)
	if err := globalconfig.SetTrusted(st.cwd); err != nil {
		t.Fatal(err)
	}
	host := &chatWorkflow{cwd: st.cwd, activity: st.activity, providerTarget: "first"}
	input := json.RawMessage(`{"script":"export const meta = {name:'example', description:'demo'}\nreturn args.value","args":{"value":42}}`)
	result, err := host.Execute(t.Context(), input)
	if err != nil || result.IsError {
		t.Fatalf("%+v %v", result, err)
	}
	row := st.activity.workflowRows()[0]
	if !row.ModelReplay || row.Replayable {
		t.Fatalf("%#v", row)
	}
	if code, _ := postJSON(t, ts, "POST", "/api/sessions/"+id+"/activity/workflows", map[string]any{"consent": true, "resume": row.ID}, "", nil); code != 404 {
		t.Fatalf("UI replayed model run: %d", code)
	}
	host.activity = newSessionState(id, st.cwd).activity
	resume := json.RawMessage(fmt.Sprintf(`{"resumeFromRunId":%q}`, row.ID))
	host.providerTarget = "second"
	if res, err := host.Execute(t.Context(), resume); err != nil || !res.IsError {
		t.Fatalf("replayed model workflow with different provider: %+v %v", res, err)
	}
	host.providerTarget = "first"
	result, err = host.Execute(t.Context(), resume)
	if err != nil || result.IsError || !strings.Contains(host.activity.workflowRows()[0].Output, "42") {
		t.Fatalf("replay %+v %v", result, err)
	}
}

func TestDesktopJournalResumeInterrupted(t *testing.T) {
	t.Setenv("CONDUIT_CONFIG_DIR", t.TempDir())
	cwd := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		owner := newSessionState("owner", cwd).activity
		prompts := []string{"first", "second"}
		provider := settings.ActiveProviderSettings{Kind: settings.ProviderKindOpenAICompatible, EndpointID: "primary", Account: "alice", Credential: "local-alias", BaseURL: "https://first.invalid/v1"}
		host := desktopWorkflowHost{model: "test", provider: provider, send: func(ctx context.Context, req *api.MessageRequest) (*api.MessageResponse, error) {
			if req.Messages[0].Content[0].Text == "second" {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &api.MessageResponse{StopReason: "end_turn", Content: []api.ContentBlock{{Type: "text", Text: "first result"}}}, nil
		}}
		id, err := owner.startWorkflow(t.Context(), host, prompts, "")
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		// Closing the session stops the blocked prompt without writing a final
		// activity row. The next process can still resume from the initial record.
		owner.close()
		synctest.Wait()
		fresh := newSessionState("owner", cwd).activity
		if rows := fresh.workflowRows(); len(rows) != 1 || rows[0].Detail != "Interrupted" {
			t.Fatalf("interrupted rows %#v", rows)
		}
		for _, change := range []struct {
			name string
			edit func(*settings.ActiveProviderSettings)
		}{
			{"server", func(p *settings.ActiveProviderSettings) { p.BaseURL = "https://second.invalid/v1" }},
			{"account", func(p *settings.ActiveProviderSettings) { p.Account = "bob" }},
			{"credential alias", func(p *settings.ActiveProviderSettings) { p.Credential = "other-alias" }},
			{"endpoint ID", func(p *settings.ActiveProviderSettings) { p.EndpointID = "new" }},
		} {
			other := host
			change.edit(&other.provider)
			other.send = func(context.Context, *api.MessageRequest) (*api.MessageResponse, error) {
				t.Errorf("sent a prompt after changing %s", change.name)
				return nil, context.Canceled
			}
			if _, err := fresh.startWorkflow(t.Context(), other, prompts, id); err == nil {
				synctest.Wait()
				t.Fatalf("replayed after changing %s", change.name)
			}
		}
		host.send = func(_ context.Context, req *api.MessageRequest) (*api.MessageResponse, error) {
			if req.Messages[0].Content[0].Text != "second" {
				t.Error("ran the completed prompt again")
			}
			return &api.MessageResponse{StopReason: "end_turn", Content: []api.ContentBlock{{Type: "text", Text: "second result"}}}, nil
		}
		if _, err := fresh.startWorkflow(t.Context(), host, prompts, id); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		row := fresh.workflowRows()[0]
		if row.Status != "completed" || row.Cached != 1 || !strings.Contains(row.Output, "first result") || !strings.Contains(row.Output, "second result") {
			t.Fatalf("recovery %#v", row)
		}
	})
}
