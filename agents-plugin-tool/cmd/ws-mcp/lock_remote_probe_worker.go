package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

type remoteProbeDeps struct {
	LockRoot           string
	DeadlineClock      wslockremote.Clock
	Guard              remoteGuardDeps
	SkipPreflightGuard bool
	CPUClock           cpubudget.Clock
	Config             cpubudget.Config
	Sampler            func(*remoteProbeTree) (cpubudget.Sampler, error)
}

type remoteProbeTree struct {
	selfPIDs func() ([]uint32, error)
	sampler  cpubudget.Sampler
	stop     func() error
	close    func() error
}

func probeSamplerSupported(goos string) error {
	if goos != "linux" && goos != "windows" {
		return fmt.Errorf("probe CPU circuit breaker is unsupported on %s; no payload started", goos)
	}
	return nil
}

// Probe resolves existing paths only. In particular, inspecting a saturated
// build host must not create either workspaces or any lock/queue directory.
func remoteProbeCwd(s wslockremote.Control) (common, work, cwd string, err error) {
	common = filepath.Join(s.RemoteRoot, "Common", s.Project)
	work = filepath.Join(s.RemoteRoot, "Projects", s.Project, s.WorktreeKey+"__"+s.Lane)
	if err = remoteProbeDirectory(s.RemoteRoot, work); err != nil {
		if !os.IsNotExist(err) || s.Cwd != "" {
			return
		}
		work = s.RemoteRoot
		if err = remotePayloadCwd(work, work); err != nil {
			return
		}
	}
	cwd = work
	if s.Cwd != "" {
		cwd = filepath.Join(work, filepath.FromSlash(s.Cwd))
	}
	err = remotePayloadCwd(work, cwd)
	return
}

func remoteProbeDirectory(root, work string) error {
	rel, err := filepath.Rel(root, work)
	if err != nil {
		return err
	}
	cur := root
	// Reuse the payload confinement check for the cwd, and reject workspace
	// ancestor links before allowing a relative cwd to select existing data.
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		info, e := os.Lstat(cur)
		if e != nil {
			return e
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(cur, info) {
			return fmt.Errorf("unsafe probe workspace directory %q", cur)
		}
	}
	return remotePayloadCwd(root, work)
}

