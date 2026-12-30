package wsagent

import (
	"context"
	"fmt"
	"sync/atomic"
)

// PlaybookBoardExplorerMarker narrows a playbook child to the board-explorer
// surface that whiteboard.explore launches: exactly BoardExplorerWSTools as
// its ws tools, and the harness's native shell and file tools removed at
// launch wherever the CLI can remove them (claude --disallowedTools, codex
// features.shell_tool=false), independent of the parent's cutover holder.
// The marker only narrows: the board authority itself is the MCP server's
// key-directory marker, which a system prompt cannot forge. Older runners
// ignore the comment (T0).
const PlaybookBoardExplorerMarker = "<!-- ws:playbook board-explorer=true -->"

// BoardExplorerWSTools is a board explorer's whole ws tool surface.
var BoardExplorerWSTools = []string{"whiteboard.query", "whiteboard.read_referenced"}

// Owned-turn states. A turn starts waiting (or async when its caller asked
// for no wait); exactly one transition out of waiting ever happens.
const (
	ownedWaiting int32 = iota
	// ownedInline: turn completion handed the result to the waiter (Done);
	// no child mail reaches the parent.
	ownedInline
	// ownedAsync: the waiter detached first; the completed turn mails the
	// parent through Options.ChildMail like any child's.
	ownedAsync
	// ownedCancelled: the waiter gave up. Suppress the turn's report.
	ownedCancelled
)

// OwnedTurn routes one child result to Done or the parent's mailbox.
// NewOwnedTurn closes the child after delivery or cancellation.
// NewPersistentTurn leaves the conversation available for another call.
type OwnedTurn struct {
	state      atomic.Int32
	done       chan TurnResult
	cancel     atomic.Pointer[func()]
	persistent *persistentTurn
}

// boardInterruptLevelSoft interrupts the active predecessor turn
// and underlying runner. boardInterruptLevelForce additionally
// stops a still-unsettled predecessor process.
const (
	boardInterruptLevelSoft uint32 = iota + 1
	boardInterruptLevelForce
)

// boardInterruptAction is the bound loop action; level is the
// claimed dispatch level, not a re-read of the sticky level.
type boardInterruptAction func(level uint32)

// persistentTurn belongs to the conversation loop. Keep the prepared result
// and delivery progress across checkpoint retries without touching Record.
type persistentTurn struct {
	context             context.Context
	cancelContext       context.CancelFunc
	pending             *pendingRotation
	admissionPageInputs *uint64
	bound               atomic.Bool
	request             string
	warning             *BoardSidecarWarning
	asJSON              bool
	interruption        func() string
	resolve             func(func(string) (string, error)) error
	recoverKey          func(Record) error
	validate            func(string) error
	exhausted           *Record
	// prompt is the literal owned dispatch kept in memory until delivery or
	// withdrawal. The inbox holds only an inert notice, so raw intent bodies
	// never enter composer parsing or survive for replay.
	prompt    string
	inputName string
	inputMark uint64
	// Board-sidecar interrupt dispatch (InterruptBoardSidecar): level
	// is sticky and monotonic (1 soft, 2 force) so a request made
	// before the turn binds fires on bind, and a later force call
	// escalates exactly once. sent claims each level before the
	// stored loop action runs with that level, so a queued soft
	// action never borrows the force level and repeated calls never
	// accumulate loop actions. The loop action revalidates the
	// owner before acting.
	boardInterruptLevel atomic.Uint32
	boardInterruptSent  atomic.Uint32
	boardInterruptFn    atomic.Pointer[boardInterruptAction]
	prepare             func(TurnResult) TurnResult
	settled             func()
	result              *TurnResult
	admitted            bool
	checkpointKey       string
}

// NewOwnedTurn returns a waiting turn, or one already detached when async.
func NewOwnedTurn(async bool) *OwnedTurn {
	t := &OwnedTurn{done: make(chan TurnResult, 1)}
	if async {
		t.state.Store(ownedAsync)
	}
	return t
}

// NewPersistentTurn owns one call on a reusable child. prepare may replace
// the report text. The runner owns identity, status, error and send coverage.
// Both callbacks run on the child loop and must not wait on that loop.
func NewPersistentTurn(async bool, prepare func(TurnResult) TurnResult, settled func()) *OwnedTurn {
	t := NewOwnedTurn(async)
	ctx, cancel := context.WithCancel(context.Background())
	t.persistent = &persistentTurn{context: ctx, cancelContext: cancel, prepare: prepare, settled: settled}
	return t
}

// ConfigureBoardSidecar attaches the daemon's route and binding checks before
// admission. interruption supplies the keyed failure report for a restart
// before the first update, once the dispatcher knows the child address.
func (t *OwnedTurn) ConfigureBoardSidecar(request string, asJSON bool, interruption func() string, warning *BoardSidecarWarning, resolve func(func(string) (string, error)) error, recoverKey func(Record) error, validate func(string) error) {
	p := t.persistent
	p.request, p.asJSON, p.warning = request, asJSON, warning
	p.interruption = interruption
	p.resolve, p.recoverKey, p.validate = resolve, recoverKey, validate
}

// BoardSidecarContext spans admission, predecessor drain and detached execution.
// Handler return does not cancel it; Cancel and board interrupt do.
func (t *OwnedTurn) BoardSidecarContext() context.Context { return t.persistent.context }

func (t *OwnedTurn) isPersistent() bool { return t != nil && t.persistent != nil }

func (p *persistentTurn) report(res TurnResult) TurnResult {
	if p.result == nil {
		if p.prepare != nil {
			res.Message = p.prepare(res).Message
		}
		p.result = &res
	}
	return *p.result
}

