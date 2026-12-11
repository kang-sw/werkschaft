package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSessionIndexOfflineWritersReconciledBeforeLoaded(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	source := newFakeSource()
	now := time.Now().Truncate(time.Millisecond)
	opts := IndexOptions{Dir: dir, Source: source, Now: func() time.Time { return now }, LabelLookup: func(string) string { return "" }, SessionIndex: meta}
	for _, id := range []string{"unchanged", "modified", "visibility", "deleted", "active", "owned", "closed"} {
		reg := register(t, dir, id, project, now.Add(-time.Hour))
		reg.Hosted = true
		if id != "active" && id != "owned" && id != "closed" {
			reg.EndedAt = stampFor(now.Add(-time.Hour))
		}
		if id == "active" {
			reg.HeartbeatAt = stampFor(now)
		}
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		ageRegistration(t, dir, id)
	}
	first := NewIndex(opts)
	first.Refresh()
	first.Settle() // The persisted fixture includes completed store hydration.
	snap := loadIndexSnapshot(t, meta)
	// All mutations ignore session_index, just as an old binary/standalone MCP
	// and holder_exit do while the current daemon is offline.
	reg, _ := ReadRegistration(dir, "modified")
	reg.Harness = "codex"
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	if err := WriteSessionHidden(dir, "visibility", true); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(SessionDir(dir, "deleted")); err != nil {
		t.Fatal(err)
	}
	reg, _ = ReadRegistration(dir, "active")
	exit := 17
	reg.HostExitCode = &exit
	reg.EndedAt = stampFor(now)
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	register(t, dir, "offlinecreated", project, now)
	// Drop all in-process parse caches to make this a real cold cache fixture.
	registrationCache.mu.Lock()
	registrationCache.entries = nil
	registrationCache.mu.Unlock()
	source = newFakeSource()
	opts.Source = source
	opts.OwnedLive = func(id string) bool { return id == "owned" }
	opts.ClosedAt = func(id string) string {
		if id == "closed" {
			return stampFor(now)
		}
		return ""
	}
	reconciled := map[string]bool{}
	opts.ReconcileRegistration = func(r Registration) Registration { reconciled[r.ReplyID] = true; return r }
	x := NewIndex(opts)
	x.HydrateFromSnapshot(snap)
	if x.Loaded() {
		t.Fatal("hydration marked ready")
	}
	x.Refresh()
	if !x.Loaded() {
		t.Fatal("reconciliation not ready")
	}
	if s, _ := x.Session("modified"); s.Harness != "codex" {
		t.Fatalf("old writer registration: %+v", s)
	}
	if s, _ := x.Session("visibility"); !s.Hidden {
		t.Fatal("visibility-only old writer missed")
	}
	if _, ok := x.Session("deleted"); ok {
		t.Fatal("removed old writer row survived")
	}
	if s, _ := x.Session("active"); s.HostExitCode == nil || *s.HostExitCode != 17 || s.EndedAt == "" {
		t.Fatalf("holder exit missed: %+v", s)
	}
	if _, ok := x.Session("offlinecreated"); !ok {
		t.Fatal("offline MCP row missing at readiness")
	}
	if s, _ := x.Session("closed"); s.EndedAt == "" {
		t.Fatal("runner ClosedAt overlay missed")
	}
	for _, id := range []string{"modified", "visibility", "active", "owned", "closed", "offlinecreated"} {
		if !reconciled[id] {
			t.Fatalf("%s registration not reconciled before Loaded", id)
		}
	}
	x.Settle() // Cold store reads follow the whole-registry reconciliation above.
	for _, id := range []string{"modified", "visibility", "active", "owned", "closed", "offlinecreated"} {
		if source.readCounts()[id] != 1 {
			t.Fatalf("%s not hydrated: reads=%v", id, source.readCounts())
		}
	}
	if source.readCounts()["unchanged"] != 0 {
		t.Fatal("unchanged frozen source reread")
	}
	if _, ok := loadIndexSnapshot(t, meta).SessionIndex["deleted"]; ok {
		t.Fatal("crash orphan persisted")
	}
	// The public readiness barrier must include all offline registry changes.
	x.Close()
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	register(t, dir, "readycreated", project, now)
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Sessions: source, PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	wstestutil.WaitSignal(t, "offline sessions reconciled before initial ready", d.InitialRefreshDone())
	if _, ok := d.Index().Session("readycreated"); !ok || !d.Index().Loaded() {
		t.Fatal("offline row absent at InitialRefreshDone")
	}
	if !d.Index().hierarchyReady("readycreated") {
		t.Fatal("offline session unavailable to readiness consumers")
	}
}

