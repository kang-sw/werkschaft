package wsagent

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The same lease covers public execute, settings and private routing. Only the
// board commit report is scripted. The Runner owns admission through release.
type boardRouterSpy struct {
	lease                        sync.Mutex
	attempts, finishes, releases int
	request                      BoardRouteRequest
	afterReserve                 func()
	key, report                  string
	clean                        bool
	result                       TurnResult
}

func (s *boardRouterSpy) acquire(string) (func(), error) {
	if !s.lease.TryLock() {
		return nil, ErrConversationBusy
	}
	return s.lease.Unlock, nil
}

func (s *boardRouterSpy) ReserveBoardRoute(req BoardRouteRequest) (BoardRouteExecution, error) {
	s.attempts++
	if _, err := s.acquire(req.BoardKey); err != nil {
		return nil, err
	}
	s.request = req
	if s.afterReserve != nil {
		s.afterReserve()
	}
	return s, nil
}

func (*boardRouterSpy) BoundBoardSidecar(string, string) bool { return false }
func (s *boardRouterSpy) Bind(key string) error               { s.key = key; return nil }
func (s *boardRouterSpy) Prompt() string                      { return "private request " + s.request.Input.ID() }

func (s *boardRouterSpy) Finish(res TurnResult) (string, bool) {
	s.finishes++
	s.result = res
	return s.report, s.clean
}

func (s *boardRouterSpy) Release() {
	s.releases++
	s.lease.Unlock()
}

type boardRunnerFixture struct {
	*routerFixture
	spy      *boardRouterSpy
	deadline chan time.Time
}

func newBoardRunner(t *testing.T) *boardRunnerFixture {
	t.Helper()
	f := &boardRunnerFixture{routerFixture: newRouterFixture(t), spy: &boardRouterSpy{report: "verified e17", clean: true}}
	f.runner.Close()
	reg := f.config.Backends[BackendClaude]
	reg.Backend = routerLeadBackend{f.backend}
	f.config.Backends[BackendClaude] = reg
	f.config.BoardRouter = f.spy
	f.config.ReserveWhiteboardSidecarChange = f.spy.acquire
	f.config.SessionMigration = &fakeMigrationStores{}
	f.deadline = make(chan time.Time, 1)
	f.config.Timer = func(d time.Duration) (<-chan time.Time, func()) {
		if d == time.Minute {
			return f.deadline, func() {}
		}
		return nil, func() {}
	}
	f.start()
	wstestutil.WaitSignal(t, "restored Lead ready", f.runner.rejoined)
	f.runner.SetUserRouter(f.pool, nil)
	f.c = f.runner.resident(f.lead.ReplyID)
	if f.c == nil {
		t.Fatal("missing restored Lead")
	}
	if _, err := f.runner.SetWhiteboardSidecar(f.c.id, true); err != nil {
		t.Fatal(err)
	}
	f.lead = f.c.record()
	return f
}

func boardDecisionInput() wsinbox.Entry {
	offset := 540
	return wsinbox.Entry{User: true, Operator: true, WhiteboardFirst: true, UTCOffsetMinutes: &offset,
		Parts:         []string{"Record the decision and close the plan."},
		Chips:         []wsinbox.Chip{{ID: "42", Answer: "a", SentAt: 1}, {ID: "43", Note: "revisit"}},
		Topics:        []wsinbox.TopicNote{{Topic: "plan", Note: "approved"}},
		Mentions:      []wsinbox.Mention{{Topic: "plan", ID: "42", Entry: "e5", Text: "option A"}},
		CloseRequests: []wsinbox.CloseRequest{{Topic: "plan", Reason: "resolved"}}}
}

const boardQuestion = "Which items are open on the whiteboard?"

func (f *boardRunnerFixture) candidate(t *testing.T, target string, e wsinbox.Entry) (wsdashboard.PageRoute, *wsinbox.StagedMessage) {
	t.Helper()
	m, err := wsinbox.StageMessage(e, time.UnixMilli(1761200000123), false)
	if err != nil {
		t.Fatal(err)
	}
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision(target)})
	route := f.runner.ClassifyPageInput(context.Background(), f.c.id, m.Entry())
	if route == nil {
		t.Fatalf("missing %s candidate", target)
	}
	return route, m
}

// Pin is intentionally nonblocking. For cases requiring an idle receiver,
// give the loop exactly one slot across the gap between two selects. The
// callback still runs on the actor and the caller waits for its verdict.
// The occupied-loop case below exercises the native unbuffered channel.
func (f *boardRunnerFixture) readyReceiver(t *testing.T) {
	t.Helper()
	if f.c.boardAdmission == nil || !f.c.do(func() { f.c.boardAdmission = make(chan func(), 1) }) {
		t.Fatal("missing Lead admission loop")
	}
}

