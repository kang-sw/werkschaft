package wsdashboard

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func BenchmarkWorkspacePeers(b *testing.B) {
	const size = 256
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	dir := b.TempDir()
	root, linked, outside := filepath.Join(dir, "repo"), filepath.Join(dir, "linked"), filepath.Join(dir, "outside")
	d := &Daemon{dir: dir, snapshots: &SnapshotCache{}}
	d.index = &Index{opts: IndexOptions{Now: func() time.Time { return now }}, sessions: map[string]*indexEntry{}}
	d.rail = &railLister{repos: map[string]railRepo{root: {Read: true, Entries: []railWorktreeEntry{
		{Path: root, Branch: "develop"}, {Path: linked, Branch: "topic"},
	}}}}
	d.snapshots.load = func(string) (parsedSnapshot, error) {
		b.Fatal("peer discovery attempted a snapshot file read")
		return parsedSnapshot{}, nil
	}
	for i := 0; i < size; i++ {
		id := fmt.Sprintf("peer%03d", i)
		project := root
		if i%2 != 0 {
			project = linked
		}
		s := Session{Registration: Registration{
			ReplyID: id, Project: project, GitCommonDir: filepath.Join(root, ".git"),
			Harness: "codex", Hosted: true, HeartbeatAt: now.Format(time.RFC3339),
		}, Label: "benchmark " + id}
		switch i % 8 {
		case 1:
			s.Hidden = true
		case 2:
			s.Unlisted = true
		case 3:
			s.EndedAt = now.Format(time.RFC3339)
		case 4:
			s.ParentReplyID = "peer000"
		case 5:
			s.HostStopped, s.HostExitReason = true, "stop"
		case 6:
			s.Project, s.GitCommonDir = outside, filepath.Join(outside, ".git")
		}
		d.index.sessions[id] = &indexEntry{session: s}
		phase := wslive.PhaseIdle
		if i%2 != 0 {
			phase = wslive.PhaseThinking
		}
		d.snapshots.SetLive(dir, id, wslive.Snapshot{Adapter: "codex", UpdatedAt: now.UnixMilli(), Lead: wslive.Lead{Activity: wslive.Activity{Phase: phase}}})
	}
	d.index.publishRowsForTest()
	warm, err := d.WorkspacePeers("peer000")
	if err != nil || len(warm) == 0 {
		b.Fatalf("warm peers: count=%d err=%v", len(warm), err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := d.WorkspacePeers("peer000")
		if err != nil || len(rows) != len(warm) {
			b.Fatalf("peers: count=%d want=%d err=%v", len(rows), len(warm), err)
		}
	}
	b.StopTimer()
	b.ReportMetric(size, "sessions")
	b.ReportMetric(float64(len(warm)), "peers")
}
