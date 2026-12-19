package wsagent

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
)

// This file implements the reversible session-tree stop (ticket 261220,
// decisions (6160), (6161) and (6167)-(6173)). The locking protocol:
//
//   - r.mu is never held across c.mu, a hosted exec call, a loop request
//     (c.do) or a spawn-settlement wait. Subtree collection takes r.mu
//     alone and reads only childrenIndex plus the conv pointers it
//     snapshots; per-conversation reads happen after r.mu is released.
//   - Exec binding is awaited before any lifecycle lock is taken
//     (awaitExecBound), so a predecessor's jobs are known before fences.
//   - Admission fences are independent refcounts under r.mu (treeFences
//     for spawns) and inside execjob.Hosted (FenceAgentOwners) plus a
//     web-research refcount. resumeMu is never held: a spawn settling on
//     failure calls CloseConversation, which needs resumeMu, and
//     completion notices need the runner's liveness reads. Each release
//     lifts only its own holds, so overlapping tree stops and a close
//     keep each other's fences; the permanent all-origin close fence is
//     untouched here.
//   - Settlement waits (pendingSpawns reservations and a published
//     child's spawnPending initial send) hold no lock at all and wake on
//     the spawnChangeC broadcast, which every reservation change and
//     fence change sends under r.mu.
//   - Process retirement runs in each conversation's loop (c.do) and
//     reports honest evidence via stopProcessEvidence. The wake latch is
//     set (atomically) before that request, so the loop's pre-request
//     inbox drain cannot restart the process being retired, and it is
//     set again inside the loop as the last word of the cascade. The
//     latch clears only on a fresh admitted user message (a Send through
//     enqueueInputLocked) or on mailbox mail whose signal arrived after
//     the latch was set; residual inbox entries, exec completion
//     notices and child turn-end reports stay held in the record and
//     deliver with that later wake. Hosted StopAgentOwner settlement
//     additionally cancels the completion wakes of the jobs it stops,
//     where admission had not already landed; mail it already admitted
//     to the inbox stays there.

// treeStopNode is one collected subtree member: a ParentRef descendant
// (either edge kind, any harness) or the root itself.
type treeStopNode struct {
	id    string
	depth int
}

// errTreeExecUnsupported refuses a hold-to-stop whose bound exec source
// cannot fence/stop agent-origin jobs alone while agent jobs are known
// live: stopping processes over them would either kill user-origin work
// (all-origin fallback) or leave accepted jobs running.
var errTreeExecUnsupported = errors.New("hosted exec jobs do not support agent-only tree stop")

// errTreeRetainedSummary is stopProcessEvidence's refusal to claim a
// retirement over a compaction summary still running on a retired
// holder: stopProcess's early return preserves it, tree stop reports
// the node failed instead of stopped.
var errTreeRetainedSummary = errors.New("compaction summary still pending on a retired holder")

// errTreeStopConflict is the tree safe-only refusal, with the legacy
// single-process safe-stop status and text.
func errTreeStopConflict() error {
	return &requestError{status: http.StatusConflict, msg: "session no longer safe to stop"}
}

// treeSubtreeLocked walks root's ParentRef subtree over childrenIndex,
// both edge kinds regardless of harness (never descendsFrom, whose
// ParentLead restriction is the legacy close boundary). BFS order,
// cycle-safe, siblings sorted for determinism. Caller holds r.mu.
func (r *Runner) treeSubtreeLocked(root string) []treeStopNode {
	r.ensureChildrenIndexLocked()
	seen := map[string]bool{root: true}
	out := []treeStopNode{{id: root}}
	for i := 0; i < len(out); i++ {
		cur := out[i]
		var kids []string
		for _, kind := range parentKinds {
			for cid := range r.childrenIndex[ParentRef{Kind: kind, ReplyID: cur.id}] {
				if cid == "" || seen[cid] {
					continue
				}
				seen[cid] = true
				kids = append(kids, cid)
			}
		}
		sort.Strings(kids)
		for _, cid := range kids {
			out = append(out, treeStopNode{id: cid, depth: cur.depth + 1})
		}
	}
	return out
}

// treeNodes snapshots root's subtree under r.mu alone.
func (r *Runner) treeNodes(root string) []treeStopNode {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.treeSubtreeLocked(root)
}

