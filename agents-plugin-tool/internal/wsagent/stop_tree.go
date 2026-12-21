package wsagent

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"

	"github.com/kang-sw/devenv/internal/wsinbox"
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
//     A binding without a source (BindExecJobs(nil) after
//     ExpectExecJobs) settles no jobs: after fence/settle each operation
//     reads the holder snapshot once (degradedTreeExecUnknown) and
//     reports matched exec holders — whose origin the holder session
//     never records — as failed exec stages, never stopping them.
//   - Admission fences are independent refcounts under r.mu (treeFences
//     for spawns) and inside execjob.Hosted (FenceAgentOwners) plus a
//     web-research refcount. resumeMu is never held: a spawn settling on
//     failure calls CloseConversation, which needs resumeMu, and
//     completion notices need the runner's liveness reads. Each release
//     lifts only its own holds, so overlapping tree stops and a close
//     keep each other's fences; the permanent all-origin close fence is
//     untouched here.
//   - Settlement waits (pendingSpawns reservations and a published
//     child's spawnPending initial send) hold no lock at all, wake on
//     the spawnChangeC broadcast (allocated and broadcast only while a
//     settlement waits), and abort on the runner's shutdown seams
//     (quit / stopping / startCtx) so a stop never hangs a daemon close;
//     the operation's fences release on that exit too. A spawn arriving
//     while its parent is fenced is refused outright (reserveParentSlot)
//     rather than parked: its caller may be a callback the cascade is
//     settling, and parking it could deadlock the stop.
//   - A wake barrier (Runner.treeBarriers, mirrored lock-free per conv)
//     bars processless starts on the whole fenced subtree for the whole
//     operation, not just from each node's retirement on: genuine input
//     admitted meanwhile (Send, a committed page write, a scheduled
//     prompt, fresh mailbox mail) is kept and sealed fresh, automatic
//     work (exec notices, system notices, child reports) is not, and
//     the release that drops the last hold wakes exactly the sealed
//     deliveries after every other fence has lifted.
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
	id string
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
			out = append(out, treeStopNode{id: cid})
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

// hasLiveTree reports the (6161) hold predicate from memory only: a
// ParentRef descendant with a live process (procMirror, so no c.mu is
// taken under r.mu) or an in-flight processless start past the tree
// barrier check (procStarting — a start that passed that check before
// a fence installed publishes after any procMirror-only check), a
// pending spawn reservation under the root or any descendant, or a
// running agent-origin exec job (the liveAgent mirror,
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
		if c := r.convs[id]; c != nil && (c.procMirror.Load() || c.procStarting.Load() > 0) {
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

// broadcastSpawnChangeLocked wakes spawn-settlement waiters. Caller
// holds r.mu. With no waiter it is a no-op: ordinary reservations and
// releases neither allocate the channel nor broadcast on it; the first
// settlement waiter's capture creates it.
func (r *Runner) broadcastSpawnChangeLocked() {
	if r.spawnWaiters == 0 || r.spawnChangeC == nil {
		return
	}
	close(r.spawnChangeC)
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

// errTreeWakeBarrier refuses a processless start while a tree stop bars
// the conversation. Callers that retry on a later wake (the barrier
// release re-signals) treat it like a shutdown deferral: the input stays
// held and nothing settles.
var errTreeWakeBarrier = errors.New("the session tree is stopping; a process start is deferred until it settles")

// settleTreeSpawns waits until no spawn reservation is in flight under
// root's subtree, no in-flight processless start (procStarting) is
// past the barrier check under the subtree, and no resident subtree
// conversation still owes its spawnPending initial send. It holds no
// lock while waiting; a spawn
// that reserved before the fence publishes or releases here, and one
// that arrives after the fence is refused by reserveParentSlot instead,
// so the pending count always drains. The caller recollects afterwards.
// The wait registers as a spawnWaiter (the only path that allocates or
// broadcasts spawnChangeC) and aborts on the runner's shutdown seams:
// quit (Close), stopping (BeginShutdown) and the start context
// BeginShutdown cancels. An abort returns errRunnerStopping and the
// caller releases every fence it holds.
func (r *Runner) settleTreeSpawns(root string) error {
	r.mu.Lock()
	r.spawnWaiters++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.spawnWaiters--
		if r.spawnWaiters == 0 {
			r.spawnChangeC = nil
		}
		r.mu.Unlock()
	}()
	for {
		if err := r.treeSettleInterrupted(); err != nil {
			return err
		}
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
				if c.procStarting.Load() > 0 {
					pending = true
				}
			}
		}
		wait := r.spawnChangeChanLocked()
		r.mu.Unlock()
		if pending {
			if err := r.waitSpawnChange(wait); err != nil {
				return err
			}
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
			return nil
		}
		if err := r.waitSpawnChange(wait); err != nil {
			return err
		}
	}
}

