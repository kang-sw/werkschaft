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

func newChildExpiryFixture(t *testing.T, old time.Time, retention time.Duration) *expiryFixture {
	t.Helper()
	f := newExpiryFixture(t, old.Add(retention+24*time.Hour), retention)
	f.arch.reconciled.Store(true)
	f.idx.loaded.Store(true)
	return f
}

func childExpiryProject(f *expiryFixture) string {
	return filepath.Join(f.dir, "ws")
}

func seedHotClosedChild(f *expiryFixture, id, parent string, old time.Time) {
	f.t.Helper()
	oldStr := old.Format(time.RFC3339)
	proj := childExpiryProject(f)
	f.rt.facts[id] = ArchiveRuntimeFacts{Known: true, Parent: parent, Closed: true, Retired: true, EndedAt: old}
	f.rt.records[id] = AgentRecordSnapshot{ReplyID: id, Backend: "claude", ClosedAt: oldStr, Parent: &AgentRecordParent{Kind: "lead", ReplyID: parent}}
	f.putSQLiteRecord(id, proj, map[string]any{
		"reply_id": id, "backend": "claude", "closed_at": oldStr,
		"parent": map[string]any{"kind": "lead", "reply_id": parent},
	})
	f.seedHot(Registration{ReplyID: id, Project: proj, Agent: true, EndedAt: oldStr}, "closed_subagent", old)
}

func seedArchivedClosedChild(f *expiryFixture, id, parent, bucket string, old time.Time) {
	f.t.Helper()
	oldStr := old.Format(time.RFC3339)
	proj := childExpiryProject(f)
	f.putSQLiteRecord(id, proj, map[string]any{
		"reply_id": id, "backend": "claude", "closed_at": oldStr,
		"parent": map[string]any{"kind": "lead", "reply_id": parent},
	})
	f.seedArchived(Registration{ReplyID: id, Project: proj, Agent: true, EndedAt: oldStr}, false, bucket, "closed_subagent", old)
}

func seedArchivedClosedLeadGroup(f *expiryFixture, lead, child, bucket string, old time.Time) {
	f.t.Helper()
	oldStr := old.Format(time.RFC3339)
	proj := childExpiryProject(f)
	f.rt.children[lead] = []string{child}
	f.putSQLiteRecord(lead, proj, map[string]any{"reply_id": lead, "lead": true, "backend": "claude", "closed_at": oldStr})
	f.seedArchived(Registration{ReplyID: lead, Project: proj, Hosted: true, EndedAt: oldStr}, false, bucket, "retired_lead", old)
	f.putSQLiteRecord(child, proj, map[string]any{
		"reply_id": child, "backend": "claude", "closed_at": oldStr,
		"parent": map[string]any{"kind": "lead", "reply_id": lead},
	})
	f.seedArchived(Registration{ReplyID: child, Project: proj, Agent: true, EndedAt: oldStr}, false, bucket, "closed_subagent", old.Add(time.Minute))
}

func quarantineIntoTrash(f *expiryFixture, id string, loc wsmeta.ArchiveLocation, bucket string) {
	f.t.Helper()
	src := SessionDir(f.dir, id)
	if loc == wsmeta.ArchiveArchived {
		src = ArchivedSessionDir(f.dir, bucket, id)
	}
	trash := f.arch.expiringDir(id)
	shadowOK(f.t, os.MkdirAll(filepath.Dir(trash), 0o755))
	shadowOK(f.t, os.Rename(src, trash))
	nowMs := f.now().UnixMilli()
	shadowOK(f.t, f.meta.MarkExpiry(context.Background(), wsmeta.ExpiryMark{
		ReplyID: id, State: wsmeta.ExpiryPending, Location: string(loc),
		Trash: filepath.ToSlash(filepath.Join(sessionsExpiringDirName, id)), CreatedAt: nowMs, UpdatedAt: nowMs,
	}))
}

