package wsdashboard

import "testing"

func TestBoardHoldManualMovementUnderNode(t *testing.T) {
	runNode(t, "held manual movement", holdNodeSource(t)+`
start(); var a = node("a"), b = node("b"), u = node("u"), t = topic("t", 400);
update([t, a, b, u, reply()]); geo(t, 100);
var card = page.W.open("k", { name: "C" });
page.W.move(card.el, { pin: false, after: b, before: t });
check("drop between a normal and held neighbor uses their flow times", names(page.board), ["TOOLBAR", "PINS", "a", "b", "C", "t", "u", "reply"]);
card.close();
page.W.move(t, { pin: false, after: a, before: b });
var hand = page.W.placement(t);
check("an explicit hand move lapses the hold and owns placement", [page.W.held("t"), hand > 200 && hand < 300, names(page.board)], [null, true, ["TOOLBAR", "PINS", "a", "t", "b", "u", "reply"]]);
var next = topic("t", 500);
update([next, a, b, u, reply()]);
check("a later own update holds at the new hand place, not the old hold", [page.W.held("t").at, names(page.board)], [hand, ["TOOLBAR", "PINS", "a", "t", "b", "u", "reply"]]);
page.W.move(next, { pin: true, index: 0 });
check("drag-pin lapses the hold just as the pin button does", [page.W.held("t"), pinsOf()], [null, ["t"]]);

// Closed topics cannot acquire an open-flow hand place by dropping there.
start(); a = node("a"); b = node("b"); u = node("u");
t = topic("t", 0, true);
update([a, b, u, t, reply()]);
page.W.move(t, { pin: false, after: a, before: b });
check("hand-moving a closing hold releases it into the closed section", [page.W.held("t"), names(page.board)], [null, ["TOOLBAR", "PINS", "a", "b", "u", "t/c", "reply"]]);
process.stdout.write(bad.join("\n"));`)
}

func TestBoardHoldReleaseRetainsLoadedPagesUnderNode(t *testing.T) {
	runNode(t, "hold then load closed page", holdNodeSource(t)+`
[false, true].forEach(function (closing) {
  start(); var a = node("a"), b = node("b"), u = node("u"), t = topic("t", closing ? 0 : 400, closing), control = more(30);
  update(closing ? [a, b, u, t, control, reply()] : [t, a, b, u, control, reply()]);
  check("fixture has a hold", !!page.W.held("t"), true);
  // The exact loadClosed boundary, without any intervening weave/swap.
  var tail = more(60), older = topic("older", 0, true), fetched = mk("div.closed-page", {}, [older, tail]);
  page.W.closedPage(control, fetched);
  page.board.insertBefore(fetched, control); page.board.removeChild(control); page.W.decorate();
  // A second page is nested; replacing its control updates the live tree.
  var oldest = topic("oldest", 0, true), nested = mk("div.closed-page", {}, [oldest, more(90)]);
  page.W.closedPage(tail, nested);
  fetched.insertBefore(nested, tail); fetched.removeChild(tail); page.W.decorate();
  var moves = [], put = page.board.insertBefore;
  page.board.insertBefore = function (n, ref) { moves.push(label(n)); return put.call(this, n, ref); };
  unhold(["t"]);
  check("release preserves fetched root and nested pages, closing=" + closing, [fetched.parentNode === page.board, nested.parentNode === fetched, older.parentNode === fetched, oldest.parentNode === nested, nested.querySelector("button.closed-more").getAttribute("data-closed-next"), page.board.querySelectorAll("section.topic").length], [true, true, true, true, "90", 6]);
  check("only the released topic moves after pagination", moves, [closing ? "t/c" : "t"]);
});
process.stdout.write(bad.join("\n"));`)
}
