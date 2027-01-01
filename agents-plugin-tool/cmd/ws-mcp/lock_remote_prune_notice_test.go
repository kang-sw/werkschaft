package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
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

func TestPruneNoticeEncodingAndLegacy(t *testing.T) {
	o := pruneFixture(t)
	notice := remotePruneNotice{Timestamp: o.Now(), SweepID: "sweep-1", ReclaimedBytes: 123, Failure: strings.Repeat("<\n\x00雪", 8000)}
	if err := remotePublishPruneNotice(o.Root, notice); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
	if err != nil || len(raw) > remotePruneNoticeLimit || !json.Valid(raw) {
		t.Fatalf("encoded notice bytes=%d err=%v", len(raw), err)
	}
	got, err := remoteReadPruneNotice(o.Root)
	if err != nil || !got.Timestamp.Equal(notice.Timestamp) || got.SweepID != notice.SweepID || got.ReclaimedBytes != 123 || got.Failure == "" {
		t.Fatal(got, err)
	}
	// No TTL: an unresolved failure retains its recorded timestamp indefinitely.
	want := remotePriorPruneNotice(o.Root)
	if !strings.Contains(want, o.Now().Format(time.RFC3339)) || !strings.Contains(want, "sweep-1") || !strings.Contains(want, "reclaimed_bytes=123") {
		t.Fatal(want)
	}
	legacy := "2020-01-02T03:04:05Z prune notice: legacy failure\n"
	controllerPut(t, filepath.Join(o.Root, ".ws-prune-notice"), legacy)
	got, err = remoteReadPruneNotice(o.Root)
	if err != nil || got.Timestamp.Format(time.RFC3339) != "2020-01-02T03:04:05Z" || got.SweepID != "legacy" || !strings.Contains(remotePriorPruneNotice(o.Root), "legacy failure") {
		t.Fatal(got, err)
	}
}

func TestPruneNoticeReaderRejectsUnsafe(t *testing.T) {
	for _, kind := range []string{"directory", "symlink", "oversize", "malformed", "missing-fields", "empty", "ancestor"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			path := filepath.Join(o.Root, ".ws-prune-notice")
			switch kind {
			case "directory":
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				outside := filepath.Join(wstestutil.CanonicalTempDir(t), "outside")
				controllerPut(t, outside, "must not read")
				mustSymlink(t, outside, path)
			case "oversize":
				controllerPut(t, path, strings.Repeat("x", remotePruneNoticeLimit+1))
			case "malformed":
				controllerPut(t, path, "{broken")
			case "missing-fields":
				controllerPut(t, path, "{}")
			case "empty":
				controllerPut(t, path, "")
			case "ancestor":
				controllerPut(t, path, "must not read")
				alias := filepath.Join(wstestutil.CanonicalTempDir(t), "alias")
				mustSymlink(t, o.Root, alias)
				o.Root = alias
			}
			if _, err := remoteReadPruneNotice(o.Root); err == nil {
				t.Fatal("unsafe notice accepted")
			}
			if text := remotePriorPruneNotice(o.Root); text != "" {
				t.Fatal(text)
			}
		})
	}
}

func TestPruneNoticeRetryGates(t *testing.T) {
	o := pruneFixture(t)
	at := o.Now()
	now := at
	o.Now = func() time.Time { return now }
	fail := true
	sweeps := 0
	o.Snapshot = func() (map[string]bool, error) {
		sweeps++
		if fail {
			return nil, errors.New("snapshot unavailable")
		}
		return map[string]bool{}, nil
	}
	if err := remotePrune(o); err == nil {
		t.Fatal("expected failure")
	}
	prior, err := remoteReadPruneNotice(o.Root)
	if err != nil || !prior.Timestamp.Equal(at) || prior.SweepID == "" {
		t.Fatal(prior, err)
	}
	s := wslockremote.Control{RemoteRoot: o.Root}
	launches := 0
	launch := func(*exec.Cmd) error { launches++; return nil }
	now = at.Add(15*time.Minute - time.Nanosecond)
	startRemotePruneAt(s, o.LockRoot, io.Discard, launch, now)
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	if launches != 0 || sweeps != 1 {
		t.Fatal(launches, sweeps)
	}
	now = at.Add(15 * time.Minute)
	startRemotePruneAt(s, o.LockRoot, io.Discard, launch, now)
	if launches != 1 {
		t.Fatal(launches)
	}
	fail = false
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, filepath.Join(o.Root, ".ws-prune-notice"), false)
	if sweeps != 2 {
		t.Fatal(sweeps)
	}
	cleanAt := now
	now = cleanAt.Add(time.Hour - time.Nanosecond)
	startRemotePruneAt(s, o.LockRoot, io.Discard, launch, now)
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	if launches != 1 || sweeps != 2 {
		t.Fatal(launches, sweeps)
	}
	now = cleanAt.Add(time.Hour)
	startRemotePruneAt(s, o.LockRoot, io.Discard, launch, now)
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	if launches != 2 || sweeps != 3 {
		t.Fatal(launches, sweeps)
	}
}

