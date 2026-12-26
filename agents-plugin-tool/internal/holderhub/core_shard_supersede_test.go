package holderhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type supersedeLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *supersedeLog) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(b)
}
func (l *supersedeLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// coreShardSupersedingHub models the next daemon boot. A hash other than the
// fixture Core's makes that Core an old-binary (superseded) generation.
func coreShardSupersedingHub(t *testing.T, f *coreShardFixture, boot, hash string, log *supersedeLog) *Hub {
	t.Helper()
	m, err := core.NewManager(core.EnsureOptions{CacheDir: f.root, Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: hash},
		PrepareLaunch: func(context.Context) (core.ExecutableIdentity, func(), error) {
			return core.ExecutableIdentity{}, nil, errors.New("fixture forbids subprocesses")
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	h := New(Options{Core: m, Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()}), Log: log})
	h.shardBoot = boot
	t.Cleanup(h.Close)
	return h
}

func supersedeTenant(t *testing.T, f *coreShardFixture) core.ShardTenant {
	t.Helper()
	inv := coreShardInventory(t, f.c)
	if len(inv.Tenants) != 1 {
		t.Fatalf("tenants=%+v", inv.Tenants)
	}
	return inv.Tenants[0]
}

// A previous-boot tenant with a live child on an old-hash Core is drained
// under its own boot, keeps the child attached, and the Core shuts down as
// soon as that child exits and is acknowledged, without any IdleGrace wait
// (the fixture IdleGrace is 48h and its clock never advances here).
func TestCoreShardSupersededTenantDrainThenPromptShutdown(t *testing.T) {
	f := newCoreShardFixture(t)
	oldBoot := "aaaabbbbccccdddd"
	f.h.shardBoot = oldBoot
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy", Profile: "work"})
	p := coreShardSpawn(t, f, f.h, id)
	f.h.Close()

	log := &supersedeLog{}
	h := coreShardSupersedingHub(t, f, "eeeeffff00001111", strings.Repeat("4", 64), log)
	h.CoreShardHost()
	h.Scan()
	if !h.HolderSuperseded(id) {
		t.Fatal("old-hash Core holder not reported superseded")
	}
	h.retireOtherHashes() // Synchronous pass; a racing background pass is serialized by scanMu.
	wstestutil.Wait(t, "superseded tenant drained", func() (bool, string) {
		_, drains := f.wire.snapshot()
		return len(drains) == 1 && supersedeTenant(t, f).State == "draining", fmt.Sprintf("drains=%+v", drains)
	})
	_, drains := f.wire.snapshot()
	d := drains[0]
	if d.DaemonBootNonce != oldBoot || d.DaemonBootNonce == h.shardBoot || d.Harness != "agy" || d.Slot != "" ||
		d.Profile == nil || *d.Profile != "work" || d.CredGen != 0 {
		t.Fatalf("drain=%+v, want tenant boot %s profile work CredGen 0", d, oldBoot)
	}
	tenant := supersedeTenant(t, f)
	if tenant.TenantID[:16] != oldBoot || len(tenant.Children) != 1 || tenant.Children[0].State != "running" {
		t.Fatalf("drain disturbed live child: %+v", tenant)
	}
	h.retireOtherHashes() // Barrier: a parked live generation takes no further pass.
	if f.wire.count("shutdown") != 0 || f.s.State() != "accepting" {
		t.Fatal("Core shut down while a child is live")
	}
	if _, drains := f.wire.snapshot(); len(drains) != 1 {
		t.Fatalf("draining tenant re-drained: %+v", drains)
	}
	h.mu.Lock()
	e := h.entries[id]
	attached := e != nil && e.generation != nil && e.generation.record.ID == f.s.Endpoint().ID
	h.mu.Unlock()
	if !attached {
		t.Fatal("live child detached by tenant drain")
	}

	p.finish()
	wstestutil.WaitSignal(t, "last child exit and Ack shut down superseded Core", f.s.Done())
	if f.wire.count("shutdown") != 1 || f.wire.count("ack") != 1 {
		t.Fatalf("shutdown=%d ack=%d", f.wire.count("shutdown"), f.wire.count("ack"))
	}
	if strings.Contains(log.String(), "tenant drain failed") {
		t.Fatalf("unexpected drain failure: %s", log.String())
	}
}

// A failed drain attempt must keep retryShardLocked backoff: the retry runs
// without any child lifecycle change, unlike the parked live disposition.
func TestCoreShardSupersededTenantDrainFailureRetries(t *testing.T) {
	for _, fault := range []string{"inventory", "drain"} {
		t.Run(fault, func(t *testing.T) {
			f := newCoreShardFixture(t)
			oldBoot := "aaaabbbbccccdddd"
			f.h.shardBoot = oldBoot
			id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "codex"})
			p := coreShardSpawn(t, f, f.h, id)
			f.h.Close()

			log := &supersedeLog{}
			h := coreShardSupersedingHub(t, f, "eeeeffff00001111", f.s.Endpoint().BinaryHash, log)
			h.CoreShardHost()
			h.Scan()
			h.mu.Lock()
			g := h.entries[id].generation
			h.mu.Unlock()
			if h.HolderSuperseded(id) {
				t.Fatal("expected-hash Core reported superseded before drain-only")
			}

			// The final correlated inventory reads one shard_inventory page
			// first; the drain helper's own page is the next one.
			op, nth := "shard_"+fault, int32(1)
			if fault == "inventory" {
				nth = 2
			}
			var seen, faults atomic.Int32
			f.wire.setReply(func(got string, b []byte) ([]byte, error) {
				if got != op || seen.Add(1) != nth {
					return b, nil
				}
				faults.Add(1)
				var rep struct {
					ID uint64 `json:"request_id"`
				}
				if err := json.Unmarshal(b, &rep); err != nil {
					return nil, err
				}
				return []byte(fmt.Sprintf("{\"request_id\":%d,\"ok\":false,\"error\":{\"code\":\"inventory_failed\",\"message\":\"injected %s fault\"}}\n", rep.ID, got)), nil
			})
			defer f.wire.setReply(nil)
			h.mu.Lock()
			h.drainOnly[g.record.ID] = true
			h.mu.Unlock()
			if !h.HolderSuperseded(id) {
				t.Fatal("drain-only Core holder not reported superseded")
			}
			h.retireOtherHashes()
			if faults.Load() != 1 || !strings.Contains(log.String(), "tenant drain failed") {
				t.Fatalf("fault=%d log=%q", faults.Load(), log.String())
			}
			// The retry timer, not a lifecycle event, drives the next attempt;
			// the original code would have parked (cancelRetry) here forever.
			wstestutil.Wait(t, "retried drain parks the live generation", func() (bool, string) {
				_, drains := f.wire.snapshot()
				h.mu.Lock()
				parked := g.shard.checked == g.shard.revision && g.shard.retry == nil && !g.retiring
				h.mu.Unlock()
				state := supersedeTenant(t, f).State
				return parked && state == "draining" && len(drains) == 1,
					fmt.Sprintf("parked=%v state=%s drains=%d", parked, state, len(drains))
			})
			if f.wire.count("shutdown") != 0 {
				t.Fatal("Core shut down while a child is live")
			}
			p.finish()
			wstestutil.WaitSignal(t, "superseded Core retired after last child", f.s.Done())
		})
	}
}

