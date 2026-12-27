package wsdashboard

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func holderCutoverPlanRegReads(before, after map[string]int64) int64 {
	var reads int64
	for site, count := range after {
		if strings.HasPrefix(site, "file_io_site:wsdashboard/") && strings.HasSuffix(site, ":read_file") {
			reads += count - before[site]
		}
	}
	return reads
}

func holderCutoverPlanReadDirDelta(before, after map[string]int64) int64 {
	return after["file_io_read_dir"] - before["file_io_read_dir"]
}

func holderCutoverPlanReadRegMap(t *testing.T, dir, id string) (map[string]any, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, sessionsDirName, id, registrationFileName))
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded, string(raw)
}

func TestHolderCutoverRecordsPlanConsentClassification(t *testing.T) {
	ctx := context.Background()
	ended := "2026-12-01T00:00:01Z"

	t.Run("durable-candidate-agent-only-no-repair", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverWriteSession(t, dir, "alpha",
			holderCutoverRecordJSON(t, "alpha", map[string]any{
				"holder_id": "h-alpha", "durable_turn": map[string]any{"turn": 1},
			}),
			holderCutoverRegJSON(t, "alpha", map[string]any{"ended_at": ended}))
		before := holderCutoverSnapshot(t, dir)
		err := preflightHolderCutoverRecords(ctx, dir)
		if !errors.Is(err, ErrCutoverHoldersActive) || !strings.Contains(err.Error(), "unresolved turn state") {
			t.Fatalf("strict = %v, want holders-active turn refusal", err)
		}
		plan, err := planHolderCutoverRecords(ctx, dir, true)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(plan.agentIDs, []string{"alpha"}) || len(plan.repairs) != 0 {
			t.Fatalf("plan = %+v, want agent alpha with no registration repair", plan)
		}
		if after := holderCutoverSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("planning wrote to tree:\nbefore %v\nafter  %v", before, after)
		}
		var log bytes.Buffer
		if err := plan.reconcileRegistrations(dir, &log); err != nil {
			t.Fatal(err)
		}
		if log.Len() != 0 {
			t.Fatalf("no-repair reconcile logged %q", log.String())
		}
		if after := holderCutoverSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("no-repair reconcile changed tree")
		}
	})

	t.Run("bindingless-shared-cleared-and-stopped", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverWriteSession(t, dir, "alpha",
			holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": ""}),
			holderCutoverRegJSON(t, "alpha", map[string]any{
				"hosted": true, "shared_holder_id": "gs-other", "mystery_member": "do-not-log-me",
			}))
		plan, err := planHolderCutoverRecords(ctx, dir, true)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(plan.agentIDs, []string{"alpha"}) || len(plan.repairs) != 1 {
			t.Fatalf("plan = %+v, want bindingless agent + repair", plan)
		}
		recordBefore, _ := os.ReadFile(filepath.Join(dir, sessionsDirName, "alpha", "agent.json"))
		var log bytes.Buffer
		if err := plan.reconcileRegistrations(dir, &log); err != nil {
			t.Fatal(err)
		}
		reg, _ := holderCutoverPlanReadRegMap(t, dir, "alpha")
		if _, present := reg["shared_holder_id"]; present {
			t.Fatalf("shared_holder_id = %v, want cleared for bindingless record", reg["shared_holder_id"])
		}
		if reg["host_stopped"] != true || reg["mystery_member"] != "do-not-log-me" {
			t.Fatalf("repaired reg = %v", reg)
		}
		if at, _ := reg["host_stopped_at"].(string); at == "" {
			t.Fatalf("host_stopped_at missing: %v", reg)
		} else if _, err := time.Parse(time.RFC3339, at); err != nil {
			t.Fatalf("host_stopped_at %q unparseable: %v", at, err)
		}
		recordAfter, _ := os.ReadFile(filepath.Join(dir, sessionsDirName, "alpha", "agent.json"))
		if !bytes.Equal(recordBefore, recordAfter) {
			t.Fatalf("reconcile touched agent record:\nbefore %s\nafter  %s", recordBefore, recordAfter)
		}
		if strings.Contains(log.String(), "do-not-log-me") || strings.Contains(log.String(), "key-alpha") {
			t.Fatalf("audit log leaked contents: %q", log.String())
		}
		if !strings.Contains(log.String(), "reply_id=alpha") || !strings.Contains(log.String(), "shared_holder_conflict") {
			t.Fatalf("audit log = %q", log.String())
		}
	})

	t.Run("shared-mismatch-repaired-to-record-and-idempotent", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverWriteSession(t, dir, "alpha",
			holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "gs-alpha", "lead": true}),
			holderCutoverRegJSON(t, "alpha", map[string]any{
				"hosted": true, "shared_holder_id": "gs-other", "host_pid": 77,
				"ended_at": "not-a-time", "mystery_member": "kept-value", "project": "/repo",
			}))
		plan, err := planHolderCutoverRecords(ctx, dir, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.repairs) != 1 {
			t.Fatalf("plan repairs = %+v", plan.repairs)
		}
		var log bytes.Buffer
		if err := plan.reconcileRegistrations(dir, &log); err != nil {
			t.Fatal(err)
		}
		reg, rawAfterFirst := holderCutoverPlanReadRegMap(t, dir, "alpha")
		if reg["shared_holder_id"] != "gs-alpha" {
			t.Fatalf("shared_holder_id = %v, want repaired gs-alpha", reg["shared_holder_id"])
		}
		if reg["host_pid"] != float64(0) || reg["host_stopped"] != true {
			t.Fatalf("repaired reg = %v", reg)
		}
		if _, present := reg["ended_at"]; present {
			t.Fatalf("invalid ended_at kept: %v", reg)
		}
		if reg["mystery_member"] != "kept-value" || reg["project"] != "/repo" {
			t.Fatalf("unknown/history members lost: %v", reg)
		}
		for _, want := range []string{"stale_host_pid", "shared_holder_conflict", "invalid_registration_timestamp", "clear_host_pid", "repair_shared_holder_id", "mark_host_stopped"} {
			if !strings.Contains(log.String(), want) {
				t.Fatalf("audit log missing %q: %q", want, log.String())
			}
		}
		if strings.Contains(log.String(), "kept-value") || strings.Contains(log.String(), "key-alpha") {
			t.Fatalf("audit log leaked contents: %q", log.String())
		}
		var second bytes.Buffer
		if err := plan.reconcileRegistrations(dir, &second); err != nil {
			t.Fatal(err)
		}
		_, rawAfterSecond := holderCutoverPlanReadRegMap(t, dir, "alpha")
		if rawAfterFirst != rawAfterSecond {
			t.Fatalf("second reconcile rewrote registration:\nfirst  %s\nsecond %s", rawAfterFirst, rawAfterSecond)
		}
		if !strings.Contains(second.String(), "already_reconciled") {
			t.Fatalf("second audit = %q, want already_reconciled", second.String())
		}
	})

	t.Run("missing-registration-audited-not-created", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverWriteSession(t, dir, "alpha",
			holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"}), "")
		plan, err := planHolderCutoverRecords(ctx, dir, true)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(plan.agentIDs, []string{"alpha"}) || len(plan.repairs) != 1 {
			t.Fatalf("plan = %+v", plan)
		}
		var log bytes.Buffer
		if err := plan.reconcileRegistrations(dir, &log); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, sessionsDirName, "alpha", registrationFileName)); !os.IsNotExist(err) {
			t.Fatalf("reconcile created registration: %v", err)
		}
		if !strings.Contains(log.String(), "missing_registration") || !strings.Contains(log.String(), "registration_missing") {
			t.Fatalf("audit = %q", log.String())
		}
	})

	t.Run("settled-historical-excluded", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverWriteSession(t, dir, "alpha",
			holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "closed_at": ended}),
			holderCutoverRegJSON(t, "alpha", map[string]any{"ended_at": ended}))
		plan, err := planHolderCutoverRecords(ctx, dir, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.agentIDs) != 0 || len(plan.repairs) != 0 {
			t.Fatalf("settled plan = %+v, want empty", plan)
		}
		if err := preflightHolderCutoverRecords(ctx, dir); err != nil {
			t.Fatalf("settled strict = %v", err)
		}
	})

	t.Run("corrupt-invalid-record-timestamp-stays-unresolved", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverWriteSession(t, dir, "alpha",
			holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "closed_at": "yesterday"}),
			holderCutoverRegJSON(t, "alpha", map[string]any{"ended_at": ended}))
		for _, consent := range []bool{false, true} {
			_, err := planHolderCutoverRecords(ctx, dir, consent)
			if !errors.Is(err, errHolderCutoverCorrupt) || errors.Is(err, ErrCutoverHoldersActive) ||
				!strings.Contains(err.Error(), "invalid record timestamp") {
				t.Fatalf("consent=%v err = %v, want corrupt unresolved timestamp refusal", consent, err)
			}
		}
	})

	t.Run("corrupt-malformed-registration-stays-unresolved", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverWriteSession(t, dir, "alpha",
			holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"}), "{bad")
		_, err := planHolderCutoverRecords(ctx, dir, true)
		if !errors.Is(err, errHolderCutoverCorrupt) || errors.Is(err, ErrCutoverHoldersActive) ||
			!strings.Contains(err.Error(), "malformed") {
			t.Fatalf("err = %v, want corrupt malformed refusal", err)
		}
	})
}

