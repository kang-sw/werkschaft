package wsdo

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dop251/goja"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func executeTest(code string, invoke InvokeFunc, limits Limits) Result {
	return Run(context.Background(), RunOptions{Code: code,
		ToolPaths: []string{"compact", "git.status", "ext.chat.search", "memo.delete", "fail", "fail2", "worktree.release", "tick"}, Invoke: invoke, Limits: limits})
}

func TestRunESFeaturesAndSynchronousPromises(t *testing.T) {
	var paths []string
	r := executeTest(`const {a, b = 3} = {a: 2};
let nums = [a,b,4].map(x=>x*2).filter(x=>x>4);
const found = nums.find(x=>x===6);
const obj = null;
const map = new Map([['a',found]]), set = new Set(nums);
const [x,y] = await Promise.all([ws.compact(),ws.git.status()]);
const z = await ws.ext.chat.search({query: `+"`value ${map.get('a')}`"+`});
ws.memo.delete({key: 'x'});
try { throw new Error('caught'); } catch(e) { nums.push(10); } finally { nums.push(12); }
return {nums,found,n:obj?.a ?? 9, size:set.size,x,y,z};`, func(_ context.Context, req CallRequest) CallResult {
		paths = append(paths, req.Path)
		if req.Args == nil || req.Step != len(paths) {
			t.Fatalf("bad request: %+v", req)
		}
		return CallResult{Value: req.Path, Summary: "done\nnext"}
	}, Limits{})
	if r.Err != nil {
		t.Fatal(r.Formatted)
	}
	if !reflect.DeepEqual(paths, []string{"compact", "git.status", "ext.chat.search", "memo.delete"}) {
		t.Fatal(paths)
	}
	want := `{"found":6,"n":9,"nums":[6,8,10,12],"size":2,"x":"compact","y":"git.status","z":"ext.chat.search"}`
	if !strings.HasPrefix(r.Formatted, want) {
		t.Fatal(r.Formatted)
	}
	for i, line := range []int{6, 6, 7, 8} {
		if r.Trace[i].Line != line {
			t.Fatalf("trace %d: %+v", i, r.Trace)
		}
	}
}

func TestRunFreshVMAndNoValue(t *testing.T) {
	for _, code := range []string{"", "return;", "return undefined;"} {
		r := executeTest(code, nil, Limits{})
		if r.Err != nil || r.HasValue || !strings.HasPrefix(r.Formatted, "(ok)\n\n--- trace (0 calls,") {
			t.Fatal(r)
		}
	}
	r := executeTest("Object.transient = 123; return Object.transient;", nil, Limits{})
	if r.Err != nil || r.Value != float64(123) {
		t.Fatal(r)
	}
	r = executeTest("return Object.transient;", nil, Limits{})
	if r.Err != nil || r.HasValue {
		t.Fatal(r)
	}
}

func TestRunExactLinesAndZeroSideEffects(t *testing.T) {
	for _, tail := range []string{"const x = ;", "eval('1');", "ws.unknown();", "ws.git.status({denied:true});", "const x=1; const x=2;"} {
		calls := 0
		r := Run(context.Background(), RunOptions{Code: "ws.compact();\n\n" + tail, ToolPaths: []string{"compact", "git.status"},
			Invoke: func(context.Context, CallRequest) CallResult { calls++; return CallResult{} },
			StaticCheck: func(site ToolCallSite) []Diagnostic {
				if _, ok := site.LiteralProps["denied"]; ok {
					return []Diagnostic{{Message: "policy refused"}}
				}
				return nil
			}})
		if r.Err == nil || !r.StaticRefused || calls != 0 || !strings.Contains(r.Formatted, "L3") {
			t.Fatalf("tail %q: calls=%d %+v", tail, calls, r)
		}
	}
	r := executeTest("let x = 1;\nthrow new Error('broken');", nil, Limits{})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "L2") {
		t.Fatal(r)
	}
	r = executeTest("let x=1;\nws.fail();\nws.compact();", func(context.Context, CallRequest) CallResult { return CallResult{Err: errors.New("broken")} }, Limits{})
	if r.Err == nil || len(r.Trace) != 1 || r.Trace[0].Line != 2 || !strings.Contains(r.Err.Error(), "L2") {
		t.Fatal(r)
	}
}

func TestRunCatchRecoveryAndNestedFinally(t *testing.T) {
	invoke := func(_ context.Context, req CallRequest) CallResult {
		if strings.HasPrefix(req.Path, "fail") {
			return CallResult{Err: errors.New(req.Path)}
		}
		return CallResult{Value: true}
	}
	r := executeTest("try { ws.fail(); } catch(e) { if (!(e instanceof Error)) throw e; } return 42;", invoke, Limits{})
	if r.Err != nil || r.Value != float64(42) {
		t.Fatal(r)
	}
	r = executeTest(`try {
 try {
  ws.fail();
  ws.compact();
 } finally { ws.git.status(); }
} finally { ws.worktree.release(); }`, invoke, Limits{})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "fail") || len(r.Trace) != 3 {
		t.Fatal(r)
	}
	for i, path := range []string{"fail", "git.status", "worktree.release"} {
		if r.Trace[i].Tool != path {
			t.Fatal(r.Trace)
		}
	}
	if r.Trace[0].Line != 3 || r.Trace[1].Line != 5 || r.Trace[2].Line != 6 {
		t.Fatal(r.Trace)
	}
}

