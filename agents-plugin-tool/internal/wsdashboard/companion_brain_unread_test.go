package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func unreadRec(name, kind, text string) wslive.RingRecord {
	return wslive.RingRecord{RingEntry: wslive.RingEntry{Kind: kind, Text: text}, Name: name}
}

func unreadPayload(t *testing.T, h *companionBrainUnreadHub) (uint64, CompanionBrainUnreadEvent) {
	t.Helper()
	seq, payload, _ := h.current()
	var ev CompanionBrainUnreadEvent
	if err := json.Unmarshal(payload, &ev); err != nil {
		t.Fatal(err)
	}
	return seq, ev
}

// Only normal, non-empty Brain replies count: tool rows, turn summaries,
// mail, wakes, commands, notices, compactions, empty replies and Puppeteer
// self rows never do; an owner message reads everything before it.
func TestCompanionBrainUnreadCountsNormalRepliesOnly(t *testing.T) {
	var h companionBrainUnreadHub
	if seq, ev := unreadPayload(t, &h); seq != 0 || ev.Unread != 0 {
		t.Fatalf("pre-publish payload = %d %+v, want a zero event", seq, ev)
	}
	ring := []wslive.RingRecord{unreadRec("r00", wslive.RingReply, "history")}
	h.observe("ep", "brain", ring, false)
	if h.count("brain") != 1 {
		t.Fatalf("first RingAppended look inspects the newest record: %d", h.count("brain"))
	}
	h.reset("ep", "brain")
	// A quiet (notify) first look only seeds: its newest record may be old.
	h.observe("ep", "brain", ring, true)
	if h.count("brain") != 0 {
		t.Fatalf("quiet seed counted %d", h.count("brain"))
	}
	ring = append(ring,
		unreadRec("r01", wslive.RingTools, "Read x"),
		unreadRec("r02", wslive.RingTurn, "turn done"),
		unreadRec("r03", wslive.RingMail, "mail"),
		unreadRec("r04", wslive.RingWake, "wake"),
		unreadRec("r05", wslive.RingCommand, "/status"),
		unreadRec("r06", wslive.RingNotice, "notice"),
		unreadRec("r07", wslive.RingCompact, "compacted"),
		unreadRec("r08", wslive.RingReply, "   "),
		wslive.RingRecord{RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Text: "self", Source: "puppeteer"}, Name: "r09"},
		unreadRec("r10", wslive.RingReply, "first answer"),
		unreadRec("r11", wslive.RingReply, "second answer"),
	)
	seq0, _ := unreadPayload(t, &h)
	h.observe("ep", "brain", ring, false)
	seq1, ev := unreadPayload(t, &h)
	if h.count("brain") != 2 || ev.Unread != 2 || ev.ReplyID != "brain" || ev.Epoch != "ep" || seq1 != seq0+1 {
		t.Fatalf("after replies: count=%d ev=%+v seq %d->%d", h.count("brain"), ev, seq0, seq1)
	}
	// Re-observing the same ring is a no-op and publishes nothing.
	h.observe("ep", "brain", ring, true)
	if seq2, _ := unreadPayload(t, &h); seq2 != seq1 || h.count("brain") != 2 {
		t.Fatalf("repeat observe republished: seq %d count %d", seq2, h.count("brain"))
	}
	if h.count("other") != 0 || h.count("") != 0 {
		t.Fatal("another session reads a count")
	}
	// The owner writing to the Brain reads what came before; later replies count again.
	ring = append(ring, unreadRec("r12", wslive.RingUser, "thanks"), unreadRec("r13", wslive.RingReply, "you're welcome"))
	h.observe("ep", "brain", ring, false)
	if h.count("brain") != 1 {
		t.Fatalf("after user + reply count = %d, want 1", h.count("brain"))
	}
}

