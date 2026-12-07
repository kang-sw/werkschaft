package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestDashboardCrashOutput(t *testing.T) {
	if dir := os.Getenv("WS_CRASH_TEST_DIR"); dir != "" {
		configureDashboardCrashOutput(dir)
		panic("runtime crash diagnostic")
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDashboardCrashOutput$")
	cmd.Env = append(os.Environ(), "WS_CRASH_TEST_DIR="+dir)
	if err := cmd.Run(); err == nil {
		t.Fatal("expected crash")
	}
	b, err := os.ReadFile(filepath.Join(dir, "dashboard.crash.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "panic: runtime crash diagnostic") {
		t.Fatalf("crash output: %s", b)
	}
}

func TestDashboardSignalShutdownLogging(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		var log bytes.Buffer
		closed := false
		shutdownDashboardSignal(&log, sig, func() {
			want := fmt.Sprintf("dashboard: received signal %s (pid %d), shutting down", sig, os.Getpid())
			if !strings.Contains(log.String(), want) {
				t.Fatalf("log before close: %q", log.String())
			}
			closed = true
		})
		if !closed {
			t.Fatal("daemon not closed")
		}
	}
}
