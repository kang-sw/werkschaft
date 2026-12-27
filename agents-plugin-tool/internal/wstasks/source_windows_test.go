package wstasks

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These fail to compile when an offset of the portable parsers differs from the
// x/sys layout, so a cross-compile checks both architectures.
var (
	_ [winIfRowSize]byte   = [unsafe.Sizeof(windows.MibIfRow2{})]byte{}
	_ [winIfType]byte      = [unsafe.Offsetof(windows.MibIfRow2{}.Type)]byte{}
	_ [winIfFlags]byte     = [unsafe.Offsetof(windows.MibIfRow2{}.InterfaceAndOperStatusFlags)]byte{}
	_ [winIfInOctets]byte  = [unsafe.Offsetof(windows.MibIfRow2{}.InOctets)]byte{}
	_ [winIfOutOctets]byte = [unsafe.Offsetof(windows.MibIfRow2{}.OutOctets)]byte{}
	_ [72]byte             = [unsafe.Sizeof(winMemoryCounters{})]byte{}
	_ [16]byte             = [unsafe.Offsetof(winMemoryCounters{}.workingSetSize)]byte{}
	_ [32]byte             = [unsafe.Sizeof(winPagefileInfo{})]byte{}
	_ [16]byte             = [unsafe.Offsetof(winPagefileInfo{}.totalInUse)]byte{}
)

func newWindowsTestSource(t *testing.T) *windowsSource {
	t.Helper()
	s := newSource().(*windowsSource)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func findWindowsProcess(t *testing.T, s source, pid int) (processReading, bool) {
	t.Helper()
	ps, err := s.processes()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.pid == pid {
			return p, true
		}
	}
	return processReading{}, false
}

func windowsStart(t *testing.T, pid int) uint64 {
	t.Helper()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	return uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime)
}

// hasWindowsNetwork looks for an Ethernet or WLAN adapter through a different
// API than the source uses.
func hasWindowsNetwork(t *testing.T) bool {
	t.Helper()
	for size := uint32(16 << 10); ; {
		buf := make([]uint64, (size+7)/8)
		size = uint32(len(buf) * 8)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, 0, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue // size now holds the required length
		}
		if err == windows.ERROR_NO_DATA {
			return false
		}
		if err != nil {
			t.Fatal(err)
		}
		for a := first; a != nil; a = a.Next {
			if a.IfType == winIfEthernet || a.IfType == winIfWLAN {
				return true
			}
		}
		return false
	}
}

func TestTaskWinHost(t *testing.T) {
	t.Setenv("PATH", "")
	s := newWindowsTestSource(t)
	first := s.host(time.Unix(1000, 0))
	if first.aggregate.DiskUnavailableReason != wsostelemetry.DiskWarmingUp {
		t.Errorf("first disk reading: %+v", first.aggregate)
	}
	r := s.host(time.Unix(1002, 0))
	if r.aggregate.Status != wsostelemetry.StatusOK || r.aggregate.MemTotalBytes == 0 {
		t.Errorf("aggregate: %+v", r.aggregate)
	}
	if want := int(windows.GetActiveProcessorCount(windows.ALL_PROCESSOR_GROUPS)); len(r.cores) != want {
		t.Errorf("cores = %d, want %d", len(r.cores), want)
	}
	for i, c := range r.cores {
		if c.total == 0 || c.busy > c.total {
			t.Errorf("core %d: %+v", i, c)
		}
	}
	if !r.swapOK || r.swapUsed > r.swapTotal {
		t.Errorf("swap: ok=%v used=%d total=%d", r.swapOK, r.swapUsed, r.swapTotal)
	}
	// GetIfTable2 also lists interfaces without IP, so only this direction holds.
	if !r.networkOK && hasWindowsNetwork(t) {
		t.Error("network unavailable although an Ethernet or WLAN adapter exists")
	}
	if !r.uptimeOK || r.uptimeSeconds == 0 {
		t.Errorf("uptime: ok=%v %ds", r.uptimeOK, r.uptimeSeconds)
	}
	if !r.threadsOK || r.selfThreads < 1 || !r.handlesOK || r.selfHandles < 1 {
		t.Errorf("self: threads=%d/%v handles=%d/%v", r.selfThreads, r.threadsOK, r.selfHandles, r.handlesOK)
	}
}

