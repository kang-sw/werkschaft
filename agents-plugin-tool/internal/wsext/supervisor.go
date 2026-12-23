package wsext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

const maxStderrLineBytes = 16 * 1024

// LogEntry is a structured log emitted from an adapter's stderr or ext/log.
type LogEntry struct {
	PluginID string         `json:"plugin_id"`
	Source   string         `json:"source"` // "stderr" | "ext/log"
	Level    string         `json:"level"`
	Message  string         `json:"message"`
	Fields   map[string]any `json:"fields,omitempty"`
	At       time.Time      `json:"at"`
}

// PluginSnapshot is the in-memory runtime state of one supervised extension.
// It never carries config_secrets or runtime_session values.
type PluginSnapshot struct {
	ConfigRestartRequired bool     `json:"config_restart_required,omitempty"`
	ConfigApplyAction     string   `json:"config_apply_action,omitempty"`
	ConfigApplyMessage    string   `json:"config_apply_message,omitempty"`
	PluginID              string   `json:"plugin_id"`
	InstanceID            string   `json:"instance_id"`
	Enabled               bool     `json:"enabled"`
	RunMode               string   `json:"run_mode"`
	Running               bool     `json:"running"`
	PID                   int      `json:"pid,omitempty"`
	Status                string   `json:"status,omitempty"`
	RetryAfterMs          int64    `json:"retry_after_ms,omitempty"`
	Message               string   `json:"message,omitempty"`
	AuthState             string   `json:"auth_state,omitempty"`
	Capabilities          []string `json:"capabilities,omitempty"`
	// MailPendingIngest counts mail records whose archive ingestion is
	// pending replay for this plugin (cursor fence engaged). Zero for
	// non-mail plugins.
	MailPendingIngest     int                   `json:"mail_pending_ingest,omitempty"`
	Limits                AdapterLimits         `json:"limits"`
	Progress              *ProgressNotification `json:"progress,omitempty"`
	ActiveChallenge       *ActiveChallenge      `json:"active_challenge,omitempty"`
	CrashCount            int                   `json:"crash_count,omitempty"`
	ManualRestartRequired bool                  `json:"manual_restart_required,omitempty"`
}

// ExtRequestHandler handles additional Ext -> Host JSON-RPC requests (such as
// Phase 3 cache/upsert, sync/cursor_*, and blob/*).
type ExtRequestHandler func(ctx context.Context, pluginID, method string, params json.RawMessage) (any, error)

// ExtNotificationHandler observes additional Ext -> Host notifications (such as
// Phase 3 event/ephemeral).
type ExtNotificationHandler func(pluginID, method string, params json.RawMessage)

// SupervisorOptions configures a per-plugin ws-ext/v1 Supervisor.
type SupervisorOptions struct {
	// BeforeStart optionally refreshes and re-validates a plugin's PluginSpec
	// immediately before process launch (used by local-dev extensions to detect
	// on-disk ws-extension.json changes and enforce ErrTrustConsentRequired).
	// Invoked outside r.mu; write-back to r.spec holds r.mu and checks
	// !r.uninstalled && r.stopEpoch == startEpoch.
	// Nil or non-local plugins perform zero extra disk I/O.
	BeforeStart func(spec PluginSpec) (PluginSpec, error)
	StateStore  *StateStore
	CredStore   *wscred.Store
	Cache       *CacheStore
	Blobs       *BlobStore
	// MailArchive, when non-nil, enables the mail_archive_stream host
	// capability: scoped staging uploads committed into this store.
	// Nil keeps mail adapters on the legacy capped blob path.
	MailArchive *wsmailarchive.Store
	// MailArchiveStagingDir overrides the scoped upload staging directory.
	// Empty derives <state dir>/mail-archive-staging from StateStore.
	MailArchiveStagingDir string
	Ephemeral             *EphemeralBus
	Timing                TimingConfig
	Network               *NetworkOptions // nil or unset TLSVerify defaults to TLSVerify=true
	OnLog                 func(LogEntry)
	OnStatus              func(PluginSnapshot)
	OnRequest             ExtRequestHandler
	OnNotification        ExtNotificationHandler

	// Optional seams for deterministic testing and platform overrides.
	PythonResolver PythonResolver
	LookPath       func(string) (string, error)
	Getenv         func(string) string
	BaseEnv        []string
	GOOS           string
	Now            func() time.Time
}

