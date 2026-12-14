package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestArchiveTierLadder(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	base := archiveFacts{Session: Session{Registration: Registration{ReplyID: "lead", Hosted: true, HostStopped: true, RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}, Lifecycle: SessionAsleep}, Runtime: ArchiveRuntimeFacts{Known: true, Lead: true, Parked: true}}
	cases := []struct {
		name   string
		change func(*archiveFacts)
		tier   int
	}{
		{"hidden", func(f *archiveFacts) { f.Session.Hidden = true }, 3},
		{"asleep", func(f *archiveFacts) {}, 4},
		{"stopped", func(f *archiveFacts) {
			f.Session.Lifecycle = SessionStopped
			f.Session.RegisteredAt = now.Format(time.RFC3339)
		}, 4},
		{"closed child", func(f *archiveFacts) {
			f.Runtime.Lead = false
			f.Runtime.Parent = "parent"
			f.Runtime.Closed = true
			f.ParentClosed = true
		}, 1},
		{"closed lead", func(f *archiveFacts) {
			f.Runtime.Closed = true
			f.Session.HostPID = 123
			f.Session.CountPolicy = 3
			f.Runtime.UnreadMail = 8
			f.Session.OpenAckIDs = "1"
		}, 2},
		{"ended cli", func(f *archiveFacts) { f.Session.Hosted = false; f.Runtime = ArchiveRuntimeFacts{} }, 2},
		{"unknown agent", func(f *archiveFacts) { f.Runtime.Known = false }, 5},
		{"live", func(f *archiveFacts) { f.Session.HeartbeatAt = now.Format(time.RFC3339) }, 5},
		{"resident", func(f *archiveFacts) { f.Runtime.Resident = true }, 5},
		{"exec", func(f *archiveFacts) { f.Runtime.ExecLive = 1 }, 5},
		{"cron unverified", func(f *archiveFacts) { f.Runtime.CronUnverified = true }, 4},
		{"cron held", func(f *archiveFacts) { f.Runtime.CronHeld = true }, 5},
		{"cron scheduled", func(f *archiveFacts) { f.Runtime.CronScheduled = true }, 5},
		{"turn", func(f *archiveFacts) { f.Runtime.TurnOpen = true }, 5},
		{"busy", func(f *archiveFacts) { f.Runtime.Busy = true }, 5},
		{"companion", func(f *archiveFacts) { f.Runtime.CompanionRole = "mini" }, 5},
		{"support", func(f *archiveFacts) { f.Support = true }, 5},
		{"asks", func(f *archiveFacts) { f.Session.OpenAskIDs = "1" }, 5},
		{"acks", func(f *archiveFacts) { f.Session.OpenAckIDs = "1" }, 5},
		{"policy", func(f *archiveFacts) { f.Session.CountPolicy = 1 }, 5},
		{"unheld ack", func(f *archiveFacts) { f.Session.CountUnheldAcks = 1 }, 5},
		{"mail", func(f *archiveFacts) { f.Runtime.UnreadMail = 1 }, 5},
		{"reports", func(f *archiveFacts) { f.Runtime.PendingReports = 1 }, 5},
		{"pid", func(f *archiveFacts) { f.Session.HostPID = 1 }, 5},
		{"recent", func(f *archiveFacts) { f.Runtime.LastActiveAt = now.Add(-time.Hour); f.Session.RegisteredAt = "" }, 5},
		{"cooldown", func(f *archiveFacts) { f.Catalog.PromotedAt = now.Add(-23 * time.Hour).UnixMilli() }, 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := base
			tc.change(&f)
			got, why := classifyArchiveTier(f, now)
			if got != tc.tier {
				t.Fatalf("tier %d (%s), want %d", got, why, tc.tier)
			}
		})
	}
}
func TestArchiveClosureProtectsTreeAndGroupsMini(t *testing.T) {
	now := time.Now()
	lead := archiveFacts{Session: Session{Registration: Registration{ReplyID: "lead", Hosted: true, HostStopped: true, RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}, Hidden: true}, Runtime: ArchiveRuntimeFacts{Known: true, Lead: true, Parked: true, MiniReplyID: "mini"}}
	child := archiveFacts{Session: Session{Registration: Registration{ReplyID: "child", Agent: true, EndedAt: now.Add(-time.Hour).Format(time.RFC3339), RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}}, Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "lead"}}
	mini := child
	mini.Session.ReplyID = "mini"
	mini.Runtime.Parent = ""
	mini.Runtime.MiniOwnerReplyID = "lead"
	mini.Runtime.Retired = true
	facts := map[string]archiveFacts{"lead": lead, "child": child, "mini": mini}
	groups := buildArchiveGroups(facts, now)
	if len(groups) != 1 || len(groups[0].Members) != 3 {
		t.Fatalf("closure %+v", groups)
	}
	child.Runtime.ExecLive = 1
	facts["child"] = child
	if got := buildArchiveGroups(facts, now); len(got) != 0 {
		t.Fatalf("live child did not protect tree: %+v", got)
	}
}
func TestArchiveClockAndExpiry(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)
	cases := []struct {
		source string
		f      archiveFacts
		at     time.Time
	}{
		{"activity", archiveFacts{ToolAt: old, MessageAt: old.Add(time.Hour)}, old.Add(time.Hour)},
		{"host_stopped", archiveFacts{Session: Session{Registration: Registration{HostStoppedAt: old.Format(time.RFC3339)}}}, old},
		{"registered", archiveFacts{Session: Session{Registration: Registration{RegisteredAt: old.Format(time.RFC3339), HeartbeatAt: now.Format(time.RFC3339)}}}, old},
		{"created", archiveFacts{Runtime: ArchiveRuntimeFacts{LastActiveAt: now.Add(25 * time.Hour), CreatedAt: old}}, old},
		{"dir_mtime", archiveFacts{DirMtime: old}, old},
	}
	for _, tc := range cases {
		t.Run(tc.source, func(t *testing.T) {
			at, source := archiveClock(tc.f, now)
			if !at.Equal(tc.at) || source != tc.source {
				t.Fatalf("%v %s", at, source)
			}
		})
	}
	f := archiveFacts{Session: Session{Registration: Registration{RegisteredAt: old.Format(time.RFC3339), EndedAt: now.Add(-time.Hour).Format(time.RFC3339)}}}
	cl, at := archiveExpiry(f, now)
	if cl != "ended_cli" || !at.Equal(now.Add(-time.Hour)) {
		t.Fatalf("expiry %s %v", cl, at)
	}
	f.Session.Harness = "pi"
	if cl, _ := archiveExpiry(f, now); cl != "" {
		t.Fatal("Pi history expires")
	}
}
func archiveMigrationFixture(t *testing.T, n int) (*sessionArchive, *wsmeta.Snapshot) {
	t.Helper()
	dir := t.TempDir()
	meta, snap := openTestMetaStore(t, dir)
	idx := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Log: io.Discard, SessionIndex: meta})
	t.Cleanup(idx.Close)
	a := newSessionArchive(&Daemon{dir: dir, meta: meta, index: idx, layout: openRailLayoutStoreFromMeta(dir, meta, snap), log: io.Discard})
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	snapshot := &wsmeta.Snapshot{SessionIndexSeeded: true, SessionIndex: map[string]wsmeta.SessionIndexEntry{}}
	var entries []wsmeta.SessionIndexEntry
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("fixture%05d", i)
		a.listed = append(a.listed, id)
		reg := Registration{ReplyID: id, RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339), EndedAt: now.Add(-47 * time.Hour).Format(time.RFC3339)}
		raw, _ := json.Marshal(reg)
		path := SessionDir(dir, id)
		shadowOK(t, os.MkdirAll(path, 0700))
		shadowOK(t, os.WriteFile(filepath.Join(path, registrationFileName), raw, 0600))
		row := wsmeta.SessionIndexEntry{ReplyID: id, RegistrationJSON: raw}
		entries = append(entries, row)
		snapshot.SessionIndex[id] = row
	}
	shadowOK(t, meta.PutSessionIndexBatch(context.Background(), entries, true))
	idx.HydrateFromSnapshot(snapshot)
	return a, snapshot
}
// archiveCatalogHotForTest drives the one-shot hot-catalog backfill to
// completion so eviction can select indexed candidates.
func archiveCatalogHotForTest(t *testing.T, a *sessionArchive) {
	t.Helper()
	for i := 0; i < 100000; i++ {
		done, err := a.backfillStep(context.Background())
		shadowOK(t, err)
		if done {
			return
		}
	}
	t.Fatal("hot-catalog backfill stalled")
}

