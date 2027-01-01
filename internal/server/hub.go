package server

import (
	"context"
	"strings"
	"sync"

	"github.com/icehunter/conduit/internal/agent"
	"github.com/icehunter/conduit/internal/api"
)

// eventBuffer bounds each SSE queue. Slow consumers can recover dropped
// text deltas from the transcript. Control events must still arrive.
const eventBuffer = 256

// sessionHub tracks live per-session server state: SSE subscribers, pending
// permission requests, and the in-flight run. Sessions that exist only on
// disk are not in the hub until a request touches them.
type sessionHub struct {
	mu     sync.Mutex
	states map[string]*sessionState
}

func newSessionHub() *sessionHub {
	return &sessionHub{states: map[string]*sessionState{}}
}

// sessionState is the live state for one session.
type sessionState struct {
	activity *sessionActivity
	id       string
	cwd      string

	// admission serializes prompt writes, queue transitions, Stop, delete
	// and model changes. Never hold mu while acquiring admission.
	admission   sync.Mutex
	deleting    bool
	runDone     <-chan struct{}
	activeRunID string // current prompt, protected by admission across queue promotions
	queue       []queuedPrompt
	scheduled   *scheduledPrompt
	stopping    bool

	mu        sync.Mutex
	subs      map[chan Event]struct{}
	perms     map[string]*permRequest
	running   bool
	deleted   bool
	cancelRun context.CancelFunc
	// Replay the current stream and pending queue when returning to a running chat.
	progress     *runProgress
	partialID    string
	partial      strings.Builder
	pendingQueue *[]queuedPrompt
}

func newSessionState(id, cwd string) *sessionState {
	activity := newSessionActivity()
	activity.sessionID, activity.cwd = id, cwd
	activity.loadRoster()
	return &sessionState{
		activity: activity,
		id:       id,
		cwd:      cwd,
		subs:     map[chan Event]struct{}{},
		perms:    map[string]*permRequest{},
	}
}

// get returns the live state for id, or nil.
func (h *sessionHub) get(id string) *sessionState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.states[id]
}

// ensure returns the live state for id, creating it when absent.
func (h *sessionHub) ensure(id, cwd string) *sessionState {
	h.mu.Lock()
	defer h.mu.Unlock()
	if st, ok := h.states[id]; ok {
		return st
	}
	st := newSessionState(id, cwd)
	h.states[id] = st
	return st
}

// remove drops the live state for id.
func (h *sessionHub) remove(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if st := h.states[id]; st != nil {
		st.mu.Lock()
		st.deleted = true
		for ch := range st.subs {
			close(ch)
			delete(st.subs, ch)
		}
		st.mu.Unlock()
		delete(h.states, id)
	}
}

// emit fans one event out to every subscriber of the session.
func (h *sessionHub) emit(sessionID string, ev Event) {
	st := h.get(sessionID)
	if st == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.emitLocked(ev)
}

func (st *sessionState) emitLocked(ev Event) {
	switch ev.Type {
	case eventProgress:
		st.progress = ev.Progress
	case EventQueueUpdated:
		st.pendingQueue = ev.Queue
	case EventMessageStart:
		st.partialID = ev.MessageID
		st.partial.Reset()
	case EventMessageDelta:
		if st.partialID != "" && ev.MessageID == st.partialID {
			st.partial.WriteString(ev.Text)
		}
	case EventMessageComplete:
		st.partialID = ""
		st.partial.Reset()
	}
	for ch := range st.subs {
		select {
		case ch <- ev:
		default:
			if ev.Type == EventMessageDelta || ev.Type == eventProgress || ev.Type == EventUsage {
				continue
			}
			// Evict an older event to make room for approvals and completion.
			// Only emitters hold the session lock, so the reader can free
			// space concurrently but no writer can refill the queue.
			select {
			case <-ch:
			default:
			}
			ch <- ev
		}
	}
}

// subscribe registers a new event channel for the session.
func (st *sessionState) subscribe() chan Event {
	st.mu.Lock()
	ch := make(chan Event, eventBuffer+len(st.perms))
	if st.deleted {
		close(ch)
		st.mu.Unlock()
		return ch
	}
	if st.running && st.progress != nil {
		ch <- st.progress.event()
	}
	for _, pending := range st.perms {
		ch <- pending.event
	}
	if st.running && st.pendingQueue != nil && len(*st.pendingQueue) > 0 {
		ch <- Event{Type: EventQueueUpdated, Queue: st.pendingQueue}
	}
	if st.running && st.partialID != "" {
		ch <- Event{Type: EventMessageStart, MessageID: st.partialID, Role: "assistant"}
		if st.partial.Len() > 0 {
			ch <- Event{Type: EventMessageDelta, MessageID: st.partialID, Text: st.partial.String()}
		}
	}
	st.subs[ch] = struct{}{}
	st.mu.Unlock()
	return ch
}

// unsubscribe removes a channel and closes it.
func (st *sessionState) unsubscribe(ch chan Event) {
	st.mu.Lock()
	if _, ok := st.subs[ch]; ok {
		delete(st.subs, ch)
		close(ch)
	}
	st.mu.Unlock()
}

// tryStartRun reserves a session before writing the prompt to the transcript.
func (st *sessionState) tryStartRun(cancel context.CancelFunc) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.running {
		return false
	}
	st.running = true
	st.cancelRun = cancel
	return true
}

// finishRun clears the in-flight run.
func (st *sessionState) finishRun(notify bool) {
	st.mu.Lock()
	st.running = false
	st.activeRunID = ""
	st.progress = nil
	st.pendingQueue = nil
	st.partialID = ""
	st.partial.Reset()
	st.cancelRun()
	st.cancelRun = nil
	if notify {
		st.emitLocked(Event{Type: EventSessionUpdated, ID: st.id, UpdatedAt: nowRFC3339()})
	}
	st.mu.Unlock()
}

