package execjob

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

type countedPutHostedStore struct {
	*countedHostedStore
	puts, putMetas atomic.Int64
}

func (s *countedPutHostedStore) Put(row HostedJobRow) error {
	s.puts.Add(1)
	return s.countedHostedStore.Put(row)
}

func (s *countedPutHostedStore) PutMeta(row HostedJobRow) error {
	s.putMetas.Add(1)
	return s.countedHostedStore.PutMeta(row)
}

func TestHostedColdListAndViewDoNotPromote(t *testing.T) {
	dir := t.TempDir()
	clock := newRepairClock(time.Unix(1000000, 0))
	dbPath := filepath.Join(dir, "exec-jobs.db")
	rawStore := hostedStoreTestOpen(t, dbPath)
	cold, err := OpenColdOutputStore(filepath.Join(dir, hostedExecOutputName), ColdStoreOptions{Now: clock.now})
	coldCheck(t, err)
	t.Cleanup(func() { _ = cold.Close() })

	const n = 10
	zero := 0
	wantTails := make(map[string][3][]byte, n+1)
	r := NewOutputRings(RingOptions{Cold: cold, Now: clock.now, IdleTTL: -1})
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("cold-%02d", i)
		stdout := append(bytes.Repeat([]byte(fmt.Sprintf("%c", 'a'+i)), HostedPreviewBytes+512), '\n')
		stderr := []byte(fmt.Sprintf("stderr-%02d\n", i))
		out := r.NewJob(id)
		r.Append(out, StreamStdout, stdout)
		r.Append(out, StreamStderr, stderr)
		r.Seal(out)
		r.Flush()

		row := hostedStoreFullRow()
		row.ID = id
		row.Owner = "lead"
		row.HolderID = "holder-" + id
		row.State = HostedExited
		row.ExitCode = &zero
		row.StartedAt = clock.millis()
		row.EndedAt = clock.millis() + int64(i)
		row.Written = [3]int64{int64(len(stdout) + len(stderr)), int64(len(stdout)), int64(len(stderr))}
		row.Tails = [3][]byte{
			out.Tail(StreamCombined, HostedPreviewBytes).Data,
			out.Tail(StreamStdout, HostedPreviewBytes).Data,
			out.Tail(StreamStderr, HostedPreviewBytes).Data,
		}
		if i == 0 {
			row.LockDomain = "domain-00"
			row.LockLane = "heavy"
			row.LockProfile = "build"
			row.LockOutcome = ""
		}
		wantTails[id] = row.Tails
		coldCheck(t, rawStore.Put(row))
	}
	r.CloseCold()

	store := &countedHostedStore{SQLiteHostedStore: rawStore}
	countedCold := &countedHostedCold{ColdOutputStore: cold}
	h, err := NewHosted(HostedOptions{
		Store:         store,
		ColdStore:     countedCold,
		Holders:       newFakeExecHolders(),
		Sessions:      newFakeExecSessions(),
		Now:           clock.now,
		DeadlineAfter: (&deadlineTimers{}).after,
		Ring:          RingOptions{IdleTTL: time.Hour},
	})
	coldCheck(t, err)
	t.Cleanup(func() { coldCheck(t, h.Close()) })

	if h.rings.Used() != 0 || countedCold.loads.Load() != 0 || store.tails.Load() != 0 {
		t.Fatalf("startup touched payloads: used=%d loads=%d tails=%d", h.rings.Used(), countedCold.loads.Load(), store.tails.Load())
	}

	views, more := h.List("lead")
	if more != 0 || len(views) != n {
		t.Fatalf("List len=%d more=%d want %d/0", len(views), more, n)
	}
	if countedCold.loads.Load() != 0 {
		t.Fatalf("List called LoadChunk %d times", countedCold.loads.Load())
	}
	if h.rings.Used() != 0 {
		t.Fatalf("List promoted into LRU: used=%d", h.rings.Used())
	}
	if got := store.tails.Load(); got != n {
		t.Fatalf("List called LoadTails %d times, want %d", got, n)
	}
	for _, v := range views {
		want := wantTails[v.ID]
		for s := range v.Tails {
			if !bytes.Equal(v.Tails[s], want[s]) {
				t.Fatalf("List(%s) stream %d mismatch: len=%d want %d", v.ID, s, len(v.Tails[s]), len(want[s]))
			}
		}
	}

	store.tails.Store(0)
	gotView, err := h.Get("lead", "cold-00")
	coldCheck(t, err)
	if countedCold.loads.Load() != 0 || h.rings.Used() != 0 || store.tails.Load() != 1 {
		t.Fatalf("Get promoted/queried: loads=%d used=%d tails=%d", countedCold.loads.Load(), h.rings.Used(), store.tails.Load())
	}
	for s := range gotView.Tails {
		if !bytes.Equal(gotView.Tails[s], wantTails["cold-00"][s]) {
			t.Fatalf("Get(cold-00) stream %d mismatch", s)
		}
	}

	// Direct lockView on a terminal row without prefilled Tails uses the preview helper too.
	store.tails.Store(0)
	h.mu.Lock()
	lockedRow := h.rowLocked(h.jobs["cold-00"])
	h.mu.Unlock()
	lv := h.lockView(HostedView{HostedJobRow: lockedRow})
	if countedCold.loads.Load() != 0 || h.rings.Used() != 0 || store.tails.Load() != 1 {
		t.Fatalf("lockView promoted/queried: loads=%d used=%d tails=%d", countedCold.loads.Load(), h.rings.Used(), store.tails.Load())
	}
	if !bytes.Equal(lv.Tails[StreamStderr], wantTails["cold-00"][StreamStderr]) {
		t.Fatalf("lockView stderr=%q want %q", lv.Tails[StreamStderr], wantTails["cold-00"][StreamStderr])
	}

	// Live job that exits, goes cold on IdleTTL Sweep, and is then listed/viewed.
	liveRow := hostedStoreRunningRow("live-cold", clock.millis())
	liveOut := append(bytes.Repeat([]byte("L"), HostedPreviewBytes+256), '\n')
	liveErr := []byte("live-stderr\n")
	coldCheck(t, rawStore.Put(liveRow))
	h.mu.Lock()
	liveJob := &hostedJob{row: liveRow, out: h.rings.NewJob(liveRow.ID), done: make(chan struct{})}
	h.jobs[liveRow.ID] = liveJob
	h.byHolder[liveRow.HolderID] = liveJob
	h.mu.Unlock()
	h.HolderEvent(liveRow.HolderID, wsholder.Event{Event: "output", Stream: "stdout", Data: liveOut})
	h.HolderEvent(liveRow.HolderID, wsholder.Event{Event: "output", Stream: "stderr", Data: liveErr})
	coldE2EExit(t, h, liveRow)
	wantLive, err := rawStore.LoadTails(liveRow.ID)
	coldCheck(t, err)

	clock.add(2 * time.Hour)
	h.rings.Sweep()
	if h.rings.Used() != 0 {
		t.Fatalf("Sweep kept live-cold in RAM: used=%d", h.rings.Used())
	}
	store.tails.Store(0)
	countedCold.loads.Store(0)
	liveView, err := h.Get(liveRow.Owner, liveRow.ID)
	coldCheck(t, err)
	if countedCold.loads.Load() != 0 || h.rings.Used() != 0 || store.tails.Load() != 1 {
		t.Fatalf("Get(live-cold) promoted/queried: loads=%d used=%d tails=%d", countedCold.loads.Load(), h.rings.Used(), store.tails.Load())
	}
	for s := range liveView.Tails {
		if !bytes.Equal(liveView.Tails[s], wantLive[s]) {
			t.Fatalf("Get(live-cold) stream %d mismatch", s)
		}
	}
}

