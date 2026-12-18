package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type dashboardTestGeneration struct {
	ep       wsdashboard.Endpoint
	identity string
}

var dashboardTestGenerations = struct {
	sync.Mutex
	dirs map[string]map[int]dashboardTestGeneration
}{dirs: make(map[string]map[int]dashboardTestGeneration)}

// Capture the kernel identity while the authenticated endpoint is healthy.
// Each replacement has its own cleanup, even if it removes its endpoint file.
func trackDashboardTestDaemon(t *testing.T, dir string, ep wsdashboard.Endpoint) {
	t.Helper()
	identity, err := dashboardProcessIdentity(ep.PID)
	if err != nil && !errors.Is(err, errProcessIdentityUnsupported) {
		t.Fatalf("capture daemon %d identity: %v", ep.PID, err)
	}
	dashboardTestGenerations.Lock()
	defer dashboardTestGenerations.Unlock()
	if dashboardTestGenerations.dirs[dir] == nil {
		dashboardTestGenerations.dirs[dir] = make(map[int]dashboardTestGeneration)
	}
	dashboardTestGenerations.dirs[dir][ep.PID] = dashboardTestGeneration{ep, identity}
}

// This final sweep also covers a daemon published after a failed startup wait.
// Launcher/connection cleanups run first, preventing another restart during drain.
func cleanupDashboardTestDaemons(t *testing.T, dir string) {
	t.Helper()
	// Capture a final published generation before draining all observed ones.
	if ep, err := wsdashboard.ReadEndpoint(dir); err == nil {
		ctx, cancel := wstestutil.ShortTimeoutContext(t, 2*time.Second)
		_, healthErr := wsdashboard.Health(ctx, dashboardTestClient, ep)
		cancel()
		if healthErr == nil {
			trackDashboardTestDaemon(t, dir, ep)
		} else if wsstate.ProcessAlive(ep.PID) {
			// A failed health probe is not proof of exit. A retained test binary
			// under this scratch daemon directory also proves fixture ownership.
			image, imageErr := dashboardProcessImage(ep.PID)
			if imageErr == nil && strings.HasPrefix(filepath.Clean(image), filepath.Clean(dir)+string(os.PathSeparator)) {
				trackDashboardTestDaemon(t, dir, ep)
			} else {
				dashboardTestGenerations.Lock()
				_, tracked := dashboardTestGenerations.dirs[dir][ep.PID]
				dashboardTestGenerations.Unlock()
				if !tracked {
					t.Errorf("unhealthy daemon %d ownership unproven: health=%v image=%q err=%v", ep.PID, healthErr, image, imageErr)
				}
			}
		}
	}
	dashboardTestGenerations.Lock()
	generations := dashboardTestGenerations.dirs[dir]
	delete(dashboardTestGenerations.dirs, dir)
	dashboardTestGenerations.Unlock()
	// Detached holders are not daemon descendants. Drain every authenticated
	// generation in this fixture's own state directory before daemon termination.
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.WaitDeadline(t))
	entries, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: dir})
	cancel()
	if err != nil {
		t.Errorf("discover fixture holders: %v", err)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		if entry.Record.Kind == "core" && !seen[entry.Record.Generation()] {
			seen[entry.Record.Generation()] = true
			cleanupHolderGeneration(t, dir, core.ExecutableIdentity{Hash: entry.Record.BinaryHash}, nil)
		}
	}
	for _, generation := range generations {
		stopDashboardTestDaemon(t, generation.ep, generation.identity)
	}
}

func stopDashboardTestDaemon(t *testing.T, ep wsdashboard.Endpoint, identity string) {
	t.Helper()
	same := func() bool {
		current, err := dashboardProcessIdentity(ep.PID)
		return err == nil && current == identity && identity != ""
	}
	gone := func() bool {
		if !wsstate.ProcessAlive(ep.PID) {
			return true
		}
		current, err := dashboardProcessIdentity(ep.PID)
		return err == nil && (current == "" || current != identity)
	}
	if gone() {
		return
	}
	if identity != "" && !same() {
		t.Errorf("refusing cleanup of daemon %d: identity unavailable", ep.PID)
		return
	}
	targets := fixtureProcessTargets(t, ep.PID, identity)
	for pid, stamp := range targets {
		if pid != ep.PID {
			defer cleanupHolderProcess(t, pid, stamp)
		}
	}
	ctx, cancel := wstestutil.ShortTimeoutContext(t, 2*time.Second)
	shutdownErr := wsdashboard.RequestShutdown(ctx, dashboardTestClient, ep, wsdashboard.ShutdownMetadata{CallerVersion: "0.0.0", Intent: wsdashboard.ShutdownIntentManual})
	cancel()
	if shutdownErr != nil {
		t.Logf("daemon %d graceful shutdown: %v", ep.PID, shutdownErr)
	}
	canSignal := identity != "" && targets[ep.PID] == identity
	gracefulWait := 10 * time.Second
	if shutdownErr != nil {
		gracefulWait = 2 * time.Second
	}
	start := time.Now()
	var sentTerm, sentKill bool
	var termAt time.Time
	wstestutil.Wait(t, fmt.Sprintf("daemon %d cleanup exit", ep.PID), func() (bool, string) {
		if gone() {
			return true, ""
		}
		if !canSignal {
			if time.Since(start) >= gracefulWait {
				t.Log("ownership or identity unavailable; graceful shutdown only")
				return true, ""
			}
			return false, "waiting for graceful exit (ownership/identity unavailable)"
		}
		if !sentTerm && time.Since(start) >= gracefulWait {
			sentTerm = true
			termAt = time.Now()
			if same() {
				if err := signalFixtureProcess(ep.PID, identity, syscall.SIGTERM); err != nil {
					t.Logf("daemon %d signal %v: %v", ep.PID, syscall.SIGTERM, err)
				}
			}
		}
		if sentTerm && !sentKill && time.Since(termAt) >= 5*time.Second {
			sentKill = true
			if same() {
				if err := signalFixtureProcess(ep.PID, identity, os.Kill); err != nil {
					t.Logf("daemon %d signal %v: %v", ep.PID, os.Kill, err)
				}
			}
		}
		switch {
		case sentKill:
			return false, "still alive after graceful/TERM/KILL"
		case sentTerm:
			return false, "still alive after graceful/TERM"
		default:
			return false, "still alive after graceful shutdown"
		}
	})
}

func TestDashboardCleanupRefusesReusedPID(t *testing.T) {
	// A deliberately different identity must leave the current test process alive.
	if _, err := dashboardProcessIdentity(os.Getpid()); errors.Is(err, errProcessIdentityUnsupported) {
		t.Skip(err)
	}
	ep := wsdashboard.Endpoint{PID: os.Getpid()}
	stopDashboardTestDaemon(t, ep, "different-generation")
	if !wsstate.ProcessAlive(os.Getpid()) {
		t.Fatal("test process disappeared")
	}
}
