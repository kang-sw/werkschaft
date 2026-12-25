package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func waitCapabilityLevel(t *testing.T, h *harness, id string, want PermissionLevel) capabilityGrants {
	t.Helper()
	dir := wsdashboard.SessionDir(h.dir, id)
	wstestutil.Wait(t, "capability level "+string(want), func() (bool, string) {
		level := h.runner.childLevel(id, dir)
		return level == want, string(level)
	})
	return h.runner.grantsOf(id, dir)
}

func waitCapabilityDrop(t *testing.T, h *harness, id, grant, reason string) {
	t.Helper()
	wstestutil.Wait(t, "grant "+grant+" dropped: "+reason, func() (bool, string) {
		g := h.runner.grantsOf(id, wsdashboard.SessionDir(h.dir, id))
		for _, active := range g.Active {
			if active.ID == grant {
				return false, fmt.Sprintf("still active: %+v", active)
			}
		}
		for _, event := range g.History {
			if event.ID == grant && event.Reason == reason {
				return true, ""
			}
		}
		return false, fmt.Sprintf("history: %+v", g.History)
	})
}

func TestCapabilityGrantPendingAppliesAtTurnEnd(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	c := h.runner.conv(id)
	c.do(func() { c.handle(Event{SessionID: "grant-resume"}) })
	grant := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{Authority: "workdir-write"})
	c.do(func() {
		if !c.workingLocked() || c.workerPermissionLevel != PermissionReadOnly || c.dirtyPermission || !c.dirtyGrantLaunch {
			t.Error("pending authority changed a working launch")
		}
		if err := c.applyGrantLaunch(); err != nil {
			t.Error(err)
		}
	})
	if grant.Grant.Applied || p.isClosed() || h.runner.childLevel(id, c.dir) != PermissionReadOnly {
		t.Fatal("pending elevation applied during work")
	}
	takeGrantSteer(t, h.runner.conv(id), p)
	p.reply("done")
	g := waitCapabilityLevel(t, h, id, PermissionWorkdirWrite)
	if len(g.Active) != 1 || !g.Active[0].Applied {
		t.Fatalf("apply body=%+v", g)
	}
	wstestutil.Wait(t, "old grant process stopped", func() (bool, string) { return p.isClosed(), "old process live" })
	if _, err := h.runner.Send(id, "continue"); err != nil {
		t.Fatal(err)
	}
	h.backend.waitProc(t, 1).nextSent(t)
	spec := h.backend.start(1)
	if spec.PermissionLevel != PermissionWorkdirWrite || spec.SessionID != "grant-resume" {
		t.Fatalf("elevated resume=%+v", spec)
	}
}

func TestCapabilityGrantIdleApplyAndWorkingHolds(t *testing.T) {
	t.Parallel()
	for _, hold := range []string{"idle", "background", "exec", "held"} {
		t.Run(hold, func(t *testing.T) {
			h, _ := agentHarness(t, nil)
			id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
			c := h.runner.conv(id)
			jobs := newFakeExecJobs()
			h.runner.BindExecJobs(jobs)
			// Put the fake at an acknowledged idle boundary with precisely one
			// kind of work still live; no negative timing observation is needed.
			c.do(func() {
				c.setStatus(func() { c.turn = false })
				switch hold {
				case "background":
					c.setStatus(func() { c.bgTasks = 1 })
				case "held":
					// Model a compaction awaiting its resume boundary. The
					// loop must derive the hold even when grant mail signals it.
					c.compacting, c.compactResume = true, true
					c.refreshHolding()
					if !c.holding || c.holdingShell {
						t.Error("pending compaction did not derive a non-shell hold")
					}
				}
			})
			if hold == "exec" {
				jobs.set(id, 1)
				h.runner.ExecJobsChanged()
			}
			result := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{Authority: "workdir-write"})
			if hold == "idle" {
				if !result.Grant.Applied || h.runner.childLevel(id, c.dir) != PermissionWorkdirWrite || !p.isClosed() {
					t.Fatalf("idle grant=%+v", result)
				}
				return
			}
			c.do(func() {
				if !c.workingLocked() || c.workerPermissionLevel != PermissionReadOnly || p.isClosed() {
					t.Error("widening interrupted work")
				}
			})
			// Grant mail intentionally wakes an idle child. End that acknowledged
			// notice turn so only the selected hold still controls widening.
			c.do(func() { c.setStatus(func() { c.turn = false }) })
			switch hold {
			case "background":
				zero := 0
				p.events <- Event{BackgroundTasks: &zero}
			case "exec":
				jobs.set(id, 0)
				h.runner.ExecJobsChanged()
			case "held":
				c.do(func() {
					if !c.holding || c.holdingShell || result.Grant.Applied || h.runner.childLevel(id, c.dir) != PermissionReadOnly || p.isClosed() {
						t.Error("pending compaction lost its hold or applied grant prematurely")
					}
					c.compacting, c.compactResume = false, false
					c.refreshHolding()
					if c.holding || c.holdingShell {
						t.Error("completed compaction retained derived hold")
					}
				})
			}
			g := waitCapabilityLevel(t, h, id, PermissionWorkdirWrite)
			if !g.Active[0].Applied {
				t.Fatal("idle transition did not persist apply")
			}
		})
	}
}

