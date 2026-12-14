package holderhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// coreWire observes the Core service side of every accepted connection: the
// inbound request frames (op, child, orphan_only) and the moment the service
// closes the connection, which happens after it released the connection's
// attachments.
type coreWire struct {
	mu     sync.Mutex
	closed map[string]chan struct{} // by the client's local address
	frames []wireFrame
}

type wireFrame struct {
	Op         string `json:"op"`
	ChildID    string `json:"child_id"`
	OrphanOnly bool   `json:"orphan_only"`
}

func newCoreWire() *coreWire { return &coreWire{closed: map[string]chan struct{}{}} }

func (w *coreWire) configure(o *core.Options) {
	o.Hooks.WrapConn = func(c net.Conn) net.Conn {
		wc := &wireConn{Conn: c, wire: w, done: make(chan struct{})}
		w.mu.Lock()
		w.closed[c.RemoteAddr().String()] = wc.done
		w.mu.Unlock()
		return wc
	}
}

// count reports inbound frames for child with op; orphan selects frames by
// their orphan_only flag when non-nil.
func (w *coreWire) count(op, child string, orphan *bool) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, f := range w.frames {
		if f.Op == op && f.ChildID == child && (orphan == nil || f.OrphanOnly == *orphan) {
			n++
		}
	}
	return n
}

// waitClosed waits until the service closed the connection dialed from local.
func (w *coreWire) waitClosed(t *testing.T, local string) {
	t.Helper()
	w.mu.Lock()
	done := w.closed[local]
	w.mu.Unlock()
	if done == nil {
		t.Fatalf("no service connection from %s", local)
	}
	wstestutil.WaitSignal(t, "service released the connection from "+local, done)
}

type wireConn struct {
	net.Conn
	wire    *coreWire
	pending []byte // only the connection's single reader touches it
	done    chan struct{}
	once    sync.Once
}

func (c *wireConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.pending = append(c.pending, b[:n]...)
	for {
		end := bytes.IndexByte(c.pending, '\n')
		if end < 0 {
			break
		}
		var f wireFrame
		if json.Unmarshal(c.pending[:end], &f) == nil && f.Op != "" {
			c.wire.mu.Lock()
			c.wire.frames = append(c.wire.frames, f)
			c.wire.mu.Unlock()
		}
		c.pending = c.pending[end+1:]
	}
	return n, err
}

func (c *wireConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return c.Conn.Close()
}

// dialCore opens an independent Core client (a replacement or foreign owner)
// and returns its local address, which names the connection in coreWire.
func dialCore(t *testing.T, svc *core.Service) (*core.Client, string) {
	t.Helper()
	var local string
	c, err := core.Dial(context.Background(), svc.Endpoint(), core.ClientOptions{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		raw, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err == nil {
			local = raw.LocalAddr().String()
		}
		return raw, err
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, local
}

// reclaimLog records the reclaim loop's attempts through the reclaimAttempted
// seam. When park names a child, the loop blocks in the hook after that
// child's first refusal until the test ends, so the test alone drives every
// later orphan-only attempt.
type reclaimLog struct {
	mu       sync.Mutex
	calls    []reclaimCall
	park     string
	parked   chan struct{}
	parkOnce sync.Once
	gate     chan struct{}
}

type reclaimCall struct {
	id  string
	err error
}

// newReclaimLog installs fast backoff and the attempt hook. It must run
// before any displacement can start a reclaim loop, and after fixture so its
// gate release runs before the fixture's Close joins the loop.
func newReclaimLog(t *testing.T, h *Hub, park string) *reclaimLog {
	l := &reclaimLog{park: park, parked: make(chan struct{}), gate: make(chan struct{})}
	h.reclaimInitial, h.reclaimCeiling = 5*time.Millisecond, 50*time.Millisecond
	h.reclaimAttempted = l.hook
	t.Cleanup(func() { close(l.gate) })
	return l
}

func (l *reclaimLog) hook(id string, err error) {
	l.mu.Lock()
	l.calls = append(l.calls, reclaimCall{id, err})
	l.mu.Unlock()
	if id == l.park && l.park != "" && isDetachedRefusal(err) {
		l.parkOnce.Do(func() { close(l.parked) })
		<-l.gate
	}
}

// counts returns the attempts for id that were refused as detached and that
// succeeded, plus the total.
func (l *reclaimLog) counts(id string) (refused, succeeded, total int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.calls {
		if c.id != id {
			continue
		}
		total++
		if c.err == nil {
			succeeded++
		} else if isDetachedRefusal(c.err) {
			refused++
		}
	}
	return
}

func (l *reclaimLog) waitRefusals(t *testing.T, id string, atLeast int) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("%d detached reclaim refusals of %s", atLeast, id), func() (bool, string) {
		refused, succeeded, total := l.counts(id)
		return refused >= atLeast, fmt.Sprintf("refused=%d succeeded=%d total=%d", refused, succeeded, total)
	})
}

