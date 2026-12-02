package wsholdergo

import (
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func ptyChildSize() (int, int, error) {
	var v windows.ConsoleScreenBufferInfo
	err := windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &v)
	return int(v.Window.Bottom - v.Window.Top + 1), int(v.Window.Right - v.Window.Left + 1), err
}
func ptyIgnoreHangup() {}

// Console line input consumes Enter as CR. Keep transport bytes unchanged.
func ptyLine(line string) []byte { return []byte(line + "\r") }
func ptyEnableInterrupt(t *testing.T) {
	t.Helper()
	// CREATE_NEW_PROCESS_GROUP on an ancestor can leave Ctrl+C ignored.
	// Console applications that handle it must explicitly enable it.
	ok, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler").Call(0, 0)
	if ok == 0 {
		t.Fatal(err)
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
func TestPTYWindowsNoInheritedHandlesAndCleanup(t *testing.T) {
	s := testService(t, Options{Endpoint: ptyEndpoint()})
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
		if !strings.Contains(ptyText(events), "inherit-checked") {
			t.Fatalf("child=%q", ptyText(events))
		}
		if status, err := windows.WaitForSingleObject(sentinel, 0); err != nil || status != uint32(windows.WAIT_TIMEOUT) {
			t.Fatalf("inherited sentinel: status=%d error=%v", status, err)
		}
	}
	run() // Prime runtime/console paths before measuring retained handles.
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
	wstestutil.Wait(t, "ConPTY/Job/pipe handles released", func() (bool, string) {
		after := handles()
		return after <= before+2, fmt.Sprintf("before=%d after=%d", before, after)
	})
}

func TestPTYWindowsServiceBreakawaySafety(t *testing.T) {
	if mode := os.Getenv("PTY_JOB_HELPER"); mode != "" {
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
		if safe := records[0].Record.IsRestartSafe(); safe != (mode == "allow") {
			t.Fatalf("breakaway %s restart_safe=%t", mode, safe)
		}
		v := ptySpawn(t, c, "terminal", "interactive")
		waitPTYText(t, log, v.ChildID, "prompt>")
		if err = c.Stop(nativeContext(t), v.ChildID, v.AttachmentEpoch); err != nil {
			t.Fatal(err)
		}
		log.waitExit(t, v.ChildID)
		t.Logf("native %s breakaway: restart_safe=%t, ConPTY child stopped", mode, records[0].Record.IsRestartSafe())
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