func TestTaskWinSelf(t *testing.T) {
	t.Setenv("PATH", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := findWindowsProcess(t, newWindowsTestSource(t), os.Getpid())
	if !ok {
		t.Fatal("own process missing")
	}
	if p.ppid != os.Getppid() || p.start != windowsStart(t, os.Getpid()) || !strings.EqualFold(p.name, filepath.Base(exe)) || p.sid != 0 || p.state != "" {
		t.Errorf("identity: %+v, want ppid=%d name=%s", p, os.Getppid(), filepath.Base(exe))
	}
	if !p.cpuOK || !p.rssOK || p.rss == 0 || !p.ioOK || !p.handlesOK || p.handles == 0 {
		t.Errorf("metrics: %+v", p)
	}
}

// Rows that Windows does not let us open keep their identity, and refused
// metrics are not measured zeros.
func TestTaskWinRefused(t *testing.T) {
	ps, err := newWindowsTestSource(t).processes()
	if err != nil {
		t.Fatal(err)
	}
	idle := false
	for _, p := range ps {
		if p.start != 0 {
			continue
		}
		idle = idle || p.pid == 0
		if p.name == "" || p.cpuOK || p.rssOK || p.ioOK || p.handlesOK {
			t.Errorf("refused row: %+v", p)
		}
	}
	if !idle {
		t.Error("idle process missing")
	}
}

// CPU time only grows, so the reading must fall between two direct ones.
func TestTaskWinCPUUnits(t *testing.T) {
	s := newWindowsTestSource(t)
	used := func() time.Duration {
		var creation, exit, kernel, user syscall.Filetime
		h, err := syscall.GetCurrentProcess()
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
			t.Fatal(err)
		}
		ticks := int64(kernel.HighDateTime)<<32 + int64(kernel.LowDateTime) + int64(user.HighDateTime)<<32 + int64(user.LowDateTime)
		return time.Duration(ticks * 100)
	}
	x := 1.0
	for used() < 200*time.Millisecond {
		for i := 0; i < 1_000_000; i++ {
			x = math.Sqrt(x + float64(i))
		}
	}
	runtime.KeepAlive(x)
	before := used()
	p, ok := findWindowsProcess(t, s, os.Getpid())
	after := used()
	if !ok || !p.cpuOK || p.cpu < before || p.cpu > after {
		t.Fatalf("cpu = %v (ok=%v), want %v..%v", p.cpu, p.cpuOK, before, after)
	}
}

func TestTaskWinHandleCount(t *testing.T) {
	s := newWindowsTestSource(t)
	before, ok := s.handles(windows.CurrentProcess())
	if !ok {
		t.Fatal("own handles unavailable")
	}
	const opened = 500
	for i := 0; i < opened; i++ {
		h, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
	}
	// Runtime threads own a few handles and may start or end meanwhile.
	if got, ok := s.handles(windows.CurrentProcess()); !ok || got < before+opened-50 || got > before+opened+50 {
		t.Fatalf("handles = %d (ok=%v), want about %d", got, ok, before+opened)
	}
}

func toolhelpThreads(t *testing.T) int {
	t.Helper()
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if int(entry.ProcessID) == os.Getpid() {
			return int(entry.Threads)
		}
	}
	t.Fatalf("own process missing: %v", err)
	return 0
}

func TestTaskWinThreadCount(t *testing.T) {
	s := newWindowsTestSource(t)
	const locked = 16
	stop, stopped, started := make(chan struct{}), make(chan struct{}, locked), make(chan struct{}, locked)
	defer func() {
		close(stop)
		for i := 0; i < locked; i++ {
			wstestutil.WaitSignal(t, "locked thread stopped", stopped)
		}
	}()
	for i := 0; i < locked; i++ {
		go func() {
			runtime.LockOSThread()
			defer func() { stopped <- struct{}{} }()
			defer runtime.UnlockOSThread()
			started <- struct{}{}
			<-stop
		}()
	}
	for i := 0; i < locked; i++ {
		wstestutil.WaitSignal(t, "locked thread started", started)
	}
	wstestutil.Wait(t, "thread walk agrees with Toolhelp", func() (bool, string) {
		got, ok := s.threads()
		want := toolhelpThreads(t)
		return ok && got == want && got >= locked, fmt.Sprintf("walk=%d ok=%v toolhelp=%d", got, ok, want)
	})
}

// TestTaskWinHelper is the child of TestTaskWinChild.
func TestTaskWinHelper(t *testing.T) {
	if os.Getenv("WS_TASK_WIN_HELPER") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
}

