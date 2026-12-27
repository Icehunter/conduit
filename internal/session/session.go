// Package session implements conversation persistence.
//
// Storage layout follows Claude Code's per-project transcript shape, but
// Conduit owns the files it writes:
//
//	~/.conduit/projects/<sanitized-cwd>/<session-id>.jsonl
//
// Existing Claude Code history is treated as a read-only legacy source for
// --continue and /resume, then imported into Conduit's project store before
// new turns are appended.
package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/settings"
)

const maxSanitizedLength = 200

// Entry is one line in the JSONL transcript file.
type Entry struct {
	Type        string          `json:"type"`
	SessionID   string          `json:"sessionId"`
	Timestamp   int64           `json:"ts,omitempty"`
	UUID        string          `json:"uuid,omitempty"`
	ParentUUID  string          `json:"parentUuid,omitempty"`
	CreatedAt   string          `json:"timestamp,omitempty"`
	IsSidechain bool            `json:"isSidechain,omitempty"`
	Message     json.RawMessage `json:"message,omitempty"`
	Summary     string          `json:"summary,omitempty"`
	// TailLen is set on compact_boundary entries: how many messages after
	// the summary message are verbatim copies of messages already in the
	// file (the rest of the tail is new to it).
	TailLen int    `json:"tailLen,omitempty"`
	Title   string `json:"customTitle,omitempty"`
	// Mode is set on type="session_settings" entries to persist session-level
	// settings (e.g. "coordinator" or "normal") across resume.
	Mode string `json:"mode,omitempty"`
	// SessionModel is set on type="session_settings" entries to record the
	// model in use, so /resume can switch back to it.
	SessionModel string `json:"sessionModel,omitempty"`
	// SessionProvider is the provider family the model ran on ("anthropic",
	// "openai-compatible", "mcp", ...), so a restore never applies a model name
	// to a client of a different family.
	SessionProvider string `json:"sessionProvider,omitempty"`
	// ProviderKind/Provider are conduit-only display metadata for provider
	// routed turns. The embedded API message remains Anthropic-compatible.
	ProviderKind string `json:"providerKind,omitempty"`
	Provider     string `json:"provider,omitempty"`
}

// Session manages the JSONL transcript for one conversation.
//
// Session is safe for concurrent use: Append and all methods that call it are
// protected by an internal mutex. ReplaceHistory and TruncateLines hold the
// same lock for the duration of their atomic file replacement, so they are
// also safe to call concurrently with Append (e.g. from the agent loop and
// an OnSubAgentUsage callback running concurrently).
type Session struct {
	mu           sync.Mutex
	resetPending bool
	bank         string
	ID           string
	ProjectDir   string
	FilePath     string
}

// SessionMeta is a lightweight descriptor for a past session.
type SessionMeta struct {
	ID       string
	FilePath string
	Modified time.Time
	Size     int64
	Lines    int
	Tag      string
	Title    string
}

// ProjectDir returns the Conduit-owned directory where session files for cwd
// are stored. The home parameter is retained for tests and path parity helpers.
func ProjectDir(cwd, home string) string {
	return filepath.Join(home, ".conduit", "projects", sanitizePath(cwd))
}

// ProjectDirInConfig returns the Conduit-owned project directory under configDir.
func ProjectDirInConfig(cwd, configDir string) string {
	return filepath.Join(configDir, "projects", sanitizePath(cwd))
}

// LegacyProjectDirInConfig returns the Claude Code project directory used as a
// read-only fallback/import source.
func LegacyProjectDirInConfig(cwd, configDir string) string {
	return filepath.Join(configDir, "projects", sanitizePath(cwd))
}

// FromFile wraps an existing JSONL file as a Session so new turns can be appended to it.
func FromFile(filePath string) *Session {
	base := filepath.Base(filePath)
	id := strings.TrimSuffix(base, ".jsonl")
	return &Session{
		ID:         id,
		ProjectDir: filepath.Dir(filePath),
		FilePath:   filePath,
	}
}

