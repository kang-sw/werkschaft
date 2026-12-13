package holderhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRoleRuleAndLazyConnection(t *testing.T) {
	for _, session := range []string{"", "{}", `{"kind":"worker"}`, `{"kind":"lead"}`, `{"kind":"future"}`, `{"kind":"exec",`, "garbage", `{"kind":"exec"}`} {
		for _, kind := range []string{"core", "pty"} {
			want := harnessRole
			if session == `{"kind":"exec"}` && kind == "core" {
				want = execRole
			}
			if got := childRole(kind, json.RawMessage(session)); got != want {
				t.Fatalf("%s %q: %v want %v", kind, session, got, want)
			}
		}
	}
	h, _, harness, g, _, _ := fixture(t, nil)
	var dials atomic.Int32
	h.dialRole = func(ctx context.Context, ep core.Endpoint) (*core.Client, error) {
		dials.Add(1)
		return core.Dial(ctx, ep)
	}
	reserve(t, h, g, "worker")
	reserve(t, h, g, "lead")
	if dials.Load() != 0 {
		t.Fatal("harness admission dialed exec")
	}
	var wg sync.WaitGroup
	// roleClient uses the same guard as concurrent launch and census.
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			setup := h.beginSetup(g.record)
			c, err := h.roleClient(context.Background(), setup, execRole)
			h.endSetup(setup)
			if err != nil || c == harness {
				t.Errorf("exec client=%p err=%v", c, err)
			}
		}()
	}
	wg.Wait()
	if dials.Load() != 1 {
		t.Fatalf("exec dials=%d", dials.Load())
	}
	// A child's role is fixed even if a later status refresh has older metadata.
	h.mu.Lock()
	e := h.entries[h.rawIDs[g.record.ID+":1"]]
	if e != nil {
		e.updateStatusLocked(core.Status{Session: json.RawMessage(`{"kind":"exec"}`)})
	}
	h.mu.Unlock()
	if e == nil || e.role != harnessRole {
		t.Fatal("status changed admission role")
	}
}

func TestRoleConnectionIsolation(t *testing.T) {
	h, _, harness, g, processes, _ := fixture(t, nil)
	worker := reserve(t, h, g, "worker")
	execID := reserve(t, h, g, "exec")
	spawn(t, h, worker)
	wp := <-processes
	spawn(t, h, execID)
	ep := <-processes
	h.mu.Lock()
	execClient := g.clients[execRole]
	h.mu.Unlock()
	s := newGatedSink("")
	h.AddSink(s)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	// Deliberately stall the actual exec reply/event reader at event dispatch.
	// This is stronger than a stalled consumer, which the per-child queue isolates.
	execClient.SetEventHandler(func(ev core.Event) {
		if ev.Op == "output" {
			once.Do(func() { close(entered); <-release })
		}
		h.dispatchEvent(g, execClient, ev)
	})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	if _, err := ep.write.Write([]byte("exec stalled\n")); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "exec connection reader blocked", entered)
	if _, err := h.Status(worker); err != nil {
		t.Fatal(err)
	}
	if err := h.Input(worker, []byte("worker input"), false); err != nil {
		t.Fatal(err)
	}
	waitInput(t, wp, "worker input")
	if _, err := wp.write.Write([]byte("worker live\n")); err != nil {
		t.Fatal(err)
	}
	s.waitOutput(t, "harness event while exec reader blocked", worker, "worker live\n")
	requireSharedConnection(t, h, g, harness)
	unblock()
	s.waitOutput(t, "exec reader released", execID, "exec stalled\n")
}

