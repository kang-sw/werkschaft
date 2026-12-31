package wsremote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"golang.org/x/net/websocket"
)

// MeshMailbox is optional on BridgeMailbox so browser-only adapters and old
// fakes keep their contract. The engine owns only the mesh plane of this Store.
type MeshMailbox interface{ MeshStore() *Store }

type MeshStatus struct {
	Available       bool                `json:"available"`
	MeshEnabled     bool                `json:"mesh_enabled"`
	Paused          bool                `json:"paused"`
	PauseSeq        uint64              `json:"pause_seq"`
	PausedBy        string              `json:"paused_by"`
	ConnectionState ConnectionState     `json:"connection_state"`
	Peers           []MeshStatusPeer    `json:"peers"`
	Breakers        []MeshStatusBreaker `json:"breakers"`
	RosterWarnings  []MeshRosterWarning `json:"roster_warnings"`
}
type MeshStatusPeer struct {
	HostID    string `json:"host_id"`
	HostLabel string `json:"host_label"`
	Sessions  int    `json:"sessions"`
}
type MeshStatusBreaker struct {
	PairID            string `json:"pair_id"`
	LocalSessionLabel string `json:"local_session_label"`
	PeerHostLabel     string `json:"peer_host_label"`
	PeerSessionLabel  string `json:"peer_session_label"`
	Until             string `json:"until"`
}
type MeshRosterWarning struct {
	HostID    string `json:"host_id"`
	HostLabel string `json:"host_label"`
	Seq       uint64 `json:"seq"`
	Reason    string `json:"reason"`
}
type meshEnginePeer struct {
	label string
	key   []byte
}
type meshGateSnapshot struct {
	binding                    meshBinding
	available, enabled, paused bool
	pauseSeq                   uint64
	sessions                   map[string]SessionDirectoryEntry
	peers                      map[string]meshEnginePeer
}
type meshEngineCall struct {
	ctx  context.Context
	fn   func(context.Context) error
	done chan error
}
type meshRead struct {
	connection *websocket.Conn
	frame      meshFrame
	err        error
}

// MeshEngine serializes relay events, durability checkpoints, and dashboard
// mutations. Store callbacks read immutable snapshots without entering the actor.
type MeshEngine struct {
	bridge        *Bridge
	store         *Store
	notice        func(string, string) error
	gate          atomic.Pointer[meshGateSnapshot]
	view          atomic.Pointer[MeshStatus]
	loop          *MeshLoopDetector
	wake          chan struct{}
	dirTimerWake  chan struct{}
	dirImmediate  atomic.Bool
	dirStructural atomic.Bool
	calls         chan meshEngineCall
	reads         chan meshRead
	done          chan struct{}
	started       atomic.Bool
	readers       sync.WaitGroup
	tripMu        sync.Mutex
	pendingTrips  []MeshTrip
	peerFeatures  atomic.Pointer[map[string]map[string]bool]

	// Actor-owned state.
	binding          meshBinding
	bound            bool
	ready            bool
	roster           *account.Roster
	head             account.Head
	peers            map[string]meshEnginePeer
	capSeen          map[string]bool
	sessions         map[string]SessionDirectoryEntry
	directory        []SessionDirectoryEntry
	dirRev           uint64
	dirValid         bool
	dirDebounce      directoryDebouncer
	dirBuild         directoryBuildGate
	dirPending       []SessionDirectoryEntry
	enabled, paused  bool
	pauseSeq         uint64
	pausedBy         string
	warnings         map[string]MeshRosterWarning
	ws               *websocket.Conn
	socketCancel     context.CancelFunc
	flushed          bool
	flights          map[string]MeshOutboxRow
	nextRetry        time.Time
	nextPing         time.Time
	nextNoticeRetry  time.Time
	backoff          time.Duration
	shutdownDeadline time.Time
	state            ConnectionState
}

