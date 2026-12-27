package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// replacingProc reports turn-replacing steer semantics through the optional
// interface controlsFor reads; it is never driven.
type replacingProc struct {
	Process
	replaces bool
}

func (p replacingProc) SteerReplacesTurn() bool { return p.replaces }

// setRouterLeadState installs the delivery state the classifier prompt and
// the commit re-check read, restoring the original process and turn flag.
func setRouterLeadState(t *testing.T, c *conv, busy, replaces bool) {
	t.Helper()
	c.mu.Lock()
	proc, turn := c.proc, c.turn
	c.proc, c.turn = replacingProc{Process: proc, replaces: replaces}, busy
	c.mu.Unlock()
	t.Cleanup(func() {
		c.mu.Lock()
		c.proc, c.turn = proc, turn
		c.mu.Unlock()
	})
}

func routerDelivery(route, confidence string, mixed bool, delivery string) string {
	return fmt.Sprintf(`{"route":%q,"confidence":%q,"mixed":%t,"lead_delivery":%q}`, route, confidence, mixed, delivery)
}

// withRouterReason puts a raw JSON reason ahead of the routing fields, so a
// reply only parses when the whole value is consumed.
func withRouterReason(reply, reason string) string {
	return `{"reason":` + reason + `,` + strings.TrimPrefix(reply, `{`)
}

func routerDowngrades(t *testing.T, f *routerFixture) uint64 {
	t.Helper()
	sum := f.runner.RouterPreExecute(f.c.id)
	if sum == nil {
		t.Fatal("missing pre-execute summary")
	}
	return sum.Counts[routerSkipSteerDowngraded]
}

func TestRouterLeadDeliveryOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name               string
		busy, replaces     bool
		reply              string
		away, steer        bool
		classifyDowngrades uint64
	}{
		{"busy steer", true, false, routerDelivery("lead", "high", false, "steer"), false, true, 0},
		{"busy replacing steer", true, true, routerDelivery("lead", "high", false, "steer"), false, true, 0},
		{"busy follow_up", true, false, routerDelivery("lead", "high", false, "follow_up"), false, false, 0},
		{"idle steer", false, false, routerDelivery("lead", "high", false, "steer"), false, false, 1},
		{"busy low steer", true, false, routerDelivery("lead", "low", false, "steer"), false, false, 1},
		{"busy medium steer", true, false, routerDelivery("lead", "medium", false, "steer"), false, false, 1},
		{"busy mixed steer", true, false, routerDelivery("explore_new", "high", true, "steer"), false, false, 1},
		{"busy mixed lead steer", true, false, routerDelivery("lead", "high", true, "steer"), false, false, 1},
		{"busy steer with reason", true, false, withRouterReason(routerDelivery("lead", "high", false, "steer"), `"사용자가 진행 중인 작업을 멈추라고 했습니다."`), false, true, 0},
		{"busy steer with blank reason", true, false, withRouterReason(routerDelivery("lead", "high", false, "steer"), `" "`), false, true, 0},
		{"busy steer with object reason", true, false, withRouterReason(routerDelivery("lead", "high", false, "steer"), `{"lead_delivery":"follow_up"}`), false, true, 0},
		{"busy steer with overlong reason", true, false, withRouterReason(routerDelivery("lead", "high", false, "steer"), `"`+strings.Repeat("가", 1000)+`"`), false, true, 0},
		{"explore ignores delivery", true, false, routerDelivery("explore_new", "high", false, "steer"), true, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRouterFixture(t)
			setRouterLeadState(t, f.c, tc.busy, tc.replaces)
			f.pool.script("haiku", supervisorPoolReply{text: tc.reply})
			route := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Stop, use the other parser instead"))
			if routedAway(route) != tc.away || len(f.pool.requests()) != 1 {
				t.Fatalf("route %T away=%t, requests %d", route, routedAway(route), len(f.pool.requests()))
			}
			var prompt struct {
				LeadBusy     *bool `json:"lead_busy"`
				ReplacesTurn *bool `json:"replaces_turn"`
				Images       *bool `json:"explore_reads_images"`
			}
			if err := json.Unmarshal([]byte(f.pool.requests()[0].Prompt), &prompt); err != nil || prompt.LeadBusy == nil ||
				*prompt.LeadBusy != tc.busy || prompt.ReplacesTurn == nil || *prompt.ReplacesTurn != tc.replaces || prompt.Images == nil {
				t.Fatalf("prompt state %+v %v", prompt, err)
			}
			if got := routerDowngrades(t, f); got != tc.classifyDowngrades {
				t.Fatalf("classify downgrades = %d, want %d", got, tc.classifyDowngrades)
			}
			if tc.away {
				return
			}
			lead := route.(*leadRoute)
			if lead.Admit(wsinbox.Record{}) {
				t.Fatal("lead route admitted ownership")
			}
			lead.Start()
			if lead.steer != tc.steer || lead.SteerAtCommit(true) != tc.steer || lead.SteerAtCommit(true) != tc.steer {
				t.Fatalf("steer = %t, want %t", lead.steer, tc.steer)
			}
			if got := routerDowngrades(t, f); got != tc.classifyDowngrades {
				t.Fatalf("commit recorded a downgrade for a settled verdict: %d", got)
			}
			if len(f.runner.RouterHistory(f.c.id).Cards) != 0 || f.backend.startCount() != 0 {
				t.Fatal("lead route dispatched work")
			}
		})
	}
}

