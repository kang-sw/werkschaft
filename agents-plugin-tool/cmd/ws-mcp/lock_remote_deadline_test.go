package main

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestLockRemoteDeadlineFetchAndStop(t *testing.T) {
	for _, mode := range []string{"timeout", "profile-timeout", "stopped", "fail", "missing"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			controllerPut(t, filepath.Join(f.work, "tree", "input"), "source")
			opts.Remote.Sync = []string{"tree"}
			opts.Remote.Fetch = []string{"tree", "tree/input"}
			wantCode, wantOutcome := 23, wslock.OutcomeFail
			if mode == "timeout" || mode == "profile-timeout" || mode == "stopped" {
				opts.Payload = []string{f.self, "remote-fixture", "tree", "0"}
				if mode == "timeout" || mode == "profile-timeout" {
					opts.Timeout = time.Second
					wantCode, wantOutcome = 124, wslock.OutcomeTimeout
					if mode == "profile-timeout" {
						opts.Timeout = 0
						f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, DefaultTimeoutSec: 1, SyncDriver: wslockremote.SyncDriverTar}})
					}
				} else {
					wantCode, wantOutcome = 1, wslock.OutcomeStopped
				}
			} else {
				opts.Payload = []string{f.self, "remote-fixture", "normal", "23"}
			}
			if mode == "missing" {
				opts.Remote.Fetch = []string{"absent", "tree/result", "tree/input"}
			}
			events := make(chan wsdashboard.LockWakeBody, 128)
			a := f.start(t, opts, lockRemoteControllerDeps{Wakes: controllerWakeEvents(events), LookRsync: func() string { return "" }})
			// Cancellation needs a running payload. A deadline may legitimately
			// expire during child startup, before READY, on a loaded runner.
			// Both timeout paths still prove exit 124, fetch, and lease release.
			if mode == "stopped" {
				a.out.line(t, "READY ")
				a.cancel()
			}
			a.wait(t, wantCode)
			outcome, status, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, wantCode)
			if !ok || outcome != wantOutcome || status == nil {
				t.Fatalf("result=%s", a.stderr.String())
			}
			wantState := wslock.FetchOK
			if mode == "missing" {
				wantState = wslock.FetchPartial
				if !reflect.DeepEqual(status.Missing, []string{"absent"}) {
					t.Fatal(status)
				}
			}
			if status.State != wantState || len(status.Fetched) != 2 {
				t.Fatalf("fetch=%+v", status)
			}
			for _, p := range status.Fetched {
				if _, err := os.Stat(filepath.Join(f.work, filepath.FromSlash(p))); err != nil {
					t.Fatal(err)
				}
			}
			var final wsdashboard.LockWakeBody
			for final.FinishedAt == 0 {
				final = spikeResult(t, "terminal wake", events)
			}
			if final.Outcome != wantOutcome || final.FetchStatus == nil || final.FetchStatus.State != wantState {
				t.Fatalf("wake=%+v", final)
			}
			remoteEmpty(t, f.root, opts.Lane, opts.Domain)
			// A second real worker proves release, rather than just disappearance from output.
			next := startRemoteWorker(t, f.root, f.profile, false)
			next.send(t, remoteStart(t, f.remote, "next", opts.Lane, "hold", 0))
			next.state(t, "syncing")
			next.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
			next.control(t, wslockremote.ControlExit)
			next.wait(t, 0)
		})
	}
}

