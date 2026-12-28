package wsagent

import (
	"container/heap"
	"fmt"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// historicalExpiryIdle reports whether a settled open historical association
// is still quiet and eligible for normal child-waiting expiry. It preserves
// the retained holder identity and credentials and never treats them as work.
func historicalExpiryIdle(rec Record) bool {
	if !rec.historicalAssociation || rec.ClosedAt != "" || rec.handedOff() || rec.HandedOffAt != "" ||
		rec.Lead || rec.Parent == nil || rec.HolderID == "" || rec.HostPID != 0 ||
		rec.TurnOpen || rec.DurableTurn != nil || len(rec.DurableSteers) != 0 ||
		len(rec.DurableInboxClaims) != 0 || rec.PendingCompaction != nil || rec.QuotaContinuation != nil ||
		rec.BoardSidecarRequest != "" || rec.UnansweredInputs != nil || rec.CloseAfterReport ||
		rec.DeadBindingClosure != nil || rec.WSToolLoss != nil ||
		len(rec.Mail)+len(rec.Queued)+len(rec.Reports)+len(rec.Steered) != 0 {
		return false
	}
	mark := rec.Voided
	if rec.LastTurn != nil {
		mark = max(mark, rec.LastTurn.Mark)
	}
	if rec.Sends > mark {
		return false
	}
	return !historicalLegacyMailPending(rec)
}

func lastActiveSummary(s closedSummary) time.Time {
	for _, v := range []string{s.lastActiveAt, s.state.CreatedAt} {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t
		}
	}
	return time.Time{}
}

type historicalExpiryCandidate struct {
	id, root, key string
}

const (
	// historicalExpiryRetryBackoff bounds re-attempts of an overdue historical
	// worker deferred by a descendant/runtime transition or by a post-screen
	// failure (pending mailbox, peek error, cold read, registration lock, or
	// persist failure). It is a heap deadline checked by the existing
	// parked-expiry heartbeat, never a per-item timer. Descendant transitions
	// still move blocked ancestors back to the ready heap immediately so
	// leaf->ancestor progress stays immediate.
	historicalExpiryRetryBackoff = time.Hour
	// historicalExpiryPassBatch bounds candidate screening per sweep pass. A
	// sweep repeats passes while due ready candidates remain; deferred
	// failures move to the retry heap, so each due entry is attempted at most
	// once per sweep.
	historicalExpiryPassBatch = 64
)

// historicalExpiryEntry is the lightweight scheduling record for one
// historical worker eligible for child-waiting expiry. It lives independently
// of the bounded r.closed body cache; heap indices are -1 while absent or in
// flight in the current sweep pass.
type historicalExpiryEntry struct {
	id, root, key string
	active        time.Time
	retryAt       time.Time
	readyIndex    int
	retryIndex    int
}

type historicalExpiryReadyHeap []*historicalExpiryEntry

func (h historicalExpiryReadyHeap) Len() int { return len(h) }
func (h historicalExpiryReadyHeap) Less(i, j int) bool {
	if !h[i].active.Equal(h[j].active) {
		return h[i].active.Before(h[j].active)
	}
	return h[i].id < h[j].id
}
func (h historicalExpiryReadyHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].readyIndex = i
	h[j].readyIndex = j
}
func (h *historicalExpiryReadyHeap) Push(x any) {
	e := x.(*historicalExpiryEntry)
	e.readyIndex = len(*h)
	*h = append(*h, e)
}
func (h *historicalExpiryReadyHeap) Pop() any {
	old := *h
	n := len(old)
	e := old[n-1]
	old[n-1] = nil
	e.readyIndex = -1
	*h = old[:n-1]
	return e
}

type historicalExpiryRetryHeap []*historicalExpiryEntry

