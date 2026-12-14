//go:build browser

package wsdashboard

import (
	"encoding/json"
	"testing"
)

func TestBoardStateFilter(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	runNode(t, "board state filter", "var CARDS = "+string(cards)+";\n"+cardsDOM+`
var store = {}, A, B, C, D, R, legacy, closed, tail;
var filterOrder = ["all", "asks", "open", "researching", "discussing", "waiting", "implementing", "awaiting-confirmation", "closed", "cards", "tickets"];
var inlineOrder = ["all", "asks", "open", "closed", "cards", "tickets", "researching", "discussing", "waiting", "implementing", "awaiting-confirmation"];
var metaOrder = ["all", "asks", "open", "closed", "cards", "tickets"];
var pipelineOrder = ["researching", "discussing", "waiting", "implementing", "awaiting-confirmation"];
var filterLabels = ["all", "open", "researching", "discuss", "wait", "implement", "confirm", "closed", "cards", "tickets"].map(function (key) { return "js.board.filter." + key; });
var inlineLabels = ["all", "open", "closed", "cards", "tickets", "researching", "discuss", "wait", "implement", "confirm"].map(function (key) { return "js.board.filter." + key; });
function stateTopic(name, state, isClosed) {
  var t = topic(name, 100, isClosed);
  if (state) t.setAttribute("data-state", state);
  return t;
}
function served() {
  A = stateTopic("a", "awaiting-confirmation"); B = stateTopic("b", "discussing");
  C = stateTopic("c", "implementing"); D = stateTopic("d", "waiting"); R = stateTopic("r", "researching");
  legacy = stateTopic("legacy"); closed = stateTopic("old", null, true); tail = more(1, 7);
  // Topic-internal panels are not framework cards.
  R.appendChild(mk("article.wb-entry", { "data-panel": "panel-1" }));
  return [A, B, C, D, R, legacy, closed, tail];
}
boot(store, served, { wide: true });
function radio(value, pop) { return page.W.toolbar().querySelector((pop ? ".board-state-pop" : ".board-state-inline") + ' [data-filter="' + value + '"]'); }
check("Row 1 meta filters order", page.W.toolbar().querySelectorAll('.board-state-meta [role="radio"]').map(function (n) { return n.getAttribute("data-filter"); }), metaOrder);
check("Row 2 pipeline filters order", page.W.toolbar().querySelectorAll('.board-state-pipeline [role="radio"]').map(function (n) { return n.getAttribute("data-filter"); }), pipelineOrder);
check("inline asks uses short label key", radio("asks").querySelector(".board-state-label").textContent, "js.board.filter.asks.short");
[".board-state-inline", ".board-state-pop"].forEach(function (group) {
  var isPop = group === ".board-state-pop";
  var radios = page.W.toolbar().querySelectorAll(group + ' [role="radio"]');
  check(group + " exact lifecycle order and label keys", radios.map(function (n) { return n.getAttribute("data-filter"); }), isPop ? filterOrder : inlineOrder);
  check(group + " existing labels", radios.filter(function(n) { return n.getAttribute("data-filter") !== "asks"; }).map(function(n) { return n.querySelector(".board-state-label").textContent; }), isPop ? filterLabels : inlineLabels);
  check(group + " uses app-window sprite for cards", radio("cards", isPop).querySelector(".board-state-icon").html, '<svg class="li" aria-hidden="true"><use href="#i-app-window"/></svg>');
  check(group + " uses existing ticket sprite", radio("tickets", isPop).querySelector(".board-state-icon").html, '<svg class="li" aria-hidden="true"><use href="#i-ticket"/></svg>');
});
function counts() { return filterOrder.filter(function (v) { return v !== "asks" && v !== "open"; }).map(function (v) { return radio(v).querySelector(".board-state-count").textContent; }); }
function choose(value) { radio(value).fire("click", {}); }
function shown() { return [A, B, C, D, R, legacy, closed].filter(function (n) { return !n.hasAttribute("data-state-filtered"); }).map(function (n) { return n.getAttribute("data-topic"); }); }
check("default is open: closed topic and paging hidden, legacy and pipeline topics shown", [radio("open").getAttribute("aria-checked"), radio("open", true).getAttribute("aria-checked"), radio("all").getAttribute("aria-checked"), shown(), tail.hasAttribute("data-state-filtered")], ["true", "true", "false", ["a", "b", "c", "d", "r", "legacy"], true]);
choose("all");
check("all includes legacy and loaded closed; count includes unloaded closed", [shown(), counts()], [["a", "b", "c", "d", "r", "legacy", "old"], ["14", "1", "1", "1", "1", "1", "8", "0", "0"]]);
var roots = ["preview", "terminal", "web", "explorer"].map(function(kind, i) {
  page.W.register(kind, { open: function(c) { c.body.appendChild(mk("iframe", { src: "about:blank" })); } });
  var c = page.W.open(kind, { path: "same-path" });
  if (i % 2) c.pin(true);
  return c;
});
var frames = roots.map(function(c) { return c.body.firstChild; });
function cardVisibility() { return roots.map(function(c) { return !c.el.hasAttribute("data-state-filtered"); }); }
check("framework roots counted across board and pins, not by path", counts(), ["14", "1", "1", "1", "1", "1", "8", "4", "0"]);
["awaiting-confirmation", "discussing", "implementing", "waiting", "researching"].forEach(function (s, i) {
  choose(s);
  check("only authoritative " + s, shown(), [["a"], ["b"], ["c"], ["d"], ["r"]][i]);
  check("state filters hide unpinned framework roots and keep pinned ones", cardVisibility(), [false, true, false, true]);
  check("operational filter hides closed paging", tail.hasAttribute("data-state-filtered"), true);
  check("filter counts do not depend on visibility", counts(), ["14", "1", "1", "1", "1", "1", "8", "4", "0"]);
  check("radio groups share selection", [radio(s).getAttribute("aria-checked"), radio(s, true).getAttribute("aria-checked")], ["true", "true"]);
});
choose("closed"); check("closed lifecycle hides unpinned cards and keeps pinned ones", [shown(), tail.hasAttribute("data-state-filtered"), cardVisibility()], [["old"], false, [false, true, false, true]]);
choose("cards");
check("Cards shows roots only, no topics or paging", [shown(), cardVisibility(), tail.hasAttribute("data-state-filtered")], [[], [true, true, true, true], true]);
check("compact trigger uses app-window too", page.W.toolbar().querySelector(".board-state-trigger .board-state-icon").html, '<svg class="li" aria-hidden="true"><use href="#i-app-window"/></svg>');
check("data-count and data-zero reflect live counts", [radio("cards").getAttribute("data-count"), radio("cards").hasAttribute("data-zero"), radio("tickets").getAttribute("data-count"), radio("tickets").hasAttribute("data-zero")], ["4", false, "0", true]);
roots[0].pin(true); roots[1].pin(false);
check("pin/unpin retains roots, frames and count", [roots.every(function(c,i){return c.body.firstChild === frames[i];}), counts()[7]], [true, "4"]);
choose("all");
check("All restores cards and topic-only total", [shown().length, cardVisibility(), counts()[0]], [7, [true, true, true, true], "14"]);
clickPin(C); choose("implementing");
check("pinned topic keeps its node and placement", [shown(), page.W.isDocked(C), counts()], [["c"], true, ["14", "1", "1", "1", "1", "1", "8", "4", "0"]]);
var before = page.board.childNodes.slice(), savedCards = store.cards;
choose("cards"); choose("closed"); choose("all");
check("filtering never moves or persists placement", [page.board.childNodes.every(function(n,i){return n === before[i];}), store.cards === savedCards], [true, true]);
choose("waiting");
D = stateTopic("d", "discussing"); R = stateTopic("r", "implementing");
swap([A, B, C, D, R, legacy, closed, tail]);
check("refresh re-evaluates selected state and research exit while keeping pinned topic", [shown(), counts(), radio("waiting").getAttribute("aria-checked")], [["c"], ["14", "0", "2", "0", "2", "1", "8", "4", "0"], "true"]);
check("refresh retains framework identity, contents, and pin filter exemption", roots.every(function(c,i){return c.body.firstChild === frames[i] && c.el.parentNode && c.el.hasAttribute("data-state-filtered") === (i === 1 || i === 2);}), true);
// Card lifecycle still runs while hidden; opens and both close placements recount.
var extra = page.W.open("preview", {path:"same-path"});
check("open honors active state filter and recounts", [extra.el.hasAttribute("data-state-filtered"), counts()[7]], [true, "5"]);
extra.close(); check("unpinned close recounts", counts()[7], "4");
roots[0].close(); check("pinned close recounts", counts()[7], "3");
choose("closed"); C = stateTopic("c", null, true); R = stateTopic("r", null, true);
swap([A, B, D, R, legacy, C, closed, tail]);
check("close removes operational state and increments closed", [counts(), R.hasAttribute("data-state-filtered")], [["14", "0", "2", "0", "0", "1", "10", "3", "0"], false]);
var closedPage = mk("div.closed-page", {}, [stateTopic("older", null, true), more(2, 6)]);
page.board.insertBefore(closedPage, tail); page.board.removeChild(tail); page.W.decorate();
check("history load preserves total and selected lifecycle", [counts(), closedPage.firstChild.hasAttribute("data-state-filtered")], [["14", "0", "2", "0", "0", "1", "10", "3", "0"], false]);
choose("cards"); check("Cards hides loaded closed page and paging", [closedPage.firstChild.hasAttribute("data-state-filtered"), closedPage.children[1].hasAttribute("data-state-filtered")], [true, true]);
boot(store, served, { kinds: ["preview", "terminal", "web", "explorer"] });
check("reload restores Cards selection and retained framework records", [radio("cards").getAttribute("aria-checked"), shown(), counts()[7]], ["true", ["c"], "3"]);
[false, true].forEach(function (pop) {
  choose("researching");
  var steps = [
    ["ArrowRight", "discussing"], ["ArrowDown", "waiting"], ["ArrowLeft", "discussing"], ["ArrowUp", "researching"],
    ["ArrowLeft", pop ? "open" : "tickets"],
    ["Home", "all"], ["ArrowRight", "asks"], ["ArrowRight", "open"], ["ArrowRight", pop ? "researching" : "closed"],
    ["ArrowLeft", "open"], ["ArrowLeft", "asks"], ["ArrowRight", "open"], ["ArrowRight", pop ? "researching" : "closed"],
    ["End", pop ? "tickets" : "awaiting-confirmation"], ["ArrowDown", "all"],
    ["ArrowUp", pop ? "tickets" : "awaiting-confirmation"]
  ];
  steps.forEach(function (step) {
    var selected = filterOrder.filter(function (value) { return radio(value, pop).getAttribute("aria-checked") === "true"; })[0], prevented = false;
    radio(selected, pop).fire("keydown", { key: step[0], preventDefault: function(){prevented=true;}, stopPropagation: function(){} });
    check("keyboard lifecycle " + pop + " " + step[0] + " to " + step[1], [radio(step[1]).getAttribute("aria-checked"), radio(step[1], true).getAttribute("aria-checked"), store["cards.state-filter"], prevented], ["true", "true", step[1], true]);
  });
});
store["cards.state-filter"] = "invented"; boot(store, served);
check("invalid persisted filter is open, never inferred", [shown().length, radio("open").getAttribute("aria-checked"), radio("all").getAttribute("aria-checked")], [6, "true", "false"]);
boot({}, function(){return [];});
check("empty board has selectable zero counts", counts(), ["0","0","0","0","0","0","0","0","0"]);
var deferred;
boot({}, served, { toolbar: { filter: function(run){ deferred = run; } } });
var held = page.W.open("k", {name:"held"});
choose("cards");
check("filter waits for overview restoration callback", [shown(), held.el.hasAttribute("data-state-filtered"), radio("open").getAttribute("aria-checked"), page.store["cards.state-filter"]], [["a","b","c","d","r","legacy"], false, "true", undefined]);
deferred();
check("overview callback applies and persists selection", [shown(), held.el.hasAttribute("data-state-filtered"), radio("cards").getAttribute("aria-checked"), page.store["cards.state-filter"]], [[], false, "true", "cards"]);
process.stdout.write(bad.join("\n"));
`)
}

