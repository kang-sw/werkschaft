package wstasks

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func newDarwinTestSource(t *testing.T) *darwinSource {
	t.Helper()
	s := newSource().(*darwinSource)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func findProcess(t *testing.T, s source, pid int) processReading {
	t.Helper()
	ps, err := s.processes()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.pid == pid {
			return p
		}
	}
	t.Fatalf("pid %d missing from %d processes", pid, len(ps))
	return processReading{}
}

// Sizes and offsets come from the macOS SDK headers and match on both
// architectures.
func TestTaskDarwinABI(t *testing.T) {
	for _, tt := range []struct {
		name      string
		got, want uintptr
	}{
		{"rusage_info_v2", unsafe.Sizeof(procRusage{}), 160},
		{"ri_resident_size", unsafe.Offsetof(procRusage{}.residentSize), 64},
		{"ri_diskio_bytesread", unsafe.Offsetof(procRusage{}.diskIOBytesRead), 144},
		{"proc_bsdinfo", unsafe.Sizeof(procBSDInfo{}), 136},
		{"pbi_name", unsafe.Offsetof(procBSDInfo{}.name), 64},
		{"pbi_start_tvsec", unsafe.Offsetof(procBSDInfo{}.startSec), 120},
		{"proc_taskinfo", unsafe.Sizeof(procTaskInfo{}), 96},
		{"pti_threadnum", unsafe.Offsetof(procTaskInfo{}.threadCount), 84},
		{"proc_fdinfo", unsafe.Sizeof(procFDInfo{}), 8},
		{"kinfo_proc", unsafe.Sizeof(unix.KinfoProc{}), unix.SizeofKinfoProc},
	} {
		if tt.got != tt.want {
			t.Errorf("%s = %d, want %d", tt.name, tt.got, tt.want)
		}
	}
}

func TestTaskDarwinHost(t *testing.T) {
	t.Setenv("PATH", "")
	s := newDarwinTestSource(t)
	s.host(time.Unix(1000, 0))
	r := s.host(time.Unix(1002, 0))
	if r.aggregate.Status != wsostelemetry.StatusOK || r.aggregate.MemTotalBytes == 0 {
		t.Errorf("aggregate: %+v", r.aggregate)
	}
	if r.aggregate.DiskUnavailableReason != wsostelemetry.DiskUnsupported {
		t.Errorf("disk reason: %v", r.aggregate.DiskUnavailableReason)
	}
	ncpu, err := unix.SysctlUint32("hw.logicalcpu")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.cores) != int(ncpu) {
		t.Errorf("cores = %d, want %d", len(r.cores), ncpu)
	}
	for i, c := range r.cores {
		if c.total == 0 || c.busy > c.total {
			t.Errorf("core %d: %+v", i, c)
		}
	}
	if !r.swapOK || r.swapUsed > r.swapTotal {
		t.Errorf("swap: ok=%v used=%d total=%d", r.swapOK, r.swapUsed, r.swapTotal)
	}
	if !r.networkOK {
		t.Error("network unavailable")
	}
	if !r.uptimeOK || r.uptimeSeconds == 0 {
		t.Errorf("uptime: ok=%v %ds", r.uptimeOK, r.uptimeSeconds)
	}
	if !r.threadsOK || r.selfThreads < 1 || !r.handlesOK || r.selfHandles < 1 {
		t.Errorf("self: threads=%d/%v handles=%d/%v", r.selfThreads, r.threadsOK, r.selfHandles, r.handlesOK)
	}
}

