package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslockview"
)

type ackLockService struct {
	wakeLockService
	err          error
	durableCalls int
	legacyCalls  int
	lastRemote   json.RawMessage
}

func (s *ackLockService) RecordRemoteCleanupDurable(profile, lane, domain string, remote json.RawMessage) error {
	s.durableCalls++
	s.lastRemote = remote
	return s.err
}

func (s *ackLockService) RecordRemoteCleanup(profile, lane, domain string, remote json.RawMessage) error {
	s.legacyCalls++
	return s.err
}

func sendAckWake(t *testing.T, d *Daemon, domain, profile, event string, remote json.RawMessage) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(LockWakeBody{Domain: domain, Lane: "heavy", Event: event, Profile: profile, Remote: remote})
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

// The route must persist terminal remote proof through the durable recorder
// before it may answer 204 or wake the projector; a persistence failure is
// a 503 with the projector untouched, and legacy recorders are not consulted
// when a durable one is installed.
func TestLockWakeAckDurableRecorderRequiredFor204(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	domain := uuid.NewString()
	p.Track(domain, execjob.LockMeta{ExecID: "exec_test", Owner: "lead", Lane: "heavy", Profile: "build"})
	beforeRev := p.Revision()

	svc := &ackLockService{wakeLockService: wakeLockService{p: p}, err: errors.New("disk full")}
	d := &Daemon{endpoint: Endpoint{Token: "secret"}}
	d.SetLockService(svc)

	out := sendAckWake(t, d, domain, "build", "released", json.RawMessage(`{"state":"released","cleanup_acknowledged":true}`))
	if out.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%q", out.Code, out.Body.String())
	}
	if svc.durableCalls != 1 || svc.legacyCalls != 0 {
		t.Fatalf("durable=%d legacy=%d, want 1/0", svc.durableCalls, svc.legacyCalls)
	}
	if p.Revision() != beforeRev {
		t.Fatalf("projector updated despite durable persistence failure")
	}

	svc.err = nil
	out = sendAckWake(t, d, domain, "build", "released", json.RawMessage(`{"state":"released","cleanup_acknowledged":true}`))
	if out.Code != http.StatusNoContent {
		t.Fatalf("status=%d body=%q", out.Code, out.Body.String())
	}
	if svc.durableCalls != 2 || svc.legacyCalls != 0 {
		t.Fatalf("durable=%d legacy=%d, want 2/0", svc.durableCalls, svc.legacyCalls)
	}
	if string(svc.lastRemote) != `{"state":"released","cleanup_acknowledged":true}` {
		t.Fatalf("durable recorder remote=%s", svc.lastRemote)
	}

	// Non-terminal remote wakes and local terminal wakes never require proof.
	if out := sendAckWake(t, d, domain, "build", "running", json.RawMessage(`{"state":"running"}`)); out.Code != http.StatusNoContent {
		t.Fatalf("non-terminal status=%d body=%q", out.Code, out.Body.String())
	}
	if out := sendAckWake(t, d, domain, "", "released", nil); out.Code != http.StatusNoContent {
		t.Fatalf("local terminal status=%d body=%q", out.Code, out.Body.String())
	}
	if svc.durableCalls != 2 {
		t.Fatalf("durable recorder consulted for non-proof wake: calls=%d", svc.durableCalls)
	}
}

// Only the existing 204 No Content contract confirms a wake; a 200 (or any
// other status) is a delivery failure the controller must retry, never a
// successful acknowledgement.
func TestLockWakeAckRequires204(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNoContent, http.StatusServiceUnavailable} {
		status := status
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			defer server.Close()
			port := serverPort(t, server)
			err := SendLockWake(context.Background(), server.Client(), Endpoint{Port: port, Token: "secret"}, LockWakeBody{Domain: "domain", Lane: "default", Event: "released", Profile: "build"})
			if (err == nil) != (status == http.StatusNoContent) {
				t.Fatalf("status=%d err=%v", status, err)
			}
			if status == http.StatusOK && err != nil && !strings.Contains(err.Error(), "status 200") {
				t.Fatalf("200 error=%v", err)
			}
		})
	}
}

func serverPort(t *testing.T, server *httptest.Server) int {
	t.Helper()
	_, portStr, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return port
}