func (h historicalExpiryRetryHeap) Len() int { return len(h) }
func (h historicalExpiryRetryHeap) Less(i, j int) bool {
	if !h[i].retryAt.Equal(h[j].retryAt) {
		return h[i].retryAt.Before(h[j].retryAt)
	}
	return h[i].id < h[j].id
}
func (h historicalExpiryRetryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].retryIndex = i
	h[j].retryIndex = j
}
func (h *historicalExpiryRetryHeap) Push(x any) {
	e := x.(*historicalExpiryEntry)
	e.retryIndex = len(*h)
	*h = append(*h, e)
}
func (h *historicalExpiryRetryHeap) Pop() any {
	old := *h
	n := len(old)
	e := old[n-1]
	old[n-1] = nil
	e.retryIndex = -1
	*h = old[:n-1]
	return e
}

// historicalExpiryEligibleSummary is the summary-only eligibility screen for
// historical worker expiry. Runtime owners (resident, parked, transitioning)
// and descendant protection are checked separately while holding r.mu.
func historicalExpiryEligibleSummary(s closedSummary) bool {
	return s.historical && !s.retiredHistory && !retainedPiBackend(s.state.Backend) &&
		s.state.ClosedAt == "" && s.state.HandedOffAt == "" && !s.state.Lead &&
		s.state.Parent != nil && !s.historicalMailPending && !s.awaitingReport &&
		s.queuedCount == 0 && !s.archiveFacts.TurnOpen && s.archiveFacts.UnreadMail == 0
}

func (r *Runner) removeHistoricalExpiryEntryLocked(id string) {
	e, ok := r.historicalExpiry[id]
	if !ok {
		return
	}
	if e.readyIndex >= 0 {
		heap.Remove(&r.historicalExpiryReady, e.readyIndex)
		e.readyIndex = -1
	}
	if e.retryIndex >= 0 {
		heap.Remove(&r.historicalExpiryRetry, e.retryIndex)
		e.retryIndex = -1
	}
	delete(r.historicalExpiry, id)
}

func (r *Runner) scheduleHistoricalExpiryReadyLocked(e *historicalExpiryEntry) {
	if e.retryIndex >= 0 {
		heap.Remove(&r.historicalExpiryRetry, e.retryIndex)
		e.retryIndex = -1
	}
	e.retryAt = time.Time{}
	if e.readyIndex < 0 {
		heap.Push(&r.historicalExpiryReady, e)
	} else {
		heap.Fix(&r.historicalExpiryReady, e.readyIndex)
	}
}

func (r *Runner) scheduleHistoricalExpiryRetryLocked(e *historicalExpiryEntry, at time.Time) {
	if e.readyIndex >= 0 {
		heap.Remove(&r.historicalExpiryReady, e.readyIndex)
		e.readyIndex = -1
	}
	e.retryAt = at
	if e.retryIndex < 0 {
		heap.Push(&r.historicalExpiryRetry, e)
	} else {
		heap.Fix(&r.historicalExpiryRetry, e.retryIndex)
	}
}

// updateHistoricalExpiryLocked keeps the scheduled historical-worker set in
// sync with closedIndex writes. It never scans closedIndex or retained bodies.
// Caller holds r.mu.
func (r *Runner) updateHistoricalExpiryLocked(id string, s closedSummary) {
	active := lastActiveSummary(s)
	if !historicalExpiryEligibleSummary(s) || active.IsZero() {
		r.removeHistoricalExpiryEntryLocked(id)
		return
	}
	if r.historicalExpiry == nil {
		r.historicalExpiry = map[string]*historicalExpiryEntry{}
	}
	e, ok := r.historicalExpiry[id]
	if !ok {
		e = &historicalExpiryEntry{id: id, root: s.state.Root, key: s.wsKey, active: active, readyIndex: -1, retryIndex: -1}
		r.historicalExpiry[id] = e
		heap.Push(&r.historicalExpiryReady, e)
		return
	}
	changed := !e.active.Equal(active)
	e.root, e.key, e.active = s.state.Root, s.wsKey, active
	if e.readyIndex < 0 && e.retryIndex < 0 {
		// In flight in the current sweep pass; the sweep requeues or drops it.
		return
	}
	if changed || e.readyIndex >= 0 {
		r.scheduleHistoricalExpiryReadyLocked(e)
	}
}

