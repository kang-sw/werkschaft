package wsdashboard

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// boundDir registers cleanup of every cache row and fill token under dir.
func boundDir(t *testing.T, dir string) string {
	t.Helper()
	t.Cleanup(func() { pruneRegistrationCache(filepath.Join(dir, sessionsDirName), nil) })
	return dir
}

// cachedIDs lists the sessions of dir the registration cache holds a row for.
func cachedIDs(dir string) []string {
	prefix := filepath.Join(dir, sessionsDirName) + string(filepath.Separator)
	registrationCache.mu.Lock()
	defer registrationCache.mu.Unlock()
	ids := []string{}
	for path := range registrationCache.entries {
		if strings.HasPrefix(path, prefix) {
			ids = append(ids, filepath.Base(filepath.Dir(path)))
		}
	}
	slices.Sort(ids)
	return ids
}

func wantCached(t *testing.T, dir string, want ...string) {
	t.Helper()
	if got := cachedIDs(dir); !slices.Equal(got, want) {
		t.Fatalf("cached rows=%v, want %v", got, want)
	}
}

// cacheRows writes and point-reads each row so the cache holds it.
func cacheRows(t *testing.T, dir string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		shadowOK(t, WriteRegistration(dir, Registration{ReplyID: id, Project: "/p"}))
		_, err := ReadRegistrationFresh(dir, id)
		shadowOK(t, err)
	}
}

// seedRow plants a cache row without a file, so only an explicit forget or a
// full scan can remove it.
func seedRow(dir, id string) {
	path := RegistrationPath(dir, id)
	_, _, fill := beginRegistrationRead(path, time.Now(), 0)
	cacheRegistration(path, registrationCacheEntry{reg: Registration{ReplyID: id}}, fill)
	finishRegistrationRead(path, fill)
}

func writeExpired(t *testing.T, dir, id string, now time.Time) {
	t.Helper()
	old := now.Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	shadowOK(t, WriteRegistration(dir, Registration{ReplyID: id, RegisteredAt: old, EndedAt: old}))
	_, err := ReadRegistrationFresh(dir, id)
	shadowOK(t, err)
}

func TestRegistrationCachePruneRegistrationsForgets(t *testing.T) {
	dir, now := boundDir(t, t.TempDir()), time.Now()
	writeExpired(t, dir, "expired", now)
	cacheRows(t, dir, "kept")
	backdateRegistration(t, SessionDir(dir, "kept"), now)
	wantCached(t, dir, "expired", "kept")
	if n := PruneRegistrations(dir, now, 24*time.Hour); n != 1 {
		t.Fatalf("pruned=%d", n)
	}
	wantCached(t, dir, "kept")
}

func TestRegistrationCachePruneWithForgets(t *testing.T) {
	for _, tc := range []struct {
		name        string
		after, fail bool
	}{{"nil-callback", false, false}, {"callback", true, false}, {"partial-removal", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir, now := boundDir(t, t.TempDir()), time.Now()
			writeExpired(t, dir, "expired", now)
			if tc.fail {
				original := removeSessionDir
				t.Cleanup(func() { removeSessionDir = original })
				removeSessionDir = func(string) error { return errors.New("locked by fixture") }
			}
			calls := 0
			var after func(string, bool)
			if tc.after {
				after = func(string, bool) { calls++ }
			}
			lookup := func(string) (agentRecordEnd, bool) { return agentRecordEnd{}, false }
			n := pruneRegistrationsWith(dir, now, 24*time.Hour, lookup, nil, after)
			want := 1
			if tc.fail {
				want = 0
			}
			if n != want || tc.after && calls != want {
				t.Fatalf("pruned=%d callbacks=%d, want %d", n, calls, want)
			}
			wantCached(t, dir)
		})
	}
}

func TestRegistrationCacheRemoveAndNotifyForget(t *testing.T) {
	dir := boundDir(t, t.TempDir())
	cacheRows(t, dir, "removed", "notified")
	shadowOK(t, RemoveRegistration(dir, "removed"))
	wantCached(t, dir, "notified")
	// The file stays, so only the notification can drop the row.
	notifyRegistration(dir, "notified", nil)
	wantCached(t, dir)
}

func TestRegistrationCacheChildGCExpiryForgets(t *testing.T) {
	f, _, reg := closedGCChild(t)
	boundDir(t, f.d.dir)
	f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
	f.d.childGC.probe = func(string) func() bool { return func() bool { return true } }
	_, err := ReadRegistrationFresh(f.d.dir, reg.ReplyID)
	shadowOK(t, err)
	wantCached(t, f.d.dir, reg.ReplyID)
	n, err := f.d.pruneClosedChildren(context.Background(), f.now)
	shadowOK(t, err)
	if n != 1 {
		t.Fatalf("removed=%d", n)
	}
	wantCached(t, f.d.dir)
}

