package wsagent

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type grantRemovalFixture struct {
	h       *harness
	granter string
	target  string
	grant   AgentGrantResult
	proc    *fakeProc
	parked  bool
	starts  int
	sends   uint64
	held    int
	inbox   int
}

func newGrantRemovalFixture(t *testing.T, parked bool) grantRemovalFixture {
	t.Helper()
	h, _ := agentHarness(t, func(o *Options) { o.ParkIdleChildren = parked })
	granter, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{
		Prompt: "granter", Tier: "medium", Authority: "workdir-write",
	})
	target, proc := h.agentRunning(h.holderOf(granter), AgentSpawnRequest{
		Prompt: "reviewer", Tier: "small", Authority: "read-only",
	})
	grant := mustCapabilityGrant(t, h, h.holderOf(granter), target, AgentGrantRequest{
		ExtraCommands: []string{"make"}, Note: "passive removal probe",
	})
	takeGrantSteer(t, h.runner.conv(target), proc)
	proc.reply("review complete")
	waitReleaseChildPublished(t, h, target)
	c := h.runner.conv(target)
	if c == nil {
		t.Fatal("target is not resident before parking")
	}
	h.asleep(target)
	if parked {
		// The heartbeat owns parking. Looking the conversation up again
		// here can unpark it or race its departing loop.
		wstestutil.Wait(t, "target parked", func() (bool, string) {
			return h.runner.isParked(target) && !h.runner.residentConv(target), "target remains resident"
		})
	}
	var sends uint64
	var held, inbox int
	c.mu.Lock()
	sends, held, inbox = c.sends, c.held, len(c.inboxC)
	c.mu.Unlock()
	return grantRemovalFixture{
		h: h, granter: granter, target: target, grant: grant, proc: proc,
		parked: parked, starts: h.backend.startCount(), sends: sends, held: held, inbox: inbox,
	}
}

func assertGrantRemovalQuiescent(t *testing.T, f grantRemovalFixture, reason string) {
	t.Helper()
	dir := wsdashboard.SessionDir(f.h.dir, f.target)
	wstestutil.Wait(t, "grant removal persisted", func() (bool, string) {
		g := f.h.runner.grantsOf(f.target, dir)
		if len(g.Active) != 0 {
			return false, fmt.Sprintf("active=%+v", g.Active)
		}
		for _, event := range g.History {
			if event.ID == f.grant.Grant.ID && event.Reason == reason {
				return true, ""
			}
		}
		return false, fmt.Sprintf("history=%+v", g.History)
	})
	// Read the persisted selection without replacing the live slot. A cascade
	// can still be staging its passive notice after it publishes the grant.
	raw, err := readPermissionFile(filepath.Join(dir, wsdashboard.SessionPermissionFileName))
	if err != nil {
		t.Fatal(err)
	}
	g, err := parseCapabilityGrants(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Active) != 0 || len(g.History) == 0 || g.History[len(g.History)-1].ID != f.grant.Grant.ID || g.History[len(g.History)-1].Reason != reason {
		t.Fatalf("reloaded grant state = %+v, want removed %s", g, reason)
	}
	if live := f.h.runner.liveCapabilityGrants(f.target, dir); len(live.ReadRoots) != 0 || len(live.WriteRoots) != 0 || len(live.Programs) != 0 {
		t.Fatalf("live grant reach = %+v, want empty", live)
	}
	if f.h.backend.startCount() != f.starts {
		t.Fatalf("grant removal started a process: before=%d after=%d", f.starts, f.h.backend.startCount())
	}
	rec, ok := f.h.runner.memoryRecordOf(f.target)
	if !ok || !f.h.runner.recordParkable(rec) {
		t.Fatalf("removed target is not record-parkable: ok=%v record=%+v", ok, rec)
	}
	if f.parked {
		if !f.h.runner.isParked(f.target) || f.h.runner.residentConv(f.target) {
			t.Fatalf("grant removal woke or unparked the parked target: parked=%v resident=%v", f.h.runner.isParked(f.target), f.h.runner.residentConv(f.target))
		}
		return
	}
	c := f.h.runner.conv(f.target)
	if c == nil {
		t.Fatal("idle target disappeared")
	}
	c.do(func() {})
	c.mu.Lock()
	defer c.mu.Unlock()
	if quiet, reason := worktreeReleaseQuiet(f.h.runner, c, c.replaySignal.Load() != nil); !quiet {
		t.Fatalf("idle target is not quiet after removal: %s", reason)
	}
	if c.turn || c.held != f.held || c.sends != f.sends || len(c.inboxC) != f.inbox {
		t.Fatalf("idle target changed: turn=%v held=%d sends=%d inbox=%d; before held=%d sends=%d inbox=%d",
			c.turn, c.held, c.sends, len(c.inboxC), f.held, f.sends, f.inbox)
	}
}

func deliverRemovalPassively(t *testing.T, f grantRemovalFixture) {
	t.Helper()
	start := f.h.backend.startCount()
	if _, err := f.h.runner.Send(f.target, "genuine review wake"); err != nil {
		t.Fatal(err)
	}
	p := f.h.backend.waitProc(t, start)
	first := p.nextSent(t)
	if n := strings.Count(first, f.grant.Grant.ID); n != 1 || !strings.Contains(first, "<ws-grant>") || !strings.Contains(first, "removed") {
		t.Fatalf("passive removal delivery = %q, grant occurrences=%d", first, n)
	}
	p.reply("wake complete")
	wstestutil.Wait(t, "passive removal turn settled", func() (bool, string) {
		c := f.h.runner.conv(f.target)
		if c == nil {
			return false, "target not resident"
		}
		var active bool
		c.do(func() { active = c.turn || c.holding })
		return !active, "turn still active"
	})
	if _, err := f.h.runner.Send(f.target, "second genuine wake"); err != nil {
		t.Fatal(err)
	}
	second := p.nextSent(t)
	if strings.Contains(second, f.grant.Grant.ID) || strings.Contains(second, "<ws-grant>") {
		t.Fatalf("removal notice was delivered more than once: %q", second)
	}
	p.reply("second wake complete")
}

