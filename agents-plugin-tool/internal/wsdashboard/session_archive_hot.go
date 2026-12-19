package wsdashboard

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// (3792)=a: threshold work never sweeps the hot set. Eviction compares an O(1)
// membership count, then pages Tier 1-4 hints from an indexed SQLite query;
// hints are maintained incrementally by a coalesced dirty-queue upkeep.
const (
	archiveEvictPage       = 64
	archiveEvictScanBudget = 256  // candidate rows examined per pass
	archiveEvictAttempts   = 32   // group moves attempted per pass
	archiveEvictFactBudget = 4096 // newly collected closure facts per pass
	archiveUpkeepInterval  = 2 * time.Second
	archiveUpkeepRearm     = 250 * time.Millisecond
	archiveUpkeepBatch     = 256
	archiveDueInterval     = time.Minute
	archiveDueBatch        = 200
	archiveBackfillVersion = 1
	archiveBackfillBatch   = 64
)

func (a *sessionArchive) upkeepTimer(d time.Duration) <-chan time.Time {
	if a.upkeepAfter != nil {
		return a.upkeepAfter(d)
	}
	return time.After(d)
}

func (a *sessionArchive) markDirty(id string) {
	if id != "" {
		a.dirty.Store(id, struct{}{})
	}
}

func (a *sessionArchive) hasDirty() bool {
	found := false
	a.dirty.Range(func(any, any) bool { found = true; return false })
	return found
}

func archiveTier14(t int) bool { return t >= 1 && t <= 4 }

func evictKeyLess(a, b wsmeta.EvictCursor) bool {
	if a.Tier != b.Tier {
		return a.Tier < b.Tier
	}
	if a.ArchiveActivity != b.ArchiveActivity {
		return a.ArchiveActivity < b.ArchiveActivity
	}
	return a.ReplyID < b.ReplyID
}

// evictCycleState tracks one full keyset cycle over the candidate index across
// passes: from the cursor where the cycle began, to the end, wrapped to the
// head, and back. A cycle that completes without a move proves no candidate can
// progress, so the worker backs off instead of rescanning every 30s.
type evictCycleState struct {
	active   bool
	start    *wsmeta.EvictCursor // exclusive start; nil = head
	wrapped  bool
	progress bool
}

// evictMore reports whether another pass soon can progress: the last pass
// moved something or its keyset cycle is still incomplete. A full cycle with
// zero moves backs off (Rule 9), even when every pass exhausted a budget.
func (a *sessionArchive) evictMore(moved int) bool {
	return moved > 0 || !a.evictIdle.Load()
}

