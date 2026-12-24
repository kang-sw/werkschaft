package wssecret

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wssqlite"
	_ "modernc.org/sqlite"
)

// walHelperEnv carries a walHelperSpec to the re-executed test binary.
const walHelperEnv = "WSSECRET_WAL_FIXTURE_HELPER"

type walHelperSpec struct {
	Path  string   `json:"path"`
	Stmts []string `json:"stmts"`
}

// bridgePragmas mirror wsremote.OpenBridgeStore, so fixtures share the
// remote bridge's EXCLUSIVE + WAL layout.
var bridgePragmas = []string{
	"PRAGMA busy_timeout=5000", "PRAGMA locking_mode=EXCLUSIVE",
	"PRAGMA journal_mode=WAL", "PRAGMA synchronous=NORMAL",
}

// TestWALFixtureHelperProcess is the re-exec entry point of runUnclean. It
// runs the statements and exits without closing the database, as an unclean
// process exit does, so the committed frames stay in the WAL un-checkpointed.
func TestWALFixtureHelperProcess(t *testing.T) {
	raw := os.Getenv(walHelperEnv)
	if raw == "" {
		return
	}
	var spec walHelperSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		os.Stderr.WriteString("bad helper spec\n")
		os.Exit(2)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(spec.Path))
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(2)
	}
	defer db.Close() // never reached: os.Exit below skips the checkpoint
	conn, err := db.Conn(context.Background())
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(2)
	}
	for _, stmt := range append(append([]string{}, bridgePragmas...), spec.Stmts...) {
		if _, err := conn.ExecContext(context.Background(), stmt); err != nil {
			os.Stderr.WriteString(stmt + ": " + err.Error() + "\n")
			os.Exit(3)
		}
	}
	os.Exit(0)
}

// isolateHome points every home, cache, and temp variable at a fresh
// directory; the helper process inherits them.
func isolateHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	tmp := filepath.Join(home, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(name, home)
	}
	for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(name, tmp)
	}
}

// fixtureDirs returns a fresh <daemon>/auth pair.
func fixtureDirs(t *testing.T) (authDir, daemonDir string) {
	t.Helper()
	isolateHome(t)
	daemonDir = filepath.Join(t.TempDir(), "dashboard")
	authDir = filepath.Join(daemonDir, "auth")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return authDir, daemonDir
}

// runClean runs stmts and closes the database, which checkpoints the WAL into
// the main file.
func runClean(t *testing.T, path string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, stmt := range append(append([]string{}, bridgePragmas...), stmts...) {
		if _, err := conn.ExecContext(context.Background(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

// runUnclean runs stmts in a child process that exits before checkpoint.
func runUnclean(t *testing.T, path string, stmts ...string) {
	t.Helper()
	spec, err := json.Marshal(walHelperSpec{Path: path, Stmts: stmts})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestWALFixtureHelperProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), walHelperEnv+"="+string(spec))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("helper process: %v\n%s", err, out)
	}
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("helper left no un-checkpointed WAL: %v", err)
	}
}

