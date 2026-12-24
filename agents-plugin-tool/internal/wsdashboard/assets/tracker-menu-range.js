  // ------------------------------------------------------- the date range picker

  // The item menu's 'due' step and the due chip of the new row and the edit row: one picker over
  // an item's start and due dates (MN.rg = { s, d: the picked ends, '' for none; s0, d0: what it
  // opened on; lm, rm: the left and right panel months, rm null with one panel; err: the inline
  // error shows; last: the end last changed, 's' or 'd'; drag: a handle drag in progress }).
  // The span runs from the start's left half-circle handle to the due's right one; dragging a
  // handle moves that end, clamped at the other end. One end alone shows its handle and a dashed
  // ghost for the other, which a drag pulls out into that end. Two panels show when the ends fall
  // in different months, each paged on its own; the panels refit only on an open, a typed date, a
  // clear, or a drag end. Under the grid, a date input and a clear button per end.
  // A plain click on a day moves an end too (rangeClick), so an end whose day no panel shows can
  // still be set; it never inverts the pair. Two panels on different months: the left sets the
  // start, the right the due. Else (one panel, or both on one month) the end nearer the day moves,
  // the due on a tie; with one end set, a day on or after the start sets the due, a day before it
  // moves the start, and mirrored for a lone due; with none set, the click sets the due.
  // Any close applies the pick once (closeMenu): an item's changed ends as one item.edit, a row's
  // draft fields; Esc and the discard capsule drop it (menuDiscard). An inverted pair is refused
  // by every close that can stay open (menuApplyClose).
  function monAdd(m, n) { var y = Number(m.slice(0, 4)), mo = Number(m.slice(5, 7)) - 1 + n; return new Date(Date.UTC(y, mo, 1)).toISOString().slice(0, 7); }
  function rangeBad(r) { return !!(r.s && r.d && r.s > r.d); }
  // the picker's state for menu m, set up on first use from what it edits: the item, or the row's draft
  function rangeOf(m) {
    if (m.rg) return m.rg;
    var src = m.kind === 'new' ? nd() : VS.items[m.item], s = (src && src.start) || '', d = (src && src.due) || '';
    var r = m.rg = { s: s, d: d, s0: s, d0: d, lm: null, rm: null, err: false, last: 's', drag: null };
    rangeFit(r);
    r.err = rangeBad(r);
    return r;
  }
  // the panels for the ends as they are: the earlier end's month left and the later one's right
  // when they differ, else one panel on the month of an end that is set (else as it was, else today's)
  function rangeFit(r) {
    var ms = r.s && r.s.slice(0, 7), md = r.d && r.d.slice(0, 7);
    if (ms && md && ms !== md) { r.lm = ms < md ? ms : md; r.rm = ms < md ? md : ms; return; }
    r.lm = ms || md || r.lm || today().slice(0, 7); r.rm = null;
  }
  function rangeHtml(r) {
    return '<div class="rgp' + (r.rm ? ' two' : '') + (r.err ? ' tk-rbad' : '') + '"><div class="rgcal" id="tkrcal">' + rangeCal(r) + '</div>' +
      '<div class="rgin">' + rangeField(r, 's') + rangeField(r, 'd') + '</div>' +
      '<p class="rgerr" id="tkrerr" role="alert"' + (r.err ? '' : ' hidden') + '>' + wsT("js.tk.range.err") + '</p></div>';
  }
  function rangeField(r, side) {
    var lab = wsT(side === 's' ? "js.tk.range.start" : "js.tk.range.due"), clr = wsT(side === 's' ? "js.tk.range.clear.start" : "js.tk.menu.due.clear");
    return '<div class="rgf"><label for="tkr' + side + '">' + lab + '</label><input type="date" id="tkr' + side + '"' + attr('rin', side) + (side === 'd' ? ' data-autofocus' : '') +
      ' value="' + esc(side === 's' ? r.s : r.d) + '"' + (r.err ? ' aria-invalid="true" aria-describedby="tkrerr"' : '') + '>' +
      '<button type="button" class="ia rgx"' + attr('act', 'm-rclr') + attr('side', side) + ' aria-label="' + esc(clr) + '"' + tipAttr(clr) + '><svg class="i"><use href="#tki-x"/></svg></button></div>';
  }
  function rangeCal(r) { return rangeMonth(r, r.lm, 'l') + (r.rm ? rangeMonth(r, r.rm, 'r') : ''); }
  // One month panel (side 'l' or 'r'): its arrows page it alone. Day cells are not buttons, so
  // they stay out of the menu's Tab ring; the keyboard path is the inputs.
  function rangeMonth(r, m, side) {
    var first = dayNum(m + '-01'), dow = new Date(first * 86400000).getUTCDay(), y = Number(m.slice(0, 4)), mo = Number(m.slice(5, 7));
    var days = new Date(Date.UTC(y, mo, 0)).getUTCDate(), lo = r.s && r.d && r.s <= r.d ? r.s : '', t = today();
    function nav(dir) {
      var l = wsT(dir < 0 ? "js.tk.range.prev" : "js.tk.range.next");
      return '<button type="button" class="ia rgnav"' + attr('act', 'm-rpage') + attr('side', side) + attr('dir', dir) + ' aria-label="' + esc(l) + '"' + tipAttr(l) + '>' + (dir < 0 ? '&lsaquo;' : '&rsaquo;') + '</button>';
    }
    var h = '<div class="rgm"><div class="rghd">' + nav(-1) + '<b>' + esc(m) + '</b>' + nav(1) + '</div><div class="rgg"' + attr('rgg', side) + '>' +
      calDow().map(function (d) { return '<div class="rgw">' + d + '</div>'; }).join('');
    for (var i = 0; i < dow; i++) h += '<div class="rgd off"></div>';
    for (var d = 1; d <= days; d++) {
      var ds = m + '-' + (d < 10 ? '0' : '') + d, k = '';
      if (ds === r.s) k += '<span class="rgk ks" data-rh="s"></span>';
      if (ds === r.d) k += '<span class="rgk kd" data-rh="d"></span>';
      if (ds === r.d && !r.s) k += '<span class="rgk ks ghost" data-rh="s"></span>';
      if (ds === r.s && !r.d) k += '<span class="rgk kd ghost" data-rh="d"></span>';
      h += '<div class="rgd' + (lo && ds >= lo && ds <= r.d ? ' in' : '') + (ds === r.s ? ' s' : '') + (ds === r.d ? ' d' : '') + (ds === t ? ' now' : '') + '"' + attr('day', ds) + '>' + k + '<span class="rgn">' + d + '</span></div>';
    }
    return h + '</div></div>';
  }
  // The open picker after a change: the grid draws again (a focused arrow keeps its focus), the
  // inputs other than src (the one being typed in, if any) take the ends, and the error, the panel
  // count, and the menu's width follow. A drag or a clear leaves no src: a focused input still
  // follows it.
  function rangeDraw(src) {
    var r = MN && MN.rg, c = $('tkrcal');
    if (!r || !c) return;
    var f = document.activeElement, fa = f && c.contains(f) && f.getAttribute('data-act') === 'm-rpage' ? [f.getAttribute('data-side'), f.getAttribute('data-dir')] : null;
    c.innerHTML = rangeCal(r);
    c.parentNode.classList.toggle('two', !!r.rm);
    c.parentNode.classList.toggle('tk-rbad', !!r.err);
    $('tkmenu').classList.toggle('rwide', !!r.rm);
    ['s', 'd'].forEach(function (side) {
      var i = $('tkr' + side);
      if (!i) return;
      if (i !== src && i.value !== r[side]) i.value = r[side];
      if (r.err) { i.setAttribute('aria-invalid', 'true'); i.setAttribute('aria-describedby', 'tkrerr'); } else { i.removeAttribute('aria-invalid'); i.removeAttribute('aria-describedby'); }
    });
    $('tkrerr').hidden = !r.err;
    placeMenu();
    if (fa) { var b = c.querySelector('[data-act="m-rpage"][data-side="' + fa[0] + '"][data-dir="' + fa[1] + '"]'); if (b) b.focus({ preventScroll: true }); }
  }
  // a typed date or an emptied input: that end in the pick
  function rangeInput(t) {
    var r = MN && MN.step === 'due' && MN.rg, side = t.getAttribute('data-rin');
    if (!r) return;
    r[side] = t.value || ''; r.last = side; r.err = rangeBad(r);
    rangeFit(r); rangeDraw(t);
  }
  // the month arrows (view only) and the clear buttons (that end in the pick; the picker stays open)
  function rangeAct(k, a) {
    var r = rangeOf(MN), side = a.getAttribute('data-side');
    if (k === 'm-rclr') { r[side] = ''; r.last = side; r.err = rangeBad(r); rangeFit(r); }
    else {
      var dir = Number(a.getAttribute('data-dir'));
      if (side === 'r' && r.rm) r.rm = monAdd(r.rm, dir); else r.lm = monAdd(r.lm, dir);
    }
    rangeDraw();
  }
  // an end moved by a drag, clamped at the other end (the ends never swap or push each other)
  function rangeClamp(r, side, day) {
    if (side === 's' && r.d && day > r.d) return r.d;
    if (side === 'd' && r.s && day < r.s) return r.s;
    return day;
  }
  function rangeSet(r, side, day) {
    day = rangeClamp(r, side, day);
    if (r[side] === day) return;
    r[side] = day; r.last = side; r.err = rangeBad(r);
    rangeDraw();
  }
  // A drag past the dragged end's panel edge: with one panel, the neighbouring month of that end
  // opens beside it (start: before, due: after) while the other end is set, else the panel pages;
  // with two panels, that end's own panel pages, never past the other panel.
  function rangeEdge(r, side, dir) {
    if (!r.rm) {
      if (!(side === 's' ? r.d : r.s)) r.lm = monAdd(r.lm, dir);
      else if (side === 's' && dir < 0) { r.rm = r.lm; r.lm = monAdd(r.lm, -1); }
      else if (side === 'd' && dir > 0) r.rm = monAdd(r.lm, 1);
      else return;
    } else if (side === 's') { var l = monAdd(r.lm, dir); if (l > r.rm) return; r.lm = l; }
    else { var m = monAdd(r.rm, dir); if (m < r.lm) return; r.rm = m; }
    rangeDraw();
  }
  // Pointer drags (mouse and touch) on a handle, captured by the menu so a redrawn grid keeps the
  // drag. A day under the pointer moves the end there; outside the end's panel the edge pages
  // (rangeEdge, then every RG_EDGE_MS while it stays out). A plain click on a day moves an end (rangeClick).
  var RG_EDGE_MS = 450;
  // the end a click on day moves, per the rules above the picker's functions; pane is the clicked panel, 'l' or 'r'
  function rangeClickEnd(r, day, pane) {
    if (!r.s && !r.d) return 'd';
    if (r.rm && r.rm !== r.lm) return pane === 'r' ? 'd' : 's';
    if (!r.d) return day >= r.s ? 'd' : 's';
    if (!r.s) return day <= r.d ? 's' : 'd';
    return Math.abs(dayNum(day) - dayNum(r.s)) < Math.abs(dayNum(day) - dayNum(r.d)) ? 's' : 'd';
  }
  function rangeClick(r, day, pane) {
    var side = rangeClickEnd(r, day, pane);
    day = rangeClamp(r, side, day);
    if (r[side] === day) return;
    r[side] = day; r.last = side; r.err = rangeBad(r);
    rangeFit(r); rangeDraw();
  }
  function rangeDown(e) {
    // On a picker with the capsule, a press on anything but a control (a day, a header, the panel)
    // keeps focus where it was: focus left on the body would take Esc and Tab away from menuKey.
    if (capOn() && !e.target.closest('input, button, select, textarea, label, [tabindex]')) e.preventDefault();
    var r = MN && MN.step === 'due' && MN.rg, k = r && e.target.closest('[data-rh]');
    if (!r || e.button > 0) return;
    if (!k) {
      var cell = e.target.closest('[data-day]');
      var pn = cell && cell.closest('[data-rgg]');
      if (cell) rangeClick(r, cell.getAttribute('data-day'), pn && pn.getAttribute('data-rgg'));
      return;
    }
    e.preventDefault();
    r.drag = { side: k.getAttribute('data-rh'), id: e.pointerId, x: e.clientX, y: e.clientY, at: 0, tm: setInterval(rangeTick, RG_EDGE_MS) };
    $('tkmenu').setPointerCapture(e.pointerId);
  }
  function rangeMove(e) {
    var r = MN && MN.rg, g = r && r.drag;
    if (!g || e.pointerId !== g.id) return;
    g.x = e.clientX; g.y = e.clientY;
    rangeTick();
  }
  function rangeTick() {
    var r = MN && MN.rg, g = r && r.drag;
    if (!g) return;
    var at = document.elementFromPoint(g.x, g.y), cell = at && at.closest && at.closest('#tkmenu [data-day]');
    if (cell) { rangeSet(r, g.side, cell.getAttribute('data-day')); return; }
    var grid = $('tkmenu').querySelector('[data-rgg="' + (r.rm && g.side === 'd' ? 'r' : 'l') + '"]'), b = grid && grid.getBoundingClientRect();
    if (!b) return;
    var dir = g.x < b.left || g.y < b.top ? -1 : g.x > b.right || g.y > b.bottom ? 1 : 0, now = Date.now();
    if (!dir || now - g.at < RG_EDGE_MS) return;
    g.at = now;
    rangeEdge(r, g.side, dir);
  }
  function rangeUp(e) {
    var r = MN && MN.rg, g = r && r.drag;
    if (!g || (e.pointerId != null && e.pointerId !== g.id)) return;
    clearInterval(g.tm); r.drag = null;
    if ($('tkmenu').hasPointerCapture && $('tkmenu').hasPointerCapture(g.id)) $('tkmenu').releasePointerCapture(g.id);
    rangeFit(r); r.err = rangeBad(r); rangeDraw();
  }
  // What closing menu m owes from its range picker: { bad } for an inverted pair; for an item,
  // { ev } with one item.edit of the ends the user moved off what the picker opened on that still
  // differ from the item (so an end another viewer wrote meanwhile and the user left alone is kept,
  // and a changed start never carries an unchanged due); for a row's draft, { draft } when an end
  // moved; null for nothing owed, or when the item or the viewer's edit right is gone.
  function rangePending(m) {
    var r = m && m.step === 'due' && m.rg;
    if (!r) return null;
    if (m.kind === 'new') {
      var n = nd();
      if (!n) return null;
      if (rangeBad(r)) return { bad: true };
      return r.s === r.s0 && r.d === r.d0 ? null : { draft: n };
    }
    var it = m.kind === 'item' && VS && VS.items[m.item];
    if (!it || !canEdit(it)) return null;
    if (rangeBad(r)) return { bad: true };
    // While Back is in flight, compare against its pick so a second
    // close neither resends it nor drops a newer edit to either end.
    var ep = { item: it.id }, sent = m.rsent;
    if (sent ? r.s !== sent.s : r.s !== r.s0 && (r.s || null) !== (it.start || null)) ep.start = r.s || null;
    if (sent ? r.d !== sent.d : r.d !== r.d0 && (r.d || null) !== (it.due || null)) ep.due = r.d || null;
    return Object.keys(ep).length > 1 ? { ev: [['item.edit', ep]] } : null;
  }
  // An inverted pick refuses a close that can stay open: the error shows and focus goes to the
  // input of the end last changed. Returns whether it refused.
  function rangeRefused() {
    var p = MN && rangePending(MN);
    if (!p || !p.bad) return false;
    MN.rg.err = true;
    rangeDraw();
    var f = $('tkr' + MN.rg.last);
    if (f) f.focus({ preventScroll: true });
    return true;
  }
  // A close that applies and could keep the menu open (an outside click, focus loss, Enter in a
  // range input, a menu opened over this one): refused while the range picker holds an inverted
  // pair. Returns whether the menu closed.
  function menuApplyClose(refocus) {
    if (rangeRefused()) return false;
    closeMenu(refocus);
    return true;
  }
  // Esc and the discard capsule: the range or label pick drops and nothing is written (a row's
  // label toggles, which edit the draft live, go back to what the picker opened on); a step opened
  // from the main menu goes back to it, a picker without one closes and focus goes to its opener.
  function menuDiscard() {
    if (!MN) return;
    MN.rg = null; MN.lset = null;
    if (MN.lsnap) { var n = nd(); if (n) n.labels = MN.lsnap; MN.lsnap = null; render(); }
    menuBack();
  }
  // the menu and its discard capsule, one place for every "inside the menu" test
  function menuHas(t) { return !!t && ($('tkmenu').contains(t) || $('tkcap').contains(t)); }
  // the pickers that show the discard capsule
  function capOn() { return !!MN && (MN.kind === 'item' || MN.kind === 'new') && (MN.step === 'due' || MN.step === 'labels'); }
  // The capsule floats just below the menu, above it when below has no room, else over the menu's
  // bottom edge, kept inside the window.
  function placeCap(left, top, width, height) {
    var c = $('tkcap'), cw = c.offsetWidth, ch = c.offsetHeight, W = window.innerWidth, Hh = window.innerHeight, y = top + height + 6;
    if (y + ch > Hh - 6) y = top - ch - 6 >= 6 ? top - ch - 6 : Math.max(6, Math.min(Hh - ch - 6, top + height - ch / 2));
    return { left: Math.round(Math.max(6, Math.min(left + (width - cw) / 2, W - cw - 6))) + 'px', top: Math.round(y) + 'px' };
  }
  // A click outside the menu and its capsule closes the menu, applying its pick; a click on its
  // opener or the item window's backdrop is spent on that. A refused close keeps the menu and
  // spends the click, so another item's chip cannot open over the kept pick. Returns whether the
  // click is spent.
  function menuOutside(e, t) {
    if (!MN || (t.closest && t.closest('#tkmenu, #tkcap'))) return false;
    var spent = !!(MN.backEl && MN.backEl.contains(t)) || t === $('tkwin');
    if (!menuApplyClose(spent)) spent = true;
    if (spent) e.preventDefault();
    return spent;
  }
  // Focus leaving the labels step or the range picker for somewhere outside the menu, its capsule,
  // and its opener (whose click toggles it shut) applies the pick. Focus a redraw dropped (a month
  // arrow, a panel opening) has no new target and is not a focus loss.
  function menuFocusOut(e) {
    var to = e.relatedTarget;
    if (!MN || !to || menuHas(to) || to.closest('.ws-confirm') || (MN.backEl && MN.backEl.contains(to))) return;
    if ((MN.kind === 'item' && MN.step === 'labels') || ((MN.kind === 'item' || MN.kind === 'new') && MN.step === 'due')) menuApplyClose(false);
  }