func TestRoleIndependentRecovery(t *testing.T) {
	for _, lost := range []connectionRole{execRole, harnessRole} {
		t.Run(fmt.Sprint(lost), func(t *testing.T) {
			h, svc, _, g, processes, _ := fixture(t, nil)
			entered, release := make(chan struct{}), make(chan struct{})
			var armed atomic.Bool
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			h.dialRole = func(ctx context.Context, ep core.Endpoint) (*core.Client, error) {
				if armed.Load() {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return core.Dial(ctx, ep)
			}
			// Discovery's fake PID is intentionally bypassed; recovery still exercises
			// scan's generation setup, adoption and per-role census.
			h.attachGeneration = func(ctx context.Context, _ core.Record) (*core.Client, error) { return core.Dial(ctx, svc.Endpoint()) }
			worker := reserve(t, h, g, "worker")
			execID := reserve(t, h, g, "exec")
			spawn(t, h, worker)
			wp := <-processes
			spawn(t, h, execID)
			ep := <-processes
			s := newGatedSink("")
			h.AddSink(s)
			ids := [roleCount]string{worker, execID}
			ps := [roleCount]*process{wp, ep}
			es := [roleCount]*entry{entryOf(h, worker), entryOf(h, execID)}
			epochs := [roleCount]uint64{epochOf(h, es[0]), epochOf(h, es[1])}
			h.mu.Lock()
			old := g.clients[lost]
			h.mu.Unlock()
			// Keep the normal scanner deterministic for the synthetic record.
			if lost == harnessRole {
				// Use a direct scanRecords fixture instead of Manager.Discover, whose
				// real process-identity checks correctly reject the synthetic PID.
				old.Close()
				h.scanMu.Lock()
				h.scanRecords(context.Background(), []core.Discovered{{Record: g.record, Authenticated: true}}, "core", nil)
				h.scanMu.Unlock()
			} else {
				armed.Store(true)
				old.Close()
				wstestutil.WaitSignal(t, "exec redial paused", entered)
			}
			if _, err := ps[lost].write.Write([]byte("during loss\n")); err != nil {
				t.Fatal(err)
			}
			unblock()
			wstestutil.Wait(t, "lost role reattached", func() (bool, string) {
				h.mu.Lock()
				defer h.mu.Unlock()
				return es[lost].status.AttachmentEpoch > epochs[lost] && !es[lost].needsReattach, fmt.Sprint(es[lost].status.AttachmentEpoch)
			})
			s.waitOutput(t, "reconnect output once", ids[lost], "during loss\n")
			sibling := harnessRole
			if lost == harnessRole {
				sibling = execRole
			}
			if got := epochOf(h, es[sibling]); got != epochs[sibling] {
				t.Fatalf("sibling epoch changed: %d -> %d", epochs[sibling], got)
			}
			if _, err := ps[sibling].write.Write([]byte("untouched\n")); err != nil {
				t.Fatal(err)
			}
			s.waitOutput(t, "sibling delivery untouched", ids[sibling], "untouched\n")
			if err := h.Input(ids[lost], []byte("recovered input"), false); err != nil {
				t.Fatal(err)
			}
			waitInput(t, ps[lost], "recovered input")
		})
	}
}

func TestRoleCensusAdoptionAndLegacyCompatibility(t *testing.T) {
	var shutdowns atomic.Int32
	h, svc, _, g, processes, _ := fixture(t, nil, func(o *core.Options) {
		o.Hooks.WrapConn = func(c net.Conn) net.Conn { return &shutdownCounterConn{Conn: c, count: &shutdowns} }
	})
	worker := reserve(t, h, g, "worker")
	execID := reserve(t, h, g, "exec")
	spawn(t, h, worker)
	<-processes
	spawn(t, h, execID)
	<-processes
	// The old hub relinquishes both connections without stopping the holder.
	record := g.record
	h.mu.Lock()
	slots := g.clients
	h.mu.Unlock()
	h.Close()
	for _, c := range slots {
		wstestutil.WaitSignal(t, "role closed by Close", c.Done())
	}
	legacy, err := core.Dial(context.Background(), svc.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	raw, err := legacy.Reserve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	st, err := legacy.Spawn(context.Background(), core.SpawnSpec{ChildID: raw, Kind: "worker", Session: json.RawMessage(`{"kind":"worker"}`), Argv: []string{"fixture"}, Cwd: t.TempDir(), Env: []string{}, Mode: "pipe"})
	if err != nil {
		t.Fatal(err)
	}
	lp := <-processes
	dir := t.TempDir()
	second := New(Options{Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(dir, "holders")})})
	defer second.Close()
	// Seams are set before any displacement can start a reclaim loop.
	reclaimed := make(chan struct{}, 1)
	second.reclaimInitial, second.reclaimCeiling = 5*time.Millisecond, 50*time.Millisecond
	second.reclaimAttempted = func(id string, err error) {
		if id == mapped(raw) && err == nil {
			select {
			case reclaimed <- struct{}{}:
			default:
			}
		}
	}
	c, err := core.Dial(context.Background(), svc.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	setup := second.beginSetup(record)
	second.adopt(record, c)
	second.census(context.Background(), setup, c)
	second.endSetup(setup)
	we, ee := entryOf(second, worker), entryOf(second, execID)
	second.mu.Lock()
	wc, ec := we.clientLocked(), ee.clientLocked()
	second.mu.Unlock()
	if wc == ec || wc != c || ec == nil {
		t.Fatal("census did not partition ownership")
	}
	for _, e := range []*entry{we, ee} {
		if err := second.Input(e.id, []byte("owned"), false); err != nil {
			t.Fatal(err)
		}
		wrong := wc
		if e.role == harnessRole {
			wrong = ec
		}
		_, err := wrong.Stdin(context.Background(), e.raw, epochOf(second, e), []byte("foreign"), false)
		var refusal *core.Error
		if !errors.As(err, &refusal) || refusal.Code != "detached" {
			t.Fatalf("cross-role write accepted: %v", err)
		}
	}
	// Explicit legacy Attach can reclaim its own child on unchanged v1 framing.
	fence, err := legacy.Attach(context.Background(), raw, 0)
	if err != nil {
		t.Fatal(err)
	}
	if fence.AttachmentEpoch <= st.AttachmentEpoch {
		t.Fatal("legacy attach kept epoch")
	}
	if _, err := legacy.Stdin(context.Background(), raw, fence.AttachmentEpoch, []byte("legacy"), false); err != nil {
		t.Fatal(err)
	}
	waitInput(t, lp, "legacy")
	legacyEvents := make(chan struct{}, 1)
	legacy.SetEventHandler(func(ev core.Event) {
		if ev.Op == "output" {
			legacyEvents <- struct{}{}
		}
	})
	if _, err := lp.write.Write([]byte("legacy output\n")); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "legacy event with dual-role hub active", legacyEvents)
	// The legacy client releases ownership before the Hub's full stop. The
	// displaced hub never steals from the live legacy connection; once that
	// connection closes, its reclaim loop claims the orphan.
	legacy.Close()
	wstestutil.WaitSignal(t, "orphan reclaimed after the legacy client closed", reclaimed)
	result, release := second.StopAllFenced()
	release()
	if len(result.Remaining) != 0 {
		t.Fatalf("stop remaining=%+v", result.Remaining)
	}
	if svc.State() == "accepting" {
		t.Fatal("generation not shut down")
	}
	for _, slot := range []*core.Client{wc, ec} {
		wstestutil.WaitSignal(t, "role closed after shutdown", slot.Done())
	}
	second.mu.Lock()
	retained := second.generations[record.ID] != nil
	second.mu.Unlock()
	if retained {
		t.Fatal("retired generation retained")
	}
	if got := shutdowns.Load(); got != 1 {
		t.Fatalf("shutdown requests=%d want 1", got)
	}
}