func requireChildExpiryPreserved(f *expiryFixture, id string, archived bool, bucket string, wantTrash bool) {
	f.t.Helper()
	if archived {
		if !archiveExists(ArchivedSessionDir(f.dir, bucket, id)) {
			f.t.Fatalf("archived %s lost original directory", id)
		}
	} else if !archiveExists(SessionDir(f.dir, id)) {
		f.t.Fatalf("hot %s lost original directory", id)
	}
	if archiveExists(f.arch.expiringDir(id)) != wantTrash {
		f.t.Fatalf("%s trash presence = %v, want %v", id, !wantTrash, wantTrash)
	}
	rows, err := f.meta.CatalogGet(context.Background(), []string{id})
	shadowOK(f.t, err)
	if row, ok := rows[id]; !ok || row.ExpiryClass != "closed_subagent" {
		f.t.Fatalf("%s lost catalog child proof: %+v", id, rows)
	}
	if _, found, err := f.meta.Record(context.Background(), id); err != nil || !found {
		f.t.Fatalf("%s lost durable/common SQLite record: found=%v err=%v", id, found, err)
	}
}

func countExpiredArchived(r *expiryTestRuntime, id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, got := range r.expiredIDs {
		if got == id {
			n++
		}
	}
	return n
}

func TestChildExpiryRetryMarkStates(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	const bucket = "20250101"
	for _, mode := range []string{"present-key-trash", "unknown-key-nil-trash", "nil-callback-trash", "pre-rename-original", "archive-quarantine-once", "hot-quarantine-once"} {
		t.Run(mode, func(t *testing.T) {
			f := newChildExpiryFixture(t, old, RegistryRetention)
			ctx := context.Background()
			const id = "retchld001"
			const parent = "retpar0001"
			archived := true
			switch mode {
			case "present-key-trash":
				seedArchivedClosedChild(f, id, parent, bucket, old)
				quarantineIntoTrash(f, id, wsmeta.ArchiveArchived, bucket)
				f.daemon.childGC.absent = func(_ context.Context, ids []string) map[string]bool {
					out := make(map[string]bool, len(ids))
					for _, got := range ids {
						if got != id {
							out[got] = true
						}
					}
					return out
				}
			case "unknown-key-nil-trash":
				seedArchivedClosedChild(f, id, parent, bucket, old)
				quarantineIntoTrash(f, id, wsmeta.ArchiveArchived, bucket)
				f.daemon.childGC.absent = func(context.Context, []string) map[string]bool { return nil }
			case "nil-callback-trash":
				seedArchivedClosedChild(f, id, parent, bucket, old)
				quarantineIntoTrash(f, id, wsmeta.ArchiveArchived, bucket)
				f.daemon.childGC.absent = nil
			case "pre-rename-original":
				seedArchivedClosedChild(f, id, parent, bucket, old)
				shadowOK(t, f.meta.MarkExpiry(ctx, wsmeta.ExpiryMark{
					ReplyID: id, State: wsmeta.ExpiryPending, Location: string(wsmeta.ArchiveArchived),
					Trash:     filepath.ToSlash(filepath.Join(sessionsExpiringDirName, id)),
					CreatedAt: f.now().UnixMilli(), UpdatedAt: f.now().UnixMilli(),
				}))
			case "archive-quarantine-once":
				seedArchivedClosedChild(f, id, parent, bucket, old)
				quarantineIntoTrash(f, id, wsmeta.ArchiveArchived, bucket)
			case "hot-quarantine-once":
				archived = false
				seedHotClosedChild(f, id, parent, old)
				quarantineIntoTrash(f, id, wsmeta.ArchiveHot, bucket)
			}
			del, err := f.arch.expiryPass(ctx)
			shadowOK(t, err)
			switch mode {
			case "present-key-trash", "unknown-key-nil-trash", "nil-callback-trash":
				if del != 0 {
					t.Fatalf("vetoed retry deleted=%d", del)
				}
				if !archiveExists(f.arch.expiringDir(id)) {
					t.Fatal("vetoed retry removed quarantine trash")
				}
				marks, err := f.meta.ExpiryMarked(ctx, []string{id})
				shadowOK(t, err)
				if m, ok := marks[id]; !ok || m.State != wsmeta.ExpiryPartial {
					t.Fatalf("vetoed retry mark = %+v ok=%v, want ExpiryPartial", m, ok)
				}
				rows, err := f.meta.CatalogGet(ctx, []string{id})
				shadowOK(t, err)
				if _, ok := rows[id]; !ok {
					t.Fatal("vetoed retry lost catalog proof")
				}
				if _, found, err := f.meta.Record(ctx, id); err != nil || !found {
					t.Fatalf("vetoed retry lost SQLite record: found=%v err=%v", found, err)
				}
				if f.rt.hasExpiredArchived(id) {
					t.Fatal("vetoed retry released owner")
				}
			case "pre-rename-original":
				if del != 0 {
					t.Fatalf("pre-rename retry deleted=%d", del)
				}
				marks, err := f.meta.ExpiryMarked(ctx, []string{id})
				shadowOK(t, err)
				if len(marks) != 0 {
					t.Fatalf("pre-rename retry kept mark: %+v", marks)
				}
				if !archiveExists(ArchivedSessionDir(f.dir, bucket, id)) {
					t.Fatal("pre-rename retry removed untouched session")
				}
				if archiveExists(f.arch.expiringDir(id)) {
					t.Fatal("pre-rename retry created trash")
				}
				requireChildExpiryPreserved(f, id, archived, bucket, false)
			case "archive-quarantine-once", "hot-quarantine-once":
				if del != 1 {
					t.Fatalf("quarantine retry deleted=%d, want 1", del)
				}
				del, err = f.arch.expiryPass(ctx)
				shadowOK(t, err)
				if del != 0 {
					t.Fatalf("second retry deleted=%d, want 0", del)
				}
				if archiveExists(f.arch.expiringDir(id)) {
					t.Fatal("quarantine trash survived release")
				}
				if archived {
					if got := countExpiredArchived(f.rt, id); got != 1 {
						t.Fatalf("ExpireArchived calls=%d, want exactly 1", got)
					}
				} else if !f.rt.hasForgotClosed(id) {
					t.Fatal("hot quarantine recovery skipped ForgetClosed")
				}
				rows, err := f.meta.CatalogGet(ctx, []string{id})
				shadowOK(t, err)
				if len(rows) != 0 {
					t.Fatalf("catalog survived release: %+v", rows)
				}
				if _, found, err := f.meta.Record(ctx, id); err != nil || found {
					t.Fatalf("SQLite record survived release: found=%v err=%v", found, err)
				}
			}
		})
	}
}

