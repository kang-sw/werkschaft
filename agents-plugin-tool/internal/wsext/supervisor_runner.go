package wsext

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

type pluginRunner struct {
	sup      *Supervisor
	pluginID string // immutable after construction; safe to read without mu

	mu          sync.Mutex
	spec        PluginSpec
	state       PluginState
	uninstalled bool
	stopEpoch   uint64

	gen                uint64
	intentionalStopGen uint64
	proc               *managedProc
	transport          *Transport
	loopCancel         context.CancelFunc

	// The transport identifies a process generation; pending serializes mode re-entry.
	syncStartTransport *Transport
	syncStartPending   bool

	starting    bool
	startDone   chan struct{}
	startCancel context.CancelFunc
	startErr    error
	inFlight    int
	idlePokeCh  chan struct{}

	lastActivity          time.Time
	startedAt             time.Time
	crashTimes            []time.Time
	consecutiveCrashes    int
	manualRestartRequired bool
	configRestartRequired bool
	configApplyAction     string
	configApplyMessage    string
	backoffTimer          *time.Timer

	status       string
	retryAfterMs int64
	message      string
	authState    string
	capabilities []string
	limits       AdapterLimits
	progress     *ProgressNotification
	auth         authMachine

	// Mail ingestion cursor fence (see mail_archive.go). mailMu guards
	// mailChanged/mailInFlight/mailPending; never held while taking mu.
	mailMu       sync.Mutex
	mailChanged  chan struct{}
	mailInFlight int
	mailPending  map[string]mailPendingEntry
	// mailPendingOverflow is the fail-closed diagnostic set when distinct
	// pending records exceed maxMailPendingRecords; cleared on fresh
	// adapter start (see clearMailPendingOverflow). Guarded by mailMu.
	mailPendingOverflow string
}

func newPluginRunner(sup *Supervisor, spec PluginSpec, state PluginState) *pluginRunner {
	return &pluginRunner{
		sup:        sup,
		pluginID:   spec.ID,
		spec:       spec,
		state:      state,
		idlePokeCh: make(chan struct{}, 1),
	}
}

func (r *pluginRunner) snapshot() PluginSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshotLocked()
}

func (r *pluginRunner) snapshotLocked() PluginSnapshot {
	var pid int
	if r.proc != nil {
		pid = r.proc.PID()
	}
	var prog *ProgressNotification
	if r.progress != nil {
		cp := *r.progress
		prog = &cp
	}
	return PluginSnapshot{
		PluginID:              r.spec.ID,
		InstanceID:            r.state.InstanceID,
		Enabled:               r.state.Enabled,
		RunMode:               r.state.EffectiveRunMode(r.spec.RunMode),
		Running:               r.proc != nil,
		PID:                   pid,
		Status:                r.status,
		RetryAfterMs:          r.retryAfterMs,
		Message:               r.message,
		AuthState:             r.authState,
		Capabilities:          slices.Clone(r.capabilities),
		MailPendingIngest:     r.mailPendingCount(),
		Limits:                r.limits,
		Progress:              prog,
		ActiveChallenge:       r.auth.snapshot(),
		CrashCount:            len(r.crashTimes),
		ManualRestartRequired: r.manualRestartRequired,
		ConfigRestartRequired: r.configRestartRequired,
		ConfigApplyAction:     r.configApplyAction,
		ConfigApplyMessage:    r.configApplyMessage,
	}
}

func (r *pluginRunner) pokeIdleLocked() {
	select {
	case r.idlePokeCh <- struct{}{}:
	default:
	}
}

func (r *pluginRunner) cancelBackoffLocked() {
	if r.backoffTimer != nil {
		r.backoffTimer.Stop()
		r.backoffTimer = nil
	}
}

