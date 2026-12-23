package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

type childGroupProof struct {
	ids      []string
	leadID   string
	rows     map[string]wsmeta.CatalogRow
	evidence childExpiryEvidence
	runtime  map[string]ArchiveRuntimeFacts
	probes   map[string]func() bool
	bases    map[string]int64
	fresh    map[string]Registration
	sessions map[string]Session
	indexed  map[string]bool
	certain  map[string]bool
	// recheckRetiredLead marks the singleton absent-hot-dir retired_lead seam:
	// release revalidates recovery, marks, intent, relations and runtime under
	// the archive lock.
	recheckRetiredLead bool
}

func (p *childGroupProof) hasChild() bool {
	if p == nil {
		return false
	}
	for _, id := range p.ids {
		if p.rows[id].ExpiryClass == "closed_subagent" {
			return true
		}
	}
	return false
}

// proveChildGroup collects all SQL/key evidence outside archive.mu/lanes and
// validates the whole group. A false result vetoes the group before mutation.
// requireRuntime demands live runner facts for every closed child (hot detach);
// archived cold records may synthesize facts from their durable common record.
func (a *sessionArchive) proveChildGroup(ctx context.Context, ids []string, leadID string, now time.Time, retention time.Duration, requireRuntime bool) (*childGroupProof, error) {
	return a.proveChildGroupPre(ctx, ids, leadID, now, retention, requireRuntime, nil)
}

