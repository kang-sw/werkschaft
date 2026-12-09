package main

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestPruneRemoteHolderAndQueuedWaiterAcrossLanes(t *testing.T) {
	o := pruneFixture(t)
	holder := startRemoteWorker(t, o.LockRoot, filepath.Join(wstestutil.CanonicalTempDir(t), "absent"), false)
	h := remoteStart(t, o.Root, "held", "lane", "echo", 0)
	h.Mode = wslockremote.ModeHold
	holder.send(t, h)
	holder.state(t, "held")
	waiter := startRemoteWorker(t, o.LockRoot, filepath.Join(wstestutil.CanonicalTempDir(t), "absent"), false)
	w := remoteStart(t, o.Root, "queued", "lane", "echo", 0)
	waiter.send(t, w)
	waiter.state(t, "queued")
	// Another lane protects an ephemeral run that is still in sync.
	ephemeral := startRemoteWorker(t, o.LockRoot, filepath.Join(wstestutil.CanonicalTempDir(t), "absent"), false)
	e := remoteStart(t, o.Root, "ephemeral", "other", "echo", 0)
	e.SyncMode = wslockremote.SyncModeEphemeral
	ephemeral.send(t, e)
	ephemeralWork := ephemeral.state(t, "syncing").WorkDir
	live, err := remotePruneLive(o.LockRoot)
	if err != nil || !live["project/held__lane"] || !live["project/queued__lane"] || !live["project/ephemeral__other"] {
		t.Fatal(live, err)
	}
	// Use the fixture's wall clock for a forced TTL sweep; real start touches
	// have already happened, and every candidate is deliberately expired.
	o.Now = func() time.Time { return time.Now().Add(200 * time.Hour) }
	idle := pruneDir(t, o, "Projects/project/idle__lane", 300*time.Hour, 1)
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, idle, false)
	pruneExists(t, ephemeralWork, true)
	for _, name := range []string{"held__lane", "queued__lane"} {
		pruneExists(t, filepath.Join(o.Root, "Projects", "project", name), true)
	}
	// Cancel waiter before releasing the holder, keeping ordering deterministic.
	waiter.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	waiter.control(t, wslockremote.ControlExit)
	waiter.wait(t, 0)
	ephemeral.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	ephemeral.control(t, wslockremote.ControlExit)
	ephemeral.wait(t, 0)
	holder.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	holder.control(t, wslockremote.ControlExit)
	holder.wait(t, 0)
}

func TestPruneRealIdentitylessQueuedRecordSkipsPass(t *testing.T) {
	o := pruneFixture(t)
	dir := filepath.Join(o.LockRoot, "legacy")
	l, err := wslock.New(dir, wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	boot := func() string {
		snap, err := l.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return snap.Boot
	}()
	_ = l.Close()
	id := uuid.NewString()
	// A malformed/unknown OS identity is still an active protocol entry and must
	// make the snapshot fail closed; pruning never guesses the old peer's workdir.
	name := "v1_" + boot + "_00000000000000000001_" + id + "_00000000000000000001_waiting"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("{\"version\":1}"), 0600); err != nil {
		t.Fatal(err)
	}
	idle := pruneDir(t, o, "Projects/p/idle__lane", 200*time.Hour, 1)
	if err := remotePrune(o); err == nil {
		t.Fatal("missing identity did not skip")
	}
	pruneExists(t, idle, true)
}

func TestPruneStartFieldsAndBackwardDefaults(t *testing.T) {
	f := newControllerFixture(t)
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, PruneTTLHours: 24, PruneMaxBytes: 1234}})
	opts := f.opts
	_, s, err := prepareLockRemote(&opts)
	if err != nil || s.PruneTTLHours != 24 || s.PruneMaxBytes != 1234 {
		t.Fatal(s, err)
	}
	// Old readers ignore optional start fields without changing legacy fields.
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var old struct{ Type, Lane, Domain string }
	if err := json.Unmarshal(raw, &old); err != nil || old.Type != s.Type || old.Domain != s.Domain {
		t.Fatal(old, err)
	}
	// No fields is the worker default 168h/0; the TTL fixture exercises deletion.
	o := pruneFixture(t)
	keep := pruneDir(t, o, "Projects/p/key__lane", 100*time.Hour, 1)
	gone := pruneDir(t, o, "Projects/p/old__lane", 169*time.Hour, 1)
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, keep, true)
	pruneExists(t, gone, false)
}

