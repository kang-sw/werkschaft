package wsdashboard

import (
	"strings"
	"testing"
)

func TestTrackerRangeDrawFollowsDrag(t *testing.T) {
	if !strings.Contains(trackerFn(t, `function rangeDraw\(src\)`, false), "if (i !== src && i.value !== r[side]) i.value = r[side];") {
		t.Error("rangeDraw no longer updates every input but the typing source")
	}
	if !strings.Contains(trackerFn(t, `function rangeInput\(t\)`, false), "rangeFit(r); rangeDraw(t);") {
		t.Error("rangeInput no longer passes its own input as the redraw source")
	}
	if !strings.Contains(trackerFn(t, `function closeMenu\(refocus, quiet\)`, false), "if (m.rg && m.rg.drag) clearInterval(m.rg.drag.tm);") {
		t.Error("a menu closed mid-drag no longer stops the drag's edge timer")
	}
}

// TestTrackerPickerPressKeepsFocus pins that a press on a non-control part
// of a capsule picker (a day cell, a header) keeps focus where it was
// (tracker.js rangeDown), so Esc and Tab still reach menuKey; a press on a
// control, or on another menu, takes focus as usual.
func TestTrackerPickerPressKeepsFocus(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runTrackerCases(t, "picker press focus", trackerCheckJS+`
var MN = null, draws = 0;
function rangeDraw() { draws++; }
function rangeFit() {}
function rangeTick() {}
var RG_EDGE_MS = 450;
function $() { return { setPointerCapture: function () {} }; }
`+trackerFn(t, `function capOn\(\)`, true)+trackerFn(t, `function dayNum\(d\)`, true)+trackerFn(t, `function rangeBad\(r\)`, true)+
		trackerFn(t, `function rangeClamp\(r, side, day\)`, false)+trackerFn(t, `function rangeClickEnd\(r, day, pane\)`, false)+trackerFn(t, `function rangeClick\(r, day, pane\)`, false)+trackerFn(t, `function rangeDown\(e\)`, false)+`
function press(target) { var e = { button: 0, prevented: 0, target: target, preventDefault: function () { this.prevented++; } }; rangeDown(e); return e.prevented; }
function el(ctl, day) { return { closest: function (q) { if (/data-rh/.test(q)) return null; if (/data-day/.test(q)) return day ? this : null; return ctl ? this : null; }, getAttribute: function () { return '2026-11-12'; } }; }
MN = { kind: 'item', step: 'due', rg: { s: '2026-11-10', d: '2026-11-19' } };
check('a day cell press keeps focus', press(el(false, true)), 1);
check('a press on an input or button takes focus', press(el(true, false)), 0);
MN = { kind: 'item', step: 'labels' };
check('the label picker keeps focus on its text too', press(el(false, false)), 1);
MN = { kind: 'item', step: 'main' };
check('other menus are left alone', press(el(false, false)), 0);
done();
`)
}