func treeNodeIDs(nodes []treeStopNode) []string {
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = n.id
	}
	return ids
}

// hasLiveTree reports the (6161) hold predicate from memory only: a
// ParentRef descendant with a live process (procMirror, so no c.mu is
// taken under r.mu), a pending spawn reservation under the root or any
// descendant, or a running agent-origin exec job (the liveAgent mirror,
// which merges web research) on the root or any descendant. The root's
// own process alone never counts; hired layout peers and drag-nested
// sessions have no ParentRef edges and never appear.
func (r *Runner) hasLiveTree(rootID string) bool {
	if r == nil || rootID == "" {
		return false
	}
	var agent map[string]int
	if p := r.exec.liveAgent.Load(); p != nil {
		agent = *p
	}
	if agent[rootID] > 0 {
		return true
	}
	// DescendantIDs is the cached childrenIndex BFS (both ParentRef
	// kinds); a leaf root answers from it without a fresh walk.
	descendants := r.DescendantIDs(rootID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pendingSpawns[ParentRef{Kind: ParentConversation, ReplyID: rootID}] > 0 ||
		r.pendingSpawns[ParentRef{Kind: ParentLead, ReplyID: rootID}] > 0 {
		return true
	}
	for _, id := range descendants {
		if agent[id] > 0 {
			return true
		}
		if r.pendingSpawns[ParentRef{Kind: ParentConversation, ReplyID: id}] > 0 ||
			r.pendingSpawns[ParentRef{Kind: ParentLead, ReplyID: id}] > 0 {
			return true
		}
		if c := r.convs[id]; c != nil && c.procMirror.Load() {
			return true
		}
	}
	return false
}

// spawnChangeChanLocked returns the current broadcast channel, creating
// it on first use. Caller holds r.mu.
func (r *Runner) spawnChangeChanLocked() chan struct{} {
	if r.spawnChangeC == nil {
		r.spawnChangeC = make(chan struct{})
	}
	return r.spawnChangeC
}

// broadcastSpawnChangeLocked wakes every spawn-settlement and
// fence waiter. Caller holds r.mu.
func (r *Runner) broadcastSpawnChangeLocked() {
	close(r.spawnChangeChanLocked())
	r.spawnChangeC = make(chan struct{})
}

// broadcastSpawnChange is the lock-taking form for callers that hold no
// runner lock.
func (r *Runner) broadcastSpawnChange() {
	r.mu.Lock()
	r.broadcastSpawnChangeLocked()
	r.mu.Unlock()
}

// fenceTreeSpawnLocked installs this operation's spawn-admission holds
// for ids. Caller holds r.mu.
func (r *Runner) fenceTreeSpawnLocked(ids []string) {
	if r.treeFences == nil {
		r.treeFences = map[string]int{}
	}
	for _, id := range ids {
		r.treeFences[id]++
	}
	r.broadcastSpawnChangeLocked()
}

// unfenceTreeSpawn lifts only this operation's spawn holds.
func (r *Runner) unfenceTreeSpawn(ids []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		if n := r.treeFences[id]; n <= 1 {
			delete(r.treeFences, id)
		} else {
			r.treeFences[id] = n - 1
		}
	}
	r.broadcastSpawnChangeLocked()
}

// settleTreeSpawns waits until no spawn reservation is in flight under
// root's subtree and no resident subtree conversation still owes its
// spawnPending initial send. It holds no lock while waiting; a spawn
// that reserved before the fence publishes or releases here, and one
// that arrives after the fence waits in reserveParentSlot instead, so
// the pending count always drains. The caller recollects afterwards.
func (r *Runner) settleTreeSpawns(root string) {
	for {
		r.mu.Lock()
		nodes := r.treeSubtreeLocked(root)
		pending := false
		var convs []*conv
		for _, n := range nodes {
			if r.pendingSpawns[ParentRef{Kind: ParentConversation, ReplyID: n.id}] > 0 ||
				r.pendingSpawns[ParentRef{Kind: ParentLead, ReplyID: n.id}] > 0 {
				pending = true
			}
			if c := r.convs[n.id]; c != nil {
				convs = append(convs, c)
			}
		}
		wait := r.spawnChangeChanLocked()
		r.mu.Unlock()
		if pending {
			<-wait
			continue
		}
		sendPending := false
		for _, c := range convs {
			c.mu.Lock()
			pendingSend := c.spawnPending
			c.mu.Unlock()
			if pendingSend {
				sendPending = true
				break
			}
		}
		if !sendPending {
			return
		}
		<-wait
	}
}

