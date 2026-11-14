package wswhiteboard

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func runViewKitNode(t *testing.T, cases string) {
	t.Helper()
	data, err := embeddedAsset("stream.js")
	if err != nil {
		t.Fatal(err)
	}
	kit := regexp.MustCompile(`(?s)\n  function viewKit\(win\) \{.*?\n  \}\n`).FindString(string(data))
	if kit == "" {
		t.Fatal("stream.js holds no viewKit")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; view kit cases not executed")
	}
	out, err := nodeScript(node, viewKitPrelude+kit+cases+`process.stdout.write(bad.join("\n"));`).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Errorf("view kit cases failed:\n%s", s)
	}
}

// viewKitPrelude is a fake window for stream.js's viewKit: a virtual clock,
// IntersectionObserver and ResizeObserver doubles the cases drive by hand,
// and elements laid out in their scroller's content (y), each one's rect
// read from its scroller's top, scroll offset, and the transforms between.
const viewKitPrelude = `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
var now = 0, timers = [], tid = 0;
function setTimeout(fn, ms) { var id = ++tid; timers.push({ id: id, at: now + (ms || 0), fn: fn }); return id; }
function clearTimeout(id) { timers = timers.filter(function (t) { return t.id !== id; }); }
function advance(ms) {
  var end = now + ms;
  for (;;) {
    timers.sort(function (a, b) { return a.at - b.at || a.id - b.id; });
    var t = timers[0];
    if (!t || t.at > end) break;
    timers.shift(); now = t.at; t.fn();
  }
  now = end;
}
function El(name) { this.name = name; this.children = []; this.parentElement = null; this.style = {}; this.oy = "visible"; this.ty = 0; this.y = 0; this.top = 0;
  this.scrollTop = 0; this.scrollHeight = 0; this.clientHeight = 0; this.clientTop = 0; this.connected = true; this.on = {}; this.h = 80; this.frames = []; this.attrs = {}; }
El.prototype.matches = function () { return !!this.isTopic; };
El.prototype.hasAttribute = function (k) { return k in this.attrs; };
El.prototype.querySelectorAll = function (sel) { return sel === "iframe.doc-frame" ? this.frames : this.heads || []; };
El.prototype.closest = function () { return this.host || null; };
Object.defineProperty(El.prototype, "isConnected", { get: function () { return this.connected; } });
El.prototype.add = function (c) { c.parentElement = this; this.children.push(c); return c; };
El.prototype.addEventListener = function (t, f) { (this.on[t] = this.on[t] || []).push(f); };
El.prototype.removeEventListener = function (t, f) { var l = this.on[t] || [], i = l.indexOf(f); if (i >= 0) l.splice(i, 1); };
El.prototype.fire = function (t) { docFire(t, this); (this.on[t] || []).slice().forEach(function (f) { f(); }); };
// A scroller's rect top is its own top (0 for the document's); any other
// element's is its scroller's content top plus its y, less the scroll,
// plus every transform from it up to the scroller.
El.prototype.getBoundingClientRect = function () {
  if (!this.sc) return { top: this.top, bottom: this.top + this.clientHeight, height: this.clientHeight };
  var y = (this.sc === html ? 0 : this.sc.top) + this.y - this.sc.scrollTop;
  for (var p = this; p && p !== this.sc; p = p.parentElement) y += p.ty;
  return { top: y, bottom: y + this.h, height: this.h };
};
var html = new El("html"), body = html.add(new El("body"));
var docOn = {};
var document = { documentElement: html, body: body, scrollingElement: html, addEventListener: function (t, fn) { (docOn[t] = docOn[t] || []).push(fn); } };
function docFire(t, target) { (docOn[t] || []).slice().forEach(function (fn) { fn({ target: target }); }); }
var winOn = {};
var ios = [];
function IO(cb, opt) { this.cb = cb; this.opt = opt; this.obs = []; this.log = []; ios.push(this); }
IO.prototype.observe = function (n) { this.obs.push(n); this.log.push("observe:" + n.name); };
IO.prototype.unobserve = function (n) { this.obs.splice(this.obs.indexOf(n), 1); this.log.push("unobserve:" + n.name); };
IO.prototype.report = function (n, ratio) { this.cb([{ target: n, intersectionRatio: ratio, boundingClientRect: { top: ratio } }]); };
var ros = [];
function RO(cb) { this.cb = cb; this.obs = []; this.off = false; ros.push(this); }
RO.prototype.observe = function (n) { this.obs.push(n.name); };
RO.prototype.unobserve = function (n) { this.obs = this.obs.filter(function (name) { return name !== n.name; }); };
RO.prototype.disconnect = function () { this.off = true; };
RO.prototype.fire = function () { if (!this.off) this.cb([]); };
var win = {
  document: document, innerHeight: 800, performance: { now: function () { return now; } }, IntersectionObserver: IO, ResizeObserver: RO, setTimeout: setTimeout, clearTimeout: clearTimeout,
  getComputedStyle: function (el) { return { overflowY: el.oy, position: el.position || "static", top: el.cssTop || "0px", transform: el.ty ? "matrix(1, 0, 0, 1, 0, " + el.ty + ")" : "none" }; },
  addEventListener: function (t, f) { (winOn[t] = winOn[t] || []).push(f); },
  removeEventListener: function (t, f) { var l = winOn[t] || [], i = l.indexOf(f); if (i >= 0) l.splice(i, 1); }
};
function winFire(t) { docFire(t, document); (winOn[t] || []).slice().forEach(function (f) { f(); }); }
// The board column scrolls (overflow auto, content taller than it); the
// pinned column scrolls on its own; a plain column and a column whose
// content fits leave the scroll to the document.
var bcol = body.add(new El("bcol")); bcol.oy = "auto"; bcol.scrollHeight = 4000; bcol.clientHeight = 500; bcol.top = 50;
var board = bcol.add(new El("board"));
var bpins = body.add(new El("bpins")); bpins.oy = "auto"; bpins.scrollHeight = 2000; bpins.clientHeight = 400; bpins.top = 60;
var plain = body.add(new El("plain"));
var fits = plain.add(new El("fits")); fits.oy = "auto"; fits.scrollHeight = 100; fits.clientHeight = 200;
html.scrollHeight = 5000; html.clientHeight = 800;
function topic(parent, name, sc, y) { var n = parent.add(new El(name)); n.sc = sc; n.y = y; return n; }
`

