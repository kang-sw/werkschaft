package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeMailReceipt struct {
	src, dst string
	position int
	// The batch is private until receipt publication. A reverse sweep
	// returns it to the source while preserving the replay guard.
	batch    []string
	reversed bool
}

type fakeTransferCall struct {
	opID    string
	src     string
	dst     string
	claimed []string
}

type fakeMigrationStores struct {
	mu           sync.Mutex
	leased       []string
	leasedErr    error
	leasedCalls  int
	lastRoot     string
	lastKeys     []string
	discardCalls []MigrationSessionRef

	calls              []string
	boards             map[string]string
	agendas            map[string]string
	attachments        map[string][]string
	mailQueues         map[string][]string
	transferCalls      []fakeTransferCall
	mailReceipts       map[string]fakeMailReceipt
	moveFences         map[[2]string]bool
	onCheckMoveMail    func(src string, claimed int) error
	onReserveMoveMail  func(op, src, dst string, claimed int) error
	onFenceMoveMail    func(op, recipient string) error
	onReleaseMoveMail  func(op, recipient string) error
	copyAgendaErr      error
	copyWhiteboardErr  error
	copyAttachmentsErr error
	transferMailErr    error
	discardErr         error
	onCopyAgenda       func(srcKey, dstKey string) error
	onCopyWhiteboard   func(src, dst MigrationSessionRef) error
	onCopyAttachments  func(srcReplyID, dstReplyID string) error
	onClearMailReceipt func(string) error
	onTransferMail     func(srcReplyID, dstReplyID string, claimed []string) error
	onDiscardDest      func(dst MigrationSessionRef) error
}

func (f *fakeMigrationStores) recordedCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeMigrationStores) queueOf(replyID string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.mailQueues[replyID])
}

func (f *fakeMigrationStores) LeasedWorktrees(ctx context.Context, root string, keys []string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.leasedCalls++
	f.lastRoot = root
	f.lastKeys = slices.Clone(keys)
	if f.leasedErr != nil {
		return nil, f.leasedErr
	}
	return slices.Clone(f.leased), nil
}

func (f *fakeMigrationStores) CopyWhiteboard(ctx context.Context, src, dst MigrationSessionRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	f.calls = append(f.calls, "CopyWhiteboard")
	hook := f.onCopyWhiteboard
	err := f.copyWhiteboardErr
	f.mu.Unlock()
	if hook != nil {
		if hErr := hook(src, dst); hErr != nil {
			return hErr
		}
	}
	if err != nil {
		return err
	}
	f.mu.Lock()
	if f.boards != nil {
		if b, ok := f.boards[src.ReplyID]; ok {
			if stage := CloneStageFromContext(ctx); stage != nil {
				f.mu.Unlock()
				return stage.Write("board", func(w io.Writer) error { return json.NewEncoder(w).Encode(b) })
			}
			f.boards[dst.ReplyID] = b
		}
	}
	f.mu.Unlock()
	return nil
}

func (f *fakeMigrationStores) CopyAttachments(ctx context.Context, srcReplyID, dstReplyID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	f.calls = append(f.calls, "CopyAttachments")
	hook := f.onCopyAttachments
	err := f.copyAttachmentsErr
	f.mu.Unlock()
	if hook != nil {
		if hErr := hook(srcReplyID, dstReplyID); hErr != nil {
			return hErr
		}
	}
	if err != nil {
		return err
	}
	f.mu.Lock()
	if f.attachments != nil {
		if a, ok := f.attachments[srcReplyID]; ok {
			if stage := CloneStageFromContext(ctx); stage != nil {
				f.mu.Unlock()
				return stage.Write("attachments", func(w io.Writer) error { return json.NewEncoder(w).Encode(a) })
			}
			f.attachments[dstReplyID] = slices.Clone(a)
		}
	}
	f.mu.Unlock()
	return nil
}

func (f *fakeMigrationStores) CopyAgenda(ctx context.Context, srcKey, dstKey string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	f.calls = append(f.calls, "CopyAgenda")
	hook := f.onCopyAgenda
	err := f.copyAgendaErr
	f.mu.Unlock()
	if hook != nil {
		if hErr := hook(srcKey, dstKey); hErr != nil {
			return hErr
		}
	}
	if err != nil {
		return err
	}
	f.mu.Lock()
	if f.agendas != nil {
		if ag, ok := f.agendas[srcKey]; ok {
			if stage := CloneStageFromContext(ctx); stage != nil {
				f.mu.Unlock()
				return stage.Write("agenda", func(w io.Writer) error { return json.NewEncoder(w).Encode(ag) })
			}
			f.agendas[dstKey] = ag
		}
	}
	f.mu.Unlock()
	return nil
}

