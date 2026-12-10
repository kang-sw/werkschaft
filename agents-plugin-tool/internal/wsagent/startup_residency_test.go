package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Measure only pre-publication restore. In particular, the separate closed-row
// hydration after serving must not hide the cost of restoring inactive records.
func TestStartupResidencyScalesWithBoundPaths(t *testing.T) {
	warm := NewRunner(Options{Dir: t.TempDir()})
	warm.StartForPublication(nil, make(chan struct{}))
	warm.Close()
	var small int64
	for _, n := range []int{5, 60} {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			dir := t.TempDir()
			store, _ := openCutoverTestMeta(t, dir)
			now := time.Now().UTC()
			roots := make([]string, 2)
			for i := range roots {
				roots[i] = filepath.Join(dir, fmt.Sprintf("checkout%d", i))
				if err := os.MkdirAll(filepath.Join(roots[i], ".git"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			// Startup walks canonical paths; TMPDIR may contain symlinked ancestors.
			for i := range roots {
				resolved, err := filepath.EvalSymlinks(roots[i])
				if err != nil {
					t.Fatal(err)
				}
				roots[i] = resolved
			}
			// A release preceding the records is evidence to read, not a dead binding.
			if err := wsgit.RecordWorktreeRelease(roots[1], now.Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}
			add := func(rec Record) {
				t.Helper()
				rec.CreatedAt = now.Format(time.RFC3339)
				rec.CreatedUnixNano = now.UnixNano()
				rec.WSKey = rec.ReplyID
				raw, err := json.Marshal(rec)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.PutRecord(context.Background(), rec.ReplyID, "", raw); err != nil {
					t.Fatal(err)
				}
				if err := writeRecord(wsdashboard.SessionDir(dir, rec.ReplyID), rec); err != nil {
					t.Fatal(err)
				}
			}
			add(Record{ReplyID: "activelead", Backend: "fixture", Lead: true, Root: roots[0]})
			parent := &ParentRef{Kind: ParentConversation, ReplyID: "activelead"}
			add(Record{ReplyID: "activechild", Backend: "fixture", Parent: parent, Root: roots[1], TurnOpen: true})
			for i := 0; i < n; i++ {
				root := roots[i%len(roots)]
				add(Record{ReplyID: fmt.Sprintf("parked%03d", i), Backend: "fixture", Parent: parent, Root: root})
				add(Record{ReplyID: fmt.Sprintf("closed%03d", i), Backend: "fixture", Parent: parent, Root: root, ClosedAt: now.Format(time.RFC3339)})
				add(Record{ReplyID: fmt.Sprintf("retired%03d", i), Backend: BackendPi, Lead: true, Root: root, ClosedAt: now.Format(time.RFC3339)})
			}
			snap, err := store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var log lockedBuffer
			r := NewRunner(Options{Dir: dir, Log: &log, ParkIdleChildren: true, Now: func() time.Time { return now }, heartbeat: time.Hour})
			t.Cleanup(r.Close)
			r.SetMeta(store, snap)
			r.readKeepAwake() // Prime config equally before measuring either fixture size.
			phase := wsstate.BeginStartupPhase()
			before := wsstate.FileIOCounters()["file_io_total"]
			r.StartForPublication(nil, make(chan struct{}))
			phase = phase.Finish()
			delta := wsstate.FileIOCounters()["file_io_total"] - before
			// The records phase owns the classification counts; copy its logged values
			// into the measurement so Iterations and SiteDeltas are reported together.
			for _, line := range strings.Split(log.String(), "\n") {
				if !strings.Contains(line, "phase=startWithServing_records") {
					continue
				}
				for _, field := range strings.Fields(line) {
					if key, value, ok := strings.Cut(field, "="); ok && strings.HasPrefix(key, "iter_") {
						count, err := strconv.ParseInt(value, 10, 64)
						if err != nil {
							t.Fatal(err)
						}
						phase.Count(strings.TrimPrefix(key, "iter_"), count)
					}
				}
			}
			t.Logf("startup N=%d file_io_total=%d sites=%v iterations=%v", n, delta, phase.SiteDeltas(), phase.Iterations())
			if got := startupSiteOps(phase, "wsagent/agent_spawn.go", "eval_symlinks"); got != 2 {
				t.Errorf("canonical resolutions=%d want 2", got)
			}
			for _, op := range []string{"stat", "read_file"} {
				if got := startupSiteOps(phase, "wsgit/worktree_released.go", op); got != 2 {
					t.Errorf("checkout %s=%d want 2", op, got)
				}
			}
			var ancestors int64
			for _, root := range roots {
				for path := root; ; path = filepath.Dir(path) {
					ancestors++
					if filepath.Dir(path) == path {
						break
					}
				}
			}
			if got := startupSiteOps(phase, "wsgit/worktree_released.go", "lstat"); got != ancestors+2 {
				t.Errorf("ancestor/registration checks=%d want %d", got, ancestors+2)
			}

			for key, want := range map[string]int64{"decoded": int64(3*n + 2), "retired_skipped": int64(n), "closed": int64(n), "parked": int64(n), "resident": 2, "binding_paths": 2} {
				if got := phase.Iterations()[key]; got != want {
					t.Errorf("iterations[%s]=%d want %d; log=%s", key, got, want, log.String())
				}
			}
			if n == 5 {
				small = delta
			} else if delta > small+2 {
				t.Errorf("startup scaled with inactive records: small=%d large=%d", small, delta)
			}
			r.mu.Lock()
			residents, parked := len(r.convs), len(r.parked)
			for id := range r.convs {
				if id != "activelead" && id != "activechild" {
					t.Errorf("inactive record %s became resident", id)
				}
			}
			r.mu.Unlock()
			if residents != 2 || parked != n {
				t.Errorf("resident=%d parked=%d want 2/%d", residents, parked, n)
			}
		})
	}
}

func startupSiteOps(phase wsstate.StartupPhase, source, operation string) int64 {
	var n int64
	for site, count := range phase.SiteDeltas() {
		if strings.Contains(site, source) && strings.HasSuffix(site, ":"+operation) {
			n += count
		}
	}
	return n
}

func TestStartupBindingScanKeepsPerRecordReleaseAndRuntimeRecheck(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Closure paths use the canonical checkout, including symlinked TMPDIR ancestors.
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	root = resolved
	now := time.Now().UTC()
	if err := wsgit.RecordWorktreeRelease(root, now); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: t.TempDir()})
	phase := wsstate.BeginStartupPhase()
	scan := newStartupBindingScan(r, phase)
	rec := Record{ReplyID: "child", Root: root, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "lead"}, CreatedAt: now.Add(-time.Hour).Format(time.RFC3339), CreatedUnixNano: now.Add(-time.Hour).UnixNano()}
	old := scan.resolveAgentBinding(rec)
	if old.released != root || scan.deadBindingRefusal(rec, old.ended()) == nil {
		t.Fatal("old binding was not refused")
	}
	rec.CreatedAt = now.Add(time.Hour).Format(time.RFC3339)
	rec.CreatedUnixNano = now.Add(time.Hour).UnixNano()
	current := scan.resolveAgentBinding(rec)
	if current.ended() != "" {
		t.Fatal("cached evidence incorrectly reused an old record's comparison")
	}
	stable := wsstate.BeginStartupPhase()
	for range 100 {
		scan.resolveAgentBinding(rec)
		scan.deadBindingRefusal(rec, old.ended())
	}
	if sites := stable.SiteDeltas(); len(sites) != 0 {
		t.Fatalf("repeated binding path I/O: %v", sites)
	}
	if got := phase.Iterations()["binding_paths"]; got != 1 {
		t.Fatalf("binding_paths=%d want 1", got)
	}
	if err := wsgit.RecordWorktreeRelease(root, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := scan.resolveAgentBinding(rec).ended(); got != "" {
		t.Fatal("scan evidence unexpectedly changed")
	}
	if got := r.resolveAgentBinding(rec).released; got != root {
		t.Fatal("runtime cold check missed the new release")
	}
}

