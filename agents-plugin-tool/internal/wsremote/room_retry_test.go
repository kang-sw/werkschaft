package wsremote

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type roomRetryFixture struct {
	*bridgeTestFixture
	owner    roomRuntimeOwner
	mb       *roomFanoutMailbox
	mu       sync.Mutex
	attempts map[string]int
}

func newRoomRetryFixture(t *testing.T, realClock bool, retryInitial, retryMax time.Duration, noMesh bool) *roomRetryFixture {
	t.Helper()
	f, owners := newRoomBridgeOwners(t, noMesh)
	mb := newRoomFanoutMailbox()
	rf := &roomRetryFixture{bridgeTestFixture: f, owner: owners[0], mb: mb, attempts: map[string]int{}}

	nowFn := f.now
	if realClock {
		nowFn = time.Now
		f.opts.Now = time.Now
	}
	f.opts.RetryInitial = retryInitial
	f.opts.RetryMax = retryMax

	// Replace the default fixture mailbox with one whose Enqueue supports
	// deterministic per-session transient faults while preserving witness cleanup.
	if err := f.mailbox.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(t.TempDir(), Options{
		Now:      nowFn,
		Classify: func(string) SessionClass { return AutoWake },
		Enqueue: func(ctx context.Context, d Delivery) (bool, error) {
			rf.mu.Lock()
			rf.attempts[d.SessionReplyID]++
			rf.mu.Unlock()
			return mb.enqueue(ctx, d)
		},
		Finalize: mb.finalize,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.mailbox = store
	if noMesh {
		f.opts.Mailbox = roomOnlyBridgeMailbox{store, store, store}
	} else {
		f.opts.Mailbox = store
	}
	for _, id := range []string{"alpha", "betaone", "betatwo"} {
		if err := store.SetBinding(id, RemoteBound); err != nil {
			t.Fatal(err)
		}
		f.directory.entries = append(f.directory.entries, SessionDirectoryEntry{
			SessionReplyID: id, SessionLabel: id, DeliveryMode: AutoWake, Status: "active", Hosted: true,
		})
	}
	f.start()
	roomRuntimeCap(t, f, rf.owner)
	return rf
}

func (rf *roomRetryFixture) attemptCount(session string) int {
	rf.mu.Lock()
	defer rf.mu.Unlock()
	return rf.attempts[session]
}

func (rf *roomRetryFixture) seedOwnerRoom(t *testing.T, m RoomManifest) string {
	t.Helper()
	roomRuntimeUpsert(t, rf.bridgeTestFixture, rf.owner, m)
	id := "seed-" + strings.ReplaceAll(m.ConvID, ":", "-")
	env := bridgeTestMessage(id, m.ConvID, "alpha")
	env.ConvKind = Group
	env.RoomTitle = m.Title
	roomRuntimeDevice(t, rf.bridgeTestFixture, rf.owner, env.EventID, env)
	dels := rf.mb.deliveriesFor("alpha")
	if len(dels) == 0 {
		t.Fatal("owner seed message was not delivered to alpha")
	}
	return dels[len(dels)-1].Handle
}

// Verifies S71-I4 end-to-end on a live two-host Bridge + MeshEngine pair:
// after durable acceptance, a transient sibling enqueue error never turns
// SendReply into an error, and Bridge maintenance independently retries and
// delivers the pending sibling without a second send or restart while keeping
// hops, events, remote mesh delivery, and owner sync strictly single-copy.
func TestRoomRetryIndependentBridgeRecoveryNoDuplicateFanout(t *testing.T) {
	a, b := newMeshEnginePair(t)
	o1 := roomRuntimeCertify(t, a, 161)

	// Rebind host A with a controllable per-session Enqueue callback and a fast
	// real-clock Bridge maintenance ticker before starting room traffic.
	mb := newRoomFanoutMailbox()
	if err := a.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	if err := a.mailbox.Close(); err != nil {
		t.Fatal(err)
	}
	storeA, err := Open(a.dir, Options{
		Now:      time.Now,
		Classify: func(string) SessionClass { return AutoWake },
		Enqueue:  mb.enqueue,
		Finalize: mb.finalize,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.mailbox = storeA
	for _, id := range []string{"alpha", "betaone", "betatwo"} {
		if err := storeA.SetBinding(id, RemoteBound); err != nil {
			t.Fatal(err)
		}
		a.directory.entries = append(a.directory.entries, SessionDirectoryEntry{
			SessionReplyID: id, SessionLabel: id, DeliveryMode: AutoWake, Status: "active", Hosted: true,
		})
	}
	a.opts.Mailbox = storeA
	a.opts.Now = time.Now
	a.opts.RetryInitial = 15 * time.Millisecond
	a.opts.RetryMax = 60 * time.Millisecond
	a.bridge, err = NewBridge(a.opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	roomRuntimeCap(t, a.bridgeTestFixture, o1)
	roomRuntimeFeatures(t, a, b)
	roomRuntimeFeatures(t, b, a)

	hostA, hostB := a.store.HostIdentity().HostID, b.store.HostIdentity().HostID
	m := RoomManifest{
		ConvID: "room:retry-indep", ManifestRev: 1, UpdatedByDevice: o1.d.SlotID,
		Title: "Independent Retry", FanoutMode: RoomFanoutDaemon, HopBudget: 12,
		Members: []RoomMember{
			{hostA, "alpha", "Alpha", false},
			{hostA, "betaone", "BetaOne", false},
			{hostA, "betatwo", "BetaTwo", false},
			{hostB, "session", "Gamma", false},
		},
	}
	roomRuntimeUpsert(t, a.bridgeTestFixture, o1, m)
	roomRuntimeWaitManifest(t, b.bridgeTestFixture, m)

	seedEnv := bridgeTestMessage("seed-retry-indep", m.ConvID, "alpha")
	seedEnv.ConvKind = Group
	seedEnv.RoomTitle = m.Title
	roomRuntimeDevice(t, a.bridgeTestFixture, o1, seedEnv.EventID, seedEnv)
	alphaDels := mb.deliveriesFor("alpha")
	if len(alphaDels) != 1 {
		t.Fatalf("seed delivery to alpha = %d, want 1", len(alphaDels))
	}
	h := alphaDels[0].Handle

	// Fail betatwo on its first 3 enqueue attempts: attempt 1 in finishRoomSend,
	// attempt 2 on immediate wake, attempt 3 on the first maintenance tick;
	// attempt 4 succeeds via independent Bridge actor maintenance.
	var betaTwoFails atomic.Int32
	transientErr := errors.New("transient local mailbox busy")
	mb.mu.Lock()
	mb.enqueueErr = func(d Delivery) error {
		if d.SessionReplyID == "betatwo" && betaTwoFails.Add(1) <= 3 {
			return transientErr
		}
		return nil
	}
	mb.mu.Unlock()

	if err := a.mailbox.SendReply("alpha", h, "single durable room reply"); err != nil {
		t.Fatalf("SendReply must return nil after durable room acceptance, got %v", err)
	}
	if got := len(mb.deliveriesFor("betaone")); got != 1 {
		t.Fatalf("healthy sibling betaone deliveries = %d, want 1", got)
	}

	// Do NOT issue another SendReply or call Reconcile; wait for Bridge actor
	// maintenance to independently retry and deliver betatwo.
	wstestutil.Wait(t, "independent bridge retry completes betatwo", func() (bool, string) {
		b2 := len(mb.deliveriesFor("betatwo"))
		pending := a.mailbox.PendingRoomLocalCount()
		return b2 == 1 && pending == 0, fmt.Sprintf("betatwo=%d pending=%d fails=%d", b2, pending, betaTwoFails.Load())
	})
	if betaTwoFails.Load() < 4 {
		t.Fatalf("expected >=4 betatwo enqueue attempts proving multi-tick retry, got %d", betaTwoFails.Load())
	}
	if got := len(mb.deliveriesFor("betaone")); got != 1 {
		t.Fatalf("betaone duplicated: %d", got)
	}
	b2 := mb.deliveriesFor("betatwo")
	if len(b2) != 1 || b2[0].ClientID != RoomClientID || !strings.Contains(b2[0].Envelope.Content, "single durable room reply") {
		t.Fatalf("unexpected betatwo delivery: %+v", b2)
	}

	// Remote host B receives exactly one E2EE room_event delivery.
	remoteDel := roomRuntimeDelivery(t, b.bridgeTestFixture)
	if remoteDel.ClientID != RoomClientID || remoteDel.ConvID != m.ConvID || !strings.Contains(remoteDel.Envelope.Content, "single durable room reply") {
		t.Fatalf("unexpected remote delivery: %+v", remoteDel)
	}
	meshEngineSettled(t, a)
	if len(b.deliveries) != 0 {
		t.Fatalf("remote host received duplicate deliveries: %d extra", len(b.deliveries))
	}

	// Verify exactly one hop and one room event row on origin host A.
	a.mailbox.mu.Lock()
	hopCount := a.mailbox.rooms.manifests[m.ConvID].HopCount
	var evs []roomEventRow
	for _, ev := range a.mailbox.rooms.events {
		if ev.ConvID == m.ConvID && ev.Role == "agent" {
			evs = append(evs, cloneRoomEvent(ev))
		}
	}
	a.mailbox.mu.Unlock()
	if hopCount != 1 {
		t.Fatalf("hop_count = %d, want 1", hopCount)
	}
	if len(evs) != 1 || evs[0].Status != "fanned_out" || len(evs[0].Pending) != 0 {
		t.Fatalf("unexpected room events: %+v", evs)
	}

	// Owner receives exactly one room_sync_event copy at the relay.
	wstestutil.Wait(t, "owner room_sync_event accepted at relay", func() (bool, string) {
		rows := roomRuntimeSyncRows(t, a.bridgeTestFixture, o1.d.DeviceID)
		return len(rows) == 0, fmt.Sprintf("pending_sync=%d", len(rows))
	})
	dev := a.socket(o1.d, o1.key)
	defer dev.ws.Close()
	ownerEv := a.receive(dev, "room_sync_event")
	if ownerEv["role"] != "agent" || ownerEv["origin_event_id"] != evs[0].OriginEventID || ownerEv["hop"] != float64(1) {
		t.Fatalf("unexpected owner sync copy: %+v", ownerEv)
	}
	// Verify no second owner sync copy was queued for the same reply.
	if rows := roomRuntimeSyncRows(t, a.bridgeTestFixture, o1.d.DeviceID); len(rows) != 0 {
		t.Fatalf("unexpected extra owner sync rows: %+v", rows)
	}
	assertNoRoomClientOutbox(t, a.mailbox)
}

// Verifies deterministic bounded exponential backoff, wake suppression before
// next retry deadline, partial-progress backoff reset, and clean state reset
// once all siblings deliver.
func TestRoomRetryBoundedBackoffAndPartialProgressReset(t *testing.T) {
	rf := newRoomRetryFixture(t, false, time.Second, 4*time.Second, false)
	hostA := rf.store.HostIdentity().HostID
	m := RoomManifest{
		ConvID: "room:retry-backoff", ManifestRev: 1, UpdatedByDevice: rf.owner.d.SlotID,
		Title: "Backoff Room", FanoutMode: RoomFanoutDaemon, HopBudget: 12,
		Members: []RoomMember{
			{hostA, "alpha", "Alpha", false},
			{hostA, "betaone", "BetaOne", false},
			{hostA, "betatwo", "BetaTwo", false},
		},
	}
	h := rf.seedOwnerRoom(t, m)

	var failOne, failTwo atomic.Bool
	failOne.Store(true)
	failTwo.Store(true)
	rf.mb.mu.Lock()
	rf.mb.enqueueErr = func(d Delivery) error {
		if d.SessionReplyID == "betaone" && failOne.Load() {
			return errors.New("betaone busy")
		}
		if d.SessionReplyID == "betatwo" && failTwo.Load() {
			return errors.New("betatwo busy")
		}
		return nil
	}
	rf.mb.mu.Unlock()

	if err := rf.mailbox.SendReply("alpha", h, "backoff body"); err != nil {
		t.Fatalf("SendReply failed: %v", err)
	}
	// Drain the wake emitted by finishRoomSend; retry is now scheduled at +1s.
	rf.command(func() {})
	if got := rf.mailbox.PendingRoomLocalCount(); got != 2 {
		t.Fatalf("pending = %d, want 2", got)
	}
	baseAttempts := rf.attemptCount("betaone")
	if baseAttempts != 2 {
		t.Fatalf("initial betaone attempts (finishRoomSend + wake) = %d, want 2", baseAttempts)
	}

	// Extra wakes before next deadline must not retry early.
	rf.command(func() {})
	rf.command(func() {})
	if got := rf.attemptCount("betaone"); got != baseAttempts {
		t.Fatalf("retried before backoff deadline: got %d want %d", got, baseAttempts)
	}

	// +1s -> retry fails, backoff doubles to 2s.
	rf.clock.Add(int64(time.Second))
	rf.command(func() {})
	if got := rf.attemptCount("betaone"); got != baseAttempts+1 {
		t.Fatalf("expected retry at +1s: got %d want %d", got, baseAttempts+1)
	}
	// +1s (only half of 2s window) -> suppressed.
	rf.clock.Add(int64(time.Second))
	rf.command(func() {})
	if got := rf.attemptCount("betaone"); got != baseAttempts+1 {
		t.Fatalf("retried early during 2s backoff: got %d want %d", got, baseAttempts+1)
	}
	// +1s (reaches 2s window) -> fails, backoff doubles to cap 4s.
	rf.clock.Add(int64(time.Second))
	rf.command(func() {})
	if got := rf.attemptCount("betaone"); got != baseAttempts+2 {
		t.Fatalf("expected retry at +2s: got %d want %d", got, baseAttempts+2)
	}
	// +4s -> fails, delay remains capped at 4s (not 8s).
	rf.clock.Add(int64(4 * time.Second))
	rf.command(func() {})
	if got := rf.attemptCount("betaone"); got != baseAttempts+3 {
		t.Fatalf("expected retry at +4s: got %d want %d", got, baseAttempts+3)
	}

	// Partial progress: betaone recovers while betatwo still fails -> betaone
	// delivers once and backoff resets back to RetryInitial (1s).
	failOne.Store(false)
	rf.clock.Add(int64(4 * time.Second))
	rf.command(func() {})
	if len(rf.mb.deliveriesFor("betaone")) != 1 || len(rf.mb.deliveriesFor("betatwo")) != 0 {
		t.Fatalf("after partial progress: betaone=%d betatwo=%d", len(rf.mb.deliveriesFor("betaone")), len(rf.mb.deliveriesFor("betatwo")))
	}
	if got := rf.mailbox.PendingRoomLocalCount(); got != 1 {
		t.Fatalf("pending after partial progress = %d, want 1", got)
	}

	// Clear betatwo fault; because backoff reset to 1s, advancing +1s suffices.
	failTwo.Store(false)
	rf.clock.Add(int64(time.Second))
	rf.command(func() {})
	if len(rf.mb.deliveriesFor("betaone")) != 1 || len(rf.mb.deliveriesFor("betatwo")) != 1 {
		t.Fatalf("final deliveries: betaone=%d betatwo=%d", len(rf.mb.deliveriesFor("betaone")), len(rf.mb.deliveriesFor("betatwo")))
	}
	if got := rf.mailbox.PendingRoomLocalCount(); got != 0 {
		t.Fatalf("pending after completion = %d, want 0", got)
	}
	rf.command(func() {
		if !rf.bridge.roomSync.local.retry.next.IsZero() || rf.bridge.roomSync.local.retry.delay != 0 {
			t.Errorf("retry state not reset after drain: %+v", rf.bridge.roomSync.local.retry)
		}
	})
}

func TestRoomRetrySameHostOnlyBindingFenceAndOptionalSeam(t *testing.T) {
	t.Run("same_host_room_without_mesh_mailbox", func(t *testing.T) {
		rf := newRoomRetryFixture(t, true, 15*time.Millisecond, 60*time.Millisecond, true)
		if rf.bridge.Mesh() != nil {
			t.Fatal("expected meshless roomOnlyBridgeMailbox fixture")
		}
		hostA := rf.store.HostIdentity().HostID
		m := RoomManifest{
			ConvID: "room:no-mesh", ManifestRev: 1, UpdatedByDevice: rf.owner.d.SlotID,
			Title: "Same Host Only", FanoutMode: RoomFanoutDaemon, HopBudget: 12,
			Members: []RoomMember{
				{hostA, "alpha", "Alpha", false},
				{hostA, "betatwo", "BetaTwo", false},
			},
		}
		h := rf.seedOwnerRoom(t, m)
		var fails atomic.Int32
		rf.mb.mu.Lock()
		rf.mb.enqueueErr = func(d Delivery) error {
			if d.SessionReplyID == "betatwo" && fails.Add(1) <= 2 {
				return errors.New("temporary outage")
			}
			return nil
		}
		rf.mb.mu.Unlock()
		if err := rf.mailbox.SendReply("alpha", h, "meshless retry"); err != nil {
			t.Fatalf("SendReply failed: %v", err)
		}
		wstestutil.Wait(t, "same-host room retry delivers betatwo", func() (bool, string) {
			return len(rf.mb.deliveriesFor("betatwo")) == 1 && rf.mailbox.PendingRoomLocalCount() == 0,
				fmt.Sprintf("betatwo=%d pending=%d", len(rf.mb.deliveriesFor("betatwo")), rf.mailbox.PendingRoomLocalCount())
		})
	})

	t.Run("account_binding_transition_fences_pending_retry", func(t *testing.T) {
		rf := newRoomRetryFixture(t, false, time.Second, 4*time.Second, false)
		hostA := rf.store.HostIdentity().HostID
		m := RoomManifest{
			ConvID: "room:binding-fence", ManifestRev: 1, UpdatedByDevice: rf.owner.d.SlotID,
			Title: "Binding Fence", FanoutMode: RoomFanoutDaemon, HopBudget: 12,
			Members: []RoomMember{
				{hostA, "alpha", "Alpha", false},
				{hostA, "betatwo", "BetaTwo", false},
			},
		}
		h := rf.seedOwnerRoom(t, m)
		rf.mb.mu.Lock()
		rf.mb.enqueueErr = func(d Delivery) error {
			if d.SessionReplyID == "betatwo" {
				return errors.New("temporary outage")
			}
			return nil
		}
		rf.mb.mu.Unlock()
		if err := rf.mailbox.SendReply("alpha", h, "old account reply"); err != nil {
			t.Fatalf("SendReply failed: %v", err)
		}
		rf.command(func() {})
		if got := rf.mailbox.PendingRoomLocalCount(); got != 1 {
			t.Fatalf("pending before account transition = %d, want 1", got)
		}

		// Simulate leaving account A (bumps binding epoch) before the transient
		// mailbox error recovers; retry maintenance must discard, never deliver.
		if err := rf.store.saveAccount(accountStored{State: "none"}, nil); err != nil {
			t.Fatal(err)
		}
		rf.mb.mu.Lock()
		rf.mb.enqueueErr = nil
		rf.mb.mu.Unlock()
		rf.clock.Add(int64(time.Second))
		rf.command(func() {})
		if got := len(rf.mb.deliveriesFor("betatwo")); got != 0 {
			t.Fatalf("old-account pending delivery leaked after binding transition: %d", got)
		}
		if got := rf.mailbox.PendingRoomLocalCount(); got != 0 {
			t.Fatalf("pending after binding transition = %d, want 0", got)
		}
		rf.command(func() {
			if !rf.bridge.roomSync.local.retry.next.IsZero() {
				t.Errorf("retry state not cleared after binding transition: %+v", rf.bridge.roomSync.local.retry)
			}
		})
	})

	t.Run("legacy_mailbox_without_optional_interface", func(t *testing.T) {
		type minimalMailbox struct{ BridgeMailbox }
		f := newBridgeTestFixture(t, false)
		f.opts.Mailbox = minimalMailbox{f.mailbox}
		f.start()
		f.command(func() {
			if f.bridge.roomSync.local.mailbox != nil {
				t.Error("unexpected local retry seam on minimal BridgeMailbox")
			}
		})
	})
}
