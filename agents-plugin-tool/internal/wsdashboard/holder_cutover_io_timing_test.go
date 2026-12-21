//go:build timing

package wsdashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Timing lane (testing.md Category C): elapsed-time and I/O-count measurement
// only, never a correctness gate. Run with:
//
//	go test -tags timing -run '^$' -bench BenchmarkPreflightHolderCutoverRecordsCompleteSQLite -benchtime=1x -v ./internal/wsdashboard/
//
// The fixture is a real complete metadata.sqlite (full wsmeta schema,
// schema_version=1, import_state=complete, session_index_seeded=1) plus one
// sessions/<id>/registration.json per session. No sessions/*/agent.json files
// are written: with a complete import the SQLite agent_records are
// authoritative and VisitHolderRecords ignores frozen legacy files, so the
// benchmark exercises exactly the production authority mix.
//
// Session mix (fixed counts, so before/after runs are comparable):
//   - 6000 inactive historical sessions: cold-stopped agent records that
//     retain their typical plain holder id ("h-histNNNNNN", host_pid 0,
//     closed_at set, no open turn), an inert ended registration
//     (agent=true, hosted=false, host_pid=0, shared_holder_id="", ended_at
//     set), and a matching ended session_index row.
//   - 4 active/candidate loaded associations: stopped gs-shared-holder
//     leads (holder_id="gs-candNNNN", lead=true) whose registrations are
//     hosted + shared_holder_id + host_stopped/ended_at set. These are the
//     only baseline-valid associated registrations, so the old preflight
//     must return nil on this fixture.
//
// Seeding opens the database twice in total (wsmeta.Open once for the real
// schema, then one direct connection holding a single transaction for all
// rows) — never a DB open per row. Only preflightHolderCutoverRecords is
// timed; setup and counter snapshots stay outside the measurement. There are
// deliberately no scaling assertions here: the separate default-lane leaf
// owns O(active) registration-read, orphan, and fallback assertions, and this
// benchmark must keep running (and reporting counts) before and after the
// preflight rewrite. Registration reads are counted from wsstate.FileIOCounters
// site deltas: read_file operations attempted from this package
// (file_io_site:wsdashboard/...) while preflight runs. On the baseline that
// is scanHolderCutoverRegistrations reading every registration file twice;
// after the rewrite it counts the ReadRegistrationFresh reads, if any.
const (
	holderCutoverTimingHistorical = 6000
	holderCutoverTimingCandidates = 4
)

type holderCutoverTimingRow struct {
	id            string
	recordJSON    []byte
	registration  []byte
	endedAt       string
	updatedAtNano int64
	resumable     int
}

