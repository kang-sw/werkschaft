package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestMigrationRecoveryDefersInboxAdmission(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	c := h.runner.resident(id)
	gen := c.record().OpenGen
	h.runner.deferMigrationRecovery(id)
	var activity uint64
	c.do(func() { activity = c.alarmActivityGen })
	if err := h.runner.DeliverAlarmCheck(id, activity, "alarm"); !errors.Is(err, ErrAlarmLeadBusy) {
		t.Fatalf("alarm during recovery: %v", err)
	}
	if err := h.runner.DeliverMeetingTranscript(id, "transcript"); !errors.Is(err, ErrMeetingLeadBusy) {
		t.Fatalf("meeting during recovery: %v", err)
	}
	if err := h.runner.DeliverWhiteboardAudit(id, "audit"); err == nil {
		t.Fatal("accepted whiteboard audit during recovery")
	}
	if ok, err := h.runner.DeliverCron(id, wsinbox.Cron{ID: "cron"}, "prompt"); ok || err == nil {
		t.Fatalf("scheduled prompt accepted=%t err=%v", ok, err)
	}
	if outcome, err := h.runner.AdmitCompletion(id, gen, "event", "completion"); err != nil || outcome != CompletionDeferred {
		t.Fatalf("completion outcome=%v err=%v", outcome, err)
	}
	if _, err := h.runner.Send(id, "message"); err == nil {
		t.Fatal("accepted input during recovery")
	}
	if err := h.runner.PageInput(id, func() bool { t.Fatal("page write ran during recovery"); return false }); err == nil {
		t.Fatal("admitted page input during recovery")
	}
	if _, err := h.runner.CloseConversation(id); err == nil {
		t.Fatal("closed a session awaiting recovery")
	}
	if held, err := wsinbox.Held(c.inbox); err != nil || len(held) != 0 {
		t.Fatalf("held inputs=%v err=%v", held, err)
	}
}

// A cold row can first appear via archive promotion. Even an already closed
// incomplete clone must never reach the closed index, where Reopen can find it.
func TestMigrationIncompleteCloneArchiveQuarantine(t *testing.T) {
	t.Parallel()
	h, stores, store := startMigrationMetaHarness(t)
	ctx := context.Background()
	const id = "partialclone"
	rec := Record{
		ReplyID: id, Backend: BackendClaude, Root: t.TempDir(), WSKey: "partial-clone-key",
		Lead: true, ClosedAt: "2026-01-01T00:00:00Z", CloneIncomplete: true,
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutRecord(ctx, id, "", raw); err != nil {
		t.Fatal(err)
	}
	if err := h.runner.AdoptArchived(id); err == nil {
		t.Fatal("archive promotion adopted an incomplete clone")
	}
	if _, err := h.runner.Get(id); !errors.Is(err, errUnknown) {
		t.Fatalf("Get after refused promotion = %v", err)
	}

	// The absence of any input, even across repeated restarts, cannot
	// establish that an old runner never used this session.
	for range 2 {
		restartMigrationMetaRunner(t, h, store)
		if !h.runner.migrationRecoveryPending(id) || h.runner.ReviveLead(id) == nil {
			t.Fatal("quarantined archive permitted revival")
		}
		if _, err := h.runner.Reopen(id); err == nil {
			t.Fatal("quarantined archive permitted reopen")
		}
		row, found, err := store.Record(ctx, id)
		if err != nil || !found || !retentionJSONEqual(row.JSON, raw) || len(stores.discardCalls) != 0 {
			t.Fatalf("archived clone changed: found=%v err=%v row=%s discards=%v", found, err, row.JSON, stores.discardCalls)
		}
		if _, err := h.runner.Get(id); !errors.Is(err, errUnknown) {
			t.Fatalf("Get after quarantine = %v", err)
		}
	}
}

func TestMigrationIncompleteCloneDurableStartup(t *testing.T) {
	t.Parallel()
	h, _, store := startMigrationMetaHarness(t)
	h.runner.Close()
	const backend = "clone-durable"
	h.opts.Backends = map[string]BackendRegistration{backend: {ProcessKind: ProcessDurable}}
	ctx := context.Background()
	// The common row can be the only available history, or a private
	// snapshot can be authoritative over a stale common row.
	common, private := map[string][]byte{}, map[string][]byte{}
	for _, id := range []string{"projectiononly", "privateclone", "markedprojection"} {
		rec := Record{ReplyID: id, Backend: backend, Lead: true, Root: t.TempDir(), WSKey: id + "-key", CloneIncomplete: true}
		if id != "projectiononly" {
			rec.CloneIncomplete = id == "privateclone"
			raw, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{ReplyID: id, Backend: backend, JSON: raw}); err != nil {
				t.Fatal(err)
			}
			private[id] = raw
			rec.CloneIncomplete = id == "markedprojection"
		}
		raw, err := json.Marshal(durableHistoryProjection(rec))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutRecord(ctx, id, "", raw); err != nil {
			t.Fatal(err)
		}
		common[id] = raw
	}
	restartMigrationMetaRunner(t, h, store)
	for id, want := range common {
		if row, found, err := store.DurableAgentRecord(ctx, id); err != nil || found != (private[id] != nil) || !bytes.Equal(row.JSON, private[id]) {
			t.Fatalf("%s private row changed: found=%t err=%v", id, found, err)
		}
		if row, found, err := store.Record(ctx, id); err != nil || !found || !retentionJSONEqual(row.JSON, want) {
			t.Fatalf("%s common row changed: found=%t err=%v", id, found, err)
		}
		if _, err := h.runner.Get(id); !errors.Is(err, errUnknown) || !h.runner.migrationRecoveryPending(id) {
			t.Fatalf("%s not quarantined at startup: %v", id, err)
		}
	}
}

