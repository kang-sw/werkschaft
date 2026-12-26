package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func cardPayload(t *testing.T, ev sseEvent) cardOpenPayload {
	t.Helper()
	var p cardOpenPayload
	if err := json.Unmarshal([]byte(ev.data), &p); err != nil || ev.name != cardOpenEvent {
		t.Fatalf("event %+v is not a card open: %v", ev, err)
	}
	return p
}

// assertCardPaths checks the preview paths a page received, in order.
func assertCardPaths(t *testing.T, sink *cardSink, want ...string) {
	t.Helper()
	var got []string
	for _, ev := range sink.events {
		got = append(got, cardPayload(t, ev).Path)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("page received %q, want %q", got, want)
	}
}

func TestCardOpenAuthority(t *testing.T) {
	lead := AgentRecordSnapshot{ReplyID: "livesession", Lead: true}
	for name, change := range map[string]func(*AgentRecordSnapshot){
		"worker":       func(r *AgentRecordSnapshot) { r.Parent = &AgentRecordParent{Kind: "agent", ReplyID: "boardsession"} },
		"not a lead":   func(r *AgentRecordSnapshot) { r.Lead = false },
		"companion":    func(r *AgentRecordSnapshot) { r.CompanionRole = "brain" },
		"companion wk": func(r *AgentRecordSnapshot) { r.CompanionRole = "work" },
		"closed":       func(r *AgentRecordSnapshot) { r.ClosedAt = "2026-01-02T03:04:05Z" },
		"handed off":   func(r *AgentRecordSnapshot) { r.HandedOffAt = "2026-01-02T03:04:05Z" },
		"mini":         func(r *AgentRecordSnapshot) { r.MiniOwnerReplyID = "boardsession" },
	} {
		t.Run(name, func(t *testing.T) {
			f := startCardOpenFixture(t)
			rec := lead
			change(&rec)
			f.mustOpen(t, CardOpenPreview, "notes.md")
			f.setRecord(rec)
			if res, err := f.open(CardOpenPreview, "sub/a.txt"); !errors.Is(err, errCardOpenNotLead) {
				t.Fatalf("open = %+v, %v, want %v", res, err, errCardOpenNotLead)
			}
			// The request that already waited is refused at its write.
			sink := &cardSink{}
			f.page(t, sink)
			assertCardPaths(t, sink)
			if !strings.Contains(f.log.String(), "failed recheck: "+errCardOpenNotLead.Error()) {
				t.Errorf("log lacks the refusal: %s", f.log.String())
			}
		})
	}
}

func TestCardOpenUnknownCaller(t *testing.T) {
	f := startCardOpenFixture(t)
	f.host.mu.Lock()
	delete(f.host.records, "livesession") // a terminal session: indexed, not hosted
	f.host.records["unindexed"] = AgentRecordSnapshot{ReplyID: "unindexed", Lead: true}
	f.host.mu.Unlock()
	for id, want := range map[string]error{
		"": errCardOpenNotLead, "../x": errCardOpenNotLead, "nosuchsession": errCardOpenNotLead,
		"livesession": errCardOpenNotLead, "unindexed": errCardOpenNoRoot,
	} {
		if res, err := f.d.OpenSessionCard(context.Background(), CardOpenRequest{ReplyID: id, Kind: CardOpenPreview, Path: "notes.md"}); !errors.Is(err, want) {
			t.Errorf("open as %q = %+v, %v, want %v", id, res, err, want)
		}
	}
}

