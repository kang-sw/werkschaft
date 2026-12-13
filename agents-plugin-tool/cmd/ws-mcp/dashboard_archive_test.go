package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscron"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDashboardArchiveRuntimeCronProtection(t *testing.T) {
	dir := t.TempDir()
	store, err := wsmeta.Open(dir, wsmeta.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	rec := wsagent.Record{SchemaVersion: 1, ReplyID: "owner", WSKey: "key", Root: dir, Lead: true, ClosedAt: "2026-12-01T00:00:00Z"}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.PutRecord(context.Background(), rec.ReplyID, "", raw); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	runner := wsagent.NewRunner(wsagent.Options{Dir: dir})
	runner.SetMeta(store, snap)
	defer runner.Close()
	if err = runner.AdoptArchived(rec.ReplyID); err != nil {
		t.Fatal(err)
	}
	host := &cronHost{}
	runtime := dashboardArchiveRuntime{Runner: runner, cron: host}
	if f := runtime.ArchiveFacts([]string{"owner"})["owner"]; !f.Known || !f.Busy {
		t.Fatalf("unbound scheduler not protected: %+v", f)
	}
	cronStore, err := wscron.OpenStore(filepath.Join(dir, wscron.StoreName))
	if err != nil {
		t.Fatal(err)
	}
	sched, err := wscron.New(wscron.Options{Store: cronStore, Sessions: &fixedLeads{leads: map[string]bool{"owner": true}}})
	if err != nil {
		_ = cronStore.Close()
		t.Fatal(err)
	}
	defer sched.Close()
	host.sched.Store(sched)
	if _, _, err = sched.Add("owner", "tick", "@daily", "prompt", ""); err != nil {
		t.Fatal(err)
	}
	f := runtime.ArchiveFacts([]string{"owner"})["owner"]
	if !f.CronScheduled || f.Busy {
		t.Fatalf("scheduler facts=%+v", f)
	}
}

func TestDashboardArchiveRuntimeWaitArchiveReady(t *testing.T) {
	dir := t.TempDir()
	runner := wsagent.NewRunner(wsagent.Options{Dir: dir})
	defer runner.Close()
	host := newCronHost()
	rt := dashboardArchiveRuntime{Runner: runner, cron: host}

	// Cancellation unblocks while startupLoaded / cron.ready are still open.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := rt.WaitArchiveReady(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitArchiveReady(canceled) = %v, want context.Canceled", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- rt.WaitArchiveReady(context.Background())
	}()

	// Finish runner startup first; WaitArchiveReady must still wait for cron.ready.
	runner.Start(nil)
	select {
	case err := <-done:
		t.Fatalf("WaitArchiveReady returned early after runner start: %v", err)
	default:
	}

	host.markReady()
	var waitErr error
	wstestutil.Wait(t, "WaitArchiveReady resolved after cron ready", func() (bool, string) {
		select {
		case waitErr = <-done:
			return true, "resolved"
		default:
			return false, "waiting"
		}
	})
	if waitErr != nil {
		t.Fatalf("WaitArchiveReady = %v", waitErr)
	}
}

// doneProbeCtx is a never-canceled (until cleanup) context that reports each
// ctx.Done() evaluation, and whether it came from inside the runner's
// WaitStartupLoaded select. A waiter evaluates ctx.Done() only once it has
// captured its gate channel and entered that gate's select, so the report is
// the fixture boundary for which gate the waiter is parked on.
type doneProbeCtx struct {
	context.Context
	done  chan struct{}
	calls chan bool
}

func (c *doneProbeCtx) Done() <-chan struct{} {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	inRunner := false
	for {
		f, more := frames.Next()
		if strings.HasSuffix(f.Function, "wsagent.(*Runner).WaitStartupLoaded") {
			inRunner = true
			break
		}
		if !more {
			break
		}
	}
	c.calls <- inRunner
	return c.done
}

func (c *doneProbeCtx) Err() error {
	select {
	case <-c.done:
		return context.Canceled
	default:
		return nil
	}
}

// With cron already ready and the runner not yet started, WaitArchiveReady is
// parked on the runner's startupLoaded gate, and Start wakes that pre-Start
// waiter: Start must close the channel the waiter captured rather than
// install a fresh one.
func TestDashboardArchiveRuntimeWaitArchiveReadyWaitsForRunnerStart(t *testing.T) {
	runner := wsagent.NewRunner(wsagent.Options{Dir: t.TempDir()})
	t.Cleanup(runner.Close)
	host := newCronHost()
	host.markReady()
	rt := dashboardArchiveRuntime{Runner: runner, cron: host}

	ctx := &doneProbeCtx{Context: context.Background(), done: make(chan struct{}), calls: make(chan bool, 8)}
	result := make(chan error, 1)
	go func() { result <- rt.WaitArchiveReady(ctx) }()
	// Cleanup cancels a waiter a failed assertion left parked, then joins it.
	t.Cleanup(func() {
		close(ctx.done)
		<-result
	})

	// The first ctx.Done() evaluation is the runner gate's select. Were the
	// runner gate missing, it would be the (ready) cron gate's, which returns.
	var inRunner bool
	wstestutil.Wait(t, "waiter entered its first gate", func() (bool, string) {
		select {
		case inRunner = <-ctx.calls:
			return true, "entered"
		default:
			return false, "no gate entered"
		}
	})
	if !inRunner {
		t.Fatal("WaitArchiveReady passed the runner startup gate before Start")
	}
	// Parked in that select, the waiter can return only after startupLoaded
	// closes (Start) or ctx ends (cleanup only), so no result exists yet.
	select {
	case err := <-result:
		t.Fatalf("WaitArchiveReady returned before runner Start: %v", err)
	default:
	}

	runner.Start(nil)
	var waitErr error
	wstestutil.Wait(t, "pre-Start waiter woke on runner Start", func() (bool, string) {
		select {
		case waitErr = <-result:
			result <- waitErr // keep it for the cleanup join
			return true, "resolved"
		default:
			return false, "still parked"
		}
	})
	if waitErr != nil {
		t.Fatalf("WaitArchiveReady = %v", waitErr)
	}
	// After the runner gate it passed the (ready) cron gate.
	if got := <-ctx.calls; got {
		t.Fatal("second gate evaluation was the runner gate again, want cron")
	}
}
