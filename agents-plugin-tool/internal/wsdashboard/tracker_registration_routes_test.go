package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type registrationRouteHost struct {
	*fakeTracker
	jobsMu     sync.Mutex
	jobs       []TrackerRegistrationJob
	startError error
}

func (h *registrationRouteHost) StartRegistration(_ context.Context, req TrackerRegisterRequest) (TrackerRegistrationJob, error) {
	h.jobsMu.Lock()
	defer h.jobsMu.Unlock()
	if h.startError != nil {
		return TrackerRegistrationJob{}, h.startError
	}
	for _, job := range h.jobs {
		if job.StoreID == req.ID {
			return TrackerRegistrationJob{}, ErrTrackerRegistrationConflict
		}
	}
	now := time.Now().UTC()
	job := TrackerRegistrationJob{ID: "job-" + req.ID, StoreID: req.ID, Label: req.Label, State: "running", Stage: "fetch", StartedAt: now, UpdatedAt: now, Cancellable: true}
	h.jobs = append(h.jobs, job)
	return job, nil
}
func (h *registrationRouteHost) RegistrationJobs() []TrackerRegistrationJob {
	h.jobsMu.Lock()
	defer h.jobsMu.Unlock()
	return append([]TrackerRegistrationJob{}, h.jobs...)
}
func (h *registrationRouteHost) RegistrationAction(id, action string) (TrackerRegistrationJob, error) {
	h.jobsMu.Lock()
	defer h.jobsMu.Unlock()
	for i, job := range h.jobs {
		if job.ID != id {
			continue
		}
		switch action {
		case "cancel":
			if !job.Cancellable {
				return job, ErrTrackerRegistrationConflict
			}
			job.State = "cancelled"
			job.Cancellable = false
		case "retry":
			job.State = "running"
			job.Stage = "init"
			job.Cancellable = true
		case "dismiss":
			h.jobs = append(h.jobs[:i], h.jobs[i+1:]...)
			return job, nil
		}
		h.jobs[i] = job
		return job, nil
	}
	return TrackerRegistrationJob{}, ErrTrackerRegistrationJobMissing
}

func TestTrackerRegistrationJobRoutes(t *testing.T) {
	h := &registrationRouteHost{fakeTracker: newFakeTracker()}
	d := startTrackerDaemon(t, h)
	code, body := call(d, http.MethodPost, "/tracker/register", `{"id":"new","label":"New","member":"ada","profile":{"given":"Ada"}}`)
	if code != http.StatusAccepted {
		t.Fatalf("accept = %d %s", code, body)
	}
	var job TrackerRegistrationJob
	if err := json.Unmarshal([]byte(body), &job); err != nil {
		t.Fatal(err)
	}
	if job.ID == "" || job.StoreID != "new" || job.State != "running" || job.StartedAt.IsZero() {
		t.Fatalf("job %+v", job)
	}
	// Refreshes preserve the job and its original start while existing stores
	// remain immediately available, even though registration has not completed.
	code, body = call(d, http.MethodGet, "/tracker/stores", "")
	if code != 200 || !strings.Contains(body, `"job_id":"job-new"`) || !strings.Contains(body, `"id":"team"`) {
		t.Fatalf("snapshot %d %s", code, body)
	}
	if code, body := call(d, http.MethodPost, "/tracker/register", `{"id":"new"}`); code != 409 {
		t.Fatalf("duplicate %d %s", code, body)
	}
	base := "/tracker/register/jobs/" + job.ID + "/"
	if code, body := call(d, http.MethodGet, base+"cancel", ""); code != 405 {
		t.Fatalf("GET cancel %d %s", code, body)
	}
	h.jobsMu.Lock()
	h.jobs[0].Stage = "publish"
	h.jobs[0].Cancellable = false
	h.jobsMu.Unlock()
	d.TrackerChanged()
	if code, body := call(d, http.MethodPost, base+"cancel", `{}`); code != 409 {
		t.Fatalf("publish cancel %d %s", code, body)
	}
	if code, body := call(d, http.MethodPost, "/tracker/register/jobs/missing/retry", `{}`); code != 404 {
		t.Fatalf("missing %d %s", code, body)
	}
	if code, body := call(d, http.MethodPost, base+"unknown", `{}`); code != 404 {
		t.Fatalf("unknown %d %s", code, body)
	}
	h.jobsMu.Lock()
	h.jobs[0].State = "failed"
	h.jobsMu.Unlock()
	if code, body := call(d, http.MethodPost, base+"retry", `{}`); code != 202 || !strings.Contains(body, `"stage":"init"`) {
		t.Fatalf("retry %d %s", code, body)
	}
	if code, body := call(d, http.MethodPost, base+"cancel", `{}`); code != 200 || !strings.Contains(body, `"state":"cancelled"`) {
		t.Fatalf("cancel %d %s", code, body)
	}
	if code, body := call(d, http.MethodPost, base+"dismiss", `{}`); code != 204 || body != "" {
		t.Fatalf("dismiss %d %s", code, body)
	}
	if _, body := call(d, http.MethodGet, "/tracker/stores", ""); !strings.Contains(body, `"jobs":[]`) {
		t.Fatalf("dismiss snapshot %s", body)
	}
}

func TestTrackerRegistrationJobOriginAndValidation(t *testing.T) {
	h := &registrationRouteHost{fakeTracker: newFakeTracker(), startError: fmt.Errorf("invalid profile")}
	d := startTrackerDaemon(t, h)
	for _, path := range []string{"/tracker/register", "/tracker/register/jobs/new/cancel", "/tracker/register/jobs/new/retry", "/tracker/register/jobs/new/dismiss"} {
		base := endpointURL(d.Endpoint(), "")
		code, _, body := postJSON(t, base+path, "http://evil.example", `{}`)
		if code != 403 {
			t.Fatalf("cross-origin %s = %d %s", path, code, body)
		}
	}
	if code, body := call(d, http.MethodPost, "/tracker/register", `{}`); code != 422 || !strings.Contains(body, "invalid profile") {
		t.Fatalf("validation %d %s", code, body)
	}
	if code, body := call(d, http.MethodPost, "/tracker/register", `{`); code != 400 {
		t.Fatalf("malformed %d %s", code, body)
	}
}
