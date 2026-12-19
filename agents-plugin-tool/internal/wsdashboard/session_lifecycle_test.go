package wsdashboard

import (
	"bytes"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsstate"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionLifecycleDerivationContract(t *testing.T) {
	fresh := stampFor(testNow)
	stale := stampFor(testNow.Add(-LiveWindow - time.Second))
	for _, tc := range []struct {
		name   string
		reg    Registration
		hidden bool
		want   SessionLifecycle
	}{
		{"running hosted", Registration{Hosted: true, HeartbeatAt: fresh, HostPID: 123}, false, SessionActiveOn},
		{"visible asleep", Registration{Hosted: true, HeartbeatAt: fresh, HostStopped: true}, false, SessionAsleep},
		{"archived", Registration{Hosted: true, HeartbeatAt: fresh, HostStopped: true}, true, SessionArchived},
		{"stale open archived", Registration{Hosted: true, HeartbeatAt: stale, HostStopped: true}, true, SessionArchived},
		{"ended archived", Registration{Hosted: true, HeartbeatAt: fresh, EndedAt: fresh}, true, SessionPendingDeletion},
		{"stale hosted running", Registration{Hosted: true, HeartbeatAt: stale, HostPID: 123}, false, SessionActiveOn},
		{"stale hosted asleep", Registration{Hosted: true, HeartbeatAt: stale, HostStopped: true}, false, SessionAsleep},
		{"hosted process exit", Registration{Hosted: true, HeartbeatAt: fresh, HostStopped: true, HostExitReason: "child_exited"}, false, SessionStopped},
		{"hosted idle timeout", Registration{Hosted: true, HeartbeatAt: fresh, HostStopped: true, HostExitReason: "idle_timeout"}, false, SessionAsleep},
		{"hosted user stop", Registration{Hosted: true, HeartbeatAt: fresh, HostStopped: true, HostExitReason: "stop"}, false, SessionAsleep},
		{"clean external exit", Registration{HeartbeatAt: fresh, EndedAt: fresh}, false, SessionPendingDeletion},
		{"retired worker", Registration{Agent: true, HeartbeatAt: fresh, EndedAt: fresh}, false, SessionPendingDeletion},
		{"terminal retained sidecar", Registration{HeartbeatAt: fresh}, true, SessionActiveOn},
		{"stale terminal retained sidecar", Registration{HeartbeatAt: stale}, true, SessionPendingDeletion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeriveSessionLifecycle(tc.reg, tc.hidden, testNow); got != tc.want {
				t.Fatalf("lifecycle = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSessionLifecycleIndexSidecarAndClockContract(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	now := testNow
	reg := register(t, dir, "hosted", root, now)
	reg.Hosted, reg.HostStopped = true, true
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	if err := WriteSessionHidden(dir, reg.ReplyID, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(SessionDir(dir, reg.ReplyID), SessionVisibilityFile)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	src := newFakeSource()
	idx, _ := newTestIndex(t, dir, src, &now)
	t.Cleanup(idx.Close)
	idx.Refresh()
	first, ok := idx.Session(reg.ReplyID)
	if !ok || !first.Hidden || first.Lifecycle != SessionArchived || !first.Live {
		t.Fatalf("initial projection = %+v", first)
	}
	// Registration-only writers, including old fixed-shape writers, must not own visibility.
	reg.HostPID = 42
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	idx.Reread(reg.ReplyID)
	idx.Settle()
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("registration rewrite changed sidecar bytes")
	}
	if hidden, err := ReadSessionHidden(dir, reg.ReplyID); err != nil || !hidden {
		t.Fatalf("restored hidden = %v, %v", hidden, err)
	}
	archived, _ := idx.Session(reg.ReplyID)
	if err := WriteSessionHidden(dir, reg.ReplyID, false); err != nil {
		t.Fatal(err)
	}
	idx.Reread(reg.ReplyID)
	idx.Settle()
	unhidden, _ := idx.Session(reg.ReplyID)
	if unhidden.Hidden || unhidden.Lifecycle != SessionAsleep || unhidden.Rev <= archived.Rev {
		t.Fatalf("sidecar-only revision = %+v, previous = %+v", unhidden, archived)
	}
	if err := WriteSessionHidden(dir, reg.ReplyID, true); err != nil {
		t.Fatal(err)
	}
	idx.Reread(reg.ReplyID)
	idx.Settle()
	archived, _ = idx.Session(reg.ReplyID)
	now = now.Add(LiveWindow + time.Second)
	aged, _ := idx.Session(reg.ReplyID)
	if aged.Live || aged.Lifecycle != SessionArchived {
		t.Fatalf("aged archive = %+v", aged)
	}
	if err := WriteSessionHidden(dir, reg.ReplyID, false); err != nil {
		t.Fatal(err)
	}
	idx.Reread(reg.ReplyID)
	idx.Settle()
	visible, _ := idx.Session(reg.ReplyID)
	if visible.Hidden || visible.Lifecycle != SessionAsleep || visible.Rev <= archived.Rev {
		t.Fatalf("sidecar reread = %+v, previous = %+v", visible, archived)
	}
	now = testNow
	awake, _ := idx.Session(reg.ReplyID)
	if !awake.Live || awake.Lifecycle != SessionAsleep {
		t.Fatalf("clock-only projection = %+v", awake)
	}
	// A retained sidecar adds no prune exemption for an otherwise eligible row.
	reg.Hosted = false
	reg.HeartbeatAt = stampFor(testNow.Add(-RegistryRetention - time.Hour))
	reg.RegisteredAt = reg.HeartbeatAt
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	if err := WriteSessionHidden(dir, reg.ReplyID, true); err != nil {
		t.Fatal(err)
	}
	if n := PruneRegistrations(dir, testNow, RegistryRetention); n != 1 {
		t.Fatalf("pruned = %d, want 1", n)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("eligible session sidecar survived prune: %v", err)
	}
}

// Exercise both stale registration shapes, with visibility and heartbeat
// variants. None of these rows carries ended_at on disk.
func closedLifecycleSessions(now time.Time, project string) []Session {
	var sessions []Session
	for _, stopped := range []bool{false, true} {
		for _, hidden := range []bool{false, true} {
			for _, fresh := range []bool{false, true} {
				beat := now.Add(-LiveWindow - time.Minute)
				if fresh {
					beat = now
				}
				sessions = append(sessions, Session{Registration: Registration{
					ReplyID: fmt.Sprintf("closed%t%t%t", stopped, hidden, fresh),
					Project: project, Harness: "claude", Hosted: true,
					HostStopped: stopped, HostPID: 123,
					HeartbeatAt: stampFor(beat), RegisteredAt: stampFor(now.Add(-time.Hour)),
				}, Hidden: hidden})
			}
		}
	}
	return sessions
}

// The runner can still report ownership while a close is being published;
// authoritative closed metadata wins even over that and a fresh heartbeat.
type closedLifecycleHost struct{ *stubAgentMetaHost }

func (*closedLifecycleHost) OwnsLive(string) bool { return true }

func closedLifecycleFixture(t *testing.T) (*pageFixture, []Session) {
	t.Helper()
	var sessions []Session
	host := &closedLifecycleHost{&stubAgentMetaHost{records: map[string]AgentRecordSnapshot{}}}
	f := startPageFixture(t, func(o *DaemonOptions) {
		// These sessions intentionally seed stale disk registrations with
		// in-memory stub records only (no wsmeta record). Seed the committed
		// 0.56 floor through the production floor writer so the daemon starts
		// as a post-cutover compatible restart instead of a first-crossing
		// candidate that the fail-closed holder-cutover preflight would refuse.
		if err := updateMinorFloor(o.Dir, "0.56.0", MinorVersion{}, false, false); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		reg, err := ReadRegistration(o.Dir, "livesession")
		if err != nil {
			t.Fatal(err)
		}
		sessions = closedLifecycleSessions(now, reg.Project)
		for _, s := range sessions {
			if err := WriteRegistration(o.Dir, s.Registration); err != nil {
				t.Fatal(err)
			}
			if s.Hidden {
				if err := WriteSessionHidden(o.Dir, s.ReplyID, true); err != nil {
					t.Fatal(err)
				}
			}
			host.records[s.ReplyID] = AgentRecordSnapshot{ReplyID: s.ReplyID, Lead: true, ClosedAt: stampFor(now.Add(-time.Hour))}
		}
		o.Agents = host
	})
	return f, sessions
}

func TestSessionLifecycleClosedMetadataProjection(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	sessions := closedLifecycleSessions(testNow, root)
	closedAt := stampFor(testNow.Add(-time.Hour))
	idx := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Now: func() time.Time { return testNow },
		OwnedLive: func(string) bool { return true }, ClosedAt: func(string) string { return closedAt },
	})
	for _, s := range sessions {
		if err := WriteRegistration(dir, s.Registration); err != nil {
			t.Fatal(err)
		}
		if s.Hidden {
			if err := WriteSessionHidden(dir, s.ReplyID, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(idx.Close)
	idx.Refresh()
	idx.Settle() // Join cold setup reads before measuring projections.
	d := &Daemon{index: idx, agents: &closedLifecycleHost{&stubAgentMetaHost{records: map[string]AgentRecordSnapshot{}}}}
	host := d.agents.(*closedLifecycleHost)
	for _, s := range sessions {
		host.records[s.ReplyID] = AgentRecordSnapshot{ClosedAt: closedAt}
	}
	before := wsstate.FileIOCounters()
	for _, original := range sessions {
		s, ok := idx.Session(original.ReplyID)
		if !ok || s.EndedAt != closedAt || s.Live || s.HostPID != 0 || s.Lifecycle != SessionPendingDeletion {
			t.Fatalf("%s projection = %+v, found=%v", original.ReplyID, s, ok)
		}
		if DeriveSessionLifecycle(s.Registration, s.Hidden, testNow) != SessionPendingDeletion {
			t.Fatal("registration re-derivation resurrected closed session")
		}
		if d.regLive(original.Registration, testNow) || d.regOwned(original.Registration) {
			t.Fatalf("%s still live/owned", s.ReplyID)
		}
	}
	for _, s := range idx.Sessions() {
		if s.Live || s.Lifecycle != SessionPendingDeletion {
			t.Fatalf("sessions projection = %+v", s)
		}
	}
	after := wsstate.FileIOCounters()
	if delta := after["file_io_total"] - before["file_io_total"]; delta != 0 {
		t.Fatalf("interactive lifecycle projections performed %d file operations, want 0", delta)
	}
	t.Log("interactive lifecycle projections: 0 file operations")
	for _, s := range sessions {
		reg, err := ReadRegistration(dir, s.ReplyID)
		if err != nil || reg.EndedAt != "" {
			t.Fatalf("projection changed registration on disk: %+v %v", reg, err)
		}
	}
}