// TestArchiveMigrationResumeAndBoundedRestart is the default-lane twin of the
// heavy TestArchiveMigration7515ResumeAndBoundedRestart. n = 700 already
// crosses every production bound the contract depends on: classification
// batches of 64 (11 batches, crash/resume cursor fixture00063), eviction passes
// capped at 32 groups (200 excess sessions need >= 7 passes), and
// archiveHotTarget (500).
func TestArchiveMigrationResumeAndBoundedRestart(t *testing.T) {
	runArchiveMigrationResumeAndBoundedRestart(t, 700)
}

func runArchiveMigrationResumeAndBoundedRestart(t *testing.T, n int) {
	t.Helper()
	const classifyBatch, evictCap = 64, 32
	if n <= classifyBatch || n-archiveHotTarget <= evictCap {
		t.Fatalf("fixture %d does not cross batch=%d, evict cap=%d above hot target=%d", n, classifyBatch, evictCap, archiveHotTarget)
	}
	a, _ := archiveMigrationFixture(t, n)
	ctx := context.Background()
	crash := errors.New("injected after durable batch")
	a.yield = func(context.Context) error { return crash }
	done, err := a.migrateStep(ctx)
	if done || !errors.Is(err, crash) {
		t.Fatalf("%v %v", done, err)
	}
	m, err := a.meta.ArchiveMigrationState(ctx)
	shadowOK(t, err)
	if m.Classified || m.Complete || m.Cursor != "fixture00063" {
		t.Fatalf("early marker %+v", m)
	}
	a.yield = nil
	batches := 1
	for !m.Classified {
		done, err = a.migrateStep(ctx)
		shadowOK(t, err)
		if done {
			t.Fatal("completed during classify")
		}
		batches++
		m, err = a.meta.ArchiveMigrationState(ctx)
		shadowOK(t, err)
	}
	if want := (n + classifyBatch - 1) / classifyBatch; batches != want {
		t.Fatalf("classification batches=%d, want %d", batches, want)
	}
	moveSteps := 0
	for pass := 0; pass < 300; pass++ {
		done, err = a.migrateStep(ctx)
		shadowOK(t, err)
		moveSteps++
		if done {
			break
		}
		if pass == 299 {
			t.Fatal("migration stalled")
		}
	}
	if minPasses := (n - archiveHotTarget + evictCap - 1) / evictCap; moveSteps < minPasses {
		t.Fatalf("move steps=%d, want >= %d bounded eviction passes", moveSteps, minPasses)
	}
	if a.hotCount() != 500 {
		t.Fatalf("hot=%d", a.hotCount())
	}
	if a.registrationReads.Load() != 0 {
		t.Fatal("read registrations despite index rows")
	}
	snap, err := a.meta.Load(ctx)
	shadowOK(t, err)
	if len(snap.SessionIndex) != 500 || len(snap.Records) != 0 {
		t.Fatalf("restart hydration hot=%d records=%d", len(snap.SessionIndex), len(snap.Records))
	}
	t.Logf("fixture=%d classification_batches=%d move_steps=%d registration_reads=%d restart_rows_hydrated=%d cold_records_decoded=%d promotions=%d rearchives=%d", n, batches, moveSteps, a.registrationReads.Load(), len(snap.SessionIndex), len(snap.Records), a.promotions.Load(), a.rearchives.Load())
}
func TestArchiveEvictBoundedAndCooldown(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 540)
	archiveCatalogHotForTest(t, a)
	moved, err := a.evictPass(context.Background())
	shadowOK(t, err)
	if moved != 32 || a.hotCount() != 508 {
		t.Fatalf("moved=%d hot=%d", moved, a.hotCount())
	}
	rows, err := a.meta.CatalogGet(context.Background(), []string{"fixture00000"})
	shadowOK(t, err)
	bucket := rows["fixture00000"].BucketDate
	promoted, err := a.Promote(context.Background(), "fixture00000")
	shadowOK(t, err)
	if !promoted || a.promotions.Load() != 1 {
		t.Fatal("promotion counter")
	}
	// Exp
	a.idx.RefreshSession("fixture00000")
	facts, err := a.collectArchiveFacts(context.Background(), []string{"fixture00000"}, false)
	shadowOK(t, err)
	if tier, _ := classifyArchiveTier(facts["fixture00000"], a.now()); tier != 5 {
		t.Fatal("promotion lost cooldown")
	}
	if !archiveExists(SessionDir(a.dir, "fixture00000")) || archiveExists(ArchivedSessionDir(a.dir, bucket, "fixture00000")) {
		t.Fatal("promotion location")
	}
}
