package wsagent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// preLaunchClock is the pre-launch cache's injected clock.
type preLaunchClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *preLaunchClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *preLaunchClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// preLaunchProbe is an injected Options.probeHarnessVersion that counts its
// calls and answers with answer.
type preLaunchProbe struct {
	calls  atomic.Int32
	mu     sync.Mutex
	prog   string
	argv   []string
	answer func(ctx context.Context, n int32) (string, error)
}

func (p *preLaunchProbe) run(ctx context.Context, prog string, argv, env []string) (string, error) {
	n := p.calls.Add(1)
	p.mu.Lock()
	p.prog, p.argv = prog, slices.Clone(argv)
	p.mu.Unlock()
	return p.answer(ctx, n)
}

// lastCall is the program and arguments of the probe's latest call.
func (p *preLaunchProbe) lastCall() (string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.prog, slices.Clone(p.argv)
}

func answerPreLaunch(out string, err error) func(context.Context, int32) (string, error) {
	return func(context.Context, int32) (string, error) { return out, err }
}

// preLaunchFakeFile writes body to name in a fresh temporary directory and
// returns its path: a real file, so a launch naming it has a valid
// fingerprint.
func preLaunchFakeFile(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// preLaunchFakeAgy is preLaunchFakeFile for an agy executable (agy.exe on
// Windows).
func preLaunchFakeAgy(t *testing.T, body string) string {
	t.Helper()
	name := "agy"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return preLaunchFakeFile(t, name, body)
}

// preLaunchShippedAgy is the shipped agy registration, whose exec cutover
// support carries the pre-launch probe.
func preLaunchShippedAgy() BackendRegistration {
	_, reg := AgyBackend{}.registration()
	return reg
}

// preLaunchAgyRegistration is the lead fixtures' agy registration
// launching command, with the shipped exec cutover support (and its
// pre-launch probe). shippedBinary adds the shipped binary metadata, which
// makes command an explicit binary selection, as the daemon's agy
// registration does, so the resolver's child environment adjusts for it.
func preLaunchAgyRegistration(command string, shippedBinary bool) BackendRegistration {
	shipped := preLaunchShippedAgy()
	reg := BackendRegistration{Backend: AgyBackend{Command: command}, Permission: builtinPermission(BackendAgy), Lifecycle: builtinLifecycle(BackendAgy), LeadProfile: LeadProfileAgy, PermissionModes: AgyPermissionModes, Catalog: AgyCatalog(), ExecCutover: shipped.ExecCutover}
	if shippedBinary {
		reg.Binary = shipped.Binary
	}
	return reg
}

// newPreLaunchFixture is a started lead harness whose agy registration is
// preLaunchAgyRegistration(command, shippedBinary), command a fresh fake
// agy when "", with probe injected as Options.probeHarnessVersion (nil:
// the runner's default) and an injected clock. seed lists the harness
// versions a predecessor stored; a line with no Binary names this launch's
// binary.
func newPreLaunchFixture(t *testing.T, command string, shippedBinary bool, probe harnessVersionProbeFunc, seed ...harnessSeen) (*leadHarness, *preLaunchClock) {
	t.Helper()
	h := newLeadHarness(t)
	if command == "" {
		command = preLaunchFakeAgy(t, "fake agy")
	}
	h.opts.Backends[BackendAgy] = preLaunchAgyRegistration(command, shippedBinary)
	if len(seed) > 0 {
		var b strings.Builder
		for _, v := range seed {
			if v.Binary == "" {
				v.Binary = h.harnessBinary(BackendAgy)
			}
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			b.Write(raw)
			b.WriteByte('\n')
		}
		if err := os.MkdirAll(h.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(h.dir, harnessVersionsFile), []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	clock := &preLaunchClock{now: time.Unix(1_800_000_000, 0)}
	h.opts.probeHarnessVersion = probe
	h.opts.preLaunchNow = clock.Now
	h.execJobs = newFakeExecJobs()
	h.start()
	h.runner.SetEndpoint("http://127.0.0.1:1")
	return h, clock
}

// requirePreLaunchProbeable fails unless h's agy launch fingerprint is one
// the probe runs for.
func requirePreLaunchProbeable(t *testing.T, h *leadHarness) {
	t.Helper()
	if fp := h.harnessBinary(BackendAgy); !validProbeFingerprint(fp) {
		t.Fatalf("fixture agy fingerprint %q is not probeable", fp)
	}
}

// newPreLaunchHarness is newPreLaunchFixture over a fresh fake agy (a
// valid fingerprint) with probe injected. seed, when set, is a version a
// predecessor stored for that binary.
func newPreLaunchHarness(t *testing.T, probe *preLaunchProbe, seed string) (*leadHarness, *preLaunchClock) {
	t.Helper()
	var run harnessVersionProbeFunc
	if probe != nil {
		run = probe.run
	}
	var lines []harnessSeen
	if seed != "" {
		lines = append(lines, harnessSeen{Backend: BackendAgy, Version: seed})
	}
	h, clock := newPreLaunchFixture(t, "", false, run, lines...)
	requirePreLaunchProbeable(t, h)
	return h, clock
}

// preLaunchBinary is the agy launch binary path of h.
func preLaunchBinary(h *leadHarness) string {
	return h.opts.Backends[BackendAgy].Backend.(AgyBackend).Command
}

// preLaunchDecide runs a fresh agy lead start's cutover decision and
// reports whether it starts under the cutover.
func preLaunchDecide(h *leadHarness, id string) bool {
	c := &conv{r: h.runner, rec: Record{ReplyID: id, Backend: BackendAgy, Root: h.root, Lead: true}}
	spec := &StartSpec{MCPSession: &MCPSession{Token: "tok-" + id}}
	c.decideExecCutover(c.rec, Profile{}, spec, nil)
	return spec.ExecCutover
}

// storedPreLaunchVersions reads the harness-versions.jsonl lines of dir.
func storedPreLaunchVersions(t *testing.T, dir string) []harnessSeen {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, harnessVersionsFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []harnessSeen
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var v harnessSeen
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			t.Fatalf("harness versions line %q: %v", sc.Text(), err)
		}
		out = append(out, v)
	}
	return out
}

func agyLines(seen []harnessSeen) []harnessSeen {
	var out []harnessSeen
	for _, v := range seen {
		if v.Backend == BackendAgy {
			out = append(out, v)
		}
	}
	return out
}

// (7539)=b / (7956): a cold store and a probe printing 1.6.4 start the first process
// under the cutover, keep the version for the binary, and a later start
// (a recycle) stays on without probing again.
func TestPreLaunchColdProbeEntersCutoverFromFirstStart(t *testing.T) {
	t.Parallel()
	probe := &preLaunchProbe{answer: answerPreLaunch("1.6.4\n", nil)}
	h, _ := newPreLaunchHarness(t, probe, "")
	fp := h.harnessBinary(BackendAgy)
	if !preLaunchDecide(h, "pl-cold") {
		t.Fatalf("cold start kept native tools; log: %s", h.log.String())
	}
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("probe calls = %d, want 1", n)
	}
	probe.mu.Lock()
	argv := probe.argv
	probe.mu.Unlock()
	if !slices.Equal(argv, []string{"--version"}) {
		t.Fatalf("probe argv = %q", argv)
	}
	want := []harnessSeen{{Backend: BackendAgy, Version: "1.6.4", Binary: fp}}
	if got := agyLines(storedPreLaunchVersions(t, h.dir)); !slices.Equal(got, want) {
		t.Fatalf("stored = %+v, want %+v", got, want)
	}
	if !preLaunchDecide(h, "pl-cold") {
		t.Fatal("recycled start lost the cutover")
	}
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("recycle probed again: calls = %d", n)
	}
}

