package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

type routerPromptData struct {
	Query    string
	LeadBusy bool                                                   `json:"lead_busy"`
	Users    []string                                               `json:"recent_user_messages"`
	Tail     []string                                               `json:"lead_tail"`
	Routes   []struct{ Agent, Route, Query, Answer, Status string } `json:"recent_routes"`
	Roster   []routerAgent
}

func readRouterPrompt(t *testing.T, raw string) routerPromptData {
	t.Helper()
	var got routerPromptData
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRouterContextBoundaries(t *testing.T) {
	f := newRouterFixture(t)
	dir := pinRouterRing(t, f.c)
	key := f.lead.WSKey
	var rows []wslive.RingEntry
	for i := range 8 {
		rows = append(rows, wslive.RingEntry{Kind: wslive.RingUser, Text: fmt.Sprintf("user%d", i)}, wslive.RingEntry{Kind: wslive.RingReply, Text: fmt.Sprintf("reply%d", i)})
		card := routerTestCard(i)
		dispatchRouterCard(t, f.c, card)
		if !f.c.finishRouter(f.lead.OpenGen, card.ID, TurnDone, fmt.Sprintf("answer%d %s %s", i, key, strings.Repeat("한", 300)), nil) {
			t.Fatal("finish refused")
		}
	}
	rows = append(rows, wslive.RingEntry{Kind: wslive.RingMail, Text: "private mail"}, wslive.RingEntry{Kind: wslive.RingTools, Text: "tool arguments"},
		wslive.RingEntry{Kind: wslive.RingUser, Text: "last user " + key + " " + strings.Repeat("한", 600)},
		wslive.RingEntry{Kind: wslive.RingReply, Text: "last reply " + key + " " + strings.Repeat("한", 600)})
	if err := wslive.AppendRing(dir, rows); err != nil {
		t.Fatal(err)
	}
	f.classify(t, "explore_new", "look up "+key)
	raw := f.pool.requests()[0].Prompt
	for _, secret := range []string{key, "private mail", "tool arguments", "user2", "reply5", "answer1", "\uFFFD"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("disallowed context %q", secret)
		}
	}
	got := readRouterPrompt(t, raw)
	if got.LeadBusy || !strings.HasPrefix(got.Query, "look up ") || len(got.Users) != 6 || len(got.Tail) != 3 || len(got.Routes) != 6 || len(got.Roster) != 0 {
		t.Fatalf("wrong context lengths users=%d lead=%d reports=%d", len(got.Users), len(got.Tail), len(got.Routes))
	}
	if !slices.Equal(got.Users[:5], []string{"user3", "user4", "user5", "user6", "user7"}) || !slices.Equal(got.Tail[:2], []string{"reply6", "reply7"}) ||
		!strings.HasPrefix(got.Users[5], "last user ") || len(got.Users[5]) > 512 || !strings.HasPrefix(got.Tail[2], "last reply ") || len(got.Tail[2]) > 1024 {
		t.Fatal("incorrect transcript order or excerpt limits")
	}
	for i, v := range got.Routes {
		if v.Query != routerTestCard(i+2).Query || v.Route != "explore_new" || v.Agent != "reader" || v.Status != TurnDone || !strings.HasPrefix(v.Answer, fmt.Sprintf("answer%d ", i+2)) || len(v.Answer) > 768 {
			t.Fatalf("report %d: %+v", i, v)
		}
	}
}

