package wsmeta

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/kang-sw/devenv/internal/wsquarantine"
	"github.com/kang-sw/devenv/internal/wsstate"
)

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

func holderQuarantineStamp(info fs.FileInfo, raw []byte) holderQuarantineFileStamp {
	if info == nil {
		return holderQuarantineFileStamp{}
	}
	stamp := holderQuarantineFileStamp{
		captured:  true,
		size:      info.Size(),
		mtimeNano: info.ModTime().UnixNano(),
		mode:      info.Mode(),
	}
	if raw != nil {
		sum := sha256.Sum256(raw)
		stamp.sha256 = hex.EncodeToString(sum[:])
	}
	return stamp
}

func holderQuarantineLinkStamp(path string, info fs.FileInfo) holderQuarantineFileStamp {
	stamp := holderQuarantineStamp(info, nil)
	if target, err := os.Readlink(path); err == nil {
		stamp.linkTarget = target
	}
	return stamp
}

func collectHolderQuarantineLegacy(ctx context.Context, dir string, validate HolderRecordValidator, get func(string) *holderQuarantineSummary) error {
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
			s.sessionStamp = holderQuarantineLinkStamp(sessionDir, sessionInfo)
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
			s.legacyAgentStamp = holderQuarantineLinkStamp(agentPath, before)
		case !before.Mode().IsRegular():
			s.legacy.present = true
			s.legacy.reason = "unreadable"
			s.legacyAgentPath = agentPath
			s.legacyAgentStamp = holderQuarantineStamp(before, nil)
			s.legacyAgentUnmovable = true
		default:
			raw, rerr := readRegularFile(agentPath)
			if rerr != nil {
				s.legacy.present = true
				s.legacy.reason = "unreadable"
				s.legacyAgentPath = agentPath
				s.legacyAgentStamp = holderQuarantineStamp(before, nil)
				break
			}
			s.legacy.present = true
			s.legacyAgentPath = agentPath
			s.legacyAgentStamp = holderQuarantineStamp(before, raw)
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
				reason = holderQuarantineStrictReason(validate, id, raw)
			}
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
			s.legacyRegStamp = holderQuarantineLinkStamp(regPath, regBefore)
		case !regBefore.Mode().IsRegular():
			s.legacyRegBad = true
			s.legacyRegReason = "unreadable"
			s.legacyRegPath = regPath
			s.legacyRegStamp = holderQuarantineStamp(regBefore, nil)
			s.legacyRegUnmovable = true
		case regBefore.Size() > holderCandidateRegistrationLimit:
			s.legacyRegBad = true
			s.legacyRegReason = "malformed"
			s.legacyRegPath = regPath
			s.legacyRegStamp = holderQuarantineStamp(regBefore, nil)
		default:
			raw, rerr := readRegularFile(regPath)
			if rerr != nil {
				s.legacyRegBad = true
				s.legacyRegReason = "unreadable"
				s.legacyRegPath = regPath
				s.legacyRegStamp = holderQuarantineStamp(regBefore, nil)
				break
			}
			s.legacyRegPath = regPath
			s.legacyRegStamp = holderQuarantineStamp(regBefore, raw)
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

