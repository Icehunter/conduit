package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/icehunter/conduit/internal/decisionlog"
	"github.com/icehunter/conduit/internal/rtk"
)

const councilFileLimit = 4 << 20

// CLI transcripts use UTC seconds. Desktop adds fractional seconds to avoid
// collisions when separate sessions finish in the same second.
var councilName = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}(\.\d{9})?Z\.md$`)

func councilClean(text string) string {
	text, _ = rtk.RedactSecrets(text)
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return -1
		}
		return r
	}, text)
}

func councilExcerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	v := []rune(s)
	if len(v) > n {
		return string(v[:n-1]) + "…"
	}
	return s
}

// Match internal/tui/councilpersist.go and internal/decisionlog, including
// the project key. Never descend through a linked project or linked log.
func councilRoot(cwd, kind string, create bool) (*os.Root, error) {
	project := filepath.Dir(decisionlog.Dir(cwd))
	if !filepath.IsAbs(project) {
		return nil, os.ErrInvalid
	}
	dir := filepath.Join(project, kind)
	for _, path := range []string{filepath.Dir(filepath.Dir(project)), filepath.Dir(project), project, dir} {
		if create {
			if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, fmt.Errorf("council: mkdir: %w", err)
			}
		}
		stat, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !stat.IsDir() {
			return nil, os.ErrInvalid
		}
	}
	return os.OpenRoot(dir)
}

func councilWrite(root *os.Root, name string, data []byte, appendLog bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if appendLog {
		stat, err := root.Lstat(name)
		if err == nil && !stat.Mode().IsRegular() {
			return os.ErrInvalid
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	}
	file, err := root.OpenFile(name, flags, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}

type councilRecord struct {
	question, synthesis    string
	rounds                 []string
	input, output, members int
	cost                   float64
}

func (c *councilRecord) save(req RunRequest, now time.Time) error {
	transcripts, err := councilRoot(req.Cwd, "council", true)
	if err != nil {
		return err
	}
	defer func() { _ = transcripts.Close() }()
	ts := now.UTC().Format("2006-01-02T15-04-05.000000000Z")
	name := ts + ".md"
	// Uploads are sent only with consent. Do not duplicate their bodies in the journal.
	prompt, _, _ := strings.Cut(c.question, "\n\n<file_content path=")
	prompt = councilClean(prompt)
	answer := councilClean(c.synthesis)
	var md strings.Builder
	fmt.Fprintf(&md, "# Council Debate — %s\n\n**Question/Task:** %s\n\n---\n\n", ts, prompt)
	for i, round := range c.rounds {
		fmt.Fprintf(&md, "## Round %d\n\n%s\n\n", i+1, councilClean(strings.TrimSpace(round)))
	}
	fmt.Fprintf(&md, "---\n\n## Synthesis\n\n%s\n\n---\n\n**Tokens:** %d in / %d out", answer, c.input, c.output)
	if c.cost > 0 {
		fmt.Fprintf(&md, " · **Cost:** $%.4f", c.cost)
	}
	md.WriteByte('\n')
	if md.Len() > councilFileLimit {
		return errors.New("council transcript exceeds limit")
	}
	if err := councilWrite(transcripts, name, []byte(md.String()), false); err != nil {
		return err
	}
	decisions, err := councilRoot(req.Cwd, "decisions", true)
	if err != nil {
		return err
	}
	defer func() { _ = decisions.Close() }()
	summary, _, _ := strings.Cut(answer, "\n")
	for i, r := range summary {
		if (r == '.' || r == '!' || r == '?') && i+1 < len(summary) && summary[i+1] == ' ' {
			summary = summary[:i+1]
			break
		}
	}
	entry := decisionlog.Entry{
		Timestamp: now.UTC(), SessionID: req.SessionID, Kind: decisionlog.KindChose,
		Scope: councilExcerpt(prompt, 80), Summary: councilExcerpt(summary, 240),
		RelatedCouncil: filepath.Join(transcripts.Name(), name),
		Why:            fmt.Sprintf("Council synthesis from %d members", c.members),
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("council: encode journal: %w", err)
	}
	return councilWrite(decisions, now.UTC().Format("2006-01-02")+".jsonl", append(line, '\n'), true)
}

func readCouncilFile(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > councilFileLimit {
		return nil, os.ErrInvalid
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if int64(len(data)) == limit && limit < councilFileLimit && !utf8.Valid(data) {
		data = bytes.ToValidUTF8(data, nil)
	}
	if err != nil || len(data) > councilFileLimit || !utf8.Valid(data) {
		return nil, os.ErrInvalid
	}
	return data, nil
}

type councilHistoryItem struct {
	Name     string `json:"name"`
	Question string `json:"question"`
	Summary  string `json:"summary,omitempty"`
}

// Only join journal summaries to transcripts in this project's own folder.
// A journal path is never opened or sent to the UI.
func councilSummaries(cwd string) map[string]string {
	out := map[string]string{}
	root, err := councilRoot(cwd, "decisions", false)
	if err != nil {
		return out
	}
	defer func() { _ = root.Close() }()
	files, err := os.ReadDir(root.Name())
	if err != nil {
		return out
	}
	for i := len(files) - 1; i >= 0 && i >= len(files)-100; i-- {
		name := files[i].Name()
		if _, err := time.Parse("2006-01-02.jsonl", name); err != nil {
			continue
		}
		data, err := readCouncilFile(root, name, councilFileLimit+1)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(bytes.NewReader(data))
		for scanner.Scan() {
			var entry decisionlog.Entry
			if json.Unmarshal(scanner.Bytes(), &entry) != nil || filepath.Dir(entry.RelatedCouncil) != filepath.Join(filepath.Dir(root.Name()), "council") {
				continue
			}
			out[filepath.Base(entry.RelatedCouncil)] = councilExcerpt(councilClean(entry.Summary), 240)
		}
	}
	return out
}

func (s *Server) handleCouncilHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	query := r.URL.Query()
	cwd, err := s.projectDir(query.Get("cwd"))
	name := query.Get("name")
	if err != nil || query.Get("cwd") == "" || (name != "" && !councilName.MatchString(name)) {
		writeError(w, 400, "invalid_request", "Choose a project and valid Council transcript.")
		return
	}
	root, err := councilRoot(cwd, "council", false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && name == "" {
			writeJSON(w, 200, []councilHistoryItem{})
			return
		}
		writeError(w, 404, "history", "Council history is unavailable.")
		return
	}
	defer func() { _ = root.Close() }()
	if name != "" {
		data, err := readCouncilFile(root, name, councilFileLimit+1)
		if err != nil {
			writeError(w, 404, "history", "Transcript missing or too large.")
			return
		}
		writeJSON(w, 200, map[string]string{"text": councilClean(string(data))})
		return
	}
	files, err := os.ReadDir(root.Name())
	if err != nil {
		writeError(w, 500, "history", "Could not list Council transcripts.")
		return
	}
	summaries := councilSummaries(cwd)
	rows := []councilHistoryItem{}
	for i := len(files) - 1; i >= 0 && len(rows) < 100; i-- {
		if r.Context().Err() != nil {
			return
		}
		name := files[i].Name()
		if !councilName.MatchString(name) {
			continue
		}
		// The CLI and desktop place the question directly under the heading.
		// Keep list work bounded even for large debates.
		data, err := readCouncilFile(root, name, 2048)
		if err != nil {
			continue
		}
		_, question, ok := strings.Cut(councilClean(string(data)), "**Question/Task:** ")
		if !ok {
			continue
		}
		question, _, _ = strings.Cut(question, "\n")
		rows = append(rows, councilHistoryItem{Name: name, Question: councilExcerpt(question, 160), Summary: summaries[name]})
	}
	writeJSON(w, 200, rows)
}