// TestTrackerRangePickerClick pins a plain click on a day (tracker.js
// rangeDown, rangeClick, rangeClickEnd): two panels on different months, the
// left sets the start and the right the due, clamped at the other end like a
// drag; one panel or both on one month, the nearer end moves (the due on a
// tie, an end's own day a no-op), and with one end set a day on or after the
// start sets the due, a day before it moves the start, mirrored for a lone
// due; neither end set, the due; every click refits the panels and
// recomputes the error and never inverts the pair; a press on a handle
// still starts a drag.
func TestTrackerRangePickerClick(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runTrackerCases(t, "range picker click", trackerCheckJS+`
var MN = null, draws = 0;
function rangeDraw() { draws++; }
function rangeTick() {}
function today() { return '2026-11-13'; }
var RG_EDGE_MS = 450;
function $() { return { setPointerCapture: function () {} }; }
`+trackerFn(t, `function capOn\(\)`, true)+trackerFn(t, `function dayNum\(d\)`, true)+trackerFn(t, `function monAdd\(m, n\)`, true)+trackerFn(t, `function rangeBad\(r\)`, true)+trackerFn(t, `function rangeFit\(r\)`, false)+
		trackerFn(t, `function rangeClamp\(r, side, day\)`, false)+trackerFn(t, `function rangeClickEnd\(r, day, pane\)`, false)+trackerFn(t, `function rangeClick\(r, day, pane\)`, false)+trackerFn(t, `function rangeDown\(e\)`, false)+`
// a day cell in pane 'l' or 'r' (null: a cell with no pane); h: a press on a handle instead
function cell(day, pane, h) { var pn = pane ? { getAttribute: function () { return pane; } } : null;
  return { closest: function (q) { if (/data-rh/.test(q)) return h ? { getAttribute: function () { return h; } } : null; if (/data-day/.test(q)) return this; if (/data-rgg/.test(q)) return pn; return null; }, getAttribute: function () { return day; } }; }
// open a picker on ends s, d (panels as rangeFit places them) and click day in pane; panes: [lm, rm] to page them first
function click(s, d, day, pane, panes) {
  var r = { s: s, d: d, s0: s, d0: d, lm: null, rm: null, err: false, last: 's', drag: null };
  rangeFit(r); if (panes) { r.lm = panes[0]; r.rm = panes[1]; }
  MN = { kind: 'item', step: 'due', rg: r }; draws = 0;
  rangeDown({ button: 0, target: cell(day, pane), preventDefault: function () {} });
  return r;
}
function ends(r) { return [r.s, r.d]; }
// rule 1: two panels on different months, the left sets the start, the right the due
var r = click('2026-11-10', '2027-03-05', '2026-11-02', 'l');
check('left panel: the start, the panels refit, redrawn', [ends(r), r.last, r.lm, r.rm, draws], [['2026-11-02', '2027-03-05'], 's', '2026-11', '2027-03', 1]);
r = click('2026-11-10', '2027-03-05', '2027-03-20', 'r');
check('right panel: the due', [ends(r), r.last], [['2026-11-10', '2027-03-20'], 'd']);
r = click('2026-11-10', '2027-03-05', '2027-05-09', 'r', ['2026-11', '2027-05']);
check('the right panel paged away from the due still sets it, the panels refit onto it', [ends(r), r.lm, r.rm], [['2026-11-10', '2027-05-09'], '2026-11', '2027-05']);
r = click('2026-11-10', '2027-03-05', '2026-09-14', 'l', ['2026-09', '2027-03']);
check('the left panel paged away from the start sets it', [ends(r), r.lm], [['2026-09-14', '2027-03-05'], '2026-09']);
r = click('2026-11-10', '2027-03-05', '2027-03-05', 'r');
check('a click on the due\'s own day in the right panel: no change', [ends(r), draws], [['2026-11-10', '2027-03-05'], 0]);
r = click('2026-11-10', '2027-03-05', '2027-01-04', 'l', ['2027-01', '2027-03']);
check('left click past the due clamps the start at it, never inverted', [ends(r), r.err], [['2027-01-04', '2027-03-05'], false]);
r = click('2026-11-10', '2027-03-05', '2027-06-01', 'l', ['2027-06', '2027-03']);
check('a left click past the due (panels crossed) clamps at the due', [ends(r), r.err], [['2027-03-05', '2027-03-05'], false]);
r = click('2026-11-10', '2027-03-05', '2026-10-01', 'r', ['2026-11', '2026-10']);
check('a right click before the start clamps the due at it', [ends(r), r.err], [['2026-11-10', '2026-11-10'], false]);

// rule 2: one panel, both set: the nearer end; a month showing an end moves one too
r = click('2026-11-10', '2026-11-19', '2026-11-12', null);
check('one panel: nearer the start moves the start', [ends(r), r.last], [['2026-11-12', '2026-11-19'], 's']);
r = click('2026-11-10', '2026-11-19', '2026-11-17', null);
check('nearer the due moves the due', [ends(r), r.last], [['2026-11-10', '2026-11-17'], 'd']);
r = click('2026-11-10', '2026-11-20', '2026-11-15', null);
check('a tie moves the due', [ends(r), r.last], [['2026-11-10', '2026-11-15'], 'd']);
r = click('2026-11-10', '2026-11-19', '2026-11-03', null);
check('before both: the start', ends(r), ['2026-11-03', '2026-11-19']);
r = click('2026-11-10', '2026-11-19', '2026-11-28', null);
check('after both: the due', ends(r), ['2026-11-10', '2026-11-28']);
r = click('2026-11-10', '2026-11-19', '2026-11-10', null);
check('an end\'s own day: no change', [ends(r), draws], [['2026-11-10', '2026-11-19'], 0]);
r = click('2026-11-10', '2026-11-19', '2026-11-19', null);
check('the due\'s own day: no change', [ends(r), draws], [['2026-11-10', '2026-11-19'], 0]);
r = click('2026-11-10', '2026-11-19', '2026-11-12', 'l');
check('a click in the one panel (pane l) takes the nearer rule, not the left rule', ends(r), ['2026-11-12', '2026-11-19']);
r = click('2026-11-10', '2026-11-19', '2027-02-03', null, ['2027-02', null]);
check('a month showing neither end: the nearer one (the due)', [ends(r), r.lm, r.rm], [['2026-11-10', '2027-02-03'], '2026-11', '2027-02']);
r = click('2026-11-10', '2026-11-19', '2026-08-03', null, ['2026-08', null]);
check('a month before both: the start', [ends(r), r.lm, r.rm], [['2026-08-03', '2026-11-19'], '2026-08', '2026-11']);
// the same month in both panels is as ambiguous as one panel
r = click('2026-10-10', '2026-11-19', '2026-11-02', 'l', ['2026-11', '2026-11']);
check('both panels on one month, left: the nearer end', ends(r), ['2026-10-10', '2026-11-02']);
r = click('2026-10-10', '2026-11-19', '2026-11-02', 'r', ['2026-11', '2026-11']);
check('both panels on one month, right: the same', ends(r), ['2026-10-10', '2026-11-02']);
r = click('2026-10-10', '2027-03-19', '2027-01-20', 'l', ['2027-01', '2027-01']);
check('both panels on a month with neither end: the nearer (the due)', ends(r), ['2026-10-10', '2027-01-20']);
r = click('2026-10-10', '2027-03-19', '2026-12-20', 'r', ['2026-12', '2026-12']);
check('both panels on a month nearer the start: the start', ends(r), ['2026-12-20', '2027-03-19']);

// rule 2 with one end set: never inverts
r = click('2026-11-10', '', '2026-11-15', null);
check('start only, a day after: the due', [ends(r), r.last], [['2026-11-10', '2026-11-15'], 'd']);
r = click('2026-11-10', '', '2026-11-03', null);
check('start only, a day before: moves the start', ends(r), ['2026-11-03', '']);
r = click('2026-11-10', '', '2027-01-03', null, ['2027-01', null]);
check('start only, paged to a later month: the due, the panels refit', [ends(r), r.lm, r.rm], [['2026-11-10', '2027-01-03'], '2026-11', '2027-01']);
r = click('', '2026-11-19', '2026-11-12', null);
check('due only, a day before: the start', [ends(r), r.last], [['2026-11-12', '2026-11-19'], 's']);
r = click('', '2026-11-19', '2026-11-25', null);
check('due only, a day after: moves the due', ends(r), ['', '2026-11-25']);
r = click('', '2026-11-19', '2026-11-19', null);
check('due only, its own day: the start (on or before the due)', ends(r), ['2026-11-19', '2026-11-19']);

// neither end set: the due
r = click('', '', '2026-11-12', null);
check('neither set: the due, one panel on its month', [ends(r), r.last, r.lm, r.rm, r.err], [['', '2026-11-12'], 'd', '2026-11', null, false]);

// the error state recomputes from the pair
r = click('2026-11-10', '2026-11-19', '2026-11-12', null); r.err = true; MN.rg = r;
check('a valid pair after a click', rangeBad(r), false);

// drag unchanged: a press on a handle starts a drag, sets no end
MN = { kind: 'item', step: 'due', rg: { s: '2026-11-10', d: '2026-11-19', lm: '2026-11', rm: null, drag: null } };
rangeDown({ button: 0, target: cell('2026-11-10', 'l', 's'), preventDefault: function () {}, pointerId: 7, clientX: 1, clientY: 2 });
var g = MN.rg.drag;
check('a handle press starts that end\'s drag and moves nothing', [g && g.side, g && g.id, MN.rg.s, MN.rg.d], ['s', 7, '2026-11-10', '2026-11-19']);
if (g) clearInterval(g.tm);
// the primary button only
r = { s: '', d: '', lm: '2026-11', rm: null, drag: null }; MN = { kind: 'item', step: 'due', rg: r };
rangeDown({ button: 2, target: cell('2026-11-12', null), preventDefault: function () {} });
check('a secondary-button press sets nothing', ends(r), ['', '']);
done();
`)
}

