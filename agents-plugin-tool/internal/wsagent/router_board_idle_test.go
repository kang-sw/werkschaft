package wsagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// newBoardIdleRunner restarts the board fixture so that real agent.spawn
// children can launch beside the Lead: the silent fixture refuses ordinary
// worker tool discovery. unbound expects hosted exec jobs not bound yet.
func newBoardIdleRunner(t *testing.T, unbound bool) *boardRunnerFixture {
	t.Helper()
	f := newBoardRunner(t)
	f.runner.Close()
	f.config.WorkerDirectTools = nil
	r := NewRunner(f.config)
	f.runner = r
	r.SetEndpoint(f.endpoint)
	if unbound {
		r.ExpectExecJobs()
	}
	r.Start(nil)
	t.Cleanup(r.Close)
	wstestutil.WaitSignal(t, "restored Lead ready", r.rejoined)
	r.SetUserRouter(f.pool, nil)
	if f.c = r.resident(f.lead.ReplyID); f.c == nil {
		t.Fatal("missing restored Lead")
	}
	f.lead = f.c.record()
	f.calm(t)
	return f
}

// calm waits until the Lead has consumed every wake already queued for it,
// so a later refusal cannot come from a leftover signal.
func (f *boardRunnerFixture) calm(t *testing.T) {
	t.Helper()
	wstestutil.Wait(t, "queued Lead wakes consumed", func() (bool, string) {
		quiet := false
		if !f.c.do(func() {
			quiet = len(f.c.inboxC)+len(f.c.mailC)+len(f.c.events) == 0 && !f.c.mailDebounce.armed.Load() && !f.c.hasPendingKick()
		}) {
			t.Fatal("Lead loop ended")
		}
		return quiet, "a wake is still queued"
	})
}

func (f *boardRunnerFixture) caller() AgentCaller {
	return LeadCaller(f.c.id, f.root, BackendClaude, f.config.Config)
}

// child spawns a real child through a rendered system prompt file and returns
// it with its first turn running. An empty stem renders no identity marker.
func (f *boardRunnerFixture) child(t *testing.T, caller AgentCaller, stem, role string) *conv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rendered.md")
	if err := os.WriteFile(path, []byte(PlaybookMetaMarker(stem, role)+"\nWork.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, _ := f.agentRunning(caller, AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only", SystemPromptPath: path})
	k := f.runner.resident(id)
	// Cross the loop step that sent the prompt.
	if k == nil || !k.do(func() {}) {
		t.Fatal("child loop ended")
	}
	if rec := k.record(); !rec.TurnOpen || rec.Playbook != stem || rec.Role != role {
		t.Fatalf("child open=%t identity=%q/%q, want running %q/%q", rec.TurnOpen, rec.Playbook, rec.Role, stem, role)
	}
	return k
}

// nested runs a possible writer below a child that cannot write.
func (f *boardRunnerFixture) nested(t *testing.T, stem, role string) *conv {
	t.Helper()
	parent := f.child(t, f.caller(), "ticket-worker", "worker")
	return f.child(t, f.holderOf(parent.id), stem, role)
}

func boardIdleInput(target string) wsinbox.Entry {
	if target == boardPre {
		return boardDecisionInput()
	}
	return routerQuestion(boardQuestion)
}

// offered classifies input for target and checks the advertised routes.
func (f *boardRunnerFixture) offered(t *testing.T, target string) (wsdashboard.PageRoute, *wsinbox.StagedMessage) {
	t.Helper()
	f.calm(t)
	route, m := f.candidate(t, target, boardIdleInput(target))
	want := []string{"lead", boardPre}
	if target == boardDirect {
		want = append(want, "explore_new", boardDirect)
	}
	checkRouterSchema(t, f.pool.requests()[len(f.pool.requests())-1], want...)
	return route, m
}

func (f *boardRunnerFixture) busySkips() uint64 {
	return f.runner.RouterPreExecute(f.c.id).Counts[routerSkipBoardBusy]
}

func (f *boardRunnerFixture) checkBusySkip(t *testing.T, before uint64) {
	t.Helper()
	if got := f.busySkips(); got != before+1 {
		t.Fatalf("board_busy skips = %d, want %d", got, before+1)
	}
	if skip := routerRecentSkip(t, f.runner, f.c.id, routerSkipBoardBusy); skip.Stage != routerStageBoard {
		t.Fatalf("skip stage = %q", skip.Stage)
	}
}

