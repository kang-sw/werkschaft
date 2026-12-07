package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// LockCanceler is optional so projection-only services retain their contract.
type LockCanceler interface {
	CancelLock(domain string) error
}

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
			d.ExecJobsChanged()
		}
	}()
	if get {
		state, err := p.State()
		writeJSON(w, http.StatusOK, d.locksView(state, err))
		return
	}
	body, err := readLockAction(w, r)
	if err != nil {
		lockError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	switch r.URL.Path {
	case "/api/locks/fence":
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
		}
		if err != nil {
			writeLockFenceError(w, err)
			return
		}
	case "/api/locks/cancel":
		state, _ := p.State()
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
		err = canceler.CancelLock(body.Domain)
		_ = p.Refresh()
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
				if a.ExecID == "" {
					return "not_cancelable"
				}
				return ""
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
