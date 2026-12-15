package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func readSortedDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names, nil
}

func cleanupShards(t *testing.T, root string) {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	entries, err := Discover(ctx, DiscoveryOptions{Kind: "shard", CacheDir: root})
	if err != nil {
		t.Error(err)
		return
	}
	for _, entry := range entries {
		if !entry.Authenticated {
			continue
		}
		c, err := Attach(ctx, entry.Record)
		if err != nil {
			t.Error(err)
			continue
		}
		zero := int64(0)
		result, err := c.Shutdown(ctx, ShutdownOptions{GraceMS: &zero})
		c.Close()
		if err != nil || !result.ShuttingDown {
			t.Errorf("cleanup shard=%s result=%+v error=%v", entry.Record.ID, result, err)
			continue
		}
		wstestutil.Wait(t, "shard process exited during cleanup", func() (bool, string) {
			gone, err := processDeadOrReused(entry.Record, nil)
			return gone, fmt.Sprintf("pid=%d gone=%t err=%v", entry.Record.PID, gone, err)
		})
	}
}

func createShardLockFiles(t *testing.T, shardsDir, gen string) {
	t.Helper()
	ctx := testContext(t)
	for _, suffix := range []string{".start.lock", ".owner.lock"} {
		lock, err := acquireLock(ctx, filepath.Join(shardsDir, gen+suffix), false, nil)
		if err != nil {
			t.Fatalf("create %s: %v", suffix, err)
		}
		if err := lock.Close(); err != nil {
			t.Fatalf("close %s: %v", suffix, err)
		}
	}
}

func closedLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func deadShardRecordFixture(t *testing.T, hash, id string) Record {
	t.Helper()
	r := recordFixture(t)
	r.Kind = string(holderShard)
	r.ID = id
	if hash != "" {
		r.BinaryHash = hash
	}
	r.PID = 2147483647
	r.Port = 1
	if dead, err := processDeadOrReused(r, nil); err != nil || !dead {
		t.Fatalf("dead shard fixture: dead=%v err=%v", dead, err)
	}
	return r
}

func TestShardUnpublishedCancellationLockCleanup(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var cancelled bool
	c, err := EnsureHolder(ctx, EnsureOptions{
		Kind: "shard", CacheDir: root, InstanceID: strings.Repeat("1", 32),
		Executable: ExecutableIdentity{Path: exe, Hash: strings.Repeat("a", 64)},
		Observe: func(op FileOperation) {
			if op.Category == "state" && op.Operation == "read_record" && !cancelled {
				cancelled = true
				cancel()
			}
		},
	})
	if c != nil {
		c.Close()
	}
	if !cancelled || c != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled=%v client=%v err=%v", cancelled, c != nil, err)
	}
	dir, err := discoveryDirForKind(root, holderShard)
	if err != nil {
		t.Fatal(err)
	}
	if names, err := readSortedDirNames(dir); err != nil || len(names) != 0 {
		t.Fatalf("cancelled unpublished shard files=%v err=%v", names, err)
	}
}

