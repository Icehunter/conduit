package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/decisionlog"
)

func councilGet(t *testing.T, s *Server, cwd, name string, out any) int {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleCouncilHistory(w, httptest.NewRequest(http.MethodGet, "/api/council/history?"+url.Values{"cwd": {cwd}, "name": {name}}.Encode(), nil))
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("history must not be cached")
	}
	if w.Code == 200 && out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code
}

func TestCouncilHistoryDesktop(t *testing.T) {
	s, _ := newTestServer(t, Options{})
	req := RunRequest{Cwd: s.Cwd(), SessionID: "chat"}
	now := time.Date(2026, 12, 30, 14, 1, 1, 1, time.UTC)
	record := councilRecord{question: "choose\n\n<file_content path=\"file\">\nprivate upload\n</file_content>", rounds: []string{"Member 1: First proposal", "Member 2: AGREE"}, members: 2, synthesis: "Pick proposal B. Another sentence.", input: 100, output: 20, cost: 0.1}
	if err := record.save(req, now); err != nil {
		t.Fatal(err)
	}
	if err := record.save(req, now); err == nil {
		t.Fatal("overwrote matching transcript")
	}
	entries, err := decisionlog.Recent(req.Cwd, 10)
	if err != nil || len(entries) != 1 || entries[0].Summary != "Pick proposal B." || entries[0].SessionID != "chat" || entries[0].Scope != "choose" {
		t.Fatalf("journal: %+v %v", entries, err)
	}
	path := entries[0].RelatedCouncil
	if !filepath.IsAbs(path) {
		t.Fatal("missing journal link")
	}
	legacy := "2026-12-28T12-12-10Z.md"
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), legacy), []byte("# Council Debate\n\n**Question/Task:** legacy\n\npassword=hiddenvalue123ABC\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var rows []councilHistoryItem
	if status := councilGet(t, s, req.Cwd, "", &rows); status != 200 || len(rows) != 2 || rows[0].Summary != "Pick proposal B." || rows[0].Name != filepath.Base(path) || rows[1].Question != "legacy" {
		t.Fatalf("list: %+v status=%d", rows, status)
	}
	var result struct{ Text string }
	if status := councilGet(t, s, req.Cwd, rows[0].Name, &result); status != 200 || !strings.Contains(result.Text, "## Round 2") || !strings.Contains(result.Text, "First proposal") || strings.Contains(result.Text, "private upload") {
		t.Fatalf("read: %d %s", status, result.Text)
	}
	if status := councilGet(t, s, req.Cwd, legacy, &result); status != 200 || strings.Contains(result.Text, "hiddenvalue") {
		t.Fatalf("redaction: %d %s", status, result.Text)
	}
	if status := councilGet(t, s, t.TempDir(), legacy, nil); status != 404 {
		t.Fatalf("cross-project read: %d", status)
	}
	for _, name := range []string{"../" + legacy, "/tmp/" + legacy, "nested/" + legacy, "not-a-transcript.md"} {
		if status := councilGet(t, s, req.Cwd, name, nil); status != 400 {
			t.Fatalf("unexpected path %s: %d", name, status)
		}
	}
}

func TestCouncilHistoryRefusesLinks(t *testing.T) {
	s, _ := newTestServer(t, Options{})
	cwd := s.Cwd()
	root, err := councilRoot(cwd, "council", true)
	if err != nil {
		t.Fatal(err)
	}
	dir := root.Name()
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
	name := "2026-12-28T12-12-10Z.md"
	target := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(target, []byte("**Question/Task:** hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
		t.Skip(err)
	}
	var rows []councilHistoryItem
	if code := councilGet(t, s, cwd, "", &rows); code != 200 || len(rows) != 0 {
		t.Fatal(code, rows)
	}
	if code := councilGet(t, s, cwd, name, nil); code != 404 {
		t.Fatal(code)
	}
	journal := decisionlog.Dir(cwd)
	if err := os.MkdirAll(journal, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := os.Symlink(target, filepath.Join(journal, now.Format("2006-01-02")+".jsonl")); err != nil {
		t.Fatal(err)
	}
	record := councilRecord{question: "A", synthesis: "B"}
	if err := record.save(RunRequest{Cwd: cwd}, now); err == nil {
		t.Fatal("followed journal symlink")
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "**Question/Task:** hidden" {
		t.Fatalf("outside file touched: %s", raw)
	}
}
