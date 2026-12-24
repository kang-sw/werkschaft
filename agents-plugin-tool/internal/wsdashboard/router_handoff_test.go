package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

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
		ID: "c1", Route: "explore", Query: "Where is the index?", Status: "done", Answer: answer,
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