// Legacy (non-tenant-capable) Cores never receive tenant RPCs, even when a
// live child forces the live retirement disposition.
func TestCoreShardSupersededNonTenantCoreTakesNoTenantRPC(t *testing.T) {
	var f *coreShardFixture
	f = newCoreShardFixture(t, func(o *core.Options) {
		o.ShardAdapters = nil
		o.Starter = core.StartFunc(func(ctx context.Context, spec core.SpawnSpec) (core.Process, error) {
			return (&coreShardStarter{fixture: f}).Start(ctx, spec)
		})
	})
	if f.c.Supports(core.FeatureMultiTenantShards) {
		t.Fatal("legacy fixture advertises tenant capability")
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := f.h.drainSupersededCoreTenants(ctx, f.c); err != nil {
		t.Fatalf("non-capable drain=%v", err)
	}
	id := reserve(t, f.h, f.g, "worker")
	p := coreShardSpawn(t, f, f.h, id)
	f.h.mu.Lock()
	f.h.drainOnly[f.g.record.ID] = true
	f.h.mu.Unlock()
	f.h.retireOtherHashes() // Synchronous pass is the negative barrier.
	if f.wire.count("shutdown") != 0 {
		t.Fatal("Core shut down while a native child is live")
	}
	p.finish()
	wstestutil.WaitSignal(t, "legacy Core retired after native child", f.s.Done())
	if n, d := f.wire.count("shard_inventory"), f.wire.count("shard_drain"); n != 0 || d != 0 {
		t.Fatalf("legacy Core received tenant RPCs inventory=%d drain=%d", n, d)
	}
}

// syntheticHolder adds a holder on a synthetic generation to a Hub that never
// contacts it; both are removed before Close.
func syntheticHolder(t *testing.T, h *Hub, kind, hash string, drainOnly bool) string {
	t.Helper()
	g := &generation{record: core.Record{ID: strings.Repeat("9", 32), Kind: kind, BinaryHash: hash}}
	holder := "gp-synthetic"
	if kind == "core" {
		holder = "gc-synthetic"
	}
	h.mu.Lock()
	h.generations[g.record.ID] = g
	h.drainOnly[g.record.ID] = drainOnly
	h.entries[holder] = &entry{id: holder, generation: g}
	h.mu.Unlock()
	t.Cleanup(func() {
		h.mu.Lock()
		delete(h.entries, holder)
		delete(h.generations, g.record.ID)
		delete(h.drainOnly, g.record.ID)
		h.mu.Unlock()
	})
	return holder
}

func TestCoreShardHolderSuperseded(t *testing.T) {
	f := newCoreShardFixture(t)
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	if f.h.HolderSuperseded(id) {
		t.Fatal("expected-hash Core holder reported superseded")
	}
	if f.h.HolderSuperseded("gs-unknown") || f.h.HolderSuperseded("") {
		t.Fatal("unknown holder reported superseded")
	}
	f.h.mu.Lock()
	f.h.drainOnly[f.g.record.ID] = true
	f.h.mu.Unlock()
	if !f.h.HolderSuperseded(id) {
		t.Fatal("drain-only Core holder not reported superseded")
	}
	f.h.mu.Lock()
	delete(f.h.drainOnly, f.g.record.ID)
	f.h.mu.Unlock()

	pty := coreShardNewBoot(t, f, "eeeeffff00001111")
	if pty.HolderSuperseded(syntheticHolder(t, pty, "pty", strings.Repeat("8", 64), true)) {
		t.Fatal("non-Core holder reported superseded")
	}
	noCore := New(Options{Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()})})
	t.Cleanup(noCore.Close)
	if noCore.HolderSuperseded(syntheticHolder(t, noCore, "core", strings.Repeat("8", 64), false)) {
		t.Fatal("empty expected hash reported superseded")
	}
}

