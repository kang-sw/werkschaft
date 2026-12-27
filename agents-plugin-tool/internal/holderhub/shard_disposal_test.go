package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/pishard"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This fixture replaces only the native SDK process. Framing, virtual close,
// holder transport, attachment epochs, exit delivery and Hub persistence are real.
type disposalNative struct {
	*process
	stdin, input net.Conn
	frames       *json.Decoder
	kills        atomic.Int32
}

func (p *disposalNative) Stdin() io.WriteCloser       { return p.stdin }
func (p *disposalNative) SignalTree(sig string) error { p.kills.Add(1); p.finish(); return nil }

type disposalClock struct {
	mu     sync.Mutex
	now    time.Duration
	timers []*disposalTimer
}
type disposalTimer struct {
	clock    *disposalClock
	due      time.Duration
	callback func()
	active   bool
}

func (c *disposalClock) after(d time.Duration, fn func()) core.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &disposalTimer{c, c.now + d, fn, true}
	c.timers = append(c.timers, timer)
	return timer
}
func (timer *disposalTimer) Stop() bool {
	timer.clock.mu.Lock()
	defer timer.clock.mu.Unlock()
	active := timer.active
	timer.active = false
	return active
}
func (c *disposalClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now += d
	var callbacks []func()
	for _, timer := range c.timers {
		if timer.active && timer.due <= c.now {
			timer.active = false
			callbacks = append(callbacks, timer.callback)
		}
	}
	c.mu.Unlock()
	for _, fn := range callbacks {
		fn()
	}
}
func (p *disposalNative) expect(t *testing.T, id, stream string) {
	t.Helper()
	var frame struct {
		Child  string `json:"vchild"`
		Stream string `json:"stream"`
	}
	if err := p.frames.Decode(&frame); err != nil {
		t.Fatal(err)
	}
	if frame.Child != id || frame.Stream != stream {
		t.Fatalf("frame=%+v want %s/%s", frame, id, stream)
	}
}
func (p *disposalNative) output(t *testing.T, id, stream, line string) {
	t.Helper()
	frame := map[string]any{"vchild": id, "stream": stream}
	if stream == "exit" {
		frame["code"] = 0
	} else {
		frame["line"] = line
	}
	b, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _, err = p.write.Write(append(b, '\n')); close(done) }()
	wstestutil.WaitSignal(t, "framed SDK output accepted", done)
	if err != nil {
		t.Fatal(err)
	}
}

