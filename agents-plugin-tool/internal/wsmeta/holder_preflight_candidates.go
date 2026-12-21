package wsmeta

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// holderCandidateRegistrationLimit bounds one registration.json read on the
// cutover fallback traversal, matching the dashboard preflight's historical
// registration size limit.
const holderCandidateRegistrationLimit = 4 << 20

// HolderCutoverCandidate is one cutover-relevant session observed by
// VisitHolderCutoverCandidates: an effective agent record (durable wins over
// common/legacy projections, overlays applied) and/or registration evidence
// that is not proven settled history by the read-only snapshot. Settled
// historical sessions (closed or stopped registrations with retained holder
// ids, inert display rows) are never emitted, so callers point-read fresh
// registrations only for these candidates.
type HolderCutoverCandidate struct {
	ReplyID string
	// Record is the effective agent record JSON. It is nil and HasRecord is
	// false only for a registration-only session on the pre-SQLite fallback
	// traversal.
	Record    json.RawMessage
	HasRecord bool
	// RegistrationJSON is registration evidence from session_index
	// (complete import) or from the single legacy disk traversal
	// (absent/incomplete import). It is advisory on the complete path:
	// callers repoint-read the candidate's registration before acting.
	RegistrationJSON      []byte
	HasRegistration       bool
	RegistrationFromIndex bool
}