// TestTrackerLabelPickerDiscard pins the discard capsule and Esc on the label
// pickers (tracker.js menuDiscard): the item labels step's pending toggles
// drop and nothing is written; the new row's label toggles, which edit the
// draft live, go back to what the picker opened on; the capsule shows for
// the range and label pickers only.
func TestTrackerLabelPickerDiscard(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runTrackerCases(t, "label picker discard", rangeHarness(t)+`
MN = { kind: 'item', item: 'i1', step: 'labels', from: null, backEl: opener, back: '#opener', lset: null };
MN.lset = labelFlip(MN.lset, labelBase(VS.items.i1), 'L2');
menuKey(ev({ key: 'Escape', target: menuCtl[0] }));
check('Esc on the labels step discards its toggles', [sent, MN], [[], null]);
MN = { kind: 'item', item: 'i1', step: 'labels', from: null, backEl: opener, back: '#opener', lset: null };
MN.lset = labelFlip(MN.lset, labelBase(VS.items.i1), 'L2');
menuDiscard();
check('the capsule discards them too', [sent, MN], [[], null]);
MN = { kind: 'item', item: 'i1', step: 'labels', from: null, backEl: opener, back: '#opener', lset: null };
MN.lset = labelFlip(MN.lset, labelBase(VS.items.i1), 'L2');
check('the capsule is inside: a click on it applies nothing', [menuOutside(ev(), els.tkcap), sent, MN && MN.step], [false, [], 'labels']);
menuFocusOut({ relatedTarget: els.tkcap });
check('tabbing to it applies nothing', [sent, MN && MN.step], [[], 'labels']);
menuFocusOut({ relatedTarget: node() });
check('focus leaving for outside still applies the toggles', sent, [[['item.edit', { item: 'i1', labels: ['L1', 'L2'] }]]]);
var n = { val: 'x', kind: 'task', who: ['me'], labels: ['L1'] };
ui.nrow.s1 = n; sent = [];
MN = { kind: 'new', ed: false, step: 'labels', from: null, backEl: opener, back: '#opener', lsnap: ['L1'] };
n.labels = ['L1', 'L2'];
menuDiscard();
check('a row label pick discarded goes back to the snapshot', [n.labels, MN, sent], [['L1'], null, []]);
MN = { kind: 'item', step: 'labels' };
check('the capsule shows on the label step', capOn(), true);
MN = { kind: 'new', step: 'due' };
check('and on a chip\'s range picker', capOn(), true);
MN = { kind: 'item', step: 'pri' };
check('not on other steps', capOn(), false);
MN = { kind: 'sync' };
check('nor on the sync popover', capOn(), false);
done();
`)
	nm := trackerFn(t, `function newMenu\(step, anchor, ed\)`, false)
	if !strings.Contains(nm, "lsnap: step === 'labels' ? (n.labels || []).slice() : null") {
		t.Error("the new row's label picker keeps no snapshot to discard back to")
	}
}

