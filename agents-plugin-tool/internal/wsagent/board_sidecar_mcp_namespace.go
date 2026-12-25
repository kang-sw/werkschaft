package wsagent

import (
	"errors"
	"fmt"
)

// ErrBoardSidecarMCPNamespaceRotated refuses a whiteboard executor
// continuation whose model-facing ws tool names have rotated, or will rotate
// when its stopped process wakes. Its history names stale tools, and nothing
// can refresh them (no tools/list_changed), so the caller replaces the
// executor through the fresh-spawn path. Nothing is enqueued or persisted.
var ErrBoardSidecarMCPNamespaceRotated = errors.New("whiteboard executor MCP tool namespace rotated")

// MCP namespace rotation triggers, logged once per refused continuation.
const (
	mcpNamespaceLatched   = "latched"   // a later attach drew a different token or mode
	mcpNamespaceStale     = "stale"     // a rejoined shared process could not restore its route
	mcpNamespacePredicted = "predicted" // a stopped process with history would wake with a fresh token
)

// mcpNamespaceState is a conversation's in-memory MCP attach history, used
// only where the backend declares LifecyclePolicy.TokenBoundMCPNamespace.
// The Runner keeps it by reply ID (Runner.mcpNamespaces, under r.mu) so it
// survives idle eviction of the conversation, and drops it when the closed
// conversation is purged (dropClosed). Only the conversation's loop writes
// it. It never persists (T0): a daemon restart starts it empty, and the
// persisted SessionID stands in for the history the next process resumes.
type mcpNamespaceState struct {
	// token and shared are the last attached Bearer token and whether that
	// process ran under the shared multiplexer; known once one attached.
	token  string
	shared bool
	known  bool
	// rotated latches when a later attach changed the tool namespace of a
	// conversation that already had history. Only replacement clears it.
	rotated bool
	// configShared caches the multiplexer setting for a conversation with
	// no process in this daemon, read at most once (configRead).
	configShared bool
	configRead   bool
}

// tokenBoundMCPNamespace reports whether rec's backend hashes the MCP Bearer
// token into its model-facing tool names.
func (r *Runner) tokenBoundMCPNamespace(rec Record) bool {
	return r.opts.Backends[rec.Backend].Lifecycle.TokenBoundMCPNamespace
}

// noteMCPNamespaceAttach records, on the loop, the MCP token a worker
// process started with and whether it runs under the shared multiplexer. A
// different token or mode than the previous in-daemon process, or the first
// in-daemon process of a resumed session under a token other than its
// restored one, latches rotation. Two dedicated processes keep the fixed
// name. A restored (rejoined) process keeps the token its history used.
func (c *conv) noteMCPNamespaceAttach(rec Record, token string, shared, restored bool) {
	if token == "" || !c.r.tokenBoundMCPNamespace(rec) {
		return
	}
	c.r.updateMCPNamespace(rec.ReplyID, func(ns *mcpNamespaceState) {
		switch {
		case restored:
		case ns.known:
			if (ns.shared || shared) && (ns.shared != shared || ns.token != token) {
				ns.rotated = true
			}
		case shared && rec.SessionID != "" && token != rec.MCPToken:
			ns.rotated = true
		}
		ns.token, ns.shared, ns.known = token, shared, true
	})
}

// mcpNamespaceOf returns conversation id's namespace state (zero if none).
func (r *Runner) mcpNamespaceOf(id string) mcpNamespaceState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mcpNamespaces[id]
}

// updateMCPNamespace applies fn to conversation id's state under r.mu.
func (r *Runner) updateMCPNamespace(id string, fn func(*mcpNamespaceState)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mcpNamespaces == nil {
		r.mcpNamespaces = map[string]mcpNamespaceState{}
	}
	ns := r.mcpNamespaces[id]
	fn(&ns)
	r.mcpNamespaces[id] = ns
}

// mcpNamespaceShared reports whether the conversation's last in-daemon
// process ran under the shared multiplexer or, without one, whether its next
// process would. The cold read happens once per conversation per daemon.
func (c *conv) mcpNamespaceShared(id string) bool {
	ns := c.r.mcpNamespaceOf(id)
	if ns.known {
		return ns.shared
	}
	if ns.configRead {
		return ns.configShared
	}
	// Read the config outside r.mu; only this loop writes the state.
	shared := c.readShardEnabled()
	c.r.updateMCPNamespace(id, func(ns *mcpNamespaceState) {
		if !ns.configRead {
			ns.configShared, ns.configRead = shared, true
		}
	})
	return shared
}

// boardMCPNamespaceRotation names the trigger that makes continuing this
// executor unsafe on a token-bound backend, or "" to continue. It runs on
// the loop before any routing rotation, admission, enqueue or record write.
func (c *conv) boardMCPNamespaceRotation(rec Record) string {
	if !c.r.tokenBoundMCPNamespace(rec) {
		return ""
	}
	ns := c.r.mcpNamespaceOf(rec.ReplyID)
	if ns.rotated {
		return mcpNamespaceLatched
	}
	if c.proc != nil {
		if c.mcpStale && c.isShardHolder() {
			return mcpNamespaceStale
		}
		return ""
	}
	// A freshly admitted executor has neither: its first process sets both.
	if !ns.known && rec.SessionID == "" {
		return ""
	}
	if !c.mcpNamespaceShared(rec.ReplyID) || c.r.canReuseMCPToken(rec.ReplyID, rec.MCPToken) {
		return ""
	}
	return mcpNamespacePredicted
}

// refuseBoardMCPNamespace logs and returns the rotation refusal, or nil.
func (c *conv) refuseBoardMCPNamespace(rec Record) error {
	trigger := c.boardMCPNamespaceRotation(rec)
	if trigger == "" {
		return nil
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: whiteboard executor MCP namespace rotated (%s); replacing\n", rec.ReplyID, trigger)
	return ErrBoardSidecarMCPNamespaceRotated
}

// canReuseMCPToken reports whether conversation id's stopped process is
// eligible to wake under recorded, the exact Bearer token it last attached.
func (r *Runner) canReuseMCPToken(id, recorded string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.canReuseMCPTokenLocked(id, recorded)
}

// canReuseMCPTokenLocked checks only what is knowable before start, mirroring
// the staging precondition of attachMCP: id's current entry is a live parked
// retained candidate (worker_mcp_recycle.go) holding recorded, with its
// launch-time host tuple and policy snapshot, on a backend that retains. The
// physical host tuple and static policy key are verified only after start
// (finalizeWorkerMCPSession); a mismatch there draws a fresh token, which the
// post-start attach latches so the next call replaces the executor. That one
// dispatched turn is the accepted residual. r.mu is held.
func (r *Runner) canReuseMCPTokenLocked(id, recorded string) bool {
	if recorded == "" {
		return false
	}
	candidate := r.mcpTokens[r.mcpTokenOf[id]]
	if candidate == nil || candidate.token != recorded || r.mcpTokens[candidate.token] != candidate ||
		candidate.state != mcpAdmitParked || candidate.binding == nil || candidate.staged != nil ||
		!candidate.tupleOK || !candidate.snapshotOK || !r.lifecycle(candidate.harness).RetainIdleShardMCP {
		return false
	}
	select {
	case <-candidate.void:
		return false
	default:
		return true
	}
}
