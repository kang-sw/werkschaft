package wsremote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	rfHostA    = "host-alpha"
	rfHostB    = "host-beta"
	rfHostC    = "host-charlie"
	rfHostEvil = "host-evil"
)

type roomFanoutGate struct {
	mu       sync.Mutex
	detector *MeshLoopDetector
	localErr func(string) error
	peerErr  func(string) error
}

func (g *roomFanoutGate) LocalAllowed(session string) error {
	g.mu.Lock()
	fn := g.localErr
	g.mu.Unlock()
	if fn != nil {
		return fn(session)
	}
	return nil
}
func (g *roomFanoutGate) PeerAllowed(host string) error {
	g.mu.Lock()
	fn := g.peerErr
	g.mu.Unlock()
	if fn != nil {
		return fn(host)
	}
	return nil
}
func (g *roomFanoutGate) LoopCheck(e MeshEdge, text string) LoopVerdict {
	return g.detector.Check(e, text)
}
func (g *roomFanoutGate) LoopRecord(e MeshEdge, text string) { g.detector.Record(e, text) }

type roomFanoutMailbox struct {
	mu          sync.Mutex
	witnesses   map[string]Delivery
	queued      []Delivery
	enqueues    int
	finalized   int
	enqueueErr  func(Delivery) error
	recordOnErr bool
	after       func(Delivery)
}

func newRoomFanoutMailbox() *roomFanoutMailbox {
	return &roomFanoutMailbox{witnesses: map[string]Delivery{}}
}

func (m *roomFanoutMailbox) enqueue(_ context.Context, d Delivery) (bool, error) {
	m.mu.Lock()
	errFn, recordOnErr := m.enqueueErr, m.recordOnErr
	m.mu.Unlock()
	if errFn != nil {
		if err := errFn(d); err != nil {
			if recordOnErr {
				m.mu.Lock()
				if _, seen := m.witnesses[d.Key]; !seen {
					m.witnesses[d.Key] = d
					m.queued = append(m.queued, d)
					m.enqueues++
				}
				m.mu.Unlock()
			}
			return false, err
		}
	}
	m.mu.Lock()
	_, seen := m.witnesses[d.Key]
	if !seen {
		m.witnesses[d.Key] = d
		m.queued = append(m.queued, d)
		m.enqueues++
	}
	after := m.after
	m.mu.Unlock()
	if after != nil {
		after(d)
	}
	return !seen, nil
}

func (m *roomFanoutMailbox) finalize(_ context.Context, d Delivery) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.witnesses, d.Key)
	m.finalized++
	return nil
}

func (m *roomFanoutMailbox) deliveriesFor(session string) []Delivery {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Delivery
	for _, d := range m.queued {
		if d.SessionReplyID == session {
			out = append(out, d)
		}
	}
	return out
}

func (m *roomFanoutMailbox) totalEnqueues() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enqueues
}

func (m *roomFanoutMailbox) witnessCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.witnesses)
}

type roomFanoutFixture struct {
	t           *testing.T
	dir         string
	s           *Store
	opts        Options
	mb          *roomFanoutMailbox
	gate        *roomFanoutGate
	mu          sync.Mutex
	now         time.Time
	classify    func(string) SessionClass
	owners      []RoomOwnerSlot
	features    map[string]map[string]bool
	labels      map[string]string
	notifyCount atomic.Int64
	useGate     bool
}

func newRoomFanoutFixture(t *testing.T) *roomFanoutFixture {
	t.Helper()
	f := &roomFanoutFixture{
		t: t, dir: t.TempDir(), mb: newRoomFanoutMailbox(), now: testTime,
		classify: func(string) SessionClass { return AutoWake },
		owners:   []RoomOwnerSlot{{DeviceID: "dev-one", SlotID: "slot-one"}, {DeviceID: "dev-two", SlotID: "slot-two"}},
		features: map[string]map[string]bool{rfHostB: {"daemon_room_fanout": true}, rfHostC: {"daemon_room_fanout": true}},
		labels:   map[string]string{rfHostA: "Host-A", rfHostB: "Host-B", rfHostC: "Host-C"},
		useGate:  true,
	}
	f.opts = Options{
		Now:      func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now },
		Classify: func(s string) SessionClass { f.mu.Lock(); fn := f.classify; f.mu.Unlock(); return fn(s) },
		Enqueue:  f.mb.enqueue, Finalize: f.mb.finalize,
	}
	f.gate = &roomFanoutGate{detector: NewMeshLoopDetector(f.opts.Now)}
	f.s = openTest(t, f.dir, f.opts)
	f.configure()
	return f
}

func (f *roomFanoutFixture) configure() {
	f.s.SetMeshContext(MeshContext{HostID: rfHostA, SessionLabel: func(s string) string { return s }, PauseGeneration: func() int64 { return 1 }})
	if f.useGate {
		f.s.SetMeshGate(f.gate)
	} else {
		f.s.SetMeshGate(nil)
	}
	f.s.SetRoomContext(RoomContext{
		HostID: rfHostA,
		OwnerSlots: func() []RoomOwnerSlot {
			f.mu.Lock()
			defer f.mu.Unlock()
			return append([]RoomOwnerSlot(nil), f.owners...)
		},
		PeerHasFeature: func(hostID, feature string) bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.features[hostID][feature]
		},
		HostLabel: func(hostID string) string {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.labels[hostID]
		},
		Notify: func() { f.notifyCount.Add(1) },
	})
}

