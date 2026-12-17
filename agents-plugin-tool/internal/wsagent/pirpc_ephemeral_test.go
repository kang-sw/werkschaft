package wsagent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// pirpcLogRecord is one stand-in log line: a boot (argv, env, cwd) or an
// inbound request (its JSON type).
type pirpcLogRecord struct {
	Kind  string          `json:"kind"`
	Argv  []string        `json:"argv"`
	Flags []string        `json:"flags"`
	Env   []string        `json:"env"`
	Cwd   string          `json:"cwd"`
	Raw   json.RawMessage `json:"raw"`
}

func (r pirpcLogRecord) reqType() string {
	var req struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(r.Raw, &req)
	return req.Type
}

func readPirpcLog(t *testing.T, path string) []pirpcLogRecord {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	defer f.Close()
	var out []pirpcLogRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		var rec pirpcLogRecord
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatalf("invalid stand-in log record: %v", err)
		}
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func pirpcLogCount(recs []pirpcLogRecord, kind, reqType string) int {
	n := 0
	for _, rec := range recs {
		if rec.Kind == kind && (reqType == "" || rec.reqType() == reqType) {
			n++
		}
	}
	return n
}

// newPiRPCEphemeralPool is a pool whose only harness is the pi-rpc backend
// pointed at the test binary's stand-in, plus the stand-in's log path and the
// pool's scratch root.
func newPiRPCEphemeralPool(t *testing.T, newSession string) (pool *EphemeralPool, logPath, scratch string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath = filepath.Join(t.TempDir(), "standin.jsonl")
	t.Setenv(pirpcStandinLogEnv, logPath)
	t.Setenv(pirpcStandinNewSessionEnv, newSession)
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	mgr := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()})
	scratch = t.TempDir()
	pool = NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendPiRPC: PiRPCBackend{Runtime: mgr, Command: exe}},
		ScratchRoot:   scratch,
		SweepInterval: -1,
	})
	t.Cleanup(func() { _ = pool.Close() })
	return pool, logPath, scratch
}

func piRPCPoolRequest(t *testing.T, prompt string) EphemeralRequest {
	return EphemeralRequest{
		Acquire: AcquireSpec{Harness: BackendPiRPC, Model: "openrouter/anthropic/claude-3.7-sonnet", Mode: PureOneShot},
		Prompt:  prompt,
		Timeout: time.Until(wstestutil.WaitDeadline(t)),
	}
}

func TestEphemeralPiRPCLifecycleDeclaration(t *testing.T) {
	t.Parallel()
	lc := BuiltinLifecycle(BackendPiRPC)
	if !lc.EphemeralNoScratchCwd {
		t.Error("pi-rpc must declare EphemeralNoScratchCwd: in-memory sessions need no scratch cwd")
	}
	if lc.EphemeralIsolatedStateDir {
		t.Error("pi-rpc must not declare an isolated state dir: --no-session writes none")
	}
	proc := &pirpcProcess{}
	if proc.processControls().reset == nil {
		t.Error("pi-rpc controls expose no conversation reset")
	}
}

func TestPiRPCEphemeralResetKeepsOneProcessAndNoScratch(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	pool, logPath, scratch := newPiRPCEphemeralPool(t, "")
	for i, prompt := range []string{"one", "two", "three"} {
		reply, err := pool.Execute(context.Background(), piRPCPoolRequest(t, prompt))
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if reply != "Hello world" {
			t.Fatalf("call %d reply = %q", i, reply)
		}
	}
	recs := readPirpcLog(t, logPath)
	if got := pirpcLogCount(recs, "boot", ""); got != 1 {
		t.Fatalf("Pi processes started = %d, want 1 warm process across 3 PureOneShot calls", got)
	}
	if got := pirpcLogCount(recs, "in", "new_session"); got != 2 {
		t.Errorf("new_session requests = %d, want 2 (before calls 2 and 3)", got)
	}
	if got := pirpcLogCount(recs, "in", "prompt"); got != 3 {
		t.Errorf("prompt requests = %d, want 3", got)
	}
	if got := pirpcLogCount(recs, "in", "follow_up"); got != 0 {
		t.Errorf("follow_up requests = %d, want 0 (each call is a fresh turn)", got)
	}

	var boot pirpcLogRecord
	for _, rec := range recs {
		if rec.Kind == "boot" {
			boot = rec
		}
	}
	if !slices.Equal(boot.Argv, []string{"--stdio"}) {
		t.Fatal("ephemeral process did not launch in isolated stdio mode")
	}
	for _, want := range []string{"--no-session", "-nbt", "-ne"} {
		if !slices.Contains(boot.Flags, want) {
			t.Errorf("ephemeral private launch lacks %s", want)
		}
	}
	if slices.Contains(boot.Flags, "--session-dir") || slices.Contains(boot.Flags, "--session") {
		t.Error("ephemeral private launch names a session path")
	}
	// EphemeralNoScratchCwd: the neutral os.TempDir, never a pool scratch dir.
	if got, want := wstestutil.CanonicalPath(boot.Cwd), wstestutil.CanonicalPath(os.TempDir()); got != want {
		t.Errorf("cwd = %q, want %q", got, want)
	}
	entries, err := os.ReadDir(scratch)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("pool scratch root holds %d entries, want none (no scratch cwd, no state dir)", len(entries))
	}
	pool.mu.Lock()
	created := pool.scratchCwd
	pool.mu.Unlock()
	if created != "" {
		t.Errorf("pool created scratch cwd %q", created)
	}
}

