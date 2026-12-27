package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

const handoffGone = "fedcba9876543210-2.bin"

// handoffFixture serves a hosted Lead whose router history holds card c1
// with a full 64 KiB answer, citations and three attachments: one present,
// one swept, one outside the session.
func handoffFixture(t *testing.T, lan bool) (*pageFixture, *routerHTTPHost, string) {
	t.Helper()
	h := &routerHTTPHost{canSteer: true}
	f := routerStreamFixture(t, h, lan)
	writeFile(t, filepath.Join(f.attachDir(), binRef), "ab")
	answer := strings.Repeat("a", 64<<10-1) + "Z"
	h.mu.Lock()
	h.history = RouterSnapshot{Generation: "g1", Revision: 1, Cards: []RouterCard{{
		ID: "c1", Route: "explore", RouteReason: "rationale-canary", Query: "Where is the index?", Status: "done", Answer: answer,
		Citations: []string{"internal/a.go:1", "internal/b.go:2"},
		Attachments: []wsinbox.RouterAttachment{
			{Name: "a.bin", MIME: "application/octet-stream", Path: filepath.Join(f.attachDir(), binRef)},
			{Name: "gone.bin", MIME: "application/octet-stream", Path: filepath.Join(f.attachDir(), handoffGone)},
			{Name: "passwd", MIME: "text/plain", Path: "/etc/passwd"},
		},
	}}}
	h.mu.Unlock()
	return f, h, answer
}

func handoffHeld(t *testing.T, f *pageFixture, res *httptest.ResponseRecorder) (map[string]any, wsinbox.Record) {
	t.Helper()
	var ack map[string]any
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &ack) != nil {
		t.Fatalf("send %d %s", res.Code, res.Body)
	}
	held := f.held(t)
	if len(held) != 1 || held[0].ID() != ack["id"] {
		t.Fatalf("held %+v for %v", held, ack)
	}
	return ack, held[0]
}

// router_card_id is a JSON string of at most 256 bytes; anything else,
// including null, is refused before any delivery.
func TestRouterHandoffStrictCardID(t *testing.T) {
	f, h, _ := handoffFixture(t, false)
	for _, raw := range []string{`null`, `1`, `{}`, `[]`, `true`, `"` + strings.Repeat("c", 257) + `"`} {
		if res := routerPost(f.d, `{"text":"x","router_card_id":`+raw+`}`); res.Code != http.StatusBadRequest {
			t.Fatalf("router_card_id %.20s = %d %s", raw, res.Code, res.Body)
		}
	}
	if len(f.held(t)) != 0 || h.classified.Load() != 0 {
		t.Fatal("malformed handoff delivered or classified")
	}
	_, rec := handoffHeld(t, f, routerPost(f.d, `{"text":"x","router_card_id":"`+strings.Repeat("c", 256)+`"}`))
	if !reflect.DeepEqual(rec.Entry.Parts, []string{"x", routerHandoffUnavailable}) {
		t.Fatalf("256-byte unknown id parts %q", rec.Entry.Parts)
	}
}

// A trusted local handoff bypasses classification and expands the full
// answer, citations and the card's own session attachments after the
// user's text; a swept attachment is marked, a foreign path omitted.
func TestRouterHandoffExpandsCard(t *testing.T) {
	f, h, answer := handoffFixture(t, false)
	ack, rec := handoffHeld(t, f, routerPost(f.d, `{"text":"Follow up on this","router_card_id":"c1"}`))
	if h.classified.Load() != 0 || ack["steered"] != false || rec.Entry.Steer || len(rec.Entry.Parts) != 2 || rec.Entry.Parts[0] != "Follow up on this" {
		t.Fatalf("handoff ack %v entry %+v classified=%d", ack, rec.Entry.Parts[:1], h.classified.Load())
	}
	ctx := rec.Entry.Parts[1]
	for _, want := range []string{
		"Question: Where is the index?", "Status: done", answer, "- internal/a.go:1", "- internal/b.go:2",
		"- a.bin (application/octet-stream): " + filepath.Join(f.attachDir(), binRef) + "\n",
		"- gone.bin (application/octet-stream): " + filepath.Join(f.attachDir(), handoffGone) + " (no longer available)",
	} {
		if !strings.Contains(ctx, want) {
			t.Fatalf("handoff context lacks %.80q", want)
		}
	}
	if strings.Contains(ctx, "/etc/passwd") {
		t.Fatal("handoff listed a path outside the session attachments")
	}
	// The routing rationale stays on the card, so the text matches a card
	// that never had one.
	h.mu.Lock()
	card := h.history.Cards[0]
	h.mu.Unlock()
	reason := card.RouteReason
	card.RouteReason = ""
	if reason == "" || strings.Contains(rec.Entry.Text(), reason) || !strings.HasSuffix(ctx, formatRouterHandoff(card, f.attachDir())) {
		t.Fatal("routing rationale changed the handoff")
	}
	if !strings.Contains(wsinbox.Entry{Parts: rec.Entry.Parts}.Text(), answer) {
		t.Fatal("delivered text truncated the 64 KiB answer")
	}
}

