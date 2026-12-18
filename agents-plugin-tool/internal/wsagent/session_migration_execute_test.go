package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func assertHTTPStatus(t *testing.T, label string, err error, want int) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: got nil error, want HTTP %d", label, want)
	}
	var statusErr interface{ HTTPStatus() int }
	if !errors.As(err, &statusErr) {
		t.Fatalf("%s: error %T (%v) does not implement HTTPStatus()", label, err, err)
	}
	if got := statusErr.HTTPStatus(); got != want {
		t.Fatalf("%s: HTTPStatus() = %d (%v), want %d", label, got, err, want)
	}
}

// withoutHolderSeq drops holder_seq, the holder transport cursor, from a
// raw agent.json. It advances as the runner applies the source holder's own
// already-emitted events and a heartbeat persists it, independently of any
// migration (observed under a loaded -race run), so Clone's "source
// untouched" check compares every other field byte for byte.
func withoutHolderSeq(t *testing.T, raw []byte) []byte {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("decode agent.json: %v", err)
	}
	delete(fields, "holder_seq")
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("encode agent.json: %v", err)
	}
	return out
}

func assertMigrationRefusal(t *testing.T, label string, err error) *wsdashboard.SessionMigrationRefusal {
	t.Helper()
	assertHTTPStatus(t, label, err, http.StatusConflict)
	var refusal *wsdashboard.SessionMigrationRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("%s: error %T (%v) is not *SessionMigrationRefusal", label, err, err)
	}
	return refusal
}

func TestExecuteSessionMigrationCloneLeavesSourceUntouched(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{
		boards:      map[string]string{},
		agendas:     map[string]string{},
		attachments: map[string][]string{},
		mailQueues:  map[string][]string{},
	}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.start()

	// Run one completed turn so the source has an idle live process, ring
	// history, persisted Record, board, attachments, agenda, and queued mail.
	srcID, holder := h.runLead("clone baseline prompt")
	h.holders.out(holder,
		stateLine(HarnessRunning),
		initLine("sid-clone-src", "auto"),
		replyLine("u1", "baseline answer"),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(srcID)

	srcConv := h.runner.resident(srcID)
	// Flush the idle line's holder_seq before snapshotting raw bytes so an
	// unrelated heartbeat persistSeq tick does not race the byte comparison.
	srcConv.do(srcConv.persistSeq)
	srcRecBefore := srcConv.record()
	stores.boards[srcID] = "board-v1"
	stores.agendas[srcRecBefore.WSKey] = `{"topic":"clone-test"}`
	stores.attachments[srcID] = []string{"spec.png"}
	stores.mailQueues[srcID] = []string{"queued-mail-1"}

	srcRecordPath := filepath.Join(wsdashboard.SessionDir(h.dir, srcID), wsdashboard.AgentRecordFileName)
	rawRecordBefore, err := os.ReadFile(srcRecordPath)
	if err != nil {
		t.Fatalf("read source record before clone: %v", err)
	}
	ringBefore := srcConv.readRingRecords()

	// Move-only blockers (e.g. leased worktree) must NOT block Clone.
	stores.leased = []string{"/tmp/leased-wt"}

	targetRoot := t.TempDir()
	res, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: srcID,
		Mode:          wsdashboard.MigrationClone,
		TargetRoot:    targetRoot,
	})
	if err != nil {
		t.Fatalf("ExecuteSessionMigration(clone) err = %v", err)
	}
	if res.ReplyID == "" || res.ReplyID == srcID || res.Mode != wsdashboard.MigrationClone || res.Root != targetRoot || res.SourceRetired {
		t.Fatalf("Clone result = %+v, want distinct id, mode=clone, root=%q, SourceRetired=false", res, targetRoot)
	}

	// Strict store call order: agenda -> whiteboard -> attachments; no TransferMail on Clone.
	wantCalls := []string{"CopyAgenda", "CopyWhiteboard", "CopyAttachments"}
	if got := stores.recordedCalls(); !slices.Equal(got, wantCalls) {
		t.Fatalf("Clone store calls = %v, want %v", got, wantCalls)
	}

	// Source must remain open and byte-for-byte untouched (record, ring, board, queue, no redirect).
	rawRecordAfter, err := os.ReadFile(srcRecordPath)
	if err != nil {
		t.Fatalf("read source record after clone: %v", err)
	}
	if !bytes.Equal(withoutHolderSeq(t, rawRecordBefore), withoutHolderSeq(t, rawRecordAfter)) {
		t.Fatalf("source agent.json mutated by Clone:\nbefore=%s\nafter=%s", rawRecordBefore, rawRecordAfter)
	}
	if ringAfter := srcConv.readRingRecords(); len(ringAfter) != len(ringBefore) {
		t.Fatalf("source ring changed: before=%d after=%d", len(ringBefore), len(ringAfter))
	}
	if st := h.state(srcID); st.Status == StatusClosed {
		t.Fatalf("source closed on Clone: %+v", st)
	}
	if srcRecAfter := h.record(srcID); srcRecAfter.HolderID != srcRecBefore.HolderID || srcRecAfter.RetiredNonRecoverable || srcRecAfter.RedirectTo != "" {
		t.Fatalf("source record state mutated on Clone: %+v", srcRecAfter)
	}
	if _, ok := h.runner.MailRedirect(srcID); ok || h.runner.RetiredByMove(srcID) {
		t.Fatal("Clone unexpectedly recorded a Move redirect")
	}
	if q := stores.queueOf(srcID); !slices.Equal(q, []string{"queued-mail-1"}) {
		t.Fatalf("source mailbox queue changed on Clone: %v", q)
	}
	if stores.boards[srcID] != "board-v1" || stores.boards[res.ReplyID] != "board-v1" {
		t.Fatalf("boards = %+v, want both source and destination to hold board-v1", stores.boards)
	}

	// Destination opens idle with seeded PendingCompaction + MigrationNotice + copied stores.
	dstRec := h.record(res.ReplyID)
	if dstRec.HolderID != "" || dstRec.HostPID != 0 {
		t.Fatalf("Clone destination started process immediately: holder=%q pid=%d", dstRec.HolderID, dstRec.HostPID)
	}
	if dstRec.PendingCompaction == nil || !dstRec.PendingCompaction.RestoreBundle || dstRec.PendingCompaction.Origin != migrationCompactionOrigin {
		t.Fatalf("destination PendingCompaction = %+v", dstRec.PendingCompaction)
	}
	if dstRec.MigrationNotice == nil || dstRec.MigrationNotice.Mode != string(wsdashboard.MigrationClone) ||
		dstRec.MigrationNotice.SourceReplyID != srcID || dstRec.MigrationNotice.SourceRoot != srcRecBefore.Root ||
		dstRec.MigrationNotice.TargetRoot != targetRoot {
		t.Fatalf("destination MigrationNotice = %+v", dstRec.MigrationNotice)
	}
	if stores.agendas[dstRec.WSKey] != `{"topic":"clone-test"}` {
		t.Fatalf("destination agenda = %q", stores.agendas[dstRec.WSKey])
	}
	if !slices.Equal(stores.attachments[res.ReplyID], []string{"spec.png"}) {
		t.Fatalf("destination attachments = %v", stores.attachments[res.ReplyID])
	}
}

