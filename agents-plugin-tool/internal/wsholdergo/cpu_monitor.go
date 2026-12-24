package wsholdergo

import (
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
)

// cpuMonitoredProcess is optional: virtual children must never sample or
// reprioritize their shared host. Resources are acquired lazily on the first
// tick. The borrowed sampler remains valid until Close. Demote must fence
// against root exit itself, including a race with Wait returning.
// CPUTimeAfterWait is an absolute lower bound, not an additional CPU delta.
type cpuMonitoredProcess interface {
	CPUResources() (cpubudget.Sampler, func() bool)
	CPUTimeAfterWait() time.Duration
}

type childCPUMonitor struct {
	stop chan struct{}
	done chan struct{}
}

func (s *Service) startCPUMonitor(c *child, p Process, enabled bool) *childCPUMonitor {
	resources, ok := p.(cpuMonitoredProcess)
	if !enabled || !ok {
		return nil
	}
	m := &childCPUMonitor{stop: make(chan struct{}), done: make(chan struct{})}
	clock := s.opts.Clock
	budget := cpubudget.NewMonitor(cpubudget.Config{}, clock.Now())
	// Arm before returning so a fake clock can drive the first tick causally.
	ticks := make(chan struct{}, 1)
	timer := clock.AfterFunc(time.Second, func() { ticks <- struct{}{} })
	go func() {
		defer close(m.done)
		defer func() { timer.Stop() }()
		var sampler cpubudget.Sampler
		var demote func() bool
		initialized, latched := false, false
		failures := 0
		publish := func(demoted bool) {
			latched = true
			a := &cpubudget.Advisory{CPUTime: budget.CPUTime(), Demoted: demoted}
			s.mu.Lock()
			c.cpuAdvisory = a
			if c.attachment != nil {
				c.attachment.cpuAdvisoryPending = true
				s.notifyChildLocked(c)
			}
			s.mu.Unlock()
		}
		for {
			select {
			case <-m.stop:
				// Wait has completed. No demotion is allowed on this path, and
				// final accounting is consumed before any ownership handle closes.
				if !latched {
					tripped := false
					if sampler != nil {
						if cpu, err := sampler.CPUTime(); err == nil {
							tripped = budget.Observe(clock.Now(), cpu)
						}
					}
					finalTrip := budget.FinishAt(clock.Now(), resources.CPUTimeAfterWait())
					if tripped || finalTrip {
						publish(false)
					}
				}
				return
			case <-ticks:
				// Prefer an already-requested stop to sampling or demotion.
				select {
				case <-m.stop:
					continue
				default:
				}
				if !latched && failures < 3 {
					if !initialized {
						sampler, demote = resources.CPUResources()
						initialized = true
					}
					if sampler != nil {
						cpu, err := sampler.CPUTime()
						if err != nil {
							failures++
						} else {
							failures = 0
							if budget.Observe(clock.Now(), cpu) {
								publish(demote != nil && demote())
							}
						}
					}
				}
				if !latched && sampler != nil && failures < 3 {
					timer = clock.AfterFunc(time.Second, func() { ticks <- struct{}{} })
				}
			}
		}
	}()
	return m
}

func (m *childCPUMonitor) finish() {
	if m != nil {
		close(m.stop)
		<-m.done
	}
}
