package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func archiveAgentRecord(id string) Record {
	return Record{SchemaVersion: recordSchemaVersion, ReplyID: id, WSKey: "key-" + id, Root: "/workspace", CreatedAt: "2026-12-01T00:00:00Z", ClosedAt: "2026-12-02T00:00:00Z"}
}

func TestArchiveFactsMemoryAndLifecycle(t *testing.T) {
	r := NewRunner(Options{Dir: t.TempDir()})
	defer r.Close()
	for _, id := range []string{"closed", "held", "mini", "companion"} {
		rec := archiveAgentRecord(id)
		switch id {
		case "held":
			rec.ClosedAt = ""
			rec.HandedOffAt = rec.CreatedAt
			rec.HolderID = "holder"
		case "mini":
			rec.CompanionRole = CompanionRoleMiniAssistant
			rec.MiniOwnerReplyID = "owner"
		case "companion":
			rec.CompanionRole = "companion-body"
		}
		rec.Mail = []string{"mail"}
		rec.PendingReports = []PendingReport{{ID: "report"}}
		r.loadClosed(rec)
	}
	resident := archiveAgentRecord("resident")
	r.convs["resident"] = &conv{rec: resident, turn: true, holding: true}
	before := wsstate.FileIOCounters()["file_io_total"]
	facts := r.ArchiveFacts([]string{"closed", "held", "mini", "companion", "resident", "missing"})
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("facts did %d file ops", delta)
	}
	if len(facts) != 5 || !facts["closed"].Retired || facts["held"].Retired || !facts["held"].Busy || facts["mini"].MiniOwnerReplyID != "owner" || facts["companion"].CompanionRole != "companion-body" || !facts["resident"].Resident || !facts["resident"].TurnOpen || !facts["resident"].Busy {
		t.Fatalf("facts=%+v", facts)
	}
	if facts["closed"].UnreadMail != 1 || facts["closed"].PendingReports != 1 || !facts["closed"].CronUnverified {
		t.Fatal(facts["closed"])
	}
	r.mu.Lock()
	delete(r.convs, "resident") // synthetic resident has no loop
	r.mu.Unlock()
}

func TestArchiveDetachAndAdopt(t *testing.T) {
	dir := t.TempDir()
	store, snap := openCutoverTestMeta(t, dir)
	r := NewRunner(Options{Dir: dir})
	r.SetMeta(store, snap)
	defer r.Close()
	for _, closed := range []bool{false, true} {
		id := fmt.Sprint("entry", closed)
		rec := archiveAgentRecord(id)
		if !closed {
			rec.ClosedAt = ""
			rec.Parent = &ParentRef{Kind: ParentConversation, ReplyID: "parent"}
		}
		raw, _ := json.Marshal(rec)
		if err := store.PutRecord(context.Background(), id, "", raw); err != nil {
			t.Fatal(err)
		}
		if err := r.AdoptArchived(id); err != nil {
			t.Fatal(err)
		}
		if err := r.AdoptArchived(id); err != nil {
			t.Fatal(err)
		}
		if r.isParked(id) == closed {
			t.Fatalf("parked=%v closed=%v", r.isParked(id), closed)
		}
		stopped := false
		r.mu.Lock()
		r.parkStop = map[string]func(){id: func() { stopped = true }}
		r.mu.Unlock()
		if err := r.ArchiveDetach(id); err != nil {
			t.Fatal(err)
		}
		if !stopped || r.CronKnown(id) || r.OwnsLive(id) {
			t.Fatal("detach retained runtime ownership")
		}
		if _, ok, err := store.Record(context.Background(), id); err != nil || !ok {
			t.Fatalf("record deleted: %v", err)
		}
		if err := r.AdoptArchived(id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestArchiveDetachRefusesHeldIncompleteAndResident(t *testing.T) {
	for _, kind := range []string{"held", "incomplete", "resident", "turn"} {
		t.Run(kind, func(t *testing.T) {
			r := NewRunner(Options{Dir: t.TempDir()})
			defer r.Close()
			rec := archiveAgentRecord("entry")
			r.loadClosed(rec)
			inbox := wsinbox.Dir(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID))
			switch kind {
			case "held":
				if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"held"}}, time.Now()); err != nil {
					t.Fatal(err)
				}
			case "incomplete":
				if err := os.MkdirAll(inbox, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(inbox, "20261212T000001.000000000Z-0123abcd.json"), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
				wsinbox.InvalidateNames(inbox)
			case "resident":
				r.convs[rec.ReplyID] = &conv{rec: rec}
			case "turn":
				rec.TurnOpen = true
				r.loadClosed(rec)
			}
			err := r.ArchiveDetach(rec.ReplyID)
			delete(r.convs, rec.ReplyID)
			if !errors.Is(err, wsdashboard.ErrArchiveBusy) || !r.CronKnown(rec.ReplyID) {
				t.Fatalf("err=%v known=%v", err, r.CronKnown(rec.ReplyID))
			}
		})
	}
}

