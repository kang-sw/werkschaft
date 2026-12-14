package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type sweepDiscardBackend struct {
	ClaudeBackend
	calls atomic.Int64
	fail  atomic.Bool
}

func (b *sweepDiscardBackend) DiscardNativeSession(ctx context.Context, spec DiscardSpec) error {
	b.calls.Add(1)
	if b.fail.Load() {
		return errors.New("transient locked native file")
	}
	return b.ClaudeBackend.DiscardNativeSession(ctx, spec)
}

func newNativeSweepRunner(t *testing.T) (*Runner, *sweepDiscardBackend) {
	t.Helper()
	b := &sweepDiscardBackend{}
	r := NewRunner(Options{Dir: nativeDiscardTempDir(t), Now: func() time.Time { return time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC) },
		Backends: map[string]BackendRegistration{BackendClaude: {Backend: b}, BackendAgy: {Backend: AgyBackend{}}, BackendCodex: {Backend: CodexBackend{}}}})
	r.Start(nil)
	t.Cleanup(r.Close)
	return r, b
}
func nativeSweepRecord(r *Runner, id string, lead bool, age time.Duration) Record {
	return Record{ReplyID: strings.ReplaceAll(id, "-", ""), WSKey: "key-" + id, Root: r.opts.Dir, Cwd: r.opts.Dir, Backend: BackendClaude,
		Lead: lead, CreatedAt: r.opts.Now().Add(-72 * time.Hour).Format(time.RFC3339), ClosedAt: r.opts.Now().Add(-age).Format(time.RFC3339), SessionID: "native-" + id, OpenGen: 2}
}
func seedNativeSweepClosed(t *testing.T, r *Runner, rec Record) {
	t.Helper()
	if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.storeClosedLocked(rec, closedState(rec))
	r.mu.Unlock()
}
func sweepClaudeFile(r *Runner, id string) string {
	return filepath.Join(r.managedSlotsRoot(), BackendClaude, "slot-a", "projects", "project", id+".jsonl")
}

func TestSweepClosedNativeDiscardsGraceRetryAndRAMSkip(t *testing.T) {
	t.Parallel()
	r, b := newNativeSweepRunner(t)
	recent := nativeSweepRecord(r, "lead-recent", true, 23*time.Hour)
	old := nativeSweepRecord(r, "lead-old", true, 24*time.Hour)
	child := nativeSweepRecord(r, "child-retry", false, 0)
	for _, rec := range []Record{recent, old, child} {
		seedNativeSweepClosed(t, r, rec)
		writeDiscardFile(t, sweepClaudeFile(r, rec.SessionID))
	}
	b.fail.Store(true)
	if n := r.SweepClosedNativeDiscards(context.Background()); n != 0 || b.calls.Load() != 2 {
		t.Fatalf("failed pass n=%d calls=%d", n, b.calls.Load())
	}
	for _, rec := range []Record{old, child} {
		got, _ := r.loadClosedRecord(rec.ReplyID)
		if got.NativeDiscardedAt != "" {
			t.Fatal("failed delete stamped")
		}
	}
	b.fail.Store(false)
	if n := r.SweepClosedNativeDiscards(context.Background()); n != 2 {
		t.Fatalf("retry n=%d", n)
	}
	assertDiscardPresent(t, sweepClaudeFile(r, recent.SessionID))
	assertDiscardMissing(t, sweepClaudeFile(r, old.SessionID))
	assertDiscardMissing(t, sweepClaudeFile(r, child.SessionID))
	calls := b.calls.Load()
	// Remove both payloads and break their recovery sources: only the summary
	// marker can keep the repeat sweep from reloading or reacquiring file locks.
	r.mu.Lock()
	delete(r.closed, old.ReplyID)
	delete(r.closed, child.ReplyID)
	r.mu.Unlock()
	for _, rec := range []Record{old, child} {
		if err := os.Remove(recordPath(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID))); err != nil {
			t.Fatal(err)
		}
	}
	if n := r.SweepClosedNativeDiscards(context.Background()); n != 0 || b.calls.Load() != calls {
		t.Fatalf("repeat n=%d calls=%d", n, b.calls.Load())
	}
	got, _ := r.loadClosedRecord(recent.ReplyID)
	if got.NativeDiscardedAt != "" {
		t.Fatal("recent lead stamped")
	}
}

