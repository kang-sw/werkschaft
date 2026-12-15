package wsdostate

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func sessionGCRegistry(t *testing.T) *DoStateStores {
	t.Helper()
	r := NewDoStateStores(Options{})
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func sessionGCRow(t *testing.T, s *Store, scope, id, key string, stamp int64) {
	t.Helper()
	setTest(t, s, scope, id, key, "1", nil)
	if _, err := s.db.Exec("UPDATE kv_state SET updated_at=? WHERE scope=? AND scope_id=? AND key=?", stamp, scope, id, key); err != nil {
		t.Fatal(err)
	}
}

func TestSessionGCChunkBoundaries(t *testing.T) {
	for _, action := range []string{"progress", "refresh", "schema", "cancel"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			r := sessionGCRegistry(t)
			s, err := r.GetOrOpen(dir)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 300; i++ {
				sessionGCRow(t, s, ScopeLocal, "large", fmt.Sprintf("k%03d", i), int64(i+1))
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			chunks := 0
			n, err := r.pruneLocalSessions(ctx, dir, []LocalSessionAge{{Key: "large", UpdatedMS: 300}}, func() {
				chunks++
				// This synchronous foreground operation is the causal barrier:
				// it needs both the released connection and write mutex.
				sessionGCRow(t, s, ScopeGlobal, "foreground", "a", 1)
				var timeout int
				if err := s.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
					t.Fatalf("timeout = %d, %v", timeout, err)
				}
				if chunks != 1 {
					return
				}
				switch action {
				case "refresh":
					sessionGCRow(t, s, ScopeLocal, "large", "fresh", 999)
				case "schema":
					if _, err := s.db.Exec("UPDATE meta SET value=? WHERE key='schema_version'", fmt.Sprint(SchemaVersion+1)); err != nil {
						t.Fatal(err)
					}
				case "cancel":
					cancel()
				}
			})
			want := int64(32)
			if action == "progress" {
				want = 256
			}
			if n != want {
				t.Fatalf("removed %d, want %d", n, want)
			}
			switch action {
			case "schema":
				if !errors.Is(err, ErrNewerSchema) {
					t.Fatal(err)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
			}
			if action == "progress" {
				page, err := r.LocalSessionPage(testCtx, dir, "", 64)
				if err != nil || len(page) != 1 || page[0].UpdatedMS != 300 {
					t.Fatalf("page: %v, %v", page, err)
				}
				n, err = r.PruneLocalSessions(testCtx, dir, page)
				if err != nil || n != 44 {
					t.Fatalf("wrap = %d, %v", n, err)
				}
			}
		})
	}
}

func TestSessionGCContendedWriterAndTimeout(t *testing.T) {
	dir := t.TempDir()
	r := sessionGCRegistry(t)
	s, err := r.GetOrOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessionGCRow(t, s, ScopeLocal, "keep", "a", 10)
	approved := []LocalSessionAge{{Key: "keep", UpdatedMS: 10}}
	s.writeMu.Lock()
	n, err := r.PruneLocalSessions(testCtx, dir, approved)
	s.writeMu.Unlock()
	if n != 0 || err != nil {
		t.Fatalf("contended = %d, %v", n, err)
	}
	other, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, DBName)))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer other.Exec("ROLLBACK")
	n, err = r.PruneLocalSessions(testCtx, dir, approved)
	if n != 0 || err == nil {
		t.Fatalf("external contention = %d, %v", n, err)
	}
	var timeout int
	if err := s.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatalf("restored timeout = %d, %v", timeout, err)
	}
	assertValue(t, s, ScopeLocal, "keep", "a", "1", 1)
}

func TestSessionGCColdSparsePage(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir, Options{})
	var approved []LocalSessionAge
	for i := 0; i < 64; i++ {
		id := fmt.Sprintf("s%03d", i)
		sessionGCRow(t, s, ScopeLocal, id, "a", 1)
		approved = append(approved, LocalSessionAge{Key: id, UpdatedMS: 1})
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	r := sessionGCRegistry(t)
	chunks := 0
	n, err := r.pruneLocalSessions(testCtx, dir, approved, func() {
		chunks++
		if r.Opening(dir) || r.Existing(dir) != nil {
			t.Fatal("cold resources retained between chunks")
		}
		// A foreground open can reserve this project at the chunk boundary.
		foreground, release, err := r.localMaintenanceStore(testCtx, dir, false)
		if err != nil || foreground == nil {
			t.Fatalf("foreground open: %v", err)
		}
		release()
	})
	if err != nil || n != 64 || chunks > 3 {
		t.Fatalf("sparse page = %d rows, %d chunks, %v", n, chunks, err)
	}
}