func TestHostedDegradedAndAbsentReSaveKeepsStoredPreviews(t *testing.T) {
	for _, mode := range []string{"no-store", "degraded"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			clock := newRepairClock(time.Unix(1000000, 0))
			dbPath := filepath.Join(dir, "exec-jobs.db")

			store := &countedPutHostedStore{
				countedHostedStore: &countedHostedStore{
					SQLiteHostedStore: hostedStoreTestOpen(t, dbPath),
				},
			}
			var cold ColdOutputStore
			if mode == "degraded" {
				cold = failingPutStore(t)
			}
			holders := newFakeExecHolders()
			sessions := newFakeExecSessions()
			sessions.outcome = NoticeDeferred
			h, err := NewHosted(HostedOptions{
				Store:         store,
				ColdStore:     cold,
				Holders:       holders,
				Sessions:      sessions,
				Now:           clock.now,
				DeadlineAfter: (&deadlineTimers{}).after,
				Ring:          RingOptions{IdleTTL: time.Hour, RAMBytes: 8192},
			})
			coldCheck(t, err)
			t.Cleanup(func() { coldCheck(t, h.Close()) })
			holders.mu.Lock()
			holders.sink = h
			holders.mu.Unlock()
			h.Start()

			a, err := h.Launch(context.Background(), make(chan struct{}), HostedLaunch{Owner: "lead", Root: dir, Cwd: dir, Tool: "exec.run", Argv: []string{"/bin/fake"}, Async: true})
			coldCheck(t, err)
			b, err := h.Launch(context.Background(), make(chan struct{}), HostedLaunch{Owner: "lead", Root: dir, Cwd: dir, Tool: "exec.run", Argv: []string{"/bin/fake"}, Async: true})
			coldCheck(t, err)

			stdoutA := string(append(bytes.Repeat([]byte("a"), HostedPreviewBytes+512), '\n'))
			stderrA := "stderr-a\n"
			holders.out(a.HolderID, "stdout", stdoutA)
			holders.out(a.HolderID, "stderr", stderrA)
			holders.exit(a.HolderID, 0)
			h.rings.Flush()

			db, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
			coldCheck(t, err)
			defer db.Close()
			var wantComb, wantOut, wantErr []byte
			coldCheck(t, db.QueryRow("SELECT tail_combined, tail_stdout, tail_stderr FROM exec_jobs WHERE id = ?", a.ID).Scan(&wantComb, &wantOut, &wantErr))
			if len(wantOut) != HostedPreviewBytes || string(wantErr) != stderrA {
				t.Fatalf("unexpected initial stored tails: out=%d err=%q", len(wantOut), wantErr)
			}

			// Idle sweep preserves the only copy when unhealthy; job b then triggers capacity eviction.
			clock.add(2 * time.Hour)
			h.rings.Sweep()
			holders.out(b.HolderID, "stdout", strings.Repeat("b", 6000))
			if got := h.jobs[a.ID].out.TailResident(StreamCombined, 100); len(got.Data) != 0 {
				t.Fatalf("capacity did not evict a: %+v", got)
			}

			// Read evicted job a via view and via Tail, then drop any hydrated preview chunk.
			viewA, err := h.Get(a.Owner, a.ID)
			coldCheck(t, err)
			if !bytes.Equal(viewA.Tails[StreamCombined], wantComb) || !bytes.Equal(viewA.Tails[StreamStdout], wantOut) || !bytes.Equal(viewA.Tails[StreamStderr], wantErr) {
				t.Fatal("view after eviction did not match stored previews")
			}
			tailA, _, err := h.Tail(a.Owner, a.ID, 128)
			coldCheck(t, err)
			if tailA.ID != a.ID {
				t.Fatalf("Tail view ID=%s", tailA.ID)
			}
			clock.add(2 * time.Hour)
			h.rings.Sweep()
			if got := h.jobs[a.ID].out.TailResident(StreamCombined, 100); len(got.Data) != 0 {
				t.Fatalf("preview chunk stayed resident after sweep: %+v", got)
			}

			store.puts.Store(0)
			store.putMetas.Store(0)
			store.tails.Store(0)
			usedBefore := h.rings.Used()

			sessions.mu.Lock()
			sessions.outcome = NoticeAccepted
			sessions.mu.Unlock()
			h.deliverPending()

			if got := store.putMetas.Load(); got != 1 {
				t.Fatalf("terminal re-save putMetas=%d want 1", got)
			}
			if got := store.puts.Load(); got != 0 {
				t.Fatalf("terminal re-save called Put %d times, want 0", got)
			}
			if h.rings.Used() != usedBefore {
				t.Fatalf("terminal re-save promoted into RAM: used %d -> %d", usedBefore, h.rings.Used())
			}
			var gotNotice string
			var gotComb, gotOut, gotErr []byte
			coldCheck(t, db.QueryRow("SELECT notice, tail_combined, tail_stdout, tail_stderr FROM exec_jobs WHERE id = ?", a.ID).Scan(&gotNotice, &gotComb, &gotOut, &gotErr))
			if gotNotice != NoticeDelivered {
				t.Fatalf("notice=%q want %q", gotNotice, NoticeDelivered)
			}
			if !bytes.Equal(gotComb, wantComb) || !bytes.Equal(gotOut, wantOut) || !bytes.Equal(gotErr, wantErr) {
				t.Fatalf("exec-jobs.db tail BLOBs mutated on re-save")
			}
		})
	}
}

