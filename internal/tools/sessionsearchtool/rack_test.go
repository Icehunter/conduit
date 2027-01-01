package sessionsearchtool

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/icehunter/conduit/internal/session"
)

// An unavailable service must never trigger local indexing.
func TestRemoteSearchDoesNotOpenSQLite(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CONDUIT_CONFIG_DIR", home)
	dir := filepath.Join(home, ".config", "conduit-rack")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(home, "conduit.json")
	if err := os.WriteFile(config, []byte(`{"sessionStorage":"postgresql"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := session.ConfigureRack(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.WriteFile(config, []byte("{}"), 0600); err != nil {
			t.Error(err)
		}
		if err := session.ConfigureRack(); err != nil {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tl := New()
	for _, query := range []string{"{}", `{"query":"probe"}`, `{"session_id":"sample"}`} {
		res, err := tl.Execute(ctx, []byte(query))
		if err != nil || !res.IsError || !strings.Contains(res.Content[0].Text, "rack search") || tl.db != nil {
			t.Fatalf("expected remote failure without sqlite: %v %+v", err, res)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "session-search.db")); !os.IsNotExist(err) {
		t.Fatal("created a local search index")
	}
}