func (r *pluginRunner) triggerBackgroundStart() {
	go func() {
		r.mu.Lock()
		if !r.state.Enabled || r.state.EffectiveRunMode(r.spec.RunMode) != RunModeBackground || r.manualRestartRequired {
			r.mu.Unlock()
			return
		}
		if r.sup.isClosed() {
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), r.sup.timing.InitializeTimeout+5*time.Second)
		defer cancel()
		if err := r.ensureRunning(ctx); err != nil {
			r.recordStartFailure(err)
			return
		}
		r.mu.Lock()
		tr := r.transport
		r.mu.Unlock()
		r.queueBackgroundSync(tr)
	}()
}

// startBackgroundSync runs only on the background worker, never on an HTTP caller.
// Probe even without sync_push: v1 capabilities do not enumerate supported methods.
func (r *pluginRunner) queueBackgroundSync(tr *Transport) {
	work := func() {
		ctx, cancel := context.WithTimeout(context.Background(), r.sup.timing.InitializeTimeout+5*time.Second)
		defer cancel()
		r.startBackgroundSync(ctx, tr)
	}
	if dispatch := r.sup.dispatchBackgroundSync; dispatch != nil {
		dispatch(work)
	} else {
		go work()
	}
}

func (r *pluginRunner) startBackgroundSync(ctx context.Context, tr *Transport) {
	r.mu.Lock()
	if tr == nil || r.transport != tr || r.proc == nil || !r.state.Enabled || r.state.EffectiveRunMode(r.spec.RunMode) != RunModeBackground || r.sup.isClosed() || r.syncStartPending || r.syncStartTransport == tr {
		r.mu.Unlock()
		return
	}
	r.syncStartTransport = tr
	r.syncStartPending = true
	r.mu.Unlock()
	err := tr.Call(ctx, MethodSyncStart, map[string]any{}, nil)
	r.mu.Lock()
	r.syncStartPending = false
	next := r.transport
	retry := next != nil && (r.syncStartTransport != tr || next != tr)
	r.mu.Unlock()
	// Missing optional methods must not become process-start failures.
	var rpcErr *RPCError
	if err != nil && !(errors.As(err, &rpcErr) && rpcErr.Code == JSONRPCMethodNotFound) {
		r.sup.emitLog(LogEntry{PluginID: r.pluginID, Source: "host", Level: "warn", Message: "background sync/start: " + err.Error(), At: r.sup.now()})
	}
	if retry {
		r.queueBackgroundSync(next)
	}
}

func (s *Supervisor) isClosed() bool {
	// Runner paths call this while holding r.mu; never acquire s.mu here.
	return s.closed.Load()
}

