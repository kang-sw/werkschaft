package wsagent

import (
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
	// ownedCancelled: the waiter gave up (request cancelled, daemon
	// drain); the child is stopped and closed with no parent mail.
	ownedCancelled
)

// OwnedTurn is the single turn of a child spawned for an inline-or-async
// answer (AgentPlaybookSpawnRequest.Owned, whiteboard.explore). Whichever side
// wins the race between turn completion and the waiter's Detach or Cancel
// owns the result, so exactly one of Done and the parent's mailbox ever
// receives it. The runner closes the child after every path: after the
// inline hand-off, after async child mail is enqueued, and on Cancel.
type OwnedTurn struct {
	state atomic.Int32
	done  chan TurnResult
	// cancel stops and closes the child; the runner sets it when it binds
	// the turn to the spawned conversation, before the turn can settle.
	cancel atomic.Pointer[func()]
}

// NewOwnedTurn returns a waiting turn, or one already detached when async.
func NewOwnedTurn(async bool) *OwnedTurn {
	t := &OwnedTurn{done: make(chan TurnResult, 1)}
	if async {
		t.state.Store(ownedAsync)
	}
	return t
}

// Done yields the completed turn once completion claimed it inline.
func (t *OwnedTurn) Done() <-chan TurnResult { return t.done }

// Detach converts a waiting turn to async. It returns false when completion
// already claimed the turn inline; Done then yields it at once.
func (t *OwnedTurn) Detach() bool {
	return t.state.CompareAndSwap(ownedWaiting, ownedAsync) || t.state.Load() == ownedAsync
}

// Cancel suppresses parent mail and stops and closes the child. A turn
// completion already claimed inline is closed all the same; its result is
// dropped.
func (t *OwnedTurn) Cancel() {
	// A detached turn can still be cancelled before settlement. An inline
	// result stays in done; the cancelled caller drops it.
	t.state.Swap(ownedCancelled)
	if f := t.cancel.Load(); f != nil {
		(*f)()
	}
}

// bind also honors cancellation that raced child admission.
func (t *OwnedTurn) bind(cancel func()) {
	t.cancel.Store(&cancel)
	if t.state.Load() == ownedCancelled {
		cancel()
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