func (f *roomFanoutFixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}
func (f *roomFanoutFixture) setFeature(hostID, feat string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.features[hostID] == nil {
		f.features[hostID] = map[string]bool{}
	}
	f.features[hostID][feat] = on
}
func (f *roomFanoutFixture) setLabel(hostID, label string) {
	f.mu.Lock()
	f.labels[hostID] = label
	f.mu.Unlock()
}
func (f *roomFanoutFixture) setLocalErr(fn func(string) error) {
	f.gate.mu.Lock()
	f.gate.localErr = fn
	f.gate.mu.Unlock()
}
func (f *roomFanoutFixture) setPeerErr(fn func(string) error) {
	f.gate.mu.Lock()
	f.gate.peerErr = fn
	f.gate.mu.Unlock()
}
func (f *roomFanoutFixture) reopen(t *testing.T) {
	t.Helper()
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	f.s = openTest(t, f.dir, f.opts)
	f.configure()
}
func (f *roomFanoutFixture) bindAll(sessions ...string) {
	f.t.Helper()
	for _, id := range sessions {
		bind(f.t, f.s, id, RemoteBound)
	}
}
func (f *roomFanoutFixture) ackAllOutbox(clientID string) {
	f.t.Helper()
	for _, r := range pending(f.t, f.s, clientID) {
		if err := f.s.AckOutbox(r.Seq); err != nil {
			f.t.Fatal(err)
		}
	}
}
func (f *roomFanoutFixture) drainMesh() {
	f.t.Helper()
	for _, r := range meshRows(f.t, f.s) {
		if err := f.s.MeshAccepted(r.Seq); err != nil {
			f.t.Fatal(err)
		}
	}
}
func (f *roomFanoutFixture) browserGroupHandle(clientID, convID, session, eventID, text string) string {
	f.t.Helper()
	return admit(f.t, f.s, InboundRequest{
		ClientID: clientID, ConvID: convID, EventID: eventID, SessionReplyID: session,
		ConvKind: Group, RoomTitle: "Room", Sender: "Owner", Members: "Alpha, Gamma", Content: text,
	}).Handle
}
func (f *roomFanoutFixture) roomMeshEvents(t *testing.T) map[string][]RoomEvent {
	t.Helper()
	out := map[string][]RoomEvent{}
	for _, r := range meshRows(t, f.s) {
		if r.Kind != "room_event" {
			continue
		}
		p := meshPayload(t, r)
		if p.RoomEvent == nil {
			t.Fatalf("missing RoomEvent payload: %+v", r)
		}
		out[r.PeerHostID] = append(out[r.PeerHostID], *p.RoomEvent)
	}
	return out
}
func (f *roomFanoutFixture) roomSyncEvents(t *testing.T, deviceID string) []RoomSyncEventEnvelope {
	t.Helper()
	rows, err := f.s.PendingRoomSync(deviceID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []RoomSyncEventEnvelope
	for _, r := range rows {
		if r.Kind != "room_sync_event" {
			continue
		}
		var env RoomSyncEventEnvelope
		if err := json.Unmarshal(r.PayloadJSON, &env); err != nil {
			t.Fatalf("unmarshal room_sync_event: %v", err)
		}
		out = append(out, env)
	}
	return out
}

func rfManifest(convID, title string, rev, budget int64, members ...RoomMember) RoomManifest {
	return RoomManifest{
		ConvID: convID, ManifestRev: rev, UpdatedByDevice: "slot-one", Title: title,
		FanoutMode: RoomFanoutDaemon, HopBudget: budget, Members: members,
	}
}

func assertRoomErr(t *testing.T, err error, wantCode ErrorCode, wantDetail string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != wantCode || (wantDetail != "" && e.Detail != wantDetail) {
		t.Fatalf("got err=%v; want code=%s detail=%q", err, wantCode, wantDetail)
	}
}

func assertNoRoomClientOutbox(t *testing.T, s *Store) {
	t.Helper()
	if rows := pending(t, s, RoomClientID); len(rows) != 0 {
		t.Fatalf("unexpected RoomClientID outbox rows: %+v", rows)
	}
}

func isLowerHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func TestRoomFanoutOriginRowsAndSameHostSiblings(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha", "beta", "mutedlocal")
	m := rfManifest("room:origin", "Alpha Room", 1, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostA, "beta", "Beta", false},
		RoomMember{rfHostA, "mutedlocal", "MutedLocal", true},
		RoomMember{rfHostB, "gamma", "Gamma", false},
		RoomMember{rfHostB, "delta", "Delta", false},
		RoomMember{rfHostB, "mutedremote", "MutedB", true},
		RoomMember{rfHostC, "mutedcharlie", "MutedC", true},
	)
	if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
		t.Fatal(err)
	}
	f.drainMesh()
	hAlpha := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "human-seed-1", "hi")
	f.ackAllOutbox("dev-one")

	syncCh := f.s.SubscribeRoomSync()
	select {
	case <-syncCh:
	default:
	}
	beforeNotify := f.notifyCount.Load()
	beforeEnqueues := f.mb.totalEnqueues()
	if err := f.s.SendReply("alpha", hAlpha, "hello room"); err != nil {
		t.Fatal(err)
	}
	if f.notifyCount.Load() <= beforeNotify {
		t.Fatal("expected RoomContext.Notify on origin fan-out")
	}
	select {
	case <-syncCh:
	default:
		t.Fatal("expected SubscribeRoomSync signal on origin fan-out")
	}

	// One room_event mesh row total: Host B only (2 unmuted members coalesce; Host C only muted).
	allMesh := meshRows(t, f.s)
	if len(allMesh) != 1 {
		t.Fatalf("mesh outbox len=%d want 1: %+v", len(allMesh), allMesh)
	}
	row := allMesh[0]
	if row.Kind != "room_event" || row.PeerHostID != rfHostB || row.Handle != "" || row.SessionReplyID != "alpha" || row.PeerSessionID != "" {
		t.Fatalf("unexpected mesh row: %+v", row)
	}
	ev := meshPayload(t, row).RoomEvent
	if ev == nil || !isLowerHex32(ev.OriginEventID) || row.MailID != ev.OriginEventID ||
		ev.ConvID != m.ConvID || ev.FromSession != "alpha" || ev.FromLabel != "Alpha" ||
		ev.Text != "hello room" || ev.Hop != 1 || ev.ResetEventID != "" || !reflect.DeepEqual(ev.Manifest, m) {
		t.Fatalf("unexpected mesh RoomEvent: %+v", ev)
	}

	// Owner room_sync_event queued for every owner slot.
	wantSyncID := NormalizeWireEnvelopeID("room-sync:" + ev.OriginEventID)
	for _, dev := range []string{"dev-one", "dev-two"} {
		evs := f.roomSyncEvents(t, dev)
		if len(evs) != 1 {
			t.Fatalf("%s sync events=%d want 1", dev, len(evs))
		}
		se := evs[0]
		if !se.DisplayOnly || se.Role != "agent" || se.OriginHostID != rfHostA || se.SessionReplyID != "alpha" ||
			se.SenderLabel != "Alpha" || se.Text != "hello room" || se.Hop != 1 || se.ManifestRev != 1 ||
			se.ForwardingStopped || se.StopReason != "" || len(se.SkippedHosts) != 0 ||
			se.OriginEventID != ev.OriginEventID || se.EventID != wantSyncID+":hop-reset:WzAsIiIsIiJd" {
			t.Fatalf("%s unexpected room_sync_event: %+v", dev, se)
		}
	}

	// Same-host sibling beta delivered once; alpha & mutedlocal untouched.
	if f.mb.totalEnqueues()-beforeEnqueues != 1 || len(f.mb.deliveriesFor("mutedlocal")) != 0 {
		t.Fatalf("unexpected sibling counts: total=%d muted=%d", f.mb.totalEnqueues()-beforeEnqueues, len(f.mb.deliveriesFor("mutedlocal")))
	}
	bd := f.mb.deliveriesFor("beta")[0]
	if bd.ClientID != RoomClientID || bd.ConvID != m.ConvID || bd.EventID != ev.OriginEventID || bd.Envelope.Label != "Alpha" {
		t.Fatalf("unexpected sibling delivery: %+v", bd)
	}
	for _, sub := range []string{"Alpha Room", "Alpha, Beta, MutedLocal, Gamma, Delta, MutedB, MutedC", "Alpha", "hello room"} {
		if !strings.Contains(bd.Envelope.Content, sub) {
			t.Fatalf("sibling envelope missing %q: %s", sub, bd.Envelope.Content)
		}
	}
	if len(pending(t, f.s, "dev-one")) != 0 {
		t.Fatal("daemon room wrote browser outbox row")
	}
	assertNoRoomClientOutbox(t, f.s)

	// SystemNotice suppressed; oversize and removed-member sends refused atomically.
	if err := f.s.SystemNotice("alpha", hAlpha, "suppressed"); err != nil {
		t.Fatal(err)
	}
	assertRoomErr(t, f.s.SendReply("alpha", hAlpha, strings.Repeat("x", MeshCiphertextLimit)), InvalidRequest, "message too large for the agent mesh")
	if len(meshRows(t, f.s)) != 1 || len(f.roomSyncEvents(t, "dev-one")) != 1 || len(f.mb.deliveriesFor("beta")) != 1 {
		t.Fatal("SystemNotice or oversize refusal had side effects")
	}
	m2 := rfManifest(m.ConvID, m.Title, 2, 12, RoomMember{rfHostA, "beta", "Beta", false}, RoomMember{rfHostB, "gamma", "Gamma", false})
	if err := f.s.UpsertRoomManifest("slot-one", m2); err != nil {
		t.Fatal(err)
	}
	assertRoomErr(t, f.s.SendReply("alpha", hAlpha, "after removal"), PeerUnavailable, "this session is not a member of the daemon-driven room")
	if len(f.roomSyncEvents(t, "dev-one")) != 1 || len(f.mb.deliveriesFor("beta")) != 1 {
		t.Fatal("non-member refusal wrote rows")
	}
}

