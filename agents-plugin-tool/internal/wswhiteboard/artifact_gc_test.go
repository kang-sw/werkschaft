// Tests for directory-level whiteboard artifact retention.
package wswhiteboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func agedAt(t *testing.T, path string, age time.Duration) {
	t.Helper()
	at := gcNow.Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func writeAged(t *testing.T, root, rel, content string, age time.Duration) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	agedAt(t, path, age)
	return path
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// migratedBoard imports a legacy folder into a board DB (writing the schema-3
// sentinel), adds a legacy mockup snapshot and closes it.
func migratedBoard(t *testing.T, dir string) {
	t.Helper()
	makeLegacyBoard(t, dir, boardDBFixture())
	board, err := OpenBoardDB(dir, nil, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	writeAged(t, dir, "_mockups/e1.zip", "zip", 0)
}

func ageBoardDB(t *testing.T, dir string, age time.Duration) {
	t.Helper()
	// Migration age is the schema-3 sentinel's; the DB files age with it.
	for _, name := range []string{boardDBName, boardDBName + "-wal", boardDBName + "-shm", "pending.json"} {
		if exists(filepath.Join(dir, name)) {
			agedAt(t, filepath.Join(dir, name), age)
		}
	}
}

func TestArtifactGCLegacyFilesAfterFourteenDaysKeepSentinel(t *testing.T) {
	root := t.TempDir()
	old, young, noSentinel, legacyOnly := filepath.Join(root, "old"), filepath.Join(root, "young"), filepath.Join(root, "nosentinel"), filepath.Join(root, "legacyonly")
	migratedBoard(t, old)
	migratedBoard(t, young)
	migratedBoard(t, noSentinel)
	makeLegacyBoard(t, legacyOnly, boardDBFixture())
	// A DB file without the schema-3 sentinel is not a completed migration.
	if err := os.Remove(filepath.Join(noSentinel, "pending.json")); err != nil {
		t.Fatal(err)
	}
	ageBoardDB(t, old, 15*day)
	ageBoardDB(t, young, 13*day)
	ageBoardDB(t, noSentinel, 40*day)
	agedAt(t, filepath.Join(legacyOnly, "meta.json"), 40*day)

	res := SweepArtifacts(root, ArtifactGCOptions{Now: gcClock(), Live: map[string]bool{"old": true, "young": true, "nosentinel": true, "legacyonly": true}, LiveKnown: true})
	if res.LegacyBoards != 1 {
		t.Fatalf("legacy boards swept = %d, want 1", res.LegacyBoards)
	}
	for _, name := range []string{"meta.json", "committed.json", "t1", "_mockups"} {
		if exists(filepath.Join(old, name)) {
			t.Errorf("old migrated board kept legacy %s", name)
		}
		for _, board := range []string{young, noSentinel, legacyOnly} {
			if name == "_mockups" && board == legacyOnly {
				continue
			}
			if !exists(filepath.Join(board, name)) {
				t.Errorf("%s lost %s", filepath.Base(board), name)
			}
		}
	}
	// pending.json (schema 3) and the DB survive, so a pre-DB binary stays blocked.
	has, err := boardHasSentinel(old)
	if err != nil || !has {
		t.Fatalf("sentinel after sweep = %v, %v", has, err)
	}
	if _, err := (FolderStore{Dir: old}).Open(nil); err == nil || !strings.Contains(err.Error(), "newer schema_version 3") {
		t.Fatalf("old folder reader not refused after legacy cleanup: %v", err)
	}
	// The board itself reopens from the DB alone.
	re, err := OpenBoardDB(old, nil, BoardDBOptions{})
	if err != nil {
		t.Fatalf("reopen after legacy cleanup: %v", err)
	}
	defer re.Close()
	if st := re.State(); len(st.Topics) != 1 || st.Topics[0].Name != "work" {
		t.Fatalf("reopened board lost its state: %s", folderJSON(st))
	}
	// A second sweep has nothing left to do.
	if res := SweepArtifacts(root, ArtifactGCOptions{Now: gcClock()}); res.LegacyBoards != 0 {
		t.Fatalf("second sweep removed again: %+v", res)
	}
}

func TestArtifactGCBackupsKeepTwoAndFourteenDays(t *testing.T) {
	root := t.TempDir()
	mk := func(name string, age time.Duration) string {
		return writeAged(t, root, name+"/meta.json", "{}", age)
	}
	// Board "abc": ranks newest first F E D C B A.
	for name, age := range map[string]time.Duration{
		"abc.bak-261101_1000":    20 * day,
		"abc.bak-261120_1000":    9 * day,
		"abc.bak-261125_1000":    4 * day,
		"abc.backup-261127_1000": 2 * day,
		"abc.bak-261128_1200":    12 * time.Hour,
		"abc.bak-261128_2300":    time.Hour,
	} {
		agedAt(t, filepath.Dir(mk(name, age)), age)
	}
	// Board "grace": a third backup younger than 24h is protected.
	for name, age := range map[string]time.Duration{"grace.bak-1": time.Hour, "grace.bak-2": 2 * time.Hour, "grace.bak-3": 3 * time.Hour} {
		agedAt(t, filepath.Dir(mk(name, age)), age)
	}
	// Board "solo": one backup, but older than 14 days even though it is newest.
	agedAt(t, filepath.Dir(mk("solo.bak-1", 15*day)), 15*day)
	// A board folder and a non-backup lookalike are not backups.
	writeAged(t, root, "abc/pending.json", `{"schema_version":3}`, 90*day)
	agedAt(t, filepath.Join(root, "abc"), 90*day)
	writeAged(t, root, "shots/a.png", "png", 90*day)
	writeAged(t, root, "abc.bakery/x", "x", 90*day)

	res := SweepArtifacts(root, ArtifactGCOptions{Now: gcClock(), Live: map[string]bool{"abc": true}, LiveKnown: true})
	if res.Backups != 5 { // abc: D C B A, solo: 1
		t.Fatalf("backups removed = %d, want 5", res.Backups)
	}
	for name, want := range map[string]bool{
		"abc.bak-261101_1000": false, "abc.bak-261120_1000": false, "abc.bak-261125_1000": false, "abc.backup-261127_1000": false,
		"abc.bak-261128_1200": true, "abc.bak-261128_2300": true,
		"grace.bak-1": true, "grace.bak-2": true, "grace.bak-3": true, "solo.bak-1": false,
		"abc": true, "shots": true, "abc.bakery": true,
	} {
		if got := exists(filepath.Join(root, name)); got != want {
			t.Errorf("%s exists = %v, want %v", name, got, want)
		}
	}
}

func TestArtifactGCRetiredBoardsAfterThirtyDays(t *testing.T) {
	root := t.TempDir()
	board := func(name string, age time.Duration) {
		dir := filepath.Join(root, name)
		writeAged(t, dir, boardDBName, "db", age)
		writeAged(t, dir, "pending.json", `{"schema_version":3}`, age)
		writeAged(t, dir, "t1/topic.json", "{}", age)
		agedAt(t, filepath.Join(dir, "t1"), age)
		agedAt(t, dir, age)
	}
	board("live", 60*day)     // session still registered
	board("held", 60*day)     // open in this process
	board("young", 10*day)    // not touched for under 30 days
	board("retired", 31*day)  // gone and idle: removed
	board("walfresh", 60*day) // old DB, recent WAL: still being written
	writeAged(t, root, "walfresh/"+boardDBName+"-wal", "wal", time.Hour)
	// Not boards: no authority files.
	writeAged(t, root, "shots/a.png", "png", 90*day)
	agedAt(t, filepath.Join(root, "shots"), 90*day)
	writeAged(t, root, "embedfolder/index.html", "page", 90*day)
	agedAt(t, filepath.Join(root, "embedfolder"), 90*day)
	// Not a reply id shape.
	board("Not-A-Reply-ID", 90*day)

	opts := ArtifactGCOptions{
		Now: gcClock(), Live: map[string]bool{"live": true}, LiveKnown: true,
		Held: func(dir string) bool { return filepath.Base(dir) == "held" },
	}
	res := SweepArtifacts(root, opts)
	if res.RetiredBoards != 1 {
		t.Fatalf("retired boards removed = %d, want 1", res.RetiredBoards)
	}
	for name, want := range map[string]bool{
		"live": true, "held": true, "young": true, "retired": false, "walfresh": true,
		"shots": true, "embedfolder": true, "Not-A-Reply-ID": true,
	} {
		if got := exists(filepath.Join(root, name)); got != want {
			t.Errorf("%s exists = %v, want %v", name, got, want)
		}
	}
	if !exists(filepath.Join(root, "shots", "a.png")) || !exists(filepath.Join(root, "embedfolder", "index.html")) {
		t.Fatal("non-board folder content changed")
	}

	// Unknown session liveness never removes a board.
	board("retired2", 90*day)
	opts.LiveKnown = false
	if res := SweepArtifacts(root, opts); res.RetiredBoards != 0 || !exists(filepath.Join(root, "retired2")) {
		t.Fatalf("removed a board with unknown liveness: %+v", res)
	}
}

// An empty or unknown live-session set is no proof that a session is gone, so
// it never authorizes removing a retired board.
func TestArtifactGCRetiredBoardNeedsNonEmptyKnownLiveSet(t *testing.T) {
	root := t.TempDir()
	board := func(name string) string {
		dir := filepath.Join(root, name)
		writeAged(t, dir, boardDBName, "db", 90*day)
		writeAged(t, dir, "pending.json", `{"schema_version":3}`, 90*day)
		agedAt(t, dir, 90*day)
		return dir
	}
	orphan := board("orphan")
	for name, opts := range map[string]ArtifactGCOptions{
		"known but empty": {Now: gcClock(), Live: map[string]bool{}, LiveKnown: true},
		"nil set":         {Now: gcClock(), LiveKnown: true},
		"unknown":         {Now: gcClock(), Live: map[string]bool{"other": true}},
	} {
		if res := SweepArtifacts(root, opts); res.RetiredBoards != 0 || !exists(orphan) {
			t.Fatalf("%s: removed a board without proof its session is gone: %+v", name, res)
		}
	}
	if res := SweepArtifacts(root, ArtifactGCOptions{Now: gcClock(), Live: map[string]bool{"other": true}, LiveKnown: true}); res.RetiredBoards != 1 || exists(orphan) {
		t.Fatalf("a known non-empty live set did not retire the orphan: %+v", res)
	}
}

func TestArtifactGCLegacyFilesUseSentinelAgeAndSweepOpenBoards(t *testing.T) {
	root := t.TempDir()
	active, young := filepath.Join(root, "active"), filepath.Join(root, "young")
	migratedBoard(t, active)
	migratedBoard(t, young)
	// A board in daily use: DB and WAL are fresh, the migration is old.
	ageBoardDB(t, active, 15*day)
	agedAt(t, filepath.Join(active, boardDBName), 0)
	// An old DB does not make a recent migration old.
	ageBoardDB(t, young, 40*day)
	agedAt(t, filepath.Join(young, "pending.json"), day)

	res := SweepArtifacts(root, ArtifactGCOptions{
		Now: gcClock(), Live: map[string]bool{"active": true, "young": true}, LiveKnown: true,
		Held: func(dir string) bool { return filepath.Base(dir) == "active" }, // open in this process
	})
	if res.LegacyBoards != 1 {
		t.Fatalf("legacy boards swept = %d, want 1", res.LegacyBoards)
	}
	for _, name := range []string{"meta.json", "committed.json", "t1", "_mockups"} {
		if exists(filepath.Join(active, name)) {
			t.Errorf("open migrated board kept legacy %s", name)
		}
		if !exists(filepath.Join(young, name)) {
			t.Errorf("recently migrated board lost %s", name)
		}
	}
	for _, name := range []string{boardDBName, "pending.json"} {
		if !exists(filepath.Join(active, name)) {
			t.Errorf("sweep removed %s of an open board", name)
		}
	}
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// The sweep never follows or deletes through a symlink (or, on Windows, a
// junction, which Go reports as irregular).
func TestArtifactGCSkipsSymlinksAndIrregularEntries(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeAged(t, outside, "keep.txt", "outside", 90*day)

	// A backup entry that is a symlink to a folder elsewhere.
	symlinkOrSkip(t, outside, filepath.Join(root, "abc.bak-1"))
	// A backup folder holding a symlink anywhere inside.
	writeAged(t, root, "abc.bak-2/meta.json", "{}", 90*day)
	symlinkOrSkip(t, outside, filepath.Join(root, "abc.bak-2", "link"))
	agedAt(t, filepath.Join(root, "abc.bak-2"), 90*day)
	// A retired board with a symlink child.
	retired := filepath.Join(root, "retired")
	writeAged(t, retired, boardDBName, "db", 90*day)
	writeAged(t, retired, "pending.json", `{"schema_version":3}`, 90*day)
	symlinkOrSkip(t, outside, filepath.Join(retired, "t1"))
	agedAt(t, retired, 90*day)
	// A board whose legacy children are symlinks, or hold one.
	legacy := filepath.Join(root, "legacy")
	migratedBoard(t, legacy)
	if err := os.RemoveAll(filepath.Join(legacy, "_mockups")); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, outside, filepath.Join(legacy, "_mockups"))
	symlinkOrSkip(t, outside, filepath.Join(legacy, "t1", "nested-link"))
	ageBoardDB(t, legacy, 40*day)
	// A board directory that is itself a symlink to a real retired board.
	real := filepath.Join(outside, "realboard")
	writeAged(t, real, boardDBName, "db", 90*day)
	writeAged(t, real, "pending.json", `{"schema_version":3}`, 90*day)
	agedAt(t, real, 90*day)
	symlinkOrSkip(t, real, filepath.Join(root, "linkedboard"))

	res := SweepArtifacts(root, ArtifactGCOptions{Now: gcClock(), Live: map[string]bool{"other": true}, LiveKnown: true})
	if res.Backups != 0 || res.RetiredBoards != 0 {
		t.Fatalf("swept through a link: %+v", res)
	}
	for _, path := range []string{
		filepath.Join(root, "abc.bak-1"), filepath.Join(root, "abc.bak-2", "meta.json"), filepath.Join(retired, "pending.json"),
		filepath.Join(retired, boardDBName), filepath.Join(legacy, "_mockups"), filepath.Join(legacy, "t1", "nested-link"),
		filepath.Join(outside, "keep.txt"), filepath.Join(real, boardDBName), filepath.Join(root, "linkedboard"),
	} {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("%s was removed: %v", path, err)
		}
	}
	if exists(filepath.Join(legacy, "meta.json")) {
		t.Error("the plain legacy file beside the links was left behind")
	}
	if !exists(filepath.Join(legacy, "t1")) {
		t.Error("a legacy folder holding a link must be left whole, not half-removed")
	}
}

// The retired-board removal runs under the store's exclusive guard, only after
// a re-check, and a guard that refuses (the board was admitted) removes nothing.
func TestArtifactGCRetiredBoardRemovalIsGuarded(t *testing.T) {
	root := t.TempDir()
	mk := func(name string) string {
		dir := filepath.Join(root, name)
		writeAged(t, dir, boardDBName, "db", 90*day)
		writeAged(t, dir, "pending.json", `{"schema_version":3}`, 90*day)
		agedAt(t, dir, 90*day)
		return dir
	}
	refused, allowed := mk("refused"), mk("allowed")
	var guarded []string
	res := SweepArtifacts(root, ArtifactGCOptions{
		Now: gcClock(), Live: map[string]bool{"other": true}, LiveKnown: true,
		Exclusive: func(dir string, fn func() error) (bool, error) {
			guarded = append(guarded, filepath.Base(dir))
			if filepath.Base(dir) == "refused" {
				return false, nil // admitted by a caller meanwhile
			}
			return true, fn()
		},
	})
	if res.RetiredBoards != 1 || !exists(refused) || exists(allowed) {
		t.Fatalf("guarded sweep = %+v refused-exists=%v allowed-exists=%v", res, exists(refused), exists(allowed))
	}
	if len(guarded) != 2 {
		t.Fatalf("guard consulted for %v, want both retired boards", guarded)
	}
}

// A database that cannot be removed (open or sharing-locked on Windows) aborts
// the removal before anything else goes, so pending.json - the schema-3
// sentinel - never outlives its database stripped from a half-deleted board.
func TestArtifactGCRetiredBoardRemovalAbortsBeforeSentinelWhenDBStays(t *testing.T) {
	board := filepath.Join(t.TempDir(), "retired")
	writeAged(t, board, "pending.json", `{"schema_version":3}`, 90*day)
	writeAged(t, board, "meta.json", "{}", 90*day)
	writeAged(t, board, "t1/topic.json", "{}", 90*day)
	// A non-empty directory under the database name cannot be os.Remove'd.
	writeAged(t, board, boardDBName+"/pin", "x", 90*day)

	removed, err := removeRetiredBoard(board)
	if err == nil || removed {
		t.Fatalf("removal of a board whose database stays = %v, %v", removed, err)
	}
	for _, name := range []string{"pending.json", "meta.json", "t1/topic.json", boardDBName + "/pin"} {
		if !exists(filepath.Join(board, name)) {
			t.Errorf("%s was removed although the database stayed", name)
		}
	}
	// With the database gone the rest follows, pending.json last.
	if err := os.RemoveAll(filepath.Join(board, boardDBName)); err != nil {
		t.Fatal(err)
	}
	writeAged(t, board, boardDBName, "db", 90*day)
	if removed, err := removeRetiredBoard(board); err != nil || !removed || exists(board) {
		t.Fatalf("removal = %v, %v, exists=%v", removed, err, exists(board))
	}
}

func TestArtifactGCBackupBoardIDShape(t *testing.T) {
	for name, want := range map[string]string{
		"abc.bak-261101_1000": "abc", "abc.backup-1": "abc", "abc.bak-": "", "abc.backup-": "",
		"Not-An-ID.bak-1": "", ".bak-1": "", "abc.bak": "", "abc.bakery": "",
	} {
		id, ok := backupBoardID(name)
		if id != want || ok != (want != "") {
			t.Errorf("backupBoardID(%q) = %q, %v; want %q", name, id, ok, want)
		}
	}
}

func TestArtifactGCMigrateStagingBoardID(t *testing.T) {
	for name, want := range map[string]string{
		".abc.migrate-123": "abc", ".a1.migrate-x": "a1",
		".abc.migrate-": "", "abc.migrate-x": "", "..abc.migrate-x": "",
		".ABC.migrate-x": "", ".a-b.migrate-x": "", ".migrate-x": "",
		"." + strings.Repeat("a", 65) + ".migrate-x": "",
	} {
		id, ok := migrateStagingBoardID(name)
		if id != want || ok != (want != "") {
			t.Errorf("migrateStagingBoardID(%q) = %q, %v; want %q", name, id, ok, want)
		}
		if ok {
			if retiredBoardID.MatchString(name) {
				t.Errorf("staging %q matches board rule", name)
			}
			if _, backup := backupBoardID(name); backup {
				t.Errorf("staging %q matches backup rule", name)
			}
		}
	}
}

func TestArtifactGCStaleMigrationStaging(t *testing.T) {
	root := t.TempDir()
	for name, age := range map[string]time.Duration{
		".old.migrate-1":    MigrateStagingMaxAge,
		".young.migrate-1":  MigrateStagingMaxAge - time.Second,
		".held.migrate-1":   90 * day,
		".nested.migrate-1": 90 * day,
	} {
		writeAged(t, root, name+"/"+boardDBName, "db", age)
		writeAged(t, root, name+"/pending.json", `{"schema_version":3}`, age)
		writeAged(t, root, name+"/meta.json", "{}", age)
		agedAt(t, filepath.Join(root, name), age)
	}
	outside := t.TempDir()
	writeAged(t, outside, "keep", "outside", 90*day)
	symlinkOrSkip(t, outside, filepath.Join(root, ".linked.migrate-1"))
	symlinkOrSkip(t, outside, filepath.Join(root, ".nested.migrate-1", "link"))
	agedAt(t, filepath.Join(root, ".nested.migrate-1"), 90*day)
	res := SweepArtifacts(root, ArtifactGCOptions{
		Now: gcClock(), LiveKnown: true, Live: map[string]bool{"live": true},
		Held: func(dir string) bool { return dir == filepath.Join(root, "held") },
		Exclusive: func(string, func() error) (bool, error) {
			t.Fatal("staging entered board retirement")
			return false, nil
		},
	})
	if res.StaleStaging != 1 || res.Backups != 0 || res.RetiredBoards != 0 || res.LegacyBoards != 0 {
		t.Fatalf("staging sweep = %+v", res)
	}
	for name, want := range map[string]bool{
		".old.migrate-1": false, ".young.migrate-1": true, ".held.migrate-1": true,
		".linked.migrate-1": true, ".nested.migrate-1": true,
	} {
		if got := exists(filepath.Join(root, name)); got != want {
			t.Errorf("%s exists = %v, want %v", name, got, want)
		}
	}
	if !exists(filepath.Join(outside, "keep")) || !exists(filepath.Join(root, ".held.migrate-1", "meta.json")) {
		t.Fatal("staging sweep touched held or external data")
	}
}
