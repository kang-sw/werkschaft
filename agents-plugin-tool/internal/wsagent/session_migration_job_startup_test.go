package wsagent

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// stopMigrationJobRunner closes the current runner as a daemon shutdown or
// crash would and clears the harness pointer so restartMigrationJobRunner can
// start a fresh runner over the same durable store.
func stopMigrationJobRunner(h *leadHarness) {
	if h == nil || h.runner == nil {
		return
	}
	h.runner.Close()
	h.runner = nil
}

func createMigrationJobRow(t *testing.T, store *wsmeta.Store, row wsmeta.SessionMigrationJob) {
	t.Helper()
	if err := store.CreateSessionMigrationJob(context.Background(), row); err != nil {
		t.Fatalf("CreateSessionMigrationJob(%s): %v", row.JobID, err)
	}
}

func mintMigrationTarget(t *testing.T, h *leadHarness, root string) (string, string) {
	t.Helper()
	key, id, err := h.runner.mintMigrationDestination(root, false)
	if err != nil {
		t.Fatalf("mintMigrationDestination(%s): %v", root, err)
	}
	return key, id
}

func assertNoMigrationPoolRequest(t *testing.T, pool *controlledSummaryPool) {
	t.Helper()
	pool.mu.Lock()
	n := len(pool.requests)
	pool.mu.Unlock()
	if n != 0 {
		t.Fatalf("summary pool received %d requests, want none", n)
	}
}

