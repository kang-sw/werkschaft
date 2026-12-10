package wslock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// A single controller drives fake peers through publication events. The peer
// cache supplies fake OS domains while the production reader loads real records.
type elasticFixture struct {
	t       *testing.T
	l       *Lock
	now     time.Time
	sampler *elasticTestSampler
	opens   int
	peers   []*Lease
}

func newElasticFixture(t *testing.T) *elasticFixture {
	t.Helper()
	f := &elasticFixture{t: t, now: time.Unix(1000, 0), sampler: &elasticTestSampler{read: elasticOK}}
	f.l = testLock(t, t.TempDir(), Options{Clock: func() time.Time { return f.now }, HostSampler: func() wsostelemetry.Sampler { f.opens++; return f.sampler }})
	t.Cleanup(func() {
		for _, p := range f.peers {
			if err := p.finish(); err != nil {
				t.Error(err)
			}
		}
	})
	return f
}
func elasticOpts() AcquireOptions {
	return AcquireOptions{Capacity: 6, BaseSlots: 2, Elastic: &EffectiveElastic{MaxSlots: 6, SampleWindow: 10 * time.Second, Cooldown: 20 * time.Second, MinFreeCPUPct: 40, MinFreeRAMGB: 16}}
}
func (f *elasticFixture) peer(ticket uint64, slot int, at int64, phase string) *Lease {
	f.t.Helper()
	d := newFake(f.l)
	a := &Lease{Capacity: 6, BaseSlots: 2, Slot: slot, Slots: []int{slot}, AcquiredAt: at, Tier: TierBase, Priority: PriorityNormal, lock: f.l, domain: d, entry: entry{boot: f.l.boot, id: d.identity.Domain, ticket: ticket}}
	if err := a.publish(phase); err != nil {
		f.t.Fatal(err)
	}
	f.l.peers[a.entry.id] = &peer{identity: d.identity, domain: d}
	f.peers = append(f.peers, a)
	return a
}
func (f *elasticFixture) acquire(ctx context.Context, opts AcquireOptions) (*Lease, error) {
	f.t.Helper()
	d := newFake(f.l)
	a, err := f.l.AcquireWithOptions(ctx, d, opts)
	if err == nil {
		f.t.Cleanup(func() {
			d.empty = true
			if err := a.Release(); err != nil {
				f.t.Error(err)
			}
		})
	}
	return a, err
}
func (f *elasticFixture) fields(id, phase string) map[string]json.RawMessage {
	f.t.Helper()
	entries, err := f.l.list()
	if err != nil {
		f.t.Fatal(err)
	}
	for _, e := range entries {
		if e.id == id && e.phase == phase {
			reader, err := openReadFile(filepath.Join(f.l.dir, e.name))
			if err != nil {
				f.t.Fatal(err)
			}
			b, readErr := io.ReadAll(reader)
			closeErr := reader.Close()
			if err = errors.Join(readErr, closeErr); err != nil {
				f.t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err = json.Unmarshal(b, &fields); err != nil {
				f.t.Fatal(err)
			}
			return fields
		}
	}
	f.t.Fatalf("missing %s/%s", id, phase)
	return nil
}
func TestElasticNormalization(t *testing.T) {
	for _, tc := range []struct {
		base, capacity, want int
		elastic, keep        bool
	}{
		{0, 6, 1, true, true}, {9, 6, 6, true, false}, {2, 2, 2, true, false}, {2, 6, 6, false, false}, {-1, 0, 1, true, false}, {1, 100, 1, true, true},
	} {
		o := AcquireOptions{Capacity: tc.capacity, BaseSlots: tc.base}
		if tc.elastic {
			o.Elastic = &EffectiveElastic{}
		}
		n, err := o.normalized()
		if err != nil || n.BaseSlots != tc.want || (n.Elastic != nil) != tc.keep {
			t.Fatal(tc, n, err)
		}
	}
}
func TestElasticBaseAdmissionDoesNotSample(t *testing.T) {
	for _, elastic := range []bool{false, true} {
		t.Run(map[bool]string{false: "static", true: "elastic"}[elastic], func(t *testing.T) {
			f := newElasticFixture(t)
			o := elasticOpts()
			if !elastic {
				o.Elastic = nil
			}
			wantTier, wantJSONTier := "", ""
			if elastic {
				wantTier, wantJSONTier = TierBase, `"base"`
			}
			var waiting, held bool
			f.l.options.Event = func(e Event) {
				if e.Kind != "waiting" && e.Kind != "held" {
					return
				}
				fields := f.fields(e.Attempt, e.Kind)
				if e.Kind == "waiting" {
					waiting = true
					for _, key := range []string{"slot", "slots", "acquired_at", "tier"} {
						if _, ok := fields[key]; ok {
							t.Errorf("waiting has %s", key)
						}
					}
				} else {
					held = true
					if string(fields["acquired_at"]) != "1000000" || string(fields["tier"]) != wantJSONTier {
						t.Errorf("held fields=%v", fields)
					}
				}
			}
			a, err := f.acquire(testContext(t), o)
			wantBase := 2
			if !elastic {
				wantBase = 6
			}
			if err != nil || a.BaseSlots != wantBase || a.Tier != wantTier || a.AcquiredAt != f.now.UnixMilli() || f.opens != 0 || !waiting || !held {
				t.Fatal(a, err, f.opens, waiting, held)
			}
		})
	}
}
func TestElasticGuardAdmissionAndRejections(t *testing.T) {
	for _, kind := range []string{"pass", "cooldown", "cpu", "ram", "warmup"} {
		t.Run(kind, func(t *testing.T) {
			f := newElasticFixture(t)
			o := elasticOpts()
			at := f.now.Add(-time.Minute).UnixMilli()
			if kind == "cooldown" {
				at = f.now.UnixMilli()
			}
			f.peer(1, 0, at, "held")
			f.peer(2, 1, at, "held")
			if kind == "cpu" || kind == "ram" {
				f.sampler.read = func(now time.Time) wsostelemetry.HostSample {
					p := elasticOK(now)
					if kind == "cpu" {
						p.CPUPct = 61
					} else {
						p.MemUsedBytes = 49 << 30
					}
					return p
				}
			}
			ctx, cancel := context.WithCancel(testContext(t))
			defer cancel()
			blocked := 0
			f.l.options.Event = func(e Event) {
				if e.Kind == "Blocked" {
					blocked++
					if kind == "warmup" {
						cancel()
						return
					}
					if blocked >= 3 && kind != "pass" {
						cancel()
						return
					}
					f.now = f.now.Add(500 * time.Millisecond)
				}
			}
			a, err := f.acquire(ctx, o)
			if kind == "pass" {
				if err != nil || a.Slot != 2 || a.Capacity != 6 || a.BaseSlots != 2 || a.Tier != TierElastic || !a.guardPath {
					t.Fatal(a, err)
				}
				// Also proves len(slots)+count is checked against max, not base capacity.
				fields := f.fields(a.entry.id, "held")
				if string(fields["tier"]) != `"elastic"` || string(fields["acquired_at"]) != "1001000" {
					t.Fatal(fields)
				}
			} else if !errors.Is(err, context.Canceled) {
				t.Fatal("guard admitted", a, err)
			}
			if f.opens != 1 {
				t.Fatal("sampler opens", f.opens)
			}
			// fakeDomain has no held QoS capability, including on Windows.
			if f.sampler.closes != 1 {
				t.Fatal("sampler closes", f.sampler.closes)
			}
			if a != nil {
				a.domain.(*fakeDomain).empty = true
				if err := a.Release(); err != nil {
					t.Fatal(err)
				}
				if err := a.Release(); err != nil {
					t.Fatal(err)
				}
				if f.sampler.closes != 1 {
					t.Fatal("close must happen exactly once", f.sampler.closes)
				}
			}
		})
	}
}
func TestElasticLegacyCooldownIgnoresHeartbeat(t *testing.T) {
	f := newElasticFixture(t)
	o := elasticOpts()
	a := f.peer(1, 0, 0, "held")
	b := f.peer(2, 1, 0, "held")
	blocked := 0
	f.l.options.Event = func(e Event) {
		if e.Kind == "Blocked" {
			blocked++
			f.now = f.now.Add(500 * time.Millisecond)
			for _, p := range []*Lease{a, b} {
				if err := touchFile(p.file); err != nil {
					t.Error(err)
				}
			}
		}
	}
	got, err := f.acquire(testContext(t), o)
	if err != nil || got.Slot != 2 || blocked != 2 {
		t.Fatal(got, err, blocked)
	}
	for _, p := range []*Lease{a, b} {
		peer, err := f.l.loadPeer(p.entry)
		if err != nil || peer.metadata().AcquiredAt != 0 {
			t.Fatal(peer, err)
		}
	}
}
func TestElasticCooldownWithdrawalWaitsForNextScan(t *testing.T) {
	f := newElasticFixture(t)
	o := elasticOpts()
	old := f.now.Add(-time.Minute).UnixMilli()
	f.peer(1, 0, old, "held")
	f.peer(2, 1, old, "held")
	var competingID string
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	claims, withdrawals, scansAfter := 0, 0, 0
	f.l.options.Event = func(e Event) {
		switch e.Kind {
		case "Blocked":
			if withdrawals > 0 {
				scansAfter++
				cancel()
			} else if claims == 0 {
				f.now = f.now.Add(500 * time.Millisecond)
			}
		case "held":
			claims++
			if claims == 1 {
				// A smaller-ticket tentative holder on a different slot appears after
				// our guard decision. Its fresh stamp must serialize both claims.
				// Ticket 3 is smaller than this normal-band contender's ticket.
				// A different free slot keeps ordinary overlap checks clean.
				d := newFake(f.l)
				competingID = d.identity.Domain
				p := &Lease{Capacity: 6, Slot: 3, Slots: []int{3}, AcquiredAt: f.now.UnixMilli(), Tier: TierElastic,
					lock: f.l, domain: d, entry: entry{boot: f.l.boot, id: competingID, ticket: 3}}
				if err := p.publish("held"); err != nil {
					t.Error(err)
				}
				f.l.peers[competingID] = &peer{identity: d.identity, domain: d}
				f.peers = append(f.peers, p)
			}
		case "waiting":
			fields := f.fields(e.Attempt, "waiting")
			if _, ok := fields["acquired_at"]; ok {
				t.Error("withdrawal retained stamp")
			}
			if claims > 0 {
				withdrawals++
			}
		}
	}
	// Avoid observing the synthetic peer's publication as our own event.
	event := f.l.options.Event
	f.l.options.Event = func(e Event) {
		if e.Attempt != competingID {
			event(e)
		}
	}
	a, err := f.acquire(ctx, o)
	if !errors.Is(err, context.Canceled) || a != nil || claims != 1 || withdrawals != 1 || scansAfter != 1 {
		t.Fatal(a, err, claims, withdrawals, scansAfter)
	}
	if f.opens != 1 || f.sampler.closes != 1 {
		t.Fatal(f.opens, f.sampler.closes)
	}
}
func TestElasticHeadOnlyAndFreedBaseSlotCooldown(t *testing.T) {
	f := newElasticFixture(t)
	o := elasticOpts()
	old := f.now.Add(-time.Minute).UnixMilli()
	zero := f.peer(1, 0, old, "held")
	for i, slot := range []int{2, 3, 4} {
		f.peer(uint64(i+2), slot, old, "held")
	}
	// A is ahead, waiting for headroom. B must never evaluate the guard.
	head := f.peer(5, 0, 0, "waiting")
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	scans := 0
	f.l.options.Event = func(e Event) {
		if e.Kind == "Blocked" {
			scans++
			if scans == 1 {
				if f.opens != 0 {
					t.Error("non-head opened sampler")
				}
				// A takes slot 1 via the guard, then holder 0 finishes. B sees an
				// available base index but still needs the guard and A's cooldown.
				head.Slot = 1
				head.Slots = []int{1}
				head.AcquiredAt = f.now.UnixMilli()
				head.Tier = TierBase
				if err := head.publish("held"); err != nil {
					t.Error(err)
				}
				// Remove holder zero from demand entirely.
				if err := zero.finish(); err != nil {
					t.Error(err)
				}
				f.peers = f.peers[1:]
			} else if scans < 5 {
				f.now = f.now.Add(500 * time.Millisecond)
			} else {
				cancel()
			}
		}
	}
	event := f.l.options.Event
	f.l.options.Event = func(e Event) {
		if e.Attempt != head.entry.id && e.Attempt != zero.entry.id {
			event(e)
		}
	}
	a, err := f.acquire(ctx, o)
	if !errors.Is(err, context.Canceled) || a != nil || scans != 5 || f.sampler.calls < 3 {
		t.Fatal(a, err, scans, f.sampler.calls)
	}
}
func TestElasticExclusiveClaimsMaxAndBlocksGuard(t *testing.T) {
	f := newElasticFixture(t)
	o := elasticOpts()
	o.Exclusive = true
	p := f.peer(1, 4, 0, "held")
	blocked := 0
	f.l.options.Event = func(e Event) {
		if e.Kind == "Blocked" {
			blocked++
			if err := p.finish(); err != nil {
				t.Error(err)
			}
			f.peers = nil
		}
	}
	a, err := f.acquire(testContext(t), o)
	if err != nil || !reflect.DeepEqual(a.Slots, []int{0, 1, 2, 3, 4, 5}) || a.Tier != TierBase || f.opens != 0 || blocked != 1 {
		t.Fatal(a, err, f.opens, blocked)
	}
	// A second fake controller sees an exclusive claim as all six slots.
	other := testLock(t, f.l.dir, Options{Clock: func() time.Time { return f.now }, HostSampler: func() wsostelemetry.Sampler { t.Error("exclusive holder bypassed"); return f.sampler }})
	other.peers[a.entry.id] = &peer{identity: a.domain.Identity(), domain: a.domain}
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	other.options.Event = func(e Event) {
		if e.Kind == "Blocked" {
			cancel()
		}
	}
	if _, err := other.AcquireWithOptions(ctx, newFake(other), elasticOpts()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestElasticGuardCanClaimBaseIndex(t *testing.T) {
	f := newElasticFixture(t)
	old := f.now.Add(-time.Minute).UnixMilli()
	for i, slot := range []int{0, 2, 3, 4} {
		f.peer(uint64(i+1), slot, old, "held")
	}
	f.l.options.Event = func(e Event) {
		if e.Kind == "Blocked" {
			f.now = f.now.Add(500 * time.Millisecond)
		}
	}
	a, err := f.acquire(testContext(t), elasticOpts())
	if err != nil || a.Slot != 1 || a.Tier != TierBase || !a.guardPath || f.opens != 1 {
		t.Fatal(a, err, f.opens)
	}
}

func TestElasticBaseRuleIgnoresGuardsAndGateCooldown(t *testing.T) {
	f := newElasticFixture(t)
	f.sampler.read = func(now time.Time) wsostelemetry.HostSample {
		return wsostelemetry.HostSample{At: now, Status: wsostelemetry.StatusUnavailable, CPUPct: 100}
	}
	p := f.peer(1, 0, f.now.UnixMilli(), "held")
	a, err := f.acquire(testContext(t), elasticOpts())
	if err != nil || a.Slot != 1 || a.guardPath || f.opens != 0 {
		t.Fatal(a, err, f.opens)
	}
	loaded, err := f.l.loadPeer(p.entry)
	if err != nil || loaded.metadata().AcquiredAt != f.now.UnixMilli() || loaded.metadata().Tier != TierBase {
		t.Fatal(loaded, err)
	}
}

func TestElasticShortWindowJitterAdmission(t *testing.T) {
	for _, seconds := range []float64{0.25, 0.5, 1} {
		t.Run(fmt.Sprint(seconds), func(t *testing.T) {
			f := newElasticFixture(t)
			cfg, notice := (Profile{Lanes: map[string]LaneProfile{"default": {MaxConcurrent: 2, Elastic: &ElasticProfile{MaxSlots: 6, SampleWindowSec: &seconds}}}}).EffectiveLane("default")
			if cfg.Elastic.SampleWindow != time.Second || (seconds < 1 && !strings.Contains(notice, "wslock: lane")) {
				t.Fatalf("config=%+v notice=%q", cfg.Elastic, notice)
			}
			o := elasticOpts()
			o.Elastic = cfg.Elastic
			at := f.now.Add(-time.Minute).UnixMilli()
			f.peer(1, 0, at, "held")
			f.peer(2, 1, at, "held")
			blocked := 0
			f.l.options.Event = func(e Event) {
				if e.Kind == "Blocked" {
					blocked++
					if blocked > 4 {
						t.Fatal("guard never warmed")
					}
					f.now = f.now.Add(time.Duration(510+blocked*17) * time.Millisecond)
				}
			}
			a, err := f.acquire(testContext(t), o)
			if err != nil || a.Tier != TierElastic || blocked != 2 {
				t.Fatalf("lease=%+v err=%v blocked=%d", a, err, blocked)
			}
		})
	}
}