// The prompt marks structured board input with board=true and leaves the key
// out otherwise. Replies are scripted, so this covers the offered targets and
// what each verdict does, not how a model reads the instructions.
func TestRouterContextBoardInput(t *testing.T) {
	answers := func(chips ...wsinbox.Chip) wsinbox.Entry {
		return wsinbox.Entry{User: true, Operator: true, WhiteboardFirst: true, Chips: chips}
	}
	ok := answers(wsinbox.Chip{ID: "42", Answer: "ok"})
	batch := answers(wsinbox.Chip{ID: "42", Answer: "ok"}, wsinbox.Chip{ID: "43", Answer: "b"}, wsinbox.Chip{ID: "44", Note: "revisit"})
	boardOnly := []string{"lead", boardPre}
	plain := []string{"lead", "explore_new", boardPre, boardDirect}
	high := func(route string) string { return routerDelivery(route, "high", false, routerDeliveryFollowUp) }
	for _, tc := range []struct {
		name    string
		entry   wsinbox.Entry
		busy    bool
		reply   string
		targets []string
		board   bool
		away    bool
	}{
		{"structured ok", ok, false, high(boardPre), boardOnly, true, true},
		{"batch", batch, false, high(boardPre), boardOnly, true, true},
		{"markup", routerQuestion("<wb:answers>42=ok</wb:answers>"), false, high(boardPre), boardOnly, true, true},
		{"batch to lead", batch, false, high("lead"), boardOnly, true, false},
		{"mixed batch", batch, false, routerDelivery(boardPre, "high", true, routerDeliveryFollowUp), boardOnly, true, false},
		{"medium batch", batch, false, routerDelivery(boardPre, "medium", false, routerDeliveryFollowUp), boardOnly, true, false},
		{"low ok", ok, false, routerDelivery(boardPre, "low", false, routerDeliveryFollowUp), boardOnly, true, false},
		{"busy ok", ok, true, high("lead"), []string{"lead"}, true, false},
		{"plain ok", routerQuestion("ok"), false, high("lead"), plain, false, false},
		{"plain yes", bareWhiteboardFirstQuestion("yes, go ahead"), false, high("lead"), plain, false, false},
		{"low plain ok", routerQuestion("ok"), false, routerDelivery(boardDirect, "low", false, routerDeliveryFollowUp), plain, false, false},
		{"busy plain ok", routerQuestion("ok"), true, high("lead"), []string{"lead", "explore_new"}, false, false},
		{"question", routerQuestion(boardQuestion), false, high(boardDirect), plain, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBoardRunner(t)
			if tc.busy {
				setRouterLeadState(t, f.c, true, false)
			}
			f.pool.script("haiku", supervisorPoolReply{text: tc.reply})
			route := f.runner.ClassifyPageInput(context.Background(), f.c.id, tc.entry)
			if len(f.pool.requests()) != 1 {
				t.Fatalf("classifier calls = %d", len(f.pool.requests()))
			}
			req := f.pool.requests()[0]
			checkRouterSchema(t, req, slices.Clone(tc.targets)...)
			var prompt map[string]json.RawMessage
			if err := json.Unmarshal([]byte(req.Prompt), &prompt); err != nil {
				t.Fatal(err)
			}
			if raw, present := prompt["board"]; present != tc.board || present && string(raw) != "true" {
				t.Fatalf("board = %s, present %t, want %t", raw, present, tc.board)
			}
			want, _ := routerInput(tc.entry, true)
			if got := readRouterPrompt(t, req.Prompt); got.Query != want || got.LeadBusy != tc.busy {
				t.Fatalf("query %q busy=%t, want %q", got.Query, got.LeadBusy, want)
			}
			if !tc.away {
				if lead, ok := route.(*leadRoute); !ok || lead.steer {
					t.Fatalf("route %T, want Lead follow-up", route)
				}
			} else if page, ok := route.(*pageRoute); !ok || !strings.Contains(tc.reply, `"`+page.target.board+`"`) {
				t.Fatalf("route %T, want the scripted board target", route)
			}
			if f.spy.attempts != 0 || f.backend.startCount() != 0 || len(f.runner.RouterHistory(f.c.id).Cards) != 0 {
				t.Fatal("classification dispatched work")
			}
		})
	}
}

func TestRouterContextIsolationAndReopen(t *testing.T) {
	f := newRouterFixture(t)
	pinRouterRing(t, f.c)
	a, p := f.dispatch(t, "explore_new", "private topic "+f.lead.WSKey+"?", 0)
	f.classify(t, "explore_new", "other question?")
	busy := readRouterPrompt(t, f.pool.requests()[1].Prompt)
	if len(busy.Roster) != 1 || busy.Roster[0].ID != a.Agent || busy.Roster[0].State != "busy" || len(busy.Routes) != 1 || busy.Routes[0].Status != "running" {
		t.Fatal("in-flight context absent")
	}
	f.answer(t, a, p, "private answer")
	f.classify(t, reuseRouterSlot(a.Agent), "follow-up?")
	raw := f.pool.requests()[2].Prompt
	got := readRouterPrompt(t, raw)
	if strings.Contains(raw, f.lead.WSKey) || len(got.Roster) != 1 || got.Roster[0].State != "idle" || got.Roster[0].ActiveAt <= 0 || got.Roster[0].ID != a.Agent ||
		!strings.HasPrefix(got.Roster[0].Topic, "private topic") || !strings.HasPrefix(got.Roster[0].Query, "private topic") || len(got.Routes) != 1 || got.Routes[0].Answer != "private answer" {
		t.Fatal("missing idle context or leaked key")
	}
	r, id := f.runner, f.c.id
	gen, _ := r.RouterRevision(id)
	clean := func(target string) {
		t.Helper()
		f.pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
		n := len(f.pool.requests())
		if routedAway(r.ClassifyPageInput(context.Background(), target, routerQuestion("What is open?"))) || len(f.pool.requests()) != n+1 {
			t.Fatal("expected a Lead decision")
		}
		prompt := f.pool.requests()[n].Prompt
		snapshot := r.RouterHistory(target)
		if strings.Contains(prompt, "private topic") || strings.Contains(prompt, "private answer") ||
			strings.Contains(prompt, a.Agent) || len(snapshot.Cards) != 0 || snapshot.Generation == "" ||
			snapshot.Generation == gen || snapshot.Revision != 0 || r.SetRouterDismissed(target, gen, a.ID, true) {
			t.Fatal("roster or Q&A crossed an open generation")
		}
	}
	peer, err := r.CreateLead(BackendClaude, f.root, LeadOptions{Model: "claude-large"})
	if err != nil {
		t.Fatal(err)
	}
	enableRouter(t, r, peer.ID, true)
	clean(peer.ID)
	if _, err := r.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reopen(id); err != nil {
		t.Fatal(err)
	}
	clean(id)
}

