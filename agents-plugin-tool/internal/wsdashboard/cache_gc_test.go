package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

var gcTestNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func gcTestConfig() CacheGCConfig {
	cfg := DefaultCacheGCConfig()
	cfg.Now = func() time.Time { return gcTestNow }
	return cfg
}

func gcDays(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

func gcTouch(t *testing.T, path string, age time.Duration) {
	t.Helper()
	at := gcTestNow.Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func gcFile(t *testing.T, path, body string, age time.Duration) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	gcTouch(t, path, age)
	return path
}

func gcPresent(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestCacheGCPrunesRollbackDirByAgeAndCount(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, rollbackDirName)
	mk := func(name string, age time.Duration) string {
		t.Helper()
		path := filepath.Join(root, name)
		gcFile(t, filepath.Join(path, "payload"), "x", age)
		gcTouch(t, path, age)
		return path
	}
	// Newest first: fresh(2h), d2, d3 are the kept three; d5 and d6 are
	// within 7 days but beyond the count; d8 and d30 are past 7 days.
	fresh := mk("swap-fresh", 2*time.Hour)
	d2 := mk("swap-d2", gcDays(2))
	d3 := mk("swap-d3", gcDays(3))
	d5 := mk("swap-d5", gcDays(5))
	d6 := mk("swap-d6", gcDays(6))
	d8 := mk("swap-d8", gcDays(8))
	d30 := mk("swap-d30", gcDays(30))
	cfg := gcTestConfig()

	if n := PruneRollbackDir(dir, cfg); n != 4 {
		t.Fatalf("pruned %d, want 4 (d5, d6, d8, d30)", n)
	}
	for path, want := range map[string]bool{fresh: true, d2: true, d3: true, d5: false, d6: false, d8: false, d30: false} {
		if got := gcPresent(path); got != want {
			t.Errorf("%s present = %v, want %v", filepath.Base(path), got, want)
		}
	}
	// Idempotent.
	if n := PruneRollbackDir(dir, cfg); n != 0 {
		t.Fatalf("second pass pruned %d", n)
	}
}

func TestCacheGCRollbackNeverRemovesWithinGraceEvenBeyondKeep(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, rollbackDirName)
	var paths []string
	for i := 0; i < 6; i++ {
		path := filepath.Join(root, fmt.Sprintf("swap-%d", i))
		gcFile(t, filepath.Join(path, "payload"), "x", time.Hour)
		gcTouch(t, path, time.Duration(i+1)*time.Hour)
		paths = append(paths, path)
	}
	if n := PruneRollbackDir(dir, gcTestConfig()); n != 0 {
		t.Fatalf("pruned %d entries under the 24h grace", n)
	}
	for _, path := range paths {
		if !gcPresent(path) {
			t.Fatalf("%s removed", path)
		}
	}
	// A missing rollback directory is quiet and creates nothing.
	if n := PruneRollbackDir(t.TempDir(), gcTestConfig()); n != 0 {
		t.Fatalf("missing dir pruned %d", n)
	}
}

func buildName(n int) string { return fmt.Sprintf("ws-mcp-dashboard-%016x", n) }

func TestPruneStagedExecutablesKeepsPinSetAndForeignEntries(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	build := func(n int, age time.Duration) string {
		t.Helper()
		path := gcFile(t, filepath.Join(binDir, buildName(n)), "binary", age)
		gcFile(t, path+stagedMetadataSuffix, `{"v":1}`, age)
		return path
	}
	b1 := build(1, gcDays(40)) // oldest, unpinned: goes
	b2 := build(2, gcDays(30)) // recorded for restart: pinned
	b3 := build(3, gcDays(20)) // the running exe: pinned
	b4 := build(4, gcDays(15)) // content hash of the running exe: pinned
	b5 := build(5, gcDays(12)) // beyond the newest five and old: goes
	b6 := build(6, gcDays(6))  // newest five
	b7 := build(7, gcDays(5))
	b8 := build(8, gcDays(4))
	b9 := build(9, gcDays(3))
	b10 := build(10, 2*time.Hour) // inside the grace

	stable := gcFile(t, filepath.Join(binDir, macStableExecutable), "mutable", gcDays(60))
	foreignDir := filepath.Join(binDir, "electron-package")
	gcFile(t, filepath.Join(foreignDir, "app.asar"), "x", gcDays(60))
	gcTouch(t, foreignDir, gcDays(60))
	buildNamedDir := filepath.Join(binDir, buildName(0xd1))
	gcFile(t, filepath.Join(buildNamedDir, "inner"), "x", gcDays(60))
	gcTouch(t, buildNamedDir, gcDays(60))
	link := filepath.Join(binDir, buildName(0xa1))
	linked := os.Symlink(b1, link) == nil
	foreignFiles := []string{
		gcFile(t, filepath.Join(binDir, "ws-mcp-dashboard-short.exe"), "x", gcDays(60)),
		gcFile(t, filepath.Join(binDir, ".ws-mcp-dashboard-other.123.tmp"), "x", gcDays(60)),
		gcFile(t, filepath.Join(binDir, "readme.txt"), "x", gcDays(60)),
		gcFile(t, filepath.Join(binDir, "other.metadata.json"), "{}", gcDays(60)),
		gcFile(t, filepath.Join(binDir, buildName(0xb1)+".bak"), "x", gcDays(60)),
	}
	// Sidecars with no build: the old one is orphaned, the young one may be
	// a launcher's write still in flight.
	orphanOld := gcFile(t, filepath.Join(binDir, buildName(0xc1)+stagedMetadataSuffix), "{}", gcDays(30))
	orphanYoung := gcFile(t, filepath.Join(binDir, buildName(0xc2)+stagedMetadataSuffix), "{}", time.Hour)

	record, err := json.Marshal(runningExecutable{1, b2, "1.0.0", strings.Repeat("0", 64), 0})
	if err != nil {
		t.Fatal(err)
	}
	gcFile(t, filepath.Join(dir, RunningExecutableFile), string(record), gcDays(1))
	hash4 := fmt.Sprintf("%016x", 4) + strings.Repeat("0", 48)

	n, err := pruneStagedExecutables(dir, b3, hash4, gcTestConfig(), nil)
	// b1, b5 and their two sidecars, plus the old orphan sidecar.
	if err != nil || n != 5 {
		t.Fatalf("removed %d, want 5", n)
	}
	for name, want := range map[string]bool{"b1": false, "b2": true, "b3": true, "b4": true, "b5": false, "b6": true, "b7": true, "b8": true, "b9": true, "b10": true} {
		path := map[string]string{"b1": b1, "b2": b2, "b3": b3, "b4": b4, "b5": b5, "b6": b6, "b7": b7, "b8": b8, "b9": b9, "b10": b10}[name]
		if got := gcPresent(path); got != want {
			t.Errorf("%s present = %v, want %v", name, got, want)
		}
		if got := gcPresent(path + stagedMetadataSuffix); got != want {
			t.Errorf("%s sidecar present = %v, want %v", name, got, want)
		}
	}
	keep := append([]string{stable, foreignDir, filepath.Join(foreignDir, "app.asar"), buildNamedDir, orphanYoung}, foreignFiles...)
	if linked {
		keep = append(keep, link)
	}
	for _, path := range keep {
		if !gcPresent(path) {
			t.Errorf("foreign or pinned entry %s was removed", path)
		}
	}
	if gcPresent(orphanOld) {
		t.Error("an aged orphan sidecar survived")
	}
	if n, err := pruneStagedExecutables(dir, b3, hash4, gcTestConfig(), nil); err != nil || n != 0 {
		t.Fatalf("second pass removed %d", n)
	}
}

