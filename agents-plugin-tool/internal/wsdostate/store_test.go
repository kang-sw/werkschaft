package wsdostate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

var testCtx = context.Background()

func openTestStore(t *testing.T, dir string, opts Options) *Store {
	t.Helper()
	s, err := Open(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func setTest(t *testing.T, s *Store, scope, id, key, value string, expected *int64) int64 {
	t.Helper()
	rev, err := s.Set(testCtx, scope, id, key, value, expected)
	if err != nil {
		t.Fatal(err)
	}
	if rev < 1 {
		t.Fatalf("revision = %d", rev)
	}
	return rev
}

func assertValue(t *testing.T, s *Store, scope, id, key, want string, wantRev int64) {
	t.Helper()
	value, rev, found, err := s.Get(testCtx, scope, id, key)
	if err != nil || !found || value != want || rev != wantRev {
		t.Fatalf("Get(%s,%s,%s) = %q,%d,%v,%v; want %q,%d,true,nil", scope, id, key, value, rev, found, err, want, wantRev)
	}
}

func assertAbsent(t *testing.T, s *Store, scope, id, key string) {
	t.Helper()
	value, rev, found, err := s.Get(testCtx, scope, id, key)
	if value != "" || rev != 0 || found || err != nil {
		t.Fatalf("absent Get = %q,%d,%v,%v", value, rev, found, err)
	}
}

func counter(t *testing.T, s *Store) int64 {
	t.Helper()
	var rev int64
	if err := s.db.QueryRow("SELECT next_rev FROM kv_meta WHERE name = 'rev'").Scan(&rev); err != nil {
		t.Fatal(err)
	}
	return rev
}

func TestValidateKey(t *testing.T) {
	cases := []struct {
		name, key string
		valid     bool
	}{
		{"empty", "", false},
		{"max", strings.Repeat("a", 256), true},
		{"over", strings.Repeat("a", 257), false},
		{"invalid_utf8", string([]byte{0xff}), false},
		{"nul", "a\x00b", false},
		{"newline", "a\nb", false},
		{"tab", "a\tb", false},
		{"unit_separator", "a\x1fb", false},
		{"delete", "a\x7fb", false},
		{"multibyte", "상태🔑", true},
		{"multibyte_max", strings.Repeat("é", 128), true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateKey(tt.key)
			if tt.valid && err != nil {
				t.Fatal(err)
			}
			if !tt.valid && !errors.Is(err, ErrInvalidKey) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestValuesAndScopeValidation(t *testing.T) {
	s := openTestStore(t, t.TempDir(), Options{})
	for _, value := range []string{"", "{", "undefined", "1 2"} {
		if _, err := s.Set(testCtx, ScopeLocal, "s", "key", value, nil); !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("value %q: %v", value, err)
		}
	}
	max := "\"" + strings.Repeat("x", MaxValueBytes-2) + "\""
	rev := setTest(t, s, ScopeLocal, "s", "max", max, nil)
	assertValue(t, s, ScopeLocal, "s", "max", max, rev)
	if _, err := s.Set(testCtx, ScopeLocal, "s", "over", max+" ", nil); !errors.Is(err, ErrValueTooLarge) {
		t.Fatalf("oversize: %v", err)
	}
	rev = setTest(t, s, ScopeLocal, "s", "null", "null", nil)
	assertValue(t, s, ScopeLocal, "s", "null", "null", rev)
	assertAbsent(t, s, ScopeLocal, "s", "absent")
	for _, pair := range [][2]string{{"invalid", "s"}, {ScopeLocal, ""}, {ScopeGlobal, ""}} {
		scope, id := pair[0], pair[1]
		if _, _, _, err := s.Get(testCtx, scope, id, "k"); !errors.Is(err, ErrInvalidScope) {
			t.Fatal(err)
		}
		if _, err := s.Set(testCtx, scope, id, "k", "null", nil); !errors.Is(err, ErrInvalidScope) {
			t.Fatal(err)
		}
		if _, err := s.Delete(testCtx, scope, id, "k", nil); !errors.Is(err, ErrInvalidScope) {
			t.Fatal(err)
		}
		if _, err := s.Keys(testCtx, scope, id, ""); !errors.Is(err, ErrInvalidScope) {
			t.Fatal(err)
		}
		if _, err := s.Clear(testCtx, scope, id); !errors.Is(err, ErrInvalidScope) {
			t.Fatal(err)
		}
	}
	if _, _, _, err := s.Get(testCtx, ScopeLocal, "s", ""); !errors.Is(err, ErrInvalidKey) {
		t.Fatal(err)
	}
	if _, err := s.Set(testCtx, ScopeLocal, "s", "", "null", nil); !errors.Is(err, ErrInvalidKey) {
		t.Fatal(err)
	}
	if _, err := s.Delete(testCtx, ScopeLocal, "s", "", nil); !errors.Is(err, ErrInvalidKey) {
		t.Fatal(err)
	}
}

func TestKeyLimitAndIsolation(t *testing.T) {
	s := openTestStore(t, t.TempDir(), Options{})
	for _, pair := range [][2]string{{ScopeLocal, "a"}, {ScopeLocal, "b"}, {ScopeGlobal, "a"}} {
		scope, id := pair[0], pair[1]
		for i := 0; i < MaxKeysPerScope; i++ {
			setTest(t, s, scope, id, fmt.Sprintf("k%04d", i), "0", nil)
		}
		before := counter(t, s)
		for _, expected := range []*int64{nil, new(int64)} {
			if _, err := s.Set(testCtx, scope, id, "overflow", "1", expected); !errors.Is(err, ErrKeyLimitExceeded) {
				t.Fatalf("limit: %v", err)
			}
		}
		if got := counter(t, s); got != before {
			t.Fatalf("counter advanced on cap: %d -> %d", before, got)
		}
		rev := setTest(t, s, scope, id, "k0000", "1", nil)
		setTest(t, s, scope, id, "k0000", "2", &rev)
		if deleted, err := s.Delete(testCtx, scope, id, "k0001", nil); !deleted || err != nil {
			t.Fatalf("Delete = %v,%v", deleted, err)
		}
		setTest(t, s, scope, id, "replacement", "3", new(int64))
	}
}

func TestCASAndRevisionContinuity(t *testing.T) {
	s := openTestStore(t, t.TempDir(), Options{})
	zero := int64(0)
	first := setTest(t, s, ScopeGlobal, "p", "k", "0", &zero)
	if first != 1 {
		t.Fatalf("first rev = %d", first)
	}
	assertConflict := func(key string, expected int64) {
		t.Helper()
		before := counter(t, s)
		if rev, err := s.Set(testCtx, ScopeGlobal, "p", key, "99", &expected); rev != 0 || !errors.Is(err, ErrCASConflict) {
			t.Fatalf("Set conflict = %d,%v", rev, err)
		}
		if after := counter(t, s); after != before {
			t.Fatalf("failed CAS advanced counter %d -> %d", before, after)
		}
	}
	assertConflict("k", 0)
	assertConflict("k", -1)
	assertConflict("k", first+1)
	assertConflict("missing", first)
	second := setTest(t, s, ScopeGlobal, "p", "k", "1", &first)
	if second != first+1 {
		t.Fatalf("rev after failed CAS = %d", second)
	}
	for _, tt := range []struct {
		key string
		rev int64
	}{{"k", 0}, {"k", -1}, {"k", first}, {"missing", second}} {
		before := counter(t, s)
		if deleted, err := s.Delete(testCtx, ScopeGlobal, "p", tt.key, &tt.rev); deleted || !errors.Is(err, ErrCASConflict) {
			t.Fatalf("Delete conflict = %v,%v", deleted, err)
		}
		if counter(t, s) != before {
			t.Fatal("Delete conflict advanced revision")
		}
	}
	if deleted, err := s.Delete(testCtx, ScopeGlobal, "p", "k", &second); !deleted || err != nil {
		t.Fatalf("Delete = %v,%v", deleted, err)
	}
	if counter(t, s) != second {
		t.Fatal("Delete advanced revision")
	}
	assertAbsent(t, s, ScopeGlobal, "p", "k")
	third := setTest(t, s, ScopeGlobal, "p", "k", "2", &zero)
	if third <= second {
		t.Fatalf("recreated rev = %d, previous %d", third, second)
	}
	assertConflict("k", first)
	assertValue(t, s, ScopeGlobal, "p", "k", "2", third)
	if deleted, err := s.Delete(testCtx, ScopeGlobal, "p", "missing", nil); deleted || err != nil {
		t.Fatalf("absent delete = %v,%v", deleted, err)
	}
}

func TestKeysAndClear(t *testing.T) {
	s := openTestStore(t, t.TempDir(), Options{})
	all := []string{"a_b", "a%b", "a\\b", "Ab", "ab", "a%a", "a_a", "é"}
	for _, key := range all {
		setTest(t, s, ScopeLocal, "a", key, "null", nil)
	}
	sort.Strings(all)
	for _, prefix := range []string{"", "a%", "a_", "a\\", "A", "a", "missing"} {
		want := []string{}
		for _, key := range all {
			if strings.HasPrefix(key, prefix) {
				want = append(want, key)
			}
		}
		got, err := s.Keys(testCtx, ScopeLocal, "a", prefix)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("Keys(%q) = %v,%v; want %v", prefix, got, err, want)
		}
	}
	globalRev := setTest(t, s, ScopeGlobal, "a", "keep", "true", nil)
	otherRev := setTest(t, s, ScopeLocal, "b", "keep", "false", nil)
	n, err := s.Clear(testCtx, ScopeLocal, "a")
	if err != nil || n != int64(len(all)) {
		t.Fatalf("Clear = %d,%v", n, err)
	}
	keys, err := s.Keys(testCtx, ScopeLocal, "a", "")
	if err != nil || keys == nil || len(keys) != 0 {
		t.Fatalf("empty keys = %v,%v", keys, err)
	}
	assertValue(t, s, ScopeGlobal, "a", "keep", "true", globalRev)
	assertValue(t, s, ScopeLocal, "b", "keep", "false", otherRev)
	if n, err := s.Clear(testCtx, ScopeLocal, "a"); n != 0 || err != nil {
		t.Fatalf("empty Clear = %d,%v", n, err)
	}
}

func TestDurabilityPathsAndPermissions(t *testing.T) {
	name := "project #% 状態"
	if runtime.GOOS != "windows" {
		name += "?"
	}
	dir := filepath.Join(t.TempDir(), name)
	now := time.UnixMilli(123456)
	s := openTestStore(t, dir, Options{Now: func() time.Time { return now }})
	if s.Path() != filepath.Join(dir, DBName) || s.Dir() != dir {
		t.Fatalf("paths = %q,%q", s.Path(), s.Dir())
	}
	localRev := setTest(t, s, ScopeLocal, "s", "k", `{"a":1}`, nil)
	globalRev := setTest(t, s, ScopeGlobal, "p", "k", "null", nil)
	var updated int64
	if err := s.db.QueryRow("SELECT updated_at FROM kv_state WHERE scope = 'local'").Scan(&updated); err != nil || updated != now.UnixMilli() {
		t.Fatalf("timestamp = %d,%v", updated, err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{dir: 0o700, s.Path(): 0o600} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != want {
				t.Fatalf("%s mode = %o", path, info.Mode().Perm())
			}
		}
	}
	for pragma, want := range map[string]string{"journal_mode": "wal", "synchronous": "1", "busy_timeout": "5000", "foreign_keys": "1", "locking_mode": "normal"} {
		var got string
		if err := s.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Fatalf("%s = %q,%v", pragma, got, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestStore(t, dir, Options{})
	assertValue(t, reopened, ScopeLocal, "s", "k", `{"a":1}`, localRev)
	assertValue(t, reopened, ScopeGlobal, "p", "k", "null", globalRev)
	if rev := setTest(t, reopened, ScopeGlobal, "p", "new", "1", nil); rev <= globalRev {
		t.Fatalf("reopened rev = %d", rev)
	}
	if _, err := Open("", Options{}); err == nil {
		t.Fatal("empty directory accepted")
	}
}

func TestNewerSchemaUnchanged(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir, Options{})
	setTest(t, s, ScopeLocal, "s", "keep", "42", nil)
	if _, err := s.db.Exec("UPDATE meta SET value = '99' WHERE key = 'schema_version'"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(dir, Options{}); opened != nil || !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("Open = %v,%v", opened, err)
	}
	after, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("newer-schema database bytes changed")
	}
	db, err := sql.Open("sqlite", sqliteURI(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, value string
	if err := db.QueryRow("SELECT value FROM meta WHERE key = 'schema_version'").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT value_json FROM kv_state").Scan(&value); err != nil {
		t.Fatal(err)
	}
	if version != "99" || value != "42" {
		t.Fatalf("newer data = %q,%q", version, value)
	}
}

// retrySignalContext signals when the retry loop sees a real SQLite lock
// failure. The signal is observed while A still owns its write transaction.
type retrySignalContext struct {
	context.Context
	once  sync.Once
	busy  chan struct{}
	calls atomic.Int64
}

func (c *retrySignalContext) Err() error {
	// First Err gates entry. The next gates the retry after SQLITE_BUSY.
	if c.calls.Add(1) == 2 {
		c.once.Do(func() { close(c.busy) })
	}
	return c.Context.Err()
}

func TestCrossHandleImmediateContention(t *testing.T) {
	dir := t.TempDir()
	a := openTestStore(t, dir, Options{})
	b := openTestStore(t, dir, Options{})
	// First verify both production handles really use the shared-WAL timeout.
	for _, s := range []*Store{a, b} {
		var timeout int
		if err := s.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
			t.Fatalf("timeout=%d,%v", timeout, err)
		}
	}
	conn, err := a.db.Conn(testCtx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(testCtx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	release := func() {
		if _, err := conn.ExecContext(testCtx, "ROLLBACK"); err != nil {
			t.Error(err)
		}
	}
	var releaseOnce sync.Once
	defer releaseOnce.Do(release)
	// Zero timeout exposes SQLite's actual busy response as a deterministic retry
	// event; it avoids assuming scheduler speed or waiting five seconds for A.
	if _, err := b.db.Exec("PRAGMA busy_timeout=0"); err != nil {
		t.Fatal(err)
	}
	observed := &retrySignalContext{Context: testCtx, busy: make(chan struct{})}
	done := make(chan struct{})
	var setErr error
	go func() { defer close(done); _, setErr = b.Set(observed, ScopeGlobal, "p", "k", "1", nil) }()
	t.Cleanup(func() { releaseOnce.Do(release); wstestutil.WaitSignal(t, "contending writer cleanup", done) })
	wstestutil.WaitSignal(t, "SQLite busy retry after BEGIN IMMEDIATE", observed.busy)
	releaseOnce.Do(release)
	wstestutil.WaitSignal(t, "contending writer commits", done)
	if setErr != nil {
		t.Fatal(setErr)
	}
	assertValue(t, b, ScopeGlobal, "p", "k", "1", 1)
}

func TestConcurrentCASNoLostIncrements(t *testing.T) {
	dir := t.TempDir()
	stores := []*Store{openTestStore(t, dir, Options{}), openTestStore(t, dir, Options{})}
	setTest(t, stores[0], ScopeGlobal, "p", "n", "0", nil)
	const writers = 8
	const increments = 25
	start := make(chan struct{})
	done := make(chan struct{})
	errs := make(chan error, writers)
	var wg sync.WaitGroup
	for worker := 0; worker < writers; worker++ {
		wg.Add(1)
		go func(s *Store) {
			defer wg.Done()
			<-start
			for i := 0; i < increments; i++ {
				for {
					value, rev, found, err := s.Get(testCtx, ScopeGlobal, "p", "n")
					if err != nil || !found {
						errs <- fmt.Errorf("Get = %v,%v", found, err)
						return
					}
					n, err := strconv.Atoi(value)
					if err != nil {
						errs <- err
						return
					}
					_, err = s.Set(testCtx, ScopeGlobal, "p", "n", strconv.Itoa(n+1), &rev)
					if errors.Is(err, ErrCASConflict) {
						continue
					}
					if err != nil {
						errs <- err
						return
					}
					break
				}
			}
		}(stores[worker%len(stores)])
	}
	go func() { wg.Wait(); close(done) }()
	close(start)
	wstestutil.WaitSignal(t, "CAS writers complete", done)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	value, rev, found, err := stores[0].Get(testCtx, ScopeGlobal, "p", "n")
	if err != nil || !found || value != strconv.Itoa(writers*increments) || rev != writers*increments+1 {
		t.Fatalf("increments = %s,%d,%v,%v", value, rev, found, err)
	}
}

func TestCanceledTransactionRollsBack(t *testing.T) {
	s := openTestStore(t, t.TempDir(), Options{})
	first := setTest(t, s, ScopeGlobal, "p", "k", "0", nil)
	ctx, cancel := context.WithCancel(testCtx)
	err := s.write(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, "UPDATE kv_meta SET next_rev = next_rev + 1 WHERE name = 'rev'"); err != nil {
			return err
		}
		cancel()
		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write = %v", err)
	}
	if counter(t, s) != first {
		t.Fatal("canceled tx committed counter")
	}
	next := setTest(t, s, ScopeGlobal, "p", "k", "1", &first)
	if next != first+1 {
		t.Fatalf("next rev=%d", next)
	}
	canceled, cancel := context.WithCancel(testCtx)
	cancel()
	if _, err := s.Set(canceled, ScopeGlobal, "p", "k", "2", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPruneSessions(t *testing.T) {
	now := time.UnixMilli(1000)
	s := openTestStore(t, t.TempDir(), Options{Now: func() time.Time { return now }})
	revs := map[string]int64{}
	for _, id := range []string{"deleted", "orphan", "live", "failclosed", "boundary", "recent"} {
		if id == "boundary" {
			now = time.UnixMilli(2000)
		}
		if id == "recent" {
			now = time.UnixMilli(3000)
		}
		revs[id] = setTest(t, s, ScopeLocal, id, "k", "1", nil)
	}
	global := setTest(t, s, ScopeGlobal, "deleted", "k", "2", nil)
	globalOrphan := setTest(t, s, ScopeGlobal, "orphan", "k", "3", nil)
	// Callback can acquire writeMu: the discovery phase owns neither it nor a tx.
	n, err := s.PruneSessions(testCtx, []string{"", "deleted", "deleted", "missing"}, time.UnixMilli(2000), func(id string) bool {
		if !s.writeMu.TryLock() {
			t.Fatal("liveCheck called inside writeMu")
		}
		s.writeMu.Unlock()
		return id == "live" || id == "failclosed"
	})
	if err != nil || n != 2 {
		t.Fatalf("Prune = %d,%v", n, err)
	}
	assertAbsent(t, s, ScopeLocal, "deleted", "k")
	assertAbsent(t, s, ScopeLocal, "orphan", "k")
	for _, id := range []string{"live", "failclosed", "boundary", "recent"} {
		assertValue(t, s, ScopeLocal, id, "k", "1", revs[id])
	}
	assertValue(t, s, ScopeGlobal, "deleted", "k", "2", global)
	assertValue(t, s, ScopeGlobal, "orphan", "k", "3", globalOrphan)
	// Nil liveness is fail-closed even for every stale row.
	n, err = s.PruneSessions(testCtx, nil, time.UnixMilli(4000), nil)
	if err != nil || n != 0 {
		t.Fatalf("nil liveCheck = %d,%v", n, err)
	}
	for _, id := range []string{"live", "failclosed", "boundary", "recent"} {
		assertValue(t, s, ScopeLocal, id, "k", "1", revs[id])
	}
}

func TestPruneNoCandidatesNeverStartsWrite(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir, Options{})
	observer := openTestStore(t, dir, Options{})
	setTest(t, s, ScopeGlobal, "gone", "k", "0", nil)
	var before, after int64
	if err := observer.db.QueryRow("PRAGMA data_version").Scan(&before); err != nil {
		t.Fatal(err)
	}
	// A no-op prune must finish while writeMu is held, proving it never enters
	// the transaction path. Register release and join before any bounded wait.
	s.writeMu.Lock()
	var unlock sync.Once
	release := func() { unlock.Do(s.writeMu.Unlock) }
	done := make(chan struct{})
	var n int64
	var err error
	go func() {
		defer close(done)
		n, err = s.PruneSessions(testCtx, []string{"gone", "missing", ""}, time.UnixMilli(1), nil)
	}()
	t.Cleanup(func() { release(); wstestutil.WaitSignal(t, "no-op prune cleanup", done) })
	wstestutil.WaitSignal(t, "no-op prune completes without writeMu", done)
	release()
	if err != nil || n != 0 {
		t.Fatalf("Prune = %d,%v", n, err)
	}
	if err := observer.db.QueryRow("PRAGMA data_version").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("no-op prune changed data version %d -> %d", before, after)
	}
}

func TestPruneChunks(t *testing.T) {
	s := openTestStore(t, t.TempDir(), Options{})
	ids := make([]string, 503)
	for i := range ids {
		ids[i] = fmt.Sprintf("session-%d", i)
		setTest(t, s, ScopeLocal, ids[i], "k", "0", nil)
	}
	keep := setTest(t, s, ScopeGlobal, ids[0], "k", "1", nil)
	n, err := s.PruneSessions(testCtx, ids, time.Time{}, nil)
	if err != nil || n != int64(len(ids)) {
		t.Fatalf("chunk prune = %d,%v", n, err)
	}
	assertValue(t, s, ScopeGlobal, ids[0], "k", "1", keep)
}

func TestClosedStore(t *testing.T) {
	s := openTestStore(t, t.TempDir(), Options{})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.Get(testCtx, ScopeLocal, "s", "k"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := s.Set(testCtx, ScopeLocal, "s", "k", "1", nil); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := s.Delete(testCtx, ScopeLocal, "s", "k", nil); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := s.Keys(testCtx, ScopeLocal, "s", ""); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := s.Clear(testCtx, ScopeLocal, "s"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := s.PruneSessions(testCtx, nil, time.Time{}, nil); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestSharedWALBusyTimeoutWaitsForWriter(t *testing.T) {
	dir := t.TempDir()
	a := openTestStore(t, dir, Options{})
	b := openTestStore(t, dir, Options{})
	conn, err := a.db.Conn(testCtx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(testCtx, "BEGIN IMMEDIATE"); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			if _, err := conn.ExecContext(testCtx, "COMMIT"); err != nil {
				t.Error(err)
			}
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	defer release()
	done := make(chan struct{})
	var setErr error
	go func() { defer close(done); _, setErr = b.Set(testCtx, ScopeGlobal, "p", "k", "1", nil) }()
	t.Cleanup(func() { release(); wstestutil.WaitSignal(t, "busy-timeout writer cleanup", done) })
	// The pinned connection is in use by B's write attempt while A still owns
	// BEGIN IMMEDIATE. B cannot commit until A releases that transaction.
	wstestutil.Wait(t, "second writer pins its connection", func() (bool, string) {
		stats := b.db.Stats()
		return stats.InUse == 1, fmt.Sprintf("B connections in use=%d", stats.InUse)
	})
	release()
	wstestutil.WaitSignal(t, "shared WAL writer commits after release", done)
	if setErr != nil {
		t.Fatal(setErr)
	}
	assertValue(t, b, ScopeGlobal, "p", "k", "1", 1)
}

func TestCloseWaitsForInFlightSet(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	s := openTestStore(t, t.TempDir(), Options{Now: func() time.Time {
		close(entered)
		<-release
		return time.UnixMilli(1)
	}})
	setDone := make(chan struct{})
	closeDone := make(chan struct{})
	var setErr, closeErr error
	go func() { defer close(setDone); _, setErr = s.Set(testCtx, ScopeLocal, "s", "k", "1", nil) }()
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "in-flight Set cleanup", setDone)
		wstestutil.WaitSignal(t, "Close cleanup", closeDone)
	})
	wstestutil.WaitSignal(t, "Set enters timestamp callback inside transaction", entered)
	go func() { defer close(closeDone); closeErr = s.Close() }()
	// The active Set owns mu.RLock until its transaction finishes.
	if s.mu.TryLock() {
		s.mu.Unlock()
		t.Error("in-flight Set did not hold lifecycle lock")
	}
	unblock()
	wstestutil.WaitSignal(t, "Set finishes", setDone)
	wstestutil.WaitSignal(t, "Close waits then finishes", closeDone)
	if setErr != nil || closeErr != nil {
		t.Fatalf("Set=%v,Close=%v", setErr, closeErr)
	}
	reopened := openTestStore(t, s.Dir(), Options{})
	assertValue(t, reopened, ScopeLocal, "s", "k", "1", 1)
}

func TestNewerDeleteJournalSchemaUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, DBName)
	db, err := sql.Open("sqlite", sqliteURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL); INSERT INTO meta VALUES('schema_version', '99')"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := Open(dir, Options{}); s != nil || !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("newer DELETE-mode Open=%v,%v", s, err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("rejection changed DELETE journal database")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("rejection created %s: %v", suffix, err)
		}
	}
}

func TestOpenReadOnlyZeroWritesAndMutationsRejected(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "absent")
	if s, err := OpenReadOnly(missingDir); s != nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing OpenReadOnly=%v,%v", s, err)
	}
	if _, err := os.Stat(missingDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("OpenReadOnly created missing dir: %v", err)
	}

	dir := t.TempDir()
	seed, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Set(testCtx, ScopeGlobal, ScopeGlobal, "shared", `{"v":7}`, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Set(testCtx, ScopeLocal, "sess-1", "cursor", `42`, nil); err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(dir, DBName)
	beforeBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeDBInfo, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeDirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}

	ro, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	assertValue(t, ro, ScopeGlobal, ScopeGlobal, "shared", `{"v":7}`, 1)
	assertValue(t, ro, ScopeLocal, "sess-1", "cursor", `42`, 2)
	keys, err := ro.Keys(testCtx, ScopeGlobal, ScopeGlobal, "")
	if err != nil || !reflect.DeepEqual(keys, []string{"shared"}) {
		t.Fatalf("Keys=%v,%v", keys, err)
	}
	if _, err := ro.Set(testCtx, ScopeGlobal, ScopeGlobal, "x", "1", nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Set err=%v", err)
	}
	if _, err := ro.Delete(testCtx, ScopeGlobal, ScopeGlobal, "shared", nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Delete err=%v", err)
	}
	if _, err := ro.Clear(testCtx, ScopeLocal, "sess-1"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Clear err=%v", err)
	}
	if _, err := ro.PruneSessions(testCtx, []string{"sess-1"}, time.Now(), nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("PruneSessions err=%v", err)
	}
	if err := ro.Close(); err != nil {
		t.Fatal(err)
	}

	afterBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	afterDBInfo, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	afterDirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforeBytes, afterBytes) ||
		!beforeDBInfo.ModTime().Equal(afterDBInfo.ModTime()) ||
		!beforeDirInfo.ModTime().Equal(afterDirInfo.ModTime()) {
		t.Fatal("OpenReadOnly modified closed database or directory metadata")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dbPath + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("OpenReadOnly created %s: %v", suffix, err)
		}
	}

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		t.Cleanup(func() {
			_ = os.Chmod(dir, 0o700)
			_ = os.Chmod(dbPath, 0o600)
		})
		if err := os.Chmod(dbPath, 0o400); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		roLocked, err := OpenReadOnly(dir)
		if err != nil {
			t.Fatalf("OpenReadOnly on read-only path: %v", err)
		}
		assertValue(t, roLocked, ScopeGlobal, ScopeGlobal, "shared", `{"v":7}`, 1)
		if err := roLocked.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dbPath, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// While a live writer holds WAL open, OpenReadOnly must see uncommitted-to-main WAL writes.
	writer := openTestStore(t, dir, Options{})
	if _, err := writer.Set(testCtx, ScopeGlobal, ScopeGlobal, "live_wal", `"fresh"`, nil); err != nil {
		t.Fatal(err)
	}
	roLive, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatalf("OpenReadOnly with live WAL: %v", err)
	}
	defer roLive.Close()
	assertValue(t, roLive, ScopeGlobal, ScopeGlobal, "live_wal", `"fresh"`, 3)
}

func TestOpenReadOnlyRejectsNewerSchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, DBName)
	db, err := sql.Open("sqlite", sqliteURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL); INSERT INTO meta VALUES('schema_version', '99')"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err := OpenReadOnly(dir); s != nil || !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("OpenReadOnly newer schema=%v,%v", s, err)
	}
}
