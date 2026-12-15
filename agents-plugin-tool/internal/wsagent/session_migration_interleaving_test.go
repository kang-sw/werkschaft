package wsagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Only the first call waits. A second synchronous migration must be able to
// reach its own assertion even if the reservation guard regresses.
type migrationGate struct {
	ctx     context.Context
	cancel  context.CancelFunc
	first   atomic.Bool
	entered chan string
	release chan struct{}
	done    chan struct{}
	once    sync.Once
	res     wsdashboard.SessionMigrationResult
	err     error
}

func newMigrationGate(t *testing.T) *migrationGate {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	return &migrationGate{
		ctx: ctx, cancel: cancel,
		entered: make(chan string, 1), release: make(chan struct{}), done: make(chan struct{}),
	}
}

func (g *migrationGate) pause(value string) error {
	if g.first.CompareAndSwap(false, true) {
		g.entered <- value
		select {
		case <-g.release:
		case <-g.ctx.Done():
			return g.ctx.Err()
		}
	}
	return nil
}

func (g *migrationGate) start(t *testing.T, h *leadHarness, src string, mode wsdashboard.SessionMigrationMode) string {
	t.Helper()
	req := wsdashboard.SessionMigrationRequest{SourceReplyID: src, Mode: mode, TargetRoot: t.TempDir()}
	t.Cleanup(func() {
		g.cancel()
		g.finish(t)
	})
	go func() {
		defer close(g.done)
		g.res, g.err = h.runner.ExecuteSessionMigration(g.ctx, req)
	}()
	select {
	case value := <-g.entered:
		return value
	case <-g.done:
		t.Fatalf("%s finished before hook entry: %+v, %v", mode, g.res, g.err)
	case <-g.ctx.Done():
		t.Fatalf("waiting for %s hook entry: %v", mode, g.ctx.Err())
	}
	return ""
}

func (g *migrationGate) finish(t *testing.T) (wsdashboard.SessionMigrationResult, error) {
	t.Helper()
	g.once.Do(func() { close(g.release) })
	wstestutil.WaitSignal(t, "migration worker to exit", g.done)
	g.cancel()
	return g.res, g.err
}