func (a *sessionArchive) proveChildGroupPre(ctx context.Context, ids []string, leadID string, now time.Time, retention time.Duration, requireRuntime bool, pre *childGroupProof) (*childGroupProof, error) {
	if a == nil || a.daemon == nil || a.meta == nil || len(ids) == 0 {
		return nil, errors.New("session archive unavailable")
	}
	p := pre
	if p == nil {
		p = &childGroupProof{
			ids:      append([]string(nil), ids...),
			leadID:   leadID,
			rows:     map[string]wsmeta.CatalogRow{},
			bases:    map[string]int64{},
			fresh:    map[string]Registration{},
			sessions: map[string]Session{},
			indexed:  map[string]bool{},
			certain:  map[string]bool{},
		}
	} else {
		p.ids = append([]string(nil), ids...)
		p.leadID = leadID
		if p.bases == nil {
			p.bases = map[string]int64{}
		}
		if p.fresh == nil {
			p.fresh = map[string]Registration{}
		}
		if p.sessions == nil {
			p.sessions = map[string]Session{}
		}
		if p.indexed == nil {
			p.indexed = map[string]bool{}
		}
		if p.certain == nil {
			p.certain = map[string]bool{}
		}
	}
	for _, id := range p.ids {
		if !ValidReplyID(id) {
			return nil, nil
		}
	}
	if p.rows == nil || len(p.rows) != len(p.ids) {
		rows, err := a.meta.CatalogGet(ctx, p.ids)
		if err != nil {
			return nil, err
		}
		p.rows = rows
	}
	for _, id := range p.ids {
		if _, ok := p.rows[id]; !ok {
			return nil, nil
		}
	}
	if p.runtime == nil {
		p.runtime = map[string]ArchiveRuntimeFacts{}
		if a.rt != nil {
			for id, f := range a.rt.ArchiveFacts(p.ids) {
				p.runtime[id] = f
			}
		}
	}
	if p.probes == nil {
		p.probes = a.daemon.childInboxProbes(p.rows, p.ids, true)
	}
	if len(p.probes) != len(p.ids) {
		return nil, nil
	}
	for _, id := range p.ids {
		probe := p.probes[id]
		if probe == nil || !probe() {
			return nil, nil
		}
	}
	if !p.evidence.supportKnown && p.evidence.support == nil && p.evidence.records == nil && p.evidence.absent == nil {
		ev, err := a.collectChildEvidence(ctx, p.ids)
		if err != nil {
			return nil, err
		}
		p.evidence = ev
	}
	if !p.evidence.supportKnown || !p.evidence.keyKnown {
		return nil, nil
	}
	ev := p.evidence
	for _, id := range p.ids {
		row := p.rows[id]
		if row.Location != wsmeta.ArchiveHot && row.Location != wsmeta.ArchivePendingHot && row.Location != wsmeta.ArchiveArchived {
			return nil, nil
		}
		if ev.support[id] || ev.durable[id] {
			return nil, nil
		}
		raw, hasRaw := ev.records[id]
		if !hasRaw || len(raw) == 0 {
			return nil, nil
		}
		rec, rawLatest, ok := parseRawRecordClock(raw)
		if !ok {
			return nil, nil
		}
		rt := p.runtime[id]
		if !rt.Known {
			// Hot runner state must be proven by the runner; synthesizing a cold
			// runtime for a hot child would bypass its live/generation vetoes.
			if requireRuntime || row.Location != wsmeta.ArchiveArchived {
				return nil, nil
			}
			rt = runtimeFromRecord(rec, rawLatest)
			p.runtime[id] = rt
		}
		if row.ExpiryClass != "retired_lead" && rt.Lead || (rt.Known && !rt.Closed && !rt.Retired) || rt.Resident || rt.Busy || rt.TurnOpen || rt.ExecLive > 0 ||
			rt.CronHeld || rt.CronScheduled || rt.UnreadMail > 0 || rt.CompanionRole != "" || rt.MiniOwnerReplyID != "" || rt.MiniReplyID != "" {
			return nil, nil
		}
		reg, err := a.registrationForRow(id, row)
		if err != nil {
			return nil, nil
		}
		session, sessionFound := a.sessionFromRow(id, row)
		idxSess, indexed, certain := a.daemon.childGCSession(id)
		if !certain {
			return nil, nil
		}
		p.certain[id] = certain
		p.indexed[id] = indexed
		if indexed {
			session = idxSess
			sessionFound = true
		}
		if sessionFound {
			p.sessions[id] = session
		}
		if row.Location != wsmeta.ArchiveArchived && !indexed && (reg.Project == "" || !projectStatRemoved(reg.Project)) {
			// A hot registration without its indexed project entry is only
			// legitimate after the project directory was removed.
			return nil, nil
		}
		if reg.ReplyID == "" {
			reg = session.Registration
		}
		if reg.ReplyID == "" {
			return nil, nil
		}
		p.fresh[id] = reg
		if !sessionFound || session.Registration.ReplyID == "" {
			session.Registration = reg
			p.sessions[id] = session
		}
		switch row.ExpiryClass {
		case "closed_subagent":
			if requireRuntime && row.Location != wsmeta.ArchiveArchived && !p.runtime[id].Known {
				return nil, nil
			}
			snap, ok := recordSnapshotFromRaw(id, raw)
			if !ok {
				return nil, nil
			}
			basis, ok := a.daemon.childExpiryBasis(now, row, reg, session, snap, rt, raw)
			if !ok || !expiryDeadlineReached(time.UnixMilli(basis), retention, now) {
				return nil, nil
			}
			p.bases[id] = basis
		case "retired_lead":
			if leadID == "" || id != leadID {
				return nil, nil
			}
			if !rt.Lead || (!rt.Closed && !rt.Retired) {
				return nil, nil
			}
			if row.ExpiryBasisAt <= 0 || !expiryDeadlineReached(time.UnixMilli(max(row.ExpiryBasisAt, row.PromotedAt)), retention, now) {
				return nil, nil
			}
			if !leadRecordEligible(rec, rawLatest, reg, session, now, retention) {
				return nil, nil
			}
			p.bases[id] = max(row.ExpiryBasisAt, row.PromotedAt)
		default:
			return nil, nil
		}
	}
	return p, nil
}