func (a *sessionArchive) evictPass(ctx context.Context) (int, error) {
	if !a.Enabled() || !a.passing.CompareAndSwap(false, true) {
		return 0, nil
	}
	defer a.passing.Store(false)
	a.evictHitCap.Store(false)
	a.evictIdle.Store(false)
	// O(1) threshold: nothing is copied, collected or queried at/under target.
	remaining := a.hotCount()
	if remaining <= archiveHotTarget {
		return 0, nil
	}
	a.pruneAdmissions()
	now := a.now()
	moved, attempts, scanned, factBudget := 0, 0, 0, archiveEvictFactBudget
	hitCap := false
	tried := map[string]bool{}
	cache := map[string]archiveFacts{}
	cy := &a.evictCycle
	if !cy.active {
		*cy = evictCycleState{active: true, start: a.evictCursor}
	}
	finishCycle := func() {
		a.evictIdle.Store(!cy.progress)
		cy.active = false
	}
	// consider examines one candidate. stop ends the pass; retry reports that
	// the row was left unexamined because a per-pass budget ran out.
	consider := func(row wsmeta.CatalogRow) (stop, retry bool, err error) {
		if tried[row.ReplyID] || !ValidReplyID(row.ReplyID) {
			return false, false, nil
		}
		if until, ok := a.detachRefused.Load(row.ReplyID); ok && now.Before(until.(time.Time)) {
			return false, false, nil
		}
		if attempts >= archiveEvictAttempts {
			hitCap = true
			return true, true, nil
		}
		g, ok, cost, err := a.candidateGroup(ctx, row, now, cache, factBudget)
		factBudget -= cost
		if err != nil {
			return true, false, err
		}
		if !ok {
			if factBudget <= 0 {
				hitCap = true
				return true, true, nil
			}
			return false, false, nil
		}
		if a.groupRefused(g, now) {
			return false, false, nil
		}
		if attempts >= archiveEvictAttempts {
			hitCap = true
			return true, true, nil
		}
		for _, m := range g.Members {
			tried[m.ID] = true
		}
		attempts++
		if err = ctx.Err(); err != nil {
			return true, false, err
		}
		if err = a.archiveGroup(ctx, g); err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return true, false, err
			}
			if !errors.Is(err, ErrArchiveBusy) && !errors.Is(err, ErrArchiveMissing) && !errors.Is(err, wsmeta.ErrIntentPending) {
				a.logWorker(err)
			}
			a.coolDownGroup(g, time.Hour)
			return false, false, nil
		}
		moved++
		cy.progress = true
		remaining -= len(g.Members)
		for _, m := range g.Members {
			delete(cache, m.ID)
			if m.Row.PromotedAt > 0 {
				a.rearchives.Add(1)
			}
		}
		// The archived group's surviving neighbours re-derive their hints.
		for _, id := range g.closure {
			a.markDirty(id)
		}
		a.markDirty(g.parentLink)
		return remaining <= archiveHotTarget, false, nil
	}
	// Notified heads whose refusal cooldown was cleared retry ahead of the
	// cursor, bounded by the attempt budget.
	var retry []string
	a.evictRetry.Range(func(k, _ any) bool {
		a.evictRetry.Delete(k)
		if id, _ := k.(string); ValidReplyID(id) {
			retry = append(retry, id)
		}
		return len(retry) < archiveEvictAttempts
	})
	// keepRetry re-queues notified IDs left unexamined by an error or early stop.
	keepRetry := func(ids []string) {
		for _, id := range ids {
			a.evictRetry.Store(id, struct{}{})
		}
	}
	if len(retry) > 0 {
		rows, err := a.meta.CatalogGet(ctx, retry)
		if err != nil {
			keepRetry(retry)
			return moved, err
		}
		sort.Strings(retry)
		for i, id := range retry {
			row, ok := rows[id]
			if !ok || row.Location != wsmeta.ArchiveHot {
				continue
			}
			scanned++
			stop, again, err := consider(row)
			if again {
				a.evictRetry.Store(id, struct{}{})
			}
			if err != nil || stop {
				keepRetry(retry[i+1:])
			}
			if err != nil {
				return moved, err
			}
			if stop {
				a.evictHitCap.Store(hitCap)
				return moved, nil
			}
		}
	}
	cursor := a.evictCursor
pages:
	for remaining > archiveHotTarget {
		if scanned >= archiveEvictScanBudget || attempts >= archiveEvictAttempts || factBudget <= 0 {
			hitCap = true
			break
		}
		page, err := a.meta.CatalogEvictCandidates(ctx, cursor, min(archiveEvictPage, archiveEvictScanBudget-scanned))
		if err != nil {
			return moved, err
		}
		a.candidateRows.Add(int64(len(page)))
		if len(page) == 0 {
			// End of the index: the next page restarts at the head.
			a.evictCursor, cursor = nil, nil
			if cy.start == nil || cy.wrapped {
				finishCycle()
				break
			}
			cy.wrapped = true
			continue
		}
		for _, row := range page {
			key := wsmeta.EvictCursor{Tier: row.Tier, ArchiveActivity: row.ArchiveActivity, ReplyID: row.ReplyID}
			if cy.wrapped && cy.start != nil && !evictKeyLess(key, *cy.start) {
				// Back at the cycle's start: every candidate was examined once.
				finishCycle()
				break pages
			}
			scanned++
			stop, again, err := consider(row)
			if !again {
				// A row left unexamined by a budget cap stays ahead of the cursor.
				cursor = &key
				a.evictCursor = cursor
			}
			if err != nil {
				return moved, err
			}
			if stop {
				break pages
			}
		}
	}
	a.evictHitCap.Store(hitCap)
	return moved, nil
}

