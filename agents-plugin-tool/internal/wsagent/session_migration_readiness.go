package wsagent

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

var errSessionMigrationDisabled = errors.New("session migration is disabled")

// beginSessionMigration reserves id as having an active migration in flight
// under r.mu. Returns false when the runner is closing or id is already
// undergoing migration.
func (r *Runner) beginSessionMigration(id string) bool {
	_, ok := r.beginSessionMigrationHolding(id, false)
	return ok
}

// beginSessionMigrationHolding reserves id like beginSessionMigration and,
// when hold is set, installs the migration hold on id's resident conversation
// in the same r.mu critical section, so no turn kick or mail drain can start
// on the source once the reservation is visible. It answers the held
// conversation (nil when hold is unset or id has no resident conversation);
// the caller releases that hold on abort before endSessionMigration.
func (r *Runner) beginSessionMigrationHolding(id string, hold bool) (*conv, bool) {
	if r == nil || id == "" {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return nil, false
	}
	if _, busy := r.migrating[id]; busy {
		return nil, false
	}
	if r.migrating == nil {
		r.migrating = make(map[string]struct{})
	}
	r.migrating[id] = struct{}{}
	if !hold {
		return nil, true
	}
	c := r.convs[id]
	if c != nil {
		c.migrationHold.Store(true)
	}
	return c, true
}

// endSessionMigration releases the in-flight migration reservation for id.
func (r *Runner) endSessionMigration(id string) {
	if r == nil || id == "" {
		return
	}
	r.mu.Lock()
	delete(r.migrating, id)
	r.mu.Unlock()
}

// SessionMigrationReadiness inspects sourceReplyID without changing it:
// eligibility (an open, top-level, non-companion hosted lead that no Move
// retired), Clone's snapshot boundary and Move's active-resource guard.
// An unknown session answers Eligible=false, Ineligible=MigrationUnknown
// and a nil error; an error means the bridge is disabled or inspection failed.
func (r *Runner) SessionMigrationReadiness(ctx context.Context, sourceReplyID string) (wsdashboard.SessionMigrationReadiness, error) {
	return r.migrationReadiness(ctx, sourceReplyID)
}

// migrationReadiness is the core readiness evaluator. External preflight calls
// treat an in-flight migration for id as BlockTransition; an execute path that
// already holds beginSessionMigration(id) uses migrationReadinessExcludingSelf.
func (r *Runner) migrationReadiness(ctx context.Context, id string) (wsdashboard.SessionMigrationReadiness, error) {
	return r.evaluateMigrationReadiness(ctx, id, false, nil)
}

func (r *Runner) migrationReadinessExcludingSelf(ctx context.Context, id string) (wsdashboard.SessionMigrationReadiness, error) {
	return r.evaluateMigrationReadiness(ctx, id, true, nil)
}