func TestLockRemoteDefaultTimeoutAndOldWorker(t *testing.T) {
	for _, invocation := range []int{0, 7} {
		t.Run(strconv.Itoa(invocation), func(t *testing.T) {
			f := newControllerFixture(t)
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, DefaultTimeoutSec: 3}})
			opts := f.opts
			opts.Timeout = time.Duration(invocation) * time.Second
			opts.Payload = []string{f.self, "remote-fixture", "hold", "0"}
			p, start, err := prepareLockRemote(&opts)
			want := p.EffectiveTimeoutSec(invocation)
			if err != nil || start.TimeoutSec != want || opts.Timeout != time.Duration(want)*time.Second {
				t.Fatalf("start=%+v opts=%+v err=%v", start, opts, err)
			}
			events := make(chan wsdashboard.LockWakeBody, 128)
			startPath := filepath.Join(wstestutil.CanonicalTempDir(t), "start.json")
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=fetch-failure", "LOCK_CONTROLLER_START="+startPath)
			a := f.start(t, opts, lockRemoteControllerDeps{Wakes: controllerWakeEvents(events)})
			a.wait(t, 23)
			body, err := os.ReadFile(startPath)
			var framed wslockremote.Control
			if err != nil || json.Unmarshal(body, &framed) != nil || framed.TimeoutSec != want {
				t.Fatalf("framed start=%s err=%v", body, err)
			}
			var final wsdashboard.LockWakeBody
			for final.FinishedAt == 0 {
				final = spikeResult(t, "terminal wake", events)
			}
			if final.TimeoutSec != want {
				t.Fatalf("wake timeout=%d want=%d", final.TimeoutSec, want)
			}
		})
	}
	f := newControllerFixture(t)
	opts := f.opts
	opts.Timeout = time.Second
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "start")
	opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=old-worker", "LOCK_CONTROLLER_START="+path)
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 3)
	if !strings.Contains(a.stderr.String(), "lacks deadline") || !strings.Contains(a.stderr.String(), "remote_bin_path") {
		t.Fatal(a.stderr.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("old worker received start: %v", err)
	}
}

func TestLockRemoteFetchTransportFailureKeepsExit(t *testing.T) {
	f := newControllerFixture(t)
	opts := f.opts
	opts.Remote.Fetch = []string{"logs"}
	opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=fetch-failure")
	events := make(chan wsdashboard.LockWakeBody, 128)
	a := f.start(t, opts, lockRemoteControllerDeps{Wakes: controllerWakeEvents(events)})
	a.wait(t, 23)
	outcome, status, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, 23)
	if !ok || outcome != wslock.OutcomeFail || status == nil || status.State != wslock.FetchFailed || !strings.Contains(status.Error, "fixture fetch transport failure") {
		t.Fatalf("stderr=%s", a.stderr.String())
	}
	var final wsdashboard.LockWakeBody
	for final.FinishedAt == 0 {
		final = spikeResult(t, "terminal wake", events)
	}
	if final.Notice != status.Error || final.FetchStatus == nil || final.FetchStatus.Error != status.Error {
		t.Fatalf("wake=%+v status=%+v", final, status)
	}
}

func TestRemoteWorkerDeadlineSurvivesSilentController(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	locks, profile := filepath.Join(root, "locks"), filepath.Join(root, "absent")
	p := startRemoteWorker(t, locks, profile, false)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "tree", 0)
	// Drop controller traffic without EOF: the 60-second watchdog cannot pre-empt
	// this payload's own one-second deadline. This is the test's timeout itself.
	s.TimeoutSec = 1
	remoteHold(t, p, s)
	identity := remoteIdentity(t, locks, "lane", s.Domain)
	p.stdin.drop.Store(true)
	// Worker must fence before requesting fetch, even when the controller is silent.
	m := p.state(t, "fetching")
	if m.Code != float64(124) || m.Outcome != wslock.OutcomeTimeout {
		t.Fatal(m)
	}
	remoteDomainEmpty(t, identity)
	// Simulate final disconnect so fetch cannot keep the remote lease alive.
	_ = p.stdin.Close()
	p.wait(t, 0)
	remoteEmpty(t, locks, "lane", s.Domain)
	next := startRemoteWorker(t, locks, profile, false)
	s.Domain = uuid.NewString()
	s.TimeoutSec = 0
	next.send(t, s)
	next.state(t, "syncing")
	next.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	next.control(t, wslockremote.ControlExit)
	next.wait(t, 0)
}

// Additive fields remain invisible to a frozen version-1 decoder.
func TestRemoteControlDeadlineFieldsT0(t *testing.T) {
	raw, err := json.Marshal(wslockremote.Control{Type: wslockremote.ControlStart, TimeoutSec: 3, Outcome: wslock.OutcomeTimeout, Features: []string{"deadline", "fetch_always"}})
	var old struct {
		Type string `json:"type"`
	}
	if err != nil || json.Unmarshal(raw, &old) != nil || old.Type != wslockremote.ControlStart || wslockremote.ProtocolVersion != 1 {
		t.Fatal(string(raw), err)
	}
}
