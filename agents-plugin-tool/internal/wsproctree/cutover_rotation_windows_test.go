//go:build windows

package wsproctree

// Native Windows acceptance fixture for the rotated-canonical
// dashboard proof. This file is opt-in: it launches renamed copies
// of the test binary, so an ordinary go test run must not pick it
// up. On a native Windows machine run it explicitly with:
//
//	set WS_CUTOVER_ROTATION_NATIVE=1
//	go test ./internal/wsproctree -run '^TestCutoverWindowsRotatedNativeFixture$' -count=1 -v
//
// (PowerShell: $env:WS_CUTOVER_ROTATION_NATIVE='1'; same go test.)
//
// The fixture only ever calls the read-only production List and
// Inspect against its own two helper children. It never calls
// Census, ForceStop, or the production Terminate; each helper is
// torn down by closing its stdin and killing/reaping that child
// directly, registered before any wait so a failure cannot leak it.

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	rotatedNativeOptInEnv    = "WS_CUTOVER_ROTATION_NATIVE"
	rotatedNativeHelperEnv   = "WS_CUTOVER_ROTATION_HELPER"
	rotatedNativeDirectAside = "ws-mcp-dashboard.exe.ws-mcp-dashboard.1234567890.tmp.old"
)

type rotatedNativeHelper struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stderr  *bytes.Buffer
	stopped bool
}

func (h *rotatedNativeHelper) stop() {
	if h == nil || h.stopped || h.cmd == nil {
		return
	}
	h.stopped = true
	if h.stdin != nil {
		_ = h.stdin.Close()
	}
	if h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
	}
	_ = h.cmd.Wait()
}

func rotatedNativeCopyExe(t *testing.T, dst string) {
	t.Helper()
	src, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("open test exe %q: %v", src, err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatalf("create %q: %v", dst, err)
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		t.Fatalf("copy test exe to %q: %v", dst, copyErr)
	}
	if closeErr != nil {
		t.Fatalf("close %q: %v", dst, closeErr)
	}
}

func rotatedNativeStart(t *testing.T, exePath string) *rotatedNativeHelper {
	t.Helper()
	cmd := exec.Command(exePath, "-test.run", "^TestCutoverWindowsRotatedNativeFixture$")
	cmd.Env = append(os.Environ(), rotatedNativeHelperEnv+"=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("helper stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("helper stdout pipe: %v", err)
	}
	h := &rotatedNativeHelper{cmd: cmd, stdin: stdin, stderr: &bytes.Buffer{}}
	cmd.Stderr = h.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper %q: %v", exePath, err)
	}
	// Registered before the readiness wait: a failure below still
	// tears the child down deterministically.
	t.Cleanup(h.stop)

	lineCh := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		lineCh <- line
	}()
	var noSignal chan struct{}
	line, ok := wstestutil.WaitSignalOr(t, "rotated native helper ready", noSignal, lineCh)
	if !ok {
		t.Fatalf("waiting for helper readiness line from %q", exePath)
	}
	if strings.TrimSpace(line) != "ready" {
		h.stop()
		t.Fatalf("helper readiness line = %q, want %q (stderr: %q)", line, "ready", h.stderr.String())
	}
	return h
}

func rotatedNativeListRow(t *testing.T, pid int) ProcInfo {
	t.Helper()
	procs, err := windowsCutoverBackend{}.List(context.Background())
	if err != nil {
		t.Fatalf("windowsCutoverBackend.List: %v", err)
	}
	for _, p := range procs {
		if p.PID == pid {
			return p
		}
	}
	t.Fatalf("List did not report helper pid %d", pid)
	return ProcInfo{}
}

func rotatedNativeInspectRow(t *testing.T, pid int) ProcInfo {
	t.Helper()
	row, found, err := windowsCutoverBackend{}.Inspect(context.Background(), pid)
	if err != nil {
		t.Fatalf("windowsCutoverBackend.Inspect(%d): %v", pid, err)
	}
	if !found {
		t.Fatalf("Inspect did not find helper pid %d", pid)
	}
	return row
}