func TestCompanionBrainUnreadMarkReadAndHandoff(t *testing.T) {
	var h companionBrainUnreadHub
	h.reset("ep", "brain")
	h.observe("ep", "brain", []wslive.RingRecord{unreadRec("a", wslive.RingUser, "hi")}, true)
	h.observe("ep", "brain", []wslive.RingRecord{unreadRec("a", wslive.RingUser, "hi"), unreadRec("b", wslive.RingReply, "yo"), unreadRec("c", wslive.RingReply, "more")}, false)
	seq, _ := unreadPayload(t, &h)
	// A stale replyId (the page saw an earlier Brain) changes nothing.
	if ev := h.markRead("ep", "old-brain"); ev.Unread != 2 || ev.Seq != seq {
		t.Fatalf("stale markRead = %+v", ev)
	}
	if ev := h.markRead("ep", "brain"); ev.Unread != 0 || ev.Seq != seq+1 {
		t.Fatalf("markRead = %+v", ev)
	}
	// Already read: no publish.
	if ev := h.markRead("ep", ""); ev.Seq != seq+1 {
		t.Fatalf("idempotent markRead republished: %+v", ev)
	}
	h.observe("ep", "brain", []wslive.RingRecord{unreadRec("c", wslive.RingReply, "more"), unreadRec("d", wslive.RingReply, "again")}, false)
	if h.count("brain") != 1 {
		t.Fatalf("after read + reply count = %d", h.count("brain"))
	}
	// A handoff rebinds to the new Brain at zero and publishes it.
	h.reset("ep", "brain2")
	if _, ev := unreadPayload(t, &h); ev.ReplyID != "brain2" || ev.Unread != 0 || h.count("brain") != 0 {
		t.Fatalf("handoff payload = %+v", ev)
	}
}

func companionBrainReadRequest(method, origin, body string) *http.Request {
	r := httptest.NewRequest(method, companionBrainReadRoute, strings.NewReader(body))
	r.Host, r.RemoteAddr = "127.0.0.1:19544", "127.0.0.1:40000"
	r.Header.Set("Content-Type", "application/json")
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	return r
}

// The mark-read route is a same-origin POST for the Brain viewer; it touches
// only the in-RAM count, and a stale replyId is answered without a change.
func TestCompanionBrainReadRoute(t *testing.T) {
	d := &Daemon{}
	rid := "brain"
	d.companionBrainReplyID.Store(&rid)
	d.companionBrainUnread.reset(d.companionEpoch(), rid)
	d.companionBrainUnread.observe(d.companionEpoch(), "brain", []wslive.RingRecord{unreadRec("a", wslive.RingUser, "q")}, true)
	d.companionBrainUnread.observe(d.companionEpoch(), "brain", []wslive.RingRecord{unreadRec("a", wslive.RingUser, "q"), unreadRec("b", wslive.RingReply, "ans")}, false)
	if d.CompanionBrainUnread() != 1 {
		t.Fatalf("setup unread = %d", d.CompanionBrainUnread())
	}
	const origin = "http://127.0.0.1:19544"
	serve := func(r *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		d.handleCompanionBrainRead(w, r)
		return w
	}
	if w := serve(companionBrainReadRequest(http.MethodGet, origin, "")); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %d", w.Code)
	}
	for name, r := range map[string]*http.Request{
		"no origin":      companionBrainReadRequest(http.MethodPost, "", `{}`),
		"foreign origin": companionBrainReadRequest(http.MethodPost, "https://evil.example", `{}`),
	} {
		if w := serve(r); w.Code != http.StatusForbidden {
			t.Fatalf("%s = %d", name, w.Code)
		}
	}
	remote := companionBrainReadRequest(http.MethodPost, origin, `{}`)
	remote.RemoteAddr = "192.0.2.10:40000"
	if w := serve(remote); w.Code != http.StatusForbidden {
		t.Fatalf("non-loopback without LAN token = %d", w.Code)
	}
	if w := serve(companionBrainReadRequest(http.MethodPost, origin, `{`)); w.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON = %d", w.Code)
	}
	if d.CompanionBrainUnread() != 1 {
		t.Fatal("a refused request changed the count")
	}
	var ev CompanionBrainUnreadEvent
	w := serve(companionBrainReadRequest(http.MethodPost, origin, `{"replyId":"old-brain"}`))
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &ev) != nil || ev.Unread != 1 || ev.ReplyID != "brain" {
		t.Fatalf("stale replyId = %d %s", w.Code, w.Body)
	}
	w = serve(companionBrainReadRequest(http.MethodPost, origin, `{"replyId":"brain"}`))
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &ev) != nil || ev.Unread != 0 || ev.ReplyID != "brain" || ev.Epoch != d.companionEpoch() {
		t.Fatalf("mark read = %d %s", w.Code, w.Body)
	}
	if got := w.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Fatalf("Cache-Control = %q", got)
	}
	if d.CompanionBrainUnread() != 0 {
		t.Fatal("count not zeroed")
	}
	// An empty body reads the active Brain.
	d.companionBrainUnread.observe(d.companionEpoch(), "brain", []wslive.RingRecord{unreadRec("b", wslive.RingReply, "ans"), unreadRec("c", wslive.RingReply, "more")}, false)
	if w := serve(companionBrainReadRequest(http.MethodPost, origin, "")); w.Code != http.StatusOK || d.CompanionBrainUnread() != 0 {
		t.Fatalf("empty body = %d unread %d", w.Code, d.CompanionBrainUnread())
	}
}