func TestRunPrimaryErrorPreservation(t *testing.T) {
	invoke := func(_ context.Context, req CallRequest) CallResult { return CallResult{Err: errors.New(req.Path)} }
	for _, code := range []string{
		"try {\n ws.fail();\n} finally {\n ws.fail2();\n}",
		"try { ws.fail(); } finally { ws.fail2(); }",
		"function helper(){ws.fail();} try{helper();}finally{ws.fail2();}",
		"try{try{ws.fail();}catch(e){throw e;}}finally{ws.fail2();}",
		"try{throw new Error('fail');}finally{ws.fail2();}",
		"try{ws.fail();}finally{throw new Error('fail2');}",
	} {
		r := executeTest(code, invoke, Limits{})
		if r.PrimaryErr == nil || !strings.Contains(r.PrimaryErr.Error(), "fail") || strings.Contains(r.PrimaryErr.Error(), "fail2") || r.SecondaryFinallyErr == nil || !strings.Contains(r.SecondaryFinallyErr.Error(), "fail2") {
			t.Fatal(r)
		}
	}
	r := executeTest("try { ws.fail(); } catch(e) {} finally { ws.fail2(); }", invoke, Limits{})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "fail2") || r.SecondaryFinallyErr != nil {
		t.Fatal(r)
	}
	for _, code := range []string{
		"try{try{ws.fail();}catch(e){}}finally{ws.fail2();}",
		"try{ws.fail();}catch(e){};try{}finally{ws.fail2();}",
	} {
		r := executeTest(code, invoke, Limits{})
		if r.Err == nil || !strings.Contains(r.Err.Error(), "fail2") || r.SecondaryFinallyErr != nil {
			t.Fatal(r)
		}
	}
}

func TestRunDefaultLimitsAndMetrics(t *testing.T) {
	l := DefaultLimits()
	if l.MaxScriptBytes != 32768 || l.MaxCallStack != 256 || l.MaxMainCalls != 32 || l.MaxStateOps != 128 || l.MaxCleanupStateOps != 16 || l.MaxCleanupCalls != 8 || l.SoftDeadline != 110*time.Second || l.HardDeadline != 120*time.Second || l.CleanupGrace != 10*time.Second || l.CPUSliceLimit != 2*time.Second || l.HeapSamplePeriod != 50*time.Millisecond || l.HeapGrowthLimit != 128<<20 || l.MaxInnerArgBytes != 262144 || l.MaxReturnBytes != 49152 || l.MaxTotalBytes != 65536 || l.MaxStringBytes != 4194304 || l.MaxArrayLen != 100000 || l.Now == nil || l.ReadHeapObjects == nil {
		t.Fatal(l)
	}
	if l.ReadHeapObjects() == 0 {
		t.Fatal("default runtime/metrics sampler read no heap objects")
	}
}

func TestRunBudgetRecheckAfterToJSON(t *testing.T) {
	count := 0
	r := executeTest(`const arg={toJSON(){ws.tick();return {};}};try{ws.tick(arg);}finally{ws.worktree.release();}`, func(_ context.Context, req CallRequest) CallResult { count++; return CallResult{} }, Limits{MaxMainCalls: 1})
	if r.Err == nil || count != 2 || len(r.Trace) != 2 || !r.Trace[1].Finally {
		t.Fatal(r, count)
	}
	r = runBounded(t, RunOptions{Code: `ws.tick({toJSON(){while(true){} }});`, ToolPaths: []string{"tick"}, Limits: Limits{CPUSliceLimit: 20 * time.Millisecond}})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "CPU slice") {
		t.Fatal(r)
	}
}

type virtualClock struct{ nanos atomic.Int64 }

func (c *virtualClock) now() time.Time      { return time.Unix(0, c.nanos.Load()) }
func (c *virtualClock) add(d time.Duration) { c.nanos.Add(int64(d)) }

func TestRunMainCapAndCleanupGrace(t *testing.T) {
	for _, failAtBoundary := range []bool{false, true} {
		t.Run(fmt.Sprint(failAtBoundary), func(t *testing.T) {
			var requests []CallRequest
			r := executeTest(`try { for(let i=0;i<33;i++) ws.tick(); } finally { ws.worktree.release(); }`, func(ctx context.Context, req CallRequest) CallResult {
				requests = append(requests, req)
				if req.Finally {
					if ctx.Err() != nil || req.Path != "worktree.release" {
						t.Fatalf("cleanup context/request: %v %+v", ctx.Err(), req)
					}
					if _, ok := ctx.Deadline(); !ok {
						t.Fatal("cleanup lacks bounded context")
					}
				}
				if failAtBoundary && req.Step == 32 {
					return CallResult{Err: errors.New("boundary tool failed")}
				}
				return CallResult{}
			}, Limits{})
			if r.Err == nil || len(r.Trace) != 33 || len(requests) != 33 || !r.Trace[32].Finally || !strings.Contains(r.Formatted, "worktree.release [cleanup] ok") {
				t.Fatal(r)
			}
			if failAtBoundary && !strings.Contains(r.Err.Error(), "boundary tool failed") {
				t.Fatal(r.Err)
			}
		})
	}
	count := 0
	r := executeTest(`try { for(let i=0;i<33;i++)ws.tick(); } finally { for(let i=0;i<20;i++)ws.worktree.release(); }`, func(_ context.Context, req CallRequest) CallResult {
		if req.Finally {
			count++
		}
		return CallResult{}
	}, Limits{})
	if r.Err == nil || count != 8 || len(r.Trace) != 40 {
		t.Fatal(r, count)
	}
	r = executeTest(`try { for(let i=0;i<33;i++)ws.tick(); } catch(e) {return 'suppressed';}`, func(context.Context, CallRequest) CallResult { return CallResult{} }, Limits{})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "call limit") {
		t.Fatal(r)
	}
}

func TestRunSoftDeadlineAndCancellationDuringCall(t *testing.T) {
	for _, mode := range []string{"soft", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			clock := &virtualClock{}
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), "fixture", "retained"))
			defer cancel()
			var requests []CallRequest
			r := Run(ctx, RunOptions{Code: `try { ws.tick(); } finally { ws.worktree.release(); }`, ToolPaths: []string{"tick", "worktree.release"}, Limits: Limits{Now: clock.now}, Invoke: func(callCtx context.Context, req CallRequest) CallResult {
				requests = append(requests, req)
				if len(requests) == 1 {
					if mode == "soft" {
						clock.add(111 * time.Second)
						return CallResult{Err: context.DeadlineExceeded}
					} else {
						cancel()
					}
					return CallResult{}
				}
				if !req.Finally || callCtx.Err() != nil || callCtx.Value("fixture") != "retained" {
					t.Fatalf("bad cleanup %+v ctx=%v", req, callCtx.Err())
				}
				return CallResult{}
			}})
			if r.Err == nil || len(requests) != 2 || !requests[1].Finally {
				t.Fatal(r, requests)
			}
		})
	}
}

func TestRunCancellationBeforeCallAndFalseSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var requests []CallRequest
	r := Run(ctx, RunOptions{Code: `try { ws.tick(); } catch(e) { return 1; } finally { ws.worktree.release(); }`, ToolPaths: []string{"tick", "worktree.release"}, Invoke: func(callCtx context.Context, req CallRequest) CallResult {
		requests = append(requests, req)
		if callCtx.Err() != nil {
			t.Fatal(callCtx.Err())
		}
		return CallResult{}
	}})
	if r.Err == nil || len(requests) != 1 || !requests[0].Finally || requests[0].Path != "worktree.release" {
		t.Fatal(r, requests)
	}
}

func TestRunSoftDeadlineCancelsBlockedHost(t *testing.T) {
	clock := &virtualClock{}
	var requests []CallRequest
	r := runBounded(t, RunOptions{Code: `try{ws.tick();}finally{ws.worktree.release();}`, ToolPaths: []string{"tick", "worktree.release"}, Limits: Limits{Now: clock.now}, Invoke: func(ctx context.Context, req CallRequest) CallResult {
		requests = append(requests, req)
		if req.Path == "tick" {
			clock.add(111 * time.Second)
			<-ctx.Done()
			return CallResult{Err: ctx.Err()}
		} else if !req.Finally || ctx.Err() != nil {
			t.Errorf("invalid cleanup request %+v: %v", req, ctx.Err())
		}
		return CallResult{}
	}})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "soft deadline") || len(requests) != 2 || !requests[1].Finally {
		t.Fatal(r, requests)
	}
}

func TestRunApprovalPauseExcludesWallBudgets(t *testing.T) {
	clock := &virtualClock{}
	r := executeTest("ws.tick(); ws.tick(); return 1;", func(_ context.Context, req CallRequest) CallResult {
		req.PauseTimer()
		req.PauseTimer()
		clock.add(1000 * time.Second)
		req.ResumeTimer()
		req.ResumeTimer()
		return CallResult{}
	}, Limits{Now: clock.now})
	if r.Err != nil || len(r.Trace) != 2 || r.Trace[1].Finally {
		t.Fatal(r)
	}
}

func TestRunWatchdogObservesPausedApproval(t *testing.T) {
	clock := &virtualClock{}
	var waiting atomic.Bool
	observed := make(chan struct{}, 1)
	now := func() time.Time {
		if waiting.Load() {
			select {
			case observed <- struct{}{}:
			default:
			}
		}
		return clock.now()
	}
	r := runBounded(t, RunOptions{Code: `ws.tick();return 1;`, ToolPaths: []string{"tick"}, Limits: Limits{Now: now}, Invoke: func(_ context.Context, req CallRequest) CallResult {
		req.PauseTimer()
		clock.add(1000 * time.Second)
		waiting.Store(true)
		<-observed // The watchdog samples elapsed time while approval is paused.
		waiting.Store(false)
		req.ResumeTimer()
		return CallResult{}
	}})
	if r.Err != nil || r.Value != float64(1) {
		t.Fatal(r)
	}
}

// runBounded checks termination, not scheduler speed; wstestutil provides the
// CI-scaled failure budget independently of the sandbox's short test limits.
func runBounded(t *testing.T, opts RunOptions) Result {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan Result, 1)
	go func() { ch <- Run(ctx, opts) }()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case r := <-ch:
		return r
	case <-timer.C:
		cancel()
		t.Fatal("sandbox did not terminate")
		return Result{}
	}
}

func TestRunCPUWatchdogAndRecursion(t *testing.T) {
	r := runBounded(t, RunOptions{Code: "while(true){}", Limits: Limits{CPUSliceLimit: 20 * time.Millisecond}})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "pure-JS CPU slice limit") {
		t.Fatal(r)
	}
	r = executeTest("function recurse(){return recurse();} return recurse();", nil, Limits{})
	if r.Err == nil || !strings.Contains(strings.ToLower(r.Err.Error()), "stack") {
		t.Fatal(r)
	}
}

func TestRunWatchdogPausesDuringHost(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan Result, 1)
	joined := make(chan struct{})
	var releaseOnce sync.Once
	releaseHost := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(func() { releaseHost(); wstestutil.WaitSignal(t, "slow host fixture joined", joined) })
	go func() {
		defer close(joined)
		done <- executeTest("ws.tick(); return 7;", func(context.Context, CallRequest) CallResult { close(entered); <-release; return CallResult{} }, Limits{CPUSliceLimit: 40 * time.Millisecond})
	}()
	wstestutil.WaitSignal(t, "Go host call entered", entered)
	// The callback is known to be running. Hold it past the CPU slice to prove
	// host time cannot trigger a bytecode interrupt; release and join below.
	timer := time.NewTimer(120 * time.Millisecond)
	<-timer.C
	releaseHost()
	budget := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer budget.Stop()
	select {
	case r := <-done:
		if r.Err != nil || r.Value != float64(7) {
			t.Fatal(r)
		}
	case <-budget.C:
		t.Fatal("host call did not finish")
	}
}

func TestRunHardCeilingAndRunawayFinally(t *testing.T) {
	outer := runBounded(t, RunOptions{Code: `while(true){}`, Limits: Limits{HardDeadline: 20 * time.Millisecond, CleanupGrace: 20 * time.Millisecond, CPUSliceLimit: 10 * time.Second}})
	if outer.Err == nil || !strings.Contains(outer.Err.Error(), "hard deadline") {
		t.Fatal(outer)
	}
	clock := &virtualClock{}
	r := runBounded(t, RunOptions{Code: `try { ws.tick(); } finally { while(true){} }`, ToolPaths: []string{"tick"}, Limits: Limits{Now: clock.now, CPUSliceLimit: 10 * time.Second, CleanupGrace: time.Second}, Invoke: func(context.Context, CallRequest) CallResult {
		clock.add(111 * time.Second)
		return CallResult{Err: context.DeadlineExceeded}
	}})
	if r.Err == nil || (!strings.Contains(r.Err.Error(), "grace") && !strings.Contains(r.Err.Error(), "hard")) {
		t.Fatal(r)
	}
}

