package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// routerReasonMark is the searchable part of routerReasonText. No fixture
// writes it anywhere else.
const (
	routerReasonMark = "rationale-canary"
	routerReasonText = "저장소 조회 질문입니다 " + routerReasonMark
)

// routerReasonReplies are the reply members behind each card rationale.
var routerReasonReplies = []struct{ name, member, want string }{
	{"text", `,"reason":"` + routerReasonText + `"`, routerReasonText},
	{"omitted", ``, ""},
	{"empty", `,"reason":""`, ""},
}

func (f *routerFixture) classifyReason(t *testing.T, target, member string, e wsinbox.Entry) (wsdashboard.PageRoute, *wsinbox.StagedMessage) {
	t.Helper()
	m, err := wsinbox.StageMessage(e, time.UnixMilli(1761200000123), false)
	if err != nil {
		t.Fatal(err)
	}
	f.pool.script("haiku", supervisorPoolReply{text: fmt.Sprintf(
		`{"route":%q,"confidence":"high","mixed":false,"lead_delivery":"follow_up"%s}`, target, member)})
	route := f.runner.ClassifyPageInput(context.Background(), f.c.id, m.Entry())
	if !routedAway(route) {
		t.Fatalf("no %s candidate", target)
	}
	return route, m
}

// checkReason reads the only card from a snapshot and from its wire form.
func (f *routerFixture) checkReason(t *testing.T, id, status, want string) wsdashboard.RouterCard {
	t.Helper()
	cards := f.runner.RouterHistory(f.c.id).Cards
	if len(cards) != 1 || cards[0].ID != id || cards[0].Status != status || cards[0].RouteReason != want {
		t.Fatalf("%s card %+v, want reason %q", status, cards, want)
	}
	raw, err := json.Marshal(cards[0])
	if err != nil || strings.Contains(string(raw), `"route_reason"`) != (want != "") {
		t.Fatalf("card JSON %s %v", raw, err)
	}
	return cards[0]
}

// storedFiles counts the fixture's durable files that contain text. Hidden
// ".*.tmp" files are in-flight atomic writes, not durable ones, and are not
// opened; other hidden files, such as staged router forwards, are counted.
func (f *routerFixture) storedFiles(t *testing.T, text string) int {
	t.Helper()
	n := 0
	for _, root := range []string{f.dir, f.root, f.c.inbox} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			// A live runner may replace a file during the walk.
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			if name := d.Name(); strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
				return nil
			}
			raw, err := readFile(path)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if bytes.Contains(raw, []byte(text)) {
				n++
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return n
}

// checkReasonPrivate covers every sink other than the card itself.
func (f *routerFixture) checkReasonPrivate(t *testing.T, texts ...string) {
	t.Helper()
	passive, _ := f.c.passive.render(f.lead.OpenGen)
	skips, err := json.Marshal(f.runner.RouterPreExecute(""))
	if err != nil {
		t.Fatal(err)
	}
	for i, text := range append(texts, passive, string(skips)) {
		if strings.Contains(text, routerReasonMark) {
			t.Fatalf("sink %d received the routing rationale: %q", i, text)
		}
	}
	if n := f.storedFiles(t, routerReasonMark); n != 0 {
		t.Fatalf("%d durable files hold the routing rationale", n)
	}
}

func TestRouterReasonExploreCard(t *testing.T) {
	for _, tc := range routerReasonReplies {
		t.Run(tc.name, func(t *testing.T) {
			f := newRouterFixture(t)
			route, m := f.classifyReason(t, "explore_new", tc.member, routerQuestion("Where is the parser?"))
			id, ok, err := m.Commit(f.c.inbox, true, route.Admit)
			if err != nil || !ok {
				t.Fatalf("admit = %v %v", ok, err)
			}
			card := f.checkReason(t, id, "running", tc.want)
			route.Start()
			p := f.backend.waitProc(t, 0)
			prompt := p.nextSent(t)
			f.answer(t, card, p, "See parse.go:1")
			f.checkReason(t, id, TurnDone, tc.want)
			if block, takes := f.c.passive.render(f.lead.OpenGen); len(takes) != 2 || !strings.Contains(block, "T2 ["+id+"]") {
				t.Fatalf("passive context %q", block)
			}
			f.checkReasonPrivate(t, prompt)
		})
	}
}

func TestRouterReasonBoardCard(t *testing.T) {
	for _, target := range []string{boardDirect, boardPre} {
		for _, tc := range routerReasonReplies {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				f := newBoardRunner(t)
				entry := routerQuestion(boardQuestion)
				if target == boardPre {
					entry = boardDecisionInput()
				}
				route, m := f.classifyReason(t, target, tc.member, entry)
				f.readyReceiver(t)
				id, ok, err := f.commit(route, m, false)
				if err != nil || !ok {
					t.Fatalf("admit = %v %v", ok, err)
				}
				b := f.c.boardRoute.Load()
				f.checkReason(t, id, "running", tc.want)
				// The staged forward and answer journal exist before the start.
				if target == boardPre && f.storedFiles(t, entry.Parts[0]) == 0 {
					t.Fatal("durable scan missed the staged decision")
				}
				f.checkReasonPrivate(t)
				w := f.launch(t, route)
				w.p.reply("The plan is open.")
				f.settled(t, b, TurnDone)
				f.checkReason(t, id, TurnDone, tc.want)
				var prompts []string
				if target == boardPre {
					prompts = append(prompts, f.backend.waitProc(t, 1).nextSent(t))
					if !strings.Contains(prompts[0], entry.Parts[0]) {
						t.Fatalf("decision not forwarded: %q", prompts[0])
					}
				}
				f.checkReasonPrivate(t, prompts...)
			})
		}
	}
}

