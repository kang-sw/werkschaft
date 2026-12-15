package wsagent

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func assertMigrationSettled(t *testing.T, store *wsmeta.Store, stores *fakeMigrationStores) {
	t.Helper()
	ctx := context.Background()
	if rows, err := store.SessionMigrationRetries(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("pending migrations=%+v err=%v", rows, err)
	}
	if ids, err := stores.MailReceiptIDs(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("outstanding receipts=%v err=%v", ids, err)
	}
}

func TestSessionMigrationRetryCrashAndRestart(t *testing.T) {
	for _, tc := range []struct {
		name                                               string
		legacy, committed, public, reverse, purge, archive bool
	}{
		{name: "legacy interrupted transfer", legacy: true},
		{name: "before mailbox commit"},
		{name: "after mailbox commit", committed: true},
		{name: "R1 public prefix", committed: true, public: true},
		{name: "after reverse before rollback", committed: true, reverse: true},
		{name: "closed then purged", purge: true},
		{name: "committed then purged", committed: true, purge: true},
		{name: "archived with stale claims", committed: true, archive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			h, stores, store := startMigrationMetaHarness(t)
			src := h.lead(BackendClaude, LeadOptions{}).ID
			dst := h.lead(BackendClaude, LeadOptions{}).ID
			h.runner.Close()
			claimed := []string{"same", "same"}
			op := migrationOperationID(src, dst)
			mutateMetaRecord(t, store, src, func(rec *Record) { rec.Mail = claimed })
			mutateMetaRecord(t, store, dst, func(rec *Record) {
				rec.MigrationNotice = &MigrationNotice{Mode: string(wsdashboard.MigrationMove), SourceReplyID: src}
			})
			if tc.legacy {
				putMoveTombstone(t, store, src, dst)
			} else if err := store.BeginSessionMigration(ctx, wsmeta.SessionMigrationRetry{
				OpID: op, SourceReplyID: src, TargetReplyID: dst, ClaimedMail: claimed, CreatedAt: 1,
			}); err != nil {
				t.Fatal(err)
			}
			stores.mu.Lock()
			stores.mailQueues = map[string][]string{src: {"same"}}
			stores.mu.Unlock()
			if tc.committed {
				if err := stores.TransferMail(ctx, op, src, dst, claimed); err != nil {
					t.Fatal(err)
				}
			}
			if tc.public {
				// R1 stored a cursor over the public destination queue.
				// Preserve that fixture alongside the new private batch.
				stores.mu.Lock()
				receipt := stores.mailReceipts[op]
				stores.mailQueues[dst], receipt.batch = receipt.batch, nil
				stores.mailReceipts[op] = receipt
				stores.mu.Unlock()
			}
			if tc.reverse {
				if err := stores.TransferMail(ctx, "", dst, src, nil); err != nil {
					t.Fatal(err)
				}
			}
			stores.mu.Lock()
			stores.mailQueues[src] = append(stores.mailQueues[src], "late")
			stores.transferMailErr = errors.New("startup mailbox unavailable")
			stores.mu.Unlock()
			restartMigrationMetaRunner(t, h, store)
			assertMoveRecipientHeld(t, h, stores, op, dst)
			h.runner.Close()
			before := h.record(src)
			wantMail := claimed
			if tc.legacy {
				// A tombstone without a retry is upgraded atomically.
				// Only the new retry owns these claims, even on failure.
				wantMail = nil
			}
			if before.ClosedAt == "" || !before.RetiredNonRecoverable || before.RedirectTo != dst ||
				!slices.Equal(before.Mail, wantMail) || h.runner.residentConv(src) {
				t.Fatalf("failed recovery left source closed=%q retired=%t redirect=%q mail=%v", before.ClosedAt, before.RetiredNonRecoverable, before.RedirectTo, before.Mail)
			}
			if rows, err := store.SessionMigrationRetries(ctx); err != nil || len(rows) != 1 ||
				rows[0].OpID != op || !slices.Equal(rows[0].ClaimedMail, claimed) {
				t.Fatalf("lost retry rows=%+v err=%v", rows, err)
			}
			var wantIDs []string
			if tc.committed {
				wantIDs = []string{op}
			}
			if ids, err := stores.MailReceiptIDs(ctx); err != nil || !slices.Equal(ids, wantIDs) {
				t.Fatalf("receipt after failed startup = %v, committed=%v err=%v", ids, tc.committed, err)
			}
			if tc.purge {
				if err := store.DeleteSession(ctx, src); err != nil {
					t.Fatal(err)
				}
				// Remove even the notice. Only the retry now identifies
				// the incoming obligation on this surviving recipient.
				mutateMetaRecord(t, store, dst, func(rec *Record) { rec.MigrationNotice = nil })
				restartMigrationMetaRunner(t, h, store)
				assertMoveRecipientHeld(t, h, stores, op, dst)
				h.runner.Close()
			}
			if tc.archive {
				if err := store.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{
					ReplyID: src, Location: wsmeta.ArchiveArchived, BucketDate: "20261212", ArchiveActivity: 123,
				}}, nil); err != nil {
					t.Fatal(err)
				}
			}
			stores.mu.Lock()
			stores.mailQueues[dst] = append(stores.mailQueues[dst], "newer")
			stores.transferMailErr = nil
			stores.onClearMailReceipt = func(id string) error {
				if !stores.moveFenced(op, dst) || !h.runner.provisionalMigrationDestination(dst) {
					t.Error("recipient released before receipt publication")
				}
				if rows, err := store.SessionMigrationRetries(ctx); err != nil || len(rows) != 0 || id != op {
					t.Errorf("receipt removed before retry %s settled: rows=%+v err=%v", id, rows, err)
				}
				rec, err := h.runner.storedMigrationRecord(src)
				if err != nil || (rec == nil) != tc.purge || rec != nil && (len(rec.Mail) != 0 || rec.ClosedAt != before.ClosedAt) {
					t.Errorf("receipt cleared before durable source settlement, purged=%t err=%v", tc.purge, err)
				}
				return nil
			}
			stores.mu.Unlock()
			for range 2 {
				restartMigrationMetaRunner(t, h, store)
				if h.runner.residentConv(src) || !h.runner.RetiredByMove(src) || !h.runner.residentConv(dst) {
					t.Fatal("healthy restart did not preserve sole destination admission")
				}
				assertMoveRecipientReady(t, h, stores, op, dst)
				if got := stores.queueOf(dst); !slices.Equal(got, []string{"same", "same", "same", "late", "newer"}) || len(stores.queueOf(src)) != 0 {
					t.Fatalf("delivery after restart = %q", got)
				}
				assertMigrationSettled(t, store, stores)
			}
		})
	}
}