func (t *OwnedTurn) release() {
	t.cancel.Store(nil)
	if t.persistent != nil {
		t.persistent.boardInterruptFn.Store(nil)
	}
	t.persistent.prompt = ""
	if f := t.persistent.settled; f != nil {
		t.persistent.settled = nil
		f()
	}
}

// Done yields the completed turn once completion claimed it inline.
func (t *OwnedTurn) Done() <-chan TurnResult { return t.done }

// Detach converts a waiting turn to async. It returns false when completion
// already claimed the turn inline; Done then yields it at once.
func (t *OwnedTurn) Detach() bool {
	return t.state.CompareAndSwap(ownedWaiting, ownedAsync) || t.state.Load() == ownedAsync
}

// Cancel suppresses pending mail. A persistent owner interrupts only its
// own call. An ephemeral owner also closes its child.
func (t *OwnedTurn) Cancel() {
	// A detached turn can still be cancelled before settlement. An inline
	// result stays in done; the cancelled caller drops it.
	t.state.Swap(ownedCancelled)
	if t.isPersistent() && t.persistent.cancelContext != nil {
		t.persistent.cancelContext()
	}
	t.runCancel()
}

func (t *OwnedTurn) runCancel() {
	if f := t.cancel.Swap(nil); f != nil {
		(*f)()
	}
}

// InterruptBoardSidecar asks the runner loop to interrupt this
// persistent board-sidecar call without marking the turn cancelled, so
// settlement still delivers its committed result to the original
// caller. It returns promptly: before bind it only records the sticky
// request (bindBoardInterrupt dispatches it), after bind it schedules
// the loop action through the stored callback. force escalates a
// still-unsettled active predecessor to a process stop. Repeated calls
// at the same level are no-ops. Non-persistent turns ignore it;
// ordinary Cancel is unchanged.
func (t *OwnedTurn) InterruptBoardSidecar(force bool) {
	if !t.isPersistent() {
		return
	}
	p := t.persistent
	if p.cancelContext != nil {
		p.cancelContext()
	}
	level := boardInterruptLevelSoft
	if force {
		level = boardInterruptLevelForce
	}
	for {
		cur := p.boardInterruptLevel.Load()
		if cur >= level || p.boardInterruptLevel.CompareAndSwap(cur, level) {
			break
		}
	}
	p.dispatchBoardInterrupt()
}

// dispatchBoardInterrupt invokes the bound loop action at most once
// per level, passing the claimed level. A soft dispatch queued
// before a force call still runs as soft; the force call claims
// and dispatches its own level.
func (p *persistentTurn) dispatchBoardInterrupt() {
	f := p.boardInterruptFn.Load()
	if f == nil {
		return
	}
	for {
		desired := p.boardInterruptLevel.Load()
		cur := p.boardInterruptSent.Load()
		if desired == 0 || cur >= desired {
			return
		}
		if p.boardInterruptSent.CompareAndSwap(cur, desired) {
			(*f)(desired)
			return
		}
	}
}

// bindBoardInterrupt publishes the loop action for
// InterruptBoardSidecar and immediately dispatches a request recorded
// before bind.
func (p *persistentTurn) bindBoardInterrupt(fn boardInterruptAction) {
	p.boardInterruptFn.Store(&fn)
	if p.boardInterruptLevel.Load() != 0 {
		p.dispatchBoardInterrupt()
	}
}

// bind also honors cancellation that raced child admission.
func (t *OwnedTurn) bind(cancel func()) {
	t.cancel.Store(&cancel)
	if t.state.Load() == ownedCancelled {
		t.runCancel()
	}
}

// claim is the completion side of the race: it returns ownedInline after handing
// res to Done, or the state that owns the result (ownedAsync: post child mail,
// ownedCancelled: drop it).
func (t *OwnedTurn) claim(res TurnResult) int32 {
	if t.state.CompareAndSwap(ownedWaiting, ownedInline) {
		t.done <- res
		return ownedInline
	}
	return t.state.Load()
}

// closeAfterReportLater must never wait for CloseConversation on the child's
// loop (including Options.ChildMail). The runner tracks this work through shutdown.
func (c *conv) closeAfterReportLater() {
	c.ephemeralClose.Do(func() {
		c.r.grantWorkLater(func() {
			if _, err := c.r.CloseConversation(c.id); err != nil {
				fmt.Fprintf(c.r.opts.Log, "agent %s: ephemeral close: %v\n", c.id, err)
			}
		})
	})
}

// finishPersistentOwner releases an outstanding call if the loop exits
// without a terminal checkpoint. A live close interrupts the waiter. A
// daemon detach leaves async recovery to the ordinary child journal.
func (c *conv) finishPersistentOwner() {
	t := c.owned
	if !t.isPersistent() {
		return
	}
	c.owned = nil
	p := t.persistent
	if p.admitted || t.state.Load() == ownedCancelled {
		t.release()
		return
	}
	stopped := TurnResult{ID: c.id, Status: TurnInterrupted, Error: "whiteboard executor stopped", Message: c.reply}
	if p.checkpointKey == "" && p.result != nil && p.result.Status == TurnDone {
		// An uncheckpointed success was never delivered. Its prepared
		// message can itself say "completed", so prepare the interruption
		// as well as changing the runner's status.
		p.result = nil
		stopped.Error = "whiteboard executor stopped before checkpoint"
	}
	res := p.report(stopped)
	t.release()
	if t.claim(res) == ownedAsync && c.closedMirror.Load() && c.rec.Parent != nil {
		_ = c.r.postChildMail(c.record(), *c.rec.Parent, childMailBody(res))
	}
}