func TestSessionGCBoundedCursor(t *testing.T) {
	dir := t.TempDir()
	r := sessionGCRegistry(t)
	s, err := r.GetOrOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 137; i++ {
		sessionGCRow(t, s, ScopeLocal, fmt.Sprintf("s%03d", i), "a", int64(i))
	}
	sessionGCRow(t, s, ScopeLocal, "s000", "b", 999)
	sessionGCRow(t, s, ScopeGlobal, "global", "a", 1)
	for _, limit := range []int{0, -1, 100, 64, 7} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			after := ""
			count := 0
			bound := limit
			if bound <= 0 || bound > 64 {
				bound = 64
			}
			for {
				page, err := r.LocalSessionPage(testCtx, dir, after, limit)
				if err != nil {
					t.Fatal(err)
				}
				wantSize := min(bound, 137-count)
				if len(page) != wantSize {
					t.Fatalf("page length %d; want %d", len(page), wantSize)
				}
				if len(page) == 0 {
					break
				}
				for _, age := range page {
					want := fmt.Sprintf("s%03d", count)
					stamp := int64(count)
					if count == 0 {
						stamp = 999
					}
					if age.Key != want || age.UpdatedMS != stamp {
						t.Fatalf("row %d = %+v", count, age)
					}
					count++
				}
				after = page[len(page)-1].Key
				if count > 137 {
					t.Fatal("cursor repeated rows")
				}
			}
			if count != 137 {
				t.Fatalf("visited %d scopes", count)
			}
		})
	}
}

func TestSessionGCPruneRechecksAndPreservesGlobals(t *testing.T) {
	dir := t.TempDir()
	r := sessionGCRegistry(t)
	s, err := r.GetOrOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessionGCRow(t, s, ScopeLocal, "changed", "a", 10)
	sessionGCRow(t, s, ScopeLocal, "expired", "a", 10)
	sessionGCRow(t, s, ScopeLocal, "expired", "b", 20)
	sessionGCRow(t, s, ScopeGlobal, "expired", "a", 20)
	page, err := r.LocalSessionPage(testCtx, dir, "", 64)
	if err != nil {
		t.Fatal(err)
	}
	sessionGCRow(t, s, ScopeLocal, "changed", "b", 30)
	n, err := r.PruneLocalSessions(testCtx, dir, page)
	if err != nil || n != 2 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	assertValue(t, s, ScopeLocal, "changed", "a", "1", 1)
	assertAbsent(t, s, ScopeLocal, "expired", "a")
	assertAbsent(t, s, ScopeLocal, "expired", "b")
	if keys, err := s.Keys(testCtx, ScopeGlobal, "expired", ""); err != nil || len(keys) != 1 {
		t.Fatalf("globals = %v, %v", keys, err)
	}
	n, err = r.PruneLocalSessions(testCtx, dir, page)
	if err != nil || n != 0 {
		t.Fatalf("repeat prune = %d, %v", n, err)
	}
	if r.Existing(dir) != s {
		t.Fatal("warm handle replaced")
	}
	if err := s.db.Ping(); err != nil {
		t.Fatalf("warm handle closed: %v", err)
	}
}

func TestSessionGCColdNoCreate(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprint(existing), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "project")
			r := sessionGCRegistry(t)
			if existing {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			page, err := r.LocalSessionPage(testCtx, dir, "", 1)
			if err != nil || len(page) != 0 {
				t.Fatalf("page = %v, %v", page, err)
			}
			for _, approved := range [][]LocalSessionAge{nil, {{Key: "gone", UpdatedMS: 1}}} {
				n, err := r.PruneLocalSessions(testCtx, dir, approved)
				if err != nil || n != 0 {
					t.Fatalf("prune = %d, %v", n, err)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, DBName)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("database created: %v", err)
			}
			if !existing {
				if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("directory created: %v", err)
				}
			}
			if r.Existing(dir) != nil || r.Opening(dir) {
				t.Fatal("cold handle/reservation retained")
			}
		})
	}
}

