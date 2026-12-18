package wsagent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// releaseSummaryPool closes a controlled summary pool's release channel at
// most once. Tests use it both for early release and in cleanup, so cleanup
// cannot double-close a channel the test already released.
func releaseSummaryPool(p *controlledSummaryPool) {
	if p == nil {
		return
	}
	select {
	case <-p.release:
	default:
		close(p.release)
	}
}

// newMigrationJobFixture builds a wsmeta-backed runner with a pooled summary
// wiring and fake migration stores. configure runs after the store is opened
// and before the runner is constructed, so it can install option hooks that
// need the store or preallocated job ids.
func newMigrationJobFixture(t *testing.T, stores *fakeMigrationStores, configure func(*leadHarness, *wsmeta.Store)) (*leadHarness, *controlledSummaryPool, *wsmeta.Store) {
	t.Helper()
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	builtin := BuiltinBackendRegistrations()[BackendClaude]
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = builtin.Catalog
	reg.NativeCompaction = builtin.NativeCompaction
	reg.Profiles = builtin.Profiles
	h.opts.Backends[BackendClaude] = reg
	audit, err := wsauditstore.Open(wsauditstore.Options{Root: filepath.Join(t.TempDir(), "audit"), SweepInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = audit.Close() })
	h.opts.AuditSink = audit
	h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
		return "## Hosted Session Restore\n\n(cause=" + string(cause) + ")\n", nil
	}
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	store, snap := openCutoverTestMeta(t, h.dir)
	if configure != nil {
		configure(h, store)
	}
	r := NewRunner(h.opts)
	r.SetMeta(store, snap)
	pool := newControlledSummaryPool()
	installPooledSummary(t, r, pool)
	r.Start(func(string, string) { h.notes.Add(1) })
	t.Cleanup(r.Close)
	t.Cleanup(h.holders.drain)
	t.Cleanup(func() { releaseSummaryPool(pool) })
	h.runner = r
	return h, pool, store
}

// restartMigrationJobRunner stops the current runner as a crash/shutdown
// would, then starts a fresh runner over the same wsmeta store with a fresh
// pooled summary wiring installed before Start.
func restartMigrationJobRunner(t *testing.T, h *leadHarness, store *wsmeta.Store) *controlledSummaryPool {
	t.Helper()
	if h.runner != nil {
		h.runner.Close()
		h.runner = nil
	}
	h.holders.restart()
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
	pool := newControlledSummaryPool()
	installPooledSummary(t, r, pool)
	h.runner = r
	r.Start(nil)
	t.Cleanup(r.Close)
	t.Cleanup(func() { releaseSummaryPool(pool) })
	return pool
}

// settleMigrationLead creates a lead and completes one turn so the source has
// nonzero send/turn counters, ring evidence, and an idle holder.
func settleMigrationLead(t *testing.T, h *leadHarness, prompt, answer string) (string, string) {
	t.Helper()
	return settleMigrationLeadWithPreRouter(t, h, false, prompt, answer)
}

