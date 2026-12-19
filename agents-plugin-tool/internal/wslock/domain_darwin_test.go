//go:build darwin

package wslock

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	pipes, err := attachOwnedDomainPipes(cmd, true)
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
	cmd.Stderr = os.Stderr
	d, err := startDomain(cmd, uuid.NewString())
	if err != nil {
		pipes.closeAfterFailedStart()
		t.Fatal(err)
	}
	pipes.closeChildCopies()
	dd := d.(*darwinDomain)
	s := &supervisor{domain: d, cmd: cmd, input: pipes.input, output: bufio.NewReader(pipes.output)}
	t.Cleanup(func() {
		_ = d.Fence(context.Background())
		_ = pipes.input.Close()
		_ = waitOwnedDomain(d, cmd)
		_ = pipes.output.Close()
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
	_ = waitOwnedDomain(d, cmd)
	if err := d.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	select {
	case <-dd.watchDone:
	default:
		t.Fatal("Close returned without joining descendant watcher goroutine")
	}
}

// startDarwinProbeSupervisor starts a live fixture supervisor as an owned
// Darwin domain and registers cleanup that fences, closes the parent pipe
// ends, joins the single waiter (idempotent), and closes the domain.
func startDarwinProbeSupervisor(t *testing.T) (Domain, *exec.Cmd, *ownedDomainPipes) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_FIXTURE=supervisor")
	pipes, err := attachOwnedDomainPipes(cmd, true)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	d, err := startDomain(cmd, uuid.NewString())
	if err != nil {
		pipes.closeAfterFailedStart()
		t.Fatal(err)
	}
	pipes.closeChildCopies()
	t.Cleanup(func() {
		_ = d.Fence(context.Background())
		_ = pipes.input.Close()
		_ = waitOwnedDomain(d, cmd)
		_ = pipes.output.Close()
		_ = d.Close()
	})
	s := &supervisor{domain: d, cmd: cmd, input: pipes.input, output: bufio.NewReader(pipes.output)}
	if line := s.line(t); line != "READY" {
		t.Fatal(line)
	}
	return d, cmd, pipes
}

func darwinWaitSupervisor(t *testing.T, d Domain) error {
	t.Helper()
	waiter, ok := d.(interface{ waitSupervisor() error })
	if !ok {
		t.Fatal("owned Darwin domain does not expose the single-waiter join")
	}
	return waiter.waitSupervisor()
}

// ordinaryChildIdentity builds the Identity of an ordinary Darwin child
// started directly with prepareSessionCmd+Start (no domain waiter): boot
// identity from bootIdentity and start time from queryDarwinProc.
func ordinaryChildIdentity(pid int, domainID string) (Identity, error) {
	boot, ns, err := bootIdentity()
	if err != nil {
		return Identity{}, err
	}
	kp, err := queryDarwinProc(pid)
	if err != nil {
		return Identity{}, err
	}
	return Identity{PID: pid, Start: darwinStartTime(kp.Proc.P_starttime), Boot: boot, Namespace: ns, Domain: domainID}, nil
}

// ordinaryChildIsZombie reports whether pid is an actual unreaped zombie.
func ordinaryChildIsZombie(pid int) (bool, string) {
	kp, err := queryDarwinProc(pid)
	if err != nil {
		return false, fmt.Sprintf("queryDarwinProc(%d): %v", pid, err)
	}
	return kp.Proc.P_stat == darwinSZOMB, fmt.Sprintf("p_stat=%d want SZOMB=%d", kp.Proc.P_stat, darwinSZOMB)
}

