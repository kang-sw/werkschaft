package holderhub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func launchShardWorker(t *testing.T, h *Hub, key wsholder.ShardKey) string {
	t.Helper()
	id, err := h.launchStandaloneShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// FileOperation omits the path. Observe the unrelated service too, so a
// targeted probe of the lost record is distinguishable from sibling traffic.
func observeShardIsolation(t *testing.T, h *Hub, root string, ops *shardOpCounter) func() {
	t.Helper()
	key := wsholder.ShardKey{Harness: "agy", Slot: "sibling", CredGen: 1}
	var gate drainGateWrap
	seedInProcessShard(t, h, root, key, strings.Repeat("b", 32), 8300, gate.configure)
	t.Cleanup(func() {
		result, release := h.StopAllFenced()
		release()
		if len(result.Remaining) != 0 {
			t.Errorf("shard fixture cleanup: %v", result.Remaining)
		}
	})
	spawn(t, h, launchShardWorker(t, h, key))
	before, requests := ops.snapshot(), gate.requests.Load()
	if requests == 0 {
		t.Fatal("sibling received no fixture traffic")
	}
	return func() {
		t.Helper()
		delta := shardOpDelta(before, ops.snapshot())
		reads := delta[core.FileOperation{Category: "state", Operation: "read_dir"}]
		if touches := gate.requests.Load() - requests; reads != 0 || touches != 0 {
			t.Fatalf("directory reads=%d sibling requests=%d, want zero (file operations=%v)", reads, touches, delta)
		}
	}
}

func TestShardReconnectTargetsLiveEndpoint(t *testing.T) {
	t.Setenv(shardFixtureModeEnv, "native")
	root := wstestutil.CanonicalTempDir(t)
	ops := newShardOpCounter()
	h := newObservedShardHub(t, root, func(o *core.EnsureOptions) { o.Observe = ops.observe })
	var dials atomic.Int32
	h.dialRole = func(ctx context.Context, ep core.Endpoint) (*core.Client, error) {
		dials.Add(1)
		return core.Dial(ctx, ep)
	}
	sink := newShardRecorderSink()
	h.AddSink(sink)
	id := launchShardWorker(t, h, wsholder.ShardKey{Harness: "agy", Slot: "reconnect", CredGen: 1})
	if _, err := h.Spawn(id, shardPipeSpawnSpec(t, root)); err != nil {
		t.Fatal(err)
	}
	sink.waitOutput(t, h, id, "pipe-ready:")
	checkIsolation := observeShardIsolation(t, h, root, ops)
	before := sink.liveChild(t, h, id, "before disconnect")
	if before.client == nil {
		t.Fatalf("missing client before disconnect: child=%s %s", id, before.state)
	}
	before.client.Close()
	wstestutil.Wait(t, "live shard reattached to replacement client "+id, func() (bool, string) {
		now := sink.liveChild(t, h, id, "reconnect")
		if now.entry != before.entry {
			t.Fatalf("reconnect replaced entry: child=%s original=%p %s", id, before.entry, now.state)
		}
		return now.client != before.client && now.reattached,
			fmt.Sprintf("dials=%d lost=%p %s output=%q", dials.Load(), before.client, now.state, now.output)
	})
	if err := h.Input(id, []byte("after-redial\n"), false); err != nil {
		t.Fatal(err)
	}
	sink.waitOutput(t, h, id, "pipe-reply:after-redial")
	if got := dials.Load(); got != 1 {
		t.Fatalf("targeted dials=%d, want 1", got)
	}
	checkIsolation()
}

// Start a child outside the hub's pool and detach before discovery.
func detachedShardWorker(t *testing.T, root string, s *inProcessShard) string {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	c, err := core.Dial(ctx, s.svc.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	raw, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Spawn(ctx, core.SpawnSpec{
		ChildID: raw, Kind: "worker", Session: []byte(`{"kind":"worker"}`),
		Argv: []string{"fixture"}, Cwd: root, Env: []string{}, Mode: "pipe",
	}); err != nil {
		t.Fatal(err)
	}
	return mappedKind("shard", raw)
}

func scanForeignShard(t *testing.T, root string, h *Hub, gate *drainGateWrap, configure ...func(*core.Options)) (*inProcessShard, string) {
	t.Helper()
	options := append([]func(*core.Options){gate.configure}, configure...)
	s := startInProcessShard(t, root, strings.Repeat("c", 32), 8400, options...)
	id := detachedShardWorker(t, root, s)
	h.Scan()
	// Finish the initial passive inventory under scanMu before sampling RPCs.
	h.retireOtherHashes()
	h.mu.Lock()
	e := h.entries[id]
	attached := e != nil && e.attachedClient != nil && e.status.State == "running"
	h.mu.Unlock()
	lists := gate.lists.Load()
	if !attached || s.svc.State() != "draining" || gate.drains.Load() != 1 || lists < 1 || lists > 2 {
		t.Fatalf("foreign startup attached=%v state=%s Drain=%d List=%d, want live attachment, one Drain and at most one List beyond census",
			attached, s.svc.State(), gate.drains.Load(), lists)
	}
	return s, id
}

func TestShardForeignSurvivesUnrelatedAdmissions(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { return nil })
	var gate drainGateWrap
	foreign, child := scanForeignShard(t, root, h, &gate)
	baseline := gate.lists.Load()
	key := wsholder.ShardKey{Harness: "agy", Slot: "other", CredGen: 1}
	other := seedInProcessShard(t, h, root, key, strings.Repeat("d", 32), 8500)
	check := func() {
		t.Helper()
		// Exercise a complete pass even when the worker coalesces admission wakes.
		h.retireOtherHashes()
		if gate.lists.Load() != baseline || gate.drains.Load() != 1 || foreign.svc.State() != "draining" {
			t.Fatalf("unrelated activity touched foreign shard: List=%d (before=%d) Drain=%d state=%s", gate.lists.Load(), baseline, gate.drains.Load(), foreign.svc.State())
		}
	}
	for range 4 {
		id := launchShardWorker(t, h, key)
		check()
		spawn(t, h, id)
		check()
		other.starter.finishAll()
		waitShardEntryRetired(t, h, id)
		check()
	}
	foreign.starter.finishAll()
	waitShardEntryRetired(t, h, child)
	waitShardGenerationRetired(t, h, foreign.record.ID)
}

// The service sends one encoded frame per write. Save the unacknowledged
// inventory and return to its writer so the subsequent Ack reply can pass.
type staleShardListConn struct {
	net.Conn
	held chan<- func() error
}

func (c *staleShardListConn) Write(b []byte) (int, error) {
	var reply struct {
		Result core.Inventory `json:"result"`
	}
	if c.held != nil && json.Unmarshal(b, &reply) == nil && len(reply.Result.Children) == 1 {
		if child := reply.Result.Children[0]; child.State == "exited" && !child.Acked {
			frame := bytes.Clone(b)
			c.held <- func() error {
				_, err := io.Copy(c.Conn, bytes.NewReader(frame))
				return err
			}
			c.held = nil
			return len(b), nil
		}
	}
	return c.Conn.Write(b)
}

func TestShardForeignAckDuringStaleList(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	persist := make(chan struct{})
	release := sync.OnceFunc(func() { close(persist) })
	defer release()
	var persisted atomic.Int32
	h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error {
		<-persist
		persisted.Add(1)
		return nil
	})
	held := make(chan func() error, 1)
	cleanup := make(chan struct{})
	finish := sync.OnceFunc(func() { close(cleanup) })
	defer finish()
	var gate drainGateWrap
	s, id := scanForeignShard(t, root, h, &gate, func(o *core.Options) {
		wrap, unlink := o.Hooks.WrapConn, o.Hooks.Cleanup
		o.Hooks.WrapConn = func(c net.Conn) net.Conn {
			return &staleShardListConn{Conn: wrap(c), held: held}
		}
		// The last exit normally unlinks the record and closes the socket.
		// Keep both alive until the hub itself requests shutdown.
		o.Hooks.Cleanup = func(ctx context.Context, ep core.Endpoint) error {
			<-cleanup
			return unlink(ctx, ep)
		}
	})
	s.starter.finishAll()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var send func() error
	select {
	case send = <-held:
	case <-ctx.Done():
		t.Fatalf("no unacknowledged inventory after exit: List=%d", gate.lists.Load())
	}
	release()
	waitShardEntryRetired(t, h, id)
	if persisted.Load() != 1 || gate.acks.Load() != 1 {
		t.Fatalf("while List held: persistence=%d Ack=%d, want one each", persisted.Load(), gate.acks.Load())
	}
	before := gate.lists.Load()
	if err := send(); err != nil {
		t.Fatal(err)
	}
	// No explicit pass, new admission, scan or disconnect can supply a wake.
	wstestutil.Wait(t, "fresh inventory and shutdown after Ack", func() (bool, string) {
		lists, shutdowns := gate.lists.Load(), gate.shutdowns.Load()
		return lists > before && shutdowns > 0, fmt.Sprintf("List=%d (before=%d) Shutdown=%d", lists, before, shutdowns)
	})
	if got := gate.drains.Load(); got != 1 {
		t.Fatalf("Drain calls after stale inventory=%d, want 1", got)
	}
	finish()
	waitShardGenerationRetired(t, h, s.record.ID)
}
