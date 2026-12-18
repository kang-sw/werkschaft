package wsholdergo

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const tenantTestBoot = "aaaabbbbccccdddd"

func tenantTestID(boot string, n uint64) string { return fmt.Sprintf("%s%016x", boot, n) }

func tenantTestLaunch(n uint64, key ShardKey) ShardLaunchOptions {
	return ShardLaunchOptions{ShardKey: key, CandidateInstanceID: tenantTestID(tenantTestBoot, n),
		Session: json.RawMessage(`{"fixture":true}`), RingBytes: 1024}
}

type tenantTestFactory struct {
	mu          sync.Mutex
	starters    []*fakeShardStarter
	names, dirs []string
	writers     []io.Writer
}

func (f *tenantTestFactory) build(name, dir string, diagnostics io.Writer) (ShardStarter, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := newFakeShardStarter(os.Getpid())
	f.starters = append(f.starters, s)
	f.names = append(f.names, name)
	f.dirs = append(f.dirs, dir)
	f.writers = append(f.writers, diagnostics)
	return s, nil
}

func (f *tenantTestFactory) at(i int) *fakeShardStarter {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starters[i]
}

type tenantTestFixture struct {
	s       *Service
	c       *Client
	clock   *fakeClock
	factory *tenantTestFactory
}

func newTenantTestFixture(t *testing.T, customize ...func(*Options)) *tenantTestFixture {
	t.Helper()
	f := &tenantTestFixture{clock: newClock(), factory: &tenantTestFactory{}}
	o := Options{IdleGrace: 48 * time.Hour, UnconsumedGrace: 48 * time.Hour, Clock: f.clock, Starter: newFakeShardStarter(os.Getpid()),
		ShardAdapters: f.factory.build, ShardNeutralDir: t.TempDir(), ShardDiagnostics: io.Discard}
	for _, change := range customize {
		change(&o)
	}
	f.s = testService(t, o)
	// Teardown consumes completed fixture results only after test assertions.
	// Unspawned reservations expire on the injected clock.
	t.Cleanup(func() { tenantTestCleanup(t, f.s) })
	f.c = testClient(t, f.s)
	return f
}

func tenantTestCleanup(t *testing.T, s *Service) {
	t.Helper()
	s.mu.Lock()
	tenants := make([]*Service, 0, len(s.tenants))
	for _, entry := range s.tenants {
		tenants = append(tenants, entry.service)
	}
	s.mu.Unlock()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	for _, tenant := range tenants {
		if _, err := tenantTestRelease(t, tenant, ctx); err != nil {
			t.Error(err)
		}
	}
	wstestutil.Wait(t, "tenant watchers released Core pins", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.tenantPins == 0, fmt.Sprintf("pins=%d", s.tenantPins)
	})
}

// tenantTestRelease fences one tenant with zero grace and returns the shutdown
// result and error after joining eventual child exit. A faulted shutdown can
// return before an owned child finishes its asynchronous exit; waiting for
// terminal state before Ack prevents an unacknowledged result from pinning
// retention.
func tenantTestRelease(t *testing.T, tenant *Service, ctx context.Context) (ShutdownResult, error) {
	t.Helper()
	zero := int64(0)
	result, err := tenant.Shutdown(ctx, ShutdownOptions{GraceMS: &zero})
	wstestutil.Wait(t, "tenant children reached terminal state", func() (bool, string) {
		tenant.mu.Lock()
		defer tenant.mu.Unlock()
		for id, c := range tenant.children {
			if c.state != "exited" && c.state != "reserved" {
				return false, fmt.Sprintf("child=%s state=%s", id, c.state)
			}
		}
		return true, ""
	})
	tenant.mu.Lock()
	var unacked []string
	reserved := tenant.hasReservedLocked()
	for id, c := range tenant.children {
		if c.state == "exited" && !c.acked {
			unacked = append(unacked, id)
		}
	}
	tenant.mu.Unlock()
	for _, id := range unacked {
		if err := tenant.ack(id); err != nil {
			t.Error(err)
		}
	}
	if reserved {
		tenant.opts.Clock.(*fakeClock).Advance(20 * time.Second)
	}
	wstestutil.WaitSignal(t, "listenerless tenant teardown", tenant.Done())
	return result, err
}

