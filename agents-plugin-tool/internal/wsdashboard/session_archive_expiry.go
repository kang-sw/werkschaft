package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const (
	sessionsExpiringDirName = "sessions-expiring"
	archiveExpiryInterval   = 10 * time.Minute
	archiveExpiryScanBudget = 64
	archiveExpiryDelBudget  = 16
	archiveExpiryMarkBudget = 64
)

func (a *sessionArchive) expiryEnabled() bool {
	return a != nil && a.meta != nil && a.idx != nil
}

// nudgeExpiry requests a retention-expiry pass without blocking the caller.
func (a *sessionArchive) nudgeExpiry() {
	if a == nil || a.expiryWake == nil {
		return
	}
	select {
	case a.expiryWake <- struct{}{}:
	default:
	}
}

func (a *sessionArchive) signalExpiryReady() {
	if a == nil || a.expiryReady == nil {
		return
	}
	a.expiryReadyOnce.Do(func() { close(a.expiryReady) })
}

func (a *sessionArchive) retention() time.Duration {
	if a != nil && a.daemon != nil {
		return a.daemon.sessionRetention()
	}
	return RegistryRetention
}

func (a *sessionArchive) expiringDir(id string) string {
	return filepath.Join(a.dir, sessionsExpiringDirName, id)
}

func (a *sessionArchive) removeTrash(path string) error {
	if a.expiryRemove != nil {
		return a.expiryRemove(path)
	}
	return os.RemoveAll(path)
}

func (a *sessionArchive) hotExpiryBasis(id string) int64 {
	if a == nil {
		return 0
	}
	a.hotExpiryMu.RLock()
	v := a.hotExpiry[id]
	a.hotExpiryMu.RUnlock()
	return v
}

func (a *sessionArchive) setHotExpiry(rows []wsmeta.CatalogRow) {
	a.setHotExpiryExcluding(rows, nil)
}

func (a *sessionArchive) setHotExpiryExcluding(rows []wsmeta.CatalogRow, marked map[string]wsmeta.ExpiryMark) {
	if a == nil || len(rows) == 0 {
		return
	}
	a.hotExpiryMu.Lock()
	if a.hotExpiry == nil {
		a.hotExpiry = make(map[string]int64, len(rows))
	}
	for _, r := range rows {
		if r.ReplyID == "" {
			continue
		}
		if _, expiring := marked[r.ReplyID]; expiring {
			delete(a.hotExpiry, r.ReplyID)
			continue
		}
		if (r.Location == wsmeta.ArchiveHot || r.Location == wsmeta.ArchivePendingHot) && r.ExpiryClass != "" && r.ExpiryBasisAt > 0 {
			a.hotExpiry[r.ReplyID] = r.ExpiryBasisAt
		} else {
			delete(a.hotExpiry, r.ReplyID)
		}
	}
	a.hotExpiryMu.Unlock()
}

func (a *sessionArchive) dropHotExpiry(ids ...string) {
	if a == nil || len(ids) == 0 {
		return
	}
	a.hotExpiryMu.Lock()
	for _, id := range ids {
		delete(a.hotExpiry, id)
	}
	a.hotExpiryMu.Unlock()
}

func (a *sessionArchive) runExpiryLoop(ctx context.Context) {
	if !a.expiryEnabled() {
		return
	}
	if a.expiryReady != nil {
		select {
		case <-ctx.Done():
			return
		case <-a.expiryReady:
		}
		if ctx.Err() != nil {
			return
		}
	}
	// Resume interrupted or partial expiry marks promptly after restart once
	// startup migration and runtime readiness complete.
	if marks, err := a.meta.ExpiryMarks(ctx, 1); err == nil && len(marks) > 0 {
		a.nudgeExpiry()
	}
	arm := func(d time.Duration) (<-chan time.Time, func()) {
		if a.expiryAfter != nil {
			return a.expiryAfter(d), func() {}
		}
		t := time.NewTimer(d)
		return t.C, func() { t.Stop() }
	}
	periodic, stopPeriodic := arm(archiveExpiryInterval)
	defer func() { stopPeriodic() }()
	var throttled <-chan time.Time
	stopThrottled := func() {}
	defer func() { stopThrottled() }()
	runDue := func() {
		now := a.now()
		a.expiryMu.Lock()
		last := a.expiryLastPass
		if !last.IsZero() && now.Sub(last) < archiveExpiryInterval {
			wait := archiveExpiryInterval - now.Sub(last)
			a.expiryMu.Unlock()
			if throttled == nil {
				throttled, stopThrottled = arm(wait)
			}
			return
		}
		a.expiryLastPass = now
		a.expiryMu.Unlock()
		stopThrottled()
		throttled, stopThrottled = nil, func() {}
		n, err := a.expiryPass(ctx)
		if err != nil && ctx.Err() == nil {
			a.logWorker(err)
		}
		if a.expiryPassDone != nil {
			a.expiryPassDone(n, err)
		}
		stopPeriodic()
		periodic, stopPeriodic = arm(archiveExpiryInterval)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.expiryWake:
			runDue()
		case <-throttled:
			stopThrottled()
			throttled, stopThrottled = nil, func() {}
			runDue()
		case <-periodic:
			runDue()
		}
	}
}