// isRunning reports whether a run is in flight.
func (st *sessionState) isRunning() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.running
}

// cancelRun cancels the in-flight run, if any.
func (st *sessionState) cancelRunCtx() {
	st.mu.Lock()
	cancel := st.cancelRun
	st.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// permRequest is one unanswered permission gate prompt. reply is buffered
// (depth 1) so a late HTTP answer never blocks the answering handler.
type permRequest struct {
	ctx   context.Context
	event Event
	reply chan permAnswer
}

// permAnswer is the client's response to a permission request. behavior is
// the contract's "allow"|"deny"; allow mirrors it for the loop callback.
// reason is recorded for the pending-request audit trail — the loop's
// AskPermission signature takes only (allow, alwaysAllow), so it is not
// propagated into the run.
type permAnswer struct {
	answers  []string
	runID    string
	behavior string
	allow    bool
	reason   string
}

// registerPerm records a pending permission request. It reports false when
// the id was already taken (never in practice: ids are UUIDs).
func (st *sessionState) registerPerm(id string, pr *permRequest) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.perms[id]; ok || st.deleted || (pr.ctx != nil && pr.ctx.Err() != nil) {
		return false
	}
	st.perms[id] = pr
	st.emitLocked(pr.event)
	return true
}

// forgetPerm drops a pending request without answering it (the run's
// context was cancelled while waiting).
func (st *sessionState) forgetPerm(id string) {
	st.mu.Lock()
	delete(st.perms, id)
	st.mu.Unlock()
}

// answerPerm delivers an answer to the pending request with id. It reports
// whether the request was pending.
func (st *sessionState) answerPerm(id string, ans permAnswer) bool {
	st.mu.Lock()
	pr, ok := st.perms[id]
	if ok && (pr.ctx != nil && pr.ctx.Err() != nil || !pr.event.Decision.valid(ans)) {
		st.mu.Unlock()
		return false
	}
	if ok {
		delete(st.perms, id)
	}
	st.mu.Unlock()
	if !ok {
		return false
	}
	pr.reply <- ans
	return true
}

// askPermission builds the loop's AskPermission callback for one run: it
// registers a pending request, emits permission.request, and blocks until
// the HTTP endpoint answers or the run's context ends. The run blocks on
// this channel exactly as it does for the TUI's prompt (internal/tui/run.go
// wires the same shape through a Bubble Tea message).
func (s *Server) askPermission(st *sessionState) func(ctx context.Context, toolName, toolInput string) (allow, alwaysAllow bool) {
	return func(ctx context.Context, toolName, toolInput string) (allow, alwaysAllow bool) {
		ans := s.awaitPermission(ctx, st, toolName, toolInput,
			permissionDescription("", toolName))
		// The contract's behavior is allow|deny only; "always allow" is not
		// reachable from the HTTP API, so alwaysAllow is always false.
		return ans.allow, false
	}
}

// askSubAgentPermission builds the callback that answers permission
// decisions bubbled up from a sub-agent. deny maps to SubAgentPermDeny and
// allow to SubAgentPermAllowOnce; SubAgentPermSwitchToAuto is unreachable
// from the HTTP API (the contract offers no "switch to auto" behavior).
func (s *Server) askSubAgentPermission(st *sessionState) func(ctx context.Context, label, toolName, toolInput string) agent.SubAgentPermVerdict {
	return func(ctx context.Context, label, toolName, toolInput string) agent.SubAgentPermVerdict {
		ans := s.awaitPermission(ctx, st, toolName, toolInput,
			permissionDescription(label, toolName))
		if ans.allow {
			return agent.SubAgentPermAllowOnce
		}
		return agent.SubAgentPermDeny
	}
}

// awaitPermission is the shared blocking half of both ask callbacks.
func (s *Server) awaitPermission(ctx context.Context, st *sessionState, toolName, toolInput, description string) permAnswer {
	return s.awaitDecision(ctx, st, toolName, toolInput, description, nil)
}
func (s *Server) awaitDecision(ctx context.Context, st *sessionState, toolName, toolInput, description string, d *desktopDecision) permAnswer {
	requestID := api.NewUUID()
	reply := make(chan permAnswer, 1)
	event := Event{
		Type: EventPermissionRequest, Decision: d,
		RequestID:   requestID,
		ToolName:    toolName,
		Input:       jsonString(toolInput),
		Description: description,
	}
	if !st.registerPerm(requestID, &permRequest{ctx: ctx, event: event, reply: reply}) {
		return permAnswer{behavior: BehaviorDeny}
	}
	select {
	case ans := <-reply:
		s.hub.emit(st.id, Event{
			Type:      EventPermissionResolved,
			RequestID: requestID,
			Behavior:  ans.behavior,
		})
		return ans
	case <-ctx.Done():
		// The run was cancelled while waiting (shutdown, session deleted).
		// The contract emits permission.resolved on "answered or timed
		// out"; a cancelled wait resolves as deny.
		st.forgetPerm(requestID)
		s.hub.emit(st.id, Event{
			Type:      EventPermissionResolved,
			RequestID: requestID,
			Behavior:  BehaviorDeny,
		})
		return permAnswer{behavior: BehaviorDeny}
	}
}

// permissionDescription is the human-readable description carried on a
// permission.request event. label (non-empty for sub-agent requests) names
// the asking sub-agent.
func permissionDescription(label, toolName string) string {
	if label != "" {
		return "sub-agent " + label + " needs your permission to use " + toolName
	}
	return "conduit needs your permission to use " + toolName
}