func TestRoomFanoutInboundExactOnceDuplicateAndAuth(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha", "beta", "mutedlocal")
	f.setLabel(rfHostB, "PeerHost")
	m := rfManifest("room:in", "Inbound Room", 1, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostA, "beta", "Beta", false},
		RoomMember{rfHostA, "mutedlocal", "Muted", true},
		RoomMember{rfHostB, "gamma", "Gamma", false},
	)
	ev := RoomEvent{OriginEventID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: "from peer host", Hop: 1, Manifest: m}

	// Embedded manifest bootstraps room and delivers once to unmuted local targets.
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
		t.Fatal(err)
	}
	stored, ok := f.s.RoomManifest(m.ConvID)
	if !ok || !reflect.DeepEqual(stored, m) {
		t.Fatalf("embedded manifest not stored: ok=%v %+v", ok, stored)
	}
	if len(f.mb.deliveriesFor("alpha")) != 1 || len(f.mb.deliveriesFor("beta")) != 1 || len(f.mb.deliveriesFor("mutedlocal")) != 0 {
		t.Fatal("unexpected inbound target set")
	}
	ad := f.mb.deliveriesFor("alpha")[0]
	if ad.ClientID != RoomClientID || ad.ConvID != m.ConvID || ad.EventID != ev.OriginEventID ||
		ad.Envelope.Label != "PeerHost / Gamma" || !strings.Contains(ad.Envelope.Content, "PeerHost / Gamma") || !strings.Contains(ad.Envelope.Content, "from peer host") {
		t.Fatalf("unexpected inbound delivery: %+v", ad)
	}
	// Terminal: zero re-fan-out, zero owner sync rows, zero RoomClientID receipts.
	if len(meshRows(t, f.s)) != 0 || len(f.roomSyncEvents(t, "dev-one")) != 0 {
		t.Fatal("inbound room_event re-fanned-out or wrote owner sync")
	}
	assertNoRoomClientOutbox(t, f.s)

	// Duplicate origin_event_id is exact-once.
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
		t.Fatal(err)
	}
	if f.mb.totalEnqueues() != 2 {
		t.Fatalf("duplicate re-enqueued: total=%d want 2", f.mb.totalEnqueues())
	}

	// Per-target LocalAllowed skips only the blocked target.
	f.setLocalErr(func(s string) error {
		if s == "beta" {
			return refusal(MeshDisabled, "beta off")
		}
		return nil
	})
	ev2 := ev
	ev2.OriginEventID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	ev2.Hop, ev2.Text = 2, "selective gate"
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev2); err != nil {
		t.Fatal(err)
	}
	if len(f.mb.deliveriesFor("alpha")) != 2 || len(f.mb.deliveriesFor("beta")) != 1 {
		t.Fatalf("per-target gate mismatch: alpha=%d beta=%d", len(f.mb.deliveriesFor("alpha")), len(f.mb.deliveriesFor("beta")))
	}
	f.setLocalErr(nil)

	// Non-member source host cannot update manifest or deliver; non-member session refused.
	evilM := m
	evilM.ManifestRev, evilM.Title = 99, "Hijacked"
	evilEv := ev
	evilEv.OriginEventID, evilEv.Manifest = "cccccccccccccccccccccccccccccccc", evilM
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostEvil, evilEv); err != nil {
		t.Fatal(err)
	}
	stored, _ = f.s.RoomManifest(m.ConvID)
	if stored.ManifestRev != 1 || stored.Title != "Inbound Room" || f.mb.totalEnqueues() != 3 {
		t.Fatalf("non-member host hijacked room: %+v enqueues=%d", stored, f.mb.totalEnqueues())
	}
	badSender := ev
	badSender.OriginEventID, badSender.FromSession = "dddddddddddddddddddddddddddddddd", "intruder"
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, badSender); err != nil {
		t.Fatal(err)
	}

	// Embedded paused (rev 2) and PWA (rev 3) manifests apply state and refuse delivery.
	pausedM := m
	pausedM.ManifestRev, pausedM.Paused = 2, true
	pausedEv := ev
	pausedEv.OriginEventID, pausedEv.Manifest = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", pausedM
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, pausedEv); err != nil {
		t.Fatal(err)
	}
	pwaM := m
	pwaM.ManifestRev, pwaM.Paused, pwaM.FanoutMode = 3, false, RoomFanoutPWA
	pwaEv := ev
	pwaEv.OriginEventID, pwaEv.Manifest = "ffffffffffffffffffffffffffffffff", pwaM
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, pwaEv); err != nil {
		t.Fatal(err)
	}
	stored, _ = f.s.RoomManifest(m.ConvID)
	if stored.ManifestRev != 3 || stored.FanoutMode != RoomFanoutPWA || f.mb.totalEnqueues() != 3 {
		t.Fatalf("paused/pwa refusal mismatch: %+v enqueues=%d", stored, f.mb.totalEnqueues())
	}
	invalidEv := ev
	invalidEv.Hop = 0
	assertRoomErr(t, f.s.AdmitRoomEvent(context.Background(), rfHostB, invalidEv), InvalidRequest, "")
}

