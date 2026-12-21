package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Park a real retirement reply on its old socket, without stalling the current
// generation's transport. Arming after setup excludes Ensure's initial census.
type retirementReplyGate struct {
	net.Conn
	armed            *atomic.Bool
	stage            string
	entered, release chan struct{}
	once             *sync.Once
}

func (c *retirementReplyGate) Write(b []byte) (int, error) {
	var reply struct {
		Result map[string]json.RawMessage `json:"result"`
	}
	if json.Unmarshal(b, &reply) == nil && reply.Result[c.stage] != nil && c.armed.Load() {
		c.once.Do(func() { close(c.entered); <-c.release })
	}
	return c.Conn.Write(b)
}

func TestRetirementRPCDoesNotFenceCurrentAdmission(t *testing.T) {
	for _, stage := range []string{"children", "shutting_down"} {
		t.Run(stage, func(t *testing.T) {
			var armed atomic.Bool
			var once, releaseOnce sync.Once
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			h, oldSvc, _, old, _, _ := fixture(t, nil, func(o *core.Options) {
				o.Hooks.WrapConn = func(c net.Conn) net.Conn {
					return &retirementReplyGate{c, &armed, stage, entered, release, &once}
				}
			})
			// This old reservation must be refused locally after retirement claims it.
			oldID := reserve(t, h, old, "worker")
			var processes []*process
			_, current, _ := installGenerationWithOptions(t, h, t.TempDir(), "8", "core", core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
				p := newProcess()
				processes = append(processes, p)
				return p, nil
			}), nil)
			t.Cleanup(func() {
				for _, p := range processes {
					p.finish()
				}
			})
			done := make(chan struct{})
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "retirement joined", done) })
			armed.Store(true)
			go func() { defer close(done); h.retireOtherHashes() }()
			wstestutil.WaitSignal(t, "retirement reply parked", entered)
			_, spawnErr := h.Spawn(oldID, wsholder.SpawnSpec{})
			var draining *core.ErrHolderDraining
			if !errors.As(spawnErr, &draining) {
				t.Fatalf("retiring generation Spawn: %v, want ErrHolderDraining", spawnErr)
			}
			if errors.Is(spawnErr, wsholder.ErrStopping) {
				t.Fatalf("retiring generation Spawn conflated ErrStopping: %v", spawnErr)
			}
			id, err := h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
			if err != nil {
				t.Fatal(err)
			}
			if entryOf(h, id).generation != current {
				t.Fatal("selected old generation")
			}
			spawn(t, h, id)
			// Both RPCs finished while retirement is still blocked at the known gate.
			if oldSvc.State() == "closed" {
				t.Fatal("retirement escaped gate")
			}
			unblock()
			wstestutil.WaitSignal(t, "retirement completed", done)
			waitRetired(t, h, oldSvc, old)
		})
	}
}

// The first Spawn parks inside the holder Starter; a second Launch and Spawn
// on that same generation must complete before it is released.
func TestConcurrentAdmissionsPassParkedSpawn(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	h, _, _, _, _, _ := fixture(t, nil, func(o *core.Options) {
		o.Starter = core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
			p := newProcess()
			t.Cleanup(p.finish)
			if calls.Add(1) == 1 {
				close(entered)
				<-release
			}
			return p, nil
		})
	})
	id, err := h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var firstErr error
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "first Spawn joined", done) })
	go func() {
		defer close(done)
		_, firstErr = h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe"})
	}()
	wstestutil.WaitSignal(t, "first Spawn parked", entered)
	second, err := h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
	if err != nil {
		t.Fatal(err)
	}
	spawn(t, h, second)
	unblock()
	wstestutil.WaitSignal(t, "first Spawn completed", done)
	if firstErr != nil {
		t.Fatal(firstErr)
	}
}

