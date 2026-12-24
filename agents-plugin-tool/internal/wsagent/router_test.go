package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

type routerFixture struct {
	*silentFixture
	pool *fakeSupervisorPool
	c    *conv
}

func enableRouter(t *testing.T, r *Runner, leadID string, enabled bool) {
	t.Helper()
	if _, err := r.SetUserMessagePreRouter(leadID, enabled); err != nil {
		t.Fatal(err)
	}
}

func newRouterFixture(t *testing.T) *routerFixture {
	t.Helper()
	s := newSilentFixture(t)
	f := &routerFixture{s, newFakeSupervisorPool(), s.runner.resident(s.lead.ReplyID)}
	enableRouter(t, f.runner, f.c.id, true)
	f.lead = f.c.record()
	f.runner.SetUserRouter(f.pool, nil)
	return f
}

func pinRouterRing(t *testing.T, c *conv) string {
	t.Helper()
	dir := wslive.RingDir(c.dir)
	unpin := wslive.PinRing(dir)
	t.Cleanup(func() {
		if err := unpin(); err != nil {
			t.Error(err)
		}
	})
	return dir
}

func routerQuestion(query string) wsinbox.Entry {
	return wsinbox.Entry{User: true, Operator: true, Parts: []string{query}}
}

func routerDecision(name string) string {
	return fmt.Sprintf(`{"route":%q,"confidence":"high","mixed":false,"lead_delivery":"follow_up"}`, name)
}

// routedAway reports a route that takes ownership away from the Lead. A
// Lead verdict returns a non-admitting leadRoute that only carries delivery.
func routedAway(route wsdashboard.PageRoute) bool {
	_, lead := route.(*leadRoute)
	return route != nil && !lead
}

func (f *routerFixture) classify(t *testing.T, name, query string) (wsdashboard.PageRoute, *wsinbox.StagedMessage) {
	t.Helper()
	staged, err := wsinbox.StageMessage(routerQuestion(query), time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision(name)})
	route := f.runner.ClassifyPageInput(context.Background(), f.c.id, staged.Entry())
	if route == nil {
		t.Fatalf("no candidate for %s (%d pool calls)", name, len(f.pool.requests()))
	}
	return route, staged
}

func checkRouterFallback(t *testing.T, route wsdashboard.PageRoute, staged *wsinbox.StagedMessage) {
	t.Helper()
	dir := wsinbox.Dir(t.TempDir())
	id, routed, err := staged.Commit(dir, true, route.Admit)
	if err != nil || routed {
		t.Fatalf("unexpected admission %q, %v, %v", id, routed, err)
	}
	held, err := wsinbox.Held(dir)
	if err != nil || len(held) != 1 || held[0].ID() != id || !reflect.DeepEqual(held[0].Entry, staged.Entry()) {
		t.Fatalf("fallback %q = %+v %v", id, held, err)
	}
}

func TestRouterStaleAdmission(t *testing.T) {
	for _, tc := range []string{"disabled", "replaced", "unavailable", "different input", "closed", "reopened"} {
		t.Run(tc, func(t *testing.T) {
			f := newRouterFixture(t)
			r, id := f.runner, f.c.id
			route, staged := f.classify(t, "explore_new", "Where is the entry point?")
			switch tc {
			case "disabled":
				enableRouter(t, r, id, false)
			case "replaced":
				r.SetUserRouter(f.pool, nil)
			case "unavailable":
				r.SetEndpoint("")
			case "different input":
				var err error
				staged, err = wsinbox.StageMessage(routerQuestion("Write the file."), time.Now(), false)
				if err != nil {
					t.Fatal(err)
				}
			case "closed", "reopened":
				if _, err := r.CloseConversation(id); err != nil {
					t.Fatal(err)
				}
				if tc == "reopened" {
					if _, err := r.Reopen(id); err != nil {
						t.Fatal(err)
					}
				}
			}
			checkRouterFallback(t, route, staged)
			if len(r.RouterHistory(id).Cards) != 0 || len(f.c.router.snapshot()) != 0 || f.backend.startCount() != 0 {
				t.Fatal("stale route published work")
			}
		})
	}
}