// wakeHistoricalExpiryAncestorsLocked moves deferred historical ancestors back
// to the ready heap when a descendant lifecycle changes, so a due leaf still
// retires before its due ancestor without waiting for the retry backoff.
// Caller holds r.mu.
func (r *Runner) wakeHistoricalExpiryAncestorsLocked(parent *ParentRef) {
	if parent == nil || len(r.historicalExpiry) == 0 {
		return
	}
	seen := map[string]bool{}
	for parent != nil && parent.Kind == ParentConversation && !seen[parent.ReplyID] {
		id := parent.ReplyID
		seen[id] = true
		if e, ok := r.historicalExpiry[id]; ok && !e.retryAt.IsZero() {
			r.scheduleHistoricalExpiryReadyLocked(e)
		}
		s, ok := r.closedIndex[id]
		if !ok {
			return
		}
		parent = s.state.Parent
	}
}

// sweepHistoricalExpiry periodically retires due idle historical associations
// in place. It schedules only summary-eligible historical workers in deadline
// heaps, screens runtime ownership and guarded descendants under r.mu before
// any mailbox peek or body hydration, and repeats bounded passes while due
// ready candidates remain so a due leaf retires before its due historical
// ancestor and a wholly blocked batch cannot starve later ready rows.
func (r *Runner) sweepHistoricalExpiry() {
	if !r.startupReady() {
		return
	}
	r.retryHistoricalWatches()
	now := r.opts.Now()
	expiry := r.childWaitingExpiry()
	for {
		candidates := r.dueHistoricalExpiryCandidates(now, expiry)
		if len(candidates) == 0 {
			return
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].id < candidates[j].id })
		for _, candidate := range candidates {
			if !r.retireDueHistorical(candidate, now, expiry) {
				r.deferHistoricalExpiryCandidate(candidate.id, now)
			}
		}
	}
}

// deferHistoricalExpiryCandidate backs a candidate that failed after summary
// screening off to the retry heap so later ready rows make progress and sweeps
// before its retry deadline perform no mailbox peeks or record I/O.
func (r *Runner) deferHistoricalExpiryCandidate(id string, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.historicalExpiry[id]; ok && e.readyIndex < 0 && e.retryIndex < 0 {
		r.scheduleHistoricalExpiryRetryLocked(e, now.Add(historicalExpiryRetryBackoff))
	}
}

func (r *Runner) dueHistoricalExpiryCandidates(now time.Time, expiry time.Duration) []historicalExpiryCandidate {
	cutoff := now.Add(-expiry)
	r.mu.Lock()
	defer r.mu.Unlock()
	for len(r.historicalExpiryRetry) > 0 {
		e := r.historicalExpiryRetry[0]
		if e.retryAt.After(now) {
			break
		}
		r.scheduleHistoricalExpiryReadyLocked(e)
	}
	var candidates []historicalExpiryCandidate
	for len(candidates) < historicalExpiryPassBatch && len(r.historicalExpiryReady) > 0 {
		e := r.historicalExpiryReady[0]
		if e.active.After(cutoff) {
			break
		}
		if r.historicalExpiry[e.id] != e {
			heap.Pop(&r.historicalExpiryReady)
			continue
		}
		heap.Pop(&r.historicalExpiryReady)
		if r.convs[e.id] != nil || r.parked[e.id] || r.unparking[e.id] != nil || r.expiring[e.id] != nil ||
			r.historicalDescendantBlocksLocked(e.id) {
			r.scheduleHistoricalExpiryRetryLocked(e, now.Add(historicalExpiryRetryBackoff))
			continue
		}
		candidates = append(candidates, historicalExpiryCandidate{id: e.id, root: e.root, key: e.key})
	}
	return candidates
}

func (r *Runner) historicalMailboxProtected(root, key string) bool {
	peeker, ok := r.opts.Mail.(MailPeeker)
	if !ok {
		return false
	}
	senders, err := peeker.PeekMailSenders(root, key)
	return err != nil || len(senders) > 0
}

