package agent

import (
	"strconv"
	"strings"
	"testing"
)

// TestComputeBillingSuffix_MatchesLiveCapture pins the cc_version suffix
// algorithm to the values the real CLI produced for the same prompt in the
// 2.1.266 and 2.1.358 live captures (scripts/wire-check/history/<v>/live-capture.json).
// The version is passed explicitly so a BillingVersion bump doesn't break it;
// re-verify the algorithm against the decoded bundle on each wire sync.
func TestComputeBillingSuffix_MatchesLiveCapture(t *testing.T) {
	const prompt = "say the word hello and nothing else"
	if got := billingSuffixFor(prompt, "2.1.266"); got != "0f4" {
		t.Fatalf("billingSuffixFor(2.1.266) = %q; want %q (live capture for 2.1.266)", got, "0f4")
	}
	if got := billingSuffixFor(prompt, "2.1.358"); got != "f93" {
		t.Fatalf("billingSuffixFor(2.1.358) = %q; want %q (live capture for 2.1.358)", got, "f93")
	}
}

func TestDynamicBillingBlock(t *testing.T) {
	t.Setenv("CLAUDE_GO_BILLING_HEADER", "")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "")
	const prompt = "say the word hello and nothing else"
	const uuid = "964702b8-08db-4077-ba04-bfadc6600035"
	base := "x-anthropic-billing-header: cc_version=" + BillingVersion + "." + computeBillingSuffix(prompt) + "; cc_entrypoint=sdk-cli; cch=" + BillingCch + ";"
	// turnFields renders the four billing fields that follow cc_prompt_id on
	// every request in the 2.1.358 captures.
	turnFields := func(promptIndex, turnIndex int) string {
		return " cc_turn_origin=sdk; cc_prompt_index=" + strconv.Itoa(promptIndex) +
			"; cc_turn_index=" + strconv.Itoa(turnIndex) + "; cc_exact_input=true;"
	}
	tests := []struct {
		name string
		bc   BillingContext
		want string
	}{
		{"first request", BillingContext{PromptIndex: 0, TurnIndex: 1}, base + turnFields(0, 1) + "\n"},
		{"prompt id", BillingContext{PromptID: uuid, PromptIndex: 0, TurnIndex: 1},
			base + " cc_prompt_id=" + uuid + ";" + turnFields(0, 1) + "\n"},
		{"prev req and prompt id, CC order", BillingContext{PromptID: uuid, PrevRequestID: "req_011CesBWTayGqSS3pBGc1vjc", PromptIndex: 0, TurnIndex: 1},
			base + " cc_prev_req=req_011CesBWTayGqSS3pBGc1vjc; cc_prompt_id=" + uuid + ";" + turnFields(0, 1) + "\n"},
		{"subagent first", BillingContext{IsSubAgent: true, PromptID: uuid, PromptIndex: 0, TurnIndex: 1},
			base + " cc_is_subagent=true; cc_prompt_id=" + uuid + ";" + turnFields(0, 1) + "\n"},
		// The two-prompt 2.1.358 capture: a resumed session keeps
		// prompt_index at 0 (process-scoped) while turn_index continues.
		{"resumed session second prompt", BillingContext{PromptID: uuid, PrevRequestID: "req_011CiN48JmF6QvLZmk4c9XNa", PromptIndex: 0, TurnIndex: 2},
			base + " cc_prev_req=req_011CiN48JmF6QvLZmk4c9XNa; cc_prompt_id=" + uuid + ";" + turnFields(0, 2) + "\n"},
		{"malformed ids dropped", BillingContext{PromptID: "not-a-uuid", PrevRequestID: "nope", PromptIndex: 0, TurnIndex: 1}, base + turnFields(0, 1) + "\n"},
		{"prev req too long dropped", BillingContext{PrevRequestID: "req_" + strings.Repeat("a", 37), PromptIndex: 0, TurnIndex: 1}, base + turnFields(0, 1) + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DynamicBillingBlock(prompt, tt.bc)
			if got.Type != "text" || got.Text != tt.want {
				t.Errorf("got  %q\nwant %q", got.Text, tt.want)
			}
		})
	}
}

func TestDynamicBillingBlock_EnvOverride(t *testing.T) {
	t.Setenv("CLAUDE_GO_BILLING_HEADER", "x-anthropic-billing-header: custom;\n")
	got := DynamicBillingBlock("anything", BillingContext{PromptID: "964702b8-08db-4077-ba04-bfadc6600035"})
	if got.Text != "x-anthropic-billing-header: custom;\n" {
		t.Errorf("env override ignored: %q", got.Text)
	}
}