func TestSweepClosedNativeDiscardsFrozenRegistrationAndColdSQLite(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		for _, cold := range []bool{false, true} {
			t.Run(fmt.Sprintf("sqlite=%v/cold=%v", sqlite, cold), func(t *testing.T) {
				r, b := newNativeSweepRunner(t)
				rec := nativeSweepRecord(r, "frozen-lead", true, 48*time.Hour)
				seedNativeSweepClosed(t, r, rec)
				if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(rec, r.opts.Now())); err != nil {
					t.Fatal(err)
				}
				if sqlite {
					r.Close()
					store, snap := openCutoverTestMeta(t, r.opts.Dir)
					next := NewRunner(r.opts)
					next.SetMeta(store, snap)
					next.Start(nil)
					t.Cleanup(next.Close)
					r = next
				}
				r.mu.Lock()
				r.storeClosedLocked(rec, closedState(rec))
				if cold {
					delete(r.closed, rec.ReplyID)
				}
				r.mu.Unlock()
				path := filepath.Join(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), "registration.json")
				before, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				writeDiscardFile(t, sweepClaudeFile(r, rec.SessionID))
				if n := r.SweepClosedNativeDiscards(context.Background()); n != 1 {
					t.Fatalf("n=%d", n)
				}
				after, _ := os.ReadFile(path)
				afterInfo, _ := os.Stat(path)
				if !bytes.Equal(before, after) || !info.ModTime().Equal(afterInfo.ModTime()) {
					t.Fatal("registration rewritten")
				}
				got, ok := r.loadClosedRecord(rec.ReplyID)
				if !ok || !got.nativeDiscardedForClose() {
					t.Fatalf("stamp missing %+v", got)
				}
				if sqlite {
					row, ok, err := r.meta.Record(context.Background(), rec.ReplyID)
					if err != nil || !ok || !bytes.Contains(row.JSON, []byte("native_discarded_at")) {
						t.Fatalf("sqlite stamp %v %v %s", ok, err, row.JSON)
					}
				}
				if n := r.SweepClosedNativeDiscards(context.Background()); n != 0 || b.calls.Load() != 1 {
					t.Fatalf("repeat n=%d calls=%d", n, b.calls.Load())
				}
			})
		}
	}
}

func TestSweepClosedNativeDiscardsReopenRecovery(t *testing.T) {
	t.Parallel()
	for _, age := range []time.Duration{23 * time.Hour, 24 * time.Hour} {
		t.Run(age.String(), func(t *testing.T) {
			h := newLeadHarness(t)
			reg := h.opts.Backends[BackendClaude]
			b := &sweepDiscardBackend{ClaudeBackend: reg.Backend.(ClaudeBackend)}
			reg.Backend = b
			h.opts.Backends[BackendClaude] = reg
			h.start()
			id, holder := h.runLead("one")
			h.holders.out(holder, turnLines("native-old", "u1", "done")...)
			h.idle(id)
			if _, err := h.runner.CloseConversation(id); err != nil {
				t.Fatal(err)
			}
			rec, _ := h.runner.loadClosedRecord(id)
			rec.ClosedAt = h.opts.Now().Add(-age).Format(time.RFC3339)
			seedNativeSweepClosed(t, h.runner, rec)
			if err := wslive.AppendRing(filepath.Join(wsdashboard.SessionDir(h.dir, id), "ring"), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "retained native sweep evidence"}}); err != nil {
				t.Fatal(err)
			}
			h.runner.SweepClosedNativeDiscards(context.Background())
			if _, err := h.runner.Reopen(id); err != nil {
				t.Fatal(err)
			}
			c := h.runner.conv(id)
			c.do(func() {
				got := c.record()
				if age >= 24*time.Hour {
					if got.SessionID != "" || !strings.Contains(c.compactNote, "retained native sweep evidence") {
						t.Errorf("recovery missing %+v note=%s", got, c.compactNote)
					}
				} else if got.SessionID != "native-old" {
					t.Errorf("resume id=%q", got.SessionID)
				}
			})
			h.send(id, "two")
			eventually(t, "reopen holder", func() bool { return h.record(id).HolderID != "" })
			resume, _ := flagValue(h.holders.spawned(h.holder(id)).Argv, "--resume")
			if age >= 24*time.Hour && resume != "" || age < 24*time.Hour && resume != "native-old" {
				t.Fatalf("resume=%q age=%v", resume, age)
			}
			h.holders.out(h.holder(id), turnLines("native-new", "u2", "done")...)
			h.idle(id)
		})
	}
}