// TestDarwinProbeWaitFirstStableDead covers the wait-first ordering: join
// the single waiter before the first post-kill Probe, so Dead is latched
// from waiter completion, and stays stable across repeated probes.
func TestDarwinProbeWaitFirstStableDead(t *testing.T) {
	d, cmd, _ := startDarwinProbeSupervisor(t)
	if got := d.Probe(); got != Alive {
		t.Fatalf("live Probe() = %v, want Alive", got)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := darwinWaitSupervisor(t, d); err == nil {
		t.Fatal("waitSupervisor after Kill returned nil error")
	}
	var ws unix.WaitStatus
	if gotPID, err := unix.Wait4(cmd.Process.Pid, &ws, unix.WNOHANG, nil); gotPID != -1 || !errors.Is(err, unix.ECHILD) {
		t.Fatalf("post-join Wait4 = (%d, %v), want (-1, ECHILD)", gotPID, err)
	}
	for i := 0; i < 5; i++ {
		if got := d.Probe(); got != Dead {
			t.Fatalf("wait-first Probe() #%d = %v, want stable Dead", i, got)
		}
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if got := d.Probe(); got != Dead {
		t.Fatalf("wait-first Probe() after Close = %v, want stable Dead", got)
	}
}

// TestDarwinProbeKqueueFirstStableDead covers the kqueue-first ordering on
// the owned domain: holding the stdin copier open keeps the real cmd.Wait
// (and therefore the domain waiter) from completing after the supervisor is
// killed, so the owned domain's Dead verdict can only come from its kqueue
// NOTE_EXIT watch. The nil-waiter peer independently proves the same arm.
func TestDarwinProbeKqueueFirstStableDead(t *testing.T) {
	// Unlike startDarwinProbeSupervisor (direct os.Pipe stdin), route stdin
	// through an io.Pipe so exec's stdin copier blocks cmd.Wait until the
	// writer is closed, even after the child exits.
	pipeReader, pipeWriter := io.Pipe()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_FIXTURE=supervisor")
	cmd.Stdin = pipeReader
	pipes, err := attachOwnedDomainPipes(cmd, false)
	if err != nil {
		_ = pipeReader.Close()
		_ = pipeWriter.Close()
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	// A failed identity capture synchronously waits before startDomain
	// returns. Bound that path too, before cleanup can release the copier.
	ctx, cancel := wstestutil.WaitContext(t)
	stop := context.AfterFunc(ctx, func() { _ = pipeWriter.Close() })
	d, err := startDomain(cmd, uuid.NewString())
	stop()
	cancel()
	if err != nil {
		_ = pipeReader.Close()
		_ = pipeWriter.Close()
		pipes.closeAfterFailedStart()
		t.Fatal(err)
	}
	pipes.closeChildCopies()
	// Release the held stdin copier before every cleanup join of the waiter,
	// so cleanup can never block on cmd.Wait left open by this test.
	t.Cleanup(func() {
		_ = pipeWriter.Close()
		_ = pipeReader.Close()
		_ = d.Fence(context.Background())
		_ = waitOwnedDomain(d, cmd)
		_ = pipes.output.Close()
		_ = d.Close()
	})
	dd, ok := d.(*darwinDomain)
	if !ok {
		t.Fatalf("owned domain type %T, want *darwinDomain", d)
	}
	s := &supervisor{domain: d, cmd: cmd, input: pipeWriter, output: bufio.NewReader(pipes.output)}
	if line := s.line(t); line != "READY" {
		t.Fatal(line)
	}
	peer, err := openDomain(d.Identity())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	peerDD, ok := peer.(*darwinDomain)
	if !ok {
		t.Fatalf("peer type %T, want *darwinDomain", peer)
	}
	if peerDD.unixSupervisorWaiter != nil {
		t.Fatal("peer domain unexpectedly owns a supervisor waiter")
	}
	if got := peer.Probe(); got != Alive {
		t.Fatalf("live peer Probe() = %v, want Alive", got)
	}
	if got := d.Probe(); got != Alive {
		t.Fatalf("live owned Probe() = %v, want Alive", got)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	// No waiter join on this path: Dead must arrive via kqueue alone. The
	// held stdin copier keeps cmd.Wait open, so the owned waiter cannot have
	// completed when its Probe reports Dead.
	wstestutil.Wait(t, "peer kqueue reports dead", func() (bool, string) {
		st := peer.Probe()
		return st == Dead, fmt.Sprint(st)
	})
	for i := 0; i < 5; i++ {
		if got := peer.Probe(); got != Dead {
			t.Fatalf("kqueue-first peer Probe() #%d = %v, want stable Dead", i, got)
		}
	}
	wstestutil.Wait(t, "owned kqueue reports dead before waiter completes", func() (bool, string) {
		st := d.Probe()
		done := dd.supervisorDone()
		return st == Dead && !done, fmt.Sprintf("probe=%v supervisorDone=%v", st, done)
	})
	for i := 0; i < 5; i++ {
		if got := d.Probe(); got != Dead {
			t.Fatalf("kqueue-first owned Probe() #%d = %v, want stable Dead", i, got)
		}
		if dd.supervisorDone() {
			t.Fatalf("kqueue-first owned Probe() #%d: waiter completed before stdin copier was released", i)
		}
	}
	// Only now release the held copier so the real cmd.Wait can complete.
	_ = pipeWriter.Close()
	if err := darwinWaitSupervisor(t, d); err == nil {
		t.Fatal("waitSupervisor after Kill returned nil error")
	}
	var ws unix.WaitStatus
	if gotPID, err := unix.Wait4(cmd.Process.Pid, &ws, unix.WNOHANG, nil); gotPID != -1 || !errors.Is(err, unix.ECHILD) {
		t.Fatalf("post-join Wait4 = (%d, %v), want (-1, ECHILD)", gotPID, err)
	}
	for i := 0; i < 3; i++ {
		if got := peer.Probe(); got != Dead {
			t.Fatalf("kqueue-first peer Probe() after join #%d = %v, want stable Dead", i, got)
		}
		if got := d.Probe(); got != Dead {
			t.Fatalf("kqueue-first owned Probe() after join #%d = %v, want stable Dead", i, got)
		}
	}
}

// TestDarwinProbeLiveCloseNonblocking proves Close on a live supervisor
// neither blocks on the supervisor waiter nor falsely latches Dead: it
// returns promptly and Probe reports Unknown (closed) for the still-live
// process, which cleanup then kills and joins through the single waiter.
func TestDarwinProbeLiveCloseNonblocking(t *testing.T) {
	d, cmd, _ := startDarwinProbeSupervisor(t)
	if got := d.Probe(); got != Alive {
		t.Fatalf("live Probe() = %v, want Alive", got)
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- d.Close() }()
	var closeErr error
	wstestutil.Wait(t, "live supervisor Close returns promptly", func() (bool, string) {
		select {
		case err := <-closeDone:
			closeErr = err
			return true, ""
		default:
			return false, "pending"
		}
	})
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if got := d.Probe(); got == Dead {
		t.Fatal("live supervisor Probe() after Close = Dead, want non-Dead (Unknown)")
	} else if got != Unknown {
		t.Fatalf("live supervisor Probe() after Close = %v, want Unknown", got)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := darwinWaitSupervisor(t, d); err == nil {
		t.Fatal("waitSupervisor after Kill returned nil error")
	}
	// Close already closed the kqueue while the supervisor was alive, so
	// this Dead verdict can only come from the waiter-completion arm.
	if got := d.Probe(); got != Dead {
		t.Fatalf("waiter-only Probe() after Close, Kill, and waiter join = %v, want Dead", got)
	}
}

// A process whose PID is reused between S1 and S2 prevents a stable emptiness
// proof. Inject snapshots and retry admission so the test needs no scheduler window.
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
				copy := *kp
				if calls%2 == 0 && (persistent || calls == 2) {
					copy.Proc.P_starttime.Sec += int64(calls)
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
		reuse := *kp
		reuse.Proc.P_starttime.Sec++
		return []unix.KinfoProc{reuse}, nil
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

func fakeForeignDarwinProc(pid int, start int32) unix.KinfoProc {
	kp := fakeDarwinProc(pid, start)
	foreign := uint32(os.Getuid()) + 1000
	if foreign == uint32(os.Geteuid()) {
		foreign++
	}
	kp.Eproc.Pcred.P_ruid = foreign
	kp.Eproc.Ucred.Uid = foreign
	return kp
}

func fakeZeroStartDarwinProc(pid int) unix.KinfoProc {
	kp := fakeDarwinProc(pid, 0)
	kp.Proc.P_starttime.Sec = 0
	return kp
}

func requireNonRootDarwin(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("foreign-UID exemption is disabled when euid == 0")
	}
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
			// Reused pid20 was checked fresh in S1 and exited cleanly before S2: no extra retry.
			wantCalls, wantQueries := 4, 3
			if mode == "reuse" {
				wantCalls, wantQueries = 4, 4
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

func TestDarwinSameUIDDeterministicAndRoot(t *testing.T) {
	same := fakeDarwinProc(20, 1)
	same.Eproc.Pcred.P_ruid = 1000
	same.Eproc.Ucred.Uid = 1000
	foreign := fakeDarwinProc(21, 1)
	foreign.Eproc.Pcred.P_ruid = 2000
	foreign.Eproc.Ucred.Uid = 2000

	if !darwinSameUID(&same, 1000, 1000) {
		t.Fatal("expected matching uid to be same-UID")
	}
	if darwinSameUID(&foreign, 1000, 1000) {
		t.Fatal("expected distinct uid to be foreign-UID")
	}
	if !darwinSameUID(&foreign, 0, 0) {
		t.Fatal("expected root euid == 0 to treat all uids as same-UID")
	}
}

func TestDarwinS2CleanExitAndPIDReuse(t *testing.T) {
	t.Run("clean-exit-stays-stable", func(t *testing.T) {
		calls, queries, pauses := 0, 0, 0
		snapshot := func() ([]unix.KinfoProc, error) {
			calls++
			if calls == 1 {
				return []unix.KinfoProc{fakeDarwinProc(20, 1)}, nil
			}
			return nil, nil
		}
		getsid := func(int) (int, error) {
			queries++
			return 9, nil
		}
		w := &unixProofWindow{}
		cache := &darwinProofCache{}
		members, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, w, cache, snapshot, getsid, func(context.Context, int) error { pauses++; return nil }, time.Now)
		if err != nil || len(members) != 0 || calls != 2 || queries != 1 || pauses != 0 || w.attempts != 1 || len(cache.nonmembers) != 0 {
			t.Fatalf("members=%v err=%v calls=%d queries=%d pauses=%d w=%+v cache=%+v", members, err, calls, queries, pauses, w, cache.nonmembers)
		}
	})

	t.Run("pid-reuse-retries-and-uncached", func(t *testing.T) {
		calls, queries, pauses := 0, 0, 0
		snapshot := func() ([]unix.KinfoProc, error) {
			calls++
			if calls == 1 {
				return []unix.KinfoProc{fakeDarwinProc(20, 1)}, nil
			}
			return []unix.KinfoProc{fakeDarwinProc(20, 2)}, nil
		}
		getsid := func(int) (int, error) {
			queries++
			return 9, nil
		}
		w := &unixProofWindow{}
		cache := &darwinProofCache{}
		members, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, w, cache, snapshot, getsid, func(context.Context, int) error { pauses++; return nil }, time.Now)
		wantStart2 := darwinStartTime(fakeDarwinProc(20, 2).Proc.P_starttime)
		if err != nil || len(members) != 0 || calls != 4 || queries != 3 || pauses != 1 || w.attempts != 2 || cache.nonmembers[20] != wantStart2 {
			t.Fatalf("members=%v err=%v calls=%d queries=%d pauses=%d w=%+v cache=%+v", members, err, calls, queries, pauses, w, cache.nonmembers)
		}
	})

	for _, tc := range []struct {
		name    string
		start   int32
		retries int
	}{
		{name: "zombie-pid-reuse-retries-and-uncached", start: 2, retries: 1},
		{name: "unchanged-zombie-stays-stable-and-uncached", start: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, queries, pauses := 0, 0, 0
			snapshot := func() ([]unix.KinfoProc, error) {
				calls++
				switch calls {
				case 1:
					return []unix.KinfoProc{fakeDarwinProc(20, 1)}, nil
				case 2:
					zombie := fakeDarwinProc(20, tc.start)
					zombie.Proc.P_stat = darwinSZOMB
					return []unix.KinfoProc{zombie}, nil
				case 3, 4:
					if tc.retries == 0 {
						t.Fatal("unexpected retry for unchanged zombie")
					}
					return nil, nil
				default:
					t.Fatalf("unexpected snapshot %d", calls)
					return nil, nil
				}
			}
			getsid := func(int) (int, error) {
				queries++
				return 9, nil
			}
			w := &unixProofWindow{}
			cache := &darwinProofCache{}
			backoff := func(context.Context, int) error {
				pauses++
				// Check before the retry's empty S1 can prune a bad cache entry.
				if len(cache.nonmembers) != 0 {
					t.Fatalf("zombie cached before retry: %v", cache.nonmembers)
				}
				return nil
			}
			members, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, w, cache, snapshot, getsid, backoff, time.Now)
			if err != nil || len(members) != 0 || calls != 2+2*tc.retries || queries != 1 || pauses != tc.retries || w.attempts != 1+tc.retries || len(cache.nonmembers) != 0 {
				t.Fatalf("members=%v err=%v calls=%d queries=%d pauses=%d w=%+v cache=%+v", members, err, calls, queries, pauses, w, cache.nonmembers)
			}
		})
	}
}

func TestDarwinSawVanishedS2Policy(t *testing.T) {
	t.Run("checked-starts-runs-s2-and-caches-survivor", func(t *testing.T) {
		calls, pauses := 0, 0
		queries := make(map[int]int)
		snapshot := func() ([]unix.KinfoProc, error) {
			calls++
			if calls == 1 {
				return []unix.KinfoProc{fakeDarwinProc(20, 1), fakeDarwinProc(30, 1)}, nil
			}
			return []unix.KinfoProc{fakeDarwinProc(20, 1)}, nil
		}
		getsid := func(pid int) (int, error) {
			queries[pid]++
			if pid == 30 {
				return 0, unix.ESRCH
			}
			return 9, nil
		}
		w := &unixProofWindow{}
		cache := &darwinProofCache{}
		members, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, w, cache, snapshot, getsid, func(context.Context, int) error { pauses++; return nil }, time.Now)
		wantStart := darwinStartTime(fakeDarwinProc(20, 1).Proc.P_starttime)
		if err != nil || len(members) != 0 || calls != 4 || pauses != 1 || queries[20] != 1 || queries[30] != 1 || cache.nonmembers[20] != wantStart {
			t.Fatalf("members=%v err=%v calls=%d pauses=%d queries=%v cache=%+v", members, err, calls, pauses, queries, cache.nonmembers)
		}
	})

	t.Run("foreign-only-skips-s2", func(t *testing.T) {
		requireNonRootDarwin(t)
		calls, pauses := 0, 0
		queries := make(map[int]int)
		snapshot := func() ([]unix.KinfoProc, error) {
			calls++
			if calls == 1 {
				return []unix.KinfoProc{fakeDarwinProc(30, 1), fakeForeignDarwinProc(40, 1)}, nil
			}
			return []unix.KinfoProc{fakeForeignDarwinProc(40, 1)}, nil
		}
		getsid := func(pid int) (int, error) {
			queries[pid]++
			if pid == 30 {
				return 0, unix.ESRCH
			}
			return 9, nil
		}
		w := &unixProofWindow{}
		cache := &darwinProofCache{}
		members, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, w, cache, snapshot, getsid, func(context.Context, int) error { pauses++; return nil }, time.Now)
		wantStart := darwinStartTime(fakeForeignDarwinProc(40, 1).Proc.P_starttime)
		if err != nil || len(members) != 0 || calls != 3 || pauses != 1 || w.attempts != 2 || queries[30] != 1 || queries[40] != 2 || cache.nonmembers[40] != wantStart {
			t.Fatalf("members=%v err=%v calls=%d pauses=%d w=%+v queries=%v cache=%+v", members, err, calls, pauses, w, queries, cache.nonmembers)
		}
	})
}

func TestDarwinS2NewcomerAndZeroStart(t *testing.T) {
	t.Run("same-uid-esrch-retries", func(t *testing.T) {
		calls, pauses := 0, 0
		snapshot := func() ([]unix.KinfoProc, error) {
			calls++
			if calls == 2 {
				return []unix.KinfoProc{fakeDarwinProc(30, 1)}, nil
			}
			return nil, nil
		}
		getsid := func(int) (int, error) { return 0, unix.ESRCH }
		w := &unixProofWindow{}
		members, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, w, &darwinProofCache{}, snapshot, getsid, func(context.Context, int) error { pauses++; return nil }, time.Now)
		if err != nil || len(members) != 0 || calls != 4 || pauses != 1 || w.attempts != 2 {
			t.Fatalf("members=%v err=%v calls=%d pauses=%d w=%+v", members, err, calls, pauses, w)
		}
	})

	t.Run("foreign-uid-esrch-ignored", func(t *testing.T) {
		requireNonRootDarwin(t)
		calls, pauses, queries := 0, 0, 0
		snapshot := func() ([]unix.KinfoProc, error) {
			calls++
			if calls == 2 {
				return []unix.KinfoProc{fakeForeignDarwinProc(40, 1)}, nil
			}
			return nil, nil
		}
		getsid := func(int) (int, error) { queries++; return 0, unix.ESRCH }
		w := &unixProofWindow{}
		members, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, w, &darwinProofCache{}, snapshot, getsid, func(context.Context, int) error { pauses++; return nil }, time.Now)
		if err != nil || len(members) != 0 || calls != 2 || queries != 1 || pauses != 0 || w.attempts != 1 {
			t.Fatalf("members=%v err=%v calls=%d queries=%d pauses=%d w=%+v", members, err, calls, queries, pauses, w)
		}
	})

	t.Run("zero-start-s1-s2-never-skipped-or-cached", func(t *testing.T) {
		zero := fakeZeroStartDarwinProc(20)
		if got := darwinStartTime(zero.Proc.P_starttime); got != 0 {
			t.Fatalf("darwinStartTime(zero) = %d, want 0", got)
		}
		queries := 0
		snapshot := func() ([]unix.KinfoProc, error) { return []unix.KinfoProc{zero}, nil }
		getsid := func(int) (int, error) { queries++; return 9, nil }
		cache := &darwinProofCache{}
		for pass := 1; pass <= 2; pass++ {
			w := &unixProofWindow{}
			members, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, w, cache, snapshot, getsid, func(context.Context, int) error { return nil }, time.Now)
			if err != nil || len(members) != 0 || queries != 2*pass || len(cache.nonmembers) != 0 {
				t.Fatalf("pass=%d members=%v err=%v queries=%d cache=%+v", pass, members, err, queries, cache.nonmembers)
			}
		}
	})

	t.Run("zero-start-s2-newcomer-not-skipped", func(t *testing.T) {
		zero := fakeZeroStartDarwinProc(20)
		calls, queries, pauses := 0, 0, 0
		snapshot := func() ([]unix.KinfoProc, error) {
			calls++
			if calls == 2 {
				return []unix.KinfoProc{zero}, nil
			}
			return nil, nil
		}
		getsid := func(int) (int, error) { queries++; return 10, nil }
		w := &unixProofWindow{}
		members, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, w, &darwinProofCache{}, snapshot, getsid, func(context.Context, int) error { pauses++; return nil }, time.Now)
		if err != nil || len(members) != 0 || calls != 4 || queries != 1 || pauses != 1 || !w.memberSeen {
			t.Fatalf("members=%v err=%v calls=%d queries=%d pauses=%d w=%+v", members, err, calls, queries, pauses, w)
		}
	})
}