func runRemoteProbe(parent context.Context, c *wslockremote.Conn, s wslockremote.Control, deps remoteProbeDeps) int {
	sendNotice := func(text string) {
		if text != "" {
			_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlNotice, Text: text})
		}
	}
	if !deps.SkipPreflightGuard {
		matched, notice, err := checkRemoteGuard(s.RemoteRoot, s.GuardProcesses, s.GuardProcessGlobs, s.GuardOverrideFile, deps.Guard)
		sendNotice(notice)
		if err != nil {
			remoteError(c, "guard", err)
			return 1
		}
		if matched != "" {
			sendGuardBlocked(c, nil, matched)
			return 0
		}
	}
	if err := probeSamplerSupported(runtime.GOOS); err != nil {
		remoteError(c, "probe_unsupported", err)
		return 1
	}
	common, work, cwd, err := remoteProbeCwd(s)
	if err != nil {
		remoteError(c, "layout", err)
		return 1
	}
	caches, err := acquireRemoteSharedCaches(s, deps.LockRoot, false, sendNotice)
	if err != nil {
		remoteError(c, "shared_cache", err)
		return 1
	}
	defer func() {
		if err := caches.Release(); err != nil {
			sendNotice("shared cache release notice: " + err.Error())
		}
	}()
	env := remoteEnv(os.Environ(), s.Env, s.RemoteRoot, common, work)
	payload := s.Argv
	if s.Shell != "" {
		payload, err = execjob.ShellArgv(s.Shell, env)
		if err != nil {
			remoteError(c, "payload", err)
			return 1
		}
	}
	program := payload[0]
	if !filepath.IsAbs(program) && strings.ContainsAny(program, "/\\") {
		program = filepath.Join(cwd, program)
	} else if !filepath.IsAbs(program) {
		program, err = wsexec.LookPath(program, env)
		if err != nil {
			remoteError(c, "payload", err)
			return 1
		}
	}
	cmd := exec.Command(program, payload[1:]...)
	cmd.Dir, cmd.Env = cwd, env
	remoteSharedCacheInherit(cmd, caches.leases)
	// Owned output pipes keep Wait independent of inherited grandchild handles.
	outR, outW, err := os.Pipe()
	if err != nil {
		remoteError(c, "payload", err)
		return 1
	}
	defer outR.Close()
	defer outW.Close()
	errR, errW, err := os.Pipe()
	if err != nil {
		remoteError(c, "payload", err)
		return 1
	}
	defer errR.Close()
	defer errW.Close()
	input, writer, err := os.Pipe()
	if err != nil {
		remoteError(c, "payload", err)
		return 1
	}
	defer input.Close()
	defer writer.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, outW, errW
	tree, err := startRemoteProbeTree(cmd, s.Domain, s.MaxCPUCount, sendNotice)
	if err != nil {
		remoteError(c, "probe_breaker", err)
		return 1
	}
	defer tree.close()
	_ = outW.Close()
	_ = errW.Close()
	_ = input.Close()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	outputDone := make(chan struct{}, 2)
	pump := func(reader *os.File, id uint32) {
		defer func() { outputDone <- struct{}{} }()
		ch := c.Channel(id)
		_, _ = io.Copy(ch, reader)
		_ = ch.CloseWrite()
	}
	go pump(outR, wslockremote.ChanStdout)
	go pump(errR, wslockremote.ChanStderr)
	inputDone := make(chan struct{})
	if s.StdinOpen {
		go func() {
			defer close(inputDone)
			_, _ = io.Copy(writer, c.Channel(wslockremote.ChanStdin))
			_ = writer.Close()
		}()
	} else {
		_ = writer.Close()
		close(inputDone)
	}
	cfg := deps.Config
	if cfg.Percent == 0 {
		cfg.Percent = s.ProbeCPUPercent
	}
	if cfg.Window == 0 {
		cfg.Window = time.Duration(s.ProbeCPUWindowSec) * time.Second
	}
	sampler := tree.sampler
	if deps.Sampler != nil {
		sampler, err = deps.Sampler(tree)
	}
	trips := make(chan cpubudget.Trip, 1)
	watchErrors := make(chan error, 1)
	watched := make(chan struct{})
	if err == nil {
		go func() {
			defer close(watched)
			watchErr := cpubudget.Watch(ctx, cfg, sampler, deps.CPUClock, func(trip cpubudget.Trip) { trips <- trip })
			if watchErr != nil && !errors.Is(watchErr, context.Canceled) && !errors.Is(watchErr, cpubudget.ErrTreeGone) {
				watchErrors <- watchErr
			}
		}()
	} else {
		close(watched)
	}
	var timer wslockremote.Timer
	var deadline <-chan time.Time
	if s.TimeoutSec > 0 {
		timer = wslockremote.NewTimer(deps.DeadlineClock, time.Duration(s.TimeoutSec)*time.Second)
		defer timer.Stop()
		deadline = timer.C()
	}
	result := wslockremote.Control{Type: wslockremote.ControlExit, Outcome: wslock.OutcomeFail, Code: 1}
	if err == nil {
		err = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running", WorkDir: work})
	}
	watchGuard := deps.Guard
	watchGuard.SelfPIDs = tree.selfPIDs
	guardCh, stopGuard := startRemoteGuardWatcher(ctx, s.RemoteRoot, s.GuardProcesses, s.GuardProcessGlobs, s.GuardOverrideFile, watchGuard, sendNotice)
	var waitErr error
	ended := false
	if err == nil {
	running:
		for {
			select {
			case waitErr = <-done:
				ended = true
				result.Code = 0
				if waitErr != nil {
					result.Code = 126
					var exited *exec.ExitError
					if errors.As(waitErr, &exited) {
						result.Code = remotePayloadExit(exited.ProcessState)
					}
				}
				result.Outcome = wslock.OutcomeFromExit(result.Code.(int))
				break running
			case proc := <-guardCh:
				if proc != "" {
					result.Outcome, result.Code = wslock.OutcomeFenced, wslock.GuardTerminatedExitCode
					result.GuardReason, result.GuardProcess = wslock.GuardReasonTerminated, proc
					_ = c.SendControl(guardNoticeControl(result.GuardReason, proc))
					break running
				}
			case trip := <-trips:
				// Fenced is already accepted by older wslock outcome readers.
				result.Outcome, result.Code = wslock.OutcomeFenced, 1
				result.CircuitBreaker = wslockremote.CircuitBreakerCPUBudget
				result.CPUPercent, result.WindowSec, result.ElapsedMs = trip.CPUPercent, int(trip.Window/time.Second), trip.Elapsed.Milliseconds()
				break running
			case watchErr := <-watchErrors:
				result.Outcome, result.Code = wslock.OutcomeFenced, 1
				result.CircuitBreaker = wslockremote.CircuitBreakerCPUAccounting
				_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlNotice, Text: watchErr.Error()})
				break running
			case <-deadline:
				result.Outcome, result.Code = wslock.OutcomeTimeout, wslock.TimeoutExitCode
				break running
			case <-ctx.Done():
				result.Outcome, result.Code, result.Signal = wslock.OutcomeStopped, 130, "canceled"
				break running
			case req, ok := <-c.Controls():
				if !ok || req.Type == wslockremote.ControlCancel {
					result.Outcome, result.Code, result.Signal = wslock.OutcomeStopped, 130, "canceled"
					break running
				}
				if req.Type == wslockremote.ControlOpen {
					remoteReset(c, req, "probe has no transfer window")
					continue
				}
				err = fmt.Errorf("unexpected probe control %q", req.Type)
				break running
			}
		}
	}
	cancel()
	stopGuard()
	<-watched
	stopErr := tree.stop()
	if !ended {
		<-done
	}
	closeErr := tree.close()
	_ = writer.Close()
	if s.StdinOpen {
		c.Channel(wslockremote.ChanStdin).Reset("probe stdin closed")
	}
	<-inputDone
	if parent.Err() != nil || c.Err() != nil {
		// A disconnected peer cannot drain pipes. Join pumps before returning.
		_ = outR.Close()
		_ = errR.Close()
		c.Channel(wslockremote.ChanStdout).Reset("probe stopped")
		c.Channel(wslockremote.ChanStderr).Reset("probe stopped")
	}
	<-outputDone
	<-outputDone
	if err = errors.Join(err, stopErr, closeErr); err != nil {
		remoteError(c, "probe_breaker", err)
		return 1
	}
	_ = c.SendControl(result)
	return 0
}
