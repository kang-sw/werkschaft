package wslive

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func leanRecord(agent, id, model string) ObservedRecord {
	r := observedCacheRecord(id, model)
	r.AgentID = agent
	return r
}

func leanPath(dir string, r ObservedRecord) string {
	sum := sha256.Sum256([]byte(observationKey(r)))
	return filepath.Join(dir, ObservedDirName, hex.EncodeToString(sum[:])+".json")
}

func leanFold(t *testing.T, dir string) map[string]ObservedRecord {
	t.Helper()
	records, _, err := ReadObservedFold(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]ObservedRecord{}
	for _, r := range records {
		out[observationKey(r)] = r
	}
	return out
}

// observedSiteCount sums counted operations made by observed.go.
func observedSiteCount(op string) int64 {
	var n int64
	for site, count := range wsstate.FileIOCounters() {
		if strings.HasPrefix(site, "file_io_site:wslive/observed.go:") && strings.HasSuffix(site, ":"+op) {
			n += count
		}
	}
	return n
}

func TestAppendObservedLeanWriteRestores(t *testing.T) {
	dir := t.TempDir()
	r := leanRecord("a", "m1", "model-a")
	if err := AppendObserved(dir, []ObservedRecord{r}); err != nil {
		t.Fatal(err)
	}
	if got := leanFold(t, dir); len(got) != 1 || got[observationKey(r)].Model != "model-a" {
		t.Fatalf("restore = %+v", got)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, ObservedDirName))
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".json") {
		t.Fatalf("unexpected directory contents: %v", entries)
	}
	info, err := os.Stat(leanPath(dir, r))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 && runtime.GOOS != "windows" {
		t.Fatalf("mode = %v, want owner-only", info.Mode())
	}
}

func TestAppendObservedKeepsUnreadableRecord(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions and a non-root user")
	}
	dir := t.TempDir()
	r := leanRecord("a", "m1", "original")
	if err := AppendObserved(dir, []ObservedRecord{r}); err != nil {
		t.Fatal(err)
	}
	path := leanPath(dir, r)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0600) })
	if err := AppendObserved(dir, []ObservedRecord{r}); err == nil {
		t.Fatal("unreadable existing record: want an error, got nil")
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("unreadable record was removed: %v", err)
	}
	_ = os.Chmod(path, 0600)
	if got := leanFold(t, dir)[observationKey(r)]; got.Model != "original" {
		t.Fatalf("record lost: %+v", got)
	}
}

// TestObservedCacheSeesRecordCompletedAfterEmptyRead: a loader that reads the
// created-but-unwritten file must not keep it invalid until the re-sweep.
func TestObservedCacheSeesRecordCompletedAfterEmptyRead(t *testing.T) {
	dir := t.TempDir()
	r := leanRecord("a", "m1", "late")
	path := leanPath(dir, r)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	clock := time.Now()
	cache := ObservedCache{now: func() time.Time { return clock }}
	if m := cache.Load(dir).models["a"]; m != nil {
		t.Fatalf("empty file loaded as %+v", m)
	}
	raw, _ := json.Marshal(r)
	if err := os.WriteFile(path, raw, 0600); err != nil { // same inode, no dir mtime change
		t.Fatal(err)
	}
	clock = clock.Add(2 * observedValidationInterval)
	if m := cache.Load(dir).models["a"]; m == nil || m.Current.Model != "late" {
		t.Fatalf("completed record not seen: %+v", m)
	}
}

func TestAppendObservedFirstWriteWinsOnExistingValid(t *testing.T) {
	dir := t.TempDir()
	r := leanRecord("a", "m1", "original")
	if err := AppendObserved(dir, []ObservedRecord{r}); err != nil {
		t.Fatal(err)
	}
	later := r
	later.Model, later.At = "replayed", r.At+500
	if err := AppendObserved(dir, []ObservedRecord{later}); err != nil {
		t.Fatal(err)
	}
	got := leanFold(t, dir)[observationKey(r)]
	if got.Model != "original" || got.At != r.At {
		t.Fatalf("first write lost: %+v", got)
	}
}

