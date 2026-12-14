//go:build windows

package main

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"math/bits"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"golang.org/x/sys/windows"
)

func init() {
	if len(os.Args) != 2 || os.Args[1] != "wave2d-cpu-links-payload" {
		return
	}
	// QueryInformationJobObject(0, ...) inspects only the innermost Job Object
	// (subJob in ModeRun), missing the parent namedJob affinity limit; inspect
	// the process's effective affinity mask via GetProcessAffinityMask instead.
	var proc, sys uintptr
	r0, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessAffinityMask").Call(
		uintptr(windows.CurrentProcess()),
		uintptr(unsafe.Pointer(&proc)),
		uintptr(unsafe.Pointer(&sys)),
	)
	if r0 == 0 {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(92)
	}
	if proc == 0 || bits.OnesCount64(uint64(proc)) != 1 || proc&^sys != 0 {
		fmt.Fprintf(os.Stderr, "CPU cap missing proc=%#x sys=%#x\n", proc, sys)
		os.Exit(93)
	}
	data, err := os.ReadFile(filepath.Join("cache", "sentinel"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(94)
	}
	fmt.Fprint(os.Stdout, string(data))
	os.Exit(0)
}

func TestWave2dWindowsCPUAndLinksNormalLifecycle(t *testing.T) {
	wave2dNormalLifecycle(t, "wave2d-cpu-links-payload", 1)
}

func TestWave2dWindowsProbeCPUCap(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	// Probe reuses existing directories without creating a workspace.
	if err := os.Mkdir(filepath.Join(root, "cache"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cache", "sentinel"), []byte("linked data"), 0600); err != nil {
		t.Fatal(err)
	}
	p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "profile"), false)
	s := remoteStart(t, root, "key", "lane", "echo", 0)
	s.Mode, s.MaxCPUCount, s.StdinOpen = wslockremote.ModeProbe, 1, false
	s.Argv = []string{os.Args[0], "wave2d-cpu-links-payload"}
	p.send(t, s)
	p.state(t, "running")
	if m := p.control(t, wslockremote.ControlExit); m.Code != float64(0) {
		t.Fatal(m)
	}
	out, stderr := remoteOutput(t, p)
	if out != "linked data" || stderr != "" {
		t.Fatalf("stdout=%q stderr=%q", out, stderr)
	}
	p.wait(t, 0)
	if _, err := os.Stat(filepath.Join(root, "locks")); !os.IsNotExist(err) {
		t.Fatalf("probe created lock directory: %v", err)
	}
}
