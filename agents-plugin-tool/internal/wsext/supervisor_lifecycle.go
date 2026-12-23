package wsext

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

func (r *pluginRunner) pingLoop(ctx context.Context, gen uint64, mp *managedProc, tr *Transport) {
	ticker := time.NewTicker(r.sup.timing.PingInterval)
	defer ticker.Stop()
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-mp.Done():
			return
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, r.sup.timing.PingTimeout)
			err := tr.Call(pingCtx, MethodExtPing, map[string]any{}, nil)
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				misses = 0
				// Reset consecutive crash backoff once the process has stayed
				// healthy across the crash give-up window.
				r.mu.Lock()
				if r.gen == gen && r.consecutiveCrashes > 0 && r.sup.now().Sub(r.startedAt) >= r.sup.timing.CrashGiveUpWindow {
					r.consecutiveCrashes = 0
				}
				r.mu.Unlock()
				continue
			}
			misses++
			if misses >= r.sup.timing.PingMissLimit {
				r.sup.emitLog(LogEntry{
					PluginID: r.pluginID,
					Source:   "host",
					Level:    "warn",
					Message:  fmt.Sprintf("ext/ping missed %d consecutive checks; restarting adapter", misses),
					At:       r.sup.now(),
				})
				// Kill without marking intentionalStopGen so watchExit drives restart/backoff.
				_ = tr.Close()
				_ = mp.Kill()
				return
			}
		}
	}
}

func (r *pluginRunner) idleLoop(ctx context.Context, gen uint64) {
	for {
		r.mu.Lock()
		if r.gen != gen || r.proc == nil {
			r.mu.Unlock()
			return
		}
		effective := r.state.EffectiveRunMode(r.spec.RunMode)
		if effective != RunModeOnDemand {
			r.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-r.idlePokeCh:
				continue
			}
		}
		if r.inFlight > 0 || r.auth.hasActive() {
			r.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-r.idlePokeCh:
				continue
			}
		}
		remaining := r.sup.timing.OnDemandIdleStop - r.sup.now().Sub(r.lastActivity)
		if remaining <= 0 {
			r.mu.Unlock()
			r.stopIfGeneration(context.Background(), gen)
			return
		}
		r.mu.Unlock()

		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-r.idlePokeCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (r *pluginRunner) watchExit(gen uint64, mp *managedProc, tr *Transport, stdoutR io.Closer, loopCancel context.CancelFunc) {
	select {
	case <-mp.Done():
	case <-tr.Done():
		// If transport died on a fatal framing error (e.g. >4 MiB frame) while
		// process is still alive, terminate the process so it restarts cleanly.
		if tr.Err() != nil {
			_ = tr.Close()
			_ = mp.Kill()
		}
		<-mp.Done()
	}
	loopCancel()
	_ = tr.Close()
	// Drain transport reader before closing stdoutR so trailing frames are read.
	<-tr.Done()
	_ = stdoutR.Close()

	r.mu.Lock()
	if r.gen == gen {
		r.proc = nil
		r.transport = nil
		r.loopCancel = nil
		r.auth.clear()
	}
	intentional := r.intentionalStopGen == gen || r.uninstalled || !r.state.Enabled || r.sup.isClosed()
	if intentional {
		snap := r.snapshotLocked()
		r.mu.Unlock()
		r.sup.emitStatus(snap)
		return
	}
	r.handleUnexpectedCrashLocked(mp.WaitErr(), tr.Err())
	snap := r.snapshotLocked()
	r.mu.Unlock()
	r.sup.emitStatus(snap)
}

func (r *pluginRunner) recordStartFailure(err error) {
	if errors.Is(err, ErrPluginDisabled) || errors.Is(err, ErrPluginNotFound) || errors.Is(err, ErrTrustConsentRequired) || errors.Is(err, ErrPluginSpecInvalid) || errors.Is(err, ErrManualRestartRequired) {
		r.mu.Lock()
		if errors.Is(err, ErrTrustConsentRequired) || errors.Is(err, ErrPluginSpecInvalid) {
			r.status = StateError
			r.message = err.Error()
		}
		snap := r.snapshotLocked()
		r.mu.Unlock()
		r.sup.emitStatus(snap)
		return
	}
	r.mu.Lock()
	if r.uninstalled || !r.state.Enabled || r.sup.isClosed() {
		r.mu.Unlock()
		return
	}
	r.handleUnexpectedCrashLocked(err, nil)
	snap := r.snapshotLocked()
	r.mu.Unlock()
	r.sup.emitStatus(snap)
}

