package wsalarm

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

func newTestStore(t *testing.T, opts ...Option) *Store {
	t.Helper()
	s, e := Open(filepath.Join(t.TempDir(), StoreName), opts...)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func addTest(t *testing.T, s *Store, reply string) Alarm {
	t.Helper()
	a, _, _, e := s.Add(reply, " ready ", ActivityFingerprint{"ring", "board"})
	if e != nil {
		t.Fatal(e)
	}
	return a
}
func TestLazyAndMemoryHelpers(t *testing.T) {
	s := newTestStore(t)
	if s.db != nil || s.Ops() != 0 {
		t.Fatal("eager database")
	}
	s.List("x")
	s.Rev("x")
	s.HasActive("x")
	s.Sessions()
	s.SnapshotForSession("x")
	fp := ActivityFingerprint{"a", "b"}
	if got, initialized := s.EnsureBaseline("x", fp); got != fp || !initialized {
		t.Fatal(got, initialized)
	}
	if _, initialized := s.EnsureBaseline("x", ActivityFingerprint{}); initialized {
		t.Fatal("reset baseline")
	}
	s.SetLastEvaluated("x", fp)
	s.LastEvaluated("x")
	s.SetEvalPending("x", true)
	if !s.EvalPending("x") {
		t.Fatal("pending")
	}
	s.RecordRejection("x", "missing", fp, "ignored")
	s.Rejection("x", "missing")
	s.InCooldown("x", "missing")
	s.Cancel("x", "absent")
	s.Disarm("x", "absent")
	s.CancelAll("x")
	s.PurgeSession("x")
	s.Reconcile(func(string) bool { return false })
	if s.Ops() != 0 || s.db != nil {
		t.Fatal("RAM helper touched database")
	}
	if _, e := os.Stat(s.path); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if _, ok := s.LastEvaluated("x"); ok {
		t.Fatal("purge kept RAM")
	}
}
func TestPersistenceAndEphemeralState(t *testing.T) {
	p := filepath.Join(t.TempDir(), StoreName)
	s, e := Open(p)
	if e != nil {
		t.Fatal(e)
	}
	a := addTest(t, s, "one")
	b := addTest(t, s, "one")
	addTest(t, s, "two")
	s.SetEvalPending("one", true)
	s.RecordRejection("one", a.ID, ActivityFingerprint{}, "no")
	if s.Ops() != 3 {
		t.Fatal(s.Ops())
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	v := s.SnapshotForSession("one")
	if len(v.Alarms) != 2 || v.Alarms[0] != a || v.Alarms[1] != b || v.Rev != 1 || v.BaselineInitialized || v.EvalPending || len(v.Rejections) != 0 || s.Ops() != 1 {
		t.Fatalf("%+v ops %d", v, s.Ops())
	}
	v.Alarms[0].Condition = "changed"
	v.Rejections["bad"] = RejectionRecord{}
	if s.SnapshotForSession("one").Alarms[0] != a {
		t.Fatal("alias")
	}
	if n, e := s.Reconcile(func(k string) bool { return k == "one" }); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if n, rev, e := s.CancelAll("one"); e != nil || n != 2 || rev != 2 {
		t.Fatal(n, rev, e)
	}
	before := s.Ops()
	s.CancelAll("one")
	s.PurgeSession("one")
	if s.Ops() != before {
		t.Fatal("empty mutation")
	}
}
func TestNewerDatabaseUntouched(t *testing.T) {
	p := filepath.Join(t.TempDir(), StoreName)
	db, e := sql.Open("sqlite", wssqlite.FileURI(p))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("PRAGMA user_version=2; CREATE TABLE future(x TEXT); INSERT INTO future VALUES('retain')"); e != nil {
		t.Fatal(e)
	}
	db.Close()
	before, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Open(p); !errors.Is(e, ErrStoreNewer) {
		t.Fatal(e)
	}
	after, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("newer file modified")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, e = os.Stat(p + suffix); !os.IsNotExist(e) {
			t.Fatal("created sidecar", suffix, e)
		}
	}
}
func TestValidationCollisionAndLimits(t *testing.T) {
	i := 0
	s := newTestStore(t, WithIDGenerator(func() string {
		i++
		if i < 3 {
			return "12345678"
		}
		return fmt.Sprintf("%08x", i)
	}))
	if _, _, _, e := s.Add("x", "  ", ActivityFingerprint{}); !errors.Is(e, ErrEmptyCondition) {
		t.Fatal(e)
	}
	if _, _, _, e := s.Add("x", strings.Repeat("界", 501), ActivityFingerprint{}); !errors.Is(e, ErrConditionTooLong) {
		t.Fatal(e)
	}
	if s.Ops() != 0 {
		t.Fatal("invalid writes")
	}
	a := addTest(t, s, "x")
	b := addTest(t, s, "x")
	if a.ID == b.ID || a.Condition != "ready" {
		t.Fatal(a, b)
	}
	for j := 2; j < 16; j++ {
		addTest(t, s, "x")
	}
	if _, _, _, e := s.Add("x", "limit", ActivityFingerprint{}); !errors.Is(e, ErrAlarmLimit) {
		t.Fatal(e)
	}
	if len(s.Sessions()) != 1 {
		t.Fatal(s.Sessions())
	}
	s.Close()
	if _, _, _, e := s.Add("x", "closed", ActivityFingerprint{}); !errors.Is(e, ErrStoreClosed) {
		t.Fatal(e)
	}
	if _, _, _, e := s.Cancel("x", a.ID); !errors.Is(e, ErrStoreClosed) {
		t.Fatal(e)
	}
	if _, _, e := s.CancelAll("x"); !errors.Is(e, ErrStoreClosed) {
		t.Fatal(e)
	}
	if _, e := s.PurgeSession("x"); !errors.Is(e, ErrStoreClosed) {
		t.Fatal(e)
	}
	if _, e := s.Disarm("x", a.ID); !errors.Is(e, ErrStoreClosed) {
		t.Fatal(e)
	}
	if _, e := s.Reconcile(func(string) bool { return false }); !errors.Is(e, ErrStoreClosed) {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
}
func TestBaselinePendingAndCooldown(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := newTestStore(t, WithClock(func() time.Time { return now }), WithRejectionCooldown(time.Minute))
	a := addTest(t, s, "x")
	s.SetEvalPending("x", true)
	fp := ActivityFingerprint{"new", "new"}
	if _, _, _, e := s.Add("x", "next", fp); e != nil {
		t.Fatal(e)
	}
	if got, _ := s.LastEvaluated("x"); got == fp {
		t.Fatal("lost unevaluated activity")
	}
	s.SetEvalPending("x", false)
	s.Add("x", "third", fp)
	if got, _ := s.LastEvaluated("x"); got != fp {
		t.Fatal(got)
	}
	before := s.Ops()
	s.RecordRejection("x", a.ID, fp, strings.Repeat("界", 250))
	r, ok := s.Rejection("x", a.ID)
	if !ok || r.RejectedAt != now || r.Fingerprint != fp || utf8.RuneCountInString(r.LeadSummary) != 240 || !s.InCooldown("x", a.ID) {
		t.Fatal(r)
	}
	now = now.Add(time.Minute)
	if s.InCooldown("x", a.ID) {
		t.Fatal("cooldown boundary")
	}
	if s.Ops() != before {
		t.Fatal("rejection persisted")
	}
	if ok, _, _, e := s.Cancel("x", a.ID); e != nil || !ok {
		t.Fatal(ok, e)
	}
	if _, ok := s.Rejection("x", a.ID); ok {
		t.Fatal("rejection retained")
	}
	s.SetEvalPending("x", true)
	s.CancelAll("x")
	if s.EvalPending("x") {
		t.Fatal("last alarm retained pending")
	}
}
func TestCallbacksUnlockedAndAtomicDisarm(t *testing.T) {
	var s *Store
	var calls atomic.Int64
	s = newTestStore(t, WithOnChange(func(reply string) { s.List(reply); s.SnapshotForSession(reply); calls.Add(1) }))
	a := addTest(t, s, "x")
	var winners atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ok, e := s.Disarm("x", a.ID)
			if e != nil {
				t.Error(e)
			}
			if ok {
				winners.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if winners.Load() != 1 || calls.Load() != 2 || s.Ops() != 2 {
		t.Fatal(winners.Load(), calls.Load(), s.Ops())
	}
}

func TestFailedCommitPreservesMemory(t *testing.T) {
	s := newTestStore(t)
	a := addTest(t, s, "x")
	s.SetEvalPending("x", true)
	s.RecordRejection("x", a.ID, ActivityFingerprint{}, "keep")
	before := s.SnapshotForSession("x")
	ops := s.Ops()
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.Cancel("x", a.ID); err == nil {
		t.Fatal("expected closed database error")
	}
	after := s.SnapshotForSession("x")
	if len(after.Alarms) != 1 || after.Alarms[0] != a || after.Rev != before.Rev || !after.EvalPending || len(after.Rejections) != 1 || s.Ops() != ops {
		t.Fatalf("failed commit changed RAM: %+v", after)
	}
}
func TestRuneBoundaryAndSessionScopedIDs(t *testing.T) {
	s := newTestStore(t, WithIDGenerator(func() string { return "12345678" }))
	a, _, _, err := s.Add("one", " "+strings.Repeat("界", 500)+" ", ActivityFingerprint{})
	if err != nil || utf8.RuneCountInString(a.Condition) != 500 {
		t.Fatal(a, err)
	}
	b := addTest(t, s, "two")
	if a.ID != b.ID {
		t.Fatal("fixture IDs differ")
	}
	if ok, err := s.Disarm("one", a.ID); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if !s.HasActive("two") {
		t.Fatal("cross-session deletion")
	}
}

func TestFirstMutationSchemaRollsBackTogether(t *testing.T) {
	s := newTestStore(t)
	if err := s.openDB(); err != nil {
		t.Fatal(err)
	}
	if err := s.write("INSERT INTO nonexistent VALUES(1)"); err == nil {
		t.Fatal("expected failed transaction")
	}
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	var tables int
	if err := s.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='user_alarms'").Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if version != 0 || tables != 0 || s.Ops() != 0 || len(s.Sessions()) != 0 || !s.schemaPending {
		t.Fatal(version, tables, s.Ops())
	}
	addTest(t, s, "x")
	if s.schemaPending || s.Ops() != 1 {
		t.Fatal("first add did not commit")
	}
}

func TestRemovedAlarmsExcludeDisarmed(t *testing.T) {
	for _, purge := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel_all", true: "purge"}[purge], func(t *testing.T) {
			var s *Store
			calls := 0
			s = newTestStore(t, WithOnChange(func(id string) { s.List(id); calls++ }))
			if removed, rev, err := s.CancelAllRemoved("unknown"); len(removed) != 0 || rev != 0 || err != nil {
				t.Fatalf("unknown cancel = %+v %d %v", removed, rev, err)
			}
			if removed, err := s.PurgeSessionRemoved("unknown"); len(removed) != 0 || err != nil {
				t.Fatalf("unknown purge = %+v %v", removed, err)
			}
			if calls != 0 || s.Ops() != 0 {
				t.Fatal("unknown removal notified or wrote")
			}
			a, b := addTest(t, s, "lead"), addTest(t, s, "lead")
			if found, err := s.Disarm("lead", a.ID); !found || err != nil {
				t.Fatal(found, err)
			}
			var removed []Alarm
			var err error
			if purge {
				removed, err = s.PurgeSessionRemoved("lead")
			} else {
				var rev int64
				removed, rev, err = s.CancelAllRemoved("lead")
				if rev != 4 {
					t.Fatalf("cancel revision = %d, want 4", rev)
				}
			}
			if err != nil || !reflect.DeepEqual(removed, []Alarm{b}) || calls != 4 {
				t.Fatalf("removed = %+v, want %+v; calls=%d err=%v", removed, b, calls, err)
			}
			ops := s.Ops()
			wantRev := int64(4)
			if purge {
				wantRev = 0
			}
			if removed, rev, err := s.CancelAllRemoved("lead"); len(removed) != 0 || rev != wantRev || err != nil {
				t.Fatalf("empty cancel = %+v %d %v", removed, rev, err)
			}
			if removed, err := s.PurgeSessionRemoved("lead"); len(removed) != 0 || err != nil {
				t.Fatalf("empty purge = %+v %v", removed, err)
			}
			if calls != 4 || s.Ops() != ops {
				t.Fatal("empty removal notified or wrote")
			}
			addTest(t, s, "wrapper")
			addTest(t, s, "wrapper")
			if n, rev, err := s.CancelAll("wrapper"); n != 2 || rev != 3 || err != nil {
				t.Fatalf("cancel wrapper = %d %d %v", n, rev, err)
			}
			if n, rev, err := s.CancelAll("wrapper"); n != 0 || rev != 3 || err != nil {
				t.Fatalf("empty cancel wrapper = %d %d %v", n, rev, err)
			}
			addTest(t, s, "wrapper")
			addTest(t, s, "wrapper")
			if n, err := s.PurgeSession("wrapper"); n != 2 || err != nil {
				t.Fatalf("purge wrapper = %d %v", n, err)
			}
			if n, err := s.PurgeSession("wrapper"); n != 0 || err != nil {
				t.Fatalf("empty purge wrapper = %d %v", n, err)
			}
		})
	}
}