// settleMigrationLeadWithPreRouter is settleMigrationLead with an explicit
// UserMessagePreRouter creation mode, so migration regressions cover both the
// enabled and disabled source record.
func settleMigrationLeadWithPreRouter(t *testing.T, h *leadHarness, enabled bool, prompt, answer string) (string, string) {
	t.Helper()
	id := h.lead(BackendClaude, LeadOptions{UserMessagePreRouter: enabled}).ID
	h.send(id, prompt)
	holder := h.holder(id)
	// Match runLead: the holder is recorded before the message is taken from
	// the inbox, so wait causally until the first message was written.
	eventually(t, "the first message", func() bool {
		return slices.Equal(h.userInputs(holder), h.envelopes(prompt))
	})
	h.holders.out(holder,
		stateLine(HarnessRunning),
		initLine("sid-"+id, "auto"),
		replyLine("u1", answer),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(id)
	if c := h.runner.resident(id); c != nil {
		// Persist the idle holder cursor so a restart does not replay the
		// completed fixture turn into the fresh source actor.
		c.do(c.persistSeq)
	}
	return id, holder
}

// assertFrozenPreRouterSnapshot proves the durable frozen snapshot carries
// the capture-time source pre-router mode.
func assertFrozenPreRouterSnapshot(t *testing.T, row wsmeta.SessionMigrationJob, enabled bool) {
	t.Helper()
	frozen, err := decodeMigrationSnapshot(row.Snapshot)
	if err != nil {
		t.Fatalf("decode frozen snapshot: %v", err)
	}
	if frozen.Source.UserMessagePreRouter != enabled {
		t.Fatalf("frozen snapshot pre-router = %v, want %v", frozen.Source.UserMessagePreRouter, enabled)
	}
}

// assertDestinationPreRouter checks that a published destination reproduces
// the pre-router mode in its durable Record, live State, and SessionMeta, with
// the live revision seeded consistently in both projections.
func assertDestinationPreRouter(t *testing.T, h *leadHarness, id string, enabled bool) {
	t.Helper()
	rec := h.record(id)
	if rec.UserMessagePreRouter != enabled {
		t.Fatalf("destination Record pre-router = %v, want %v", rec.UserMessagePreRouter, enabled)
	}
	state := h.state(id)
	if state.UserMessagePreRouter != enabled {
		t.Fatalf("destination State pre-router = %v, want %v", state.UserMessagePreRouter, enabled)
	}
	if state.UserMessagePreRouterRev <= 0 {
		t.Fatalf("destination State pre-router rev = %d, want seeded > 0", state.UserMessagePreRouterRev)
	}
	meta, ok := h.runner.SessionMeta(id)
	if !ok || meta.UserMessagePreRouter != enabled {
		t.Fatalf("destination SessionMeta = %+v (ok=%v), want pre-router %v", meta, ok, enabled)
	}
	if meta.UserMessagePreRouterRev != state.UserMessagePreRouterRev {
		t.Fatalf("destination SessionMeta rev = %d, State rev = %d, want equal", meta.UserMessagePreRouterRev, state.UserMessagePreRouterRev)
	}
}

// assertSourcePreRouter checks that the live source keeps the requested
// pre-router mode across Record, State, and SessionMeta projections.
func assertSourcePreRouter(t *testing.T, h *leadHarness, id string, enabled bool) {
	t.Helper()
	rec := h.record(id)
	if rec.UserMessagePreRouter != enabled {
		t.Fatalf("source Record pre-router = %v, want %v", rec.UserMessagePreRouter, enabled)
	}
	state := h.state(id)
	if state.UserMessagePreRouter != enabled {
		t.Fatalf("source State pre-router = %v, want %v", state.UserMessagePreRouter, enabled)
	}
	meta, ok := h.runner.SessionMeta(id)
	if !ok || meta.UserMessagePreRouter != enabled {
		t.Fatalf("source SessionMeta = %+v (ok=%v), want pre-router %v", meta, ok, enabled)
	}
	if state.UserMessagePreRouterRev <= 0 || meta.UserMessagePreRouterRev != state.UserMessagePreRouterRev {
		t.Fatalf("source pre-router rev = state %d meta %d, want equal nonzero", state.UserMessagePreRouterRev, meta.UserMessagePreRouterRev)
	}
}

// assertRefusedMoveRollbackStores proves a refused Move discarded its
// destination and left no mail reservation, fence, or staged store data.
func assertRefusedMoveRollbackStores(t *testing.T, stores *fakeMigrationStores, dstID string) {
	t.Helper()
	stores.mu.Lock()
	defer stores.mu.Unlock()
	if len(stores.discardCalls) != 1 || stores.discardCalls[0].ReplyID != dstID {
		t.Fatalf("DiscardDestination calls = %+v, want [%s]", stores.discardCalls, dstID)
	}
	if len(stores.transferCalls) != 0 || len(stores.moveFences) != 0 || len(stores.mailReceipts) != 0 {
		t.Fatalf("refused Move left mail side effects: transfers=%d fences=%v receipts=%v",
			len(stores.transferCalls), stores.moveFences, stores.mailReceipts)
	}
	discarded := stores.discardCalls[0]
	if stores.boards[dstID] != "" || len(stores.attachments[dstID]) != 0 || stores.agendas[discarded.WSKey] != "" {
		t.Fatalf("refused Move left staged destination stores: board=%q attachments=%v agenda=%q",
			stores.boards[dstID], stores.attachments[dstID], stores.agendas[discarded.WSKey])
	}
}

// assertRefusedMoveSourceUsable proves the source stayed open, un-retired,
// unheld, and accepts and completes a fresh turn after a refused Move.
func assertRefusedMoveSourceUsable(t *testing.T, h *leadHarness, src string, enabled bool) {
	t.Helper()
	c := h.runner.resident(src)
	if c == nil {
		t.Fatal("refused Move lost the resident source")
	}
	if c.migrationHold.Load() {
		t.Fatal("refused Move left the source hold set")
	}
	if h.runner.RetiredByMove(src) {
		t.Fatal("refused Move retired the source")
	}
	if _, ok := h.runner.MailRedirect(src); ok {
		t.Fatal("refused Move recorded a redirect")
	}
	rec := h.record(src)
	if rec.ClosedAt != "" || rec.RetiredNonRecoverable || rec.RedirectTo != "" {
		t.Fatalf("refused Move modified source retirement: %+v", rec)
	}
	assertSourcePreRouter(t, h, src, enabled)

	holder := h.holder(src)
	h.send(src, "input after refused move")
	waitMigrationInput(t, h, holder, "input after refused move")
	h.holders.out(holder,
		stateLine(HarnessRunning),
		replyLine("u2", "answer after refused move"),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(src)
	assertSourcePreRouter(t, h, src, enabled)
}

func admitMigrationAsync(t *testing.T, r *Runner, req wsdashboard.SessionMigrationRequest) wsdashboard.SessionMigrationResult {
	t.Helper()
	type outcome struct {
		res wsdashboard.SessionMigrationResult
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		res, err := r.AdmitSessionMigration(context.Background(), req)
		ch <- outcome{res: res, err: err}
	}()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case out := <-ch:
		if out.err != nil {
			t.Fatalf("AdmitSessionMigration: %v", out.err)
		}
		return out.res
	case <-ctx.Done():
		t.Fatal("AdmitSessionMigration blocked while the fold was paused")
		return wsdashboard.SessionMigrationResult{}
	}
}

func migrationJobRow(t *testing.T, store *wsmeta.Store, jobID string) wsmeta.SessionMigrationJob {
	t.Helper()
	row, found, err := store.SessionMigrationJob(context.Background(), jobID)
	if err != nil || !found {
		t.Fatalf("SessionMigrationJob(%s): found=%v err=%v", jobID, found, err)
	}
	return row
}

func waitMigrationJobPhase(t *testing.T, store *wsmeta.Store, jobID string, phases ...string) wsmeta.SessionMigrationJob {
	t.Helper()
	var row wsmeta.SessionMigrationJob
	wstestutil.Wait(t, "migration job phase "+strings.Join(phases, "|"), func() (bool, string) {
		r, found, err := store.SessionMigrationJob(context.Background(), jobID)
		if err != nil {
			return false, err.Error()
		}
		if !found {
			return false, "row missing"
		}
		row = r
		for _, p := range phases {
			if r.Phase == p {
				return true, "phase=" + r.Phase
			}
		}
		return false, "phase=" + r.Phase
	})
	return row
}

// waitMigrationJobReleased waits until the job no longer owns the source
// reservation or hold and is no longer tracked as a live job.
func waitMigrationJobReleased(t *testing.T, h *leadHarness, jobID, sourceID string) {
	t.Helper()
	wstestutil.Wait(t, "migration job to release its source", func() (bool, string) {
		r := h.runner
		r.migrationJobsMu.Lock()
		live := r.migrationJobs[jobID] != nil
		r.migrationJobsMu.Unlock()
		r.mu.Lock()
		_, migrating := r.migrating[sourceID]
		_, owned := r.migrationReservationOwners[sourceID]
		r.mu.Unlock()
		c := r.resident(sourceID)
		hold := c != nil && c.migrationHold.Load()
		return !live && !migrating && !owned && !hold,
			fmt.Sprintf("live=%v migrating=%v owned=%v hold=%v", live, migrating, owned, hold)
	})
}

func findMigrationView(views []wsdashboard.SessionMigrationView, jobID string) (wsdashboard.SessionMigrationView, bool) {
	for _, v := range views {
		if v.JobID == jobID {
			return v, true
		}
	}
	return wsdashboard.SessionMigrationView{}, false
}

// assertNoMigrationDestination proves the destination never published and no
// partial directory survived on a live runner.
func assertNoMigrationDestination(t *testing.T, h *leadHarness, id string) {
	t.Helper()
	if c := h.runner.resident(id); c != nil {
		t.Fatalf("destination %s survived as a resident conversation", id)
	}
	if _, err := h.runner.Get(id); !errors.Is(err, errUnknown) {
		t.Fatalf("Get(%s) = %v, want errUnknown", id, err)
	}
	assertNotExist(t, wsdashboard.SessionDir(h.dir, id))
}

func TestSessionMigrationJobsSameRootAdmission(t *testing.T) {
	stores := &fakeMigrationStores{}
	h, pool, store := newMigrationJobFixture(t, stores, nil)
	src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")

	_, err := h.runner.AdmitSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: h.root,
	})
	assertHTTPStatus(t, "same-root Move admission", err, 400)
	if rows, err := store.ActiveSessionMigrationJobs(context.Background(), 50); err != nil || len(rows) != 0 {
		t.Fatalf("same-root Move admission left rows=%+v err=%v", rows, err)
	}
	waitMigrationJobReleased(t, h, "", src)
	if views := h.runner.SessionMigrationViews(); len(views) != 0 {
		t.Fatalf("same-root Move admission left views=%+v", views)
	}

	// Clone may target the current worktree: it creates a sibling lead in the
	// same root while leaving the source open and untouched.
	res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
		SourceReplyID: src, Mode: wsdashboard.MigrationClone, TargetRoot: h.root,
	})
	if res.ReplyID == "" || res.ReplyID == src || res.Root != h.root || res.Status != wsdashboard.MigrationPreparing {
		t.Fatalf("same-root Clone admission = %+v", res)
	}
	req := awaitSummaryRequest(t, pool)
	if !strings.Contains(req.Prompt, "pre-freeze task alpha") {
		t.Fatalf("same-root Clone fold prompt missing source dialog:\n%s", req.Prompt)
	}
	releaseSummaryPool(pool)
	waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseCompleted)
	wstestutil.Wait(t, "same-root clone destination resident", func() (bool, string) {
		return h.runner.resident(res.ReplyID) != nil, "destination not resident"
	})
	waitMigrationJobReleased(t, h, res.JobID, src)
	if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
		t.Fatal("same-root Clone disturbed the source")
	}
	dstRec := h.record(res.ReplyID)
	if dstRec.Root != h.root || dstRec.MigrationNotice == nil || dstRec.MigrationNotice.Mode != string(wsdashboard.MigrationClone) ||
		dstRec.MigrationNotice.SourceReplyID != src {
		t.Fatalf("same-root Clone destination record = %+v", dstRec)
	}
}