func TestExecuteSessionMigrationMoveSuccessOrderRetirementAndLabels(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{
		boards:      map[string]string{},
		agendas:     map[string]string{},
		attachments: map[string][]string{},
		mailQueues:  map[string][]string{},
	}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	store, snap := openCutoverTestMeta(t, h.dir)
	r := NewRunner(h.opts)
	r.SetMeta(store, snap)

	// Wire a label initializer that dedupes against active leads so we verify
	// Move restores the source's original label once the source closes.
	var labelMu sync.Mutex
	labels := map[string]string{}
	r.SetLeadLabelInitializer(
		func(id, label string, active map[string]struct{}) (string, error) {
			labelMu.Lock()
			defer labelMu.Unlock()
			inUse := false
			for aid := range active {
				if labels[aid] == label {
					inUse = true
					break
				}
			}
			assigned := label
			if inUse && label != "" {
				assigned = label + " (2)"
			}
			labels[id] = assigned
			return assigned, nil
		},
		func(id string) error {
			labelMu.Lock()
			delete(labels, id)
			labelMu.Unlock()
			return nil
		},
	)
	r.Start(func(string, string) {})
	t.Cleanup(r.Close)
	t.Cleanup(h.holders.drain)
	h.runner = r

	// Create source with explicit label and run one turn so an idle process exists.
	srcSt := h.lead(BackendClaude, LeadOptions{Label: "Primary Workspace"})
	srcID := srcSt.ID
	h.send(srcID, "move baseline prompt")
	holder := h.holder(srcID)
	h.holders.out(holder,
		stateLine(HarnessRunning),
		initLine("sid-move-src", "auto"),
		replyLine("u1", "move ready"),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(srcID)

	// Populate claimed mail on Record.Mail and queued mail in the fake store.
	srcConv := h.runner.resident(srcID)
	srcConv.do(func() {
		if err := srcConv.update(func(rec *Record) {
			rec.Mail = []string{"claimed-1", "claimed-2"}
		}); err != nil {
			t.Errorf("seed claimed mail: %v", err)
		}
	})
	srcRecBefore := srcConv.record()
	stores.boards[srcID] = "move-board"
	stores.agendas[srcRecBefore.WSKey] = `{"step":"move"}`
	stores.attachments[srcID] = []string{"diagram.png"}
	stores.mailQueues[srcID] = []string{"queued-1", "queued-2"}

	// Verify strict ordering inside hooks:
	// - CopyAgenda/CopyWhiteboard/CopyAttachments run BEFORE any redirect is recorded.
	// - First TransferMail runs ONLY AFTER redirect is recorded in RAM & wsmeta.
	// - Second TransferMail runs ONLY AFTER source is closed and sweeps late concurrent mail.
	var (
		hookErrsMu sync.Mutex
		hookErrs   []string
		recordHook = func(msg string) {
			hookErrsMu.Lock()
			hookErrs = append(hookErrs, msg)
			hookErrsMu.Unlock()
		}
		transferCount int
	)
	stores.onCopyAgenda = func(_, _ string) error {
		if _, ok := h.runner.MailRedirect(srcID); ok {
			recordHook("redirect already recorded before CopyAgenda")
		}
		return nil
	}
	stores.onTransferMail = func(src, dst string, claimed []string) error {
		transferCount++
		gotTarget, ok := h.runner.MailRedirect(src)
		if !ok || gotTarget != dst {
			recordHook("TransferMail called before MailRedirect was recorded")
		}
		rows, err := store.SessionRedirects(context.Background())
		if err != nil || len(rows) != 1 || rows[0].SourceReplyID != src || rows[0].TargetReplyID != dst {
			recordHook("TransferMail called before wsmeta redirect tombstone was durable")
		}
		if !stores.moveFenced(migrationOperationID(src, dst), dst) {
			recordHook("mail sweep ran without the destination reservation")
		}
		if transferCount == 1 {
			rec, err := r.storedMigrationRecord(src)
			if err != nil || rec == nil || len(rec.Mail) != 0 || len(srcConv.record().Mail) != 0 {
				recordHook("source still owned claims at first transfer")
			}
			if !slices.Equal(claimed, []string{"claimed-1", "claimed-2"}) {
				recordHook("first TransferMail did not receive claimed rec.Mail in order")
			}
		} else if transferCount == 2 {
			if len(claimed) != 0 {
				recordHook("post-close sweep TransferMail received non-nil claimed slice")
			}
			if h.runner.resident(src) != nil {
				recordHook("post-close sweep TransferMail ran while source was still resident")
			}
			// Simulate an envelope that raced in right before 6(a) took effect.
			stores.mu.Lock()
			stores.mailQueues[src] = append(stores.mailQueues[src], "late-concurrent-1")
			stores.mu.Unlock()
		}
		return nil
	}

	targetRoot := t.TempDir()
	res, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: srcID,
		Mode:          wsdashboard.MigrationMove,
		TargetRoot:    targetRoot,
	})
	if err != nil {
		t.Fatalf("ExecuteSessionMigration(move) err = %v", err)
	}
	if len(hookErrs) > 0 {
		t.Fatalf("ordering invariant violations: %v", hookErrs)
	}
	if res.ReplyID == "" || res.ReplyID == srcID || res.Mode != wsdashboard.MigrationMove || res.Root != targetRoot || !res.SourceRetired {
		t.Fatalf("Move result = %+v", res)
	}
	dstID := res.ReplyID

	// Call order: Agenda -> Whiteboard -> Attachments -> TransferMail (in-actor) -> TransferMail (post-close sweep).
	wantCalls := []string{
		"CopyAgenda",
		"CopyWhiteboard",
		"CopyAttachments",
		"TransferMail:" + srcID + "->" + dstID,
		"TransferMail:" + srcID + "->" + dstID,
	}
	if got := stores.recordedCalls(); !slices.Equal(got, wantCalls) {
		t.Fatalf("Move store calls = %v, want %v", got, wantCalls)
	}

	// Claimed + queued + late-swept mail transferred in exact order; source queue empty.
	wantMail := []string{"claimed-1", "claimed-2", "queued-1", "queued-2", "late-concurrent-1"}
	if got := stores.queueOf(dstID); !slices.Equal(got, wantMail) {
		t.Fatalf("destination mail queue = %v, want %v", got, wantMail)
	}
	if got := stores.queueOf(srcID); len(got) != 0 {
		t.Fatalf("source mail queue not empty after Move: %v", got)
	}
	// Close path must NOT have returned claimed mail to source via LeadMail.Return.
	if waiting := h.mail.waiting(srcRecBefore.WSKey); len(waiting) != 0 {
		t.Fatalf("source LeadMail queue received returned mail: %v", waiting)
	}

	// Source is retired & closed, its idle process stopped, and its flags persisted.
	if h.runner.resident(srcID) != nil {
		t.Fatal("source still resident in runner after Move")
	}
	srcRecAfter := h.record(srcID)
	if srcRecAfter.ClosedAt == "" || !srcRecAfter.RetiredNonRecoverable || srcRecAfter.RedirectTo != dstID || len(srcRecAfter.Mail) != 0 {
		t.Fatalf("retired source Record = %+v", srcRecAfter)
	}
	if srcRecAfter.HolderID != "" || srcRecAfter.HostPID != 0 {
		t.Fatalf("retired source did not stop idle process: holder=%q pid=%d", srcRecAfter.HolderID, srcRecAfter.HostPID)
	}
	if target, ok := h.runner.MailRedirect(srcID); !ok || target != dstID {
		t.Fatalf("MailRedirect(%s) = (%q, %v), want (%q, true)", srcID, target, ok, dstID)
	}
	if !h.runner.RetiredByMove(srcID) {
		t.Fatal("RetiredByMove(src) = false, want true")
	}
	// Hosted registration row carries display-only retirement flags.
	reg, err := wsdashboard.ReadRegistration(h.dir, srcID)
	if err != nil {
		t.Fatalf("ReadRegistration(src): %v", err)
	}
	if reg.EndedAt == "" || !reg.RetiredNonRecoverable || reg.RedirectTo != dstID {
		t.Fatalf("source Registration = %+v, want EndedAt + RetiredNonRecoverable + RedirectTo=%q", reg, dstID)
	}
	// wsmeta durable redirect row exists.
	rows, err := store.SessionRedirects(context.Background())
	if err != nil || len(rows) != 1 || rows[0].SourceReplyID != srcID || rows[0].TargetReplyID != dstID {
		t.Fatalf("wsmeta SessionRedirects = (%+v, %v)", rows, err)
	}

	// All revival paths refuse the Move-retired source with 409 naming id:<dstID>.
	if _, err := h.runner.Reopen(srcID); err == nil {
		t.Fatal("Reopen succeeded on moved source")
	} else {
		assertMoveRetiredConflict(t, "Reopen", err, dstID)
	}
	for _, hidden := range []bool{false, true} {
		if _, err := h.runner.ReopenHidden(srcID, hidden); err == nil {
			t.Fatalf("ReopenHidden(%v) succeeded on moved source", hidden)
		} else {
			assertMoveRetiredConflict(t, "ReopenHidden", err, dstID)
		}
	}
	if err := h.runner.ReviveLead(srcID); err == nil {
		t.Fatal("ReviveLead succeeded on moved source")
	} else {
		assertMoveRetiredConflict(t, "ReviveLead", err, dstID)
	}
	h.terminalSession(srcID, LeadSession{Key: srcRecBefore.WSKey, Harness: BackendClaude, Session: "sid-move-src", Cwd: h.root}, nil)
	if _, err := h.runner.TakeOver(srcID); err == nil {
		t.Fatal("TakeOver succeeded on moved source")
	} else {
		assertMoveRetiredConflict(t, "TakeOver", err, dstID)
	}

	// Destination carries PendingCompaction{RestoreBundle:true} + MigrationNotice + renamed original label.
	dstRec := h.record(dstID)
	if dstRec.PendingCompaction == nil || !dstRec.PendingCompaction.RestoreBundle || dstRec.PendingCompaction.Origin != migrationCompactionOrigin {
		t.Fatalf("destination PendingCompaction = %+v", dstRec.PendingCompaction)
	}
	if dstRec.MigrationNotice == nil || dstRec.MigrationNotice.Mode != string(wsdashboard.MigrationMove) ||
		dstRec.MigrationNotice.SourceReplyID != srcID || dstRec.MigrationNotice.SourceRoot != srcRecBefore.Root ||
		dstRec.MigrationNotice.TargetRoot != targetRoot {
		t.Fatalf("destination MigrationNotice = %+v", dstRec.MigrationNotice)
	}
	labelMu.Lock()
	dstLabel := labels[dstID]
	labelMu.Unlock()
	if dstLabel != "Primary Workspace" {
		t.Fatalf("Move destination label = %q, want original %q after source closed", dstLabel, "Primary Workspace")
	}
}