func TestViewKitNativeResizeCallback(t *testing.T) {
	runViewKitNode(t, `
var k = viewKit(win), t = topic(board, "native", bcol, 0); t.isTopic = true; k.watch(t);
// Native ResizeObserver supplies itself as a second argument. It is not an
// internal compensation request and must never become an undefined scroller.
ros[0].cb([{ target: t, borderBoxSize: [{ blockSize: 100 }] }], ros[0]);
check("native first delivery changes no scroll", bcol.scrollTop, 0);
`)
}

// TestViewKitBandWriterUnderNode migrates the dashboard's private writer cases
// to real watch/ResizeObserver deliveries, without extending wbHistory's API.
func TestViewKitBandWriterUnderNode(t *testing.T) {
	runViewKitNode(t, `
var k = viewKit(win);
function watched(parent, name, sc, y, h) {
  var t = topic(parent, name, sc, y); t.h = h; t.isTopic = true; k.watch(t); return t;
}
function topicRO() { return ros.filter(function (r) { return !r.off && r.obs.indexOf("above") >= 0; })[0]; }
function resize(t, h, landed, fallback) {
  t.h = h;
  if (landed) t.frames.push({ wbLanded: true });
  ro.cb([{ target: t, borderBoxSize: fallback ? null : [{ blockSize: h }], contentRect: { height: h } }]);
}
function grow(t, h) { resize(t, h, true); }
function countWrites(s) {
  var value = s.scrollTop, log = [];
  Object.defineProperty(s, "scrollTop", { configurable: true, get: function () { return value; }, set: function (v) { value = v; log.push(v); } });
  return log;
}
bcol.scrollTop = 1000;
var above = watched(board, "above", bcol, 100, 300), inview = watched(board, "inview", bcol, 900, 400), below = watched(board, "below", bcol, 3000, 300);
var ro = topicRO();
[above, inview, below].forEach(function (t) { grow(t, t.h); });
check("first sizes move nothing", bcol.scrollTop, 1000);
grow(above, 500); check("above-view first height compensates", bcol.scrollTop, 1200);
check("first height consumed once", above.frames.every(function (f) { return !f.wbLanded; }), true);
resize(above, 600); check("ordinary shown-frame resize is not band compensation", bcol.scrollTop, 1200);
var pending = { wbFirst: true }; above.frames.push(pending); resize(above, 500);
check("unlanded first height counts nothing", [bcol.scrollTop, pending.wbFirst, !!pending.wbLanded], [1200, true, false]);
above.frames.pop(); grow(inview, 600); grow(below, 900);
check("in-view and below-view resizes move nothing", bcol.scrollTop, 1200);
grow(above, 200); check("above-view shrink compensates back", bcol.scrollTop, 900);
var anchor = topic(board, "anchor", bcol, 1000), h = k.keep(anchor);
grow(above, 400); check("active keep is sole anchor correction, not a band delta", bcol.scrollTop, 900);
h.end(); above.attrs["data-max"] = ""; grow(above, 100);
check("maximized topic never band compensates", bcol.scrollTop, 900); delete above.attrs["data-max"];
// Keep and band callbacks for the SAME change must make only one assignment,
// regardless of delivery order; zero correction must not assign scrollTop.
[false, true].forEach(function (bandFirst) {
  var h = k.keep(anchor), sessionRO = ros[ros.length - 1], writes = countWrites(bcol);
  anchor.y += 80; above.h += 80; above.frames.push({ wbLanded: true });
  var entry = { target: above, borderBoxSize: [{ blockSize: above.h }] };
  if (bandFirst) { ro.cb([entry]); sessionRO.fire(); } else { sessionRO.fire(); ro.cb([entry]); }
  h.apply();
  check("band and keep deliver one write, bandFirst=" + bandFirst, writes.length, 1);
  h.end();
});
var unchanged = bcol.scrollTop;
above.connected = false; grow(above, 0);
check("disconnected topic unobserved without writing", [ro.obs.indexOf("above"), bcol.scrollTop], [-1, unchanged]);
above.connected = true; k.sweep(); // reconnecting alone does not add a subscription
// Pinned scroller, a pin list that fits in the board, and a standalone
// document each receive exactly their own height delta.
var pinned = watched(bpins, "pinned", bpins, 0, 200); bpins.scrollTop = 500;
grow(pinned, 200); grow(pinned, 260);
check("pinned compensation uses pinned scroller", [bpins.scrollTop, bcol.scrollTop], [560, unchanged]);
var innerPins = board.add(new El("innerPins")); innerPins.oy = "auto"; innerPins.scrollHeight = 100; innerPins.clientHeight = 200;
var inner = watched(innerPins, "inner", bcol, 0, 100);
grow(inner, 100); grow(inner, 150);
check("nonoverflowing pin list uses board scroller", [bcol.scrollTop, bpins.scrollTop], [unchanged + 50, 560]);
bcol.oy = "visible"; html.scrollTop = 1000;
var standalone = watched(board, "standalone", html, 100, 200);
grow(standalone, 200); resize(standalone, 673, true, true);
check("document receives one delta with contentRect fallback", html.scrollTop, 1473);
`)
}