func TestBoardStateFilterOpen(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	runNode(t, "board open filter", "var CARDS = "+string(cards)+";\n"+cardsDOM+`
var A, B, legacy, stray, closed, tail, store = {};
function stateTopic(name, state, isClosed) {
  var t = topic(name, 100, isClosed);
  if (state) t.setAttribute("data-state", state);
  return t;
}
function served() {
  A = stateTopic("a", "implementing"); B = stateTopic("b", "awaiting-confirmation");
  legacy = stateTopic("legacy"); stray = stateTopic("stray", "open"); closed = stateTopic("old", null, true);
  tail = more(1, 7);
  return [A, B, legacy, stray, closed, tail];
}
function radio(value, pop) { return page.W.toolbar().querySelector((pop ? ".board-state-pop" : ".board-state-inline") + ' [data-filter="' + value + '"]'); }
function vis(n) { return !n.hasAttribute("data-state-filtered"); }
function chk(value, pop) { return radio(value, pop).getAttribute("aria-checked"); }
function countOf(value) { return radio(value).querySelector(".board-state-count").textContent; }
function choose(value) { radio(value).fire("click", {}); }
var popOrder = ["all", "asks", "open", "researching", "discussing", "waiting", "implementing", "awaiting-confirmation", "closed", "cards", "tickets"];

// 1. Order and label.
boot(store, served, { wide: true, kinds: ["preview"] });
check("popup has 11 radios in filterValues order", page.W.toolbar().querySelectorAll('.board-state-pop [role="radio"]').map(function (n) { return n.getAttribute("data-filter"); }), popOrder);
check("Row 1 meta order places open between asks and closed", page.W.toolbar().querySelectorAll('.board-state-meta [role="radio"]').map(function (n) { return n.getAttribute("data-filter"); }), ["all", "asks", "open", "closed", "cards", "tickets"]);
check("open label maps to js.board.filter.open", [radio("open").querySelector(".board-state-label").textContent, radio("open", true).querySelector(".board-state-label").textContent], ["js.board.filter.open", "js.board.filter.open"]);

// 2+3. Default selection and visibility under open.
var card = page.W.open("preview", { path: "board-card" });
var pinnedCard = page.W.open("preview", { path: "pinned-card" }); pinnedCard.pin(true);
check("no stored value defaults to open", [chk("open"), chk("open", true), chk("all"), page.store["cards.state-filter"]], ["true", "true", "false", undefined]);
check("open shows pipeline, legacy and stray data-state=open topics, hides closed", [vis(A), vis(B), vis(legacy), vis(stray), vis(closed)], [true, true, true, true, false]);
check("open hides the closed-more remainder and keeps unpinned and pinned cards", [vis(tail), vis(card.el), vis(pinnedCard.el)], [false, true, true]);
clickPin(A);
check("pinned topic outside the board stays visible under open", [page.W.gallery().contains(A), vis(A)], [true, true]);
clickPin(A);

// 4. Counts.
check("open count is deduped non-closed topics without the remainder; all and closed include it", [countOf("open"), radio("open").getAttribute("data-count"), countOf("all"), countOf("closed")], ["4", "4", "12", "8"]);
check("stray data-state=open counts once toward open, never toward a pipeline chip", [countOf("researching"), countOf("discussing"), countOf("waiting"), countOf("implementing"), countOf("awaiting-confirmation")], ["0", "0", "0", "1", "1"]);
choose("researching");
check("stray data-state=open does not match a pipeline filter", [vis(stray), vis(legacy), vis(A)], [false, false, false]);
choose("all");
check("all shows closed and remainder", [vis(closed), vis(tail), vis(card.el)], [true, true, true]);
choose("closed");
check("closed shows closed and remainder, hides open topics and unpinned cards", [vis(closed), vis(tail), vis(A), vis(card.el), vis(pinnedCard.el)], [true, true, false, false, true]);
choose("open");
check("explicit open selection persists and restores visibility", [store["cards.state-filter"], vis(closed), vis(tail), vis(A)], ["open", false, false, true]);
swap([A, B, legacy, stray, stateTopic("new", "waiting"), closed, tail]);
check("refresh re-counts open", [countOf("open"), countOf("waiting")], ["5", "1"]);

// 2. Persistence and fallback across boots and re-mounts.
boot({ "cards.state-filter": "all" }, served);
check("stored all is honored", [chk("all"), chk("open"), vis(closed), vis(tail)], ["true", "false", true, true]);
var s2 = { "cards.state-filter": "closed" };
boot(s2, served);
check("stored closed is honored on mount", [chk("closed"), chk("open"), vis(closed), vis(A)], ["true", "false", true, false]);
page.W.unmount();
page.W.mount(page.board, page.mountOptions);
check("unmount reset does not clobber stored closed on re-mount", [chk("closed"), chk("closed", true), s2["cards.state-filter"], vis(closed), vis(A)], ["true", "true", "closed", true, false]);
boot({ "cards.state-filter": "invented" }, served);
check("invalid stored value falls back to open", [chk("open"), chk("all"), vis(closed), vis(legacy)], ["true", "false", false, true]);
var s3 = {};
boot(s3, served);
page.W.unmount();
page.W.mount(page.board, page.mountOptions);
check("re-mount without stored value defaults to open", [chk("open"), chk("open", true), vis(closed), vis(A)], ["true", "true", false, true]);

// 5. Keyboard adjacency in both groups.
[false, true].forEach(function (pop) {
  boot({}, served);
  choose("asks");
  [["ArrowRight", "open"], ["ArrowRight", pop ? "researching" : "closed"], ["ArrowLeft", "open"], ["ArrowLeft", "asks"], ["Home", "all"], ["End", pop ? "tickets" : "awaiting-confirmation"]].forEach(function (step) {
    var selected = popOrder.filter(function (v) { return chk(v, pop) === "true"; })[0], prevented = false;
    radio(selected, pop).fire("keydown", { key: step[0], preventDefault: function () { prevented = true; }, stopPropagation: function () {} });
    check("open keyboard " + pop + " " + step[0] + " to " + step[1], [chk(step[1]), chk(step[1], true), prevented], ["true", "true", true]);
  });
});
process.stdout.write(bad.join("\n"));
`)
}