func (f *fakeMigrationStores) PublishCloneStores(ctx context.Context, dst MigrationSessionRef) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return CloneStageFromContext(ctx).Install(dst, func(name, path string) error {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if name == "attachments" {
			var files []string
			if err := json.Unmarshal(raw, &files); err != nil {
				return err
			}
			f.attachments[dst.ReplyID] = files
			return nil
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		if name == "agenda" {
			f.agendas[dst.WSKey] = value
		} else {
			f.boards[dst.ReplyID] = value
		}
		return nil
	})
}

func (f *fakeMigrationStores) CheckMoveMail(ctx context.Context, src string, claimed int) error {
	f.mu.Lock()
	hook := f.onCheckMoveMail
	n := claimed + len(f.mailQueues[src])
	f.mu.Unlock()
	if hook != nil {
		return hook(src, claimed)
	}
	if n > 200 {
		return ErrMoveMailCapacity
	}
	return ctx.Err()
}

func (f *fakeMigrationStores) ReserveMoveMail(ctx context.Context, op, src, dst string, claimed int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	hook := f.onReserveMoveMail
	f.mu.Unlock()
	if hook != nil {
		if err := hook(op, src, dst, claimed); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	receipt, replay := f.mailReceipts[op]
	if replay {
		if receipt.src != src || receipt.dst != dst {
			return errors.New("mail receipt mismatch")
		}
		claimed = 0
	}
	if claimed+len(receipt.batch)+len(f.mailQueues[src])+len(f.mailQueues[dst]) > 200 {
		return ErrMoveMailCapacity
	}
	f.fenceMoveLocked(op, dst)
	return nil
}

func (f *fakeMigrationStores) fenceMoveLocked(op, recipient string) {
	if f.moveFences == nil {
		f.moveFences = make(map[[2]string]bool)
	}
	f.moveFences[[2]string{op, recipient}] = true
}

func (f *fakeMigrationStores) moveFenced(op, recipient string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.moveFences[[2]string{op, recipient}]
}

func (f *fakeMigrationStores) FenceMoveMail(op, recipient string) error {
	f.mu.Lock()
	hook := f.onFenceMoveMail
	f.mu.Unlock()
	if hook != nil {
		if err := hook(op, recipient); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fenceMoveLocked(op, recipient)
	return nil
}

func (f *fakeMigrationStores) ReleaseMoveMail(op, recipient string) error {
	f.mu.Lock()
	hook := f.onReleaseMoveMail
	f.mu.Unlock()
	if hook != nil {
		if err := hook(op, recipient); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.moveFences, [2]string{op, recipient})
	return nil
}

func (f *fakeMigrationStores) TransferMail(ctx context.Context, opID, srcReplyID, dstReplyID string, claimed []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	f.calls = append(f.calls, "TransferMail:"+srcReplyID+"->"+dstReplyID)
	f.transferCalls = append(f.transferCalls, fakeTransferCall{
		opID:    opID,
		src:     srcReplyID,
		dst:     dstReplyID,
		claimed: slices.Clone(claimed),
	})
	hook := f.onTransferMail
	err := f.transferMailErr
	f.mu.Unlock()
	if hook != nil {
		if hErr := hook(srcReplyID, dstReplyID, slices.Clone(claimed)); hErr != nil {
			return hErr
		}
	}
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.mailQueues == nil {
		f.mailQueues = map[string][]string{}
	}
	if opID == "" {
		op := migrationOperationID(dstReplyID, srcReplyID)
		receipt, ok := f.mailReceipts[op]
		if ok {
			if receipt.src != dstReplyID || receipt.dst != srcReplyID {
				return errors.New("rollback receipt mismatch")
			}
			claimed = receipt.batch
			receipt.batch, receipt.position, receipt.reversed = nil, 0, true
			f.mailReceipts[op] = receipt
		}
		back := slices.Concat(claimed, f.mailQueues[srcReplyID])
		f.mailQueues[dstReplyID] = slices.Concat(back, f.mailQueues[dstReplyID])
		delete(f.mailQueues, srcReplyID)
		return nil
	}
	receipt, replay := f.mailReceipts[opID]
	if replay {
		if receipt.src != srcReplyID || receipt.dst != dstReplyID {
			return errors.New("mail receipt mismatch")
		}
		claimed = nil
	}
	dst := slices.Concat(receipt.batch, f.mailQueues[dstReplyID])
	moved := slices.Concat(claimed, f.mailQueues[srcReplyID])
	if len(dst)+len(moved) > 200 {
		return ErrMoveMailCapacity
	}
	if len(dst)+len(moved) == 0 && !replay && !f.moveFences[[2]string{opID, dstReplyID}] {
		return nil
	}
	pos := min(receipt.position, len(dst))
	if f.mailReceipts == nil {
		f.mailReceipts = make(map[string]fakeMailReceipt)
	}
	f.mailReceipts[opID] = fakeMailReceipt{
		src: srcReplyID, dst: dstReplyID, position: pos + len(moved),
		batch: slices.Insert(dst, pos, moved...),
	}
	delete(f.mailQueues, srcReplyID)
	delete(f.mailQueues, dstReplyID)
	return nil
}

func (f *fakeMigrationStores) MailReceiptIDs(ctx context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for id := range f.mailReceipts {
		ids = append(ids, id)
	}
	return ids, ctx.Err()
}

func (f *fakeMigrationStores) ClearMailReceipt(ctx context.Context, opID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	hook := f.onClearMailReceipt
	f.mu.Unlock()
	if hook != nil {
		if err := hook(opID); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if receipt, ok := f.mailReceipts[opID]; ok && !receipt.reversed {
		dst := slices.Concat(receipt.batch, f.mailQueues[receipt.dst])
		pos := min(receipt.position, len(dst))
		f.mailQueues[receipt.dst] = slices.Insert(dst, pos, f.mailQueues[receipt.src]...)
		delete(f.mailQueues, receipt.src)
	}
	delete(f.mailReceipts, opID)
	return nil
}

func (f *fakeMigrationStores) DiscardDestination(ctx context.Context, dst MigrationSessionRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	f.calls = append(f.calls, "DiscardDestination")
	f.discardCalls = append(f.discardCalls, dst)
	hook := f.onDiscardDest
	err := f.discardErr
	if f.boards != nil {
		delete(f.boards, dst.ReplyID)
	}
	if f.attachments != nil {
		delete(f.attachments, dst.ReplyID)
	}
	if f.agendas != nil {
		delete(f.agendas, dst.WSKey)
	}
	f.mu.Unlock()
	if hook != nil {
		if hErr := hook(dst); hErr != nil {
			return hErr
		}
	}
	return err
}

func blockerKinds(bs []wsdashboard.SessionMigrationBlocker) []string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = b.Kind
	}
	return out
}

func findBlocker(bs []wsdashboard.SessionMigrationBlocker, kind string) (wsdashboard.SessionMigrationBlocker, bool) {
	for _, b := range bs {
		if b.Kind == kind {
			return b, true
		}
	}
	return wsdashboard.SessionMigrationBlocker{}, false
}

func TestSessionMigrationReadinessDisabledBridge(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.start()
	st := h.lead(BackendClaude, LeadOptions{Label: "alpha"})

	if _, err := h.runner.SessionMigrationReadiness(context.Background(), st.ID); err == nil {
		t.Fatal("SessionMigrationReadiness with nil Options.SessionMigration returned nil error")
	}
}

func TestSessionMigrationReadinessEligibilityCodes(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{}
	cardBoundID := ""
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.opts.CardBound = func(id string) bool { return cardBoundID != "" && id == cardBoundID }
	h.opts.SessionAddressContext = func(replyID, root, label string) (string, string, string) {
		if label != "" {
			return root, "main", label
		}
		return root, "main", ""
	}
	h.start()

	// 1. Unknown id -> MigrationUnknown, nil error.
	got, err := h.runner.SessionMigrationReadiness(context.Background(), "nonexistent-reply")
	if err != nil {
		t.Fatalf("unknown readiness err = %v", err)
	}
	if got.Eligible || got.CloneReady || got.MoveReady || got.Ineligible != wsdashboard.MigrationUnknown {
		t.Fatalf("unknown readiness = %+v, want ineligible=%s", got, wsdashboard.MigrationUnknown)
	}

	// 2. Eligible idle/asleep hosted lead (no process started yet).
	lead := h.lead(BackendClaude, LeadOptions{Label: "Source Lead"})
	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("eligible asleep lead readiness err = %v", err)
	}
	if !got.Eligible || !got.CloneReady || !got.MoveReady || got.Ineligible != "" {
		t.Fatalf("asleep lead readiness = %+v, want eligible+clone+move ready", got)
	}
	if got.SourceRoot != lead.Root || got.Label != "Source Lead" {
		t.Fatalf("readiness metadata = root=%q label=%q, want root=%q label=%q", got.SourceRoot, got.Label, lead.Root, "Source Lead")
	}

	// 3. Closed lead -> MigrationClosed.
	closedLead := h.lead(BackendClaude, LeadOptions{Label: "Closed Lead"})
	if _, err := h.runner.CloseConversation(closedLead.ID); err != nil {
		t.Fatalf("CloseConversation: %v", err)
	}
	got, err = h.runner.SessionMigrationReadiness(context.Background(), closedLead.ID)
	if err != nil {
		t.Fatalf("closed readiness err = %v", err)
	}
	if got.Eligible || got.Ineligible != wsdashboard.MigrationClosed || got.SourceRoot != closedLead.Root {
		t.Fatalf("closed readiness = %+v, want ineligible=%s root=%q", got, wsdashboard.MigrationClosed, closedLead.Root)
	}

	// 4. Retired by Move -> MigrationRetired (both for closed record and purged redirect-only id).
	dstLead := h.lead(BackendClaude, LeadOptions{Label: "Target Lead"})
	if err := h.runner.recordSessionRedirect(closedLead.ID, dstLead.ID, time.Now()); err != nil {
		t.Fatalf("recordSessionRedirect: %v", err)
	}
	got, err = h.runner.SessionMigrationReadiness(context.Background(), closedLead.ID)
	if err != nil {
		t.Fatalf("retired readiness err = %v", err)
	}
	if got.Eligible || got.Ineligible != wsdashboard.MigrationRetired {
		t.Fatalf("retired readiness = %+v, want ineligible=%s", got, wsdashboard.MigrationRetired)
	}
	if err := h.runner.recordSessionRedirect("purgedsrc", dstLead.ID, time.Now()); err != nil {
		t.Fatalf("recordSessionRedirect(purged): %v", err)
	}
	got, err = h.runner.SessionMigrationReadiness(context.Background(), "purgedsrc")
	if err != nil {
		t.Fatalf("purged retired readiness err = %v", err)
	}
	if got.Eligible || got.Ineligible != wsdashboard.MigrationRetired {
		t.Fatalf("purged retired readiness = %+v, want ineligible=%s", got, wsdashboard.MigrationRetired)
	}

	// 5. Child (Parent != nil) and card-bound subordinate lead -> MigrationChild.
	childLead := h.lead(BackendClaude, LeadOptions{Label: "Child Marker"})
	childConv := h.runner.resident(childLead.ID)
	childConv.do(func() {
		childConv.mu.Lock()
		childConv.rec.Parent = &ParentRef{Kind: ParentLead, ReplyID: lead.ID}
		childConv.mu.Unlock()
	})
	got, err = h.runner.SessionMigrationReadiness(context.Background(), childLead.ID)
	if err != nil {
		t.Fatalf("child readiness err = %v", err)
	}
	if got.Eligible || got.Ineligible != wsdashboard.MigrationChild {
		t.Fatalf("child readiness = %+v, want ineligible=%s", got, wsdashboard.MigrationChild)
	}

	cardLead := h.lead(BackendClaude, LeadOptions{Label: "Card Bound"})
	cardBoundID = cardLead.ID
	got, err = h.runner.SessionMigrationReadiness(context.Background(), cardLead.ID)
	if err != nil {
		t.Fatalf("card-bound readiness err = %v", err)
	}
	if got.Eligible || got.Ineligible != wsdashboard.MigrationChild {
		t.Fatalf("card-bound readiness = %+v, want ineligible=%s", got, wsdashboard.MigrationChild)
	}
	cardBoundID = ""

	// 6. Companion, mini-assistant, and web-research-only -> MigrationCompanion.
	for _, tc := range []struct {
		name   string
		mutate func(*Record)
	}{
		{"companion_role", func(rec *Record) { rec.CompanionRole = "companion-work" }},
		{"mini_owner", func(rec *Record) { rec.MiniOwnerReplyID = lead.ID }},
		{"web_research", func(rec *Record) { rec.WebResearchOnly = true }},
	} {
		comp := h.lead(BackendClaude, LeadOptions{Label: tc.name})
		cc := h.runner.resident(comp.ID)
		cc.do(func() {
			cc.mu.Lock()
			tc.mutate(&cc.rec)
			cc.mu.Unlock()
		})
		got, err = h.runner.SessionMigrationReadiness(context.Background(), comp.ID)
		if err != nil {
			t.Fatalf("%s readiness err = %v", tc.name, err)
		}
		if got.Eligible || got.Ineligible != wsdashboard.MigrationCompanion {
			t.Fatalf("%s readiness = %+v, want ineligible=%s", tc.name, got, wsdashboard.MigrationCompanion)
		}
	}

	// 7. Non-lead and foreign (terminal-owned) sessions -> MigrationNotHosted.
	nonLead := h.lead(BackendClaude, LeadOptions{Label: "NonLead"})
	nlc := h.runner.resident(nonLead.ID)
	nlc.do(func() {
		nlc.mu.Lock()
		nlc.rec.Lead = false
		nlc.mu.Unlock()
	})
	got, err = h.runner.SessionMigrationReadiness(context.Background(), nonLead.ID)
	if err != nil {
		t.Fatalf("non-lead readiness err = %v", err)
	}
	if got.Eligible || got.Ineligible != wsdashboard.MigrationNotHosted {
		t.Fatalf("non-lead readiness = %+v, want ineligible=%s", got, wsdashboard.MigrationNotHosted)
	}

	foreignLead := h.lead(BackendClaude, LeadOptions{Label: "Foreign"})
	fc := h.runner.resident(foreignLead.ID)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var foreignGot wsdashboard.SessionMigrationReadiness
	var foreignErr error
	if !fc.do(func() {
		fc.foreignRow.Store(true)
		defer fc.foreignRow.Store(false)
		foreignGot, foreignErr = h.runner.SessionMigrationReadiness(ctx, foreignLead.ID)
	}) {
		t.Fatal("foreign readiness: conversation loop ended before callback ran")
	}
	if foreignErr != nil {
		t.Fatalf("foreign readiness err = %v", foreignErr)
	}
	if foreignGot.Eligible || foreignGot.Ineligible != wsdashboard.MigrationNotHosted {
		t.Fatalf("foreign readiness = %+v, want ineligible=%s", foreignGot, wsdashboard.MigrationNotHosted)
	}
}