func TestShardUnpublishedReplacementLockCleanup(t *testing.T) {
	b := holderBinary(t)
	a := b
	a.Hash = strings.Repeat("a", 64)
	root := t.TempDir()
	t.Cleanup(func() { cleanupShards(t, root) })
	ctx := testContext(t)
	opts := EnsureOptions{Kind: "shard", CacheDir: root, InstanceID: strings.Repeat("2", 32), Executable: a}
	c, err := EnsureHolder(ctx, opts)
	if c != nil {
		c.Close()
	}
	var replaced *ErrBinaryReplaced
	if c != nil || !errors.As(err, &replaced) || replaced.ExpectedHash != a.Hash || replaced.ObservedHash != b.Hash {
		t.Fatalf("client=%v replacement=%+v err=%v", c != nil, replaced, err)
	}
	opts.Executable = b
	c, err = EnsureHolder(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Endpoint().BinaryHash != b.Hash {
		t.Fatalf("replacement endpoint=%+v", c.Endpoint())
	}
	dir, err := discoveryDirForKind(root, holderShard)
	if err != nil {
		t.Fatal(err)
	}
	gen, err := instanceGeneration(b, opts.Kind, opts.InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{gen + ".json", gen + ".owner.lock", gen + ".start.lock"}
	sort.Strings(want)
	if names, err := readSortedDirNames(dir); err != nil || !slices.Equal(names, want) {
		t.Fatalf("replacement files=%v want=%v err=%v", names, want, err)
	}
}

func TestShardRepeatedLaunchAndRetirementLockCleanup(t *testing.T) {
	identity := holderBinary(t)
	root := t.TempDir()
	t.Cleanup(func() { cleanupShards(t, root) })

	ctx := testContext(t)
	shardsDir, err := discoveryDirForKind(root, holderShard)
	if err != nil {
		t.Fatal(err)
	}
	shardsDir, err = initializeDir(shardsDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := readSortedDirNames(shardsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(baseline) != 0 {
		t.Fatalf("initial shardsDir=%v, want empty", baseline)
	}

	coreMgr, err := NewManager(EnsureOptions{CacheDir: root, Executable: identity})
	if err != nil {
		t.Fatal(err)
	}
	defer coreMgr.Close()

	const launches = 4
	for i := range launches {
		id := fmt.Sprintf("%032x", i+1)
		gen, err := instanceGeneration(identity, string(holderShard), id)
		if err != nil {
			t.Fatal(err)
		}

		var c *Client
		var shardMgr *Manager
		if i < 2 {
			c, err = EnsureHolder(ctx, EnsureOptions{
				Kind:       "shard",
				CacheDir:   root,
				InstanceID: id,
				Executable: identity,
			})
			if err != nil {
				t.Fatalf("launch %d EnsureHolder: %v", i, err)
			}
		} else {
			shardMgr, err = coreMgr.ShardManager(id)
			if err != nil {
				t.Fatalf("launch %d ShardManager: %v", i, err)
			}
			c, err = shardMgr.Ensure(ctx)
			if err != nil {
				shardMgr.Close()
				t.Fatalf("launch %d Manager.Ensure: %v", i, err)
			}
		}

		closeClient := func() {
			c.Close()
			if shardMgr != nil {
				shardMgr.Close()
			}
		}

		if c.Endpoint().ID != id {
			closeClient()
			t.Fatalf("launch %d endpoint id=%q, want %q", i, c.Endpoint().ID, id)
		}

		entries, err := Discover(ctx, DiscoveryOptions{Kind: "shard", CacheDir: root})
		if err != nil || len(entries) != 1 || !entries[0].Authenticated || entries[0].Dead || entries[0].Record.ID != id {
			closeClient()
			t.Fatalf("launch %d discover=%+v err=%v", i, entries, err)
		}

		liveNames, err := readSortedDirNames(shardsDir)
		if err != nil {
			closeClient()
			t.Fatal(err)
		}
		wantLive := []string{
			gen + ".json",
			gen + ".owner.lock",
			gen + ".start.lock",
		}
		sort.Strings(wantLive)
		if !slices.Equal(liveNames, wantLive) {
			closeClient()
			t.Fatalf("launch %d live files=%v, want %v", i, liveNames, wantLive)
		}

		if i%2 == 0 {
			zero := int64(0)
			res, err := c.Shutdown(ctx, ShutdownOptions{GraceMS: &zero})
			if err != nil || !res.ShuttingDown || len(res.Remaining) != 0 {
				closeClient()
				t.Fatalf("launch %d shutdown=%+v err=%v", i, res, err)
			}
		} else {
			if err := c.Drain(ctx); err != nil {
				closeClient()
				t.Fatalf("launch %d drain: %v", i, err)
			}
		}
		closeClient()

		wstestutil.Wait(t, fmt.Sprintf("shard %d directory entries return to baseline", i), func() (bool, string) {
			got, err := readSortedDirNames(shardsDir)
			if err != nil {
				return false, err.Error()
			}
			return slices.Equal(got, baseline), fmt.Sprintf("entries=%v", got)
		})

		afterDiscover, err := Discover(ctx, DiscoveryOptions{Kind: "shard", CacheDir: root})
		if err != nil || len(afterDiscover) != 0 {
			t.Fatalf("launch %d post-retirement discover=%+v err=%v", i, afterDiscover, err)
		}
	}
}

func TestShardDeadReclamationLocksAndIncarnationPreservation(t *testing.T) {
	root := t.TempDir()
	ctx := testContext(t)
	shardsDir, err := discoveryDirForKind(root, holderShard)
	if err != nil {
		t.Fatal(err)
	}
	shardsDir, err = initializeDir(shardsDir, nil)
	if err != nil {
		t.Fatal(err)
	}

	r := deadShardRecordFixture(t, "", strings.Repeat("a", 32))
	gen := r.Generation()
	recordPath := filepath.Join(shardsDir, gen+".json")

	coreMgr, err := NewManager(EnsureOptions{CacheDir: root})
	if err != nil {
		t.Fatal(err)
	}
	defer coreMgr.Close()
	shardMgr, err := coreMgr.ShardManager("")
	if err != nil {
		t.Fatal(err)
	}
	defer shardMgr.Close()

	wantAllFiles := []string{gen + ".json", gen + ".owner.lock", gen + ".start.lock"}
	sort.Strings(wantAllFiles)

	// 1. Busy .start.lock preserves both record and shard locks.
	if err := publishRecord(shardsDir, r, nil); err != nil {
		t.Fatal(err)
	}
	createShardLockFiles(t, shardsDir, gen)
	start, err := acquireLock(ctx, filepath.Join(shardsDir, gen+".start.lock"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	shardMgr.reclaimDead(ctx, r)
	start.Close()
	if got, err := readSortedDirNames(shardsDir); err != nil || !slices.Equal(got, wantAllFiles) {
		t.Fatalf("busy start.lock mutated files=%v err=%v", got, err)
	}

	// 2. Busy .owner.lock preserves both record and shard locks.
	owner, err := acquireLock(ctx, filepath.Join(shardsDir, gen+".owner.lock"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	shardMgr.reclaimDead(ctx, r)
	owner.Close()
	if got, err := readSortedDirNames(shardsDir); err != nil || !slices.Equal(got, wantAllFiles) {
		t.Fatalf("busy owner.lock mutated files=%v err=%v", got, err)
	}

	// 3. Live process identity preserves record and shard locks.
	selfID, err := queryProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	rLive := r
	rLive.PID = os.Getpid()
	rLive.StartedAt = selfID.started.UTC().Format(time.RFC3339Nano)
	rLive.StartTicks = selfID.ticks
	if err := publishRecord(shardsDir, rLive, nil); err != nil {
		t.Fatal(err)
	}
	shardMgr.reclaimDead(ctx, rLive)
	if got, err := readSortedDirNames(shardsDir); err != nil || !slices.Equal(got, wantAllFiles) {
		t.Fatalf("live record reclamation mutated files=%v err=%v", got, err)
	}

	// 4. Changed / incarnation mismatches preserve on-disk record and shard locks.
	changed := r
	changed.Port = r.Port + 1
	unsafe := false
	changedSafety := r
	changedSafety.RestartSafe = &unsafe
	for _, replacement := range []Record{changed, changedSafety} {
		if err := publishRecord(shardsDir, replacement, nil); err != nil {
			t.Fatal(err)
		}
		shardMgr.reclaimDead(ctx, r)
		gotFiles, err := readSortedDirNames(shardsDir)
		if err != nil || !slices.Equal(gotFiles, wantAllFiles) {
			t.Fatalf("incarnation mismatch mutated files=%v err=%v", gotFiles, err)
		}
		onDisk, err := readRecord(recordPath, nil)
		if err != nil || !sameRecordIdentity(onDisk, replacement) {
			t.Fatalf("replacement record lost or altered: got=%+v err=%v want=%+v", onDisk, err, replacement)
		}
	}
	for _, invalid := range [][]byte{[]byte("{broken"), []byte(`{"schema":99}`)} {
		if err := os.WriteFile(recordPath, invalid, 0600); err != nil {
			t.Fatal(err)
		}
		shardMgr.reclaimDead(ctx, r)
		gotFiles, err := readSortedDirNames(shardsDir)
		if err != nil || !slices.Equal(gotFiles, wantAllFiles) {
			t.Fatalf("invalid replacement mutated files=%v err=%v", gotFiles, err)
		}
		gotBytes, err := os.ReadFile(recordPath)
		if err != nil || string(gotBytes) != string(invalid) {
			t.Fatalf("invalid replacement altered: %q err=%v", gotBytes, err)
		}
	}

	// 5. Discover on discovery-only shard manager reclaims dead record and removes shard locks.
	if err := publishRecord(shardsDir, r, nil); err != nil {
		t.Fatal(err)
	}
	entries, err := shardMgr.Discover(ctx)
	if err != nil || len(entries) != 1 || !entries[0].Dead {
		t.Fatalf("discover=%+v err=%v", entries, err)
	}
	if got, err := readSortedDirNames(shardsDir); err != nil || len(got) != 0 {
		t.Fatalf("dead reclamation left files=%v err=%v", got, err)
	}

	// 6. Scoped instance shard manager Discover reclaims dead record, locks, and marks shardExited.
	if err := publishRecord(shardsDir, r, nil); err != nil {
		t.Fatal(err)
	}
	createShardLockFiles(t, shardsDir, gen)
	instMgr, err := coreMgr.ShardManager(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer instMgr.Close()
	entries, err = instMgr.Discover(ctx)
	if err != nil || len(entries) != 1 || !entries[0].Dead {
		t.Fatalf("scoped discover=%+v err=%v", entries, err)
	}
	if got, err := readSortedDirNames(shardsDir); err != nil || len(got) != 0 {
		t.Fatalf("scoped dead reclamation left files=%v err=%v", got, err)
	}
	_, err = instMgr.Ensure(ctx)
	assertWireErrorCode(t, err, "shard_exited", true)
}

func TestShardEnsureLockedDeadPathAndLockCleanup(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("f", 64)
	identity := ExecutableIdentity{Path: exe, Hash: hash}
	instanceID := strings.Repeat("1", 32)

	t.Run("ensureLocked_and_ensureLockedResult_dead_path", func(t *testing.T) {
		root := t.TempDir()
		ctx := testContext(t)
		shardsDir, err := discoveryDirForKind(root, holderShard)
		if err != nil {
			t.Fatal(err)
		}
		shardsDir, err = initializeDir(shardsDir, nil)
		if err != nil {
			t.Fatal(err)
		}
		rDead := deadShardRecordFixture(t, hash, instanceID)
		gen := rDead.Generation()
		recordPath := filepath.Join(shardsDir, gen+".json")
		opts := EnsureOptions{Kind: "shard", CacheDir: root, InstanceID: instanceID, Executable: identity}

		if err := publishRecord(shardsDir, rDead, nil); err != nil {
			t.Fatal(err)
		}
		start, err := acquireLock(ctx, filepath.Join(shardsDir, gen+".start.lock"), true, nil)
		if err != nil {
			t.Fatal(err)
		}
		c, waitOwner, cleanupShardLocks, err := ensureLockedResult(ctx, shardsDir, opts)
		start.Close()
		if c != nil {
			c.Close()
		}
		if c != nil || waitOwner || !cleanupShardLocks {
			t.Fatalf("ensureLockedResult dead path: client=%v waitOwner=%v cleanupShardLocks=%v err=%v", c != nil, waitOwner, cleanupShardLocks, err)
		}
		assertWireErrorCode(t, err, "shard_exited", true)
		if _, statErr := os.Stat(recordPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("dead record retained after ensureLockedResult: %v", statErr)
		}

		// Also exercise the ensureLocked wrapper directly.
		if err := publishRecord(shardsDir, rDead, nil); err != nil {
			t.Fatal(err)
		}
		start, err = acquireLock(ctx, filepath.Join(shardsDir, gen+".start.lock"), true, nil)
		if err != nil {
			t.Fatal(err)
		}
		c, waitOwner, err = ensureLocked(ctx, shardsDir, opts)
		start.Close()
		if c != nil {
			c.Close()
		}
		if c != nil || waitOwner {
			t.Fatalf("ensureLocked dead path: client=%v waitOwner=%v err=%v", c != nil, waitOwner, err)
		}
		assertWireErrorCode(t, err, "shard_exited", true)
		if _, statErr := os.Stat(recordPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("dead record retained after ensureLocked: %v", statErr)
		}
	})

	t.Run("EnsureHolder_dead_path_removes_shard_locks", func(t *testing.T) {
		root := t.TempDir()
		ctx := testContext(t)
		shardsDir, err := discoveryDirForKind(root, holderShard)
		if err != nil {
			t.Fatal(err)
		}
		shardsDir, err = initializeDir(shardsDir, nil)
		if err != nil {
			t.Fatal(err)
		}
		rDead := deadShardRecordFixture(t, hash, instanceID)
		gen := rDead.Generation()
		if err := publishRecord(shardsDir, rDead, nil); err != nil {
			t.Fatal(err)
		}
		createShardLockFiles(t, shardsDir, gen)

		c, err := EnsureHolder(ctx, EnsureOptions{
			Kind:       "shard",
			CacheDir:   root,
			InstanceID: instanceID,
			Executable: identity,
		})
		if c != nil {
			c.Close()
			t.Fatal("EnsureHolder unexpectedly returned client on dead shard")
		}
		assertWireErrorCode(t, err, "shard_exited", true)
		if got, err := readSortedDirNames(shardsDir); err != nil || len(got) != 0 {
			t.Fatalf("EnsureHolder dead path left files=%v err=%v", got, err)
		}
	})

	t.Run("ensureLocked_preserves_live_uncertain_and_incarnation_mismatch", func(t *testing.T) {
		root := t.TempDir()
		ctx := testContext(t)
		shardsDir, err := discoveryDirForKind(root, holderShard)
		if err != nil {
			t.Fatal(err)
		}
		shardsDir, err = initializeDir(shardsDir, nil)
		if err != nil {
			t.Fatal(err)
		}

		selfID, err := queryProcessIdentity(os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		rLive := deadShardRecordFixture(t, hash, instanceID)
		rLive.PID = os.Getpid()
		rLive.Port = closedLoopbackPort(t)
		rLive.StartedAt = selfID.started.UTC().Format(time.RFC3339Nano)
		rLive.StartTicks = selfID.ticks
		gen := rLive.Generation()
		if err := publishRecord(shardsDir, rLive, nil); err != nil {
			t.Fatal(err)
		}
		createShardLockFiles(t, shardsDir, gen)
		wantFiles := []string{gen + ".json", gen + ".owner.lock", gen + ".start.lock"}
		sort.Strings(wantFiles)

		opts := EnsureOptions{Kind: "shard", CacheDir: root, InstanceID: instanceID, Executable: identity}
		start, err := acquireLock(ctx, filepath.Join(shardsDir, gen+".start.lock"), true, nil)
		if err != nil {
			t.Fatal(err)
		}
		c, waitOwner, cleanupShardLocks, err := ensureLockedResult(ctx, shardsDir, opts)
		start.Close()
		if c != nil {
			c.Close()
		}
		if c != nil || waitOwner || cleanupShardLocks {
			t.Fatalf("live uncertain: client=%v waitOwner=%v cleanup=%v err=%v", c != nil, waitOwner, cleanupShardLocks, err)
		}
		assertWireErrorCode(t, err, "identity_uncertain", true)
		if got, err := readSortedDirNames(shardsDir); err != nil || !slices.Equal(got, wantFiles) {
			t.Fatalf("live uncertain mutated files=%v err=%v", got, err)
		}

		// Incarnation change observed before guardedUnlink must preserve replacement and locks.
		rDead := deadShardRecordFixture(t, hash, instanceID)
		rDead.Port = closedLoopbackPort(t)
		rChanged := rDead
		rChanged.Port = closedLoopbackPort(t)
		if rChanged.Port == rDead.Port {
			rChanged.Token = strings.Repeat("9", 64)
		}
		if err := publishRecord(shardsDir, rDead, nil); err != nil {
			t.Fatal(err)
		}

		var swapped atomic.Bool
		swapOpts := opts
		swapOpts.Observe = func(op FileOperation) {
			if op.Category == "identity" && op.Operation == "query_process" && swapped.CompareAndSwap(false, true) {
				_ = publishRecord(shardsDir, rChanged, nil)
			}
		}
		c, err = EnsureHolder(ctx, swapOpts)
		if c != nil {
			c.Close()
		}
		if !swapped.Load() {
			t.Fatal("test hook did not observe identity/query_process")
		}
		assertWireErrorCode(t, err, "incarnation_changed", true)
		if got, err := readSortedDirNames(shardsDir); err != nil || !slices.Equal(got, wantFiles) {
			t.Fatalf("incarnation mismatch mutated files=%v err=%v", got, err)
		}
		onDisk, err := readRecord(filepath.Join(shardsDir, gen+".json"), nil)
		if err != nil || !sameRecordIdentity(onDisk, rChanged) {
			t.Fatalf("incarnation mismatch altered replacement: got=%+v err=%v want=%+v", onDisk, err, rChanged)
		}
	})

	t.Run("EnsureHolder_unpublished_launch_failure_removes_shard_locks", func(t *testing.T) {
		root := t.TempDir()
		ctx := testContext(t)
		shardsDir, err := discoveryDirForKind(root, holderShard)
		if err != nil {
			t.Fatal(err)
		}
		missingExe := ExecutableIdentity{
			Path: filepath.Join(t.TempDir(), "nonexistent-ws-mcp"),
			Hash: hash,
		}
		c, err := EnsureHolder(ctx, EnsureOptions{
			Kind:       "shard",
			CacheDir:   root,
			InstanceID: strings.Repeat("9", 32),
			Executable: missingExe,
		})
		if c != nil {
			c.Close()
		}
		if err == nil {
			t.Fatal("expected launch failure for missing executable")
		}
		if got, err := readSortedDirNames(shardsDir); err != nil || len(got) != 0 {
			t.Fatalf("unpublished launch failure left files=%v err=%v", got, err)
		}
	})
}
