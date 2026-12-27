package wscomputeruse

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	m := NewManager()
	m.probeTimeout = time.Until(wstestutil.WaitDeadline(t))
	return m
}

func TestRunInjectsOwnedOptionsAndPreservesImages(t *testing.T) {
	h, bin := newFake(t)
	t.Setenv("GOTTO_HANDO_OUT", "must-not-inherit")
	m := newTestManager(t)
	r := request(t, bin, "captures")
	r.Args = append(r.Args, "--timeout", "540s")
	result, err := m.Run(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	ev := h.next("run")
	// Compare directory identity: Windows Getwd can retain an 8.3 temp path,
	// while EvalSymlinks expands it (and macOS may resolve /var to /private/var).
	wantDir, err := os.Stat(r.WorkDir)
	if err != nil {
		t.Fatal(err)
	}
	gotDir, err := os.Stat(ev.WorkDir)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(gotDir, wantDir) {
		t.Fatalf("cwd = %q, want directory %q", ev.WorkDir, r.WorkDir)
	}
	if ev.OutEnv != "" {
		t.Fatalf("inherited GOTTO_HANDO_OUT = %q", ev.OutEnv)
	}
	joinedArgs := strings.Join(ev.Args, "|")
	if !strings.Contains(joinedArgs, "--cancel-on-stdin-eof") || !strings.Contains(joinedArgs, "--timeout|") {
		t.Fatalf("args: %v", ev.Args)
	}
	if strings.Count(joinedArgs, "--timeout") != 1 {
		t.Fatal("caller timeout was not replaced")
	}
	if !strings.Contains(joinedArgs, filepath.Join(r.StateRoot, "computer-use", r.ConversationID)) || strings.Contains(joinedArgs, r.CacheRoot) {
		t.Fatalf("wrong capture root: %v", ev.Args)
	}
	if len(result.Images) != 4 || result.Images[0].Data[8] != 2 || result.Images[3].Data[8] != 5 {
		t.Fatalf("last-four images: %#v", result.Images)
	}
	if !strings.Contains(result.Text, "cap ") || !strings.HasSuffix(result.Text, "[exit 0]") {
		t.Fatal(result.Text)
	}
}

func TestNaturalNonzeroAndStreamTails(t *testing.T) {
	_, bin := newFake(t)
	m := newTestManager(t)
	r := request(t, bin, "timeout")
	res, err := m.Run(context.Background(), r)
	if err != nil || !strings.Contains(res.Text, "E_TIMEOUT") || !strings.HasSuffix(res.Text, "[exit 1]") {
		t.Fatalf("%s %v", res.Text, err)
	}
	r.Args = []string{"local", "tail"}
	res, err = m.Run(context.Background(), r)
	if err != nil || strings.Count(res.Text, "[truncated ") != 2 || !strings.Contains(res.Text, "[stderr]") || !strings.Contains(res.Text, "stdout end") || !strings.Contains(res.Text, "stderr end") {
		t.Fatalf("tail framing (%d bytes): %v", len(res.Text), err)
	}
	if len(res.Text) > 2*streamLimit+200 {
		t.Fatalf("unbounded output %d", len(res.Text))
	}
}

func TestToggleOffCancelsRunningAndQueuedCalls(t *testing.T) {
	h, bin := newFake(t)
	m := newTestManager(t)
	r := request(t, bin, "wait")
	first, doneFirst := runAsync(m, context.Background(), r)
	t.Cleanup(func() { m.Cancel(r.ConversationID); wstestutil.WaitSignal(t, "first cleanup", doneFirst) })
	h.next("ready")
	registered := make(chan struct{})
	r2 := r
	r2.Args = []string{"local", "ok"}
	r2.Authorize = func() error { close(registered); return nil }
	queued, doneQueued := runAsync(m, context.Background(), r2)
	t.Cleanup(func() { m.Cancel(r.ConversationID); wstestutil.WaitSignal(t, "queued cleanup", doneQueued) })
	wstestutil.WaitSignal(t, "queued registered behind live first call", registered)
	m.Cancel(r.ConversationID)
	a := joined(t, first, doneFirst)
	b := joined(t, queued, doneQueued)
	h.next("eof")
	for _, got := range []runOutcome{a, b} {
		if !errors.Is(got.err, errDisabled) || !strings.Contains(got.result.Text, "Computer Use access was turned off") {
			t.Fatalf("revocation: %+v", got)
		}
	}
	if !strings.Contains(a.result.Text, "op completed before cancel") || !strings.Contains(a.result.Text, "warn releaseAll") {
		t.Fatalf("partial output lost: %s", a.result.Text)
	}
	// The queued call reached registration behind a live holder; after both
	// have completed its absence of a run event proves it never spawned.
	if len(h.events) != 0 {
		t.Fatal("queued cancelled call spawned")
	}
}

func TestRequestCancellationUsesStdinEOF(t *testing.T) {
	h, bin := newFake(t)
	m := newTestManager(t)
	r := request(t, bin, "wait")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, done := runAsync(m, ctx, r)
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "cancel cleanup", done) })
	h.next("ready")
	cancel()
	outcome := joined(t, ch, done)
	h.next("eof")
	if !errors.Is(outcome.err, context.Canceled) || !strings.Contains(outcome.result.Text, "E_CANCELED") || strings.Contains(outcome.result.Text, "hard-killed") {
		t.Fatalf("%s %v", outcome.result.Text, outcome.err)
	}
}