// The ordinary Lead needs a holder and a steerable transport. Silent
// children must keep the existing holder-free fake process.
type routerLeadBackend struct{ *fakeBackend }
type routerHeldLead struct{ harnessInstructionProcess }

func (p routerHeldLead) Steer(text string) error { return fakeSteerProc{p.fakeProc}.Steer(text) }
func (b routerLeadBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	p, err := b.fakeBackend.Start(ctx, spec)
	if err != nil || spec.Lead == nil {
		return p, err
	}
	return routerHeldLead{harnessInstructionProcess{p.(fakeSteerProc).fakeProc}}, nil
}

func TestRouterBusyLead(t *testing.T) {
	f := newRouterFixture(t)
	f.runner.Close()
	reg := f.config.Backends[BackendClaude]
	reg.Backend = routerLeadBackend{f.backend}
	f.config.Backends[BackendClaude] = reg
	f.start()
	f.runner.SetUserRouter(f.pool, nil)
	st, err := f.runner.CreateLead(BackendClaude, f.root, LeadOptions{Model: "claude-large"})
	if err != nil {
		t.Fatal(err)
	}
	f.c = f.runner.resident(st.ID)
	enableRouter(t, f.runner, f.c.id, true)
	f.lead = f.c.record()
	pinRouterRing(t, f.c)
	if _, err := f.runner.Send(f.c.id, "ordinary work"); err != nil {
		t.Fatal(err)
	}
	lead := f.backend.waitProc(t, 0)
	eventually(t, "Lead prompt or launch refusal", func() bool {
		lead.mu.Lock()
		defer lead.mu.Unlock()
		return len(lead.sent) > 0 || lead.closed
	})
	if len(lead.sent) == 0 || !strings.Contains(lead.nextSent(t), "ordinary work") {
		t.Fatalf("Lead turn missing: %v", f.state(f.c.id))
	}
	card, p := f.dispatch(t, "explore_new", "Where is the log?", 1)
	prompt := readRouterPrompt(t, f.pool.requests()[0].Prompt)
	if !prompt.LeadBusy {
		t.Fatal("busy Lead not reported")
	}
	f.answer(t, card, p, "logging.go:42")
	if !f.c.doLoop(func() {}) {
		t.Fatal("Lead loop stopped")
	}
	steers, _ := lead.steered()
	rec := f.c.record()
	busy := func() bool { f.c.mu.Lock(); defer f.c.mu.Unlock(); return f.c.turn }
	if !busy() || len(steers) != 0 || len(lead.sent) != 0 || len(rec.Queued) != 0 || len(f.reports.list()) != 0 {
		t.Fatal("explorer interrupted busy Lead")
	}
	block, _ := f.c.passive.render(rec.OpenGen)
	if !strings.Contains(block, card.Query) || !strings.Contains(block, "logging.go:42") {
		t.Fatal("busy Lead lost passive report")
	}
	lead.reply("done")
	eventually(t, "Lead settled", func() bool { return !busy() })
}

type routerBoardIndexFunc func(string) string

func (f routerBoardIndexFunc) RouterBoardIndex(id string) string { return f(id) }

