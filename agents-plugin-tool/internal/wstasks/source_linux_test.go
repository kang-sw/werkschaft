package wstasks

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These fail to compile when an offset of the portable parser differs from the
// x/sys layout, so a cross-compile checks both architectures.
var (
	_ [direntLength]byte = [unsafe.Offsetof(unix.Dirent{}.Reclen)]byte{}
	_ [direntName]byte   = [unsafe.Offsetof(unix.Dirent{}.Name)]byte{}
)

func newLinuxTestSource(t *testing.T) *linuxSource {
	t.Helper()
	s := newSource().(*linuxSource)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// useProcDir replaces /proc for process passes.
func useProcDir(t *testing.T, s *linuxSource, dir string) {
	t.Helper()
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if s.proc >= 0 {
		_ = unix.Close(s.proc)
	}
	s.proc = fd
}

func linuxProcesses(t *testing.T, s source) map[int]processReading {
	t.Helper()
	ps, err := s.processes()
	if err != nil {
		t.Fatal(err)
	}
	byPID := make(map[int]processReading, len(ps))
	for _, p := range ps {
		byPID[p.pid] = p
	}
	if len(byPID) != len(ps) {
		t.Fatalf("%d rows for %d pids", len(ps), len(byPID))
	}
	return byPID
}

func linuxStart(t *testing.T, pid int) uint64 {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return start
}

// ownDescriptors does not count the descriptor that lists them.
func ownDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(entries) - 1
}

func TestTaskLinuxHost(t *testing.T) {
	t.Setenv("PATH", "")
	s := newLinuxTestSource(t)
	s.buf = make([]byte, 1) // reach the real sizes by growth
	s.host(time.Unix(1000, 0))
	r := s.host(time.Unix(1002, 0))
	if r.aggregate.Status != wsostelemetry.StatusOK || r.aggregate.MemTotalBytes == 0 {
		t.Errorf("aggregate: %+v", r.aggregate)
	}
	online := 0
	for i, c := range r.cores {
		if c.busy > c.total {
			t.Errorf("core %d: %+v", i, c)
		}
		if c.total > 0 {
			online++
		}
	}
	if online < 1 {
		t.Errorf("no online core in %+v", r.cores)
	}
	if !r.swapOK || r.swapUsed > r.swapTotal {
		t.Errorf("swap: ok=%v used=%d total=%d", r.swapOK, r.swapUsed, r.swapTotal)
	}
	// A sandbox may have nothing but a loopback link.
	if devices, _ := filepath.Glob("/sys/class/net/*/device"); len(devices) > 0 && !r.networkOK {
		t.Errorf("network unavailable although %v exist", devices)
	}
	if !r.uptimeOK || r.uptimeSeconds == 0 {
		t.Errorf("uptime: ok=%v %ds", r.uptimeOK, r.uptimeSeconds)
	}
	if !r.threadsOK || r.selfThreads < 1 || !r.handlesOK || r.selfHandles < 1 {
		t.Errorf("self: threads=%d/%v handles=%d/%v", r.selfThreads, r.threadsOK, r.selfHandles, r.handlesOK)
	}
	if s.proc >= 0 {
		t.Error("a host sample opened the process list")
	}
}

func TestTaskLinuxSelf(t *testing.T) {
	t.Setenv("PATH", "")
	s := newLinuxTestSource(t)
	p := linuxProcesses(t, s)[os.Getpid()]
	sid, err := unix.Getsid(0)
	if err != nil {
		t.Fatal(err)
	}
	comm, err := os.ReadFile("/proc/self/comm")
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimSuffix(string(comm), "\n")
	if start := linuxStart(t, os.Getpid()); p.pid == 0 || p.ppid != os.Getppid() || p.sid != sid || p.start != start || p.name != name || p.state == "" {
		t.Errorf("identity: %+v, want ppid=%d sid=%d start=%d name=%q", p, os.Getppid(), sid, start, name)
	}
	if !p.cpuOK || !p.rssOK || p.rss == 0 || !p.handlesOK || p.handles == 0 {
		t.Errorf("metrics: %+v", p)
	}
	// Storage accounting is a kernel option.
	b, _ := os.ReadFile("/proc/self/io")
	if want := strings.Contains(string(b), "\nwrite_bytes:"); p.ioOK != want {
		t.Errorf("io available = %v, want %v", p.ioOK, want)
	}
}

// CPU time only grows, so the reading must fall between two direct ones, less
// the rounding of user and system time to whole ticks.
func TestTaskLinuxCPUUnits(t *testing.T) {
	s := newLinuxTestSource(t)
	used := func() time.Duration {
		var ru unix.Rusage
		if err := unix.Getrusage(unix.RUSAGE_SELF, &ru); err != nil {
			t.Fatal(err)
		}
		return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
	}
	x := 1.0
	for used() < 200*time.Millisecond {
		for i := 0; i < 1_000_000; i++ {
			x = math.Sqrt(x + float64(i))
		}
	}
	runtime.KeepAlive(x)
	before := used()
	p := linuxProcesses(t, s)[os.Getpid()]
	after := used()
	if slack := 50 * time.Millisecond; !p.cpuOK || p.cpu < before-slack || p.cpu > after+slack {
		t.Fatalf("cpu = %v (ok=%v), want about %v..%v", p.cpu, p.cpuOK, before, after)
	}
}

