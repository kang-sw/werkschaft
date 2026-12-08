package wsdashboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func inboxListingOps() int64 {
	var total int64
	for site, n := range wsstate.FileIOCounters() {
		if strings.HasPrefix(site, "file_io_site:wsinbox/") &&
			(strings.HasSuffix(site, ":stat") || strings.HasSuffix(site, ":read_dir")) {
			total += n
		}
	}
	return total
}

func TestEntryFilesDerivedInboxWarmListingsAndFreshness(t *testing.T) {
	stateDir, replyID := t.TempDir(), "session"
	dir := sessionInbox(stateDir, replyID)
	d := &Daemon{dir: stateDir}
	files := newEntryFiles()
	check := func(heldCount, drainedCount int) {
		t.Helper()
		held, hc, he := files.readHeldComplete(replyID, dir)
		drained, dc, de := files.readDrainedComplete("session", dir)
		if he != nil || de != nil || !hc || !dc || len(held) != heldCount || len(drained) != drainedCount {
			t.Fatalf("held=%v (%t, %v), drained=%v (%t, %v)", held, hc, he, drained, dc, de)
		}
	}
	check(0, 0)
	before := inboxListingOps()
	for range 10 {
		check(0, 0)
	}
	if got := inboxListingOps() - before; got != 0 {
		t.Fatalf("warm absent derived reads used %d listing operations", got)
	}
	name, _, err := wsinbox.Send(dir, wsinbox.Entry{Parts: []string{"local"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	check(1, 0)
	steered, err := wsinbox.Steer(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	if got, _, _ := files.readHeldComplete(replyID, dir); len(got) != 1 || got[0].Name != steered || !got[0].Entry.Steer {
		t.Fatalf("local steer retained stale held entries: %v", got)
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	check(0, 1)
	before = inboxListingOps()
	for range 10 {
		check(0, 1)
	}
	if got := inboxListingOps() - before; got != 0 {
		t.Fatalf("warm populated derived reads used %d listing operations", got)
	}
	// Direct external writes bypass this process's invalidation counters.
	const external = "20261201T000000.000000000Z-abcdef01.json"
	for _, folder := range []string{dir, wsinbox.DrainedDir(dir)} {
		if err := os.WriteFile(filepath.Join(folder, external), []byte(`{"schemaVersion":1,"parts":["external"]}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check(0, 1) // Derived listings alone have an explicit fallback window.
	d.invalidateInboxNames(replyID)
	check(1, 2) // A targeted external nudge expires both listings immediately.
	const unannounced = "20261201T000001.000000000Z-abcdef02.json"
	for _, folder := range []string{dir, wsinbox.DrainedDir(dir)} {
		if err := os.WriteFile(filepath.Join(folder, unannounced), []byte(`{"schemaVersion":1,"parts":["unannounced"]}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Page/acknowledgement wrappers retain next-check external freshness even
	// when their derived counterparts already warmed a listing.
	held, he := files.readHeld(replyID, dir)
	drained, de := files.readDrained("session", dir)
	if he != nil || de != nil || len(held) != 2 || len(drained) != 3 {
		t.Fatalf("authoritative external delivery: held=%v, %v; drained=%v, %v", held, he, drained, de)
	}
	if err := os.Remove(filepath.Join(dir, external)); err != nil {
		t.Fatal(err)
	}
	d.invalidateInboxNames(replyID)
	check(1, 3)
}

func TestAnswerCheckSpentTurnSkipsInboxIO(t *testing.T) {
	f := startAckFixture(t)
	start := f.turn(ackID, 1_000, "")
	for _, rec := range []ackCheckRecord{{Through: start}, {Through: start - 1, InterruptedAt: start}} {
		f.seedRecord(ackID, rec)
		f.d.checkAnswers(ackID)
		before := inboxListingOps()
		for range 10 {
			f.d.checkAnswers(ackID)
		}
		if got := inboxListingOps() - before; got != 0 {
			t.Fatalf("spent/interrupted turn inspected inbox %d times", got)
		}
		if got := f.record(ackID); got != rec {
			t.Fatalf("spent/interrupted record changed: %v, want %v", got, rec)
		}
	}
}

func TestAnswerCheckSeesExternalClaimsDespiteWarmAbsence(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "inbox")
	if holdsMessages(dir) {
		t.Fatal("empty inbox holds messages")
	}
	// Explicitly warm even the opt-in absence before a different process
	// publishes a claim without delivering its nudge.
	if _, err := wsinbox.ClaimNamesWithin(dir, time.Hour); err != nil {
		t.Fatal(err)
	}
	claims := wsinbox.ClaimDir(dir)
	if err := os.MkdirAll(claims, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(claims, "20261201T000000.000000000Z-abcdef01.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion":1,"parts":["not delivered"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !holdsMessages(dir) {
		t.Fatal("write-authorizing gate missed an external pending claim")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if holdsMessages(dir) {
		t.Fatal("write-authorizing gate retained an externally removed claim")
	}
}
