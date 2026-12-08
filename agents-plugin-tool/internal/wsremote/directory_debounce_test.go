package wsremote

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

func addBridgeSession(d *bridgeTestDirectory, entry SessionDirectoryEntry) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.entries = append(d.entries, entry)
}

func removeBridgeSession(d *bridgeTestDirectory, id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.entries[:0]
	for _, entry := range d.entries {
		if entry.SessionReplyID != id {
			out = append(out, entry)
		}
	}
	d.entries = out
}

func setBridgeSessionStatus(d *bridgeTestDirectory, id, status string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.entries {
		if d.entries[i].SessionReplyID == id {
			d.entries[i].Status = status
		}
	}
}

func openBridgeSentEnvelopes(f *bridgeTestFixture, d PairedDevice, key *ecdh.PrivateKey) []map[string]any {
	f.t.Helper()
	envs := f.mock.take()
	out := make([]map[string]any, 0, len(envs))
	for _, env := range envs {
		if env.SlotID != d.SlotID {
			continue
		}
		out = append(out, f.open(d, key, env))
	}
	return out
}

func findDirectoryDeltaLabel(t *testing.T, payloads []map[string]any, sessionID string) (string, bool) {
	t.Helper()
	for _, p := range payloads {
		if p["type"] != "directory_delta" {
			continue
		}
		raw, _ := json.Marshal(p)
		var env DirectoryDeltaEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		for _, entry := range env.Upsert {
			if entry.SessionReplyID == sessionID {
				return entry.SessionLabel, true
			}
		}
	}
	return "", false
}

func setupBridgeDebounceFixture(t *testing.T) (*bridgeTestFixture, PairedDevice, *ecdh.PrivateKey) {
	t.Helper()
	f := newBridgeTestFixture(t, false)
	d, key := f.seed("dev-debounce")
	f.start()
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: d.SlotID})
	// Drain initial online directory_snapshot.
	initial := openBridgeSentEnvelopes(f, d, key)
	if len(initial) != 1 || initial[0]["type"] != "directory_snapshot" {
		t.Fatalf("unexpected initial online envelopes: %+v", initial)
	}
	return f, d, key
}

func TestBridgeDirectoryDebounceBurstAndSlidingWindow(t *testing.T) {
	f, d, key := setupBridgeDebounceFixture(t)

	// Burst: T=0s change -> T=1s change slides deadline to T=4s (no emission at 3.9s).
	f.directory.label("session", "burst-1")
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()
	if got := openBridgeSentEnvelopes(f, d, key); len(got) != 0 {
		t.Fatalf("expected debounced suppression at T=0, got %+v", got)
	}

	f.advance(time.Second)
	f.directory.label("session", "burst-2")
	f.bridge.NotifyTurnState("session", "busy")
	f.syncDirectory()

	f.advance(2900 * time.Millisecond) // T=3.9s total, 2.9s after last update
	f.syncDirectory()
	if got := openBridgeSentEnvelopes(f, d, key); len(got) != 0 {
		t.Fatalf("expected no flush before trailing 3s (T=3.9s), got %+v", got)
	}

	f.advance(100 * time.Millisecond) // T=4.0s (3.0s after T=1.0s)
	f.syncDirectory()
	got := openBridgeSentEnvelopes(f, d, key)
	label, ok := findDirectoryDeltaLabel(t, got, "session")
	if !ok || label != "burst-2" {
		t.Fatalf("expected coalesced directory_delta with label=burst-2, got %+v", got)
	}
	turnCount := 0
	for _, p := range got {
		if p["type"] == "turn_status" && p["status"] == "turn_busy" {
			turnCount++
		}
	}
	if turnCount != 1 {
		t.Fatalf("expected 1 coalesced turn_status envelope, got %d in %+v", turnCount, got)
	}
}