func TestExecuteSessionMigrationFailureInjectionAndRollback(t *testing.T) {
	t.Parallel()

	// 1. Failure at createMigratedLead leaves source intact and creates no destination.
	t.Run("create_failure", func(t *testing.T) {
		t.Parallel()
		stores := &fakeMigrationStores{}
		h := newLeadHarness(t)
		h.opts.SessionMigration = stores
		h.start()
		src := h.lead(BackendClaude, LeadOptions{Label: "Create Fail Src"})

		var failedIDs []string
		h.runner.SetLeadLabelInitializer(
			func(id, _ string, _ map[string]struct{}) (string, error) {
				failedIDs = append(failedIDs, id)
				return "", errors.New("label init boom")
			},
			func(string) error { return nil },
		)

		_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
			SourceReplyID: src.ID,
			Mode:          wsdashboard.MigrationMove,
			TargetRoot:    t.TempDir(),
		})
		if err == nil || !strings.Contains(err.Error(), "label init boom") {
			t.Fatalf("err = %v, want label init boom", err)
		}
		if h.runner.resident(src.ID) == nil {
			t.Fatal("source lost after create failure")
		}
		if len(failedIDs) == 1 {
			if _, statErr := os.Stat(wsdashboard.SessionDir(h.dir, failedIDs[0])); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("partial destination dir left behind: %v", statErr)
			}
		}
		if len(stores.recordedCalls()) != 0 {
			t.Fatalf("store calls after create failure = %v, want none", stores.recordedCalls())
		}
	})

	// 2. Failure at each pre-redirect store step (CopyAgenda, CopyWhiteboard, CopyAttachments)
	// discards the destination lead + stores and leaves the source untouched.
	for _, tc := range []struct {
		name  string
		setup func(*fakeMigrationStores, *string)
		want  string
	}{
		{
			name: "copy_agenda_failure",
			setup: func(s *fakeMigrationStores, dstOut *string) {
				s.copyAgendaErr = errors.New("agenda write failed")
				s.onDiscardDest = func(dst MigrationSessionRef) error { *dstOut = dst.ReplyID; return nil }
			},
			want: "agenda write failed",
		},
		{
			name: "copy_whiteboard_failure",
			setup: func(s *fakeMigrationStores, dstOut *string) {
				s.copyWhiteboardErr = errors.New("whiteboard export failed")
				s.onCopyWhiteboard = func(_, dst MigrationSessionRef) error { *dstOut = dst.ReplyID; return nil }
			},
			want: "whiteboard export failed",
		},
		{
			name: "copy_attachments_failure",
			setup: func(s *fakeMigrationStores, dstOut *string) {
				s.copyAttachmentsErr = errors.New("attachments copy failed")
				s.onCopyAttachments = func(_, dst string) error { *dstOut = dst; return nil }
			},
			want: "attachments copy failed",
		},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stores := &fakeMigrationStores{
				boards:      map[string]string{},
				agendas:     map[string]string{},
				attachments: map[string][]string{},
			}
			var logBuf bytes.Buffer
			h := newLeadHarness(t)
			h.opts.SessionMigration = stores
			h.opts.Log = &logBuf
			h.start()

			src := h.lead(BackendClaude, LeadOptions{Label: tc.name})
			srcRec := h.record(src.ID)
			stores.boards[src.ID] = "src-board"
			stores.agendas[srcRec.WSKey] = `{"ok":true}`
			stores.attachments[src.ID] = []string{"a.txt"}

			var dstID string
			tc.setup(stores, &dstID)

			_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
				SourceReplyID: src.ID,
				Mode:          wsdashboard.MigrationMove,
				TargetRoot:    t.TempDir(),
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if dstID == "" {
				t.Fatal("destination reply-id was never captured during rollback")
			}
			if len(stores.discardCalls) != 1 || stores.discardCalls[0].ReplyID != dstID {
				t.Fatalf("DiscardDestination calls = %+v, want [%s]", stores.discardCalls, dstID)
			}
			if _, getErr := h.runner.Get(dstID); !errors.Is(getErr, errUnknown) {
				t.Fatalf("Get(dst) after rollback = %v, want errUnknown", getErr)
			}
			if _, statErr := os.Stat(wsdashboard.SessionDir(h.dir, dstID)); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("destination session dir still exists: %v", statErr)
			}
			// Source stays open, un-retired, and ready for future migration.
			if h.runner.resident(src.ID) == nil || h.runner.RetiredByMove(src.ID) {
				t.Fatalf("source damaged after %s rollback", tc.name)
			}
			rd, err := h.runner.SessionMigrationReadiness(context.Background(), src.ID)
			if err != nil || !rd.MoveReady {
				t.Fatalf("source readiness after rollback = (%+v, %v), want MoveReady", rd, err)
			}
		})
	}

	// 3. Failure in step 6(b) TransferMail AFTER step 6(a) recorded redirect:
	// rolls redirect back from RAM and wsmeta, keeps source open with rec.Mail intact, discards dst.
	t.Run("transfer_mail_failure_after_redirect", func(t *testing.T) {
		t.Parallel()
		stores := &fakeMigrationStores{
			mailQueues: map[string][]string{},
		}
		h := newLeadHarness(t)
		h.opts.SessionMigration = stores
		store, snap := openCutoverTestMeta(t, h.dir)
		r := NewRunner(h.opts)
		r.SetMeta(store, snap)
		// Inspect restored claims before the normal post-abort kick consumes them.
		r.StartForPublication(nil, make(chan struct{}))
		t.Cleanup(r.Close)
		t.Cleanup(h.holders.drain)
		h.runner = r

		src := h.lead(BackendClaude, LeadOptions{Label: "Transfer Fail"})
		srcConv := h.runner.resident(src.ID)
		srcConv.do(func() {
			_ = srcConv.update(func(rec *Record) { rec.Mail = []string{"keep-me"} })
		})
		stores.mailQueues[src.ID] = []string{"still-queued"}

		var dstID string
		var sawRedirectBeforeFail bool
		stores.onTransferMail = func(s, d string, _ []string) error {
			dstID = d
			target, ok := h.runner.MailRedirect(s)
			sawRedirectBeforeFail = ok && target == d
			return errors.New("mailbox tx failed")
		}

		_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
			SourceReplyID: src.ID,
			Mode:          wsdashboard.MigrationMove,
			TargetRoot:    t.TempDir(),
		})
		if err == nil || !strings.Contains(err.Error(), "mailbox tx failed") {
			t.Fatalf("err = %v, want mailbox tx failed", err)
		}
		assertMigrationSettled(t, store, stores)
		if stores.moveFenced(migrationOperationID(src.ID, dstID), dstID) || srcConv.migrationHold.Load() {
			t.Fatal("transfer rollback left a reservation or source hold")
		}
		if !sawRedirectBeforeFail {
			t.Fatal("redirect was not active when TransferMail ran")
		}
		if _, ok := h.runner.MailRedirect(src.ID); ok || h.runner.RetiredByMove(src.ID) {
			t.Fatal("redirect was not rolled back from runner memory")
		}
		rows, err := store.SessionRedirects(context.Background())
		if err != nil || len(rows) != 0 {
			t.Fatalf("wsmeta redirect not rolled back: rows=%+v err=%v", rows, err)
		}
		srcRec := h.record(src.ID)
		if srcRec.ClosedAt != "" || srcRec.RetiredNonRecoverable || srcRec.RedirectTo != "" || !slices.Equal(srcRec.Mail, []string{"keep-me"}) {
			t.Fatalf("source record corrupted after TransferMail rollback: %+v", srcRec)
		}
		if got := stores.queueOf(src.ID); !slices.Equal(got, []string{"still-queued"}) {
			t.Fatalf("source queue after failed TransferMail = %v", got)
		}
		if _, getErr := h.runner.Get(dstID); !errors.Is(getErr, errUnknown) {
			t.Fatalf("destination not discarded: %v", getErr)
		}
	})

	// 4. Failure in step 6(b)/6(c) AFTER BOTH redirect AND TransferMail succeeded:
	// rolls back redirect, transfers mail back (dst -> src), restores source flags,
	// discards destination, and joins + logs any rollback errors.
	t.Run("retire_update_failure_rolls_back_redirect_mail_flags_and_joins_rb_err", func(t *testing.T) {
		t.Parallel()
		stores := &fakeMigrationStores{
			mailQueues: map[string][]string{},
		}
		var logBuf bytes.Buffer
		h := newLeadHarness(t)
		h.opts.SessionMigration = stores
		h.opts.Log = &logBuf
		store, snap := openCutoverTestMeta(t, h.dir)
		r := NewRunner(h.opts)
		r.SetMeta(store, snap)
		r.Start(func(string, string) {})
		t.Cleanup(r.Close)
		t.Cleanup(h.holders.drain)
		h.runner = r

		src := h.lead(BackendClaude, LeadOptions{Label: "Persist Fail"})
		srcConv := h.runner.resident(src.ID)
		srcConv.do(func() {
			_ = srcConv.update(func(rec *Record) { rec.Mail = []string{"claimed-rb"} })
		})
		stores.mailQueues[src.ID] = []string{"queued-rb"}

		persistFault := errors.New("disk full on retire write")
		discardFault := errors.New("discard board cleanup failed")
		stores.discardErr = discardFault

		failNextRetirePersist := true
		srcConv.do(func() {
			srcConv.onPersistRecord = func(rec Record) error {
				if failNextRetirePersist && rec.RetiredNonRecoverable {
					failNextRetirePersist = false
					return persistFault
				}
				return nil
			}
		})

		_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
			SourceReplyID: src.ID,
			Mode:          wsdashboard.MigrationMove,
			TargetRoot:    t.TempDir(),
		})
		if !errors.Is(err, persistFault) || !errors.Is(err, discardFault) {
			t.Fatalf("err = %v, want both persistFault and joined discardFault", err)
		}
		if !strings.Contains(logBuf.String(), "discard board cleanup failed") {
			t.Fatalf("rollback error not logged: %q", logBuf.String())
		}

		// Redirect rolled back from RAM and wsmeta.
		if _, ok := h.runner.MailRedirect(src.ID); ok || h.runner.RetiredByMove(src.ID) {
			t.Fatal("redirect not rolled back after retire persist failure")
		}
		rows, err := store.SessionRedirects(context.Background())
		if err != nil || len(rows) != 0 {
			t.Fatalf("wsmeta redirect not rolled back: rows=%+v err=%v", rows, err)
		}

		// Mail returned to source queue in order via TransferMail(dst, src, nil).
		if got := stores.queueOf(src.ID); !slices.Equal(got, []string{"claimed-rb", "queued-rb"}) {
			t.Fatalf("source queue after rollback = %v, want [claimed-rb queued-rb]", got)
		}
		// Source stays open with cleared retirement flags and no duplicate rec.Mail.
		if h.runner.resident(src.ID) == nil {
			t.Fatal("source closed despite retire persist failure")
		}
		srcRec := h.record(src.ID)
		if srcRec.ClosedAt != "" || srcRec.RetiredNonRecoverable || srcRec.RedirectTo != "" || len(srcRec.Mail) != 0 {
			t.Fatalf("source half-retired after rollback: %+v", srcRec)
		}
	})
}

