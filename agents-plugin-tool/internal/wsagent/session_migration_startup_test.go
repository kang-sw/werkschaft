package wsagent

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// A non-integer timestamp causes a real Scan error for the batch and
// for one key only. The other lead should still be admitted.
func TestSessionMigrationStartupRedirectBatchError(t *testing.T) {
	t.Parallel()
	h, stores, store := startMigrationMetaHarness(t)
	src := h.lead(BackendClaude, LeadOptions{}).ID
	dst := h.lead(BackendClaude, LeadOptions{}).ID
	other := h.lead(BackendClaude, LeadOptions{}).ID
	h.runner.Close()
	mutateMetaRecord(t, store, src, func(rec *Record) { rec.Mail = []string{"claim"} })
	mutateMetaRecord(t, store, dst, func(rec *Record) {
		rec.MigrationNotice = &MigrationNotice{Mode: string(wsdashboard.MigrationMove), SourceReplyID: src}
	})
	putMoveTombstone(t, store, src, dst)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(h.dir, wsmeta.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE session_redirects SET retired_at = 'broken' WHERE source_reply_id = ?`, src); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, _ = openCutoverTestMeta(t, h.dir)
	if _, err := store.SessionRedirectsFor(context.Background(), []string{src, dst, other}); err == nil {
		t.Fatal("fixture did not cause a redirect batch failure")
	}
	restartMigrationMetaRunner(t, h, store)
	if h.runner.residentConv(src) || h.runner.residentConv(dst) || !h.runner.residentConv(other) {
		t.Fatal("startup failed to isolate the unresolved Move")
	}
	if rec := h.record(dst); rec.ClosedAt != "" || rec.MigrationNotice == nil {
		t.Fatal("unresolved redirect destructively closed the destination")
	}
	if rec := h.record(src); rec.ClosedAt != "" || !slices.Equal(rec.Mail, []string{"claim"}) {
		t.Fatal("unresolved redirect modified the source")
	}
	h.runner.Close()
	putMoveTombstone(t, store, src, dst)
	restartMigrationMetaRunner(t, h, store)
	if h.runner.residentConv(src) || !h.runner.residentConv(dst) || !h.runner.RetiredByMove(src) ||
		!slices.Equal(stores.queueOf(dst), []string{"claim"}) {
		t.Fatal("healthy startup failed to settle the Move")
	}
	assertMigrationSettled(t, store, stores)
}

// startMigrationMetaHarness starts a wsmeta-backed runner with fake migration
// stores.
func startMigrationMetaHarness(t *testing.T) (*leadHarness, *fakeMigrationStores, *wsmeta.Store) {
	t.Helper()
	return startMigrationMetaWithServing(t, nil)
}

// Keep serving pending when testing source ownership after refusal.
// Releasing a Move hold normally kicks a turn that consumes Record.Mail.
func startMigrationMetaWithServing(t *testing.T, serving <-chan struct{}) (*leadHarness, *fakeMigrationStores, *wsmeta.Store) {
	t.Helper()
	stores := &fakeMigrationStores{}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	store, snap := openCutoverTestMeta(t, h.dir)
	r := NewRunner(h.opts)
	r.SetMeta(store, snap)
	if serving == nil {
		r.Start(nil)
	} else {
		r.StartForPublication(nil, serving)
	}
	t.Cleanup(r.Close)
	h.runner = r
	t.Cleanup(h.holders.drain)
	return h, stores, store
}

// restartMigrationMetaRunner stops the runner (open sessions stay open on
// disk, as after a crash) and starts a fresh one over the same wsmeta store.
func restartMigrationMetaRunner(t *testing.T, h *leadHarness, store *wsmeta.Store) {
	t.Helper()
	h.runner.Close()
	h.holders.restart()
	// Receipts and private batches survive a crash. Delivery fences do not.
	if stores, ok := h.opts.SessionMigration.(*fakeMigrationStores); ok {
		stores.mu.Lock()
		clear(stores.moveFences)
		stores.mu.Unlock()
	}
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("wsmeta.Load: %v", err)
	}
	r := NewRunner(h.opts)
	r.SetMeta(store, snap)
	h.runner = r // startup transfer hooks inspect this runner's store
	r.Start(nil)
	t.Cleanup(r.Close)
}

// mutateMetaRecord rewrites id's stored record through fn while no runner
// is running.
func mutateMetaRecord(t *testing.T, store *wsmeta.Store, id string, fn func(*Record)) {
	t.Helper()
	ctx := context.Background()
	ar, found, err := store.Record(ctx, id)
	if err != nil || !found {
		t.Fatalf("store.Record(%s) = found=%v err=%v", id, found, err)
	}
	rec, err := decodeRecord("sqlite", id, ar.JSON)
	if err != nil {
		t.Fatal(err)
	}
	fn(&rec)
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutRecord(ctx, id, ar.SessionGen, raw); err != nil {
		t.Fatalf("store.PutRecord(%s): %v", id, err)
	}
}

func putMoveTombstone(t *testing.T, store *wsmeta.Store, src, dst string) {
	t.Helper()
	if err := store.PutSessionRedirect(context.Background(), wsmeta.SessionRedirect{
		SourceReplyID: src,
		TargetReplyID: dst,
		RetiredAt:     time.Now().UnixMilli(),
		Reason:        wsmeta.SessionRedirectMove,
	}); err != nil {
		t.Fatal(err)
	}
}

// A crash after the Move's durable tombstone (6a) and before the source's
// close (6c) restarts into exactly one live session: the destination. The
// source is closed as retired and its claimed mail and queue move over.
func TestSessionMigrationStartupSettlesInterruptedMoveSource(t *testing.T) {
	t.Parallel()
	h, stores, store := startMigrationMetaHarness(t)
	src := h.lead(BackendClaude, LeadOptions{Label: "Crashed Move Source"})
	dst := h.lead(BackendClaude, LeadOptions{Label: "Crashed Move Destination"})
	h.runner.Close()

	mutateMetaRecord(t, store, src.ID, func(rec *Record) { rec.Mail = []string{"claimed-before-crash"} })
	mutateMetaRecord(t, store, dst.ID, func(rec *Record) {
		rec.MigrationNotice = &MigrationNotice{Mode: string(wsdashboard.MigrationMove), SourceReplyID: src.ID}
	})
	putMoveTombstone(t, store, src.ID, dst.ID)
	stores.mu.Lock()
	stores.mailQueues = map[string][]string{src.ID: {"queued-before-crash"}}
	stores.mu.Unlock()

	restartMigrationMetaRunner(t, h, store)

	if st := h.state(src.ID); st.Status != StatusClosed {
		t.Fatalf("source status after restart = %q, want closed", st.Status)
	}
	if h.runner.residentConv(src.ID) {
		t.Fatal("retired source started as a live conversation")
	}
	if st := h.state(dst.ID); st.Status == StatusClosed {
		t.Fatalf("destination status after restart = %q, want open", st.Status)
	}
	if target, ok := h.runner.MailRedirect(src.ID); !ok || target != dst.ID {
		t.Fatalf("MailRedirect(src) = (%q, %v), want (%q, true)", target, ok, dst.ID)
	}
	if !h.runner.RetiredByMove(src.ID) || h.runner.RetiredByMove(dst.ID) {
		t.Fatal("retirement must mark the source only")
	}
	rec := h.record(src.ID)
	if !rec.RetiredNonRecoverable || rec.RedirectTo != dst.ID || rec.ClosedAt == "" || len(rec.Mail) != 0 {
		t.Fatalf("source record = retired=%v redirect=%q closed=%q mail=%v, want closed retired to %s without mail",
			rec.RetiredNonRecoverable, rec.RedirectTo, rec.ClosedAt, rec.Mail, dst.ID)
	}

	stores.mu.Lock()
	transfers := slices.Clone(stores.transferCalls)
	stores.mu.Unlock()
	if len(transfers) != 1 || transfers[0].src != src.ID || transfers[0].dst != dst.ID ||
		!slices.Equal(transfers[0].claimed, []string{"claimed-before-crash"}) {
		t.Fatalf("TransferMail calls = %+v, want one %s -> %s with the claimed mail", transfers, src.ID, dst.ID)
	}
	got := stores.queueOf(dst.ID)
	slices.Sort(got)
	if want := []string{"claimed-before-crash", "queued-before-crash"}; !slices.Equal(got, want) {
		t.Fatalf("destination queue = %v, want %v", got, want)
	}
	if left := stores.queueOf(src.ID); len(left) != 0 {
		t.Fatalf("source queue after restart = %v, want empty", left)
	}
}

// A tombstone whose destination record never became durable means the Move
// did not happen: the tombstone is forgotten and the source stays open.
func TestSessionMigrationStartupForgetsTombstoneWithMissingTarget(t *testing.T) {
	t.Parallel()
	h, stores, store := startMigrationMetaHarness(t)
	src := h.lead(BackendClaude, LeadOptions{Label: "Orphan Tombstone Source"})
	h.runner.Close()

	putMoveTombstone(t, store, src.ID, "gonedest1")

	restartMigrationMetaRunner(t, h, store)

	if st := h.state(src.ID); st.Status == StatusClosed {
		t.Fatalf("source status after restart = %q, want open", st.Status)
	}
	if _, ok := h.runner.MailRedirect(src.ID); ok || h.runner.RetiredByMove(src.ID) {
		t.Fatal("source kept a redirect to a missing destination")
	}
	if _, found, err := store.SessionRedirect(context.Background(), src.ID); err != nil || found {
		t.Fatalf("store.SessionRedirect(src) = found=%v err=%v, want the tombstone forgotten", found, err)
	}
	if rec := h.record(src.ID); rec.RetiredNonRecoverable || rec.RedirectTo != "" || rec.ClosedAt != "" {
		t.Fatalf("source record = retired=%v redirect=%q closed=%q, want an ordinary open session",
			rec.RetiredNonRecoverable, rec.RedirectTo, rec.ClosedAt)
	}
	stores.mu.Lock()
	transfers := len(stores.transferCalls)
	stores.mu.Unlock()
	if transfers != 0 {
		t.Fatalf("TransferMail calls = %d, want none", transfers)
	}
}

// An open Move destination whose notice is still pending and whose source
// was never retired is a Move that never committed: it is closed, not
// deleted. A Clone destination in the same shape is left alone.
func TestSessionMigrationStartupClosesAbandonedMoveDestination(t *testing.T) {
	t.Parallel()
	h, _, store := startMigrationMetaHarness(t)
	src := h.lead(BackendClaude, LeadOptions{Label: "Never Retired Source"})
	moved := h.lead(BackendClaude, LeadOptions{Label: "Abandoned Move Destination"})
	cloned := h.lead(BackendClaude, LeadOptions{Label: "Clone Destination"})
	h.runner.Close()

	mutateMetaRecord(t, store, moved.ID, func(rec *Record) {
		rec.MigrationNotice = &MigrationNotice{Mode: string(wsdashboard.MigrationMove), SourceReplyID: src.ID}
	})
	mutateMetaRecord(t, store, cloned.ID, func(rec *Record) {
		rec.MigrationNotice = &MigrationNotice{Mode: string(wsdashboard.MigrationClone), SourceReplyID: src.ID}
	})

	restartMigrationMetaRunner(t, h, store)

	if st := h.state(moved.ID); st.Status != StatusClosed {
		t.Fatalf("abandoned move destination status = %q, want closed", st.Status)
	}
	if rec := h.record(moved.ID); rec.ClosedAt == "" || rec.RetiredNonRecoverable {
		t.Fatalf("abandoned move destination record = closed=%q retired=%v, want closed, not retired", rec.ClosedAt, rec.RetiredNonRecoverable)
	}
	if st := h.state(cloned.ID); st.Status == StatusClosed {
		t.Fatalf("clone destination status = %q, want open", st.Status)
	}
	if st := h.state(src.ID); st.Status == StatusClosed {
		t.Fatalf("source status = %q, want open", st.Status)
	}
	if h.runner.RetiredByMove(src.ID) {
		t.Fatal("source must not be retired")
	}
}
