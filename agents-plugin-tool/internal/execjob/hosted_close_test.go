package execjob

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// closeOrderStore checks the stop's completion at dependency teardown, so the
// proof does not depend on observing a scheduling window with no Close return.
type closeOrderStore struct {
	*memHostedStore
	stopped   *atomic.Bool
	closed    atomic.Bool
	premature atomic.Bool
}

func (s *closeOrderStore) Close() error {
	if !s.stopped.Load() {
		s.premature.Store(true)
	}
	s.closed.Store(true)
	return nil
}

func TestHostedCloseJoinsHolderStop(t *testing.T) {
	fx := newHostedFixture(t, 0)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	var stopped atomic.Bool
	store := &closeOrderStore{memHostedStore: fx.store, stopped: &stopped}
	fx.h.opts.Store = store
	fx.holders.beforeStop = func(string) { close(entered); <-release }
	t.Cleanup(func() { once.Do(func() { close(release) }); _ = fx.h.Close() })
	if !fx.h.goBackground(func() { fx.h.stopHolder("unowned"); stopped.Store(true) }) {
		t.Fatal("stop refused")
	}
	wstestutil.WaitSignal(t, "stop entered", entered)
	go func() { _ = fx.h.Close(); close(done) }()
	wstestutil.WaitSignal(t, "close admission fenced", fx.h.quit)
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "close joined stop", done)
	if store.premature.Load() || !store.closed.Load() {
		t.Fatal("store closed before stop finished")
	}
	if err := fx.h.Close(); err != nil {
		t.Fatal(err)
	}
	if fx.h.goBackground(func() { t.Error("post-close stop launched") }) {
		t.Fatal("post-close admission succeeded")
	}
}

func TestHostedCloseJoinsRetireRetry(t *testing.T) {
	fx := newFastRetireFixture(t, 0)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	fx.holders.stopErr = errors.New("retry stop")
	fx.holders.beforeStop = func(string) { once.Do(func() { close(entered); <-release }) }
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }); _ = fx.h.Close() })
	fx.h.mu.Lock()
	fx.h.retiring["orphan"] = 1
	fx.h.mu.Unlock()
	if !fx.h.goBackground(func() { fx.h.retireOld("orphan", "holder") }) {
		t.Fatal("retirement refused")
	}
	wstestutil.WaitSignal(t, "initial retirement stop entered", entered)
	releaseOnce.Do(func() { close(release) })
	wstestutil.Wait(t, "retirement retried", func() (bool, string) {
		fx.holders.mu.Lock()
		defer fx.holders.mu.Unlock()
		return fx.holders.stopCalls >= 2, "waiting for second stop"
	})
	go func() { _ = fx.h.Close(); close(done) }()
	wstestutil.WaitSignal(t, "retire retry joined", done)
	fx.holders.mu.Lock()
	calls := fx.holders.stopCalls
	fx.holders.mu.Unlock()
	// Wait is complete: no observation delay is needed to assert quiescence.
	if fx.h.goBackground(func() { fx.h.stopHolder("holder") }) {
		t.Fatal("stop admitted after close")
	}
	fx.holders.mu.Lock()
	defer fx.holders.mu.Unlock()
	if fx.holders.stopCalls != calls {
		t.Fatal("stop followed Close")
	}
}