// expiryPass executes one bounded, single-flight retention expiry pass:
// first draining bounded pending/partial journal marks, then scanning at most
// archiveExpiryScanBudget indexed catalog candidates past the RAM keyset cursor
// and deleting at most archiveExpiryDelBudget sessions.
func (a *sessionArchive) expiryPass(ctx context.Context) (int, error) {
	if !a.expiryEnabled() || !a.expiryPassing.CompareAndSwap(false, true) {
		return 0, nil
	}
	defer a.expiryPassing.Store(false)
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	deleted := 0
	markedIDs := map[string]bool{}
	marks, err := a.meta.ExpiryMarks(ctx, archiveExpiryMarkBudget)
	if err != nil {
		return 0, err
	}
	for _, mark := range marks {
		if err := ctx.Err(); err != nil {
			return deleted, err
		}
		if deleted >= archiveExpiryDelBudget {
			break
		}
		markedIDs[mark.ReplyID] = true
		done, err := a.retryExpiryMark(ctx, mark)
		if err != nil {
			if ctx.Err() != nil {
				return deleted, err
			}
			a.logWorker(err)
			continue
		}
		if done {
			deleted++
		}
	}
	if deleted >= archiveExpiryDelBudget {
		return deleted, nil
	}
	now := a.now()
	retention := a.retention()
	cutoff := now.Add(-retention).UnixMilli()
	candidates, err := a.meta.CatalogExpiryCandidates(ctx, cutoff, a.expiryCursor, archiveExpiryScanBudget)
	if err != nil {
		return deleted, err
	}
	a.expiryCandidatesRead.Add(int64(len(candidates)))
	if len(candidates) > 0 {
		candIDs := make([]string, 0, len(candidates))
		for _, c := range candidates {
			if ValidReplyID(c.ReplyID) && !markedIDs[c.ReplyID] {
				candIDs = append(candIDs, c.ReplyID)
			}
		}
		if len(candIDs) > 0 {
			if batchMarked, err := a.meta.ExpiryMarked(ctx, candIDs); err == nil {
				for id := range batchMarked {
					markedIDs[id] = true
				}
			}
		}
	}
	tried := map[string]bool{}
	stoppedByBudget := false
	for _, cand := range candidates {
		if err := ctx.Err(); err != nil {
			return deleted, err
		}
		if deleted >= archiveExpiryDelBudget {
			stoppedByBudget = true
			break
		}
		key := wsmeta.ExpiryCursor{BasisAt: cand.ExpiryBasisAt, ReplyID: cand.ReplyID}
		if !ValidReplyID(cand.ReplyID) || tried[cand.ReplyID] || markedIDs[cand.ReplyID] {
			a.expiryCursor = &key
			continue
		}
		n, deferred, err := a.expireCandidate(ctx, cand, now, retention, archiveExpiryDelBudget-deleted, tried)
		if deferred {
			stoppedByBudget = true
			break
		}
		a.expiryCursor = &key
		if err != nil {
			if ctx.Err() != nil {
				return deleted, err
			}
			a.logWorker(err)
			continue
		}
		deleted += n
	}
	if !stoppedByBudget && ctx.Err() == nil && len(candidates) < archiveExpiryScanBudget {
		a.expiryCursor = nil
	}
	return deleted, nil
}

func (a *sessionArchive) retryExpiryMark(ctx context.Context, mark wsmeta.ExpiryMark) (bool, error) {
	id := mark.ReplyID
	if !ValidReplyID(id) {
		return false, nil
	}
	rows, err := a.meta.CatalogGet(ctx, []string{id})
	if err != nil {
		return false, err
	}
	if row, has := rows[id]; has {
		groupIDs, leadID, isChild, classified := a.childMarkGroup(ctx, id, row)
		if !classified {
			// Ambiguous SQL/discovery evidence never falls back to the generic
			// ExpireCommit path.
			return false, nil
		}
		standaloneLead := row.ExpiryClass == "retired_lead" && leadID == id && len(groupIDs) == 1 && groupIDs[0] == id
		if isChild || standaloneLead {
			return a.retryChildExpiryMark(ctx, mark, row, leadID, groupIDs, a.now(), a.retention())
		}
	}
	trash := a.expiringDir(id)
	loc := wsmeta.ArchiveLocation(mark.Location)
	a.mu.Lock()
	release := a.lane([]string{id})
	if err := a.recoverID(ctx, id); err != nil {
		release()
		a.mu.Unlock()
		return false, err
	}
	a.expiryDirsTouched.Add(1)
	trashExists := archiveExists(trash)
	if !trashExists {
		origExists := false
		if mark.State == wsmeta.ExpiryPending {
			orig := SessionDir(a.dir, id)
			if loc == wsmeta.ArchiveArchived {
				if row, err := a.row(ctx, id); err == nil && validArchiveBucket(row.BucketDate) {
					orig = ArchivedSessionDir(a.dir, row.BucketDate, id)
				} else {
					orig = ""
				}
			}
			if orig != "" {
				a.expiryDirsTouched.Add(1)
				origExists = archiveExists(orig)
			}
		}
		if origExists {
			// Crash occurred after MarkExpiry(pending) and before rename: clear
			// the mark and leave the session untouched for a fresh recheck.
			err := a.meta.ClearExpiryMark(ctx, id)
			a.invalidate(id)
			release()
			a.mu.Unlock()
			return false, err
		}
		release()
		a.mu.Unlock()
		if err := a.reconcileExpiredOwner(ctx, id, loc, a.isHostedForExpiry(ctx, id), false); err != nil {
			if ctx.Err() == nil {
				a.rotateExpiryPartial(ctx, id, mark.UpdatedAt)
			}
			return false, err
		}
		if err := a.meta.ExpireCommit(context.WithoutCancel(ctx), id); err != nil {
			return false, err
		}
		a.finishExpiredCache(id)
		return true, nil
	}
	release()
	a.mu.Unlock()
	if err := a.reconcileExpiredOwner(ctx, id, loc, a.isHostedForExpiry(ctx, id), false); err != nil {
		if ctx.Err() == nil {
			a.rotateExpiryPartial(ctx, id, mark.UpdatedAt)
		}
		return false, err
	}
	a.expiryDirsTouched.Add(1)
	if err := a.removeTrash(trash); err != nil {
		a.rotateExpiryPartial(ctx, id, mark.UpdatedAt)
		return false, nil
	}
	if err := a.meta.ExpireCommit(context.WithoutCancel(ctx), id); err != nil {
		return false, err
	}
	a.finishExpiredCache(id)
	return true, nil
}