// TestTrackerRangePickerGrid pins the picker's grid and panels (tracker.js
// rangeMonth, rangeFit, rangeSet, rangeEdge): weeks run Sunday first; the
// span runs from start to due across the panels shown; a due-only item has
// a ghost start handle and a start-only one a ghost due; two panels open
// when the ends fall in different months (not adjacent ones only) and
// collapse when they share one; a drag clamps at the other end; a drag past
// a panel edge opens the neighbouring month or pages that end's panel only.
func TestTrackerRangePickerGrid(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runTrackerCases(t, "range picker grid", trackerCheckJS+`
var VS = { now: '2026-11-13T09:00:00Z' }, MN = null;
function today() { return String(VS.now).slice(0, 10); }
function wsT(k) { return k; }
function rangeDraw() {}
`+trackerFn(t, `function esc\(s\)`, false)+trackerFn(t, `function attr\(k, v\)`, true)+trackerFn(t, `function tipAttr\(text\)`, true)+trackerFn(t, `function dayNum\(d\)`, true)+
		trackerFn(t, `function monAdd\(m, n\)`, true)+trackerFn(t, `function rangeBad\(r\)`, true)+trackerFn(t, `function rangeFit\(r\)`, false)+trackerFn(t, `function calDow\(\)`, false)+
		trackerFn(t, `function rangeHtml\(r\)`, false)+trackerFn(t, `function rangeField\(r, side\)`, false)+trackerFn(t, `function rangeCal\(r\)`, true)+trackerFn(t, `function rangeMonth\(r, m, side\)`, false)+
		trackerFn(t, `function rangeClamp\(r, side, day\)`, false)+trackerFn(t, `function rangeSet\(r, side, day\)`, false)+trackerFn(t, `function rangeEdge\(r, side, dir\)`, false)+`
function has(s, x) { return s.indexOf(x) >= 0; }
function cells(h) { return h.match(/class="rgd[^"]*"( data-day="[^"]*")?/g); }
function rg(s, d) { var r = { s: s, d: d, lm: null, rm: null }; rangeFit(r); r.err = rangeBad(r); return r; }
var r = rg('2026-11-10', '2026-11-19'), h = rangeMonth(r, '2026-11', 'l');
check('the header runs Sun..Sat', h.match(/class="rgw">[^<]*/g).map(function (x) { return x.slice(11); }), ['js.tk.cal.sun', 'js.tk.cal.mon', 'js.tk.cal.tue', 'js.tk.cal.wed', 'js.tk.cal.thu', 'js.tk.cal.fri', 'js.tk.cal.sat']);
check('November 2026 starts on a Sunday: no blank', cells(h)[0], 'class="rgd" data-day="2026-11-01"');
var oct = cells(rangeMonth(rg('', ''), '2026-10', 'l'));
check('October 2026 starts on a Thursday: four blanks', [oct.slice(0, 4).every(function (c) { return c === 'class="rgd off"'; }), oct[4]], [true, 'class="rgd" data-day="2026-10-01"']);
check('the span runs start..due with the handles at its ends', [has(h, 'class="rgd in s" data-day="2026-11-10"><span class="rgk ks" data-rh="s">'), has(h, 'class="rgd in" data-day="2026-11-15"'), has(h, 'class="rgd in d" data-day="2026-11-19"><span class="rgk kd" data-rh="d">'), has(h, 'class="rgd now" data-day="2026-11-13"'), has(h, 'data-day="2026-11-20" class')], [true, true, true, false, false]);
check('today is marked inside the span', has(h, 'class="rgd in now" data-day="2026-11-13"'), true);
var c = rangeMonth(rg('', '2026-11-19'), '2026-11', 'l');
check('a due-only item: the due handle and a ghost start on the due day', has(c, 'data-day="2026-11-19"><span class="rgk kd" data-rh="d"></span><span class="rgk ks ghost" data-rh="s"></span>'), true);
var so = rangeMonth(rg('2026-11-10', ''), '2026-11', 'l');
check('a start-only item: the start handle and a ghost due', has(so, 'data-day="2026-11-10"><span class="rgk ks" data-rh="s"></span><span class="rgk kd ghost" data-rh="d"></span>'), true);
check('no span without both ends', [has(c, ' in'), has(so, ' in')], [false, false]);
var B = rg('2026-09-21', '2026-12-04');
check('ends in different months: two panels, start left and due right, not adjacent', [B.lm, B.rm], ['2026-09', '2026-12']);
var bh = rangeHtml(B);
check('each panel highlights its share of the span', [has(bh, 'data-day="2026-09-30"'), has(bh, 'class="rgd in" data-day="2026-09-30"'), has(bh, 'class="rgd in" data-day="2026-12-01"'), has(bh, 'class="rgd" data-day="2026-12-05"'), has(bh, 'class="rgp two"')], [true, true, true, true, true]);
check('each panel has its own arrows', [has(bh, 'data-act="m-rpage" data-side="l" data-dir="-1"'), has(bh, 'data-act="m-rpage" data-side="r" data-dir="1"')], [true, true]);
var bad = rg('2026-11-25', '2026-11-19'), xh = rangeHtml(bad);
check('an inverted pair: no span, the error shown and set on the inputs', [has(xh, ' in"'), has(xh, 'class="rgp tk-rbad"'), has(xh, '<p class="rgerr" id="tkrerr" role="alert">js.tk.range.err</p>'), (xh.match(/aria-invalid="true" aria-describedby="tkrerr"/g) || []).length], [false, true, true, 2]);
check('the inputs carry the ends with a clear button each', [has(bh, 'id="tkrs" data-rin="s" value="2026-09-21"'), has(bh, 'id="tkrd" data-rin="d" data-autofocus value="2026-12-04"'), has(bh, 'data-act="m-rclr" data-side="s"'), has(bh, 'data-act="m-rclr" data-side="d"')], [true, true, true, true]);
check('day cells are not buttons (out of the Tab ring)', /<button[^>]*data-day/.test(bh), false);
check('the same month collapses to one panel', [rg('2026-11-02', '2026-11-28').rm, rg('2026-11-02', '').rm, rg('', '').lm], [null, null, '2026-11']);

// drags clamp at the other end
var d = rg('2026-11-10', '2026-11-19');
rangeSet(d, 's', '2026-11-25');
check('a start dragged past the due clamps at it', [d.s, d.d, d.err], ['2026-11-19', '2026-11-19', false]);
rangeSet(d, 'd', '2026-11-02');
check('a due dragged before the start clamps at it', [d.s, d.d], ['2026-11-19', '2026-11-19']);
var g = rg('', '2026-11-19');
rangeSet(g, 's', '2026-11-12');
check('the ghost dragged out creates the start', [g.s, g.d], ['2026-11-12', '2026-11-19']);

// edges: one panel opens the neighbouring month; two panels page the dragged end's panel only
var e = rg('2026-11-10', '2026-11-19');
rangeEdge(e, 'd', 1);
check('a due dragged past the right edge opens the next month on the right', [e.lm, e.rm], ['2026-11', '2026-12']);
rangeEdge(e, 'd', 1);
check('then pages the right panel only', [e.lm, e.rm], ['2026-11', '2027-01']);
rangeEdge(e, 's', -1);
check('a start past the left panel\'s edge pages that panel only', [e.lm, e.rm], ['2026-10', '2027-01']);
var f = rg('2026-11-10', '2026-11-19');
rangeEdge(f, 's', -1);
check('a start past the edge of one panel opens the previous month on the left', [f.lm, f.rm], ['2026-10', '2026-11']);
var o = rg('2026-11-10', '2026-11-19');
rangeEdge(o, 's', 1);
check('a start dragged toward the due past the edge opens nothing', [o.lm, o.rm], ['2026-11', null]);
var one = rg('', '2026-11-19');
one.d = '2026-11-19'; rangeEdge(one, 'd', 1);
check('an end alone pages its one panel', [one.lm, one.rm], ['2026-12', null]);
var tw = rg('2026-10-10', '2026-11-19');
rangeEdge(tw, 's', 1); rangeEdge(tw, 's', 1);
check('the start panel never pages past the due panel', [tw.lm, tw.rm], ['2026-11', '2026-11']);
check('the month after December is January', [monAdd('2026-12', 1), monAdd('2026-01', -1)], ['2027-01', '2025-12']);
done();
`)
}