func TestSessionGCColdReadDoesNotMigrate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, DBName)
	db, err := sql.Open("sqlite", sqliteURI(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)", "INSERT INTO meta VALUES ('schema_version','0')"} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := sessionGCRegistry(t)
	for i := 0; i < 2; i++ {
		page, err := r.LocalSessionPage(testCtx, dir, "", 64)
		if err != nil || len(page) != 0 {
			t.Fatalf("page = %v, %v", page, err)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := func(entries []os.DirEntry) []string {
		var out []string
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	if !bytes.Equal(before, after) || !reflect.DeepEqual(names(entries), names(current)) {
		t.Fatal("cold read changed database or sidecars")
	}
	if r.Existing(dir) != nil || r.Opening(dir) {
		t.Fatal("cold read retained handle")
	}
}

func TestSessionGCColdDeleteReleasesHandle(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir, Options{})
	sessionGCRow(t, s, ScopeLocal, "expired", "a", 10)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	r := sessionGCRegistry(t)
	page, err := r.LocalSessionPage(testCtx, dir, "", 64)
	if err != nil {
		t.Fatal(err)
	}
	n, err := r.PruneLocalSessions(testCtx, dir, page)
	if err != nil || n != 1 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	if r.Existing(dir) != nil || r.Opening(dir) {
		t.Fatal("cold delete retained handle")
	}
	reopened := openTestStore(t, dir, Options{})
	assertAbsent(t, reopened, ScopeLocal, "expired", "a")
}

func TestSessionGCRegistryGuards(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(fmt.Sprint(closed), func(t *testing.T) {
			dir := t.TempDir()
			r := sessionGCRegistry(t)
			if closed {
				if err := r.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				r.opening[dir] = &openCall{done: make(chan struct{})}
				defer delete(r.opening, dir)
			}
			page, err := r.LocalSessionPage(testCtx, dir, "", 1)
			if closed {
				if !errors.Is(err, ErrClosed) {
					t.Fatalf("page error = %v", err)
				}
			} else if err != nil || len(page) != 0 {
				t.Fatalf("page = %v, %v", page, err)
			}
			n, err := r.PruneLocalSessions(testCtx, dir, []LocalSessionAge{{Key: "a", UpdatedMS: 1}})
			if closed {
				if !errors.Is(err, ErrClosed) {
					t.Fatalf("prune error = %v", err)
				}
			} else if err != nil || n != 0 {
				t.Fatalf("prune = %d, %v", n, err)
			}
			if _, err := os.Stat(filepath.Join(dir, DBName)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("guard created database: %v", err)
			}
		})
	}
}

func TestSessionGCCancellationAndNewerSchema(t *testing.T) {
	for _, cold := range []bool{false, true} {
		for _, cancelled := range []bool{false, true} {
			t.Run(fmt.Sprintf("cold=%v/cancelled=%v", cold, cancelled), func(t *testing.T) {
				dir := t.TempDir()
				r := sessionGCRegistry(t)
				s, err := r.GetOrOpen(dir)
				if err != nil {
					t.Fatal(err)
				}
				sessionGCRow(t, s, ScopeLocal, "keep", "a", 10)
				ctx := context.Background()
				want := ErrNewerSchema
				if cancelled {
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					cancel()
					want = context.Canceled
				} else {
					if _, err := s.db.Exec("UPDATE meta SET value=? WHERE key='schema_version'", fmt.Sprint(SchemaVersion+1)); err != nil {
						t.Fatal(err)
					}
				}
				if cold {
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
					r = sessionGCRegistry(t)
				}
				_, err = r.LocalSessionPage(ctx, dir, "", 64)
				// A warm page is a read-only sample; the version fence is required on deletion.
				if !cold && !cancelled && err != nil {
					t.Fatalf("warm page: %v", err)
				}
				if (cold || cancelled) && !errors.Is(err, want) {
					t.Fatalf("page error = %v; want %v", err, want)
				}
				n, err := r.PruneLocalSessions(ctx, dir, []LocalSessionAge{{Key: "keep", UpdatedMS: 10}})
				if n != 0 || !errors.Is(err, want) {
					t.Fatalf("prune = %d, %v; want %v", n, err, want)
				}
				db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, DBName))+"?mode=ro")
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				var count int
				if err := db.QueryRow("SELECT COUNT(*) FROM kv_state WHERE scope='local' AND scope_id='keep'").Scan(&count); err != nil || count != 1 {
					t.Fatalf("retained rows = %d, %v", count, err)
				}
			})
		}
	}
}

