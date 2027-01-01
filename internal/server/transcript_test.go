package server

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"
)

// jsonlEntry builds one transcript line the way session.Session.Append
// writes it.
func jsonlEntry(t *testing.T, entry map[string]any) string {
	t.Helper()
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal entry: %v", err)
	}
	return string(data)
}

func parseLines(t *testing.T, lines ...string) []transcriptMessage {
	t.Helper()
	joined := strings.Join(lines, "\n") + "\n"
	rows, err := parseTranscriptFile(bufio.NewReader(strings.NewReader(joined)))
	if err != nil {
		t.Fatalf("parseTranscriptFile: %v", err)
	}
	return rows
}

// TestTranscriptParsing covers the contract's transcript shape: ids, roles,
// joined text content, createdAt, toolCalls with correlated output, and the
// visible-history rules (boundary reset, sidechain skip, reminder skip,
// orphan result skip).
func TestTranscriptParsing(t *testing.T) {
	userUUID := "11111111-1111-4111-8111-111111111111"
	assistantUUID := "22222222-2222-4222-8222-222222222222"

	lines := []string{
		// A pre-boundary conversation that must not surface.
		jsonlEntry(t, map[string]any{
			"type": "message", "sessionId": "s", "uuid": "old", "ts": 1000,
			"message": map[string]any{"role": "user", "content": "ancient"},
		}),
		jsonlEntry(t, map[string]any{"type": "compact_boundary", "sessionId": "s", "tailLen": 0}),
		// The live history.
		jsonlEntry(t, map[string]any{
			"type": "message", "sessionId": "s", "uuid": userUUID, "ts": 2000,
			"message": map[string]any{"role": "user", "content": "list the files"},
		}),
		jsonlEntry(t, map[string]any{
			"type": "custom-title", "sessionId": "s", "customTitle": "List files",
		}),
		jsonlEntry(t, map[string]any{
			"type": "message", "sessionId": "s", "uuid": assistantUUID, "ts": 3000,
			"message": map[string]any{
				"role": "assistant",
				"content": []any{
					map[string]any{"type": "text", "text": "Sure."},
					map[string]any{"type": "thinking", "thinking": "hidden"},
					map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "ls"}},
				},
			},
		}),
		jsonlEntry(t, map[string]any{
			"type": "message", "sessionId": "s", "ts": 4000,
			"message": map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{
						"type": "tool_result", "tool_use_id": "t1", "is_error": false,
						"content": "file.txt",
					},
				},
			},
		}),
		jsonlEntry(t, map[string]any{
			"type": "message", "sessionId": "s", "ts": 5000, "isSidechain": true,
			"message": map[string]any{"role": "assistant", "content": "sub-agent chatter"},
		}),
		jsonlEntry(t, map[string]any{
			"type": "message", "sessionId": "s", "ts": 6000,
			"message": map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": "<system-reminder>\nhook output\n</system-reminder>"},
				},
			},
		}),
		jsonlEntry(t, map[string]any{
			"type": "message", "sessionId": "s", "ts": 7000,
			"message": map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "orphan", "content": "nowhere"},
				},
			},
		}),
		jsonlEntry(t, map[string]any{
			"type": "message", "sessionId": "s", "ts": 8000,
			"message": map[string]any{"role": "assistant", "content": "There is one file."},
		}),
	}

	rows := parseLines(t, lines...)
	// Three rows survive: the user prompt, the assistant turn with its tool
	// call, and the final assistant message. The tool_result-only,
	// reminder-only, orphan-result and sidechain rows carry nothing the
	// contract row can show and are dropped.
	if len(rows) != 3 {
		t.Fatalf("rows = %+v, want 3 (user, assistant, final assistant)", rows)
	}

	// Row 0: the user prompt, keyed by its UUID, timestamp derived from ts.
	if rows[0].ID != userUUID {
		t.Errorf("row 0 id = %q, want %q", rows[0].ID, userUUID)
	}
	if rows[0].Role != "user" || rows[0].Content != "list the files" {
		t.Errorf("row 0 = %+v, want user %q", rows[0], "list the files")
	}
	if rows[0].CreatedAt == "" {
		t.Errorf("row 0 createdAt is empty")
	}

	// Row 1: the assistant turn — text content plus a correlated tool call.
	if rows[1].ID != assistantUUID || rows[1].Role != "assistant" {
		t.Errorf("row 1 = %+v, want assistant %q", rows[1], assistantUUID)
	}
	if rows[1].Content != "Sure." {
		t.Errorf("row 1 content = %q, want %q", rows[1].Content, "Sure.")
	}
	if len(rows[1].ToolCalls) != 1 {
		t.Fatalf("row 1 toolCalls = %+v, want one", rows[1].ToolCalls)
	}
	tc := rows[1].ToolCalls[0]
	if tc.ID != "t1" || tc.Name != "Bash" {
		t.Errorf("tool call = %+v, want t1 Bash", tc)
	}
	if string(tc.Input) != `{"command":"ls"}` {
		t.Errorf("tool call input = %s, want the verbatim JSON", tc.Input)
	}
	if tc.Output != "file.txt" || tc.IsError {
		t.Errorf("tool call output/isError = %q/%v, want file.txt/false (correlated from the tool_result)", tc.Output, tc.IsError)
	}

	// Row 2: the bare-string assistant message after the tool round.
	if rows[2].Role != "assistant" || rows[2].Content != "There is one file." {
		t.Errorf("row 2 = %+v, want assistant %q", rows[2], "There is one file.")
	}
	// Positional id fallback when the entry carries no UUID.
	if rows[2].ID == "" {
		t.Errorf("row 2 id is empty, want a positional fallback")
	}
}

