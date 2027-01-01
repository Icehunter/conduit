package server

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/session"
	"github.com/icehunter/conduit/internal/sessionsearch"
	"github.com/icehunter/conduit/internal/settings"
)

func (s *Server) registerHistoryActions(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/sessions/{id}/delete", s.handleDeleteSession)
	mux.HandleFunc("GET /api/kept-uploads", s.handleUploads)
	mux.HandleFunc("POST /api/kept-uploads/remove", s.handleRemoveUpload)
	mux.HandleFunc("POST /api/history/search", s.handleHistorySearch)
	for _, op := range []string{"fork", "rewind", "rename", "tag", "export"} {
		mux.HandleFunc("POST /api/sessions/{id}/"+op, s.handleHistoryAction)
	}
}

type historyQuery struct {
	Turns int     `json:"turns,omitempty"`
	Value *string `json:"value,omitempty"`
	Cwd   string  `json:"cwd"`
	Query string  `json:"query"`
}

type historyMatches struct {
	IDs     []string `json:"ids"`
	Partial bool     `json:"partial"`
}

// Only search the visible conversation. Raw JSONL includes private tool inputs,
// hidden reasoning, sidechains and turns that the user has already cleared.
func (s *Server) handleHistorySearch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body historyQuery
	if !decodeJSON(w, r, &body) {
		return
	}
	cwd, err := s.projectDir(body.Cwd)
	query := strings.ToLower(strings.TrimSpace(body.Query))
	if err != nil || body.Cwd == "" || query == "" || len(query) > 1024 {
		writeError(w, 400, "invalid_request", "Choose a project and enter a search term.")
		return
	}
	// Let the rack project index narrow the candidates before fetching
	// any raw transcript. Recheck each candidate for visible text below.
	var candidates map[string]bool
	result := historyMatches{IDs: []string{}}
	if session.Remote() {
		dir := session.ProjectDirInConfig(cwd, settings.ConduitDir())
		found, err := (sessionsearch.Rack{Context: r.Context()}).Literal(filepath.Base(dir), query)
		if err != nil {
			writeError(w, 500, "history", "Could not search remote history.")
			return
		}
		candidates = make(map[string]bool, len(found))
		for _, window := range found {
			candidates[window.SessionID] = true
		}
		result.Partial = len(found) >= 200
	}
	metas, err := session.List(cwd)
	if err != nil {
		writeError(w, 500, "history", "Could not list chats.")
		return
	}
	for _, meta := range metas {
		if candidates != nil && !candidates[meta.ID] {
			continue
		}
		if r.Context().Err() != nil {
			return
		}
		if !validSessionID(meta.ID) || !historyReadable(meta.FilePath) {
			result.Partial = true
			continue
		}
		rows, err := readTranscript(meta.FilePath)
		if err != nil {
			result.Partial = true
			continue
		}
		for _, row := range rows {
			if strings.Contains(strings.ToLower(row.Content), query) {
				result.IDs = append(result.IDs, meta.ID)
				break
			}
		}
	}
	writeJSON(w, 200, result)
}