func TestCardOpenArguments(t *testing.T) {
	f := startCardOpenFixture(t)
	for _, tc := range []struct {
		req  CardOpenRequest
		want error
	}{
		{CardOpenRequest{Kind: "url", Path: "notes.md"}, errCardOpenKind},
		{CardOpenRequest{Kind: CardOpenPreview}, errCardOpenNoPath},
		{CardOpenRequest{Kind: CardOpenPreview, Path: "notes.md", Line: -1}, errCardOpenLine},
		{CardOpenRequest{Kind: CardOpenExplorer, Path: "sub", Line: 2}, errCardOpenLine},
	} {
		tc.req.ReplyID = "livesession"
		if res, err := f.d.OpenSessionCard(context.Background(), tc.req); !errors.Is(err, tc.want) {
			t.Errorf("open %+v = %+v, %v, want %v", tc.req, res, err, tc.want)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.d.OpenSessionCard(ctx, CardOpenRequest{ReplyID: "livesession", Kind: CardOpenPreview, Path: "notes.md"}); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled call = %v", err)
	}
	if _, err := (*Daemon)(nil).OpenSessionCard(context.Background(), CardOpenRequest{}); !errors.Is(err, errCardOpenUnavailable) {
		t.Errorf("no daemon = %v", err)
	}
}

func TestCardOpenLeadClosedClearsRequests(t *testing.T) {
	f := startCardOpenFixture(t)
	f.mustOpen(t, CardOpenPreview, "notes.md")
	other, err := f.d.OpenSessionCard(context.Background(), CardOpenRequest{ReplyID: "boardsession", Kind: CardOpenPreview, Path: "notes.md"})
	if err != nil || other.Status != CardOpenQueued {
		t.Fatalf("other session = %+v, %v", other, err)
	}
	f.d.CardOpenLeadClosed("livesession")
	if n := f.queued("livesession"); n != 0 {
		t.Fatalf("%d requests outlived the close", n)
	}
	if n := f.queued("boardsession"); n != 1 {
		t.Fatalf("another session's queue holds %d, want 1", n)
	}
	// A reopened session starts empty even though its record is open again.
	sink := &cardSink{}
	s, _ := f.page(t, sink)
	assertCardPaths(t, sink)
	// A page that is subscribed when the lead closes loses its waiting items.
	f.mustOpen(t, CardOpenPreview, "sub/a.txt")
	f.d.CardOpenLeadClosed("livesession")
	if !s.send(sink) {
		t.Fatal("stream ended")
	}
	assertCardPaths(t, sink)
	if got := strings.Count(f.log.String(), "discarded: "+cardOpenClosed); got != 2 {
		t.Errorf("log records %d closes, want 2: %s", got, f.log.String())
	}
}

// A session that closes after the authority check and before the publish leaves
// nothing in its queue.
func TestCardOpenCloseDuringPublish(t *testing.T) {
	f := startCardOpenFixture(t)
	var d *Daemon
	closed := false
	d = f.quiet(func(host *stubAgentMetaHost) {
		if closed {
			return
		}
		closed = true
		host.mu.Lock()
		host.records["livesession"] = AgentRecordSnapshot{ReplyID: "livesession", Lead: true, ClosedAt: "2026-01-02T03:04:05Z"}
		host.mu.Unlock()
		d.CardOpenLeadClosed("livesession")
	})
	res, err := d.OpenSessionCard(context.Background(), CardOpenRequest{ReplyID: "livesession", Kind: CardOpenPreview, Path: "notes.md"})
	if !errors.Is(err, errCardOpenNotLead) {
		t.Fatalf("open = %+v, %v, want %v", res, err, errCardOpenNotLead)
	}
	if left := drainHub(&d.cardOpens, "livesession"); len(left) != 0 {
		t.Fatalf("%q outlived the close", hubPaths(left))
	}
}

// drainHub attaches a page and takes everything that waits for it.
func drainHub(h *cardOpenHub, replyID string) (got []*cardOpenItem) {
	sub, _ := h.attach(replyID, wsdevassets.Current())
	defer h.detach(sub)
	for {
		item, _ := h.next(sub)
		if item == nil {
			return got
		}
		h.wrote(sub, item)
		got = append(got, item)
	}
}

func hubPaths(items []*cardOpenItem) (paths []string) {
	for _, i := range items {
		paths = append(paths, i.path)
	}
	return paths
}

func publishCard(t *testing.T, h *cardOpenHub, item cardOpenItem) (*cardOpenItem, int, []cardOpenDiscard) {
	t.Helper()
	live, drops, ok := h.publish("lead", "boot", h.closeCount(), &item)
	if !ok {
		t.Fatal("publish refused")
	}
	return &item, live, drops
}

func TestCardOpenQueueKeepsNewest16(t *testing.T) {
	h := &cardOpenHub{}
	var want []string
	for n := range 18 {
		path := fmt.Sprintf("f%d", n)
		_, live, drops := publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: path})
		if live != 0 {
			t.Fatalf("live = %d without a page", live)
		}
		var lost []cardOpenDiscard
		if n >= 16 {
			lost = []cardOpenDiscard{{fmt.Sprintf("boot-%d", n-15), cardOpenOverflow}}
		}
		if !slices.Equal(drops, lost) {
			t.Fatalf("publish %d discarded %v, want %v", n, drops, lost)
		}
		if n >= 2 {
			want = append(want, path)
		}
	}
	if got := hubPaths(drainHub(h, "lead")); !slices.Equal(got, want) {
		t.Fatalf("drained %q, want %q", got, want)
	}
	if len(h.sessions) != 0 {
		t.Errorf("%d idle sessions kept", len(h.sessions))
	}
}