// notOffered checks that neither sidecar route is advertised.
func (f *boardRunnerFixture) notOffered(t *testing.T) {
	t.Helper()
	f.calm(t)
	before, calls := f.busySkips(), len(f.pool.requests())
	if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, boardDecisionInput()); route != nil || len(f.pool.requests()) != calls {
		t.Fatalf("structured input classified: %v, calls %d", route, len(f.pool.requests())-calls)
	}
	f.checkBusySkip(t, before)
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
	if routedAway(f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion(boardQuestion))) || len(f.pool.requests()) != calls+1 {
		t.Fatal("question left the Lead")
	}
	checkRouterSchema(t, f.pool.requests()[calls], "lead", "explore_new")
	f.checkBusySkip(t, before+1)
}

// commitUnlocked admits without PageInput. The reservation hook can then use
// the Lead normally, which would otherwise wait for the page's wmu.
func (f *boardRunnerFixture) commitUnlocked(route wsdashboard.PageRoute, m *wsinbox.StagedMessage) (string, bool, error) {
	admit := route.Admit
	if m.Journaled() {
		admit = route.(wsdashboard.BoardPageRoute).AdmitBoard
	}
	return m.CommitBoard(f.c.inbox, true, admit)
}

// finish runs an admitted route to settlement beside whatever else runs.
func (f *boardRunnerFixture) finish(t *testing.T, route wsdashboard.PageRoute) {
	t.Helper()
	b := f.c.boardRoute.Load()
	if b == nil {
		t.Fatal("admitted route holds no pin")
	}
	n := f.backend.startCount()
	route.Start()
	p := f.backend.waitProc(t, n)
	if got := p.nextSent(t); got != f.spy.Prompt() {
		t.Fatalf("executor prompt %q", got)
	}
	p.reply("The plan is open.")
	f.settled(t, b, TurnDone)
}

func (f *boardRunnerFixture) admitted(t *testing.T, target string) {
	t.Helper()
	route, m := f.offered(t, target)
	f.readyReceiver(t)
	if id, routed, err := f.commit(route, m, false); err != nil || !routed || id == "" {
		t.Fatalf("%s: id=%q routed=%t err=%v", target, id, routed, err)
	}
	f.finish(t, route)
}

// refused checks a declined commit: the original stays with the Lead and no
// pin, card or worker is left behind.
func (f *boardRunnerFixture) refused(t *testing.T, m *wsinbox.StagedMessage, id string, routed bool, err error, starts, attempts, releases int) {
	t.Helper()
	if err != nil || routed || id == "" {
		t.Fatalf("id=%q routed=%t err=%v, want Lead fallback", id, routed, err)
	}
	if got, err := wsinbox.ReadHeld(f.c.inbox, id+".json"); err != nil || !reflect.DeepEqual(got, m.Entry()) {
		t.Fatalf("held %+v, %v", got, err)
	}
	if f.spy.attempts != attempts || f.spy.finishes != releases || f.spy.releases != releases {
		t.Fatalf("reservations %d/%d/%d, want %d/%d", f.spy.attempts, f.spy.finishes, f.spy.releases, attempts, releases)
	}
	if h := f.runner.RouterHistory(f.c.id); h.Revision != 0 || f.c.boardRoute.Load() != nil || f.backend.startCount() != starts {
		t.Fatalf("refusal left history %+v, starts %d, want %d", h, f.backend.startCount(), starts)
	}
}

func TestRouterBoardIdleNonWriters(t *testing.T) {
	for _, child := range []struct{ stem, role string }{{"explore", ""}, {"ops-runner", "delegate"}, {"ticket-worker", "worker"}} {
		for _, target := range []string{boardPre, boardDirect} {
			t.Run(child.stem+"/"+target, func(t *testing.T) {
				f := newBoardIdleRunner(t, false)
				k := f.child(t, f.caller(), child.stem, child.role)
				if !f.c.hasActiveResidentChild(ParentRef{Kind: ParentLead, ReplyID: f.c.id}) {
					t.Fatal("child is not active for its Lead")
				}
				f.admitted(t, target)
				if rec := k.record(); !rec.TurnOpen || rec.ClosedAt != "" {
					t.Fatal("board route disturbed the running child")
				}
			})
		}
	}
}

