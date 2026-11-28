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
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if exists(filepath.Join(dir, boardDBName+suffix)) {
			agedAt(t, filepath.Join(dir, boardDBName+suffix), age)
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