func TestRoomFanoutHopBudgetDefault12AndUnlimitedLoopBreaker(t *testing.T) {
	t.Run("default_hop_budget_12", func(t *testing.T) {
		f := newRoomFanoutFixture(t)
		f.bindAll("alpha")
		m := rfManifest("room:hop12", "Hop12", 1, 12, RoomMember{rfHostA, "alpha", "Alpha", false}, RoomMember{rfHostB, "gamma", "Gamma", false})
		if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
			t.Fatal(err)
		}
		h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-hop12", "go")
		for i := 1; i <= 12; i++ {
			if err := f.s.SendReply("alpha", h, fmt.Sprintf("distinct hop %d", i)); err != nil {
				t.Fatalf("hop %d: %v", i, err)
			}
		}
		meshEvs := f.roomMeshEvents(t)[rfHostB]
		if len(meshEvs) != 12 || meshEvs[11].Hop != 12 {
			t.Fatalf("mesh events=%d last=%+v", len(meshEvs), meshEvs[len(meshEvs)-1])
		}
		// 13th and 14th sends stop at hop_limit with Hop=13 (count unchanged at 12).
		for attempt := 13; attempt <= 14; attempt++ {
			if err := f.s.SendReply("alpha", h, fmt.Sprintf("over %d", attempt)); err != nil {
				t.Fatal(err)
			}
		}
		if len(f.roomMeshEvents(t)[rfHostB]) != 12 {
			t.Fatal("over-budget send wrote mesh row")
		}
		syncs := f.roomSyncEvents(t, "dev-one")
		for _, idx := range []int{12, 13} {
			if se := syncs[idx]; !se.ForwardingStopped || se.StopReason != RoomStopHopLimit || se.Hop != 13 {
				t.Fatalf("sync[%d] = %+v; want stopped/hop_limit/hop=13", idx, se)
			}
		}
	})

	t.Run("unlimited_hops_and_repeat_breaker", func(t *testing.T) {
		f := newRoomFanoutFixture(t)
		f.bindAll("alpha", "beta")
		m := rfManifest("room:unlim", "Unlimited", 1, 0,
			RoomMember{rfHostA, "alpha", "Alpha", false},
			RoomMember{rfHostA, "beta", "Beta", false},
			RoomMember{rfHostB, "gamma", "Gamma", false},
		)
		if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
			t.Fatal(err)
		}
		h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-unlim", "go")
		for i := 1; i <= 14; i++ {
			if err := f.s.SendReply("alpha", h, fmt.Sprintf("unique %d", i)); err != nil {
				t.Fatal(err)
			}
		}
		if len(f.roomMeshEvents(t)[rfHostB]) != 14 || len(f.mb.deliveriesFor("beta")) != 14 {
			t.Fatal("HopBudget=0 did not bypass 12-hop limit")
		}
		// Repeat breaker: 2 normalized repeats pass, 3rd trips and blocks all targets.
		for _, body := range []string{"repeat check", "  REPEAT   CHECK ", "repeat check", "fresh while open"} {
			if err := f.s.SendReply("alpha", h, body); err != nil {
				t.Fatal(err)
			}
		}
		if len(f.roomMeshEvents(t)[rfHostB]) != 16 || len(f.mb.deliveriesFor("beta")) != 16 {
			t.Fatal("repeat breaker leaked to remote or sibling")
		}
		syncs := f.roomSyncEvents(t, "dev-one")
		for _, idx := range []int{16, 17} {
			if se := syncs[idx]; !se.ForwardingStopped || se.StopReason != RoomStopLoopBreaker || se.Hop != 17 {
				t.Fatalf("breaker sync[%d] = %+v; want stopped/loop_breaker/hop=17", idx, se)
			}
		}
		// Cooldown expires after 10 minutes on injected clock.
		f.advance(10*time.Minute + time.Second)
		if err := f.s.SendReply("alpha", h, "after cooldown"); err != nil {
			t.Fatal(err)
		}
		if evs := f.roomMeshEvents(t)[rfHostB]; len(evs) != 17 || evs[16].Hop != 17 {
			t.Fatalf("post-cooldown failed: len=%d", len(evs))
		}
	})

	t.Run("alternation_breaker_and_receiver_refusal", func(t *testing.T) {
		f := newRoomFanoutFixture(t)
		f.bindAll("alpha")
		m := rfManifest("room:alt", "Alt", 1, 0, RoomMember{rfHostA, "alpha", "Alpha", false}, RoomMember{rfHostB, "gamma", "Gamma", false})
		if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
			t.Fatal(err)
		}
		h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-alt", "start")
		beforeAlpha := len(f.mb.deliveriesFor("alpha"))

		for round := 1; round <= 10; round++ {
			if err := f.s.SendReply("alpha", h, fmt.Sprintf("ping %d", round)); err != nil {
				t.Fatal(err)
			}
			inEv := RoomEvent{OriginEventID: fmt.Sprintf("alt-in-%02d", round), ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: fmt.Sprintf("pong %d", round), Hop: int64(round * 2), Manifest: m}
			if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, inEv); err != nil {
				t.Fatal(err)
			}
		}
		if len(f.roomMeshEvents(t)[rfHostB]) != 10 || len(f.mb.deliveriesFor("alpha"))-beforeAlpha != 10 {
			t.Fatal("first 20 alternating turns should succeed")
		}
		// 21st alternating turn trips origin; receiver also refuses on open breaker.
		if err := f.s.SendReply("alpha", h, "ping 11 trips"); err != nil {
			t.Fatal(err)
		}
		if len(f.roomMeshEvents(t)[rfHostB]) != 10 {
			t.Fatal("21st alternating send leaked")
		}
		syncs := f.roomSyncEvents(t, "dev-one")
		if last := syncs[len(syncs)-1]; !last.ForwardingStopped || last.StopReason != RoomStopLoopBreaker {
			t.Fatalf("21st sync = %+v", last)
		}
		if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{
			OriginEventID: "alt-in-blocked", ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: "pong open", Hop: 22, Manifest: m,
		}); err != nil {
			t.Fatal(err)
		}
		if len(f.mb.deliveriesFor("alpha"))-beforeAlpha != 10 {
			t.Fatal("receiver delivered inbound on open breaker")
		}
		// reset_hops clears loop detector immediately.
		if err := f.s.ApplyRoomControl("slot-one", RoomControl{ConvID: m.ConvID, Action: "reset_hops", ControlID: "ctrl-unblock", Manifest: m}); err != nil {
			t.Fatal(err)
		}
		if err := f.s.SendReply("alpha", h, "after reset"); err != nil {
			t.Fatal(err)
		}
		evs := f.roomMeshEvents(t)[rfHostB]
		if len(evs) != 11 || evs[10].Hop != 1 || evs[10].ResetEventID != "ctrl-unblock" {
			t.Fatalf("post-reset event = %+v", evs[len(evs)-1])
		}
	})
}

