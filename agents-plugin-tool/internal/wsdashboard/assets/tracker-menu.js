  // ------------------------------------------------------------ context menu

  // One context menu serves every item: list rows, kanban cards, calendar entries, gantt rows,
  // and the item window header open it alike, by right-click, the "⋯" button, or Shift+F10 /
  // the menu key on a focused row; a click on a status icon opens its status part alone. It is
  // one fixed panel (#tkmenu) over everything, the item window included. MN is its state:
  //   { kind: 'item' | 'sync', item, step, op, who, from (the step it came from, for Back),
  //     statusOnly, back (selector of the opener) and backEl (the opener), rk (the opener's row key,
  //     where "add subtask" puts its input row), pt (the pointer, for a right-click) or rect, pick }
  // The item menu's steps: 'main' (status radios, note, and the actions the viewer may take),
  // 'pri' and 'due' (priority radios, a date), 'handoff' (a people list), 'note' (decline,
  // reject, reopen, return, deny a take request with a note), 'opening' (open for claiming: the
  // scope), 'request' (a take request: whose assignment, with a note), 'assign' (the assign form: the anchored assign
  // popover). 'sync' is the Items card ribbon's status popover; 'store' is the store menu of a
  // store's title row (MN.store: its id; see storeMenuHtml). Arrow keys move, Enter or
  // Space applies, ArrowRight opens a step, ArrowLeft or Esc goes back, Esc on the first step
  // closes it, and focus returns to the opener; Tab cycles inside it.
  var MN = null;
  function openMenu(o, anchor, pt) {
    if (MN && !menuApplyClose(false)) return; // a menu opened over another closes it first, applying its pick
    MN = o; MN.step = MN.step || 'main';
    trackerActivity();
    MN.backEl = anchor || null; MN.back = anchor ? returnSel(anchor) : null;
    var rk = anchor && anchor.closest('[data-rk]');
    MN.rk = rk ? rk.getAttribute('data-rk') : null;
    MN.pt = pt || null; MN.rect = anchor ? anchor.getBoundingClientRect() : null;
    hideTip();
    if (anchor && anchor.hasAttribute('aria-haspopup')) anchor.setAttribute('aria-expanded', 'true');
    document.body.classList.add('tk-menuon');
    drawMenu();
  }
  // opts: { step, op, who, statusOnly }; a step opened from inside the menu keeps its place
  function itemMenu(id, anchor, pt, opts) {
    if (!VS || !VS.items[id]) return;
    opts = opts || {};
    if (opts.step === 'cc' || opts.step === 'assign') {
      var opener = MN && MN.backEl ? MN.backEl : anchor;
      if (MN) closeMenu(false);
      openPicker(opts.step, { item: id }, opener);
      return;
    }
    if (MN && MN.kind === 'item' && anchor && $('tkmenu').contains(anchor)) {
      MN.from = MN.step; MN.step = opts.step || 'main'; MN.op = opts.op || null; MN.who = opts.who || null; MN.req = opts.req || null; MN.q = ''; MN.as = null; MN.mv = null;
      drawMenu(); return;
    }
    openMenu({ kind: 'item', item: id, step: opts.step || 'main', op: opts.op || null, who: opts.who || null, req: opts.req || null, statusOnly: !!opts.statusOnly, from: null, q: '' }, anchor, pt);
  }
  // Suspension is not a user close. Keep one menu draft on the owning
  // store, with no detached opener, live drag or pending close action.
  function suspendMenu() {
    var m = MN, menu = $('tkmenu'), note = $('tkmnote'), field = document.activeElement;
    MN = null;
    if (m.rg && m.rg.drag) {
      var drag = m.rg.drag;
      clearInterval(drag.tm);
      m.rg.drag = null;
      if (menu.hasPointerCapture(drag.id)) menu.releasePointerCapture(drag.id);
    }
    if (m.backEl && m.backEl.hasAttribute('aria-haspopup')) m.backEl.setAttribute('aria-expanded', 'false');
    if (m.backEl && m.backEl.id) m.back = '#' + CSS.escape(m.backEl.id);
    m.backEl = null;
    if (note || m.rg || m.step === 'labels' || m.q || m.as) {
      var focus = field && field.id && menu.contains(field) && field.matches('input') ?
        [field.id, field.selectionStart, field.selectionEnd, field.selectionDirection] : null;
      storeView(ui.store).menu = { state: m, thread: ui.win ? ui.item : null, note: note && note.value, focus: focus };
    }
    menu.hidden = $('tkcap').hidden = true;
    menu.innerHTML = '';
    document.body.classList.remove('tk-menuon');
    trackerActivity();
  }
  function resumeMenu(view) {
    var saved = view.menu, m = saved.state;
    if (saved.thread !== (ui.win ? ui.item : null) || trackerModalOpen() || ui.navigation) return;
    if (m.kind === 'item' && (!VS.items[m.item] || (VS.items[m.item].hidden && !showHidden(ui.store)))) return;
    if (m.kind === 'new' && !(m.ed ? ui.ned : ui.nrow[ui.store])) return;
    view.menu = null;
    MN = m;
    m.backEl = m.back && document.querySelector(m.back);
    if (m.backEl && m.backEl.hasAttribute('aria-haspopup')) m.backEl.setAttribute('aria-expanded', 'true');
    m.reanchor = true;
    document.body.classList.add('tk-menuon');
    trackerActivity();
    drawMenu();
    var note = $('tkmnote'), field = saved.focus && $(saved.focus[0]);
    if (note) note.value = saved.note || '';
    if (field) {
      field.focus({ preventScroll: true });
      if (saved.focus[1] != null) field.setSelectionRange(saved.focus[1], saved.focus[2], saved.focus[3]);
    }
  }
  // Whether the item menu's opener left the place the menu was put at: gone, or moved. A render's
  // scroll restore fires a scroll with the redrawn opener where it was, which keeps the menu (the
  // labels step, open across toggles, redraws its list row under it).
  function openerMoved() {
    if (MN.reanchor) return false;
    var el = MN.backEl, r = el && el.isConnected ? el.getBoundingClientRect() : null;
    return !r || !MN.rect || Math.abs(r.top - MN.rect.top) > 1 || Math.abs(r.left - MN.rect.left) > 1;
  }
  // Every close applies the open picker's pick once: the labels step's toggles, the range picker's
  // ends (an item's as one item.edit, a row's into its draft, which then draws again unless quiet:
  // a close from inside a render). This close cannot stay open, so an inverted range drops unwritten
  // (menuApplyClose refuses it where the menu can stay).
  function closeMenu(refocus, quiet) {
    if (!MN) return;
    var m = MN, el = m.backEl && m.backEl.isConnected ? m.backEl : m.back && document.querySelector(m.back);
    var lw = labelPending(m), rw = rangePending(m); // the picks, written once as the menu closes
    if (rw && rw.bad) rw = null;
    if (m.rg && m.rg.drag) clearInterval(m.rg.drag.tm); // a drag cut short: its edge timer stops too
    MN = null;
    trackerActivity();
    $('tkmenu').hidden = true; $('tkmenu').innerHTML = '';
    $('tkcap').hidden = true;
    document.body.classList.remove('tk-menuon');
    if (m.backEl && m.backEl.hasAttribute('aria-haspopup')) m.backEl.setAttribute('aria-expanded', 'false');
    if (rw && rw.draft) {
      rw.draft.start = m.rg.s; rw.draft.due = m.rg.d;
      if (!quiet) { render(); el = m.back && document.querySelector(m.back); }
    }
    if (refocus && el) {
      if (!el.matches('a[href], button, input, [tabindex]')) el = el.querySelector('a[href], button, [tabindex]');
      if (el) el.focus({ preventScroll: true });
    }
    if (lw) labelWrite(lw);
    if (rw && rw.ev) commit(rw.ev);
  }
  // The back row (and ArrowLeft) of a step opened from the main menu. On the range picker it applies
  // the pick: an inverted one is refused, a changed one written (the written batch closes the item
  // menu), and with nothing changed it steps back.
  function menuBack() {
    if (!MN.from) { closeMenu(true); return; }
    if (MN.step === 'due' && MN.rg) {
      var p = rangePending(MN);
      if (p && p.bad) { rangeRefused(); return; }
      if (p && p.ev) {
        var m = MN, r = m.rg, sent = m.rsent = { s: r.s, d: r.d };
        function release() { if (m.rsent === sent) m.rsent = false; }
        commit(p.ev, null, function (results) {
          if (m.rsent !== sent || m.rg !== r) return false;
          if (results.some(function (result) { return result.status !== 'applied'; })) { release(); return false; }
          // A restored or edited picker can outlive this write. Closing it
          // owes only changes made after the submitted pick.
          r.s0 = sent.s; r.d0 = sent.d;
          if (r.s !== sent.s || r.d !== sent.d || r.drag) { release(); return false; }
        }, release);
        return;
      }
    }
    MN.rsent = false;
    MN.step = MN.from; MN.from = null; MN.op = null; MN.who = null; MN.req = null; MN.q = ''; MN.as = null; MN.mv = null; MN.rg = null;
    drawMenu();
  }
  function drawMenu() {
    var m = $('tkmenu');
    m.innerHTML = MN.kind === 'sync' ? syncPopHtml() : MN.kind === 'new' ? newMenuHtml() : MN.kind === 'store' ? storeMenuHtml() : menuHtml();
    m.className = 'tk tk-menu' + (MN.kind === 'sync' ? ' spopw' : MN.step === 'assign' ? ' wide' : MN.step === 'due' && MN.rg && MN.rg.rm ? ' rwide' : '');
    m.setAttribute('role', MN.kind === 'sync' || MN.step === 'assign' || MN.step === 'due' ? 'dialog' : 'menu');
    m.setAttribute('aria-label', MN.kind === 'sync' ? wsT("js.tk.rib.tip") : MN.kind === 'store' ? wsT("js.tk.store.menu") : wsT("js.tk.menu.aria", mnItem() ? mnItem().title : ''));
    m.hidden = false;
    placeMenu();
    var first = m.querySelector('[data-autofocus]') || m.querySelector('[data-mi]:not([disabled]), button:not([disabled]), input');
    if (first) first.focus({ preventScroll: true });
  }
  // At the pointer for a right-click, else under the opener (above it when below does not fit),
  // kept inside the window.
  function placeMenu() {
    var menu = MN, cap = $('tkcap');
    cap.hidden = !capOn();
    window.wsReadPhase(function () {
      if (!menu || menu !== MN || document.hidden) return;
      var m = $('tkmenu'), w = m.offsetWidth, h = m.offsetHeight, W = window.innerWidth, Hh = window.innerHeight, x, y;
      if (menu.reanchor) {
        menu.reanchor = false;
        menu.rect = menu.backEl && menu.backEl.getBoundingClientRect();
      }
      if (MN.pt) { x = MN.pt.x; y = MN.pt.y; if (y + h > Hh - 6) y = Math.max(6, MN.pt.y - h); }
      else if (MN.rect) {
        var r = MN.rect;
        x = r.left; y = r.bottom + 4;
        if (y + h > Hh - 6) y = r.top - h - 4 >= 6 ? r.top - h - 4 : Math.max(6, Hh - h - 6);
      } else { x = (W - w) / 2; y = (Hh - h) / 2; }
      x = Math.max(6, Math.min(x, W - w - 6));
      x = Math.round(x); y = Math.round(Math.max(6, y));
      var pos = !cap.hidden && placeCap(x, y, w, h);
      window.wsWritePhase(function () {
        if (menu !== MN || document.hidden) return;
        m.style.left = x + 'px'; m.style.top = y + 'px';
        if (pos) { cap.style.left = pos.left; cap.style.top = pos.top; }
      }, { owner: 'tracker', key: 'menu' });
    }, { owner: 'tracker', key: 'menu' });
  }
  function mi(act, label, data, o) {
    o = o || {};
    return '<button type="button" class="mi' + (o.cls ? ' ' + o.cls : '') + '" role="menuitem" data-mi' + attr('act', act) + dataAttrs(data) + (o.sub ? ' data-sub aria-haspopup="menu"' : '') + '>' +
      (o.icon ? '<svg class="i"><use href="#tki-' + o.icon + '"/></svg>' : '<span class="i"></span>') + '<span class="ml">' + label + '</span>' +
      (o.val ? '<span class="mv">' + o.val + '</span>' : '') + (o.sub ? '<svg class="i mch"><use href="#tki-chev"/></svg>' : '') + '</button>';
  }
  function msep() { return '<div class="msep" role="separator"></div>'; }
  // the priority step's radios (an item's, or the quick-add row's draft), cur the checked level
  function priGroup(cur) {
    return '<div role="group" aria-label="' + wsT("js.tk.menu.pri") + '">' + VS.priority.names.map(function (x, i) {
      var on = i === cur;
      return '<button type="button" class="mi mr" role="menuitemradio" aria-checked="' + on + '" data-mi' + attr('act', 'm-pri') + attr('p', i) + (on ? ' data-autofocus' : '') + '><span class="rdo"></span><span class="ml">' + esc(x) + '</span>' +
        (i === VS.priority.default ? '<span class="mv">' + wsT("js.tk.menu.default") + '</span>' : '') + '</button>';
    }).join('') + '</div>';
  }
  function noteField(ph) {
    return '<label class="mnote"><input type="text" id="tkmnote" data-mi autocomplete="off" placeholder="' + esc(ph) + '" aria-label="' + esc(wsT("js.tk.form.note.opt")) + '"><span class="mk" aria-hidden="true">&#9166;</span></label>';
  }
  function menuHtml() {
    var it = VS.items[MN.item], v = VS.viewer.member, h = '';
    if (!it) return '';
    h += '<div class="mh">' + idCopyBtn(it) + '<b>' + esc(it.title) + '</b></div>';
    var back = MN.from ? mi('m-back', wsT("js.tk.menu.back"), {}, { icon: 'back', cls: 'mback' }) + msep() : '';
    var mineR = mineLive(it), step = MN.step;
    if (step === 'pri') return h + back + priGroup(it.priority);
    if (step === 'labels') return h + back + labelStepHtml(it);
    if (step === 'due') return h + back + rangeHtml(rangeOf(MN));
    if (step === 'handoff') {
      var hfrom = MN.who || v, hrec = it.assignments.map(A).filter(function (r) { return r.to === hfrom && r.state === 'live'; })[0] || {};
      return h + back + '<div class="mtitle">' + (hfrom === v ? wsT("js.tk.dlg.handoff.title", esc(it.alias)) : wsT("js.tk.dlg.handoff.title.admin", esc(nm(hfrom)), esc(it.alias))) + '</div>' +
        '<p class="mintro">' + (hfrom === v ? wsT("js.tk.dlg.handoff.intro", esc(nm(hrec.by))) : wsT("js.tk.dlg.handoff.intro.admin", esc(nm(hfrom)), esc(nm(hrec.by)))) + '</p>' +
        '<div class="mrow"><input type="text" id="tkmq" data-mi data-autofocus autocomplete="off" spellcheck="false" placeholder="' + wsT("js.tk.menu.search") + '" aria-label="' + wsT("js.tk.menu.search") + '" value="' + esc(MN.q || '') + '"></div>' +
        '<div class="mlist" role="group">' + handoffList(it, hfrom) + '</div>' + noteField(wsT("js.tk.form.note.opt"));
    }
    if (step === 'opening') {
      return h + back + '<div class="mtitle">' + wsT("js.tk.dlg.open.title", esc(it.alias)) + '</div><p class="mintro">' + wsT("js.tk.dlg.open.intro") + '</p>' +
        '<div role="group">' + mi('m-opening', esc(wsT("js.tk.open.scope.team")), { scope: 'team' }, { icon: 'team', val: esc(wsT("js.tk.open.scope.team.sub")) }) +
        mi('m-opening', esc(wsT("js.tk.open.scope.store")), { scope: 'store' }, { icon: 'tasks', val: esc(wsT("js.tk.open.scope.store.sub")) }) + '</div>';
    }
    if (step === 'request') {
      var tg = reqTargets(it).filter(function (r) { return !MN.who || r.to === MN.who; });
      return h + back + '<div class="mtitle">' + wsT("js.tk.dlg.request.title", esc(it.alias)) + '</div><p class="mintro">' + wsT("js.tk.dlg.request.intro") + '</p>' +
        '<div class="mlist" role="group">' + (tg.length ? tg.map(function (r) {
          return '<button type="button" class="mi" role="menuitem" data-mi' + attr('act', 'm-request') + attr('to', r.to) + '>' + avHtml(r.to) + '<span class="ml">' + whoName(r.to) + '</span><span class="mv">' + esc(stLabel(r.status)) + '</span></button>';
        }).join('') : '<p class="mempty">' + wsT("js.tk.menu.nobody") + '</p>') + '</div>' + noteField(wsT("js.tk.form.note.opt"));
    }
    if (step === 'wrap') {
      // another member's assignment: an org superior's wrap-up set, or the assigner's drop (wrapAuth)
      var wrec = it.assignments.map(A).filter(function (r) { return r.to === MN.who && r.state === 'live'; })[0], wa = wrapAuth(it, wrec);
      if (!wa) return h + back + '<p class="mempty">' + wsT("js.tk.win.noacts", esc(nm(v))) + '</p>';
      return h + back + '<div class="mtitle">' + wsT("js.tk.dlg.wrap.title", esc(nm(MN.who)), esc(it.alias)) + '</div><p class="mintro">' + wsT(wa === 'sup' ? "js.tk.dlg.wrap.intro" : "js.tk.dlg.wrap.intro.drop", esc(nm(MN.who))) + '</p>' +
        noteField(wsT("js.tk.form.note.opt")) + '<div role="group">' + WRAP_SET[wa].map(function (s, i) {
          return '<button type="button" class="mi" role="menuitem" data-mi' + attr('act', 'm-wrap') + attr('status', s) + (i ? '' : ' data-autofocus') + '>' + SI.svg(s) + '<span class="ml">' + esc(stLabel(s)) + '</span></button>';
        }).join('') + '</div>';
    }
    if (step === 'note') {
      var L = { 'item.reject': ["js.tk.dlg.reject.title", "js.tk.dlg.reject.intro"], 'item.reopen': ["js.tk.dlg.reopen.title", "js.tk.dlg.reopen.intro"],
        'item.decline': ["js.tk.dlg.decline.title", "js.tk.dlg.decline.intro"], 'item.return': ["js.tk.dlg.return.title", "js.tk.dlg.return.intro"],
        'item.deny': ["js.tk.dlg.deny.title", "js.tk.dlg.deny.intro"] }[MN.op];
      return h + back + '<div class="mtitle">' + wsT(L[0], esc(nm(MN.who || v)), esc(it.alias)) + '</div><p class="mintro">' + wsT(L[1]) + '</p>' +
        '<div class="mrow">' + noteField(wsT("js.tk.form.note")) + btn('m-note-send', wsT("js.tk.dlg.note.submit"), {}, 'primary') + '</div>';
    }
    if (step === 'assign') return h + back + asgHtml(it);
    if (step === 'move') return h + back + moveStepHtml(it);
    // the main step: the status part (radios that apply on click, a note that rides along), then the actions
    var parts = [];
    if (canStatus(it)) {
      var cur = mineR.status, pick = MN.pick || cur, whys = [];
      parts.push('<div class="mst" role="group" aria-label="' + wsT("js.tk.prop.status") + '">' + ownStatusOpts(mineR).map(function (o) {
        var on = o.s === cur;
        if (o.dis) whys.push(o.why);
        return '<button type="button" class="mr' + (o.s === pick && !on ? ' pick' : '') + '" role="menuitemradio" aria-checked="' + on + '" data-mi' + attr('act', 'm-status') + attr('status', o.s) + (o.dis ? ' disabled' : '') + (on ? ' data-autofocus' : '') + '>' +
          SI.svg(o.s) + '<span>' + esc(o.label) + '</span></button>';
      }).join('') + '</div>' + (whys.length ? '<p class="mintro mwhy">' + whys.map(esc).join('<br>') + '</p>' : '') + noteField(wsT("js.tk.menu.note")));
    }
    if (MN.statusOnly) return h + (parts.join('') || '<p class="mempty">' + wsT("js.tk.win.noacts", esc(nm(v))) + '</p>');
    var acts = actList(it).map(function (x) {
      return mi(x[0], esc(x[2]), x[3], { icon: x[1], cls: x[4] ? 'go' : '' });
    });
    if (mineR && wrapped(mineR.status) && !it.hidden) acts.push(mi('note', esc(wsT("js.tk.asg.reopen")), { item: it.id, who: v, op: 'item.reopen' }, { icon: 'return' }));
    if (acts.length) parts.push(acts.join(''));
    // the item window's own header menu: "add subtask" and "hand off" sit in the header beside it
    var inWin = ui.win && ui.item === it.id && MN.backEl && MN.backEl.closest && !!MN.backEl.closest('.iw-head');
    var edit = canEdit(it), task = it.kind !== 'topic', more = [];
    if (canSplit(it) && !inWin) more.push(mi('m-sub', wsT("js.tk.menu.sub"), { item: it.id }, { icon: 'plus' }));
    if (edit && task) {
      more.push(mi('pri', wsT("js.tk.menu.pri"), { item: it.id }, { icon: 'flag', sub: 1, val: esc(it.priorityName) }));
      more.push(mi('due', wsT("js.tk.menu.due"), { item: it.id }, { icon: 'calendar', sub: 1, val: esc(rangeText(it.start, it.due)) }));
    }
    if (mineR && !wrapped(mineR.status) && !mineR.fallback && !it.hidden && !inWin) more.push(mi('handoff', esc(wsT("js.tk.act.handoff")), { item: it.id }, { icon: 'handoff', sub: 1 }));
    // a topic's holder releases it: item.unassign of their own record
    if (mineR && !task && !it.hidden) more.push(mi('unassign', esc(wsT("js.tk.act.release")), { item: it.id, who: v }, { icon: 'withdraw' }));
    if (canAssign(it, v)) more.push(mi('assign', esc(wsT("js.tk.act.assign")), { item: it.id }, { icon: 'assign', sub: 1 }));
    if (!it.hidden) more.push(mi('cc', esc(wsT("js.tk.pm.cc.menu")), { item: it.id }, { icon: 'plus' }));
    if (canOpen(it)) more.push(mi('opening', esc(wsT("js.tk.act.open")), { item: it.id }, { icon: 'team', sub: 1 }));
    if (canUnopen(it)) more.push(mi('unopen', esc(wsT("js.tk.act.unopen")), { item: it.id }, { icon: 'withdraw' }));
    if (reqTargets(it).length) more.push(mi('request', esc(wsT("js.tk.act.request")), { item: it.id }, { icon: 'handoff', sub: 1 }));
    var mvr = mvMenuRoots(it.id);
    if (mvr.some(function (r) { return canMove(VS.items[r]); })) more.push(mi('move', esc(mvr.length > 1 ? wsTn("js.tk.mv.menu.sel", mvr.length) : wsT("js.tk.mv.menu")), { item: it.id }, { icon: 'tree', sub: 1 }));
    if (more.length) parts.push(more.join(''));
    var last = [];
    // the admin wording only where the creator-gone fallback is the sole reason the viewer may act
    if (edit) last.push(mi('edit', esc(it.author === v || mineLive(it) ? wsT("js.tk.act.edit") : wsT("js.tk.act.edit.admin")), { item: it.id }, { icon: 'pen' }));
    if (!(ui.win && ui.item === it.id)) last.push(mi('m-open', esc(wsT("js.tk.menu.open")), { item: it.id }, { icon: 'page' }));
    if (canHide(it)) last.push(mi('ihide', esc(it.author === v ? wsT("js.tk.act.hide") : wsT("js.tk.act.hide.admin")), { item: it.id }, { icon: 'x', cls: 'danger' }));
    if (canUnhide(it)) last.push(mi('iunhide', esc(it.author === v ? wsT("js.tk.act.unhide") : wsT("js.tk.act.unhide.admin")), { item: it.id }, { icon: 'eye', cls: 'go' }));
    if (last.length) parts.push(last.join(''));
    return h + (parts.length ? parts.join(msep()) : '<p class="mempty">' + wsT("js.tk.win.noacts", esc(nm(v))) + '</p>');
  }
  // The handoff step's people: anyone but the holder and removed members, filtered by the search.
  function handoffList(it, from) {
    var q = String(MN.q || '').trim().toLowerCase();
    var ids = Object.keys(VS.members).filter(function (id) { var m = VS.members[id]; return id !== from && !m.removed && (!q || (id + ' ' + nmo(id)).toLowerCase().indexOf(q) >= 0); });
    if (!ids.length) return '<p class="mempty">' + wsT("js.tk.menu.nobody") + '</p>';
    return ids.map(function (id) {
      return '<button type="button" class="mi" role="menuitem" data-mi' + attr('act', 'm-handoff') + attr('to', id) + '>' + avHtml(id) + '<span class="ml">' + whoName(id) + '</span><span class="mv">' + esc(id) + '</span></button>';
    }).join('');
  }
  // the people list a search box (#tkmq) filters: the handoff step's
  function mqList(it) { return handoffList(it, MN.who || VS.viewer.member); }
  // "Move to..." (ticket decision 8): the item menu's move step, the keyboard and touch path of the
  // move drag. A searchable tree of the destinations the store takes (moveWhy) plus the top level;
  // an item that takes none shows only as the context line of one that does, so the item's own
  // subtree stays out. A pick puts what moves last under the choice. Opened from a selected list
  // row it moves the selection's roots: a destination shows when it takes one of them, with "N of
  // M" and the reasons when not all; the roots no destination takes are named up front.
  function mvMenuRoots(id) {
    var row = MN && MN.backEl && MN.backEl.closest && MN.backEl.closest('#card-items .irow');
    return row && mselHas(id) ? moveRoots(mselIds()) : [id];
  }
  function moveStepHtml(it) {
    var roots = MN.mv || (MN.mv = mvMenuRoots(it.id)), n = roots.length;
    var stuck = roots.map(function (r) { return [r, moveWhy(r, VS.items[r] ? VS.items[r].parent || null : null)]; }).filter(function (x) { return x[1]; });
    return '<div class="mtitle">' + (n > 1 ? esc(wsTn("js.tk.mv.title.sel", n)) : esc(wsT("js.tk.mv.title", it.alias))) + '</div><p class="mintro">' + wsT("js.tk.mv.intro") + '</p>' +
      (stuck.length ? '<p class="mintro mvstuck">' + stuck.map(function (x) { return wsT("js.tk.mv.stays", esc(VS.items[x[0]] ? VS.items[x[0]].alias : alias(x[0])), esc(x[1])); }).join('<br>') + '</p>' : '') +
      '<div class="mrow"><input type="text" id="tkmvq" data-mi data-autofocus autocomplete="off" spellcheck="false" placeholder="' + wsT("js.tk.mv.search") + '" aria-label="' + wsT("js.tk.mv.search") + '" value="' + esc(MN.q || '') + '"></div>' +
      '<div class="mlist" role="group">' + moveList(roots) + '</div>';
  }
  function moveList(roots) {
    var q = String(MN.q || '').trim().toLowerCase(), kids = {}, h = '';
    function takes(dest) { return roots.filter(function (r) { return !moveWhy(r, dest); }); }
    function hit(it) { return !q || [it.title, it.alias, it.id, it.project].some(function (x) { return String(x == null ? '' : x).toLowerCase().indexOf(q) >= 0; }); }
    function opt(id, depth, label, ok) {
      var cur = roots.every(function (r) { return (VS.items[r].parent || '') === id; }), part = ok.length < roots.length;
      var tip = part ? roots.filter(function (r) { return ok.indexOf(r) < 0; }).map(function (r) { return wsT("js.tk.mv.stays", VS.items[r].alias, moveWhy(r, id || null)); }).join('; ') : '';
      return '<button type="button" class="mi mvo" role="menuitem" data-mi' + attr('act', 'm-move') + attr('to', id) + ' style="--ind:' + depth + '"' + (tip ? tipAttr(tip) : '') + '><span class="ml">' + esc(label) + '</span>' +
        '<span class="mv">' + [cur ? esc(wsT("js.tk.mv.cur")) : '', part ? esc(wsT("js.tk.mv.part", ok.length, roots.length)) : '', id ? esc(VS.items[id].alias) : ''].filter(Boolean).join(' &middot; ') + '</span></button>';
    }
    var top = takes(null);
    if (top.length && (!q || wsT("js.tk.mv.top").toLowerCase().indexOf(q) >= 0)) h += opt('', 0, wsT("js.tk.mv.top"), top);
    // hidden items, and so their subtrees, are left out, as the lists leave them
    VS.itemOrder.forEach(function (id) { var it = VS.items[id]; if (it && !it.hidden) (kids[it.parent || ''] = kids[it.parent || ''] || []).push(id); });
    function walk(id, depth) {
      var it = VS.items[id], ok = takes(id), on = ok.length > 0 && hit(it), sub = (kids[id] || []).map(function (k) { return walk(k, depth + 1); }).join('');
      if (!on && !sub) return '';
      return (on ? opt(id, depth, it.title, ok) : '<div class="mvctx" style="--ind:' + depth + '">' + esc(it.title) + ' <span class="mv">' + esc(it.alias) + '</span></div>') + sub;
    }
    h += (kids[''] || []).map(function (id) { return walk(id, 0); }).join('');
    return h || '<p class="mempty">' + wsT("js.tk.mv.none") + '</p>';
  }
