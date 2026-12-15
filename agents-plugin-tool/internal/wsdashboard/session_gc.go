package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// runSessionGC lends the key store a bounded, fail-closed dashboard census.
// The caller owns key ages, ancestry protection, and its import-complete gate.
func (d *Daemon) runSessionGC(ctx context.Context, now time.Time, registered []Registration) error {
	if d == nil || d.onSessionGC == nil || now.IsZero() {
		return nil
	}
	ready := func(ctx context.Context) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		select {
		case <-d.InitialRefreshDone():
		default:
			return false, nil
		}
		if d.index == nil || !d.index.Loaded() || d.meta == nil || !d.archive.Enabled() || d.archive.rt == nil || !d.archive.reconciled.Load() {
			return false, nil
		}
		d.index.mu.Lock()
		uncertain := len(d.index.readErrors) != 0
		d.index.mu.Unlock()
		if uncertain {
			return false, nil
		}
		migration, err := d.meta.ArchiveMigrationState(ctx)
		return err == nil && migration.Complete, err
	}
	ok, err := ready(ctx)
	if err != nil || !ok {
		return err
	}
	if runtime, ok := d.archive.rt.(SessionArchiveReady); ok {
		if err := runtime.WaitArchiveReady(ctx); err != nil {
			return err
		}
	}
	regs := make(map[string]Registration, len(registered))
	for _, reg := range registered {
		regs[reg.ReplyID] = reg
	}
	retention := d.sessionRetention()
	return d.onSessionGC(ctx, now, retention, func(ctx context.Context, candidates []SessionGCCandidate) (map[string]bool, error) {
		allowed := make(map[string]bool)
		ok, err := ready(ctx)
		if err != nil || !ok {
			return allowed, err
		}
		ids := make([]string, 0, len(candidates))
		for _, c := range candidates {
			if ValidReplyID(c.ReplyID) {
				ids = append(ids, c.ReplyID)
			}
		}
		// Snapshot evidence and hydration authority together without triggering reads.
		indexed := make(map[string]Session, len(ids))
		pending := make(map[string]bool, len(ids))
		d.index.mu.Lock()
		uncertain := len(d.index.readErrors) != 0
		for _, id := range ids {
			if entry := d.index.sessions[id]; entry != nil {
				indexed[id] = entry.session
				pending[id] = entry.pendingHydration
			}
		}
		d.index.mu.Unlock()
		if uncertain {
			return allowed, nil
		}
		rows, err := d.meta.CatalogGet(ctx, ids)
		if err != nil {
			return nil, err
		}
		runtime := d.archive.rt.ArchiveFacts(ids)
		support := map[string]bool{}
		if d.support != nil {
			owner, known := d.support.(interface{ ArchiveSupportIDs() []string })
			if !known {
				return allowed, nil
			}
			for _, id := range owner.ArchiveSupportIDs() {
				support[id] = true
			}
		}
		cutoff := now.Add(-retention)
		for _, c := range candidates {
			id := c.ReplyID
			if !ValidReplyID(id) || pending[id] || support[id] || !d.sessionGCHarness(c.Harness) {
				continue
			}
			row, cataloged := rows[id]
			if cataloged && (row.Location != wsmeta.ArchiveHot && row.Location != wsmeta.ArchiveArchived) {
				continue
			}
			class := ""
			stale := true
			// Every supplied clock must parse, and every clock must precede cutoff:
			// this is equivalent to comparing the maximum, without losing bad stamps.
			clock := func(t time.Time) {
				if !t.IsZero() && !t.Before(cutoff) {
					stale = false
				}
			}
			stamp := func(s string) {
				if s == "" {
					return
				}
				t, err := time.Parse(time.RFC3339Nano, s)
				if err != nil || t.IsZero() {
					stale = false
					return
				}
				clock(t)
			}
			if cataloged {
				class = row.ExpiryClass
				if class == "" {
					continue
				}
				if row.ExpiryBasisAt <= 0 || row.UnreadMail > 0 || row.OpenAsks > 0 || row.OpenAcks > 0 {
					continue
				}
				clock(time.UnixMilli(row.ExpiryBasisAt))
				if row.PromotedAt > 0 {
					clock(time.UnixMilli(row.PromotedAt))
				}
			}
			r := runtime[id]
			if r.Resident || r.Busy || r.TurnOpen || r.ExecLive > 0 || r.CronHeld || r.CronScheduled || r.CronUnverified || r.UnreadMail > 0 || r.PendingReports > 0 || r.CompanionRole != "" || r.MiniOwnerReplyID != "" || r.MiniReplyID != "" {
				continue
			}
			if r.Known && !r.Closed && !r.Retired {
				continue
			}
			clock(r.EndedAt)
			clock(r.LastActiveAt)
			clock(r.CreatedAt)
			protected := false
			hosted := false
			hostedLead := false
			inspect := func(s Session) {
				reg := s.Registration
				hosted = hosted || reg.Hosted || reg.Agent
				hostedLead = hostedLead || (reg.Hosted && !reg.Agent)
				if reg.ReplyID != id || !d.sessionGCHarness(reg.Harness) || d.regLive(reg, now) || s.Live || s.OpenAskIDs != "" || s.OpenAckIDs != "" || s.CountPolicy > 0 || s.CountUnheldAcks > 0 {
					protected = true
				}
				if c.Harness != "" && reg.Harness != "" && c.Harness != reg.Harness {
					protected = true
				}
				for _, v := range []string{reg.RegisteredAt, reg.HeartbeatAt, reg.EndedAt, reg.LastCallAt, reg.HostStoppedAt} {
					stamp(v)
				}
				clock(reg.LastSeen())
			}
			if cataloged && (row.Location == wsmeta.ArchiveArchived || len(row.RowJSON) > 0) {
				var s Session
				if len(row.RowJSON) == 0 || json.Unmarshal(row.RowJSON, &s) != nil {
					continue
				}
				inspect(s)
			}
			if s, found := indexed[id]; found {
				// Match Index.session's projection outside the index lock.
				at := d.index.opts.Now()
				s.Registration = d.index.effective(s.Registration, at)
				s.Live = s.Registration.Live(at)
				s.Lifecycle = DeriveSessionLifecycle(s.Registration, s.Hidden, at)
				inspect(s)
			}
			if reg, found := regs[id]; found {
				inspect(Session{Registration: reg})
			}
			// A registration can change after the pass census. Re-read only this ID,
			// never enumerate registry or session directories for each candidate batch.
			reg, readErr := ReadRegistrationFresh(d.dir, id)
			if readErr == nil {
				inspect(Session{Registration: reg})
			} else if !errors.Is(readErr, os.ErrNotExist) {
				continue
			}
			rec, found, err := d.meta.Record(ctx, id)
			if err != nil {
				return nil, err
			}
			_, durable, err := d.meta.DurableAgentRecord(ctx, id)
			if err != nil {
				return nil, err
			}
			if durable {
				continue
			}
			if found {
				var record sessionGCRecord
				if json.Unmarshal(rec.JSON, &record) != nil {
					continue
				}
				if record.ReplyID != "" && record.ReplyID != id {
					continue
				}
				if record.CompanionRole != "" || record.MiniOwnerReplyID != "" || !d.sessionGCHarness(record.Backend) || (c.Harness != "" && record.Backend != "" && c.Harness != record.Backend) {
					continue
				}
				stamp(record.CreatedAt)
				stamp(record.LastActiveAt)
				if record.HostPID != 0 || record.HolderID != "" || record.TurnOpen || len(record.Mail) > 0 || len(record.Queued) > 0 || len(record.PendingReports) > 0 || len(record.Reports) > 0 || record.HeldTurn != nil || record.QuotaContinuation != nil || record.PendingCompaction != nil || record.DurableTurn != nil {
					continue
				}
				stamp(record.ClosedAt)
				stamp(record.HandedOffAt)
				closed := record.ClosedAt != "" || record.HandedOffAt != ""
				if !closed {
					continue
				}
				if record.Lead && record.Parent == nil {
					if !cataloged {
						class = "retired_lead"
					} else if class != "retired_lead" {
						continue
					}
				} else if !record.Lead && class == "" && !cataloged {
					class = "closed_subagent"
				}
			}
			if protected || !stale {
				continue
			}
			if hostedLead && class != "retired_lead" {
				continue
			}
			if hosted || (r.Known && r.Lead) {
				// Stopping/parking does not delete a hosted lead. Only the archive's
				// explicit deletion classification permits its final expiry.
				if class != "retired_lead" && !(class == "closed_subagent" && !r.Lead) {
					continue
				}
			}
			if class == "" && !cataloged && !hosted && !found && !r.Known && (c.ParentlessLead || c.Missing) {
				class = "ended_cli"
			}
			switch class {
			case "retired_lead", "ended_cli", "closed_subagent":
				allowed[id] = true
			}
		}
		ok, err = ready(ctx)
		if err != nil || !ok {
			return nil, err
		}
		return allowed, nil
	})
}