func TestDarwinS2NewcomerNotCachedUntilConfirmed(t *testing.T) {
	cache := &darwinProofCache{}
	queries := make(map[int]int)
	getsid := func(pid int) (int, error) {
		queries[pid]++
		return 9, nil
	}
	p20 := fakeDarwinProc(20, 1)
	p30 := fakeDarwinProc(30, 1)

	// Window 1: pid 30 appears only in S2; pid 20 is confirmed S1->S2, pid 30 is not cached.
	calls := 0
	_, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, &unixProofWindow{}, cache, func() ([]unix.KinfoProc, error) {
		calls++
		if calls == 1 {
			return []unix.KinfoProc{p20}, nil
		}
		return []unix.KinfoProc{p20, p30}, nil
	}, getsid, func(context.Context, int) error { return nil }, time.Now)
	if err != nil || queries[20] != 1 || queries[30] != 1 || cache.nonmembers[20] == 0 {
		t.Fatalf("window 1: err=%v queries=%v cache=%+v", err, queries, cache.nonmembers)
	}
	if _, ok := cache.nonmembers[30]; ok {
		t.Fatalf("window 1 cached S2 newcomer pid 30 prematurely: %+v", cache.nonmembers)
	}

	// Window 2: pid 30 is confirmed S1->S2; pid 20 uses cache, pid 30 is queried once in S1 then cached.
	_, err = darwinSessionWindow(context.Background(), 10, 1, nil, true, &unixProofWindow{}, cache, func() ([]unix.KinfoProc, error) {
		return []unix.KinfoProc{p20, p30}, nil
	}, getsid, func(context.Context, int) error { return nil }, time.Now)
	if err != nil || queries[20] != 1 || queries[30] != 2 || cache.nonmembers[30] != darwinStartTime(p30.Proc.P_starttime) {
		t.Fatalf("window 2: err=%v queries=%v cache=%+v", err, queries, cache.nonmembers)
	}

	// Window 3: both pid 20 and pid 30 hit cache with zero getsid queries.
	_, err = darwinSessionWindow(context.Background(), 10, 1, nil, true, &unixProofWindow{}, cache, func() ([]unix.KinfoProc, error) {
		return []unix.KinfoProc{p20, p30}, nil
	}, getsid, func(context.Context, int) error { return nil }, time.Now)
	if err != nil || queries[20] != 1 || queries[30] != 2 {
		t.Fatalf("window 3: err=%v queries=%v", err, queries)
	}
}