// TestSessionMigrationJobStartupResumesFrozenFold proves that shutdown during
// the paused fold leaves the durable row resumable, and that real startup
// reconciliation resumes the exact frozen LLM prompt on a fresh source actor
// with nonzero counters, restoring the Move hold before resumed work.
func TestSessionMigrationJobStartupResumesFrozenFold(t *testing.T) {
	for _, mode := range []wsdashboard.SessionMigrationMode{wsdashboard.MigrationClone, wsdashboard.MigrationMove} {
		for _, enabled := range []bool{false, true} {
			name := string(mode) + "/off"
			if enabled {
				name = string(mode) + "/on"
			}
			t.Run(name, func(t *testing.T) {
				stores := &fakeMigrationStores{
					agendas: map[string]string{}, boards: map[string]string{}, attachments: map[string][]string{},
				}
				h, pool, store := newMigrationJobFixture(t, stores, nil)
				src, _ := settleMigrationLeadWithPreRouter(t, h, enabled, "pre-freeze task alpha", "pre-freeze answer beta")
				if rec := h.record(src); rec.UserMessagePreRouter != enabled {
					t.Fatalf("source pre-router = %v, want %v", rec.UserMessagePreRouter, enabled)
				}
				targetRoot := t.TempDir()
				res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
					SourceReplyID: src, Mode: mode, TargetRoot: targetRoot,
				})
				req := awaitSummaryRequest(t, pool)
				frozenPrompt := req.Prompt
				if !strings.Contains(frozenPrompt, "pre-freeze task alpha") {
					t.Fatalf("frozen fold prompt missing source dialog:\n%s", frozenPrompt)
				}
				row := migrationJobRow(t, store, res.JobID)
				if row.Phase != wsmeta.SessionMigrationPhaseSummarizing {
					t.Fatalf("paused fold row phase = %q, want summarizing", row.Phase)
				}
				if len(row.Snapshot) == 0 || row.RestartResumeCount != 0 {
					t.Fatalf("paused fold row = %+v", row)
				}
				assertFrozenPreRouterSnapshot(t, row, enabled)
				if mode == wsdashboard.MigrationMove && len(row.Continuity) == 0 {
					t.Fatal("Move admission did not persist continuity evidence")
				}
				srcConv := h.runner.resident(src)
				if srcConv == nil {
					t.Fatal("source conversation missing before shutdown")
				}
				if srcConv.record().Sends == 0 {
					t.Fatal("source fixture did not establish nonzero send counters")
				}
				if mode == wsdashboard.MigrationMove && !srcConv.migrationHold.Load() {
					t.Fatal("Move admission did not hold the source before the fold")
				}
				if mode == wsdashboard.MigrationClone && srcConv.migrationHold.Load() {
					t.Fatal("Clone admission installed a Move hold")
				}
				if mode == wsdashboard.MigrationClone {
					// A resumed Clone follows the persisted frozen snapshot, not a
					// post-freeze source mode toggle.
					if _, err := h.runner.SetUserMessagePreRouter(src, !enabled); err != nil {
						t.Fatalf("post-freeze SetUserMessagePreRouter: %v", err)
					}
					if rec := h.record(src); rec.UserMessagePreRouter != !enabled {
						t.Fatalf("source post-freeze pre-router = %v, want %v", rec.UserMessagePreRouter, !enabled)
					}
					assertFrozenPreRouterSnapshot(t, migrationJobRow(t, store, res.JobID), enabled)
				}

				stopMigrationJobRunner(h)
				afterStop := migrationJobRow(t, store, res.JobID)
				if afterStop.Phase != wsmeta.SessionMigrationPhaseSummarizing || len(afterStop.Snapshot) == 0 ||
					afterStop.RestartResumeCount != 0 || afterStop.Fallback ||
					(mode == wsdashboard.MigrationMove && len(afterStop.Continuity) == 0) {
					t.Fatalf("shutdown did not leave the frozen job resumable: %+v", afterStop)
				}
				assertFrozenPreRouterSnapshot(t, afterStop, enabled)

				pool2 := restartMigrationJobRunner(t, h, store)
				resumed := awaitSummaryRequest(t, pool2)
				if resumed.Prompt != frozenPrompt {
					t.Fatalf("resumed fold prompt changed across restart:\nwant=%s\ngot=%s", frozenPrompt, resumed.Prompt)
				}
				wstestutil.Wait(t, "restart resume count", func() (bool, string) {
					r := migrationJobRow(t, store, res.JobID)
					return r.RestartResumeCount == 1 && r.Phase == wsmeta.SessionMigrationPhaseSummarizing,
						"count=" + strconv.Itoa(r.RestartResumeCount) + " phase=" + r.Phase
				})

				runner := h.runner
				runner.migrationJobsMu.Lock()
				job := runner.migrationJobsBySource[src]
				runner.migrationJobsMu.Unlock()
				if job == nil {
					t.Fatal("rehydrated job missing after restart")
				}
				job.mu.Lock()
				boundConv, snap := job.sourceConv, job.turnSnap
				job.mu.Unlock()
				conv := runner.resident(src)
				if conv == nil || boundConv != conv {
					t.Fatalf("startup binding sourceConv=%p, want restored actor %p", boundConv, conv)
				}
				if snap.source != conv {
					t.Fatal("startup binding did not capture the restored actor turn snapshot")
				}
				current := conv.migrationTurnSnapNow()
				if current.sends == 0 || snap.sends != current.sends || snap.sends == 0 ||
					snap.pageInputs != current.pageInputs || snap.turnGen > current.turnGen || snap.cmpGeneration != current.cmpGeneration {
					t.Fatalf("startup binding snapshot = %+v, want restored nonzero counters %+v", snap, current)
				}
				if mode == wsdashboard.MigrationMove && !conv.migrationHold.Load() {
					t.Fatal("Move hold was not restored on the source actor before resumed work")
				}
				if mode == wsdashboard.MigrationClone && conv.migrationHold.Load() {
					t.Fatal("Clone restart installed a Move hold")
				}

				releaseSummaryPool(pool2)
				done := waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseCompleted)
				if done.RestartResumeCount != 1 || done.Fallback || done.Snapshot != nil || done.Continuity != nil || done.TargetKey != "" {
					t.Fatalf("completed resumed row = %+v", done)
				}
				wstestutil.Wait(t, "resumed destination resident", func() (bool, string) {
					return h.runner.resident(res.ReplyID) != nil, "destination not resident"
				})
				waitMigrationJobReleased(t, h, res.JobID, src)

				dstRec := h.record(res.ReplyID)
				if dstRec.PendingCompaction == nil || !strings.Contains(dstRec.PendingCompaction.Note, "pooled unique checkpoint") {
					t.Fatalf("resumed destination checkpoint = %+v, want pooled summary", dstRec.PendingCompaction)
				}
				if dstRec.MigrationNotice == nil || dstRec.MigrationNotice.Mode != string(mode) || dstRec.MigrationNotice.SourceReplyID != src {
					t.Fatalf("resumed destination notice = %+v", dstRec.MigrationNotice)
				}
				assertDestinationPreRouter(t, h, res.ReplyID, enabled)
				if mode == wsdashboard.MigrationClone {
					if rec := h.record(src); rec.UserMessagePreRouter != !enabled {
						t.Fatalf("restored source pre-router = %v, want %v", rec.UserMessagePreRouter, !enabled)
					}
					if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
						t.Fatal("resumed Clone disturbed the source")
					}
				} else {
					if h.runner.resident(src) != nil || !h.runner.RetiredByMove(src) {
						t.Fatal("resumed Move did not retire the source")
					}
					if target, ok := h.runner.MailRedirect(src); !ok || target != res.ReplyID {
						t.Fatalf("resumed Move redirect = (%q, %v), want %q", target, ok, res.ReplyID)
					}
				}
			})
		}
	}
}