func TestExecuteSessionMigrationConcurrentAndDestinationInFlightGuards(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.start()

	src := h.lead(BackendClaude, LeadOptions{Label: "In-Flight Guard"})
	gate := newMigrationGate(t)
	stores.onCopyWhiteboard = func(_, dst MigrationSessionRef) error { return gate.pause(dst.ReplyID) }
	target2 := t.TempDir()
	dstID := gate.start(t, h, src.ID, wsdashboard.MigrationClone)

	// While first migration is in flight:
	// 1. Readiness for source reports BlockTransition.
	rdSrc, err := h.runner.SessionMigrationReadiness(context.Background(), src.ID)
	if err != nil {
		t.Fatalf("readiness(src) err = %v", err)
	}
	if !rdSrc.Eligible || rdSrc.CloneReady || rdSrc.MoveReady || !slices.Equal(blockerKinds(rdSrc.CloneBlockers), []string{wsdashboard.BlockTransition}) {
		t.Fatalf("in-flight readiness(src) = %+v, want [transition]", rdSrc)
	}

	// 2. Concurrent second migration of the same source is refused with 409 BlockTransition.
	_, err = h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: src.ID,
		Mode:          wsdashboard.MigrationClone,
		TargetRoot:    target2,
	})
	refSrc := assertMigrationRefusal(t, "concurrent source migrate", err)
	if !slices.Equal(blockerKinds(refSrc.Blockers), []string{wsdashboard.BlockTransition}) {
		t.Fatalf("concurrent source refusal = %+v, want [transition]", refSrc)
	}

	// 3. Readiness for the newly created destination also reports BlockTransition,
	// and attempting to migrate the destination is refused until the in-flight migration ends.
	rdDst, err := h.runner.SessionMigrationReadiness(context.Background(), dstID)
	if err != nil {
		t.Fatalf("readiness(dst) err = %v", err)
	}
	if !rdDst.Eligible || rdDst.CloneReady || rdDst.MoveReady || !slices.Equal(blockerKinds(rdDst.CloneBlockers), []string{wsdashboard.BlockTransition}) {
		t.Fatalf("in-flight readiness(dst) = %+v, want [transition]", rdDst)
	}
	_, err = h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: dstID,
		Mode:          wsdashboard.MigrationClone,
		TargetRoot:    target2,
	})
	refDst := assertMigrationRefusal(t, "concurrent destination migrate", err)
	if !slices.Equal(blockerKinds(refDst.Blockers), []string{wsdashboard.BlockTransition}) {
		t.Fatalf("concurrent destination refusal = %+v, want [transition]", refDst)
	}

	// Let the first migration finish.
	first, err := gate.finish(t)
	if err != nil || first.ReplyID != dstID {
		t.Fatalf("first migration = %+v, %v, want dst=%q", first, err, dstID)
	}

	// After completion, both source and destination are ready again.
	rdDstAfter, err := h.runner.SessionMigrationReadiness(context.Background(), dstID)
	if err != nil || !rdDstAfter.CloneReady || !rdDstAfter.MoveReady {
		t.Fatalf("post-completion readiness(dst) = (%+v, %v), want ready", rdDstAfter, err)
	}
}

