package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func sameReplyIDSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]bool, len(a))
	for _, id := range a {
		if seen[id] {
			return false
		}
		seen[id] = true
	}
	for _, id := range b {
		if !seen[id] {
			return false
		}
	}
	return true
}

func childRetryRecordQuiet(rec sessionGCRecord, latest time.Time, cutoff time.Time, lead bool) bool {
	if rec.HostPID != 0 || rec.HolderID != "" || rec.TurnOpen || rec.Alive || rec.Holding || rec.UnreadMail > 0 ||
		rec.CompanionRole != "" || rec.MiniOwnerReplyID != "" ||
		len(rec.Mail) > 0 || len(rec.Queued) > 0 || len(rec.PendingReports) > 0 || len(rec.Reports) > 0 ||
		rec.HeldTurn != nil || rec.QuotaContinuation != nil || rec.PendingCompaction != nil || rec.DurableTurn != nil {
		return false
	}
	if latest.IsZero() || !latest.Before(cutoff) {
		return false
	}
	if lead {
		return rec.Lead && rec.Parent == nil
	}
	return !rec.Lead && rec.Parent != nil && rec.Parent.ReplyID != "" && (rec.ClosedAt != "" || rec.HandedOffAt != "")
}

func childRetryRuntimeQuiet(rt ArchiveRuntimeFacts, class string, cutoff time.Time) bool {
	if !rt.Known {
		return true
	}
	if rt.Resident || rt.Busy || rt.TurnOpen || rt.ExecLive > 0 || rt.CronHeld || rt.CronScheduled || rt.UnreadMail > 0 ||
		rt.CompanionRole != "" || rt.MiniOwnerReplyID != "" || rt.MiniReplyID != "" {
		return false
	}
	for _, at := range []time.Time{rt.CreatedAt, rt.LastActiveAt, rt.EndedAt} {
		if !at.IsZero() && !at.Before(cutoff) {
			return false
		}
	}
	switch class {
	case "closed_subagent":
		return !rt.Lead && (rt.Closed || rt.Retired)
	case "retired_lead":
		return rt.Lead && (rt.Closed || rt.Retired)
	}
	return false
}

func childGroupPathSet(a *sessionArchive, rows map[string]wsmeta.CatalogRow, id string) []string {
	paths := []string{SessionDir(a.dir, id), a.expiringDir(id)}
	if row, ok := rows[id]; ok && row.Location == wsmeta.ArchiveArchived && validArchiveBucket(row.BucketDate) {
		paths = append(paths, ArchivedSessionDir(a.dir, row.BucketDate, id))
	}
	return paths
}

func (a *sessionArchive) childGroupHeldProbes(rows map[string]wsmeta.CatalogRow, ids []string) ([]func() bool, bool) {
	probes := make([]func() bool, 0, len(ids))
	for _, id := range ids {
		for _, path := range childGroupPathSet(a, rows, id) {
			if !archiveExists(path) {
				continue
			}
			probe := wsinbox.ProbeHeldEmpty(wsinbox.Dir(path))
			if probe == nil {
				return nil, false
			}
			probes = append(probes, probe)
		}
	}
	return probes, true
}

func childRetryRegistrationQuiet(id, trash string, now, cutoff time.Time) bool {
	raw, err := os.ReadFile(filepath.Join(trash, registrationFileName))
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	var reg Registration
	if json.Unmarshal(raw, &reg) != nil {
		return false
	}
	if reg.ReplyID != "" && reg.ReplyID != id {
		return false
	}
	if reg.Live(now) {
		return false
	}
	for _, stamp := range []string{reg.RegisteredAt, reg.HeartbeatAt, reg.EndedAt, reg.LastCallAt, reg.HostStoppedAt} {
		if stamp == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || t.IsZero() || !t.Before(cutoff) {
			return false
		}
	}
	if last := reg.LastSeen(); !last.IsZero() && !last.Before(cutoff) {
		return false
	}
	return true
}

