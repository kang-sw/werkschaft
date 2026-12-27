package holderhub

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func (w *coreShardWire) setReply(fn func(string, []byte) ([]byte, error)) {
	w.mu.Lock()
	w.reply = fn
	w.mu.Unlock()
}
func (w *coreShardWire) count(op string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.requests[op]
}
func coreShardSpawn(t *testing.T, f *coreShardFixture, h *Hub, id string) *process {
	t.Helper()
	if _, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Cwd: f.root, Env: map[string]string{}, Mode: "pipe"}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.processes[len(f.processes)-1]
}
func coreShardExitCount(s *shardRecorderSink, id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, ev := range s.events {
		if ev.id == id && ev.event.Event == "exit" {
			n++
		}
	}
	return n
}

func TestCoreShardRestartScanPreservesIdentityAndOwner(t *testing.T) {
	f := newCoreShardFixture(t)
	f.h.shardBoot = "aaaabbbbccccdddd"
	ids := []string{
		coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"}),
		coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "codex"}),
	}
	ps := []*process{coreShardSpawn(t, f, f.h, ids[0]), coreShardSpawn(t, f, f.h, ids[1])}
	f.h.Close()
	h := coreShardNewBoot(t, f, "eeeeffff00001111")
	h.CoreShardHost() // Explicit selection; no production routing or live adapter.
	var persisted atomic.Int32
	h.opts.OnExit = func(d wsholder.Descriptor, _ wsholder.Exit) error {
		if d.ID != ids[0] {
			return errors.New("unexpected durable identity")
		}
		persisted.Add(1)
		return nil
	}
	sink := newShardRecorderSink()
	h.AddSink(sink)
	h.Scan()
	h.mu.Lock()
	if h.incomplete || len(h.generations) != 1 || len(h.entries) != 2 {
		t.Errorf("scan incomplete=%v generations=%d entries=%d", h.incomplete, len(h.generations), len(h.entries))
	}
	es := []*entry{h.entries[ids[0]], h.entries[ids[1]]}
	h.mu.Unlock()
	for _, e := range es {
		if e == nil {
			t.Fatal("restart changed gs- identity")
		}
	}
	h.mu.Lock()
	g := es[0].generation
	owner := es[0].attachedClient
	valid := es[0].coreShard && es[1].coreShard && es[1].generation == g &&
		g.record.ID == f.s.Endpoint().ID && owner != nil && es[1].attachedClient == owner &&
		g.clients[harnessRole] == owner && len(h.shards) == 0
	epochs := []uint64{es[0].status.AttachmentEpoch, es[1].status.AttachmentEpoch}
	h.mu.Unlock()
	if !valid {
		t.Fatal("restart created multiple physical/attachment owners")
	}
	attaches := f.wire.count("attach")
	h.Scan()
	h.mu.Lock()
	stable := es[0].status.AttachmentEpoch == epochs[0] && es[1].status.AttachmentEpoch == epochs[1]
	h.mu.Unlock()
	if !stable || f.wire.count("attach") != attaches {
		t.Fatal("repeat census stole an owned attachment")
	}
	if _, err := ps[1].write.Write([]byte("after-restart\n")); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "restarted tenant output", func() (bool, string) { got := sink.output(ids[1]); return got == "after-restart\n", got })
	ps[0].finish()
	wstestutil.Wait(t, "single recovered exit and Ack owner", func() (bool, string) {
		h.mu.Lock()
		retired := h.entries[ids[0]] == nil && es[0].status.Acked
		h.mu.Unlock()
		return retired, fmt.Sprintf("retired=%v durable=%d", retired, persisted.Load())
	})
	h.Scan() // A completed census is the barrier against duplicate replay.
	if persisted.Load() != 1 || coreShardExitCount(sink, ids[0]) != 1 || f.wire.count("ack") != 1 {
		t.Fatalf("durable=%d delivered=%d Ack=%d", persisted.Load(), coreShardExitCount(sink, ids[0]), f.wire.count("ack"))
	}
	pids := h.SharedProcessPIDs()
	seen := map[int]bool{}
	for _, pid := range pids {
		if seen[pid] {
			t.Fatalf("duplicate physical PID %d in %v", pid, pids)
		}
		seen[pid] = true
	}
	if len(pids) != 2 || !seen[g.record.PID] || !seen[4321] {
		t.Fatalf("physical PIDs=%v, want unique generation %d and active adapter 4321", pids, g.record.PID)
	}
}

