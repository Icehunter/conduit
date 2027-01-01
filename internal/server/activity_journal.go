package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/workflow"
)

// Keep private prompts outside the checkout. Clients never supply paths.
type workflowInput struct {
	Name, Script             string
	Args                     json.RawMessage
	ModelRun                 bool
	ProviderTarget           string
	Model, Isolation, Effort string
}

// A model ID alone is not a destination. Keep only a digest of the routing
// selectors in run.json. Credential is a keychain alias. Never read its value.
// An endpoint ID can survive a change of URL, so include both.
func workflowProviderTarget(p settings.ActiveProviderSettings) string {
	if p.Kind == "" {
		return "" // Implicit login with no stable account identity.
	}
	data, err := json.Marshal([]string{p.Kind, p.EndpointID, p.BaseURL, p.Account, p.Credential, p.Server})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

type workflowRecord struct {
	Input workflowInput
	Row   activityRow
}

var workflowID = regexp.MustCompile("^wf-[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
var errNoJournal = errors.New("workflow journal unavailable in this chat")

func journalDir(cwd, id string) string {
	return filepath.Join(settings.ConduitDir(), "desktop-workflows", fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Clean(cwd)+"\x00"+id))))
}
func removeDesktopJournals(cwd, id string) error {
	if err := os.RemoveAll(journalDir(cwd, id)); err != nil {
		return fmt.Errorf("delete workflow journals: %w", err)
	}
	return nil
}
func (a *sessionActivity) readWorkflow(id string) (workflowRecord, error) {
	var rec workflowRecord
	if !workflowID.MatchString(id) || a.sessionID == "" {
		return rec, errNoJournal
	}
	dir := filepath.Join(journalDir(a.cwd, a.sessionID), id)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return rec, errNoJournal
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return rec, errNoJournal
	}
	defer func() { _ = root.Close() }() // read-only directory handle
	data, err := root.ReadFile("run.json")
	if err != nil || json.Unmarshal(data, &rec) != nil || rec.Row.ID != id {
		return rec, errNoJournal
	}
	return rec, nil
}

func (a *sessionActivity) resumeInput(id string, model bool) (workflowInput, error) {
	rec, err := a.readWorkflow(id)
	if err != nil || rec.Input.ModelRun != model {
		return workflowInput{}, errNoJournal
	}
	return rec.Input, nil
}

// Load only once per chat. Interrupted runs retain every flushed result.
func (a *sessionActivity) loadWorkflowsLocked() {
	if a.recentWorkflows != nil {
		return
	}
	a.recentWorkflows = []activityRow{}
	if a.sessionID == "" {
		return
	}
	entries, err := os.ReadDir(journalDir(a.cwd, a.sessionID))
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		rec, err := a.readWorkflow(e.Name())
		if err != nil {
			continue
		}
		if rec.Input.ProviderTarget == "" {
			// Older runs are still readable, but their destination is unknown.
			rec.Row.Replayable, rec.Row.ModelReplay = false, false
		}
		a.recentWorkflows = append(a.recentWorkflows, rec.Row)
	}
	sort.Slice(a.recentWorkflows, func(i, j int) bool { return a.recentWorkflows[i].Started > a.recentWorkflows[j].Started })
	a.recentWorkflows = a.recentWorkflows[:min(8, len(a.recentWorkflows))]
}

func (rec workflowRecord) save(dir string) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode workflow: %w", err)
	}
	tmp := filepath.Join(dir, "run.tmp")
	if err = os.WriteFile(tmp, data, 0600); err == nil {
		err = os.Rename(tmp, filepath.Join(dir, "run.json"))
	}
	if err != nil {
		return errors.New("could not persist workflow")
	}
	return nil
}

func (a *sessionActivity) beginWorkflow(run *workflow.Run, cancel context.CancelFunc, in workflowInput, resume string) (*workflow.Journal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.activeWorkflow != nil {
		return nil, errors.New("chat closed or workflow already running")
	}
	a.loadWorkflowsLocked()
	var journal *workflow.Journal
	if a.sessionID != "" {
		root := journalDir(a.cwd, a.sessionID)
		dir := filepath.Join(root, run.ID)
		var priorPath string
		if resume != "" {
			prior, err := a.resumeInput(resume, in.ModelRun)
			if err != nil {
				return nil, err
			}
			if prior.ProviderTarget == "" {
				return nil, errors.New("the original provider is unknown. Start a new workflow")
			}
			if prior.ProviderTarget != in.ProviderTarget {
				return nil, errors.New("restore the original provider and account to replay this workflow")
			}
			if prior.Model != in.Model || prior.Isolation != in.Isolation || prior.Effort != in.Effort {
				return nil, errors.New("restore the original model, isolation and effort to replay this workflow")
			}
			priorPath = filepath.Join(root, resume, "journal.jsonl")
			if info, err := os.Lstat(priorPath); err != nil || !info.Mode().IsRegular() {
				return nil, errNoJournal
			}
		}
		var err error
		journal, err = workflow.OpenJournal(dir, run.ID)
		if err != nil {
			return nil, errors.New("could not create workflow journal")
		}
		rec := workflowRecord{Input: in, Row: activityRow{ID: run.ID, Title: run.Name, Started: run.StartedAt.UnixMilli(), Status: "failed", Detail: "Interrupted", Replayable: !in.ModelRun && in.ProviderTarget != "", ModelReplay: in.ModelRun && in.ProviderTarget != ""}}
		if resume != "" {
			err = journal.LoadPrior(priorPath, resume)
		}
		if err == nil {
			err = rec.save(dir)
		}
		if err != nil {
			journal.Final(nil, "Journal unavailable")
			return nil, errNoJournal
		}
		a.workflowRecord = rec
	} else if resume != "" {
		return nil, errNoJournal
	}
	a.activeWorkflow = run
	a.cancelWorkflow = cancel
	a.workflows.Add(run)
	return journal, nil
}

func (a *sessionActivity) endWorkflow() {
	a.mu.Lock()
	defer a.mu.Unlock()
	row := workflowRow(a.activeWorkflow.Snapshot())
	rec := a.workflowRecord
	if rec.Row.ID != "" && !a.closed {
		row.Replayable, row.ModelReplay = rec.Row.Replayable, rec.Row.ModelReplay
		rec.Row = row
		if err := rec.save(filepath.Join(journalDir(a.cwd, a.sessionID), row.ID)); err != nil {
			row.Detail += " · Could not save final status"
		}
	}
	a.recentWorkflows = append([]activityRow{row}, a.recentWorkflows[:min(7, len(a.recentWorkflows))]...)
	a.workflowRecord = workflowRecord{}
	a.activeWorkflow = nil
	a.cancelWorkflow = nil
}
