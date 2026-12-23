package wsdashboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func (a *sessionArchive) expireChildGroup(ctx context.Context, groupIDs []string, leadID string, now time.Time, retention time.Duration) (int, bool, error) {
	// Already-quarantined groups retain catalog evidence and may release now
	// once key absence and every other release condition are proven.
	rows, err := a.meta.CatalogGet(ctx, groupIDs)
	if err != nil {
		return 0, false, err
	}
	if len(rows) == len(groupIDs) {
		hasChild := false
		for _, id := range groupIDs {
			if rows[id].ExpiryClass == "closed_subagent" {
				hasChild = true
				break
			}
		}
		if hasChild && a.childGroupDirsAbsent(rows, groupIDs) {
			p := &childGroupProof{ids: append([]string(nil), groupIDs...), leadID: leadID, rows: rows}
			deleted, _, err := a.releaseQuarantinedChildGroup(ctx, p, a.now(), retention, "", false)
			if errors.Is(err, errChildExpiryClaimChanged) {
				return 0, false, nil
			}
			return deleted, false, err
		}
	}
	p, err := a.proveChildGroup(ctx, groupIDs, leadID, now, retention, false)
	if err != nil {
		return 0, false, err
	}
	if p == nil {
		return 0, false, nil
	}
	var hotChildIDs []string
	for _, id := range groupIDs {
		row := p.rows[id]
		if row.Location != wsmeta.ArchiveArchived && row.ExpiryClass == "closed_subagent" {
			if !p.runtime[id].Known {
				// A hot child needs its real runner generation; never invent
				// runtime facts or pass a lead to the child planner.
				return 0, false, nil
			}
			hotChildIDs = append(hotChildIDs, id)
		}
	}
	var commit ChildGCCommit
	if len(hotChildIDs) > 0 {
		if gp, ok := a.daemon.agents.(ChildGCGroupPlanner); ok {
			commit = gp.PrepareChildGCGroup(ctx, hotChildIDs)
		} else if cp, ok := a.daemon.agents.(ChildGCPlanner); ok && len(hotChildIDs) == 1 {
			commit = cp.PrepareChildGC(ctx, hotChildIDs[0])
		}
		if commit == nil {
			return 0, false, nil
		}
	}
	// Re-probe key availability outside archive locks after any planner pause.
	absent, keyKnown := a.daemon.childKeyAbsence(ctx, groupIDs)
	if !keyKnown {
		return 0, false, nil
	}
	p.evidence.absent, p.evidence.keyKnown = absent, true
	var checker AgentForgetChecker
	if a.daemon != nil && a.daemon.agents != nil {
		checker, _ = a.daemon.agents.(AgentForgetChecker)
		if checker != nil {
			for _, id := range groupIDs {
				if !checker.CanForgetClosed(id) {
					return 0, false, nil
				}
			}
		}
	}
	var moved []expiryMemberPlan
	var runnerFinish func()
	detachCalled := false
	detachFailed := false
	detachSucceeded := false
	var rollbackSafe []string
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
	now = a.now()
	p, err = a.revalidateChildGroupLocked(ctx, p, leadID, now, retention, false)
	if errors.Is(err, errChildExpiryClaimChanged) {
		unlockAll()
		return 0, false, nil
	}
	if err != nil || p == nil {
		unlockAll()
		return 0, false, err
	}
	inGroup := make(map[string]bool, len(groupIDs))
	for _, id := range groupIDs {
		inGroup[id] = true
	}
	allowedOutside := make(map[string]bool)
	for _, id := range groupIDs {
		parents := []string{p.runtime[id].Parent}
		if raw := p.evidence.records[id]; len(raw) > 0 {
			if rec, _, ok := parseRawRecordClock(raw); ok && rec.Parent != nil {
				parents = append(parents, rec.Parent.ReplyID)
			}
		}
		for _, parent := range parents {
			if parent == "" || inGroup[parent] || allowedOutside[parent] {
				continue
			}
			_, lead, closed, present, err := a.childAncestorStatus(ctx, parent)
			if err != nil {
				unlockAll()
				return 0, false, nil
			}
			if !present {
				continue
			}
			if lead && !closed {
				allowedOutside[parent] = true
				continue
			}
			// A closed lead or non-lead ancestor outside the revalidated group
			// means the discovered group is stale.
			unlockAll()
			return 0, false, nil
		}
	}
	if discovery, ok := a.rt.(SessionArchiveRelations); ok {
		for _, rel := range discovery.ArchiveRelatedIDs(groupIDs) {
			if !inGroup[rel] && !allowedOutside[rel] {
				unlockAll()
				return 0, false, nil
			}
		}
	}
	plan := make([]expiryMemberPlan, 0, len(groupIDs))
	hotChildSet := make(map[string]bool, len(hotChildIDs))
	for _, id := range hotChildIDs {
		hotChildSet[id] = true
	}
	for _, id := range groupIDs {
		r := p.rows[id]
		if a.recentAdmission(id) {
			unlockAll()
			return 0, false, nil
		}
		if r.PromotedAt > 0 && now.Sub(time.UnixMilli(r.PromotedAt)) < 24*time.Hour {
			unlockAll()
			return 0, false, nil
		}
		hosted := p.runtime[id].Known || len(p.evidence.records[id]) > 0 || p.sessions[id].Hosted || p.sessions[id].Agent || p.fresh[id].Hosted || p.fresh[id].Agent
		if r.Location == wsmeta.ArchiveArchived {
			if !validArchiveBucket(r.BucketDate) {
				unlockAll()
				return 0, false, nil
			}
			hotDir := SessionDir(a.dir, id)
			if archiveExists(hotDir) {
				unlockAll()
				return 0, false, nil
			}
			if _, inHot := a.idx.PeekSession(id); inHot {
				unlockAll()
				return 0, false, nil
			}
			src := ArchivedSessionDir(a.dir, r.BucketDate, id)
			if !archiveExists(src) {
				unlockAll()
				return 0, false, nil
			}
			if wslive.RingPinned(wslive.RingDir(src)) || (a.daemon != nil && a.daemon.live.hasOwner(id)) {
				unlockAll()
				return 0, false, nil
			}
			plan = append(plan, expiryMemberPlan{id: id, loc: r.Location, src: src, trash: a.expiringDir(id), hosted: hosted})
			continue
		}
		src := SessionDir(a.dir, id)
		st, statErr := os.Stat(src)
		if statErr != nil || !st.IsDir() {
			unlockAll()
			return 0, false, nil
		}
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
		if readErr == nil {
			if r.ExpiryClass == "closed_subagent" && !freshReg.Agent {
				unlockAll()
				return 0, false, nil
			}
			if freshReg.Live(now) || a.daemon.regLive(a.idx.effective(freshReg, now), now) {
				unlockAll()
				return 0, false, nil
			}
			if last := freshReg.LastSeen(); !last.IsZero() && !expiryDeadlineReached(last, retention, now) {
				unlockAll()
				return 0, false, nil
			}
		}
		plan = append(plan, expiryMemberPlan{id: id, loc: r.Location, src: src, trash: a.expiringDir(id), hosted: hosted, runnerHandled: hotChildSet[id]})
	}
	// Re-probe every member before any catalog/disk mutation.
	for _, id := range groupIDs {
		if p.probes[id] == nil || !p.probes[id]() {
			unlockAll()
			return 0, false, nil
		}
	}
	for _, id := range groupIDs {
		if p.rows[id].ExpiryClass == "closed_subagent" {
			ok, err := a.meta.ConfirmChildExpiry(ctx, id, p.bases[id])
			if err != nil || !ok {
				unlockAll()
				return 0, false, err
			}
		}
	}
	if err := os.MkdirAll(filepath.Join(a.dir, sessionsExpiringDirName), 0o755); err != nil {
		unlockAll()
		return 0, false, err
	}
	nowMs := now.UnixMilli()
	markedIDs := make([]string, 0, len(plan))
	clearIDs := func(ids []string) {
		noCancel := context.WithoutCancel(ctx)
		for _, id := range ids {
			_ = a.meta.ClearExpiryMark(noCancel, id)
		}
	}
	allPlanIDs := make([]string, len(plan))
	for i, m := range plan {
		allPlanIDs[i] = m.id
	}
	for _, m := range plan {
		mark := wsmeta.ExpiryMark{ReplyID: m.id, State: wsmeta.ExpiryPending, Location: string(m.loc),
			Trash: filepath.ToSlash(filepath.Join(sessionsExpiringDirName, m.id)), CreatedAt: nowMs, UpdatedAt: nowMs}
		if err := a.meta.MarkExpiry(ctx, mark); err != nil {
			clearIDs(markedIDs)
			unlockAll()
			return 0, false, err
		}
		markedIDs = append(markedIDs, m.id)
	}
	// Detach runs under runner.mu when a planner owns the group; it may only
	// perform bounded direct renames, never retry sleeps or SQL.
	detach := func() bool {
		detachCalled = true
		var done []expiryMemberPlan
		for i, m := range plan {
			a.expiryDirsTouched.Add(1)
			if err := a.rename(m.src, m.trash); err != nil {
				safe := []string{m.id}
				for j := i + 1; j < len(plan); j++ {
					safe = append(safe, plan[j].id)
				}
				var unsafe []string
				for j := len(done) - 1; j >= 0; j-- {
					d := done[j]
					if rerr := a.rename(d.trash, d.src); rerr == nil {
						safe = append(safe, d.id)
					} else {
						unsafe = append(unsafe, d.id)
					}
					a.invalidate(d.id)
				}
				a.invalidate(m.id)
				_ = unsafe
				rollbackSafe = safe
				detachFailed = true
				return false
			}
			done = append(done, m)
		}
		detachSucceeded = true
		return true
	}
	if commit != nil {
		runnerFinish = commit(detach)
		if runnerFinish == nil {
			if !detachCalled {
				clearIDs(allPlanIDs)
			} else if detachFailed {
				clearIDs(rollbackSafe)
			}
			unlockAll()
			return 0, false, nil
		}
	} else if !detach() {
		clearIDs(rollbackSafe)
		unlockAll()
		return 0, false, nil
	}
	if detachFailed || !detachSucceeded {
		if !detachCalled {
			clearIDs(allPlanIDs)
		} else if detachFailed {
			clearIDs(rollbackSafe)
		}
		unlockAll()
		return 0, false, nil
	}
	moved = plan
	for _, m := range moved {
		a.invalidate(m.id)
	}
	unlockAll()
	if runnerFinish != nil {
		runnerFinish()
	}
	cleanupFailed := false
	for _, m := range moved {
		hosted := m.hosted
		if runnerFinish != nil && m.runnerHandled {
			hosted = false // runner commit already detached and cleaned this child
		}
		if err := a.reconcileExpiredOwner(ctx, m.id, m.loc, hosted, false); err != nil {
			if ctx.Err() == nil {
				a.rotateExpiryPartial(ctx, m.id, nowMs)
			}
			a.logWorker(err)
			cleanupFailed = true
			continue
		}
		a.expiryDirsTouched.Add(1)
		if err := a.removeTrash(m.trash); err != nil {
			a.rotateExpiryPartial(ctx, m.id, nowMs)
			cleanupFailed = true
		}
	}
	if cleanupFailed {
		return 0, false, nil
	}
	p.ids = append([]string(nil), groupIDs...)
	p.leadID = leadID
	deleted, ready, err := a.releaseQuarantinedChildGroup(ctx, p, a.now(), retention, "", true)
	if errors.Is(err, errChildExpiryClaimChanged) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if !ready {
		// Quarantine and cleanup are durable; clear the in-flight claim under
		// the lane so a competing claim is rechecked before mutation.
		a.mu.Lock()
		release := a.lane(groupIDs)
		for _, id := range groupIDs {
			_ = a.meta.ClearExpiryMark(context.WithoutCancel(ctx), id)
		}
		release()
		a.mu.Unlock()
		return 0, false, nil
	}
	return deleted, false, nil
}
