package wsext

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestManagedProcKillIdempotentAndOrphanProbeStaysAlive(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(t.TempDir(), "orphan.pid")
	cmd := exec.Command(exe, "-test.run=^TestHelperExtProcesses$")
	cmd.Env = append(os.Environ(),
		"WS_EXT_TEST_HELPER=orphan_probe",
		"WS_EXT_ORPHAN_PID_FILE="+pidFile,
	)
	mp, err := startManagedProcess(cmd)
	if err != nil {
		t.Fatalf("startManagedProcess: %v", err)
	}
	defer func() {
		_ = mp.Kill()
		<-mp.Done()
	}()

	wstestutil.Wait(t, "orphan probe PID published", func() (bool, string) {
		b, err := os.ReadFile(pidFile)
		return err == nil && strings.TrimSpace(string(b)) != "", fmt.Sprintf("PID file: %q, %v", b, err)
	})
	rawPID, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read pid file: %v", err)
	}
	gotPID, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil || gotPID != mp.PID() {
		t.Fatalf("pid file = %q, want %d", string(rawPID), mp.PID())
	}
	select {
	case <-mp.Done():
		t.Fatalf("orphan_probe exited prematurely before Kill (waitErr=%v)", mp.WaitErr())
	default:
	}
	if !isPIDAlive(mp.PID()) {
		t.Fatalf("expected live orphan_probe PID %d before Kill", mp.PID())
	}

	if err := mp.Kill(); err != nil {
		t.Fatalf("first Kill failed: %v", err)
	}
	wstestutil.WaitSignal(t, "managed process exited after Kill", mp.Done())
	if err := mp.Kill(); err != nil {
		t.Fatalf("second Kill after exit failed: %v", err)
	}
}
