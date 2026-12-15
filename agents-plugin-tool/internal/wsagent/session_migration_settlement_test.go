package wsagent

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Exercise both public entry points. The mailbox fence and the actor hold
// have different owners and neither alone excludes another Move.
func assertMoveRecipientHeld(t *testing.T, h *leadHarness, stores *fakeMigrationStores, op, dst string) {
	t.Helper()
	ctx := context.Background()
	c := h.runner.resident(dst)
	if c == nil || !c.migrationHold.Load() || !stores.moveFenced(op, dst) {
		t.Fatalf("recipient %s missing conversation or mailbox hold for %s", dst, op)
	}
	assertRedirect(t, h.runner, dst, "")
	// Force the automatic claim path on the actor. The harness's LeadMail
	// has no knowledge of the mailbox fence, so this exercises the actor hold.
	rec := c.record()
	probe := []string{"held watcher probe"}
	if err := h.mail.Return(rec.Root, rec.WSKey, probe); err != nil {
		t.Fatal(err)
	}
	if !c.do(c.claimMailNoKick) || !slices.Equal(h.mail.waiting(rec.WSKey), probe) {
		t.Fatal("recipient watcher drained mail during settlement")
	}
	if _, err := h.mail.Drain(rec.Root, rec.WSKey, nil); err != nil {
		t.Fatal(err)
	}
	ready, err := h.runner.SessionMigrationReadiness(ctx, dst)
	if err != nil || !ready.Eligible || ready.MoveReady || !slices.Contains(blockerKinds(ready.MoveBlockers), wsdashboard.BlockTransition) {
		t.Fatalf("onward Move preview = %+v, err=%v", ready, err)
	}
	calls := stores.recordedCalls()
	_, err = h.runner.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{
		SourceReplyID: dst, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
	})
	refusal := assertMigrationRefusal(t, "onward Move", err)
	if !slices.Equal(blockerKinds(refusal.Blockers), []string{wsdashboard.BlockTransition}) ||
		!slices.Equal(calls, stores.recordedCalls()) || !c.migrationHold.Load() || h.runner.RetiredByMove(dst) {
		t.Fatalf("onward Move disturbed held recipient: %+v, calls=%v", refusal, stores.recordedCalls())
	}
}

func assertMoveRecipientReady(t *testing.T, h *leadHarness, stores *fakeMigrationStores, op, dst string) {
	t.Helper()
	ready, err := h.runner.SessionMigrationReadiness(context.Background(), dst)
	c := h.runner.resident(dst)
	if err != nil || !ready.MoveReady || c == nil || c.migrationHold.Load() || stores.moveFenced(op, dst) {
		t.Fatalf("recipient %s still held after settlement: %+v, err=%v", dst, ready, err)
	}
}

// Simulate v0.55.8 startup. It knows neither the redirect nor the
// in-memory fences. It kicks an open source's Record.Mail and separately
// consumes the destination's public queue, leaving private batches alone.
func legacyMigrationDeliveries(t *testing.T, h *leadHarness, stores *fakeMigrationStores, store *wsmeta.Store, src, dst string) (kick, watch []string) {
	t.Helper()
	h.runner.Close()
	if rec := h.record(src); rec.ClosedAt == "" && len(rec.Mail) != 0 {
		kick = rec.Mail
		mutateMetaRecord(t, store, src, func(rec *Record) { rec.Mail = nil })
	}
	if rec := h.record(dst); rec.ClosedAt != "" {
		t.Fatal("downgrade fixture requires an open recipient")
	}
	stores.mu.Lock()
	defer stores.mu.Unlock()
	watch = stores.mailQueues[dst]
	delete(stores.mailQueues, dst)
	return kick, watch
}

