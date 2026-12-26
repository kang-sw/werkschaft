package wsdashboard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// LockService is the hosted link's projection and explicit remote inspection API.
// Neither a wake nor a snapshot grants admission or releases a lease.
type LockService interface {
	LockProjection() *wslockview.Projector
	RemoteFence(context.Context, string, string, string) error
	RemoteSnapshot(context.Context, string, string) (json.RawMessage, error)
}

// SetLockService binds the existing hosted link without transferring ownership.
func (d *Daemon) SetLockService(svc LockService) {
	d.lockIdentityMu.Lock()
	defer d.lockIdentityMu.Unlock()
	d.lockServiceMu.Lock()
	d.bindLockIdentity(svc)
	if svc == nil {
		d.lockService.Store(nil)
	} else {
		d.lockService.Store(&svc)
	}
	d.lockIdentityEpoch.Add(1)
	d.lockIdentityMemos = nil
	d.wakeLockServiceLocked()
	d.lockServiceMu.Unlock()
	d.reconcileLockMetrics(true, nil)
}

// LockServiceChanged wakes streams waiting on lock service or projection
// readiness when an installed service publishes its projector.
func (d *Daemon) LockServiceChanged() {
	d.lockIdentityMu.Lock()
	defer d.lockIdentityMu.Unlock()
	d.lockServiceMu.Lock()
	d.bindLockIdentity(d.LockService())
	d.lockIdentityMemos = nil
	d.lockIdentityEpoch.Add(1)
	d.wakeLockServiceLocked()
	d.lockServiceMu.Unlock()
	d.reconcileLockMetrics(true, nil)
}

func (d *Daemon) wakeLockServiceLocked() {
	if d.lockServiceCh != nil {
		close(d.lockServiceCh)
		d.lockServiceCh = nil
	}
}

// LockService returns the injected service for lock drawer routes.
func (d *Daemon) LockService() LockService {
	if p := d.lockService.Load(); p != nil {
		return *p
	}
	return nil
}

// lockServiceWatch returns the current LockService alongside a channel that
// closes on the next SetLockService call so pre-startup SSE streams bind once
// the service is installed without polling or missing the transition.
func (d *Daemon) lockServiceWatch() (LockService, <-chan struct{}) {
	d.lockServiceMu.Lock()
	defer d.lockServiceMu.Unlock()
	if d.lockServiceCh == nil {
		d.lockServiceCh = make(chan struct{})
	}
	return d.LockService(), d.lockServiceCh
}

