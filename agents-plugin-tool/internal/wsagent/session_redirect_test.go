package wsagent

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func assertMoveRetiredConflict(t *testing.T, label string, err error, dest string) {
	t.Helper()
	if !isConflict(err) {
		t.Fatalf("%s = %v, want HTTP 409 conflict", label, err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "cannot be revived") {
		t.Fatalf("%s message = %q, want \"cannot be revived\"", label, msg)
	}
	if dest != "" && !strings.Contains(msg, "id:"+dest) {
		t.Fatalf("%s message = %q, want destination id:%s", label, msg, dest)
	}
}

func TestSessionRedirectRevivalRefusedFromRecordFlags(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id, holder := h.runLead("hello")
	key := h.record(id).WSKey
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)

	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatal(err)
	}

	// Persist Move retirement flags onto the closed record and reload via restart.
	rec := h.record(id)
	rec.RetiredNonRecoverable = true
	rec.RedirectTo = "moveddst1"
	if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
		t.Fatal(err)
	}
	h.restart()

	if target, ok := h.runner.MailRedirect(id); !ok || target != "moveddst1" {
		t.Fatalf("MailRedirect(%s) = (%q, %v), want (\"moveddst1\", true)", id, target, ok)
	}
	if !h.runner.RetiredByMove(id) {
		t.Fatalf("RetiredByMove(%s) = false, want true", id)
	}

	if _, err := h.runner.Reopen(id); err == nil {
		t.Fatal("Reopen succeeded on Move-retired session")
	} else {
		assertMoveRetiredConflict(t, "Reopen", err, "moveddst1")
	}
	for _, hidden := range []bool{false, true} {
		if _, err := h.runner.ReopenHidden(id, hidden); err == nil {
			t.Fatalf("ReopenHidden(%v) succeeded on Move-retired session", hidden)
		} else {
			assertMoveRetiredConflict(t, "ReopenHidden", err, "moveddst1")
		}
	}
	if resp := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/reopen", map[string]any{"hidden": true}); resp.status != http.StatusConflict || !strings.Contains(resp.body, "id:moveddst1") {
		t.Fatalf("POST /reopen = %d %s, want 409 mentioning id:moveddst1", resp.status, resp.body)
	}
	if err := h.runner.ReviveLead(id); err == nil {
		t.Fatal("ReviveLead succeeded on Move-retired session")
	} else {
		assertMoveRetiredConflict(t, "ReviveLead", err, "moveddst1")
	}
	if _, err := h.runner.SetHidden(id, false); err == nil {
		t.Fatal("SetHidden(false) succeeded on Move-retired session")
	} else {
		assertMoveRetiredConflict(t, "SetHidden(false)", err, "moveddst1")
	}

	// Even if a terminal registration and lead key exist for id, TakeOver refuses it.
	h.terminalSession(id, LeadSession{Key: key, Harness: BackendClaude, Session: "sess-1", Cwd: h.root}, nil)
	if _, err := h.runner.TakeOver(id); err == nil {
		t.Fatal("TakeOver succeeded on Move-retired session")
	} else {
		assertMoveRetiredConflict(t, "TakeOver", err, "moveddst1")
	}
	if resp := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/takeover", nil); resp.status != http.StatusConflict || !strings.Contains(resp.body, "id:moveddst1") {
		t.Fatalf("POST /takeover = %d %s, want 409 mentioning id:moveddst1", resp.status, resp.body)
	}
	if st := h.state(id); st.Status != StatusClosed {
		t.Fatalf("status after refused revivals = %q, want %q", st.Status, StatusClosed)
	}

	// Flag-only retired record (no RedirectTo): RetiredByMove still refuses all paths,
	// even after cold eviction drops the full Record from r.closed to r.closedIndex.
	h2 := newLeadHarness(t)
	h2.opts.closedWarmWindow = time.Nanosecond
	h2.opts.closedColdCap = 1
	h2.start()
	flagID, flagHolder := h2.runLead("flag-only")
	flagKey := h2.record(flagID).WSKey
	h2.holders.out(flagHolder, turnLines("sess-flag", "u1", "ok")...)
	h2.idle(flagID)
	if _, err := h2.runner.CloseConversation(flagID); err != nil {
		t.Fatal(err)
	}
	flagRec := h2.record(flagID)
	flagRec.RetiredNonRecoverable = true
	flagRec.RedirectTo = ""
	flagRec.ClosedAt = time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	if err := writeRecord(wsdashboard.SessionDir(h2.dir, flagID), flagRec); err != nil {
		t.Fatal(err)
	}
	h2.restart()

	if target, ok := h2.runner.MailRedirect(flagID); ok || target != "" {
		t.Fatalf("MailRedirect(flag-only) = (%q, %v), want (\"\", false)", target, ok)
	}
	if !h2.runner.RetiredByMove(flagID) {
		t.Fatalf("RetiredByMove(flag-only) = false, want true")
	}
	if _, err := h2.runner.Reopen(flagID); err == nil {
		t.Fatal("Reopen succeeded on flag-only retired session")
	} else {
		assertMoveRetiredConflict(t, "Reopen(flag-only)", err, "")
	}
	h2.terminalSession(flagID, LeadSession{Key: flagKey, Harness: BackendClaude, Session: "sess-flag", Cwd: h2.root}, nil)
	if _, err := h2.runner.TakeOver(flagID); err == nil {
		t.Fatal("TakeOver succeeded on flag-only retired session")
	} else {
		assertMoveRetiredConflict(t, "TakeOver(flag-only)", err, "")
	}
}

