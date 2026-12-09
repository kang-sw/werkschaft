package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestWorktreeListRuntimeSnapshot(t *testing.T) {
	root, pool, entries, runner := worktreeListInventory(t, 1)
	entry := entries[0]
	readers := worktreeListRuntime{
		Occupancy: func(_ context.Context, path string) (worktreeOccupancy, error) {
			if path != entry.Path {
				t.Errorf("occupancy path=%s", path)
			}
			return worktreeOccupancy{Children: []wsagent.BoundWorktreeChild{
				{Address: "id:worker", State: "running", Cwd: path},
				{Address: "id:old", State: "sleeping", BoundBeforeRelease: true},
			}}, nil
		},
		ActiveJobs: func(string) int { return 2 },
	}
	got, err := listPoolWorktrees(context.Background(), runner, root, pool, worktreeListKeyMtime, readers)
	if err != nil || len(got.Worktrees) != 1 {
		t.Fatalf("list=%+v err=%v", got, err)
	}
	snap := got.Worktrees[0].RuntimeSnapshot
	if snap == nil || len(snap.Occupants) != 1 || snap.Occupants[0].Address != "id:worker" || snap.ActiveJobs == nil || *snap.ActiveJobs != 2 || snap.ProvisioningReserved || snap.Provisioning != nil {
		t.Fatalf("runtime snapshot=%+v", snap)
	}
	if _, err := time.Parse(time.RFC3339, snap.ObservedAt); err != nil {
		t.Fatalf("observation timestamp: %v", err)
	}
	if !strings.Contains(got.text(), "runtime_snapshot (point-in-time,") || !strings.Contains(got.text(), "active exec jobs 2") {
		t.Fatalf("snapshot not labeled in text: %s", got.text())
	}
	// Runtime evidence is additive: all disk facts retain their existing form.
	serial := describePoolWorktree(context.Background(), runner, entry, worktreeListKeyMtime)
	got.Worktrees[0].RuntimeSnapshot = nil
	if !reflect.DeepEqual(got.Worktrees[0], serial) {
		t.Fatalf("runtime snapshot changed disk facts: got=%+v want=%+v", got.Worktrees[0], serial)
	}
}

func TestWorktreeListRuntimeSnapshotZeroUnnecessaryIO(t *testing.T) {
	for _, nativeReason := range []string{"", "user maintenance"} {
		t.Run(nativeReason, func(t *testing.T) {
			e := worktreeEntry{Path: "unused", Locked: nativeReason != "", LockReason: nativeReason}
			before := wsstate.FileIOCounters()["file_io_total"]
			for range 20 {
				snap := describeWorktreeRuntime(context.Background(), e, "nonexistent-admin", errors.New("must not inspect admin"), worktreeListRuntime{
					Occupancy:  func(context.Context, string) (worktreeOccupancy, error) { return worktreeOccupancy{}, nil },
					ActiveJobs: func(string) int { return 0 },
				})
				if len(snap.Warnings) != 0 || snap.ProvisioningReserved || snap.Occupants == nil {
					t.Fatalf("ordinary snapshot=%+v", snap)
				}
			}
			if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
				t.Fatalf("ordinary runtime snapshots performed %d file operations", delta)
			}
		})
	}
}

func TestWorktreeListRuntimeProvisioningAndUnknownReaders(t *testing.T) {
	admin := t.TempDir()
	state := worktreeProvisionState{Token: "claim", PID: 123, StartedAt: "2026-12-09T09:00:00Z", Profile: "full", Branch: "impl/test/provision"}
	if err := writeWorktreeProvisionState(admin, state); err != nil {
		t.Fatal(err)
	}
	e := worktreeEntry{Path: "unused", Locked: true, LockReason: worktreeProvisionLockPrefix + state.Token}
	before := wsstate.FileIOCounters()["file_io_total"]
	snap := describeWorktreeRuntime(context.Background(), e, admin, nil, worktreeListRuntime{})
	if !snap.ProvisioningReserved || snap.Provisioning == nil || snap.Provisioning.Token != state.Token || snap.Occupants != nil || snap.ActiveJobs != nil {
		t.Fatalf("provisioning snapshot=%+v", snap)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 1 {
		t.Fatalf("provisioning snapshot performed %d file operations; want one state read", delta)
	}
	if err := os.WriteFile(filepath.Join(admin, worktreeProvisionStateFileName), []byte("{invalid"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap = describeWorktreeRuntime(context.Background(), e, admin, nil, worktreeListRuntime{
		Occupancy: func(context.Context, string) (worktreeOccupancy, error) {
			return worktreeOccupancy{}, errors.New("offline")
		},
	})
	if !snap.ProvisioningReserved || snap.Provisioning != nil || snap.Occupants != nil || len(snap.Warnings) != 2 {
		t.Fatalf("unavailable evidence must remain unknown: %+v", snap)
	}
}