func TestExecuteSessionMigrationMoveAbortsWhenTurnStartsBeforeRetirement(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.start()

	src := h.lead(BackendClaude, LeadOptions{Label: "Racing Turn Source"})
	gate := newMigrationGate(t)
	stores.onCopyAttachments = func(_, dst string) error { return gate.pause(dst) }
	dstID := gate.start(t, h, src.ID, wsdashboard.MigrationMove)

	// Send to the source between the checkpoint and step 6 retirement. The
	// Move's source hold defers the turn, but the admitted send changes the
	// turn generation the checkpoint captured.
	h.send(src.ID, "turn racing with move")
	if st := h.state(src.ID); st.Status == StatusRunning {
		t.Fatalf("source started a turn under the migration hold: %+v", st)
	}

	// Release the move; step 6 re-validation inside c.do must abort with BlockTurn.
	_, err := gate.finish(t)
	refusal := assertMigrationRefusal(t, "move aborted by racing turn", err)
	if _, ok := findBlocker(refusal.Blockers, wsdashboard.BlockTurn); !ok {
		t.Fatalf("refusal blockers = %+v, want BlockTurn", refusal.Blockers)
	}

	// Rollback discarded the destination and recorded no redirect.
	if len(stores.discardCalls) != 1 || stores.discardCalls[0].ReplyID != dstID {
		t.Fatalf("DiscardDestination calls = %+v, want [%s]", stores.discardCalls, dstID)
	}
	if _, getErr := h.runner.Get(dstID); !errors.Is(getErr, errUnknown) {
		t.Fatalf("Get(dst) after abort = %v, want errUnknown", getErr)
	}
	if _, ok := h.runner.MailRedirect(src.ID); ok || h.runner.RetiredByMove(src.ID) {
		t.Fatal("aborted move left redirect behind")
	}

	// Releasing the hold kicks the deferred send; its turn runs and completes.
	holder := h.holder(src.ID)
	if got := waitFirstInput(t, h, holder); !strings.Contains(got, "turn racing with move") {
		t.Fatalf("first input after abort = %q, want the deferred send", got)
	}
	h.holders.out(holder,
		stateLine(HarnessRunning),
		initLine("sid-racing-turn", "auto"),
		replyLine("u1", "turn survived move abort"),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(src.ID)
	if st := h.state(src.ID); st.Status != StatusIdle {
		t.Fatalf("source state after turn = %+v, want idle", st)
	}
}

func TestExecuteSessionMigrationValidationAndRefusals(t *testing.T) {
	t.Parallel()

	// 1. Disabled bridge (nil Options.SessionMigration).
	hDisabled := newLeadHarness(t)
	hDisabled.start()
	srcDisabled := hDisabled.lead(BackendClaude, LeadOptions{Label: "Disabled"})
	if _, err := hDisabled.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: srcDisabled.ID,
		Mode:          wsdashboard.MigrationClone,
		TargetRoot:    t.TempDir(),
	}); !errors.Is(err, errSessionMigrationDisabled) {
		t.Fatalf("disabled bridge err = %v, want errSessionMigrationDisabled", err)
	}

	// 2. Enabled bridge validation & readiness refusals.
	stores := &fakeMigrationStores{}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.start()

	src := h.lead(BackendClaude, LeadOptions{Label: "Validation Source"})
	validTarget := t.TempDir()
	missingTarget := filepath.Join(t.TempDir(), "does-not-exist")
	fileTarget := filepath.Join(t.TempDir(), "regular-file")
	if err := os.WriteFile(fileTarget, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Invalid mode -> 400.
	for _, badMode := range []wsdashboard.SessionMigrationMode{"", "copy", "MOVE"} {
		_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
			SourceReplyID: src.ID,
			Mode:          badMode,
			TargetRoot:    validTarget,
		})
		assertHTTPStatus(t, "invalid mode "+string(badMode), err, http.StatusBadRequest)
	}

	// Invalid target roots -> 400.
	for _, tc := range []struct {
		name string
		root string
	}{
		{"empty", ""},
		{"relative", "relative/path"},
		{"unclean_trailing_slash", validTarget + string(os.PathSeparator)},
		{"unclean_dotdot", validTarget + string(os.PathSeparator) + "sub" + string(os.PathSeparator) + ".."},
		{"missing_dir", missingTarget},
		{"not_a_dir", fileTarget},
	} {
		_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
			SourceReplyID: src.ID,
			Mode:          wsdashboard.MigrationClone,
			TargetRoot:    tc.root,
		})
		assertHTTPStatus(t, "target "+tc.name, err, http.StatusBadRequest)
	}

	// Same-root Clone is allowed (covered by dedicated Clone tests); Move
	// refuses a target root equal to the source root.
	_, sameRootErr := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: src.ID,
		Mode:          wsdashboard.MigrationMove,
		TargetRoot:    src.Root,
	})
	assertHTTPStatus(t, "same_as_source move", sameRootErr, http.StatusBadRequest)

	// Unknown / empty source -> 409 MigrationUnknown.
	for _, badSrc := range []string{"", "unknownsrc"} {
		_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
			SourceReplyID: badSrc,
			Mode:          wsdashboard.MigrationClone,
			TargetRoot:    validTarget,
		})
		ref := assertMigrationRefusal(t, "unknown source "+badSrc, err)
		if ref.Ineligible != wsdashboard.MigrationUnknown {
			t.Fatalf("unknown source %q refusal = %+v, want Ineligible=%s", badSrc, ref, wsdashboard.MigrationUnknown)
		}
	}

	// Closed source -> 409 MigrationClosed.
	closedLead := h.lead(BackendClaude, LeadOptions{Label: "Closed"})
	if _, err := h.runner.CloseConversation(closedLead.ID); err != nil {
		t.Fatalf("CloseConversation: %v", err)
	}
	_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: closedLead.ID,
		Mode:          wsdashboard.MigrationClone,
		TargetRoot:    validTarget,
	})
	refClosed := assertMigrationRefusal(t, "closed source", err)
	if refClosed.Ineligible != wsdashboard.MigrationClosed {
		t.Fatalf("closed source refusal = %+v, want Ineligible=%s", refClosed, wsdashboard.MigrationClosed)
	}

	// Move blocked by leased worktree -> 409 BlockWorktree.
	stores.leased = []string{"/tmp/pool-wt-1"}
	_, err = h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: src.ID,
		Mode:          wsdashboard.MigrationMove,
		TargetRoot:    validTarget,
	})
	refWT := assertMigrationRefusal(t, "worktree blocked move", err)
	if !slices.Equal(blockerKinds(refWT.Blockers), []string{wsdashboard.BlockWorktree}) {
		t.Fatalf("worktree refusal = %+v, want [worktree]", refWT)
	}
}