type blobFetchKey struct {
	pluginID string
	extRef   string
	purpose  string
}

type blobFetchFlight struct {
	done chan struct{}
	res  BlobFetchResult
	err  error
}

// Supervisor manages isolated per-plugin stdio JSON-RPC 2.0 subprocesses.
type Supervisor struct {
	opts   SupervisorOptions
	timing TimingConfig
	netCfg NetworkConfig

	mu          sync.Mutex
	closed      atomic.Bool
	plugins     map[string]*pluginRunner
	blobFetchMu sync.Mutex
	blobFetches map[blobFetchKey]*blobFetchFlight
	mailArchive *mailArchiveStaging

	// Optional test scheduler; set before any runners start.
	dispatchBackgroundSync func(func())
	// Optional test boundary after a -32601 reply, before claiming its generation.
	beforeConfigFallback func()
	// Optional test boundary after fallback shutdown, before startup admission.
	beforeConfigFallbackStart func()
	// Gates outlive runner replacement so saves for one plugin stay ordered.
	configUpdateGates map[string]*sync.Mutex
}

// NewSupervisor creates a Supervisor backed by opts.StateStore and optional
// opts.CredStore, Cache, Blobs, and Ephemeral bus.
func NewSupervisor(opts SupervisorOptions) (*Supervisor, error) {
	if opts.StateStore == nil {
		return nil, errors.New("wsext Supervisor requires a non-nil StateStore")
	}
	netCfg := DefaultNetworkConfig()
	if opts.Network != nil {
		netCfg = opts.Network.Resolve()
	}
	netCfg = NormalizeNetworkConfig(netCfg, opts.Getenv)
	sup := &Supervisor{
		opts:              opts,
		timing:            opts.Timing.withDefaults(),
		netCfg:            netCfg,
		plugins:           map[string]*pluginRunner{},
		configUpdateGates: map[string]*sync.Mutex{},
		blobFetches:       map[blobFetchKey]*blobFetchFlight{},
	}
	if opts.MailArchive != nil {
		dir := opts.MailArchiveStagingDir
		if dir == "" {
			dir = filepath.Join(filepath.Dir(opts.StateStore.Path()), MailArchiveStagingDirName)
		}
		staging, err := newMailArchiveStaging(opts.MailArchive, dir, opts.Now)
		if err != nil {
			return nil, err
		}
		sup.mailArchive = staging
	}
	return sup, nil
}

func (s *Supervisor) now() time.Time {
	if s.opts.Now != nil {
		return s.opts.Now()
	}
	return time.Now()
}

func (s *Supervisor) launchOpts() launchEnvOptions {
	return launchEnvOptions{
		goos:           s.opts.GOOS,
		getenv:         s.opts.Getenv,
		lookPath:       s.opts.LookPath,
		pythonResolver: s.opts.PythonResolver,
		baseEnv:        s.opts.BaseEnv,
	}
}

func (s *Supervisor) emitLog(entry LogEntry) {
	if s.opts.OnLog != nil {
		s.opts.OnLog(entry)
	}
}

func (s *Supervisor) emitStatus(snap PluginSnapshot) {
	if s.opts.OnStatus != nil {
		s.opts.OnStatus(snap)
	}
}