func (a *sessionArchive) childGroupRetryFreshLocked(ctx context.Context, p *childGroupProof, now time.Time, retention time.Duration) ([]func() bool, bool) {
	if p == nil || !p.evidence.supportKnown {
		return nil, false
	}
	cutoff := now.Add(-retention)
	for _, id := range p.ids {
		row, ok := p.rows[id]
		if !ok || (row.ExpiryClass != "closed_subagent" && row.ExpiryClass != "retired_lead") {
			return nil, false
		}
		if row.ExpiryBasisAt <= 0 || row.UnreadMail > 0 || row.OpenAsks > 0 || row.OpenAcks > 0 {
			return nil, false
		}
		if !time.UnixMilli(max(row.ExpiryBasisAt, row.PromotedAt)).Before(cutoff) {
			return nil, false
		}
		if p.evidence.support[id] || p.evidence.durable[id] {
			return nil, false
		}
		lead := row.ExpiryClass == "retired_lead"
		if lead && (p.leadID == "" || id != p.leadID) {
			return nil, false
		}
		if raw := p.evidence.records[id]; len(raw) > 0 {
			rec, latest, ok := parseRawRecordClock(raw)
			if !ok || (rec.ReplyID != "" && rec.ReplyID != id) || !childRetryRecordQuiet(rec, latest, cutoff, lead) {
				return nil, false
			}
		}
		if !childRetryRuntimeQuiet(p.runtime[id], row.ExpiryClass, cutoff) {
			return nil, false
		}
		trash := a.expiringDir(id)
		if archiveExists(trash) && !childRetryRegistrationQuiet(id, trash, now, cutoff) {
			return nil, false
		}
	}
	if !p.evidence.keyKnown {
		return nil, false
	}
	for _, id := range p.ids {
		if !p.evidence.absent[id] {
			return nil, false
		}
	}
	return a.childGroupHeldProbes(p.rows, p.ids)
}

