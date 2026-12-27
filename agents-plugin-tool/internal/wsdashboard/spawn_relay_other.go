//go:build !darwin

package wsdashboard

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

// launchHandle is a started dashboard. Outside macOS every launch is a
// direct child, so the handle is the *exec.Cmd itself.
type launchHandle = exec.Cmd

// abortLaunch kills and reaps a direct child; reaping proves its exit. The
// start context bounds only macOS relay launches.
func abortLaunch(_ context.Context, cmd *launchHandle) error {
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return nil
}

// launchDone reaps the child once and delivers its Wait result on a cap-1
// channel that is never closed.
func launchDone(cmd *launchHandle) <-chan error {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return done
}

// relayLaunch exists only on macOS; elsewhere every launch is direct.
func relayLaunch(context.Context, string, string, []string, string, *os.File, *os.File, *os.File) (*launchHandle, string, error) {
	return nil, "", nil
}

// DashboardRelayMain exists only on macOS.
func DashboardRelayMain([]string) error { return errors.New("dashboard relay is macOS only") }

// ForceDirectDashboardLaunch is a no-op outside macOS.
func ForceDirectDashboardLaunch() {}
