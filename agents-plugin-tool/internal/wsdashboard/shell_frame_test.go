package wsdashboard

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// TestFramesOfOneSessionShareOneRender pins the render fan-out under the
// shell: two frames of one session (two shells, or a shell and the page
// standing alone) take one session render per change, and two shells' rail
// streams share one rail render when its visible content changes.
func TestFramesOfOneSessionShareOneRender(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: repeated real-time stream settling")
	}

	f := startStoredRailFixture(t)
	a := openStream(t, f.base+"/s/livesession/events?frame=1")
	b := openStream(t, f.base+"/s/livesession/events?frame=1")
	railA := openStream(t, f.base+railEventsRoute)
	railB := openStream(t, f.base+railEventsRoute)
	for _, s := range []<-chan sseEvent{a, b, railA, railB} {
		quiet(t, s)
	}
	renders, rails := f.d.stats.SessionRenders.Load(), f.d.stats.RailRenders.Load()
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), []wslive.RingEntry{
		{Kind: wslive.RingReply, Text: "shared rail change"},
	}); err != nil {
		t.Fatal(err)
	}
	f.change(t, "livesession", f.project, "shared change", 4)
	for _, s := range []<-chan sseEvent{a, b} {
		waitRegionHolding(t, s, regionBoard, "shared change")
	}
	for _, s := range []<-chan sseEvent{railA, railB} {
		waitRegionHolding(t, s, regionRail, "shared rail change")
	}
	time.Sleep(settle)
	if got := f.d.stats.SessionRenders.Load() - renders; got != 1 {
		t.Errorf("the change took %d session renders for two frames, want 1", got)
	}
	if got := f.d.stats.RailRenders.Load() - rails; got != 1 {
		t.Errorf("the change took %d rail renders for two shells, want 1", got)
	}
}

