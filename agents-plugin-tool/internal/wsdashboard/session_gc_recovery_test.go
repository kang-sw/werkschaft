package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type closureGCSupport struct{ sessionGCSupport }

func (s closureGCSupport) ArchiveSupportIDs() []string { return s.ids }

func closedGCChild(t *testing.T) (*sessionGCFixture, *fakeAgentForgetChecker, Registration) {
	t.Helper()
	return closedGCChildIDs(t, "gcsession01", "gcparent01")
}

func closedGCChildIDs(t *testing.T, childID, parentID string) (*sessionGCFixture, *fakeAgentForgetChecker, Registration) {
	t.Helper()
	f := newSessionGCFixture(t)
	f.candidate.ReplyID, f.row.ReplyID = childID, childID
	f.d.support = closureGCSupport{}
	f.d.archive = newSessionArchive(f.d)
	f.d.archive.rt = f.runtime
	f.d.archive.now = func() time.Time { return f.now }
	f.d.archive.reconciled.Store(true)
	f.d.onSessionGC = func(context.Context, time.Time, time.Duration, SessionGCCheck) error { return nil }
	id := f.candidate.ReplyID
	f.candidate.Missing = false
	reg := f.reg()
	reg.Hosted, reg.Agent = true, true
	shadowOK(t, WriteRegistration(f.d.dir, reg))
	rec := AgentRecordSnapshot{ReplyID: id, Backend: "codex", Role: "implementer", Parent: &AgentRecordParent{Kind: "session", ReplyID: parentID}, ClosedAt: f.old.Format(time.RFC3339), CreatedAt: f.old, LastActiveAt: f.old}
	raw, err := json.Marshal(rec)
	shadowOK(t, err)
	shadowOK(t, f.d.meta.PutRecord(context.Background(), id, "", raw))
	host := &fakeAgentForgetChecker{fakeAgentMetaHost: &fakeAgentMetaHost{records: map[string]AgentRecordSnapshot{id: rec}}, meta: f.d.meta}
	host.forgetOK.Store(true)
	f.d.agents = host
	f.runtime[id] = ArchiveRuntimeFacts{Known: true, Closed: true, Parent: parentID, EndedAt: f.old, CronUnverified: true}
	f.d.index.sessions[id] = &indexEntry{raw: reg, session: Session{Registration: reg}}
	f.row.ExpiryClass = "closed_subagent"
	f.putRow(t)
	return f, host, reg
}