// TestSessionMigrationJobStartupMoveRefusesChangedPreRouterBeforeFold toggles
// the source mode after admission, restarts the daemon, and proves the resumed
// Move refuses at the common pre-fold continuity guard without issuing any
// resumed inference, while keeping the source and persisted toggle usable.
func TestSessionMigrationJobStartupMoveRefusesChangedPreRouterBeforeFold(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "off"
		if enabled {
			name = "on"
		}
		t.Run(name, func(t *testing.T) {
			stores := &fakeMigrationStores{
				agendas: map[string]string{}, boards: map[string]string{}, attachments: map[string][]string{},
				mailQueues: map[string][]string{},
			}
			h, pool, store := newMigrationJobFixture(t, stores, nil)
			src, _ := settleMigrationLeadWithPreRouter(t, h, enabled, "pre-freeze task alpha", "pre-freeze answer beta")
			res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
				SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
			})
			awaitSummaryRequest(t, pool)
			if _, err := h.runner.SetUserMessagePreRouter(src, !enabled); err != nil {
				t.Fatalf("toggle source pre-router during paused fold: %v", err)
			}
			assertSourcePreRouter(t, h, src, !enabled)

			stopMigrationJobRunner(h)
			pool2 := restartMigrationJobRunner(t, h, store)
			failed := waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseFailed)
			assertNoMigrationPoolRequest(t, pool2)
			if failed.Snapshot != nil || failed.Continuity != nil || failed.TargetKey != "" {
				t.Fatalf("startup-refused Move retained staged evidence: %+v", failed)
			}
			waitMigrationJobReleased(t, h, res.JobID, src)
			assertNoMigrationDestination(t, h, res.ReplyID)
			stores.mu.Lock()
			if len(stores.discardCalls) != 0 || len(stores.transferCalls) != 0 ||
				len(stores.moveFences) != 0 || len(stores.mailReceipts) != 0 ||
				len(stores.boards) != 0 || len(stores.attachments) != 0 || len(stores.agendas) != 0 {
				t.Fatalf("startup-refused Move left staged state: discards=%+v transfers=%d fences=%v receipts=%v boards=%v attachments=%v agendas=%v",
					stores.discardCalls, len(stores.transferCalls), stores.moveFences, stores.mailReceipts,
					stores.boards, stores.attachments, stores.agendas)
			}
			stores.mu.Unlock()
			assertRefusedMoveSourceUsable(t, h, src, !enabled)
		})
	}
}

// TestSessionMigrationJobStartupMoveWaitsForDelayedQuietReplay pins the
// startup Move replay baseline: the source fixture persists its idle holder
// cursor, yet attaching still replays its nonempty historical ring as quiet
// records. A quiet TurnStart advances turnGen during replay, so Move must
// hold the source and wait for replay to settle before taking its baseline
// and resuming the fold; taking the baseline before replay would refuse the
// resumed Move at publication.
func TestSessionMigrationJobStartupMoveWaitsForDelayedQuietReplay(t *testing.T) {
	stores := &fakeMigrationStores{
		agendas: map[string]string{}, boards: map[string]string{}, attachments: map[string][]string{},
	}
	h, pool, store := newMigrationJobFixture(t, stores, nil)
	src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
	srcRec := h.record(src)
	if srcRec.HolderSeq == 0 || srcRec.HolderID == "" {
		t.Fatalf("fixture did not persist the idle holder cursor: holder=%q seq=%d", srcRec.HolderID, srcRec.HolderSeq)
	}
	res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
		SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
	})
	awaitSummaryRequest(t, pool)
	holder := h.holder(src)
	h.holders.set(func() {
		if h.holders.holders[holder] == nil {
			t.Fatalf("missing source holder %s", holder)
		}
		h.holders.holders[holder].holdFrom = 1
	})
	stopMigrationJobRunner(h)

	pool2 := restartMigrationJobRunner(t, h, store)
	var beforeGen uint64
	wstestutil.Wait(t, "restored Move source held during delayed quiet replay", func() (bool, string) {
		c := h.runner.resident(src)
		if c == nil {
			return false, "source conversation not resident"
		}
		var replaying, held bool
		var gen uint64
		if !c.do(func() {
			replaying, held, gen = c.replaying, c.migrationHold.Load(), c.turnGen.Load()
		}) {
			return false, "source actor closed"
		}
		beforeGen = gen
		return replaying && held, "replaying=" + strconv.FormatBool(replaying) + " held=" + strconv.FormatBool(held) + " turnGen=" + strconv.FormatUint(gen, 10)
	})
	if row := migrationJobRow(t, store, res.JobID); migrationPhaseTerminal(row.Phase) {
		t.Fatalf("Move settled before replay: %+v", row)
	}

	h.holders.releaseHeld(holder)
	wstestutil.Wait(t, "quiet historical replay advanced turnGen and settled", func() (bool, string) {
		c := h.runner.resident(src)
		if c == nil {
			return false, "source conversation missing"
		}
		var replaying bool
		var gen uint64
		if !c.do(func() { replaying, gen = c.replaying, c.turnGen.Load() }) {
			return false, "source actor closed"
		}
		return !replaying && gen > beforeGen, "replaying=" + strconv.FormatBool(replaying) +
			" turnGen=" + strconv.FormatUint(gen, 10) + " before=" + strconv.FormatUint(beforeGen, 10)
	})

	resumed := awaitSummaryRequest(t, pool2)
	if !strings.Contains(resumed.Prompt, "pre-freeze task alpha") {
		t.Fatalf("resumed Move fold missing source dialog:\n%s", resumed.Prompt)
	}
	wstestutil.Wait(t, "Move resumed after replay", func() (bool, string) {
		r := migrationJobRow(t, store, res.JobID)
		return r.RestartResumeCount == 1 && r.Phase == wsmeta.SessionMigrationPhaseSummarizing,
			"count=" + strconv.Itoa(r.RestartResumeCount) + " phase=" + r.Phase
	})
	c := h.runner.resident(src)
	if c == nil {
		t.Fatal("source conversation missing while resumed fold paused")
	}
	var held bool
	if !c.do(func() { held = c.migrationHold.Load() }) || !held {
		t.Fatal("Move hold was not kept while resumed fold paused after replay")
	}

	releaseSummaryPool(pool2)
	done := waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseCompleted)
	if done.Fallback || done.RestartResumeCount != 1 || done.Snapshot != nil || done.Continuity != nil || done.TargetKey != "" {
		t.Fatalf("resumed Move row = %+v", done)
	}
	waitMigrationJobReleased(t, h, res.JobID, src)
	if h.runner.resident(src) != nil || !h.runner.RetiredByMove(src) {
		t.Fatal("resumed Move did not retire the source")
	}
	if target, ok := h.runner.MailRedirect(src); !ok || target != res.ReplyID {
		t.Fatalf("resumed Move redirect = (%q, %v), want %q", target, ok, res.ReplyID)
	}
}

