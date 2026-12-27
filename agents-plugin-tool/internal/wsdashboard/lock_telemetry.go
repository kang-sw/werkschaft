package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// ErrLockTelemetryUnsupported means the daemon does not accept telemetry.
// Controllers may stop forwarding after this response from an older daemon.
var ErrLockTelemetryUnsupported = errors.New("lock telemetry unsupported")

// SendLockTelemetry relays a remote frame using the loopback machine bearer.
// A missing route is distinguishable so forwarding can degrade transparently.
func SendLockTelemetry(ctx context.Context, client *http.Client, ep Endpoint, body LockTelemetryBody) error {
	if ep.Port <= 0 {
		return fmt.Errorf("endpoint has no port")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL(ep, LockTelemetryPath), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == http.StatusNotFound {
		return ErrLockTelemetryUnsupported
	}
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("lock telemetry: status %d", resp.StatusCode)
	}
	return nil
}

func (d *Daemon) handleLockTelemetry(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		lockError(w, http.StatusMethodNotAllowed, "method_not_allowed", "")
		return
	}
	if !d.endpointBearer(r) {
		lockError(w, http.StatusUnauthorized, "unauthorized", "")
		return
	}
	if !localViewer(r) || r.Header.Get("Origin") != "" {
		lockError(w, http.StatusForbidden, "forbidden", "loopback machine caller required")
		return
	}
	var body LockTelemetryBody
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	if err := decoder.Decode(&body); err != nil {
		lockError(w, http.StatusBadRequest, "bad_json", "")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		lockError(w, http.StatusBadRequest, "bad_json", "")
		return
	}
	if body.Profile == "" {
		lockError(w, http.StatusBadRequest, "bad_profile", "")
		return
	}
	// Only configured remote hosts can allocate a ring. Never consult config
	// files or lock snapshots on this frequent machine-only path. Identity
	// evidence is handed to the RAM projector outside the metrics mutex.
	configured := false
	if profiles := d.lockProfiles.Load(); profiles != nil {
		for _, profile := range *profiles {
			if profile == body.Profile {
				configured = true
				break
			}
		}
	}
	if !configured {
		lockError(w, http.StatusNotFound, "unknown_profile", "")
		return
	}
	sample, ok := d.lockMetrics.ingestRemote(body)
	if !ok {
		lockError(w, http.StatusServiceUnavailable, "unavailable", "")
		return
	}
	d.observeLockTelemetry(body.Profile, body.Frame, sample, nil)
	w.WriteHeader(http.StatusNoContent)
}

// Only the current frame's decoded lanes travel beyond the metrics mutex.
// The manager replaces these maps on publication and never mutates them.
type lockLaneSample struct {
	lanes map[string]wslock.Snapshot
	at    time.Time
}