func TestChildExpiryGroupReleaseReady(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	const bucket = "20250101"
	f := newChildExpiryFixture(t, old, RegistryRetention)
	ctx := context.Background()
	const id = "relchld001"
	const parent = "relpar0001"
	seedArchivedClosedChild(f, id, parent, bucket, old)
	rows, err := f.meta.CatalogGet(ctx, []string{id})
	shadowOK(t, err)
	p := &childGroupProof{ids: []string{id}, rows: rows}
	ready, _, err := f.arch.childGroupReleaseReady(ctx, p, f.now(), RegistryRetention)
	shadowOK(t, err)
	if ready {
		t.Fatal("ready before directories and records were gone")
	}
	// Delete the directory but keep the proof record and key-present veto.
	shadowOK(t, os.RemoveAll(ArchivedSessionDir(f.dir, bucket, id)))
	rows, err = f.meta.CatalogGet(ctx, []string{id})
	shadowOK(t, err)
	p.rows = rows
	ready, _, err = f.arch.childGroupReleaseReady(ctx, p, f.now(), RegistryRetention)
	shadowOK(t, err)
	if ready {
		t.Fatal("ready while common record still present")
	}
	shadowOK(t, f.meta.DeleteSession(ctx, id))
	f.rt.supportUnknown = true
	ready, _, err = f.arch.childGroupReleaseReady(ctx, p, f.now(), RegistryRetention)
	shadowOK(t, err)
	if ready {
		t.Fatal("ready with unknown support membership")
	}
	f.rt.supportUnknown = false
	f.daemon.childGC.absent = nil
	ready, _, err = f.arch.childGroupReleaseReady(ctx, p, f.now(), RegistryRetention)
	shadowOK(t, err)
	if ready {
		t.Fatal("ready without key-store callback")
	}
	f.daemon.childGC.absent = func(_ context.Context, ids []string) map[string]bool {
		out := make(map[string]bool, len(ids))
		for _, got := range ids {
			out[got] = true
		}
		return out
	}
	ready, bases, err := f.arch.childGroupReleaseReady(ctx, p, f.now(), RegistryRetention)
	shadowOK(t, err)
	if !ready || bases[id] <= 0 {
		t.Fatalf("release proof ready=%v bases=%v", ready, bases)
	}
	// A held inbox entry inside the session directory also blocks readiness.
	f2 := newChildExpiryFixture(t, old, RegistryRetention)
	seedArchivedClosedChild(f2, id, parent, bucket, old)
	if _, _, err := wsinbox.Send(wsinbox.Dir(ArchivedSessionDir(f2.dir, bucket, id)), wsinbox.Entry{Parts: []string{"held"}}, old); err != nil {
		t.Fatal(err)
	}
	rows, err = f2.meta.CatalogGet(ctx, []string{id})
	shadowOK(t, err)
	p2 := &childGroupProof{ids: []string{id}, rows: rows}
	probes := f2.daemon.childInboxProbes(rows, []string{id}, true)
	if probes[id] != nil && probes[id]() {
		t.Fatal("held archived inbox did not block child proof")
	}
	ready, _, err = f2.arch.childGroupReleaseReady(ctx, p2, f2.now(), RegistryRetention)
	shadowOK(t, err)
	if ready {
		t.Fatal("readiness ignored held inbox entry")
	}
}

