package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

type remoteWorkerError struct {
	code string
	err  error
}

// remoteFenceNotFoundCode is emitted only when Lock.Fence itself proves the
// requested attempt absent via wslock.ErrAttemptNotFound. Generic ENOENT
// from a raced record load or a domain probe joined with ErrDomainNotEmpty
// never earns this code; those keep their existing codes via remoteLockCode.
// The dashboard maps it back to wslockremote.ErrFenceNotFound; transport and
// setup failures keep their existing codes.
const remoteFenceNotFoundCode = "fence_not_found"

// fenceAbsentProof reports whether err is the positive absent-attempt proof
// from Lock.Fence — never a bare os.ErrNotExist match.
func fenceAbsentProof(err error) bool {
	return errors.Is(err, wslock.ErrAttemptNotFound)
}

func (e remoteWorkerError) Error() string { return e.err.Error() }
func (e remoteWorkerError) Unwrap() error { return e.err }

func remoteError(c *wslockremote.Conn, code string, err error) {
	control := wslockremote.Control{Type: wslockremote.ControlError, Code: code, Text: err.Error()}
	var disk remoteDiskGuardError
	if errors.As(err, &disk) {
		control = disk.control
	}
	// Keep diagnostic controls below the frame bound even for noisy OS errors.
	if len(control.Text) > 8000 {
		control.Text = control.Text[:8000]
	}
	if len(control.Error) > 8000 {
		control.Error = control.Error[:8000]
	}
	_ = c.SendControl(control)
}

func lockRemoteWorkerMain(argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return lockRemoteWorkerWithClock(argv, stdin, stdout, stderr, nil, 0)
}

// clock/budget are injected only by the self-exec test fixture. Production
// silence budgets come from the command flag and the optional start override.
func lockRemoteWorkerWithClock(argv []string, stdin io.Reader, stdout, stderr io.Writer, clock wslockremote.Clock, testBudget time.Duration) int {
	return lockRemoteWorkerWithDeps(argv, stdin, stdout, stderr, clock, testBudget, remoteGuardDeps{})
}