func TestBoardStateFilterAsks(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	runNode(t, "board ask filter", "var CARDS = "+string(cards)+";\n"+cardsDOM+`
var open, ack, no, closed, tail;
function served() {
  open = topic("open", 100, false); open.setAttribute("data-open-asks", "true");
  ack = topic("ack", 100, false); ack.setAttribute("data-open-asks", "true");
  no = topic("no", 100, false); no.setAttribute("data-open-asks", "false");
  closed = topic("closed", 100, true); closed.setAttribute("data-open-asks", "false");
  tail = more(1, 3); return [open, ack, no, closed, tail];
}
var store = {};
boot(store, served, {wide: true, kinds: ["preview"]});
function radio(pop) { return page.W.toolbar().querySelector((pop ? ".board-state-pop" : ".board-state-inline") + ' [data-filter="asks"]'); }
function count(pop) { return radio(pop).querySelector(".board-state-count").textContent; }
function visible(n) { return !n.hasAttribute("data-state-filtered"); }
var card = page.W.open("preview", {path:"ask-fixture"});
check("ask count is topics, excluding unloaded history", [count(false), count(true)], ["2", "2"]);
radio(false).fire("click", {});
check("asks shows only open ask topics, not cards or paging", [visible(open), visible(ack), visible(no), visible(closed), visible(tail), visible(card.el)], [true, true, false, false, false, false]);
check("ask selection synchronized and persisted", [radio(false).getAttribute("aria-checked"), radio(true).getAttribute("aria-checked"), store["cards.state-filter"]], ["true", "true", "asks"]);
open.setAttribute("data-open-asks", "false"); no.setAttribute("data-open-asks", "true");
swap([open, ack, no, closed, tail]);
check("refresh reevaluates asks without moving nodes", [visible(open), visible(no), count(false)], [false, true, "2"]);
boot(store, served);
check("reload restores asks", [radio(false).getAttribute("aria-checked"), visible(open), visible(no)], ["true", true, false]);
process.stdout.write(bad.join("\n"));
`)
}