func TestSessionMigrationJobsDetachedAdmissionPausedFold(t *testing.T) {
	stores := &fakeMigrationStores{
		agendas: map[string]string{}, boards: map[string]string{}, attachments: map[string][]string{},
	}
	h, pool, store := newMigrationJobFixture(t, stores, nil)
	src, holder := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
	srcRec := h.record(src)
	stores.mu.Lock()
	stores.agendas[srcRec.WSKey] = "agenda at freeze"
	stores.boards[src] = "board at freeze"
	stores.attachments[src] = []string{"diagram.png"}
	stores.mu.Unlock()

	targetRoot := t.TempDir()
	res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
		SourceReplyID: src, Mode: wsdashboard.MigrationClone, TargetRoot: targetRoot,
	})
	if res.JobID == "" || res.ReplyID == "" || res.ReplyID == src || res.Mode != wsdashboard.MigrationClone ||
		res.Root != targetRoot || res.SourceRetired || res.Status != wsdashboard.MigrationPreparing {
		t.Fatalf("admission result = %+v", res)
	}
	row := migrationJobRow(t, store, res.JobID)
	if row.Phase != wsmeta.SessionMigrationPhasePreparing && row.Phase != wsmeta.SessionMigrationPhaseSummarizing {
		t.Fatalf("paused fold row phase = %q", row.Phase)
	}
	if row.SourceReplyID != src || row.TargetReplyID != res.ReplyID || row.Mode != string(wsdashboard.MigrationClone) ||
		row.TargetRoot != targetRoot || wsmailboxReplyID(row.TargetKey) != res.ReplyID ||
		len(row.Snapshot) == 0 || len(row.Continuity) != 0 || row.RestartResumeCount != 0 {
		t.Fatalf("paused fold row = %+v", row)
	}
	views := h.runner.SessionMigrationViews()
	view, ok := findMigrationView(views, res.JobID)
	if !ok || view.ReplyID != res.ReplyID || view.SourceReplyID != src || view.Mode != wsdashboard.MigrationClone ||
		view.Root != targetRoot || view.Status == wsmeta.SessionMigrationPhaseCompleted {
		t.Fatalf("active views = %+v, want live job %s", views, res.JobID)
	}
	assertNoMigrationDestination(t, h, res.ReplyID)
	if h.runner.resident(src) == nil || h.record(src).HolderID != holder {
		t.Fatal("admission disturbed the source holder")
	}

	req := awaitSummaryRequest(t, pool)
	if !strings.Contains(req.Prompt, "pre-freeze task alpha") {
		t.Fatalf("frozen fold request missing pre-freeze dialog:\n%s", req.Prompt)
	}
	if c := h.runner.resident(res.ReplyID); c != nil {
		t.Fatal("destination became resident before publication")
	}

	releaseSummaryPool(pool)
	done := waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseCompleted)
	if done.Snapshot != nil || done.Continuity != nil || done.TargetKey != "" || done.Fallback {
		t.Fatalf("terminal row retained evidence = %+v", done)
	}
	wstestutil.Wait(t, "clone destination resident", func() (bool, string) {
		return h.runner.resident(res.ReplyID) != nil, "destination not resident"
	})
	waitMigrationJobReleased(t, h, res.JobID, src)

	dstRec := h.record(res.ReplyID)
	if dstRec.MigrationNotice == nil || dstRec.MigrationNotice.Mode != string(wsdashboard.MigrationClone) ||
		dstRec.MigrationNotice.SourceReplyID != src || dstRec.MigrationNotice.SourceRoot != srcRec.Root ||
		dstRec.MigrationNotice.TargetRoot != targetRoot {
		t.Fatalf("destination notice = %+v", dstRec.MigrationNotice)
	}
	if dstRec.PendingCompaction == nil || !strings.Contains(dstRec.PendingCompaction.Note, "pooled unique checkpoint") {
		t.Fatalf("destination checkpoint = %+v", dstRec.PendingCompaction)
	}
	stores.mu.Lock()
	if stores.agendas[dstRec.WSKey] != "agenda at freeze" || stores.boards[res.ReplyID] != "board at freeze" ||
		len(stores.attachments[res.ReplyID]) != 1 || stores.attachments[res.ReplyID][0] != "diagram.png" {
		t.Fatalf("destination stores = agenda %q board %q attachments %v",
			stores.agendas[dstRec.WSKey], stores.boards[res.ReplyID], stores.attachments[res.ReplyID])
	}
	stores.mu.Unlock()
	if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
		t.Fatal("Clone retired or removed the source")
	}
	views = h.runner.SessionMigrationViews()
	if _, live := findMigrationView(views, res.JobID); live {
		if v, _ := findMigrationView(views, res.JobID); !migrationPhaseTerminal(v.Status) {
			t.Fatalf("job %s still exposed as active view %+v", res.JobID, v)
		}
	}
	recent, ok := findMigrationView(views, res.JobID)
	if !ok || recent.Status != wsmeta.SessionMigrationPhaseCompleted {
		t.Fatalf("completed job missing from recent views: %+v", views)
	}
}

