//go:build windows

package wsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func TestRAMSnapshotSteadyReadsWithDirectoryChurn(t *testing.T) {
	// All config scopes in this test share this watched ancestor. Exercise
	// unrelated native notifications while retaining the zero-disk-read check.
	ancestor := filepath.Dir(wstestutil.CanonicalTempDir(t))
	stop, done := make(chan struct{}), make(chan struct{})
	var churnErr error
	var changes atomic.Int64
	go func() {
		defer close(done)
		for {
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
