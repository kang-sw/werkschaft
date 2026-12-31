package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var errRecordPersistCommit = errors.New("fixture record commit rejected")

type recordPersistFixture struct {
	dir      string
	db       *wsmeta.Store
	r        *Runner
	c        *conv
	attempts atomic.Int64
	reject   atomic.Bool
}

func newRecordPersistFixture(t *testing.T) *recordPersistFixture {
	t.Helper()
	f := &recordPersistFixture{dir: t.TempDir()}
	wstestutil.CloseBeforeTempDir(t, func() error {
		if f.db != nil {
			return f.db.Close()
		}
		return nil
	})
	f.open(t)
	if _, err := f.db.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	snap, err := f.db.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	f.r = NewRunner(Options{Dir: f.dir, Log: io.Discard, Now: func() time.Time {
		return time.Date(2026, 12, 31, 1, 2, 3, 0, time.UTC)
	}})
	f.r.SetMeta(f.db, snap)
	rec := recordMatchFixture()
	f.c = &conv{r: f.r, id: rec.ReplyID, rec: rec,
		dir: wsdashboard.SessionDir(f.dir, rec.ReplyID), sends: rec.Sends,
		live: &liveWriter{}, inboxC: make(chan struct{}, 1)}
	f.r.convs[rec.ReplyID] = f.c
	f.attempts.Store(0)
	return f
}

