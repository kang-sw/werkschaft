package wslock

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

type elasticQoSDomain interface {
	applyElasticQoS(elasticQoSPlan) error
	recordElasticQoSNotice(string)
}

// The ticker factory is private and replaceable by an event-driven test source.
type elasticQoSTicks func() (<-chan time.Time, func())

func newElasticQoSTicks() (<-chan time.Time, func()) {
	t := time.NewTicker(2 * time.Second)
	return t.C, t.Stop
}

func (a *Lease) qosRank() (int, error) {
	entries, err := a.lock.list()
	if err != nil {
		return 0, err
	}
	peers := make([]elasticQoSPeer, 0, len(entries))
	for _, e := range entries {
		if e.id == a.entry.id || e.phase == "waiting" {
			continue
		}
		p, err := a.lock.loadPeer(e)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if p.domain.Probe() != Dead {
			peers = append(peers, elasticQoSPeer{e, p.metadata().AcquiredAt})
		}
	}
	return elasticQoSRank(elasticQoSPeer{a.entry, a.AcquiredAt}, peers), nil
}

func (a *Lease) startElasticQoS(ctx context.Context) {
	if !keepSamplerWhileHeld(a) {
		return
	}
	d := a.domain.(elasticQoSDomain)
	var state elasticQoSState
	noticed := false
	notice := func(err error) {
		if err != nil && !noticed {
			noticed = true
			d.recordElasticQoSNotice(fmt.Sprintf("wslock: elastic Job QoS unavailable (%v); continuing fail-open", err))
		}
	}
	rank, err := a.qosRank()
	if err != nil {
		// A failed scan must not promote an unknown FIFO rank into the base set.
		rank = a.BaseSlots
		notice(err)
	}
	level := state.step(rank, a.BaseSlots, 0, false, a.elastic)
	notice(d.applyElasticQoS(planElasticQoS(level, a.elastic)))
	ticks := a.lock.options.elasticQoSTicks
	if ticks == nil {
		ticks = newElasticQoSTicks
	}
	ch, stopTicks := ticks()
	a.qosStop, a.qosDone = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(a.qosDone)
		defer a.closeSampler()
		defer stopTicks()
		for {
			select {
			case <-a.qosStop:
				return
			case <-ctx.Done():
				return
			case _, ok := <-ch:
				if !ok {
					return
				}
			}
			// Prefer stop over an already queued tick during teardown.
			select {
			case <-a.qosStop:
				return
			case <-ctx.Done():
				return
			default:
			}
			rank, err := a.qosRank()
			if err == nil {
				var cpu float64
				var cpuOK bool
				if rank >= a.BaseSlots {
					if a.sampler == nil {
						a.sampler = a.lock.options.HostSampler()
					}
					sample := a.sampler.Sample(a.lock.options.Clock(), false)
					cpu, cpuOK = sample.CPUPct, sample.Status == wsostelemetry.StatusOK
				}
				next := state.step(rank, a.BaseSlots, cpu, cpuOK, a.elastic)
				if next != level {
					level = next
					notice(d.applyElasticQoS(planElasticQoS(level, a.elastic)))
				}
			}
			a.lock.event("ElasticQoSTick", a.entry.id, a.domain.Identity())
		}
	}()
}

func (a *Lease) stopElasticQoS() {
	if a.qosStop == nil {
		return
	}
	a.qosStopOnce.Do(func() { close(a.qosStop) })
	<-a.qosDone
}
