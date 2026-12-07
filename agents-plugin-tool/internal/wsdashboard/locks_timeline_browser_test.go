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

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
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
	f.d.SetLockProfiles([]string{"builder"})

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
	track := func(lane, execID, cmd string, timeout int, fetch []string, enqueued int64) string {
		id := uuid.NewString()
		p.Track(id, execjob.LockMeta{ExecID: execID, Owner: "lockowner", Lane: lane, Profile: "builder", Command: cmd, Cwd: "agents-plugin-tool", StartedAt: enqueued, TimeoutSec: timeout, Fetch: fetch})
		return id
	}
	wake := func(id, lane, event, remote string, started int64) {
		t.Helper()
		if err := p.Wake(wslockview.WakeMeta{Domain: id, Lane: lane, Profile: "builder", Event: event, Details: wslockview.Details{StartedAt: started}, Remote: json.RawMessage(remote)}); err != nil {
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
	wake(run, "heavy", "held", `{"state":"running","holder":{"pid":4242},"lanes":`+string(lanesJSON)+`}`, ago(25*time.Minute))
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

	f.d.SetExecJobs(&execJobsFake{jobs: map[string][]execjob.HostedSummary{"livesession": {{
		ID: "exec_lock-queued-job", Tool: "exec.locked", Command: "npm run e2e", State: execjob.HostedRunning, Origin: execjob.OriginAgent,
		StartedAt: ago(time.Minute), LockState: "queued", QueuePosition: 1, LockLane: "heavy", LockProfile: "builder", LockETA: "12m",
	}}}})

	var live string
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
		case "calls":
		default:
			t.Errorf("unknown step %q", name)
			return "error"
		}
		svc.mu.Lock()
		defer svc.mu.Unlock()
		out, _ := json.Marshal(map[string]any{"fenced": svc.fenced, "canceled": svc.canceled, "run": run, "q1": q1, "q2": q2, "live": live})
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
