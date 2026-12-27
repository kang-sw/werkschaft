//go:build browser

package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestFrontendLocksNodeSuite runs the timeline's pure helpers, its idle timer
// contract, and the T0 check that a pre-change stream client drops `locks`.
func TestFrontendLocksNodeSuite(t *testing.T) {
	runNodeTestSuite(t, "testdata/locks-helpers.test.cjs")
}

// browserLockService answers remote fences with a switchable error and
// dequeues by forgetting the hosted attempt, as Hosted does after a cancel.
type browserLockService struct {
	wakeLockService
	mu       sync.Mutex
	fenceErr error
	fenced   int
	canceled []string
}

func (s *browserLockService) RemoteFence(_ context.Context, _, _, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fenced++
	return s.fenceErr
}

func (s *browserLockService) CancelQueuedLock(domain string) error {
	s.mu.Lock()
	s.canceled = append(s.canceled, domain)
	s.mu.Unlock()
	s.p.Untrack(domain)
	return nil
}

// TestLocksTimelineBrowser drives #locks-trigger and the execution-lock
// timeline modal in Chromium against the real /api/locks projection, history
// store, and rail stream: a local holder, a remote `builder` host with 14
// lanes, running, syncing, and queued attempts, and timeout/pass/fail/fenced
// history. The script asks for live transitions (enqueue, acquire, release,
// an unrelated history write during a hold, a successful fence) on stdout
// and this test applies them to the projector before answering on stdin.
// WS_LOCKS_TIMELINE_SHOTS (absolute) keeps captures and mockup comparisons.
func TestLocksTimelineBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_LOCKS_TIMELINE_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_LOCKS_TIMELINE_SHOTS must be absolute")
	}
	mockup, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261207", "exec-lock-queue-timeline", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mockup); err != nil {
		mockup = ""
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if real, err := os.UserHomeDir(); err == nil {
			for _, c := range []string{filepath.Join(real, "Library", "Caches", "ms-playwright"), filepath.Join(real, ".cache", "ms-playwright")} {
				if _, err := os.Stat(c); err == nil {
					t.Setenv("PLAYWRIGHT_BROWSERS_PATH", c)
					break
				}
			}
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	f := startComposerFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config, _ = workflowModeTestBackend(t)
		// The Holders neighbor is part of the trigger placement check.
		o.Holders = &stateFilterTerminalHost{newFakeHolders()}
	})

	root := t.TempDir()
	p, err := wslockview.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	svc := &browserLockService{wakeLockService: wakeLockService{p}, fenceErr: wslockremote.ErrAccessDenied}
	f.d.SetLockService(svc)
	h, err := wslockhistory.Open(filepath.Join(t.TempDir(), wslockhistory.StoreName), wslockhistory.WithOnChange(f.d.LockHistoryChanged))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	f.d.SetLockHistory(h)
	identityProfiles(f.d, map[string]string{"builder": "fixture-generation"})
	// The local profile configures `pool` at two slots; history below once ran
	// four, so pool#2 and pool#3 are retired rows. Never read the OS profile.
	f.d.localLockLanes.mu.Lock()
	f.d.localLockLanes.profilePath = func() (string, error) { return "/fixture/sys_lock_profile.json", nil }
	f.d.localLockLanes.loadProfile = func(string) (wslock.Profile, string) {
		return wslock.Profile{Lanes: map[string]wslock.LaneProfile{"pool": {MaxConcurrent: 2}}}, ""
	}
	f.d.localLockLanes.valid = false
	f.d.localLockLanes.mu.Unlock()

	// The owner session names running bars: "workspace/topic".
	project := filepath.Join(t.TempDir(), "workspace")
	if err = os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err = WriteRegistration(f.dir, Registration{ReplyID: "lockowner", Project: project, Branch: "topic", Harness: "claude", RegisteredAt: stampFor(now), HeartbeatAt: stampFor(now)}); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	waitFor(t, "the lock owner session", func() bool {
		s, ok := f.d.Index().Session("lockowner")
		return ok && s.Branch == "topic"
	})

	ago := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	lanes := map[string]struct{}{"heavy": {}}
	for i := 1; i <= 13; i++ {
		lanes[fmt.Sprintf("lane-%02d", i)] = struct{}{}
	}
	lanesJSON, _ := json.Marshal(lanes)
	// These fixtures exercise known physical rows. Explicit declarations are
	// evidence of capacity; a legacy empty lane snapshot is not.
	declared := map[string]map[string]int{}
	for lane := range lanes {
		declared[lane] = map[string]int{"capacity": 1}
	}
	declared["multi"] = map[string]int{"capacity": 3}
	declared["excl-lane"] = map[string]int{"capacity": 2}
	declaredJSON, _ := json.Marshal(declared)
	track := func(lane, execID, cmd string, timeout int, fetch []string, enqueued int64) string {
		id := uuid.NewString()
		p.Track(id, execjob.LockMeta{ExecID: execID, Owner: "lockowner", Lane: lane, Profile: "builder", Command: cmd, Cwd: "agents-plugin-tool", StartedAt: enqueued, TimeoutSec: timeout, Fetch: fetch})
		return id
	}
	wake := func(id, lane, event, remote string, started int64) {
		t.Helper()
		if err := p.Wake(wslockview.WakeMeta{ProfileFingerprint: "fixture-generation", Domain: id, Lane: lane, Profile: "builder", Event: event, Details: wslockview.Details{StartedAt: started}, Remote: json.RawMessage(remote)}); err != nil {
			t.Fatal(err)
		}
	}
	record := func(e wslockhistory.Entry) {
		t.Helper()
		if _, _, err := h.Record(e); err != nil {
			t.Fatal(err)
		}
	}
	// A real local holder: an external attempt without a session.
	publishDashboardHolder(t, root, "heavy")
	run := track("heavy", "exec_run", "go test -race ./internal/...", 1800, []string{"out/report.xml"}, ago(26*time.Minute))
	wake(run, "heavy", "held", `{"state":"running","holder":{"pid":4242},"declared_lanes":`+string(declaredJSON)+`,"lanes":`+string(lanesJSON)+`}`, ago(25*time.Minute))
	syncing := track("lane-02", "exec_sync", "cargo build --release", 0, nil, ago(6*time.Minute))
	wake(syncing, "lane-02", "held", `{"state":"syncing","holder":{"pid":4243}}`, ago(5*time.Minute))
	q1 := track("heavy", "exec_q1", "npm run e2e", 900, nil, ago(4*time.Minute))
	wake(q1, "heavy", "queued", `{"state":"queued","position":1}`, 0)
	// Without an exec id the attempt is not cancelable from the dashboard.
	q2 := track("heavy", "", "make bench", 0, nil, ago(2*time.Minute))
	wake(q2, "heavy", "queued", `{"state":"queued","position":2}`, 0)
	code124, code0, code2 := 124, 0, 2
	report := []string{"out/e2e/report.xml", "out/e2e/trace.zip"}
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "builder", Lane: "heavy", Owner: "lockowner", Outcome: wslock.OutcomeTimeout, ExitCode: &code124, Command: "make e2e-suite", Cwd: "web", StartedAt: ago(3 * time.Hour), FinishedAt: ago(150 * time.Minute), TimeoutSec: 1800, FetchPaths: report, FetchStatus: &wslock.FetchStatus{State: wslock.FetchOK, Fetched: report}})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "heavy", Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "go vet ./...", StartedAt: ago(2 * time.Hour), FinishedAt: ago(110 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "builder", Lane: "lane-03", Outcome: wslock.OutcomeFail, ExitCode: &code2, Command: "go test ./internal/wslock/...", StartedAt: ago(6 * time.Hour), FinishedAt: ago(340 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "light", Outcome: wslock.OutcomeFenced, Command: "pnpm dev", StartedAt: ago(70 * time.Minute), FinishedAt: ago(60 * time.Minute)})
	// Retired history: an unconfigured local lane, local slots past the
	// configured pool capacity, and a host no profile names any more.
	slot := func(i int) *int { return &i }
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "legacy", Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "make legacy", StartedAt: ago(3 * time.Hour), FinishedAt: ago(170 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "legacy", Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "make legacy", StartedAt: ago(5 * 24 * time.Hour), FinishedAt: ago(5*24*time.Hour - 10*time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "pool", Capacity: 4, SlotIndex: slot(3), Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "go test ./pool/...", StartedAt: ago(4 * time.Hour), FinishedAt: ago(230 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "pool", Capacity: 4, SlotIndex: slot(2), Outcome: wslock.OutcomeFail, ExitCode: &code2, Command: "go test ./pool/flaky", StartedAt: ago(5 * time.Hour), FinishedAt: ago(290 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "pool", Capacity: 4, SlotIndex: slot(0), Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "go build ./pool", StartedAt: ago(90 * time.Minute), FinishedAt: ago(80 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "oldbox", Lane: "heavy", Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "make old", StartedAt: ago(2 * time.Hour), FinishedAt: ago(110 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "oldbox", Lane: "heavy", Outcome: wslock.OutcomeFail, ExitCode: &code2, Command: "make old", StartedAt: ago(4 * 24 * time.Hour), FinishedAt: ago(4*24*time.Hour - 5*time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "constructor", Lane: "heavy", Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "make constructor", StartedAt: ago(3 * time.Hour), FinishedAt: ago(170 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "__proto__", Lane: "heavy", Outcome: wslock.OutcomeFail, ExitCode: &code2, Command: "make proto", StartedAt: ago(4 * time.Hour), FinishedAt: ago(230 * time.Minute)})

	f.d.SetExecJobs(&execJobsFake{jobs: map[string][]execjob.HostedSummary{"livesession": {
		{ID: "exec_lock-queued-job", Tool: "exec.locked", Command: "npm run e2e", State: execjob.HostedRunning, Origin: execjob.OriginUser,
			StartedAt: ago(time.Minute), LockState: "queued", QueuePosition: 1, LockLane: "heavy", LockProfile: "builder", LockETA: "12m"},
		{ID: "exec_lock-queued-agent", Tool: "exec.locked", Command: "go test ./internal/agent", State: execjob.HostedRunning, Origin: execjob.OriginAgent,
			StartedAt: ago(time.Minute), LockState: "queued", QueuePosition: 2, LockLane: "heavy", LockProfile: "builder", LockETA: "12m"},
	}}})

	var live, w2Slot0, w2Slot1, w2Queue, w2Excl string
	step := func(name string) string {
		switch name {
		case "enqueue":
			live = track("lane-05", "exec_live", "pnpm lint", 600, nil, time.Now().UnixMilli())
			wake(live, "lane-05", "queued", `{"state":"queued","position":1}`, 0)
		case "acquire":
			wake(live, "lane-05", "held", `{"state":"running","holder":{"pid":4300}}`, time.Now().UnixMilli())
		case "release":
			wake(live, "lane-05", "released", `{"state":"released"}`, 0)
			p.Untrack(live)
			record(wslockhistory.Entry{AttemptID: live, HostID: "builder", Lane: "lane-05", Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "pnpm lint", StartedAt: time.Now().Add(-3 * time.Second).UnixMilli(), FinishedAt: time.Now().UnixMilli()})
		case "bump":
			record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "light", Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "true", StartedAt: ago(8 * time.Hour), FinishedAt: ago(479 * time.Minute)})
		case "fence-ok":
			svc.mu.Lock()
			svc.fenceErr = nil
			svc.mu.Unlock()
		case "remote-dequeue":
			// Remote cancellation is observed after the remote operator acts;
			// the dashboard cannot safely stop an SSH controller from a snapshot.
			p.Untrack(q1)
		case "wave2a":
			// A finished exclusive attempt: its pass bar carries the exclusive badge the contrast check reads.
			record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "builder", Lane: "heavy", Owner: "lockowner", Outcome: wslock.OutcomePass, Exclusive: true, ExitCode: &code0, Command: "make dist-full", Cwd: "agents-plugin-tool", StartedAt: ago(35 * time.Minute), FinishedAt: ago(30 * time.Minute), TimeoutSec: 1200})
			w2Slot0 = uuid.NewString()
			p.Track(w2Slot0, execjob.LockMeta{ExecID: "exec_w2_s0", Owner: "lockowner", Lane: "multi", Profile: "builder", Command: "go test ./internal/alpha", Cwd: "agents-plugin-tool", StartedAt: ago(11 * time.Minute), TimeoutSec: 600, Priority: wslock.PriorityUser, JobBreakaway: true})
			w2Slot1 = uuid.NewString()
			p.Track(w2Slot1, execjob.LockMeta{ExecID: "exec_w2_s1", Owner: "lockowner", Lane: "multi", Profile: "builder", Command: "go test ./internal/beta", Cwd: "agents-plugin-tool", StartedAt: ago(9 * time.Minute), TimeoutSec: 600})
			w2Queue = uuid.NewString()
			p.Track(w2Queue, execjob.LockMeta{ExecID: "exec_w2_q", Owner: "lockowner", Lane: "multi", Profile: "builder", Command: "go test -race ./...", Cwd: "agents-plugin-tool", StartedAt: ago(3 * time.Minute), TimeoutSec: 900, Exclusive: true, Priority: wslock.PriorityUser})
			w2Excl = uuid.NewString()
			p.Track(w2Excl, execjob.LockMeta{ExecID: "exec_w2_excl", Owner: "lockowner", Lane: "excl-lane", Profile: "builder", Command: "make dist-full", Cwd: "agents-plugin-tool", StartedAt: ago(13 * time.Minute), TimeoutSec: 1200, Exclusive: true, Priority: wslock.PriorityUser})
			multiSnap := wslock.Snapshot{
				Capacity: 3,
				Attempts: []wslock.Attempt{
					{ID: w2Slot0, Phase: "held", Liveness: wslock.Alive, Capacity: 3, Slot: 0, Slots: []int{0}, Priority: wslock.PriorityUser},
					{ID: w2Slot1, Phase: "held", Liveness: wslock.Alive, Capacity: 3, Slot: 1, Slots: []int{1}},
					{ID: w2Queue, Phase: "waiting", Liveness: wslock.Alive, Position: 1, Capacity: 3, Exclusive: true, Priority: wslock.PriorityUser},
				},
			}
			exclSnap := wslock.Snapshot{
				Capacity: 2,
				Attempts: []wslock.Attempt{
					{ID: w2Excl, Phase: "held", Liveness: wslock.Alive, Capacity: 2, Slot: 0, Slots: []int{0, 1}, Exclusive: true, Priority: wslock.PriorityUser},
				},
			}
			s0Remote, _ := json.Marshal(map[string]any{"state": "running", "holder": map[string]any{"pid": 4401}, "capacity": 3, "slot": 0, "slots": []int{0}, "priority": wslock.PriorityUser, "job_breakaway": true, "lanes": map[string]wslock.Snapshot{"multi": multiSnap}})
			if err := p.Wake(wslockview.WakeMeta{ProfileFingerprint: "fixture-generation", Domain: w2Slot0, Lane: "multi", Profile: "builder", Event: "held", Details: wslockview.Details{StartedAt: ago(10 * time.Minute), JobBreakaway: true}, Capacity: 3, Slot: 0, Slots: []int{0}, Priority: wslock.PriorityUser, Notice: "wslock: job_breakaway enabled for this run; broken-away child helpers are outside JobObject Empty() accounting", Remote: s0Remote}); err != nil {
				t.Fatal(err)
			}
			s1Remote, _ := json.Marshal(map[string]any{"state": "running", "holder": map[string]any{"pid": 4402}, "capacity": 3, "slot": 1, "slots": []int{1}})
			if err := p.Wake(wslockview.WakeMeta{ProfileFingerprint: "fixture-generation", Domain: w2Slot1, Lane: "multi", Profile: "builder", Event: "held", Details: wslockview.Details{StartedAt: ago(8 * time.Minute)}, Capacity: 3, Slot: 1, Slots: []int{1}, Remote: s1Remote}); err != nil {
				t.Fatal(err)
			}
			qRemote, _ := json.Marshal(map[string]any{"state": "queued", "position": 1, "capacity": 3, "exclusive": true, "priority": wslock.PriorityUser})
			if err := p.Wake(wslockview.WakeMeta{ProfileFingerprint: "fixture-generation", Domain: w2Queue, Lane: "multi", Profile: "builder", Event: "queued", Capacity: 3, Exclusive: true, Priority: wslock.PriorityUser, Remote: qRemote}); err != nil {
				t.Fatal(err)
			}
			exRemote, _ := json.Marshal(map[string]any{"state": "running", "holder": map[string]any{"pid": 4403}, "capacity": 2, "slot": 0, "slots": []int{0, 1}, "exclusive": true, "priority": wslock.PriorityUser, "lanes": map[string]wslock.Snapshot{"excl-lane": exclSnap}})
			if err := p.Wake(wslockview.WakeMeta{ProfileFingerprint: "fixture-generation", Domain: w2Excl, Lane: "excl-lane", Profile: "builder", Event: "held", Details: wslockview.Details{StartedAt: ago(12 * time.Minute)}, Capacity: 2, Slot: 0, Slots: []int{0, 1}, Exclusive: true, Priority: wslock.PriorityUser, Remote: exRemote}); err != nil {
				t.Fatal(err)
			}
		case "calls":
		default:
			t.Errorf("unknown step %q", name)
			return "error"
		}
		svc.mu.Lock()
		defer svc.mu.Unlock()
		out, _ := json.Marshal(map[string]any{"fenced": svc.fenced, "canceled": svc.canceled, "run": run, "q1": q1, "q2": q2, "live": live, "w2_s0": w2Slot0, "w2_s1": w2Slot1, "w2_q": w2Queue, "w2_excl": w2Excl})
		return string(out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/locks-timeline.browser.cjs", f.base, shots, mockup)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		log.WriteString(line + "\n")
		if name, ok := strings.CutPrefix(line, "STEP "); ok {
			if _, err := io.WriteString(stdin, step(name)+"\n"); err != nil {
				t.Error(err)
			}
		}
	}
	_ = stdin.Close()
	err = cmd.Wait()
	t.Log(log.String() + stderr.String())
	if err != nil {
		t.Fatalf("Chromium locks timeline: %v", err)
	}
}

func TestLocksTimelineShortcutBrowser(t *testing.T) {
	t.Setenv("WS_LOCKS_SHORTCUT_ONLY", "1")
	TestLocksTimelineBrowser(t)
}

// TestLocksTelemetryBrowser exercises the real renderer against optional
// collector fixtures, including computed visibility on 404 and failed refresh.
func TestLocksTelemetryBrowser(t *testing.T) {
	t.Setenv("WS_LOCKS_TELEMETRY_ONLY", "1")
	TestLocksTimelineBrowser(t)
}

// TestLocksTraceDumpBrowser verifies fallback lane annotations, the inline
// Analyze bar, visible-row trace serialization, and POST /s/<rid>/message
// submission in Chromium.
func TestLocksTraceDumpBrowser(t *testing.T) {
	t.Setenv("WS_LOCKS_TRACE_DUMP_ONLY", "1")
	TestLocksTimelineBrowser(t)
}

// TestLocksDeclaredLanesBrowser drives the real /api/locks projector, remote
// declared_lanes relay, and SQLite history store in Chromium across dark and
// light themes to verify:
//   - out-of-range retired history rows (parallel#4 and capacity-1 solo#1) inside
//     the collapsed retired fold, ordered after lower out-of-range rows, never
//     drawn onto active rows, with exclusive spans on existing rows only;
//   - deterministic per-lane tones, computed accent colors, lane-boundary dividers,
//     and lane-scoped zebra striping restarting per lane and per section;
//   - an idle remote host declaring elastic default (base 2, max 6) rendering the
//     base 2 · max 6 lane-head chip with zero running jobs.
//
// Set WS_LOCKS_TIMELINE_SHOTS (absolute) to retain dark/light visual captures.
func TestLocksDeclaredLanesBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_LOCKS_TIMELINE_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_LOCKS_TIMELINE_SHOTS must be absolute")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if real, err := os.UserHomeDir(); err == nil {
			for _, c := range []string{filepath.Join(real, "Library", "Caches", "ms-playwright"), filepath.Join(real, ".cache", "ms-playwright")} {
				if _, err := os.Stat(c); err == nil {
					t.Setenv("PLAYWRIGHT_BROWSERS_PATH", c)
					break
				}
			}
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	previousAssets := wsdevassets.Current().Root
	t.Cleanup(func() { wsdevassets.Swap(previousAssets) })
	wsdevassets.Revert()
	if shots != "" {
		// This test process owns the source mount; no external daemon is touched.
		source, err := wsdevassets.Open(filepath.Join("..", ".."))
		if err != nil {
			t.Fatal(err)
		}
		wsdevassets.Swap(source)
	}

	f := startComposerFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config, _ = workflowModeTestBackend(t)
	})

	root := t.TempDir()
	p, err := wslockview.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	svc := &browserLockService{wakeLockService: wakeLockService{p}}
	f.d.SetLockService(svc)
	h, err := wslockhistory.Open(filepath.Join(t.TempDir(), wslockhistory.StoreName), wslockhistory.WithOnChange(f.d.LockHistoryChanged))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	f.d.SetLockHistory(h)
	// Stub the local profile loader so the test never reads the OS lock profile.
	f.d.localLockLanes.mu.Lock()
	f.d.localLockLanes.profilePath = func() (string, error) { return "/fixture/sys_lock_profile.json", nil }
	f.d.localLockLanes.loadProfile = func(string) (wslock.Profile, string) { return wslock.Profile{}, "" }
	f.d.localLockLanes.valid = false
	f.d.localLockLanes.mu.Unlock()

	identityProfiles(f.d, map[string]string{"multi-box": "fixture-generation", "elastic-box": "fixture-generation"})

	// Relay declared_lanes on both remote profiles and let them settle idle.
	if err := p.Wake(wslockview.WakeMeta{ProfileFingerprint: "fixture-generation",
		Domain:  "init-multi",
		Lane:    "default",
		Profile: "multi-box",
		Event:   "released",
		Remote:  json.RawMessage(`{"declared_lanes":{"default":{"capacity":1},"lite":{"capacity":4},"parallel":{"capacity":2},"solo":{"capacity":1}}}`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.Wake(wslockview.WakeMeta{ProfileFingerprint: "fixture-generation",
		Domain:  "init-elastic",
		Lane:    "default",
		Profile: "elastic-box",
		Event:   "released",
		Remote:  json.RawMessage(`{"declared_lanes":{"default":{"capacity":6,"base_capacity":2}}}`),
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	ago := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	slot := func(i int) *int { return &i }
	code0, code2 := 0, 2
	record := func(e wslockhistory.Entry) {
		t.Helper()
		if _, _, err := h.Record(e); err != nil {
			t.Fatal(err)
		}
	}

	// multi-box: active-range history, lower/higher out-of-range parallel history,
	// exclusive legacy run (must not create #3 or #5 rows), capacity-1 solo#1
	// out-of-range history with an exclusive span covering solo#1, and unassigned
	// cancelled waits (plain and legacy-zero exclusive on multi-slot/single-slot lanes).
	elasticOldID := uuid.NewString()
	record(wslockhistory.Entry{AttemptID: elasticOldID, HostID: "elastic-box", Lane: "default", Capacity: 6, SlotIndex: slot(2), Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "elastic old window", StartedAt: ago(12 * time.Hour), FinishedAt: ago(11 * time.Hour)})
	p4ID := uuid.NewString()
	pExclID := uuid.NewString()
	s1ID := uuid.NewString()
	sExclID := uuid.NewString()
	pCancelID := uuid.NewString()
	pExclCancelID := uuid.NewString()
	sCancelID := uuid.NewString()
	sExclCancelID := uuid.NewString()
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "multi-box", Lane: "default", Capacity: 1, Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "go vet ./...", StartedAt: ago(55 * time.Minute), FinishedAt: ago(45 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "multi-box", Lane: "lite", Capacity: 4, SlotIndex: slot(0), Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "npm run typecheck", StartedAt: ago(75 * time.Minute), FinishedAt: ago(62 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "multi-box", Lane: "lite", Capacity: 4, SlotIndex: slot(2), Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "npm test", StartedAt: ago(135 * time.Minute), FinishedAt: ago(120 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "multi-box", Lane: "parallel", Capacity: 6, SlotIndex: slot(0), Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "go test ./internal/alpha", StartedAt: ago(120 * time.Minute), FinishedAt: ago(105 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "multi-box", Lane: "parallel", Capacity: 6, SlotIndex: slot(1), Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "go test ./internal/beta", StartedAt: ago(95 * time.Minute), FinishedAt: ago(80 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "multi-box", Lane: "parallel", Capacity: 6, SlotIndex: slot(2), Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "go test ./internal/gamma", StartedAt: ago(185 * time.Minute), FinishedAt: ago(170 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: p4ID, HostID: "multi-box", Lane: "parallel", Capacity: 6, SlotIndex: slot(4), Outcome: wslock.OutcomeFail, ExitCode: &code2, Command: "go test ./internal/delta", StartedAt: ago(155 * time.Minute), FinishedAt: ago(140 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: pExclID, HostID: "multi-box", Lane: "parallel", Capacity: 6, SlotIndex: slot(0), Slots: []int{0, 1, 2, 3, 4, 5}, Exclusive: true, Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "make dist-full", StartedAt: ago(240 * time.Minute), FinishedAt: ago(225 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: pCancelID, HostID: "multi-box", Lane: "parallel", Capacity: 2, Outcome: wslock.OutcomeCancelled, Command: "go test ./internal/cancel-wait", EnqueuedAt: ago(112 * time.Minute), StartedAt: 0, FinishedAt: ago(110 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: pExclCancelID, HostID: "multi-box", Lane: "parallel", Capacity: 2, SlotIndex: slot(0), Exclusive: true, Outcome: wslock.OutcomeCancelled, Command: "make dist-cancel", EnqueuedAt: ago(102 * time.Minute), StartedAt: 0, FinishedAt: ago(100 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "multi-box", Lane: "solo", Capacity: 2, SlotIndex: slot(0), Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "make release-check", StartedAt: ago(60 * time.Minute), FinishedAt: ago(50 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: s1ID, HostID: "multi-box", Lane: "solo", Capacity: 2, SlotIndex: slot(1), Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "make legacy-solo", StartedAt: ago(130 * time.Minute), FinishedAt: ago(115 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: sExclID, HostID: "multi-box", Lane: "solo", Capacity: 2, SlotIndex: slot(0), Slots: []int{0, 1}, Exclusive: true, Outcome: wslock.OutcomePass, ExitCode: &code0, Command: "make solo-excl", StartedAt: ago(210 * time.Minute), FinishedAt: ago(195 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: sCancelID, HostID: "multi-box", Lane: "solo", Capacity: 1, Outcome: wslock.OutcomeCancelled, Command: "make solo-cancel", EnqueuedAt: ago(82 * time.Minute), StartedAt: 0, FinishedAt: ago(80 * time.Minute)})
	record(wslockhistory.Entry{AttemptID: sExclCancelID, HostID: "multi-box", Lane: "solo", Capacity: 1, SlotIndex: slot(0), Exclusive: true, Outcome: wslock.OutcomeCancelled, Command: "make solo-excl-cancel", EnqueuedAt: ago(72 * time.Minute), StartedAt: 0, FinishedAt: ago(70 * time.Minute)})

	idsJSON, _ := json.Marshal(map[string]string{
		"elasticOld":  elasticOldID,
		"p4":          p4ID,
		"pExcl":       pExclID,
		"s1":          s1ID,
		"sExcl":       sExclID,
		"pCancel":     pCancelID,
		"pExclCancel": pExclCancelID,
		"sCancel":     sCancelID,
		"sExclCancel": sExclCancelID,
	})

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/locks-declared-lanes.browser.cjs", f.base, shots, string(idsJSON))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium declared-lanes test: %v", err)
	}

	retained := map[string]wslockhistory.Entry{}
	for _, entry := range h.Snapshot().Entries {
		retained[entry.AttemptID] = entry
	}
	for _, tc := range []struct {
		id         string
		wantLegacy bool
	}{
		{pCancelID, false},
		{pExclCancelID, true},
		{sCancelID, false},
		{sExclCancelID, true},
	} {
		entry, ok := retained[tc.id]
		if !ok {
			t.Fatalf("unassigned cancellation %s missing from retained store", tc.id)
		}
		if entry.Outcome != wslock.OutcomeCancelled || entry.StartedAt != 0 || len(entry.Slots) != 0 {
			t.Fatalf("retained cancellation %s mutated: %+v", tc.id, entry)
		}
		if tc.wantLegacy && (entry.SlotIndex == nil || *entry.SlotIndex != 0 || !entry.Exclusive) {
			t.Fatalf("legacy-zero exclusive cancellation %s lost raw evidence: %+v", tc.id, entry)
		}
		if !tc.wantLegacy && (entry.SlotIndex != nil || entry.Exclusive) {
			t.Fatalf("plain cancellation %s unexpected slot/excl evidence: %+v", tc.id, entry)
		}
	}
}
