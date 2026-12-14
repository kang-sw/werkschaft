package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wssplash"
)

const (
	daemonStartServeEnvironment    = "WS_MCP_DAEMON_START_SERVE"
	daemonStartProgressEnvironment = wssplash.EnvStartProgress
)

func consumeDaemonServeEnvironment() bool {
	enabled := os.Getenv(daemonStartServeEnvironment) == "1"
	_ = os.Unsetenv(daemonStartServeEnvironment)
	return enabled
}

func consumeDaemonStartProgressEnvironment() bool {
	enabled := os.Getenv(daemonStartProgressEnvironment) == "1"
	_ = os.Unsetenv(daemonStartProgressEnvironment)
	return enabled
}

// Any remaining Windows job membership (or an unprovable query) falls back
// to the existing breakaway spawner, for plain and strict callers alike.
// Job-lifetime permission explicitly accepts the container in both modes.
func daemonServeLifetimeAllowed(platform string, jobLifetime bool, inJob func() (bool, error)) bool {
	if platform != "windows" || jobLifetime {
		return true
	}
	member, err := inJob()
	return err == nil && !member
}

type daemonStartupProgressLine struct {
	StartupProgress wssplash.Event `json:"startup_progress"`
}

type daemonStartServe struct {
	ctx             context.Context
	dir             string
	desktopStart    bool
	progressEnabled bool
	outputMu        sync.Mutex
	output          *os.File
	outputClosed    bool
	progressBroken  bool
	done            chan int
}

func (s *daemonStartServe) hasOutput() bool {
	if s == nil {
		return false
	}
	s.outputMu.Lock()
	defer s.outputMu.Unlock()
	return s.output != nil
}

func (s *daemonStartServe) writeProgress(stage string) {
	if s == nil || !s.progressEnabled {
		return
	}
	ev, ok := wssplash.EventForStage(stage)
	if !ok {
		return
	}
	s.outputMu.Lock()
	defer s.outputMu.Unlock()
	if s.output == nil || s.outputClosed || s.progressBroken {
		return
	}
	line, err := json.Marshal(daemonStartupProgressLine{StartupProgress: ev})
	if err != nil {
		s.progressBroken = true
		return
	}
	line = append(line, '\n')
	if _, err := s.output.Write(line); err != nil {
		s.progressBroken = true
	}
}

func (s *daemonStartServe) writeOutcome(result map[string]any) {
	if s == nil {
		return
	}
	s.outputMu.Lock()
	defer s.outputMu.Unlock()
	if s.output == nil || s.outputClosed {
		return
	}
	s.outputClosed = true
	_ = json.NewEncoder(s.output).Encode(result)
	_ = s.output.Close()
}

func (s *daemonStartServe) launch(args []string, admission func() bool) error {
	if s.done != nil {
		select {
		case <-s.done:
		default:
			return fmt.Errorf("dashboard: in-process successor already active")
		}
	}
	s.outputMu.Lock()
	needsRedirect := s.output == nil
	s.outputMu.Unlock()
	if needsRedirect {
		output, err := daemonServeRedirect(s.dir)
		if err != nil {
			return err
		}
		s.outputMu.Lock()
		s.output = output
		s.outputMu.Unlock()
		// Match the detached daemon's cwd before any runtime paths are resolved.
		if err := os.Chdir(s.dir); err != nil {
			return err
		}
		log.SetOutput(os.Stderr)
		daemonServeIgnoreHangup()
	}
	s.done = make(chan int, 1)
	done := s.done
	// Ensure owns only the starter lifetime; the daemon runs until its normal
	// signal/shutdown path completes, independently of Ensure's context.
	go func() {
		done <- dashboardServeCommand(
			append(append([]string(nil), args[1:]...), "--lock-wait", wsdashboard.SuccessorLockWait.String()),
			dashboardServeHooks{
				admission:    admission,
				onProgress:   s.writeProgress,
				desktopStart: s.desktopStart,
			},
		)
	}()
	return nil
}

func (s *daemonStartServe) spawn(args []string) error { return s.launch(args, nil) }

func (s *daemonStartServe) prepare(args []string) (func(bool) error, error) {
	ready := make(chan struct{})
	admit := make(chan bool, 1)
	if err := s.launch(args, func() bool { close(ready); return <-admit }); err != nil {
		return nil, err
	}
	preflight, cancel := context.WithTimeout(s.ctx, 2*wsdashboard.DefaultStartWait)
	defer cancel()
	select {
	case <-preflight.Done():
		admit <- false
		return nil, preflight.Err()
	case <-ready:
	case code := <-s.done:
		return nil, fmt.Errorf("dashboard: successor exited before preflight (%d)", code)
	}
	var once sync.Once
	return func(allow bool) error { once.Do(func() { admit <- allow }); return nil }, nil
}

// Open the same diagnostic destination as SpawnDetached. Stdout is discarded
// there; use NUL for it here too. The duplicate outcome handle is the only
// remaining reference to the caller's stdout pipe and closes after one line.
func daemonServeFiles(dir string) (input, output, diagnostic *os.File, err error) {
	input, err = os.Open(os.DevNull)
	if err != nil {
		return
	}
	output, err = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		input.Close()
		return
	}
	diagnostic, err = wsdashboard.OpenDiagnosticLog(dir, "dashboard.stderr.log")
	if err != nil {
		diagnostic, err = os.OpenFile(filepath.Clean(os.DevNull), os.O_WRONLY, 0)
	}
	if err != nil {
		input.Close()
		output.Close()
	}
	return
}

// Resolve stderr at write time: Ensure is constructed before handoff, while
// Windows replaces os.Stderr before starting daemon goroutines.
type daemonServeDiagnostics struct{}

func (daemonServeDiagnostics) Write(p []byte) (int, error) { return os.Stderr.Write(p) }

// Selection must be read-only: a runtime-package image must let Ensure win
// arbitration before the legacy spawner publishes the canonical/stable image.
func daemonServeImageAllowed(platform, exe, dir string) bool {
	target := exe
	switch platform {
	case "windows":
		target = filepath.Join(dir, "bin", "ws-mcp-dashboard.exe")
	case "darwin":
		target = filepath.Join(dir, "bin", "ws-mcp-dashboard")
	}
	return wsexecidentity.MatchesPath(exe, target)
}