func (r *pluginRunner) handleUnexpectedCrashLocked(waitErr, trErr error) {
	now := r.sup.now()
	cutoff := now.Add(-r.sup.timing.CrashGiveUpWindow)
	kept := r.crashTimes[:0]
	for _, ts := range r.crashTimes {
		if !ts.Before(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	r.crashTimes = kept
	r.consecutiveCrashes++

	detail := "adapter exited unexpectedly"
	if trErr != nil {
		detail = trErr.Error()
	} else if waitErr != nil {
		detail = waitErr.Error()
	}

	if len(r.crashTimes) >= r.sup.timing.CrashGiveUpCount {
		r.cancelBackoffLocked()
		r.manualRestartRequired = true
		r.status = StateError
		r.message = fmt.Sprintf("stopped after %d crashes within %s; manual restart required (%s)",
			len(r.crashTimes), r.sup.timing.CrashGiveUpWindow, detail)
		return
	}

	r.status = StateError
	r.message = detail
	if r.state.Enabled && r.state.EffectiveRunMode(r.spec.RunMode) == RunModeBackground && !r.sup.isClosed() {
		delay := r.sup.timing.CrashBackoff(r.consecutiveCrashes)
		r.cancelBackoffLocked()
		r.backoffTimer = time.AfterFunc(delay, func() {
			r.triggerBackgroundStart()
		})
	}
}

func (r *pluginRunner) stop(ctx context.Context) {
	for {
		r.mu.Lock()
		r.stopEpoch++
		r.cancelBackoffLocked()
		startCancel := r.startCancel
		startDone := r.startDone
		gen := r.gen
		mp := r.proc
		tr := r.transport
		loopCancel := r.loopCancel
		if mp != nil {
			r.intentionalStopGen = gen
		}
		r.proc = nil
		r.transport = nil
		r.loopCancel = nil
		r.auth.clear()
		r.mu.Unlock()

		if r.sup.mailArchive != nil {
			r.sup.mailArchive.dropRunner(r)
		}
		if startCancel != nil {
			startCancel()
		}
		if loopCancel != nil {
			loopCancel()
		}
		if mp != nil {
			r.gracefulShutdown(mp, tr)
		}
		if startDone != nil {
			<-startDone
			// Loop once more in case a process became visible right as startDone finished.
			continue
		}
		return
	}
}

func (r *pluginRunner) stopIfGeneration(ctx context.Context, gen uint64) {
	r.mu.Lock()
	if r.gen != gen || r.proc == nil {
		r.mu.Unlock()
		return
	}
	if r.inFlight > 0 || r.auth.hasActive() {
		r.mu.Unlock()
		return
	}
	r.cancelBackoffLocked()
	r.intentionalStopGen = gen
	mp := r.proc
	tr := r.transport
	loopCancel := r.loopCancel
	r.proc = nil
	r.transport = nil
	r.loopCancel = nil
	r.auth.clear()
	r.mu.Unlock()

	if r.sup.mailArchive != nil {
		r.sup.mailArchive.dropRunner(r)
	}
	if loopCancel != nil {
		loopCancel()
	}
	r.gracefulShutdown(mp, tr)
	r.sup.emitStatus(r.snapshot())
}

// gracefulShutdown sends ext/shutdown, closes stdin so conforming adapters exit
// on EOF, waits up to ShutdownDrainWindow, and kills the job/process-group if
// the adapter has not exited in time.
func (r *pluginRunner) gracefulShutdown(mp *managedProc, tr *Transport) {
	drain := r.sup.timing.ShutdownDrainWindow
	timer := time.NewTimer(drain)
	defer timer.Stop()
	if tr != nil {
		rpcWait := drain / 2
		if rpcWait < 50*time.Millisecond {
			rpcWait = drain
		}
		rpcCtx, cancel := context.WithTimeout(context.Background(), rpcWait)
		defer cancel()
		rpcDone := make(chan struct{})
		go func() {
			_ = tr.Call(rpcCtx, MethodExtShutdown, map[string]any{}, nil)
			close(rpcDone)
		}()
		select {
		case <-mp.Done():
			_ = tr.Close()
			return
		case <-rpcDone:
		case <-rpcCtx.Done():
		case <-timer.C:
			// Kill must not depend on either Write or Close completing.
			go tr.Close()
			_ = mp.Kill()
			<-mp.Done()
			return
		}
		go tr.CloseStdin()
	}
	select {
	case <-mp.Done():
	case <-timer.C:
		_ = mp.Kill()
		<-mp.Done()
	}
	if tr != nil {
		_ = tr.Close()
	}

}

func filterNonSecretConfig(raw map[string]any, secretKeys []string) map[string]any {
	out := map[string]any{}
	if len(raw) == 0 {
		return out
	}
	blocked := make(map[string]struct{}, len(secretKeys))
	for _, k := range secretKeys {
		blocked[k] = struct{}{}
	}
	for k, v := range raw {
		if _, isSecret := blocked[k]; isSecret {
			continue
		}
		out[k] = v
	}
	return cloneAnyMap(out)
}

// ConfigApplyOutcome reports application separately from the already completed save.
type ConfigApplyOutcome struct {
	Action    string `json:"action"`
	Message   string `json:"message,omitempty"`
	Restarted bool   `json:"restarted,omitempty"`
	Fallback  bool   `json:"fallback,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (r *pluginRunner) clearConfigApplyLocked() {
	r.configRestartRequired = false
	r.configApplyAction = ""
	r.configApplyMessage = ""
}

// LockConfigUpdate serializes the entire config/secrets persistence and
// notification transaction for one plugin. Release after taking its response
// snapshot. It never holds the runner or dashboard lifecycle mutex across RPC.
func (s *Supervisor) LockConfigUpdate(pluginID string) func() {
	s.mu.Lock()
	gate := s.configUpdateGates[pluginID]
	if gate == nil {
		gate = &sync.Mutex{}
		s.configUpdateGates[pluginID] = gate
	}
	s.mu.Unlock()
	gate.Lock()
	return gate.Unlock
}

// NotifyConfigUpdated must follow persistence of both config and secrets,
// with LockConfigUpdate held across that entire transaction.
// It only uses the captured active transport, so it never lazily starts a plugin.
func (s *Supervisor) NotifyConfigUpdated(ctx context.Context, pluginID string, changedKeys, changedSecretKeys []string) ConfigApplyOutcome {
	r, err := s.runner(pluginID)
	if err != nil {
		return ConfigApplyOutcome{Action: "not_running"}
	}
	r.mu.Lock()
	tr := r.transport
	if !r.state.Enabled || r.proc == nil || tr == nil || r.starting {
		r.mu.Unlock()
		return ConfigApplyOutcome{Action: "not_running"}
	}
	spec, state, gen, stopEpoch := r.spec, r.state, r.gen, r.stopEpoch
	r.inFlight++
	r.mu.Unlock()
	params, err := r.buildInitializeParams(spec, state)
	var res ConfigUpdatedResult
	if err == nil {
		keys, secretKeys := slices.Clone(changedKeys), slices.Clone(changedSecretKeys)
		sort.Strings(keys)
		sort.Strings(secretKeys)
		callCtx, cancel := context.WithTimeout(ctx, s.timing.InitializeTimeout)
		err = tr.Call(callCtx, MethodExtConfigUpdated, ConfigUpdatedParams{
			Protocol: ProtocolV1, PluginID: pluginID, InstanceID: state.InstanceID,
			Config: params.Config, ConfigSecrets: params.ConfigSecrets,
			ChangedKeys: keys, ChangedSecretKeys: secretKeys,
		}, &res)
		cancel()
		if err == nil {
			err = ValidateConfigUpdatedResult(res)
		}
	}
	r.mu.Lock()
	r.inFlight--
	r.lastActivity = s.now()
	r.pokeIdleLocked()
	current := r.gen == gen && r.stopEpoch == stopEpoch && r.state.Enabled && !r.uninstalled
	r.mu.Unlock()
	if !current {
		return ConfigApplyOutcome{Action: "not_running"}
	}
	out := ConfigApplyOutcome{Action: res.Action, Message: res.Message}
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == JSONRPCMethodNotFound {
		if s.beforeConfigFallback != nil {
			s.beforeConfigFallback()
		}
		return r.restartConfigGeneration(ctx, gen, stopEpoch, tr, params.ConfigSecrets)
	}
	if err != nil {
		out.Action = ConfigUpdateActionRestartRequired
		out.Message = ""
		out.Error = configApplyFeedback(err.Error(), params.ConfigSecrets)
	}
	out.Message = configApplyFeedback(out.Message, params.ConfigSecrets)
	r.mu.Lock()
	if r.gen != gen || r.stopEpoch != stopEpoch || !r.state.Enabled || r.uninstalled {
		r.mu.Unlock()
		return ConfigApplyOutcome{Action: "not_running"}
	}
	r.clearConfigApplyLocked()
	if out.Action != ConfigUpdateActionApplied {
		r.configApplyAction = out.Action
		r.configApplyMessage = out.Message
		if out.Error != "" {
			r.configApplyMessage = out.Error
		}
		r.configRestartRequired = out.Action == ConfigUpdateActionRestartRequired
	}
	if out.Action == ConfigUpdateActionReauthRequired {
		r.status = StateReauthRequired
		r.authState = AuthStateReauthRequired
		r.message = out.Message
	}
	snap := r.snapshotLocked()
	r.mu.Unlock()
	s.emitStatus(snap)
	return out
}

// configApplyFeedback treats adapter feedback as bounded plain text and removes
// revealed secrets before sanitizing, including secrets containing control bytes.
func configApplyFeedback(message string, secrets map[string]string) string {
	for _, value := range secrets {
		if value != "" {
			message = strings.ReplaceAll(message, value, "[redacted]")
		}
	}
	message = strings.Map(func(c rune) rune {
		if c < 32 && c != '\n' && c != '\t' {
			return -1
		}
		return c
	}, message)
	if len(message) > maxStderrLineBytes {
		message = message[:maxStderrLineBytes]
	}
	return strings.ToValidUTF8(message, "")
}

// restartConfigGeneration claims only the transport that answered -32601.
// Checking and detaching under the same lock prevents a late reply from stopping
// a replacement. The owned stop epoch fences both startup and failure hints.
func (r *pluginRunner) restartConfigGeneration(ctx context.Context, gen, epoch uint64, tr *Transport, secrets map[string]string) ConfigApplyOutcome {
	r.mu.Lock()
	if r.gen != gen || r.stopEpoch != epoch || r.transport != tr || r.proc == nil || r.starting || !r.state.Enabled || r.uninstalled || r.sup.isClosed() {
		r.mu.Unlock()
		return ConfigApplyOutcome{Action: "not_running"}
	}
	r.stopEpoch++
	ownedEpoch := r.stopEpoch
	r.cancelBackoffLocked()
	r.intentionalStopGen = gen
	mp, loopCancel := r.proc, r.loopCancel
	r.proc, r.transport, r.loopCancel = nil, nil, nil
	r.auth.clear()
	r.clearConfigApplyLocked()
	r.manualRestartRequired = false
	r.crashTimes = nil
	r.consecutiveCrashes = 0
	r.mu.Unlock()
	if loopCancel != nil {
		loopCancel()
	}
	r.gracefulShutdown(mp, tr)

	r.mu.Lock()
	current := r.stopEpoch == ownedEpoch && r.state.Enabled && !r.uninstalled && !r.sup.isClosed()
	r.mu.Unlock()
	if !current {
		return ConfigApplyOutcome{Action: "not_running"}
	}
	if r.sup.beforeConfigFallbackStart != nil {
		r.sup.beforeConfigFallbackStart()
	}
	err := r.ensureRunningAtEpoch(ctx, &ownedEpoch)
	r.mu.Lock()
	if r.stopEpoch != ownedEpoch || !r.state.Enabled || r.uninstalled || r.sup.isClosed() {
		r.mu.Unlock()
		return ConfigApplyOutcome{Action: "not_running"}
	}
	out := ConfigApplyOutcome{Action: "restarted", Restarted: true, Fallback: true}
	if err != nil {
		out = ConfigApplyOutcome{Action: ConfigUpdateActionRestartRequired, Fallback: true, Error: configApplyFeedback(err.Error(), secrets)}
		r.configRestartRequired = true
		r.configApplyAction = out.Action
		r.configApplyMessage = out.Error
		if errors.Is(err, ErrTrustConsentRequired) || errors.Is(err, ErrPluginSpecInvalid) {
			r.status = StateError
			r.message = out.Error
		}
	} else if r.proc == nil || r.starting {
		out = ConfigApplyOutcome{Action: "not_running"}
	}
	snap := r.snapshotLocked()
	r.mu.Unlock()
	r.sup.emitStatus(snap)
	return out
}