func (f *boardRunnerFixture) commit(route wsdashboard.PageRoute, m *wsinbox.StagedMessage, signal bool) (id string, routed bool, err error) {
	var admit func(wsinbox.Record) bool
	if route != nil {
		admit = route.Admit
		if m.Journaled() {
			admit = route.(wsdashboard.BoardPageRoute).AdmitBoard
		}
	}
	pageErr := f.runner.PageInput(f.c.id, func() bool {
		id, routed, err = m.CommitBoard(f.c.inbox, true, admit)
		return err == nil && !routed && signal
	})
	return id, routed, errors.Join(err, pageErr)
}

// commitGeneric mirrors the HTTP bare-message path (staged.Commit +
// PageRoute.Admit) rather than the journaled CommitBoard path.
func (f *boardRunnerFixture) commitGeneric(route wsdashboard.PageRoute, m *wsinbox.StagedMessage) (id string, routed bool, err error) {
	var admit func(wsinbox.Record) bool
	if route != nil {
		admit = route.Admit
	}
	pageErr := f.runner.PageInput(f.c.id, func() bool {
		id, routed, err = m.Commit(f.c.inbox, true, admit)
		return err == nil && !routed
	})
	return id, routed, errors.Join(err, pageErr)
}

func bareWhiteboardFirstQuestion(query string) wsinbox.Entry {
	e := routerQuestion(query)
	e.WhiteboardFirst = true
	return e
}

func (f *boardRunnerFixture) admit(t *testing.T, target string, e wsinbox.Entry) (*boardRoute, wsdashboard.PageRoute) {
	t.Helper()
	route, m := f.candidate(t, target, e)
	if m.Journaled() {
		checkRouterSchema(t, f.pool.requests()[0], "lead", boardPre)
	} else {
		checkRouterSchema(t, f.pool.requests()[0], "lead", "explore_new", boardPre, boardDirect)
	}
	f.readyReceiver(t)
	id, ok, err := f.commit(route, m, false)
	if err != nil || !ok || id == "" {
		t.Fatalf("admit %s: routed=%t err=%v", target, ok, err)
	}
	b := f.c.boardRoute.Load()
	h := f.runner.RouterHistory(f.c.id)
	if b == nil || h.Generation == "" || h.Revision != 1 || len(h.Cards) != 1 || f.backend.startCount() != 0 {
		t.Fatalf("bad T1 before start: %+v", h)
	}
	card := h.Cards[0]
	query := e.Parts[0]
	if m.Journaled() {
		query = m.Entry().Text()
	}
	if card.ID != id || card.Status != "running" || card.Agent != "whiteboard-executor" || card.Route != target || card.SentAt != m.Entry().SentAt || card.Query != query {
		t.Fatalf("T1 %+v", card)
	}
	req := f.spy.request
	if req.BoardKey != f.lead.WSKey || req.Input.ID() != id || !reflect.DeepEqual(req.Input.Entry, m.Entry()) || (req.Checkpoint != nil) != (target == boardPre) {
		t.Fatalf("lost admission snapshot for %s", id)
	}
	if names, err := wsinbox.Names(f.c.inbox); err != nil || len(names) != 0 {
		t.Fatalf("input visible before T2 %v %v", names, err)
	}
	return b, route
}

func (f *boardRunnerFixture) launch(t *testing.T, route wsdashboard.PageRoute) silentWorker {
	t.Helper()
	route.Start()
	p := f.backend.waitProc(t, 0)
	if got := p.nextSent(t); got != f.spy.Prompt() {
		t.Fatalf("worker prompt %q", got)
	}
	spec := f.backend.start(0)
	want := []string{"whiteboard.update", "whiteboard.query", "whiteboard.explore", "playbook.read", "transcript.search", "transcript.read"}
	if spec.Holder != nil || !spec.silentReport || spec.PermissionLevel != PermissionReadOnly || !spec.ExecCutover || !spec.FSCutover || !spec.RemoveSubagents || spec.CapabilityGrants != nil ||
		len(spec.Profile.Tools)+len(spec.Profile.MCPServers)+len(spec.Profile.Plugins) != 0 || !slices.Equal(spec.Profile.WSTools, want) || !slices.Equal(spec.workerDirectTools, want) ||
		spec.WSMCP == nil || spec.WSMCP.Command != "" || spec.WSMCP.Env[EnvAgentSessionKey] != "" || spec.WSMCP.Env[EnvAllowedTools] != strings.Join(want, ",") || spec.MCPSession == nil {
		t.Fatal("incorrect private executor launch permissions")
	}
	session := spec.MCPSession
	session.Started(nil, 123)
	hello, void, ok := f.runner.ResolveMCPToken(session.Token)
	key, id := hello.Env[EnvAgentSessionKey], hello.Conversation
	c := f.runner.resident(id)
	if !ok || !hello.RouterExplore || key != f.spy.key || !IsRouterExploreKey(key) || c == nil || c.record().BoardSidecarRequest != "" {
		t.Fatal("missing private token or ordinary request created")
	}
	if _, ok := f.runner.RouterBoardOwner(id, f.lead.WSKey); ok {
		t.Fatal("board tool accepted another credential")
	}
	if owner, ok := f.runner.RouterBoardOwner(id, key); !ok || owner != f.lead.WSKey || !f.runner.RouterTranscriptOwns(id, key, f.c.id) ||
		f.runner.RouterTranscriptOwns(id, key, "other") || f.runner.RouterTranscriptOwns(id, f.lead.WSKey, f.c.id) {
		t.Fatal("invalid private executor ownership")
	}
	return silentWorker{c: c, p: p, hello: hello, token: session.Token, void: void}
}