func TestRunHeapSamplerInjectedAndReal(t *testing.T) {
	for _, injected := range []bool{true, false} {
		t.Run(fmt.Sprint(injected), func(t *testing.T) {
			limits := Limits{HeapSamplePeriod: time.Millisecond, HeapGrowthLimit: 1, CPUSliceLimit: 2 * time.Second}
			if injected {
				var samples atomic.Uint64
				limits.ReadHeapObjects = func() uint64 { return samples.Add(2) }
			}
			r := runBounded(t, RunOptions{Code: `let s='a';while(true){s+=s;if(s.length>32768)s='a';}`, Limits: limits})
			if r.Err == nil || !strings.Contains(r.Err.Error(), "memory growth") {
				t.Fatal(r)
			}
		})
	}
}

func TestRunRuntimeArgsAndPayloadCap(t *testing.T) {
	for _, expr := range []string{`'x'`, `3`, `true`, `null`, `[]`, `()=>1`} {
		r := executeTest(`const arg=`+expr+`;try {ws.tick(arg);} catch(e) {return e instanceof TypeError;}`, func(context.Context, CallRequest) CallResult { t.Fatal("invalid arg dispatched"); return CallResult{} }, Limits{})
		if r.Err != nil || r.Value != true {
			t.Fatal(expr, r)
		}
	}
	for _, code := range []string{`ws.tick();`, `ws.tick(undefined);`, `let arg={x:1};ws.tick(arg);`} {
		r := executeTest(code, func(_ context.Context, req CallRequest) CallResult {
			if req.Args == nil {
				t.Fatal("nil args")
			}
			return CallResult{}
		}, Limits{})
		if r.Err != nil || len(r.Trace) != 1 {
			t.Fatal(r)
		}
	}
	r := executeTest(`const arg={s:'x'.repeat(262144)};try{ws.tick(arg);}catch(e){return e instanceof RangeError;}`, func(context.Context, CallRequest) CallResult {
		t.Fatal("oversized args dispatched")
		return CallResult{}
	}, Limits{})
	if r.Err != nil || r.Value != true {
		t.Fatal(r)
	}
}

func TestRunUnsettledPromiseAndReturnJSON(t *testing.T) {
	r := executeTest("await new Promise(()=>{});", nil, Limits{})
	if r.Err == nil || r.Err.Error() != "unsettled promise: ws/do has no async event loop or timers" {
		t.Fatal(r)
	}
	r = executeTest(`return {text:'<&>',v:[1,null,true]};`, nil, Limits{})
	if r.Err != nil || !strings.HasPrefix(r.Formatted, `{"text":"<&>","v":[1,null,true]}`) {
		t.Fatal(r)
	}
	r = executeTest(`const x={};x.self=x;return x;`, nil, Limits{})
	if r.Err == nil {
		t.Fatal("cyclic result accepted", r)
	}
}

func TestRunSourceMapDirectivesNeverLoadOrRewrite(t *testing.T) {
	r := executeTest("ws.tick();\nthrow new Error('mapped');\n//# sourceMappingURL=file:///not-readable.map", func(context.Context, CallRequest) CallResult { return CallResult{} }, Limits{})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "L2") || len(r.Trace) != 1 || r.Trace[0].Line != 1 {
		t.Fatal(r)
	}
}

func TestRunRejectedUnreadableValuesDoNotPanic(t *testing.T) {
	tick := func(context.Context, CallRequest) CallResult { return CallResult{Summary: "ok"} }
	cases := []struct {
		name    string
		code    string
		want    int
		wantMsg string
	}{
		{"null-proto", "ws.tick();\nthrow Object.create(null);", 1, "script rejected with an unreadable error"},
		{"throwing-toString", "ws.tick();\nthrow {toString(){throw new Error('conversion failed');}};", 1, "script rejected with an unreadable error"},
		{"throwing-stack-getter", "ws.tick();\nthrow {get stack(){throw new Error('getter failed');}};", 1, "script rejected with an unreadable error"},
		{"symbol", "ws.tick();\nthrow Symbol('opaque');", 1, "opaque"},
		{"try-finally-null-proto", "try { ws.tick(); throw Object.create(null); } finally { ws.tick(); }", 2, "script rejected with an unreadable error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := executeTest(tc.code, tick, Limits{})
			if r.Err == nil || !strings.Contains(r.Err.Error(), tc.wantMsg) {
				t.Fatalf("unexpected error: %v", r.Err)
			}
			if len(r.Trace) != tc.want {
				t.Fatalf("trace len = %d, want %d: %+v", len(r.Trace), tc.want, r.Trace)
			}
			if !strings.Contains(r.Formatted, tc.wantMsg) || !strings.Contains(r.Formatted, "--- trace (") {
				t.Fatalf("unexpected formatted output:\n%s", r.Formatted)
			}
		})
	}
	r := executeTest("throw {toString(){while(true){}}};", tick, Limits{CPUSliceLimit: 100 * time.Millisecond})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "CPU slice") {
		t.Fatalf("expected watchdog error for looping toString, got %v", r.Err)
	}
}