// (7959): every probe failure class leaves the version unknown (cutover
// off, nothing stored, one diagnostic without the output); the first live
// report then turns the next start on (one OFF -> ON change) and replaces
// the failed probe in the cache.
func TestPreLaunchFailureFallsBackUntilLiveReport(t *testing.T) {
	t.Parallel()
	const secret = "SECRET-probe-output"
	cases := []struct {
		name   string
		out    string
		err    error
		reason string
	}{
		{"failure", "", errPreLaunchProbeFailed, "failed"},
		{"seam error", "", errors.New("exit status 2: " + secret), "failed"},
		{"timeout", "", errPreLaunchProbeTimeout, "timed out"},
		{"overflow", "", errPreLaunchProbeOverflow, "wrote more than 4096 bytes"},
		{"unparseable", "agy version 1.6.4 " + secret + "\n", nil, "printed an unparseable version"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			probe := &preLaunchProbe{answer: answerPreLaunch(tc.out, tc.err)}
			h, _ := newPreLaunchHarness(t, probe, "")
			fp := h.harnessBinary(BackendAgy)
			if preLaunchDecide(h, "pl-fail") {
				t.Fatal("a failed probe started under the cutover")
			}
			if got := agyLines(storedPreLaunchVersions(t, h.dir)); len(got) != 0 {
				t.Fatalf("a failed probe stored %+v", got)
			}
			log := h.log.String()
			if !strings.Contains(log, "pre-launch version probe of "+fp+" "+tc.reason) || !strings.Contains(log, "keeps native process tools until a process reports its version") {
				t.Fatalf("log lacks the diagnostic %q: %s", tc.reason, log)
			}
			if strings.Contains(log, secret) {
				t.Fatalf("log echoes probe output: %s", log)
			}
			h.runner.noteHarnessVersion(BackendAgy, "1.6.4", fp)
			h.runner.preLaunch.mu.Lock()
			e := h.runner.preLaunch.entries[fp]
			replaced := e != nil && e.done && e.ok && e.version == "1.6.4"
			h.runner.preLaunch.mu.Unlock()
			if !replaced {
				t.Fatal("the live report left the failed probe cached")
			}
			if !preLaunchDecide(h, "pl-fail") {
				t.Fatalf("start after the live report kept native tools; log: %s", h.log.String())
			}
			if n := probe.calls.Load(); n != 1 {
				t.Fatalf("probe calls = %d, want 1", n)
			}
		})
	}
}

