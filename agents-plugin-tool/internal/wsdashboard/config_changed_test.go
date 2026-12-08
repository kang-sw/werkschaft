package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestConfigChangedAuthAndValidation(t *testing.T) {
	cacheHome := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, cacheHome)
	d := startTestDaemon(t, filepath.Join(cacheHome, "dashboard"), "1.0.0")
	t.Cleanup(func() { d.Close() })
	ep := d.Endpoint()
	client := rawAuthClient(t)

	// GET is not access-exempt (401 through Handler), and direct handler returns 405.
	getReq, _ := http.NewRequest(http.MethodGet, endpointURL(ep, ConfigChangedPath), nil)
	getReq.Header.Set("Authorization", "Bearer "+ep.Token)
	getResp, err := client.Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	getResp.Body.Close()
	if getResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET %s through Handler status = %d, want 401", ConfigChangedPath, getResp.StatusCode)
	}

	directGet := httptest.NewRequest(http.MethodGet, endpointURL(ep, ConfigChangedPath), nil)
	directGet.RemoteAddr = "127.0.0.1:43210"
	directGet.Header.Set("Authorization", "Bearer "+ep.Token)
	directRec := httptest.NewRecorder()
	d.handleConfigChanged(directRec, directGet)
	if directRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("direct GET %s status = %d, want 405", ConfigChangedPath, directRec.Code)
	}

	exemptReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+ConfigChangedPath, nil)
	exemptReq.RemoteAddr = "127.0.0.1:43210"
	if !accessExempt(exemptReq) {
		t.Fatalf("POST %s from loopback should be accessExempt", ConfigChangedPath)
	}

	// Browser Origin (non-empty and explicitly empty) and cross-site fetch are rejected with 403.
	for _, tc := range []struct {
		name   string
		header string
		value  string
	}{
		{"origin non-empty", "Origin", "http://127.0.0.1:9999"},
		{"origin empty", "Origin", ""},
		{"cross-site fetch", "Sec-Fetch-Site", "cross-site"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, endpointURL(ep, ConfigChangedPath), strings.NewReader(`{"path":"/tmp/c.json"}`))
			req.Header.Set("Authorization", "Bearer "+ep.Token)
			req.Header.Set(tc.header, tc.value)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("%s status = %d, want 403", tc.name, resp.StatusCode)
			}
		})
	}

	// Non-loopback peer is rejected even with valid Bearer token.
	remoteReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+ConfigChangedPath, strings.NewReader(`{"path":"/tmp/c.json"}`))
	remoteReq.RemoteAddr = "192.0.2.7:43210"
	remoteReq.Header.Set("Authorization", "Bearer "+ep.Token)
	remoteRec := httptest.NewRecorder()
	d.Handler().ServeHTTP(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusUnauthorized {
		t.Fatalf("remote peer through Handler status = %d, want 401", remoteRec.Code)
	}
	directRemoteRec := httptest.NewRecorder()
	d.handleConfigChanged(directRemoteRec, remoteReq)
	if directRemoteRec.Code != http.StatusForbidden {
		t.Fatalf("remote peer direct handler status = %d, want 403", directRemoteRec.Code)
	}

	// Missing, wrong, Basic auth, and cookie-only auth are rejected with 401.
	for _, tc := range []struct {
		name   string
		auth   string
		cookie bool
	}{
		{"absent", "", false},
		{"wrong bearer", "Bearer wrong-token", false},
		{"basic auth", "Basic abc", false},
		{"cookie only", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, endpointURL(ep, ConfigChangedPath), strings.NewReader(`{"path":"/tmp/c.json"}`))
			req.RemoteAddr = "127.0.0.1:43210"
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			if tc.cookie {
				req.AddCookie(authCookie(t, d))
			}
			rec := httptest.NewRecorder()
			d.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s status = %d, want 401", tc.name, rec.Code)
			}
		})
	}

	// Malformed JSON, trailing tokens, empty path, and oversized payload return 400.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"malformed json", `{not-json`},
		{"trailing garbage", `{"path":"/tmp/a.json"}{"extra":1}`},
		{"empty path", `{"path":""}`},
		{"whitespace path", `{"path":"   "}`},
		{"oversized", fmt.Sprintf(`{"path":%q}`, strings.Repeat("a", configChangedBodyLimit))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, endpointURL(ep, ConfigChangedPath), strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer "+ep.Token)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("%s status = %d, want 400", tc.name, resp.StatusCode)
			}
		})
	}

	// Valid POST including unknown additive T0 field succeeds with 204.
	req, _ := http.NewRequest(http.MethodPost, endpointURL(ep, ConfigChangedPath), strings.NewReader(`{"path":"/tmp/nonexistent-config.json","future_field":true}`))
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("valid POST status = %d, want 204", resp.StatusCode)
	}

	// DaemonCurl forbids /config/changed.
	_, err = d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: http.MethodPost, Path: ConfigChangedPath})
	if control, ok := IsDaemonControlError(err); !ok || control.Code != "forbidden_path" {
		t.Fatalf("DaemonCurl(%s) = %v, want forbidden_path", ConfigChangedPath, err)
	}
}

