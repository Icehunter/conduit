package api

import "strings"

// modelBetaDenylist maps model family prefix → beta header values that
// must NOT be sent to that family. The prefix is matched case-insensitively
// against the start of the model ID (after stripping any "models/" path prefix).
//
// Keep entries in alphabetical order by model prefix for readability.
var modelBetaDenylist = map[string][]string{
	// Current haiku (claude-haiku-5-5, the "--model haiku" target of the
	// 2.1.358 capture): context-1m is rejected outright when sent;
	// fallback-credit was absent from CC's own haiku request.
	// interleaved-thinking used to be denied here too, but the 2.1.358
	// capture shows CC sending it to haiku-5-5 and the API accepting it,
	// so it is no longer suppressed for the current family.
	"claude-haiku": {
		"context-1m-2025-08-07",
		"fallback-credit-2026-06-01",
	},
	// Legacy haiku families: no capture evidence either way, so the
	// historical denies stay and fallback-credit is suppressed too (the
	// safe direction: dropping an optional beta beats a 400).
	"claude-3-haiku": {
		"context-1m-2025-08-07",
		"interleaved-thinking-2025-05-14",
		"fallback-credit-2026-06-01",
	},
	"claude-3-5-haiku": {
		"context-1m-2025-08-07",
		"interleaved-thinking-2025-05-14",
		"fallback-credit-2026-06-01",
	},
}

// filterBetasForModel returns a copy of betas with any entries that are
// denylisted for the given model removed. Safe to call with an empty or
// nil betas slice; always returns a non-nil slice.
//
// In addition to the per-family denylist, context-1m-2025-08-07 is suppressed
// for any model that does NOT carry an explicit "[1m]" suffix. Conduit defaults
// to a 200K context window; sending the 1M-context beta to non-opt-in models
// is misleading and inconsistent with the actual window in use.
func filterBetasForModel(betas []string, model string) []string {
	deny := betaDenylistForModel(model)

	// Gate context-1m beta on explicit opt-in via [1m] suffix.
	wants1M := strings.HasSuffix(strings.ToLower(model), "[1m]")
	if !wants1M {
		if deny == nil {
			deny = make(map[string]bool)
		}
		deny["context-1m-2025-08-07"] = true
	}

	if len(deny) == 0 {
		return betas
	}
	out := make([]string, 0, len(betas))
	for _, b := range betas {
		if !deny[b] {
			out = append(out, b)
		}
	}
	return out
}

// betaDenylistForModel returns a set of beta headers to suppress for model.
func betaDenylistForModel(model string) map[string]bool {
	// Strip any "models/" path prefix that some providers add.
	if i := strings.LastIndex(model, "/"); i >= 0 {
		model = model[i+1:]
	}
	lower := strings.ToLower(model)
	for prefix, denied := range modelBetaDenylist {
		if strings.HasPrefix(lower, prefix) {
			set := make(map[string]bool, len(denied))
			for _, d := range denied {
				set[d] = true
			}
			return set
		}
	}
	return nil
}