func TestPruneStagedExecutablesPinsRunningExeByPathNameAndStableCopy(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	old := gcFile(t, filepath.Join(binDir, buildName(1)), "a", gcDays(90))
	other := gcFile(t, filepath.Join(binDir, buildName(2)), "b", gcDays(90))
	cfg := gcTestConfig()
	cfg.BinKeep = 1
	// Nothing newer exists: build 2 is the newest-one, build 1 is exe.
	gcTouch(t, other, gcDays(6))
	if n, err := pruneStagedExecutables(dir, old, "", cfg, nil); err != nil || n != 0 {
		t.Fatalf("pruned %d with exe pinned and one newest kept", n)
	}
	// A running macOS daemon launched from the stable path pins its staged
	// twin by content hash, not by path.
	stable := gcFile(t, filepath.Join(binDir, macStableExecutable), "a", gcDays(90))
	twinHash := fmt.Sprintf("%016x", 1) + strings.Repeat("f", 48)
	third := gcFile(t, filepath.Join(binDir, buildName(3)), "c", gcDays(2))
	if n, err := pruneStagedExecutables(dir, stable, twinHash, cfg, nil); err != nil || n != 1 || gcPresent(other) {
		t.Fatalf("pruned %d; build 2 present = %v (want it gone, 1 and 3 kept)", n, gcPresent(other))
	}
	if !gcPresent(old) || !gcPresent(third) || !gcPresent(stable) {
		t.Fatal("a pinned or newest entry was removed")
	}
}

func TestPruneStagedExecutablesStopsWhenTheRecordIsUnreadable(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	for i := 1; i <= 8; i++ {
		gcFile(t, filepath.Join(binDir, buildName(i)), "x", gcDays(30+i))
	}
	gcFile(t, filepath.Join(dir, RunningExecutableFile), "{not json", gcDays(1))
	if n, err := pruneStagedExecutables(dir, "", "", gcTestConfig(), nil); err == nil || n != 0 {
		t.Fatalf("pruned %d with an unusable restart record; err=%v", n, err)
	}
	// A missing record is not unusable: there is just no recorded pin.
	if err := os.Remove(filepath.Join(dir, RunningExecutableFile)); err != nil {
		t.Fatal(err)
	}
	if n, err := pruneStagedExecutables(dir, "", "", gcTestConfig(), nil); err != nil || n != 8 {
		t.Fatalf("pruned %d without a record, want all 8 expired builds", n)
	}
}

