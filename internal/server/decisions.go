package server

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/pendingedits"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/tools/askusertool"
	"github.com/icehunter/conduit/internal/tools/planmodetool"
)

type decisionKey struct{}
type decisionScope struct {
	server  *Server
	session *sessionState
	runID   string
}

type desktopDecision struct {
	RunID   string               `json:"runId"`
	Kind    string               `json:"kind"`
	Text    string               `json:"text"`
	Options []askusertool.Option `json:"options,omitempty"`
	Multi   bool                 `json:"multi,omitempty"`
}

func (d *desktopDecision) valid(a permAnswer) bool {
	if d == nil {
		return a.runID == "" && len(a.answers) == 0
	}
	if d.RunID != a.runID {
		return false
	}
	if d.Kind != "question" || !a.allow {
		return len(a.answers) == 0
	}
	if len(a.answers) == 0 || (!d.Multi && len(a.answers) > 1) {
		return false
	}
	for _, v := range a.answers {
		if strings.TrimSpace(v) == "" {
			return false
		}
	}
	return true
}

func decide(ctx context.Context, name string, d desktopDecision) permAnswer {
	scope, ok := ctx.Value(decisionKey{}).(decisionScope)
	if !ok || ctx.Err() != nil {
		return permAnswer{behavior: BehaviorDeny}
	}
	d.RunID = scope.runID
	return scope.server.awaitDecision(ctx, scope.session, name, "", name, &d)
}

func desktopAskUser() *askusertool.AskUserQuestion {
	return &askusertool.AskUserQuestion{Ask: func(ctx context.Context, q string, opts []askusertool.Option, multi bool) []string {
		return decide(ctx, "AskUserQuestion", desktopDecision{Kind: "question", Text: q, Options: opts, Multi: multi}).answers
	}}
}

func desktopExitPlan() *planmodetool.ExitPlanMode {
	// Never leave the tool's auto-approval fallback enabled.
	return &planmodetool.ExitPlanMode{AskApprove: func(context.Context, string) planmodetool.PlanApprovalDecision {
		return planmodetool.PlanApprovalDecision{Discuss: true}
	}}
}

// Only an explicit Plan turn on a default-mode project can return to normal
// permissions. A project configured read-only stays read-only.
func enablePlanDecision(entry *agentLoopEntry) {
	if _, ok := entry.reg.Lookup("ExitPlanMode"); !ok || entry.gate.Mode() != permissions.ModePlan {
		return
	}
	entry.gate.SetInteractivePlanExit(true)
	base := entry.lp.SystemOverlay()
	base = base[:len(base)-1]
	directive := api.SystemBlock{Type: "text", Text: agent.PlanModeDirective}
	entry.lp.SetModeDirective([]api.SystemBlock{directive})
	entry.lp.SetSystemOverlay(append(base, directive))
	entry.reg.Register(&planmodetool.ExitPlanMode{
		AskApprove: func(ctx context.Context, plan string) planmodetool.PlanApprovalDecision {
			if entry.gate.Mode() != permissions.ModePlan || strings.TrimSpace(plan) == "" {
				return planmodetool.PlanApprovalDecision{Discuss: true}
			}
			a := decide(ctx, "ExitPlanMode", desktopDecision{Kind: "plan", Text: plan})
			return planmodetool.PlanApprovalDecision{Approved: a.allow && ctx.Err() == nil, Discuss: !a.allow && a.reason == "discuss", Feedback: a.reason, Mode: permissions.ModeDefault}
		},
		SetMode: func(_ permissions.Mode) {
			entry.gate.SetMode(permissions.ModeDefault)
			entry.lp.SetModeDirective(nil)
			entry.lp.SetSystemOverlay(base)
		},
	})
}

type editReview struct {
	stager *pendingedits.GatedStager
	ctx    context.Context
	emit   func(Event)
}

func newEditReview(g *permissions.Gate) *editReview {
	return &editReview{stager: &pendingedits.GatedStager{Table: pendingedits.NewTable(), Gate: g}}
}
func (r *editReview) start(ctx context.Context, emit func(Event)) { r.ctx = ctx; r.emit = emit }
func (r *editReview) reset()                                      { r.stager.Table.Clear(); r.ctx = nil; r.emit = nil }
func (r *editReview) batch(_ int) bool {
	return r.stager.Gate.Mode() == permissions.ModeAcceptEditsLive && r.finish()
}
func (r *editReview) finish() bool {
	paused := false
	for _, e := range r.stager.Table.Drain() {
		if err := reviewEdit(r.ctx, e); err != nil {
			paused = true
			if r.ctx.Err() == nil {
				r.emit(Event{Type: EventError, Message: err.Error()})
			}
		}
	}
	return paused
}

func reviewEdit(ctx context.Context, e pendingedits.Entry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(e.OrigContent)+len(e.NewContent) > 512*1024 || !utf8.Valid(e.NewContent) || !utf8.Valid(e.OrigContent) {
		return fmt.Errorf("cannot preview %s, no changes applied", e.Path)
	}
	lines := pendingedits.Diff(e.OrigContent, e.NewContent)
	hunks := pendingedits.Hunks(lines, pendingedits.DefaultHunkContext)
	if len(hunks) == 0 {
		return fmt.Errorf("no reviewable changes for %s", e.Path)
	}
	accepted := make([]bool, len(hunks))
	count := 0
	for i, h := range hunks {
		var body strings.Builder
		fmt.Fprintf(&body, "%s · %d/%d\n@@ -%d,%d +%d,%d @@\n", e.Path, i+1, len(hunks), h.OldStart, h.OldLength, h.NewStart, h.NewLength)
		for _, l := range h.Lines {
			body.WriteString(map[pendingedits.DiffOp]string{pendingedits.DiffDelete: "-", pendingedits.DiffInsert: "+", pendingedits.DiffEqual: " "}[l.Op] + l.Text + "\n")
		}
		accepted[i] = decide(ctx, e.ToolName, desktopDecision{Kind: "edit", Text: body.String()}).allow
		if err := ctx.Err(); err != nil {
			return err
		}
		if accepted[i] {
			count++
		}
	}
	if count > 0 {
		e.NewContent = pendingedits.Apply(e.OrigContent, e.NewContent, lines, hunks, accepted)
		if err := pendingedits.FlushOne(e); err != nil {
			return fmt.Errorf("apply %s: %w", e.Path, err)
		}
	}
	if count < len(hunks) {
		return fmt.Errorf("applied %d of %d changes to %s", count, len(hunks), e.Path)
	}
	return nil
}