func TestSerializationAndPostQueueAuthorization(t *testing.T) {
	h, bin := newFake(t)
	m := newTestManager(t)
	r := request(t, bin, "wait")
	a, da := runAsync(m, context.Background(), r)
	t.Cleanup(func() { m.Cancel("lead"); wstestutil.WaitSignal(t, "holder cleanup", da) })
	h.next("ready")
	r2 := r
	r2.ConversationID = "second"
	r2.Args = []string{"local", "ok"}
	var checks atomic.Int32
	queued := make(chan struct{})
	r2.Authorize = func() error {
		if checks.Add(1) == 1 {
			close(queued)
			return nil
		}
		return errors.New("live OFF")
	}
	b, db := runAsync(m, context.Background(), r2)
	t.Cleanup(func() { m.Cancel("second"); wstestutil.WaitSignal(t, "second cleanup", db) })
	wstestutil.WaitSignal(t, "second registered", queued)
	// The second call is known to have reached its first gate while the
	// first process is still waiting for EOF. It must re-authorize on admission.
	m.Cancel("lead")
	_ = joined(t, a, da)
	h.next("eof")
	out := joined(t, b, db)
	if out.err == nil || out.err.Error() != "live OFF" || checks.Load() != 2 {
		t.Fatalf("authorization count=%d err=%v", checks.Load(), out.err)
	}
	if len(h.events) != 0 {
		t.Fatal("denied queued call spawned")
	}
}

