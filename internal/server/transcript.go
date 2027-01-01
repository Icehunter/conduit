package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/session"
)

// transcriptMessage is the contract's transcript row:
// {id, role, content, createdAt, toolCalls?}. content is the joined text of
// the message's text blocks; toolCalls carries the tool_use blocks in order,
// enriched with the output of their matching tool_result blocks.
type transcriptMessage struct {
	Media     mediaList            `json:"media,omitempty"`
	ID        string               `json:"id"`
	Role      string               `json:"role"`
	Content   string               `json:"content"`
	CreatedAt string               `json:"createdAt"`
	ToolCalls []transcriptToolCall `json:"toolCalls,omitempty"`
}

// transcriptToolCall is one tool invocation in a transcript row. The
// contract fixes only the row shape; output/isError correlate the
// tool_result block back to its tool_use by id.
type transcriptToolCall struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input,omitempty"`
	Output  string          `json:"output,omitempty"`
	IsError bool            `json:"isError,omitempty"`
}

// transcriptEntry is one parsed, loadable transcript entry.
type transcriptEntry struct {
	names []string
	entry session.Entry
	role  string
	raw   json.RawMessage // the message's content field, verbatim
}

// parseTranscriptFile converts a session JSONL transcript into contract
// rows. It mirrors session.parseTranscript's visible-history rules in
// linear form: entries before the last compact_boundary / session_reset are
// discarded, sidechain entries are skipped, and only message-bearing
// entries (type message/user/assistant) become rows. Unlike the agent-side
// loader it does not rebuild UUID parent chains — conduit's own appends are
// strictly linear, and the transcript view is a linear reading of the file.
func parseTranscriptFile(r *bufio.Reader) ([]transcriptMessage, error) {
	var entries []transcriptEntry
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 512<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var entry session.Entry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		switch entry.Type {
		case session.EntryTypeCompactBoundary, session.EntryTypeReset:
			// Everything before the boundary is folded into the summary that
			// precedes it; the live history starts after.
			entries = nil
			continue
		case "summary", "custom-title", "session_settings", "tag", "cost",
			"file_access", "pending_edit_result", "session_meta":
			continue
		}
		if entry.Type != "message" && entry.Type != "user" && entry.Type != "assistant" {
			continue
		}
		if entry.IsSidechain || len(entry.Message) == 0 {
			continue
		}
		var raw struct {
			Names   []string        `json:"desktopMediaNames"`
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(entry.Message, &raw); err != nil {
			continue
		}
		role := raw.Role
		if role == "" && (entry.Type == "user" || entry.Type == "assistant") {
			role = entry.Type
		}
		if role != "user" && role != "assistant" {
			continue
		}
		if len(raw.Content) == 0 {
			continue
		}
		entries = append(entries, transcriptEntry{entry: entry, role: role, raw: raw.Content, names: raw.Names})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("server: scan transcript: %w", err)
	}

	// Build rows. toolCallAt maps a tool_use id to its (row, call) position
	// so a later tool_result block can fill in output and isError. Positions
	// are recorded as len(rows) — the index the in-flight row will hold when
	// appended — and resolved against rows (or the in-flight row itself)
	// below; nothing holds pointers across an append.
	rows := make([]transcriptMessage, 0, len(entries))
	toolCallAt := map[string]struct{ row, call int }{}
	for _, te := range entries {
		row := transcriptMessage{
			Role:      te.role,
			CreatedAt: transcriptCreatedAt(&te.entry),
		}
		var text strings.Builder
		appendText := func(s string) {
			if s == "" {
				return
			}
			if text.Len() > 0 {
				text.WriteString("\n")
			}
			text.WriteString(s)
		}
		// Content is either a bare string or an array of blocks; blocks the
		// contract row cannot represent (thinking) are
		// skipped.
		blocks, err := contentBlocks(te.raw)
		if err != nil {
			return nil, fmt.Errorf("server: parse transcript content: %w", err)
		}
		for _, b := range blocks {
			switch b.kind {
			case "image", "document":
				if row.Role != "user" || b.source == nil || b.source.Type != "base64" || b.source.Data == "" {
					continue
				}
				name := fmt.Sprintf("%s-%d", b.kind, len(row.Media)+1)
				if len(row.Media) < len(te.names) {
					name = te.names[len(row.Media)]
				}
				row.Media = append(row.Media, desktopMedia{Name: name, Data: b.source.Data, MediaType: b.source.MediaType, Size: decodedSize(b.source.Data)})
			case "text":
				// conduit's own context (hook output, system reminders) is
				// not the user's words; the TUI hides it the same way.
				if isSystemReminderText(b.text) {
					continue
				}
				appendText(b.text)
			case "tool_use":
				row.ToolCalls = append(row.ToolCalls, transcriptToolCall{
					ID:    b.toolUseID,
					Name:  b.name,
					Input: b.input,
				})
				if b.toolUseID != "" {
					toolCallAt[b.toolUseID] = struct{ row, call int }{len(rows), len(row.ToolCalls) - 1}
				}
			case "tool_result":
				pos, ok := toolCallAt[b.toolUseID]
				if !ok {
					continue // orphan result; the agent-side loader drops these too
				}
				if pos.row == len(rows) {
					// The tool_use is in this same entry (rare).
					target := &row.ToolCalls[pos.call]
					target.Output = b.text
					target.IsError = b.isError
					continue
				}
				target := &rows[pos.row].ToolCalls[pos.call]
				target.Output = b.text
				target.IsError = b.isError
			}
		}
		row.Content = text.String()
		// Drop rows that carry nothing at all: no text, no tool calls
		// (an all-tool_result user message is represented on its tool row).
		if row.Content == "" && len(row.ToolCalls) == 0 && len(row.Media) == 0 {
			continue
		}
		row.ID = transcriptID(&te.entry, len(rows))
		rows = append(rows, row)
	}
	return rows, nil
}

