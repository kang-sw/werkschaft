package execjob

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func hostedStoreTestOpen(t *testing.T, path string) *SQLiteHostedStore {
	t.Helper()
	s, err := OpenHostedStore(path)
	if err != nil {
		t.Fatalf("OpenHostedStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func hostedStoreFullRow() HostedJobRow {
	zero := 0
	return HostedJobRow{
		ID:         "exec_alpha_bravo_charlie",
		Legacy:     true,
		Owner:      "reply-owner",
		Gen:        1 << 40,
		Tool:       "exec.run",
		Root:       "/repo",
		Cwd:        "/repo/sub",
		RealRoot:   "/private/repo",
		RealCwd:    "/private/repo/sub",
		Argv:       []string{"sh", "-c", "echo hi"},
		Command:    "echo hi",
		Shell:      "sh",
		HolderID:   "holder-1",
		PID:        4321,
		PayloadPID: 8765,
		State:      HostedExited,
		ExitCode:   &zero,
		Signal:     nil,
		Error:      "some error",
		StartedAt:  1700000000000,
		DeadlineAt: 1700000005000,
		Origin:     OriginUser,
		CallReason: "verify full row round-trip",
		EndedAt:    1700000001234,
		Notify:     true,
		Notice:     NoticeDelivered,
		StdinBytes: 17,
		Written:    [3]int64{StreamCombined: 30, StreamStdout: 20, StreamStderr: 10},
		Tails: [3][]byte{
			StreamCombined: []byte("out\nerr\n"),
			StreamStdout:   []byte("out\n"),
			StreamStderr:   []byte("err\x00\xff\n"),
		},
	}
}

func hostedStoreRunningRow(id string, started int64) HostedJobRow {
	return HostedJobRow{
		ID:        id,
		Owner:     "reply-owner",
		Gen:       3,
		Tool:      "exec.shell",
		Root:      "/repo",
		Cwd:       "/repo",
		Argv:      []string{"sleep", "60"},
		HolderID:  "holder-" + id,
		PID:       99,
		State:     HostedRunning,
		StartedAt: started,
	}
}

func TestHostedStoreRoundTripsEveryField(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "dir", "exec.sqlite")
	s := hostedStoreTestOpen(t, path)
	full := hostedStoreFullRow()
	running := hostedStoreRunningRow("exec_delta_echo_fox", full.StartedAt+1)
	signal := 9
	maxGen := hostedStoreRunningRow("exec_max_gen", full.StartedAt+2)
	maxGen.Gen = ^uint64(0)
	maxGen.State = HostedStopped
	maxGen.Signal = &signal
	for _, row := range []HostedJobRow{running, full, maxGen} {
		if err := s.Put(row); err != nil {
			t.Fatalf("Put %s: %v", row.ID, err)
		}
	}
	got, err := s.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []HostedJobRow{full, running, maxGen}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load mismatch\n got: %#v\nwant: %#v", got, want)
	}
	if got[0].ExitCode == nil || *got[0].ExitCode != 0 || got[0].Signal != nil {
		t.Fatalf("exit fields: exit=%v signal=%v", got[0].ExitCode, got[0].Signal)
	}
	if got[1].ExitCode != nil || got[1].Signal != nil {
		t.Fatalf("running row exit fields not nil: exit=%v signal=%v", got[1].ExitCode, got[1].Signal)
	}
	for i, tail := range got[1].Tails {
		if tail != nil {
			t.Fatalf("running row tail %d = %q, want nil", i, tail)
		}
	}
}

func TestHostedStorePutReplacesExistingID(t *testing.T) {
	s := hostedStoreTestOpen(t, filepath.Join(t.TempDir(), "exec.sqlite"))
	row := hostedStoreRunningRow("exec_one", 10)
	if err := s.Put(row); err != nil {
		t.Fatal(err)
	}
	code := 2
	row.State, row.ExitCode, row.EndedAt = HostedExited, &code, 20
	row.Notice = NoticePending
	row.DeadlineAt = 15
	row.Written[StreamStdout] = 5
	row.Tails[StreamStdout] = []byte("hello")
	if err := s.Put(row); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], row) {
		t.Fatalf("after replace: %#v", got)
	}
}

