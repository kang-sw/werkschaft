//go:build browser

package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// rangeHarness is the shared node scaffold for the range picker cases: a
// fake menu, capsule, and inputs, a recording adapter, and the real menu
// close, apply, and discard functions over them.
func rangeHarness(t *testing.T) string {
	t.Helper()
	fns := ""
	for _, f := range []struct {
		open string
		one  bool
	}{
		{`function monAdd\(m, n\)`, true}, {`function rangeBad\(r\)`, true}, {`function rangeOf\(m\)`, false}, {`function rangeFit\(r\)`, false},
		{`function rangeAct\(k, a\)`, false}, {`function rangeInput\(t\)`, false}, {`function rangeClamp\(r, side, day\)`, false}, {`function rangeSet\(r, side, day\)`, false}, {`function rangeEdge\(r, side, dir\)`, false},
		{`function rangePending\(m\)`, false}, {`function rangeRefused\(\)`, false}, {`function menuApplyClose\(refocus\)`, false},
		{`function menuDiscard\(\)`, false}, {`function menuHas\(t\)`, true}, {`function capOn\(\)`, true}, {`function menuOutside\(e, t\)`, false},
		{`function menuFocusOut\(e\)`, false}, {`function closeMenu\(refocus, quiet\)`, false}, {`function menuBack\(\)`, false}, {`function openMenu\(o, anchor, pt\)`, false},
		{`function wrote\(results\)`, false}, {`function commit\(events, then, prep, fail\)`, false}, {`function menuKey\(e\)`, false}, {`function nd\(\)`, true},
		{`function labelOf\(id\)`, true}, {`function labelsOver\(cur, set\)`, false}, {`function labelFlip\(set, cur, lid\)`, false}, {`function sameLabels\(a, b\)`, false},
		{`function labelPending\(m\)`, false}, {`var LPEND = \{\};`, true}, {`function labelBase\(it\)`, true}, {`function labelWrite\(ev, then\)`, false}, {`function labelPicks\(from, to\)`, false},
	} {
		fns += trackerFn(t, f.open, f.one)
	}
	return trackerCheckJS + `
var VS = { now: '2026-11-13T09:00:00Z', labels: [{ id: 'L1' }, { id: 'L2' }],
  items: { i1: { id: 'i1', title: 'T', start: '', due: '2026-11-19', labels: ['L1'] }, i2: { id: 'i2', title: 'U', due: '', labels: [] } } };
var ui = { store: 's1', nrow: {}, ned: null }, MN = null, editor = true, sent = [], toasts = [], refuse = null, draws = 0, drawn = [], renders = 0;
function canEdit() { return editor; }
function today() { return String(VS.now).slice(0, 10); }
function wsT(k) { return k; }
function esc(s) { return s; }
function toast(m) { toasts.push(m); }
function render() { renders++; }
function rangeDraw() { draws++; }
function drawMenu() { drawn.push(MN.step); }
function placeMenu() {}
function hideTip() {}
function labelStepRedraw() {}
function returnSel() { return '#opener'; }
function closeDialog() {}
// Closed-surface activity leases (tracker-mount.js) are not under test here.
function trackerActivity() {}
var AD = { dispatch: function (store, ev, cb) { sent.push(ev.map(function (e) { return [e.type, e.payload]; })); cb(refuse ? { ok: false, error: refuse } : { ok: true, results: [] }); } };
// fake DOM: a node is inside the menu or the capsule when it says so
function node(o) {
  o = o || {};
  var n = { id: o.id || '', inMenu: !!o.inMenu, inCap: !!o.inCap, attrs: o.attrs || {}, value: o.value || '', type: o.type || '', focused: 0, offsetParent: {}, disabled: false,
    focus: function () { this.focused++; focusedEl = this; }, getAttribute: function (k) { return k in this.attrs ? this.attrs[k] : null; },
    hasAttribute: function (k) { return k in this.attrs; }, setAttribute: function (k, v) { this.attrs[k] = v; }, removeAttribute: function (k) { delete this.attrs[k]; },
    matches: function (q) { return !!o.field && /input/.test(q); }, closest: function (q) { return (/#tkmenu/.test(q) && this.inMenu) || (/#tkcap/.test(q) && this.inCap) ? this : null; },
    contains: function (x) { return x === this; }, getBoundingClientRect: function () { return { left: 0, top: 0, right: 10, bottom: 10, width: 10, height: 10 }; }, classList: { contains: function () { return false; }, add: function () {}, remove: function () {}, toggle: function () {} } };
  return n;
}
var focusedEl = null, menuCtl = [node({ inMenu: true }), node({ inMenu: true })];
var els = { tkmenu: node({ id: 'tkmenu' }), tkcap: node({ id: 'tkcap', inCap: true }), tkwin: node({ id: 'tkwin' }),
  tkrs: node({ id: 'tkrs', inMenu: true, field: true, type: 'date', attrs: { 'data-rin': 's' } }), tkrd: node({ id: 'tkrd', inMenu: true, field: true, type: 'date', attrs: { 'data-rin': 'd' } }) };
els.tkmenu.contains = function (x) { return !!x && !!x.inMenu; };
els.tkmenu.querySelectorAll = function (q) { return /data-mi/.test(q) && !/button/.test(q) ? [] : menuCtl.concat([els.tkrs, els.tkrd]); };
els.tkcap.contains = function (x) { return !!x && !!x.inCap; };
function $(id) { return els[id] || null; }
var document = { body: { classList: { add: function () {}, remove: function () {} } }, querySelector: function () { return opener; } };
var opener = node({ id: 'opener', attrs: { 'aria-haspopup': 'menu' } }); opener.isConnected = true; opener.matches = function () { return true; };
var CSS = { escape: function (s) { return s; } };
function ev(o) { var e = { prevented: 0, stopped: 0, preventDefault: function () { this.prevented++; }, stopPropagation: function () { this.stopped++; } }; Object.keys(o || {}).forEach(function (k) { e[k] = o[k]; }); return e; }
// the item menu's due step on item id: opened from the main menu (from 'main') or from a row badge (from null)
function picker(id, from) { MN = { kind: 'item', item: id, step: 'due', from: from || null, backEl: opener, back: '#opener', q: '' }; rangeOf(MN); sent = []; toasts = []; draws = 0; drawn = []; return MN.rg; }
// a chip's picker over the new row's draft
function chipPicker(n) { ui.nrow.s1 = n; MN = { kind: 'new', ed: false, step: 'due', from: null, backEl: opener, back: '#opener', q: '' }; rangeOf(MN); sent = []; renders = 0; return MN.rg; }
` + fns
}