// transcriptBlock is one parsed content block.
type transcriptBlock struct {
	source    *api.ImageSource
	kind      string
	text      string
	toolUseID string
	name      string
	input     json.RawMessage
	isError   bool
}

// contentBlocks parses a message content field: a bare string or an array
// of blocks.
func contentBlocks(raw json.RawMessage) ([]transcriptBlock, error) {
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if single == "" {
			return nil, nil
		}
		return []transcriptBlock{{kind: "text", text: single}}, nil
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(raw, &raws); err != nil {
		return nil, fmt.Errorf("server: content is neither string nor array: %w", err)
	}
	blocks := make([]transcriptBlock, 0, len(raws))
	for _, rb := range raws {
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(rb, &head); err != nil || head.Type == "" {
			continue
		}
		switch head.Type {
		case "image", "document":
			var b struct {
				Source *api.ImageSource `json:"source"`
			}
			if json.Unmarshal(rb, &b) == nil {
				blocks = append(blocks, transcriptBlock{kind: head.Type, source: b.Source})
			}
		case "text":
			var b struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(rb, &b); err != nil {
				continue
			}
			blocks = append(blocks, transcriptBlock{kind: "text", text: b.Text})
		case "tool_use":
			var b struct {
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			}
			if err := json.Unmarshal(rb, &b); err != nil {
				continue
			}
			blocks = append(blocks, transcriptBlock{kind: "tool_use", toolUseID: b.ID, name: b.Name, input: b.Input})
		case "tool_result":
			var b struct {
				ToolUseID string          `json:"tool_use_id"`
				IsError   bool            `json:"is_error"`
				Content   json.RawMessage `json:"content"`
			}
			if err := json.Unmarshal(rb, &b); err != nil {
				continue
			}
			text := toolResultText(b.Content)
			blocks = append(blocks, transcriptBlock{kind: "tool_result", toolUseID: b.ToolUseID, text: text, isError: b.IsError})
		default:
			// thinking, server-managed result blocks: the
			// contract row has no slot for them.
			continue
		}
	}
	return blocks, nil
}

// toolResultText extracts the text of a tool_result content field: a bare
// string, or a content array whose text blocks are joined. Content that
// matches neither shape is surfaced verbatim.
func toolResultText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return single
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		// Some tool results serialize as objects; surface them verbatim.
		return string(raw)
	}
	var sb strings.Builder
	for _, p := range parts {
		if p.Type != "text" || p.Text == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(p.Text)
	}
	return sb.String()
}

// transcriptID is the row id: the entry UUID when the transcript carries
// one (Claude Code legacy entries and the server's own user messages do),
// otherwise a positional fallback stable for the file's current state.
func transcriptID(entry *session.Entry, position int) string {
	if entry.UUID != "" {
		return entry.UUID
	}
	return fmt.Sprintf("msg-%d", position)
}

// transcriptCreatedAt is the row timestamp: the entry's RFC3339 string when
// set, otherwise its millisecond epoch, otherwise empty.
func transcriptCreatedAt(entry *session.Entry) string {
	if entry.CreatedAt != "" {
		return entry.CreatedAt
	}
	if entry.Timestamp > 0 {
		return time.UnixMilli(entry.Timestamp).UTC().Format(time.RFC3339)
	}
	return ""
}

// isSystemReminderText reports whether s is a whole <system-reminder>
// block — conduit's own context (hook output, reminders), not the user's
// words. Mirrors the TUI's rule of the same name.
func isSystemReminderText(s string) bool {
	t := strings.TrimSpace(s)
	return strings.HasPrefix(t, "<system-reminder>") && strings.HasSuffix(t, "</system-reminder>")
}
