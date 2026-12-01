//go:build timing

package wsdashboard

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestComposerExecPerfProbe prints the composer actions' latencies for the
// release record (timing build tag): the complete actions (session page, the
// page-load list read, acknowledgement, card read, a short and an oversize
// finalization, the settle latency of a converted run and a retention sweep)
// on the machine it runs on, with the file operations each makes counted by
// TestComposerInteractivePathsTouchNoFiles. It is no substitute for the
// Windows file-touch baseline the performance manual asks for.
func TestComposerExecPerfProbe(t *testing.T) {
	f := startComposerFixture(t)
	zero := 0
	f.svc.mu.Lock()
	f.svc.launch = func(req ComposerLaunch) (ComposerJob, error) {
		switch {
		case strings.HasPrefix(req.Line, "big"):
			out := []byte(strings.Repeat("x", 1<<20))
			return ComposerJob{ExecID: "exec_big", Gen: 4, State: "exited", ExitCode: &zero, Command: req.Line, Written: int64(len(out)), Output: out}, nil
		case strings.HasPrefix(req.Line, "async"):
			return ComposerJob{ExecID: "exec_" + strings.ReplaceAll(strings.TrimSpace(req.Line), " ", "_"), Gen: 4, State: "running", Async: true}, nil
		}
		return ComposerJob{ExecID: "exec_s", Gen: 4, State: "exited", ExitCode: &zero, Command: req.Line, Written: 3, Output: []byte("hi\n")}, nil
	}
	f.svc.mu.Unlock()
	stat := func(name string, d []time.Duration) {
		sort.Slice(d, func(a, b int) bool { return d[a] < d[b] })
		t.Logf("%-40s n=%-3d p50=%-10s p95=%-10s max=%s", name, len(d), d[len(d)/2], d[len(d)*95/100], d[len(d)-1])
	}
	var pageUnbound, pageBound, lists, acks, reads, shortDone, bigDone, settle []time.Duration
	// The session page, composer unbound (the pre-change page's work) and bound.
	get := func(path string) time.Duration {
		start := time.Now()
		if res := composerGet(f.d, path); res.Code != 200 {
			t.Fatalf("%s = %d", path, res.Code)
		}
		return time.Since(start)
	}
	f.d.SetComposerExec(nil)
	get("/s/livesession")
	for i := 0; i < 60; i++ {
		pageUnbound = append(pageUnbound, get("/s/livesession"))
	}
	f.d.SetComposerExec(f.svc)
	get("/s/livesession")
	for i := 0; i < 60; i++ {
		pageBound = append(pageBound, get("/s/livesession"))
	}
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("perf-short-%04d", i)
		start := time.Now()
		if res := composerPost(f.d, id, "!echo hi"); res.Code != http.StatusAccepted {
			t.Fatal(res.Body)
		}
		acks = append(acks, time.Since(start))
		waitCard(t, f.d, id, "done")
		shortDone = append(shortDone, time.Since(start))
		reads = append(reads, get("/s/livesession/composer-exec/"+id))
		lists = append(lists, get("/s/livesession/composer-exec"))
	}
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("perf-big-%05d", i)
		start := time.Now()
		composerPost(f.d, id, "!big")
		waitCard(t, f.d, id, "done")
		bigDone = append(bigDone, time.Since(start))
	}
	// A converted run's end to its card done: the settle tick.
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("perf-async-%04d", i)
		execID := fmt.Sprintf("exec_async_%d", i)
		f.svc.mu.Lock()
		f.svc.jobs[execID] = ComposerJob{ExecID: execID, Gen: 4, State: "running", Async: true}
		f.svc.mu.Unlock()
		composerPost(f.d, id, fmt.Sprintf("!async %d", i))
		waitCard(t, f.d, id, "async")
		f.svc.mu.Lock()
		f.svc.jobs[execID] = ComposerJob{ExecID: execID, Gen: 4, State: "exited", ExitCode: &zero, Async: true, Written: 3, Output: []byte("hi\n")}
		f.svc.mu.Unlock()
		start := time.Now()
		waitCard(t, f.d, id, "done")
		settle = append(settle, time.Since(start))
	}
	var sweeps []time.Duration
	for i := 0; i < 10; i++ {
		start := time.Now()
		f.d.composerSweep()
		sweeps = append(sweeps, time.Since(start))
	}
	stat("session page, composer unbound", pageUnbound)
	stat("session page, composer bound", pageBound)
	stat("page-load list read (64 cards max)", lists)
	stat("composer-exec ack (short send)", acks)
	stat("short send: submit -> card done", shortDone)
	stat("card read", reads)
	stat("oversize 1 MiB: submit -> card done", bigDone)
	stat("converted run: end -> card done (settle)", settle)
	stat("retention sweep (directory listing)", sweeps)
	entries, _ := os.ReadDir(filepath.Join(f.dir, composerOutputDir))
	t.Logf("output files kept: %d", len(entries))
}
