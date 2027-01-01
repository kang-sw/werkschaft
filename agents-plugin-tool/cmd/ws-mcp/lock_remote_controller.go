package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

const lockRemoteStopTimeout = 8 * time.Second

// These dependencies keep the production SSH path intact in deterministic tests.
type lockRemoteControllerDeps struct {
	OnPayloadPID    func(int)
	LocalStarted    func(wslock.Identity)
	Clock           wslockremote.Clock
	Keepalive       time.Duration
	LookRsync       func() string
	PushSyncDrivers func(context.Context, []wslockremote.SyncDriver, wslockremote.SyncPlan) error
	Started         func(*exec.Cmd)
	SendControl     func(*wslockremote.Conn, wslockremote.Control) error
	Wakes           func(lockControllerOptions) *lockWakes
	Telemetry       func(string) *lockRemoteTelemetryForwarder
	CacheMiss       *bool
	Outcome         *string
	FetchStatus     *wslock.FetchStatus
	RemoteStarted   *bool
	CleanupReported *bool
	ProbeResult     *wslockremote.ProbeResult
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
	if deps.OnPayloadPID == nil {
		deps.OnPayloadPID = opts.lockRuntime().OnPayloadPID
	}
	if err := lockDomain(&opts); err != nil {
		return lockError(opts.Stderr, 2, err)
	}
	outcome := ""
	remoteStarted, cleanupReported := false, false
	deps.RemoteStarted, deps.CleanupReported = &remoteStarted, &cleanupReported
	fetchStatus := wslock.FetchStatus{State: wslock.FetchSkipped}
	probeResult := wslockremote.ProbeResult{}
	if opts.Remote.Probe {
		deps.ProbeResult = &probeResult
	}
	defer func() {
		if outcome == "" {
			outcome = wslock.OutcomeFromExit(code)
		}
		if opts.Remote.Probe {
			probeResult.Outcome, probeResult.Code = outcome, code
			fmt.Fprint(opts.Stderr, wslockremote.FormatProbeResult(opts.Domain, probeResult))
			return
		}
		fetch := &fetchStatus
		if opts.Remote.Hold {
			fetch = nil
		}
		fmt.Fprint(opts.Stderr, wslock.FormatResult(opts.Domain, outcome, code, fetch))
		if !remoteStarted && !cleanupReported {
			// No ControlStart was handed to any SSH attempt, so this domain
			// cannot exist remotely. Bootstrap/probe connections create no domain.
			var wakes *lockWakes
			if deps.Wakes != nil {
				wakes = deps.Wakes(opts)
			} else {
				wakes = newLockWakes(opts, "")
			}
			wakes.result(outcome, code, "")
			wakes.remoteNeverStarted("released")
			wakes.close()
		}
	}()
	if err := lockRemoteTimeout(opts.Timeout, opts.Remote.Probe); err != nil {
		return lockError(opts.Stderr, 2, err)
	}
	deps.Outcome = &outcome
	deps.FetchStatus = &fetchStatus
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	stopSignals := stops
	cancelCh := opts.Remote.Cancel
	go func() {
		select {
		case sig, ok := <-stopSignals:
			if ok {
				cancel(lockStopped{sig})
			}
		case <-cancelCh:
			cancel(lockStopped{os.Interrupt})
		case <-ctx.Done():
		}
	}()
	parent = ctx
	stops = nil
	profile, _, err := prepareLockRemote(&opts)
	if err != nil {
		return lockError(opts.Stderr, 2, err)
	}
	noticeHostedLockSyncDriver(opts, profile)
	noticeLockRemoteEmptySync(opts)
	needsBootstrap := prepareLockRemoteAttemptBinary(profile, &opts.Remote, opts.lockRuntime())
	miss := needsBootstrap
	deps.CacheMiss = &miss
	if !needsBootstrap {
		code = attemptLockRemoteController(parent, opts, stops, deps)
		if !miss {
			return code
		}
	}
	_ = os.Remove(lockPlatformFile(profile, opts.lockRuntime()))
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
	if bin == "" {
		if deps.CacheMiss != nil {
			*deps.CacheMiss = true
		}
		return lockError(opts.Stderr, 3, errors.New("remote worker binary cache path unresolved; bootstrap required"))
	}
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		return lockError(opts.Stderr, 3, err)
	}
	if opts.Remote.SSHProgram == "" {
		opts.Remote.SSHProgram = "ssh"
	}
	budget := profile.Keepalive()
	if deps.Keepalive > 0 {
		budget = deps.Keepalive
	}
	sess, miss, err := dialLockRemoteWorker(parent, remoteWorkerDialRequest{Force: opts.lockRuntime().Force, Dir: opts.lockRuntime().Dir,
		Profile: profile, DetectedOS: opts.Remote.Platform.OS, Binary: bin, SSHProgram: opts.Remote.SSHProgram, Env: opts.Env,
		Nonce: nonce, KeepaliveSec: start.KeepaliveSec, Stderr: opts.Stderr,
		ConnOptions: wslockremote.ConnOptions{Keepalive: budget, Clock: deps.Clock}, OnWorkerStart: deps.Started,
	})
	if err != nil {
		if deps.CacheMiss != nil {
			*deps.CacheMiss = miss
		}
		return lockError(opts.Stderr, 3, err)
	}
	defer sess.Close()
	if force := opts.lockRuntime().Force; force != nil {
		defer force.register(sess.forceStop)()
	}
	c := sess.Conn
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
	if opts.Remote.Probe {
		// No endpoint lookup or lock/HUD wake: probe has no queue or lease.
		wakes = newLockWakesSender(opts, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) { return nil })
	} else if deps.Wakes != nil {
		wakes = deps.Wakes(opts)
	} else {
		wakes = newLockWakes(opts, "")
	}
	defer wakes.close()
	wakes.bindProfile(profile)
	profileFingerprint := profile.IdentityFingerprint()
	var telemetry *lockRemoteTelemetryForwarder
	if remoteTelemetryRun(start) {
		telemetryFactory := deps.Telemetry
		if telemetryFactory == nil {
			telemetryFactory = func(profile string) *lockRemoteTelemetryForwarder {
				return newLockRemoteTelemetryForwarder(profile, opts.lockRuntime())
			}
		}
		telemetry = telemetryFactory(opts.Remote.Profile)
		defer telemetry.close()
	}
	daemonTuner := newLockRemoteTransferTuner(opts.Remote.Profile, opts.lockRuntime())
	tuner := wslockremote.TunerFor(profile.EffectiveCompression(), daemonTuner)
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

	fetches, cancelFetches := context.WithCancel(context.Background())
	defer cancelFetches()
	transfers, cancelTransfers := context.WithCancel(ctx)
	pushSync := deps.PushSyncDrivers
	if pushSync == nil {
		pushSync = wslockremote.PushSyncDrivers
	}
	var syncDrivers []wslockremote.SyncDriver
	var syncPlan wslockremote.SyncPlan
	// raceGate is nil for an ungated attempt; a race_group sibling asks for
	// the winner grant inside the sync stage, before any sync byte moves.
	raceGate := opts.raceGate()
	raceLost := false
	type transferResult struct {
		next  string
		err   error
		fetch *wslock.FetchStatus
	}
	completed := make(chan transferResult, 1)
	var active sync.WaitGroup
	defer func() { cancelTransfers(); _ = c.Close(); active.Wait() }()
	// Control writes may block behind data on a frozen SSH pipe. The single
	// ordered writer keeps the state router responsive to stop and watchdogs.
	writes := make(chan wslockremote.Control, 4)
	writeCtx, stopWrites := context.WithCancel(context.Background())
	writeDone := make(chan struct{})
	writeErrs := make(chan error, 1)
	sendControl := deps.SendControl
	if sendControl == nil {
		sendControl = (*wslockremote.Conn).SendControl
	}
	go func() {
		defer close(writeDone)
		for {
			select {
			case m := <-writes:
				if m.Type == wslockremote.ControlRun && ctx.Err() != nil {
					continue
				}
				if m.Type == wslockremote.ControlFinish && ctx.Err() != nil {
					m.FetchSucceeded = false
				}
				if err := sendControl(c, m); err != nil {
					select {
					case writeErrs <- err:
					default:
					}
					_ = c.Close()
					return
				}
			case <-writeCtx.Done():
				return
			}
		}
	}()
	defer func() { stopWrites(); _ = c.Close(); <-writeDone }()
	send := func(m wslockremote.Control) {
		select {
		case writes <- m:
		case <-writeDone:
		}
	}
	helloTimer := wslockremote.NewTimer(deps.Clock, budget)
	defer helloTimer.Stop()
	var helloDeadline <-chan time.Time = helloTimer.C()
	var stopTimer wslockremote.Timer
	var stopDeadline <-chan time.Time
	defer func() {
		if stopTimer != nil {
			stopTimer.Stop()
		}
	}()
	var heldLocal *localHoldProcess
	var localDone <-chan struct{}
	stopLocal := func() error {
		if heldLocal == nil {
			return nil
		}
		p := heldLocal
		heldLocal, localDone = nil, nil
		return p.stop()
	}
	phase := "hello"
	var helloFeatures []string
	guardNoticeEmitted := false
	emitGuardNoticeOnce := func(m wslockremote.Control) {
		if m.GuardReason != "" && !guardNoticeEmitted {
			text := formatGuardNotice(m.GuardReason, m.GuardProcess)
			wakes.notice(text)
			fmt.Fprintln(opts.Stderr, "ws-mcp lock: notice: "+text)
			guardNoticeEmitted = true
		}
	}
	stopped := false
	var localFailure error
	acquired := false
	remoteCancelled := false
	remoteOutcome := ""
	payloadCode := 0
	payloadNativeCode := 0
	payloadEnded := false
	fetchKnown := false
	resultRetainedSent := false
	fetchStatus := wslock.FetchStatus{State: wslock.FetchSkipped}
	result := func() string {
		if raceLost {
			// The sibling was cancelled at its winner gate after acquisition:
			// no sync, no payload, no fetch.
			return wslock.OutcomeCancelled
		}
		if localFailure != nil {
			return wslock.OutcomeFail
		}
		if remoteOutcome != "" {
			return remoteOutcome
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
		// A lost connection proves controller completion, not remote cleanup.
		// finish is idempotent and preserves an earlier terminal worker wake.
		if deps.RemoteStarted != nil && *deps.RemoteStarted {
			nativeCode := code
			if payloadEnded {
				nativeCode = payloadNativeCode
			}
			wakes.finish("canceled", result(), nativeCode, lockSignal(ctx))
		}
		if deps.FetchStatus != nil {
			*deps.FetchStatus = fetchStatus
		}
		if deps.Outcome != nil {
			*deps.Outcome = result()
		}
	}()
	// Join even on protocol or transport errors, before reporting the result
	// or closing a connection that still holds the remote lease.
	defer func() {
		if err := stopLocal(); err != nil {
			localFailure = err
			code = lockError(opts.Stderr, 3, err)
		}
	}()
	stopResult := func(m wslockremote.Control) int {
		code := lockStopCode(ctx)
		remoteCancelled = true
		if localFailure != nil {
			code = lockError(opts.Stderr, 3, localFailure)
		}
		m.State = "canceled"
		wakes.fetch(fetchStatus)
		wakes.result(result(), code, lockSignal(ctx))
		if deps.RemoteStarted != nil && !*deps.RemoteStarted {
			wakes.remoteNeverStarted("canceled")
			if deps.CleanupReported != nil {
				*deps.CleanupReported = true
			}
		} else {
			wakes.remote("canceled", m)
		}
		return code
	}
	stop := ctx.Done()
	for {
		select {
		case <-helloDeadline:
			return lockError(opts.Stderr, 3, errors.New("remote worker connection lost: hello timeout; check remote_bin_path and upgrade the remote worker"))
		case <-localDone:
			p := heldLocal
			heldLocal, localDone = nil, nil
			if p.err != nil {
				localFailure = p.err
				cancel(localFailure)
				continue
			}
			// Cancellation can close both channels in either order; it must
			// never be reported as a natural local exit or release via finish.
			if ctx.Err() != nil {
				continue
			}
			payloadCode, payloadNativeCode = p.code, p.code
			payloadEnded = true
			phase = "fetching"
			send(wslockremote.Control{Type: wslockremote.ControlFinish})
		case <-stop:
			if err := stopLocal(); err != nil {
				localFailure = err
				wakes.finish("canceled", wslock.OutcomeFail, 3, lockSignal(ctx))
				return lockError(opts.Stderr, 3, err)
			}
			stopped = true
			stop = nil
			helloDeadline = nil
			send(wslockremote.Control{Type: wslockremote.ControlCancel})
			if phase != "fetching" || start.Mode == wslockremote.ModeHold {
				stopTimer = wslockremote.NewTimer(deps.Clock, lockRemoteStopTimeout)
				stopDeadline = stopTimer.C()
			}
		case <-stopDeadline:
			return stopResult(wslockremote.Control{})
		case result := <-completed:
			if result.fetch != nil {
				fetchStatus = *result.fetch
				fetchKnown = true
				if fetchStatus.Error != "" {
					wakes.notice(fetchStatus.Error)
					lockError(opts.Stderr, 0, errors.New(fetchStatus.Error))
				}
				send(wslockremote.Control{Type: result.next, FetchSucceeded: result.next == wslockremote.ControlFinish &&
					!stopped && !remoteCancelled && ctx.Err() == nil && result.err == nil && remoteFetchSucceeded(start.Fetch, fetchStatus)})
				continue
			}
			var lostRace raceLostError
			if errors.As(result.err, &lostRace) {
				// Not a failure: cancel through the ordinary stop path, which
				// sends ControlCancel and releases the remote lease. The
				// cause is no lockStopped, so the stop code stays 1.
				raceLost = true
				text := lostRace.notice()
				wakes.notice(text)
				fmt.Fprintln(opts.Stderr, "ws-mcp lock: notice: "+strings.Join(strings.Fields(text), " "))
				cancel(lostRace)
				continue
			}
			if stopped || ctx.Err() != nil {
				continue
			}
			if result.err != nil {
				localFailure = result.err
				cancel(result.err)
				continue
			}
			send(wslockremote.Control{Type: result.next})
		case err := <-writeErrs:
			if start.Mode == wslockremote.ModeHold && !stopped {
				return lockError(opts.Stderr, 3, fmt.Errorf("remote worker connection lost: %w", err))
			}
			if phase == "fetching" && len(start.Fetch) > 0 {
				fetchStatus.State = wslock.FetchFailed
				fetchStatus.Error = fmt.Sprintf("remote fetch connection lost: %v", err)
				wakes.notice(fetchStatus.Error)
				lockError(opts.Stderr, 0, errors.New(fetchStatus.Error))
			}
			if payloadEnded {
				wakes.fetch(fetchStatus)
				if remoteOutcome == "" {
					remoteOutcome = wslock.OutcomeFromExit(payloadCode)
				}
				wakes.result(result(), payloadNativeCode, lockSignal(ctx))
				wakes.send("fetching")
				return payloadCode
			}
			if stopped {
				return stopResult(wslockremote.Control{})
			}
			return lockError(opts.Stderr, 3, fmt.Errorf("remote worker connection lost: %w", err))
		case m, ok := <-c.Controls():
			if !ok {
				if start.Mode == wslockremote.ModeHold && phase != "hello" && !stopped {
					return lost()
				}
				if !stopped && phase == "hello" && profile.RemoteBinPath == "" && deps.CacheMiss != nil {
					*deps.CacheMiss = true
					return 3
				}
				if phase == "fetching" && len(start.Fetch) > 0 {
					fetchStatus.State = wslock.FetchFailed
					fetchStatus.Error = fmt.Sprintf("remote fetch connection lost: %v", c.Err())
					wakes.notice(fetchStatus.Error)
					lockError(opts.Stderr, 0, errors.New(fetchStatus.Error))
				}
				if payloadEnded {
					wakes.fetch(fetchStatus)
					if remoteOutcome == "" {
						remoteOutcome = wslock.OutcomeFromExit(payloadCode)
					}
					wakes.result(result(), payloadNativeCode, lockSignal(ctx))
					wakes.send("fetching")
					return payloadCode
				}
				if stopped {
					return stopResult(wslockremote.Control{})
				}
				select {
				case werr := <-writeErrs:
					if werr != nil {
						return lockError(opts.Stderr, 3, fmt.Errorf("remote worker connection lost: %w", werr))
					}
				default:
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
				if start.Mode == wslockremote.ModeProbe {
					if err := requireRemoteFeature(m.Features, wslockremote.FeatureProbe); err != nil {
						return lockError(opts.Stderr, 3, err)
					}
				}
				if start.Mode == wslockremote.ModeHold {
					if err := requireRemoteFeature(m.Features, wslockremote.FeatureHold); err != nil {
						return lockError(opts.Stderr, 3, err)
					}
				}
				if start.TimeoutSec > 0 {
					if err := requireRemoteFeature(m.Features, wslockremote.FeatureDeadline); err != nil {
						return lockError(opts.Stderr, 3, err)
					}
				}
				if lockRemoteNeedsWave2aOptions(start) && !wslockremote.HasFeature(m.Features, wslockremote.FeatureWave2aOptions) {
					return lockError(opts.Stderr, 3, errors.New("remote worker lacks wave2a_options support (exclusive/priority/job_breakaway); upgrade remote_bin_path to a ws-mcp with the wave2a_options feature"))
				}
				if start.SyncMode == "ephemeral" || wslockremote.SyncNeedsV2(start.Sync, start.Excludes) {
					if err := requireRemoteFeature(m.Features, wslockremote.FeatureSyncV2); err != nil {
						return lockError(opts.Stderr, 3, err)
					}
				}
				if profile.EffectiveSyncDriver() != wslockremote.SyncDriverNone && !wslockremote.HasFeature(m.Features, wslockremote.FeatureSyncFile) {
					for _, rel := range start.Sync {
						info, err := os.Stat(filepath.Join(opts.Remote.Worktree, filepath.FromSlash(rel)))
						if err != nil {
							return lockError(opts.Stderr, 3, err)
						}
						if info.Mode().IsRegular() {
							return lockError(opts.Stderr, 3, fmt.Errorf("sync path %q requires sync_file support; upgrade remote_bin_path to a compatible ws-mcp", rel))
						}
					}
				}
				if err := checkWave2dRemoteFeatures(m, profile, start); err != nil {
					return lockError(opts.Stderr, 3, err)
				}
				notice, err := negotiateRemoteDiskGuard(m.Features, &start)
				if err != nil {
					return lockError(opts.Stderr, 3, err)
				}
				if notice != "" {
					wakes.notice(notice)
					fmt.Fprintln(opts.Stderr, "ws-mcp lock: notice: "+notice)
				}
				helloFeatures = append([]string(nil), m.Features...)
				if start.Mode != wslockremote.ModeHold && len(profile.RemoteEnv) > 0 {
					callerEnv, err := parseLockRemoteEnv(opts.Remote.EnvJSON, opts.Remote.Env)
					if err != nil {
						return lockError(opts.Stderr, 2, err)
					}
					start.Env = mergeLockRemoteEnv(profile.RemoteEnv, callerEnv, m.OS == "windows")
				}
				helloDeadline = nil
				helloTimer.Stop()
				if stopped {
					continue
				}
				phase = "queued"
				look := func() string {
					probe := opts.childRuntime().command(parent, "rsync")
					program, err := probe.Path, probe.Err
					if err != nil || !wslockremote.RsyncSupportsProtectedArgsEnv(program, opts.Env, opts.lockRuntime().Dir) {
						return ""
					}
					return program
				}
				if deps.LookRsync != nil {
					look = deps.LookRsync
				}
				rsync := ""
				hostedSync := opts.lockRuntime().HostedInHolder && start.Mode != wslockremote.ModeHold && start.Mode != wslockremote.ModeProbe
				if !hostedSync && start.Mode != wslockremote.ModeProbe {
					rsync = look()
				}
				syncDrivers, err = selectLockRemoteSyncDrivers(profile, start, m, rsync, hostedSync)
				if err != nil {
					return lockError(opts.Stderr, 3, err)
				}
				start.Transport = syncDrivers[0].Name()
				if start.Transport == wslockremote.SyncDriverRsync && opts.Executable == "" {
					return lockError(opts.Stderr, 3, errors.New("rsync transport requires an explicit runtime bridge executable"))
				}
				if wslockremote.HasFeature(m.Features, wslockremote.FeatureLaneFallback) {
					start.Features = append(start.Features, wslockremote.FeatureLaneFallback)
				}
				if start.Mode == "" || start.Mode == wslockremote.ModeRun {
					start.Features = append(start.Features, wslockremote.FeatureResultRetained)
					resultRetainedSent = true
				}
				if remoteTelemetryRun(start) {
					start.Features = append(start.Features, wslockremote.FeatureTelemetry)
				}
				if start.SymlinkPolicy != wslockremote.SymlinkPreserve && start.Transport == wslockremote.SyncDriverRsync &&
					(!wslockremote.HasFeature(m.Features, wslockremote.FeatureSyncV2) || !wslockremote.HasFeature(m.Features, wslockremote.FeatureSyncSftp)) {
					// Legacy rsync bypasses worker policy checks. Tar enforces the
					// send policy even when an older worker ignores the start field.
					syncDrivers, _ = wslockremote.SelectSyncDriver(wslockremote.SyncDriverTar, m, rsync)
					start.Transport = wslockremote.SyncDriverTar
				}
				syncPlan = wslockremote.SyncPlan{RemoteLinkRoots: wslockremote.RemoteLinkRoots(profile.RemoteLinks), SftpProgram: opts.Remote.SFTPProgram, LocalRoot: opts.Remote.Worktree, Dirs: start.Sync,
					Excludes: start.Excludes, SymlinkPolicy: start.SymlinkPolicy, SyncMode: start.SyncMode,
					Profile: profile, Env: opts.Env, SSHProgram: opts.Remote.SSHProgram, BridgeExe: opts.Executable,
					LocalRsync: rsync, Hello: m, Transport: router, StallTimeout: profile.Keepalive(), Tuner: tuner}
				if err := validateLockRemoteStartFrame(start); err != nil {
					return lockError(opts.Stderr, 2, err)
				}
				if deps.RemoteStarted != nil {
					*deps.RemoteStarted = true
				}
				send(start)
			case wslockremote.ControlNotice:
				if m.GuardReason != "" || strings.HasPrefix(m.Text, wslock.GuardReasonBlocked+":") || strings.HasPrefix(m.Text, wslock.GuardReasonTerminated+":") {
					guardNoticeEmitted = true
				}
				wakes.notice(m.Text)
				fmt.Fprintln(opts.Stderr, "ws-mcp lock: notice: "+strings.Join(strings.Fields(m.Text), " "))
			case wslockremote.ControlError:
				if m.Code == "hold_nesting" {
					return lockError(opts.Stderr, 2, errors.New(m.Text))
				}
				code := 3
				if m.Code == "protocol" && phase == "queued" {
					code = 2
				}
				return lockError(opts.Stderr, code, fmt.Errorf("remote worker %v: %s", m.Code, m.Text))
			case wslockremote.ControlState:
				if m.State == wslockremote.StateResultRetained {
					native, portable, ok := parseRemoteExitCode(m.Code)
					if !resultRetainedSent || (start.Mode != "" && start.Mode != wslockremote.ModeRun) ||
						phase != "fetching" || !payloadEnded || !fetchKnown || !ok ||
						int(native) != payloadNativeCode || portable != payloadCode ||
						!wslock.ValidOutcome(m.Outcome) || m.Outcome != remoteOutcome {
						return lockError(opts.Stderr, 3, fmt.Errorf("unexpected remote state %q after %q", m.State, phase))
					}
					emitGuardNoticeOnce(m)
					wakes.fetch(fetchStatus)
					wakes.result(remoteOutcome, payloadNativeCode, "")
					// This is controller completion, not cleanup proof: retain the
					// ControlState type while publishing the existing terminal event.
					m.State = "released"
					wakes.remote("released", m)
					return payloadCode
				}
				valid := m.State == "running" && phase == "queued" && start.Mode == wslockremote.ModeProbe ||
					m.State == "held" && phase == "queued" && start.Mode == wslockremote.ModeHold ||
					m.State == "queued" && phase == "queued" ||
					m.State == "syncing" && phase == "queued" && start.Mode != wslockremote.ModeHold && start.Mode != wslockremote.ModeProbe ||
					m.State == "running" && phase == "syncing" ||
					m.State == "fetching" && (phase == "running" || start.Mode == wslockremote.ModeHold && phase == "fetching" && payloadEnded) && start.Mode != wslockremote.ModeProbe
				if !valid {
					return lockError(opts.Stderr, 3, fmt.Errorf("unexpected remote state %q after %q", m.State, phase))
				}
				phase = m.State
				if m.State == "syncing" {
					acquired = true
				}
				if m.State == "held" {
					// Existing wake consumers understand running; held is wire-only.
					acquired = true
					running := m
					running.State = "running"
					wakes.remote("acquired", running)
					wakes.remote("running", running)
				} else {
					wakes.remote(m.State, m)
				}
				switch m.State {
				case "held":
					phase = "running"
					if stopped {
						continue
					}
					if m.HoldLeaseID == "" {
						return lockError(opts.Stderr, 3, errors.New("held state missing lease id"))
					}
					heldLocal = startLocalHold(ctx, opts, profile, m, deps)
					localDone = heldLocal.done
				case "syncing":
					syncPlan.RemoteWorkdir = m.WorkDir
					// A worker that promoted a concurrent incremental job reports the
					// private workdir above; drivers and WS_SYNC_MODE hooks follow it.
					if m.EffectiveSyncMode == wslockremote.SyncModeEphemeral {
						syncPlan.SyncMode = m.EffectiveSyncMode
					}
					if ctx.Err() != nil {
						continue
					}
					active.Add(1)
					go func() {
						defer active.Done()
						err, _ := runLockSyncStage(transfers, deps.Clock, start.Transport, func(syncCtx context.Context) error {
							if raceGate != nil {
								// Only a granted win may move sync bytes.
								if err := raceGate(syncCtx); err != nil {
									return err
								}
							}
							return pushSync(syncCtx, syncDrivers, syncPlan)
						})
						completed <- transferResult{next: wslockremote.ControlRun, err: err}
					}()
				case "running":
					if start.StdinOpen {
						go func() {
							ch := c.Channel(wslockremote.ChanStdin)
							_, _ = io.Copy(ch, opts.Stdin)
							_ = ch.CloseWrite()
						}()
					}
				case "fetching":
					if start.Mode == wslockremote.ModeHold && (stopped || localFailure != nil) {
						// Cancellation already owns release, even if a lease
						// timeout crossed it on the wire.
						continue
					}
					alreadyEnded := start.Mode == wslockremote.ModeHold && payloadEnded
					if native, portable, ok := parseRemoteExitCode(m.Code); ok && !alreadyEnded {
						payloadCode = portable
						payloadNativeCode = int(native)
						payloadEnded = true
					}
					if wslock.ValidOutcome(m.Outcome) {
						remoteOutcome = m.Outcome
					}
					if alreadyEnded {
						continue
					}
					if start.Mode == wslockremote.ModeHold {
						if err := stopLocal(); err != nil {
							localFailure = err
							wakes.finish("canceled", wslock.OutcomeFail, 3, lockSignal(ctx))
							return lockError(opts.Stderr, 3, err)
						}
						// The lease expired first. A stop during local drain
						// must not race this acknowledgement with ControlCancel.
						stop = nil
						send(wslockremote.Control{Type: wslockremote.ControlFinish})
						continue
					}
					if stopTimer != nil {
						stopTimer.Stop()
						stopDeadline = nil
					}
					active.Add(1)
					go func() {
						defer active.Done()
						filters := wslockremote.FetchFilters{Includes: profile.FetchIncludes, Excludes: profile.FetchExcludes}
						var status wslock.FetchStatus
						if !filters.Empty() && !wslockremote.HasFeature(helloFeatures, wslockremote.FeatureFetchFilter) {
							status = wslock.FetchStatus{State: wslock.FetchFailed, Error: requireRemoteFeature(helloFeatures, wslockremote.FeatureFetchFilter).Error()}
						} else {
							status = wslockremote.FetchPathsStatusWithOptions(fetches, router, opts.Remote.Worktree, start.Fetch, wslockremote.FetchOptions{Dest: opts.Remote.FetchDest, Filters: filters, Tuner: tuner, Features: helloFeatures})
						}
						completed <- transferResult{next: wslockremote.ControlFinish, fetch: &status}
					}()
				}
			case wslockremote.ControlExit:
				emitGuardNoticeOnce(m)
				if !stopped && phase == "queued" && m.GuardReason == wslock.GuardReasonBlocked && (start.Mode == wslockremote.ModeHold || start.Mode != wslockremote.ModeProbe && !sess.SSHFailed()) {
					remoteOutcome = wslock.OutcomeFail
					m.State = "released"
					if start.Mode != wslockremote.ModeHold {
						wakes.fetch(fetchStatus)
					}
					wakes.result(remoteOutcome, wslock.GuardBlockedExitCode, "")
					wakes.remote("released", m)
					return wslock.GuardBlockedExitCode
				}
				if start.Mode == wslockremote.ModeProbe {
					if phase != "running" && !stopped && !(phase == "queued" && m.GuardReason == wslock.GuardReasonBlocked) {
						return lockError(opts.Stderr, 3, errors.New("probe exit before running"))
					}
					_, portable, ok := parseRemoteExitCode(m.Code)
					if !ok || !wslock.ValidOutcome(m.Outcome) {
						return lockError(opts.Stderr, 3, errors.New("invalid probe result"))
					}
					remoteOutcome = m.Outcome
					emitGuardNoticeOnce(m)
					wakes.result(remoteOutcome, portable, "")
					m.State = "released"
					wakes.remote("released", m)
					if deps.ProbeResult != nil {
						*deps.ProbeResult = wslockremote.ProbeResult{GuardReason: m.GuardReason, GuardProcess: m.GuardProcess, Outcome: m.Outcome, Code: portable, CircuitBreaker: m.CircuitBreaker, CPUPercent: m.CPUPercent, WindowSec: float64(m.WindowSec), ElapsedMs: m.ElapsedMs}
					}
					return portable
				}
				if start.Mode == wslockremote.ModeHold {
					if err := stopLocal(); err != nil {
						localFailure = err
						return lockError(opts.Stderr, 3, err)
					}
					if localFailure != nil {
						return stopResult(m)
					}
					m.State = "released"
					if m.Outcome == wslock.OutcomeTimeout {
						remoteOutcome = wslock.OutcomeTimeout
						wakes.result(remoteOutcome, wslock.TimeoutExitCode, "")
						wakes.remote("released", m)
						return wslock.TimeoutExitCode
					}
					if stopped || ctx.Err() != nil {
						return stopResult(m)
					}
					if !payloadEnded {
						return lockError(opts.Stderr, 3, errors.New("remote hold lease ended before local command"))
					}
					if !stopped {
						remoteOutcome = wslock.OutcomeFromExit(payloadCode)
						wakes.result(remoteOutcome, payloadNativeCode, "")
						wakes.remote("released", m)
						return payloadCode
					}
				}
				if !stopped && sess.SSHFailed() {
					return lost()
				}
				if !stopped && phase != "fetching" {
					return lockError(opts.Stderr, 3, errors.New("remote exit before fetch completed"))
				}
				if m.Outcome != "" && wslock.ValidOutcome(m.Outcome) {
					remoteOutcome = m.Outcome
				}
				if m.Signal == "canceled" || stopped && (remoteOutcome == "" || remoteOutcome == wslock.OutcomeStopped || remoteOutcome == wslock.OutcomeCancelled) {
					return stopResult(m)
				}
				native, portable, ok := parseRemoteExitCode(m.Code)
				if !ok {
					return lockError(opts.Stderr, 3, errors.New("invalid remote exit code"))
				}
				m.State = "released"
				if remoteOutcome == "" {
					remoteOutcome = wslock.OutcomeFromExit(portable)
				}
				wakes.fetch(fetchStatus)
				wakes.result(remoteOutcome, int(native), "")
				wakes.remote("released", m)
				return portable
			case wslockremote.ControlTelemetry:
				if telemetry != nil && m.Telemetry != nil {
					m.Telemetry.ProfileFingerprint = profileFingerprint
					telemetry.offer(m.Telemetry)
				}
			default:
				return lockError(opts.Stderr, 3, fmt.Errorf("unexpected remote control %q", m.Type))
			}
		}
	}
}

func noticeHostedLockSyncDriver(opts lockControllerOptions, profile wslockremote.Profile) {
	if !opts.lockRuntime().HostedInHolder || opts.Remote.Hold || opts.Remote.Probe || profile.SyncDriver == "" || profile.SyncDriver == wslockremote.SyncDriverTar {
		return
	}
	fmt.Fprintf(opts.Stderr, "ws-mcp lock: notice: hosted lock runs use the tar sync transport; profile sync_driver %q applies to the CLI\n", profile.SyncDriver)
}

func noticeLockRemoteEmptySync(opts lockControllerOptions) {
	if opts.Remote.Hold || opts.Remote.Probe || opts.Stderr == nil {
		return
	}
	if notice, err := wslockremote.CheckSyncSelection(opts.Remote.SyncMode, opts.Remote.Sync); err == nil && notice != "" {
		fmt.Fprintln(opts.Stderr, "ws-mcp lock: notice: "+notice)
	}
}

func selectLockRemoteSyncDrivers(profile wslockremote.Profile, start wslockremote.Control, hello wslockremote.Control, rsync string, hosted bool) ([]wslockremote.SyncDriver, error) {
	driver := profile.EffectiveSyncDriver()
	if start.Mode == wslockremote.ModeHold || start.Mode == wslockremote.ModeProbe {
		driver = wslockremote.SyncDriverNone
	} else if hosted {
		driver = wslockremote.SyncDriverTar
	}
	return wslockremote.SelectSyncDriverWithCompression(driver, hello, rsync, profile.EffectiveCompression())
}

func lockRemoteNeedsWave2aOptions(s wslockremote.Control) bool {
	return s.Exclusive || s.Priority == wslock.PriorityUser || s.JobBreakaway
}

func parseRemoteExitCode(raw any) (native int64, portable int, ok bool) {
	f, isFloat := raw.(float64)
	if !isFloat || !(f >= math.MinInt32 && f <= math.MaxUint32) || math.Trunc(f) != f {
		return 0, 0, false
	}
	native = int64(f)
	if native >= 0 && native <= 255 {
		return native, int(native), true
	}
	return native, 1, true
}