func (m *lockMetricsManager) ingestRemote(body LockTelemetryBody) (lockLaneSample, bool) {
	if m == nil {
		return lockLaneSample{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return lockLaneSample{}, false
	}
	return m.ingestRemoteLocked(body), true
}

// Both the machine ingestion route and the modal stream publish through this
// receive-time path. Identity handoff follows outside the metrics mutex;
// neither ingestion source performs filesystem I/O or a projection refresh.
func (m *lockMetricsManager) ingestRemoteLocked(body LockTelemetryBody) lockLaneSample {
	now := m.clock.now()
	h := m.hosts[body.Profile]
	if h == nil {
		h = &lockMetricsEntry{ring: wsostelemetry.NewRing(wsostelemetry.RingBucket, wsostelemetry.RingCapacity)}
		m.hosts[body.Profile] = h
	}
	s := body.Frame.Host
	// An omitted status retains the original additive frame's success default.
	if s.Status == "" {
		s.Status = lockHostOK
	}
	// The daemon's receive clock owns freshness and ring buckets. A reachable
	// transport does not imply the remote OS sampler produced usable counters.
	h.latest = wsostelemetry.HostSample{At: now, Status: s.Status, Disk: true,
		DiskUnavailableReason: s.DiskUnavailableReason}
	if s.Status == lockHostOK {
		h.latest.CPUPct, h.latest.MemPct = s.CPUPct, s.MemPct
		h.latest.MemUsedBytes, h.latest.MemTotalBytes = s.MemUsedBytes, s.MemTotalBytes
		h.latest.DiskReadBps, h.latest.DiskWriteBps = s.DiskReadBps, s.DiskWriteBps
		h.ring.Put(wsostelemetry.SeriesPoint{TS: now.UnixMilli(), CPUPct: tenth(s.CPUPct),
			MemPct: tenth(s.MemPct), DiskReadBps: tenth(s.DiskReadBps), DiskWriteBps: tenth(s.DiskWriteBps)})
	}
	h.sampledAt, h.status, h.err = now, s.Status, ""
	// Every publication owns new maps: earlier modal answers may retain the old
	// ones. Only a full-host frame replaces all slots; piggyback upserts fresh ones.
	slots := make(map[string]lockMetricsSlot, len(h.slots)+len(body.Frame.Slots))
	received := make(map[string]time.Time, len(h.slots)+len(body.Frame.Slots))
	if body.Frame.Lanes == nil {
		for key, slot := range h.slots {
			at := h.slotReceivedAt[key]
			if lockMetricsFresh(at, now) {
				slots[key], received[key] = slot, at
			}
		}
	}
	for _, slot := range body.Frame.Slots {
		key := slot.Lane
		if slot.Capacity > 1 {
			idx := slot.Slot
			if len(slot.Slots) > 0 {
				idx = slot.Slots[0]
			}
			key = fmt.Sprintf("%s#%d", slot.Lane, idx)
		}
		// A capacity change may change a frame-derived key. Retain one latest
		// measurement per attempt even for piggyback upserts.
		for oldKey, oldSlot := range slots {
			if oldSlot.AttemptID == slot.Attempt {
				delete(slots, oldKey)
				delete(received, oldKey)
			}
		}
		slots[key] = lockMetricsSlot{AttemptID: slot.Attempt, CPUPct: tenth(slot.CPUPct), MemBytes: slot.MemBytes,
			IOReadBps: tenth(slot.IOReadBps), IOWriteBps: tenth(slot.IOWriteBps), Procs: slot.Procs,
			Breakaway: slot.Breakaway, UnavailableReason: slot.UnavailableReason}
		received[key] = now
	}
	h.slots, h.slotReceivedAt = slots, received
	// Lane snapshots belong to the modal stream and have their own clock. Worker
	// frames neither clear them nor extend their lifetime after that stream drops.
	var sample lockLaneSample
	if body.Frame.Lanes != nil {
		h.lanes, h.lanesAt = bytes.Clone(body.Frame.Lanes), now
		h.parsedLanes = nil
		var lanes map[string]wslock.Snapshot
		if json.Unmarshal(h.lanes, &lanes) == nil {
			h.parsedLanes = lanes
			sample = lockLaneSample{lanes: lanes, at: now}
		}
	}
	m.invalidateModalLocked()
	return sample
}

const lockMetricsRemoteFresh = wslockview.HostFreshness

func lockMetricsFresh(at, now time.Time) bool {
	age := now.Sub(at)
	return !at.IsZero() && age >= 0 && age <= lockMetricsRemoteFresh
}

// Fresh frames from either source take precedence over transport failures.
// Otherwise only stream state is live; ring history survives every failure.
func (m *lockMetricsManager) remoteHostLocked(profile string, now time.Time, window time.Duration) *lockMetricsHost {
	host := &lockMetricsHost{Status: lockHostUnavailable, Slots: map[string]lockMetricsSlot{}, Series: []wsostelemetry.SeriesPoint{}}
	if remote := m.remotes[profile]; remote != nil {
		switch remote.status {
		case lockHostConnecting, lockHostError, lockHostUnavailable:
			host.Status, host.Error = remote.status, remote.err
		}
	}
	entry := m.hosts[profile]
	if entry == nil {
		return host
	}
	host.Series = entry.ring.Window(now, window, wsostelemetry.SeriesMaxPoints)
	for i := range host.Series {
		point := &host.Series[i]
		point.CPUPct, point.MemPct = tenth(point.CPUPct), tenth(point.MemPct)
		point.DiskReadBps, point.DiskWriteBps = tenth(point.DiskReadBps), tenth(point.DiskWriteBps)
	}
	if !lockMetricsFresh(entry.sampledAt, now) {
		return host
	}
	s, at := entry.latest, entry.sampledAt
	host.Status, host.SampledAt, host.Error = s.Status, &at, ""
	host.CPUPct, host.MemPct = tenth(s.CPUPct), tenth(s.MemPct)
	host.MemUsedBytes, host.MemTotalBytes = s.MemUsedBytes, s.MemTotalBytes
	host.DiskReadBps, host.DiskWriteBps = tenth(s.DiskReadBps), tenth(s.DiskWriteBps)
	host.DiskUnavailableReason = s.DiskUnavailableReason
	for key, slot := range entry.slots {
		if lockMetricsFresh(entry.slotReceivedAt[key], now) {
			host.Slots[key] = slot
		}
	}
	return host
}

// Projected own attempts use the same primary slot as GET /api/locks. Frame
// capacity can be lower than the history-expanded lane capacity, so its key
// is only a fallback for unprojected/external work.
func normalizeRemoteMetricSlots(profile string, host *lockMetricsHost, active []lockTimelineItem) {
	keys := map[string]string{}
	for _, item := range active {
		if item.HostID == profile {
			keys[item.AttemptID] = item.Slot
		}
	}
	slots := make(map[string]lockMetricsSlot, len(host.Slots))
	for key, slot := range host.Slots {
		if _, projected := keys[slot.AttemptID]; !projected {
			slots[key] = slot
		}
	}
	for _, slot := range host.Slots {
		if key, projected := keys[slot.AttemptID]; projected {
			slots[key] = slot
		}
	}
	host.Slots = slots
}