func TestCardOpenQueueExpires(t *testing.T) {
	clock := newFakeGrantClock(time.Unix(1_800_000_000, 0))
	h := &cardOpenHub{now: clock.Now}
	old, _, _ := publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "old"})
	clock.Advance(time.Minute)
	publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "new"})
	clock.Advance(29*time.Minute - 1)
	// Leaving and returning to the queue does not restart an item's age.
	sub, drops := h.attach("lead", wsdevassets.Current())
	if len(drops) != 0 || len(sub.box) != 2 {
		t.Fatalf("before 30 minutes: box %d, discarded %v", len(sub.box), drops)
	}
	h.detach(sub)
	clock.Advance(1)
	sub, drops = h.attach("lead", wsdevassets.Current())
	if want := []cardOpenDiscard{{old.id, cardOpenExpired}}; !slices.Equal(drops, want) {
		t.Fatalf("at 30 minutes discarded %v, want %v", drops, want)
	}
	// An item in a page's mailbox expires too.
	clock.Advance(time.Minute)
	if item, drops := h.next(sub); item != nil || len(drops) != 1 {
		t.Fatalf("a stalled page's item survived: %v, %v", item, drops)
	}
	h.detach(sub)
}

func TestCardOpenQueueDeduplicates(t *testing.T) {
	h := &cardOpenHub{}
	first, _, _ := publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "a", focus: true})
	publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "a", line: 3, focus: true})
	publishCard(t, h, cardOpenItem{kind: CardOpenExplorer, path: "a", focus: true})
	last, _, drops := publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "a"})
	if want := []cardOpenDiscard{{first.id, cardOpenReplaced}}; !slices.Equal(drops, want) {
		t.Fatalf("discarded %v, want %v", drops, want)
	}
	got := drainHub(h, "lead")
	if len(got) != 3 || got[0].line != 3 || got[1].kind != CardOpenExplorer || got[2] != last || got[2].focus {
		t.Fatalf("drained %+v, want the line, the explorer, then the newest", got)
	}
}

// The item a page is being sent stays its own through newer requests.
func TestCardOpenMailboxKeepsItemBeingWritten(t *testing.T) {
	h := &cardOpenHub{}
	sub, _ := h.attach("lead", wsdevassets.Current())
	first, live, _ := publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "a"})
	if live != 1 {
		t.Fatalf("live = %d, want 1", live)
	}
	if item, _ := h.next(sub); item != first {
		t.Fatalf("next = %v", item)
	}
	publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "a"})
	for n := range 20 {
		publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: fmt.Sprintf("f%d", n)})
	}
	if sub.box[0] != first || len(sub.box) != cardOpenQueueMax {
		t.Fatalf("mailbox holds %d, first %+v", len(sub.box), sub.box[0])
	}
	h.wrote(sub, first)
	if len(sub.box) != cardOpenQueueMax-1 {
		t.Fatalf("mailbox holds %d after the write", len(sub.box))
	}
	h.detach(sub)
}

