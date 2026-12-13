//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"golang.org/x/sys/windows"
)

func daemonServeTestDetach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP, HideWindow: true}
}

func TestDaemonServeWindowsJobProbe(t *testing.T) {
	member, err := daemonCurrentProcessInJob()
	if err != nil {
		t.Fatal(err)
	}
	if got := daemonServeLifetimeAllowed("windows", false, daemonCurrentProcessInJob); got == member {
		t.Fatalf("membership=%v allowed=%v", member, got)
	}
	if !daemonServeLifetimeAllowed("windows", true, daemonCurrentProcessInJob) {
		t.Fatal("explicit job lifetime refused")
	}
}

// Desktop input gates Ensure so Job assignment is proven before the probe.
func TestDaemonServeWindowsContainment(t *testing.T) {
	bin := buildDashboardTestBin(t, "0.55.6")
	for _, mode := range []string{"none", "breakaway", "denied"} {
		t.Run(mode, func(t *testing.T) {
			env, dir := dashboardTestEnv(t)
			env = slices.DeleteFunc(env, func(s string) bool { return strings.HasPrefix(s, "WS_MCP_DAEMON_JOB_LIFETIME=") })
			env = append(env, daemonStartServeEnvironment+"=1", "WS_MCP_DAEMON_JOB_LIFETIME=0", "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
			image := daemonServeTestImage(t, bin, dir)
			cmd := exec.Command(image, "daemon-start", "--desktop-start", "--require-independent-lifetime")
			cmd.Env = env
			daemonServeTestDetach(cmd)
			if mode == "none" {
				cmd.SysProcAttr.CreationFlags |= windows.CREATE_BREAKAWAY_FROM_JOB
			}
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				if mode == "none" && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
					// Injected job-probe tests cover in-process selection; this native
					// fixture additionally needs permission to leave the runner Job.
					t.Skip("runner job denies breakaway; in-process selection covered by injected job-probe tests")
				}
				t.Fatal(err)
			}
			t.Cleanup(func() { cmd.Process.Kill(); input.Close(); output.Close() })
			h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(cmd.Process.Pid))
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(h)
			var job windows.Handle
			if mode != "none" {
				job, err = windows.CreateJobObject(nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer windows.CloseHandle(job)
				limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
				limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
				if mode == "breakaway" {
					limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
				}
				if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
					t.Fatal(err)
				}
				if err := windows.AssignProcessToJobObject(job, h); err != nil {
					t.Fatal(err)
				}
			}
			var member int32
			r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob").Call(uintptr(h), 0, uintptr(unsafe.Pointer(&member)))
			if r != 0 && mode == "none" && member != 0 {
				// Nested runner Jobs (sshd or WMI session-0 hosts) can grant breakaway
				// from the immediate Job yet keep the child in an outer one; this native
				// fixture needs a starter outside every Job, which such a host cannot give.
				if inJob, probeErr := daemonCurrentProcessInJob(); probeErr == nil && inJob {
					t.Skip("runner Job chain retains breakaway children; in-process selection covered by injected job-probe tests")
				}
			}
			if r == 0 || (member != 0) != (mode != "none") {
				t.Fatalf("job membership=%v mode=%s error=%v", member, mode, err)
			}
			fmt.Fprint(input, "null")
			input.Close()
			if mode == "denied" {
				if err := waitExit(t, cmd, time.Minute); err == nil || !strings.Contains(stderr.String(), "WS_DAEMON_BREAKAWAY_DENIED=5") {
					t.Fatalf("denied err=%v stderr=%s", err, stderr.String())
				}
				return
			}
			result := readDaemonServeResult(t, output, "")
			if result.Outcome != wsdashboard.OutcomeStarted || (result.PID == cmd.Process.Pid) != (mode == "none") {
				t.Fatalf("mode=%s starter=%d outcome=%+v", mode, cmd.Process.Pid, result)
			}
			if mode == "none" {
				snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer windows.CloseHandle(snapshot)
				entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
				found := false
				for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
					if int(entry.ProcessID) == result.PID {
						found = true
					}
					if int(entry.ParentProcessID) == result.PID && strings.HasPrefix(strings.ToLower(windows.UTF16ToString(entry.ExeFile[:])), "ws-mcp") {
						t.Fatalf("unexpected ws child pid=%d", entry.ProcessID)
					}
				}
				if !found {
					t.Fatal("Toolhelp census missed daemon")
				}
			} else {
				if err := waitExit(t, cmd, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			ep, err := wsdashboard.ReadEndpoint(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{}); err != nil {
				t.Fatal(err)
			}
			waitDaemonServeEndpointRemoval(t, dir)
			if mode == "none" {
				if err := waitExit(t, cmd, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
