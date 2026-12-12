package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Protocol faults are ordered by the controller's Run/Open/Finish frames,
// never by elapsed time. The missing-code variant leaves payloadEnded false.
func retainedControllerProtocolFixture(c *wslockremote.Conn, mode string) {
	marker := wslockremote.Control{Type: wslockremote.ControlState, State: wslockremote.StateResultRetained, Code: 23, Outcome: wslock.OutcomeFail}
	if mode == "retained-queued" {
		_ = c.SendControl(marker)
		return
	}
	_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing"})
	<-c.Controls()
	if mode == "retained-before-fetching" {
		_ = c.SendControl(marker)
		return
	}
	_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
	if mode == "retained-running" {
		_ = c.SendControl(marker)
		return
	}
	fetching := wslockremote.Control{Type: wslockremote.ControlState, State: "fetching", Code: 23, Outcome: wslock.OutcomeFail}
	if mode == "retained-native" {
		fetching.Code = 257
	}
	if mode == "retained-missing-payload" {
		fetching.Code = "unknown"
	}
	_ = c.SendControl(fetching)
	for req := range c.Controls() {
		if req.Type == wslockremote.ControlOpen {
			// Open proves transfer is still pending: no bytes or EOF are supplied.
			if mode == "retained-before-finish" {
				_ = c.SendControl(marker)
				return
			}
			if mode == "retained-eof-during-fetch" {
				return
			}
			c.Channel(req.Channel).Reset("fixture fetch failure")
		}
		if req.Type != wslockremote.ControlFinish {
			continue
		}
		switch mode {
		case "retained-eof", "retained-write-error":
			return
		case "retained-code":
			marker.Code = 24
		case "retained-native":
			marker.Code = 256 // 256 and 257 both normalize to portable exit 1
		case "retained-outcome":
			marker.Outcome = wslock.OutcomePass
		case "retained-invalid-outcome":
			marker.Outcome = "unrecognized"
		case "retained-invalid-code":
			marker.Code = "23"
		}
		_ = c.SendControl(marker)
		return
	}
}

func retainedControllerFinal(t *testing.T, events chan wsdashboard.LockWakeBody, event, outcome string, code int, state string) wsdashboard.LockWakeBody {
	t.Helper()
	close(events)
	var final wsdashboard.LockWakeBody
	terminals := 0
	for ev := range events {
		if ev.Event == wslockremote.StateResultRetained || strings.Contains(string(ev.Remote), wslockremote.StateResultRetained) {
			t.Fatalf("wire-only state published: %+v", ev)
		}
		if ev.FinishedAt != 0 {
			final = ev
			terminals++
		}
	}
	if terminals != 1 || final.Event != event || final.Outcome != outcome || final.ExitCode == nil || *final.ExitCode != code {
		t.Fatalf("terminal count=%d wake=%+v", terminals, final)
	}
	var remote struct {
		State               string `json:"state"`
		CleanupAcknowledged bool   `json:"cleanup_acknowledged"`
	}
	if err := json.Unmarshal(final.Remote, &remote); err != nil {
		t.Fatal(err)
	}
	if remote.CleanupAcknowledged || event == "released" && remote.State != "released" {
		t.Fatalf("cleanup/state=%s", final.Remote)
	}
	if state != "" && (final.FetchStatus == nil || final.FetchStatus.State != state) {
		t.Fatalf("fetch=%+v want=%s", final.FetchStatus, state)
	}
	return final
}

func TestLockRemoteControllerRetainedResult(t *testing.T) {
	for _, fault := range []string{"fence", "release"} {
		for _, status := range []string{wslock.FetchOK, wslock.FetchPartial, wslock.FetchFailed, wslock.FetchSkipped} {
			for _, code := range []int{0, 17} {
				t.Run(fault+"/"+status+"/"+strconv.Itoa(code), func(t *testing.T) {
					f := newControllerFixture(t)
					opts := f.opts
					opts.Env = append(opts.Env, "LOCK_PROOF_FAULT="+fault)
					opts.Payload = []string{f.self, "remote-fixture", "normal", strconv.Itoa(code)}
					controllerPut(t, filepath.Join(f.work, "tree", "input"), "source")
					opts.Remote.Sync = []string{"tree"}
					if status != wslock.FetchSkipped {
						opts.Remote.Fetch = []string{"tree/result"}
					}
					if status == wslock.FetchPartial {
						opts.Remote.Fetch = append(opts.Remote.Fetch, "absent")
					}
					if status == wslock.FetchFailed {
						controllerPut(t, filepath.Join(f.work, "blocked"), "file blocks destination")
						opts.Remote.FetchDest = "blocked/nested"
					}
					events := make(chan wsdashboard.LockWakeBody, 128)
					a := f.start(t, opts, lockRemoteControllerDeps{Wakes: controllerWakeEvents(events), LookRsync: func() string { return "" }})
					a.wait(t, code)
					outcome, fetch, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, code)
					if !ok || outcome != wslock.OutcomeFromExit(code) || fetch == nil || fetch.State != status {
						t.Fatalf("result=%s", a.stderr.String())
					}
					retainedControllerFinal(t, events, "released", outcome, code, status)
				})
			}
		}
	}
}

