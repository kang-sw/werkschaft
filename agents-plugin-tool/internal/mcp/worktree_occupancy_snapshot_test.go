package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type worktreeSnapshotReaderProbe struct {
	admissionCalls, snapshotCalls int
}

func (p *worktreeSnapshotReaderProbe) ActiveChildrenInWorktree(string) []wsagent.BoundWorktreeChild {
	p.admissionCalls++
	return []wsagent.BoundWorktreeChild{{Address: "id:admission", State: wsagent.AgentRunning}}
}

func (p *worktreeSnapshotReaderProbe) WorktreeChildrenSnapshot(string) []wsagent.BoundWorktreeChild {
	p.snapshotCalls++
	return []wsagent.BoundWorktreeChild{{Address: "id:snapshot", State: wsagent.AgentWaiting}}
}

func TestWorktreeListOccupancyUsesDiagnosticReader(t *testing.T) {
	s, _, base, key := worktreeListServer(t)
	t.Cleanup(s.Close)
	wt := acquireForTest(t, s, 1, key, base, "impl/test/diagnostic-occupancy")
	probe := &worktreeSnapshotReaderProbe{}
	s.worktreeChildren = probe
	entry := listEntryByPath(t, listForTest(t, s, 2, key), wt.Path)
	if probe.admissionCalls != 0 || probe.snapshotCalls != 1 || entry.RuntimeSnapshot == nil || len(entry.RuntimeSnapshot.Occupants) != 1 || entry.RuntimeSnapshot.Occupants[0].Address != "id:snapshot" {
		t.Fatalf("list called admission or lost diagnostics: reader=%+v entry=%+v", probe, entry)
	}
	if _, err := s.worktreeOccupancy(context.Background(), wt.Path); err != nil || probe.admissionCalls != 1 {
		t.Fatalf("lifecycle occupancy stopped using admission reader: %v %+v", err, probe)
	}
	s.worktreeChildren = &fakeWorktreeChildren{}
	snapshot, err := s.worktreeOccupancySnapshot(context.Background(), wt.Path)
	if err == nil || len(snapshot.Children) != 0 {
		t.Fatalf("reader without diagnostic capability should report unknown: %+v %v", snapshot, err)
	}
}

func TestWorktreeListSnapshotKeepsRealParkedMetadataAndAddsNoIO(t *testing.T) {
	s, root, base, key := worktreeListServer(t)
	t.Cleanup(s.Close)
	wt := acquireForTest(t, s, 1, key, base, "impl/test/parked-occupant")
	dir := t.TempDir()
	now := time.Now().UTC()
	const id = "parkedsnapshot"
	rec := wsagent.Record{SchemaVersion: 1, ReplyID: id, Profile: "chat", Backend: wsagent.BackendClaude,
		Root: wt.Path, Cwd: wt.Path, WSKey: "parked-key", Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: "externalparent"},
		CreatedAt: now.Add(-time.Minute).Format(time.RFC3339), CreatedUnixNano: now.Add(-time.Minute).UnixNano(), LastActiveAt: now.Format(time.RFC3339)}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	session := wsdashboard.SessionDir(dir, id)
	if err := os.MkdirAll(session, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(session, wsdashboard.AgentRecordFileName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := wsagent.NewRunner(wsagent.Options{Dir: dir, ParkIdleChildren: true})
	t.Cleanup(runner.Close)
	runner.Start(nil)
	s.worktreeChildren = runner
	// Inspect retained lifecycle maps without invoking any API that could wake
	// the fixture. No test-only production accessor is needed.
	retainedCounts := func() (parked, resident, unparking int) {
		value := reflect.ValueOf(runner).Elem()
		return value.FieldByName("parked").Len(), value.FieldByName("convs").Len(), value.FieldByName("unparking").Len()
	}
	if parked, resident, unparking := retainedCounts(); parked != 1 || resident != 0 || unparking != 0 {
		t.Fatalf("fixture not cold-parked: parked=%d resident=%d unparking=%d", parked, resident, unparking)
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	for range 20 {
		snap := describeWorktreeRuntime(context.Background(), worktreeEntry{Path: wt.Path}, "", nil, worktreeListRuntime{Occupancy: s.worktreeOccupancySnapshot})
		if len(snap.Occupants) != 1 || snap.Occupants[0].Address != wsagent.AgentAddress(id) || snap.Occupants[0].State != wsagent.AgentWaiting {
			t.Fatalf("real parked occupancy missing: %+v", snap)
		}
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("real parked runtime snapshots added %d file operations", delta)
	}
	// Compare the complete list's disk-fact reads to its existing path. Warm
	// hosted-job construction first so only per-list work is measured.
	_ = s.execJobs()
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	poolRV, err := resolver.Get(key, wsconfig.ItemWorktreePool)
	if err != nil {
		t.Fatal(err)
	}
	before = wsstate.FileIOCounters()["file_io_total"]
	if _, err := listPoolWorktrees(context.Background(), s.gitRunner(), root, poolRV.Value, s.sessions.recordMtime); err != nil {
		t.Fatal(err)
	}
	diskFactIO := wsstate.FileIOCounters()["file_io_total"] - before
	before = wsstate.FileIOCounters()["file_io_total"]
	if _, err := listPoolWorktrees(context.Background(), s.gitRunner(), root, poolRV.Value, s.sessions.recordMtime, worktreeListRuntime{Occupancy: s.worktreeOccupancySnapshot, ActiveJobs: s.worktreeActiveExecJobs}); err != nil {
		t.Fatal(err)
	}
	if withRuntime := wsstate.FileIOCounters()["file_io_total"] - before; withRuntime != diskFactIO {
		t.Fatalf("complete list added diagnostic file IO: disk facts=%d with runtime=%d", diskFactIO, withRuntime)
	}
	listed := listForTest(t, s, 2, key)
	entry := listEntryByPath(t, listed, wt.Path)
	if entry.RuntimeSnapshot == nil || len(entry.RuntimeSnapshot.Occupants) != 1 || entry.RuntimeSnapshot.Occupants[0].Address != wsagent.AgentAddress(id) {
		t.Fatalf("handler lost real parked occupant: %+v", entry)
	}
	if parked, resident, unparking := retainedCounts(); parked != 1 || resident != 0 || unparking != 0 {
		t.Fatalf("listing mutated parked state: parked=%d resident=%d unparking=%d", parked, resident, unparking)
	}
}
