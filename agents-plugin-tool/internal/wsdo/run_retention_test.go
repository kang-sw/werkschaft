package wsdo

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// runRetentionProbe is a per-call sentinel captured only by the Invoke and
// StaticCheck closures. The VM's host bridge holds those closures, so the
// probe stays reachable as long as the per-call VM, host bridge, callback
// graph, or the opts value itself survives. It does not detect retention of
// state that never references those closures (for example a standalone
// blob string or a code-keyed compiled-program cache). Its size keeps it
// out of the tiny allocator, whose shared blocks can delay finalizers.
type runRetentionProbe struct{ pad [1 << 16]byte }

func runWithRetentionProbe(t *testing.T, blob string) <-chan struct{} {
	t.Helper()
	collected := make(chan struct{})
	probe := &runRetentionProbe{}
	probe.pad[0] = 1
	runtime.SetFinalizer(probe, func(*runRetentionProbe) { close(collected) })
	r := Run(context.Background(), RunOptions{
		Code:      `const b = ws.blob('payload'); const big = 'y'.repeat(65536); const v = ws.tick({n: b.length}); return {n: v.n, big: big.length};`,
		ToolPaths: []string{"tick"},
		Blobs:     map[string]string{"payload": blob},
		StaticCheck: func(ToolCallSite) []Diagnostic {
			if probe.pad[0] != 1 {
				return []Diagnostic{{Message: "probe corrupted"}}
			}
			return nil
		},
		Invoke: func(_ context.Context, req CallRequest) CallResult {
			return CallResult{Value: map[string]any{"n": req.Args["n"], "probe": int(probe.pad[0])}}
		},
	})
	if r.Err != nil || !r.HasValue {
		t.Fatalf("Run: err=%v hasValue=%v", r.Err, r.HasValue)
	}
	return collected
}

// TestRunReleasesPerCallStateAfterCompletion is the (7872) non-retention
// invariant for ws/do: once Run returns, nothing retains the call's VM,
// host bridge, compiled program, blobs, or callbacks, and its watchdog and
// sampler goroutines are gone. Heap deltas are logged as diagnostics only.
func TestRunReleasesPerCallStateAfterCompletion(t *testing.T) {
	baseline := runtime.NumGoroutine()
	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	blob := strings.Repeat("x", 200_000)
	const calls = 8
	probes := make([]<-chan struct{}, calls)
	for i := range probes {
		probes[i] = runWithRetentionProbe(t, blob)
	}
	wstestutil.Wait(t, "completed Run calls release per-call state", func() (bool, string) {
		runtime.GC()
		pending := 0
		for _, collected := range probes {
			select {
			case <-collected:
			default:
				pending++
			}
		}
		return pending == 0, fmt.Sprintf("%d/%d per-call probes still reachable", pending, calls)
	})
	wstestutil.Wait(t, "Run goroutines return to baseline", func() (bool, string) {
		n := runtime.NumGoroutine()
		return n <= baseline, fmt.Sprintf("goroutines=%d baseline=%d", n, baseline)
	})

	var after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("diagnostic: HeapAlloc before=%d after=%d delta=%d over %d calls (blob %d bytes, 64 KiB script string each)",
		before.HeapAlloc, after.HeapAlloc, int64(after.HeapAlloc)-int64(before.HeapAlloc), calls, len(blob))
}
