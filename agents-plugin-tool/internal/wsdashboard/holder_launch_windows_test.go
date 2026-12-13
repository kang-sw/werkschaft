package wsdashboard

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCanonicalHolderRestoreAndPendingStarter(t *testing.T) {
	ctx := canonicalContext(t)
	dir := t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	own := writeCanonicalFixture(t, dir, "own.exe", "own bytes")
	ownHash := ExecutableContentHash(own)
	twin, err := StageExecutable(own, binDir)
	if err != nil {
		t.Fatal(err)
	}
	other := writeCanonicalFixture(t, dir, "other.exe", "successor bytes")
	canonical, err := LaunchExecutable(other, dir)
	if err != nil {
		t.Fatal(err)
	}
	starter := flock.New(filepath.Join(dir, "launcher-start.lock"))
	if err := starter.Lock(); err != nil {
		t.Fatal(err)
	}
	defer starter.Unlock()
	attempt, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	probed := make(chan struct{})
	go func() {
		_, release, err := prepareHolderLaunch(attempt, dir, own, ownHash, io.Discard, func(lock *flock.Flock) (bool, error) { free, err := lock.TryLock(); close(probed); return free, err })
		if release != nil {
			release()
		}
		done <- err
	}()
	wstestutil.WaitSignal(t, "holder observed pending starter", probed)
	// The probe event establishes that the attempt reached defer. Taking the
	// publisher now proves it is released before waiting for starter ownership.
	release, err := AcquirePublisher(ctx, binDir)
	if err != nil {
		t.Fatal(err)
	}
	if ExecutableContentHash(canonical) == ownHash {
		t.Fatal("downgraded during starter handoff")
	}
	release()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("pending starter launch did not defer")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	starter.Unlock()
	path, release, err := PrepareHolderLaunch(ctx, dir, own, ownHash, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !wsexecidentity.MatchesPath(path, canonical) || ExecutableContentHash(path) != ownHash {
		t.Fatal("did not restore own build")
	}
	release()
	// With the twin missing, verified still-accessible own bytes can restage it.
	if err := os.Remove(twin); err != nil {
		t.Fatal(err)
	}
	if _, err := LaunchExecutable(other, dir); err != nil {
		t.Fatal(err)
	}
	_, release, err = PrepareHolderLaunch(ctx, dir, own, ownHash, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if ExecutableContentHash(twin) != ownHash {
		t.Fatal("twin was not restaged")
	}
	// If neither retained nor currently reachable bytes match, fail closed.
	os.Remove(twin)
	if _, err := LaunchExecutable(other, dir); err != nil {
		t.Fatal(err)
	}
	if _, release, err := PrepareHolderLaunch(ctx, dir, canonical, ownHash, io.Discard); err == nil {
		release()
		t.Fatal("restored from wrong running bytes")
	}
	wstestutil.Wait(t, "canonical successor remains intact", func() (bool, string) {
		return ExecutableContentHash(canonical) == ExecutableContentHash(other), "wrong canonical bytes"
	})
}
