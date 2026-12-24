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