// TestSessionMigrationJobStartupRestartCapFallsBackMechanically interrupts the
// resumed fold at every allowed attempt, then proves the capped restart takes
// the deterministic mechanical path without invoking the summary pool again.
func TestSessionMigrationJobStartupRestartCapFallsBackMechanically(t *testing.T) {
	for _, mode := range []wsdashboard.SessionMigrationMode{wsdashboard.MigrationClone, wsdashboard.MigrationMove} {
		t.Run(string(mode), func(t *testing.T) {
			stores := &fakeMigrationStores{
				agendas: map[string]string{}, boards: map[string]string{}, attachments: map[string][]string{},
			}
			h, pool, store := newMigrationJobFixture(t, stores, nil)
			src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
			res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
				SourceReplyID: src, Mode: mode, TargetRoot: t.TempDir(),
			})
			awaitSummaryRequest(t, pool)
			stopMigrationJobRunner(h)

			for attempt := 1; attempt <= migrationRestartResumeMaxAttempts; attempt++ {
				next := restartMigrationJobRunner(t, h, store)
				awaitSummaryRequest(t, next)
				wstestutil.Wait(t, "restart resume count", func() (bool, string) {
					r := migrationJobRow(t, store, res.JobID)
					return r.RestartResumeCount == attempt && r.Phase == wsmeta.SessionMigrationPhaseSummarizing,
						"count=" + strconv.Itoa(r.RestartResumeCount) + " phase=" + r.Phase
				})
				stopMigrationJobRunner(h)
			}

			finalPool := restartMigrationJobRunner(t, h, store)
			var done wsmeta.SessionMigrationJob
			wstestutil.Wait(t, "capped job terminal", func() (bool, string) {
				r := migrationJobRow(t, store, res.JobID)
				if migrationPhaseTerminal(r.Phase) {
					done = r
					return true, "phase=" + r.Phase
				}
				return false, "phase=" + r.Phase
			})
			if done.Phase != wsmeta.SessionMigrationPhaseCompleted {
				t.Fatalf("capped job phase = %q, want completed; row=%+v log:\n%s", done.Phase, done, h.log.String())
			}
			if !done.Fallback || done.RestartResumeCount != migrationRestartResumeMaxAttempts ||
				done.Snapshot != nil || done.Continuity != nil || done.TargetKey != "" {
				t.Fatalf("capped mechanical row = %+v", done)
			}
			assertNoMigrationPoolRequest(t, finalPool)
			wstestutil.Wait(t, "mechanical destination resident", func() (bool, string) {
				return h.runner.resident(res.ReplyID) != nil, "destination not resident"
			})
			waitMigrationJobReleased(t, h, res.JobID, src)
			if h.record(res.ReplyID).PendingCompaction == nil {
				t.Fatal("mechanical destination missing checkpoint")
			}
			if mode == wsdashboard.MigrationClone {
				if h.runner.resident(src) == nil || h.runner.RetiredByMove(src) {
					t.Fatal("capped mechanical Clone disturbed the source")
				}
			} else if h.runner.resident(src) != nil || !h.runner.RetiredByMove(src) {
				t.Fatal("capped mechanical Move did not retire the source")
			}
		})
	}
}

