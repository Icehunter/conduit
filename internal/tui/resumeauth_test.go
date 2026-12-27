package tui

import (
	"errors"
	"testing"

	"github.com/icehunter/conduit/internal/api"
)

func TestResumeBeforeAuthentication(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := New(Config{AuthErr: errors.New("offline"), Resumed: true, ResumedHistory: []api.Message{{Role: "user", Content: []api.ContentBlock{{Type: "text", Text: "saved"}}}}})
	if !m.noAuth || len(m.history) != 1 || m.persistedCount != 1 {
		t.Fatal("login prompt discarded resumed conversation")
	}
}