func (d *Daemon) handleLockWake(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !d.endpointBearer(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !localViewer(r) || r.Header.Get("Origin") != "" {
		http.Error(w, "loopback machine caller required", http.StatusForbidden)
		return
	}
	var body LockWakeBody
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := decoder.Decode(&body); err != nil {
		http.Error(w, "malformed lock wake JSON", http.StatusBadRequest)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		http.Error(w, "malformed lock wake JSON", http.StatusBadRequest)
		return
	}
	id, err := uuid.Parse(body.Domain)
	if err != nil || id == uuid.Nil || id.String() != body.Domain || wslock.ValidateLane(body.Lane) != nil || body.RequestedLane != "" && wslock.ValidateLane(body.RequestedLane) != nil || body.Profile != "" && wslockremote.ValidateProfileName(body.Profile) != nil {
		http.Error(w, "invalid lock domain or lane", http.StatusBadRequest)
		return
	}
	if !body.LaneFallback {
		body.RequestedLane = ""
	}
	// The controller posts its raw command; the history and the drawer show it.
	body.Command = d.liveTokens().Mask(body.Command)
	svc := d.LockService()
	if svc == nil || svc.LockProjection() == nil {
		http.Error(w, "lock projection unavailable", http.StatusServiceUnavailable)
		return
	}
	p := svc.LockProjection()
	before := p.Revision()
	// Attribution is sampled before Wake: a release can remove the projection.
	if wslockview.TerminalWake(body.Event) {
		unacquiredCancellation := body.Event == "canceled" && body.StartedAt <= 0 && body.Slot <= 0 && len(body.Slots) == 0
		if unacquiredCancellation && body.Outcome == "" {
			body.Outcome = wslock.OutcomeCancelled
		}
		var slotIdx *int
		if len(body.Slots) > 0 {
			idx := body.Slot
			if idx == 0 {
				idx = body.Slots[0]
			}
			slotIdx = &idx
		} else if body.Slot > 0 || !unacquiredCancellation && (body.Capacity > 1 || body.EnqueuedAt > 0 && body.StartedAt <= 0) {
			// A partial release retains slot zero even at capacity one; unlike a
			// queued cancellation, it must remain distinguishable after reopen.
			idx := body.Slot
			slotIdx = &idx
		}
		e := wslockhistory.Entry{AttemptID: body.Domain, HostID: body.Profile, Lane: body.Lane,
			RequestedLane: body.RequestedLane, LaneFallback: body.LaneFallback,
			Outcome: body.Outcome, ExitCode: body.ExitCode, Signal: body.Signal, Command: body.Command, Cwd: body.Cwd,
			EnqueuedAt: body.EnqueuedAt, StartedAt: body.StartedAt, FinishedAt: body.FinishedAt,
			TimeoutSec: body.TimeoutSec, SyncDirs: body.SyncDirs, FetchPaths: body.FetchPaths, FetchStatus: body.FetchStatus, ReleaseTiming: true, Reason: body.Notice,
			Capacity: body.Capacity, Tier: body.Tier, BaseCapacity: body.BaseCapacity, SlotIndex: slotIdx, Slots: body.Slots, Exclusive: body.Exclusive, Priority: body.Priority, JobBreakaway: body.JobBreakaway}
		if err := d.recordLockHistory(e); err != nil {
			http.Error(w, "execution history unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	if body.Profile != "" && wslockview.TerminalWake(body.Event) {
		// Prefer the durable recorder: its Put must succeed before this route
		// may answer 204, even for a still-running hosted row. Services with
		// only the legacy recorder keep the previous contract.
		type cleanupRecorder interface {
			RecordRemoteCleanup(profile, lane, domain string, remote json.RawMessage) error
		}
		type durableCleanupRecorder interface {
			RecordRemoteCleanupDurable(profile, lane, domain string, remote json.RawMessage) error
		}
		var err error
		handled := true
		if durable, ok := svc.(durableCleanupRecorder); ok {
			err = durable.RecordRemoteCleanupDurable(body.Profile, body.Lane, body.Domain, body.Remote)
		} else if recorder, ok := svc.(cleanupRecorder); ok {
			err = recorder.RecordRemoteCleanup(body.Profile, body.Lane, body.Domain, body.Remote)
		} else {
			handled = false
		}
		if handled && err != nil {
			http.Error(w, "remote cleanup proof unavailable", http.StatusServiceUnavailable)
			return
		}
	}

	err = p.Wake(wslockview.WakeMeta{
		Details:            wslockview.Details{RequestedLane: body.RequestedLane, LaneFallback: body.LaneFallback, Command: body.Command, Cwd: body.Cwd, EnqueuedAt: body.EnqueuedAt, StartedAt: body.StartedAt, TimeoutSec: body.TimeoutSec, SyncDirs: body.SyncDirs, FetchPaths: body.FetchPaths, JobBreakaway: body.JobBreakaway},
		Domain:             body.Domain,
		Lane:               body.Lane,
		Event:              body.Event,
		PID:                body.PID,
		ETA:                body.ETA,
		Profile:            body.Profile,
		ProfileFingerprint: body.ProfileFingerprint,
		Notice:             body.Notice,
		Capacity:           body.Capacity, Tier: body.Tier, BaseCapacity: body.BaseCapacity,
		Slot:      body.Slot,
		Slots:     body.Slots,
		Exclusive: body.Exclusive,
		Priority:  body.Priority,
		Remote:    body.Remote,
	})
	if err != nil {
		http.Error(w, "lock projection unavailable", http.StatusServiceUnavailable)
		return
	}
	d.drainExternalGone(p)
	if before != p.Revision() {
		d.execLockJobsChanged(svc)
	}

	w.WriteHeader(http.StatusNoContent)
}
