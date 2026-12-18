package wsagent

import (
	"fmt"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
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
		rec.DeadBindingClosure != nil ||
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

// sweepHistoricalExpiry periodically retires due idle historical associations
// in place. It screens only lightweight closed summaries under r.mu, peeks and
// hydrates only targeted candidates outside r.mu, and repeats passes so a due
// leaf retires before its due historical ancestor.
func (r *Runner) sweepHistoricalExpiry() {
	if !r.startupReady() {
		return
	}
	now := r.opts.Now()
	expiry := r.childWaitingExpiry()
	for {
		candidates := r.dueHistoricalExpiryCandidates(now, expiry)
		if len(candidates) == 0 {
			return
		}
		progress := false
		for _, candidate := range candidates {
			if r.retireDueHistorical(candidate, now, expiry) {
				progress = true
			}
		}
		if !progress {
			return
		}
	}
}

func (r *Runner) dueHistoricalExpiryCandidates(now time.Time, expiry time.Duration) []historicalExpiryCandidate {
	r.mu.Lock()
	defer r.mu.Unlock()
	var candidates []historicalExpiryCandidate
	for id, s := range r.closedIndex {
		if !s.historical || s.retiredHistory || s.state.Backend == BackendPi ||
			s.state.ClosedAt != "" || s.state.HandedOffAt != "" || s.state.Lead || s.state.Parent == nil ||
			s.historicalMailPending || s.awaitingReport || s.queuedCount != 0 ||
			s.archiveFacts.TurnOpen || s.archiveFacts.UnreadMail != 0 ||
			r.convs[id] != nil || r.parked[id] || r.unparking[id] != nil || r.expiring[id] != nil {
			continue
		}
		at := lastActiveSummary(s)
		if at.IsZero() || now.Sub(at) < expiry {
			continue
		}
		candidates = append(candidates, historicalExpiryCandidate{id: id, root: s.state.Root, key: s.wsKey})
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].id < candidates[j].id })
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
	clearTransientQueues(&closed)
	closed.historicalAssociation = false
	closed.retiredHistory = false
	dir := wsdashboard.SessionDir(r.opts.Dir, closed.ReplyID)
	if err := r.persistAgentRecord(dir, closed); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: historical expiry record write: %v\n", closed.ReplyID, err)
		return Record{}, false
	}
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
	current, still := r.closedIndex[candidate.id]
	if r.closing || !still || !current.historical || current.retiredHistory ||
		current.openGen != rec.OpenGen || current.state.ClosedAt != rec.ClosedAt ||
		current.state.HandedOffAt != rec.HandedOffAt || current.rev != rev ||
		current.holderID != rec.HolderID || current.historicalMailPending ||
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
	r.mu.Lock()
	r.releaseHistoricalExpiryLocked(candidate.id, ch)
	r.mu.Unlock()
	unlock()
	r.releaseParent(candidate.id)
	r.notify(closed.ReplyID, closed.Root)
	return true
}