func TestRunStaticDiagnosticsAppearOnce(t *testing.T) {
	for _, code := range []string{"ws.unknown();", "ws.unknown();\nws.missing();"} {
		t.Run(code, func(t *testing.T) {
			r := executeTest(code, func(context.Context, CallRequest) CallResult {
				t.Fatal("static refusal invoked a tool")
				return CallResult{}
			}, Limits{})
			wantCount := strings.Count(code, "\n") + 1
			if !r.StaticRefused || len(r.StaticDiagnostics) != wantCount || r.Err == nil || r.PrimaryErr != r.Err {
				t.Fatalf("static error contract: %+v", r)
			}
			wantHeader := fmt.Sprintf("error: static validation failed (%d issue(s))\n", wantCount)
			if !strings.HasPrefix(r.Formatted, wantHeader) {
				t.Fatal(r.Formatted)
			}
			for _, d := range r.StaticDiagnostics {
				line := fmt.Sprintf("L%d %s", d.Line, d.Message)
				if strings.Count(r.Formatted, line) != 1 || strings.Contains(r.Formatted, fmt.Sprintf("L%d:", d.Line)) {
					t.Fatalf("duplicated diagnostic %q: %s", line, r.Formatted)
				}
				if !strings.Contains(r.Err.Error(), fmt.Sprintf("L%d:", d.Line)) {
					t.Fatalf("original error lost diagnostics: %v", r.Err)
				}
			}
			if len(r.Trace) != 0 {
				t.Fatal(r.Trace)
			}
		})
	}
}

func TestRunStaticDuplicateDiagnostics(t *testing.T) {
	invoke := func(context.Context, CallRequest) CallResult {
		t.Fatal("static refusal invoked a tool")
		return CallResult{}
	}
	// Validate owns recursive refusal: one diagnostic even with bad args,
	// and no unknown/policy duplicate from Run's check wrapper.
	for _, code := range []string{`ws.do(null);`, `ws.call({}, {});`, `ws.do({code:"x"});`} {
		r := executeTest(code, invoke, Limits{})
		if !r.StaticRefused || len(r.StaticDiagnostics) != 1 || !strings.Contains(r.StaticDiagnostics[0].Message, "recursive") || r.StaticDiagnostics[0].Schema != nil {
			t.Fatalf("recursive %q: %+v\n%s", code, r.StaticDiagnostics, r.Formatted)
		}
	}
	// Unknown with bad args: the single unknown diagnostic, no ArgError.
	r := executeTest(`ws.unknown(null);`, invoke, Limits{})
	if !r.StaticRefused || len(r.StaticDiagnostics) != 1 || r.StaticDiagnostics[0].Message != "unknown tool: unknown" || strings.Contains(r.Formatted, "must be an object") {
		t.Fatalf("unknown: %+v\n%s", r.StaticDiagnostics, r.Formatted)
	}
	// Known invalid literal without a StaticCheck: the bare ArgError verbatim.
	r = executeTest(`ws.tick(null);`, invoke, Limits{})
	if !r.StaticRefused || len(r.StaticDiagnostics) != 1 || r.StaticDiagnostics[0].Message != "ws tool arguments must be an object" || r.StaticDiagnostics[0].Schema != nil {
		t.Fatalf("invalid literal: %+v\n%s", r.StaticDiagnostics, r.Formatted)
	}
	// Standalone Validate without a checker preserves that single ArgError.
	if _, ds, err := Validate(`ws.tick(null);`, nil, Limits{}); err == nil || len(ds) != 1 || ds[0].Message != "ws tool arguments must be an object" || ds[0].Schema != nil {
		t.Fatalf("standalone validate: %v %+v", err, ds)
	}
	// Unknown short-circuits the caller's policy check; a policy diagnostic
	// owns an invalid-literal site instead of the bare ArgError.
	checks := 0
	policyRun := func(code string) Result {
		return Run(context.Background(), RunOptions{Code: code, ToolPaths: []string{"tick"}, Invoke: invoke, StaticCheck: func(site ToolCallSite) []Diagnostic {
			checks++
			return []Diagnostic{{Message: "policy refused"}}
		}})
	}
	checks = 0
	r = policyRun(`ws.unknown({});`)
	if checks != 0 || len(r.StaticDiagnostics) != 1 || r.StaticDiagnostics[0].Message != "unknown tool: unknown" {
		t.Fatalf("unknown+policy: checks=%d %+v", checks, r.StaticDiagnostics)
	}
	checks = 0
	r = policyRun(`ws.tick(null);`)
	if checks != 1 || len(r.StaticDiagnostics) != 1 || r.StaticDiagnostics[0].Message != "policy refused" || r.StaticDiagnostics[0].Schema != nil || strings.Contains(r.Formatted, "must be an object") {
		t.Fatalf("policy+invalid literal: checks=%d %+v\n%s", checks, r.StaticDiagnostics, r.Formatted)
	}
	// A checker returning the ArgError verbatim with schema yields one
	// diagnostic per site and one appendix entry across repeated sites.
	schema := &InputSchema{Tool: "tick", Text: `{"tick":true}`}
	r = Run(context.Background(), RunOptions{Code: "ws.tick(null);\nws.tick(null);", ToolPaths: []string{"tick"}, Invoke: invoke, StaticCheck: func(site ToolCallSite) []Diagnostic {
		if site.ArgShape == ArgInvalidLiteral {
			return []Diagnostic{{Message: site.ArgError, Schema: schema}}
		}
		return nil
	}})
	if len(r.StaticDiagnostics) != 2 || r.StaticDiagnostics[0].Schema != schema || r.StaticDiagnostics[1].Schema != schema {
		t.Fatalf("schema diags: %+v", r.StaticDiagnostics)
	}
	if strings.Count(r.Formatted, InputSchemaMarker) != 1 || strings.Count(r.Formatted, `tick: {"tick":true}`) != 1 || strings.Count(r.Formatted, "L1 ws tool arguments must be an object") != 1 || strings.Count(r.Formatted, "L2 ws tool arguments must be an object") != 1 {
		t.Fatalf("schema appendix: %s", r.Formatted)
	}
}