// RunSessionGCPrunedChildRestart bridges private dashboard recovery to real key GC.
func RunSessionGCPrunedChildRestart(t *testing.T, childID, parentID, unknownID, mode string,
	setup func(time.Time) (absent func(context.Context, []string) map[string]bool, prune func(context.Context, time.Time, time.Duration, SessionGCCheck) error, restart func())) {
	t.Helper()
	f, host, reg := closedGCChildIDs(t, childID, parentID)
	absent, prune, restart := setup(f.old)
	ctx := context.Background()
	id := f.candidate.ReplyID
	latest := f.old.Add(24 * time.Hour)
	rec := host.records[id]
	rec.LastActiveAt = latest
	host.records[id] = rec
	protected := mode == "durable" || mode == "malformed"
	if mode == "durable" {
		shadowOK(t, f.d.meta.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{ReplyID: id, Backend: "werk", JSON: json.RawMessage(`{}`)}))
	}
	if mode == "malformed" {
		raw, err := json.Marshal(rec)
		shadowOK(t, err)
		var merged map[string]any
		shadowOK(t, json.Unmarshal(raw, &merged))
		merged["last_active_at"] = "malformed"
		raw, err = json.Marshal(merged)
		shadowOK(t, err)
		shadowOK(t, f.d.meta.PutRecord(ctx, id, "", raw))
	}
	if mode == "removed-project" {
		reg.Project = t.TempDir()
		shadowOK(t, WriteRegistration(f.d.dir, reg))
		f.d.index.Refresh()
		f.d.index.Settle()
		if f.d.index.sessions[id] == nil {
			t.Fatal("present project entry absent")
		}
		shadowOK(t, os.RemoveAll(reg.Project))
		f.d.index.Refresh()
		f.d.index.Settle()
		if f.d.index.sessions[id] != nil {
			t.Fatal("removed project entry survived refresh")
		}
	}
	f.d.childGC.absent = absent
	shadowOK(t, f.d.runSessionGC(ctx, f.now, nil))
	if _, err := os.Stat(SessionDir(f.d.dir, id)); !protected && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directory survived: %v", err)
	}
	if _, ok := host.AgentRecord(id); ok != protected {
		t.Fatalf("runner record retained=%v want=%v", ok, protected)
	}
	snap, err := f.d.meta.Load(ctx)
	shadowOK(t, err)
	if _, ok := snap.Records[id]; ok != protected {
		t.Fatalf("common record retained=%v want=%v", ok, protected)
	}
	if protected {
		persisted, err := ReadRegistrationFresh(f.d.dir, id)
		shadowOK(t, err)
		if persisted.ReplyID != id {
			t.Fatal("protected registration lost before reboot")
		}
	}
	f.d.index.Close()
	shadowOK(t, f.d.meta.Close())
	restart()
	meta, _ := openTestMetaStore(t, f.d.dir)
	f.d.meta = meta
	idx := NewIndex(IndexOptions{Dir: f.d.dir, Source: newFakeSource(), SessionIndex: meta})
	t.Cleanup(idx.Close)
	idx.loaded.Store(true)
	f.d.index = idx
	f.d.agents = nil
	delete(f.runtime, id)
	if protected {
		// Persisted evidence must protect keys without a CronUnverified veto.
		f.runtime[id] = ArchiveRuntimeFacts{Known: true, Closed: true, Parent: parentID, EndedAt: f.old}
	}
	a := newSessionArchive(f.d)
	a.rt = f.runtime
	a.now = func() time.Time { return f.now }
	f.d.archive = a
	f.d.childGC.absent = absent
	shadowOK(t, a.reconcile(ctx, nil))
	rows, err := meta.CatalogGet(ctx, []string{id})
	shadowOK(t, err)
	if !protected && rows[id].ExpiryBasisAt != latest.UnixMilli() {
		t.Fatalf("lost maximum closure clock: %+v", rows[id])
	}
	called := false
	f.d.onSessionGC = func(context.Context, time.Time, time.Duration, SessionGCCheck) error { called = true; return nil }
	shadowOK(t, f.d.runSessionGC(ctx, f.now, nil))
	if called {
		t.Fatal("GC ran before current-boot recovery")
	}
	startCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(func() {
		cancel()
		if a.workerDone != nil {
			wstestutil.WaitSignal(t, "archive worker cleanup", a.workerDone)
		}
	})
	shadowOK(t, a.start(startCtx))
	cancel()
	wstestutil.WaitSignal(t, "archive worker stopped", a.workerDone)
	parentEligible := false
	childChecked, childEligible := false, false
	f.d.onSessionGC = func(ctx context.Context, now time.Time, retention time.Duration, check SessionGCCheck) error {
		return prune(ctx, now, retention, func(ctx context.Context, candidates []SessionGCCandidate) (map[string]bool, error) {
			allowed, err := check(ctx, candidates)
			if err != nil {
				return nil, err
			}
			for _, candidate := range candidates {
				if candidate.ReplyID == id && !candidate.Missing {
					childChecked, childEligible = true, allowed[id]
				}
				if candidate.ReplyID == parentID && !candidate.Missing {
					parentEligible = allowed[parentID]
				}
			}
			return allowed, nil
		})
	}
	shadowOK(t, f.d.runSessionGC(ctx, f.now, nil))
	keys := absent(ctx, []string{id, parentID, unknownID})
	if protected {
		if !parentEligible || !childChecked || childEligible {
			t.Fatalf("protected policy parent=%v child checked=%v allowed=%v", parentEligible, childChecked, childEligible)
		}
		f.now = f.now.Add(24 * time.Hour)
		shadowOK(t, f.d.runSessionGC(ctx, f.now, nil))
		keys = absent(ctx, []string{id, parentID, unknownID})
		if keys == nil || keys[id] || keys[parentID] || keys[unknownID] {
			t.Fatal("protected child, ancestor, or unclassified key removed")
		}
		if _, err := os.Stat(SessionDir(f.d.dir, id)); err != nil {
			t.Fatal(err)
		}
		persisted, err := ReadRegistrationFresh(f.d.dir, id)
		shadowOK(t, err)
		if persisted.ReplyID != id {
			t.Fatal("protected registration lost after reboot GC")
		}
		snap, err := meta.Load(ctx)
		shadowOK(t, err)
		if _, ok := snap.Records[id]; !ok {
			t.Fatal("protected record removed after reboot GC")
		}
		_, durable, err := meta.SessionGCRecords(ctx, []string{id})
		shadowOK(t, err)
		if mode == "durable" && !durable[id] {
			t.Fatal("durable protection removed")
		}
		return
	}
	if !parentEligible || !keys[id] || keys[parentID] || keys[unknownID] {
		t.Fatal("first pass must delete child, retain older eligible parent and unclassified delegate")
	}
	shadowOK(t, f.d.runSessionGC(ctx, f.now, nil))
	if !absent(ctx, []string{parentID})[parentID] {
		t.Fatal("second pass must delete parent")
	}
	shadowOK(t, a.reconcile(ctx, nil))
	rows, err = meta.CatalogGet(ctx, []string{id})
	shadowOK(t, err)
	if _, ok := rows[id]; !ok {
		t.Fatal("startup released closure evidence")
	}
	if f.now.Before(f.d.childGC.retryAt) {
		f.now = f.d.childGC.retryAt
	}
	shadowOK(t, f.d.runSessionGC(ctx, f.now, nil))
	rows, err = meta.CatalogGet(ctx, []string{id})
	shadowOK(t, err)
	if _, ok := rows[id]; ok {
		t.Fatal("closure evidence not released after key deletion")
	}
	if absent(ctx, []string{unknownID})[unknownID] {
		t.Fatal("unclassified delegate deleted")
	}
}