// treeSettleInterrupted reports the runner's shutdown seams without
// blocking: BeginShutdown's stopping flag, Close's quit channel.
func (r *Runner) treeSettleInterrupted() error {
	if r.stopping.Load() {
		return errRunnerStopping
	}
	if r.quit != nil {
		select {
		case <-r.quit:
			return errRunnerStopping
		default:
		}
	}
	return nil
}

// waitSpawnChange waits for one settlement broadcast or a shutdown seam
// (quit, or the start context BeginShutdown cancels; nil on runners
// built without one, where that case never fires).
func (r *Runner) waitSpawnChange(wait chan struct{}) error {
	var startDone <-chan struct{}
	if r.startCtx != nil {
		startDone = r.startCtx.Done()
	}
	select {
	case <-wait:
		return nil
	case <-r.quit:
		return errRunnerStopping
	case <-startDone:
		return errRunnerStopping
	}
}

// fenceTreeWakeLocked installs this operation's wake-barrier holds for
// ids and their resident conversations' mirrors. Caller holds r.mu.
func (r *Runner) fenceTreeWakeLocked(ids []string) {
	if r.treeBarriers == nil {
		r.treeBarriers = map[string]int{}
	}
	for _, id := range ids {
		r.treeBarriers[id]++
		if c := r.convs[id]; c != nil {
			c.treeBarrier.Add(1)
		}
	}
}

// unfenceTreeWake lifts only this operation's barrier holds. The release
// that drops an id's last hold wakes its sealed fresh deliveries (see
// wakeAfterTreeBarrier) after r.mu is released; callers lift the spawn
// and exec fences first so a woken conversation may spawn and run exec
// at once.
func (r *Runner) unfenceTreeWake(ids []string) {
	var wake []*conv
	r.mu.Lock()
	for _, id := range ids {
		n := r.treeBarriers[id]
		if n <= 1 {
			delete(r.treeBarriers, id)
		} else {
			r.treeBarriers[id] = n - 1
		}
		c := r.convs[id]
		if c == nil {
			continue
		}
		if c.treeBarrier.Add(-1) == 0 && n <= 1 {
			wake = append(wake, c)
		}
	}
	r.mu.Unlock()
	for _, c := range wake {
		c.wakeAfterTreeBarrier()
	}
}

// noteTreeFreshInputLocked records a genuine input admission against the
// tree-stop wake boundary. Caller holds c.mu (as every admission path
// does). While a barrier bars this conversation the input is kept in the
// inbox and sealed fresh for the release wake; without one it is the
// fresh wake itself and clears the latch before the caller's signal.
// Automatic work never calls this: exec completion notices, system
// notices and child reports stay residual behind the latch.
func (c *conv) noteTreeFreshInputLocked() {
	if c.treeBarrier.Load() > 0 {
		c.treeFreshSeq.Add(1)
		if c.treeBarrier.Load() == 0 {
			// The release raced this admission: its wake may already
			// have evaluated treeWakeDue before the seal landed, so
			// this admission is the fresh wake itself. Clearing the
			// latch here (every caller signals the loop next) closes
			// the lost wake; a release wake still pending re-checks
			// the same seals and signals again harmlessly.
			c.treeWakeLatched.Store(false)
		}
		return
	}
	c.treeWakeLatched.Store(false)
}