func (r *Runner) evaluateMigrationReadiness(ctx context.Context, id string, ignoreSelfMigrating bool, baseline *migrationTurnSnap) (wsdashboard.SessionMigrationReadiness, error) {
	if r == nil || r.opts.SessionMigration == nil {
		return wsdashboard.SessionMigrationReadiness{}, errSessionMigrationDisabled
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return wsdashboard.SessionMigrationReadiness{}, err
	}

	id = strings.TrimSpace(id)
	res := wsdashboard.SessionMigrationReadiness{SourceReplyID: id}
	if id == "" {
		res.Ineligible = wsdashboard.MigrationUnknown
		return res, nil
	}

	_, hasRedirect, err := r.lookupSessionRedirect(id)
	if err != nil {
		return res, err
	}

	r.mu.Lock()
	c := r.convs[id]
	closedRec, inClosed := r.closedRecordLocked(id)
	parked := r.parked[id]
	unparking := r.unparking[id] != nil
	expiring := r.expiring[id] != nil
	closing := r.closing
	_, migrating := r.migrating[id]
	r.mu.Unlock()

	var rec Record
	var convClosed bool
	if c != nil {
		c.mu.Lock()
		rec, convClosed = c.rec, c.closed
		c.mu.Unlock()
	} else if inClosed {
		rec = closedRec
	}

	res.SourceRoot = rec.Root
	res.Label = r.leadLabelOf(rec)

	// Eligibility order:
	// 1. retired by Move (redirect index or Record.RetiredNonRecoverable)
	// 2. unknown (absent from resident, closed, parked, and unparking state)
	// 3. closed or handed off
	// 4. child conversation (spawned or card-bound)
	// 5. companion / mini / web-research-only
	// 6. non-lead or foreign (terminal-owned) session
	if hasRedirect || rec.RetiredNonRecoverable {
		res.Ineligible = wsdashboard.MigrationRetired
		return res, nil
	}
	if c == nil && !inClosed && !parked && !unparking {
		res.Ineligible = wsdashboard.MigrationUnknown
		return res, nil
	}
	if convClosed || rec.ClosedAt != "" || rec.handedOff() || (c == nil && !parked && !unparking) {
		res.Ineligible = wsdashboard.MigrationClosed
		return res, nil
	}
	if rec.Parent != nil || r.isChildRecord(rec) {
		res.Ineligible = wsdashboard.MigrationChild
		return res, nil
	}
	if rec.CompanionRole != "" || rec.MiniOwnerReplyID != "" || rec.WebResearchOnly {
		res.Ineligible = wsdashboard.MigrationCompanion
		return res, nil
	}
	if !rec.Lead || (c != nil && c.isForeign()) {
		res.Ineligible = wsdashboard.MigrationNotHosted
		return res, nil
	}

	// Read loop-owned fields strictly inside the conversation's actor loop.
	var (
		loopClosed, loopRetired             bool
		convHeld, convHeldExec, loopSteered int
		convApprovals                       []ApprovalRequest
		cloneBlockers                       []wsdashboard.SessionMigrationBlocker
		work                                migrationHarnessWork
	)
	transition := unparking || expiring || closing || (!ignoreSelfMigrating && migrating)
	loopAlive := true
	if c != nil {
		ran := make(chan struct{})
		select {
		case c.reqs <- func() {
			defer close(ran)
			defer c.syncLoopBusy()
			c.mu.Lock()
			rec = c.rec
			loopClosed = c.closed || c.parkedOut || c.rec.ClosedAt != "" || c.rec.handedOff()
			loopRetired = c.rec.RetiredNonRecoverable
			convHeld, convHeldExec = c.held, c.heldExec
			convApprovals = slices.Clone(c.approvals)
			cloneBlockers = c.snapshotBlockersLocked(nil, transition)
			work = c.migrationHarnessWorkLocked()
			if baseline != nil {
				*baseline = c.migrationTurnSnapLocked()
			}
			c.mu.Unlock()
			loopSteered = len(c.steered)
		}:
			<-ran
		case <-c.done:
			loopAlive = false
		case <-ctx.Done():
			return wsdashboard.SessionMigrationReadiness{}, ctx.Err()
		}
	} else {
		// Non-resident (parked/unparking) conversation: never dereference c.
		cloneBlockers = snapshotBlockers(rec.TurnOpen || rec.DurableTurn != nil, pendingCompactionInFlight(rec.PendingCompaction), false, true)
	}

	if !loopAlive || loopClosed {
		if loopRetired || r.RetiredByMove(id) {
			res.Ineligible = wsdashboard.MigrationRetired
		} else {
			res.Ineligible = wsdashboard.MigrationClosed
		}
		return res, nil
	}
	if c != nil && c.isForeign() {
		res.Ineligible = wsdashboard.MigrationNotHosted
		return res, nil
	}

	res.SourceRoot = rec.Root
	res.Label = r.leadLabelOf(rec)
	res.Eligible = true

	// Move blockers = every Clone blocker plus active-resource guards, in
	// canonical constant declaration order.
	moveBlockers := slices.Clone(cloneBlockers)

	if len(convApprovals) > 0 {
		items := make([]string, 0, len(convApprovals))
		for _, a := range convApprovals {
			name := strings.TrimSpace(a.Tool)
			if name == "" {
				name = a.ID
			}
			items = append(items, name)
		}
		moveBlockers = append(moveBlockers, wsdashboard.SessionMigrationBlocker{
			Kind:  wsdashboard.BlockApprovals,
			Count: len(convApprovals),
			Items: items,
		})
	}

	// Claimed mail transfers with the Move. Turn input cannot transfer.
	untransferableMail := len(rec.Queued) +
		len(rec.DurableInboxClaims) +
		len(rec.DurableSteers) +
		len(rec.Reports) +
		max(len(rec.Steered), loopSteered) +
		convHeld +
		convHeldExec +
		r.activeCollectionHoldCount(id)
	if rec.DurableTurn != nil {
		untransferableMail++
	}
	if untransferableMail > 0 {
		moveBlockers = append(moveBlockers, wsdashboard.SessionMigrationBlocker{
			Kind:  wsdashboard.BlockMail,
			Count: untransferableMail,
		})
	}

	if err := r.opts.SessionMigration.CheckMoveMail(ctx, id, len(rec.Mail)); err != nil {
		if !errors.Is(err, ErrMoveMailCapacity) {
			return wsdashboard.SessionMigrationReadiness{}, err
		}
		moveBlockers = append(moveBlockers, wsdashboard.SessionMigrationBlocker{Kind: wsdashboard.BlockMailCapacity})
	}

	descendants := r.DescendantIDs(id)
	moveBlockers = r.appendMigrationWorkBlockers(moveBlockers, id, descendants, work)

	keys := r.migrationWorktreeKeys(rec, descendants)
	leased, err := r.opts.SessionMigration.LeasedWorktrees(ctx, rec.Root, keys)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return wsdashboard.SessionMigrationReadiness{}, ctxErr
	}
	if err != nil {
		var uncertain *MigrationLeaseUncertainError
		if !errors.As(err, &uncertain) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return wsdashboard.SessionMigrationReadiness{}, err
		}
		moveBlockers = append(moveBlockers, wsdashboard.SessionMigrationBlocker{Kind: wsdashboard.BlockWorktree})
	}
	if len(leased) > 0 {
		items := slices.Clone(leased)
		slices.Sort(items)
		moveBlockers = append(moveBlockers, wsdashboard.SessionMigrationBlocker{
			Kind:  wsdashboard.BlockWorktree,
			Count: len(items),
			Items: items,
		})
	}

	res.CloneBlockers = cloneBlockers
	res.MoveBlockers = moveBlockers
	res.CloneReady = res.Eligible && len(cloneBlockers) == 0
	res.MoveReady = res.Eligible && len(moveBlockers) == 0
	return res, nil
}

