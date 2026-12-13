package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscron"
	"github.com/kang-sw/devenv/internal/wsmeta"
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
