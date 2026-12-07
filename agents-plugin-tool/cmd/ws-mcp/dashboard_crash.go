package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func configureDashboardCrashOutput(dir string) {
	f, err := wsdashboard.OpenDiagnosticLog(dir, "dashboard.crash.log")
	if err != nil {
		fmt.Fprintf(os.Stderr, "dashboard: open crash log: %v\n", err)
		return
	}
	// SetCrashOutput duplicates the descriptor; the runtime owns its copy.
	err = debug.SetCrashOutput(f, debug.CrashOptions{})
	_ = f.Close()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dashboard: set crash output: %v\n", err)
	}
}

func shutdownDashboardSignal(log io.Writer, sig os.Signal, closeDaemon func()) {
	fmt.Fprintf(log, "dashboard: received signal %s (pid %d), shutting down\n", sig, os.Getpid())
	closeDaemon()
}