// A committed mailbox transfer must keep its receipt if either a source
// write or the subsequent retry deletion fails. Replay on the next boot
// must not reinsert claimed messages.
func TestSessionMigrationRetrySettlementWriteFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failAt int32
	}{
		{"record", 1}, {"retry", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, stores, store := startMigrationMetaHarness(t)
			src := h.lead(BackendClaude, LeadOptions{}).ID
			dst := h.lead(BackendClaude, LeadOptions{}).ID
			h.runner.Close()
			ctx := context.Background()
			op := migrationOperationID(src, dst)
			claimed := []string{"once", "same", "same"}
			mutateMetaRecord(t, store, src, func(rec *Record) { rec.Mail = claimed })
			if err := store.BeginSessionMigration(ctx, wsmeta.SessionMigrationRetry{
				OpID: op, SourceReplyID: src, TargetReplyID: dst, ClaimedMail: claimed,
			}); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}

			var armed atomic.Bool
			var commits atomic.Int32
			store, err := wsmeta.Open(h.dir, wsmeta.Options{Fault: func(stage string) error {
				if stage == "before-commit" && armed.Load() && commits.Add(1) == tc.failAt {
					return errors.New("injected settlement failure")
				}
				return nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := store.Close(); err != nil {
					t.Error(err)
				}
			})
			stores.mu.Lock()
			stores.onTransferMail = func(string, string, []string) error {
				rec, err := h.runner.storedMigrationRecord(src)
				if err != nil || rec == nil || rec.ClosedAt == "" || !slices.Equal(rec.Mail, claimed) {
					t.Errorf("R1 claim owner not closed before transfer: %+v err=%v", rec, err)
				}
				armed.Store(true)
				return nil
			}
			stores.mu.Unlock()
			restartMigrationMetaRunner(t, h, store)
			stores.mu.Lock()
			stores.onTransferMail = nil
			stores.mu.Unlock()
			if rows, err := store.SessionMigrationRetries(ctx); err != nil || len(rows) != 1 || rows[0].OpID != op || !slices.Equal(rows[0].ClaimedMail, claimed) {
				t.Fatalf("pending after failed %s write=%+v err=%v", tc.name, rows, err)
			}
			if ids, err := stores.MailReceiptIDs(ctx); err != nil || !slices.Equal(ids, []string{op}) {
				t.Fatalf("unprotected transfer after failed %s write: %v err=%v", tc.name, ids, err)
			}
			wantStored := claimed
			if tc.failAt == 2 {
				wantStored = nil
			}
			if rec := h.record(src); rec.ClosedAt == "" || !slices.Equal(rec.Mail, wantStored) {
				t.Fatalf("unexpected stored claims after failed %s write: %q", tc.name, rec.Mail)
			}
			assertMoveRecipientHeld(t, h, stores, op, dst)
			assertMigrationDeliveryOnce(t, h, stores, store, src, dst, claimed, nil)
		})
	}
}