func TestBridgeDirectoryDebounceMaxWaitBound(t *testing.T) {
	f, d, key := setupBridgeDebounceFixture(t)

	// Continuous updates every 1s must flush at the 5s max bound.
	for i := 0; i < 5; i++ {
		f.directory.label("session", fmt.Sprintf("step-%d", i))
		f.bridge.NotifyDirectoryChanged()
		f.syncDirectory()
		if got := openBridgeSentEnvelopes(f, d, key); len(got) != 0 {
			t.Fatalf("unexpected early flush at T=%ds: %+v", i, got)
		}
		if i < 4 {
			f.advance(time.Second)
		}
	}
	// T=4.0s now; advance 900ms to T=4.9s (still before 5s max).
	f.advance(900 * time.Millisecond)
	f.syncDirectory()
	if got := openBridgeSentEnvelopes(f, d, key); len(got) != 0 {
		t.Fatalf("unexpected flush before 5s max at T=4.9s: %+v", got)
	}

	// T=5.0s reaches the 5s max bound from first change even though step-4 was 1s ago.
	f.advance(100 * time.Millisecond)
	f.syncDirectory()
	got := openBridgeSentEnvelopes(f, d, key)
	label, ok := findDirectoryDeltaLabel(t, got, "session")
	if !ok || label != "step-4" {
		t.Fatalf("expected max-bound flush with label=step-4, got %+v", got)
	}
	if f.activeTimerCount() != 0 {
		t.Fatalf("expected 0 active timers after max flush, got %d", f.activeTimerCount())
	}
}

func TestBridgeDirectoryDebounceNoOpAndRevert(t *testing.T) {
	f, d, key := setupBridgeDebounceFixture(t)

	// UpdatedAt-only change is a semantic no-op and must not arm a timer or emit.
	f.directory.mu.Lock()
	for i := range f.directory.entries {
		f.directory.entries[i].UpdatedAt = f.now().Add(time.Minute)
	}
	f.directory.mu.Unlock()
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()
	if f.activeTimerCount() != 0 {
		t.Fatalf("UpdatedAt-only refresh armed %d timers", f.activeTimerCount())
	}
	f.advance(defaultDirectoryDebounceMax)
	f.syncDirectory()
	if got := openBridgeSentEnvelopes(f, d, key); len(got) != 0 {
		t.Fatalf("expected 0 envelopes for UpdatedAt-only no-op, got %+v", got)
	}

	// Identical repeated turn state after a published state is also a no-op.
	f.bridge.NotifyTurnState("session", "idle")
	f.syncDirectory()
	if f.activeTimerCount() != 0 {
		t.Fatalf("expected 0 timers for NotifyTurnState(idle) on already-idle session, got %d", f.activeTimerCount())
	}

	// A -> B -> A (idle -> busy -> idle) within window cancels timer and suppresses turn_status.
	f.bridge.NotifyTurnState("session", "busy")
	f.syncDirectory()
	if f.activeTimerCount() != 1 {
		t.Fatalf("expected 1 active timer after idle->busy, got %d", f.activeTimerCount())
	}
	f.advance(time.Second)
	f.bridge.NotifyTurnState("session", "idle")
	f.syncDirectory()
	if f.activeTimerCount() != 0 {
		t.Fatalf("expected timer canceled after A->B->A turn revert, got %d", f.activeTimerCount())
	}
	f.advance(defaultDirectoryDebounceMax)
	f.syncDirectory()
	if got := openBridgeSentEnvelopes(f, d, key); len(got) != 0 {
		t.Fatalf("expected 0 envelopes after A->B->A turn revert, got %+v", got)
	}

	// Publish busy, then repeat busy (no-op), then revert busy->idle->busy alongside a label change.
	f.bridge.NotifyTurnState("session", "busy")
	f.syncDirectory()
	f.advance(defaultDirectoryDebounceDelay)
	f.syncDirectory()
	_ = openBridgeSentEnvelopes(f, d, key)

	f.bridge.NotifyTurnState("session", "busy")
	f.syncDirectory()
	if f.activeTimerCount() != 0 {
		t.Fatalf("duplicate NotifyTurnState(busy) armed %d timers", f.activeTimerCount())
	}

	f.directory.label("session", "label-with-turn-aba")
	f.bridge.NotifyTurnState("session", "idle")
	f.syncDirectory()
	f.advance(time.Second)
	f.bridge.NotifyTurnState("session", "busy")
	f.syncDirectory()
	f.advance(defaultDirectoryDebounceDelay)
	f.syncDirectory()
	gotTurnABA := openBridgeSentEnvelopes(f, d, key)
	if label, ok := findDirectoryDeltaLabel(t, gotTurnABA, "session"); !ok || label != "label-with-turn-aba" {
		t.Fatalf("expected label-with-turn-aba delta, got %+v", gotTurnABA)
	}
	for _, p := range gotTurnABA {
		if p["type"] == "turn_status" {
			t.Fatalf("expected A->B->A pendingTurns suppression (no turn_status), got %+v", gotTurnABA)
		}
	}

	// Transient label change reverted within the debounce window cancels and emits nothing.
	f.directory.label("session", "transient")
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()
	if f.activeTimerCount() != 1 {
		t.Fatalf("expected 1 active timer before revert, got %d", f.activeTimerCount())
	}
	f.advance(time.Second)
	f.directory.label("session", "label-with-turn-aba")
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()
	if f.activeTimerCount() != 0 {
		t.Fatalf("expected timer canceled after revert, got %d", f.activeTimerCount())
	}
	f.advance(defaultDirectoryDebounceMax)
	f.syncDirectory()
	if got := openBridgeSentEnvelopes(f, d, key); len(got) != 0 {
		t.Fatalf("expected 0 envelopes after revert, got %+v", got)
	}
}

