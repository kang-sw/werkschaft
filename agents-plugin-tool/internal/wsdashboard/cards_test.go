package wsdashboard

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// cardScripts are the page scripts that draw vendored Lucide icons.
var cardScripts = []string{"assets/cards.js", "assets/preview.js", "assets/files.js", "assets/terminal.js", "assets/webcard.js", "assets/webcard-native.js", "assets/dashboard.js"}

// TestLucideIconsAreVendoredWithTheirLicense pins the vendored icon set:
// the package's license file ships beside the icons, the sprite holds a
// symbol per icon, every icon a script asks for by name is vendored, and
// every vendored icon is drawn somewhere (only the icons used are here).
func TestLucideIconsAreVendoredWithTheirLicense(t *testing.T) {
	names, body, err := lucideIcons()
	if err != nil || len(names) == 0 {
		t.Fatalf("lucideIcons = %v, %v", names, err)
	}
	license, err := lucideLicense.ReadFile("assets/lucide/LICENSE")
	if err != nil || !strings.Contains(string(license), "ISC License") || !strings.Contains(string(license), "Lucide") {
		t.Fatalf("the vendored icons ship no Lucide ISC license: %v", err)
	}
	sprite, err := lucideSprite()
	if err != nil {
		t.Fatal(err)
	}
	var scripts strings.Builder
	for _, name := range cardScripts {
		raw, err := dashboardTestAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		scripts.Write(raw)
	}
	js := scripts.String()
	bandSrc, err := os.ReadFile("pageview_band.go")
	if err != nil {
		t.Fatal(err)
	}
	tmplSrc, err := os.ReadFile("assets/dashboard.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	allUsed := js + "\n" + string(bandSrc)
	for _, name := range names {
		if !strings.Contains(string(sprite), `<symbol id="l-`+name+`" viewBox="0 0 24 24">`+body[name]+`</symbol>`) || body[name] == "" || strings.Contains(body[name], "<svg") {
			t.Errorf("the sprite lacks a clean symbol for %s", name)
		}
		if !strings.Contains(allUsed, `"`+name+`"`) && !strings.Contains(string(tmplSrc), `#l-`+name) {
			t.Errorf("the vendored icon %s is drawn by no script, template, or band renderer", name)
		}
	}
	vendored := map[string]bool{}
	for _, name := range names {
		vendored[name] = true
	}
	// The extracted command-card renderer owns an injected SVG icon vocabulary;
	// its action aliases are not Lucide names. Direct Lucide calls remain scanned.
	cardModule, err := os.ReadFile("assets/dashboard-composer-ucmd-card.js")
	if err != nil {
		t.Fatal(err)
	}
	iconFields := strings.ReplaceAll(js, string(cardModule), "")
	for _, m := range regexp.MustCompile(`icon: "([a-z0-9-]+)"`).FindAllStringSubmatch(iconFields, -1) {
		if !vendored[m[1]] {
			t.Errorf("a script draws the icon %q, which is not vendored", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`(?:licon\(|luIcon\(|ibtn\("[a-z -]*", |iconBtn\()"([a-z0-9-]+)"`).FindAllStringSubmatch(js, -1) {
		if !vendored[m[1]] {
			t.Errorf("a script draws the icon %q, which is not vendored", m[1])
		}
	}
	f := startPageFixture(t)
	_, page := get(t, f.base+"/s/livesession?frame=1")
	page = frameDependencies(t, page)
	for _, want := range []string{`<symbol id="l-pin" viewBox="0 0 24 24">`, "window.WsCards = {", "window.WsPreview = {"} {
		if !strings.Contains(page, want) {
			t.Errorf("the session page lacks %q", want)
		}
	}
	if _, index := get(t, f.base+"/?frame=1"); strings.Contains(frameDependencies(t, index), "window.WsCards = {") {
		t.Error("the index page, which has no board, carries the card framework")
	}
}

func TestGalleryCloseControls(t *testing.T) {
	gallery, err := dashboardTestAsset("assets/cards-gallery.js")
	if err != nil {
		t.Fatal(err)
	}
	global, err := dashboardTestAsset("assets/cards-gallery-global.js")
	if err != nil {
		t.Fatal(err)
	}
	css, err := dashboardTestAsset("assets/dashboard-gallery.css")
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := dashboardTestAsset("assets/cards-convo-strip.js")
	if err != nil {
		t.Fatal(err)
	}
	drag, err := dashboardTestAsset("assets/cards-drag.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(gallery), "gal-dot-close") || strings.Contains(string(global), "gal-dot-close") || strings.Contains(string(css), "gal-dot-close") {
		t.Error("the pinned gallery strip must not render or style gal-dot-close")
	}
	if !strings.Contains(string(gallery), `gal-dot-wrap`) {
		t.Error("the pinned gallery must retain its dot wrapper for layout")
	}
	if strings.Contains(string(conversation), "conv-dot-close") || strings.Contains(string(css), ".conv-dot-close") {
		t.Error("the conversation strip must not render or style conv-dot-close")
	}
	if strings.Contains(string(drag), "gal-dot-close") || strings.Contains(string(drag), "conv-dot-close") {
		t.Error("drag guards must not retain removed dot close controls")
	}
	for _, want := range []string{
		`ibtn("bc-close", "x", wsT("js.gal.global.remove"))`,
		`removeGlobalPanel(globalById(panel.id) || panel)`,
		`closeBtn.hidden = !globalWritable`,
		`makeCardMenuButton(head`,
	} {
		if !strings.Contains(string(global), want) {
			t.Errorf("global pinned card source lacks %q", want)
		}
	}
	unit, err := dashboardTestAsset("assets/cards-unit.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unit), `ibtn("bc-close", "x", wsT("js.card.close"))`) {
		t.Error("regular cards must retain their js.card.close button")
	}
}

func TestTopicStateCannotStartCardDrag(t *testing.T) {
	drag, err := dashboardTestAsset("assets/cards-drag.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(drag)
	guard := `t.closest("button, a, input, textarea, select, summary, label, [role=\"button\"]")`
	if !strings.Contains(src, guard) {
		t.Fatalf("cards-drag interactive guard does not exclude role=button controls: %q", guard)
	}
	if strings.Index(src, guard) > strings.Index(src, "var head = t.closest") {
		t.Fatal("cards-drag resolves the topic header before excluding interactive controls")
	}
}

// TestBoardCardPlacement pins the card framework's placement (cards.js
// order and settle), executed under node when it is installed: pinned
// cards first in pin order; an unpinned card below every open topic
// updated after it opened and above everything else (older topics, closed
// topics, the board's own controls); and a board update that settles
// around the cards without ever moving one, whatever the topics do.
func TestBoardCardPlacement(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	docked := regexp.MustCompile(`(?m)^  function docked\(u\) \{[^\n]+\}`).FindString(js)
	order := regexp.MustCompile(`(?s)\n  function order\(base, list, at\) \{.*?\n  \}\n`).FindString(js)
	settle := regexp.MustCompile(`(?s)\n  function settle\(el, want, fixed, skip\) \{.*?\n  \}\n`).FindString(js)
	if docked == "" || order == "" || settle == "" {
		t.Fatal("cards.js holds no order / settle")
	}
	board, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	// Frozen viewed staging may reorder plan lists between the weave and the
	// read of the woven board order, so the two are separate statements.
	if !strings.Contains(string(board), "var plan = window.WsCards.weave(want);") || !strings.Contains(string(board), "var woven = plan.board;") || !strings.Contains(string(board), "window.WsCards.settle(el, plan);") {
		t.Error("the board morph does not weave the cards in and settle around them")
	}
	runNode(t, "board card placement", `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
`+docked+order+`function rank(u) { return typeof u.rank === "number" ? u.rank : -1; }
`+settle+`
// A node is a name; a topic "T<time>" is open and updated then, "X..." is
// closed or a control. A card "C..." carries its record.
function at(n) { return n.name.charAt(0) === "T" ? +n.name.slice(1) : null; }
function N(name) { this.name = name; this.parentNode = null; }
function El() { this.kids = []; this.moves = []; }
El.prototype = {
  get firstChild() { return this.kids[0] || null; },
  get childNodes() { return this.kids.slice(); },
  removeChild: function (n) { this.kids.splice(this.kids.indexOf(n), 1); n.parentNode = null; },
  insertBefore: function (n, ref) {
    if (n.parentNode === this) { this.kids.splice(this.kids.indexOf(n), 1); this.moves.push(n.name); }
    this.kids.splice(ref ? this.kids.indexOf(ref) : this.kids.length, 0, n);
    n.parentNode = this;
  }
};
Object.defineProperty(N.prototype, "nextSibling", { get: function () { var k = this.parentNode.kids; return k[k.indexOf(this) + 1] || null; } });
function names(list) { return list.map(function (n) { return n.name; }); }
function card(name, opened, pinned) { return { el: new N(name), at: opened, pinned: pinned || 0 }; }
function nodes(s) { return s.split(" ").filter(Boolean).map(function (x) { return new N(x); }); }
function isCard(n) { return n.name.charAt(0) === "C"; }

var a = card("Ca", 50), b = card("Cb", 20), p1 = card("Cp1", 5, 200), p2 = card("Cp2", 90, 100);
check("pinned first in pin order, then each card below the topics newer than it",
  names(order(nodes("T60 T40 T30 T10 Xclosed Xmore Xreply"), [a, b, p1, p2], at)),
  ["Cp2", "Cp1", "T60", "Ca", "T40", "T30", "Cb", "T10", "Xclosed", "Xmore", "Xreply"]);
check("a card newer than every topic heads the unpinned flow",
  names(order(nodes("T40 T30"), [card("Cn", 99), p1], at)), ["Cp1", "Cn", "T40", "T30"]);
check("a card older than every open topic still stands above the closed ones",
  names(order(nodes("T40 T30 Xclosed Xreply"), [card("Co", 1)], at)), ["T40", "T30", "Co", "Xclosed", "Xreply"]);
check("an empty board holds its cards", names(order(nodes("Xempty"), [a, p1], at)), ["Cp1", "Ca", "Xempty"]);
check("a topic with no time is older than any card", names(order(nodes("T40 T0"), [card("Cz", 1)], at)), ["T40", "Cz", "T0"]);
check("two cards opened at the same place keep newest first",
  names(order(nodes("T60 T10"), [card("C1", 30), card("C2", 40)], at)), ["T60", "C2", "C1", "T10"]);

// One-time placement snapshots use a time plus an independent tie rank,
// never a topic identity. Negative time addresses the ordinary closed tail.
var tied = card("Ctie", 40); tied.rank = 0.5;
check("a snapshot can sit between equal-time topics", names(order(nodes("T60 T40 T40 T10"), [tied], at)), ["T60", "T40", "Ctie", "T40", "T10"]);
var tail = card("Ctail", -1); tail.rank = 0.5;
check("a snapshot can sit between closed topics", names(order(nodes("T40 Xone Xtwo Xreply"), [tail], at)), ["T40", "Xone", "Ctail", "Xtwo", "Xreply"]);

// settle: a board update around the cards.
function boardOf(list) { var el = new El(); list.forEach(function (n) { el.insertBefore(n, null); }); el.moves = []; return el; }
var t60 = new N("T60"), t40 = new N("T40"), t10 = new N("T10"), reply = new N("Xreply");
var el = boardOf([p1.el, a.el, t40, b.el, t10, reply]);
// T10 is updated (a new node T70) and rises above the card Ca; T40 is kept.
var t70 = new N("T70"), reply2 = new N("Xreply");
settle(el, order([t70, t40, reply2], [a, b, p1], at), isCard);
check("an updated topic rises above a card", names(el.kids), ["Cp1", "T70", "Ca", "T40", "Cb", "Xreply"]);
check("and nothing kept was moved", el.moves, []);
check("stale nodes are gone", [t10.parentNode, reply.parentNode], [null, null]);
// A kept topic that must pass a card moves; the card never does.
el = boardOf([a.el, t40, t10]);
settle(el, [t40, a.el, t10], isCard);
check("a kept topic wanted above a card", names(el.kids), ["T40", "Ca", "T10"]);
check("moves past it, the card staying put", el.moves, ["T40"]);
el = boardOf([t40, t10, a.el, b.el, t60]);
settle(el, [a.el, t60, b.el, t40, t10], isCard);
check("topics reorder around two fixed cards", names(el.kids), ["Ca", "T60", "Cb", "T40", "T10"]);
check("with no card moved", el.moves.filter(function (n) { return n.charAt(0) === "C"; }), []);
// A new card (not in the board yet) is inserted at its place.
var fresh = card("Cf", 45);
el = boardOf([t60, t40, t10]);
settle(el, order([t60, t40, t10], [fresh], at), isCard);
check("a new card enters at its place", names(el.kids), ["T60", "Cf", "T40", "T10"]);
// Where the browser has Element.moveBefore, a kept node moves with it (its
// frames stay loaded) and a new node still enters with insertBefore, which
// moveBefore refuses for a node from outside the board; a moveBefore that
// throws falls back to insertBefore.
El.prototype.moveBefore = function (n, ref) {
  if (n.parentNode !== this) throw new Error("moveBefore: not a child");
  if (this.refuse) throw new Error("moveBefore: refused");
  this.kids.splice(this.kids.indexOf(n), 1); this.moved.push(n.name);
  this.kids.splice(ref ? this.kids.indexOf(ref) : this.kids.length, 0, n);
};
var t30 = new N("T30");
el = boardOf([t40, t10, a.el]); el.moved = [];
settle(el, [t10, t30, a.el, t40], isCard);
check("with moveBefore the board settles the same", names(el.kids), ["T10", "T30", "Ca", "T40"]);
check("kept topics move with moveBefore", el.moved, ["T10", "T40"]);
check("and the new one enters with insertBefore", el.moves, []);
el = boardOf([t40, t10]); el.moved = []; el.refuse = true;
settle(el, [t10, t40], isCard);
check("a refused moveBefore falls back to insertBefore", [names(el.kids), el.moved, el.moves], [["T10", "T40"], [], ["T10"]]);
delete El.prototype.moveBefore;
process.stdout.write(bad.join("\n"));
`)
}

func TestSharedCardActionSnapshots(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src, _ := json.Marshal(string(data))
	runNode(t, "shared card action snapshots", "var CARDS = "+string(src)+";\n"+cardsDOM+`
var store = {}, A, B, C;
function served() { A = topic("a", 300); B = topic("b", 200); C = topic("c", 200); return [A, B, C, topic("x", 0, true), topic("y", 0, true), reply()]; }
boot(store, served);
var c = page.W.open("k", {name: "preview"}, undefined, C);
var topicState = A.querySelector(".topic-state"), cardRaise = c.raiseBtn;
check("topic state and generic raise controls remain present", [!!topicState, !!cardRaise], [true, true]);
check("topic fold and generic raise labels remain accessible", [topicState.getAttribute("aria-label"), cardRaise.getAttribute("aria-label")], ["js.card.fold", "js.card.raise"]);
check("new card immediately above a tied origin", names(page.board), ["TOOLBAR", "a", "b", "preview", "c", "x/c", "y/c", "reply"]);
c.bump(B);
check("reused slot moves above its new origin", names(page.board), ["TOOLBAR", "a", "preview", "b", "c", "x/c", "y/c", "reply"]);
c.bump(page.board.querySelector('section[data-topic="y"]'));
check("ordinary closed origin also has adjacency", names(page.board), ["TOOLBAR", "a", "b", "c", "x/c", "preview", "y/c", "reply"]);
boot(store, served);
check("snapshot survives reload", names(page.board), ["TOOLBAR", "a", "b", "c", "x/c", "preview", "y/c", "reply"]);
c = page.W.list()[0]; clickPin(B); c.bump(B);
check("pinned origin sends ordinary preview to ordinary head", names(page.board), ["TOOLBAR", "preview", "a", "c", "x/c", "y/c", "reply"]);
var detached = topic("a", 300); c.bump(detached);
check("detached origin falls back to head", names(page.board)[1], "preview");
var fold = A.querySelector(".topic-state");
page.board.fire("click", {target: fold, preventDefault: function () {}});
check("topic whole fold is independent state", [A.getAttribute("data-size"), fold.getAttribute("aria-expanded")], ["fold", "false"]);
swap([topic("a", 400), B, C, reply()]);
check("topic update retains whole fold", page.board.querySelector('section[data-topic="a"]').getAttribute("data-size"), "fold");
boot(store, served);
check("fold-only topic state restores", A.getAttribute("data-size"), "fold");
c = page.W.list()[0];
var oldA = A;
swap([topic("a", 800), B, C, reply()]);
c.bump(oldA);
check("replaced same-name origin is not borrowed", names(page.board)[1], "preview");
c.bump(mk("div", {"data-topic": "b"}));
check("non-topic origin falls back safely", names(page.board)[1], "preview");
check("no origin identity persists", JSON.stringify(store).indexOf("origin"), -1);
var current = page.board.querySelector('section[data-topic="a"]');
page.W.decorate(); page.W.decorate();
page.board.fire("click", {target: current.querySelector(".topic-state"), preventDefault: function () {}});
check("redecoration adds no duplicate fold handler", current.getAttribute("data-size"), "base");
check("topic fold is stored in f", JSON.parse(store.cards).topics.filter(function (r) { return r.n === "a"; }).map(function (r) { return !!r.f; }), []);
store = {};
function noTime() { return [topic("first", 300), topic("zero", 0), reply()]; }
boot(store, noTime);
c = page.W.open("k", {name: "zero-preview"}, undefined, page.board.querySelector('section[data-topic="zero"]'));
check("a zero-time origin is not a default open", [c.at, names(page.board)], [0, ["TOOLBAR", "first", "zero-preview", "zero", "reply"]]);
boot(store, noTime);
check("zero-time snapshot survives reload", names(page.board), ["TOOLBAR", "first", "zero-preview", "zero", "reply"]);
process.stdout.write(bad.join("\n"));
`)
}

// Both server-rendered toolbar layouts must route actions through the topic
// header. Similar controls inside document content must remain inert.
func TestTopicHeaderActions(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	data, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src, err := json.Marshal(string(data))
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "topic header actions", "var CARDS = "+string(src)+";\n"+cardsDOM+`
[false, true].forEach(function (wrapped) {
  var A, B, store = {}, mode = wrapped ? "wrapped" : "direct";
  boot(store, function () {
    A = topic("a", 300); B = topic("b", 200);
    if (wrapped) [A, B].forEach(function (sec) {
      var bar = sec.querySelector(".tbar"), actions = mk("span.wb-tbar-actions");
      // The server renders these controls before cards.js decorates the topic.
      ["tpin", "d-max", "d-min"].forEach(function (cls) {
        actions.appendChild(mk("button.ibtn." + cls));
      });
      actions.appendChild(bar.querySelector(".tnote-toggle"));
      bar.appendChild(actions);
    });
    return [A, B, reply()];
  });
  function click(button) {
    var root = page.W.gallery().contains(button) ? page.W.gallery() : page.board;
    root.fire("click", {target: button, preventDefault: function () {}});
  }
  function action(sec, cls) { click(sec.querySelector(".tophead ." + cls)); }
  page.W.decorate(); page.W.decorate();
  ["tpin", "topic-state", "d-max", "d-min"].forEach(function (cls) {
    check(mode + " repeated decoration keeps one " + cls, B.querySelectorAll(".tophead ." + cls).length, 1);
  });
  action(B, "topic-state");
  check(mode + " fold changes the whole topic", B.getAttribute("data-size"), "fold");
  action(B, "topic-state");
  check(mode + " unfold restores the topic", B.getAttribute("data-size"), "base");
  var foldIcon = B.querySelector(".topic-state");
  foldIcon.click = function () { click(foldIcon); };
  ["Enter", " "].forEach(function (key, i) {
    page.board.fire("keydown", {target: foldIcon, key: key, preventDefault: function () {}});
    check(mode + " keyboard fold " + key, [B.getAttribute("data-size"), foldIcon.getAttribute("aria-expanded")], i ? ["base", "true"] : ["fold", "false"]);
  });
  action(B, "d-max");
  check(mode + " maximize uses the topic sheet", B.hasAttribute("data-max"), true);
  action(B, "d-min");
  check(mode + " back leaves the topic sheet", B.hasAttribute("data-max"), false);
  action(B, "tpin");
  check(mode + " pin docks the original topic", [pinsOf(), page.W.gallery().contains(B)], [["b"], true]);
  action(B, "tpin");
  check(mode + " unpin returns the original topic", [pinsOf(), page.board.contains(B)], [[], true]);

  // A document can contain toolbar-looking markup; delegation must not treat
  // these body buttons as owner controls.
  var fake = mk("div.tbar"), body = mk("div.doc-body", {}, [fake]);
  A.appendChild(body);
  var order = names(page.board);
  ["tpin", "topic-state", "d-max", "d-min"].forEach(function (cls) {
    var button = mk("button." + cls);
    fake.appendChild(button);
    click(button);
    check(mode + " body " + cls + " cannot mutate its topic",
      [pinsOf(), A.getAttribute("data-size"), A.hasAttribute("data-max"), names(page.board)],
      [[], "base", false, order]);
  });
});
process.stdout.write(bad.join("\n"));
`)
}

func TestBoardTopicRevealUsesFoldOwner(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src, _ := json.Marshal(string(data))
	runNode(t, "topic navigation fold owner", "var CARDS = "+string(src)+";\n"+cardsDOM+`
var store = {}, A, B;
function withDisclosures(name, at) {
  var t = topic(name, at), body = t.appendChild(mk("details.tdoc")), versions = t.appendChild(mk("details.panel-versions"));
  body.open = true; versions.open = false;
  return t;
}
function served() { A = withDisclosures("a", 300); B = withDisclosures("b", 200); return [A, B]; }
function records() { return store.cards ? JSON.parse(store.cards).topics : []; }
function fold(t) { page.board.fire("click", {target: t.querySelector(".topic-state"), preventDefault: function () {}}); }
boot(store, served, {wide: true});
page.W.unfoldTopic(A);
check("an unfolded no-op creates no topic record", records(), []);
fold(A); fold(B);
var oldA = A;
A = withDisclosures("a", 400);
swap([A, B]);
var saved = store.cards, outside = withDisclosures("a", 500);
page.doc.body.appendChild(outside);
[oldA, topic("a", 600), outside, mk("div", {"data-topic": "a"}), null].forEach(page.W.unfoldTopic);
check("detached, replaced, off-board and non-topic nodes cannot borrow the live record", [store.cards, A.getAttribute("data-size")], [saved, "fold"]);
var body = A.querySelector(".tdoc"), versions = A.querySelector(".panel-versions"), focused = body.appendChild(mk("input")), focusMoves = 0;
El.prototype.focus = function () { focusMoves++; this.ownerDocument.activeElement = this; };
page.doc.activeElement = focused;
page.W.unfoldTopic(focused);
check("reveal decorates through the fold owner", [A.getAttribute("data-size"), A.querySelector(".topic-state").getAttribute("aria-expanded")], ["base", "true"]);
check("reveal removes a fold-only record, not another topic's fold", records().map(function (r) { return [r.n, r.f]; }), [["b", true]]);
check("reveal preserves independent disclosures and focus", [body.open, versions.open, B.getAttribute("data-size"), page.doc.activeElement === focused, focusMoves], [true, false, "fold", true, 0]);
saved = store.cards;
page.W.unfoldTopic(A); page.W.decorate();
check("reveal is idempotent and later decoration does not refold", [store.cards, A.getAttribute("data-size")], [saved, "base"]);
boot(store, served, {wide: true});
check("reveal persists across reload without clearing unrelated folds", [A.getAttribute("data-size"), B.getAttribute("data-size")], ["base", "fold"]);
clickPin(A); fold(A);
var pinned = records().filter(function (r) { return r.n === "a"; })[0];
page.W.unfoldTopic(A.querySelector(".tdoc"));
var revealed = records().filter(function (r) { return r.n === "a"; })[0];
check("docked reveal preserves placement and its record", [page.W.isDocked(A), revealed.p, revealed.a, revealed.b, revealed.f], [true, pinned.p, pinned.a, pinned.b, false]);
check("pinned reveal still leaves inner disclosures alone", [A.querySelector(".tdoc").open, A.querySelector(".panel-versions").open], [true, false]);
boot(store, served, {wide: true});
check("docked unfolded state survives reload", [page.W.isDocked(A), A.getAttribute("data-size"), B.getAttribute("data-size")], [true, "base", "fold"]);
process.stdout.write(bad.join("\n"));
`)
}

// boardBoxSrc is dashboard.js's board-box helpers (boardBoxes, boardQ,
// inBoard, boardRead), for a node harness that runs a function reading the
// board's topics wherever they stand: the board region or the pin list.
func boardBoxSrc(t *testing.T, js string) string {
	t.Helper()
	src := regexp.MustCompile(`(?s)\n  function boardBoxes\(\) \{.*?\n  function boardRead\(read\) \{[^\n]*\n`).FindString(js)
	if src == "" {
		t.Fatal("dashboard.js holds no board-box helpers")
	}
	return src
}

// cardsDOM is a minimal DOM for running the whole of cards.js under node:
// elements with attributes, classes, children, and a selector subset
// (descendant and child combinators over tag, .class, [attr], [attr="v"],
// and comma lists), a document with a body, and boot, which loads
// gallery.js and cards.js (as CardsScript ships them) into a fresh page
// over a storage map, as a reload does.
var cardsDOM = galleryPrelude() + cardsDOMBase

// galleryPrelude is gallery.js's source as the harness's GALLERY.
func galleryPrelude() string {
	data, err := dashboardFS.ReadFile("assets/gallery.js")
	if err != nil {
		panic(err)
	}
	src, err := json.Marshal(string(data))
	if err != nil {
		panic(err)
	}
	return "var GALLERY = " + string(src) + ";\n"
}