func TestRegistrationCacheChildGCGoneForgets(t *testing.T) {
	f := childPageFixture(t)
	boundDir(t, f.d.dir)
	f.row.ExpiryClass = "closed_subagent"
	f.putRow(t)
	id := f.row.ReplyID
	f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{id: true} }
	seedRow(f.d.dir, id)
	wantCached(t, f.d.dir, id)
	n, err := f.d.pruneClosedChildren(context.Background(), f.now)
	shadowOK(t, err)
	if n != 1 {
		t.Fatalf("removed=%d", n)
	}
	wantCached(t, f.d.dir)
}

func TestRegistrationCacheIndexPurgeForgets(t *testing.T) {
	dir := boundDir(t, t.TempDir())
	x := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource()})
	t.Cleanup(x.Close)
	cacheRows(t, dir, "purged")
	wantCached(t, dir, "purged")
	shadowOK(t, x.purge("purged"))
	wantCached(t, dir)
}

func TestRegistrationCacheSessionDropForgets(t *testing.T) {
	dir := boundDir(t, t.TempDir())
	stats := &streamStats{}
	d := &Daemon{dir: dir, log: io.Discard, stats: stats, broker: newBroker(stats)}
	d.index = NewIndex(IndexOptions{Dir: dir, Source: newFakeSource()})
	t.Cleanup(d.index.Close)
	seedRow(dir, "dropped")
	wantCached(t, dir, "dropped")
	d.sessionChanged("dropped")
	wantCached(t, dir)
}

func TestRegistrationCacheArchiveForgetForgets(t *testing.T) {
	dir := boundDir(t, t.TempDir())
	seedRow(dir, "archived")
	(&sessionArchive{dir: dir}).forget("archived")
	wantCached(t, dir)
}

func TestRegistrationCacheFullScanPrunes(t *testing.T) {
	dir := boundDir(t, t.TempDir())
	sessions := filepath.Join(dir, sessionsDirName)
	cacheRows(t, dir, "external", "stays")
	shadowOK(t, os.RemoveAll(SessionDir(dir, "external")))
	wantCached(t, dir, "external", "stays")
	scan := func() {
		t.Helper()
		_, err := ReadRegistrations(dir)
		shadowOK(t, err)
	}
	scan()
	wantCached(t, dir, "stays")

	shadowOK(t, os.RemoveAll(SessionDir(dir, "stays")))
	seedRow(dir, "other")
	scan() // sessions/ is empty
	wantCached(t, dir)

	seedRow(dir, "stays")
	shadowOK(t, os.RemoveAll(sessions))
	scan() // sessions/ is gone
	wantCached(t, dir)
}

func TestRegistrationCacheScanIsolatesStateDirs(t *testing.T) {
	base := t.TempDir()
	a, b := boundDir(t, filepath.Join(base, "state")), boundDir(t, filepath.Join(base, "state2"))
	cacheRows(t, b, "neighbor")
	path := RegistrationPath(b, "pending")
	_, _, fill := beginRegistrationRead(path, time.Now(), 0)
	defer finishRegistrationRead(path, fill)
	for _, state := range []string{"missing", "empty"} {
		if state == "empty" {
			shadowOK(t, os.MkdirAll(filepath.Join(a, sessionsDirName), 0o755))
		}
		seedRow(a, "stale")
		_, err := ReadRegistrations(a)
		shadowOK(t, err)
		wantCached(t, a)
		wantCached(t, b, "neighbor")
		registrationCache.mu.Lock()
		active := registrationCache.fills[path]
		registrationCache.mu.Unlock()
		if active != fill {
			t.Fatalf("%s scan detached another state dir's fill", state)
		}
	}
}

func TestRegistrationCacheReadDirErrorPreservesRows(t *testing.T) {
	dir := boundDir(t, t.TempDir())
	sessions := filepath.Join(dir, sessionsDirName)
	cacheRows(t, dir, "held")
	shadowOK(t, os.RemoveAll(sessions))
	shadowOK(t, os.WriteFile(sessions, nil, 0o644))
	if _, err := ReadRegistrations(dir); err == nil {
		t.Fatal("listing a regular file succeeded")
	}
	wantCached(t, dir, "held")
}

func TestRegistrationCachePointReadsNeverPrune(t *testing.T) {
	dir := boundDir(t, t.TempDir())
	seedRow(dir, "unrelated")
	cacheRows(t, dir, "present")
	_, err := ReadRegistration(dir, "present")
	shadowOK(t, err)
	for _, read := range []func(string, string) (Registration, error){ReadRegistration, ReadRegistrationFresh} {
		if _, err := read(dir, "absent"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing row: %v", err)
		}
	}
	wantCached(t, dir, "present", "unrelated")
}