// A failed write leaves its request and the later ones queued, in order and
// with their IDs, for the next page.
func TestCardOpenFailedWriteQueuesAgain(t *testing.T) {
	f := startCardOpenFixture(t)
	var ids []string
	for _, path := range []string{"notes.md", "sub/a.txt", "other/a.txt"} {
		ids = append(ids, f.mustOpen(t, CardOpenPreview, path).RequestID)
	}
	writes := 0
	broken := &cardSink{onEvent: func(sseEvent) error {
		if writes++; writes == 2 {
			// A request published while the write hangs goes behind the others.
			ids = append(ids, f.mustOpen(t, CardOpenPreview, "sub/deep/b.txt").RequestID)
			return errors.New("peer gone")
		}
		return nil
	}}
	s, ok := f.page(t, broken)
	if ok {
		t.Fatal("a failed write kept the stream")
	}
	assertCardPaths(t, broken, "notes.md")
	s.close()
	if n := f.queued("livesession"); n != 3 {
		t.Fatalf("%d requests queued again, want 3", n)
	}
	sink := &cardSink{}
	if _, ok := f.page(t, sink); !ok {
		t.Fatal("stream ended")
	}
	assertCardPaths(t, sink, "sub/a.txt", "other/a.txt", "sub/deep/b.txt")
	for n, ev := range sink.events {
		if got := cardPayload(t, ev).RequestID; got != ids[n+1] {
			t.Errorf("request %d came back as %s, want %s", n, got, ids[n+1])
		}
	}
}

// With two pages, a failed page's items that the other received are not
// queued again, and those nobody received move to the other.
func TestCardOpenDetachHandsOver(t *testing.T) {
	h := &cardOpenHub{}
	a, _ := h.attach("lead", wsdevassets.Current())
	publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "only-a"})
	b, _ := h.attach("lead", wsdevassets.Current())
	both, live, _ := publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "both"})
	if live != 2 {
		t.Fatalf("live = %d, want 2", live)
	}
	if item, _ := h.next(b); item != both {
		t.Fatalf("next = %+v", item)
	}
	h.wrote(b, both)
	publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "newer"})
	h.detach(a)
	// The older request goes ahead of the newer one the page already held.
	if got := hubPaths(b.box); !slices.Equal(got, []string{"only-a", "newer"}) {
		t.Fatalf("the other page holds %q", got)
	}
	h.detach(b)
	if got := hubPaths(drainHub(h, "lead")); !slices.Equal(got, []string{"only-a", "newer"}) {
		t.Fatalf("queued again %q", got)
	}
}

// A page about to reload is no heir: the items wait in the queue instead.
func TestCardOpenDetachSkipsStalePage(t *testing.T) {
	h := &cardOpenHub{}
	stale, _ := h.attach("lead", &wsdevassets.Snapshot{})
	a, _ := h.attach("lead", wsdevassets.Current())
	publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "a"})
	h.detach(a)
	if len(stale.box) != 0 {
		t.Fatalf("the stale page holds %q", hubPaths(stale.box))
	}
	if got := hubPaths(drainHub(h, "lead")); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("queued again %q", got)
	}
}