func TestPruneNoticeSkipsRetainUnresolved(t *testing.T) {
	for _, kind := range []string{"single-flight", "guard", "too-soon", "admission", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			controllerPut(t, filepath.Join(o.Root, ".ws-prune-notice"), "2020-01-01T00:00:00Z prune notice: unresolved")
			before, _ := os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
			switch kind {
			case "single-flight":
				lock := flock.New(filepath.Join(o.Root, ".ws-prune.lock"))
				if ok, err := lock.TryLock(); !ok || err != nil {
					t.Fatal(ok, err)
				}
				defer lock.Close()
			case "guard":
				o.GuardProcesses = []string{"blocked"}
				o.Guard = remoteGuardDeps{Lister: fixedGuardLister("blocked")}
			case "too-soon":
				path := filepath.Join(o.Root, ".ws-prune-last")
				controllerPut(t, path, "")
				if err := os.Chtimes(path, o.Now(), o.Now()); err != nil {
					t.Fatal(err)
				}
			case "admission":
				lock := flock.New(filepath.Join(o.Root, ".ws-prune-admission.lock"))
				if ok, err := lock.TryRLock(); !ok || err != nil {
					t.Fatal(ok, err)
				}
				defer lock.Close()
			case "invalid":
				o.TTLHours = -1
			}
			err := remotePrune(o)
			if (kind == "invalid") != (err != nil) {
				t.Fatal(err)
			}
			after, readErr := os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
			if readErr != nil || !bytes.Equal(before, after) {
				t.Fatal(string(after), readErr)
			}
			if kind != "too-soon" && kind != "admission" {
				pruneExists(t, filepath.Join(o.Root, ".ws-prune-last"), false)
			}
		})
	}
}

func TestPruneNoticeConfirmedAccounting(t *testing.T) {
	for _, kind := range []string{"removed", "failure", "unconfirmed", "restored", "cache-and-workspace", "trash", "gocache", "gocache-gone", "partial"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			o.Accounting = &remotePruneAccounting{}
			want := int64(7)
			pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 7)
			switch kind {
			case "failure":
				o.Remove = func(string) error { return os.ErrPermission }
				want = 0
			case "unconfirmed":
				o.Remove = func(string) error { return nil }
				want = 0
			case "restored":
				snapshots := 0
				o.Snapshot = func() (map[string]bool, error) {
					snapshots++
					return map[string]bool{"p/key__lane": snapshots > 1}, nil
				}
				want = 0
			case "cache-and-workspace":
				o.CacheSubpaths, o.CacheMaxBytes, o.MaxBytes = []string{"build"}, 1, 1
				pruneDir(t, o, "Projects/p/key__lane/build", time.Hour, 11)
				// Trim the cache first, then evict the remaining workspace
				// by budget. The two confirmed removals must not overlap.
				pruneDir(t, o, "Projects/p/key__lane", time.Hour, 0)
				want += 11
			case "partial":
				pruneDir(t, o, "Projects/p/other__lane", 200*time.Hour, 11)
				removals := 0
				o.Remove = func(path string) error {
					removals++
					if removals == 2 {
						return os.ErrPermission
					}
					return os.RemoveAll(path)
				}
				// Trash enumeration order is independent of UUID names.
				// Capture the first confirmed removal's actual size.
				remove := o.Remove
				o.Remove = func(path string) error {
					size, err := remotePruneSize(path)
					if err != nil {
						t.Fatal(err)
					}
					err = remove(path)
					if err == nil {
						want = size
					}
					return err
				}
			case "trash":
				pruneDir(t, o, "Projects/p/.ws-prune-trash/leftover", time.Hour, 11)
				want += 11
			case "gocache", "gocache-gone":
				o.GocacheMaxBytes, o.GocacheProtectHours = 1, 1
				goCacheFile(t, o, "00/file", 200*time.Hour, 11)
				want += 11
				if kind == "gocache-gone" {
					o.RemoveFile = func(path string) error {
						if err := os.Remove(path); err != nil {
							t.Fatal(err)
						}
						return os.ErrNotExist // Another remover won; no credit.
					}
					want -= 11
				}
			}
			err := remotePrune(o)
			if (kind == "failure" || kind == "unconfirmed" || kind == "partial") != (err != nil) {
				t.Fatal(err)
			}
			if o.Accounting.ReclaimedBytes != want {
				t.Fatalf("reclaimed=%d want=%d", o.Accounting.ReclaimedBytes, want)
			}
			if err != nil {
				notice, readErr := remoteReadPruneNotice(o.Root)
				if readErr != nil || notice.ReclaimedBytes != want {
					t.Fatal(notice, readErr)
				}
			}
		})
	}
}