func TestSessionMigrationJobsFrozenPreRouterMode(t *testing.T) {
	for _, mode := range []wsdashboard.SessionMigrationMode{wsdashboard.MigrationClone, wsdashboard.MigrationMove} {
		for _, enabled := range []bool{false, true} {
			name := string(mode) + "/off"
			if enabled {
				name = string(mode) + "/on"
			}
			t.Run(name, func(t *testing.T) {
				stores := &fakeMigrationStores{
					agendas: map[string]string{}, boards: map[string]string{},
					attachments: map[string][]string{}, mailQueues: map[string][]string{},
				}
				h, pool, store := newMigrationJobFixture(t, stores, nil)
				src, _ := settleMigrationLeadWithPreRouter(t, h, enabled, "pre-freeze task alpha", "pre-freeze answer beta")
				if rec := h.record(src); rec.UserMessagePreRouter != enabled {
					t.Fatalf("source pre-router = %v, want %v", rec.UserMessagePreRouter, enabled)
				}
				res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
					SourceReplyID: src, Mode: mode, TargetRoot: t.TempDir(),
				})
				awaitSummaryRequest(t, pool)
				row := migrationJobRow(t, store, res.JobID)
				if row.Phase != wsmeta.SessionMigrationPhaseSummarizing {
					t.Fatalf("paused fold row phase = %q, want summarizing", row.Phase)
				}
				assertFrozenPreRouterSnapshot(t, row, enabled)

				if mode == wsdashboard.MigrationClone {
					// The destination must follow the frozen capture-time mode,
					// not a post-freeze source toggle.
					if _, err := h.runner.SetUserMessagePreRouter(src, !enabled); err != nil {
						t.Fatalf("post-freeze SetUserMessagePreRouter: %v", err)
					}
					if rec := h.record(src); rec.UserMessagePreRouter != !enabled {
						t.Fatalf("source post-freeze pre-router = %v, want %v", rec.UserMessagePreRouter, !enabled)
					}
					assertFrozenPreRouterSnapshot(t, migrationJobRow(t, store, res.JobID), enabled)
				}

				releaseSummaryPool(pool)
				waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseCompleted)
				wstestutil.Wait(t, "migration destination resident", func() (bool, string) {
					return h.runner.resident(res.ReplyID) != nil, "destination not resident"
				})
				waitMigrationJobReleased(t, h, res.JobID, src)
				assertDestinationPreRouter(t, h, res.ReplyID, enabled)

				if mode == wsdashboard.MigrationClone {
					if rec := h.record(src); rec.UserMessagePreRouter != !enabled {
						t.Fatalf("source post-freeze pre-router changed to %v, want %v", rec.UserMessagePreRouter, !enabled)
					}
					if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
						t.Fatal("Clone disturbed the source")
					}
				} else if h.runner.resident(src) != nil || !h.runner.RetiredByMove(src) {
					t.Fatal("Move did not retire the source")
				}
			})
		}
	}
}

// TestSessionMigrationJobsMoveRejectsPreRouterDrift toggles the source mode
// through the public setter during the paused fold or store copy. The Move must
// fail safely without reserving mail or retiring the source, and the accepted
// toggle stays persisted and usable on the source.
func TestSessionMigrationJobsMoveRejectsPreRouterDrift(t *testing.T) {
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
				h, pool, store := newMigrationJobFixture(t, stores, nil)
				src, _ := settleMigrationLeadWithPreRouter(t, h, enabled, "pre-freeze task alpha", "pre-freeze answer beta")
				if stage == "copy" {
					stores.onCopyAttachments = func(_, _ string) error {
						if _, err := h.runner.SetUserMessagePreRouter(src, !enabled); err != nil {
							return fmt.Errorf("toggle source pre-router during copy: %w", err)
						}
						return nil
					}
				}
				res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
					SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
				})
				awaitSummaryRequest(t, pool)
				if stage == "fold" {
					if _, err := h.runner.SetUserMessagePreRouter(src, !enabled); err != nil {
						t.Fatalf("toggle source pre-router during fold: %v", err)
					}
				}
				releaseSummaryPool(pool)
				failed := waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseFailed)
				if failed.Snapshot != nil || failed.Continuity != nil || failed.TargetKey != "" {
					t.Fatalf("refused Move retained staged evidence: %+v", failed)
				}
				waitMigrationJobReleased(t, h, res.JobID, src)
				assertNoMigrationDestination(t, h, res.ReplyID)
				assertRefusedMoveRollbackStores(t, stores, res.ReplyID)
				assertRefusedMoveSourceUsable(t, h, src, !enabled)
			})
		}
	}
}