func TestSessionRedirectRevivalRefusedViaMetaT2Recovery(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	store, snap := openCutoverTestMeta(t, h.dir)

	r1 := NewRunner(h.opts)
	r1.SetMeta(store, snap)
	r1.Start(nil)
	h.runner = r1
	id, holder := h.runLead("before-move")
	key := h.record(id).WSKey
	h.holders.out(holder, turnLines("sess-t2", "u1", "done")...)
	h.idle(id)
	if _, err := r1.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
	r1.Close()
	h.runner = nil

	// Confirm the stored record has NO retirement flags (simulates an older binary
	// or rewrite dropping the JSON fields), while wsmeta keeps the durable tombstone.
	ctx := context.Background()
	ar, found, err := store.Record(ctx, id)
	if err != nil || !found {
		t.Fatalf("store.Record(%s) = found=%v err=%v", id, found, err)
	}
	dec, err := decodeRecord("sqlite", id, ar.JSON)
	if err != nil {
		t.Fatal(err)
	}
	if dec.RetiredNonRecoverable || dec.RedirectTo != "" {
		t.Fatalf("expected unflagged record before T2 recovery, got %+v", dec)
	}
	if err := store.PutSessionRedirect(ctx, wsmeta.SessionRedirect{
		SourceReplyID: id,
		TargetReplyID: "t2dest1",
		RetiredAt:     time.Now().UnixMilli(),
		Reason:        wsmeta.SessionRedirectMove,
	}); err != nil {
		t.Fatal(err)
	}

	// Reload into a fresh runner via SetMeta; tombstone must enforce refusal and overlay.
	snap2, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r2 := NewRunner(h.opts)
	r2.SetMeta(store, snap2)
	r2.Start(nil)
	t.Cleanup(r2.Close)
	h.runner = r2

	if target, ok := r2.MailRedirect(id); !ok || target != "t2dest1" {
		t.Fatalf("MailRedirect(%s) = (%q, %v), want (\"t2dest1\", true)", id, target, ok)
	}
	if !r2.RetiredByMove(id) {
		t.Fatalf("RetiredByMove(%s) = false, want true", id)
	}
	meta, ok := r2.SessionMeta(id)
	if !ok || !meta.RetiredNonRecoverable || meta.RedirectTo != "t2dest1" {
		t.Fatalf("SessionMeta(%s) = (%+v, %v), want retired redirect to t2dest1", id, meta, ok)
	}

	if _, err := r2.Reopen(id); err == nil {
		t.Fatal("Reopen succeeded under T2 wsmeta tombstone")
	} else {
		assertMoveRetiredConflict(t, "Reopen(T2)", err, "t2dest1")
	}
	if _, err := r2.ReopenHidden(id, true); err == nil {
		t.Fatal("ReopenHidden(true) succeeded under T2 wsmeta tombstone")
	} else {
		assertMoveRetiredConflict(t, "ReopenHidden(T2,true)", err, "t2dest1")
	}
	if _, err := r2.ReopenHidden(id, false); err == nil {
		t.Fatal("ReopenHidden(false) succeeded under T2 wsmeta tombstone")
	} else {
		assertMoveRetiredConflict(t, "ReopenHidden(T2,false)", err, "t2dest1")
	}
	if err := r2.ReviveLead(id); err == nil {
		t.Fatal("ReviveLead succeeded under T2 wsmeta tombstone")
	} else {
		assertMoveRetiredConflict(t, "ReviveLead(T2)", err, "t2dest1")
	}
	if _, err := r2.SetHidden(id, false); err == nil {
		t.Fatal("SetHidden(false) succeeded under T2 wsmeta tombstone")
	} else {
		assertMoveRetiredConflict(t, "SetHidden(T2,false)", err, "t2dest1")
	}

	// Unflagged terminal registration must still be refused by TakeOver.
	h.terminalSession(id, LeadSession{Key: key, Harness: BackendClaude, Session: "sess-t2", Cwd: h.root}, nil)
	if _, err := r2.TakeOver(id); err == nil {
		t.Fatal("TakeOver succeeded under T2 wsmeta tombstone")
	} else {
		assertMoveRetiredConflict(t, "TakeOver(T2)", err, "t2dest1")
	}

	// Post-purge durability: ForgetClosed deletes agent_records via DeleteSession,
	// yet durable lookup still refuses revival and warms the bounded projection.
	if !r2.ForgetClosed(id) {
		t.Fatalf("ForgetClosed(%s) = false, want true", id)
	}
	assertRedirect(t, r2, id, "t2dest1")
	if target, ok := r2.MailRedirect(id); !ok || target != "t2dest1" {
		t.Fatalf("post-purge MailRedirect(%s) = (%q, %v), want (\"t2dest1\", true)", id, target, ok)
	}
	if !r2.RetiredByMove(id) {
		t.Fatalf("post-purge RetiredByMove(%s) = false, want true", id)
	}
	if meta, ok := r2.SessionMeta(id); !ok || !meta.Closed || !meta.RetiredNonRecoverable || meta.RedirectTo != "t2dest1" {
		t.Fatalf("post-purge SessionMeta(%s) = (%+v, %v), want closed retired overlay", id, meta, ok)
	}
	if _, err := r2.Reopen(id); err == nil {
		t.Fatal("post-purge Reopen succeeded")
	} else {
		assertMoveRetiredConflict(t, "post-purge Reopen", err, "t2dest1")
	}
	if _, err := r2.TakeOver(id); err == nil {
		t.Fatal("post-purge TakeOver succeeded")
	} else {
		assertMoveRetiredConflict(t, "post-purge TakeOver", err, "t2dest1")
	}
	rows, err := store.SessionRedirects(ctx)
	if err != nil || len(rows) != 1 || rows[0].SourceReplyID != id || rows[0].TargetReplyID != "t2dest1" {
		t.Fatalf("post-purge wsmeta SessionRedirects = (%+v, %v)", rows, err)
	}
}