func TestSessionMigrationReadinessCloneBlockersAndIdleProcess(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.start()

	// Start a live process and run one turn so the process is running but idle.
	id, holder := h.runLead("hello idle")
	// While turn is open, BlockTurn blocks both Clone and Move.
	got, err := h.runner.SessionMigrationReadiness(context.Background(), id)
	if err != nil {
		t.Fatalf("open-turn readiness err = %v", err)
	}
	if !got.Eligible || got.CloneReady || got.MoveReady {
		t.Fatalf("open-turn readiness = %+v, want eligible with clone/move blocked", got)
	}
	if !slices.Equal(blockerKinds(got.CloneBlockers), []string{wsdashboard.BlockTurn}) {
		t.Fatalf("open-turn CloneBlockers = %+v, want [turn]", got.CloneBlockers)
	}

	// Finish turn: running idle process must NOT block Clone or Move.
	h.holders.out(holder, stateLine(HarnessRunning), initLine("sid-idle", "auto"), replyLine("u1", "done"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	got, err = h.runner.SessionMigrationReadiness(context.Background(), id)
	if err != nil {
		t.Fatalf("idle running process readiness err = %v", err)
	}
	if !got.Eligible || !got.CloneReady || !got.MoveReady {
		t.Fatalf("idle running process readiness = %+v, want ready for clone and move", got)
	}

	// Completed unconsumed PendingCompaction must NOT trigger BlockCompacting.
	c := h.runner.resident(id)
	c.do(func() {
		c.mu.Lock()
		c.rec.PendingCompaction = &PendingCompaction{Note: "carried note", RestoreBundle: true, Stage: compactStageCompleted}
		c.mu.Unlock()
	})
	got, err = h.runner.SessionMigrationReadiness(context.Background(), id)
	if err != nil {
		t.Fatalf("completed pending compaction err = %v", err)
	}
	if !got.CloneReady || !got.MoveReady {
		t.Fatalf("completed PendingCompaction blocked readiness: %+v", got)
	}
	c.do(func() {
		c.mu.Lock()
		c.rec.PendingCompaction = nil
		c.mu.Unlock()
	})

	// Loop-owned compactPending blocks Clone & Move with BlockCompacting.
	c.do(func() { c.compactPending = &compactRequest{} })
	got, err = h.runner.SessionMigrationReadiness(context.Background(), id)
	if err != nil {
		t.Fatalf("compacting readiness err = %v", err)
	}
	if got.CloneReady || got.MoveReady || !slices.Equal(blockerKinds(got.CloneBlockers), []string{wsdashboard.BlockCompacting}) {
		t.Fatalf("compacting readiness = %+v, want [compacting]", got)
	}
	c.do(func() { c.compactPending = nil })

	// beginSessionMigration blocks external preflight with BlockTransition, while
	// migrationReadinessExcludingSelf ignores self migration.
	if !h.runner.beginSessionMigration(id) {
		t.Fatal("beginSessionMigration returned false")
	}
	if h.runner.beginSessionMigration(id) {
		t.Fatal("duplicate beginSessionMigration succeeded")
	}
	got, err = h.runner.SessionMigrationReadiness(context.Background(), id)
	if err != nil {
		t.Fatalf("migrating readiness err = %v", err)
	}
	if got.CloneReady || !slices.Equal(blockerKinds(got.CloneBlockers), []string{wsdashboard.BlockTransition}) {
		t.Fatalf("migrating readiness = %+v, want [transition]", got)
	}
	selfGot, err := h.runner.migrationReadinessExcludingSelf(context.Background(), id)
	if err != nil {
		t.Fatalf("migrationReadinessExcludingSelf err = %v", err)
	}
	if !selfGot.CloneReady || !selfGot.MoveReady {
		t.Fatalf("migrationReadinessExcludingSelf = %+v, want ready", selfGot)
	}
	h.runner.endSessionMigration(id)
}

func TestSessionMigrationReadinessMoveBlockersAndOrdering(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.start()

	lead := h.lead(BackendClaude, LeadOptions{Label: "Move Source"})
	c := h.runner.resident(lead.ID)
	srcRec := c.record()

	// Transferable rec.Mail alone must NOT block Move.
	c.do(func() {
		c.mu.Lock()
		c.rec.Mail = []string{"hello from peer"}
		c.mu.Unlock()
	})
	got, err := h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("transferable mail readiness err = %v", err)
	}
	if !got.CloneReady || !got.MoveReady {
		t.Fatalf("transferable rec.Mail blocked Move: %+v", got)
	}

	// Approvals block Move only (Clone stays ready).
	c.do(func() {
		c.mu.Lock()
		c.approvals = []ApprovalRequest{{ID: "req-1", Tool: "Bash"}, {ID: "req-2", Tool: ""}}
		c.mu.Unlock()
	})
	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("approvals readiness err = %v", err)
	}
	if !got.CloneReady || got.MoveReady {
		t.Fatalf("approvals readiness = %+v, want clone=true move=false", got)
	}
	if b, ok := findBlocker(got.MoveBlockers, wsdashboard.BlockApprovals); !ok || b.Count != 2 || !slices.Equal(b.Items, []string{"Bash", "req-2"}) {
		t.Fatalf("approvals blocker = %+v (ok=%v)", b, ok)
	}
	c.do(func() {
		c.mu.Lock()
		c.approvals = nil
		c.mu.Unlock()
	})

	// Mail in flight (Queued, Reports, active collection hold) blocks Move only.
	c.do(func() {
		c.mu.Lock()
		c.rec.Queued = []QueuedInput{{Text: "pending"}}
		c.mu.Unlock()
	})
	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("queued mail readiness err = %v", err)
	}
	if !got.CloneReady || got.MoveReady || !slices.Equal(blockerKinds(got.MoveBlockers), []string{wsdashboard.BlockMail}) {
		t.Fatalf("queued input readiness = %+v, want MoveBlockers=[mail]", got)
	}
	c.do(func() {
		c.mu.Lock()
		c.rec.Queued = nil
		c.mu.Unlock()
	})

	// Active collection hold also triggers BlockMail.
	coll := h.runner.newSpawnCollection(ParentRef{Kind: ParentLead, ReplyID: lead.ID}, CollectionTurnDone, 0)
	coll.members = []*collectionMember{{group: coll, id: "m1"}}
	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("collection hold readiness err = %v", err)
	}
	if !got.CloneReady || got.MoveReady || !slices.Equal(blockerKinds(got.MoveBlockers), []string{wsdashboard.BlockMail}) {
		t.Fatalf("collection hold readiness = %+v, want MoveBlockers=[mail]", got)
	}
	h.runner.collectionMu.Lock()
	delete(h.runner.collections, coll.id)
	h.runner.collectionMu.Unlock()

	// Active child blocks Move with sorted reply-ids; closed child does not block
	// Move (though its WSKey is still forwarded to LeasedWorktrees).
	openChild := h.lead(BackendClaude, LeadOptions{Label: "open-child"})
	closedChild := h.lead(BackendClaude, LeadOptions{Label: "closed-child"})
	openChildRec := h.runner.resident(openChild.ID).record()
	closedChildRec := h.runner.resident(closedChild.ID).record()
	h.runner.mu.Lock()
	h.runner.ensureChildrenIndexLocked()
	h.runner.indexChildEdgeLocked(&ParentRef{Kind: ParentLead, ReplyID: lead.ID}, openChild.ID)
	h.runner.indexChildEdgeLocked(&ParentRef{Kind: ParentLead, ReplyID: lead.ID}, closedChild.ID)
	h.runner.mu.Unlock()
	if _, err := h.runner.CloseConversation(closedChild.ID); err != nil {
		t.Fatalf("CloseConversation(closedChild): %v", err)
	}

	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("children readiness err = %v", err)
	}
	if !got.CloneReady || got.MoveReady {
		t.Fatalf("children readiness = %+v, want clone=true move=false", got)
	}
	if b, ok := findBlocker(got.MoveBlockers, wsdashboard.BlockChildren); !ok || b.Count != 1 || !slices.Equal(b.Items, []string{openChild.ID}) {
		t.Fatalf("children blocker = %+v, want [%s]", b, openChild.ID)
	}

	// Verify LeasedWorktrees received keys for source + both open and closed descendants.
	stores.mu.Lock()
	gotKeys := slices.Clone(stores.lastKeys)
	gotRoot := stores.lastRoot
	stores.mu.Unlock()
	if gotRoot != srcRec.Root {
		t.Fatalf("LeasedWorktrees root = %q, want %q", gotRoot, srcRec.Root)
	}
	for _, wantKey := range []string{srcRec.WSKey, openChildRec.WSKey, closedChildRec.WSKey} {
		if !slices.Contains(gotKeys, wantKey) {
			t.Fatalf("LeasedWorktrees keys = %v, missing %q", gotKeys, wantKey)
		}
	}

	// Live agent exec job on descendant blocks Move with exact count.
	split := &fakeSplitExecJobs{
		fakeExecJobs: newFakeExecJobs(),
		agentCounts:  map[string]int{openChild.ID: 2},
		userCounts:   map[string]int{},
	}
	split.set(openChild.ID, 2)
	h.runner.BindExecJobs(split)
	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("agent exec readiness err = %v", err)
	}
	if b, ok := findBlocker(got.MoveBlockers, wsdashboard.BlockExec); !ok || b.Count != 2 {
		t.Fatalf("agent exec blocker = %+v, want count=2", b)
	}

	// Live user exec job on self + agent job on child: exact sum, no double-count.
	split.mu.Lock()
	split.userCounts[lead.ID] = 3
	split.counts[lead.ID] = 3
	split.mu.Unlock()
	h.runner.ExecJobsChanged()
	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("user+agent exec readiness err = %v", err)
	}
	if b, ok := findBlocker(got.MoveBlockers, wsdashboard.BlockExec); !ok || b.Count != 5 {
		t.Fatalf("user+agent exec blocker = %+v, want count=5", b)
	}

	// User-only exec job (without agent job) also blocks Move.
	split.mu.Lock()
	delete(split.agentCounts, openChild.ID)
	delete(split.counts, openChild.ID)
	split.counts[lead.ID] = 1
	split.userCounts[lead.ID] = 1
	split.mu.Unlock()
	h.runner.ExecJobsChanged()
	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("user-only exec readiness err = %v", err)
	}
	if b, ok := findBlocker(got.MoveBlockers, wsdashboard.BlockExec); !ok || b.Count != 1 {
		t.Fatalf("user-only exec blocker = %+v, want count=1", b)
	}

	// Worktree leases reported by SessionMigrationStores block Move with sorted items.
	stores.mu.Lock()
	stores.leased = []string{"/tmp/wt-b", "/tmp/wt-a"}
	stores.mu.Unlock()
	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("worktree readiness err = %v", err)
	}
	if b, ok := findBlocker(got.MoveBlockers, wsdashboard.BlockWorktree); !ok || b.Count != 2 || !slices.Equal(b.Items, []string{"/tmp/wt-a", "/tmp/wt-b"}) {
		t.Fatalf("worktree blocker = %+v, want sorted [/tmp/wt-a /tmp/wt-b]", b)
	}

	// Trigger ALL 10 blocker kinds at once and verify canonical declaration order + uniqueness.
	h.runner.exec.deferred.Store(true)
	h.runner.exec.bound.Store(false)
	h.runner.beginSessionMigration(lead.ID)
	c.do(func() {
		c.mu.Lock()
		c.turn = true
		c.cmpActive = true
		c.holding = true
		c.approvals = []ApprovalRequest{{ID: "req-all", Tool: "Edit"}}
		c.rec.Queued = []QueuedInput{{Text: "q"}}
		c.rec.Reports = []string{"rep"}
		c.mu.Unlock()
		c.compactPending = &compactRequest{}
		c.replaying = true
	})
	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("all-blockers readiness err = %v", err)
	}
	wantClone := []string{
		wsdashboard.BlockTurn,
		wsdashboard.BlockCompacting,
		wsdashboard.BlockHolding,
		wsdashboard.BlockTransition,
	}
	wantMove := []string{
		wsdashboard.BlockTurn,
		wsdashboard.BlockCompacting,
		wsdashboard.BlockHolding,
		wsdashboard.BlockTransition,
		wsdashboard.BlockApprovals,
		wsdashboard.BlockMail,
		wsdashboard.BlockChildren,
		wsdashboard.BlockExec,
		wsdashboard.BlockExecUnbound,
		wsdashboard.BlockWorktree,
	}
	if !slices.Equal(blockerKinds(got.CloneBlockers), wantClone) {
		t.Fatalf("CloneBlockers order = %v, want %v", blockerKinds(got.CloneBlockers), wantClone)
	}
	if !slices.Equal(blockerKinds(got.MoveBlockers), wantMove) {
		t.Fatalf("MoveBlockers order = %v, want %v", blockerKinds(got.MoveBlockers), wantMove)
	}

	// Clean up before LeasedWorktrees error check.
	h.runner.endSessionMigration(lead.ID)
	c.do(func() {
		c.mu.Lock()
		c.turn, c.cmpActive, c.holding, c.approvals, c.rec.Queued, c.rec.Reports = false, false, false, nil, nil, nil
		c.mu.Unlock()
		c.compactPending = nil
		c.replaying = false
	})

	// LeasedWorktrees error propagates.
	stores.mu.Lock()
	stores.leasedErr = errors.New("git worktree list failed")
	stores.mu.Unlock()
	if _, err := h.runner.SessionMigrationReadiness(context.Background(), lead.ID); err == nil {
		t.Fatal("expected error from LeasedWorktrees, got nil")
	}
}