func (r *pluginRunner) waitRunning(ctx context.Context) error {
	for {
		r.mu.Lock()
		if r.proc != nil && !r.starting {
			r.mu.Unlock()
			return nil
		}
		if !r.state.Enabled {
			r.mu.Unlock()
			return ErrPluginDisabled
		}
		if r.manualRestartRequired {
			r.mu.Unlock()
			return ErrManualRestartRequired
		}
		ch := r.startDone
		r.mu.Unlock()

		if ch != nil {
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		select {
		case <-time.After(15 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (r *pluginRunner) call(ctx context.Context, method string, params any, out any) error {
	if err := r.ensureRunning(ctx); err != nil {
		if errors.Is(err, ErrTrustConsentRequired) || errors.Is(err, ErrPluginSpecInvalid) {
			r.recordStartFailure(err)
		}
		return err
	}
	r.mu.Lock()
	tr := r.transport
	if tr == nil || r.proc == nil {
		r.mu.Unlock()
		return ErrTransportClosed
	}
	r.inFlight++
	r.lastActivity = r.sup.now()
	r.pokeIdleLocked()
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		r.inFlight--
		r.lastActivity = r.sup.now()
		r.pokeIdleLocked()
		r.mu.Unlock()
	}()

	return tr.Call(ctx, method, params, out)
}

// ensureRunning starts and initializes the adapter process if it is not already
// running, coalescing concurrent callers so only one process launches.
func (r *pluginRunner) ensureRunning(ctx context.Context) error {
	return r.ensureRunningAtEpoch(ctx, nil)
}

// ensureRunningAtEpoch optionally fences startup admission to an owned stop
// epoch. Recheck on every retry under the same lock that claims starting, so a
// superseded fallback cannot adopt a later upgrade's standby generation.
func (r *pluginRunner) ensureRunningAtEpoch(ctx context.Context, expectedEpoch *uint64) error {
	for {
		r.mu.Lock()
		if expectedEpoch != nil && r.stopEpoch != *expectedEpoch {
			r.mu.Unlock()
			return ErrPluginDisabled
		}
		if r.sup.isClosed() {
			r.mu.Unlock()
			return ErrTransportClosed
		}
		if r.uninstalled {
			r.mu.Unlock()
			return ErrPluginNotFound
		}
		if !r.state.Enabled {
			r.mu.Unlock()
			return ErrPluginDisabled
		}
		if r.manualRestartRequired {
			r.mu.Unlock()
			return ErrManualRestartRequired
		}
		if r.proc != nil && r.transport != nil && !r.starting {
			r.mu.Unlock()
			return nil
		}
		if r.starting {
			ch := r.startDone
			r.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := ctx.Err(); err != nil {
			r.mu.Unlock()
			return err
		}
		r.cancelBackoffLocked()
		r.starting = true
		r.startErr = nil
		ch := make(chan struct{})
		r.startDone = ch
		startCtx, startCancel := context.WithCancel(ctx)
		r.startCancel = startCancel
		epoch := r.stopEpoch
		spec := r.spec
		state := r.state
		r.mu.Unlock()

		err := r.startAndInitialize(startCtx, epoch, spec, state)
		startCancel()

		r.mu.Lock()
		r.starting = false
		r.startCancel = nil
		r.startErr = err
		close(ch)
		r.startDone = nil
		r.mu.Unlock()
		return err
	}
}

func (r *pluginRunner) startAndInitialize(ctx context.Context, epoch uint64, spec PluginSpec, state PluginState) error {
	if r.sup.opts.BeforeStart != nil {
		refreshed, err := r.sup.opts.BeforeStart(spec)
		r.mu.Lock()
		if r.stopEpoch != epoch || r.uninstalled || !r.state.Enabled || r.sup.isClosed() {
			uninstalled := r.uninstalled
			r.mu.Unlock()
			if uninstalled {
				return ErrPluginNotFound
			}
			return ErrPluginDisabled
		}
		if err != nil {
			r.mu.Unlock()
			return err
		}
		r.spec = refreshed
		r.mu.Unlock()
		spec = refreshed
	}
	cmd, err := buildAdapterCommand(spec, r.sup.netCfg, r.sup.launchOpts())
	if err != nil {
		return err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("open adapter stdin: %w", err)
	}
	// Use explicit os.Pipe pairs for stdout and stderr so cmd.Wait() never
	// closes the read ends before readLoop and readStderr drain trailing output.
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("create adapter stdout pipe: %w", err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return fmt.Errorf("create adapter stderr pipe: %w", err)
	}
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW

	mp, err := startManagedProcess(cmd)
	_ = stdoutW.Close()
	_ = stderrW.Close()
	if err != nil {
		_ = stdin.Close()
		_ = stdoutR.Close()
		_ = stderrR.Close()
		return fmt.Errorf("start adapter %s: %w", spec.ID, err)
	}

	r.mu.Lock()
	r.gen++
	gen := r.gen
	r.mu.Unlock()

	go r.readStderr(stderrR)

	tr := NewTransport(stdin, stdoutR, TransportOptions{
		MaxFrameBytes: MaxFrameBytes,
		preRequest:    r.admitInboundRequest,
		HandleRequest: func(reqCtx context.Context, method string, params json.RawMessage) (any, error) {
			r.touchActivity()
			return r.handleInboundRequest(reqCtx, method, params)
		},
		HandleNotification: func(method string, params json.RawMessage) {
			r.touchActivity()
			r.handleInboundNotification(method, params)
		},
	})

	closeInitFailure := func() {
		_ = tr.Close()
		_ = mp.Kill()
		<-mp.Done()
		<-tr.Done()
		_ = stdoutR.Close()
	}

	initParams, err := r.buildInitializeParams(spec, state)
	if err != nil {
		closeInitFailure()
		return err
	}

	initTimeout := r.sup.timing.InitializeTimeout
	initCtx, cancel := context.WithTimeout(ctx, initTimeout)
	defer cancel()

	var initRes InitializeResult
	if err := tr.Call(initCtx, MethodExtInitialize, initParams, &initRes); err != nil {
		closeInitFailure()
		return fmt.Errorf("ext/initialize %s: %w", spec.ID, err)
	}
	if err := ValidateInitializeResult(initRes); err != nil {
		closeInitFailure()
		return err
	}

	loopCtx, loopCancel := context.WithCancel(context.Background())

	r.mu.Lock()
	// Reject stale starts when stop(), OnUpgrade(), OnUninstall(), disable, or
	// Close() intervened while ext/initialize was in flight.
	if r.stopEpoch != epoch || r.uninstalled || !r.state.Enabled || r.sup.isClosed() {
		r.intentionalStopGen = gen
		r.mu.Unlock()
		loopCancel()
		r.gracefulShutdown(mp, tr)
		<-tr.Done()
		_ = stdoutR.Close()
		if r.uninstalled {
			return ErrPluginNotFound
		}
		return ErrPluginDisabled
	}
	now := r.sup.now()
	r.proc = mp
	r.transport = tr
	r.loopCancel = loopCancel
	r.startedAt = now
	r.lastActivity = now
	r.capabilities = slices.Clone(initRes.Capabilities)
	r.limits = initRes.Limits
	r.authState = initRes.AuthState
	if r.authState == "" {
		r.authState = AuthStateAuthenticated
	}
	if r.authState == AuthStateReauthRequired {
		r.status = StateReauthRequired
	} else if r.status == "" || r.status == StateError {
		r.status = StateConnected
		r.message = ""
		r.retryAfterMs = 0
	}
	snap := r.snapshotLocked()
	r.mu.Unlock()

	// Fresh adapter process: it resyncs from the unadvanced cursor, so a
	// fail-closed pending-overflow diagnostic from the previous process no
	// longer applies. Tracked pendings still fence until replayed.
	r.clearMailPendingOverflow()

	s := r.sup
	s.emitStatus(snap)

	go r.watchExit(gen, mp, tr, stdoutR, loopCancel)
	go r.pingLoop(loopCtx, gen, mp, tr)
	go r.idleLoop(loopCtx, gen)
	r.queueBackgroundSync(tr)
	return nil
}

func (r *pluginRunner) buildInitializeParams(spec PluginSpec, state PluginState) (InitializeParams, error) {
	cfg := filterNonSecretConfig(state.Config, spec.SecretConfigKeys)
	secrets := map[string]string{}
	runtimeSess := json.RawMessage("{}")
	if r.sup.opts.CredStore != nil {
		secMap, err := r.sup.opts.CredStore.ExtensionPluginConfigSecrets(spec.ID)
		if err != nil {
			return InitializeParams{}, fmt.Errorf("load config_secrets for %s: %w", spec.ID, err)
		}
		for k, s := range secMap {
			secrets[k] = s.Reveal()
		}
		sessRaw, err := r.sup.opts.CredStore.ExtensionPluginRuntimeSessionRaw(spec.ID)
		if err != nil {
			return InitializeParams{}, fmt.Errorf("load runtime_session for %s: %w", spec.ID, err)
		}
		if len(sessRaw) > 0 {
			runtimeSess = sessRaw
		}
	}
	params := InitializeParams{
		Protocol:       ProtocolV1,
		PluginID:       spec.ID,
		InstanceID:     state.InstanceID,
		Config:         cfg,
		ConfigSecrets:  secrets,
		RuntimeSession: runtimeSess,
		Network:        r.sup.netCfg,
		LimitsHint:     LimitsHint{MaxFrameBytes: MaxFrameBytes},
	}
	if r.sup.mailArchive != nil {
		params.HostCapabilities = []string{CapabilityMailArchiveStream}
	}
	return params, nil
}

func (r *pluginRunner) touchActivity() {
	r.mu.Lock()
	r.lastActivity = r.sup.now()
	r.pokeIdleLocked()
	r.mu.Unlock()
}

func (r *pluginRunner) readStderr(rc io.ReadCloser) {
	defer rc.Close()
	reader := bufio.NewReaderSize(rc, 4096)
	for {
		line, err := readBoundedLine(reader, maxStderrLineBytes)
		if len(line) > 0 {
			r.sup.emitLog(LogEntry{
				PluginID: r.pluginID,
				Source:   "stderr",
				Level:    "stderr",
				Message:  string(line),
				At:       r.sup.now(),
			})
		}
		if err != nil {
			return
		}
	}
}

func readBoundedLine(r *bufio.Reader, capBytes int) ([]byte, error) {
	var out []byte
	discarding := false
	for {
		frag, err := r.ReadSlice('\n')
		if !discarding {
			rem := capBytes - len(out)
			if len(frag) <= rem {
				out = append(out, frag...)
			} else {
				out = append(out, frag[:rem]...)
				discarding = true
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if len(out) > 0 && out[len(out)-1] == '\n' {
			out = out[:len(out)-1]
		}
		if len(out) > 0 && out[len(out)-1] == '\r' {
			out = out[:len(out)-1]
		}
		if err != nil {
			if errors.Is(err, io.EOF) && len(out) > 0 {
				return out, nil
			}
			return out, err
		}
		return out, nil
	}
}

func (r *pluginRunner) handleInboundRequest(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case MethodAuthSessionSave:
		if r.sup.opts.CredStore == nil {
			return nil, &RPCError{Code: JSONRPCInternalError, Message: "credential store unavailable"}
		}
		// Reject unknown keys (especially any attempt to write config_secrets).
		var rawObj map[string]json.RawMessage
		if err := json.Unmarshal(params, &rawObj); err != nil || rawObj == nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "auth/session_save params must be an object"}
		}
		for k := range rawObj {
			if k != "runtime_session" {
				return nil, &RPCError{Code: JSONRPCInvalidParams, Message: fmt.Sprintf("auth/session_save forbids field %q", k)}
			}
		}
		rawSess, ok := rawObj["runtime_session"]
		if !ok {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "auth/session_save requires runtime_session object"}
		}
		if _, err := r.sup.opts.CredStore.SaveExtensionPluginRuntimeSessionRaw(r.pluginID, rawSess); err != nil {
			var invErr wscred.InvalidKeyError
			if errors.As(err, &invErr) {
				return nil, &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
		}
		return map[string]any{}, nil

	case MethodAuthSessionClear:
		if r.sup.opts.CredStore == nil {
			return nil, &RPCError{Code: JSONRPCInternalError, Message: "credential store unavailable"}
		}
		if _, err := r.sup.opts.CredStore.ClearExtensionPluginRuntimeSession(r.pluginID); err != nil {
			return nil, &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
		}
		return map[string]any{}, nil

	case MethodAuthReauthRequired:
		var ch AuthChallengeResult
		if err := json.Unmarshal(params, &ch); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid auth/reauth_required params"}
		}
		if ch.Status == "" {
			ch.Status = AuthStatusChallenge
		}
		if err := ValidateAuthChallengeResult(ch); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
		}
		r.applyAuthResult(ch)
		return map[string]any{}, nil

	case MethodCacheUpsert:
		if r.sup.opts.Cache == nil {
			if r.sup.opts.OnRequest != nil {
				return r.sup.opts.OnRequest(ctx, r.pluginID, method, params)
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: ErrCacheDisabled.Error()}
		}
		var req CacheUpsertParams
		adm := r.mailAdmissionFor(ctx)
		defer adm.release()
		dec := json.NewDecoder(bytes.NewReader(params))
		dec.UseNumber()
		if err := dec.Decode(&req); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid cache/upsert params"}
		}
		res, err := r.sup.opts.Cache.Upsert(ctx, r.pluginID, req)
		r.finishMailIngest(adm.tracked, req, res, err)
		if err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) {
				return nil, rpcErr
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
		}
		return res, nil

	case MethodSyncCursorSave:
		if r.sup.opts.Cache == nil {
			if r.sup.opts.OnRequest != nil {
				return r.sup.opts.OnRequest(ctx, r.pluginID, method, params)
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: ErrCacheDisabled.Error()}
		}
		var req SyncCursorSaveParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid sync/cursor_save params"}
		}
		if err := r.fenceMailCursor(ctx); err != nil {
			return nil, err
		}
		if err := r.sup.opts.Cache.SaveCursor(ctx, r.pluginID, req); err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) {
				return nil, rpcErr
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
		}
		return map[string]any{}, nil

	case MethodSyncCursorLoad:
		if r.sup.opts.Cache == nil {
			if r.sup.opts.OnRequest != nil {
				return r.sup.opts.OnRequest(ctx, r.pluginID, method, params)
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: ErrCacheDisabled.Error()}
		}
		var req SyncCursorLoadParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid sync/cursor_load params"}
		}
		res, err := r.sup.opts.Cache.LoadCursor(r.pluginID, req)
		if err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) {
				return nil, rpcErr
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
		}
		return res, nil

	case MethodBlobPrepare:
		if r.sup.opts.Blobs == nil {
			if r.sup.opts.OnRequest != nil {
				return r.sup.opts.OnRequest(ctx, r.pluginID, method, params)
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: "blob store unavailable"}
		}
		var req BlobPrepareParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid blob/prepare params"}
		}
		r.mu.Lock()
		adapterMax := r.limits.MaxAttachmentBytes
		r.mu.Unlock()
		res, err := r.sup.opts.Blobs.Prepare(r.pluginID, req, adapterMax)
		if err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) {
				return nil, rpcErr
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
		}
		return res, nil

	case MethodBlobCommit:
		if r.sup.opts.Blobs == nil {
			if r.sup.opts.OnRequest != nil {
				return r.sup.opts.OnRequest(ctx, r.pluginID, method, params)
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: "blob store unavailable"}
		}
		var req BlobCommitParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid blob/commit params"}
		}
		res, err := r.sup.opts.Blobs.Commit(ctx, r.pluginID, req)
		if err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) {
				return nil, rpcErr
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
		}
		return res, nil

	case MethodBlobAbort:
		if r.sup.opts.Blobs == nil {
			if r.sup.opts.OnRequest != nil {
				return r.sup.opts.OnRequest(ctx, r.pluginID, method, params)
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: "blob store unavailable"}
		}
		var req BlobAbortParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid blob/abort params"}
		}
		if err := r.sup.opts.Blobs.Abort(r.pluginID, req); err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) {
				return nil, rpcErr
			}
			return nil, &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
		}
		return map[string]any{}, nil

	case MethodMailArchiveBlobPrepare:
		staging, err := r.mailArchiveNegotiated()
		if err != nil {
			if r.sup.opts.OnRequest != nil {
				return r.sup.opts.OnRequest(ctx, r.pluginID, method, params)
			}
			return nil, err
		}
		var req MailArchiveBlobPrepareParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid mail/archive_blob_prepare params"}
		}
		res, err := staging.prepare(r, req)
		if err != nil {
			return nil, err
		}
		return res, nil

	case MethodMailArchiveBlobCommit:
		staging, err := r.mailArchiveNegotiated()
		if err != nil {
			if r.sup.opts.OnRequest != nil {
				return r.sup.opts.OnRequest(ctx, r.pluginID, method, params)
			}
			return nil, err
		}
		var req MailArchiveBlobCommitParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid mail/archive_blob_commit params"}
		}
		res, err := staging.commit(ctx, r, req)
		if err != nil {
			return nil, err
		}
		return res, nil

	case MethodMailArchiveBlobAbort:
		staging, err := r.mailArchiveNegotiated()
		if err != nil {
			if r.sup.opts.OnRequest != nil {
				return r.sup.opts.OnRequest(ctx, r.pluginID, method, params)
			}
			return nil, err
		}
		var req MailArchiveBlobAbortParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid mail/archive_blob_abort params"}
		}
		if err := staging.abort(r, req); err != nil {
			return nil, err
		}
		return map[string]any{}, nil

	default:
		if r.sup.opts.OnRequest != nil {
			return r.sup.opts.OnRequest(ctx, r.pluginID, method, params)
		}
		return nil, &RPCError{Code: JSONRPCMethodNotFound, Message: "Method not found"}
	}
}

