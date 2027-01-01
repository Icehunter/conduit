package server

import (
	"fmt"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
)

const eventProgress = "run.progress"

// Snapshots exclude model reasoning, raw errors, arguments and hook output.
type runProgress struct {
	Reason      string  `json:"reason,omitempty"`
	Quota       string  `json:"quota,omitempty"`
	RunID       string  `json:"runId"`
	Started     int64   `json:"started"`
	Updated     int64   `json:"updated"`
	Phase       string  `json:"phase"`
	Model       string  `json:"model"`
	Mode        string  `json:"mode"`
	Window      int     `json:"window"`
	Input       int     `json:"input"`
	Output      int     `json:"output"`
	Cost        float64 `json:"cost"`
	Tool        string  `json:"tool,omitempty"`
	RetryAt     int64   `json:"retryAt,omitempty"`
	Attempt     int     `json:"attempt,omitempty"`
	Status      int     `json:"status,omitempty"`
	Warning     string  `json:"warning,omitempty"`
	Notices     int     `json:"notices"`
	Compactions int     `json:"compactions"`
}

func (p runProgress) event() Event {
	return Event{Type: eventProgress, Progress: &p}
}

func (p *runProgress) observe(ev agent.LoopEvent, now time.Time, active map[string]string) bool {
	before := *p
	switch ev.Type {
	case agent.EventNotice:
		p.Notices++
	case agent.EventThinking:
		p.Phase = "Thinking"
	case agent.EventText:
		p.Phase = "Responding"
	case agent.EventToolStart:
		p.Phase = "Preparing"
		p.Tool = ev.ToolName
	case agent.EventToolUse, agent.EventToolResult:
		if ev.Type == agent.EventToolUse {
			active[ev.ToolID] = ev.ToolName
		} else {
			delete(active, ev.ToolID)
		}
		p.Phase = "Running"
		switch len(active) {
		case 0:
			p.Phase = "Waiting for model"
		case 1:
			for _, name := range active {
				p.Tool = name
			}
		default:
			p.Tool = fmt.Sprintf("%d tools", len(active))
		}
	case agent.EventAPIRetry:
		p.Phase = "Retrying"
		p.Attempt = ev.RetryAttempt
		p.Status = ev.RetryStatus
		p.Reason = ev.RetryReason
		p.RetryAt = now.Add(ev.RetryDelay).UnixMilli()
	case agent.EventProviderFailover:
		p.Phase = "Switching provider"
	case agent.EventCompletion:
		switch ev.CompletionStatus {
		case agent.CompletionVerifying:
			p.Phase = "Verifying changes"
		case agent.CompletionRepairing:
			p.Phase = fmt.Sprintf("Repairing changes · %d", ev.CompletionAttempt)
		case agent.CompletionVerified:
			p.Phase = "Changes verified"
		case agent.CompletionFailed:
			p.Phase = "Verification failed"
		case agent.CompletionBlocked:
			p.Phase = "Verification blocked"
		case agent.CompletionCancelled:
			p.Phase = "Verification cancelled"
		default:
			p.Phase = "Verification incomplete"
		}
	case agent.EventTTSR:
		p.Phase = "Restarting after rule"
	case agent.EventCompacted:
		p.Compactions++
		p.Input = 0
		p.Phase = "Context compacted"
	case agent.EventRateLimit:
		p.Warning = ev.RateLimitWarning
		q := ev.RateLimitInfo
		var parts []string
		if q.RequestsLimit > 0 {
			parts = append(parts, fmt.Sprintf("%d/%d requests", q.RequestsRemaining, q.RequestsLimit))
		}
		if q.TokensLimit > 0 {
			parts = append(parts, fmt.Sprintf("%d/%d tokens", q.TokensRemaining, q.TokensLimit))
		}
		if q.InputTokensLimit > 0 {
			parts = append(parts, fmt.Sprintf("%d/%d input tokens", q.InputTokensRemaining, q.InputTokensLimit))
		}
		p.Quota = strings.Join(parts, " · ")
	case agent.EventUsage:
		if n := ev.Usage.PromptInputTokens(); n > 0 {
			p.Input = n
		}
		p.Output += ev.Usage.OutputTokens
		p.Cost += api.CostUSDForModel(p.Model, ev.Usage)
	default:
		return false
	}
	if p.Phase != "Retrying" {
		p.RetryAt = 0
		p.Attempt = 0
		p.Status = 0
		p.Reason = ""
	}
	if p.Phase != "Running" && p.Phase != "Preparing" {
		clear(active)
		p.Tool = ""
	}
	// Keep the waiting timer accurate during long stretches of reasoning.
	if *p == before && (ev.Type != agent.EventThinking || now.UnixMilli()-p.Updated < 5000) {
		return false
	}
	p.Updated = now.UnixMilli()
	return true
}