// historicalDescendantBlocksLocked reports whether a historical record still
// has any open/live descendant (resident, parked, claimed, or another open
// historical child) or reserved spawn. Closed bridges are followed only to
// find open descendants beneath them. Caller holds r.mu.
func (r *Runner) historicalDescendantBlocksLocked(id string) bool {
	queue := []ParentRef{safeStopParent(id, false), safeStopParent(id, true)}
	seenRef := map[ParentRef]bool{}
	seenChild := map[string]bool{id: true}
	for i := 0; i < len(queue); i++ {
		parent := queue[i]
		if seenRef[parent] {
			continue
		}
		seenRef[parent] = true
		if r.pendingSpawns[parent] > 0 {
			return true
		}
		for child := range r.childrenIndex[parent] {
			if seenChild[child] {
				continue
			}
			seenChild[child] = true
			if r.convs[child] != nil || r.parked[child] || r.unparking[child] != nil || r.expiring[child] != nil {
				return true
			}
			if summary, ok := r.closedIndex[child]; ok {
				if summary.historical && !summary.retiredHistory &&
					summary.state.ClosedAt == "" && summary.state.HandedOffAt == "" {
					return true
				}
				if summary.state.ClosedAt != "" || summary.retiredHistory || summary.historical {
					queue = append(queue,
						safeStopParent(child, false), safeStopParent(child, true))
				}
				continue
			}
			if rec, ok := r.closedRecordLocked(child); ok && rec.ClosedAt != "" {
				queue = append(queue,
					safeStopParent(child, rec.Lead), safeStopParent(child, !rec.Lead))
			}
		}
	}
	return false
}

// claimHistoricalExpiryLocked fences a runtime retirement against wake/unpark
// and archive transitions. Caller holds r.mu.
func (r *Runner) claimHistoricalExpiryLocked(id string) chan struct{} {
	ch := make(chan struct{})
	if r.unparking == nil {
		r.unparking = map[string]chan struct{}{}
	}
	r.unparking[id] = ch
	if r.expiring == nil {
		r.expiring = map[string]chan struct{}{}
	}
	r.expiring[id] = ch
	if r.convGen == nil {
		r.convGen = map[string]uint64{}
	}
	r.convGen[id]++
	return ch
}

// releaseHistoricalExpiryLocked removes the claim and wakes waiters. Caller
// holds r.mu.
func (r *Runner) releaseHistoricalExpiryLocked(id string, ch chan struct{}) {
	if r.unparking[id] == ch {
		delete(r.unparking, id)
	}
	if r.expiring[id] == ch {
		delete(r.expiring, id)
	}
	close(ch)
}

// persistHistoricalExpiredRecord closes rec in place while preserving holder
// identity, credentials, unknown members, and raw transcripts. The durable
// stopped-exit registration row is intentionally left untouched.
func (r *Runner) persistHistoricalExpiredRecord(rec Record, now time.Time) (Record, bool) {
	closed := rec
	stampClosed(&closed, now)
	staged := closed.undeliveredStagedIDs()
	clearTransientQueues(&closed)
	dropped := withoutStagedIDs(staged, closed.undeliveredStagedIDs())
	closed.historicalAssociation = false
	closed.retiredHistory = false
	dir := wsdashboard.SessionDir(r.opts.Dir, closed.ReplyID)
	if err := r.persistAgentRecord(dir, closed); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: historical expiry record write: %v\n", closed.ReplyID, err)
		return Record{}, false
	}
	r.discardUnclaimedStaged(closed.ReplyID, wsinbox.Dir(dir), dropped)
	return closed, true
}

// retireHistoricalExpiredAtStart retires a due startup historical association
// in place without creating a loop or touching its registration row.
func (r *Runner) retireHistoricalExpiredAtStart(rec Record) bool {
	closed, ok := r.persistHistoricalExpiredRecord(rec, r.opts.Now())
	if !ok {
		return false
	}
	r.loadClosed(closed)
	r.notify(closed.ReplyID, closed.Root)
	return true
}

