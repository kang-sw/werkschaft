package execjob

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

func hostedCutoverLoadRows(t *testing.T, dir string) map[string]HostedJobRow {
	t.Helper()
	store, err := OpenHostedStore(filepath.Join(dir, hostedPreflightDBName))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rows, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]HostedJobRow, len(rows))
	for _, row := range rows {
		out[row.ID] = row
	}
	return out
}

func TestHostedCutoverPlanReadOnlyStagesRunning(t *testing.T) {
	dir := t.TempDir()
	store := hostedPreflightStore(t, dir)
	notifyRow := hostedPreflightRow("exec_a_running", HostedRunning)
	notifyRow.Notify = true
	for _, row := range []HostedJobRow{
		notifyRow,
		hostedPreflightRow("exec_b_running", HostedRunning),
		hostedPreflightRow("exec_c_exited", HostedExited),
		hostedPreflightRow("exec_d_lost", HostedLost),
	} {
		if err := store.Put(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before := hostedPreflightSnapshot(t, dir)
	plan, err := PlanHostedCutover(context.Background(), dir)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if got, want := plan.RunningIDs(), []string{"exec_a_running", "exec_b_running"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("staged = %v, want %v", got, want)
	}
	if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("plan changed store:\nbefore %v\nafter  %v", before, after)
	}
	// Strict preflight still refuses the same store, classified recoverable.
	if err := PreflightHostedExec(context.Background(), dir); !errors.Is(err, ErrCutoverRunning) {
		t.Fatalf("preflight = %v, want ErrCutoverRunning", err)
	}
	// RunningIDs hands out a copy.
	ids := plan.RunningIDs()
	ids[0] = "exec_mutated"
	if got := plan.RunningIDs()[0]; got != "exec_a_running" {
		t.Fatalf("plan mutated through returned slice: %q", got)
	}
}

func TestHostedCutoverPlanSeesUncheckpointedWAL(t *testing.T) {
	dir := t.TempDir()
	store := hostedPreflightStore(t, dir)
	// Keep the writer open so the committed row remains in the WAL.
	if err := store.Put(hostedPreflightRow("exec_wal_running", HostedRunning)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, hostedPreflightDBName+"-wal")); err != nil {
		t.Fatalf("expected live WAL sidecar: %v", err)
	}
	before := hostedPreflightSnapshot(t, dir)
	plan, err := PlanHostedCutover(context.Background(), dir)
	if err != nil {
		t.Fatalf("plan over live WAL: %v", err)
	}
	if got, want := plan.RunningIDs(), []string{"exec_wal_running"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("staged from WAL = %v, want %v", got, want)
	}
	if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("plan changed store:\nbefore %v\nafter  %v", before, after)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestHostedCutoverPlanGuardsFutureUnknownCorrupt(t *testing.T) {
	t.Run("future-schema", func(t *testing.T) {
		dir := t.TempDir()
		store := hostedPreflightStore(t, dir)
		if err := store.Put(hostedPreflightRow("exec_running", HostedRunning)); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.Exec(`PRAGMA user_version=2`); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		before := hostedPreflightSnapshot(t, dir)
		_, err := PlanHostedCutover(context.Background(), dir)
		hostedPreflightRequireError(t, err, "newer schema version")
		if errors.Is(err, ErrCutoverRunning) {
			t.Fatalf("future schema classified recoverable: %v", err)
		}
		if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("refusal changed store:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("unknown-state", func(t *testing.T) {
		dir := t.TempDir()
		store := hostedPreflightStore(t, dir)
		if err := store.Put(hostedPreflightRow("exec_unknown", "mystery")); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		_, err := PlanHostedCutover(context.Background(), dir)
		hostedPreflightRequireError(t, err, "unknown job state")
		if errors.Is(err, ErrCutoverRunning) {
			t.Fatalf("unknown state classified recoverable: %v", err)
		}
	})
	t.Run("corrupt", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, hostedPreflightDBName), []byte("not a sqlite database"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := hostedPreflightSnapshot(t, dir)
		_, err := PlanHostedCutover(context.Background(), dir)
		hostedPreflightRequireError(t, err, "unreadable")
		if errors.Is(err, ErrCutoverRunning) {
			t.Fatalf("corrupt store classified recoverable: %v", err)
		}
		if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("refusal changed store:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("missing-store-and-bad-args", func(t *testing.T) {
		dir := t.TempDir()
		plan, err := PlanHostedCutover(context.Background(), dir)
		if err != nil {
			t.Fatalf("missing store plan: %v", err)
		}
		if got := plan.RunningIDs(); len(got) != 0 {
			t.Fatalf("missing store staged %v", got)
		}
		if err := plan.Reconcile(context.Background(), nil); err != nil {
			t.Fatalf("empty reconcile: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, hostedPreflightDBName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("empty reconcile created the store: %v", err)
		}
		if _, err := PlanHostedCutover(context.Background(), ""); err == nil {
			t.Fatal("empty dir accepted")
		}
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := PlanHostedCutover(canceled, dir); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled plan = %v", err)
		}
		var zero HostedCutoverPlan
		if err := zero.Reconcile(context.Background(), nil); err == nil {
			t.Fatal("zero plan reconciled")
		}
	})
}

func TestHostedCutoverReconcileLostPendingPreserves(t *testing.T) {
	dir := t.TempDir()
	store := hostedPreflightStore(t, dir)
	exitCode, signal := 7, 9
	rowA := hostedPreflightRow("exec_a", HostedRunning)
	rowA.Notify = true
	rowA.ExitCode = &exitCode
	rowA.Signal = &signal
	rowA.LockDomain = "domain-a"
	rowA.Command = "make a"
	rowA.Tails[StreamCombined] = []byte("tail-a")
	rowB := hostedPreflightRow("exec_b", HostedRunning)
	rowB.RemoteCleanupState = RemoteCleanupAcked
	rowB.Tails[StreamStdout] = []byte("tail-b")
	rowC := hostedPreflightRow("exec_c", HostedExited)
	rowC.Notice = NoticeDelivered
	rowC.ExitCode = &exitCode
	for _, row := range []HostedJobRow{rowA, rowB, rowC} {
		if err := store.Put(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before := hostedCutoverLoadRows(t, dir)

	plan, err := PlanHostedCutover(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if err := plan.Reconcile(context.Background(), &log); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	for _, id := range []string{"exec_a", "exec_b"} {
		if !strings.Contains(log.String(), id) {
			t.Fatalf("reconcile log missing %s: %q", id, log.String())
		}
	}
	after := hostedCutoverLoadRows(t, dir)
	a := after["exec_a"]
	if a.State != HostedLost {
		t.Fatalf("a state = %q, want lost", a.State)
	}
	if a.Notice != NoticePending {
		t.Fatalf("a notice = %q, want pending (Notify owes one)", a.Notice)
	}
	if a.Error != hostedCutoverLostError {
		t.Fatalf("a error = %q, want lost settlement error", a.Error)
	}
	if a.EndedAt <= 0 || a.EndedAt < a.StartedAt {
		t.Fatalf("a ended_at = %d, started_at = %d", a.EndedAt, a.StartedAt)
	}
	if a.ExitCode == nil || *a.ExitCode != 7 || a.Signal == nil || *a.Signal != 9 {
		t.Fatalf("a exit evidence lost: exit=%v signal=%v", a.ExitCode, a.Signal)
	}
	if a.RemoteCleanupState != "" {
		t.Fatalf("a remote cleanup fabricated: %q", a.RemoteCleanupState)
	}
	if string(a.Tails[StreamCombined]) != "tail-a" {
		t.Fatalf("a tail = %q, want preserved", a.Tails[StreamCombined])
	}
	b := after["exec_b"]
	if b.State != HostedLost || b.Notice != NoticeNone {
		t.Fatalf("b state/notice = %q/%q, want lost/none (no notice owed)", b.State, b.Notice)
	}
	if b.RemoteCleanupState != RemoteCleanupAcked {
		t.Fatalf("b remote cleanup changed: %q", b.RemoteCleanupState)
	}
	if string(b.Tails[StreamStdout]) != "tail-b" {
		t.Fatalf("b tail = %q, want preserved", b.Tails[StreamStdout])
	}
	// Every other field of the settled rows, and the whole terminal row,
	// is unchanged.
	for _, id := range []string{"exec_a", "exec_b"} {
		want := before[id]
		got := after[id]
		want.State, want.Error, want.EndedAt, want.Notice = got.State, got.Error, got.EndedAt, got.Notice
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s settled beyond state/error/ended/notice:\n got %+v\nwant %+v", id, got, want)
		}
	}
	if !reflect.DeepEqual(after["exec_c"], before["exec_c"]) {
		t.Fatalf("terminal row changed:\n got %+v\nwant %+v", after["exec_c"], before["exec_c"])
	}
	// Replay: the same plan again changes nothing at all.
	if err := plan.Reconcile(context.Background(), &bytes.Buffer{}); err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
	if replay := hostedCutoverLoadRows(t, dir); !reflect.DeepEqual(replay, after) {
		t.Fatalf("second reconcile changed rows:\n got %+v\nwant %+v", replay, after)
	}
	// Replanning sees a clean store and strict preflight passes again.
	plan2, err := PlanHostedCutover(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan2.RunningIDs(); len(got) != 0 {
		t.Fatalf("replan staged %v", got)
	}
	if err := PreflightHostedExec(context.Background(), dir); err != nil {
		t.Fatalf("preflight after reconcile: %v", err)
	}
}

func TestHostedCutoverReconcileFutureStoreFailsClosed(t *testing.T) {
	dir := t.TempDir()
	store := hostedPreflightStore(t, dir)
	if err := store.Put(hostedPreflightRow("exec_running", HostedRunning)); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanHostedCutover(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	// The store moves to a future schema after planning: reconcile must
	// refuse without touching it.
	store = hostedPreflightStore(t, dir)
	if _, err := store.db.Exec(`PRAGMA user_version=2`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	err = plan.Reconcile(context.Background(), nil)
	if !errors.Is(err, ErrHostedStoreNewer) {
		t.Fatalf("reconcile over future store = %v, want ErrHostedStoreNewer", err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, hostedPreflightDBName)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version=1`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	plan2, err := PlanHostedCutover(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := plan2.RunningIDs(), []string{"exec_running"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("row changed by failed reconcile: staged %v, want %v", got, want)
	}
}

// cutoverStubStore is a LazyHostedStore over fixed rows whose PutMeta can
// be made to fail on a chosen call, to exercise crash-and-resume between
// rows without a real store.
type cutoverStubStore struct {
	rows       map[string]HostedJobRow
	failOnCall int
	putCalls   int
}

func (s *cutoverStubStore) LoadMeta() ([]HostedJobRow, error) {
	out := make([]HostedJobRow, 0, len(s.rows))
	for _, row := range s.rows {
		out = append(out, row)
	}
	return out, nil
}

func (s *cutoverStubStore) LoadTails(string) ([3][]byte, error) { return [3][]byte{}, nil }

func (s *cutoverStubStore) PutMeta(row HostedJobRow) error {
	s.putCalls++
	if s.failOnCall > 0 && s.putCalls == s.failOnCall {
		return errors.New("stub store write failed")
	}
	s.rows[row.ID] = row
	return nil
}

func TestHostedCutoverReconcileCrashResumeAndStubFailures(t *testing.T) {
	now1 := time.UnixMilli(1700000001000)
	now2 := time.UnixMilli(1700000002000)
	rowA := hostedPreflightRow("exec_a", HostedRunning)
	rowA.Notify = true
	rowB := hostedPreflightRow("exec_b", HostedRunning)
	stub := &cutoverStubStore{
		rows:       map[string]HostedJobRow{"exec_a": rowA, "exec_b": rowB},
		failOnCall: 2, // first row commits, second write fails: a crash mid-sweep
	}
	ids := []string{"exec_a", "exec_b"}
	err := reconcileHostedCutoverRows(context.Background(), stub, ids, nil, now1)
	if err == nil || !strings.Contains(err.Error(), "exec_b") {
		t.Fatalf("mid-sweep failure = %v, want exec_b write error", err)
	}
	if stub.rows["exec_a"].State != HostedLost || stub.rows["exec_a"].EndedAt != now1.UnixMilli() {
		t.Fatalf("first row not settled before failure: %+v", stub.rows["exec_a"])
	}
	if stub.rows["exec_b"].State != HostedRunning {
		t.Fatalf("failed row settled anyway: %+v", stub.rows["exec_b"])
	}
	// Resume the same sweep: the settled row is left exactly as first
	// written; only the still-running row settles, at the new time.
	stub.failOnCall = 0
	if err := reconcileHostedCutoverRows(context.Background(), stub, ids, nil, now2); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if stub.rows["exec_a"].EndedAt != now1.UnixMilli() || stub.rows["exec_a"].Notice != NoticePending {
		t.Fatalf("resume re-settled first row: %+v", stub.rows["exec_a"])
	}
	if stub.rows["exec_b"].State != HostedLost || stub.rows["exec_b"].EndedAt != now2.UnixMilli() {
		t.Fatalf("resume did not settle second row: %+v", stub.rows["exec_b"])
	}

	t.Run("missing-staged-row", func(t *testing.T) {
		empty := &cutoverStubStore{rows: map[string]HostedJobRow{}}
		err := reconcileHostedCutoverRows(context.Background(), empty, []string{"exec_missing"}, nil, now1)
		hostedPreflightRequireError(t, err, "missing from the store")
	})
	t.Run("unknown-state", func(t *testing.T) {
		bad := hostedPreflightRow("exec_bad", "mystery")
		s := &cutoverStubStore{rows: map[string]HostedJobRow{"exec_bad": bad}}
		err := reconcileHostedCutoverRows(context.Background(), s, []string{"exec_bad"}, nil, now1)
		hostedPreflightRequireError(t, err, "unknown state")
		if s.rows["exec_bad"].State != "mystery" {
			t.Fatalf("unknown-state row changed: %+v", s.rows["exec_bad"])
		}
	})
}

func TestHostedCutoverNoticeDeliveryOnRestart(t *testing.T) {
	dir := t.TempDir()
	store := hostedPreflightStore(t, dir)
	row := hostedPreflightRow("exec_notice", HostedRunning)
	row.Owner = "lead"
	row.Gen = 3
	row.Notify = true
	row.Command = "make notice"
	if err := store.Put(row); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanHostedCutover(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Reconcile(context.Background(), nil); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	// Restart: Hosted.Start settles terminal rows and delivers the
	// pending notice through the existing path.
	live, err := OpenHostedStore(filepath.Join(dir, hostedPreflightDBName))
	if err != nil {
		t.Fatal(err)
	}
	sessions := newFakeExecSessions()
	h, err := NewHosted(HostedOptions{Holders: newFakeExecHolders(), Store: live, Sessions: sessions, ExitDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	h.Start()
	notices := sessions.noticeList()
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if len(notices) != 1 {
		t.Fatalf("notices after restart = %v, want one delivery", notices)
	}
	if notices[0].owner != "lead" || notices[0].gen != 3 {
		t.Fatalf("notice owner/gen = %s/%d, want lead/3", notices[0].owner, notices[0].gen)
	}
	if notices[0].event != "exec:exec_notice:exit" {
		t.Fatalf("notice event = %q", notices[0].event)
	}
	if !strings.Contains(notices[0].text, "exec_notice") || !strings.Contains(notices[0].text, "was lost") {
		t.Fatalf("notice text = %q, want lost settlement naming the job", notices[0].text)
	}

	// A second restart must not deliver again: the delivery was
	// persisted by the first.
	live2, err := OpenHostedStore(filepath.Join(dir, hostedPreflightDBName))
	if err != nil {
		t.Fatal(err)
	}
	sessions2 := newFakeExecSessions()
	h2, err := NewHosted(HostedOptions{Holders: newFakeExecHolders(), Store: live2, Sessions: sessions2, ExitDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	h2.Start()
	again := sessions2.noticeList()
	if err := h2.Close(); err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Fatalf("notice redelivered on second restart: %v", again)
	}
	rows := hostedCutoverLoadRows(t, dir)
	if rows["exec_notice"].Notice != NoticeDelivered {
		t.Fatalf("stored notice = %q, want delivered", rows["exec_notice"].Notice)
	}
}
