package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteWorkerValidatedCapacityProfiles(t *testing.T) {
	cases := []struct {
		name, body, lane string
		known            bool
	}{
		{"missing", "", "default", false},
		{"malformed", "{", "default", false},
		{"missing-lanes", `{}`, "default", false},
		{"negative", `{"lanes":{"default":{"max_concurrent":-2}}}`, "default", false},
		{"overflow", `{"lanes":{"default":{"max_concurrent":65}}}`, "default", false},
		{"fallback-invalid", `{"lanes":{"default":{"max_concurrent":-2}}}`, "requested", false},
		{"explicit-one", `{"lanes":{"default":{"max_concurrent":1}}}`, "default", true},
		{"valid-built-in", `{"lanes":{}}`, "default", true},
	}
	for _, mode := range []string{"run", "hold"} {
		for _, tc := range cases {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				root := wstestutil.CanonicalTempDir(t)
				profile := filepath.Join(root, "profile.json")
				if tc.body != "" {
					controllerPut(t, profile, tc.body)
				}
				p := startRemoteWorker(t, filepath.Join(root, "locks"), profile, false)
				start := remoteStart(t, filepath.Join(root, "cache"), "key", tc.lane, "hold-env", 0)
				start.Features = []string{wslockremote.FeatureLaneFallback}
				phase := "syncing"
				if mode == "hold" {
					start.Mode = wslockremote.ModeHold
					phase = "held"
				}
				p.send(t, start)
				state := p.state(t, phase)
				d := state.DeclaredLanes["default"]
				if d.CapacityKnown == nil || *d.CapacityKnown != tc.known || state.CapacityKnown != tc.known {
					t.Fatalf("state: %+v declaration: %+v", state, d)
				}
				w := &lockWakes{}
				w.remote(phase, state)
				var relayed struct {
					Declared map[string]wslock.DeclaredLane `json:"declared_lanes"`
				}
				if err := json.Unmarshal(w.body.Remote, &relayed); err != nil {
					t.Fatal(err)
				}
				if got := relayed.Declared["default"]; got.CapacityKnown == nil || *got.CapacityKnown != tc.known {
					t.Fatalf("relay: %s", w.body.Remote)
				}
				if tc.lane == "requested" && (state.Lane != "default" || !state.LaneFallback) {
					t.Fatal("fallback missing", state)
				}
				if mode == "run" {
					p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
					p.state(t, "running")
					fetching := p.state(t, "fetching")
					if fetching.CapacityKnown != tc.known {
						t.Fatal(fetching)
					}
				}
				p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
				exit := p.control(t, wslockremote.ControlExit)
				if exit.CapacityKnown != tc.known {
					t.Fatal(exit)
				}
				p.wait(t, 0)
			})
		}
	}
}

func TestRemoteWorkerCapacityEvidenceCopies(t *testing.T) {
	known := false
	r := &remoteRun{}
	table := map[string]wslock.DeclaredLane{"default": {Capacity: 1, CapacityKnown: &known}}
	r.hooks().Configured(1, 0, false, table)
	known = true
	control := r.stateControl("queued", nil, "")
	if control.CapacityKnown || control.DeclaredLanes["default"].KnownCapacity() {
		t.Fatal("configured pointer alias")
	}
	*control.DeclaredLanes["default"].CapacityKnown = true
	if r.stateControl("held", nil, "").CapacityKnown || r.exitControl(0).CapacityKnown {
		t.Fatal("control pointer alias")
	}
}

func TestRemoteWorkerQueuedCapacityFallback(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	locks, profile := filepath.Join(root, "locks"), filepath.Join(root, "absent")
	holder := startRemoteWorker(t, locks, profile, false)
	start := remoteStart(t, filepath.Join(root, "cache"), "holder", "default", "hold-env", 0)
	start.Mode = wslockremote.ModeHold
	holder.send(t, start)
	holder.state(t, "held")
	p := startRemoteWorker(t, locks, profile, false)
	next := remoteStart(t, start.RemoteRoot, "next", "default", "hold-env", 0)
	next.Mode = wslockremote.ModeHold
	p.send(t, next)
	for {
		queued := p.state(t, "queued")
		if queued.Position == 0 {
			continue
		}
		d := queued.DeclaredLanes["default"]
		if d.CapacityKnown == nil || *d.CapacityKnown || queued.CapacityKnown {
			t.Fatalf("queued fallback: %+v declaration: %+v", queued, d)
		}
		break
	}
	holder.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	holder.control(t, wslockremote.ControlExit)
	holder.wait(t, 0)
	held := p.state(t, "held")
	if held.CapacityKnown {
		t.Fatal(held)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	exit := p.control(t, wslockremote.ControlExit)
	if exit.CapacityKnown {
		t.Fatal(exit)
	}
	p.wait(t, 0)
}