func TestSessionMigrationJobsCloneIgnoresPostFreezeActivityAndStoreWrites(t *testing.T) {
	stores := &fakeMigrationStores{
		agendas: map[string]string{}, boards: map[string]string{}, attachments: map[string][]string{},
	}
	h, pool, store := newMigrationJobFixture(t, stores, nil)
	src, holder := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
	srcRec := h.record(src)
	stores.mu.Lock()
	stores.agendas[srcRec.WSKey] = "agenda at freeze"
	stores.boards[src] = "board at freeze"
	stores.attachments[src] = []string{"diagram.png"}
	stores.mu.Unlock()

	copyEntered := make(chan struct{})
	copyRelease := make(chan struct{})
	var copyOnce, releaseOnce sync.Once
	stores.onCopyWhiteboard = func(_, _ MigrationSessionRef) error {
		copyOnce.Do(func() { close(copyEntered) })
		<-copyRelease
		return nil
	}
	t.Cleanup(func() { releaseOnce.Do(func() { close(copyRelease) }) })

	res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
		SourceReplyID: src, Mode: wsdashboard.MigrationClone, TargetRoot: t.TempDir(),
	})
	req := awaitSummaryRequest(t, pool)

	// Ordinary source activity during the paused fold is outside the frozen
	// snapshot boundary.
	h.send(src, "post-freeze task gamma")
	waitMigrationInput(t, h, holder, "post-freeze task gamma")
	h.holders.out(holder,
		stateLine(HarnessRunning),
		replyLine("u2", "post-freeze answer delta"),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(src)
	stores.mu.Lock()
	stores.boards[src] = "board after activity"
	stores.mu.Unlock()
	if strings.Contains(req.Prompt, "post-freeze task gamma") || strings.Contains(req.Prompt, "post-freeze answer delta") {
		t.Fatalf("frozen fold prompt absorbed post-freeze activity:\n%s", req.Prompt)
	}

	releaseSummaryPool(pool)
	wstestutil.WaitSignal(t, "clone copy hook", copyEntered)

	// The agenda copy already ran; a later source store write must not change
	// the destination export. Another source turn during copy is ordinary
	// Clone activity and must not veto publication.
	stores.mu.Lock()
	stores.agendas[srcRec.WSKey] = "post-export agenda"
	stores.mu.Unlock()
	h.send(src, "copy-phase task epsilon")
	waitMigrationInput(t, h, holder, "copy-phase task epsilon")
	h.holders.out(holder,
		stateLine(HarnessRunning),
		replyLine("u3", "copy-phase answer zeta"),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(src)
	releaseOnce.Do(func() { close(copyRelease) })

	waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseCompleted)
	wstestutil.Wait(t, "clone destination resident", func() (bool, string) {
		return h.runner.resident(res.ReplyID) != nil, "destination not resident"
	})
	waitMigrationJobReleased(t, h, res.JobID, src)
	dstRec := h.record(res.ReplyID)
	if dstRec.PendingCompaction == nil {
		t.Fatal("clone destination missing checkpoint")
	}
	note := dstRec.PendingCompaction.Note
	if !strings.Contains(note, "pooled unique checkpoint") {
		t.Fatalf("clone checkpoint lost frozen summary:\n%s", note)
	}
	for _, stale := range []string{"post-freeze task gamma", "post-freeze answer delta", "copy-phase task epsilon", "copy-phase answer zeta"} {
		if strings.Contains(note, stale) {
			t.Fatalf("clone checkpoint absorbed post-freeze activity %q:\n%s", stale, note)
		}
	}
	stores.mu.Lock()
	if stores.agendas[dstRec.WSKey] != "agenda at freeze" || stores.boards[res.ReplyID] != "board after activity" ||
		len(stores.attachments[res.ReplyID]) != 1 || stores.attachments[res.ReplyID][0] != "diagram.png" {
		t.Fatalf("destination stores = agenda %q board %q attachments %v",
			stores.agendas[dstRec.WSKey], stores.boards[res.ReplyID], stores.attachments[res.ReplyID])
	}
	// Writes after export never mutate destination stores or checkpoint.
	stores.agendas[srcRec.WSKey] = "post-export agenda 2"
	stores.boards[src] = "post-export board"
	stores.attachments[src] = []string{"post-export.png"}
	stores.mu.Unlock()
	if got := h.record(res.ReplyID).PendingCompaction.Note; got != note {
		t.Fatal("post-export source write mutated destination checkpoint")
	}
	stores.mu.Lock()
	if stores.agendas[dstRec.WSKey] != "agenda at freeze" || stores.boards[res.ReplyID] != "board after activity" ||
		stores.attachments[res.ReplyID][0] != "diagram.png" {
		t.Fatal("post-export source write mutated destination stores")
	}
	stores.mu.Unlock()
	if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) || h.record(src).HolderID != holder {
		t.Fatal("Clone disturbed the source holder")
	}
}