// Register registers an installed extension plugin, ensures its persistent
// state in extensions-state.json (minting instance_id once), and starts its
// subprocess automatically only when enabled and effective run_mode is
// "background". Disabled plugins and "on-demand" plugins spawn 0 processes.
func (s *Supervisor) Register(spec PluginSpec, defaultEnabled bool) (PluginSnapshot, error) {
	if err := ValidatePluginID(spec.ID); err != nil {
		return PluginSnapshot{}, err
	}
	state, _, err := s.opts.StateStore.EnsurePlugin(spec.ID, defaultEnabled)
	if err != nil {
		return PluginSnapshot{}, err
	}

	s.mu.Lock()
	if s.closed.Load() {
		s.mu.Unlock()
		return PluginSnapshot{}, errors.New("supervisor is closed")
	}
	runner, exists := s.plugins[spec.ID]
	if !exists {
		runner = newPluginRunner(s, spec, state)
		s.plugins[spec.ID] = runner
	} else {
		runner.mu.Lock()
		runner.spec = spec
		runner.state = state
		runner.mu.Unlock()
	}
	s.mu.Unlock()

	if state.Enabled && state.EffectiveRunMode(spec.RunMode) == RunModeBackground {
		runner.triggerBackgroundStart()
	}
	return runner.snapshot(), nil
}

// WaitRunning waits until pluginID completes ext/initialize and is running, or
// until ctx expires or the plugin enters manual-restart-required / disabled.
func (s *Supervisor) WaitRunning(ctx context.Context, pluginID string) error {
	runner, err := s.runner(pluginID)
	if err != nil {
		return err
	}
	return runner.waitRunning(ctx)
}

// SetEnabled toggles a registered plugin's enabled flag. Disabling stops any
// running process cleanly (0 processes when disabled); enabling starts a
// background plugin immediately and keeps an on-demand plugin lazy.
func (s *Supervisor) SetEnabled(ctx context.Context, pluginID string, enabled bool) (PluginSnapshot, error) {
	runner, err := s.runner(pluginID)
	if err != nil {
		return PluginSnapshot{}, err
	}
	state, _, err := s.opts.StateStore.SetEnabled(pluginID, enabled)
	if err != nil {
		return PluginSnapshot{}, err
	}
	runner.mu.Lock()
	runner.state = state
	runner.clearConfigApplyLocked()
	runMode := state.EffectiveRunMode(runner.spec.RunMode)
	if enabled {
		runner.manualRestartRequired = false
		runner.crashTimes = nil
		runner.consecutiveCrashes = 0
	}
	runner.mu.Unlock()

	if !enabled {
		runner.stop(ctx)
	} else if runMode == RunModeBackground {
		runner.triggerBackgroundStart()
	}
	snap := runner.snapshot()
	s.emitStatus(snap)
	return snap, nil
}

// SetRunMode updates a registered plugin's run_mode override ("", "background",
// or "on-demand"). Switching an enabled plugin to "background" starts it;
// switching to "on-demand" activates idle shutdown tracking on its running process.
func (s *Supervisor) SetRunMode(ctx context.Context, pluginID, runMode string) (PluginSnapshot, error) {
	runner, err := s.runner(pluginID)
	if err != nil {
		return PluginSnapshot{}, err
	}
	state, _, err := s.opts.StateStore.SetRunMode(pluginID, runMode)
	if err != nil {
		return PluginSnapshot{}, err
	}
	runner.mu.Lock()
	runner.state = state
	effective := state.EffectiveRunMode(runner.spec.RunMode)
	if effective != RunModeBackground {
		runner.syncStartTransport = nil
	}
	enabled := state.Enabled
	running := runner.proc != nil
	if running {
		runner.lastActivity = s.now()
		runner.pokeIdleLocked()
	}
	runner.mu.Unlock()

	if enabled && effective == RunModeBackground {
		runner.triggerBackgroundStart()
	}
	snap := runner.snapshot()
	s.emitStatus(snap)
	return snap, nil
}

// SetConfig persists non-secret config_schema values in extensions-state.json,
// stripping any declared secret/multiline_secret keys as defense-in-depth.
func (s *Supervisor) SetConfig(pluginID string, config map[string]any) (PluginSnapshot, error) {
	runner, err := s.runner(pluginID)
	if err != nil {
		return PluginSnapshot{}, err
	}
	runner.mu.Lock()
	secretKeys := runner.spec.SecretConfigKeys
	runner.mu.Unlock()

	filtered := filterNonSecretConfig(config, secretKeys)
	state, _, err := s.opts.StateStore.SetConfig(pluginID, filtered)
	if err != nil {
		return PluginSnapshot{}, err
	}
	runner.mu.Lock()
	runner.state = state
	runner.mu.Unlock()
	return runner.snapshot(), nil
}