// The user's own text keeps its full 64 KiB cap; the server context is
// appended after validation. An empty text gets the default follow-up.
func TestRouterHandoffUserTextCap(t *testing.T) {
	f, _, answer := handoffFixture(t, false)
	text := strings.Repeat("u", 64<<10)
	_, rec := handoffHeld(t, f, routerPost(f.d, `{"text":"`+text+`","router_card_id":"c1"}`))
	if len(rec.Entry.Parts) != 2 || rec.Entry.Parts[0] != text || !strings.Contains(rec.Entry.Parts[1], answer) {
		t.Fatalf("64 KiB handoff parts lens %d", len(rec.Entry.Parts))
	}
	if res := routerPost(f.d, `{"text":"`+text+`u","router_card_id":"c1"}`); res.Code != http.StatusBadRequest {
		t.Fatalf("over-cap user text = %d", res.Code)
	}
	f2, _, _ := handoffFixture(t, false)
	_, rec = handoffHeld(t, f2, routerPost(f2.d, `{"text":"","router_card_id":"c1"}`))
	if len(rec.Entry.Parts) != 2 || rec.Entry.Parts[0] != wsinbox.RouterHandoffDefaultText || !strings.Contains(rec.Entry.Parts[1], answer) {
		t.Fatalf("empty handoff parts %q", rec.Entry.Parts[0])
	}
}

// Steer with a handoff is a direct steer carrying the same context.
func TestRouterHandoffSteer(t *testing.T) {
	f, h, answer := handoffFixture(t, false)
	ack, rec := handoffHeld(t, f, routerPost(f.d, `{"text":"now","steer":true,"router_card_id":"c1"}`))
	if h.classified.Load() != 0 || ack["steered"] != true || !rec.Entry.Steer || len(rec.Entry.Parts) != 2 || !strings.Contains(rec.Entry.Parts[1], answer) {
		t.Fatalf("steered handoff ack %v steer=%v", ack, rec.Entry.Steer)
	}
}

// direct_lead alone skips the router but expands nothing.
func TestRouterHandoffDirectLeadWithoutCard(t *testing.T) {
	f, h, _ := handoffFixture(t, false)
	_, rec := handoffHeld(t, f, routerPost(f.d, `{"text":"hi","direct_lead":true}`))
	if h.classified.Load() != 0 || !reflect.DeepEqual(rec.Entry.Parts, []string{"hi"}) {
		t.Fatalf("direct_lead parts %q classified=%d", rec.Entry.Parts, h.classified.Load())
	}
}

// otherLeadHost keeps c1 in another Lead's history only.
type otherLeadHost struct{ *routerHTTPHost }

func (h otherLeadHost) RouterHistory(id string) RouterSnapshot {
	s := h.routerHTTPHost.RouterHistory(id)
	if id != "boardsession" {
		s.Cards = nil
	}
	return s
}

// An unknown card, another Lead's card and a LAN viewer all get the same
// unavailable notice and never the answer.
func TestRouterHandoffUnavailableIdentical(t *testing.T) {
	check := func(t *testing.T, f *pageFixture, answer string, res *httptest.ResponseRecorder) {
		t.Helper()
		_, rec := handoffHeld(t, f, res)
		if !reflect.DeepEqual(rec.Entry.Parts, []string{"Follow up", routerHandoffUnavailable}) || strings.Contains(rec.Entry.Text(), answer[:64]) {
			t.Fatalf("unavailable parts %.200q", rec.Entry.Parts)
		}
	}
	t.Run("unknown", func(t *testing.T) {
		f, _, answer := handoffFixture(t, false)
		check(t, f, answer, routerPost(f.d, `{"text":"Follow up","router_card_id":"nope"}`))
	})
	t.Run("other lead", func(t *testing.T) {
		h := &routerHTTPHost{}
		f := routerStreamFixture(t, otherLeadHost{h}, false)
		h.mu.Lock()
		h.history = RouterSnapshot{Generation: "g1", Revision: 1, Cards: []RouterCard{{ID: "c1", Status: "done", Answer: strings.Repeat("b", 128)}}}
		h.mu.Unlock()
		check(t, f, strings.Repeat("b", 128), routerPost(f.d, `{"text":"Follow up","router_card_id":"c1"}`))
	})
	t.Run("lan", func(t *testing.T) {
		f, _, answer := handoffFixture(t, true)
		_, lan := fsViewers(t, f)
		req := httptest.NewRequest(http.MethodPost, "http://"+lan.host+routerMessagePath, strings.NewReader(`{"text":"Follow up","router_card_id":"c1"}`))
		req.RemoteAddr = lan.peer
		req.Header.Set("Origin", "http://"+lan.host)
		req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: lan.cookie})
		out := httptest.NewRecorder()
		f.d.Handler().ServeHTTP(out, req)
		check(t, f, answer, out)
	})
}