func TestExecuteSessionMigrationSameRootCloneAllowedAndMoveRefused(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{
		boards: map[string]string{}, agendas: map[string]string{}, attachments: map[string][]string{},
	}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.start()
	src, holder := h.runLead("same-root task alpha")
	h.holders.out(holder,
		stateLine(HarnessRunning),
		replyLine("u1", "same-root answer beta"),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(src)
	srcRec := h.record(src)
	stores.mu.Lock()
	stores.boards[src] = "board-same-root"
	stores.agendas[srcRec.WSKey] = `{"topic":"same-root"}`
	stores.attachments[src] = []string{"same.png"}
	stores.mu.Unlock()

	_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: srcRec.Root,
	})
	assertHTTPStatus(t, "same-root synchronous move", err, http.StatusBadRequest)
	if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
		t.Fatal("same-root Move refusal disturbed the source")
	}
	if calls := stores.recordedCalls(); len(calls) != 0 {
		t.Fatalf("same-root Move refusal ran store copies: %v", calls)
	}

	res, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: src, Mode: wsdashboard.MigrationClone, TargetRoot: srcRec.Root,
	})
	if err != nil {
		t.Fatalf("same-root synchronous clone: %v", err)
	}
	if res.ReplyID == "" || res.ReplyID == src || res.Root != srcRec.Root ||
		res.Mode != wsdashboard.MigrationClone || res.SourceRetired {
		t.Fatalf("same-root Clone result = %+v", res)
	}
	if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
		t.Fatal("same-root Clone disturbed the source")
	}
	dstRec := h.record(res.ReplyID)
	if dstRec.Root != srcRec.Root || dstRec.MigrationNotice == nil ||
		dstRec.MigrationNotice.Mode != string(wsdashboard.MigrationClone) || dstRec.MigrationNotice.SourceReplyID != src {
		t.Fatalf("same-root Clone destination = %+v", dstRec)
	}
	stores.mu.Lock()
	if stores.agendas[dstRec.WSKey] != `{"topic":"same-root"}` || stores.boards[res.ReplyID] != "board-same-root" ||
		len(stores.attachments[res.ReplyID]) != 1 || stores.attachments[res.ReplyID][0] != "same.png" {
		t.Fatalf("same-root Clone stores = agenda %q board %q attachments %v",
			stores.agendas[dstRec.WSKey], stores.boards[res.ReplyID], stores.attachments[res.ReplyID])
	}
	transfers := len(stores.transferCalls)
	stores.mu.Unlock()
	if transfers != 0 {
		t.Fatalf("same-root Clone transferred mail %d times", transfers)
	}
}