func TestBoardStateFilterTickets(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	runNode(t, "board open tickets filter", "var CARDS = "+string(cards)+";\n"+cardsDOM+`
var openFeat, closedBug, researchOnly, doneOnly, plain, tail;
function served() {
  openFeat = topic("open-feat", 100, false); openFeat.setAttribute("data-open-tickets", "true");
  closedBug = topic("closed-bug", 100, true); closedBug.setAttribute("data-open-tickets", "true");
  researchOnly = topic("research-only", 100, false);
  doneOnly = topic("done-only", 100, false); doneOnly.setAttribute("data-open-tickets", "false");
  plain = topic("plain", 100, false);
  tail = more(1, 3);
  return [openFeat, closedBug, researchOnly, doneOnly, plain, tail];
}
var store = {};
boot(store, served, {wide: true, kinds: ["preview"]});
function radio(pop) { return page.W.toolbar().querySelector((pop ? ".board-state-pop" : ".board-state-inline") + ' [data-filter="tickets"]'); }
function count(pop) { return radio(pop).querySelector(".board-state-count").textContent; }
function visible(n) { return !n.hasAttribute("data-state-filtered"); }
var card = page.W.open("preview", {path:"ticket-fixture"});
check("ticket filter uses ticket sprite", radio(false).querySelector(".board-state-icon").html, '<svg class="li" aria-hidden="true"><use href="#i-ticket"/></svg>');
check("open ticket count includes closed topics with open non-research tickets", [count(false), count(true)], ["2", "2"]);
radio(false).fire("click", {});
check("tickets filter shows open-ticket topics including closed ones, hiding others, cards, and paging", [visible(openFeat), visible(closedBug), visible(researchOnly), visible(doneOnly), visible(plain), visible(tail), visible(card.el)], [true, true, false, false, false, false, false]);
check("compact trigger uses ticket sprite when tickets filter is active", page.W.toolbar().querySelector(".board-state-trigger .board-state-icon").html, '<svg class="li" aria-hidden="true"><use href="#i-ticket"/></svg>');
check("tickets selection synchronized and persisted", [radio(false).getAttribute("aria-checked"), radio(true).getAttribute("aria-checked"), store["cards.state-filter"]], ["true", "true", "tickets"]);
openFeat.removeAttribute("data-open-tickets"); researchOnly.setAttribute("data-open-tickets", "true");
swap([openFeat, closedBug, researchOnly, doneOnly, plain, tail]);
check("refresh reevaluates data-open-tickets without moving nodes", [visible(openFeat), visible(closedBug), visible(researchOnly), count(false)], [false, true, true, "2"]);
boot(store, served);
check("reload restores tickets filter", [radio(false).getAttribute("aria-checked"), visible(openFeat), visible(closedBug), visible(plain)], ["true", true, true, false]);
process.stdout.write(bad.join("\n"));
`)
}