func (b *Bridge) initMesh() {
	m, ok := b.opts.Mailbox.(MeshMailbox)
	if !ok || m.MeshStore() == nil {
		return
	}
	dirTimerWake := make(chan struct{}, 1)
	wake := make(chan struct{}, 1)
	e := &MeshEngine{bridge: b, store: m.MeshStore(), notice: b.opts.MeshNotice,
		loop: NewMeshLoopDetector(b.opts.Now), wake: wake, dirTimerWake: dirTimerWake,
		dirDebounce: newDirectoryDebouncer(b.opts, b.opts.MeshDirectoryDebounceDelay, b.opts.MeshDirectoryDebounceMax, dirTimerWake), calls: make(chan meshEngineCall),
		dirBuild: newDirectoryBuildGate(b.opts, b.opts.MeshDirectoryDebounceDelay, wake),
		reads:    make(chan meshRead, 128), done: make(chan struct{}),
		peers: map[string]meshEnginePeer{}, capSeen: map[string]bool{}, sessions: map[string]SessionDirectoryEntry{}, warnings: map[string]MeshRosterWarning{},
		flights: map[string]MeshOutboxRow{}, state: ConnDisconnected, backoff: b.opts.RetryInitial}
	e.gate.Store(&meshGateSnapshot{sessions: map[string]SessionDirectoryEntry{}, peers: map[string]meshEnginePeer{}})
	e.publishInitialPeerFeatures()
	e.publishStatus()
	e.store.SetMeshContext(MeshContext{HostID: b.opts.Store.HostIdentity().HostID, SessionLabel: e.sessionLabel,
		PauseGeneration: func() int64 { return int64(e.gate.Load().pauseSeq) }, OnTrip: e.onTrip})
	e.store.SetMeshGate(e)
	b.mesh = e
	b.account.meshChanged = e.accountChanged
}

func (b *Bridge) Mesh() *MeshEngine { return b.mesh }

func (e *MeshEngine) LocalAllowed(session string) error {
	s := e.gate.Load()
	if !s.available {
		return refusal(PeerUnavailable, "mesh peer server is not an active member of this account")
	}
	if !s.enabled {
		return refusal(MeshDisabled, "agent mesh is disabled on this server")
	}
	if row, ok := s.sessions[session]; !ok || row.BindingMode != RemoteBound {
		return refusal(SessionNotBound, "only remote-bound sessions may use the agent mesh")
	}
	if s.paused {
		return refusal(MeshPaused, "agent mesh is paused for this account")
	}
	return nil
}
func (e *MeshEngine) PeerAllowed(host string) error {
	s := e.gate.Load()
	if _, ok := s.peers[host]; !s.available || !ok {
		return refusal(PeerUnavailable, "mesh peer server is not an active member of this account")
	}
	return nil
}
func (e *MeshEngine) PeerHasFeature(hostID, feature string) bool {
	if e == nil {
		return false
	}
	snap := e.peerFeatures.Load()
	if snap == nil {
		return false
	}
	features, ok := (*snap)[hostID]
	return ok && features[feature]
}
func (e *MeshEngine) publishEmptyPeerFeatures() {
	snap := map[string]map[string]bool{}
	e.peerFeatures.Store(&snap)
}
func (e *MeshEngine) publishInitialPeerFeatures() {
	e.publishEmptyPeerFeatures()
	a, _ := e.bridge.opts.Store.meshAccountSnapshot()
	if a.State != "member" || a.AccountID == "" || a.RelayURL == "" || e.bridge.account == nil || e.bridge.account.roster == nil {
		return
	}
	host := e.bridge.opts.Store.HostIdentity().HostID
	own, ownOK := e.bridge.account.roster.HostByID(host)
	if !ownOK || !own.Active || own.Ed25519Pub != accountPublic(a.ApproverPrivate) {
		return
	}
	active := map[string]bool{}
	for _, p := range e.bridge.account.roster.Subjects() {
		if p.Kind == "host" && p.Active && p.SubjectID != host {
			active[p.SubjectID] = true
		}
	}
	e.publishPeerFeaturesFor(active)
}
func (e *MeshEngine) publishPeerFeatures() {
	active := make(map[string]bool, len(e.peers))
	for host := range e.peers {
		active[host] = true
	}
	e.publishPeerFeaturesFor(active)
}
func (e *MeshEngine) publishPeerFeaturesFor(active map[string]bool) {
	raw := e.bridge.opts.Store.PeerFeatures()
	snap := make(map[string]map[string]bool, len(raw))
	for host, features := range raw {
		if !active[host] || len(features) == 0 {
			continue
		}
		set := make(map[string]bool, len(features))
		for _, f := range features {
			set[f] = true
		}
		snap[host] = set
	}
	e.peerFeatures.Store(&snap)
}
func (e *MeshEngine) LoopCheck(edge MeshEdge, text string) LoopVerdict {
	return e.loop.Check(edge, text)
}
func (e *MeshEngine) LoopRecord(edge MeshEdge, text string) { e.loop.Record(edge, text) }
func (e *MeshEngine) sessionLabel(id string) string {
	if s, ok := e.gate.Load().sessions[id]; ok && s.SessionLabel != "" {
		return s.SessionLabel
	}
	return id
}
func (e *MeshEngine) publishGate() {
	available := e.bound && e.ready && e.bridge.opts.Store.meshBinding() == e.binding
	e.gate.Store(&meshGateSnapshot{binding: e.binding, available: available, enabled: e.enabled, paused: e.paused, pauseSeq: e.pauseSeq, sessions: e.sessions, peers: e.peers})
}
func (e *MeshEngine) Status() MeshStatus {
	v := *e.view.Load()
	v.Peers = append([]MeshStatusPeer{}, v.Peers...)
	v.Breakers = append([]MeshStatusBreaker{}, v.Breakers...)
	v.RosterWarnings = append([]MeshRosterWarning{}, v.RosterWarnings...)
	return v
}
func (e *MeshEngine) publishStatus() {
	prev := e.view.Load()
	v := MeshStatus{Available: e.bound, MeshEnabled: e.bridge.opts.Store.MeshEnabled(), Paused: e.paused, PauseSeq: e.pauseSeq, PausedBy: e.pausedBy, ConnectionState: e.state,
		Peers: []MeshStatusPeer{}, Breakers: []MeshStatusBreaker{}, RosterWarnings: []MeshRosterWarning{}}
	for host, p := range e.peers {
		d, _ := e.bridge.opts.Store.MeshPeerDirectory(host)
		v.Peers = append(v.Peers, MeshStatusPeer{host, p.label, len(d.Entries)})
	}
	sort.Slice(v.Peers, func(i, j int) bool { return v.Peers[i].HostID < v.Peers[j].HostID })
	for _, b := range e.loop.OpenBreakers() {
		local, remote := b.Edge.Src, b.Edge.Dst
		if local.HostID != e.bridge.opts.Store.HostIdentity().HostID {
			local, remote = remote, local
		}
		p := e.peerSession(remote.HostID, remote.SessionID)
		v.Breakers = append(v.Breakers, MeshStatusBreaker{b.PairID, e.sessionLabel(local.SessionID), p.HostLabel, p.SessionLabel, stamp(b.Until)})
	}
	for _, w := range e.warnings {
		v.RosterWarnings = append(v.RosterWarnings, w)
	}
	sort.Slice(v.RosterWarnings, func(i, j int) bool { return v.RosterWarnings[i].HostID < v.RosterWarnings[j].HostID })
	e.view.Store(&v)
	if prev != nil && (prev.Available != v.Available || prev.MeshEnabled != v.MeshEnabled) {
		e.bridge.markDirectoryImmediate()
		signalBridge(e.bridge.directoryWake)
	}
}

