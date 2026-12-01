//go:build timing

package wsholdergo

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	legacy "github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func footprint(t *testing.T, root string) (files, dirs int) {
	t.Helper()
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return 0, 0
	}
	for _, name := range namespaceFiles(t, root) {
		if strings.HasSuffix(name, "/") {
			dirs++
		} else {
			files++
		}
	}
	return
}

// This is fixture evidence, not a production consumer before/after benchmark.
// Both paths request the same TestHolderChild image, modes, payload and 64
// overlapping emit children. Build time and measurement census I/O are excluded;
// image startup and event/status wait overhead are included. No thresholds.
func TestHolderFixtureTimingEvidence(t *testing.T) {
	python := pythonFixture(t)
	identity := holderBinary(t) // build once, outside measurement
	t.Logf("supporting host=%s/%s race=%v; child fixture=current test image; no AV tracer; latency samples=1/action, burst=64; no speedup claim", runtime.GOOS, runtime.GOARCH, holderIntegrationRace)
	t.Run("direct_go_client", func(t *testing.T) {
		root := t.TempDir()
		t.Cleanup(func() { cleanupCore(t, root) })
		counts := new(operationCounts)
		var m *Manager
		var c *Client
		record := func(name string, fn func()) {
			t.Helper()
			before := counts.snapshot()
			f0, d0 := footprint(t, root)
			started := time.Now()
			fn()
			elapsed := time.Since(started)
			f1, d1 := footprint(t, root)
			t.Logf("action=%s elapsed=%s wrapper_delta=%v footprint_files=%d->%d dirs=%d->%d", name, elapsed, operationDelta(before, counts.snapshot()), f0, f1, d0, d1)
		}
		record("cold_hash_ensure_and_service_start", func() {
			captured, err := HashExecutable(identity.Path, counts.observe)
			if err != nil {
				t.Fatal(err)
			}
			m = fixtureManager(t, root, captured, counts)
			c = fixtureEnsure(t, m)
		})
		record("warm_connected_ensure", func() {
			if fixtureEnsure(t, m) != c {
				t.Fatal("cached client changed")
			}
		})
		ids := coreWorkload(t, c, record)
		record("disconnect", func() { c.Close() })
		record("reconnect_cached_redial", func() { c = fixtureEnsure(t, m) })
		record("output_status_after_reconnect", func() {
			for _, id := range ids {
				waitCoreExit(t, c, id)
			}
		})
		record("shutdown_cleanup_and_owner_release", func() {
			e := c.Endpoint()
			fixtureShutdown(t, c)
			waitCoreOwner(t, root, (ExecutableIdentity{Hash: e.BinaryHash}).Generation())
		})
		t.Log("process evidence: 1 actual service launch observed at cold Ensure; 66 distinct requested child PIDs returned by native Spawn (1 echo + 1 signal target + 64 emit), no child helper launch sites in native starter. Files remain 3/generation during work, 2 retained locks after cleanup. Launcher observer cannot observe service hash/publication/cleanup; separate default acceptance fixture asserts those scoped counts.")
	})
	t.Run("python_per_child", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, legacy.DirName)
		t.Cleanup(func() { cleanupLegacy(t, dir, python) })
		sink := new(legacyEvents)
		m := legacyManager(t, dir, python, sink)
		record := func(name string, fn func()) {
			t.Helper()
			f0, d0 := footprint(t, root)
			holders0 := len(m.List().Holders)
			started := time.Now()
			fn()
			elapsed := time.Since(started)
			f1, d1 := footprint(t, root)
			t.Logf("action=%s elapsed=%s observed_holder_registrations_delta=%d footprint_files=%d->%d dirs=%d->%d; legacy_file_operations=untraced", name, elapsed, len(m.List().Holders)-holders0, f0, f1, d0, d1)
		}
		var id string
		var c *legacy.Client
		record("cold_script_stage_and_holder_start", func() { id, c = legacyLaunch(t, m) })
		record("warm_spawn", func() { legacySpawn(t, c, "echo") })
		record("stdin_output_status", func() {
			if err := c.Input([]byte("fixture-input\n"), true); err != nil {
				t.Fatal(err)
			}
			waitLegacyExit(t, c)
			wstestutil.Wait(t, "legacy measured echo output", func() (bool, string) {
				b := sink.output(id)
				return bytes.Equal(b, []byte("fixture-input\n")), fmt.Sprintf("%q", b)
			})
		})
		record("replay", func() {
			wstestutil.Wait(t, "first legacy terminal record before replay", func() (bool, string) {
				n := sink.exitCount(id)
				return n == 1, fmt.Sprint(n)
			})
			if _, _, err := c.Replay(1); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "legacy replay terminal record", func() (bool, string) {
				n := sink.exitCount(id)
				return n == 2, fmt.Sprint(n)
			})
		})
		var target *legacy.Client
		record("spawn_signal_target", func() {
			_, target = legacyLaunch(t, m)
			legacySpawn(t, target, "wait")
		})
		record("signal_child_exit", func() {
			if err := target.Signal("KILL"); err != nil {
				t.Fatal(err)
			}
			waitLegacyExit(t, target)
		})
		record("exec_burst_64", func() {
			type pair struct {
				id string
				c  *legacy.Client
			}
			children := make([]pair, 64)
			pids := map[int]bool{}
			for i := range children {
				h, client := legacyLaunch(t, m)
				s := legacySpawn(t, client, "emit")
				if s.PID <= 0 || pids[s.PID] {
					t.Fatalf("legacy child PID=%d duplicated", s.PID)
				}
				pids[s.PID] = true
				children[i] = pair{h, client}
			}
			for _, child := range children {
				waitLegacyExit(t, child.c)
				wstestutil.Wait(t, "legacy emit output delivered", func() (bool, string) {
					b := sink.output(child.id)
					return bytes.Equal(b, []byte{0, 0xff, '\n'}), fmt.Sprintf("%q", b)
				})
			}
			if n := len(m.List().Holders); n != 66 {
				t.Fatalf("holder registrations=%d", n)
			}
		})
		record("disconnect", func() {
			clients := []*legacy.Client{}
			for _, v := range m.List().Holders {
				clients = append(clients, m.Client(v.ID))
			}
			m.Close()
			for _, client := range clients {
				if client != nil {
					wstestutil.WaitSignal(t, "legacy measured disconnect", client.Done())
				}
			}
		})
		record("reconnect_scan_attach_all", func() {
			m = legacyManager(t, dir, python, new(legacyEvents))
			m.Scan()
			if n := len(m.List().Holders); n != 66 {
				t.Fatalf("recovered holders=%d", n)
			}
		})
		record("output_status_after_reconnect", func() {
			for _, holder := range m.List().Holders {
				client := m.Client(holder.ID)
				if client == nil {
					t.Fatal("legacy endpoint missing")
				}
				waitLegacyExit(t, client)
			}
		})
		record("stop_all_cleanup", func() {
			r := m.StopAll()
			if len(r.Remaining) != 0 {
				t.Fatalf("remaining=%+v", r.Remaining)
			}
		})
		t.Log("process evidence: 66 Python holder registrations/listener endpoints plus 66 requested child launches via unchanged legacy API; baseline helpers persist after child exits until StopAll. No legacy syscall observer was added. Source-supported lower bounds per holder: manager_launch.go launch creates child directory and calls StageScript (holder.go mkdir/read reuse check); holder.py write_descriptor does temp open/write/close/replace at least once; log opens/exit publication/descriptor checks add untraced operations. Namespace counts are observed footprints, not file-operation counts.")
	})
	t.Run("go_idle_cleanup_after_injected_deadline", func(t *testing.T) {
		root := t.TempDir()
		counts := new(operationCounts)
		clock := newClock()
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		captured, err := HashExecutable(exe, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, ended := observedCore(t, root, captured, counts, clock, Hooks{})
		// Publication precedes Serve arming its initial idle timer. Establish
		// that event before advancing; readiness alone is not a timer fence.
		wstestutil.Wait(t, "initial idle timer armed", func() (bool, string) {
			n := clock.count()
			return n == 1, fmt.Sprint(n)
		})
		before := counts.snapshot()
		started := time.Now()
		clock.Advance(DefaultIdleGrace)
		wstestutil.WaitSignal(t, "measured idle cleanup joined", ended)
		t.Logf("action=idle_retirement_after_injected_deadline elapsed=%s service_wrapper_delta=%v (clock wait is simulated; no wall-clock grace measured)", time.Since(started), operationDelta(before, counts.snapshot()))
	})
	t.Log("omitted: native Windows w5090 offline, heavy-AV and OS syscall traces unavailable; native Linux is parent-owned. Legacy real 24h idle expiry cannot be shortened through unchanged exported APIs, so cleanup comparison uses explicit StopAll/Shutdown and Go separately measures retirement after a fake deadline. C/D own production-consumer before/after; no end-user or AV performance gain is established.")
}
