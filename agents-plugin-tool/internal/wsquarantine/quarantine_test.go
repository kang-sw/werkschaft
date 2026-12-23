package wsquarantine

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func quarantineTestClock() func() time.Time {
	fixed := time.Date(2026, 12, 23, 1, 2, 3, 123456789, time.UTC)
	return func() time.Time { return fixed }
}

func writeQuarantineTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readQuarantineTestFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func readAuditEntries(t *testing.T, batchDir string) []Entry {
	t.Helper()
	raw := readQuarantineTestFile(t, filepath.Join(batchDir, AuditFileName))
	var entries []Entry
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		var entry Entry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("audit line %q: %v", line, err)
		}
		entries = append(entries, entry)
	}
	return entries
}

func assertPrivatePerms(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return // POSIX mode bits are not meaningful on Windows.
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s perm = %o, want %o", path, got, want)
	}
}

func TestQuarantineBatchIsLazyAndMovesFileIntact(t *testing.T) {
	stateDir := t.TempDir()
	src := filepath.Join(stateDir, "daemon-minor-floor")
	content := "junk\x00bytes\n"
	writeQuarantineTestFile(t, src, content)

	batch := NewBatch(stateDir, "minor-floor-recovery", quarantineTestClock())
	if batch.Dir() != "" {
		t.Fatalf("new batch Dir() = %q, want lazy empty", batch.Dir())
	}
	if _, err := os.Stat(filepath.Join(stateDir, DirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lazy batch created %s (stat err %v)", DirName, err)
	}

	entry, err := batch.AddFile(src, map[string]string{"floor": "0.56"})
	if err != nil {
		t.Fatal(err)
	}
	if entry.Kind != KindFile || !entry.Verified || entry.VerifyMode != VerifyRename {
		t.Fatalf("entry = %+v, want verified file rename", entry)
	}
	if entry.Dest != "artifacts/daemon-minor-floor" {
		t.Fatalf("entry.Dest = %q", entry.Dest)
	}
	dest := filepath.Join(batch.Dir(), filepath.FromSlash(entry.Dest))
	if got := readQuarantineTestFile(t, dest); got != content {
		t.Fatalf("preserved content = %q, want intact %q", got, content)
	}
	if _, err := os.Stat(src); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source still present after move (err %v)", err)
	}
	assertPrivatePerms(t, batch.Dir(), 0o700)
	entries := readAuditEntries(t, batch.Dir())
	if len(entries) != 1 || entries[0].Meta["floor"] != "0.56" {
		t.Fatalf("audit entries = %+v, want one entry with floor meta", entries)
	}
}

func TestQuarantineBackupFileVerifiesAndKeepsSource(t *testing.T) {
	stateDir := t.TempDir()
	src := filepath.Join(stateDir, "daemon-minor-floor")
	content := "corrupt-but-preserved"
	writeQuarantineTestFile(t, src, content)

	batch := NewBatch(stateDir, "minor-floor-recovery", quarantineTestClock())
	entry, err := batch.BackupFile(src, "daemon-minor-floor", nil)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	if entry.SHA256 != hex.EncodeToString(sum[:]) || entry.VerifyMode != VerifyCopySHA256 {
		t.Fatalf("entry = %+v, want copy-sha256 of source", entry)
	}
	if got := readQuarantineTestFile(t, filepath.Join(batch.Dir(), filepath.FromSlash(entry.Dest))); got != content {
		t.Fatalf("backup content = %q, want %q", got, content)
	}
	if got := readQuarantineTestFile(t, src); got != content {
		t.Fatalf("source changed by backup: %q", got)
	}
}

