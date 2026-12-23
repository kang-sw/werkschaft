  // The assign popover (530): the item menu's assign step, opened from the menu or anchored at
  // the Assignees "+" (openAssign). A search field over people and subtree rules, the picked
  // targets as chips, then the completion mode and the apply button, disabled while nothing is
  // picked. Rules: "My team" (everyone within L1 / L2 below me, or my whole subtree) while the
  // search is empty, and, for a member the search finds who leads anyone, the whole subtree below
  // them, pending when they are outside my reach (a rule request they accept). People: avatar,
  // name, id, and whether the assignment is live at once or pending. One rule per root: picking
  // another drops the first. A person already holding the item, or a rule one of my live rules
  // there covers, shows as assigned and is not picked. Focus stays in the search field: arrows
  // move, Enter toggles (Cmd/Ctrl+Enter applies), Esc goes back or closes (menuKey).
  // compl stays null until the completion radio is touched; until then asgCompl derives it (58).
  // A topic takes one holder: people only, picking one replaces the last, and no completion
  // mode (the store keeps none for a topic; the payload still carries the derived one).
  function asgState() { return MN.as || (MN.as = { q: '', sel: [], compl: null, idx: 0, opts: [] }); }
  // The default completion of one target (the writers' rule, as the MCP writer's completionClasses):
  // a member below the viewer in the org tree, or a rule rooted at the viewer or below them, takes
  // assigner, so a close goes through review; the viewer themself or a peer takes assignee.
  function complClass(o) {
    var id = o.t === 'r' ? o.root : o.id;
    return (o.t === 'r' && id === VS.viewer.member) || VS.viewer.reach[id] ? 'assigner' : 'assignee';
  }
  // The completion one target is written with: assigner for a target below the viewer whatever the
  // pick, since the store refuses assignee there (check.go checkWrite: the viewer confirms that
  // wrap-up); for anyone else the user's pick, else the default class.
  function asgClass(o, compl) { return complClass(o) === 'assigner' ? 'assigner' : compl || 'assignee'; }
  // whether a pick is below the viewer: the completion radio then offers no assignee
  function asgBelow(S) { return S.sel.some(function (o) { return complClass(o) === 'assigner'; }); }
  // The picked targets as the item.assign events they write, one per completion class (asgClass),
  // the first target's class first, each with its completion stored explicitly. Within an event,
  // people come first, then rules ({root, include_root?, levels?}; the whole subtree without levels).
  function asgEvents(item, sel, compl) {
    var groups = [], by = {};
    sel.forEach(function (o) {
      var c = asgClass(o, compl);
      if (!by[c]) groups.push(by[c] = { c: c, sel: [] });
      by[c].sel.push(o);
    });
    return groups.map(function (g) {
      var people = g.sel.filter(function (o) { return o.t === 'p'; }).map(function (o) { return o.id; });
      var rules = g.sel.filter(function (o) { return o.t === 'r'; }).map(function (o) {
        var r = { root: o.root };
        if (o.include_root) r.include_root = true;
        if (o.levels != null) r.levels = o.levels;
        return r;
      });
      return ['item.assign', { item: item, targets: people.concat(rules), completion: g.c }];
    });
  }
  // The completion mode the radio shows: the picks' classes (asgClass); 'mixed' when they fall in
  // both (written as one assign per class); the user's pick, or null, while nothing is picked.
  function asgCompl(S) {
    var cs = {};
    S.sel.forEach(function (o) { cs[asgClass(o, S.compl)] = true; });
    var k = Object.keys(cs);
    return k.length > 1 ? 'mixed' : k[0] || S.compl || null;
  }
  // everyone below root (removed members left out), by depth
  function subtreeOf(root) {
    if (root === VS.viewer.member) return VS.viewer.reach;
    var out = {}, q = [[root, 0]];
    while (q.length) {
      var c = q.shift(), m = VS.members[c[0]];
      (m ? m.children : []).forEach(function (k) {
        if (k in out || k === root || !VS.members[k] || VS.members[k].removed) return;
        out[k] = c[1] + 1; q.push([k, c[1] + 1]);
      });
    }
    return out;
  }
  function inRange(sub, levels) { return Object.keys(sub).filter(function (k) { return levels == null || sub[k] <= levels; }).length; }
  // the store's own cover test (engine ruleCovers) for a rule without include_root
  function ruleCovered(it, root, levels) {
    var v = VS.viewer.member;
    return vals(VS.rules || {}).some(function (y) {
      if (y.item !== it.id || y.by !== v || y.state !== 'live') return false;
      var d = y.root === root ? 0 : subtreeOf(y.root)[root];
      if (d == null) return false;
      return y.levels == null || (levels != null && d + levels <= y.levels);
    });
  }
  function asgKey(o) { return o.t === 'p' ? 'p:' + o.id : 'r:' + o.root + ':' + (o.levels == null ? '*' : o.levels); }
  function asgLabel(o) {
    var v = VS.viewer.member;
    if (o.t === 'p') return esc(nm(o.id));
    if (o.root !== v) return wsT("js.tk.ap.rule.of", esc(nm(o.root)));
    return o.levels == null ? wsT("js.tk.ap.rule.all") : wsT("js.tk.ap.rule.lv", o.levels);
  }
  // the options in list order, with the group headings in between
  function asgOpts(it) {
    var S = asgState(), v = VS.viewer.member, R = VS.viewer.reach, q = S.q.trim(), out = [];
    var held = {};
    it.assignments.map(A).forEach(function (r) { if (r.state === 'live' || r.state === 'pending') held[r.to] = true; });
    function rule(root, levels) {
      var sub = subtreeOf(root);
      return { t: 'r', root: root, levels: levels, n: inRange(sub, levels), pend: root !== v && !R[root], off: ruleCovered(it, root, levels) };
    }
    var topic = it.kind === 'topic', norule = topic || it.draft; // the quick-add row assigns people only
    if (!q && !norule) {
      var depth = Math.max.apply(null, [0].concat(vals(R)));
      if (depth) {
        out.push({ g: wsT("js.tk.ap.myteam") }, rule(v, 1));
        if (depth >= 2) out.push(rule(v, 2));
        out.push(rule(v, null));
      }
    }
    var ids = q ? mentionMatches(q) : Object.keys(VS.members).filter(function (id) { return !VS.members[id].removed; }).sort(function (a, b) {
      if (a === v || b === v) return a === v ? -1 : 1;
      return (R[a] || 99) - (R[b] || 99) || (a < b ? -1 : 1);
    });
    if (q && !norule) {
      var leads = ids.filter(function (id) { return id !== v && inRange(subtreeOf(id), null); });
      if (leads.length) out.push({ g: wsT("js.tk.ap.teams") });
      leads.forEach(function (id) { out.push(rule(id, null)); });
    }
    if (ids.length) out.push({ g: wsT("js.tk.ap.people") });
    ids.forEach(function (id) { out.push({ t: 'p', id: id, pend: id !== v && !R[id], off: !!held[id] }); });
    return out;
  }
  function asgListHtml(it) {
    var S = asgState(), sel = {};
    S.sel.forEach(function (o) { sel[asgKey(o)] = true; });
    S.opts = asgOpts(it);
    var pickable = S.opts.filter(function (o) { return !o.g && !o.off; });
    if (S.idx >= pickable.length) S.idx = Math.max(0, pickable.length - 1);
    var n = -1;
    var h = S.opts.map(function (o) {
      if (o.g) return '<li class="agrp" role="presentation">' + esc(o.g) + '</li>';
      var on = !!sel[asgKey(o)], i = o.off ? -1 : ++n, mark = o.off ? '<span class="amk">' + wsT("js.tk.ap.has") + '</span>' :
        o.t === 'p' ? '<span class="amk' + (o.pend ? ' pend' : '') + '">' + reachTag(VS.viewer.member, o.id) + '</span>' : o.pend ? '<span class="amk pend">' + wsT("js.tk.st.pending") + '</span>' : '';
      var lead = o.t === 'p' ? avHtml(o.id) + '<span class="an">' + whoName(o.id) + '</span><code class="aid">' + esc(o.id) + '</code>' :
        '<svg class="i"><use href="#tki-team"/></svg><span class="an">' + asgLabel(o) + '</span><span class="aid">' + esc(wsTn("js.tk.ap.n", o.n)) + '</span>';
      return '<li class="aopt' + (i === S.idx ? ' on' : '') + (o.off ? ' off' : '') + '" role="option"' + (i >= 0 ? ' id="tkaopt-' + i + '"' + attr('act', 'm-atog') + attr('ai', i) : ' aria-disabled="true"') +
        ' aria-selected="' + on + '"><span class="ack" aria-hidden="true"></span>' + lead + mark + '</li>';
    }).join('');
    return h || '<li class="qnone" role="presentation">' + wsT("js.tk.ap.none") + '</li>';
  }
  function asgChipsHtml() {
    return asgState().sel.map(function (o) {
      return '<span class="achip">' + (o.t === 'p' ? avHtml(o.id) : '<svg class="i"><use href="#tki-team"/></svg>') + '<span>' + asgLabel(o) + '</span>' +
        '<button type="button" class="ax"' + attr('act', 'm-ax') + attr('k', asgKey(o)) + ' aria-label="' + esc(wsT("js.tk.ap.rm", o.t === 'p' ? nm(o.id) : asgLabel(o).replace(/<[^>]*>/g, ''))) + '"><svg class="i"><use href="#tki-x"/></svg></button></span>';
    }).join('');
  }
  function asgHtml(it) {
    var S = asgState(), list = asgListHtml(it), any = S.opts.some(function (o) { return !o.g && !o.off; }), topic = it.kind === 'topic';
    return '<div class="ap"><div class="ap-chips" id="tkachips">' + asgChipsHtml() + '</div>' +
      '<label class="ap-q"><svg class="i"><use href="#tki-search"/></svg><input type="text" id="tkaq" data-autofocus autocomplete="off" spellcheck="false" role="combobox" aria-expanded="true" aria-controls="tkalist" aria-autocomplete="list"' +
      (any ? ' aria-activedescendant="tkaopt-' + S.idx + '"' : '') + ' placeholder="' + wsT("js.tk.ap.search") + '" aria-label="' + wsT("js.tk.ap.search") + '" value="' + esc(S.q) + '"></label>' +
      '<ul class="ap-list" id="tkalist" role="listbox" aria-multiselectable="' + !topic + '" aria-label="' + esc(wsT("js.tk.act.assign")) + '">' + list + '</ul>' +
      '<div class="ap-foot">' + (topic ? '<span class="muted">' + wsT("js.tk.ap.topic") + '</span>' : '<span class="ap-cm" role="radiogroup" aria-label="' + wsT("js.tk.form.completion") + '">' + ['assignee', 'assigner'].map(function (c) {
        return '<button type="button" role="radio" aria-checked="' + (asgCompl(S) === c) + '"' + attr('act', 'm-acm') + attr('c', c) + (c === 'assignee' && asgBelow(S) ? ' hidden' : '') + '>' + esc(complText(c)) + '</button>';
      }).join('') + '</span><span class="ap-mix muted" id="tkamix"' + tipAttr(wsT("js.tk.ap.compl.mixed.tip")) + (asgCompl(S) === 'mixed' ? '' : ' hidden') + '>' + wsT("js.tk.ap.compl.mixed") + '</span>') + '<button type="button" class="btn primary" id="tkaapply"' + attr('act', 'm-aapply') + (S.sel.length ? '' : ' disabled') + '>' + wsT("js.tk.dlg.assign.submit") + '</button></div></div>';
  }
  // the list, the chips, and the apply button again; the search field (and an IME composition in it) stays
  function asgDraw() {
    var it = mnItem(), S = asgState();
    if (!it || !$('tkalist')) return;
    $('tkalist').innerHTML = asgListHtml(it);
    $('tkachips').innerHTML = asgChipsHtml();
    $('tkaapply').disabled = !S.sel.length;
    $('tkaq').setAttribute('aria-activedescendant', $('tkaopt-' + S.idx) ? 'tkaopt-' + S.idx : '');
    var on = $('tkalist').querySelector('.aopt.on');
    if (on) on.scrollIntoView({ block: 'nearest' });
    Array.prototype.forEach.call(document.querySelectorAll('#tkmenu .ap-cm [role="radio"]'), function (b) {
      b.setAttribute('aria-checked', String(b.getAttribute('data-c') === asgCompl(S)));
      b.hidden = b.getAttribute('data-c') === 'assignee' && asgBelow(S); // a pick below the viewer: assigner only
    });
    if ($('tkamix')) $('tkamix').hidden = asgCompl(S) !== 'mixed';
  }
  function asgToggle(i) {
    var S = asgState(), o = S.opts.filter(function (x) { return !x.g && !x.off; })[i];
    if (!o) return;
    var k = asgKey(o), had = S.sel.some(function (x) { return asgKey(x) === k; });
    var one = mnItem() && mnItem().kind === 'topic';
    S.sel = one ? [] : S.sel.filter(function (x) { return asgKey(x) !== k && !(o.t === 'r' && x.t === 'r' && x.root === o.root); });
    if (!had) S.sel.push({ t: o.t, id: o.id, root: o.root, levels: o.levels });
    S.idx = i;
    asgDraw();
  }
  // the picks as item.assign events (asgEvents): one, or one per completion class
  function asgApply() {
    var S = asgState(), it = mnItem();
    if (!it || !S.sel.length) return;
    // a chip's picker: the picks go to the row, sent with its create
    if (it.draft) { var n = nd(); n.who = S.sel.map(function (o) { return o.id; }); n.compl = S.compl; return newPicked(); }
    commit(asgEvents(it.id, S.sel, S.compl));
  }
  function asgMenuKey(e) {
    var t = e.target, S = asgState(), k = e.key;
    if (t.id === 'tkaq') {
      if (e.isComposing || e.keyCode === 229) return true;
      var n = S.opts.filter(function (x) { return !x.g && !x.off; }).length;
      if (k === 'ArrowDown' || k === 'ArrowUp') { e.preventDefault(); if (n) { S.idx = (S.idx + (k === 'ArrowDown' ? 1 : n - 1)) % n; asgDraw(); } return true; }
      if (k === 'Enter') { e.preventDefault(); if (e.metaKey || e.ctrlKey) asgApply(); else asgToggle(S.idx); return true; }
      return false;
    }
    if ((k === 'ArrowLeft' || k === 'ArrowRight') && t.closest('.ap-cm')) {
      e.preventDefault();
      var nx = t.parentNode.querySelector('[data-c]:not([hidden]):not([data-c="' + t.getAttribute('data-c') + '"])');
      if (nx) { S.compl = nx.getAttribute('data-c'); asgDraw(); nx.focus(); }
      return true;
    }
    return false;
  }
  function menuNote() { var n = $('tkmnote'); return n ? n.value.trim() : ''; }
  // A status from the menu: done closes (it waits for the assigner when the completion says so).
  function applyStatus(s) {
    if (!setStatus(VS.items[MN.item], s, menuNote())) closeMenu(true);
  }
  // Writes the viewer's status on it with an optional note; false when there is nothing to write.
  function setStatus(it, s, note) {
    var origin = CAPS.origin && $('corigin') ? $('corigin').value : 'human';
    var r = it && mineLive(it);
    if (!r) return false;
    if (s === r.status && !note) return false;
    var p = { item: it.id };
    if (note) p.note = note;
    if (s === 'done') commit([['item.close', p, origin]]);
    else { p.status = s; commit([['item.status', p, origin]]); }
    return true;
  }
  // The menu's own acts (m-*); the rest of a menu item's data-act goes through the shared handlers.
  function menuAct(k, a) {
    if (MN.kind === 'store') return storeAct(k);
    var id = MN.item, it = mnItem();
    if (k === 'm-back') return menuBack();
    if (!it) return closeMenu(true);
    if (k === 'm-rpage' || k === 'm-rclr') return rangeAct(k, a);
    if (MN.kind === 'new' && !/^m-(atog|ax|acm|aapply)$/.test(k)) return newAct(k, a);
    switch (k) {
      case 'm-atog': asgToggle(Number(a.getAttribute('data-ai'))); return $('tkaq').focus();
      case 'm-ax': {
        var S = asgState(), ak = a.getAttribute('data-k');
        S.sel = S.sel.filter(function (x) { return asgKey(x) !== ak; });
        asgDraw(); return $('tkaq').focus();
      }
      case 'm-acm': asgState().compl = a.getAttribute('data-c'); return asgDraw();
      case 'm-aapply': return asgApply();
      case 'm-status': return applyStatus(a.getAttribute('data-status'));
      case 'm-pri': {
        var pv = Number(a.getAttribute('data-p'));
        if (pv === it.priority) return menuBack();
        return commit([['item.edit', { item: id, priority: pv }]]);
      }
      case 'm-ltog': MN.lab = a.getAttribute('data-label'); MN.lset = labelFlip(MN.lset, labelBase(it), MN.lab); return labelStepRedraw();
      case 'm-ledit': return labelDialog({ label: a.getAttribute('data-label') });
      case 'm-lrm': {
        var menu = MN;
        return labelRemove(a.getAttribute('data-label'), a, function () { if (MN === menu) MN.lab = null; });
      }
      case 'm-ladd': return labelDialog({});
      case 'm-handoff': {
        var hp = { item: id, to: a.getAttribute('data-to') }, note = menuNote();
        if (MN.who && MN.who !== VS.viewer.member) hp.assignee = MN.who;
        if (note) hp.note = note;
        return commit([['item.handoff', hp]]);
      }
      case 'm-note-send': {
        var np = { item: id }, nt = menuNote();
        if (MN.op === 'item.deny') np.request = MN.req;
        else if (MN.who && MN.op !== 'item.decline') np.assignee = MN.who;
        if (nt) np.note = nt;
        return commit([[MN.op, np]]);
      }
      case 'm-opening': return commit([['item.open', { item: id, scope: a.getAttribute('data-scope') }]]);
      case 'm-wrap': {
        var wp = { item: id, assignee: MN.who, status: a.getAttribute('data-status') }, wn = menuNote();
        if (wn) wp.note = wn;
        return commit([['item.status', wp]]);
      }
      case 'm-request': {
        var rp = { item: id, assignee: a.getAttribute('data-to') }, rn = menuNote();
        if (rn) rp.note = rn;
        return commit([['item.request', rp]]);
      }
      case 'm-sub': {
        // under a list, tree, gantt, or subtask row; a kanban card or a calendar entry has no room
        // for an input row under it, so those (and the window header) use the item window's Subtasks
        var rk = MN.rk && !/^(iw|k|c):/.test(MN.rk) && document.querySelector('.tk [data-rk="' + CSS.escape(MN.rk) + '"]') ? MN.rk : 'iw:' + id;
        closeMenu(false);
        return startSub(id, rk);
      }
      case 'm-open': closeMenu(false); return showItem(id);
      case 'm-move': {
        var mroots = MN.mv || mvMenuRoots(id), slot = { parent: a.getAttribute('data-to') || null, after: undefined };
        if (mroots.length === 1 && moveNoop(mroots[0], slot)) return closeMenu(true);
        return moveApply(mroots, slot);
      }
    }
  }
  // The inline "add subtask" row under rk ('iw:<id>': the item window's Subtasks section).
  function startSub(id, rk) {
    if (rk === 'iw:' + id && !(ui.win && ui.item === id)) showItem(id);
    ui.sub = { item: id, rk: rk, val: '' };
    render();
    if ($('tksub')) $('tksub').focus();
  }
  // Keys inside the menu (see MN).
  function menuKey(e) {
    var m = $('tkmenu'), t = e.target, k = e.key, field = t.matches('input[type="text"], input[type="date"], input:not([type]), textarea, select');
    if (MN.step === 'assign' && asgMenuKey(e)) return;
    if (k === 'Escape') { e.preventDefault(); e.stopPropagation(); menuDiscard(); return; }
    if (k === 'Tab') {
      var fs = Array.prototype.filter.call(m.querySelectorAll('button:not([disabled]), input:not([disabled]), select'), function (x) { return x.offsetParent !== null; });
      if (!$('tkcap').hidden) fs.push($('tkcap')); // the discard capsule, a fixed element beside the menu, comes last
      if (!fs.length) return;
      var i = fs.indexOf(t);
      e.preventDefault();
      fs[(i + (e.shiftKey ? fs.length - 1 : 1)) % fs.length].focus();
      return;
    }
    if (k === 'Enter' && !e.isComposing) {
      if (t.id === 'tkmnote' && MN.step === 'main') { e.preventDefault(); applyStatus(MN.pick || (VS.items[MN.item] && (function (r) { return r ? r.status : ''; })(mineLive(VS.items[MN.item])))); return; }
      if (t.id === 'tkmnote' && MN.step === 'note') { e.preventDefault(); menuAct('m-note-send', t); return; }
      if (t.id === 'tkmnote' && MN.step === 'request') { e.preventDefault(); var p0 = m.querySelector('[data-act="m-request"]'); if (p0) p0.click(); return; }
      if (t.hasAttribute('data-rin')) { e.preventDefault(); menuApplyClose(true); return; }
      if (t.id === 'tkmq') { e.preventDefault(); var p1 = m.querySelector('[data-act="m-handoff"]'); if (p1) p1.click(); return; }
      if (t.id === 'tkmvq') { e.preventDefault(); var p2 = m.querySelector('[data-act="m-move"]'); if (p2) p2.click(); return; }
      return; // a button: its click; a form field: the form's submit
    }
    var items = Array.prototype.filter.call(m.querySelectorAll('[data-mi]'), function (x) { return !x.disabled; }), at = items.indexOf(t);
    if ((k === 'ArrowDown' || k === 'ArrowUp') && t.type !== 'date') {
      e.preventDefault();
      if (!items.length) return;
      var n = at < 0 ? (k === 'ArrowDown' ? 0 : items.length - 1) : (at + (k === 'ArrowDown' ? 1 : items.length - 1)) % items.length;
      items[n].focus();
      return;
    }
    if (field) return;
    if (k === 'ArrowRight' || k === 'ArrowLeft') {
      if (t.classList.contains('mr') && t.parentNode.classList.contains('mst')) {
        e.preventDefault();
        // arrowing over the radios picks without applying: the note's Enter then applies the picked status
        var rs = Array.prototype.filter.call(t.parentNode.children, function (x) { return !x.disabled; }), j = rs.indexOf(t), nx = rs[(j + (k === 'ArrowRight' ? 1 : rs.length - 1)) % rs.length];
        MN.pick = nx.getAttribute('data-status');
        rs.forEach(function (x) { x.classList.toggle('pick', x === nx && x.getAttribute('aria-checked') !== 'true'); });
        nx.focus();
      } else if (k === 'ArrowRight' && t.hasAttribute('data-sub')) { e.preventDefault(); t.click(); }
      else if (k === 'ArrowLeft' && MN.from) { e.preventDefault(); menuBack(); }
      return;
    }
    if (k === 'Home' || k === 'End') { e.preventDefault(); if (items.length) items[k === 'Home' ? 0 : items.length - 1].focus(); }
  }