func TestBridgeDirectoryDebounceBypassesShutdownAndDurable(t *testing.T) {
	f, d, key := setupBridgeDebounceFixture(t)

	// 1. NotifyTurnState(..., "stopped") bypasses debounce immediately.
	f.directory.label("session", "before-stop")
	f.bridge.NotifyTurnState("session", "stopped")
	f.syncDirectory()
	got := openBridgeSentEnvelopes(f, d, key)
	if label, ok := findDirectoryDeltaLabel(t, got, "session"); !ok || label != "before-stop" {
		t.Fatalf("expected immediate flush on NotifyTurnState(stopped), got %+v", got)
	}

	// 2. NotifyTurnState stopped -> idle bypasses debounce immediately too.
	f.bridge.NotifyTurnState("session", "idle")
	f.syncDirectory()
	got = openBridgeSentEnvelopes(f, d, key)
	turnIdle := false
	for _, p := range got {
		if p["type"] == "turn_status" && p["status"] == "turn_idle" {
			turnIdle = true
		}
	}
	if !turnIdle {
		t.Fatalf("expected immediate turn_idle flush on stopped->idle transition, got %+v", got)
	}

	// 3. Status transition to "stopped" bypasses debounce immediately.
	setBridgeSessionStatus(f.directory, "session", "stopped")
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()
	got = openBridgeSentEnvelopes(f, d, key)
	if _, ok := findDirectoryDeltaLabel(t, got, "session"); !ok {
		t.Fatalf("expected immediate flush on Status=stopped transition, got %+v", got)
	}

	// 4. SetSessionBinding (lifecycle) bypasses debounce immediately.
	if _, err := f.bridge.SetSessionBinding("free", RemoteBound); err != nil {
		t.Fatal(err)
	}
	f.syncDirectory()
	got = openBridgeSentEnvelopes(f, d, key)
	if _, ok := findDirectoryDeltaLabel(t, got, "free"); !ok {
		t.Fatalf("expected immediate flush on SetSessionBinding, got %+v", got)
	}

	// 5. Session added and removed bypass debounce immediately.
	addBridgeSession(f.directory, SessionDirectoryEntry{
		SessionReplyID: "addedsession", SessionLabel: "added", BindingMode: RemoteBound, DeliveryMode: AutoWake, Status: "active",
	})
	if err := f.mailbox.SetBinding("addedsession", RemoteBound); err != nil {
		t.Fatal(err)
	}
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()
	got = openBridgeSentEnvelopes(f, d, key)
	if label, ok := findDirectoryDeltaLabel(t, got, "addedsession"); !ok || label != "added" {
		t.Fatalf("expected immediate flush on added session, got %+v", got)
	}

	removeBridgeSession(f.directory, "addedsession")
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()
	got = openBridgeSentEnvelopes(f, d, key)
	removed := false
	for _, p := range got {
		if p["type"] == "directory_delta" {
			raw, _ := json.Marshal(p)
			var env DirectoryDeltaEnvelope
			_ = json.Unmarshal(raw, &env)
			for _, id := range env.Remove {
				if id == "addedsession" {
					removed = true
				}
			}
		}
	}
	if !removed {
		t.Fatalf("expected immediate flush on removed session, got %+v", got)
	}

	// 5. Attachment capability transition bypasses debounce immediately.
	f.bridge.setAttachmentCapable(true)
	f.syncDirectory()
	got = openBridgeSentEnvelopes(f, d, key)
	capSent := false
	for _, p := range got {
		if p["type"] == "directory_delta" {
			if _, ok := p["attachments"]; ok {
				capSent = true
			}
		}
	}
	if !capSent {
		t.Fatalf("expected immediate flush on capability transition, got %+v", got)
	}

	// 6. Durable replies and InitialLocalSnapshot and offline/online snapshots are unaffected during an active debounce.
	f.directory.label("free", "while-debouncing")
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()
	if f.activeTimerCount() != 1 {
		t.Fatalf("expected pending debounce timer before durable/snapshot checks, got %d", f.activeTimerCount())
	}

	snapRaw, err := f.bridge.InitialLocalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(snapRaw), "while-debouncing") {
		t.Fatalf("expected InitialLocalSnapshot to stay synchronous/fresh, got %s", snapRaw)
	}

	f.inbound(d, key, 1, "durable-in", bridgeTestMessage("durable-in", "conv-1", "free"))
	delivery := transportValue(t, f.deliveries)
	if err := f.mailbox.SendReply("free", delivery.Handle, "immediate reply"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "durable reply sent without advancing debounce clock", func() (bool, string) {
		for _, p := range openBridgeSentEnvelopes(f, d, key) {
			if p["type"] == "reply" && p["text"] == "immediate reply" {
				return true, ""
			}
		}
		return false, "waiting for immediate durable reply"
	})

	// Online reconnect snapshot is immediate; offline presence is immediate.
	f.event(TransportEvent{Kind: TransportEventDeviceOffline, SlotID: d.SlotID})
	if f.bridge.isOnline(d.SlotID) {
		t.Fatal("expected immediate offline transition")
	}
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: d.SlotID})
	got = openBridgeSentEnvelopes(f, d, key)
	if len(got) == 0 || got[0]["type"] != "directory_snapshot" {
		t.Fatalf("expected immediate reconnect directory_snapshot, got %+v", got)
	}

	// 7. Close flushes pending debounced directory state cleanly without waiting 3s or leaking timers.
	f.directory.label("free", "flush-on-close")
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()
	if err := f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	got = openBridgeSentEnvelopes(f, d, key)
	if label, ok := findDirectoryDeltaLabel(t, got, "free"); !ok || label != "flush-on-close" {
		t.Fatalf("expected pending debounced delta flushed on Close, got %+v", got)
	}
	if f.activeTimerCount() != 0 {
		t.Fatalf("expected Close to cancel pending debounce timers, got %d", f.activeTimerCount())
	}
}

