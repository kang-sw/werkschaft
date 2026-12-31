package wsremote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type BridgeMailbox interface {
	BindingManager
	RemoteIngress
	OutboxConsumer
	RevokeClient(string) error
}

type WebPushDelivery interface {
	Send(context.Context, DevicePushRecord, WebPushPayload) (expired bool, err error)
}

type BridgeOptions struct {
	SessionInbox               func(string) (string, bool)
	Store                      *BridgeStore
	Mailbox                    BridgeMailbox
	Directory                  SessionDirectoryProvider
	RemoteFactory              func(RelayWSTransportOptions) (RemoteTransport, error)
	HTTPClient                 *http.Client
	PushSender                 WebPushDelivery
	CFDeploy                   CFDeployOptions
	Now                        func() time.Time
	AfterFunc                  func(time.Duration, func()) func()
	DirectoryDebounceDelay     time.Duration
	DirectoryDebounceMax       time.Duration
	MeshDirectoryDebounceDelay time.Duration
	MeshDirectoryDebounceMax   time.Duration
	Logf                       func(string, ...any)
	CloseTimeout               time.Duration
	RetryInitial               time.Duration
	RetryMax                   time.Duration
	AckTimeout                 time.Duration
	PushCooldown               time.Duration
	MeshNotice                 func(string, string) error
	MeshNotices                MeshNoticeSink
}

type ServeStatusView struct {
	PWAOrigin         string          `json:"pwa_origin"`
	PWAOriginOverride string          `json:"pwa_origin_override"`
	TransportKind     TransportKind   `json:"transport_kind"`
	HostID            string          `json:"host_id"`
	HostName          string          `json:"host_name"`
	RelayURL          string          `json:"relay_url"`
	HasHostToken      bool            `json:"has_host_token"`
	ConnectionState   ConnectionState `json:"connection_state"`
	LastError         string          `json:"last_error"`
	PairedCount       int             `json:"paired_count"`
	WorkerName        string          `json:"worker_name,omitempty"`
	HasStagedCFWorker bool            `json:"has_staged_cf_worker"`
	CanVerifyOnly     bool            `json:"can_verify_only"`
	// ProtectionWarning is a fixed, path-free notice shown while the keyring
	// uses the reduced-protection salt-only protector.
	ProtectionWarning string `json:"protection_warning,omitempty"`
}

type ServeConfigUpdate struct {
	TransportKind TransportKind `json:"transport_kind"`
	RelayURL      string        `json:"relay_url"`
	HostToken     string        `json:"host_token"`
	HostName      string        `json:"host_name"`
}

func (ServeConfigUpdate) String() string     { return "ServeConfigUpdate{credentials redacted}" }
func (s ServeConfigUpdate) GoString() string { return s.String() }