// treeExecFence is one StopTree operation's agent-exec fence: the
// origin-aware hosted fence plus the web-research refcount fence, with
// their combined live snapshot at fence time.
type treeExecFence struct {
	src         treeExecJobs // nil when unbound-without-store or unsupported
	unsupported bool
	live        map[string]int
	releases    []func()
}

func (f *treeExecFence) release() {
	for _, rel := range f.releases {
		rel()
	}
	f.releases = nil
}

// fenceTreeExec fences agent-origin admissions for ids. With no bound
// source there is nothing hosted to fence (web research still fences);
// with a source that is not a treeExecJobs the fence reports
// unsupported and installs no hosted fence — never the all-origin
// close fence.
func (r *Runner) fenceTreeExec(ids []string) *treeExecFence {
	f := &treeExecFence{live: map[string]int{}}
	if src := r.execJobs(); src != nil {
		if ts, ok := src.(treeExecJobs); ok {
			f.src = ts
			live, rel := ts.FenceAgentOwners(ids)
			for id, n := range live {
				f.live[id] += n
			}
			f.releases = append(f.releases, rel)
		} else {
			f.unsupported = true
		}
	}
	webLive, webRel := r.fenceWebResearchTree(ids)
	for id, n := range webLive {
		f.live[id] += n
	}
	f.releases = append(f.releases, webRel)
	return f
}

// agentExecLiveNow reads the running agent-job mirror for id (web
// research merged) without any lock.
func (r *Runner) agentExecLiveNow(id string) int {
	if p := r.exec.liveAgent.Load(); p != nil {
		return (*p)[id]
	}
	return 0
}

// knownTreeRoot reports whether id names a conversation this runner
// knows (resident, parked, closed or historical), without waking it.
func (r *Runner) knownTreeRoot(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.convs[id] != nil {
		return true
	}
	_, closed := r.closedRecordLocked(id)
	return closed || r.parked[id]
}

// treeRootState reads root's state after a cascade without reopening a
// closed or parked conversation: resident state when a loop lives,
// memory-closed state otherwise, always with HasLiveTree recomputed.
func (r *Runner) treeRootState(id string) State {
	var st State
	if c := r.resident(id); c != nil {
		st = c.state()
	} else {
		r.mu.Lock()
		if rec, ok := r.closedRecordLocked(id); ok {
			st = r.memoryClosedState(rec)
		}
		r.mu.Unlock()
		if st.ID == "" {
			if got, err := r.Get(id); err == nil {
				st = got
			} else {
				st = State{ID: id}
			}
		}
	}
	st.HasLiveTree = r.hasLiveTree(id)
	return st
}

// StopTree reversibly stops id's whole ParentRef subtree, deepest
// first. safeOnly keeps the tree-safe contract (self-safe and no live
// tree, 409 otherwise, stopping only id); otherwise it fences spawn
// and agent-exec admission, settles in-flight spawns, stops agent exec
// jobs and live processes leaf to root, and always releases its own
// fences so every stopped session resumes on its next fresh message or
// mail. Conversations are never closed and closed descendants are
// never reopened.
func (r *Runner) StopTree(id string, safeOnly bool) (State, StopTreeResult, error) {
	if safeOnly {
		return r.stopTreeSafeOnly(id)
	}
	return r.stopTreeCascade(id)
}

// latchTreeWake sets the wake latch whose mailbox-signal snapshot
// separates mail arriving after this stop from residual undrained mail.
func (c *conv) latchTreeWake() {
	c.treeWakeMailSignal.Store(c.mailSignal.Load())
	c.treeWakeLatched.Store(true)
}

// treeWakeFreshMail reports whether mailbox mail signaled after the
// latch was set; only such mail clears the latch in mailChanged.
func (c *conv) treeWakeFreshMail() bool {
	return c.mailSignal.Load() > c.treeWakeMailSignal.Load()
}