// Unknown harnesses have no established expiry contract. Empty is the legacy CLI identity.
func (d *Daemon) sessionGCHarness(harness string) bool {
	if harness == "" {
		return true
	}
	_, registered := d.harnesses[harness]
	return registered && !retainsPiHistory(harness)
}

// Persisted record projection: snapshot-only liveness fields cannot establish
// that a cold runner record is idle.
type sessionGCRecord struct {
	agentRecordEnd
	ReplyID           string            `json:"reply_id"`
	CreatedAt         string            `json:"created_at"`
	LastActiveAt      string            `json:"last_active_at"`
	CompanionRole     string            `json:"companion_role"`
	MiniOwnerReplyID  string            `json:"mini_owner_reply_id"`
	HostPID           int               `json:"host_pid"`
	TurnOpen          bool              `json:"turn_open"`
	Mail              []json.RawMessage `json:"mail"`
	Queued            []json.RawMessage `json:"queued"`
	PendingReports    []json.RawMessage `json:"pending_reports"`
	Reports           []json.RawMessage `json:"reports"`
	HeldTurn          *json.RawMessage  `json:"held_turn"`
	QuotaContinuation *json.RawMessage  `json:"quota_continuation"`
	PendingCompaction *json.RawMessage  `json:"pending_compaction"`
	DurableTurn       *json.RawMessage  `json:"durable_turn"`
}