// VisitHolderCutoverCandidates streams cutover candidates from dashboard
// directory dir under the same read-only guardrails as VisitHolderRecords
// (WAL snapshot, schema/corruption/integrity checks, path safety, no writes,
// no sidecars). It preserves VisitHolderRecords unchanged for other callers.
//
//   - Complete import (import_state=complete): effective agent_records
//     (including deltas/cursors overlays and durable precedence) joined by
//     point lookup against session_index.registration_json. No
//     sessions/*/registration.json census and no orphan-display rejection:
//     a disk registration with no agent record is not visited, including
//     when the index is unseeded. Settled historical records (closed, or a
//     stopped consistent registration, with no open/durable work) are
//     excluded without any registration file open.
//   - Absent database or incomplete import: exactly one legacy
//     sessions/* traversal (holderLegacyIter in candidate mode) reads both
//     agent.json and registration.json per session, including
//     registration-only sessions, merged with any SQLite projections under
//     the same agreement rules as VisitHolderRecords.
//
// Malformed candidate evidence is emitted as a candidate (never silently
// skipped) so the caller can classify it; integrity failures of the store
// itself fail closed here.
func VisitHolderCutoverCandidates(ctx context.Context, dir string, visit func(HolderCutoverCandidate) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if dir == "" {
		return fmt.Errorf("wsmeta: holder records: empty dashboard directory")
	}
	if visit == nil {
		return fmt.Errorf("wsmeta: holder records: nil visitor")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records: resolve directory: %w", err)
	}
	info, err := wsstate.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: not a directory", dir)
	}
	dbPath := filepath.Join(abs, DBName)
	dbStamp, err := statHolderRegular(dbPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	if !dbStamp.exists {
		present, err := holderSidecarPresent(dbPath)
		if err != nil {
			return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
		}
		if present {
			return fmt.Errorf("wsmeta: holder records in %s are uncertain: database sidecar exists without a database", dir)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return visitHolderCandidateIterator(ctx, &holderLegacyIter{dir: abs, readRegistration: true}, visit)
	}
	return visitHolderCutoverSQLite(ctx, abs, dbPath, visit)
}

type holderCandidateObservation struct {
	id        string
	recordRaw []byte
	hasRecord bool
	regRaw    []byte
	hasReg    bool
	fromIndex bool
}

func emitHolderCandidate(ctx context.Context, obs holderCandidateObservation, visit func(HolderCutoverCandidate) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !holderCandidatePreliminary(obs) {
		return nil
	}
	cand := HolderCutoverCandidate{
		ReplyID:               obs.id,
		HasRecord:             obs.hasRecord,
		HasRegistration:       obs.hasReg,
		RegistrationFromIndex: obs.fromIndex,
	}
	if obs.hasRecord {
		cand.Record = append(json.RawMessage(nil), obs.recordRaw...)
	}
	if obs.hasReg {
		cand.RegistrationJSON = append([]byte(nil), obs.regRaw...)
	}
	return visit(cand)
}

func visitHolderCandidateIterator(ctx context.Context, iter holderRecordIter, visit func(HolderCutoverCandidate) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rec, ok, err := iter.next(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		if err := emitHolderCandidate(ctx, holderCandidateObservation{
			id: rec.id, recordRaw: rec.raw, hasRecord: rec.agentPresent,
			regRaw: rec.registrationRaw, hasReg: rec.hasRegistration,
		}, visit); err != nil {
			return err
		}
	}
}

func visitHolderCutoverSQLite(ctx context.Context, dir, dbPath string, visit func(HolderCutoverCandidate) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	before, err := captureHolderDBState(dbPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	if err := rejectHolderUnsafeState(dir, before); err != nil {
		return err
	}
	snapshot, err := wssqlite.OpenReadOnlySnapshot(ctx, dbPath, wssqlite.SnapshotOptions{
		ExclusiveWALRetainedBytes: JournalSizeLimit,
	})
	if err != nil {
		if errors.Is(err, wssqlite.ErrSourceChanged) {
			return fmt.Errorf("wsmeta: holder records in %s are unstable: %w", dir, err)
		}
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = snapshot.Close()
		}
	}()
	db := snapshot.DB()
	imported, err := inspectHolderDB(ctx, db)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s: %w", dir, err)
	}
	if err := validateHolderCommonIntegrity(ctx, db); err != nil {
		return fmt.Errorf("wsmeta: holder records in %s: %w", dir, err)
	}
	if imported {
		// Complete import: SQLite is authority. Point-lookup the index
		// registration per effective record; never walk sessions/*.
		index, err := openHolderCandidateIndex(ctx, db)
		if err != nil {
			return fmt.Errorf("wsmeta: holder records in %s: %w", dir, err)
		}
		err = mergeHolderIters(ctx, func(replyID string, raw json.RawMessage) error {
			regRaw, hasReg, err := index.registration(ctx, replyID)
			if err != nil {
				return err
			}
			return emitHolderCandidate(ctx, holderCandidateObservation{
				id: replyID, recordRaw: raw, hasRecord: true,
				regRaw: regRaw, hasReg: hasReg, fromIndex: true,
			}, visit)
		}, &holderDurableIter{db: db}, &holderCommonIter{db: db})
		if err != nil {
			return err
		}
	} else {
		// Incomplete import: one legacy candidate traversal merged with
		// the SQLite projections under VisitHolderRecords' rules.
		err = mergeHolderCandidateIters(ctx, &holderDurableIter{db: db},
			[]holderRecordIter{&holderCommonIter{db: db}, &holderLegacyIter{dir: dir, readRegistration: true}}, visit)
		if err != nil {
			return err
		}
	}
	if err := snapshot.Close(); err != nil {
		closed = true
		if errors.Is(err, wssqlite.ErrSourceChanged) {
			return fmt.Errorf("wsmeta: holder records in %s are unstable: %w", dir, err)
		}
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	closed = true
	after, err := captureHolderDBState(dbPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unstable: %w", dir, err)
	}
	if !sameHolderDBState(before, after) {
		return fmt.Errorf("wsmeta: holder records in %s are unstable: database or sidecar changed while reading", dir)
	}
	return nil
}

// mergeHolderCandidateIters mirrors mergeHolderIters (durable wins, agreeing
// projections) while carrying registration evidence and registration-only
// observations through the same single legacy traversal.
func mergeHolderCandidateIters(ctx context.Context, durable holderRecordIter, projections []holderRecordIter, visit func(HolderCutoverCandidate) error) error {
	sources := make([]holderSourceCursor, 0, 1+len(projections))
	hasDurable := durable != nil
	if hasDurable {
		sources = append(sources, holderSourceCursor{it: durable})
	}
	for _, it := range projections {
		if it != nil {
			sources = append(sources, holderSourceCursor{it: it})
		}
	}
	for i := range sources {
		if err := advanceHolderSource(ctx, &sources[i]); err != nil {
			return err
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		minID := ""
		found := false
		for i := range sources {
			if !sources[i].ok {
				continue
			}
			if !found || sources[i].rec.id < minID {
				minID = sources[i].rec.id
				found = true
			}
		}
		if !found {
			return nil
		}
		matched := make([]int, 0, len(sources))
		chosen := -1
		agentMatched := make([]int, 0, len(sources))
		regIdx := -1
		for i := range sources {
			if sources[i].ok && sources[i].rec.id == minID {
				matched = append(matched, i)
				if sources[i].rec.agentPresent {
					agentMatched = append(agentMatched, i)
					if chosen < 0 {
						chosen = i
					}
				}
				if regIdx < 0 && sources[i].rec.hasRegistration {
					regIdx = i
				}
			}
		}
		if !(hasDurable && chosen == 0) && len(agentMatched) > 1 {
			first := sources[agentMatched[0]].rec.shape
			for _, idx := range agentMatched[1:] {
				if sources[idx].rec.shape != first {
					return fmt.Errorf("wsmeta: holder record %s is ambiguous: authoritative sources disagree", minID)
				}
			}
		}
		obs := holderCandidateObservation{id: minID}
		if chosen >= 0 {
			obs.hasRecord = true
			obs.recordRaw = sources[chosen].rec.raw
		}
		if regIdx >= 0 {
			obs.hasReg = true
			obs.regRaw = sources[regIdx].rec.registrationRaw
		}
		if err := emitHolderCandidate(ctx, obs, visit); err != nil {
			return err
		}
		for _, idx := range matched {
			if err := advanceHolderSource(ctx, &sources[idx]); err != nil {
				return err
			}
		}
	}
}

// holderCandidateIndex point-reads session_index.registration_json for one
// reply-id at a time. A missing table (unseeded/older shapes the inspector
// does not require) reads as no index evidence, never as a disk census.
type holderCandidateIndex struct {
	db      *sql.DB
	present bool
}

func openHolderCandidateIndex(ctx context.Context, db *sql.DB) (*holderCandidateIndex, error) {
	var exists int
	if err := db.QueryRowContext(driverCtx(ctx), `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'session_index')`).Scan(&exists); err != nil {
		return nil, fmt.Errorf("holder session index is unreadable: %w", err)
	}
	return &holderCandidateIndex{db: db, present: exists != 0}, nil
}

func (ix *holderCandidateIndex) registration(ctx context.Context, replyID string) ([]byte, bool, error) {
	if !ix.present {
		return nil, false, nil
	}
	var raw []byte
	err := ix.db.QueryRowContext(driverCtx(ctx), `SELECT registration_json FROM session_index WHERE reply_id = ?`, replyID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("holder session index is unreadable: %w", err)
	}
	if raw == nil {
		return nil, false, nil
	}
	return raw, true, nil
}

type holderCandidateRecordInfo struct {
	HolderID      string            `json:"holder_id"`
	HostPID       int               `json:"host_pid"`
	Lead          bool              `json:"lead"`
	TurnOpen      bool              `json:"turn_open"`
	DurableTurn   json.RawMessage   `json:"durable_turn"`
	DurableSteers []json.RawMessage `json:"durable_steers"`
	ClosedAt      string            `json:"closed_at"`
	HandedOffAt   string            `json:"handed_off_at"`
}

func (r holderCandidateRecordInfo) associated() bool { return r.HolderID != "" || r.HostPID != 0 }

func (r holderCandidateRecordInfo) work() bool {
	return r.TurnOpen || hasHolderCandidateDurableTurn(r.DurableTurn) || len(r.DurableSteers) != 0
}

func (r holderCandidateRecordInfo) closed() bool { return r.ClosedAt != "" || r.HandedOffAt != "" }

func (r holderCandidateRecordInfo) timestampsValid() bool {
	return validHolderCandidateTimestamp(r.ClosedAt) && validHolderCandidateTimestamp(r.HandedOffAt)
}

type holderCandidateRegistrationInfo struct {
	ReplyID        string `json:"reply_id"`
	Hosted         bool   `json:"hosted"`
	HostPID        int    `json:"host_pid"`
	SharedHolderID string `json:"shared_holder_id"`
	HostStopped    bool   `json:"host_stopped"`
	HostStoppedAt  string `json:"host_stopped_at"`
	EndedAt        string `json:"ended_at"`
}

func (r holderCandidateRegistrationInfo) stopped() bool { return r.EndedAt != "" || r.HostStopped }

func (r holderCandidateRegistrationInfo) associated() bool {
	if r.HostPID != 0 || r.SharedHolderID != "" {
		return true
	}
	return r.Hosted && (!r.stopped() || !r.timestampsValid())
}

func (r holderCandidateRegistrationInfo) timestampsValid() bool {
	return validHolderCandidateTimestamp(r.EndedAt) && validHolderCandidateTimestamp(r.HostStoppedAt)
}

func (r holderCandidateRegistrationInfo) sharedConsistent(rec holderCandidateRecordInfo) bool {
	return r.SharedHolderID == "" ||
		(rec.Lead && strings.HasPrefix(rec.HolderID, "gs-") && r.SharedHolderID == rec.HolderID)
}

func validHolderCandidateTimestamp(value string) bool {
	if value == "" {
		return true
	}
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

func hasHolderCandidateDurableTurn(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) != 0 && !bytes.Equal(trimmed, []byte("null"))
}

// holderCandidatePreliminary reports whether snapshot evidence alone cannot
// prove the session settled history. Parse failures are candidates (the
// caller classifies them); they are never silently dropped here.
func holderCandidatePreliminary(obs holderCandidateObservation) bool {
	if !obs.hasRecord {
		if !obs.hasReg {
			return false
		}
		reg, err := parseHolderCandidateRegistration(obs.id, obs.regRaw)
		if err != nil {
			return true
		}
		return reg.associated()
	}
	var rec holderCandidateRecordInfo
	if err := json.Unmarshal(obs.recordRaw, &rec); err != nil {
		return true
	}
	if !rec.timestampsValid() {
		return true
	}
	if !obs.hasReg {
		if !rec.associated() && !rec.work() {
			return false
		}
		if rec.closed() && !rec.work() && rec.HostPID == 0 {
			return false
		}
		return true
	}
	reg, err := parseHolderCandidateRegistration(obs.id, obs.regRaw)
	if err != nil {
		return true
	}
	if !rec.work() && rec.HostPID == 0 && reg.HostPID == 0 && reg.timestampsValid() && reg.sharedConsistent(rec) {
		if rec.closed() && !reg.associated() {
			return false
		}
		if reg.stopped() {
			return false
		}
	}
	if !rec.associated() && !rec.work() && !reg.associated() {
		return false
	}
	return rec.associated() || rec.work() || reg.associated()
}

func parseHolderCandidateRegistration(id string, raw []byte) (holderCandidateRegistrationInfo, error) {
	var reg holderCandidateRegistrationInfo
	if err := json.Unmarshal(raw, &reg); err != nil {
		return reg, err
	}
	if reg.ReplyID != id {
		return reg, fmt.Errorf("registration reply-id mismatch")
	}
	return reg, nil
}