func TestPruneStagedExecutablesIgnoresRemovalRefusal(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a POSIX directory the process cannot write")
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	var paths []string
	for i := 1; i <= 7; i++ {
		paths = append(paths, gcFile(t, filepath.Join(binDir, buildName(i)), "x", gcDays(30+i)))
	}
	if err := os.Chmod(binDir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(binDir, 0o755)
	if n, err := pruneStagedExecutables(dir, "", "", gcTestConfig(), nil); err != nil || n != 0 {
		t.Fatalf("counted %d removals that the OS refused", n)
	}
	for _, path := range paths {
		if !gcPresent(path) {
			t.Fatalf("%s vanished", path)
		}
	}
}

func TestPruneStagedExecutablesPublicEntryUsesDefaults(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	var paths []string
	for i := 1; i <= 7; i++ {
		// Real-time ages: PruneStagedExecutables reads the wall clock.
		path := filepath.Join(binDir, buildName(i))
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-gcDays(30 + i))
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	PruneStagedExecutables(dir, paths[6])
	// Only exe (the oldest, pinned) stays; all unpinned builds are expired.
	for i, path := range paths {
		want := i == 6
		if got := gcPresent(path); got != want {
			t.Errorf("build %d present = %v, want %v", i+1, got, want)
		}
	}
}

// A direct caller passes only the executable path: its content hash must still
// pin the content-addressed twin when the path is a mutable one (macOS stable).
func TestPruneStagedExecutablesPublicEntryPinsTheExeContentTwin(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	stable := gcFile(t, filepath.Join(binDir, macStableExecutable), "stable-binary", gcDays(90))
	twin := filepath.Join(binDir, "ws-mcp-dashboard-"+ExecutableContentHash(stable)[:16])
	gcFile(t, twin, "stable-binary", gcDays(60))
	var others []string
	for i := 1; i <= 6; i++ {
		others = append(others, gcFile(t, filepath.Join(binDir, buildName(i)), "other", gcDays(20+i)))
	}
	PruneStagedExecutables(dir, stable)
	if !gcPresent(twin) || !gcPresent(stable) {
		t.Fatalf("the running content's twin or the stable file was pruned: twin=%v stable=%v", gcPresent(twin), gcPresent(stable))
	}
	// All six others are expired; the older twin stays only by its pin.
	if gcPresent(others[5]) {
		t.Fatal("an unpinned expired build beyond the newest five survived")
	}
}

func versionedBuild(n int, suffix string) string {
	return fmt.Sprintf("ws-mcp-dashboard-%016x%s", n, suffix)
}

// stagedExecutableName gives a macOS/Linux released runtime
// (ws-mcp-<version>-<12 hex>) the extension that filepath.Ext cuts at the
// version's last dot, so the staged build is ws-mcp-dashboard-<16 hex>.2-<12 hex>.
func TestStagedBuildNameMatchesStagedNamesOnly(t *testing.T) {
	for _, name := range []string{
		"ws-mcp-dashboard-0123456789abcdef",
		"ws-mcp-dashboard-0123456789abcdef.exe",
		"ws-mcp-dashboard-0123456789abcdef.2-abcdef123456",
		"ws-mcp-dashboard-0123456789abcdef.2-dev-abcdef123456",
		"ws-mcp-dashboard-0123456789abcdef.1-abcdef123456",
	} {
		if stagedBuildName.FindStringSubmatch(name) == nil {
			t.Errorf("%s is a staged build name", name)
		}
	}
	// What the staging code really produces for those runtimes.
	for _, source := range []string{"ws-mcp-0.53.2-abcdef123456", "ws-mcp-1.0.0-rc.1-abcdef123456", "ws-mcp-unknown-abcdef123456", "ws-mcp-0.53.2-abcdef123456.exe"} {
		name := stagedExecutableName(source, strings.Repeat("ab", 32))
		if m := stagedBuildName.FindStringSubmatch(name); m == nil || m[1] != "abababababababab" {
			t.Errorf("staging %s yields %s, which the GC would not recognise", source, name)
		}
	}
	for _, name := range []string{
		"ws-mcp-dashboard-0123456789abcdef.tmp",
		"ws-mcp-dashboard-0123456789abcdef.bak",
		"ws-mcp-dashboard-0123456789abcdef.metadata.json",
		"ws-mcp-dashboard-0123456789abcdef.2-abcdef12345",
		"ws-mcp-dashboard-0123456789abcdef.2-abcdef1234567",
		"ws-mcp-dashboard-0123456789abcdef.2-ABCDEF123456",
		"ws-mcp-dashboard-0123456789abcdef.2-abcdef123456.tmp",
		"ws-mcp-dashboard-0123456789abcdef.2-abcdef123456.metadata.json",
		".ws-mcp-dashboard-0123456789abcdef.2-abcdef123456.123.tmp",
		"ws-mcp-dashboard-0123456789abcde.2-abcdef123456",
		"ws-mcp-dashboard-young.exe",
	} {
		if m := stagedBuildName.FindStringSubmatch(name); m != nil {
			t.Errorf("%s must not be taken for a staged build", name)
		}
	}
}

func TestPruneStagedExecutablesHandlesPosixVersionedRuntimeNames(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	const ext = ".2-abcdef123456"
	build := func(n int, age time.Duration) string {
		t.Helper()
		path := gcFile(t, filepath.Join(binDir, versionedBuild(n, ext)), "binary", age)
		gcFile(t, path+stagedMetadataSuffix, `{"v":1}`, age)
		return path
	}
	b1 := build(1, gcDays(60)) // oldest, unpinned: goes with its sidecar
	b2 := build(2, gcDays(50)) // the recorded restart target: pinned
	b3 := build(3, gcDays(45)) // the running exe: pinned
	b4 := build(4, gcDays(30)) // beyond the newest five: goes with its sidecar
	// The newest five are b10, b9, b8, b7 and b6.
	b6 := build(6, gcDays(6))
	b7 := build(7, gcDays(5))
	b8 := build(8, gcDays(4))
	b9 := build(9, gcDays(3))
	b10 := build(10, 2*time.Hour) // inside the grace
	// Not builds: staging debris and unknown metadata keep their names.
	tmp := gcFile(t, filepath.Join(binDir, versionedBuild(11, ext+".tmp")), "x", gcDays(60))
	bak := gcFile(t, filepath.Join(binDir, versionedBuild(12, ".bak")), "x", gcDays(60))
	unknown := gcFile(t, filepath.Join(binDir, "other"+stagedMetadataSuffix), "x", gcDays(60))
	// A sidecar whose versioned build is gone: past the grace it is collected.
	orphan := gcFile(t, filepath.Join(binDir, versionedBuild(13, ext)+stagedMetadataSuffix), "{}", gcDays(20))
	freshOrphan := gcFile(t, filepath.Join(binDir, versionedBuild(14, ext)+stagedMetadataSuffix), "{}", time.Hour)
	record, err := json.Marshal(runningExecutable{1, b2, "0.53.2", "", 0})
	if err != nil {
		t.Fatal(err)
	}
	gcFile(t, filepath.Join(dir, RunningExecutableFile), string(record), gcDays(1))

	if n, err := pruneStagedExecutables(dir, b3, "", gcTestConfig(), nil); err != nil || n != 5 {
		t.Fatalf("pruned %d files, want 5 (b1 and b4 with their sidecars, and the orphan sidecar)", n)
	}
	for path, want := range map[string]bool{
		b1: false, b1 + stagedMetadataSuffix: false, b4: false, b4 + stagedMetadataSuffix: false,
		b2: true, b2 + stagedMetadataSuffix: true, b3: true, b3 + stagedMetadataSuffix: true,
		b6: true, b7: true, b8: true, b9: true, b10: true,
		tmp: true, bak: true, unknown: true, orphan: false, freshOrphan: true,
	} {
		if got := gcPresent(path); got != want {
			t.Errorf("%s present = %v, want %v", filepath.Base(path), got, want)
		}
	}
	// A second pass has nothing left to do.
	if n, err := pruneStagedExecutables(dir, b3, "", gcTestConfig(), nil); err != nil || n != 0 {
		t.Fatalf("second pass pruned %d", n)
	}
}

// The restart record's binary_sha256 pins a build by content hash: that sum
// pins a versioned build whatever its extension.
func TestPruneStagedExecutablesPinsAVersionedBuildByRecordedHash(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	pinned := gcFile(t, filepath.Join(binDir, versionedBuild(1, ".2-abcdef123456")), "x", gcDays(90))
	gone := gcFile(t, filepath.Join(binDir, versionedBuild(2, ".2-abcdef123456")), "x", gcDays(89))
	for i := 3; i <= 7; i++ {
		gcFile(t, filepath.Join(binDir, versionedBuild(i, ".2-abcdef123456")), "x", gcDays(10-i))
	}
	record, err := json.Marshal(runningExecutable{1, filepath.Join(t.TempDir(), "elsewhere"), "0.53.2", fmt.Sprintf("%016x", 1) + strings.Repeat("0", 48), 0})
	if err != nil {
		t.Fatal(err)
	}
	gcFile(t, filepath.Join(dir, RunningExecutableFile), string(record), gcDays(1))
	pruneStagedExecutables(dir, "", "", gcTestConfig(), nil)
	if !gcPresent(pinned) {
		t.Fatal("the build named by the record's hash was pruned")
	}
	if gcPresent(gone) {
		t.Fatal("an unpinned expired versioned build survived")
	}
}

func TestPruneRollbackDirSkipsSymlinksAndHonoursStop(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, rollbackDirName)
	outside := t.TempDir()
	keepFile := gcFile(t, filepath.Join(outside, "precious"), "x", gcDays(90))
	for i := 0; i < 5; i++ {
		gcFile(t, filepath.Join(root, fmt.Sprintf("swap-%d", i), "payload"), "x", gcDays(30))
	}
	link := filepath.Join(root, "swap-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// Everything real is older than the grace and 7 days under this clock.
	cfg := gcTestConfig()
	cfg.Now = func() time.Time { return time.Now().Add(gcDays(60)) }

	calls := 0
	// 6 checks while listing, then the first removal check stops the pass.
	if n := pruneRollbackDir(dir, cfg, func() bool { calls++; return calls > 6 }); n != 0 {
		t.Fatalf("a stopped pass removed %d entries", n)
	}
	if n := pruneRollbackDir(dir, cfg, func() bool { return true }); n != 0 {
		t.Fatalf("an immediately stopped pass removed %d entries", n)
	}
	for i := 0; i < 5; i++ {
		if !gcPresent(filepath.Join(root, fmt.Sprintf("swap-%d", i))) {
			t.Fatal("an entry vanished in a stopped pass")
		}
	}

	if n := PruneRollbackDir(dir, cfg); n != 5 {
		t.Fatalf("pruned %d, want the five real directories", n)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the symlink was removed or replaced: %v", err)
	}
	if !gcPresent(keepFile) {
		t.Fatal("the symlink's target was reached")
	}
}

// Dead-worktree removal asks whether a session still names the path. When the
// session registry cannot be read in full the answer is unknown, which keeps
// the directory.
func TestRunCacheGCKeepsDeadWorktreeWhenSessionRegistryIsUncertain(t *testing.T) {
	setup := func(t *testing.T) (state, dead string, d *Daemon) {
		t.Helper()
		root := t.TempDir()
		state = filepath.Join(root, dirName)
		d = &Daemon{dir: state, stop: make(chan struct{})}
		key := "0123abcd@00000001"
		dead = filepath.Join(root, "proj", key)
		gcFile(t, filepath.Join(dead, "state.sqlite"), "x", gcDays(40))
		gcWorktreeJSON(t, dead, key, filepath.Join(t.TempDir(), "deleted-worktree"), gcDays(40))
		gcTouch(t, dead, gcDays(40))
		// A readable registration that names some other project.
		if err := WriteRegistration(state, Registration{ReplyID: "othersession", Project: "/elsewhere", HeartbeatAt: stampFor(gcTestNow)}); err != nil {
			t.Fatal(err)
		}
		return state, dead, d
	}

	// Baseline: a fully readable registry that does not name it lets it go.
	_, dead, d := setup(t)
	d.runCacheGC(gcTestConfig())
	if gcPresent(dead) {
		t.Fatal("a provably dead worktree directory survived a certain registry")
	}

	// A registration.json that does not parse: uncertain, so it stays.
	state, dead, d := setup(t)
	gcFile(t, filepath.Join(SessionDir(state, "brokensession"), registrationFileName), "{not json", 0)
	d.runCacheGC(gcTestConfig())
	if !gcPresent(dead) {
		t.Fatal("a dead worktree was removed although a registration could not be read")
	}

	// A sessions directory that cannot be listed: uncertain as well.
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	state, dead, d = setup(t)
	sessions := filepath.Join(state, sessionsDirName)
	if err := os.Chmod(sessions, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(sessions, 0o755)
	d.runCacheGC(gcTestConfig())
	if !gcPresent(dead) {
		t.Fatal("a dead worktree was removed although the sessions directory was unreadable")
	}
}

func TestCacheGCConfigFromEnv(t *testing.T) {
	env := func(kv map[string]string) func(string) string {
		return func(k string) string { return kv[k] }
	}
	def := DefaultCacheGCConfig()
	if got := CacheGCConfigFromEnv(env(nil)); !reflect.DeepEqual(got, def) {
		t.Fatalf("empty env = %+v, want defaults %+v", got, def)
	}
	if def.RollbackKeep != 3 || def.RollbackMaxAge != gcDays(7) || def.BinKeep != 5 || def.BinMaxAge != gcDays(7) ||
		def.ProjTTL != gcDays(14) || def.SharedDocsTTL != gcDays(30) || def.ProjMaxBytes != 2<<30 || def.Interval != 6*time.Hour || def.Grace != 24*time.Hour {
		t.Fatalf("defaults drifted from the owner spec: %+v", def)
	}
	got := CacheGCConfigFromEnv(env(map[string]string{
		"WS_CACHE_GC_ROLLBACK_KEEP":     "7",
		"WS_CACHE_GC_ROLLBACK_MAX_AGE":  "10d",
		"WS_CACHE_GC_BIN_KEEP":          "0",
		"WS_CACHE_GC_BIN_MAX_AGE":       "36h",
		"WS_CACHE_GC_PROJ_TTL":          "2h", // below the grace: floored
		"WS_CACHE_GC_SHARED_DOCS_TTL":   "banana",
		"WS_CACHE_GC_PROJ_MAX_BYTES":    "1048576",
		"WS_CACHE_GC_INTERVAL":          "30m",
		"WS_CACHE_GC_DEAD_WORKTREE_AGE": "-3d",
	}))
	if got.RollbackKeep != 7 || got.RollbackMaxAge != gcDays(10) || got.BinKeep != 5 || got.BinMaxAge != 36*time.Hour ||
		got.ProjTTL != 24*time.Hour || got.SharedDocsTTL != gcDays(30) || got.ProjMaxBytes != 1<<20 || got.Interval != 30*time.Minute || got.DeadWorktreeAge != gcDays(14) {
		t.Fatalf("overrides = %+v", got)
	}
	for _, off := range []string{"off", "0", "FALSE"} {
		if CacheGCConfigFromEnv(env(map[string]string{"WS_CACHE_GC": off})).Enabled {
			t.Errorf("WS_CACHE_GC=%s left the GC enabled", off)
		}
	}
}

func TestCacheRootOnlyForTheDashboardStateDir(t *testing.T) {
	root := t.TempDir()
	if got, ok := cacheRootOf(filepath.Join(root, "dashboard")); !ok || got != root {
		t.Fatalf("cacheRootOf(dashboard) = %q, %v", got, ok)
	}
	if _, ok := cacheRootOf(root); ok {
		t.Fatal("an arbitrary directory was treated as a cache state dir")
	}
}

func gcWorktreeJSON(t *testing.T, dir, key, worktreePath string, seen time.Duration) {
	t.Helper()
	raw, err := json.Marshal(wsstate.WorktreeMetadata{SchemaVersion: 1, WorktreePath: worktreePath, WorktreeKey: key, LastSeenAt: gcTestNow.Add(-seen).Format(time.RFC3339)})
	if err != nil {
		t.Fatal(err)
	}
	gcFile(t, filepath.Join(dir, "worktree.json"), string(raw), seen)
}

// runCacheGC covers all three areas in one pass, with a session still naming
// one deleted worktree and a stop that ends the pass.
func TestDaemonRunCacheGCCoversRollbackBinAndProj(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, dirName)
	d := &Daemon{dir: state, stop: make(chan struct{})}
	cfg := gcTestConfig()

	rollbackOld := filepath.Join(state, rollbackDirName, "swap-old")
	gcFile(t, filepath.Join(rollbackOld, "x"), "x", gcDays(20))
	gcTouch(t, rollbackOld, gcDays(20))
	binOld := gcFile(t, filepath.Join(state, stagedBinDir, buildName(1)), "x", gcDays(40))
	for i := 2; i <= 6; i++ {
		gcFile(t, filepath.Join(state, stagedBinDir, buildName(i)), "x", gcDays(10-i))
	}

	proj := filepath.Join(root, "proj")
	oldReview := gcFile(t, filepath.Join(proj, "0123abcd", "review-paths", "old.md"), "x", gcDays(15))
	midDoc := gcFile(t, filepath.Join(proj, "0123abcd", "shared", "docs", "mid.md"), "x", gcDays(20))
	oldDoc := gcFile(t, filepath.Join(proj, "0123abcd", "shared", "docs", "old.md"), "x", gcDays(31))
	adhoc := gcFile(t, filepath.Join(proj, "0123abcd", "scratch", "old.txt"), "x", gcDays(99))

	gone := filepath.Join(t.TempDir(), "deleted-worktree")
	deadKey, namedKey := "0123abcd@00000001", "0123abcd@00000002"
	for _, key := range []string{deadKey, namedKey} {
		dir := filepath.Join(proj, key)
		gcFile(t, filepath.Join(dir, "state.sqlite"), "x", gcDays(40))
		gcWorktreeJSON(t, dir, key, filepath.Join(gone, key), gcDays(40))
		gcTouch(t, dir, gcDays(40))
	}
	// A daemon-known session still names the second worktree's path.
	if err := WriteRegistration(state, Registration{ReplyID: "namedsession", Project: filepath.Join(gone, namedKey), HeartbeatAt: stampFor(gcTestNow)}); err != nil {
		t.Fatal(err)
	}

	d.runCacheGC(cfg)

	for path, want := range map[string]bool{
		rollbackOld: false, binOld: false, oldReview: false, midDoc: true, oldDoc: false, adhoc: true,
		filepath.Join(proj, deadKey): false, filepath.Join(proj, namedKey): true,
	} {
		if got := gcPresent(path); got != want {
			t.Errorf("%s present = %v, want %v", strings.TrimPrefix(path, root), got, want)
		}
	}

	// A stopped daemon runs no pass at all.
	again := gcFile(t, filepath.Join(proj, "0123abcd", "review-paths", "again.md"), "x", gcDays(30))
	close(d.stop)
	d.runCacheGC(cfg)
	if !gcPresent(again) {
		t.Fatal("a pass ran after the daemon stopped")
	}
	// And a state dir that is not <root>/dashboard collects nothing.
	scratch := &Daemon{dir: filepath.Join(root, "elsewhere"), stop: make(chan struct{})}
	scratch.runCacheGC(cfg)
	if !gcPresent(again) {
		t.Fatal("a scratch state dir triggered proj GC")
	}
}

func TestCacheGCCallbackSkipsStoppedAndDisabledPasses(t *testing.T) {
	root := t.TempDir()
	d := &Daemon{dir: filepath.Join(root, dirName), stop: make(chan struct{})}
	calls := 0
	d.onCacheGC = func(context.Context) { calls++ }
	cfg := gcTestConfig()
	d.runCacheGC(cfg)
	if calls != 1 {
		t.Fatalf("callback calls = %d, want 1", calls)
	}
	off := cfg
	off.Enabled = false
	d.runCacheGC(off)
	if calls != 1 {
		t.Fatalf("disabled pass invoked callback; calls = %d", calls)
	}
	close(d.stop)
	d.runCacheGC(cfg)
	if calls != 1 {
		t.Fatalf("stopped pass invoked callback; calls = %d", calls)
	}
}

func TestCacheGCCallbackCancellationJoinsWatcher(t *testing.T) {
	root := t.TempDir()
	d := &Daemon{dir: filepath.Join(root, dirName), stop: make(chan struct{})}
	started := make(chan struct{})
	cancelled := make(chan struct{})
	finished := make(chan struct{})
	d.onCacheGC = func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		close(cancelled)
	}
	go func() {
		d.runCacheGC(gcTestConfig())
		close(finished)
	}()
	t.Cleanup(func() {
		select {
		case <-d.stop:
		default:
			close(d.stop)
		}
		waitFor(t, "cache GC callback cleanup", func() bool {
			select {
			case <-finished:
				return true
			default:
				return false
			}
		})
	})
	waitFor(t, "cache GC callback start", func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	close(d.stop)
	waitFor(t, "cache GC callback cancellation", func() bool {
		select {
		case <-cancelled:
			return true
		default:
			return false
		}
	})
	waitFor(t, "cache GC callback join", func() bool {
		select {
		case <-finished:
			return true
		default:
			return false
		}
	})
}

// The started daemon runs the pass in the background and Close waits for it.
func TestStartDaemonRunsBackgroundCacheGC(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, dirName)
	oldReview := filepath.Join(root, "proj", "0123abcd", "review-paths", "old.md")
	freshReview := filepath.Join(root, "proj", "0123abcd", "review-paths", "fresh.md")
	for path, age := range map[string]time.Duration{oldReview: gcDays(30), freshReview: time.Hour} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	cfg := DefaultCacheGCConfig()
	cfg.StartDelay = 5 * time.Millisecond
	d, err := StartDaemon(DaemonOptions{Dir: state, Home: t.TempDir(), Version: "0.53.1", noGitBadge: true, CacheGC: &cfg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	waitFor(t, "background cache gc", func() bool { return !gcPresent(oldReview) })
	if !gcPresent(freshReview) {
		t.Fatal("the pass removed a fresh file")
	}
	d.Close()
	select {
	case <-d.gcDone:
	default:
		t.Fatal("Close returned before the cache GC loop ended")
	}

	// Disabled: no loop, nothing collected.
	root2 := t.TempDir()
	keep := filepath.Join(root2, "proj", "0123abcd", "review-paths", "old.md")
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-gcDays(30))
	if err := os.Chtimes(keep, at, at); err != nil {
		t.Fatal(err)
	}
	off := cfg
	off.Enabled = false
	d2, err := StartDaemon(DaemonOptions{Dir: filepath.Join(root2, dirName), Home: t.TempDir(), Version: "0.53.1", noGitBadge: true, CacheGC: &off})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d2.Close)
	if d2.gcDone != nil {
		t.Fatal("a disabled GC started its loop")
	}
	time.Sleep(50 * time.Millisecond)
	if !gcPresent(keep) {
		t.Fatal("a disabled GC removed a file")
	}
}

