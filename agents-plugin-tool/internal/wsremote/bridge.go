package wsremote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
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
	SessionInbox           func(string) (string, bool)
	Store                  *BridgeStore
	Mailbox                BridgeMailbox
	Directory              SessionDirectoryProvider
	RemoteFactory          func(RelayWSTransportOptions) (RemoteTransport, error)
	HTTPClient             *http.Client
	PushSender             WebPushDelivery
	CFDeploy               CFDeployOptions
	Now                    func() time.Time
	AfterFunc              func(time.Duration, func()) func()
	DirectoryDebounceDelay time.Duration
	DirectoryDebounceMax   time.Duration
	Logf                   func(string, ...any)
	RetryInitial           time.Duration
	RetryMax               time.Duration
	AckTimeout             time.Duration
	PushCooldown           time.Duration
	MeshNotice             func(string, string) error
	MeshNotices            MeshNoticeSink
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
	pushJobs                       chan bridgePush
	pushResults                    chan bridgePushResult
	workers                        sync.WaitGroup

	// Event-loop-owned state, never accessed by cached views.
	dirDebounce       directoryDebouncer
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

type bridgeDirectorySnapshot struct {
	rev     uint64
	entries []SessionDirectoryEntry
	remote  []SessionDirectoryEntry
}

type bridgeDirectoryCache struct {
	buildMu  sync.Mutex
	mu       sync.RWMutex
	rev      uint64
	builtRev uint64
	valid    bool
	snap     bridgeDirectorySnapshot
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
	b := &Bridge{opts: opts, local: NewLocalDirectTransport(), done: make(chan struct{}),
		online: map[string]bool{}, turns: map[string]string{}, publishedTurns: map[string]string{}, pendingTurns: map[string]string{},
		calls: make(chan bridgeCall), wake: make(chan struct{}, 1), directoryWake: make(chan struct{}, 1), localWake: make(chan struct{}, 1),
		dirTimerWake: dirTimerWake, dirDebounce: newDirectoryDebouncer(opts, dirTimerWake),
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
	started = b.started
	if b.cancel != nil {
		b.cancel()
	}
	b.mu.Unlock()
	err := b.deploy.Close()
	if started {
		<-b.done
		b.workers.Wait()
	} else {
		err = errors.Join(err, b.local.Close())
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
	if c.TransportKind != TransportLocalOnly {
		relay, err = NewRelayHTTPClient(c.RelayURL, c.HostID, c.HostToken, b.opts.HTTPClient)
		if err != nil {
			return err
		}
		key := bridgeWatermarkKey(c)
		remote, err = b.opts.RemoteFactory(RelayWSTransportOptions{RelayURL: c.RelayURL, HostID: c.HostID, HostToken: c.HostToken,
			AfterSeq: func() uint64 { return b.opts.Store.Watermark(key) }, HTTPClient: b.opts.HTTPClient, Logf: b.opts.Logf})
		if err != nil {
			return err
		}
	}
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
		if err = remote.Connect(b.ctx); err != nil {
			_ = remote.Close()
			return err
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
	defer b.dirDebounce.reset()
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
func (b *Bridge) invalidateDirectory() {
	b.dirCache.mu.Lock()
	b.dirCache.rev++
	b.dirCache.mu.Unlock()
}

func (b *Bridge) NotifyDirectoryChanged() {
	b.invalidateDirectory()
	b.signalDirectory()
}

func (b *Bridge) signalDirectory() {
	signalBridge(b.directoryWake)
	if b.mesh != nil {
		signalBridge(b.mesh.wake)
	}
}
func (b *Bridge) NotifyTurnState(replyID, turnState string) {
	b.NotifySessionState(replyID, turnState, false)
}
func (b *Bridge) NotifySessionState(replyID, turnState string, directoryChanged bool) {
	b.mu.Lock()
	changed := directoryChanged
	stoppedTransition := false
	if turnState == "busy" || turnState == "idle" || turnState == "stopped" {
		prev := b.turns[replyID]
		if prev != turnState {
			b.turns[replyID] = turnState
			published, hasPublished := b.publishedTurns[replyID]
			if hasPublished && published == turnState {
				delete(b.pendingTurns, replyID)
			} else {
				b.pendingTurns[replyID] = turnState
			}
			changed = true
			stoppedTransition = turnState == "stopped" || prev == "stopped"
		}
	}
	if changed {
		// Publish cannot drain a pending turn before its cache invalidation.
		// Cache builders never hold dirCache.mu while acquiring b.mu.
		b.invalidateDirectory()
	}
	b.mu.Unlock()
	if stoppedTransition {
		b.markDirectoryImmediate()
	}
	if changed {
		b.signalDirectory()
	}
}

func cloneDirectoryEntries(entries []SessionDirectoryEntry) []SessionDirectoryEntry {
	out := make([]SessionDirectoryEntry, len(entries))
	copy(out, entries)
	return out
}

func (b *Bridge) directoryRevision() uint64 {
	b.dirCache.mu.RLock()
	defer b.dirCache.mu.RUnlock()
	return b.dirCache.rev
}

func (b *Bridge) directorySnapshot() bridgeDirectorySnapshot {
	b.dirCache.mu.RLock()
	if b.dirCache.valid && b.dirCache.builtRev == b.dirCache.rev {
		snap := b.dirCache.snap
		b.dirCache.mu.RUnlock()
		return snap
	}
	b.dirCache.mu.RUnlock()

	b.dirCache.buildMu.Lock()
	defer b.dirCache.buildMu.Unlock()

	const maxBuildAttempts = 8
	for attempt := 0; attempt < maxBuildAttempts; attempt++ {
		b.dirCache.mu.RLock()
		if b.dirCache.valid && b.dirCache.builtRev == b.dirCache.rev {
			snap := b.dirCache.snap
			b.dirCache.mu.RUnlock()
			return snap
		}
		targetRev := b.dirCache.rev
		b.dirCache.mu.RUnlock()

		entries := b.buildDirectory()
		snap := bridgeDirectorySnapshot{
			rev:     targetRev,
			entries: entries,
			remote:  FilterRemoteSessions(entries),
		}

		b.dirCache.mu.Lock()
		if b.dirCache.rev == targetRev {
			b.dirCache.builtRev = targetRev
			b.dirCache.valid = true
			b.dirCache.snap = snap
			b.dirCache.mu.Unlock()
			return snap
		}
		b.dirCache.mu.Unlock()
		if attempt == maxBuildAttempts-1 {
			return snap
		}
	}
	return bridgeDirectorySnapshot{entries: []SessionDirectoryEntry{}, remote: []SessionDirectoryEntry{}}
}

func (b *Bridge) ListSessions() []SessionDirectoryEntry {
	return cloneDirectoryEntries(b.directorySnapshot().entries)
}

func (b *Bridge) buildDirectory() []SessionDirectoryEntry {
	turns := b.snapshotTurns()
	entries := []SessionDirectoryEntry{}
	if b.opts.Directory != nil {
		entries = append(entries, b.opts.Directory.ListSessions()...)
	}
	bindings, _ := b.opts.Mailbox.ListBindings()
	byID := map[string]BindingRecord{}
	for _, binding := range bindings {
		byID[binding.SessionReplyID] = binding
	}
	host := b.opts.Store.HostIdentity()
	out := make([]SessionDirectoryEntry, 0, len(entries))
	for _, entry := range entries {
		entry.BindingMode = Unbound
		if binding, ok := byID[entry.SessionReplyID]; ok {
			entry.BindingMode = binding.Mode
			if entry.UpdatedAt.Before(binding.UpdatedAt) {
				entry.UpdatedAt = binding.UpdatedAt
			}
		}
		entry.RemoteWakeable = entry.RemoteWakeable && entry.BindingMode == RemoteBound
		if turn, ok := turns[entry.SessionReplyID]; ok {
			entry.TurnState = turn
		}
		if entry.Status == "stopped" {
			entry.TurnState = "stopped"
			if entry.BindingMode == Unbound {
				continue
			}
		}
		if entry.TurnState == "" {
			entry.TurnState = "idle"
		}
		if entry.UpdatedAt.IsZero() {
			entry.UpdatedAt = bridgeNonzeroTime(host.CreatedAt, b.opts.Now())
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SessionReplyID < out[j].SessionReplyID })
	return out
}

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
	b.resetDirDebounce()
	b.publishRoomCapability()
	b.publishAttachmentCapability()
	// Drain pendingTurns before taking directorySnapshot so any turn transition
	// drained here is guaranteed to appear in snap (its invalidation is atomic
	// with b.turns/pendingTurns under b.mu).
	_, turns := b.consumePendingDirectoryTurns()
	snap := b.directorySnapshot()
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

func (b *Bridge) remoteEvent(ev TransportEvent) {
	b.roomSyncEvent(ev)
	switch ev.Kind {
	case TransportEventConnected:
		c := b.opts.Store.ServeConfig()
		b.refreshAttachmentHealth(b.ctx, c.RelayURL, c.HostToken)
		b.flights = map[string]bridgeFlight{}
		b.mu.Lock()
		b.online = map[string]bool{}
		b.mu.Unlock()
		b.recoverPairing()
		b.ackInbound()
	case TransportEventDisconnected:
		b.mu.Lock()
		b.online = map[string]bool{}
		b.mu.Unlock()
		b.flights = map[string]bridgeFlight{}
		b.inbound = nil
	case TransportEventDeviceOnline:
		b.dropPushCooldown(ev.SlotID)
		if d, ok := b.deviceForSlot(ev.SlotID); ok {
			b.flushBeforeOnlineSnapshot()
			b.mu.Lock()
			b.online[ev.SlotID] = true
			b.mu.Unlock()
			raw, _ := b.attachmentSnapshot(b.directorySnapshot().remote, false)
			_ = b.sendEphemeral(d, raw)
		}
	case TransportEventDeviceOffline:
		b.mu.Lock()
		delete(b.online, ev.SlotID)
		b.mu.Unlock()
	case TransportEventPairRedeemed:
		if b.pairing != nil {
			if _, err := b.pairing.Approve(b.ctx, ev.PairingCode, ev.ClientBlob); err != nil {
				b.warn("remote pairing approval failed")
				b.recoverPairs = true
				b.pairRecoveryAt = b.opts.Now().Add(b.pairingRecoveryDelay(err))
			}
		}
	case TransportEventEnvelope:
		// Relay host sequences are global across devices; preserve receive order
		// so a transient admission failure cannot be skipped by a later ACK.
		b.inbound = append(b.inbound, ev)
	case TransportEventAccepted:
		key := tuple(ev.SlotID, ev.EnvelopeID)
		if flight, ok := b.flights[key]; ok {
			if d, ok := b.deviceForSlot(ev.SlotID); ok {
				b.queuePush(d, flight.row)
			}
			if b.opts.Mailbox.AckOutbox(flight.row.Seq) == nil {
				delete(b.flights, key)
				delete(b.retries, flight.row.Seq)
				delete(b.pushed, flight.row.Seq)
			}
		}
	case TransportEventError:
		for key, flight := range b.flights {
			if ev.SlotID != "" && ev.SlotID != flight.slotID {
				continue
			}
			if ev.EnvelopeID != "" && ev.EnvelopeID != NormalizeWireEnvelopeID(flight.row.EventID) {
				continue
			}
			delete(b.flights, key)
			if ev.ErrorCode == "invalid_envelope_id" && ev.SlotID != "" && ev.EnvelopeID != "" {
				b.warn("remote bridge dropped an outbox row rejected for invalid envelope ID")
				if b.opts.Mailbox.AckOutbox(flight.row.Seq) != nil {
					b.scheduleRetry(flight.row.Seq)
				}
			} else {
				b.scheduleRetry(flight.row.Seq)
			}
		}
	}
}

func (b *Bridge) localEvent(ev TransportEvent) {
	if !ev.TrustedLocal || ev.SlotID != LocalDrawerClientID {
		return
	}
	switch ev.Kind {
	case TransportEventEnvelope:
		var m MessageEnvelope
		if json.Unmarshal([]byte(ev.Ciphertext), &m) != nil || m.Type != "message" {
			return
		}
		_, err := b.opts.Mailbox.AdmitInbound(b.ctx, inboundMessage(m, LocalDrawerClientID, true))
		var refused *Error
		if errors.As(err, &refused) {
			raw, _ := b.rejected(m, refused.Code)
			_ = b.local.Send(b.ctx, TransportEnvelope{Ciphertext: string(raw), ConvID: m.ConvID})
		}
	case TransportEventLocalAck:
		rows, err := b.opts.Mailbox.ListPendingOutbox(LocalDrawerClientID, 0)
		if err != nil {
			return
		}
		for _, row := range rows {
			conv := row.ConvID
			if conv == "" {
				conv = "_system"
			}
			if conv != ev.ConvID {
				continue
			}
			if (ev.Seq > 0 && uint64(row.Seq) == ev.Seq) || (ev.Seq == 0 && uint64(row.Seq) <= ev.UpToSeq) {
				if b.opts.Mailbox.AckOutbox(row.Seq) == nil {
					delete(b.localSent, row.Seq)
				}
			}
		}
	}
}

func inboundMessage(m MessageEnvelope, client string, local bool) InboundRequest {
	return InboundRequest{ClientID: client, ConvID: m.ConvID, EventID: m.EventID, SessionReplyID: m.SessionReplyID,
		ConvKind: m.ConvKind, RoomTitle: m.RoomTitle, Sender: m.Sender, Members: m.Members, Content: m.Text, TrustedLocal: local}
}

func (b *Bridge) rejected(m MessageEnvelope, code ErrorCode) ([]byte, error) {
	id := NormalizeWireEnvelopeID("rejected:" + m.ConvID + ":" + m.SessionReplyID + ":" + m.EventID)
	return json.Marshal(ReceiptEnvelope{V: 1, Type: "receipt", EventID: id, OrigEventID: m.EventID, ConvID: m.ConvID,
		SessionReplyID: m.SessionReplyID, Status: "rejected", Reason: string(code), TS: stamp(b.opts.Now())})
}

func (b *Bridge) processInbound() {
	if b.opts.Now().Before(b.inboundRetry) {
		return
	}
	for len(b.inbound) > 0 && b.remote != nil {
		ev := b.inbound[0]
		key := bridgeWatermarkKey(b.opts.Store.ServeConfig())
		watermark := b.opts.Store.Watermark(key)
		if ev.Seq > watermark && !b.admitRemote(ev) {
			b.inboundRetry = b.opts.Now().Add(b.opts.RetryInitial)
			return
		}
		if ev.Seq > watermark {
			if b.opts.Store.SetWatermark(key, ev.Seq) != nil {
				return
			}
		}
		b.inbound = b.inbound[1:]
		b.inboundRetry = time.Time{}
		b.ackInbound()
	}
}

func (b *Bridge) ackInbound() {
	if b.remote == nil {
		return
	}
	key := bridgeWatermarkKey(b.opts.Store.ServeConfig())
	_ = b.remote.Send(b.ctx, TransportEnvelope{Kind: TransportSendAck, UpToSeq: b.opts.Store.Watermark(key)})
}

func (b *Bridge) admitRemote(ev TransportEvent) bool {
	d, ok := b.deviceForSlot(ev.SlotID)
	if !ok || ev.TrustedLocal {
		return true
	}
	h := b.opts.Store.HostIdentity()
	keys, err := DeriveDirectionalKeys(h.PrivateKey, d.PublicKey, h.HostID, d.SlotID)
	if err != nil {
		return true
	}
	raw, err := OpenEnvelope(keys.D2H, h.HostID, d.SlotID, "d2h", ev.EnvelopeID, ev.Ciphertext)
	if err != nil {
		return true
	}
	var header struct {
		V    int    `json:"v"`
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &header) != nil || header.V != 1 {
		return true
	}
	switch header.Type {
	case "transfer_approval_decision":
		return b.admitTransferDecision(d.SlotID, raw)
	case "push_prefs_upsert":
		return b.admitPushPrefs(d, raw)
	case "device_capabilities":
		return b.admitDeviceCapabilities(d, raw)
	case "room_manifest_upsert", "room_control":
		return b.admitRoomDevice(d.SlotID, header.Type, raw)
	case "message":
		var m MessageEnvelope
		if json.Unmarshal(raw, &m) != nil {
			return true
		}
		if len(m.Attachments) > 0 {
			return b.admitDeviceAttachments(d, m)
		}
		_, err = b.opts.Mailbox.AdmitInbound(b.ctx, inboundMessage(m, d.DeviceID, false))
		if err != nil {
			var refused *Error
			if !errors.As(err, &refused) {
				return false
			}
			receipt, _ := b.rejected(m, refused.Code)
			if b.sendEphemeral(d, receipt) != nil {
				return false
			}
		}
		if !b.admitRoomHuman(d.SlotID, m) {
			return false
		}
	case "push_subscribe":
		var p PushSubscribeEnvelope
		if json.Unmarshal(raw, &p) != nil {
			return true
		}
		push := DevicePushRecord{Endpoint: p.Push.Endpoint, P256DH: p.Push.P256DH, Auth: p.Push.Auth,
			VAPIDPublicKey: p.Push.VAPIDPublicKey, VAPIDPrivateKey: string(p.Push.VAPIDPrivateJWK)}
		if validateBridgePush(push, b.opts.HTTPClient) != nil {
			return true
		}
		d.Push = &push
		if b.opts.Store.UpsertDevice(d) != nil {
			return false
		}
	case "push_unsubscribe":
		d.Push = nil
		if b.opts.Store.UpsertDevice(d) != nil {
			return false
		}
	default:
		return true
	}
	return true
}

func validateBridgePush(p DevicePushRecord, client *http.Client) error {
	if _, _, err := webPushEndpoint(p.Endpoint, client != nil); err != nil {
		return err
	}
	if _, _, err := webPushVAPIDKey(p); err != nil {
		return err
	}
	_, _, err := webPushSubscriptionKeys(p)
	return err
}

func (b *Bridge) scheduleRetry(seq int64) {
	r := b.retries[seq]
	if r.delay == 0 {
		r.delay = b.opts.RetryInitial
	} else {
		r.delay = min(r.delay*2, b.opts.RetryMax)
	}
	r.next = b.opts.Now().Add(r.delay)
	b.retries[seq] = r
}
func (b *Bridge) expireFlights() {
	b.expireRoomFlights()
	now := b.opts.Now()
	for key, flight := range b.flights {
		if now.Sub(flight.sentAt) >= b.opts.AckTimeout {
			delete(b.flights, key)
			b.scheduleRetry(flight.row.Seq)
		}
	}
}
func (b *Bridge) drain() {
	b.drainRoomSync()
	if generation := b.local.attachmentGeneration(); generation != b.localGeneration {
		b.localGeneration = generation
		b.localSent = map[int64]bool{}
	}

	localRows, err := b.opts.Mailbox.ListPendingOutbox(LocalDrawerClientID, 0)
	if err == nil && b.local.ConnectedCount() > 0 {
		for _, row := range localRows {
			if b.localSent[row.Seq] {
				continue
			}
			raw, err := encodeOutbox(row, true)
			if err != nil {
				continue
			}
			conv := row.ConvID
			if conv == "" {
				conv = "_system"
			}
			if b.local.sendGeneration(b.ctx, TransportEnvelope{Ciphertext: string(raw), Seq: uint64(row.Seq), ConvID: conv}, b.localGeneration) != nil {
				break // Durable replay resumes on delivery ACK or the retry tick.
			}
			b.localSent[row.Seq] = true
		}
	}
	if !b.anyRemoteConnected() {
		return
	}
	for _, d := range b.opts.Store.ListDevices() {
		rows, err := b.opts.Mailbox.ListPendingOutbox(d.DeviceID, 0)
		if err != nil {
			continue
		}
		for _, row := range rows {
			key := tuple(d.SlotID, NormalizeWireEnvelopeID(row.EventID))
			if _, ok := b.flights[key]; ok {
				continue
			}
			if retry := b.retries[row.Seq]; !retry.next.IsZero() && b.opts.Now().Before(retry.next) {
				continue
			}
			raw, err := encodeOutbox(row, false)
			encodeErr := err != nil
			if err == nil {
				err = b.sendEncrypted(d, NormalizeWireEnvelopeID(row.EventID), raw)
			}
			if encodeErr || errors.Is(err, errEnvelopeTooLarge) {
				// Keep the durable row until the relay accepts its compact
				// replacement. A reconnect can safely replay the same wire ID.
				raw, _ = json.Marshal(SystemNoticeEnvelope{V: 1, Type: "system_notice",
					EventID: row.EventID, ConvID: row.ConvID,
					Text: "A reply or notice could not be delivered because it exceeded the wire envelope cap or was invalid.",
					TS:   stamp(bridgeNonzeroTime(row.CreatedAt, time.Time{}))})
				err = b.sendEncrypted(d, NormalizeWireEnvelopeID(row.EventID), raw)
				row.Kind = "system_notice"
			}
			if err != nil {
				b.scheduleRetry(row.Seq)
				continue
			}
			b.flights[key] = bridgeFlight{slotID: d.SlotID, row: row, sentAt: b.opts.Now()}
			b.queuePush(d, row)
		}
	}
}

func encodeOutbox(row OutboxRow, local bool) ([]byte, error) {
	var p struct {
		Status         string `json:"status"`
		Content        string `json:"content"`
		EventID        string `json:"event_id"`
		SessionReplyID string `json:"session_reply_id"`
		Reason         string `json:"reason"`
	}
	if err := json.Unmarshal(row.PayloadJSON, &p); err != nil {
		return nil, err
	}
	conv, seq := row.ConvID, int64(0)
	if local {
		seq = row.Seq
		if conv == "" {
			conv = "_system"
		}
	}
	ts := stamp(bridgeNonzeroTime(row.CreatedAt, time.Time{}))
	switch row.Kind {
	case "reply":
		return encodeAttachmentReply(row, local, conv, p.SessionReplyID, p.Content, ts, seq)
	case "receipt":
		return json.Marshal(ReceiptEnvelope{1, "receipt", row.EventID, p.EventID, conv, p.SessionReplyID, p.Status, p.Reason, ts, seq})
	case "turn_status":
		return json.Marshal(TurnStatusEnvelope{V: 1, Type: "turn_status", EventID: row.EventID, ConvID: conv, SessionReplyID: p.SessionReplyID, Status: p.Status, TS: ts, Seq: seq})
	case "system_notice":
		text := p.Content
		if p.Status == "gap" {
			text = string(row.PayloadJSON)
		}
		return json.Marshal(SystemNoticeEnvelope{1, "system_notice", row.EventID, conv, p.SessionReplyID, text, ts, seq})
	default:
		return nil, errors.New("wsremote: unsupported outbox kind")
	}
}

func (b *Bridge) queuePush(d PairedDevice, row OutboxRow) {
	if b.isOnline(d.SlotID) || d.Push == nil || b.pushed[row.Seq] {
		return
	}
	if row.Kind != "reply" {
		var p struct {
			Status string `json:"status"`
		}
		if row.Kind != "turn_status" || json.Unmarshal(row.PayloadJSON, &p) != nil || p.Status != "turn_ended_no_reply" {
			return
		}
	}
	b.pushed[row.Seq] = true
	b.enqueueWebPush(d, row.Seq, b.outboxPushRequest(row))
}
func (b *Bridge) flushPush() {
	for len(b.pushPending) > 0 {
		select {
		case b.pushJobs <- b.pushPending[0]:
			b.pushPending = b.pushPending[1:]
		default:
			return
		}
	}
}
func (b *Bridge) pushWorker() {
	defer b.workers.Done()
	for {
		select {
		case <-b.ctx.Done():
			return
		case job := <-b.pushJobs:
			current, ok := b.opts.Store.Device(job.device.DeviceID)
			if !ok || !reflect.DeepEqual(current.Push, job.device.Push) {
				continue
			}
			expired, _ := b.opts.PushSender.Send(b.ctx, *job.device.Push, job.payload)
			select {
			case b.pushResults <- bridgePushResult{job, expired}:
			case <-b.ctx.Done():
				return
			}
		}
	}
}
func (b *Bridge) completePush(result bridgePushResult) {
	if !result.expired {
		return
	}
	d, ok := b.opts.Store.Device(result.job.device.DeviceID)
	if !ok || !reflect.DeepEqual(d.Push, result.job.device.Push) {
		return
	}
	d.Push = nil
	if b.opts.Store.UpsertDevice(d) != nil {
		b.warn("remote push subscription cleanup failed")
	}
}

func (b *Bridge) ServeStatus() ServeStatusView {
	h, c := b.opts.Store.HostIdentity(), b.opts.Store.ServeConfig()
	b.mu.RLock()
	remote := b.remote
	b.mu.RUnlock()
	state := ConnDisconnected
	last := ""
	if remote != nil {
		s := remote.Status()
		state = s.State
	}
	// Transport error text may contain adapter-owned credentials. Views carry a
	// fixed diagnostic instead of reflecting arbitrary adapter errors.
	if state == ConnError {
		last = "remote transport error"
	}
	worker := b.opts.Store.CFDeployMetadata().WorkerName
	if worker == "" {
		worker = CFWorkerName(h.HostID)
	}
	return ServeStatusView{PWAOrigin: b.opts.Store.PWAOrigin(), PWAOriginOverride: b.opts.Store.PWAOriginOverride(), TransportKind: c.TransportKind, HostID: h.HostID, HostName: h.HostName,
		RelayURL: c.RelayURL, HasHostToken: c.HostToken != "", ConnectionState: state, LastError: last,
		PairedCount: len(b.opts.Store.ListDevices()), WorkerName: worker,
		HasStagedCFWorker: b.deploy.HasStagedWorker(), CanVerifyOnly: b.deploy.CanVerifyOnly()}
}
func relayOrigin(raw string) string {
	base, err := RelayHTTPBaseURL(raw)
	if err != nil {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" || (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		return u.Scheme + "://" + host
	}
	return u.Scheme + "://" + host + ":" + port
}
func (b *Bridge) UpdateServeConfig(ctx context.Context, u ServeConfigUpdate) (ServeStatusView, error) {
	if err := accountCredentialGuard(b.opts.Store.accountState().State); err != nil {
		return b.ServeStatus(), err
	}
	release, err := b.deploy.TryBeginOperation()
	if err != nil {
		return b.ServeStatus(), err
	}
	defer release()
	err = b.call(ctx, func() error {
		c := b.opts.Store.ServeConfig()
		if u.HostToken == "" && relayOrigin(c.RelayURL) != relayOrigin(u.RelayURL) {
			c.HostToken = ""
		}
		c.TransportKind, c.RelayURL = u.TransportKind, u.RelayURL
		if u.HostToken != "" {
			c.HostToken = u.HostToken
		}
		if err := validateBridgeConfig(c); err != nil {
			return err
		}
		if err := b.opts.Store.SetServeConfig(c); err != nil {
			return err
		}
		if c.TransportKind == TransportDirectRelayWS {
			if err := b.opts.Store.ClearCFOwnedDevices(); err != nil {
				return err
			}
		}
		if u.HostName != "" {
			if err := b.opts.Store.SetHostName(u.HostName); err != nil {
				return err
			}
		}
		return b.resetRemote(c)
	})
	return b.ServeStatus(), err
}
func (b *Bridge) CheckServeHealth(ctx context.Context, relayURL, hostToken string) (TransportHealth, error) {
	health, err := CheckRelayHealth(ctx, b.opts.HTTPClient, relayURL, b.opts.Store.HostIdentity().HostID, hostToken)
	b.refreshAttachmentHealth(ctx, relayURL, hostToken)
	return health, err
}
func (b *Bridge) StartCFDeploy(accountID string) (CFDeployStatus, error) {
	if err := accountCredentialGuard(b.opts.Store.accountState().State); err != nil {
		return CFDeployStatus{}, err
	}
	b.mu.RLock()
	ready := b.started && !b.closed
	b.mu.RUnlock()
	if !ready {
		return CFDeployStatus{}, errors.New("wsremote: bridge is not started")
	}
	return b.deploy.Start(accountID)
}
func (b *Bridge) VerifyPendingCFDeploy() (CFDeployStatus, error) {
	b.mu.RLock()
	ready := b.started && !b.closed
	b.mu.RUnlock()
	if !ready {
		return CFDeployStatus{}, errors.New("wsremote: bridge is not started")
	}
	return b.deploy.VerifyPending()
}

func (b *Bridge) DisconnectRemote(ctx context.Context) (ServeStatusView, error) {
	release, err := b.deploy.TryBeginOperation()
	if err != nil {
		return b.ServeStatus(), err
	}
	defer release()
	err = b.call(ctx, func() error {
		if err := b.opts.Store.DisconnectServeConfig(); err != nil {
			return err
		}
		return b.resetRemote(b.opts.Store.ServeConfig())
	})
	return b.ServeStatus(), err
}

func (b *Bridge) TeardownCFWorker(ctx context.Context, accountID string, force ...bool) (ServeStatusView, error) {
	b.mu.RLock()
	ready := b.started && !b.closed
	b.mu.RUnlock()
	if !ready {
		return b.ServeStatus(), errors.New("wsremote: bridge is not started")
	}
	if state := b.account.Status().State; state == "member" || state == "enrolling" {
		return b.leaveSharedCF(ctx, len(force) > 0 && force[0])
	}
	err := b.deploy.Teardown(ctx, accountID, func(cbCtx context.Context) error {
		return b.call(cbCtx, func() error {
			cfg, meta := b.opts.Store.ServeConfig(), b.opts.Store.CFDeployMetadata()
			shouldPurgeCF := cfg.TransportKind == TransportCFOAuth || (cfg.TransportKind == TransportLocalOnly && meta.CFOwnedDevices)
			if !shouldPurgeCF {
				return b.opts.Store.ResetAfterCFTeardown(false)
			}
			for _, d := range b.opts.Store.ListDevices() {
				if err := b.opts.Mailbox.RevokeClient(d.DeviceID); err != nil {
					return err
				}
				rows, err := b.opts.Mailbox.ListPendingOutbox(d.DeviceID, 0)
				if err != nil {
					return err
				}
				for _, row := range rows {
					if err := b.opts.Mailbox.AckOutbox(row.Seq); err != nil {
						return err
					}
					delete(b.retries, row.Seq)
					delete(b.pushed, row.Seq)
				}
				if err := b.opts.Store.DeleteDevice(d.DeviceID); err != nil {
					return err
				}
			}
			b.mu.Lock()
			b.online = map[string]bool{}
			b.mu.Unlock()
			b.flights = map[string]bridgeFlight{}
			if err := b.opts.Store.ResetAfterCFTeardown(true); err != nil {
				return err
			}
			return b.resetRemote(b.opts.Store.ServeConfig())
		})
	})
	return b.ServeStatus(), err
}

func (b *Bridge) CFDeployStatus() CFDeployStatus { return b.deploy.Status() }
func (b *Bridge) CancelCFDeploy() bool           { return b.deploy.Cancel() }
func (b *Bridge) CreatePairing(ctx context.Context, options ...PairingCreateOptions) (PairingCreateResult, error) {
	var result PairingCreateResult
	if _, _, err := (&PairingManager{account: b.account}).choosePairingScope(options); err != nil {
		return result, err
	}
	err := b.call(ctx, func() error {
		if b.pairing == nil {
			return &APIError{StatusCode: 409, Code: "relay_not_configured"}
		}
		var err error
		result, err = b.pairing.Create(ctx, options...)
		if err == nil {
			b.recoverPairs = true
			b.pairRecoveryAt = time.Time{}
		}
		return err
	})
	return result, err
}
func (b *Bridge) ListDevices() []DeviceView {
	out := []DeviceView{}
	for _, d := range b.opts.Store.ListDevices() {
		paired, seen := d.PairedAt, d.LastSeenAt
		if paired.IsZero() {
			paired = bridgeNonzeroTime(b.opts.Store.HostIdentity().CreatedAt, b.opts.Now())
		}
		if seen.IsZero() {
			seen = paired
		}
		out = append(out, DeviceView{d.DeviceID, d.Label, d.Kind, b.isOnline(d.SlotID), d.Push != nil, paired, seen})
	}
	return out
}
func (b *Bridge) RevokeDevice(ctx context.Context, deviceID string) error {
	return b.call(ctx, func() error {
		d, ok := b.opts.Store.Device(deviceID)
		if !ok {
			return refusal(PeerUnavailable, "unknown device")
		}
		if d.SlotID != "" {
			if d.SlotID == LocalDrawerClientID || !relayIDPattern.MatchString(d.SlotID) {
				return errors.New("wsremote: invalid slot ID")
			}
			if b.relay == nil {
				return errors.New("wsremote: relay is not configured; relay slot revocation cannot be confirmed")
			}
			if err := b.relay.RevokeSlot(ctx, d.SlotID); err != nil {
				return err
			}
		}
		return b.deletePairedDevice(d)
	})
}

var _ BridgeMailbox = (*Store)(nil)

func (b *Bridge) UpdatePWAOrigin(ctx context.Context, raw string) (ServeStatusView, error) {
	err := b.call(ctx, func() error { return b.opts.Store.SetPWAOrigin(raw) })
	return b.ServeStatus(), err
}