// retryChildExpiryMark revalidates child recovery evidence and resumes safe
// cleanup without unconditional ExpireCommit/CatalogDelete.
func (a *sessionArchive) retryChildExpiryMark(ctx context.Context, mark wsmeta.ExpiryMark, row wsmeta.CatalogRow, leadID string, groupIDs []string, now time.Time, retention time.Duration) (bool, error) {
	if a == nil || a.meta == nil || len(groupIDs) == 0 {
		return false, nil
	}
	// sessions.db key probes stay outside archive.mu; the lane serializes
	// retry and release claims over the same mark set.
	absent, keyKnown := a.daemon.childKeyAbsence(ctx, groupIDs)
	var deleted int
	var released *childGroupProof
	var retErr error
	var p *childGroupProof
	var probes []func() bool
	var expectedRows map[string]wsmeta.CatalogRow
	var trash string
	var trashExists bool
	var hosted bool
	var proceedCleanup bool

	func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		release := a.lane(groupIDs)
		defer release()
		_, ok, err := a.retryChildMarkMatchesLocked(ctx, mark)
		if err != nil {
			retErr = err
			return
		}
		if !ok {
			return
		}
		rotate := func() {
			a.rotateChildRetryMarkLocked(ctx, mark)
		}
		markRows, err := a.meta.CatalogGet(ctx, []string{mark.ReplyID})
		if err != nil {
			retErr = err
			return
		}
		row, has := markRows[mark.ReplyID]
		if !has {
			// A surviving mark without its catalog proof cannot be classified.
			rotate()
			return
		}
		if row.Location == wsmeta.ArchiveArchived && !validArchiveBucket(row.BucketDate) {
			rotate()
			return
		}
		trash = a.expiringDir(mark.ReplyID)
		trashExists = archiveExists(trash)
		orig := SessionDir(a.dir, mark.ReplyID)
		if row.Location == wsmeta.ArchiveArchived {
			orig = ArchivedSessionDir(a.dir, row.BucketDate, mark.ReplyID)
		}
		origExists := archiveExists(orig)
		if origExists && !trashExists {
			// Crash after MarkExpiry(pending) before rename (or a restored
			// rollback): nothing was quarantined, so clearing the claim is safe
			// regardless of key-store availability and leaves a fresh pass.
			cleared, err := a.clearChildRetryMarkLocked(ctx, mark)
			if err != nil {
				retErr = err
				return
			}
			if cleared {
				a.invalidate(mark.ReplyID)
			}
			return
		}
		if origExists {
			// Both the original and quarantine tree exist: ambiguous crash state.
			rotate()
			return
		}
		var veto bool
		p, probes, veto, err = a.validateChildRetryProofLocked(ctx, mark, row, leadID, groupIDs, absent, keyKnown, now, retention)
		if err != nil {
			retErr = err
			return
		}
		if veto {
			rotate()
			return
		}
		expectedRows = cloneChildCatalogRows(p.rows)
		if !trashExists {
			// Quarantine directories are already gone. Only a fully proven
			// post-quarantine group releases its catalog and surviving mark.
			n, markOK, ready, err := a.releaseRetryChildGroupLocked(ctx, mark, p, now, retention)
			if err != nil {
				retErr = err
				return
			}
			if !markOK {
				return
			}
			if !ready {
				rotate()
				return
			}
			deleted = n
			released = p
			return
		}
		if err := ctx.Err(); err != nil {
			retErr = err
			return
		}
		for _, probe := range probes {
			if probe == nil || !probe() {
				rotate()
				return
			}
		}
		hosted = p.runtime[mark.ReplyID].Known || len(p.evidence.records[mark.ReplyID]) != 0 || a.isHostedForExpiry(ctx, mark.ReplyID)
		proceedCleanup = true
	}()
	if released != nil {
		a.finishChildGroupCache(released)
		return deleted > 0, retErr
	}
	if retErr != nil || !proceedCleanup {
		return deleted > 0, retErr
	}

	// Owner reconciliation runs callbacks that may reenter the archive, so it
	// runs outside archive.mu and the group lane; the durable quarantine mark
	// fences concurrent access.
	if err := a.reconcileExpiredOwner(ctx, mark.ReplyID, wsmeta.ArchiveLocation(mark.Location), hosted, false); err != nil {
		if ctx.Err() == nil {
			a.rotateRetryChildMark(ctx, mark, groupIDs)
		}
		return false, err
	}

	// Revalidate the mark, status, group and post-reconcile held probes under
	// archive.mu and the group lane before destructive trash removal.
	removeTrash := false
	func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		release := a.lane(groupIDs)
		defer release()
		_, ok, err := a.retryChildMarkMatchesLocked(ctx, mark)
		if err != nil {
			retErr = err
			return
		}
		if !ok {
			return
		}
		rotate := func() {
			a.rotateChildRetryMarkLocked(ctx, mark)
		}
		rowNow, ok := expectedRows[mark.ReplyID]
		if !ok {
			rotate()
			return
		}
		if rowNow.Location == wsmeta.ArchiveArchived && !validArchiveBucket(rowNow.BucketDate) {
			rotate()
			return
		}
		orig := SessionDir(a.dir, mark.ReplyID)
		if rowNow.Location == wsmeta.ArchiveArchived {
			orig = ArchivedSessionDir(a.dir, rowNow.BucketDate, mark.ReplyID)
		}
		if archiveExists(orig) || !archiveExists(trash) {
			rotate()
			return
		}
		freshProbes, veto, err := a.revalidateChildRetryProofLocked(ctx, p, expectedRows, mark, leadID, groupIDs, absent, keyKnown, now, retention)
		if err != nil {
			retErr = err
			return
		}
		if veto {
			rotate()
			return
		}
		probes = freshProbes
		for _, probe := range probes {
			if probe == nil || !probe() {
				rotate()
				return
			}
		}
		removeTrash = true
	}()
	if retErr != nil || !removeTrash {
		return false, retErr
	}

	// Recursive trash removal also runs outside archive.mu and the group lane.
	a.expiryDirsTouched.Add(1)
	if err := a.removeTrash(trash); err != nil {
		a.rotateRetryChildMark(ctx, mark, groupIDs)
		return false, err
	}

	// Refresh sessions.db key absences outside the lock before revalidating the
	// claim, group and shared release proof under archive.mu and the lane.
	absent, keyKnown = a.daemon.childKeyAbsence(ctx, groupIDs)
	func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		release := a.lane(groupIDs)
		defer release()
		_, ok, err := a.retryChildMarkMatchesLocked(ctx, mark)
		if err != nil {
			retErr = err
			return
		}
		if !ok {
			return
		}
		if err := a.refreshChildGroupEvidenceLocked(ctx, p); err != nil {
			retErr = err
			return
		}
		veto, err := a.validateChildRetryGroupRowsLocked(ctx, p, expectedRows, mark.ReplyID, leadID, now)
		if err != nil {
			retErr = err
			return
		}
		if veto {
			a.rotateChildRetryMarkLocked(ctx, mark)
			return
		}
		p.evidence.absent, p.evidence.keyKnown = absent, keyKnown
		n, markOK, ready, err := a.releaseRetryChildGroupLocked(ctx, mark, p, now, retention)
		if err != nil {
			retErr = err
			return
		}
		if !markOK {
			return
		}
		if !ready {
			// Quarantine is durable; keep catalog evidence and release the
			// in-flight claim under the lane so another pass can proceed.
			if _, err := a.clearChildRetryMarkLocked(ctx, mark); err != nil {
				retErr = err
			}
			return
		}
		deleted = n
		released = p
	}()
	if released != nil {
		a.finishChildGroupCache(released)
	}
	return deleted > 0, retErr
}

