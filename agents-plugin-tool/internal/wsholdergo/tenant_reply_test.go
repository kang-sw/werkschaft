package wsholdergo

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Hold an actual transport write after authentication, so dispatch can commit
// with a full reply queue while the real Client remains connected.
type tenantReplyGate struct {
	net.Conn
	armed            atomic.Bool
	entered, release chan struct{}
	enter, unblock   sync.Once
}

func (g *tenantReplyGate) Write(b []byte) (int, error) {
	if g.armed.Load() {
		g.enter.Do(func() { close(g.entered) })
		<-g.release
	}
	return g.Conn.Write(b)
}

func (g *tenantReplyGate) open() { g.unblock.Do(func() { close(g.release) }) }

func tenantReplyClient(t *testing.T, s *Service, hook func(*serverConn, request, *tenantReplyGate)) (*Client, *serverConn, *tenantReplyGate) {
	t.Helper()
	a, b := net.Pipe()
	g := &tenantReplyGate{Conn: a, entered: make(chan struct{}), release: make(chan struct{})}
	conn := newServerConn(s, g)
	conn.beforeDispatch = func(r request) { hook(conn, r, g) }
	s.mu.Lock()
	s.connections[conn] = true
	s.mu.Unlock()
	go conn.run()
	t.Cleanup(func() {
		g.open()
		b.Close()
		wstestutil.WaitSignal(t, "reply transport joined", conn.done)
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	client, err := Dial(ctx, s.Endpoint(), ClientOptions{
		DialContext: func(context.Context, string, string) (net.Conn, error) { return b, nil },
		OnEvent:     func(Event) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.open(); client.Close() })
	return client, conn, g
}

func TestTenantReplyPostCommitQueueOverflowIsUncertain(t *testing.T) {
	for _, op := range []string{"shard_launch", "spawn"} {
		t.Run(op, func(t *testing.T) {
			f := newTenantTestFixture(t, func(o *Options) { o.Limits.PendingCalls = 4 })
			var childID string
			if op == "spawn" {
				childID = f.launch(t, 1, ShardKey{Harness: "agy"})
			}
			spec := fakeSpec(t, childID)
			spec.Kind = "worker"
			var calls atomic.Int32
			client, conn, gate := tenantReplyClient(t, f.s, func(c *serverConn, r request, g *tenantReplyGate) {
				if r.Op != op {
					return
				}
				calls.Add(1)
				g.armed.Store(true)
				f.s.mu.Lock()
				c.enqueueLocked(Event{Op: "fixture"}, nil)
				f.s.mu.Unlock()
				wstestutil.WaitSignal(t, "writer held before queue saturation", g.entered)
				f.s.mu.Lock()
				for n := 0; n < f.s.opts.Limits.PendingCalls; n++ {
					c.enqueueLocked(Event{Op: "fixture"}, nil)
				}
				f.s.mu.Unlock()
			})
			finished := make(chan struct{})
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			var outcome error
			var returned string
			go func() {
				defer close(finished)
				if op == "shard_launch" {
					returned, outcome = client.ShardLaunch(ctx, tenantTestLaunch(1, ShardKey{Harness: "agy"}))
				} else {
					_, outcome = client.Spawn(ctx, spec)
				}
			}()
			t.Cleanup(func() {
				gate.open()
				cancel()
				wstestutil.WaitSignal(t, "mutation caller joined", finished)
			})
			wstestutil.Wait(t, "mutation committed and reply rejected by the full queue", func() (bool, string) {
				f.s.mu.Lock()
				defer f.s.mu.Unlock()
				call := conn.tenantCalls[2] // Dial used request 1 for authentication.
				committed := false
				for _, entry := range f.s.tenants {
					for _, ch := range entry.service.children {
						committed = op == "shard_launch" && ch.state == "reserved" || op == "spawn" && ch.state == "running"
					}
				}
				ready := committed && call != nil && call.dispatched && !call.replied &&
					len(conn.control) == f.s.opts.Limits.PendingCalls
				return ready, fmt.Sprintf("committed=%v call=%+v queued=%d", committed, call, len(conn.control))
			})
			gate.open()
			wstestutil.WaitSignal(t, "bounded overflow error delivered", finished)
			e, ok := outcome.(*Error)
			if !ok || !e.Uncertain || e.PreAdmission || e.Code != "outcome_unknown" || returned != "" {
				t.Fatalf("committed %s outcome=%v returned=%q", op, outcome, returned)
			}
			// A subsequent RPC is a reader barrier: no automatic resend/fallback
			// may occur behind the ambiguous mutation response.
			if _, err := client.List(ctx, ListOptions{}); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 1 {
				t.Fatalf("mutation sent %d times", calls.Load())
			}
			if op == "shard_launch" {
				tenantConnectionIdle(t, conn)
			} else {
				wstestutil.Wait(t, "committed spawn keeps subscription after reply pressure", func() (bool, string) {
					f.s.mu.Lock()
					defer f.s.mu.Unlock()
					sub := conn.subs[childID]
					return sub != nil && sub.child.attachment == sub && sub.ready && sub.tenant.subscriptions == 1 &&
							len(conn.tenantConnections) == 1 && len(conn.tenantCalls) == 0 && len(conn.inflight) == 0 &&
							conn.inputBytes == 0 && conn.controlBytes == 0 && conn.writingBytes == 0 && sub.tenant.bytes == 0,
						fmt.Sprintf("sub=%+v calls=%d input=%d control=%d writing=%d",
							sub, len(conn.tenantCalls), conn.inputBytes, conn.controlBytes, conn.writingBytes)
				})
			}
			f.s.mu.Lock()
			var allocations uint64
			var children int
			for _, entry := range f.s.tenants {
				allocations += entry.service.allocation
				children += len(entry.service.children)
			}
			f.s.mu.Unlock()
			starter := f.factory.at(0)
			starter.mu.Lock()
			starts := len(starter.specs)
			starter.mu.Unlock()
			wantStarts := 0
			if op == "spawn" {
				wantStarts = 1
			}
			if allocations != 1 || children != 1 || starts != wantStarts {
				t.Fatalf("allocations=%d children=%d starts=%d, want %d", allocations, children, starts, wantStarts)
			}
		})
	}
}

// The retained snapshot is small but its encoded reply exceeds the physical
// connection budget, exercising the writer's post-encode check.
type tenantExpandedReply struct{}

func (tenantExpandedReply) MarshalJSON() ([]byte, error) {
	return json.Marshal(strings.Repeat("x", 128<<10))
}

func TestTenantReplyWriterFailureSettlesRequest(t *testing.T) {
	for _, mode := range []string{"encode", "overflow"} {
		for _, tenant := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/tenant=%v", mode, tenant), func(t *testing.T) {
				f := newTenantTestFixture(t, func(o *Options) { o.Limits.ConnectionBytes = 64 << 10 })
				id := f.launch(t, 1, ShardKey{Harness: "agy"})
				p := tenantConnectionPipe(t, f.s, nil)
				var callbacks atomic.Int32
				var value any = tenantExpandedReply{}
				if mode == "encode" {
					value = tenantOversizeReply{}
				}
				f.s.mu.Lock()
				var err error
				if tenant {
					err = tenantConnectionAdmit(p.c, request{Op: "status", ChildID: id, RequestID: 1}, 100)
				} else {
					p.c.inflight[1] = true
				}
				if err == nil {
					p.c.enqueueReplyLocked(1, value, nil, func() { callbacks.Add(1) })
				}
				p.c.requestDoneLocked(1)
				f.s.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				rep := p.reply(t, 1, false)
				if rep.Error == nil || !rep.Error.Uncertain || rep.Error.PreAdmission {
					t.Fatalf("lost reply classification: %+v", rep)
				}
				wstestutil.Wait(t, "failed snapshot callback settled once", func() (bool, string) {
					return callbacks.Load() == 1, fmt.Sprint(callbacks.Load())
				})
				tenantConnectionIdle(t, p.c)
				p.write(t, request{Op: "list", RequestID: 2})
				p.reply(t, 2, true)
			})
		}
	}
}