// (7959) / (7964): concurrent cold starts of one binary share a single
// probe, holding neither r.mu nor the cache's mu while it runs or while
// they wait on it, and all start under the cutover; the waiters, released
// with the positive result, re-keep it through the store.
func TestPreLaunchConcurrentStartsProbeOnce(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	probe := &preLaunchProbe{answer: func(ctx context.Context, n int32) (string, error) {
		if n == 1 {
			close(entered)
		}
		<-release
		return "1.6.4", nil
	}}
	h, _ := newPreLaunchHarness(t, probe, "")
	// Count the starts that wait on the running probe: a waiter selects on
	// the runner's start context (preLaunchJoinCtx). Set before any start
	// goroutine exists.
	var joined atomic.Int32
	h.runner.startCtx = preLaunchJoinCtx{Context: h.runner.startCtx, joined: &joined}
	const n = 8
	results := make([]bool, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = preLaunchDecide(h, fmt.Sprintf("pl-burst-%d", i))
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "the probe started", entered)
	wstestutil.Wait(t, "every other start waits on the probe", func() (bool, string) {
		got := joined.Load()
		return got == n-1, fmt.Sprintf("joined=%d", got)
	})
	// The probe and its waiters are parked: neither lock may be held by
	// them (another runner goroutine may take one briefly, so wait).
	wstestutil.Wait(t, "r.mu and the pre-launch cache's mu are free during the probe", func() (bool, string) {
		if !h.runner.mu.TryLock() {
			return false, "r.mu held"
		}
		h.runner.mu.Unlock()
		if !h.runner.preLaunch.mu.TryLock() {
			return false, "preLaunch.mu held"
		}
		h.runner.preLaunch.mu.Unlock()
		return true, ""
	})
	unblock()
	wstestutil.WaitSignal(t, "every start decided", done)
	if c := probe.calls.Load(); c != 1 {
		t.Fatalf("probe calls = %d, want 1", c)
	}
	for i, on := range results {
		if !on {
			t.Fatalf("start %d kept native tools", i)
		}
	}
	if got := agyLines(storedPreLaunchVersions(t, h.dir)); len(got) != 1 || got[0].Version != "1.6.4" {
		t.Fatalf("stored = %+v, want one 1.6.4 line", got)
	}
}

// preLaunchJoinCtx counts the waits on its Done: a lookupOrProbe caller
// that waits on another's probe selects on it.
type preLaunchJoinCtx struct {
	context.Context
	joined *atomic.Int32
}

func (c preLaunchJoinCtx) Done() <-chan struct{} {
	c.joined.Add(1)
	return c.Context.Done()
}

// (7959) at the cache: callers that arrive while a probe runs wait on it
// and are released with its result; none probes.
func TestPreLaunchCacheWaitersShareOneProbe(t *testing.T) {
	t.Parallel()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var c preLaunchVersionCache
	var calls, joined atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	probe := func(context.Context) (string, bool) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return "1.6.4", true
	}
	clock := &preLaunchClock{now: time.Unix(1_800_000_000, 0)}
	type result struct {
		version string
		ok      bool
	}
	const n = 6
	results := make(chan result, n)
	call := func() {
		v, ok := c.lookupOrProbe(preLaunchJoinCtx{Context: ctx, joined: &joined}, "fp", clock.Now, probe)
		results <- result{v, ok}
	}
	go call()
	wstestutil.WaitSignal(t, "the probe started", entered)
	for range n - 1 {
		go call()
	}
	wstestutil.Wait(t, "every waiter joined the probe", func() (bool, string) {
		got := joined.Load()
		return got == n-1, fmt.Sprintf("joined=%d", got)
	})
	unblock()
	for i := range n {
		r, ok := wstestutil.WaitSignalOr(t, fmt.Sprintf("result %d", i), nil, results)
		if !ok || r.version != "1.6.4" || !r.ok {
			t.Fatalf("result %d = %+v (%v)", i, r, ok)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("probe calls = %d, want 1", got)
	}
}

// (7958) TOCTOU: a binary replaced while its probe runs is not attributed the
// probe's version; the replacement's own probe then verifies it.
func TestPreLaunchBinaryChangedDuringProbeIsRejected(t *testing.T) {
	t.Parallel()
	var bin string
	probe := &preLaunchProbe{answer: func(ctx context.Context, n int32) (string, error) {
		if n == 1 {
			if err := os.WriteFile(bin, []byte("a different, longer agy binary"), 0o755); err != nil {
				return "", err
			}
		}
		return "1.6.4\n", nil
	}}
	h, _ := newPreLaunchHarness(t, probe, "")
	bin = preLaunchBinary(h)
	before := h.harnessBinary(BackendAgy)
	if preLaunchDecide(h, "pl-toctou") {
		t.Fatal("a probe of a replaced binary started under the cutover")
	}
	if got := agyLines(storedPreLaunchVersions(t, h.dir)); len(got) != 0 {
		t.Fatalf("a replaced binary's probe stored %+v", got)
	}
	if log := h.log.String(); !strings.Contains(log, "pre-launch version probe of "+before+" saw its binary change during the probe") {
		t.Fatalf("log lacks the TOCTOU diagnostic: %s", log)
	}
	after := h.harnessBinary(BackendAgy)
	if after == before {
		t.Fatal("fixture did not change the binary's fingerprint")
	}
	if !preLaunchDecide(h, "pl-toctou") {
		t.Fatalf("the replacement's start kept native tools; log: %s", h.log.String())
	}
	if got := agyLines(storedPreLaunchVersions(t, h.dir)); len(got) != 1 || got[0].Binary != after {
		t.Fatalf("stored = %+v, want the replacement's fingerprint %s", got, after)
	}
}