func TestRunCatchArgumentErrorSchema(t *testing.T) {
	problem := "tick: invalid arguments; the tool did not run.\nmissing required: x"
	schema := &InputSchema{Tool: "tick", Text: `{"x":1}`}
	message := problem + "\n" + InputSchemaMarker + "\n" + schema.Text
	argErr := func() *ArgumentError { return &ArgumentError{Problem: problem, Message: message, Schema: schema} }
	invoke := func(context.Context, CallRequest) CallResult { return CallResult{Err: argErr()} }
	// Caught: JS sees the exact schema-bearing Message; trace stays free of it.
	r := executeTest(`try { ws.tick({}); } catch(e) { return e.message; }`, invoke, Limits{})
	if r.Err != nil || r.Value != message {
		t.Fatalf("caught: value=%#v err=%v", r.Value, r.Err)
	}
	if len(r.Trace) != 1 || !strings.Contains(r.Trace[0].Summary, "missing required: x") || strings.Contains(r.Trace[0].Summary, InputSchemaMarker) || strings.Contains(r.Trace[0].Summary, schema.Text) {
		t.Fatalf("caught trace: %+v", r.Trace)
	}
	// Uncaught: the Go error reports only Problem; the schema appears only
	// in the bounded appendix, recovered from the wrapped ArgumentError.
	r = executeTest(`ws.tick({});`, invoke, Limits{})
	var asArg *ArgumentError
	if r.Err == nil || !errors.As(r.PrimaryErr, &asArg) || asArg.Problem != problem || asArg.Message != message || asArg.Schema != schema {
		t.Fatalf("uncaught primary: %v", r.PrimaryErr)
	}
	if !strings.Contains(r.Err.Error(), problem) || strings.Contains(r.Err.Error(), InputSchemaMarker) || strings.Contains(r.Err.Error(), schema.Text) {
		t.Fatalf("uncaught err leaked schema: %v", r.Err)
	}
	if strings.Count(r.Formatted, InputSchemaMarker) != 1 || !strings.Contains(r.Formatted, "tick: {\"x\":1}") || !strings.Contains(r.Formatted, "--- trace (") || strings.Contains(r.Trace[0].Summary, schema.Text) {
		t.Fatalf("uncaught formatted:\n%s", r.Formatted)
	}
	// Cleanup failure: primary and secondary problems stay schema-free in
	// their lines; both schemas reach the appendix once each.
	fail2Problem := "fail2: invalid arguments; the tool did not run.\nmissing required: y"
	fail2Schema := &InputSchema{Tool: "fail2", Text: `{"y":2}`}
	cleanupInvoke := func(_ context.Context, req CallRequest) CallResult {
		if req.Path == "fail2" {
			return CallResult{Err: &ArgumentError{Problem: fail2Problem, Message: fail2Problem + "\n" + InputSchemaMarker + "\n" + fail2Schema.Text, Schema: fail2Schema}}
		}
		return CallResult{Err: argErr()}
	}
	r = executeTest("try { ws.tick({}); } finally { ws.fail2({}); }", cleanupInvoke, Limits{})
	if r.PrimaryErr == nil || !strings.Contains(r.PrimaryErr.Error(), "missing required: x") || strings.Contains(r.PrimaryErr.Error(), "fail2") || r.SecondaryFinallyErr == nil || !strings.Contains(r.SecondaryFinallyErr.Error(), "missing required: y") {
		t.Fatalf("cleanup primary/secondary: %v / %v", r.PrimaryErr, r.SecondaryFinallyErr)
	}
	if strings.Count(r.Formatted, "tick: {\"x\":1}") != 1 || strings.Count(r.Formatted, "fail2: {\"y\":2}") != 1 || len(r.Trace) != 2 || strings.Contains(r.Trace[1].Summary, fail2Schema.Text) {
		t.Fatalf("cleanup formatted:\n%s", r.Formatted)
	}
}

func TestRunCompletedCallPastSoftDeadline(t *testing.T) {
	for _, watchdog := range []bool{false, true} {
		for _, next := range []bool{false, true} {
			t.Run(fmt.Sprintf("watchdog=%v/next=%v", watchdog, next), func(t *testing.T) {
				clock := &virtualClock{}
				code := `return ws.tick();`
				if next {
					code = `try { ws.tick(); ws.tick(); } catch(e) { return "suppressed"; } finally { ws.worktree.release(); }`
				}
				var requests []CallRequest
				r := runBounded(t, RunOptions{Code: code, ToolPaths: []string{"tick", "worktree.release"}, Limits: Limits{Now: clock.now}, Invoke: func(ctx context.Context, req CallRequest) CallResult {
					requests = append(requests, req)
					if len(requests) == 1 {
						clock.add(111 * time.Second)
						if watchdog {
							// Observe watchdog cancellation before returning success.
							<-ctx.Done()
						}
					} else if req.Path != "worktree.release" || !req.Finally || ctx.Err() != nil {
						t.Errorf("unexpected dispatched call: %+v ctx=%v", req, ctx.Err())
					}
					return CallResult{Value: "retained-handle"}
				}})
				if len(r.Trace) == 0 || !r.Trace[0].OK || r.Trace[0].Finally {
					t.Fatal(r)
				}
				if next {
					if r.Err == nil || !strings.Contains(r.Err.Error(), "soft deadline") || len(requests) != 2 || !requests[1].Finally {
						t.Fatal(r, requests)
					}
				} else if r.Err != nil || !r.HasValue || r.Value != "retained-handle" || len(requests) != 1 {
					t.Fatal(r, requests)
				}
			})
		}
	}
}

func TestRunLateSuccessFinallyBoundaryAndHardDeadline(t *testing.T) {
	for _, hard := range []bool{false, true} {
		t.Run(fmt.Sprint(hard), func(t *testing.T) {
			clock := &virtualClock{}
			calls := 0
			code := `try { return ws.tick(); } finally { ws.worktree.release(); }`
			want := "soft deadline"
			if hard {
				code = `return ws.tick();`
				want = "hard deadline"
			}
			r := executeTest(code, func(context.Context, CallRequest) CallResult {
				calls++
				if hard {
					clock.add(120 * time.Second)
				} else {
					clock.add(111 * time.Second)
				}
				return CallResult{Value: "handle"}
			}, Limits{Now: clock.now})
			if calls != 1 || r.Err == nil || !strings.Contains(r.Err.Error(), want) || len(r.Trace) != 1 || !r.Trace[0].OK {
				t.Fatal(r, calls)
			}
		})
	}
}

