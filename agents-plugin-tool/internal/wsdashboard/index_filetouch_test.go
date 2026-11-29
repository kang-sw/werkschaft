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

// ioDelta sums the counted operations (stat, read_file, read_dir...) whose
// call site is in a file named by site, between two FileIOCounters snapshots.
func ioDelta(before, after map[string]int64, site, op string) int64 {
	var total int64
	for k, v := range after {
		if strings.Contains(k, site+":") && strings.HasSuffix(k, ":"+op) {
			total += v - before[k]
		}
	}
	return total
}

// ageRegistration backdates a registration file and its session directory so
// both stamps are older than the racy window, as in a long-idle session.
func ageRegistration(t *testing.T, dir, id string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{filepath.Join(SessionDir(dir, id), registrationFileName), SessionDir(dir, id)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
}

// A sweep's listing already holds every session directory's stamp. A warm
// sweep over unchanged registrations must not stat or read any of them
// (before: one stat per registration per sweep), while a replaced or removed
// registration is still seen.
func TestReadRegistrationsWarmSweepZeroStatsZeroReads(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	const n = 40
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("listed%03d", i)
		register(t, dir, id, project, testNow)
		ageRegistration(t, dir, id)
	}
	cold, err := ReadRegistrations(dir)
	if err != nil || len(cold) != n {
		t.Fatalf("cold read: %d rows, err %v", len(cold), err)
	}
	// The first warm pass may still stat once to attach the listing stamp.
	if _, err := ReadRegistrations(dir); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	warm, err := ReadRegistrations(dir)
	after := wsstate.FileIOCounters()
	if err != nil || len(warm) != n {
		t.Fatalf("warm read: %d rows, err %v", len(warm), err)
	}
	stats, reads := ioDelta(before, after, "registry.go", "stat")+ioDelta(before, after, "registry_listed.go", "stat"), ioDelta(before, after, "registry.go", "read_file")
	t.Logf("warm sweep over %d registrations: stat=%d read_file=%d (before this change: stat=%d read_file=0)", n, stats, reads, n)
	if stats != 0 || reads != 0 {
		t.Fatalf("warm sweep touched files: stat=%d read_file=%d, want 0 and 0", stats, reads)
	}

	// Atomic replacement (every in-tree writer) moves the directory stamp.
	target := "listed007"
	reg := register(t, dir, target, project, testNow.Add(time.Minute))
	got, _ := ReadRegistrations(dir)
	seen := false
	for _, r := range got {
		if r.ReplyID == target {
			seen = r.HeartbeatAt == reg.HeartbeatAt
		}
	}
	if !seen {
		t.Fatal("replaced registration served stale from the listing stamp")
	}
	// A removed registration disappears; an untouched one stays.
	if err := RemoveRegistration(dir, "listed008"); err != nil {
		t.Fatal(err)
	}
	if got, _ := ReadRegistrations(dir); len(got) != n-1 {
		t.Fatalf("after removal: %d rows, want %d", len(got), n-1)
	}
	// An in-place edit that leaves the directory stamp alone is still found by a
	// point read (always stat-based), and by a sweep once the bound lapses.
	ageRegistration(t, dir, "listed009")
	ReadRegistrations(dir)
	ReadRegistrations(dir)
	path := filepath.Join(SessionDir(dir, "listed009"), registrationFileName)
	raw, _ := os.ReadFile(path)
	edited := strings.Replace(string(raw), `"claude"`, `"codexx"`, 1)
	if len(edited) != len(raw) {
		t.Fatal("fixture edit changed size")
	}
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(-30 * time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if r, err := ReadRegistration(dir, "listed009"); err != nil || r.Harness != "codexx" {
		t.Fatalf("point read missed in-place edit: %+v %v", r, err)
	}
}

// Many registrations share a few project roots. A sweep probes each root once,
// not once per ended or cold registration (before: one stat per registration).
func TestRefreshSweepProbesEachProjectOnce(t *testing.T) {
	dir := t.TempDir()
	projects := []string{t.TempDir(), t.TempDir()}
	const n = 30
	now := testNow
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("ended%03d", i)
		reg := Registration{ReplyID: id, Project: projects[i%2], Harness: "claude", RegisteredAt: stampFor(now), HeartbeatAt: stampFor(now), EndedAt: stampFor(now)}
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		ageRegistration(t, dir, id)
	}
	src := newFakeSource()
	idx, _ := newTestIndex(t, dir, src, &now)
	idx.Refresh()
	idx.Settle()
	idx.Refresh() // warm: ended rows are applied; only the project-root check remains
	idx.Settle()
	before := wsstate.FileIOCounters()
	idx.Refresh()
	idx.Settle()
	after := wsstate.FileIOCounters()
	projectStats := ioDelta(before, after, "index_probe.go", "stat")
	regStats := ioDelta(before, after, "registry.go", "stat") + ioDelta(before, after, "registry_listed.go", "stat")
	regReads := ioDelta(before, after, "registry.go", "read_file")
	t.Logf("warm Refresh, %d ended registrations over %d projects: project stats=%d (before %d), registration stats=%d (before %d), registration reads=%d", n, len(projects), projectStats, n, regStats, n, regReads)
	if projectStats != int64(len(projects)) {
		t.Fatalf("project stats = %d, want %d (one per distinct root)", projectStats, len(projects))
	}
	if regStats != 0 || regReads != 0 {
		t.Fatalf("registration stats=%d reads=%d, want 0 and 0", regStats, regReads)
	}
	if got := len(idx.Sessions()); got != n {
		t.Fatalf("sessions = %d, want %d", got, n)
	}
	// A removed project root drops its sessions at the next sweep.
	if err := os.RemoveAll(projects[0]); err != nil {
		t.Fatal(err)
	}
	idx.Refresh()
	idx.Settle()
	if got := len(idx.Sessions()); got != n/2 {
		t.Fatalf("after removing one project root: %d sessions, want %d", got, n/2)
	}
}

func TestRefreshSessionReadsOnlyTargetWithoutSweepingExternal(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	now := testNow
	src := newFakeSource()
	for i := range 5 {
		id := fmt.Sprintf("ext%d", i)
		register(t, dir, id, project, now)
		src.set(id, SessionData{Fingerprint: "fp-" + id})
	}
	idx, _ := newTestIndex(t, dir, src, &now)
	idx.Refresh()
	idx.Settle()

	beforeReads := src.readCounts()
	register(t, dir, "hired0", project, now)
	src.set("hired0", SessionData{Fingerprint: "fp-hired"})

	beforeIO := wsstate.FileIOCounters()
	idx.RefreshSession("hired0")
	afterIO := wsstate.FileIOCounters()

	if _, ok := idx.Session("hired0"); !ok {
		t.Fatal("RefreshSession did not index target session")
	}
	afterReads := src.readCounts()
	if afterReads["hired0"] != 1 {
		t.Fatalf("target read count = %d, want 1", afterReads["hired0"])
	}
	for i := range 5 {
		id := fmt.Sprintf("ext%d", i)
		if afterReads[id] != beforeReads[id] {
			t.Fatalf("external session %s swept during RefreshSession: before=%d after=%d", id, beforeReads[id], afterReads[id])
		}
	}
	regListDirs := ioDelta(beforeIO, afterIO, "registry.go", "read_dir") + ioDelta(beforeIO, afterIO, "registry_listed.go", "read_dir")
	if regListDirs != 0 {
		t.Fatalf("RefreshSession scanned registry directory: read_dir=%d", regListDirs)
	}
}
