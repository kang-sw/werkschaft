package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Runs inside the existing fake-SSH process. Frames cross every phase in the
// real controller, including the finish exchange, without changing its result.
func remoteTelemetryProtocolFixture(c *wslockremote.Conn, start wslockremote.Control) {
	if !wslockremote.HasFeature(start.Features, wslockremote.FeatureTelemetry) {
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlError, Code: "protocol", Text: "missing telemetry start token"})
		return
	}
	n := int64(0)
	sample := func() {
		n++
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlTelemetry, Telemetry: &wslockremote.TelemetryFrame{
			ProfileFingerprint: "worker-spoof", SampledAt: n, OS: "linux", Host: wslockremote.TelemetryHost{Status: "ok", CPUPct: 37, MemTotalBytes: 400},
			Slots: []wslockremote.TelemetrySlot{{Lane: start.Lane, Attempt: start.Domain, Procs: 2}}}})
	}
	_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlTelemetry}) // nil frames are harmless
	sample()                                                                     // queued
	_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing"})
	sample() // syncing
	for req := range c.Controls() {
		if req.Type == wslockremote.ControlRun {
			break
		}
	}
	_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
	sample()
	_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "fetching", Code: 23, Outcome: "fail"})
	sample()
	for req := range c.Controls() {
		if req.Type == wslockremote.ControlFinish {
			break
		}
	}
	sample() // finish has arrived, before the exit trailer
	_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlExit, Code: 23, Outcome: "fail"})
	sample() // ignored if the controller has already returned
}

func telemetryDaemonEndpoint(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	setLockTestHomes(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(wsstate.EnvCacheHome, wstestutil.CanonicalTempDir(t))
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(wsdashboard.Endpoint{SchemaVersion: 1, Port: n, Token: "telemetry-test-bearer"})
	controllerPut(t, filepath.Join(dir, "endpoint.json"), string(body))
}

func TestLockRemoteControllerTelemetryForward(t *testing.T) {
	for _, status := range []int{http.StatusNoContent, http.StatusNotFound, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			f := newControllerFixture(t)
			received := make(chan wsdashboard.LockTelemetryBody, 16)
			wakes := make(chan wsdashboard.LockWakeBody, 16)
			profile := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverTar}
			fingerprint := profile.IdentityFingerprint()
			var requests atomic.Int32
			telemetryDaemonEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/locks/telemetry" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer telemetry-test-bearer" {
					t.Errorf("unexpected telemetry request %s %s", r.Method, r.URL.Path)
				}
				var body wsdashboard.LockTelemetryBody
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				requests.Add(1)
				w.WriteHeader(status)
				received <- body
			})
			opts := f.opts
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=telemetry")
			finish := make(chan struct{})
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(finish) }) }
			forwarders := make(chan *lockRemoteTelemetryForwarder, 1)
			a := f.start(t, opts, lockRemoteControllerDeps{
				Wakes: func(opts lockControllerOptions) *lockWakes {
					return newLockWakesSender(opts, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
						return func(_ context.Context, b wsdashboard.LockWakeBody) { wakes <- b }
					})
				},
				Telemetry: func(profile string) *lockRemoteTelemetryForwarder {
					forwarder := newLockRemoteTelemetryForwarder(profile)
					forwarders <- forwarder
					return forwarder
				},
				SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
					if m.Type == wslockremote.ControlFinish {
						select {
						case <-finish:
						case <-c.Done():
							return c.Err()
						}
					}
					return c.SendControl(m)
				},
			})
			t.Cleanup(release)
			forwarder := spikeResult(t, "controller telemetry forwarder", forwarders)
			body := spikeResult(t, "daemon telemetry received", received)
			if body.Frame.ProfileFingerprint != fingerprint || body.Profile != "build" || body.Frame.Host.CPUPct != 37 || body.Frame.OS != "linux" || len(body.Frame.Slots) != 1 || body.Frame.Slots[0].Attempt != opts.Domain {
				t.Fatal(body)
			}
			wake := spikeResult(t, "controller fingerprint wake", wakes)
			if wake.ProfileFingerprint != fingerprint {
				t.Fatalf("wake=%+v", wake)
			}
			// Retarget configuration after capture: this attempt must retain its dial generation.
			profile.Host = "replacement-host"
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": profile})
			if status == http.StatusNotFound {
				wstestutil.WaitSignal(t, "404 disables telemetry forwarding", forwarder.done)
			}
			release()
			a.wait(t, 23)
			wstestutil.WaitSignal(t, "forwarder joined with controller", forwarder.done)
			for len(received) > 0 {
				if next := <-received; next.Frame.ProfileFingerprint != fingerprint {
					t.Fatal(next)
				}
			}
			for len(wakes) > 0 {
				if next := <-wakes; next.ProfileFingerprint != fingerprint {
					t.Fatal(next)
				}
			}
			if status == http.StatusNotFound && requests.Load() != 1 {
				t.Fatalf("404 requests=%d", requests.Load())
			}
			if strings.Contains(a.stderr.String(), "telemetry") || strings.Contains(a.stderr.String(), "unexpected remote control") {
				t.Fatal(a.stderr.String())
			}
		})
	}
}