func TestSessionRedirectIndexConcurrentAccessAndRollback(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	store, snap := openCutoverTestMeta(t, h.dir)
	r := NewRunner(h.opts)
	r.SetMeta(store, snap)
	r.Start(nil)
	t.Cleanup(r.Close)

	// Validation refusals leave index empty.
	if err := r.recordSessionRedirect("Bad-ID", "dst1", time.Now()); err == nil {
		t.Fatal("expected error for invalid source id")
	}
	if err := r.recordSessionRedirect("src1", "Bad-ID", time.Now()); err == nil {
		t.Fatal("expected error for invalid target id")
	}
	if err := r.recordSessionRedirect("same1", "same1", time.Now()); err == nil {
		t.Fatal("expected error for source == target")
	}
	if err := r.forgetSessionRedirect("Bad-ID"); err == nil {
		t.Fatal("expected error for invalid forget source id")
	}

	// Record + rollback deletes from both wsmeta and RAM.
	if err := r.recordSessionRedirect("rollsrc", "rolldst", time.Now()); err != nil {
		t.Fatal(err)
	}
	if target, ok := r.MailRedirect("rollsrc"); !ok || target != "rolldst" {
		t.Fatalf("MailRedirect(rollsrc) = (%q, %v)", target, ok)
	}
	if err := r.forgetSessionRedirect("rollsrc"); err != nil {
		t.Fatal(err)
	}
	if target, ok := r.MailRedirect("rollsrc"); ok || target != "" {
		t.Fatalf("after rollback: MailRedirect(rollsrc) = (%q, %v), want empty", target, ok)
	}
	if r.RetiredByMove("rollsrc") {
		t.Fatal("after rollback: RetiredByMove(rollsrc) = true, want false")
	}
	rows, err := store.SessionRedirects(context.Background())
	if err != nil || len(rows) != 0 {
		t.Fatalf("after rollback: wsmeta rows = (%+v, %v), want empty", rows, err)
	}

	// Concurrent lock-free reads alongside record/forget mutations under -race.
	if err := r.recordSessionRedirect("pinnedsrc", "pinneddst", time.Now()); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	const readers = 6
	const iters = 40
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < iters; j++ {
				if dst, ok := r.MailRedirect("pinnedsrc"); !ok || dst != "pinneddst" {
					t.Errorf("pinnedsrc redirect lost: (%q, %v)", dst, ok)
					return
				}
				if !r.RetiredByMove("pinnedsrc") {
					t.Errorf("pinnedsrc RetiredByMove = false")
					return
				}
				_, _ = r.MailRedirect("churnsrc")
				_ = r.RetiredByMove("churnsrc")
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for j := 0; j < iters; j++ {
			if err := r.recordSessionRedirect("churnsrc", "churndst", time.Now()); err != nil {
				t.Errorf("recordSessionRedirect: %v", err)
				return
			}
			if err := r.forgetSessionRedirect("churnsrc"); err != nil {
				t.Errorf("forgetSessionRedirect: %v", err)
				return
			}
		}
	}()
	close(start)
	wg.Wait()
}