// TestPruneStartGocacheForwarding pins the controller-side forwarding of the
// additive Go cache prune limits: configured values reach the start frame
// unchanged, unset fields forward their effective defaults, and the negative
// disable sentinel survives intact.
func TestPruneStartGocacheForwarding(t *testing.T) {
	f := newControllerFixture(t)
	for _, tc := range []struct {
		name         string
		maxBytes     int64
		protectHours int
		wantBytes    int64
		wantHours    int
	}{
		{"configured", 4096, 7, 4096, 7},
		{"defaults", 0, 0, wslockremote.DefaultPruneGocacheMaxBytes, wslockremote.DefaultPruneGocacheProtectHours},
		{"disable sentinel", -1, 0, -1, wslockremote.DefaultPruneGocacheProtectHours},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, PruneGocacheMaxBytes: tc.maxBytes, PruneGocacheProtectHours: tc.protectHours}})
			opts := f.opts
			_, s, err := prepareLockRemote(&opts)
			if err != nil || s.PruneGocacheMaxBytes != tc.wantBytes || s.PruneGocacheProtectHours != tc.wantHours {
				t.Fatalf("%+v: %v", s, err)
			}
		})
	}
}

// TestPruneWorkerPayloadGocacheForwarding pins the controller-to-prune-worker
// hop: the start frame's Go cache limits travel inside the detached prune
// payload and reappear in remotePruneOptions, while a legacy payload without
// the additive fields decodes to zero limits.
func TestPruneWorkerPayloadGocacheForwarding(t *testing.T) {
	o := pruneFixture(t)
	s := wslockremote.Control{RemoteRoot: o.Root, PruneTTLHours: 24, PruneMaxBytes: 99, PruneGocacheMaxBytes: 4096, PruneGocacheProtectHours: 7}
	var payload string
	startRemotePruneWith(s, o.LockRoot, io.Discard, func(cmd *exec.Cmd) error {
		payload = cmd.Args[len(cmd.Args)-1]
		return nil
	})
	if payload == "" {
		t.Fatal("missing prune payload")
	}
	var got remotePruneOptions
	if code := lockRemotePruneWith([]string{payload}, func(opts remotePruneOptions) error { got = opts; return nil }); code != 0 {
		t.Fatal(code)
	}
	if got.Root != o.Root || got.LockRoot != o.LockRoot || got.TTLHours != 24 || got.MaxBytes != 99 || got.GocacheMaxBytes != 4096 || got.GocacheProtectHours != 7 {
		t.Fatalf("%+v", got)
	}
	legacy, err := json.Marshal(struct{ Root, LockRoot string }{o.Root, o.LockRoot})
	if err != nil {
		t.Fatal(err)
	}
	var legacyGot remotePruneOptions
	if code := lockRemotePruneWith([]string{string(legacy)}, func(opts remotePruneOptions) error { legacyGot = opts; return nil }); code != 0 {
		t.Fatal(code)
	}
	if legacyGot.GocacheMaxBytes != 0 || legacyGot.GocacheProtectHours != 0 || legacyGot.Root != o.Root {
		t.Fatalf("%+v", legacyGot)
	}
}

func TestPruneFailureHelperKeepsZeroExit(t *testing.T) {
	o := pruneFixture(t)
	// A directory at the timestamp path fails validation on every platform;
	// macOS can successfully open and lock a directory used as a lockfile.
	if err := os.Mkdir(filepath.Join(o.Root, ".ws-prune-last"), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(struct{ Root, LockRoot string }{o.Root, o.LockRoot})
	if err != nil {
		t.Fatal(err)
	}
	if code := lockRemotePruneMain([]string{string(raw)}); code != 0 {
		t.Fatal(code)
	}
	pruneExists(t, filepath.Join(o.Root, ".ws-prune-notice"), true)
}

func TestPruneWorkspaceLastUseSurvivesFullSyncRoot(t *testing.T) {
	o := pruneFixture(t)
	s := wslockremote.Control{RemoteRoot: o.Root, Project: "p", WorktreeKey: "key", Lane: "lane"}
	_, work, err := remoteLayout(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := remoteWorkspaceTouch(s, o.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	used, err := remoteWorkspaceLastUse(o.Root, "p", "key__lane", time.Time{})
	if err != nil || !used.Equal(o.Now().Add(-2*time.Hour)) {
		t.Fatal(used, err)
	}
}