func TestTaskDarwinSelf(t *testing.T) {
	t.Setenv("PATH", "")
	s := newDarwinTestSource(t)
	p := findProcess(t, s, os.Getpid())
	sid, err := unix.Getsid(0)
	if err != nil {
		t.Fatal(err)
	}
	k, err := unix.SysctlKinfoProc("kern.proc.pid", os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	start := uint64(k.Proc.P_starttime.Sec)*1_000_000 + uint64(k.Proc.P_starttime.Usec)
	if p.ppid != os.Getppid() || p.sid != sid || p.start != start || p.name == "" || p.state != "running" {
		t.Errorf("identity: %+v, want ppid=%d sid=%d start=%d", p, os.Getppid(), sid, start)
	}
	if !p.cpuOK || !p.rssOK || p.rss == 0 || !p.ioOK || !p.handlesOK || p.handles == 0 {
		t.Errorf("metrics: %+v", p)
	}
}

// Other users' rows keep identity, and refused metrics are not measured zeros.
func TestTaskDarwinCrossUser(t *testing.T) {
	t.Setenv("PATH", "")
	if os.Geteuid() == 0 {
		t.Skip("root can read every process")
	}
	p := findProcess(t, newDarwinTestSource(t), 1)
	if p.name != "launchd" || p.ppid != 0 || p.sid != 1 || p.start == 0 {
		t.Errorf("launchd identity: %+v", p)
	}
	if p.cpuOK || p.rssOK || p.ioOK || p.handlesOK {
		t.Errorf("launchd metrics should be unavailable: %+v", p)
	}
}

// Compare with getrusage, which needs no unit conversion. A wrong timebase is
// off by about 42x on Apple silicon, natively or under Rosetta.
func TestTaskDarwinCPUUnits(t *testing.T) {
	s := newDarwinTestSource(t)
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
	p := findProcess(t, s, os.Getpid())
	after := used()
	if !p.cpuOK || p.cpu < before/2 || p.cpu > 2*after {
		t.Fatalf("cpu = %v (ok=%v), want about %v..%v", p.cpu, p.cpuOK, before, after)
	}
}

func TestTaskDarwinFDCount(t *testing.T) {
	s := newDarwinTestSource(t)
	base, ok := s.fdCount(os.Getpid())
	if !ok {
		t.Fatal("own descriptors unavailable")
	}
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Cross the initial buffer size to exercise growth.
	for i := 1; i < minFDEntries+100; i++ {
		fd, err := unix.FcntlInt(f.Fd(), unix.F_DUPFD_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fd)
	}
	if got, ok := s.fdCount(os.Getpid()); !ok || got != base+minFDEntries+100 {
		t.Fatalf("descriptors = %d (ok=%v), want %d", got, ok, base+minFDEntries+100)
	}
}

// TestTaskDarwinHelper is the child of TestTaskDarwinChildSession.
func TestTaskDarwinHelper(t *testing.T) {
	if os.Getenv("WS_TASK_DARWIN_HELPER") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
}

func TestTaskDarwinChildSession(t *testing.T) {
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
	child, err := os.StartProcess(exe, []string{exe, "-test.run=^TestTaskDarwinHelper$"}, &os.ProcAttr{
		Env:   append(os.Environ(), "WS_TASK_DARWIN_HELPER=1"),
		Files: []*os.File{r, nil, nil},
		Sys:   &syscall.SysProcAttr{Setsid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer child.Wait()
	defer child.Kill()
	s := newDarwinTestSource(t)
	live := findProcess(t, s, child.Pid)
	if live.ppid != os.Getpid() || live.sid != child.Pid || live.start == 0 || !live.cpuOK || !live.rssOK || !live.ioOK || !live.handlesOK {
		t.Fatalf("child: %+v", live)
	}
	if err := child.Kill(); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "unreaped child is a zombie", func() (bool, string) {
		p := findProcess(t, s, child.Pid)
		return p.state == "zombie" && p.start == live.start, p.state
	})
}

func TestTaskDarwinInterfaces(t *testing.T) {
	row := func(name string, kind byte, rx, tx uint64) []byte {
		b := make([]byte, ifMIBSize)
		copy(b[:ifMIBNameSize], name)
		b[ifMIBType] = kind
		binary.LittleEndian.PutUint64(b[ifMIBRxBytes:], rx)
		binary.LittleEndian.PutUint64(b[ifMIBTxBytes:], tx)
		return b
	}
	var b []byte
	b = append(b, row("lo0", 0x18, 7, 7)...)
	b = append(b, row("en0", ifTypeEther, 5<<32, 6<<32)...)
	b = append(b, row("utun0", 0x01, 7, 7)...)
	b = append(b, row("bridge100", 0xd1, 7, 7)...)
	b = append(b, row("vmenet0", ifTypeEther, 7, 7)...)
	b = append(b, row("pdp_ip0", ifTypeCellular, 1, 2)...)
	if rx, tx, ok := sumInterfaces(b); !ok || rx != 5<<32+1 || tx != 6<<32+2 {
		t.Errorf("sum = %d, %d, %v", rx, tx, ok)
	}
	for _, bad := range [][]byte{nil, b[:len(b)-1]} {
		if _, _, ok := sumInterfaces(bad); ok {
			t.Errorf("accepted %d bytes", len(bad))
		}
	}
}

func TestTaskDarwinConversions(t *testing.T) {
	for _, tt := range []struct {
		user, system, hz uint64
		want             time.Duration
		ok               bool
	}{
		{24_000_000, 12_000_000, 24_000_000, 1500 * time.Millisecond, true},
		{1_000_000_000, 0, 1_000_000_000, time.Second, true},
		{24_000_000 * 86400 * 365, 0, 24_000_000, 365 * 24 * time.Hour, true},
		{1, 1, 0, 0, false},
		{math.MaxUint64, 0, 1, 0, false},
	} {
		if got, ok := ticksToDuration(tt.user, tt.system, tt.hz); got != tt.want || ok != tt.ok {
			t.Errorf("ticksToDuration(%d, %d, %d) = %v, %v", tt.user, tt.system, tt.hz, got, ok)
		}
	}
	if got := startMicros(12, 34); got != 12_000_034 {
		t.Errorf("startMicros = %d", got)
	}
	if got := startMicros(0, 34); got != 0 {
		t.Errorf("unknown start = %d", got)
	}
	if got := processName([]byte("caf\xc3\x00")); got != "caf" {
		t.Errorf("cut rune: %q", got)
	}
}

func TestTaskDarwinClose(t *testing.T) {
	s := newDarwinTestSource(t)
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
	r := s.host(time.Unix(1000, 0))
	if r.aggregate.Status == wsostelemetry.StatusOK || r.cores != nil || r.swapOK || r.networkOK || r.uptimeOK || r.threadsOK || r.handlesOK {
		t.Errorf("host after Close: %+v", r)
	}
	if s.fds != nil {
		t.Error("Close kept the descriptor buffer")
	}
}

//go:cgo_import_dynamic tasks_test_mach_port_get_refs mach_port_get_refs "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic tasks_test_mach_port_space_basic_info mach_port_space_basic_info "/usr/lib/libSystem.B.dylib"

// The address of each variable is the address of the imported function, so the
// leak probes need no trampolines in the shipped assembly.
//
//go:linkname machPortGetRefs tasks_test_mach_port_get_refs
//go:linkname machPortSpaceBasicInfo tasks_test_mach_port_space_basic_info
var machPortGetRefs, machPortSpaceBasicInfo byte

type darwinResources struct {
	fds, hostRefs, ports int
	virtual              uint64
}

func measureDarwinResources(t *testing.T, s *darwinSource) darwinResources {
	t.Helper()
	var r darwinResources
	var ok bool
	if r.fds, ok = s.fdCount(os.Getpid()); !ok {
		t.Fatal("descriptor count unavailable")
	}
	// A leaked mach_host_self right raises this count, not the name count.
	host, _, _ := nativeCall(taskMachHostSelf, 0, 0, 0, 0, 0, 0)
	defer nativeCall(taskMachPortDeallocate, uintptr(taskSelfPort()), host, 0, 0, 0, 0)
	var refs uint32
	if code, _, _ := nativeCall(uintptr(unsafe.Pointer(&machPortGetRefs)), uintptr(taskSelfPort()), host, 0, uintptr(unsafe.Pointer(&refs)), 0, 0); int32(code) != 0 {
		t.Fatalf("mach_port_get_refs: %d", int32(code))
	}
	r.hostRefs = int(refs)
	var space struct{ genMask, tableSize, tableNext, inUse, _, _ uint32 }
	if code, _, _ := nativeCall(uintptr(unsafe.Pointer(&machPortSpaceBasicInfo)), uintptr(taskSelfPort()), uintptr(unsafe.Pointer(&space)), 0, 0, 0, 0); int32(code) != 0 {
		t.Fatalf("mach_port_space_basic_info: %d", int32(code))
	}
	r.ports = int(space.inUse)
	if !s.pidInfo(os.Getpid(), procPIDTaskInfo, unsafe.Pointer(&s.task), unsafe.Sizeof(s.task)) {
		t.Fatal("task info unavailable")
	}
	r.virtual = s.task.virtualSize
	return r
}

func TestTaskDarwinNoLeaks(t *testing.T) {
	t.Setenv("PATH", "")
	s := newDarwinTestSource(t)
	pass := func(i int) {
		if r := s.host(time.Unix(int64(i), 0)); len(r.cores) == 0 {
			t.Fatal("cores unavailable")
		}
		if _, err := s.processes(); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 50; i++ {
		pass(i)
	}
	before := measureDarwinResources(t, s)
	const passes = 1000
	for i := 0; i < passes; i++ {
		pass(50 + i)
	}
	after := measureDarwinResources(t, s)
	t.Logf("before %+v, after %+v", before, after)
	if after.fds != before.fds || after.hostRefs != before.hostRefs {
		t.Errorf("leaked descriptors or host port references: before %+v, after %+v", before, after)
	}
	// Runtime threads own a few ports and stacks, so leave room for them while
	// staying well below one port or one native 16 KiB page per pass.
	if after.ports > before.ports+passes/10 {
		t.Errorf("port names grew from %d to %d", before.ports, after.ports)
	}
	const slack = 8 << 20
	if after.virtual > before.virtual+slack {
		t.Errorf("address space grew by %d bytes", after.virtual-before.virtual)
	}
	// Rosetta maps 4 KiB pages, so 1000 leaked core arrays would fit in the
	// slack above. Repeat only that call until a leak is 40 MiB or more.
	for i := 0; i < 10*passes; i++ {
		if len(s.readCores()) == 0 {
			t.Fatal("cores unavailable")
		}
	}
	if cores := measureDarwinResources(t, s); cores.virtual > after.virtual+slack || cores.hostRefs != after.hostRefs {
		t.Errorf("core reads leaked: before %+v, after %+v", after, cores)
	}
}