func TestRouterHistoryPressureFallsBack(t *testing.T) {
	for _, byBytes := range []bool{false, true} {
		t.Run(fmt.Sprintf("bytes=%t", byBytes), func(t *testing.T) {
			f := newRouterFixture(t)
			count, answer := routerHistoryMaxCards, "short"
			var refs []string
			if byBytes {
				count = routerHistoryMaxBytes / (routerAnswerMaxBytes + routerCitationMaxBytes)
				answer = strings.Repeat("a", routerAnswerMaxBytes)
				refs = []string{strings.Repeat("r", routerCitationMaxBytes)}
			}
			for i := range count {
				card := routerTestCard(i)
				dispatchRouterCard(t, f.c, card)
				if !f.c.finishRouter(f.lead.OpenGen, card.ID, TurnDone, answer, refs) {
					t.Fatal("completion refused")
				}
			}
			before := f.runner.RouterHistory(f.c.id)
			route, staged := f.classify(t, "explore_new", "What is left?")
			checkRouterFallback(t, route, staged)
			if !reflect.DeepEqual(before, f.runner.RouterHistory(f.c.id)) || len(f.c.router.snapshot()) != 0 || f.backend.startCount() != 0 {
				t.Fatal("capacity failure evicted protected work or started an explorer")
			}
		})
	}
}

// routerDashboard is a real isolated dashboard daemon in front of a real
// Runner and hosted Lead. The only scripted components are the classifier
// model and the worker backend.
type routerDashboard struct {
	*silentFixture
	d      *wsdashboard.Daemon
	pool   *fakeSupervisorPool
	id     string
	cookie *http.Cookie
}

func newRouterDashboard(t *testing.T) *routerDashboard {
	t.Helper()
	f := newSilentFixture(t)
	f.runner.Close()
	r := NewRunner(f.config)
	f.runner = r
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: f.dir, Home: t.TempDir(), Sessions: hostedPageSessions{}, Agents: r})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r.SetEndpoint(f.endpoint)
	pool := newFakeSupervisorPool()
	r.SetUserRouter(pool, d.RouterChanged)
	lead, err := r.CreateLead(BackendClaude, f.root, LeadOptions{Model: "claude-large"})
	if err != nil {
		t.Fatal(err)
	}
	id := lead.ID
	enableRouter(t, r, id, true)
	f.lead = r.resident(id).record()
	pinRouterRing(t, r.resident(id))
	d.Index().Refresh()
	eventually(t, "hosted Lead visible", func() bool { s, ok := d.Index().Session(id); return ok && s.Hosted })
	return &routerDashboard{f, d, pool, id, daemonCookieForTest(t, d)}
}

// send serves one trusted local, same-origin request for the Lead; router
// adds the composer's X-WS-Router opt-in header.
func (rd *routerDashboard) send(method, path, body string, router bool) *httptest.ResponseRecorder {
	base := "http://127.0.0.1"
	req := httptest.NewRequest(method, base+"/s/"+rd.id+"/"+path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1234"
	req.AddCookie(rd.cookie)
	req.Header.Set("Origin", base)
	if router {
		req.Header.Set("X-WS-Router", "1")
	}
	res := httptest.NewRecorder()
	rd.d.Handler().ServeHTTP(res, req)
	return res
}

func (rd *routerDashboard) request(t *testing.T, method, path, body string) []byte {
	t.Helper()
	res := rd.send(method, path, body, true)
	if res.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, res.Code, res.Body)
	}
	return res.Body.Bytes()
}

