package wsagent

import (
	"context"
	"encoding/json"
	"errors"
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
func TestMigrationIncompleteCloneArchiveAndCleanupRetry(t *testing.T) {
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

	stores.mu.Lock()
	stores.discardErr = errors.New("external store unavailable")
	stores.mu.Unlock()
	restartMigrationMetaRunner(t, h, store)
	if !h.runner.migrationRecoveryPending(id) || h.runner.ReviveLead(id) == nil {
		t.Fatal("failed cleanup permitted revival")
	}
	if _, err := h.runner.Reopen(id); err == nil {
		t.Fatal("failed cleanup permitted reopen")
	}
	if _, found, err := store.Record(ctx, id); !found || err != nil {
		t.Fatalf("missing cleanup marker: found=%t err=%v", found, err)
	}

	stores.mu.Lock()
	stores.discardErr = nil
	stores.mu.Unlock()
	restartMigrationMetaRunner(t, h, store)
	if _, found, err := store.Record(ctx, id); found || err != nil {
		t.Fatalf("cleanup retry left a record: found=%t err=%v", found, err)
	}
	if _, err := h.runner.Get(id); !errors.Is(err, errUnknown) {
		t.Fatalf("Get after cleanup = %v", err)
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
	for _, id := range []string{"projectiononly", "privateclone"} {
		rec := Record{ReplyID: id, Backend: backend, Lead: true, Root: t.TempDir(), WSKey: id + "-key", CloneIncomplete: true}
		if id == "privateclone" {
			raw, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{ReplyID: id, Backend: backend, JSON: raw}); err != nil {
				t.Fatal(err)
			}
			rec.CloneIncomplete = false
		}
		raw, err := json.Marshal(durableHistoryProjection(rec))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutRecord(ctx, id, "", raw); err != nil {
			t.Fatal(err)
		}
	}
	restartMigrationMetaRunner(t, h, store)
	for _, id := range []string{"projectiononly", "privateclone"} {
		if _, found, err := store.DurableAgentRecord(ctx, id); found || err != nil {
			t.Fatalf("%s private row: found=%t err=%v", id, found, err)
		}
		if _, found, err := store.Record(ctx, id); found || err != nil {
			t.Fatalf("%s common row: found=%t err=%v", id, found, err)
		}
		if _, err := h.runner.Get(id); !errors.Is(err, errUnknown) {
			t.Fatalf("%s admitted at startup: %v", id, err)
		}
	}
}

func TestMigrationCloneCompletionWriteFailure(t *testing.T) {
	t.Parallel()
	h, stores, store := startMigrationMetaHarness(t)
	src := h.lead(BackendClaude, LeadOptions{}).ID
	fail := errors.New("cannot commit clone")
	var dst string
	stores.onCopyAttachments = func(_, id string) error {
		dst = id
		c := h.runner.resident(id)
		if c == nil || !h.record(id).CloneIncomplete {
			return errors.New("destination missing durable incomplete marker")
		}
		c.do(func() {
			c.onPersistRecord = func(next Record) error {
				if !next.CloneIncomplete {
					return fail
				}
				return nil
			}
		})
		return nil
	}
	_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		Mode: wsdashboard.MigrationClone, SourceReplyID: src, TargetRoot: t.TempDir(),
	})
	if !errors.Is(err, fail) || !h.runner.residentConv(src) || h.runner.residentConv(dst) {
		t.Fatalf("completion failure did not roll back the destination: %v", err)
	}
	if _, found, err := store.Record(context.Background(), dst); found || err != nil {
		t.Fatalf("rollback left a record: found=%t err=%v", found, err)
	}
}
