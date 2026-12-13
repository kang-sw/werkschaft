package wsdashboard

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// All source entry points share a counter, so an unexpected live-only or sweep
// read cannot escape the freeze assertions.
type retentionSource struct{ *fakeSource }

func (s retentionSource) ReadSessionSweep(r Registration, _ *RefreshSweep) (SessionData, bool, error) {
	return s.ReadSession(r)
}
func (s retentionSource) ReadLiveSession(r Registration, _ SessionData, _ LiveStores) (SessionData, bool, error) {
	return s.ReadSession(r)
}

func TestRefreshRetentionFreeze(t *testing.T) {
	for _, kind := range []string{"ended", "runner", "pending"} {
		t.Run(kind, func(t *testing.T) {
			dir, project := t.TempDir(), t.TempDir()
			now := testNow
			r := register(t, dir, "alpha", project, now.Add(-time.Hour))
			code, signal := 0, 15
			if kind != "pending" {
				r.Agent = true
				r.Hosted = true
				r.HostExitCode = &code
				r.HostExitSignal = &signal
			}
			if kind == "ended" {
				r.EndedAt = stampFor(now)
			}
			if err := WriteRegistration(dir, r); err != nil {
				t.Fatal(err)
			}
			src := retentionSource{newFakeSource()}
			idx, changes := newTestIndex(t, dir, src, &now)
			closed := stampFor(now)
			if kind == "runner" {
				idx.opts.ClosedAt = func(string) string { return closed }
			}
			idx.Refresh()
			idx.Settle()
			before, _ := idx.Session("alpha")
			if kind == "runner" && before.EndedAt != closed {
				t.Fatal("runner closure not applied")
			}
			if kind == "pending" && string(before.Lifecycle) != "pending_deletion" {
				t.Fatalf("lifecycle = %s", before.Lifecycle)
			}
			reads, callbacks := src.readCounts()["alpha"], len(*changes)
			for range 3 {
				idx.Refresh()
				idx.Settle()
			}
			after, _ := idx.Session("alpha")
			if src.readCounts()["alpha"] != reads || after.Rev != before.Rev || len(*changes) != callbacks {
				t.Fatal("frozen refresh performed work")
			}
			// Explicit rereads exercise applyRead's pointer-value no-op detection.
			if !idx.Nudge("alpha", project) {
				t.Fatal("nudge refused")
			}
			idx.Settle()
			after, _ = idx.Session("alpha")
			if after.Rev != before.Rev || len(*changes) != callbacks {
				t.Fatal("unchanged nudge announced change")
			}
			if kind == "runner" {
				reads = src.readCounts()["alpha"]
				closed = ""
				idx.Refresh()
				idx.Settle()
				if src.readCounts()["alpha"] != reads+1 {
					t.Fatal("reopen did not reread immediately")
				}
			}
		})
	}
}

func retentionClock(t *testing.T) *time.Time {
	t.Helper()
	old := registrationListedNow
	now := time.Now()
	registrationListedNow = func() time.Time { return now }
	t.Cleanup(func() { registrationListedNow = old })
	return &now
}

func TestReadRegistrationsRetentionBoundaries(t *testing.T) {
	for _, ended := range []bool{false, true} {
		t.Run(fmt.Sprint(ended), func(t *testing.T) {
			clock := retentionClock(t)
			dir := t.TempDir()
			r := register(t, dir, "alpha", t.TempDir(), testNow)
			if ended {
				r.EndedAt = stampFor(testNow)
			}
			if err := WriteRegistration(dir, r); err != nil {
				t.Fatal(err)
			}
			ageRegistration(t, dir, "alpha")
			read := func() Registration {
				t.Helper()
				rows, err := ReadRegistrations(dir)
				if err != nil || len(rows) != 1 {
					t.Fatalf("rows %v: %v", rows, err)
				}
				return rows[0]
			}
			read()
			read()
			path := filepath.Join(SessionDir(dir, "alpha"), registrationFileName)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(strings.Replace(string(raw), `"claude"`, `"codexx"`, 1)), 0600); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(-30 * time.Minute)
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
			*clock = clock.Add(2 * time.Hour)
			before := wsstate.FileIOCounters()
			got := read()
			after := wsstate.FileIOCounters()
			stats := ioDelta(before, after, "registry.go", "stat")
			if ended {
				if got.Harness != "claude" || stats != 0 {
					t.Fatal("ended registration revalidated before 24h")
				}
				*clock = clock.Add(23 * time.Hour)
				fresh, err := ReadRegistrationFresh(dir, "alpha")
				if err != nil {
					t.Fatal(err)
				}
				if fresh.Harness != "codexx" {
					t.Fatal("explicit read missed foreign edit")
				}
			} else if got.Harness != "codexx" || stats == 0 {
				t.Fatal("active hourly revalidation missed edit")
			}
			r.EndedAt = ""
			if err := WriteRegistration(dir, r); err != nil {
				t.Fatal(err)
			}
			if read().EndedAt != "" {
				t.Fatal("atomic reopen hidden")
			}
		})
	}
}

func TestRefreshRetentionFileOpsConstant(t *testing.T) {
	clock := retentionClock(t)
	var totals []int64
	for _, n := range []int{5, 30} {
		dir, project := t.TempDir(), t.TempDir()
		now := testNow
		for i := 0; i < n; i++ {
			id := fmt.Sprintf("ended%03d", i)
			code := 0
			r := Registration{ReplyID: id, Project: project, Agent: true, HostExitCode: &code, EndedAt: stampFor(now), RegisteredAt: stampFor(now), HeartbeatAt: stampFor(now)}
			if err := WriteRegistration(dir, r); err != nil {
				t.Fatal(err)
			}
			sd := SessionDir(dir, id)
			for _, sub := range []string{"ring", "inbox"} {
				if err := os.MkdirAll(filepath.Join(sd, sub), 0700); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(sd, "snapshot.json")
			if err := os.WriteFile(path, []byte(`{"schema_version":1}`), 0600); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
			ageRegistration(t, dir, id)
		}
		src := agentSessions{dir: dir, snaps: &SnapshotCache{}, now: func() time.Time { return now }}
		idx, _ := newTestIndex(t, dir, src, &now)
		idx.Refresh()
		idx.Settle()
		idx.Refresh()
		idx.Settle()
		if len(idx.Sessions()) != n {
			t.Fatal("initial apply missing sessions")
		}
		*clock = clock.Add(2 * time.Hour)
		before := wsstate.FileIOCounters()
		idx.Refresh()
		idx.Settle()
		after := wsstate.FileIOCounters()
		var total int64
		for key, v := range after {
			if !strings.HasPrefix(key, "file_io_site:") {
				continue
			}
			delta := v - before[key]
			total += delta
			if delta != 0 && !strings.Contains(key, "registry.go:") && !strings.Contains(key, "index_probe.go:") {
				t.Fatalf("unexpected per-session I/O %s: %d", key, delta)
			}
		}
		if ioDelta(before, after, "registry.go", "read_dir") != 1 || ioDelta(before, after, "index_probe.go", "stat") != 1 || total != 2 {
			t.Fatalf("N=%d: sweep ops=%d, want 2", n, total)
		}
		totals = append(totals, total)
	}
	if totals[0] != totals[1] {
		t.Fatalf("nonconstant ops: %v", totals)
	}
}