func TestCoreShardHolderCoreState(t *testing.T) {
	f := newCoreShardFixture(t)
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	hub := f.h
	check := func(holder string, known, superseded bool) {
		t.Helper()
		if k, s := hub.HolderCoreState(holder); k != known || s != superseded {
			t.Fatalf("HolderCoreState(%q)=(%v,%v), want (%v,%v)", holder, k, s, known, superseded)
		}
	}
	check("gs-unknown", false, false)
	check(id, true, false)
	f.h.mu.Lock()
	f.h.drainOnly[f.g.record.ID] = true
	f.h.mu.Unlock()
	check(id, true, true)

	// A non-Core entry, and a Core entry whose generation is no longer
	// current, are not known: a caller that must fail closed blocks on them.
	hub = coreShardNewBoot(t, f, "eeeeffff00001111")
	check(syntheticHolder(t, hub, "pty", strings.Repeat("8", 64), true), false, false)
	hub = coreShardNewBoot(t, f, "2222333344445555")
	old := syntheticHolder(t, hub, "core", strings.Repeat("8", 64), false)
	check(old, true, true)
	hub.mu.Lock()
	record := hub.entries[old].generation.record
	hub.generations[record.ID] = &generation{record: record}
	hub.mu.Unlock()
	check(old, false, false)
}