func TestSessionMetaOverlayForRetiredSessions(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	store, snap := openCutoverTestMeta(t, h.dir)
	r := NewRunner(h.opts)
	r.SetMeta(store, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	h.runner = r

	// Active non-retired lead reports false/empty overlay.
	st, err := r.CreateLead(BackendClaude, h.root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	meta, ok := r.SessionMeta(st.ID)
	if !ok || meta.RetiredNonRecoverable || meta.RedirectTo != "" {
		t.Fatalf("active SessionMeta = (%+v, %v), want non-retired", meta, ok)
	}

	// Unknown ID without tombstone returns found=false.
	if meta, ok := r.SessionMeta("unknownid"); ok {
		t.Fatalf("unknown SessionMeta = (%+v, true), want false", meta)
	}

	// Unknown/purged ID with a durable tombstone returns closed retired overlay.
	if err := r.recordSessionRedirect("purgedsrc", "purgeddst", time.Now()); err != nil {
		t.Fatal(err)
	}
	meta, ok = r.SessionMeta("purgedsrc")
	if !ok || !meta.Closed || !meta.RetiredNonRecoverable || meta.RedirectTo != "purgeddst" {
		t.Fatalf("tombstone-only SessionMeta = (%+v, %v), want closed retired -> purgeddst", meta, ok)
	}
}