func lockRemoteWorkerWithDeps(argv []string, stdin io.Reader, stdout, stderr io.Writer, clock wslockremote.Clock, testBudget time.Duration, guard remoteGuardDeps) int {
	fs := flag.NewFlagSet("lock-remote-worker", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var nonceText, root, profile string
	var seconds int
	var listenLoopback bool
	var acceptTTL time.Duration
	fs.BoolVar(&listenLoopback, "listen-loopback", false, "accept control on loopback TCP")
	fs.DurationVar(&acceptTTL, "accept-ttl", defaultTunnelAcceptTTL, "loopback accept timeout")
	fs.StringVar(&nonceText, "nonce", "", "session nonce")
	fs.IntVar(&seconds, "keepalive", 60, "silence budget in seconds")
	fs.StringVar(&root, "lock-root", "", "")
	fs.StringVar(&profile, "profile-file", "", "")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	nonce, err := wslockremote.ParseNonce(nonceText)
	if err != nil || fs.NArg() != 0 || seconds <= 0 || seconds > 86400 || listenLoopback && (acceptTTL <= 0 || acceptTTL > maxTunnelAcceptTTL) {
		fmt.Fprintln(stderr, "invalid remote worker arguments")
		return 2
	}
	budget := time.Duration(seconds) * time.Second
	if testBudget > 0 {
		budget = testBudget
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stops := make(chan os.Signal, 1)
	signal.Notify(stops, lockStopSignals()...)
	defer signal.Stop(stops)
	go func() {
		select {
		case <-stops:
			cancel()
		case <-ctx.Done():
		}
	}()
	controlInput, controlOutput := stdin, stdout
	if listenLoopback {
		tunnelConn, err := acceptLoopbackTunnel(ctx, stdout, acceptTTL)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		defer tunnelConn.Close()
		controlInput, controlOutput = tunnelConn, tunnelConn
	} else {
		controlInput, controlOutput, err = remoteWorkerStdio(stdin, stdout)
		if err != nil {
			fmt.Fprintln(stderr, "remote worker stdio:", err)
			return 1
		}
	}
	c := wslockremote.NewConn(controlInput, controlOutput, nonce, wslockremote.ConnOptions{Keepalive: budget, Clock: clock})
	defer c.Close()
	if err = c.Start(context.Background()); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	go func() {
		select {
		case <-c.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	if err = c.SendControl(wslockremote.Control{Type: wslockremote.ControlHello, Version: wslockremote.ProtocolVersion, Release: version, OS: runtime.GOOS, Arch: runtime.GOARCH, Features: remoteWorkerFeatures(runtime.GOOS), HasRsync: wslockremote.RemoteHasRsync(runtime.GOOS, wslockremote.LookRsync)}); err != nil {
		return 1
	}
	var start wslockremote.Control
	for {
		select {
		case <-ctx.Done():
			return remoteCanceled(c)
		case req, ok := <-c.Controls():
			if !ok {
				return remoteCanceled(c)
			}
			if req.Type == wslockremote.ControlOpen {
				remoteReset(c, req, "open before start")
				continue
			}
			start = req
		}
		break
	}
	if start.Type == wslockremote.ControlCancel {
		return remoteCanceled(c)
	}
	if start.Type != wslockremote.ControlStart && start.Type != wslockremote.ControlFence && start.Type != wslockremote.ControlSnapshot {
		remoteError(c, "protocol", errors.New("expected start, fence, or snapshot"))
		return 1
	}
	sendNotice := func(text string) {
		if text != "" {
			_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlNotice, Text: text})
		}
	}
	var guardTripped atomic.Bool
	if start.Type == wslockremote.ControlStart {
		if err = wslockremote.ValidateStart(&start); err != nil {
			remoteError(c, "protocol", err)
			return 1
		}
		sendNotice(remotePriorPruneNotice(start.RemoteRoot))
		sendNotice(remoteEntryFreeSpaceNotice(start.RemoteRoot, start.WarnFreeBytes, guard.availableBytes()))
		if err := checkRemoteDiskGuard(start, "entry", guard.availableBytes()); err != nil {
			remoteError(c, "disk_guard", err)
			return 1
		}
	}
	if start.Type == wslockremote.ControlStart {
		if start.KeepaliveSec > 0 {
			_ = c.SetKeepalive(time.Duration(start.KeepaliveSec) * time.Second)
		}
		matched, notice, err := checkRemoteGuard(start.RemoteRoot, start.GuardProcesses, start.GuardProcessGlobs, start.GuardOverrideFile, guard)
		sendNotice(notice)
		if err != nil {
			remoteError(c, "guard", err)
			return 1
		}
		if matched != "" {
			guardTripped.Store(true)
			sendGuardBlocked(c, nil, matched)
			return 0
		}
	}
	if start.Type == wslockremote.ControlStart && start.Mode == wslockremote.ModeProbe {
		return runRemoteProbe(ctx, c, start, remoteProbeDeps{DeadlineClock: clock, Guard: guard, SkipPreflightGuard: true, LockRoot: root})
	}
	if root == "" {
		root, err = wslock.Root()
		if err != nil {
			remoteError(c, "lock", err)
			return 1
		}
	}
	if start.Type != wslockremote.ControlStart {
		return remoteInspect(ctx, c, root, start)
	}
	admission, err := remoteWorkspaceAdmission(start)
	if err != nil {
		remoteError(c, "layout", err)
		return 1
	}
	defer admission.Close()
	defer func() {
		if !guardTripped.Load() {
			startRemotePrune(start, root, stderr)
		}
	}()
	common, work, err := remoteLayout(start)
	if err != nil {
		remoteError(c, "layout", err)
		return 1
	}
	if start.SyncMode == "ephemeral" {
		defer func() {
			if err := removeRemoteEphemeral(start, work); err != nil {
				fmt.Fprintf(stderr, "ephemeral cleanup notice: %v\n", err)
			}
		}()
	}
	// Registered before session/touch defers so the claim outlives joined
	// transfers and fetch, and promoted cleanup cannot race them.
	var claim *remoteWorkspaceClaim
	var promotedWork string
	defer func() {
		claim.release()
		if promotedWork != "" {
			if err := removeRemoteEphemeral(start, promotedWork); err != nil {
				fmt.Fprintf(stderr, "ephemeral cleanup notice: %v\n", err)
			}
		}
	}()
	if err := remoteWorkspaceTouch(start, time.Now()); err != nil {
		fmt.Fprintf(stderr, "workspace last-use notice: %v\n", err)
	}
	if start.Mode == wslockremote.ModeHold {
		return runRemoteHold(ctx, cancel, c, start, root, profile, stderr, clock, admission, guard, &guardTripped)
	}
	endTouched := false
	touchEnd := func() {
		if endTouched {
			return
		}
		endTouched = true
		if err := remoteWorkspaceTouch(start, time.Now()); err != nil {
			fmt.Fprintf(stderr, "workspace last-use notice: %v\n", err)
		}
	}
	defer touchEnd()
	env := remoteEnv(os.Environ(), start.Env, start.RemoteRoot, common, work)
	payload := start.Argv
	if start.Shell != "" {
		payload, err = execjob.ShellArgv(start.Shell, env)
		if err != nil {
			remoteError(c, "payload", err)
			return 1
		}
	}
	self, err := os.Executable()
	if err != nil {
		remoteError(c, "payload", err)
		return 1
	}
	cwd := work
	if start.Cwd != "" {
		cwd = filepath.Join(work, filepath.FromSlash(start.Cwd))
	}
	// The cwd may be supplied by sync after the supervisor starts. This tiny
	// contained adapter changes directory only after its supervisor gate opens.
	argvPayload := append([]string{self, "lock-remote-payload", work, cwd, "--"}, payload...)
	input, writer, err := os.Pipe()
	if err != nil {
		remoteError(c, "payload", err)
		return 1
	}
	defer input.Close()
	defer writer.Close()
	inputDone := make(chan struct{})
	if start.StdinOpen {
		go func() {
			defer close(inputDone)
			_, _ = io.Copy(writer, c.Channel(wslockremote.ChanStdin))
			_ = writer.Close()
		}()
	} else {
		_ = writer.Close()
		close(inputDone)
	}
	outReader, outWriter, err := os.Pipe()
	if err != nil {
		remoteError(c, "payload", err)
		return 1
	}
	defer outWriter.Close()
	errReader, errWriter, err := os.Pipe()
	if err != nil {
		_ = outReader.Close()
		remoteError(c, "payload", err)
		return 1
	}
	defer errWriter.Close()
	outputDone := make(chan struct{}, 2)
	pump := func(reader *os.File, id uint32) {
		defer func() { _ = reader.Close(); outputDone <- struct{}{} }()
		ch := c.Channel(id)
		_, _ = io.Copy(ch, reader)
		_ = ch.CloseWrite()
	}
	go pump(outReader, wslockremote.ChanStdout)
	go pump(errReader, wslockremote.ChanStderr)
	var failure error
	checkDisk := func(stage string) error {
		err := checkRemoteDiskGuard(start, stage, guard.availableBytes())
		if err != nil && failure == nil {
			// Keep the admission refusal even if watchdog/fence cleanup also fails.
			failure = err
		}
		return err
	}
	var caches *remoteSharedCacheSet
	var cachePayloadEnv string
	defer func() {
		if err := caches.Release(); err != nil {
			fmt.Fprintf(stderr, "shared cache release notice: %v\n", err)
		}
	}()
	session := newRemoteRun(ctx, c, start, work, cancel, root)
	var postFetchWorkspace remotePostFetchWorkspace
	var postFetchCaptureErr error
	session.preSyncCheck = func() error {
		matched, notice, err := checkRemoteGuard(start.RemoteRoot, start.GuardProcesses, start.GuardProcessGlobs, start.GuardOverrideFile, guard)
		sendNotice(notice)
		if err != nil {
			return remoteWorkerError{"guard", err}
		}
		if matched != "" {
			guardTripped.Store(true)
			session.setGuard(wslock.GuardReasonBlocked, matched)
			_ = c.SendControl(guardNoticeControl(wslock.GuardReasonBlocked, matched))
			return remoteGuardBlockedError{process: matched}
		}
		if err := checkDisk("post-queue"); err != nil {
			return err
		}
		var cacheErr error
		caches, cacheErr = acquireRemoteSharedCaches(start, root, true, sendNotice)
		if cacheErr != nil {
			return remoteWorkerError{"shared_cache", cacheErr}
		}
		session.mu.Lock()
		breakaway := session.jobBreakaway || start.JobBreakaway
		session.mu.Unlock()
		if err := caches.CheckBreakaway(breakaway); err != nil {
			return remoteWorkerError{"shared_cache", err}
		}
		cachePayloadEnv, cacheErr = caches.PayloadEnv(start.RemoteRoot, root)
		if cacheErr != nil {
			return remoteWorkerError{"shared_cache", cacheErr}
		}
		return nil
	}
	session.postSyncCheck = func() error {
		return checkDisk("post-sync")
	}
	session.claimWorkspace = func() error {
		// Hold and probe return above; explicit ephemeral never touches claims.
		if start.SyncMode == wslockremote.SyncModeEphemeral {
			return nil
		}
		session.mu.Lock()
		breakaway := runtime.GOOS == "windows" && (session.jobBreakaway || start.JobBreakaway)
		session.mu.Unlock()
		var notice string
		claim, notice = acquireRemoteWorkspaceClaim(start, breakaway)
		if notice == "" {
			if remotePostFetchEnabled(start) {
				postFetchWorkspace, postFetchCaptureErr = captureRemotePostFetchWorkspace(start, work, claim)
			}
			return nil
		}
		promoted := start
		promoted.SyncMode = wslockremote.SyncModeEphemeral
		_, dir, err := remoteLayout(promoted)
		if err != nil {
			return remoteWorkerError{"layout", err}
		}
		promotedWork = dir
		session.setWork(dir)
		session.mu.Lock()
		session.effectiveSyncMode = wslockremote.SyncModeEphemeral
		session.mu.Unlock()
		sendNotice(notice)
		return nil
	}
	session.beforeGate = func() { claim.releaseProbe() }
	session.prepare = func() error {
		work := session.workDir()
		cwd := work
		if start.Cwd != "" {
			cwd = filepath.Join(work, filepath.FromSlash(start.Cwd))
		}
		env := remoteEnv(os.Environ(), start.Env, start.RemoteRoot, common, work)
		if err := caches.Recheck(); err != nil {
			return err
		}
		if err := setupRemoteLinks(work, start.RemoteLinks); err != nil {
			return err
		}
		if err := remotePayloadCwd(work, cwd); err != nil {
			return err
		}
		return remotePayloadExecutable(payload[0], cwd, env)
	}
	defer session.close()
	opts := lockControllerOptions{DisableLaneFallback: !wslockremote.HasFeature(start.Features, wslockremote.FeatureLaneFallback), MaxCPUCount: start.MaxCPUCount, Workspace: remoteWorkspaceIdentity(start), Lane: start.Lane, Domain: start.Domain, ETA: start.ETA, Priority: start.Priority, Owner: start.Owner, Exclusive: start.Exclusive, JobBreakaway: start.JobBreakaway, LockRoot: root, ProfileFile: profile, Executable: self,
		clock: clock, Timeout: time.Duration(start.TimeoutSec) * time.Second, Payload: argvPayload, Cwd: work, Env: env, Stdin: input, Stdout: outWriter, Stderr: errWriter}
	hooks := session.hooks()
	hooks.RetainResult = wslockremote.HasFeature(start.Features, wslockremote.FeatureResultRetained)
	var retainedCause error
	hooks.ResultRetained = func(err error) { retainedCause = err }
	hooks.StartPayload = func(p *wslock.StartGatePayload) {
		if p.Env == nil {
			p.Env = make(map[string]string)
		}
		if cachePayloadEnv != "" {
			p.Env[remotePayloadSharedCachesEnv] = cachePayloadEnv
		}
		if promotedWork != "" {
			cwd := promotedWork
			if start.Cwd != "" {
				cwd = filepath.Join(promotedWork, filepath.FromSlash(start.Cwd))
			}
			p.Env["WS_SYS_LOCK_WORK_DIR"] = promotedWork
			p.Env[remotePayloadRootEnv] = promotedWork
			p.Env[remotePayloadCwdEnv] = cwd
		} else if claim != nil {
			p.Env[remotePayloadLockEnv] = claim.payloadLock
		}
	}
	stopTelemetry := func() {}
	defer func() { stopTelemetry() }()
	beforeRun := hooks.BeforeRun
	hooks.BeforeRun = func(syncCtx context.Context) error {
		if err := beforeRun(syncCtx); err != nil {
			return err
		}
		if err := syncCtx.Err(); err != nil {
			return err
		}
		// The sync guard ends before admission. Telemetry lives through execution.
		stopTelemetry = startRemoteWorkerTelemetry(ctx, c, start, root, clock)
		return nil
	}
	hooks.Diagnostic = stderr
	if len(start.GuardProcesses) > 0 || len(start.GuardProcessGlobs) > 0 {
		hooks.StartGuard = func(watchCtx context.Context, domain wslock.Domain) (<-chan string, func()) {
			return startRemoteGuardWatcher(watchCtx, start.RemoteRoot, start.GuardProcesses, start.GuardProcessGlobs, start.GuardOverrideFile, guardDomainDeps(guard, domain), sendNotice)
		}
		hooks.OnGuardTerminated = func(proc string) {
			guardTripped.Store(true)
			session.setGuard(wslock.GuardReasonTerminated, proc)
			_ = c.SendControl(guardNoticeControl(wslock.GuardReasonTerminated, proc))
		}
	}
	event := hooks.Event
	hooks.Event = func(e wslock.Event) {
		if e.Kind == "Published:waiting" {
			_ = admission.Close()
		}
		if event != nil {
			event(e)
		}
	}
	afterFence := hooks.AfterFence
	hooks.AfterFence = func(ctx context.Context, code int, outcome string) error {
		stopTelemetry()
		defer touchEnd()
		if afterFence != nil {
			return afterFence(ctx, code, outcome)
		}
		return nil
	}
	// Parent write ends close only once the payload holds its own copies, so
	// pumps see EOF when it exits. Windows creates the payload at Admit; earlier
	// closes would hand it invalid handles. Pre-admission exits close below.
	hooks.Admitted = func() {
		_ = outWriter.Close()
		_ = errWriter.Close()
	}
	hooks.Notice = func(text string) {
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlNotice, Text: text})
	}
	hooks.Fail = func(_ int, err error) {
		// Preserve the first error even if cleanup also fails. Report it after
		// cleanup so a blocked control write cannot hold a slot past expiry.
		if failure == nil {
			failure = err
		}
	}
	code := runLockControllerCore(ctx, opts, nil, hooks)
	if remotePostFetchEnabled(start) && start.SyncMode != wslockremote.SyncModeEphemeral && promotedWork == "" {
		preserve := errors.Join(postFetchCaptureErr, session.postFetchPreserveReason(failure, retainedCause))
		if preserve == nil {
			preserve = cleanupRemotePostFetch(ctx, start, root, claim, postFetchWorkspace, remotePostFetchDeps{
				Check: func() error { return session.postFetchPreserveReason(failure, retainedCause) },
			})
		}
		if preserve != nil {
			text := "post-fetch cleanup preserved workspace: " + preserve.Error()
			sendNotice(text)
			fmt.Fprintln(stderr, text)
		}
	}
	if failure != nil {
		name := remoteLockCode(failure)
		var typed remoteWorkerError
		if errors.As(failure, &typed) {
			name = typed.code
		}
		remoteError(c, name, failure)
	}
	stopTelemetry()
	_ = outWriter.Close()
	_ = errWriter.Close()
	if failure != nil || ctx.Err() != nil {
		_ = outReader.Close()
		_ = errReader.Close()
		c.Channel(wslockremote.ChanStdout).Reset("worker failed")
		c.Channel(wslockremote.ChanStderr).Reset("worker failed")
	}
	<-outputDone
	<-outputDone
	_ = writer.Close()
	// Reset wakes an input pump still waiting for a controller EOF.
	if start.StdinOpen {
		c.Channel(wslockremote.ChanStdin).Reset("payload stdin closed")
	}
	<-inputDone
	if failure != nil || session.hasProtocolFailure() {
		return 1
	}
	if retainedCause != nil {
		if ctx.Err() != nil {
			remoteError(c, remoteLockCode(retainedCause), retainedCause)
			return 1
		}
		_ = c.SendControl(session.stateControl(wslockremote.StateResultRetained, code, session.outcome))
		return 0
	}
	if ctx.Err() != nil && !session.guardTerminated() {
		return remoteCanceled(c)
	}
	_ = c.SendControl(session.exitControl(code))
	return 0
}