// TestTranscriptResetDiscardsHistory covers the session_reset rule: a /clear
// drops everything before it.
func TestTranscriptResetDiscardsHistory(t *testing.T) {
	rows := parseLines(t,
		jsonlEntry(t, map[string]any{"type": "message", "uuid": "u1", "ts": 1, "message": map[string]any{"role": "user", "content": "before"}}),
		jsonlEntry(t, map[string]any{"type": "session_reset"}),
		jsonlEntry(t, map[string]any{"type": "message", "uuid": "u2", "ts": 2, "message": map[string]any{"role": "user", "content": "after"}}),
	)
	if len(rows) != 1 || rows[0].Content != "after" {
		t.Fatalf("rows = %+v, want only the post-reset message", rows)
	}
}

// TestTranscriptContentForms covers the content shapes the parser accepts:
// bare strings, text arrays, tool_result content arrays, and malformed
// lines (skipped, not fatal).
func TestTranscriptContentForms(t *testing.T) {
	rows := parseLines(t,
		"{not json",
		jsonlEntry(t, map[string]any{"type": "message", "ts": 1, "message": map[string]any{"role": "user", "content": "bare string"}}),
		jsonlEntry(t, map[string]any{
			"type": "message", "ts": 2,
			"message": map[string]any{
				"role": "assistant",
				"content": []any{
					map[string]any{"type": "text", "text": "part one"},
					map[string]any{"type": "text", "text": "part two"},
				},
			},
		}),
		jsonlEntry(t, map[string]any{
			"type": "message", "ts": 3,
			"message": map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "t9", "content": []any{
						map[string]any{"type": "text", "text": "res part"},
					}},
				},
			},
		}),
		jsonlEntry(t, map[string]any{"type": "message", "ts": 4, "message": map[string]any{"role": "system", "content": "not renderable"}}),
	)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want 2 (bare string + joined text; the orphan result row drops)", rows)
	}
	if rows[0].Content != "bare string" {
		t.Errorf("row 0 = %+v, want bare string content", rows[0])
	}
	if rows[1].Content != "part one\npart two" {
		t.Errorf("row 1 content = %q, want text blocks joined with newlines", rows[1].Content)
	}
}

// TestTranscriptToolResultCorrelation covers a tool_result whose content is
// an array: the text is extracted onto the matching tool call.
func TestTranscriptToolResultCorrelation(t *testing.T) {
	rows := parseLines(t,
		jsonlEntry(t, map[string]any{
			"type": "message", "ts": 1,
			"message": map[string]any{
				"role": "assistant",
				"content": []any{
					map[string]any{"type": "tool_use", "id": "t9", "name": "Read", "input": map[string]any{"file_path": "/tmp/x"}},
				},
			},
		}),
		jsonlEntry(t, map[string]any{
			"type": "message", "ts": 2,
			"message": map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "t9", "is_error": true, "content": []any{
						map[string]any{"type": "text", "text": "no such file"},
					}},
				},
			},
		}),
	)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want the assistant row only", rows)
	}
	if len(rows[0].ToolCalls) != 1 {
		t.Fatalf("toolCalls = %+v, want one", rows[0].ToolCalls)
	}
	tc := rows[0].ToolCalls[0]
	if tc.Output != "no such file" || !tc.IsError {
		t.Errorf("tool call = %+v, want output %q isError true", tc, "no such file")
	}
}