// handoffRoute posts one inbox route as the trusted local viewer.
func handoffRoute(t *testing.T, f *pageFixture, route, body string) map[string]any {
	t.Helper()
	res := composerHTTP(f.d, http.MethodPost, "/s/livesession/"+route, body, routerOrigin, routerPeer, nil)
	var out map[string]any
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &out) != nil {
		t.Fatalf("%s %d %s", route, res.Code, res.Body)
	}
	return out
}

// handoffResend re-sends a cancel's copy as the page does: its text, and
// its router_card_id when present.
func handoffResend(t *testing.T, f *pageFixture, held map[string]any) wsinbox.Record {
	t.Helper()
	body := map[string]any{"text": held["text"]}
	if id, ok := held["router_card_id"]; ok {
		body["router_card_id"] = id
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	_, rec := handoffHeld(t, f, routerPost(f.d, string(raw)))
	return rec
}

// The context is formatted after the send's own sweep: an old card
// attachment that sweep removes is reported unavailable, not listed live.
func TestRouterHandoffSweptDuringSendUnavailable(t *testing.T) {
	f, h, _ := handoffFixture(t, false)
	const old = "fedcba9876543210-3.bin"
	path := filepath.Join(f.attachDir(), old)
	writeFile(t, path, "old")
	aged := time.Now().Add(-attachmentSweepAge - time.Hour)
	if err := os.Chtimes(path, aged, aged); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	card := h.history.Cards[0]
	card.Attachments = append(slices.Clone(card.Attachments), wsinbox.RouterAttachment{Name: "old.bin", MIME: "application/octet-stream", Path: path})
	h.history.Cards = []RouterCard{card}
	h.mu.Unlock()
	_, rec := handoffHeld(t, f, routerPost(f.d, `{"text":"Follow up","router_card_id":"c1"}`))
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("old attachment survived the send's sweep: %v", err)
	}
	ctx := rec.Entry.Parts[len(rec.Entry.Parts)-1]
	if !strings.Contains(ctx, "- old.bin (application/octet-stream): "+path+" (no longer available)") ||
		!strings.Contains(ctx, filepath.Join(f.attachDir(), binRef)+"\n") {
		t.Fatalf("swept attachment listed as available: %.300q", ctx[strings.Index(ctx, "Attachments"):])
	}
}

// A resolved context opens with a strict card line; the rest is the
// formatted card byte for byte.
func TestRouterHandoffCardLine(t *testing.T) {
	f, h, _ := handoffFixture(t, false)
	_, rec := handoffHeld(t, f, routerPost(f.d, `{"text":"x","router_card_id":"c1"}`))
	h.mu.Lock()
	card := h.history.Cards[0]
	h.mu.Unlock()
	want := "[Explore handoff card=YzE]\n" + formatRouterHandoff(card, f.attachDir())
	if len(rec.Entry.Parts) != 2 || rec.Entry.Parts[1] != want {
		t.Fatalf("context head %.120q", rec.Entry.Parts[len(rec.Entry.Parts)-1])
	}
	for _, id := range []string{"c1", "a]b\n[Explore handoff card=YzE]", "ü/+=", strings.Repeat("z", 256)} {
		got, ok := parseRouterHandoffCard(routerHandoffCardLine(id) + "\nrest")
		if !ok || got != id {
			t.Fatalf("round trip %q = %q %v", id, got, ok)
		}
	}
	for _, part := range []string{
		"[Explore handoff card=YzE]", "[Explore handoff card=YzE=]\n", "[Explore handoff card=YzF]\n",
		"[Explore handoff card=YzE] \n", "[Explore handoff card=YzE]\r\n", "[Explore handoff card=Y zE]\n",
		"[Explore handoff card=]\n", " [Explore handoff card=YzE]\n", "[Explore handoff card=/w]\n",
		routerHandoffCardLine(strings.Repeat("z", 257)) + "\n",
	} {
		if id, ok := parseRouterHandoffCard(part); ok {
			t.Fatalf("parsed %q as %q", part, id)
		}
	}
}

