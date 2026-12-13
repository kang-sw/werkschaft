package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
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
