package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

const lockRemoteStopTimeout = 8 * time.Second

// These dependencies keep the production SSH path intact in deterministic tests.
type lockRemoteControllerDeps struct {
	Clock     wslockremote.Clock
	Keepalive time.Duration
	LookRsync func() string
	Started   func(*exec.Cmd)
	Wakes     func(lockControllerOptions) *lockWakes
	CacheMiss *bool
	Outcome   *string
}

type lockRemoteWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (w lockRemoteWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(p)
}

func runLockRemoteController(parent context.Context, opts lockControllerOptions, stops <-chan os.Signal) int {
	return runLockRemoteControllerWith(parent, opts, stops, lockRemoteControllerDeps{})
}

func runLockRemoteControllerWith(parent context.Context, opts lockControllerOptions, stops <-chan os.Signal, deps lockRemoteControllerDeps) (code int) {
	if err := lockDomain(&opts); err != nil {
		return lockError(opts.Stderr, 2, err)
	}
	outcome := ""
	defer func() {
		if outcome == "" {
			outcome = wslock.OutcomeFromExit(code)
		}
		fmt.Fprint(opts.Stderr, wslock.FormatResult(opts.Domain, outcome, code, nil))
	}()
	if err := lockTimeout(opts.Timeout); err != nil {
		return lockError(opts.Stderr, 2, err)
	}
	deps.Outcome = &outcome
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	stopSignals := stops
	go func() {
		select {
		case sig, ok := <-stopSignals:
			if ok {
				cancel(lockStopped{sig})
			}
		case <-ctx.Done():
		}
	}()
	parent = ctx
	stops = nil
	profile, _, err := prepareLockRemote(&opts)
	if err != nil {
		return lockError(opts.Stderr, 2, err)
	}
	if profile.RemoteBinPath == "" {
		opts.Remote.Platform = lockReadPlatform(profile)
		if profile.OSHint != "" {
			opts.Remote.Platform = lockPlatformHint{OS: profile.OSHint}
		}
		opts.Remote.Binary = lockCachePath(opts.Remote.Platform.OS)
	}
	miss := false
	deps.CacheMiss = &miss
	code = attemptLockRemoteController(parent, opts, stops, deps)
	if !miss {
		return code
	}
	_ = os.Remove(lockPlatformFile(profile))
	opts.Remote.Platform = lockPlatformHint{}
	if err = bootstrapLockRemote(parent, &opts, profile); err != nil {
		if parent.Err() != nil {
			outcome = wslock.OutcomeCancelled
			return lockStopCode(parent)
		}
		return lockError(opts.Stderr, 3, err)
	}
	deps.CacheMiss = nil
	outcome = ""
	return attemptLockRemoteController(parent, opts, stops, deps)
}