// The commit re-check reads live state: any change since the prompt that
// voids the verdict downgrades to follow_up and records steer_downgraded once.
func TestRouterLeadSteerCommitRecheck(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, f *routerFixture, route *leadRoute)
		steer  bool
	}{
		{"unchanged", func(*testing.T, *routerFixture, *leadRoute) {}, true},
		{"cannot steer", nil, false},
		{"turn ended", func(t *testing.T, f *routerFixture, _ *leadRoute) { setRouterLeadState(t, f.c, false, false) }, false},
		{"became replacing", func(t *testing.T, f *routerFixture, _ *leadRoute) { setRouterLeadState(t, f.c, true, true) }, false},
		{"toggle off", func(t *testing.T, f *routerFixture, _ *leadRoute) { enableRouter(t, f.runner, f.c.id, false) }, false},
		{"stale generation", func(_ *testing.T, _ *routerFixture, route *leadRoute) { route.gen++ }, false},
		{"router replaced", func(_ *testing.T, f *routerFixture, _ *leadRoute) {
			f.runner.SetUserRouter(newFakeSupervisorPool(), nil)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRouterFixture(t)
			setRouterLeadState(t, f.c, true, false)
			f.pool.script("haiku", supervisorPoolReply{text: routerDelivery("lead", "high", false, "steer")})
			route, ok := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Cancel that, it is wrong")).(*leadRoute)
			if !ok || !route.steer {
				t.Fatalf("route %+v is not a steer verdict", route)
			}
			canSteer := tc.change != nil
			if tc.change != nil {
				tc.change(t, f, route)
			}
			if got := route.SteerAtCommit(canSteer); got != tc.steer || route.SteerAtCommit(true) != tc.steer {
				t.Fatalf("SteerAtCommit = %t, want %t", got, tc.steer)
			}
			if tc.name == "router replaced" {
				return // the diagnostic belongs to the replaced router
			}
			want := uint64(0)
			if !tc.steer {
				want = 1
			}
			if got := routerDowngrades(t, f); got != want {
				t.Fatalf("downgrades = %d, want %d", got, want)
			}
		})
	}
}

// The classifier sees the raw user text and attachment metadata only: never
// appended file bodies, picked element text or console lines.
func TestRouterAttachmentMetadataQuery(t *testing.T) {
	f := newRouterFixture(t)
	const text = "What does this screenshot show?"
	entry := routerQuestion(text + "\n\n<textfile name='notes.txt'>SECRET-BODY</textfile>")
	entry.Routing = &wsinbox.RouterInput{Text: text, Attachments: []wsinbox.RouterAttachment{
		{Name: "shot.png", MIME: "image/png", Path: "/uploads/shot.png"},
		{Name: "notes.txt", MIME: "text/plain", Path: "/uploads/notes.txt"},
	}}
	entry.Picks = []wsinbox.Pick{{URL: "https://example.test", Selector: "#save", Text: "PICK-TEXT"}}
	entry.Consoles = []wsinbox.Console{{URL: "https://example.test/app", Lines: []string{"CONSOLE-LINE", "second"}}}
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
	if routedAway(f.runner.ClassifyPageInput(context.Background(), f.c.id, entry)) || len(f.pool.requests()) != 1 {
		t.Fatal("attachment send was not classified")
	}
	raw := f.pool.requests()[0].Prompt
	for _, leaked := range []string{"SECRET-BODY", "PICK-TEXT", "CONSOLE-LINE", "<textfile"} {
		if strings.Contains(raw, leaked) {
			t.Fatalf("classifier prompt leaked %q: %s", leaked, raw)
		}
	}
	var prompt struct {
		Query       string             `json:"query"`
		Count       int                `json:"attachment_count"`
		Attachments []routerAttachment `json:"attachments"`
	}
	if err := json.Unmarshal([]byte(raw), &prompt); err != nil {
		t.Fatal(err)
	}
	want := []routerAttachment{
		{Kind: "image", Name: "shot.png", MIME: "image/png", Path: "/uploads/shot.png"},
		{Kind: "file", Name: "notes.txt", MIME: "text/plain", Path: "/uploads/notes.txt"},
		{Kind: "web_pick", URL: "https://example.test", Selector: "#save"},
		{Kind: "console_log", URL: "https://example.test/app", Lines: 2},
	}
	if prompt.Query != text || prompt.Count != len(want) || fmt.Sprint(prompt.Attachments) != fmt.Sprint(want) {
		t.Fatalf("prompt query %q count %d attachments %+v", prompt.Query, prompt.Count, prompt.Attachments)
	}

	// Explicit steer is the user's own delivery choice and never classified.
	steer := routerQuestion("Stop now")
	steer.Steer = true
	if f.runner.ClassifyPageInput(context.Background(), f.c.id, steer) != nil || len(f.pool.requests()) != 1 {
		t.Fatal("explicit steer reached the classifier")
	}
}

