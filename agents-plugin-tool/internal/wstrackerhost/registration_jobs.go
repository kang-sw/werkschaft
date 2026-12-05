// Transient registration jobs. No job state is persisted across daemon restarts.
package wstrackerhost

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsledger"
)

var (
	ErrRegistrationConflict   = errors.New("tracker: registration already running or published")
	ErrRegistrationJobMissing = errors.New("tracker: registration job not found")
)

// RegistrationJob is an owned, credential-redacted snapshot of a daemon job.
type RegistrationJob struct {
	ID          string                        `json:"job_id"`
	StoreID     string                        `json:"store_id"`
	Label       string                        `json:"label"`
	State       string                        `json:"state"`
	Stage       string                        `json:"stage"`
	StartedAt   time.Time                     `json:"started_at"`
	UpdatedAt   time.Time                     `json:"updated_at"`
	Error       string                        `json:"error,omitempty"`
	Cancellable bool                          `json:"cancellable"`
	Metrics     []wsledger.RegistrationMetric `json:"metrics,omitempty"`
}

type registrationJob struct {
	mu        sync.Mutex
	snapshot  RegistrationJob
	request   RegisterRequest
	cancel    context.CancelFunc
	shutdown  context.Context
	published bool
	cancelled bool
}

func validRegistrationLabel(label string) error {
	if !utf8.ValidString(label) || utf8.RuneCountInString(label) > MaxLabelLen || strings.ContainsFunc(label, unicode.IsControl) {
		return ErrBadLabel
	}
	return nil
}

// normalizeRegistration validates only local input before accepting a job.
// Resolve a saved profile now, so later retries retain the same identity.
func (h *Host) normalizeRegistration(req RegisterRequest) (RegisterRequest, error) {
	if !wsledger.ValidID(req.ID) || req.ID == keysDir || !wsledger.ValidID(req.Member) {
		return req, errors.New("tracker: invalid store or member id")
	}
	req.Label = strings.TrimSpace(req.Label)
	if err := validRegistrationLabel(req.Label); err != nil {
		return req, err
	}
	if strings.ContainsAny(req.Remote, "\x00\r\n") || strings.HasPrefix(req.Remote, "-") {
		return req, errors.New("tracker: invalid remote")
	}
	if req.Profile == nil {
		saved, err := h.Profiles()
		if err != nil {
			return req, err
		}
		p, ok := saved.LastProfile()
		if !ok {
			return req, errors.New("tracker: no profile given and none saved")
		}
		req.Profile = &p
	}
	p, err := cleanProfile(*req.Profile)
	if err != nil {
		return req, err
	}
	req.Profile = &p
	if _, err := h.memoryEntry(req.ID); err == nil {
		return req, fmt.Errorf("%w: store %q is already registered", ErrRegistrationConflict, req.ID)
	} else if !errors.Is(err, ErrNotRegistered) {
		return req, err
	}
	return req, nil
}

// StartRegistration accepts a daemon-lifetime job without waiting for Git.
func (h *Host) StartRegistration(req RegisterRequest) (RegistrationJob, error) {
	req, err := h.normalizeRegistration(req)
	if err != nil {
		return RegistrationJob{}, err
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return RegistrationJob{}, errors.New("tracker: host closed")
	}
	h.jobsMu.Lock()
	if h.jobs == nil {
		h.jobs = map[string]*registrationJob{}
	}
	for _, job := range h.jobs {
		job.mu.Lock()
		duplicate := job.snapshot.State == "running" && (job.request.ID == req.ID || req.Remote != "" && job.request.Remote == req.Remote)
		job.mu.Unlock()
		if duplicate {
			h.jobsMu.Unlock()
			h.mu.Unlock()
			return RegistrationJob{}, ErrRegistrationConflict
		}
	}
	ctx, cancel := context.WithCancel(h.ctx)
	now := time.Now().UTC()
	job := &registrationJob{request: req, cancel: cancel, shutdown: h.ctx, snapshot: RegistrationJob{
		ID: newNonce(), StoreID: req.ID, Label: req.Label, State: "running", Stage: "init", StartedAt: now, UpdatedAt: now, Cancellable: true,
	}}
	h.jobs[job.snapshot.ID] = job
	h.jobsWG.Add(1)
	initial := job.copyLocked()
	h.jobsMu.Unlock()
	h.mu.Unlock()
	h.changed()
	go func() {
		defer h.jobsWG.Done()
		defer cancel()
		_, err := h.register(ctx, req, job)
		job.mu.Lock()
		job.snapshot.State = "succeeded"
		if err != nil {
			job.snapshot.State = "failed"
			job.snapshot.Error = RedactCredentials(err.Error())
			if job.cancelled || !job.published && h.ctx.Err() != nil {
				job.snapshot.State = "cancelled"
			}
		}
		job.snapshot.Cancellable = false
		job.snapshot.UpdatedAt = time.Now().UTC()
		succeeded := job.snapshot.State == "succeeded"
		job.mu.Unlock()
		if succeeded {
			h.trimSuccessfulJobs()
		}
		h.changed()
	}()
	return initial, nil
}

