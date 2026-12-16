//go:build browser

package wsdashboard

import "testing"

// TestDrawersUseFixedMaximum pins the shared read-only maximum for tracker
// store drawers, standalone viewport fallback, resize/display updates, and
// confirms retirement of the legacy top-pulled search drawer.
func TestDrawersUseFixedMaximum(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runTrackerNode(t, "drawer fixed maximum", drawerFixedMaxNode)
}

// Also runnable without Go: node testdata/drawer-height.test.cjs
// The standalone runner executes these fixtures without spawning child processes.
const drawerFixedMaxNode = `
var fs = require('fs'), vm = require('vm'), bad = [];
function read(name) { return require('./testdata/asset-source.cjs').readAssetSource('wsdashboard', name); }
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ': got ' + JSON.stringify(got) + ', want ' + JSON.stringify(want)); }
function funcs(src, names) {
  return names.map(function (name) {
    var re = new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n');
    var m = src.match(re);
    if (!m) throw new Error('missing function ' + name);
    return m[0];
  }).join('\n');
}
function el() {
  var cls = {};
  return { hidden: false, offsetHeight: 34, style: { props: {}, setProperty: function (k, v) { this.props[k] = v; } },
    classList: { toggle: function (k, on) { cls[k] = !!on; }, contains: function (k) { return !!cls[k]; } }, setAttribute: function () {} };
}
var dash = read('dashboard-drawer.js'), render = read('tracker-render.js'), mount = read('tracker-mount.js');
var headerBottom = 40, composerTop = 800, composerVisible = true;
var header = { getBoundingClientRect: function () { return { bottom: headerBottom }; } };
var composer = { getBoundingClientRect: function () { return { top: composerTop }; } };
var win = { innerHeight: 1000 }, ctx = {
  window: win, drheader: header,
  $: function (id) { return id === 'composer' ? composer : null; }, visible: function () { return composerVisible; }
};
vm.createContext(ctx);
vm.runInContext(funcs(dash, ['drHeaderBottom', 'drMax']), ctx);
var tkdrawer = el(), tkhandles = el(), tk = { window: win, O: { header: header, drawerHeight: ctx.drMax }, document: { hidden: false }, ui: { store: 'A', open: 'A', page: null },
  $: function (id) { return id === 'tkhandles' ? tkhandles : tkdrawer; } };
vm.createContext(tk);
var frames = [];
win.requestAnimationFrame = function (f) { frames.push(f); return frames.length; };
win.cancelAnimationFrame = function () {};
vm.runInContext(require('./testdata/asset-source.cjs').readAssetSource('wswhiteboard', 'layout-phase.js'), tk);
function flush() { frames.length = 0; win.wsLayoutScheduler.flush(); }
vm.runInContext(funcs(render, ['drawerHeightRead', 'applyDrawerHeight', 'scheduleDrawerHeight']), tk);
function allHeights(label, want) {
  check(label + ' drMax', ctx.drMax(), want);
  ['A', 'B'].forEach(function (store) { tk.ui.store = store; tk.scheduleDrawerHeight(); flush(); check(label + ' store ' + store, tkdrawer.style.props['--tkh'], want + 'px'); });
}
allHeights('composer clearance retains 40px', 720);
composerTop = 980;
allHeights('no vh cap', 900);
composerVisible = false;
allHeights('hidden composer uses viewport minus header', 960);
headerBottom = 100;
allHeights('header wraps', 900);
win.innerHeight = 700;
allHeights('viewport shrinks', 600);
composerVisible = true; composerTop = 125;
allHeights('no space never goes negative', 0);
composerTop = 650;
allHeights('composer reappears', 510);
delete tk.O.drawerHeight;
tk.scheduleDrawerHeight(); flush(); check('standalone full viewport below header', tkdrawer.style.props['--tkh'], '600px');
headerBottom = 800; tk.scheduleDrawerHeight(); flush(); check('standalone short viewport', tkdrawer.style.props['--tkh'], '0px');
headerBottom = -10; tk.scheduleDrawerHeight(); flush(); check('standalone negative header bottom', tkdrawer.style.props['--tkh'], '700px');

// Exercise the actual mount observers and their activity lease without a browser
// or a window resize.
var start = mount.indexOf('    var drawerObserver = null'), end = mount.indexOf('    // the store page route', start);
if (start < 0 || end < 0) throw new Error('missing tracker boundary observer');
var observers = [], measures = 0, placements = 0;
function noop() {}
tk.window.ResizeObserver = true; tk.document = { hidden: false, addEventListener: noop, removeEventListener: noop }; tk.ui.open = 'A';
win.addEventListener = win.removeEventListener = noop;
tk.O.drawerHeight = ctx.drMax; tk.O.drawerBoundary = composer; tk.O.header = header;
tk.tipFor = tk.HV = tk.MP = tk.MN = null; tk.WKF = { slot: null }; tk.trackerScroll = noop;
tk.ResizeObserver = function (fn) { this.fn = fn; this.watched = []; observers.push(this); };
tk.ResizeObserver.prototype.observe = function (n) { this.watched.push(n); };
tk.ResizeObserver.prototype.unobserve = function (n) { this.watched = this.watched.filter(function (x) { return x !== n; }); };
tk.ResizeObserver.prototype.disconnect = function () { this.watched = []; };
function deliver(target, w, h) { observers[1].fn([{ target: target, borderBoxSize: [{ inlineSize: w, blockSize: h }] }]); }
tk.requestAnimationFrame = function (fn) { frames.push(fn); return frames.length; };
tk.measure = function () { measures++; };
tk.wkFramePlace = function () { placements++; };
vm.runInContext(require('./testdata/asset-source.cjs').readAssetSource('wswhiteboard', 'activity-lease.js'), tk);
vm.runInContext('var trackerScrollLease = null, trackerDrawerLease = null, trackerWikiLease = null;' +
  funcs(mount, ['trackerSurfaceOpen', 'trackerActivity', 'installTrackerLeases']), tk);
vm.runInContext(mount.slice(start, end), tk);
check('handles observed alone; header and composer observed while the drawer shows',
  [observers[0].watched.length, observers[0].watched[0] === tkhandles, observers[1].watched[0] === header, observers[1].watched[1] === composer], [1, true, true, true]);
check('the open drawer wakes its lease with one measure', measures, 1);
flush(); measures = 0;
deliver(header, 800, 34); deliver(composer, 800, 200);
check('the attach delivery only records sizes', [frames.length, measures], [0, 0]);
headerBottom = 40; composerTop = 650;
deliver(header, 800, 40); deliver(header, 800, 41); check('observer coalesces callbacks outside delivery', [frames.length, measures], [1, 0]);
flush(); check('observer refits after header change', [tkdrawer.style.props['--tkh'], measures, placements], ['570px', 1, 1]);
deliver(header, 800, 41); check('an unchanged size queues nothing', frames.length, 0);
composerVisible = false; deliver(composer, 0, 0); flush();
check('observer refits after display none', tkdrawer.style.props['--tkh'], '660px');
composerVisible = true; composerTop = 600; deliver(composer, 800, 220); flush();
check('observer refits after composer resize/show', tkdrawer.style.props['--tkh'], '520px');
tk.ui.page = 'A'; composerTop = 500; deliver(composer, 800, 300); flush();
check('store page does not refit hidden drawer', tkdrawer.style.props['--tkh'], '520px');


// The handle row remains visible while its drawer is closed. Font/locale/zoom
// resizing must still update the host header's padding without another render.
tk.ui.page = null; tk.ui.open = null; tk.trackerActivity();
check('closed drawer detaches its header and composer observation', observers[1].watched.length, 0);
var lease = win.wsActivityLease.snapshot().owners.tracker;
check('closed tracker leases hold no listeners or observers', [lease.activeLeases, lease.listeners, lease.observers], [0, 0, 0]);
tk.document.documentElement = { style: { props: {}, setProperty: function (k, v) { this.props[k] = v; } } };
tk.lastTkhw = ''; tk.lastTktop = '';
tkhandles.getBoundingClientRect = function () { return { width: 160 }; };
vm.runInContext(funcs(render, ['measure']), tk);
observers[0].fn([]);
check('closed observer queues instead of measuring during delivery', tk.document.documentElement.style.props['--tkhw'], undefined);
flush();
check('closed handle observer measures the visible handle row', tk.document.documentElement.style.props['--tkhw'], '166px');

// Reopening reattaches the drawer observer and measures once; its attach report adds none.
measures = 0; tk.measure = function () { measures++; };
tk.ui.open = 'A'; tk.trackerActivity();
check('reopened drawer observes header and composer again', observers[1].watched.length, 2);
deliver(header, 800, 41); deliver(composer, 800, 260); flush();
check('reopening measures once', measures, 1);

function cssContract(src, selector, label) {
  var rules = src.replace(/\/\*[\s\S]*?\*\//g, '').match(/[^{}]+\{[^{}]*\}/g) || [];
  var rule = rules.filter(function (r) { return r.slice(0, r.indexOf('{')).split(',').some(function (s) { return s.trim() === selector; }); })[0] || '';
  check(label + ' hidden but measurable', /visibility:\s*hidden/.test(rule) && /pointer-events:\s*none/.test(rule) && !/display:\s*none/.test(rule), true);
}
var css = read('tracker.css'), dashboardCSS = read('dashboard-drawer.css');
cssContract(css, '.tk .tk-handle.open', 'active tracker opener');
check('retired top-pulled search drawer CSS is removed', /\.drawer\.open\.search|#shandle|#drfold|\.dr-search-handle/.test(dashboardCSS), false);
check('retired top-pulled search drawer JS is removed', /\bDR_SEARCH\b|\bsbody\b|\bshandle\b|\bdrfold\b/.test(dash), false);
check('tracker clip uses maximum directly', /\.tk\.tk-drawer\.open \.tk-dr-clip\s*\{\s*height:\s*var\(--tkh\)/.test(css), true);
check('tracker has no drawer drag CSS', /--tkext|\.tk-drawer\.drag/.test(css), false);
check('tracker no longer loads or writes a height or wires handle drags', /drawer\.height|ui\.drh|drDrag|drSetHeight|drClamp/.test(render + mount + read('tracker.js')), false);
var adapter = read('dashboard-tracker-palette.js');
check('dashboard passes read-only maximum and composer boundary', /drawerHeight:\s*drMax,\s*drawerBoundary:\s*\$\("composer"\)/.test(adapter), true);
process.stdout.write(bad.join('\n'));
if (bad.length) process.exitCode = 1;
`