func cloneChildCatalogRows(rows map[string]wsmeta.CatalogRow) map[string]wsmeta.CatalogRow {
	out := make(map[string]wsmeta.CatalogRow, len(rows))
	for id, row := range rows {
		out[id] = row
	}
	return out
}

func childCatalogRowsUnchanged(expected, fresh map[string]wsmeta.CatalogRow, ids []string) bool {
	if len(expected) != len(ids) || len(fresh) != len(ids) {
		return false
	}
	for _, id := range ids {
		want, ok := expected[id]
		if !ok {
			return false
		}
		got, ok := fresh[id]
		if !ok {
			return false
		}
		if want.ReplyID != got.ReplyID || want.Location != got.Location || want.BucketDate != got.BucketDate ||
			want.ArchiveActivity != got.ArchiveActivity || want.DateSource != got.DateSource || want.ArchiveSeq != got.ArchiveSeq ||
			want.ExpiryClass != got.ExpiryClass || want.ExpiryBasisAt != got.ExpiryBasisAt || want.Tier != got.Tier ||
			want.GroupID != got.GroupID || want.PromotedAt != got.PromotedAt ||
			want.UnreadMail != got.UnreadMail || want.OpenAsks != got.OpenAsks || want.OpenAcks != got.OpenAcks ||
			want.UpdatedAt != got.UpdatedAt {
			return false
		}
	}
	return true
}

// retryChildMarkMatchesLocked requires the durable claim to still match the
// exact mark observed by the caller, including its update time, so stale
// retries never release or clear a different claim.
func (a *sessionArchive) retryChildMarkMatchesLocked(ctx context.Context, mark wsmeta.ExpiryMark) (wsmeta.ExpiryMark, bool, error) {
	marks, err := a.meta.ExpiryMarked(ctx, []string{mark.ReplyID})
	if err != nil {
		return wsmeta.ExpiryMark{}, false, err
	}
	cur, ok := marks[mark.ReplyID]
	if !ok || cur != mark {
		return cur, false, nil
	}
	return cur, true, nil
}

func (a *sessionArchive) rotateChildRetryMarkLocked(ctx context.Context, mark wsmeta.ExpiryMark) {
	if _, ok, err := a.retryChildMarkMatchesLocked(context.WithoutCancel(ctx), mark); err != nil || !ok {
		return
	}
	a.rotateExpiryPartial(ctx, mark.ReplyID, mark.UpdatedAt)
}

func (a *sessionArchive) clearChildRetryMarkLocked(ctx context.Context, mark wsmeta.ExpiryMark) (bool, error) {
	if _, ok, err := a.retryChildMarkMatchesLocked(ctx, mark); err != nil || !ok {
		return false, err
	}
	if err := a.meta.ClearExpiryMark(ctx, mark.ReplyID); err != nil {
		return false, err
	}
	return true, nil
}

func (a *sessionArchive) rotateRetryChildMark(ctx context.Context, mark wsmeta.ExpiryMark, groupIDs []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	release := a.lane(groupIDs)
	defer release()
	a.rotateChildRetryMarkLocked(ctx, mark)
}