func TestSessionMigrationJobsConcurrentRejectionAndActiveCap(t *testing.T) {
	stores := &fakeMigrationStores{}
	h, pool, store := newMigrationJobFixture(t, stores, nil)
	firstSrc, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
	res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
		SourceReplyID: firstSrc, Mode: wsdashboard.MigrationClone, TargetRoot: t.TempDir(),
	})
	awaitSummaryRequest(t, pool)
	jobs := []wsdashboard.SessionMigrationResult{res}
	sources := []string{firstSrc}

	_, err := h.runner.AdmitSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: firstSrc, Mode: wsdashboard.MigrationClone, TargetRoot: t.TempDir(),
	})
	refusal := assertMigrationRefusal(t, "concurrent admission", err)
	if !slicesEqualBlockerKinds(refusal.Blockers, wsdashboard.BlockTransition) {
		t.Fatalf("concurrent admission blockers = %+v", refusal.Blockers)
	}
	_, err = h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: firstSrc, Mode: wsdashboard.MigrationClone, TargetRoot: t.TempDir(),
	})
	refusal = assertMigrationRefusal(t, "concurrent synchronous execute", err)
	if !slicesEqualBlockerKinds(refusal.Blockers, wsdashboard.BlockTransition) {
		t.Fatalf("concurrent execute blockers = %+v", refusal.Blockers)
	}

	for i := 1; i < migrationJobActiveCap; i++ {
		src, _ := settleMigrationLead(t, h, fmt.Sprintf("pre-freeze task alpha %d", i), fmt.Sprintf("pre-freeze answer beta %d", i))
		res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
			SourceReplyID: src, Mode: wsdashboard.MigrationClone, TargetRoot: t.TempDir(),
		})
		awaitSummaryRequest(t, pool)
		jobs = append(jobs, res)
		sources = append(sources, src)
	}
	rows, err := store.ActiveSessionMigrationJobs(context.Background(), 50)
	if err != nil || len(rows) != migrationJobActiveCap {
		t.Fatalf("active rows = %d err=%v, want %d", len(rows), err, migrationJobActiveCap)
	}

	overflowSrc, _ := settleMigrationLead(t, h, "overflow task", "overflow answer")
	_, err = h.runner.AdmitSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: overflowSrc, Mode: wsdashboard.MigrationClone, TargetRoot: t.TempDir(),
	})
	refusal = assertMigrationRefusal(t, "active-cap admission", err)
	blocker, ok := findBlocker(refusal.Blockers, wsdashboard.BlockTransition)
	if !ok || blocker.Count != migrationJobActiveCap || !slicesEqualBlockerKinds(refusal.Blockers, wsdashboard.BlockTransition) {
		t.Fatalf("active-cap refusal = %+v, want one BlockTransition count %d", refusal.Blockers, migrationJobActiveCap)
	}
	if rows, err := store.ActiveSessionMigrationJobs(context.Background(), 50); err != nil || len(rows) != migrationJobActiveCap {
		t.Fatalf("active-cap refusal changed active rows=%d err=%v", len(rows), err)
	}
	waitMigrationJobReleased(t, h, "", overflowSrc)

	releaseSummaryPool(pool)
	for i, job := range jobs {
		waitMigrationJobPhase(t, store, job.JobID, wsmeta.SessionMigrationPhaseCompleted)
		waitMigrationJobReleased(t, h, job.JobID, sources[i])
		if h.runner.resident(job.ReplyID) == nil {
			t.Fatalf("destination %s not resident after completing %s", job.ReplyID, job.JobID)
		}
	}

	after := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
		SourceReplyID: overflowSrc, Mode: wsdashboard.MigrationClone, TargetRoot: t.TempDir(),
	})
	waitMigrationJobPhase(t, store, after.JobID, wsmeta.SessionMigrationPhaseCompleted)
	waitMigrationJobReleased(t, h, after.JobID, overflowSrc)
	if h.runner.resident(after.ReplyID) == nil || h.runner.resident(overflowSrc) == nil {
		t.Fatal("admission after capacity freed did not publish or lost the source")
	}
}

func waitMigrationInput(t *testing.T, h *leadHarness, holder, needle string) {
	t.Helper()
	wstestutil.Wait(t, "holder input "+needle, func() (bool, string) {
		for _, in := range h.userInputs(holder) {
			if strings.Contains(in, needle) {
				return true, ""
			}
		}
		return false, "input not delivered"
	})
}

func slicesEqualBlockerKinds(blockers []wsdashboard.SessionMigrationBlocker, want string) bool {
	if len(blockers) != 1 || blockers[0].Kind != want {
		return false
	}
	return true
}

func TestSessionMigrationJobsCloneCopyFailureRollsBack(t *testing.T) {
	stores := &fakeMigrationStores{
		agendas: map[string]string{}, boards: map[string]string{}, attachments: map[string][]string{},
	}
	h, pool, store := newMigrationJobFixture(t, stores, nil)
	src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
	srcRec := h.record(src)
	stores.mu.Lock()
	stores.agendas[srcRec.WSKey] = "agenda at freeze"
	stores.boards[src] = "board at freeze"
	stores.attachments[src] = []string{"diagram.png"}
	stores.copyAttachmentsErr = errors.New("attachments copy failed")
	stores.mu.Unlock()

	res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
		SourceReplyID: src, Mode: wsdashboard.MigrationClone, TargetRoot: t.TempDir(),
	})
	awaitSummaryRequest(t, pool)
	releaseSummaryPool(pool)
	failed := waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseFailed)
	if failed.Snapshot != nil || failed.Continuity != nil || failed.TargetKey != "" {
		t.Fatalf("failed row retained evidence: %+v", failed)
	}
	waitMigrationJobReleased(t, h, res.JobID, src)
	assertNoMigrationDestination(t, h, res.ReplyID)
	assertNotExist(t, filepath.Join(h.dir, cloneStageRoot, res.ReplyID))
	stores.mu.Lock()
	if stores.agendas[res.ReplyID] != "" || stores.boards[res.ReplyID] != "" || len(stores.attachments[res.ReplyID]) != 0 {
		t.Fatalf("failed clone leaked staged stores into destination: agendas=%v boards=%v attachments=%v",
			stores.agendas, stores.boards, stores.attachments)
	}
	if len(stores.discardCalls) != 0 {
		t.Fatalf("clone stage rollback called DiscardDestination: %+v", stores.discardCalls)
	}
	stores.mu.Unlock()
	if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
		t.Fatal("clone rollback disturbed the source")
	}
	if _, ok := h.runner.MailRedirect(src); ok {
		t.Fatal("clone rollback recorded a redirect")
	}
}

