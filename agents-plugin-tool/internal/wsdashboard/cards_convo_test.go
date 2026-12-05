package wsdashboard

import (
	"encoding/json"
	"testing"
)

// Exercise the shipped IIFE, including its shared renderer, with the cards DOM.
func TestCardsConversationRuntime(t *testing.T) {
	raw, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src, err := json.Marshal(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "conversation runtime", "var CARDS = "+string(src)+";\n"+cardsDOM+cardsConvoCases)
}

// Cross-zone drops between the board gallery and the conversation strip and
// pages, conversation reveal, and the one-column strip's mirror of the rail.
func TestCardsConversationCrossZone(t *testing.T) {
	raw, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src, err := json.Marshal(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "conversation cross-zone", "var CARDS = "+string(src)+";\n"+cardsDOM+cardsConvoDropCases)
}

const cardsConvoDropCases = `
CARDS = CARDS.replace(/\}\)\(\);\s*$/, 'window.cvX = {' +
  ' at: function (u, x, y, tab) { return cvDropAt(x, y, { unit: u, tab: tab || null }); },' +
  ' over: function (u, x, y, tab, globalOk) { dg = { unit: u, el: u.el, tab: tab || null, globalOk: !!globalOk }; over(x, y); var to = dg.to; dg = null; return { to: to, lit: lit }; },' +
  ' drop: function (u, x, y, tab, head) { dg = { unit: u, el: u.el, head: head || u.el, tab: tab || null, id: 1, on: true, timer: 0 }; over(x, y); dragEnd({ type: "pointerup", pointerId: 1 }); },' +
  ' applyGlobal: function (snap) { applyGlobalSnapshot(snap, false); },' +
  ' demote: function (panel) { return demoteGlobalToSession(panel); },' +
  ' dock: function (u, tab, target, zone, idx) { return cvDock(u, tab, target, zone, idx); }' +
  ' };\n})();');
function pick(o, keys) { if (!o) return o; var r = {}; keys.forEach(function (k) { if (k in o) r[k] = o[k]; }); return r; }
function box(el, l, t, r, b) {
  el.getClientRects = function () { return [{}]; };
  el.getBoundingClientRect = function () { return { left: l, top: t, right: r, bottom: b, width: r - l, height: b - t }; };
}
function card(id) { return page.W.list().filter(function (c) { return c.id === id; })[0]; }
function cvRec() { return JSON.parse(page.store["cards.convo"]); }
function tabIds() { return cvRec().tabs.map(function (t) { return t.id; }); }
function leavesOf(id) { var t = cvRec().tabs.filter(function (t) { return t.id === id; })[0]; return t ? page.G.leaves(t.root) : null; }
function cardWrites() { return page.writes.filter(function (k) { return k === "cards" || k === "cards.convo"; }); }
function key(b, name) { page.cvStrip.fire("keydown", { target: b, key: name, preventDefault: function () {} }); }
function mirrors() { return page.cvRight.querySelectorAll("[data-cv-right]"); }
function activeMirror() { return mirrors().filter(function (b) { return b.classList.contains("active"); }).map(function (b) { return b.getAttribute("data-pos"); }); }
// The strip: Page 0's group at 0..40, user dot wraps 40px apart from 50,
// the right group at 300..380; the pages below, the shown tab split in two.
function layout() {
  box(page.cvStrip, 0, 0, 400, 30);
  box(page.cvMain.parentNode, 0, 0, 40, 30);
  box(page.cvDots.parentNode, 40, 0, 300, 30);
  page.cvDots.children.forEach(function (w, i) { box(w, 50 + i * 40, 0, 80 + i * 40, 30); });
  box(page.cvRight, 300, 0, 380, 30);
  mirrors().forEach(function (b, i) { box(b, 300 + i * 15, 0, 312 + i * 15, 30); });
  box(page.cvPages, 0, 30, 400, 400);
  page.cvPages.children.forEach(function (pg) {
    var panes = pg.querySelectorAll(".gal-pane[data-ref]"), w = 400 / (panes.length || 1);
    panes.forEach(function (p, i) { box(p, i * w, 30, (i + 1) * w, 400); });
  });
}
(async function () {
  var store = {
    cards: JSON.stringify({ cards: ["bg", "bg2", "bg3", "bg4"].map(function (id) { return { id: id, kind: "k", data: { name: id } }; }), topics: [], cw: 0, gallery: { v: 1, active: null, pages: [], rev: 0 } }),
    "cards.convo": JSON.stringify({ v: 2, activeTabId: "a", rev: 1, tabs: [{ id: "main", main: true }, { id: "a", root: { axis: "row", ratio: 0.5, a: { card: "l" }, b: { card: "r" } } }, { id: "b", root: { card: "s" } }],
      cards: [{ id: "l", kind: "k", data: { name: "L" } }, { id: "r", kind: "k", data: { name: "R" } }, { id: "s", kind: "k", data: { name: "S" } }] })
  };
  var shows = [], reveals = [];
  boot(store, function () { return [reply()]; }, { convo: true, setup: function (p) { p.toasts = []; p.win.WsToast = { show: function (m) { p.toasts.push(m); } }; } });
  page.mountOptions.convo.show = function (t) { shows.push(t); if (page.dbody.hasAttribute("data-cv-unified")) page.dbody.setAttribute("data-tab", t); };
  page.mountOptions.reveal = function (w) { reveals.push(w); };
  ["bg", "bg2", "bg3", "bg4"].forEach(function (id) { card(id).pin(true); });
  check("four board gallery pages", JSON.parse(store.cards).gallery.pages.length, 4);
  layout();
  var bg = card("bg"), l = card("l"), r = card("r"), s = card("s");

  // Strip reads: Page 0 refused, insert index and line, a dot's middle docks.
  var K = ["refuse", "convo", "idx", "line", "tab", "target", "zone"];
  check("Page 0 group refuses", pick(page.win.cvX.at(bg, 20, 10), K), { refuse: true });
  check("before the first dot", pick(page.win.cvX.at(bg, 45, 10), K), { convo: true, idx: 0, line: 48 });
  check("between the dots", pick(page.win.cvX.at(bg, 85, 10), K), { convo: true, idx: 1, line: 88 });
  check("after the last dot", pick(page.win.cvX.at(bg, 150, 10), K), { convo: true, idx: 2, line: 122 });
  var dock = page.win.cvX.at(bg, 65, 10);
  check("dot middle docks below its last pane", [pick(dock, K), dock.light === page.cvDots.children[0].firstChild], [{ convo: true, tab: "a", target: "c:r", zone: "bottom" }, true]);
  check("right group left to the rail", String(page.win.cvX.at(bg, 320, 10)), "undefined");
  check("own lone tab dot is no drop", page.win.cvX.at(s, 105, 10), null);
  check("own lone tab neighbors are no drop", [page.win.cvX.at(s, 85, 10), page.win.cvX.at(s, 150, 10)], [null, null]);
  check("own split tab leaves for a new tab", pick(page.win.cvX.at(l, 150, 10), K), { convo: true, idx: 2, line: 122 });

  // Pane zones of the user page shown: edges split; the center only for a
  // unit already in the conversation; never its own pane.
  var Z = ["convo", "tab", "target", "zone"];
  var pz = page.win.cvX.at(bg, 380, 215);
  check("board card on a pane edge splits", [pick(pz, Z), pz.host === page.cvPages], [{ convo: true, tab: "a", target: "c:r", zone: "right" }, true]);
  check("board card never swaps", pick(page.win.cvX.at(bg, 300, 215), Z).zone, "left");
  check("conv card swaps in the center", pick(page.win.cvX.at(s, 300, 215), Z), { convo: true, tab: "a", target: "c:r", zone: "center" });
  check("own pane is no drop", page.win.cvX.at(l, 100, 215), null);
  page.W.convo.activate("main");
  box(page.cvShell, 0, 30, 400, 400);
  check("Page 0 shell refuses", page.win.cvX.at(bg, 100, 215), { refuse: true });
  page.W.convo.activate("a");

  // Over draws the insert line; a drop hides it.
  page.win.cvX.over(bg, 85, 10);
  var line = page.cvStrip.querySelector(".conv-tab-drop-line");
  check("insert line drawn", [!!line, line && line.style.display, line && line.style.left], [true, "block", "88px"]);
  page.win.cvX.over(bg, 380, 215);
  check("pane zone hides the line and marks the pane", [line.style.display, page.cvPages.querySelector('.gal-pane[data-ref="c:r"]').getAttribute("data-dz")], ["", "right"]);

  // Drops: bgal card to a new tab between the dots, destination first.
  page.writes = [];
  page.win.cvX.drop(bg, 85, 10);
  check("bgal to strip saves conv then board", cardWrites().slice(0, 2), ["cards.convo", "cards"]);
  var bgTab = page.W.convo.active();
  check("new tab inserted and shown", [tabIds().indexOf(bgTab), leavesOf(bgTab), bg.convo, bg.pinned], [2, ["c:bg"], true, 0]);
  check("both keys agree", [JSON.parse(store.cards).cards.some(function (c) { return c.id === "bg"; }), cvRec().cards.some(function (c) { return c.id === "bg"; })], [false, true]);
  check("drop hides the line", line.style.display, "");
  layout();
  // A dot's middle docks below that tab's last pane.
  page.win.cvX.drop(card("bg2"), 145, 10);
  check("dot dock splits below", [leavesOf("b"), cvRec().tabs.filter(function (t) { return t.id === "b"; })[0].root.axis], [["c:s", "c:bg2"], "col"]);
  // A pane edge splits that pane.
  page.W.convo.activate("a"); layout();
  page.win.cvX.drop(card("bg3"), 380, 215);
  check("pane edge drop splits", leavesOf("a"), ["c:l", "c:r", "c:bg3"]);
  // Page 0 refuses with the toast and nothing moves.
  var before = store["cards.convo"], toasts = page.toasts.length;
  page.win.cvX.drop(card("bg4"), 20, 10);
  check("refused drop toasts and keeps both keys", [page.toasts.slice(toasts), store["cards.convo"] === before, card("bg4").pinned > 0], [["js.convo.main.fixed"], true, true]);

  // A dragged dot moves its tab; at its own place it is no drop.
  layout();
  var aDot = page.cvDots.children[0].firstChild;
  check("dot at its own place", [page.win.cvX.at(l, 45, 10, "a"), page.win.cvX.at(l, 85, 10, "a")], [null, null]);
  check("dot middle is no dock for a dot", pick(page.win.cvX.at(l, 105, 10, "a"), K), { convo: "move", idx: 1, line: 128 });
  page.writes = [];
  page.win.cvX.drop(l, 200, 10, "a", aDot);
  check("dot drag moves the tab last", [tabIds(), aDot.parentNode.classList.contains("is-dragging"), cardWrites()], [["main", bgTab, "b", "a"], false, ["cards.convo"]]);

  // One column: the right group mirrors the rail's pages and system pages in stripOrder.
  page.dbody.setAttribute("data-cv-unified", ""); page.dbody.setAttribute("data-tab", "convo");
  page.W.convo.mirror(); layout();
  var want = page.G.stripOrder({ gal: JSON.parse(store.cards).gallery }).filter(function (x) { return x.zone === "board"; }).map(function (x) { return String(x.pos); });
  check("mirror order is stripOrder", mirrors().map(function (b) { return b.getAttribute("data-pos"); }), want);
  check("mirror kinds", mirrors().map(function (b) { return b.getAttribute("data-cv-right"); }), ["board", "page", "sys", "sys", "sys"]);
  check("no mirror dot selected on the conversation side", activeMirror(), []);

  // A conv card dropped on a mirror page dot appends to that page, board key first.
  var pageDot = mirrors()[1];
  page.writes = [];
  page.win.cvX.drop(s, 316, 10);
  check("conv to mirror page saves board then conv", cardWrites().slice(0, 2), ["cards", "cards.convo"]);
  check("conv to mirror page lands on that page", [s.convo, s.pinned > 0, page.G.leaves(JSON.parse(store.cards).gallery.pages[0].root).indexOf("c:s") >= 0, cvRec().cards.some(function (c) { return c.id === "s"; })], [false, true, true, false]);
  check("mirror never takes drop marks", pageDot.classList.contains("drop"), false);

  // Clicking a mirror sys dot shows it on the board side.
  var sys = mirrors().filter(function (b) { return b.getAttribute("data-cv-right") === "sys"; })[1];
  shows = [];
  page.cvRight.fire("click", { target: sys });
  check("sys dot shows the board side", [shows, page.dbody.getAttribute("data-tab"), activeMirror(), sys.getAttribute("aria-selected")], [["board"], "board", [sys.getAttribute("data-pos")], "true"]);
  check("conversation dots read unselected", [page.cvMain.classList.contains("active"), page.cvDots.querySelectorAll(".gal-dot.active").length], [false, 0]);
  // Keys step over the whole order.
  key(sys, "ArrowLeft");
  check("ArrowLeft steps to the previous sys page", activeMirror(), [mirrors()[2].getAttribute("data-pos")]);
  key(mirrors()[2], "ArrowLeft"); key(mirrors()[1], "ArrowLeft");
  check("ArrowLeft reaches Main Board", activeMirror(), ["-1"]);
  key(mirrors()[0], "ArrowLeft");
  check("ArrowLeft crosses to Conversation launcher", [page.W.convo.active(), page.dbody.getAttribute("data-tab"), activeMirror()], ["+", "convo", []]);
  key(cvDot("a"), "End");
  check("End reaches the last sys page", [activeMirror(), page.doc.activeElement === mirrors()[4]], [[mirrors()[4].getAttribute("data-pos")], true]);
  key(mirrors()[4], "Home");
  check("Home reaches Page 0", [page.W.convo.active(), page.dbody.getAttribute("data-tab")], ["main", "convo"]);
  // The wheel steps the same order.
  page.W.convo.activate("a");
  now += 10000;
  page.cvStrip.fire("wheel", { deltaY: 100, deltaMode: 0, preventDefault: function () {} });
  check("wheel past last user tab reaches launcher", [page.W.convo.active(), activeMirror()], ["+", []]);
  now += 10000;
  page.cvStrip.fire("wheel", { deltaY: 100, deltaMode: 0, preventDefault: function () {} });
  check("wheel past launcher shows Main Board", [page.dbody.getAttribute("data-tab"), activeMirror()], ["board", ["-1"]]);
  now += 10000;
  page.cvStrip.fire("wheel", { deltaY: -100, deltaMode: 0, preventDefault: function () {} });
  check("wheel back reaches launcher", [page.dbody.getAttribute("data-tab"), page.W.convo.active()], ["convo", "+"]);

  // Two columns: the right group holds the board dot alone; steps stay in the conversation.
  page.dbody.removeAttribute("data-cv-unified");
  page.W.convo.mirror();
  check("two columns drop the mirror", mirrors().length, 1);
  key(cvDot("a"), "ArrowRight");
  check("two-column ArrowRight reaches launcher", page.W.convo.active(), "+");
  key(cvDot("a"), "Home");
  check("two-column Home", page.W.convo.active(), "main");

  // Reveal: a conv card shown activates its tab and the conversation side.
  page.dbody.setAttribute("data-cv-unified", ""); page.dbody.setAttribute("data-tab", "board");
  shows = []; reveals = [];
  r.show();
  check("card reveal activates its conv tab", [page.W.convo.active(), reveals, shows.indexOf("convo") >= 0, page.dbody.getAttribute("data-tab")], ["a", ["convo"], true, "convo"]);
  card("bg4").show();
  check("board card reveal keeps the board reveal", reveals, ["convo", undefined]);

  // Narrow-screen mirrored Global Pinned Panel dot: eligible drop targets {gal:"global"} and lights the mirror dot; ineligible is ignored.
  page.win.cvX.applyGlobal({ rev: 1, writable: true, panels: [{ id: "gp1", kind: "scratchpad", title: "Pad", data: { text: "hi" } }], presets: [] });
  page.W.convo.mirror(); layout();
  var gMirrors = mirrors().filter(function (b) { return b.getAttribute("data-cv-right") === "global"; });
  check("mirror includes global panel dot", gMirrors.length, 1);
  var gx = gMirrors[0].getBoundingClientRect().left + 4;
  var okHit = page.win.cvX.over(r, gx, 10, null, true);
  check("eligible drop on narrow global mirror targets global and lights mirror", [okHit.to, okHit.lit === gMirrors[0]], [{ gal: "global" }, true]);
  var noHit = page.win.cvX.over(r, gx, 10, null, false);
  check("ineligible drop on narrow global mirror ignored", [noHit.to, noHit.lit], [null, null]);

  // Unified mode on data-tab="board": docking onto #conv-strip switches to "convo" and lights the new tab dot.
  page.dbody.setAttribute("data-tab", "board"); page.W.convo.mirror(); layout();
  shows = [];
  var bg4 = card("bg4");
  page.win.cvX.drop(bg4, 45, 10);
  var bg4Tab = page.W.convo.active();
  check("strip drop from unified board reveals convo", [shows, page.dbody.getAttribute("data-tab"), cvDot(bg4Tab).classList.contains("active"), activeMirror()], [["convo"], "convo", true, []]);

  // F3: demoteGlobalToSession when the matching card is already docked in #conv-strip
  // must keep it in #conv-strip (never pin into #bgal, and never undock to #bcol on error).
  var fetchOk = false, origFetch = globalThis.fetch;
  globalThis.fetch = page.win.fetch = function () {
    return Promise.resolve({
      ok: fetchOk,
      status: fetchOk ? 200 : 500,
      json: function () { return Promise.resolve(fetchOk ? { ok: true, rev: 2, writable: true, panels: [], presets: [] } : { ok: false, error: "boom" }); }
    });
  };
  page.win.WsWeb = { open: function () { return bg4; } };
  page.W.convo.activate("main");
  var demoteErr = await page.win.cvX.demote({ id: "gp-web", kind: "web", title: "Docs", data: { url: "https://example.org" } });
  check("demote error keeps convo-docked card in #conv-strip", [demoteErr, bg4.convo, bg4.pinned, page.W.convo.holds(bg4.el)], [false, true, 0, true]);
  fetchOk = true;
  var demoteOk = await page.win.cvX.demote({ id: "gp-web", kind: "web", title: "Docs", data: { url: "https://example.org" } });
  globalThis.fetch = origFetch;
  check("demote success keeps convo-docked card in #conv-strip and reveals its tab", [demoteOk, bg4.convo, bg4.pinned, page.W.convo.holds(bg4.el), page.W.convo.active()], [true, true, 0, true, bg4Tab]);

  // M3: cvDock fires u.k.pinned(u) only on unpinned->docked transition, not on already-docked moves.
  var pinCalls = [];
  page.W.register("trackpin", {
    open: function (c) { c.title({ icon: "file", name: c.id }); },
    pinned: function (c) { pinCalls.push([c.id, c.convo, c.pinned]); }
  });
  var tpFlow = page.W.open("trackpin", {});
  page.win.cvX.dock(tpFlow);
  check("cvDock notifies pinned on flow->convo transition", pinCalls.length, 1);
  // Moving an already-convo card into another convo tab must not re-fire pinned.
  page.win.cvX.dock(tpFlow, "a", "c:l", "bottom");
  check("cvDock skips pinned on in-strip split", pinCalls.length, 1);
  // Moving a #bgal-pinned card to #conv-strip must not re-fire pinned.
  var tpGal = page.W.open("trackpin", {});
  tpGal.pin(true);
  check("bgal pin fires pinned once", pinCalls.length, 2);
  page.win.cvX.dock(tpGal);
  check("cvDock skips pinned on bgal->convo cross-zone move", pinCalls.length, 2);

  if (bad.length) { console.error(bad.join("\n")); process.exitCode = 1; }
})().catch(function (e) { console.error(e.stack); process.exitCode = 1; });
function cvDot(id) { return page.cvDots.querySelector('[data-tab-id="' + id + '"]'); }
`