// groundTruthUserVersion opens a copy of the store with the real driver,
// which replays the WAL exactly as SQLite does.
func groundTruthUserVersion(t *testing.T, path string) uint32 {
	t.Helper()
	dst := filepath.Join(t.TempDir(), filepath.Base(path))
	for _, suffix := range []string{"", "-wal"} {
		raw, err := os.ReadFile(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst+suffix, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(dst))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version uint32
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

type walFrameInfo struct {
	off           int
	pgno, commit  uint32
	matchingSalts bool
}

// walFrames lists the WAL's frame headers for fixture assertions only.
func walFrames(t *testing.T, raw []byte) (frameSize int, frames []walFrameInfo) {
	t.Helper()
	if len(raw) < walHeaderSize {
		t.Fatalf("WAL too short: %d", len(raw))
	}
	frameSize = walFrameHeaderSize + int(binary.BigEndian.Uint32(raw[8:]))
	for off := walHeaderSize; off+frameSize <= len(raw); off += frameSize {
		frames = append(frames, walFrameInfo{
			off: off, pgno: binary.BigEndian.Uint32(raw[off:]), commit: binary.BigEndian.Uint32(raw[off+4:]),
			matchingSalts: bytes.Equal(raw[off+8:off+16], raw[16:24]),
		})
	}
	return frameSize, frames
}

// reChecksum rewrites the WAL's header and frame checksums under the given
// word order, as a writer on a host of that byte order would have.
func reChecksum(raw []byte, bigEndian bool) []byte {
	out := append([]byte(nil), raw...)
	var order binary.ByteOrder = binary.LittleEndian
	magic := uint32(walMagic)
	if bigEndian {
		order, magic = binary.BigEndian, walMagic|1
	}
	binary.BigEndian.PutUint32(out[0:], magic)
	s0, s1 := walChecksum(order, out[:24], 0, 0)
	binary.BigEndian.PutUint32(out[24:], s0)
	binary.BigEndian.PutUint32(out[28:], s1)
	frameSize := walFrameHeaderSize + int(binary.BigEndian.Uint32(out[8:]))
	for off := walHeaderSize; off+frameSize <= len(out); off += frameSize {
		s0, s1 = walChecksum(order, out[off:off+8], s0, s1)
		s0, s1 = walChecksum(order, out[off+walFrameHeaderSize:off+frameSize], s0, s1)
		binary.BigEndian.PutUint32(out[off+16:], s0)
		binary.BigEndian.PutUint32(out[off+20:], s1)
	}
	return out
}

func bridgePath(daemonDir string) string { return filepath.Join(daemonDir, "remote-bridge.sqlite") }

func mustMainVersion(t *testing.T, path string, want uint32) {
	t.Helper()
	got, present, err := mainUserVersion(path)
	if err != nil || !present || got != want {
		t.Fatalf("main header user_version = %d present=%v err=%v, want %d", got, present, err, want)
	}
}

func mustWALVersion(t *testing.T, path string, want uint32, wantFound bool) {
	t.Helper()
	got, found, err := walUserVersion(path + "-wal")
	if err != nil || found != wantFound || (found && got != want) {
		t.Fatalf("WAL user_version = %d found=%v err=%v, want %d found=%v", got, found, err, want, wantFound)
	}
}

func mustNotSealed(t *testing.T, authDir string) {
	t.Helper()
	if err := checkSealedStores(authDir, ""); err != nil {
		t.Fatalf("checkSealedStores = %v, want nil", err)
	}
}

func mustSealedAt(t *testing.T, authDir, path, reason string) *sealedStoreError {
	t.Helper()
	err := checkSealedStores(authDir, "")
	var sealed *sealedStoreError
	if !errors.As(err, &sealed) {
		t.Fatalf("checkSealedStores = %v, want *sealedStoreError", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "keyring missing while sealed stores exist") || !strings.Contains(msg, path+" (") || !strings.Contains(msg, reason) {
		t.Fatalf("diagnostic %q does not name %s with %q", msg, path, reason)
	}
	return sealed
}

// An unclean 0.56.x shutdown leaves a v1 commit in the WAL; it reads as v1 and
// never blocks minting.
func TestWALUncleanV1ShutdownIsNotSealed(t *testing.T) {
	authDir, daemonDir := fixtureDirs(t)
	db := bridgePath(daemonDir)
	runUnclean(t, db, "CREATE TABLE t(v BLOB)", "PRAGMA user_version=1", "INSERT INTO t VALUES (x'01')")
	mustWALVersion(t, db, 1, true)
	mustNotSealed(t, authDir)
	if got := groundTruthUserVersion(t, db); got != 1 {
		t.Fatalf("driver user_version = %d, want 1", got)
	}
}

// A v2 header committed in the WAL above a v1 main file is sealed.
func TestWALUncleanV2OverV1MainIsSealed(t *testing.T) {
	authDir, daemonDir := fixtureDirs(t)
	db := bridgePath(daemonDir)
	runClean(t, db, "CREATE TABLE t(v BLOB)", "PRAGMA user_version=1", "INSERT INTO t VALUES (x'01')")
	runUnclean(t, db, "PRAGMA user_version=2", "UPDATE t SET v = x'02'")
	mustMainVersion(t, db, 1)
	mustWALVersion(t, db, 2, true)
	mustSealedAt(t, authDir, db+"-wal", "user_version 2")
	if err := checkSealedStores(authDir, StoreBridge); err != nil {
		t.Fatalf("caller exclusion: %v", err)
	}
	if got := groundTruthUserVersion(t, db); got != 2 {
		t.Fatalf("driver user_version = %d, want 2", got)
	}
}

// A WAL whose commits never touch page 1 defers to the main header.
func TestWALWithoutPage1FrameFallsBackToMainHeader(t *testing.T) {
	for _, tc := range []struct {
		version uint32
		sealed  bool
	}{{1, false}, {2, true}} {
		authDir, daemonDir := fixtureDirs(t)
		db := bridgePath(daemonDir)
		runClean(t, db, "CREATE TABLE t(v BLOB)", fmt.Sprintf("PRAGMA user_version=%d", tc.version))
		runUnclean(t, db, "INSERT INTO t VALUES (x'01')")
		mustMainVersion(t, db, tc.version)
		mustWALVersion(t, db, 0, false)
		if tc.sealed {
			mustSealedAt(t, authDir, db, "user_version 2")
		} else {
			mustNotSealed(t, authDir)
		}
	}
}

// Frames after the last commit frame, whether cut off (torn write) or failing
// their checksum, do not count.
func TestWALCommitBoundaryIgnoresUnfinishedTransaction(t *testing.T) {
	authDir, daemonDir := fixtureDirs(t)
	db := bridgePath(daemonDir)
	runClean(t, db, "CREATE TABLE t(v BLOB)", "PRAGMA user_version=1")
	runUnclean(t, db, "BEGIN", "PRAGMA user_version=2", "INSERT INTO t VALUES (randomblob(64))", "COMMIT")
	raw, err := os.ReadFile(db + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	frameSize, frames := walFrames(t, raw)
	last := len(frames) - 1
	if last < 1 || frames[last].commit == 0 || frames[0].pgno != 1 || frames[0].commit != 0 {
		t.Fatalf("fixture needs a page-1 frame before a separate commit frame: %+v", frames)
	}
	mustSealedAt(t, authDir, db+"-wal", "user_version 2")

	torn := raw[:frames[last].off+frameSize/2]
	flipped := append([]byte(nil), raw...)
	flipped[frames[last].off+walFrameHeaderSize+7] ^= 0x40
	for name, wal := range map[string][]byte{"torn": torn, "flipped": flipped} {
		if err := os.WriteFile(db+"-wal", wal, 0o600); err != nil {
			t.Fatal(err)
		}
		mustWALVersion(t, db, 0, false)
		mustNotSealed(t, authDir)
		if got := groundTruthUserVersion(t, db); got != 1 {
			t.Fatalf("%s: driver user_version = %d, want 1", name, got)
		}
	}
}

// After a checkpoint the next writer restarts the WAL with new salts; the
// longer older generation left beyond it, including its v2 page 1, is stale.
func TestWALStaleTailAfterSaltResetIsIgnored(t *testing.T) {
	authDir, daemonDir := fixtureDirs(t)
	db := bridgePath(daemonDir)
	runClean(t, db, "CREATE TABLE t(v BLOB)", "PRAGMA user_version=1")
	stmts := []string{"BEGIN", "PRAGMA user_version=2"}
	for i := 0; i < 24; i++ {
		stmts = append(stmts, "INSERT INTO t VALUES (randomblob(1500))")
	}
	stmts = append(stmts, "COMMIT", "PRAGMA wal_checkpoint(PASSIVE)", "PRAGMA user_version=1")
	runUnclean(t, db, stmts...)
	raw, err := os.ReadFile(db + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	_, frames := walFrames(t, raw)
	stale := 0
	for _, f := range frames {
		if !f.matchingSalts {
			stale++
		}
	}
	if len(frames) < 3 || !frames[0].matchingSalts || frames[0].pgno != 1 || stale == 0 {
		t.Fatalf("fixture lacks a restarted WAL with a stale tail: %d frames, %d stale", len(frames), stale)
	}
	mustMainVersion(t, db, 2) // the checkpoint folded the old generation in
	mustWALVersion(t, db, 1, true)
	mustNotSealed(t, authDir)
	if got := groundTruthUserVersion(t, db); got != 1 {
		t.Fatalf("driver user_version = %d, want 1", got)
	}
}

// The magic's low bit selects big-endian checksum words; a WAL rewritten that
// way still parses, and the wrong order fails the header checksum.
func TestWALBigEndianChecksumVariantParses(t *testing.T) {
	_, daemonDir := fixtureDirs(t)
	db := bridgePath(daemonDir)
	runClean(t, db, "CREATE TABLE t(v BLOB)", "PRAGMA user_version=1")
	runUnclean(t, db, "PRAGMA user_version=2", "INSERT INTO t VALUES (x'01')")
	raw, err := os.ReadFile(db + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	for _, bigEndian := range []bool{false, true} {
		version, found, err := readWALUserVersion(bytes.NewReader(reChecksum(raw, bigEndian)))
		if err != nil || !found || version != 2 {
			t.Fatalf("bigEndian=%v: version=%d found=%v err=%v", bigEndian, version, found, err)
		}
	}
	wrong := append([]byte(nil), raw...)
	binary.BigEndian.PutUint32(wrong[0:], binary.BigEndian.Uint32(raw[0:])^1)
	if _, _, err := readWALUserVersion(bytes.NewReader(wrong)); !errors.Is(err, errUnparseable) {
		t.Fatalf("swapped checksum order: err=%v, want errUnparseable", err)
	}
}

// A WAL that does not follow the documented layout fails closed even above a
// v1 main file.
func TestWALUnparseableFailsClosed(t *testing.T) {
	authDir, daemonDir := fixtureDirs(t)
	db := bridgePath(daemonDir)
	runClean(t, db, "CREATE TABLE t(v BLOB)")
	runUnclean(t, db, "PRAGMA user_version=1", "INSERT INTO t VALUES (x'01')")
	mustMainVersion(t, db, 0)
	mustWALVersion(t, db, 1, true)
	raw, err := os.ReadFile(db + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(fn func([]byte) []byte) []byte { return fn(append([]byte(nil), raw...)) }
	put := func(off int, v uint32) func([]byte) []byte {
		return func(b []byte) []byte { binary.BigEndian.PutUint32(b[off:], v); return b }
	}
	_, frames := walFrames(t, raw)
	page1 := -1
	for _, f := range frames {
		if f.pgno == 1 {
			page1 = f.off
		}
	}
	if page1 < 0 {
		t.Fatalf("fixture has no page-1 frame: %+v", frames)
	}
	cases := map[string][]byte{
		"truncated header": raw[:10],
		"bad magic":        mutate(put(0, 0x12345678)),
		"bad version":      reChecksum(mutate(put(4, 3007001)), binary.BigEndian.Uint32(raw[0:])&1 == 1),
		"bad page size":    reChecksum(mutate(put(8, 1000)), binary.BigEndian.Uint32(raw[0:])&1 == 1),
		"header checksum":  mutate(func(b []byte) []byte { b[25] ^= 1; return b }),
		"page 1 not a database header": reChecksum(mutate(func(b []byte) []byte {
			b[page1+walFrameHeaderSize] ^= 0xff
			return b
		}), binary.BigEndian.Uint32(raw[0:])&1 == 1),
	}
	for name, wal := range cases {
		if err := os.WriteFile(db+"-wal", wal, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := walUserVersion(db + "-wal"); !errors.Is(err, errUnparseable) {
			t.Fatalf("%s: err=%v, want errUnparseable", name, err)
		}
		mustSealedAt(t, authDir, db+"-wal", "treated as sealed")
		if err := checkSealedStores(authDir, StoreBridge); err != nil {
			t.Fatalf("%s: caller exclusion: %v", name, err)
		}
	}
	if err := os.Remove(db + "-wal"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(db+"-wal", 0o700); err != nil {
		t.Fatal(err)
	}
	mustSealedAt(t, authDir, db+"-wal", "not a regular file")
}

// Main-file header cases without a WAL: missing or 0-byte is unsealed, a
// partial or foreign header fails closed, and a WAL alone is still judged.
func TestWALMainHeaderMarkers(t *testing.T) {
	authDir, daemonDir := fixtureDirs(t)
	db := bridgePath(daemonDir)
	mustNotSealed(t, authDir)
	if err := os.WriteFile(db, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mustNotSealed(t, authDir)
	if err := os.WriteFile(db, []byte("SQLite format 3\x00short"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustSealedAt(t, authDir, db, "truncated database header; treated as sealed")
	if err := os.WriteFile(db, bytes.Repeat([]byte{'x'}, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	mustSealedAt(t, authDir, db, "not a SQLite database header; treated as sealed")

	other := bridgePath(filepath.Join(t.TempDir(), "src"))
	if err := os.MkdirAll(filepath.Dir(other), 0o700); err != nil {
		t.Fatal(err)
	}
	runClean(t, other, "CREATE TABLE t(v BLOB)", "PRAGMA user_version=1")
	runUnclean(t, other, "PRAGMA user_version=2", "INSERT INTO t VALUES (x'01')")
	wal, err := os.ReadFile(other + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db+"-wal", wal, 0o600); err != nil {
		t.Fatal(err)
	}
	mustSealedAt(t, authDir, db+"-wal", "user_version 2")
	if err := os.WriteFile(db+"-wal", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mustNotSealed(t, authDir)
}