type gatedSweepDiscardBackend struct {
	ClaudeBackend
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (b *gatedSweepDiscardBackend) DiscardNativeSession(ctx context.Context, spec DiscardSpec) error {
	err := b.ClaudeBackend.DiscardNativeSession(ctx, spec)
	b.once.Do(func() { close(b.entered) })
	select {
	case <-b.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return err
}

func TestSweepClosedNativeDiscardsReopenRace(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	b := &gatedSweepDiscardBackend{
		ClaudeBackend: reg.Backend.(ClaudeBackend),
		entered:       make(chan struct{}),
		release:       make(chan struct{}),
	}
	reg.Backend = b
	h.opts.Backends[BackendClaude] = reg
	h.start()

	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("native-old", "u1", "done")...)
	h.idle(id)
	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
	rec, ok := h.runner.loadClosedRecord(id)
	if !ok {
		t.Fatal("missing closed record")
	}
	rec.ClosedAt = h.opts.Now().Add(-24 * time.Hour).Format(time.RFC3339)
	seedNativeSweepClosed(t, h.runner, rec)
	nativeFile := sweepClaudeFile(h.runner, rec.SessionID)
	writeDiscardFile(t, nativeFile)
	if err := wslive.AppendRing(filepath.Join(wsdashboard.SessionDir(h.dir, id), "ring"), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "retained race sweep evidence"}}); err != nil {
		t.Fatal(err)
	}

	releaseOnce := sync.OnceFunc(func() { close(b.release) })
	sweepDone := make(chan struct{})
	reopenDone := make(chan struct{})
	reopenStarted := false
	t.Cleanup(func() {
		releaseOnce()
		<-sweepDone
		if reopenStarted {
			<-reopenDone
		}
	})

	var sweepN int
	go func() {
		defer close(sweepDone)
		sweepN = h.runner.SweepClosedNativeDiscards(context.Background())
	}()
	wstestutil.WaitSignal(t, "sweep holds registration lock inside discard", b.entered)

	// Evict the resident cache entry so Reopen's pre-lock loadClosedRecord must
	// rehydrate the stale pre-sweep record back into r.closed, proving Reopen
	// captured the pre-lock record before blocking on LockRegistration.
	h.runner.mu.Lock()
	delete(h.runner.closed, id)
	h.runner.mu.Unlock()

	var reopenErr error
	reopenStarted = true
	go func() {
		defer close(reopenDone)
		_, reopenErr = h.runner.Reopen(id)
	}()
	eventually(t, "reopen loaded pre-lock closed record", func() bool {
		h.runner.mu.Lock()
		_, resident := h.runner.closed[id]
		h.runner.mu.Unlock()
		return resident
	})

	releaseOnce()
	wstestutil.WaitSignal(t, "sweep completes", sweepDone)
	wstestutil.WaitSignal(t, "reopen completes", reopenDone)

	if sweepN != 1 {
		t.Fatalf("sweepN = %d, want 1", sweepN)
	}
	if reopenErr != nil {
		t.Fatalf("Reopen: %v", reopenErr)
	}
	assertDiscardMissing(t, nativeFile)

	diskRec, err := readRecord(wsdashboard.SessionDir(h.dir, id))
	if err != nil {
		t.Fatalf("readRecord: %v", err)
	}
	if diskRec.NativeDiscardedAt == "" || diskRec.SessionID != "" {
		t.Fatalf("persisted reopened record lost discard stamp or kept deleted SessionID: %+v", diskRec)
	}
	c := h.runner.conv(id)
	c.do(func() {
		got := c.record()
		if got.NativeDiscardedAt == "" || got.SessionID != "" || !strings.Contains(c.compactNote, "retained race sweep evidence") {
			t.Errorf("reopened conv missing recovery after concurrent sweep: rec=%+v note=%q", got, c.compactNote)
		}
	})
	h.send(id, "two")
	eventually(t, "reopen holder", func() bool { return h.record(id).HolderID != "" })
	resume, _ := flagValue(h.holders.spawned(h.holder(id)).Argv, "--resume")
	if resume != "" {
		t.Fatalf("reopened process attempted --resume %q after concurrent sweep", resume)
	}
	h.holders.out(h.holder(id), turnLines("native-new", "u2", "done")...)
	h.idle(id)
	if got := h.record(id); got.SessionID != "native-new" || got.NativeDiscardedAt != "" {
		t.Fatalf("post-recovery record = %+v, want native-new with cleared marker", got)
	}
}