// A page whose assets are no longer the daemon's is not counted or served; its
// items wait for the reloaded page.
func TestCardOpenStaleSnapshotTakesNothing(t *testing.T) {
	h := &cardOpenHub{}
	stale, _ := h.attach("lead", &wsdevassets.Snapshot{})
	if _, live, _ := publishCard(t, h, cardOpenItem{kind: CardOpenPreview, path: "a"}); live != 0 {
		t.Fatalf("live = %d for a stale page", live)
	}
	if len(stale.box) != 0 {
		t.Fatal("a stale page took the request")
	}
	if late, _ := h.attach("lead", &wsdevassets.Snapshot{}); len(late.box) != 0 {
		t.Fatal("a page that subscribed stale took the queue")
	}
	h.refresh(stale, wsdevassets.Current())
	if got := hubPaths(stale.box); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("a page with the same assets again holds %q", got)
	}
	h.detach(stale)
}

func TestCardOpenStreamEndsWithItsAssets(t *testing.T) {
	f := startCardOpenFixture(t)
	sink := &cardSink{}
	s, _ := f.page(t, sink)
	if !s.assets(sink, wsdevassets.Current(), "other-assets") {
		t.Fatal("stream ended")
	}
	if res := f.mustOpen(t, CardOpenPreview, "notes.md"); res.Status != CardOpenQueued {
		t.Fatalf("a skewed page took the request: %+v", res)
	}
	// The page stays skewed until it reloads, even if its assets come back.
	if !s.assets(sink, wsdevassets.Current(), "page-assets") {
		t.Fatal("stream ended")
	}
	assertCardPaths(t, sink)
	if n := f.queued("livesession"); n != 1 {
		t.Fatalf("%d queued, want 1", n)
	}
}

// Assets that change between the check and the write leave the request queued.
func TestCardOpenAssetsChangeBeforeWrite(t *testing.T) {
	f := startCardOpenFixture(t)
	var d *Daemon
	d = f.quiet(func(*stubAgentMetaHost) {
		d.cardOpens.mu.Lock()
		defer d.cardOpens.mu.Unlock()
		if s := d.cardOpens.sessions["livesession"]; s != nil {
			for _, sub := range s.subs {
				sub.snap = &wsdevassets.Snapshot{}
			}
		}
	})
	if _, err := d.OpenSessionCard(context.Background(), CardOpenRequest{ReplyID: "livesession", Kind: CardOpenPreview, Path: "notes.md"}); err != nil {
		t.Fatal(err)
	}
	sink := &cardSink{}
	s := &cardOpenStream{d: d, replyID: "livesession", pageID: "page-assets"}
	t.Cleanup(s.close)
	if !s.assets(sink, wsdevassets.Current(), "page-assets") {
		t.Fatal("stream ended")
	}
	assertCardPaths(t, sink)
	s.close()
	if got := hubPaths(drainHub(&d.cardOpens, "livesession")); !slices.Equal(got, []string{"notes.md"}) {
		t.Fatalf("queued again %q, want notes.md", got)
	}
}

