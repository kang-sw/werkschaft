package wsdashboard

import (
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRefreshKnownStampBackstop(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	register(t, dir, "knownlive", project, testNow)
	ended := register(t, dir, "knownended", project, testNow)
	ended.EndedAt = stampFor(testNow)
	if err := WriteRegistration(dir, ended); err != nil {
		t.Fatal(err)
	}
	x := registrationIndex(t, dir)
	x.Refresh()
	x.Settle() // Join deferred startup hydration before measuring the backstop.
	reads := 0
	x.registrationRead = func(dir, id string) (Registration, error) { reads++; return ReadRegistrationFresh(dir, id) }
	scheduled := map[string]int{}
	x.registrationReread = func(id string) { scheduled[id]++ }
	before := wsstate.FileIOCounters()
	x.RefreshKnown()
	after := wsstate.FileIOCounters()
	if len(scheduled) != 0 {
		t.Fatalf("unchanged rows scheduled: %v", scheduled)
	}
	if n := registrationIO(before, after, "", "read_dir"); n != 0 {
		t.Fatalf("periodic listings: %d", n)
	}
	if reads != 0 {
		t.Fatalf("unchanged registration reads: %d", reads)
	}
	for _, id := range []string{"knownlive", "knownended"} {
		at := time.Now().Add(-2 * time.Hour)
		if err := os.Chtimes(SessionDir(dir, id), at, at); err != nil {
			t.Fatal(err)
		}
	}
	x.RefreshKnown()
	if scheduled["knownlive"] != 1 || scheduled["knownended"] != 0 {
		t.Fatalf("changed stamps scheduled: %v", scheduled)
	}
	register(t, dir, "offlineknown", project, testNow)
	scheduled = map[string]int{}
	x.RefreshKnown()
	if scheduled["offlineknown"] != 0 {
		t.Fatal("backstop discovered offline directory")
	}
	if _, ok := x.Session("offlineknown"); ok {
		t.Fatal("offline row already indexed")
	}
	x.RefreshSession("offlineknown") // targeted read used by writer nudges
	if _, ok := x.Session("offlineknown"); !ok {
		t.Fatal("targeted nudge did not discover row")
	}
	register(t, dir, "nextstartup", project, testNow)
	next := registrationIndex(t, dir)
	next.Refresh()
	if _, ok := next.Session("nextstartup"); !ok {
		t.Fatal("startup listing did not discover row")
	}
}

func TestRegistrationNudgeDiscoversKnownWithoutListing(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	x := registrationIndex(t, dir)
	x.Refresh()
	x.Settle() // Join deferred startup hydration before measuring the backstop.
	var pending []string
	x.registrationReread = func(id string) { pending = append(pending, id) }
	before := wsstate.FileIOCounters()
	register(t, dir, "nudgedknown", project, testNow)
	if len(pending) != 1 || pending[0] != "nudgedknown" {
		t.Fatalf("writer nudge: %v", pending)
	}
	// Release the captured writer nudge after WriteRegistration releases its lock.
	x.RefreshSession(pending[0])
	if _, ok := x.Session("nudgedknown"); !ok {
		t.Fatal("writer nudge failed to discover row")
	}
	if n := registrationIO(before, wsstate.FileIOCounters(), "", "read_dir"); n != 0 {
		t.Fatalf("writer discovery listings: %d", n)
	}
}