// retireDueHistorical revalidates and retires one targeted due historical
// association. Disk I/O and mailbox peeks run outside r.mu.
func (r *Runner) retireDueHistorical(candidate historicalExpiryCandidate, now time.Time, expiry time.Duration) bool {
	r.mu.Lock()
	current, still := r.closedIndex[candidate.id]
	blocked := r.closing || !still || !current.historical || current.retiredHistory ||
		retainedPiBackend(current.state.Backend) || current.state.ClosedAt != "" ||
		current.state.HandedOffAt != "" || current.historicalMailPending ||
		r.convs[candidate.id] != nil || r.parked[candidate.id] ||
		r.unparking[candidate.id] != nil || r.expiring[candidate.id] != nil ||
		r.historicalDescendantBlocksLocked(candidate.id)
	r.mu.Unlock()
	if blocked {
		return false
	}
	if r.historicalMailboxProtected(candidate.root, candidate.key) {
		return false
	}
	rec, rev, ok := r.loadClosedRecordWithRev(candidate.id)
	if !ok || rec.ReplyID != candidate.id || !historicalExpiryIdle(rec) {
		return false
	}
	at := lastActive(rec)
	if at.IsZero() || now.Sub(at) < expiry {
		return false
	}
	r.mu.Lock()
	latest, present := r.closedIndex[candidate.id]
	if r.closing || !present || !latest.historical || latest.retiredHistory ||
		latest.openGen != rec.OpenGen || latest.state.ClosedAt != rec.ClosedAt ||
		latest.state.HandedOffAt != rec.HandedOffAt || latest.rev != rev ||
		latest.holderID != rec.HolderID || latest.historicalMailPending ||
		r.convs[candidate.id] != nil || r.parked[candidate.id] ||
		r.unparking[candidate.id] != nil || r.expiring[candidate.id] != nil ||
		r.historicalDescendantBlocksLocked(candidate.id) {
		r.mu.Unlock()
		return false
	}
	ch := r.claimHistoricalExpiryLocked(candidate.id)
	stop := r.parkStop[candidate.id]
	delete(r.parkStop, candidate.id)
	r.mu.Unlock()
	// The expiry claim fences later removals. Drain only a mutation that
	// already passed its ownership check before taking the registration lock.
	dir := wsdashboard.SessionDir(r.opts.Dir, candidate.id)
	if slot := r.permissionSlotIfPresent(candidate.id, dir); slot != nil {
		slot.grantRendezvous.Lock()
		slot.grantRendezvous.Unlock()
	}
	if stop != nil {
		stop()
	}

	rearm := func() {
		r.mu.Lock()
		r.releaseHistoricalExpiryLocked(candidate.id, ch)
		r.mu.Unlock()
		r.watchHistorical(historicalWatchTarget{id: candidate.id, root: rec.Root, key: rec.WSKey})
	}
	unlock, err := wsdashboard.LockRegistration(r.opts.Dir, candidate.id)
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: historical expiry registration lock: %v\n", candidate.id, err)
		rearm()
		return false
	}
	recheck := func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		current, still := r.closedIndex[candidate.id]
		return !r.closing && still && current.historical && !current.retiredHistory &&
			current.openGen == rec.OpenGen && current.state.ClosedAt == rec.ClosedAt &&
			current.state.HandedOffAt == rec.HandedOffAt && current.rev == rev &&
			current.holderID == rec.HolderID && !current.historicalMailPending &&
			r.convs[candidate.id] == nil && !r.parked[candidate.id] &&
			r.unparking[candidate.id] == ch && r.expiring[candidate.id] == ch &&
			!r.historicalDescendantBlocksLocked(candidate.id)
	}
	if !recheck() {
		unlock()
		rearm()
		return false
	}
	if r.historicalMailboxProtected(candidate.root, candidate.key) {
		unlock()
		rearm()
		return false
	}
	if !recheck() {
		unlock()
		rearm()
		return false
	}
	closed, ok := r.persistHistoricalExpiredRecord(rec, now)
	if !ok {
		unlock()
		rearm()
		return false
	}
	r.loadClosed(closed)
	r.releaseGrantRemovalNotices(candidate.id, dir, closed.OpenGen)
	r.mu.Lock()
	r.releaseHistoricalExpiryLocked(candidate.id, ch)
	r.mu.Unlock()
	unlock()
	r.releaseParent(candidate.id)
	r.notify(closed.ReplyID, closed.Root)
	return true
}