// rotateExpiryPartial advances updated_at monotonically so persistent
// reconcile or trash-removal failures move to the tail of the partial queue
// even under a frozen test clock, preventing head-of-line starvation.
func (a *sessionArchive) rotateExpiryPartial(ctx context.Context, id string, prevUpdatedAt int64) {
	at := a.now().UnixMilli()
	if at <= prevUpdatedAt {
		at = prevUpdatedAt + 1
	}
	_ = a.meta.MarkExpiryPartial(context.WithoutCancel(ctx), id, at)
}

func (a *sessionArchive) finishExpiredCache(id string) {
	a.mu.Lock()
	a.invalidate(id)
	a.coldReads.forget(id)
	a.mu.Unlock()
	a.dropHotExpiry(id)
	a.expiryDeleted.Add(1)
}

func (a *sessionArchive) isHostedForExpiry(ctx context.Context, id string) bool {
	if a.daemon != nil {
		if _, ok := a.daemon.agentRecord(id); ok {
			return true
		}
	}
	if a.rt != nil {
		if facts := a.rt.ArchiveFacts([]string{id}); facts[id].Known {
			return true
		}
	}
	if a.meta != nil {
		if _, ok, err := a.meta.Record(ctx, id); err == nil && ok {
			return true
		}
		if _, ok, err := a.meta.DurableAgentRecord(ctx, id); err == nil && ok {
			return true
		}
	}
	return false
}

type expiryRecordFacts struct {
	Lead             bool   `json:"lead"`
	CompanionRole    string `json:"companion_role"`
	MiniOwnerReplyID string `json:"mini_owner_reply_id"`
	ClosedAt         string `json:"closed_at"`
	HandedOffAt      string `json:"handed_off_at"`
	HolderID         string `json:"holder_id"`
	Backend          string `json:"backend"`
	Parent           *struct {
		Kind    string `json:"kind"`
		ReplyID string `json:"reply_id"`
	} `json:"parent"`
}

func (r expiryRecordFacts) asAgentRecordEnd() agentRecordEnd {
	end := agentRecordEnd{
		Lead:        r.Lead,
		ClosedAt:    r.ClosedAt,
		HandedOffAt: r.HandedOffAt,
		HolderID:    r.HolderID,
		Backend:     r.Backend,
	}
	if r.Parent != nil {
		end.Parent = &struct {
			Kind    string `json:"kind"`
			ReplyID string `json:"reply_id"`
		}{Kind: r.Parent.Kind, ReplyID: r.Parent.ReplyID}
	}
	return end
}

func (r expiryRecordFacts) retired() bool {
	return r.asAgentRecordEnd().retired()
}

func (r expiryRecordFacts) endedAt() time.Time {
	return r.asAgentRecordEnd().endedAt()
}

