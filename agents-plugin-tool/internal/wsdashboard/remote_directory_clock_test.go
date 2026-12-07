package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wsremote"
	"testing"
	"time"
)

func TestRemoteDirectoryOwnedHeartbeatIsNotActivity(t *testing.T) {
	d := authFixture(t)
	now := time.Now().UTC()
	d.index = NewIndex(IndexOptions{Dir: d.dir, Now: func() time.Time { return now }, OwnedLive: func(string) bool { return true }})
	d.rail = newRailLister(nil, nil, nil)
	s := remoteTestSession("session", d.dir)
	s.Hosted = true
	activity := now.Add(-time.Hour).Truncate(time.Second)
	s.RegisteredAt = activity.Add(-time.Hour).Format(time.RFC3339Nano)
	s.LastCallAt = activity.Format(time.RFC3339Nano)
	s.HeartbeatAt = s.RegisteredAt
	remotePutSession(d, s)
	provider := d.RemoteSessionDirectory(nil)
	before := provider.ListSessions()
	if len(before) != 1 || !before[0].UpdatedAt.Equal(activity) {
		t.Fatalf("activity: %+v", before)
	}
	for i := 0; i < 100; i++ {
		now = now.Add(time.Second)
		sessions := d.index.Sessions()
		if len(sessions) != 1 || !sessions[0].Live || sessions[0].HeartbeatAt != now.Format(time.RFC3339) {
			t.Fatalf("liveness: %+v", sessions)
		}
		after := provider.ListSessions()
		up, rm := wsremote.DiffSessionDirectories(before, after)
		if len(up)+len(rm) != 0 || !after[0].UpdatedAt.Equal(activity) {
			t.Fatalf("idle delta: %+v %v", up, rm)
		}
	}
	s.Label = "changed"
	s.LastCallAt = now.Format(time.RFC3339Nano)
	remotePutSession(d, s)
	up, _ := wsremote.DiffSessionDirectories(before, provider.ListSessions())
	if len(up) != 1 || !up[0].UpdatedAt.Equal(now) {
		t.Fatalf("real update: %+v", up)
	}
}