// treeSafeFastConflict is the pre-fence safe-only check: an obvious
// conflict (self-unsafe, live tree, or no resident loop) answers 409
// before anything is fenced, so a known live job is not unnecessarily
// fenced and no accepted work is disturbed.
func (r *Runner) treeSafeFastConflict(id string) bool {
	root := r.resident(id)
	if root == nil {
		return true
	}
	root.mu.Lock()
	selfSafe := root.safeStopSelfLocked()
	root.mu.Unlock()
	if !selfSafe {
		return true
	}
	return r.hasLiveTree(id)
}

func (r *Runner) stopTreeSafeOnly(id string) (State, StopTreeResult, error) {
	if r.treeSafeFastConflict(id) {
		return State{}, StopTreeResult{}, errTreeStopConflict()
	}
	if err := r.awaitExecBound(); err != nil {
		return State{}, StopTreeResult{}, fmt.Errorf("stop tree %s: %w", id, err)
	}
	nodes := r.treeNodes(id)
	ids := treeNodeIDs(nodes)
	r.mu.Lock()
	r.fenceTreeSpawnLocked(ids)
	r.mu.Unlock()
	fence := r.fenceTreeExec(ids)
	defer fence.release()
	defer r.unfenceTreeSpawn(ids)

	// Settle reservations admitted before the fence, then let the
	// authoritative checks run: the fence live snapshot catches an
	// agent job admitted before fencing, and hasLiveTree catches a
	// child published during settlement. A conflict releases only the
	// fences: no job was stopped and no notice touched, so deferred
	// retries and accepted jobs survive the 409 intact.
	r.settleTreeSpawns(id)
	conflict := false
	for _, nid := range ids {
		if fence.live[nid] > 0 {
			conflict = true
			break
		}
	}
	if conflict || r.hasLiveTree(id) {
		return State{}, StopTreeResult{}, errTreeStopConflict()
	}
	st, err := r.act(id, func(c *conv) error {
		if r.hasLiveTree(id) {
			return errTreeStopConflict()
		}
		c.mu.Lock()
		safe := c.safeStopSelfLocked()
		c.mu.Unlock()
		if !safe {
			return errTreeStopConflict()
		}
		c.requestStop("")
		return nil
	})
	if err != nil {
		return State{}, StopTreeResult{}, err
	}
	st.HasLiveTree = r.hasLiveTree(id)
	return st, StopTreeResult{Stopped: []string{id}}, nil
}

func (r *Runner) stopTreeCascade(id string) (State, StopTreeResult, error) {
	if !r.knownTreeRoot(id) {
		return State{}, StopTreeResult{}, errUnknown
	}
	// Binding first, holding nothing: the fence snapshot must count
	// the jobs a predecessor left.
	if err := r.awaitExecBound(); err != nil {
		return State{}, StopTreeResult{}, fmt.Errorf("stop tree %s: %w", id, err)
	}
	// An unsupported exec source with known live agent jobs fails
	// safely before anything is fenced or stopped; with none known,
	// processes and web research still stop and the wake latch keeps
	// any later completion from waking the tree.
	if r.execJobs() != nil {
		if _, ok := r.execJobs().(treeExecJobs); !ok {
			for _, n := range r.treeNodes(id) {
				if r.agentExecLiveNow(n.id) > 0 {
					return State{}, StopTreeResult{}, fmt.Errorf("stop tree %s: %w for %s", id, errTreeExecUnsupported, n.id)
				}
			}
		}
	}

	var res StopTreeResult
	fenced := map[string]bool{}
	var fenceIDs []string
	var fence *treeExecFence
	released := false
	releaseAll := func() {
		if released {
			return
		}
		released = true
		if fence != nil {
			fence.release()
		}
		if len(fenceIDs) > 0 {
			r.unfenceTreeSpawn(fenceIDs)
		}
	}
	defer releaseAll()

	// Fence, settle, recollect: a spawn admitted before the fence
	// publishes during settlement and must join the fence (its own
	// exec admissions included) before retirement, so repeat until
	// the collected subtree is exactly the fenced set.
	for {
		nodes := r.treeNodes(id)
		var fresh []string
		for _, n := range nodes {
			if !fenced[n.id] {
				fenced[n.id] = true
				fresh = append(fresh, n.id)
			}
		}
		if len(fresh) > 0 {
			r.mu.Lock()
			r.fenceTreeSpawnLocked(fresh)
			r.mu.Unlock()
			if fence == nil {
				fence = r.fenceTreeExec(fresh)
			} else {
				more := r.fenceTreeExec(fresh)
				for oid, n := range more.live {
					fence.live[oid] += n
				}
				fence.releases = append(fence.releases, more.releases...)
				if more.unsupported {
					fence.unsupported = true
				}
			}
			fenceIDs = append(fenceIDs, fresh...)
		}
		before := len(r.treeNodes(id))
		r.settleTreeSpawns(id)
		if len(r.treeNodes(id)) == before && len(fresh) == 0 {
			break
		}
	}
	nodes := r.treeNodes(id)

	// Leaf to root: settle each owner's agent jobs (hosted, then web
	// research) with no runner/conversation lock held, then retire
	// its process in its loop. A failure on one node never stops the
	// independent nodes around it.
	order := slices.Clone(nodes)
	slices.Reverse(order)
	for _, n := range order {
		failed := r.stopTreeNode(n.id, fence, &res)
		_ = failed
	}
	// Release before the final state so its HasLiveTree projection
	// reads the resumable tree, not the fenced one.
	releaseAll()
	return r.treeRootState(id), res, nil
}