// candidateGroup re-derives one candidate and assembles its group over the
// captured closure only. Facts are cached for the pass so siblings sharing a
// closed-parent component cost one collection.
func (a *sessionArchive) candidateGroup(ctx context.Context, row wsmeta.CatalogRow, now time.Time, cache map[string]archiveFacts, budget int) (archiveGroup, bool, int, error) {
	id := row.ReplyID
	if _, hot := a.idx.PeekSession(id); !hot {
		a.markDirty(id) // phantom hint: upkeep's gone path demotes it off the index
		return archiveGroup{}, false, 0, nil
	}
	cost := 0
	load := func(ids []string) error {
		var need []string
		for _, v := range ids {
			if _, ok := cache[v]; !ok {
				need = append(need, v)
			}
		}
		if len(need) == 0 {
			return nil
		}
		got, err := a.collectArchiveFacts(ctx, need, false)
		if err != nil {
			return err
		}
		cost += len(need)
		for v, f := range got {
			cache[v] = f
		}
		return nil
	}
	hot := func(v string) bool {
		if v == "" || !ValidReplyID(v) {
			return false
		}
		_, ok := a.idx.PeekSession(v)
		return ok
	}
	if err := load([]string{id}); err != nil {
		return archiveGroup{}, false, cost, err
	}
	owner := archiveParentOwner(id, cache[id], nil)
	if hot(owner) {
		if err := load([]string{owner}); err != nil {
			return archiveGroup{}, false, cost, err
		}
	}
	head := map[string]archiveFacts{id: cache[id]}
	if f, ok := cache[owner]; ok && owner != "" {
		head[owner] = f
	}
	if err := a.populateParentClosed(ctx, head); err != nil {
		return archiveGroup{}, false, cost, err
	}
	f := head[id]
	tier, _ := classifyArchiveTier(f, now)
	if !archiveTier14(tier) {
		if tier != row.Tier {
			a.markDirty(id) // stale hint: upkeep re-derives it off the eviction path
		}
		return archiveGroup{}, false, cost, nil
	}
	// A closed descendant of a (3789)=a detachable child moves in that child's
	// subtree group: climb closed ancestors (bounded) to find the detach root.
	target := id
	if tier == 1 && f.ParentClosed {
		cur, up := id, owner
		for depth := 0; depth < 16 && hot(up); depth++ {
			if err := load([]string{up}); err != nil {
				return archiveGroup{}, false, cost, err
			}
			next := archiveParentOwner(up, cache[up], nil)
			if hot(next) {
				if err := load([]string{next}); err != nil {
					return archiveGroup{}, false, cost, err
				}
			}
			probe := map[string]archiveFacts{up: cache[up]}
			if q, ok := cache[next]; ok && next != "" {
				probe[next] = q
			}
			if err := a.populateParentClosed(ctx, probe); err != nil {
				return archiveGroup{}, false, cost, err
			}
			ut, _ := classifyArchiveTier(probe[up], now)
			if ut != 1 {
				break
			}
			cur = up
			if !probe[up].ParentClosed {
				target, owner, f = cur, next, probe[up]
				break
			}
			up = next
		}
	}
	id = target
	detach := tier == 1 && !f.ParentClosed
	closure := map[string]bool{id: true}
	frontier := []string{id}
	if owner != "" {
		if detach {
			closure[owner] = true // consulted for ParentClosed only, never walked
		} else if hot(owner) {
			closure[owner] = true
			frontier = append(frontier, owner)
		}
	}
	discovery, _ := a.rt.(SessionArchiveRelations)
	for len(frontier) > 0 {
		var links []string
		for _, n := range frontier {
			r := cache[n].Runtime
			links = append(links, r.Parent, r.MiniOwnerReplyID, r.MiniReplyID)
		}
		if discovery != nil {
			links = append(links, discovery.ArchiveRelatedIDs(frontier)...)
		}
		var next []string
		for _, v := range links {
			if closure[v] || !hot(v) {
				continue
			}
			closure[v] = true
			next = append(next, v)
		}
		if len(closure) > archiveEvictFactBudget || cost+len(next) > budget {
			if len(closure) > archiveEvictFactBudget {
				// A closure beyond one pass's budget is not rescanned every pass.
				a.detachRefused.Store(id, now.Add(time.Hour))
			}
			return archiveGroup{}, false, cost + len(next), nil
		}
		if err := load(next); err != nil {
			return archiveGroup{}, false, cost, err
		}
		frontier = next
	}
	facts := make(map[string]archiveFacts, len(closure))
	for v := range closure {
		if f, ok := cache[v]; ok {
			f.ParentClosed = false
			facts[v] = f
		}
	}
	if err := a.populateParentClosed(ctx, facts); err != nil {
		return archiveGroup{}, false, cost, err
	}
	for _, g := range buildArchiveGroupsFor(facts, now, id) {
		for _, m := range g.Members {
			if m.ID == id {
				return g, true, cost, nil
			}
		}
	}
	return archiveGroup{}, false, cost, nil
}