// leadRecordEligible validates the common/registration clocks and quietness of a
// retired lead group member.
func leadRecordEligible(rec sessionGCRecord, rawLatest time.Time, reg Registration, session Session, now time.Time, retention time.Duration) bool {
	if !rec.Lead || rec.Parent != nil || rec.HostPID != 0 || rec.HolderID != "" || rec.TurnOpen || rec.Alive || rec.Holding || rec.UnreadMail > 0 ||
		rec.CompanionRole != "" || rec.MiniOwnerReplyID != "" || len(rec.Mail) > 0 || len(rec.Queued) > 0 ||
		len(rec.PendingReports) > 0 || len(rec.Reports) > 0 || rec.HeldTurn != nil || rec.QuotaContinuation != nil ||
		rec.PendingCompaction != nil || rec.DurableTurn != nil {
		return false
	}
	cutoff := now.Add(-retention)
	if rawLatest.IsZero() || !rawLatest.Before(cutoff) {
		return false
	}
	for _, r := range []Registration{reg, session.Registration} {
		if r.ReplyID == "" {
			continue
		}
		if r.Live(now) {
			return false
		}
		if last := r.LastSeen(); !last.IsZero() && !last.Before(cutoff) {
			return false
		}
		for _, s := range []string{r.RegisteredAt, r.HeartbeatAt, r.EndedAt, r.LastCallAt, r.HostStoppedAt} {
			if s == "" {
				continue
			}
			t, err := time.Parse(time.RFC3339Nano, s)
			if err != nil || t.IsZero() || !t.Before(cutoff) {
				return false
			}
		}
	}
	if session.Live || session.OpenAskIDs != "" || session.OpenAckIDs != "" || session.CountPolicy > 0 || session.CountUnheldAcks > 0 {
		return false
	}
	if last := session.LastSeen(); !last.IsZero() && !last.Before(cutoff) {
		return false
	}
	return true
}

// releaseProof verifies that an already-quarantined/detached child group can
// release its catalog evidence: the key store proved absence, durable/support
// and common records are gone, and all session directories and trash are gone.
func (a *sessionArchive) childGroupReleaseVeto(p *childGroupProof, ev childExpiryEvidence, now time.Time, retention time.Duration) (bool, map[string]int64) {
	if p == nil || len(p.ids) == 0 || !ev.supportKnown || !ev.keyKnown {
		return false, nil
	}
	cutoff := now.Add(-retention)
	bases := make(map[string]int64, len(p.ids))
	for _, id := range p.ids {
		row, ok := p.rows[id]
		if !ok || (row.Location != wsmeta.ArchiveHot && row.Location != wsmeta.ArchivePendingHot && row.Location != wsmeta.ArchiveArchived) {
			return false, nil
		}
		if ev.support[id] || ev.durable[id] || !ev.absent[id] || len(ev.records[id]) != 0 {
			return false, nil
		}
		rt := p.runtime[id]
		if rt.Known {
			if rt.Resident || rt.Busy || rt.TurnOpen || rt.ExecLive > 0 || rt.CronHeld || rt.CronScheduled || rt.UnreadMail > 0 || rt.CompanionRole != "" || rt.MiniOwnerReplyID != "" || rt.MiniReplyID != "" {
				return false, nil
			}
			for _, at := range []time.Time{rt.CreatedAt, rt.LastActiveAt, rt.EndedAt} {
				if !at.IsZero() && !at.Before(cutoff) {
					return false, nil
				}
			}
			switch row.ExpiryClass {
			case "closed_subagent":
				if rt.Lead || (!rt.Closed && !rt.Retired) {
					return false, nil
				}
			case "retired_lead":
				if !rt.Lead || (!rt.Closed && !rt.Retired) {
					return false, nil
				}
			}
		}
		switch row.ExpiryClass {
		case "closed_subagent":
			if row.ExpiryBasisAt <= 0 || row.UnreadMail > 0 || row.OpenAsks > 0 || row.OpenAcks > 0 {
				return false, nil
			}
			basis := max(row.ExpiryBasisAt, row.PromotedAt)
			// Child expiry keeps the strict cutoff through release.
			if !time.UnixMilli(basis).Before(cutoff) {
				return false, nil
			}
			bases[id] = basis
		case "retired_lead":
			if p.leadID == "" || id != p.leadID || row.ExpiryBasisAt <= 0 || row.UnreadMail > 0 || row.OpenAsks > 0 || row.OpenAcks > 0 {
				return false, nil
			}
			basis := max(row.ExpiryBasisAt, row.PromotedAt)
			if !time.UnixMilli(basis).Before(cutoff) {
				return false, nil
			}
			bases[id] = basis
		default:
			return false, nil
		}
		// The original directory, archived directory, and quarantine trash must
		// all be gone before catalog release; unknown stat errors defer.
		paths := []string{SessionDir(a.dir, id), a.expiringDir(id)}
		if row.Location == wsmeta.ArchiveArchived && validArchiveBucket(row.BucketDate) {
			paths = append(paths, ArchivedSessionDir(a.dir, row.BucketDate, id))
		}
		for _, path := range paths {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				return false, nil
			}
		}
	}
	return true, bases
}