func TestBoardStateFilterPinnedGalleryExempt(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	runNode(t, "pinned and docked cards ignore board filters", "var CARDS = "+string(cards)+";\n"+cardsDOM+`
var A, B, C, D, closed;
function stateTopic(name, state, isClosed) {
  var t = topic(name, 100, isClosed);
  if (state) t.setAttribute("data-state", state);
  return t;
}
function served() {
  A = stateTopic("a", "awaiting-confirmation", false); A.setAttribute("data-open-asks", "true");
  B = stateTopic("b", "discussing", false); B.setAttribute("data-open-tickets", "true");
  C = stateTopic("c", "implementing", false);
  D = stateTopic("d", "waiting", false);
  closed = stateTopic("old", null, true);
  return [A, B, C, D, closed];
}
var store = {};
boot(store, served, { wide: true, convo: true, kinds: ["preview"] });
function radio(v) { return page.W.toolbar().querySelector('.board-state-inline [data-filter="' + v + '"]'); }
function choose(v) { radio(v).fire("click", {}); }
function visible(n) { return !n.hasAttribute("data-state-filtered"); }
function countOf(v) { return radio(v).querySelector(".board-state-count").textContent; }

// Pin implementing topic C to #bgal, then apply every non-matching board filter.
clickPin(C);
check("C moves to pinned gallery", page.W.gallery().contains(C), true);
var card = page.W.open("preview", { path: "pinned-card" });
card.pin(true);
var unpinnedCard = page.W.open("preview", { path: "board-card" });

["asks", "tickets", "researching", "discussing", "waiting", "awaiting-confirmation", "closed", "cards"].forEach(function (f) {
  choose(f);
  check("pinned topic C stays visible under " + f, visible(C), true);
  check("pinned card stays visible under " + f, visible(card.el), true);
  check("unpinned card visibility under " + f, visible(unpinnedCard.el), f === "cards");
  check("unpinned topic A visibility under " + f, visible(A), f === "asks" || f === "awaiting-confirmation");
  check("unpinned topic D visibility under " + f, visible(D), f === "waiting");
  check("all/implementing totals remain unchanged across " + f, [countOf("all"), countOf("implementing"), countOf("cards")], ["5", "1", "2"]);
});

// Pinning a currently filtered-out topic while a filter is active makes it immediately visible in #bgal.
choose("waiting");
check("A is filtered out on board under waiting", [page.board.contains(A), visible(A)], [true, false]);
clickPin(A);
check("pinning filtered A moves to gallery and clears filter", [page.W.gallery().contains(A), visible(A), visible(D)], [true, true, true]);

// Unpinning back to the main board re-applies the active filter immediately.
clickPin(A);
check("unpinning A returns to board and re-applies waiting filter", [page.board.contains(A), visible(A)], [true, false]);
clickPin(C);
check("unpinning C returns to board and re-applies waiting filter", [page.board.contains(C), visible(C)], [true, false]);

// Conversation-docked topics keep visibility while docked, even if docked while filtered.
B.setAttribute("data-state-filtered", "");
page.cvPages.appendChild(B);
B.parentNode && page.W.decorate(B);
check("scoped decorate on convo-docked node clears stale filter attr", visible(B), true);
page.board.insertBefore(B, D);
page.W.decorate();
check("returning B to board under waiting re-applies filter", [visible(B), visible(D)], [false, true]);

// Reload with persisted non-matching filter still exempts pinned gallery nodes.
clickPin(C);
boot(store, served, { wide: true, convo: true, kinds: ["preview"] });
check("reload with persisted waiting filter keeps pinned C visible and unpinned A hidden", [visible(C), page.W.gallery().contains(C), visible(A)], [true, true, false]);

process.stdout.write(bad.join("\n"));
`)
}
