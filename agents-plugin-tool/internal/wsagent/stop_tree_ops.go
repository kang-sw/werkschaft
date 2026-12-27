package wsagent

import (
	"fmt"
	"slices"
)

// treeStopOp is one StopTree operation's fenced topology: the spawn
// fences, wake barriers and agent-exec fence it owns, installed per
// recollection round and released exactly once (exec and spawn fences
// first, wake barriers last so their release wakes run unfenced).
type treeStopOp struct {
	r        *Runner
	fenced   map[string]bool
	ids      []string
	exec     *treeExecFence
	released bool
	// Safe-only mode: settleFenced must not wait a between-checks
	// admission away. safeBase is the subtree snapshot from the fast
	// check; sawPendingSpawn (a reservation visible under r.mu at
	// fence install — reserveParentSlot takes the same lock, so it
	// either landed before the fence or is refused by it) and
	// sawExpansion (a node published after the snapshot) each turn
	// into a non-mutating 409 instead of settlement.
	safeOnly        bool
	safeBase        map[string]bool
	sawPendingSpawn bool
	sawExpansion    bool
}

func (r *Runner) newTreeStopOp() *treeStopOp {
	return &treeStopOp{r: r, fenced: map[string]bool{}}
}

// fenceFresh installs this operation's spawn fence, wake barrier and
// agent-exec fence for the collected ids it does not hold yet. Spawn and
// barrier holds land under r.mu; the exec fence (its own locks and
// callbacks) lands after r.mu is released, as in the original cascade.
func (op *treeStopOp) fenceFresh(nodes []treeStopNode) {
	var fresh []string
	for _, n := range nodes {
		if !op.fenced[n.id] {
			op.fenced[n.id] = true
			fresh = append(fresh, n.id)
			if op.safeOnly && !op.safeBase[n.id] {
				op.sawExpansion = true
			}
		}
	}
	if len(fresh) == 0 {
		return
	}
	op.r.mu.Lock()
	for _, id := range fresh {
		if op.r.pendingSpawns[ParentRef{Kind: ParentConversation, ReplyID: id}] > 0 ||
			op.r.pendingSpawns[ParentRef{Kind: ParentLead, ReplyID: id}] > 0 {
			op.sawPendingSpawn = true
		}
	}
	op.r.fenceTreeSpawnLocked(fresh)
	op.r.fenceTreeWakeLocked(fresh)
	op.r.mu.Unlock()
	more := op.r.fenceTreeExec(fresh)
	if op.exec == nil {
		op.exec = more
	} else {
		for oid, n := range more.live {
			op.exec.live[oid] += n
		}
		op.exec.releases = append(op.exec.releases, more.releases...)
		if more.unsupported {
			op.exec.unsupported = true
		}
	}
	op.ids = append(op.ids, fresh...)
}

func (op *treeStopOp) allFenced(nodes []treeStopNode) bool {
	for _, n := range nodes {
		if !op.fenced[n.id] {
			return false
		}
	}
	return true
}

// settleFenced is the shared fence-settle-recollect loop: fence the
// collected subtree, settle the spawns admitted before the fence, and
// recollect until every published descendant is fenced. Comparing sets
// (not walk lengths) is what keeps a same-size replacement — one node
// gone, a new child published — from slipping past unfenced.
func (op *treeStopOp) settleFenced(root string) ([]treeStopNode, error) {
	for {
		op.fenceFresh(op.r.treeNodes(root))
		if op.safeOnly {
			// No settlement wait on the safe path: a reservation or
			// publication between the fast check and this fence is a
			// 409 with nothing stopped, not work waited away and
			// then judged by a topology snapshot that lost it.
			if op.sawPendingSpawn || op.sawExpansion {
				return nil, errTreeStopConflict()
			}
			nodes := op.r.treeNodes(root)
			if op.allFenced(nodes) {
				return nodes, nil
			}
			continue
		}
		if err := op.r.settleTreeSpawns(root); err != nil {
			return nil, err
		}
		nodes := op.r.treeNodes(root)
		if op.allFenced(nodes) {
			return nodes, nil
		}
	}
}

// release lifts this operation's fences exactly once, in wake-safe
// order: exec fence, spawn fence, then wake barriers (whose release
// wakes sealed fresh deliveries, which may spawn and run exec at once).
func (op *treeStopOp) release() {
	if op.released {
		return
	}
	op.released = true
	if op.exec != nil {
		op.exec.release()
	}
	if len(op.ids) > 0 {
		op.r.unfenceTreeSpawn(op.ids)
		op.r.unfenceTreeWake(op.ids)
	}
}

// agentExecLiveNow reads the running agent-job mirror for id (web
// research merged) without any lock.
func (r *Runner) agentExecLiveNow(id string) int {
	if p := r.exec.liveAgent.Load(); p != nil {
		return (*p)[id]
	}
	return 0
}

