package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestShutdownPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, running, caller string
		intent                ShutdownIntent
		allowed               bool
		log                   string
	}{
		{"newer", "0.55.7", "0.55.8", ShutdownIntentUpgrade, true, ""},
		{"equal", "0.55.7", "0.55.7", ShutdownIntentReplace, true, ""},
		{"build metadata", "0.55.7+x", "0.55.7+y", ShutdownIntentPreUpdateDrain, true, ""},
		{"prerelease older", "0.55.7", "0.55.7-dev", ShutdownIntentUpgrade, false, ""},
		{"prerelease newer", "0.55.7-rc.2", "0.55.7-rc.10", ShutdownIntentUpgrade, true, ""},
		{"upgrade older", "0.55.7", "0.55.6", ShutdownIntentUpgrade, false, ""},
		{"replace older", "0.55.7", "0.55.6", ShutdownIntentReplace, false, ""},
		{"drain older", "0.55.7", "0.55.6", ShutdownIntentPreUpdateDrain, false, ""},
		{"omitted older", "0.55.7", "0.55.6", "", false, "shutdown_unknown_intent"},
		{"omitted equal", "0.55.7", "0.55.7", "", true, "shutdown_unknown_intent"},
		{"legacy", "0.55.7", "", "", true, "legacy_headerless_shutdown"},
		{"whitespace legacy", "0.55.7", "  ", ShutdownIntentUpgrade, true, "legacy_headerless_shutdown"},
		{"force", "0.55.7", "0.51.0", ShutdownIntentForceReplace, true, "shutdown_override"},
		{"manual", "0.55.7", "0.51.0", ShutdownIntentManual, true, "shutdown_override"},
		{"malformed", "0.55.7", "invalid", ShutdownIntentUpgrade, false, ""},
		{"both malformed", "unknown", "invalid", ShutdownIntentUpgrade, true, ""},
		{"malformed running", "unknown", "0.55.7", ShutdownIntentUpgrade, true, ""},
		{"unknown older", "0.55.7", "0.55.6", "future-intent", false, "shutdown_unknown_intent"},
		{"unknown equal", "0.55.7", "0.55.7", "future-intent", true, "shutdown_unknown_intent"},
		{"unknown newer", "0.55.7", "0.55.8", "future-intent", true, "shutdown_unknown_intent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log strings.Builder
			d := &Daemon{endpoint: Endpoint{Version: tc.running}, log: &log}
			req := httptest.NewRequest(http.MethodPost, "/shutdown", nil)
			req.Header.Set(callerVersionHeader, tc.caller)
			req.Header.Set(shutdownIntentHeader, string(tc.intent))
			rec := httptest.NewRecorder()
			if got := d.allowShutdown(rec, req); got != tc.allowed {
				t.Fatalf("allowed=%v want %v", got, tc.allowed)
			}
			if tc.log != "" && !strings.Contains(log.String(), "event="+tc.log) {
				t.Fatalf("log=%s", log.String())
			}
			if strings.TrimSpace(tc.caller) == "" && !strings.Contains(log.String(), "level=warn") {
				t.Fatal("legacy call was not warned")
			}
			if !tc.allowed {
				var refusal ShutdownRefusal
				if err := json.Unmarshal(rec.Body.Bytes(), &refusal); err != nil {
					t.Fatal(err)
				}
				if rec.Code != http.StatusConflict || refusal.Code != shutdownNewerCode || refusal.Message == "" ||
					refusal.RunningVersion != tc.running || refusal.CallerVersion != tc.caller || refusal.Intent != tc.intent {
					t.Fatalf("status=%d refusal=%+v", rec.Code, refusal)
				}
			}
		})
	}
}

func TestShutdownGuardKeepsDaemonServing(t *testing.T) {
	for _, tc := range []struct {
		name, caller string
		intent       ShutdownIntent
		accepted     bool
	}{
		{"older", "0.55.6", ShutdownIntentUpgrade, false},
		{"equal", "0.55.7", ShutdownIntentReplace, true},
		{"newer", "0.55.8", ShutdownIntentUpgrade, true},
		{"legacy", "", "", true},
		{"force", "0.51.0", ShutdownIntentForceReplace, true},
		{"manual", "0.51.0", ShutdownIntentManual, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := startTestDaemon(t, t.TempDir(), "0.55.7")
			err := RequestShutdown(context.Background(), testClient(), d.Endpoint(), ShutdownMetadata{tc.caller, tc.intent})
			if tc.accepted {
				if err != nil {
					t.Fatal(err)
				}
				waitDone(t, d)
				return
			}
			var refusal *ShutdownRefusal
			if !errors.Is(err, ErrShutdownRefusedNewer) || !errors.As(err, &refusal) || refusal.RunningVersion != "0.55.7" {
				t.Fatalf("refusal=%v", err)
			}
			if _, err := Health(context.Background(), testClient(), d.Endpoint()); err != nil {
				t.Fatal(err)
			}
			// A synchronous rejection must not begin drain or remove the endpoint.
			select {
			case <-d.stop:
				t.Fatal("rejected request began shutdown")
			default:
			}
			if ep, err := ReadEndpoint(d.dir); err != nil || ep != d.Endpoint() {
				t.Fatalf("endpoint changed: %+v %v", ep, err)
			}
		})
	}
}

