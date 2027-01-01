package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/compact"
	"github.com/icehunter/conduit/internal/session"
)

func compactCommand(input string) (string, bool) {
	name, args, _ := strings.Cut(strings.TrimSpace(input), " ")
	return strings.TrimSpace(args), name == "/compact"
}

func manualCompact(ctx context.Context, entry *agentLoopEntry, req RunRequest, instructions string, p runProgress, emit func(Event)) error {
	history, err := session.LoadMessages(entry.path)
	if err != nil {
		return fmt.Errorf("read conversation: %w", err)
	}
	if len(history) == 0 {
		return errors.New("no conversation to compact")
	}
	p.Phase = "Compacting context"
	emit(p.event())
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	lp := entry.lp
	opts := compact.Options{SessionID: req.SessionID, Kind: compact.KindManual, MainWindow: p.Window, RecoveryTools: lp.RecoveryTools()}
	opts.CustomInstructions = lp.RunPreCompact(ctx, compact.KindManual, instructions)
	var result *compact.Result
	if fields := strings.Fields(instructions); len(fields) > 0 && strings.EqualFold(fields[0], "--local") {
		result, err = compact.CompactLocal(history, opts)
	} else {
		client, model := lp.BackgroundTarget()
		opts.Model = model
		result, err = compact.CompactWithOptions(api.WithRetryHandler(ctx, func(e api.RetryEvent) bool { return e.Delay <= 2*time.Minute }), client, history, opts)
	}
	if compact.IsNothingToCompact(err) {
		return errors.New("this chat is still short enough to keep its full context")
	}
	if err != nil {
		return fmt.Errorf("compact: %w", err)
	}
	if ctx.Err() != nil || (req.Alive != nil && !req.Alive()) {
		return context.Canceled
	}
	if len(result.NewHistory) == 0 {
		return errors.New("compaction produced no context")
	}
	if err := entry.sess.AppendCompaction(result.Summary, result.NewHistory, result.TailLen); err != nil {
		return fmt.Errorf("save compacted context: %w", err)
	}
	lp.MarkContextCompacted(compact.KindManual)
	p.observe(agent.LoopEvent{Type: agent.EventCompacted}, time.Now(), nil)
	emit(p.event())
	return nil
}