// treeRootAdmission is the cascade's root eligibility, preserving
// open/act semantics without open's revivals: it never unparks,
// wakes a historical record, or promotes an archived one, and it
// waits behind no loop callback or exec settlement (only r.mu,
// the redirect cache, and atomics are read). A resident loop is
// required; silent workers, closed/handed-off records, parked and
// cold/unknown ids, migration-fenced ids, and board-route-busy
// roots are rejected before any descendant or job is touched.
// Silent *descendants* of an eligible root still cascade.
func (r *Runner) treeRootAdmission(id string) error {
	if err := r.migrationAdmissionError(id); err != nil {
		return err
	}
	r.mu.Lock()
	c := r.convs[id]
	rec, closed := r.closedRecordLocked(id)
	r.mu.Unlock()
	if c != nil && c.silent != nil {
		return errClosed
	}
	if c == nil {
		if closed {
			return endedError(rec)
		}
		return errUnknown
	}
	if c.closedOrParked.Load() {
		return errClosed
	}
	if c.boardRoute.Load() != nil {
		return ErrConversationBusy
	}
	return nil
}

// treeNodeGuard rechecks one collected node immediately before its
// retirement: a node that closed, entered migration, or took a
// board route since collection is not retired (and its jobs are
// not settled) under this cascade; the caller reports it failed
// and independent nodes continue. A non-resident node (parked or
// closed descendant) has no loop to guard and keeps the existing
// skip path; silent descendants are eligible.
func (r *Runner) treeNodeGuard(id string) error {
	if err := r.migrationAdmissionError(id); err != nil {
		return err
	}
	c := r.resident(id)
	if c == nil {
		return nil
	}
	if c.closedOrParked.Load() {
		return errClosed
	}
	// c.closed under mu as well: the mirror is re-derived by every
	// loop sync, the flag itself is the race's ground truth.
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return errClosed
	}
	if c.boardRoute.Load() != nil {
		return ErrConversationBusy
	}
	return nil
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
// It also snapshots the barrier-fresh seals, so the barrier release can
// tell work owed a wake at retirement time from work sealed afterwards.
func (c *conv) latchTreeWake() {
	// A barrier-deferred wake is swallowed by the latch: residual work
	// (including a pre-barrier send the barrier refused) delivers with
	// the next genuine wake, never at barrier release.
	c.treeWakeDeferred.Store(false)
	c.treeWakeMailSignal.Store(c.mailSignal.Load())
	fresh := c.treeFreshSeq.Load()
	mailFresh := c.treeMailFreshSeq.Load()
	c.treeFreshAtLatch.Store(fresh)
	c.treeMailFreshAtLatch.Store(mailFresh)
	c.treeWakeFreshPending.Store(fresh > c.treeFreshConsumed.Load() ||
		(mailFresh > 0 && mailFresh > c.treeMailConsumedSeq.Load()))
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
// fenced and no accepted work is disturbed. It also returns the
// subtree snapshot the fence is diffed against: a node published
// after this snapshot (but whose reservation predates the fence) is
// an expansion conflict at settleFenced, not a silent pass.
func (r *Runner) treeSafeFastConflict(id string) (bool, map[string]bool) {
	base := make(map[string]bool)
	for _, n := range r.treeNodes(id) {
		base[n.id] = true
	}
	root := r.resident(id)
	if root == nil {
		return true, base
	}
	root.mu.Lock()
	selfSafe := root.safeStopSelfLocked()
	root.mu.Unlock()
	if !selfSafe {
		return true, base
	}
	return r.hasLiveTree(id), base
}

// treeSpawnPendingDescendant reports a descendant that is still
// inside its spawn handoff (spawnPending until its first Send is
// enqueued). The safe-only path does not settle it away: it is
// admitted work the fast check's snapshot may have preceded.
func (r *Runner) treeSpawnPendingDescendant(root string, nodes []treeStopNode) bool {
	for _, n := range nodes {
		if n.id == root {
			continue
		}
		c := r.resident(n.id)
		if c == nil {
			continue
		}
		c.mu.Lock()
		pending := c.spawnPending
		c.mu.Unlock()
		if pending {
			return true
		}
	}
	return false
}

func (r *Runner) stopTreeSafeOnly(id string) (State, StopTreeResult, error) {
	fastConflict, base := r.treeSafeFastConflict(id)
	if fastConflict {
		return State{}, StopTreeResult{}, errTreeStopConflict()
	}
	if err := r.awaitExecBound(); err != nil {
		return State{}, StopTreeResult{}, fmt.Errorf("stop tree %s: %w", id, err)
	}
	op := r.newTreeStopOp()
	op.safeOnly = true
	op.safeBase = base
	defer op.release()
	// One shared fence-settle-recollect loop: spawn and wake admission
	// are barred on the whole collected subtree from here until the
	// deferred release, so neither a published child nor a wake of an
	// already-asleep descendant can slip between the checks below and
	// the retirement in the loop. Nothing is stopped on a conflict: the
	// release lifts only this operation's fences, so accepted jobs and
	// notices survive the 409 intact, and work sealed fresh meanwhile
	// wakes on the release instead of stranding behind the latch.
	nodes, err := op.settleFenced(id)
	if err != nil {
		return State{}, StopTreeResult{}, err
	}
	// Degraded bound-nil daemon: the empty live mirror proves nothing
	// about predecessor exec holders, whose origin is unclassifiable.
	// One snapshot after the fence/settle judges the safe-only check;
	// an incomplete scan refuses before anything stops (the deferred
	// release lifts only this operation's fences).
	unknown, err := r.degradedTreeExecUnknown(op.ids)
	if err != nil {
		return State{}, StopTreeResult{}, fmt.Errorf("stop tree %s: %w", id, err)
	}
	if op.exec != nil {
		op.exec.unknown = unknown
	}
	conflict := false
	if op.exec != nil {
		for _, nid := range op.ids {
			if op.exec.live[nid] > 0 || op.exec.unknown[nid] > 0 {
				conflict = true
				break
			}
		}
	}
	if conflict || r.hasLiveTree(id) || r.treeSpawnPendingDescendant(id, nodes) {
		return State{}, StopTreeResult{}, errTreeStopConflict()
	}
	var procErr error
	hadProc := false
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
		c.latchTreeWake()
		hadProc = c.proc != nil && !c.closedMirror.Load()
		if hadProc || c.retiredSummaryPending() || c.retiringHolder() {
			// Honest retirement evidence inside the loop (6172): a
			// failed Close, holder StopError or retained holder after
			// the end is a failed node on a 200 tree response, never a
			// claimed stop and never a bare error.
			procErr = c.stopProcessEvidence("")
		}
		return nil
	})
	if err != nil {
		return State{}, StopTreeResult{}, err
	}
	st.HasLiveTree = r.hasLiveTree(id)
	if procErr != nil {
		return st, StopTreeResult{Failed: []StopTreeFailure{{ID: id, Stage: "process", Error: procErr.Error()}}}, nil
	}
	if !hadProc {
		return st, StopTreeResult{Skipped: []string{id}}, nil
	}
	return st, StopTreeResult{Stopped: []string{id}}, nil
}