func (a *sessionArchive) childGroupReleaseReady(ctx context.Context, p *childGroupProof, now time.Time, retention time.Duration) (bool, map[string]int64, error) {
	if p == nil || len(p.ids) == 0 {
		return false, nil, nil
	}
	ev, err := a.collectChildEvidence(ctx, p.ids)
	if err != nil {
		return false, nil, err
	}
	rows, err := a.meta.CatalogGet(ctx, p.ids)
	if err != nil {
		return false, nil, err
	}
	p.rows = rows
	p.runtime = map[string]ArchiveRuntimeFacts{}
	if a.rt != nil {
		for id, f := range a.rt.ArchiveFacts(p.ids) {
			p.runtime[id] = f
		}
	}
	p.evidence.absent, p.evidence.keyKnown = ev.absent, ev.keyKnown
	ready, bases := a.childGroupReleaseVeto(p, ev, now, retention)
	return ready, bases, nil
}

// releaseChildGroupCore atomically releases catalog evidence and expiry marks
// for a proven-gone group. Callers invalidate caches after releasing archive.mu.
func (a *sessionArchive) releaseChildGroupCore(ctx context.Context, p *childGroupProof, bases map[string]int64) (int, error) {
	if p == nil || len(p.ids) == 0 {
		return 0, nil
	}
	entries := make([]wsmeta.ChildExpiryReleaseEntry, 0, len(p.ids))
	for _, id := range p.ids {
		row := p.rows[id]
		basis := bases[id]
		if basis <= 0 {
			basis = max(row.ExpiryBasisAt, row.PromotedAt)
		}
		if basis <= 0 {
			return 0, ErrArchiveMissing
		}
		entries = append(entries, wsmeta.ChildExpiryReleaseEntry{ReplyID: id, Basis: basis, Child: row.ExpiryClass == "closed_subagent"})
	}
	ok, err := a.meta.ReleaseChildExpiryGroup(ctx, entries)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrArchiveMissing
	}
	return len(p.ids), nil
}

func (a *sessionArchive) finishChildGroupCache(p *childGroupProof) {
	if p == nil {
		return
	}
	for _, id := range p.ids {
		a.finishExpiredCache(id)
	}
}

func (a *sessionArchive) releaseChildGroup(ctx context.Context, p *childGroupProof, bases map[string]int64) (int, error) {
	deleted, err := a.releaseChildGroupCore(ctx, p, bases)
	if err != nil {
		return deleted, err
	}
	a.finishChildGroupCache(p)
	return deleted, nil
}

var errChildExpiryClaimChanged = errors.New("child expiry claim changed")

// refreshChildGroupEvidenceLocked refreshes non-key evidence under archive.mu.
// Key absence is retained from the outside-lock probe so sessions.db SQL never
// runs while the archive lock is held.
func (a *sessionArchive) refreshChildGroupEvidenceLocked(ctx context.Context, p *childGroupProof) error {
	rows, err := a.meta.CatalogGet(ctx, p.ids)
	if err != nil {
		return err
	}
	p.rows = rows
	support, supportKnown := a.daemon.childSupportMembership(p.ids)
	records := make(map[string]json.RawMessage)
	durable := make(map[string]bool)
	for start := 0; start < len(p.ids); start += 64 {
		end := min(start+64, len(p.ids))
		r, d, err := a.meta.SessionGCRecords(ctx, p.ids[start:end])
		if err != nil {
			return err
		}
		for id, raw := range r {
			records[id] = raw
		}
		for id, flag := range d {
			if flag {
				durable[id] = true
			}
		}
	}
	p.evidence.support, p.evidence.supportKnown = support, supportKnown
	p.evidence.records, p.evidence.durable = records, durable
	p.runtime = map[string]ArchiveRuntimeFacts{}
	if a.rt != nil {
		for id, f := range a.rt.ArchiveFacts(p.ids) {
			p.runtime[id] = f
		}
	}
	return nil
}