// Split one real tenant across wire pages. Faults affect only inventory replies;
// authentication, reservation ownership and service state still come from Core.
func TestCoreShardPagedInventoryCorrelation(t *testing.T) {
	for _, fault := range []string{"complete", "missing-membership", "changed-key", "changed-status", "repeated-cursor", "missing-page"} {
		t.Run(fault, func(t *testing.T) {
			f := newCoreShardFixture(t)
			for i := 0; i < 2; i++ {
				coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
			}
			first := coreShardInventory(t, f.c).Tenants[0]
			cursor := first.TenantID + "/" + first.Children[0].ChildID
			var page atomic.Int32
			f.wire.setReply(func(op string, b []byte) ([]byte, error) {
				if op != "shard_inventory" {
					return b, nil
				}
				var rep struct {
					ID     uint64              `json:"request_id"`
					OK     bool                `json:"ok"`
					Result core.ShardInventory `json:"result"`
				}
				if err := json.Unmarshal(b, &rep); err != nil {
					return nil, err
				}
				if len(rep.Result.Tenants) != 1 || len(rep.Result.Tenants[0].Children) == 0 {
					return nil, errors.New("fixture inventory changed")
				}
				tenant := rep.Result.Tenants[0]
				if page.Add(1)%2 == 1 {
					tenant.Children = tenant.Children[:1]
					rep.Result.Tenants = []core.ShardTenant{tenant}
					rep.Result.Next = cursor
				} else {
					rep.Result.Tenants = []core.ShardTenant{tenant}
					rep.Result.Next = ""
					switch fault {
					case "missing-membership":
						rep.Result.Tenants = []core.ShardTenant{}
					case "changed-key":
						rep.Result.Tenants[0].Key.Profile = "changed"
					case "changed-status":
						rep.Result.Tenants[0].Children[0].State = "running"
					case "repeated-cursor":
						rep.Result.Next = cursor
					case "missing-page":
						return []byte(fmt.Sprintf("{\"request_id\":%d,\"ok\":false,\"error\":{\"code\":\"inventory_failed\",\"message\":\"injected missing page\"}}\n", rep.ID)), nil
					}
				}
				out, err := json.Marshal(rep)
				return append(out, '\n'), err
			})
			defer f.wire.setReply(nil)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			inv, members, err := correlatedCoreInventory(ctx, f.c)
			if fault == "complete" {
				if err != nil || len(inv.Children) != 2 || len(members) != 2 || page.Load() != 2 {
					t.Fatalf("correlation children=%d members=%d pages=%d err=%v", len(inv.Children), len(members), page.Load(), err)
				}
				if _, err := finalCoreShardInventory(ctx, f.c); !errors.Is(err, errInventoryReserved) {
					t.Fatalf("reserved final inventory=%v", err)
				}
				return
			}
			if err == nil || members != nil {
				t.Fatalf("partial membership published: %v %v", members, err)
			}
			if _, err := finalCoreShardInventory(ctx, f.c); !errors.Is(err, errCoreShardInventory) {
				t.Fatalf("uncertain final inventory=%v", err)
			}
			f.h.censusRole(ctx, f.g, f.g.clients[harnessRole], nil)
			f.h.mu.Lock()
			incomplete := f.h.incomplete && f.g.err != nil
			n := len(f.h.entries)
			f.h.mu.Unlock()
			if !incomplete || n != 2 || !f.h.ListForStartup(true).Incomplete {
				t.Fatalf("partial census incomplete=%v entries=%d", incomplete, n)
			}
			if f.wire.count("shutdown") != 0 || f.wire.count("ack") != 0 {
				t.Fatal("uncertain membership consumed or shut down work")
			}
		})
	}
}