func TestLockRemoteControllerTelemetryStartModes(t *testing.T) {
	for _, mode := range []string{"run", "hold", "probe"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Remote.Hold = mode == "hold"
			opts.Remote.Probe = mode == "probe"
			starts := make(chan wslockremote.Control, 1)
			a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
				if m.Type == wslockremote.ControlStart {
					starts <- m
					return fmt.Errorf("fixture stops after inspecting start")
				}
				return c.SendControl(m)
			}})
			start := spikeResult(t, "controller start feature inspection", starts)
			if got := wslockremote.HasFeature(start.Features, wslockremote.FeatureTelemetry); got != (mode == "run") {
				t.Fatalf("%s features=%v", mode, start.Features)
			}
			a.wait(t, 3)
		})
	}
}

func TestLockRemoteTelemetryForwarderDropsAndJoins(t *testing.T) {
	entered, joined := make(chan struct{}), make(chan struct{})
	f := newLockRemoteTelemetrySender("build", func(context.Context) remoteTelemetrySender {
		return func(ctx context.Context, body wsdashboard.LockTelemetryBody) error {
			if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > remoteTelemetryRequestTimeout {
				t.Error("request not bounded")
			}
			close(entered)
			<-ctx.Done() // Deliberately block until controller shutdown cancels HTTP.
			close(joined)
			return ctx.Err()
		}
	})
	t.Cleanup(f.close)
	f.offer(nil)
	frame := &wslockremote.TelemetryFrame{SampledAt: 1}
	f.offer(frame)
	wstestutil.WaitSignal(t, "forwarder entered HTTP", entered)
	for i := 0; i < 1000; i++ {
		f.offer(frame)
	}
	if len(f.frames) != 1 || cap(f.frames) != 1 {
		t.Fatal("telemetry queue not bounded")
	}
	f.close()
	wstestutil.WaitSignal(t, "blocked HTTP cancelled and joined", joined)
	wstestutil.WaitSignal(t, "forwarder stopped", f.done)
}

func TestLockRemoteTelemetryForwarderMissingDaemon(t *testing.T) {
	t.Setenv(wsstate.EnvCacheHome, wstestutil.CanonicalTempDir(t))
	f := newLockRemoteTelemetryForwarder("build")
	defer f.close()
	wstestutil.WaitSignal(t, "missing endpoint disables telemetry", f.done)
	for i := 0; i < 10; i++ {
		f.offer(&wslockremote.TelemetryFrame{})
	}
	if len(f.frames) != 0 {
		t.Fatal("missing daemon retained frames")
	}
}