func TestShardDisposalHubRealPiEvidence(t *testing.T) {
	for _, expire := range []bool{false, true} {
		name := "proof"
		if expire {
			name = "expiry-late-proof"
		}
		t.Run(name, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			var persisted atomic.Int32
			h := newRealShardHub(t, root, func(wsholder.Descriptor, wsholder.Exit) error { persisted.Add(1); return nil })
			sink := newShardRecorderSink()
			h.AddSink(sink)
			native := &disposalNative{process: newProcess()}
			native.stdin, native.input = net.Pipe()
			if err := native.input.SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
				t.Fatal(err)
			}
			native.frames = json.NewDecoder(native.input)
			clock := &disposalClock{}
			host := pishard.New(core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) { return native, nil }), root, io.Discard).(*pishard.Host)
			host.CloseAfterFunc = clock.after
			key := wsholder.ShardKey{Harness: "pi-rpc", Slot: "offline", Profile: "default", CredGen: 1}
			seedInProcessShard(t, h, root, key, strings.Repeat("d", 32), 4321, func(o *core.Options) { o.Starter = host; o.Limits.LiveEntries = 2 })
			// Registered after the service: release native pipes before service join.
			t.Cleanup(func() { native.finish(); native.input.Close(); native.stdin.Close() })
			var ids, raw []string
			for i := 0; i < 2; i++ {
				id, err := h.launchStandaloneShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)}, key)
				if err != nil {
					t.Fatal(err)
				}
				_, err = h.Spawn(id, wsholder.SpawnSpec{Cwd: root, Argv: []string{"offline-sdk"}, Env: map[string]string{"PI_CODING_AGENT_DIR": filepath.Join(root, "slot")}})
				if err != nil {
					t.Fatal(err)
				}
				h.mu.Lock()
				child := h.entries[id].raw
				h.mu.Unlock()
				if err = h.Input(id, []byte("open\n"), false); err != nil {
					t.Fatal(err)
				}
				native.expect(t, child, "open")
				ids = append(ids, id)
				raw = append(raw, child)
			}
			deliveryEntered, releaseDelivery := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(releaseDelivery) }) }
			t.Cleanup(release)
			if !expire {
				sink.setGate(func(id string, event wsholder.Event) {
					if id == ids[0] && event.Event == "exit" {
						close(deliveryEntered)
						<-releaseDelivery
					}
				})
			}
			done := make(chan struct{})
			var stopErr error
			go func() { stopErr = h.StopShardSession(ids[0]); close(done) }()
			native.expect(t, raw[0], "close")
			// Receiving close proves stop reached the virtual process and queued its
			// one-second timer, but supplies no disposal proof and frees no capacity.
			if _, ok := sink.hasExit(ids[0]); ok {
				t.Fatal("close frame supplied false exit proof")
			}
			if persisted.Load() != 0 {
				t.Fatal("pending close persisted exit")
			}
			h.mu.Lock()
			g := h.entries[ids[0]].generation
			client := g.clients[h.entries[ids[0]].role]
			epoch := h.entries[ids[0]].status.AttachmentEpoch
			h.mu.Unlock()
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			if _, err := client.Reserve(ctx); err == nil {
				t.Fatal("pending disposal released capacity")
			}
			if !client.Supports(core.FeatureShardSessionStop) {
				t.Fatal("holder omitted scoped stop feature")
			}
			if expire {
				clock.advance(time.Second - time.Nanosecond)
				select {
				case <-done:
					t.Fatal("stop returned before existing deadline")
				default:
				}
				clock.advance(time.Nanosecond)
				wstestutil.WaitSignal(t, "Hub close expiry evidence", done)
				if !errors.Is(stopErr, wsholder.ErrShardCloseExpired) {
					t.Fatalf("stop=%v", stopErr)
				}
				h.drainStandaloneShards(key.Harness, key.Slot, 0)
				if _, err := client.Reserve(ctx); err == nil {
					t.Fatal("expiry released or reused uncertain capacity")
				}
			}
			// L2 pending and L3 draining both preserve actual sibling I/O.
			if err := h.Input(ids[1], []byte("healthy\n"), false); err != nil {
				t.Fatal(err)
			}
			native.expect(t, raw[1], "stdin")
			native.output(t, raw[1], "stdout", "healthy")
			sink.waitOutput(t, h, ids[1], "healthy")
			if native.kills.Load() != 0 {
				t.Fatal("scoped teardown killed shared host")
			}
			native.output(t, raw[0], "exit", "")
			if !expire {
				wstestutil.WaitSignal(t, "sink receives disposal exit", deliveryEntered)
				select {
				case <-done:
					t.Fatal("stop success preceded sink delivery")
				default:
				}
				release()
				wstestutil.WaitSignal(t, "Hub confirms disposal and delivery", done)
				if stopErr != nil {
					t.Fatal(stopErr)
				}
				if persisted.Load() != 1 {
					t.Fatalf("persistence count=%d", persisted.Load())
				}
				if _, ok := sink.hasExit(ids[0]); !ok {
					t.Fatal("success preceded sink exit")
				}
				clock.advance(time.Second)
				if _, err := client.Reserve(ctx); err != nil {
					t.Fatalf("confirmed disposal did not release capacity: %v", err)
				}
			} else {
				wstestutil.Wait(t, "late disposal delivered", func() (bool, string) {
					_, ok := sink.hasExit(ids[0])
					return ok, fmt.Sprintf("persisted=%d", persisted.Load())
				})
				// Use the retained attachment directly: Hub may already have acknowledged
				// and retired the entry. Both expiry and not_found remain unconfirmed
				// for retry; neither may turn into success after late disposal.
				err := client.StopShardSession(ctx, raw[0], epoch)
				var protocol *core.Error
				if !errors.As(err, &protocol) || (protocol.Code != "shard_close_expired" && protocol.Code != "not_found" && protocol.Code != "unsupported_operation") {
					t.Fatalf("late stop=%v", err)
				}
				if _, err = client.Reserve(ctx); err == nil {
					t.Fatal("late disposal reopened drained admission")
				}
			}
			if native.kills.Load() != 0 {
				t.Fatal("late disposal killed sibling")
			}
			native.output(t, raw[1], "exit", "")
			wstestutil.Wait(t, "sibling completes", func() (bool, string) { _, ok := sink.hasExit(ids[1]); return ok, "awaiting sibling exit" })
		})
	}
}

