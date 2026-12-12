package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockControllerLaneFallbackSharesDefaultPool(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		name := "fallback"
		if disabled {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			events := make(chan wsdashboard.LockWakeBody, 32)
			telemetryDaemonEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
				var body wsdashboard.LockWakeBody
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				events <- body
				w.WriteHeader(http.StatusNoContent)
			})
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			root := wstestutil.CanonicalTempDir(t)
			profile := filepath.Join(root, "profile.json")
			controllerPut(t, profile, `{"lanes":{"default":{"max_concurrent":2}}}`)
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
			defer cancel()
			base := lockControllerOptions{Lane: "default", Domain: uuid.NewString(), LockRoot: root, ProfileFile: profile, Executable: self, Env: os.Environ(), Stdout: newControllerCapture(), Stderr: newControllerCapture()}
			held := make(chan struct{})
			done := make(chan int, 1)
			go func() {
				done <- runLockControllerCore(ctx, base, nil, lockControllerHooks{Hold: func(ctx context.Context) (int, string) {
					close(held)
					<-ctx.Done()
					return 0, wslock.OutcomePass
				}})
			}()
			t.Cleanup(func() { cancel(); spikeResult(t, "default holder joined", done) })
			wstestutil.WaitSignal(t, "default holder acquired", held)
			opts := base
			opts.Domain, opts.Lane, opts.DisableLaneFallback = uuid.NewString(), "heavy", disabled
			opts.Payload = []string{self, "remote-fixture", "hold-env", "0"}
			var resolution wslock.LaneResolution
			var acquired *wslock.Lease
			code := runLockControllerCore(ctx, opts, nil, lockControllerHooks{
				Resolved: func(res wslock.LaneResolution) error { resolution = res; return nil },
				Acquired: func(lease *wslock.Lease) { acquired = lease },
			})
			wantLane, wantSlot, wantCapacity := "default", 1, 2
			if disabled {
				wantLane, wantSlot, wantCapacity = "heavy", 0, 1
			}
			if code != 0 || acquired == nil || acquired.Slot != wantSlot || acquired.Capacity != wantCapacity || resolution.Lane != wantLane || resolution.Fallback == disabled {
				t.Fatalf("code=%d lease=%+v resolution=%+v stderr=%s", code, acquired, resolution, opts.Stderr.(*controllerCapture).String())
			}
			if _, err := os.Stat(filepath.Join(root, wantLane)); err != nil {
				t.Fatal(err)
			}
			if !disabled {
				if _, err := os.Stat(filepath.Join(root, "heavy")); !os.IsNotExist(err) {
					t.Fatal("fallback created heavy directory", err)
				}
			}
			for {
				b := spikeResult(t, "fallback wake", events)
				if b.Domain != opts.Domain {
					continue
				}
				if b.Lane != wantLane || b.LaneFallback == disabled || (!disabled && (b.RequestedLane != "heavy" || !strings.Contains(b.Notice, `using lane "default"`))) || (disabled && b.RequestedLane != "") {
					t.Fatalf("wake=%+v", b)
				}
				if b.Event == "released" {
					break
				}
			}
		})
	}
}

func TestLockControllerResolvedRefusalBeforeSupervisor(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	profile := filepath.Join(root, "profile.json")
	controllerPut(t, profile, `{"lanes":{"default":{}}}`)
	var failed error
	var failedCode int
	diagnostic := newControllerCapture()
	code := runLockControllerCore(context.Background(), lockControllerOptions{Lane: "heavy", Domain: uuid.NewString(), LockRoot: root, ProfileFile: profile,
		Executable: filepath.Join(root, "must-not-start"), Stderr: diagnostic}, nil, lockControllerHooks{
		Hold: func(context.Context) (int, string) { t.Error("hold started"); return 0, "" },
		Resolved: func(res wslock.LaneResolution) error {
			return wslockremote.CheckEffectiveHoldNesting([]wslockremote.HoldEntry{{Lane: "default"}}, res.Lane)
		},
		Fail: func(code int, err error) { failedCode, failed = code, err },
	})
	var nested *wslockremote.HoldNestingError
	if code != 2 || failedCode != 2 || !errors.As(failed, &nested) || remoteLockCode(errors.Join(errors.New("wrapped"), failed)) != "hold_nesting" {
		t.Fatal(code, failedCode, failed)
	}
	if _, err := os.Stat(filepath.Join(root, "default")); !os.IsNotExist(err) {
		t.Fatal("refusal created lane directory", err)
	}
}