func assertMigrationDeliveryOnce(t *testing.T, h *leadHarness, stores *fakeMigrationStores, store *wsmeta.Store, src, dst string, want []string, clearFault func()) {
	t.Helper()
	kick, watch := legacyMigrationDeliveries(t, h, stores, store, src, dst)
	// Reopen metadata as well as the runner. Consume the published queue
	// so that a second startup replay cannot hide behind the first batch.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if clearFault != nil {
		clearFault()
	}
	store, _ = openCutoverTestMeta(t, h.dir)
	delivered := slices.Concat(kick, watch)
	for boot := range 2 {
		restartMigrationMetaRunner(t, h, store)
		assertMigrationSettled(t, store, stores)
		assertMoveRecipientReady(t, h, stores, migrationOperationID(src, dst), dst)
		if rec := h.record(src); rec.ClosedAt == "" || !rec.RetiredNonRecoverable || rec.RedirectTo != dst ||
			len(rec.Mail) != 0 || h.runner.residentConv(src) || len(stores.queueOf(src)) != 0 {
			t.Fatal("retired source retained deliverable mail")
		}
		stores.mu.Lock()
		batch := stores.mailQueues[dst]
		delete(stores.mailQueues, dst)
		stores.mu.Unlock()
		delivered = append(delivered, batch...)
		if len(kick) != 0 || len(watch) != 0 || !slices.Equal(delivered, want) {
			t.Fatalf("boot %d: old source=%q old watcher=%q new batch=%q cumulative=%q, want %q", boot, kick, watch, batch, delivered, want)
		}
	}
}

func seedMoveClaims(t *testing.T, h *leadHarness, src string, claimed []string) {
	t.Helper()
	c := h.runner.resident(src)
	var err error
	if !c.do(func() {
		err = c.update(func(rec *Record) { rec.Mail = slices.Clone(claimed) })
	}) || err != nil {
		t.Fatalf("seed claims: %v", err)
	}
}

// wsmeta owns the database exclusively. Install or remove the fault
// between opens so the runner always exercises its ordinary write path.
func migrationFaultSQL(t *testing.T, dir, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, wsmeta.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteSessionMigrationCloseWriteFailure(t *testing.T) {
	t.Parallel()
	h, stores, store := startMigrationMetaHarness(t)
	h.runner.Close()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// closeIf bypasses the actor's onPersistRecord hook. Fail only its
	// actual closed_at delta, leaving the retirement write intact.
	migrationFaultSQL(t, h.dir, `CREATE TRIGGER reject_move_close BEFORE INSERT ON agent_record_deltas
        WHEN json_extract(CAST(NEW.patch_json AS TEXT), '$.closed_at') IS NOT NULL
        BEGIN SELECT RAISE(ABORT, 'injected close failure'); END`)
	store, _ = openCutoverTestMeta(t, h.dir)
	restartMigrationMetaRunner(t, h, store)
	src := h.lead(BackendClaude, LeadOptions{}).ID
	claimed := []string{"same", "same", "last"}
	seedMoveClaims(t, h, src, claimed)
	ctx := context.Background()
	res, err := h.runner.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{
		Mode: wsdashboard.MigrationMove, SourceReplyID: src, TargetRoot: t.TempDir(),
	})
	if err != nil || !res.SourceRetired || !strings.Contains(h.log.String(), "injected close failure") {
		t.Fatalf("ordinary close did not log failure: %+v err=%v log=%s", res, err, h.log.String())
	}
	dst := res.ReplyID
	op := migrationOperationID(src, dst)
	if rec := h.record(src); rec.ClosedAt != "" || !rec.RetiredNonRecoverable || rec.RedirectTo != dst || len(rec.Mail) != 0 {
		t.Fatalf("expected open retired source with claims released, got %+v", rec)
	}
	if rows, err := store.SessionMigrationRetries(ctx); err != nil || len(rows) != 1 || rows[0].OpID != op || !slices.Equal(rows[0].ClaimedMail, claimed) {
		t.Fatalf("failed close lost retry=%+v err=%v", rows, err)
	}
	if ids, err := stores.MailReceiptIDs(ctx); err != nil || !slices.Equal(ids, []string{op}) {
		t.Fatalf("failed close lost receipt=%v err=%v", ids, err)
	}
	assertMoveRecipientHeld(t, h, stores, op, dst)
	assertMigrationDeliveryOnce(t, h, stores, store, src, dst, claimed, func() {
		migrationFaultSQL(t, h.dir, "DROP TRIGGER reject_move_close")
	})
}