func TestArchivePromotionActionEntries(t *testing.T) {
	for _, action := range []string{"open", "conv", "deliver", "reopen", "revive", "takeover"} {
		t.Run(action, func(t *testing.T) {
			r := NewRunner(Options{Dir: t.TempDir()})
			defer r.Close()
			calls := 0
			sentinel := errors.New("promotion failed")
			r.SetArchivePromoter(func(ctx context.Context, id string) (bool, error) {
				calls++
				// Prove no registry lock is held by the action.
				r.mu.Lock()
				r.mu.Unlock()
				return false, sentinel
			})
			r.List()
			if calls != 0 {
				t.Fatal("listing promoted")
			}
			var err error
			switch action {
			case "open":
				_, err = r.open("entry")
			case "conv":
				if r.conv("entry") != nil {
					t.Fatal("unexpected conversation")
				}
				err = sentinel
			case "deliver":
				_, err = r.Deliver("entry", Delivery{Text: "input"})
			case "reopen":
				_, err = r.Reopen("entry")
			case "revive":
				err = r.ReviveLead("entry")
			case "takeover":
				_, err = r.TakeOver("entry")
			}
			if calls != 1 || !errors.Is(err, sentinel) {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestArchiveStartupSkipsColdRecords(t *testing.T) {
	dir := t.TempDir()
	store, _ := openCutoverTestMeta(t, dir)
	ctx := context.Background()
	for i := 0; i < 41; i++ {
		id := fmt.Sprintf("entry%03d", i)
		raw, _ := json.Marshal(archiveAgentRecord(id))
		if err := store.PutRecord(ctx, id, "", raw); err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if err := store.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{ReplyID: id, Location: wsmeta.ArchiveArchived, BucketDate: "20261202"}}, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	snap, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Records) != 1 {
		t.Fatalf("snapshot decoded %d rows", len(snap.Records))
	}
	r := NewRunner(Options{Dir: dir})
	r.SetMeta(store, snap)
	r.Start(nil)
	defer r.Close()
	if !r.CronKnown("entry000") || r.CronKnown("entry001") {
		t.Fatal("cold record hydrated at startup")
	}
	if err := r.AdoptArchived("entry001"); err != nil {
		t.Fatal(err)
	}
	if !r.CronKnown("entry001") || r.resident("entry001") != nil {
		t.Fatal("point adoption failed")
	}
}

func TestPiHistoryPurgeWaitsForArchiveCopy(t *testing.T) {
	dir := t.TempDir()
	store, _ := openCutoverTestMeta(t, dir)
	r := NewRunner(Options{Dir: dir})
	defer r.Close()
	r.piPurgeStore = store
	r.piPurges = map[string]string{"entry": "/checkout"}
	if err := store.BeginRetiredPiPurge(context.Background(), "entry", "/checkout"); err != nil {
		t.Fatal(err)
	}
	cold := filepath.Join(dir, "sessions-archive", "20261212", "entry")
	if err := os.MkdirAll(cold, 0700); err != nil {
		t.Fatal(err)
	}
	r.SetArchiveLocator(func(string) []string { return []string{cold} })
	r.finishRetiredPiPurge("entry")
	if len(r.piPurges) != 1 {
		t.Fatal("purge completed with archive copy")
	}
	if err := os.RemoveAll(cold); err != nil {
		t.Fatal(err)
	}
	r.finishRetiredPiPurge("entry")
	if len(r.piPurges) != 0 {
		t.Fatal("absent copies retained purge")
	}
}

func TestArchivePromotionRestoresSendDeliverAndReopen(t *testing.T) {
	for _, action := range []string{"send", "deliver", "reopen"} {
		t.Run(action, func(t *testing.T) {
			h := newLeadHarness(t)
			store, snap := openCutoverTestMeta(t, h.dir)
			original := NewRunner(h.opts)
			original.SetMeta(store, snap)
			original.Start(nil)
			st, err := original.CreateLead(BackendClaude, h.root, LeadOptions{})
			if err != nil {
				original.Close()
				t.Fatal(err)
			}
			if action == "reopen" {
				if _, err = original.CloseConversation(st.ID); err != nil {
					original.Close()
					t.Fatal(err)
				}
			}
			original.Close()
			if err = store.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{{ReplyID: st.ID, Location: wsmeta.ArchiveArchived, BucketDate: "20261202"}}, nil); err != nil {
				t.Fatal(err)
			}
			snap, err = store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			r := NewRunner(h.opts)
			r.SetMeta(store, snap)
			r.Start(nil)
			defer r.Close()
			if r.CronKnown(st.ID) {
				t.Fatal("archived record eagerly loaded")
			}
			calls := 0
			r.SetArchivePromoter(func(_ context.Context, id string) (bool, error) {
				calls++
				return true, r.AdoptArchived(id)
			})
			switch action {
			case "send":
				_, err = r.Send(st.ID, "hello")
			case "deliver":
				_, err = r.Deliver(st.ID, Delivery{Text: "hello"})
			case "reopen":
				_, err = r.Reopen(st.ID)
			}
			if err != nil || calls != 1 || r.resident(st.ID) == nil {
				t.Fatalf("err=%v calls=%d resident=%v", err, calls, r.resident(st.ID) != nil)
			}
		})
	}
}

func TestArchiveDetachStaticPinsOnlyProtectNonEnded(t *testing.T) {
	for _, ended := range []bool{false, true} {
		t.Run(fmt.Sprint(ended), func(t *testing.T) {
			dir := t.TempDir()
			store, snap := openCutoverTestMeta(t, dir)
			r := NewRunner(Options{Dir: dir})
			r.SetMeta(store, snap)
			defer r.Close()
			rec := archiveAgentRecord("pinned")
			rec.Lead = true
			if !ended {
				rec.ClosedAt = ""
			}
			rec.Mail = []string{"retained mail"}
			rec.PendingReports = []PendingReport{{ID: "retained-report"}}
			raw, _ := json.Marshal(rec)
			if err := store.PutRecord(context.Background(), rec.ReplyID, "", raw); err != nil {
				t.Fatal(err)
			}
			if err := r.AdoptArchived(rec.ReplyID); err != nil {
				t.Fatal(err)
			}
			err := r.ArchiveDetach(rec.ReplyID)
			if ended && err != nil || !ended && !errors.Is(err, wsdashboard.ErrArchiveBusy) {
				t.Fatalf("ended=%v detach=%v", ended, err)
			}
			stored, ok, err := store.Record(context.Background(), rec.ReplyID)
			if err != nil || !ok {
				t.Fatalf("record missing: %v", err)
			}
			var retained Record
			if err := json.Unmarshal(stored.JSON, &retained); err != nil {
				t.Fatal(err)
			}
			if len(retained.Mail) != 1 || len(retained.PendingReports) != 1 {
				t.Fatal("durable static pins lost")
			}
		})
	}
}

func TestRunnerExpireArchivedPurgesDetachedRecordAndRespectsRevival(t *testing.T) {
	dir := t.TempDir()
	store, snap := openCutoverTestMeta(t, dir)
	r := NewRunner(Options{Dir: dir})
	r.SetMeta(store, snap)
	defer r.Close()

	// 1. Detached closed lead: ArchiveDetach drops RAM only; ExpireArchived purges SQLite rows.
	rec := archiveAgentRecord("expdetached")
	rec.Lead = true
	raw, _ := json.Marshal(rec)
	if err := store.PutRecord(context.Background(), rec.ReplyID, "", raw); err != nil {
		t.Fatal(err)
	}
	if err := r.AdoptArchived(rec.ReplyID); err != nil {
		t.Fatal(err)
	}
	if err := r.ArchiveDetach(rec.ReplyID); err != nil {
		t.Fatalf("ArchiveDetach: %v", err)
	}
	if _, ok, err := store.Record(context.Background(), rec.ReplyID); err != nil || !ok {
		t.Fatalf("expected SQLite record to survive ArchiveDetach: ok=%v err=%v", ok, err)
	}
	if err := r.ExpireArchived(rec.ReplyID); err != nil {
		t.Fatalf("ExpireArchived detached: %v", err)
	}
	if _, ok, err := store.Record(context.Background(), rec.ReplyID); err != nil || ok {
		t.Fatalf("SQLite record survived ExpireArchived: ok=%v err=%v", ok, err)
	}

	// 2. Parked (non-retired, revived) lead: ExpireArchived refuses with ErrArchiveBusy.
	parked := archiveAgentRecord("expparked01")
	parked.Lead = true
	parked.ClosedAt = ""
	rawParked, _ := json.Marshal(parked)
	if err := store.PutRecord(context.Background(), parked.ReplyID, "", rawParked); err != nil {
		t.Fatal(err)
	}
	if err := r.AdoptArchived(parked.ReplyID); err != nil {
		t.Fatal(err)
	}
	if err := r.ExpireArchived(parked.ReplyID); !errors.Is(err, wsdashboard.ErrArchiveBusy) {
		t.Fatalf("ExpireArchived parked = %v, want ErrArchiveBusy", err)
	}
	if _, ok, err := store.Record(context.Background(), parked.ReplyID); err != nil || !ok {
		t.Fatalf("parked SQLite record lost after ErrArchiveBusy: ok=%v err=%v", ok, err)
	}
}