// TestTrackerCalendarIsSundayFirst pins the calendar view's week start
// (tracker.js calendarBody): the header runs Sun..Sat and the first of a
// month sits on its Sunday-first column, the same grid the range picker draws.
func TestTrackerCalendarIsSundayFirst(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runTrackerCases(t, "calendar week start", trackerCheckJS+`
var VS = { now: '2026-11-13T09:00:00Z', items: {} }, ui = { calMonth: { all: '2026-10' } };
function wsT(k) { return k; }
function btn() { return ''; }
function itemFilterBar() { return ''; }
`+trackerFn(t, `function esc\(s\)`, false)+trackerFn(t, `function attr\(k, v\)`, true)+trackerFn(t, `function today\(\)`, true)+trackerFn(t, `function dayNum\(d\)`, true)+
		trackerFn(t, `function calDow\(\)`, false)+trackerFn(t, `function calendarBody\(key, rows\)`, false)+`
var h = calendarBody('all', []);
check('the header runs Sun..Sat', h.match(/class="cdow">[^<]*/g).map(function (x) { return x.slice(13); }), ['js.tk.cal.sun', 'js.tk.cal.mon', 'js.tk.cal.tue', 'js.tk.cal.wed', 'js.tk.cal.thu', 'js.tk.cal.fri', 'js.tk.cal.sat']);
check('October 2026 (a Thursday first) has four leading blanks', (h.match(/<div class="cday off"><\/div>/g) || []).length, 4);
ui.calMonth.all = '2026-11';
check('November 2026 (a Sunday first) has none', (calendarBody('all', []).match(/cday off/g) || []).length, 0);
done();
`)
}