func TestSweepClosedNativeDiscardsSkipUnsupportedAndDraining(t *testing.T) {
	t.Parallel()
	r, _ := newNativeSweepRunner(t)
	for _, backend := range []string{BackendPi, BackendWerk} {
		rec := nativeSweepRecord(r, "unsupported-"+backend, true, 48*time.Hour)
		rec.Backend = backend
		r.loadClosed(rec)
	}
	rec := nativeSweepRecord(r, "draining-child", false, 0)
	seedNativeSweepClosed(t, r, rec)
	writeDiscardFile(t, sweepClaudeFile(r, rec.SessionID))
	r.mu.Lock()
	r.rememberDeadOccupancyLocked(deadBindingOccupancy{rec: rec})
	r.mu.Unlock()
	if n := r.SweepClosedNativeDiscards(context.Background()); n != 0 {
		t.Fatalf("n=%d", n)
	}
	assertDiscardPresent(t, sweepClaudeFile(r, rec.SessionID))
	for _, backend := range []string{BackendPi, BackendWerk} {
		assertDiscardMissing(t, wsdashboard.SessionDir(r.opts.Dir, "unsupported"+backend))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n := r.SweepClosedNativeDiscards(ctx); n != 0 {
		t.Fatal(n)
	}
}

func TestOrphanCensusFailsClosedAndWarns(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"not started", "startup pending", "meta closed", "durable closed", "meta decode", "durable decode", "sessions unreadable", "registration corrupt", "agent corrupt", "cold unresolved"} {
		t.Run(mode, func(t *testing.T) {
			r, _ := newNativeSweepRunner(t)
			logs := &logBuffer{}
			r.opts.Log = logs
			p := sweepClaudeFile(r, "orphan-old")
			writeDiscardFile(t, p)
			orphanAge(t, r.managedSlotsRoot(), r.opts.Now().Add(-48*time.Hour))
			want := ""
			switch mode {
			case "not started":
				r.started.Store(false)
				want = "runner startup not complete"
			case "startup pending":
				r.startupMu.Lock()
				r.startupLoaded = make(chan struct{})
				r.startupMu.Unlock()
				want = "runner startup not complete"
			case "meta closed", "durable closed", "meta decode", "durable decode":
				store, _ := openCutoverTestMeta(t, r.opts.Dir)
				if strings.HasPrefix(mode, "meta") {
					r.meta = store
				} else {
					r.durableRecords = store
				}
				if strings.HasSuffix(mode, "closed") {
					if err := store.Close(); err != nil {
						t.Fatal(err)
					}
					want = "closed"
				} else {
					if mode == "meta decode" {
						if err := store.PutRecord(context.Background(), "corruptid", "", []byte(`{"reply_id":"corruptid"}`)); err != nil {
							t.Fatal(err)
						}
					} else {
						if err := store.PutDurableAgentRecord(context.Background(), wsmeta.DurableAgentRecord{ReplyID: "corruptid", Backend: BackendWerk, JSON: []byte(`{"reply_id":"corruptid"}`)}); err != nil {
							t.Fatal(err)
						}
					}
					want = "corruptid"
				}
			case "sessions unreadable":
				want = filepath.Join(r.opts.Dir, "sessions")
				if err := os.WriteFile(want, []byte("not a directory"), 0600); err != nil {
					t.Fatal(err)
				}
			case "registration corrupt", "agent corrupt":
				name := "registration.json"
				if mode == "agent corrupt" {
					name = "agent.json"
				}
				want = filepath.Join(r.opts.Dir, "sessions", "bad-session", name)
				writeDiscardFile(t, want, []byte("{"))
			case "cold unresolved":
				rec := nativeSweepRecord(r, "missingcold", true, time.Hour)
				r.loadClosed(rec)
				r.mu.Lock()
				delete(r.closed, rec.ReplyID)
				r.mu.Unlock()
				want = "missingcold"
			}
			if n := r.SweepOrphanNativeSessions(context.Background()); n != 0 {
				t.Fatalf("removed=%d", n)
			}
			assertDiscardPresent(t, p)
			if got := logs.String(); !strings.Contains(got, "orphan native session sweep skipped") || !strings.Contains(got, want) {
				t.Fatalf("warning=%q want=%q", got, want)
			}
		})
	}
}

