package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/coordinator"
	"github.com/icehunter/conduit/internal/settings"
)

// historyToDisplayMessages converts API history back into display messages.
// It keeps tool_use/tool_result pairs together so resumed conversations render
// the same compact tool rows as live conversations.
func historyToDisplayMessages(msgs []api.Message) []Message {
	out := make([]Message, 0, len(msgs))
	toolIndexByID := make(map[string]int)
	for _, apiMsg := range msgs {
		var text strings.Builder
		flushText := func() {
			if text.Len() == 0 {
				return
			}
			content := text.String()
			text.Reset()
			if apiMsg.Role == "user" {
				out = append(out, Message{Role: RoleUser, Content: content})
				return
			}
			content = stripCompanionMarkerGlobal(content)
			if content != "" {
				if apiMsg.ProviderKind == settings.ProviderKindMCP {
					out = append(out, Message{Role: RoleLocal, Content: content, ToolName: apiMsg.Provider})
				} else {
					out = append(out, Message{Role: RoleAssistant, Content: content, AssistantLabel: assistantLabelForProviderMetadata(apiMsg.ProviderKind, apiMsg.Provider, content)})
				}
			}
		}
		appendText := func(s string) {
			if s == "" {
				return
			}
			if text.Len() > 0 {
				text.WriteString("\n")
			}
			text.WriteString(s)
		}

		for _, block := range apiMsg.Content {
			switch block.Type {
			case "text":
				if apiMsg.Role == "user" && isSystemReminderText(block.Text) {
					continue // conduit's own context (hook output, reminders), not the user's words
				}
				if apiMsg.Role == "user" && coordinator.IsTaskNotification(block.Text) {
					// A queued background-job message, shown as it was live.
					flushText()
					out = append(out, Message{Role: RoleSystem, Content: injectedRow(block.Text)})
					continue
				}
				appendText(block.Text)
			case "thinking":
				flushText()
				if t := strings.TrimSpace(block.Thinking); t != "" {
					out = append(out, Message{Role: RoleThinking, Content: t})
				}
			case "tool_use":
				flushText()
				input := ""
				if block.Input != nil {
					if raw, err := json.Marshal(block.Input); err == nil {
						input = string(raw)
					}
				}
				display := Message{Role: RoleTool, ToolName: block.Name, ToolID: block.ID, ToolInput: input, Content: ""}
				toolIndexByID[display.ToolID] = len(out)
				out = append(out, display)
			case "tool_result":
				flushText()
				display := Message{Role: RoleTool, ToolName: "result", ToolID: block.ToolUseID, Content: block.ResultContent, ToolError: block.IsError}
				if idx, ok := toolIndexByID[display.ToolID]; ok {
					out[idx].Content = display.Content
					out[idx].ToolError = display.ToolError
					continue
				}
				out = append(out, display)
			}
		}
		flushText()
	}
	return out
}

// isSystemReminderText reports whether s is a whole <system-reminder> block,
// which conduit appends to user messages (UserPromptSubmit hook context,
// ultracode notices) for the model and the transcript must not show.
func isSystemReminderText(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "<system-reminder>") && strings.HasSuffix(s, "</system-reminder>")
}

// historyToDisplayMessage converts an api.Message back into a display Message.
// ok is false for a user message with nothing to show (only conduit's own
// reminder blocks), which has no row.
func historyToDisplayMessage(msg api.Message) (_ Message, ok bool) {
	var text strings.Builder
	for _, block := range msg.Content {
		switch block.Type {
		case "text":
			if msg.Role == "user" && isSystemReminderText(block.Text) {
				continue
			}
			if block.Text != "" {
				if text.Len() > 0 {
					text.WriteString("\n")
				}
				text.WriteString(block.Text)
			}
		case "tool_use":
			input := ""
			if block.Input != nil {
				if raw, err := json.Marshal(block.Input); err == nil {
					input = string(raw)
				}
			}
			return Message{Role: RoleTool, ToolName: block.Name, ToolID: block.ID, ToolInput: input, Content: ""}, true
		case "tool_result":
			return Message{Role: RoleTool, ToolName: "result", ToolID: block.ToolUseID, Content: block.ResultContent, ToolError: block.IsError}, true
		}
	}
	if msg.Role == "user" {
		if text.Len() == 0 {
			return Message{}, false
		}
		return Message{Role: RoleUser, Content: text.String()}, true
	}
	// Strip companion markers ([Name: ...]) stored from previous sessions.
	content := text.String()
	content = stripCompanionMarkerGlobal(content)
	if msg.ProviderKind == settings.ProviderKindMCP {
		return Message{Role: RoleLocal, Content: content, ToolName: msg.Provider}, true
	}
	return Message{Role: RoleAssistant, Content: content, AssistantLabel: assistantLabelForProviderMetadata(msg.ProviderKind, msg.Provider, content)}, true
}

