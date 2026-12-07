package wsdashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslockview"
)

type failingCleanupLockService struct {
	wakeLockService
	err   error
	calls int
}

func (s *failingCleanupLockService) RecordRemoteCleanup(profile, lane, domain string, remote json.RawMessage) error {
	s.calls++
	return s.err
}

func TestLockWakePersistenceFailurePreventsProjectorWake(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	domain := uuid.NewString()
	p.Track(domain, execjob.LockMeta{ExecID: "exec_test", Owner: "lead", Lane: "heavy", Profile: "build"})
	beforeRev := p.Revision()

	svc := &failingCleanupLockService{
		wakeLockService: wakeLockService{p: p},
		err:             errors.New("disk full"),
	}
	d := &Daemon{endpoint: Endpoint{Token: "secret"}}
	d.SetLockService(svc)

	sendWake := func(profile, event string, remote json.RawMessage) *httptest.ResponseRecorder {
		body, err := json.Marshal(LockWakeBody{
			Domain:  domain,
			Lane:    "heavy",
			Event:   event,
			Profile: profile,
			Remote:  remote,
		})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockWakePath, strings.NewReader(string(body)))
		req.RemoteAddr = "127.0.0.1:12"
		req.Header.Set("Authorization", "Bearer secret")
		out := httptest.NewRecorder()
		d.Handler().ServeHTTP(out, req)
		return out
	}

	out := sendWake("build", "released", json.RawMessage(`{"state":"released","cleanup_acknowledged":true}`))
	if out.Code != http.StatusServiceUnavailable || !strings.Contains(out.Body.String(), "remote cleanup proof unavailable") {
		t.Fatalf("status=%d body=%q", out.Code, out.Body.String())
	}
	if svc.calls != 1 {
		t.Fatalf("RecordRemoteCleanup calls=%d, want 1", svc.calls)
	}
	if p.Revision() != beforeRev {
		t.Fatalf("projector updated despite persistence failure: rev=%d want=%d", p.Revision(), beforeRev)
	}
	if empty, err := p.DomainEmptyProfile("build", "heavy", domain); empty || err == nil {
		t.Fatalf("unpersisted wake polluted remoteCleanup cache: empty=%v err=%v", empty, err)
	}

	// Non-terminal remote wakes and local wakes do not require remote cleanup persistence.
	if out := sendWake("build", "syncing", json.RawMessage(`{"state":"syncing"}`)); out.Code != http.StatusNoContent {
		t.Fatalf("non-terminal remote wake status=%d body=%q", out.Code, out.Body.String())
	}
	if out := sendWake("", "released", nil); out.Code != http.StatusNoContent {
		t.Fatalf("local terminal wake status=%d body=%q", out.Code, out.Body.String())
	}
	if svc.calls != 1 {
		t.Fatalf("unexpected RecordRemoteCleanup calls=%d, want 1", svc.calls)
	}
}