// TestTrackerGanttBarStart pins a gantt bar's start (tracker.js ganttSpan):
// the item's start date, else its first doing, else its creation; a start
// after the due (concurrent edits can fold one) is a one-day bar at the due;
// no due, no bar.
func TestTrackerGanttBarStart(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runTrackerCases(t, "gantt start", trackerCheckJS+trackerFn(t, `function dayNum\(d\)`, true)+trackerFn(t, `function ganttSpan\(it\)`, false)+`
function days(r) { return r && r.map(function (n) { return new Date(n * 86400000).toISOString().slice(0, 10); }); }
var base = { kind: 'task', due: '2026-11-19', started: '2026-11-08T10:00:00Z', ts: '2026-11-01T10:00:00Z' };
function it(o) { var x = {}; Object.keys(base).forEach(function (k) { x[k] = base[k]; }); Object.keys(o).forEach(function (k) { x[k] = o[k]; }); return x; }
check('the start date first', days(ganttSpan(it({ start: '2026-11-10' }))), ['2026-11-10', '2026-11-20']);
check('else the first doing', days(ganttSpan(it({}))), ['2026-11-08', '2026-11-20']);
check('else the creation', days(ganttSpan(it({ started: null }))), ['2026-11-01', '2026-11-20']);
check('an inverted pair is one day at the due', days(ganttSpan(it({ start: '2026-11-25' }))), ['2026-11-19', '2026-11-20']);
check('no due, no bar', ganttSpan(it({ due: '', start: '2026-11-10' })), null);
check('a topic has none', ganttSpan(it({ kind: 'topic' })), null);
done();
`)
	if !strings.Contains(trackerFn(t, `function ganttBody\(key, rows\)`, false), "function own(id) { return ganttSpan(VS.items[id]); }") {
		t.Error("the gantt does not place its bars with ganttSpan")
	}
}