func TestHostedColdNoticeTailTextFromStoredPreview(t *testing.T) {
	dir := t.TempDir()
	clock := newRepairClock(time.Unix(1000000, 0))

	store := &countedHostedStore{SQLiteHostedStore: hostedStoreTestOpen(t, filepath.Join(dir, "exec-jobs.db"))}
	cold, err := OpenColdOutputStore(filepath.Join(dir, hostedExecOutputName), ColdStoreOptions{Now: clock.now})
	coldCheck(t, err)
	t.Cleanup(func() { _ = cold.Close() })
	countedCold := &countedHostedCold{ColdOutputStore: cold}

	holders := newFakeExecHolders()
	sessions := newFakeExecSessions()
	sessions.outcome = NoticeDeferred
	h, err := NewHosted(HostedOptions{
		Store:         store,
		ColdStore:     countedCold,
		Holders:       holders,
		Sessions:      sessions,
		Now:           clock.now,
		DeadlineAfter: (&deadlineTimers{}).after,
		Ring:          RingOptions{IdleTTL: time.Hour},
	})
	coldCheck(t, err)
	t.Cleanup(func() { coldCheck(t, h.Close()) })
	holders.mu.Lock()
	holders.sink = h
	holders.mu.Unlock()
	h.Start()

	row, err := h.Launch(context.Background(), make(chan struct{}), HostedLaunch{Owner: "lead", Root: dir, Cwd: dir, Tool: "exec.run", Argv: []string{"/bin/fake"}, Async: true})
	coldCheck(t, err)

	const prefixBytes = 1024
	total := HostedPreviewBytes + prefixBytes
	tailRun := strings.Repeat("x", HostedPreviewBytes-1) + "\n"
	payload := strings.Repeat("p", prefixBytes) + tailRun
	holders.out(row.HolderID, "stdout", payload)
	holders.exit(row.HolderID, 0)
	h.rings.Flush()

	clock.add(2 * time.Hour)
	h.rings.Sweep()
	if h.rings.Used() != 0 {
		t.Fatalf("cold job not evicted on sweep: used=%d", h.rings.Used())
	}

	store.tails.Store(0)
	countedCold.loads.Store(0)
	sessions.mu.Lock()
	sessions.outcome = NoticeAccepted
	sessions.mu.Unlock()
	h.deliverPending()

	if countedCold.loads.Load() != 0 {
		t.Fatalf("notice called LoadChunk %d times", countedCold.loads.Load())
	}
	if h.rings.Used() != 0 {
		t.Fatalf("notice promoted into LRU: used=%d", h.rings.Used())
	}
	if store.tails.Load() != 1 {
		t.Fatalf("notice called LoadTails %d times, want 1", store.tails.Load())
	}
	notices := sessions.noticeList()
	if len(notices) != 1 {
		t.Fatalf("notices=%d want 1", len(notices))
	}
	wantHeader := fmt.Sprintf("output (last %d of %d bytes):\n", HostedPreviewBytes, total)
	if !strings.Contains(notices[0].text, wantHeader) {
		t.Fatalf("notice missing %q:\n%s", wantHeader, notices[0].text)
	}
	if !strings.Contains(notices[0].text, tailRun) {
		t.Fatalf("notice missing tail bytes:\n%s", notices[0].text)
	}
	if strings.Contains(notices[0].text, "pppp") {
		t.Fatalf("notice included prefix bytes:\n%s", notices[0].text)
	}
}