func (l *reclaimLog) waitSuccess(t *testing.T, id string) {
	t.Helper()
	wstestutil.Wait(t, "reclaim loop reclaimed "+id, func() (bool, string) {
		refused, succeeded, total := l.counts(id)
		return succeeded > 0, fmt.Sprintf("refused=%d succeeded=%d total=%d", refused, succeeded, total)
	})
}

// censusScan runs the full census of the fixture generation. The fixture's
// synthetic record has no live PID, so Hub.Scan's discovery never lists it.
func censusScan(h *Hub, g *generation) {
	h.scanMu.Lock()
	defer h.scanMu.Unlock()
	h.scanRecords(context.Background(), []core.Discovered{{Record: g.record, Authenticated: true}}, "core", nil)
}

type reclaimState struct {
	retained, displaced, parked, exitSeen, acked, reclaiming bool
	owned, detached, status                                  uint64
	attachedClient                                           *core.Client
}

func reclaimStateOf(h *Hub, id string, e *entry) reclaimState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return reclaimState{
		retained: h.entries[id] == e, displaced: e.displaced, parked: e.reclaimParked, exitSeen: e.exitSeen,
		acked: e.status.Acked, reclaiming: e.generation.reclaiming[e.role],
		owned: e.ownedEpoch, detached: e.detachedEpoch, status: e.status.AttachmentEpoch, attachedClient: e.attachedClient,
	}
}

func waitDisplaced(t *testing.T, h *Hub, id string, e *entry) {
	t.Helper()
	wstestutil.Wait(t, id+" displaced", func() (bool, string) {
		st := reclaimStateOf(h, id, e)
		return st.displaced, fmt.Sprintf("%+v", st)
	})
}

func waitEntryRetired(t *testing.T, h *Hub, id string) {
	t.Helper()
	wstestutil.Wait(t, id+" retired after Ack", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.entries[id] == nil, "entry still retained"
	})
}

func requireDetached(t *testing.T, what string, err error) {
	t.Helper()
	var refused *core.Error
	if !errors.As(err, &refused) || refused.Code != "detached" {
		t.Fatalf("%s: want a detached refusal, got %v", what, err)
	}
}

func requireAcked(t *testing.T, svc *core.Service, raw string) {
	t.Helper()
	probe, _ := dialCore(t, svc)
	ctx, cancel := callContext(t)
	defer cancel()
	st, err := probe.Status(ctx, raw)
	if err != nil || !st.Acked || st.State != "exited" {
		t.Fatalf("Core inventory not acknowledged: %+v %v", st, err)
	}
}

func waitCoreExited(t *testing.T, probe *core.Client, raw string) {
	t.Helper()
	ctx, cancel := callContext(t)
	defer cancel()
	wstestutil.Wait(t, "Core reports the child exited", func() (bool, string) {
		st, err := probe.Status(ctx, raw)
		return err == nil && st.State == "exited", fmt.Sprintf("%+v %v", st, err)
	})
}

// displaceBy attaches the child from a foreign connection and waits until the
// hub settled the displacement.
func displaceBy(t *testing.T, h *Hub, foreign *core.Client, id string, e *entry) core.Fence {
	t.Helper()
	ctx, cancel := callContext(t)
	defer cancel()
	fence, err := foreign.Attach(ctx, e.raw, 0)
	if err != nil {
		t.Fatal(err)
	}
	waitDisplaced(t, h, id, e)
	return fence
}

// Ticket case 1: foreign attach -> detached frame -> refused reclaim ->
// foreign close -> the reclaim loop alone reclaims; Input and Stop succeed.
func TestOrphanReclaimLoopReclaimsAfterForeignOwnerCloses(t *testing.T) {
	wire := newCoreWire()
	h, svc, _, g, processes, _ := fixture(t, nil, wire.configure)
	log := newReclaimLog(t, h, "")
	id := reserve(t, h, g, "agent-worker")
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	spawned := reclaimStateOf(h, id, e).owned
	if spawned == 0 {
		t.Fatal("Spawn recorded no owned epoch")
	}
	foreign, local := dialCore(t, svc)
	ctx, cancel := callContext(t)
	defer cancel()
	fence, err := foreign.Attach(ctx, e.raw, 0)
	if err != nil {
		t.Fatal(err)
	}
	// No caller operation runs from here on: only the detached frame can
	// displace the entry and start the loop.
	log.waitRefusals(t, id, 1)
	st := reclaimStateOf(h, id, e)
	if !st.displaced || st.detached != spawned || st.owned != spawned || st.attachedClient != nil {
		t.Fatalf("detached frame not settled into displacement: %+v", st)
	}
	if _, succeeded, _ := log.counts(id); succeeded != 0 {
		t.Fatal("reclaim stole the child from a live foreign owner")
	}
	if _, err := foreign.Stdin(ctx, e.raw, fence.AttachmentEpoch, []byte("foreign\n"), false); err != nil {
		t.Fatalf("foreign owner lost the child to a refused reclaim: %v", err)
	}
	waitInput(t, p, "foreign\n")
	foreign.Close()
	wire.waitClosed(t, local)
	log.waitSuccess(t, id)
	st = reclaimStateOf(h, id, e)
	if st.displaced || st.owned <= fence.AttachmentEpoch || st.attachedClient == nil {
		t.Fatalf("reclaim did not restore ownership: %+v", st)
	}
	if err := h.Input(id, []byte("reclaimed\n"), false); err != nil {
		t.Fatalf("input after reclaim: %v", err)
	}
	waitInput(t, p, "foreign\nreclaimed\n")
	if err := h.Stop(id); err != nil {
		t.Fatalf("stop after reclaim: %v", err)
	}
	requireAcked(t, svc, e.raw)
	waitEntryRetired(t, h, id)
}

