package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestIdleRetirementRetriesCleanupAndReleasesOwner(t *testing.T) {
	root := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	identity := ExecutableIdentity{Path: exe, Hash: endpoint().BinaryHash}
	clock := newClock()
	var calls atomic.Int32
	var allow atomic.Bool
	ctx, cancel := context.WithCancel(integrationContext(t))
	ended := make(chan struct{})
	var serveErr error
	go func() {
		serveErr = ServeCoreHolder(ctx, ServeOptions{CacheDir: root, Executable: identity, Clock: clock, Hooks: Hooks{
			Cleanup: func(context.Context, Endpoint) error {
				calls.Add(1)
				if !allow.Load() {
					return errors.New("injected record sharing violation")
				}
				return nil
			},
		}})
		close(ended)
	}()
	t.Cleanup(func() { allow.Store(true); cancel(); wstestutil.WaitSignal(t, "core service joined", ended) })
	recordPath := filepath.Join(root, "holders-go", identity.Generation()+".json")
	var record Record
	wstestutil.Wait(t, "core published and idle timer armed", func() (bool, string) {
		var err error
		record, err = readRecord(recordPath, nil)
		return err == nil && clock.count() == 1, fmt.Sprint(err)
	})
	clock.Advance(DefaultIdleGrace)
	for attempt := int32(1); attempt <= 2; attempt++ {
		wstestutil.Wait(t, "failed retirement retry armed", func() (bool, string) {
			return calls.Load() == attempt && clock.count() == 1, fmt.Sprintf("calls=%d timers=%d", calls.Load(), clock.count())
		})
		owner, err := acquireLock(testContext(t), filepath.Join(root, "holders-go", identity.Generation()+".owner.lock"), false, nil)
		if owner != nil {
			owner.Close()
		}
		if !errors.Is(err, errLockBusy) {
			t.Fatalf("failed cleanup released ownership: %v", err)
		}
		client, err := Attach(testContext(t), record)
		if err != nil {
			t.Fatal(err)
		}
		err = checkAccepting(testContext(t), client)
		client.Close()
		if !emptyDraining(err) {
			t.Fatalf("empty retirement state=%v", err)
		}
		if attempt == 2 {
			allow.Store(true)
		}
		clock.Advance(time.Duration(attempt) * time.Second)
	}
	wstestutil.WaitSignal(t, "idle cleanup recovered without Shutdown", ended)
	if serveErr != nil || calls.Load() != 3 || clock.count() != 0 {
		t.Fatalf("serve=%v attempts=%d timers=%d", serveErr, calls.Load(), clock.count())
	}
	if _, err := os.Stat(recordPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retired record=%v", err)
	}
	owner, err := acquireLock(testContext(t), filepath.Join(root, "holders-go", identity.Generation()+".owner.lock"), false, nil)
	if err != nil {
		t.Fatalf("retired owner lock still held: %v", err)
	}
	owner.Close()
}

func TestIdleRetirementRetrySurvivesFinalAck(t *testing.T) {
	clock := newClock()
	p := newProcess()
	var calls atomic.Int32
	s := testService(t, Options{Clock: clock,
		Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil }),
		Hooks: Hooks{Cleanup: func(context.Context, Endpoint) error {
			if calls.Add(1) == 1 {
				return errors.New("injected record sharing violation")
			}
			return nil
		}},
	})
	spec := reserveSpec(t, s)
	if _, err := s.spawn(testContext(t), nil, spec); err != nil {
		t.Fatal(err)
	}
	p.finish()
	waitState(t, s, spec.ChildID, "exited")
	clock.Advance(DefaultUnconsumedGrace)
	wstestutil.Wait(t, "unconsumed retirement retry armed", func() (bool, string) {
		return calls.Load() == 1 && clock.count() == 1, fmt.Sprintf("calls=%d timers=%d", calls.Load(), clock.count())
	})
	if err := s.ack(spec.ChildID); err != nil {
		t.Fatal(err)
	}
	if clock.count() != 1 {
		t.Fatal("final Ack canceled the retirement retry")
	}
	clock.Advance(time.Second)
	wstestutil.WaitSignal(t, "final Ack preserves automatic retirement", s.Done())
	if calls.Load() != 2 {
		t.Fatalf("cleanup calls=%d", calls.Load())
	}
}

// Inherited stdin can remain blocked in Read after Close. Only the launcher's
// writer EOF (triggered by readiness EOF) releases this fixture.
type blockingBootstrapControl struct{ released <-chan struct{} }

func (c blockingBootstrapControl) Read([]byte) (int, error) { <-c.released; return 0, io.EOF }
func (c blockingBootstrapControl) Close() error             { return nil }

func TestStartupFailureClosesReadinessBeforeControlJoin(t *testing.T) {
	readyRead, readyWrite := io.Pipe()
	defer readyRead.Close()
	released, launcherDone, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var release sync.Once
	go func() {
		io.Copy(io.Discard, readyRead)
		release.Do(func() { close(released) })
		close(launcherDone)
	}()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	injected := errors.New("injected pre-publication failure")
	ctx, cancel := context.WithCancel(testContext(t))
	var serveErr error
	go func() {
		serveErr = ServeCoreHolder(ctx, ServeOptions{CacheDir: root, Executable: ExecutableIdentity{Path: exe, Hash: endpoint().BinaryHash},
			Bootstrap: &Bootstrap{Control: blockingBootstrapControl{released}, Ready: readyWrite},
			Hooks:     Hooks{Ready: func(context.Context, Endpoint) error { return injected }}})
		close(ended)
	}()
	t.Cleanup(func() {
		cancel()
		release.Do(func() { close(released) })
		readyWrite.Close()
		wstestutil.WaitSignal(t, "failed startup joined", ended)
		wstestutil.WaitSignal(t, "launcher joined", launcherDone)
	})
	wstestutil.WaitSignal(t, "readiness EOF releases control writer", launcherDone)
	wstestutil.WaitSignal(t, "startup error returned", ended)
	if !errors.Is(serveErr, injected) {
		t.Fatalf("startup diagnostic lost: %v", serveErr)
	}
}
