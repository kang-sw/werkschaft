//go:build windows

package wsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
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