func captureMeshRefreshFrames(t *testing.T, f *meshEngineFixture, fn func(e *MeshEngine) error) []meshFrame {
	t.Helper()
	frames := make(chan []meshFrame, 1)
	server := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
		var got []meshFrame
		for {
			var raw string
			if websocket.Message.Receive(ws, &raw) != nil {
				break
			}
			var frame meshFrame
			if err := json.Unmarshal([]byte(raw), &frame); err != nil {
				break
			}
			got = append(got, frame)
		}
		frames <- got
	}))
	defer server.Close()
	socket, err := websocket.Dial("ws"+strings.TrimPrefix(server.URL, "http"), "", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = f.bridge.Mesh().call(context.Background(), func(context.Context) error {
		e := f.bridge.Mesh()
		if !e.flushed || e.ws == nil {
			return fmt.Errorf("mesh not flushed")
		}
		original := e.ws
		e.ws = socket
		defer func() { e.ws = original }()
		return fn(e)
	})
	_ = socket.Close()
	got := <-frames
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestMeshEngineDirectoryDebounceBurstMaxNoOpBypass(t *testing.T) {
	_, b := newMeshEnginePair(t)

	// Burst coalescing: rapid updates coalesce until trailing 15s.
	got := captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		b.directory.label("session", "mesh-burst-1")
		b.bridge.NotifyDirectoryChanged()
		if err := e.refresh(); err != nil {
			return err
		}
		b.advance(time.Second)
		if err := e.refresh(); err != nil {
			return err
		}
		b.directory.label("session", "mesh-burst-2")
		b.bridge.NotifyDirectoryChanged()
		if err := e.refresh(); err != nil {
			return err
		}
		b.advance(14900 * time.Millisecond)
		return e.refresh()
	})
	if len(got) != 0 {
		t.Fatalf("expected 0 mesh frames before trailing 15s, got %d: %+v", len(got), got)
	}
	got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		b.advance(100 * time.Millisecond)
		return e.refresh()
	})
	if len(got) != 1 || got[0].Type != "send" {
		t.Fatalf("expected 1 coalesced mesh delta frame at trailing 15s, got %d: %+v", len(got), got)
	}

	// Max-wait bound: continuous 6s changes still emit at 30s.
	got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		for i := 0; i < 5; i++ {
			b.directory.label("session", fmt.Sprintf("mesh-max-%d", i))
			b.bridge.NotifyDirectoryChanged()
			if err := e.refresh(); err != nil {
				return err
			}
			if i < 4 {
				b.advance(6 * time.Second)
			}
		}
		b.advance(5900 * time.Millisecond)
		return e.refresh()
	})
	if len(got) != 0 {
		t.Fatalf("expected 0 mesh frames before 30s max (29.9s), got %d", len(got))
	}
	got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		b.advance(100 * time.Millisecond)
		return e.refresh()
	})
	if len(got) != 1 || got[0].Type != "send" {
		t.Fatalf("expected 1 mesh frame at 30s max bound, got %d: %+v", len(got), got)
	}

	// No-op (UpdatedAt) and transient revert within window emit 0 frames.
	got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		b.directory.label("session", "mesh-revert-temp")
		b.bridge.NotifyDirectoryChanged()
		if err := e.refresh(); err != nil {
			return err
		}
		b.advance(time.Second)
		b.directory.label("session", "mesh-max-4")
		b.bridge.NotifyDirectoryChanged()
		if err := e.refresh(); err != nil {
			return err
		}
		b.advance(defaultMeshDirectoryDebounceMax)
		return e.refresh()
	})
	if len(got) != 0 {
		t.Fatalf("expected 0 mesh frames after revert, got %d: %+v", len(got), got)
	}

	// Bypasses: stopped, SetSessionBinding, SetEnabled snapshot, and Close.
	got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		b.directory.label("session", "mesh-stop-label")
		b.bridge.NotifyTurnState("session", "stopped")
		_ = b.bridge.directoryImmediate.Swap(false)
		return e.refresh()
	})
	if len(got) != 1 || got[0].Type != "send" {
		t.Fatalf("expected immediate mesh frame on stopped transition, got %d: %+v", len(got), got)
	}

	got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		if _, err := b.bridge.SetSessionBinding("free", RemoteBound); err != nil {
			return err
		}
		return e.refresh()
	})
	if len(got) != 1 || got[0].Type != "send" {
		t.Fatalf("expected immediate mesh frame on SetSessionBinding, got %d: %+v", len(got), got)
	}

	got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		return e.sendSnapshots()
	})
	if len(got) != 2 {
		t.Fatalf("expected immediate host_capabilities + directory_snapshot frames, got %d", len(got))
	}
}

