package tui

import (
	"slices"
	"testing"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/commands"
	"github.com/icehunter/conduit/internal/session"
)

// TestApplyRewind_ToolChangeMessage verifies a role:"system" tool-change message
// is removed with its turn, in memory and on disk, and is not counted as half
// of a user+assistant pair.
func TestApplyRewind_ToolChangeMessage(t *testing.T) {
	change := api.Message{Role: "system", Content: []api.ContentBlock{{
		Type: "tool_removal", Tool: &api.ToolBlock{Type: "tool_reference", Name: "Late"},
	}}}
	hist := []api.Message{
		tuiText("user", "q1"), tuiText("assistant", "a1"),
		tuiText("user", "q2"), change, tuiText("assistant", "a2"),
	}
	tests := []struct {
		turns string
		want  []string
	}{
		{"1", []string{"user: q1", "assistant: a1"}},
		{"2", nil},
	}
	for _, tt := range tests {
		t.Run(tt.turns, func(t *testing.T) {
			t.Setenv("CONDUIT_CONFIG_DIR", t.TempDir())
			sess, err := session.New(t.TempDir(), "sess-rewind")
			if err != nil {
				t.Fatal(err)
			}
			for _, msg := range hist {
				if err := sess.AppendMessage(msg); err != nil {
					t.Fatal(err)
				}
			}
			m := idleModel()
			m.cfg.Session = sess
			m.history = slices.Clone(hist)

			m, _ = m.applyRewind(commands.Result{Text: tt.turns})
			if got := texts(m.history); !slices.Equal(got, tt.want) {
				t.Errorf("history = %q, want %q", got, tt.want)
			}
			onDisk, err := session.LoadMessages(sess.FilePath)
			if err != nil {
				t.Fatal(err)
			}
			if got := texts(onDisk); !slices.Equal(got, tt.want) {
				t.Errorf("on disk = %q, want %q", got, tt.want)
			}
		})
	}
}
