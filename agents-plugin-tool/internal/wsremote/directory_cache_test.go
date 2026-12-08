package wsremote

import (
	"context"
	"fmt"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type countingDirectoryProvider struct {
	inner     SessionDirectoryProvider
	listCalls atomic.Int64
	onList    func()
}

func (d *countingDirectoryProvider) ListSessions() []SessionDirectoryEntry {
	d.listCalls.Add(1)
	if d.onList != nil {
		d.onList()
	}
	return d.inner.ListSessions()
}

func (d *countingDirectoryProvider) GetSession(id string) (SessionDirectoryEntry, bool) {
	return d.inner.GetSession(id)
}

type countingBridgeMailbox struct {
	*Store
	bindingCalls atomic.Int64
}

func (m *countingBridgeMailbox) ListBindings() ([]BindingRecord, error) {
	m.bindingCalls.Add(1)
	return m.Store.ListBindings()
}

func TestBridgeDirectoryCacheSharedAndImmutable(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	dir := &countingDirectoryProvider{inner: f.directory}
	mb := &countingBridgeMailbox{Store: f.mailbox}
	f.opts.Directory = dir
	f.opts.Mailbox = mb
	f.start()

	dev, _ := f.seed("cache-dev")
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: dev.SlotID})
	_ = f.mock.take()

	baseList := dir.listCalls.Load()
	baseBind := mb.bindingCalls.Load()
	if baseList == 0 || baseBind == 0 {
		t.Fatalf("expected initial directory build on Start, got list=%d bind=%d", baseList, baseBind)
	}

	for i := 0; i < 25; i++ {
		got := f.bridge.ListSessions()
		if len(got) == 0 {
			t.Fatal("expected non-empty directory")
		}
		got[0].SessionLabel = "caller-mutated"
		_ = append(got, SessionDirectoryEntry{SessionReplyID: "injected"})
		if _, err := f.bridge.InitialLocalSnapshot(); err != nil {
			t.Fatal(err)
		}
		f.command(func() { f.bridge.publishDirectory() })
		f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: dev.SlotID})
		_ = f.mock.take()
	}

	if dir.listCalls.Load() != baseList || mb.bindingCalls.Load() != baseBind {
		t.Fatalf("cached reads touched providers: list=%d->%d bind=%d->%d",
			baseList, dir.listCalls.Load(), baseBind, mb.bindingCalls.Load())
	}
	for _, entry := range f.bridge.ListSessions() {
		if entry.SessionReplyID == "injected" || entry.SessionLabel == "caller-mutated" {
			t.Fatalf("caller mutation leaked into cached directory: %+v", entry)
		}
	}

	revBefore := f.bridge.directoryRevision()
	if err := f.bridge.call(context.Background(), func() error {
		f.directory.label("session", "coalesced-label")
		for i := 0; i < 10; i++ {
			f.bridge.NotifyDirectoryChanged()
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if gotRev := f.bridge.directoryRevision(); gotRev != revBefore+10 {
		t.Fatalf("directory revision=%d want=%d", gotRev, revBefore+10)
	}
	wstestutil.Wait(t, "coalesced directory publish", func() (bool, string) {
		f.mock.mu.Lock()
		sent := len(f.mock.sent)
		f.mock.mu.Unlock()
		return sent >= 1 && len(f.bridge.directoryWake) == 0, fmt.Sprintf("sent=%d", sent)
	})
	f.command(func() {})

	if dir.listCalls.Load() != baseList+1 || mb.bindingCalls.Load() != baseBind+1 {
		t.Fatalf("burst notifications did not coalesce to one rebuild: list=%d->%d bind=%d->%d",
			baseList, dir.listCalls.Load(), baseBind, mb.bindingCalls.Load())
	}
	foundUpdated := false
	for _, entry := range f.bridge.ListSessions() {
		if entry.SessionReplyID == "session" && entry.SessionLabel == "coalesced-label" {
			foundUpdated = true
		}
	}
	if !foundUpdated {
		t.Fatal("updated label missing after coalesced notification")
	}
	if got := f.mock.take(); len(got) != 1 {
		t.Fatalf("expected 1 coalesced remote delta frame, got %d", len(got))
	}
}

func TestBridgeNotifySessionStateAndTurnSuppression(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	dir := &countingDirectoryProvider{inner: f.directory}
	mb := &countingBridgeMailbox{Store: f.mailbox}
	f.opts.Directory = dir
	f.opts.Mailbox = mb
	f.start()

	dev, key := f.seed("turn-dev")
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: dev.SlotID})
	_ = f.mock.take()

	waitSent := func(want int) {
		t.Helper()
		wstestutil.Wait(t, fmt.Sprintf("bridge sent %d frames", want), func() (bool, string) {
			f.mock.mu.Lock()
			got := len(f.mock.sent)
			f.mock.mu.Unlock()
			return got >= want && len(f.bridge.directoryWake) == 0, fmt.Sprintf("sent=%d", got)
		})
		f.command(func() {})
	}

	rev := f.bridge.directoryRevision()
	baseList := dir.listCalls.Load()
	f.bridge.NotifyTurnState("session", "busy")
	if got := f.bridge.directoryRevision(); got != rev+1 {
		t.Fatalf("busy transition rev=%d want=%d", got, rev+1)
	}
	waitSent(2)
	if dir.listCalls.Load() != baseList+1 {
		t.Fatalf("busy transition listCalls=%d want=%d", dir.listCalls.Load(), baseList+1)
	}
	if got := f.mock.take(); len(got) != 2 {
		t.Fatalf("busy transition sent %d frames, want delta+turn_status", len(got))
	}

	rev = f.bridge.directoryRevision()
	baseList = dir.listCalls.Load()
	baseBind := mb.bindingCalls.Load()
	for i := 0; i < 20; i++ {
		f.bridge.NotifyTurnState("session", "busy")
		f.bridge.NotifyTurnState("session", "invalid")
	}
	if f.bridge.directoryRevision() != rev {
		t.Fatalf("unchanged/invalid NotifyTurnState incremented rev: %d -> %d", rev, f.bridge.directoryRevision())
	}
	if len(f.bridge.directoryWake) != 0 {
		t.Fatal("unchanged NotifyTurnState queued directoryWake")
	}
	f.command(func() {})
	if dir.listCalls.Load() != baseList || mb.bindingCalls.Load() != baseBind || len(f.mock.take()) != 0 {
		t.Fatalf("unchanged NotifyTurnState triggered rebuild or frames: list=%d bind=%d", dir.listCalls.Load(), mb.bindingCalls.Load())
	}

	// Unchanged turn with directoryChanged=true emits directory delta once without spurious turn_status.
	if err := f.bridge.call(context.Background(), func() error {
		f.directory.label("session", "task-count-changed")
		f.bridge.NotifySessionState("session", "busy", true)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.bridge.directoryRevision(); got != rev+1 {
		t.Fatalf("directoryChanged rev=%d want=%d", got, rev+1)
	}
	waitSent(1)
	frames := f.mock.take()
	if len(frames) != 1 {
		t.Fatalf("directory-only NotifySessionState sent %d frames, want 1 delta", len(frames))
	}
	if p := f.open(dev, key, frames[0]); p["type"] != "directory_delta" {
		t.Fatalf("unexpected frame type %v", p["type"])
	}

	// Combined turn change + directory change increments revision once and emits both.
	rev = f.bridge.directoryRevision()
	if err := f.bridge.call(context.Background(), func() error {
		f.directory.label("session", "both-changed")
		f.bridge.NotifySessionState("session", "idle", true)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.bridge.directoryRevision(); got != rev+1 {
		t.Fatalf("combined NotifySessionState rev=%d want=%d", got, rev+1)
	}
	waitSent(2)
	frames = f.mock.take()
	if len(frames) != 2 {
		t.Fatalf("combined NotifySessionState sent %d frames, want delta+turn_status", len(frames))
	}

	rev = f.bridge.directoryRevision()
	f.bridge.NotifySessionState("session", "idle", false)
	if f.bridge.directoryRevision() != rev || len(f.bridge.directoryWake) != 0 {
		t.Fatal("unchanged NotifySessionState(false) notified")
	}
}

func TestMeshEngineRefreshSkipsProjectionAndDiffWhenDirectoryUnchanged(t *testing.T) {
	data := wsremoterelay.NewMemoryStore()
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{Store: data, AccountBootstrapToken: "bootstrap-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	server := httptest.NewServer(relay)
	t.Cleanup(server.Close)

	newCountingHost := func() (*meshEngineFixture, *countingDirectoryProvider, *countingBridgeMailbox) {
		f := newBridgeTestFixture(t, false)
		dir := &countingDirectoryProvider{inner: f.directory}
		mb := &countingBridgeMailbox{Store: f.mailbox}
		n := &meshEngineNotices{}
		f.opts.Directory = dir
		f.opts.Mailbox = mb
		f.opts.HTTPClient = server.Client()
		f.opts.RemoteFactory = nil
		f.opts.MeshNotice = n.post
		f.opts.MeshNotices = n
		f.opts.RetryInitial = 20 * time.Millisecond
		f.opts.RetryMax = 20 * time.Millisecond
		f.opts.CFDeploy.Now = f.now
		f.opts.CFDeploy.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
		if err := f.store.SetServeConfig(ServeConfig{TransportKind: TransportLocalOnly, HostID: f.store.HostIdentity().HostID}); err != nil {
			t.Fatal(err)
		}
		f.bridge, err = NewBridge(f.opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.bridge.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		return &meshEngineFixture{f, n}, dir, mb
	}

	a, dirA, mbA := newCountingHost()
	b, _, _ := newCountingHost()
	a.server, a.relayStore = server, data
	b.server, b.relayStore = server, data

	ctx := context.Background()
	if err := a.bridge.Account().Bootstrap(ctx, server.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	if err := b.bridge.Account().Enroll(ctx, server.URL, "B"); err != nil {
		t.Fatal(err)
	}
	approver := true
	accountTestApprove(t, a.bridge.Account(), b.bridge.Account(), &approver)
	if err := b.bridge.Account().PollActivation(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.bridge.Account().Sync(ctx); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*meshEngineFixture{a, b} {
		wstestutil.Wait(t, "mesh engine membership", func() (bool, string) {
			s := f.bridge.Mesh().Status()
			return s.Available && s.ConnectionState == ConnConnected, fmt.Sprintf("%+v", s)
		})
		if _, err := f.bridge.Mesh().SetEnabled(true); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []*meshEngineFixture{a, b} {
		wstestutil.Wait(t, "mesh peer directory", func() (bool, string) {
			peers := f.mailbox.MeshPeers("session")
			return len(peers) > 0, fmt.Sprint(peers)
		})
	}

	e := a.bridge.Mesh()
	var dirBefore, bindBefore int64
	var sessionsPtrBefore, dirSliceBefore uintptr
	if err := e.call(ctx, func(context.Context) error {
		dirBefore = dirA.listCalls.Load()
		bindBefore = mbA.bindingCalls.Load()
		sessionsPtrBefore = reflect.ValueOf(e.sessions).Pointer()
		dirSliceBefore = reflect.ValueOf(e.directory).Pointer()
		for i := 0; i < 50; i++ {
			if err := e.refresh(); err != nil {
				return err
			}
		}
		if dirA.listCalls.Load() != dirBefore || mbA.bindingCalls.Load() != bindBefore {
			return fmt.Errorf("unchanged refresh rebuilt directory: list=%d->%d bind=%d->%d",
				dirBefore, dirA.listCalls.Load(), bindBefore, mbA.bindingCalls.Load())
		}
		if got := reflect.ValueOf(e.sessions).Pointer(); got != sessionsPtrBefore {
			return fmt.Errorf("unchanged refresh rebuilt sessions map: %x -> %x", sessionsPtrBefore, got)
		}
		if got := reflect.ValueOf(e.directory).Pointer(); got != dirSliceBefore {
			return fmt.Errorf("unchanged refresh rebuilt directory slice: %x -> %x", dirSliceBefore, got)
		}
		// sendSnapshot and roster head propagation reuse cached directory without provider rebuilds.
		if err := e.sendSnapshot(b.store.HostIdentity().HostID); err != nil {
			return err
		}
		e.head = account.Head{}
		if err := e.refresh(); err != nil {
			return err
		}
		if e.head != e.roster.Head() {
			return fmt.Errorf("unchanged refresh skipped roster head update: got=%+v want=%+v", e.head, e.roster.Head())
		}
		if dirA.listCalls.Load() != dirBefore || mbA.bindingCalls.Load() != bindBefore {
			return fmt.Errorf("snapshot/roster work rebuilt directory: list=%d->%d bind=%d->%d",
				dirBefore, dirA.listCalls.Load(), bindBefore, mbA.bindingCalls.Load())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Reconnect preserves peer recovery while skipping provider directory rebuilds.
	if err := e.call(ctx, func(context.Context) error {
		e.failed()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.clock.Add(int64(time.Second))
	signalBridge(e.wake)
	wstestutil.Wait(t, "mesh reconnect after disconnect", func() (bool, string) {
		var flushed bool
		if err := e.call(ctx, func(context.Context) error {
			flushed = e.flushed && e.state == ConnConnected
			return nil
		}); err != nil {
			return false, err.Error()
		}
		return flushed, "waiting for flushed reconnect"
	})
	if dirA.listCalls.Load() != dirBefore || mbA.bindingCalls.Load() != bindBefore {
		t.Fatalf("reconnect rebuilt unchanged directory: list=%d->%d bind=%d->%d",
			dirBefore, dirA.listCalls.Load(), bindBefore, mbA.bindingCalls.Load())
	}

	// Explicit directory notification rebuilds shared cache once and propagates delta to peer.
	a.directory.label("session", "mesh-updated")
	a.bridge.NotifyDirectoryChanged()
	wantHandle := meshHandle("session", a.store.HostIdentity().HostID, "session")
	wstestutil.Wait(t, "peer receives mesh directory delta", func() (bool, string) {
		for _, p := range b.mailbox.MeshPeers("session") {
			if p.Address == wantHandle && p.SessionLabel == "mesh-updated" {
				return true, ""
			}
		}
		return false, fmt.Sprint(b.mailbox.MeshPeers("session"))
	})
	if dirA.listCalls.Load() != dirBefore+1 || mbA.bindingCalls.Load() != bindBefore+1 {
		t.Fatalf("single directory change rebuilt %d/%d times, want 1",
			dirA.listCalls.Load()-dirBefore, mbA.bindingCalls.Load()-bindBefore)
	}
}

func TestBridgeDirectoryCacheRetriesInvalidationDuringBuild(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	dir := &countingDirectoryProvider{inner: f.directory}
	f.opts.Directory = dir
	f.start()

	var injected atomic.Bool
	dir.onList = func() {
		if injected.CompareAndSwap(false, true) {
			f.directory.label("session", "mid-build-label")
			f.bridge.NotifyDirectoryChanged()
		}
	}

	baseList := dir.listCalls.Load()
	f.bridge.NotifyDirectoryChanged()
	got := f.bridge.ListSessions()
	if dir.listCalls.Load() != baseList+2 {
		t.Fatalf("mid-build invalidation did not retry build: listCalls=%d->%d", baseList, dir.listCalls.Load())
	}
	found := false
	for _, entry := range got {
		if entry.SessionReplyID == "session" && entry.SessionLabel == "mid-build-label" {
			found = true
		}
	}
	if !found {
		t.Fatalf("stale pre-invalidation snapshot returned: %+v", got)
	}
	again := f.bridge.ListSessions()
	if dir.listCalls.Load() != baseList+2 {
		t.Fatalf("post-retry read rebuilt cache unexpectedly: %d -> %d", baseList+2, dir.listCalls.Load())
	}
	foundAgain := false
	for _, entry := range again {
		if entry.SessionReplyID == "session" && entry.SessionLabel == "mid-build-label" {
			foundAgain = true
		}
	}
	if !foundAgain {
		t.Fatalf("cached snapshot after retry was stale: %+v", again)
	}
}

func TestBridgePublishDirectoryDoesNotDropConcurrentPendingTurn(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	dir := &countingDirectoryProvider{inner: f.directory}
	f.opts.Directory = dir
	f.start()

	dev, key := f.seed("race-dev")
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: dev.SlotID})
	_ = f.mock.take()

	if err := f.mailbox.SetBinding("second", RemoteBound); err != nil {
		t.Fatal(err)
	}
	var fired atomic.Bool
	dir.onList = func() {
		if fired.CompareAndSwap(false, true) {
			f.directory.mu.Lock()
			f.directory.entries = append(f.directory.entries, SessionDirectoryEntry{
				SessionReplyID: "second", SessionLabel: "Second", DeliveryMode: AutoWake, Status: "active",
			})
			f.directory.mu.Unlock()
			f.bridge.NotifySessionState("second", "busy", true)
		}
	}

	f.command(func() {
		f.bridge.NotifyDirectoryChanged()
		f.bridge.publishDirectory()
		// The injected turn arrived after the first pass drained pendingTurns.
		// Flush its retained wake explicitly at the same actor boundary.
		f.bridge.publishDirectory()
	})

	hasTurn := false
	for _, env := range f.mock.take() {
		if env.Kind != TransportSendEnvelope {
			continue
		}
		p := f.open(dev, key, env)
		if p["type"] == "turn_status" && p["session_reply_id"] == "second" && p["status"] == "turn_busy" {
			hasTurn = true
		}
	}
	if !hasTurn {
		t.Fatal("concurrent NotifySessionState during publishDirectory dropped turn_status")
	}
}
