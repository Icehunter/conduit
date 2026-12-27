package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestToolDef_DeferLoadingOnWire verifies defer_loading serialises only when
// set, and never disturbs the other tool fields.
func TestToolDef_DeferLoadingOnWire(t *testing.T) {
	plain, err := json.Marshal(ToolDef{Name: "Bash", InputSchema: map[string]any{"type": "object"}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(plain), "defer_loading") {
		t.Errorf("plain tool def must omit defer_loading: %s", plain)
	}

	deferred, err := json.Marshal(ToolDef{Name: "LSP", DeferLoading: true})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(deferred), `"defer_loading":true`) {
		t.Errorf("deferred tool def missing defer_loading: %s", deferred)
	}
}

// TestToolChangeBlocksOnWire verifies the tool_addition and tool_removal block
// shapes and that they round-trip through UnmarshalJSON. Assertions are
// structural: encoding/json sorts map keys alphabetically, so exact string
// comparison would be brittle.
func TestToolChangeBlocksOnWire(t *testing.T) {
	t.Run("tool_addition", func(t *testing.T) {
		addition := ContentBlock{
			Type: "tool_addition",
			Tool: &ToolBlock{
				Type:       "tool_definition",
				Definition: &ToolDef{Name: "LateMCP", Description: "d", InputSchema: map[string]any{"type": "object"}, DeferLoading: true},
			},
		}
		raw, err := json.Marshal(addition)
		if err != nil {
			t.Fatalf("marshal addition: %v", err)
		}
		var wire map[string]any
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatalf("re-parse addition %s: %v", raw, err)
		}
		if wire["type"] != "tool_addition" {
			t.Errorf("type = %v, want tool_addition (%s)", wire["type"], raw)
		}
		tool, ok := wire["tool"].(map[string]any)
		if !ok {
			t.Fatalf("tool field missing or wrong shape: %s", raw)
		}
		if tool["type"] != "tool_definition" {
			t.Errorf("tool.type = %v, want tool_definition", tool["type"])
		}
		def, ok := tool["definition"].(map[string]any)
		if !ok {
			t.Fatalf("definition missing: %s", raw)
		}
		if def["name"] != "LateMCP" || def["defer_loading"] != true {
			t.Errorf("definition = %v, want name LateMCP + defer_loading true", def)
		}

		var back ContentBlock
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Fatalf("unmarshal addition: %v", err)
		}
		if back.Tool == nil || back.Tool.Type != "tool_definition" || back.Tool.Definition == nil || back.Tool.Definition.Name != "LateMCP" {
			t.Errorf("addition round-trip = %+v", back)
		}
	})

	t.Run("tool_removal", func(t *testing.T) {
		removal := ContentBlock{
			Type: "tool_removal",
			Tool: &ToolBlock{Type: "tool_reference", Name: "get_weather"},
		}
		raw, err := json.Marshal(removal)
		if err != nil {
			t.Fatalf("marshal removal: %v", err)
		}
		var wire map[string]any
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatalf("re-parse removal %s: %v", raw, err)
		}
		if wire["type"] != "tool_removal" {
			t.Errorf("type = %v, want tool_removal (%s)", wire["type"], raw)
		}
		tool, ok := wire["tool"].(map[string]any)
		if !ok {
			t.Fatalf("tool field missing or wrong shape: %s", raw)
		}
		if tool["type"] != "tool_reference" || tool["name"] != "get_weather" {
			t.Errorf("tool = %v, want tool_reference get_weather", tool)
		}

		if _, ok := tool["definition"]; ok {
			t.Errorf("a tool_reference must not carry a definition: %s", raw)
		}

		var back ContentBlock
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Fatalf("unmarshal removal: %v", err)
		}
		if back.Tool == nil || back.Tool.Type != "tool_reference" || back.Tool.Name != "get_weather" {
			t.Errorf("removal round-trip = %+v", back)
		}
	})
}

// TestSystemMessage_ClearAt verifies a turn-scoped role:"system" message
// serialises with clear_at, and that a persistent system message omits it.
func TestSystemMessage_ClearAt(t *testing.T) {
	scoped := Message{
		Role:    "system",
		Content: []ContentBlock{{Type: "text", Text: "reminder"}},
		ClearAt: "next_user_message",
	}
	raw, err := json.Marshal(scoped)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"role":"system"`) || !strings.Contains(string(raw), `"clear_at":"next_user_message"`) {
		t.Errorf("system message wire = %s", raw)
	}

	persistent := Message{Role: "system", Content: []ContentBlock{{Type: "text", Text: "instruction"}}}
	raw, err = json.Marshal(persistent)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), "clear_at") {
		t.Errorf("persistent system message must omit clear_at: %s", raw)
	}
}
