//go:build browser

package wsdashboard

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// TestConversationGalleryInBaseBuild is the T0 downgrade check of the
// conversation gallery (ticket 261204 (2283)): the build before it
// (gallery.js and the cards IIFE at cf9d827e8, frozen unedited in
// testdata/pre_convo) opens a profile the conversation gallery wrote. That
// build closes an unpinned "panel" (unpinCloses) card on mount and lays any
// other unpinned card into the board column, so the controls first show it
// doing both to such records in its own key. Over the gallery's profile it
// sees none of the conversation's cards: it closes nothing, lays nothing
// into the board, keeps the bgal page, and never writes the companion key.
// Reopening the gallery build restores every conversation card, the
// unfolded/unmoved topic from the live board, and the closed topic through
// the board's closed-topic route.
func TestConversationGalleryInBaseBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	frozen := func(name, sum string) string {
		raw, err := os.ReadFile("testdata/pre_convo/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != sum {
			t.Fatalf("base build fixture %s changed: %s", name, got)
		}
		src, err := json.Marshal(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		return string(src)
	}
	baseGallery := frozen("gallery.js", "1346213f38953f387ce64d9f264ecde6dc59b555778f6d8936d33b7b879ffc8c")
	baseCards := frozen("cards.js", "1fe0c7ef6b7d3e72987c98b51587f4b8c87f4eb1cce2a7cfad36d447aee9455a")
	data, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src, err := json.Marshal(string(data))
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "conversation gallery in the base build", "var CARDS = "+string(src)+";\nvar BASE_GALLERY = "+baseGallery+";\nvar BASE_CARDS = "+baseCards+";\n"+cardsDOM+cardsConvoBaseCases)
}