func seedMissingHotRetiredLead(f *expiryFixture, id string, old time.Time) {
	f.t.Helper()
	oldStr := old.Format(time.RFC3339)
	proj := childExpiryProject(f)
	f.rt.facts[id] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: true, Retired: true, EndedAt: old}
	f.seedHot(Registration{ReplyID: id, Project: proj, Hosted: true, EndedAt: oldStr}, "retired_lead", old)
	shadowOK(f.t, os.RemoveAll(SessionDir(f.dir, id)))
}

func TestChildExpiryMissingRetiredLeadProtections(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	const id = "misslead01"
	allAbsent := func(_ context.Context, ids []string) map[string]bool {
		out := make(map[string]bool, len(ids))
		for _, got := range ids {
			out[got] = true
		}
		return out
	}
	for _, mode := range []string{"unknown-key", "no-key-callback", "positive-key", "durable", "support-veto", "support-unknown", "freshness"} {
		t.Run(mode, func(t *testing.T) {
			f := newChildExpiryFixture(t, old, RegistryRetention)
			ctx := context.Background()
			seedMissingHotRetiredLead(f, id, old)
			restore := func() { f.daemon.childGC.absent = allAbsent }
			switch mode {
			case "unknown-key":
				f.daemon.childGC.absent = func(context.Context, []string) map[string]bool { return nil }
			case "no-key-callback":
				f.daemon.childGC.absent = nil
			case "positive-key":
				f.daemon.childGC.absent = func(_ context.Context, ids []string) map[string]bool {
					out := make(map[string]bool, len(ids))
					for _, got := range ids {
						out[got] = false
					}
					return out
				}
			case "durable":
				shadowOK(t, f.meta.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{ReplyID: id, Backend: "werk", JSON: []byte(`{"reply_id":"misslead01"}`)}))
				restore = func() { shadowOK(t, f.meta.DeleteDurableAgentRecord(ctx, id)) }
			case "support-veto":
				f.rt.supportIDs = []string{id}
				restore = func() { f.rt.supportIDs = nil }
			case "support-unknown":
				f.rt.supportUnknown = true
				restore = func() { f.rt.supportUnknown = false }
			case "freshness":
				facts := f.rt.facts[id]
				facts.EndedAt = f.now().Add(-time.Hour)
				f.rt.facts[id] = facts
				restore = func() {
					facts := f.rt.facts[id]
					facts.EndedAt = old
					f.rt.facts[id] = facts
				}
			}
			before := f.arch.expiryDeleted.Load()
			del, err := f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if del != 0 || f.arch.expiryDeleted.Load() != before {
				t.Fatalf("protected %s deleted=%d expiryDeleted=%d, want 0/%d", mode, del, f.arch.expiryDeleted.Load(), before)
			}
			rows, err := f.meta.CatalogGet(ctx, []string{id})
			shadowOK(t, err)
			if row, ok := rows[id]; !ok || row.ExpiryClass != "retired_lead" {
				t.Fatalf("protected %s lost catalog row: %+v (present=%v)", mode, row, ok)
			}
			if archiveExists(f.arch.expiringDir(id)) {
				t.Fatalf("protected %s left quarantine trash", mode)
			}
			marks, err := f.meta.ExpiryMarked(ctx, []string{id})
			shadowOK(t, err)
			if len(marks) != 0 {
				t.Fatalf("protected %s left expiry marks: %+v", mode, marks)
			}
			restore()
			del, err = f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if del != 1 || f.arch.expiryDeleted.Load() != before+1 {
				t.Fatalf("release %s deleted=%d expiryDeleted=%d, want 1/%d", mode, del, f.arch.expiryDeleted.Load(), before+1)
			}
			rows, err = f.meta.CatalogGet(ctx, []string{id})
			shadowOK(t, err)
			if len(rows) != 0 {
				t.Fatalf("released %s retained catalog row: %+v", mode, rows)
			}
			if archiveExists(SessionDir(f.dir, id)) || archiveExists(f.arch.expiringDir(id)) {
				t.Fatalf("released %s retained directories", mode)
			}
			marks, err = f.meta.ExpiryMarked(ctx, []string{id})
			shadowOK(t, err)
			if len(marks) != 0 {
				t.Fatalf("released %s retained expiry marks: %+v", mode, marks)
			}
			del, err = f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if del != 0 || f.arch.expiryDeleted.Load() != before+1 {
				t.Fatalf("duplicate release %s deleted=%d expiryDeleted=%d, want 0/%d", mode, del, f.arch.expiryDeleted.Load(), before+1)
			}
		})
	}
}

