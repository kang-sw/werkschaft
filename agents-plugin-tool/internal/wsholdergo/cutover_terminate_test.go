package wsholdergo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestCutoverTerminateSleeper is the re-exec target for the verified
// termination success test: with CUTOVER_TERMINATE_SLEEPER=1 it blocks
// on stdin (held open by the parent) until terminated. The env name
// deliberately avoids the WS_ prefix: this package's TestMain scrubs
// WS_* variables that are not test-control envs before running tests.
// Run without the env it returns immediately.
func TestCutoverTerminateSleeper(t *testing.T) {
	if os.Getenv("CUTOVER_TERMINATE_SLEEPER") != "1" {
		return
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func cutoverTerminateRecord(t *testing.T, pid int, hash string) Record {
	t.Helper()
	identity, err := queryProcessIdentity(pid)
	if err != nil {
		t.Fatalf("query self identity: %v", err)
	}
	restartSafe := false
	record := Record{
		Schema: 1, ID: strings.Repeat("a", 32), PID: pid, Port: 1,
		Token: strings.Repeat("b", 64), Kind: "core", ProtocolVersion: ProtocolVersion,
		BinaryHash: hash, StartedAt: identity.started.UTC().Format(time.RFC3339Nano),
		StartTicks: identity.ticks, RestartSafe: &restartSafe,
	}
	if err := record.Validate(record.Generation() + ".json"); err != nil {
		t.Fatal(err)
	}
	return record
}

func cutoverSelfHash(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	identity, err := HashExecutable(exe, nil)
	if err != nil {
		t.Fatal(err)
	}
	return identity.Hash
}

func writeCutoverTerminateRecord(t *testing.T, cacheDir string, record Record) string {
	t.Helper()
	dir := filepath.Join(cacheDir, "holders-go")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, record.Generation()+".json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTerminateVerifiedHolderRefusesUnverified(t *testing.T) {
	cacheDir := t.TempDir()
	selfHash := cutoverSelfHash(t)

	t.Run("wrong image hash refuses and preserves the record", func(t *testing.T) {
		record := cutoverTerminateRecord(t, os.Getpid(), strings.Repeat("f", 64))
		path := writeCutoverTerminateRecord(t, cacheDir, record)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := TerminateVerifiedHolderProcess(ctx, DiscoveryOptions{Kind: "core", CacheDir: cacheDir}, record)
		if err == nil || !strings.Contains(err.Error(), "image hash") {
			t.Fatalf("wrong-hash termination = %v, want image hash refusal", err)
		}
		if _, statErr := os.Stat(path); statErr != nil {
			t.Fatalf("refused termination touched the record: %v", statErr)
		}
	})

	t.Run("reused start identity reclaims without signalling", func(t *testing.T) {
		// The PID is alive (this test process) but its incarnation does
		// not match the record: that is PID reuse, so the record is
		// reclaimed as dead-or-reused and no signal is ever sent. The
		// running test process continuing afterwards is the proof no
		// signal fired.
		record := cutoverTerminateRecord(t, os.Getpid(), selfHash)
		started, err := time.Parse(time.RFC3339Nano, record.StartedAt)
		if err != nil {
			t.Fatal(err)
		}
		record.StartedAt = started.Add(time.Hour).UTC().Format(time.RFC3339Nano)
		record.StartTicks++
		if err := record.Validate(record.Generation() + ".json"); err != nil {
			t.Fatal(err)
		}
		path := writeCutoverTerminateRecord(t, cacheDir, record)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if err := TerminateVerifiedHolderProcess(ctx, DiscoveryOptions{Kind: "core", CacheDir: cacheDir}, record); err != nil {
			t.Fatalf("reused-identity termination = %v, want dead-or-reused reclaim", err)
		}
		if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("reused-identity record remains after reclaim: %v", statErr)
		}
	})

	t.Run("canceled context refuses before any signal", func(t *testing.T) {
		record := cutoverTerminateRecord(t, os.Getpid(), selfHash)
		path := writeCutoverTerminateRecord(t, cacheDir, record)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := TerminateVerifiedHolderProcess(ctx, DiscoveryOptions{Kind: "core", CacheDir: cacheDir}, record)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled termination = %v, want context canceled", err)
		}
		if _, statErr := os.Stat(path); statErr != nil {
			t.Fatalf("canceled termination touched the record: %v", statErr)
		}
	})

	t.Run("kind mismatch refuses", func(t *testing.T) {
		record := cutoverTerminateRecord(t, os.Getpid(), selfHash)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := TerminateVerifiedHolderProcess(ctx, DiscoveryOptions{Kind: "pty", CacheDir: cacheDir}, record)
		if err == nil || !strings.Contains(err.Error(), "outside") {
			t.Fatalf("kind-mismatch termination = %v, want namespace refusal", err)
		}
	})
}

func TestTerminateVerifiedHolderDeadRecordReclaims(t *testing.T) {
	cacheDir := t.TempDir()
	restartSafe := false
	record := Record{
		Schema: 1, ID: strings.Repeat("e", 32), PID: 2147483647, Port: 1,
		Token: strings.Repeat("a", 64), Kind: "core", ProtocolVersion: ProtocolVersion,
		BinaryHash: strings.Repeat("9", 64),
		StartedAt:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano),
		StartTicks: 1, RestartSafe: &restartSafe,
	}
	if err := record.Validate(record.Generation() + ".json"); err != nil {
		t.Fatal(err)
	}
	path := writeCutoverTerminateRecord(t, cacheDir, record)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := TerminateVerifiedHolderProcess(ctx, DiscoveryOptions{Kind: "core", CacheDir: cacheDir}, record); err != nil {
		t.Fatalf("dead-record termination: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dead record remains after termination reclaim: %v", err)
	}
}

func TestTerminateVerifiedHolderProcessSuccess(t *testing.T) {
	cacheDir := t.TempDir()
	cmd, done := spawnCutoverSleeper(t)
	pid := cmd.Process.Pid

	record := cutoverTerminateRecord(t, pid, cutoverSelfHash(t))
	path := writeCutoverTerminateRecord(t, cacheDir, record)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := TerminateVerifiedHolderProcess(ctx, DiscoveryOptions{Kind: "core", CacheDir: cacheDir}, record); err != nil {
		t.Fatalf("verified termination of sleeper pid %d: %v", pid, err)
	}
	wstestutil.WaitSignal(t, "sleeper exited after verified termination", done)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("holder record remains after verified termination: %v", err)
	}
	if exited, err := ProcessExited(pid); !exited || err != nil {
		t.Fatalf("sleeper pid %d after termination: exited=%v err=%v", pid, exited, err)
	}
}