func TestCapabilityGrantPendingRestartBeforeLaunch(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprint(sqlite), func(t *testing.T) {
			h, _ := agentHarness(t, nil)
			var store *wsmeta.Store
			if sqlite {
				h.runner.Close()
				var snap *wsmeta.Snapshot
				store, snap = openCutoverTestMeta(t, h.dir)
				h.runner = NewRunner(h.config)
				h.runner.SetMeta(store, snap)
				h.runner.SetEndpoint(h.endpoint)
				h.runner.Start(nil)
				t.Cleanup(h.runner.Close)
			}
			id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
			mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{Authority: "workdir-write"})
			// The running worker takes the steered notice before the restart,
			// so no unanswered steer resumes a turn on its own.
			takeGrantSteer(t, h.runner.conv(id), p)
			h.runner.Close()
			dir := wsdashboard.SessionDir(h.dir, id)
			if sqlite {
				snap, err := store.Load(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				h.runner = NewRunner(h.config)
				h.runner.SetMeta(store, snap)
				h.runner.SetEndpoint(h.endpoint)
				h.runner.Start(nil)
				t.Cleanup(h.runner.Close)
			} else {
				permissionSelections.Delete(dir)
				h.start()
			}
			waitCapabilityLevel(t, h, id, PermissionWorkdirWrite)
			// Deliberately lose the volatile flag: launch must recover from the
			// persisted pending bit itself before it resolves launch authority.
			c := h.runner.conv(id)
			c.do(func() {
				g := h.runner.grantsOf(id, dir)
				g.Active[0].Applied = false
				if err := h.runner.writePermissionGrants(id, dir, PermissionReadOnly, g); err != nil {
					t.Error(err)
				}
				c.dirtyGrantLaunch = false
				if err := c.startProcessOnce(); err != nil {
					t.Error(err)
				}
				if c.workerPermissionLevel != PermissionWorkdirWrite {
					t.Error("launch did not apply recovered authority first")
				}
			})
		})
	}
}

func TestCapabilityGrantApplyRechecksBounds(t *testing.T) {
	t.Parallel()
	for _, parentBound := range []bool{false, true} {
		t.Run(fmt.Sprint(parentBound), func(t *testing.T) {
			h, _ := agentHarness(t, nil)
			granter, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "granter", Tier: "medium", Authority: "workdir-write"})
			parent, _ := h.agentRunning(h.holderOf(granter), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
			id, _ := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
			g := mustCapabilityGrant(t, h, h.holderOf(granter), id, AgentGrantRequest{Authority: "workdir-write"})
			narrowed, reason := granter, GrantReasonGranterNarrowed
			if parentBound {
				narrowed, reason = parent, GrantReasonParentNarrowed
			}
			c := h.runner.conv(id)
			// Hold the target loop so the pending apply is the first operation
			// after the bound changes; this isolates the apply's own recheck.
			c.do(func() {
				if err := h.runner.writePermissionSelection(narrowed, wsdashboard.SessionDir(h.dir, narrowed), PermissionReadOnly); err != nil {
					t.Error(err)
				}
				c.setStatus(func() { c.turn = false })
				if err := c.applyGrantLaunch(); err != nil {
					t.Error(err)
				}
			})
			waitCapabilityDrop(t, h, id, g.Grant.ID, reason)
			if h.runner.childLevel(id, c.dir) != PermissionReadOnly {
				t.Fatal("out-of-bound pending elevation applied")
			}
		})
	}
}

