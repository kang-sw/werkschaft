package wsext

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSupervisorBlobFetchCancelledFirstCaller(t *testing.T) {
	// Hold any mistaken producer at startup so it cannot remove its flight
	// before we inspect the map, regardless of when its goroutine runs.
	gate, release := wstestutil.WaitContext(t)
	defer release()
	sup, err := NewSupervisor(SupervisorOptions{
		StateStore: NewStateStore(filepath.Join(t.TempDir(), StateFileName)),
		BeforeStart: func(spec PluginSpec) (PluginSpec, error) {
			<-gate.Done()
			return spec, ErrBlobNotFound
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sup.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	key := blobFetchKey{pluginID: "test-chat", extRef: "missing", purpose: BlobPurposeFull}
	if _, err := sup.Register(PluginSpec{ID: key.pluginID, RunMode: RunModeOnDemand}, true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = sup.BlobFetch(ctx, key.pluginID, key.extRef, key.purpose)
	sup.blobFetchMu.Lock()
	flight := sup.blobFetches[key]
	sup.blobFetchMu.Unlock()
	if err := gate.Err(); err != nil {
		t.Errorf("startup gate expired before inspection: %v", err)
	}
	release()
	if flight != nil {
		wstestutil.WaitSignal(t, "unexpected blob producer stopped", flight.done)
		t.Fatal("cancelled caller created a blob fetch")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("BlobFetch error = %v, want cancellation", err)
	}
}