// Escalation updates the same card. Its Lead entry carries the original
// query and the explorer's note, never the rationale.
func TestRouterReasonRetainedThroughEscalation(t *testing.T) {
	f, _ := newEscalationFixture(t)
	const query = "Can you refactor router.go?"
	route, m := f.classifyReason(t, "explore_new", routerReasonReplies[0].member, routerQuestion(query))
	id, ok, err := m.Commit(f.c.inbox, true, route.Admit)
	if err != nil || !ok {
		t.Fatalf("admit = %v %v", ok, err)
	}
	route.Start()
	p := f.backend.waitProc(t, 0)
	explorer := p.nextSent(t)
	child, key := escalationCaller(t, f, id)
	if res := f.runner.RouterEscalate(child.id, key, "needs an edit", "refactor"); res.Status != RouterEscalationSent {
		t.Fatalf("escalate = %+v", res)
	}
	card := f.checkReason(t, id, "running", routerReasonText)
	if card.EscalationState != "sent" {
		t.Fatalf("running escalation state %q", card.EscalationState)
	}
	lead := f.backend.waitProc(t, 1).nextSent(t)
	if !strings.Contains(escalationBlock(t, lead, id), query) {
		t.Fatalf("escalation lost the query: %q", lead)
	}
	f.answer(t, card, p, "Handed over.")
	if card = f.checkReason(t, id, TurnDone, routerReasonText); card.EscalationState != "sent" {
		t.Fatalf("settled escalation state %q", card.EscalationState)
	}
	f.checkReasonPrivate(t, explorer, lead)
}

// Both targets decline inside their own admission here. The input returns to
// the Lead unchanged and the Skip Ring records only its fixed code.
func TestRouterReasonDeclinedAdmission(t *testing.T) {
	for _, target := range []string{"explore_new", boardDirect} {
		t.Run(target, func(t *testing.T) {
			f := newBoardRunner(t)
			route, m := f.classifyReason(t, target, routerReasonReplies[0].member, routerQuestion(boardQuestion))
			f.c.withRouter(func(p *passiveInput) bool {
				p.router.pinnedBytes = routerHistoryMaxBytes
				return true
			})
			checkRouterFallback(t, route, m)
			if n := routerFailureCount(t, f.runner, f.c.id, routerSkipCardUnavailable); n != 1 {
				t.Fatalf("card_unavailable count = %d", n)
			}
			if cards := f.runner.RouterHistory(f.c.id).Cards; len(cards) != 0 {
				t.Fatalf("declined admission left %+v", cards)
			}
			f.checkReasonPrivate(t)
		})
	}
}

func TestRouterReasonHistoryBudget(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	gen := c.openGen()
	entry := func(id string) (card wsdashboard.RouterCard, size int) {
		c.withRouter(func(p *passiveInput) bool {
			if e := p.router.entries[id]; e != nil {
				card, size = e.card, e.bytes
			}
			return true
		})
		return
	}
	plain, reasoned := routerTestCard(1), routerTestCard(2)
	reasoned.RouteReason = routerReasonText
	n := len(routerReasonText)
	if n == utf8.RuneCountInString(routerReasonText) {
		t.Fatal("fixture must tell bytes from runes")
	}

	dispatchRouterCard(t, c, plain)
	dispatchRouterCard(t, c, reasoned)
	_, base := entry(plain.ID)
	held, size := entry(reasoned.ID)
	if size != base+n || held.RouteReason != routerReasonText || unsafe.StringData(held.RouteReason) == unsafe.StringData(reasoned.RouteReason) {
		t.Fatalf("reserved %d bytes for %q, want %d and an owned copy", size, held.RouteReason, base+n)
	}
	for _, card := range []wsdashboard.RouterCard{plain, reasoned} {
		if !c.finishRouter(gen, card.ID, TurnDone, "answer", nil) {
			t.Fatal("finish")
		}
	}
	_, base = entry(plain.ID)
	held, size = entry(reasoned.ID)
	visible, pinned, _ := routerHistoryAccounting(c)
	if size != base+n || held.RouteReason != routerReasonText || visible != base+size || pinned != visible {
		t.Fatalf("settled %d and %d bytes, visible %d, pinned %d", base, size, visible, pinned)
	}

	// The last free bytes admit a card only without its rationale.
	next := routerTestCard(3)
	if !c.reserveRouter(gen, next) {
		t.Fatal("reserve")
	}
	_, size = entry(next.ID)
	c.cancelRouter(gen, next.ID)
	c.withRouter(func(p *passiveInput) bool {
		p.router.pinnedBytes = routerHistoryMaxBytes - size
		return true
	})
	next.RouteReason = "x"
	if c.reserveRouter(gen, next) {
		t.Fatal("rationale bytes exceeded the history cap")
	}
	next.RouteReason = ""
	if !c.reserveRouter(gen, next) {
		t.Fatal("card without a rationale refused at the cap")
	}
	c.cancelRouter(gen, next.ID)

	// An oversized rationale is clipped on a rune boundary, never refused.
	c.withRouter(func(p *passiveInput) bool {
		p.router.pinnedBytes = pinned
		return true
	})
	next.RouteReason = strings.Repeat("가", routerLabelMaxBytes)
	if !c.reserveRouter(gen, next) {
		t.Fatal("oversized rationale cost the admission")
	}
	held, clipped := entry(next.ID)
	want := strings.Repeat("가", routerReasonMaxRunes-1) + "…"
	if got := held.RouteReason; got != want || utf8.RuneCountInString(got) > routerReasonMaxRunes || !utf8.ValidString(got) ||
		clipped != size+len(want) {
		t.Fatalf("clipped rationale %q has %d runes, entry %d", got, utf8.RuneCountInString(got), clipped)
	}
}
