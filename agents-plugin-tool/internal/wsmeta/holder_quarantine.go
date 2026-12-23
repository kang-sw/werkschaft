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
	"sort"
	"strconv"

	"github.com/kang-sw/devenv/internal/wsquarantine"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Post-floor quarantine of unusable authoritative holder records (ticket
// Phase 1, decision (6732)).
//
// VisitHolderCutoverCandidates and VisitHolderRecords fail closed on the
// first malformed durable/common/legacy row they meet, so a corrupt record
// can die before any visitor runs and trap cutover forever. The collectors
// here are the quarantine-only tolerant counterparts: they stream the same
// sources under the same read-only snapshot discipline, but record per-source
// validity instead of aborting, then decide — under the existing precedence
// rules (durable wins over common/legacy projections; agreeing projections
// may stand in for an absent durable record) — which effective entries are
// unusable. Only the rows and legacy files behind a bad source are retired:
// raw row bytes are preserved through wsquarantine.Batch.AddRawRows before
// any transactional delete, legacy files move intact through Batch.AddFile,
// and a healthy source for the same reply-id is never deleted.
//
// Callers must guarantee exclusive access (the dashboard singleton lock held
// by the cutover caller, zero live holder processes) before invoking the
// exported helpers: the read-only snapshot stamp check detects changes
// during collection, but the retirement transaction deletes by reply-id.
// Store-level failures (unreadable/unstable snapshot, missing tables,
// future database schema, non-empty journal) abort collection before any
// preservation or retirement, so a transient snapshot error never becomes a
// mass retirement. Errors name only reply-ids and reason codes, never record
// contents.

const (
	holderQuarantineTableDurable = "durable_agent_records"
	holderQuarantineTableCommon  = "agent_records"
	holderQuarantineTableDeltas  = "agent_record_deltas"
	holderQuarantineTableCursors = "agent_holder_cursors"
	holderQuarantineTableIndex   = "session_index"
)

// holderQuarantineTableOrder is the deterministic order in which raw rows
// are preserved (and audit entries appended) for one entry.
var holderQuarantineTableOrder = []string{
	holderQuarantineTableDurable,
	holderQuarantineTableCommon,
	holderQuarantineTableDeltas,
	holderQuarantineTableCursors,
	holderQuarantineTableIndex,
}

type holderQuarantineSourceSummary struct {
	present bool
	valid   bool
	shape   holderRecordShape
	reason  string
}

type holderQuarantineSummary struct {
	id      string
	durable holderQuarantineSourceSummary
	common  holderQuarantineSourceSummary
	legacy  holderQuarantineSourceSummary

	legacyAgentPath      string
	legacyAgentUnmovable bool
	legacyRegBad         bool
	legacyRegReason      string
	legacyRegPath        string
	legacyRegUnmovable   bool
	sessionSymlinkPath   string
}

type holderQuarantineEntry struct {
	id     string
	reason string

	rowsByTable map[string][]wsquarantine.RawRow

	deleteDurable bool
	deleteCommon  bool
	deleteIndex   bool

	legacyAgentPath    string
	legacyRegPath      string
	sessionSymlinkPath string
	unmovable          bool
}

// QuarantineHolderCutoverRecords preserves and retires every effective
// holder-record entry that this binary cannot interpret: malformed,
// future-schema, mismatched, incomplete or unreadable durable/common agent
// records (including their delta/cursor overlays), ambiguous projection
// sets, and — on the legacy traversal — unusable agent.json and
// registration.json files. Healthy sources are retained. It is idempotent:
// a rerun after an interruption finds the already-retired entries gone and
// converges without touching healthy records.
func QuarantineHolderCutoverRecords(ctx context.Context, dir string, batch *wsquarantine.Batch) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir == "" {
		return fmt.Errorf("wsmeta: holder quarantine: empty dashboard directory")
	}
	if batch == nil {
		return fmt.Errorf("wsmeta: holder quarantine: nil quarantine batch")
	}
	entries, err := collectHolderQuarantineEntries(ctx, dir, "", false, "")
	if err != nil {
		return err
	}
	return retireHolderQuarantineEntries(ctx, dir, batch, entries)
}

// QuarantineHolderRecordByID preserves and retires every agent-record source
// of one reply-id, whether or not the sources are individually valid. The
// dashboard cutover uses it for entries its (stricter) classification proved
// unusable — for example an invalid record timestamp — after the tolerant
// scan above has already removed the rows that die before a visitor. A
// reply-id with no record evidence anywhere is a no-op.
func QuarantineHolderRecordByID(ctx context.Context, dir string, batch *wsquarantine.Batch, replyID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir == "" {
		return fmt.Errorf("wsmeta: holder quarantine: empty dashboard directory")
	}
	if batch == nil {
		return fmt.Errorf("wsmeta: holder quarantine: nil quarantine batch")
	}
	entries, err := collectHolderQuarantineEntries(ctx, dir, replyID, true, "invalid_record_timestamp")
	if err != nil {
		return err
	}
	return retireHolderQuarantineEntries(ctx, dir, batch, entries)
}