func TestChildExpiryMarkedStandaloneLeadKeyRelease(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	const bucket = "20250101"
	const id = "marklead01"
	for _, keyState := range []string{"absent", "present"} {
		t.Run(keyState, func(t *testing.T) {
			f := newChildExpiryFixture(t, old, RegistryRetention)
			ctx := context.Background()
			proj := childExpiryProject(f)
			oldStr := old.Format(time.RFC3339)
			f.putSQLiteRecord(id, proj, map[string]any{"reply_id": id, "lead": true, "backend": "claude", "closed_at": oldStr})
			f.seedArchived(Registration{ReplyID: id, Project: proj, Hosted: true, EndedAt: oldStr}, false, bucket, "retired_lead", old)
			quarantineIntoTrash(f, id, wsmeta.ArchiveArchived, bucket)
			keyPresent := keyState == "present"
			f.daemon.childGC.absent = func(_ context.Context, ids []string) map[string]bool {
				out := make(map[string]bool, len(ids))
				for _, got := range ids {
					out[got] = !(keyPresent && got == id)
				}
				return out
			}
			before := f.arch.expiryDeleted.Load()
			if keyPresent {
				del, err := f.arch.expiryPass(ctx)
				shadowOK(t, err)
				if del != 0 {
					t.Fatalf("present key retry deleted=%d, want 0", del)
				}
				rows, err := f.meta.CatalogGet(ctx, []string{id})
				shadowOK(t, err)
				if len(rows) != 1 || !archiveExists(f.arch.expiringDir(id)) {
					t.Fatalf("present key retry lost quarantine: rows=%+v trash=%v", rows, archiveExists(f.arch.expiringDir(id)))
				}
				marks, err := f.meta.ExpiryMarked(ctx, []string{id})
				shadowOK(t, err)
				if m, ok := marks[id]; !ok || m.State != wsmeta.ExpiryPartial {
					t.Fatalf("present key retry mark = (%+v, ok=%v), want ExpiryPartial", m, ok)
				}
				done := make(chan struct{})
				close(done)
				f.daemon.initialRefreshDone = done
				shadowOK(t, f.meta.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}))
				var allowed map[string]bool
				f.daemon.onSessionGC = func(ctx context.Context, _ time.Time, _ time.Duration, check SessionGCCheck) error {
					var err error
					allowed, err = check(ctx, []SessionGCCandidate{{ReplyID: id, Harness: "claude", Missing: true}})
					if err != nil {
						return err
					}
					if allowed[id] {
						keyPresent = false
					}
					return nil
				}
				shadowOK(t, f.daemon.runSessionGC(ctx, f.now(), nil))
				if !allowed[id] {
					t.Fatalf("session GC vetoed eligible retained key for marked standalone retired lead: allowed=%v", allowed)
				}
			}
			del, err := f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if del != 1 || f.arch.expiryDeleted.Load() != before+1 {
				t.Fatalf("retry deleted=%d expiryDeleted=%d, want 1/%d", del, f.arch.expiryDeleted.Load(), before+1)
			}
			if countExpiredArchived(f.rt, id) != 1 {
				t.Fatalf("archived owner cleanup count=%d, want 1", countExpiredArchived(f.rt, id))
			}
			rows, err := f.meta.CatalogGet(ctx, []string{id})
			shadowOK(t, err)
			if len(rows) != 0 || archiveExists(f.arch.expiringDir(id)) {
				t.Fatalf("released mark lead retained evidence: rows=%+v trash=%v", rows, archiveExists(f.arch.expiringDir(id)))
			}
			marks, err := f.meta.ExpiryMarked(ctx, []string{id})
			shadowOK(t, err)
			if len(marks) != 0 {
				t.Fatalf("released mark lead retained marks: %+v", marks)
			}
			del, err = f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if del != 0 || f.arch.expiryDeleted.Load() != before+1 || countExpiredArchived(f.rt, id) != 1 {
				t.Fatalf("duplicate release deleted=%d expiryDeleted=%d owner=%d", del, f.arch.expiryDeleted.Load(), countExpiredArchived(f.rt, id))
			}
		})
	}
}

