package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// LockCanceler is optional so projection-only services retain their contract.
type LockCanceler interface {
	CancelQueuedLock(domain string) error
}

// errFenceCommitMismatch marks a remote fence commit whose returned finish
// does not bind the exact requested (profile, lane, domain) triple. It is
// never exposed to clients; the route answers a sanitized 500.
var errFenceCommitMismatch = errors.New("remote fence commit finish mismatch")

// Tests substitute the explicit local fence without changing projection reads.
var localLockFence = func(ctx context.Context, p *wslockview.Projector, lane, domain string) error {
	return p.Fence(ctx, lane, domain)
}

type lockAction struct {
	Domain  string `json:"domain"`
	Lane    string `json:"lane"`
	Profile string `json:"profile,omitempty"`
}

func lockError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, struct {
		Code    string `json:"code"`
		Message string `json:"message,omitempty"`
	}{code, message})
}

func readLockAction(w http.ResponseWriter, r *http.Request) (lockAction, error) {
	var body lockAction
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&body); err != nil {
		return body, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return body, errors.New("expected one JSON value")
	}
	id, err := uuid.Parse(body.Domain)
	if err != nil || id.String() != body.Domain || wslock.ValidateLane(body.Lane) != nil {
		return body, errors.New("invalid canonical lock domain or lane")
	}
	if body.Profile != "" {
		if err := wslockremote.ValidateProfileName(body.Profile); err != nil {
			return body, err
		}
	}
	return body, nil
}