func collectHolderQuarantineEntries(ctx context.Context, dir, onlyID string, forceAll bool, forceReason string) ([]holderQuarantineEntry, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("wsmeta: holder quarantine: resolve directory: %w", err)
	}
	info, err := wsstate.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: not a directory", dir)
	}
	dbPath := filepath.Join(abs, DBName)
	dbStamp, err := statHolderRegular(dbPath)
	if err != nil {
		return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: %w", dir, err)
	}
	summaries := map[string]*holderQuarantineSummary{}
	get := func(id string) *holderQuarantineSummary {
		s, ok := summaries[id]
		if !ok {
			s = &holderQuarantineSummary{id: id}
			summaries[id] = s
		}
		return s
	}
	if !dbStamp.exists {
		present, err := holderSidecarPresent(dbPath)
		if err != nil {
			return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: %w", dir, err)
		}
		if present {
			return nil, fmt.Errorf("wsmeta: holder quarantine in %s is uncertain: database sidecar exists without a database", dir)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := collectHolderQuarantineLegacy(ctx, abs, get); err != nil {
			return nil, err
		}
		return decideHolderQuarantineEntries(summaries, false, onlyID, forceAll, forceReason), nil
	}

	before, err := captureHolderDBState(dbPath)
	if err != nil {
		return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: %w", dir, err)
	}
	if err := rejectHolderUnsafeState(dir, before); err != nil {
		return nil, err
	}
	snapshot, err := wssqlite.OpenReadOnlySnapshot(ctx, dbPath, wssqlite.SnapshotOptions{
		ExclusiveWALRetainedBytes: JournalSizeLimit,
	})
	if err != nil {
		if errors.Is(err, wssqlite.ErrSourceChanged) {
			return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unstable: %w", dir, err)
		}
		return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: %w", dir, err)
	}
	var entries []holderQuarantineEntry
	workErr := func() error {
		db := snapshot.DB()
		imported, err := inspectHolderDB(ctx, db)
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine in %s: %w", dir, err)
		}
		if err := collectHolderQuarantineDurable(ctx, db, get); err != nil {
			return err
		}
		if err := collectHolderQuarantineCommon(ctx, db, get); err != nil {
			return err
		}
		if !imported {
			if err := collectHolderQuarantineLegacy(ctx, abs, get); err != nil {
				return err
			}
		}
		entries = decideHolderQuarantineEntries(summaries, imported, onlyID, forceAll, forceReason)
		for i := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := fetchHolderQuarantineRows(ctx, db, imported, &entries[i]); err != nil {
				return err
			}
		}
		return nil
	}()
	closeErr := snapshot.Close()
	if workErr != nil {
		return nil, workErr
	}
	if closeErr != nil {
		if errors.Is(closeErr, wssqlite.ErrSourceChanged) {
			return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unstable: %w", dir, closeErr)
		}
		return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: %w", dir, closeErr)
	}
	after, err := captureHolderDBState(dbPath)
	if err != nil {
		return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unstable: %w", dir, err)
	}
	if !sameHolderDBState(before, after) {
		return nil, fmt.Errorf("wsmeta: holder quarantine in %s is unstable: database or sidecar changed while reading", dir)
	}
	return entries, nil
}

// tolerant shape/record validators mirror parseHolderShape and
// validateHolderRecord but return a stable reason code instead of aborting.

func holderQuarantineParseShape(raw []byte) (holderRecordShape, string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return holderRecordShape{}, "malformed"
	}
	var shape holderRecordShape
	if err := json.Unmarshal(trimmed, &shape); err != nil {
		return holderRecordShape{}, "malformed"
	}
	if shape.SchemaVersion > SchemaVersion {
		return shape, "future_schema"
	}
	if shape.SchemaVersion < 0 {
		return shape, "malformed"
	}
	return shape, ""
}

func holderQuarantineValidateRecord(id string, raw []byte) (holderRecordShape, string) {
	shape, reason := holderQuarantineParseShape(raw)
	if reason != "" {
		return shape, reason
	}
	if shape.ReplyID != id {
		return shape, "mismatched_reply_id"
	}
	if shape.WSKey == "" || shape.Root == "" {
		return shape, "incomplete_record"
	}
	return shape, ""
}