func TestSessionMigrationReadinessExecUnboundDoesNotFakeExecCount(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.runner = NewRunner(h.opts)
	h.runner.ExpectExecJobs()
	h.runner.Start(func(string, string) {})
	t.Cleanup(h.runner.Close)
	t.Cleanup(h.holders.drain)

	lead := h.lead(BackendClaude, LeadOptions{Label: "Unbound Exec Lead"})
	got, err := h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("unbound exec readiness err = %v", err)
	}
	if !got.Eligible || !got.CloneReady || got.MoveReady {
		t.Fatalf("unbound exec readiness = %+v, want eligible=true clone=true move=false", got)
	}
	// Must report only BlockExecUnbound, never double-count execLive's sentinel 1 as BlockExec.
	if !slices.Equal(blockerKinds(got.MoveBlockers), []string{wsdashboard.BlockExecUnbound}) {
		t.Fatalf("unbound MoveBlockers = %+v, want [exec_unbound]", got.MoveBlockers)
	}

	// Once bound with zero running jobs, Move becomes ready.
	h.runner.BindExecJobs(newFakeExecJobs())
	got, err = h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
	if err != nil {
		t.Fatalf("bound empty exec readiness err = %v", err)
	}
	if !got.MoveReady || len(got.MoveBlockers) != 0 {
		t.Fatalf("bound empty exec readiness = %+v, want move ready with no blockers", got)
	}
}