func TestRoomFanoutPauseResumeAndLocalOnlyGate(t *testing.T) {
	t.Run("manifest_pause_resume_and_peer_control", func(t *testing.T) {
		f := newRoomFanoutFixture(t)
		f.bindAll("alpha", "beta")
		m := rfManifest("room:pause", "Pause", 1, 12,
			RoomMember{rfHostA, "alpha", "Alpha", false},
			RoomMember{rfHostA, "beta", "Beta", false},
			RoomMember{rfHostB, "gamma", "Gamma", false},
		)
		if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
			t.Fatal(err)
		}
		h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-pause", "hi")

		mPaused := m
		mPaused.ManifestRev, mPaused.Paused = 2, true
		if err := f.s.ApplyRoomControl("slot-one", RoomControl{ConvID: m.ConvID, Action: "pause", ControlID: "ctrl-p1", Manifest: mPaused}); err != nil {
			t.Fatal(err)
		}
		if err := f.s.SendReply("alpha", h, "while paused"); err != nil {
			t.Fatal(err)
		}
		if len(f.roomMeshEvents(t)[rfHostB]) != 0 || len(f.mb.deliveriesFor("beta")) != 0 {
			t.Fatal("paused manifest leaked")
		}
		if syncs := f.roomSyncEvents(t, "dev-one"); len(syncs) != 1 || !syncs[0].ForwardingStopped || syncs[0].StopReason != RoomStopPaused || syncs[0].Hop != 1 {
			t.Fatalf("paused sync = %+v", syncs)
		}
		// Inbound with older rev while paused is refused.
		if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{
			OriginEventID: "in-paused", ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: "nope", Hop: 1, Manifest: m,
		}); err != nil {
			t.Fatal(err)
		}
		if len(f.mb.deliveriesFor("beta")) != 0 {
			t.Fatal("inbound delivered while paused")
		}

		// Resume (rev 3) restores fan-out at hop 1.
		mResumed := m
		mResumed.ManifestRev, mResumed.Paused = 3, false
		if err := f.s.ApplyRoomControl("slot-one", RoomControl{ConvID: m.ConvID, Action: "resume", ControlID: "ctrl-r1", Manifest: mResumed}); err != nil {
			t.Fatal(err)
		}
		if err := f.s.SendReply("alpha", h, "after resume"); err != nil {
			t.Fatal(err)
		}
		if evs := f.roomMeshEvents(t)[rfHostB]; len(evs) != 1 || evs[0].Hop != 1 || len(f.mb.deliveriesFor("beta")) != 1 {
			t.Fatalf("after resume failed: mesh=%+v beta=%d", evs, len(f.mb.deliveriesFor("beta")))
		}

		// Peer AdmitRoomControl pauses without re-replicating.
		f.drainMesh()
		mPeerPaused := m
		mPeerPaused.ManifestRev, mPeerPaused.Paused = 4, true
		if err := f.s.AdmitRoomControl(rfHostB, RoomControl{ConvID: m.ConvID, Action: "pause", ControlID: "ctrl-p2", Manifest: mPeerPaused}); err != nil {
			t.Fatal(err)
		}
		if len(meshRows(t, f.s)) != 0 {
			t.Fatal("AdmitRoomControl re-replicated")
		}
		if err := f.s.SendReply("alpha", h, "peer paused"); err != nil {
			t.Fatal(err)
		}
		if syncs := f.roomSyncEvents(t, "dev-one"); !syncs[len(syncs)-1].ForwardingStopped || syncs[len(syncs)-1].StopReason != RoomStopPaused {
			t.Fatalf("peer pause sync = %+v", syncs[len(syncs)-1])
		}
	})

	t.Run("mesh_gate_paused_vs_disabled_local_only", func(t *testing.T) {
		f := newRoomFanoutFixture(t)
		f.bindAll("alpha", "beta")
		mixed := rfManifest("room:mixed", "Mixed", 1, 12,
			RoomMember{rfHostA, "alpha", "Alpha", false},
			RoomMember{rfHostA, "beta", "Beta", false},
			RoomMember{rfHostB, "gamma", "Gamma", false},
		)
		if err := f.s.UpsertRoomManifest("slot-one", mixed); err != nil {
			t.Fatal(err)
		}
		hMixed := f.browserGroupHandle("dev-one", mixed.ConvID, "alpha", "seed-mixed", "hi")

		// MeshPaused blocks ALL (remote + local sibling).
		f.setLocalErr(func(string) error { return refusal(MeshPaused, "paused") })
		if err := f.s.SendReply("alpha", hMixed, "mesh paused"); err != nil {
			t.Fatal(err)
		}
		if len(f.roomMeshEvents(t)[rfHostB]) != 0 || len(f.mb.deliveriesFor("beta")) != 0 {
			t.Fatal("MeshPaused leaked")
		}
		if syncs := f.roomSyncEvents(t, "dev-one"); !syncs[len(syncs)-1].ForwardingStopped || syncs[len(syncs)-1].StopReason != RoomStopPaused {
			t.Fatalf("MeshPaused sync = %+v", syncs[len(syncs)-1])
		}

		// MeshDisabled skips remote with mesh_unavailable, delivers same-host sibling.
		f.setLocalErr(func(string) error { return refusal(MeshDisabled, "disabled") })
		if err := f.s.SendReply("alpha", hMixed, "mesh disabled"); err != nil {
			t.Fatal(err)
		}
		if len(f.roomMeshEvents(t)[rfHostB]) != 0 || len(f.mb.deliveriesFor("beta")) != 1 {
			t.Fatal("MeshDisabled did not deliver sibling / skip remote")
		}
		if syncs := f.roomSyncEvents(t, "dev-one"); syncs[len(syncs)-1].ForwardingStopped || syncs[len(syncs)-1].StopReason != RoomStopMeshUnavailable {
			t.Fatalf("MeshDisabled sync = %+v", syncs[len(syncs)-1])
		}

		// Purely local-only room: nil/disabled gate delivers cleanly, MeshPaused still blocks.
		localOnly := rfManifest("room:localonly", "LocalOnly", 1, 12,
			RoomMember{rfHostA, "alpha", "Alpha", false},
			RoomMember{rfHostA, "beta", "Beta", false},
		)
		if err := f.s.UpsertRoomManifest("slot-one", localOnly); err != nil {
			t.Fatal(err)
		}
		hLocal := f.browserGroupHandle("dev-one", localOnly.ConvID, "alpha", "seed-localonly", "hi")
		f.s.SetMeshGate(nil)
		if err := f.s.SendReply("alpha", hLocal, "local nil gate"); err != nil {
			t.Fatal(err)
		}
		if len(f.mb.deliveriesFor("beta")) != 2 {
			t.Fatal("local-only room with nil gate missed sibling")
		}
		if syncs := f.roomSyncEvents(t, "dev-one"); syncs[len(syncs)-1].ForwardingStopped || syncs[len(syncs)-1].StopReason != "" {
			t.Fatalf("local-only nil gate sync = %+v", syncs[len(syncs)-1])
		}
		f.s.SetMeshGate(f.gate)
		f.setLocalErr(func(string) error { return refusal(MeshPaused, "paused") })
		if err := f.s.SendReply("alpha", hLocal, "local paused"); err != nil {
			t.Fatal(err)
		}
		if len(f.mb.deliveriesFor("beta")) != 2 {
			t.Fatal("MeshPaused leaked into local-only room")
		}
		if syncs := f.roomSyncEvents(t, "dev-one"); !syncs[len(syncs)-1].ForwardingStopped || syncs[len(syncs)-1].StopReason != RoomStopPaused {
			t.Fatalf("local-only paused sync = %+v", syncs[len(syncs)-1])
		}
	})
}