func (a *sessionArchive) validateChildRetryProofLocked(ctx context.Context, mark wsmeta.ExpiryMark, row wsmeta.CatalogRow, leadID string, groupIDs []string, absent map[string]bool, keyKnown bool, now time.Time, retention time.Duration) (*childGroupProof, []func() bool, bool, error) {
	rows, err := a.meta.CatalogGet(ctx, groupIDs)
	if err != nil {
		return nil, nil, false, err
	}
	if len(rows) != len(groupIDs) {
		return nil, nil, true, nil
	}
	freshGroup, freshLead, isChild, classified := a.childMarkGroup(ctx, mark.ReplyID, row)
	standaloneLead := standaloneRetiredLeadMarkGroup(row, mark.ReplyID, freshLead, freshGroup, isChild, classified)
	if !classified || freshLead != leadID || !sameReplyIDSet(freshGroup, groupIDs) || (!isChild && !standaloneLead) {
		// Stale group membership or ambiguous discovery vetoes the claim.
		return nil, nil, true, nil
	}
	if standaloneLead {
		blocked, err := a.standaloneRetiredLeadBlocked(ctx, mark.ReplyID, row, freshGroup, freshLead, isChild, classified, now)
		if err != nil {
			return nil, nil, false, err
		}
		if blocked {
			return nil, nil, true, nil
		}
	}
	p := &childGroupProof{ids: append([]string(nil), groupIDs...), leadID: leadID, rows: rows}
	if err := a.refreshChildGroupEvidenceLocked(ctx, p); err != nil {
		return nil, nil, false, err
	}
	p.evidence.absent, p.evidence.keyKnown = absent, keyKnown
	probes, fresh := a.childGroupRetryFreshLocked(ctx, p, now, retention)
	if !fresh {
		// This covers unavailable/present key evidence, newly protected
		// records/clocks/durable/support membership, and held inboxes.
		return nil, nil, true, nil
	}
	return p, probes, false, nil
}

func (a *sessionArchive) revalidateChildRetryProofLocked(ctx context.Context, p *childGroupProof, expectedRows map[string]wsmeta.CatalogRow, mark wsmeta.ExpiryMark, leadID string, groupIDs []string, absent map[string]bool, keyKnown bool, now time.Time, retention time.Duration) ([]func() bool, bool, error) {
	if p == nil || p.leadID != leadID || !sameReplyIDSet(p.ids, groupIDs) {
		return nil, true, nil
	}
	if err := a.refreshChildGroupEvidenceLocked(ctx, p); err != nil {
		return nil, false, err
	}
	if veto, err := a.validateChildRetryGroupRowsLocked(ctx, p, expectedRows, mark.ReplyID, leadID, now); err != nil || veto {
		return nil, veto, err
	}
	p.evidence.absent, p.evidence.keyKnown = absent, keyKnown
	probes, fresh := a.childGroupRetryFreshLocked(ctx, p, now, retention)
	if !fresh {
		return nil, true, nil
	}
	return probes, false, nil
}

// validateChildRetryGroupRowsLocked revalidates the preserved group ownership
// and catalog rows after unlocked cleanup, where deleted common records mean
// rediscovery would shrink the group. Changed rows or protected leads veto.
func (a *sessionArchive) validateChildRetryGroupRowsLocked(ctx context.Context, p *childGroupProof, expectedRows map[string]wsmeta.CatalogRow, markID, leadID string, now time.Time) (bool, error) {
	if p == nil || len(p.ids) == 0 || p.leadID != leadID || len(expectedRows) != len(p.ids) || len(p.rows) != len(p.ids) {
		return true, nil
	}
	if !childCatalogRowsUnchanged(expectedRows, p.rows, p.ids) {
		return true, nil
	}
	hasChild := false
	for _, id := range p.ids {
		row, ok := p.rows[id]
		if !ok {
			return true, nil
		}
		if row.Location != wsmeta.ArchiveHot && row.Location != wsmeta.ArchivePendingHot && row.Location != wsmeta.ArchiveArchived {
			return true, nil
		}
		if row.Location == wsmeta.ArchiveArchived && !validArchiveBucket(row.BucketDate) {
			return true, nil
		}
		switch row.ExpiryClass {
		case "closed_subagent":
			hasChild = true
		case "retired_lead":
			if leadID == "" || id != leadID {
				return true, nil
			}
		default:
			return true, nil
		}
	}
	if leadID != "" {
		if row, ok := p.rows[leadID]; !ok || row.ExpiryClass != "retired_lead" {
			return true, nil
		}
	}
	standalone := !hasChild && leadID == markID && len(p.ids) == 1 && p.ids[0] == markID
	if !hasChild && !standalone {
		return true, nil
	}
	if standalone {
		blocked, err := a.standaloneRetiredLeadBlocked(ctx, markID, p.rows[markID], p.ids, leadID, false, true, now)
		if err != nil {
			return false, err
		}
		if blocked {
			return true, nil
		}
	}
	return false, nil
}