// The pool's pi-rpc process binds the active account slot's home, not the
// host's, and InvalidatePiRPCEphemeral makes the next call bind the new slot.
func TestPiRPCEphemeralBindsActiveSlotHomeAndInvalidateRebinds(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "standin.jsonl")
	t.Setenv(pirpcStandinLogEnv, logPath)
	t.Setenv(pirpcStandinNewSessionEnv, "")
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir()) // the host's home, which must lose

	slotA, slotB := t.TempDir(), t.TempDir()
	var mu sync.Mutex
	active := slotA
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends: map[string]Backend{BackendPiRPC: PiRPCBackend{
			Runtime: wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()}),
			Command: exe,
			ResolveHome: func() string {
				mu.Lock()
				defer mu.Unlock()
				return active
			},
		}},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	t.Cleanup(func() { _ = pool.Close() })

	run := func(prompt string) {
		t.Helper()
		if _, err := pool.Execute(context.Background(), piRPCPoolRequest(t, prompt)); err != nil {
			t.Fatalf("%s: %v", prompt, err)
		}
	}
	bootHomes := func() []string {
		var homes []string
		for _, rec := range readPirpcLog(t, logPath) {
			if rec.Kind != "boot" {
				continue
			}
			home := ""
			for _, kv := range rec.Env {
				if v, ok := strings.CutPrefix(kv, "PI_CODING_AGENT_DIR="); ok {
					home = v
				}
			}
			homes = append(homes, home)
		}
		return homes
	}

	run("one")
	run("two")
	if got, want := bootHomes(), []string{filepath.Clean(slotA)}; !slices.Equal(got, want) {
		t.Fatalf("boot homes after two calls = %q, want one process on slot A %q", got, want)
	}

	mu.Lock()
	active = slotB
	mu.Unlock()
	// Without invalidation the warm process keeps the home it started with.
	run("three")
	if got := len(bootHomes()); got != 1 {
		t.Fatalf("processes after a slot switch without invalidation = %d, want the warm 1", got)
	}
	if got := InvalidatePiRPCEphemeral(pool); got != 1 {
		t.Fatalf("InvalidatePiRPCEphemeral evicted %d, want the one idle pi-rpc slot", got)
	}
	if pool.SlotCount() != 0 {
		t.Errorf("slots after invalidate = %d, want 0", pool.SlotCount())
	}
	run("four")
	if got, want := bootHomes(), []string{filepath.Clean(slotA), filepath.Clean(slotB)}; !slices.Equal(got, want) {
		t.Fatalf("boot homes = %q, want %q", got, want)
	}
	if got := InvalidatePiRPCEphemeral(nil); got != 0 {
		t.Errorf("nil pool evicted %d", got)
	}
}

func TestPiRPCEphemeralResetFailureFallsBackToColdRestart(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	for _, mode := range []string{"fail", "cancel", "exit"} {
		t.Run(mode, func(t *testing.T) {
			pool, logPath, _ := newPiRPCEphemeralPool(t, mode)
			for i, prompt := range []string{"one", "two"} {
				reply, err := pool.Execute(context.Background(), piRPCPoolRequest(t, prompt))
				if err != nil {
					t.Fatalf("call %d: %v", i, err)
				}
				if reply != "Hello world" {
					t.Fatalf("call %d reply = %q", i, reply)
				}
			}
			recs := readPirpcLog(t, logPath)
			if got := pirpcLogCount(recs, "boot", ""); got != 2 {
				t.Errorf("Pi processes started = %d, want 2 (failed reset restarts cold)", got)
			}
			if got := pirpcLogCount(recs, "in", "new_session"); got != 1 {
				t.Errorf("new_session requests = %d, want 1", got)
			}
		})
	}
}