// (7959) negative TTL: a failed probe is not repeated within the TTL, and
// is after it.
func TestPreLaunchNegativeResultExpiresAfterTTL(t *testing.T) {
	t.Parallel()
	var succeed atomic.Bool
	probe := &preLaunchProbe{answer: func(context.Context, int32) (string, error) {
		if succeed.Load() {
			return "1.6.4", nil
		}
		return "", errPreLaunchProbeTimeout
	}}
	h, clock := newPreLaunchHarness(t, probe, "")
	if preLaunchDecide(h, "pl-ttl") {
		t.Fatal("a timed-out probe started under the cutover")
	}
	succeed.Store(true)
	clock.advance(preLaunchProbeNegativeTTL - time.Second)
	if preLaunchDecide(h, "pl-ttl") {
		t.Fatal("the negative result was not honoured within its TTL")
	}
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("re-probed within the TTL: calls = %d", n)
	}
	clock.advance(time.Second)
	if !preLaunchDecide(h, "pl-ttl") {
		t.Fatalf("start after the TTL kept native tools; log: %s", h.log.String())
	}
	if n := probe.calls.Load(); n != 2 {
		t.Fatalf("probe calls after the TTL = %d, want 2", n)
	}
}

// (7957) / (7959) at the cache: a live report replaces a completed
// failure (clearing the negative result) or a disagreeing positive with
// its own version, refreshing its FIFO slot, without probing; a binary
// with no entry gains none, and an empty report changes nothing.
func TestPreLaunchCacheNoteLive(t *testing.T) {
	t.Parallel()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var c preLaunchVersionCache
	clock := &preLaunchClock{now: time.Unix(1_800_000_000, 0)}
	var calls atomic.Int32
	fail := func(context.Context) (string, bool) { calls.Add(1); return "", false }
	pass := func(context.Context) (string, bool) { calls.Add(1); return "1.6.4", true }
	if _, ok := c.lookupOrProbe(ctx, "bad", clock.Now, fail); ok {
		t.Fatal("failed probe reported ok")
	}
	if _, ok := c.lookupOrProbe(ctx, "bad", clock.Now, pass); ok || calls.Load() != 1 {
		t.Fatalf("negative result not cached: ok=%v calls=%d", ok, calls.Load())
	}
	if _, ok := c.lookupOrProbe(ctx, "other", clock.Now, pass); !ok || calls.Load() != 2 {
		t.Fatalf("other probe: ok=%v calls=%d", ok, calls.Load())
	}
	c.noteLive("bad", "")
	if _, ok := c.lookupOrProbe(ctx, "bad", clock.Now, pass); ok || calls.Load() != 2 {
		t.Fatalf("an empty live report changed the negative result: ok=%v calls=%d", ok, calls.Load())
	}
	c.noteLive("bad", "1.6.5")
	c.mu.Lock()
	afterBad := slices.Clone(c.order)
	c.mu.Unlock()
	if !slices.Equal(afterBad, []string{"other", "bad"}) {
		t.Fatalf("FIFO order after replacing bad = %q, want it moved to the newest slot", afterBad)
	}
	if v, ok := c.lookupOrProbe(ctx, "bad", clock.Now, fail); !ok || v != "1.6.5" || calls.Load() != 2 {
		t.Fatalf("after a live report over a failure: %q %v calls=%d", v, ok, calls.Load())
	}
	c.noteLive("other", "1.6.6")
	if v, ok := c.lookupOrProbe(ctx, "other", clock.Now, fail); !ok || v != "1.6.6" || calls.Load() != 2 {
		t.Fatalf("after a live report over a disagreeing probe: %q %v calls=%d", v, ok, calls.Load())
	}
	c.noteLive("unseen", "1.6.4")
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries["unseen"] != nil || len(c.entries) != 2 {
		t.Fatalf("entries = %d, unseen cached = %v", len(c.entries), c.entries["unseen"] != nil)
	}
	if !slices.Equal(c.order, []string{"bad", "other"}) {
		t.Fatalf("FIFO order = %q, want each replacement in the newest slot", c.order)
	}
}