// shellGlueHarness is a minimal shell document for running dashboard.js's
// shell block under node: fake frames (load, src, postMessage, removal), a
// fake history and address, and the window listeners the block adds.
const shellGlueHarness = `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
var ORIGIN = "http://h:1";
var location = { origin: ORIGIN, pathname: "/s/a", hash: "", search: "?token=t", get href() { return ORIGIN + this.pathname + this.search + this.hash; } };
var pushed = [];
var history = { pushState: function (s, t, u) { pushed.push(u); var x = new URL(u, ORIGIN); location.pathname = x.pathname; location.hash = x.hash; location.search = ""; },
  replaceState: function (s, t, u) { var x = new URL(u, ORIGIN); location.pathname = x.pathname; location.hash = x.hash; } };
function hdNavigated() {}
var listeners = {};
var window = { addEventListener: function (t, fn) { (listeners[t] = listeners[t] || []).push(fn); }, top: null, parent: null };
window.top = window.parent = window;
function Frame(src) {
  var self = this;
  this.className = "sframe"; this.title = ""; this.removed = false; this.onload = []; this.got = []; this._src = src || "";
  this.classList = {
    add: function (c) { if (!self.classList.contains(c)) self.className += " " + c; },
    remove: function (c) { self.className = self.className.split(" ").filter(function (x) { return x !== c; }).join(" "); },
    contains: function (c) { return self.className.split(" ").indexOf(c) >= 0; }
  };
  this.saved = 0;
  this.contentWindow = { location: { hash: "", href: ORIGIN + this._src, replace: function (href) { if (!self.cancelLeave) self.pending = href; } }, wsSaveSessionDraft: function () { self.saved++; }, focus: function () {}, postMessage: function (m, o) { if (o === ORIGIN) self.got.push(m.wsShell + (m.wsShell === "shown" ? ":" + m.shown : "")); }, wsHoldsDraft: function () { return !!self.draft; } };
  this.contentDocument = { readyState: "loading" };
}
Object.defineProperty(Frame.prototype, "src", { get: function () { return this._src; }, set: function (v) { this._src = v; this.contentDocument.readyState = "loading"; } });
Frame.prototype.addEventListener = function (t, fn) { if (t === "load") this.onload.push(fn); };
Frame.prototype.load = function () { this.contentDocument.readyState = "complete"; this.contentWindow.location.href = this.pending || ORIGIN + this._src; this.pending = null; this.onload.forEach(function (fn) { fn(); }); };
Frame.prototype.remove = function () { this.removed = true; };
Frame.prototype.focus = function () {};
var first = new Frame("/s/a?frame=1");
first.className = "sframe on";
var top = { own: false, style: { setProperty: function (k, v) { top.style[k] = v; } }, offsetHeight: 40, classList: { toggle: function (c, on) { if (c === "sh-own") top.own = on; } }, addEventListener: function () {} };
var framesBox = { kids: [first], appendChild: function (f) { this.kids.push(f); } };
var doc = { title: "a - Werkschaft (alpha)",
  querySelector: function (sel) { return sel === "#frames > iframe" ? first : sel === ".dwrap > .top" ? top : null; },
  createElement: function () { return new Frame(); },
  addEventListener: function () {},
  dispatchEvent: function () {} };
function $(id) { return id === "frames" ? framesBox : null; }
var attrs = {};
var root = { setAttribute: function (k, v) { attrs[k] = v; }, removeAttribute: function (k) { delete attrs[k]; }, hasAttribute: function (k) { return k in attrs; }, style: { setProperty: function () {} } };
var compact = false;
var shell = true, framed = false, rid = "a", headHeld = null, log = [], layoutMode = "tabs", inputMode = "mod";
function region() { return null; }
function labelEditing() { return false; }
function labelEnd() {}
function swap(name, hash, html) { log.push("swap:" + name + ":" + html); }
function railMarks() { log.push("marks:" + rid); }
function railOpen() {}
function railShown() { return false; }
function railKey() { log.push("railKey"); }
function setTheme() {}
function from(win, m, origin) { listeners.message.forEach(function (fn) { fn({ source: win, origin: origin || ORIGIN, data: m }); }); }
function on() { return framesBox.kids.filter(function (f) { return f.classList.contains("on") && !f.removed; }).map(function (f) { return f.src; }); }
function live() { return framesBox.kids.filter(function (f) { return !f.removed; }).map(function (f) { return f.src.replace("?frame=1", ""); }); }
function frameOf(path) { return framesBox.kids.filter(function (f) { return f.src.indexOf(path + "?") === 0 && !f.removed; })[0]; }
function click(href, mods) {
  var e = { defaultPrevented: false, button: 0, preventDefault: function () { e.defaultPrevented = true; },
    target: { closest: function () { return { href: new URL(href, ORIGIN).href, target: "", hasAttribute: function () { return false; } }; } } };
  for (var k in mods || {}) e[k] = mods[k];
  listeners.click.forEach(function (fn) { fn(e); });
  return e.defaultPrevented;
}
`

// TestFramePageAndItsStreamShareOneRead pins the session-switch hand-off: a
// frame page request renders through the shared page and keeps it, so the
// stream the frame opens next sends its first frame from that read instead
// of reading the session again; a change after the page still re-renders.
func TestFramePageAndItsStreamShareOneRead(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: repeated real-time stream settling")
	}

	f := startPageFixture(t)
	reads, renders := f.src.readCount("livesession"), f.d.stats.SessionRenders.Load()
	if code, body := get(t, f.base+"/s/livesession?frame=1"); code != http.StatusOK || !strings.Contains(body, "live board text") {
		t.Fatalf("frame page = %d", code)
	}
	events := openStream(t, f.base+"/s/livesession/events?frame=1")
	if got := quiet(t, events); len(got) == 0 {
		t.Fatal("the stream sent no first frame")
	}
	if got := f.src.readCount("livesession") - reads; got != 1 {
		t.Errorf("page open plus stream subscribe read the session %d times, want 1", got)
	}
	if got := f.d.stats.SessionRenders.Load() - renders; got != 1 {
		t.Errorf("page open plus stream subscribe rendered %d times, want 1", got)
	}
	f.change(t, "livesession", f.project, "changed after the page", 4)
	waitRegionHolding(t, events, regionBoard, "changed after the page")
}
