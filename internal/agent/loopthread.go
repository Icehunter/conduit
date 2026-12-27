package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"time"

	"github.com/icehunter/conduit/internal/api"
)

// Message threads (message-threads-2026-08-12 beta). The create request stores
// the full conversation on the server under the response id, and each later
// request continues from that id with only the new messages. Conduit's own
// history stays the source of truth: a thread is continued only when the
// history still starts with exactly the messages the thread holds. Everything
// else (a cancelled reply, /rewind, /resume, compaction, a history repair)
// sends the full conversation again, so a wrong guess costs bytes and never
// shows the model a different conversation.
//
// Reference: the message-threads doc bundled in Claude Code 2.1.358.

// threadLifetime is how long the API plans to keep a thread after its last
// stored response. Expiry after it is ordinary.
const threadLifetime = 5 * time.Minute

// maxThreadRecoveries bounds thread repairs per request.
const maxThreadRecoveries = 3

// threadState is a conversation's message-thread state. Only Run touches it,
// and a Loop runs one prompt at a time, so it needs no lock.
type threadState struct {
	// id is the last stored response; empty means the next request creates.
	id string
	// stored and prefixHash identify the messages the thread holds: the first
	// stored messages of the history as sent, the last reply included.
	stored     int
	prefixHash string
	// fingerprint covers the fields a thread fixes at creation.
	fingerprint string
	// createBP counts the create request's system and tools cache breakpoints,
	// which count again on every continue.
	createBP int
	storedAt time.Time

	// resending is set when a thread error forces the full conversation out
	// again; the create that carries it turns it into replayed.
	resending bool
	// replayed means the last stored response came from such a create. Losing
	// the thread again right away means the API cannot store it.
	replayed bool
	// giveUp keeps this conversation stateless.
	giveUp bool
	// unsupported is the client whose platform refused threads.
	unsupported *api.Client
	// inFlight is set while a request that uses the thread has no recorded
	// outcome. A Run that finds it set was preceded by one that was cancelled
	// or failed, and the server may have moved on without us.
	inFlight bool

	stats ThreadStats
}

// ThreadStats counts what a loop's message threads did. A thread that keeps
// failing is slower than none and shows no error, so this is how to tell.
type ThreadStats struct {
	Creates   int // full conversations that started a thread
	Continues int // requests that sent only new messages
	Resends   int // creates forced by a thread error
	// MessageBytes is the JSON size of the messages sent on threaded requests.
	MessageBytes int
}

// ThreadStats returns the loop's counters. Call it between Runs.
func (l *Loop) ThreadStats() ThreadStats { return l.thread.stats }

// threadsActive reports whether this Run's requests may use a thread on client.
// Only the first-party API is known to implement them. A loop limited to one
// request would store a conversation it never continues.
func (l *Loop) threadsActive(client *api.Client) bool {
	return client.FirstPartyAnthropic() && l.cfg.MaxTurns != 1 &&
		!l.thread.giveUp && l.thread.unsupported != client
}

// threadFingerprint hashes the fixed fields a thread pins, as sent: a change to
// one is a 400. System and tools are included because a continue cannot send
// them. The beta set follows from the model and client.
func threadFingerprint(model string, thinking *api.ThinkingConfig, output *api.OutputConfig, system []api.SystemBlock, tools []api.ToolDef) string {
	return hashJSON([]any{model, thinking, output, system, tools})
}

// hashJSON returns a digest of v's JSON, or "" when v cannot be encoded. An
// empty digest never counts as a match.
func hashJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// newMessages returns the messages a continue request would send, or false when
// the thread does not hold exactly the start of msgs.
func (t *threadState) newMessages(msgs []api.Message, fingerprint string) ([]api.Message, bool) {
	if t.id == "" || fingerprint == "" || t.fingerprint != fingerprint || len(msgs) <= t.stored {
		return nil, false
	}
	fresh := msgs[t.stored:]
	for _, m := range fresh {
		if m.Role == "assistant" {
			return nil, false // a reply the thread never stored
		}
	}
	if t.prefixHash == "" || hashJSON(msgs[:t.stored]) != t.prefixHash {
		return nil, false
	}
	return fresh, true
}