func TestStartupBindingScanMemoizesMissingPathEvidence(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "removed-checkout")
	r := NewRunner(Options{Dir: t.TempDir()})
	scan := newStartupBindingScan(r, wsstate.BeginStartupPhase())
	rec := Record{Root: root, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "lead"}}
	binding := scan.resolveAgentBinding(rec)
	refusal := scan.deadBindingRefusal(rec, binding.ended())
	if binding.gone != root || refusal == nil || !strings.Contains(refusal.reason, "no longer exists") {
		t.Fatalf("binding=%+v refusal=%v", binding, refusal)
	}
	phase := wsstate.BeginStartupPhase()
	for range 100 {
		b := scan.resolveAgentBinding(rec)
		if got := scan.deadBindingRefusal(rec, b.ended()); got != refusal {
			t.Fatal("refusal not reused")
		}
	}
	if sites := phase.SiteDeltas(); len(sites) != 0 {
		t.Fatalf("missing path evidence repeated I/O: %v", sites)
	}
}

func TestStartupClosesDeadBoundParkableChildDurably(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), t.TempDir()
	store, _ := openCutoverTestMeta(t, dir)
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Closure paths use the canonical checkout, including symlinked TMPDIR ancestors.
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	root = resolved
	now := time.Now().UTC()
	if err := wsgit.RecordWorktreeRelease(root, now); err != nil {
		t.Fatal(err)
	}
	child := Record{ReplyID: "deadchild", Backend: "fixture", Root: root, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "lead"}, CreatedAt: now.Add(-time.Hour).Format(time.RFC3339), CreatedUnixNano: now.Add(-time.Hour).UnixNano()}
	for _, rec := range []Record{{ReplyID: "lead", Backend: "fixture", Lead: true, Root: root}, child} {
		rec.WSKey = rec.ReplyID
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutRecord(context.Background(), rec.ReplyID, "", raw); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: dir, ParkIdleChildren: true, heartbeat: time.Hour})
	t.Cleanup(r.Close)
	r.SetMeta(store, snap)
	if !r.recordParkable(child) {
		t.Fatal("fixture is not a parked candidate")
	}
	r.StartForPublication(nil, make(chan struct{}))
	if r.OwnsLive(child.ReplyID) || r.OwnsParked(child.ReplyID) || r.residentConv(child.ReplyID) {
		t.Fatal("dead-bound parked candidate remains open")
	}
	ar, ok, err := store.Record(context.Background(), child.ReplyID)
	if err != nil || !ok {
		t.Fatalf("record=%v,%v", ok, err)
	}
	closed, err := decodeRecord("sqlite", child.ReplyID, ar.JSON)
	if err != nil || closed.ClosedAt == "" || closed.DeadBindingClosure == nil || closed.DeadBindingClosure.Checkout != root || closed.DeadBindingClosure.Reason == "" {
		t.Fatalf("persisted closure=%+v err=%v", closed, err)
	}
}