// (7957) / (7959): a live report that lands while the binary's probe runs
// is the probe's result even when the probe then fails: the start that ran
// it, and a later start after an old-binary report displaced the store's
// record, run under the cutover with the live version and no negative
// result to wait out.
func TestPreLaunchLiveReportDuringProbeWinsOverItsFailure(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	probe := &preLaunchProbe{answer: func(ctx context.Context, n int32) (string, error) {
		if n == 1 {
			close(entered)
		}
		<-release
		return "", errPreLaunchProbeTimeout
	}}
	h, _ := newPreLaunchHarness(t, probe, "")
	fp := h.harnessBinary(BackendAgy)
	decided := make(chan bool, 1)
	go func() { decided <- preLaunchDecide(h, "pl-live-inflight") }()
	wstestutil.WaitSignal(t, "the probe started", entered)
	h.runner.noteHarnessVersion(BackendAgy, "1.6.5", fp)
	unblock()
	if on, _ := wstestutil.WaitSignalOr(t, "the probing start decided", nil, decided); !on {
		t.Fatalf("the probing start kept native tools; log: %s", h.log.String())
	}
	h.runner.preLaunch.mu.Lock()
	e := h.runner.preLaunch.entries[fp]
	positive := e != nil && e.done && e.ok && e.version == "1.6.5" && e.failedAt.IsZero()
	order := slices.Clone(h.runner.preLaunch.order)
	h.runner.preLaunch.mu.Unlock()
	if !positive || !slices.Equal(order, []string{fp}) {
		t.Fatalf("cache after a live report during a failed probe: positive=%v order=%q", positive, order)
	}
	oldFp := harnessBinaryFingerprint(preLaunchFakeAgy(t, "old agy"), nil)
	h.runner.noteHarnessVersion(BackendAgy, "1.5.20", oldFp)
	if !preLaunchDecide(h, "pl-live-inflight-2") {
		t.Fatalf("start after the displacement kept native tools; log: %s", h.log.String())
	}
	if got := h.runner.harnessVersion(BackendAgy); got.Version != "1.6.5" || got.Binary != fp {
		t.Fatalf("stored = %+v, want the live 1.6.5 for %s", got, fp)
	}
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("probe calls = %d, want 1", n)
	}
}

// (7539)=b / (7956) / (7964): after an agy upgrade the store still holds
// the old binary's version; the new binary is probed once and its first
// start runs under the cutover. A late report from an old-binary process
// then displaces the one-record-per-backend store, and the next start of
// the new binary re-keeps its cached version without probing again.
func TestPreLaunchUpgradedBinaryProbesOnceAndReKeepsAfterLateOldReport(t *testing.T) {
	t.Parallel()
	oldFp := harnessBinaryFingerprint(preLaunchFakeAgy(t, "old agy 1.5.20"), nil)
	if !validProbeFingerprint(oldFp) {
		t.Fatalf("old agy fingerprint %q is not valid", oldFp)
	}
	probe := &preLaunchProbe{answer: answerPreLaunch("1.6.4\n", nil)}
	h, _ := newPreLaunchFixture(t, "", false, probe.run, harnessSeen{Backend: BackendAgy, Version: "1.5.20", Binary: oldFp})
	requirePreLaunchProbeable(t, h)
	fp := h.harnessBinary(BackendAgy)
	if fp == oldFp {
		t.Fatal("fixture upgrade kept the old fingerprint")
	}
	if got := h.runner.harnessVersion(BackendAgy); got.Version != "1.5.20" || got.Binary != oldFp {
		t.Fatalf("seeded = %+v, want the old binary's 1.5.20", got)
	}
	if !preLaunchDecide(h, "pl-upgrade") {
		t.Fatalf("first start after the upgrade kept native tools; log: %s", h.log.String())
	}
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("probe calls = %d, want 1", n)
	}
	want := []harnessSeen{{Backend: BackendAgy, Version: "1.5.20", Binary: oldFp}, {Backend: BackendAgy, Version: "1.6.4", Binary: fp}}
	if got := agyLines(storedPreLaunchVersions(t, h.dir)); !slices.Equal(got, want) {
		t.Fatalf("stored = %+v, want %+v", got, want)
	}

	h.runner.noteHarnessVersion(BackendAgy, "1.5.20", oldFp)
	if got := h.runner.harnessVersion(BackendAgy); got.Binary != oldFp {
		t.Fatalf("the late old-binary report did not displace the record: %+v", got)
	}
	if !preLaunchDecide(h, "pl-upgrade-2") {
		t.Fatalf("start after the late old-binary report kept native tools; log: %s", h.log.String())
	}
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("the cache hit probed again: calls = %d", n)
	}
	if got := h.runner.harnessVersion(BackendAgy); got.Version != "1.6.4" || got.Binary != fp {
		t.Fatalf("stored after the cache hit = %+v, want 1.6.4 for %s", got, fp)
	}
	got := agyLines(storedPreLaunchVersions(t, h.dir))
	if len(got) != 4 || got[3] != (harnessSeen{Backend: BackendAgy, Version: "1.6.4", Binary: fp}) {
		t.Fatalf("stored lines = %+v, want the new binary's 1.6.4 re-kept last", got)
	}
}