func (r *pluginRunner) handleInboundNotification(method string, params json.RawMessage) {
	switch method {
	case MethodExtStatus:
		var st StatusNotification
		if json.Unmarshal(params, &st) != nil || ValidateStatusNotification(st) != nil {
			return
		}
		r.mu.Lock()
		r.status = st.State
		r.retryAfterMs = st.RetryAfterMs
		r.message = st.Message
		if st.State == StateReauthRequired {
			r.authState = AuthStateReauthRequired
		} else if st.State == StateConnected {
			r.authState = AuthStateAuthenticated
		}
		snap := r.snapshotLocked()
		r.mu.Unlock()
		r.sup.emitStatus(snap)

	case MethodExtProgress:
		var prog ProgressNotification
		if json.Unmarshal(params, &prog) != nil {
			return
		}
		r.mu.Lock()
		cp := prog
		r.progress = &cp
		snap := r.snapshotLocked()
		r.mu.Unlock()
		r.sup.emitStatus(snap)

	case MethodExtLog:
		var lg LogNotification
		if json.Unmarshal(params, &lg) != nil {
			return
		}
		level := strings.TrimSpace(lg.Level)
		if level == "" {
			level = "info"
		}
		r.sup.emitLog(LogEntry{
			PluginID: r.pluginID,
			Source:   MethodExtLog,
			Level:    level,
			Message:  lg.Message,
			Fields:   lg.Fields,
			At:       r.sup.now(),
		})

	case MethodEventEphemeral:
		if r.sup.opts.Ephemeral != nil {
			var ev EphemeralEventParams
			if json.Unmarshal(params, &ev) == nil {
				_, _ = r.sup.opts.Ephemeral.Publish(r.pluginID, ev)
			}
		}
		if r.sup.opts.OnNotification != nil {
			r.sup.opts.OnNotification(r.pluginID, method, params)
		}

	default:
		if r.sup.opts.OnNotification != nil {
			r.sup.opts.OnNotification(r.pluginID, method, params)
		}
	}
}

