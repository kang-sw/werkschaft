//go:build windows

package wslock

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

const usageWorkloadBytes = 64 * 1024

func TestWindowsUsageWorkloadHelper(t *testing.T) {
	if os.Getenv("WSLOCK_USAGE_HELPER") != "1" {
		return
	}
	ioFile := os.Getenv("WSLOCK_USAGE_IO_FILE")
	if ioFile == "" {
		fmt.Fprintln(os.Stderr, "missing WSLOCK_USAGE_IO_FILE")
		os.Exit(2)
	}
	payload := bytes.Repeat([]byte("wslock-usage-io!"), usageWorkloadBytes/16)
	if err := os.WriteFile(ioFile, payload, 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "write: %v\n", err)
		os.Exit(3)
	}
	readBack, err := os.ReadFile(ioFile)
	if err != nil || len(readBack) != len(payload) {
		fmt.Fprintf(os.Stderr, "read: len=%d err=%v\n", len(readBack), err)
		os.Exit(4)
	}

	// Burn CPU until the kernel records at least one user/kernel accounting tick
	// for this process so JobObjectBasicAndIoAccountingInformation is strictly > 0.
	var sink uint64
	deadline := time.Now().Add(5 * time.Second)
	for {
		for i := 0; i < 100000; i++ {
			sink = sink*6364136223846793005 + uint64(i) + 1
		}
		var creation, exit, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(windows.CurrentProcess(), &creation, &exit, &kernel, &user); err == nil {
			kTicks := uint64(kernel.HighDateTime)<<32 | uint64(kernel.LowDateTime)
			uTicks := uint64(user.HighDateTime)<<32 | uint64(user.LowDateTime)
			if kTicks+uTicks > 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			break
		}
	}

	// Deliberate fixture blocking: stay alive inside the Job Object until parent
	// closes stdin or fences the domain so live working-set and job queries see
	// the running process.
	fmt.Printf("WORK_DONE %d\n", sink)
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Scan()
	runtime.KeepAlive(readBack)
	os.Exit(0)
}

func TestReadUsageWindowsJobObjectAccounting(t *testing.T) {
	ioFile := filepath.Join(t.TempDir(), "usage-io.bin")
	l := testLock(t, t.TempDir(), Options{})

	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsUsageWorkloadHelper$")
	cmd.Env = append(os.Environ(), "WSLOCK_USAGE_HELPER=1", "WSLOCK_USAGE_IO_FILE="+ioFile)
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr

	id := uuid.NewString()
	d, err := StartDomain(cmd, id)
	if err != nil {
		t.Fatalf("StartDomain failed: %v", err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()

	var (
		closedStdin bool
		fenced      bool
		joined      bool
		released    bool
		closedDom   bool
		lease       *Lease
	)
	closeStdin := func() {
		if !closedStdin {
			closedStdin = true
			_ = stdinPipe.Close()
		}
	}
	t.Cleanup(func() {
		closeStdin()
		if !fenced {
			fenced = true
			_ = d.Fence(testContext(t))
		}
		if !joined {
			joined = true
			<-waited
		}
		if lease != nil && !released {
			released = true
			if err := lease.Release(); err != nil {
				t.Error(err)
			}
		}
		if !closedDom {
			closedDom = true
			_ = d.Close()
		}
	})

	lease, err = l.Acquire(testContext(t), d)
	if err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}

	line := readHelperLine(t, bufio.NewReader(stdoutPipe), d)
	if !strings.HasPrefix(line, "WORK_DONE ") {
		t.Fatalf("unexpected helper output: %q", line)
	}

	snap, err := l.Snapshot(testContext(t))
	if err != nil || len(snap.Attempts) != 1 {
		t.Fatalf("snapshot %+v: %v", snap, err)
	}

	before := l.CountFileIO()
	got := ReadUsage([]*Lock{l})
	if len(got) != 1 {
		t.Fatalf("ReadUsage len=%d readings=%+v", len(got), got)
	}
	r := got[0]
	if r.Attempt != id || r.Unavailable != "" || r.Breakaway || r.Procs < 1 || r.MemBytes == 0 ||
		r.CPU <= 0 || r.ReadBytes < usageWorkloadBytes || r.WriteBytes < usageWorkloadBytes {
		t.Fatalf("live Windows JobObject usage = %+v (want Attempt=%q Unavailable=\"\" Breakaway=false Procs>=1 MemBytes>0 CPU>0 ReadBytes>=%d WriteBytes>=%d)",
			r, id, usageWorkloadBytes, usageWorkloadBytes)
	}

	filtered := ReadUsageOf([]*Lock{l}, id)
	if len(filtered) != 1 || filtered[0].Attempt != id || filtered[0].Unavailable != "" ||
		filtered[0].Procs < 1 || filtered[0].MemBytes == 0 || filtered[0].CPU < r.CPU ||
		filtered[0].ReadBytes < r.ReadBytes || filtered[0].WriteBytes < r.WriteBytes {
		t.Fatalf("ReadUsageOf(%q) = %+v (baseline %+v)", id, filtered, r)
	}
	if absent := ReadUsageOf([]*Lock{l}, "absent"); len(absent) != 0 {
		t.Fatalf("ReadUsageOf(absent) = %+v, want empty", absent)
	}
	if after := l.CountFileIO(); after != before {
		t.Fatalf("ReadUsage touched lock files: before=%+v after=%+v", before, after)
	}

	// Clean teardown: let helper exit gracefully, fence/drain job, release lease,
	// close domain, refresh snapshot to drop cached peer, and confirm no job handle leaks.
	closeStdin()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 15*time.Second)))
	defer timer.Stop()
	select {
	case waitErr := <-waited:
		joined = true
		if waitErr != nil {
			t.Fatalf("workload helper exited with error: %v", waitErr)
		}
	case <-timer.C:
		_ = d.Fence(testContext(t))
		joined = true
		<-waited
		t.Fatal("timed out waiting for workload helper exit")
	}

	fenced = true
	if err := d.Fence(testContext(t)); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	if empty, err := d.Empty(); err != nil || !empty {
		t.Fatalf("Empty after Fence = (%v, %v), want (true, nil)", empty, err)
	}
	released = true
	if err := lease.Release(); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	closedDom = true
	if err := d.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	closedReading := ReadUsage([]*Lock{{peers: map[string]*peer{id: {domain: d}}}})
	if len(closedReading) != 1 || closedReading[0].Unavailable != UsageNoHandle {
		t.Fatalf("closed domain usage = %+v, want %q", closedReading, UsageNoHandle)
	}

	if postSnap, err := l.Snapshot(testContext(t)); err != nil || len(postSnap.Attempts) != 0 {
		t.Fatalf("post-release snapshot %+v: %v", postSnap, err)
	}
	if afterRelease := ReadUsage([]*Lock{l}); len(afterRelease) != 0 {
		t.Fatalf("post-release cached usage = %+v, want empty", afterRelease)
	}
	wstestutil.Wait(t, "named job object destroyed after teardown", func() (bool, string) {
		h, openErr := openNamedJob(id)
		if h != 0 {
			_ = windows.CloseHandle(h)
			return false, "job still openable"
		}
		if errors.Is(openErr, windows.ERROR_FILE_NOT_FOUND) {
			return true, "gone"
		}
		return false, fmt.Sprintf("openNamedJob err=%v", openErr)
	})
}