func (f *tenantTestFixture) launch(t *testing.T, n uint64, key ShardKey) string {
	t.Helper()
	id, err := f.c.ShardLaunch(testContext(t), tenantTestLaunch(n, key))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func tenantTestOwner(t *testing.T, s *Service, id string) *Service {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	owner := s.childServiceLocked(id)
	if owner == s {
		t.Fatalf("tenant child %q resolved to Core", id)
	}
	return owner
}

func tenantTestStatus(t *testing.T, c *Client, id, state string) Status {
	t.Helper()
	var status Status
	wstestutil.Wait(t, "wire status "+state, func() (bool, string) {
		var err error
		status, err = c.Status(testContext(t), id)
		return err == nil && status.State == state, fmt.Sprintf("%+v %v", status, err)
	})
	return status
}

func tenantTestSpawn(t *testing.T, c *Client, id string) Status {
	t.Helper()
	spec := fakeSpec(t, id)
	if tenantTestPrefix(id) != c.Endpoint().ID {
		spec.Kind = "worker"
	}
	status, err := c.Spawn(testContext(t), spec)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

type tenantTestWire struct {
	conn   net.Conn
	reader *bufio.Reader
	next   uint64
}

func tenantTestConnect(t *testing.T, e Endpoint, auth bool) *tenantTestWire {
	t.Helper()
	conn, err := net.Dial("tcp4", e.Address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	w := &tenantTestWire{conn: conn, reader: bufio.NewReader(conn)}
	var h hello
	if err := readFrame(w.reader, &h); err != nil {
		t.Fatal(err)
	}
	if h.ProtocolVersion != 1 || h.ID != e.ID {
		t.Fatalf("hello=%+v", h)
	}
	if auth {
		rep := w.send(t, map[string]any{"op": "auth", "authorization": "Bearer " + e.Token, "protocol_version": 1})
		if !rep.OK {
			t.Fatal(rep.Error)
		}
	}
	return w
}

func (w *tenantTestWire) send(t *testing.T, fields map[string]any) reply {
	t.Helper()
	w.next++
	fields["request_id"] = w.next
	b, err := encodeFrame(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFull(w.conn, b); err != nil {
		t.Fatal(err)
	}
	var rep reply
	if err := readFrame(w.reader, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.RequestID != w.next {
		t.Fatalf("request correlation: got %d want %d", rep.RequestID, w.next)
	}
	return rep
}

func tenantTestFields(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func tenantTestPrefix(id string) string { return strings.SplitN(id, ":", 2)[0] }

// tenantTestPeer provides a v1-authenticated, injected reply peer. The real
// Client encodes/decodes every frame; the callback owns only post-auth replies.
func tenantTestPeer(t *testing.T, features []string, handle func(request) any) (*Client, *sync.Map) {
	t.Helper()
	client, server := net.Pipe()
	e := endpoint()
	e.Address = "127.0.0.1:1"
	seen := &sync.Map{}
	done := make(chan struct{})
	ctx, cancel := wstestutil.WaitContext(t)
	t.Cleanup(func() { cancel(); client.Close(); server.Close(); wstestutil.WaitSignal(t, "reply peer joined", done) })
	go func() {
		defer close(done)
		defer server.Close()
		send := func(v any) bool { b, err := encodeFrame(v); return err == nil && writeFull(server, b) == nil }
		if !send(hello{Hello: "ws-holder-go", ProtocolVersion: 1, Kind: e.Kind, ID: e.ID, BinaryHash: e.BinaryHash, Features: features}) {
			return
		}
		r := bufio.NewReader(server)
		var auth request
		if readFrame(r, &auth) != nil {
			return
		}
		if auth.Authorization != "Bearer "+e.Token || auth.ProtocolVersion != 1 {
			return
		}
		if !send(response(auth.RequestID, struct{}{}, nil)) {
			return
		}
		for {
			var req request
			if readFrame(r, &req) != nil {
				return
			}
			value, _ := seen.LoadOrStore(req.Op, new(atomic.Int32))
			count := value.(*atomic.Int32)
			count.Add(1)
			v := handle(req)
			if v == nil {
				return
			}
			if !send(v) {
				return
			}
		}
	}()
	c, err := Dial(ctx, e, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) { return client, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, seen
}