// Exercise the dashboard's actual optional interface assertions and PageInput
// lock ordering. The only scripted components are the model and worker backend.
func TestUserMessageRouterDashboard(t *testing.T) {
	rd := newRouterDashboard(t)
	r, id, pool := rd.runner, rd.id, rd.pool
	pool.script("haiku", supervisorPoolReply{text: routerDecision("explore_new")})
	var ack struct {
		ID     string
		Routed bool
	}
	if err := json.Unmarshal(rd.request(t, http.MethodPost, "message", `{"text":"Where is the entry point?"}`), &ack); err != nil || !ack.Routed || ack.ID == "" {
		t.Fatalf("ack %+v %v, calls %d", ack, err, len(pool.requests()))
	}
	p := rd.backend.waitProc(t, 0)
	if !strings.Contains(p.nextSent(t), "Where is the entry point?") {
		t.Fatal("wrong worker input")
	}
	p.reply("See main.go:37")
	eventually(t, "router completion", func() bool {
		cards := r.RouterHistory(id).Cards
		return len(cards) == 1 && cards[0].Status == TurnDone
	})
	var s wsdashboard.RouterSnapshot
	if err := json.Unmarshal(rd.request(t, http.MethodGet, "router", ""), &s); err != nil || s.Generation == "" ||
		s.Revision != 2 || len(s.Cards) != 1 || s.Cards[0].ID != ack.ID || s.Cards[0].Answer != "See main.go:37" {
		t.Fatalf("history %+v %v", s, err)
	}
	if rd.backend.startCount() != 1 || len(pool.requests()) != 1 {
		t.Fatal("unexpected model work")
	}
	rd.quiet(t)
}

func TestRouterLegacyGlobalConfigHasNoEffect(t *testing.T) {
	f := newSilentFixture(t)
	r, id := f.runner, f.lead.ReplyID
	pool := newFakeSupervisorPool()
	r.SetUserRouter(pool, nil)
	resolver := wsconfig.NewResolver(f.config.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgentUserMessagePreRouter, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if value, ok := wsconfig.GlobalOverride(f.config.Config, wsconfig.ItemAgentUserMessagePreRouter); !ok || value != "true" {
		t.Fatalf("legacy pre-router global = (%q, %t), want true", value, ok)
	}

	// Legacy global true must not route when the per-session mode is off.
	pool.script("haiku", supervisorPoolReply{text: routerDecision("explore_new")})
	if r.ClassifyPageInput(context.Background(), id, routerQuestion("Where is the parser?")) != nil || len(pool.requests()) != 0 {
		t.Fatalf("legacy global enabled classification with per-session mode off (calls=%d)", len(pool.requests()))
	}

	// Legacy global false must not disable routing when the per-session mode is on.
	if err := resolver.Set(wsconfig.ItemAgentUserMessagePreRouter, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	enableRouter(t, r, id, true)
	pool.script("haiku", supervisorPoolReply{text: routerDecision("explore_new")})
	if r.ClassifyPageInput(context.Background(), id, routerQuestion("Where is the parser?")) == nil || len(pool.requests()) != 1 {
		t.Fatalf("per-session mode on failed to classify with legacy global off (calls=%d)", len(pool.requests()))
	}
	f.quiet(t)
}

func TestRouterPreRouterExploreIndependentOfWhiteboardOnly(t *testing.T) {
	f := newRouterFixture(t)
	if _, err := f.runner.SetWhiteboardOnly(f.c.id, false); err != nil {
		t.Fatal(err)
	}
	if rec := f.c.record(); rec.WhiteboardOnly || !rec.UserMessagePreRouter {
		t.Fatalf("record after whiteboard_only off = %+v, want pre-router still on", rec)
	}
	card, p := f.dispatch(t, "explore_new", "Where is the parser?", 0)
	checkRouterSchema(t, f.pool.requests()[0], "lead", "explore_new")
	f.answer(t, card, p, "parser.go:12")
	if rec := f.c.record(); rec.WhiteboardOnly || !rec.UserMessagePreRouter {
		t.Fatalf("whiteboard toggle clamped pre-router: %+v", rec)
	}
}
