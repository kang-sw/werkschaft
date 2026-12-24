  // ------------------------------------------------------------ inline writes

  // A new item: an input row in the Items list (ui.nrow[store] = { val, kind, st, who, compl, due,
  // parent?, after?, at?, depth? } while it shows). The "+" that ends the panel opens it there (no
  // `at`: it appends a root item); the hover insert opens it in a gap between rows (`at` names the
  // row it sits against, and `parent` / `after` place the item where the row shows). Title + Enter
  // creates the item; the row stays for the next one, which then goes after the one just made;
  // Esc closes it. The icon toggle at its left edge switches the kind (task <-> topic).
  // The row's chips set status, assignee, priority, due, and labels before Enter (nrowChips,
  // newMenu); a topic has no status, priority, or due. Left at their defaults (idea, the viewer,
  // the store's default level, none, none) the row sends the create plus the creator's status
  // idea (asIdea), or for a topic the create plus the creator's assign (heldTopic). The chips keep
  // their values across creates while the row stays open; closing it restores the defaults.
  // n.pri is a level index (null: the store's default, sent as no priority); n.labels label ids.
  function nrowFill(n) {
    if (!n.who) { n.st = 'idea'; n.who = [VS.viewer.member]; n.compl = null; n.start = ''; n.due = ''; n.pri = null; n.labels = []; }
    return n;
  }
  // a row opened from another (the hover insert moving it) keeps its text, kind, and chips
  function nrowNew(o, place) {
    var n = { val: o ? o.val : '', kind: o ? o.kind : 'task' };
    if (o && o.who) { n.st = o.st; n.who = o.who; n.compl = o.compl; n.start = o.start; n.due = o.due; n.pri = o.pri; n.labels = o.labels; }
    Object.keys(place || {}).forEach(function (k) { n[k] = place[k]; });
    return nrowFill(n);
  }
  function nrowMine(n) { return n.who.length === 1 && n.who[0] === VS.viewer.member; }
  // The status chip's choices: the creator's own statuses while the viewer alone is the assignee
  // (sent as item.status on the store's fallback holding); the wrap-up set when the viewer is an
  // org superior of every picked assignee, none of them the viewer (one item.status per assignee
  // after the assign, which is live at once for a subordinate), todo standing for no status write
  // (the live assignment's own start); none otherwise, where anyone else starts in the store's own
  // state (todo within reach, pending outside it). A topic has no status or due: only its one
  // holder shows.
  var NROW_ST = { own: ['idea', 'todo', 'doing', 'blocked'], wrap: ['todo', 'blocked', 'done', 'dropped'] };
  function nrowStMode(n) {
    var v = VS.viewer.member;
    if (n.kind === 'topic') return '';
    // an edit writes the viewer's own status only, and none on a done or dropped holding: the store
    // takes no item.status there (reopen it first), so as the item menu (canStatus) it offers none
    if (n.ed) { var r = mineLive(VS.items[n.ed]); return r && !wrapped(r.status) && (!n.canAsg || nrowMine(n)) ? 'own' : ''; }
    if (nrowMine(n)) return 'own';
    return n.who.length && n.who.every(function (id) { return id !== v && !!VS.viewer.reach[id]; }) ? 'wrap' : '';
  }
  // the chip's status as the mode reads it: a pick the mode does not offer falls back to its first
  function nrowSt(n) { var m = nrowStMode(n); return !m ? '' : nrowStOpts(n).indexOf(n.st) >= 0 ? n.st : NROW_ST[m][0]; }
  // the status chip's choices; an edit also offers the status the item is in (in-review, done, ...)
  function nrowStOpts(n) { var l = NROW_ST[nrowStMode(n)] || []; return n.ed && n.st && l.indexOf(n.st) < 0 ? l.concat(n.st) : l; }
  // the chip's level: the pick while the store's levels still hold it, else the store's default
  function nrowPri(n) { return n.pri != null && n.pri >= 0 && n.pri < VS.priority.names.length ? n.pri : VS.priority.default; }
  // the picked labels the store's list still holds, in the list's order
  function nrowLabels(n) { return (VS.labels || []).filter(function (l) { return (n.labels || []).indexOf(l.id) >= 0; }); }
  function nrowChips(n) {
    var topic = n.kind === 'topic', h = '', st = nrowSt(n);
    function chip(id, step, label, inner, dflt) {
      return '<button type="button" class="nch' + (dflt ? ' dflt' : '') + '" id="' + id + (n.ed ? 'e' : '') + '"' + attr('act', 'nchip') + attr('step', step) + (n.ed ? attr('ed', '1') : '') +
        ' aria-haspopup="' + (step === 'assign' ? 'dialog' : 'menu') + '" aria-expanded="false" aria-label="' + esc(label) + '"' + tipAttr(label) + '>' + inner + '</button>';
    }
    if (st) h += chip('tknst', 'status', wsT("js.tk.new.st", stLabel(st)), SI.svg(st) + '<span>' + esc(stLabel(st)) + '</span>', st === NROW_ST[nrowStMode(n)][0]);
    var one = n.who.length === 1, wl = one ? nm(n.who[0]) : wsTn("js.tk.ap.n", n.who.length);
    if (!n.ed || n.canAsg) h += chip('tknwho', 'assign', wsT("js.tk.new.who", wl), one ? avHtml(n.who[0]) + '<span>' + esc(wl) + '</span>' :
      '<svg class="i"><use href="#tki-assign"/></svg><span>' + esc(wl) + '</span>', nrowMine(n));
    if (!topic) {
      var pv = nrowPri(n), pn = VS.priority.names[pv];
      h += chip('tknpri', 'pri', wsT("js.tk.new.pri", pn), '<svg class="i"><use href="#tki-flag"/></svg><span>' + esc(pn) + '</span>', pv === VS.priority.default);
      var rt = rangeText(n.start, n.due);
      h += chip('tkndue', 'due', wsT("js.tk.new.due", rt || wsT("js.tk.new.due.none")), '<svg class="i"><use href="#tki-calendar"/></svg>' + (rt ? '<span>' + esc(rt) + '</span>' : ''), !rt);
    }
    // labels (any kind: a label is orthogonal to the kind); with an empty list only an admin, who can add one, sees the chip
    var ls = nrowLabels(n);
    if ((VS.labels || []).length || VS.viewer.admin) {
      var ln = ls.map(function (l) { return l.name; }).join(', ') || wsT("js.tk.new.labels.none");
      h += chip('tknlab', 'labels', wsT("js.tk.new.labels", ln), '<svg class="i"><use href="#tki-tag"/></svg>' + ls.slice(0, 3).map(function (l) { return '<span class="ldot" style="background:' + esc(l.color) + '"></span>'; }).join('') +
        (ls.length ? '<span>' + esc(ls.length === 1 ? ls[0].name : wsTn("js.tk.new.labels.n", ls.length)) + '</span>' : ''), !ls.length);
    }
    return h;
  }
  function newRowHtml() {
    var n = ui.nrow[ui.store];
    if (!n) return '';
    nrowFill(n);
    var kl = wsT(n.kind === 'topic' ? "js.tk.new.kind.topic" : "js.tk.new.kind.task");
    return '<div class="nrow"' + (n.depth ? ' style="--ind:' + n.depth + '"' : '') + '><button type="button" class="nkind" id="tknkind"' + attr('act', 'nkind') + ' aria-label="' + esc(kl) + '"' + tipAttr(kl) + '>' + SI.svg(n.kind === 'topic' ? 'topic' : 'todo') + '</button>' +
      '<input type="text" id="tknew" data-keep autocomplete="off" value="' + esc(n.val) + '" placeholder="' + wsT("js.tk.new.ph") + '" aria-label="' + wsT("js.tk.new.aria") + '">' +
      nrowChips(n) +
      '<button type="button" class="ia"' + attr('act', 'new-x') + ' aria-label="' + wsT("js.tk.dlg.cancel") + '"' + tipAttr(wsT("js.tk.new.close")) + '><svg class="i"><use href="#tki-x"/></svg></button></div>';
  }
  // The kind toggle (task <-> topic): a topic takes one holder, so several picked people fall back
  // to the viewer; its status, priority, and due chips hide (createNew leaves them out).
  function nrowKind(kind) {
    var n = ui.nrow[ui.store];
    if (!n) return;
    nrowFill(n).kind = kind;
    if (kind === 'topic' && n.who.length !== 1) n.who = [VS.viewer.member];
    render();
    if ($('tknkind')) $('tknkind').focus({ preventScroll: true });
  }
  // A chip's picker: the item menu's own step (MN.kind 'new') over the row's draft instead of an item.
  // ed: the chip is the edit row's (ui.ned), not the new row's
  function newMenu(step, anchor, ed) {
    var n = ed ? ui.ned : ui.nrow[ui.store];
    if (!n) return;
    nrowFill(n);
    if (step === 'assign') {
      if (MN) closeMenu(false);
      openPicker('assign', { draft: true, ed: !!ed }, anchor);
      return;
    }
    var as = null;
    // the label picker edits the draft live: a discard goes back to this snapshot
    openMenu({ kind: 'new', ed: !!ed, step: step, from: null, q: '', as: as, lsnap: step === 'labels' ? (n.labels || []).slice() : null }, anchor);
  }
  // the draft the open chip picker works on: the edit row's, else the new row's
  function nd() { return MN && MN.kind === 'new' && MN.ed ? ui.ned : ui.nrow[ui.store]; }
  // the item the asg* steps read: the row's draft (no records, no id) for a chip's picker
  function draftItem() {
    var n = nd();
    return n ? { id: '', kind: n.kind, title: n.val.trim() || wsT("js.tk.new.item"), assignments: [], draft: true } : null;
  }
  function mnItem() { return MN.kind === 'new' ? draftItem() : VS.items[MN.item]; }
  // a menu whose subject left closes on the next render (a store menu's store, see dropGone)
  function mnStale() { return MN.kind === 'store' ? false : MN.kind === 'new' ? !nd() : !VS.items[MN.item]; }
  function newMenuHtml() {
    var n = nd(), d = draftItem();
    if (!n) return '';
    var h = '<div class="mh"><b>' + esc(d.title) + '</b></div>';
    if (MN.step === 'status') {
      var nst = nrowSt(n);
      return h + '<div class="mst" role="group" aria-label="' + wsT("js.tk.prop.status") + '">' + nrowStOpts(n).map(function (s) {
        var on = s === nst;
        return '<button type="button" class="mr" role="menuitemradio" aria-checked="' + on + '" data-mi' + attr('act', 'm-status') + attr('status', s) + (on ? ' data-autofocus' : '') + '>' + SI.svg(s) + '<span>' + esc(stLabel(s)) + '</span></button>';
      }).join('') + '</div>';
    }
    if (MN.step === 'due') return h + rangeHtml(rangeOf(MN));
    if (MN.step === 'pri') return h + priGroup(nrowPri(n));
    if (MN.step === 'labels') return h + newLabelsHtml(n);
    return h + asgHtml(d);
  }
  // The label chip's picker: the store's labels as toggles (the menu stays open across picks).
  // An admin also adds, renames, and removes labels here, through the store settings' own label
  // dialog and remove path (labelRemove), which change the list for every item.
  function newLabelsHtml(n) { return labelChecklist(n.labels || []); }
  // The checklist both pickers share (the quick-add row's and the item menu's labels step): a
  // checkbox, colour dot, and name per label, cur the picked ids; m-ltog toggles.
  function labelChecklist(cur) {
    var ls = VS.labels || [], admin = !!VS.viewer.admin;
    var rows = ls.map(function (l) {
      var on = cur.indexOf(l.id) >= 0;
      return '<div class="mlrow"><button type="button" class="mi mr" role="menuitemcheckbox" aria-checked="' + on + '" data-mi' + attr('act', 'm-ltog') + attr('label', l.id) + '><span class="cbx"></span>' +
        '<span class="ldot" style="background:' + esc(l.color) + '"></span><span class="ml">' + esc(l.name) + '</span></button>' +
        (admin ? '<button type="button" class="ia" data-mi' + attr('act', 'm-ledit') + attr('label', l.id) + ' aria-label="' + esc(wsT("js.tk.new.labels.edit", l.name)) + '"' + tipAttr(wsT("js.tk.new.labels.edit", l.name)) + '><svg class="i"><use href="#tki-pen"/></svg></button>' +
          '<button type="button" class="ia danger" data-mi' + attr('act', 'm-lrm') + attr('label', l.id) + ' aria-label="' + esc(wsT("js.tk.new.labels.rm", l.name)) + '"' + tipAttr(wsT("js.tk.new.labels.rm", l.name)) + '><svg class="i"><use href="#tki-x"/></svg></button>' : '') + '</div>';
    }).join('');
    return '<div role="group" aria-label="' + esc(wsT("js.tk.set.labels")) + '">' + (rows || '<p class="mempty">' + wsT("js.tk.set.labels.none") + '</p>') + '</div>' +
      (admin ? msep() + mi('m-ladd', esc(wsT("js.tk.new.labels.add")), {}, { icon: 'plus' }) : '');
  }
  function newAct(k, a) {
    var n = nd();
    if (!n) return closeMenu(false);
    if (k === 'm-status') n.st = a.getAttribute('data-status');
    else if (k === 'm-pri') n.pri = Number(a.getAttribute('data-p'));
    else if (k === 'm-ltog') {
      var lid = a.getAttribute('data-label'), ls = n.labels = (n.labels || []).slice(), li = ls.indexOf(lid);
      if (li >= 0) ls.splice(li, 1); else ls.push(lid);
      return newLabelsRedraw(lid);
    } else if (k === 'm-ladd' || k === 'm-ledit') {
      closeMenu(false);
      return openDialog('slabel', k === 'm-ledit' ? { label: a.getAttribute('data-label') } : {});
    } else if (k === 'm-lrm') {
      var menu = MN;
      return labelRemove(a.getAttribute('data-label'), a, function () { if (MN === menu) newLabelsRedraw(null); });
    } else return;
    newPicked();
  }
  // the label picker after a toggle or a removal: the row's chip and the open picker redraw, and
  // focus stays on the toggled label (the first item when gone)
  function newLabelsRedraw(lid) {
    render();
    if (!MN || MN.kind !== 'new' || MN.step !== 'labels') return;
    var bk = MN.backEl && MN.backEl.id && $(MN.backEl.id);
    if (bk) { MN.backEl = bk; bk.setAttribute('aria-expanded', 'true'); }
    $('tkmenu').innerHTML = newMenuHtml();
    placeMenu();
    var f = (lid && $('tkmenu').querySelector('[data-act="m-ltog"][data-label="' + CSS.escape(lid) + '"]')) || $('tkmenu').querySelector('[data-mi]');
    if (f) f.focus({ preventScroll: true });
  }
  // a chip's pick lands: the row draws again and focus goes back to the chip (the title when gone)
  function newPicked() {
    var back = MN && MN.backEl ? MN.backEl.id : '', ed = MN && MN.ed;
    closeMenu(false);
    render();
    var el = (back && $(back)) || $(ed ? 'tkned' : 'tknew');
    if (el) el.focus({ preventScroll: true });
  }
  function newBtn() {
    return '<button type="button" class="nadd"' + attr('act', 'create') + ' aria-label="' + wsT("js.tk.drawer.new") + '"' + tipAttr(wsT("js.tk.drawer.new.tip")) + '><svg class="i"><use href="#tki-plus"/></svg></button>';
  }
  function openNewRow() {
    if (!VS) return;
    ui.nrow[ui.store] = nrowNew(ui.nrow[ui.store]);
    if (ui.layout === 'narrow') tabState().narrow = 'items';
    render();
    if ($('tknew')) $('tknew').focus();
  }
  // after a render: a row opened by the hover insert goes back against its row; with that row
  // gone from the list it ends the list, still placed by its parent and after
  function placeNew() {
    var n = ui.nrow[ui.store], list = n && n.at && document.querySelector('#card-items .plist');
    if (!list) return;
    var at = list.querySelector(n.at.item ? '.irow[data-item="' + CSS.escape(n.at.item) + '"]' : '[data-rk="' + CSS.escape(n.at.rk) + '"]');
    if (at) at.insertAdjacentHTML(n.at.before ? 'beforebegin' : 'afterend', newRowHtml());
    else list.querySelector('.nadd').insertAdjacentHTML('beforebegin', newRowHtml());
  }
  function closeNewRow() { delete ui.nrow[ui.store]; render(); var b = document.querySelector('.tk [data-act="create"]'); if (b) b.focus(); }
  function createNew() {
    var n = ui.nrow[ui.store], title = $('tknew').value.trim(), v = VS.viewer.member;
    if (!n || !title) return;
    nrowFill(n);
    var cp = { kind: n.kind, title: title }, b, ls = nrowLabels(n);
    if (n.parent) cp.parent = n.parent;
    if (n.after != null) cp.after = n.after;
    if (ls.length) cp.labels = ls.map(function (l) { return l.id; });
    if (cp.kind === 'topic') b = heldTopic(cp, n.who.length === 1 ? n.who[0] : v);
    else {
      if (n.due) cp.due = n.due;
      if (n.start) cp.start = n.start;
      if (nrowPri(n) !== VS.priority.default) cp.priority = nrowPri(n);
      // anyone but the viewer alone: the assign (one per completion class unless the picker set
      // one, asgEvents), then for a superior's wrap-up pick one status per assignee
      var st = nrowSt(n);
      if (nrowMine(n)) b = asIdea(cp, st);
      else {
        b = [['item.create', cp]].concat(asgEvents('$1', n.who.map(function (id) { return { t: 'p', id: id }; }), n.compl));
        if (nrowStMode(n) === 'wrap' && st !== 'todo') n.who.forEach(function (id) { b.push(['item.status', { item: '$1', assignee: id, status: st }]); });
      }
    }
    commit(b, null, function (res) {
      n.val = '';
      if (n.at && res[0] && res[0].status === 'applied') { n.after = res[0].id; n.at = { item: res[0].id }; }
    });
  }
  // (560) a quick-added task lands before todo: the create, then the creator's status idea (or the
  // status chip's pick) in the same write. No assign: the store holds a task nobody else holds for
  // its creator.
  function asIdea(cp, s) {
    return [['item.create', cp], ['item.status', { item: '$1', status: s || 'idea' }]];
  }
  // (529) a topic made here is its holder's at once (the creator unless the assignee chip picked
  // another): the create, then the assign that makes them its one holder (a topic has no fallback
  // holder; the store ignores its completion)
  function heldTopic(cp, holder) {
    return [['item.create', cp], ['item.assign', { item: '$1', mode: 'chosen', people: [holder], completion: 'assignee' }]];
  }
  // The "all" kanban's idea column "+": an input row atop that column (ui.knew[store] = { val }).
  // Title + Enter creates a creator-held task at idea (asIdea). The row stays for the next one;
  // Esc closes it.
  function knewRowHtml(n) {
    return '<div class="nrow"><svg class="i"><use href="#tki-plus"/></svg><input type="text" id="tkknew" data-keep autocomplete="off" value="' + esc(n.val) + '" placeholder="' + wsT("js.tk.kanban.new.ph") + '" aria-label="' + wsT("js.tk.kanban.new") + '">' +
      '<button type="button" class="ia"' + attr('act', 'knew-x') + ' aria-label="' + wsT("js.tk.dlg.cancel") + '"' + tipAttr(wsT("js.tk.new.close")) + '><svg class="i"><use href="#tki-x"/></svg></button></div>';
  }
  function openKnew() {
    if (!VS) return;
    ui.knew[ui.store] = ui.knew[ui.store] || { val: '' };
    render();
    if ($('tkknew')) $('tkknew').focus();
  }
  function closeKnew() { delete ui.knew[ui.store]; render(); var b = document.querySelector('.tk [data-act="knew"]'); if (b) b.focus(); }
  function createKnew() {
    var n = ui.knew[ui.store], title = $('tkknew').value.trim();
    if (!n || !title) return;
    commit(asIdea({ kind: 'task', title: title }), null, function () { n.val = ''; });
  }

  // The hover insert: in a list view, the pointer near the line between two rows (or under the
  // last one) shows a "+" badge at the left edge with a guide line. The places a new item can
  // take there (insOpts) run from b's depth (the row below must stay below) to one level under
  // a (its first child); the pointer's x over the left gutter picks the one whose badge is
  // nearest, left to right = shallow to deep. A marker at every other level slot from the root to
  // one under a (.hdep, insMarks) shows where the badge can move: a dim tick where a place is, a
  // small x where none is (above b's depth, or under a parent that cannot take the item); the slots
  // deeper than the badge are drawn too, and the guide line starts past the deepest. The row that
  // would parent the badge's place carries an outline (.hpar, insPar). A click opens the input row
  // in the gap.
  var IND = 16, INS_EDGE = 5; // a level's indent (tracker.css .ir-main, .hins), the gap's half height
  var HV = null; // the shown insert: { list, a, b, y, opts, pick }
  var HP = null; // the row outlined as the shown insert's parent (.hpar)
  function rowDepth(el) { return el ? Number(el.style.getPropertyValue('--ind')) || 0 : 0; }
  function rowLike(el) { return el && el.matches && el.matches('.irow, .csum, .tmore') ? el : null; }
  // ok(parent id, or null for the top level): may the place's parent take the item; a create's
  // rule (canSplit) by default, the moved items' (mvOk) for a drop
  function insOk(pid) { return !pid || (!!VS.items[pid] && canSplit(VS.items[pid])); }
  function insOpts(a, b, ok) {
    var db = b ? rowDepth(b) : 0, out = [];
    ok = ok || insOk;
    if (!a) return [{ depth: 0, parent: null, after: '' }]; // above the list's first row: the first root item
    var it = VS.items[a.getAttribute('data-item')], da = rowDepth(a);
    if (!it || !a.matches('.irow')) return out;
    if (ok(it.id)) out.push({ depth: da + 1, parent: it.id, after: '' });
    // after a, or after one of its ancestors: the item lands below that ancestor's subtree, which ends at a
    for (var x = it, d = da; x && d >= db; d--) {
      var p = x.parent ? VS.items[x.parent] : null;
      if (ok(x.parent || null)) out.push({ depth: d, parent: x.parent || null, after: x.id });
      x = p;
    }
    return out.sort(function (m, k) { return m.depth - k.depth; });
  }
  function insPick(opts, rel) {
    var best = 0;
    opts.forEach(function (o, i) { if (Math.abs(rel - (12 + o.depth * IND)) < Math.abs(rel - (12 + opts[best].depth * IND))) best = i; });
    return best;
  }
  // the depth markers' markup for the shown insert: one per level slot 0..max but the badge's
  var INS_X = '<svg viewBox="0 0 8 8"><path d="M1.5 1.5l5 5M6.5 1.5l-5 5"/></svg>';
  function insMarks(opts, pick, max) {
    var h = '';
    for (var d = 0; d <= max; d++) {
      if (d === pick) continue;
      var ok = opts.some(function (o) { return o.depth === d; });
      h += '<span class="' + (ok ? 'hk' : 'hx') + '" style="--d:' + d + '">' + (ok ? '' : INS_X) + '</span>';
    }
    return h;
  }
  // the row that would parent place o in the gap below row a: the nearest row above the gap one
  // level shallower than the place, when it shows the place's parent; none for a root place
  function insParRow(a, o) {
    if (!a || !o.parent) return null;
    for (var r = a; r; r = r.previousElementSibling) {
      if (!r.matches('.irow')) continue;
      var d = rowDepth(r);
      if (d < o.depth - 1) return null;
      if (d === o.depth - 1) return r.getAttribute('data-item') === o.parent ? r : null;
    }
    return null;
  }
  function insPar(el) {
    if (HP === el) return;
    if (HP) HP.classList.remove('hpar');
    if (el) el.classList.add('hpar');
    HP = el;
  }
  function insWidth(opts) { return 4 + opts[opts.length - 1].depth * IND + 40; } // the gutter: past the deepest badge by a little
  // pointer at (x, y) over row el in list: the gap it is near, or null
  function insGap(list, el, y) {
    var r = el.getBoundingClientRect(), a, b;
    if (y >= r.bottom - INS_EDGE) { a = el; b = rowLike(el.nextElementSibling); }
    else if (y <= r.top + INS_EDGE) {
      a = rowLike(el.previousElementSibling); b = el;
      if (!a && list.querySelector('.irow') !== el) return null; // the top of a later section: no place a create can name
    } else return null;
    return { a: a, b: b, y: (a ? a.getBoundingClientRect().bottom : r.top) - list.getBoundingClientRect().top };
  }
  function insShow(list, g, x) {
    var opts = insOpts(g.a, g.b), rel = x - list.getBoundingClientRect().left;
    if (!opts.length || rel > insWidth(opts)) return insHide();
    HV = { list: list, a: g.a, b: g.b, y: g.y, opts: opts, pick: insPick(opts, rel) };
    trackerActivity();
    var s = list.querySelector(':scope > .hins');
    if (!s) {
      list.insertAdjacentHTML('beforeend', '<div class="hins" aria-hidden="true"><span class="hdep"></span><span class="hl"></span><span class="hb"><svg class="i"><use href="#tki-plus"/></svg></span>' +
        '<button type="button" class="hhit" tabindex="-1"' + attr('act', 'ins') + ' aria-label="' + wsT("js.tk.ins.aria") + '"></button></div>');
      s = list.querySelector(':scope > .hins');
    }
    var o = opts[HV.pick], max = g.a ? rowDepth(g.a) + 1 : 0, marks = insMarks(opts, o.depth, max), dep = s.querySelector('.hdep');
    s.style.top = Math.round(g.y - INS_EDGE) + 'px';
    s.style.setProperty('--ind', o.depth);
    s.style.setProperty('--hmax', max);
    s.classList.toggle('hdeep', max > o.depth);
    if (dep.innerHTML !== marks) dep.innerHTML = marks;
    s.querySelector('.hhit').style.width = insWidth(opts) + 'px';
    s.hidden = false;
    list.classList.add('hins-on');
    insPar(insParRow(g.a, o));
  }
  function insHide() {
    if (!HV) return;
    var s = HV.list.querySelector(':scope > .hins');
    if (s) s.hidden = true;
    HV.list.classList.remove('hins-on');
    insPar(null);
    HV = null;
    trackerActivity();
  }
  function insMove(e) {
    var t = e.target, list = own(t) && t.closest('#card-items[data-view="list"] .plist');
    if (!list || lastPointer === 'touch') return insHide();
    if (t.closest('.hins')) { if (HV) insShow(list, HV, e.clientX); return; }
    var row = t.closest('.irow, .csum, .tmore'), g = row && list.contains(row) && !t.closest('.ir-more') && insGap(list, row, e.clientY);
    if (g) insShow(list, g, e.clientX); else insHide();
  }
  function insOpen() {
    if (!HV) return;
    var o = HV.opts[HV.pick], at = HV.a ? { rk: HV.a.getAttribute('data-rk') } : { rk: HV.b.getAttribute('data-rk'), before: true }, n = ui.nrow[ui.store];
    insHide();
    ui.nrow[ui.store] = nrowNew(n, { parent: o.parent, after: o.after, at: at, depth: o.depth });
    render();
    if ($('tknew')) $('tknew').focus();
  }