func TestOrphanCensusAuthoritativelyEmpty(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprint(sqlite), func(t *testing.T) {
			r, _ := newNativeSweepRunner(t)
			if sqlite {
				store, _ := openCutoverTestMeta(t, r.opts.Dir)
				r.meta = store
			}
			old := sweepClaudeFile(r, "old")
			recent := sweepClaudeFile(r, "recent")
			writeDiscardFile(t, old)
			writeDiscardFile(t, recent)
			at := r.opts.Now().Add(-48 * time.Hour)
			if err := os.Chtimes(old, at, at); err != nil {
				t.Fatal(err)
			}
			if n := r.SweepOrphanNativeSessions(context.Background()); n != 1 {
				t.Fatalf("removed=%d", n)
			}
			assertDiscardMissing(t, old)
			assertDiscardPresent(t, recent)
		})
	}
}

func TestOrphanCensusProtectsAllSourcesAndHarnesses(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendAgy, BackendClaude, BackendCodex} {
		t.Run(backend, func(t *testing.T) {
			r, _ := newNativeSweepRunner(t)
			store, _ := openCutoverTestMeta(t, r.opts.Dir)
			r.meta = store
			r.durableRecords = store
			var paths []string
			artifact := func(id string) string {
				slot := filepath.Join(r.managedSlotsRoot(), backend, "slot-a")
				switch backend {
				case BackendAgy:
					return filepath.Join(slot, ".gemini", "antigravity-cli", "conversations", id+".db")
				case BackendCodex:
					return filepath.Join(slot, "sessions", "2026", "rollout-2026-12-03T12-00-00-"+id+".jsonl")
				default:
					return filepath.Join(slot, "projects", "project", id+".jsonl")
				}
			}
			for _, kind := range []string{"open", "parked", "handoff", "holder", "grace", "disk", "meta", "durable", "cold"} {
				rec := nativeSweepRecord(r, "protect-"+kind, true, time.Hour)
				rec.Backend = backend
				rec.SessionID = "native-" + kind
				switch kind {
				case "open":
					rec.ClosedAt = ""
					r.mu.Lock()
					r.convs[rec.ReplyID] = &conv{r: r, rec: rec}
					r.mu.Unlock()
				case "parked":
					rec.Lead = false
					rec.ClosedAt = ""
					r.loadClosed(rec)
					r.mu.Lock()
					if r.parked == nil {
						r.parked = map[string]bool{}
					}
					r.parked[rec.ReplyID] = true
					r.mu.Unlock()
				case "handoff":
					rec.ClosedAt = ""
					rec.HandedOffAt = r.opts.Now().Format(time.RFC3339)
					r.loadClosed(rec)
				case "holder":
					rec.HolderID = "holder"
					r.loadClosed(rec)
				case "grace":
					r.loadClosed(rec)
				case "disk":
					if err := writeRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
						t.Fatal(err)
					}
				case "meta", "cold":
					raw, _ := json.Marshal(rec)
					if err := store.PutRecord(context.Background(), rec.ReplyID, "", raw); err != nil {
						t.Fatal(err)
					}
					if kind == "cold" {
						r.loadClosed(rec)
						r.mu.Lock()
						delete(r.closed, rec.ReplyID)
						r.mu.Unlock()
					}
				case "durable":
					raw, _ := json.Marshal(rec)
					if err := store.PutDurableAgentRecord(context.Background(), wsmeta.DurableAgentRecord{ReplyID: rec.ReplyID, Backend: backend, JSON: raw}); err != nil {
						t.Fatal(err)
					}
				}
				p := artifact(rec.SessionID)
				writeDiscardFile(t, p)
				paths = append(paths, p)
			}
			// Test-only memory conversations have no loops; remove before Runner.Close.
			t.Cleanup(func() { r.mu.Lock(); r.convs = map[string]*conv{}; r.mu.Unlock() })
			discarded := nativeSweepRecord(r, "discarded-old", true, 48*time.Hour)
			discarded.Backend = backend
			discarded.NativeDiscardedAt = r.opts.Now().Format(time.RFC3339)
			r.loadClosed(discarded)
			victim := artifact(discarded.SessionID)
			writeDiscardFile(t, victim)
			orphanAge(t, r.managedSlotsRoot(), r.opts.Now().Add(-48*time.Hour))
			census, ok := r.buildProtectedNativeSessionCensus(context.Background())
			if !ok || len(census[backend]) != 9 {
				t.Fatalf("census=%v ok=%v", census, ok)
			}
			if n := r.SweepOrphanNativeSessions(context.Background()); n != 1 {
				t.Fatalf("removed=%d", n)
			}
			for _, p := range paths {
				assertDiscardPresent(t, p)
			}
			assertDiscardMissing(t, victim)
		})
	}
}