func TestShardDisposalRejectsUnownedCoreWithoutRetiringTenant(t *testing.T) {
	f := newCoreShardFixture(t)
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := f.h.StopShardSession(mapped(f.c.Endpoint().ID + ":1")); err == nil {
		t.Fatal("accepted a native Core child")
	}
	check := func(state string, stops int) {
		t.Helper()
		err := f.h.StopShardSession(id)
		if err == nil || f.wire.count("stop") != stops {
			t.Fatalf("scoped stop on %s Core tenant: %v, wire stops=%d", state, err, f.wire.count("stop"))
		}
		if stops != 0 {
			var protocol *core.Error
			if !errors.As(err, &protocol) || protocol.Code != "unsupported_operation" {
				t.Fatalf("unexpected missing-stopper result: %v", err)
			}
		}
		st, err := f.c.Status(ctx, entryOf(f.h, id).raw)
		if err != nil || st.State != state {
			t.Fatalf("Core tenant changed: %+v %v, want %s", st, err, state)
		}
	}
	check("reserved", 0)
	if _, err := f.h.finalGenerationInventory(ctx, f.g, f.g.clients[harnessRole]); !errors.Is(err, errInventoryReserved) {
		t.Fatalf("reservation no longer pins Core: %v", err)
	}
	proc := coreShardSpawn(t, f, f.h, id)
	defer proc.finish()
	check("running", 1)
}

func TestShardDisposalCorePiEvidence(t *testing.T) {
	for _, expire := range []bool{false, true} {
		t.Run(fmt.Sprintf("expire=%v", expire), func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			native := &disposalNative{process: newProcess()}
			native.stdin, native.input = net.Pipe()
			if err := native.input.SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
				t.Fatal(err)
			}
			native.frames = json.NewDecoder(native.input)
			clock := &disposalClock{}
			host := pishard.New(core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) { return native, nil }), root, io.Discard).(*pishard.Host)
			host.CloseAfterFunc = clock.after
			f := newCoreShardFixture(t, func(o *core.Options) {
				o.ShardAdapters = func(name, _ string, _ io.Writer) (core.ShardStarter, error) {
					if name != core.ShardAdapterFramed {
						return nil, fmt.Errorf("unexpected adapter: %s", name)
					}
					return host, nil
				}
			})
			t.Cleanup(func() { native.finish(); native.input.Close(); native.stdin.Close() })
			h := f.h.CoreShardHost()
			sink := newShardRecorderSink()
			h.AddSink(sink)
			key := wsholder.ShardKey{Harness: "pi-rpc", Slot: "offline", Profile: "default", CredGen: 1}
			var ids, raw [2]string
			for i := range ids {
				id, err := h.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)}, key)
				if err != nil {
					t.Fatal(err)
				}
				ids[i], raw[i] = id, entryOf(f.h, id).raw
				if _, err := h.Spawn(id, wsholder.SpawnSpec{Cwd: root, Argv: []string{"offline-sdk"}, Env: map[string]string{"PI_CODING_AGENT_DIR": filepath.Join(root, "slot")}}); err != nil {
					t.Fatal(err)
				}
				if err := h.Input(id, []byte("open\n"), false); err != nil {
					t.Fatal(err)
				}
				native.expect(t, raw[i], "open")
			}
			if inv := coreShardInventory(t, f.c); len(inv.Tenants) != 1 || len(inv.Tenants[0].Children) != 2 {
				t.Fatalf("expected one shared tenant: %+v", inv)
			}
			done := make(chan struct{})
			var stopErr error
			go func() { stopErr = h.StopShardSession(ids[0]); close(done) }()
			native.expect(t, raw[0], "close")
			if expire {
				clock.advance(time.Second)
			} else {
				native.output(t, raw[0], "exit", "")
			}
			wstestutil.WaitSignal(t, "scoped Core disposal", done)
			if expire {
				if !errors.Is(stopErr, wsholder.ErrShardCloseExpired) {
					t.Fatalf("missing close expiry: %v", stopErr)
				}
				h.DrainShards(key.Harness, key.Slot, 0)
				if _, ok := sink.hasExit(ids[0]); ok {
					t.Fatal("expiry fabricated an exit")
				}
				native.output(t, raw[0], "exit", "")
			} else if _, ok := sink.hasExit(ids[0]); !ok || stopErr != nil {
				t.Fatalf("disposal lacks exit proof: %v", stopErr)
			}
			if err := h.Input(ids[1], []byte("healthy\n"), false); err != nil {
				t.Fatal(err)
			}
			native.expect(t, raw[1], "stdin")
			native.output(t, raw[1], "stdout", "healthy")
			sink.waitOutput(t, f.h, ids[1], "healthy")
			if native.kills.Load() != 0 || f.wire.count("stop") != 1 || coreShardInventory(t, f.c).State != "accepting" {
				t.Fatal("scoped disposal disturbed the shared host or repeated stop")
			}
			native.output(t, raw[1], "exit", "")
			wstestutil.Wait(t, "both exits delivered", func() (bool, string) {
				return coreShardExitCount(sink, ids[0]) == 1 && coreShardExitCount(sink, ids[1]) == 1, "awaiting both exits"
			})
		})
	}
}