func TestMigrationFirstRestoreWaitsForAgenda(t *testing.T) {
	for _, mode := range []wsdashboard.SessionMigrationMode{wsdashboard.MigrationMove, wsdashboard.MigrationClone} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			gate := newMigrationGate(t)
			stores := &fakeMigrationStores{agendas: make(map[string]string)}
			stores.onCopyAgenda = func(_, dstKey string) error { return gate.pause(dstKey) }
			h := newLeadHarness(t)
			h.opts.SessionMigration = stores
			var restores atomic.Int32
			h.opts.RestoreBundle = func(_, _, key string, cause RestoreCause, _ []AgentChild) (string, error) {
				restores.Add(1)
				stores.mu.Lock()
				defer stores.mu.Unlock()
				return fmt.Sprintf("<ws-restore cause=%q>\nKey=%s\n### agenda:\n%s\n</ws-restore>", cause, key, stores.agendas[key]), nil
			}
			h.start()
			src := h.lead(BackendClaude, LeadOptions{}).ID
			srcKey := h.record(src).WSKey
			const agenda = `{"handoff":"reconcile the cobalt ledger"}`
			stores.agendas[srcKey] = agenda
			key := gate.start(t, h, src, mode)
			dst := h.runner.residentByWSKey(key)
			if dst == nil || key == srcKey || dst.id == src {
				t.Fatalf("expected a distinct resident destination for key %q", key)
			}
			_, err := h.runner.Send(dst.id, "premature message")
			assertHTTPStatus(t, "provisional Send", err, http.StatusConflict)
			err = h.runner.PageInput(dst.id, func() bool { t.Fatal("provisional inbox write"); return false })
			assertHTTPStatus(t, "provisional PageInput", err, http.StatusConflict)
			if _, _, err := h.runner.LookupMailRedirect(dst.id); err == nil {
				t.Fatal("provisional destination accepted direct mail routing")
			}
			_, err = h.runner.CloseConversation(dst.id)
			assertHTTPStatus(t, "provisional CloseConversation", err, http.StatusConflict)

			// The actor takes pending inbox changes before servicing a request.
			// Check both the current state and evidence of any earlier turn.
			var started bool
			if !dst.do(func() {
				dst.mu.Lock()
				defer dst.mu.Unlock()
				started = dst.turn || dst.turnGen.Load() != 0 || dst.proc != nil || dst.sends != 0
			}) || started || restores.Load() != 0 {
				t.Fatalf("destination ran before agenda publication: started=%v restores=%d", started, restores.Load())
			}

			res, err := gate.finish(t)
			if err != nil || res.ReplyID != dst.id || res.SourceRetired != (mode == wsdashboard.MigrationMove) {
				t.Fatalf("migration result=%+v err=%v", res, err)
			}
			if h.runner.resident(dst.id) != dst || dst.migrationHold.Load() {
				t.Fatal("committed destination lost ownership or retained the migration hold")
			}
			if target, wait, err := h.runner.LookupMailRedirect(dst.id); target != "" || wait != nil || err != nil {
				t.Fatalf("released destination route: target=%q wait=%v err=%v", target, wait, err)
			}
			h.send(dst.id, "first accepted message")
			holder := h.holder(dst.id)
			input := waitFirstInput(t, h, holder)
			want := "<ws-restore cause=\"compaction\">\nKey=" + key + "\n### agenda:\n" + agenda
			if !strings.Contains(input, want) || !strings.Contains(input, "first accepted message") ||
				strings.Contains(input, "premature message") || restores.Load() != 1 {
				t.Fatalf("first input with %d restore calls = %q, want %q", restores.Load(), input, want)
			}
			h.holders.out(holder, turnLines("migrated", "u1", "done")...)
			h.idle(dst.id)
			if rec := h.record(dst.id); rec.PendingCompaction != nil || rec.MigrationNotice != nil {
				t.Fatal("first accepted turn did not consume migration restore")
			}
			if _, err := h.runner.CloseConversation(dst.id); err != nil {
				t.Fatalf("close after commit: %v", err)
			}
		})
	}
}

type migrationLeaseGate struct {
	*fakeMigrationStores
	gate *migrationGate
}

func (s migrationLeaseGate) LeasedWorktrees(ctx context.Context, root string, keys []string) ([]string, error) {
	if err := s.gate.pause(root); err != nil {
		return nil, err
	}
	return s.fakeMigrationStores.LeasedWorktrees(ctx, root, keys)
}

type migrationAuditGate struct {
	unavailableAuditWindow
	gate  *migrationGate
	armed atomic.Bool
}

func (a *migrationAuditGate) CurrentWindow(ctx context.Context, id string, limits wsauditstore.WindowReadLimits) (wsauditstore.CompactionWindow, error) {
	if a.armed.Load() {
		if err := a.gate.pause(id); err != nil {
			return wsauditstore.CompactionWindow{}, err
		}
	}
	return a.unavailableAuditWindow.CurrentWindow(ctx, id, limits)
}