func holdChildExpiryIndexLane(f *expiryFixture, id string) (func(), *lane) {
	f.idx.lanesMu.Lock()
	ln := f.idx.hold(id)
	f.idx.lanesMu.Unlock()
	return func() {
		f.idx.lanesMu.Lock()
		f.idx.unhold(id, ln)
		f.idx.lanesMu.Unlock()
	}, ln
}

func childExpiryUnlockedRemove(t *testing.T, f *expiryFixture, ln *lane, path string) error {
	t.Helper()
	if !f.arch.mu.TryLock() {
		t.Error("expiry cleanup holds archive.mu")
	} else {
		f.arch.mu.Unlock()
	}
	if !ln.mu.TryLock() {
		t.Error("expiry cleanup holds affected index lane")
	} else {
		ln.mu.Unlock()
	}
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	if archiveExists(path) {
		t.Error("expiry cleanup did not delete trash")
	}
	return nil
}

func requireChildExpiryReleasedOnce(t *testing.T, f *expiryFixture, id string) {
	t.Helper()
	ctx := context.Background()
	rows, err := f.meta.CatalogGet(ctx, []string{id})
	shadowOK(t, err)
	if len(rows) != 0 {
		t.Fatalf("catalog survived release: %+v", rows)
	}
	if _, found, err := f.meta.Record(ctx, id); err != nil || found {
		t.Fatalf("SQLite record survived release: found=%v err=%v", found, err)
	}
	marks, err := f.meta.ExpiryMarked(ctx, []string{id})
	shadowOK(t, err)
	if len(marks) != 0 {
		t.Fatalf("expiry marks survived release: %+v", marks)
	}
	if archiveExists(f.arch.expiringDir(id)) {
		t.Fatal("quarantine trash survived release")
	}
	if got := countExpiredArchived(f.rt, id); got != 1 {
		t.Fatalf("ExpireArchived calls=%d, want 1", got)
	}
}

