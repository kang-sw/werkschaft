//go:build windows

package wsharnessupdate

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

const (
	minJobProcessSlots = 8
	maxJobProcessSlots = 256
)

type jobProcessIDListHeader struct {
	Assigned uint32
	Listed   uint32
}

// queryJobProcessIDs grows an aligned JobObjectBasicProcessIdList buffer on
// ERROR_MORE_DATA until it holds the complete member list.
func queryJobProcessIDs() ([]uintptr, error) {
	headerBytes := int(unsafe.Sizeof(uint32(0)) * 2)
	pidBytes := int(unsafe.Sizeof(uintptr(0)))
	slots := minJobProcessSlots
	for {
		words := make([]uintptr, (headerBytes+slots*pidBytes+pidBytes-1)/pidBytes)
		size := uint32(headerBytes + slots*pidBytes)
		err := windows.QueryInformationJobObject(0, windows.JobObjectBasicProcessIdList,
			uintptr(unsafe.Pointer(&words[0])), size, nil)
		if err != nil {
			if errors.Is(err, windows.ERROR_MORE_DATA) && slots < maxJobProcessSlots {
				slots *= 2
				if slots > maxJobProcessSlots {
					slots = maxJobProcessSlots
				}
				continue
			}
			return nil, fmt.Errorf("query installer job members (slots %d): %w", slots, err)
		}
		header := (*jobProcessIDListHeader)(unsafe.Pointer(&words[0]))
		if header.Listed != header.Assigned || int(header.Assigned) > slots {
			return nil, fmt.Errorf("incomplete installer job member list: assigned %d, listed %d, slots %d",
				header.Assigned, header.Listed, slots)
		}
		listed := unsafe.Slice((*uintptr)(unsafe.Add(unsafe.Pointer(&words[0]), headerBytes)), int(header.Listed))
		pids := make([]uintptr, len(listed))
		copy(pids, listed)
		return pids, nil
	}
}

func snapshotProcessNames() (map[uint32]string, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("create process snapshot: %w", err)
	}
	defer windows.CloseHandle(snap)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, fmt.Errorf("first process entry: %w", err)
	}
	names := make(map[uint32]string)
	for {
		names[entry.ProcessID] = windows.UTF16ToString(entry.ExeFile[:])
		if err := windows.Process32Next(snap, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return names, nil
			}
			return nil, fmt.Errorf("next process entry: %w", err)
		}
	}
}

func formatJobMembers(pids []uintptr, names map[uint32]string) string {
	members := make([]string, len(pids))
	for i, pid := range pids {
		name, ok := names[uint32(pid)]
		if !ok {
			name = "<missing from snapshot>"
		}
		members[i] = fmt.Sprintf("%d(%s)", pid, name)
	}
	return "[" + strings.Join(members, ", ") + "]"
}

var installTestConsoleWindow = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")