func TestMigrationCloneRejectsSnapshotInterference(t *testing.T) {
	for _, stage := range []string{"lease scan", "audit read"} {
		for _, race := range []string{"live turn", "settled turn", "compaction", "cancelled compaction"} {
			t.Run(stage+"/"+race, func(t *testing.T) {
				t.Parallel()
				h := newLeadHarness(t)
				gate := newMigrationGate(t)
				stores := &fakeMigrationStores{}
				audit := &migrationAuditGate{gate: gate}
				h.opts.SessionMigration = stores
				if stage == "lease scan" {
					h.opts.SessionMigration = migrationLeaseGate{stores, gate}
				} else {
					h.opts.AuditWindow = audit
				}
				setNativeLeadCompaction(t, h)
				reg := h.opts.Backends[BackendClaude]
				reg.Catalog = ClaudeCatalog()
				h.opts.Backends[BackendClaude] = reg
				h.start()
				src, holder := h.settledLead()
				audit.armed.Store(true)
				gate.start(t, h, src, wsdashboard.MigrationClone)
				want := wsdashboard.BlockTurn
				switch race {
				case "cancelled compaction":
					// A queued rotation can disappear without increasing the
					// completed count or starting a turn. Exercise publication
					// on the actor so only the compaction generation changes.
					c := h.runner.resident(src)
					c.do(func() {
						c.compactPending = &compactRequest{}
						c.publishCompaction(false)
						c.compactPending = nil
						c.publishCompaction(false)
					})
					want = wsdashboard.BlockCompacting
				case "compaction":
					// Return to idle before resuming the read. Only generation
					// validation can detect a completed compaction here.
					resume := false
					if out := h.runner.Compact(h.record(src).WSKey, "", &resume); out.Status != "queued" {
						t.Fatal(out)
					}
					compactBoundary(h, src, holder)
					h.idle(src)
					want = wsdashboard.BlockCompacting
				default:
					h.send(src, "work during clone snapshot")
					if !h.turnOpen(src) {
						t.Fatal("source did not admit a live turn during Clone")
					}
					if race == "settled turn" {
						h.holders.out(holder, replyLine("u2", "done"), resultLine(), stateLine(HarnessIdle))
						h.idle(src)
					}
				}
				res, err := gate.finish(t)
				refusal := assertMigrationRefusal(t, "clone across "+race, err)
				if _, ok := findBlocker(refusal.Blockers, want); !ok || res.ReplyID != "" || len(stores.recordedCalls()) != 0 {
					t.Fatalf("blockers=%+v dst=%q copies=%v, want %s before publication", refusal.Blockers, res.ReplyID, stores.recordedCalls(), want)
				}
				if race == "live turn" {
					h.holders.out(holder, replyLine("u2", "done"), resultLine(), stateLine(HarnessIdle))
					h.idle(src)
				}
				rd, err := h.runner.SessionMigrationReadiness(context.Background(), src)
				if err != nil || !rd.CloneReady {
					t.Fatalf("source after refusal: %+v, %v", rd, err)
				}
			})
		}
	}
}

func TestMigrationHarnessWorkGuards(t *testing.T) {
	for _, work := range []struct {
		name, kind string
		activate   func(*conv)
	}{
		{"background task", wsdashboard.BlockExec, func(c *conv) {
			c.setStatus(func() { c.bgTasks = 1 })
		}},
		{"native agent", wsdashboard.BlockChildren, func(c *conv) {
			c.live.apply(wslive.Event{
				Kind: wslive.KindAgent, AgentID: wslive.NativeAgyPrefix + "research",
				Status: wslive.StatusRunning, At: c.r.opts.Now().UnixMilli(),
			})
		}},
	} {
		for _, stage := range []string{"preview", "during copy", "before close"} {
			t.Run(work.name+"/"+stage, func(t *testing.T) {
				t.Parallel()
				h, stores, store := startMigrationMetaHarness(t)
				src, holder := h.settledLead()
				c := h.runner.resident(src)
				ctx := context.Background()
				checkWork := func(blockers []wsdashboard.SessionMigrationBlocker) {
					t.Helper()
					if len(blockers) != 1 || blockers[0].Kind != work.kind || blockers[0].Count != 1 {
						t.Fatalf("blockers=%+v, want one %s", blockers, work.kind)
					}
				}
				req := wsdashboard.SessionMigrationRequest{
					SourceReplyID: src, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
				}
				switch stage {
				case "preview":
					c.do(func() { work.activate(c) })
					rd, err := h.runner.SessionMigrationReadiness(ctx, src)
					if err != nil || rd.MoveReady || !rd.CloneReady || len(rd.CloneBlockers) != 0 {
						t.Fatalf("preview=%+v, %v", rd, err)
					}
					checkWork(rd.MoveBlockers)
					_, err = h.runner.ExecuteSessionMigration(ctx, req)
					checkWork(assertMigrationRefusal(t, "busy Move", err).Blockers)
					if calls := stores.recordedCalls(); len(calls) != 0 {
						t.Fatalf("Move touched stores during harness work: %v", calls)
					}
					req.Mode = wsdashboard.MigrationClone
					res, err := h.runner.ExecuteSessionMigration(ctx, req)
					if err != nil || res.SourceRetired || !h.runner.residentConv(res.ReplyID) {
						t.Fatalf("idle Clone=%+v, %v", res, err)
					}
				case "during copy":
					gate := newMigrationGate(t)
					stores.onCopyAttachments = func(_, dst string) error { return gate.pause(dst) }
					dst := gate.start(t, h, src, req.Mode)
					c.do(func() { work.activate(c) })
					_, err := gate.finish(t)
					checkWork(assertMigrationRefusal(t, "work during copy", err).Blockers)
					assertMoveRolledBack(t, h, stores, src, dst)
					if len(stores.transferCalls) != 0 {
						t.Fatal("actor revalidation let Move begin transferring mail")
					}
				case "before close":
					// Activation after actor revalidation and mailbox transfer
					// exercises the final check under the close locks.
					var dst string
					c.do(func() {
						c.wmu.Lock()
						defer c.wmu.Unlock()
						c.onPersistRecord = func(rec Record) error {
							if rec.RetiredNonRecoverable && dst == "" {
								dst = rec.RedirectTo
								work.activate(c)
							}
							return nil
						}
					})
					_, err := h.runner.ExecuteSessionMigration(ctx, req)
					checkWork(assertMigrationRefusal(t, "work before close", err).Blockers)
					assertMoveRolledBack(t, h, stores, src, dst)
				}
				if rec := h.record(src); rec.HolderID != holder || rec.ClosedAt != "" || rec.RetiredNonRecoverable || rec.RedirectTo != "" {
					t.Fatalf("Move disrupted the active source: %+v", rec)
				}
				assertMigrationSettled(t, store, stores)
			})
		}
	}
}

