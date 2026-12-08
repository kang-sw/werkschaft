//go:build darwin

package wslock

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

func TestDarwinGateScansIsTwo(t *testing.T) {
	if got := gateScans(); got != 2 {
		t.Fatalf("gateScans() = %d, want 2 on darwin", got)
	}
}

func TestDarwinFSGuardMatrix(t *testing.T) {
	accepted := []struct {
		name  string
		fs    string
		flags uint32
		mount string
		path  string
	}{
		{"apfs-local", "apfs", unix.MNT_LOCAL, "/", "/Users/alice/.ws/locks"},
		{"hfs-local", "hfs", unix.MNT_LOCAL, "/Volumes/Work", "/Volumes/Work/locks"},
	}
	for _, tc := range accepted {
		t.Run("accept/"+tc.name, func(t *testing.T) {
			if err := validateDarwinFS(tc.fs, tc.flags, tc.mount, tc.path); err != nil {
				t.Fatalf("rejected %s: %v", tc.name, err)
			}
		})
	}

	rejected := []struct {
		name  string
		fs    string
		flags uint32
		mount string
		path  string
	}{
		{"nfs-remote", "nfs", 0, "/mnt/nfs", "/mnt/nfs/locks"},
		{"nfs-claiming-local", "nfs", unix.MNT_LOCAL, "/mnt/nfs", "/mnt/nfs/locks"},
		{"smbfs", "smbfs", 0, "/Volumes/Share", "/Volumes/Share/locks"},
		{"afpfs", "afpfs", 0, "/Volumes/AFP", "/Volumes/AFP/locks"},
		{"webdav", "webdav", 0, "/Volumes/DAV", "/Volumes/DAV/locks"},
		{"macfuse", "macfuse", unix.MNT_LOCAL, "/Volumes/Fuse", "/Volumes/Fuse/locks"},
		{"osxfuse", "osxfuse", unix.MNT_LOCAL, "/Volumes/Fuse", "/Volumes/Fuse/locks"},
		{"fusefs", "fusefs", unix.MNT_LOCAL, "/Volumes/Fuse", "/Volumes/Fuse/locks"},
		{"9p", "9p", unix.MNT_LOCAL, "/mnt/9p", "/mnt/9p/locks"},
		{"virtiofs", "virtiofs", unix.MNT_LOCAL, "/mnt/shared", "/mnt/shared/locks"},
		{"exfat", "exfat", unix.MNT_LOCAL, "/Volumes/USB", "/Volumes/USB/locks"},
		{"apfs-without-mnt-local", "apfs", 0, "/Volumes/Net", "/Volumes/Net/locks"},
		{"apfs-cloudstorage", "apfs", unix.MNT_LOCAL, "/", "/Users/alice/Library/CloudStorage/OneDrive-Corp/locks"},
		{"apfs-icloud", "apfs", unix.MNT_LOCAL, "/", "/Users/alice/Library/Mobile Documents/com~apple~CloudDocs/locks"},
	}
	for _, tc := range rejected {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			if err := validateDarwinFS(tc.fs, tc.flags, tc.mount, tc.path); err == nil {
				t.Fatalf("accepted rejected case %s", tc.name)
			}
		})
	}
}

func TestDarwinDescendantWatcherTracksAndJoinsOnClose(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestUnixEscapeFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_ESCAPE=supervisor")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	// TestUnixEscapeFixture reads the grandchild's lifetime pipe from fd 3.
	childInput, childHold, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer childInput.Close()
	defer childHold.Close()
	cmd.ExtraFiles = []*os.File{childInput}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	d, err := startDomain(cmd, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	dd := d.(*darwinDomain)
	s := &supervisor{domain: d, cmd: cmd, input: in, output: bufio.NewReader(out)}
	t.Cleanup(func() {
		_ = d.Fence(context.Background())
		_ = in.Close()
		_ = cmd.Wait()
		_ = d.Close()
	})
	if line := s.line(t); line != "READY" {
		t.Fatal(line)
	}
	s.send(t, "SPAWN")
	line := s.line(t)
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[0] != "CHILD" {
		t.Fatal(line)
	}
	childPID, err := strconv.Atoi(fields[1])
	if err != nil {
		t.Fatal(err)
	}

	// Wait for the periodic syscall-only descendant watcher to record the child's raw start time.
	wstestutil.Wait(t, "periodic descendant snapshot records child", func() (bool, string) {
		tracked := dd.trackedCopy()
		start, ok := tracked[childPID]
		return ok && start != 0, fmt.Sprintf("tracked=%v want pid=%d", tracked, childPID)
	})

	if err := d.Fence(testContext(t)); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	_ = cmd.Wait()
	if err := d.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	select {
	case <-dd.watchDone:
	default:
		t.Fatal("Close returned without joining descendant watcher goroutine")
	}
}

// A process present in S1 but gone in S2 prevents a stable emptiness proof.
// Inject snapshots and retry admission so the test needs no scheduler window.
func TestDarwinEmptySnapshotRetriesBackOffAndRemainBounded(t *testing.T) {
	kp, err := queryDarwinProc(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	for _, persistent := range []bool{false, true} {
		t.Run(fmt.Sprint(persistent), func(t *testing.T) {
			calls, pauses := 0, 0
			snapshot := func() ([]unix.KinfoProc, error) {
				calls++
				if calls%2 == 0 && (persistent || calls == 2) {
					return nil, nil
				}
				return []unix.KinfoProc{*kp}, nil
			}
			backoff := func(_ context.Context, attempt int) error {
				if attempt != pauses || calls != 2*(pauses+1) {
					t.Fatalf("retry=%d pauses=%d snapshots=%d", attempt, pauses, calls)
				}
				pauses++
				return nil
			}
			members, err := darwinSessionMembersWith(context.Background(), -1, 0, nil, true, snapshot, backoff)
			if persistent {
				if !errors.Is(err, errUnstableSnapshot) || calls != 2*darwinMaxEmptySnapshotRetries || pauses != darwinMaxEmptySnapshotRetries-1 {
					t.Fatalf("persistent churn: members=%v err=%v calls=%d pauses=%d", members, err, calls, pauses)
				}
			} else if err != nil || len(members) != 0 || calls != 4 || pauses != 1 {
				t.Fatalf("transient churn: members=%v err=%v calls=%d pauses=%d", members, err, calls, pauses)
			}
		})
	}
}

func TestDarwinEmptySnapshotCancellationAtRetryAdmission(t *testing.T) {
	kp, err := queryDarwinProc(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls, pauses := 0, 0
	snapshot := func() ([]unix.KinfoProc, error) {
		calls++
		if calls == 1 {
			return []unix.KinfoProc{*kp}, nil
		}
		if calls > 2 {
			t.Fatal("snapshot taken after cancellation at retry admission")
		}
		return nil, nil
	}
	backoff := func(got context.Context, attempt int) error {
		pauses++
		if got != ctx || attempt != 0 {
			t.Fatal("retry lost caller context or attempt")
		}
		cancel()
		return unixFenceBackoff(got, attempt)
	}
	_, err = darwinSessionMembersWith(ctx, -1, 0, nil, true, snapshot, backoff)
	if !errors.Is(err, context.Canceled) || calls != 2 || pauses != 1 {
		t.Fatalf("err=%v snapshots=%d pauses=%d", err, calls, pauses)
	}
}
