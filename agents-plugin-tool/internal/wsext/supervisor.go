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
