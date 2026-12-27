package agent

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/icehunter/conduit/internal/api"
	internalmodel "github.com/icehunter/conduit/internal/model"
)

// toolFreeze is the append-only tool state for one conversation: the tools[]
// array sent on every request, and the model and session it was taken for.
//
// What the model has been told since the freeze is not stored here. It is read
// back from the tool_addition / tool_removal blocks in the history, so a
// compaction, rewind or cancelled request that drops a change message makes
// the next request announce that change again.
type toolFreeze struct {
	model   string
	session string
	tools   []api.ToolDef
	valid   bool
}

// appendOnlyToolsEnabled reports whether this request uses the append-only
// tool form: the Anthropic Messages API on a model that accepts
// mid-conversation role:"system" messages. Every other wire and model gets the
// current tools array and no change blocks.
func (l *Loop) appendOnlyToolsEnabled(rs *runState) bool {
	return rs.client != nil &&
		rs.client.SpeaksAnthropicMessages() &&
		internalmodel.SupportsSystemMessages(rs.model)
}

// freezeTools returns the frozen tools[] for the conversation and the history
// to use with it. The first call for a conversation, model or session freezes
// current and drops older change blocks from msgs: they describe changes to a
// previous array, and a tool_removal naming an undeclared tool is a 400.
func (l *Loop) freezeTools(rs *runState, current []api.ToolDef, msgs []api.Message) ([]api.ToolDef, []api.Message) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := &l.freezeState
	if f.valid && f.model == rs.model && f.session == l.cfg.SessionID {
		return f.tools, msgs
	}
	*f = toolFreeze{model: rs.model, session: l.cfg.SessionID, tools: current, valid: true}
	return f.tools, stripToolChanges(msgs)
}

// ResetToolFreeze drops the freeze so the next request re-freezes from the
// current registry.
func (l *Loop) ResetToolFreeze() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.freezeState = toolFreeze{}
}

// toolChanges returns the role:"system" message that brings the model from the
// tools it knows (frozen, plus the changes recorded in msgs) to current, or nil
// when nothing changed. A changed definition is sent as an addition, which
// replaces the earlier one of that name. A system message must follow a user
// message, so a history ending in anything else defers the change.
func toolChanges(frozen []api.ToolDef, msgs []api.Message, current []api.ToolDef) []api.Message {
	if len(msgs) == 0 || msgs[len(msgs)-1].Role != "user" {
		return nil
	}
	known := make(map[string]api.ToolDef, len(frozen))
	for _, t := range frozen {
		known[t.Name] = t
	}
	for _, m := range msgs {
		for _, b := range m.Content {
			if b.Tool == nil {
				continue
			}
			switch {
			case b.Type == "tool_addition" && b.Tool.Definition != nil:
				known[b.Tool.Definition.Name] = *b.Tool.Definition
			case b.Type == "tool_removal":
				delete(known, b.Tool.Name)
			}
		}
	}

	var content []api.ContentBlock
	for _, t := range current {
		if have, ok := known[t.Name]; !ok || !sameToolDef(have, t) {
			def := t
			def.CacheControl = nil
			content = append(content, api.ContentBlock{
				Type: "tool_addition",
				Tool: &api.ToolBlock{Type: "tool_definition", Definition: &def},
			})
		}
		delete(known, t.Name)
	}
	removed := make([]string, 0, len(known))
	for name := range known {
		removed = append(removed, name)
	}
	slices.SortFunc(removed, strings.Compare)
	for _, name := range removed {
		content = append(content, api.ContentBlock{
			Type: "tool_removal",
			Tool: &api.ToolBlock{Type: "tool_reference", Name: name},
		})
	}
	if len(content) == 0 {
		return nil
	}
	return []api.Message{{Role: "system", Content: content}}
}

// sameToolDef compares two definitions as the model sees them. The cache
// breakpoint sits on whichever tool is last and is not part of a definition.
func sameToolDef(a, b api.ToolDef) bool {
	a.CacheControl, b.CacheControl = nil, nil
	aj, aerr := json.Marshal(a)
	bj, berr := json.Marshal(b)
	return aerr == nil && berr == nil && bytes.Equal(aj, bj)
}

// recordToolChange puts the change message a request carried into the history,
// between the messages that were sent (the first sent of them) and the
// assistant reply that followed. Without a reply nothing is recorded and the
// next request announces the change again.
func recordToolChange(msgs []api.Message, sent int, change []api.Message) []api.Message {
	if len(change) == 0 || sent == 0 || len(msgs) <= sent ||
		msgs[sent].Role != "assistant" || msgs[sent-1].Role != "user" {
		return msgs
	}
	return slices.Insert(slices.Clone(msgs), sent, change...)
}

// stripToolChanges returns msgs without tool_addition / tool_removal blocks,
// for a wire or model that does not accept them. msgs is not modified, and is
// returned as is when it holds none.
func stripToolChanges(msgs []api.Message) []api.Message {
	isChange := func(b api.ContentBlock) bool { return b.Type == "tool_addition" || b.Type == "tool_removal" }
	hasChange := func(m api.Message) bool { return slices.ContainsFunc(m.Content, isChange) }
	if !slices.ContainsFunc(msgs, hasChange) {
		return msgs
	}
	out := make([]api.Message, 0, len(msgs))
	for _, m := range msgs {
		if hasChange(m) {
			m.Content = slices.DeleteFunc(slices.Clone(m.Content), isChange)
			if len(m.Content) == 0 {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}