func remoteCanceled(c *wslockremote.Conn) int {
	_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlExit, Code: -1, Signal: "canceled", Outcome: wslock.OutcomeCancelled})
	return 0
}

func remoteInspect(ctx context.Context, c *wslockremote.Conn, root string, req wslockremote.Control) int {
	if req.Type == wslockremote.ControlSnapshot {
		raw, err := remoteSnapshot(ctx, root, req.Lane)
		if err != nil {
			remoteError(c, remoteLockCode(err), err)
			return 1
		}
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, Lanes: raw})
		return 0
	}
	lane, err := wslock.NormalizeLane(req.Lane)
	if err != nil {
		remoteError(c, "protocol", err)
		return 1
	}
	if req.Attempt == "" {
		remoteError(c, "protocol", errors.New("missing fence attempt"))
		return 1
	}
	dir, _ := wslock.LaneDir(root, lane)
	l, err := wslock.New(dir, wslock.Options{})
	if err != nil {
		remoteError(c, remoteLockCode(err), err)
		return 1
	}
	defer l.Close()
	if err = l.Fence(ctx, req.Attempt); err != nil {
		if fenceAbsentProof(err) {
			remoteError(c, remoteFenceNotFoundCode, err)
		} else {
			remoteError(c, remoteLockCode(err), err)
		}
		return 1
	}
	_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlFenced})
	return 0
}

