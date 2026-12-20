package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wssplash"
)

const (
	daemonStartServeEnvironment    = "WS_MCP_DAEMON_START_SERVE"
	daemonStartProgressEnvironment = wssplash.EnvStartProgress

	daemonServeProgressQueueCap = 16
	daemonServeOutcomeTimeout   = 2 * time.Second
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
	outcomeTimeout  time.Duration
	newTimer        wssplash.TimerFactory

	outputMu       sync.Mutex
	output         io.WriteCloser
	outputClosed   bool
	outputCloseRan bool
	progressBroken bool
	progressQueue  []wssplash.Event
	outcomePending []byte
	writerStarted  bool
	writerNotify   chan struct{}
	writerDone     chan struct{}

	done chan int

	failureMu  sync.Mutex
	startupErr error
	cancel     context.CancelFunc
}

func (s *daemonStartServe) hasOutput() bool {
	if s == nil {
		return false
	}
	s.outputMu.Lock()
	ok := s.output != nil
	s.outputMu.Unlock()
	return ok
}

func (s *daemonStartServe) closeOutput() {
	var w io.WriteCloser
	s.outputMu.Lock()
	if s.output != nil && !s.outputCloseRan {
		w = s.output
		s.outputCloseRan = true
	}
	s.outputMu.Unlock()
	if w != nil {
		_ = w.Close()
	}
}

func (s *daemonStartServe) abandonOutput() {
	s.outputMu.Lock()
	s.progressBroken = true
	s.progressQueue = nil
	s.outcomePending = nil
	s.outputMu.Unlock()
	s.closeOutput()
}

func (s *daemonStartServe) recordFailure(err error) {
	if s == nil || err == nil {
		return
	}
	s.failureMu.Lock()
	if s.startupErr == nil {
		s.startupErr = err
	}
	cancel := s.cancel
	s.failureMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *daemonStartServe) failure() error {
	if s == nil {
		return nil
	}
	s.failureMu.Lock()
	defer s.failureMu.Unlock()
	return s.startupErr
}

func (s *daemonStartServe) ensureWriterLocked() {
	if s.writerStarted {
		return
	}
	s.writerStarted = true
	s.writerNotify = make(chan struct{}, 1)
	s.writerDone = make(chan struct{})
	go s.runOutputWriter(s.output, s.writerNotify, s.writerDone)
}

// writeProgress enqueues a startup stage for asynchronous serialized delivery
// onto the caller's duplicated stdout pipe. It is strictly non-blocking and
// never holds outputMu across I/O so a stalled reader cannot block StartDaemon,
// dashboard.lock, hasOutput, or writeOutcome.
func (s *daemonStartServe) writeProgress(stage string) {
	if s == nil || !s.progressEnabled {
		return
	}
	ev, ok := wssplash.EventForStage(stage)
	if !ok {
		return
	}
	s.outputMu.Lock()
	if s.output == nil || s.outputClosed || s.progressBroken {
		s.outputMu.Unlock()
		return
	}
	if len(s.progressQueue) >= daemonServeProgressQueueCap {
		copy(s.progressQueue, s.progressQueue[1:])
		s.progressQueue[len(s.progressQueue)-1] = ev
	} else {
		s.progressQueue = append(s.progressQueue, ev)
	}
	s.ensureWriterLocked()
	notify := s.writerNotify
	s.outputMu.Unlock()

	select {
	case notify <- struct{}{}:
	default:
	}
}

// writeOutcome serializes the single terminal outcome line through the same
// writer goroutine that owns progress lines, then closes the output pipe.
// If an earlier write is stalled on a paused reader, writeOutcome waits at
// most outcomeTimeout (default 2s) before abandoning the stalled write by
// closing output and returning cleanly.
func (s *daemonStartServe) writeOutcome(result map[string]any) {
	if s == nil {
		return
	}
	outcomeLine, marshalErr := json.Marshal(result)
	if marshalErr == nil {
		outcomeLine = append(outcomeLine, '\n')
	}

	s.outputMu.Lock()
	if s.output == nil || s.outputClosed {
		s.outputMu.Unlock()
		return
	}
	s.outputClosed = true
	if marshalErr == nil && !s.progressBroken {
		s.outcomePending = outcomeLine
	}
	if s.progressBroken {
		done := s.writerDone
		s.outputMu.Unlock()
		s.closeOutput()
		if done != nil {
			s.waitWriterOrAbandon(done)
		}
		return
	}
	s.ensureWriterLocked()
	notify := s.writerNotify
	done := s.writerDone
	s.outputMu.Unlock()

	select {
	case notify <- struct{}{}:
	default:
	}
	s.waitWriterOrAbandon(done)
}

func (s *daemonStartServe) waitWriterOrAbandon(done <-chan struct{}) {
	select {
	case <-done:
		return
	default:
	}
	timeout := s.outcomeTimeout
	if timeout <= 0 {
		timeout = daemonServeOutcomeTimeout
	}
	if s.newTimer != nil {
		timer := s.newTimer(timeout)
		defer timer.Stop()
		select {
		case <-done:
			return
		case <-timer.C():
			s.abandonOutput()
			return
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return
	case <-timer.C:
		s.abandonOutput()
	}
}

func (s *daemonStartServe) runOutputWriter(w io.WriteCloser, notify <-chan struct{}, done chan struct{}) {
	defer close(done)
	for {
		s.outputMu.Lock()
		if s.progressBroken {
			s.progressQueue = nil
			s.outcomePending = nil
			shouldClose := s.outputClosed
			s.outputMu.Unlock()
			if shouldClose {
				s.closeOutput()
			}
			return
		}
		if len(s.progressQueue) > 0 {
			ev := s.progressQueue[0]
			copy(s.progressQueue, s.progressQueue[1:])
			s.progressQueue[len(s.progressQueue)-1] = wssplash.Event{}
			s.progressQueue = s.progressQueue[:len(s.progressQueue)-1]
			s.outputMu.Unlock()

			line, err := json.Marshal(daemonStartupProgressLine{StartupProgress: ev})
			if err == nil {
				line = append(line, '\n')
				_, err = w.Write(line)
			}
			if err != nil {
				s.outputMu.Lock()
				s.progressBroken = true
				s.progressQueue = nil
				s.outcomePending = nil
				shouldClose := s.outputClosed
				s.outputMu.Unlock()
				if shouldClose {
					s.closeOutput()
				}
				return
			}
			continue
		}
		if s.outputClosed {
			outcomeLine := s.outcomePending
			s.outcomePending = nil
			s.outputMu.Unlock()
			if len(outcomeLine) > 0 {
				_, _ = w.Write(outcomeLine)
			}
			s.closeOutput()
			return
		}
		s.outputMu.Unlock()

		<-notify
	}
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
		code := dashboardServeCommand(
			append(append([]string(nil), args[1:]...), "--lock-wait", wsdashboard.SuccessorLockWait.String()),
			dashboardServeHooks{
				admission:    admission,
				onProgress:   s.writeProgress,
				desktopStart: s.desktopStart,
				onFailure:    s.recordFailure,
			},
		)
		if code != 0 {
			s.recordFailure(fmt.Errorf("dashboard: in-process serve exited with status %d", code))
		}
		done <- code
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
		// Preserve the recorded startup failure itself (including its %w
		// sentinel chain, e.g. cutover classifications) instead of masking
		// it with the admission context error.
		if failure := s.failure(); failure != nil {
			return nil, failure
		}
		return nil, preflight.Err()
	case <-ready:
	case code := <-s.done:
		if failure := s.failure(); failure != nil {
			return nil, failure
		}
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