// revalidateChildGroupLocked refreshes non-key evidence and re-runs the shared
// proof under the archive lock. Key absence evidence was collected outside the
// lock and is intentionally retained so SQL key probes never run while locked.
func (a *sessionArchive) revalidateChildGroupLocked(ctx context.Context, p *childGroupProof, leadID string, now time.Time, retention time.Duration, requireRuntime bool) (*childGroupProof, error) {
	if p == nil {
		return nil, nil
	}
	if err := a.refreshChildGroupEvidenceLocked(ctx, p); err != nil {
		return nil, err
	}
	p.probes = nil
	p.bases = map[string]int64{}
	p.fresh = map[string]Registration{}
	p.sessions = map[string]Session{}
	p.indexed = map[string]bool{}
	p.certain = map[string]bool{}
	return a.proveChildGroupPre(ctx, p.ids, leadID, now, retention, requireRuntime, p)
}

func (a *sessionArchive) childGroupDirsAbsent(rows map[string]wsmeta.CatalogRow, ids []string) bool {
	for _, id := range ids {
		row, ok := rows[id]
		if !ok {
			return false
		}
		paths := []string{SessionDir(a.dir, id), a.expiringDir(id)}
		if row.Location == wsmeta.ArchiveArchived && validArchiveBucket(row.BucketDate) {
			paths = append(paths, ArchivedSessionDir(a.dir, row.BucketDate, id))
		}
		for _, path := range paths {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				return false
			}
		}
	}
	return true
}

// expireAbsentHotRetiredLead routes a singleton expired retired_lead whose hot
// directory is already gone (for example after an older binary pruned it)
// through the shared quarantined-child release proof. Missing directories are
// never deletion authority by themselves.
func (a *sessionArchive) expireAbsentHotRetiredLead(ctx context.Context, id string, now time.Time, retention time.Duration) (int, bool, error) {
	if a == nil || a.meta == nil || a.daemon == nil || a.rt == nil || !ValidReplyID(id) {
		return 0, false, nil
	}
	rows, err := a.meta.CatalogGet(ctx, []string{id})
	if err != nil {
		return 0, false, err
	}
	row, ok := rows[id]
	if !ok || row.ExpiryClass != "retired_lead" || (row.Location != wsmeta.ArchiveHot && row.Location != wsmeta.ArchivePendingHot) {
		return 0, false, nil
	}
	probes := a.daemon.childInboxProbes(rows, []string{id}, true)
	if len(probes) != 1 || probes[id] == nil || !probes[id]() {
		return 0, false, nil
	}
	p := &childGroupProof{
		ids:                []string{id},
		leadID:             id,
		rows:               rows,
		probes:             probes,
		recheckRetiredLead: true,
	}
	deleted, ready, err := a.releaseQuarantinedChildGroup(ctx, p, now, retention, "", false)
	if errors.Is(err, errChildExpiryClaimChanged) || errors.Is(err, wsmeta.ErrIntentPending) {
		return 0, false, nil
	}
	if err != nil || !ready {
		return deleted, false, err
	}
	return deleted, false, nil
}

// singletonRetiredLeadGroup reports whether row and its discovered group form
// the standalone retired_lead claim handled by the shared quarantine proof.
func singletonRetiredLeadGroup(row wsmeta.CatalogRow, id, leadID string, group []string) bool {
	return ValidReplyID(id) && row.ExpiryClass == "retired_lead" &&
		leadID == id && len(group) == 1 && group[0] == id
}

// standaloneRetiredLeadMarkGroup requires a completed non-child classification
// around the singleton retired_lead predicate; ordinary non-child marks never
// qualify.
func standaloneRetiredLeadMarkGroup(row wsmeta.CatalogRow, id, leadID string, group []string, isChild, classified bool) bool {
	return classified && !isChild && singletonRetiredLeadGroup(row, id, leadID, group)
}

