package wsholdergo

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestClosedConnectionSpawnAdmission(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	p := newProcess()
	var starts atomic.Int32
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) {
		starts.Add(1)
		return p, nil
	}), Hooks: Hooks{BeforeSpawnAdmission: func() { close(entered); <-release }}})
	a, b := net.Pipe()
	defer b.Close()
	conn := newServerConn(s, a)
	defer conn.close()
	spec := reserveSpec(t, s)
	ctx := testContext(t)
	ended := make(chan struct{})
	var status Status
	var spawnErr error
	go func() { status, spawnErr = s.spawn(ctx, conn, spec); close(ended) }()
	t.Cleanup(func() {
		unblock.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "spawn worker joined", ended)
	})
	wstestutil.WaitSignal(t, "spawn before admission", entered)
	conn.close() // Reader EOF wins before the worker takes the lifecycle lock.
	unblock.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "disconnected spawn admitted once", ended)
	if spawnErr != nil || starts.Load() != 1 || status.State != "running" || status.AttachmentEpoch != 1 {
		t.Fatalf("status=%+v starts=%d err=%v", status, starts.Load(), spawnErr)
	}
	s.mu.Lock()
	attached := s.children[spec.ChildID].attachment != nil
	s.mu.Unlock()
	if attached {
		t.Fatal("closed connection acquired attachment")
	}
	// A surviving daemon can attach to the one child admitted by the lost call.
	client := testClient(t, s)
	if _, err := client.Attach(ctx, spec.ChildID, 0); err != nil {
		t.Fatal(err)
	}
}

func TestClosedConnectionAttachPreservesLiveAttachment(t *testing.T) {
	p := newProcess()
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	client := testClient(t, s)
	spec := reserveSpec(t, s)
	if _, err := client.Spawn(testContext(t), spec); err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer b.Close()
	conn := newServerConn(s, a)
	conn.close()
	s.mu.Lock()
	ch := s.children[spec.ChildID]
	old, epoch := ch.attachment, ch.epoch
	if sub := s.attachLocked(conn, ch, 0); sub != nil {
		t.Error("closed transport acquired subscription")
	}
	s.mu.Unlock()
	// Also exercise dispatch of a buffered attach/replay after writer failure.
	conn.attach(1, request{ChildID: spec.ChildID}, false)
	conn.attach(2, request{ChildID: spec.ChildID, AttachmentEpoch: epoch}, true)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch.attachment != old || ch.epoch != epoch || conn.subs != nil || len(conn.order) != 0 {
		t.Fatal("closed attach displaced the live subscriber")
	}
}