func TestTaskLinuxFDCount(t *testing.T) {
	s := newLinuxTestSource(t)
	linuxProcesses(t, s) // opens the kept descriptors
	s.host(time.Unix(1000, 0))
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for i := 0; i < 100; i++ {
		fd, err := unix.FcntlInt(f.Fd(), unix.F_DUPFD_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fd)
	}
	modes := []bool{false} // list the entries
	if s.fdSize {
		modes = append(modes, true)
	}
	for _, s.fdSize = range modes {
		want := ownDescriptors(t)
		if r := s.host(time.Unix(1000, 0)); !r.handlesOK || r.selfHandles != want {
			t.Errorf("size=%v: host descriptors = %d (ok=%v), want %d", s.fdSize, r.selfHandles, r.handlesOK, want)
		}
		if p := linuxProcesses(t, s)[os.Getpid()]; !p.handlesOK || p.handles != want {
			t.Errorf("size=%v: process descriptors = %d (ok=%v), want %d", s.fdSize, p.handles, p.handlesOK, want)
		}
	}
}

// TestTaskLinuxHelper is the child of TestTaskLinuxChildSession.
func TestTaskLinuxHelper(t *testing.T) {
	if os.Getenv("WS_TASK_LINUX_HELPER") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
}

func TestTaskLinuxChildSession(t *testing.T) {
	t.Setenv("PATH", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	defer r.Close()
	// StartProcess returns after the child's setsid and exec have succeeded.
	child, err := os.StartProcess(exe, []string{exe, "-test.run=^TestTaskLinuxHelper$"}, &os.ProcAttr{
		Env:   append(os.Environ(), "WS_TASK_LINUX_HELPER=1"),
		Files: []*os.File{r, nil, nil},
		Sys:   &syscall.SysProcAttr{Setsid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	reaped := false
	defer func() {
		if !reaped {
			_ = child.Kill()
			_, _ = child.Wait()
		}
	}()
	s := newLinuxTestSource(t)
	live := linuxProcesses(t, s)[child.Pid]
	if live.ppid != os.Getpid() || live.sid != child.Pid || live.start != linuxStart(t, child.Pid) || !live.cpuOK || !live.rssOK || !live.handlesOK {
		t.Fatalf("child: %+v", live)
	}
	if err := child.Kill(); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "unreaped child is a zombie", func() (bool, string) {
		p := linuxProcesses(t, s)[child.Pid]
		return p.state == "zombie" && p.start == live.start && p.sid == child.Pid, fmt.Sprintf("%+v", p)
	})
	// The row of a listed process that ends before we open it must vanish.
	listed, err := s.list()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	reaped = true
	for _, p := range listed {
		if p.pid != child.Pid {
			continue
		}
		if exists, err := s.readProcess(&p); err != nil || exists && p.start == live.start {
			t.Errorf("reaped child: exists=%v err=%v %+v", exists, err, p)
		}
		return
	}
	t.Error("zombie missing from the list")
}

// Plain files stand in for processes that a test cannot create.
func TestTaskLinuxProcessFixtures(t *testing.T) {
	root := t.TempDir()
	put := func(pid int, stat string, mode os.FileMode) {
		dir := filepath.Join(root, strconv.Itoa(pid))
		if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), mode); err != nil {
			t.Fatal(err)
		}
	}
	put(2_000_000_001, linuxStat("other user", "4100"), 0o644) // no io file
	put(2_000_000_002, linuxStat("released", "-1"), 0o644)
	put(2_000_000_003, linuxStat("hidden", "4100"), 0)
	if err := os.Symlink("missing", filepath.Join(root, "2000000004")); err != nil {
		t.Fatal(err)
	}
	s := newLinuxTestSource(t)
	s.hz, s.fdSize = 100, false
	useProcDir(t, s, root)
	got := linuxProcesses(t, s)
	want := processReading{
		pid: 2_000_000_001, ppid: 17, sid: 4100, start: 987654, name: "other user", state: "sleeping",
		cpu: 17500 * time.Millisecond, cpuOK: true, rss: 2560 * uint64(os.Getpagesize()), rssOK: true, handlesOK: true,
	}
	if got[want.pid] != want {
		t.Errorf("row = %+v, want %+v", got[want.pid], want)
	}
	if os.Geteuid() != 0 { // root ignores file modes
		hidden, ok := got[2_000_000_003]
		if !ok || hidden != (processReading{pid: 2_000_000_003}) {
			t.Errorf("hidden row = %+v, %v", hidden, ok)
		}
	}
	if len(got) != 2 {
		t.Errorf("%d rows, want 2: %+v", len(got), got)
	}
	// Errors other than an ended or hidden process must not shorten the list.
	if exists, err := unreadable(&processReading{pid: 1}, unix.EMFILE); exists || !errors.Is(err, unix.EMFILE) {
		t.Errorf("out of descriptors: exists=%v err=%v", exists, err)
	}
}

func TestTaskLinuxLinks(t *testing.T) {
	root := t.TempDir()
	link := func(target string, name ...string) {
		path := filepath.Join(append([]string{root}, name...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	link("../../../0000:03:00.0", "enp3s0", "device")
	link("../bond0", "enp3s0", "master")
	link("../../../vmbus", "eth0", "device")
	link("../../../0001:00:02.0", "vf0", "device")
	link("../../../net/eth0", "vf0", "master")
	link("../br0", "veth1", "master")
	s := newLinuxTestSource(t)
	s.sysNet = root + "/"
	for name, want := range map[string]linkKind{
		"enp3s0": linkHardware, "eth0": linkHardware, "vf0": linkCovered, "veth1": linkVirtual, "absent": linkVirtual,
	} {
		if got := s.classifyLink(name); got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	row := func(name string) string { return name + ": 5 1 0 0 0 0 0 0 7 1 0 0 0 0 0 0\n" }
	if rx, tx, ok := s.readNetwork([]byte(row("enp3s0") + row("eth0") + row("vf0") + row("veth1"))); !ok || rx != 10 || tx != 14 || len(s.links) != 4 {
		t.Errorf("network = %d, %d, %v with %d known links", rx, tx, ok, len(s.links))
	}
	// Known links are not looked up again until one goes away.
	if err := os.Remove(filepath.Join(root, "eth0", "device")); err != nil {
		t.Fatal(err)
	}
	if rx, _, _ := s.readNetwork([]byte(row("enp3s0") + row("eth0") + row("vf0") + row("veth1"))); rx != 10 {
		t.Errorf("kept links: rx = %d, want 10", rx)
	}
	if _, _, ok := s.readNetwork([]byte(row("enp3s0"))); !ok || s.links != nil {
		t.Errorf("links kept after one went away: %v", s.links)
	}
}

func TestTaskLinuxClose(t *testing.T) {
	s := newLinuxTestSource(t)
	s.host(time.Unix(1000, 0))
	if _, err := s.processes(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.processes(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("processes after Close: %v", err)
	}
	r := s.host(time.Unix(1002, 0))
	if r.aggregate.Status == wsostelemetry.StatusOK || r.cores != nil || r.swapOK || r.networkOK || r.uptimeOK || r.threadsOK || r.handlesOK {
		t.Errorf("host after Close: %+v", r)
	}
	if s.buf != nil || s.links != nil || s.proc >= 0 || s.stat.file != nil || s.meminfo.file != nil || s.netdev.file != nil || s.self.file != nil {
		t.Errorf("Close kept resources: %+v", s)
	}
}

// Gate 7. The passes read real /proc entries through a small directory of
// links, so their cost does not depend on the number of processes on the host.
func TestTaskLinuxNoLeaks(t *testing.T) {
	t.Setenv("PATH", "")
	root := t.TempDir()
	pids := []int{1, os.Getpid(), os.Getppid(), math.MaxInt32} // the last one never exists
	for _, pid := range pids {
		if err := os.Symlink(fmt.Sprintf("/proc/%d", pid), filepath.Join(root, strconv.Itoa(pid))); err != nil && !errors.Is(err, os.ErrExist) {
			t.Fatal(err)
		}
	}
	s := newLinuxTestSource(t)
	bySize := s.fdSize
	linuxProcesses(t, s) // one full pass over the host
	useProcDir(t, s, root)
	pass := func(i int) {
		s.fdSize = bySize && i%2 == 0
		if r := s.host(time.Unix(int64(i), 0)); len(r.cores) == 0 || !r.handlesOK {
			t.Fatalf("host: %+v", r)
		}
		if p := linuxProcesses(t, s)[os.Getpid()]; !p.handlesOK {
			t.Fatalf("own process: %+v", p)
		}
	}
	for i := 0; i < 50; i++ {
		pass(i)
	}
	before := ownDescriptors(t)
	for i := 0; i < 1000; i++ {
		pass(50 + i)
	}
	if after := ownDescriptors(t); after != before {
		t.Errorf("descriptors went from %d to %d", before, after)
	}
	// A new source per viewing interval must return all of its descriptors.
	for i := 0; i < 20; i++ {
		other := newLinuxTestSource(t)
		other.host(time.Unix(1000, 0))
		useProcDir(t, other, root)
		linuxProcesses(t, other)
		if err := other.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if after := ownDescriptors(t); after != before {
		t.Errorf("descriptors went from %d to %d over 20 sources", before, after)
	}
}