// End to end: Brain replies appended to the hosted ring reach every rail
// stream as companion-brain-unread (tools, mail and Puppeteer rows do not),
// the snapshot exposes the count, and the mark-read POST zeroes it live.
func TestCompanionBrainUnreadRailSSE(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated SSE settling windows")
	}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
	})
	setCompanionConfig(f.d, CompanionConfig{Enabled: true, Director: "off", Pack: "default"})
	rail := openSSE(t, f.base+"/rail/events")
	initial, _ := collect(rail)
	lastUnread := func(events []sseEvent, rid string) (CompanionBrainUnreadEvent, int) {
		t.Helper()
		var last CompanionBrainUnreadEvent
		n := 0
		for _, ev := range events {
			if ev.name != companionBrainUnreadEvent {
				continue
			}
			var st CompanionBrainUnreadEvent
			if err := json.Unmarshal([]byte(ev.data), &st); err != nil {
				t.Fatal(err)
			}
			if st.ReplyID == rid {
				last, n = st, n+1
			}
		}
		return last, n
	}
	if _, n := lastUnread(initial, ""); n != 1 {
		t.Fatalf("rail stream must open with one zero companion-brain-unread event, got %d in %v", n, initial)
	}

	f.d.SetCompanionBrainReplyID("unreadbrain")
	defer f.d.SetCompanionBrainReplyID("")
	f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		return CompanionBrainInfo{ReplyID: "unreadbrain", Ready: true}, nil
	})
	defer f.d.SetCompanionBrain(nil)
	slot, ok := f.d.OpenHostedSlot(SessionDir(f.dir, "unreadbrain"))
	if !ok {
		t.Fatal("OpenHostedSlot failed")
	}
	defer slot.Close()
	dir := wslive.RingDir(SessionDir(f.dir, "unreadbrain"))
	if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingReply, Text: "history"}}); err != nil {
		t.Fatal(err)
	}
	// The first snapshot seeds the cursor, so history never counts.
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 1, Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
	collect(rail)

	appendRing := func(entries ...wslive.RingEntry) {
		t.Helper()
		if err := wslive.AppendRing(dir, entries); err != nil {
			t.Fatal(err)
		}
		slot.RingAppended()
	}
	appendRing(wslive.RingEntry{Kind: wslive.RingUser, Text: "hello"})
	appendRing(wslive.RingEntry{Kind: wslive.RingTools, Text: "Read a.go"}, wslive.RingEntry{Kind: wslive.RingReply, Text: "answer one"})
	appendRing(wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Title: "mail"})
	appendRing(wslive.RingEntry{Kind: wslive.RingReply, Text: "self", Source: "puppeteer"})
	appendRing(wslive.RingEntry{Kind: wslive.RingReply, Text: "answer two"})

	events, _ := collect(rail)
	got, n := lastUnread(events, "unreadbrain")
	if n == 0 || got.Unread != 2 || got.Epoch != f.d.companionEpoch() {
		t.Fatalf("rail unread = %+v (%d events)", got, n)
	}
	if f.d.CompanionBrainUnread() != 2 {
		t.Fatalf("daemon unread = %d", f.d.CompanionBrainUnread())
	}
	info := struct {
		ReplyID string `json:"replyId"`
		Unread  int    `json:"unread"`
	}{}
	client := &http.Client{Transport: localhostTestHTTPTransport()}
	resp, err := client.Get(f.base + companionBrainRoute)
	if err != nil {
		t.Fatal(err)
	}
	err = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if err != nil || info.ReplyID != "unreadbrain" || info.Unread != 2 {
		t.Fatalf("GET %s = %d %+v %v", companionBrainRoute, resp.StatusCode, info, err)
	}

	req, err := http.NewRequest(http.MethodPost, f.base+companionBrainReadRoute, strings.NewReader(`{"replyId":"unreadbrain"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", f.base)
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var read CompanionBrainUnreadEvent
	err = json.NewDecoder(resp.Body).Decode(&read)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || read.Unread != 0 {
		t.Fatalf("mark read = %d %+v %v", resp.StatusCode, read, err)
	}
	events, _ = collect(rail)
	if got, n := lastUnread(events, "unreadbrain"); n != 1 || got.Unread != 0 || got.Seq != read.Seq {
		t.Fatalf("rail after read = %+v (%d events), answer seq %d", got, n, read.Seq)
	}
}
