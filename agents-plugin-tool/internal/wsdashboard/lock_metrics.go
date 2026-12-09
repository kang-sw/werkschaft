package wsdashboard

import (
	"net/http"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

type lockMetricsProjector interface {
	CachedState() (wslockview.State, error)
	Usage() []wslock.UsageReading
}

func (d *Daemon) handleLockMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Unlike the older locks and holders routes, this contract specifies 403.
	if !localViewer(r) {
		lockError(w, http.StatusForbidden, "forbidden", "")
		return
	}
	// Preserve handleLocks' GET cross-site and foreign-Origin status codes.
	if r.Method != http.MethodGet || crossSiteFetch(r) || r.Header.Get("Origin") != "" && !sameOrigin(r) {
		w.Header().Set("Allow", http.MethodGet)
		lockError(w, http.StatusMethodNotAllowed, "method_not_allowed", "")
		return
	}
	scope := r.URL.Query().Get("scope")
	if scope == "" {
		scope = lockMetricsScopePill
	}
	if scope != lockMetricsScopePill && scope != lockMetricsScopeModal {
		lockError(w, http.StatusBadRequest, "bad_scope", "")
		return
	}
	window, ok := wsostelemetry.ParseWindow(r.URL.Query().Get("window"))
	if !ok {
		lockError(w, http.StatusBadRequest, "bad_window", "")
		return
	}
	if d.lockMetrics == nil {
		lockError(w, http.StatusServiceUnavailable, "unavailable", "")
		return
	}
	writeJSON(w, http.StatusOK, d.lockMetrics.sample(d, scope, window))
}

func (m *lockMetricsManager) sample(d *Daemon, scope string, window time.Duration) lockMetricsResponse {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock.now()
	if m.closed {
		return lockMetricsResponse{CollectedAt: now, Scope: scope, Local: lockMetricsLocal{Status: lockHostUnavailable}}
	}
	key := lockMetricsCacheKey{scope: scope}
	if scope == lockMetricsScopeModal {
		m.cadenceLocked(now)
		key.window = window
		m.modalAt = now
		m.ensureRemotesLocked(d, now)
		// HTTP never waits for the loop; several tabs coalesce into one wake.
		select {
		case m.active <- struct{}{}:
		default:
		}
	}
	if cached, ok := m.cache[key]; ok && now.Sub(cached.at) >= 0 && now.Sub(cached.at) < lockMetricsReuse {
		return cached.answer
	}
	modal := scope == lockMetricsScopeModal
	s := m.takeHostLocked(now, modal)
	local := lockMetricsLocal{Status: s.Status, CPUPct: tenth(s.CPUPct),
		MemUsedBytes: s.MemUsedBytes, MemTotalBytes: s.MemTotalBytes, MemPct: tenth(s.MemPct)}
	answer := lockMetricsResponse{CollectedAt: now, Scope: scope, Local: local}
	if modal {
		answer.Local.DiskReadBps, answer.Local.DiskWriteBps = tenth(s.DiskReadBps), tenth(s.DiskWriteBps)
		answer.Local.DiskUnavailableReason = s.DiskUnavailableReason
		h := m.hosts[lockMetricsLocalHost]
		slots, active := m.slotsLocked(d, now)
		h.slots = slots
		at := h.sampledAt
		series := h.ring.Window(now, window, wsostelemetry.SeriesMaxPoints)
		for i := range series {
			point := &series[i]
			point.CPUPct, point.MemPct = tenth(point.CPUPct), tenth(point.MemPct)
			point.DiskReadBps, point.DiskWriteBps = tenth(point.DiskReadBps), tenth(point.DiskWriteBps)
		}
		answer.Hosts = map[string]*lockMetricsHost{lockMetricsLocalHost: {
			Status: h.status, SampledAt: &at, Error: h.err,
			CPUPct: answer.Local.CPUPct, MemUsedBytes: s.MemUsedBytes, MemTotalBytes: s.MemTotalBytes, MemPct: answer.Local.MemPct,
			DiskReadBps: answer.Local.DiskReadBps, DiskWriteBps: answer.Local.DiskWriteBps, DiskUnavailableReason: s.DiskUnavailableReason,
			Slots: h.slots, Series: series,
		}}
		if profiles := d.lockProfiles.Load(); profiles != nil {
			for _, profile := range *profiles {
				host := m.remoteHostLocked(profile, now, window)
				m.externalActiveLocked(profile, host, active, now)
				answer.Hosts[profile] = host
			}
		}
	}
	m.cache[key] = lockMetricsCached{at: now, answer: answer}
	return answer
}

func (m *lockMetricsManager) slotsLocked(d *Daemon, now time.Time) (map[string]lockMetricsSlot, []lockTimelineItem) {
	slots := map[string]lockMetricsSlot{}
	attempts := map[string]struct{}{}
	defer m.deltas.Retain(attempts)
	svc := d.LockService()
	if svc == nil {
		return slots, nil
	}
	p := svc.LockProjection()
	if p == nil {
		return slots, nil
	}
	var projection lockMetricsProjector = p
	if m.projection != nil {
		projection = m.projection(p)
	}
	// The open modal also polls GET /api/locks, which refreshes the cached
	// projection. Metrics must never refresh lock files while holding m.mu.
	state, err := projection.CachedState()
	view := d.locksView(state, err)
	items := map[string]lockTimelineItem{}
	for _, item := range view.Active {
		if item.HostID == lockMetricsLocalHost && (item.State == "running" || item.State == "holding") {
			attempts[item.AttemptID] = struct{}{}
			items[item.AttemptID] = item
			slots[item.Slot] = lockMetricsSlot{AttemptID: item.AttemptID, Breakaway: item.JobBreakaway, UnavailableReason: wslock.UsageNoHandle}
		}
	}
	if len(items) == 0 {
		return slots, view.Active
	}
	for _, reading := range projection.Usage() {
		item, ok := items[reading.Attempt]
		if !ok {
			continue
		}
		// A multi-slot attempt is accounted once, at its view-assigned primary
		// item.Slot, rather than duplicating its whole-process usage on every track.
		slot := lockMetricsSlot{AttemptID: item.AttemptID, MemBytes: reading.MemBytes,
			Procs: reading.Procs, Breakaway: reading.Breakaway || item.JobBreakaway, UnavailableReason: reading.Unavailable}
		cpu, read, write := m.deltas.Rates(reading.Attempt, now, reading.CPU, reading.ReadBytes, reading.WriteBytes)
		slot.CPUPct, slot.IOReadBps, slot.IOWriteBps = tenth(cpu), tenth(read), tenth(write)
		slots[item.Slot] = slot
	}
	return slots, view.Active
}