func TestCapabilityGrantReconcileLevelWrites(t *testing.T) {
	t.Parallel()
	for _, next := range []PermissionLevel{PermissionReadOnly, PermissionWorkdirWrite} {
		t.Run(string(next), func(t *testing.T) {
			h, _ := agentHarness(t, nil)
			id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
			c := h.runner.conv(id)
			elevation := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{Authority: "workdir-write"})
			path := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{ExtraPaths: []GrantPath{{Path: h.root, Access: GrantAccessRead}}})
			c.do(func() {
				c.setStatus(func() { c.turn = false })
				if err := c.applyGrantLaunch(); err != nil {
					t.Error(err)
				}
				if err := c.setPermissionLevel(next, true, false); err != nil {
					t.Error(err)
				}
			})
			waitCapabilityDrop(t, h, id, elevation.Grant.ID, GrantReasonSuperseded)
			grants := h.runner.grantsOf(id, c.dir)
			if grants.BaseLevel != next {
				t.Fatalf("base=%s, want %s", grants.BaseLevel, next)
			}
			capabilityRevoke(t, h, h.leadCaller(), id, path.Grant.ID)
			if level := h.runner.childLevel(id, c.dir); level != next {
				t.Fatalf("later revoke changed rebased level: %s", level)
			}
		})
	}
}

func TestCapabilityGrantReconcileStoredLevel(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		for _, stored := range []PermissionLevel{PermissionReadOnly, PermissionFull} {
			t.Run(fmt.Sprintf("%v/%s", sqlite, stored), func(t *testing.T) {
				dir := t.TempDir()
				r := NewRunner(Options{Dir: dir})
				body := []byte(fmt.Sprintf(`{"permission_level":%q,"capability_grants":{"next_id":2,"base_level":"read-only","active":[{"id":"g1","by":"lead","authority":"workdir-write","applied":true,"commands":["make"]}]}}`, stored))
				if sqlite {
					store, _ := openCutoverTestMeta(t, dir)
					if err := store.PutPermission(context.Background(), "target", wsmeta.Permission{State: "valid", Level: string(stored), Body: body}); err != nil {
						t.Fatal(err)
					}
					snap, err := store.Load(context.Background())
					if err != nil {
						t.Fatal(err)
					}
					r.SetMeta(store, snap)
				} else {
					if err := os.WriteFile(filepath.Join(dir, "permission.json"), body, 0600); err != nil {
						t.Fatal(err)
					}
					if _, _, err := r.cachedPermissionSelection("target", dir); err != nil {
						t.Fatal(err)
					}
				}
				g := r.grantsOf("target", dir)
				if g.BaseLevel != stored || len(g.Active) != 1 || g.Active[0].Authority != "" || g.Active[0].Applied || g.History[0].Reason != GrantReasonSuperseded {
					t.Fatalf("stored selection did not win: %+v", g)
				}
				// One subsequent grant mutation persists the recovered member.
				if err := r.writePermissionGrants("target", dir, stored, g); err != nil {
					t.Fatal(err)
				}
				slot := r.permissionSlot("target", dir)
				slot.mu.Lock()
				var members map[string]json.RawMessage
				err := json.Unmarshal(slot.rawBody, &members)
				slot.mu.Unlock()
				if err != nil || len(members["capability_grants"]) == 0 {
					t.Fatalf("reconcile body: %v", err)
				}
			})
		}
	}
}

func TestCapabilityGrantCascade(t *testing.T) {
	t.Parallel()
	for _, trigger := range []string{"lower", "revoke", "close", "parent"} {
		t.Run(trigger, func(t *testing.T) {
			h, _ := agentHarness(t, nil)
			granter, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "granter", Tier: "medium", Authority: "workdir-write"})
			parent, _ := h.agentRunning(h.holderOf(granter), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
			target, _ := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "target", Tier: "small", Authority: "read-only"})
			req := AgentGrantRequest{Authority: "workdir-write"}
			if trigger == "close" {
				req = AgentGrantRequest{ExtraCommands: []string{"make"}, ExtraPaths: []GrantPath{{Path: h.root, Access: GrantAccessRead}}}
			}
			issued := mustCapabilityGrant(t, h, h.holderOf(granter), target, req)
			reason := GrantReasonGranterNarrowed
			switch trigger {
			case "lower":
				if _, err := h.runner.SetPermissionLevel(granter, PermissionReadOnly); err != nil {
					t.Fatal(err)
				}
			case "parent":
				reason = GrantReasonParentNarrowed
				if _, err := h.runner.SetPermissionLevel(parent, PermissionReadOnly); err != nil {
					t.Fatal(err)
				}
			case "close":
				reason = GrantReasonGranterClosed
				// Close only the granter, without the public close API's
				// descendant-close behavior, to inspect persisted cascade removal.
				if _, err := h.runner.act(granter, func(c *conv) error { return c.close() }); err != nil {
					t.Fatal(err)
				}
			case "revoke":
				// Model an applied inherited elevation, then revoke it.
				c := h.runner.conv(granter)
				c.do(func() {
					g := capabilityGrants{NextID: 2, BaseLevel: PermissionReadOnly, Active: []capabilityGrant{{ID: "g1", By: h.leadCaller().Parent.ReplyID, Authority: PermissionWorkdirWrite, Applied: true}}}
					if err := h.runner.writePermissionGrants(granter, c.dir, PermissionWorkdirWrite, g); err != nil {
						t.Error(err)
					}
				})
				capabilityRevoke(t, h, h.leadCaller(), granter, "g1")
			}
			waitCapabilityDrop(t, h, target, issued.Grant.ID, reason)
			if h.runner.childLevel(target, wsdashboard.SessionDir(h.dir, target)) != PermissionReadOnly {
				t.Fatal("cascade raised target")
			}
		})
	}
}

