package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Called only by the test binary's real-worker dispatch, before any controller
// starts. Environment fault selection never enters the production binary.
func installRemoteWorkerProofFault() {
	switch os.Getenv("LOCK_PROOF_FAULT") {
	case "fence":
		installLockProofFault(&wslock.ProofChurnError{Attempts: 5}, errors.Join(wslock.ErrDomainNotEmpty, &wslock.ProofChurnError{Attempts: 5}))
	case "release":
		installLockProofFault(nil, &wslock.ProofChurnError{Attempts: 5})
	}
}

func TestLockRemoteWorkerRetainedResult(t *testing.T) {
	for _, fault := range []string{"fence", "release"} {
		for _, code := range []int{0, 17} {
			name := fault + "-pass"
			if code != 0 {
				name = fault + "-fail"
			}
			t.Run(name, func(t *testing.T) {
				t.Setenv("LOCK_PROOF_FAULT", fault)
				root := wstestutil.CanonicalTempDir(t)
				p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
				s := remoteStart(t, root, "retained", "default", "hold-env", code)
				s.StdinOpen = false
				s.Features = []string{wslockremote.FeatureResultRetained}
				p.send(t, s)
				retainedWorkerState(t, p, "syncing")
				p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
				fetching := retainedWorkerState(t, p, "fetching")
				if _, got, ok := parseRemoteExitCode(fetching.Code); !ok || got != code || fetching.Outcome != wslock.OutcomeFromExit(code) {
					t.Fatalf("fetching=%+v", fetching)
				}
				p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
				retained := retainedWorkerState(t, p, wslockremote.StateResultRetained)
				if _, got, ok := parseRemoteExitCode(retained.Code); !ok || got != code || retained.Outcome != fetching.Outcome {
					t.Fatalf("retained=%+v", retained)
				}
				p.wait(t, 0)
				for m := range p.c.Controls() {
					if m.Type == wslockremote.ControlExit {
						t.Fatalf("cleanup acknowledged: %+v", m)
					}
				}
			})
		}
	}
}

func TestLockRemoteWorkerProofChurnLegacy(t *testing.T) {
	t.Setenv("LOCK_PROOF_FAULT", "fence")
	root := wstestutil.CanonicalTempDir(t)
	p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
	s := remoteStart(t, root, "legacy", "default", "hold-env", 0)
	s.StdinOpen = false
	p.send(t, s)
	retainedWorkerState(t, p, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	sawError := false
	for m := range p.c.Controls() {
		if m.Type == wslockremote.ControlState && (m.State == "fetching" || m.State == wslockremote.StateResultRetained) {
			t.Fatalf("legacy fetched: %+v", m)
		}
		if m.Type == wslockremote.ControlExit {
			t.Fatalf("legacy cleanup acknowledged: %+v", m)
		}
		if m.Type == wslockremote.ControlError {
			sawError = true
		}
	}
	p.wait(t, 1)
	if !sawError {
		t.Fatal("missing legacy error")
	}
}

func TestLockRemoteWorkerRetainedDisconnect(t *testing.T) {
	t.Setenv("LOCK_PROOF_FAULT", "fence")
	root := wstestutil.CanonicalTempDir(t)
	p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
	s := remoteStart(t, root, "disconnect", "default", "hold-env", 0)
	s.StdinOpen = false
	s.Features = []string{wslockremote.FeatureResultRetained}
	p.send(t, s)
	retainedWorkerState(t, p, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	retainedWorkerState(t, p, "fetching")
	// EOF at the open fetch boundary cancels the worker run context. No Finish
	// is delivered, so the final retained marker is unreachable.
	_ = p.stdin.Close()
	for m := range p.c.Controls() {
		if m.Type == wslockremote.ControlExit || m.Type == wslockremote.ControlState && m.State == wslockremote.StateResultRetained {
			t.Fatalf("disconnect completed: %+v", m)
		}
	}
	p.wait(t, 1)
}

// Inspect every frame before the marker too: the general state helper ignores
// other controls and could otherwise hide an early cleanup acknowledgement.
func retainedWorkerState(t *testing.T, p *remoteWorkerProcess, state string) wslockremote.Control {
	t.Helper()
	for {
		m := spikeResult(t, "retained worker state "+state, p.c.Controls())
		switch m.Type {
		case wslockremote.ControlExit, wslockremote.ControlError, "":
			t.Fatalf("unexpected frame before %s: %+v", state, m)
		case wslockremote.ControlState:
			if m.State == state {
				return m
			}
		}
	}
}
