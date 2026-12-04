package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDetachedStartLifetimePolicy(t *testing.T) {
	denied := errors.New("access denied")
	other := errors.New("executable missing")
	probeErr := errors.New("query failed")
	for _, tc := range []struct {
		name        string
		mode        detachMode
		jobLifetime bool
		startErr    error
		contained   bool
		probeErr    error
		wantErr     error
		wantDenied  bool
		fallback    bool
		terminate   bool
		warn        bool
	}{
		{name: "replace denied", mode: detachReplace, startErr: denied, wantErr: denied, wantDenied: true},
		{name: "replace denied opt-in", mode: detachReplace, jobLifetime: true, startErr: fmt.Errorf("start: %w", denied), fallback: true, warn: true},
		{name: "cold denied", startErr: denied, fallback: true, warn: true},
		{name: "cold other error", startErr: other, wantErr: other},
		{name: "replace other error opt-in", mode: detachReplace, jobLifetime: true, startErr: other, wantErr: other},
		{name: "replace independent", mode: detachReplace},
		{name: "cold independent"},
		{name: "replace in job", mode: detachReplace, contained: true, wantDenied: true, terminate: true},
		{name: "replace probe error", mode: detachReplace, probeErr: probeErr, wantErr: probeErr, wantDenied: true, terminate: true},
		{name: "replace in job opt-in", mode: detachReplace, jobLifetime: true, contained: true, warn: true},
		{name: "replace probe error opt-in", mode: detachReplace, jobLifetime: true, probeErr: probeErr, warn: true},
		{name: "cold in job", contained: true, warn: true},
		{name: "cold probe error", probeErr: probeErr, warn: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			child := &exec.Cmd{}
			starts, retries, probes, terminated := 0, 0, 0, 0
			var warnings []string
			s := detachedStarter{
				startBreakaway: func() (*exec.Cmd, error) { starts++; return child, tc.startErr },
				startInJob:     func() (*exec.Cmd, error) { retries++; return child, nil },
				denied:         func(err error) bool { return errors.Is(err, denied) },
				inJob: func(cmd *exec.Cmd) (bool, error) {
					probes++
					if cmd != child {
						t.Fatal("probed wrong process")
					}
					return tc.contained, tc.probeErr
				},
				terminate: func(cmd *exec.Cmd) {
					terminated++
					if cmd != child {
						t.Fatal("terminated wrong process")
					}
				},
				warn:        func(message string) { warnings = append(warnings, message) },
				jobLifetime: tc.jobLifetime,
			}
			cmd, err := s.start(tc.mode)
			if starts != 1 || retries != boolCount(tc.fallback) || probes != boolCount(tc.startErr == nil) || terminated != boolCount(tc.terminate) {
				t.Fatalf("starts=%d retries=%d probes=%d terminated=%d", starts, retries, probes, terminated)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want cause %v", err, tc.wantErr)
			}
			if tc.wantDenied {
				if cmd != nil || err == nil || !strings.Contains(err.Error(), "breakaway denied") || !strings.Contains(err.Error(), "WS_MCP_DAEMON_JOB_LIFETIME=1") {
					t.Fatalf("denial = %v, %v", cmd, err)
				}
			} else if tc.wantErr != nil {
				if err != tc.wantErr {
					t.Fatalf("non-denial error was changed: %v", err)
				}
			} else if cmd != child || err != nil {
				t.Fatalf("start = %v, %v", cmd, err)
			}
			if len(warnings) != boolCount(tc.warn) || tc.warn && warnings[0] != breakawayWarning {
				t.Fatalf("warnings = %v", warnings)
			}
		})
	}
}

func boolCount(value bool) int {
	if value {
		return 1
	}
	return 0
}

func TestEnsureBreakawayDenialLeavesPredecessorServing(t *testing.T) {
	var shutdowns atomic.Int32
	info := HealthInfo{Service: healthService, PID: os.Getpid(), Version: "0.54.0", StartedAt: "predecessor"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_ = json.NewEncoder(w).Encode(info)
		case "/shutdown":
			shutdowns.Add(1)
			w.WriteHeader(http.StatusAccepted)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	ep := Endpoint{Port: srv.Listener.Addr().(*net.TCPAddr).Port, PID: info.PID, Version: info.Version, Token: "predecessor"}
	if err := writeEndpoint(dir, ep); err != nil {
		t.Fatal(err)
	}
	for _, cause := range []error{errors.New("access denied"), errors.New("successor is still in a job"), errors.New("job probe failed")} {
		t.Run(cause.Error(), func(t *testing.T) {
			denial := breakawayDeniedError(cause)
			prepared := false
			outcome, err := Ensure(context.Background(), EnsureOptions{
				Dir: dir, Version: "0.55.0", SpawnBeforeShutdown: true, HTTP: srv.Client(),
				Spawn:            func([]string) error { t.Fatal("unexpected cold start"); return nil },
				PrepareSuccessor: func([]string) (func(bool) error, error) { prepared = true; return nil, denial },
			})
			if !prepared || outcome != OutcomeUnavailable || !errors.Is(err, denial) {
				t.Fatalf("Ensure = %s, %v; prepared=%v", outcome, err, prepared)
			}
			// Ensure has returned from the rejected preflight; no asynchronous
			// shutdown work exists, so this needs no observation window.
			if shutdowns.Load() != 0 {
				t.Fatal("predecessor received shutdown")
			}
			if _, err := Health(context.Background(), srv.Client(), ep); err != nil {
				t.Fatalf("predecessor unhealthy: %v", err)
			}
		})
	}
}
