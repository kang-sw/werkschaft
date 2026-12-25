package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// doRetentionProbe is a per-call sentinel reachable only through the meta
// map handed to handleDo. handleDo's Invoke closure captures meta (together
// with callState, images, blobs and the dispatch descriptor) and the ws/do
// VM's host bridge holds that closure, so the probe is collectable only once
// the per-call VM, host bridge, and Invoke callback graph no longer survive
// the call. It does not detect retention of state that never references
// meta (for example doCallState, a standalone blob string, or a code-keyed
// compiled-program cache). Its unexported payload marshals as {} wherever
// meta is re-encoded.
type doRetentionProbe struct{ pad [1 << 16]byte }

func runDoWithRetentionProbe(t *testing.T, s *Server, key string, caller sessionEntry, blob string) <-chan struct{} {
	t.Helper()
	collected := make(chan struct{})
	probe := &doRetentionProbe{}
	runtime.SetFinalizer(probe, func(*doRetentionProbe) { close(collected) })
	args := map[string]any{
		"code":        `const b = ws.blob('payload'); const res = ws.mailbox_recv(); return Array.isArray(res) && b.length;`,
		"session_key": key,
		"blobs":       map[string]any{"payload": blob},
	}
	meta := map[string]any{"retention_probe": probe}
	resp := s.handleDo(context.Background(), json.RawMessage("1"), args, meta, key, caller, true)
	if got := doValue(t, resp); got != float64(len(blob)) {
		t.Fatalf("ws/do value = %#v, want %d", got, len(blob))
	}
	return collected
}

// TestDoCompletedCallReleasesPerCallState is the (7872) non-retention
// invariant at the MCP boundary: a completed handleDo call (with a blob and
// a real inner tool dispatch) leaves no reachable per-call state and no
// extra goroutines behind.
func TestDoCompletedCallReleasesPerCallState(t *testing.T) {
	s, key := doTestServer(t)
	caller, ok := s.lookupSession(key)
	if !ok {
		t.Fatal("minted session not found")
	}
	blob := strings.Repeat("x", 200_000)
	// Warm lazily created daemon-wide state (mailbox store, caches) before
	// taking the goroutine baseline.
	warm := runDoWithRetentionProbe(t, s, key, caller, blob)
	baseline := runtime.NumGoroutine()

	const calls = 6
	probes := []<-chan struct{}{warm}
	for i := 0; i < calls; i++ {
		probes = append(probes, runDoWithRetentionProbe(t, s, key, caller, blob))
	}
	wstestutil.Wait(t, "completed ws/do calls release per-call state", func() (bool, string) {
		runtime.GC()
		pending := 0
		for _, collected := range probes {
			select {
			case <-collected:
			default:
				pending++
			}
		}
		return pending == 0, fmt.Sprintf("%d/%d per-call probes still reachable", pending, len(probes))
	})
	wstestutil.Wait(t, "ws/do goroutines return to baseline", func() (bool, string) {
		n := runtime.NumGoroutine()
		return n <= baseline, fmt.Sprintf("goroutines=%d baseline=%d", n, baseline)
	})
}