func (f *recordPersistFixture) open(t *testing.T) {
	t.Helper()
	db, err := wsmeta.Open(f.dir, wsmeta.Options{
		CheckpointIdle: -1, CheckpointMaxDirtyAge: -1, CheckpointMaxWrites: -1,
		Fault: func(stage string) error {
			if stage == "before-commit" {
				f.attempts.Add(1)
				if f.reject.Load() {
					return errRecordPersistCommit
				}
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.db = db
}

func (f *recordPersistFixture) persist(t *testing.T) {
	t.Helper()
	f.c.wmu.Lock()
	err := f.c.persistRecord()
	f.c.wmu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
}

func (f *recordPersistFixture) row(t *testing.T) (wsmeta.AgentRecord, Record) {
	t.Helper()
	row, found, err := f.db.Record(context.Background(), f.c.id)
	if err != nil || !found {
		t.Fatalf("durable row found=%v err=%v", found, err)
	}
	rec, err := decodeRecord("fixture", f.c.id, row.JSON)
	if err != nil {
		t.Fatal(err)
	}
	return row, rec
}

func (f *recordPersistFixture) baseline() []byte {
	f.r.recordBaseMu.Lock()
	defer f.r.recordBaseMu.Unlock()
	return f.r.recordBase[f.c.id]
}

func (f *recordPersistFixture) reopen(t *testing.T) {
	t.Helper()
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	f.db = nil
	f.open(t)
	snap, err := f.db.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	f.r.SetMeta(f.db, snap)
}

func TestRecordPersistBaselineGuard(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replace func([]byte) ([]byte, bool)
		want    bool
	}{
		{"same allocation", func(b []byte) ([]byte, bool) { return b, true }, true},
		{"equal byte clone", func(b []byte) ([]byte, bool) { return bytes.Clone(b), true }, false},
		{"shorter same allocation", func(b []byte) ([]byte, bool) { return b[:len(b)-1], true }, false},
		{"longer same allocation", func(b []byte) ([]byte, bool) { return b[:len(b)+1], true }, false},
		{"deleted", func([]byte) ([]byte, bool) { return nil, false }, false},
		{"nil replacement", func([]byte) ([]byte, bool) { return nil, true }, false},
		{"empty replacement", func([]byte) ([]byte, bool) { return []byte{}, true }, false},
		{"delete then recreate", func(b []byte) ([]byte, bool) { return bytes.Clone(b), true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Runner{recordBase: map[string][]byte{}}
			baseline := make([]byte, 3, 4)
			copy(baseline, "old")
			r.recordBase["fixture"] = baseline
			if !r.recordBaseUnchanged("fixture", baseline) {
				t.Fatal("current baseline was not recognized")
			}
			current, present := tc.replace(baseline)
			r.recordBaseMu.Lock()
			delete(r.recordBase, "fixture")
			if present {
				r.recordBase["fixture"] = current
			}
			r.recordBaseMu.Unlock()
			if got := r.recordBaseUnchanged("fixture", baseline); got != tc.want {
				t.Fatalf("guard=%v, want %v", got, tc.want)
			}
			if r.recordBaseUnchanged("another", baseline) || r.recordBaseUnchanged("fixture", nil) {
				t.Fatal("missing ID or empty borrowed baseline passed")
			}
		})
	}
}

func TestRecordPersistInsertUpdateNoOpAndFallback(t *testing.T) {
	f := newRecordPersistFixture(t)
	f.c.rec.SchemaVersion = 0
	f.persist(t)
	row, rec := f.row(t)
	if rec.SchemaVersion != recordSchemaVersion || row.Deltas != 0 || f.attempts.Load() != 1 {
		t.Fatalf("first insert: schema=%d deltas=%d attempts=%d", rec.SchemaVersion, row.Deltas, f.attempts.Load())
	}
	baseline := f.baseline()
	f.reject.Store(true)
	f.persist(t)
	if f.attempts.Load() != 1 || !f.r.recordBaseUnchanged(f.c.id, baseline) {
		t.Fatal("no-op attempted a transaction or cloned the baseline")
	}
	f.reject.Store(false)
	if f.c.recordDirty {
		t.Fatal("fixture must exercise ordinary update with recordDirty clear")
	}
	if err := f.c.update(func(rec *Record) { rec.Label = "changed patch" }); err != nil {
		t.Fatal(err)
	}
	row, rec = f.row(t)
	if row.Deltas != 1 || rec.Label != "changed patch" || f.attempts.Load() != 2 {
		t.Fatalf("ordinary update lost: deltas=%d label=%q attempts=%d", row.Deltas, rec.Label, f.attempts.Load())
	}
	if f.r.recordBaseUnchanged(f.c.id, baseline) {
		t.Fatal("changed patch preserved stale baseline identity")
	}
	before := row
	f.persist(t)
	row, _ = f.row(t)
	if f.attempts.Load() != 2 || row.Deltas != before.Deltas || !bytes.Equal(row.JSON, before.JSON) {
		t.Fatal("no-op after patch changed SQLite state")
	}

	if err := f.db.DeleteRecord(context.Background(), f.c.id); err != nil {
		t.Fatal(err)
	}
	if err := f.c.update(func(rec *Record) { rec.Label = "patch to missing row" }); err != nil {
		t.Fatal(err)
	}
	row, rec = f.row(t)
	if row.Deltas != 0 || rec.Label != "patch to missing row" {
		t.Fatalf("patch-to-put fallback: deltas=%d label=%q", row.Deltas, rec.Label)
	}
	f.reopen(t)
	_, rec = f.row(t)
	if rec.Label != "patch to missing row" {
		t.Fatal("fallback did not survive reopen")
	}
}

func TestRecordPersistDeferredCoverageActivity(t *testing.T) {
	f := newRecordPersistFixture(t)
	f.persist(t)
	_, before := f.row(t)
	// This is the actual enqueue coverage/activity writer, with its required
	// locks. It defers the record write until the actor's next flush.
	f.c.wmu.Lock()
	f.c.mu.Lock()
	f.c.noteEnqueuedLocked("fixture-entry", "", true)
	f.c.mu.Unlock()
	f.c.publishEnqueued()
	f.c.wmu.Unlock()
	_, deferred := f.row(t)
	if deferred.Sends != before.Sends || deferred.LastActiveAt != before.LastActiveAt || !f.c.recordDirty {
		t.Fatal("enqueue should defer coverage and activity together")
	}
	f.c.flushRecord()
	row, after := f.row(t)
	if after.Sends != before.Sends+1 || after.LastActiveAt != "2026-12-31T01:02:03Z" ||
		row.Deltas != 1 || f.c.recordDirty {
		t.Fatalf("flush lost deferred metadata: sends=%d active=%q deltas=%d dirty=%v",
			after.Sends, after.LastActiveAt, row.Deltas, f.c.recordDirty)
	}
	f.c.deferRecordPersist = true
	if err := f.c.update(func(rec *Record) {
		openActivitySegment(rec, 1000)
		settleActivitySegment(rec, 1250)
	}); err != nil {
		t.Fatal(err)
	}
	_, deferred = f.row(t)
	if deferred.ActiveMs != 0 || !f.c.recordDirty {
		t.Fatal("deferred update wrote early")
	}
	f.c.deferRecordPersist = false
	f.c.flushRecord()
	_, after = f.row(t)
	if after.ActiveMs != 250 || after.ActivityStartedAt != 0 || f.c.recordDirty {
		t.Fatal("flush lost accumulated activity")
	}
	f.reopen(t)
	_, after = f.row(t)
	if after.ActiveMs != 250 || after.Sends != before.Sends+1 {
		t.Fatal("deferred coverage/activity did not survive reopen")
	}
}

func TestRecordPersistFailedWriteRetry(t *testing.T) {
	for _, firstInsert := range []bool{false, true} {
		t.Run(map[bool]string{false: "patch", true: "put"}[firstInsert], func(t *testing.T) {
			f := newRecordPersistFixture(t)
			if !firstInsert {
				f.persist(t)
			}
			baseline := f.baseline()
			f.reject.Store(true)
			err := f.c.update(func(rec *Record) { rec.Label = "retry value" })
			if !errors.Is(err, errRecordPersistCommit) || !f.c.recordDirty {
				t.Fatalf("failed write err=%v dirty=%v", err, f.c.recordDirty)
			}
			if firstInsert {
				if len(f.baseline()) != 0 {
					t.Fatal("failed insert established a baseline")
				}
				if _, found, err := f.db.Record(context.Background(), f.c.id); err != nil || found {
					t.Fatalf("failed insert persisted: found=%v err=%v", found, err)
				}
			} else {
				_, persisted := f.row(t)
				if persisted.Label != "fixture" || !f.r.recordBaseUnchanged(f.c.id, baseline) {
					t.Fatal("failed patch changed durable state or baseline")
				}
			}
			f.reject.Store(false)
			f.c.flushRecord()
			_, rec := f.row(t)
			if rec.Label != "retry value" || f.c.recordDirty {
				t.Fatal("retry did not commit dirty state")
			}
			attempts := f.attempts.Load()
			f.persist(t)
			if f.attempts.Load() != attempts {
				t.Fatal("retry baseline failed to suppress a subsequent no-op")
			}
			f.reopen(t)
			_, rec = f.row(t)
			if rec.Label != "retry value" {
				t.Fatal("retry did not survive reopen")
			}
		})
	}
}

func TestRecordPersistRestoreAndHolderRebase(t *testing.T) {
	f := newRecordPersistFixture(t)
	f.persist(t)
	old := f.baseline()
	snap, err := f.db.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	f.r.SetMeta(f.db, snap)
	restored := f.baseline()
	snapshotBytes := snap.Records[f.c.id].JSON
	if !bytes.Equal(restored, snapshotBytes) || &restored[0] == &snapshotBytes[0] ||
		f.r.recordBaseUnchanged(f.c.id, old) {
		t.Fatal("SetMeta did not replace baseline with an isolated snapshot copy")
	}
	snapshotBytes[0] = '!'
	if restored[0] != '{' {
		t.Fatal("SetMeta baseline aliases caller-owned snapshot")
	}
	attempts := f.attempts.Load()
	f.persist(t)
	if f.attempts.Load() != attempts {
		t.Fatal("restored baseline caused a duplicate metadata write")
	}
	for _, seq := range []uint64{42, 43} {
		previous := f.baseline()
		if err := f.r.persistSQLiteHolderSeq(f.c.id, f.c.rec.HolderID, seq); err != nil {
			t.Fatal(err)
		}
		f.c.rec.HolderSeq = seq
		if f.r.recordBaseUnchanged(f.c.id, previous) {
			t.Fatal("cursor writer retained a stale baseline")
		}
		attempts := f.attempts.Load()
		f.persist(t)
		row, rec := f.row(t)
		if rec.HolderSeq != seq || row.Deltas != 0 || f.attempts.Load() != attempts {
			t.Fatalf("cursor metadata duplicated: seq=%d want=%d deltas=%d", rec.HolderSeq, seq, row.Deltas)
		}
	}
	// Cursors are monotonic within a holder. A zero cursor belongs to a
	// newly attached holder, whose reset is persisted before cursor writes.
	if err := f.c.update(func(rec *Record) { rec.resetHolder("replacement-holder", 123) }); err != nil {
		t.Fatal(err)
	}
	previous := f.baseline()
	f.reject.Store(true)
	if err := f.r.persistSQLiteHolderSeq(f.c.id, f.c.rec.HolderID, 1); !errors.Is(err, errRecordPersistCommit) {
		t.Fatalf("failed cursor err=%v", err)
	}
	if !f.r.recordBaseUnchanged(f.c.id, previous) {
		t.Fatal("failed cursor replaced baseline")
	}
	f.reject.Store(false)
	if err := f.r.persistSQLiteHolderSeq(f.c.id, f.c.rec.HolderID, 0); err != nil {
		t.Fatal(err)
	}
	if f.r.recordBaseUnchanged(f.c.id, previous) {
		t.Fatal("zero cursor failed to rebase")
	}
	attempts = f.attempts.Load()
	f.persist(t)
	if f.attempts.Load() != attempts {
		t.Fatal("zero cursor caused duplicate metadata")
	}
	f.reopen(t)
	row, rec := f.row(t)
	if rec.HolderSeq != 0 || rec.HolderID != "replacement-holder" || row.Deltas != 1 {
		t.Fatal("holder rebase did not survive reopen without duplicate metadata")
	}
}

func TestRecordPersistDeleteAndRecreate(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		t.Run(map[bool]string{false: "deleteMetaSession", true: "rollbackImportedLead"}[rollback], func(t *testing.T) {
			f := newRecordPersistFixture(t)
			f.persist(t)
			baseline := f.baseline()
			if rollback {
				if err := f.r.rollbackImportedLead(f.c.id, f.c.dir); err != nil {
					t.Fatal(err)
				}
			} else {
				f.r.deleteMetaSession(f.c.id)
			}
			if len(f.baseline()) != 0 || f.r.recordBaseUnchanged(f.c.id, baseline) {
				t.Fatal("deletion preserved baseline proof")
			}
			if _, found, err := f.db.Record(context.Background(), f.c.id); err != nil || found {
				t.Fatalf("deleted row found=%v err=%v", found, err)
			}
			f.persist(t)
			row, rec := f.row(t)
			if rec.Label != f.c.rec.Label || row.Deltas != 0 || f.r.recordBaseUnchanged(f.c.id, baseline) {
				t.Fatal("equal-byte recreation reused the deleted proof")
			}
			f.reopen(t)
			f.row(t)
		})
	}
}

func TestRecordPersistColdWriters(t *testing.T) {
	t.Run("dropColdCurlSlotGrant", func(t *testing.T) {
		f := newRecordPersistFixture(t)
		f.c.rec.CurlSlotGrants = []string{"fixture-a", "fixture-b"}
		f.persist(t)
		base := f.baseline()
		f.reject.Store(true)
		if err := f.r.dropColdCurlSlotGrant(f.db, f.c.id, "fixture-a"); !errors.Is(err, errRecordPersistCommit) {
			t.Fatalf("failed grant purge err=%v", err)
		}
		if !f.r.recordBaseUnchanged(f.c.id, base) {
			t.Fatal("failed grant purge replaced baseline")
		}
		_, before := f.row(t)
		if !reflect.DeepEqual(before.CurlSlotGrants, f.c.rec.CurlSlotGrants) {
			t.Fatal("failed grant purge changed durable grants")
		}
		f.reject.Store(false)
		for _, slot := range []string{"fixture-a", "fixture-b"} {
			previous := f.baseline()
			if err := f.r.dropColdCurlSlotGrant(f.db, f.c.id, slot); err != nil {
				t.Fatal(err)
			}
			if f.r.recordBaseUnchanged(f.c.id, previous) {
				t.Fatal("curl grant writer preserved stale baseline")
			}
			_, current := f.row(t)
			f.c.rec = current
			attempts := f.attempts.Load()
			f.persist(t)
			if f.attempts.Load() != attempts {
				t.Fatal("rebased grant produced duplicate metadata")
			}
		}
		f.reopen(t)
		_, rec := f.row(t)
		if len(rec.CurlSlotGrants) != 0 {
			t.Fatal("purged grants reappeared")
		}
	})
	t.Run("dropColdCurlSlotGrant unreadable baseline", func(t *testing.T) {
		f := newRecordPersistFixture(t)
		f.c.rec.CurlSlotGrants = []string{"fixture-a"}
		f.persist(t)
		f.r.recordBaseMu.Lock()
		f.r.recordBase[f.c.id] = []byte("damaged baseline")
		f.r.recordBaseMu.Unlock()
		if err := f.r.dropColdCurlSlotGrant(f.db, f.c.id, "fixture-a"); err != nil {
			t.Fatal(err)
		}
		if len(f.baseline()) != 0 {
			t.Fatal("unreadable baseline remained eligible for diff")
		}
		_, rec := f.row(t)
		f.c.rec = rec
		f.c.rec.Label = "after damaged baseline"
		f.persist(t)
		row, rec := f.row(t)
		if row.Deltas != 0 || len(rec.CurlSlotGrants) != 0 || rec.Label != "after damaged baseline" {
			t.Fatal("damaged baseline did not fall back to a complete put")
		}
	})
	t.Run("pruneClosedBase", func(t *testing.T) {
		f := newRecordPersistFixture(t)
		f.persist(t)
		old := f.baseline()
		other := bytes.Clone(old)
		f.r.recordBaseMu.Lock()
		f.r.recordBase["unrelated"] = other
		f.r.recordBaseMu.Unlock()
		f.r.mu.Lock()
		f.r.queueClosedBasePruneLocked(f.c.id)
		f.r.mu.Unlock()
		f.r.pruneClosedBase()
		if len(f.baseline()) != 0 || f.r.recordBaseUnchanged(f.c.id, old) ||
			!f.r.recordBaseUnchanged("unrelated", other) {
			t.Fatal("prune did not target exactly the queued baseline")
		}
		f.row(t) // Eviction must retain the durable row.
		f.c.rec.Label = "after cold prune"
		f.persist(t)
		row, rec := f.row(t)
		if row.Deltas != 0 || rec.Label != "after cold prune" {
			t.Fatal("pruned baseline did not fall back to a complete put")
		}
	})
}

func TestRecordPersistCloneAndTransferWriters(t *testing.T) {
	t.Run("createCloneRecord", func(t *testing.T) {
		f := newRecordPersistFixture(t)
		if err := f.r.createCloneRecord(context.Background(), f.c.dir, f.c.rec); err != nil {
			t.Fatal(err)
		}
		base := f.baseline()
		assertRecordMatch(t, f.c.rec, base, true)
		attempts := f.attempts.Load()
		f.persist(t)
		if f.attempts.Load() != attempts || !f.r.recordBaseUnchanged(f.c.id, base) {
			t.Fatal("fresh clone produced a duplicate write")
		}
		f.c.rec.Label = "conflicting clone"
		if err := f.r.createCloneRecord(context.Background(), f.c.dir, f.c.rec); err == nil {
			t.Fatal("clone unexpectedly overwrote an existing row")
		}
		if !f.r.recordBaseUnchanged(f.c.id, base) {
			t.Fatal("failed clone replaced baseline")
		}
		f.persist(t)
		row, rec := f.row(t)
		if row.Deltas != 1 || rec.Label != "conflicting clone" {
			t.Fatal("clone baseline did not support a subsequent patch")
		}
	})
	t.Run("transferAgentRecord", func(t *testing.T) {
		f := newRecordPersistFixture(t)
		f.persist(t)
		f.r.opts.Backends = map[string]BackendRegistration{
			BackendWerk: {ProcessKind: ProcessDurable},
		}
		old := f.baseline()
		f.c.rec.Backend = BackendWerk
		if err := f.r.transferAgentRecord(f.c.dir, f.c.rec); err != nil {
			t.Fatal(err)
		}
		if f.r.recordBaseUnchanged(f.c.id, old) {
			t.Fatal("durable transfer preserved old baseline")
		}
		private, found, err := f.db.DurableAgentRecord(context.Background(), f.c.id)
		if err != nil || !found || private.Backend != BackendWerk {
			t.Fatalf("private transfer found=%v backend=%q err=%v", found, private.Backend, err)
		}
		if !bytes.Equal(private.JSON, recordMatchJSON(t, f.c.rec)) {
			t.Fatal("private transfer lost complete record")
		}
		_, projection := f.row(t)
		if projection.HandedOffAt == "" {
			t.Fatal("durable transfer left runnable common authority")
		}
		old = f.baseline()
		f.c.rec.Backend = BackendClaude
		f.c.rec.Label = "external again"
		f.reject.Store(true)
		if err := f.r.transferAgentRecord(f.c.dir, f.c.rec); !errors.Is(err, errRecordPersistCommit) {
			t.Fatalf("failed transfer err=%v", err)
		}
		if !f.r.recordBaseUnchanged(f.c.id, old) {
			t.Fatal("failed transfer changed baseline")
		}
		f.reject.Store(false)
		if err := f.r.transferAgentRecord(f.c.dir, f.c.rec); err != nil {
			t.Fatal(err)
		}
		if _, found, err := f.db.DurableAgentRecord(context.Background(), f.c.id); err != nil || found {
			t.Fatalf("external transfer retained private authority: found=%v err=%v", found, err)
		}
		assertRecordMatch(t, f.c.rec, f.baseline(), true)
		attempts := f.attempts.Load()
		f.persist(t)
		if f.attempts.Load() != attempts {
			t.Fatal("transfer baseline caused a duplicate write")
		}
		f.reopen(t)
		_, rec := f.row(t)
		if rec.Backend != BackendClaude || rec.Label != "external again" {
			t.Fatal("transfer did not survive reopen")
		}
	})
}

func TestRecordPersistMoveClaimsWriter(t *testing.T) {
	f := newRecordPersistFixture(t)
	f.c.rec.Mail = []string{"same", "same", "last"}
	f.persist(t)
	retry := wsmeta.SessionMigrationRetry{
		OpID: "recordproof:destination", SourceReplyID: f.c.id, TargetReplyID: "destination",
		ClaimedMail: append([]string(nil), f.c.rec.Mail...), CreatedAt: 123,
	}
	old := f.baseline()
	f.reject.Store(true)
	if err := f.r.changeMoveClaims(retry, f.db.BeginSessionMigrationWithClaims); !errors.Is(err, errRecordPersistCommit) {
		t.Fatalf("failed claims commit err=%v", err)
	}
	if !f.r.recordBaseUnchanged(f.c.id, old) {
		t.Fatal("failed claims transaction invalidated baseline")
	}
	f.reject.Store(false)
	if err := f.r.changeMoveClaims(retry, f.db.BeginSessionMigrationWithClaims); err != nil {
		t.Fatal(err)
	}
	if len(f.baseline()) != 0 {
		t.Fatal("claims commit retained baseline")
	}
	_, rec := f.row(t)
	if len(rec.Mail) != 0 {
		t.Fatal("claims were not transferred from the authoritative record")
	}
	f.c.wmu.Lock()
	f.c.setMoveClaims(nil)
	f.c.wmu.Unlock()
	f.persist(t)
	old = f.baseline()
	f.reject.Store(true)
	if err := f.r.changeMoveClaims(retry, f.db.AbortSessionMigrationWithClaims); !errors.Is(err, errRecordPersistCommit) {
		t.Fatalf("failed claims abort err=%v", err)
	}
	if !f.r.recordBaseUnchanged(f.c.id, old) {
		t.Fatal("failed claims abort replaced baseline")
	}
	f.reject.Store(false)
	if err := f.r.changeMoveClaims(retry, f.db.AbortSessionMigrationWithClaims); err != nil {
		t.Fatal(err)
	}
	if len(f.baseline()) != 0 || f.r.recordBaseUnchanged(f.c.id, old) {
		t.Fatal("claims abort retained baseline")
	}
	f.c.wmu.Lock()
	f.c.setMoveClaims(retry.ClaimedMail)
	f.c.wmu.Unlock()
	f.persist(t)
	f.reopen(t)
	_, rec = f.row(t)
	if !reflect.DeepEqual(rec.Mail, retry.ClaimedMail) {
		t.Fatal("claims abort lost duplicate claims on reopen")
	}
}

func TestRecordPersistUnknownFieldsReopen(t *testing.T) {
	f := newRecordPersistFixture(t)
	members := unansweredRecordMembers(t, recordMatchJSON(t, f.c.rec))
	members["future_metadata"] = json.RawMessage(`{"large":9007199254740993,"nested":[true,{"value":"<>&"}]}`)
	if err := json.Unmarshal(recordMatchJSON(t, members), &f.c.rec); err != nil {
		t.Fatal(err)
	}
	f.persist(t)
	assertRecordMatch(t, f.c.rec, f.baseline(), false)
	if err := f.c.update(func(rec *Record) {
		rec.Label = "known change"
		rec.MCPEnv["A_FIXTURE"] = "nested change"
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := f.row(t)
	f.reopen(t)
	row, rec := f.row(t)
	got := unansweredRecordMembers(t, row.JSON)
	if rec.Label != "known change" || rec.MCPEnv["A_FIXTURE"] != "nested change" ||
		!bytes.Equal(got["future_metadata"], recordMatchJSON(t, members["future_metadata"])) {
		t.Fatal("known patch or unknown metadata was lost on reopen")
	}
	f.c.rec = rec
	attempts := f.attempts.Load()
	f.persist(t)
	after, _ := f.row(t)
	if f.attempts.Load() != attempts || after.Deltas != before.Deltas || !bytes.Equal(after.JSON, row.JSON) {
		t.Fatal("reopened unknown metadata generated a duplicate write")
	}
	snap, err := f.db.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Records) != 1 {
		t.Fatalf("metadata duplicated rows: records=%d", len(snap.Records))
	}
	assertNotExist(t, filepath.Join(f.c.dir, recordFileName))
}