func (a *sessionArchive) lookupExpiryRecord(ctx context.Context, id string) (expiryRecordFacts, bool, bool) {
	if a.daemon != nil {
		if snap, ok := a.daemon.agentRecord(id); ok {
			rec := expiryRecordFacts{
				Lead:             snap.Lead,
				CompanionRole:    snap.CompanionRole,
				MiniOwnerReplyID: snap.MiniOwnerReplyID,
				ClosedAt:         snap.ClosedAt,
				HandedOffAt:      snap.HandedOffAt,
				HolderID:         snap.HolderID,
				Backend:          snap.Backend,
			}
			if snap.Parent != nil {
				rec.Parent = &struct {
					Kind    string `json:"kind"`
					ReplyID string `json:"reply_id"`
				}{Kind: snap.Parent.Kind, ReplyID: snap.Parent.ReplyID}
			}
			return rec, true, false
		}
	}
	if a.meta != nil {
		ar, found, err := a.meta.Record(ctx, id)
		if err != nil {
			return expiryRecordFacts{}, false, true
		}
		if found {
			var rec expiryRecordFacts
			if err := json.Unmarshal(ar.JSON, &rec); err != nil {
				return expiryRecordFacts{}, true, true
			}
			return rec, true, false
		}
		dur, found, err := a.meta.DurableAgentRecord(ctx, id)
		if err != nil {
			return expiryRecordFacts{}, false, true
		}
		if found {
			var rec expiryRecordFacts
			if err := json.Unmarshal(dur.JSON, &rec); err != nil {
				return expiryRecordFacts{}, true, true
			}
			if rec.Backend == "" {
				rec.Backend = dur.Backend
			}
			return rec, true, false
		}
	}
	return expiryRecordFacts{}, false, false
}