type DeviceView struct {
	DeviceID    string    `json:"device_id"`
	Label       string    `json:"label"`
	Kind        string    `json:"kind"`
	Online      bool      `json:"online"`
	PushEnabled bool      `json:"push_enabled"`
	PairedAt    time.Time `json:"paired_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
}

type bridgeCall struct {
	run  func() error
	done chan error
}
type bridgeFlight struct {
	slotID string
	row    OutboxRow
	sentAt time.Time
}
type bridgeRetry struct {
	next  time.Time
	delay time.Duration
}
type bridgePush struct {
	device  PairedDevice
	seq     int64
	payload WebPushPayload
}
type bridgePushResult struct {
	job     bridgePush
	expired bool
}

// Bridge owns transport lifecycle and serializes admission, revocation, cursors,
// and outbox ACKs. Stores belong to the caller and outlive Close.
type Bridge struct {
	attachment                     bridgeAttachmentCapabilities
	room                           bridgeRoomCapabilities
	roomSync                       bridgeRoomSync
	onRoomSyncGained               func(RoomOwnerSlot)
	lifecycle                      sync.Mutex
	mu                             sync.RWMutex
	opts                           BridgeOptions
	local                          *LocalDirectTransport
	remote                         RemoteTransport
	migration                      bridgeMigration
	relay                          *RelayHTTPClient
	pairing                        *PairingManager
	deploy                         *CFDeployRunner
	account                        *AccountManager
	mesh                           *MeshEngine
	ctx                            context.Context
	cancel                         context.CancelFunc
	done                           chan struct{}
	started, closed                bool
	online                         map[string]bool
	turns                          map[string]string
	publishedTurns                 map[string]string
	pendingTurns                   map[string]string
	calls                          chan bridgeCall
	wake, directoryWake, localWake chan struct{}
	dirTimerWake                   chan struct{}
	directoryImmediate             atomic.Bool
	directoryStructural            atomic.Bool
	connState                      atomic.Int32
	nextRemoteGen                  atomic.Uint64
	connStateMu                    sync.Mutex // leaf lock serializing generation checks with connState writes
	activeRemoteGen                uint64
	remoteHasCallback              bool
	pushJobs                       chan bridgePush
	pushResults                    chan bridgePushResult
	workers                        sync.WaitGroup

	// Event-loop-owned state, never accessed by cached views.
	dirDebounce       directoryDebouncer
	dirBuild          directoryBuildGate
	dirPendingEntries []SessionDirectoryEntry
	dirPendingTurns   map[string]string
	shutdownSendCtx   context.Context
	flights           map[string]bridgeFlight
	retries           map[int64]bridgeRetry
	localSent         map[int64]bool
	localGeneration   uint64
	pushed            map[int64]bool
	pushPending       []bridgePush
	pushAlerts        map[pushCooldownKey]time.Time
	inbound           []TransportEvent
	lastDirectory     []SessionDirectoryEntry
	lastRemote        []SessionDirectoryEntry
	lastDirRev        uint64
	lastDirValid      bool
	dirCache          bridgeDirectoryCache
	recoverPairs      bool
	pairRecoveryAt    time.Time
	inboundRetry      time.Time
}

func NewBridge(opts BridgeOptions) (*Bridge, error) {
	if opts.Store == nil || opts.Mailbox == nil {
		return nil, errors.New("wsremote: bridge store and mailbox are required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	normalizeDirectoryDebounceOptions(&opts)
	if opts.RemoteFactory == nil {
		opts.RemoteFactory = func(o RelayWSTransportOptions) (RemoteTransport, error) { return NewRelayWSTransport(o) }
	}
	if opts.PushSender == nil {
		opts.PushSender = &WebPushSender{HTTPClient: opts.HTTPClient, Now: opts.Now}
	}
	if opts.RetryInitial <= 0 {
		opts.RetryInitial = time.Second
	}
	if opts.RetryMax <= 0 {
		opts.RetryMax = 30 * time.Second
	}
	if opts.RetryMax < opts.RetryInitial {
		opts.RetryMax = opts.RetryInitial
	}
	if opts.PushCooldown <= 0 {
		opts.PushCooldown = 10 * time.Second
	}
	if opts.AckTimeout <= 0 {
		opts.AckTimeout = 30 * time.Second
	}
	dirTimerWake := make(chan struct{}, 1)
	directoryWake := make(chan struct{}, 1)
	b := &Bridge{opts: opts, local: NewLocalDirectTransport(), done: make(chan struct{}),
		online: map[string]bool{}, turns: map[string]string{}, publishedTurns: map[string]string{}, pendingTurns: map[string]string{},
		calls: make(chan bridgeCall), wake: make(chan struct{}, 1), directoryWake: directoryWake, localWake: make(chan struct{}, 1),
		dirTimerWake: dirTimerWake, dirDebounce: newDirectoryDebouncer(opts, opts.DirectoryDebounceDelay, opts.DirectoryDebounceMax, dirTimerWake),
		dirBuild: newDirectoryBuildGate(opts, opts.DirectoryDebounceDelay, directoryWake),
		pushJobs: make(chan bridgePush, 64), pushResults: make(chan bridgePushResult, 64),
		flights: map[string]bridgeFlight{}, retries: map[int64]bridgeRetry{}, localSent: map[int64]bool{}, pushed: map[int64]bool{}}
	cf := opts.CFDeploy
	cf.Store = opts.Store
	if cf.HTTPClient == nil {
		cf.HTTPClient = opts.HTTPClient
	}
	progress := cf.OnProgress
	cf.OnProgress = func(s CFDeployStatus) {
		raw, _ := json.Marshal(struct {
			Type string `json:"type"`
			CFDeployStatus
		}{"cf_deploy_progress", s})
		b.local.BroadcastRaw(raw)
		if progress != nil {
			progress(s)
		}
	}
	cf.OnConnect = func(ctx context.Context, c ServeConfig) error {
		return b.call(ctx, func() error { return b.resetRemote(c) })
	}
	b.deploy = NewCFDeployRunner(cf)
	if err := b.initAccount(); err != nil {
		return nil, err
	}
	b.initRoomCapabilities()
	b.initMesh()
	b.initRoomSync()
	b.initAttachmentContext()
	return b, nil
}

func (b *Bridge) String() string   { return "Bridge{credentials redacted}" }
func (b *Bridge) GoString() string { return b.String() }

// ConnectionState returns the bridge's current remote transport state via an
// atomic read without acquiring locks or scanning persistent stores.
func (b *Bridge) ConnectionState() ConnectionState {
	if b == nil {
		return ConnDisconnected
	}
	return connectionStateFromInt32(b.connState.Load())
}

func (b *Bridge) clearConnState() {
	b.connStateMu.Lock()
	b.activeRemoteGen = 0
	b.remoteHasCallback = false
	b.connState.Store(connectionStateToInt32(ConnDisconnected))
	b.connStateMu.Unlock()
}

func (b *Bridge) activateConnGen(gen uint64) {
	b.connStateMu.Lock()
	b.activeRemoteGen = gen
	b.remoteHasCallback = false
	b.connStateMu.Unlock()
}

func (b *Bridge) recordConnStateFromCallback(gen uint64, state ConnectionState) {
	b.connStateMu.Lock()
	if b.activeRemoteGen == gen {
		b.remoteHasCallback = true
		b.connState.Store(connectionStateToInt32(state))
	}
	b.connStateMu.Unlock()
}

func (b *Bridge) recordConnStateFallback(gen uint64, state ConnectionState) {
	b.connStateMu.Lock()
	if b.activeRemoteGen != 0 && (gen == 0 || b.activeRemoteGen == gen) && !b.remoteHasCallback {
		b.connState.Store(connectionStateToInt32(state))
	}
	b.connStateMu.Unlock()
}

func (b *Bridge) Start(ctx context.Context) error {
	b.lifecycle.Lock()
	defer b.lifecycle.Unlock()
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	if b.started {
		b.mu.Unlock()
		return nil
	}
	if err := ctx.Err(); err != nil {
		b.mu.Unlock()
		return err
	}
	b.ctx, b.cancel = context.WithCancel(ctx)
	b.mu.Unlock()
	if err := b.resetRemote(b.opts.Store.ServeConfig()); err != nil {
		b.cancel()
		return err
	}
	b.mu.Lock()
	b.started = true
	b.mu.Unlock()
	snap := b.directorySnapshot()
	b.lastDirectory = snap.entries
	b.lastRemote = snap.remote
	b.lastDirRev = snap.rev
	b.lastDirValid = true
	b.dirBuild.rev, b.dirBuild.valid = snap.rev, true
	b.seedPublishedTurns(b.lastDirectory)
	b.workers.Add(1)
	go b.pushWorker()
	b.startAttachmentJobs()
	b.startTransfers()
	go b.run()
	b.workers.Add(1)
	go func() { defer b.workers.Done(); b.account.Run(b.ctx) }()
	if b.mesh != nil {
		b.mesh.started.Store(true)
		b.workers.Add(1)
		go func() { defer b.workers.Done(); b.mesh.run(b.ctx) }()
	}
	return nil
}

func (b *Bridge) Close() error {
	b.lifecycle.Lock()
	defer b.lifecycle.Unlock()
	b.mu.RLock()
	started, closed, runCtx := b.started, b.closed, b.ctx
	b.mu.RUnlock()
	if closed {
		return nil
	}
	// Flush any pending debounced directory update while transports are open.
	if started && runCtx != nil && runCtx.Err() == nil {
		b.flushPendingDirectoryOnShutdown(runCtx)
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	b.clearConnState()
	started = b.started
	if b.cancel != nil {
		b.cancel()
	}
	b.mu.Unlock()
	if !started {
		b.stopDirectoryTimers()
		if b.mesh != nil {
			b.mesh.stopDirectoryTimers()
		}
	}
	budget := b.opts.CloseTimeout
	if budget <= 0 {
		budget = 5 * time.Second
	}
	timer := time.NewTimer(budget)
	defer timer.Stop()
	joined := make(chan error, 1)
	go func() {
		var err error
		if b.deploy != nil {
			err = b.deploy.Close()
		}
		if started {
			<-b.done
			b.workers.Wait()
		} else if b.local != nil {
			err = errors.Join(err, b.local.Close())
		}
		joined <- err
	}()
	var err error
	select {
	case err = <-joined:
	case <-timer.C:
		if b.opts.Logf != nil {
			b.opts.Logf("wsremote: shutdown join deadline expired after %s", budget)
		}
	}

	b.clearAttachmentRelay()
	return err
}

func (b *Bridge) call(ctx context.Context, fn func() error) error {
	b.mu.RLock()
	runCtx, started, closed := b.ctx, b.started, b.closed
	b.mu.RUnlock()
	if closed {
		return ErrClosed
	}
	if !started {
		return errors.New("wsremote: bridge is not started")
	}
	c := bridgeCall{run: func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return fn()
	}, done: make(chan error, 1)}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-runCtx.Done():
		return ErrClosed
	case <-b.done:
		return ErrClosed
	case b.calls <- c:
	}
	// Once dispatched, join the command before returning unless the loop exits.
	select {
	case err := <-c.done:
		return err
	case <-b.done:
		return ErrClosed
	}
}

func (b *Bridge) resetRemote(c ServeConfig) error {
	b.clearAttachmentRelay()
	var remote RemoteTransport
	var relay *RelayHTTPClient
	var err error
	var candGen uint64
	var sawStateCallback atomic.Bool
	if c.TransportKind != TransportLocalOnly {
		relay, err = NewRelayHTTPClient(c.RelayURL, c.HostID, c.HostToken, b.opts.HTTPClient)
		if err != nil {
			return err
		}
		key := bridgeWatermarkKey(c)
		candGen = b.nextRemoteGen.Add(1)
		remote, err = b.opts.RemoteFactory(RelayWSTransportOptions{RelayURL: c.RelayURL, HostID: c.HostID, HostToken: c.HostToken,
			AfterSeq: func() uint64 { return b.opts.Store.Watermark(key) },
			OnStateChange: func(state ConnectionState) {
				sawStateCallback.Store(true)
				b.recordConnStateFromCallback(candGen, state)
			},
			HTTPClient: b.opts.HTTPClient, Logf: b.opts.Logf})
		if err != nil {
			return err
		}
	}
	b.clearConnState()
	b.mu.Lock()
	old := b.remote
	b.remote, b.relay = nil, nil
	b.pairing = nil
	b.online = map[string]bool{}
	b.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	b.flights = map[string]bridgeFlight{}
	b.inbound = nil
	b.inboundRetry = time.Time{}
	b.recoverPairs = remote != nil
	b.pairRecoveryAt = time.Time{}
	b.retries = map[int64]bridgeRetry{}
	if remote != nil {
		b.activateConnGen(candGen)
		if err = remote.Connect(b.ctx); err != nil {
			b.clearConnState()
			_ = remote.Close()
			return err
		}
		if !sawStateCallback.Load() {
			if st := remote.Status().State; st != "" {
				b.recordConnStateFallback(candGen, st)
			}
		}
	}
	b.mu.Lock()
	b.remote, b.relay = remote, relay
	if relay != nil {
		b.pairing = NewPairingManager(b.opts.Store, relay)
		b.pairing.warn = b.warn
		b.pairing.account = b.account
	}
	b.mu.Unlock()
	b.resetAttachmentRelay(c)
	return b.resetLegacyRemote()
}

func bridgeNonzeroTime(at, fallback time.Time) time.Time {
	if at.IsZero() {
		at = fallback
	}
	if at.IsZero() {
		at = time.Unix(0, 0)
	}
	return at.UTC()
}

func bridgeWatermarkKey(c ServeConfig) string {
	base, err := RelayHTTPBaseURL(c.RelayURL)
	if err != nil {
		base = c.RelayURL
	}
	return tuple(c.HostID, base)
}

func (b *Bridge) run() {
	defer close(b.done)
	defer b.stopDirectoryTimers()
	defer func() {
		b.closeLegacyRemote()
		if b.remote != nil {
			_ = b.remote.Close()
		}
		_ = b.local.Close()
	}()
	outbox := b.opts.Mailbox.SubscribeOutbox()
	roomSync := b.subscribeRoomSync()
	// The ticker bounds retry work and also repairs a missed wake. Heartbeats
	// live in the transport and perform no BridgeStore reads from disk.
	ticker := time.NewTicker(b.opts.RetryInitial)
	defer ticker.Stop()
	b.drain()
	for {
		var frames <-chan TransportEvent
		if b.remote != nil {
			frames = b.remote.Frames()
		}
		select {
		case <-b.ctx.Done():
			return
		case c := <-b.calls:
			c.done <- c.run()
		case ev, ok := <-b.local.Frames():
			if !ok {
				return
			}
			b.localEvent(ev)
		case ev, ok := <-frames:
			if ok {
				b.accountRemoteEvent(ev)
			} else {
				b.clearConnState()
				b.mu.Lock()
				b.remote = nil
				b.online = map[string]bool{}
				b.mu.Unlock()
				b.flights = map[string]bridgeFlight{}
				b.restoreLegacyOnline()
			}
		case ev, ok := <-b.legacyFrames():
			if ok {
				b.legacyRemoteEvent(ev)
			} else {
				b.closeLegacyRemote()
			}
		case <-outbox:
		case <-roomSync:
		case <-b.wake:
		case <-b.localWake:
		case <-b.directoryWake:
			b.handleDirectoryWake()
		case <-b.dirTimerWake:
			if b.dirDebounce.due() {
				b.publishDirectory()
			}
		case result := <-b.pushResults:
			b.completePush(result)
		case <-ticker.C:
			b.expireFlights()
			b.wakeTransfers()
			if b.recoverPairs {
				b.recoverPairing()
			}
		}
		b.processInbound()
		b.processLegacyInbound()
		b.drain()
		b.flushPush()
	}
}

func (b *Bridge) warn(message string) {
	if b.opts.Logf != nil {
		b.opts.Logf("%s", message)
	}
}

func signalBridge(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (b *Bridge) LocalTransport() *LocalDirectTransport { return b.local }
func (b *Bridge) NotifyLocalAttached()                  { signalBridge(b.localWake) }
func (b *Bridge) SetSessionBinding(replyID string, mode BindingMode) (SessionDirectoryEntry, error) {
	if b.opts.Directory == nil {
		return SessionDirectoryEntry{}, refusal(InvalidRequest, "session directory unavailable")
	}
	if _, ok := b.opts.Directory.GetSession(replyID); !ok {
		return SessionDirectoryEntry{}, refusal(InvalidRequest, "unknown session")
	}
	if err := b.opts.Mailbox.SetBinding(replyID, mode); err != nil {
		return SessionDirectoryEntry{}, err
	}
	b.markDirectoryImmediate()
	b.NotifyDirectoryChanged()
	for _, entry := range b.directorySnapshot().entries {
		if entry.SessionReplyID == replyID {
			return entry, nil
		}
	}
	entry, _ := b.opts.Directory.GetSession(replyID)
	entry.BindingMode = mode
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = bridgeNonzeroTime(b.opts.Store.HostIdentity().CreatedAt, b.opts.Now())
	}
	return entry, nil
}

func (b *Bridge) InitialLocalSnapshot() ([]byte, error) {
	return b.attachmentSnapshot(b.directorySnapshot().entries, true)
}

func (b *Bridge) publishDirectory() {
	// Consume before reading, never in a reset after the provider runs.
	b.takeDirectorySignals(false)
	b.dirBuild.cancel()
	b.resetDirDebounce()
	b.publishRoomCapability()
	b.publishAttachmentCapability()
	// Drain pendingTurns before taking directorySnapshot so any turn transition
	// drained here is guaranteed to appear in snap (its invalidation is atomic
	// with b.turns/pendingTurns under b.mu).
	_, turns := b.consumePendingDirectoryTurns()
	snap := b.directorySnapshot()
	if b.dirBuild.valid || snap.retryRev != 0 {
		b.dirBuild.observe(snap, &b.dirDebounce)
	} else {
		b.dirBuild.rev, b.dirBuild.valid = snap.rev, true
	}
	if !b.lastDirValid || b.lastDirRev != snap.rev {
		b.publishDelta(b.lastDirectory, snap.entries, false)
		b.publishDelta(b.lastRemote, snap.remote, true)
		b.lastDirectory = snap.entries
		b.lastRemote = snap.remote
		b.lastDirRev = snap.rev
		b.lastDirValid = true
	}
	b.recordPublishedTurns(snap.entries, turns)
	if len(turns) == 0 {
		return
	}
	for _, entry := range snap.entries {
		state, ok := turns[entry.SessionReplyID]
		if !ok || (state != "busy" && state != "idle") {
			continue
		}
		id, err := RandomEnvelopeID()
		if err != nil {
			continue
		}
		status := "turn_" + state
		raw, _ := json.Marshal(TurnStatusEnvelope{V: 1, Type: "turn_status", EventID: id, SessionReplyID: entry.SessionReplyID, Status: status, SubagentCount: &entry.SubagentCount, BackgroundTaskCount: &entry.BackgroundTaskCount, TS: stamp(b.opts.Now())})
		b.local.BroadcastRaw(raw)
		if entry.BindingMode == RemoteBound {
			b.sendOnline(raw)
		}
	}
}

func (b *Bridge) publishDelta(before, after []SessionDirectoryEntry, remote bool) {
	upsert, remove := DiffSessionDirectories(before, after)
	if len(upsert) == 0 && len(remove) == 0 {
		return
	}
	raw, _ := json.Marshal(DirectoryDeltaEnvelope{1, "directory_delta", upsert, remove, stamp(b.opts.Now())})
	if remote {
		b.sendOnline(raw)
	} else {
		b.local.BroadcastRaw(raw)
	}
}

func (b *Bridge) sendOnline(raw []byte) {
	for _, d := range b.opts.Store.ListDevices() {
		if b.isOnline(d.SlotID) {
			_ = b.sendEphemeral(d, raw)
		}
	}
}
func (b *Bridge) isOnline(slot string) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.online[slot]
}
func (b *Bridge) deviceForSlot(slot string) (PairedDevice, bool) {
	if slot == LocalDrawerClientID {
		return PairedDevice{}, false
	}
	for _, d := range b.opts.Store.ListDevices() {
		if d.SlotID == slot {
			return d, true
		}
	}
	return PairedDevice{}, false
}
func (b *Bridge) sendEphemeral(d PairedDevice, raw []byte) error {
	id, err := RandomEnvelopeID()
	if err != nil {
		return err
	}
	return b.sendEncrypted(d, id, raw)
}
func (b *Bridge) sendEncrypted(d PairedDevice, id string, raw []byte) error {
	remote := b.transportForSlot(d.SlotID)
	if remote == nil {
		return errors.New("wsremote: remote transport unavailable")
	}
	h := b.opts.Store.HostIdentity()
	keys, err := DeriveDirectionalKeys(h.PrivateKey, d.PublicKey, h.HostID, d.SlotID)
	if err != nil {
		return err
	}
	ct, err := SealEnvelope(keys.H2D, h.HostID, d.SlotID, "h2d", id, raw)
	if err != nil {
		return err
	}
	sendCtx := b.ctx
	if b.shutdownSendCtx != nil {
		sendCtx = b.shutdownSendCtx
	}
	return remote.Send(sendCtx, TransportEnvelope{Kind: TransportSendEnvelope, SlotID: d.SlotID, EnvelopeID: id, Ciphertext: ct})
}