// releaseRetryChildGroupLocked verifies the exact claim still owns the mark and
// runs the shared quarantined release proof. Caller holds archive.mu and lane
// and has refreshed evidence.
func (a *sessionArchive) releaseRetryChildGroupLocked(ctx context.Context, mark wsmeta.ExpiryMark, p *childGroupProof, now time.Time, retention time.Duration) (int, bool, bool, error) {
	if _, ok, err := a.retryChildMarkMatchesLocked(ctx, mark); err != nil || !ok {
		return 0, ok, false, err
	}
	ready, bases := a.childGroupReleaseVeto(p, p.evidence, now, retention)
	if !ready {
		return 0, true, false, nil
	}
	n, err := a.releaseChildGroupCore(context.WithoutCancel(ctx), p, bases)
	if err != nil {
		return 0, true, false, err
	}
	return n, true, true, nil
}

func (a *sessionArchive) childMarkGroup(ctx context.Context, id string, row wsmeta.CatalogRow) ([]string, string, bool, bool) {
	if a == nil || a.meta == nil || !ValidReplyID(id) {
		return nil, "", false, false
	}
	recs, _, err := a.meta.SessionGCRecords(ctx, []string{id})
	if err != nil {
		return nil, "", false, false
	}
	raw := recs[id]
	rt := ArchiveRuntimeFacts{}
	if a.rt != nil {
		rt = a.rt.ArchiveFacts([]string{id})[id]
	}
	var seedRec sessionGCRecord
	hasRec := false
	if len(raw) > 0 {
		rec, _, ok := parseRawRecordClock(raw)
		if !ok {
			// Malformed common-record evidence could hide a child link or clock.
			return nil, "", false, false
		}
		seedRec, hasRec = rec, true
	}
	if hasRec && seedRec.Parent != nil && rt.Known && rt.Parent != "" && rt.Parent != seedRec.Parent.ReplyID {
		return nil, "", false, false
	}
	childSeed := row.ExpiryClass == "closed_subagent"
	if !childSeed && hasRec && seedRec.Parent != nil && !seedRec.Lead {
		childSeed = true
	}
	if !childSeed && rt.Known && rt.Parent != "" && !rt.Lead && row.ExpiryClass != "retired_lead" {
		childSeed = true
	}
	var group []string
	var leadID string
	if childSeed {
		group, leadID, err = a.childExpiryGroup(ctx, id, row, raw, rt)
		if err != nil || len(group) == 0 {
			return nil, "", false, false
		}
	} else {
		cand := wsmeta.ExpiryCandidate{ReplyID: id, Location: row.Location, ExpiryClass: row.ExpiryClass, ExpiryBasisAt: row.ExpiryBasisAt}
		group, _, err = a.discoverExpiryGroup(ctx, cand, row)
		if err != nil || len(group) == 0 {
			return nil, "", false, false
		}
	}
	if len(group) > archiveExpiryDelBudget+1 {
		return nil, "", false, false
	}
	rows, err := a.meta.CatalogGet(ctx, group)
	if err != nil {
		return nil, "", false, false
	}
	if len(rows) != len(group) {
		if len(group) == 1 && group[0] == id && len(rows) == 0 {
			// A sole member with no catalog row has no group or expiry claim;
			// standalone key GC keeps its bounded session_gc checks, while any
			// pending mark still requires the child proof in callers.
			return group, "", false, true
		}
		return nil, "", false, false
	}
	hasChild := false
	for gid, gr := range rows {
		switch gr.ExpiryClass {
		case "closed_subagent":
			hasChild = true
		case "retired_lead":
			if leadID != "" && leadID != gid {
				return nil, "", false, false
			}
			leadID = gid
		default:
			if gr.ReplyID == id && len(rows) == 1 && row.ExpiryClass != "closed_subagent" && !hasChild {
				continue
			}
			return nil, "", false, false
		}
	}
	if row.ExpiryClass == "retired_lead" {
		leadID = id
	}
	if leadID != "" {
		if r, ok := rows[leadID]; !ok || r.ExpiryClass != "retired_lead" {
			return nil, "", false, false
		}
	}
	if !hasChild {
		return group, leadID, false, true
	}
	return group, leadID, true, true
}