// TestExecuteSessionMigrationMoveRejectsPreRouterDrift toggles the source mode
// through the public setter while the synchronous Move is paused in the fold or
// store copy. It must refuse through the existing transition refusal, roll
// back the destination, and preserve the source and accepted toggle.
func TestExecuteSessionMigrationMoveRejectsPreRouterDrift(t *testing.T) {
	for _, stage := range []string{"fold", "copy"} {
		for _, enabled := range []bool{false, true} {
			name := stage + "/off"
			if enabled {
				name = stage + "/on"
			}
			t.Run(name, func(t *testing.T) {
				stores := &fakeMigrationStores{
					agendas: map[string]string{}, boards: map[string]string{},
					attachments: map[string][]string{}, mailQueues: map[string][]string{},
				}
				h, pool, _ := newMigrationJobFixture(t, stores, nil)
				src, _ := settleMigrationLeadWithPreRouter(t, h, enabled, "pre-freeze task alpha", "pre-freeze answer beta")
				var dstID string
				stores.mu.Lock()
				stores.onCopyWhiteboard = func(_, dst MigrationSessionRef) error {
					dstID = dst.ReplyID
					return nil
				}
				if stage == "copy" {
					stores.onCopyAttachments = func(_, _ string) error {
						_, err := h.runner.SetUserMessagePreRouter(src, !enabled)
						return err
					}
				}
				stores.mu.Unlock()

				type outcome struct {
					res wsdashboard.SessionMigrationResult
					err error
				}
				ch := make(chan outcome, 1)
				go func() {
					res, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
						SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
					})
					ch <- outcome{res: res, err: err}
				}()
				awaitSummaryRequest(t, pool)
				if stage == "fold" {
					if _, err := h.runner.SetUserMessagePreRouter(src, !enabled); err != nil {
						t.Fatalf("toggle source pre-router during fold: %v", err)
					}
				}
				releaseSummaryPool(pool)
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				var out outcome
				select {
				case out = <-ch:
				case <-ctx.Done():
					t.Fatal("synchronous Move did not finish after mode drift")
				}
				refusal := assertMigrationRefusal(t, "Move mode drift", out.err)
				if !slices.Equal(blockerKinds(refusal.Blockers), []string{wsdashboard.BlockTransition}) {
					t.Fatalf("mode-drift blockers = %+v, want BlockTransition", refusal.Blockers)
				}
				if dstID == "" {
					t.Fatal("destination reply-id was never captured before rollback")
				}
				assertNoMigrationDestination(t, h, dstID)
				assertRefusedMoveRollbackStores(t, stores, dstID)
				assertRefusedMoveSourceUsable(t, h, src, !enabled)
			})
		}
	}
}

