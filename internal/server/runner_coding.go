package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/icehunter/conduit/internal/app"
	"github.com/icehunter/conduit/internal/bgjobs"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/hooks"
	"github.com/icehunter/conduit/internal/implguard"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/subagent"
	"github.com/icehunter/conduit/internal/team"
	"github.com/icehunter/conduit/internal/workflow"
)

// A policy cannot silently change the user's pinned foreground model.
func desktopCodingGuard(ctx context.Context, cwd string, trusted bool, cfg *settings.Merged, policies settings.CodingPolicies) (*implguard.Guard, string, error) {
	if policies.DefinitionOfDone == nil || !policies.DefinitionOfDone.Enabled {
		return nil, "", nil
	}
	if !trusted || permissions.Mode(cfg.DefaultMode) == permissions.ModeBypassPermissions {
		return nil, "", errors.New("verified coding requires a trusted worktree with permission checks enabled")
	}
	root, err := app.RepositoryRoot(ctx, cwd)
	if err != nil {
		return nil, "", fmt.Errorf("verified coding: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(cwd)
	if err != nil || root != resolved {
		return nil, "", errors.New("verified coding requires opening the Git worktree root")
	}
	if ok, err := globalconfig.IsTrusted(root); err != nil || !ok {
		return nil, "", errors.New("verified coding requires a trusted Git root")
	}
	main := cfg.Roles[settings.RoleMain]
	if main == "" {
		main = cfg.Roles[settings.RoleDefault]
	}
	if main == "" {
		return nil, "", errors.New("configure a main or default model before starting verified coding")
	}
	for _, role := range []string{settings.RoleMain, settings.RoleDefault, settings.RoleImplement, settings.RoleReview} {
		var refs []string
		if ref := cfg.Roles[role]; ref != "" {
			refs = append(refs, ref)
		}
		if pool := policies.RolePools[role]; pool != "" {
			refs = append(refs, policies.ProviderPools[pool].Members...)
		}
		for _, ref := range refs {
			p, ok := cfg.Providers[ref]
			if !ok || p.Kind == settings.ProviderKindMCP || p.Model == "" || settings.ValidateProviderSettings(p) != nil {
				return nil, "", fmt.Errorf("verified coding requires an available API model for %s", role)
			}
		}
	}
	resolver := app.CodingProviderResolver{Settings: cfg, Policies: policies}
	if policies.DefinitionOfDone.RequireReview && !resolver.DistinctReview() {
		return nil, "", errors.New("verified coding requires distinct implement and review models")
	}
	implement := cfg.Roles[settings.RoleImplement]
	active := policies.RolePools[settings.RoleImplement] != "" || (implement != "" && implement != main)
	return implguard.New(func() (bool, string) { return active, "configured implementer" }), main, nil
}

func desktopWriters(scope decisionScope) bool {
	if bgjobs.Default.Running() > 0 || workflow.Default.Running() > 0 || subagent.Default.Running() > 0 || len(team.Default.Names()) > 1 {
		return true
	}
	if group := hooks.GetDefaultAsyncGroup(); group != nil && group.Running() > 0 {
		return true
	}
	if scope.server == nil {
		return false
	}
	if !scope.server.workspaceMu.TryLock() {
		return true
	}
	scope.server.workspaceMu.Unlock()
	h := scope.server.hub
	h.mu.Lock()

	states := make([]*sessionState, 0, len(h.states))
	for _, st := range h.states {
		states = append(states, st)
	}
	h.mu.Unlock()
	for _, st := range states {
		if scope.session != nil && st != scope.session && !workspaceOverlap(scope.session.cwd, st.cwd) {
			continue
		}
		if st != scope.session && st.isRunning() {
			return true
		}
		if st.activity != nil {
			if st.activity.jobs.Running() > 0 || st.activity.workflows.Running() > 0 {
				return true
			}
			st.activity.mu.Lock()
			running := slices.ContainsFunc(st.activity.children, func(row *activityRow) bool { return row.stop != nil })
			st.activity.mu.Unlock()
			if running {
				return true
			}
		}
	}
	return false
}

func (e *agentLoopEntry) startCoding(ctx context.Context) (*app.CodingRuntime, error) {
	options := *e.coding
	// CodingTask writes and verification commands use host callbacks. Respect
	// the desktop tool switches even though these callbacks bypass the registry.
	state, _, err := settings.LoadConduitProjectState(options.Root)
	if err != nil {
		return nil, fmt.Errorf("load verified coding tools: %w", err)
	}
	for _, name := range []string{"Read", "Edit", "Write", "Bash", "Shell", "CodingTask"} {
		if slices.Contains(state.DesktopTools.Disabled, name) {
			return nil, fmt.Errorf("verified coding unavailable while %s is disabled", name)
		}
	}
	scope, _ := ctx.Value(decisionKey{}).(decisionScope)
	options.HasActiveWriters = func() bool { return desktopWriters(scope) }
	options.AskPermission = e.lp.RequestToolPermission
	rt, err := app.NewCodingRuntime(options)
	if err != nil {
		return nil, fmt.Errorf("verified coding: %w", err)
	}
	if rt == nil {
		return nil, errors.New("verified coding configuration unavailable")
	}
	rt.Register(e.reg)
	e.lp.SetResolveRole(rt.ResolveRole)
	completion := rt.Completion(func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		review := *e.review
		review.ctx = ctx
		if review.finish() {
			return errors.New("proposed edits require further review")
		}
		return ctx.Err()
	}, nil)
	// Staged edits have yet to reach disk. Do not treat them as a read-only turn.
	digest := completion.WorkspaceDigest
	completion.WorkspaceDigest = func(ctx context.Context) (string, error) {
		if e.review.stager.Table.Len() > 0 {
			return "", errors.New("pending edits")
		}
		return digest(ctx)
	}
	e.lp.SetCompletion(completion)
	return rt, nil
}

func (e *agentLoopEntry) checkCodingPolicy(p settings.CodingPolicies, cfg *settings.Merged) error {
	if e.coding == nil {
		return nil
	}
	old := e.coding.Settings
	if !reflect.DeepEqual(*e.coding.Policies, p) || !reflect.DeepEqual(old.Providers, cfg.Providers) || !reflect.DeepEqual(old.Roles, cfg.Roles) || !reflect.DeepEqual(old.Env, cfg.Env) {
		return errors.New("verified coding policies or providers changed. Start a new chat to use the updated configuration")
	}
	return nil
}

func workspaceOverlap(a, b string) bool {
	left, err := filepath.EvalSymlinks(a)
	if err != nil {
		return true
	}
	right, err := filepath.EvalSymlinks(b)
	if err != nil {
		return true
	}
	return left == right || strings.HasPrefix(left, right+string(filepath.Separator)) || strings.HasPrefix(right, left+string(filepath.Separator))
}