// TestSessionMigrationJobStartupMalformedAndCorruptRowsAbortCleanly covers
// corrupt snapshot/continuity evidence and invalid persisted identity: each
// row must fail cleanly with cleared evidence, no LLM call, and no destination.
func TestSessionMigrationJobStartupMalformedAndCorruptRowsAbortCleanly(t *testing.T) {
	t.Run("corrupt_snapshot", func(t *testing.T) {
		stores := &fakeMigrationStores{}
		h, _, store := newMigrationJobFixture(t, stores, nil)
		src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
		targetRoot := t.TempDir()
		key, targetID := mintMigrationTarget(t, h, targetRoot)
		stopMigrationJobRunner(h)
		createMigrationJobRow(t, store, wsmeta.SessionMigrationJob{
			JobID: "mig-corrupt-snapshot", SourceReplyID: src, TargetReplyID: targetID,
			Mode: string(wsdashboard.MigrationClone), TargetRoot: targetRoot,
			Phase: wsmeta.SessionMigrationPhaseSummarizing, TargetKey: key,
			Snapshot: []byte("{not-json"),
		})
		pool := restartMigrationJobRunner(t, h, store)
		failed := waitMigrationJobPhase(t, store, "mig-corrupt-snapshot", wsmeta.SessionMigrationPhaseFailed)
		assertTerminalJobCleared(t, failed, 0, false)
		assertNoMigrationPoolRequest(t, pool)
		waitMigrationJobReleased(t, h, "mig-corrupt-snapshot", src)
		assertStartupSourceOpen(t, h, src)
		assertNoMigrationDestination(t, h, targetID)
	})

	t.Run("corrupt_continuity", func(t *testing.T) {
		stores := &fakeMigrationStores{}
		h, pool, store := newMigrationJobFixture(t, stores, nil)
		src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
		res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
			SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
		})
		awaitSummaryRequest(t, pool)
		original := migrationJobRow(t, store, res.JobID)
		snapshot := append([]byte(nil), original.Snapshot...)
		targetRoot := t.TempDir()
		key, targetID := mintMigrationTarget(t, h, targetRoot)
		stopMigrationJobRunner(h)
		changed, err := store.TransitionSessionMigrationJob(context.Background(), original.JobID, original.Phase, wsmeta.SessionMigrationPhaseFailed, false)
		if err != nil || !changed {
			t.Fatalf("retire original paused row: changed=%v err=%v", changed, err)
		}
		createMigrationJobRow(t, store, wsmeta.SessionMigrationJob{
			JobID: "mig-corrupt-continuity", SourceReplyID: src, TargetReplyID: targetID,
			Mode: string(wsdashboard.MigrationMove), TargetRoot: targetRoot,
			Phase: wsmeta.SessionMigrationPhaseSummarizing, TargetKey: key,
			Snapshot: snapshot, Continuity: []byte("{not-json"),
		})
		nextPool := restartMigrationJobRunner(t, h, store)
		failed := waitMigrationJobPhase(t, store, "mig-corrupt-continuity", wsmeta.SessionMigrationPhaseFailed)
		assertTerminalJobCleared(t, failed, 0, false)
		assertNoMigrationPoolRequest(t, nextPool)
		waitMigrationJobReleased(t, h, "mig-corrupt-continuity", src)
		assertStartupSourceOpen(t, h, src)
		assertNoMigrationDestination(t, h, targetID)
	})

	t.Run("invalid_target_key", func(t *testing.T) {
		stores := &fakeMigrationStores{}
		h, _, store := newMigrationJobFixture(t, stores, nil)
		src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
		targetRoot := t.TempDir()
		_, targetID := mintMigrationTarget(t, h, targetRoot)
		stopMigrationJobRunner(h)
		createMigrationJobRow(t, store, wsmeta.SessionMigrationJob{
			JobID: "mig-invalid-target-key", SourceReplyID: src, TargetReplyID: targetID,
			Mode: string(wsdashboard.MigrationClone), TargetRoot: targetRoot,
			Phase: wsmeta.SessionMigrationPhasePreparing, TargetKey: "wrong-target-key",
		})
		pool := restartMigrationJobRunner(t, h, store)
		failed := waitMigrationJobPhase(t, store, "mig-invalid-target-key", wsmeta.SessionMigrationPhaseFailed)
		assertTerminalJobCleared(t, failed, 0, false)
		assertNoMigrationPoolRequest(t, pool)
		waitMigrationJobReleased(t, h, "mig-invalid-target-key", src)
		assertStartupSourceOpen(t, h, src)
		assertNoMigrationDestination(t, h, targetID)
	})
}