func seedMigrationRetry(t *testing.T, store *wsmeta.Store, src, dst, text string, at int64) wsmeta.SessionMigrationRetry {
	t.Helper()
	retry := wsmeta.SessionMigrationRetry{
		OpID: migrationOperationID(src, dst), SourceReplyID: src, TargetReplyID: dst,
		ClaimedMail: []string{text}, CreatedAt: at,
	}
	if err := store.BeginSessionMigration(context.Background(), retry); err != nil {
		t.Fatal(err)
	}
	return retry
}

func TestSessionMigrationStartupQuarantinesChain(t *testing.T) {
	for _, shape := range []string{"chain", "purged middle", "cycle"} {
		t.Run(shape, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			h, stores, store := startMigrationMetaHarness(t)
			a := h.lead(BackendClaude, LeadOptions{}).ID
			b := h.lead(BackendClaude, LeadOptions{}).ID
			c := a
			if shape != "cycle" {
				c = h.lead(BackendClaude, LeadOptions{}).ID
			}
			other := h.lead(BackendClaude, LeadOptions{}).ID
			h.runner.Close()
			// Sort the downstream retry first. Settling as we enumerate
			// would erase evidence before discovering the upstream Move.
			ab := seedMigrationRetry(t, store, a, b, "from A", 2)
			bc := seedMigrationRetry(t, store, b, c, "from B", 1)
			if shape == "purged middle" {
				if err := store.DeleteSession(ctx, b); err != nil {
					t.Fatal(err)
				}
			}
			stores.mailReceipts = map[string]fakeMailReceipt{
				ab.OpID: {src: a, dst: b, position: 1, batch: []string{"from A"}},
				bc.OpID: {src: b, dst: c, position: 1, batch: []string{"from B"}},
			}
			stores.mailQueues = map[string][]string{a: {"late A"}, b: {"late B"}}
			for range 2 {
				restartMigrationMetaRunner(t, h, store)
				if !h.runner.residentConv(other) {
					t.Fatal("unrelated lead was quarantined")
				}
				for _, id := range []string{a, b, c} {
					if h.runner.residentConv(id) || !h.runner.migrationRecoveryPending(id) {
						t.Fatalf("unsafe chain member %s escaped quarantine", id)
					}
				}
				if !stores.moveFenced(ab.OpID, b) || !stores.moveFenced(ab.OpID, c) || !stores.moveFenced(bc.OpID, c) {
					t.Fatal("original operations did not fence every affected recipient")
				}
				if rows, err := store.SessionMigrationRetries(ctx); err != nil || !reflect.DeepEqual(rows, []wsmeta.SessionMigrationRetry{bc, ab}) {
					t.Fatalf("quarantine changed retries=%+v err=%v", rows, err)
				}
				if len(stores.recordedCalls()) != 0 || len(stores.mailReceipts) != 2 {
					t.Fatalf("ambiguous transfer attempted: %v receipts=%+v", stores.recordedCalls(), stores.mailReceipts)
				}
				for _, retry := range []wsmeta.SessionMigrationRetry{ab, bc} {
					receipt := stores.mailReceipts[retry.OpID]
					if receipt.src != retry.SourceReplyID || receipt.dst != retry.TargetReplyID || receipt.position != 1 || receipt.reversed || !slices.Equal(receipt.batch, retry.ClaimedMail) {
						t.Fatalf("receipt identity or payload changed for %s: %+v", retry.OpID, receipt)
					}
					if tomb, ok, err := store.SessionRedirect(ctx, retry.SourceReplyID); err != nil || !ok || tomb.TargetReplyID != retry.TargetReplyID {
						t.Fatalf("quarantine changed redirect %+v err=%v", tomb, err)
					}
				}
				if !slices.Equal(stores.queueOf(a), []string{"late A"}) || !slices.Equal(stores.queueOf(b), []string{"late B"}) || c != a && len(stores.queueOf(c)) != 0 {
					t.Fatal("mail crossed a quarantined hop")
				}
			}
		})
	}
}

