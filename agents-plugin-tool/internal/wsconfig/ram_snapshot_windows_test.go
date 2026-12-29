//go:build windows

package wsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func TestRAMSnapshotSteadyReadsWithDirectoryChurn(t *testing.T) {
	// All config scopes in this test share this watched ancestor. Exercise
	// unrelated native notifications while retaining the zero-disk-read check.
	// Cap the burst by count (<=16 pairs, ~2 ReadDirectoryChangesW records each
	// against the 4 KiB parent watcher buffer) so sibling churn does not
	// overflow the buffer into fail-safe invalidation, and synchronize on
	// channels so churn starts only after the ancestor watcher is armed.
	const maxChurnPairs = 16
	ancestor := filepath.Dir(wstestutil.CanonicalTempDir(t))
	watchArmed := make(chan struct{})
	firstChurnDone := make(chan struct{})
	stop, done := make(chan struct{}), make(chan struct{})

	originalWatch := startConfigWatch
	t.Cleanup(func() { startConfigWatch = originalWatch })
	var armOnce sync.Once
	startConfigWatch = func(target string, changed func(), failed func()) (func(), error) {
		// Any target other than config.json must be a missing path component.
		if filepath.Base(target) != "config.json" {
			if _, statErr := os.Lstat(target); !os.IsNotExist(statErr) {
				t.Errorf("unexpected watch target %q: %v", target, statErr)
			}
		}
		stopWatch, err := originalWatch(target, changed, failed)
		if err == nil && filepath.Dir(filepath.Dir(target)) == ancestor {
			armOnce.Do(func() {
				close(watchArmed)
				<-firstChurnDone
			})
		}
		return stopWatch, err
	}

	var churnErr error
	var changes atomic.Int64
	go func() {
		var firstOnce sync.Once
		signalFirst := func() { firstOnce.Do(func() { close(firstChurnDone) }) }
		defer signalFirst()
		defer close(done)

		select {
		case <-watchArmed:
		case <-stop:
			return
		}
		for range maxChurnPairs {
			select {
			case <-stop:
				return
			default:
			}
			dir, err := os.MkdirTemp(ancestor, "churn-")
			if err != nil {
				churnErr = fmt.Errorf("create churn directory: %w", err)
				return
			}
			if err := os.Remove(dir); err != nil {
				churnErr = fmt.Errorf("remove churn directory: %w", err)
				return
			}
			changes.Add(1)
			signalFirst()
		}
	}()
	defer func() {
		close(stop)
		<-done
		if churnErr != nil {
			t.Error(churnErr)
		}
		if changes.Load() == 0 {
			t.Error("directory churn never ran")
		}
	}()
	TestRAMSnapshotSteadyReads(t)
}

// A rename opens the destination with DELETE access before publishing the new
// name. Snapshot reloads must remain readable throughout that unlocked window.
func TestRAMSnapshotReadSharesDeleteWithReplacementHandle(t *testing.T) {
	CloseWatchers()
	t.Cleanup(CloseWatchers)
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "config.json")
	if err := os.WriteFile(path, []byte(`{"overrides":{"x":"one"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(ptr, windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	cfg, err := loadConfigView(path, "test")
	if err != nil || cfg.Overrides["x"] != "one" {
		t.Fatalf("snapshot while replacement holds DELETE access = %+v, %v", cfg, err)
	}
}