func TestMigrationCloneCompletionWriteFailure(t *testing.T) {
	for _, kind := range []string{"common", "durable"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			h, stores, store := startMigrationMetaHarness(t)
			fail := errors.New("cannot commit clone")
			reject := func(next Record) error {
				if next.MigrationNotice == nil {
					return nil
				}
				if next.cloneStaged || next.CloneIncomplete {
					return errors.New("invalid publication candidate")
				}
				return fail
			}
			if kind == "durable" {
				h.runner.Close()
				reg := h.opts.Backends[BackendClaude]
				reg.ProcessKind = ProcessDurable
				h.opts.Backends[BackendClaude] = reg
				h.opts.beforeDurableWrite = reject
				restartMigrationMetaRunner(t, h, store)
			}
			src := seedCloneCopies(t, h, stores)
			var dst string
			var staged *conv
			stores.onCopyAttachments = func(_, id string) error {
				dst = id
				c := h.runner.resident(id)
				if c == nil || !c.record().cloneStaged {
					return errors.New("destination missing staged actor")
				}
				staged = c
				if kind == "common" {
					c.do(func() {
						c.wmu.Lock()
						defer c.wmu.Unlock()
						c.onPersistRecord = reject
					})
				}
				return nil
			}
			_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
				Mode: wsdashboard.MigrationClone, SourceReplyID: src, TargetRoot: t.TempDir(),
			})
			if !errors.Is(err, fail) || dst == "" || !h.runner.residentConv(src) || h.runner.residentConv(dst) {
				t.Fatalf("completion failure did not roll back the destination %q: %v", dst, err)
			}
			assertCloneUnpublished(t, h, dst)
			if staged == nil {
				t.Fatal("staged actor was not retained")
			}
			if !staged.closedMirror.Load() || !staged.closedOrParked.Load() {
				t.Fatalf("aborted staged actor mirrors closed=%t closedOrParked=%t, want both true", staged.closedMirror.Load(), staged.closedOrParked.Load())
			}
			assertNotExist(t, filepath.Join(h.dir, cloneStageRoot, dst))
			if len(stores.discardCalls) != 0 || len(stores.agendas) != 1 || len(stores.boards) != 1 || len(stores.attachments) != 1 {
				t.Fatal("failed publication touched final stores")
			}
		})
	}
}