func TestConfigChangedInvalidatesKnownSnapshotSynchronously(t *testing.T) {
	cacheHome := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, cacheHome)
	d := startTestDaemon(t, filepath.Join(cacheHome, "dashboard"), "1.0.0")
	t.Cleanup(func() { d.Close() })
	ep := d.Endpoint()
	client := rawAuthClient(t)

	configHome := t.TempDir()
	opts := wsconfig.Options{ConfigHome: configHome}
	globalPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(globalPath, []byte(`{"schema_version":1,"overrides":{"workflow.lang":"en"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Warm wsconfig RAM snapshot for globalPath.
	got, ok := wsconfig.GlobalOverride(opts, wsconfig.ItemWorkflowLang)
	if !ok || got != "en" {
		t.Fatalf("initial GlobalOverride = %q, %v; want en, true", got, ok)
	}

	// Simulate an external process rewriting globalPath directly on disk.
	if err := os.WriteFile(globalPath, []byte(`{"schema_version":1,"overrides":{"workflow.lang":"ko"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	body, err := json.Marshal(configChangedRequest{Path: globalPath})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, endpointURL(ep, ConfigChangedPath), strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST %s status = %d, want 204", ConfigChangedPath, resp.StatusCode)
	}

	// Synchronous InvalidatePath means the immediate next read reflects "ko".
	got, ok = wsconfig.GlobalOverride(opts, wsconfig.ItemWorkflowLang)
	if !ok || got != "ko" {
		t.Fatalf("after /config/changed GlobalOverride = %q, %v; want ko, true", got, ok)
	}
}

func TestConfigChangedDrainOnCloseAndReject503(t *testing.T) {
	cacheHome := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, cacheHome)
	d := startTestDaemon(t, filepath.Join(cacheHome, "dashboard"), "1.0.0")
	t.Cleanup(func() { d.Close() })
	ep := d.Endpoint()

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unlock()

	d.onConfigChanged = func(path string) {
		if path == "/tmp/busy-config.json" {
			enterOnce.Do(func() { close(entered) })
			<-release
		}
	}

	inFlightDone := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, endpointURL(ep, ConfigChangedPath), strings.NewReader(`{"path":"/tmp/busy-config.json"}`))
		req.RemoteAddr = "127.0.0.1:43210"
		req.Header.Set("Authorization", "Bearer "+ep.Token)
		rec := httptest.NewRecorder()
		d.handleConfigChanged(rec, req)
		inFlightDone <- rec.Code
	}()

	wstestutil.WaitSignal(t, "in-flight /config/changed reaches onConfigChanged", entered)

	go d.Close()

	wstestutil.Wait(t, "/config/changed rejects new callers with 503 during Close", func() (bool, string) {
		req := httptest.NewRequest(http.MethodPost, endpointURL(ep, ConfigChangedPath), strings.NewReader(`{"path":"/tmp/probe-config.json"}`))
		req.RemoteAddr = "127.0.0.1:43211"
		req.Header.Set("Authorization", "Bearer "+ep.Token)
		rec := httptest.NewRecorder()
		d.handleConfigChanged(rec, req)
		return rec.Code == http.StatusServiceUnavailable, fmt.Sprintf("status=%d", rec.Code)
	})

	select {
	case <-d.Done():
		t.Fatal("Daemon.Close finished while in-flight /config/changed was still running")
	default:
	}

	unlock()
	inFlightTimer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer inFlightTimer.Stop()
	select {
	case code := <-inFlightDone:
		if code != http.StatusNoContent {
			t.Fatalf("in-flight /config/changed status = %d, want 204", code)
		}
	case <-inFlightTimer.C:
		t.Fatal("timed out waiting for in-flight /config/changed to complete")
	}
	wstestutil.WaitSignal(t, "Daemon.Done after releasing in-flight /config/changed", d.Done())

	postCloseReq := httptest.NewRequest(http.MethodPost, endpointURL(ep, ConfigChangedPath), strings.NewReader(`{"path":"/tmp/after-close.json"}`))
	postCloseReq.RemoteAddr = "127.0.0.1:43212"
	postCloseReq.Header.Set("Authorization", "Bearer "+ep.Token)
	postCloseRec := httptest.NewRecorder()
	d.handleConfigChanged(postCloseRec, postCloseReq)
	if postCloseRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("post-Close /config/changed status = %d, want 503", postCloseRec.Code)
	}
}