// TestSessionMigrationJobStartupPublishingRecovery verifies publishing rows
// complete only for a committed destination and otherwise fail without
// resuming LLM work or leaving a half-published Move destination open.
func TestSessionMigrationJobStartupPublishingRecovery(t *testing.T) {
	t.Run("committed_clone", func(t *testing.T) {
		stores := &fakeMigrationStores{}
		h, _, store := newMigrationJobFixture(t, stores, nil)
		src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
		dst := h.lead(BackendClaude, LeadOptions{Label: "Committed Clone Destination"})
		dstRec := h.record(dst.ID)
		stopMigrationJobRunner(h)
		createMigrationJobRow(t, store, wsmeta.SessionMigrationJob{
			JobID: "mig-publish-commit-clone", SourceReplyID: src, TargetReplyID: dst.ID,
			Mode: string(wsdashboard.MigrationClone), TargetRoot: dstRec.Root,
			Phase: wsmeta.SessionMigrationPhasePublishing, TargetKey: dstRec.WSKey,
		})
		pool := restartMigrationJobRunner(t, h, store)
		done := waitMigrationJobPhase(t, store, "mig-publish-commit-clone", wsmeta.SessionMigrationPhaseCompleted)
		assertTerminalJobCleared(t, done, 0, false)
		assertNoMigrationPoolRequest(t, pool)
		assertStartupSourceOpen(t, h, src)
		if h.runner.resident(dst.ID) == nil || h.state(dst.ID).Status == StatusClosed {
			t.Fatal("committed Clone destination was not restored open")
		}
	})

	t.Run("committed_move", func(t *testing.T) {
		stores := &fakeMigrationStores{}
		h, _, store := newMigrationJobFixture(t, stores, nil)
		src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
		dst := h.lead(BackendClaude, LeadOptions{Label: "Committed Move Destination"})
		dstRec := h.record(dst.ID)
		stopMigrationJobRunner(h)
		mutateMetaRecord(t, store, dst.ID, func(rec *Record) {
			rec.MigrationNotice = &MigrationNotice{Mode: string(wsdashboard.MigrationMove), SourceReplyID: src}
		})
		putMoveTombstone(t, store, src, dst.ID)
		createMigrationJobRow(t, store, wsmeta.SessionMigrationJob{
			JobID: "mig-publish-commit-move", SourceReplyID: src, TargetReplyID: dst.ID,
			Mode: string(wsdashboard.MigrationMove), TargetRoot: dstRec.Root,
			Phase: wsmeta.SessionMigrationPhasePublishing, TargetKey: dstRec.WSKey,
		})
		pool := restartMigrationJobRunner(t, h, store)
		done := waitMigrationJobPhase(t, store, "mig-publish-commit-move", wsmeta.SessionMigrationPhaseCompleted)
		assertTerminalJobCleared(t, done, 0, false)
		assertNoMigrationPoolRequest(t, pool)
		if h.runner.resident(src) != nil || !h.runner.RetiredByMove(src) {
			t.Fatal("committed Move source was not retired")
		}
		if h.runner.resident(dst.ID) == nil || h.state(dst.ID).Status == StatusClosed {
			t.Fatal("committed Move destination was not restored open")
		}
	})

	t.Run("uncommitted_clone", func(t *testing.T) {
		stores := &fakeMigrationStores{}
		h, _, store := newMigrationJobFixture(t, stores, nil)
		src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
		targetRoot := t.TempDir()
		key, targetID := mintMigrationTarget(t, h, targetRoot)
		stopMigrationJobRunner(h)
		createMigrationJobRow(t, store, wsmeta.SessionMigrationJob{
			JobID: "mig-publish-fail-clone", SourceReplyID: src, TargetReplyID: targetID,
			Mode: string(wsdashboard.MigrationClone), TargetRoot: targetRoot,
			Phase: wsmeta.SessionMigrationPhasePublishing, TargetKey: key,
		})
		pool := restartMigrationJobRunner(t, h, store)
		failed := waitMigrationJobPhase(t, store, "mig-publish-fail-clone", wsmeta.SessionMigrationPhaseFailed)
		assertTerminalJobCleared(t, failed, 0, false)
		assertNoMigrationPoolRequest(t, pool)
		assertStartupSourceOpen(t, h, src)
		assertNoMigrationDestination(t, h, targetID)
	})

	t.Run("uncommitted_move", func(t *testing.T) {
		stores := &fakeMigrationStores{}
		h, _, store := newMigrationJobFixture(t, stores, nil)
		src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
		dst := h.lead(BackendClaude, LeadOptions{Label: "Abandoned Move Destination"})
		dstRec := h.record(dst.ID)
		stopMigrationJobRunner(h)
		mutateMetaRecord(t, store, dst.ID, func(rec *Record) {
			rec.MigrationNotice = &MigrationNotice{Mode: string(wsdashboard.MigrationMove), SourceReplyID: src}
		})
		createMigrationJobRow(t, store, wsmeta.SessionMigrationJob{
			JobID: "mig-publish-fail-move", SourceReplyID: src, TargetReplyID: dst.ID,
			Mode: string(wsdashboard.MigrationMove), TargetRoot: dstRec.Root,
			Phase: wsmeta.SessionMigrationPhasePublishing, TargetKey: dstRec.WSKey,
		})
		pool := restartMigrationJobRunner(t, h, store)
		failed := waitMigrationJobPhase(t, store, "mig-publish-fail-move", wsmeta.SessionMigrationPhaseFailed)
		assertTerminalJobCleared(t, failed, 0, false)
		assertNoMigrationPoolRequest(t, pool)
		assertStartupSourceOpen(t, h, src)
		if rec := h.record(dst.ID); rec.ClosedAt == "" || h.state(dst.ID).Status != StatusClosed {
			t.Fatalf("uncommitted Move destination survived open: closed=%q", rec.ClosedAt)
		}
		stores.mu.Lock()
		transfers := len(stores.transferCalls)
		stores.mu.Unlock()
		if transfers != 0 {
			t.Fatalf("uncommitted Move transferred mail %d times", transfers)
		}
	})
}

