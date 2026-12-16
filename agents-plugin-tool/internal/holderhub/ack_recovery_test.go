package holderhub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// dropAckReplyConn observes complete requests and drops only a successful
// response to an actual Ack. Seeing the request alone would not prove application.
type dropAckReplyConn struct {
	net.Conn
	pending []byte
	ackID   atomic.Uint64
	dropped chan struct{}
	once    *sync.Once
}

func (c *dropAckReplyConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.pending = append(c.pending, b[:n]...)
	for {
		end := bytes.IndexByte(c.pending, '\n')
		if end < 0 {
			break
		}
		var req struct {
			Op string `json:"op"`
			ID uint64 `json:"request_id"`
		}
		if json.Unmarshal(c.pending[:end], &req) == nil && req.Op == "ack" {
			c.ackID.Store(req.ID)
		}
		c.pending = c.pending[end+1:]
	}
	return n, err
}

func (c *dropAckReplyConn) Write(b []byte) (int, error) {
	var reply struct {
		ID uint64 `json:"request_id"`
		OK bool   `json:"ok"`
	}
	if json.Unmarshal(bytes.TrimSpace(b), &reply) == nil && reply.OK && reply.ID != 0 && reply.ID == c.ackID.Load() {
		drop := false
		c.once.Do(func() { drop = true; close(c.dropped) })
		if drop {
			_ = c.Conn.Close()
			return 0, net.ErrClosed
		}
	}
	return c.Conn.Write(b)
}

func TestCoreLostAck(t *testing.T) {
	dropped := make(chan struct{})
	var once sync.Once
	h, svc, _, g, processes, _ := fixture(t, nil, func(o *core.Options) {
		o.Hooks.WrapConn = func(c net.Conn) net.Conn {
			return &dropAckReplyConn{Conn: c, dropped: dropped, once: &once}
		}
	})
	entered, release := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	// As in TestRoleIndependentRecovery, bypass the synthetic discovery PID
	// while retaining the real Scan/adoption/census recovery path.
	h.attachGeneration = func(ctx context.Context, _ core.Record) (*core.Client, error) {
		enterOnce.Do(func() { close(entered) })
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return core.Dial(ctx, svc.Endpoint())
	}
	worker := reserve(t, h, g, "worker")
	sibling := reserve(t, h, g, "worker")
	execID := reserve(t, h, g, "exec")
	spawn(t, h, worker)
	wp := <-processes
	spawn(t, h, sibling)
	sp := <-processes
	spawn(t, h, execID)
	ep := <-processes
	e, se, ee := entryOf(h, worker), entryOf(h, sibling), entryOf(h, execID)
	siblingEpoch, execEpoch := epochOf(h, se), epochOf(h, ee)
	sink := newGatedSink("")
	h.AddSink(sink)
	wp.finish()
	wstestutil.WaitSignal(t, "successful Ack reply dropped", dropped)
	wstestutil.WaitSignal(t, "recovery Scan paused", entered)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	probe, err := core.Dial(ctx, svc.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Close()
	st, err := probe.Status(ctx, e.raw)
	if err != nil || !st.Acked {
		t.Fatalf("server Ack not applied: %+v, %v", st, err)
	}
	h.mu.Lock()
	stalled := h.entries[worker] == e && e.exitSeen && e.needsReattach && !e.status.Acked
	h.mu.Unlock()
	if !stalled {
		t.Fatal("lost reply did not leave a stalled terminal entry")
	}
	unblock()
	wstestutil.Wait(t, "terminal entry retired and recovery can stop scanning", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.entries[worker] == nil && e.status.Acked && h.roleConnectedLocked(g, harnessRole) &&
				se.status.AttachmentEpoch > siblingEpoch && !se.needsReattach,
			fmt.Sprintf("acked=%v sibling epoch=%d reattach=%v", e.status.Acked, se.status.AttachmentEpoch, se.needsReattach)
	})
	if got := epochOf(h, ee); got != execEpoch {
		t.Fatalf("independent exec epoch changed: %d -> %d", execEpoch, got)
	}
	if _, err := sp.write.Write([]byte("recovered\n")); err != nil {
		t.Fatal(err)
	}
	sink.waitOutput(t, "live sibling recovers", sibling, "recovered\n")
	if _, err := ep.write.Write([]byte("untouched\n")); err != nil {
		t.Fatal(err)
	}
	sink.waitOutput(t, "independent role remains live", execID, "untouched\n")
}
