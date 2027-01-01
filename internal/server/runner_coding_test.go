package server

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/secure"
	"github.com/icehunter/conduit/internal/settings"
)

func TestDesktopCodingPolicy(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SANDBOXED", "")
	runner := &AgentRunner{credentials: secure.NewMemoryStorage()}
	srv, ts := newTestServer(t, Options{Runner: runner})
	defer srv.runCancel()
	if b, err := exec.Command("git", "init", srv.cwd).CombinedOutput(); err != nil {
		t.Fatalf("git init %v %s", err, b)
	}
	writeConduitConfig(t, routingFixture)
	id := createSession(t, ts, map[string]string{"provider": "openai-compatible.no-auth:fixture.fixture", "model": "fixture"}, "")
	req := RunRequest{Cwd: srv.cwd, SessionID: id, MessageID: "test"}
	policy := `"definitionOfDone":{"enabled":true,"checks":[{"id":"status","command":"git status --porcelain"}]},`
	config := func(fields string) { writeConduitConfig(t, strings.Replace(routingFixture, "{", "{"+fields, 1)) }
	if e, err := runner.entryFor(t.Context(), req); err != nil || e.coding != nil {
		t.Fatalf("ordinary chat %v", err)
	}
	config(policy)
	if _, err := runner.entryFor(t.Context(), req); err == nil || !strings.Contains(err.Error(), "trusted") {
		t.Fatalf("untrusted worktree: %v", err)
	}
	t.Setenv("CLAUDE_CODE_SANDBOXED", "1")
	for _, tc := range []struct{ name, fields string }{
		{"bypass", policy + `"permissions":{"defaultMode":"bypassPermissions"},`},
		{"unknown setting", `"definitionOfDone":{"enabled":true,"invalid":true},`},
		{"no separate reviewer", strings.Replace(policy, `"enabled":true`, `"enabled":true,"requireReview":true`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config(tc.fields)
			if _, err := runner.entryFor(t.Context(), req); err == nil {
				t.Fatal("unsafe policy accepted")
			}
		})
	}
	config(policy + `"permissions":{"ask":["Bash","Shell"]},`)
	e, err := runner.entryFor(t.Context(), req)
	if err != nil || e.coding == nil {
		t.Fatalf("verified session setup %v", err)
	}
	asked := false
	consent := false
	e.lp.SetAskPermission(func(ctx context.Context, name, input string) (bool, bool) {
		if name != "Bash" && name != "Shell" || input != "git status --porcelain" {
			t.Errorf("unexpected permission %s %s", name, input)
		}
		asked = true
		return consent, false
	})
	if err := settings.UpdateDesktopTools(srv.cwd, func(p *settings.DesktopTools) { p.Disabled = []string{"Bash"} }); err != nil {
		t.Fatal(err)
	}
	if rt, err := e.startCoding(t.Context()); err == nil || rt != nil {
		t.Fatal("disabled shell allowed verification")
	}
	if err := settings.UpdateDesktopTools(srv.cwd, func(p *settings.DesktopTools) { p.Disabled = nil }); err != nil {
		t.Fatal(err)
	}
	rt, err := e.startCoding(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rt.Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, ok := e.reg.Lookup("CodingTask"); !ok {
		t.Fatal("no coding task")
	}
	verify := rt.Completion(nil, nil).Verify
	d, err := verify(t.Context(), agent.CompletionCandidate{})
	if err != nil || !asked || d.Status != agent.CompletionBlocked {
		t.Fatalf("declined check status %s asked %v err %v", d.Status, asked, err)
	}
	consent = true
	asked = false
	d, err = verify(t.Context(), agent.CompletionCandidate{})
	if err != nil || !asked || d.Status != agent.CompletionVerified {
		t.Fatalf("approved check status %s asked %v err %v", d.Status, asked, err)
	}
	config("")
	if _, err := runner.entryFor(t.Context(), req); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("live downgrade accepted: %v", err)
	}
}

func TestDesktopCompletionProgress(t *testing.T) {
	p := runProgress{Phase: "Running", Tool: "Edit"}
	for _, tc := range []struct {
		state agent.CompletionStatus
		phase string
	}{
		{agent.CompletionVerifying, "Verifying changes"},
		{agent.CompletionRepairing, "Repairing changes · 2"},
		{agent.CompletionVerified, "Changes verified"},
		{agent.CompletionBlocked, "Verification blocked"},
	} {
		p.observe(agent.LoopEvent{Type: agent.EventCompletion, CompletionStatus: tc.state, CompletionAttempt: 2}, time.Now(), nil)
		if p.Phase != tc.phase || p.Tool != "" {
			t.Fatal(p)
		}
	}
}

func TestDesktopWritersStayInWorktree(t *testing.T) {
	srv, _ := newTestServer(t, Options{})
	own := srv.hub.ensure("own", srv.cwd)
	scope := decisionScope{server: srv, session: own}
	other := srv.hub.ensure("other", t.TempDir())
	other.tryStartRun(func() {})
	defer other.finishRun(false)
	if desktopWriters(scope) {
		t.Fatal("unrelated project blocked verification")
	}
	same := srv.hub.ensure("same", srv.cwd)
	same.tryStartRun(func() {})
	defer same.finishRun(false)
	if !desktopWriters(scope) {
		t.Fatal("same project writer ignored")
	}
}