// TestSessionMigrationJobStartupOldDaemonAcceptedInputAbortsMove simulates an
// older daemon accepting Send or PageInput with no Move hold while the new job
// row was durable, then reopens the new daemon: changed continuity must abort
// before any resumed LLM fold or retirement.
func TestSessionMigrationJobStartupOldDaemonAcceptedInputAbortsMove(t *testing.T) {
	for _, kind := range []string{"send", "pageinput"} {
		t.Run(kind, func(t *testing.T) {
			stores := &fakeMigrationStores{}
			h, pool, store := newMigrationJobFixture(t, stores, nil)
			src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
			res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
				SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
			})
			awaitSummaryRequest(t, pool)
			row := migrationJobRow(t, store, res.JobID)
			if row.Phase != wsmeta.SessionMigrationPhaseSummarizing || len(row.Snapshot) == 0 || len(row.Continuity) == 0 {
				t.Fatalf("paused Move row = %+v", row)
			}
			stopMigrationJobRunner(h)

			inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, src))
			if kind == "send" {
				mutateMetaRecord(t, store, src, func(rec *Record) { rec.Sends++ })
				if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"old daemon accepted send"}, User: true}, time.Now()); err != nil {
					t.Fatalf("simulate old daemon Send: %v", err)
				}
			} else {
				if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"old daemon accepted page input"}, User: true}, time.Now()); err != nil {
					t.Fatalf("simulate old daemon PageInput: %v", err)
				}
			}

			pool2 := restartMigrationJobRunner(t, h, store)
			failed := waitMigrationJobPhase(t, store, res.JobID, wsmeta.SessionMigrationPhaseFailed)
			assertTerminalJobCleared(t, failed, 0, false)
			assertNoMigrationPoolRequest(t, pool2)
			waitMigrationJobReleased(t, h, res.JobID, src)
			conv := h.runner.resident(src)
			if conv == nil || conv.migrationHold.Load() || h.runner.RetiredByMove(src) {
				t.Fatal("changed-continuity Move did not leave the source open and unheld")
			}
			if _, ok := h.runner.MailRedirect(src); ok {
				t.Fatal("changed-continuity Move recorded a redirect")
			}
			assertNoMigrationDestination(t, h, res.ReplyID)
			if rec := h.record(src); rec.ClosedAt != "" || rec.RetiredNonRecoverable || rec.RedirectTo != "" {
				t.Fatalf("changed-continuity Move modified the source: %+v", rec)
			}
		})
	}
}