// TestHarnessInstallWindowsHelper never runs a vendor. The same test executable
// acts as the suspended launcher root and its child in the real private job.
func TestHarnessInstallWindowsHelper(t *testing.T) {
	var args []string
	for i, arg := range os.Args {
		if arg == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	if len(args) == 0 {
		return
	}
	console, _, _ := installTestConsoleWindow.Call()
	if args[0] == "child" && len(args) == 2 {
		root, err := strconv.Atoi(args[1])
		if err != nil {
			os.Exit(20)
		}
		// Query the child's innermost job, not merely any ancestor host job.
		// Require root and this child in the kill-on-close job, plus at most
		// two hidden conhost.exe instances created by CREATE_NO_WINDOW (one
		// each for root and child).
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		if err := windows.QueryInformationJobObject(0, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)), nil); err != nil {
			fmt.Fprintf(os.Stderr, "helper child query job limits failed: %v\n", err)
			os.Exit(22)
		}
		flags := limits.BasicLimitInformation.LimitFlags
		if flags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE == 0 {
			fmt.Fprintf(os.Stderr, "helper child job lacks kill-on-close: flags=%#x\n", flags)
			os.Exit(22)
		}
		pids, err := queryJobProcessIDs()
		if err != nil {
			fmt.Fprintf(os.Stderr, "helper child %v flags=%#x\n", err, flags)
			os.Exit(21)
		}
		names, err := snapshotProcessNames()
		if err != nil {
			fmt.Fprintf(os.Stderr, "helper child job members %s flags=%#x: %v\n", formatJobMembers(pids, nil), flags, err)
			os.Exit(21)
		}
		members := formatJobMembers(pids, names)
		rootPID := uintptr(root)
		childPID := uintptr(os.Getpid())
		var rootMember, childMember bool
		var extras []uintptr
		for _, pid := range pids {
			if _, ok := names[uint32(pid)]; !ok {
				fmt.Fprintf(os.Stderr, "helper child job members %s flags=%#x: PID %d missing from process snapshot\n", members, flags, pid)
				os.Exit(21)
			}
			switch pid {
			case rootPID:
				rootMember = true
			case childPID:
				childMember = true
			default:
				extras = append(extras, pid)
			}
		}
		if !rootMember || !childMember || len(extras) > 2 {
			fmt.Fprintf(os.Stderr, "helper child job members %s flags=%#x, want root %d, child %d, and at most two conhost.exe\n",
				members, flags, rootPID, childPID)
			os.Exit(21)
		}
		for _, extra := range extras {
			extraName := names[uint32(extra)]
			if !strings.EqualFold(filepath.Base(extraName), "conhost.exe") {
				fmt.Fprintf(os.Stderr, "helper child job members %s flags=%#x: unexpected extra PID %d (%q), want only conhost.exe\n",
					members, flags, extra, extraName)
				os.Exit(21)
			}
		}
		fmt.Printf("child %d %d\n", os.Getpid(), console)
		installWindowsHold()
		os.Exit(23)
	}
	if args[0] != "root" || len(args) != 2 {
		os.Exit(24)
	}
	eventName, err := windows.UTF16PtrFromString(args[1])
	if err != nil {
		os.Exit(25)
	}
	event, err := windows.OpenEvent(windows.SYNCHRONIZE, false, eventName)
	if err != nil {
		os.Exit(26)
	}
	defer windows.CloseHandle(event)
	self, err := os.Executable()
	if err != nil {
		os.Exit(27)
	}
	child := exec.Command(self, "-test.run=^TestHarnessInstallWindowsHelper$", "--", "child", strconv.Itoa(os.Getpid()))
	child.Env = os.Environ()
	child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	var childStderr bytes.Buffer
	child.Stderr = &childStderr
	pipe, err := child.StdoutPipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper root stdout pipe failed: %v\n", err)
		os.Exit(28)
	}
	if err := child.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "helper root child start failed: %v\n", err)
		os.Exit(28)
	}
	line, err := bufio.NewReader(pipe).ReadString('\n')
	if err != nil {
		var killErr error
		if !errors.Is(err, io.EOF) {
			killErr = child.Process.Kill()
		}
		waitErr := child.Wait()
		fmt.Fprintf(os.Stderr, "helper root child read failed: read_err=%v kill_err=%v wait_err=%v stderr=%q\n",
			err, killErr, waitErr, childStderr.String())
		os.Exit(29)
	}
	// The descendant owns only its private pipe, so root exit can be reaped
	// without relying on WaitDelay to close the installer's stdout/stderr.
	fmt.Printf("root %d %d\n%s", os.Getpid(), console, line)
	if status, err := windows.WaitForSingleObject(event, windows.INFINITE); err != nil || status != windows.WAIT_OBJECT_0 {
		os.Exit(30)
	}
	os.Exit(0)
}

func installWindowsHold() {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		os.Exit(31)
	}
	defer windows.CloseHandle(event)
	_, _ = windows.WaitForSingleObject(event, windows.INFINITE)
}