// (7963): the probe runs exactly the fingerprinted launch command: a shim
// prefix (a Windows .cmd shim's interpreter and script, or a bundled
// runtime's entry) comes, in order, before the probe's Args.
func TestPreLaunchProbeRunsTheLaunchShimPrefix(t *testing.T) {
	t.Parallel()
	probe := &preLaunchProbe{answer: answerPreLaunch("1.6.4\n", nil)}
	h, _ := newPreLaunchHarness(t, probe, "")
	host := preLaunchFakeFile(t, "runtime-host", "fake runtime host")
	entry := preLaunchFakeFile(t, "agy-entry.js", "fake agy entry")
	pre := []string{entry, "acp"}
	launch := harnessLaunch{prog: host, pre: pre, binary: harnessBinaryFingerprint(host, pre)}
	if !validProbeFingerprint(launch.binary) || !strings.Contains(launch.binary, ";") {
		t.Fatalf("fixture launch fingerprint %q does not cover the prefix", launch.binary)
	}
	h.runner.ensurePreLaunchVersion(BackendAgy, preLaunchShippedAgy().ExecCutover.PreLaunchVersion, launch)
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("probe calls = %d, want 1", n)
	}
	prog, argv := probe.lastCall()
	if prog != host || !slices.Equal(argv, []string{entry, "acp", "--version"}) {
		t.Fatalf("probe ran %q %q, want %q %q", prog, argv, host, []string{entry, "acp", "--version"})
	}
	if got := h.runner.harnessVersion(BackendAgy); got.Version != "1.6.4" || got.Binary != launch.binary {
		t.Fatalf("stored = %+v, want 1.6.4 for %s", got, launch.binary)
	}
}

// (7959): a cancelled probe leaves no entry; a caller waiting on it looks
// again and probes itself, and so does the next start.
func TestPreLaunchCacheCancelledProbeIsEvicted(t *testing.T) {
	t.Parallel()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var c preLaunchVersionCache
	clock := &preLaunchClock{now: time.Unix(1_800_000_000, 0)}
	var calls, joined atomic.Int32
	entered := make(chan struct{})
	probe := func(pctx context.Context) (string, bool) {
		if calls.Add(1) == 1 {
			close(entered)
			<-pctx.Done()
			return "", false
		}
		return "1.6.4", true
	}
	owner, stop := context.WithCancel(ctx)
	defer stop()
	ownerDone := make(chan bool, 1)
	go func() {
		_, ok := c.lookupOrProbe(owner, "fp", clock.Now, probe)
		ownerDone <- ok
	}()
	wstestutil.WaitSignal(t, "the probe started", entered)
	type result struct {
		version string
		ok      bool
	}
	waiterDone := make(chan result, 1)
	go func() {
		v, ok := c.lookupOrProbe(preLaunchJoinCtx{Context: ctx, joined: &joined}, "fp", clock.Now, probe)
		waiterDone <- result{v, ok}
	}()
	wstestutil.Wait(t, "the waiter joined the probe", func() (bool, string) {
		return joined.Load() >= 1, fmt.Sprintf("joined=%d", joined.Load())
	})
	stop()
	if ok, _ := wstestutil.WaitSignalOr(t, "the owner returned", nil, ownerDone); ok {
		t.Fatal("a cancelled probe reported ok")
	}
	r, _ := wstestutil.WaitSignalOr(t, "the waiter returned", nil, waiterDone)
	if !r.ok || r.version != "1.6.4" || calls.Load() != 2 {
		t.Fatalf("waiter after cancellation = %+v, calls = %d", r, calls.Load())
	}

	// A start whose own probe is cancelled leaves nothing behind either.
	var d preLaunchVersionCache
	gone, leave := context.WithCancel(ctx)
	if _, ok := d.lookupOrProbe(gone, "fp", clock.Now, func(context.Context) (string, bool) { leave(); return "1.6.4", true }); ok {
		t.Fatal("a probe cancelled mid-run reported ok")
	}
	d.mu.Lock()
	left := len(d.entries) + len(d.order)
	d.mu.Unlock()
	if left != 0 {
		t.Fatalf("a cancelled probe left %d cache slots", left)
	}
	if v, ok := d.lookupOrProbe(ctx, "fp", clock.Now, func(context.Context) (string, bool) { return "1.6.4", true }); !ok || v != "1.6.4" {
		t.Fatalf("next start after cancellation = %q %v", v, ok)
	}
}

// (7965) cap: with every slot held by a running probe, a new
// fingerprint is not probed (unknown, cutover off) rather than evicting a
// running probe.
func TestPreLaunchCacheFullOfInFlightProbesSkips(t *testing.T) {
	t.Parallel()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var c preLaunchVersionCache
	clock := &preLaunchClock{now: time.Unix(1_800_000_000, 0)}
	var running atomic.Int32
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	var wg sync.WaitGroup
	for i := range preLaunchProbeCacheCap {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.lookupOrProbe(ctx, fmt.Sprintf("fp-%d", i), clock.Now, func(context.Context) (string, bool) {
				running.Add(1)
				<-release
				return "1.6.4", true
			})
		}()
	}
	wstestutil.Wait(t, "every slot holds a running probe", func() (bool, string) {
		got := running.Load()
		return got == preLaunchProbeCacheCap, fmt.Sprintf("running=%d", got)
	})
	if _, ok := c.lookupOrProbe(ctx, "fp-extra", clock.Now, func(context.Context) (string, bool) {
		t.Error("probed past a cache full of running probes")
		return "1.6.4", true
	}); ok {
		t.Fatal("a skipped probe reported ok")
	}
	unblock()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "the running probes finished", done)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) != preLaunchProbeCacheCap || c.entries["fp-extra"] != nil {
		t.Fatalf("entries = %d, extra cached = %v", len(c.entries), c.entries["fp-extra"] != nil)
	}
}