func startPiRPCEphemeralProcess(t *testing.T, newSession string) *pirpcProcess {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(pirpcStandinLogEnv, filepath.Join(t.TempDir(), "standin.jsonl"))
	t.Setenv(pirpcStandinNewSessionEnv, newSession)
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	b := PiRPCBackend{Runtime: wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()}), Command: exe}
	proc, err := b.Start(context.Background(), StartSpec{
		Ephemeral: true,
		Root:      os.TempDir(),
		Cwd:       os.TempDir(),
		Env:       environ(),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = proc.Close() })
	return proc.(*pirpcProcess)
}

func TestPiRPCProcessResetOutcomes(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	ctx := context.Background()
	t.Run("success", func(t *testing.T) {
		p := startPiRPCEphemeralProcess(t, "")
		if err := p.Reset(ctx); err != nil {
			t.Fatalf("Reset: %v", err)
		}
		// The process stays usable: a second reset also works.
		if err := p.Reset(ctx); err != nil {
			t.Fatalf("second Reset: %v", err)
		}
	})
	t.Run("success false", func(t *testing.T) {
		p := startPiRPCEphemeralProcess(t, "fail")
		err := p.Reset(ctx)
		if err == nil || !strings.Contains(err.Error(), "new_session refused") {
			t.Fatalf("Reset = %v, want the refusal", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		p := startPiRPCEphemeralProcess(t, "cancel")
		err := p.Reset(ctx)
		if err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("Reset = %v, want a cancelled error", err)
		}
	})
	t.Run("process dies", func(t *testing.T) {
		p := startPiRPCEphemeralProcess(t, "exit")
		if err := p.Reset(ctx); err == nil {
			t.Fatal("Reset on a dying process succeeded")
		}
	})
	t.Run("context timeout", func(t *testing.T) {
		p := startPiRPCEphemeralProcess(t, "hang")
		tctx, cancel := wstestutil.ShortTimeoutContext(t, 200*time.Millisecond)
		defer cancel()
		if err := p.Reset(tctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Reset = %v, want deadline exceeded", err)
		}
	})
	t.Run("context cancelled before send", func(t *testing.T) {
		p := startPiRPCEphemeralProcess(t, "")
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if err := p.Reset(cctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Reset = %v, want canceled", err)
		}
	})
	t.Run("closed process", func(t *testing.T) {
		p := startPiRPCEphemeralProcess(t, "")
		_ = p.Close()
		if err := p.Reset(ctx); err == nil {
			t.Fatal("Reset on a closed process succeeded")
		}
	})
}

// invalidateFake is a pool with fake claude and codex harnesses; InvalidateHarness
// is harness-agnostic, so fakes cover it without a real backend.
func invalidateFake(t *testing.T) (*EphemeralPool, map[string]*fakeEphemeralBackend) {
	t.Helper()
	fakes := map[string]*fakeEphemeralBackend{BackendClaude: {}, BackendCodex: {}}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends: map[string]Backend{
			BackendClaude: fakes[BackendClaude],
			BackendCodex:  fakes[BackendCodex],
		},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	t.Cleanup(func() { _ = pool.Close() })
	return pool, fakes
}

func (p *fakeEphemeralProcess) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func TestEphemeralPoolInvalidateHarnessEvictsIdle(t *testing.T) {
	t.Parallel()
	pool, fakes := invalidateFake(t)
	run := func(harness, prompt string) string {
		t.Helper()
		reply, err := pool.Execute(context.Background(), EphemeralRequest{
			Acquire: AcquireSpec{Harness: harness, Model: "m", Mode: BoundedRotation},
			Prompt:  prompt,
			Timeout: 2 * time.Second,
		})
		if err != nil {
			t.Fatalf("%s %s: %v", harness, prompt, err)
		}
		return reply
	}
	run(BackendClaude, "a")
	run(BackendCodex, "a")
	if got := run(BackendClaude, "b"); got != "p1:b" {
		t.Fatalf("warm reuse reply = %q, want p1:b", got)
	}

	if got := pool.InvalidateHarness(BackendClaude); got != 1 {
		t.Fatalf("InvalidateHarness evicted %d, want 1", got)
	}
	if !fakes[BackendClaude].procs[0].isClosed() {
		t.Error("the idle claude process was not closed")
	}
	if fakes[BackendCodex].procs[0].isClosed() || pool.SlotCount() != 1 {
		t.Errorf("another harness was touched: closed=%v slots=%d", fakes[BackendCodex].procs[0].isClosed(), pool.SlotCount())
	}
	if got := run(BackendClaude, "c"); got != "p2:c" {
		t.Errorf("post-invalidate reply = %q, want a fresh process p2", got)
	}
	if got := run(BackendCodex, "b"); got != "p1:b" {
		t.Errorf("codex reply = %q, want its warm p1", got)
	}

	if got := pool.InvalidateHarness(""); got != 2 {
		t.Errorf("InvalidateHarness(\"\") evicted %d, want 2", got)
	}
	if pool.SlotCount() != 0 {
		t.Errorf("slots left = %d", pool.SlotCount())
	}
	var nilPool *EphemeralPool
	if nilPool.InvalidateHarness(BackendClaude) != 0 {
		t.Error("nil pool evicted something")
	}
	_ = pool.Close()
	if pool.InvalidateHarness(BackendClaude) != 0 {
		t.Error("closed pool evicted something")
	}
}

// waitForGateWaiters blocks until some slot's gate has n queued callers, so a
// test can release a held call knowing the next one is already waiting.
func waitForGateWaiters(t *testing.T, pool *EphemeralPool, n int) {
	t.Helper()
	wstestutil.Wait(t, "queued slot callers", func() (bool, string) {
		pool.mu.Lock()
		got := 0
		for _, slot := range pool.slots {
			slot.gate.mu.Lock()
			got += len(slot.gate.waiters)
			slot.gate.mu.Unlock()
		}
		pool.mu.Unlock()
		return got >= n, fmt.Sprintf("queued=%d want=%d", got, n)
	})
}

func TestEphemeralPoolInvalidateHarnessBusySlotNeverReused(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	fake := &fakeEphemeralBackend{
		newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
			p := newFakeEphemeralProcess(idx, true)
			if idx == 1 {
				p.onSend = func(fp *fakeEphemeralProcess, text string) {
					close(entered)
					<-release
					fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "p1:" + text, Final: true}}
					fp.events <- Event{TurnEnd: true}
				}
			}
			return p
		},
	}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: fake},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()
	budget := time.Until(wstestutil.WaitDeadline(t))
	req := func(prompt string) EphemeralRequest {
		return EphemeralRequest{
			Acquire: AcquireSpec{Harness: BackendClaude, Model: "m", Mode: BoundedRotation},
			Prompt:  prompt,
			Timeout: budget,
		}
	}

	var wg sync.WaitGroup
	defer wg.Wait()
	defer unblock()
	replies := make([]string, 2)
	errs := make([]error, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		replies[0], errs[0] = pool.Execute(context.Background(), req("first"))
	}()
	wstestutil.WaitSignal(t, "first pool request entered", entered)

	if got := pool.InvalidateHarness(BackendClaude); got != 0 {
		t.Fatalf("evicted %d busy slots, want 0", got)
	}
	if fake.procs[0].isClosed() {
		t.Fatal("the in-flight process was closed under its call")
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		replies[1], errs[1] = pool.Execute(context.Background(), req("second"))
	}()
	waitForGateWaiters(t, pool, 1) // "second" is queued on the slot gate
	unblock()
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if replies[0] != "p1:first" {
		t.Errorf("in-flight call reply = %q, want it to finish on p1", replies[0])
	}
	if replies[1] != "p2:second" {
		t.Errorf("queued call reply = %q, want a fresh p2", replies[1])
	}
	if !fake.procs[0].isClosed() {
		t.Error("the stale process was not closed after its call")
	}
	// The fresh process is current again and is reused warm.
	reply, err := pool.Execute(context.Background(), req("third"))
	if err != nil || reply != "p2:third" {
		t.Fatalf("third call = %q, %v; want warm p2", reply, err)
	}
	if fake.startCount() != 2 {
		t.Errorf("starts = %d, want 2", fake.startCount())
	}
}

