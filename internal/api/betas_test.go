package api

import (
	"reflect"
	"testing"
)

func TestFilterBetasForModel(t *testing.T) {
	allBetas := []string{
		"claude-code-20250219",
		"oauth-2025-04-20",
		"interleaved-thinking-2025-05-14",
		"context-management-2025-06-27",
		"context-1m-2025-08-07",
		"effort-2025-11-24",
		"fallback-credit-2026-06-01",
	}

	// All betas except context-1m, which is suppressed for non-[1m] models.
	allBetasNo1M := []string{
		"claude-code-20250219",
		"oauth-2025-04-20",
		"interleaved-thinking-2025-05-14",
		"context-management-2025-06-27",
		"effort-2025-11-24",
		"fallback-credit-2026-06-01",
	}

	tests := []struct {
		name  string
		model string
		want  []string
	}{
		{
			// sonnet without [1m] suffix: context-1m beta suppressed.
			name:  "sonnet strips context-1m (no [1m] suffix)",
			model: "claude-sonnet-4-6",
			want:  allBetasNo1M,
		},
		{
			// opus without [1m] suffix: context-1m beta suppressed.
			name:  "opus strips context-1m (no [1m] suffix)",
			model: "claude-opus-4-8",
			want:  allBetasNo1M,
		},
		{
			// sonnet with [1m] suffix: context-1m beta passed through.
			name:  "sonnet[1m] keeps context-1m beta",
			model: "claude-sonnet-4-6[1m]",
			want:  allBetas,
		},
		{
			// opus with [1m] suffix: context-1m beta passed through.
			name:  "opus[1m] keeps context-1m beta",
			model: "claude-opus-4-8[1m]",
			want:  allBetas,
		},
		{
			// Current haiku: strips context-1m and fallback-credit (absent
			// from CC's own haiku request, 2.1.358 capture) but keeps
			// interleaved-thinking (CC sends it to haiku-5-5, API accepts).
			name:  "haiku strips context-1m and fallback-credit",
			model: "claude-haiku-4-5-20251001",
			want: []string{
				"claude-code-20250219",
				"oauth-2025-04-20",
				"interleaved-thinking-2025-05-14",
				"context-management-2025-06-27",
				"effort-2025-11-24",
			},
		},
		{
			name:  "haiku 3.5 also stripped",
			model: "claude-3-5-haiku-20241022",
			want: []string{
				"claude-code-20250219",
				"oauth-2025-04-20",
				"context-management-2025-06-27",
				"effort-2025-11-24",
			},
		},
		{
			name:  "haiku 3 also stripped",
			model: "claude-3-haiku-20240307",
			want: []string{
				"claude-code-20250219",
				"oauth-2025-04-20",
				"context-management-2025-06-27",
				"effort-2025-11-24",
			},
		},
		{
			// Empty model string: no [1m] suffix, so context-1m is suppressed.
			name:  "empty model strips context-1m",
			model: "",
			want:  allBetasNo1M,
		},
		{
			// Unknown non-[1m] model: context-1m suppressed.
			name:  "unknown model strips context-1m",
			model: "some-other-provider/model-v1",
			want:  allBetasNo1M,
		},
		{
			name:  "models/ path prefix stripped before match",
			model: "models/claude-haiku-4-5-20251001",
			want: []string{
				"claude-code-20250219",
				"oauth-2025-04-20",
				"interleaved-thinking-2025-05-14",
				"context-management-2025-06-27",
				"effort-2025-11-24",
			},
		},
		{
			name:  "empty betas slice returns non-nil empty",
			model: "claude-haiku-4-5-20251001",
			want:  []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := allBetas
			if tt.name == "empty betas slice returns non-nil empty" {
				input = []string{}
			}
			got := filterBetasForModel(input, tt.model)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("filterBetasForModel(%v) = %v; want %v", tt.model, got, tt.want)
			}
		})
	}
}

func TestFilterBetasForModel_NilInput(t *testing.T) {
	got := filterBetasForModel(nil, "claude-haiku-4-5-20251001")
	if got == nil {
		t.Errorf("expected non-nil slice, got nil")
	}
}

func TestFilterBetasForModel_HaikuBetasSuppressedInRequest(t *testing.T) {
	// Integration-style: per-family denies from the 2.1.358 live capture.
	// Current haiku (claude-haiku-5-5, the "--model haiku" target) accepts
	// interleaved-thinking but not fallback-credit; legacy families keep the
	// historical denies and also suppress fallback-credit (safe direction).
	cases := []struct {
		model      string
		disallowed []string
	}{
		{"claude-haiku-5-5", []string{"context-1m-2025-08-07", "fallback-credit-2026-06-01"}},
		{"claude-haiku-4-5", []string{"context-1m-2025-08-07", "fallback-credit-2026-06-01"}},
		{"claude-haiku-4-5-20251001", []string{"context-1m-2025-08-07", "fallback-credit-2026-06-01"}},
		{"claude-3-5-haiku-20241022", []string{"context-1m-2025-08-07", "interleaved-thinking-2025-05-14", "fallback-credit-2026-06-01"}},
		{"claude-3-haiku-20240307", []string{"context-1m-2025-08-07", "interleaved-thinking-2025-05-14", "fallback-credit-2026-06-01"}},
	}
	betas := []string{
		"claude-code-20250219",
		"oauth-2025-04-20",
		"interleaved-thinking-2025-05-14",
		"context-1m-2025-08-07",
		"fallback-credit-2026-06-01",
	}
	for _, c := range cases {
		got := filterBetasForModel(betas, c.model)
		for _, bad := range c.disallowed {
			for _, b := range got {
				if b == bad {
					t.Errorf("model %q: beta %q should be suppressed but was passed through", c.model, bad)
				}
			}
		}
	}
	// The capture shows CC sending interleaved-thinking to haiku-5-5; the
	// current family must pass it through.
	got := filterBetasForModel(betas, "claude-haiku-5-5")
	for _, b := range got {
		if b == "interleaved-thinking-2025-05-14" {
			return
		}
	}
	t.Errorf("claude-haiku-5-5: interleaved-thinking should be passed through (2.1.358 capture)")
}