func TestRetainedHolderLazyPathFallbackStaysOccupied(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "removed-checkout")
	holders := newFakeHolders(t)
	holder := holders.add(holderSession{Kind: holderKindPiWorker, ReplyID: "retained"})
	r := NewRunner(Options{Dir: t.TempDir(), Holders: holders})
	t.Cleanup(r.Close)
	phase := wsstate.BeginStartupPhase()
	r.rememberRetiredPiBinding(Record{ReplyID: "retained", Root: root, Cwd: filepath.Join(root, "missing"), HolderID: holder, Backend: BackendPi})
	if sites := phase.SiteDeltas(); len(sites) != 0 {
		t.Fatalf("retained holder eagerly resolved paths: %v", sites)
	}
	holders.Scan()
	r.markScanned()
	first, _ := r.boundRetiredPiHolders(root)
	if len(first) != 1 || first[0].child.Holder != holder {
		t.Fatalf("missing path dropped holder exclusion: %+v", first)
	}
	r.mu.Lock()
	binding := r.retiredPiBindings[holder]
	r.mu.Unlock()
	if binding.unresolved || binding.root != root || binding.cwd != filepath.Join(root, "missing") {
		t.Fatalf("fallback=%+v", binding)
	}
	phase = wsstate.BeginStartupPhase()
	for range 10 {
		matches, _ := r.boundRetiredPiHolders(root)
		if len(matches) != 1 {
			t.Fatal("cached fallback lost occupancy")
		}
	}
	if sites := phase.SiteDeltas(); len(sites) != 0 {
		t.Fatalf("holder paths re-resolved: %v", sites)
	}
	holders.exit(holder, 0)
	if matches, _ := r.boundRetiredPiHolders(root); len(matches) != 0 {
		t.Fatal("exited holder still occupies removed path")
	}
}