func TestEphemeralPoolInvalidateHarnessDuringStartLeavesProcessStale(t *testing.T) {
	t.Parallel()
	var pool *EphemeralPool
	fake := &fakeEphemeralBackend{}
	fake.newProc = func(_ StartSpec, idx int) *fakeEphemeralProcess {
		if idx == 1 {
			// Lands while the process is still binding what it starts with; the
			// pool holds no lock across Start, so it runs inline and the epoch is
			// bumped before Start returns.
			pool.InvalidateHarness(BackendClaude)
		}
		return newFakeEphemeralProcess(idx, true)
	}
	pool = NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: fake},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()
	req := func(prompt string) EphemeralRequest {
		return EphemeralRequest{
			Acquire: AcquireSpec{Harness: BackendClaude, Model: "m", Mode: BoundedRotation},
			Prompt:  prompt,
			Timeout: 5 * time.Second,
		}
	}
	if reply, err := pool.Execute(context.Background(), req("a")); err != nil || reply != "p1:a" {
		t.Fatalf("first call = %q, %v", reply, err)
	}
	if !fake.procs[0].isClosed() {
		t.Error("a process started before the invalidation was kept warm")
	}
	if reply, err := pool.Execute(context.Background(), req("b")); err != nil || reply != "p2:b" {
		t.Fatalf("second call = %q, %v; want a fresh p2", reply, err)
	}
}