// upkeepStep drains one bounded batch of dirty IDs. Invalid keys are dropped
// silently, as notifications may carry unvalidated IDs. A failed batch is
// re-marked dirty so the retry re-derives it, including relational spread.
func (a *sessionArchive) upkeepStep(ctx context.Context) (bool, int, error) {
	ids := make([]string, 0, archiveUpkeepBatch)
	a.dirty.Range(func(k, _ any) bool {
		a.dirty.Delete(k)
		if id, _ := k.(string); ValidReplyID(id) {
			ids = append(ids, id)
		}
		return len(ids) < archiveUpkeepBatch
	})
	eligible, err := a.upkeepIDs(ctx, ids, nil)
	if err != nil {
		for _, id := range ids {
			a.markDirty(id)
		}
	}
	return a.hasDirty(), eligible, err
}

func archiveRelSig(f archiveFacts, now time.Time) string {
	b := func(v bool) byte {
		if v {
			return '1'
		}
		return '0'
	}
	return string([]byte{b(archiveEnded(f, now)), b(f.Session.Hidden), b(f.Runtime.Closed || f.Runtime.Retired), b(f.Runtime.Parked)})
}

// upkeepIDs re-derives the hot catalog row of each hot ID and writes only rows
// whose maintained fields changed. bf, when non-nil, commits with the batch.
// It returns how many rows newly entered Tier 1-4.
func (a *sessionArchive) upkeepIDs(ctx context.Context, ids []string, bf *wsmeta.HotBackfill) (int, error) {
	var hot, gone []string
	for _, id := range ids {
		if !ValidReplyID(id) {
			continue
		}
		if _, ok := a.idx.PeekSession(id); ok {
			hot = append(hot, id)
		} else {
			gone = append(gone, id)
		}
	}
	var dueWrites []wsmeta.HotDue
	// Relational signatures commit only with the catalog write, so a failed
	// batch re-derives its spread on retry.
	sigs := map[string]string{}
	if len(gone) > 0 {
		for _, id := range gone {
			sigs[id] = ""
			// A per-ID count refresh failure must not drop the other rows' upkeep.
			if err := a.refreshArchiveCounts(ctx, id); err != nil {
				if ctx.Err() != nil {
					return 0, err
				}
				a.logWorker(err)
			}
		}
		stale, err := a.meta.HotDueGet(ctx, gone)
		if err != nil {
			return 0, err
		}
		for id := range stale {
			dueWrites = append(dueWrites, wsmeta.HotDue{ReplyID: id})
		}
	}
	var rows []wsmeta.CatalogRow
	var hotBasis []wsmeta.CatalogRow
	eligible := 0
	if len(hot) > 0 {
		facts, err := a.collectArchiveFacts(ctx, hot, false)
		if err != nil {
			return 0, err
		}
		if err = a.populateParentClosed(ctx, facts); err != nil {
			return 0, err
		}
		dues, err := a.meta.HotDueGet(ctx, hot)
		if err != nil {
			return 0, err
		}
		now := a.now()
		discovery, _ := a.rt.(SessionArchiveRelations)
		var spread []string
		a.hotMu.Lock()
		for _, id := range hot {
			f := facts[id]
			row, changed := archiveHotRow(f, now)
			hotBasis = append(hotBasis, row)
			if changed {
				rows = append(rows, row)
				if archiveTier14(row.Tier) && !(f.Catalog.ReplyID != "" && archiveTier14(f.Catalog.Tier)) {
					eligible++
				}
			}
			if next, write := archiveMergeDue(dues[id], archiveNextDue(f, now), now); write {
				dueWrites = append(dueWrites, wsmeta.HotDue{ReplyID: id, DueAt: next})
			}
			// Parent end/close/hide/reopen dirties its children; a child's
			// transition dirties its parent. An unknown previous signature (after
			// restart) only spreads closing transitions.
			sig := archiveRelSig(f, now)
			prev, known := a.relSig[id]
			sigs[id] = sig
			if (known && prev != sig) || (!known && (sig[0] == '1' || sig[1] == '1')) {
				spread = append(spread, id)
			}
		}
		a.hotMu.Unlock()
		for _, id := range spread {
			r := facts[id].Runtime
			a.markDirty(r.Parent)
			a.markDirty(r.MiniOwnerReplyID)
			a.markDirty(r.MiniReplyID)
			if discovery != nil {
				for _, child := range discovery.ArchiveRelatedIDs([]string{id}) {
					a.markDirty(child)
				}
			}
		}
	}
	// A session that left the index since the batch began must not be
	// (re)inserted as a phantom hot row: its next upkeep takes the gone path.
	kept := rows[:0]
	for _, row := range rows {
		if _, ok := a.idx.PeekSession(row.ReplyID); ok {
			kept = append(kept, row)
		} else {
			a.markDirty(row.ReplyID)
		}
	}
	rows = kept
	if len(rows) > 0 || len(dueWrites) > 0 || len(gone) > 0 || bf != nil {
		// The upsert's location/promotion guard lets a racing archival or
		// promotion win; gone IDs' phantom hot rows leave the candidate index.
		put := a.meta.CatalogPutHot
		if a.putHot != nil {
			put = a.putHot
		}
		if err := put(ctx, rows, dueWrites, gone, bf); err != nil {
			return 0, err
		}
		if len(rows) > 0 {
			ids := make([]string, 0, len(rows))
			for _, r := range rows {
				ids = append(ids, r.ReplyID)
			}
			a.noteCatalogWrite(ids...)
		}
		a.catalogWrites.Add(int64(len(rows)))
		a.dueWrites.Add(int64(len(dueWrites)))
	}
	a.setHotExpiry(hotBasis)
	a.dropHotExpiry(gone...)
	a.commitRelSigs(sigs)
	return eligible, nil
}