func TestAdmissionFenceWaitsForSpawn(t *testing.T) {
	for _, closeHub := range []bool{false, true} {
		name := "Stop"
		if closeHub {
			name = "Close"
		}
		t.Run(name, func(t *testing.T) {
			entered, release, waiting := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var releaseOnce, waitOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			p := newProcess()
			t.Cleanup(p.finish)
			h, svc, _, _, _, _ := fixture(t, nil, func(o *core.Options) {
				o.Starter = core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
					close(entered)
					<-release
					return p, nil
				})
			})
			id, err := h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
			if err != nil {
				t.Fatal(err)
			}
			h.admissionWait = func() { waitOnce.Do(func() { close(waiting) }) }
			spawned, stopped := make(chan struct{}), make(chan struct{})
			var spawnErr error
			var result wsholder.StopAllResult
			t.Cleanup(func() {
				unblock()
				wstestutil.WaitSignal(t, "Spawn joined", spawned)
				wstestutil.WaitSignal(t, "fence joined", stopped)
			})
			go func() {
				defer close(spawned)
				_, spawnErr = h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe"})
			}()
			wstestutil.WaitSignal(t, "Spawn inside Starter", entered)
			go func() {
				defer close(stopped)
				if closeHub {
					h.Close()
				} else {
					var releaseFence func()
					result, releaseFence = h.StopAllFenced()
					releaseFence()
				}
			}()
			if closeHub {
				// Close aborts the in-flight Spawn RPC (context cancel + client
				// close) and then joins it: it returns while the holder-side
				// Starter is still blocked, with no admission left in flight.
				wstestutil.WaitSignal(t, "Close returned while the holder spawn is blocked", stopped)
				h.mu.Lock()
				busy := h.selecting
				for _, g := range h.generations {
					busy += g.inflight
				}
				h.mu.Unlock()
				if busy != 0 {
					t.Fatalf("Close returned with %d admissions in flight", busy)
				}
				wstestutil.WaitSignal(t, "aborted Spawn returned", spawned)
				if spawnErr == nil {
					t.Fatal("Spawn reported success although its holder reply never arrived")
				}
				if _, err := h.Spawn(id, wsholder.SpawnSpec{}); !errors.Is(err, wsholder.ErrStopping) {
					t.Fatalf("post-Close Spawn: %v", err)
				}
				if _, err := h.LaunchWith(wsholder.LaunchSpec{}); !errors.Is(err, wsholder.ErrStopping) {
					t.Fatalf("post-Close Launch: %v", err)
				}
				unblock()
				select {
				case <-p.done:
					t.Fatal("Close stopped admitted child")
				default:
				}
				return
			}
			wstestutil.WaitSignal(t, "fence waiting on admission", waiting)
			if _, err := h.Spawn(id, wsholder.SpawnSpec{}); !errors.Is(err, wsholder.ErrStopping) {
				t.Fatalf("post-fence Spawn: %v", err)
			}
			if _, err := h.LaunchWith(wsholder.LaunchSpec{}); !errors.Is(err, wsholder.ErrStopping) {
				t.Fatalf("post-fence Launch: %v", err)
			}
			if svc.State() != "accepting" {
				t.Fatal("shutdown passed admission wait")
			}
			unblock()
			wstestutil.WaitSignal(t, "Spawn completed before fence", spawned)
			wstestutil.WaitSignal(t, "fence completed", stopped)
			if spawnErr != nil {
				t.Fatal(spawnErr)
			}
			if len(result.Remaining) != 0 {
				t.Fatalf("survivors: %+v", result)
			}
			select {
			case <-p.done:
			default:
				t.Fatal("spawned child survived full Stop")
			}
			if len(h.List().Holders) != 0 {
				t.Fatal("reservation/child leaked")
			}
		})
	}
}

func TestRetirementSkipsInFlightOldAdmission(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	p := newProcess()
	t.Cleanup(p.finish)
	h, svc, _, g, _, _ := fixture(t, nil, func(o *core.Options) {
		o.Starter = core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) { close(entered); <-release; return p, nil })
	})
	id := reserve(t, h, g, "worker")
	expectedHash(t, h, "core", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	done := make(chan struct{})
	var err error
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "old Spawn joined", done) })
	go func() {
		defer close(done)
		_, err = h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe"})
	}()
	wstestutil.WaitSignal(t, "old admission parked", entered)
	h.retireOtherHashes()
	h.mu.Lock()
	retiring, busy := g.retiring, g.inflight
	h.mu.Unlock()
	if retiring || busy != 1 || svc.State() != "accepting" {
		t.Fatal("retirement crossed active admission")
	}
	unblock()
	wstestutil.WaitSignal(t, "old Spawn completed", done)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Stop(id); err != nil {
		t.Fatal(err)
	}
	waitRetired(t, h, svc, g)
}