// This adapter stays inside the supervisor's domain. Recheck cwd after sync;
// a previous run or new sync must never redirect cwd through a symlink.
func lockRemotePayloadMain(argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(argv) < 4 || argv[2] != "--" {
		return 126
	}
	root, cwd := argv[0], argv[1]
	payloadRoot, payloadCwd := os.Getenv(remotePayloadRootEnv), os.Getenv(remotePayloadCwdEnv)
	if (payloadRoot == "") != (payloadCwd == "") {
		fmt.Fprintln(stderr, "remote payload root and cwd overrides must both be set")
		return 126
	}
	if payloadRoot != "" {
		root, cwd = payloadRoot, payloadCwd
	}
	var claim *os.File
	if path := os.Getenv(remotePayloadLockEnv); path != "" {
		var err error
		claim, err = remoteClaimLock(path, true)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 126
		}
		defer claim.Close()
	}
	caches, cacheErr := remoteSharedCachePayloadLeases(os.Getenv(remotePayloadSharedCachesEnv))
	if cacheErr != nil {
		fmt.Fprintln(stderr, cacheErr)
		return 126
	}
	defer func() {
		if err := caches.Release(); err != nil {
			fmt.Fprintf(stderr, "shared cache release notice: %v\n", err)
		}
	}()
	if err := remotePayloadCwd(root, cwd); err != nil {
		fmt.Fprintln(stderr, err)
		return 126
	}
	cmd := wsexec.HideWindow(exec.Command(argv[3], argv[4:]...))
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = cwd, stdin, stdout, stderr
	cmd.Env = remoteWithoutPayloadPrivateEnv(os.Environ())
	if claim != nil {
		remotePayloadInheritClaim(cmd, claim)
	}
	remoteSharedCacheInherit(cmd, caches.leases)
	err := cmd.Run()
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return remotePayloadExit(exit.ProcessState)
	}
	fmt.Fprintln(stderr, err)
	return 126
}
