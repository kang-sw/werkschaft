//go:build windows

package main

import (
	"context"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDashboardShardLaunchWindowsPin(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	exePath := filepath.Join(dir, "ws-mcp.exe")
	mustShardTest(t, os.WriteFile(exePath, []byte("windows-pin-v1"), 0o600))
	if f, err := pinShardExecutable(dir); err == nil {
		_ = f.Close()
		t.Fatal("expected pinShardExecutable on directory to fail")
	}

	want := wsholdergo.ExecutableIdentity{Path: exePath, Hash: "win-h1"}
	var prepareCalls atomic.Int32
	var pubReleased atomic.Bool
	launch := dashboardShardLaunch(func(context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
		prepareCalls.Add(1)
		pubReleased.Store(false)
		return want, func() { pubReleased.Store(true) }, nil
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	id1, rel1, err := launch(ctx)
	mustShardTest(t, err)
	var rel1Once sync.Once
	releasePrimary := func() { rel1Once.Do(rel1) }
	wstestutil.CloseBeforeTempDir(t, func() error { releasePrimary(); return nil })
	if id1 != want || pubReleased.Load() || prepareCalls.Load() != 1 {
		t.Fatalf("cold windows launch: id=%+v released=%v prepares=%d", id1, pubReleased.Load(), prepareCalls.Load())
	}

	releasePrimary()
	if !pubReleased.Load() {
		t.Fatal("cold release retained publisher")
	}
	runConcurrentShardPins(t, ctx, launch, want, 4, func() {
		if prepareCalls.Load() != 1 {
			t.Fatalf("concurrent windows reuse prepareCalls=%d, want 1", prepareCalls.Load())
		}
		if err := os.Rename(exePath, exePath+".moved"); err == nil {
			t.Fatal("expected rename to fail while concurrent reader pins are held")
		}
		if err := os.Remove(exePath); err == nil {
			t.Fatal("expected remove to fail while concurrent reader pins are held")
		}
	})

	mustShardTest(t, os.Rename(exePath, exePath+".moved"))
}

// Arguments survive TestMain's inherited WS_* scrub.
func TestCachedShardLaunchWindowsIdentityHelper(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "shard-identity-helper" {
		return
	}
	var b [1]byte
	_, err := io.ReadFull(os.Stdin, b[:])
	mustShardTest(t, err)
	mustShardTest(t, wsexecidentity.Verify(os.Args[len(os.Args)-1], os.Stdout))
	_, err = io.Copy(io.Discard, os.Stdin)
	mustShardTest(t, err)
}

func TestCachedShardLaunchWindowsPublisherBarrier(t *testing.T) {
	for _, name := range []string{"cold", "warm"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			dir := wstestutil.CanonicalTempDir(t)
			self, err := os.Executable()
			mustShardTest(t, err)
			ownHash, err := wsexecidentity.Hash(self)
			mustShardTest(t, err)
			otherBytes, err := os.ReadFile(self)
			mustShardTest(t, err)
			other := filepath.Join(dir, "other.exe")
			mustShardTest(t, os.WriteFile(other, append(otherBytes, []byte("different-build-overlay")...), 0755))
			otherHash, err := wsexecidentity.Hash(other)
			mustShardTest(t, err)
			if ownHash == otherHash {
				t.Fatal("build hashes match")
			}
			launch := dashboardShardLaunch(func(ctx context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
				path, release, err := wsdashboard.PrepareHolderLaunch(ctx, dir, self, ownHash, io.Discard)
				return wsholdergo.ExecutableIdentity{Path: path, Hash: ownHash}, release, err
			})
			if name == "warm" {
				_, release, err := launch(ctx)
				mustShardTest(t, err)
				release()
			}
			id, release, err := launch(ctx)
			mustShardTest(t, err)
			defer release()
			child := exec.CommandContext(ctx, id.Path, "-test.run=^TestCachedShardLaunchWindowsIdentityHelper$", "--", "shard-identity-helper", id.Hash)
			input, err := child.StdinPipe()
			mustShardTest(t, err)
			defer input.Close()
			output, err := child.StdoutPipe()
			mustShardTest(t, err)
			child.Stderr = os.Stderr
			mustShardTest(t, child.Start())
			defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
			contenderCtx := &shardDoneContext{Context: ctx, observed: make(chan struct{})}
			done := make(chan struct{})
			var publishErr error
			var published string
			go func() {
				defer close(done)
				var unlock func()
				published, unlock, publishErr = wsdashboard.PrepareHolderLaunch(contenderCtx, dir, other, otherHash, io.Discard)
				if unlock != nil {
					unlock()
				}
			}()
			defer func() {
				cancel()
				release()
				wstestutil.WaitSignal(t, "contending publisher joined", done)
			}()
			// Done is evaluated only after AcquirePublisher encounters a sharing violation.
			wstestutil.WaitSignal(t, "different build reached publisher contention", contenderCtx.observed)
			if got := wsdashboard.ExecutableContentHash(id.Path); got != ownHash {
				t.Fatalf("canonical changed before handshake: %s", got)
			}
			_, err = input.Write([]byte{1})
			mustShardTest(t, err)
			mustShardTest(t, wsexecidentity.Await(ctx, output, ownHash))
			release()
			wstestutil.WaitSignal(t, "different build publication completed", done)
			mustShardTest(t, publishErr)
			if published != id.Path || wsdashboard.ExecutableContentHash(published) != otherHash {
				t.Fatal("contender did not publish its canonical bytes")
			}
			mustShardTest(t, input.Close())
			mustShardTest(t, child.Wait())
		})
	}
}
