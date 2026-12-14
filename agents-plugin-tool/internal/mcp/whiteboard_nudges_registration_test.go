package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWhiteboardNudgeRegistrationReaderAuthoritativeMissNoDiskFallback(t *testing.T) {
	f := newNudgeFixture(t)
	caches := NewSessionRecordCaches()
	t.Cleanup(func() { _ = caches.Close() })
	caches.now = func() time.Time { return nudgeNow }
	f.n.ShareSessionRecords(caches)
	// Warm the session identity cache so deliveryGate measures registration I/O alone.
	if _, ok := f.n.initialIdentity(f.target); !ok {
		t.Fatal("identity warmup failed")
	}

	var readerCalls, lookupCalls int
	f.n.SetRegistrationLookup(func(string) (wsdashboard.Registration, bool) {
		lookupCalls++
		return f.row, true
	})
	readerErr := os.ErrNotExist
	f.n.SetRegistrationReader(func(id string) (wsdashboard.Registration, error) {
		readerCalls++
		if id != f.row.ReplyID {
			t.Fatalf("unexpected replyID %q, want %q", id, f.row.ReplyID)
		}
		if readerErr != nil {
			return wsdashboard.Registration{}, readerErr
		}
		return f.row, nil
	})

	// Even with a live registration.json on disk and a matching legacy lookup,
	// os.ErrNotExist from SetRegistrationReader is authoritative with zero disk fallback.
	before := wsstate.FileIOCounters()
	if _, err := f.n.initialRegistration(f.row.ReplyID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("initialRegistration err = %v, want os.ErrNotExist", err)
	}
	if f.n.registrationEligible(f.target) {
		t.Fatal("registrationEligible accepted authoritative reader os.ErrNotExist")
	}
	gate := f.n.deliveryGate(f.target)
	if gate() {
		t.Fatal("deliveryGate accepted authoritative reader os.ErrNotExist")
	}
	next, presence := f.n.processBoard(f.target, nudgeNow.Add(8*time.Hour))
	after := wsstate.FileIOCounters()
	if presence != nudgeUnknown || !next.Equal(nudgeNow.Add(8*time.Hour+whiteboardNudgeRecoveryInterval)) {
		t.Fatalf("processBoard = (%v, %v), want (%v, nudgeUnknown)", next, presence, nudgeNow.Add(8*time.Hour+whiteboardNudgeRecoveryInterval))
	}
	if got := len(f.queue(t)); got != 0 {
		t.Fatalf("enqueued %d messages despite authoritative os.ErrNotExist", got)
	}
	if readerCalls != 4 || lookupCalls != 0 {
		t.Fatalf("readerCalls=%d lookupCalls=%d, want 4 and 0", readerCalls, lookupCalls)
	}
	if got := registrationSiteIO(before, after, "registry.go", ""); got != 0 {
		t.Fatalf("registry.go I/O = %d, want 0", got)
	}
	if got := registrationSiteIO(before, after, "", ""); got != 0 {
		t.Fatalf("all-site I/O = %d, want 0", got)
	}

	// Non-ErrNotExist reader errors also propagate without legacy or disk fallback.
	errReader := errors.New("synthetic reader failure")
	readerErr = errReader
	before = wsstate.FileIOCounters()
	if _, err := f.n.initialRegistration(f.row.ReplyID); !errors.Is(err, errReader) {
		t.Fatalf("initialRegistration err = %v, want %v", err, errReader)
	}
	after = wsstate.FileIOCounters()
	if lookupCalls != 0 || registrationSiteIO(before, after, "", "") != 0 {
		t.Fatalf("non-ErrNotExist error triggered fallback: lookupCalls=%d io=%d", lookupCalls, registrationSiteIO(before, after, "", ""))
	}

	// Clearing the reader error allows initialRegistration and preflight to use the reader with zero registry I/O.
	readerErr = nil
	before = wsstate.FileIOCounters()
	gotReg, err := f.n.initialRegistration(f.row.ReplyID)
	if err != nil || gotReg.ReplyID != f.row.ReplyID {
		t.Fatalf("initialRegistration = (%+v, %v), want %q", gotReg, err, f.row.ReplyID)
	}
	if !f.n.registrationEligible(f.target) {
		t.Fatal("registrationEligible rejected reader-provided live registration")
	}
	after = wsstate.FileIOCounters()
	if lookupCalls != 0 || registrationSiteIO(before, after, "registry.go", "") != 0 || registrationSiteIO(before, after, "", "") != 0 {
		t.Fatalf("live reader hit legacy/disk: lookupCalls=%d allIO=%d", lookupCalls, registrationSiteIO(before, after, "", ""))
	}
}