func TestSessionGCPruneClosureGuards(t *testing.T) {
	for _, mode := range []string{"empty", "nil-present", "nil-empty", "unknown-store", "held", "unreadable", "unreconciled", "migration", "pending", "call-recent", "call-malformed", "stop-recent", "stop-malformed", "handoff-recent", "handoff-malformed", "close-recent", "close-malformed", "promoted-recent"} {
		t.Run(mode, func(t *testing.T) {
			f, host, reg := closedGCChild(t)
			id := f.candidate.ReplyID
			switch mode {
			case "empty":
			case "nil-present", "nil-empty":
				reg.Project = ""
				if mode == "nil-present" {
					reg.Project = t.TempDir()
				}
				delete(f.d.index.sessions, id)
			case "unknown-store":
			case "held":
				_, _, err := wsinbox.Send(wsinbox.Dir(SessionDir(f.d.dir, id)), wsinbox.Entry{Parts: []string{"held"}}, f.now)
				shadowOK(t, err)
			case "unreadable":
				dir := wsinbox.Dir(SessionDir(f.d.dir, id))
				shadowOK(t, os.MkdirAll(dir, 0700))
				shadowOK(t, os.WriteFile(filepath.Join(dir, "20261106T120000.000000000Z-0123abcd.json"), []byte("{bad"), 0600))
			case "unreconciled":
				f.d.archive.reconciled.Store(false)
			case "migration":
				shadowOK(t, f.d.meta.PutArchiveMigration(context.Background(), wsmeta.ArchiveMigration{}))
			case "pending":
				f.d.index.sessions[id].pendingHydration = true
			case "call-recent":
				reg.LastCallAt = f.now.Format(time.RFC3339)
			case "call-malformed":
				reg.LastCallAt = "bad"
			case "stop-recent":
				reg.HostStoppedAt = f.now.Format(time.RFC3339)
			case "stop-malformed":
				reg.HostStoppedAt = "bad"
			case "promoted-recent":
				f.row.PromotedAt = f.now.UnixMilli()
				f.putRow(t)
			default:
				rec := host.records[id]
				stamp := f.now.Format(time.RFC3339)
				if mode == "handoff-malformed" || mode == "close-malformed" {
					stamp = "bad"
				}
				if mode == "handoff-recent" || mode == "handoff-malformed" {
					rec.HandedOffAt = stamp
				} else {
					rec.ClosedAt = stamp
				}
				host.records[id] = rec
			}
			shadowOK(t, WriteRegistration(f.d.dir, reg))
			want := 0
			if mode == "empty" {
				want = 1
			}
			f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
			if mode == "unknown-store" {
				f.d.childGC.absent = func(context.Context, []string) map[string]bool { return nil }
			}
			shadowOK(t, f.d.runSessionGC(context.Background(), f.now, nil))
			_, statErr := os.Stat(SessionDir(f.d.dir, id))
			if errors.Is(statErr, os.ErrNotExist) != (want == 1) {
				t.Fatalf("directory error=%v want removed=%d", statErr, want)
			}
			if want == 0 {
				if _, ok := host.AgentRecord(id); !ok {
					t.Fatal("guard lost runner proof")
				}
			}
		})
	}
}