// TestTrackerStartBadge pins the row's date badge (tracker.js dueHtml) with a
// start: a start-only task shows "from MM-DD" in the neutral badge, opening
// the picker for an editor; a task with both ends keeps the due's D-N form,
// marked as a range, the start in its tooltip.
func TestTrackerStartBadge(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runTrackerCases(t, "start badge", trackerCheckJS+`
var VS = { now: '2026-11-13T09:00:00Z' };
function wsT(k, a, b) { return k + (a != null ? '(' + a + ')' : '') + (b != null ? '(' + b + ')' : ''); }
function wsTn(k, n, a) { return k + '(' + n + ')(' + a + ')'; }
var SI = { info: function (s) { return { label: s }; } };
`+trackerFn(t, `function esc\(s\)`, false)+trackerFn(t, `function attr\(k, v\)`, true)+trackerFn(t, `function tipAttr\(text\)`, true)+trackerFn(t, `function partHtml\(cls, tip, inner, it, step\)`, false)+
		trackerFn(t, `function partIcon\(icon\)`, true)+trackerFn(t, `var ENDED = `, true)+trackerFn(t, `function itemDueState\(it\)`, false)+trackerFn(t, `function dueHtml\(it, st, ed\)`, false)+trackerFn(t, `function dayNum\(d\)`, true)+trackerFn(t, `function today\(\)`, true)+`
function has(s, x) { return s.indexOf(x) >= 0; }
var so = dueHtml({ id: 'a', kind: 'task', start: '2026-11-20', due: '' }, 'todo', true);
check('start only: "from" in the neutral badge, opening the picker', [has(so, 'class="due2 from rp" data-act="due"'), has(so, '>js.tk.due.from(11-20)<'), has(so, 'data-tip="js.tk.due.tip.from(2026-11-20)"')], [true, true, true]);
check('start only without the edit right: a plain badge', has(dueHtml({ id: 'a', kind: 'task', start: '2026-11-20', due: '' }, 'todo', false), '<span class="due2 from" data-tip='), true);
var both = dueHtml({ id: 'b', kind: 'task', start: '2026-11-10', due: '2026-11-16' }, 'todo', true);
check('both ends: the due\'s D-N form, marked as a range, the start in the tooltip', [has(both, 'class="due2 soon rng rp"'), has(both, '>js.tk.due.dminus(3)<'), has(both, 'data-tip="js.tk.due.tip.from(2026-11-10) · ')], [true, true, true]);
check('due only is unchanged', has(dueHtml({ id: 'c', kind: 'task', due: '2026-11-16' }, 'todo', true), 'class="due2 soon rp"'), true);
VS.itemTime = { b: { dueState: 'future' } };
check('matching projected time keeps the range badge', dueHtml({ id: 'b', kind: 'task', start: '2026-11-10', due: '2026-11-16' }, 'todo', true), both);
VS.itemTime.b.dueState = 'today';
check('projected time owns the due boundary', has(dueHtml({ id: 'b', kind: 'task', due: '2026-11-16' }, 'todo', true), 'class="due2 now rp"'), true);
done();
`)
}