// standaloneRetiredLeadBlocked rechecks the release protections shared by
// marked key eligibility and recovery for a strictly classified singleton
// retired_lead: admission/promotion cooldowns, pending intent state, live
// runner record presence, and relation classification. Quarantine, age,
// runtime, held and durable evidence is checked by the shared quarantine proof.
func (a *sessionArchive) standaloneRetiredLeadBlocked(ctx context.Context, id string, row wsmeta.CatalogRow, group []string, leadID string, isChild, classified bool, now time.Time) (bool, error) {
	if !standaloneRetiredLeadMarkGroup(row, id, leadID, group, isChild, classified) {
		return true, nil
	}
	if a.recentAdmission(id) {
		return true, nil
	}
	if row.PromotedAt > 0 && now.Sub(time.UnixMilli(row.PromotedAt)) < 24*time.Hour {
		return true, nil
	}
	if _, hasIntent, err := a.meta.IntentFor(ctx, id); err != nil {
		return true, err
	} else if hasIntent {
		return true, nil
	}
	if a.daemon != nil {
		if _, ok := a.daemon.agentRecord(id); ok {
			return true, nil
		}
	}
	return false, nil
}

// revalidateRetiredLeadReleaseLocked rechecks the singleton retired_lead claim
// under archive.mu and its lane: recovery/intent state, fresh row, admission,
// runtime record, and ownership relations. Key absence stays the outside-lock
// probe taken before this lock.
func (a *sessionArchive) revalidateRetiredLeadReleaseLocked(ctx context.Context, p *childGroupProof, now time.Time) error {
	if p == nil || len(p.ids) != 1 || p.leadID == "" || p.leadID != p.ids[0] || !ValidReplyID(p.leadID) {
		return errChildExpiryClaimChanged
	}
	id := p.ids[0]
	if err := a.recoverID(ctx, id); err != nil {
		return err
	}
	if err := a.refreshChildGroupEvidenceLocked(ctx, p); err != nil {
		return err
	}
	row, ok := p.rows[id]
	if !ok || row.ExpiryClass != "retired_lead" || (row.Location != wsmeta.ArchiveHot && row.Location != wsmeta.ArchivePendingHot) {
		return errChildExpiryClaimChanged
	}
	group, freshLead, isChild, classified := a.childMarkGroup(ctx, id, row)
	blocked, err := a.standaloneRetiredLeadBlocked(ctx, id, row, group, freshLead, isChild, classified, now)
	if err != nil {
		return err
	}
	if blocked || freshLead != p.leadID {
		return errChildExpiryClaimChanged
	}
	return nil
}

func (a *sessionArchive) releaseQuarantinedChildGroup(ctx context.Context, p *childGroupProof, now time.Time, retention time.Duration, requireMark string, requireAll bool) (int, bool, error) {
	if p == nil || len(p.ids) == 0 {
		return 0, false, nil
	}
	ev, err := a.collectChildEvidence(ctx, p.ids)
	if err != nil {
		return 0, false, err
	}
	p.evidence.absent, p.evidence.keyKnown = ev.absent, ev.keyKnown
	var deleted int
	ready := false
	func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		release := a.lane(p.ids)
		defer release()
		// The retired-lead revalidation recovers intents before refreshing
		// evidence under this lock; avoid a duplicate fetch before it.
		if !p.recheckRetiredLead {
			if err = a.refreshChildGroupEvidenceLocked(ctx, p); err != nil {
				return
			}
		}
		marks, markErr := a.meta.ExpiryMarked(ctx, p.ids)
		if markErr != nil {
			err = markErr
			return
		}
		if requireAll {
			if len(marks) != len(p.ids) {
				err = errChildExpiryClaimChanged
				return
			}
		} else if requireMark != "" {
			if _, ok := marks[requireMark]; !ok {
				err = errChildExpiryClaimChanged
				return
			}
		} else if len(marks) > 0 {
			err = errChildExpiryClaimChanged
			return
		}
		if p.recheckRetiredLead {
			if err = a.revalidateRetiredLeadReleaseLocked(ctx, p, now); err != nil {
				return
			}
			if p.probes != nil {
				for _, id := range p.ids {
					probe := p.probes[id]
					if probe == nil || !probe() {
						return
					}
				}
			}
		}
		var bases map[string]int64
		ready, bases = a.childGroupReleaseVeto(p, p.evidence, now, retention)
		if !ready {
			return
		}
		deleted, err = a.releaseChildGroupCore(context.WithoutCancel(ctx), p, bases)
	}()
	if err != nil || !ready {
		return 0, false, err
	}
	a.finishChildGroupCache(p)
	return deleted, true, nil
}
