package wsdashboard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type blobAdmissionContext struct {
	*chatBlobWaitContext
	cancel context.CancelFunc
}

// The cache admits this request, then the caller disconnects before the
// nested metadata query. Only BlobFetch should observe the caller's Done.
func (c *blobAdmissionContext) Err() error {
	err := c.Context.Err()
	c.cancel()
	return err
}

func TestExtChatBlobResolveCancellationAfterAdmission(t *testing.T) {
	d, mux := chatBlobRouteFixture(t)
	// Hold one shared fetch at startup. The request can only finish its wait
	// through cancellation. A live waiter still gets the producer's result.
	started := make(chan struct{})
	gate, release := wstestutil.WaitContext(t)
	sup, err := wsext.NewSupervisor(wsext.SupervisorOptions{
		Cache: d.extCache, Blobs: d.extBlobs,
		StateStore: wsext.NewStateStore(filepath.Join(d.extCache.Dir(), wsext.StateFileName)),
		BeforeStart: func(spec wsext.PluginSpec) (wsext.PluginSpec, error) {
			close(started)
			<-gate.Done()
			return spec, wsext.ErrBlobNotFound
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
	d.extSupervisor = sup
	if _, err := sup.Register(wsext.PluginSpec{ID: "chat-test", RunMode: wsext.RunModeOnDemand}, true); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	var fetchErr error
	go func() {
		defer close(finished)
		_, fetchErr = sup.BlobFetch(context.Background(), "chat-test", "missing", wsext.BlobPurposeFull)
	}()
	t.Cleanup(func() {
		release()
		wstestutil.WaitSignal(t, "live blob waiter finished", finished)
		if !errors.Is(fetchErr, wsext.ErrBlobNotFound) {
			t.Errorf("live waiter got %v, want producer error", fetchErr)
		}
	})
	wstestutil.WaitSignal(t, "blob producer entered startup", started)

	caller, cancel := context.WithCancel(context.Background())
	defer cancel()
	wait := &chatBlobWaitContext{Context: caller, entered: make(chan struct{})}
	ctx := &blobAdmissionContext{chatBlobWaitContext: wait, cancel: cancel}
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/ext/chat/plugins/chat-test/blobs/resolve?ext_ref=missing", nil).WithContext(ctx)
	r.RemoteAddr = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)

	// A failed SQL lookup also returns 503, with "blob cache unavailable".
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "chat service unavailable") {
		t.Fatalf("blob response = %d %s", w.Code, w.Body.String())
	}
	if caller.Err() != context.Canceled || gate.Err() != nil {
		t.Fatalf("request = %v, producer gate = %v", caller.Err(), gate.Err())
	}
	select {
	case <-wait.entered:
	default:
		t.Fatal("request returned without reaching the BlobFetch wait")
	}
}