// Counter deltas assert attempted reads, including misses, without a wall-clock
// retry budget assertion. No runner work is scheduled during this census.
func TestOrphanCensusSkipsRecordMissRetries(t *testing.T) {
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprint(sqlite), func(t *testing.T) {
			r, _ := newNativeSweepRunner(t)
			rec := nativeSweepRecord(r, "protected", true, time.Hour)
			if sqlite {
				store, _ := openCutoverTestMeta(t, r.opts.Dir)
				r.meta = store
				raw, _ := json.Marshal(rec)
				if err := store.PutRecord(context.Background(), rec.ReplyID, "", raw); err != nil {
					t.Fatal(err)
				}
				if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(rec, r.opts.Now())); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := writeRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 8; i++ {
				dir := wsdashboard.SessionDir(r.opts.Dir, fmt.Sprintf("nonagent%d", i))
				writeDiscardFile(t, filepath.Join(dir, "registration.json"), []byte(`{"agent":false}`))
				// A corrupt non-agent sidecar must not be consulted.
				writeDiscardFile(t, filepath.Join(dir, "agent.json"), []byte("{"))
			}
			writeDiscardFile(t, filepath.Join(r.opts.Dir, "sessions", "legacy-missing", "observed", "placeholder"))
			before := wsstate.FileIOCounters()
			census, ok := r.buildProtectedNativeSessionCensus(context.Background())
			if !ok || !census[rec.Backend][rec.SessionID] {
				t.Fatalf("census=%v ok=%v", census, ok)
			}
			after := wsstate.FileIOCounters()
			for site, n := range after {
				if strings.Contains(site, "record_miss.go:") && n != before[site] {
					t.Fatalf("retry reader used: %s delta=%d", site, n-before[site])
				}
			}
		})
	}
}

func TestNativeDiscardCensusProtectsDiskOnlyHostedLead(t *testing.T) {
	t.Parallel()
	r, _ := newNativeSweepRunner(t)
	rec := nativeSweepRecord(r, "legacyhosted", true, time.Hour)
	rec.ClosedAt = ""
	reg := registration(rec, r.opts.Now())
	if reg.Agent || !reg.Hosted {
		t.Fatalf("expected real hosted lead registration: %+v", reg)
	}
	if err := wsdashboard.WriteRegistration(r.opts.Dir, reg); err != nil {
		t.Fatal(err)
	}
	if err := writeRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
		t.Fatal(err)
	}
	path := sweepClaudeFile(r, rec.SessionID)
	writeDiscardFile(t, path)
	orphanAge(t, r.managedSlotsRoot(), r.opts.Now().Add(-48*time.Hour))
	census, ok := r.buildProtectedNativeSessionCensus(context.Background())
	if !ok || !census[rec.Backend][rec.SessionID] {
		t.Fatalf("census=%v ok=%v", census, ok)
	}
	if n := r.SweepOrphanNativeSessions(context.Background()); n != 0 {
		t.Fatalf("removed live legacy lead: %d", n)
	}
	assertDiscardPresent(t, path)
}