func TestParkedSlotRepairWaitsForExplicitConversationWake(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, func(o *Options) { o.ParkIdleChildren = true })
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	p.reply("done")
	eventually(t, "turn settled", func() bool { rec := h.record(id); return rec.LastTurn != nil && !rec.TurnOpen })
	h.asleep(id)
	eventually(t, "child parked", func() bool { return h.runner.isParked(id) && !h.runner.residentConv(id) })
	h.runner.Close()
	dir := wsdashboard.SessionDir(h.dir, id)
	rec, err := readRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Model an older daemon consuming a stamped pending account selection.
	// The cursor remains the same; only its provenance needs repair.
	rec.AccountSlotID = "completed-slot"
	rec.PendingAccountSlotID = ""
	rec.AccountSlotRev = 7
	rec.AccountSlotStamp = &AccountSlotStamp{Harness: rec.Backend, SlotID: "old-slot", Pending: "completed-slot"}
	if err := writeRecord(dir, rec); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(recordPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	h.start()
	after, err := os.ReadFile(recordPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("startup persisted an inactive slot repair")
	}
	if !h.runner.OwnsParked(id) || h.runner.residentConv(id) {
		t.Fatal("slot repair made parked child resident")
	}
	c := h.runner.conv(id)
	if c == nil {
		t.Fatal("explicit conversation action failed to wake parked child")
	}
	got := c.record()
	if got.AccountSlotID != "completed-slot" || got.PendingAccountSlotID != "" || got.validAccountSlotRev() != 7 || got.AccountSlotStamp.Pending != "" || got.AccountSlotStamp.SlotID != "completed-slot" {
		t.Fatalf("woken slot provenance=%+v", got)
	}
	persisted, err := readRecord(dir)
	if err != nil || persisted.AccountSlotStamp == nil || persisted.AccountSlotStamp.Pending != "" || persisted.AccountSlotStamp.SlotID != "completed-slot" {
		t.Fatalf("wake repair not durable: %+v, %v", persisted, err)
	}
}

func TestStartupInactiveRecordsInstallNoDirectoryWatches(t *testing.T) {
	t.Parallel()
	// Start primes the shared configuration directory watches independently of
	// conversation residency. Measure only watches added for this inventory.
	warm := NewRunner(Options{Dir: t.TempDir()})
	warm.StartForPublication(nil, make(chan struct{}))
	warm.Close()
	dir, root := t.TempDir(), t.TempDir()
	store, _ := openCutoverTestMeta(t, dir)
	for i := range 12 {
		for _, kind := range []string{"parked", "closed", "retired"} {
			id := fmt.Sprintf("%s%03d", kind, i)
			rec := Record{ReplyID: id, Root: root, WSKey: id, Backend: "fixture", Parent: &ParentRef{Kind: ParentLead, ReplyID: "external"}}
			if kind != "parked" {
				rec.ClosedAt = time.Now().UTC().Format(time.RFC3339)
			}
			if kind == "retired" {
				rec.Backend = BackendPi
			}
			raw, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.PutRecord(context.Background(), id, "", raw); err != nil {
				t.Fatal(err)
			}
		}
	}
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: dir, ParkIdleChildren: true, heartbeat: time.Hour})
	t.Cleanup(r.Close)
	r.SetMeta(store, snap)
	phase := wsstate.BeginStartupPhase()
	r.StartForPublication(nil, make(chan struct{}))
	phase = phase.Finish()
	r.mu.Lock()
	resident, parked, closed := len(r.convs), len(r.parked), len(r.closedIndex)
	r.mu.Unlock()
	if resident != 0 || parked != 12 || closed != 36 {
		t.Fatalf("resident/parked/metadata=%d/%d/%d want 0/12/36", resident, parked, closed)
	}
	for site, count := range phase.SiteDeltas() {
		if strings.Contains(site, "wsdirwatch/") || strings.Contains(site, "wslive/observed_sources.go") {
			t.Errorf("inactive startup touched %s %d times", site, count)
		}
	}
}