func historyReadable(path string) bool {
	if session.Remote() {
		return true
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func (s *Server) handleHistoryAction(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body historyQuery
	if !decodeJSON(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	cwd, err := s.projectDir(body.Cwd)
	if err != nil || body.Cwd == "" || !validSessionID(id) {
		writeError(w, 400, "invalid_request", "Choose an existing project and chat.")
		return
	}
	project, path, exists, st := s.resolveSession(id)
	if !exists || project != cwd || !historyReadable(path) {
		writeError(w, 404, "not_found", "Chat not found in this project.")
		return
	}
	if st == nil {
		st = s.hub.ensure(id, cwd)
	}
	if !st.admission.TryLock() {
		writeError(w, 409, "conflict", "Chat is busy. Try again shortly.")
		return
	}
	defer st.admission.Unlock()
	if st.cwd != cwd || st != s.hub.get(id) || st.isRunning() {
		writeError(w, 409, "conflict", "Wait for this chat to finish.")
		return
	}
	op := filepath.Base(r.URL.Path)
	if op == "export" {
		rows, err := readTranscript(path)
		if err != nil || len(rows) == 0 {
			writeError(w, 422, "history", "No readable chat messages to export.")
			return
		}
		file, err := saveHistoryMarkdown(rows)
		if err != nil {
			writeError(w, 500, "history", "Could not save Markdown in the Conduit exports folder.")
			return
		}
		writeJSON(w, 201, map[string]string{"path": file})
		return
	}
	if session.Remote() {
		writeError(w, 409, "history", "This action requires local history storage.")
		return
	}
	if op == "tag" || op == "rename" {
		if path != sessionPath(cwd, id) {
			writeError(w, 409, "history", "Fork this read-only chat before updating it.")
			return
		}
		updateHistoryMetadata(w, path, op, body.Value)
		return
	}
	msgs, err := session.LoadMessages(path)
	if err != nil || len(msgs) == 0 {
		writeError(w, 422, "history", "No readable chat messages to fork.")
		return
	}
	if op == "rewind" {
		var ok bool
		msgs, ok = rewindHistory(msgs, body.Turns)
		if !ok {
			writeError(w, 400, "invalid_request", "Choose a positive number up to the saved user turn count.")
			return
		}
	}
	details, err := session.ReadDetails(path)
	if err != nil {
		writeError(w, 500, "history", "Could not read chat settings.")
		return
	}
	fork, err := saveHistoryFork(cwd, msgs, details)
	if err != nil {
		writeError(w, 500, "history", "Could not save fork.")
		return
	}
	s.hub.ensure(fork.ID, cwd)
	writeJSON(w, 201, fork)
}

// Assemble the new transcript off-list. Use the same history filtering as CLI
// resume, preserving model selection but no old approvals, usage or task state.
func saveHistoryFork(cwd string, msgs []api.Message, details session.Details) (sessionSummary, error) {
	var result sessionSummary
	fork, err := session.New(cwd, api.NewUUID())
	if err != nil {
		return result, err
	}
	dest := fork.FilePath
	fork.FilePath = dest + ".building"
	defer os.Remove(fork.FilePath)
	if err := fork.ReplaceHistory(msgs, ""); err != nil {
		return result, err
	}
	title := "Fork of " + details.Title
	if details.Title == "" {
		title = "Forked chat"
	}
	if err := fork.SetTitle(title); err != nil {
		return result, err
	}
	if details.Model != "" {
		if err := fork.Append(session.Entry{Type: "session_settings", SessionModel: details.Model, SessionProvider: details.Family, Provider: details.Provider}); err != nil {
			return result, err
		}
	}
	if err := os.Rename(fork.FilePath, dest); err != nil {
		return result, fmt.Errorf("publish fork: %w", err)
	}
	return sessionSummary{ID: fork.ID, Title: title, Cwd: cwd, UpdatedAt: time.Now().UTC().Format(time.RFC3339), Model: details.Model, Provider: details.Provider}, nil
}

func saveHistoryMarkdown(rows []transcriptMessage) (string, error) {
	dir := filepath.Join(settings.ConduitDir(), "exports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return "", errors.New("invalid export directory")
	}
	var md strings.Builder
	for _, row := range rows {
		if strings.TrimSpace(row.Content) == "" {
			continue
		}
		label := "You"
		if row.Role == "assistant" {
			label = "Conduit"
		}
		fmt.Fprintf(&md, "**%s:** %s\n\n", label, row.Content)
	}
	if md.Len() == 0 {
		return "", errors.New("no text")
	}
	f, err := os.CreateTemp(dir, "chat-*.md")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(md.String())
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("save chat: %w", err)
	}
	return f.Name(), nil
}

// A tool response is normally carried inside a user-role message. It and any
// intervening assistant tool requests belong to the prompt that initiated them.
func rewindHistory(msgs []api.Message, turns int) ([]api.Message, bool) {
	if turns <= 0 {
		return nil, false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != "user" {
			continue
		}
		for _, block := range msgs[i].Content {
			if block.Type != "image" && block.Type != "document" && (block.Type != "text" || strings.TrimSpace(block.Text) == "" || isSystemReminderText(block.Text)) {
				continue
			}
			turns--
			if turns == 0 {
				return session.FilterUnresolvedToolUses(msgs[:i]), true
			}
			break
		}
	}
	return nil, false
}

func updateHistoryMetadata(w http.ResponseWriter, path, op string, raw *string) {
	if raw == nil || strings.IndexFunc(*raw, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) >= 0 || utf8.RuneCountInString(*raw) > 120 {
		writeError(w, 400, "invalid_request", "Use a single line up to 120 characters.")
		return
	}
	value := strings.TrimSpace(*raw)
	sess := session.FromFile(path)
	var err error
	field := "title"
	if op == "tag" {
		field = "tag"
		if value == "clear" {
			value = ""
		}
		err = sess.AppendTag(value)
	} else {
		if value == "" {
			writeError(w, 400, "invalid_request", "Enter a chat name.")
			return
		}
		err = sess.SetTitle(value)
	}
	if err != nil {
		writeError(w, 500, "history", "Could not update the chat.")
		return
	}
	writeJSON(w, 200, map[string]string{field: value, "updatedAt": time.Now().UTC().Format(time.RFC3339)})
}