// Service transport reads one ordered byte stream per connection. Count complete
// inbound frames to prove StopAll sends one holder-wide shutdown, not one per slot.
type shutdownCounterConn struct {
	net.Conn
	pending []byte
	count   *atomic.Int32
}

func (c *shutdownCounterConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.pending = append(c.pending, b[:n]...)
	for {
		end := bytes.IndexByte(c.pending, '\n')
		if end < 0 {
			break
		}
		var req struct {
			Op string `json:"op"`
		}
		if json.Unmarshal(c.pending[:end], &req) == nil && req.Op == "shutdown" {
			c.count.Add(1)
		}
		c.pending = c.pending[end+1:]
	}
	return n, err
}

func TestRoleLaunchAdmissionAndPTY(t *testing.T) {
	h, _, _, _, _, _ := fixture(t, nil)
	var dials atomic.Int32
	h.dialRole = func(ctx context.Context, ep core.Endpoint) (*core.Client, error) {
		dials.Add(1)
		return core.Dial(ctx, ep)
	}
	for _, session := range []string{"", "{}", `{"kind":"worker"}`, `{"kind":"lead"}`, "garbage", `{"kind":"exec",`, `{"kind":"exec"}`} {
		id, err := h.LaunchWith(wsholder.LaunchSpec{Session: json.RawMessage(session)})
		if err != nil {
			t.Fatal(err)
		}
		e := entryOf(h, id)
		h.mu.Lock()
		role, c := e.role, e.clientLocked()
		h.mu.Unlock()
		if role != childRole("core", json.RawMessage(session)) || c == nil {
			t.Fatalf("%q role=%v client=%p", session, role, c)
		}
	}
	if dials.Load() != 1 {
		t.Fatalf("dial count=%d", dials.Load())
	}
	_, g, _ := installPTY(t, h, t.TempDir(), "4", core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
		p := newProcess()
		t.Cleanup(p.finish)
		return &ptyProcess{process: p}, nil
	}))
	id, err := h.Launch(json.RawMessage(`{"kind":"terminal"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pty", Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	h.Scan()
	h.mu.Lock()
	e := h.entries[id]
	correct := e.generation == g && e.role == harnessRole && g.clients[execRole] == nil
	h.mu.Unlock()
	if !correct || dials.Load() != 1 {
		t.Fatal("PTY opened exec connection")
	}
}

// A failed role-only recovery RPC must not leave the hub-wide discovery flag
// sticky after the same role's next census succeeds.
func TestRoleRecoveryClearsScopedUncertainty(t *testing.T) {
	h, _, harness, g, processes, _ := fixture(t, nil)
	worker := reserve(t, h, g, "worker")
	execID := reserve(t, h, g, "exec")
	spawn(t, h, worker)
	<-processes
	spawn(t, h, execID)
	<-processes
	ee := entryOf(h, execID)
	we := entryOf(h, worker)
	workerEpoch := epochOf(h, we)
	h.mu.Lock()
	ee.needsReattach = true
	ee.status.AttachmentEpoch = 0
	execClient := ee.clientLocked()
	h.mu.Unlock()
	setup := h.beginSetup(g.record)
	role := execRole
	unavailable, err := core.Dial(context.Background(), execClient.Endpoint())
	if err != nil {
		h.endSetup(setup)
		t.Fatal(err)
	}
	unavailable.Close()
	h.censusRole(context.Background(), setup, unavailable, &role)
	if !h.Snapshot().Incomplete {
		t.Fatal("detached exec was not incomplete")
	}
	h.censusRole(context.Background(), setup, execClient, &role)
	h.endSetup(setup)
	if h.Snapshot().Incomplete {
		t.Fatal("successful role recovery left sticky global uncertainty")
	}
	if epochOf(h, we) != workerEpoch {
		t.Fatal("role census replaced harness epoch")
	}
	requireSharedConnection(t, h, g, harness)
}