// deferTreeWake records a wake refused by the tree barrier. The caller
// observed the barrier positive; the store is followed by a re-check
// because the release wake may already have consumed (swapped) the
// deferred mark before this store landed, which would strand the held
// input until an unrelated signal. Re-signaling on a zero barrier
// closes that gap: a still-pending release wake swaps and signals
// again, and a latched conversation keeps its residual behind the
// latch (kickInput re-checks it) while sealed fresh work clears the
// latch through noteTreeFreshInputLocked's own re-check.
func (c *conv) deferTreeWake() {
	c.treeWakeDeferred.Store(true)
	if c.treeBarrier.Load() == 0 {
		c.signalInbox()
	}
}

// wakeAfterTreeBarrier runs on the barrier release that dropped this
// conversation's last hold (no lock held): if genuine work arrived
// while barred, or after the latch, clear the latch and signal the loop
// so the held input starts its process now. Residual held work (the
// latch's whole purpose) is not woken.
func (c *conv) wakeAfterTreeBarrier() {
	deferred := c.treeWakeDeferred.Swap(false)
	if deferred && !c.treeWakeLatched.Load() {
		// A transient barrier (e.g. a safe-only fence over a sleeping
		// child that was never retired or latched) refused this wake:
		// re-signal it now instead of stranding its held input until
		// an unrelated signal. Latched retirements keep their work
		// residual behind treeWakeDue below.
		c.signalInbox()
		return
	}
	if !c.treeWakeDue() {
		return
	}
	c.treeWakeLatched.Store(false)
	c.treeWakeFreshPending.Store(false)
	c.signalInbox()
}

// treeWakeDue reports whether sealed fresh work is still pending: a
// genuine inbox entry or queued input that no delivery consumed, or
// claimed mail owed by a barrier/post-latch seal. The scan of what
// actually remains keeps a consumed fresh delivery from resurrecting
// residual notices behind it.
func (c *conv) treeWakeDue() bool {
	pendingAtLatch := c.treeWakeFreshPending.Load()
	fresh := c.treeFreshSeq.Load()
	inboxDue := fresh > c.treeFreshConsumed.Load() &&
		(pendingAtLatch || fresh > c.treeFreshAtLatch.Load())
	mailFresh := c.treeMailFreshSeq.Load()
	mailDue := (c.treeWakeLatched.Load() && c.treeWakeFreshMail()) ||
		(mailFresh > 0 && mailFresh > c.treeMailConsumedSeq.Load() &&
			(pendingAtLatch || mailFresh > c.treeMailFreshAtLatch.Load()))
	if !inboxDue && !mailDue {
		return false
	}
	if held, err := wsinbox.Held(c.inbox); err == nil {
		for _, rec := range held {
			if rec.Entry.EventID == "" && !rec.Entry.SystemNotice {
				return true
			}
		}
	}
	c.mu.Lock()
	hasMail := len(c.rec.Mail) > 0
	hasQueued := len(c.rec.Queued) > 0
	c.mu.Unlock()
	if mailDue && hasMail {
		return true
	}
	// Queued inputs are drained genuine work waiting behind a command;
	// the fresh seal above is what keeps a queued exec notice (never
	// sealed) from waking alone here.
	return inboxDue && hasQueued
}

// treeExecFence is one StopTree operation's agent-exec fence: the
// origin-aware hosted fence plus the web-research refcount fence, with
// their combined live snapshot at fence time.
type treeExecFence struct {
	src         treeExecJobs // nil when unbound-without-store or unsupported
	unsupported bool
	live        map[string]int
	// unknown counts, per owner, exec holders a predecessor left on a
	// degraded bound-nil daemon (see stop_tree_unavailable.go): their
	// origin is unclassifiable, so they are reported, never stopped.
	// Filled once per operation after fence/settle; nil otherwise.
	unknown  map[string]int
	releases []func()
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