func assistantLabelForProviderMetadata(kind, provider, content string) string {
	switch kind {
	case settings.ProviderKindOpenAICompatible:
		return "‹ " + openAICompatibleAssistantName(provider)
	case settings.ProviderKindAnthropicAPI, settings.ProviderKindClaudeSubscription:
		return prefixClaude
	default:
		return assistantLabelForLegacyContent(content)
	}
}

func assistantLabelForLegacyContent(content string) string {
	lower := strings.ToLower(content)
	if strings.Contains(lower, "gemini-flash") || strings.Contains(lower, "gemini-pro") || strings.Contains(lower, " gemini ") {
		return "‹ Gemini"
	}
	return ""
}

// exportConversation writes the conversation display messages to a markdown file.
func (m *Model) exportConversation(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, msg := range m.messages {
		switch msg.Role {
		case RoleCouncil:
			// Council debate messages are display-only; skip in export.
			continue
		case RoleUser:
			fmt.Fprintf(f, "**You:** %s\n\n", msg.Content)
		case RoleAssistant:
			fmt.Fprintf(f, "**Claude:** %s\n\n", msg.Content)
		case RoleSystem:
			fmt.Fprintf(f, "> %s\n\n", strings.ReplaceAll(msg.Content, "\n", "\n> "))
		case RoleError:
			fmt.Fprintf(f, "> ⚠ %s\n\n", msg.Content)
		}
	}
	return nil
}

// persistNewMessages appends any messages not yet written to the session file.
// Council debate messages (RoleCouncil) are display-only and never enter
// m.history, so they are not reachable here. The guard below is defensive.
func (m *Model) persistNewMessages(history []api.Message) {
	if m.cfg.Session == nil {
		return
	}
	if m.persistedCount > len(history) {
		m.persistedCount = len(history)
	}
	for i := m.persistedCount; i < len(history); i++ {
		if err := m.cfg.Session.AppendMessage(history[i]); err != nil {
			m.persistedCount = i
			m.messages = append(m.messages, Message{Role: RoleError, Content: "Session not saved. Keep this window open. " + err.Error()})
			return
		}
	}
	m.persistedCount = len(history)
	// Record the model once per change so /resume can switch back to it.
	if key := m.modelName + "@" + m.providerFamily(); m.modelName != "" && key != m.recordedModel && len(history) > 0 {
		_ = m.cfg.Session.SetModel(m.modelName, m.providerFamily()) // best-effort
		m.recordedModel = key
	}
}

// routedThroughProvider reports whether any assistant turn in history ran on a
// non-default provider (local MCP, OpenAI-compatible, ...). Those sessions are
// not model-restored: switching providers rewrites persisted role settings.
func routedThroughProvider(history []api.Message) bool {
	for _, msg := range history {
		if msg.Role == "assistant" && (msg.Provider != "" || msg.ProviderKind != "") {
			return true
		}
	}
	return false
}

// filterCouncilMessages returns a copy of msgs with any RoleCouncil messages
// removed. Council debate messages are display-only and must never be forwarded
// to the Anthropic API or written to the session transcript.
//
//nolint:unused
func filterCouncilMessages(msgs []Message) []Message {
	out := make([]Message, 0, len(msgs))
	for _, msg := range msgs {
		if msg.Role == RoleCouncil {
			continue
		}
		out = append(out, msg)
	}
	return out
}

// findNoAuthMsgIdx returns the index of the "Not logged in" welcome message,
// or -1 if it isn't present (e.g. user was already authenticated at startup).
func (m Model) findNoAuthMsgIdx() int {
	for i, msg := range m.messages {
		if msg.Role == RoleSystem && strings.HasPrefix(msg.Content, "Not logged in") {
			return i
		}
	}
	return -1
}
