package wsdashboard

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// runBothChildCleanupLoops exercises the archive retention loop and the
// dashboard cache/child GC loop against the same store and runtime.
func runBothChildCleanupLoops(t *testing.T, f *expiryFixture) (int, int) {
	t.Helper()
	ctx := context.Background()
	f.daemon.childGC.retryAt = time.Time{}
	expired, err := f.arch.expiryPass(ctx)
	shadowOK(t, err)
	pruned, err := f.daemon.pruneClosedChildren(ctx, f.now())
	shadowOK(t, err)
	return expired, pruned
}

func assertHotChildFullyRemoved(t *testing.T, f *expiryFixture, id string) {
	t.Helper()
	ctx := context.Background()
	if archiveExists(SessionDir(f.dir, id)) {
		t.Fatalf("hot %s directory survived cleanup", id)
	}
	if archiveExists(f.arch.expiringDir(id)) {
		t.Fatalf("hot %s trash survived cleanup", id)
	}
	rows, err := f.meta.CatalogGet(ctx, []string{id})
	shadowOK(t, err)
	if len(rows) != 0 {
		t.Fatalf("hot %s catalog survived: %+v", id, rows)
	}
	if _, found, err := f.meta.Record(ctx, id); err != nil || found {
		t.Fatalf("hot %s SQLite record survived: found=%v err=%v", id, found, err)
	}
	if f.rt.hasKnownFact(id) || f.rt.hasRecordSnapshot(id) {
		t.Fatalf("hot %s runner proof survived:", id)
	}
	marks, err := f.meta.ExpiryMarked(ctx, []string{id})
	shadowOK(t, err)
	if len(marks) != 0 {
		t.Fatalf("hot %s expiry marks survived: %+v", id, marks)
	}
}

func assertArchivedChildFullyRemoved(t *testing.T, f *expiryFixture, id, bucket string) {
	t.Helper()
	ctx := context.Background()
	if archiveExists(ArchivedSessionDir(f.dir, bucket, id)) {
		t.Fatalf("archived %s directory survived cleanup", id)
	}
	if archiveExists(f.arch.expiringDir(id)) {
		t.Fatalf("archived %s trash survived cleanup", id)
	}
	rows, err := f.meta.CatalogGet(ctx, []string{id})
	shadowOK(t, err)
	if len(rows) != 0 {
		t.Fatalf("archived %s catalog survived: %+v", id, rows)
	}
	if _, found, err := f.meta.Record(ctx, id); err != nil || found {
		t.Fatalf("archived %s SQLite record survived: found=%v err=%v", id, found, err)
	}
	marks, err := f.meta.ExpiryMarked(ctx, []string{id})
	shadowOK(t, err)
	if len(marks) != 0 {
		t.Fatalf("archived %s expiry marks survived: %+v", id, marks)
	}
}