func (a *sessionArchive) collectArchivedMemberFacts(ctx context.Context, id string, row wsmeta.CatalogRow, src string, now time.Time) (archiveFacts, expiryRecordFacts, bool, error) {
	a.expiryFactsCollected.Add(1)
	var session Session
	if len(row.RowJSON) > 0 {
		_ = json.Unmarshal(row.RowJSON, &session)
	}
	session.ReplyID = id
	f := archiveFacts{Catalog: row}
	if a.daemon != nil && a.daemon.support != nil {
		if owner, ok := a.daemon.support.(interface{ ArchiveSupportIDs() []string }); ok {
			for _, sid := range owner.ArchiveSupportIDs() {
				if sid == id {
					f.Support = true
					break
				}
			}
		} else {
			f.Uncertain = true
		}
	}
	if a.rt != nil {
		f.Runtime = a.rt.ArchiveFacts([]string{id})[id]
	}
	rec, hasRec, recUncertain := a.lookupExpiryRecord(ctx, id)
	if recUncertain {
		f.Uncertain = true
	}
	if hasRec && !f.Runtime.Known {
		f.Runtime.Known = true
		f.Runtime.Lead = rec.Lead
		f.Runtime.CompanionRole = rec.CompanionRole
		f.Runtime.MiniOwnerReplyID = rec.MiniOwnerReplyID
		f.Runtime.Closed = rec.ClosedAt != ""
		f.Runtime.Retired = rec.retired()
		f.Runtime.EndedAt = rec.endedAt()
		if rec.HolderID != "" {
			f.Runtime.Busy = true
		}
		if rec.Parent != nil {
			f.Runtime.Parent = rec.Parent.ReplyID
		}
	}
	regPath := filepath.Join(src, registrationFileName)
	raw, err := os.ReadFile(regPath)
	if err == nil {
		var reg Registration
		if err := json.Unmarshal(raw, &reg); err != nil {
			f.Uncertain = true
		} else {
			reg.ReplyID = id
			session.Registration = reg
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		f.Uncertain = true
	}
	if st, err := os.Stat(src); err == nil {
		f.DirMtime = st.ModTime()
	}
	session.Lifecycle = DeriveSessionLifecycle(session.Registration, session.Hidden, now)
	f.Session = session
	return f, rec, hasRec, nil
}

func (a *sessionArchive) discoverExpiryGroup(ctx context.Context, cand wsmeta.ExpiryCandidate, row wsmeta.CatalogRow) ([]string, string, error) {
	id := cand.ReplyID
	seen := map[string]bool{id: true}
	group := []string{id}
	add := func(v string) bool {
		if v == "" || seen[v] || !ValidReplyID(v) {
			return false
		}
		seen[v] = true
		group = append(group, v)
		return true
	}
	var rt ArchiveRuntimeFacts
	if a.rt != nil {
		rt = a.rt.ArchiveFacts([]string{id})[id]
	}
	var parentLink string
	var miniOwner string
	var isChild bool
	if row.Location == wsmeta.ArchiveArchived {
		if !validArchiveBucket(row.BucketDate) {
			return nil, "", errors.New("archived expiry bucket invalid")
		}
		if rec, hasRec, uncertain := a.lookupExpiryRecord(ctx, id); uncertain {
			return nil, "", errors.New("expiry group metadata unavailable")
		} else if hasRec {
			if rt.Known && rt.Parent != "" && rec.Parent != nil && rec.Parent.ReplyID != "" && rt.Parent != rec.Parent.ReplyID {
				return nil, "", errors.New("expiry group parent conflict")
			}
			if !rt.Known {
				rt.Known = true
				rt.Lead = rec.Lead
				rt.MiniOwnerReplyID = rec.MiniOwnerReplyID
				if rec.Parent != nil {
					rt.Parent = rec.Parent.ReplyID
				}
			} else {
				rt.Lead = rt.Lead || rec.Lead
				if rt.Parent == "" && rec.Parent != nil {
					rt.Parent = rec.Parent.ReplyID
				}
				if rt.MiniOwnerReplyID == "" {
					rt.MiniOwnerReplyID = rec.MiniOwnerReplyID
				}
			}
		}
		miniOwner = rt.MiniOwnerReplyID
		isChild = rt.Parent != ""
		if isChild {
			parentLink = rt.Parent
		}
		if miniOwner != "" && row.GroupID == miniOwner {
			add(miniOwner)
		}
	} else {
		var isAgent bool
		if s, ok := a.idx.PeekSession(id); ok {
			isAgent = s.Agent
		}
		miniOwner = rt.MiniOwnerReplyID
		isChild = rt.Parent != "" || (isAgent && !rt.Lead)
		if isChild && rt.Parent != "" {
			parentLink = rt.Parent
		}
		if miniOwner != "" {
			// A mini-assistant never expires independently of its owner.
			if _, ok := a.idx.PeekSession(miniOwner); ok {
				add(miniOwner)
			} else if rows, err := a.meta.CatalogGet(ctx, []string{miniOwner}); err != nil {
				return nil, "", err
			} else if _, ok := rows[miniOwner]; ok {
				add(miniOwner)
			}
		}
	}
	a.expandExpiryRelated(id, isChild, parentLink, &group, add)
	sort.Strings(group)
	return group, parentLink, nil
}

func (a *sessionArchive) expandExpiryRelated(id string, isChild bool, parentLink string, group *[]string, add func(string) bool) {
	discovery, ok := a.rt.(SessionArchiveRelations)
	if !ok {
		return
	}
	frontier := []string{id}
	for len(frontier) > 0 && len(*group) <= archiveExpiryDelBudget+1 {
		var next []string
		for _, v := range discovery.ArchiveRelatedIDs(frontier) {
			if isChild && v == parentLink {
				// A closed subagent of an open/archived lead expires on its
				// own subtree without pulling its parent into the group.
				continue
			}
			if add(v) {
				next = append(next, v)
			}
		}
		frontier = next
	}
}

type expiryMemberPlan struct {
	id            string
	loc           wsmeta.ArchiveLocation
	src           string
	trash         string
	hosted        bool
	runnerHandled bool
	forgotAlready bool
}

func expiryDeadlineReached(basis time.Time, retention time.Duration, now time.Time) bool {
	if basis.IsZero() {
		return false
	}
	deadline := time.UnixMilli(basis.UnixMilli()).Add(retention)
	return !deadline.After(now)
}

func (a *sessionArchive) expireCandidate(ctx context.Context, cand wsmeta.ExpiryCandidate, now time.Time, retention time.Duration, budget int, tried map[string]bool) (int, bool, error) {
	rows, err := a.meta.CatalogGet(ctx, []string{cand.ReplyID})
	if err != nil {
		return 0, false, err
	}
	row, ok := rows[cand.ReplyID]
	if !ok || (row.Location != wsmeta.ArchiveHot && row.Location != wsmeta.ArchivePendingHot && row.Location != wsmeta.ArchiveArchived) {
		tried[cand.ReplyID] = true
		return 0, false, nil
	}
	var rawSeed json.RawMessage
	if recs, _, err := a.meta.SessionGCRecords(ctx, []string{cand.ReplyID}); err == nil {
		rawSeed = recs[cand.ReplyID]
	} else {
		return 0, false, err
	}
	rtSeed := ArchiveRuntimeFacts{}
	if a.rt != nil {
		rtSeed = a.rt.ArchiveFacts([]string{cand.ReplyID})[cand.ReplyID]
	}
	childSeed := row.ExpiryClass == "closed_subagent"
	if !childSeed && rtSeed.Known && rtSeed.Parent != "" && !rtSeed.Lead {
		childSeed = true
	}
	if !childSeed && len(rawSeed) > 0 {
		rec, _, ok := parseRawRecordClock(rawSeed)
		if !ok {
			tried[cand.ReplyID] = true
			return 0, false, nil
		}
		if rec.Parent != nil && !rec.Lead {
			childSeed = true
		}
	}
	var groupIDs []string
	var parentLink string
	if childSeed {
		groupIDs, parentLink, err = a.childExpiryGroup(ctx, cand.ReplyID, row, rawSeed, rtSeed)
	} else {
		groupIDs, parentLink, err = a.discoverExpiryGroup(ctx, cand, row)
	}
	if err != nil {
		return 0, false, err
	}
	if len(groupIDs) == 0 {
		tried[cand.ReplyID] = true
		return 0, false, nil
	}
	if len(groupIDs) > budget {
		if budget < archiveExpiryDelBudget {
			return 0, true, nil
		}
		// A single group larger than the full per-pass budget cannot expire
		// without violating the per-pass delete cap.
		for _, id := range groupIDs {
			tried[id] = true
		}
		return 0, false, nil
	}
	for _, id := range groupIDs {
		tried[id] = true
	}
	groupRows, err := a.meta.CatalogGet(ctx, groupIDs)
	if err != nil {
		return 0, false, err
	}
	hasChildGroup := false
	leadID := ""
	for _, id := range groupIDs {
		gr, ok := groupRows[id]
		if !ok {
			return 0, false, nil
		}
		if gr.ExpiryClass == "closed_subagent" {
			hasChildGroup = true
		}
		if gr.ExpiryClass == "retired_lead" {
			leadID = id
		}
	}
	if hasChildGroup {
		deleted, deferred, err := a.expireChildGroup(ctx, groupIDs, leadID, now, retention)
		return deleted, deferred, err
	}
	if len(groupIDs) == 1 && groupIDs[0] == cand.ReplyID && leadID == cand.ReplyID && row.ExpiryClass == "retired_lead" &&
		(row.Location == wsmeta.ArchiveHot || row.Location == wsmeta.ArchivePendingHot) {
		hot := SessionDir(a.dir, cand.ReplyID)
		a.expiryDirsTouched.Add(1)
		st, statErr := os.Lstat(hot)
		switch {
		case statErr == nil && st.IsDir():
			// Normal hot flow handles present directories.
		case statErr == nil:
			return 0, false, nil
		case errors.Is(statErr, os.ErrNotExist):
			return a.expireAbsentHotRetiredLead(ctx, cand.ReplyID, now, retention)
		default:
			return 0, false, nil
		}
	}
	var checker AgentForgetChecker
	var forgetter AgentForgetter
	if a.daemon != nil && a.daemon.agents != nil {
		checker, _ = a.daemon.agents.(AgentForgetChecker)
		forgetter, _ = a.daemon.agents.(AgentForgetter)
	}
	captured := make(map[string]bool, len(groupIDs)+1)
	for _, id := range groupIDs {
		captured[id] = true
	}
	if parentLink != "" {
		captured[parentLink] = true
	}
	var moved []expiryMemberPlan
	var quarantineMs int64
	for attempt := 0; attempt < 2; attempt++ {
		a.mu.Lock()
		release := a.lane(groupIDs)
		unlockAll := func() {
			release()
			a.mu.Unlock()
		}
		for _, id := range groupIDs {
			if err := a.recoverID(ctx, id); err != nil {
				unlockAll()
				return 0, false, err
			}
		}
		marked, err := a.meta.ExpiryMarked(ctx, groupIDs)
		if err != nil {
			unlockAll()
			return 0, false, err
		}
		if len(marked) > 0 {
			unlockAll()
			return 0, false, nil
		}
		groupRows, err := a.meta.CatalogGet(ctx, groupIDs)
		if err != nil {
			unlockAll()
			return 0, false, err
		}
		// If any group member acquired a new related session outside our locked
		// closure between discovery and lock, skip cleanly.
		if discovery, ok := a.rt.(SessionArchiveRelations); ok {
			for _, rel := range discovery.ArchiveRelatedIDs(groupIDs) {
				if !captured[rel] {
					unlockAll()
					return 0, false, nil
				}
			}
		}
		now = a.now()
		plan := make([]expiryMemberPlan, 0, len(groupIDs))
		var needMiniClose []string
		for _, id := range groupIDs {
			r, ok := groupRows[id]
			if !ok || (r.Location != wsmeta.ArchiveHot && r.Location != wsmeta.ArchivePendingHot && r.Location != wsmeta.ArchiveArchived) {
				unlockAll()
				return 0, false, nil
			}
			if a.recentAdmission(id) {
				unlockAll()
				return 0, false, nil
			}
			if r.PromotedAt > 0 && now.Sub(time.UnixMilli(r.PromotedAt)) < 24*time.Hour {
				unlockAll()
				return 0, false, nil
			}
			if r.Location == wsmeta.ArchiveArchived {
				hotDir := SessionDir(a.dir, id)
				a.expiryDirsTouched.Add(1)
				if archiveExists(hotDir) {
					unlockAll()
					return 0, false, nil
				}
				if _, inHot := a.idx.PeekSession(id); inHot {
					unlockAll()
					return 0, false, nil
				}
				if !validArchiveBucket(r.BucketDate) {
					unlockAll()
					return 0, false, nil
				}
				src := ArchivedSessionDir(a.dir, r.BucketDate, id)
				a.expiryDirsTouched.Add(1)
				if !archiveExists(src) {
					unlockAll()
					return 0, false, nil
				}
				if wslive.RingPinned(wslive.RingDir(src)) || (a.daemon != nil && a.daemon.live.hasOwner(id)) {
					unlockAll()
					return 0, false, nil
				}
				f, rec, hasRec, err := a.collectArchivedMemberFacts(ctx, id, r, src, now)
				if err != nil {
					unlockAll()
					return 0, false, err
				}
				fm := map[string]archiveFacts{id: f}
				if err := a.populateParentClosed(ctx, fm); err != nil {
					unlockAll()
					return 0, false, err
				}
				f = fm[id]
				if f.Runtime.Resident || f.Runtime.ExecLive > 0 || f.Runtime.CronHeld || f.Runtime.CronScheduled || f.Runtime.TurnOpen || f.Runtime.Busy {
					unlockAll()
					return 0, false, nil
				}
				if f.Runtime.Known && !f.Runtime.Closed && !f.Runtime.Retired {
					unlockAll()
					return 0, false, nil
				}
				if hasRec && (retainsPiHistory(rec.Backend) || !rec.retired()) {
					unlockAll()
					return 0, false, nil
				}
				if f.Session.Registration.Agent && !hasRec && !f.Runtime.Known {
					unlockAll()
					return 0, false, nil
				}
				if f.Session.Registration.Live(now) {
					unlockAll()
					return 0, false, nil
				}
				if last := f.Session.Registration.LastSeen(); !last.IsZero() && !expiryDeadlineReached(last, retention, now) {
					unlockAll()
					return 0, false, nil
				}
				cl, basis := archiveExpiry(f, now)
				if cl == "" || !expiryDeadlineReached(basis, retention, now) {
					unlockAll()
					return 0, false, nil
				}
				hosted := hasRec || f.Session.Hosted || f.Session.Agent || f.Runtime.Known
				if hosted && checker != nil && !checker.CanForgetClosed(id) {
					unlockAll()
					return 0, false, nil
				}
				plan = append(plan, expiryMemberPlan{
					id:     id,
					loc:    wsmeta.ArchiveArchived,
					src:    src,
					trash:  a.expiringDir(id),
					hosted: hosted,
				})
				continue
			}
			// Hot or pending-hot candidate.
			src := SessionDir(a.dir, id)
			a.expiryDirsTouched.Add(1)
			st, statErr := os.Stat(src)
			if statErr != nil || !st.IsDir() {
				unlockAll()
				return 0, false, nil
			}
			// Capture directory mtime BEFORE TryLockRegistration creates
			// registration.lock inside src, which bumps src's ModTime to wall now.
			preLockMtime := st.ModTime()
			if wslive.RingPinned(wslive.RingDir(src)) || (a.daemon != nil && a.daemon.live.hasOwner(id)) {
				unlockAll()
				return 0, false, nil
			}
			unlockReg, locked, err := TryLockRegistration(a.dir, id)
			if err != nil {
				unlockAll()
				return 0, false, err
			}
			if !locked {
				unlockAll()
				return 0, false, nil
			}
			freshReg, readErr := ReadRegistrationFresh(a.dir, id)
			unlockReg()
			if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
				unlockAll()
				return 0, false, nil
			}
			factsMap, err := a.collectArchiveFacts(ctx, []string{id}, true)
			if err != nil {
				unlockAll()
				return 0, false, err
			}
			a.expiryFactsCollected.Add(1)
			if err := a.populateParentClosed(ctx, factsMap); err != nil {
				unlockAll()
				return 0, false, err
			}
			f := factsMap[id]
			if !preLockMtime.IsZero() {
				f.DirMtime = preLockMtime
			}
			if readErr == nil {
				f.Session.Registration = freshReg
				f.Session.ReplyID = id
				f.Session.Lifecycle = DeriveSessionLifecycle(freshReg, f.Session.Hidden, now)
			}
			rec, hasRec, recUncertain := a.lookupExpiryRecord(ctx, id)
			if recUncertain {
				unlockAll()
				return 0, false, nil
			}
			if hasRec && (retainsPiHistory(rec.Backend) || !rec.retired()) {
				unlockAll()
				return 0, false, nil
			}
			if f.Runtime.Known && !f.Runtime.Closed && !f.Runtime.Retired {
				unlockAll()
				return 0, false, nil
			}
			if readErr == nil {
				if freshReg.Agent && !hasRec && !f.Runtime.Known {
					unlockAll()
					return 0, false, nil
				}
				if freshReg.Live(now) || (a.daemon != nil && a.daemon.regLive(freshReg, now)) {
					unlockAll()
					return 0, false, nil
				}
				if last := freshReg.LastSeen(); !last.IsZero() && !expiryDeadlineReached(last, retention, now) {
					unlockAll()
					return 0, false, nil
				}
			} else if hasRec {
				// A hosted session with no readable registration is left to its runner.
				unlockAll()
				return 0, false, nil
			}
			if f.Runtime.Resident || f.Runtime.ExecLive > 0 || f.Runtime.CronHeld || f.Runtime.CronScheduled || f.Runtime.TurnOpen || f.Runtime.Busy {
				unlockAll()
				return 0, false, nil
			}
			cl, basis := archiveExpiry(f, now)
			if cl == "" || !expiryDeadlineReached(basis, retention, now) {
				unlockAll()
				return 0, false, nil
			}
			hosted := hasRec || f.Session.Hosted || f.Session.Agent || f.Runtime.Known
			if hosted && checker != nil && !checker.CanForgetClosed(id) {
				unlockAll()
				return 0, false, nil
			}
			if attempt == 0 && a.daemon != nil && a.daemon.mini != nil && hasRec && rec.Lead && rec.Parent == nil && rec.CompanionRole == "" {
				needMiniClose = append(needMiniClose, id)
			}
			plan = append(plan, expiryMemberPlan{
				id:     id,
				loc:    r.Location,
				src:    src,
				trash:  a.expiringDir(id),
				hosted: hosted,
			})
		}
		// Close owned mini-assistants ONLY after full group eligibility passes,
		// and outside archive.mu/lanes to preserve lock order (miniEntry.mu may
		// enter runner/archive callbacks), then re-verify once under locks.
		if len(needMiniClose) > 0 {
			unlockAll()
			for _, id := range needMiniClose {
				if !a.daemon.closeMiniBeforePrune(id) {
					return 0, false, nil
				}
			}
			continue
		}
		// If a legacy AgentForgetter without AgentForgetChecker is wired, gate
		// before mutating disk so a refusal leaves every member untouched.
		if checker == nil && forgetter != nil {
			for i := range plan {
				if plan[i].loc != wsmeta.ArchiveArchived && plan[i].hosted {
					if !forgetter.ForgetClosed(plan[i].id) {
						unlockAll()
						return 0, false, nil
					}
					plan[i].forgotAlready = true
				}
			}
		}
		if err := os.MkdirAll(filepath.Join(a.dir, sessionsExpiringDirName), 0o755); err != nil {
			unlockAll()
			return 0, false, err
		}
		nowMs := now.UnixMilli()
		quarantineMs = nowMs
		rollbackQuarantine := func() {
			noCancel := context.WithoutCancel(ctx)
			for i := len(moved) - 1; i >= 0; i-- {
				p := moved[i]
				if err := renameRetry(noCancel, a.rename, p.trash, p.src); err == nil {
					_ = a.meta.ClearExpiryMark(noCancel, p.id)
				}
				a.invalidate(p.id)
			}
		}
		for _, p := range plan {
			trashRel := filepath.ToSlash(filepath.Join(sessionsExpiringDirName, p.id))
			mark := wsmeta.ExpiryMark{
				ReplyID:   p.id,
				State:     wsmeta.ExpiryPending,
				Location:  string(p.loc),
				Trash:     trashRel,
				CreatedAt: nowMs,
				UpdatedAt: nowMs,
			}
			if err := a.meta.MarkExpiry(ctx, mark); err != nil {
				rollbackQuarantine()
				unlockAll()
				return 0, false, err
			}
			a.expiryDirsTouched.Add(1)
			if err := renameRetry(ctx, a.rename, p.src, p.trash); err != nil {
				_ = a.meta.ClearExpiryMark(context.WithoutCancel(ctx), p.id)
				a.invalidate(p.id)
				rollbackQuarantine()
				unlockAll()
				return 0, false, nil
			}
			moved = append(moved, p)
			a.invalidate(p.id)
		}
		unlockAll()
		break
	}
	// Quarantine is durable and atomic; perform owner cleanup, RemoveAll, and
	// ExpireCommit outside archive.mu and index lanes so interactive operations
	// never block on disk removal or runner locks.
	deleted := 0
	for _, p := range moved {
		if err := a.reconcileExpiredOwner(ctx, p.id, p.loc, p.hosted, p.forgotAlready); err != nil {
			if ctx.Err() == nil {
				a.rotateExpiryPartial(ctx, p.id, quarantineMs)
			}
			a.logWorker(err)
			continue
		}
		a.expiryDirsTouched.Add(1)
		if err := a.removeTrash(p.trash); err != nil {
			a.rotateExpiryPartial(ctx, p.id, quarantineMs)
			continue
		}
		if err := a.meta.ExpireCommit(context.WithoutCancel(ctx), p.id); err != nil {
			a.logWorker(err)
			continue
		}
		a.finishExpiredCache(p.id)
		deleted++
	}
	return deleted, false, nil
}

