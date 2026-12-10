//go:build darwin || linux || windows

package wsdirwatch

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func writeFileFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

type fileWatchFixture struct {
	path     string
	last     atomic.Value
	changes  atomic.Int64
	failures atomic.Int64
	stop     func()
}

func startFileFixture(t *testing.T, path string) *fileWatchFixture {
	t.Helper()
	f := &fileWatchFixture{path: path}
	f.last.Store("")
	stop, err := StartFile(path, func() {
		content, err := os.ReadFile(path)
		value := string(content)
		if os.IsNotExist(err) {
			value = "<absent>"
		}
		f.last.Store(value)
		f.changes.Add(1)
	}, func() { f.failures.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	f.stop = stop
	t.Cleanup(stop)
	return f
}

func (f *fileWatchFixture) await(t *testing.T, content string) {
	t.Helper()
	wstestutil.Wait(t, "file notification for "+content, func() (bool, string) {
		last := f.last.Load().(string)
		return last == content, fmt.Sprintf("last=%q failures=%d", last, f.failures.Load())
	})
}

func exerciseFileReplacement(t *testing.T, path string) {
	t.Helper()
	f := startFileFixture(t, path)
	writeFileFixture(t, path, "in-place")
	f.await(t, "in-place")

	temp := filepath.Join(filepath.Dir(path), "atomic.tmp")
	writeFileFixture(t, temp, "atomic replacement")
	if err := os.Rename(temp, path); err != nil {
		t.Fatal(err)
	}
	f.await(t, "atomic replacement")
	writeFileFixture(t, path, "write after atomic replacement")
	f.await(t, "write after atomic replacement")

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	f.await(t, "<absent>")
	writeFileFixture(t, path, "recreated")
	f.await(t, "recreated")
	writeFileFixture(t, path, "write after recreation")
	f.await(t, "write after recreation")
	f.stop()
	if got := f.failures.Load(); got != 0 {
		t.Fatalf("unexpected failures: %d", got)
	}
}

func TestFileChangesAndRearms(t *testing.T) {
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "tracked.txt")
	writeFileFixture(t, path, "initial")
	exerciseFileReplacement(t, path)
}

func TestFileAbsentAtStart(t *testing.T) {
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "not-yet-created.txt")
	f := startFileFixture(t, path)
	writeFileFixture(t, path, "created")
	f.await(t, "created")
	writeFileFixture(t, path, "later write")
	f.await(t, "later write")
}

func TestFileParentInvalidation(t *testing.T) {
	for _, move := range []bool{false, true} {
		t.Run(fmt.Sprintf("rename=%v", move), func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			dir := filepath.Join(root, "parent")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			// An absent target permits removing the parent on every OS.
			f := startFileFixture(t, filepath.Join(dir, "target"))
			var err error
			if move {
				err = os.Rename(dir, filepath.Join(root, "moved"))
			} else {
				err = os.Remove(dir)
			}
			if err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "parent invalidation", func() (bool, string) {
				n := f.failures.Load()
				return n > 0, fmt.Sprintf("failures=%d", n)
			})
			f.stop()
			f.stop()
			if got := f.failures.Load(); got != 1 {
				t.Fatalf("failed callbacks=%d, want 1", got)
			}
		})
	}
}

func TestFileStopJoinsAndIsIdempotent(t *testing.T) {
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "target")
	writeFileFixture(t, path, "initial")
	f := startFileFixture(t, path)
	writeFileFixture(t, path, "before stop")
	f.await(t, "before stop")
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); f.stop() }()
	}
	wg.Wait()
	f.stop()
	changes, failures := f.changes.Load(), f.failures.Load()
	writeFileFixture(t, path, "after stop")

	// A fresh watcher proves post-stop filesystem work has reached delivery;
	// the joined watcher must remain silent throughout that work.
	restarted := startFileFixture(t, path)
	writeFileFixture(t, path, "after restart")
	restarted.await(t, "after restart")
	restarted.stop()
	if f.changes.Load() != changes || f.failures.Load() != failures {
		t.Fatal("callback after stop returned")
	}
}

func TestFileZeroSteadyStat(t *testing.T) {
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "target")
	writeFileFixture(t, path, "initial")
	f := startFileFixture(t, path)
	writeFileFixture(t, path, "watcher has delivered")
	f.await(t, "watcher has delivered")
	before := wsstate.FileIOCounters()
	// Delivery above establishes that the armed watcher is running. Keep its
	// directory untouched while observing idle I/O, then prove it still runs.
	// This window observes polling, not a latency requirement.
	until := time.Now().Add(150 * time.Millisecond)
	wstestutil.Wait(t, "armed watcher idle observation", func() (bool, string) {
		return !time.Now().Before(until), "watcher armed; fixture unchanged"
	})
	after := wsstate.FileIOCounters()
	for _, key := range []string{"file_io_stat", "file_io_lstat", "file_io_read_dir", "file_io_open"} {
		if after[key] != before[key] {
			t.Fatalf("idle %s: before=%d after=%d", key, before[key], after[key])
		}
	}
	writeFileFixture(t, path, "watcher still delivers")
	f.await(t, "watcher still delivers")
}