// ImportForWrite copies sourcePath into Conduit's project store, if necessary,
// and returns a Session pointing at the Conduit-owned destination. Existing
// Conduit files are never overwritten.
func ImportForWrite(cwd, sourcePath string) (*Session, error) {
	sourcePath = filepath.Clean(sourcePath)
	base := filepath.Base(sourcePath)
	if !strings.HasSuffix(base, ".jsonl") {
		return nil, fmt.Errorf("session: resume source must be a .jsonl file: %s", sourcePath)
	}
	sessionID := strings.TrimSuffix(base, ".jsonl")
	destProjectDir := ProjectDirInConfig(cwd, settings.ConduitDir())
	destPath := filepath.Join(destProjectDir, base)
	if Remote() && filepath.Clean(destPath) != sourcePath {
		return nil, fmt.Errorf("rack resume requires a session in this project")
	}
	if filepath.Clean(destPath) == sourcePath {
		return FromFile(destPath), nil
	}
	if err := os.MkdirAll(destProjectDir, 0o700); err != nil {
		return nil, fmt.Errorf("session: mkdir %s: %w", destProjectDir, err)
	}
	if _, err := os.Stat(destPath); err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("session: stat %s: %w", destPath, err)
		}
		data, err := os.ReadFile(sourcePath)
		if err != nil {
			return nil, fmt.Errorf("session: read resume source %s: %w", sourcePath, err)
		}
		if err := os.WriteFile(destPath, data, 0o600); err != nil {
			return nil, fmt.Errorf("session: import resume source to %s: %w", destPath, err)
		}
		if info, err := os.Stat(sourcePath); err == nil {
			_ = os.Chtimes(destPath, info.ModTime(), info.ModTime())
		}
	}
	return &Session{
		ID:         sessionID,
		ProjectDir: destProjectDir,
		FilePath:   destPath,
	}, nil
}

// ImportLegacyProject copies all missing Claude Code sessions for cwd into
// Conduit's project store. Existing Conduit files are never overwritten.
func ImportLegacyProject(cwd string) (int, error) {
	if Remote() {
		return 0, nil
	}
	legacyDir := LegacyProjectDirInConfig(cwd, settings.ClaudeDir())
	entries, err := os.ReadDir(legacyDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("session: read legacy project dir %s: %w", legacyDir, err)
	}
	imported := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		destPath := filepath.Join(ProjectDirInConfig(cwd, settings.ConduitDir()), e.Name())
		if _, statErr := os.Stat(destPath); statErr == nil {
			continue
		} else if !os.IsNotExist(statErr) {
			return imported, fmt.Errorf("session: stat %s: %w", destPath, statErr)
		}
		if _, err := ImportForWrite(cwd, filepath.Join(legacyDir, e.Name())); err != nil {
			return imported, err
		}
		imported++
	}
	return imported, nil
}

// New creates a new session rooted at cwd, using sessionID as the file name.
func New(cwd, sessionID string) (*Session, error) {
	projectDir := ProjectDirInConfig(cwd, settings.ConduitDir())
	if Remote() {
		return FromFile(filepath.Join(projectDir, sessionID+".jsonl")), nil
	}
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		return nil, fmt.Errorf("session: mkdir %s: %w", projectDir, err)
	}
	return &Session{
		ID:         sessionID,
		ProjectDir: projectDir,
		FilePath:   filepath.Join(projectDir, sessionID+".jsonl"),
	}, nil
}

// Append writes one entry to the JSONL file. Safe for concurrent use.
func (s *Session) Append(entry Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.flushResetLocked(); err != nil {
		return err
	}
	return s.appendLocked(entry)
}

func (s *Session) appendLocked(entry Entry) error {
	entry.SessionID = s.ID
	if entry.Timestamp == 0 {
		entry.Timestamp = time.Now().UnixMilli()
	}
	b, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("session: marshal: %w", err)
	}
	if Remote() {
		return s.writeRack("append", append(b, 10), 0)
	}
	f, err := os.OpenFile(s.FilePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("session: open: %w", err)
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "%s\n", b)
	return err
}

// SetMode persists a session-level mode setting (e.g. "coordinator" or "normal").
func (s *Session) SetMode(mode string) error {
	return s.Append(Entry{Type: "session_settings", Mode: mode})
}