// commitRelSigs records relational signatures after their batch committed; an
// empty signature forgets a gone ID.
func (a *sessionArchive) commitRelSigs(sigs map[string]string) {
	if len(sigs) == 0 {
		return
	}
	a.hotMu.Lock()
	defer a.hotMu.Unlock()
	if a.relSig == nil {
		a.relSig = map[string]string{}
	}
	for id, sig := range sigs {
		if sig == "" {
			delete(a.relSig, id)
		} else {
			a.relSig[id] = sig
		}
	}
}

// archiveHotRow derives the maintained hot columns. Ordering activity refreshes
// only for Tier 1-4 or a tier transition, so a streaming Tier-5 session writes
// nothing. pending-hot and promoted rows keep their keys (3792-r4). No row body
// is kept on hot rows; archival captures it fresh.
func archiveHotRow(f archiveFacts, now time.Time) (wsmeta.CatalogRow, bool) {
	prev := f.Catalog
	if prev.ReplyID != "" && prev.Location != wsmeta.ArchiveHot && prev.Location != wsmeta.ArchivePendingHot {
		return prev, false
	}
	row := prev
	row.ReplyID = f.Session.ReplyID
	if row.Location == "" {
		row.Location = wsmeta.ArchiveHot
	}
	tier, _ := classifyArchiveTier(f, now)
	frozen := prev.Location == wsmeta.ArchivePendingHot || prev.PromotedAt > 0
	if !frozen && (archiveTier14(tier) || tier != prev.Tier || prev.ArchiveActivity == 0 || prev.ReplyID == "") {
		if at, source := archiveClock(f, now); !at.IsZero() {
			row.ArchiveActivity = at.UnixMilli()
			row.BucketDate = at.UTC().Format("20060102")
			row.DateSource = source
		}
	}
	row.Tier = tier
	row.ExpiryClass, row.ExpiryBasisAt = "", 0
	if cl, at := archiveExpiry(f, now); cl != "" {
		row.ExpiryClass = cl
		if !at.IsZero() {
			row.ExpiryBasisAt = at.UnixMilli()
		}
	}
	// Prune retains the maximum verified clock before forgetting the runner.
	// Keep that proof while its closed child is still in the hot index, but
	// let a real reopening or a non-expiring classification clear it.
	if prev.Location == wsmeta.ArchiveHot && row.Location == wsmeta.ArchiveHot && prev.ExpiryClass == "closed_subagent" && prev.ExpiryBasisAt > 0 {
		if row.ExpiryClass == "closed_subagent" {
			row.ExpiryBasisAt = max(row.ExpiryBasisAt, prev.ExpiryBasisAt)
		} else if !f.Runtime.Known && f.Session.Agent && !f.Session.Live && !f.Session.Registration.Live(now) &&
			!f.Uncertain && !f.Support && f.Runtime.CompanionRole == "" && !retainsPiHistory(f.Session.Harness) {
			row.ExpiryClass, row.ExpiryBasisAt = prev.ExpiryClass, prev.ExpiryBasisAt
		}
	}
	changed := prev.ReplyID == "" || row.Tier != prev.Tier || row.ArchiveActivity != prev.ArchiveActivity || row.BucketDate != prev.BucketDate ||
		row.DateSource != prev.DateSource || row.ExpiryClass != prev.ExpiryClass || row.ExpiryBasisAt != prev.ExpiryBasisAt
	return row, changed
}

