package wsdashboard

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

const (
	lockMetricsReuse  = time.Second
	lockMetricsIdle   = 60 * time.Second
	lockMetricsCoarse = 5 * time.Second
	lockMetricsFine   = 1500 * time.Millisecond
)

// The timer seam covers cadence changes and the exact modal idle deadline.
// Host handles remain open across idle periods and close only with the daemon.
type lockMetricsTimer interface {
	C() <-chan time.Time
	Reset(time.Duration) bool
	Stop() bool
}
type lockMetricsRealTimer struct{ *time.Timer }

func (t lockMetricsRealTimer) C() <-chan time.Time { return t.Timer.C }

type lockMetricsClock struct {
	now   func() time.Time
	timer func(time.Duration) lockMetricsTimer
}

func realLockMetricsClock() lockMetricsClock {
	return lockMetricsClock{time.Now, func(d time.Duration) lockMetricsTimer {
		return lockMetricsRealTimer{time.NewTimer(d)}
	}}
}

// Entries are host-neutral: a later remote source can allocate an entry and
// ring lazily, and publish status/errors without changing local ownership.
type lockMetricsEntry struct {
	ring           *wsostelemetry.Ring
	latest         wsostelemetry.HostSample
	sampledAt      time.Time
	status         string
	err            string
	slots          map[string]lockMetricsSlot
	slotReceivedAt map[string]time.Time
	lanesAt        time.Time
	lanes          json.RawMessage
	parsedLanes    map[string]wslock.Snapshot
}
type lockMetricsCacheKey struct {
	scope  string
	window time.Duration
}
type lockMetricsCached struct {
	at     time.Time
	answer lockMetricsResponse
}
type lockMetricsManager struct {
	mu             sync.Mutex
	sampler        wsostelemetry.Sampler
	clock          lockMetricsClock
	hosts          map[string]*lockMetricsEntry
	cache          map[lockMetricsCacheKey]lockMetricsCached
	deltas         *wsostelemetry.SlotDeltas
	modalAt        time.Time
	localSlotsAt   time.Time
	active         chan struct{}
	done           chan struct{}
	closed         bool
	remotes        map[string]*lockMetricsRemote
	remoteProfiles []string
	remoteWG       sync.WaitGroup
	// The instance-local adapter lets tests supply a projection and counters
	// without real lock processes, while retaining the actual lock view mapping.
	projection func(*wslockview.Projector) lockMetricsProjector
}

func newLockMetricsManager(s wsostelemetry.Sampler, c lockMetricsClock) *lockMetricsManager {
	return &lockMetricsManager{
		sampler: s, clock: c,
		hosts: map[string]*lockMetricsEntry{lockMetricsLocalHost: {
			ring:   wsostelemetry.NewRing(wsostelemetry.RingBucket, wsostelemetry.RingCapacity),
			status: lockHostUnavailable, slots: map[string]lockMetricsSlot{},
		}},
		remotes: make(map[string]*lockMetricsRemote),
		cache:   make(map[lockMetricsCacheKey]lockMetricsCached),
		deltas:  wsostelemetry.NewSlotDeltas(), active: make(chan struct{}, 1), done: make(chan struct{}),
	}
}

// cadenceLocked also evicts modal-only state. It is called before a request
// reactivates the modal, so an overdue poll cannot reuse old slot baselines.
func (m *lockMetricsManager) cadenceLocked(now time.Time) time.Duration {
	m.expireRemotesLocked(now)
	if m.modalAt.IsZero() {
		return lockMetricsCoarse
	}
	remaining := lockMetricsIdle - now.Sub(m.modalAt)
	if remaining <= 0 {
		m.modalAt = time.Time{}
		m.deltas.Reset()
		m.localSlotsAt = time.Time{}
		m.hosts[lockMetricsLocalHost].slots = map[string]lockMetricsSlot{}
		for key := range m.cache {
			if key.scope == lockMetricsScopeModal {
				delete(m.cache, key)
			}
		}
		return lockMetricsCoarse
	}
	return min(lockMetricsFine, remaining)
}

// run samples only the host. It never consults lock state or per-slot usage.
func (m *lockMetricsManager) run(stop <-chan struct{}) {
	defer close(m.done)
	defer m.close()
	timer := m.clock.timer(lockMetricsCoarse)
	defer timer.Stop()
	fine := false
	for {
		select {
		case <-stop:
			return
		case <-m.active:
			m.mu.Lock()
			delay := m.cadenceLocked(m.clock.now())
			m.mu.Unlock()
			if !fine && delay < lockMetricsCoarse {
				timer.Reset(delay)
				fine = true
			}
		case <-timer.C():
			// Check stop before starting another sample if shutdown and a tick race.
			select {
			case <-stop:
				return
			default:
			}
			m.mu.Lock()
			now := m.clock.now()
			delay := m.cadenceLocked(now)
			m.takeHostLocked(now, true)
			m.mu.Unlock()
			fine = delay < lockMetricsCoarse
			timer.Reset(delay)
		}
	}
}

func (m *lockMetricsManager) takeHostLocked(now time.Time, disk bool) wsostelemetry.HostSample {
	// Local OS measurements have their own reuse gate. Remote publications
	// and window-specific answer invalidations never bypass it, nor can an
	// adjacent background tick duplicate a modal measurement.
	if disk {
		h := m.hosts[lockMetricsLocalHost]
		age := now.Sub(h.sampledAt)
		if !h.sampledAt.IsZero() && age >= 0 && age < lockMetricsReuse {
			return h.latest
		}
	}
	s := m.sampler.Sample(now, disk)
	if disk {
		h := m.hosts[lockMetricsLocalHost]
		h.latest, h.sampledAt, h.status = s, now, s.Status
		h.ring.Put(wsostelemetry.SeriesPoint{TS: now.UnixMilli(), CPUPct: tenth(s.CPUPct),
			MemPct: tenth(s.MemPct), DiskReadBps: tenth(s.DiskReadBps), DiskWriteBps: tenth(s.DiskWriteBps)})
	}
	return s
}

// close fences HTTP sampling, cancels transports, and joins every remote
// worker without holding the mutex needed by a final callback or teardown.
func (m *lockMetricsManager) close() {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		for _, remote := range m.remotes {
			m.stopRemoteLocked(remote)
		}
		_ = m.sampler.Close()
	}
	m.mu.Unlock()
	m.remoteWG.Wait()
}