func TestMeshEngineLiveDebounceTimerDelivery(t *testing.T) {
	a, b := newMeshEnginePair(t)
	h := meshEngineAddress(t, a, b)

	// Arm debounce via live Bridge -> MeshEngine wakeup loop without direct e.call refresh.
	b.directory.label("session", "live-debounced-1")
	b.bridge.NotifyDirectoryChanged()
	b.syncDirectory()
	for _, p := range a.mailbox.MeshPeers("session") {
		if p.Address == h && p.SessionLabel == "live-debounced-1" {
			t.Fatal("peer received debounced label before 15s elapsed")
		}
	}

	b.advance(defaultMeshDirectoryDebounceDelay)
	// No syncDirectory() here: prove MeshEngine.run wakes directly on <-e.dirTimerWake.
	wstestutil.Wait(t, "peer receives coalesced mesh directory delta", func() (bool, string) {
		for _, p := range a.mailbox.MeshPeers("session") {
			if p.Address == h && p.SessionLabel == "live-debounced-1" {
				return true, ""
			}
		}
		return false, "waiting for debounced mesh label"
	})

	// Shutdown flushes pending debounced mesh delta without waiting 15s.
	b.directory.label("session", "live-flush-on-close")
	b.bridge.NotifyDirectoryChanged()
	b.syncDirectory()
	if err := b.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	if b.activeTimerCount() != 0 {
		t.Fatalf("expected 0 active timers after mesh bridge Close, got %d", b.activeTimerCount())
	}
	wstestutil.Wait(t, "peer receives mesh delta flushed on shutdown", func() (bool, string) {
		for _, p := range a.mailbox.MeshPeers("session") {
			if p.Address == h && p.SessionLabel == "live-flush-on-close" {
				return true, ""
			}
		}
		return false, "waiting for shutdown-flushed mesh label"
	})
}

