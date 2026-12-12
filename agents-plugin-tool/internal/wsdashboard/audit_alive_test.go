package wsdashboard

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestAuditRegistryAliveUsesMembershipAndExplicitClosure(t *testing.T) {
	now := time.Now()
	old := now.Add(-365 * 24 * time.Hour).Format(time.RFC3339)
	d := &Daemon{index: &Index{opts: IndexOptions{Now: func() time.Time { return now }},
		sessions: map[string]*indexEntry{}}}
	for _, tc := range []struct {
		name   string
		reg    Registration
		hidden bool
		want   bool
	}{
		{"registered", Registration{ReplyID: "registered", RegisteredAt: old}, false, true},
		{"parked", Registration{ReplyID: "parked", Hosted: true, HostStopped: true, HostExitReason: "idle_timeout", RegisteredAt: old}, false, true},
		{"archived", Registration{ReplyID: "archived", Hosted: true, RegisteredAt: old}, true, true},
		{"closed", Registration{ReplyID: "closed", Hosted: true, EndedAt: old}, false, false},
		{"retired", Registration{ReplyID: "retired", EndedAt: old}, false, false},
	} {
		d.index.sessions[tc.name] = &indexEntry{session: Session{Registration: tc.reg, Hidden: tc.hidden}}
		d.index.publishRowsForTest()
		before := wsstate.FileIOCounters()
		got := d.auditRegistryAlive(tc.name)
		after := wsstate.FileIOCounters()
		if got != tc.want {
			t.Errorf("%s alive=%v want=%v", tc.name, got, tc.want)
		}
		if n := after["file_io_total"] - before["file_io_total"]; n != 0 {
			t.Errorf("%s: IsAlive performed %d file operations", tc.name, n)
		}
	}
	delete(d.index.sessions, "registered")
	d.index.publishRowsForTest()
	if d.auditRegistryAlive("registered") || d.auditRegistryAlive("missing") {
		t.Fatal("deleted/missing session alive")
	}
	d.index = nil
	if d.auditRegistryAlive("parked") {
		t.Fatal("missing registry claims session alive")
	}
}
