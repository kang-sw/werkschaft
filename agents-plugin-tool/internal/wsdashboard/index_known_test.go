package wsdashboard

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// writeRegistrationOutOfBand replaces a registration file without the
// in-process notify WriteRegistration performs, then backdates the session
// directory so the stamp RefreshKnown compares always differs.
func writeRegistrationOutOfBand(t *testing.T, dir string, reg Registration, dirAt time.Time) {
	t.Helper()
	raw, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(RegistrationPath(dir, reg.ReplyID), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(SessionDir(dir, reg.ReplyID), dirAt, dirAt); err != nil {
		t.Fatal(err)
	}
}

func indexEntryStamps(x *Index, id string) (observed, dir wsstate.DirStamp) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if entry := x.sessions[id]; entry != nil {
		return entry.observedStamp, entry.dirStamp
	}
	return wsstate.DirStamp{}, wsstate.DirStamp{}
}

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

// Owned rows contribute zero session-dir stats to RefreshKnown (exactly one
// OwnedLive decision call after the snapshot); handed-off, Hosted-persisted
// and plain unowned rows keep immediate revalidation of out-of-band writes,
// replacements and deletes. Memory-sourced owned reads must not zero the
// observed stamp, or the first post-handoff backstop would miss a deletion.
func TestRefreshKnownOwnedLiveSkipsStatAndHandoffRevalidates(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	ownedReg := register(t, dir, "ownedknown", project, testNow)
	hostedReg := register(t, dir, "hostedknown", project, testNow)
	hostedReg.Hosted = true
	if err := WriteRegistration(dir, hostedReg); err != nil {
		t.Fatal(err)
	}
	plainReg := register(t, dir, "plainknown", project, testNow)

	owned := map[string]bool{"ownedknown": true}
	calls := map[string]int{}
	x := registrationIndex(t, dir)
	x.opts.OwnedLive = func(id string) bool { calls[id]++; return owned[id] }
	var scheduled []string
	x.registrationReread = func(id string) { scheduled = append(scheduled, id) }
	x.Refresh()
	x.Settle()
	if stamp, _ := indexEntryStamps(x, "ownedknown"); stamp.Identity == "" {
		t.Fatal("setup: owned row observed stamp is zero")
	}
	statDelta := func(before map[string]int64) int64 {
		return registrationIO(before, wsstate.FileIOCounters(), "", "stat")
	}

	// Baseline: two unowned rows statted, the owned row contributes none.
	scheduled, calls = nil, map[string]int{}
	before := wsstate.FileIOCounters()
	x.RefreshKnown()
	if len(scheduled) != 0 {
		t.Fatalf("unchanged rows scheduled: %v", scheduled)
	}
	if n := statDelta(before); n != 2 {
		t.Fatalf("baseline dir stats=%d, want 2 (hosted+plain only)", n)
	}
	for _, id := range []string{"ownedknown", "hostedknown", "plainknown"} {
		if calls[id] != 1 {
			t.Fatalf("OwnedLive calls for %s = %d, want exactly the decision call", id, calls[id])
		}
	}

	// A current in-process writer change is visible synchronously, and the
	// backstop still skips the owned row's stat.
	writerReg := ownedReg
	writerReg.HostStopped = true
	if err := WriteRegistration(dir, writerReg); err != nil {
		t.Fatal(err)
	}
	if raw, ok := x.Registration("ownedknown"); !ok || !raw.HostStopped {
		t.Fatalf("in-process writer change not visible: %+v, %v", raw, ok)
	}
	scheduled, calls = nil, map[string]int{}
	before = wsstate.FileIOCounters()
	x.RefreshKnown()
	if len(scheduled) != 0 || calls["ownedknown"] != 1 {
		t.Fatalf("writer phase: scheduled=%v ownedCalls=%d", scheduled, calls["ownedknown"])
	}
	if n := statDelta(before); n != 2 {
		t.Fatalf("writer phase dir stats=%d, want 2", n)
	}

	// An out-of-band write while owned is deferred: no stat, no schedule.
	externalReg := writerReg
	externalReg.HostExitReason = "external-write"
	writeRegistrationOutOfBand(t, dir, externalReg, time.Now().Add(-2*time.Hour))
	scheduled, calls = nil, map[string]int{}
	before = wsstate.FileIOCounters()
	x.RefreshKnown()
	if len(scheduled) != 0 {
		t.Fatalf("owned external write scheduled before handoff: %v", scheduled)
	}
	if n := statDelta(before); n != 2 {
		t.Fatalf("owned external phase dir stats=%d, want 2", n)
	}

	// An owned full read reuses raw RAM with a zero stamp; the preserved
	// observed stamp is what lets the handoff below detect the write.
	reads := 0
	x.registrationRead = func(dir, id string) (Registration, error) {
		reads++
		return ReadRegistrationFresh(dir, id)
	}
	stampBefore, _ := indexEntryStamps(x, "ownedknown")
	x.RefreshSession("ownedknown")
	if reads != 0 {
		t.Fatalf("owned full read reached the registration seam: %d", reads)
	}
	if raw, _ := x.Registration("ownedknown"); raw.HostExitReason != "" {
		t.Fatalf("deferred external write leaked into owned read: %+v", raw)
	}
	if stampAfter, _ := indexEntryStamps(x, "ownedknown"); stampAfter != stampBefore {
		t.Fatalf("memory read clobbered observed stamp: %v -> %v", stampBefore, stampAfter)
	}

	// Handoff: the very next backstop stats the row, detects the preserved-
	// stamp difference, and revalidates from disk immediately.
	owned["ownedknown"] = false
	scheduled, reads = nil, 0
	before = wsstate.FileIOCounters()
	x.RefreshKnown()
	if len(scheduled) != 1 || scheduled[0] != "ownedknown" {
		t.Fatalf("handoff scheduled=%v, want [ownedknown]", scheduled)
	}
	if n := statDelta(before); n != 3 {
		t.Fatalf("handoff dir stats=%d, want 3 (all rows unowned)", n)
	}
	x.RefreshSession("ownedknown")
	if reads != 1 {
		t.Fatalf("handoff revalidation reads=%d, want 1 disk read", reads)
	}
	if raw, _ := x.Registration("ownedknown"); raw.HostExitReason != "external-write" || !raw.HostStopped {
		t.Fatalf("handoff did not surface external write: %+v", raw)
	}

	// Hosted=true persisted rows without ownership are statted: an external
	// delete is scheduled at once and applied by the targeted read.
	if err := os.RemoveAll(SessionDir(dir, "hostedknown")); err != nil {
		t.Fatal(err)
	}
	scheduled = nil
	x.RefreshKnown()
	if len(scheduled) != 1 || scheduled[0] != "hostedknown" {
		t.Fatalf("hosted delete scheduled=%v, want [hostedknown]", scheduled)
	}
	x.RefreshSession("hostedknown")
	if _, ok := x.Registration("hostedknown"); ok {
		t.Fatal("deleted hosted row still indexed")
	}

	// A plain unowned row replaced out-of-band is likewise revalidated.
	if err := os.RemoveAll(SessionDir(dir, "plainknown")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(SessionDir(dir, "plainknown"), 0o755); err != nil {
		t.Fatal(err)
	}
	replReg := plainReg
	replReg.HostStopped = true
	writeRegistrationOutOfBand(t, dir, replReg, time.Now().Add(-3*time.Hour))
	scheduled = nil
	x.RefreshKnown()
	if len(scheduled) != 1 || scheduled[0] != "plainknown" {
		t.Fatalf("plain replacement scheduled=%v, want [plainknown]", scheduled)
	}
	x.RefreshSession("plainknown")
	if raw, _ := x.Registration("plainknown"); !raw.HostStopped {
		t.Fatalf("plain replacement not applied: %+v", raw)
	}

	// Startup listing agrees: external content present, deleted row absent.
	next := registrationIndex(t, dir)
	next.Refresh()
	next.Settle()
	if raw, ok := next.Registration("ownedknown"); !ok || raw.HostExitReason != "external-write" {
		t.Fatalf("startup lost external write: %+v, %v", raw, ok)
	}
	if _, ok := next.Registration("hostedknown"); ok {
		t.Fatal("startup resurrected deleted hosted row")
	}
	if raw, ok := next.Registration("plainknown"); !ok || !raw.HostStopped {
		t.Fatalf("startup lost replacement: %+v, %v", raw, ok)
	}
}

// The snapshot RefreshKnown takes carries no ownership verdict: the single
// OwnedLive invocation at decision time is authoritative. A handoff landing
// between the snapshot and that decision must stat and schedule at once.
func TestRefreshKnownOwnedLiveDecisionRecheckAfterSnapshot(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	register(t, dir, "decisionknown", project, testNow)
	x := registrationIndex(t, dir)
	var scheduled []string
	x.registrationReread = func(id string) { scheduled = append(scheduled, id) }
	x.Refresh()
	x.Settle()

	at := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(SessionDir(dir, "decisionknown"), at, at); err != nil {
		t.Fatal(err)
	}
	calls := 0
	owned := true
	x.opts.OwnedLive = func(string) bool {
		calls++
		owned = false // handoff lands after the snapshot, before the decision
		return owned
	}
	before := wsstate.FileIOCounters()
	x.RefreshKnown()
	if calls != 1 {
		t.Fatalf("decision OwnedLive calls=%d, want exactly 1", calls)
	}
	if n := registrationIO(before, wsstate.FileIOCounters(), "", "stat"); n != 1 {
		t.Fatalf("decision dir stats=%d, want 1 post-handoff stat", n)
	}
	if len(scheduled) != 1 || scheduled[0] != "decisionknown" {
		t.Fatalf("decision scheduled=%v, want [decisionknown]", scheduled)
	}

	// Once the targeted read applies the new stamp, the backstop is quiet
	// again (still exactly one decision call per pass).
	x.RefreshSession("decisionknown")
	scheduled = nil
	callsBefore := calls
	x.RefreshKnown()
	if calls != callsBefore+1 {
		t.Fatalf("second pass decision calls=%d, want %d", calls, callsBefore+1)
	}
	if len(scheduled) != 0 {
		t.Fatalf("unchanged row rescheduled after apply: %v", scheduled)
	}
}

// Persisted variant of the zero-stamp guard: an owned memory read persists
// no zero identity over the aged stamp a disk read certified, so after a
// handoff an external deletion still differs from the preserved stamp.
func TestRefreshKnownOwnedLivePersistedZeroStampSurvivesMemoryRead(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	now := time.Now().Truncate(time.Millisecond)
	reg := register(t, dir, "persistowned", project, now)
	ageRegistration(t, dir, "persistowned")
	owned := map[string]bool{"persistowned": true}
	calls := 0
	x := NewIndex(IndexOptions{
		Dir: dir, Source: newFakeSource(), Now: func() time.Time { return now },
		LabelLookup: func(string) string { return "" }, SessionIndex: meta,
		OwnedLive: func(id string) bool { calls++; return owned[id] },
	})
	var scheduled []string
	x.registrationReread = func(id string) { scheduled = append(scheduled, id) }
	x.listenRegistrations()
	t.Cleanup(x.Close)
	x.Refresh()
	x.Settle()

	observed, dirStamp := indexEntryStamps(x, "persistowned")
	if observed.Identity == "" || dirStamp.Identity == "" {
		t.Fatalf("setup stamps observed=%+v dir=%+v, want aged non-zero", observed, dirStamp)
	}
	if row := loadIndexSnapshot(t, meta).SessionIndex["persistowned"]; row.DirIdentity != dirStamp.Identity {
		t.Fatalf("persisted identity=%q, want aged %q", row.DirIdentity, dirStamp.Identity)
	}

	writer := reg
	writer.HostStopped = true
	if err := WriteRegistration(dir, writer); err != nil {
		t.Fatal(err)
	}
	if raw, ok := x.Registration("persistowned"); !ok || !raw.HostStopped {
		t.Fatalf("in-process writer change not visible: %+v, %v", raw, ok)
	}
	reads := 0
	x.registrationRead = func(dir, id string) (Registration, error) {
		reads++
		return ReadRegistrationFresh(dir, id)
	}
	x.RefreshSession("persistowned")
	if reads != 0 {
		t.Fatalf("owned memory read reached the registration seam: %d", reads)
	}
	if gotObserved, gotDir := indexEntryStamps(x, "persistowned"); gotObserved != observed || gotDir != dirStamp {
		t.Fatalf("zero stamp clobbered persisted stamps: observed %v->%v dir %+v->%+v",
			observed, gotObserved, dirStamp, gotDir)
	}

	if err := os.RemoveAll(SessionDir(dir, "persistowned")); err != nil {
		t.Fatal(err)
	}
	owned["persistowned"] = false
	scheduled, calls = nil, 0
	before := wsstate.FileIOCounters()
	x.RefreshKnown()
	if calls != 1 {
		t.Fatalf("decision OwnedLive calls=%d, want exactly 1", calls)
	}
	if n := registrationIO(before, wsstate.FileIOCounters(), "", "stat"); n != 1 {
		t.Fatalf("decision dir stats=%d, want 1 post-handoff stat", n)
	}
	if len(scheduled) != 1 || scheduled[0] != "persistowned" {
		t.Fatalf("persisted delete scheduled=%v, want [persistowned]", scheduled)
	}
	x.RefreshSession("persistowned")
	if _, ok := x.Registration("persistowned"); ok {
		t.Fatal("deleted persisted row still indexed")
	}
	if _, ok := loadIndexSnapshot(t, meta).SessionIndex["persistowned"]; ok {
		t.Fatal("deleted persisted row still in session index")
	}
}