// recordThread stores the outcome of a threaded request. msgs is the history as
// this wire sees it, after the reply was handled, and sent is how many of its
// messages the server has besides the reply. A reply that is not in the history
// as it was received (refused, empty, replaced) ends the thread.
func (l *Loop) recordThread(cfg *api.ThreadConfig, fingerprint string, msgs []api.Message, sent int, res streamResult) {
	t := &l.thread
	t.inFlight = false
	if res.MessageID == "" || res.StopReason == "refusal" || len(msgs) <= sent ||
		msgs[sent].Role != "assistant" || !reflect.DeepEqual(msgs[sent].Content, res.Blocks) {
		t.drop()
		return
	}
	t.id = res.MessageID
	t.stored = sent + 1
	t.prefixHash = hashJSON(msgs[:sent+1])
	t.fingerprint = fingerprint
	t.storedAt = l.now()
	t.replayed = cfg.Type == "create" && t.resending
	t.resending = false
}

// countThread updates the counters for a request about to be sent.
func (t *threadState) countThread(cfg *api.ThreadConfig, msgs []api.Message) {
	switch {
	case cfg.Type == "continue":
		t.stats.Continues++
	default:
		t.stats.Creates++
		if t.resending {
			t.stats.Resends++
		}
	}
	if raw, err := json.Marshal(msgs); err == nil {
		t.stats.MessageBytes += len(raw)
	}
}

// drop forgets the thread, so the next request creates one.
func (t *threadState) drop() {
	t.id, t.prefixHash, t.fingerprint, t.stored = "", "", "", 0
	t.inFlight = false
}

// resetThread starts over for a conversation that was replaced or rewritten
// (compaction, a provider rotation). The cache-diagnostics reference goes with
// it: comparing against a request from before would only report the rewrite.
func (l *Loop) resetThread() {
	l.lastMessageID = ""
	l.thread = threadState{unsupported: l.thread.unsupported, stats: l.thread.stats}
}

func (l *Loop) now() time.Time {
	if l.cfg.Now != nil {
		return l.cfg.Now()
	}
	return time.Now()
}

// recoverThread repairs a message-thread error and reports whether to send the
// request again. Every repair moves toward the full conversation, with a new
// thread or without one.
func (l *Loop) recoverThread(client *api.Client, err error, rec *requestRecovery, handler func(LoopEvent)) bool {
	c := api.Classify(err)
	t := &l.thread
	expired := false
	switch c.Reason {
	case api.ReasonThreadNotFound:
		expired = l.now().Sub(t.storedAt) >= threadLifetime
		if t.replayed && !expired {
			t.giveUp = true
		}
	case api.ReasonThreadStale, api.ReasonThreadInFlight, api.ReasonThreadMismatch:
	case api.ReasonThreadUnsupported:
		t.unsupported = client
	default:
		return false
	}
	rec.thread++
	if rec.thread >= maxThreadRecoveries {
		t.giveUp = true
	}
	t.drop()
	t.resending = true
	if !expired {
		handler(retryEvent(c, err, rec.thread, maxThreadRecoveries, 0, false))
	}
	return true
}

// retryWithoutThread handles a 400 on a threaded request that names no cause:
// some thread errors carry no error_code. The request goes out once more
// without a thread, and if that works the conversation stays stateless.
func (l *Loop) retryWithoutThread(err error, rec *requestRecovery, handler func(LoopEvent)) bool {
	var se *api.APIStatusError
	if rec.sentThread == "" || rec.noThread || !errors.As(err, &se) || se.Status != http.StatusBadRequest || se.ErrorCode() != "" {
		return false
	}
	c := api.Classify(err)
	if c.Class != api.ClassInvalidRequest && c.Class != api.ClassToolUseFlow {
		return false
	}
	rec.noThread = true
	handler(retryEvent(c, err, 1, 1, 0, false))
	return true
}