func TestDarwinForeignNonmemberCachingAndStability(t *testing.T) {
	requireNonRootDarwin(t)

	t.Run("confirmed-s1-s2-cached", func(t *testing.T) {
		cache := &darwinProofCache{}
		queries := 0
		fp := fakeForeignDarwinProc(40, 1)
		getsid := func(int) (int, error) { queries++; return 9, nil }
		snapshot := func() ([]unix.KinfoProc, error) { return []unix.KinfoProc{fp}, nil }
		for pass := 1; pass <= 2; pass++ {
			if _, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, &unixProofWindow{}, cache, snapshot, getsid, func(context.Context, int) error { return nil }, time.Now); err != nil {
				t.Fatalf("pass %d: %v", pass, err)
			}
		}
		if queries != 1 || cache.nonmembers[40] != darwinStartTime(fp.Proc.P_starttime) {
			t.Fatalf("queries=%d cache=%+v", queries, cache.nonmembers)
		}
	})

	t.Run("s2-exit-stays-stable", func(t *testing.T) {
		calls, pauses := 0, 0
		cache := &darwinProofCache{}
		snapshot := func() ([]unix.KinfoProc, error) {
			calls++
			if calls == 1 {
				return []unix.KinfoProc{fakeForeignDarwinProc(40, 1)}, nil
			}
			return nil, nil
		}
		_, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, &unixProofWindow{}, cache, snapshot, func(int) (int, error) { return 9, nil }, func(context.Context, int) error { pauses++; return nil }, time.Now)
		if err != nil || calls != 2 || pauses != 0 || len(cache.nonmembers) != 0 {
			t.Fatalf("err=%v calls=%d pauses=%d cache=%+v", err, calls, pauses, cache.nonmembers)
		}
	})

	t.Run("s2-pid-reuse-stays-stable-and-uncached", func(t *testing.T) {
		calls, pauses := 0, 0
		cache := &darwinProofCache{}
		snapshot := func() ([]unix.KinfoProc, error) {
			calls++
			if calls == 1 {
				return []unix.KinfoProc{fakeForeignDarwinProc(40, 1)}, nil
			}
			return []unix.KinfoProc{fakeForeignDarwinProc(40, 2)}, nil
		}
		_, err := darwinSessionWindow(context.Background(), 10, 1, nil, true, &unixProofWindow{}, cache, snapshot, func(int) (int, error) { return 9, nil }, func(context.Context, int) error { pauses++; return nil }, time.Now)
		if err != nil || calls != 2 || pauses != 0 || len(cache.nonmembers) != 0 {
			t.Fatalf("err=%v calls=%d pauses=%d cache=%+v", err, calls, pauses, cache.nonmembers)
		}
	})
}