func seedHolderCutoverTimingFixture(tb testing.TB) string {
	tb.Helper()
	dir := tb.TempDir()
	root := "/repo"
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	backends := []string{"claude", "codex", "pi"}

	rows := make([]holderCutoverTimingRow, 0, holderCutoverTimingHistorical+holderCutoverTimingCandidates)
	addRow := func(id, holderID, backend string, lead bool, holderSeq int, closedAt string, reg Registration, ended time.Time, resumable int) {
		record, err := json.Marshal(map[string]any{
			"schema_version": 1,
			"reply_id":       id,
			"ws_session_key": "key-" + id,
			"root":           root,
			"backend":        backend,
			"holder_id":      holderID,
			"holder_seq":     holderSeq,
			"lead":           lead,
			"turn_open":      false,
			"host_pid":       0,
			"closed_at":      closedAt,
			"handed_off_at":  "",
			"durable_turn":   nil,
			"durable_steers": []any{},
			"unknown_member": "kept",
		})
		if err != nil {
			tb.Fatalf("marshal record %s: %v", id, err)
		}
		regJSON, err := json.Marshal(reg)
		if err != nil {
			tb.Fatalf("marshal registration %s: %v", id, err)
		}
		sessionDir := filepath.Join(dir, sessionsDirName, id)
		if err := os.MkdirAll(sessionDir, 0o700); err != nil {
			tb.Fatalf("create session dir %s: %v", id, err)
		}
		if err := os.WriteFile(filepath.Join(sessionDir, registrationFileName), regJSON, 0o600); err != nil {
			tb.Fatalf("write registration %s: %v", id, err)
		}
		rows = append(rows, holderCutoverTimingRow{
			id:            id,
			recordJSON:    record,
			registration:  regJSON,
			endedAt:       reg.EndedAt,
			updatedAtNano: ended.UnixNano(),
			resumable:     resumable,
		})
	}

	for i := 1; i <= holderCutoverTimingHistorical; i++ {
		id := fmt.Sprintf("hist%06d", i)
		backend := backends[i%len(backends)]
		ended := base.Add(time.Duration(i) * time.Second)
		endedAt := ended.Format(time.RFC3339)
		reg := Registration{
			SchemaVersion: 1,
			ReplyID:       id,
			Project:       root,
			Harness:       backend,
			RegisteredAt:  ended.Add(-24 * time.Hour).Format(time.RFC3339),
			EndedAt:       endedAt,
			Agent:         true,
		}
		addRow(id, "h-"+id, backend, false, i, endedAt, reg, ended, 1)
	}
	for i := 1; i <= holderCutoverTimingCandidates; i++ {
		id := fmt.Sprintf("cand%04d", i)
		stoppedAt := base.Add(time.Duration(holderCutoverTimingHistorical+i) * time.Second)
		ended := stoppedAt.Add(time.Second)
		reg := Registration{
			SchemaVersion:  1,
			ReplyID:        id,
			Project:        root,
			Harness:        "claude",
			RegisteredAt:   stoppedAt.Add(-24 * time.Hour).Format(time.RFC3339),
			EndedAt:        ended.Format(time.RFC3339),
			Agent:          true,
			Hosted:         true,
			SharedHolderID: "gs-" + id,
			HostStopped:    true,
			HostStoppedAt:  stoppedAt.Format(time.RFC3339),
		}
		addRow(id, "gs-"+id, "claude", true, 1, "", reg, ended, 0)
	}

	// Real complete store: wsmeta.Open applies the full production schema
	// (including schema_version=1) exactly once.
	store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		tb.Fatalf("open metadata store for fixture schema: %v", err)
	}
	if err := store.Close(); err != nil {
		tb.Fatalf("close metadata store after schema seed: %v", err)
	}

	// One direct connection, one transaction for every row.
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, wsmeta.DBName)))
	if err != nil {
		tb.Fatalf("open fixture database: %v", err)
	}
	db.SetMaxOpenConns(1)
	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		tb.Fatalf("begin fixture transaction: %v", err)
	}
	metaStmt, err := tx.Prepare(`INSERT INTO meta(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`)
	if err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		tb.Fatalf("prepare meta insert: %v", err)
	}
	for k, v := range map[string]string{
		"import_state":         "complete",
		"import_attempt":       "1",
		"session_index_seeded": "1",
	} {
		if _, err := metaStmt.Exec(k, v); err != nil {
			_ = metaStmt.Close()
			_ = tx.Rollback()
			_ = db.Close()
			tb.Fatalf("seed meta %s: %v", k, err)
		}
	}
	if err := metaStmt.Close(); err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		tb.Fatalf("close meta insert: %v", err)
	}
	recordStmt, err := tx.Prepare(`INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta)
		VALUES(?, ?, ?, 1)`)
	if err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		tb.Fatalf("prepare agent_records insert: %v", err)
	}
	indexStmt, err := tx.Prepare(`INSERT INTO session_index(
		reply_id, registration_json, hidden, ended_at, updated_at, has_board,
		count_policy, open_ask_ids, resumable, fingerprint, non_live_fingerprint,
		live_stores_json, snapshot_updated_at, snapshot_stale_at, cached_live,
		cached_snapshot_stale, dir_mode, dir_size, dir_mtime_ns, dir_identity)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = recordStmt.Close()
		_ = tx.Rollback()
		_ = db.Close()
		tb.Fatalf("prepare session_index insert: %v", err)
	}
	for _, row := range rows {
		if _, err := recordStmt.Exec(row.id, "gen1", row.recordJSON); err != nil {
			_ = recordStmt.Close()
			_ = indexStmt.Close()
			_ = tx.Rollback()
			_ = db.Close()
			tb.Fatalf("seed agent_record %s: %v", row.id, err)
		}
		if _, err := indexStmt.Exec(row.id, row.registration, 0, row.endedAt, row.updatedAtNano,
			0, 0, "", row.resumable, "", "", nil, 0, 0, 0, 0, 0, 0, 0, ""); err != nil {
			_ = recordStmt.Close()
			_ = indexStmt.Close()
			_ = tx.Rollback()
			_ = db.Close()
			tb.Fatalf("seed session_index %s: %v", row.id, err)
		}
	}
	if err := recordStmt.Close(); err != nil {
		_ = indexStmt.Close()
		_ = tx.Rollback()
		_ = db.Close()
		tb.Fatalf("close agent_records insert: %v", err)
	}
	if err := indexStmt.Close(); err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		tb.Fatalf("close session_index insert: %v", err)
	}
	var recordCount, indexCount int
	if err := tx.QueryRow(`SELECT (SELECT COUNT(*) FROM agent_records), (SELECT COUNT(*) FROM session_index)`).Scan(&recordCount, &indexCount); err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		tb.Fatalf("count seeded rows: %v", err)
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		tb.Fatalf("commit fixture transaction: %v", err)
	}
	if err := db.Close(); err != nil {
		tb.Fatalf("close fixture database: %v", err)
	}
	want := holderCutoverTimingHistorical + holderCutoverTimingCandidates
	if recordCount != want || indexCount != want {
		tb.Fatalf("seeded rows agent_records=%d session_index=%d, want %d each", recordCount, indexCount, want)
	}
	sqliteBytes := int64(-1)
	if info, err := os.Stat(filepath.Join(dir, wsmeta.DBName)); err == nil {
		sqliteBytes = info.Size()
	}
	tb.Logf("fixture historical=%d candidates=%d total_sessions=%d agent_records=%d session_index=%d registrations=%d import_state=complete session_index_seeded=1 sqlite_bytes=%d",
		holderCutoverTimingHistorical, holderCutoverTimingCandidates, want, recordCount, indexCount, want, sqliteBytes)
	return dir
}

// holderCutoverTimingRegistrationReads counts read_file attempts from this
// package between two FileIOCounters snapshots.
func holderCutoverTimingRegistrationReads(before, after map[string]int64) int64 {
	var reads int64
	for site, count := range after {
		if strings.HasPrefix(site, "file_io_site:wsdashboard/") && strings.HasSuffix(site, ":read_file") {
			reads += count - before[site]
		}
	}
	return reads
}

func BenchmarkPreflightHolderCutoverRecordsCompleteSQLite(b *testing.B) {
	dir := seedHolderCutoverTimingFixture(b)
	ctx := context.Background()

	var elapsedNs, registrationReads, totalOps int64
	var byOp = map[string]int64{}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		before := wsstate.FileIOCounters()
		start := time.Now()
		err := preflightHolderCutoverRecords(ctx, dir)
		elapsedNs += time.Since(start).Nanoseconds()
		after := wsstate.FileIOCounters()
		if err != nil {
			b.Fatalf("preflight on seeded complete fixture: %v", err)
		}
		registrationReads += holderCutoverTimingRegistrationReads(before, after)
		totalOps += after["file_io_total"] - before["file_io_total"]
		for key, count := range after {
			if strings.HasPrefix(key, "file_io_") && !strings.HasPrefix(key, "file_io_site:") && key != "file_io_total" {
				byOp[key] += count - before[key]
			}
		}
	}
	n := float64(b.N)
	b.ReportMetric(float64(elapsedNs)/n, "action-ns/op")
	b.ReportMetric(float64(registrationReads)/n, "reg-reads/op")
	b.ReportMetric(float64(totalOps)/n, "file-ops/op")
	for _, op := range []string{"file_io_lstat", "file_io_stat", "file_io_read_file", "file_io_read_dir", "file_io_open", "file_io_open_file"} {
		if byOp[op] != 0 {
			b.ReportMetric(float64(byOp[op])/n, op+"-ops/op")
		}
	}
	opNames := make([]string, 0, len(byOp))
	for op := range byOp {
		opNames = append(opNames, op)
	}
	sort.Strings(opNames)
	parts := make([]string, 0, len(opNames))
	for _, op := range opNames {
		parts = append(parts, fmt.Sprintf("%s=%d", op, byOp[op]))
	}
	b.Logf("preflight iterations=%d elapsed_ns_total=%d elapsed_per_op=%s registration_reads_total=%d file_ops_total=%d by_type[%s]",
		b.N, elapsedNs, (time.Duration(elapsedNs) / time.Duration(b.N)).String(), registrationReads, totalOps, strings.Join(parts, " "))
}