func TestArchiveExpiryChildIntegrationMatrix(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	const bucket = "20250101"

	t.Run("hot-child-alone", func(t *testing.T) {
		f := newChildExpiryFixture(t, old, RegistryRetention)
		const id, parent = "inthotc001", "intpar0001"
		seedHotClosedChild(f, id, parent, old)
		expired, pruned := runBothChildCleanupLoops(t, f)
		if expired != 1 || pruned != 0 {
			t.Fatalf("expired=%d pruned=%d, want 1/0", expired, pruned)
		}
		assertHotChildFullyRemoved(t, f, id)
		if f.rt.plannedContains(id) != true {
			t.Fatal("hot child cleanup did not use runner group planner")
		}
		expired, pruned = runBothChildCleanupLoops(t, f)
		if expired != 0 || pruned != 0 {
			t.Fatalf("repeat expired=%d pruned=%d, want 0/0", expired, pruned)
		}
	})

	t.Run("archived-child-alone", func(t *testing.T) {
		f := newChildExpiryFixture(t, old, RegistryRetention)
		const id, parent = "intarchc01", "intpar0001"
		seedArchivedClosedChild(f, id, parent, bucket, old)
		expired, pruned := runBothChildCleanupLoops(t, f)
		if expired != 1 || pruned != 0 {
			t.Fatalf("expired=%d pruned=%d, want 1/0", expired, pruned)
		}
		assertArchivedChildFullyRemoved(t, f, id, bucket)
		if countExpiredArchived(f.rt, id) != 1 {
			t.Fatal("archived child owner cleanup not exactly once")
		}
		expired, pruned = runBothChildCleanupLoops(t, f)
		if expired != 0 || pruned != 0 || countExpiredArchived(f.rt, id) != 1 {
			t.Fatalf("repeat expired=%d pruned=%d owner=%d", expired, pruned, countExpiredArchived(f.rt, id))
		}
	})

	t.Run("archived-lead-group", func(t *testing.T) {
		f := newChildExpiryFixture(t, old, RegistryRetention)
		const lead, child = "intlead001", "intchld001"
		seedArchivedClosedLeadGroup(f, lead, child, bucket, old)
		expired, pruned := runBothChildCleanupLoops(t, f)
		if expired != 2 || pruned != 0 {
			t.Fatalf("expired=%d pruned=%d, want 2/0", expired, pruned)
		}
		for _, id := range []string{lead, child} {
			assertArchivedChildFullyRemoved(t, f, id, bucket)
			if countExpiredArchived(f.rt, id) != 1 {
				t.Fatalf("archived %s owner cleanup count=%d, want 1", id, countExpiredArchived(f.rt, id))
			}
		}
		expired, pruned = runBothChildCleanupLoops(t, f)
		if expired != 0 || pruned != 0 {
			t.Fatalf("repeat expired=%d pruned=%d, want 0/0", expired, pruned)
		}
	})

	t.Run("hot-lead-group", func(t *testing.T) {
		f := newChildExpiryFixture(t, old, RegistryRetention)
		const lead, child = "inthlead01", "inthchld01"
		oldStr := old.Format(time.RFC3339)
		proj := childExpiryProject(f)
		f.rt.facts[lead] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: true, Retired: true, EndedAt: old}
		f.rt.records[lead] = AgentRecordSnapshot{ReplyID: lead, Lead: true, Backend: "claude", ClosedAt: oldStr}
		f.rt.children[lead] = []string{child}
		f.putSQLiteRecord(lead, proj, map[string]any{"reply_id": lead, "lead": true, "backend": "claude", "closed_at": oldStr})
		f.seedHot(Registration{ReplyID: lead, Project: proj, Hosted: true, EndedAt: oldStr}, "retired_lead", old)
		seedHotClosedChild(f, child, lead, old)
		expired, pruned := runBothChildCleanupLoops(t, f)
		if expired != 2 || pruned != 0 {
			t.Fatalf("expired=%d pruned=%d, want 2/0", expired, pruned)
		}
		for _, id := range []string{lead, child} {
			if archiveExists(SessionDir(f.dir, id)) {
				t.Fatalf("hot group member %s survived", id)
			}
		}
		if !f.rt.hasForgotClosed(lead) {
			t.Fatalf("hot lead owner cleanup missing: %v", f.rt.forgotIDs)
		}
		if f.rt.plannedContains(lead) {
			t.Fatal("planner received hot lead ID")
		}
		expired, pruned = runBothChildCleanupLoops(t, f)
		if expired != 0 || pruned != 0 {
			t.Fatalf("repeat expired=%d pruned=%d, want 0/0", expired, pruned)
		}
	})

	for _, mode := range []string{"unavailable-key-nil", "no-key-callback", "held-inbox", "recent-clock", "durable-record", "support-veto", "support-unknown", "stale-generation"} {
		t.Run("veto/"+mode, func(t *testing.T) {
			f := newChildExpiryFixture(t, old, RegistryRetention)
			const id, parent = "intveto001", "intpar0001"
			seedHotClosedChild(f, id, parent, old)
			switch mode {
			case "unavailable-key-nil":
				f.daemon.childGC.absent = func(context.Context, []string) map[string]bool { return nil }
			case "no-key-callback":
				f.daemon.childGC.absent = nil
			case "held-inbox":
				if _, _, err := wsinbox.Send(wsinbox.Dir(SessionDir(f.dir, id)), wsinbox.Entry{Parts: []string{"held"}}, old); err != nil {
					t.Fatal(err)
				}
			case "recent-clock":
				facts := f.rt.facts[id]
				facts.LastActiveAt = f.now()
				f.rt.facts[id] = facts
			case "durable-record":
				shadowOK(t, f.meta.PutDurableAgentRecord(context.Background(), wsmeta.DurableAgentRecord{ReplyID: id, Backend: "werk", JSON: []byte(`{"reply_id":"intveto001"}`)}))
			case "support-veto":
				f.rt.supportIDs = []string{id}
			case "support-unknown":
				f.rt.supportUnknown = true
			case "stale-generation":
				f.rt.childPrepareHook = func() {
					f.rt.mu.Lock()
					f.rt.childGCGen++
					f.rt.mu.Unlock()
				}
			}
			expired, pruned := runBothChildCleanupLoops(t, f)
			if expired != 0 || pruned != 0 {
				t.Fatalf("veto %s expired=%d pruned=%d, want 0/0", mode, expired, pruned)
			}
			if !archiveExists(SessionDir(f.dir, id)) {
				t.Fatalf("veto %s removed session directory", mode)
			}
			if archiveExists(f.arch.expiringDir(id)) {
				t.Fatalf("veto %s left quarantine trash", mode)
			}
			rows, err := f.meta.CatalogGet(context.Background(), []string{id})
			shadowOK(t, err)
			if row, ok := rows[id]; !ok || row.ExpiryClass != "closed_subagent" {
				t.Fatalf("veto %s lost catalog proof: %+v", mode, rows)
			}
			if _, found, err := f.meta.Record(context.Background(), id); err != nil || !found {
				t.Fatalf("veto %s lost SQLite record: found=%v err=%v", mode, found, err)
			}
			if !f.rt.hasKnownFact(id) || !f.rt.hasRecordSnapshot(id) {
				t.Fatalf("veto %s lost runner proof", mode)
			}
			marks, err := f.meta.ExpiryMarked(context.Background(), []string{id})
			shadowOK(t, err)
			if len(marks) != 0 {
				t.Fatalf("veto %s left expiry marks: %+v", mode, marks)
			}
		})
	}

	t.Run("present-key-quarantine-then-release-once", func(t *testing.T) {
		f := newChildExpiryFixture(t, old, RegistryRetention)
		const id, parent = "intkey0001", "intpar0001"
		seedHotClosedChild(f, id, parent, old)
		f.daemon.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
		expired, pruned := runBothChildCleanupLoops(t, f)
		if expired != 0 || pruned != 0 {
			t.Fatalf("present key expired=%d pruned=%d, want 0/0", expired, pruned)
		}
		if archiveExists(SessionDir(f.dir, id)) {
			t.Fatal("present key skipped durable quarantine")
		}
		if archiveExists(f.arch.expiringDir(id)) {
			t.Fatal("present key left quarantine trash")
		}
		rows, err := f.meta.CatalogGet(context.Background(), []string{id})
		shadowOK(t, err)
		if row, ok := rows[id]; !ok || row.ExpiryClass != "closed_subagent" {
			t.Fatalf("present key lost catalog quarantine evidence: %+v", rows)
		}
		if marks, err := f.meta.ExpiryMarked(context.Background(), []string{id}); err != nil || len(marks) != 0 {
			t.Fatalf("present key kept in-flight mark: %+v err=%v", marks, err)
		}
		// Once the key store proves absence, the quarantined proof releases once.
		f.daemon.childGC.absent = func(_ context.Context, ids []string) map[string]bool {
			out := make(map[string]bool, len(ids))
			for _, got := range ids {
				out[got] = true
			}
			return out
		}
		expired, pruned = runBothChildCleanupLoops(t, f)
		if expired != 1 || pruned != 0 {
			t.Fatalf("recovery expired=%d pruned=%d, want 1/0", expired, pruned)
		}
		assertHotChildFullyRemoved(t, f, id)
		expired, pruned = runBothChildCleanupLoops(t, f)
		if expired != 0 || pruned != 0 {
			t.Fatalf("repeat expired=%d pruned=%d, want 0/0", expired, pruned)
		}
	})

	t.Run("group-support-veto-and-recovery", func(t *testing.T) {
		f := newChildExpiryFixture(t, old, RegistryRetention)
		const lead, child = "gvetlead01", "gvetchld01"
		seedArchivedClosedLeadGroup(f, lead, child, bucket, old)
		f.rt.supportIDs = []string{lead}
		expired, pruned := runBothChildCleanupLoops(t, f)
		if expired != 0 || pruned != 0 {
			t.Fatalf("support veto expired=%d pruned=%d", expired, pruned)
		}
		for _, id := range []string{lead, child} {
			if !archiveExists(ArchivedSessionDir(f.dir, bucket, id)) {
				t.Fatalf("group support veto removed %s directory", id)
			}
			if archiveExists(f.arch.expiringDir(id)) {
				t.Fatalf("group support veto left trash for %s", id)
			}
			rows, err := f.meta.CatalogGet(context.Background(), []string{id})
			shadowOK(t, err)
			if len(rows) != 1 {
				t.Fatalf("group support veto lost catalog row %s: %+v", id, rows)
			}
		}
		if marks, err := f.meta.ExpiryMarks(context.Background(), 64); err != nil || len(marks) != 0 {
			t.Fatalf("group support veto left marks: %+v err=%v", marks, err)
		}
		f.rt.supportIDs = nil
		expired, pruned = runBothChildCleanupLoops(t, f)
		if expired != 2 || pruned != 0 {
			t.Fatalf("recovered group expired=%d pruned=%d, want 2/0", expired, pruned)
		}
		for _, id := range []string{lead, child} {
			assertArchivedChildFullyRemoved(t, f, id, bucket)
		}
	})

	t.Run("durable-veto-then-cleanup", func(t *testing.T) {
		f := newChildExpiryFixture(t, old, RegistryRetention)
		const id, parent = "intdur0001", "intpar0001"
		seedHotClosedChild(f, id, parent, old)
		shadowOK(t, f.meta.PutDurableAgentRecord(context.Background(), wsmeta.DurableAgentRecord{ReplyID: id, Backend: "werk", JSON: []byte(`{"reply_id":"intdur0001"}`)}))
		expired, pruned := runBothChildCleanupLoops(t, f)
		if expired != 0 || pruned != 0 || !archiveExists(SessionDir(f.dir, id)) {
			t.Fatalf("durable veto expired=%d pruned=%d", expired, pruned)
		}
		shadowOK(t, f.meta.DeleteDurableAgentRecord(context.Background(), id))
		expired, pruned = runBothChildCleanupLoops(t, f)
		if expired != 1 || pruned != 0 {
			t.Fatalf("cleanup after durable deletion expired=%d pruned=%d, want 1/0", expired, pruned)
		}
		assertHotChildFullyRemoved(t, f, id)
		expired, pruned = runBothChildCleanupLoops(t, f)
		if expired != 0 || pruned != 0 {
			t.Fatalf("repeat expired=%d pruned=%d", expired, pruned)
		}
	})

	t.Run("quarantine-recovery-both-loops", func(t *testing.T) {
		f := newChildExpiryFixture(t, old, RegistryRetention)
		const id, parent = "intrec0001", "intpar0001"
		seedArchivedClosedChild(f, id, parent, bucket, old)
		quarantineIntoTrash(f, id, wsmeta.ArchiveArchived, bucket)
		expired, pruned := runBothChildCleanupLoops(t, f)
		if expired != 1 || pruned != 0 {
			t.Fatalf("quarantine recovery expired=%d pruned=%d, want 1/0", expired, pruned)
		}
		assertArchivedChildFullyRemoved(t, f, id, bucket)
		if countExpiredArchived(f.rt, id) != 1 {
			t.Fatalf("quarantine owner cleanup count=%d, want 1", countExpiredArchived(f.rt, id))
		}
		if _, err := os.Stat(filepath.Join(f.dir, sessionsExpiringDirName)); err != nil && !os.IsNotExist(err) {
			t.Fatalf("quarantine trash root: %v", err)
		}
		expired, pruned = runBothChildCleanupLoops(t, f)
		if expired != 0 || pruned != 0 || countExpiredArchived(f.rt, id) != 1 {
			t.Fatalf("quarantine repeat expired=%d pruned=%d owner=%d", expired, pruned, countExpiredArchived(f.rt, id))
		}
	})
}
