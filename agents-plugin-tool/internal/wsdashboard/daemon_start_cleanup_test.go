package wsdashboard

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wspricingcache"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestHolderStartupRollbackClosesResources proves that a failed startup after
// the companion messenger ring and plan-usage pricing open closes both before
// returning: the ring writer exits and releases its segment handle, and the
// pricing goroutine is canceled and joined before metadata teardown.
func TestHolderStartupRollbackClosesResources(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	if err := os.WriteFile(filepath.Join(dir, railLayoutFileName), []byte("{malformed"), 0o600); err != nil {
		t.Fatal(err)
	}

	pricingEntered := make(chan struct{})
	pricingStopped := make(chan struct{})
	var enteredOnce, stoppedOnce sync.Once
	startPricing := func(s *planUsageStore) {
		s.startPricing(wspricingcache.Options{
			Timeout: time.Hour,
			HTTP: pricingHTTPFunc(func(r *http.Request) (*http.Response, error) {
				enteredOnce.Do(func() { close(pricingEntered) })
				<-r.Context().Done()
				stoppedOnce.Do(func() { close(pricingStopped) })
				return nil, r.Context().Err()
			}),
		})
	}

	var (
		capturedDaemon *Daemon
		capturedRing   *companionMessengerRing
		capturedPlan   *planUsageStore
	)
	hooks := holderCutoverStartHooks{
		afterStartupResources: func(d *Daemon) {
			capturedDaemon = d
			d.messengerRingMu.Lock()
			capturedRing = d.messengerRing
			d.messengerRingMu.Unlock()
			capturedPlan = d.planUsage
			if capturedRing == nil {
				t.Error("companion messenger ring was not opened before archive-layout restore")
			}
			wstestutil.WaitSignal(t, "pricing refresh entered", pricingEntered)
		},
	}

	d, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		Harnesses: testHarnessTraits(),
	}, startPricing, hooks)
	if d != nil {
		d.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "restore archived layout") {
		t.Fatalf("startDaemonWithHooks err = %v, want restore archived layout failure", err)
	}
	if capturedDaemon == nil || capturedRing == nil || capturedPlan == nil {
		t.Fatalf("captured resources: daemon=%v ring=%v planUsage=%v",
			capturedDaemon != nil, capturedRing != nil, capturedPlan != nil)
	}
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor after early startup failure = %q, want durable 0.56\\n", got)
	}
	if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("endpoint published after early startup failure: %v", statErr)
	}

	wstestutil.WaitSignal(t, "companion messenger ring writer exited", capturedRing.exited)
	capturedRing.mu.Lock()
	ringClosed := capturedRing.closed
	capturedRing.mu.Unlock()
	if !ringClosed {
		t.Fatal("companion messenger ring not marked closed after startup rollback")
	}
	if capturedRing.file != nil {
		t.Fatal("companion messenger ring segment handle still open after startup rollback")
	}
	capturedDaemon.messengerRingMu.Lock()
	heldRing := capturedDaemon.messengerRing
	capturedDaemon.messengerRingMu.Unlock()
	if heldRing != nil {
		t.Fatal("daemon still holds companion messenger ring after startup rollback")
	}

	if capturedPlan.pricingDone == nil {
		t.Fatal("pricing goroutine was not started")
	}
	select {
	case <-capturedPlan.pricingDone:
	default:
		t.Fatal("pricing goroutine not joined before startup rollback returned")
	}
	select {
	case <-pricingStopped:
	default:
		t.Fatal("pricing HTTP request still running after startup rollback returned")
	}
	capturedPlan.mu.Lock()
	planClosed := capturedPlan.closed
	capturedPlan.mu.Unlock()
	if !planClosed || capturedPlan.lifetimeCtx.Err() == nil {
		t.Fatalf("pricing lifetime not closed/canceled: closed=%v ctxErr=%v", planClosed, capturedPlan.lifetimeCtx.Err())
	}

	// Nil and double-close safety for the rollback cleanup paths.
	capturedDaemon.closeCompanionMessengerRing()
	capturedRing.close()
	var nilRing *companionMessengerRing
	nilRing.close()
	(&Daemon{}).closeCompanionMessengerRing()
}