func (job *registrationJob) copyLocked() RegistrationJob {
	out := job.snapshot
	out.Metrics = append([]wsledger.RegistrationMetric(nil), out.Metrics...)
	return out
}

func (h *Host) registrationJob(id string) (*registrationJob, error) {
	h.jobsMu.Lock()
	job := h.jobs[id]
	h.jobsMu.Unlock()
	if job == nil {
		return nil, ErrRegistrationJobMissing
	}
	return job, nil
}

// RegistrationJobs is memory-only, including failed/cancelled jobs until dismiss.
func (h *Host) RegistrationJobs() []RegistrationJob {
	h.jobsMu.Lock()
	defer h.jobsMu.Unlock()
	out := []RegistrationJob{}
	for _, job := range h.jobs {
		job.mu.Lock()
		if job.snapshot.State != "succeeded" {
			out = append(out, job.copyLocked())
		}
		job.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

// RegistrationAction serializes Cancel and publication under the job lock.
func (h *Host) RegistrationAction(id, action string) (RegistrationJob, error) {
	job, err := h.registrationJob(id)
	if err != nil {
		return RegistrationJob{}, err
	}
	job.mu.Lock()
	switch action {
	case "cancel":
		if job.snapshot.State != "running" || job.published {
			job.mu.Unlock()
			return RegistrationJob{}, ErrRegistrationConflict
		}
		job.cancelled = true
		job.snapshot.Cancellable = false
		job.cancel()
		out := job.copyLocked()
		job.mu.Unlock()
		h.changed()
		return out, nil
	case "retry":
		if job.snapshot.State != "failed" && job.snapshot.State != "cancelled" {
			job.mu.Unlock()
			return RegistrationJob{}, ErrRegistrationConflict
		}
		req := job.request
		job.mu.Unlock()
		out, err := h.StartRegistration(req)
		if err == nil {
			h.jobsMu.Lock()
			delete(h.jobs, id)
			h.jobsMu.Unlock()
			h.changed()
		}
		return out, err
	case "dismiss":
		if job.snapshot.State == "running" {
			job.mu.Unlock()
			return RegistrationJob{}, ErrRegistrationConflict
		}
		out := job.copyLocked()
		job.mu.Unlock()
		h.jobsMu.Lock()
		delete(h.jobs, id)
		h.jobsMu.Unlock()
		h.changed()
		return out, nil
	default:
		job.mu.Unlock()
		return RegistrationJob{}, ErrRegistrationJobMissing
	}
}

func registrationStage(stage string) string {
	switch stage {
	case "tool_key_prep":
		return "init"
	case "ref_absorb":
		return "absorb"
	case "history_verify", "sig_verify":
		return "verify"
	case "replay", "registry_persist", "cleanup":
		return "finalize"
	default:
		return stage
	}
}

func (h *Host) jobProgress(job *registrationJob, ctx context.Context, stage string) (context.Context, error) {
	job.mu.Lock()
	if job.cancelled || ctx.Err() != nil {
		job.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return ctx, err
		}
		return ctx, context.Canceled
	}
	if stage == "publish" {
		job.published = true
		job.snapshot.Cancellable = false
		// User cancellation stops here; daemon shutdown still interrupts Git.
		ctx = job.shutdown
	}
	job.snapshot.Stage = registrationStage(stage)
	job.snapshot.UpdatedAt = time.Now().UTC()
	job.mu.Unlock()
	h.changed()
	return ctx, nil
}

// Only failed/cancelled jobs remain user-visible. Keep at most 32 successes
// for in-process diagnostics, so repeated register/unregister cycles stay bounded.
func (h *Host) trimSuccessfulJobs() {
	h.jobsMu.Lock()
	defer h.jobsMu.Unlock()
	successes := []*registrationJob{}
	for _, job := range h.jobs {
		job.mu.Lock()
		if job.snapshot.State == "succeeded" {
			successes = append(successes, job)
		}
		job.mu.Unlock()
	}
	sort.Slice(successes, func(i, j int) bool { return successes[i].snapshot.StartedAt.Before(successes[j].snapshot.StartedAt) })
	for len(successes) > 32 {
		delete(h.jobs, successes[0].snapshot.ID)
		successes = successes[1:]
	}
}
