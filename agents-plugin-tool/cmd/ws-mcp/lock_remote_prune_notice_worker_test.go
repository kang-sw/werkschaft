package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func pruneNoticePayload(t *testing.T, o remotePruneOptions) []string {
	t.Helper()
	raw, err := json.Marshal(remotePrunePayload{
		Root: o.Root, LockRoot: o.LockRoot, TTLHours: o.TTLHours,
		GuardProcesses: o.GuardProcesses, CacheSubpaths: o.CacheSubpaths,
		MinFreeBytes: o.MinFreeBytes,
	})
	if err != nil {
		t.Fatal(err)
	}
	return []string{string(raw)}
}

func TestPruneNoticeDetachedPreSweepFailure(t *testing.T) {
	for _, kind := range []string{"guard", "ttl", "watermark", "cache-path"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			want := "invalid prune limits"
			switch kind {
			case "guard":
				o.GuardProcesses = []string{"blocked"}
				want = "enumeration failed"
			case "ttl":
				o.TTLHours = -1
			case "watermark":
				o.MinFreeBytes = -1
			case "cache-path":
				o.CacheSubpaths = []string{"../outside"}
			}
			code := lockRemotePruneWith(pruneNoticePayload(t, o), func(got remotePruneOptions) error {
				got.Guard = remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) {
					return nil, errors.New("enumeration failed")
				})}
				return remotePrune(got)
			})
			notice, err := remoteReadPruneNotice(o.Root)
			if code != 0 || err != nil || notice.Timestamp.IsZero() || notice.SweepID == "" ||
				notice.ReclaimedBytes != 0 || !strings.Contains(notice.Failure, want) {
				t.Fatalf("code=%d notice=%+v err=%v", code, notice, err)
			}
			if text := remotePriorPruneNotice(o.Root); !strings.Contains(text, want) ||
				!strings.Contains(text, notice.Timestamp.UTC().Format(time.RFC3339Nano)) {
				t.Fatal(text)
			}
			pruneExists(t, filepath.Join(o.Root, ".ws-prune-last"), false)
			pruneExists(t, filepath.Join(o.Root, ".ws-prune-admission.lock"), false)
		})
	}
}

func TestPruneNoticeDetachedPreservesNewerResult(t *testing.T) {
	for _, kind := range []string{"owned-failure", "newer-failure", "newer-clean", "nil"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			// Include absence-to-presence stamp changes, replacement notices,
			// and notice clearing in the generation comparison.
			if kind == "newer-clean" || kind == "nil" {
				controllerPut(t, filepath.Join(o.Root, ".ws-prune-notice"), "2020-01-02T03:04:05Z prune notice: prior")
			}
			var want []byte
			code := lockRemotePruneWith(pruneNoticePayload(t, o), func(remotePruneOptions) error {
				if kind != "nil" {
					next := o
					if kind != "newer-clean" {
						next.Snapshot = func() (map[string]bool, error) {
							return nil, errors.New("current sweep failure")
						}
					}
					err := remotePrune(next)
					if (kind == "newer-clean") != (err == nil) {
						t.Fatalf("newer sweep: %v", err)
					}
					want, _ = os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
					if kind == "owned-failure" {
						return err
					}
					return errors.New("stale pre-sweep failure")
				}
				want, _ = os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
				return nil
			})
			got, err := os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
			if code != 0 || !bytes.Equal(got, want) || (err != nil && !os.IsNotExist(err)) {
				t.Fatalf("code=%d got=%s want=%s err=%v", code, got, want, err)
			}
			if kind == "nil" {
				pruneExists(t, filepath.Join(o.Root, ".ws-prune-last"), false)
				pruneExists(t, filepath.Join(o.Root, ".ws-prune.lock"), false)
			}
		})
	}
}

