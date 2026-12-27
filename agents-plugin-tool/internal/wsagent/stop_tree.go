package wsagent

import (
	"errors"
	"net/http"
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
	curlLive, curlRel := r.fenceCurlJobsTree(ids)
	for id, n := range curlLive {
		f.live[id] += n
	}
	f.releases = append(f.releases, curlRel)
	return f
}