// Restart manually clears crash give-up state, stops any running process, and
// starts a fresh process when the plugin is enabled.
func (s *Supervisor) Restart(ctx context.Context, pluginID string) (PluginSnapshot, error) {
	runner, err := s.runner(pluginID)
	if err != nil {
		return PluginSnapshot{}, err
	}
	runner.stop(ctx)
	runner.mu.Lock()
	runner.clearConfigApplyLocked()
	runner.manualRestartRequired = false
	runner.crashTimes = nil
	runner.consecutiveCrashes = 0
	enabled := runner.state.Enabled
	runner.mu.Unlock()

	if enabled {
		if err := runner.ensureRunning(ctx); err != nil {
			if errors.Is(err, ErrTrustConsentRequired) || errors.Is(err, ErrPluginSpecInvalid) {
				runner.recordStartFailure(err)
			}
			return runner.snapshot(), err
		}
	}
	snap := runner.snapshot()
	s.emitStatus(snap)
	return snap, nil
}

// OnUpgrade cleanly stops a running plugin, updates its PluginSpec while
// preserving extensions-state.json (including instance_id) and wscred
// credentials, and restarts it when enabled and in background mode.
func (s *Supervisor) OnUpgrade(ctx context.Context, spec PluginSpec) (PluginSnapshot, error) {
	runner, err := s.runner(spec.ID)
	if err != nil {
		return s.Register(spec, false)
	}
	runner.stop(ctx)

	runner.mu.Lock()
	runner.spec = spec
	runner.clearConfigApplyLocked()
	runner.manualRestartRequired = false
	runner.crashTimes = nil
	runner.consecutiveCrashes = 0
	enabled := runner.state.Enabled
	effective := runner.state.EffectiveRunMode(spec.RunMode)
	runner.mu.Unlock()

	if enabled && effective == RunModeBackground {
		if err := runner.ensureRunning(ctx); err != nil {
			if errors.Is(err, ErrTrustConsentRequired) || errors.Is(err, ErrPluginSpecInvalid) {
				runner.recordStartFailure(err)
			}
			return runner.snapshot(), err
		}
	}
	snap := runner.snapshot()
	s.emitStatus(snap)
	return snap, nil
}

// OnUninstall cleanly stops a plugin (cancelling any in-flight start), removes
// it from supervision, deletes its extensions-state.json entry, and clears its
// wscred plugin credentials.
func (s *Supervisor) OnUninstall(ctx context.Context, pluginID string) error {
	if err := ValidatePluginID(pluginID); err != nil {
		return err
	}
	s.mu.Lock()
	runner := s.plugins[pluginID]
	delete(s.plugins, pluginID)
	s.mu.Unlock()

	if runner != nil {
		runner.mu.Lock()
		runner.uninstalled = true
		runner.mu.Unlock()
		runner.stop(ctx)
	}
	if _, err := s.opts.StateStore.Delete(pluginID); err != nil {
		return err
	}
	if s.opts.CredStore != nil {
		if _, err := s.opts.CredStore.RemoveExtensionPlugin(pluginID); err != nil {
			return err
		}
	}
	if s.opts.Ephemeral != nil {
		s.opts.Ephemeral.ClearPlugin(pluginID)
	}
	if s.opts.Blobs != nil {
		if err := s.opts.Blobs.RemovePlugin(pluginID); err != nil {
			return err
		}
	}
	if s.opts.Cache != nil {
		if err := s.opts.Cache.DeletePluginData(ctx, pluginID); err != nil && !errors.Is(err, ErrCacheClosed) {
			return err
		}
	}
	return nil
}

// Call invokes a Host -> Ext JSON-RPC 2.0 method on pluginID, lazily starting
// an enabled on-demand plugin when needed. Reserved methods and disabled plugins
// are refused.
func (s *Supervisor) Call(ctx context.Context, pluginID, method string, params any, out any) error {
	if IsReservedMethod(method) {
		return fmt.Errorf("%w: %s", ErrReservedMethod, method)
	}
	runner, err := s.runner(pluginID)
	if err != nil {
		return err
	}
	return runner.call(ctx, method, params, out)
}