// TestDrawerFoldButtons pins the tracker store handle fold buttons. Tracker
// fold buttons never show on the store page, and closing preserves the handle's
// signals.
func TestDrawerFoldButtons(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	handles := trackerJSBlock(t, "\n  var handleSig = null;", "\n  // The item window makes")
	toggle := trackerJSBlock(t, "\n  function collapse() {", "\n  // openItemWindow(storeId")
	runTrackerNode(t, "drawer fold buttons", `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ': got ' + JSON.stringify(got) + ', want ' + JSON.stringify(want)); }
function setTimeout(fn) { fn(); }
var window = { innerHeight: 1000 };
(function () {
  var nodes = {}, ui = { store: 'A', open: null, page: null }, calls = [];
  var document = {
    activeElement: null,
    dispatchEvent: function (e) { calls.push(e.type); },
    createElement: function () {
      var box = { html: '', children: [] };
      Object.defineProperty(box, 'innerHTML', {
        get: function () { return this.html; },
        set: function (v) {
          this.html = String(v);
          this.children = this.html ? [{ id: '', html: this.html, remove: function () {} }] : [];
        }
      });
      return box;
    }
  };
  function CustomEvent(type) { this.type = type; }
  function node(id) {
    if (!nodes[id]) nodes[id] = { id: id, hidden: false, innerHTML: '', attrs: {}, className: '', title: '', textContent: '',
      setAttribute: function (k, v) { this.attrs[k] = v; }, focus: function () { document.activeElement = this; },
      querySelectorAll: function () { return []; },
      insertBefore: function (n) { this.innerHTML += n.html || ''; return n; },
      appendChild: function (n) { this.innerHTML += n.html || ''; return n; },
      querySelector: function (s) { return s === '.ec-handles' || s === '#tkadd' ? null : node(id + ' ' + s); } };
    return nodes[id];
  }
  function $(id) { return id === 'tkhandles' || /^tk[hfb]/.test(id) ? node(id) : null; }
  function esc(s) { return String(s); }
  function attr(k, v) { return ' data-' + k + '="' + esc(v) + '"'; }
  function wsT(k) { return k; }
  function newKeys() { return ['unread']; }
  function storeTitle(st) { return st.name; }
  function syncNow(n) { calls.push('sync ' + n); }
  function bringUp() {}
  function keepItemDraft() {}
  var steal = null;
  function render() { renderHandles(); if (steal) steal.focus(); }
  var order = [], vss = {}, storeViews = new Map(), AD = { stores: function () { return ['A', 'B']; }, error: function () { return ''; } };
`+handles+toggle+`
  syncHandles();
  var row = $('tkhandles').innerHTML;
  if (!/<span class="tk-slot" data-tk-owned><button type="button" class="tk-fold" id="tkf-A" data-fold="A" [^>]*hidden>.*?<\/button><button class="tk-handle" id="tkh-A"/.test(row)) bad.push('store A has no fold button in its slot: ' + row);
  if (row.indexOf('aria-label="js.tk.handle.fold"') < 0) bad.push('the fold button has no label: ' + row);
  renderHandles();
  check('closed stores: no fold button', [$('tkf-A').hidden, $('tkf-B').hidden], [true, true]);
  openStore('A');
  check('store A open: its fold button only', [$('tkf-A').hidden, $('tkf-B').hidden], [false, true]);
  check('only the active store handle gets the hidden-open CSS class', [$('tkh-A').className, $('tkh-B').className], ['tk-handle on open', 'tk-handle']);
  ui.page = 'A'; renderHandles();
  check('the store page: no fold button', $('tkf-A').hidden, true);
  ui.page = null; renderHandles();
  foldStore('B');
  check('a fold click on a closed store does nothing', ui.open, 'A');
  document.activeElement = $('tkf-A');
  foldStore('A');
  check('the fold closes the drawer through the collapse', [ui.open, $('tkf-A').hidden, calls.indexOf('sync A') >= 0], [null, true, true]);
  check('focus goes to the store handle', document.activeElement.id, 'tkh-A');
  check('closed handle keeps selection, unread badge and expansion meaning', [$('tkh-A').className, $('tkh-A').attrs['aria-expanded'], $('tkh-A').querySelector('.tk-badge').hidden, $('tkh-A').querySelector('.tk-badge').textContent], ['tk-handle on', 'false', false, 1]);
  openStore('B');
  check('another store opens without hiding the selected closed opener', [$('tkh-A').className, $('tkh-B').className], ['tk-handle', 'tk-handle on open']);
  document.activeElement = $('tkh-A');
  openStore('A');
  check('a keyboard open focuses the store fold button, not the body', [ui.open, document.activeElement.id], ['A', 'tkf-A']);
  steal = node('other'); document.activeElement = $('tkh-B');
  openStore('B');
  check('a render that moves focus keeps it', [ui.open, document.activeElement.id], ['B', 'other']);
})();

process.stdout.write(bad.join("\n"));
`)
}