func TestHostedStoreDeleteSeveralIDs(t *testing.T) {
	s := hostedStoreTestOpen(t, filepath.Join(t.TempDir(), "exec.sqlite"))
	for i := 0; i < 5; i++ {
		if err := s.Put(hostedStoreRunningRow(fmt.Sprintf("exec_%d", i), int64(i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Delete(); err != nil {
		t.Fatalf("empty Delete: %v", err)
	}
	if err := s.Delete("exec_1", "exec_3", "exec_missing"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	if want := []string{"exec_0", "exec_2", "exec_4"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids after delete = %v, want %v", ids, want)
	}
}

func TestHostedStoreReopenReturnsSameRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exec.sqlite")
	s, err := OpenHostedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []HostedJobRow{hostedStoreFullRow(), hostedStoreRunningRow("exec_later", hostedStoreFullRow().StartedAt+5)}
	for _, r := range want {
		if err := s.Put(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	got, err := hostedStoreTestOpen(t, path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reopen mismatch\n got: %#v\nwant: %#v", got, want)
	}
}

func TestHostedStoreRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exec.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version=%d`, hostedStoreSchemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := OpenHostedStore(path)
	if err == nil {
		_ = s.Close()
		t.Fatal("OpenHostedStore accepted a newer schema")
	}
	if !errors.Is(err, ErrHostedStoreNewer) {
		t.Fatalf("error %v does not wrap ErrHostedStoreNewer", err)
	}
	// The refusal leaves the database untouched: no table was created.
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'exec_jobs'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("refused open created exec_jobs")
	}
}

func TestHostedStoreClosedAnswers(t *testing.T) {
	s, err := OpenHostedStore(filepath.Join(t.TempDir(), "exec.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := s.Load(); !errors.Is(err, ErrHostedStoreClosed) {
		t.Fatalf("Load after Close: %v", err)
	}
	if err := s.Put(hostedStoreRunningRow("exec_x", 1)); !errors.Is(err, ErrHostedStoreClosed) {
		t.Fatalf("Put after Close: %v", err)
	}
	if err := s.Delete("exec_x"); !errors.Is(err, ErrHostedStoreClosed) {
		t.Fatalf("Delete after Close: %v", err)
	}
	if err := s.Delete(); !errors.Is(err, ErrHostedStoreClosed) {
		t.Fatalf("empty Delete after Close: %v", err)
	}
}

func TestHostedStoreConcurrentPuts(t *testing.T) {
	s := hostedStoreTestOpen(t, filepath.Join(t.TempDir(), "exec.sqlite"))
	const workers, each = 8, 25
	var wg sync.WaitGroup
	errs := make(chan error, workers*each)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				row := hostedStoreRunningRow(fmt.Sprintf("exec_%d_%d", w, i), int64(w*each+i))
				if err := s.Put(row); err != nil {
					errs <- err
					return
				}
				// Rewrite the same id to exercise the update path too.
				row.Written[StreamCombined] = int64(i)
				if err := s.Put(row); err != nil {
					errs <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Put: %v", err)
	}
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != workers*each {
		t.Fatalf("rows = %d, want %d", len(got), workers*each)
	}
}

// TestHostedStoreDeadlineMigratesV1AndSurvivesOldWriter starts with the
// original named columns. Old writers leave additive deadline data untouched.
func TestHostedStoreDeadlineMigratesV1AndSurvivesOldWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exec.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range []string{
		hostedStoreSchema,
		"PRAGMA user_version=1",
		`INSERT INTO exec_jobs (
			id, legacy, owner, gen, tool, root, cwd, argv, command, shell,
			holder_id, pid, state, exit_code, signal, error, started_at, ended_at,
			notify, notice, stdin_bytes, written_combined, written_stdout,
			written_stderr, tail_combined, tail_stdout, tail_stderr
		) VALUES (
			'exec_old', 0, 'lead', 1, 'exec.run', '/repo', '/repo', '["sleep","60"]', '', '',
			'holder-old', 99, 'running', NULL, NULL, '', 1000, 0,
			1, '', 0, 0, 0, 0, NULL, NULL, NULL
		)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s := hostedStoreTestOpen(t, path)
	rows, err := s.Load()
	if err != nil || len(rows) != 1 || rows[0].DeadlineAt != 0 {
		t.Fatalf("old row migrated: %+v, %v", rows, err)
	}
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("schema version %d, %v", version, err)
	}
	row := rows[0]
	row.DeadlineAt = 2500
	row.State = HostedTimedOut
	if err := s.Put(row); err != nil {
		t.Fatal(err)
	}
	// The pre-deadline reader selects its known columns and sees the new state
	// verbatim. Its settlement updates only those named columns.
	var oldState string
	if err := s.db.QueryRow("SELECT state FROM exec_jobs WHERE id=?", row.ID).Scan(&oldState); err != nil || oldState != HostedTimedOut {
		t.Fatalf("old reader state %q, %v", oldState, err)
	}
	if _, err := s.db.Exec("UPDATE exec_jobs SET state=?, ended_at=? WHERE id=?", HostedExited, 3000, row.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := hostedStoreTestOpen(t, path)
	rows, err = reopened.Load()
	if err != nil || len(rows) != 1 || rows[0].DeadlineAt != 2500 || rows[0].Timeout().Milliseconds() != 1500 {
		t.Fatalf("new reopen lost deadline: %+v, %v", rows, err)
	}
}

func openPreColumnV1Store(t *testing.T, omitColumn string) (string, *SQLiteHostedStore) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "exec.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(hostedStoreSchema); err != nil {
		t.Fatal(err)
	}
	for _, col := range hostedStoreAddedColumns {
		if col.name == omitColumn {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE exec_jobs ADD COLUMN ` + col.sql); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO exec_jobs (
		id, legacy, owner, gen, tool, root, cwd, argv, command, shell,
		holder_id, pid, state, exit_code, signal, error, started_at, ended_at,
		notify, notice, stdin_bytes, written_combined, written_stdout,
		written_stderr, tail_combined, tail_stdout, tail_stderr
	) VALUES (
		'exec_legacy', 0, 'lead', 1, 'exec.run', '/repo', '/repo', '["sleep","60"]', '', '',
		'holder-legacy', 99, 'running', NULL, NULL, '', 1000, 0,
		1, '', 0, 0, 0, 0, NULL, NULL, NULL
	)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return path, hostedStoreTestOpen(t, path)
}

// TestHostedStoreCallReasonMigratesV1AndSurvivesOldWriter verifies a pre-call_reason
// schema-1 database opens cleanly at user_version=1, defaults legacy rows to "",
// persists CallReason across Put/PutMeta, and survives older named-column updates.
func TestHostedStoreCallReasonMigratesV1AndSurvivesOldWriter(t *testing.T) {
	path, s := openPreColumnV1Store(t, "call_reason")
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("schema version = %d, err = %v", version, err)
	}
	rows, err := s.Load()
	if err != nil || len(rows) != 1 || rows[0].CallReason != "" {
		t.Fatalf("legacy row after migration = %+v, err = %v", rows, err)
	}

	newRow := hostedStoreRunningRow("exec_with_reason", 2000)
	newRow.CallReason = "run unit tests"
	if err := s.Put(newRow); err != nil {
		t.Fatal(err)
	}
	newRow.CallReason = "run focused tests"
	if err := s.PutMeta(newRow); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE exec_jobs SET state=?, ended_at=? WHERE id=?", HostedExited, 3000, newRow.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := hostedStoreTestOpen(t, path)
	got, err := reopened.Load()
	if err != nil || len(got) != 2 {
		t.Fatalf("reopen Load = %+v, err = %v", got, err)
	}
	if got[0].ID != "exec_legacy" || got[0].CallReason != "" {
		t.Fatalf("legacy row = %+v", got[0])
	}
	if got[1].ID != newRow.ID || got[1].CallReason != "run focused tests" || got[1].State != HostedExited {
		t.Fatalf("updated row = %+v", got[1])
	}
	metaRows, err := reopened.LoadMeta()
	if err != nil || len(metaRows) != 2 || metaRows[1].CallReason != "run focused tests" {
		t.Fatalf("LoadMeta = %+v, err = %v", metaRows, err)
	}
}

// TestHostedStorePayloadPIDMigratesV1AndSurvivesOldWriter verifies a pre-payload_pid
// schema-1 database opens cleanly at user_version=1, defaults legacy rows to 0,
// persists PayloadPID via PutMeta without touching nonempty tails, and survives
// older named-column updates across reopen and LoadMeta.
func TestHostedStorePayloadPIDMigratesV1AndSurvivesOldWriter(t *testing.T) {
	path, s := openPreColumnV1Store(t, "payload_pid")
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("schema version = %d, err = %v", version, err)
	}
	rows, err := s.Load()
	if err != nil || len(rows) != 1 || rows[0].PayloadPID != 0 {
		t.Fatalf("legacy row after migration = %+v, err = %v", rows, err)
	}

	wantTails := [3][]byte{
		StreamCombined: []byte("combined-tail\n"),
		StreamStdout:   []byte("stdout-tail\n"),
		StreamStderr:   []byte("stderr-tail\n"),
	}
	newRow := hostedStoreRunningRow("exec_with_payload_pid", 2000)
	newRow.PayloadPID = 5678
	newRow.Tails = wantTails
	if err := s.Put(newRow); err != nil {
		t.Fatal(err)
	}

	// PutMeta updates payload_pid while passing empty Tails, preserving stored nonempty tails.
	metaUpdate := newRow
	metaUpdate.PayloadPID = 6789
	metaUpdate.Tails = [3][]byte{}
	if err := s.PutMeta(metaUpdate); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE exec_jobs SET state=?, ended_at=? WHERE id=?", HostedExited, 3000, newRow.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := hostedStoreTestOpen(t, path)
	got, err := reopened.Load()
	if err != nil || len(got) != 2 {
		t.Fatalf("reopen Load = %+v, err = %v", got, err)
	}
	if got[0].ID != "exec_legacy" || got[0].PayloadPID != 0 {
		t.Fatalf("legacy row = %+v", got[0])
	}
	if got[1].ID != newRow.ID || got[1].PayloadPID != 6789 || got[1].State != HostedExited || got[1].EndedAt != 3000 {
		t.Fatalf("updated row = %+v", got[1])
	}
	if !reflect.DeepEqual(got[1].Tails, wantTails) {
		t.Fatalf("PutMeta modified tails: got %#v, want %#v", got[1].Tails, wantTails)
	}
	metaRows, err := reopened.LoadMeta()
	if err != nil || len(metaRows) != 2 || metaRows[1].PayloadPID != 6789 {
		t.Fatalf("LoadMeta = %+v, err = %v", metaRows, err)
	}
	for i, tail := range metaRows[1].Tails {
		if tail != nil {
			t.Fatalf("LoadMeta tail %d = %q, want nil", i, tail)
		}
	}
}