func TestTaskWinChild(t *testing.T) {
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
	child, err := os.StartProcess(exe, []string{exe, "-test.run=^TestTaskWinHelper$"}, &os.ProcAttr{
		Env:   append(os.Environ(), "WS_TASK_WIN_HELPER=1"),
		Files: []*os.File{r, nil, nil},
	})
	if err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = child.Kill()
			_, _ = child.Wait()
		}
	}()
	s := newWindowsTestSource(t)
	start := windowsStart(t, child.Pid)
	// A child from the same clock tick as the snapshot has no start time yet.
	wstestutil.Wait(t, "child has an identity", func() (bool, string) {
		p, ok := findWindowsProcess(t, s, child.Pid)
		return ok && p.ppid == os.Getpid() && p.start == start && p.cpuOK && p.rssOK && p.ioOK && p.handlesOK, fmt.Sprintf("%+v", p)
	})
	if err := child.Kill(); err != nil {
		t.Fatal(err)
	}
	if _, err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	waited = true
	wstestutil.Wait(t, "ended child leaves the list", func() (bool, string) {
		p, ok := findWindowsProcess(t, s, child.Pid)
		return !ok || p.start != start, fmt.Sprintf("%+v", p)
	})
}

func TestTaskWinClose(t *testing.T) {
	s := newWindowsTestSource(t)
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
	// DiskOpenFailed on a closed sampler means that its PDH query is gone.
	r := s.host(time.Unix(1002, 0))
	if r.aggregate.Status == wsostelemetry.StatusOK || r.aggregate.DiskUnavailableReason != wsostelemetry.DiskOpenFailed ||
		r.cores != nil || r.swapOK || r.networkOK || r.uptimeOK || r.threadsOK || r.handlesOK {
		t.Errorf("host after Close: %+v", r)
	}
}

// A missing export makes its metric unavailable and must not panic.
func TestTaskWinMissingExports(t *testing.T) {
	for _, p := range []**windows.LazyProc{
		&taskGetActiveProcessorGroupCount, &taskGetProcessHandleCount, &taskGetProcessIOCounters,
		&taskGetProcessMemoryInfo, &taskEnumPageFiles, &taskNtQuerySystemInformationEx,
		&taskNtGetNextThread, &taskGetIfTable2, &taskFreeMibTable,
	} {
		if err := (*p).Find(); err != nil {
			t.Errorf("this Windows version lacks an export: %v", err)
		}
		original := *p
		defer func() { *p = original }()
		*p = taskKernel.NewProc("WSTaskMissingExport")
	}
	s := newWindowsTestSource(t)
	r := s.host(time.Unix(1000, 0))
	if r.cores != nil || r.swapOK || r.networkOK || r.threadsOK || r.handlesOK || !r.uptimeOK {
		t.Errorf("host: %+v", r)
	}
	p, ok := findWindowsProcess(t, s, os.Getpid())
	if !ok || p.start == 0 || !p.cpuOK || p.rssOK || p.ioOK || p.handlesOK {
		t.Errorf("process: %+v (found=%v)", p, ok)
	}
}

type windowsResources struct {
	handles int
	private uint64 // committed private bytes
}

func measureWindowsResources(t *testing.T, s *windowsSource) windowsResources {
	t.Helper()
	runtime.GC()
	n, ok := s.handles(windows.CurrentProcess())
	if !ok {
		t.Fatal("handle count unavailable")
	}
	m := winMemoryCounters{cb: uint32(unsafe.Sizeof(winMemoryCounters{}))}
	if ok, _, err := taskGetProcessMemoryInfo.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&m)), uintptr(m.cb)); ok == 0 {
		t.Fatal(err)
	}
	return windowsResources{handles: n, private: uint64(m.pagefileUsage)}
}

func TestTaskWinNoLeaks(t *testing.T) {
	t.Setenv("PATH", "")
	s := newWindowsTestSource(t)
	pass := func(i int) {
		if r := s.host(time.Unix(int64(i), 0)); len(r.cores) == 0 || !r.threadsOK {
			t.Fatalf("host reading: %+v", r)
		}
		if _, err := s.processes(); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 50; i++ {
		pass(i)
	}
	before := measureWindowsResources(t, s)
	const passes = 1000
	for i := 0; i < passes; i++ {
		pass(50 + i)
	}
	after := measureWindowsResources(t, s)
	t.Logf("before %+v, after %+v", before, after)
	// Runtime threads and the PDH query own a few handles, so leave room for them
	// while staying well below one handle per pass.
	if after.handles > before.handles+passes/10 {
		t.Errorf("handles grew from %d to %d", before.handles, after.handles)
	}
	// An interface table that is not freed costs at least one 1352-byte row, and
	// 20 MiB over these calls even with only four interfaces.
	for i := 0; i < 4*passes; i++ {
		s.readNetwork()
	}
	network := measureWindowsResources(t, s)
	t.Logf("after network reads %+v", network)
	if network.private > after.private+8<<20 {
		t.Errorf("interface tables leaked: private bytes grew from %d to %d", after.private, network.private)
	}
}