func TestRemovedAlarmsFailedCommitAndClosedStore(t *testing.T) {
	calls := 0
	s := newTestStore(t, WithOnChange(func(string) { calls++ }))
	addTest(t, s, "lead")
	before := s.SnapshotForSession("lead")
	ops := s.Ops()
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	if removed, rev, err := s.CancelAllRemoved("lead"); len(removed) != 0 || rev != before.Rev || err == nil {
		t.Fatalf("failed cancel = %+v %d %v", removed, rev, err)
	}
	if removed, err := s.PurgeSessionRemoved("lead"); len(removed) != 0 || err == nil {
		t.Fatalf("failed purge = %+v %v", removed, err)
	}
	if n, rev, err := s.CancelAll("lead"); n != 0 || rev != before.Rev || err == nil {
		t.Fatalf("failed cancel wrapper = %d %d %v", n, rev, err)
	}
	if n, err := s.PurgeSession("lead"); n != 0 || err == nil {
		t.Fatalf("failed purge wrapper = %d %v", n, err)
	}
	if !reflect.DeepEqual(s.SnapshotForSession("lead"), before) || s.Ops() != ops || calls != 1 {
		t.Fatal("failed removal changed memory, wrote or notified")
	}
	_ = s.Close()
	if removed, rev, err := s.CancelAllRemoved("lead"); len(removed) != 0 || rev != 0 || !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("closed cancel = %+v %d %v", removed, rev, err)
	}
	if removed, err := s.PurgeSessionRemoved("lead"); len(removed) != 0 || !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("closed purge = %+v %v", removed, err)
	}
}