func TestViewKitTopicWatchAndStickyUnderNode(t *testing.T) {
	runViewKitNode(t, `
var k = viewKit(win), a = topic(board, "a", bcol, 0); a.isTopic = true;
var outs = [], changes = [];
var one = k.watch(a, { onOut: function () { outs.push("one"); }, onChange: function (r) { changes.push(r.ratio); } });
var two = k.watch(a), wide = k.watch(a, { margin: "100% 0px" });
check("topic resize subscription deduplicated across subscribers/margins", [ros.length, ros[0].obs], [1, ["a"]]);
one.unwatch(); two.unwatch(); check("wide handle retains resize observation", ros[0].obs, ["a"]);
wide.unwatch(); check("final handle removes resize observation", ros[0].obs, []);
k.watch(a); k.watch(a, { margin: "400% 0px" });
check("reattachment observes once", ros[0].obs, ["a"]);
a.connected = false; k.sweep(); check("sweep removes final resize observation", ros[0].obs, []);
// A generic non-topic watch keeps its unmodified per-margin IO geometry.
var generic = topic(board, "generic", bcol, 0), genericOut = 0;
k.watch(generic, { onOut: function () { genericOut++; } });
check("generic watch adds no topic resize subscription", ros[0].obs, []);
var io = ios[0]; io.report(generic, 0); io.report(generic, 0.2); io.report(generic, 0); io.report(generic, 0);
check("generic onOut is transition-only", genericOut, 1);
var t = topic(board, "sticky", bcol, 0); t.isTopic = true; t.h = 40; t.host = board;
var head = new El("head"); head.top = 50; head.clientHeight = 40; head.position = "sticky"; board.heads = [head];
var seen = [], out = 0;
k.watch(t, { onChange: function (r) { seen.push(r.visible); }, onOut: function () { out++; } });
function report(ratio) { io.cb([{ target: t, intersectionRatio: ratio, boundingClientRect: t.getBoundingClientRect() }]); }
report(1); check("sticky-covered topic reports out", [k.seen(t).ratio, k.seen(t).visible], [0, false]);
t.y = 1; report(1); check("any positive partial below sticky is visible", k.seen(t).ratio, 1 / 40);
t.y = 0; docFire("scroll"); check("scroll refresh detects sticky crossing without IO threshold", [k.seen(t).visible, out], [false, 1]);
k.watch(t, { margin: "100% 0px" });
ios[1].cb([{ target: t, intersectionRatio: 1, boundingClientRect: t.getBoundingClientRect() }]);
check("wide mount margin retains raw visibility", [k.seen(t, "100% 0px").ratio, k.seen(t, "0px").ratio], [1, 0]);
`)
}