func TestRouterBoardIdleExec(t *testing.T) {
	for _, target := range []string{boardPre, boardDirect} {
		t.Run(target, func(t *testing.T) {
			f := newBoardIdleRunner(t, true)
			f.notOffered(t)
			jobs := newFakeExecJobs()
			jobs.set(f.c.id, 1)
			f.runner.BindExecJobs(jobs)
			f.calm(t)
			if !f.c.ownsLiveExec() || !f.c.boardModeBusy() {
				t.Fatal("bound job is not live")
			}
			if _, err := f.runner.SetWhiteboardSidecar(f.c.id, false); !errors.Is(err, ErrConversationBusy) {
				t.Fatalf("setting changed beside a live job: %v", err)
			}
			f.admitted(t, target)
			if !f.c.ownsLiveExec() || slices.Contains(jobs.log(), "stop "+f.c.id) {
				t.Fatal("board route disturbed the live job")
			}
		})
	}
}

func TestRouterBoardWriterNotOffered(t *testing.T) {
	for _, tc := range []struct {
		name, stem, role string
		nested           bool
	}{
		{"sublead", "ship-handler", "sublead", false},
		{"sublead case", "ship-handler", "SubLead", false},
		{"unknown", "", "", false},
		{"nested sublead", "ship-handler", "sublead", true},
		{"nested unknown", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBoardIdleRunner(t, false)
			if tc.nested {
				f.nested(t, tc.stem, tc.role)
			} else {
				f.child(t, f.caller(), tc.stem, tc.role)
			}
			f.notOffered(t)
			if f.spy.attempts != 0 {
				t.Fatal("refused route reached the executor")
			}
		})
	}
}

// Work that starts between the offer and the pin is seen by the pin.
func TestRouterBoardWriterRecheck(t *testing.T) {
	for _, tc := range []struct {
		name  string
		admit bool
		start func(*testing.T, *boardRunnerFixture)
	}{
		{"explore", true, func(t *testing.T, f *boardRunnerFixture) { f.child(t, f.caller(), "explore", "") }},
		{"sublead", false, func(t *testing.T, f *boardRunnerFixture) { f.child(t, f.caller(), "ship-handler", "sublead") }},
		{"unknown", false, func(t *testing.T, f *boardRunnerFixture) { f.child(t, f.caller(), "", "") }},
		{"nested sublead", false, func(t *testing.T, f *boardRunnerFixture) { f.nested(t, "ship-handler", "sublead") }},
		{"open board request", false, func(t *testing.T, f *boardRunnerFixture) {
			openBoardRequest(t, f.child(t, f.caller(), "whiteboard-executor", "worker"))
		}},
	} {
		for _, target := range []string{boardPre, boardDirect} {
			t.Run(tc.name+"/"+target, func(t *testing.T) {
				f := newBoardIdleRunner(t, false)
				route, m := f.offered(t, target)
				before, starts := f.busySkips(), 0
				f.spy.afterReserve = func() {
					tc.start(t, f)
					starts = f.backend.startCount()
					f.calm(t)
					f.readyReceiver(t)
				}
				id, routed, err := f.commitUnlocked(route, m)
				if tc.admit {
					if err != nil || !routed || id == "" {
						t.Fatalf("id=%q routed=%t err=%v, want admission", id, routed, err)
					}
					f.finish(t, route)
					return
				}
				f.refused(t, m, id, routed, err, starts, 1, 1)
				f.checkBusySkip(t, before)
			})
		}
	}
}

func openBoardRequest(t *testing.T, k *conv) {
	t.Helper()
	var err error
	if !k.do(func() { err = k.update(func(rec *Record) { rec.BoardSidecarRequest = "request" }) }) || err != nil {
		t.Fatalf("open board request: %v", err)
	}
}

