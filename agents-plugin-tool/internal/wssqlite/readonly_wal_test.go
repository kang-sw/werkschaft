package wssqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func readonlyWALSnapshotTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		desc := info.Mode().String() + " " + fmt.Sprint(info.Size())
		if info.Mode().IsRegular() {
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			desc += " " + hex.EncodeToString(sum[:])
		}
		out[filepath.ToSlash(rel)] = desc
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func createReadonlyWALStore(t *testing.T, dir string) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(dir, "fixture.sqlite")
	db, err := sql.Open("sqlite", FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	for _, stmt := range []string{
		`PRAGMA busy_timeout=100`,
		`PRAGMA locking_mode=EXCLUSIVE`,
		`PRAGMA journal_mode=WAL`,
		`PRAGMA wal_autocheckpoint=0`,
		`CREATE TABLE kv (k TEXT PRIMARY KEY, v TEXT NOT NULL)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	for _, row := range [][2]string{{"alpha", "one"}, {"beta", "two"}} {
		if _, err := tx.Exec(`INSERT INTO kv(k, v) VALUES(?, ?)`, row[0], row[1]); err != nil {
			_ = tx.Rollback()
			_ = db.Close()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE kv SET v = 'three' WHERE k = 'alpha'`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	return db, path
}

func writeReadonlyWALFixture(t *testing.T) (dir, dbPath string, dbBytes, walBytes []byte) {
	t.Helper()
	liveDir := t.TempDir()
	db, path := createReadonlyWALStore(t, liveDir)
	if _, err := os.Stat(path + "-shm"); !errors.Is(err, fs.ErrNotExist) {
		_ = db.Close()
		t.Fatalf("EXCLUSIVE WAL unexpectedly has -shm: %v", err)
	}
	var err error
	dbBytes, err = os.ReadFile(path)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	walBytes, err = os.ReadFile(path + "-wal")
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if len(walBytes) <= walHeaderSize+walFrameHeaderSize {
		_ = db.Close()
		t.Fatalf("live WAL is not uncheckpointed: %d bytes", len(walBytes))
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	dbPath = filepath.Join(dir, "fixture.sqlite")
	if err := os.WriteFile(dbPath, dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath+"-wal", walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, dbPath, dbBytes, walBytes
}

func writeReadonlyWALFiles(t *testing.T, dbBytes, walBytes []byte) (string, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "fixture.sqlite")
	if err := os.WriteFile(dbPath, dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath+"-wal", walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, dbPath
}

func createReadonlyWALSharedStore(t *testing.T, dir string) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(dir, "fixture.sqlite")
	db, err := sql.Open("sqlite", FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	for _, stmt := range []string{
		`PRAGMA busy_timeout=100`,
		`PRAGMA journal_mode=WAL`,
		`PRAGMA wal_autocheckpoint=0`,
		`CREATE TABLE kv (k TEXT PRIMARY KEY, v TEXT NOT NULL)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
	}
	for i := 0; i < 8; i++ {
		if _, err := db.Exec(`INSERT INTO kv(k, v) VALUES(?, ?)`, fmt.Sprintf("k%d", i), "before"); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE kv SET v = 'after' WHERE k = 'k0'`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	return db, path
}

func readonlyWALFrameSalts(t *testing.T, wal []byte) (headerSalt [8]byte, tailStale bool) {
	t.Helper()
	if len(wal) < walHeaderSize {
		t.Fatal("WAL header truncated")
	}
	copy(headerSalt[:], wal[16:24])
	pageSize := binary.BigEndian.Uint32(wal[8:12])
	frameSize := walFrameHeaderSize + int(pageSize)
	if (len(wal)-walHeaderSize)%frameSize != 0 {
		t.Fatalf("WAL size %d is not frame aligned", len(wal))
	}
	for off := walHeaderSize; off < len(wal); off += frameSize {
		if string(wal[off+8:off+16]) != string(headerSalt[:]) {
			return headerSalt, true
		}
	}
	return headerSalt, false
}

func rewriteReadonlyWALWithPendingDuplicates(t *testing.T, wal []byte, duplicates int, commit bool) []byte {
	t.Helper()
	pageSize := binary.BigEndian.Uint32(wal[8:12])
	frameSize := walFrameHeaderSize + int(pageSize)
	count := (len(wal) - walHeaderSize) / frameSize
	if count < 1 {
		t.Fatal("fixture WAL has no frames")
	}
	lastOff := walHeaderSize + (count-1)*frameSize
	lastHdr := wal[lastOff : lastOff+walFrameHeaderSize]
	lastPage := wal[lastOff+walFrameHeaderSize : lastOff+frameSize]
	if binary.BigEndian.Uint32(lastHdr[4:8]) == 0 {
		t.Fatal("fixture WAL last frame is not a commit")
	}
	dupHeader := append([]byte(nil), lastHdr...)
	binary.BigEndian.PutUint32(dupHeader[4:8], 0)
	out := append([]byte(nil), wal[:lastOff]...)
	for i := 0; i < duplicates; i++ {
		out = append(out, dupHeader...)
		out = append(out, lastPage...)
	}
	if commit {
		out = append(out, wal[lastOff:]...)
	}
	magic := binary.BigEndian.Uint32(out[0:4])
	bigEndian := magic&1 == 1
	s0, s1 := walChecksum(out[:24], bigEndian, 0, 0)
	for off := walHeaderSize; off < len(out); off += frameSize {
		fh := out[off : off+walFrameHeaderSize]
		page := out[off+walFrameHeaderSize : off+frameSize]
		s0, s1 = walChecksum(fh[:8], bigEndian, s0, s1)
		s0, s1 = walChecksum(page, bigEndian, s0, s1)
		binary.BigEndian.PutUint32(fh[16:20], s0)
		binary.BigEndian.PutUint32(fh[20:24], s1)
	}
	return out
}

func mutateReadonlyWALFrame(t *testing.T, wal []byte, frameIndex int, mutate func(header []byte)) []byte {
	t.Helper()
	out := append([]byte(nil), wal...)
	pageSize := int(binary.BigEndian.Uint32(out[8:12]))
	frameSize := walFrameHeaderSize + pageSize
	count := (len(out) - walHeaderSize) / frameSize
	if count <= 0 {
		t.Fatal("fixture WAL has no frames")
	}
	if frameIndex < 0 {
		frameIndex = count + frameIndex
	}
	if frameIndex < 0 || frameIndex >= count {
		t.Fatalf("frame index %d out of range %d", frameIndex, count)
	}
	offset := walHeaderSize + frameIndex*frameSize
	mutate(out[offset : offset+walFrameHeaderSize])
	magic := binary.BigEndian.Uint32(out[0:4])
	bigEndian := magic&1 == 1
	s0, s1 := walChecksum(out[:24], bigEndian, 0, 0)
	for i := 0; i < count; i++ {
		frameOffset := walHeaderSize + i*frameSize
		frameHeader := out[frameOffset : frameOffset+walFrameHeaderSize]
		page := out[frameOffset+walFrameHeaderSize : frameOffset+frameSize]
		s0, s1 = walChecksum(frameHeader[:8], bigEndian, s0, s1)
		s0, s1 = walChecksum(page, bigEndian, s0, s1)
		binary.BigEndian.PutUint32(frameHeader[16:20], s0)
		binary.BigEndian.PutUint32(frameHeader[20:24], s1)
	}
	return out
}

func TestReadonlyWALReadsLiveUncheckpointedSnapshot(t *testing.T) {
	dir := t.TempDir()
	db, dbPath := createReadonlyWALStore(t, dir)
	defer db.Close()
	if info, err := os.Stat(dbPath + "-wal"); err != nil || info.Size() <= walHeaderSize {
		t.Fatalf("live WAL not uncheckpointed: info=%v err=%v", info, err)
	}
	if _, err := os.Stat(dbPath + "-shm"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("EXCLUSIVE WAL unexpectedly has -shm: %v", err)
	}
	before := readonlyWALSnapshotTree(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	snap, err := OpenReadOnlySnapshot(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var alpha, beta string
	if err := snap.DB().QueryRowContext(ctx, `SELECT v FROM kv WHERE k = 'alpha'`).Scan(&alpha); err != nil {
		_ = snap.Close()
		t.Fatal(err)
	}
	if err := snap.DB().QueryRowContext(ctx, `SELECT v FROM kv WHERE k = 'beta'`).Scan(&beta); err != nil {
		_ = snap.Close()
		t.Fatal(err)
	}
	if alpha != "three" || beta != "two" {
		_ = snap.Close()
		t.Fatalf("snapshot rows = (%q, %q), want (three, two)", alpha, beta)
	}
	if err := snap.Close(); err != nil {
		t.Fatal(err)
	}
	after := readonlyWALSnapshotTree(t, dir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("snapshot changed source tree:\nbefore %v\nafter  %v", before, after)
	}
	if _, err := os.Stat(dbPath + "-shm"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("snapshot created -shm: %v", err)
	}
}

func TestReadonlyWALRejectsMalformedIncompleteAndCorrupt(t *testing.T) {
	_, _, dbBytes, walBytes := writeReadonlyWALFixture(t)
	badHeaderChecksum := append([]byte(nil), walBytes...)
	badHeaderChecksum[24] ^= 1
	badFrameChecksum := append([]byte(nil), walBytes...)
	badFrameChecksum[walHeaderSize+walFrameHeaderSize+8] ^= 0xff
	badMagic := append([]byte(nil), walBytes...)
	badMagic[0] ^= 1
	badPageSize := append([]byte(nil), walBytes...)
	badPageSize[11] = 1
	badSalt := mutateReadonlyWALFrame(t, walBytes, 0, func(h []byte) { h[8] ^= 1 })
	outOfBounds := mutateReadonlyWALFrame(t, walBytes, -1, func(h []byte) {
		dbPages := binary.BigEndian.Uint32(h[4:8])
		if dbPages == 0 {
			t.Fatal("last fixture frame is not a commit")
		}
		binary.BigEndian.PutUint32(h[0:4], dbPages+1)
	})
	uncommitted := mutateReadonlyWALFrame(t, walBytes, -1, func(h []byte) {
		binary.BigEndian.PutUint32(h[4:8], 0)
	})
	cases := []struct {
		name     string
		wal      []byte
		contains string
	}{
		{"malformed-header", []byte("pending"), "WAL is malformed"},
		{"bad-magic", badMagic, "magic"},
		{"bad-page-size", badPageSize, "page size"},
		{"bad-header-checksum", badHeaderChecksum, "checksum"},
		{"bad-frame-checksum", badFrameChecksum, "checksum"},
		{"bad-salt", badSalt, "salt"},
		{"page-out-of-bounds", outOfBounds, "exceeds"},
		{"uncommitted-tail", uncommitted, "no commit record"},
		{"truncated-frame", walBytes[:len(walBytes)-1], "incomplete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, dbPath := writeReadonlyWALFiles(t, dbBytes, tc.wal)
			before := readonlyWALSnapshotTree(t, dir)
			snap, err := OpenReadOnlySnapshot(context.Background(), dbPath)
			if snap != nil {
				_ = snap.Close()
				t.Fatal("malformed WAL opened a snapshot")
			}
			if err == nil || !strings.Contains(err.Error(), tc.contains) {
				t.Fatalf("OpenReadOnlySnapshot = %v, want error containing %q", err, tc.contains)
			}
			after := readonlyWALSnapshotTree(t, dir)
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("failed snapshot changed source tree:\nbefore %v\nafter  %v", before, after)
			}
		})
	}
}

func TestReadonlyWALDetectsSourceChangeOnClose(t *testing.T) {
	_, dbPath, _, walBytes := writeReadonlyWALFixture(t)
	snap, err := OpenReadOnlySnapshot(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var value string
	if err := snap.DB().QueryRow(`SELECT v FROM kv WHERE k = 'alpha'`).Scan(&value); err != nil {
		_ = snap.Close()
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath+"-wal", append(append([]byte(nil), walBytes...), 0), 0o600); err != nil {
		_ = snap.Close()
		t.Fatal(err)
	}
	if err := snap.Close(); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("Close = %v, want ErrSourceChanged", err)
	}
}

func TestReadonlyWALReadsPassiveRecycledTailWithWALIndex(t *testing.T) {
	dir := t.TempDir()
	db, dbPath := createReadonlyWALSharedStore(t, dir)
	defer db.Close()
	walBytes, err := os.ReadFile(dbPath + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if _, stale := readonlyWALFrameSalts(t, walBytes); !stale {
		t.Fatal("fixture WAL has no stale recycled tail")
	}
	if _, err := os.Stat(dbPath + "-shm"); err != nil {
		t.Fatalf("shared WAL has no SHM sidecar: %v", err)
	}
	before := readonlyWALSnapshotTree(t, dir)
	snap, err := OpenReadOnlySnapshot(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var updated, kept string
	if err := snap.DB().QueryRow(`SELECT v FROM kv WHERE k = 'k0'`).Scan(&updated); err != nil {
		_ = snap.Close()
		t.Fatal(err)
	}
	if err := snap.DB().QueryRow(`SELECT v FROM kv WHERE k = 'k7'`).Scan(&kept); err != nil {
		_ = snap.Close()
		t.Fatal(err)
	}
	if updated != "after" || kept != "before" {
		_ = snap.Close()
		t.Fatalf("snapshot rows = (%q, %q), want (after, before)", updated, kept)
	}
	if err := snap.Close(); err != nil {
		t.Fatal(err)
	}
	after := readonlyWALSnapshotTree(t, dir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("snapshot changed source tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestReadonlyWALRejectsCorruptSaltInsideCommittedPrefixWithWALIndex(t *testing.T) {
	dir := t.TempDir()
	db, dbPath := createReadonlyWALSharedStore(t, dir)
	dbBytes, err := os.ReadFile(dbPath)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	walBytes, err := os.ReadFile(dbPath + "-wal")
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	shmBytes, err := os.ReadFile(dbPath + "-shm")
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, stale := readonlyWALFrameSalts(t, walBytes); !stale {
		t.Fatal("fixture WAL has no stale recycled tail")
	}
	copyDir := t.TempDir()
	copyPath := filepath.Join(copyDir, "fixture.sqlite")
	if err := os.WriteFile(copyPath, dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath+"-wal", walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath+"-shm", shmBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	// Frame 0 is inside the committed prefix reported by the WAL index.
	corrupt := mutateReadonlyWALFrame(t, walBytes, 0, func(h []byte) { h[8] ^= 1 })
	if err := os.WriteFile(copyPath+"-wal", corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	before := readonlyWALSnapshotTree(t, copyDir)
	snap, err := OpenReadOnlySnapshot(context.Background(), copyPath)
	if snap != nil {
		_ = snap.Close()
		t.Fatal("corrupt salt opened a snapshot")
	}
	if err == nil || !strings.Contains(err.Error(), "salt") {
		t.Fatalf("OpenReadOnlySnapshot = %v, want salt error", err)
	}
	after := readonlyWALSnapshotTree(t, copyDir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("failed snapshot changed source tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestReadonlyWALRejectsPassiveRecycledTailWithoutWALIndex(t *testing.T) {
	dir := t.TempDir()
	db, dbPath := createReadonlyWALSharedStore(t, dir)
	dbBytes, err := os.ReadFile(dbPath)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	walBytes, err := os.ReadFile(dbPath + "-wal")
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, stale := readonlyWALFrameSalts(t, walBytes); !stale {
		t.Fatal("fixture WAL has no stale recycled tail")
	}
	copyDir := t.TempDir()
	copyPath := filepath.Join(copyDir, "fixture.sqlite")
	if err := os.WriteFile(copyPath, dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath+"-wal", walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	before := readonlyWALSnapshotTree(t, copyDir)
	snap, err := OpenReadOnlySnapshot(context.Background(), copyPath)
	if snap != nil {
		_ = snap.Close()
		t.Fatal("stale tail without WAL index opened a snapshot")
	}
	if err == nil || !strings.Contains(err.Error(), "salt") {
		t.Fatalf("OpenReadOnlySnapshot = %v, want salt error", err)
	}
	after := readonlyWALSnapshotTree(t, copyDir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("failed snapshot changed source tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestReadonlyWALBoundsDuplicatePendingFrames(t *testing.T) {
	_, _, dbBytes, walBytes := writeReadonlyWALFixture(t)
	t.Run("committed-duplicates", func(t *testing.T) {
		duplicated := rewriteReadonlyWALWithPendingDuplicates(t, walBytes, 1024, true)
		dir, dbPath := writeReadonlyWALFiles(t, dbBytes, duplicated)
		before := readonlyWALSnapshotTree(t, dir)
		snap, err := OpenReadOnlySnapshot(context.Background(), dbPath)
		if err != nil {
			t.Fatal(err)
		}
		var alpha string
		if err := snap.DB().QueryRow(`SELECT v FROM kv WHERE k = 'alpha'`).Scan(&alpha); err != nil {
			_ = snap.Close()
			t.Fatal(err)
		}
		if alpha != "three" {
			_ = snap.Close()
			t.Fatalf("alpha = %q, want three", alpha)
		}
		if err := snap.Close(); err != nil {
			t.Fatal(err)
		}
		after := readonlyWALSnapshotTree(t, dir)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("snapshot changed source tree:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("uncommitted-duplicates", func(t *testing.T) {
		duplicated := rewriteReadonlyWALWithPendingDuplicates(t, walBytes, 1024, false)
		dir, dbPath := writeReadonlyWALFiles(t, dbBytes, duplicated)
		before := readonlyWALSnapshotTree(t, dir)
		snap, err := OpenReadOnlySnapshot(context.Background(), dbPath)
		if snap != nil {
			_ = snap.Close()
			t.Fatal("uncommitted duplicate tail opened a snapshot")
		}
		if err == nil || !strings.Contains(err.Error(), "no commit record") {
			t.Fatalf("OpenReadOnlySnapshot = %v, want no commit record", err)
		}
		after := readonlyWALSnapshotTree(t, dir)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("failed snapshot changed source tree:\nbefore %v\nafter  %v", before, after)
		}
	})
}

func TestReadonlyWALCanceledContextLeavesSources(t *testing.T) {
	dir, dbPath, _, _ := writeReadonlyWALFixture(t)
	before := readonlyWALSnapshotTree(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	snap, err := OpenReadOnlySnapshot(ctx, dbPath)
	if snap != nil {
		_ = snap.Close()
		t.Fatal("canceled context opened a snapshot")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenReadOnlySnapshot = %v, want context.Canceled", err)
	}
	after := readonlyWALSnapshotTree(t, dir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("canceled snapshot changed source tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestReadonlyWALVFSRegistryConcurrentSnapshotsAndOrdinaryAccess(t *testing.T) {
	_, registry, err := readonlyVFS()
	if err != nil {
		t.Fatal(err)
	}
	baseline := registry.count()

	_, dbPathA, _, _ := writeReadonlyWALFixture(t)
	sharedDir := t.TempDir()
	sharedDB, sharedPath := createReadonlyWALSharedStore(t, sharedDir)
	defer sharedDB.Close()
	ordinaryDir := t.TempDir()
	ordinaryDB, _ := createReadonlyWALStore(t, ordinaryDir)
	defer ordinaryDB.Close()

	errCh := make(chan error, 8)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			key := fmt.Sprintf("ordinary%d", i)
			if _, err := ordinaryDB.Exec(`INSERT INTO kv(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`, key, "v"); err != nil {
				errCh <- fmt.Errorf("ordinary insert: %w", err)
				return
			}
			var value string
			if err := ordinaryDB.QueryRow(`SELECT v FROM kv WHERE k = ?`, key).Scan(&value); err != nil {
				errCh <- fmt.Errorf("ordinary select: %w", err)
				return
			}
			if value != "v" {
				errCh <- fmt.Errorf("ordinary value = %q, want v", value)
				return
			}
		}
	}()

	const workers = 6
	const iterations = 4
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				if (w+i)%2 == 0 {
					snap, err := OpenReadOnlySnapshot(context.Background(), dbPathA)
					if err != nil {
						errCh <- fmt.Errorf("worker %d open fixture A: %w", w, err)
						return
					}
					var value string
					queryErr := snap.DB().QueryRow(`SELECT v FROM kv WHERE k = 'alpha'`).Scan(&value)
					closeErr := snap.Close()
					if queryErr != nil {
						errCh <- fmt.Errorf("worker %d query fixture A: %w", w, queryErr)
						return
					}
					if closeErr != nil {
						errCh <- fmt.Errorf("worker %d close fixture A: %w", w, closeErr)
						return
					}
					if value != "three" {
						errCh <- fmt.Errorf("worker %d fixture A value = %q, want three", w, value)
						return
					}
					continue
				}
				snap, err := OpenReadOnlySnapshot(context.Background(), sharedPath)
				if err != nil {
					errCh <- fmt.Errorf("worker %d open shared: %w", w, err)
					return
				}
				var value string
				queryErr := snap.DB().QueryRow(`SELECT v FROM kv WHERE k = 'k0'`).Scan(&value)
				closeErr := snap.Close()
				if queryErr != nil {
					errCh <- fmt.Errorf("worker %d query shared: %w", w, queryErr)
					return
				}
				if closeErr != nil {
					errCh <- fmt.Errorf("worker %d close shared: %w", w, closeErr)
					return
				}
				if value != "after" {
					errCh <- fmt.Errorf("worker %d shared value = %q, want after", w, value)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := registry.count(); got != baseline {
		t.Fatalf("registry entries after concurrent snapshots = %d, want %d", got, baseline)
	}

	snapA, err := OpenReadOnlySnapshot(context.Background(), dbPathA)
	if err != nil {
		t.Fatal(err)
	}
	snapB, err := OpenReadOnlySnapshot(context.Background(), sharedPath)
	if err != nil {
		_ = snapA.Close()
		t.Fatal(err)
	}
	nameA, nameB := snapA.virtualName, snapB.virtualName
	if nameA == "" || nameB == "" || nameA == nameB {
		_ = snapA.Close()
		_ = snapB.Close()
		t.Fatalf("snapshot virtual names = (%q, %q), want distinct non-empty", nameA, nameB)
	}
	if strings.Contains(nameA, dbPathA) || strings.Contains(nameB, sharedPath) {
		_ = snapA.Close()
		_ = snapB.Close()
		t.Fatalf("virtual names expose source paths: (%q, %q)", nameA, nameB)
	}
	if got := registry.count(); got != baseline+2 {
		_ = snapA.Close()
		_ = snapB.Close()
		t.Fatalf("registry entries with two snapshots = %d, want %d", got, baseline+2)
	}
	var valueA, valueB string
	if err := snapA.DB().QueryRow(`SELECT v FROM kv WHERE k = 'alpha'`).Scan(&valueA); err != nil {
		_ = snapA.Close()
		_ = snapB.Close()
		t.Fatal(err)
	}
	if err := snapB.DB().QueryRow(`SELECT v FROM kv WHERE k = 'k0'`).Scan(&valueB); err != nil {
		_ = snapA.Close()
		_ = snapB.Close()
		t.Fatal(err)
	}
	if valueA != "three" || valueB != "after" {
		_ = snapA.Close()
		_ = snapB.Close()
		t.Fatalf("isolated values = (%q, %q), want (three, after)", valueA, valueB)
	}
	if err := snapA.Close(); err != nil {
		_ = snapB.Close()
		t.Fatal(err)
	}
	if got := registry.count(); got != baseline+1 {
		_ = snapB.Close()
		t.Fatalf("registry entries after closing A = %d, want %d", got, baseline+1)
	}
	registry.mu.RLock()
	_, stillA := registry.files[nameA]
	_, stillB := registry.files[nameB]
	registry.mu.RUnlock()
	if stillA || !stillB {
		_ = snapB.Close()
		t.Fatalf("registry after closing A: A present=%v B present=%v", stillA, stillB)
	}
	if err := snapB.DB().QueryRow(`SELECT v FROM kv WHERE k = 'k0'`).Scan(&valueB); err != nil {
		_ = snapB.Close()
		t.Fatalf("snapshot B after closing A: %v", err)
	}
	if valueB != "after" {
		_ = snapB.Close()
		t.Fatalf("snapshot B value = %q, want after", valueB)
	}
	if err := snapB.Close(); err != nil {
		t.Fatal(err)
	}
	if got := registry.count(); got != baseline {
		t.Fatalf("registry entries after closing B = %d, want %d", got, baseline)
	}
}

// readonlyCancelAfterRegister cancels once the snapshot has registered its
// virtual file, forcing PingContext to fail through the open error path.
type readonlyCancelAfterRegister struct {
	context.Context
	registry *readonlyVFSRegistry
	baseline int
	closed   chan struct{}
}

func (c *readonlyCancelAfterRegister) active() bool {
	return c.registry.count() > c.baseline
}

func (c *readonlyCancelAfterRegister) Err() error {
	if c.active() {
		return context.Canceled
	}
	return nil
}

func (c *readonlyCancelAfterRegister) Done() <-chan struct{} {
	if c.active() {
		return c.closed
	}
	return nil
}

func TestReadonlyWALVFSRegistryReleasesAfterOpenError(t *testing.T) {
	_, registry, err := readonlyVFS()
	if err != nil {
		t.Fatal(err)
	}
	baseline := registry.count()
	_, dbPath, _, _ := writeReadonlyWALFixture(t)
	closed := make(chan struct{})
	close(closed)
	ctx := &readonlyCancelAfterRegister{
		Context:  context.Background(),
		registry: registry,
		baseline: baseline,
		closed:   closed,
	}
	snap, err := OpenReadOnlySnapshot(ctx, dbPath)
	if snap != nil {
		_ = snap.Close()
		t.Fatal("snapshot opened despite canceled registration context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenReadOnlySnapshot = %v, want context.Canceled", err)
	}
	if got := registry.count(); got != baseline {
		t.Fatalf("registry entries after open error = %d, want %d", got, baseline)
	}
	snap, err = OpenReadOnlySnapshot(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("snapshot after open error: %v", err)
	}
	if got := registry.count(); got != baseline+1 {
		_ = snap.Close()
		t.Fatalf("registry entries with recovered snapshot = %d, want %d", got, baseline+1)
	}
	var value string
	if err := snap.DB().QueryRow(`SELECT v FROM kv WHERE k = 'alpha'`).Scan(&value); err != nil {
		_ = snap.Close()
		t.Fatal(err)
	}
	if err := snap.Close(); err != nil {
		t.Fatal(err)
	}
	if value != "three" {
		t.Fatalf("recovered snapshot value = %q, want three", value)
	}
	if got := registry.count(); got != baseline {
		t.Fatalf("registry entries after recovered close = %d, want %d", got, baseline)
	}
}