func TestLockRemoteLaneFallbackHoldNesting(t *testing.T) {
	for _, mode := range []string{"run", "hold"} {
		for _, scenario := range []string{"refused", "declared", "no_default", "no_entries", "legacy_controller"} {
			t.Run(mode+"/"+scenario, func(t *testing.T) {
				root := wstestutil.CanonicalTempDir(t)
				locks, profile := filepath.Join(root, "locks"), filepath.Join(root, "profile.json")
				data := `{"lanes":{"default":{}}}`
				if scenario == "declared" {
					data = `{"lanes":{"default":{},"heavy":{}}}`
				}
				if scenario == "no_default" {
					data = `{"lanes":{"light":{}}}`
				}
				controllerPut(t, profile, data)
				p := startRemoteWorker(t, locks, profile, false)
				s := remoteStart(t, filepath.Join(root, "cache"), "key", "heavy", "hold-env", 0)
				s.Mode = mode
				s.Features = []string{wslockremote.FeatureLaneFallback}
				s.HoldEntries = []wslockremote.HoldEntry{{Profile: "outer", Host: "h", RemoteRoot: s.RemoteRoot, Lane: "default", LeaseID: "lease"}}
				if scenario == "no_entries" {
					s.HoldEntries = nil
				}
				if scenario == "legacy_controller" {
					s.Features = nil
				}
				p.send(t, s)
				if scenario == "refused" {
					m := p.control(t, wslockremote.ControlError)
					if m.Code != "hold_nesting" || !strings.HasPrefix(m.Text, "hold_nesting: active hold ") {
						t.Fatal(m)
					}
					p.wait(t, 1)
					if _, err := os.Stat(filepath.Join(locks, "default")); !os.IsNotExist(err) {
						t.Fatal("refused worker published lock directory", err)
					}
					return
				}
				wantLane, fallback := "heavy", false
				if scenario == "no_entries" {
					wantLane, fallback = "default", true
				}
				phase := "syncing"
				if mode == "hold" {
					phase = "held"
				}
				if fallback {
					m := p.state(t, "queued")
					if m.Position != 0 || m.Lane != wantLane || m.RequestedLane != "heavy" || !m.LaneFallback {
						t.Fatal(m)
					}
				}
				m := p.state(t, phase)
				if m.Lane != wantLane || m.LaneFallback != fallback || (!fallback && m.RequestedLane != "") {
					t.Fatal(m)
				}
				if mode == "run" {
					p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
					p.state(t, "running")
					p.state(t, "fetching")
				}
				p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
				exit := p.control(t, wslockremote.ControlExit)
				if exit.Lane != wantLane || exit.LaneFallback != fallback || (fallback && exit.RequestedLane != "heavy") {
					t.Fatal(exit)
				}
				p.wait(t, 0)
			})
		}
	}
}