func (f *boardRunnerFixture) settled(t *testing.T, b *boardRoute, status string) wsdashboard.RouterCard {
	t.Helper()
	wstestutil.WaitSignal(t, "board release and Lead unpin", b.done)
	h := f.runner.RouterHistory(f.c.id)
	// A clean pre card adds one revision for its server-side dismissal. Cases
	// that cannot checkpoint or publish assert their history directly.
	dismissed := b.card.Route == boardPre && status == TurnDone && f.spy.clean
	revision := uint64(2)
	if dismissed {
		revision = 3
	}
	if h.Revision != revision || len(h.Cards) != 1 || h.Cards[0].Dismissed != dismissed || h.Cards[0].ID != b.card.ID || h.Cards[0].Status != status || h.Cards[0].Route != b.card.Route || h.Cards[0].Query != b.card.Query ||
		f.spy.attempts != 1 || f.spy.finishes != 1 || f.spy.releases != 1 || f.spy.result.Status != status || f.c.boardRoute.Load() != nil {
		t.Fatalf("settlement %s: revision %d, result %s, calls %d/%d/%d", status, h.Revision, f.spy.result.Status, f.spy.attempts, f.spy.finishes, f.spy.releases)
	}
	// A loop still selecting on boardDone can handle a control request
	// with inbox delivery masked. Cross that select, then flush prior wakes.
	if !f.c.do(func() {}) || !f.c.do(func() {}) {
		t.Fatal("Lead loop ended")
	}
	if q, err := f.config.ChildMailStore().ReplyQueue(f.c.id); err != nil || len(q) != 0 || len(f.reports.list()) != 0 {
		t.Fatalf("unexpected ordinary mail %v %v", q, err)
	}
	return h.Cards[0]
}

func TestRouterBoardDirect(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		readOnly    bool
	}{
		{"read", boardQuestion, true},
		{"housekeeping", "Clean up board formatting only.", false},
		{"embedded", "Explain what clean up board formatting only means?", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBoardRunner(t)
			b, route := f.admit(t, boardDirect, routerQuestion(tc.query))
			if f.spy.request.ReadOnly != tc.readOnly {
				t.Fatal("incorrect board write permission")
			}
			w := f.launch(t, route)
			answer := "First line.\nSee plan.go:42 and https://example.org/plan."
			if tc.name == "read" {
				answer += "\n" + strings.Repeat("한", routerPassiveExcerptBytes) + "end of retained answer"
			}
			w.p.reply(answer)
			card := f.settled(t, b, TurnDone)
			f.gone(t, w)
			if card.Answer != answer || !slices.Equal(card.Citations, []string{"plan.go:42", "https://example.org/plan"}) || f.backend.startCount() != 1 {
				t.Fatalf("answer bytes %d/%d citations %.80q starts %d", len(card.Answer), len(answer), card.Citations, f.backend.startCount())
			}
			if _, err := f.runner.Send(f.c.id, "Use that evidence"); err != nil {
				t.Fatal(err)
			}
			body := f.backend.waitProc(t, 1).nextSent(t)
			for _, want := range []string{
				"T1 [" + card.ID + "]", "T2 [" + card.ID + "]", "whiteboard-executor", tc.query,
				routerPrefix(answer, routerPassiveExcerptBytes), "Citation: plan.go:42",
				"Citation: https://example.org/plan", "Use that evidence",
			} {
				if !strings.Contains(body, want) {
					t.Fatalf("missing passive handoff %.80q", want)
				}
			}
			if strings.Contains(body, f.spy.report) || strings.Contains(body, "end of retained answer") || strings.Contains(body, "router history ID "+card.ID) != (tc.name == "read") {
				t.Fatal("bad excerpt, reference or ordinary executor report leaked")
			}
			f.c.do(func() {})
			if _, takes := f.c.passive.render(b.gen); len(takes) != 0 {
				t.Fatal("accepted handoff remained pending")
			}
		})
	}
}