func attemptLockRemoteController(parent context.Context, opts lockControllerOptions, stops <-chan os.Signal, deps lockRemoteControllerDeps) (code int) {
	// SSH warnings and payload stderr share a writer; arbitrary io.Writers need
	// serialization (including buffers supplied by embedded callers).
	mu := &sync.Mutex{}
	opts.Stdout = lockRemoteWriter{mu, opts.Stdout}
	opts.Stderr = lockRemoteWriter{mu, opts.Stderr}
	profile, start, err := prepareLockRemote(&opts)
	if err != nil {
		return lockError(opts.Stderr, 2, err)
	}
	bin, err := resolveLockRemoteBinary(profile)
	if opts.Remote.Binary != "" {
		bin = opts.Remote.Binary
	}
	if err != nil {
		return lockError(opts.Stderr, 2, err)
	}
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		return lockError(opts.Stderr, 3, err)
	}
	if opts.Executable == "" {
		opts.Executable, err = os.Executable()
		if err != nil {
			return lockError(opts.Stderr, 3, err)
		}
	}
	if opts.Remote.SSHProgram == "" {
		opts.Remote.SSHProgram = "ssh"
	}
	cmd := exec.Command(opts.Remote.SSHProgram, profile.SSHArgs(bin, "lock-remote-worker", "--nonce", nonce.String(), "--keepalive", strconv.Itoa(start.KeepaliveSec))...)
	cmd.Env = opts.Env
	// Owned pipes let Wait reap SSH without closing readers before the final
	// frames and warning lines have been consumed.
	outR, outW, err := os.Pipe()
	if err != nil {
		return lockError(opts.Stderr, 3, err)
	}
	defer outR.Close()
	defer outW.Close()
	inR, inW, err := os.Pipe()
	if err != nil {
		return lockError(opts.Stderr, 3, err)
	}
	defer inR.Close()
	defer inW.Close()
	errR, errW, err := os.Pipe()
	if err != nil {
		return lockError(opts.Stderr, 3, err)
	}
	defer errR.Close()
	defer errW.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	if err = cmd.Start(); err != nil {
		return lockError(opts.Stderr, 3, fmt.Errorf("remote worker connection lost: %w", err))
	}
	_ = inR.Close()
	_ = outW.Close()
	_ = errW.Close()
	waited := make(chan struct{})
	var sshFailed atomic.Bool

	warnings := make(chan struct{})
	go func() {
		defer close(warnings)
		reader := bufio.NewReader(errR)
		for {
			line, e := reader.ReadString('\n')
			if line != "" {
				_, _ = io.WriteString(opts.Stderr, line)
			}
			if e != nil {
				return
			}
		}
	}()
	budget := profile.Keepalive()
	if deps.Keepalive > 0 {
		budget = deps.Keepalive
	}
	c := wslockremote.NewConn(outR, inW, nonce, wslockremote.ConnOptions{Keepalive: budget, Clock: deps.Clock})
	_ = c.Start(context.Background())
	go func() {
		if err := cmd.Wait(); err != nil {
			sshFailed.Store(true)
		}
		close(waited)
	}()

	defer func() {
		_ = c.Close()
		timer := time.NewTimer(lockDrainTimeout)
		defer timer.Stop()
		select {
		case <-waited:
		case <-timer.C:
			_ = cmd.Process.Kill()
			<-waited
		}
		timer.Reset(lockDrainTimeout)
		select {
		case <-warnings:
		case <-timer.C:
			_ = errR.Close()
			<-warnings
		}
	}()
	if deps.Started != nil {
		deps.Started(cmd)
	}
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	go func() {
		select {
		case sig := <-stops:
			if sig != nil {
				cancel(lockStopped{sig})
			}
		case <-ctx.Done():
		}
	}()
	var wakes *lockWakes
	if deps.Wakes != nil {
		wakes = deps.Wakes(opts)
	} else {
		wakes = newLockWakes(opts, "")
	}
	defer wakes.close()
	router := wslockremote.NewOpenRouter(c)
	// Continuously drain both output channels, even while sync/fetch is active.
	// Read can return bytes with a connection error; retain all buffered bytes.
	outputDone := make(chan struct{}, 2)
	pump := func(id uint32, w io.Writer) {
		defer func() { outputDone <- struct{}{} }()
		ch := c.Channel(id)
		buf := make([]byte, 32<<10)
		for {
			n, e := ch.Read(buf)
			if n > 0 {
				_, _ = w.Write(buf[:n])
				continue
			}
			if e != nil {
				return
			}
		}
	}
	go pump(wslockremote.ChanStdout, opts.Stdout)
	go pump(wslockremote.ChanStderr, opts.Stderr)
	defer func() { _ = c.Close(); <-outputDone; <-outputDone }()
	lost := func() int {
		err := c.Err()
		if err == nil {
			err = errors.New("SSH exited")
		}
		return lockError(opts.Stderr, 3, fmt.Errorf("remote worker connection lost: %w", err))
	}

	transfers, cancelTransfers := context.WithCancel(context.Background())
	defer cancelTransfers()
	type transferResult struct {
		next string
		err  error
	}
	completed := make(chan transferResult, 1)
	var active sync.WaitGroup
	defer func() { cancelTransfers(); _ = c.Close(); active.Wait() }()
	transfer := func(next string, f func() error) {
		active.Add(1)
		go func() { defer active.Done(); completed <- transferResult{next, f()} }()
	}
	// Control writes may block behind data on a frozen SSH pipe. The single
	// ordered writer keeps the state router responsive to stop and watchdogs.
	writes := make(chan wslockremote.Control, 4)
	writeCtx, stopWrites := context.WithCancel(context.Background())
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		for {
			select {
			case m := <-writes:
				if c.SendControl(m) != nil {
					return
				}
			case <-writeCtx.Done():
				return
			}
		}
	}()
	defer func() { stopWrites(); _ = c.Close(); <-writeDone }()
	send := func(m wslockremote.Control) { writes <- m }
	helloTimer := time.NewTimer(budget)
	defer helloTimer.Stop()
	var helloDeadline <-chan time.Time = helloTimer.C
	var stopTimer *time.Timer
	var stopDeadline <-chan time.Time
	defer func() {
		if stopTimer != nil {
			stopTimer.Stop()
		}
	}()
	phase := "hello"
	stopped := false
	var localFailure error
	acquired := false
	remoteCancelled := false
	result := func() string {
		if localFailure != nil {
			return wslock.OutcomeFail
		}
		if ctx.Err() != nil || remoteCancelled {
			if acquired {
				return wslock.OutcomeStopped
			}
			return wslock.OutcomeCancelled
		}
		return wslock.OutcomeFromExit(code)
	}
	defer func() {
		if deps.Outcome != nil {
			*deps.Outcome = result()
		}
	}()
	stopResult := func(m wslockremote.Control) int {
		code := lockStopCode(ctx)
		remoteCancelled = true
		if localFailure != nil {
			code = lockError(opts.Stderr, 3, localFailure)
		}
		m.State = "canceled"
		wakes.result(result(), code, lockSignal(ctx))
		wakes.remote("canceled", m)
		return code
	}
	stop := ctx.Done()
	for {
		select {
		case <-helloDeadline:
			return lockError(opts.Stderr, 3, errors.New("remote worker connection lost: hello timeout; check remote_bin_path and upgrade the remote worker"))
		case <-stop:
			stopped = true
			stop = nil
			helloDeadline = nil
			cancelTransfers()
			send(wslockremote.Control{Type: wslockremote.ControlCancel})
			stopTimer = time.NewTimer(lockRemoteStopTimeout)
			stopDeadline = stopTimer.C
		case <-stopDeadline:
			return stopResult(wslockremote.Control{})
		case result := <-completed:
			if stopped {
				continue
			}
			if result.err != nil {
				localFailure = result.err
				cancel(result.err)
				continue
			}
			send(wslockremote.Control{Type: result.next})
		case m, ok := <-c.Controls():
			if !ok {
				if stopped {
					return stopResult(wslockremote.Control{})
				}
				if phase == "hello" && profile.RemoteBinPath == "" && deps.CacheMiss != nil {
					*deps.CacheMiss = true
					return 3
				}
				return lost()
			}
			if router.Route(m) {
				continue
			}
			switch m.Type {
			case wslockremote.ControlHello:
				if phase != "hello" || m.Version != wslockremote.ProtocolVersion || profile.RemoteBinPath == "" && (m.Release != version || opts.Remote.Platform.OS != "" && m.OS != opts.Remote.Platform.OS || opts.Remote.Platform.Arch != "" && m.Arch != opts.Remote.Platform.Arch) {
					if phase == "hello" && profile.RemoteBinPath == "" && deps.CacheMiss != nil {
						*deps.CacheMiss = true
						return 3
					}
					return lockError(opts.Stderr, 3, errors.New("remote worker protocol mismatch; set remote_bin_path to an upgraded compatible ws-mcp"))
				}
				helloDeadline = nil
				helloTimer.Stop()
				if stopped {
					continue
				}
				phase = "queued"
				look := wslockremote.LookRsync
				if deps.LookRsync != nil {
					look = deps.LookRsync
				}
				rsync := look()
				start.Transport = wslockremote.ChooseTransport(rsync, m.HasRsync)
				send(start)
			case wslockremote.ControlNotice:
				wakes.notice(m.Text)
				fmt.Fprintln(opts.Stderr, "ws-mcp lock: notice: "+strings.Join(strings.Fields(m.Text), " "))
			case wslockremote.ControlError:
				code := 3
				if m.Code == "protocol" && phase == "queued" {
					code = 2
				}
				return lockError(opts.Stderr, code, fmt.Errorf("remote worker %v: %s", m.Code, m.Text))
			case wslockremote.ControlState:
				if stopped {
					continue
				}
				valid := m.State == "queued" && phase == "queued" ||
					m.State == "syncing" && phase == "queued" ||
					m.State == "running" && phase == "syncing" ||
					m.State == "fetching" && phase == "running"
				if !valid {
					return lockError(opts.Stderr, 3, fmt.Errorf("unexpected remote state %q after %q", m.State, phase))
				}
				phase = m.State
				if m.State == "syncing" {
					acquired = true
				}
				wakes.remote(m.State, m)
				switch m.State {
				case "syncing":
					transfer(wslockremote.ControlRun, func() error {
						look := wslockremote.LookRsync
						if deps.LookRsync != nil {
							look = deps.LookRsync
						}
						return wslockremote.PushSync(transfers, router, wslockremote.SyncOptions{LocalRoot: opts.Remote.Worktree, Dirs: start.Sync,
							Excludes: start.Excludes, Transport: start.Transport, BridgeExe: opts.Executable, Rsync: look()})
					})
				case "running":
					if start.StdinOpen {
						go func() {
							ch := c.Channel(wslockremote.ChanStdin)
							_, _ = io.Copy(ch, opts.Stdin)
							_ = ch.CloseWrite()
						}()
					}
				case "fetching":
					transfer(wslockremote.ControlFinish, func() error {
						return wslockremote.FetchPaths(transfers, router, opts.Remote.Worktree, start.Fetch)
					})
				}
			case wslockremote.ControlExit:
				if !stopped && sshFailed.Load() {
					return lost()
				}
				if !stopped && phase != "fetching" {
					return lockError(opts.Stderr, 3, errors.New("remote exit before fetch completed"))
				}
				if stopped || m.Signal == "canceled" {
					return stopResult(m)
				}
				code, ok := m.Code.(float64)
				if !ok || code < 0 || code > 255 || float64(int(code)) != code {
					return lockError(opts.Stderr, 3, errors.New("invalid remote exit code"))
				}
				m.State = "released"
				wakes.result(wslock.OutcomeFromExit(int(code)), int(code), "")
				wakes.remote("released", m)
				return int(code)
			default:
				return lockError(opts.Stderr, 3, fmt.Errorf("unexpected remote control %q", m.Type))
			}
		}
	}
}