// snapshotBlockersLocked checks the actor-owned snapshot boundary under c.mu.
// A generation comparison also catches work that began and ended between checks.
func (c *conv) snapshotBlockersLocked(prior *migrationTurnSnap, transition bool) []wsdashboard.SessionMigrationBlocker {
	rec := &c.rec
	turn := c.turn || rec.TurnOpen || rec.DurableTurn != nil || c.wrapHold || c.quotaInjecting
	compacting := c.cmpActive || c.compacting || c.compactCommand || c.compactPending != nil ||
		c.summaryPending != nil || pendingCompactionInFlight(rec.PendingCompaction)
	if prior != nil {
		turn = turn || prior.changedLocked(c)
		compacting = compacting || prior.compactionChangedLocked(c)
	}
	return snapshotBlockers(turn, compacting, c.holding || c.boardRoute.Load() != nil,
		transition || c.starting || c.replaying || c.spawning || c.expiring || c.quitting)
}

func snapshotBlockers(turn, compacting, holding, transition bool) []wsdashboard.SessionMigrationBlocker {
	var blockers []wsdashboard.SessionMigrationBlocker
	if turn {
		blockers = append(blockers, wsdashboard.SessionMigrationBlocker{Kind: wsdashboard.BlockTurn})
	}
	if compacting {
		blockers = append(blockers, wsdashboard.SessionMigrationBlocker{Kind: wsdashboard.BlockCompacting})
	}
	if holding {
		blockers = append(blockers, wsdashboard.SessionMigrationBlocker{Kind: wsdashboard.BlockHolding})
	}
	if transition {
		blockers = append(blockers, wsdashboard.SessionMigrationBlocker{Kind: wsdashboard.BlockTransition})
	}
	return blockers
}

// Harness jobs and native agents can outlive their initiating turn. They
// prevent retirement even when the source is idle enough for a snapshot.
type migrationHarnessWork struct {
	background, native int
}

func (c *conv) migrationHarnessWorkLocked() migrationHarnessWork {
	work := migrationHarnessWork{background: max(0, c.bgTasks)}
	if c.live != nil {
		work.native = int(c.live.runningNativeAgents.Load())
	}
	return work
}

func (r *Runner) appendMigrationWorkBlockers(blockers []wsdashboard.SessionMigrationBlocker, id string, descendants []string, work migrationHarnessWork) []wsdashboard.SessionMigrationBlocker {
	children := r.openDescendants(descendants)
	blockers = work.appendBlockers(blockers, children, r.migrationExecCount(id, descendants))
	if r.exec.deferred.Load() && !r.exec.bound.Load() {
		blockers = append(blockers, wsdashboard.SessionMigrationBlocker{Kind: wsdashboard.BlockExecUnbound})
	}
	return blockers
}

func (work migrationHarnessWork) appendBlockers(blockers []wsdashboard.SessionMigrationBlocker, children []string, jobs int) []wsdashboard.SessionMigrationBlocker {
	if count := len(children) + work.native; count > 0 {
		blockers = append(blockers, wsdashboard.SessionMigrationBlocker{Kind: wsdashboard.BlockChildren, Count: count, Items: children})
	}
	if count := jobs + work.background; count > 0 {
		blockers = append(blockers, wsdashboard.SessionMigrationBlocker{Kind: wsdashboard.BlockExec, Count: count})
	}
	return blockers
}

// pendingCompactionInFlight reports whether pc represents an active or queued
// compaction rotation rather than an unconsumed completed checkpoint.
func pendingCompactionInFlight(pc *PendingCompaction) bool {
	if pc == nil {
		return false
	}
	return pc.Stage == compactStageQueued || pc.Stage == compactStageRunning || pc.Stage == compactStageRetired
}