// (7965) FIFO: a full cache evicts its oldest completed entry, never a
// running probe inserted before it.
func TestPreLaunchCacheEvictsOldestCompletedOnly(t *testing.T) {
	t.Parallel()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var c preLaunchVersionCache
	clock := &preLaunchClock{now: time.Unix(1_800_000_000, 0)}
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	inflight := make(chan bool, 1)
	go func() {
		_, ok := c.lookupOrProbe(ctx, "fp-running", clock.Now, func(context.Context) (string, bool) {
			close(entered)
			<-release
			return "1.6.4", true
		})
		inflight <- ok
	}()
	wstestutil.WaitSignal(t, "the oldest probe started", entered)
	var calls atomic.Int32
	pass := func(context.Context) (string, bool) { calls.Add(1); return "1.6.4", true }
	for i := range preLaunchProbeCacheCap - 1 {
		if _, ok := c.lookupOrProbe(ctx, fmt.Sprintf("fp-%d", i), clock.Now, pass); !ok {
			t.Fatalf("fp-%d probe failed", i)
		}
	}
	if _, ok := c.lookupOrProbe(ctx, "fp-new", clock.Now, pass); !ok {
		t.Fatal("fp-new probe failed")
	}
	c.mu.Lock()
	_, running := c.entries["fp-running"]
	_, oldest := c.entries["fp-0"]
	_, fresh := c.entries["fp-new"]
	size := len(c.entries)
	c.mu.Unlock()
	if !running || oldest || !fresh || size != preLaunchProbeCacheCap {
		t.Fatalf("after eviction: running=%v fp-0=%v fp-new=%v size=%d", running, oldest, fresh, size)
	}
	before := calls.Load()
	if _, ok := c.lookupOrProbe(ctx, "fp-0", clock.Now, pass); !ok || calls.Load() != before+1 {
		t.Fatalf("evicted fp-0 was not probed again: calls %d -> %d", before, calls.Load())
	}
	unblock()
	if ok, _ := wstestutil.WaitSignalOr(t, "the oldest probe finished", nil, inflight); !ok {
		t.Fatal("the running probe failed")
	}
}

// (7956) / (7957): a stored version of the launch binary is never probed over nor
// replaced, even when it differs from what a probe would print.
func TestPreLaunchSeededVersionIsNeverProbedOrOverwritten(t *testing.T) {
	t.Parallel()
	probe := &preLaunchProbe{answer: answerPreLaunch("1.6.4", nil)}
	h, _ := newPreLaunchHarness(t, probe, "1.5.20")
	fp := h.harnessBinary(BackendAgy)
	if !preLaunchDecide(h, "pl-seeded") {
		t.Fatalf("seeded start kept native tools; log: %s", h.log.String())
	}
	if n := probe.calls.Load(); n != 0 {
		t.Fatalf("a seeded binary was probed %d times", n)
	}
	if h.runner.versions.noteIfAbsentForBinary(BackendAgy, "1.6.4", fp) {
		t.Fatal("noteIfAbsentForBinary overwrote the same binary's record")
	}
	if got := h.runner.harnessVersion(BackendAgy); got.Version != "1.5.20" || got.Binary != fp {
		t.Fatalf("stored = %+v", got)
	}
	h.runner.preLaunch.mu.Lock()
	cached := len(h.runner.preLaunch.entries)
	h.runner.preLaunch.mu.Unlock()
	if cached != 0 {
		t.Fatalf("the steady-state start touched the cache: %d entries", cached)
	}
}

