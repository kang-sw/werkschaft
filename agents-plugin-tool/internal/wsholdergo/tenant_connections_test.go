package wsholdergo

import (
	"bufio"
	"fmt"
	"net"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Authenticate the real Core transport, installing the dispatch seam before run.
// Private admission tests use this same connection under the shared Service.mu.
func tenantConnectionPipe(t *testing.T, s *Service, hook func(request)) *readerFixture {
	t.Helper()
	a, b := net.Pipe()
	c := newServerConn(s, a)
	c.beforeDispatch = hook
	s.mu.Lock()
	s.connections[c] = true
	s.mu.Unlock()
	f := &readerFixture{s: s, c: c, wire: b, reader: bufio.NewReader(b)}
	if err := b.SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	go c.run()
	t.Cleanup(func() {
		b.Close()
		wstestutil.WaitSignal(t, "tenant connection joined", c.done)
	})
	var h hello
	if err := readFrame(f.reader, &h); err != nil {
		t.Fatal(err)
	}
	if h.ID != s.Endpoint().ID || h.ProtocolVersion != 1 {
		t.Fatalf("hello=%+v", h)
	}
	f.write(t, request{Op: "auth", RequestID: 9000, ProtocolVersion: 1, Authorization: "Bearer " + s.Endpoint().Token})
	f.reply(t, 9000, true)
	return f
}

// Caller holds Service.mu, exactly as run does. Every accepted ID must settle
// both halves; otherwise a test would hide a pending/inflight accounting leak.
func tenantConnectionAdmit(c *serverConn, r request, bytes int) error {
	if err := c.admitRequestLocked(r, bytes); err != nil {
		return err
	}
	c.inflight[r.RequestID] = true
	return nil
}

func tenantConnectionIdle(t *testing.T, c *serverConn) {
	t.Helper()
	wstestutil.Wait(t, "tenant accounting released", func() (bool, string) {
		c.s.mu.Lock()
		defer c.s.mu.Unlock()
		return len(c.tenantCalls) == 0 && len(c.tenantConnections) == 0 &&
				len(c.inflight) == 0 && c.inputBytes == 0 && c.controlBytes == 0 && c.writingBytes == 0,
			fmt.Sprintf("calls=%d members=%d inflight=%d input=%d control=%d writing=%d",
				len(c.tenantCalls), len(c.tenantConnections), len(c.inflight), c.inputBytes, c.controlBytes, c.writingBytes)
	})
}

func TestTenantConnectionMembership16And17(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	sibling := f.launch(t, 2, ShardKey{Harness: "codex"})
	owner := tenantTestOwner(t, f.s, id)
	var peers []*readerFixture
	for i := 0; i < 17; i++ {
		peers = append(peers, tenantConnectionPipe(t, f.s, nil))
	}
	var rejected error
	f.s.mu.Lock()
	for i, p := range peers {
		err := tenantConnectionAdmit(p.c, request{Op: "status", ChildID: id, RequestID: 1}, 100)
		if i < 16 && err != nil {
			t.Errorf("member %d: %v", i+1, err)
		}
		if i == 16 {
			rejected = err
		}
	}
	d := owner.connectionDomainLocked()
	if len(d.connections) != 16 || d.pending != 16 || len(peers[16].c.inflight) != 0 {
		t.Errorf("members=%d pending=%d rejected inflight=%d", len(d.connections), d.pending, len(peers[16].c.inflight))
	}
	f.s.mu.Unlock()
	code(t, rejected, "capacity")

	// A tenant refusal leaves the shared authenticated connection usable.
	peers[16].write(t, request{Op: "status", RequestID: 2, ChildID: sibling})
	peers[16].reply(t, 2, true)
	peers[16].write(t, request{Op: "list", RequestID: 3})
	peers[16].reply(t, 3, true)

	f.s.mu.Lock()
	peers[0].c.requestDoneLocked(1)
	if d.pending != 16 || !peers[0].c.inflight[1] {
		t.Error("dispatch alone released membership")
	}
	peers[0].c.replyDoneLocked(1)
	err := tenantConnectionAdmit(peers[16].c, request{Op: "status", ChildID: id, RequestID: 1}, 100)
	if err != nil {
		t.Error(err)
	}
	for _, p := range peers {
		p.c.replyDoneLocked(1)
		p.c.requestDoneLocked(1)
	}
	if d.pending != 0 || len(d.connections) != 0 {
		t.Errorf("membership leaked: pending=%d connections=%d", d.pending, len(d.connections))
	}
	f.s.mu.Unlock()
	for _, p := range peers {
		tenantConnectionIdle(t, p.c)
	}
}

func TestTenantConnectionAggregatePending32And33(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	owner := tenantTestOwner(t, f.s, id)
	a, b, overflow := tenantConnectionPipe(t, f.s, nil), tenantConnectionPipe(t, f.s, nil), tenantConnectionPipe(t, f.s, nil)
	f.s.mu.Lock()
	for _, p := range []*readerFixture{a, b} {
		for n := uint64(1); n <= 16; n++ {
			if err := tenantConnectionAdmit(p.c, request{Op: "status", ChildID: id, RequestID: n}, 100); err != nil {
				t.Error(err)
			}
		}
	}
	d := owner.connectionDomainLocked()
	rejected := tenantConnectionAdmit(overflow.c, request{Op: "status", ChildID: id, RequestID: 1}, 100)
	if d.pending != 32 || len(d.connections) != 2 {
		t.Errorf("pending=%d members=%d", d.pending, len(d.connections))
	}
	a.c.replyDoneLocked(1)
	if d.pending != 32 || !a.c.inflight[1] {
		t.Error("reply alone released a still-dispatching request")
	}
	a.c.requestDoneLocked(1)
	if err := tenantConnectionAdmit(overflow.c, request{Op: "status", ChildID: id, RequestID: 1}, 100); err != nil {
		t.Error(err)
	}
	for _, p := range []*readerFixture{a, b, overflow} {
		for n := uint64(1); n <= 16; n++ {
			p.c.requestDoneLocked(n)
			p.c.replyDoneLocked(n)
		}
	}
	if d.pending != 0 {
		t.Errorf("pending=%d", d.pending)
	}
	f.s.mu.Unlock()
	code(t, rejected, "capacity")
	for _, p := range []*readerFixture{a, b, overflow} {
		tenantConnectionIdle(t, p.c)
	}
}

func TestTenantConnectionLaunchTransfersToSharedAndOverflow(t *testing.T) {
	f := newTenantTestFixture(t)
	p := tenantConnectionPipe(t, f.s, nil)
	var first *Service
	for n := uint64(1); n <= 9; n++ {
		o := tenantTestLaunch(n, ShardKey{Harness: "agy"})
		r := request{Op: "shard_launch", RequestID: n, ShardLaunch: &o}
		charge := retainedFrameBytes(r)
		f.s.mu.Lock()
		err := tenantConnectionAdmit(p.c, r, charge)
		f.s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		id, err := f.s.shardLaunchOnConnection(o, p.c, n)
		if err != nil {
			t.Fatal(err)
		}
		owner := tenantTestOwner(t, f.s, id)
		if n == 1 {
			first = owner
		}
		f.s.mu.Lock()
		call := p.c.tenantCalls[n]
		if call == nil || call.connection.domain != owner.tenantConnections ||
			call.connection.bytes != charge || owner.tenantConnections.pending != 1 ||
			len(f.s.tenantLaunchConnections) != 0 {
			t.Errorf("launch %d did not transfer input and pending ownership", n)
		}
		if (n <= 8) != (owner == first) {
			t.Errorf("launch %d selected wrong shared/overflow instance", n)
		}
		p.c.requestDoneLocked(n)
		p.c.replyDoneLocked(n)
		f.s.mu.Unlock()
	}
	tenantConnectionIdle(t, p.c)
}