func collectHolderQuarantineDurable(ctx context.Context, db *sql.DB, get func(string) *holderQuarantineSummary) error {
	after := ""
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := db.QueryContext(driverCtx(ctx), fmt.Sprintf(`SELECT reply_id, backend, record_json FROM durable_agent_records WHERE reply_id %s ? ORDER BY reply_id LIMIT ?`, holderKeysetOp(after)), after, holderRecordBatchSize)
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine durable records are unreadable: %w", err)
		}
		count := 0
		for rows.Next() {
			var id, backend string
			var raw []byte
			if err := rows.Scan(&id, &backend, &raw); err != nil {
				_ = rows.Close()
				return fmt.Errorf("wsmeta: holder quarantine durable records are unreadable: %w", err)
			}
			count++
			after = id
			s := get(id)
			s.durable.present = true
			shape, reason := holderQuarantineValidateRecord(id, raw)
			s.durable.shape = shape
			switch {
			case validReplyID(id) != nil:
				s.durable.reason = "invalid_reply_id"
			case reason != "":
				s.durable.reason = reason
			case backend == "":
				s.durable.reason = "missing_backend"
			case shape.Backend != backend:
				s.durable.reason = "backend_mismatch"
			default:
				s.durable.valid = true
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("wsmeta: holder quarantine durable records are unreadable: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("wsmeta: holder quarantine durable records are unreadable: %w", err)
		}
		if count < holderRecordBatchSize {
			return nil
		}
	}
}

type holderQuarantineDelta struct {
	seq    int64
	patch  []byte
	reason string
}

type holderQuarantineCursor struct {
	holder string
	seq    int64
}