func TestRoomFanoutUnsupportedHostLabel(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha", "beta")
	f.setFeature(rfHostB, "daemon_room_fanout", true)
	f.setFeature(rfHostC, "daemon_room_fanout", false)
	f.setLabel(rfHostB, "Lab-Box")
	f.setLabel(rfHostC, "Office-PC")

	m := rfManifest("room:unsup", "Mixed Caps", 1, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostA, "beta", "Beta", false},
		RoomMember{rfHostB, "gamma", "Gamma", false},
		RoomMember{rfHostC, "delta", "Delta", false},
		RoomMember{rfHostC, "epsilon", "Epsilon", false},
	)
	if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
		t.Fatal(err)
	}
	h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-unsup", "hi")

	// Partial fan-out: beta + Host B succeed; Host C skipped once with label "Office-PC".
	if err := f.s.SendReply("alpha", h, "partial"); err != nil {
		t.Fatal(err)
	}
	byHost := f.roomMeshEvents(t)
	if len(byHost[rfHostB]) != 1 || len(byHost[rfHostC]) != 0 || len(f.mb.deliveriesFor("beta")) != 1 {
		t.Fatalf("partial targets mismatch: mesh=%+v beta=%d", byHost, len(f.mb.deliveriesFor("beta")))
	}
	syncs := f.roomSyncEvents(t, "dev-one")
	if len(syncs) != 1 || syncs[0].ForwardingStopped || syncs[0].StopReason != RoomStopPeerUnsupported || !reflect.DeepEqual(syncs[0].SkippedHosts, []string{"Office-PC"}) {
		t.Fatalf("partial unsupported sync = %+v", syncs)
	}

	// All recipients skipped (PeerAllowed fails Host B, Host C lacks feature, beta muted).
	f.setPeerErr(func(host string) error {
		if host == rfHostB {
			return refusal(PeerUnavailable, "not active")
		}
		return nil
	})
	m2 := m
	m2.ManifestRev = 2
	m2.Members = append([]RoomMember(nil), m.Members...)
	m2.Members[1].Muted = true
	if err := f.s.UpsertRoomManifest("slot-one", m2); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SendReply("alpha", h, "all skipped"); err == nil || !strings.Contains(err.Error(), "Lab-Box") || !strings.Contains(err.Error(), "Office-PC") {
		t.Fatalf("expected skipped peer error, got %v", err)
	}
	if len(f.roomMeshEvents(t)[rfHostB]) != 1 || len(f.mb.deliveriesFor("beta")) != 1 {
		t.Fatal("all-skipped send delivered unexpectedly")
	}
	syncs = f.roomSyncEvents(t, "dev-one")
	last := syncs[len(syncs)-1]
	got := append([]string(nil), last.SkippedHosts...)
	sort.Strings(got)
	if !last.ForwardingStopped || last.StopReason != RoomStopPeerUnsupported || !reflect.DeepEqual(got, []string{"Lab-Box", "Office-PC"}) {
		t.Fatalf("all-skipped sync = %+v", last)
	}
}