func TestNativeDiscardCensusLegacyMissThenPublishFailsClosed(t *testing.T) {
	for _, lead := range []bool{false, true} {
		t.Run(fmt.Sprintf("lead=%v", lead), func(t *testing.T) {
			r, _ := newNativeSweepRunner(t)
			rec := nativeSweepRecord(r, "publishing", lead, time.Hour)
			rec.ClosedAt = ""
			if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(rec, r.opts.Now())); err != nil {
				t.Fatal(err)
			}
			path := sweepClaudeFile(r, rec.SessionID)
			writeDiscardFile(t, path)
			orphanAge(t, r.managedSlotsRoot(), r.opts.Now().Add(-48*time.Hour))
			// Deterministically expose the rename publication gap: registration exists,
			// but agent.json does not. No timing or retry budget assumption is needed.
			before := wsstate.FileIOCounters()
			if _, ok := r.buildProtectedNativeSessionCensus(context.Background()); ok {
				t.Fatal("ambiguous legacy miss accepted as complete census")
			}
			if n := r.SweepOrphanNativeSessions(context.Background()); n != 0 {
				t.Fatalf("removed during publication gap: %d", n)
			}
			assertDiscardPresent(t, path)
			after := wsstate.FileIOCounters()
			for site, n := range after {
				if strings.Contains(site, "record_miss.go:") && n != before[site] {
					t.Fatalf("retry reader used: %s delta=%d", site, n-before[site])
				}
			}
			// Complete publication, then the next census resolves and protects the same
			// legacy session rather than keeping the sweep permanently disabled.
			if err := writeRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
				t.Fatal(err)
			}
			census, ok := r.buildProtectedNativeSessionCensus(context.Background())
			if !ok || !census[rec.Backend][rec.SessionID] {
				t.Fatalf("published census=%v ok=%v", census, ok)
			}
			if n := r.SweepOrphanNativeSessions(context.Background()); n != 0 {
				t.Fatalf("removed published legacy session: %d", n)
			}
			assertDiscardPresent(t, path)
		})
	}
}

func TestNativeDiscardCensusKnownRecordsSkipMissingSidecars(t *testing.T) {
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprintf("sqlite=%v", sqlite), func(t *testing.T) {
			r, _ := newNativeSweepRunner(t)
			rec := nativeSweepRecord(r, "knownrecord", true, time.Hour)
			if sqlite {
				store, _ := openCutoverTestMeta(t, r.opts.Dir)
				r.meta = store
				raw, _ := json.Marshal(rec)
				if err := store.PutRecord(context.Background(), rec.ReplyID, "", raw); err != nil {
					t.Fatal(err)
				}
			} else {
				r.loadClosed(rec)
			}
			if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(rec, r.opts.Now())); err != nil {
				t.Fatal(err)
			}
			before := wsstate.FileIOCounters()
			census, ok := r.buildProtectedNativeSessionCensus(context.Background())
			if !ok || !census[rec.Backend][rec.SessionID] {
				t.Fatalf("census=%v ok=%v", census, ok)
			}
			after := wsstate.FileIOCounters()
			// Known identities short-circuit before registration.json and
			// agent.json: zero file reads, including failed attempts.
			if delta := after["file_io_read_file"] - before["file_io_read_file"]; delta != 0 {
				t.Fatalf("file reads=%d, want 0", delta)
			}
			for site, n := range after {
				if strings.Contains(site, "record_miss.go:") && n != before[site] {
					t.Fatalf("retry reader used: %s delta=%d", site, n-before[site])
				}
			}
		})
	}
}

func TestNativeDiscardCensusSQLiteNoSessionIDSkipsSidecars(t *testing.T) {
	r, _ := newNativeSweepRunner(t)
	store, _ := openCutoverTestMeta(t, r.opts.Dir)
	r.meta = store
	ctx := context.Background()

	agentRec := nativeSweepRecord(r, "sqlite-agent-nosid", false, time.Hour)
	agentRec.SessionID = ""
	agentRec.ClosedAt = ""
	agentReg := registration(agentRec, r.opts.Now())
	if !agentReg.Agent || agentReg.Hosted {
		t.Fatalf("expected agent registration: %+v", agentReg)
	}

	hostedRec := nativeSweepRecord(r, "sqlite-hosted-nosid", true, time.Hour)
	hostedRec.SessionID = ""
	hostedRec.ClosedAt = ""
	hostedReg := registration(hostedRec, r.opts.Now())
	if hostedReg.Agent || !hostedReg.Hosted {
		t.Fatalf("expected hosted registration: %+v", hostedReg)
	}

	coldRec := nativeSweepRecord(r, "sqlite-cold-nosid", true, time.Hour)
	coldRec.SessionID = ""
	coldReg := registration(coldRec, r.opts.Now())

	for _, rec := range []Record{agentRec, hostedRec, coldRec} {
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutRecord(ctx, rec.ReplyID, "", raw); err != nil {
			t.Fatal(err)
		}
	}
	for _, reg := range []wsdashboard.Registration{agentReg, hostedReg, coldReg} {
		if err := wsdashboard.WriteRegistration(r.opts.Dir, reg); err != nil {
			t.Fatal(err)
		}
	}
	r.loadClosed(coldRec)
	r.mu.Lock()
	delete(r.closed, coldRec.ReplyID)
	r.mu.Unlock()

	orphan := sweepClaudeFile(r, "orphan-nosid-victim")
	writeDiscardFile(t, orphan)
	orphanAge(t, r.managedSlotsRoot(), r.opts.Now().Add(-48*time.Hour))

	before := wsstate.FileIOCounters()
	census, ok := r.buildProtectedNativeSessionCensus(ctx)
	if !ok || len(census) != 0 {
		t.Fatalf("census=%v ok=%v, want ok with empty census", census, ok)
	}
	after := wsstate.FileIOCounters()
	if delta := after["file_io_read_file"] - before["file_io_read_file"]; delta != 0 {
		t.Fatalf("file reads=%d, want 0", delta)
	}
	for site, n := range after {
		if strings.Contains(site, "record_miss.go:") && n != before[site] {
			t.Fatalf("retry reader used: %s delta=%d", site, n-before[site])
		}
	}
	if n := r.SweepOrphanNativeSessions(ctx); n != 1 {
		t.Fatalf("removed=%d, want 1", n)
	}
	assertDiscardMissing(t, orphan)
}