func TestDarwinPersistedNonmembersAcrossOuterFenceRetry(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	p20 := fakeDarwinProc(20, 1)
	p40 := fakeDarwinProc(40, 1)
	p50 := fakeDarwinProc(50, 1)
	// Fake member pid 1 ensures signalUnixMembers skips signaling without touching any real process.
	member1 := fakeDarwinProc(1, 1)
	member1.Eproc.Pgid = 10

	scanCalls, snapCalls := 0, 0
	queries := make(map[int]int)
	now := time.Unix(100, 0)
	d := &darwinDomain{
		identity: Identity{PID: 10, Start: darwinStartTime(fakeDarwinProc(10, 1).Proc.P_starttime)},
		dead:     true,
		kq:       -1,
	}
	snapshot := func() ([]unix.KinfoProc, error) {
		snapCalls++
		switch snapCalls {
		case 1:
			// Outer attempt 0, inner attempt 0 S1: verify 20 and 40.
			return []unix.KinfoProc{p20, p40}, nil
		case 2, 3:
			// Inner attempt 0 S2 (confirm 20 & 40, observe member1) and inner attempt 1 S1 (return member1).
			return []unix.KinfoProc{p20, p40, member1}, nil
		default:
			// Outer attempt 1 S1/S2: 40 exited (pruned), 20 reused from d.nonmembers, 50 verified fresh.
			return []unix.KinfoProc{p20, p50}, nil
		}
	}
	getsid := func(pid int) (int, error) {
		if pid == 1 {
			t.Fatal("unexpected getsid for pid 1 pgrp member")
		}
		queries[pid]++
		return 9, nil
	}
	d.scan = func(ctx context.Context, w *unixProofWindow) ([]unixProcMember, error) {
		scanCalls++
		return d.scanWindowWith(ctx, w, snapshot, getsid, func(context.Context, int) error { return nil }, func() time.Time { return now })
	}

	if err := d.Fence(ctx); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	_, persisted := d.scanInputsCopy()
	if scanCalls != 2 || snapCalls != 5 || queries[20] != 1 || queries[40] != 1 || queries[50] != 1 {
		t.Fatalf("scanCalls=%d snapCalls=%d queries=%v persisted=%+v", scanCalls, snapCalls, queries, persisted)
	}
	if persisted[20] != darwinStartTime(p20.Proc.P_starttime) || persisted[50] != darwinStartTime(p50.Proc.P_starttime) {
		t.Fatalf("expected pid 20 and pid 50 persisted, got %+v", persisted)
	}
	if _, ok := persisted[40]; ok {
		t.Fatalf("expected dead pid 40 pruned from persisted nonmembers, got %+v", persisted)
	}
}

