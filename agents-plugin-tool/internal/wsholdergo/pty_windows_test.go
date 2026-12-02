package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"unsafe"
)

type blockedPTYInput struct {
	io.WriteCloser
	entered chan struct{}
	once    sync.Once
}

func (w *blockedPTYInput) Write(data []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	return w.WriteCloser.Write(data)
}

type blockedPTYProcess struct {
	*fakeProcess
	input *blockedPTYInput
}

func (p *blockedPTYProcess) Stdin() io.WriteCloser { return p.input }
func (p *blockedPTYProcess) Resize(int, int) error { return nil }

func TestPTYWindowsInterruptSerializesWithBlockedInput(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	p := &blockedPTYProcess{newProcess(), &blockedPTYInput{WriteCloser: writer, entered: make(chan struct{})}}
	s := testService(t, Options{Endpoint: ptyEndpoint(), Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	c := testClient(t, s)
	log := collect(t, c)
	v := ptySpawn(t, c, "terminal", "unused")
	if _, err := c.Stdin(testContext(t), v.ChildID, v.AttachmentEpoch, []byte("data"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "input writer entered blocking write", p.input.entered)
	if err := c.Signal(testContext(t), v.ChildID, v.AttachmentEpoch, "INT"); err != nil {
		t.Fatal(err)
	}
	if err := c.Resize(testContext(t), v.ChildID, v.AttachmentEpoch, 24, 80); err != nil {
		t.Fatal(err)
	}
	// Neither INT acceptance nor resize waits for the stalled input writer.
	data := make([]byte, 5)
	if _, err := io.ReadFull(reader, data); err != nil || string(data) != "data\x03" {
		t.Fatalf("input=%q error=%v", data, err)
	}
	if err := c.Signal(testContext(t), v.ChildID, v.AttachmentEpoch, "KILL"); err != nil {
		t.Fatal(err)
	}
	log.waitExit(t, v.ChildID)
}

func ptyChildSize() (int, int, error) {
	var v windows.ConsoleScreenBufferInfo
	err := windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &v)
	return int(v.Window.Bottom - v.Window.Top + 1), int(v.Window.Right - v.Window.Left + 1), err
}
func ptyIgnoreHangup() {}

func ptyFixtureEnvironment() []string {
	// Winsock provider initialization needs SystemRoot. Unlike os/exec, the
	// production raw CreateProcess path uses exactly the supplied environment.
	return []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT")}
}

func TestPTYWindowsStockConsoleInterrupt(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(func() { cleanupPTY(t, root) })
	c, err := EnsureHolder(integrationContext(t), EnsureOptions{Kind: "pty", CacheDir: root, Executable: holderBinary(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	log := collect(t, c)
	id, err := c.Reserve(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	spec := ptySpec(t, id, "terminal", "unused")
	// An untouched Windows executable proves inheritance independently of the
	// Go signal fixture. Continuous loopback ping exits on its default Ctrl+C.
	spec.Argv = []string{os.Getenv("SYSTEMROOT") + "/System32/PING.EXE", "-t", "127.0.0.1"}
	v, err := c.Spawn(testContext(t), spec)
	if err != nil {
		t.Fatal(err)
	}
	waitPTYText(t, log, id, "127.0.0.1")
	if err = c.Signal(testContext(t), id, v.AttachmentEpoch, "INT"); err != nil {
		t.Fatal(err)
	}
	log.waitExit(t, id)
	status, err := c.Status(testContext(t), id)
	if err != nil || status.Exit == nil || uint32(status.Exit.Code) != 0xC000013A || status.Exit.Reason != "" {
		t.Fatalf("stock console Ctrl+C exit=%+v error=%v", status.Exit, err)
	}
}

// Console line input consumes Enter as CR. Keep transport bytes unchanged.
func ptyLine(line string) []byte { return []byte(line + "\r") }

func reapPTYDescendant(t *testing.T, pid int) func() {
	t.Helper()
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(handle) })
	return func() {
		wstestutil.Wait(t, "ConPTY descendant terminated", func() (bool, string) {
			status, err := windows.WaitForSingleObject(handle, 0)
			return err == nil && status == windows.WAIT_OBJECT_0, fmt.Sprintf("pid=%d wait=%d error=%v", pid, status, err)
		})
	}
}

func ptyChildSpecial(mode string) bool {
	if mode != "inherit-check" {
		return false
	}
	handle, _ := strconv.ParseUint(os.Getenv("PTY_SENTINEL"), 10, 64)
	_ = windows.SetEvent(windows.Handle(handle))
	fmt.Fprint(os.Stdout, "inherit-checked")
	return true
}

type checkedPTYCleanup struct {
	*windowsProcess
	handles []windows.Handle
	checked chan error
}

func (p *checkedPTYCleanup) Close() error {
	if err := p.windowsProcess.Close(); err != nil {
		return err
	}
	// Total process handles include persistent Go runtime thread/timer handles.
	// Check the actual handles this lifecycle owned before another cycle starts.
	var check error
	for _, h := range p.handles {
		var flags uint32
		ok, _, err := serviceKernel.NewProc("GetHandleInformation").Call(uintptr(h), uintptr(unsafe.Pointer(&flags)))
		if ok != 0 || !errors.Is(err, windows.ERROR_INVALID_HANDLE) {
			check = fmt.Errorf("PTY handle %d retained after cleanup: %v", h, err)
		}
	}
	p.mu.Lock()
	if !p.closed || p.console != 0 || p.pi.Process != 0 || p.pi.Thread != 0 || p.job != 0 || p.port != 0 {
		check = fmt.Errorf("PTY native ownership retained after cleanup")
	}
	p.mu.Unlock()
	for _, f := range []*os.File{p.in, p.out} {
		if _, err := f.Stat(); !errors.Is(err, os.ErrClosed) && !errors.Is(err, windows.ERROR_INVALID_HANDLE) {
			check = fmt.Errorf("PTY pipe retained after cleanup: %v", err)
		}
	}
	p.checked <- check
	return nil
}

func TestPTYWindowsNoInheritedHandlesAndCleanup(t *testing.T) {
	checked := make(chan error, 1)
	s := testService(t, Options{Endpoint: ptyEndpoint(), Starter: StartFunc(func(ctx context.Context, spec SpawnSpec) (Process, error) {
		proc, err := (nativeStarter{}).Start(ctx, spec)
		if err != nil {
			return nil, err
		}
		p := proc.(*windowsProcess)
		return &checkedPTYCleanup{p, []windows.Handle{p.pi.Process, p.job, p.port, windows.Handle(p.in.Fd()), windows.Handle(p.out.Fd())}, checked}, nil
	})})
	c := testClient(t, s)
	log := collect(t, c)
	ctx := nativeContext(t)
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), InheritHandle: 1}
	sentinel, err := windows.CreateEvent(&sa, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(sentinel)
	run := func() {
		id, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		spec := ptySpec(t, id, "terminal", "inherit-check")
		spec.Env = append(spec.Env, fmt.Sprintf("PTY_SENTINEL=%d", sentinel))
		if _, err = c.Spawn(ctx, spec); err != nil {
			t.Fatal(err)
		}
		events := log.waitExit(t, id)
		select {
		case err := <-checked:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if !strings.Contains(ptyText(events), "inherit-checked") {
			t.Fatalf("child=%q", ptyText(events))
		}
		if status, err := windows.WaitForSingleObject(sentinel, 0); err != nil || status != uint32(windows.WAIT_TIMEOUT) {
			t.Fatalf("inherited sentinel: status=%d error=%v", status, err)
		}
	}
	run() // Prime runtime/console paths before recording diagnostic totals.
	handles := func() uint32 {
		var n uint32
		ok, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount").Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&n)))
		if ok == 0 {
			t.Fatal(err)
		}
		return n
	}
	before := handles()
	for i := 0; i < 12; i++ {
		run()
	}
	t.Logf("13 lifecycles: every owned process/Job/port/pipe handle closed; total process handles before=%d after=%d (includes Go runtime)", before, handles())
}

func TestPTYWindowsServiceBreakawaySafety(t *testing.T) {
	if mode := os.Getenv("PTY_JOB_HELPER"); mode != "" {
		var contained int32
		ok, _, queryErr := serviceKernel.NewProc("IsProcessInJob").Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&contained)))
		if ok == 0 {
			t.Fatal(queryErr)
		}
		t.Logf("helper pid=%d pre-fixture Job membership=%t", os.Getpid(), contained != 0)
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(job)
		limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		if mode == "allow" {
			limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
		}
		if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
			t.Fatal(err)
		}
		if err = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
			t.Fatal(err)
		}
		root := os.Getenv("PTY_JOB_ROOT")
		t.Cleanup(func() { cleanupPTY(t, root) })
		c, err := EnsureHolder(integrationContext(t), EnsureOptions{Kind: "pty", CacheDir: root, Executable: holderBinary(t)})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		log := collect(t, c)
		records, err := Discover(integrationContext(t), DiscoveryOptions{Kind: "pty", CacheDir: root})
		if err != nil || len(records) != 1 {
			t.Fatalf("records=%+v %v", records, err)
		}
		service, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(records[0].Record.PID))
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(service)
		membership := func(job windows.Handle) bool {
			var owned int32
			ok, _, err := serviceKernel.NewProc("IsProcessInJob").Call(uintptr(service), uintptr(job), uintptr(unsafe.Pointer(&owned)))
			if ok == 0 {
				t.Fatal(err)
			}
			return owned != 0
		}
		own, global := membership(job), membership(0)
		safe := records[0].Record.IsRestartSafe()
		if own != (mode == "deny") || safe != !global {
			t.Fatalf("breakaway %s: ownJob=%t globalJob=%t restart_safe=%t", mode, own, global, safe)
		}
		v := ptySpawn(t, c, "terminal", "interactive")
		waitPTYText(t, log, v.ChildID, "prompt>")
		if err = c.Stop(nativeContext(t), v.ChildID, v.AttachmentEpoch); err != nil {
			t.Fatal(err)
		}
		log.waitExit(t, v.ChildID)
		t.Logf("native %s breakaway: ownJob=%t globalJob=%t restart_safe=%t, ConPTY child stopped", mode, own, global, safe)
		if mode == "allow" {
			t.Run("globally-uncontained", func(t *testing.T) {
				// Nested Jobs permit escape from our own permissive Job while
				// a nonpermitting ancestor still owns the service (MS nested-jobs).
				if global {
					t.Skip("ownJob escape proven; ancestor Job retains service, restart_safe=false verified")
				}
				if !safe {
					t.Fatal("globally uncontained service must be restart_safe=true")
				}
			})
		}
		return
	}
	identity := holderBinary(t)
	exe, _ := os.Executable()
	for _, mode := range []string{"allow", "deny"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			t.Cleanup(func() { cleanupPTY(t, root) })
			cmd := exec.CommandContext(integrationContext(t), exe, "-test.v", "-test.run=^TestPTYWindowsServiceBreakawaySafety$")
			cmd.Env = append(os.Environ(), "PTY_JOB_HELPER="+mode, "PTY_JOB_ROOT="+root, "WS_HOLDER_TEST_BINARY="+identity.Path)
			if mode == "allow" {
				// Remove any launcher Job before testing our own permissive Job.
				// Nested BREAKAWAY_OK cannot override an outer Job's denial.
				cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB}
			}
			out, err := cmd.CombinedOutput()
			if mode == "allow" && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				t.Skip("launcher Job denies breakaway; native allow path requires an uncontained launcher")
			}
			if err != nil {
				t.Fatalf("native Job %s: %v\n%s", mode, err, out)
			}
			t.Logf("%s", out)
		})
	}
}