// TestConnection invokes ext/test_connection on pluginID and records the
// returned state in the plugin's in-memory status snapshot.
func (s *Supervisor) TestConnection(ctx context.Context, pluginID string) (TestConnectionResult, error) {
	runner, err := s.runner(pluginID)
	if err != nil {
		return TestConnectionResult{}, err
	}
	var res TestConnectionResult
	if err := runner.call(ctx, MethodExtTestConnection, map[string]any{}, &res); err != nil {
		return TestConnectionResult{}, err
	}
	if err := ValidateTestConnectionResult(res); err != nil {
		return TestConnectionResult{}, err
	}
	runner.mu.Lock()
	if res.OK && runner.configApplyAction == ConfigUpdateActionRetryRecommended {
		runner.clearConfigApplyLocked()
	}
	runner.status = res.State
	runner.message = res.Message
	if res.State == StateReauthRequired {
		runner.authState = AuthStateReauthRequired
	} else if res.OK && res.State == StateConnected {
		runner.authState = AuthStateAuthenticated
	}
	snap := runner.snapshotLocked()
	runner.mu.Unlock()
	s.emitStatus(snap)
	return res, nil
}

// SubmitAuth sends user-provided interactive re-auth values for an active
// challenge via auth/submit and advances the multi-step re-auth state machine.
func (s *Supervisor) SubmitAuth(ctx context.Context, pluginID, challengeID string, values map[string]string) (AuthChallengeResult, error) {
	runner, err := s.runner(pluginID)
	if err != nil {
		return AuthChallengeResult{}, err
	}
	runner.mu.Lock()
	if err := runner.auth.checkChallengeID(challengeID); err != nil {
		runner.mu.Unlock()
		return AuthChallengeResult{}, err
	}
	runner.mu.Unlock()

	if values == nil {
		values = map[string]string{}
	}
	var res AuthChallengeResult
	err = runner.call(ctx, MethodAuthSubmit, AuthSubmitParams{
		ChallengeID: challengeID,
		Action:      AuthActionSubmit,
		Values:      values,
	}, &res)
	if err != nil {
		return AuthChallengeResult{}, err
	}
	if err := ValidateAuthChallengeResult(res); err != nil {
		return AuthChallengeResult{}, err
	}
	runner.applyAuthResult(res)
	return res, nil
}

// CancelAuth cancels the active re-auth challenge and notifies the adapter via
// auth/submit with action="cancel".
func (s *Supervisor) CancelAuth(ctx context.Context, pluginID, challengeID string) error {
	runner, err := s.runner(pluginID)
	if err != nil {
		return err
	}
	runner.mu.Lock()
	if err := runner.auth.checkChallengeID(challengeID); err != nil {
		runner.mu.Unlock()
		return err
	}
	runner.auth.clear()
	tr := runner.transport
	runner.pokeIdleLocked()
	snap := runner.snapshotLocked()
	runner.mu.Unlock()
	s.emitStatus(snap)

	if tr != nil {
		_ = tr.Call(ctx, MethodAuthSubmit, AuthSubmitParams{
			ChallengeID: challengeID,
			Action:      AuthActionCancel,
		}, nil)
	}
	return nil
}

// SyncStart starts the plugin's long-lived outbound sync loop via sync/start.
func (s *Supervisor) SyncStart(ctx context.Context, pluginID string) error {
	return s.Call(ctx, pluginID, MethodSyncStart, map[string]any{}, nil)
}

// SyncStop stops the plugin's outbound sync loop cleanly via sync/stop.
func (s *Supervisor) SyncStop(ctx context.Context, pluginID string) error {
	return s.Call(ctx, pluginID, MethodSyncStop, map[string]any{}, nil)
}

// SyncNow triggers an immediate sync via sync/now, optionally scoped to
// conversationExtID.
func (s *Supervisor) SyncNow(ctx context.Context, pluginID, conversationExtID string, workspaceID ...string) error {
	params := SyncNowParams{ConversationExtID: conversationExtID}
	if len(workspaceID) > 0 {
		params.WorkspaceID = workspaceID[0]
	}
	return s.Call(ctx, pluginID, MethodSyncNow, params, nil)
}

