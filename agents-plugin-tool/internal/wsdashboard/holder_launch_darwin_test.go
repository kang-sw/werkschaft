package wsdashboard

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type darwinHolder struct {
	dir, binDir, canonical, lockPath, starterPath, own, ownHash, twin, foreign string
}

func newDarwinHolder(t *testing.T) darwinHolder {
	t.Helper()
	dir, src := t.TempDir(), t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	own := writeDarwinFixture(t, src, "ws-mcp", "own daemon bytes")
	twin, err := StageExecutable(own, binDir)
	if err != nil {
		t.Fatal(err)
	}
	return darwinHolder{
		dir: dir, binDir: binDir, canonical: filepath.Join(binDir, stableDaemonName),
		lockPath: filepath.Join(binDir, publisherLockName), starterPath: filepath.Join(dir, "launcher-start.lock"),
		own: own, ownHash: ExecutableContentHash(own), twin: twin,
		foreign: writeDarwinFixture(t, src, "foreign", "foreign daemon bytes"),
	}
}

func (h darwinHolder) publish(t *testing.T, exe string) {
	t.Helper()
	if _, err := LaunchExecutable(exe, h.dir); err != nil {
		t.Fatal(err)
	}
}

func TestDarwinHolderLaunchSkipAndRestore(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, darwinHolder)
		skip  bool
	}{
		{name: "own canonical skips", setup: func(t *testing.T, h darwinHolder) { h.publish(t, h.own) }, skip: true},
		{name: "foreign canonical", setup: func(t *testing.T, h darwinHolder) { h.publish(t, h.foreign) }},
		{name: "missing canonical"},
		// Own bytes at canonical still violate the TCC single-link invariant.
		{name: "hardlink to twin", setup: func(t *testing.T, h darwinHolder) {
			if err := os.Link(h.twin, h.canonical); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "symlink to twin", setup: func(t *testing.T, h darwinHolder) {
			if err := os.Symlink(h.twin, h.canonical); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "own bytes wrong mode", setup: func(t *testing.T, h darwinHolder) {
			h.publish(t, h.own)
			if err := os.Chmod(h.canonical, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "corrupt twin recopied from own", setup: func(t *testing.T, h darwinHolder) {
			h.publish(t, h.foreign)
			writeDarwinFixture(t, h.binDir, filepath.Base(h.twin), "corrupt")
		}},
		{name: "symlinked twin recopied from own", setup: func(t *testing.T, h darwinHolder) {
			h.publish(t, h.foreign)
			if err := os.Remove(h.twin); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(h.own, h.twin); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newDarwinHolder(t)
			if tc.setup != nil {
				tc.setup(t, h)
			}
			before, _ := os.Lstat(h.canonical)
			probed := false
			path, release, err := prepareHolderLaunch(ctx, h.dir, h.own, h.ownHash, io.Discard, func(l *flock.Flock) (bool, error) {
				probed = true
				return l.TryLock()
			})
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if path != h.canonical || probed == tc.skip {
				t.Fatalf("path=%q probed=%v", path, probed)
			}
			after := assertDarwinStable(t, h.canonical, h.ownHash)
			if tc.skip != (before != nil && os.SameFile(before, after)) {
				t.Fatalf("skip=%v but canonical replaced=%v", tc.skip, before == nil || !os.SameFile(before, after))
			}
			twin := assertDarwinStable(t, h.twin, h.ownHash)
			if os.SameFile(twin, after) {
				t.Fatal("canonical shares the retained twin inode")
			}
			// The publisher stays held for the caller's identity proof; the
			// starter probe never stays held.
			if darwinLockFree(t, h.lockPath) {
				t.Fatal("publisher released before caller identity proof")
			}
			if !darwinLockFree(t, h.starterPath) {
				t.Fatal("starter probe lock leaked")
			}
			release()
			release()
			if !darwinLockFree(t, h.lockPath) {
				t.Fatal("publisher held after release")
			}
		})
	}
}

func TestDarwinHolderLaunchFailsClosed(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	probeFailure := errors.New("probe failed")
	for _, tc := range []struct {
		name  string
		hash  func(darwinHolder) string
		setup func(*testing.T, darwinHolder)
		probe error
	}{
		{name: "uncaptured own hash", hash: func(darwinHolder) string { return "" }},
		{name: "twin missing and own replaced", setup: func(t *testing.T, h darwinHolder) {
			if err := os.Remove(h.twin); err != nil {
				t.Fatal(err)
			}
			writeDarwinFixture(t, filepath.Dir(h.own), filepath.Base(h.own), "replaced own path")
		}},
		{name: "twin corrupt and own missing", setup: func(t *testing.T, h darwinHolder) {
			writeDarwinFixture(t, h.binDir, filepath.Base(h.twin), "corrupt")
			if err := os.Remove(h.own); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "starter probe error", probe: probeFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newDarwinHolder(t)
			h.publish(t, h.foreign)
			before := assertDarwinStable(t, h.canonical, ExecutableContentHash(h.foreign))
			if tc.setup != nil {
				tc.setup(t, h)
			}
			hash := h.ownHash
			if tc.hash != nil {
				hash = tc.hash(h)
			}
			_, release, err := prepareHolderLaunch(ctx, h.dir, h.own, hash, io.Discard, func(l *flock.Flock) (bool, error) {
				if tc.probe != nil {
					return false, tc.probe
				}
				return l.TryLock()
			})
			if err == nil || release != nil {
				t.Fatalf("err=%v release=%v; want fail closed", err, release != nil)
			}
			if tc.probe != nil && !errors.Is(err, tc.probe) {
				t.Fatalf("err=%v want probe failure", err)
			}
			if after := assertDarwinStable(t, h.canonical, ExecutableContentHash(h.foreign)); !os.SameFile(before, after) {
				t.Fatal("failed preparation replaced canonical")
			}
			if !darwinLockFree(t, h.lockPath) || !darwinLockFree(t, h.starterPath) {
				t.Fatal("failed preparation leaked a lock")
			}
		})
	}
}

// A pending starter owns the handoff: the holder drops the publisher before
// waiting on launcher-start.lock (lock order starter -> publisher) and never
// downgrades canonical meanwhile.
func TestDarwinHolderLaunchDefersToPendingStarter(t *testing.T) {
	for _, outcome := range []string{"starter released", "cancelled"} {
		t.Run(outcome, func(t *testing.T) {
			// WaitContext's own cleanup cancels after the drain cleanup below.
			ctx, _ := wstestutil.WaitContext(t)
			h := newDarwinHolder(t)
			h.publish(t, h.foreign)
			foreign := ExecutableContentHash(h.foreign)
			starter := flock.New(h.starterPath)
			if err := starter.Lock(); err != nil {
				t.Fatal(err)
			}
			attempt, cancel := context.WithCancel(ctx)
			probes := make(chan bool, 4)
			type result struct {
				release func()
				err     error
			}
			done := make(chan result, 1)
			go func() {
				_, release, err := prepareHolderLaunch(attempt, h.dir, h.own, h.ownHash, io.Discard, func(l *flock.Flock) (bool, error) {
					free, err := l.TryLock()
					probes <- free
					return free, err
				})
				done <- result{release, err}
			}()
			var r *result
			t.Cleanup(func() {
				cancel()
				starter.Close()
				if r == nil {
					v := darwinRecv(t, ctx, "deferred holder result", done)
					r = &v
				}
				if r.release != nil {
					r.release()
				}
			})
			finish := func() result {
				v := darwinRecv(t, ctx, "deferred holder result", done)
				r = &v
				return v
			}

			if darwinRecv(t, ctx, "first starter probe", probes) {
				t.Fatal("probe acquired a held starter lock")
			}
			// Causal proof the deferred attempt released the publisher while it
			// waits for the starter: this blocks until the publisher is free.
			release, err := AcquirePublisher(ctx, h.binDir)
			if err != nil {
				t.Fatal(err)
			}
			assertDarwinStable(t, h.canonical, foreign)
			release()
			if outcome == "cancelled" {
				cancel()
				if v := finish(); !errors.Is(v.err, context.Canceled) || v.release != nil {
					t.Fatalf("cancelled defer err=%v release=%v", v.err, v.release != nil)
				}
				assertDarwinStable(t, h.canonical, foreign)
				if !darwinLockFree(t, h.lockPath) {
					t.Fatal("publisher held after cancelled defer")
				}
				return
			}
			if err := starter.Unlock(); err != nil {
				t.Fatal(err)
			}
			if !darwinRecv(t, ctx, "starter probe after release", probes) {
				t.Fatal("second probe did not observe the released starter")
			}
			v := finish()
			if v.err != nil {
				t.Fatal(v.err)
			}
			assertDarwinStable(t, h.canonical, h.ownHash)
			if darwinLockFree(t, h.lockPath) {
				t.Fatal("publisher released before caller identity proof")
			}
		})
	}
}