func collectHolderQuarantineCommon(ctx context.Context, db *sql.DB, get func(string) *holderQuarantineSummary) error {
	after := ""
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		type commonBase struct {
			id        string
			snapshot  []byte
			nextDelta int64
		}
		var bases []commonBase
		rows, err := db.QueryContext(driverCtx(ctx), fmt.Sprintf(`SELECT reply_id, snapshot_json, next_delta FROM agent_records WHERE reply_id %s ? ORDER BY reply_id LIMIT ?`, holderKeysetOp(after)), after, holderRecordBatchSize)
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine agent records are unreadable: %w", err)
		}
		for rows.Next() {
			var b commonBase
			if err := rows.Scan(&b.id, &b.snapshot, &b.nextDelta); err != nil {
				_ = rows.Close()
				return fmt.Errorf("wsmeta: holder quarantine agent records are unreadable: %w", err)
			}
			bases = append(bases, b)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("wsmeta: holder quarantine agent records are unreadable: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("wsmeta: holder quarantine agent records are unreadable: %w", err)
		}
		if len(bases) == 0 {
			break
		}
		lastID := bases[len(bases)-1].id
		baseSet := make(map[string]struct{}, len(bases))
		for _, b := range bases {
			baseSet[b.id] = struct{}{}
			s := get(b.id)
			s.common.present = true
		}
		deltas := map[string][]holderQuarantineDelta{}
		drows, err := db.QueryContext(driverCtx(ctx), fmt.Sprintf(`SELECT reply_id, seq, patch_json FROM agent_record_deltas WHERE reply_id %s ? AND reply_id <= ? ORDER BY reply_id, seq`, holderKeysetOp(after)), after, lastID)
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine agent record deltas are unreadable: %w", err)
		}
		for drows.Next() {
			var id string
			var seq int64
			var patch []byte
			if err := drows.Scan(&id, &seq, &patch); err != nil {
				_ = drows.Close()
				return fmt.Errorf("wsmeta: holder quarantine agent record deltas are unreadable: %w", err)
			}
			_, reason := holderQuarantineParseShape(patch)
			deltas[id] = append(deltas[id], holderQuarantineDelta{seq: seq, patch: append([]byte(nil), patch...), reason: reason})
		}
		if err := drows.Err(); err != nil {
			_ = drows.Close()
			return fmt.Errorf("wsmeta: holder quarantine agent record deltas are unreadable: %w", err)
		}
		if err := drows.Close(); err != nil {
			return fmt.Errorf("wsmeta: holder quarantine agent record deltas are unreadable: %w", err)
		}
		cursors := map[string][]holderQuarantineCursor{}
		crows, err := db.QueryContext(driverCtx(ctx), fmt.Sprintf(`SELECT reply_id, holder_id, holder_seq FROM agent_holder_cursors WHERE reply_id %s ? AND reply_id <= ? ORDER BY reply_id, holder_id`, holderKeysetOp(after)), after, lastID)
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine agent record cursors are unreadable: %w", err)
		}
		for crows.Next() {
			var id, holder string
			var seq int64
			if err := crows.Scan(&id, &holder, &seq); err != nil {
				_ = crows.Close()
				return fmt.Errorf("wsmeta: holder quarantine agent record cursors are unreadable: %w", err)
			}
			cursors[id] = append(cursors[id], holderQuarantineCursor{holder: holder, seq: seq})
		}
		if err := crows.Err(); err != nil {
			_ = crows.Close()
			return fmt.Errorf("wsmeta: holder quarantine agent record cursors are unreadable: %w", err)
		}
		if err := crows.Close(); err != nil {
			return fmt.Errorf("wsmeta: holder quarantine agent record cursors are unreadable: %w", err)
		}

		// Orphan overlay groups inside this batch range (no base row).
		for id := range deltas {
			if _, ok := baseSet[id]; !ok {
				s := get(id)
				s.common.present = true
				s.common.reason = "orphan_delta"
			}
		}
		for id := range cursors {
			if _, ok := baseSet[id]; !ok {
				s := get(id)
				if s.common.present && s.common.reason == "orphan_delta" {
					continue
				}
				s.common.present = true
				s.common.reason = "orphan_cursor"
			}
		}

		for _, b := range bases {
			s := get(b.id)
			ds := deltas[b.id]
			cs := cursors[b.id]
			reason := ""
			var shape holderRecordShape
			switch {
			case validReplyID(b.id) != nil:
				reason = "invalid_reply_id"
			case b.nextDelta != int64(len(ds)+1):
				reason = "gapped_delta"
			default:
				if _, r := holderQuarantineParseShape(b.snapshot); r != "" {
					reason = r
				}
				for i, d := range ds {
					if reason != "" {
						break
					}
					if d.seq != int64(i+1) {
						reason = "gapped_delta"
					} else if d.reason != "" {
						reason = d.reason
					}
				}
				cursorMap := map[string]uint64{}
				for _, c := range cs {
					if reason == "" && (c.holder == "" || c.seq < 0) {
						reason = "invalid_cursor"
					}
					if c.holder != "" && c.seq >= 0 {
						cursorMap[c.holder] = uint64(c.seq)
					}
				}
				if reason == "" {
					raw := b.snapshot
					if len(ds) > 0 || len(cs) > 0 {
						patches := make([][]byte, len(ds))
						for i, d := range ds {
							patches[i] = d.patch
						}
						assembled, err := mergeRecord(b.snapshot, patches, cursorMap)
						if err != nil {
							reason = "malformed"
						} else {
							raw = assembled
						}
					}
					if reason == "" {
						shape, reason = holderQuarantineValidateRecord(b.id, raw)
					}
				}
			}
			s.common.shape = shape
			if reason == "" {
				s.common.valid = true
			} else {
				s.common.reason = reason
			}
		}
		after = lastID
		if len(bases) < holderRecordBatchSize {
			break
		}
	}

	// Orphan overlays beyond the last base batch (or with no bases at all):
	// the same NOT EXISTS sweep validateHolderCommonIntegrity runs, recorded
	// per entry instead of aborting the scan.
	for _, check := range []struct {
		reason string
		query  string
	}{
		{"orphan_delta", `SELECT DISTINCT d.reply_id FROM agent_record_deltas d WHERE NOT EXISTS (SELECT 1 FROM agent_records r WHERE r.reply_id = d.reply_id)`},
		{"orphan_cursor", `SELECT DISTINCT c.reply_id FROM agent_holder_cursors c WHERE NOT EXISTS (SELECT 1 FROM agent_records r WHERE r.reply_id = c.reply_id)`},
	} {
		rows, err := db.QueryContext(driverCtx(ctx), check.query)
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine agent records are unreadable: %w", err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return fmt.Errorf("wsmeta: holder quarantine agent records are unreadable: %w", err)
			}
			s := get(id)
			if !s.common.present {
				s.common.present = true
				s.common.reason = check.reason
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("wsmeta: holder quarantine agent records are unreadable: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("wsmeta: holder quarantine agent records are unreadable: %w", err)
		}
	}
	return nil
}

// holderQuarantineRegShape mirrors the registration fields the dashboard
// cutover classification validates (internal/wsdashboard
// holderCutoverRegistration); schema 1 is SchemaVersion for both stores.
type holderQuarantineRegShape struct {
	SchemaVersion  int    `json:"schema_version"`
	ReplyID        string `json:"reply_id"`
	Hosted         bool   `json:"hosted"`
	Agent          bool   `json:"agent"`
	HostPID        int    `json:"host_pid"`
	SharedHolderID string `json:"shared_holder_id"`
	HostStopped    bool   `json:"host_stopped"`
	HostStoppedAt  string `json:"host_stopped_at"`
	EndedAt        string `json:"ended_at"`
}