// leadLabelOf resolves a conversation's display label without holding r.mu or
// c.mu. It prefers SessionAddressContext's live label (which may consult the
// daemon's cached label and bounded worktree HEAD evidence), then falls back
// to Record.Label and the runner's createdLeadLabels map. It returns "" when
// no label was found so migration callers keep their empty-label behavior.
func (r *Runner) leadLabelOf(rec Record) string {
	if r != nil && r.opts.SessionAddressContext != nil && rec.ReplyID != "" {
		if _, _, live := r.opts.SessionAddressContext(rec.ReplyID, rec.Root, rec.Label); live != "" {
			return live
		}
	}
	return r.leadLabelFallback(rec, "")
}

// leadLabelFallback shares the Record.Label -> createdLeadLabels -> fallbackID
// chain without holding r.mu or c.mu. A caller with an ID fallback supplies it;
// migration callers pass "" to preserve an empty label.
func (r *Runner) leadLabelFallback(rec Record, fallbackID string) string {
	if rec.Label != "" {
		return rec.Label
	}
	if r != nil && rec.ReplyID != "" {
		r.leadLabelMu.Lock()
		lbl := r.createdLeadLabels[rec.ReplyID]
		r.leadLabelMu.Unlock()
		if lbl != "" {
			return lbl
		}
	}
	return fallbackID
}

// activeCollectionHoldCount counts unreleased collection holds belonging to id.
// Acquires only collectionMu, never nested with r.mu or c.mu.
func (r *Runner) activeCollectionHoldCount(id string) int {
	if r == nil || id == "" {
		return 0
	}
	r.collectionMu.Lock()
	defer r.collectionMu.Unlock()
	total := 0
	for _, g := range r.collections {
		if g == nil || g.parent.ReplyID != id || g.ready.Load() {
			continue
		}
		held := len(g.mail)
		if held == 0 && len(g.members) > 0 {
			held = len(g.members)
		}
		total += held
	}
	return total
}

// openDescendants filters descendant reply-ids to those still open or active
// (resident non-closed, parked, or unparking), sorted deterministically.
// Releases r.mu before taking any c.mu.
func (r *Runner) openDescendants(descendants []string) []string {
	if len(descendants) == 0 {
		return nil
	}
	type snap struct {
		id        string
		c         *conv
		parked    bool
		unparking bool
		inClosed  bool
		closedRec Record
	}
	snaps := make([]snap, 0, len(descendants))
	r.mu.Lock()
	for _, d := range descendants {
		closedRec, inClosed := r.closedRecordLocked(d)
		snaps = append(snaps, snap{
			id:        d,
			c:         r.convs[d],
			parked:    r.parked[d],
			unparking: r.unparking[d] != nil,
			inClosed:  inClosed,
			closedRec: closedRec,
		})
	}
	r.mu.Unlock()

	var active []string
	for _, s := range snaps {
		switch {
		case s.c != nil:
			s.c.mu.Lock()
			closed := s.c.closed || s.c.rec.ClosedAt != "" || s.c.rec.handedOff()
			s.c.mu.Unlock()
			if !closed {
				active = append(active, s.id)
			}
		case s.parked || s.unparking:
			active = append(active, s.id)
		case s.inClosed:
			if s.closedRec.ClosedAt == "" && !s.closedRec.handedOff() {
				active = append(active, s.id)
			}
		}
	}
	slices.Sort(active)
	return active
}

// migrationExecCount sums observed running exec jobs (agent-origin, user-origin,
// and web research) across id and all descendants without reading execLive's
// synthetic pre-bind sentinel.
func (r *Runner) migrationExecCount(id string, descendants []string) int {
	var live, liveAgent, liveUser map[string]int
	if p := r.exec.live.Load(); p != nil {
		live = *p
	}
	if p := r.exec.liveAgent.Load(); p != nil {
		liveAgent = *p
	}
	if p := r.exec.liveUser.Load(); p != nil {
		liveUser = *p
	}
	countFor := func(owner string) int {
		return max(live[owner], liveAgent[owner]+liveUser[owner])
	}
	total := countFor(id)
	for _, d := range descendants {
		total += countFor(d)
	}
	return total
}

// migrationWorktreeKeys gathers distinct non-empty ws session keys for src and
// every descendant (including closed descendants retained in memory, which may
// still hold an unreleased pooled worktree lease on disk).
func (r *Runner) migrationWorktreeKeys(src Record, descendants []string) []string {
	seen := make(map[string]struct{}, len(descendants)+1)
	keys := make([]string, 0, len(descendants)+1)
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" {
			return
		}
		if _, dup := seen[k]; dup {
			return
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	add(src.WSKey)
	for _, d := range descendants {
		if drec, ok := r.memoryRecordOf(d); ok {
			add(drec.WSKey)
		}
	}
	return keys
}