func (r *Runner) stopTreeCascade(id string) (State, StopTreeResult, error) {
	// Root admission first, holding nothing and waiting behind no
	// callback: an inaccessible or board-busy root is rejected before
	// exec binding, fences, descendants, or jobs are touched.
	if err := r.treeRootAdmission(id); err != nil {
		return State{}, StopTreeResult{}, err
	}
	// Binding first, holding nothing: the fence snapshot must count
	// the jobs a predecessor left.
	if err := r.awaitExecBound(); err != nil {
		return State{}, StopTreeResult{}, fmt.Errorf("stop tree %s: %w", id, err)
	}
	// The binding wait is a window for the root to close, migrate, or
	// take a board route; re-admit before touching anything else.
	if err := r.treeRootAdmission(id); err != nil {
		return State{}, StopTreeResult{}, err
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
	op := r.newTreeStopOp()
	defer op.release()
	// Fence, settle, recollect (the shared loop): a spawn admitted
	// before the fence publishes during settlement and joins the
	// fences — its own exec admissions included — before retirement.
	// The wake barrier rides the same holds, so no node can start a
	// process between its own retirement and the root's.
	nodes, err := op.settleFenced(id)
	if err != nil {
		return State{}, res, err
	}
	// Degraded bound-nil daemon: one holder snapshot after the
	// fence/settle, for the final fenced ids. Matched exec holders
	// are reported per owner as failed exec stages by stopTreeNode
	// and preserved; an incomplete scan is one refusal for the whole
	// operation before any node retires, with the deferred release
	// lifting this operation's fences.
	unknown, err := r.degradedTreeExecUnknown(op.ids)
	if err != nil {
		return State{}, res, fmt.Errorf("stop tree %s: %w", id, err)
	}
	if op.exec != nil {
		op.exec.unknown = unknown
	}

	// Leaf to root: settle each owner's agent jobs (hosted, then web
	// research) with no runner/conversation lock held, then retire
	// its process in its loop. A failure on one node never stops the
	// independent nodes around it.
	order := slices.Clone(nodes)
	slices.Reverse(order)
	for _, n := range order {
		r.stopTreeNode(n.id, op.exec, &res)
	}
	// Release before the final state so its HasLiveTree projection
	// reads the resumable tree, not the fenced one.
	op.release()
	return r.treeRootState(id), res, nil
}

// stopTreeNode stops one node's agent jobs and process, recording its
// outcome in res.
func (r *Runner) stopTreeNode(id string, fence *treeExecFence, res *StopTreeResult) {
	// Recheck admission immediately before this node's retirement:
	// a node that raced closed/migrating/board-route since
	// collection is a partial process failure here, its jobs and
	// process untouched, and independent nodes still stop.
	if guardErr := r.treeNodeGuard(id); guardErr != nil {
		res.Failed = append(res.Failed, StopTreeFailure{ID: id, Stage: "process", Error: guardErr.Error()})
		return
	}
	hadExec := fence.live[id] > 0 || r.agentExecLiveNow(id) > 0 || fence.unknown[id] > 0
	var execErr error
	if fence.src != nil {
		// Every fenced owner settles, even with a zero snapshot: a
		// deferred notice may owe a wake a live count no longer shows.
		execErr = fence.src.StopAgentOwner(id)
	} else if fence.unsupported && hadExec {
		execErr = errTreeExecUnsupported
	} else if fence.unknown[id] > 0 {
		// Degraded bound-nil: the holder stays (stopping it could kill
		// user-origin work) and the node is reported failed at the
		// exec stage; its process retirement and every independent
		// node still proceed below.
		execErr = fmt.Errorf("%w for %s (%d exec holder(s) still running)", errTreeExecOriginUnknown, id, fence.unknown[id])
	}
	// Web research and curl jobs are agent-origin and merge into the
	// agent counts; stopping them suppresses their completion wakes.
	r.stopWebResearch(id, false)
	r.stopCurlJobs(id)
	if execErr != nil {
		res.Failed = append(res.Failed, StopTreeFailure{ID: id, Stage: "exec", Error: execErr.Error()})
	}

	c := r.resident(id)
	if c == nil {
		// Parked or closed: no loop to retire and none is reopened.
		// Its process, if any ran, ended with the loop.
		switch {
		case execErr != nil:
		case hadExec:
			res.Stopped = append(res.Stopped, id)
		default:
			res.Skipped = append(res.Skipped, id)
		}
		return
	}
	// Snapshot for the loop-ended classification only; the authoritative
	// hadProc is computed inside the loop below, where the retirement
	// itself runs. Refresh the process mirror from the loop's own fields
	// before judging presence (c.mu without r.mu).
	c.mu.Lock()
	hadProcSnapshot := c.proc != nil && !c.closed
	c.procMirror.Store(hadProcSnapshot)
	c.mu.Unlock()
	c.latchTreeWake()
	hadProc := hadProcSnapshot
	var procErr error
	// doLoop, not do: ordinary requests refuse a silent worker
	// (c.do), but its router loop services reqs like any loop, and a
	// silent descendant of an eligible root still retires here.
	ran := c.doLoop(func() {
		c.latchTreeWake()
		// Inside-loop recheck for the races between the pre-check
		// above and this loop step (actWith's board guard, in-loop):
		// never retire under a board route or migration fence.
		if c.boardRoute.Load() != nil {
			procErr = ErrConversationBusy
			return
		}
		if err := r.migrationAdmissionError(id); err != nil {
			procErr = err
			return
		}
		hadProc = c.proc != nil && !c.closedMirror.Load()
		if !hadProc && !c.retiredSummaryPending() && !c.retiringHolder() {
			// Truly asleep: no process to retire. Skip the evidence
			// call entirely so its compaction teardown (cut abandon,
			// pending-resume clears, watchdog stops) never touches a
			// sleeping node's held state; the latch above is the only
			// mark this node needed.
			return
		}
		procErr = c.stopProcessEvidence("")
	})
	if !ran {
		// The loop ended (close or park) under the cascade. Without a
		// live process to evidence this is a skip (or an exec stop);
		// a process we believed live is an honest process failure.
		switch {
		case execErr != nil:
		case hadProc:
			res.Failed = append(res.Failed, StopTreeFailure{ID: id, Stage: "process", Error: "conversation loop ended before its process could be stopped"})
		case hadExec:
			res.Stopped = append(res.Stopped, id)
		default:
			res.Skipped = append(res.Skipped, id)
		}
		return
	}
	if procErr != nil {
		res.Failed = append(res.Failed, StopTreeFailure{ID: id, Stage: "process", Error: procErr.Error()})
	}
	switch {
	case execErr != nil || procErr != nil:
		// Failed nodes are reported in failed, never as stopped.
	case hadProc || hadExec:
		res.Stopped = append(res.Stopped, id)
	default:
		res.Skipped = append(res.Skipped, id)
	}
}