func TestViewKitMomentumAndCancellationUnderNode(t *testing.T) {
	runViewKitNode(t, `
var k = viewKit(win), a = topic(board, "a", bcol, 1000), ends = [];
bcol.scrollTop = 900;
var h = k.keep(a, { onEnd: function (reason) { ends.push(reason); } }), oldRO = ros[0];
bcol.scrollTop += 40; bcol.fire("scroll");
check("user ends keep", [k.keeping(bcol), ends], [null, ["user"]]);
var scroll = bcol.scrollTop; a.y += 80; oldRO.cb([]); h.apply();
check("late own RO and ended handle cannot revive", [k.keeping(bcol), bcol.scrollTop], [null, scroll]);
var fresh = k.keep(a); a.y += 60; fresh.apply();
check("new keep during momentum cannot write", bcol.scrollTop, scroll);
advance(119); fresh.apply(); check("less than 120ms remains quiet-gated", bcol.scrollTop, scroll);
advance(1); check("quiet timer delivers one correction", bcol.scrollTop, scroll + 60);
fresh.end();
// Bands use the same momentum gate without an active keep.
var t = topic(board, "band", bcol, 0); t.isTopic = true; t.h = 100; k.watch(t);
var ro = ros[ros.length - 1];
ro.cb([{ target: t, borderBoxSize: [{ blockSize: 100 }] }]);
bcol.scrollTop += 20; bcol.fire("scroll"); scroll = bcol.scrollTop;
t.frames = [{ wbLanded: true }]; t.h = 150;
ro.cb([{ target: t, borderBoxSize: [{ blockSize: 150 }] }]);
check("band writer does not interrupt momentum", bcol.scrollTop, scroll);
advance(119); check("band delta still deferred", bcol.scrollTop, scroll);
advance(1); check("band delta delivered once quiet", bcol.scrollTop, scroll + 50);
// A user-cancelled frame's delayed first height must not resurrect either
// compensation path, even after momentum has stopped.
var life = { cancelled: true }; t.frames = [{ wbLanded: true, wbKeep: life }]; t.h = 200;
ro.cb([{ target: t, borderBoxSize: [{ blockSize: 200 }] }]);
check("cancelled lifetime prevents band restart", [k.keeping(bcol), bcol.scrollTop, t.frames[0].wbLanded], [null, scroll + 50, false]);
// applyFrameHeights consumes wbKeep before RO delivers. The first-height
// marker must retain that lifetime even if cancellation follows consumption.
life = { cancelled: false }; t.frames = [{ wbLanded: life, wbKeep: false }];
life.cancelled = true; t.h = 250;
ro.cb([{ target: t, borderBoxSize: [{ blockSize: 250 }] }]);
advance(200);
check("consumed keep cannot escape through a deferred band correction", [k.keeping(bcol), bcol.scrollTop, t.frames[0].wbLanded], [null, scroll + 50, false]);
`)
}

