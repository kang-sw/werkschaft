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
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wssplash"
)

const (
	daemonStartServeEnvironment    = "WS_MCP_DAEMON_START_SERVE"
	daemonStartProgressEnvironment = wssplash.EnvStartProgress

	// Holder-cutover startup stage names forwarded to the desktop caller;
	// they mirror wsdashboard's emitted stages and carry no canonical seq.
	daemonStartStageCutover          = "cutover"
	daemonStartStageCutoverRecovered = "cutover-recovered"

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
	lastStage      string
	stageSeq       uint64
	// cutoverStage latches only the holder-cutover phase reported to the
	// starter's wait budgeting ("" -> "cutover" -> "cutover-recovered").
	// Ordinary stages that follow quickly (metadata after cutover, server
	// after cutover-recovered) must not overwrite it before the waiter
	// polls, or the distinct cutover budget would almost never engage.
	// It is reset by every launch; the forwarded wire stages are
	// unaffected.
	cutoverStage   string
	outcomePending []byte
	writerStarted  bool
	writerNotify   chan struct{}
	writerDone     chan struct{}

	done chan int

	// admitted marks a successor the starter released to run (prepared
	// admission granted, or an ungated spawn). finished marks its goroutine
	// exit. Together they tell the starter whether the in-process serve
	// still owns this process's lifetime after the observer wait ended.
	admitted atomic.Bool
	finished atomic.Bool

	failureMu  sync.Mutex
	startupErr error
	cancel     context.CancelFunc
	// quarantinePath is the batch directory reported by a successful
	// in-process successor's locked cutover, for the starter result.
	quarantinePath string

	// serveCommand runs the in-process successor; nil means
	// dashboardServeCommand. Tests substitute a fake through this seam so
	// the real prepare/admission handshake is exercised end to end.
	serveCommand func(args []string, hooks dashboardServeHooks) int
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

// recordQuarantine stores the quarantine batch directory reported by
// a successful in-process successor cutover (last non-empty wins).
func (s *daemonStartServe) recordQuarantine(path string) {
	if s == nil || path == "" {
		return
	}
	s.failureMu.Lock()
	s.quarantinePath = path
	s.failureMu.Unlock()
}

func (s *daemonStartServe) quarantine() string {
	if s == nil {
		return ""
	}
	s.failureMu.Lock()
	defer s.failureMu.Unlock()
	return s.quarantinePath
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

// noteProgress records the latest startup stage for the starter's own
// wait budgeting, independent of whether progress lines are being piped
// to the caller. The sequence increases once per recorded stage so the
// waiter can tell a fresh report from a stale one. The cutover stages
// additionally latch into cutoverStage (monotonic per launch): a quick
// "metadata" after "cutover" or "server" after "cutover-recovered"
// updates lastStage/seq and the wire, but never the latched phase the
// waiter's polling observes.
func (s *daemonStartServe) noteProgress(stage string) {
	if s == nil || stage == "" {
		return
	}
	s.outputMu.Lock()
	s.lastStage = stage
	s.stageSeq++
	switch stage {
	case daemonStartStageCutover:
		if s.cutoverStage == "" {
			s.cutoverStage = stage
		}
	case daemonStartStageCutoverRecovered:
		s.cutoverStage = stage
	}
	s.outputMu.Unlock()
}

// successorProgress reports the progress the starter's successor wait
// budgets against, for wsdashboard.EnsureOptions.SuccessorProgress. Once
// a cutover phase has been reported it wins over every later ordinary
// stage until the next launch resets it; before any cutover stage it
// reports the latest recorded stage as before.
func (s *daemonStartServe) successorProgress() (string, uint64) {
	if s == nil {
		return "", 0
	}
	s.outputMu.Lock()
	defer s.outputMu.Unlock()
	if s.cutoverStage != "" {
		return s.cutoverStage, s.stageSeq
	}
	return s.lastStage, s.stageSeq
}

// admittedRunningDone returns the serve completion channel while an
// admitted successor is still running. It reports false for a serve that
// was never launched, was denied admission, or already finished (its code
// is already buffered on done), so a caller blocking on the channel can
// never hang on a finished or abandoned spawn.
func (s *daemonStartServe) admittedRunningDone() (<-chan int, bool) {
	if s == nil || s.done == nil || !s.admitted.Load() || s.finished.Load() {
		return nil, false
	}
	return s.done, true
}

// writeProgress enqueues a startup stage for asynchronous serialized delivery
// onto the caller's duplicated stdout pipe. It is strictly non-blocking and
// never holds outputMu across I/O so a stalled reader cannot block StartDaemon,
// dashboard.lock, hasOutput, or writeOutcome.
func (s *daemonStartServe) writeProgress(stage string) {
	if s == nil {
		return
	}
	s.noteProgress(stage)
	if !s.progressEnabled {
		return
	}
	ev, ok := wssplash.EventForStage(stage)
	if !ok {
		// Forward the holder-cutover boundary stages to the caller by
		// name (no canonical sequence): "cutover" before stop/reconcile
		// work and "cutover-recovered" after settlement, before
		// publication. Same-minor successors emit neither.
		if stage != daemonStartStageCutover && stage != daemonStartStageCutoverRecovered {
			return
		}
		ev = wssplash.Event{Stage: stage}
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
	s.admitted.Store(false)
	s.finished.Store(false)
	// A new launch starts with no recorded progress: the previous
	// spawn's latched cutover phase must not leak into this wait.
	s.outputMu.Lock()
	s.lastStage = ""
	s.stageSeq = 0
	s.cutoverStage = ""
	s.outputMu.Unlock()
	s.failureMu.Lock()
	s.quarantinePath = ""
	s.failureMu.Unlock()
	serveAdmission := admission
	if admission != nil {
		serveAdmission = func() bool {
			allowed := admission()
			if allowed {
				s.admitted.Store(true)
			}
			return allowed
		}
	} else {
		// An ungated spawn is admitted by construction.
		s.admitted.Store(true)
	}
	// Ensure owns only the starter lifetime; the daemon runs until its normal
	// signal/shutdown path completes, independently of Ensure's context.
	serveCommand := s.serveCommand
	if serveCommand == nil {
		serveCommand = dashboardServeCommand
	}
	go func() {
		code := serveCommand(
			append(append([]string(nil), args[1:]...), "--lock-wait", wsdashboard.SuccessorLockWait.String()),
			dashboardServeHooks{
				admission:           serveAdmission,
				onProgress:          s.writeProgress,
				desktopStart:        s.desktopStart,
				onFailure:           s.recordFailure,
				onCutoverQuarantine: s.recordQuarantine,
			},
		)
		if code != 0 {
			s.recordFailure(fmt.Errorf("dashboard: in-process serve exited with status %d", code))
		}
		s.finished.Store(true)
		done <- code
	}()
	return nil
}

func (s *daemonStartServe) spawn(args []string) error { return s.launch(args, nil) }

func (s *daemonStartServe) prepare(args []string) (func(bool) error, error) {
	ready := make(chan struct{})
	admit := make(chan bool, 1)
	// admittedAck closes in the admission receiver after it has stored
	// the admitted flag, so a granted release cannot return before the
	// starter that released it can observe the admission. Without the
	// handshake the buffered admit send returned while the receiver had
	// not yet run, and an observer ending at that moment saw
	// admitted=false for a running successor and exited over it.
	admittedAck := make(chan struct{})
	if err := s.launch(args, func() bool {
		close(ready)
		allowed := <-admit
		if allowed {
			s.admitted.Store(true)
		}
		close(admittedAck)
		return allowed
	}); err != nil {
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
	// The release is synchronous: it hands the decision to the blocked
	// admission receiver and waits until the receiver has recorded it.
	// After ready the receiver is provably blocked on admit, so the ack
	// always arrives; a denied decision acks with admitted still false,
	// and no release exists at all for a spawn that never reached ready,
	// so neither path can hang here or leave a phantom admission.
	return func(allow bool) error { once.Do(func() { admit <- allow; <-admittedAck }); return nil }, nil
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
