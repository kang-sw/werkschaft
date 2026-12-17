package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// childExpiryEvidence is collected outside archive.mu/lanes: sessions.db key
// probes and support checks never run while holding the archive lock.
type childExpiryEvidence struct {
	absent       map[string]bool
	keyKnown     bool
	support      map[string]bool
	supportKnown bool
	records      map[string]json.RawMessage
	durable      map[string]bool
}

func (d *Daemon) childKeyAbsence(ctx context.Context, ids []string) (map[string]bool, bool) {
	if d == nil || d.childGC.absent == nil || len(ids) == 0 {
		return map[string]bool{}, d != nil && d.childGC.absent != nil
	}
	out := make(map[string]bool, len(ids))
	for start := 0; start < len(ids); start += 64 {
		end := min(start+64, len(ids))
		chunk := ids[start:end]
		part := d.childGC.absent(ctx, chunk)
		if part == nil {
			return nil, false
		}
		for _, id := range chunk {
			out[id] = part[id]
		}
	}
	return out, true
}

func (d *Daemon) childSupportMembership(ids []string) (map[string]bool, bool) {
	if len(ids) == 0 {
		return map[string]bool{}, true
	}
	if d == nil || d.support == nil {
		return map[string]bool{}, true
	}
	if owner, ok := d.support.(interface {
		ArchiveSupportMembership([]string) (map[string]bool, bool)
	}); ok {
		out := make(map[string]bool, len(ids))
		for start := 0; start < len(ids); start += 64 {
			end := min(start+64, len(ids))
			part, known := owner.ArchiveSupportMembership(ids[start:end])
			if !known {
				return nil, false
			}
			for _, id := range ids[start:end] {
				if part[id] {
					out[id] = true
				}
			}
		}
		return out, true
	}
	if owner, ok := d.support.(interface{ ArchiveSupportIDs() []string }); ok {
		out := make(map[string]bool)
		for _, id := range owner.ArchiveSupportIDs() {
			out[id] = true
		}
		return out, true
	}
	return nil, false
}

