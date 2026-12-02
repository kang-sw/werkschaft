//go:build timing

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type holderVFSReport struct {
	Label                        string
	Events                       map[string]int
	Initial map[string]int
 Peak map[string]int
 FinalObserved map[string]int `json:"final_observed"`
}
type holderVFSTrace struct {
	t        *testing.T
	cmd      *exec.Cmd
	in       io.WriteCloser
	out      *json.Decoder
	previous map[string]int
}

func startHolderVFSTrace(t *testing.T, root string) *holderVFSTrace {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 3*time.Minute))
	cmd := exec.CommandContext(ctx, "python3", "../../scripts/measure-holder-vfs.py", root)
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); cancel(); _ = cmd.Wait() })
	dec := json.NewDecoder(output)
	var ready struct{ Ready bool }
	if err = dec.Decode(&ready); err != nil || !ready.Ready {
		t.Fatalf("inotify readiness: %+v %v", ready, err)
	}
	return &holderVFSTrace{t: t, cmd: cmd, in: input, out: dec, previous: map[string]int{}}
}
func (v *holderVFSTrace) report(label string) {
	v.t.Helper()
	if err := json.NewEncoder(v.in).Encode(map[string]string{"label": label}); err != nil {
		v.t.Fatal(err)
	}
	var r holderVFSReport
	if err := v.out.Decode(&r); err != nil {
		v.t.Fatal(err)
	}
	delta := map[string]int{}
	for k, n := range r.Events {
		delta[k] = n - v.previous[k]
	}
	v.previous = r.Events
	raw, _ := json.Marshal(map[string]any{"action": label, "events": delta, "initial": r.Initial, "peak": r.Peak, "final_observed": r.FinalObserved})
	v.t.Log(string(raw))
}
func TestTimingProductionHolderConsumers(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux inotify measurement")
	}
	identity := cutoverIdentity(t, "")
	for _, mode := range []string{"legacy-before", "production-Hub-after"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			selected := identity
			if mode == "legacy-before" {
				selected = core.ExecutableIdentity{}
			}
			var mu sync.Mutex
			operations := map[string]int{}
			observe := func(op core.FileOperation) { mu.Lock(); operations[op.Category+"/"+op.Operation]++; mu.Unlock() }
			f := newCutoverFixture(t, dir, selected, observe)
			trace := startHolderVFSTrace(t, dir)
			trace.report("ready")
			holderIDs := map[string]bool{}
			samples := make([]float64, 0, 64)
			started := time.Now()
			for i := 0; i < 64; i++ {
				start := time.Now()
				v := f.launch("printf 'out\\n'; printf 'err\\n' >&2; exit 0", false, false)
				f.ended(v.ID, 0)
				holderIDs[v.HolderID] = true
				if err := f.host.Stop(v.HolderID); err != nil {
					t.Fatal(err)
				}
				samples = append(samples, float64(time.Since(start).Microseconds())/1000)
			}
			elapsed := time.Since(started)
			sort.Float64s(samples)
			trace.report(mode + "/64-sync-spawn-output-exit-ack")
			mu.Lock()
			coldOps := operations
			operations = map[string]int{}
			mu.Unlock()
			// The same connected production adapter is measured independently after
			// its one generation start; no explicit Discover or filesystem probes.
			for _, kind := range []string{"lead", "agent-worker"} {
				start := time.Now()
				id, _ := f.pipe(kind)
				t.Logf("%s %s spawn_ms=%.3f", mode, kind, float64(time.Since(start).Microseconds())/1000)
				trace.report(mode + "/" + kind + "/spawn")
				start = time.Now()
				if err := f.host.Input(id, []byte("measured\n"), false); err != nil {
					t.Fatal(err)
				}
				f.waitOutput(id, "measured\n")
				t.Logf("%s %s output_ms=%.3f", mode, kind, float64(time.Since(start).Microseconds())/1000)
				trace.report(mode + "/" + kind + "/output")
				start = time.Now()
				if err := f.host.Stop(id); err != nil {
					t.Fatal(err)
				}
				t.Logf("%s %s exit_ack_ms=%.3f", mode, kind, float64(time.Since(start).Microseconds())/1000)
				trace.report(mode + "/" + kind + "/exit-ack")
			}
			mu.Lock()
			warmOps := operations
			mu.Unlock()
			start := time.Now()
			f.close(false)
			g := newCutoverFixture(t, dir, selected, nil)
			t.Logf("%s restart_ms=%.3f", mode, float64(time.Since(start).Microseconds())/1000)
			trace.report(mode + "/restart")
			trace.report("stop")
			holders := len(holderIDs)
			if selected.Path != "" {
				holders = len(cutoverRecords(t, dir))
			}
			t.Logf("%s children=64 holder_processes=%d burst_ms=%.3f mean_ms=%.3f p95_ms=%.3f cold_launcher_operations=%v warm_lead_worker_launcher_operations=%v", mode, holders, float64(elapsed.Microseconds())/1000, float64(elapsed.Microseconds())/64000, samples[60], coldOps, warmOps)
			if selected.Path != "" && holders != 1 {
				t.Fatalf("Core generations=%d", holders)
			}
			if selected.Path != "" {
				for key, n := range warmOps {
					if n > 0 {
						t.Errorf("warm launcher operation %s=%d", key, n)
					}
				}
			}
			g.close(true)
		})
	}
	t.Log("inotify counts observed kernel VFS events in holders/, holders-go/, exec-exits/ only; excludes SQLite, stat, negative lookups and image loading; events may coalesce and new watches have an installation race. Linux supporting evidence, no Windows/AV speedup claim.")
}