func TestRouterBoardWriterExecutor(t *testing.T) {
	for _, target := range []string{boardPre, boardDirect} {
		t.Run("reserved/"+target, func(t *testing.T) {
			f := newBoardIdleRunner(t, false)
			route, m := f.offered(t, target)
			release, err := f.spy.acquire(f.lead.WSKey)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			before := f.busySkips()
			f.readyReceiver(t)
			id, routed, err := f.commit(route, m, false)
			f.refused(t, m, id, routed, err, 0, 1, 0)
			f.checkBusySkip(t, before)
		})
		// The bound executor's own identity cannot write by role, so its
		// offer stands until admission checks the binding.
		t.Run("bound/"+target, func(t *testing.T) {
			f := newBoardIdleRunner(t, false)
			k := f.child(t, f.caller(), "whiteboard-executor", "worker")
			if err := f.runner.BindBoardSidecar(f.lead.WSKey, "", k.record().WSKey); err != nil {
				t.Fatal(err)
			}
			route, m := f.offered(t, target)
			before := f.busySkips()
			f.readyReceiver(t)
			id, routed, err := f.commit(route, m, false)
			f.refused(t, m, id, routed, err, 1, 0, 0)
			f.checkBusySkip(t, before)
		})
	}
	t.Run("bound request", func(t *testing.T) {
		f := newBoardIdleRunner(t, false)
		k := f.child(t, f.caller(), "whiteboard-executor", "worker")
		if err := f.runner.BindBoardSidecar(f.lead.WSKey, "", k.record().WSKey); err != nil {
			t.Fatal(err)
		}
		openBoardRequest(t, k)
		f.notOffered(t)
	})
}

// A descendant can be resident below parked or closed ancestors. The absent
// ones exist only as records, which may be malformed into a cycle.
func TestRouterBoardWriterTopology(t *testing.T) {
	r := &Runner{convs: map[string]*conv{}, closed: map[string]Record{}}
	record := func(id, parent, kind string) Record {
		return Record{ReplyID: id, Parent: &ParentRef{Kind: kind, ReplyID: parent}, Playbook: "ticket-worker", Role: "worker"}
	}
	resident := func(id, parent, kind string) *conv {
		k := &conv{r: r, id: id, rec: record(id, parent, kind)}
		r.convs[id] = k
		r.trackResidentChildLocked(k)
		return k
	}
	absent := func(id, parent, kind string) { r.closed[id] = record(id, parent, kind) }
	lead := &conv{r: r, id: "lead", rec: Record{ReplyID: "lead", Lead: true}}
	r.convs["lead"] = lead

	resident("direct", "lead", ParentLead)
	resident("nested", "direct", ParentConversation)
	absent("parked", "nested", ParentConversation)
	absent("closed", "parked", ParentConversation)
	resident("below-gap", "closed", ParentConversation)
	absent("second-gap", "below-gap", ParentConversation)
	writer := resident("writer", "second-gap", ParentConversation)
	absent("lead-gap", "lead", ParentLead)
	resident("below-lead-gap", "lead-gap", ParentConversation)

	// None of these lead up to this Lead.
	resident("foreign", "other-lead", ParentLead)
	absent("foreign-gap", "foreign", ParentConversation)
	foreign := resident("foreign-writer", "foreign-gap", ParentConversation)
	absent("cycle-a", "cycle-b", ParentConversation)
	absent("cycle-b", "cycle-a", ParentConversation)
	cyclic := resident("below-cycle", "cycle-a", ParentConversation)
	orphan := resident("orphan", "unrecorded", ParentConversation)

	var ids []string
	for _, k := range lead.residentDescendants() {
		ids = append(ids, k.id)
	}
	slices.Sort(ids)
	if want := []string{"below-gap", "below-lead-gap", "direct", "nested", "writer"}; !slices.Equal(ids, want) {
		t.Fatalf("descendants = %v, want %v", ids, want)
	}
	for _, k := range []*conv{foreign, cyclic, orphan} {
		k.rec.Role, k.rec.TurnOpen = "sublead", true
	}
	if lead.hasActiveBoardWriter() {
		t.Fatal("unrelated writer refused the Lead")
	}
	writer.rec.Role, writer.rec.TurnOpen = "sublead", true
	if !lead.hasActiveBoardWriter() {
		t.Fatal("writer below absent ancestors was missed")
	}
	writer.parkedOut = true
	if lead.hasActiveBoardWriter() {
		t.Fatal("parked writer counted as active")
	}
	// A resident cycle must end the walk as well.
	r.residentChildren[ParentRef{Kind: ParentConversation, ReplyID: "writer"}] = map[string]*conv{"direct": r.convs["direct"], "lead": lead}
	if got := len(lead.residentDescendants()); got != len(ids) {
		t.Fatalf("cyclic walk found %d descendants, want %d", got, len(ids))
	}
}