// HistoryFetch requests a history backfill page via history/fetch.
func (s *Supervisor) HistoryFetch(ctx context.Context, pluginID string, params HistoryFetchParams) (HistoryFetchResult, error) {
	if strings.TrimSpace(params.ConversationExtID) == "" {
		return HistoryFetchResult{}, errors.New("history/fetch requires conversation_ext_id")
	}
	if params.Direction != "older" && params.Direction != "newer" {
		return HistoryFetchResult{}, fmt.Errorf("history/fetch unsupported direction %q", params.Direction)
	}
	if params.Limit <= 0 {
		return HistoryFetchResult{}, errors.New("history/fetch requires limit > 0")
	}
	// Mail cursor fence: a history/fetch result is only a cursor hint; the
	// records themselves arrive via cache/upsert. Pending ingestion must not
	// return success, but the fetch must still reach the adapter: for a
	// history-only adapter the fetch handler is the only way to replay a
	// failed backfill upsert, so rejecting here would wedge it forever.
	// The fence therefore runs only after the adapter call, on the runner
	// captured here, and withholds the result while pendings remain. When
	// the adapter cannot be reached at all (no live transport and it does
	// not start) while pendings remain, the pending fence is the error
	// reported (with the reach failure chained) instead of a bare
	// transport/start error.
	runner, runnerErr := s.runner(pluginID)
	var res HistoryFetchResult
	if err := s.Call(ctx, pluginID, MethodHistoryFetch, params, &res); err != nil {
		if runnerErr == nil && !runner.liveTransport() {
			if pendingErr := runner.mailPendingError(); pendingErr != nil {
				return HistoryFetchResult{}, fmt.Errorf("%w: history/fetch could not reach adapter: %v", pendingErr, err)
			}
		}
		return HistoryFetchResult{}, err
	}
	if runnerErr == nil {
		// Fail closed if the plugin's runner changed under the call: never
		// silently fence against a different runner's (clean) state.
		current, curErr := s.runner(pluginID)
		if curErr != nil || current != runner {
			if runner.mailTracked() {
				return HistoryFetchResult{}, fmt.Errorf("%w: runner changed during history/fetch; retry history/fetch", ErrMailArchivePending)
			}
		} else if runner.mailTracked() {
			if err := runner.waitMailQuiescent(ctx); err != nil {
				return HistoryFetchResult{}, err
			}
			if err := runner.mailPendingError(); err != nil {
				return HistoryFetchResult{}, err
			}
		}
	}
	return res, nil
}

// BlobFetch triggers on-demand attachment fetching via blob/fetch, deduping
// concurrent in-flight requests on (pluginID, extRef, purpose) so the adapter
// executes only one fetch per in-flight key.
func (s *Supervisor) BlobFetch(ctx context.Context, pluginID, extRef, purpose string) (BlobFetchResult, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return BlobFetchResult{}, err
	}
	if strings.TrimSpace(extRef) == "" {
		return BlobFetchResult{}, errors.New("blob/fetch requires ext_ref")
	}
	switch purpose {
	case "", BlobPurposeThumbnail, BlobPurposeFull, BlobPurposeAvatar, BlobPurposeChallenge:
	default:
		return BlobFetchResult{}, fmt.Errorf("blob/fetch unsupported purpose %q", purpose)
	}
	runner, err := s.runner(pluginID)
	if err != nil {
		return BlobFetchResult{}, err
	}

	key := blobFetchKey{pluginID: pluginID, extRef: extRef, purpose: purpose}
	s.blobFetchMu.Lock()
	flight, existing := s.blobFetches[key]
	if !existing {
		// A shared fetch outlives its waiters. Require a live first caller.
		if err := ctx.Err(); err != nil {
			s.blobFetchMu.Unlock()
			return BlobFetchResult{}, err
		}
		flight = &blobFetchFlight{done: make(chan struct{})}
		s.blobFetches[key] = flight
		go func() {
			defer func() {
				s.blobFetchMu.Lock()
				delete(s.blobFetches, key)
				s.blobFetchMu.Unlock()
				close(flight.done)
			}()
			callCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			var res BlobFetchResult
			callErr := runner.call(callCtx, MethodBlobFetch, BlobFetchParams{
				ExtRef:  extRef,
				Purpose: purpose,
			}, &res)
			if callErr == nil {
				if err := ValidateBlobID(res.BlobID); err != nil {
					callErr = fmt.Errorf("blob/fetch returned invalid blob_id: %w", err)
				}
			}
			flight.res = res
			flight.err = callErr
		}()
	}
	s.blobFetchMu.Unlock()

	select {
	case <-flight.done:
		return flight.res, flight.err
	case <-ctx.Done():
		return BlobFetchResult{}, ctx.Err()
	}
}