func TestWhiteboardNudgeRegistrationReaderArchivedIDNoDiskFallback(t *testing.T) {
	f := newNudgeFixture(t)
	caches := NewSessionRecordCaches()
	t.Cleanup(func() { _ = caches.Close() })
	caches.now = func() time.Time { return nudgeNow }
	f.n.ShareSessionRecords(caches)

	archived := nudgeTarget{key: "nudge-archived-lead", root: f.target.root}
	archivedID := wsmailbox.ReplyID(archived.key)
	nudgeWriteJSON(t, f.n.dirs().partPath(archived.key, partKey), f.record)
	if err := f.n.stores.use(archived.root, archived.key, &wswhiteboard.State{}, true, func(slot *whiteboardSlot) error {
		return slot.board.Update(func(s *wswhiteboard.State) error {
			_, p := wswhiteboard.Apply(s, `<wb:topic name="Work"><wb:log>archived</wb:log><wb:state value="implementing" owner="executor" eta_minutes="1"/></wb:topic>`, wswhiteboard.Env{Now: nudgeNow})
			if len(p) > 0 {
				return errors.New(strings.Join(p, "; "))
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.n.initialIdentity(f.target); !ok {
		t.Fatal("live identity warmup failed")
	}
	if _, ok := f.n.initialIdentity(archived); !ok {
		t.Fatal("archived identity warmup failed")
	}

	off := wsdashboard.CacheGCConfig{Enabled: false}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:          f.n.dir,
		Home:         t.TempDir(),
		Sessions:     registrationOnlySource{},
		PollInterval: time.Hour,
		CacheGC:      &off,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	wstestutil.WaitSignal(t, "daemon initial refresh", d.InitialRefreshDone())
	d.Index().Settle()

	// Seed an archived catalog row whose RowJSON carries a live PID (valid for
	// insights attribution, but ReadIndexedRegistration must still return os.ErrNotExist).
	archivedReg := f.row
	archivedReg.ReplyID = archivedID
	raw, err := json.Marshal(wsdashboard.Session{
		Registration: archivedReg,
		Hidden:       true,
		Lifecycle:    wsdashboard.SessionArchived,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Meta().CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{{
		ReplyID:         archivedID,
		Location:        wsmeta.ArchiveArchived,
		BucketDate:      "20261211",
		ArchiveActivity: nudgeNow.UnixMilli(),
		DateSource:      "activity",
		RowJSON:         raw,
	}}, nil); err != nil {
		t.Fatal(err)
	}

	sessionsRoot := filepath.Join(f.n.dir, "sessions")
	aged := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(sessionsRoot, aged, aged); err != nil {
		t.Fatal(err)
	}

	var lookupCalls int
	f.n.SetRegistrationLookup(func(string) (wsdashboard.Registration, bool) {
		lookupCalls++
		return archivedReg, true
	})
	f.n.SetRegistrationReader(func(id string) (wsdashboard.Registration, error) {
		return d.ReadIndexedRegistration(f.n.dir, id)
	})

	// Cold archived lookup must return os.ErrNotExist without falling back to registry.go.
	before := wsstate.FileIOCounters()
	_, err = f.n.initialRegistration(archivedID)
	after := wsstate.FileIOCounters()
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cold archived initialRegistration err = %v, want os.ErrNotExist", err)
	}
	if lookupCalls != 0 {
		t.Fatalf("archived reader called legacy lookup %d times", lookupCalls)
	}
	if got := registrationSiteIO(before, after, "registry.go", ""); got != 0 {
		t.Fatalf("cold archived lookup hit registry.go (%d ops)", got)
	}
	if got := registrationSiteIO(before, after, "registration_fallback.go", "read_file"); got != 0 {
		t.Fatalf("cold archived lookup read registration files (%d)", got)
	}
	if got := registrationSiteIO(before, after, "registration_fallback.go", "stat"); got != 2 {
		t.Fatalf("cold archived lookup stats = %d, want 2 (sessions root + missing session dir)", got)
	}

	// Warm archived checks use the DirStamp-validated negative cache: only the single
	// sessionsRoot stat runs, with zero SessionDir stats, zero registry.go ops, and zero mail.
	before = wsstate.FileIOCounters()
	if f.n.registrationEligible(archived) {
		t.Fatal("archived target passed registrationEligible")
	}
	after = wsstate.FileIOCounters()
	if got := registrationSiteIO(before, after, "registry.go", ""); got != 0 {
		t.Fatalf("warm archived registrationEligible hit registry.go (%d ops)", got)
	}
	if got := registrationSiteIO(before, after, "registration_fallback.go", "stat"); got != 1 {
		t.Fatalf("warm archived registrationEligible fallback stats = %d, want 1", got)
	}
	if got := registrationSiteIO(before, after, "registration_fallback.go", "read_file"); got != 0 {
		t.Fatalf("warm archived registrationEligible fallback reads = %d, want 0", got)
	}

	before = wsstate.FileIOCounters()
	gate := f.n.deliveryGate(archived)
	gateOK := gate()
	after = wsstate.FileIOCounters()
	if gateOK {
		t.Fatal("archived target passed deliveryGate")
	}
	if got := registrationSiteIO(before, after, "registry.go", ""); got != 0 {
		t.Fatalf("archived deliveryGate hit registry.go (%d ops)", got)
	}

	before = wsstate.FileIOCounters()
	next, presence := f.n.processBoard(archived, nudgeNow.Add(8*time.Hour))
	after = wsstate.FileIOCounters()
	if presence != nudgeUnknown || !next.Equal(nudgeNow.Add(8*time.Hour+whiteboardNudgeRecoveryInterval)) {
		t.Fatalf("archived processBoard = (%v, %v), want (%v, nudgeUnknown)", next, presence, nudgeNow.Add(8*time.Hour+whiteboardNudgeRecoveryInterval))
	}
	if got := registrationSiteIO(before, after, "registry.go", ""); got != 0 {
		t.Fatalf("archived processBoard hit registry.go (%d ops)", got)
	}
	if got := registrationSiteIO(before, after, "registration_fallback.go", "stat"); got != 1 {
		t.Fatalf("archived processBoard fallback stats = %d, want 1", got)
	}

	store, err := (wsmailbox.Paths{}).Store().LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if got := len(store.Queues[archivedID]); got != 0 {
		t.Fatalf("archived lead enqueued %d nudges, want 0", got)
	}

	// Non-archived live indexed session still resolves from RAM and delivers normally.
	d.Index().RefreshSession(f.row.ReplyID)
	d.Index().Settle()
	before = wsstate.FileIOCounters()
	liveReg, err := f.n.initialRegistration(f.row.ReplyID)
	after = wsstate.FileIOCounters()
	if err != nil || liveReg.ReplyID != f.row.ReplyID {
		t.Fatalf("live initialRegistration = (%+v, %v), want %q", liveReg, err, f.row.ReplyID)
	}
	if got := registrationSiteIO(before, after, "registry.go", "") + registrationSiteIO(before, after, "registration_fallback.go", ""); got != 0 {
		t.Fatalf("indexed live registration performed fallback I/O (%d ops)", got)
	}
	_, presence = f.n.processBoard(f.target, nudgeNow.Add(8*time.Hour))
	if presence != nudgePresent || len(f.queue(t)) != 1 {
		t.Fatalf("live lead delivery: presence=%v queue=%d, want nudgePresent and 1", presence, len(f.queue(t)))
	}
}

func TestWhiteboardNudgeLegacyRegistrationLookupCompatibility(t *testing.T) {
	f := newNudgeFixture(t)
	caches := NewSessionRecordCaches()
	t.Cleanup(func() { _ = caches.Close() })
	caches.now = func() time.Time { return nudgeNow }
	f.n.ShareSessionRecords(caches)
	if _, ok := f.n.initialIdentity(f.target); !ok {
		t.Fatal("identity warmup failed")
	}

	hit := false
	var lookupCalls int
	f.n.SetRegistrationLookup(func(id string) (wsdashboard.Registration, bool) {
		lookupCalls++
		if !hit || id != f.row.ReplyID {
			return wsdashboard.Registration{}, false
		}
		return f.row, true
	})

	// Hit from legacy SetRegistrationLookup returns without touching disk.
	hit = true
	before := wsstate.FileIOCounters()
	reg, err := f.n.initialRegistration(f.row.ReplyID)
	after := wsstate.FileIOCounters()
	if err != nil || reg.ReplyID != f.row.ReplyID || lookupCalls != 1 {
		t.Fatalf("legacy hit = (%+v, %v, calls=%d)", reg, err, lookupCalls)
	}
	if got := registrationSiteIO(before, after, "", ""); got != 0 {
		t.Fatalf("legacy hit performed %d file ops, want 0", got)
	}

	// Miss from legacy SetRegistrationLookup falls back to wsdashboard.ReadRegistration on disk.
	hit = false
	before = wsstate.FileIOCounters()
	reg, err = f.n.initialRegistration(f.row.ReplyID)
	after = wsstate.FileIOCounters()
	if err != nil || reg.ReplyID != f.row.ReplyID || lookupCalls != 2 {
		t.Fatalf("legacy miss disk fallback = (%+v, %v, calls=%d)", reg, err, lookupCalls)
	}
	if stats, reads := registrationSiteIO(before, after, "registry.go", "stat"), registrationSiteIO(before, after, "registry.go", "read_file"); stats != 1 || reads != 1 {
		t.Fatalf("legacy miss disk fallback registry I/O = (%d stat, %d read), want (1, 1)", stats, reads)
	}

	// Absent registration.json causes legacy miss fallback to stat disk once and return os.ErrNotExist.
	absentID := wsmailbox.ReplyID("absent-legacy-nudge")
	before = wsstate.FileIOCounters()
	if _, err := f.n.initialRegistration(absentID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy miss absent file = %v, want os.ErrNotExist", err)
	}
	after = wsstate.FileIOCounters()
	if stats := registrationSiteIO(before, after, "registry.go", "stat"); stats != 1 {
		t.Fatalf("legacy miss absent stat = %d, want 1", stats)
	}

	// Binding SetRegistrationReader supersedes SetRegistrationLookup completely.
	var readerCalls int
	f.n.SetRegistrationReader(func(string) (wsdashboard.Registration, error) {
		readerCalls++
		return wsdashboard.Registration{}, os.ErrNotExist
	})
	before = wsstate.FileIOCounters()
	if _, err := f.n.initialRegistration(f.row.ReplyID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("superseding reader = %v, want os.ErrNotExist", err)
	}
	after = wsstate.FileIOCounters()
	if readerCalls != 1 || lookupCalls != 3 || registrationSiteIO(before, after, "", "") != 0 {
		t.Fatalf("reader precedence failed: readerCalls=%d lookupCalls=%d io=%d", readerCalls, lookupCalls, registrationSiteIO(before, after, "", ""))
	}
}

func TestWhiteboardNudgeRegistrationReaderDeliveryFinalFreshAuthoritative(t *testing.T) {
	f := newNudgeFixture(t)
	caches := NewSessionRecordCaches()
	t.Cleanup(func() { _ = caches.Close() })
	caches.now = func() time.Time { return nudgeNow }
	f.n.ShareSessionRecords(caches)
	if _, ok := f.n.initialIdentity(f.target); !ok {
		t.Fatal("identity warmup failed")
	}

	// Reader continues returning the stale live registration throughout, proving
	// deliveryGate's returned closure independently performs ReadRegistrationFresh.
	var readerCalls int
	f.n.SetRegistrationReader(func(id string) (wsdashboard.Registration, error) {
		readerCalls++
		if id != f.row.ReplyID {
			return wsdashboard.Registration{}, os.ErrNotExist
		}
		return f.row, nil
	})

	// 1. Removed registration on disk after preflight: gate() and processBoard reject via fresh stat.
	before := wsstate.FileIOCounters()
	gate := f.n.deliveryGate(f.target)
	afterPreflight := wsstate.FileIOCounters()
	if readerCalls != 1 || registrationSiteIO(before, afterPreflight, "", "") != 0 {
		t.Fatalf("preflight readerCalls=%d io=%d, want 1 and 0", readerCalls, registrationSiteIO(before, afterPreflight, "", ""))
	}
	if err := os.Remove(wsdashboard.RegistrationPath(f.n.dir, f.row.ReplyID)); err != nil {
		t.Fatal(err)
	}
	beforeGate := wsstate.FileIOCounters()
	if gate() {
		t.Fatal("final delivery trusted stale SetRegistrationReader after disk removal")
	}
	afterGate := wsstate.FileIOCounters()
	if stats := registrationSiteIO(beforeGate, afterGate, "registry.go", "stat"); stats != 1 {
		t.Fatalf("final fresh gate stats after removal = %d, want 1", stats)
	}
	if readerCalls != 1 {
		t.Fatalf("gate() unexpectedly re-queried SetRegistrationReader (%d calls)", readerCalls)
	}

	next, presence := f.n.processBoard(f.target, nudgeNow.Add(8*time.Hour))
	if presence != nudgePresent || !next.Equal(nudgeNow.Add(8*time.Hour+whiteboardNudgeRecoveryInterval)) {
		t.Fatalf("processBoard with stale live reader + missing file = (%v, %v)", next, presence)
	}
	if got := len(f.queue(t)); got != 0 {
		t.Fatalf("processBoard enqueued %d messages despite missing disk registration", got)
	}

	// 2. External in-place mutation on disk (HostStopped=true) while ReadRegistration cache is warm
	// and SetRegistrationReader still returns the unstopped row: gate() reads fresh and rejects.
	f.save(t)
	if _, err := wsdashboard.ReadRegistration(f.n.dir, f.row.ReplyID); err != nil {
		t.Fatal(err)
	}
	gate = f.n.deliveryGate(f.target)
	stopped := f.row
	stopped.HostStopped = true
	stopped.HarnessPID = 0
	nudgeWriteJSON(t, wsdashboard.RegistrationPath(f.n.dir, f.row.ReplyID), stopped)
	beforeGate = wsstate.FileIOCounters()
	if gate() {
		t.Fatal("final delivery trusted stale reader / 2s cache over external HostStopped write")
	}
	afterGate = wsstate.FileIOCounters()
	if stats := registrationSiteIO(beforeGate, afterGate, "registry.go", "stat"); stats != 1 {
		t.Fatalf("final fresh gate stats after external edit = %d, want 1", stats)
	}

	// 3. Restored live registration on disk succeeds and delivers one nudge.
	f.save(t)
	gate = f.n.deliveryGate(f.target)
	if !gate() {
		t.Fatal("final fresh gate rejected restored live registration")
	}
	_, presence = f.n.processBoard(f.target, nudgeNow.Add(8*time.Hour))
	if presence != nudgePresent || len(f.queue(t)) != 1 {
		t.Fatalf("restored live delivery: presence=%v queue=%d, want nudgePresent and 1", presence, len(f.queue(t)))
	}
}