func TestMigrationHarnessWorkCombinesBlockers(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.opts.SessionMigration = &fakeMigrationStores{}
	h.start()
	src, _ := h.settledLead()
	child := h.lead(BackendClaude, LeadOptions{}).ID
	r := h.runner
	r.mu.Lock()
	r.ensureChildrenIndexLocked()
	r.indexChildEdgeLocked(&ParentRef{Kind: ParentLead, ReplyID: src}, child)
	r.mu.Unlock()
	jobs := newFakeExecJobs()
	jobs.set(src, 2)
	r.BindExecJobs(jobs)
	c := r.resident(src)
	c.do(func() {
		c.setStatus(func() { c.bgTasks = 1 })
		c.live.apply(wslive.Event{
			Kind: wslive.KindAgent, AgentID: wslive.NativeAgyPrefix + "research",
			Status: wslive.StatusRunning, At: r.opts.Now().UnixMilli(),
		})
	})
	rd, err := r.SessionMigrationReadiness(context.Background(), src)
	b := rd.MoveBlockers
	if err != nil || !rd.CloneReady || rd.MoveReady || len(b) != 2 ||
		b[0].Kind != wsdashboard.BlockChildren || b[0].Count != 2 || len(b[0].Items) != 1 || b[0].Items[0] != child ||
		b[1].Kind != wsdashboard.BlockExec || b[1].Count != 3 {
		t.Fatalf("expected a single combined blocker per kind: %+v, %v", rd, err)
	}
}

func pauseStagedClone(t *testing.T, h *leadHarness, stores *fakeMigrationStores, src string, copies int) (*migrationGate, Record) {
	t.Helper()
	gate := newMigrationGate(t)
	switch copies {
	case 0:
		stores.onCopyAgenda = func(_, key string) error { return gate.pause(key) }
	case 1:
		stores.onCopyWhiteboard = func(_, dst MigrationSessionRef) error { return gate.pause(dst.WSKey) }
	case 2:
		stores.onCopyAttachments = func(_, id string) error { return gate.pause(h.runner.resident(id).record().WSKey) }
	case 3:
		stores.onCopyAttachments = func(_, id string) error {
			c := h.runner.resident(id)
			c.do(func() {
				c.wmu.Lock()
				defer c.wmu.Unlock()
				c.onPersistRecord = func(next Record) error {
					if next.cloneStaged || next.CloneIncomplete || next.MigrationNotice == nil {
						return errors.New("invalid publication candidate")
					}
					return gate.pause(next.WSKey)
				}
			})
			return nil
		}
	}
	key := gate.start(t, h, src, wsdashboard.MigrationClone)
	dst := h.runner.residentByWSKey(key)
	if dst == nil {
		t.Fatal("missing provisional destination")
	}
	rec := dst.record()
	if !rec.cloneStaged || rec.CloneIncomplete || rec.MigrationNotice == nil || rec.PendingCompaction == nil {
		t.Fatalf("unexpected staged actor: %+v", rec)
	}
	assertCloneUnpublished(t, h, rec.ReplyID)
	if stores.agendas[key] != "" || stores.boards[dst.id] != "" || len(stores.attachments[dst.id]) != 0 {
		t.Fatal("copy leaked into a final store before publication")
	}
	return gate, rec
}