// Cancel restores the user's text and card id, never the server context;
// a re-send before eviction repeats the identical handoff, and one after
// eviction gets the unavailable notice, which a cancel also strips.
func TestRouterHandoffCancelResend(t *testing.T) {
	f, h, answer := handoffFixture(t, false)
	_, first := handoffHeld(t, f, routerPost(f.d, `{"text":"Follow up on this","router_card_id":"c1"}`))
	held := handoffRoute(t, f, "cancel", `{"id":"`+first.ID()+`"}`)
	if held["text"] != "Follow up on this" || held["router_card_id"] != "c1" {
		t.Fatalf("cancel text %.80q card %v", held["text"], held["router_card_id"])
	}
	again := handoffResend(t, f, held)
	if !reflect.DeepEqual(again.Entry.Parts, first.Entry.Parts) || h.classified.Load() != 0 {
		t.Fatalf("re-send before eviction parts differ (%d parts) classified=%d", len(again.Entry.Parts), h.classified.Load())
	}
	held = handoffRoute(t, f, "cancel", `{"id":"`+again.ID()+`"}`)
	h.mu.Lock()
	h.history = RouterSnapshot{Generation: "g1", Revision: 2, Cards: []RouterCard{}}
	h.mu.Unlock()
	evicted := handoffResend(t, f, held)
	if !reflect.DeepEqual(evicted.Entry.Parts, []string{"Follow up on this", routerHandoffUnavailable}) || strings.Contains(evicted.Entry.Text(), answer[:64]) {
		t.Fatalf("re-send after eviction parts %.200q", evicted.Entry.Parts)
	}
	held = handoffRoute(t, f, "cancel", `{"id":"`+evicted.ID()+`"}`)
	if _, has := held["router_card_id"]; has || held["text"] != "Follow up on this" {
		t.Fatalf("unavailable cancel %.120v", held)
	}
}

// Interrupt restores each held handoff the same way, the default text of
// a textless one included, and keeps other held messages whole.
func TestRouterHandoffInterruptRestores(t *testing.T) {
	f, h, _ := handoffFixture(t, false)
	const id = "c/2]\n"
	h.mu.Lock()
	h.history.Cards = append(h.history.Cards, RouterCard{ID: id, Status: "done", Answer: "second"})
	h.mu.Unlock()
	handoffHeld(t, f, routerPost(f.d, `{"text":"","router_card_id":"c/2]\n"}`))
	handoffRoute(t, f, "message", `{"text":"plain","direct_lead":true}`)
	out := handoffRoute(t, f, "interrupt", ``)
	items, _ := out["held"].([]any)
	if len(items) != 2 {
		t.Fatalf("interrupt held %v", out)
	}
	first, second := items[0].(map[string]any), items[1].(map[string]any)
	if first["text"] != wsinbox.RouterHandoffDefaultText || first["router_card_id"] != id {
		t.Fatalf("interrupted handoff %.120v", first)
	}
	if _, has := second["router_card_id"]; has || second["text"] != "plain" {
		t.Fatalf("interrupted plain send %.120v", second)
	}
}

// Text the user pastes, even an exact card line or notice, stays in its
// one Part and returns whole; only a two-Part user entry is split.
func TestRouterHandoffOrdinaryTextRetained(t *testing.T) {
	f, _, _ := handoffFixture(t, false)
	for _, text := range []string{
		routerHandoffCardLine("c1") + "\n[Explore handoff] pasted",
		"mine\n\n" + routerHandoffCardLine("c1") + "\nrest",
		routerHandoffUnavailable,
	} {
		raw, err := json.Marshal(map[string]any{"text": text, "direct_lead": true})
		if err != nil {
			t.Fatal(err)
		}
		_, rec := handoffHeld(t, f, routerPost(f.d, string(raw)))
		if len(rec.Entry.Parts) != 1 {
			t.Fatalf("ordinary send stored %d parts", len(rec.Entry.Parts))
		}
		held := handoffRoute(t, f, "cancel", `{"id":"`+rec.ID()+`"}`)
		if _, has := held["router_card_id"]; has || held["text"] != text {
			t.Fatalf("pasted %.60q restored as %.120v", text, held)
		}
	}
	ctx := routerHandoffCardLine("c1") + "\nctx"
	for _, e := range []wsinbox.Entry{
		{User: false, Parts: []string{"a", ctx}},
		{User: true, Parts: []string{"a", "b", ctx}},
		{User: true, Parts: []string{ctx}},
	} {
		if parts, id := splitRouterHandoff(e); id != "" || !reflect.DeepEqual(parts, e.Parts) {
			t.Fatalf("split %q = %q %q", e.Parts, parts, id)
		}
	}
}
