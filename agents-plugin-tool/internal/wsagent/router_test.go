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

func enableRouter(t *testing.T, r *Runner, enabled bool) {
	t.Helper()
	resolver := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgentUserMessagePreRouter, fmt.Sprint(enabled), wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
}

func newRouterFixture(t *testing.T) *routerFixture {
	t.Helper()
	s := newSilentFixture(t)
	f := &routerFixture{s, newFakeSupervisorPool(), s.runner.resident(s.lead.ReplyID)}
	enableRouter(t, f.runner, true)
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
	return fmt.Sprintf(`{"route":%q,"confidence":"high","mixed":false}`, name)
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
				enableRouter(t, r, false)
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

// Exercise the dashboard's actual optional interface assertions and PageInput
// lock ordering. The only scripted components are the model and worker backend.
func TestUserMessageRouterDashboard(t *testing.T) {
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
	enableRouter(t, r, true)
	lead, err := r.CreateLead(BackendClaude, f.root, LeadOptions{Model: "claude-large"})
	if err != nil {
		t.Fatal(err)
	}
	id := lead.ID
	f.lead = r.resident(id).record()
	pinRouterRing(t, r.resident(id))
	d.Index().Refresh()
	eventually(t, "hosted Lead visible", func() bool { s, ok := d.Index().Session(id); return ok && s.Hosted })
	cookie := daemonCookieForTest(t, d)
	request := func(method, path, body string) []byte {
		t.Helper()
		base := "http://127.0.0.1"
		req := httptest.NewRequest(method, base+"/s/"+id+"/"+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		req.AddCookie(cookie)
		req.Header.Set("Origin", base)
		req.Header.Set("X-WS-Router", "1")
		res := httptest.NewRecorder()
		d.Handler().ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, res.Code, res.Body)
		}
		return res.Body.Bytes()
	}
	pool.script("haiku", supervisorPoolReply{text: routerDecision("explore_new")})
	var ack struct {
		ID     string
		Routed bool
	}
	if err := json.Unmarshal(request(http.MethodPost, "message", `{"text":"Where is the entry point?","steer":true}`), &ack); err != nil || !ack.Routed || ack.ID == "" {
		t.Fatalf("ack %+v %v, calls %d", ack, err, len(pool.requests()))
	}
	p := f.backend.waitProc(t, 0)
	if !strings.Contains(p.nextSent(t), "Where is the entry point?") {
		t.Fatal("wrong worker input")
	}
	p.reply("See main.go:37")
	eventually(t, "router completion", func() bool {
		cards := r.RouterHistory(id).Cards
		return len(cards) == 1 && cards[0].Status == TurnDone
	})
	var s wsdashboard.RouterSnapshot
	if err := json.Unmarshal(request(http.MethodGet, "router", ""), &s); err != nil || s.Generation == "" ||
		s.Revision != 2 || len(s.Cards) != 1 || s.Cards[0].ID != ack.ID || s.Cards[0].Answer != "See main.go:37" {
		t.Fatalf("history %+v %v", s, err)
	}
	if f.backend.startCount() != 1 || len(pool.requests()) != 1 {
		t.Fatal("unexpected model work")
	}
	f.quiet(t)
}