func TestSessionGCReplacementIdentity(t *testing.T) {
	for _, component := range []string{"root", "project", "db"} {
		for _, boundary := range []string{"sample", "chunk", "keyed"} {
			t.Run(component+"/"+boundary, func(t *testing.T) {
				base := t.TempDir()
				root := filepath.Join(base, "root")
				dir := filepath.Join(root, "project")
				replacement := filepath.Join(base, "replacement")
				seed := func(path string) {
					t.Helper()
					s := openTestStore(t, path, Options{})
					for i := 0; i < 70; i++ {
						sessionGCRow(t, s, ScopeLocal, "expired", fmt.Sprintf("k%03d", i), 10)
					}
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
				}
				seed(dir)
				replacementDir := replacement
				if component == "root" {
					replacementDir = filepath.Join(replacement, "project")
				}
				seed(replacementDir)
				r := sessionGCRegistry(t)
				page, err := r.LocalSessionPage(testCtx, dir, "", 64)
				if err != nil || len(page) != 1 {
					t.Fatalf("sample = %v, %v", page, err)
				}
				if boundary == "keyed" {
					page = []LocalSessionAge{{Key: "expired", UpdatedMS: 10}}
				}
				swap := func() {
					t.Helper()
					if r.Opening(dir) || r.Existing(dir) != nil {
						t.Fatal("cold resources retained")
					}
					old, fresh := dir, replacementDir
					if component == "root" {
						old, fresh = root, replacement
					}
					if component == "db" {
						old, fresh = filepath.Join(dir, DBName), filepath.Join(replacementDir, DBName)
					}
					if err := os.Rename(old, old+"-original"); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(fresh, old); err != nil {
						t.Fatal(err)
					}
				}
				chunks := 0
				var between func()
				want := int64(0)
				if boundary == "sample" {
					swap()
				} else {
					want = 32
					between = func() {
						chunks++
						if chunks == 1 {
							swap()
						}
					}
				}
				n, err := r.pruneLocalSessions(testCtx, dir, page, between)
				if err != nil || n != want {
					t.Fatalf("pruned = %d, %v; want %d", n, err, want)
				}
				if boundary != "sample" && chunks != 1 {
					t.Fatalf("chunks = %d", chunks)
				}
				db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, DBName))+"?mode=ro")
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				var count int
				var stamp int64
				if err := db.QueryRow("SELECT COUNT(*), MAX(updated_at) FROM kv_state WHERE scope = 'local' AND scope_id = 'expired'").Scan(&count, &stamp); err != nil || count != 70 || stamp != 10 {
					t.Fatalf("replacement = %d rows, stamp %d, %v", count, stamp, err)
				}
			})
		}
	}
}

func TestSessionGCSymlinkIdentity(t *testing.T) {
	for _, component := range []string{"root", "project", "db"} {
		t.Run(component, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "root")
			dir := filepath.Join(root, "project")
			s := openTestStore(t, dir, Options{})
			sessionGCRow(t, s, ScopeLocal, "keep", "a", 10)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			r := sessionGCRegistry(t)
			page, err := r.LocalSessionPage(testCtx, dir, "", 64)
			if err != nil || len(page) != 1 {
				t.Fatalf("sample = %v, %v", page, err)
			}
			path := dir
			if component == "root" {
				path = root
			}
			if component == "db" {
				path = filepath.Join(dir, DBName)
			}
			target := path + "-target"
			if err := os.Rename(path, target); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			sampled, err := r.LocalSessionPage(testCtx, dir, "", 64)
			if err != nil || len(sampled) != 0 {
				t.Fatalf("symlink sample = %v, %v", sampled, err)
			}
			for _, approved := range [][]LocalSessionAge{page, {{Key: "keep", UpdatedMS: 10}}} {
				n, err := r.PruneLocalSessions(testCtx, dir, approved)
				if err != nil || n != 0 {
					t.Fatalf("symlink prune = %d, %v", n, err)
				}
			}
			if r.Existing(dir) != nil || r.Opening(dir) {
				t.Fatal("resources retained")
			}
		})
	}
}