const cardsConvoBaseCases = `
var closedPanels = 0;
// Both builds register the same kinds: a panel mirror (unpinCloses) and the
// conversation's launchable kinds.
function kinds(p) {
  p.W.register("panel", { unpinCloses: true, open: function (c) { c.title({ name: "Panel" }); c.el.card = c.data.name; }, close: function () { closedPanels++; } });
  ["explorer", "terminal", "web"].forEach(function (k) { p.W.register(k, { open: function (c) { c.title({ name: c.data.name }); c.el.card = c.data.name; } }); });
}
// bootBase is the base build's page over store: the same harness page and
// mount options as boot without the conversation gallery, which that build
// does not know.
function bootBase(store, served) {
  var G = GALLERY, C = CARDS;
  GALLERY = BASE_GALLERY; CARDS = BASE_CARDS;
  try { boot(store, served, { setup: kinds }); } finally { GALLERY = G; CARDS = C; }
  check("the fixture is the base build", [typeof page.W.convo, typeof page.G.cvLoad, typeof page.G.load], ["undefined", "undefined", "function"]);
  return page;
}
function ids(list) { return list.map(function (c) { return c.id; }); }
function boardCards() { return page.board.children.filter(function (n) { return n.hasAttribute("data-card"); }).map(label); }
function convo() { return JSON.parse(page.store["cards.convo"]); }
// The board serves the live topic; the closed one is reachable only through
// the closed-topic route.
function served() { return [topic("live", 300), topic("other", 200), more(1), reply()]; }
function closedRoute(from) { return mk("div", {}, [topic("fetch", 0, true)]); }

// Controls: unpinned panel and explorer records in the legacy key itself.
var control = { cards: JSON.stringify({ cards: [{ id: "cp", kind: "panel", pinned: 0, at: 1, data: { name: "CtlPanel" } }, { id: "ce", kind: "explorer", pinned: 0, at: 2, data: { name: "CtlFiles" } }],
  topics: [], cw: 0, gallery: { v: 1, active: null, pages: [], rev: 0 } }) };
bootBase(control, served);
check("control: the base build closes an unpinned panel record on mount", [closedPanels, ids(page.W.list())], [1, ["ce"]]);
check("control: and lays an unpinned explorer into the board column", boardCards(), ["CtlFiles"]);
closedPanels = 0;

// The gallery build's profile: a bgal page and a board card in the legacy
// key; a panel, an explorer/terminal split, a web card, a live topic tab and
// a closed topic tab in the companion key.
var store = { cards: JSON.stringify({ cards: [{ id: "g1", kind: "explorer", pinned: 1, at: 1, data: { name: "Docked" } }, { id: "b1", kind: "explorer", pinned: 0, at: 2, data: { name: "Board" } }],
  topics: [], cw: 0, gallery: { v: 1, active: null, pages: [{ id: "pg", root: { card: "g1" } }], rev: 3 } }),
  "cards.convo": JSON.stringify({ v: 2, activeTabId: "x", rev: 5, tabs: [{ id: "main", main: true },
    { id: "p", root: { card: "pan" } },
    { id: "x", root: { axis: "row", ratio: 0.4, a: { card: "exp" }, b: { card: "term" } } },
    { id: "w", root: { card: "web" } },
    { id: "t", root: { topic: "live" } },
    { id: "f", root: { topic: "fetch" } }],
    cards: [{ id: "pan", kind: "panel", data: { name: "Panel" } }, { id: "exp", kind: "explorer", data: { name: "Files" } },
      { id: "term", kind: "terminal", data: { name: "Shell", tid: "pty-1" } }, { id: "web", kind: "web", data: { name: "Web", url: "https://example.com" } }] }) };
boot(store, served, { convo: true, setup: kinds, closed: closedRoute });
var CONV = ["pan", "exp", "term", "web"];
check("gallery build holds the conversation cards", [ids(page.W.list().filter(function (c) { return c.convo; })), closedPanels], [CONV, 0]);
check("gallery build holds both topics in their tabs", convo().tabs.map(function (t) { return t.id; }), ["main", "p", "x", "w", "t", "f"]);
var legacy = JSON.parse(store.cards);
check("its legacy key carries no conversation card or topic", [ids(legacy.cards).sort(), legacy.topics.map(function (r) { return r.n; })], [["b1", "g1"], []]);
var companion = store["cards.convo"];

// The base build over that profile.
bootBase(store, served);
check("base build: no conversation card is loaded", ids(page.W.list()).sort(), ["b1", "g1"]);
check("base build: zero deletion (no panel closed)", closedPanels, 0);
check("base build: zero board-column spillover", boardCards(), ["Board"]);
check("base build: the bgal page stays", page.G.leaves(JSON.parse(store.cards).gallery.pages[0].root), ["c:g1"]);
check("base build: never writes the companion key", [page.writes.indexOf("cards.convo"), store["cards.convo"] === companion], [-1, true]);
legacy = JSON.parse(store.cards);
check("base build: its save keeps the legacy shape", [Object.keys(legacy).sort(), legacy.gallery.v, ids(legacy.cards).sort()], [["cards", "cw", "gallery", "topics"], 1, ["b1", "g1"]]);

// The gallery build reopened after the base build's save.
boot(store, served, { convo: true, setup: kinds, closed: closedRoute });
check("reopen: every conversation card is back", [ids(page.W.list().filter(function (c) { return c.convo; })), closedPanels], [CONV, 0]);
check("reopen: the split survives", page.G.leaves(convo().tabs[2].root), ["c:exp", "c:term"]);
check("reopen: the unmoved live topic is held from the live board", [page.W.convo.holds(page.board.querySelector('section.topic[data-topic="live"]') || page.cvPages.querySelector('section.topic[data-topic="live"]')), page.board.querySelector('section.topic[data-topic="live"]')], [true, null]);
check("reopen: the closed topic comes back through the closed route", [page.closedCalls.length > 0, !!page.cvPages.querySelector('section.topic[data-topic="fetch"]'), convo().tabs.map(function (t) { return t.id; })], [true, true, ["main", "p", "x", "w", "t", "f"]]);
check("reopen: the bgal page and board card stay", [page.G.leaves(JSON.parse(store.cards).gallery.pages[0].root), boardCards()], [["c:g1"], ["Board"]]);
process.stdout.write(bad.join("\n"));
`
