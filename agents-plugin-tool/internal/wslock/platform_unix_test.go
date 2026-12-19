//go:build darwin || linux

package wslock

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLocalFilesystemRealTempDirAndCloudSyncRejection(t *testing.T) {
	dir := t.TempDir()
	if err := localFilesystem(dir); err != nil {
		t.Fatalf("localFilesystem(%q) rejected real TempDir: %v", dir, err)
	}
	nested := filepath.Join(dir, "uncreated", "nested")
	if err := localFilesystem(nested); err != nil {
		t.Fatalf("localFilesystem(%q) rejected uncreated subdir on local FS: %v", nested, err)
	}
	l := testLock(t, dir, Options{})
	if l == nil {
		t.Fatal("New returned nil lock on local TempDir")
	}

	rejected := []string{
		filepath.Join(dir, "Library", "CloudStorage", "OneDrive-Contoso", "locks"),
		filepath.Join(dir, "Library", "Mobile Documents", "com~apple~CloudDocs", "locks"),
		filepath.Join(dir, "OneDrive", "locks"),
		filepath.Join(dir, "OneDrive - Personal", "locks"),
		filepath.Join(dir, "OneDrive-Company", "locks"),
	}
	for _, p := range rejected {
		if err := localFilesystem(p); err == nil {
			t.Errorf("localFilesystem(%q) accepted cloud-sync path", p)
		}
	}

	// A symlink pointing into a cloud-sync path must also be rejected.
	cloudDir := filepath.Join(dir, "OneDrive", "target")
	if err := os.MkdirAll(cloudDir, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "innocent-link")
	if err := os.Symlink(cloudDir, link); err != nil {
		t.Fatal(err)
	}
	if err := localFilesystem(link); err == nil {
		t.Errorf("localFilesystem(%q) accepted symlink to cloud-sync path %q", link, cloudDir)
	}
}

func TestBootIdentitySanitizedAndMonotonicNow(t *testing.T) {
	boot1, ns1, err := bootIdentity()
	if err != nil {
		t.Fatal(err)
	}
	boot2, ns2, err := bootIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if boot1 == "" || boot1 != boot2 || ns1 != ns2 {
		t.Fatalf("unstable bootIdentity: (%q,%d) vs (%q,%d)", boot1, ns1, boot2, ns2)
	}
	if strings.ContainsAny(boot1, "_-/ \t\n") {
		t.Fatalf("bootIdentity %q contains unsafe filename separator", boot1)
	}
	t1 := monotonicNow()
	t2 := monotonicNow()
	if t1 <= 0 || t2 < t1 {
		t.Fatalf("monotonicNow went backwards or non-positive: t1=%v t2=%v", t1, t2)
	}
}

func TestUnixPublishTouchAndDirectoryNamesRewind(t *testing.T) {
	dir := t.TempDir()
	tmpDir := filepath.Join(dir, ".tmp")
	if err := os.MkdirAll(tmpDir, 0700); err != nil {
		t.Fatal(err)
	}

	tmpPath := filepath.Join(tmpDir, "pub-1")
	f, err := createPublication(tmpPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if _, err := f.WriteString(`{"ok":true}`); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "published-1")
	if err := publishFile(f, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Fatalf("temp file still present after publish: %v", err)
	}

	past := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(target, past, past); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := touchFile(f); err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !afterInfo.ModTime().After(beforeInfo.ModTime()) {
		t.Fatalf("touchFile did not advance mtime via held fd: before=%v after=%v", beforeInfo.ModTime(), afterInfo.ModTime())
	}

	// Verify directoryNames rewinds the SAME held directory handle across mutations.
	dirHandle, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dirHandle.Close() })

	names1, err := directoryNames(dirHandle)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names1)
	if strings.Join(names1, ",") != ".tmp,published-1" {
		t.Fatalf("scan 1 got %v", names1)
	}

	extra := filepath.Join(dir, "published-2")
	if err := os.WriteFile(extra, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	names2, err := directoryNames(dirHandle)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names2)
	if strings.Join(names2, ",") != ".tmp,published-1,published-2" {
		t.Fatalf("scan 2 after add got %v", names2)
	}

	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	names3, err := directoryNames(dirHandle)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names3)
	if strings.Join(names3, ",") != ".tmp,published-1" {
		t.Fatalf("scan 3 after remove got %v", names3)
	}
}