func TestDaemonCloseUnregistersNotifySuppressionAndClosesWatchers(t *testing.T) {
	wsconfig.CloseWatchers()
	var watchStarts, watchStops atomic.Int64
	restoreWatchProbe := wsconfig.SetWatchProbeForTest(
		func(string) { watchStarts.Add(1) },
		func(string) { watchStops.Add(1) },
	)
	t.Cleanup(func() {
		wsconfig.CloseWatchers()
		restoreWatchProbe()
	})

	cacheHome := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, cacheHome)
	dashDir := filepath.Join(cacheHome, "dashboard")
	d := startTestDaemon(t, dashDir, "1.0.0")
	cleaned := false
	t.Cleanup(func() {
		if !cleaned {
			d.Close()
		}
	})

	var daemonCalls atomic.Int64
	d.onConfigChanged = func(string) {
		daemonCalls.Add(1)
	}

	configHome := t.TempDir()
	opts := wsconfig.Options{ConfigHome: configHome}
	globalPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(globalPath, []byte(`{"schema_version":1,"overrides":{"workflow.lang":"en"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := wsconfig.GlobalOverride(opts, wsconfig.ItemWorkflowLang); !ok || got != "en" {
		t.Fatalf("initial GlobalOverride = %q, %v", got, ok)
	}
	if watchStarts.Load() == 0 || watchStops.Load() != 0 {
		t.Fatalf("before Close: watchStarts=%d watchStops=%d, want >=1 and 0", watchStarts.Load(), watchStops.Load())
	}

	// While d runs, in-process NotifyChanged targeting dashDir is suppressed.
	wsconfig.NotifyChanged(globalPath)
	if daemonCalls.Load() != 0 {
		t.Fatalf("in-process NotifyChanged hit daemon HTTP %d times, want 0", daemonCalls.Load())
	}

	d.Close()
	wstestutil.WaitSignal(t, "Daemon.Done", d.Done())
	cleaned = true

	if watchStops.Load() != watchStarts.Load() {
		t.Fatalf("after Daemon.Close: watchStops=%d != watchStarts=%d", watchStops.Load(), watchStarts.Load())
	}

	// CloseWatchers must release directory handles so configHome removes cleanly.
	if err := os.RemoveAll(configHome); err != nil {
		t.Fatalf("RemoveAll(%s) after Daemon.Close failed: %v", configHome, err)
	}

	// After Close, in-process suppression for dashDir is removed, so NotifyChanged
	// resumes sending HTTP notifications to a successor endpoint in dashDir.
	var successorCalls atomic.Int64
	successor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		successorCalls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer successor.Close()
	u, err := url.Parse(successor.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	if err := writeEndpoint(dashDir, Endpoint{
		SchemaVersion: endpointSchemaVersion,
		Port:          port,
		PID:           os.Getpid(),
		Token:         "successor-token",
	}); err != nil {
		t.Fatal(err)
	}
	wsconfig.NotifyChanged(globalPath)
	if successorCalls.Load() != 1 {
		t.Fatalf("successorCalls after Daemon.Close = %d, want 1", successorCalls.Load())
	}
}