func TestSessionIndexPruneFailureAndCrashOrphan(t *testing.T) {
	for _, fail := range []bool{true, false} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			dir, project := t.TempDir(), t.TempDir()
			meta, _ := openTestMetaStore(t, dir)
			now := time.Now()
			register(t, dir, "pruneindex", project, now.Add(-time.Hour))
			ageRegistration(t, dir, "pruneindex")
			x := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), SessionIndex: meta})
			t.Cleanup(x.Close)
			x.Refresh()
			x.Settle()
			snap := loadIndexSnapshot(t, meta)
			// The crashed process must be offline before its registration disappears.
			x.Close()
			original := removeSessionDir
			t.Cleanup(func() { removeSessionDir = original })
			if fail {
				removeSessionDir = func(string) error { return errors.New("locked by fixture") }
			}
			callbacks := 0
			count := pruneRegistrationsWith(dir, now, time.Minute, func(string) (agentRecordEnd, bool) { return agentRecordEnd{}, false }, nil, func(string, bool) { callbacks++ })
			if fail {
				if count != 0 || callbacks != 0 || len(loadIndexSnapshot(t, meta).SessionIndex) != 1 {
					t.Fatal("failed removal lost metadata")
				}
				if _, err := os.Stat(SessionDir(dir, "pruneindex")); err != nil {
					t.Fatal(err)
				}
			} else {
				// Simulate a crash after successful filesystem removal, before the metadata
				// callback: deliberately leave the SQLite row present.
				if rows := len(loadIndexSnapshot(t, meta).SessionIndex); count != 1 || callbacks != 1 || rows != 1 {
					t.Fatalf("crash fixture not orphaned: count=%d callbacks=%d metadata rows=%d", count, callbacks, rows)
				}
				cold := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), SessionIndex: meta})
				t.Cleanup(cold.Close)
				cold.HydrateFromSnapshot(snap)
				cold.Refresh()
				if sessions, rows := len(cold.Sessions()), len(loadIndexSnapshot(t, meta).SessionIndex); sessions != 0 || rows != 0 {
					t.Fatalf("crash orphan not self-healed: sessions=%d metadata rows=%d", sessions, rows)
				}
			}
		})
	}
}

func TestSessionIndexInvalidHydrationAndUnseededRestart(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	register(t, dir, "unseeded", project, time.Now().Add(-time.Hour))
	if err := meta.PutSessionIndex(context.Background(), wsmeta.SessionIndexEntry{ReplyID: "unseeded", RegistrationJSON: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	snap := loadIndexSnapshot(t, meta)
	source := newFakeSource()
	x := NewIndex(IndexOptions{Dir: dir, Source: source, SessionIndex: meta})
	x.HydrateFromSnapshot(snap)
	if len(x.Sessions()) != 0 {
		t.Fatal("partly seeded rows hydrated")
	}
	x.Refresh()
	x.Settle() // The marker covers membership; full backfill drains afterwards.
	if source.readCounts()["unseeded"] != 1 || !loadIndexSnapshot(t, meta).SessionIndexSeeded {
		t.Fatal("unseeded restart skipped full backfill")
	}
}

func TestSessionIndexHydrationPreservesStartupHookRead(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	source := newFakeSource()
	reg := register(t, dir, "startuprow", project, time.Now().Add(-time.Hour))
	reg.EndedAt = stampFor(time.Now().Add(-time.Minute))
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	ageRegistration(t, dir, reg.ReplyID)
	opts := IndexOptions{Dir: dir, Source: source, SessionIndex: meta}
	first := NewIndex(opts)
	first.Refresh()
	first.Settle() // The persisted fixture includes completed store hydration.
	snap := loadIndexSnapshot(t, meta)
	source.set(reg.ReplyID, SessionData{Fingerprint: "new startup evidence"})
	next := NewIndex(opts)
	next.RefreshSession(reg.ReplyID)
	before, _ := next.Session(reg.ReplyID)
	next.HydrateFromSnapshot(snap)
	after, _ := next.Session(reg.ReplyID)
	if !before.equal(after) || next.sessions[reg.ReplyID].fingerprint != "new startup evidence" {
		t.Fatal("hydration rolled back startup hook read")
	}
	next.Refresh()
	if loadIndexSnapshot(t, meta).SessionIndex[reg.ReplyID].Fingerprint != "new startup evidence" {
		t.Fatal("pending startup write not flushed")
	}
}