func (a *sessionArchive) childGroupQuarantineReady(ctx context.Context, group []string, leadID string, rows map[string]wsmeta.CatalogRow, now time.Time, retention time.Duration) bool {
	if a == nil || a.daemon == nil || a.meta == nil || len(group) == 0 || len(rows) != len(group) {
		return false
	}
	if support, known := a.daemon.childSupportMembership(group); !known {
		return false
	} else {
		records := make(map[string]json.RawMessage)
		durable := make(map[string]bool)
		for start := 0; start < len(group); start += 64 {
			end := min(start+64, len(group))
			r, d, err := a.meta.SessionGCRecords(ctx, group[start:end])
			if err != nil {
				return false
			}
			for id, raw := range r {
				records[id] = raw
			}
			for id, ok := range d {
				if ok {
					durable[id] = true
				}
			}
		}
		runtime := map[string]ArchiveRuntimeFacts{}
		if a.rt != nil {
			for id, f := range a.rt.ArchiveFacts(group) {
				runtime[id] = f
			}
		}
		absent := make(map[string]bool, len(group))
		for _, id := range group {
			absent[id] = true
		}
		p := &childGroupProof{
			ids: append([]string(nil), group...), leadID: leadID, rows: rows, runtime: runtime,
			evidence: childExpiryEvidence{absent: absent, keyKnown: true, support: support, supportKnown: true, records: records, durable: durable},
		}
		probes, ok := a.childGroupRetryFreshLocked(ctx, p, now, retention)
		if !ok {
			return false
		}
		for _, probe := range probes {
			if probe == nil || !probe() {
				return false
			}
		}
		for _, id := range group {
			row := rows[id]
			if archiveExists(SessionDir(a.dir, id)) {
				return false
			}
			if row.Location == wsmeta.ArchiveArchived {
				if !validArchiveBucket(row.BucketDate) || archiveExists(ArchivedSessionDir(a.dir, row.BucketDate, id)) {
					return false
				}
			}
		}
		return true
	}
}

func (a *sessionArchive) childKVGroupMarkedAllowed(ctx context.Context, id string, row wsmeta.CatalogRow, now time.Time, retention time.Duration) bool {
	group, leadID, isChild, classified := a.childMarkGroup(ctx, id, row)
	if !classified || len(group) == 0 {
		return false
	}
	standaloneLead := standaloneRetiredLeadMarkGroup(row, id, leadID, group, isChild, classified)
	if !isChild && !standaloneLead {
		return false
	}
	rows, err := a.meta.CatalogGet(ctx, group)
	if err != nil || len(rows) != len(group) {
		return false
	}
	if standaloneLead {
		blocked, err := a.standaloneRetiredLeadBlocked(ctx, id, rows[id], group, leadID, isChild, classified, now)
		if err != nil || blocked {
			return false
		}
	}
	return a.childGroupQuarantineReady(ctx, group, leadID, rows, now, retention)
}

// childKVGroupBlocked prevents cache/key GC from deleting one member of a
// closed lead group while any member lacks the shared child proof.
func (a *sessionArchive) childKVGroupBlocked(ctx context.Context, id string, row wsmeta.CatalogRow, now time.Time, retention time.Duration) bool {
	group, leadID, isChild, classified := a.childMarkGroup(ctx, id, row)
	if !classified {
		return true
	}
	if !isChild || len(group) == 0 {
		return false
	}
	if leadID == "" {
		// A standalone child has no closed lead group to coordinate; its key
		// GC eligibility stays with the bounded session_gc checks, and pending
		// marks are enforced separately by childKVGroupMarkedAllowed.
		return false
	}
	rows, err := a.meta.CatalogGet(ctx, group)
	if err != nil || len(rows) != len(group) {
		return true
	}
	// Once any member is quarantined the shared post-quarantine proof covers
	// every catalog/key release condition; never query session keys here.
	quarantined := false
	for _, gid := range group {
		if a.childGroupDirsAbsent(rows, []string{gid}) {
			quarantined = true
			break
		}
	}
	if quarantined {
		return !a.childGroupQuarantineReady(ctx, group, leadID, rows, now, retention)
	}
	p, err := a.proveChildGroup(ctx, group, leadID, now, retention, false)
	return err != nil || p == nil
}