func decideHolderQuarantineEntries(summaries map[string]*holderQuarantineSummary) []holderQuarantineEntry {
	ids := make([]string, 0, len(summaries))
	for id := range summaries {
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
		durableBad := s.durable.present && !s.durable.valid
		commonBad := s.common.present && !s.common.valid
		legacyBad := s.legacy.present && !s.legacy.valid
		commonValid := s.common.present && s.common.valid
		legacyValid := s.legacy.present && s.legacy.valid

		retireCommon := func() {
			e.deleteCommon = true
			setReason(s.common.reason)
		}
		retireLegacy := func() {
			e.legacyAgentPath = s.legacyAgentPath
			e.legacyAgentStamp = s.legacyAgentStamp
			if s.legacyAgentUnmovable {
				e.unmovable = true
			}
			setReason(s.legacy.reason)
		}
		// resolveProjections applies common-over-legacy precedence when no
		// valid durable record determines the effective entry. When both
		// projections are individually valid but disagree, the common
		// projection is the determined source: it survives and only the
		// disagreeing legacy shadow retires, instead of moving both
		// healthy projections.
		resolveProjections := func() {
			switch {
			case commonValid && legacyValid && s.common.shape != s.legacy.shape:
				retireLegacy()
				e.reason = "ambiguous_sources"
			case commonValid && legacyValid:
				// Agreeing projections both survive.
			default:
				if commonBad {
					retireCommon()
				}
				if legacyBad {
					retireLegacy()
				}
			}
		}

		switch {
		case s.durable.present && s.durable.valid:
			// Durable precedence: a healthy durable record is the effective
			// entry. Invalid shadowed projections still block every scan,
			// so only those sources retire; agreeing or not, valid shadows
			// stay (the merge ignores them when durable wins).
			if commonBad {
				retireCommon()
			}
			if legacyBad {
				retireLegacy()
			}
		case durableBad:
			e.deleteDurable = true
			setReason(s.durable.reason)
			resolveProjections()
		default:
			resolveProjections()
		}

		if s.legacyRegBad {
			e.legacyRegPath = s.legacyRegPath
			e.legacyRegStamp = s.legacyRegStamp
			if s.legacyRegUnmovable {
				e.unmovable = true
			}
			setReason(s.legacyRegReason)
		}
		if s.sessionSymlinkPath != "" {
			e.sessionSymlinkPath = s.sessionSymlinkPath
			e.sessionStamp = s.sessionStamp
			setReason("unsafe_symlink")
		}
		// session_index rows are display rows: retire one only when its own
		// registration clone is unusable, never merely because a record
		// source for the same id retired while a healthy source survives
		// (or while the index row itself is healthy).
		if s.index.present && !s.index.valid {
			e.deleteIndex = true
			setReason(s.index.reason)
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
func fetchHolderQuarantineRows(ctx context.Context, db *sql.DB, e *holderQuarantineEntry) error {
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
	if e.deleteIndex {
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
			if err == nil {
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
		// Refuse stale physical moves: every file this entry will move must
		// still be the exact file captured during collection. A file that
		// vanished was already moved by an interrupted prior run; a file
		// whose stamp changed is new evidence a rerun must reclassify.
		for _, sf := range []struct {
			path  string
			stamp holderQuarantineFileStamp
		}{
			{e.sessionSymlinkPath, e.sessionStamp},
			{e.legacyAgentPath, e.legacyAgentStamp},
			{e.legacyRegPath, e.legacyRegStamp},
		} {
			if sf.path == "" {
				continue
			}
			gone, err := verifyHolderQuarantineFileUnchanged(sf.path, sf.stamp)
			if err != nil {
				return fmt.Errorf("wsmeta: holder quarantine record %s: %w", e.id, err)
			}
			_ = gone // AddFile below tolerates an already-moved file.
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

// verifyHolderQuarantineFileUnchanged reports whether path still matches
// the stamp captured at scan time. gone=true means the file is already
// absent (an interrupted prior run moved it). Any other mismatch is an
// error: the file changed after collection and must not be moved stale.
func verifyHolderQuarantineFileUnchanged(path string, stamp holderQuarantineFileStamp) (bool, error) {
	if !stamp.captured {
		return false, nil
	}
	info, err := wsstate.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("file changed since quarantine scan: unreadable")
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, rerr := os.Readlink(path)
		if rerr != nil || target != stamp.linkTarget {
			return false, fmt.Errorf("file changed since quarantine scan")
		}
		return false, nil
	}
	if info.Size() != stamp.size || info.ModTime().UnixNano() != stamp.mtimeNano || info.Mode() != stamp.mode {
		return false, fmt.Errorf("file changed since quarantine scan")
	}
	if stamp.sha256 != "" {
		raw, rerr := readRegularFile(path)
		if rerr != nil {
			return false, fmt.Errorf("file changed since quarantine scan: unreadable")
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != stamp.sha256 {
			return false, fmt.Errorf("file changed since quarantine scan")
		}
	}
	return false, nil
}

// retireHolderQuarantineTx deletes only the exact preserved rows for one
// entry. Inside a BEGIN IMMEDIATE transaction it re-reads every affected
// table (durable, common base, deltas, cursors, session_index) and
// requires byte identity and count identity with the rows preserved into
// the batch before collection returned. Any difference — a row replaced
// with healthy new bytes, an extra delta/cursor/index row, a row that
// vanished — rolls the whole entry back and deletes nothing: the caller
// reruns collection so the new evidence is reclassified on its own
// merits instead of being lost under a stale delete.
func retireHolderQuarantineTx(ctx context.Context, db *sql.DB, e holderQuarantineEntry) error {
	conn, err := db.Conn(driverCtx(ctx))
	if err != nil {
		return fmt.Errorf("wsmeta: holder quarantine record %s retirement failed: %w", e.id, err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(driverCtx(ctx), `BEGIN IMMEDIATE`); err != nil {
		return fmt.Errorf("wsmeta: holder quarantine record %s retirement failed: %w", e.id, err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()
	fail := func(err error) error {
		return fmt.Errorf("wsmeta: holder quarantine record %s preserved rows changed before retirement: %w", e.id, err)
	}
	// Expected preserved payloads by table and key.
	expected := map[string]map[string][]byte{}
	for table, rows := range e.rowsByTable {
		m := make(map[string][]byte, len(rows))
		for _, r := range rows {
			m[r.Key] = r.Payload
		}
		expected[table] = m
	}
	checkTable := func(table string, current map[string][]byte) error {
		exp := expected[table]
		if len(current) != len(exp) {
			return fmt.Errorf("%s count preserved %d current %d", table, len(exp), len(current))
		}
		for key, payload := range exp {
			cur, ok := current[key]
			if !ok {
				return fmt.Errorf("%s row %s missing", table, key)
			}
			if !bytes.Equal(cur, payload) {
				return fmt.Errorf("%s row %s changed", table, key)
			}
		}
		return nil
	}
	if e.deleteDurable {
		current := map[string][]byte{}
		var raw []byte
		err := conn.QueryRowContext(driverCtx(ctx), `SELECT record_json FROM durable_agent_records WHERE reply_id = ?`, e.id).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fail(err)
		}
		if err == nil {
			current[e.id] = raw
		}
		if err := checkTable(holderQuarantineTableDurable, current); err != nil {
			return fail(err)
		}
	}
	if e.deleteCommon {
		current := map[string][]byte{}
		var raw []byte
		err := conn.QueryRowContext(driverCtx(ctx), `SELECT snapshot_json FROM agent_records WHERE reply_id = ?`, e.id).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fail(err)
		}
		if err == nil {
			current[e.id] = raw
		}
		if err := checkTable(holderQuarantineTableCommon, current); err != nil {
			return fail(err)
		}
		deltas := map[string][]byte{}
		drows, err := conn.QueryContext(driverCtx(ctx), `SELECT seq, patch_json FROM agent_record_deltas WHERE reply_id = ? ORDER BY seq`, e.id)
		if err != nil {
			return fail(err)
		}
		for drows.Next() {
			var seq int64
			var patch []byte
			if err := drows.Scan(&seq, &patch); err != nil {
				_ = drows.Close()
				return fail(err)
			}
			deltas[e.id+"/"+strconv.FormatInt(seq, 10)] = patch
		}
		if err := drows.Err(); err != nil {
			_ = drows.Close()
			return fail(err)
		}
		if err := drows.Close(); err != nil {
			return fail(err)
		}
		if err := checkTable(holderQuarantineTableDeltas, deltas); err != nil {
			return fail(err)
		}
		cursors := map[string][]byte{}
		crows, err := conn.QueryContext(driverCtx(ctx), `SELECT holder_id, holder_seq FROM agent_holder_cursors WHERE reply_id = ? ORDER BY holder_id`, e.id)
		if err != nil {
			return fail(err)
		}
		for crows.Next() {
			var holder string
			var seq int64
			if err := crows.Scan(&holder, &seq); err != nil {
				_ = crows.Close()
				return fail(err)
			}
			payload, _ := json.Marshal(holderQuarantineCursorPayload{HolderID: holder, HolderSeq: seq})
			cursors[e.id+"/"+holder] = payload
		}
		if err := crows.Err(); err != nil {
			_ = crows.Close()
			return fail(err)
		}
		if err := crows.Close(); err != nil {
			return fail(err)
		}
		if err := checkTable(holderQuarantineTableCursors, cursors); err != nil {
			return fail(err)
		}
	}
	if e.deleteIndex {
		var exists int
		if err := conn.QueryRowContext(driverCtx(ctx), `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'session_index')`).Scan(&exists); err != nil {
			return fail(err)
		}
		if exists != 0 {
			current := map[string][]byte{}
			var raw []byte
			err := conn.QueryRowContext(driverCtx(ctx), `SELECT registration_json FROM session_index WHERE reply_id = ?`, e.id).Scan(&raw)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fail(err)
			}
			if err == nil {
				current[e.id] = raw
			}
			if err := checkTable(holderQuarantineTableIndex, current); err != nil {
				return fail(err)
			}
		}
	}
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
		if _, err := conn.ExecContext(driverCtx(ctx), stmt, e.id); err != nil {
			return fmt.Errorf("wsmeta: holder quarantine record %s retirement failed: %w", e.id, err)
		}
	}
	if _, err := conn.ExecContext(driverCtx(ctx), `COMMIT`); err != nil {
		return fmt.Errorf("wsmeta: holder quarantine record %s retirement failed: %w", e.id, err)
	}
	committed = true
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