func TestOrphanCensusProtectsSQLiteDeltaSources(t *testing.T) {
	t.Parallel()
	r, _ := newNativeSweepRunner(t)
	store, _ := openCutoverTestMeta(t, r.opts.Dir)
	r.meta = store
	ctx := context.Background()
	nowRFC3339 := r.opts.Now().Format(time.RFC3339)

	sessionRec := nativeSweepRecord(r, "delta-session", true, time.Hour)
	sessionRec.SessionID = ""
	sessionRec.ClosedAt = ""

	holderRec := nativeSweepRecord(r, "delta-holder", true, 48*time.Hour)
	holderRec.NativeDiscardedAt = nowRFC3339

	handoffRec := nativeSweepRecord(r, "delta-handoff", true, time.Hour)
	handoffRec.ClosedAt = ""
	handoffRec.NativeDiscardedAt = nowRFC3339

	discardedRec := nativeSweepRecord(r, "delta-discarded", true, 48*time.Hour)

	for _, rec := range []Record{sessionRec, holderRec, handoffRec, discardedRec} {
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutRecord(ctx, rec.ReplyID, "", raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(sessionRec, r.opts.Now())); err != nil {
		t.Fatal(err)
	}

	mustPatch := func(id string, patch map[string]json.RawMessage) {
		t.Helper()
		if err := store.PatchRecord(ctx, id, patch); err != nil {
			t.Fatalf("PatchRecord(%s): %v", id, err)
		}
	}
	mustJSON := func(v string) json.RawMessage {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	mustPatch(sessionRec.ReplyID, map[string]json.RawMessage{"backend_session_id": mustJSON("native-delta-assigned")})
	mustPatch(holderRec.ReplyID, map[string]json.RawMessage{"holder_id": mustJSON("holder-delta")})
	mustPatch(handoffRec.ReplyID, map[string]json.RawMessage{"handed_off_at": mustJSON(nowRFC3339)})
	mustPatch(discardedRec.ReplyID, map[string]json.RawMessage{"native_discarded_at": mustJSON(nowRFC3339)})

	protectedPaths := []string{
		sweepClaudeFile(r, "native-delta-assigned"),
		sweepClaudeFile(r, holderRec.SessionID),
		sweepClaudeFile(r, handoffRec.SessionID),
	}
	for _, p := range protectedPaths {
		writeDiscardFile(t, p)
	}
	victim := sweepClaudeFile(r, discardedRec.SessionID)
	writeDiscardFile(t, victim)
	orphanAge(t, r.managedSlotsRoot(), r.opts.Now().Add(-48*time.Hour))

	census, ok := r.buildProtectedNativeSessionCensus(ctx)
	if !ok {
		t.Fatal("buildProtectedNativeSessionCensus failed")
	}
	got := census[BackendClaude]
	if len(got) != 3 || !got["native-delta-assigned"] || !got[holderRec.SessionID] || !got[handoffRec.SessionID] || got[discardedRec.SessionID] {
		t.Fatalf("census[%s]=%v", BackendClaude, got)
	}
	if n := r.SweepOrphanNativeSessions(ctx); n != 1 {
		t.Fatalf("removed=%d, want 1", n)
	}
	for _, p := range protectedPaths {
		assertDiscardPresent(t, p)
	}
	assertDiscardMissing(t, victim)
}
