package wsdashboard

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// TrackerRegistrationJob is the transient registration snapshot served with its page.
type TrackerRegistrationJob struct {
	ID          string                      `json:"job_id"`
	StoreID     string                      `json:"store_id"`
	Label       string                      `json:"label"`
	State       string                      `json:"state"`
	Stage       string                      `json:"stage"`
	StartedAt   time.Time                   `json:"started_at"`
	UpdatedAt   time.Time                   `json:"updated_at"`
	Error       string                      `json:"error,omitempty"`
	Cancellable bool                        `json:"cancellable"`
	Metrics     []TrackerRegistrationMetric `json:"metrics,omitempty"`
}

type TrackerRegistrationMetric struct {
	Stage          string        `json:"stage"`
	Duration       time.Duration `json:"duration_ns"`
	GitCommands    int           `json:"git_commands"`
	HelperCommands int           `json:"helper_commands"`
}

var (
	ErrTrackerRegistrationConflict   = errors.New("registration conflict")
	ErrTrackerRegistrationJobMissing = errors.New("registration job not found")
)

// TrackerRegistrationHost is required by TrackerHost, alongside synchronous
// Register for in-process adapters. Only StartRegistration serves the HTTP route.
type TrackerRegistrationHost interface {
	StartRegistration(context.Context, TrackerRegisterRequest) (TrackerRegistrationJob, error)
	RegistrationJobs() []TrackerRegistrationJob
	RegistrationAction(string, string) (TrackerRegistrationJob, error)
}

func trackerRegistrationError(w http.ResponseWriter, err error) {
	status := http.StatusUnprocessableEntity
	switch {
	case errors.Is(err, ErrTrackerRegistrationConflict):
		status = http.StatusConflict
	case errors.Is(err, ErrTrackerRegistrationJobMissing):
		status = http.StatusNotFound
	}
	trackerError(w, status, err.Error())
}

func (d *Daemon) trackerRegistrationAction(w http.ResponseWriter, r *http.Request, rest string) {
	id, action, ok := strings.Cut(strings.TrimPrefix(rest, "register/jobs/"), "/")
	if !ok || id == "" || (action != "cancel" && action != "retry" && action != "dismiss") {
		trackerError(w, http.StatusNotFound, "not found")
		return
	}
	job, err := d.tracker.RegistrationAction(id, action)
	if err != nil {
		trackerRegistrationError(w, err)
		return
	}
	d.TrackerChanged()
	if action == "dismiss" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	status := http.StatusOK
	if action == "retry" {
		status = http.StatusAccepted
	}
	writeJSON(w, status, job)
}