func (e *MeshEngine) call(ctx context.Context, fn func(context.Context) error) error {
	if !e.started.Load() {
		return errors.New("wsremote: mesh engine is not started")
	}
	c := meshEngineCall{ctx, fn, make(chan error, 1)}
	select {
	case e.calls <- c:
	case <-ctx.Done():
		return ctx.Err()
	case <-e.done:
		return ErrClosed
	}
	select {
	case err := <-c.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-e.done:
		return ErrClosed
	}
}
func (e *MeshEngine) flushPendingDirectoryOnShutdown(ctx context.Context) {
	if !e.started.Load() {
		return
	}
	deadline, hasDeadline := ctx.Deadline()
	_ = e.call(ctx, func(context.Context) error {
		if hasDeadline {
			e.shutdownDeadline = deadline
			defer func() { e.shutdownDeadline = time.Time{} }()
		}
		drainWake := false
		select {
		case <-e.wake:
			e.refreshAttachmentCapabilities()
			drainWake = true
		default:
		}
		if e.dirDebounce.active || e.dirBuild.pending || drainWake {
			e.dirImmediate.Store(true)
			if err := e.refresh(); err != nil {
				e.resetDirDebounce()
				return err
			}
		}
		return nil
	})
}
func (e *MeshEngine) SetEnabled(enabled bool) (MeshStatus, error) {
	err := e.call(context.Background(), func(context.Context) error {
		if err := e.bridge.opts.Store.SetMeshEnabled(enabled); err != nil {
			return err
		}
		e.enabled = enabled
		e.publishGate()
		return e.sendSnapshots()
	})
	return e.Status(), err
}
func (e *MeshEngine) ResetBreakers(pairID string) MeshStatus {
	_ = e.call(context.Background(), func(context.Context) error {
		if pairID == "" {
			e.loop.ResetAll()
		} else {
			e.loop.Reset(pairID)
		}
		return nil
	})
	return e.Status()
}