func TestCapabilityGrantConcurrentGrantRevokeAndLower(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	granter, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "granter", Tier: "medium", Authority: "workdir-write"})
	target, _ := h.agentRunning(h.holderOf(granter), AgentSpawnRequest{Prompt: "target", Tier: "small", Authority: "read-only"})
	first := mustCapabilityGrant(t, h, h.holderOf(granter), target, AgentGrantRequest{Authority: "workdir-write"})
	start, done := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	ops := []func() error{
		func() error {
			_, err := h.runner.AgentGrant(context.Background(), h.holderOf(granter), AgentGrantRequest{Address: AgentAddress(target), Authority: "workdir-write"})
			return err
		},
		func() error {
			_, err := h.runner.AgentRevoke(h.leadCaller(), AgentRevokeRequest{Address: AgentAddress(target), GrantID: first.Grant.ID})
			return err
		},
		func() error { _, err := h.runner.SetPermissionLevel(granter, PermissionReadOnly); return err },
	}
	for _, op := range ops {
		wg.Add(1)
		go func(op func() error) { defer wg.Done(); <-start; errs <- op() }(op)
	}
	go func() { wg.Wait(); close(done) }()
	close(start)
	wstestutil.WaitSignal(t, "grant revoke lowering joined without deadlock", done)
	close(errs)
	for err := range errs {
		if err != nil && requestStatus(err) != 403 && requestStatus(err) != 404 {
			t.Fatalf("unexpected concurrent result: %v", err)
		}
	}
	wstestutil.Wait(t, "cascade converges after concurrent mutations", func() (bool, string) {
		g := h.runner.grantsOf(target, wsdashboard.SessionDir(h.dir, target))
		return len(g.Active) == 0 && g.appliedLevel() == PermissionReadOnly, fmt.Sprintf("%+v", g)
	})
}

func TestCapabilityGrantCascadeAppliedNarrowing(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	id, p := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "target", Tier: "small", Authority: "read-only"})
	g := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{Authority: "workdir-write"})
	takeGrantSteer(t, h.runner.conv(id), p)
	p.reply("first done")
	waitCapabilityLevel(t, h, id, PermissionWorkdirWrite)
	// The notice was steered into the first turn; new input resumes at the
	// applied level.
	if _, err := h.runner.Send(id, "continue"); err != nil {
		t.Fatal(err)
	}
	next := h.backend.waitProc(t, 2)
	next.nextSent(t)
	c := h.runner.conv(id)
	c.do(func() { c.setStatus(func() { c.bgTasks = 1 }) })
	if _, err := h.runner.SetPermissionLevel(parent, PermissionReadOnly); err != nil {
		t.Fatal(err)
	}
	waitCapabilityDrop(t, h, id, g.Grant.ID, GrantReasonParentNarrowed)
	waitCapabilityLevel(t, h, id, PermissionReadOnly)
	c.do(func() {
		if c.workerPermissionLevel != PermissionReadOnly || !c.dirtyPermission || !c.turn {
			t.Error("applied cascade did not narrow the running binding immediately")
		}
		if c.dirtyGrantLaunch {
			t.Error("narrowing armed a widening restart")
		}
	})
	next.reply("narrow now")
	wstestutil.Wait(t, "narrowing stops despite live background task", func() (bool, string) {
		return next.isClosed(), "old elevated process live"
	})
}