func TestSessionMigrationReadinessLeaseUncertain(t *testing.T) {
	for _, cause := range []error{errors.New("unreadable lease"), context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			stores := &fakeMigrationStores{leasedErr: &MigrationLeaseUncertainError{Err: cause}}
			h := newLeadHarness(t)
			h.opts.SessionMigration = stores
			h.runner = NewRunner(h.opts)
			h.runner.Start(func(string, string) {})
			t.Cleanup(h.runner.Close)
			t.Cleanup(h.holders.drain)
			lead := h.lead(BackendClaude, LeadOptions{Label: "Lease"})
			got, err := h.runner.SessionMigrationReadiness(context.Background(), lead.ID)
			if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
				if !errors.Is(err, cause) {
					t.Fatalf("error = %v, want %v", err, cause)
				}
			} else if err != nil || !got.CloneReady || got.MoveReady || !slices.Equal(blockerKinds(got.MoveBlockers), []string{wsdashboard.BlockWorktree}) {
				t.Fatalf("readiness = %+v, err = %v", got, err)
			}
			rec := Record{Root: lead.Root}
			if refusal, err := h.runner.moveLeaseRefusal(context.Background(), rec, lead.ID); !errors.Is(err, cause) || refusal != nil {
				t.Fatalf("recheck = %v, %v", refusal, err)
			}
		})
	}
}
