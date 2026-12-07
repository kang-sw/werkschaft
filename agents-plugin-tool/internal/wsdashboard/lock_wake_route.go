package wsdashboard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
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
	if svc == nil {
		d.lockService.Store(nil)
		return
	}
	d.lockService.Store(&svc)
}

// LockService returns the injected service for lock drawer routes.
func (d *Daemon) LockService() LockService {
	if p := d.lockService.Load(); p != nil {
		return *p
	}
	return nil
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
	if err != nil || id.String() != body.Domain || wslock.ValidateLane(body.Lane) != nil {
		http.Error(w, "invalid lock domain or lane", http.StatusBadRequest)
		return
	}
	svc := d.LockService()
	if svc == nil || svc.LockProjection() == nil {
		http.Error(w, "lock projection unavailable", http.StatusServiceUnavailable)
		return
	}
	p := svc.LockProjection()
	before := p.Revision()
	err = p.Wake(wslockview.WakeMeta{Domain: body.Domain, Lane: body.Lane, Event: body.Event, PID: body.PID, ETA: body.ETA, Profile: body.Profile, Notice: body.Notice, Remote: body.Remote})
	if err != nil {
		http.Error(w, "lock projection unavailable", http.StatusServiceUnavailable)
		return
	}
	if before != p.Revision() {
		d.ExecJobsChanged()
	}
	w.WriteHeader(http.StatusNoContent)
}