// An attachment-only send (no text of its own) is classified with explorer
// targets whether or not the Lead is busy; text that is empty or blank with
// no attachment carries nothing to classify.
func TestRouterAttachmentOnlyClassified(t *testing.T) {
	only := wsinbox.Entry{User: true, Operator: true, Routing: &wsinbox.RouterInput{
		Attachments: []wsinbox.RouterAttachment{{Name: "trace.log", MIME: "text/plain", Path: "/uploads/trace.log"}},
	}}
	for _, busy := range []bool{false, true} {
		t.Run(fmt.Sprintf("busy=%t", busy), func(t *testing.T) {
			f := newRouterFixture(t)
			setRouterLeadState(t, f.c, busy, false)
			f.pool.script("haiku", supervisorPoolReply{text: routerDelivery("lead", "high", false, "steer")})
			route, ok := f.runner.ClassifyPageInput(context.Background(), f.c.id, only).(*leadRoute)
			if !ok || route.steer != busy || len(f.pool.requests()) != 1 {
				t.Fatalf("route %+v, requests %d", route, len(f.pool.requests()))
			}
			req := f.pool.requests()[0]
			checkRouterSchema(t, req, "lead", "explore_new")
			var prompt struct {
				Query       *string            `json:"query"`
				Images      *bool              `json:"explore_reads_images"`
				Attachments []routerAttachment `json:"attachments"`
			}
			if err := json.Unmarshal([]byte(req.Prompt), &prompt); err != nil || prompt.Query == nil || *prompt.Query != "" ||
				prompt.Images == nil || *prompt.Images || len(prompt.Attachments) != 1 || prompt.Attachments[0].Name != "trace.log" {
				t.Fatalf("attachment-only prompt %v: %s", err, req.Prompt)
			}
		})
	}
	f := newRouterFixture(t)
	for _, text := range []string{"", "  \n\t"} {
		if f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion(text)) != nil {
			t.Fatalf("empty send %q produced a route", text)
		}
	}
	if len(f.pool.requests()) != 0 {
		t.Fatal("empty send reached the classifier")
	}
}

// A reply without all four routing keys never takes the input away from the Lead:
// the classifier declines and the inbox keeps its normal follow_up delivery.
func TestRouterThreeKeyReplyKeepsLead(t *testing.T) {
	for _, reply := range []string{
		`{"route":"explore_new","confidence":"high","mixed":false}`,
		`{"route":"lead","confidence":"high","mixed":false}`,
		routerDelivery("explore_new", "high", false, "interrupt"),
	} {
		f := newRouterFixture(t)
		setRouterLeadState(t, f.c, true, false)
		f.pool.script("haiku", supervisorPoolReply{text: reply})
		if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Where is the parser?")); route != nil {
			t.Fatalf("reply %s produced route %T", reply, route)
		}
		sum := f.runner.RouterPreExecute(f.c.id)
		if sum == nil || sum.Counts[routerSkipClassifierInvalid] != 1 || sum.Counts[routerSkipSteerDowngraded] != 0 {
			t.Fatalf("reply %s counts = %+v", reply, sum)
		}
		if len(f.runner.RouterHistory(f.c.id).Cards) != 0 || f.backend.startCount() != 0 {
			t.Fatalf("reply %s dispatched work", reply)
		}
	}
}