// These routes grant operator authority only to a local, same-origin browser.
// A snapshot is the explicit dropped-wake fallback; the stream never refreshes.
func (d *Daemon) handleLocks(w http.ResponseWriter, r *http.Request) {
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	get := r.URL.Path == "/api/locks"
	if !get && r.URL.Path != "/api/locks/fence" && r.URL.Path != "/api/locks/cancel" {
		http.NotFound(w, r)
		return
	}
	if !get && r.Method == http.MethodPost && !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if get {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet || crossSiteFetch(r) || r.Header.Get("Origin") != "" && !sameOrigin(r) {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
	} else if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	svc := d.LockService()
	if svc == nil || svc.LockProjection() == nil {
		lockError(w, http.StatusServiceUnavailable, "unavailable", "")
		return
	}
	p := svc.LockProjection()
	before := p.Revision()
	defer func() {
		if before != p.Revision() {
			d.execLockJobsChanged(svc)
		}
	}()
	if get {
		state, err := p.State()
		includeHistory := r.URL.Query().Get("history") != "0"
		// The pill omits history-expanded capacities/keys as well as history-only
		// hosts/lanes. Current-source active/queued metadata and revision stay shared.
		// An empty drain stays memory-only. A real completion opens history
		// immediately so the bounded projector queue cannot lose cold records.
		d.drainExternalGone(p)
		writeJSON(w, http.StatusOK, d.locksViewWithHistory(state, err, includeHistory))
		return
	}
	body, err := readLockAction(w, r)
	if err != nil {
		lockError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	switch r.URL.Path {
	case "/api/locks/fence":
		state, _ := p.State()
		d.drainExternalGone(p)
		// Capture external metadata before the fence removes its protocol record.
		// A successful fence proves completion. Seed its outcome before forgetting the
		// mark, so a controller release arriving after the route still merges fenced.
		external, observed := externalFenceEntry(state, body)
		if !p.BeginFence(body.Domain) {
			lockError(w, http.StatusConflict, "fence_busy", "")
			return
		}
		limit := 20 * time.Second
		if body.Profile != "" {
			limit = 90 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), limit)
		defer cancel()
		if body.Profile == "" {
			err = localLockFence(ctx, p, body.Lane, body.Domain)
		} else {
			err = svc.RemoteFence(ctx, body.Profile, body.Lane, body.Domain)
			_ = p.Refresh()
			d.drainExternalGone(p)
		}
		// A successful remote fence, or a confirmed remote not-found, proves
		// the containment domain empty. Only the remote fence ControlError
		// mapped to ErrFenceNotFound counts; transport errors never do.
		proven := err == nil || body.Profile != "" && errors.Is(err, wslockremote.ErrFenceNotFound)
		if body.Profile != "" {
			// Remote path: the durable hosted proof commit gates every
			// projector/history success attribution. finishLockFence(true)
			// and the external history record run only after the exact
			// (profile, lane, domain) commit succeeds; a failed or
			// mismatched commit releases the fence as unsuccessful and
			// exposes no raw store error in the 500 payload or log.
			if !proven {
				d.finishLockFence(body.Domain, false)
				writeLockFenceError(w, err)
				return
			}
			var finish *execjob.LockFinish
			var commitErr error
			if committer, ok := svc.(interface {
				CommitRemoteLockFence(string, string, string) (*execjob.LockFinish, error)
			}); ok {
				finish, commitErr = committer.CommitRemoteLockFence(body.Profile, body.Lane, body.Domain)
			}
			if commitErr == nil && finish != nil && (finish.Profile != body.Profile || finish.Lane != body.Lane || finish.Domain != body.Domain) {
				commitErr = errFenceCommitMismatch
			}
			if commitErr != nil {
				d.finishLockFence(body.Domain, false)
				if d.log != nil {
					fmt.Fprintf(d.log, "dashboard: fenced hosted row persistence failed\n")
				}
				lockError(w, http.StatusInternalServerError, "fence_persistence_failed", "")
				return
			}
			if observed {
				external.FinishedAt = time.Now().UnixMilli()
				if recordErr := d.recordLockHistory(external); recordErr != nil && d.log != nil {
					fmt.Fprintf(d.log, "dashboard: fenced history: %v\n", recordErr)
				}
			}
			d.finishLockFence(body.Domain, true)
			if finish != nil {
				d.RecordLockFinished(*finish)
			}
		} else if proven {
			if observed {
				external.FinishedAt = time.Now().UnixMilli()
				if recordErr := d.recordLockHistory(external); recordErr != nil && d.log != nil {
					fmt.Fprintf(d.log, "dashboard: fenced history: %v\n", recordErr)
				}
			}
			d.finishLockFence(body.Domain, true)
			if committer, ok := svc.(interface {
				CommitLockFence(string) (*execjob.LockFinish, error)
			}); ok {
				finish, commitErr := committer.CommitLockFence(body.Domain)
				if finish != nil {
					d.RecordLockFinished(*finish)
				}
				if commitErr != nil && d.log != nil {
					fmt.Fprintf(d.log, "dashboard: fenced hosted row: %v\n", commitErr)
				}
			}
		} else {
			d.finishLockFence(body.Domain, false)
			writeLockFenceError(w, err)
			return
		}
	case "/api/locks/cancel":
		state, _ := p.State()
		d.drainExternalGone(p)
		code := lockCancelCode(state, body)
		if code != "" {
			status := http.StatusConflict
			if code == "not_found" {
				status = http.StatusNotFound
			}
			lockError(w, status, code, "")
			return
		}
		canceler, ok := svc.(LockCanceler)
		if !ok {
			lockError(w, http.StatusServiceUnavailable, "unavailable", "")
			return
		}
		err = canceler.CancelQueuedLock(body.Domain)
		_ = p.Refresh()
		d.drainExternalGone(p)
		if errors.Is(err, wslock.ErrNotQueued) {
			lockError(w, http.StatusConflict, "not_queued", "")
			return
		}
		if err != nil {
			lockError(w, http.StatusConflict, "cancel_failed", err.Error())
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// externalFenceEntry seeds only standalone/peer completions. Hosted records are
// persisted by LockFinished with their controller outcome and terminal timing.
func externalFenceEntry(s wslockview.State, b lockAction) (wslockhistory.Entry, bool) {
	entry := func(details wslockview.Details, capacity, slot int, slots []int, exclusive bool, priority string, pid int) wslockhistory.Entry {
		var slotIdx *int
		if len(slots) > 0 {
			idx := slot
			if idx == 0 {
				idx = slots[0]
			}
			slotIdx = &idx
		} else if slot > 0 || capacity > 1 {
			idx := slot
			slotIdx = &idx
		}
		return wslockhistory.Entry{AttemptID: b.Domain, HostID: b.Profile, Lane: b.Lane, Outcome: wslock.OutcomeFenced, External: true, PID: pid, Owner: "unknown external",
			RequestedLane: details.RequestedLane, LaneFallback: details.LaneFallback,
			Command: details.Command, Cwd: details.Cwd, StartedAt: details.StartedAt, EnqueuedAt: details.EnqueuedAt,
			TimeoutSec: details.TimeoutSec, SyncDirs: details.SyncDirs, FetchPaths: details.FetchPaths,
			Capacity: capacity, SlotIndex: slotIdx, Slots: append([]int(nil), slots...), Exclusive: exclusive, Priority: priority, JobBreakaway: details.JobBreakaway}
	}
	if b.Profile == "" {
		for _, lane := range s.Lanes {
			for _, a := range append(append([]wslockview.Attempt{}, lane.Holders...), lane.Waiters...) {
				if a.Domain == b.Domain && a.Lane == b.Lane && a.External {
					return entry(a.Details, max(lane.Capacity, a.Capacity), a.Slot, a.Slots, a.Exclusive, a.Priority, a.Identity.PID), true
				}
			}
		}
	} else {
		for _, g := range s.Remote {
			if g.Profile != b.Profile {
				continue
			}
			for _, a := range g.Attempts {
				if a.Domain == b.Domain && a.Lane == b.Lane && a.External {
					return entry(a.Details, a.Capacity, a.Slot, a.Slots, a.Exclusive, a.Priority, remoteHolderPID(a.Holder)), true
				}
			}
		}
	}
	return wslockhistory.Entry{}, false
}
func writeLockFenceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, wslock.ErrAccessDenied), errors.Is(err, wslockremote.ErrAccessDenied):
		lockError(w, http.StatusConflict, "uac_elevation_required", "The holder runs at a higher integrity level, such as an elevated OpenSSH session. Re-run the dashboard elevated or fence from an elevated shell.")
	case errors.Is(err, wslockview.ErrUnknownAttempt):
		lockError(w, http.StatusNotFound, "not_found", "")
	case errors.Is(err, context.DeadlineExceeded):
		lockError(w, http.StatusGatewayTimeout, "timeout", err.Error())
	default:
		lockError(w, http.StatusConflict, "fence_failed", err.Error())
	}
}

func lockCancelCode(state wslockview.State, body lockAction) string {
	if body.Profile != "" {
		for _, g := range state.Remote {
			if g.Profile != body.Profile {
				continue
			}
			for _, a := range g.Attempts {
				if a.Domain != body.Domain || a.Lane != body.Lane {
					continue
				}
				if a.State != "queued" {
					return "not_queued"
				}
				// The target needs its own queued-only cancellation handshake.
				// A remote snapshot cannot authorize stopping its controller.
				return "not_queued"
			}
		}
	} else {
		for _, l := range state.Lanes {
			if l.Name != body.Lane {
				continue
			}
			for _, a := range l.Holders {
				if a.Domain == body.Domain {
					return "not_queued"
				}
			}
			for _, a := range l.Waiters {
				if a.Domain == body.Domain {
					if a.External || a.ExecID == "" {
						return "not_cancelable"
					}
					return ""
				}
			}
		}
	}
	return "not_found"
}
