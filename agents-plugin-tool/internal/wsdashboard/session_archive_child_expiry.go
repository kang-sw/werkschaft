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
		return nil, false
	}
	owner, ok := d.support.(interface {
		ArchiveSupportMembership([]string) (map[string]bool, bool)
	})
	if !ok {
		return nil, false
	}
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
		Known:                true,
		Lead:                 rec.Lead,
		UserMessagePreRouter: rec.Lead && rec.Parent == nil && rec.CompanionRole == "" && rec.UserMessagePreRouter,
		Closed:               rec.ClosedAt != "",
		Retired:              rec.retired(),
		CompanionRole:        rec.CompanionRole,
		MiniOwnerReplyID:     rec.MiniOwnerReplyID,
		UnreadMail:           rec.UnreadMail,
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

// childAncestorStatus inspects one ancestor node. Errors and uncertain
// metadata fail closed; a proven-absent node is reported as not present.
func (a *sessionArchive) childAncestorStatus(ctx context.Context, id string) (parent string, lead bool, closed bool, present bool, err error) {
	if a == nil || !ValidReplyID(id) {
		return "", false, false, false, ErrArchiveMissing
	}
	rtKnown := false
	if a.rt != nil {
		pf := a.rt.ArchiveFacts([]string{id})[id]
		if pf.Known {
			rtKnown, present, lead, closed, parent = true, true, pf.Lead, pf.Closed || pf.Retired, pf.Parent
		}
	}
	if a.daemon != nil || a.meta != nil {
		rec, has, uncertain := a.lookupExpiryRecord(ctx, id)
		if uncertain {
			return "", false, false, false, errors.New("child expiry ancestry metadata unavailable")
		}
		if has {
			present = true
			recClosed := rec.ClosedAt != "" || rec.HandedOffAt != "" || rec.retired()
			if !rtKnown {
				lead, closed = rec.Lead, recClosed
			} else {
				// Conflicting durable facts fail closed by taking the more
				// protective union; disagreeing parent links are ambiguous.
				lead = lead || rec.Lead
				closed = closed || recClosed
			}
			if rec.Parent != nil && rec.Parent.ReplyID != "" {
				if parent != "" && parent != rec.Parent.ReplyID {
					return "", false, false, false, errors.New("child expiry ancestry parent conflict")
				}
				parent = rec.Parent.ReplyID
			}
		}
	}
	if !present && a.meta != nil {
		rows, err := a.meta.CatalogGet(ctx, []string{id})
		if err != nil {
			return "", false, false, false, err
		}
		if row, ok := rows[id]; ok {
			present = true
			if row.ExpiryClass == "retired_lead" {
				lead, closed = true, true
			} else if row.ExpiryClass == "closed_subagent" {
				lead = false
			}
		}
	}
	return parent, lead, closed, present, nil
}

// closedLeadStatus classifies parentID as a closed/retired lead (true), an
// open lead (false), or unknown. Unknown never enables independent child GC.
func (a *sessionArchive) closedLeadStatus(ctx context.Context, parentID string) (lead bool, closed bool) {
	lead, closed, known, err := a.closedLeadStatusChecked(ctx, parentID)
	if err != nil || !known {
		// Unknown parent metadata never enables independent child GC.
		return true, true
	}
	return lead, closed
}

func (a *sessionArchive) closedLeadStatusChecked(ctx context.Context, parentID string) (lead, closed, known bool, err error) {
	if a == nil || !ValidReplyID(parentID) {
		return false, false, true, nil
	}
	rtKnown, rtLead, rtClosed := false, false, false
	if a.rt != nil {
		pf := a.rt.ArchiveFacts([]string{parentID})[parentID]
		if pf.Known {
			rtKnown, rtLead, rtClosed = true, pf.Lead, pf.Closed || pf.Retired
		}
	}
	if a.daemon != nil || a.meta != nil {
		rec, has, uncertain := a.lookupExpiryRecord(ctx, parentID)
		if uncertain {
			return false, false, false, errors.New("child expiry parent metadata unavailable")
		}
		if has {
			if rtKnown {
				return rtLead || rec.Lead, rtClosed || rec.ClosedAt != "" || rec.HandedOffAt != "" || rec.retired(), true, nil
			}
			if rec.Lead {
				return true, rec.ClosedAt != "" || rec.HandedOffAt != "" || rec.retired(), true, nil
			}
			return false, false, true, nil
		}
	}
	if rtKnown {
		return rtLead, rtClosed, true, nil
	}
	if a.meta != nil {
		rows, err := a.meta.CatalogGet(ctx, []string{parentID})
		if err != nil {
			return false, false, false, err
		}
		if prow, ok := rows[parentID]; ok {
			if prow.ExpiryClass == "retired_lead" {
				return true, true, true, nil
			}
			if prow.Location == wsmeta.ArchiveArchived && prow.ExpiryClass != "" {
				return false, false, true, nil
			}
			return false, false, true, nil
		}
	}
	return false, false, true, nil
}