func (e *MeshEngine) run(ctx context.Context) {
	e.started.Store(true)
	defer func() {
		e.stopDirectoryTimers()
		e.disconnect()
		e.readers.Wait()
		e.bound = false
		e.ready = false
		e.publishGate()
		e.publishEmptyPeerFeatures()
		e.state = ConnDisconnected
		e.publishStatus()
		close(e.done)
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	outbox := e.store.SubscribeMeshOutbox()
	e.retryNotices()
	for ctx.Err() == nil {
		if err := e.refresh(); err != nil {
			e.failed()
		}
		if e.bound && e.ws == nil && !e.bridge.opts.Now().Before(e.nextRetry) {
			if err := e.connect(ctx); err != nil {
				e.failedPoll(err)
			}
		}
		e.publishStatus()
		select {
		case <-ctx.Done():
			return
		case c := <-e.calls:
			err := c.ctx.Err()
			if err == nil {
				err = c.fn(c.ctx)
			}
			e.retryNotices()
			e.publishStatus()
			c.done <- err
		case <-e.wake:
			e.refreshAttachmentCapabilities()
		case <-e.dirTimerWake:
		case <-outbox:
		case r := <-e.reads:
			if r.connection != e.ws {
				continue
			}
			// Refresh the binding before consuming any frame from its socket.
			if err := e.refreshWithDirectoryDemand(true); err != nil {
				e.failed()
				continue
			}
			if r.connection != e.ws {
				continue
			}
			if r.err != nil {
				e.failed()
			} else if err := e.frame(ctx, r.frame); err != nil {
				e.failedPoll(err)
			}
		case <-ticker.C:
			if !time.Now().Before(e.nextNoticeRetry) {
				e.retryNotices()
			}
			if e.ws != nil && !time.Now().Before(e.nextPing) {
				if e.write(meshFrame{Type: "ping"}) != nil {
					e.failed()
				}
				e.nextPing = time.Now().Add(25 * time.Second)
			}
		}
		e.flushTrips()
		if e.flushed && e.ws != nil && !e.paused {
			if err := e.drain(); err != nil {
				e.failed()
			}
		}
	}
}

func (e *MeshEngine) refresh() error {
	return e.refreshWithDirectoryDemand(false)
}

func (e *MeshEngine) refreshWithDirectoryDemand(demand bool) error {
	a, binding := e.bridge.opts.Store.meshAccountSnapshot()
	member := a.State == "member" && a.AccountID != "" && a.RelayURL != ""
	if e.binding != binding || e.bound && !member {
		e.disconnect()
		e.bound = false
		e.ready = false
		e.dirValid = false
		e.directory = nil
		e.paused = false
		e.pauseSeq = 0
		e.pausedBy = ""
		e.peers = map[string]meshEnginePeer{}
		e.capSeen = map[string]bool{}
		e.warnings = map[string]MeshRosterWarning{}
		e.publishGate()
		e.publishEmptyPeerFeatures()
		e.store.SetMeshDirectory(nil)
		e.loop.ResetAll()
		e.tripMu.Lock()
		e.pendingTrips = nil
		e.tripMu.Unlock()
		e.binding = binding
		e.nextRetry = time.Time{}
		e.backoff = e.bridge.opts.RetryInitial
	}
	epoch, _ := e.store.meshEngineMarker()
	if epoch != binding.Epoch {
		_, err := e.store.discardMeshOutbox("", "account_left")
		if err != nil {
			return err
		}
		defer e.retryNotices()
		if err = e.store.setMeshEngineMarker(binding.Epoch, 0); err != nil {
			return err
		}
	}
	if !member {
		e.bound = false
		e.capSeen = map[string]bool{}
		e.publishGate()
		e.publishEmptyPeerFeatures()
		return nil
	}
	r, err := verifiedAccountRoster(a)
	if err != nil {
		return err
	}
	if r == nil {
		return meshAccountError("not_member")
	}
	own, ownOK := r.HostByID(e.bridge.opts.Store.HostIdentity().HostID)
	if !ownOK || !own.Active || own.Ed25519Pub != accountPublic(a.ApproverPrivate) {
		e.bound = false
		e.ready = false
		e.dirValid = false
		e.directory = nil
		e.disconnect()
		e.peers = map[string]meshEnginePeer{}
		e.capSeen = map[string]bool{}
		e.store.SetMeshDirectory(nil)
		e.publishGate()
		e.publishEmptyPeerFeatures()
		return nil
	}
	oldPeers := e.peers
	e.bound = true
	e.roster = r
	peers := map[string]meshEnginePeer{}
	host := e.bridge.opts.Store.HostIdentity().HostID
	for _, p := range r.Subjects() {
		if p.Kind != "host" || !p.Active || p.SubjectID == host {
			continue
		}
		key, err := base64.RawURLEncoding.Strict().DecodeString(p.X25519Pub)
		if err == nil {
			peers[p.SubjectID] = meshEnginePeer{p.Label, key}
		}
	}
	e.peers = peers
	for _, d := range e.bridge.opts.Store.MeshPeerDirectories() {
		if _, ok := peers[d.HostID]; !ok {
			if err = e.bridge.opts.Store.deleteMeshPeerDirectory(d.HostID, &e.binding); err != nil {
				return err
			}
			delete(e.warnings, d.HostID)
		}
	}
	for host := range e.capSeen {
		if _, ok := peers[host]; !ok {
			delete(e.capSeen, host)
		}
	}
	for host := range e.bridge.opts.Store.PeerFeatures() {
		if _, ok := peers[host]; !ok {
			if err = e.bridge.opts.Store.setPeerFeatures(host, []string{}, &e.binding); err != nil {
				return err
			}
		}
	}
	e.publishPeerFeatures()
	e.feedDirectory()
	enabled := e.bridge.opts.Store.MeshEnabled()
	peersChanged := len(peers) != len(oldPeers)
	for id, peer := range peers {
		if prior, ok := oldPeers[id]; !ok || prior.label != peer.label || string(prior.key) != string(peer.key) {
			peersChanged = true
		}
	}
	curRev, immediate, structural := e.bridge.takeDirectorySignals(true)
	force := demand || immediate || !e.ready || !e.dirValid || peersChanged || enabled != e.enabled || structural
	e.enabled = enabled
	dirChanged := !e.dirValid || e.dirRev != curRev
	if dirChanged && !force && !e.dirDebounce.due() && e.dirBuild.blocked() {
		e.dirBuild.deferBuild(&e.dirDebounce)
		dirChanged = false
	}
	var snap bridgeDirectorySnapshot
	if dirChanged {
		snap = e.bridge.directorySnapshot()
		e.dirBuild.observe(snap, &e.dirDebounce)
		sessions := make(map[string]SessionDirectoryEntry, len(snap.entries))
		for _, s := range snap.entries {
			sessions[s.SessionReplyID] = s
		}
		e.sessions = sessions
	}
	if !e.ready {
		e.paused, e.pauseSeq, e.pausedBy = false, 0, ""
		if p, ok := e.bridge.opts.Store.HeldMeshPause(a.AccountID); ok {
			if err = e.restorePause(p); err != nil {
				return err
			}
		}
		e.ready = true
	}
	e.publishGate()
	remoteNext := e.directory
	if dirChanged {
		remoteNext = snap.remote
	} else if e.dirDebounce.active {
		remoteNext = e.dirPending
	}
	if e.flushed && e.ws != nil {
		var newPeers []string
		existingPeers := map[string]meshEnginePeer{}
		for id, peer := range peers {
			if _, ok := oldPeers[id]; ok {
				existingPeers[id] = peer
			} else {
				newPeers = append(newPeers, id)
			}
		}
		sort.Strings(newPeers)
		// Flush current deltas to surviving peers before a new peer snapshot
		// baseline so an A->B->A revert cannot leave newcomers stuck on B, and
		// skip removed peers that are no longer in e.peers.
		if len(newPeers) > 0 && e.enabled {
			if (dirChanged || e.dirDebounce.active) && len(existingPeers) > 0 {
				if up, rm := diffMeshDirectories(e.directory, remoteNext); len(up)+len(rm) > 0 {
					if err = e.sendDirectoryDeltaTo(existingPeers, up, rm); err != nil {
						return err
					}
				}
			}
			e.resetDirDebounce()
			e.directory = remoteNext
		}
		snapshotEntries := []SessionDirectoryEntry{}
		if e.enabled {
			snapshotEntries = remoteNext
		}
		for _, id := range newPeers {
			if err = e.sendSnapshotWithEntries(id, snapshotEntries); err != nil {
				return err
			}
		}
		if e.head != r.Head() {
			if err = e.sendHeads(); err != nil {
				return err
			}
		}
		if dirChanged || (e.dirDebounce.active && (!e.enabled || immediate || e.dirDebounce.due())) {
			if err = e.syncDirectoryDeltaWithImmediate(remoteNext, immediate); err != nil {
				return err
			}
		}
	} else {
		e.resetDirDebounce()
		if dirChanged {
			e.directory = snap.remote
		}
	}
	if dirChanged {
		e.dirRev = snap.rev
		e.dirValid = true
	}
	e.head = r.Head()
	return nil
}

func (e *MeshEngine) resetDirDebounce() {
	e.dirDebounce.reset()
	e.dirPending = nil
	if e.dirBuild.pending {
		e.dirBuild.deferBuild(&e.dirDebounce)
	}
}

func (e *MeshEngine) sendDirectoryDeltaTo(peers map[string]meshEnginePeer, upsert []SessionDirectoryEntry, remove []string) error {
	for id := range peers {
		if err := e.sendPayload(id, MeshPayload{Kind: "directory_delta", Upsert: upsert, Remove: remove}); err != nil {
			return err
		}
	}
	return nil
}

func (e *MeshEngine) sendDirectoryDelta(upsert []SessionDirectoryEntry, remove []string) error {
	return e.sendDirectoryDeltaTo(e.peers, upsert, remove)
}

func (e *MeshEngine) syncDirectoryDelta(remoteNext []SessionDirectoryEntry) error {
	return e.syncDirectoryDeltaWithImmediate(remoteNext, e.dirImmediate.Swap(false))
}

func (e *MeshEngine) syncDirectoryDeltaWithImmediate(remoteNext []SessionDirectoryEntry, immediate bool) error {
	defer e.dirBuild.rearmPending(&e.dirDebounce)
	if !e.enabled {
		e.resetDirDebounce()
		e.directory = remoteNext
		return nil
	}
	up, remove := diffMeshDirectories(e.directory, remoteNext)
	if len(up) == 0 && len(remove) == 0 {
		e.resetDirDebounce()
		e.directory = remoteNext
		return nil
	}
	if immediate || hasDirectoryLifecycleChange(e.directory, remoteNext) || e.dirDebounce.due() {
		if err := e.sendDirectoryDelta(up, remove); err != nil {
			return err
		}
		e.resetDirDebounce()
		e.directory = remoteNext
		return nil
	}
	if e.dirDebounce.active {
		upPending, rmPending := diffMeshDirectories(e.dirPending, remoteNext)
		if len(upPending) == 0 && len(rmPending) == 0 {
			// Keep the timer, but carry the latest telemetry with the real change.
			e.dirPending = remoteNext
			return nil
		}
	}
	e.dirPending = remoteNext
	if e.dirDebounce.schedule(e.bridge.opts.Now()) {
		if err := e.sendDirectoryDelta(up, remove); err != nil {
			return err
		}
		e.resetDirDebounce()
		e.directory = remoteNext
	}
	return nil
}

func (e *MeshEngine) failed() {
	e.disconnect()
	e.ready = false
	e.publishGate()
	e.state = ConnError
	e.nextRetry = e.bridge.opts.Now().Add(e.backoff)
	e.backoff = nextRelayBackoff(e.backoff, e.bridge.opts.RetryMax)
}
func (e *MeshEngine) disconnect() {
	e.stopDirectoryTimers()
	if e.socketCancel != nil {
		e.socketCancel()
		e.socketCancel = nil
	}
	closeRelaySocket(e.ws)
	e.ws = nil
	e.flushed = false
	e.flights = map[string]MeshOutboxRow{}
	e.state = ConnDisconnected
}

var _ MeshGate = (*MeshEngine)(nil)

// marshalMeshNotice keeps the PWA's known envelope kind for older clients.
func marshalMeshNotice(now time.Time, local string, peer MeshPeerSession, until time.Time) []byte {
	raw, _ := json.Marshal(struct {
		DirectoryDeltaEnvelope
		Notice struct {
			Kind  string `json:"kind"`
			Local string `json:"local_session"`
			Peer  string `json:"peer"`
			Until string `json:"until"`
		} `json:"mesh_notice"`
	}{DirectoryDeltaEnvelope: DirectoryDeltaEnvelope{V: 1, Type: "directory_delta", Upsert: []SessionDirectoryEntry{}, Remove: []string{}, TS: stamp(now)},
		Notice: struct {
			Kind  string `json:"kind"`
			Local string `json:"local_session"`
			Peer  string `json:"peer"`
			Until string `json:"until"`
		}{"loop_breaker", local, peer.HostLabel + " / " + peer.SessionLabel, stamp(until)}})
	return raw
}