func TestSessionMigrationJobsMoveHoldAndRevalidateRollback(t *testing.T) {
	t.Run("hold and successful full revalidate", func(t *testing.T) {
		stores := &fakeMigrationStores{}
		h, pool, store := newMigrationJobFixture(t, stores, nil)
		src, holder := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
		res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
			SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
		})
		req := awaitSummaryRequest(t, pool)
		if !strings.Contains(req.Prompt, "pre-freeze task alpha") {
			t.Fatalf("Move fold request missing source dialog:\n%s", req.Prompt)
		}
		row := migrationJobRow(t, store, res.JobID)
		if row.Mode != string(wsdashboard.MigrationMove) || len(row.Continuity) == 0 || len(row.Snapshot) == 0 {
			t.Fatalf("Move row missing snapshot/continuity: %+v", row)
		}
		c := h.runner.resident(src)
		if c == nil || !c.migrationHold.Load() {
			t.Fatal("Move admission did not install the source hold")
		}
		rd, err := h.runner.SessionMigrationReadiness(context.Background(), src)
		if err != nil || rd.Eligible != true || rd.CloneReady || rd.MoveReady ||
			!slicesEqualBlockerKinds(rd.MoveBlockers, wsdashboard.BlockTransition) {
			t.Fatalf("readiness under Move hold = %+v err=%v", rd, err)
		}
		if h.state(src).Status != StatusIdle || h.record(src).HolderID != holder {
			t.Fatal("source started work under the Move hold")
		}

		releaseSummaryPool(pool)
		waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseCompleted)
		wstestutil.Wait(t, "Move destination resident", func() (bool, string) {
			return h.runner.resident(res.ReplyID) != nil, "destination not resident"
		})
		waitMigrationJobReleased(t, h, res.JobID, src)
		if h.runner.resident(src) != nil {
			t.Fatal("completed Move left the source resident")
		}
		srcRec := h.record(src)
		if !srcRec.RetiredNonRecoverable || srcRec.RedirectTo != res.ReplyID || srcRec.ClosedAt == "" {
			t.Fatalf("retired source record = %+v", srcRec)
		}
		if target, ok := h.runner.MailRedirect(src); !ok || target != res.ReplyID {
			t.Fatalf("MailRedirect(src) = (%q, %v), want %q", target, ok, res.ReplyID)
		}
		if !h.runner.RetiredByMove(src) {
			t.Fatal("Move did not mark the source retired")
		}
		if tomb, found, err := store.SessionRedirect(context.Background(), src); err != nil || !found || tomb.TargetReplyID != res.ReplyID {
			t.Fatalf("redirect tombstone = %+v found=%v err=%v", tomb, found, err)
		}
		dstRec := h.record(res.ReplyID)
		if dstRec.MigrationNotice == nil || dstRec.MigrationNotice.Mode != string(wsdashboard.MigrationMove) ||
			dstRec.MigrationNotice.SourceReplyID != src || dstRec.PendingCompaction == nil ||
			!strings.Contains(dstRec.PendingCompaction.Note, "pooled unique checkpoint") {
			t.Fatalf("Move destination record = %+v", dstRec)
		}
	})

	cases := []struct {
		name  string
		apply func(t *testing.T, h *leadHarness, stores *fakeMigrationStores)
	}{
		{
			name: "continuity changed before publication",
			apply: func(t *testing.T, h *leadHarness, stores *fakeMigrationStores) {
				stores.onCopyAttachments = func(srcID, _ string) error {
					c := h.runner.resident(srcID)
					if c == nil {
						return errors.New("source conversation missing")
					}
					var updateErr error
					if !c.do(func() {
						updateErr = c.update(func(rec *Record) { rec.Mail = append(rec.Mail, "late-mail") })
					}) {
						return errors.New("source actor closed")
					}
					return updateErr
				}
			},
		},
		{
			name: "turn generation changed before retirement",
			apply: func(t *testing.T, h *leadHarness, stores *fakeMigrationStores) {
				stores.onCopyAttachments = func(srcID, _ string) error {
					c := h.runner.resident(srcID)
					if c == nil {
						return errors.New("source conversation missing")
					}
					if !c.do(func() { c.turnGen.Add(1) }) {
						return errors.New("source actor closed")
					}
					return nil
				}
			},
		},
		{
			name: "lease appears before retirement",
			apply: func(t *testing.T, h *leadHarness, stores *fakeMigrationStores) {
				stores.onCopyAttachments = func(_, _ string) error {
					stores.mu.Lock()
					stores.leased = []string{"late-lease"}
					stores.mu.Unlock()
					return nil
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stores := &fakeMigrationStores{
				agendas: map[string]string{}, boards: map[string]string{}, attachments: map[string][]string{},
			}
			h, pool, store := newMigrationJobFixture(t, stores, nil)
			src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
			srcRec := h.record(src)
			stores.mu.Lock()
			stores.agendas[srcRec.WSKey] = "agenda at freeze"
			stores.boards[src] = "board at freeze"
			stores.attachments[src] = []string{"diagram.png"}
			stores.mu.Unlock()
			tc.apply(t, h, stores)

			res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
				SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
			})
			awaitSummaryRequest(t, pool)
			releaseSummaryPool(pool)
			failed := waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseFailed)
			if failed.Snapshot != nil || failed.Continuity != nil || failed.TargetKey != "" {
				t.Fatalf("failed row retained evidence: %+v", failed)
			}
			waitMigrationJobReleased(t, h, res.JobID, src)
			stores.mu.Lock()
			discards := append([]MigrationSessionRef(nil), stores.discardCalls...)
			transfers := len(stores.transferCalls)
			stores.mu.Unlock()
			if len(discards) != 1 || discards[0].ReplyID != res.ReplyID {
				t.Fatalf("DiscardDestination calls = %+v, want [%s]", discards, res.ReplyID)
			}
			if transfers != 0 {
				t.Fatalf("failed Move transferred mail %d times", transfers)
			}
			assertNoMigrationDestination(t, h, res.ReplyID)
			if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
				t.Fatal("failed Move did not leave the source open")
			}
			if _, ok := h.runner.MailRedirect(src); ok {
				t.Fatal("failed Move left a redirect")
			}
			rec := h.record(src)
			if rec.ClosedAt != "" || rec.RetiredNonRecoverable || rec.RedirectTo != "" {
				t.Fatalf("failed Move retired the source: %+v", rec)
			}
			stores.mu.Lock()
			if stores.agendas[res.ReplyID] != "" || stores.boards[res.ReplyID] != "" || len(stores.attachments[res.ReplyID]) != 0 {
				t.Fatalf("failed Move left destination stores: %+v", stores)
			}
			stores.mu.Unlock()
		})
	}
}