func TestChildExpiryRetryUnlockedCleanup(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	const bucket = "20250101"
	const id = "retryunl01"
	const parent = "retrypar01"
	for _, mode := range []string{"release-once", "key-returns", "durable-record", "mark-updated"} {
		t.Run(mode, func(t *testing.T) {
			f := newChildExpiryFixture(t, old, RegistryRetention)
			ctx := context.Background()
			seedArchivedClosedChild(f, id, parent, bucket, old)
			quarantineIntoTrash(f, id, wsmeta.ArchiveArchived, bucket)
			releaseLane, ln := holdChildExpiryIndexLane(f, id)
			defer releaseLane()

			keyPresent := false
			f.daemon.childGC.absent = func(_ context.Context, ids []string) map[string]bool {
				out := make(map[string]bool, len(ids))
				for _, got := range ids {
					out[got] = !(keyPresent && got == id)
				}
				return out
			}
			marks, err := f.meta.ExpiryMarked(ctx, []string{id})
			shadowOK(t, err)
			original := marks[id]
			removeCalls := 0
			f.arch.expiryRemove = func(path string) error {
				removeCalls++
				if path != f.arch.expiringDir(id) {
					t.Errorf("expiryRemove path=%q, want %q", path, f.arch.expiringDir(id))
				}
				if err := childExpiryUnlockedRemove(t, f, ln, path); err != nil {
					return err
				}
				switch mode {
				case "key-returns":
					keyPresent = true
				case "durable-record":
					if err := f.meta.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{ReplyID: id, Backend: "werk", JSON: []byte(`{"reply_id":"retryunl01"}`)}); err != nil {
						t.Errorf("PutDurableAgentRecord: %v", err)
					}
				case "mark-updated":
					updated := original
					updated.UpdatedAt++
					if err := f.meta.MarkExpiry(ctx, updated); err != nil {
						t.Errorf("MarkExpiry: %v", err)
					}
				}
				return nil
			}

			del, err := f.arch.expiryPass(ctx)
			shadowOK(t, err)
			if removeCalls != 1 {
				t.Fatalf("cleanup calls=%d, want 1", removeCalls)
			}
			if archiveExists(f.arch.expiringDir(id)) {
				t.Fatal("cleanup left quarantine trash")
			}
			switch mode {
			case "release-once":
				if del != 1 {
					t.Fatalf("release deleted=%d, want 1", del)
				}
				requireChildExpiryReleasedOnce(t, f, id)
				del, err = f.arch.expiryPass(ctx)
				shadowOK(t, err)
				if del != 0 || removeCalls != 1 || countExpiredArchived(f.rt, id) != 1 {
					t.Fatalf("duplicate release deleted=%d cleanup=%d owner=%d", del, removeCalls, countExpiredArchived(f.rt, id))
				}
			case "key-returns", "durable-record":
				if del != 0 {
					t.Fatalf("protected cleanup deleted=%d, want 0", del)
				}
				rows, err := f.meta.CatalogGet(ctx, []string{id})
				shadowOK(t, err)
				if row, ok := rows[id]; !ok || row.ExpiryClass != "closed_subagent" {
					t.Fatalf("protected cleanup lost catalog proof: %+v", rows)
				}
				marks, err := f.meta.ExpiryMarked(ctx, []string{id})
				shadowOK(t, err)
				if len(marks) != 0 {
					t.Fatalf("protected cleanup kept mark: %+v", marks)
				}
			case "mark-updated":
				if del != 0 {
					t.Fatalf("stale mark deleted=%d, want 0", del)
				}
				rows, err := f.meta.CatalogGet(ctx, []string{id})
				shadowOK(t, err)
				if row, ok := rows[id]; !ok || row.ExpiryClass != "closed_subagent" {
					t.Fatalf("stale mark lost catalog proof: %+v", rows)
				}
				marks, err := f.meta.ExpiryMarked(ctx, []string{id})
				shadowOK(t, err)
				if m, ok := marks[id]; !ok || m.State != wsmeta.ExpiryPending || m.UpdatedAt != original.UpdatedAt+1 {
					t.Fatalf("updated mark = (%+v, ok=%v), want pending at %d", m, ok, original.UpdatedAt+1)
				}
				del, err = f.arch.expiryPass(ctx)
				shadowOK(t, err)
				if del != 1 || removeCalls != 1 {
					t.Fatalf("changed-mark retry deleted=%d cleanup=%d, want 1/1", del, removeCalls)
				}
				requireChildExpiryReleasedOnce(t, f, id)
			}
		})
	}
}
