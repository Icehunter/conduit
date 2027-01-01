package server

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/session"
	"github.com/icehunter/conduit/internal/settings"
)

func TestHistoryActions(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	id := createSession(t, ts, map[string]string{}, "")
	cwd := srv.Cwd()
	path := sessionPath(cwd, id)
	chat := session.FromFile(path)
	for _, e := range []session.Entry{
		{Type: "message", Message: []byte(`{"role":"user","content":"cleared-private"}`)},
		{Type: session.EntryTypeReset},
		{Type: "session_settings", SessionModel: "fixture", SessionProvider: "openai-compatible", Provider: "test-provider"},
		{Type: "message", Message: []byte(`{"role":"user","content":"Question"}`)},
		{Type: "message", IsSidechain: true, Message: []byte(`{"role":"user","content":"sidechain-private"}`)},
		{Type: "message", Message: []byte(`{"role":"assistant","content":[{"type":"text","text":"Résumé details"},{"type":"thinking","thinking":"reason-private"},{"type":"tool_use","id":"one","name":"Bash","input":{"command":"tool-private"}}]}`)},
	} {
		if err := chat.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	for _, tc := range []struct {
		project, query string
		want           []string
	}{
		{cwd, "RÉSUMÉ", []string{id}},
		{cwd, "private", nil},
		{other, "question", nil},
	} {
		var matches historyMatches
		status, raw := postJSON(t, ts, http.MethodPost, "/api/history/search", historyQuery{Cwd: tc.project, Query: tc.query}, "", &matches)
		if status != 200 || !slices.Equal(matches.IDs, tc.want) || matches.Partial || bytes.Contains(raw, []byte("Question")) {
			t.Fatalf("query %s: %d %s", tc.query, status, raw)
		}
	}

	prefix := "/api/sessions/" + id + "/"
	req := historyQuery{Cwd: cwd}
	for _, op := range []string{"fork", "export"} {
		if code, _ := postJSON(t, ts, http.MethodPost, prefix+op, historyQuery{Cwd: other}, "", nil); code != 404 {
			t.Fatalf("cross-project %s: %d", op, code)
		}
		st := srv.hub.get(id)
		st.tryStartRun(func() {})
		code, _ := postJSON(t, ts, http.MethodPost, prefix+op, req, "", nil)
		st.finishRun(false)
		if code != 409 {
			t.Fatalf("active %s: %d", op, code)
		}
	}
	var export struct{ Path string }
	if code, raw := postJSON(t, ts, http.MethodPost, prefix+"export", req, "", &export); code != 201 {
		t.Fatalf("%d %s", code, raw)
	}
	if filepath.Dir(export.Path) != filepath.Join(settings.ConduitDir(), "exports") {
		t.Fatal(export)
	}
	raw, err := os.ReadFile(export.Path)
	if err != nil || string(raw) != "**You:** Question\n\n**Conduit:** Résumé details\n\n" {
		t.Fatalf("export %q %v", raw, err)
	}
	var fork sessionSummary
	if code, res := postJSON(t, ts, http.MethodPost, prefix+"fork", req, "", &fork); code != 201 || fork.ID == id || fork.Cwd != cwd {
		t.Fatalf("%d %s", code, res)
	}
	cloned := sessionPath(cwd, fork.ID)
	details, err := session.ReadDetails(cloned)
	if err != nil || details.Model != "fixture" || details.Provider != "test-provider" || !strings.HasPrefix(details.Title, "Fork of ") {
		t.Fatalf("%+v %v", details, err)
	}
	msgs, err := session.LoadMessages(cloned)
	if err != nil || len(msgs) != 2 || msgs[0].Content[0].Text != "Question" || msgs[1].Content[0].Text != "Résumé details" {
		t.Fatalf("%+v %v", msgs, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("original changed")
	}
}

func TestHistoryActionsRejectLinks(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	cwd := srv.Cwd()
	id := createSession(t, ts, map[string]string{}, "")
	if err := os.Symlink(sessionPath(cwd, id), sessionPath(cwd, "linked")); err != nil {
		t.Skip(err)
	}
	for _, op := range []string{"export", "fork"} {
		if code, _ := postJSON(t, ts, http.MethodPost, "/api/sessions/linked/"+op, historyQuery{Cwd: cwd}, "", nil); code != 404 {
			t.Fatalf("linked %s: %d", op, code)
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(settings.ConduitDir(), "exports")); err != nil {
		t.Fatal(err)
	}
	if _, err := saveHistoryMarkdown([]transcriptMessage{{Content: "test"}}); err == nil {
		t.Fatal("followed export symlink")
	}
}

func TestDesktopRewindAndSharedMetadata(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	cwd := srv.Cwd()
	id := createSession(t, ts, map[string]string{}, "")
	path := sessionPath(cwd, id)
	sess := session.FromFile(path)
	for _, raw := range []string{
		`{"role":"user","content":"first"}`,
		`{"role":"assistant","content":"first answer"}`,
		`{"role":"user","content":"second"}`,
		`{"role":"assistant","content":[{"type":"tool_use","name":"Read","id":"tool","input":{}}]}`,
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool","content":"output"}]}`,
		`{"role":"user","content":"<system-reminder>test</system-reminder>"}`,
		`{"role":"assistant","content":"second answer"}`,
	} {
		if err := sess.Append(session.Entry{Type: "message", Message: []byte(raw)}); err != nil {
			t.Fatal(err)
		}
	}
	prefix := "/api/sessions/" + id + "/"
	for _, tc := range []struct {
		op, value string
		code      int
	}{
		{"rename", " ", 400}, {"tag", "bad\nvalue", 400}, {"rename", "Renamed", 200}, {"tag", "Important", 200}, {"tag", "clear", 200}, {"tag", "Later", 200},
	} {
		code, data := postJSON(t, ts, http.MethodPost, prefix+tc.op, historyQuery{Cwd: cwd, Value: &tc.value}, "", nil)
		if code != tc.code {
			t.Fatalf("%s: %d %s", tc.op, code, data)
		}
		if tc.op == "tag" && code == 200 {
			tag, err := session.LoadTag(path)
			want := tc.value
			if want == "clear" {
				want = ""
			}
			if err != nil || tag != want {
				t.Fatalf("tag=%q err=%v", tag, err)
			}
		}
	}
	var rows []sessionSummary
	if code, data := postJSON(t, ts, http.MethodGet, "/api/sessions", nil, "", &rows); code != 200 || len(rows) != 1 || rows[0].Tag != "Later" || rows[0].Title != "Renamed" {
		t.Fatalf("list: %d %s", code, data)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ n, code, left int }{{-1, 400, 0}, {0, 400, 0}, {3, 400, 0}, {1, 201, 2}, {2, 201, 0}} {
		var fork sessionSummary
		code, raw := postJSON(t, ts, http.MethodPost, prefix+"rewind", historyQuery{Cwd: cwd, Turns: tc.n}, "", &fork)
		if code != tc.code {
			t.Fatalf("rewind %d: %d %s", tc.n, code, raw)
		}
		if code == 201 {
			msgs, err := session.LoadMessages(sessionPath(cwd, fork.ID))
			if err != nil || len(msgs) != tc.left || fork.ID == id || fork.Title != "Fork of Renamed" {
				t.Fatalf("rewind %d: %+v %v %v", tc.n, fork, msgs, err)
			}
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("rewind modified original")
	}
}
