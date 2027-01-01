package server

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/workflow"
)

func TestDesktopWorkflowIsolation(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	defer srv.runCancel()
	a, b := createSession(t, ts, map[string]string{}, ""), createSession(t, ts, map[string]string{}, "")
	const path = "/api/sessions/"
	if code, _ := postJSON(t, ts, "POST", path+a+"/activity/workflows", map[string][]string{"prompts": {"hello"}}, "", nil); code != 400 {
		t.Fatalf("missing consent %d", code)
	}
	started, stopped := make(chan struct{}), make(chan struct{})
	host := desktopWorkflowHost{model: "test", send: func(ctx context.Context, r *api.MessageRequest) (*api.MessageResponse, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	}}
	owner := srv.hub.get(a).activity
	id, err := owner.startWorkflow(srv.runCtx, host, []string{"one"}, "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatalf("not started %+v", owner.workflowRows())
	}
	if len(srv.hub.get(b).activity.workflowRows()) != 0 || len(owner.workflowRows()) != 1 {
		t.Fatal("activity ownership")
	}
	for _, session := range []string{b, a} {
		code, _ := postJSON(t, ts, "POST", path+session+"/activity/"+id+"/stop", nil, "", nil)
		if session == b && code != 404 || session == a && code != 204 {
			t.Fatalf("stop %d", code)
		}
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("did not stop")
	}
	if owner.workflowRows()[0].Status != "killed" {
		t.Fatal("unexpected workflow status")
	}
}

func TestDesktopWorkflowToolFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := desktopWorkflowHost{model: "test", send: func(ctx context.Context, r *api.MessageRequest) (*api.MessageResponse, error) {
			if len(r.Tools) != 0 || len(r.Messages) != 1 || r.Model != "test" {
				t.Error("unexpected request")
			}
			return &api.MessageResponse{StopReason: "end_turn", Content: []api.ContentBlock{{Type: "text", Text: "ok " + r.Messages[0].Content[0].Text}}}, nil
		}}
		if _, err := host.ResolveWorkflow(t.Context(), workflow.WorkflowRef{Name: "other"}); err == nil {
			t.Error("allowed nested workflow")
		}
		if host.RunAgent(t.Context(), workflow.AgentRequest{Isolation: "worktree"}).Err == nil {
			t.Error("allowed isolation")
		}
		a := newSessionActivity()
		defer a.close()
		if _, err := a.startWorkflow(t.Context(), host, []string{"first", "second"}, ""); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		row := a.workflowRows()[0]
		if row.Status != "completed" || !strings.Contains(row.Output, "ok first") || !strings.Contains(row.Output, "ok second") {
			t.Fatalf("%+v", row)
		}
	})
}