func TestUnixStartTimeMismatchFailsClosed(t *testing.T) {
	s := startSupervisor(t)
	realID := s.domain.Identity()
	if s.domain.Probe() != Alive {
		t.Fatalf("expected live supervisor, got %v", s.domain.Probe())
	}

	bogus := realID
	bogus.Start = realID.Start + 1
	d, err := openDomain(bogus)
	if err != nil {
		t.Fatalf("openDomain mismatch returned error instead of Unknown domain: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })

	if got := d.Probe(); got != Unknown {
		t.Fatalf("mismatch Probe() = %v, want Unknown", got)
	}
	if empty, err := d.Empty(); empty || !errors.Is(err, errIdentityMismatch) {
		t.Fatalf("mismatch Empty() = (%v, %v), want (false, errIdentityMismatch)", empty, err)
	}
	if err := d.Fence(testContext(t)); !errors.Is(err, errIdentityMismatch) {
		t.Fatalf("mismatch Fence() = %v, want errIdentityMismatch", err)
	}
	if s.domain.Probe() != Alive {
		t.Fatalf("unrelated supervisor was harmed by mismatched fence: state=%v", s.domain.Probe())
	}
}

func TestUnixZombieSupervisorCountsAsDeadAndEmpty(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_FIXTURE=supervisor")
	pipes, err := attachOwnedDomainPipes(cmd, true)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	// Ordinary child, not an owned domain: prepareSessionCmd+Start leaves the
	// sole cmd.Wait with this caller, deliberately deferred until after the
	// zombie assertions, so the killed child stays an unreaped zombie.
	prepareSessionCmd(cmd, nil)
	if err := cmd.Start(); err != nil {
		pipes.closeAfterFailedStart()
		t.Fatal(err)
	}
	pipes.closeChildCopies()
	var waitOnce sync.Once
	var waitErr error
	joinWait := func() error {
		waitOnce.Do(func() { waitErr = cmd.Wait() })
		return waitErr
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = joinWait()
		_ = pipes.input.Close()
		_ = pipes.output.Close()
	})
	pid := cmd.Process.Pid
	identity, err := ordinaryChildIdentity(pid, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}

	type readyResult struct {
		line string
		err  error
	}
	readyCh := make(chan readyResult, 1)
	reader := bufio.NewReader(pipes.output)
	go func() {
		line, err := reader.ReadString('\n')
		readyCh <- readyResult{strings.TrimSpace(line), err}
	}()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case r := <-readyCh:
		if r.err != nil || r.line != "READY" {
			t.Fatalf("supervisor READY failed: %q %v", r.line, r.err)
		}
	case <-timer.C:
		t.Fatal("supervisor READY timeout")
	}

	// Open the peer while the child is live so its exit watch (kqueue on
	// Darwin, pidfd on Linux) is registered before the kill.
	peer, err := openDomain(identity)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	if peer.Probe() != Alive {
		t.Fatalf("peer Probe() = %v, want Alive", peer.Probe())
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	// Deterministic zombie proof: no waiter has run, so the child must be
	// an actual zombie (SZOMB / Z state) before any peer verdict or Wait.
	wstestutil.Wait(t, "ordinary child is actual zombie before waitpid", func() (bool, string) {
		return ordinaryChildIsZombie(pid)
	})
	if zombie, state := ordinaryChildIsZombie(pid); !zombie {
		t.Fatalf("child not zombie before sole caller Wait: %s", state)
	}
	wstestutil.Wait(t, "zombie child peer detected dead", func() (bool, string) {
		st := peer.Probe()
		return st == Dead, fmt.Sprint(st)
	})
	wstestutil.Wait(t, "zombie child peer domain empty before waitpid", func() (bool, string) {
		empty, err := peer.Empty()
		return err == nil && empty, fmt.Sprintf("empty=%v err=%v", empty, err)
	})
	if err := peer.Fence(testContext(t)); err != nil {
		t.Fatalf("Fence on zombie child failed: %v", err)
	}
	if zombie, state := ordinaryChildIsZombie(pid); !zombie {
		t.Fatalf("child not zombie after peer Fence, before sole caller Wait: %s", state)
	}

	// Sole caller Wait, exactly once (shared with cleanup via joinWait).
	if err := joinWait(); err == nil {
		t.Fatal("sole caller Wait after Kill returned nil error")
	}
	// After reap, a fresh unowned peer on the gone pid must also prove
	// Dead and Empty.
	afterReap, err := openDomain(identity)
	if err != nil {
		t.Fatal(err)
	}
	defer afterReap.Close()
	if got := afterReap.Probe(); got != Dead {
		t.Fatalf("reaped openDomain Probe() = %v, want Dead", got)
	}
	if empty, err := afterReap.Empty(); err != nil || !empty {
		t.Fatalf("reaped openDomain Empty() = (%v, %v), want (true, nil)", empty, err)
	}
}