func TestHardKillAndHeldKeyDiagnostic(t *testing.T) {
	h, bin := newFake(t)
	m := newTestManager(t)
	// Shorten only the production grace, after the fake reports it is alive.
	// This tests eventual forced termination, not an elapsed-time lower bound.
	m.waitDelay = time.Millisecond
	r := request(t, bin, "ignore")
	ch, done := runAsync(m, context.Background(), r)
	t.Cleanup(func() { m.Cancel("lead"); wstestutil.WaitSignal(t, "kill cleanup", done) })
	h.next("ready")
	m.Cancel("lead")
	out := joined(t, ch, done)
	if out.err == nil || !strings.Contains(out.result.Text, "hard-killed") || !strings.Contains(out.result.Text, "op completed before hard kill") {
		t.Fatalf("%s %v", out.result.Text, out.err)
	}
	r.Args = []string{"local", "input"}
	res, err := m.Run(context.Background(), r)
	if err != nil || !strings.Contains(res.Text, "held-key warning") {
		t.Fatalf("%s %v", res.Text, err)
	}
	r.Args = []string{"local", "ok"}
	_, err = m.Run(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	r.Args = []string{"local", "input"}
	res, err = m.Run(context.Background(), r)
	if err != nil || strings.Contains(res.Text, "held-key warning") {
		t.Fatalf("%s %v", res.Text, err)
	}
}

func TestReadinessDiagnosticCachedAndSuccessfulCallsDoNotProbe(t *testing.T) {
	h, bin := newFake(t)
	m := newTestManager(t)
	r := request(t, bin, "ok")
	if _, err := m.Run(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	h.next("run")
	if len(h.events) != 0 {
		t.Fatal("success unexpectedly probed qinfo")
	}
	for i := 0; i < 2; i++ {
		r.Args = []string{"local", "session"}
		res, err := m.Run(context.Background(), r)
		if err != nil || !strings.Contains(res.Text, "qinfo: GUI ready") || !strings.Contains(res.Text, "--help-") {
			t.Fatalf("%s %v", res.Text, err)
		}
		h.next("run")
		if i == 0 {
			h.next("qinfo")
		} else if len(h.events) != 0 {
			t.Fatal("readiness cache miss")
		}
	}
	m.mu.Lock()
	for k, d := range m.diagnostics {
		d.at = time.Now().Add(-31 * time.Second)
		m.diagnostics[k] = d
	}
	m.mu.Unlock()
	if _, err := m.Run(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	h.next("qinfo")
}

func TestCloseConversationDrainsAndReopenWorks(t *testing.T) {
	h, bin := newFake(t)
	m := newTestManager(t)
	r := request(t, bin, "wait")
	ch, done := runAsync(m, context.Background(), r)
	t.Cleanup(func() { m.Cancel("lead"); wstestutil.WaitSignal(t, "close cleanup", done) })
	h.next("ready")
	if err := m.CloseConversation("lead", r.StateRoot); err != nil {
		t.Fatal(err)
	}
	out := joined(t, ch, done)
	if !errors.Is(out.err, errClosed) {
		t.Fatalf("close cancellation: %v", out.err)
	}
	dir, _ := conversationDir(r.StateRoot, "lead")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("captures still exist: %v", err)
	}
	r.Args = []string{"local", "ok"}
	if _, err := m.Run(context.Background(), r); err != nil {
		t.Fatalf("reopen: %v", err)
	}
}

func TestResolveCachesVersionAndInvalidatesByStatAndConfig(t *testing.T) {
	h, bin := newFake(t)
	m := newTestManager(t)
	// The private executable copy below can cold-start under CI security scans.
	b, err := m.Resolve(context.Background(), bin, t.TempDir())
	if err != nil || b.Version != "0.2.1" {
		t.Fatalf("%+v %v", b, err)
	}
	h.next("version")
	if _, err = m.Resolve(context.Background(), bin, ""); err != nil {
		t.Fatal(err)
	}
	if len(h.events) != 0 {
		t.Fatal("warm Resolve spawned")
	}
	// A second configured value pointing to the same executable invalidates
	// the cache key without modifying a running test executable.
	// Windows resolves executable suffixes even for an absolute symlink.
	alias := filepath.Join(t.TempDir(), "fake"+filepath.Ext(bin))
	if err = os.Symlink(bin, alias); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err = m.Resolve(context.Background(), alias, ""); err != nil {
		t.Fatal(err)
	}
	h.next("version")
	stamp := time.Now().Add(-time.Hour)
	// Touch a private copy; modifying a running Windows executable is forbidden.
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), assetName("windows", "amd64"))
	if err = os.WriteFile(copyPath, data, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Resolve(context.Background(), copyPath, ""); err != nil {
		t.Fatal(err)
	}
	h.next("version")
	if err = os.Chtimes(copyPath, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Resolve(context.Background(), copyPath, ""); err != nil {
		t.Fatal(err)
	}
	h.next("version")
	if _, err = m.Resolve(context.Background(), "relative", ""); err == nil {
		t.Fatal("relative config accepted")
	}
}

func TestVersions(t *testing.T) {
	for _, s := range []string{"gotto-hando 0.2.0", "0.1.99", "0.2.1-rc1", "garbage"} {
		if _, err := parseVersion(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	for _, s := range []string{"gotto-hando v0.2.1", "gotto-hando 0.2.2+build", "1.0.0"} {
		if _, err := parseVersion(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	if got := fmt.Sprintf("%d.%d.%d", remoteMinMajor, remoteMinMinor, remoteMinPatch); got != remoteMinVersion {
		t.Fatalf("remoteMinVersion mismatch: %s != %s", got, remoteMinVersion)
	}
	for _, s := range []string{"gotto-hando 0.2.0", "gotto-hando 0.2.1", "gotto-hando v0.2.1+build", "0.2.2-rc1", "garbage"} {
		if _, err := parseVersionAtLeast(s, remoteMinMajor, remoteMinMinor, remoteMinPatch); err == nil {
			t.Errorf("remote minimum accepted %q", s)
		}
	}
	for _, s := range []string{"gotto-hando v0.2.2", "gotto-hando 0.2.2+build", "gotto-hando 0.2.3-rc1", "0.3.0", "1.0.0"} {
		if _, err := parseVersionAtLeast(s, remoteMinMajor, remoteMinMinor, remoteMinPatch); err != nil {
			t.Errorf("remote minimum rejected %q: %v", s, err)
		}
	}
}

func TestHostDeadlineClosesStdinAndKeepsPartialOutput(t *testing.T) {
	h, bin := newFake(t)
	m := newTestManager(t)
	r := request(t, bin, "wait")
	// An event-controlled deadline cause exercises the expiry path without
	// making correctness depend on how quickly the test runner schedules work.
	ctx, expire := context.WithCancelCause(context.Background())
	defer expire(nil)
	ch, done := runAsync(m, ctx, r)
	t.Cleanup(func() { expire(context.DeadlineExceeded); wstestutil.WaitSignal(t, "deadline cleanup", done) })
	h.next("ready")
	expire(context.DeadlineExceeded)
	outcome := joined(t, ch, done)
	h.next("eof")
	if !errors.Is(outcome.err, context.DeadlineExceeded) || !strings.Contains(outcome.result.Text, "E_CANCELED") || !strings.Contains(outcome.result.Text, "warn releaseAll") {
		t.Fatalf("%s %v", outcome.result.Text, outcome.err)
	}
}
func TestCodeModeRunUsesOuterBudgetAndReportsClamp(t *testing.T) {
	h, bin := newFake(t)
	m := newTestManager(t)
	r := request(t, bin, "ok")
	r.CodeMode = true
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(100*time.Second))
	defer cancel()
	result, err := m.Run(ctx, r)
	if err != nil || !strings.Contains(result.Text, "timeout clamped") {
		t.Fatalf("%s %v", result.Text, err)
	}
	ev := h.next("run")
	for i, a := range ev.Args {
		if a == "--timeout" {
			d, parseErr := parseDuration(ev.Args[i+1])
			if parseErr != nil || d > 85*time.Second || d <= 0 {
				t.Fatalf("bad effective timeout %s %v", d, parseErr)
			}
			return
		}
	}
	t.Fatalf("missing timeout: %v", ev.Args)
}
func TestSuccessfulQueuedCallRunsAfterFirstCompletion(t *testing.T) {
	h, bin := newFake(t)
	m := newTestManager(t)
	r := request(t, bin, "wait")
	first, doneFirst := runAsync(m, context.Background(), r)
	t.Cleanup(func() { m.Cancel("lead"); wstestutil.WaitSignal(t, "first cleanup", doneFirst) })
	h.next("ready")
	registered := make(chan struct{})
	var checks atomic.Int32
	secondReq := r
	secondReq.ConversationID = "second"
	secondReq.Args = []string{"local", "ok"}
	secondReq.Authorize = func() error {
		if checks.Add(1) == 1 {
			close(registered)
		}
		return nil
	}
	second, doneSecond := runAsync(m, context.Background(), secondReq)
	t.Cleanup(func() { m.Cancel("second"); wstestutil.WaitSignal(t, "second cleanup", doneSecond) })
	wstestutil.WaitSignal(t, "second registered behind running first", registered)
	m.Cancel("lead")
	if out := joined(t, first, doneFirst); out.err == nil {
		t.Fatal("first was not cancelled")
	}
	if out := joined(t, second, doneSecond); out.err != nil || !strings.HasSuffix(out.result.Text, "[exit 0]") {
		t.Fatalf("%s %v", out.result.Text, out.err)
	}
	if checks.Load() != 2 {
		t.Fatalf("post-queue checks=%d", checks.Load())
	}
}

type fakeClock struct {
	now        atomic.Int64
	armCapture atomic.Bool
	captured   chan struct{}
}

func newFakeClock(t0 time.Time) *fakeClock {
	c := &fakeClock{captured: make(chan struct{})}
	c.now.Store(t0.UnixNano())
	return c
}

func (c *fakeClock) Now() time.Time {
	t := time.Unix(0, c.now.Load())
	if c.armCapture.CompareAndSwap(true, false) {
		close(c.captured)
	}
	return t
}
func (c *fakeClock) Advance(d time.Duration) { c.now.Add(int64(d)) }

func queueCodeModeBehindRunning(t *testing.T, h *fakeHarness, m *Manager, clk *fakeClock, bin string, ctx context.Context, args []string) (<-chan runOutcome, <-chan struct{}, *atomic.Int32, func()) {
	t.Helper()
	firstReq := request(t, bin, "wait")
	first, doneFirst := runAsync(m, context.Background(), firstReq)
	t.Cleanup(func() { m.Cancel("lead"); wstestutil.WaitSignal(t, "first cleanup", doneFirst) })
	h.next("ready")

	queued := make(chan struct{})
	var checks atomic.Int32
	secondReq := request(t, bin, "ok")
	secondReq.ConversationID = "second"
	secondReq.CodeMode = true
	secondReq.Args = append(append([]string(nil), secondReq.Args...), args...)
	secondReq.Authorize = func() error {
		if checks.Add(1) == 1 {
			clk.armCapture.Store(true)
			close(queued)
		}
		return nil
	}
	second, doneSecond := runAsync(m, ctx, secondReq)
	t.Cleanup(func() { m.Cancel("second"); wstestutil.WaitSignal(t, "second cleanup", doneSecond) })
	wstestutil.WaitSignal(t, "code-mode second pre-queue authorize", queued)
	wstestutil.WaitSignal(t, "code-mode second captured initial clock", clk.captured)
	release := func() {
		m.Cancel("lead")
		if out := joined(t, first, doneFirst); out.err == nil {
			t.Fatal("first was not cancelled")
		}
	}
	return second, doneSecond, &checks, release
}

func TestCodeModeQueuedDeadlineClampsRefusesExpiredAndUnderMinimum(t *testing.T) {
	t.Run("clamps-remaining-own-deadline", func(t *testing.T) {
		h, bin := newFake(t)
		t0 := time.Now()
		clk := newFakeClock(t0)
		m := newTestManager(t)
		m.now = clk.Now

		second, doneSecond, checks, release := queueCodeModeBehindRunning(t, h, m, clk, bin, context.Background(), []string{"--timeout", "20s"})
		clk.Advance(12 * time.Second)
		release()

		out := joined(t, second, doneSecond)
		if out.err != nil {
			t.Fatalf("unexpected err: %s %v", out.result.Text, out.err)
		}
		if checks.Load() != 2 {
			t.Fatalf("post-queue authorize checks=%d, want 2", checks.Load())
		}
		ev := h.next("run")
		for i := 0; i+1 < len(ev.Args); i++ {
			if ev.Args[i] == "--timeout" {
				d, err := parseDuration(ev.Args[i+1])
				if err != nil || d != 8*time.Second {
					t.Fatalf("expected 8s clamped timeout, got %q (%v)", ev.Args[i+1], err)
				}
				return
			}
		}
		t.Fatalf("missing --timeout in %v", ev.Args)
	})

	t.Run("refuses-when-own-deadline-expired-while-queued", func(t *testing.T) {
		h, bin := newFake(t)
		t0 := time.Now()
		clk := newFakeClock(t0)
		m := newTestManager(t)
		m.now = clk.Now

		second, doneSecond, checks, release := queueCodeModeBehindRunning(t, h, m, clk, bin, context.Background(), []string{"--timeout", "10s"})
		clk.Advance(11 * time.Second)
		release()

		out := joined(t, second, doneSecond)
		if out.err == nil || !strings.Contains(out.err.Error(), "deadline expired while queued") {
			t.Fatalf("expected queued expiry error, got %+v", out)
		}
		if checks.Load() != 2 {
			t.Fatalf("post-queue authorize checks=%d, want 2", checks.Load())
		}
		for len(h.events) > 0 {
			if ev := <-h.events; ev.Kind == "run" {
				t.Fatalf("unexpected second run: %+v", ev)
			}
		}
	})

	t.Run("refuses-when-outer-budget-drops-below-minimum-while-queued", func(t *testing.T) {
		h, bin := newFake(t)
		t0 := time.Now()
		clk := newFakeClock(t0)
		m := newTestManager(t)
		m.now = clk.Now

		ctx, cancel := context.WithDeadline(context.Background(), t0.Add(40*time.Second))
		defer cancel()
		second, doneSecond, checks, release := queueCodeModeBehindRunning(t, h, m, clk, bin, ctx, nil)
		clk.Advance(21 * time.Second)
		release()

		out := joined(t, second, doneSecond)
		if out.err == nil || !strings.Contains(out.err.Error(), "below 5s after 15s cleanup reserve") {
			t.Fatalf("expected under-minimum budget refusal, got %+v", out)
		}
		if checks.Load() != 2 {
			t.Fatalf("post-queue authorize checks=%d, want 2", checks.Load())
		}
		for len(h.events) > 0 {
			if ev := <-h.events; ev.Kind == "run" {
				t.Fatalf("unexpected second run: %+v", ev)
			}
		}
	})
}