func TestRoomFanoutAttachmentAtomicRefusalRemoteVsLocal(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha", "beta")
	m := rfManifest("room:attach", "Attach", 1, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostA, "beta", "Beta", false},
		RoomMember{rfHostB, "gamma", "Gamma", false},
	)
	if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
		t.Fatal(err)
	}
	h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-attach", "hi")

	// Remote non-muted member present -> atomic refusal before any write or hop advance.
	assertRoomErr(t, f.s.SendReply("alpha", h, `here is <ws:attach id="a1"/>`),
		AttachmentUnavailable, "use attachment-aware delivery for room attachments")
	if len(f.roomMeshEvents(t)[rfHostB]) != 0 || len(f.roomSyncEvents(t, "dev-one")) != 0 || len(f.mb.deliveriesFor("beta")) != 0 {
		t.Fatal("attachment refusal was not atomic")
	}
	if err := f.s.SendReply("alpha", h, "plain after refusal"); err != nil {
		t.Fatal(err)
	}
	if evs := f.roomMeshEvents(t)[rfHostB]; len(evs) != 1 || evs[0].Hop != 1 {
		t.Fatalf("hop advanced on refused attachment: %+v", evs)
	}

	// Mute remote member (rev 2) -> only local sibling active -> <ws:attach succeeds locally.
	mMuted := rfManifest(m.ConvID, m.Title, 2, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostA, "beta", "Beta", false},
		RoomMember{rfHostB, "gamma", "Gamma", true},
	)
	if err := f.s.UpsertRoomManifest("slot-one", mMuted); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SendReply("alpha", h, `local <ws:attach id="a2"/>`); err != nil {
		t.Fatalf("local attachment with muted remote failed: %v", err)
	}
	if len(f.roomMeshEvents(t)[rfHostB]) != 1 || len(f.mb.deliveriesFor("beta")) != 2 || !strings.Contains(f.mb.deliveriesFor("beta")[1].Envelope.Content, `<ws:attach id="a2"/>`) {
		t.Fatal("local attachment delivery mismatch")
	}

	// Purely local room accepts <ws:attach.
	localM := rfManifest("room:attachlocal", "LocalAttach", 1, 12, RoomMember{rfHostA, "alpha", "Alpha", false}, RoomMember{rfHostA, "beta", "Beta", false})
	if err := f.s.UpsertRoomManifest("slot-one", localM); err != nil {
		t.Fatal(err)
	}
	hLocal := f.browserGroupHandle("dev-one", localM.ConvID, "alpha", "seed-attach-local", "hi")
	if err := f.s.SendReply("alpha", hLocal, `same-host <ws:attach id="a3"/>`); err != nil {
		t.Fatalf("purely local room refused attachment: %v", err)
	}
	if len(f.mb.deliveriesFor("beta")) != 3 {
		t.Fatal("purely local room missed sibling attachment")
	}
}