func (r *pluginRunner) applyAuthResult(res AuthChallengeResult) {
	r.mu.Lock()
	r.auth.apply(res, r.sup.now(), r.sup.timing.ReauthChallengeTimeout, r.cancelChallengeOnTimeout)
	switch res.Status {
	case AuthStatusChallenge:
		r.authState = AuthStateReauthRequired
		r.status = StateReauthRequired
		r.message = res.Message
	case AuthStatusAuthenticated:
		r.authState = AuthStateAuthenticated
		if r.status == StateReauthRequired {
			r.status = StateConnected
		}
		r.message = res.Message
	case AuthStatusFailed:
		r.authState = AuthStateReauthRequired
		r.status = StateError
		r.message = res.Message
	}
	r.pokeIdleLocked()
	snap := r.snapshotLocked()
	r.mu.Unlock()
	r.sup.emitStatus(snap)
}

func (r *pluginRunner) cancelChallengeOnTimeout(challengeID string) {
	r.mu.Lock()
	if r.auth.checkChallengeID(challengeID) != nil {
		r.mu.Unlock()
		return
	}
	r.auth.clear()
	r.message = "re-auth challenge timed out and was cancelled"
	tr := r.transport
	r.pokeIdleLocked()
	snap := r.snapshotLocked()
	r.mu.Unlock()
	r.sup.emitStatus(snap)

	if tr != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = tr.Call(ctx, MethodAuthSubmit, AuthSubmitParams{
			ChallengeID: challengeID,
			Action:      AuthActionCancel,
		}, nil)
	}
}