func TestCoreShardCensusRejectsStaleGenerationAndAliasCollision(t *testing.T) {
	for _, fault := range []string{"stale-generation", "raw-alias", "public-id"} {
		t.Run(fault, func(t *testing.T) {
			f := newCoreShardFixture(t)
			id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
			coreShardSpawn(t, f, f.h, id)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			f.h.mu.Lock()
			e := f.h.entries[id]
			raw := e.raw
			switch fault {
			case "stale-generation":
				replacement := &generation{record: f.g.record}
				f.h.generations[f.g.record.ID] = replacement
			case "raw-alias":
				f.h.rawIDs[raw] = mappedKind("core", raw)
			case "public-id":
				e.raw = strings.Repeat("f", 32) + ":99"
			}
			f.h.mu.Unlock()
			if fault == "stale-generation" {
				inv, members, err := correlatedCoreInventory(ctx, f.c)
				if err != nil {
					t.Fatal(err)
				}
				if err := f.h.correlateCoreShardEntries(f.g, f.c, inv, members); !errors.Is(err, errCoreShardInventory) {
					t.Fatalf("stale correlation=%v", err)
				}
			} else {
				f.h.censusRole(ctx, f.g, f.g.clients[harnessRole], nil)
				f.h.mu.Lock()
				incomplete := f.h.incomplete && f.g.err != nil
				f.h.mu.Unlock()
				if !incomplete {
					t.Fatal("identity collision accepted")
				}
			}
			// Restore fixture ownership before teardown, retaining the original entry.
			f.h.mu.Lock()
			f.h.generations[f.g.record.ID] = f.g
			f.h.rawIDs[raw] = id
			e.raw = raw
			preserved := f.h.entries[id] == e && len(f.h.entries) == 1
			f.h.mu.Unlock()
			if !preserved || f.wire.count("ack") != 0 {
				t.Fatal("collision overwrote or consumed an owner")
			}
		})
	}
}

func TestCoreShardPagedCoreInventoryCannotProveAbsenceOnFailure(t *testing.T) {
	for _, fault := range []string{"complete", "missing-page", "changed-state", "repeated-cursor"} {
		t.Run(fault, func(t *testing.T) {
			f := newCoreShardFixture(t)
			for i := 0; i < 2; i++ {
				coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
			}
			var pages atomic.Int32
			f.wire.setReply(func(op string, b []byte) ([]byte, error) {
				if op != "list" {
					return b, nil
				}
				var rep struct {
					ID     uint64         `json:"request_id"`
					OK     bool           `json:"ok"`
					Result core.Inventory `json:"result"`
				}
				if err := json.Unmarshal(b, &rep); err != nil {
					return nil, err
				}
				if pages.Add(1)%2 == 1 {
					rep.Result.Children = rep.Result.Children[:1]
					rep.Result.Next = rep.Result.Children[0].ChildID
				} else {
					switch fault {
					case "missing-page":
						return []byte(fmt.Sprintf("{\"request_id\":%d,\"ok\":false,\"error\":{\"code\":\"inventory_failed\",\"message\":\"injected missing page\"}}\n", rep.ID)), nil
					case "changed-state":
						rep.Result.State = "draining"
					case "repeated-cursor":
						rep.Result.Next = "does-not-match-last-child"
					}
				}
				out, err := json.Marshal(rep)
				return append(out, '\n'), err
			})
			defer f.wire.setReply(nil)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			inv, members, err := correlatedCoreInventory(ctx, f.c)
			if fault == "complete" {
				if err != nil || len(inv.Children) != 2 || len(members) != 2 || pages.Load() != 2 {
					t.Fatalf("complete paged Core: children=%d members=%d pages=%d err=%v", len(inv.Children), len(members), pages.Load(), err)
				}
				return
			}
			if err == nil || members != nil {
				t.Fatalf("partial Core inventory published membership: %v %v", members, err)
			}
			if _, err := finalCoreShardInventory(ctx, f.c); !errors.Is(err, errCoreShardInventory) {
				t.Fatalf("partial Core retirement=%v", err)
			}
			f.h.censusRole(ctx, f.g, f.g.clients[harnessRole], nil)
			f.h.mu.Lock()
			incomplete := f.h.incomplete && f.g.err != nil
			f.h.mu.Unlock()
			if !incomplete || !f.h.ListForStartup(true).Incomplete || f.wire.count("shutdown") != 0 || f.wire.count("ack") != 0 {
				t.Fatal("partial Core pages became an absence or consumption proof")
			}
		})
	}
}