// ReadMode scans the session JSONL and returns the most recent mode value
// from a "session_settings" entry. Returns "" if no mode has been set.
func (s *Session) ReadMode() string {
	f, err := openMeta(s.FilePath)
	if err != nil {
		return ""
	}
	defer f.Close()
	mode := ""
	dec := json.NewDecoder(f)
	for {
		var e Entry
		if err := dec.Decode(&e); err != nil {
			break
		}
		if e.Type == "session_settings" && e.Mode != "" {
			mode = e.Mode
		}
	}
	return mode
}

// SetModel persists the model in use, and the provider family it ran on, as a
// "session_settings" entry.
func (s *Session) SetModel(model, provider string) error {
	return s.Append(Entry{Type: "session_settings", SessionModel: model, SessionProvider: provider})
}

// ReadModel returns the most recent model and provider family recorded by
// SetModel, or "" if the session never recorded one.
func (s *Session) ReadModel() (model, provider string) {
	f, err := openMeta(s.FilePath)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for {
		var e Entry
		if err := dec.Decode(&e); err != nil {
			break
		}
		if e.Type == "session_settings" && e.SessionModel != "" {
			model, provider = e.SessionModel, e.SessionProvider
		}
	}
	return model, provider
}

// AppendMessage serializes an api.Message and appends it.
func (s *Session) AppendMessage(msg api.Message) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return s.Append(Entry{
		Type:         "message",
		Message:      raw,
		ProviderKind: msg.ProviderKind,
		Provider:     msg.Provider,
	})
}

// SetTitle persists a human-readable conversation title.
func (s *Session) SetTitle(title string) error {
	return s.Append(Entry{Type: "custom-title", Title: title})
}

// SetSummary persists a compaction summary.
func (s *Session) SetSummary(summary string) error {
	return s.Append(Entry{Type: "summary", Summary: summary})
}

// EntryTypeCompactBoundary marks the point where a compaction replaced the
// live history. The loader discards every record before the last boundary.
const EntryTypeCompactBoundary = "compact_boundary"

// EntryTypeReset marks a /clear: the conversation restarts in the same file.
// The loader discards every record before it; session_search still indexes
// them.
const EntryTypeReset = "session_reset"

// QueueReset orders a clear before any later append without doing file I/O
// in the UI update. Run the returned command even if no new turn arrives.
func (s *Session) QueueReset() func() error {
	s.mu.Lock()
	s.resetPending = true
	s.mu.Unlock()
	return func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.flushResetLocked()
	}
}

func (s *Session) flushResetLocked() error {
	if !s.resetPending {
		return nil
	}
	if err := s.appendLocked(Entry{Type: EntryTypeReset}); err != nil {
		return err
	}
	s.resetPending = false
	return nil
}

// AppendReset records that the conversation was cleared.
func (s *Session) AppendReset() error {
	return s.Append(Entry{Type: EntryTypeReset})
}

