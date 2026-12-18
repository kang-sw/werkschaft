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