func TestPruneRegistrationsWithAgesByClosedAtBeforeDirectoryModTime(t *testing.T) {
	dir := t.TempDir()
	now := testNow
	old := now.Add(-RegistryRetention - time.Hour)
	records := map[string]agentRecordEnd{}
	session := func(id string, rec *agentRecordEnd) {
		t.Helper()
		// A registration with no timestamp leaves LastSeen zero.
		if err := WriteRegistration(dir, Registration{ReplyID: id, Project: "/p", Hosted: rec != nil}); err != nil {
			t.Fatal(err)
		}
		if rec != nil {
			records[id] = *rec
		}
		// The wsmeta cutover rewrites permission.json: the directory is fresh.
		if err := os.WriteFile(filepath.Join(SessionDir(dir, id), "permission.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(SessionDir(dir, id), now, now); err != nil {
			t.Fatal(err)
		}
	}
	closedOld := stampFor(old)
	closedRecent := stampFor(now.Add(-time.Hour))
	session("closedold", &agentRecordEnd{Lead: true, ClosedAt: closedOld})
	session("handedold", &agentRecordEnd{Lead: true, HandedOffAt: closedOld})
	session("closedrecent", &agentRecordEnd{Lead: true, ClosedAt: closedRecent})
	// The later stamp ages the session: closed long ago, handed off again recently.
	session("reopened", &agentRecordEnd{Lead: true, ClosedAt: closedOld, HandedOffAt: closedRecent})
	session("garbagestamp", &agentRecordEnd{Lead: true, ClosedAt: "not a time"})
	// No record at all: the directory's own fresh ModTime still rules.
	session("plain", nil)
	// Retained: Pi history, and a session the runner still serves.
	session("closedpi", &agentRecordEnd{Lead: true, Backend: "pi", ClosedAt: closedOld})
	session("openlead", &agentRecordEnd{Lead: true})
	// A retired-pi-history archive beside sessions/ is outside the walk.
	archive := filepath.Join(dir, "retired-pi-history", "closedpi", "agent.json")
	if err := os.MkdirAll(filepath.Dir(archive), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(archive, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Dir(archive), old, old); err != nil {
		t.Fatal(err)
	}

	lookup := func(id string) (agentRecordEnd, bool) {
		rec, ok := records[id]
		return rec, ok
	}
	if n := pruneRegistrationsWith(dir, now, RegistryRetention, lookup, nil, nil); n != 2 {
		t.Fatalf("pruned %d, want closedold and handedold", n)
	}
	for id, want := range map[string]bool{
		"closedold": false, "handedold": false, "closedrecent": true, "reopened": true, "garbagestamp": true,
		"plain": true, "closedpi": true, "openlead": true,
	} {
		if got := gcPresent(SessionDir(dir, id)); got != want {
			t.Errorf("%s present = %v, want %v", id, got, want)
		}
	}
	if !gcPresent(archive) {
		t.Fatal("retired-pi-history was touched")
	}
}

func TestPollPrunesExpiredSessionsOnTheHourlyTick(t *testing.T) {
	dir := t.TempDir()
	project := t.TempDir()
	old := time.Now().Add(-RegistryRetention - 2*time.Hour)
	register(t, dir, "expiredsess", project, old)
	register(t, dir, "freshsess", project, time.Now())
	startIndexedDaemon(t, dir, newFakeSource(), time.Hour, func(o *DaemonOptions) {
		o.sessionPruneEvery = 20 * time.Millisecond
	})
	waitFor(t, "periodic prune", func() bool { return !gcPresent(SessionDir(dir, "expiredsess")) })
	if !gcPresent(SessionDir(dir, "freshsess")) {
		t.Fatal("the periodic prune removed a fresh session")
	}
	// The default tick is hourly: no daemon prunes faster by accident.
	if sessionPruneEveryDefault != time.Hour {
		t.Fatalf("default prune tick = %v", sessionPruneEveryDefault)
	}
}

func TestRunCacheGCScratchRegistryLiveness(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		ended, stale, corrupt, keep bool
	}{
		{"live", false, false, false, true},
		{"ended", true, false, false, false},
		{"stopped", false, true, false, false},
		{"corrupt", false, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			state := filepath.Join(root, dirName)
			id := "scratchsession"
			wsstate.ForgetScratchOccupancy(id)
			t.Cleanup(func() { wsstate.ForgetScratchOccupancy(id) })
			path := filepath.Join(wsstate.ScratchRootDir(root), id)
			gcFile(t, filepath.Join(path, "data"), "hello", gcDays(8))
			gcTouch(t, path, gcDays(8))
			reg := Registration{ReplyID: id, Project: "/elsewhere", HeartbeatAt: stampFor(gcTestNow)}
			if tc.stale {
				reg.HeartbeatAt = stampFor(gcTestNow.Add(-gcDays(1)))
			}
			if tc.ended {
				reg.EndedAt = stampFor(gcTestNow)
			}
			if err := WriteRegistration(state, reg); err != nil {
				t.Fatal(err)
			}
			if tc.corrupt {
				gcFile(t, filepath.Join(SessionDir(state, "broken"), registrationFileName), "{bad", 0)
			}
			d := &Daemon{dir: state, stop: make(chan struct{})}
			d.runCacheGC(gcTestConfig())
			if got := gcPresent(path); got != tc.keep {
				t.Fatalf("present=%v want %v", got, tc.keep)
			}
		})
	}
}

