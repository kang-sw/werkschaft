package wsdashboard

import (
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestMailboxActiveRosterReadinessAndSingleUpdates(t *testing.T) {
	wsmailbox.ResetActiveSessions()
	t.Cleanup(wsmailbox.ResetActiveSessions)
	dir := t.TempDir()
	now := testNow
	src := newFakeSource()
	register(t, dir, "alpha", t.TempDir(), now)
	register(t, dir, "bravo", t.TempDir(), now.Add(-time.Hour))
	idx, _ := newTestIndex(t, dir, src, &now)
	defer idx.Close()
	idx.Refresh()
	idx.Settle() // Join cold setup reads before the file-I/O measurement.
	d := &Daemon{index: idx}
	d.syncMailboxActiveSession("alpha")
	if d.mailboxActive.ready {
		t.Fatal("partial initial callback armed roster")
	}
	d.syncMailboxActiveSessions()
	if !d.mailboxActive.ready || len(d.mailboxActive.replyIDs) != 1 {
		t.Fatal("full live roster", d.mailboxActive.replyIDs)
	}
	old := d.mailboxActive.replyIDs
	reads := src.readCounts()
	before := wsstate.FileIOCounters()
	d.syncMailboxActiveSession("missing")
	d.syncMailboxActiveSession("alpha")
	if !reflect.DeepEqual(reads, src.readCounts()) || !reflect.DeepEqual(before, wsstate.FileIOCounters()) {
		t.Fatal("single membership update performed file reads")
	}
	if _, ok := old["alpha"]; !ok {
		t.Fatal("published map mutated")
	}
	now = now.Add(LiveWindow + time.Minute)
	idx.RefreshClock()
	if _, ok := d.mailboxActive.replyIDs["alpha"]; !ok {
		t.Fatal("clock expiry should remain protective until refresh")
	}
	d.syncMailboxActiveSessions()
	if len(d.mailboxActive.replyIDs) != 0 {
		t.Fatal("periodic roster did not expire stale member")
	}
	register(t, dir, "bravo", t.TempDir(), now)
	idx.Refresh()
	d.syncMailboxActiveSession("bravo")
	if _, ok := d.mailboxActive.replyIDs["bravo"]; !ok {
		t.Fatal("single new live member missing")
	}
}