func collectHolderQuarantineLegacy(ctx context.Context, dir string, get func(string) *holderQuarantineSummary) error {
	sessionsPath := filepath.Join(dir, sessionsDirName)
	info, err := wsstate.Lstat(sessionsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("wsmeta: holder quarantine legacy sessions in %s are unreadable: %w", dir, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("wsmeta: holder quarantine legacy sessions in %s are unsafe: symbolic link", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("wsmeta: holder quarantine legacy sessions in %s are unreadable: not a directory", dir)
	}
	entries, err := wsstate.ReadDir(sessionsPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder quarantine legacy sessions in %s are unreadable: %w", dir, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := entry.Name()
		if !replyIDPattern.MatchString(id) {
			continue
		}
		sessionDir := filepath.Join(dir, sessionsDirName, id)
		sessionInfo, err := wsstate.Lstat(sessionDir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine legacy session %s is unreadable: %w", id, err)
		}
		s := get(id)
		if sessionInfo.Mode()&fs.ModeSymlink != 0 {
			// The link itself is movable evidence; its target is never
			// followed (see retireHolderQuarantineEntries).
			s.sessionSymlinkPath = sessionDir
			continue
		}
		if !sessionInfo.IsDir() {
			continue
		}
		agentPath := filepath.Join(sessionDir, "agent.json")
		before, err := wsstate.Lstat(agentPath)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// No legacy agent record.
		case err != nil:
			s.legacy.present = true
			s.legacy.reason = "unreadable"
			s.legacyAgentPath = agentPath
		case before.Mode()&fs.ModeSymlink != 0:
			s.legacy.present = true
			s.legacy.reason = "unsafe_symlink"
			s.legacyAgentPath = agentPath
		case !before.Mode().IsRegular():
			s.legacy.present = true
			s.legacy.reason = "unreadable"
			s.legacyAgentPath = agentPath
			s.legacyAgentUnmovable = true
		default:
			raw, rerr := readRegularFile(agentPath)
			if rerr != nil {
				s.legacy.present = true
				s.legacy.reason = "unreadable"
				s.legacyAgentPath = agentPath
				break
			}
			s.legacy.present = true
			s.legacyAgentPath = agentPath
			stable := true
			if afterInfo, serr := wsstate.Lstat(agentPath); serr != nil || afterInfo.Mode()&fs.ModeSymlink != 0 || !wsstate.SameFileMetadata(before, afterInfo) {
				stable = false
			}
			if !stable {
				s.legacy.reason = "unstable"
				break
			}
			shape, reason := holderQuarantineValidateRecord(id, raw)
			s.legacy.shape = shape
			if reason == "" {
				s.legacy.valid = true
			} else {
				s.legacy.reason = reason
			}
		}

		regPath := filepath.Join(sessionDir, "registration.json")
		regBefore, err := wsstate.Lstat(regPath)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// No registration evidence.
		case err != nil:
			s.legacyRegBad = true
			s.legacyRegReason = "unreadable"
			s.legacyRegPath = regPath
		case regBefore.Mode()&fs.ModeSymlink != 0:
			s.legacyRegBad = true
			s.legacyRegReason = "unsafe_symlink"
			s.legacyRegPath = regPath
		case !regBefore.Mode().IsRegular():
			s.legacyRegBad = true
			s.legacyRegReason = "unreadable"
			s.legacyRegPath = regPath
			s.legacyRegUnmovable = true
		case regBefore.Size() > holderCandidateRegistrationLimit:
			s.legacyRegBad = true
			s.legacyRegReason = "malformed"
			s.legacyRegPath = regPath
		default:
			raw, rerr := readRegularFile(regPath)
			if rerr != nil {
				s.legacyRegBad = true
				s.legacyRegReason = "unreadable"
				s.legacyRegPath = regPath
				break
			}
			s.legacyRegPath = regPath
			if len(raw) > holderCandidateRegistrationLimit {
				s.legacyRegBad = true
				s.legacyRegReason = "malformed"
				break
			}
			stable := true
			if afterInfo, serr := wsstate.Lstat(regPath); serr != nil || afterInfo.Mode()&fs.ModeSymlink != 0 || !wsstate.SameFileMetadata(regBefore, afterInfo) {
				stable = false
			}
			if !stable {
				s.legacyRegBad = true
				s.legacyRegReason = "unstable"
				break
			}
			var reg holderQuarantineRegShape
			if jerr := json.Unmarshal(raw, &reg); jerr != nil {
				s.legacyRegBad = true
				s.legacyRegReason = "malformed"
			} else if reg.ReplyID != id {
				s.legacyRegBad = true
				s.legacyRegReason = "mismatched_reply_id"
			} else if reg.SchemaVersion < 0 || reg.SchemaVersion > SchemaVersion {
				s.legacyRegBad = true
				s.legacyRegReason = "future_schema"
			}
		}
	}
	return nil
}