// HTTPRequest forwards a validated loopback webhook request to ext/http_request.
func (s *Supervisor) HTTPRequest(ctx context.Context, pluginID string, params HTTPRequestParams) (HTTPRequestResult, error) {
	var res HTTPRequestResult
	if err := s.Call(ctx, pluginID, MethodExtHTTPRequest, params, &res); err != nil {
		return HTTPRequestResult{}, err
	}
	return res, nil
}

// OAuthCallback forwards a loopback OAuth callback query string to
// ext/oauth_callback and updates the plugin's interactive auth state machine.
func (s *Supervisor) OAuthCallback(ctx context.Context, pluginID, query string) (AuthChallengeResult, error) {
	runner, err := s.runner(pluginID)
	if err != nil {
		return AuthChallengeResult{}, err
	}
	var res AuthChallengeResult
	if err := runner.call(ctx, MethodExtOAuthCallback, OAuthCallbackParams{Query: query}, &res); err != nil {
		return AuthChallengeResult{}, err
	}
	if err := ValidateAuthChallengeResult(res); err != nil {
		return AuthChallengeResult{}, err
	}
	runner.applyAuthResult(res)
	return res, nil
}

// PluginSpec returns a copy of the registered PluginSpec for pluginID if present.
func (s *Supervisor) PluginSpec(pluginID string) (PluginSpec, bool) {
	s.mu.Lock()
	r, ok := s.plugins[pluginID]
	s.mu.Unlock()
	if !ok {
		return PluginSpec{}, false
	}
	r.mu.Lock()
	spec := r.spec
	spec.Command = slices.Clone(spec.Command)
	spec.SecretConfigKeys = slices.Clone(spec.SecretConfigKeys)
	r.mu.Unlock()
	return spec, true
}

// Snapshot returns the current in-memory snapshot for pluginID.
func (s *Supervisor) Snapshot(pluginID string) (PluginSnapshot, bool) {
	s.mu.Lock()
	runner, ok := s.plugins[pluginID]
	s.mu.Unlock()
	if !ok {
		return PluginSnapshot{}, false
	}
	return runner.snapshot(), true
}

// Snapshots returns sorted snapshots for all registered plugins.
func (s *Supervisor) Snapshots() []PluginSnapshot {
	s.mu.Lock()
	runners := make([]*pluginRunner, 0, len(s.plugins))
	for _, r := range s.plugins {
		runners = append(runners, r)
	}
	s.mu.Unlock()
	out := make([]PluginSnapshot, 0, len(runners))
	for _, r := range runners {
		out = append(out, r.snapshot())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PluginID < out[j].PluginID })
	return out
}

// Close stops all supervised plugins cleanly in parallel.
func (s *Supervisor) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed.Load() {
		s.mu.Unlock()
		return nil
	}
	s.closed.Store(true)
	runners := make([]*pluginRunner, 0, len(s.plugins))
	for _, r := range s.plugins {
		runners = append(runners, r)
	}
	s.mu.Unlock()

	var wg sync.WaitGroup
	for _, r := range runners {
		wg.Add(1)
		go func(pr *pluginRunner) {
			defer wg.Done()
			pr.stop(ctx)
		}(r)
	}
	wg.Wait()
	return nil
}

func (s *Supervisor) runner(pluginID string) (*pluginRunner, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.plugins[pluginID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrPluginNotFound, pluginID)
	}
	return r, nil
}
