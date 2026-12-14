package wsdashboard

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockview"
)

func TestLockCallReasonActiveQueuedAndPersistedHistory(t *testing.T) {
	d, p, h, root := lockHistoryFixture(t)
	dbPath := filepath.Join(root, wslockhistory.StoreName)

	activeDomain := uuid.NewString()
	queuedDomain := uuid.NewString()
	histDomain := uuid.NewString()
	emptyDomain := uuid.NewString()

	p.Track(activeDomain, execjob.LockMeta{
		ExecID:     "exec_active",
		Owner:      "lead",
		Lane:       "default",
		Profile:    "builder",
		Command:    "go test ./...",
		CallReason: "Run active race verification",
	})
	if err := p.Wake(wslockview.WakeMeta{
		Domain:  activeDomain,
		Lane:    "default",
		Profile: "builder",
		Event:   "running",
		Remote:  json.RawMessage(`{"state":"running","holder":{"pid":42}}`),
	}); err != nil {
		t.Fatal(err)
	}

	p.Track(queuedDomain, execjob.LockMeta{
		ExecID:     "exec_queued",
		Owner:      "lead",
		Lane:       "default",
		Profile:    "builder",
		Command:    "go build ./...",
		CallReason: "Build daemon binary",
	})
	if err := p.Wake(wslockview.WakeMeta{
		Domain:  queuedDomain,
		Lane:    "default",
		Profile: "builder",
		Event:   "queued",
		Remote:  json.RawMessage(`{"state":"queued","position":1}`),
	}); err != nil {
		t.Fatal(err)
	}

	start := time.Now().Add(-2 * time.Second).Truncate(time.Millisecond)
	finish := start.Add(time.Second)
	// Record an outcome/guard reason (Entry.Reason) alongside RecordLockFinished's
	// caller intent (CallReason) to verify the two fields remain distinct.
	if _, _, err := h.Record(wslockhistory.Entry{
		AttemptID:  histDomain,
		HostID:     "builder",
		Lane:       "default",
		Outcome:    wslock.OutcomeFail,
		Reason:     "guard_blocked",
		FinishedAt: finish.UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	d.RecordLockFinished(execjob.LockFinish{
		Domain:     histDomain,
		Profile:    "builder",
		Lane:       "default",
		ExecID:     "exec_hist",
		Owner:      "lead",
		Outcome:    wslock.OutcomeFail,
		CallReason: "Verify release packaging",
		Command:    "go test ./cmd/ws-mcp",
		Cwd:        "/repo",
		StartedAt:  start,
		FinishedAt: finish,
	})
	d.RecordLockFinished(execjob.LockFinish{
		Domain:     emptyDomain,
		Lane:       "default",
		ExecID:     "exec_empty",
		Owner:      "lead",
		Outcome:    wslock.OutcomePass,
		Command:    "echo ok",
		Cwd:        "/repo",
		StartedAt:  start.Add(-time.Second),
		FinishedAt: finish.Add(-time.Second),
	})

	fetchLocksJSON := func(target *Daemon) map[string]any {
		t.Helper()
		w := lockRequest(target, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/locks = %d %s", w.Code, w.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode /api/locks: %v", err)
		}
		return body
	}
	findItem := func(list []any, attemptID string) map[string]any {
		t.Helper()
		for _, raw := range list {
			item, _ := raw.(map[string]any)
			if item["attempt_id"] == attemptID {
				return item
			}
		}
		t.Fatalf("attempt %s not found in %v", attemptID, list)
		return nil
	}

	body := fetchLocksJSON(d)
	activeItem := findItem(body["active"].([]any), activeDomain)
	if got := activeItem["call_reason"]; got != "Run active race verification" {
		t.Fatalf("active call_reason = %#v, want %q", got, "Run active race verification")
	}
	queuedItem := findItem(body["queued"].([]any), queuedDomain)
	if got := queuedItem["call_reason"]; got != "Build daemon binary" {
		t.Fatalf("queued call_reason = %#v, want %q", got, "Build daemon binary")
	}
	histItem := findItem(body["history"].([]any), histDomain)
	if got := histItem["call_reason"]; got != "Verify release packaging" {
		t.Fatalf("history call_reason = %#v, want %q", got, "Verify release packaging")
	}
	if got := histItem["reason"]; got != "guard_blocked" {
		t.Fatalf("history outcome reason = %#v, want %q", got, "guard_blocked")
	}
	emptyItem := findItem(body["history"].([]any), emptyDomain)
	if _, present := emptyItem["call_reason"]; present {
		t.Fatalf("empty call_reason should be omitted from JSON: %#v", emptyItem)
	}

	// Verify local active/queued items also project call_reason through locksView.
	localState := wslockview.State{
		Lanes: []wslockview.Lane{{
			Name:     "default",
			Capacity: 1,
			Holders: []wslockview.Attempt{{
				Domain:  "local-active",
				Lane:    "default",
				Attempt: wslock.Attempt{ID: "local-active", Phase: "held", Liveness: wslock.Alive},
				Details: wslockview.Details{Command: "go test", CallReason: "Local active reason"},
			}},
			Waiters: []wslockview.Attempt{{
				Domain:  "local-queued",
				Lane:    "default",
				Attempt: wslock.Attempt{ID: "local-queued", Phase: "waiting", Liveness: wslock.Alive, Position: 1},
				Details: wslockview.Details{Command: "go vet", CallReason: "Local queued reason"},
			}},
		}},
	}
	localRaw, err := json.Marshal(d.locksView(localState, nil))
	if err != nil {
		t.Fatal(err)
	}
	var localBody map[string]any
	if err := json.Unmarshal(localRaw, &localBody); err != nil {
		t.Fatal(err)
	}
	if got := findItem(localBody["active"].([]any), "local-active")["call_reason"]; got != "Local active reason" {
		t.Fatalf("local active call_reason = %#v", got)
	}
	if got := findItem(localBody["queued"].([]any), "local-queued")["call_reason"]; got != "Local queued reason" {
		t.Fatalf("local queued call_reason = %#v", got)
	}

	// Reopen the SQLite history store on a fresh daemon and confirm call_reason
	// and outcome reason both survive persistence distinctly.
	if err := d.CloseLockHistory(); err != nil {
		t.Fatal(err)
	}
	reopened, err := wslockhistory.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	d2 := &Daemon{endpoint: Endpoint{Token: "secret"}}
	d2.localLockLanes.profilePath = func() (string, error) {
		return filepath.Join(root, "sys_lock_profile.json"), nil
	}
	d2.SetLockService(wakeLockService{p})
	d2.SetLockHistory(reopened)

	reopenedBody := fetchLocksJSON(d2)
	reopenedHist := findItem(reopenedBody["history"].([]any), histDomain)
	if got := reopenedHist["call_reason"]; got != "Verify release packaging" {
		t.Fatalf("reopened history call_reason = %#v, want %q", got, "Verify release packaging")
	}
	if got := reopenedHist["reason"]; got != "guard_blocked" {
		t.Fatalf("reopened history outcome reason = %#v, want %q", got, "guard_blocked")
	}
}