func decideHolderQuarantineEntries(summaries map[string]*holderQuarantineSummary, imported bool, onlyID string, forceAll bool, forceReason string) []holderQuarantineEntry {
	ids := make([]string, 0, len(summaries))
	for id := range summaries {
		if forceAll && id != onlyID {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var entries []holderQuarantineEntry
	for _, id := range ids {
		s := summaries[id]
		e := holderQuarantineEntry{id: id, rowsByTable: map[string][]wsquarantine.RawRow{}}
		setReason := func(reason string) {
			if e.reason == "" && reason != "" {
				e.reason = reason
			}
		}
		if forceAll {
			e.reason = forceReason
			e.deleteDurable = s.durable.present
			e.deleteCommon = s.common.present
			if s.durable.present && !s.durable.valid {
				setReason(s.durable.reason)
			}
			if s.common.present && !s.common.valid {
				setReason(s.common.reason)
			}
			if s.legacy.present {
				e.legacyAgentPath = s.legacyAgentPath
				if s.legacyAgentUnmovable {
					e.unmovable = true
				}
			}
			if s.legacyRegBad {
				e.legacyRegPath = s.legacyRegPath
				if s.legacyRegUnmovable {
					e.unmovable = true
				}
			}
			e.sessionSymlinkPath = s.sessionSymlinkPath
			e.deleteIndex = imported && (s.durable.present || s.common.present)
			if e.deleteDurable || e.deleteCommon || e.legacyAgentPath != "" || e.legacyRegPath != "" || e.sessionSymlinkPath != "" || e.unmovable {
				entries = append(entries, e)
			}
			continue
		}

		survivingValid := false
		durableBad := s.durable.present && !s.durable.valid
		commonBad := s.common.present && !s.common.valid
		legacyBad := s.legacy.present && !s.legacy.valid
		commonValid := s.common.present && s.common.valid
		legacyValid := s.legacy.present && s.legacy.valid

		retireCommonAndLegacyAmbiguity := func() {
			e.deleteCommon = true
			e.legacyAgentPath = s.legacyAgentPath
			if s.legacyAgentUnmovable {
				e.unmovable = true
			}
			e.reason = "ambiguous_sources"
		}

		switch {
		case s.durable.present && s.durable.valid:
			// Durable precedence: a healthy durable record is the effective
			// entry. Invalid shadowed projections still block every scan,
			// so only those sources retire; agreeing or not, valid shadows
			// stay (the merge ignores them when durable wins).
			survivingValid = true
			if commonBad {
				e.deleteCommon = true
				setReason(s.common.reason)
			}
			if legacyBad {
				e.legacyAgentPath = s.legacyAgentPath
				if s.legacyAgentUnmovable {
					e.unmovable = true
				}
				setReason(s.legacy.reason)
			}
		case durableBad:
			e.deleteDurable = true
			setReason(s.durable.reason)
			if commonValid && legacyValid && s.common.shape != s.legacy.shape {
				retireCommonAndLegacyAmbiguity()
			} else {
				if commonValid {
					survivingValid = true
				}
				if legacyValid {
					survivingValid = true
				}
				if commonBad {
					e.deleteCommon = true
					setReason(s.common.reason)
				}
				if legacyBad {
					e.legacyAgentPath = s.legacyAgentPath
					if s.legacyAgentUnmovable {
						e.unmovable = true
					}
					setReason(s.legacy.reason)
				}
			}
		default:
			if commonValid && legacyValid && s.common.shape != s.legacy.shape {
				retireCommonAndLegacyAmbiguity()
			} else {
				if commonValid {
					survivingValid = true
				}
				if legacyValid {
					survivingValid = true
				}
				if commonBad {
					e.deleteCommon = true
					setReason(s.common.reason)
				}
				if legacyBad {
					e.legacyAgentPath = s.legacyAgentPath
					if s.legacyAgentUnmovable {
						e.unmovable = true
					}
					setReason(s.legacy.reason)
				}
			}
		}

		if s.legacyRegBad {
			e.legacyRegPath = s.legacyRegPath
			if s.legacyRegUnmovable {
				e.unmovable = true
			}
			setReason(s.legacyRegReason)
		}
		if s.sessionSymlinkPath != "" {
			e.sessionSymlinkPath = s.sessionSymlinkPath
			setReason("unsafe_symlink")
		}
		if imported && !survivingValid && (e.deleteDurable || e.deleteCommon) {
			e.deleteIndex = true
		}
		if e.reason == "" {
			e.reason = "malformed"
		}
		if e.deleteDurable || e.deleteCommon || e.deleteIndex || e.legacyAgentPath != "" || e.legacyRegPath != "" || e.sessionSymlinkPath != "" {
			entries = append(entries, e)
		}
	}
	return entries
}

type holderQuarantineCursorPayload struct {
	HolderID  string `json:"holder_id"`
	HolderSeq int64  `json:"holder_seq"`
}

// fetchHolderQuarantineRows point-reads the raw rows of only the sources
// being retired for this entry (no census beyond the collected bad ids).
// Blob payloads are the stored bytes exactly; cursor rows have no blob
// column, so their preserved payload is the deterministic JSON encoding of
// the row's holder fields.
func fetchHolderQuarantineRows(ctx context.Context, db *sql.DB, imported bool, e *holderQuarantineEntry) error {
	add := func(table string, row wsquarantine.RawRow) {
		e.rowsByTable[table] = append(e.rowsByTable[table], row)
	}
	if e.deleteDurable {
		var raw []byte
		err := db.QueryRowContext(driverCtx(ctx), `SELECT record_json FROM durable_agent_records WHERE reply_id = ?`, e.id).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
		}
		if err == nil {
			add(holderQuarantineTableDurable, wsquarantine.RawRow{Key: e.id, Payload: append([]byte(nil), raw...)})
		}
	}
	if e.deleteCommon {
		var raw []byte
		err := db.QueryRowContext(driverCtx(ctx), `SELECT snapshot_json FROM agent_records WHERE reply_id = ?`, e.id).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
		}
		if err == nil {
			add(holderQuarantineTableCommon, wsquarantine.RawRow{Key: e.id, Payload: append([]byte(nil), raw...)})
		}
		drows, err := db.QueryContext(driverCtx(ctx), `SELECT seq, patch_json FROM agent_record_deltas WHERE reply_id = ? ORDER BY seq`, e.id)
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
		}
		for drows.Next() {
			var seq int64
			var patch []byte
			if err := drows.Scan(&seq, &patch); err != nil {
				_ = drows.Close()
				return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
			}
			add(holderQuarantineTableDeltas, wsquarantine.RawRow{Key: e.id + "/" + strconv.FormatInt(seq, 10), Payload: append([]byte(nil), patch...)})
		}
		if err := drows.Err(); err != nil {
			_ = drows.Close()
			return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
		}
		if err := drows.Close(); err != nil {
			return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
		}
		crows, err := db.QueryContext(driverCtx(ctx), `SELECT holder_id, holder_seq FROM agent_holder_cursors WHERE reply_id = ? ORDER BY holder_id`, e.id)
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
		}
		for crows.Next() {
			var holder string
			var seq int64
			if err := crows.Scan(&holder, &seq); err != nil {
				_ = crows.Close()
				return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
			}
			payload, _ := json.Marshal(holderQuarantineCursorPayload{HolderID: holder, HolderSeq: seq})
			add(holderQuarantineTableCursors, wsquarantine.RawRow{Key: e.id + "/" + holder, Payload: payload})
		}
		if err := crows.Err(); err != nil {
			_ = crows.Close()
			return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
		}
		if err := crows.Close(); err != nil {
			return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
		}
	}
	if e.deleteIndex && imported {
		var exists int
		if err := db.QueryRowContext(driverCtx(ctx), `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'session_index')`).Scan(&exists); err != nil {
			return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
		}
		if exists != 0 {
			var raw []byte
			err := db.QueryRowContext(driverCtx(ctx), `SELECT registration_json FROM session_index WHERE reply_id = ?`, e.id).Scan(&raw)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("wsmeta: holder quarantine record %s rows are unreadable: %w", e.id, err)
			}
			if err == nil && raw != nil {
				add(holderQuarantineTableIndex, wsquarantine.RawRow{Key: e.id, Payload: append([]byte(nil), raw...)})
			}
		} else {
			// No session_index table (unseeded complete import): nothing to
			// preserve or retire.
			e.deleteIndex = false
		}
	}
	return nil
}

