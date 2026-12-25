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
	argv   []string
	answer func(ctx context.Context, n int32) (string, error)
}

func (p *preLaunchProbe) run(ctx context.Context, prog string, argv, env []string) (string, error) {
	n := p.calls.Add(1)
	p.mu.Lock()
	p.argv = slices.Clone(argv)
	p.mu.Unlock()
	return p.answer(ctx, n)
}

func answerPreLaunch(out string, err error) func(context.Context, int32) (string, error) {
	return func(context.Context, int32) (string, error) { return out, err }
}

// newPreLaunchHarness is a started lead harness whose agy registration
// carries the shipped exec cutover support (with its pre-launch probe) and
// launches a real file, so its fingerprint is valid; the probe and clock
// are injected. seed, when set, is a version a predecessor stored for that
// binary.
func newPreLaunchHarness(t *testing.T, probe *preLaunchProbe, seed string) (*leadHarness, *preLaunchClock) {
	t.Helper()
	h := newLeadHarness(t)
	bin := filepath.Join(t.TempDir(), "agy")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if err := os.WriteFile(bin, []byte("fake agy"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, real := AgyBackend{}.registration()
	h.opts.Backends[BackendAgy] = BackendRegistration{Backend: AgyBackend{Command: bin}, Permission: builtinPermission(BackendAgy), Lifecycle: builtinLifecycle(BackendAgy), LeadProfile: LeadProfileAgy, PermissionModes: AgyPermissionModes, Catalog: AgyCatalog(), ExecCutover: real.ExecCutover}
	if seed != "" {
		seedHarnessVersions(t, h, map[string]string{BackendAgy: seed})
	}
	clock := &preLaunchClock{now: time.Unix(1_800_000_000, 0)}
	if probe != nil {
		h.opts.probeHarnessVersion = probe.run
	}
	h.opts.preLaunchNow = clock.Now
	h.execJobs = newFakeExecJobs()
	h.start()
	h.runner.SetEndpoint("http://127.0.0.1:1")
	if fp := h.harnessBinary(BackendAgy); !validProbeFingerprint(fp) {
		t.Fatalf("fixture agy fingerprint %q is not probeable", fp)
	}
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

// Item 1: a cold store and a probe printing 1.6.4 start the first process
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

// Item 2: every probe failure class leaves the version unknown (cutover
// off, nothing stored, one diagnostic without the output); the first live
// report then turns the next start on (one OFF -> ON change).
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
			_, cached := h.runner.preLaunch.entries[fp]
			h.runner.preLaunch.mu.Unlock()
			if cached {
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

// Item 4: concurrent cold starts of one binary share a single probe and
// all start under the cutover.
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

// Item 4 at the cache: callers that arrive while a probe runs wait on it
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

// Item 5: a binary replaced while its probe runs is not attributed the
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

// Item 6: a failed probe is not repeated within the negative TTL, and is
// after it.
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

// Item 6 at the cache: clearNegative forgets only a completed failure.
func TestPreLaunchCacheClearNegative(t *testing.T) {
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
	c.clearNegative("bad")
	if v, ok := c.lookupOrProbe(ctx, "bad", clock.Now, pass); !ok || v != "1.6.4" || calls.Load() != 2 {
		t.Fatalf("after clearNegative: %q %v calls=%d", v, ok, calls.Load())
	}
	c.clearNegative("bad")
	if v, ok := c.lookupOrProbe(ctx, "bad", clock.Now, fail); !ok || v != "1.6.4" || calls.Load() != 2 {
		t.Fatalf("clearNegative dropped a positive result: %q %v calls=%d", v, ok, calls.Load())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Equal(c.order, []string{"bad"}) {
		t.Fatalf("FIFO order = %q", c.order)
	}
}

// Item 6: a cancelled probe leaves no entry; a caller waiting on it looks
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

// Item 6 (cap): with every slot held by a running probe, a new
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

// Item 6 (FIFO): a full cache evicts its oldest completed entry, never a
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

// Item 7: a stored version of the launch binary is never probed over nor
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

// Item 7: fingerprints that name no real file (a fixture's missing path,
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
	fixture := newLeadHarness(t)
	_, real := AgyBackend{}.registration()
	fixture.opts.Backends[BackendAgy] = BackendRegistration{Backend: AgyBackend{Command: fakeHarness("agy")}, Permission: builtinPermission(BackendAgy), Lifecycle: builtinLifecycle(BackendAgy), LeadProfile: LeadProfileAgy, PermissionModes: AgyPermissionModes, Catalog: AgyCatalog(), ExecCutover: real.ExecCutover}
	fixture.opts.probeHarnessVersion = probe.run
	fixture.execJobs = newFakeExecJobs()
	fixture.start()
	fixture.runner.SetEndpoint("http://127.0.0.1:1")
	if preLaunchDecide(fixture, "pl-missing") {
		t.Fatal("an unseen missing binary started under the cutover")
	}
	if n := probe.calls.Load(); n != 0 {
		t.Fatalf("a missing binary was probed %d times", n)
	}
}

// Item 7: a live report that disagrees with the probed version of the same
// binary wins and is logged; an agreeing report logs nothing.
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
	want := "agent runner: agy live version report 1.6.5 for " + fp + " differs from stored version 1.6.4; the live report wins"
	if log := h.log.String(); strings.Count(log, want) != 1 {
		t.Fatalf("log lacks one diagnostic %q: %s", want, log)
	}
	stored := agyLines(storedPreLaunchVersions(t, h.dir))
	if len(stored) == 0 || stored[len(stored)-1].Version != "1.6.5" {
		t.Fatalf("stored lines = %+v", stored)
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