func TestRunCallCapHints(t *testing.T) {
	for _, code := range []string{`ws.tick(); ws.tick();`, `try { ws.tick(); ws.tick(); } finally { ws.worktree.release(); ws.worktree.release(); }`} {
		r := executeTest(code, func(context.Context, CallRequest) CallResult { return CallResult{} }, Limits{MaxMainCalls: 1, MaxCleanupCalls: 1})
		if !strings.Contains(r.Formatted, "split work across multiple ws/do calls") {
			t.Fatal(r.Formatted)
		}
	}
}

func TestRunHeapWatchdogGCConfirmation(t *testing.T) {
	if !isRealHeapSampler(DefaultLimits().ReadHeapObjects) {
		t.Fatal("DefaultLimits().ReadHeapObjects must be recognized as real sampler")
	}
	if isRealHeapSampler(func() uint64 { return 1 }) {
		t.Fatal("injected ReadHeapObjects must not be treated as real sampler")
	}

	t.Run("transient-spike-survives-after-gc", func(t *testing.T) {
		var gcCalls, postSamples atomic.Int32
		var gcRan, baselineTaken atomic.Bool
		limits := normalizeLimits(Limits{
			HeapSamplePeriod: time.Millisecond,
			HeapGrowthLimit:  50,
			CPUSliceLimit:    time.Until(wstestutil.Deadline(t, 0)),
			ReadHeapObjects: func() uint64 {
				if !baselineTaken.Swap(true) {
					return 100
				}
				if !gcRan.Load() {
					return 300 // Pre-GC transient garbage > 50 growth limit.
				}
				postSamples.Add(1)
				return 120 // Post-GC heap drops back within growth limit.
			},
		})
		vm := goja.New()
		if err := vm.Set("postGCVerified", func() bool { return postSamples.Load() >= 3 }); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := newRunState(ctx, vm, limits)
		s.heapConfirmGC = func() {
			gcCalls.Add(1)
			gcRan.Store(true)
		}
		var closeOnce sync.Once
		closeState := func() { closeOnce.Do(s.close) }
		t.Cleanup(closeState)
		s.start()
		_, err := vm.RunString("while (!postGCVerified()) {}")
		closeState()
		if err != nil {
			t.Fatalf("transient pre-GC spike falsely aborted script: %v", err)
		}
		if gcCalls.Load() != 1 {
			t.Fatalf("gcCalls = %d, want 1", gcCalls.Load())
		}
	})

	t.Run("cooldown-guards-repeated-sawtooth-without-masking-leak", func(t *testing.T) {
		var heap atomic.Uint64
		heap.Store(100)
		limits := normalizeLimits(Limits{
			HeapSamplePeriod: 10 * time.Millisecond,
			HeapGrowthLimit:  50,
			ReadHeapObjects:  heap.Load,
		})
		s := newRunState(context.Background(), goja.New(), limits)
		s.heapConfirmGC = func() {}
		t0 := time.Now()
		s.mu.Lock()
		s.heapBaseline = 100
		s.cpuStart = t0
		s.heapSampleAt = t0
		s.jsActive = true
		s.jsEpoch = 1

		const cooldown = 50 * time.Millisecond
		heap.Store(300)
		reason, needGC, _ := s.sampleWatchdogLocked(t0.Add(10*time.Millisecond), false, cooldown)
		if reason != "" || !needGC {
			s.mu.Unlock()
			t.Fatalf("initial spike: reason=%q needGC=%v, want needGC=true", reason, needGC)
		}
		s.lastHeapGC = t0.Add(10 * time.Millisecond)
		heap.Store(120)
		reason, needGC, _ = s.sampleWatchdogLocked(t0.Add(10*time.Millisecond), true, cooldown)
		if reason != "" || needGC {
			s.mu.Unlock()
			t.Fatalf("post-GC safe drop: reason=%q needGC=%v", reason, needGC)
		}
		// Repeated pre-GC sawtooth inside cooldown must neither spin GC nor abort.
		heap.Store(300)
		reason, needGC, _ = s.sampleWatchdogLocked(t0.Add(25*time.Millisecond), false, cooldown)
		if reason != "" || needGC {
			s.mu.Unlock()
			t.Fatalf("spike inside cooldown: reason=%q needGC=%v", reason, needGC)
		}
		// Once cooldown elapses, a persistent growth triggers GC confirmation and aborts.
		reason, needGC, _ = s.sampleWatchdogLocked(t0.Add(65*time.Millisecond), false, cooldown)
		if reason != "" || !needGC {
			s.mu.Unlock()
			t.Fatalf("spike after cooldown: reason=%q needGC=%v, want needGC=true", reason, needGC)
		}
		reason, _, _ = s.sampleWatchdogLocked(t0.Add(65*time.Millisecond), true, cooldown)
		s.mu.Unlock()
		if !strings.Contains(reason, "memory growth") {
			t.Fatalf("retained post-GC growth reason=%q, want memory growth", reason)
		}
	})

	t.Run("retained-growth-aborts-after-gc", func(t *testing.T) {
		var gcCalls atomic.Int32
		var baselineTaken atomic.Bool
		r := runBounded(t, RunOptions{
			Code: `while(true){}`,
			Limits: Limits{
				HeapSamplePeriod: time.Millisecond,
				HeapGrowthLimit:  50,
				CPUSliceLimit:    time.Until(wstestutil.Deadline(t, 0)),
				ReadHeapObjects: func() uint64 {
					if !baselineTaken.Swap(true) {
						return 100
					}
					return 300 // Retained live growth stays > 50 even after GC.
				},
			},
			confirmHeapGC: func() { gcCalls.Add(1) },
		})
		if r.Err == nil || !strings.Contains(r.Err.Error(), "memory growth") {
			t.Fatalf("expected memory growth abort, got %v", r.Err)
		}
		if gcCalls.Load() != 1 {
			t.Fatalf("gcCalls = %d, want 1", gcCalls.Load())
		}
	})

	t.Run("abort-reason-precedence", func(t *testing.T) {
		var heap atomic.Uint64
		heap.Store(300)
		limits := normalizeLimits(Limits{
			HeapSamplePeriod: time.Millisecond,
			HeapGrowthLimit:  50,
			CPUSliceLimit:    10 * time.Millisecond,
			HardDeadline:     20 * time.Millisecond,
			CleanupGrace:     time.Millisecond,
			ReadHeapObjects:  heap.Load,
		})
		clock := &virtualClock{}
		limits.Now = clock.now
		s := newRunState(context.Background(), goja.New(), limits)
		t0 := time.Now()
		clock.add(30 * time.Millisecond)
		s.mu.Lock()
		s.heapBaseline = 100
		s.cpuStart = t0.Add(-20 * time.Millisecond)
		s.heapSampleAt = t0.Add(-5 * time.Millisecond)
		s.jsActive = true
		s.beginCleanupLocked(errors.New("cleanup"))
		// Injected sampler (heapConfirmGC == nil): heap > CPU > cleanup > hard deadline.
		reason, needGC, _ := s.sampleWatchdogLocked(t0, false, 5*time.Millisecond)
		if reason != "script memory growth limit exceeded" || needGC {
			s.mu.Unlock()
			t.Fatalf("expected memory growth precedence, got reason=%q needGC=%v", reason, needGC)
		}
		// With GC confirm enabled and an already-expired CPU slice, CPU wins without running GC.
		s.heapConfirmGC = func() { t.Fatal("unexpected GC when CPU slice already exceeded") }
		s.heapSampleAt = t0.Add(-5 * time.Millisecond)
		reason, needGC, _ = s.sampleWatchdogLocked(t0, false, 5*time.Millisecond)
		s.mu.Unlock()
		if !strings.Contains(reason, "CPU slice") || needGC {
			t.Fatalf("expected CPU slice precedence, got reason=%q needGC=%v", reason, needGC)
		}
	})
}