// Ticket case 2 (exec-jobs.db): an exec child that exits while a foreign
// connection owns it is settled in the hosted store after the loop reclaims
// it, and only then acknowledged in Core.
func TestOrphanReclaimSettlesExitedExecIntoHostedStore(t *testing.T) {
	var bound atomic.Pointer[execjob.Hosted]
	settled := make(chan struct{}, 16)
	hub, svc, _, g, processes, _ := fixture(t, func(d wsholder.Descriptor, e wsholder.Exit) error {
		if h := bound.Load(); h != nil {
			err := h.HolderGoneDurable(d, e)
			if err == nil {
				settled <- struct{}{}
			}
			return err
		}
		return errors.New("hosted exec store is not ready")
	})
	log := newReclaimLog(t, hub, "")
	hub.AddSink(recoverySink{&bound})
	id := reserve(t, hub, g, "exec")
	hub.mu.Lock()
	e := hub.entries[id]
	e.launch.Session = json.RawMessage(`{"kind":"exec","exec_id":"exec_orphan-reclaim-fixture"}`)
	hub.mu.Unlock()
	spawn(t, hub, id)
	p := <-processes
	if _, err := p.write.Write([]byte("before displacement\n")); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	store, err := execjob.OpenHostedStore(filepath.Join(state, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	row := execjob.HostedJobRow{ID: "exec_orphan-reclaim-fixture", Owner: "lead", HolderID: id, State: execjob.HostedRunning}
	if err = store.Put(row); err != nil {
		t.Fatal(err)
	}
	hosted, err := execjob.NewHosted(execjob.HostedOptions{Store: store, Holders: hub, Sessions: recoverySessions{}, ExitDir: filepath.Join(state, "exits")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hosted.Close() })
	bound.Store(hosted)
	// Disable filesystem rediscovery of the fixture's synthetic PID.
	hub.scanMu.Lock()
	hub.opts.Core = nil
	hub.scanMu.Unlock()
	hosted.Start() // replays the running holder's ring synchronously

	foreign, _ := dialCore(t, svc)
	displaceBy(t, hub, foreign, id, e)
	log.waitRefusals(t, id, 1)
	p.finish()
	waitCoreExited(t, foreign, e.raw)
	select {
	case <-settled:
		t.Fatal("exit settled while a foreign connection owned the child")
	default:
	}
	if view, _, err := hosted.Tail("lead", row.ID, 4096); err != nil || view.State == execjob.HostedExited {
		t.Fatalf("job ended before the exit was replayed: %+v %v", view, err)
	}
	// The loop keeps retrying until the service released the closed owner.
	foreign.Close()
	wstestutil.WaitSignal(t, "replayed exit durably settled", settled)
	wstestutil.WaitSignal(t, "exit Ack worker joined", e.workerDone)
	view, tail, err := hosted.Tail("lead", row.ID, 4096)
	if err != nil || view.State != execjob.HostedExited || view.ExitCode == nil || *view.ExitCode != 7 {
		t.Fatalf("terminal view=%+v err=%v", view, err)
	}
	if !strings.Contains(string(tail.Data), "before displacement\n") {
		t.Fatalf("tail=%q", tail.Data)
	}
	if _, succeeded, _ := log.counts(id); succeeded == 0 {
		t.Fatal("exit settled without an orphan reclaim")
	}
	requireAcked(t, svc, e.raw)
	waitEntryRetired(t, hub, id)
}

// Ticket case 2: the child exits while the foreign owner is still live; a
// census then reports it exited. That must neither drop the entry nor stop
// the reclaim loop: only the replayed exit frame settles it.
func TestOrphanReclaimSurvivesExitedCensusWhileForeignOwns(t *testing.T) {
	var exits atomic.Int32
	h, svc, _, g, processes, _ := fixture(t, func(wsholder.Descriptor, wsholder.Exit) error { exits.Add(1); return nil })
	log := newReclaimLog(t, h, "")
	events := &sink{}
	h.AddSink(events)
	id := reserve(t, h, g, "agent-worker")
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	foreign, _ := dialCore(t, svc)
	displaceBy(t, h, foreign, id, e)
	log.waitRefusals(t, id, 1)
	p.finish()
	waitCoreExited(t, foreign, e.raw)
	censusScan(h, g)
	st := reclaimStateOf(h, id, e)
	if !st.retained || !st.displaced || st.parked || !st.reclaiming || st.exitSeen || exits.Load() != 0 {
		t.Fatalf("exited census dropped the displaced entry from reclaim: %+v exits=%d", st, exits.Load())
	}
	refused, _, _ := log.counts(id)
	log.waitRefusals(t, id, refused+1)
	foreign.Close()
	log.waitSuccess(t, id)
	wstestutil.Wait(t, "replayed exit persisted", func() (bool, string) { return exits.Load() == 1, fmt.Sprint(exits.Load()) })
	requireAcked(t, svc, e.raw)
	waitEntryRetired(t, h, id)
	events.mu.Lock()
	defer events.mu.Unlock()
	n := 0
	for _, ev := range events.events {
		if ev.Event == "exit" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("exit events delivered %d times", n)
	}
}

// Ticket case 2 (durable-write retry): a failed OnExit after the reclaimed
// exit replay keeps Core unacknowledged until a retry succeeds.
func TestOrphanReclaimRetriesDurableExitBeforeAck(t *testing.T) {
	var allow atomic.Bool
	var attempts atomic.Int32
	h, svc, _, g, processes, _ := fixture(t, func(wsholder.Descriptor, wsholder.Exit) error {
		attempts.Add(1)
		if !allow.Load() {
			return errors.New("fixture durable write failed")
		}
		return nil
	})
	log := newReclaimLog(t, h, "")
	id := reserve(t, h, g, "lead")
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	foreign, _ := dialCore(t, svc)
	displaceBy(t, h, foreign, id, e)
	log.waitRefusals(t, id, 1)
	p.finish()
	waitCoreExited(t, foreign, e.raw)
	foreign.Close()
	log.waitSuccess(t, id)
	wstestutil.Wait(t, "failed persistence of the replayed exit", func() (bool, string) { return attempts.Load() > 0, "no persistence attempt" })
	probe, _ := dialCore(t, svc)
	ctx, cancel := callContext(t)
	defer cancel()
	if st, err := probe.Status(ctx, e.raw); err != nil || st.Acked {
		t.Fatalf("Ack preceded the durable write: %+v %v", st, err)
	}
	if st := reclaimStateOf(h, id, e); !st.retained || st.displaced || !st.exitSeen {
		t.Fatalf("unsettled exit not retained for retry: %+v", st)
	}
	allow.Store(true)
	h.List()
	requireAcked(t, svc, e.raw)
	waitEntryRetired(t, h, id)
}

// Ticket case 2 (retained-ring gap): output evicted from Core's ring while
// the hub was displaced is reported as a gap from the hub's cursor, followed
// by the exit.
func TestOrphanReclaimReplaysRetainedRingGap(t *testing.T) {
	h, svc, _, g, processes, _ := fixture(t, nil, func(o *core.Options) { o.Limits.OutputBytes = 1 })
	log := newReclaimLog(t, h, "")
	events := &sink{}
	h.AddSink(events)
	id := reserve(t, h, g, "agent-worker")
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	foreign, _ := dialCore(t, svc)
	displaceBy(t, h, foreign, id, e)
	log.waitRefusals(t, id, 1)
	h.mu.Lock()
	cursor := e.seq
	h.mu.Unlock()
	for _, line := range []string{"evicted-1\n", "evicted-2\n", "evicted-3\n"} {
		if _, err := p.write.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	p.finish()
	waitCoreExited(t, foreign, e.raw)
	foreign.Close()
	log.waitSuccess(t, id)
	requireAcked(t, svc, e.raw)
	waitEntryRetired(t, h, id)
	events.mu.Lock()
	defer events.mu.Unlock()
	var gap *wsholder.Event
	exitAfterGap := false
	for i := range events.events {
		ev := events.events[i]
		switch ev.Event {
		case "gap":
			if gap == nil {
				gap = &events.events[i]
			}
		case "exit":
			exitAfterGap = gap != nil
		}
	}
	if gap == nil || gap.From != cursor+1 || gap.To <= gap.From || !exitAfterGap {
		t.Fatalf("want gap from %d then exit, got %+v", cursor+1, events.events)
	}
}
