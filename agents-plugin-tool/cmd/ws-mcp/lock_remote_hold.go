package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// The remote supervisor remains behind its gate for the entire lease. Keeping
// the normal domain makes peer fencing and crash recovery identical to run.
func runRemoteHold(ctx context.Context, cancel context.CancelFunc, c *wslockremote.Conn, start wslockremote.Control, root, profile string, diagnostic io.Writer, clock wslockremote.Clock, admission *flock.Flock, guard remoteGuardDeps, guardTripped *atomic.Bool) int {
	var caches *remoteSharedCacheSet
	defer func() {
		if err := caches.Release(); err != nil {
			fmt.Fprintf(diagnostic, "shared cache release notice: %v\n", err)
		}
	}()
	r := newRemoteRun(ctx, c, start, "", cancel, root)
	defer r.close()
	hooks := r.hooks()
	hooks.Diagnostic = diagnostic
	event := hooks.Event
	hooks.Event = func(e wslock.Event) {
		if e.Kind == "Published:waiting" {
			_ = admission.Close()
		}
		if event != nil {
			event(e)
		}
	}
	var failure error
	hooks.Fail = func(_ int, err error) {
		if failure == nil {
			failure = err
		}
	}
	hooks.Notice = func(text string) {
		if text == "" {
			return
		}
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlNotice, Text: text})
	}
	hooks.Hold = func(ctx context.Context) (int, string) {
		matched, notice, err := checkRemoteGuard(start.RemoteRoot, start.GuardProcesses, start.GuardProcessGlobs, start.GuardOverrideFile, guard)
		hooks.Notice(notice)
		if err != nil {
			failure = remoteWorkerError{"guard", err}
			return 1, wslock.OutcomeFail
		}
		if matched != "" {
			guardTripped.Store(true)
			r.setGuard(wslock.GuardReasonBlocked, matched)
			_ = c.SendControl(guardNoticeControl(wslock.GuardReasonBlocked, matched))
			return wslock.GuardBlockedExitCode, wslock.OutcomeFail
		}
		if err := checkRemoteDiskGuard(start, "post-queue", guard.availableBytes()); err != nil {
			failure = err
			return 1, wslock.OutcomeFail
		}
		caches, err = acquireRemoteSharedCaches(start, root, true, hooks.Notice)
		if err != nil {
			failure = remoteWorkerError{"shared_cache", err}
			return 1, wslock.OutcomeFail
		}
		defer func() {
			if err := remoteWorkspaceTouch(start, time.Now()); err != nil {
				fmt.Fprintf(diagnostic, "workspace last-use notice: %v\n", err)
			}
		}()
		var deadline <-chan time.Time
		if start.TimeoutSec > 0 {
			timer := wslockremote.NewTimer(clock, time.Duration(start.TimeoutSec)*time.Second)
			defer timer.Stop()
			deadline = timer.C()
		}
		r.mu.Lock()
		r.phase = "held"
		r.mu.Unlock()
		if err := c.SendControl(r.stateControl("held", nil, "")); err != nil {
			return -1, wslock.OutcomeCancelled
		}
		select {
		case <-r.finish:
			return 0, wslock.OutcomePass
		case <-ctx.Done():
			return -1, wslock.OutcomeStopped
		case <-deadline:
			// Keep the remote lease held while the controller fences and reaps
			// the local hold process tree, then finish on ControlFinish.
			r.mu.Lock()
			if r.phase != "held" {
				r.mu.Unlock()
				select {
				case <-r.finish:
					return 0, wslock.OutcomePass
				case <-ctx.Done():
					return -1, wslock.OutcomeStopped
				}
			}
			r.phase = "fetching"
			r.mu.Unlock()
			if err := c.SendControl(r.stateControl("fetching", wslock.TimeoutExitCode, wslock.OutcomeTimeout)); err != nil {
				return -1, wslock.OutcomeCancelled
			}
			select {
			case <-r.finish:
				return wslock.TimeoutExitCode, wslock.OutcomeTimeout
			case <-ctx.Done():
				return -1, wslock.OutcomeStopped
			}
		}
	}
	code := runLockControllerCore(ctx, lockControllerOptions{
		DisableLaneFallback: !wslockremote.HasFeature(start.Features, wslockremote.FeatureLaneFallback),
		Workspace:           remoteWorkspaceIdentity(start),
		Lane:                start.Lane, Domain: start.Domain, ETA: start.ETA, Priority: start.Priority, Owner: start.Owner, Exclusive: start.Exclusive,
		LockRoot: root, ProfileFile: profile, Stdout: io.Discard, Stderr: diagnostic,
		clock: clock,
	}, nil, hooks)
	if failure != nil {
		name := remoteLockCode(failure)
		var typed remoteWorkerError
		if errors.As(failure, &typed) {
			name = typed.code
		}
		remoteError(c, name, failure)
		return 1
	}
	if r.hasProtocolFailure() {
		return 1
	}
	if ctx.Err() != nil {
		return remoteCanceled(c)
	}
	_ = c.SendControl(r.exitControl(code))
	return 0
}

type localHoldProcess struct {
	cancel context.CancelFunc
	done   chan struct{}
	code   int
	err    error
}

// The controller must be able to withdraw admission as soon as the worker
// reports lease expiry. done joins startup, PID publication and local cleanup.
func startLocalHold(parent context.Context, opts lockControllerOptions, profile wslockremote.Profile, held wslockremote.Control, deps lockRemoteControllerDeps) *localHoldProcess {
	ctx, cancel := context.WithCancel(parent)
	p := &localHoldProcess{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		defer cancel()
		p.code, p.err = runLocalHold(ctx, opts, profile, held, deps)
	}()
	return p
}