func TestRequestShutdownClassifiesPolicyRefusal(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		policy bool
	}{
		{"policy", 409, `{"error":"newer_daemon_running","message":"older caller","running_version":"0.55.9","caller_version":"0.55.7","intent":"upgrade"}`, true},
		{"unrelated conflict", 409, `{"error":"other"}`, false},
		{"invalid conflict", 409, "bad json", false},
		{"auth", 401, "unauthorized", false},
		{"legacy server", 202, `{"shutting_down":true}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := make(chan http.Header, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen <- r.Header.Clone()
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			port, _ := strconv.Atoi(strings.TrimPrefix(server.URL, "http://127.0.0.1:"))
			err := RequestShutdown(context.Background(), server.Client(), Endpoint{Port: port, Token: "test-secret"}, ShutdownMetadata{"0.55.7", ShutdownIntentUpgrade})
			if errors.Is(err, ErrShutdownRefusedNewer) != tc.policy || (err == nil) != (tc.status == 202) {
				t.Fatalf("err=%v", err)
			}
			var h http.Header
			select {
			case h = <-seen:
			default:
				t.Fatal("shutdown request was not sent")
			}
			if h.Get(callerVersionHeader) != "0.55.7" || h.Get(shutdownIntentHeader) != "upgrade" || h.Get("Authorization") != "Bearer test-secret" {
				t.Fatalf("headers=%v", h)
			}
			if tc.policy {
				var refusal *ShutdownRefusal
				if !errors.As(err, &refusal) || refusal.Message != "older caller" || refusal.CallerVersion != "0.55.7" || refusal.Intent != ShutdownIntentUpgrade || refusal.RunningVersion != "0.55.9" {
					t.Fatalf("body not retained: %v", err)
				}
			}
		})
	}
}

func TestEnsureShutdownMetadataAndRefusal(t *testing.T) {
	for _, prepared := range []bool{false, true} {
		for _, tc := range []struct {
			name, running string
			explicit, lan bool
			build         int64
			intent        ShutdownIntent
		}{
			{"upgrade", "0.55.6", false, false, 0, ShutdownIntentUpgrade},
			{"explicit upgrade", "0.55.6", true, false, 0, ShutdownIntentUpgrade},
			{"automatic LAN", "0.55.7", false, true, 0, ShutdownIntentReplace},
			{"automatic build", "0.55.7", false, false, 2, ShutdownIntentReplace},
			{"explicit replace", "0.55.7", true, false, 0, ShutdownIntentForceReplace},
		} {
			t.Run(fmt.Sprintf("%s/prepared=%v", tc.name, prepared), func(t *testing.T) {
				seen := make(chan http.Header, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/health" {
						writeJSON(w, 200, HealthInfo{Service: healthService, PID: 42, Version: tc.running, BuildTime: 1})
						return
					}
					if r.URL.Path != "/shutdown" {
						t.Errorf("unexpected path %s", r.URL.Path)
					}
					seen <- r.Header.Clone()
					writeJSON(w, 409, ShutdownRefusal{Code: shutdownNewerCode, Message: "older caller", RunningVersion: "0.55.9", CallerVersion: "0.55.7", Intent: tc.intent})
				}))
				defer server.Close()
				port, _ := strconv.Atoi(strings.TrimPrefix(server.URL, "http://127.0.0.1:"))
				ep := Endpoint{Port: port, PID: 42, Token: "test-secret"}
				dir := t.TempDir()
				if err := writeEndpoint(dir, ep); err != nil {
					t.Fatal(err)
				}
				opts := ensureOpts(dir, "0.55.7", func([]string) error { t.Error("unexpected spawn"); return nil })
				var log strings.Builder
				opts.Log = &log
				opts.HTTP = server.Client()
				opts.Replace, opts.LAN, opts.BuildTime = tc.explicit, tc.lan, tc.build
				opts.SpawnBeforeShutdown = prepared
				var admissions []bool
				opts.PrepareSuccessor = func([]string) (func(bool) error, error) {
					return func(allow bool) error { admissions = append(admissions, allow); return nil }, nil
				}
				outcome, err := Ensure(context.Background(), opts)
				if err != nil || outcome != OutcomeRunning {
					t.Fatalf("Ensure=%s %v", outcome, err)
				}
				var h http.Header
				select {
				case h = <-seen:
				default:
					t.Fatal("shutdown request was not sent")
				}
				if h.Get(callerVersionHeader) != "0.55.7" || h.Get(shutdownIntentHeader) != string(tc.intent) {
					t.Fatalf("headers=%v", h)
				}
				if prepared && !reflect.DeepEqual(admissions, []bool{false}) {
					t.Fatalf("admissions=%v", admissions)
				}
				if !strings.Contains(log.String(), "newer daemon remains running") || strings.Contains(log.String(), "drain uncertain") || strings.Contains(log.String(), "older daemon") {
					t.Fatalf("log=%s", log.String())
				}
			})
		}
	}
}

func TestShutdownMetadataCannotReplaceAuthentication(t *testing.T) {
	f := startPageFixture(t, lanMode)
	for _, credential := range []string{"missing", "wrong", "LAN token", "cookie"} {
		t.Run(credential, func(t *testing.T) {
			req := authRequest(http.MethodPost, "/shutdown", "")
			req.Header.Set(callerVersionHeader, "0.0.0")
			req.Header.Set(shutdownIntentHeader, string(ShutdownIntentForceReplace))
			switch credential {
			case "wrong":
				req.Header.Set("Authorization", "Bearer wrong")
			case "LAN token":
				req.Header.Set("Authorization", "Bearer "+readLANToken(t, f.dir))
			case "cookie":
				req.AddCookie(authCookie(t, f.d))
			}
			rec := authServe(f.d, req)
			if rec.Code != 401 {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}
	if _, err := Health(context.Background(), testClient(), f.d.Endpoint()); err != nil {
		t.Fatal(err)
	}
}

func TestFullStopIgnoresShutdownVersionMetadata(t *testing.T) {
	f := startPageFixture(t)
	req := authRequest(http.MethodPost, FullStopPath, "")
	req.Header.Set("Authorization", "Bearer "+f.d.Endpoint().Token)
	req.Header.Set(callerVersionHeader, "0.0.0")
	req.Header.Set(shutdownIntentHeader, string(ShutdownIntentUpgrade))
	rec := authServe(f.d, req)
	if rec.Code != 202 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	waitDone(t, f.d)
}

func TestEnsureShutdownVersionRaceKeepsPredecessor(t *testing.T) {
	for _, prepared := range []bool{false, true} {
		t.Run(fmt.Sprintf("prepared=%v", prepared), func(t *testing.T) {
			d := startTestDaemon(t, t.TempDir(), "0.55.9")
			client := testClient()
			base := client.Transport
			client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				resp, err := base.RoundTrip(req)
				if err != nil || req.URL.Path != "/health" {
					return resp, err
				}
				defer resp.Body.Close()
				var health HealthInfo
				if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
					return nil, err
				}
				// Hold the starter's observation stale while the real shutdown
				// endpoint knows it is serving a newer daemon.
				health.Version = "0.55.6"
				raw, err := json.Marshal(health)
				if err != nil {
					return nil, err
				}
				resp.Body = io.NopCloser(strings.NewReader(string(raw)))
				resp.ContentLength = int64(len(raw))
				return resp, nil
			})
			opts := ensureOpts(d.dir, "0.55.7", func([]string) error { t.Error("unexpected spawn"); return nil })
			var log strings.Builder
			opts.HTTP, opts.Log, opts.SpawnBeforeShutdown = client, &log, prepared
			var admissions []bool
			opts.PrepareSuccessor = func([]string) (func(bool) error, error) {
				return func(allow bool) error { admissions = append(admissions, allow); return nil }, nil
			}
			outcome, err := Ensure(context.Background(), opts)
			if outcome != OutcomeRunning || err != nil {
				t.Fatalf("Ensure=%s %v", outcome, err)
			}
			if prepared && !reflect.DeepEqual(admissions, []bool{false}) {
				t.Fatalf("admissions=%v", admissions)
			}
			if !strings.Contains(log.String(), "newer daemon remains running") || !strings.Contains(log.String(), "0.55.9") ||
				strings.Contains(log.String(), "drain uncertain") {
				t.Fatalf("log=%s", log.String())
			}
			if health, err := Health(context.Background(), testClient(), d.Endpoint()); err != nil || health.Version != "0.55.9" {
				t.Fatalf("predecessor not serving: %+v %v", health, err)
			}
		})
	}
}