// AppendCompaction records a compaction without rewriting the file: a
// summary entry, a compact_boundary marker, then every message of history.
// Older records stay on disk (session_search still indexes them) but the
// loader ignores everything before the last boundary. The whole block is
// written in one append under the session lock, so a crash cannot leave a
// boundary without its messages in the middle of a block. Safe for
// concurrent use.
//
// history is compact.Result.NewHistory (summary message first) and copiedTail is
// how many of its leading tail messages are already in the file. The boundary
// records it so the search indexer skips the summary message and those copies;
// tail messages not yet in the file are indexed from the block.
func (s *Session) AppendCompaction(summary string, history []api.Message, copiedTail int) error {
	ts := time.Now().UnixMilli()
	var sb strings.Builder
	write := func(e Entry) error {
		e.SessionID = s.ID
		e.Timestamp = ts
		b, err := json.Marshal(e)
		if err != nil {
			return fmt.Errorf("session: compaction marshal: %w", err)
		}
		sb.Write(b)
		sb.WriteByte('\n')
		return nil
	}
	if err := write(Entry{Type: "summary", Summary: summary}); err != nil {
		return err
	}
	if err := write(Entry{Type: EntryTypeCompactBoundary, TailLen: copiedTail}); err != nil {
		return err
	}
	for _, msg := range history {
		raw, err := json.Marshal(msg)
		if err != nil {
			return fmt.Errorf("session: compaction marshal message: %w", err)
		}
		if err := write(Entry{Type: "message", Message: raw, ProviderKind: msg.ProviderKind, Provider: msg.Provider}); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.flushResetLocked(); err != nil {
		return err
	}
	if Remote() {
		return s.writeRack("append", []byte(sb.String()), 0)
	}
	f, err := os.OpenFile(s.FilePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("session: compaction open: %w", err)
	}
	if _, err := f.WriteString(sb.String()); err != nil {
		_ = f.Close()
		return fmt.Errorf("session: compaction write: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("session: compaction close: %w", err)
	}
	return nil
}

// Snapshot returns the current message count — used as a rewind point.
// We use the file line count as a proxy. Returns 0 if unavailable.
func (s *Session) Snapshot() int {
	if Remote() {
		return rackLines(s.FilePath)
	}
	data, err := os.ReadFile(s.FilePath)
	if err != nil {
		return 0
	}
	return strings.Count(string(data), "\n")
}

// ReplaceHistory atomically rewrites the session JSONL to contain only the
// provided messages plus a compact summary entry, discarding pre-compact
// messages. Non-message metadata entries (custom-title, session_settings,
// cost, etc.) are preserved so session labels and settings survive compaction.
// Used by manual /compact to keep the on-disk state consistent with memory.
// Safe for concurrent use.
func (s *Session) ReplaceHistory(msgs []api.Message, summary string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.flushResetLocked(); err != nil {
		return err
	}
	// Read existing entries; keep everything that isn't a message or summary
	// (custom-title, session_settings, cost — anything we might want later).
	data, err := readRaw(s.FilePath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("session: compact read %s: %w", s.FilePath, err)
	}
	var metaLines []string
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var e Entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			continue
		}
		if e.Type != "message" && e.Type != "summary" {
			metaLines = append(metaLines, line)
		}
	}

	ts := time.Now().UnixMilli()
	var sb strings.Builder
	for _, l := range metaLines {
		sb.WriteString(l)
		sb.WriteByte('\n')
	}
	for _, msg := range msgs {
		raw, err := json.Marshal(msg)
		if err != nil {
			continue
		}
		entry := Entry{
			SessionID:    s.ID,
			Type:         "message",
			Timestamp:    ts,
			Message:      raw,
			ProviderKind: msg.ProviderKind,
			Provider:     msg.Provider,
		}
		b, err := json.Marshal(entry)
		if err != nil {
			continue
		}
		sb.Write(b)
		sb.WriteByte('\n')
	}
	if summary != "" {
		entry := Entry{SessionID: s.ID, Type: "summary", Timestamp: ts, Summary: summary}
		if b, err := json.Marshal(entry); err == nil {
			sb.Write(b)
			sb.WriteByte('\n')
		}
	}

	if Remote() {
		return s.writeRack("replace", []byte(sb.String()), len(data))
	}
	tmp := s.FilePath + ".tmp"
	if err := os.WriteFile(tmp, []byte(sb.String()), 0o600); err != nil {
		return fmt.Errorf("session: compact write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, s.FilePath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("session: compact rename %s: %w", s.FilePath, err)
	}
	return nil
}

// TruncateLines rewrites the JSONL file keeping only the first n non-empty
// lines, then atomically renames it over the original. This is used by the
// /rewind command to remove turns from the on-disk transcript so /resume
// reflects the rewound state. A no-op if n >= the current line count or if
// the file doesn't exist. Safe for concurrent use.
func (s *Session) TruncateLines(n int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.flushResetLocked(); err != nil {
		return err
	}
	data, err := readRaw(s.FilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("session: truncate read %s: %w", s.FilePath, err)
	}
	lines := strings.Split(string(data), "\n")
	kept := make([]string, 0, n)
	for _, l := range lines {
		if len(kept) >= n {
			break
		}
		if strings.TrimSpace(l) != "" {
			kept = append(kept, l)
		}
	}
	out := strings.Join(kept, "\n")
	if len(out) > 0 {
		out += "\n"
	}
	if Remote() {
		return s.writeRack("replace", []byte(out), len(data))
	}
	tmp := s.FilePath + ".tmp"
	if err := os.WriteFile(tmp, []byte(out), 0o600); err != nil {
		return fmt.Errorf("session: truncate write tmp %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, s.FilePath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("session: truncate rename %s: %w", s.FilePath, err)
	}
	return nil
}