func TestLockRemoteLaneFallbackQueuedSnapshot(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	locks, profile := filepath.Join(root, "locks"), filepath.Join(root, "profile.json")
	controllerPut(t, profile, `{"lanes":{"default":{"max_concurrent":1}}}`)
	holder := startRemoteWorker(t, locks, profile, false)
	s := remoteStart(t, filepath.Join(root, "cache"), "holder", "default", "hold-env", 0)
	s.Mode = wslockremote.ModeHold
	holder.send(t, s)
	holder.state(t, "held")
	p := startRemoteWorker(t, locks, profile, false)
	next := remoteStart(t, s.RemoteRoot, "next", "heavy", "hold-env", 0)
	next.Mode, next.Features = wslockremote.ModeHold, []string{wslockremote.FeatureLaneFallback}
	p.send(t, next)
	resolved := p.state(t, "queued")
	if resolved.Position != 0 || resolved.Lane != "default" || resolved.RequestedLane != "heavy" || !resolved.LaneFallback {
		t.Fatal(resolved)
	}
	for {
		queued := p.state(t, "queued")
		if queued.Position == 0 {
			continue
		}
		var lanes map[string]wslock.Snapshot
		if err := json.Unmarshal(queued.Lanes, &lanes); err != nil {
			t.Fatal(err)
		}
		if d := queued.DeclaredLanes["default"]; d.CapacityKnown == nil || !*d.CapacityKnown || !queued.CapacityKnown {
			t.Fatalf("queued evidence: %+v", queued)
		}
		if len(queued.DeclaredLanes) != 1 || queued.DeclaredLanes["default"].Capacity != 1 || len(lanes) != 1 || lanes["default"].Capacity != 1 || queued.Lane != "default" || queued.RequestedLane != "heavy" || !queued.LaneFallback {
			t.Fatalf("queued=%+v lanes=%v", queued, lanes)
		}
		break
	}
	holder.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	holder.control(t, wslockremote.ControlExit)
	holder.wait(t, 0)
	held := p.state(t, "held")
	if len(held.DeclaredLanes) != 1 || held.DeclaredLanes["default"].Capacity != 1 || held.Lane != "default" || held.RequestedLane != "heavy" || !held.LaneFallback {
		t.Fatalf("held=%+v", held)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	p.control(t, wslockremote.ControlExit)
	p.wait(t, 0)
}

func TestLockRemoteWakeLaneFallback(t *testing.T) {
	w := &lockWakes{changed: make(chan struct{}, 1), body: wsdashboard.LockWakeBody{Lane: "heavy", Profile: "p"}}
	w.remote("queued", wslockremote.Control{State: "queued", Lane: "default", RequestedLane: "heavy", LaneFallback: true})
	w.remote("queued", wslockremote.Control{State: "queued", Lane: "default", RequestedLane: "heavy", LaneFallback: true, DeclaredLanes: map[string]wslock.DeclaredLane{"default": {Capacity: 6, BaseCapacity: 2}}})
	// Controller-made cancel controls carry no lane fields; they must not clear the pair.
	w.remote("canceled", wslockremote.Control{State: "canceled"})
	var last wslockremote.Control
	if err := json.Unmarshal(w.body.Remote, &last); err != nil {
		t.Fatal(err)
	}
	if len(last.DeclaredLanes) != 1 || last.DeclaredLanes["default"].Capacity != 6 || last.DeclaredLanes["default"].BaseCapacity != 2 || w.body.Lane != "default" || w.body.RequestedLane != "heavy" || !w.body.LaneFallback || last.Lane != "default" || last.RequestedLane != "heavy" || !last.LaneFallback {
		t.Fatalf("body=%+v remote=%+v", w.body, last)
	}
}

func TestLockRemoteControllerLaneFallbackNestingAndHoldContext(t *testing.T) {
	for _, mode := range []string{"run", "hold"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			controllerPut(t, f.profile, `{"lanes":{"default":{}}}`)
			opts := f.opts
			opts.Remote.Hold = mode == "hold"
			opts.Payload = []string{f.self, "remote-fixture", "hold-env", "0"}
			entry := wslockremote.HoldEntry{Profile: "outer", Host: "fake-host", RemoteRoot: f.remote, Lane: "default", LeaseID: "lease"}
			raw, err := wslockremote.AppendHoldContext("", entry)
			if err != nil {
				t.Fatal(err)
			}
			opts.Env = append(opts.Env, wslockremote.HoldContextEnv+"="+raw)
			a := f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 2)
			want := "ws-mcp lock: " + (&wslockremote.HoldNestingError{Entry: entry}).Error()
			if !strings.Contains(a.stderr.String(), want) || strings.Contains(a.stderr.String(), "remote worker hold_nesting") {
				t.Fatal(a.stderr.String())
			}
			f.connections(t, 1) // Passed the pre-SSH requested-lane check.
			if _, err := os.Stat(filepath.Join(f.root, "default")); !os.IsNotExist(err) {
				t.Fatal("refused worker touched pool", err)
			}
		})
	}
}

func TestLockRemoteHoldRecordsEffectiveLane(t *testing.T) {
	f := newControllerFixture(t)
	controllerPut(t, f.profile, `{"lanes":{"default":{}}}`)
	opts := f.opts
	opts.Remote.Hold = true
	opts.Payload = []string{f.self, "remote-fixture", "hold-env", "0"}
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 0)
	var env map[string]string
	if err := json.Unmarshal([]byte(strings.TrimSpace(a.out.String())), &env); err != nil {
		t.Fatal(err, a.out.String())
	}
	entries, err := wslockremote.ParseHoldContext(env[wslockremote.HoldContextEnv])
	if err != nil || len(entries) != 1 || entries[0].Lane != "heavy" || entries[0].EffectiveLane != "default" {
		t.Fatal(entries, err)
	}
}

func TestLockRemotePrepareHoldEntriesTargetFilter(t *testing.T) {
	f := newControllerFixture(t)
	for _, probe := range []bool{false, true} {
		opts := f.opts
		opts.Remote.Probe = probe
		entries := []wslockremote.HoldEntry{
			{Profile: "p", Host: "fake-host", RemoteRoot: f.remote, Lane: "default", LeaseID: "one"},
			{Profile: "p", Host: "other", RemoteRoot: f.remote, Lane: "default", LeaseID: "two"},
			{Profile: "p", Host: "fake-host", RemoteRoot: "/other", Lane: "default", LeaseID: "three"},
		}
		raw, _ := json.Marshal(entries)
		opts.Env = append(opts.Env, wslockremote.HoldContextEnv+"="+string(raw))
		_, start, err := prepareLockRemote(&opts)
		if err != nil {
			t.Fatal(err)
		}
		if probe {
			if len(start.HoldEntries) != 0 {
				t.Fatal(start.HoldEntries)
			}
		} else if len(start.HoldEntries) != 1 || start.HoldEntries[0].LeaseID != "one" {
			t.Fatal(start.HoldEntries)
		}
	}
}
