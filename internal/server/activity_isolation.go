package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/app"
	"github.com/icehunter/conduit/internal/globalconfig"
	"github.com/icehunter/conduit/internal/model"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/tool"
	"github.com/icehunter/conduit/internal/workflow"
)

func checkWorkflowOverrides(isolation, effort string) error {
	if isolation != "" && isolation != "worktree" {
		return errors.New("workflow isolation must be worktree or empty")
	}
	if _, ok := model.ThinkingBudgets[effort]; effort != "" && !ok {
		return errors.New("unknown workflow effort")
	}
	return nil
}

func (h desktopWorkflowHost) applyEffort(msg *api.MessageRequest, requested string) error {
	if err := checkWorkflowOverrides("", requested); err != nil {
		return err
	}
	level := cmp.Or(h.effort, requested)
	if level == "" || level == "normal" {
		return nil
	}
	if !slices.Contains(desktopProviderEfforts(h.provider), level) {
		return fmt.Errorf("%s does not support %q effort", h.model, level)
	}
	if h.provider.Kind != settings.ProviderKindOpenAICompatible && model.AdaptiveThinkingOnly(h.model) {
		msg.Thinking = &api.ThinkingConfig{Type: "adaptive"}
		msg.OutputConfig = &api.OutputConfig{Effort: level}
	} else {
		budget := max(1024, model.ThinkingBudgets[level])
		msg.Thinking = &api.ThinkingConfig{Type: "enabled", BudgetTokens: budget}
		if h.provider.Kind != settings.ProviderKindOpenAICompatible {
			msg.MaxTokens += budget
		}
	}
	return nil
}

// workflowTree preserves the parent registry's file tools and review stager.
// Shell, delegation and external tools can independently select another root,
// so isolated desktop nodes never inherit them.
type workflowTree struct {
	*workflow.Worktree
	wrote atomic.Bool
}

func isolateWorkflow(ctx context.Context, cwd string, seq int, spec *agent.SubAgentSpec) (*workflowTree, error) {
	root, err := app.RepositoryRoot(ctx, cwd)
	if err != nil {
		return nil, fmt.Errorf("workflow isolation: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(cwd)
	trusted, _ := globalconfig.IsTrusted(cwd)
	if err != nil || resolved != root || !trusted {
		return nil, errors.New("open and trust the Git repository root before isolating workflows")
	}
	// The shared worktree allocator uses the main checkout and its exclude
	// file. Do not let a linked checkout or a symlink redirect those writes.
	info, err := os.Lstat(filepath.Join(root, ".git"))
	if err != nil || !info.IsDir() || !localWorkflowPath(root, ".conduit/worktrees") || !localWorkflowPath(root, ".git/info/exclude") {
		return nil, errors.New("workflow isolation requires the main checkout and local worktree storage")
	}
	wt, err := workflow.NewWorktree(ctx, root, api.NewUUID(), seq)
	if err != nil {
		return nil, fmt.Errorf("create isolated workflow: %w", err)
	}
	tree := &workflowTree{Worktree: wt}
	spec.Cwd = wt.Path
	spec.ScopeTools = tree.scope
	spec.DisableModeTools = true
	spec.SystemPrompt += "\nUse only the available file tools within this worktree. No shell or delegation is available."
	return tree, nil
}

func (w *workflowTree) scope(parent *tool.Registry) *tool.Registry {
	reg := tool.NewRegistry()
	for _, name := range []string{"Read", "Edit", "Write"} {
		if t, ok := parent.Lookup(name); ok {
			reg.Register(workflowFile{Tool: t, tree: w})
		}
	}
	return reg
}

type workflowFile struct {
	tool.Tool
	tree *workflowTree
}

func (f workflowFile) Execute(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var in struct {
		FilePath string `json:"file_path"`
	}
	if json.Unmarshal(raw, &in) != nil || in.FilePath == "" {
		return tool.ErrorResult("missing workflow file path"), nil
	}
	ctx = tool.WithCwd(ctx, f.tree.Path)
	rel, err := filepath.Rel(f.tree.Path, tool.ResolvePath(ctx, in.FilePath))
	if err != nil || !localWorkflowPath(f.tree.Path, rel) || strings.EqualFold(strings.Split(rel, string(filepath.Separator))[0], ".git") {
		return tool.ErrorResult("use a local file inside the isolated worktree"), nil
	}
	result, err := f.Tool.Execute(ctx, raw)
	if err == nil && !result.IsError && f.Name() != "Read" {
		// A staged edit is invisible to git status until reviewed.
		f.tree.wrote.Store(true)
	}
	return result, err
}

func localWorkflowPath(root, rel string) bool {
	if !filepath.IsLocal(rel) || rel == "." {
		return false
	}
	for _, part := range strings.Split(filepath.Clean(rel), string(filepath.Separator)) {
		root = filepath.Join(root, part)
		fi, err := os.Lstat(root)
		if os.IsNotExist(err) {
			return true
		}
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

func (w *workflowTree) finish(ctx context.Context, out *workflow.AgentResult) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if w.wrote.Load() {
		w.Keep(cleanup)
		out.Note = "worktree kept at " + w.Path
		return
	}
	kept, err := w.Finish(cleanup)
	if err != nil {
		out.Err = errors.Join(out.Err, fmt.Errorf("finish worktree: %w", err))
	}
	if kept != "" || err != nil {
		out.Note = "worktree kept at " + w.Path
	}
}