// Capture the actual creation journal and files before cancellation runs
// rollback. Restore only those bytes, so startup sees the abrupt crash cut.
func interruptStagedClone(t *testing.T, h *leadHarness, stores *fakeMigrationStores, src string, copies int) Record {
	t.Helper()
	gate, rec := pauseStagedClone(t, h, stores, src, copies)
	dir := filepath.Join(h.dir, cloneStageRoot, rec.ReplyID)
	files := readCloneStage(t, dir)
	if len(files) != copies+1 || files[cloneCreation] == "" {
		t.Fatalf("after %d copies: %v", copies, files)
	}
	for i, want := range []string{"\"agenda\"\n", "\"board\"\n", "[\"diagram.png\"]\n"}[:copies] {
		if files[fmt.Sprint(i)] != want {
			t.Fatalf("blob %d at copy boundary %d: %v", i, copies, files)
		}
	}
	gate.cancel()
	if _, err := gate.finish(t); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted clone: %v", err)
	}
	h.runner.Close()
	assertNotExist(t, dir)
	assertCloneUnpublished(t, h, rec.ReplyID)
	restoreCloneStage(t, dir, files)
	return rec
}

func TestMigrationCloneCrashAtCopyBoundaries(t *testing.T) {
	for copies, name := range []string{"before agenda", "after agenda", "after board", "after attachments"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, stores, store := startMigrationMetaHarness(t)
			src := seedCloneCopies(t, h, stores)
			// An unused completed Clone still carries its one-time notice.
			complete, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
				SourceReplyID: src, Mode: wsdashboard.MigrationClone, TargetRoot: t.TempDir(),
			})
			if err != nil {
				t.Fatal(err)
			}
			ready := h.record(complete.ReplyID)
			if ready.CloneIncomplete || ready.MigrationNotice == nil {
				t.Fatalf("completed unused Clone=%+v", ready)
			}
			assertNotExist(t, filepath.Join(h.dir, cloneStageRoot, ready.ReplyID))
			partial := interruptStagedClone(t, h, stores, src, copies)
			id, key := partial.ReplyID, partial.WSKey
			restartMigrationMetaRunner(t, h, store)
			assertNotExist(t, filepath.Join(h.dir, cloneStageRoot, id))
			assertCloneUnpublished(t, h, id)
			if _, err := h.runner.Get(id); !errors.Is(err, errUnknown) {
				t.Fatalf("Get(partial) after restart: %v", err)
			}
			if len(stores.discardCalls) != 0 || stores.agendas[key] != "" || stores.boards[id] != "" || len(stores.attachments[id]) != 0 {
				t.Fatalf("unexpected final-store cleanup: %+v", stores.discardCalls)
			}
			if !h.runner.residentConv(src) || !h.runner.residentConv(ready.ReplyID) {
				t.Fatal("source or completed unused Clone was not admitted")
			}
			after := h.record(ready.ReplyID)
			if after.MigrationNotice == nil || after.PendingCompaction == nil || after.CloneIncomplete ||
				stores.agendas[after.WSKey] != "agenda" || stores.boards[after.ReplyID] != "board" ||
				!slices.Equal(stores.attachments[after.ReplyID], []string{"diagram.png"}) {
				t.Fatalf("unused Clone failed to retain its restore and copies: %+v", after)
			}
		})
	}
}