// (7956): fingerprints that name no real file (a fixture's missing path,
// an unresolved command, no executable) are never probed.
func TestPreLaunchInvalidFingerprintsNeverProbe(t *testing.T) {
	t.Parallel()
	probe := &preLaunchProbe{answer: answerPreLaunch("1.6.4", nil)}
	h, _ := newPreLaunchHarness(t, probe, "")
	spec := &PreLaunchVersionProbe{Args: []string{"--version"}, Parse: parseAgyProbeVersion}
	missing := fakeHarness("agy") + "|missing"
	for _, launch := range []harnessLaunch{
		{prog: fakeHarness("agy"), binary: missing},
		{prog: "agy", binary: harnessUnresolved + "agy"},
		{binary: harnessUnresolved + "agy"},
		{prog: "agy", binary: "-"},
		{prog: "agy", binary: ""},
		{prog: "", binary: h.harnessBinary(BackendAgy)},
	} {
		if validProbeFingerprint(launch.binary) && launch.prog != "" {
			t.Fatalf("fixture %+v is probeable", launch)
		}
		h.runner.ensurePreLaunchVersion(BackendAgy, spec, launch)
	}
	h.runner.ensurePreLaunchVersion(BackendAgy, nil, harnessLaunch{prog: preLaunchBinary(h), binary: h.harnessBinary(BackendAgy)})
	h.runner.ensurePreLaunchVersion(BackendAgy, &PreLaunchVersionProbe{Args: []string{"--version"}}, harnessLaunch{prog: preLaunchBinary(h), binary: h.harnessBinary(BackendAgy)})
	if n := probe.calls.Load(); n != 0 {
		t.Fatalf("invalid launches were probed %d times", n)
	}

	// Through a start: the lead fixtures' agy command names no file.
	fixture, _ := newPreLaunchFixture(t, fakeHarness("agy"), false, probe.run)
	if preLaunchDecide(fixture, "pl-missing") {
		t.Fatal("an unseen missing binary started under the cutover")
	}
	if n := probe.calls.Load(); n != 0 {
		t.Fatalf("a missing binary was probed %d times", n)
	}
}

// (7957): a live report that disagrees with the probed version of the same
// binary wins and is logged without either version; an agreeing report
// logs nothing. The live version also replaces the probe's cached result,
// so after an old-binary report displaces the store's record, the next
// start's cache hit (7964) re-keeps the live version, not the probe's.
func TestPreLaunchLiveReportOverridesProbedVersion(t *testing.T) {
	t.Parallel()
	probe := &preLaunchProbe{answer: answerPreLaunch("agy 1.6.4", nil)}
	h, _ := newPreLaunchHarness(t, probe, "")
	fp := h.harnessBinary(BackendAgy)
	if !preLaunchDecide(h, "pl-acp") {
		t.Fatalf("cold start kept native tools; log: %s", h.log.String())
	}
	h.runner.noteHarnessVersion(BackendAgy, "1.6.4", fp)
	if strings.Contains(h.log.String(), "the live report wins") {
		t.Fatalf("an agreeing report logged a disagreement: %s", h.log.String())
	}
	h.runner.noteHarnessVersion(BackendAgy, "1.6.5", fp)
	if got := h.runner.harnessVersion(BackendAgy); got.Version != "1.6.5" || got.Binary != fp {
		t.Fatalf("stored after the live report = %+v", got)
	}
	want := "agent runner: agy live version report for " + fp + " differs from the stored version; the live report wins"
	log := h.log.String()
	if strings.Count(log, want) != 1 {
		t.Fatalf("log lacks one diagnostic %q: %s", want, log)
	}
	if strings.Contains(log, "1.6.5") {
		t.Fatalf("the diagnostic echoes the reported version: %s", log)
	}
	stored := agyLines(storedPreLaunchVersions(t, h.dir))
	if len(stored) == 0 || stored[len(stored)-1].Version != "1.6.5" {
		t.Fatalf("stored lines = %+v", stored)
	}

	oldFp := harnessBinaryFingerprint(preLaunchFakeAgy(t, "old agy"), nil)
	h.runner.noteHarnessVersion(BackendAgy, "1.5.20", oldFp)
	if !preLaunchDecide(h, "pl-acp-2") {
		t.Fatalf("start after the displacement kept native tools; log: %s", h.log.String())
	}
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("probe calls = %d, want 1", n)
	}
	if got := h.runner.harnessVersion(BackendAgy); got.Version != "1.6.5" || got.Binary != fp {
		t.Fatalf("re-kept = %+v, want the live 1.6.5 for %s", got, fp)
	}
}

func TestPreLaunchParseAgyVersion(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"1.6.4\n":         "1.6.4",
		"agy 1.6.4":       "1.6.4",
		"  1.5.14\r\n":    "1.5.14",
		"agy 1.6.4\n":     "1.6.4",
		"":                "",
		"\n":              "",
		"AGY 1.6.4":       "",
		"1.6.4 extra":     "",
		"agy 1.6.4 x":     "",
		"1.6.4\n2":        "",
		"1.6.4\r2":        "",
		"--help":          "",
		"abc":             "",
		"1":               "",
		"agy":             "",
		"agy version 1.6": "",
		"1.x.4":           "",
	} {
		got, ok := parseAgyProbeVersion(in)
		if got != want || ok != (want != "") {
			t.Errorf("parseAgyProbeVersion(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

// (7955): only agy opts into the pre-launch probe.
func TestPreLaunchOnlyAgyOptsIn(t *testing.T) {
	t.Parallel()
	for _, named := range builtinRegistrations() {
		cut := named.reg.ExecCutover
		opted := cut != nil && cut.PreLaunchVersion != nil
		if opted != (named.name == BackendAgy) {
			t.Errorf("%s pre-launch probe registered = %v", named.name, opted)
		}
	}
	_, agy := AgyBackend{}.registration()
	if p := agy.ExecCutover.PreLaunchVersion; p == nil || !slices.Equal(p.Args, []string{"--version"}) || p.Parse == nil {
		t.Fatalf("agy pre-launch probe = %+v", p)
	}
}
