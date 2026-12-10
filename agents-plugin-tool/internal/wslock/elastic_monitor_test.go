package wslock

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type qosFakeDomain struct {
	*fakeDomain
	mu       sync.Mutex
	plans    []elasticQoSPlan
	notices  []string
	applyErr error
	onEmpty  func()
}

func (d *qosFakeDomain) applyElasticQoS(plan elasticQoSPlan) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.plans = append(d.plans, plan)
	return d.applyErr
}
func (d *qosFakeDomain) recordElasticQoSNotice(msg string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.notices = append(d.notices, msg)
}
func (d *qosFakeDomain) Empty() (bool, error) {
	if d.onEmpty != nil {
		d.onEmpty()
	}
	return d.fakeDomain.Empty()
}
func (d *qosFakeDomain) snapshot() ([]elasticQoSPlan, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]elasticQoSPlan(nil), d.plans...), len(d.notices)
}

type qosTickFixture struct {
	ticks     chan time.Time
	processed chan struct{}
	stopped   chan struct{}
	starts    int
}

func newQoSTicks(l *Lock) *qosTickFixture {
	f := &qosTickFixture{ticks: make(chan time.Time, 1), processed: make(chan struct{}, 1), stopped: make(chan struct{})}
	l.options.elasticQoSTicks = func() (<-chan time.Time, func()) {
		f.starts++
		return f.ticks, func() { close(f.stopped) }
	}
	previous := l.options.Event
	l.options.Event = func(e Event) {
		if e.Kind == "ElasticQoSTick" {
			f.processed <- struct{}{}
		}
		if previous != nil {
			previous(e)
		}
	}
	return f
}
func (f *qosTickFixture) tick(t *testing.T) {
	t.Helper()
	f.ticks <- time.Time{}
	wstestutil.WaitSignal(t, "elastic QoS tick completed", f.processed)
}
func requireQoSPlans(t *testing.T, d *qosFakeDomain, cfg *EffectiveElastic, levels ...elasticQoSLevel) {
	t.Helper()
	want := make([]elasticQoSPlan, len(levels))
	for i, level := range levels {
		want[i] = planElasticQoS(level, cfg)
	}
	if got, _ := d.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("plans = %+v, want %+v", got, want)
	}
}

func TestElasticQoSMonitorInitialPromotionAndSamplerReuse(t *testing.T) {
	f := newElasticFixture(t)
	opts := elasticOpts()
	cfg := qosTestConfig()
	cfg.SampleWindow, cfg.Cooldown = opts.Elastic.SampleWindow, opts.Elastic.Cooldown
	cfg.MinFreeCPUPct, cfg.MinFreeRAMGB = 40, 16
	opts.Elastic = cfg
	p1 := f.peer(1, 0, 0, "held")
	p2 := f.peer(2, 1, 0, "held")
	f.l.options.Event = func(e Event) {
		if e.Kind == "Blocked" {
			f.now = f.now.Add(500 * time.Millisecond)
		}
	}
	ticks := newQoSTicks(f.l)
	d := &qosFakeDomain{fakeDomain: newFake(f.l), applyErr: errors.New("restricted Job")}
	a, err := f.l.AcquireWithOptions(testContext(t), d, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.empty = true; _ = a.Release() })
	// Initial QoS is visible before the acquisition returns, without a tick.
	requireQoSPlans(t, d, cfg, qosElastic)
	if ticks.starts != 1 || f.opens != 1 || f.sampler.closes != 0 {
		t.Fatal(ticks.starts, f.opens, f.sampler.closes)
	}
	f.sampler.read = func(at time.Time) wsostelemetry.HostSample {
		s := elasticOK(at)
		s.CPUPct = 90
		return s
	}
	before := f.l.CountFileIO()
	// Legacy heartbeat refreshes never change FIFO rank or reopen records.
	if err := touchFile(p1.file); err != nil {
		t.Fatal(err)
	}
	ticks.tick(t)
	ticks.tick(t)
	after := f.l.CountFileIO()
	if after.Opens != before.Opens || after.Reads != before.Reads {
		t.Fatalf("unchanged generation reopened records: before=%+v after=%+v", before, after)
	}
	requireQoSPlans(t, d, cfg, qosElastic, qosBurstCap)
	// The earlier holder releases; a FIFO promotion clears HARD_CAP.
	if err := p1.finish(); err != nil {
		t.Fatal(err)
	}
	f.peers = f.peers[1:]
	calls := f.sampler.calls
	ticks.tick(t)
	requireQoSPlans(t, d, cfg, qosElastic, qosBurstCap, qosBase)
	if f.sampler.calls != calls || f.opens != 1 {
		t.Fatal("base holder sampled", f.sampler.calls, calls, f.opens)
	}
	// Waiting records and domains proven dead do not demote the holder.
	f.peer(0, 0, 0, "waiting")
	p2.domain.(*fakeDomain).empty = true
	ticks.tick(t)
	requireQoSPlans(t, d, cfg, qosElastic, qosBurstCap, qosBase)
	if _, notices := d.snapshot(); notices != 1 {
		t.Fatal("fail-open notice count", notices)
	}
	d.onEmpty = func() {
		select {
		case <-ticks.stopped:
		default:
			t.Error("Empty called before monitor stopped")
		}
	}
	d.empty = true
	if err := a.Release(); err != nil {
		t.Fatal(err)
	}
	if err := a.Release(); err != nil {
		t.Fatal(err)
	}
	if f.sampler.closes != 1 {
		t.Fatal("sampler close count", f.sampler.closes)
	}
	// Joined goroutine + stopped ticker prove a queued post-release tick cannot run.
	<-a.qosDone
	ticks.ticks <- time.Time{}
	if f.sampler.calls != calls {
		t.Fatal("tick after Release sampled")
	}
}