func TestCapabilityGrantCascadeRecursiveWriteReach(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	// Model separate acquired checkouts through each spawn caller's root,
	// keeping the conversation's immutable canonical root intact.
	lead := h.leadCaller()
	lead.Root = t.TempDir()
	first, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "first", Tier: "medium", Authority: "workdir-write"})
	caller := h.holderOf(first)
	caller.Root = t.TempDir()
	second, _ := h.agentRunning(caller, AgentSpawnRequest{Prompt: "second", Tier: "medium", Authority: "workdir-write"})
	third, _ := h.agentRunning(h.holderOf(second), AgentSpawnRequest{Prompt: "third", Tier: "small", Authority: "workdir-write"})
	// Only the first inherited grant lets either granter pass h.root to its
	// child, so removing it must cascade twice.
	req := AgentGrantRequest{ExtraPaths: []GrantPath{{Path: h.root, Access: GrantAccessWrite}}}
	one := mustCapabilityGrant(t, h, h.leadCaller(), first, req)
	two := mustCapabilityGrant(t, h, h.holderOf(first), second, req)
	three := mustCapabilityGrant(t, h, h.holderOf(second), third, req)
	capabilityRevoke(t, h, h.leadCaller(), first, one.Grant.ID)
	waitCapabilityDrop(t, h, second, two.Grant.ID, GrantReasonGranterNarrowed)
	waitCapabilityDrop(t, h, third, three.Grant.ID, GrantReasonGranterNarrowed)
}

func TestCapabilityGrantNativeAndLeadWritesRebase(t *testing.T) {
	t.Parallel()
	for _, native := range []bool{false, true} {
		t.Run(fmt.Sprint(native), func(t *testing.T) {
			h := permissionHarness(t).start()
			st := h.lead(BackendClaude, LeadOptions{PermissionLevel: PermissionReadOnly, permissionUser: true})
			_, err := h.runner.act(st.ID, func(c *conv) error {
				grants := capabilityGrants{NextID: 2, BaseLevel: PermissionReadOnly, Active: []capabilityGrant{{ID: "g1", By: "lead", Authority: PermissionWorkdirWrite}}}
				if err := c.r.writePermissionGrants(st.ID, c.dir, PermissionReadOnly, grants); err != nil {
					return err
				}
				if native {
					return c.setNativePermissionMode("acceptEdits", true)
				}
				return c.setPermissionLevel(PermissionWorkdirWrite, true, false)
			})
			if err != nil {
				t.Fatal(err)
			}
			g := h.runner.grantsOf(st.ID, wsdashboard.SessionDir(h.opts.Dir, st.ID))
			if g.BaseLevel != PermissionWorkdirWrite || len(g.Active) != 0 || g.History[0].Reason != GrantReasonSuperseded {
				t.Fatalf("writer did not rebase: %+v", g)
			}
		})
	}
}

func TestCapabilityGrantHolderReattachRearms(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: "claude.medium", Authority: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	id := agentID(res.Address)
	holder := h.holder(id)
	h.holders.out(holder, stateLine(HarnessRunning), initLine("grant-held-resume", "dontAsk"))
	wstestutil.Wait(t, "running holder stream persisted", func() (bool, string) {
		rec := h.record(id)
		return rec.HolderSeq > 0, fmt.Sprint(rec.HolderSeq)
	})
	if _, err := h.runner.AgentGrant(context.Background(), caller, AgentGrantRequest{Address: res.Address, Authority: "workdir-write"}); err != nil {
		t.Fatal(err)
	}
	h.restart()
	wstestutil.WaitSignal(t, "grant holder reattached", h.runner.rejoined)
	c := h.runner.conv(id)
	c.do(func() {
		if !c.dirtyGrantLaunch || c.workerPermissionLevel != PermissionReadOnly || !c.turn {
			t.Error("reattached running worker lost pending grant or elevated early")
		}
	})
	h.holders.out(holder, recoveryWorkerReply("done after reattach")...)
	wstestutil.Wait(t, "reattached grant applied", func() (bool, string) {
		level := h.runner.childLevel(id, c.dir)
		return level == PermissionWorkdirWrite, string(level)
	})
	g := h.runner.grantsOf(id, c.dir)
	if len(g.Active) != 1 || !g.Active[0].Applied || h.record(id).SessionID != "grant-held-resume" {
		t.Fatalf("holder apply=%+v", g)
	}
}