func (a *sessionArchive) reconcileExpiredOwner(ctx context.Context, id string, loc wsmeta.ArchiveLocation, hosted, forgotAlready bool) error {
	a.forget(id)
	a.dropHotExpiry(id)
	wslive.DropRing(wslive.RingDir(SessionDir(a.dir, id)))
	wslive.DropRing(wslive.RingDir(a.expiringDir(id)))
	if loc == wsmeta.ArchiveArchived {
		if hosted {
			if expirer, ok := a.rt.(SessionArchiveExpirer); ok {
				if err := expirer.ExpireArchived(id); err != nil {
					return err
				}
			}
		}
		if a.daemon != nil {
			if err := a.daemon.deleteSessionMeta(id); err != nil {
				a.logWorker(err)
			}
			a.daemon.deleteConvIndexSession(id)
		}
		return nil
	}
	notifyRegistration(a.dir, id, nil)
	if a.idx != nil {
		if _, still := a.idx.PeekSession(id); still {
			a.idx.registrationChanged(id, nil)
		}
	}
	if hosted && a.daemon != nil && a.daemon.agents != nil {
		if checker, ok := a.daemon.agents.(AgentForgetChecker); ok {
			checker.ForgetClosed(id)
		} else if forgetter, ok := a.daemon.agents.(AgentForgetter); ok && !forgotAlready {
			forgetter.ForgetClosed(id)
		}
	} else if hosted {
		if expirer, ok := a.rt.(SessionArchiveExpirer); ok {
			if err := expirer.ExpireArchived(id); err != nil {
				return err
			}
		}
	}
	if a.daemon != nil {
		if err := a.daemon.deleteSessionMeta(id); err != nil {
			a.logWorker(err)
		}
		a.daemon.deleteConvIndexSession(id)
	}
	if a.idx != nil {
		a.idx.scheduleRegistrationRead(id)
	}
	return nil
}
