package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstracker"
	"github.com/kang-sw/devenv/internal/wstrackerhost"
)

func dashboardRegistration(job wstrackerhost.RegistrationJob) wsdashboard.TrackerRegistrationJob {
	out := wsdashboard.TrackerRegistrationJob{
		ID: job.ID, StoreID: job.StoreID, Label: job.Label, State: job.State, Stage: job.Stage,
		StartedAt: job.StartedAt, UpdatedAt: job.UpdatedAt, Error: wstrackerhost.RedactCredentials(job.Error), Cancellable: job.Cancellable,
	}
	for _, m := range job.Metrics {
		out.Metrics = append(out.Metrics, wsdashboard.TrackerRegistrationMetric{Stage: m.Stage, Duration: m.Duration, GitCommands: m.GitCommands, HelperCommands: m.HelperCommands})
	}
	return out
}

func registrationError(err error) error {
	for _, pair := range [][2]error{
		{wstrackerhost.ErrRegistrationConflict, wsdashboard.ErrTrackerRegistrationConflict},
		{wstrackerhost.ErrRegistrationJobMissing, wsdashboard.ErrTrackerRegistrationJobMissing},
	} {
		if errors.Is(err, pair[0]) {
			return fmt.Errorf("%w: %v", pair[1], redacted(err))
		}
	}
	return redacted(err)
}

func (t *dashboardTracker) StartRegistration(_ context.Context, req wsdashboard.TrackerRegisterRequest) (wsdashboard.TrackerRegistrationJob, error) {
	if t.err != nil {
		return wsdashboard.TrackerRegistrationJob{}, redacted(t.err)
	}
	var profile *wstracker.Profile
	if req.Profile != nil {
		p := wstracker.Profile(*req.Profile)
		profile = &p
	}
	job, err := t.h.StartRegistration(wstrackerhost.RegisterRequest{ID: req.ID, Label: req.Label, Remote: req.Remote, Member: req.Member, Profile: profile, Origin: wstracker.OriginHuman})
	return dashboardRegistration(job), registrationError(err)
}

func (t *dashboardTracker) RegistrationJobs() []wsdashboard.TrackerRegistrationJob {
	jobs := []wsdashboard.TrackerRegistrationJob{}
	if t.err != nil {
		return jobs
	}
	for _, job := range t.h.RegistrationJobs() {
		jobs = append(jobs, dashboardRegistration(job))
	}
	return jobs
}

func (t *dashboardTracker) RegistrationAction(id, action string) (wsdashboard.TrackerRegistrationJob, error) {
	if t.err != nil {
		return wsdashboard.TrackerRegistrationJob{}, redacted(t.err)
	}
	job, err := t.h.RegistrationAction(id, action)
	return dashboardRegistration(job), registrationError(err)
}
