//go:build timing && darwin

package wsdashboard

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

// TestLockHistoryMeasurements is opt-in supporting macOS evidence. Ops reports
// logical loads/commits, not filesystem operations or Windows AV latency.
func TestLockHistoryMeasurements(t *testing.T) {
	for _, size := range []int{2000, 10000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			now := time.Now()
			span := 48 * time.Hour
			if size == 10000 {
				span = 7 * 24 * time.Hour
			}
			path := filepath.Join(t.TempDir(), wslockhistory.StoreName)
			seedLockHistoryMeasurement(t, path, size, span, now)

			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			var rssBefore, rssAfter syscall.Rusage
			if err := syscall.Getrusage(syscall.RUSAGE_SELF, &rssBefore); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			h, err := wslockhistory.Open(path)
			openTime := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			runtime.GC()
			runtime.ReadMemStats(&after)
			if err := syscall.Getrusage(syscall.RUSAGE_SELF, &rssAfter); err != nil {
				t.Fatal(err)
			}
			t.Logf("open entries=%d span=%s wall=%s heap_after_gc_delta_bytes=%d process_maxrss_before_bytes=%d process_maxrss_after_bytes=%d ops=%d",
				size, span, openTime, int64(after.HeapAlloc)-int64(before.HeapAlloc), rssBefore.Maxrss, rssAfter.Maxrss, h.Ops())

			d := &Daemon{}
			d.localLockLanes.valid = true
			d.localLockLanes.expires = now.Add(time.Hour)
			d.localLockLanes.lanes = map[string]int{"default": 4, "lite": 2, "build": 6}
			d.SetLockProfiles([]string{"builder", "runner"})
			d.SetLockHistory(h)
			p, err := wslockview.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			d.SetLockService(wakeLockService{p})
			// Warm config/projector independently. Repeated HTTP requests still execute
			// the production handleLocks path, including its State refresh and drain.
			if _, err := p.State(); err != nil {
				t.Fatal(err)
			}
			const samples = 10
			var cloneTotal, buildTotal, getFullTotal, getPillTotal time.Duration
			var fullBytes, pillBytes int
			for i := 0; i < samples; i++ {
				start = time.Now()
				snapshot := h.Snapshot()
				cloneTotal += time.Since(start)
				if len(snapshot.Entries) != size {
					t.Fatal(len(snapshot.Entries))
				}
				runtime.KeepAlive(snapshot)

				state, err := p.State()
				if err != nil {
					t.Fatal(err)
				}
				start = time.Now()
				raw, err := json.Marshal(d.locksView(state, nil))
				buildTotal += time.Since(start)
				if err != nil {
					t.Fatal(err)
				}
				fullBytes = len(raw)

				start = time.Now()
				w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
				getFullTotal += time.Since(start)
				if w.Code != 200 || w.Body.Len() != fullBytes+1 {
					t.Fatal(w.Code, w.Body.Len(), fullBytes)
				}
				start = time.Now()
				w = lockRequest(d, http.MethodGet, "/api/locks?history=0", "", "127.0.0.1:12", "")
				getPillTotal += time.Since(start)
				if w.Code != 200 {
					t.Fatal(w.Code)
				}
				pillBytes = w.Body.Len()
			}
			state, err := p.State()
			if err != nil {
				t.Fatal(err)
			}
			var pillBuildTotal time.Duration
			for i := 0; i < samples; i++ {
				start = time.Now()
				raw, err := json.Marshal(d.locksViewWithHistory(state, nil, false))
				pillBuildTotal += time.Since(start)
				if err != nil || len(raw)+1 != pillBytes {
					t.Fatal(err)
				}
			}
			t.Logf("response entries=%d samples=%d snapshot_clone_mean=%s full_build_encode_including_clone_mean=%s full_get_mean=%s full_response_bytes=%d pill_snapshot_clone=0 pill_build_encode_mean=%s pill_get_mean=%s pill_response_bytes=%d",
				size, samples, cloneTotal/samples, buildTotal/samples, getFullTotal/samples, fullBytes+1, pillBuildTotal/samples, getPillTotal/samples, pillBytes)

			current := h.Snapshot().Entries[0]
			current.Reason = "measurement terminal enrichment"
			ops := h.Ops()
			start = time.Now()
			merged, changed, err := h.Record(current)
			changedTime := time.Since(start)
			changedOps := h.Ops() - ops
			if err != nil || !changed || changedOps != 1 {
				t.Fatal(changed, err, changedOps)
			}
			ops = h.Ops()
			start = time.Now()
			_, changed, err = h.Record(merged)
			unchangedTime := time.Since(start)
			unchangedOps := h.Ops() - ops
			if err != nil || changed || unchangedOps != 0 {
				t.Fatal(changed, err, unchangedOps)
			}
			t.Logf("record entries=%d changed_wall=%s changed_ops_delta=%d unchanged_wall=%s unchanged_ops_delta=%d",
				size, changedTime, changedOps, unchangedTime, unchangedOps)
			runtime.KeepAlive(h)
		})
	}
}

// Seed in a single test-only SQL transaction so setup does not spend O(n^2)
// copying Record's immutable snapshots. The measured Open/Record/HTTP paths
// are unchanged production code and read the actual version-1 database.
func seedLockHistoryMeasurement(t *testing.T, path string, size int, span time.Duration, now time.Time) {
	t.Helper()
	h, err := wslockhistory.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare("INSERT INTO lock_history(attempt_id,finished_at,release_timing,entry) VALUES(?,?,?,?)")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	for i := 0; i < size; i++ {
		finished := now.Add(-span + time.Minute + time.Duration(i)*(span-time.Minute)/time.Duration(size))
		idx := i % 6
		code := 0
		entry := wslockhistory.Entry{
			AttemptID: uuid.NewString(), HostID: []string{"local", "builder", "runner", "removed-host"}[i%4],
			Lane:   []string{"default", "lite", "build", "removed-lane"}[(i/4)%4],
			ExecID: fmt.Sprintf("exec_%05d", i), Owner: fmt.Sprintf("owner-%d", i%8), Outcome: "pass", ExitCode: &code,
			Command:    "go test -race ./internal/wsdashboard/... ./internal/wslockhistory/... -run 'TestLockHistory|TestRetiredSlots' " + strings.Repeat("--fixture=realistic-payload ", i%7),
			Cwd:        "/Users/fixture/worktrees/project/backend",
			EnqueuedAt: finished.Add(-3 * time.Minute).UnixMilli(), StartedAt: finished.Add(-2 * time.Minute).UnixMilli(), FinishedAt: finished.UnixMilli(),
			TimeoutSec: 1200, Capacity: 6, SlotIndex: &idx, Slots: []int{idx},
			SyncDirs:   []string{"agents-plugin-tool/internal", "agents-plugin-tool/go.mod", "agents-plugin-tool/go.sum"},
			FetchPaths: []string{"artifacts/test-results", "artifacts/coverage.out"}, FetchStatus: nil,
		}
		raw, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stmt.Exec(entry.AttemptID, entry.FinishedAt, false, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
