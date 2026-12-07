package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var _ execjob.LockOutcomeSource = (*wslockview.Projector)(nil)

func TestHostedLockedFenceRouteHistory(t *testing.T) {
	f := newLockLifecycleFixture(t)
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Port: 0, Version: "0.55.4-dev", Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	link := &hostedExecLink{}
	link.locks.Store(f.projection)
	link.hosted.Store(f.h)
	d.SetLockService(link)
	history := openLockHistory(filepath.Join(f.root, "history"), d, io.Discard)
	if history == nil {
		t.Fatal("history unavailable")
	}
	defer history.Close()
	f.lockFinished = d.RecordLockFinished
	first := f.launch(t, "stdin", "", "build")
	f.entered(t, first.ID)
	raw, _ := json.Marshal(map[string]string{"domain": first.LockDomain, "lane": "build"})
	// Exercise the browser route using its native bootstrap credential. The
	// separate daemon.curl tool has an active-tab confirmation flow of its own.
	credential := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/auth/cookie", nil)
	credential.RemoteAddr = "127.0.0.1:12345"
	credential.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
	credentials := httptest.NewRecorder()
	d.Handler().ServeHTTP(credentials, credential)
	var cookie struct{ Name, Value string }
	if err := json.Unmarshal(credentials.Body.Bytes(), &cookie); err != nil || credentials.Code != http.StatusOK || cookie.Name == "" {
		t.Fatalf("browser credential: %d %s (%v)", credentials.Code, credentials.Body, err)
	}
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/locks/fence", strings.NewReader(string(raw)))
	request.RemoteAddr = "127.0.0.1:12345"
	request.Header.Set("Origin", "http://127.0.0.1")
	request.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	response := httptest.NewRecorder()
	d.Handler().ServeHTTP(response, request)
	if response.Code != 204 {
		t.Fatal(response.Code, response.Body.String())
	}
	var finished execjob.HostedView
	wstestutil.Wait(t, "operator fence terminal view and history", func() (bool, string) {
		finished, err = f.h.Get("lead", first.ID)
		rows := history.Snapshot().Entries
		return err == nil && finished.Terminal() && finished.LockOutcome == wslock.OutcomeFenced && len(rows) == 1 && rows[0].Outcome == wslock.OutcomeFenced, fmt.Sprintf("view=%+v rows=%+v err=%v", finished, rows, err)
	})
	// The real controller's release wake, when delivered twice, still merges with
	// the direct Hosted completion and prefers its payload timing.
	code := 137
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	defer cancel()
	client := &http.Client{}
	for i := 0; i < 2; i++ {
		if err = wsdashboard.SendLockWake(ctx, client, d.Endpoint(), wsdashboard.LockWakeBody{
			Domain: first.LockDomain, Lane: "build", Event: "released", Outcome: "fail", ExitCode: &code, StartedAt: finished.StartedAt + 1, FinishedAt: finished.EndedAt,
		}); err != nil {
			t.Fatal(err)
		}
	}
	rows := history.Snapshot().Entries
	if len(rows) != 1 || rows[0].Outcome != "fenced" || rows[0].StartedAt != finished.StartedAt+1 {
		t.Fatal(rows)
	}
	if summary := f.h.Jobs("lead")[0]; summary.LockOutcome != "fenced" {
		t.Fatal(summary)
	}
}
