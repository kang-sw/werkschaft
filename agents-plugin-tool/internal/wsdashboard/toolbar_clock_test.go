//go:build browser

package wsdashboard

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestToolbarClockTickKeepsFit runs the production row observer of the board
// toolbar. The audit clock rewrites its digits every second; that change must
// never refit the bar, since a refit resets it to its widest mode and walks it
// back down, squishing the title row. Any other change in the row still refits
// the bar, once, and so does the clock text growing wider than it has been.
func TestToolbarClockTickKeepsFit(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	// The harness window carries no MutationObserver; hand it a stub that
	// records the callback and the node the toolbar observes.
	const win = "innerWidth: 2000, innerHeight: 800 };"
	harness := strings.Replace(cardsDOM, win, "innerWidth: 2000, innerHeight: 800, MutationObserver: observerStub };", 1)
	if harness == cardsDOM {
		t.Fatal("the harness window changed; the toolbar observer stub no longer attaches")
	}
	runNode(t, "toolbar clock tick", "var CARDS = "+string(cards)+";\n"+harness+`
var observed = [];
function observerStub(fn) {
  this.observe = function (node, opts) { observed.push({ fn: fn, node: node, opts: opts }); return this; };
  this.disconnect = function () {};
}
boot({}, function () { return [topic("a", 300), topic("b", 200), reply()]; });
var bar = page.W.toolbar(), row = bar.firstChild.firstChild, slot = bar.querySelector(".board-audit-slot");
var watch = observed.filter(function (o) { return o.node === row; })[0];
check("the toolbar row is observed", !!watch, true);
// fitToolbar runs phased in the shared layout scheduler (d6ec863d75): a
// refit spans frames (a recheck read, then a measure read). Settle boot's own
// fit first, then drain after each observer callback and count a callback as
// one refit when its drained frames read the bar's width at all.
function drain() { for (var i = 0; i < 8; i++) page.win.wsLayoutFlush(); }
drain();
var reads = 0, refits = 0;
bar.getBoundingClientRect = function () { reads++; return { width: 0, height: 0, top: 0, bottom: 0, left: 0, right: 0 }; };
var clock = mk("span.board-audit-clock");
slot.appendChild(clock);
function notify(records) { var before = reads; watch.fn(records); drain(); if (reads > before) refits++; }
function tick(text) { clock.textContent = text; notify([{ target: clock }]); }
tick("0:01"); tick("0:02"); tick("0:03");
check("clock ticks never refit the bar", refits, 0);
slot.insertBefore(mk("span.board-audit-topic"), clock);
notify([{ target: clock }, { target: slot }]);
check("a change beside the clock refits the bar once", refits, 1);
// The clock reserves four characters; only growth past the widest text seen
// changes its width, so only that refits the bar.
tick("9:59");
check("a clock text within its reserved width does not refit", refits, 1);
tick("10:00");
check("the clock growing wider than four characters refits once", refits, 2);
tick("10:01");
check("a tick at the same wider width does not refit", refits, 2);
tick("100:00");
check("the clock growing wider again refits once", refits, 3);
tick("100:01");
check("a tick at the widest width does not refit", refits, 3);
process.stdout.write(bad.join("\n"));
`)
}