func TestDarwinPersistedNonmembersAcrossRepeatedLockInspect(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	id := uuid.NewString()
	leaderStart := darwinStartTime(fakeDarwinProc(10, 1).Proc.P_starttime)
	d := &darwinDomain{
		identity: Identity{PID: 10, Start: leaderStart, Boot: l.boot, Namespace: l.namespace, Domain: id},
		dead:     true,
		kq:       -1,
	}
	l.peers[id] = &peer{identity: d.identity, domain: d}
	e := entry{boot: l.boot, ticket: 1, id: id, generation: 1, phase: "held"}
	e.name = e.filename()
	writeAttempt(t, l, e, d.identity)

	p20 := fakeDarwinProc(20, 1)
	p30 := fakeDarwinProc(30, 1)
	p50 := fakeDarwinProc(50, 1)
	p60s1 := fakeDarwinProc(60, 1)
	p60s2 := fakeDarwinProc(60, 2)

	now := time.Unix(100, 0)
	inspectPass := 0
	snapCalls := 0
	queries := make(map[int]int)
	snapshot := func() ([]unix.KinfoProc, error) {
		snapCalls++
		if inspectPass == 1 {
			if snapCalls == 1 {
				now = now.Add(100 * time.Millisecond)
				return []unix.KinfoProc{p20, p30, p60s1}, nil
			}
			if snapCalls == 2 {
				now = now.Add(100 * time.Millisecond)
				return []unix.KinfoProc{p20, p30, p60s1, p50}, nil
			}
			now = now.Add(700 * time.Millisecond)
			return []unix.KinfoProc{p20, p30, p60s1, p50}, nil
		}
		return []unix.KinfoProc{p20, p60s2}, nil
	}
	getsid := func(pid int) (int, error) {
		queries[pid]++
		if pid == 50 {
			return 0, unix.ESRCH
		}
		return 9, nil
	}
	backoff := func(_ context.Context, attempt int) error {
		now = now.Add(unixFenceDelay(attempt))
		return nil
	}
	d.scan = func(ctx context.Context, w *unixProofWindow) ([]unixProcMember, error) {
		return d.scanWindowWith(ctx, w, snapshot, getsid, backoff, func() time.Time { return now })
	}

	// Pass 1: inspect fails with ProofChurnError while confirming {20, 30, 60} into d.nonmembers.
	inspectPass = 1
	ctx1 := proofDeadlineContext{Context: context.Background(), end: now.Add(3 * time.Second)}
	suspected, removed, err := l.inspect(ctx1, e)
	var churn *ProofChurnError
	if suspected || removed || !errors.As(err, &churn) || churn.Attempts != 4 {
		t.Fatalf("inspect pass 1: suspected=%v removed=%v err=%v", suspected, removed, err)
	}
	if _, statErr := os.Stat(filepath.Join(l.dir, e.name)); statErr != nil {
		t.Fatalf("expected real lock record retained after churn: %v", statErr)
	}
	_, afterPass1 := d.scanInputsCopy()
	if len(afterPass1) != 3 || afterPass1[20] != darwinStartTime(p20.Proc.P_starttime) || afterPass1[30] != darwinStartTime(p30.Proc.P_starttime) || afterPass1[60] != darwinStartTime(p60s1.Proc.P_starttime) {
		t.Fatalf("expected {20,30,60} persisted after pass 1, got %+v", afterPass1)
	}

	// Pass 2: repeated inspect reuses pid 20, prunes dead pid 30, re-verifies reused pid 60, and reaps record.
	inspectPass = 2
	suspected, removed, err = l.inspect(context.Background(), e)
	if err != nil || suspected || !removed {
		t.Fatalf("inspect pass 2: suspected=%v removed=%v err=%v", suspected, removed, err)
	}
	if _, statErr := os.Stat(filepath.Join(l.dir, e.name)); !os.IsNotExist(statErr) {
		t.Fatalf("expected real lock record removed after reap, got %v", statErr)
	}
	_, afterPass2 := d.scanInputsCopy()
	if queries[20] != 1 || queries[30] != 1 || queries[60] != 2 {
		t.Fatalf("unexpected getsid counts across repeated inspect: %v", queries)
	}
	if len(afterPass2) != 2 || afterPass2[20] != darwinStartTime(p20.Proc.P_starttime) || afterPass2[60] != darwinStartTime(p60s2.Proc.P_starttime) {
		t.Fatalf("expected {20:s1, 60:s2} with 30 pruned after pass 2, got %+v", afterPass2)
	}
}
