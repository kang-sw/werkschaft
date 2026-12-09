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
	// files, lock state, or the projector on this frequent machine-only path.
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
	if d.lockMetrics == nil || !d.lockMetrics.ingestRemote(body) {
		lockError(w, http.StatusServiceUnavailable, "unavailable", "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *lockMetricsManager) ingestRemote(body LockTelemetryBody) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	m.ingestRemoteLocked(body)
	return true
}

// Both the machine ingestion route and the modal stream publish through this
// receive-time path; neither source touches wakes, history, or the projector.
func (m *lockMetricsManager) ingestRemoteLocked(body LockTelemetryBody) {
	now := m.clock.now()
	h := m.hosts[body.Profile]
	if h == nil {
		h = &lockMetricsEntry{ring: wsostelemetry.NewRing(wsostelemetry.RingBucket, wsostelemetry.RingCapacity)}
		m.hosts[body.Profile] = h
	}
	s := body.Frame.Host
	// The daemon's receive clock owns both freshness and ring buckets. Remote
	// clock skew must not shift windows or fill the gaps between job spans.
	h.latest = wsostelemetry.HostSample{At: now, Status: lockHostOK,
		CPUPct: s.CPUPct, MemUsedBytes: s.MemUsedBytes, MemTotalBytes: s.MemTotalBytes, MemPct: s.MemPct,
		Disk: true, DiskReadBps: s.DiskReadBps, DiskWriteBps: s.DiskWriteBps, DiskUnavailableReason: s.DiskUnavailableReason}
	h.sampledAt, h.status, h.err = now, lockHostOK, ""
	h.ring.Put(wsostelemetry.SeriesPoint{TS: now.UnixMilli(), CPUPct: tenth(s.CPUPct),
		MemPct: tenth(s.MemPct), DiskReadBps: tenth(s.DiskReadBps), DiskWriteBps: tenth(s.DiskWriteBps)})
	h.slots = make(map[string]lockMetricsSlot, len(body.Frame.Slots))
	for _, slot := range body.Frame.Slots {
		key := slot.Lane
		if slot.Capacity > 1 {
			idx := slot.Slot
			if len(slot.Slots) > 0 {
				idx = slot.Slots[0]
			}
			key = fmt.Sprintf("%s#%d", slot.Lane, idx)
		}
		h.slots[key] = lockMetricsSlot{AttemptID: slot.Attempt, CPUPct: tenth(slot.CPUPct), MemBytes: slot.MemBytes,
			IOReadBps: tenth(slot.IOReadBps), IOWriteBps: tenth(slot.IOWriteBps), Procs: slot.Procs,
			Breakaway: slot.Breakaway, UnavailableReason: slot.UnavailableReason}
	}
	h.lanes = bytes.Clone(body.Frame.Lanes)
	h.parsedLanes = nil
	var lanes map[string]wslock.Snapshot
	if json.Unmarshal(h.lanes, &lanes) == nil {
		h.parsedLanes = lanes
	}
	m.invalidateModalLocked()
}

const lockMetricsRemoteFresh = 15 * time.Second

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
	age := now.Sub(entry.sampledAt)
	if entry.sampledAt.IsZero() || age < 0 || age > lockMetricsRemoteFresh {
		return host
	}
	s, at := entry.latest, entry.sampledAt
	host.Status, host.SampledAt, host.Error = lockHostOK, &at, ""
	host.CPUPct, host.MemPct = tenth(s.CPUPct), tenth(s.MemPct)
	host.MemUsedBytes, host.MemTotalBytes = s.MemUsedBytes, s.MemTotalBytes
	host.DiskReadBps, host.DiskWriteBps = tenth(s.DiskReadBps), tenth(s.DiskWriteBps)
	host.DiskUnavailableReason = s.DiskUnavailableReason
	host.Slots = entry.slots
	return host
}