func TestElasticQoSMonitorLazySamplerAndCancel(t *testing.T) {
	f := newElasticFixture(t)
	ticks := newQoSTicks(f.l)
	opts := elasticOpts()
	opts.Elastic = qosTestConfig()
	d := &qosFakeDomain{fakeDomain: newFake(f.l)}
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	a, err := f.l.AcquireWithOptions(ctx, d, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.empty = true; _ = a.Release() })
	requireQoSPlans(t, d, opts.Elastic, qosBase)
	ticks.tick(t)
	if f.opens != 0 {
		t.Fatal("base opened sampler", f.opens)
	}
	// Older holders become visible; the base holder moves to the elastic set.
	f.peer(1, 1, 0, "held")
	f.peer(2, 2, 0, "held")
	ticks.tick(t)
	ticks.tick(t)
	if f.opens != 1 {
		t.Fatal("sampler must open exactly once", f.opens)
	}
	requireQoSPlans(t, d, opts.Elastic, qosBase, qosElastic)
	cancel()
	wstestutil.WaitSignal(t, "monitor stopped on context cancellation", a.qosDone)
	if f.sampler.closes != 1 {
		t.Fatal("cancel did not close sampler", f.sampler.closes)
	}
	d.empty = true
	if err := a.Release(); err != nil || f.sampler.closes != 1 {
		t.Fatal(err, f.sampler.closes)
	}
}

func TestElasticQoSMonitorStaticAndUnsupportedDomains(t *testing.T) {
	for _, static := range []bool{false, true} {
		t.Run(map[bool]string{false: "unsupported", true: "static"}[static], func(t *testing.T) {
			f := newElasticFixture(t)
			ticks := newQoSTicks(f.l)
			d := &qosFakeDomain{fakeDomain: newFake(f.l)}
			var domain Domain = d
			opts := elasticOpts()
			if static {
				opts.Elastic = nil
			} else {
				domain = d.fakeDomain
			}
			a, err := f.l.AcquireWithOptions(testContext(t), domain, opts)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { d.empty = true; _ = a.Release() })
			plans, _ := d.snapshot()
			if ticks.starts != 0 || f.opens != 0 || a.qosStop != nil || len(plans) != 0 {
				t.Fatal("inactive lane started QoS", ticks.starts, f.opens, plans)
			}
		})
	}
}