func TestRegistrationCacheScanFencesUnseenFills(t *testing.T) {
	dir, other := boundDir(t, t.TempDir()), boundDir(t, t.TempDir())
	shadowOK(t, WriteRegistration(dir, Registration{ReplyID: "seen", Project: "/p"}))
	paths := []string{RegistrationPath(dir, "unseen"), RegistrationPath(dir, "seen"), RegistrationPath(other, "elsewhere")}
	fills := make([]*registrationFill, len(paths))
	for i, path := range paths {
		_, _, fills[i] = beginRegistrationRead(path, time.Now(), 0)
	}
	_, err := ReadRegistrations(dir)
	shadowOK(t, err)
	for i, path := range paths {
		cacheRegistration(path, registrationCacheEntry{reg: Registration{Project: "late"}}, fills[i])
		registrationCache.mu.Lock()
		entry, cached := registrationCache.entries[path]
		active := registrationCache.fills[path]
		registrationCache.mu.Unlock()
		if i == 0 {
			if cached || active != nil {
				t.Fatal("unseen path published through a detached fill")
			}
		} else if !cached || entry.reg.Project != "late" || active != fills[i] {
			t.Fatalf("%s lost its live fill", path)
		}
	}
	for i, path := range paths {
		finishRegistrationRead(path, fills[i])
	}
	wantNoFills(t, dir, other)
}

func wantNoFills(t *testing.T, dirs ...string) {
	t.Helper()
	registrationCache.mu.Lock()
	defer registrationCache.mu.Unlock()
	for path := range registrationCache.fills {
		for _, dir := range dirs {
			if strings.HasPrefix(path, dir+string(filepath.Separator)) {
				t.Errorf("leaked fill token: %s", path)
			}
		}
	}
}

func TestRegistrationCacheConcurrentScansAndWrites(t *testing.T) {
	dirs := []string{boundDir(t, t.TempDir()), boundDir(t, t.TempDir())}
	ids := []string{"one", "two", "three"}
	start := make(chan struct{})
	var wg sync.WaitGroup
	run := func(op func(i int)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := range 60 {
				op(i)
			}
		}()
	}
	// Windows refuses to replace or remove a file a reader holds open.
	mutated := func(err error) {
		if err != nil && runtime.GOOS != "windows" {
			t.Error(err)
		}
	}
	for _, dir := range dirs {
		run(func(int) {
			if _, err := ReadRegistrations(dir); err != nil {
				t.Error(err)
			}
		})
		run(func(i int) { _, _ = ReadRegistration(dir, ids[i%len(ids)]) })
		run(func(i int) { mutated(WriteRegistration(dir, Registration{ReplyID: ids[i%len(ids)]})) })
		run(func(i int) { mutated(RemoveRegistration(dir, ids[(i+1)%len(ids)])) })
	}
	close(start)
	wg.Wait()
	for _, dir := range dirs {
		shadowOK(t, os.RemoveAll(filepath.Join(dir, sessionsDirName)))
		cacheRows(t, dir, "final")
		seedRow(dir, "stale")
		_, err := ReadRegistrations(dir)
		shadowOK(t, err)
		wantCached(t, dir, "final")
	}
	wantNoFills(t, dirs...)
}

func TestRegistrationCachePruneAddsNoFileIO(t *testing.T) {
	dir := boundDir(t, t.TempDir())
	old := time.Unix(946684800, 0)
	for _, id := range []string{"settleda", "settledb"} {
		shadowOK(t, WriteRegistration(dir, Registration{ReplyID: id, EndedAt: old.UTC().Format(time.RFC3339)}))
		backdateRegistration(t, RegistrationPath(dir, id), old)
		backdateRegistration(t, SessionDir(dir, id), old)
	}
	scan := func() {
		t.Helper()
		regs, err := ReadRegistrations(dir)
		shadowOK(t, err)
		if len(regs) != 2 {
			t.Fatalf("rows=%d", len(regs))
		}
	}
	scan()
	seedRow(dir, "stale")
	before := wsstate.FileIOCounters()["file_io_total"]
	pruneRegistrationCache(filepath.Join(dir, sessionsDirName), map[string]struct{}{
		RegistrationPath(dir, "settleda"): {}, RegistrationPath(dir, "settledb"): {},
	})
	if n := wsstate.FileIOCounters()["file_io_total"] - before; n != 0 {
		t.Fatalf("prune made %d file operations", n)
	}
	wantCached(t, dir, "settleda", "settledb")
	stats, reads := registryIO("stat"), registryIO("read_file")
	scan()
	if s, r := registryIO("stat")-stats, registryIO("read_file")-reads; s != 0 || r != 0 {
		t.Fatalf("settled listing stat=%d read=%d, want 0", s, r)
	}
}