func TestBridgeSnapshotFlushesPendingABARevert(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d1, k1 := f.seed("dev-snap-1")
	d2, k2 := f.seed("dev-snap-2")
	f.start()
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: d1.SlotID})
	_ = openBridgeSentEnvelopes(f, d1, k1)

	// Arm A->B debounce, then bring d2 online before debounce fires.
	f.directory.label("session", "temp-B")
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()

	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: d2.SlotID})
	envs := f.mock.take()
	var gotD1, gotD2 []map[string]any
	for _, env := range envs {
		switch env.SlotID {
		case d1.SlotID:
			gotD1 = append(gotD1, f.open(d1, k1, env))
		case d2.SlotID:
			gotD2 = append(gotD2, f.open(d2, k2, env))
		}
	}
	if label, ok := findDirectoryDeltaLabel(t, gotD1, "session"); !ok || label != "temp-B" {
		t.Fatalf("expected existing device d1 flushed temp-B before newcomer snapshot, got %+v", gotD1)
	}
	if len(gotD2) != 1 || gotD2[0]["type"] != "directory_snapshot" {
		t.Fatalf("expected newcomer d2 to receive snapshot(temp-B), got %+v", gotD2)
	}

	// Now revert B->A: d2 must receive the B->A delta and not remain stuck on B.
	f.directory.label("session", "private session")
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()
	f.advance(defaultDirectoryDebounceDelay)
	f.syncDirectory()
	envs = f.mock.take()
	gotD1, gotD2 = nil, nil
	for _, env := range envs {
		switch env.SlotID {
		case d1.SlotID:
			gotD1 = append(gotD1, f.open(d1, k1, env))
		case d2.SlotID:
			gotD2 = append(gotD2, f.open(d2, k2, env))
		}
	}
	if label, ok := findDirectoryDeltaLabel(t, gotD1, "session"); !ok || label != "private session" {
		t.Fatalf("expected d1 B->A revert delta, got %+v", gotD1)
	}
	if label, ok := findDirectoryDeltaLabel(t, gotD2, "session"); !ok || label != "private session" {
		t.Fatalf("expected d2 B->A revert delta (must not stay stuck on B), got %+v", gotD2)
	}
}

func TestMeshEngineNewPeerSnapshotFlushesPendingABARevert(t *testing.T) {
	testMeshNewPeerSnapshotABARevert(t, true)
}

func TestMeshEngineFirstChangeAndAdmissionABARevert(t *testing.T) {
	testMeshNewPeerSnapshotABARevert(t, false)
}

func testMeshNewPeerSnapshotABARevert(t *testing.T, pending bool) {
	t.Helper()
	a, b := newMeshEnginePair(t)
	aHost := a.store.HostIdentity().HostID

	// Exercise both a previously queued delta and first change/admission in
	// the same refresh, before any debounce timer has been armed.
	got := captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		if e.dirDebounce.active {
			return fmt.Errorf("unexpected pending debounce before first change")
		}
		b.directory.label("session", "mesh-snap-B")
		b.bridge.NotifyDirectoryChanged()
		if pending {
			if err := e.refresh(); err != nil {
				return err
			}
		}
		delete(e.peers, aHost)
		return e.refresh()
	})
	if len(got) != 2 {
		t.Fatalf("expected host_capabilities + directory_snapshot for new peer, got %d: %+v", len(got), got)
	}

	// Reverting B->A must emit a delta now that newcomer snapshot anchored at B.
	got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		b.directory.label("session", "private session")
		b.bridge.NotifyDirectoryChanged()
		if err := e.refresh(); err != nil {
			return err
		}
		b.advance(defaultMeshDirectoryDebounceDelay)
		return e.refresh()
	})
	if len(got) != 1 || got[0].Type != "send" {
		t.Fatalf("expected B->A mesh delta after snapshot anchored baseline at B, got %d: %+v", len(got), got)
	}
}