func retireHolderQuarantineEntries(ctx context.Context, dir string, batch *wsquarantine.Batch, entries []holderQuarantineEntry) error {
	if len(entries) == 0 {
		return nil
	}
	needsDB := false
	for _, e := range entries {
		if e.deleteDurable || e.deleteCommon || e.deleteIndex {
			needsDB = true
			break
		}
	}
	var db *sql.DB
	if needsDB {
		dbPath := filepath.Join(dir, DBName)
		stamp, err := statHolderRegular(dbPath)
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: %w", dir, err)
		}
		if !stamp.exists {
			return fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: database missing", dir)
		}
		// mode=rw: a vanished database must fail here, never be recreated
		// as an empty store by the retirement open.
		db, err = sql.Open("sqlite", sqliteURI(dbPath)+"?mode=rw")
		if err != nil {
			return fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: %w", dir, err)
		}
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		for _, stmt := range []string{`PRAGMA busy_timeout=5000`, `PRAGMA foreign_keys=ON`} {
			if _, err := db.ExecContext(driverCtx(ctx), stmt); err != nil {
				_ = db.Close()
				return fmt.Errorf("wsmeta: holder quarantine in %s is unreadable: %w", dir, err)
			}
		}
		defer func() { _ = db.Close() }()
	}

	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.unmovable {
			return fmt.Errorf("wsmeta: holder quarantine record %s is unreadable: unsupported legacy file type", e.id)
		}
		meta := map[string]string{"reply_id": e.id, "reason": e.reason}
		for _, table := range holderQuarantineTableOrder {
			rows := e.rowsByTable[table]
			if len(rows) == 0 {
				continue
			}
			if _, err := batch.AddRawRows(table, rows, meta); err != nil {
				return fmt.Errorf("wsmeta: holder quarantine record %s: %w", e.id, err)
			}
		}
		for _, path := range []string{e.sessionSymlinkPath, e.legacyAgentPath, e.legacyRegPath} {
			if path == "" {
				continue
			}
			if err := verifyHolderQuarantineMovePath(dir, e.id, path); err != nil {
				return err
			}
			if _, err := batch.AddFile(path, meta); err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue // already moved by an interrupted prior run
				}
				return fmt.Errorf("wsmeta: holder quarantine record %s: %w", e.id, err)
			}
		}
		if db == nil {
			continue
		}
		if err := retireHolderQuarantineTx(ctx, db, e); err != nil {
			return err
		}
	}
	return nil
}

