package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func pruneFixture(t *testing.T) remotePruneOptions {
	t.Helper()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return remotePruneOptions{Root: wstestutil.CanonicalTempDir(t), LockRoot: wstestutil.CanonicalTempDir(t), Now: func() time.Time { return now }, Settle: func(time.Duration) {}}
}
func pruneDir(t *testing.T, o remotePruneOptions, rel string, age time.Duration, n int) string {
	t.Helper()
	path := filepath.Join(o.Root, filepath.FromSlash(rel))
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if n > 0 {
		if err := os.WriteFile(filepath.Join(path, "data"), make([]byte, n), 0600); err != nil {
			t.Fatal(err)
		}
	}
	at := o.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}
func pruneExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Lstat(path)
	if want && err != nil || !want && !os.IsNotExist(err) {
		t.Fatalf("path %s exists=%v want=%v err=%v", path, err == nil, want, err)
	}
}
func TestPruneTTLProtectionAndLinks(t *testing.T) {
	o := pruneFixture(t)
	idle := pruneDir(t, o, "Projects/p/idle__lane", 200*time.Hour, 4)
	live := pruneDir(t, o, "Projects/p/held__lane", 200*time.Hour, 40)
	queued := pruneDir(t, o, "Projects/q/queued__other", 200*time.Hour, 40)
	common := pruneDir(t, o, "Common/p/cache", 300*time.Hour, 40)
	outside := wstestutil.CanonicalTempDir(t)
	marker := filepath.Join(outside, "keep")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, outside, filepath.Join(idle, "link"))
	// Creating the link changed root mtime; sidecar remains authoritative.
	s := wslockremote.Control{RemoteRoot: o.Root, Project: "p", WorktreeKey: "idle", Lane: "lane"}
	if err := remoteWorkspaceTouch(s, o.Now().Add(-200*time.Hour)); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, outside, filepath.Join(o.Root, "Projects", "p", "linked__lane"))
	o.Snapshot = func() (map[string]bool, error) {
		return map[string]bool{"p/held__lane": true, "q/queued__other": true}, nil
	}
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, idle, false)
	for _, p := range []string{live, queued, common, marker, filepath.Join(o.Root, "Projects", "p", "linked__lane")} {
		pruneExists(t, p, true)
	}
}
func TestPruneStorageProtection(t *testing.T) {
	for _, p := range []string{"/storage", "/storage/data", "/storage/data/..", "/storage/data/../other"} {
		if !remotePruneProtected(p) {
			t.Errorf("unprotected %s", p)
		}
	}
	for _, p := range []string{"/storage/project/cache/Projects/p/key__lane", "/storage-other", "/tmp/storage/data"} {
		if remotePruneProtected(p) {
			t.Errorf("overprotected %s", p)
		}
	}
	o := pruneFixture(t)
	for _, p := range []string{o.Root, filepath.Join(o.Root, "Common", "p"), filepath.Join(o.Root, "..", "outside")} {
		if remotePruneConfined(o.Root, p) == nil {
			t.Errorf("accepted %s", p)
		}
	}
}
func TestPruneLRUBudgetExcludesLive(t *testing.T) {
	o := pruneFixture(t)
	o.MaxBytes = 11
	oldest := pruneDir(t, o, "Projects/p/old__lane", 5*time.Hour, 10)
	middle := pruneDir(t, o, "Projects/p/mid__lane", 4*time.Hour, 10)
	newest := pruneDir(t, o, "Projects/p/new__lane", 3*time.Hour, 10)
	live := pruneDir(t, o, "Projects/p/live__lane", 200*time.Hour, 100)
	o.Snapshot = func() (map[string]bool, error) { return map[string]bool{"p/live__lane": true}, nil }
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, oldest, false)
	pruneExists(t, middle, false)
	pruneExists(t, newest, true)
	pruneExists(t, live, true)
}
func TestPruneHourlyAndConcurrentGate(t *testing.T) {
	o := pruneFixture(t)
	idle := pruneDir(t, o, "Projects/p/old__lane", 200*time.Hour, 1)
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	joined := make(chan struct{})
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "prune worker joined", joined)
	})
	deadline := wstestutil.Deadline(t, 0)
	o.BeforeAdmission = func() {
		close(entered)
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case <-release:
		case <-timer.C:
			t.Error("prune admission gate was not released")
		}
	}
	done := make(chan error, 1)
	go func() { defer close(joined); done <- remotePrune(o) }()
	wstestutil.WaitSignal(t, "prune admission entered", entered)
	// The first process owns the pass lock at a known boundary.
	second := o
	second.BeforeAdmission = func() { t.Error("second pass entered") }
	if err := remotePrune(second); err != nil {
		t.Fatal(err)
	}
	unblock()
	wstestutil.WaitSignal(t, "prune pass completed", joined)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	pruneExists(t, idle, false)
	fresh := pruneDir(t, o, "Projects/p/again__lane", 200*time.Hour, 1)
	o.BeforeAdmission = nil
	now := o.Now()
	o.Now = func() time.Time { return now.Add(59 * time.Minute) }
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, fresh, true)
	o.Now = func() time.Time { return now.Add(time.Hour) }
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, fresh, false)
}
func TestPruneUnknownLiveRecordSkipsEverything(t *testing.T) {
	o := pruneFixture(t)
	idle := pruneDir(t, o, "Projects/p/old__lane", 200*time.Hour, 1)
	trash := pruneDir(t, o, "Projects/p/.ws-prune-trash/old", 200*time.Hour, 1)
	o.Snapshot = func() (map[string]bool, error) {
		return nil, errors.New("prune skipped: lock record lacks workspace identity")
	}
	if err := remotePrune(o); err == nil || !strings.Contains(err.Error(), "lacks workspace") {
		t.Fatal(err)
	}
	pruneExists(t, idle, true)
	pruneExists(t, trash, true)
}
func TestPruneStaleEphemeralStagingAndTrash(t *testing.T) {
	o := pruneFixture(t)
	old := pruneDir(t, o, "Projects/p/.ws-ephemeral/key__lane__123", 25*time.Hour, 1)
	young := pruneDir(t, o, "Projects/p/.ws-ephemeral/key__lane__124", 23*time.Hour, 1)
	busy := pruneDir(t, o, "Projects/p/.ws-ephemeral/busy__lane__125", 25*time.Hour, 1)
	stage := pruneDir(t, o, "Projects/p/key__lane/.ws-staging/nonce", 25*time.Hour, 1)
	busyStage := pruneDir(t, o, "Projects/p/busy__lane/.ws-staging/nonce", 25*time.Hour, 1)
	trash := pruneDir(t, o, "Projects/p/.ws-prune-trash/leftover", 25*time.Hour, 1)
	o.Snapshot = func() (map[string]bool, error) { return map[string]bool{"p/busy__lane": true}, nil }
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{old, stage, trash} {
		pruneExists(t, p, false)
	}
	for _, p := range []string{young, busy, busyStage} {
		pruneExists(t, p, true)
	}
}
func TestPruneAdmissionInterleavingAndDeleteOutsideGate(t *testing.T) {
	o := pruneFixture(t)
	o.MaxBytes = 1
	path := pruneDir(t, o, "Projects/p/key__lane", 10*time.Hour, 20)
	s := wslockremote.Control{RemoteRoot: o.Root, Project: "p", WorktreeKey: "key", Lane: "lane"}
	// A worker enters after the size pre-scan and updates last-use before it
	// publishes. The pass cannot acquire admission while that shared gate is held.
	o.BeforeAdmission = func() {
		gate, err := remoteWorkspaceAdmission(s)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = gate.Close() })
		if err := remoteWorkspaceTouch(s, o.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, path, true)
	// Separate sweep proves deletion happens with admission already released.
	p := pruneFixture(t)
	pruneDir(t, p, "Projects/p/key__lane", 200*time.Hour, 20)
	p.Remove = func(path string) error {
		gate := flock.New(filepath.Join(p.Root, ".ws-prune-admission.lock"))
		ok, err := gate.TryRLock()
		if err != nil || !ok {
			t.Errorf("delete held admission: %v %v", ok, err)
		}
		_ = gate.Close()
		return os.RemoveAll(path)
	}
	if err := remotePrune(p); err != nil {
		t.Fatal(err)
	}
}
func TestPruneFailureLeavesJobResult(t *testing.T) {
	o := pruneFixture(t)
	pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 1)
	var diagnostic bytes.Buffer
	o.Remove = func(string) error { return os.ErrPermission }
	raw, err := json.Marshal(struct{ Root, LockRoot string }{o.Root, o.LockRoot})
	if err != nil {
		t.Fatal(err)
	}
	code := lockRemotePruneWith([]string{string(raw)}, func(remotePruneOptions) error { return remotePrune(o) })
	if code != 0 {
		t.Fatal(code)
	}
	notice, err := os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
	if err != nil || !strings.Contains(string(notice), "permission") {
		t.Fatal(string(notice), err)
	}
	diagnostic.Reset()
	s := wslockremote.Control{RemoteRoot: o.Root}
	startRemotePruneWith(s, o.LockRoot, &diagnostic, func(cmd *exec.Cmd) error {
		if cmd.Stdin != nil || cmd.Stdout != nil || cmd.Stderr != nil {
			t.Error("inherited request pipes")
		}
		return os.ErrPermission
	})
	if !strings.Contains(diagnostic.String(), "prune launch notice") {
		t.Fatal(diagnostic.String())
	}
}
func TestPruneConcurrentAdmissionProtectsWorkspace(t *testing.T) {
	o := pruneFixture(t)
	path := pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 1)
	renamed, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	o.AfterRename = func() { once.Do(func() { close(renamed) }); <-release }
	done := make(chan error, 1)
	go func() { done <- remotePrune(o) }()
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	select {
	case <-renamed:
	case err := <-done:
		t.Fatalf("prune returned before rename: %v", err)
	}
	s := wslockremote.Control{RemoteRoot: o.Root, Project: "p", WorktreeKey: "key", Lane: "lane"}
	gate, err := remoteWorkspaceAdmission(s)
	if err != nil {
		t.Fatal(err)
	}
	_, work, err := remoteLayout(s)
	if err != nil {
		t.Fatal(err)
	}
	if work != path {
		t.Fatal(work, path)
	}
	if err := os.WriteFile(filepath.Join(work, "new-job"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	_ = gate.Close()
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	pruneExists(t, filepath.Join(work, "new-job"), true)
}