func TestHarnessInstallWindowsJobTree(t *testing.T) {
	for _, mode := range []string{"cancel", "parent-exit"} {
		t.Run(mode, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			eventName, err := windows.UTF16PtrFromString(fmt.Sprintf(`Local\harness-install-test-%d-%s`, os.Getpid(), strings.ReplaceAll(t.Name(), "/", "-")))
			if err != nil {
				t.Fatal(err)
			}
			event, err := windows.CreateEvent(nil, 1, 0, eventName)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = windows.CloseHandle(event) })
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			c := command{
				Path: self, Args: []string{self, "-test.run=^TestHarnessInstallWindowsHelper$", "--", "root", windows.UTF16PtrToString(eventName)},
				Dir: dir, Env: []string{"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + dir, "TMP=" + dir, "HOME=" + dir},
			}
			ready, done := make(chan struct{}), make(chan struct{})
			result := make(chan bool, 1)
			var handles []windows.Handle
			var observationErr error
			var log strings.Builder
			var code int
			var launchErr error
			out := &installerOutput{emit: func(line string) {
				log.WriteString(line)
				if !strings.HasPrefix(line, "root ") && !strings.HasPrefix(line, "child ") {
					return
				}
				var role string
				var pid uint32
				var console uintptr
				if n, err := fmt.Sscanf(line, "%s %d %d", &role, &pid, &console); err != nil || n != 3 || pid == 0 || console != 0 {
					observationErr = fmt.Errorf("invalid hidden helper report %q", line)
				} else {
					h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, pid)
					if err != nil {
						observationErr = err
					} else {
						handles = append(handles, h)
					}
				}
				if strings.HasPrefix(line, "child ") {
					close(ready)
				}
			}}
			go func() {
				defer close(done)
				code, launchErr = launchInstall(ctx, c, out)
				out.flush()
				result <- true
			}()
			t.Cleanup(func() {
				cancel()
				_ = windows.SetEvent(event)
				wstestutil.WaitSignal(t, "Windows installer cleanup", done)
				for _, h := range handles {
					_ = windows.TerminateProcess(h, 1)
					_ = windows.CloseHandle(h)
				}
			})
			// A helper that exits before publishing must fail promptly and report its
			// actual launch error instead of spending the whole positive wait budget.
			if _, early := wstestutil.WaitSignalOr(t, "private job child membership", ready, result); early {
				t.Fatalf("launcher exited before child barrier: code %d error %v output %q", code, launchErr, log.String())
			}
			if observationErr != nil || len(handles) != 2 {
				t.Fatalf("hidden job fixture: %v, handles %d, output %q", observationErr, len(handles), log.String())
			}
			if mode == "cancel" {
				cancel()
			} else if err := windows.SetEvent(event); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "Windows launcher completed", done)
			if mode == "parent-exit" && (code != 0 || launchErr != nil) {
				t.Errorf("parent exit = %d, %v", code, launchErr)
			}
			if mode == "cancel" && code == 0 && launchErr == nil {
				t.Error("cancelled blocked helper reported success")
			}
			for _, h := range handles {
				wstestutil.Wait(t, "job member terminated", func() (bool, string) {
					status, err := windows.WaitForSingleObject(h, 0)
					return err == nil && status == windows.WAIT_OBJECT_0, fmt.Sprintf("status=%d error=%v", status, err)
				})
			}
		})
	}
}

func TestHarnessInstallWindowsLauncherRefusal(t *testing.T) {
	for _, c := range []command{
		{Path: "powershell.exe", Args: []string{"powershell.exe"}, Dir: `C:\Windows`},
		{Path: `C:\fixture\tool.cmd`, Args: []string{`C:\fixture\tool.cmd`}, Dir: `C:\Windows`},
		{Path: `C:\fixture\tool.exe`, Dir: `C:\Windows`},
		{Path: `C:\fixture\tool.exe`, Args: []string{"other"}, Dir: `C:\Windows`},
		{Path: `C:\fixture\tool.exe`, Args: []string{`C:\fixture\tool.exe`}, Dir: "relative"},
	} {
		if code, err := launchInstall(context.Background(), c, io.Discard); code != -1 || !errors.Is(err, errNotAllowlisted) {
			t.Errorf("unsafe launch = %d, %v", code, err)
		}
	}
}