func seedHolderCutoverPlanComplete(t *testing.T, seeded bool) string {
	t.Helper()
	dir := t.TempDir()
	ended := "2026-12-01T00:00:01Z"
	type row struct{ id, record, reg string }
	var rows []row
	add := func(id, record, reg string) {
		holderCutoverWriteSession(t, dir, id, "", reg)
		rows = append(rows, row{id, record, reg})
	}
	for i := 1; i <= 5000; i++ {
		id := fmt.Sprintf("hist%05d", i)
		add(id,
			holderCutoverRecordJSON(t, id, map[string]any{"holder_id": "h-" + id, "closed_at": ended}),
			holderCutoverRegJSON(t, id, map[string]any{"ended_at": ended}))
	}
	add("candhost",
		holderCutoverRecordJSON(t, "candhost", map[string]any{"holder_id": "gs-candhost", "lead": true}),
		holderCutoverRegJSON(t, "candhost", map[string]any{
			"hosted": true, "agent": false, "shared_holder_id": "gs-candhost", "host_pid": 4242,
		}))
	add("canddurable",
		holderCutoverRecordJSON(t, "canddurable", map[string]any{
			"holder_id": "h-canddurable", "durable_turn": map[string]any{"turn": 1},
		}),
		holderCutoverRegJSON(t, "canddurable", map[string]any{"ended_at": ended}))
	add("candturn",
		holderCutoverRecordJSON(t, "candturn", map[string]any{"holder_id": "", "turn_open": true}),
		holderCutoverRegJSON(t, "candturn", nil))
	// Orphan display registration: disk only, no agent record, no index row.
	holderCutoverWriteSession(t, dir, "orphan1", "", holderCutoverRegJSON(t, "orphan1", map[string]any{
		"hosted": true, "agent": false, "host_pid": 999, "shared_holder_id": "gs-orphan1",
	}))

	store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, wsmeta.DBName)))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	seededValue := "0"
	if seeded {
		seededValue = "1"
	}
	for k, v := range map[string]string{
		"import_state": "complete", "import_attempt": "1", "session_index_seeded": seededValue,
	} {
		if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			_ = tx.Rollback()
			_ = db.Close()
			t.Fatal(err)
		}
	}
	recordStmt, err := tx.Prepare(`INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta) VALUES(?, 'gen1', ?, 1)`)
	if err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		t.Fatal(err)
	}
	var indexStmt *sql.Stmt
	if seeded {
		indexStmt, err = tx.Prepare(`INSERT INTO session_index(reply_id, registration_json, ended_at, updated_at) VALUES(?, ?, '', 0)`)
		if err != nil {
			_ = recordStmt.Close()
			_ = tx.Rollback()
			_ = db.Close()
			t.Fatal(err)
		}
	}
	for _, r := range rows {
		if _, err := recordStmt.Exec(r.id, r.record); err != nil {
			_ = recordStmt.Close()
			_ = tx.Rollback()
			_ = db.Close()
			t.Fatal(err)
		}
		if indexStmt != nil {
			if _, err := indexStmt.Exec(r.id, r.reg); err != nil {
				_ = recordStmt.Close()
				_ = indexStmt.Close()
				_ = tx.Rollback()
				_ = db.Close()
				t.Fatal(err)
			}
		}
	}
	if err := recordStmt.Close(); err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		t.Fatal(err)
	}
	if indexStmt != nil {
		if err := indexStmt.Close(); err != nil {
			_ = tx.Rollback()
			_ = db.Close()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestHolderCutoverRecordsPlanCompleteSQLite5000(t *testing.T) {
	for _, seeded := range []bool{true, false} {
		name := "seeded-index"
		if !seeded {
			name = "unseeded-index"
		}
		t.Run(name, func(t *testing.T) {
			dir := seedHolderCutoverPlanComplete(t, seeded)
			ctx := context.Background()

			before := wsstate.FileIOCounters()
			plan, err := planHolderCutoverRecords(ctx, dir, true)
			after := wsstate.FileIOCounters()
			if err != nil {
				t.Fatal(err)
			}
			if got := holderCutoverPlanRegReads(before, after); got != 3 {
				t.Fatalf("registration fresh reads = %d, want exactly the 3 candidates (seeded=%v)", got, seeded)
			}
			if got := holderCutoverPlanReadDirDelta(before, after); got != 0 {
				t.Fatalf("sessions ReadDir delta = %d, want 0 (no orphan census)", got)
			}
			wantAgents := []string{"canddurable", "candhost", "candturn"}
			if !reflect.DeepEqual(plan.agentIDs, wantAgents) {
				t.Fatalf("agentIDs = %v, want %v (orphan and 5000 historical excluded)", plan.agentIDs, wantAgents)
			}
			var repairIDs []string
			for _, rep := range plan.repairs {
				repairIDs = append(repairIDs, rep.id)
			}
			if !reflect.DeepEqual(repairIDs, []string{"candhost", "candturn"}) {
				t.Fatalf("repair ids = %v, want [candhost candturn]", repairIDs)
			}

			err = preflightHolderCutoverRecords(ctx, dir)
			if !errors.Is(err, ErrCutoverHoldersActive) {
				t.Fatalf("strict = %v, want holders-active for recoverable candidates", err)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite-wal")); statErr == nil {
				t.Fatalf("plan/preflight left a WAL sidecar")
			}
		})
	}
}

func TestHolderCutoverRecordsPlanFallbackSinglePass(t *testing.T) {
	ctx := context.Background()
	ended := "2026-12-01T00:00:01Z"

	t.Run("absent-sqlite", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverWriteSession(t, dir, "alpha",
			holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"}),
			holderCutoverRegJSON(t, "alpha", map[string]any{
				"host_pid": 77, "ended_at": ended, "mystery_member": "do-not-log-me",
			}))
		holderCutoverWriteSession(t, dir, "beta", "", holderCutoverRegJSON(t, "beta", map[string]any{
			"hosted": true, "agent": false, "host_pid": 5,
		}))
		holderCutoverWriteSession(t, dir, "delta",
			holderCutoverRecordJSON(t, "delta", map[string]any{"holder_id": "h-delta"}), "")
		holderCutoverWriteSession(t, dir, "gamma",
			holderCutoverRecordJSON(t, "gamma", map[string]any{"holder_id": "h-gamma", "closed_at": ended}), "")
		holderCutoverWriteSession(t, dir, "sleeping",
			holderCutoverRecordJSON(t, "sleeping", map[string]any{"holder_id": ""}),
			holderCutoverRegJSON(t, "sleeping", nil))

		beforeTree := holderCutoverSnapshot(t, dir)
		beforeCounters := wsstate.FileIOCounters()
		plan, err := planHolderCutoverRecords(ctx, dir, true)
		afterCounters := wsstate.FileIOCounters()
		if err != nil {
			t.Fatal(err)
		}
		if got := holderCutoverPlanReadDirDelta(beforeCounters, afterCounters); got != 1 {
			t.Fatalf("sessions ReadDir delta = %d, want exactly 1 traversal", got)
		}
		if got := holderCutoverPlanRegReads(beforeCounters, afterCounters); got != 0 {
			t.Fatalf("fallback fresh registration reads = %d, want 0 (single traversal)", got)
		}
		if !reflect.DeepEqual(plan.agentIDs, []string{"alpha", "beta", "delta"}) {
			t.Fatalf("agentIDs = %v, want [alpha beta delta]", plan.agentIDs)
		}
		if after := holderCutoverSnapshot(t, dir); !reflect.DeepEqual(beforeTree, after) {
			t.Fatalf("fallback plan wrote to tree:\nbefore %v\nafter  %v", beforeTree, after)
		}
		if _, err := os.Stat(filepath.Join(dir, "metadata.sqlite")); !os.IsNotExist(err) {
			t.Fatalf("fallback plan created metadata database: %v", err)
		}

		recordBefore, _ := os.ReadFile(filepath.Join(dir, sessionsDirName, "alpha", "agent.json"))
		var log bytes.Buffer
		if err := plan.reconcileRegistrations(dir, &log); err != nil {
			t.Fatal(err)
		}
		alphaReg, alphaRaw := holderCutoverPlanReadRegMap(t, dir, "alpha")
		if alphaReg["host_pid"] != float64(0) || alphaReg["mystery_member"] != "do-not-log-me" || alphaReg["ended_at"] != ended {
			t.Fatalf("alpha repaired reg = %v", alphaReg)
		}
		betaReg, _ := holderCutoverPlanReadRegMap(t, dir, "beta")
		if betaReg["host_pid"] != float64(0) || betaReg["host_stopped"] != true {
			t.Fatalf("beta repaired reg = %v", betaReg)
		}
		if _, err := os.Stat(filepath.Join(dir, sessionsDirName, "delta", registrationFileName)); !os.IsNotExist(err) {
			t.Fatalf("delta registration created: %v", err)
		}
		recordAfter, _ := os.ReadFile(filepath.Join(dir, sessionsDirName, "alpha", "agent.json"))
		if !bytes.Equal(recordBefore, recordAfter) {
			t.Fatal("reconcile changed preserved agent record")
		}
		if strings.Contains(log.String(), "do-not-log-me") || strings.Contains(log.String(), "key-alpha") {
			t.Fatalf("audit leaked contents: %q", log.String())
		}
		var second bytes.Buffer
		if err := plan.reconcileRegistrations(dir, &second); err != nil {
			t.Fatal(err)
		}
		_, alphaRawSecond := holderCutoverPlanReadRegMap(t, dir, "alpha")
		if alphaRaw != alphaRawSecond {
			t.Fatal("second fallback reconcile rewrote alpha registration")
		}
	})

	t.Run("incomplete-import", func(t *testing.T) {
		dir := t.TempDir()
		store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		dbrecRaw := holderCutoverRecordJSON(t, "dbrec", map[string]any{"holder_id": "h-dbrec"})
		db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, wsmeta.DBName)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE meta SET value = 'staging' WHERE key = 'import_state'`); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta) VALUES('dbrec', 'gen1', ?, 1)`, dbrecRaw); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		holderCutoverWriteSession(t, dir, "dbrec", dbrecRaw, holderCutoverRegJSON(t, "dbrec", map[string]any{"host_pid": 8}))
		holderCutoverWriteSession(t, dir, "beta", "", holderCutoverRegJSON(t, "beta", map[string]any{
			"hosted": true, "agent": false, "host_pid": 5,
		}))

		beforeCounters := wsstate.FileIOCounters()
		plan, err := planHolderCutoverRecords(ctx, dir, true)
		afterCounters := wsstate.FileIOCounters()
		if err != nil {
			t.Fatal(err)
		}
		if got := holderCutoverPlanReadDirDelta(beforeCounters, afterCounters); got != 1 {
			t.Fatalf("incomplete sessions ReadDir delta = %d, want exactly 1 traversal", got)
		}
		if !reflect.DeepEqual(plan.agentIDs, []string{"beta", "dbrec"}) {
			t.Fatalf("agentIDs = %v, want [beta dbrec]", plan.agentIDs)
		}
	})
}