func TestSessionGCClosureRetentionAfterKeyAbsence(t *testing.T) {
	for _, mode := range []string{"unknown-store", "present", "absent", "longer-retention"} {
		t.Run(mode, func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.d.support = closureGCSupport{}
			f.d.archive = newSessionArchive(f.d)
			f.d.archive.rt = f.runtime
			f.d.archive.now = func() time.Time { return f.now }
			f.d.archive.reconciled.Store(true)
			f.d.onSessionGC = func(context.Context, time.Time, time.Duration, SessionGCCheck) error { return nil }
			f.row.ExpiryClass = "closed_subagent"
			f.putRow(t)
			if mode != "unknown-store" {
				f.d.childGC.absent = func(context.Context, []string) map[string]bool {
					if mode == "present" {
						return map[string]bool{}
					}
					return map[string]bool{f.candidate.ReplyID: true}
				}
			}
			if mode == "longer-retention" {
				// Extend retention beyond the original expiry while the key is absent.
				f.d.registryRetention = 2 * 365 * 24 * time.Hour
			}
			shadowOK(t, f.d.archive.reconcile(context.Background(), nil))
			proof, err := f.d.meta.CatalogGet(context.Background(), []string{f.candidate.ReplyID})
			shadowOK(t, err)
			if _, ok := proof[f.candidate.ReplyID]; !ok {
				t.Fatal("startup released proof")
			}
			shadowOK(t, f.d.runSessionGC(context.Background(), f.now, nil))
			rows, err := f.d.meta.CatalogGet(context.Background(), []string{f.candidate.ReplyID})
			shadowOK(t, err)
			_, ok := rows[f.candidate.ReplyID]
			if ok != (mode != "absent") {
				t.Fatalf("retained=%v mode=%s", ok, mode)
			}
			if mode == "longer-retention" {
				f.candidate.Missing = false
				f.check(t, nil, false)
			}
		})
	}
}

func TestSessionGCClosureHotMaintenance(t *testing.T) {
	for _, mode := range []string{"closed", "forgotten", "reactivated", "pending"} {
		t.Run(mode, func(t *testing.T) {
			f, _, reg := closedGCChild(t)
			id := f.candidate.ReplyID
			ctx := context.Background()
			latest := f.old.Add(24 * time.Hour).UnixMilli()
			f.row.ExpiryBasisAt = latest
			f.putRow(t)
			// An old hot writer must not erase the verified maximum.
			shadowOK(t, f.d.meta.CatalogPutHot(ctx, []wsmeta.CatalogRow{{ReplyID: id, Location: wsmeta.ArchiveHot, ExpiryClass: "closed_subagent", ExpiryBasisAt: f.old.UnixMilli()}}, nil, nil, nil))
			rows, err := f.d.meta.CatalogGet(ctx, []string{id})
			shadowOK(t, err)
			if rows[id].ExpiryBasisAt != latest {
				t.Fatal("stale CatalogPutHot reduced closure basis")
			}
			if mode == "forgotten" {
				delete(f.runtime, id)
			}
			if mode == "reactivated" {
				f.runtime[id] = ArchiveRuntimeFacts{Known: true, Parent: "gcparent01", Resident: true}
				reg.HeartbeatAt = f.now.Format(time.RFC3339)
				reg.EndedAt = ""
				shadowOK(t, WriteRegistration(f.d.dir, reg))
				rec := AgentRecordSnapshot{ReplyID: id, Backend: "codex", Role: "implementer", Parent: &AgentRecordParent{Kind: "session", ReplyID: "gcparent01"}, Alive: true, LastActiveAt: f.now}
				raw, err := json.Marshal(rec)
				shadowOK(t, err)
				shadowOK(t, f.d.meta.PutRecord(ctx, id, "", raw))
				f.d.index.sessions[id].session.Registration = reg
			}
			if mode == "pending" {
				f.d.index.sessions[id].pendingHydration = true
			}
			_, err = f.d.archive.upkeepIDs(ctx, []string{id}, nil)
			shadowOK(t, err)
			rows, err = f.d.meta.CatalogGet(ctx, []string{id})
			shadowOK(t, err)
			if mode == "reactivated" {
				if rows[id].ExpiryClass != "" || rows[id].ExpiryBasisAt != 0 {
					t.Fatalf("reactivation retained expiry: %+v", rows[id])
				}
			} else {
				if rows[id].ExpiryClass != "closed_subagent" || rows[id].ExpiryBasisAt < latest {
					t.Fatalf("upkeep lost closure: %+v", rows[id])
				}
			}
			if mode == "pending" {
				// Hydration must be the sole veto, with a positive control.
				facts := f.runtime[id]
				facts.CronUnverified = false
				f.runtime[id] = facts
				f.check(t, nil, false)
				f.d.index.sessions[id].pendingHydration = false
				f.check(t, nil, true)
			}
			if mode == "reactivated" {
				f.check(t, nil, false)
			}
		})
	}
}
