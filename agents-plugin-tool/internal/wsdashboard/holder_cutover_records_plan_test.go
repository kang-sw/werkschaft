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
