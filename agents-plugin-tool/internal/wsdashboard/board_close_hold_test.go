package wsdashboard

import "testing"

// These cases run the same cards.js hold map and dashboard start decision as
// rises. A close only changes placement in weave; the server's closed-page
// reconciliation still supplies the wanted capped nodes and page contents.
func TestBoardClosingHoldUnderNode(t *testing.T) {
	runNode(t, "closing hold", holdNodeSource(t)+`
start();
var a = node("a"), b = node("b"), u = node("u"), closed = topic("t", 0, true);
update([a, b, u, closed, reply()]);
check("a visible close stays at its last open-flow time", [page.W.held("t"), names(page.board)], [{ at: 100, closed: true, involved: ["t:u"] }, ["TOOLBAR", "PINS", "a", "b", "t/c", "u", "reply"]]);
geo(closed, 100);
var original = page.W.held("t"), again = topic("t", 0, true, true);
update([a, b, u, again, reply()]);
check("a closing re-update keeps the original hold", [page.W.held("t") === original, page.W.placement(again)], [true, 100]);
var moves = [], put = page.board.insertBefore;
page.board.insertBefore = function (n, ref) { moves.push(label(n)); return put.call(this, n, ref); };
unhold(["t"]);
check("close releases to its server slot", [page.W.held("t"), names(page.board)], [null, ["TOOLBAR", "PINS", "a", "b", "u", "t/c*", "reply"]]);
check("a closing release moves only its own node, once", moves, ["t/c*"]);

// Closing a rising hold does not let it creep to its updated bar time.
start(); a = node("a"); b = node("b"); u = node("u");
var rise = topic("t", 500);
update([rise, a, b, u, reply()]); geo(rise, 100);
original = page.W.held("t");
update([a, b, u, topic("t", 0, true), reply()]);
check("a held rise that closes retains its first placement", [page.W.held("t") === original, page.W.held("t"), names(page.board)], [true, { at: 100, closed: true, involved: ["t:u"] }, ["TOOLBAR", "PINS", "a", "b", "t/c", "u", "reply"]]);

// Reopen always lapses the close hold, even when starting a new hold is gated.
[
  { name: "visible with offscreen destination", y: 100, dest: -200, hold: true },
  { name: "visible destination", y: 100, dest: 20, hold: true },
  { name: "offscreen topic", y: 310, dest: -200, hold: false },
  { name: "maximized", y: 100, dest: -200, max: true, hold: false }
].forEach(function (c) {
  start(); a = node("a"); b = node("b"); u = node("u");
  closed = topic("t", 0, true);
  update([a, b, u, closed, reply()]);
  var old = page.W.held("t"); geo(closed, c.y); geo(a, c.dest); maximized = !!c.max;
  var reopened = topic("t", 600);
  update([reopened, a, b, u, reply()]);
  var h = page.W.held("t");
  check("reopen " + c.name, [!!h, h === old, h && h.closed, h && h.at, names(page.board)],
    [c.hold, false, c.hold ? false : null, c.hold ? 100 : null,
      c.hold ? ["TOOLBAR", "PINS", "a", "b", "t", "u", "reply"] : ["TOOLBAR", "PINS", "t", "a", "b", "u", "reply"]]);
});

// A closed node no longer in the capped server list may have been transferred
// into an expanded page by morphBoard. It must lose its placement override
// without touching the page's own contents or cursor.
start(); a = node("a"); b = node("b"); u = node("u");
closed = topic("t", 0, true);
update([a, b, u, closed, reply()]);
var pageNode = mk("div.closed-page", {}, [closed, topic("older", 0, true), more(22)]);
update([a, b, u, topic("new-close", 0, true), pageNode, reply()]);
check("past-cap close loses its hold without duplication or loss", [page.W.held("t"), names(pageNode), page.board.querySelectorAll('section.topic[data-topic="t"]').length, closed.parentNode === pageNode], [null, ["t/c", "older/c", "more22"], 1, true]);
check("past-cap closed cursor stays server-derived", pageNode.querySelector("button.closed-more").getAttribute("data-closed-next"), "22");

["offscreen", "already closed", "pinned", "hidden column"].forEach(function (gate) {
  start(); a = node("a"); b = node("b"); u = node("u");
  var t = node("t");
  if (gate === "offscreen") geo(t, 310);
  if (gate === "already closed") t.classList.add("closed");
  if (gate === "pinned") clickPin(t);
  if (gate === "hidden column") columnVisible = false;
  update([a, b, u, topic("t", 0, true), reply()]);
  check(gate + " close starts no hold", page.W.held("t"), null);
});
process.stdout.write(bad.join("\n"));`)
}