func gcScratchDir(t *testing.T, root, id string, age time.Duration, files ...string) string {
	t.Helper()
	wsstate.ForgetScratchOccupancy(id)
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy(id) })
	dir := filepath.Join(wsstate.ScratchRootDir(root), id)
	if len(files) == 0 {
		files = []string{"data"}
	}
	for _, rel := range files {
		p := gcFile(t, filepath.Join(dir, rel), "x", age)
		for cur := filepath.Dir(p); cur != dir && cur != filepath.Dir(cur); cur = filepath.Dir(cur) {
			gcTouch(t, cur, age)
		}
	}
	gcTouch(t, dir, age)
	return dir
}

func gcWriteExternalRegistration(t *testing.T, state string, reg Registration) {
	t.Helper()
	if reg.SchemaVersion == 0 {
		reg.SchemaVersion = registrationSchemaVersion
	}
	raw, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := RegistrationPath(state, reg.ReplyID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	forgetRegistration(path)
}

func gcWriteCorruptRegistration(t *testing.T, state, id string) {
	t.Helper()
	path := RegistrationPath(state, id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	forgetRegistration(path)
}

func newGCIndex(t *testing.T, state string, ownedLive func(string) bool, listen bool) *Index {
	t.Helper()
	x := NewIndex(IndexOptions{
		Dir:         state,
		Source:      newFakeSource(),
		Now:         func() time.Time { return gcTestNow },
		LabelLookup: func(string) string { return "" },
		OwnedLive:   ownedLive,
	})
	if listen {
		x.registrationReread = func(string) {}
		x.listenRegistrations()
	}
	t.Cleanup(x.Close)
	return x
}

func gcFileIOSiteDeltas(before, after map[string]int64) map[string]int64 {
	deltas := make(map[string]int64)
	for site, count := range after {
		if delta := count - before[site]; strings.HasPrefix(site, "file_io_site:") && delta > 0 {
			deltas[site] = delta
		}
	}
	return deltas
}

func gcRegistrationReadDirDelta(before, after map[string]int64) int64 {
	var n int64
	for site, count := range after {
		if strings.HasPrefix(site, "file_io_site:") && strings.Contains(site, "registry.go") && strings.HasSuffix(site, ":read_dir") {
			n += count - before[site]
		}
	}
	return n
}

func TestRunCacheGCScratchCleanIndexAndChildProtection(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, dirName)
	liveProj := t.TempDir()
	goneProj := filepath.Join(t.TempDir(), "removed-project")

	// Pre-index registrations written before NewIndex/Refresh so x.registrations
	// stays clean for rows dropped by projectRemoved.
	liveBeat := stampFor(gcTestNow)
	staleBeat := stampFor(gcTestNow.Add(-gcDays(1)))
	for _, reg := range []Registration{
		{ReplyID: "indexedlive", Project: liveProj, HeartbeatAt: liveBeat},
		{ReplyID: "indexedended", Project: liveProj, HeartbeatAt: liveBeat, EndedAt: liveBeat},
		{ReplyID: "indexedstale", Project: liveProj, HeartbeatAt: staleBeat},
		{ReplyID: "ownedlive", Project: liveProj, HeartbeatAt: staleBeat},
		{ReplyID: "removedprojlive", Project: goneProj, HeartbeatAt: liveBeat},
		{ReplyID: "removedprojended", Project: goneProj, HeartbeatAt: liveBeat, EndedAt: liveBeat},
		{ReplyID: "parentended", Project: liveProj, HeartbeatAt: liveBeat, EndedAt: liveBeat},
	} {
		if err := WriteRegistration(state, reg); err != nil {
			t.Fatal(err)
		}
	}

	x := newGCIndex(t, state, func(id string) bool {
		return id == "ownedlive" || id == "childowned"
	}, false)
	x.Refresh()
	x.Settle() // Drain initial cold hydration before measuring global file I/O.
	// Failed persistent index deletions do not make registration liveness uncertain.
	x.mu.Lock()
	x.indexDeletes["persisteddelete"] = true
	x.mu.Unlock()
	if !x.scratchIndexClean() {
		t.Fatal("expected clean scratch index with non-empty indexDeletes")
	}

	// Offline/external writes after Refresh without listener notification.
	gcWriteExternalRegistration(t, state, Registration{ReplyID: "extlive", Project: liveProj, HeartbeatAt: liveBeat})
	gcWriteExternalRegistration(t, state, Registration{ReplyID: "extended", Project: liveProj, HeartbeatAt: liveBeat, EndedAt: liveBeat})
	gcWriteExternalRegistration(t, state, Registration{ReplyID: "extstale", Project: liveProj, HeartbeatAt: staleBeat})
	gcWriteExternalRegistration(t, state, Registration{ReplyID: "childextlive", Project: liveProj, HeartbeatAt: liveBeat})
	gcWriteExternalRegistration(t, state, Registration{ReplyID: "childended", Project: liveProj, HeartbeatAt: liveBeat, EndedAt: liveBeat})
	gcWriteCorruptRegistration(t, state, "corruptsess")
	gcWriteCorruptRegistration(t, state, "childcorrupt")
	// Unrelated corrupt session with no scratch entry must not block deleting other scratch dirs.
	gcWriteCorruptRegistration(t, state, "unrelatedcorrupt")

	wantKeep := map[string]bool{
		gcScratchDir(t, root, "indexedlive", gcDays(8)):                                        true,
		gcScratchDir(t, root, "indexedended", gcDays(8)):                                       false,
		gcScratchDir(t, root, "indexedstale", gcDays(8)):                                       false,
		gcScratchDir(t, root, "ownedlive", gcDays(8)):                                          true,
		gcScratchDir(t, root, "removedprojlive", gcDays(8)):                                    true,
		gcScratchDir(t, root, "removedprojended", gcDays(8)):                                   false,
		gcScratchDir(t, root, "extlive", gcDays(8)):                                            true,
		gcScratchDir(t, root, "extended", gcDays(8)):                                           false,
		gcScratchDir(t, root, "extstale", gcDays(8)):                                           false,
		gcScratchDir(t, root, "corruptsess", gcDays(8)):                                        true,
		gcScratchDir(t, root, "unregistered", gcDays(8)):                                       false,
		gcScratchDir(t, root, "parentended", gcDays(8), "agents/childowned/note.txt"):          true,
		gcScratchDir(t, root, "parentext", gcDays(8), "agents/childextlive/note.txt"):          true,
		gcScratchDir(t, root, "parentcorruptchild", gcDays(8), "agents/childcorrupt/note.txt"): true,
		gcScratchDir(t, root, "parentdeadchild", gcDays(8), "agents/childended/note.txt"):      false,
	}

	d := &Daemon{dir: state, index: x, stop: make(chan struct{})}
	if !d.index.scratchIndexClean() {
		t.Fatal("expected clean scratch index before runCacheGC")
	}

	before := wsstate.FileIOCounters()
	d.runCacheGC(gcTestConfig())
	after := wsstate.FileIOCounters()

	if delta := gcRegistrationReadDirDelta(before, after); delta != 0 {
		t.Fatalf("clean GCScratch triggered full registry read_dir=%d, want 0; file I/O site deltas: %v", delta, gcFileIOSiteDeltas(before, after))
	}
	for path, want := range wantKeep {
		if got := gcPresent(path); got != want {
			t.Errorf("%s present = %v, want %v", filepath.Base(path), got, want)
		}
	}
}

func TestRunCacheGCScratchCleanIndexZeroScanFileOps(t *testing.T) {
	t.Run("ram_indexed_only", func(t *testing.T) {
		root := t.TempDir()
		state := filepath.Join(root, dirName)
		proj := t.TempDir()
		liveBeat := stampFor(gcTestNow)

		for _, reg := range []Registration{
			{ReplyID: "indexedlive", Project: proj, HeartbeatAt: liveBeat},
			{ReplyID: "indexedended", Project: proj, HeartbeatAt: liveBeat, EndedAt: liveBeat},
			{ReplyID: "extra0", Project: proj, HeartbeatAt: liveBeat},
			{ReplyID: "extra1", Project: proj, HeartbeatAt: liveBeat},
			{ReplyID: "extra2", Project: proj, HeartbeatAt: liveBeat, EndedAt: liveBeat},
		} {
			if err := WriteRegistration(state, reg); err != nil {
				t.Fatal(err)
			}
		}

		x := newGCIndex(t, state, nil, false)
		x.Refresh()
		x.Settle() // Drain initial cold hydration before measuring global file I/O.
		x.mu.Lock()
		x.indexDeletes["staleindexrow"] = true
		x.mu.Unlock()
		gcWriteCorruptRegistration(t, state, "unrelatedcorrupt")

		liveScratch := gcScratchDir(t, root, "indexedlive", gcDays(8))
		endedScratch := gcScratchDir(t, root, "indexedended", gcDays(8))

		d := &Daemon{dir: state, index: x, stop: make(chan struct{})}
		if !d.index.scratchIndexClean() {
			t.Fatal("expected clean scratch index")
		}

		before := wsstate.FileIOCounters()
		d.runCacheGC(gcTestConfig())
		after := wsstate.FileIOCounters()

		for _, metric := range []string{"file_io_read_dir", "file_io_read_file", "file_io_stat", "file_io_total"} {
			if delta := after[metric] - before[metric]; delta != 0 {
				t.Fatalf("%s delta = %d, want 0 on RAM-indexed clean GCScratch pass; file I/O site deltas: %v", metric, delta, gcFileIOSiteDeltas(before, after))
			}
		}
		if !gcPresent(liveScratch) {
			t.Fatal("RAM-indexed live scratch was removed")
		}
		if gcPresent(endedScratch) {
			t.Fatal("RAM-indexed ended scratch survived")
		}
	})

	t.Run("gc_projects_no_dead_worktree_zero_scan", func(t *testing.T) {
		root := t.TempDir()
		state := filepath.Join(root, dirName)
		liveWorktree := t.TempDir()
		key := "0123abcd@00000001"
		wtCache := filepath.Join(root, "proj", key)
		gcWorktreeJSON(t, wtCache, key, liveWorktree, gcDays(40))
		agedReview := gcFile(t, filepath.Join(wtCache, "review-paths", "old.md"), "x", gcDays(20))
		gcTouch(t, wtCache, gcDays(40))

		if err := WriteRegistration(state, Registration{ReplyID: "indexedlive", Project: liveWorktree, HeartbeatAt: stampFor(gcTestNow)}); err != nil {
			t.Fatal(err)
		}
		x := newGCIndex(t, state, nil, false)
		x.Refresh()
		x.Settle() // Drain initial cold hydration before measuring global file I/O.
		d := &Daemon{dir: state, index: x, stop: make(chan struct{})}

		before := wsstate.FileIOCounters()
		d.runCacheGC(gcTestConfig())
		after := wsstate.FileIOCounters()

		if delta := after["file_io_total"] - before["file_io_total"]; delta != 0 {
			t.Fatalf("file_io_total delta = %d, want 0 when no dead worktree triggers SessionActive; file I/O site deltas: %v", delta, gcFileIOSiteDeltas(before, after))
		}
		if gcPresent(agedReview) {
			t.Fatal("aged review-paths entry survived")
		}
		if !gcPresent(wtCache) {
			t.Fatal("live worktree cache was removed")
		}
	})

	t.Run("gc_projects_lazy_dead_worktree_protects_removed_project_session", func(t *testing.T) {
		root := t.TempDir()
		state := filepath.Join(root, dirName)
		goneWorktree := filepath.Join(t.TempDir(), "deleted-worktree")
		key := "0123abcd@00000002"
		deadCache := filepath.Join(root, "proj", key)
		gcFile(t, filepath.Join(deadCache, "state.sqlite"), "x", gcDays(40))
		gcWorktreeJSON(t, deadCache, key, goneWorktree, gcDays(40))
		gcTouch(t, deadCache, gcDays(40))

		// Index drops this row on Refresh due to projectRemoved, so only lazy
		// GCProjects SessionActive disk readRegistrations sees it.
		if err := WriteRegistration(state, Registration{ReplyID: "namedremoved", Project: goneWorktree, HeartbeatAt: stampFor(gcTestNow)}); err != nil {
			t.Fatal(err)
		}
		x := newGCIndex(t, state, nil, false)
		x.Refresh()
		if _, ok := x.Registration("namedremoved"); ok {
			t.Fatal("expected removed-project session to be omitted from RAM index")
		}
		d := &Daemon{dir: state, index: x, stop: make(chan struct{})}
		if !d.index.scratchIndexClean() {
			t.Fatal("expected clean scratch index")
		}

		before := wsstate.FileIOCounters()
		d.runCacheGC(gcTestConfig())
		after := wsstate.FileIOCounters()

		if delta := gcRegistrationReadDirDelta(before, after); delta != 1 {
			t.Fatalf("lazy GCProjects dead-worktree read_dir delta = %d, want 1; file I/O site deltas: %v", delta, gcFileIOSiteDeltas(before, after))
		}
		if !gcPresent(deadCache) {
			t.Fatal("dead worktree named by removed-project session was deleted")
		}
	})
}

func TestRunCacheGCScratchUncleanIndexFallbacks(t *testing.T) {
	liveBeat := stampFor(gcTestNow)

	for _, tc := range []struct {
		name    string
		corrupt bool
	}{
		{"nil_clean_registry", false},
		{"nil_corrupt_registry", true},
		{"unloaded_clean_registry", false},
		{"unloaded_corrupt_registry", true},
		{"read_errors_corrupt_registry", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			state := filepath.Join(root, dirName)
			proj := t.TempDir()

			if err := WriteRegistration(state, Registration{ReplyID: "livesess", Project: proj, HeartbeatAt: liveBeat}); err != nil {
				t.Fatal(err)
			}
			if tc.corrupt {
				gcWriteCorruptRegistration(t, state, "brokensess")
			}

			liveScratch := gcScratchDir(t, root, "livesess", gcDays(8))
			expiredScratch := gcScratchDir(t, root, "unregistered", gcDays(8))

			var idx *Index
			switch {
			case strings.HasPrefix(tc.name, "unloaded_"):
				idx = newGCIndex(t, state, nil, false)
			case strings.HasPrefix(tc.name, "read_errors_"):
				idx = newGCIndex(t, state, nil, false)
				idx.Refresh()
				if !idx.Loaded() {
					t.Fatal("expected loaded index with readErrors")
				}
			}
			d := &Daemon{dir: state, index: idx, stop: make(chan struct{})}
			if d.index.scratchIndexClean() {
				t.Fatal("expected unclean/nil scratch index")
			}

			before := wsstate.FileIOCounters()
			d.runCacheGC(gcTestConfig())
			after := wsstate.FileIOCounters()

			if delta := gcRegistrationReadDirDelta(before, after); delta != 1 {
				t.Fatalf("fallback read_dir delta = %d, want 1", delta)
			}
			if !gcPresent(liveScratch) {
				t.Fatal("live scratch removed in fallback pass")
			}
			if got := gcPresent(expiredScratch); got != tc.corrupt {
				t.Fatalf("unregistered scratch present = %v, want %v (corrupt=%v)", got, tc.corrupt, tc.corrupt)
			}
		})
	}

	for _, withCorrupt := range []bool{false, true} {
		name := "pending_registration_clean_disk"
		if withCorrupt {
			name = "pending_registration_corrupt_disk"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			state := filepath.Join(root, dirName)
			proj := t.TempDir()

			if err := WriteRegistration(state, Registration{ReplyID: "initialsess", Project: proj, HeartbeatAt: liveBeat}); err != nil {
				t.Fatal(err)
			}
			x := newGCIndex(t, state, nil, true)
			x.Refresh()
			if !x.scratchIndexClean() {
				t.Fatal("expected clean scratch index after initial Refresh")
			}

			// Notified write whose async reread is held leaves registrations[id]
			// pending with state.removed == nil && sessions[id] == nil.
			if err := WriteRegistration(state, Registration{ReplyID: "pendinglive", Project: proj, HeartbeatAt: liveBeat}); err != nil {
				t.Fatal(err)
			}
			if withCorrupt {
				gcWriteCorruptRegistration(t, state, "brokensess")
			}
			if x.scratchIndexClean() {
				t.Fatal("expected pending registration to make scratchIndexClean false")
			}

			pendingScratch := gcScratchDir(t, root, "pendinglive", gcDays(8))
			expiredScratch := gcScratchDir(t, root, "unregistered", gcDays(8))
			d := &Daemon{dir: state, index: x, stop: make(chan struct{})}

			before := wsstate.FileIOCounters()
			d.runCacheGC(gcTestConfig())
			after := wsstate.FileIOCounters()

			if delta := gcRegistrationReadDirDelta(before, after); delta != 1 {
				t.Fatalf("pending-registration fallback read_dir delta = %d, want 1", delta)
			}
			if !gcPresent(pendingScratch) {
				t.Fatal("pending live scratch was removed")
			}
			if got := gcPresent(expiredScratch); got != withCorrupt {
				t.Fatalf("unregistered scratch present = %v, want %v (withCorrupt=%v)", got, withCorrupt, withCorrupt)
			}

			if !withCorrupt {
				x.RefreshSession("pendinglive")
				if !x.scratchIndexClean() {
					t.Fatal("expected scratchIndexClean true once pending registration settled")
				}
			}
		})
	}
}
