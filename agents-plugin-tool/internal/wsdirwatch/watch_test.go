package wsdirwatch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func notifySignal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func namespaceAncestorCount(dir string) int {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return 0
	}
	count := 0
	for current := filepath.Dir(filepath.Clean(absDir)); current != absDir; {
		count++
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return count
}

func TestStartRejectsInvalidDirs(t *testing.T) {
	if _, err := Start("", func(string) {}, func() {}); err == nil {
		t.Fatal("Start with empty dir succeeded")
	}

	root := wstestutil.CanonicalTempDir(t)
	missing := filepath.Join(root, "does-not-exist")
	if _, err := Start(missing, func(string) {}, func() {}); err == nil {
		t.Fatalf("Start on missing dir %s succeeded", missing)
	}

	filePath := filepath.Join(root, "config.json")
	if err := os.WriteFile(filePath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Start(filePath, func(string) {}, func() {}); err == nil {
		t.Fatalf("Start on regular file %s succeeded", filePath)
	}
}

func TestWatchDetectsImmediateConfigChangesAndZeroSteadyStat(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	beforeStart := wsstate.FileIOCounters()

	var (
		mu          sync.Mutex
		seen        []string
		totalCount  atomic.Int64
		configCount atomic.Int64
		failedCount atomic.Int64
	)
	stop, err := Start(dir, func(name string) {
		mu.Lock()
		seen = append(seen, name)
		mu.Unlock()
		if name == "config.json" || name == "" {
			configCount.Add(1)
		}
		totalCount.Add(1)
	}, func() {
		failedCount.Add(1)
	})
	if err != nil {
		t.Fatalf("Start(%s): %v", dir, err)
	}
	t.Cleanup(stop)

	afterStart := wsstate.FileIOCounters()
	if afterStart["file_io_open"] <= beforeStart["file_io_open"] {
		t.Fatalf("expected setup open counter increment: before=%d after=%d", beforeStart["file_io_open"], afterStart["file_io_open"])
	}
	if afterStart["file_io_watch"] <= beforeStart["file_io_watch"] {
		t.Fatalf("expected setup watch counter increment: before=%d after=%d", beforeStart["file_io_watch"], afterStart["file_io_watch"])
	}
	if runtime.GOOS != "windows" && afterStart["file_io_stat"] != beforeStart["file_io_stat"] {
		t.Fatalf("unexpected setup stat calls: before=%d after=%d", beforeStart["file_io_stat"], afterStart["file_io_stat"])
	}
	if runtime.GOOS == "windows" {
		expected := beforeStart["file_io_stat"] + int64(namespaceAncestorCount(dir)) + 1
		if afterStart["file_io_stat"] != expected {
			t.Fatalf("expected %d setup GetFileInformationByHandle stats on Windows: before=%d after=%d", expected-beforeStart["file_io_stat"], beforeStart["file_io_stat"], afterStart["file_io_stat"])
		}
	}

	steadyBase := afterStart

	// 1. In-place edit of existing config file.
	prevCfg := configCount.Load()
	if err := os.WriteFile(cfgPath, []byte(`{"v":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "in-place config edit notification", func() (bool, string) {
		if configCount.Load() > prevCfg {
			return true, "received"
		}
		return false, "waiting for config edit"
	})
	afterInPlace := wsstate.FileIOCounters()
	if afterInPlace["file_io_stat"] != steadyBase["file_io_stat"] {
		t.Fatalf("in-place edit performed stat calls: before=%d after=%d", steadyBase["file_io_stat"], afterInPlace["file_io_stat"])
	}

	// 2. New file created in directory.
	prevTotal := totalCount.Load()
	extraPath := filepath.Join(dir, "extra.json")
	if err := os.WriteFile(extraPath, []byte(`{"extra":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "new file notification", func() (bool, string) {
		if totalCount.Load() > prevTotal {
			return true, "received"
		}
		return false, "waiting for create"
	})

	// 3. Atomic temp-file write + rename over config.json.
	prevCfg = configCount.Load()
	tmp, err := os.CreateTemp(dir, "config-*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(`{"v":3}`); err != nil {
		_ = tmp.Close()
		t.Fatal(err)
	}
	if err := tmp.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "atomic rename over config.json", func() (bool, string) {
		if configCount.Load() > prevCfg {
			return true, "received"
		}
		return false, "waiting for rename"
	})

	// 4. Delete immediate file.
	prevTotal = totalCount.Load()
	if err := os.Remove(extraPath); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "delete file notification", func() (bool, string) {
		if totalCount.Load() > prevTotal {
			return true, "received"
		}
		return false, "waiting for delete"
	})

	if failedCount.Load() != 0 {
		t.Fatalf("unexpected failed callbacks: %d", failedCount.Load())
	}

	afterSteady := wsstate.FileIOCounters()
	if runtime.GOOS != "darwin" && afterSteady["file_io_stat"] != steadyBase["file_io_stat"] {
		t.Fatalf("steady watch performed stat calls: before=%d after=%d", steadyBase["file_io_stat"], afterSteady["file_io_stat"])
	}
	if afterSteady["file_io_lstat"] != steadyBase["file_io_lstat"] {
		t.Fatalf("steady watch performed lstat calls: before=%d after=%d", steadyBase["file_io_lstat"], afterSteady["file_io_lstat"])
	}

	mu.Lock()
	if len(seen) == 0 {
		mu.Unlock()
		t.Fatal("expected recorded event names")
	}
	mu.Unlock()
}

func TestWatchReportsEntryNamesForFiltering(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("kqueue directory-level events may omit entry basenames")
	}
	dir := wstestutil.CanonicalTempDir(t)
	cfgPath := filepath.Join(dir, "config.json")
	logPath := filepath.Join(dir, "activity.log")
	if err := os.WriteFile(cfgPath, []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte("line1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		mu      sync.Mutex
		seen    = map[string]int{}
		changed = make(chan struct{}, 1)
	)
	stop, err := Start(dir, func(name string) {
		mu.Lock()
		seen[name]++
		mu.Unlock()
		notifySignal(changed)
	}, func() {})
	if err != nil {
		t.Fatalf("Start(%s): %v", dir, err)
	}
	t.Cleanup(stop)

	if err := os.WriteFile(logPath, []byte("line2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "unrelated log filename delivered", func() (bool, string) {
		mu.Lock()
		n := seen["activity.log"]
		cfgN := seen["config.json"]
		mu.Unlock()
		if cfgN != 0 {
			t.Fatalf("unrelated edit triggered config.json (%d)", cfgN)
		}
		return n > 0, "waiting for activity.log"
	})

	if err := os.WriteFile(cfgPath, []byte(`{"v":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "config.json filename delivered", func() (bool, string) {
		mu.Lock()
		n := seen["config.json"]
		mu.Unlock()
		return n > 0, "waiting for config.json"
	})
}

func TestWatchStopIsIdempotentAndJoins(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		afterStop atomic.Bool
		lateCalls atomic.Int64
	)
	stop, err := Start(dir, func(string) {
		if afterStop.Load() {
			lateCalls.Add(1)
		}
	}, func() {
		if afterStop.Load() {
			lateCalls.Add(1)
		}
	})
	if err != nil {
		t.Fatalf("Start(%s): %v", dir, err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stop()
		}()
	}
	wg.Wait()
	stop()

	afterStop.Store(true)
	if err := os.WriteFile(cfgPath, []byte(`{"v":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := lateCalls.Load(); n != 0 {
		t.Fatalf("received %d callbacks after stop returned", n)
	}

	// Re-starting on the same directory after stop must succeed cleanly.
	restartedCh := make(chan struct{}, 1)
	stop2, err := Start(dir, func(string) {
		notifySignal(restartedCh)
	}, func() {})
	if err != nil {
		t.Fatalf("restart Start(%s): %v", dir, err)
	}
	t.Cleanup(stop2)

	if err := os.WriteFile(cfgPath, []byte(`{"v":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "restarted watcher delivers change", restartedCh)
}

func TestWatchReportsRemovedAndMovedDir(t *testing.T) {
	t.Run("removed", func(t *testing.T) {
		parent := wstestutil.CanonicalTempDir(t)
		dir := filepath.Join(parent, "cfg")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		var failedCount atomic.Int64
		failedCh := make(chan struct{}, 1)
		stop, err := Start(dir, func(string) {}, func() {
			failedCount.Add(1)
			notifySignal(failedCh)
		})
		if err != nil {
			t.Fatalf("Start(%s): %v", dir, err)
		}
		t.Cleanup(stop)

		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "failed callback after watched dir removed", failedCh)
		if got := failedCount.Load(); got != 1 {
			t.Fatalf("failedCount = %d, want 1", got)
		}
		stop()
		stop()
	})

	t.Run("moved", func(t *testing.T) {
		parent := wstestutil.CanonicalTempDir(t)
		dir := filepath.Join(parent, "cfg")
		moved := filepath.Join(parent, "cfg-moved")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		var failedCount atomic.Int64
		failedCh := make(chan struct{}, 1)
		stop, err := Start(dir, func(string) {}, func() {
			failedCount.Add(1)
			notifySignal(failedCh)
		})
		if err != nil {
			t.Fatalf("Start(%s): %v", dir, err)
		}
		t.Cleanup(stop)

		if err := os.Rename(dir, moved); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "failed callback after watched dir moved", failedCh)
		if got := failedCount.Load(); got != 1 {
			t.Fatalf("failedCount = %d, want 1", got)
		}
		stop()
		stop()
	})
}

func TestWatchReportsAncestorNamespaceReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows NTIFS forbids renaming an ancestor with an open watched descendant handle; ancestor replacement without that handle is covered by TestWindowsPlatformNamespaceStartTriggersInvalidOnMove in watch_windows_test.go")
	}
	for _, depth := range []int{1, 2, 3} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			dir := filepath.Join(root, "a", "b", "c", "cfg")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			failedCh := make(chan struct{}, 1)
			stop, err := Start(dir, func(string) {}, func() { notifySignal(failedCh) })
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(stop)
			moved := dir
			for range depth {
				moved = filepath.Dir(moved)
			}
			if err := os.Rename(moved, filepath.Join(root, "retired")); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"new":true}`), 0600); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "ancestor move invalidates namespace trust", failedCh)
			stop()
			changedCh := make(chan struct{}, 1)
			stop, err = Start(dir, func(string) { notifySignal(changedCh) }, func() {})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(stop)
			if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"new":false}`), 0600); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "replacement directory delivers later edit", changedCh)
		})
	}
}

func TestNamespaceAdmissionFailureClosesAllAcquiredWatches(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(root, "a", "cfg")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, failLeaf := range []bool{false, true} {
		t.Run(fmt.Sprint(failLeaf), func(t *testing.T) {
			starts, stops := 0, 0
			enteredLeaf := false
			injected := errors.New("injected namespace admission failure")
			_, err := startWithNamespace(dir, func(string) {}, func() {}, func(_ string, _ func()) (func(), error) {
				if starts == 1 && !failLeaf {
					return nil, injected
				}
				starts++
				return func() { stops++ }, nil
			}, func(string, func(string), func()) (func(), error) { enteredLeaf = true; return nil, injected })
			if !errors.Is(err, injected) || starts != stops || enteredLeaf != failLeaf {
				t.Fatalf("err=%v starts=%d stops=%d enteredLeaf=%v", err, starts, stops, enteredLeaf)
			}
		})
	}
}