func TestCardOpenStreamEligibility(t *testing.T) {
	d := &Daemon{bootID: "boot-1"}
	for _, tc := range []struct {
		name, query, reply string
		change             func(*http.Request)
		only               regionFilter
		want               bool
	}{
		{name: "page", query: "cardopen=a1", reply: "lead", want: true},
		{name: "page of this boot", query: "cardopen=a1&cardboot=boot-1", reply: "lead", want: true},
		{name: "page of another boot", query: "cardopen=a1&cardboot=boot-0", reply: "lead"},
		{name: "page of an empty boot", query: "cardopen=a1&cardboot=", reply: "lead"},
		{name: "no opt-in", query: "display=1", reply: "lead"},
		{name: "no session", query: "cardopen=a1"},
		{name: "filtered", query: "cardopen=a1", reply: "lead", only: regionFilter{"board": true}},
		{name: "plain GET", query: "cardopen=a1", reply: "lead", change: func(r *http.Request) { r.Header.Del("Upgrade") }},
		{name: "screenshot cookie", query: "cardopen=a1", reply: "lead", change: func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: daemonScreenshotCookieName, Value: "x"})
		}},
		{name: "screenshot header", query: "cardopen=a1", reply: "lead", change: func(r *http.Request) { r.Header.Set(screenshotRenderHeader, "1") }},
	} {
		r := httptest.NewRequest(http.MethodGet, "/s/lead/events?"+tc.query, nil)
		r.Header.Set("Upgrade", "websocket")
		if tc.change != nil {
			tc.change(r)
		}
		if got := d.newCardOpenStream(r, tc.reply, tc.only) != nil; got != tc.want {
			t.Errorf("%s: eligible = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func cardStreamPath(t *testing.T, extra string) string {
	t.Helper()
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	return "/s/livesession/events?cardopen=" + assets.data.ID + extra
}

func quietStreams(o *DaemonOptions) { o.refreshInterval, o.keepAlive = time.Hour, time.Hour }

func TestCardOpenReachesPages(t *testing.T) {
	f := startCardOpenFixture(t, quietStreams)
	queued := f.mustOpen(t, CardOpenExplorer, "")
	if queued.Status != CardOpenQueued || queued.ActiveSubscribers != 0 || !strings.HasPrefix(queued.RequestID, f.d.bootID[:12]+"-") {
		t.Fatalf("open without a page = %+v", queued)
	}
	path := cardStreamPath(t, "&cardboot="+f.d.bootID)
	one := openWS(t, f.base, path, f.base, true)
	if got, want := waitForWSEvent(t, one.events, cardOpenEvent).data, fmt.Sprintf(`{"request_id":%q,"kind":"explorer","dir":"","focus":true}`, queued.RequestID); got != want {
		t.Fatalf("event = %s, want %s", got, want)
	}
	two := openWS(t, f.base, path, f.base, true)
	wstestutil.Wait(t, "both pages subscribed", func() (bool, string) {
		f.d.cardOpens.mu.Lock()
		defer f.d.cardOpens.mu.Unlock()
		s := f.d.cardOpens.sessions["livesession"]
		return s != nil && len(s.subs) == 2, fmt.Sprintf("%+v", s)
	})
	res, err := f.d.OpenSessionCard(context.Background(), CardOpenRequest{ReplyID: "livesession", Kind: CardOpenPreview, Path: "sub/a.txt", Line: 7})
	if err != nil || res.Status != CardOpenDelivered || res.ActiveSubscribers != 2 {
		t.Fatalf("open with two pages = %+v, %v", res, err)
	}
	want := fmt.Sprintf(`{"request_id":%q,"kind":"preview","path":"sub/a.txt","line":7,"focus":false}`, res.RequestID)
	for n, c := range []wsClient{one, two} {
		if got := waitForWSEvent(t, c.events, cardOpenEvent).data; got != want {
			t.Errorf("page %d received %s, want %s", n, got, want)
		}
	}
	// Once the pages leave, requests wait again.
	one.conn.Close()
	two.conn.Close()
	wstestutil.Wait(t, "both pages left", func() (bool, string) {
		f.d.cardOpens.mu.Lock()
		defer f.d.cardOpens.mu.Unlock()
		return len(f.d.cardOpens.sessions) == 0, fmt.Sprintf("%+v", f.d.cardOpens.sessions)
	})
	if res := f.mustOpen(t, CardOpenPreview, "notes.md"); res.Status != CardOpenQueued {
		t.Fatalf("open after the pages left = %+v", res)
	}
}

// Streams that cannot show a card leave the queue for one that can.
func TestCardOpenIneligibleStreamsKeepTheQueue(t *testing.T) {
	for _, name := range []string{"stale assets", "no opt-in", "other boot", "regions", "event source", "screenshot"} {
		t.Run(name, func(t *testing.T) {
			// A live root lets the test publish a generation with the same
			// assets: the stream's second assets event proves that it has
			// passed its card setup.
			devSource(t)
			f := startCardOpenFixture(t, quietStreams)
			f.mustOpen(t, CardOpenPreview, "notes.md")
			path := cardStreamPath(t, "")
			var events <-chan sseEvent
			switch name {
			case "stale assets":
				events = openWS(t, f.base, "/s/livesession/events?cardopen=stale", f.base, true).events
			case "no opt-in":
				events = openWS(t, f.base, "/s/livesession/events", f.base, true).events
			case "other boot":
				events = openWS(t, f.base, path+"&cardboot=other", f.base, true).events
			case "regions":
				events = openWS(t, f.base, path+"&regions=board", f.base, true).events
			case "event source":
				events = openSSE(t, f.base+path)
			case "screenshot":
				// The render cookie arrives with the local page's own.
				base := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					r.Host = strings.TrimPrefix(f.base, "http://")
					r.AddCookie(localhostTestCookie(t, f.d))
					r.AddCookie(&http.Cookie{Name: daemonScreenshotCookieName, Value: "render"})
					f.d.Handler().ServeHTTP(w, r)
				}))
				t.Cleanup(base.Close)
				events = openWS(t, base.URL, path, f.base, true).events
			}
			waitForWSEvent(t, events, "assets")
			wsdevassets.Swap(wsdevassets.Current().Root)
			waitForWSEvent(t, events, "assets")
			if n := f.queued("livesession"); n != 1 {
				t.Fatalf("%d requests queued, want 1", n)
			}
			if res := f.mustOpen(t, CardOpenPreview, "sub/a.txt"); res.Status != CardOpenQueued {
				t.Fatalf("open = %+v, want queued", res)
			}
			page := openWS(t, f.base, path, f.base, true)
			for _, want := range []string{"notes.md", "sub/a.txt"} {
				if got := cardPayload(t, waitForWSEvent(t, page.events, cardOpenEvent)).Path; got != want {
					t.Fatalf("the next page received %q, want %q", got, want)
				}
			}
		})
	}
}