type holderCutoverPlanCompleteRow struct{ id, record, reg string }

// seedHolderCutoverPlanCompleteRows builds a minimal complete-import
// metadata.sqlite (import_state=complete, seeded index) holding exactly the
// given agent_records/session_index rows. Disk registrations are the
// caller's to write (or replace with symlinks) afterwards.
func seedHolderCutoverPlanCompleteRows(t *testing.T, rows []holderCutoverPlanCompleteRow) string {
	t.Helper()
	dir := t.TempDir()
	store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, wsmeta.DBName)))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"import_state": "complete", "import_attempt": "1", "session_index_seeded": "1",
	} {
		if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			_ = tx.Rollback()
			_ = db.Close()
			t.Fatal(err)
		}
	}
	for _, r := range rows {
		if _, err := tx.Exec(`INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta) VALUES(?, 'gen1', ?, 1)`, r.id, r.record); err != nil {
			_ = tx.Rollback()
			_ = db.Close()
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO session_index(reply_id, registration_json, ended_at, updated_at) VALUES(?, ?, '', 0)`, r.id, r.reg); err != nil {
			_ = tx.Rollback()
			_ = db.Close()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}

func holderCutoverPlanDirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func holderCutoverPlanRequireCorrupt(t *testing.T, err error, secret string) {
	t.Helper()
	if !errors.Is(err, errHolderCutoverCorrupt) || errors.Is(err, ErrCutoverHoldersActive) {
		t.Fatalf("err = %v, want corrupt (not holders-active) refusal", err)
	}
	if secret != "" && strings.Contains(err.Error(), secret) {
		t.Fatalf("err exposed registration contents: %q", err.Error())
	}
}

// TestHolderCutoverPlanCompleteSymlinkAncestors covers the complete-index
// point-read regression: a symlink at sessions/, the session directory, or
// registration.json itself must refuse as corrupt before any fresh read
// follows it, and the outside target must never be mutated.
func TestHolderCutoverPlanCompleteSymlinkAncestors(t *testing.T) {
	ctx := context.Background()
	const secret = "OUTSIDE-SECRET-MARKER"
	record := holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"})
	indexReg := holderCutoverRegJSON(t, "alpha", map[string]any{"host_pid": 77})
	outsideReg := holderCutoverRegJSON(t, "alpha", map[string]any{
		"host_pid": 77, "capability_marker": secret,
	})

	seed := func(t *testing.T) string {
		return seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
			{id: "alpha", record: record, reg: indexReg},
		})
	}

	t.Run("sessions-symlink", func(t *testing.T) {
		dir := seed(t)
		outside := t.TempDir()
		outsideRegPath := filepath.Join(outside, "alpha", registrationFileName)
		holderCutoverWriteFile(t, outsideRegPath, outsideReg)
		before, err := os.ReadFile(outsideRegPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(dir, sessionsDirName)); err != nil {
			t.Fatal(err)
		}
		holderCutoverSymlink(t, outside, filepath.Join(dir, sessionsDirName))
		for _, consent := range []bool{true, false} {
			_, err := planHolderCutoverRecords(ctx, dir, consent)
			holderCutoverPlanRequireCorrupt(t, err, secret)
		}
		after, err := os.ReadFile(outsideRegPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("outside registration mutated through sessions symlink:\nbefore %s\nafter  %s", before, after)
		}
		if names := holderCutoverPlanDirNames(t, filepath.Join(outside, "alpha")); !reflect.DeepEqual(names, []string{registrationFileName}) {
			t.Fatalf("outside session dir entries = %v, want unchanged", names)
		}
	})

	t.Run("session-symlink", func(t *testing.T) {
		dir := seed(t)
		outsideAlpha := t.TempDir()
		outsideRegPath := filepath.Join(outsideAlpha, registrationFileName)
		holderCutoverWriteFile(t, outsideRegPath, outsideReg)
		before, err := os.ReadFile(outsideRegPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, sessionsDirName), 0o755); err != nil {
			t.Fatal(err)
		}
		holderCutoverSymlink(t, outsideAlpha, filepath.Join(dir, sessionsDirName, "alpha"))
		for _, consent := range []bool{true, false} {
			_, err := planHolderCutoverRecords(ctx, dir, consent)
			holderCutoverPlanRequireCorrupt(t, err, secret)
		}
		after, err := os.ReadFile(outsideRegPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("outside registration mutated through session symlink:\nbefore %s\nafter  %s", before, after)
		}
		if names := holderCutoverPlanDirNames(t, outsideAlpha); !reflect.DeepEqual(names, []string{registrationFileName}) {
			t.Fatalf("outside session dir entries = %v, want unchanged (no temp files)", names)
		}
	})

	t.Run("registration-symlink", func(t *testing.T) {
		dir := seed(t)
		outside := t.TempDir()
		outsideRegPath := filepath.Join(outside, registrationFileName)
		holderCutoverWriteFile(t, outsideRegPath, outsideReg)
		before, err := os.ReadFile(outsideRegPath)
		if err != nil {
			t.Fatal(err)
		}
		sessionDir := filepath.Join(dir, sessionsDirName, "alpha")
		if err := os.MkdirAll(sessionDir, 0o755); err != nil {
			t.Fatal(err)
		}
		holderCutoverSymlink(t, outsideRegPath, filepath.Join(sessionDir, registrationFileName))
		_, err = planHolderCutoverRecords(ctx, dir, true)
		holderCutoverPlanRequireCorrupt(t, err, secret)
		after, err := os.ReadFile(outsideRegPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("outside registration mutated through registration symlink:\nbefore %s\nafter  %s", before, after)
		}
		if names := holderCutoverPlanDirNames(t, outside); !reflect.DeepEqual(names, []string{registrationFileName}) {
			t.Fatalf("outside dir entries = %v, want unchanged", names)
		}
	})
}

// TestHolderCutoverPlanSwapAfterPlanRefusesOutsideMutation proves the
// post-floor repair re-verifies the point path it captured at planning/read
// time: swapping any component for a symlink after the plan succeeds must
// refuse corrupt and leave the outside target byte-identical.
func TestHolderCutoverPlanSwapAfterPlanRefusesOutsideMutation(t *testing.T) {
	ctx := context.Background()
	const secret = "OUTSIDE-SECRET-MARKER"
	ended := "2026-12-01T00:00:01Z"
	record := holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"})
	indexReg := holderCutoverRegJSON(t, "alpha", map[string]any{"host_pid": 77})
	outsideReg := holderCutoverRegJSON(t, "alpha", map[string]any{
		"host_pid": 77, "capability_marker": secret,
	})

	seedPlanned := func(t *testing.T) (string, holderRecordPlan) {
		t.Helper()
		dir := seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
			{id: "alpha", record: record, reg: indexReg},
		})
		holderCutoverWriteSession(t, dir, "alpha", record,
			holderCutoverRegJSON(t, "alpha", map[string]any{"host_pid": 77, "mystery_member": "kept-value"}))
		plan, err := planHolderCutoverRecords(ctx, dir, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.repairs) != 1 || plan.repairs[0].id != "alpha" {
			t.Fatalf("plan repairs = %+v, want [alpha]", plan.repairs)
		}
		return dir, plan
	}

	requireOutsideUnchanged := func(t *testing.T, path string, before []byte, dir string) {
		t.Helper()
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("outside registration mutated by swapped repair:\nbefore %s\nafter  %s", before, after)
		}
		if names := holderCutoverPlanDirNames(t, dir); !reflect.DeepEqual(names, []string{registrationFileName}) {
			t.Fatalf("outside dir entries = %v, want unchanged (no temp files)", names)
		}
	}

	t.Run("session-dir-swapped-to-symlink", func(t *testing.T) {
		dir, plan := seedPlanned(t)
		outsideAlpha := t.TempDir()
		outsideRegPath := filepath.Join(outsideAlpha, registrationFileName)
		holderCutoverWriteFile(t, outsideRegPath, outsideReg)
		before, err := os.ReadFile(outsideRegPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(dir, sessionsDirName, "alpha")); err != nil {
			t.Fatal(err)
		}
		holderCutoverSymlink(t, outsideAlpha, filepath.Join(dir, sessionsDirName, "alpha"))
		var log bytes.Buffer
		err = plan.reconcileRegistrations(dir, &log)
		holderCutoverPlanRequireCorrupt(t, err, secret)
		if strings.Contains(log.String(), secret) {
			t.Fatalf("audit log leaked contents: %q", log.String())
		}
		requireOutsideUnchanged(t, outsideRegPath, before, outsideAlpha)
	})

	t.Run("sessions-dir-swapped-to-symlink", func(t *testing.T) {
		dir, plan := seedPlanned(t)
		outsideSessions := t.TempDir()
		outsideRegPath := filepath.Join(outsideSessions, "alpha", registrationFileName)
		holderCutoverWriteFile(t, outsideRegPath, outsideReg)
		before, err := os.ReadFile(outsideRegPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(dir, sessionsDirName), filepath.Join(dir, "sessions-moved")); err != nil {
			t.Fatal(err)
		}
		holderCutoverSymlink(t, outsideSessions, filepath.Join(dir, sessionsDirName))
		var log bytes.Buffer
		err = plan.reconcileRegistrations(dir, &log)
		holderCutoverPlanRequireCorrupt(t, err, secret)
		requireOutsideUnchanged(t, outsideRegPath, before, filepath.Join(outsideSessions, "alpha"))
	})

	t.Run("registration-swapped-to-symlink", func(t *testing.T) {
		dir, plan := seedPlanned(t)
		outside := t.TempDir()
		outsideRegPath := filepath.Join(outside, registrationFileName)
		holderCutoverWriteFile(t, outsideRegPath, outsideReg)
		before, err := os.ReadFile(outsideRegPath)
		if err != nil {
			t.Fatal(err)
		}
		realReg := filepath.Join(dir, sessionsDirName, "alpha", registrationFileName)
		if err := os.Remove(realReg); err != nil {
			t.Fatal(err)
		}
		holderCutoverSymlink(t, outsideRegPath, realReg)
		var log bytes.Buffer
		err = plan.reconcileRegistrations(dir, &log)
		holderCutoverPlanRequireCorrupt(t, err, secret)
		requireOutsideUnchanged(t, outsideRegPath, before, outside)
	})

	t.Run("complete-reconcile-preserves-unknown-and-unchanged-paths", func(t *testing.T) {
		betaRecord := holderCutoverRecordJSON(t, "beta", map[string]any{"holder_id": "h-beta", "closed_at": ended})
		betaReg := holderCutoverRegJSON(t, "beta", map[string]any{"ended_at": ended})
		dir := seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
			{id: "alpha", record: record, reg: indexReg},
			{id: "beta", record: betaRecord, reg: betaReg},
		})
		holderCutoverWriteSession(t, dir, "alpha", record,
			holderCutoverRegJSON(t, "alpha", map[string]any{
				"host_pid": 77, "mystery_member": "kept-value", "project": "/repo",
			}))
		holderCutoverWriteSession(t, dir, "beta", betaRecord, betaReg)
		betaRegBefore, err := os.ReadFile(filepath.Join(dir, sessionsDirName, "beta", registrationFileName))
		if err != nil {
			t.Fatal(err)
		}
		recordBefore, err := os.ReadFile(filepath.Join(dir, sessionsDirName, "alpha", "agent.json"))
		if err != nil {
			t.Fatal(err)
		}
		plan, err := planHolderCutoverRecords(ctx, dir, true)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(plan.agentIDs, []string{"alpha"}) {
			t.Fatalf("agentIDs = %v, want [alpha] (settled beta excluded)", plan.agentIDs)
		}
		var log bytes.Buffer
		if err := plan.reconcileRegistrations(dir, &log); err != nil {
			t.Fatal(err)
		}
		reg, _ := holderCutoverPlanReadRegMap(t, dir, "alpha")
		if reg["host_pid"] != float64(0) || reg["host_stopped"] != true {
			t.Fatalf("repaired reg = %v", reg)
		}
		if reg["mystery_member"] != "kept-value" || reg["project"] != "/repo" {
			t.Fatalf("unknown/history members lost: %v", reg)
		}
		recordAfter, err := os.ReadFile(filepath.Join(dir, sessionsDirName, "alpha", "agent.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(recordBefore, recordAfter) {
			t.Fatal("reconcile changed preserved agent record")
		}
		betaRegAfter, err := os.ReadFile(filepath.Join(dir, sessionsDirName, "beta", registrationFileName))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(betaRegBefore, betaRegAfter) {
			t.Fatal("reconcile changed settled beta registration")
		}
		if strings.Contains(log.String(), "kept-value") || strings.Contains(log.String(), "key-alpha") {
			t.Fatalf("audit log leaked contents: %q", log.String())
		}
	})
}

// TestHolderCutoverPlanMalformedAndFutureRegistrationSchema proves future
// and malformed registration evidence refuses corrupt (never
// holders-active, never leaked) on the complete-index path, the fallback
// traversal, and the post-floor repair read.
func TestHolderCutoverPlanMalformedAndFutureRegistrationSchema(t *testing.T) {
	ctx := context.Background()
	const secret = "CAPABILITY-SECRET-MARKER"
	record := holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"})

	t.Run("complete-future-schema", func(t *testing.T) {
		futureReg := holderCutoverRegJSON(t, "alpha", map[string]any{
			"schema_version": 99, "host_pid": 77, "capability_marker": secret,
		})
		dir := seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
			{id: "alpha", record: record, reg: futureReg},
		})
		holderCutoverWriteSession(t, dir, "alpha", "", futureReg)
		for _, consent := range []bool{true, false} {
			_, err := planHolderCutoverRecords(ctx, dir, consent)
			holderCutoverPlanRequireCorrupt(t, err, secret)
			if !strings.Contains(err.Error(), "future") {
				t.Fatalf("consent=%v err = %v, want future-schema refusal", consent, err)
			}
		}
	})

	t.Run("complete-malformed-registration", func(t *testing.T) {
		indexReg := holderCutoverRegJSON(t, "alpha", map[string]any{"host_pid": 77})
		dir := seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
			{id: "alpha", record: record, reg: indexReg},
		})
		malformed := `{"schema_version":1,"reply_id":"alpha","capability_marker":"` + secret + `","host_pid":`
		holderCutoverWriteSession(t, dir, "alpha", "", malformed)
		_, err := planHolderCutoverRecords(ctx, dir, true)
		holderCutoverPlanRequireCorrupt(t, err, secret)
		if !strings.Contains(err.Error(), "malformed") {
			t.Fatalf("err = %v, want malformed refusal", err)
		}
	})

	t.Run("fallback-future-schema", func(t *testing.T) {
		dir := t.TempDir()
		futureReg := holderCutoverRegJSON(t, "alpha", map[string]any{
			"schema_version": 99, "host_pid": 77, "capability_marker": secret,
		})
		holderCutoverWriteSession(t, dir, "alpha", record, futureReg)
		for _, consent := range []bool{true, false} {
			_, err := planHolderCutoverRecords(ctx, dir, consent)
			holderCutoverPlanRequireCorrupt(t, err, secret)
			if !strings.Contains(err.Error(), "future") {
				t.Fatalf("consent=%v err = %v, want future-schema refusal", consent, err)
			}
		}
	})

	t.Run("repair-future-schema-after-plan", func(t *testing.T) {
		indexReg := holderCutoverRegJSON(t, "alpha", map[string]any{"host_pid": 77})
		dir := seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
			{id: "alpha", record: record, reg: indexReg},
		})
		holderCutoverWriteSession(t, dir, "alpha", "",
			holderCutoverRegJSON(t, "alpha", map[string]any{"host_pid": 77, "mystery_member": "kept-value"}))
		plan, err := planHolderCutoverRecords(ctx, dir, true)
		if err != nil {
			t.Fatal(err)
		}
		futureReg := holderCutoverRegJSON(t, "alpha", map[string]any{
			"schema_version": 99, "host_pid": 77, "mystery_member": "kept-value",
		})
		regPath := filepath.Join(dir, sessionsDirName, "alpha", registrationFileName)
		if err := os.WriteFile(regPath, []byte(futureReg), 0o600); err != nil {
			t.Fatal(err)
		}
		var log bytes.Buffer
		err = plan.reconcileRegistrations(dir, &log)
		holderCutoverPlanRequireCorrupt(t, err, "kept-value")
		if !strings.Contains(err.Error(), "future") {
			t.Fatalf("err = %v, want future-schema refusal", err)
		}
		after, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != futureReg {
			t.Fatalf("future-schema registration rewritten by repair:\nbefore %s\nafter  %s", futureReg, after)
		}
	})
}

func TestHolderCutoverRegistrationLifecycle(t *testing.T) {
	const old = "2020-01-01T00:00:00Z"
	for _, tc := range []struct {
		name             string
		fields           map[string]any
		noRecord, worker bool
		wantEnded        string
		wantReason       string
		wantStamp        string // "new", empty, or a retained timestamp
		wantLifecycle    SessionLifecycle
	}{
		{name: "clean", wantReason: "idle_timeout", wantStamp: "new", wantLifecycle: SessionAsleep},
		{name: "stale-exit", fields: map[string]any{"host_exit_reason": "child_exited", "host_exit_code": 1, "host_exit_signal": 9}, wantReason: "idle_timeout", wantStamp: "new", wantLifecycle: SessionAsleep},
		{name: "stale-stop-time", fields: map[string]any{"host_stopped_at": old}, wantReason: "idle_timeout", wantStamp: "new", wantLifecycle: SessionAsleep},
		{name: "invalid-end", fields: map[string]any{"ended_at": "invalid"}, wantReason: "idle_timeout", wantStamp: "new", wantLifecycle: SessionAsleep},
		{name: "explicit-stop", fields: map[string]any{"host_stopped": true, "host_exit_reason": "stop", "host_stopped_at": old}, wantReason: "stop", wantStamp: old, wantLifecycle: SessionAsleep},
		{name: "never-started", fields: map[string]any{"host_stopped": true}, wantLifecycle: SessionAsleep},
		{name: "invalid-stop", fields: map[string]any{"host_stopped": true, "host_stopped_at": "invalid"}, wantStamp: "new", wantLifecycle: SessionStopped},
		{name: "crashed", fields: map[string]any{"host_stopped": true, "host_exit_reason": "child_exited", "host_exit_code": 1, "host_exit_signal": 9, "host_stopped_at": old}, wantReason: "child_exited", wantStamp: old, wantLifecycle: SessionStopped},
		{name: "ended-only", fields: map[string]any{"ended_at": old}, wantEnded: old, wantLifecycle: SessionPendingDeletion},
		{name: "worker", worker: true, wantStamp: "new", wantLifecycle: SessionPendingDeletion},
		{name: "no-record", noRecord: true, wantStamp: "new", wantLifecycle: SessionStopped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			const id = "alpha"
			record := holderCutoverRecordJSON(t, id, map[string]any{"lead": !tc.worker})
			if tc.noRecord {
				record = ""
			}
			// A stale PID also forces repair for rows with existing stop proof.
			fields := map[string]any{"hosted": !tc.worker, "agent": tc.worker, "host_pid": 77}
			for k, v := range tc.fields {
				fields[k] = v
			}
			holderCutoverWriteSession(t, dir, id, record, holderCutoverRegJSON(t, id, fields))
			plan, err := planHolderCutoverRecords(context.Background(), dir, true)
			if err != nil || len(plan.repairs) != 1 {
				t.Fatalf("plan=%+v err=%v", plan, err)
			}
			before := time.Now().Truncate(time.Second)
			var log bytes.Buffer
			if err := plan.reconcileRegistrations(dir, &log); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			members, raw := holderCutoverPlanReadRegMap(t, dir, id)
			var reg Registration
			if err := json.Unmarshal([]byte(raw), &reg); err != nil {
				t.Fatal(err)
			}
			var typed holderCutoverRegistration
			if err := json.Unmarshal([]byte(raw), &typed); err != nil {
				t.Fatal(err)
			}
			if err := validateHolderCutoverAssociation(id, holderCutoverRecord{Lead: !tc.worker}, typed); err != nil {
				t.Error(err)
			}
			lifecycle := DeriveSessionLifecycle(reg, false, now)
			if lifecycle != tc.wantLifecycle || reg.HostExitReason != tc.wantReason {
				t.Errorf("lifecycle=%s reason=%q, want %s %q", lifecycle, reg.HostExitReason, tc.wantLifecycle, tc.wantReason)
			}
			if tc.wantStamp == "new" {
				at, err := time.Parse(time.RFC3339, reg.HostStoppedAt)
				if err != nil || at.Before(before) || at.After(now) {
					t.Errorf("expected fresh stop time, got %q", reg.HostStoppedAt)
				}
			} else if reg.HostStoppedAt != tc.wantStamp {
				t.Errorf("stop time=%q want %q", reg.HostStoppedAt, tc.wantStamp)
			}
			if reg.HostStopped != (tc.wantEnded == "") || reg.EndedAt != tc.wantEnded {
				t.Errorf("unexpected stop or end: %v", members)
			}
			if tc.wantReason == "child_exited" && (members["host_exit_code"] != float64(1) || members["host_exit_signal"] != float64(9)) {
				t.Errorf("lost crash details: %v", members)
			}
			if tc.wantReason == "idle_timeout" {
				for _, k := range []string{"host_exit_code", "host_exit_signal"} {
					if _, ok := members[k]; ok {
						t.Errorf("retained %s", k)
					}
				}
				session := Session{Registration: reg, Lifecycle: lifecycle}
				facts := archiveFacts{Session: session, Runtime: ArchiveRuntimeFacts{Known: true, Lead: true}}
				if tier, why := classifyArchiveTier(facts, now); tier != 5 {
					t.Errorf("immediately archivable: tier=%d %s", tier, why)
				}
				f, h, _ := companionRemoteFixture(t)
				h.recordsMu.Lock()
				h.records[id] = AgentRecordSnapshot{ReplyID: id, Lead: true}
				h.recordsMu.Unlock()
				remotePutSession(f.d, session)
				if err := f.mail.SetBinding(id, wsremote.RemoteBound); err != nil {
					t.Fatal(err)
				}
				if !f.d.RemoteSessionWakeable(id) {
					t.Error("remote-bound repaired lead cannot wake")
				}
			}
			log.Reset()
			if err := plan.reconcileRegistrations(dir, &log); err != nil {
				t.Fatal(err)
			}
			if _, again := holderCutoverPlanReadRegMap(t, dir, id); again != raw || !strings.Contains(log.String(), "already_reconciled") {
				t.Errorf("second repair changed registration: %s", log.String())
			}
		})
	}
}
