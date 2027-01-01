package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/permissions"
	"github.com/icehunter/conduit/internal/settings"
	"github.com/icehunter/conduit/internal/team"
)

// Persist only bounded text context. Permissions, pending tool requests and
// live transports must never survive a turn or restart.
type teammateMemo struct {
	Assignment string `json:"assignment"`
	Answer     string `json:"answer,omitempty"`
}
type desktopRoster struct {
	Modes   orchestration           `json:"modes"`
	Members map[string]teammateMemo `json:"members,omitempty"`
}

var teammateName = regexp.MustCompile(`^[\pL\pN_][\pL\pN_. -]{0,63}$`)

const maxTeammates = 32

func (a *sessionActivity) rosterPath() string {
	key := sha256.Sum256([]byte(a.cwd + "\x00" + a.sessionID))
	return filepath.Join(settings.ConduitDir(), "desktop-teams", fmt.Sprintf("%x.json", key))
}

func (a *sessionActivity) loadRoster() {
	f, err := os.Open(a.rosterPath()) //nolint:gosec // fixed directory and hex digest
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return
	}
	var roster desktopRoster
	if json.NewDecoder(f).Decode(&roster) != nil || len(roster.Members) > maxTeammates || checkWorkflowOverrides(roster.Modes.Isolation, roster.Modes.Effort) != nil {
		return
	}
	for name := range roster.Members {
		if !teammateName.MatchString(name) || name == team.ReservedLeadName {
			return
		}
	}
	a.orchestration = roster.Modes
	if roster.Modes.Teams {
		a.teammates = roster.Members
	}
}

func (a *sessionActivity) saveRosterLocked(opts orchestration, members map[string]teammateMemo) error {
	if a.closed {
		return errors.New("closed chat")
	}
	raw, err := json.Marshal(desktopRoster{Modes: opts, Members: members})
	if err != nil {
		return err
	}
	if err = atomicWriteFile(a.rosterPath(), raw, 0600); err != nil {
		return errors.New("could not save desktop team")
	}
	a.orchestration = opts
	a.teammates = members
	return nil
}

func (a *sessionActivity) setModes(opts orchestration) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	members := a.teammates
	if !opts.Teams {
		members = nil
	}
	return a.saveRosterLocked(opts, members)
}

func (a *sessionActivity) teamNamesLocked() []string {
	return slices.Sorted(maps.Keys(a.teammates))
}

func (a *sessionActivity) checkpointTeam(name, answer string, retire bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	memo, ok := a.teammates[name]
	if !ok {
		return nil
	}
	members := maps.Clone(a.teammates)
	if retire {
		delete(members, name)
	} else {
		memo.Answer = activityTail(answer)
		members[name] = memo
	}
	return a.saveRosterLocked(a.orchestration, members)
}

// Wake a parked teammate only when addressed. Never resubmit an old assignment
// automatically, even if Conduit exited during a tool call.
func (a *sessionActivity) startTeammate(lp *agent.Loop, turn *team.Turn, name, prompt string, wake bool) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.orchestration.Teams || a.closed || turn.Context.Err() != nil {
		return "", errors.New("team inactive")
	}
	if !teammateName.MatchString(name) || name == team.ReservedLeadName {
		return "", errors.New("invalid teammate name")
	}
	memo, exists := a.teammates[name]
	if wake {
		if !exists || slices.Contains(turn.Team.Names(), name) {
			return "", nil
		}
		prompt = fmt.Sprintf("Historical context only. Do not repeat previous work. Previous assignment: %q\nLast response: %q\nNew message:\n%s", memo.Assignment, memo.Answer, prompt)
	} else {
		if exists {
			return "", errors.New("teammate already exists, use SendMessage")
		}
		if len(a.teammates) >= maxTeammates {
			return "", errors.New("team is full")
		}
	}
	id, err := lp.SpawnTeammate(turn.Context, name, prompt, agent.SubAgentSpec{Tools: team.TeammateTools, DisableModeTools: true, Mode: permissions.ModeDefault}, turn.Team)
	if err != nil || wake {
		return id, err
	}
	members := maps.Clone(a.teammates)
	if members == nil {
		members = make(map[string]teammateMemo)
	}
	members[name] = teammateMemo{Assignment: activityTail(prompt)}
	if err := a.saveRosterLocked(a.orchestration, members); err != nil {
		_ = turn.Team.Cancel(name)
		return "", err
	}
	return id, nil
}

func (a *sessionActivity) retireParked(turn *team.Turn, name string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.teammates[name]; !ok || slices.Contains(turn.Team.Names(), name) {
		return false, nil
	}
	members := maps.Clone(a.teammates)
	delete(members, name)
	return true, a.saveRosterLocked(a.orchestration, members)
}