func TestQuarantineGroupMovesSetAndRollsBack(t *testing.T) {
	t.Run("moves database and sidecars as one group", func(t *testing.T) {
		stateDir := t.TempDir()
		var srcs []string
		for _, name := range []string{"hosted.db", "hosted.db-wal", "hosted.db-shm"} {
			p := filepath.Join(stateDir, name)
			writeQuarantineTestFile(t, p, "data:"+name)
			srcs = append(srcs, p)
		}
		batch := NewBatch(stateDir, "hosted-exec", quarantineTestClock())
		entry, err := batch.AddGroup("hosted-exec", srcs, nil)
		if err != nil {
			t.Fatal(err)
		}
		if entry.Kind != KindGroup || len(entry.Members) != 3 {
			t.Fatalf("entry = %+v, want group of 3", entry)
		}
		for _, member := range entry.Members {
			dest := filepath.Join(batch.Dir(), filepath.FromSlash(member.Dest))
			if got := readQuarantineTestFile(t, dest); !strings.HasPrefix(got, "data:") {
				t.Fatalf("member %s content = %q", member.Dest, got)
			}
			if _, err := os.Stat(member.Source); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("member source %s still present", member.Source)
			}
		}
	})

	t.Run("partial failure rolls back moved members", func(t *testing.T) {
		stateDir := t.TempDir()
		good := filepath.Join(stateDir, "hosted.db")
		writeQuarantineTestFile(t, good, "good")
		missing := filepath.Join(stateDir, "hosted.db-wal")

		batch := NewBatch(stateDir, "hosted-exec", quarantineTestClock())
		if _, err := batch.AddGroup("hosted-exec", []string{good, missing}, nil); err == nil {
			t.Fatal("group with missing member succeeded")
		}
		if got := readQuarantineTestFile(t, good); got != "good" {
			t.Fatalf("rolled-back member = %q, want intact %q", got, "good")
		}
		if _, err := os.Stat(filepath.Join(batch.Dir(), "groups", "hosted-exec")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("rolled-back group directory remains (err %v)", err)
		}
	})
}

func TestQuarantineRawRowsPreservePayloads(t *testing.T) {
	stateDir := t.TempDir()
	batch := NewBatch(stateDir, "session-records", quarantineTestClock())

	if _, err := batch.AddRawRows("sessions", nil, nil); err != nil {
		t.Fatal(err)
	}
	if batch.Dir() != "" {
		t.Fatalf("empty row backup created batch dir %q, want lazy", batch.Dir())
	}

	payload1 := []byte("row-one\x00with\nnewlines")
	payload2 := []byte{0x00, 0xff, 0x10, '\n'}
	first, err := batch.AddRawRows("sessions", []RawRow{{Key: "agent-1", Payload: payload1}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := batch.AddRawRows("sessions", []RawRow{{Key: "agent-2", Payload: payload2}}, map[string]string{"floor": "0.56"})
	if err != nil {
		t.Fatal(err)
	}
	if first.FileSHA256 == "" || first.FileSHA256 == second.FileSHA256 {
		t.Fatalf("file hashes = %q / %q, want running hash to advance", first.FileSHA256, second.FileSHA256)
	}
	raw := readQuarantineTestFile(t, filepath.Join(batch.Dir(), "rows", "sessions.jsonl"))
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) != 2 {
		t.Fatalf("rows file lines = %d, want 2", len(lines))
	}
	wantPayloads := [][]byte{payload1, payload2}
	for i, line := range lines {
		var decoded rowLine
		if err := json.Unmarshal([]byte(line), &decoded); err != nil {
			t.Fatal(err)
		}
		got, err := base64.StdEncoding.DecodeString(decoded.PayloadB64)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(wantPayloads[i]) {
			t.Fatalf("row %d payload = %q, want byte-exact %q", i, got, wantPayloads[i])
		}
		sum := sha256.Sum256(wantPayloads[i])
		if decoded.PayloadSHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("row %d payload sha = %q", i, decoded.PayloadSHA256)
		}
	}
	if entries := readAuditEntries(t, batch.Dir()); len(entries) != 2 || entries[1].Rows != 1 {
		t.Fatalf("audit entries = %+v, want two sqlite-rows entries", entries)
	}
}

func TestQuarantineRejectsOutsideUnsafeAndInternalSources(t *testing.T) {
	stateDir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere.txt")
	writeQuarantineTestFile(t, outside, "outside")

	batch := NewBatch(stateDir, "test", quarantineTestClock())
	if _, err := batch.AddFile(outside, nil); !errors.Is(err, ErrOutsideStateDir) {
		t.Fatalf("outside AddFile err = %v, want ErrOutsideStateDir", err)
	}
	inside := filepath.Join(stateDir, "floor")
	writeQuarantineTestFile(t, inside, "x")
	if _, err := batch.BackupFile(inside, "../evil", nil); !errors.Is(err, ErrUnsafeName) {
		t.Fatalf("unsafe backup name err = %v, want ErrUnsafeName", err)
	}
	entry, err := batch.AddFile(inside, nil)
	if err != nil {
		t.Fatal(err)
	}
	internal := filepath.Join(batch.Dir(), filepath.FromSlash(entry.Dest))
	other := NewBatch(stateDir, "test-again", quarantineTestClock())
	if _, err := other.AddFile(internal, nil); !errors.Is(err, ErrAlreadyQuarantined) {
		t.Fatalf("internal AddFile err = %v, want ErrAlreadyQuarantined", err)
	}
	if got := readQuarantineTestFile(t, internal); got != "x" {
		t.Fatalf("preserved artifact changed: %q", got)
	}
}