func TestSessionMigrationJobsMoveDurableCancelBeforeInput(t *testing.T) {
	for _, stage := range []string{"fold", "copy"} {
		for _, input := range []string{"send", "pageinput"} {
			t.Run(stage+"/"+input, func(t *testing.T) {
				stores := &fakeMigrationStores{}
				var jobID string
				var observedPhase string
				configure := func(h *leadHarness, store *wsmeta.Store) {
					observe := func() {
						row, found, err := store.SessionMigrationJob(context.Background(), jobID)
						if err != nil || !found {
							observedPhase = fmt.Sprintf("read found=%v err=%v", found, err)
							return
						}
						observedPhase = row.Phase
					}
					h.opts.sendAdmitting = func(string) { observe() }
					h.opts.pageInputAdmitting = func(string) { observe() }
				}
				h, pool, store := newMigrationJobFixture(t, stores, configure)
				src, holder := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")

				copyEntered := make(chan struct{})
				copyRelease := make(chan struct{})
				var copyOnce, releaseOnce sync.Once
				if stage == "copy" {
					stores.onCopyAttachments = func(_, _ string) error {
						copyOnce.Do(func() { close(copyEntered) })
						<-copyRelease
						return nil
					}
					t.Cleanup(func() { releaseOnce.Do(func() { close(copyRelease) }) })
				}

				res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
					SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
				})
				jobID = res.JobID
				awaitSummaryRequest(t, pool)
				if stage == "copy" {
					releaseSummaryPool(pool)
					wstestutil.WaitSignal(t, "move copy hook", copyEntered)
				}

				switch input {
				case "send":
					if _, err := h.runner.Send(src, "input during move"); err != nil {
						t.Fatalf("Send during Move preparation: %v", err)
					}
					waitMigrationInput(t, h, holder, "input during move")
					h.holders.out(holder,
						stateLine(HarnessRunning),
						replyLine("u2", "input handled after cancel"),
						resultLine(),
						stateLine(HarnessIdle),
					)
					h.idle(src)
				case "pageinput":
					wrote := false
					if err := h.runner.PageInput(src, func() bool {
						wrote = true
						return true
					}); err != nil {
						t.Fatalf("PageInput during Move preparation: %v", err)
					}
					if !wrote {
						t.Fatal("PageInput callback did not run after durable cancel")
					}
				}
				if observedPhase != wsmeta.SessionMigrationPhaseCanceled {
					t.Fatalf("input hook observed row phase %q, want canceled (durable cancel must precede input)", observedPhase)
				}
				row := migrationJobRow(t, store, jobID)
				if row.Phase != wsmeta.SessionMigrationPhaseCanceled || row.Snapshot != nil || row.Continuity != nil || row.TargetKey != "" {
					t.Fatalf("canceled row = %+v", row)
				}
				if c := h.runner.resident(src); c == nil || c.migrationHold.Load() {
					t.Fatal("durable cancel did not release the source hold")
				}
				if views := h.runner.SessionMigrationViews(); func() bool {
					v, live := findMigrationView(views, jobID)
					return live && !migrationPhaseTerminal(v.Status)
				}() {
					t.Fatalf("canceled job exposed as an active view: %+v", h.runner.SessionMigrationViews())
				}
				if _, ok := h.runner.MailRedirect(src); ok {
					t.Fatal("canceled Move recorded a redirect")
				}

				if stage == "fold" {
					wstestutil.WaitSignal(t, "stale fold canceled", pool.canceled)
				} else {
					releaseOnce.Do(func() { close(copyRelease) })
					wstestutil.Wait(t, "stale copy rollback", func() (bool, string) {
						stores.mu.Lock()
						discards := len(stores.discardCalls)
						stores.mu.Unlock()
						resident := h.runner.resident(res.ReplyID) != nil
						return discards >= 1 && !resident, fmt.Sprintf("discards=%d resident=%v", discards, resident)
					})
				}
				waitMigrationJobReleased(t, h, jobID, src)
				if got := migrationJobRow(t, store, jobID).Phase; got != wsmeta.SessionMigrationPhaseCanceled {
					t.Fatalf("stale fold/copy changed canceled row phase to %q", got)
				}
				assertNoMigrationDestination(t, h, res.ReplyID)
				stores.mu.Lock()
				if len(stores.transferCalls) != 0 || stores.boards[res.ReplyID] != "" || stores.agendas[res.ReplyID] != "" ||
					len(stores.attachments[res.ReplyID]) != 0 {
					t.Fatalf("stale fold/copy published destination data: transfers=%v boards=%v agendas=%v attachments=%v",
						stores.transferCalls, stores.boards, stores.agendas, stores.attachments)
				}
				stores.mu.Unlock()
				if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
					t.Fatal("canceled Move disturbed the source")
				}
				rd, err := h.runner.SessionMigrationReadiness(context.Background(), src)
				if err != nil || !rd.MoveReady {
					t.Fatalf("source readiness after cancel = (%+v, %v), want MoveReady", rd, err)
				}
			})
		}
	}
}

func TestSessionMigrationJobsExplicitCancelDuringFoldIsDurable(t *testing.T) {
	for _, bySource := range []bool{false, true} {
		name := "by job"
		if bySource {
			name = "by source"
		}
		t.Run(name, func(t *testing.T) {
			stores := &fakeMigrationStores{}
			h, pool, store := newMigrationJobFixture(t, stores, nil)
			src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
			res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
				SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
			})
			awaitSummaryRequest(t, pool)
			var err error
			if bySource {
				err = h.runner.CancelSessionMigrationForSource(src)
			} else {
				err = h.runner.CancelSessionMigration(res.JobID)
			}
			if err != nil {
				t.Fatalf("explicit cancel: %v", err)
			}
			row := migrationJobRow(t, store, res.JobID)
			if row.Phase != wsmeta.SessionMigrationPhaseCanceled || row.Snapshot != nil || row.Continuity != nil || row.TargetKey != "" {
				t.Fatalf("explicitly canceled row = %+v", row)
			}
			wstestutil.WaitSignal(t, "stale fold canceled", pool.canceled)
			waitMigrationJobReleased(t, h, res.JobID, src)
			assertNoMigrationDestination(t, h, res.ReplyID)
			if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
				t.Fatal("explicit cancel disturbed the source")
			}
			if _, ok := h.runner.MailRedirect(src); ok {
				t.Fatal("explicit cancel left a redirect")
			}
		})
	}
}