// TestSessionMigrationJobStartupInputCancelCrashBoundaries covers crash
// injection after the durable input-cancellation fence before any input is
// accepted, and after a Send was accepted under that fence.
func TestSessionMigrationJobStartupInputCancelCrashBoundaries(t *testing.T) {
	t.Run("fence_persisted_before_input", func(t *testing.T) {
		stores := &fakeMigrationStores{}
		h, pool, store := newMigrationJobFixture(t, stores, nil)
		src, _ := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
		res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
			SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
		})
		awaitSummaryRequest(t, pool)
		if err := h.runner.CancelSessionMigration(res.JobID); err != nil {
			t.Fatalf("CancelSessionMigration: %v", err)
		}
		canceled := migrationJobRow(t, store, res.JobID)
		if canceled.Phase != wsmeta.SessionMigrationPhaseCanceled {
			t.Fatalf("durable cancel phase = %q, want canceled", canceled.Phase)
		}
		stopMigrationJobRunner(h)

		pool2 := restartMigrationJobRunner(t, h, store)
		if rows, err := store.ActiveSessionMigrationJobs(context.Background(), 50); err != nil || len(rows) != 0 {
			t.Fatalf("canceled row resumed after crash: rows=%+v err=%v", rows, err)
		}
		assertNoMigrationPoolRequest(t, pool2)
		waitMigrationJobReleased(t, h, res.JobID, src)
		assertStartupSourceOpen(t, h, src)
		assertNoMigrationDestination(t, h, res.ReplyID)
		if _, ok := h.runner.MailRedirect(src); ok {
			t.Fatal("canceled Move recorded a redirect after restart")
		}

		// The source is clear for ordinary input after the canceled row reopens.
		holder := h.holder(src)
		h.send(src, "input after canceled fence crash")
		waitMigrationInput(t, h, holder, "input after canceled fence crash")
		h.holders.out(holder,
			stateLine(HarnessRunning),
			replyLine("u2", "answer after canceled fence crash"),
			resultLine(),
			stateLine(HarnessIdle),
		)
		h.idle(src)
	})

	t.Run("accepted_input_after_cancel", func(t *testing.T) {
		stores := &fakeMigrationStores{}
		h, pool, store := newMigrationJobFixture(t, stores, nil)
		src, holder := settleMigrationLead(t, h, "pre-freeze task alpha", "pre-freeze answer beta")
		res := admitMigrationAsync(t, h.runner, wsdashboard.SessionMigrationRequest{
			SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
		})
		awaitSummaryRequest(t, pool)
		if _, err := h.runner.Send(src, "input accepted before crash"); err != nil {
			t.Fatalf("Send during Move preparation: %v", err)
		}
		waitMigrationInput(t, h, holder, "input accepted before crash")
		h.holders.out(holder,
			stateLine(HarnessRunning),
			replyLine("u2", "answer before crash"),
			resultLine(),
			stateLine(HarnessIdle),
		)
		h.idle(src)
		canceled := migrationJobRow(t, store, res.JobID)
		if canceled.Phase != wsmeta.SessionMigrationPhaseCanceled {
			t.Fatalf("accepted input did not leave durable canceled row: %q", canceled.Phase)
		}
		stopMigrationJobRunner(h)

		pool2 := restartMigrationJobRunner(t, h, store)
		assertNoMigrationPoolRequest(t, pool2)
		waitMigrationJobReleased(t, h, res.JobID, src)
		assertStartupSourceOpen(t, h, src)
		assertNoMigrationDestination(t, h, res.ReplyID)
		after := migrationJobRow(t, store, res.JobID)
		if after.Phase != wsmeta.SessionMigrationPhaseCanceled {
			t.Fatalf("canceled row phase after reopen = %q", after.Phase)
		}
		if rec := h.record(src); rec.Sends < 2 || rec.RetiredNonRecoverable || rec.RedirectTo != "" || rec.ClosedAt != "" {
			t.Fatalf("accepted input not preserved across reopen: %+v", rec)
		}
	})
}

func assertTerminalJobCleared(t *testing.T, row wsmeta.SessionMigrationJob, resumeCount int, fallback bool) {
	t.Helper()
	if row.Snapshot != nil || row.Continuity != nil || row.TargetKey != "" ||
		row.RestartResumeCount != resumeCount || row.Fallback != fallback {
		t.Fatalf("terminal job row retained evidence: %+v", row)
	}
}

func assertStartupSourceOpen(t *testing.T, h *leadHarness, src string) {
	t.Helper()
	conv := h.runner.resident(src)
	if conv == nil || conv.migrationHold.Load() || h.runner.RetiredByMove(src) {
		t.Fatal("source conversation is not resident, unheld, and unretired")
	}
	if rec := h.record(src); rec.ClosedAt != "" || rec.RetiredNonRecoverable || rec.RedirectTo != "" {
		t.Fatalf("source record changed after startup abort: %+v", rec)
	}
}