// archiveNextDue is the first future instant at which time alone changes the
// row's tier: admission/promotion cooldown expiry, heartbeat staleness, or
// 24h dormancy. Zero when no time-driven change is pending.
func archiveNextDue(f archiveFacts, now time.Time) int64 {
	var at []time.Time
	if !f.AdmittedAt.IsZero() {
		at = append(at, f.AdmittedAt.Add(24*time.Hour))
	}
	if f.Catalog.PromotedAt > 0 {
		at = append(at, time.UnixMilli(f.Catalog.PromotedAt).Add(24*time.Hour))
	}
	if beat, err := time.Parse(time.RFC3339, f.Session.Registration.HeartbeatAt); err == nil && f.Session.Registration.EndedAt == "" {
		at = append(at, beat.Add(LiveWindow))
	}
	if clock, _ := archiveClock(f, now); !clock.IsZero() {
		at = append(at, clock.Add(24*time.Hour))
	}
	sort.Slice(at, func(i, j int) bool { return at[i].Before(at[j]) })
	current, _ := classifyArchiveTier(f, now)
	for _, t := range at {
		if !t.After(now) {
			continue
		}
		probe := t.Add(time.Millisecond)
		p := f
		p.Session.Lifecycle = DeriveSessionLifecycle(p.Session.Registration, p.Session.Hidden, probe)
		p.Session.Live = p.Session.Registration.Live(probe)
		if tier, _ := classifyArchiveTier(p, probe); tier != current {
			return probe.UnixMilli()
		}
	}
	return 0
}

// archiveMergeDue keeps a still-pending earlier due rather than rewriting it on
// every activity change; the early wake re-derives and reschedules once.
func archiveMergeDue(prev, next int64, now time.Time) (int64, bool) {
	if prev == next {
		return prev, false
	}
	if prev > now.UnixMilli() && (next == 0 || next >= prev) {
		return prev, false
	}
	if prev == 0 && next == 0 {
		return 0, false
	}
	return next, true
}

// dueStep dirties rows whose time-driven tier change is due.
func (a *sessionArchive) dueStep(ctx context.Context) error {
	ids, err := a.meta.HotDueBefore(ctx, a.now().UnixMilli(), archiveDueBatch)
	if err != nil {
		return err
	}
	for _, id := range ids {
		a.markDirty(id)
	}
	return nil
}

// backfillStep upkeeps one bounded batch of the one-shot hot-catalog backfill.
// The persisted cursor resumes across restarts; a completed backfill never
// reruns and never touches sessions-archive/.
func (a *sessionArchive) backfillStep(ctx context.Context) (bool, error) {
	if a.backfilled.Load() {
		return true, nil
	}
	// The persisted cursor is read once; later batches use the RAM copy.
	a.hotMu.Lock()
	cached := a.backfillAt
	a.hotMu.Unlock()
	var st wsmeta.HotBackfill
	if cached != nil {
		st = *cached
	} else {
		var err error
		if st, err = a.meta.HotBackfillState(ctx); err != nil {
			return false, err
		}
	}
	if st.Complete && st.Version >= archiveBackfillVersion {
		a.releaseBackfill()
		return true, nil
	}
	if st.Version != archiveBackfillVersion {
		st = wsmeta.HotBackfill{Version: archiveBackfillVersion}
	}
	a.hotMu.Lock()
	if a.backfillIDs == nil {
		a.backfillIDs = a.filterValidReplyIDs(a.idx.memberIDs())
	}
	names := a.backfillIDs
	a.hotMu.Unlock()
	start := sort.SearchStrings(names, st.Cursor)
	for start < len(names) && st.Cursor != "" && names[start] <= st.Cursor {
		start++
	}
	end := min(start+archiveBackfillBatch, len(names))
	batch := names[start:end]
	next := st
	if len(batch) > 0 {
		next.Cursor = batch[len(batch)-1]
	}
	if end == len(names) {
		next.Complete, next.Cursor = true, ""
	}
	if _, err := a.upkeepIDs(ctx, batch, &next); err != nil {
		return false, err
	}
	if next.Complete {
		a.releaseBackfill()
	} else {
		a.hotMu.Lock()
		a.backfillAt = &next
		a.hotMu.Unlock()
	}
	return next.Complete, nil
}