func TestReadUsageWindowsBreakawayFlagPreservesMetrics(t *testing.T) {
	ioFile := filepath.Join(t.TempDir(), "breakaway-io.bin")
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsUsageWorkloadHelper$")
	cmd.Env = append(os.Environ(), "WSLOCK_USAGE_HELPER=1", "WSLOCK_USAGE_IO_FILE="+ioFile)
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr

	id := uuid.NewString()
	d, _, err := StartDomainWithOptions(cmd, id, StartDomainOptions{JobBreakaway: true})
	if err != nil {
		t.Fatalf("StartDomainWithOptions(JobBreakaway=true) failed: %v", err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = stdinPipe.Close()
		_ = d.Fence(testContext(t))
		<-waited
		_ = d.Close()
	})

	line := readHelperLine(t, bufio.NewReader(stdoutPipe), d)
	if !strings.HasPrefix(line, "WORK_DONE ") {
		t.Fatalf("unexpected helper output: %q", line)
	}

	peerDom, err := openDomain(d.Identity())
	if err != nil {
		t.Fatalf("openDomain failed: %v", err)
	}
	defer peerDom.Close()

	got := ReadUsage([]*Lock{{peers: map[string]*peer{id: {domain: peerDom}}}})
	if len(got) != 1 {
		t.Fatalf("breakaway readings: %+v", got)
	}
	r := got[0]
	if r.Attempt != id || r.Unavailable != "" || !r.Breakaway || r.Procs < 1 || r.MemBytes == 0 || r.CPU <= 0 {
		t.Fatalf("breakaway usage = %+v, want Breakaway=true with live metrics", r)
	}
}

func TestReadUsageWindowsUnavailableStates(t *testing.T) {
	cases := []struct {
		name   string
		domain *windowsDomain
		want   string
	}{
		{"closed", &windowsDomain{closed: true}, UsageNoHandle},
		{"closed_peer", &windowsDomain{peer: true, closed: true, openJob: peerJobOpenErr(windows.ERROR_ACCESS_DENIED)}, UsageNoHandle},
		{"job_gone", &windowsDomain{peer: true, openJob: peerJobOpenErr(windows.ERROR_FILE_NOT_FOUND)}, UsageNoHandle},
		{"access_denied", &windowsDomain{peer: true, openJob: peerJobOpenErr(windows.ERROR_ACCESS_DENIED)}, UsageAccessDenied},
		{"other_job_error", &windowsDomain{peer: true, openJob: peerJobOpenErr(windows.ERROR_INVALID_HANDLE)}, UsageNoHandle},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ReadUsage([]*Lock{{peers: map[string]*peer{tc.name: {domain: tc.domain}}}})
			if len(got) != 1 || got[0].Unavailable != tc.want {
				t.Fatalf("got %+v, want Unavailable=%q", got, tc.want)
			}
		})
	}
}

func TestReadUsageWindowsConcurrentDomainClose(t *testing.T) {
	s := startSupervisor(t)
	for i := 0; i < 20; i++ {
		d, err := openDomain(s.domain.Identity())
		if err != nil {
			t.Fatal(err)
		}
		id := d.Identity().Domain
		l := &Lock{peers: map[string]*peer{id: {domain: d}}}
		entered, done := make(chan struct{}), make(chan struct{})
		go func() {
			close(entered)
			ReadUsage([]*Lock{l})
			close(done)
		}()
		wstestutil.WaitSignal(t, "usage started", entered)
		l.discardPeer(id)
		wstestutil.WaitSignal(t, "usage joined after domain close", done)
		if got := ReadUsage([]*Lock{l}); len(got) != 0 {
			t.Fatal(got)
		}
	}
}
