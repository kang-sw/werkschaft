//go:build windows

package wsholdergo

import (
	"net"
	"os"
	"os/exec"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestOwnerAttachRetriesWinsockConnectionRefused(t *testing.T) {
	err := &net.OpError{Op: "dial", Err: &os.SyscallError{Syscall: "connectex", Err: windows.WSAECONNREFUSED}}
	if !retryOwnerAttach(err) {
		t.Fatalf("Winsock retirement dial must wait for owner: %v", err)
	}
}

// An actual containing Job exercises native ERROR_ACCESS_DENIED retry and
// the service's IsProcessInJob/FreeConsole bindings. Job membership stays in
// a separate helper so it never changes the rest of the package's process.
func TestWindowsServiceNativeJobOwnership(t *testing.T) {
	if os.Getenv("HOLDER_WINDOWS_JOB_HELPER") == "1" {
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(job)
		// No BREAKAWAY_OK or SILENT_BREAKAWAY_OK: the first native launch
		// must fail and the fresh-command fallback stays in this Job.
		limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
			t.Fatal(err)
		}
		if err = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
			t.Fatal(err)
		}
		if safe, err := PrepareServiceProcess(); err != nil || safe {
			t.Fatalf("containing Job preparation: restartSafe=%t err=%v", safe, err)
		}
		root := os.Getenv("HOLDER_WINDOWS_JOB_CACHE")
		t.Cleanup(func() { cleanupCore(t, root) })
		c, err := EnsureCoreHolder(integrationContext(t), EnsureOptions{CacheDir: root, Executable: holderBinary(t)})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		entries, err := Discover(integrationContext(t), DiscoveryOptions{CacheDir: root})
		if err != nil || len(entries) != 1 || !entries[0].Authenticated {
			t.Fatalf("native Job discovery: entries=%+v err=%v", entries, err)
		}
		if entries[0].Record.IsRestartSafe() {
			t.Fatal("native fallback escaped a Job without breakaway permission")
		}
		t.Log("native containing Job without BREAKAWAY_OK: fallback published restartSafe=false")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	identity := holderBinary(t)
	root := t.TempDir()
	// The parent also owns cleanup if the isolated helper fails or dies.
	t.Cleanup(func() { cleanupCore(t, root) })
	cmd := exec.CommandContext(integrationContext(t), exe, "-test.v", "-test.run=^TestWindowsServiceNativeJobOwnership$")
	cmd.Env = append(os.Environ(), "HOLDER_WINDOWS_JOB_HELPER=1", "HOLDER_WINDOWS_JOB_CACHE="+root, "WS_HOLDER_TEST_BINARY="+identity.Path)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("native Job helper: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}