func (a *sessionArchive) releaseBackfill() {
	a.backfilled.Store(true)
	a.hotMu.Lock()
	a.backfillIDs, a.backfillAt = nil, nil
	a.hotMu.Unlock()
}

func (a *sessionArchive) runWorker(ctx context.Context) {
	defer a.signalExpiryReady()
	// The timer is injectable; production debounce never starts on a request lane.
	timer := a.after
	if timer == nil {
		timer = time.After
	}
	if ready, ok := a.rt.(SessionArchiveReady); ok {
		if err := ready.WaitArchiveReady(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			a.logWorker(err)
		}
	}
	a.notifyArchive("")
	backoff := time.Second
	step := func(fn func(context.Context) (bool, error)) bool {
		for {
			done, err := fn(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return false
				}
				a.logWorker(err)
				due := timer(backoff)
				backoff = min(2*backoff, 5*time.Minute)
				for waiting := true; waiting; {
					select {
					case <-ctx.Done():
						return false
					case <-due:
						waiting = false
					case <-a.wake:
						a.serviceArchiveWake(ctx)
					}
				}
				continue
			}
			backoff = time.Second
			if done {
				return true
			}
		}
	}
	if !step(a.migrateStep) {
		return
	}
	// One bounded, cursored pass re-derives existing hot rows (for example the
	// (3789)=a tier-1 hints) before steady state; it never reruns once complete.
	if !step(func(ctx context.Context) (bool, error) {
		done, err := a.backfillStep(ctx)
		if err == nil && !done {
			err = a.yieldBatch(ctx)
		}
		return done, err
	}) {
		return
	}
	a.signalExpiryReady()
	maintenance := time.NewTicker(coldReadIdle)
	defer maintenance.Stop()
	previous := a.hotCount()
	var due, upkeep <-chan time.Time
	if previous > archiveHotTarget {
		due = timer(30 * time.Second)
	}
	armUpkeep := func(d time.Duration) {
		if upkeep == nil {
			upkeep = a.upkeepTimer(d)
		}
	}
	if a.hasDirty() {
		armUpkeep(archiveUpkeepInterval)
	}
	dueTick := a.upkeepTimer(archiveDueInterval)
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.wake:
			a.serviceArchiveWake(ctx)
			if a.hasDirty() {
				armUpkeep(archiveUpkeepInterval)
			}
			count := a.hotCount()
			if count != previous {
				previous = count
				if due == nil {
					due = timer(30 * time.Second)
				}
			}
		case <-upkeep:
			upkeep = nil
			more, eligible, err := a.upkeepStep(ctx)
			if err != nil {
				a.logWorker(err)
				armUpkeep(archiveUpkeepInterval)
				continue
			}
			if more {
				armUpkeep(archiveUpkeepRearm)
			}
			// Newly eligible rows end a zero-progress backoff.
			if eligible > 0 && a.hotCount() > archiveHotTarget && a.evictBackedOff.Load() {
				a.evictBackedOff.Store(false)
				due = timer(30 * time.Second)
			}
		case <-dueTick:
			dueTick = a.upkeepTimer(archiveDueInterval)
			if err := a.dueStep(ctx); err != nil {
				a.logWorker(err)
			}
			if a.hasDirty() {
				armUpkeep(archiveUpkeepInterval)
			}
		case <-maintenance.C:
			a.pruneAdmissions()
		case <-due:
			due = nil
			moved, err := a.evictPass(ctx)
			if err != nil {
				a.logWorker(err)
				due = timer(backoff)
				backoff = min(2*backoff, 5*time.Minute)
				continue
			}
			backoff = time.Second
			previous = a.hotCount()
			if previous > archiveHotTarget {
				delay := time.Hour
				if a.evictMore(moved) {
					delay = 30 * time.Second
				}
				a.evictBackedOff.Store(delay == time.Hour)
				due = timer(delay)
			}
			if a.hasDirty() {
				armUpkeep(archiveUpkeepInterval)
			}
		}
	}
}
