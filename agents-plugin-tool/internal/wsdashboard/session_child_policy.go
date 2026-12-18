package wsdashboard

import (
	"encoding/json"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// childExpiryBasis evaluates supplied proof only. The caller must establish
// non-support membership, index certainty (or verified removed-project fallback),
// an empty inbox, no durable membership, and fresh registration under the lane,
// then commit the runner's family proof before removing any proof source.
// CronUnverified is allowed only because that caller verifies the inbox.
func (d *Daemon) childExpiryBasis(now time.Time, row wsmeta.CatalogRow, reg Registration, session Session, rec AgentRecordSnapshot, runtime ArchiveRuntimeFacts, raw json.RawMessage) (int64, bool) {
	id := row.ReplyID
	r := runtime
	if !ValidReplyID(id) || (row.Location != wsmeta.ArchiveHot && row.Location != wsmeta.ArchivePendingHot && row.Location != wsmeta.ArchiveArchived) || row.ExpiryClass != "closed_subagent" || row.ExpiryBasisAt <= 0 || row.UnreadMail > 0 || row.OpenAsks > 0 || row.OpenAcks > 0 {
		return 0, false
	}
	if rec.ReplyID != id || rec.Lead || rec.Parent == nil || rec.Parent.ReplyID == "" || (rec.ClosedAt == "" && rec.HandedOffAt == "") ||
		rec.Alive || rec.Holding || rec.HostPID != 0 || rec.HolderID != "" || rec.UnreadMail > 0 || rec.CompanionRole != "" || rec.MiniOwnerReplyID != "" ||
		rec.Backend == "" || !d.sessionGCHarness(rec.Backend) {
		return 0, false
	}
	if !r.Known || r.Lead || (!r.Closed && !r.Retired) || r.Parent != rec.Parent.ReplyID || r.Resident || r.Busy || r.TurnOpen || r.ExecLive > 0 || r.CronHeld || r.CronScheduled ||
		r.UnreadMail > 0 || r.CompanionRole != "" || r.MiniOwnerReplyID != "" || r.MiniReplyID != "" {
		return 0, false
	}
	// A verified removed project has no indexed registration. Preserve its
	// supplied protection fields while using the fresh registration for classification.
	if session.Registration == (Registration{}) {
		session.Registration = reg
	}
	f := archiveFacts{Session: session, Runtime: r, Catalog: row}
	class, _ := archiveExpiry(f, now)
	if class != "closed_subagent" || archiveStaticPinned(f) || session.Live {
		return 0, false
	}
	var record sessionGCRecord
	if json.Unmarshal(raw, &record) != nil || record.ReplyID != "" && record.ReplyID != id ||
		record.Lead || record.Parent == nil || record.Parent.ReplyID != rec.Parent.ReplyID ||
		record.Backend != rec.Backend || (record.ClosedAt == "" && record.HandedOffAt == "") ||
		record.Alive || record.Holding || record.UnreadMail > 0 ||
		record.CompanionRole != "" || record.MiniOwnerReplyID != "" || record.HostPID != 0 || record.HolderID != "" || record.TurnOpen ||
		len(record.Mail) > 0 || len(record.Queued) > 0 || len(record.PendingReports) > 0 || len(record.Reports) > 0 ||
		record.HeldTurn != nil || record.QuotaContinuation != nil || record.PendingCompaction != nil || record.DurableTurn != nil {
		return 0, false
	}
	latest := time.UnixMilli(row.ExpiryBasisAt)
	cutoff := now.Add(-d.sessionRetention())
	valid := true
	clock := func(t time.Time) {
		if t.IsZero() {
			return
		}
		if !t.Before(cutoff) {
			valid = false
		}
		if t.After(latest) {
			latest = t
		}
	}
	stamp := func(s string) {
		if s == "" {
			return
		}
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil || t.IsZero() {
			valid = false
			return
		}
		clock(t)
	}
	clock(latest)
	if row.PromotedAt != 0 {
		clock(time.UnixMilli(row.PromotedAt))
	}
	for _, t := range []time.Time{rec.CreatedAt, rec.LastActiveAt, r.CreatedAt, r.LastActiveAt, r.EndedAt, session.LastSeen()} {
		clock(t)
	}
	for _, s := range []string{rec.ClosedAt, rec.HandedOffAt, record.CreatedAt, record.LastActiveAt, record.ClosedAt, record.HandedOffAt} {
		stamp(s)
	}
	for _, registration := range []Registration{reg, session.Registration} {
		if registration.ReplyID != id || !registration.Agent || registration.Harness != rec.Backend || !d.sessionGCHarness(registration.Harness) || registration.Live(now) {
			return 0, false
		}
		for _, s := range []string{registration.RegisteredAt, registration.HeartbeatAt, registration.EndedAt, registration.LastCallAt, registration.HostStoppedAt} {
			stamp(s)
		}
		clock(registration.LastSeen())
	}
	if !valid {
		return 0, false
	}
	basis := latest.UnixMilli()
	if time.UnixMilli(basis).Before(latest) {
		basis++
	}
	return basis, true
}