func retireHolderQuarantineTx(ctx context.Context, db *sql.DB, e holderQuarantineEntry) error {
	tx, err := db.BeginTx(driverCtx(ctx), nil)
	if err != nil {
		return fmt.Errorf("wsmeta: holder quarantine record %s retirement failed: %w", e.id, err)
	}
	defer func() { _ = tx.Rollback() }()
	stmts := []string{}
	if e.deleteCommon {
		stmts = append(stmts,
			`DELETE FROM agent_holder_cursors WHERE reply_id = ?`,
			`DELETE FROM agent_record_deltas WHERE reply_id = ?`,
			`DELETE FROM agent_records WHERE reply_id = ?`,
		)
	}
	if e.deleteDurable {
		stmts = append(stmts, `DELETE FROM durable_agent_records WHERE reply_id = ?`)
	}
	if e.deleteIndex {
		stmts = append(stmts, `DELETE FROM session_index WHERE reply_id = ?`)
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(driverCtx(ctx), stmt, e.id); err != nil {
			return fmt.Errorf("wsmeta: holder quarantine record %s retirement failed: %w", e.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("wsmeta: holder quarantine record %s retirement failed: %w", e.id, err)
	}
	return nil
}

// verifyHolderQuarantineMovePath refuses a legacy file move whose
// sessions/<id> ancestors are symlinks or swapped directories. A final
// symlink component (or the session symlink itself) is movable as a link:
// Batch.AddFile moves the link, never its target, and its own containment
// check resolves the parent chain against the state directory.
func verifyHolderQuarantineMovePath(dir, id, path string) error {
	if validReplyID(id) != nil {
		return fmt.Errorf("wsmeta: holder quarantine record %s is unsafe: invalid reply-id", id)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("wsmeta: holder quarantine record %s is unsafe: %w", id, err)
	}
	sessionsPath := filepath.Join(absDir, sessionsDirName)
	info, err := wsstate.Lstat(sessionsPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder quarantine record %s is unsafe: %w", id, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("wsmeta: holder quarantine record %s is unsafe: sessions path", id)
	}
	if path == filepath.Join(absDir, sessionsDirName, id) {
		return nil
	}
	sessionInfo, err := wsstate.Lstat(filepath.Join(absDir, sessionsDirName, id))
	if err != nil {
		return fmt.Errorf("wsmeta: holder quarantine record %s is unsafe: %w", id, err)
	}
	if sessionInfo.Mode()&fs.ModeSymlink != 0 || !sessionInfo.IsDir() {
		return fmt.Errorf("wsmeta: holder quarantine record %s is unsafe: session path", id)
	}
	return nil
}