func (a *sessionArchive) collectChildEvidence(ctx context.Context, groupIDs []string) (childExpiryEvidence, error) {
	var ev childExpiryEvidence
	if a == nil || a.daemon == nil || a.meta == nil {
		return ev, errors.New("session archive unavailable")
	}
	records := make(map[string]json.RawMessage)
	durable := make(map[string]bool)
	for start := 0; start < len(groupIDs); start += 64 {
		end := min(start+64, len(groupIDs))
		r, d, err := a.meta.SessionGCRecords(ctx, groupIDs[start:end])
		if err != nil {
			return ev, err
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
	support, supportKnown := a.daemon.childSupportMembership(groupIDs)
	absent, keyKnown := a.daemon.childKeyAbsence(ctx, groupIDs)
	ev.records, ev.durable = records, durable
	ev.support, ev.supportKnown = support, supportKnown
	ev.absent, ev.keyKnown = absent, keyKnown
	return ev, nil
}

func (d *Daemon) childInboxProbes(rows map[string]wsmeta.CatalogRow, ids []string, useSeam bool) map[string]func() bool {
	out := make(map[string]func() bool, len(ids))
	for _, id := range ids {
		row, ok := rows[id]
		if !ok || !ValidReplyID(id) {
			return nil
		}
		var probe func() bool
		if useSeam && d.childGC.probe != nil && row.Location != wsmeta.ArchiveArchived {
			probe = d.childGC.probe(id)
		} else if row.Location == wsmeta.ArchiveArchived {
			if !validArchiveBucket(row.BucketDate) {
				return nil
			}
			probe = wsinbox.ProbeHeldEmpty(wsinbox.Dir(ArchivedSessionDir(d.dir, row.BucketDate, id)))
		} else {
			probe = wsinbox.ProbeHeldEmpty(wsinbox.Dir(SessionDir(d.dir, id)))
		}
		if probe == nil {
			return nil
		}
		out[id] = probe
	}
	return out
}

func recordSnapshotFromRaw(id string, raw json.RawMessage) (AgentRecordSnapshot, bool) {
	var rec sessionGCRecord
	if len(raw) == 0 || json.Unmarshal(raw, &rec) != nil {
		return AgentRecordSnapshot{}, false
	}
	var parent *AgentRecordParent
	if rec.Parent != nil {
		parent = &AgentRecordParent{Kind: rec.Parent.Kind, ReplyID: rec.Parent.ReplyID}
	}
	rid := rec.ReplyID
	if rid == "" {
		rid = id
	}
	snap := AgentRecordSnapshot{
		ReplyID:          rid,
		Lead:             rec.Lead,
		Parent:           parent,
		ClosedAt:         rec.ClosedAt,
		HandedOffAt:      rec.HandedOffAt,
		Backend:          rec.Backend,
		CompanionRole:    rec.CompanionRole,
		MiniOwnerReplyID: rec.MiniOwnerReplyID,
		HostPID:          rec.HostPID,
		HolderID:         rec.HolderID,
		Alive:            rec.Alive,
		Holding:          rec.Holding,
		UnreadMail:       rec.UnreadMail,
	}
	if t, err := time.Parse(time.RFC3339Nano, rec.CreatedAt); err == nil {
		snap.CreatedAt = t
	}
	if t, err := time.Parse(time.RFC3339Nano, rec.LastActiveAt); err == nil {
		snap.LastActiveAt = t
	}
	return snap, true
}

func parseRawRecordClock(raw json.RawMessage) (sessionGCRecord, time.Time, bool) {
	var rec sessionGCRecord
	if len(raw) == 0 || json.Unmarshal(raw, &rec) != nil {
		return rec, time.Time{}, false
	}
	var latest time.Time
	for _, stamp := range []string{rec.CreatedAt, rec.LastActiveAt, rec.ClosedAt, rec.HandedOffAt} {
		if stamp == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || t.IsZero() {
			return rec, time.Time{}, false
		}
		if t.After(latest) {
			latest = t
		}
	}
	return rec, latest, true
}

// runtimeFromRecord synthesizes closed runtime facts for archived cold records
// that no longer have hot runner state.
func runtimeFromRecord(rec sessionGCRecord, rawLatest time.Time) ArchiveRuntimeFacts {
	r := ArchiveRuntimeFacts{
		Known:            true,
		Lead:             rec.Lead,
		Closed:           rec.ClosedAt != "",
		Retired:          rec.retired(),
		CompanionRole:    rec.CompanionRole,
		MiniOwnerReplyID: rec.MiniOwnerReplyID,
		UnreadMail:       rec.UnreadMail,
	}
	if rec.Parent != nil {
		r.Parent = rec.Parent.ReplyID
	}
	if t, err := time.Parse(time.RFC3339Nano, rec.CreatedAt); err == nil {
		r.CreatedAt = t
	}
	if t, err := time.Parse(time.RFC3339Nano, rec.LastActiveAt); err == nil {
		r.LastActiveAt = t
	}
	if t, err := time.Parse(time.RFC3339Nano, rec.ClosedAt); err == nil {
		r.EndedAt = t
	}
	if t, err := time.Parse(time.RFC3339Nano, rec.HandedOffAt); err == nil && t.After(r.EndedAt) {
		r.EndedAt = t
	}
	if r.EndedAt.IsZero() && !rawLatest.IsZero() {
		r.EndedAt = rawLatest
	}
	return r
}

func (a *sessionArchive) registrationForRow(id string, row wsmeta.CatalogRow) (Registration, error) {
	var src string
	if row.Location == wsmeta.ArchiveArchived {
		if !validArchiveBucket(row.BucketDate) {
			return Registration{}, ErrArchiveMissing
		}
		src = ArchivedSessionDir(a.dir, row.BucketDate, id)
	} else {
		src = SessionDir(a.dir, id)
	}
	raw, err := os.ReadFile(filepath.Join(src, registrationFileName))
	if errors.Is(err, os.ErrNotExist) {
		return Registration{}, nil
	}
	if err != nil {
		return Registration{}, err
	}
	var reg Registration
	if err := json.Unmarshal(raw, &reg); err != nil {
		return Registration{}, err
	}
	reg.ReplyID = id
	return reg, nil
}

func (a *sessionArchive) sessionFromRow(id string, row wsmeta.CatalogRow) (Session, bool) {
	if a == nil || a.daemon == nil || a.daemon.index == nil {
		return Session{}, false
	}
	if s, ok := a.daemon.index.PeekSession(id); ok {
		if s.Registration.ReplyID == "" {
			s.Registration.ReplyID = id
		}
		return s, true
	}
	if len(row.RowJSON) > 0 {
		var s Session
		if json.Unmarshal(row.RowJSON, &s) == nil {
			s.ReplyID = id
			if s.Registration.ReplyID == "" {
				s.Registration.ReplyID = id
			}
			return s, true
		}
	}
	return Session{}, false
}

// closedLeadStatus classifies parentID as a closed/retired lead (true), an
// open lead (false), or unknown. Unknown never enables independent child GC.
func (a *sessionArchive) closedLeadStatus(ctx context.Context, parentID string) (lead bool, closed bool) {
	if a == nil || !ValidReplyID(parentID) {
		return false, false
	}
	if a.rt != nil {
		pf := a.rt.ArchiveFacts([]string{parentID})[parentID]
		if pf.Known {
			if pf.Lead {
				return true, pf.Closed || pf.Retired
			}
			return false, false
		}
	}
	if rec, has, uncertain := a.lookupExpiryRecord(ctx, parentID); has {
		if uncertain {
			return true, true // fail closed
		}
		if rec.Lead {
			return true, rec.ClosedAt != "" || rec.HandedOffAt != "" || rec.retired()
		}
		return false, false
	}
	if a.meta != nil {
		if rows, err := a.meta.CatalogGet(ctx, []string{parentID}); err == nil {
			if prow, ok := rows[parentID]; ok {
				if prow.ExpiryClass == "retired_lead" {
					return true, true
				}
				if prow.Location == wsmeta.ArchiveArchived && prow.ExpiryClass != "" {
					return false, false
				}
			}
		}
	}
	return false, false
}

// childExpiryGroup discovers the group that must be expired atomically with id.
// Closed lead groups include the lead and every related member; children of an
// open parent expire in their own subtree without pulling the parent in.
func (a *sessionArchive) childExpiryGroup(ctx context.Context, id string, row wsmeta.CatalogRow, raw json.RawMessage, rt ArchiveRuntimeFacts) ([]string, string, error) {
	if a == nil || !ValidReplyID(id) {
		return nil, "", ErrArchiveMissing
	}
	parentID := rt.Parent
	if parentID == "" && len(raw) > 0 {
		if rec, latest, ok := parseRawRecordClock(raw); ok {
			if rec.Parent != nil {
				parentID = rec.Parent.ReplyID
			}
			if !rt.Known {
				rt = runtimeFromRecord(rec, latest)
			}
		}
	}
	if parentID == "" && rt.MiniOwnerReplyID != "" && row.GroupID == rt.MiniOwnerReplyID {
		parentID = rt.MiniOwnerReplyID
	}
	leadClosed := false
	leadOpen := false
	if parentID != "" && ValidReplyID(parentID) {
		lead, closed := a.closedLeadStatus(ctx, parentID)
		if lead {
			leadClosed = closed
			leadOpen = !closed
		}
	}
	seen := map[string]bool{id: true}
	var group []string
	root := id
	if leadClosed {
		root = parentID
		if !seen[parentID] {
			seen[parentID] = true
			group = append(group, parentID)
		}
	}
	group = append(group, id)
	if discovery, ok := a.rt.(SessionArchiveRelations); ok {
		frontier := []string{root}
		if len(frontier) == 0 || frontier[0] == "" {
			frontier = []string{id}
		}
		for len(frontier) > 0 && len(group) < archiveExpiryDelBudget+1 {
			var next []string
			for _, related := range discovery.ArchiveRelatedIDs(frontier) {
				if related == "" || !ValidReplyID(related) || seen[related] {
					continue
				}
				if !leadClosed && related == parentID {
					continue
				}
				if leadOpen && related == parentID {
					continue
				}
				seen[related] = true
				group = append(group, related)
				next = append(next, related)
				if len(group) >= archiveExpiryDelBudget+1 {
					break
				}
			}
			frontier = next
		}
	}
	if leadClosed {
		return group, parentID, nil
	}
	return group, "", nil
}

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
			runtime:  map[string]ArchiveRuntimeFacts{},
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
			p.runtime = a.rt.ArchiveFacts(p.ids)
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
			if requireRuntime && row.Location != wsmeta.ArchiveArchived {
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
func (a *sessionArchive) childGroupReleaseReady(ctx context.Context, p *childGroupProof, now time.Time, retention time.Duration) (bool, map[string]int64, error) {
	if p == nil || len(p.ids) == 0 {
		return false, nil, nil
	}
	ev, err := a.collectChildEvidence(ctx, p.ids)
	if err != nil {
		return false, nil, err
	}
	if !ev.supportKnown || !ev.keyKnown {
		return false, nil, nil
	}
	rows, err := a.meta.CatalogGet(ctx, p.ids)
	if err != nil {
		return false, nil, err
	}
	p.rows = rows
	var runtime map[string]ArchiveRuntimeFacts
	if a.rt != nil {
		runtime = a.rt.ArchiveFacts(p.ids)
	}
	bases := make(map[string]int64, len(p.ids))
	for _, id := range p.ids {
		row, ok := rows[id]
		if !ok || (row.Location != wsmeta.ArchiveHot && row.Location != wsmeta.ArchivePendingHot && row.Location != wsmeta.ArchiveArchived) {
			return false, nil, nil
		}
		if ev.support[id] || ev.durable[id] || !ev.absent[id] {
			return false, nil, nil
		}
		if len(ev.records[id]) != 0 {
			return false, nil, nil
		}
		rt := runtime[id]
		if rt.Known {
			if rt.Resident || rt.Busy || rt.TurnOpen || rt.ExecLive > 0 || rt.CronHeld || rt.CronScheduled || rt.UnreadMail > 0 || rt.CompanionRole != "" || rt.MiniOwnerReplyID != "" || rt.MiniReplyID != "" {
				return false, nil, nil
			}
			switch row.ExpiryClass {
			case "closed_subagent":
				if rt.Lead || (!rt.Closed && !rt.Retired) {
					return false, nil, nil
				}
			case "retired_lead":
				if !rt.Lead || (!rt.Closed && !rt.Retired) {
					return false, nil, nil
				}
			}
		}
		switch row.ExpiryClass {
		case "closed_subagent":
			if row.ExpiryBasisAt <= 0 || row.UnreadMail > 0 || row.OpenAsks > 0 || row.OpenAcks > 0 {
				return false, nil, nil
			}
			basis := max(row.ExpiryBasisAt, row.PromotedAt)
			if !expiryDeadlineReached(time.UnixMilli(basis), retention, now) {
				return false, nil, nil
			}
			bases[id] = basis
		case "retired_lead":
			if p.leadID == "" || id != p.leadID || row.ExpiryBasisAt <= 0 || row.UnreadMail > 0 || row.OpenAsks > 0 || row.OpenAcks > 0 {
				return false, nil, nil
			}
			basis := max(row.ExpiryBasisAt, row.PromotedAt)
			if !expiryDeadlineReached(time.UnixMilli(basis), retention, now) {
				return false, nil, nil
			}
			bases[id] = basis
		default:
			return false, nil, nil
		}
		// The original directory, archived directory, and quarantine trash must
		// all be gone before catalog release; unknown stat errors defer.
		paths := []string{SessionDir(a.dir, id), a.expiringDir(id)}
		if row.Location == wsmeta.ArchiveArchived && validArchiveBucket(row.BucketDate) {
			paths = append(paths, ArchivedSessionDir(a.dir, row.BucketDate, id))
		}
		for _, path := range paths {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				return false, nil, nil
			}
		}
	}
	return true, bases, nil
}

func (a *sessionArchive) releaseChildGroup(ctx context.Context, p *childGroupProof, bases map[string]int64) (int, error) {
	if p == nil {
		return 0, nil
	}
	released := 0
	for _, id := range p.ids {
		row := p.rows[id]
		basis := bases[id]
		if basis <= 0 {
			basis = max(row.ExpiryBasisAt, row.PromotedAt)
		}
		var err error
		if row.ExpiryClass == "closed_subagent" {
			var ok bool
			ok, err = a.meta.ReleaseChildExpiry(ctx, id, basis)
			if err == nil && !ok {
				err = ErrArchiveMissing
			}
		} else {
			err = a.meta.ExpireCommit(ctx, id)
		}
		if err != nil {
			return released, err
		}
		a.finishExpiredCache(id)
		released++
	}
	return released, nil
}

// revalidateChildGroupLocked refreshes non-key evidence and re-runs the shared
// proof under the archive lock. Key absence evidence was collected outside the
// lock and is intentionally retained so SQL key probes never run while locked.
func (a *sessionArchive) revalidateChildGroupLocked(ctx context.Context, p *childGroupProof, leadID string, now time.Time, retention time.Duration, requireRuntime bool) (*childGroupProof, error) {
	if p == nil {
		return nil, nil
	}
	rows, err := a.meta.CatalogGet(ctx, p.ids)
	if err != nil {
		return nil, err
	}
	p.rows = rows
	support, supportKnown := a.daemon.childSupportMembership(p.ids)
	p.evidence.support, p.evidence.supportKnown = support, supportKnown
	records := make(map[string]json.RawMessage)
	durable := make(map[string]bool)
	for start := 0; start < len(p.ids); start += 64 {
		end := min(start+64, len(p.ids))
		r, d, err := a.meta.SessionGCRecords(ctx, p.ids[start:end])
		if err != nil {
			return nil, err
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
	p.evidence.records, p.evidence.durable = records, durable
	if a.rt != nil {
		p.runtime = a.rt.ArchiveFacts(p.ids)
	} else {
		p.runtime = map[string]ArchiveRuntimeFacts{}
	}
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

func (a *sessionArchive) expireChildGroup(ctx context.Context, groupIDs []string, leadID string, now time.Time, retention time.Duration) (int, bool, error) {
	// Already-quarantined groups retain catalog evidence and may release now
	// once key absence and every other release condition are proven.
	if rows, err := a.meta.CatalogGet(ctx, groupIDs); err == nil && len(rows) == len(groupIDs) {
		hasChild := false
		for _, id := range groupIDs {
			if rows[id].ExpiryClass == "closed_subagent" {
				hasChild = true
				break
			}
		}
		if hasChild && a.childGroupDirsAbsent(rows, groupIDs) {
			marked, err := a.meta.ExpiryMarked(ctx, groupIDs)
			if err != nil {
				return 0, false, err
			}
			if len(marked) > 0 {
				return 0, false, nil
			}
			p := &childGroupProof{ids: append([]string(nil), groupIDs...), leadID: leadID, rows: rows}
			ready, bases, err := a.childGroupReleaseReady(ctx, p, a.now(), retention)
			if err != nil || !ready {
				return 0, false, err
			}
			deleted, err := a.releaseChildGroup(context.WithoutCancel(ctx), p, bases)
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
	rawRuntime := map[string]ArchiveRuntimeFacts{}
	if a.rt != nil {
		rawRuntime = a.rt.ArchiveFacts(groupIDs)
	}
	var hotRuntimeIDs []string
	for _, id := range groupIDs {
		if p.rows[id].Location != wsmeta.ArchiveArchived && rawRuntime[id].Known {
			hotRuntimeIDs = append(hotRuntimeIDs, id)
		}
	}
	var commit ChildGCCommit
	if len(hotRuntimeIDs) > 0 {
		if gp, ok := a.daemon.agents.(ChildGCGroupPlanner); ok {
			commit = gp.PrepareChildGCGroup(ctx, hotRuntimeIDs)
		} else if cp, ok := a.daemon.agents.(ChildGCPlanner); ok && len(hotRuntimeIDs) == 1 {
			commit = cp.PrepareChildGC(ctx, hotRuntimeIDs[0])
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
	if err != nil || p == nil {
		unlockAll()
		return 0, false, err
	}
	captured := make(map[string]bool, len(groupIDs)+1)
	for _, id := range groupIDs {
		captured[id] = true
	}
	for _, id := range groupIDs {
		if parent := p.runtime[id].Parent; parent != "" {
			captured[parent] = true
		}
	}
	if discovery, ok := a.rt.(SessionArchiveRelations); ok {
		for _, rel := range discovery.ArchiveRelatedIDs(groupIDs) {
			if !captured[rel] {
				unlockAll()
				return 0, false, nil
			}
		}
	}
	plan := make([]expiryMemberPlan, 0, len(groupIDs))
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
		plan = append(plan, expiryMemberPlan{id: id, loc: r.Location, src: src, trash: a.expiringDir(id), hosted: hosted})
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
	for _, id := range groupIDs {
		if p.probes[id] == nil || !p.probes[id]() {
			unlockAll()
			return 0, false, nil
		}
	}
	if err := os.MkdirAll(filepath.Join(a.dir, sessionsExpiringDirName), 0o755); err != nil {
		unlockAll()
		return 0, false, err
	}
	nowMs := now.UnixMilli()
	clearMarks := func() {
		noCancel := context.WithoutCancel(ctx)
		for _, m := range plan {
			_ = a.meta.ClearExpiryMark(noCancel, m.id)
		}
	}
	for _, m := range plan {
		mark := wsmeta.ExpiryMark{ReplyID: m.id, State: wsmeta.ExpiryPending, Location: string(m.loc),
			Trash: filepath.ToSlash(filepath.Join(sessionsExpiringDirName, m.id)), CreatedAt: nowMs, UpdatedAt: nowMs}
		if err := a.meta.MarkExpiry(ctx, mark); err != nil {
			clearMarks()
			unlockAll()
			return 0, false, err
		}
	}
	detach := func() bool {
		var done []expiryMemberPlan
		for _, m := range plan {
			a.expiryDirsTouched.Add(1)
			if err := renameRetry(ctx, a.rename, m.src, m.trash); err != nil {
				noCancel := context.WithoutCancel(ctx)
				for i := len(done) - 1; i >= 0; i-- {
					_ = renameRetry(noCancel, a.rename, done[i].trash, done[i].src)
				}
				a.invalidate(m.id)
				for _, moved := range done {
					a.invalidate(moved.id)
				}
				return false
			}
			done = append(done, m)
		}
		return true
	}
	if commit != nil {
		runnerFinish = commit(detach)
		if runnerFinish == nil {
			clearMarks()
			unlockAll()
			return 0, false, nil
		}
	} else if !detach() {
		clearMarks()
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
		if runnerFinish != nil && m.loc != wsmeta.ArchiveArchived {
			hosted = false // runner commit already detached and cleaned this member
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
	ready, bases, err := a.childGroupReleaseReady(ctx, p, a.now(), retention)
	if err != nil {
		return 0, false, err
	}
	if !ready {
		// Quarantine and cleanup are durable; preserve catalog evidence while
		// clearing the in-flight claim so cache GC can remove proven-expired keys.
		noCancel := context.WithoutCancel(ctx)
		for _, id := range groupIDs {
			_ = a.meta.ClearExpiryMark(noCancel, id)
		}
		return 0, false, nil
	}
	deleted, err := a.releaseChildGroup(context.WithoutCancel(ctx), p, bases)
	if err != nil {
		return deleted, false, err
	}
	return deleted, false, nil
}

// retryChildExpiryMark revalidates child recovery evidence and resumes safe
// cleanup without unconditional ExpireCommit/CatalogDelete.
func (a *sessionArchive) retryChildExpiryMark(ctx context.Context, mark wsmeta.ExpiryMark, row wsmeta.CatalogRow, leadID string, groupIDs []string, now time.Time, retention time.Duration) (bool, error) {
	rows, err := a.meta.CatalogGet(ctx, groupIDs)
	if err != nil {
		return false, err
	}
	hasChild := false
	for _, id := range groupIDs {
		if rows[id].ExpiryClass == "closed_subagent" {
			hasChild = true
			break
		}
	}
	if !hasChild {
		return false, nil
	}
	ev, err := a.collectChildEvidence(ctx, groupIDs)
	if err != nil {
		return false, err
	}
	deferVeto := func() (bool, error) {
		if ctx.Err() == nil {
			a.rotateExpiryPartial(ctx, mark.ReplyID, mark.UpdatedAt)
		}
		return false, nil
	}
	if !ev.supportKnown || !ev.keyKnown {
		return deferVeto()
	}
	var runtime map[string]ArchiveRuntimeFacts
	if a.rt != nil {
		runtime = a.rt.ArchiveFacts(groupIDs)
	}
	for _, id := range groupIDs {
		r, ok := rows[id]
		if !ok || (r.ExpiryClass != "closed_subagent" && r.ExpiryClass != "retired_lead") {
			return deferVeto()
		}
		if r.ExpiryBasisAt <= 0 || r.UnreadMail > 0 || r.OpenAsks > 0 || r.OpenAcks > 0 || ev.support[id] || ev.durable[id] || !ev.absent[id] {
			return deferVeto()
		}
		if !expiryDeadlineReached(time.UnixMilli(max(r.ExpiryBasisAt, r.PromotedAt)), retention, now) {
			return deferVeto()
		}
		rt := runtime[id]
		if rt.Known && (rt.Resident || rt.Busy || rt.TurnOpen || rt.ExecLive > 0 || rt.CronHeld || rt.CronScheduled || rt.UnreadMail > 0 || rt.CompanionRole != "" || rt.MiniOwnerReplyID != "" || rt.MiniReplyID != "" || !rt.Closed && !rt.Retired) {
			return deferVeto()
		}
	}
	trash := a.expiringDir(mark.ReplyID)
	trashExists := archiveExists(trash)
	if !trashExists {
		// Determine whether the original directory is still present (crash after
		// MarkExpiry before rename) or cleanup already removed it.
		origExists := false
		if mark.State == wsmeta.ExpiryPending {
			if row.Location == wsmeta.ArchiveArchived {
				if validArchiveBucket(row.BucketDate) {
					origExists = archiveExists(ArchivedSessionDir(a.dir, row.BucketDate, mark.ReplyID))
				}
			} else {
				origExists = archiveExists(SessionDir(a.dir, mark.ReplyID))
			}
		}
		if origExists {
			// Pre-rename interruption: leave the session untouched for a fresh pass.
			if err := a.meta.ClearExpiryMark(ctx, mark.ReplyID); err != nil {
				return false, err
			}
			a.invalidate(mark.ReplyID)
			return false, nil
		}
		if !a.childGroupDirsAbsent(rows, groupIDs) {
			return deferVeto()
		}
		p := &childGroupProof{ids: append([]string(nil), groupIDs...), leadID: leadID, rows: rows}
		ready, bases, err := a.childGroupReleaseReady(ctx, p, now, retention)
		if err != nil {
			return false, err
		}
		if ready {
			deleted, err := a.releaseChildGroup(context.WithoutCancel(ctx), p, bases)
			return deleted > 0, err
		}
		if err := a.meta.ClearExpiryMark(context.WithoutCancel(ctx), mark.ReplyID); err != nil {
			return false, err
		}
		return false, nil
	}
	// Trash exists: finish owner cleanup and removal for this member, then
	// release the whole group only when every release condition holds.
	probe := wsinbox.ProbeHeldEmpty(wsinbox.Dir(trash))
	if probe == nil || !probe() {
		return deferVeto()
	}
	hosted := len(ev.records[mark.ReplyID]) != 0 || a.isHostedForExpiry(ctx, mark.ReplyID)
	if err := a.reconcileExpiredOwner(ctx, mark.ReplyID, wsmeta.ArchiveLocation(mark.Location), hosted, false); err != nil {
		if ctx.Err() == nil {
			a.rotateExpiryPartial(ctx, mark.ReplyID, mark.UpdatedAt)
		}
		return false, err
	}
	a.expiryDirsTouched.Add(1)
	if err := a.removeTrash(trash); err != nil {
		a.rotateExpiryPartial(ctx, mark.ReplyID, mark.UpdatedAt)
		return false, err
	}
	p := &childGroupProof{ids: append([]string(nil), groupIDs...), leadID: leadID, rows: rows}
	ready, bases, err := a.childGroupReleaseReady(ctx, p, now, retention)
	if err != nil {
		return false, err
	}
	if ready {
		deleted, err := a.releaseChildGroup(context.WithoutCancel(ctx), p, bases)
		return deleted > 0, err
	}
	// Keep catalog evidence; clear the in-flight mark so cache GC can remove
	// the proven-expired key and a later pass can release the catalog.
	if err := a.meta.ClearExpiryMark(context.WithoutCancel(ctx), mark.ReplyID); err != nil {
		return false, err
	}
	return false, nil
}

func (a *sessionArchive) childMarkGroup(ctx context.Context, id string, row wsmeta.CatalogRow) ([]string, string, bool) {
	var raw json.RawMessage
	if recs, _, err := a.meta.SessionGCRecords(ctx, []string{id}); err == nil {
		raw = recs[id]
	}
	rt := ArchiveRuntimeFacts{}
	if a.rt != nil {
		rt = a.rt.ArchiveFacts([]string{id})[id]
	}
	childSeed := row.ExpiryClass == "closed_subagent"
	if !childSeed && len(raw) > 0 {
		if rec, _, ok := parseRawRecordClock(raw); ok && rec.Parent != nil && !rec.Lead {
			childSeed = true
		}
	}
	var group []string
	var leadID string
	if childSeed {
		group, leadID, _ = a.childExpiryGroup(ctx, id, row, raw, rt)
	} else {
		cand := wsmeta.ExpiryCandidate{ReplyID: id, Location: row.Location, ExpiryClass: row.ExpiryClass, ExpiryBasisAt: row.ExpiryBasisAt}
		group, _, _ = a.discoverExpiryGroup(ctx, cand, row)
	}
	rows, err := a.meta.CatalogGet(ctx, group)
	if err != nil {
		return nil, "", false
	}
	hasChild := false
	for gid, gr := range rows {
		if gr.ExpiryClass == "closed_subagent" {
			hasChild = true
			if leadID == "" && row.ExpiryClass == "retired_lead" {
				leadID = gid
			}
		}
	}
	if row.ExpiryClass == "retired_lead" {
		leadID = id
	}
	return group, leadID, hasChild
}

// childKVGroupBlocked prevents cache/key GC from deleting one member of a
// closed lead group while any member lacks the shared child proof.
func (a *sessionArchive) childKVGroupBlocked(ctx context.Context, id string, row wsmeta.CatalogRow, now time.Time, retention time.Duration) bool {
	group, leadID, isChild := a.childMarkGroup(ctx, id, row)
	if !isChild || leadID == "" || len(group) == 0 {
		return false
	}
	if rows, err := a.meta.CatalogGet(ctx, group); err != nil || len(rows) != len(group) {
		return true
	} else if a.childGroupDirsAbsent(rows, group) {
		// Post-quarantine key GC: directories are gone, but the group still
		// must pass the shared durable/support/record/clock/runtime vetoes.
		ev, err := a.collectChildEvidence(ctx, group)
		if err != nil || !ev.supportKnown || !ev.keyKnown {
			return true
		}
		var runtime map[string]ArchiveRuntimeFacts
		if a.rt != nil {
			runtime = a.rt.ArchiveFacts(group)
		}
		for _, gid := range group {
			row, ok := rows[gid]
			if !ok || ev.support[gid] || ev.durable[gid] || len(ev.records[gid]) != 0 {
				return true
			}
			if row.ExpiryBasisAt <= 0 || row.UnreadMail > 0 || row.OpenAsks > 0 || row.OpenAcks > 0 {
				return true
			}
			if !expiryDeadlineReached(time.UnixMilli(max(row.ExpiryBasisAt, row.PromotedAt)), retention, now) {
				return true
			}
			rt := runtime[gid]
			if rt.Known {
				if rt.Resident || rt.Busy || rt.TurnOpen || rt.ExecLive > 0 || rt.CronHeld || rt.CronScheduled || rt.UnreadMail > 0 || rt.CompanionRole != "" || rt.MiniOwnerReplyID != "" || rt.MiniReplyID != "" {
					return true
				}
				if row.ExpiryClass == "closed_subagent" && (rt.Lead || (!rt.Closed && !rt.Retired)) {
					return true
				}
				if row.ExpiryClass == "retired_lead" && (!rt.Lead || (!rt.Closed && !rt.Retired)) {
					return true
				}
			}
		}
		return false
	}
	p, err := a.proveChildGroup(ctx, group, leadID, now, retention, false)
	return err != nil || p == nil
}