func TestCapabilityGrantRemovalPassiveHistory(t *testing.T) {
	for _, trigger := range []string{"revoke", "granter-close"} {
		t.Run(trigger, func(t *testing.T) {
			f := newGrantRemovalFixture(t, false)
			if trigger == "revoke" {
				capabilityRevoke(t, f.h, f.h.leadCaller(), f.target, f.grant.Grant.ID)
			} else if _, err := f.h.runner.act(f.granter, func(c *conv) error { return c.close() }); err != nil {
				t.Fatal(err)
			}
			assertGrantRemovalQuiescent(t, f, map[string]string{
				"revoke":        GrantReasonExplicit,
				"granter-close": GrantReasonGranterClosed,
			}[trigger])
			deliverRemovalPassively(t, f)
		})
	}
}

func TestCapabilityGrantRemovalReleasedOnClose(t *testing.T) {
	t.Run("ordinary", func(t *testing.T) {
		checkGrantRemovalReleasedOnClose(t, (*conv).close)
	})
	t.Run("dead_binding", func(t *testing.T) {
		checkGrantRemovalReleasedOnClose(t, func(c *conv) error {
			return c.closeDeadBinding(checkoutReleasedRefusal(c.rec.Root))
		})
	})
}

func checkGrantRemovalReleasedOnClose(t *testing.T, closeTarget func(*conv) error) {
	t.Helper()
	f := newGrantRemovalFixture(t, false)
	capabilityRevoke(t, f.h, f.h.leadCaller(), f.target, f.grant.Grant.ID)

	dir := wsdashboard.SessionDir(f.h.dir, f.target)
	slot := f.h.runner.permissionSlotIfPresent(f.target, dir)
	if slot == nil {
		t.Fatal("explicit revoke did not retain the existing permission slot")
	}
	slot.mu.Lock()
	if len(slot.grantRemovalNotices) == 0 {
		slot.mu.Unlock()
		t.Fatal("explicit revoke did not stage a pending removal notice")
	}
	slot.mu.Unlock()

	starts := f.h.backend.startCount()
	if _, err := f.h.runner.act(f.target, closeTarget); err != nil {
		t.Fatal(err)
	}
	if got := f.h.backend.startCount(); got != starts {
		t.Fatalf("closing the idle target started a process: before=%d after=%d", starts, got)
	}

	slot = f.h.runner.permissionSlotIfPresent(f.target, dir)
	if slot == nil {
		t.Fatal("terminal close removed the permission slot")
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.grantRemovalNotices != nil {
		t.Fatalf("terminal close retained removal notice backing storage: %+v", slot.grantRemovalNotices)
	}
}

func TestCapabilityGrantRemovalPark(t *testing.T) {
	for _, trigger := range []string{"revoke", "granter-close"} {
		t.Run(trigger, func(t *testing.T) {
			f := newGrantRemovalFixture(t, true)
			if trigger == "revoke" {
				req := AgentRevokeRequest{Address: AgentAddress(f.target), GrantID: f.grant.Grant.ID}
				f.h.runner.fenceMigrationDestination(f.target)
				if _, err := f.h.runner.AgentRevoke(f.h.leadCaller(), req); err == nil || !strings.Contains(err.Error(), "migration") {
					t.Fatalf("parked revoke bypassed migration admission: %v", err)
				}
				f.h.runner.finishMigrationRouting("", f.target, true)
				if _, err := f.h.runner.AgentRevoke(f.h.leadCaller(), req); err != nil {
					t.Fatal(err)
				}
			} else if _, err := f.h.runner.act(f.granter, func(c *conv) error { return c.close() }); err != nil {
				t.Fatal(err)
			}
			if !f.h.runner.isParked(f.target) || f.h.runner.residentConv(f.target) {
				t.Fatalf("%s changed parked state: parked=%v resident=%v", trigger, f.h.runner.isParked(f.target), f.h.runner.residentConv(f.target))
			}
			reason := GrantReasonExplicit
			if trigger == "granter-close" {
				reason = GrantReasonGranterClosed
			}
			assertGrantRemovalQuiescent(t, f, reason)
			deliverRemovalPassively(t, f)
		})
	}
}

func TestCapabilityGrantRemovalUnparkHandoffRace(t *testing.T) {
	f := newGrantRemovalFixture(t, true)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, err := f.h.runner.AgentRevoke(f.h.leadCaller(), AgentRevokeRequest{Address: AgentAddress(f.target), GrantID: f.grant.Grant.ID})
		results <- err
	}()
	go func() {
		defer wg.Done()
		<-start
		if f.h.runner.unpark(f.target) == nil {
			results <- fmt.Errorf("unpark returned nil")
			return
		}
		results <- nil
	}()
	close(start)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "grant revoke and unpark joined", done)
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	waitCapabilityDrop(t, f.h, f.target, f.grant.Grant.ID, GrantReasonExplicit)
	if g := f.h.runner.grantsOf(f.target, wsdashboard.SessionDir(f.h.dir, f.target)); len(g.Active) != 0 {
		t.Fatalf("handoff left active grants: %+v", g.Active)
	}
}