// stopTreeNode stops one node's agent jobs and process, recording its
// outcome in res. It reports whether the node failed anything.
func (r *Runner) stopTreeNode(id string, fence *treeExecFence, res *StopTreeResult) bool {
	hadExec := fence.live[id] > 0 || r.agentExecLiveNow(id) > 0
	var execErr error
	if fence.src != nil {
		// Every fenced owner settles, even with a zero snapshot: a
		// deferred notice may owe a wake a live count no longer shows.
		execErr = fence.src.StopAgentOwner(id)
	} else if fence.unsupported && hadExec {
		execErr = errTreeExecUnsupported
	}
	// Web research jobs are agent-origin and merge into the agent
	// counts; stopping them suppresses their completion wakes.
	r.stopWebResearch(id, false)
	if execErr != nil {
		res.Failed = append(res.Failed, StopTreeFailure{ID: id, Stage: "exec", Error: execErr.Error()})
	}

	c := r.resident(id)
	if c == nil {
		// Parked or closed: no loop to retire and none is reopened.
		// Its process, if any ran, ended with the loop.
		switch {
		case execErr != nil:
			return true
		case hadExec:
			res.Stopped = append(res.Stopped, id)
		default:
			res.Skipped = append(res.Skipped, id)
		}
		return execErr != nil
	}
	// Refresh the process mirror from the loop's own fields before
	// judging presence (c.mu without r.mu).
	c.mu.Lock()
	hadProc := c.proc != nil && !c.closed
	c.procMirror.Store(hadProc)
	c.mu.Unlock()
	c.latchTreeWake()
	var procErr error
	ran := c.do(func() {
		c.latchTreeWake()
		procErr = c.stopProcessEvidence("")
	})
	if !ran {
		// The loop ended (close or park) under the cascade. Without a
		// live process to evidence this is a skip (or an exec stop);
		// a process we believed live is an honest process failure.
		switch {
		case execErr != nil:
			return true
		case hadProc:
			res.Failed = append(res.Failed, StopTreeFailure{ID: id, Stage: "process", Error: "conversation loop ended before its process could be stopped"})
			return true
		case hadExec:
			res.Stopped = append(res.Stopped, id)
		default:
			res.Skipped = append(res.Skipped, id)
		}
		return false
	}
	procFailed := procErr != nil
	if procFailed {
		res.Failed = append(res.Failed, StopTreeFailure{ID: id, Stage: "process", Error: procErr.Error()})
	}
	switch {
	case execErr != nil || procFailed:
		// Failed nodes are reported in failed, never as stopped.
	case hadProc || hadExec:
		res.Stopped = append(res.Stopped, id)
	default:
		res.Skipped = append(res.Skipped, id)
	}
	return execErr != nil || procFailed
}