// childExpiryGroup discovers the group that must be expired atomically with id.
// Closed lead groups include the lead and every related member; nested seeds
// climb through their ancestors so an inner descendant cannot bypass the lead
// group veto. Children of an open parent expire in their own subtree without
// pulling the parent in.
func (a *sessionArchive) childExpiryGroup(ctx context.Context, id string, row wsmeta.CatalogRow, raw json.RawMessage, rt ArchiveRuntimeFacts) ([]string, string, error) {
	if a == nil || !ValidReplyID(id) {
		return nil, "", ErrArchiveMissing
	}
	var seedRec sessionGCRecord
	hasSeedRec := false
	if len(raw) > 0 {
		rec, latest, ok := parseRawRecordClock(raw)
		if !ok {
			return nil, "", errors.New("child expiry seed record malformed")
		}
		seedRec, hasSeedRec = rec, true
		if !rt.Known {
			rt = runtimeFromRecord(rec, latest)
		}
	}
	recParent := ""
	if hasSeedRec && seedRec.Parent != nil {
		recParent = seedRec.Parent.ReplyID
	}
	if rt.Known && rt.Parent != "" && recParent != "" && rt.Parent != recParent {
		return nil, "", errors.New("child expiry seed parent conflict")
	}
	parentID := rt.Parent
	if parentID == "" {
		parentID = recParent
	}
	if parentID == "" && rt.MiniOwnerReplyID != "" && row.GroupID == rt.MiniOwnerReplyID {
		parentID = rt.MiniOwnerReplyID
	}
	// Walk up the parent chain (bounded) to find a closed lead ancestor or an
	// open lead boundary. Non-lead ancestors belong to the same closed group.
	var chain []string // leaf-first non-lead ancestors
	var leadID, openLeadID string
	seenAnc := map[string]bool{id: true}
	cur := parentID
	for steps := 0; cur != "" && steps < 32; steps++ {
		if !ValidReplyID(cur) || seenAnc[cur] {
			return nil, "", errors.New("child expiry ancestry ambiguous")
		}
		seenAnc[cur] = true
		parent, lead, closed, present, err := a.childAncestorStatus(ctx, cur)
		if err != nil {
			return nil, "", err
		}
		if !present {
			break
		}
		if lead {
			if closed {
				leadID = cur
			}
			openLeadID = cur
			break
		}
		if parent == "" {
			return nil, "", errors.New("child expiry ancestry ambiguous")
		}
		chain = append(chain, cur)
		cur = parent
	}
	seen := map[string]bool{id: true}
	group := make([]string, 0, len(chain)+2)
	if leadID != "" {
		seen[leadID] = true
		group = append(group, leadID)
	}
	for i := len(chain) - 1; i >= 0; i-- {
		if seen[chain[i]] {
			continue
		}
		seen[chain[i]] = true
		group = append(group, chain[i])
	}
	group = append(group, id)
	if discovery, ok := a.rt.(SessionArchiveRelations); ok {
		frontier := append([]string(nil), group...)
		for len(frontier) > 0 && len(group) < archiveExpiryDelBudget+1 {
			var next []string
			for _, related := range discovery.ArchiveRelatedIDs(frontier) {
				if related == "" || !ValidReplyID(related) || seen[related] {
					continue
				}
				if openLeadID != "" && related == openLeadID {
					continue
				}
				if leadID == "" && related == parentID {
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
	if leadID != "" {
		return group, leadID, nil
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