func TestCallableNamespaceExecutesInAnyOrder(t *testing.T) {
	orders := map[string][]string{
		"parent first":   {"curl", "curl.list", "curl.result", "curl.stop", "curl.result.tail"},
		"children first": {"curl.result.tail", "curl.stop", "curl.result", "curl.list", "curl"},
	}
	for name, paths := range orders {
		t.Run(name, func(t *testing.T) {
			listed := append([]string(nil), paths...)
			var called []string
			invoke := func(_ context.Context, req CallRequest) CallResult {
				called = append(called, req.Path)
				return CallResult{Value: req.Path}
			}
			r := Run(context.Background(), RunOptions{ToolPaths: paths, Invoke: invoke,
				Code: `return [ws.curl({url:'u'}), ws.curl.list(), ws.curl.result({id:'j'}), ws.curl.stop({id:'j'}), ws.curl.result.tail()];`})
			if r.Err != nil {
				t.Fatal(r.Formatted)
			}
			want := []string{"curl", "curl.list", "curl.result", "curl.stop", "curl.result.tail"}
			if !reflect.DeepEqual(called, want) || !reflect.DeepEqual(r.Value, []any{"curl", "curl.list", "curl.result", "curl.stop", "curl.result.tail"}) {
				t.Fatalf("called %v, value %v", called, r.Value)
			}
			if len(r.Trace) != len(want) {
				t.Fatalf("trace: %+v", r.Trace)
			}
			if !reflect.DeepEqual(paths, listed) {
				t.Fatalf("caller's ToolPaths reordered: %v", paths)
			}
			called = nil
			r = Run(context.Background(), RunOptions{ToolPaths: paths, Invoke: invoke, Code: `ws.curl(); ws.curl.missing();`})
			if !r.StaticRefused || len(called) != 0 {
				t.Fatalf("unknown child must refuse before any call: %v %s", called, r.Formatted)
			}
		})
	}
}

func TestCallableNamespaceRejectsCollisions(t *testing.T) {
	cases := [][]string{
		{"curl", "curl", "curl.list"},
		{"curl", "curl.list", "curl.list"},
		{"curl", "curl."},
		{"blob", "blob.list"},
		{"local", "local.list"},
		{"global", "global.list"},
	}
	for _, child := range []string{"name", "length", "caller", "arguments", "call", "apply", "bind", "toString", "hasOwnProperty", "prototype", "constructor", "__proto__"} {
		cases = append(cases, []string{"curl", "curl." + child})
	}
	for _, paths := range cases {
		reversed := append([]string(nil), paths...)
		slices.Reverse(reversed)
		for _, order := range [][]string{paths, reversed} {
			r := Run(context.Background(), RunOptions{Code: `return 1;`, ToolPaths: order})
			if r.Err == nil || r.HasValue {
				t.Errorf("%v: accepted: %s", order, r.Formatted)
			}
		}
	}
}

func TestCallableNamespaceIsFrozen(t *testing.T) {
	// Preflight forbids using ws as a value, so inspect the bound VM directly.
	vm := goja.New()
	if err := harden(vm, Limits{}); err != nil {
		t.Fatal(err)
	}
	bridge := &hostBridge{vm: vm}
	if err := bridge.bind([]string{"curl.list", "curl", "curl.stop"}); err != nil {
		t.Fatal(err)
	}
	frozen, err := vm.RunString(`Object.isFrozen(ws) && Object.isFrozen(ws.curl) && typeof ws.curl === 'function' && typeof ws.curl.list === 'function'`)
	if err != nil || !frozen.ToBoolean() {
		t.Fatalf("frozen=%v err=%v", frozen, err)
	}
	for _, mutation := range []string{
		`ws.curl = 1`, `ws.curl.list = 1`, `ws.curl.extra = 1`, `delete ws.curl.stop`,
		`Object.defineProperty(ws.curl, 'extra', {value: 1})`, `Object.setPrototypeOf(ws.curl, null)`,
	} {
		if _, err := vm.RunString(`'use strict'; ` + mutation); err == nil {
			t.Errorf("mutation succeeded: %s", mutation)
		}
	}
}
