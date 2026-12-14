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
	"time"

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
				copy := *kp
				if persistent {
					copy.Proc.P_starttime.Usec += int32(calls)
				}
				return []unix.KinfoProc{copy}, nil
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

func fakeDarwinProc(pid int, start int32) unix.KinfoProc {
	var kp unix.KinfoProc
	kp.Proc.P_pid = int32(pid)
	kp.Proc.P_starttime.Sec = 1
	kp.Proc.P_starttime.Usec = start
	kp.Proc.P_stat = 1
	kp.Eproc.Pcred.P_ruid = uint32(os.Getuid())
	kp.Eproc.Ucred.Uid = uint32(os.Geteuid())
	return kp
}

func TestDarwinVerifiedNonmembersConverge(t *testing.T) {
	for _, mode := range []string{"exit", "reuse", "member"} {
		t.Run(mode, func(t *testing.T) {
			calls, queries, pauses := 0, 0, 0
			snapshot := func() ([]unix.KinfoProc, error) {
				calls++
				good := fakeDarwinProc(20, 1)
				// S1/S2 verify pid 20 while a fresh pid 30 appears and vanishes.
				if calls == 1 || calls == 2 {
					return []unix.KinfoProc{good, fakeDarwinProc(30, int32(calls))}, nil
				}
				if calls == 3 {
					if mode != "exit" {
						good = fakeDarwinProc(20, 2)
					}
					return []unix.KinfoProc{good}, nil
				}
				return nil, nil
			}
			getsid := func(pid int) (int, error) {
				queries++
				if mode == "member" && calls == 3 && pid == 20 {
					return 10, nil
				}
				return 9, nil
			}
			w := &unixProofWindow{}
			members, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, w, &darwinProofCache{}, snapshot, getsid, func(context.Context, int) error { pauses++; return nil }, time.Now)
			if mode == "member" {
				if err != nil || len(members) != 1 || !w.memberSeen {
					t.Fatalf("members=%v err=%v w=%+v", members, err, w)
				}
				return
			}
			// Reused pid20 was checked fresh but vanished from S2: one more retry.
			wantCalls, wantQueries := 4, 3
			if mode == "reuse" {
				wantCalls, wantQueries = 6, 4
			}
			if err != nil || len(members) != 0 || calls != wantCalls || queries != wantQueries || pauses != calls/2-1 || w.memberSeen {
				t.Fatalf("members=%v err=%v calls=%d queries=%d pauses=%d w=%+v", members, err, calls, queries, pauses, w)
			}
		})
	}
}

func TestDarwinS2ChurnMemberEvidence(t *testing.T) {
	for _, kind := range []string{"vanish", "leader", "pgrp", "tracked", "session"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			tracked := map[int]uint64{20: darwinStartTime(fakeDarwinProc(20, 1).Proc.P_starttime)}
			if kind != "tracked" {
				tracked = nil
			}
			snapshot := func() ([]unix.KinfoProc, error) {
				calls++
				if calls%2 == 1 {
					return nil, nil
				}
				kp := fakeDarwinProc(20, 1)
				if kind == "leader" {
					kp = fakeDarwinProc(10, 0)
				}
				if kind == "pgrp" {
					kp.Eproc.Pgid = 10
				}
				return []unix.KinfoProc{kp}, nil
			}
			getsid := func(int) (int, error) {
				if kind == "vanish" {
					return 0, unix.ESRCH
				}
				return 10, nil
			}
			w := &unixProofWindow{}
			_, err := darwinSessionWindow(context.Background(), 10, 1_000_000, tracked, true, w, &darwinProofCache{}, snapshot, getsid, func(context.Context, int) error { return nil }, time.Now)
			if err != errUnstableSnapshot || w.memberSeen != (kind != "vanish") || w.attempts != darwinMaxEmptySnapshotRetries {
				t.Fatalf("err=%v w=%+v", err, w)
			}
		})
	}
}

func TestDarwinSnapshotDrainBudget(t *testing.T) {
	now := time.Unix(100, 0)
	ctx := proofDeadlineContext{Context: context.Background(), end: now.Add(3 * time.Second)}
	snapshot := func() ([]unix.KinfoProc, error) {
		now = now.Add(700 * time.Millisecond)
		return []unix.KinfoProc{fakeDarwinProc(20, 1)}, nil
	}
	d := &darwinDomain{dead: true, kq: -1}
	d.scan = func(ctx context.Context, w *unixProofWindow) ([]unixProcMember, error) {
		return darwinSessionWindow(ctx, 10, 1, nil, true, w, &darwinProofCache{}, snapshot, func(int) (int, error) { return 0, unix.ESRCH }, func(_ context.Context, attempt int) error { now = now.Add(unixFenceDelay(attempt)); return nil }, func() time.Time { return now })
	}
	var churn *ProofChurnError
	err := d.Fence(ctx)
	if !errors.As(err, &churn) || churn.Attempts != 4 || !now.Before(ctx.end) || ctx.Err() != nil {
		t.Fatalf("err=%v now=%v", err, now)
	}
}