func TestViewKitReanchorRestartsCapUnderNode(t *testing.T) {
	runViewKitNode(t, `
var k = viewKit(win), a = topic(board, "a", bcol, 1000), b = topic(board, "b", bcol, 2000), ends = [];
var h = k.keep(a, { onEnd: function (reason) { ends.push(reason); } }), ro = ros[0];
for (var i = 0; i < 10; i++) { advance(400); ro.fire(); }
var next = k.keep(b, { offset: 20 });
check("reanchor retains one session/observer", [next === h, ros.length, bcol.scrollTop], [true, 1, 1980]);
for (var i = 0; i < 12; i++) { advance(400); b.y += 1; ro.fire(); }
check("original cap no longer ends reanchored session", [k.keeping(bcol) === h, ends], [true, []]);
advance(200); check("cap is five seconds from reanchor", [k.keeping(bcol), ends], [null, ["cap"]]);
`)
}

// An idle native scroll precedes the first keep on this scroller. Tracking
// momentum only when a keep starts misses that event on an unseen scroller.
func TestViewKitIdleScrollBeforeFirstKeep(t *testing.T) {
	for _, watched := range []bool{true, false} {
		name, setup := "unseen", ""
		if watched {
			name, setup = "watched", "a.isTopic = true; k.watch(a);"
		}
		t.Run(name, func(t *testing.T) {
			runViewKitNode(t, `
var k = viewKit(win), a = topic(board, "idle", bcol, 1000);
`+setup+`
advance(1000); bcol.scrollTop = 600;
// Native scroll reaches document capture as well as the element listener.
docFire("scroll", bcol); bcol.fire("scroll");
var value = bcol.scrollTop, writes = [];
Object.defineProperty(bcol, "scrollTop", { get: function () { return value; }, set: function (v) { value = v; writes.push({ at: now, value: v }); } });
advance(20); var h = k.keep(a); a.y += 80; h.apply();
check("first keep returns a live handle during momentum", k.keeping(bcol) === h, true);
check("no correction twenty ms after native event", writes, []);
advance(99); h.apply(); check("no writer correction before last-event plus 120ms", writes, []);
advance(1); h.apply();
check("one correction after quiet, not a rejected keep", writes, [{ at: 1120, value: 680 }]);
h.end();
`)
		})
	}
}