// TestTrackerRowEditStart pins the start date in the row's draft: the edit
// row prefills it, a save sends a changed start in the same item.edit as the
// other changed fields and an unchanged one not at all, a start another
// viewer wrote meanwhile and the user left alone is kept, the new row's
// create carries it beside due, and a save the store refuses (a start after
// a due another viewer moved) toasts the refusal and keeps the draft.
func TestTrackerRowEditStart(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runTrackerCases(t, "row edit start", trackerCheckJS+`
var sent = [], toasts = [], refuse = null, ui = {}, elv = { value: 'Old', focus: function () {}, select: function () {} };
var VS = { viewer: { member: 'me' }, priority: { default: 1, names: ['low', 'mid', 'high'] }, labels: [],
  items: { i1: { id: 'i1', kind: 'task', title: 'Old', status: 'idea', start: '2026-11-10', due: '2026-12-01', priority: 1, labels: [], author: 'me', assignments: [] } } };
function canEdit() { return true; }
function canAssign() { return false; }
function mineLive() { return null; }
function holders(it) { return it.assignments; }
function wsT(k) { return k; }
function render() {}
function toast(m) { toasts.push(m); }
function esc(s) { return s; }
function $() { return ui.ned ? elv : null; }
var AD = { dispatch: function (store, ev, cb) { sent.push(ev.map(function (e) { return [e.type, e.payload]; })); cb(refuse ? { ok: false, error: refuse } : { ok: true, results: [] }); } };
function wrote() {}
function labelOf() { return null; }
function nrowSt() { return ''; }
function asgEvents() { return []; }
var document = { querySelector: function () { return null; } }, CSS = { escape: function (x) { return x; } };
`+trackerFn(t, `function editHeld\(it\)`, false)+trackerFn(t, `function editWho\(it\)`, false)+trackerFn(t, `function startRowEdit\(id, rk\)`, false)+trackerFn(t, `function editRowEvents\(n, it, title\)`, false)+
		trackerFn(t, `function endRowEdit\(\)`, false)+trackerFn(t, `function saveRowEdit\(\)`, false)+trackerFn(t, `function labelsOver\(cur, set\)`, false)+trackerFn(t, `function labelPicks\(from, to\)`, false)+
		trackerFn(t, `function sameLabels\(a, b\)`, false)+trackerFn(t, `function nrowPri\(n\)`, true)+trackerFn(t, `function commit\(events, then, prep, fail\)`, false)+`
function save(mut) { startRowEdit('i1', 'r'); var n = ui.ned; if (mut) mut(n); sent = []; toasts = []; saveRowEdit(); return sent; }
startRowEdit('i1', 'r');
check('the draft is prefilled with the start', [ui.ned.start, ui.ned.orig.start], ['2026-11-10', '2026-11-10']);
check('a changed start alone: start only in the item.edit', save(function (n) { n.start = '2026-11-12'; }), [[['item.edit', { item: 'i1', start: '2026-11-12' }]]]);
check('start and due in one item.edit', save(function (n) { n.start = '2026-11-12'; n.due = '2026-12-05'; }), [[['item.edit', { item: 'i1', start: '2026-11-12', due: '2026-12-05' }]]]);
check('a cleared start is null', save(function (n) { n.start = ''; }), [[['item.edit', { item: 'i1', start: null }]]]);
check('an unchanged start sends nothing', save(function (n) { n.pri = 2; }), [[['item.edit', { item: 'i1', priority: 2 }]]]);
check('a start another viewer wrote meanwhile is kept', save(function (n) { VS.items.i1.start = '2026-11-01'; n.pri = 0; }), [[['item.edit', { item: 'i1', priority: 0 }]]]);
VS.items.i1.start = '2026-11-10';
refuse = 'start 2026-11-30 is after due 2026-11-20';
var out = save(function (n) { n.start = '2026-11-30'; n.pri = 0; });
check('a refused save is one batch, toasted, the draft kept', [out.length, toasts, !!ui.ned, ui.ned && ui.ned.start], [1, ['start 2026-11-30 is after due 2026-11-20'], true, '2026-11-30']);
done();
`)
	cn := trackerFn(t, `function createNew\(\)`, false)
	if !strings.Contains(cn, "if (n.start) cp.start = n.start;") {
		t.Error("the new row's create does not carry the start")
	}
}