func TestSessionMigrationRetryEmptySnapshotAndReceiptCleanup(t *testing.T) {
	h, stores, store := startMigrationMetaHarness(t)
	h.runner.Close()
	ctx := context.Background()
	retry := wsmeta.SessionMigrationRetry{OpID: "src:dst", SourceReplyID: "src", TargetReplyID: "dst", ClaimedMail: []string{"claimed"}}
	if err := store.BeginSessionMigration(ctx, retry); err != nil {
		t.Fatal(err)
	}
	stores.mu.Lock()
	stores.onClearMailReceipt = func(string) error { return errors.New("interrupted receipt cleanup") }
	stores.mu.Unlock()
	restartMigrationMetaRunner(t, h, store)
	if rows, err := store.SessionMigrationRetries(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("retry after delivery=%v err=%v", rows, err)
	}
	if ids, err := stores.MailReceiptIDs(ctx); err != nil || !slices.Equal(ids, []string{retry.OpID}) {
		t.Fatalf("expected orphan receipt, got %v err=%v", ids, err)
	}
	stores.mu.Lock()
	stores.onClearMailReceipt = nil
	stores.mu.Unlock()
	restartMigrationMetaRunner(t, h, store)
	assertMigrationSettled(t, store, stores)
	if got := stores.queueOf("dst"); !slices.Equal(got, retry.ClaimedMail) {
		t.Fatalf("empty snapshot recovery = %q", got)
	}
}

func TestSessionMigrationRetryLiveMoveBoundaries(t *testing.T) {
	for _, step := range []string{"cancellation", "sweep", "reverse", "rollback record"} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			h, stores, store := startMigrationMetaHarness(t)
			src := h.lead(BackendClaude, LeadOptions{}).ID
			c := h.runner.resident(src)
			var seedErr error
			c.do(func() {
				seedErr = c.update(func(rec *Record) { rec.Mail = []string{"claimed"} })
				if step == "reverse" || step == "rollback record" {
					c.onPersistRecord = func(rec Record) error {
						if rec.RetiredNonRecoverable || step == "rollback record" {
							return errors.New("record write unavailable")
						}
						return nil
					}
				}
			})
			if seedErr != nil {
				t.Fatal(seedErr)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var dst string
			stores.mu.Lock()
			stores.mailQueues = map[string][]string{src: {"queued"}}
			stores.onTransferMail = func(from, to string, _ []string) error {
				rows, err := store.SessionMigrationRetries(context.Background())
				if err != nil || len(rows) != 1 || !slices.Equal(rows[0].ClaimedMail, []string{"claimed"}) {
					t.Errorf("transfer without pending claims=%v err=%v", rows, err)
				}
				if dst == "" {
					dst = to
					if step == "cancellation" {
						cancel()
						return ctx.Err()
					}
					return nil
				}
				if ids, err := stores.MailReceiptIDs(context.Background()); err != nil || !slices.Equal(ids, []string{migrationOperationID(src, dst)}) {
					t.Errorf("missing receipt on second sweep or reversal: %v err=%v", ids, err)
				}
				if step == "sweep" && from == src {
					stores.mu.Lock()
					stores.mailQueues[src] = []string{"late"}
					stores.mu.Unlock()
					return errors.New("sweep unavailable")
				}
				if step == "reverse" && from == dst {
					return errors.New("reverse unavailable")
				}
				return nil
			}
			stores.mu.Unlock()
			_, err := h.runner.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{
				Mode: wsdashboard.MigrationMove, SourceReplyID: src, TargetRoot: t.TempDir(),
			})
			if dst == "" {
				t.Fatalf("never reached transfer: %v", err)
			}
			if step == "cancellation" {
				if !errors.Is(err, context.Canceled) || h.runner.RetiredByMove(src) || h.runner.residentConv(dst) ||
					!slices.Equal(stores.queueOf(src), []string{"queued"}) {
					t.Fatalf("failed cancellation rollback: %v", err)
				}
				assertMigrationSettled(t, store, stores)
				return
			}
			want := []string{"claimed", "queued"}
			if step == "sweep" {
				if err != nil {
					t.Fatal(err)
				}
				op := migrationOperationID(src, dst)
				assertMoveRecipientHeld(t, h, stores, op, dst)
				if ids, err := stores.MailReceiptIDs(ctx); err != nil || !slices.Equal(ids, []string{op}) {
					t.Fatalf("failed sweep lost receipt=%v err=%v", ids, err)
				}
				if rows, err := store.SessionMigrationRetries(ctx); err != nil || len(rows) != 1 || rows[0].OpID != op || !slices.Equal(rows[0].ClaimedMail, []string{"claimed"}) {
					t.Fatalf("failed sweep lost retry=%+v err=%v", rows, err)
				}
				stores.mu.Lock()
				stores.mailQueues[dst] = append(stores.mailQueues[dst], "newer")
				stores.mu.Unlock()
				want = append(want, "late", "newer")
			} else if err == nil || !h.runner.migrationRecoveryPending(src) || !h.runner.migrationRecoveryPending(dst) ||
				!h.runner.residentConv(dst) || !c.migrationHold.Load() {
				t.Fatalf("failed rollback did not preserve both sessions: %v", err)
			}
			stores.mu.Lock()
			stores.onTransferMail = nil
			stores.mu.Unlock()
			restartMigrationMetaRunner(t, h, store)
			if got := stores.queueOf(dst); !slices.Equal(got, want) || h.runner.residentConv(src) || !h.runner.residentConv(dst) {
				t.Fatalf("restart delivered %q, want %q at surviving destination", got, want)
			}
			assertMigrationSettled(t, store, stores)
		})
	}
}