// TestViewKitUnderNode runs stream.js's viewKit (the shared visibility source
// and keep-in-place helper on wbHistory) against the fake window: the
// nearest scroller (a scrolling column, the pinned column, else the
// document), the layout-term measure, the session's end rules (500 ms
// quiet, 5 s cap, a scroll it did not write), one session per scroller
// with re-anchoring, overflow-anchor during a session, and the watch
// bookkeeping (subscriptions per node, onOut on a ratio > 0 to 0 change
// only, sweep of removed nodes, one observer per margin, seen), and the
// scroll margin each observer takes where the browser has one (bands). The cases
// execute under node when it is installed.
func TestViewKitUnderNode(t *testing.T) {
	data, err := embeddedAsset("stream.js")
	if err != nil {
		t.Fatal(err)
	}
	kit := regexp.MustCompile(`(?s)\n  function viewKit\(win\) \{.*?\n  \}\n`).FindString(string(data))
	if kit == "" {
		t.Fatal("stream.js holds no viewKit")
	}
	if !strings.Contains(string(data), "watch: kit.watch, unwatch: kit.unwatch, sweep: kit.sweep, seen: kit.seen, keep: kit.keep, keeping: kit.keeping") {
		t.Fatal("wbHistory does not carry the kit's helpers")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; view kit cases not executed")
	}
	script := viewKitPrelude + kit + `
var k = viewKit(win), ends = [];
function onEnd(tag) { return function (r) { ends.push(tag + ":" + r); }; }

// --- nearest scroller ---
var a = topic(board, "a", bcol, 1000), p = topic(bpins, "p", bpins, 300), d = topic(plain, "d", html, 900), f = topic(fits, "f", html, 50);
[[a, bcol], [p, bpins], [d, html], [f, html]].forEach(function (c) {
  var h = k.keep(c[0]);
  check("scroller of " + c[0].name, h.scroller.name, c[1].name);
  h.end();
});
check("no session left", [k.keeping(bcol), k.keeping(bpins), k.keeping(html)], [null, null, null]);

// --- layout-term measure and apply ---
bcol.scrollTop = 900; a.ty = -40;
var h = k.keep(a, { onEnd: onEnd("a") });
check("keeping returns the session", k.keeping(bcol) === h, true);
check("scrolling column takes overflow-anchor none", bcol.style.overflowAnchor, "none");
a.ty = 0; a.y = 1300; h.apply();
check("apply keeps the anchor's layout offset (100), its slide not counted", bcol.scrollTop, 1200);
check("session observes the scroller's content", ros[ros.length - 1].obs, ["board"]);

// --- quiet: 500 ms after the last layout change ---
advance(400); a.y = 1350; ros[ros.length - 1].fire();
check("a layout change re-applies", bcol.scrollTop, 1250);
advance(400);
check("a layout change restarts the quiet window", k.keeping(bcol) === h, true);
advance(100);
check("500 ms with no layout change ends it", [k.keeping(bcol), ends], [null, ["a:quiet"]]);
check("overflow-anchor goes back", bcol.style.overflowAnchor, undefined);
check("an ended session's observer is off", ros[ros.length - 1].off, true);

// --- cap: 5 s whatever changes ---
ends = [];
h = k.keep(a, { onEnd: onEnd("a") });
for (var i = 0; i < 13; i++) { advance(400); ros[ros.length - 1].fire(); }
check("the cap ends a session that never quiets", ends, ["a:cap"]);

// --- user scroll ---
ends = [];
h = k.keep(a, { onEnd: onEnd("a") });
a.y = 1500; h.apply(); bcol.fire("scroll");
check("the session's own write is no user scroll", [k.keeping(bcol) === h, ends], [true, []]);
bcol.scrollTop += 80; bcol.fire("scroll");
check("a scroll the session did not write ends it", [k.keeping(bcol), ends], [null, ["a:user"]]);

// --- one session per scroller: a second keep re-anchors the first ---
ends = []; var nRO = ros.length;
var b = topic(board, "b", bcol, 2000), extra = board.add(new El("extra"));
var h1 = k.keep(a, { onEnd: onEnd("a") });
advance(400);
var h2 = k.keep(b, { offset: 20, observe: [extra], onEnd: onEnd("b") });
check("the second keep returns the running session", [h2 === h1, ros.length - nRO], [true, 1]);
check("its offset puts the new anchor there at once", bcol.scrollTop, 2000 - 20 - 0 + 0);
check("its observed nodes join the session", ros[ros.length - 1].obs, ["board", "extra"]);
bcol.fire("scroll");
check("neither call's write is a user scroll", k.keeping(bcol) === h1, true);
advance(400);
check("the quiet window restarted from the second call", k.keeping(bcol) === h1, true);
b.y = 2100; ros[ros.length - 1].fire();
check("the session holds the new anchor", bcol.scrollTop, 2100 - 20);
bcol.scrollTop = 10; bcol.fire("scroll");
check("an outside write still ends it, for both callers", ends, ["a:user", "b:user"]);

// --- the document scroller ---
ends = [];
html.scrollTop = 300;
h = k.keep(d, { onEnd: onEnd("d") });
check("document session", [h.scroller === html, html.style.overflowAnchor, ros[ros.length - 1].obs], [true, "none", ["body"]]);
d.y = 1100; h.apply();
check("document compensation", html.scrollTop, 500);
winFire("scroll");
check("own write on the document is no user scroll", k.keeping(html) === h, true);
html.scrollTop = 0; winFire("scroll");
check("a user scroll of the document ends it and restores anchoring", [ends, html.style.overflowAnchor], [["d:user"], undefined]);

// --- an anchor taken off the page ends the session ---
ends = [];
h = k.keep(a, { onEnd: onEnd("a") });
a.connected = false; h.apply();
check("a removed anchor ends the session", ends, ["a:ended"]);
a.connected = true;

// --- watch ---
var reports = [], outs = [];
var w1 = k.watch(a, { onChange: function (r) { reports.push("1:" + r.ratio + ":" + r.visible); }, onOut: function (r) { outs.push("1:" + r.node.name); } });
var io = ios[0];
check("one observer, root null, threshold 0", [ios.length, io.opt.root, io.opt.rootMargin, io.opt.threshold], [1, null, "0px", [0]]);
io.report(a, 0);
check("a first report of 0 is no onOut", [reports, outs], [["1:0:false"], []]);
var w2 = k.watch(a, { onOut: function (r) { outs.push("2:" + r.node.name); } });
check("a second subscription re-observes the node for its first report", io.log.slice(-3), ["observe:a", "unobserve:a", "observe:a"]);
io.report(a, 0.5);
io.report(a, 0);
check("both subscriptions see the node leave view, once", outs, ["1:a", "2:a"]);
io.report(a, 0);
check("no second onOut without coming back", outs.length, 2);
check("seen reads the last report", [k.seen(a).ratio, k.seen(a).visible, k.seen(a).node === a], [0, false, true]);
check("seen of an unwatched node", k.seen(b), null);
k.unwatch(w1);
io.report(a, 0.3);
check("an unwatched subscription hears nothing", reports.length, 4);
check("the node stays observed for the other one", io.obs.indexOf(a) >= 0, true);
w2.unwatch();
check("the last subscription leaving unobserves the node", io.obs.indexOf(a), -1);
var gone = topic(board, "gone", bcol, 0), kept = topic(board, "kept", bcol, 0), wide = 0;
k.watch(gone); k.watch(kept); k.watch(gone, { margin: "200px", onChange: function () { wide++; } });
check("one observer per margin", [ios.length, ios[1].opt.rootMargin], [2, "200px"]);
gone.connected = false; k.sweep();
check("sweep drops the removed node from every observer", [io.obs.map(function (n) { return n.name; }), ios[1].obs.length], [["kept"], 0]);
ios[1].report(gone, 1);
check("a swept subscription hears nothing", wide, 0);
// A subscription dropped by another one's callback in the same report
// hears nothing more.
var x = topic(board, "x", bcol, 0), heard = [], wy;
k.watch(x, { onChange: function () { heard.push("first"); wy.unwatch(); } });
wy = k.watch(x, { onChange: function () { heard.push("second"); } });
io.report(x, 1);
check("a subscription dropped mid-report is not called", heard, ["first"]);

// --- scroll margins ---
// A browser without scroll margins gets no bands; one with them gets each
// margin as both the root and the scroll margin, so a margin past the view
// reaches through an inner scroller's clip.
check("no scroll margin, no bands", [k.bands, "scrollMargin" in io.opt], [false, false]);
function SIO(cb, opt) { IO.call(this, cb, opt); }
SIO.prototype = Object.create(IO.prototype); SIO.prototype.scrollMargin = "";
win.IntersectionObserver = SIO;
var kb = viewKit(win), y = topic(board, "y", bcol, 0);
kb.watch(y, { margin: "100% 0px" });
var sio = ios[ios.length - 1];
check("scroll margins give bands", kb.bands, true);
check("the margin is both root and scroll margin", [sio.opt.root, sio.opt.rootMargin, sio.opt.scrollMargin], [null, "100% 0px", "100% 0px"]);
win.IntersectionObserver = IO;
process.stdout.write(bad.join("\n"));`
	out, err := nodeScript(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Errorf("view kit cases failed:\n%s", s)
	}
}
