package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWave2aCLIValidationBeforeDomain(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, "ran")
	for _, priority := range []string{"urgent", "USER", ""} {
		t.Run("priority="+priority, func(t *testing.T) {
			domain := uuid.NewString()
			stderr := newControllerCapture()
			code := lockMain([]string{"--domain", domain, "--lock-root", root, "--priority", priority, "--", "unused"}, nil, io.Discard, stderr)
			if code != 2 || !strings.Contains(stderr.String(), "invalid priority") {
				t.Fatalf("code=%d stderr=%q", code, stderr.String())
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("payload marker created: %v", err)
			}
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("lock root touched on invalid priority: %v", entries)
			}
		})
	}
}

func TestWave2aLocalGateEnvAndWakes(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, "tree"), 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "profile.json")
	if err := os.WriteFile(profile, []byte(`{"lanes":{"heavy":{"max_concurrent":2,"max_cores":4}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	out, stderr := newControllerCapture(), newControllerCapture()
	var gotNotice string
	var gotLease *wslock.Lease
	opts := lockControllerOptions{
		Domain:       uuid.NewString(),
		Lane:         "heavy",
		Priority:     wslock.PriorityUser,
		Exclusive:    true,
		JobBreakaway: true,
		LockRoot:     root,
		ProfileFile:  profile,
		Executable:   self,
		Env:          append(os.Environ(), "WS_SYS_LOCK_WORK_DIR="+work),
		Stdin:        strings.NewReader("ok"),
		Stdout:       out,
		Stderr:       stderr,
		Payload:      []string{self, "remote-fixture", "normal", "0"},
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
	defer cancel()
	code := runLockControllerCore(ctx, opts, nil, lockControllerHooks{
		Notice: func(text string) { gotNotice = text },
		Acquired: func(lease *wslock.Lease) {
			gotLease = &wslock.Lease{
				Capacity: lease.Capacity, Slot: lease.Slot, Slots: append([]int(nil), lease.Slots...),
				Exclusive: lease.Exclusive, Priority: lease.Priority,
			}
		},
	})
	if code != 0 {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, out.String(), stderr.String())
	}
	if !strings.Contains(gotNotice, "reserved resource controls") || !strings.Contains(stderr.String(), "ws-mcp lock: notice:") {
		t.Fatalf("notice=%q stderr=%q", gotNotice, stderr.String())
	}
	if gotLease == nil || gotLease.Capacity != 2 || gotLease.Slot != 0 || !reflect.DeepEqual(gotLease.Slots, []int{0, 1}) || !gotLease.Exclusive || gotLease.Priority != wslock.PriorityUser {
		t.Fatalf("lease=%+v", gotLease)
	}
	var info map[string]string
	scanner := bufio.NewScanner(strings.NewReader(out.String()))
	if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &info) != nil {
		t.Fatalf("stdout=%s", out.String())
	}
	if info["WS_LOCK_SLOT"] != "0" || info["WS_LOCK_SLOTS"] != "0,1" || info["WS_LOCK_CAPACITY"] != "2" || info["WS_LOCK_EXCLUSIVE"] != "1" || info["WS_LOCK_PRIORITY"] != "user" {
		t.Fatalf("gate env=%+v", info)
	}

	var bodies []wsdashboard.LockWakeBody
	w := newLockWakesSender(opts, gotNotice, func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
		return func(_ context.Context, b wsdashboard.LockWakeBody) { bodies = append(bodies, b) }
	})
	w.configure(2, true, gotNotice)
	w.send("waiting")
	w.lease(gotLease)
	w.send("acquired")
	w.finish("released", wslock.OutcomePass, 0, "")
	w.close()
	if len(bodies) != 3 {
		t.Fatalf("wakes=%+v", bodies)
	}
	if bodies[0].Capacity != 2 || !bodies[0].Exclusive || bodies[0].Priority != wslock.PriorityUser || !bodies[0].JobBreakaway {
		t.Fatalf("waiting wake=%+v", bodies[0])
	}
	if bodies[1].Capacity != 2 || bodies[1].Slot != 0 || !reflect.DeepEqual(bodies[1].Slots, []int{0, 1}) || !bodies[1].Exclusive || bodies[1].Priority != wslock.PriorityUser || !bodies[1].JobBreakaway {
		t.Fatalf("acquired wake=%+v", bodies[1])
	}
	if bodies[2].Capacity != 2 || bodies[2].Slot != 0 || !reflect.DeepEqual(bodies[2].Slots, []int{0, 1}) || !bodies[2].Exclusive || bodies[2].Priority != wslock.PriorityUser || !bodies[2].JobBreakaway {
		t.Fatalf("released wake=%+v", bodies[2])
	}
}

func TestWave2aRemoteOldWorkerFeatureGating(t *testing.T) {
	t.Run("default-options-succeed", func(t *testing.T) {
		f := newControllerFixture(t)
		opts := f.opts
		startPath := filepath.Join(t.TempDir(), "start.json")
		opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=old-worker-no-wave2a", "LOCK_CONTROLLER_START="+startPath)
		a := f.start(t, opts, lockRemoteControllerDeps{})
		a.wait(t, 0)
		if _, err := os.Stat(startPath); err != nil {
			t.Fatalf("old worker did not receive default start: %v", err)
		}
	})
	for _, tc := range []struct {
		name   string
		mutate func(*lockControllerOptions)
	}{
		{"exclusive", func(o *lockControllerOptions) { o.Exclusive = true }},
		{"priority-user", func(o *lockControllerOptions) { o.Priority = wslock.PriorityUser }},
		{"job-breakaway", func(o *lockControllerOptions) { o.JobBreakaway = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			tc.mutate(&opts)
			startPath := filepath.Join(t.TempDir(), "start.json")
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=old-worker-no-wave2a", "LOCK_CONTROLLER_START="+startPath)
			a := f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 3)
			stderr := a.stderr.String()
			if !strings.Contains(stderr, "wave2a_options") || !strings.Contains(stderr, "remote_bin_path") {
				t.Fatalf("missing upgrade diagnostic: %s", stderr)
			}
			if _, err := os.Stat(startPath); !os.IsNotExist(err) {
				t.Fatalf("old worker received ControlStart despite missing wave2a_options: %v", err)
			}
		})
	}
}

func TestWave2aRemoteEndToEndForwardingAndWakes(t *testing.T) {
	f := newControllerFixture(t)
	controllerPut(t, filepath.Join(f.work, "tree", "input"), "source")
	opts := f.opts
	opts.Remote.Sync = []string{"tree"}
	opts.Remote.Fetch = []string{"tree/result"}
	opts.Exclusive = true
	opts.Priority = wslock.PriorityUser
	opts.JobBreakaway = true
	events := make(chan wsdashboard.LockWakeBody, 128)
	a := f.start(t, opts, lockRemoteControllerDeps{
		Wakes:     controllerWakeEvents(events),
		LookRsync: func() string { return "" },
	})
	a.wait(t, 0)
	var info map[string]string
	scanner := bufio.NewScanner(strings.NewReader(a.out.String()))
	if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &info) != nil {
		t.Fatalf("stdout=%s stderr=%s", a.out.String(), a.stderr.String())
	}
	if info["WS_LOCK_SLOT"] != "0" || info["WS_LOCK_SLOTS"] != "0,1" || info["WS_LOCK_CAPACITY"] != "2" || info["WS_LOCK_EXCLUSIVE"] != "1" || info["WS_LOCK_PRIORITY"] != "user" {
		t.Fatalf("remote gate env=%+v", info)
	}
	if !strings.Contains(a.stderr.String(), "ws-mcp lock: notice:") {
		t.Fatalf("missing remote notice: %s", a.stderr.String())
	}
	var final wsdashboard.LockWakeBody
	for final.FinishedAt == 0 {
		final = spikeResult(t, "terminal wake", events)
	}
	if final.Capacity != 2 || final.Slot != 0 || !reflect.DeepEqual(final.Slots, []int{0, 1}) || !final.Exclusive || final.Priority != wslock.PriorityUser || !final.JobBreakaway || final.Notice == "" {
		t.Fatalf("terminal wake=%+v", final)
	}
	var remote map[string]json.RawMessage
	if err := json.Unmarshal(final.Remote, &remote); err != nil {
		t.Fatalf("remote json=%s err=%v", final.Remote, err)
	}
	if string(remote["capacity"]) != "2" || string(remote["slots"]) != "[0,1]" || string(remote["exclusive"]) != "true" || string(remote["priority"]) != `"user"` {
		t.Fatalf("remote payload=%s", final.Remote)
	}
}

func TestWave2aRemoteWakePreservesSlotAcrossTransitions(t *testing.T) {
	var bodies []wsdashboard.LockWakeBody
	w := newLockWakesSender(lockControllerOptions{
		Remote:       lockRemoteOptions{Profile: "build"},
		Domain:       uuid.NewString(),
		Lane:         "heavy",
		Priority:     wslock.PriorityUser,
		Exclusive:    true,
		JobBreakaway: true,
	}, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
		return func(_ context.Context, b wsdashboard.LockWakeBody) { bodies = append(bodies, b) }
	})
	w.remote("syncing", wslockremote.Control{State: "syncing", Capacity: 3, Slot: 1, Slots: []int{1}, Exclusive: true, Priority: wslock.PriorityUser})
	w.remote("released", wslockremote.Control{Type: wslockremote.ControlExit, State: "released", Code: 0})
	w.close()
	if len(bodies) == 0 {
		t.Fatal("expected wakes")
	}
	last := bodies[len(bodies)-1]
	if last.Capacity != 3 || last.Slot != 1 || !reflect.DeepEqual(last.Slots, []int{1}) || !last.Exclusive || last.Priority != wslock.PriorityUser || !last.JobBreakaway {
		t.Fatalf("last wake=%+v", last)
	}
}

func TestWave2aRemoteProfileOnlyJobBreakawayWakes(t *testing.T) {
	// Unit verification: caller omits JobBreakaway; worker reports it on active state
	// and omits it on a later transition; controller must preserve it on active and terminal wakes.
	var unitBodies []wsdashboard.LockWakeBody
	w := newLockWakesSender(lockControllerOptions{
		Remote: lockRemoteOptions{Profile: "build"},
		Domain: uuid.NewString(),
		Lane:   "heavy",
	}, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
		return func(_ context.Context, b wsdashboard.LockWakeBody) { unitBodies = append(unitBodies, b) }
	})
	w.remote("running", wslockremote.Control{State: "running", Capacity: 2, Slot: 0, Slots: []int{0}, Priority: wslock.PriorityNormal, JobBreakaway: true})
	w.remote("released", wslockremote.Control{Type: wslockremote.ControlExit, State: "released", Code: 0})
	w.close()
	if len(unitBodies) == 0 {
		t.Fatal("expected wakes")
	}
	unitLast := unitBodies[len(unitBodies)-1]
	if !unitLast.JobBreakaway {
		t.Fatalf("terminal wake lost profile-only JobBreakaway: %+v", unitLast)
	}
	var unitRemote map[string]json.RawMessage
	if err := json.Unmarshal(unitLast.Remote, &unitRemote); err != nil || string(unitRemote["job_breakaway"]) != "true" {
		t.Fatalf("terminal remote json=%s err=%v", unitLast.Remote, err)
	}

	// End-to-end verification: target profile enables job_breakaway while caller leaves it false.
	f := newControllerFixture(t)
	if err := os.WriteFile(f.profile, []byte(`{"lanes":{"heavy":{"max_concurrent":2,"job_breakaway":true}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	controllerPut(t, filepath.Join(f.work, "tree", "input"), "source")
	stdinR, stdinW := io.Pipe()
	t.Cleanup(func() { _ = stdinW.Close(); _ = stdinR.Close() })
	opts := f.opts
	opts.Remote.Sync = []string{"tree"}
	opts.Remote.Fetch = []string{"tree/result"}
	opts.JobBreakaway = false
	opts.Stdin = stdinR
	events := make(chan wsdashboard.LockWakeBody, 128)
	a := f.start(t, opts, lockRemoteControllerDeps{
		Wakes:     controllerWakeEvents(events),
		LookRsync: func() string { return "" },
	})
	// Payload prints its JSON header and blocks on stdin until stdinW closes, so
	// an active wake is deterministically observable before release.
	a.out.line(t, "{")
	var active wsdashboard.LockWakeBody
	for {
		active = spikeResult(t, "active profile-only breakaway wake", events)
		if active.FinishedAt != 0 {
			t.Fatalf("received terminal wake before active wake: %+v", active)
		}
		if active.JobBreakaway && (active.Event == "syncing" || active.Event == "running") {
			break
		}
	}
	var activeRemote map[string]json.RawMessage
	if err := json.Unmarshal(active.Remote, &activeRemote); err != nil || string(activeRemote["job_breakaway"]) != "true" {
		t.Fatalf("active remote json=%s err=%v", active.Remote, err)
	}
	// Verify wslockview projects the active remote wake with JobBreakaway=true.
	proj, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = proj.Close() })
	if err := proj.Wake(wslockview.WakeMeta{
		Details:   wslockview.Details{Command: active.Command, Cwd: active.Cwd, EnqueuedAt: active.EnqueuedAt, StartedAt: active.StartedAt, JobBreakaway: active.JobBreakaway},
		Domain:    active.Domain,
		Lane:      active.Lane,
		Event:     active.Event,
		Profile:   active.Profile,
		Notice:    active.Notice,
		Capacity:  active.Capacity,
		Slot:      active.Slot,
		Slots:     active.Slots,
		Exclusive: active.Exclusive,
		Priority:  active.Priority,
		Remote:    active.Remote,
	}); err != nil {
		t.Fatal(err)
	}
	state, err := proj.State()
	if err != nil || len(state.Remote) != 1 || len(state.Remote[0].Attempts) != 1 || !state.Remote[0].Attempts[0].JobBreakaway {
		t.Fatalf("projected active remote state=%+v err=%v", state.Remote, err)
	}

	if err := stdinW.Close(); err != nil {
		t.Fatal(err)
	}
	a.wait(t, 0)
	var final wsdashboard.LockWakeBody
	for final.FinishedAt == 0 {
		final = spikeResult(t, "terminal profile-only breakaway wake", events)
	}
	if final.Event != "released" || !final.JobBreakaway || final.Capacity != 2 || len(final.Slots) != 1 {
		t.Fatalf("terminal wake=%+v", final)
	}
	var finalRemote map[string]json.RawMessage
	if err := json.Unmarshal(final.Remote, &finalRemote); err != nil || string(finalRemote["job_breakaway"]) != "true" {
		t.Fatalf("terminal remote json=%s err=%v", final.Remote, err)
	}
}