// runLocalHold uses the same gated supervisor and OS containment as local
// lock run, without creating or opening any local lock directory or profile.
func runLocalHold(ctx context.Context, opts lockControllerOptions, profile wslockremote.Profile, held wslockremote.Control, deps lockRemoteControllerDeps) (int, error) {
	env := opts.Env
	if env == nil {
		env = opts.lockRuntime().Env
	}
	overlay, err := parseLockRemoteEnv(opts.Remote.EnvJSON, opts.Remote.Env)
	if err != nil {
		return 0, err
	}
	raw := ""
	for _, v := range env {
		k, value, _ := strings.Cut(v, "=")
		if strings.EqualFold(k, wslockremote.HoldContextEnv) {
			raw = value
		}
	}
	raw, err = wslockremote.AppendHoldContext(raw, wslockremote.HoldEntry{
		Profile: opts.Remote.Profile, Host: profile.Host, RemoteRoot: profile.RemoteRoot, Lane: opts.Lane, EffectiveLane: held.Lane, LeaseID: held.HoldLeaseID,
	})
	if err != nil {
		return 0, err
	}
	// Overlay cannot replace the inherited sentinel or remote-assigned metadata.
	if overlay == nil {
		overlay = make(map[string]string)
	}
	metadata := lockStartPayload(&wslock.Lease{Slot: held.Slot, Slots: held.Slots, Capacity: held.Capacity, Exclusive: held.Exclusive, Priority: held.Priority}, 0)
	for k, v := range metadata.Env {
		overlay[k] = v
	}
	overlay[wslockremote.HoldContextEnv] = raw
	worker := wsharnessenv.IsWorker(env)
	env = remoteEnvOverlay(env, overlay)
	if worker || wsharnessenv.IsWorker(env) {
		env = wsharnessenv.WorkerExec(env)
	}
	payload := opts.Payload
	if opts.Remote.Shell {
		payload, err = execjob.ShellArgv(payload[0], env)
		if err != nil {
			return 0, err
		}
	}
	dir := opts.Remote.Worktree
	if opts.Cwd != "" {
		dir = filepath.Join(dir, filepath.FromSlash(opts.Cwd))
	}
	if ctx.Err() != nil {
		return 0, nil
	}
	streams := &lockAnchorIO{}
	defer streams.close()
	spec, err := streams.spec(payload, dir, env, opts.Stdin, opts.Stdout, opts.Stderr)
	if err != nil {
		return 0, err
	}
	// The local domain has its own identity; it is never published as a lock.
	d, _, err := wslock.StartAnchor(uuid.NewString(), spec, wslock.StartDomainOptions{})
	if err != nil {
		return 0, err
	}
	defer d.Close()
	if force := opts.lockRuntime().Force; force != nil {
		defer force.register(func() {
			bounded, done := context.WithCancel(context.Background())
			done()
			_ = d.Fence(bounded)
		})()
	}
	waited := make(chan error, 1)
	go func() { waited <- d.Wait() }()
	if deps.LocalStarted != nil {
		deps.LocalStarted(d.Identity())
	}
	startErr := opts.admit(ctx, d, wslock.StartGatePayload{})
	if startErr == nil && deps.OnPayloadPID != nil {
		// A committed handoff still owns its PID if stop won the controller select.
		if pid := d.PayloadPID(); pid > 0 {
			deps.OnPayloadPID(pid)
		}
	}
	if lockAnchorPayloadError(startErr) {
		startErr = nil // Admit already diagnosed the payload's exit 127 or 126.
	}
	var payloadErr error
	joined := false
	if startErr == nil {
		select {
		case payloadErr = <-waited:
			joined = true
		case <-ctx.Done():
		}
	} else if ctx.Err() != nil && (startErr == ctx.Err() || lockCanceledCleanly(startErr)) {
		// Only clean withdrawal belongs to the controller's stop or lease
		// timeout. Independent admission expiry and cleanup failures survive.
		startErr = nil
	}
	abortErr := d.Abort()
	bounded, done := context.WithTimeout(context.Background(), lockDrainTimeout)
	fenceErr := d.Fence(bounded)
	done()
	if fenceErr != nil {
		// Failed containment must not let surviving writers wedge cleanup.
		streams.interruptOutputs()
	}
	if !joined {
		bounded, done = context.WithTimeout(context.Background(), lockDrainTimeout)
		select {
		case payloadErr = <-waited:
		case <-bounded.Done():
			payloadErr = fmt.Errorf("local hold supervisor wait: %w", bounded.Err())
		}
		done()
	}
	code, exited := wslock.AnchorExitCode(payloadErr)
	if exited {
		payloadErr = nil
	}
	return code, errors.Join(startErr, abortErr, fenceErr, payloadErr)
}

func remoteEnvOverlay(env []string, overlay map[string]string) []string {
	out := make([]string, 0, len(env)+len(overlay))
	for _, v := range env {
		k, _, _ := strings.Cut(v, "=")
		replaced := false
		for key := range overlay {
			if strings.EqualFold(k, key) {
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, v)
		}
	}
	for k, v := range overlay {
		out = append(out, k+"="+v)
	}
	return out
}

func (p *localHoldProcess) stop() error {
	p.cancel()
	<-p.done
	return p.err
}

func requireRemoteFeature(features []string, token string) error {
	if wslockremote.HasFeature(features, token) {
		return nil
	}
	return fmt.Errorf("remote worker lacks %s support; upgrade remote_bin_path to a ws-mcp with the %s feature", token, token)
}