const cardsConvoCases = `
CARDS = CARDS.replace(/\}\)\(\);\s*$/, 'window.cvTest = { close: cvClose, gate: gateWheelInput, removePersisted: removePersistedSessionCard, dragOver: function (u, x, y) { dg = { unit: u, el: u.el }; over(x, y); var to = dg.to; dg = null; return to; } };\n})();');
function convRecord(tabs, records, active) {
  return JSON.stringify({v:2, activeTabId: active || "main", tabs:[{id:"main",main:true}].concat(tabs), cards: records || [], rev:7});
}
function legacy(records, topics) {
  return JSON.stringify({cards:records || [], topics:topics || [], cw:0, gallery:{v:1,active:null,pages:[],rev:0}});
}
function empty() { return [reply()]; }
function cvRec() { return JSON.parse(page.store[page.mountOptions.convo.key]); }
function moveConvo(c, tab, target, zone) { page.W.move(c.el || c, {convo:true, tab:tab, target:target, zone:zone}); }
function cvDot(id) { return page.cvDots.querySelector('[data-tab-id="' + id + '"]'); }
function key(b, name) { page.cvStrip.fire("keydown", {target:b, key:name, preventDefault:function(){}}); }
function setup(p) {
  p.win.WsToast = {show:function(msg){p.toasts.push(msg);}};
  p.toasts = [];
  p.W.register("panel", {unpinCloses:true, open:function(c){c.title({icon:"file-text",name:"Panel"});}, close:function(){p.closedPanels++;}});
  p.closedPanels = 0;
}
(async function () {
  var store = {cards:legacy([{id:"board",kind:"k",data:{name:"Board"}}], [{n:"t",p:0,a:25,b:10,f:true}]),
    "cards.convo":convRecord([{id:"a",root:{axis:"row",ratio:0.4,a:{card:"left"},b:{topic:"t"}}},{id:"b",root:{card:"right"}}],
      [{id:"left",kind:"panel",data:{x:1}},{id:"right",kind:"k",data:{name:"Right"}}],"a")};
  var T;
  boot(store, function(){T=topic("t",10); return [T,reply()];}, {convo:true, setup:setup});
  check("conv unpinCloses card survives mount", [page.W.list("panel").length,page.closedPanels], [1,0]);
  check("conv flags and legacy ordinal", page.W.list().map(function(c){return [c.id,c.convo,c.pinned];}), [["board",false,0],["left",true,0],["right",true,0]]);
  var rec = JSON.parse(store.cards);
  check("legacy outer record unchanged", Object.keys(rec).sort(), ["cards","gallery","topics"]);
  check("conv cards absent from legacy", rec.cards.map(function(c){return c.id;}), ["board"]);
  check("conv topics stored as p0 when folded/moved", [rec.topics[0].p,rec.topics[0].f], [0,true]);
  check("legacy gallery stays v1", rec.gallery.v, 1);
  check("companion shape", Object.keys(cvRec()).sort(), ["activeTabId","cards","rev","tabs","v"]);
  check("companion cards omit pinned", cvRec().cards.some(function(c){return "pinned" in c;}), false);
  check("per-tab panels render shared split tree", [page.cvPages.children.length,page.cvPages.querySelectorAll(".gal-split").length,page.cvPages.querySelectorAll(".gal-pane").length], [3,1,3]);
  check("rendered cards and topics stay docked", [page.W.isDocked(T),page.W.convo.holds(T),page.W.convo.holds(page.W.list("panel")[0].el)], [true,true,true]);
  check("pages API is exact host", page.W.convo.pages() === page.cvPages, true);
  check("main outside split panes", page.cvShell.closest(".gal-pane"), null);
  check("selected/off attributes", [page.cvRoot.getAttribute("data-cv-active"),page.cvShell.hasAttribute("data-cv-off"),page.cvPages.querySelector('[data-cv-tab="a"]').hasAttribute("data-cv-off"),page.cvPages.querySelector('[data-cv-tab="b"]').hasAttribute("data-cv-off")], ["a",true,false,true]);
  check("strip one wrapper per user tab", [page.cvDots.children.length,page.cvDots.children.every(function(n){return n.classList.contains("conv-dot-wrap");})], [2,true]);
  check("multi capsule leaf icons and role", [cvDot("a").getAttribute("data-multi"),cvDot("a").getAttribute("data-icon"),cvDot("a").getAttribute("role")], ["1","#l-file-text/card #i-chat/plain","tab"]);
  var right = page.cvRight.firstChild, shell = page.cvShell, composer = shell.querySelector("#composer");
  var changed = [], off = page.W.convo.onChange(function(id){changed.push(id);});
  page.W.convo.activate("main");
  check("main reveal callback", page.revealed, 1);
  check("main selected, not closable or draggable", [page.cvMain.getAttribute("aria-selected"),page.cvMain.classList.contains("active"),page.cvMain.querySelector(".conv-dot-close"),page.cvMain.draggable === true], ["true",true,null,false]);
  check("main shell retained and visible", [shell === page.cvShell,composer === page.cvShell.querySelector("#composer"),shell.hasAttribute("data-cv-off"),shell.style.display === "none"], [true,true,false,false]);
  check("step clamps at main", page.W.convo.step(-1), false);
  check("invalid activate ignored", page.W.convo.activate("missing"), false);
  key(page.cvMain, "End");
  check("End focuses persistent launcher", [page.W.convo.active(),page.doc.activeElement === page.cvAdd,page.cvAdd.tabIndex,page.cvMain.tabIndex], ["+",true,0,-1]);
  key(cvDot("b"), "ArrowLeft");
  check("ArrowLeft activates previous tab",page.W.convo.active(),"a");
  key(cvDot("a"), "ArrowRight");
  check("ArrowRight activates next tab",page.W.convo.active(),"b");
  key(cvDot("b"),"Home");
  check("Home activates main",page.W.convo.active(),"main");
  key(composer,"End");
  check("editable never navigates",page.W.convo.active(),"main");
  var prevented = 0;
  page.cvStrip.fire("wheel",{deltaY:100,deltaMode:0,preventDefault:function(){prevented++;}});
  check("strip wheel advances", [page.W.convo.active(),prevented], ["a",1]);
  // A fresh mount resets wheel accumulation; no wall-clock wait needed.
  page.W.convo.activate("main");
  page.cvMain.fire("click",{});
  cvDot("b").fire("click",{});
  page.W.convo.step(1);
  check("step reaches launcher",page.W.convo.active(),"+");
  check("strip never touches right group",page.cvRight.firstChild===right,true);
  off(); var count = changed.length;
  page.W.convo.activate("main");
  check("onChange unsubscribe",changed.length,count);
  var snapshots = page.W.convo.tabs(); snapshots.pop();
  check("tabs API gives a copy",page.W.convo.tabs().length,3);

  var divider = page.cvPages.querySelector(".gal-div");
  divider.fire("keydown",{key:"ArrowRight",preventDefault:function(){}});
  check("divider persists cv ratio",cvRec().tabs[1].root.ratio,0.45);
  divider.fire("dblclick",{});
  check("divider reset uses cvSetRatio",cvRec().tabs[1].root.ratio,0.5);
  var splitNode = divider.parentNode;
  splitNode.getBoundingClientRect=function(){return {left:0,top:0,width:100,height:100};};
  divider.getBoundingClientRect=function(){return {width:0,height:0};};
  divider.fire("pointerdown",{button:0,clientX:50,clientY:50,pointerId:1,preventDefault:function(){}});
  divider.fire("pointermove",{clientX:60,clientY:50});
  divider.fire("pointerup",{});
  check("conv divider drag persists ratio",cvRec().tabs[1].root.ratio,0.6);
  var T2 = topic("t",20);
  var placement = swap([T2,reply()]);
  check("weave keeps conv topic out of board", [placement.board.indexOf(T2),page.W.isDocked(T2),page.W.convo.holds(T2),page.board.contains(T2)], [-1,true,true,false]);
  var panel = page.W.list("panel")[0], before = JSON.stringify(cvRec());
  moveConvo(panel,"main","t:t","left");
  page.win.cvTest.close("main");
  check("Page0 place/close guards toast", [JSON.stringify(cvRec())===before,page.toasts], [true,["js.convo.main.fixed","js.convo.main.fixed"]]);
  // Page 0 never participates in hit testing, even if board scroller overlaps.
  shell.getClientRects=function(){return [{}];};
  shell.getBoundingClientRect=function(){return {left:0,top:0,right:200,bottom:200};};
  check("main shell refuses a drop",page.win.cvTest.dragOver(panel,10,10),{refuse:true});
  var blocked=0;
  page.win.cvTest.gate(composer,1000,0,0,true,function(){blocked++;});
  page.win.cvTest.gate(shell.querySelector("#convo"),1000,0,0,false,function(){blocked++;});
  check("Page0 wheel bypasses gallery gate",blocked,0);

  var c = page.W.list("k")[0], pinHooks=[];
  c.k.pinned=function(unit){pinHooks.push(unit.convo || unit.pinned>0);};
  page.writes=[]; moveConvo(c);
  check("board to conv destination saved first",page.writes.filter(function(k){return k==="cards" || k==="cards.convo";}).slice(0,2),["cards.convo","cards"]);
  check("moved card absent from legacy",JSON.parse(store.cards).cards.length,0);
  page.writes=[]; c.pin(true);
  check("conv to bgal destination saved first",page.writes.filter(function(k){return k==="cards" || k==="cards.convo";}).slice(0,2),["cards","cards.convo"]);
  check("bgal return clears convo", [c.convo,c.pinned>0,page.W.convo.holds(c.el)], [false,true,false]);
  c.pin(false); page.writes=[]; moveConvo(c);
  page.writes=[]; page.W.move(c.el,{after:null,before:null});
  check("conv to board destination saved first",page.writes.filter(function(k){return k==="cards" || k==="cards.convo";}).slice(0,2),["cards","cards.convo"]);
  check("flow return clears convo", [c.convo,c.pinned,page.board.contains(c.el)], [false,0,true]);

  check("kind pin lifecycle follows docking across both zones",pinHooks,[true,false,true,false]);

  // Close uses the ordinary Card.close lifecycle and returns topic leaves.
  var aClose=page.cvDots.children[0].querySelector(".conv-dot-close");
  aClose.fire("click",{stopPropagation:function(){}});
  check("closing tab closes cards and returns topic", [page.closedPanels,page.W.list("panel").length,page.board.contains(T2),page.W.convo.tabs().some(function(t){return t.id==="a";})], [1,0,true,false]);
  var roundTrip=store["cards.convo"];
  boot(store,empty,{convo:true,setup:setup});
  check("companion round-trip retains cards and active", [page.W.list().filter(function(c){return c.convo;}).map(function(c){return c.id;}),cvRec().activeTabId], [JSON.parse(roundTrip).cards.map(function(c){return c.id;}),JSON.parse(roundTrip).activeTabId]);

  store={cards:legacy([{id:"same",kind:"k",data:{name:"Legacy"}}]),"cards.convo":convRecord([{id:"dup",root:{card:"same"}}],[{id:"same",kind:"k",data:{name:"Companion"}}],"dup")};
  boot(store,empty,{convo:true});
  check("legacy conflict wins", [page.W.list().length,page.W.list()[0].data.name,page.W.convo.tabs().length], [1,"Legacy",1]);
  store={cards:legacy([], [{n:"pinned",p:1}]),"cards.convo":convRecord([{id:"dup",root:{topic:"pinned"}}])};
  boot(store,function(){return [topic("pinned",10),reply()];},{convo:true});
  check("legacy docked topic wins",page.W.convo.tabs().length,1);

  var cterm='[ { "id": "pty-2", "num": 2 }, { "id": "pty-1", "num": 1 } ]';
  store={cterm:cterm};
  boot(store,empty,{convo:true,kinds:["terminal"]});
  check("cterm migration attaches terminal data",page.W.list("terminal").map(function(c){return c.data;}),[{tid:"pty-1",cwd:""},{tid:"pty-2",cwd:""}]);
  check("cterm migration byte-identical source",store.cterm,cterm);
  check("cterm never written/deleted",page.writes.indexOf("cterm"),-1);
  check("cterm migration one tab per PTY",page.W.convo.tabs().length,3);
  boot(store,empty,{convo:true,kinds:["terminal"]});
  check("existing companion prevents repeated migration",page.W.list("terminal").length,2);

  store={};
  var newTerms=0;
  boot(store,empty,{convo:true,kinds:["terminal","explorer","web"],setup:function(p){
    p.win.WsTerm={list:function(done){done(null,{terminals:[{id:"existing-pty",cwd:"/repo"}]});},create:function(){newTerms++;}};
    p.win.WsWeb={open:function(data){return p.W.open("web",data);}};
  }});
  var termId=await page.W.convo.focusKind("terminal",true);
  check("focusKind terminal attaches existing PTY", [typeof termId,page.W.convo.active(),page.W.list("terminal")[0].data.tid,newTerms], ["string",termId,"existing-pty",0]);
  page.W.convo.activate("main");
  var termPromise=page.W.convo.focusKind("terminal",true);
  check("focusKind activation synchronous",page.W.convo.active(),termId);
  check("focusKind reuse resolves id",await termPromise,termId);
  var fileId=await page.W.convo.focusKind("explorer",true);
  check("focusKind explorer open/reuse", [typeof fileId,await page.W.convo.focusKind("explorer",true),page.W.list("explorer").length], ["string",fileId,1]);
  check("focusKind web requires payload",await page.W.convo.focusKind("web",true),false);
  check("web no payload creates nothing",page.W.list("web").length,0);
  var webId=await page.W.convo.focusKind("web",true,{url:"https://example.com"});
  check("focusKind web payload passed through",[typeof webId,page.W.list("web")[0].data],["string",{url:"https://example.com"}]);
  check("focusKind closed or unknown kind no-op",[await page.W.convo.focusKind("unknown",true),await page.W.convo.focusKind("web",false)], [false,webId]);

  store={}; var createDone;
  boot(store,empty,{convo:true,kinds:["terminal"],setup:function(p){
    p.win.WsTerm={list:function(done){done(null,{terminals:[]});},create:function(data,done){newTerms++;createDone=function(){p.W.open("terminal",{tid:"new-pty"});done(null);};}};
  }});
  var created=page.W.convo.focusKind("terminal",true), duplicate=page.W.convo.focusKind("terminal",true);
  check("focusKind shares pending terminal creation",created===duplicate,true);
  createDone();
  var createdId=await created;
  check("new terminal path resolves docked active tab",[typeof createdId,page.W.convo.active(),page.W.list("terminal")[0].convo],["string",createdId,true]);

  var oldPages=page.cvPages, oldTab=page.W.convo.active(), oldCard=page.W.list()[0];
  store["other.convo"]=convRecord([{id:"other-tab",root:{card:"other-card"}}],[{id:"other-card",kind:"terminal",data:{tid:"other-pty"}}],"other-tab");
  page.W.unmount();
  check("unmount disposes prior cards and pages",[oldCard.disposed,oldPages.children.length,page.cvStrip.listeners.wheel.length],[true,0,0]);
  var second=Object.assign({},page.mountOptions,{key:"other",convo:Object.assign({},page.mountOptions.convo,{key:"other.convo"})});
  page.W.mount(page.board,second);
  check("remount reloads identity",[page.W.convo.active(),page.W.list()[0].data.tid,oldPages.children.length,page.cvStrip.listeners.wheel.length],["other-tab","other-pty",2,1]);
  page.cvStrip.fire("wheel",{deltaY:-100,deltaMode:0,preventDefault:function(){}});
  check("wheel up steps left",page.W.convo.active(),"main");
  check("old session companion remains",JSON.parse(store["cards.convo"]).activeTabId,oldTab);

  store={"cards.convo":convRecord([{id:"__proto__",root:{card:"first"}},{id:"constructor",root:{card:"second"}}],
    [{id:"second",kind:"explorer",data:{}},{id:"first",kind:"explorer",data:{}}],"constructor")};
  boot(store,empty,{convo:true,kinds:["explorer"]});
  check("runtime tab IDs are ordinary strings",[page.cvPages.children.length,cvDot("__proto__").getAttribute("data-tab-id"),cvDot("constructor").getAttribute("data-tab-id")],[3,"__proto__","constructor"]);
  check("focusKind chooses first tab, not first card record",await page.W.convo.focusKind("explorer",false),"__proto__");
  var returned=page.revealed;
  page.win.cvTest.close("__proto__");
  check("closing first user tab reveals Page0", [page.W.convo.active(),page.revealed],["main",returned+1]);
  check("removed named tab releases DOM and dot", [page.cvPages.children.length,page.cvDots.children.length],[2,1]);
  page.W.convo.activate("constructor");
  returned=page.revealed;
  page.W.list()[0].pin(true);
  check("moving active tab out reveals Page0", [page.W.convo.active(),page.revealed],["main",returned+1]);

  store={}; var staleList;
  boot(store,empty,{convo:true,kinds:["terminal"],setup:function(p){
    p.win.WsTerm={list:function(done){staleList=done;},create:function(){throw Error("stale terminal create");}};
  }});
  var pendingTerm=page.W.convo.focusKind("terminal",true);
  page.W.unmount();
  check("unmount resolves pending focusKind",await pendingTerm,false);
  page.W.mount(page.board,page.mountOptions);
  staleList(null,{terminals:[{id:"old-pty"}]});
  check("late old-session terminal cannot dock",page.W.list("terminal").length,0);

  // Recovered topics follow bgal's opt.closed success/exhaustion boundaries.
  store={"cards.convo":convRecord([{id:"t",root:{topic:"old"}}])};
  boot(store,function(){return [more(1),reply()];},{convo:true,closed:function(){return mk("div",{},[topic("old",0,true)]);}});
  check("closed-route recovers conv topic",[page.closedCalls,page.W.convo.tabs().length,page.cvPages.querySelectorAll("section.topic").length],[[1],2,1]);
  store={"cards.convo":convRecord([{id:"t",root:{topic:"gone"}}])};
  boot(store,function(){return [more(1),reply()];},{convo:true,closed:function(){return mk("div");}});
  check("exhausted route removes gone conv topic",page.W.convo.tabs().length,1);
  store={"cards.convo":convRecord([{id:"t",root:{topic:"pending"}}])};
  boot(store,function(){return [more(1),reply()];},{convo:true,pending:true});
  check("pending closed fetch retains topic",page.W.convo.tabs().length,2);

  // removePersistedSessionCard prunes .convo cards/tabs too (even when legacy board key is absent).
  var swapStore = {
    "swap.convo": convRecord(
      [{ id: "s1", root: { axis: "row", ratio: 0.5, a: { card: "c1" }, b: { card: "c2" } } }, { id: "s2", root: { card: "c3" } }],
      [{ id: "c1", kind: "k", data: {} }, { id: "c2", kind: "k", data: {} }, { id: "c3", kind: "k", data: {} }],
      "s2"
    )
  };
  var swapOwner = { load: function (k) { return swapStore[k] || null; }, save: function (k, v) { if (v === null) delete swapStore[k]; else swapStore[k] = v; }, convo: { key: "swap.convo" } };
  page.win.cvTest.removePersisted(swapOwner, "swap", "c1");
  var after1 = JSON.parse(swapStore["swap.convo"]);
  check("removePersisted collapses split tab in .convo", [after1.cards.map(function (c) { return c.id; }), after1.tabs.find(function (t) { return t.id === "s1"; }).root], [["c2", "c3"], { card: "c2" }]);
  page.win.cvTest.removePersisted(swapOwner, "swap", "c3");
  var after2 = JSON.parse(swapStore["swap.convo"]);
  check("removePersisted drops lone active tab in .convo and falls back", [after2.cards.map(function (c) { return c.id; }), after2.tabs.map(function (t) { return t.id; }), after2.activeTabId], [["c2"], ["main", "s1"], "s1"]);

  // Unified mode on data-tab="board": focusKind (existing & new) switches to "convo" and lights the user dot.
  store = { "cards.convo": convRecord([{ id: "exp", root: { card: "e1" } }], [{ id: "e1", kind: "explorer", data: {} }], "main") };
  boot(store, empty, { convo: true, kinds: ["explorer", "web"] });
  var uShows = [];
  page.mountOptions.convo.show = function (t) { uShows.push(t); page.dbody.setAttribute("data-tab", t); };
  page.dbody.setAttribute("data-cv-unified", ""); page.dbody.setAttribute("data-tab", "board");
  page.W.convo.mirror();
  var fk1 = await page.W.convo.focusKind("explorer", false);
  check("focusKind existing on unified board reveals convo", [fk1, uShows, page.dbody.getAttribute("data-tab"), cvDot("exp").classList.contains("active")], ["exp", ["convo"], "convo", true]);
  page.dbody.setAttribute("data-tab", "board"); page.W.convo.mirror(); uShows = [];
  var fk2 = await page.W.convo.focusKind("web", true, { url: "https://example.org" });
  check("focusKind new on unified board reveals convo", [typeof fk2, uShows, page.dbody.getAttribute("data-tab"), cvDot(fk2).classList.contains("active")], ["string", ["convo"], "convo", true]);

  // cvCloseDot confirms split tabs holding 2+ closing-guarded cards sequentially (never concurrently), and aborts on cancel.
  var inFlight = 0, maxConcurrent = 0, promptOrder = [], decisions = [];
  function flushMicrotasks() { return new Promise(function (r) { setTimeout(r, 0); }); }
  store = { "cards.convo": convRecord([{ id: "split-terms", root: { axis: "row", ratio: 0.5, a: { card: "t1" }, b: { card: "t2" } } }],
    [{ id: "t1", kind: "guarded", data: {} }, { id: "t2", kind: "guarded", data: {} }], "split-terms") };
  boot(store, empty, { convo: true, setup: function (p) {
    p.W.register("guarded", {
      open: function (c) { c.title({ icon: "terminal", name: c.id }); },
      closing: function (c) {
        inFlight++; if (inFlight > maxConcurrent) maxConcurrent = inFlight;
        promptOrder.push(c.id);
        return new Promise(function (resolve) { decisions.push(function (ans) { inFlight--; resolve(ans); }); });
      }
    });
  }});
  var closeBtn = page.cvDots.querySelector('[data-tab-id="split-terms"]').parentNode.querySelector(".conv-dot-close");
  closeBtn.fire("click", { stopPropagation: function () {} });
  await flushMicrotasks();
  check("cancel stops before second confirm", [promptOrder, maxConcurrent, decisions.length], [["t1"], 1, 1]);
  decisions.shift()(false);
  await flushMicrotasks();
  check("after cancel both guarded cards remain", [promptOrder, page.W.list("guarded").length, page.W.convo.tabs().length], [["t1"], 2, 2]);
  promptOrder = []; maxConcurrent = 0; decisions = [];
  closeBtn.fire("click", { stopPropagation: function () {} });
  await flushMicrotasks();
  check("confirm-all starts first confirm only", [promptOrder, maxConcurrent, decisions.length], [["t1"], 1, 1]);
  decisions.shift()(true);
  await flushMicrotasks();
  check("confirming first closes it and opens second confirm sequentially", [promptOrder, maxConcurrent, page.W.list("guarded").map(function (c) { return c.id; }), decisions.length], [["t1", "t2"], 1, ["t2"], 1]);
  decisions.shift()(true);
  await flushMicrotasks();
  check("confirming second closes remaining card and removes tab", [page.W.list("guarded").length, page.W.convo.tabs().length, page.W.convo.active()], [0, 1, "main"]);

  // F1: cvCloseDot with terminal.js's real async-"pending" contract: confirming
  // the first terminal dispatches async close and returns "pending" (never closing
  // synchronously), then sequentially prompts the second; exited shells also return
  // "pending" without prompting and continue to the next terminal.
  var asyncPrompts = [], asyncConfirm = [], asyncPosts = [];
  store = { "cards.convo": convRecord([{ id: "split-async", root: { axis: "row", ratio: 0.5, a: { card: "at1" }, b: { card: "at2" } } }],
    [{ id: "at1", kind: "asyncterm", data: { exited: false } }, { id: "at2", kind: "asyncterm", data: { exited: false } }], "split-async") };
  boot(store, empty, { convo: true, setup: function (p) {
    p.W.register("asyncterm", {
      open: function (c) { c.title({ icon: "terminal", name: c.id }); },
      closing: async function (c) {
        if (!c.data.exited) {
          asyncPrompts.push(c.id);
          var ok = await new Promise(function (resolve) { asyncConfirm.push(resolve); });
          if (!ok) return false;
        }
        asyncPosts.push({ id: c.id, finish: function () { c.close(); } });
        return "pending";
      }
    });
  }});
  var asyncCloseBtn = page.cvDots.querySelector('[data-tab-id="split-async"]').parentNode.querySelector(".conv-dot-close");
  asyncCloseBtn.fire("click", { stopPropagation: function () {} });
  await flushMicrotasks();
  check("async confirm starts on first terminal only", [asyncPrompts, asyncConfirm.length, asyncPosts.length], [["at1"], 1, 0]);
  asyncConfirm.shift()(true);
  await flushMicrotasks();
  check("confirming first returns pending (not sync-closed) and prompts second", [asyncPrompts, asyncPosts.map(function (x) { return x.id; }), page.W.list("asyncterm").length, asyncConfirm.length], [["at1", "at2"], ["at1"], 2, 1]);
  asyncConfirm.shift()(true);
  await flushMicrotasks();
  check("confirming second posts both async closes", [asyncPosts.map(function (x) { return x.id; }), page.W.list("asyncterm").length], [["at1", "at2"], 2]);
  asyncPosts.shift().finish();
  asyncPosts.shift().finish();
  await flushMicrotasks();
  check("daemon close callbacks remove both cards and close tab", [page.W.list("asyncterm").length, page.W.convo.tabs().length, page.W.convo.active()], [0, 1, "main"]);

  // Exited first terminal + running second terminal on split tab.
  asyncPrompts = []; asyncConfirm = []; asyncPosts = [];
  store = { "cards.convo": convRecord([{ id: "split-mix", root: { axis: "row", ratio: 0.5, a: { card: "ex1" }, b: { card: "run2" } } }],
    [{ id: "ex1", kind: "asyncterm", data: { exited: true } }, { id: "run2", kind: "asyncterm", data: { exited: false } }], "split-mix") };
  boot(store, empty, { convo: true, setup: function (p) {
    p.W.register("asyncterm", {
      open: function (c) { c.title({ icon: "terminal", name: c.id }); },
      closing: async function (c) {
        if (!c.data.exited) {
          asyncPrompts.push(c.id);
          var ok = await new Promise(function (resolve) { asyncConfirm.push(resolve); });
          if (!ok) return false;
        }
        asyncPosts.push({ id: c.id, finish: function () { c.close(); } });
        return "pending";
      }
    });
  }});
  var mixCloseBtn = page.cvDots.querySelector('[data-tab-id="split-mix"]').parentNode.querySelector(".conv-dot-close");
  mixCloseBtn.fire("click", { stopPropagation: function () {} });
  await flushMicrotasks();
  check("exited first terminal posts pending and prompts second running terminal", [asyncPosts.map(function (x) { return x.id; }), asyncPrompts, asyncConfirm.length], [["ex1"], ["run2"], 1]);
  asyncConfirm.shift()(true);
  await flushMicrotasks();
  check("confirming second posts both", asyncPosts.map(function (x) { return x.id; }), ["ex1", "run2"]);
  asyncPosts.shift().finish(); asyncPosts.shift().finish();
  await flushMicrotasks();
  check("mixed split closes cleanly", [page.W.list("asyncterm").length, page.W.convo.tabs().length], [0, 1]);

  // M1: absent #conv-right-group must never throw in cvMirrorClick / cvDotOf / cvStripKey.
  if (page.cvRight && page.cvRight.parentNode) page.cvRight.parentNode.removeChild(page.cvRight);
  var fakeRight = page.doc.createElement("button");
  fakeRight.setAttribute("data-cv-right", "board");
  fakeRight.setAttribute("data-pos", "-1");
  page.cvStrip.fire("keydown", { target: fakeRight, key: "ArrowLeft", preventDefault: function () {} });
  page.cvStrip.fire("keydown", { target: page.cvMain, key: "Home", preventDefault: function () {} });
  check("absent #conv-right-group survives strip keyboard events", page.W.convo.active(), "main");

  if (bad.length) { console.error(bad.join("\n")); process.exitCode=1; }
})().catch(function(e){console.error(e.stack);process.exitCode=1;});
`