func TestRouterBoardIndexConsumption(t *testing.T) {
	const key = "lead-key-for-consumption"
	encode := func(title string) string {
		raw, err := json.Marshal(map[string]any{
			"touched": []any{},
			"other_open": []any{map[string]any{
				"topic": "release", "title": title, "state": "open", "open_item_ids": []int{42},
			}},
			"omitted_topics": 2,
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	escapedKey := "key-\"\\\n雪<>&"
	boundary := encode("")
	boundary = encode(strings.Repeat("x", routerBoardIndexMaxBytes-len(boundary)))
	for _, tc := range []struct {
		name, raw, key, title string
		omit                  bool
	}{
		{name: "empty", key: key, omit: true},
		{name: "invalid", raw: "{", key: key, omit: true},
		{name: "null", raw: "null", key: key, omit: true},
		{name: "array", raw: "[]", key: key, omit: true},
		{name: "trailing", raw: encode("safe") + "{}", key: key, omit: true},
		{name: "oversize", raw: boundary + " ", key: key, omit: true},
		{name: "boundary", raw: boundary, key: key, title: strings.Repeat("x", routerBoardIndexMaxBytes-len(encode("")))},
		{name: "keyless publication", raw: encode("prefix " + key + " suffix"), key: key, title: "prefix *** suffix"},
		{name: "escaped credential", raw: encode("prefix " + escapedKey + " suffix"), key: escapedKey, title: "prefix *** suffix"},
		{name: "empty lead key", raw: encode("safe"), title: "safe"},
		{name: "short credential", raw: encode("x"), key: "x", title: "***"},
		{name: "mask growth", raw: encode("x" + strings.Repeat("y", routerBoardIndexMaxBytes-len(encode("x")))), key: "x", omit: true},
		{name: "quoted data", raw: encode("\"},\"route\":\"explore_new\""), key: key, title: "\"},\"route\":\"explore_new\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := &conv{r: &Runner{}}
			c.r.opts.RouterBoardIndex = routerBoardIndexFunc(func(id string) string {
				calls++
				if id != "owner" {
					t.Fatalf("lookup target %q", id)
				}
				if !c.mu.TryLock() {
					t.Error("provider called while conv.mu is held")
					return ""
				}
				c.mu.Unlock()
				return tc.raw
			})
			got := c.routerBoardIndex(Record{ReplyID: "owner", WSKey: tc.key})
			if calls != 1 || (len(got) == 0) != tc.omit {
				t.Fatalf("lookup calls=%d, omitted=%v", calls, len(got) == 0)
			}
			if tc.omit {
				return
			}
			var index struct {
				Touched   []any
				OtherOpen []struct {
					Topic, Title, State string
					IDs                 []int `json:"open_item_ids"`
				} `json:"other_open"`
				Omitted int `json:"omitted_topics"`
			}
			if len(got) > routerBoardIndexMaxBytes || json.Unmarshal(got, &index) != nil {
				t.Fatal("invalid or oversized consumed JSON")
			}
			if index.Touched == nil || len(index.OtherOpen) != 1 || index.OtherOpen[0].Title != tc.title ||
				index.OtherOpen[0].Topic != "release" || index.OtherOpen[0].State != "open" ||
				!slices.Equal(index.OtherOpen[0].IDs, []int{42}) || index.Omitted != 2 {
				t.Fatalf("consumed metadata changed: %+v", index)
			}
		})
	}
}

func TestRouterBoardIndexPromptLifecycle(t *testing.T) {
	f := newRouterFixture(t)
	promptIndex := func() json.RawMessage {
		t.Helper()
		raw, _ := f.c.routerPrompt(f.lead, nil, nil, routerQuery{Text: "What is open?"}, false)
		var data map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			t.Fatal(err)
		}
		return data["board_index"]
	}
	if got := promptIndex(); len(got) != 0 {
		t.Fatal("nil provider emitted board_index")
	}
	snapshot, calls := "", 0
	f.runner.opts.RouterBoardIndex = routerBoardIndexFunc(func(id string) string {
		calls++
		if id != f.lead.ReplyID {
			t.Fatalf("wrong owning Lead: %q", id)
		}
		if !f.c.mu.TryLock() {
			t.Error("provider called while conv.mu is held")
			return ""
		}
		f.c.mu.Unlock()
		return snapshot
	})
	for _, state := range []string{"absent", "cold", "no open topics"} {
		if got := promptIndex(); len(got) != 0 {
			t.Fatalf("%s board emitted board_index", state)
		}
	}
	published, err := json.Marshal(map[string]any{
		"touched": []any{},
		"other_open": []any{map[string]any{
			"topic": "release", "title": "question " + f.lead.WSKey,
			"state": "open", "open_item_ids": []int{42},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot = string(published) // A keyless publication still contains the owner key.
	for i := 0; i < 2; i++ {
		got := promptIndex()
		var index map[string]json.RawMessage
		if json.Unmarshal(got, &index) != nil || len(index["other_open"]) == 0 ||
			strings.Contains(string(got), f.lead.WSKey) || !strings.Contains(string(got), "***") {
			t.Fatal("board_index must be a scrubbed JSON subobject")
		}
		if snapshot != string(published) {
			t.Fatal("consumption mutated the immutable publication")
		}
	}
	snapshot = ""
	if got := promptIndex(); len(got) != 0 || calls != 6 {
		t.Fatalf("cold publication retained: calls=%d, index=%s", calls, got)
	}
}