func TestLockRemoteControllerRetainedStartModes(t *testing.T) {
	for _, mode := range []string{"run", "hold", "probe"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Remote.Hold, opts.Remote.Probe = mode == "hold", mode == "probe"
			starts := make(chan wslockremote.Control, 1)
			a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
				if m.Type == wslockremote.ControlStart {
					starts <- m
					return errors.New("fixture stops after start")
				}
				return c.SendControl(m)
			}})
			start := spikeResult(t, "retained token", starts)
			if wslockremote.HasFeature(start.Features, wslockremote.FeatureResultRetained) != (mode == "run") {
				t.Fatalf("features=%v", start.Features)
			}
			a.wait(t, 3)
		})
	}
}

func TestLockRemoteControllerRejectsRetainedMarker(t *testing.T) {
	for _, mode := range []string{"code", "native", "outcome", "invalid-outcome", "invalid-code", "before-finish", "queued", "before-fetching", "running", "missing-payload", "hold", "probe"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=retained-"+mode)
			if mode == "before-finish" {
				opts.Remote.Fetch = []string{"pending"}
			}
			if mode == "hold" || mode == "probe" {
				opts.Remote.Hold = mode == "hold"
				opts.Remote.Probe = mode == "probe"
				opts.Env = append(f.opts.Env, "LOCK_CONTROLLER_PROTOCOL=retained-queued")
			}
			events := make(chan wsdashboard.LockWakeBody, 128)
			a := f.start(t, opts, lockRemoteControllerDeps{Wakes: controllerWakeEvents(events)})
			a.wait(t, 3)
			if !strings.Contains(a.stderr.String(), "unexpected remote state") {
				t.Fatal(a.stderr.String())
			}
			close(events)
			for ev := range events {
				if ev.Event == "released" || ev.Event == wslockremote.StateResultRetained {
					t.Fatalf("invalid terminal: %+v", ev)
				}
			}
		})
	}
}

func TestLockRemoteControllerRetainedLegacyDisconnect(t *testing.T) {
	for _, mode := range []string{"eof", "eof-during-fetch", "write-error", "eof-skipped"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Remote.Fetch = []string{"logs"}
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=retained-"+mode)
			if mode == "eof-skipped" {
				opts.Remote.Fetch = nil
				opts.Env = append(f.opts.Env, "LOCK_CONTROLLER_PROTOCOL=retained-eof")
			}
			events := make(chan wsdashboard.LockWakeBody, 128)
			deps := lockRemoteControllerDeps{Wakes: controllerWakeEvents(events)}
			if mode == "write-error" {
				deps.SendControl = func(c *wslockremote.Conn, m wslockremote.Control) error {
					if m.Type == wslockremote.ControlFinish {
						return errors.New("fixture finish write failure")
					}
					return c.SendControl(m)
				}
			}
			a := f.start(t, opts, deps)
			a.wait(t, 23)
			outcome, fetch, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, 23)
			wantState := wslock.FetchFailed
			if mode == "eof-skipped" {
				wantState = wslock.FetchSkipped
			}
			if !ok || outcome != wslock.OutcomeFail || fetch == nil || fetch.State != wantState || (wantState == wslock.FetchFailed && !strings.Contains(fetch.Error, "remote fetch connection lost")) {
				t.Fatal(a.stderr.String())
			}
			retainedControllerFinal(t, events, "canceled", outcome, 23, wantState)
		})
	}
}

func TestLockRemoteControllerRetainedTerminalBeforeWriteError(t *testing.T) {
	f := newControllerFixture(t)
	opts := f.opts
	opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=retained-accepted")
	events := make(chan wsdashboard.LockWakeBody, 128)
	released := make(chan struct{})
	writerLimit, cancelWriter := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 2*time.Minute))
	defer cancelWriter()
	deps := lockRemoteControllerDeps{Wakes: func(o lockControllerOptions) *lockWakes {
		return newLockWakesSender(o, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
			return func(_ context.Context, b wsdashboard.LockWakeBody) {
				events <- b
				if b.Event == "released" {
					close(released)
				}
			}
		})
	}, SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
		if err := c.SendControl(m); err != nil {
			return err
		}
		if m.Type == wslockremote.ControlFinish {
			// The peer sends its marker then closes immediately. Hold the writer's
			// failure until the terminal wake proves the controller accepted it.
			select {
			case <-released:
			case <-writerLimit.Done():
				return writerLimit.Err()
			}
			return errors.New("late fixture write failure")
		}
		return nil
	}}
	a := f.start(t, opts, deps)
	a.wait(t, 23)
	retainedControllerFinal(t, events, "released", wslock.OutcomeFail, 23, wslock.FetchSkipped)
}