func TestBridgeRealAfterFuncWithoutSyncDirectory(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.opts.Now = time.Now
	f.opts.AfterFunc = nil
	f.opts.DirectoryDebounceDelay = 25 * time.Millisecond
	f.opts.DirectoryDebounceMax = 80 * time.Millisecond
	d, key := f.seed("dev-live-timer")
	f.start()
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: d.SlotID})
	_ = openBridgeSentEnvelopes(f, d, key)

	f.directory.label("session", "live-real-timer")
	f.bridge.NotifyDirectoryChanged()
	wstestutil.Wait(t, "live real AfterFunc flushes directory_delta without syncDirectory", func() (bool, string) {
		for _, p := range openBridgeSentEnvelopes(f, d, key) {
			if label, ok := findDirectoryDeltaLabel(t, []map[string]any{p}, "session"); ok && label == "live-real-timer" {
				return true, ""
			}
		}
		return false, "waiting for live timer directory_delta"
	})
}

func TestBridgeCallExitsOnLocalClose(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.start()
	if err := f.bridge.LocalTransport().Close(); err != nil {
		t.Fatal(err)
	}
	<-f.bridge.done
	if err := f.bridge.call(context.Background(), func() error { return nil }); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed from Bridge.call after local.Close(), got %v", err)
	}
}

type stallingRemoteTransport struct {
	*bridgeTestTransport
	stall atomic.Bool
	sawDL atomic.Bool
}

func (s *stallingRemoteTransport) Send(ctx context.Context, e TransportEnvelope) error {
	if s.stall.Load() {
		if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= time.Second {
			s.sawDL.Store(true)
		}
		<-ctx.Done()
		return ctx.Err()
	}
	return s.bridgeTestTransport.Send(ctx, e)
}

func TestBridgeShutdownFlushUsesBoundedSendDeadline(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	stalling := &stallingRemoteTransport{bridgeTestTransport: f.mock}
	f.opts.RemoteFactory = func(RelayWSTransportOptions) (RemoteTransport, error) { return stalling, nil }
	d, key := f.seed("dev-stall-close")
	f.start()
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: d.SlotID})
	_ = openBridgeSentEnvelopes(f, d, key)

	f.directory.label("session", "pending-stalled-close")
	f.bridge.NotifyDirectoryChanged()
	f.syncDirectory()

	stalling.stall.Store(true)
	if err := f.bridge.Close(); err != nil {
		t.Fatalf("expected bounded Close without error, got %v", err)
	}
	if !stalling.sawDL.Load() {
		t.Fatal("expected shutdown flush Send to carry <=1s bounded context deadline")
	}
}

func TestMeshEngineSimultaneousPeerRemoveAndAddWithPendingDebounce(t *testing.T) {
	a, b := newMeshEnginePair(t)
	ctx := context.Background()
	c := newMeshEngineHost(t, b.server)
	c.server, c.relayStore = b.server, b.relayStore
	if err := c.bridge.Account().Enroll(ctx, b.server.URL, "C"); err != nil {
		t.Fatal(err)
	}
	accountTestApprove(t, a.bridge.Account(), c.bridge.Account(), nil)
	if err := c.bridge.Account().PollActivation(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.bridge.Account().Sync(ctx); err != nil {
		t.Fatal(err)
	}
	aHost := a.store.HostIdentity().HostID
	cHost := c.store.HostIdentity().HostID

	got := captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		b.directory.label("session", "mesh-remove-and-add")
		b.bridge.NotifyDirectoryChanged()
		if err := e.refresh(); err != nil {
			return err
		}
		// Simulate oldPeers = {aHost, revokedHost} transitioning to peers = {aHost, cHost}.
		delete(e.peers, cHost)
		e.peers["revoked-host"] = meshEnginePeer{label: "revoked", key: make([]byte, 32)}
		return e.refresh()
	})

	deltasToA, snapsToC := 0, 0
	for _, f := range got {
		if f.DstHost == "revoked-host" {
			t.Fatalf("unexpected frame targeted to revoked-host: %+v", f)
		}
		if f.DstHost == aHost && f.Type == "send" {
			deltasToA++
		}
		if f.DstHost == cHost && f.Type == "send" {
			snapsToC++
		}
	}
	if deltasToA != 1 || snapsToC != 2 {
		t.Fatalf("expected 1 delta to surviving peer A and 2 snapshot frames to new peer C, got A=%d C=%d (%+v)", deltasToA, snapsToC, got)
	}
}