// TestTrackerRangePickerAppliesOnClose pins the range picker's close
// semantics (tracker.js closeMenu, menuApplyClose, menuDiscard, menuOutside,
// menuFocusOut, menuKey): every close applies the pick once, as one item.edit
// carrying only the ends that changed (never an unchanged due beside a
// changed start), or into a row's draft; Esc and the discard capsule drop it
// and write nothing; an inverted pair is refused by every close that can stay
// open (the picker stays, focus goes to the offending input, the click that
// tried is spent) and dropped by one that cannot (resize, scroll, stale); a
// gone item or edit right writes nothing; a late write keeps the picker open.
func TestTrackerRangePickerAppliesOnClose(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runTrackerCases(t, "range picker close", rangeHarness(t)+`
var r = picker('i1');
check('the picker opens on the item\'s ends, one panel on the due\'s month', [r.s, r.d, r.lm, r.rm, r.err], ['', '2026-11-19', '2026-11', null, false]);
check('closing with nothing changed writes nothing', [closeMenu(false), sent, MN], [undefined, [], null]);

// a changed start alone: one item.edit with start only
r = picker('i1'); r.s = '2026-11-10';
check('an outside click applies once and is not spent', [menuOutside(ev(), node()), sent], [false, [[['item.edit', { item: 'i1', start: '2026-11-10' }]]]]);
check('the menu closed', MN, null);
r = picker('i1'); r.s = '2026-11-10'; r.d = '2026-11-21';
var e1 = ev({ key: 'Enter', target: els.tkrd });
menuKey(e1);
check('Enter in an input applies both ends in one item.edit', [sent, MN, e1.prevented], [[[['item.edit', { item: 'i1', start: '2026-11-10', due: '2026-11-21' }]]], null, 1]);
r = picker('i1'); r.d = '';
menuFocusOut({ relatedTarget: node() });
check('focus leaving for outside applies, a cleared due as null', [sent, MN], [[[['item.edit', { item: 'i1', due: null }]]], null]);
r = picker('i1'); r.s = '2026-11-02';
closeMenu(false);
check('a resize or scroll close (closeMenu) applies a valid pick once', sent, [[['item.edit', { item: 'i1', start: '2026-11-02' }]]]);

// an end another viewer wrote while the picker was open, which the user left alone, is kept
r = picker('i1'); r.s = '2026-11-05'; VS.items.i1.due = '2026-11-25';
closeMenu(false);
check('an untouched due another viewer moved is not written back', sent, [[['item.edit', { item: 'i1', start: '2026-11-05' }]]]);
VS.items.i1.due = '2026-11-19';
r = picker('i1'); r.s = '2026-11-05'; VS.items.i1.start = '2026-11-05';
closeMenu(false);
check('an end picked to what the item already holds is no write', sent, []);
VS.items.i1.start = '';

// Esc and the capsule discard
r = picker('i1'); r.s = '2026-11-10';
var e2 = ev({ key: 'Escape', target: els.tkrs });
menuKey(e2);
check('Esc discards: no write, the menu closes, the key stops there', [sent, MN, e2.stopped], [[], null, 1]);
r = picker('i1', 'main'); r.s = '2026-11-10';
menuKey(ev({ key: 'Escape', target: els.tkcap }));
check('Esc on the capsule of a sub-step: no write, back to the main step', [sent, MN && MN.step, MN && MN.rg, drawn], [[], 'main', null, ['main']]);
r = picker('i1'); r.s = '2026-11-10';
menuDiscard();
check('the capsule discards: no write, the menu closes', [sent, MN], [[], null]);

// the gone item and the gone edit right
r = picker('i1'); r.s = '2026-11-10'; editor = false;
closeMenu(false);
check('without the edit right nothing is written', sent, []);
editor = true;
r = picker('i1'); r.s = '2026-11-10'; var keep = VS.items.i1; delete VS.items.i1;
closeMenu(false);
check('a gone item writes nothing', sent, []);
VS.items.i1 = keep;

// an inverted pick is refused by the closes that can stay open
r = picker('i1'); r.s = '2026-11-25'; r.last = 's'; r.err = rangeBad(r); els.tkrs.focused = 0;
var e3 = ev();
check('an outside click is refused and spent', [menuOutside(e3, node()), e3.prevented, sent, MN && MN.step, r.err, els.tkrs.focused], [true, 1, [], 'due', true, 1]);
var chip = node({ attrs: { 'data-act': 'nchip' } });
check('a click on another item\'s chip is spent, the pick kept', [menuOutside(ev(), chip), MN.rg.s, sent], [true, '2026-11-25', []]);
menuKey(ev({ key: 'Enter', target: els.tkrs }));
check('Enter is refused', [MN && MN.step, sent], ['due', []]);
menuFocusOut({ relatedTarget: node() });
check('focus loss is refused and focus goes back to the input', [MN && MN.step, sent, focusedEl === els.tkrs], ['due', [], true]);
closeMenu(false);
check('a close that cannot stay open drops the inverted pick unwritten', [MN, sent], [null, []]);
VS.items.i1.start = '2026-11-25';
r = picker('i1');
check('a folded inverted pair opens with the error', [r.err, r.lm, r.rm], [true, '2026-11', null]);
check('closing it without a fix is refused', [menuApplyClose(false), MN && MN.step], [false, 'due']);
menuDiscard();
check('Esc or the capsule leave it unwritten', [MN, sent], [null, []]);
VS.items.i1.start = '';

// the back row of the sub-step and ArrowLeft on a non-field control
r = picker('i1', 'main'); r.s = '2026-11-10';
var back = node({ inMenu: true });
menuKey(ev({ key: 'ArrowLeft', target: back }));
check('ArrowLeft applies a valid pick; the written batch closes the item menu', [sent, MN], [[[['item.edit', { item: 'i1', start: '2026-11-10' }]]], null]);
r = picker('i1', 'main'); r.s = '2026-11-25'; r.last = 's';
menuKey(ev({ key: 'ArrowLeft', target: back }));
check('ArrowLeft on an inverted pick is refused', [sent, MN && MN.step, r.err], [[], 'due', true]);
r.s = ''; r.err = false;
menuBack();
check('the back row with nothing changed steps back to the main menu', [sent, MN.step, drawn], [[], 'main', ['main']]);
refuse = 'start 2026-11-21 is after due 2026-11-19';
r = picker('i1', 'main'); r.s = '2026-11-21'; r.d0 = r.d = '2026-11-30'; VS.items.i1.due = '2026-11-30';
menuBack();
check('a refused back-row write toasts and keeps the picker', [toasts, MN && MN.step, MN && MN.rsent], [['start 2026-11-21 is after due 2026-11-19'], 'due', false]);
refuse = null; VS.items.i1.due = '2026-11-19'; MN = null;

// paging and the capsule are inside: they apply nothing
r = picker('i1'); r.s = '2026-11-10';
rangeAct('m-rpage', node({ attrs: { 'data-side': 'l', 'data-dir': '1' } }));
check('a month arrow pages the panel and writes nothing', [r.lm, sent, MN && MN.step], ['2026-12', [], 'due']);
menuFocusOut({ relatedTarget: null });
check('a redraw that drops focus is not a focus loss', [MN && MN.step, sent], ['due', []]);
menuFocusOut({ relatedTarget: els.tkrd });
check('focus moving to an input stays inside', MN && MN.step, 'due');
menuFocusOut({ relatedTarget: els.tkcap });
check('tabbing to the capsule applies nothing', [MN && MN.step, sent], ['due', []]);
check('a click on the capsule is not an outside click', [menuOutside(ev(), els.tkcap), MN && MN.step, sent], [false, 'due', []]);
var e4 = ev({ key: 'Tab', target: els.tkcap });
menuKey(e4);
check('Tab from the capsule cycles back into the menu and applies nothing', [focusedEl === menuCtl[0], e4.prevented, MN && MN.step, sent], [true, 1, 'due', []]);
var e5 = ev({ key: 'Tab', target: els.tkrd });
els.tkcap.hidden = false; menuKey(e5);
check('Tab from the last control reaches the capsule', focusedEl === els.tkcap, true);

// a late write (a label write from an earlier close landing) keeps the range picker open
wrote([]);
check('a written batch does not close the range picker mid-pick', [MN && MN.step, MN && MN.rg.s], ['due', '2026-11-10']);
MN = null;

// a menu opened over the picker applies it first, or is refused
r = picker('i1'); r.s = '2026-11-10';
openMenu({ kind: 'item', item: 'i2', step: 'main' }, opener);
check('a menu opened over the picker applies the pick first', [sent, MN.item], [[[['item.edit', { item: 'i1', start: '2026-11-10' }]]], 'i2']);
r = picker('i1'); r.s = '2026-11-25'; r.last = 's';
openMenu({ kind: 'item', item: 'i2', step: 'main' }, opener);
check('an inverted pick keeps the picker over a menu opened over it', [MN.item, MN.rg.s, sent], ['i1', '2026-11-25', []]);
MN = null;

// the row's draft: a close changes only the draft (the write rides the row's save)
var n = { val: 'x', kind: 'task', who: ['me'], start: '', due: '2026-11-19', labels: [] };
r = chipPicker(n); r.s = '2026-11-10';
closeMenu(false);
check('a chip picker\'s close sets the draft and writes nothing', [n.start, n.due, sent, renders, MN], ['2026-11-10', '2026-11-19', [], 1, null]);
r = chipPicker(n); r.d = '';
menuOutside(ev(), node());
check('an outside click applies a cleared due to the draft', [n.start, n.due, sent], ['2026-11-10', '', []]);
r = chipPicker(n); r.d = '2026-11-12'; r.s = '2026-11-20'; r.last = 's';
check('an inverted draft pick is refused', [menuApplyClose(false), MN && MN.step, n.start], [false, 'due', '2026-11-10']);
menuKey(ev({ key: 'Escape', target: els.tkrd }));
check('Esc leaves the draft as it was', [n.start, n.due, MN], ['2026-11-10', '', null]);
r = chipPicker(n); r.s = '2026-11-01';
closeMenu(false, true);
check('a close from inside a render applies to the draft without rendering again', [n.start, renders], ['2026-11-01', 0]);
done();
`)
	click := trackerBlock(t, `document\.addEventListener\('click', function \(e\) \{`, `\n    document\.addEventListener\('submit'`)
	if !strings.Contains(click, "if (menuOutside(e, t)) return;") {
		t.Error("the document click handler does not route outside clicks through menuOutside")
	}
	keys := trackerBlock(t, `lastInput = 'key';`, `\n      // Shift\+F10`)
	if !strings.Contains(keys, "if (MN && menuHas(t)) { menuKey(e); return; }") {
		t.Error("keys on the capsule are not routed to menuKey")
	}
	listen := trackerFn(t, `function listen\(\)`, false)
	resize := regexp.MustCompile(`(?s)window\.addEventListener\('resize', function \(\) \{.*?\n    \}\);`).FindString(listen)
	if !strings.Contains(resize, "if (MN) closeMenu(false);") {
		t.Error("a resize no longer closes the capsule menu")
	}
	for _, want := range []string{
		"$('tkmenu').addEventListener('focusout', menuFocusOut);",
		"$('tkcap').addEventListener('focusout', menuFocusOut);",
		"$('tkcap').addEventListener('click', function (e) { e.preventDefault(); e.stopPropagation(); menuDiscard(); });",
		"$('tkcap').addEventListener('mousedown', function (e) { e.preventDefault(); });",
	} {
		if !strings.Contains(listen, want) {
			t.Errorf("listen lacks %q", want)
		}
	}
}

// TestTrackerRangeDrawFollowsDrag pins that a drag or a clear redraws a
// focused input too (tracker.js rangeDraw): only the input being typed in
// (rangeInput's source) keeps its own text, so the field the picker opened
// focused never shows a stale end after a handle drag.