func TestPruneNoticeWorkerBeforeRefusal(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold, wslockremote.ModeProbe} {
		for _, legacy := range []bool{false, true} {
			t.Run(mode+"/"+map[bool]string{true: "legacy", false: "structured"}[legacy], func(t *testing.T) {
				s := diskGuardWorkerStart(t)
				s.Mode = mode
				if legacy {
					controllerPut(t, filepath.Join(s.RemoteRoot, ".ws-prune-notice"), "2020-01-02T03:04:05Z prune notice: unresolved")
				} else if err := remotePublishPruneNotice(s.RemoteRoot, remotePruneNotice{Timestamp: time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC), SweepID: "prior-sweep", ReclaimedBytes: 42, Failure: "unresolved"}); err != nil {
					t.Fatal(err)
				}
				s.DiskGuard = diskGuardPolicy(100, "")
				s.GuardProcesses = []string{"blocked"}
				for repeat := 0; repeat < 2; repeat++ {
					p := directGuardWorker(t, remoteGuardDeps{Lister: fixedGuardLister("blocked"), AvailableBytes: func(string) (int64, error) { return 0, nil }})
					p.send(t, s)
					notice := p.control(t, wslockremote.ControlNotice)
					if !strings.Contains(notice.Text, "2020-01-02T03:04:05Z") || !strings.Contains(notice.Text, "unresolved") {
						t.Fatal(notice)
					}
					if !legacy && (!strings.Contains(notice.Text, "prior-sweep") || !strings.Contains(notice.Text, "reclaimed_bytes=42")) {
						t.Fatal(notice)
					}
					if mode == wslockremote.ModeProbe {
						p.control(t, wslockremote.ControlExit)
						diskGuardWorkerJoined(t, p, false)
					} else {
						if m := p.control(t, wslockremote.ControlError); m.Code != "disk_guard" {
							t.Fatal(m)
						}
						diskGuardWorkerJoined(t, p, true)
					}
				}
			})
		}
	}
}

func TestPruneNoticeInvalidStartDoesNotRead(t *testing.T) {
	s := diskGuardWorkerStart(t)
	controllerPut(t, filepath.Join(s.RemoteRoot, ".ws-prune-notice"), "2020-01-02T03:04:05Z prune notice: unresolved")
	s.WorktreeKey = "../invalid"
	p := directGuardWorker(t, remoteGuardDeps{})
	p.send(t, s)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case m := <-p.c.Controls():
		if m.Type != wslockremote.ControlError || m.Code != "protocol" {
			t.Fatal(m)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	diskGuardWorkerJoined(t, p, true)
}

func TestPruneNoticeSweepOwnsPublication(t *testing.T) {
	o := pruneFixture(t)
	controllerPut(t, filepath.Join(o.Root, ".ws-prune-notice"), "2020-01-02T03:04:05Z prune notice: unresolved")
	entered, release, joined := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var result error
	o.BeforeAdmission = func() { close(entered); <-release }
	go func() { defer close(joined); result = remotePrune(o) }()
	released := false
	unblock := func() {
		if !released {
			released = true
			close(release)
		}
	}
	defer func() { unblock(); wstestutil.WaitSignal(t, "owning sweep joined", joined) }()
	wstestutil.WaitSignal(t, "owning sweep holds single-flight lock", entered)
	skip := o
	skip.BeforeAdmission = func() { t.Error("concurrent sweep passed single-flight gate") }
	if err := remotePrune(skip); err != nil {
		t.Fatal(err)
	}
	if text := remotePriorPruneNotice(o.Root); !strings.Contains(text, "unresolved") {
		t.Fatal(text)
	}
	unblock()
	wstestutil.WaitSignal(t, "clean sweep completed", joined)
	if result != nil {
		t.Fatal(result)
	}
	pruneExists(t, filepath.Join(o.Root, ".ws-prune-notice"), false)
}

func TestPruneNoticeConcurrentReaders(t *testing.T) {
	o := pruneFixture(t)
	controllerPut(t, filepath.Join(o.Root, ".ws-prune-notice"), "2020-01-02T03:04:05Z prune notice: unresolved")
	results := make(chan string, 8)
	var readers sync.WaitGroup
	for i := 0; i < cap(results); i++ {
		readers.Add(1)
		go func() { defer readers.Done(); results <- remotePriorPruneNotice(o.Root) }()
	}
	joined := make(chan struct{})
	go func() { readers.Wait(); close(joined) }()
	defer wstestutil.WaitSignal(t, "notice readers joined", joined)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	for i := 0; i < cap(results); i++ {
		select {
		case text := <-results:
			if !strings.Contains(text, "unresolved") {
				t.Fatal(text)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