func TestAppendObservedRecoversTornExistingFile(t *testing.T) {
	for name, torn := range map[string]string{"empty": "", "truncated": `{"agentId":"a"`} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			r := leanRecord("a", "m1", "recovered")
			path := leanPath(dir, r)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(torn), 0600); err != nil {
				t.Fatal(err)
			}
			if got := leanFold(t, dir); len(got) != 0 {
				t.Fatalf("torn file read as record: %+v", got)
			}
			if err := AppendObserved(dir, []ObservedRecord{r}); err != nil {
				t.Fatal(err)
			}
			if got := leanFold(t, dir)[observationKey(r)]; got.Model != "recovered" {
				t.Fatalf("not recovered: %+v", got)
			}
			raw, _ := os.ReadFile(path)
			if !json.Valid(raw) {
				t.Fatalf("file not valid JSON: %q", raw)
			}
		})
	}
}

func TestAppendObservedReadsLegacyLayoutAlongsideNew(t *testing.T) {
	dir := t.TempDir()
	legacy := leanRecord("a", "old", "legacy-model")
	legacy.At = 900
	raw, _ := json.Marshal(legacy)
	if err := os.MkdirAll(filepath.Join(dir, ObservedDirName), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leanPath(dir, legacy), raw, 0600); err != nil {
		t.Fatal(err)
	}
	fresh := leanRecord("a", "new", "fresh-model")
	if err := AppendObserved(dir, []ObservedRecord{fresh}); err != nil {
		t.Fatal(err)
	}
	got := leanFold(t, dir)
	if len(got) != 2 || got[observationKey(legacy)].Model != "legacy-model" || got[observationKey(fresh)].Model != "fresh-model" {
		t.Fatalf("fold = %+v", got)
	}
}

func TestAppendObservedMovesCacheDirectoryMtime(t *testing.T) {
	dir := t.TempDir()
	if err := AppendObserved(dir, []ObservedRecord{leanRecord("a", "one", "first")}); err != nil {
		t.Fatal(err)
	}
	clock := time.Now().Add(time.Hour)
	cache := ObservedCache{now: func() time.Time { return clock }}
	if m := cache.Load(dir).models["a"]; m == nil || m.Current.Model != "first" {
		t.Fatalf("cold load = %+v", m)
	}
	// Age the directory past the racy window so the cache trusts its stat.
	evDir := filepath.Join(dir, ObservedDirName)
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(evDir, old, old); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(2 * observedValidationInterval)
	cache.Load(dir)
	next := leanRecord("a", "two", "second")
	next.At = 2000
	if err := AppendObserved(dir, []ObservedRecord{next}); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(2 * observedValidationInterval)
	if m := cache.Load(dir).models["a"]; m == nil || m.Current.Model != "second" {
		t.Fatalf("cache missed the exclusive-create write: %+v", m)
	}
}

// TestAppendObservedHappyPathFileTouches pins the per-record file-touch budget:
// one exclusive create, no stat, no temp file, no link and no fsync.
func TestAppendObservedHappyPathFileTouches(t *testing.T) {
	dir := t.TempDir()
	const n = 25
	// The first record of a session also pays one failed create and a MkdirAll.
	if err := AppendObserved(dir, []ObservedRecord{leanRecord("first", "m", "model")}); err != nil {
		t.Fatal(err)
	}
	stat, temp, open := observedSiteCount("stat"), observedSiteCount("create_temp"), observedSiteCount("open_file")
	for i := 0; i < n; i++ {
		if err := AppendObserved(dir, []ObservedRecord{leanRecord(fmt.Sprintf("a%d", i), "m", "model")}); err != nil {
			t.Fatal(err)
		}
	}
	if d := observedSiteCount("stat") - stat; d != 0 {
		t.Fatalf("stat = %d, want 0", d)
	}
	if d := observedSiteCount("create_temp") - temp; d != 0 {
		t.Fatalf("create_temp = %d, want 0", d)
	}
	if d := observedSiteCount("open_file") - open; d != n {
		t.Fatalf("open_file = %d, want %d (one per record)", d, n)
	}
	src, err := os.ReadFile("observed.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{".Sync()", "os.Link(", "CreateTemp("} {
		if strings.Contains(string(src), banned) {
			t.Fatalf("observed.go contains %s; the lean write path must not", banned)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(dir, ObservedDirName))
	if len(entries) != n+1 {
		t.Fatalf("entries = %d, want %d", len(entries), n+1)
	}
}

func BenchmarkAppendObserved(b *testing.B) {
	dir := b.TempDir()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r := leanRecord(fmt.Sprintf("a%d", i), "m", "model")
		if err := AppendObserved(dir, []ObservedRecord{r}); err != nil {
			b.Fatal(err)
		}
	}
}