func TestPruneNoticeDetachedUnsafeRoot(t *testing.T) {
	for _, kind := range []string{"alias", "swapped", "replaced"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			root := filepath.Join(o.Root, "root")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			o.Root = root
			outside := wstestutil.CanonicalTempDir(t)
			alias := filepath.Join(filepath.Dir(root), "alias")
			if kind == "alias" {
				mustSymlink(t, root, alias)
				o.Root = alias
			}
			code := lockRemotePruneWith(pruneNoticePayload(t, o), func(remotePruneOptions) error {
				if kind != "alias" {
					if err := os.Rename(root, alias); err != nil {
						t.Fatal(err)
					}
					if kind == "swapped" {
						mustSymlink(t, outside, root)
					} else if err := os.Mkdir(root, 0700); err != nil {
						t.Fatal(err)
					}
				}
				return errors.New("pre-sweep failure")
			})
			if code != 0 {
				t.Fatal(code)
			}
			for _, dir := range []string{root, alias, outside} {
				for _, name := range []string{".ws-prune-notice", ".ws-prune-last", ".ws-prune.lock"} {
					pruneExists(t, filepath.Join(dir, name), false)
				}
			}
		})
	}
}

func TestPruneNoticeDetachedBusySweep(t *testing.T) {
	o := pruneFixture(t)
	controllerPut(t, filepath.Join(o.Root, ".ws-prune-notice"), "2020-01-02T03:04:05Z prune notice: prior")
	before, err := os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
	if err != nil {
		t.Fatal(err)
	}
	lock := flock.New(filepath.Join(o.Root, ".ws-prune.lock"))
	if ok, err := lock.TryLock(); !ok || err != nil {
		t.Fatal(ok, err)
	}
	defer lock.Close()
	// The held sweep lock is a causal barrier: the adapter must return without
	// waiting for it, and cannot replace its owner's eventual result.
	if code := lockRemotePruneWith(pruneNoticePayload(t, o), func(remotePruneOptions) error {
		return errors.New("pre-sweep failure")
	}); code != 0 {
		t.Fatal(code)
	}
	after, err := os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal(string(after), err)
	}
	pruneExists(t, filepath.Join(o.Root, ".ws-prune-last"), false)
}

func TestPruneNoticeWorkerDoesNotJoinSweep(t *testing.T) {
	s := diskGuardWorkerStart(t)
	s.Argv[2] = "hold-env"
	o := pruneFixture(t)
	o.Root, o.Now = s.RemoteRoot, time.Now
	stamp := filepath.Join(o.Root, ".ws-prune-last")
	at := o.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stamp, at, at); err != nil {
		t.Fatal(err)
	}
	// Produce a real detached pre-sweep failure, then keep its next sweep
	// blocked before admission while the worker emits the retained notice.
	o.TTLHours = -1
	if code := lockRemotePruneMain(pruneNoticePayload(t, o)); code != 0 {
		t.Fatal(code)
	}
	prior := remotePriorPruneNotice(o.Root)
	if !strings.Contains(prior, "invalid prune limits") {
		t.Fatal(prior)
	}
	o.TTLHours = 0
	entered, release, joined := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var result error
	o.BeforeAdmission = func() { close(entered); <-release }
	go func() { defer close(joined); result = remotePrune(o) }()
	defer func() {
		close(release)
		wstestutil.WaitSignal(t, "blocked sweep joined", joined)
		if result != nil {
			t.Error(result)
		}
	}()
	wstestutil.WaitSignal(t, "sweep holds lock before admission", entered)

	p := directGuardWorker(t, remoteGuardDeps{AvailableBytes: func(string) (int64, error) {
		return 1 << 40, nil
	}})
	p.send(t, s)
	if notice := p.control(t, wslockremote.ControlNotice); notice.Text != prior {
		t.Fatal(notice)
	}
	p.state(t, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	p.state(t, "running")
	p.state(t, "fetching")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	if exit := p.control(t, wslockremote.ControlExit); exit.Code != float64(0) || exit.Outcome != wslock.OutcomePass {
		t.Fatal(exit)
	}
	diskGuardWorkerJoined(t, p, false)
	// release is still open: completion proves neither notice emission nor the
	// production launcher joined the currently blocked sweep.
	if text := remotePriorPruneNotice(o.Root); text != prior {
		t.Fatal(text)
	}
}