// A page keeps its subscription over a generation with its own assets and
// loses it to one with others; the request then waits for the reloaded page.
func TestCardOpenFollowsLiveAssets(t *testing.T) {
	dash, _ := devSource(t)
	f := startCardOpenFixture(t, quietStreams)
	page := openWS(t, f.base, cardStreamPath(t, ""), f.base, true)
	waitForWSEvent(t, page.events, "assets")
	wsdevassets.Swap(wsdevassets.Current().Root)
	waitForWSEvent(t, page.events, "assets")
	first := f.mustOpen(t, CardOpenPreview, "notes.md")
	if got := cardPayload(t, waitForWSEvent(t, page.events, cardOpenEvent)); got.RequestID != first.RequestID {
		t.Fatalf("received %+v, want %s", got, first.RequestID)
	}
	editFile(t, dash("dashboard.css"), "{", "{/*card*/")
	second := f.mustOpen(t, CardOpenPreview, "sub/a.txt")
	if second.Status != CardOpenQueued {
		t.Fatalf("a page with old assets took the request: %+v", second)
	}
	waitForWSEvent(t, page.events, "assets")
	next := openWS(t, f.base, cardStreamPath(t, ""), f.base, true)
	if got := cardPayload(t, waitForWSEvent(t, next.events, cardOpenEvent)); got.RequestID != second.RequestID || got.Path != "sub/a.txt" {
		t.Fatalf("the reloaded page received %+v, want %+v", got, second)
	}
}

func TestCardOpenLogHasNoPaths(t *testing.T) {
	f := startCardOpenFixture(t)
	f.mustOpen(t, CardOpenPreview, "sub/a.txt")
	f.d.CardOpenLeadClosed("livesession")
	lines := 0
	for _, line := range strings.Split(f.log.String(), "\n") {
		if !strings.Contains(line, "card open") {
			continue
		}
		lines++
		if strings.Contains(line, f.root) || strings.Contains(line, "a.txt") {
			t.Errorf("log names the path: %s", line)
		}
	}
	if lines != 1 {
		t.Errorf("log has %d card open lines, want 1", lines)
	}
}