func TestUserMessagePreRouterMigrationPreservesMode(t *testing.T) {
	for _, mode := range []wsdashboard.SessionMigrationMode{wsdashboard.MigrationClone, wsdashboard.MigrationMove} {
		for _, enabled := range []bool{false, true} {
			name := string(mode) + "/off"
			if enabled {
				name = string(mode) + "/on"
			}
			t.Run(name, func(t *testing.T) {
				stores := &fakeMigrationStores{
					boards:      map[string]string{},
					agendas:     map[string]string{},
					attachments: map[string][]string{},
					mailQueues:  map[string][]string{},
				}
				h := newLeadHarness(t)
				h.opts.SessionMigration = stores
				h.start()
				src := h.lead(BackendClaude, LeadOptions{UserMessagePreRouter: enabled})
				if rec := h.record(src.ID); rec.UserMessagePreRouter != enabled {
					t.Fatalf("source pre-router = %v, want %v", rec.UserMessagePreRouter, enabled)
				}
				res, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
					SourceReplyID: src.ID,
					Mode:          mode,
					TargetRoot:    t.TempDir(),
				})
				if err != nil {
					t.Fatalf("ExecuteSessionMigration(%s): %v", mode, err)
				}
				dst := h.record(res.ReplyID)
				if dst.UserMessagePreRouter != enabled {
					t.Fatalf("destination Record pre-router = %v, want %v", dst.UserMessagePreRouter, enabled)
				}
				dstState := h.state(res.ReplyID)
				if dstState.UserMessagePreRouter != enabled {
					t.Fatalf("destination State pre-router = %v, want %v", dstState.UserMessagePreRouter, enabled)
				}
				meta, ok := h.runner.SessionMeta(res.ReplyID)
				if !ok || meta.UserMessagePreRouter != enabled {
					t.Fatalf("destination SessionMeta = %+v (ok=%v), want pre-router %v", meta, ok, enabled)
				}
				if enabled && (dstState.UserMessagePreRouterRev <= 0 || meta.UserMessagePreRouterRev <= 0) {
					t.Fatalf("destination pre-router rev not seeded: state=%d meta=%d", dstState.UserMessagePreRouterRev, meta.UserMessagePreRouterRev)
				}
			})
		}
	}
}