func TestSessionMigrationStartupMultipleIncoming(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, stores, store := startMigrationMetaHarness(t)
	dst := h.lead(BackendClaude, LeadOptions{}).ID
	h.runner.Close()
	first := seedMigrationRetry(t, store, "source1", dst, "first", 1)
	second := seedMigrationRetry(t, store, "source2", dst, "second", 2)
	stores.onTransferMail = func(src, to string, _ []string) error {
		if to != dst || !stores.moveFenced(first.OpID, dst) || !stores.moveFenced(second.OpID, dst) || h.runner.residentConv(dst) {
			t.Errorf("recipient admitted or missing a fence before transfer %s -> %s", src, to)
		}
		if src == first.SourceReplyID {
			return errors.New("first transfer failed")
		}
		return nil
	}
	restartMigrationMetaRunner(t, h, store)
	if rows, err := store.SessionMigrationRetries(ctx); err != nil || !reflect.DeepEqual(rows, []wsmeta.SessionMigrationRetry{first}) {
		t.Fatalf("expected only the failed retry, got %+v err=%v", rows, err)
	}
	if stores.moveFenced(second.OpID, dst) || !slices.Equal(stores.queueOf(dst), second.ClaimedMail) {
		t.Fatal("second operation did not settle independently")
	}
	assertMoveRecipientHeld(t, h, stores, first.OpID, dst)
	stores.onTransferMail = nil
	for range 2 {
		restartMigrationMetaRunner(t, h, store)
		assertMigrationSettled(t, store, stores)
		assertMoveRecipientReady(t, h, stores, first.OpID, dst)
		if !slices.Equal(stores.queueOf(dst), []string{"first", "second"}) {
			t.Fatalf("unexpected delivery: %q", stores.queueOf(dst))
		}
	}
}

func TestSessionMigrationStartupOrphanPublication(t *testing.T) {
	for _, direction := range []string{"forward", "reversed"} {
		t.Run(direction, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			h, stores, store := startMigrationMetaHarness(t)
			src := h.lead(BackendClaude, LeadOptions{}).ID
			dst := h.lead(BackendClaude, LeadOptions{}).ID
			h.runner.Close()
			retry := seedMigrationRetry(t, store, src, dst, "claimed", 1)
			op := retry.OpID
			stores.mailQueues = map[string][]string{src: {"queued"}}
			if err := stores.TransferMail(ctx, op, src, dst, retry.ClaimedMail); err != nil {
				t.Fatal(err)
			}
			if direction == "reversed" {
				if err := stores.TransferMail(ctx, "", dst, src, nil); err != nil {
					t.Fatal(err)
				}
				if err := store.DeleteSessionRedirect(ctx, src); err != nil {
					t.Fatal(err)
				}
			} else {
				mutateMetaRecord(t, store, src, func(rec *Record) {
					rec.RetiredNonRecoverable, rec.RedirectTo = true, dst
					stampClosed(rec, h.opts.Now())
				})
				if err := store.CompleteSessionMigration(ctx, op); err != nil {
					t.Fatal(err)
				}
			}
			stores.mailQueues[src] = append(stores.mailQueues[src], "late")
			stores.mailQueues[dst] = []string{"newer"}
			calls := stores.recordedCalls()
			failed := false
			stores.onClearMailReceipt = func(id string) error {
				failed = id == op
				return errors.New("orphan publication failed")
			}
			restartMigrationMetaRunner(t, h, store)
			if !failed || !stores.moveFenced(op, dst) || !slices.Equal(stores.queueOf(dst), []string{"newer"}) {
				t.Fatal("failed publication did not preserve the fence and destination queue")
			}
			if ids, err := stores.MailReceiptIDs(ctx); err != nil || !slices.Equal(ids, []string{op}) {
				t.Fatalf("orphan receipt lost: %v err=%v", ids, err)
			}
			if direction == "forward" {
				assertMoveRecipientHeld(t, h, stores, op, dst)
			} else if !h.runner.migrationRecoveryPending(src) || h.runner.residentConv(src) {
				t.Fatal("reversed source admitted before publication")
			}
			stores.onClearMailReceipt = nil
			for range 2 {
				restartMigrationMetaRunner(t, h, store)
				assertMigrationSettled(t, store, stores)
				assertMoveRecipientReady(t, h, stores, op, dst)
				var wantSrc []string
				wantDst := []string{"claimed", "queued", "late", "newer"}
				if direction == "reversed" {
					wantSrc, wantDst = wantDst[:3], wantDst[3:]
				}
				if !slices.Equal(stores.recordedCalls(), calls) || !slices.Equal(stores.queueOf(src), wantSrc) || !slices.Equal(stores.queueOf(dst), wantDst) {
					t.Fatalf("incorrect orphan delivery src=%q dst=%q calls=%v", stores.queueOf(src), stores.queueOf(dst), stores.recordedCalls())
				}
			}
		})
	}
}

func TestSessionMigrationStartupReceiptMismatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, stores, store := startMigrationMetaHarness(t)
	dst := h.lead(BackendClaude, LeadOptions{}).ID
	h.runner.Close()
	retry := seedMigrationRetry(t, store, "source1", dst, "claimed", 1)
	wrong := fakeMailReceipt{src: "other", dst: dst, position: 1, batch: []string{"unrelated"}}
	stores.mailReceipts = map[string]fakeMailReceipt{retry.OpID: wrong}
	restartMigrationMetaRunner(t, h, store)
	if len(stores.recordedCalls()) != 0 || !reflect.DeepEqual(stores.mailReceipts[retry.OpID], wrong) {
		t.Fatal("mismatched receipt was transferred or cleared")
	}
	if rows, err := store.SessionMigrationRetries(ctx); err != nil || !reflect.DeepEqual(rows, []wsmeta.SessionMigrationRetry{retry}) {
		t.Fatalf("lost retry on receipt mismatch: %+v err=%v", rows, err)
	}
	assertMoveRecipientHeld(t, h, stores, retry.OpID, dst)
}

// A crash immediately after the R2 redirect has a retry but no receipt.
// The old startup kick sees an open source. Only the retry owns the claims.
func TestSessionMigrationStartupBeforeFirstSweep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, stores, store := startMigrationMetaHarness(t)
	src := h.lead(BackendClaude, LeadOptions{}).ID
	dst := h.lead(BackendClaude, LeadOptions{}).ID
	h.runner.Close()
	claimed := []string{"same", "same"}
	mutateMetaRecord(t, store, src, func(rec *Record) { rec.Mail = claimed })
	op := migrationOperationID(src, dst)
	stores.mailQueues = map[string][]string{src: {"queued"}}
	if err := stores.ReserveMoveMail(ctx, op, src, dst, len(claimed)); err != nil {
		t.Fatal(err)
	}
	if err := store.BeginSessionMigrationWithClaims(ctx, wsmeta.SessionMigrationRetry{
		OpID: op, SourceReplyID: src, TargetReplyID: dst, ClaimedMail: claimed, CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if rec := h.record(src); rec.ClosedAt != "" || len(rec.Mail) != 0 {
		t.Fatalf("unexpected claim owner at redirect: %+v", rec)
	}
	if ids, err := stores.MailReceiptIDs(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("unexpected receipt before transfer: %v err=%v", ids, err)
	}
	assertMigrationDeliveryOnce(t, h, stores, store, src, dst, []string{"same", "same", "queued"}, nil)
}