func TestRoomFanoutReplyHandleRoutingVsOneToOne(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha")

	// 1. 1:1 DM handle stays on browser outbox.
	dm := admit(t, f.s, InboundRequest{ClientID: "dev-one", ConvID: "dm:one", EventID: "dm-1", SessionReplyID: "alpha", ConvKind: DirectMessage, Sender: "Owner", Content: "hi"})
	f.ackAllOutbox("dev-one")
	if err := f.s.SendReply("alpha", dm.Handle, "dm reply"); err != nil {
		t.Fatal(err)
	}
	if rows := pending(t, f.s, "dev-one"); len(rows) != 1 || rows[0].Kind != "reply" || rows[0].ConvID != "dm:one" {
		t.Fatalf("1:1 DM reply mismatch: %+v", rows)
	}
	if len(meshRows(t, f.s)) != 0 || len(f.roomSyncEvents(t, "dev-one")) != 0 {
		t.Fatal("1:1 DM leaked to room")
	}
	f.ackAllOutbox("dev-one")

	// 2. PWA-mode group handle stays on browser outbox.
	pwaM := rfManifest("room:pwa", "PWA", 1, 12, RoomMember{rfHostA, "alpha", "Alpha", false}, RoomMember{rfHostB, "gamma", "Gamma", false})
	pwaM.FanoutMode = RoomFanoutPWA
	if err := f.s.UpsertRoomManifest("slot-one", pwaM); err != nil {
		t.Fatal(err)
	}
	hPWA := f.browserGroupHandle("dev-one", pwaM.ConvID, "alpha", "pwa-1", "hi")
	f.ackAllOutbox("dev-one")
	if err := f.s.SendReply("alpha", hPWA, "pwa reply"); err != nil {
		t.Fatal(err)
	}
	if rows := pending(t, f.s, "dev-one"); len(rows) != 1 || rows[0].Kind != "reply" || rows[0].ConvID != "room:pwa" {
		t.Fatalf("PWA group reply mismatch: %+v", rows)
	}
	f.ackAllOutbox("dev-one")

	// 3. Daemon room: both browser handle and RoomClientID handle route to origin fan-out.
	dmRoom := rfManifest("room:route", "Daemon", 1, 12, RoomMember{rfHostA, "alpha", "Alpha", false}, RoomMember{rfHostB, "gamma", "Gamma", false})
	if err := f.s.UpsertRoomManifest("slot-one", dmRoom); err != nil {
		t.Fatal(err)
	}
	hBrowser := f.browserGroupHandle("dev-one", dmRoom.ConvID, "alpha", "daemon-human-1", "hi")
	f.ackAllOutbox("dev-one")
	if err := f.s.SendReply("alpha", hBrowser, "via browser"); err != nil {
		t.Fatal(err)
	}
	if len(pending(t, f.s, "dev-one")) != 0 || len(f.roomMeshEvents(t)[rfHostB]) != 1 {
		t.Fatal("browser handle did not route to daemon fan-out")
	}
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{
		OriginEventID: "peer-route-1", ConvID: dmRoom.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: "peer", Hop: 2, Manifest: dmRoom,
	}); err != nil {
		t.Fatal(err)
	}
	alphaDel := f.mb.deliveriesFor("alpha")
	hRoom := alphaDel[len(alphaDel)-1].Handle
	if err := f.s.SendReply("alpha", hRoom, "via room handle"); err != nil {
		t.Fatal(err)
	}
	if len(f.roomMeshEvents(t)[rfHostB]) != 2 || len(pending(t, f.s, "dev-one")) != 0 {
		t.Fatal("RoomClientID handle did not route to daemon fan-out")
	}

	// 4. Switch back to PWA (rev 2): browser handle reverts to 1:1 outbox; RoomClientID handle refused.
	downgraded := dmRoom
	downgraded.ManifestRev, downgraded.FanoutMode = 2, RoomFanoutPWA
	if err := f.s.UpsertRoomManifest("slot-one", downgraded); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SendReply("alpha", hBrowser, "reverted"); err != nil {
		t.Fatal(err)
	}
	if rows := pending(t, f.s, "dev-one"); len(rows) != 1 || rows[0].Kind != "reply" {
		t.Fatalf("browser handle did not revert to outbox: %+v", rows)
	}
	assertRoomErr(t, f.s.SendReply("alpha", hRoom, "stale room"), PeerUnavailable, "daemon-driven room is no longer active")
	if len(f.roomMeshEvents(t)[rfHostB]) != 2 {
		t.Fatal("refused RoomClientID handle wrote mesh row")
	}
	assertNoRoomClientOutbox(t, f.s)
}

func TestRoomFanoutPureRemoteMeshUnavailable(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha")
	m := rfManifest("room:disabled", "Disabled", 1, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostB, "gamma", "Gamma", false})
	if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
		t.Fatal(err)
	}
	h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-disabled", "hi")
	f.s.SetMeshGate(nil)
	if err := f.s.SendReply("alpha", h, "undelivered"); err == nil || !strings.Contains(err.Error(), RoomStopMeshUnavailable) {
		t.Fatalf("expected mesh_unavailable, got %v", err)
	}
	if len(f.roomMeshEvents(t)[rfHostB]) != 0 {
		t.Fatal("unexpected remote outbox event")
	}
	syncs := f.roomSyncEvents(t, "dev-one")
	if len(syncs) != 1 || !syncs[0].ForwardingStopped || syncs[0].StopReason != RoomStopMeshUnavailable {
		t.Fatalf("stopped outcome missing: %+v", syncs)
	}
}