func rotatedNativeAssertCanonical(t *testing.T, source string, row ProcInfo, pid int, canonical string) {
	t.Helper()
	if row.PID != pid {
		t.Fatalf("%s row pid = %d, want helper pid %d (row %+v)", source, row.PID, pid, row)
	}
	if row.Image != cutoverCanonicalDashboardExe || !strings.EqualFold(row.ImagePath, canonical) || row.ImageTruncatedUnverified || !canonicalFamilyImage(row) {
		t.Fatalf("%s row for rotated canonical helper = image %q path %q truncated %v canonicalFamily %v, want canonical %q %q clean",
			source, row.Image, row.ImagePath, row.ImageTruncatedUnverified, canonicalFamilyImage(row), cutoverCanonicalDashboardExe, canonical)
	}
	if row.Birth == "" || row.UID == "" {
		t.Fatalf("%s row for helper pid %d has birth %q uid %q, want both proven (row %+v)", source, pid, row.Birth, row.UID, row)
	}
}

func rotatedNativeAssertAsideRejected(t *testing.T, source string, row ProcInfo, pid int, canonical, aside string) {
	t.Helper()
	if row.PID != pid {
		t.Fatalf("%s row pid = %d, want helper pid %d (row %+v)", source, row.PID, pid, row)
	}
	if canonicalFamilyImage(row) || row.Image == cutoverCanonicalDashboardExe || strings.EqualFold(row.ImagePath, canonical) {
		t.Fatalf("%s row accepted a directly-launched aside as canonical: image %q path %q (row %+v)", source, row.Image, row.ImagePath, row)
	}
	if !strings.EqualFold(row.ImagePath, aside) {
		t.Fatalf("%s row for directly-launched aside = image %q path %q truncated %v, want the aside identity %q",
			source, row.Image, row.ImagePath, row.ImageTruncatedUnverified, aside)
	}
}

func TestCutoverWindowsRotatedNativeFixture(t *testing.T) {
	// Helper recursion guard: a renamed copy of this test binary
	// re-enters here, announces readiness over stdout, then blocks
	// on stdin. EOF or a "stop" line exits; the parent also kills
	// and reaps it during teardown.
	if os.Getenv(rotatedNativeHelperEnv) == "1" {
		_, _ = io.WriteString(os.Stdout, "ready\n")
		reader := bufio.NewReader(os.Stdin)
		for {
			line, err := reader.ReadString('\n')
			if err != nil || strings.TrimSpace(line) == "stop" {
				return
			}
		}
	}
	if os.Getenv(rotatedNativeOptInEnv) != "1" {
		t.Skip("native rotated-image fixture is opt-in: set " + rotatedNativeOptInEnv + "=1 (see file comment)")
	}

	binDir := filepath.Join(t.TempDir(), "dashboard", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("create bin dir: %v", err)
	}
	canonical := filepath.Join(binDir, cutoverCanonicalDashboardExe)
	aside := filepath.Join(binDir, cutoverRotatedTestAside)
	directAside := filepath.Join(binDir, rotatedNativeDirectAside)

	// Scenario 1: launched as the canonical name, renamed aside
	// while running (the dashboard publisher rotation). List and
	// Inspect for that PID only must both prove canonical.
	rotatedNativeCopyExe(t, canonical)
	helper := rotatedNativeStart(t, canonical)
	helperPID := helper.cmd.Process.Pid
	wstestutil.Wait(t, "rename running canonical dashboard aside", func() (bool, string) {
		if err := os.Rename(canonical, aside); err != nil {
			return false, err.Error()
		}
		return true, ""
	})
	listRow := rotatedNativeListRow(t, helperPID)
	inspectRow := rotatedNativeInspectRow(t, helperPID)
	rotatedNativeAssertCanonical(t, "List", listRow, helperPID, canonical)
	rotatedNativeAssertCanonical(t, "Inspect", inspectRow, helperPID, canonical)
	if listRow.Birth != inspectRow.Birth {
		t.Fatalf("List/Inspect birth mismatch for helper pid %d: %q vs %q", helperPID, listRow.Birth, inspectRow.Birth)
	}
	helper.stop()

	// Scenario 2: launched directly under a matching numeric
	// *.tmp.old aside name. Both List and Inspect must reject it
	// as canonical for that PID.
	rotatedNativeCopyExe(t, directAside)
	direct := rotatedNativeStart(t, directAside)
	directPID := direct.cmd.Process.Pid
	rotatedNativeAssertAsideRejected(t, "List", rotatedNativeListRow(t, directPID), directPID, canonical, directAside)
	rotatedNativeAssertAsideRejected(t, "Inspect", rotatedNativeInspectRow(t, directPID), directPID, canonical, directAside)
	direct.stop()
}
