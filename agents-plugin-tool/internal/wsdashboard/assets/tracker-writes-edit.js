  // The move drag: a list row (or the selection, when a selected row is dragged) dropped on a row of
  // the Items list moves there with its subtree (ticket decisions 4, 5, 7). A row's middle band makes
  // it the row's last child, after the last child the list shows; the top and bottom bands make it
  // the sibling before or after the row: the hover insert's places (insOpts) at the row's depth, or,
  // on the bottom band of a row whose children show, its first child. In a filtered list `after`
  // names the shown row above, so siblings the list leaves out keep their places. Several roots land
  // one after another in tree order; the roots the drop refuses stay and are named (the indicator
  // counts them before the drop), the others move. A drop the store would refuse for every root, or
  // that would change nothing, is not offered. The kanban drag is apart: its cards carry data-drag
  // and text/plain, the rows draggable and MV_TYPE.
  var MV_TYPE = 'application/x-ws-tracker-move';
  var MV = null;  // while a row drags: { roots }
  var MVS = null; // the drop shown: { list, d (mvDrop's answer) }
  function hasMv(e) { return !!MV && !!e.dataTransfer && Array.prototype.indexOf.call(e.dataTransfer.types || [], MV_TYPE) >= 0; }
  // does the item sit in root's subtree (root itself included)
  function underRoot(id, root) {
    for (var cur = id, n = 0; cur && VS.items[cur] && n < 1000; cur = VS.items[cur].parent, n++) if (cur === root) return true;
    return false;
  }
  function mvOk(pid) { return MV.roots.some(function (r) { return !moveWhy(r, pid || null); }); }
  // the input rows a list may hold between rows (an anchor scan steps over them)
  function rowGap(x) { return x && x.matches && x.matches('.nrow, .subrow'); }
  // the shown sibling above row r (same depth, same parent) whose item is not moving, '' when none shows
  function mvPrevSib(r, moving) {
    var d = rowDepth(r), par = VS.items[r.getAttribute('data-item')].parent || null;
    for (var x = r.previousElementSibling; x; x = x.previousElementSibling) {
      if (rowGap(x)) continue;
      if (!rowLike(x) || rowDepth(x) < d) return '';
      var xi = rowDepth(x) === d && x.matches('.irow') && VS.items[x.getAttribute('data-item')];
      if (xi && (xi.parent || null) === par && !moving[xi.id]) return xi.id;
    }
    return '';
  }
  // the last child row shown under row whose item is not moving; undefined when none shows (then the item goes last)
  function mvLastKid(row, moving) {
    var d = rowDepth(row), last;
    for (var x = row.nextElementSibling; x; x = x.nextElementSibling) {
      if (rowGap(x)) continue;
      if (!rowLike(x) || rowDepth(x) <= d) break;
      if (rowDepth(x) === d + 1 && x.matches('.irow') && !moving[x.getAttribute('data-item')]) last = x.getAttribute('data-item');
    }
    return last;
  }
  // An anchor the drop's own roots hold moves with them: step up to the shown sibling above it.
  // from: a row at or below the anchor's row (the nearest row of the item is the one meant).
  function mvAnchor(from, after, moving) {
    for (var r = from; after && moving[after];) {
      while (r && !(r.matches && r.matches('.irow') && r.getAttribute('data-item') === after)) r = r.previousElementSibling;
      after = r ? mvPrevSib(r, moving) : '';
    }
    return after;
  }
  // The place a band of row takes: { parent, after, depth (the indicator's indent), from }, or null.
  function mvSlot(list, row, band) {
    var d = rowDepth(row), opts, o, from = row;
    if (band === 'mid') return { parent: row.getAttribute('data-item'), after: undefined, depth: d + 1, from: row };
    if (band === 'top') {
      var a = rowLike(row.previousElementSibling);
      if (!a && list.querySelector('.irow') !== row) return null; // the top of a later section: no place to name (insGap's rule)
      while (a && !a.matches('.irow')) a = rowLike(a.previousElementSibling); // past a "… N more" or "closed N" row
      opts = insOpts(a, row, mvOk); from = a;
      o = opts.filter(function (x) { return x.depth === d; })[0];
    } else {
      var b = row.nextElementSibling;
      while (rowGap(b)) b = b.nextElementSibling;
      opts = insOpts(row, rowLike(b), mvOk);
      o = opts.filter(function (x) { return x.depth === d; })[0] || opts.filter(function (x) { return x.depth === d + 1; })[0];
    }
    return o ? { parent: o.parent, after: o.after, depth: o.depth, from: from } : null;
  }
  // The drop the pointer at clientY over row of list would make: { el, band, slot, n (roots it moves),
  // total }, or null when it moves nothing.
  function mvDrop(list, row, y) {
    var id = row.getAttribute('data-item'), roots = MV.roots;
    if (!VS.items[id] || roots.some(function (r) { return underRoot(id, r); })) return null; // onto what moves
    var rc = row.getBoundingClientRect(), f = (y - rc.top) / (rc.height || 1), mid = mvOk(id);
    var band = f < (mid ? 0.25 : 0.5) ? 'top' : f >= (mid ? 0.75 : 0.5) ? 'bot' : 'mid';
    var slot = mvSlot(list, row, band);
    if (!slot) return null;
    var moving = {}, n = 0, stuck = [];
    roots.forEach(function (r) {
      var why = moveWhy(r, slot.parent || null);
      if (!why) { moving[r] = true; n++; } else stuck.push(wsT("js.tk.mv.stays", VS.items[r] ? VS.items[r].alias : alias(r), why));
    });
    if (!n) return null;
    slot.after = band === 'mid' ? mvLastKid(row, moving) : mvAnchor(slot.from, slot.after, moving);
    if (roots.length === 1 && moveNoop(roots[0], slot)) return null;
    return { el: row, band: band, slot: { parent: slot.parent || null, after: slot.after, depth: slot.depth }, n: n, total: roots.length, stuck: stuck };
  }
  // The indicator: a line at the gap, indented to the place's depth, or the target row outlined
  // for the middle band; "N of M move" when some roots stay, naming each with its reason before
  // the drop (Decision 7).
  function mvShow(list, d) {
    if (MVS && MVS.list !== list) mvHide();
    var s = list.querySelector(':scope > .mvdrop');
    if (!s) {
      list.insertAdjacentHTML('beforeend', '<div class="mvdrop" aria-hidden="true"><span class="hl"></span><span class="mvn"></span></div>');
      s = list.querySelector(':scope > .mvdrop');
    }
    var lt = list.getBoundingClientRect().top, r = d.el.getBoundingClientRect(), mid = d.band === 'mid';
    s.classList.toggle('in', mid);
    s.style.top = Math.round((mid || d.band === 'top' ? r.top : r.bottom) - lt - (mid ? 0 : 1)) + 'px';
    s.style.height = mid ? Math.round(r.height) + 'px' : '';
    s.style.setProperty('--ind', mid ? rowDepth(d.el) : d.slot.depth);
    s.querySelector('.mvn').textContent = d.n < d.total ? wsT("js.tk.mv.part", d.n, d.total) + ': ' + d.stuck.join('; ') : '';
    s.hidden = false;
    MVS = { list: list, d: d };
  }
  function mvHide() {
    if (!MVS) return;
    var s = MVS.list.querySelector(':scope > .mvdrop');
    if (s) s.hidden = true;
    MVS = null;
  }
  function mvEnd() {
    MV = null;
    mvHide();
    Array.prototype.forEach.call(document.querySelectorAll('.tk .mvsrc, .tk .mv-on'), function (x) { x.classList.remove('mvsrc', 'mv-on'); });
  }
  // dragstart on a row: the selection when the row is selected, else the row's item
  function mvStart(e, row) {
    var id = row.getAttribute('data-item'), roots = mselHas(id) ? moveRoots(mselIds()) : [id];
    var stuck = roots.filter(function (r) { return !VS.items[r] || !canMove(VS.items[r]); });
    if (!VS.items[id] || stuck.length === roots.length) {
      e.preventDefault();
      toast(stuck.map(function (r) { return wsT("js.tk.mv.stays", esc(VS.items[r] ? VS.items[r].alias : alias(r)), esc(moveWhy(r, null))); }).join('<br>'));
      return;
    }
    MV = { roots: roots };
    e.dataTransfer.setData(MV_TYPE, roots.join(' '));
    e.dataTransfer.effectAllowed = 'move';
    // the row is the drag image, also when the drag began on its title link
    var rc = row.getBoundingClientRect();
    if (e.dataTransfer.setDragImage) e.dataTransfer.setDragImage(row, Math.max(0, e.clientX - rc.left), Math.max(0, e.clientY - rc.top));
    insHide(); hideTip();
    var list = row.closest('#card-items');
    // after the drag image is taken: the moving rows (subtrees included) dim, and the row previews stay shut
    setTimeout(function () {
      if (!MV || !list) return;
      list.classList.add('mv-on');
      Array.prototype.forEach.call(list.querySelectorAll('.irow'), function (x) { var xi = x.getAttribute('data-item'); if (roots.some(function (r) { return underRoot(xi, r); })) x.classList.add('mvsrc'); });
    }, 0);
  }
  function mvOver(e) {
    if (!hasMv(e)) return;
    var t = e.target, list = own(t) && t.closest && t.closest('#card-items[data-view="list"] .plist'), row = list && t.closest('.irow');
    var d = row && list.contains(row) && VS ? mvDrop(list, row, e.clientY) : null;
    if (!d) { mvHide(); return; }
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    mvShow(list, d);
  }
  function mvDropped(e) {
    if (!hasMv(e)) return;
    e.preventDefault();
    var t = e.target, list = own(t) && t.closest && t.closest('#card-items[data-view="list"] .plist'), row = list && t.closest('.irow');
    var d = row && list.contains(row) && VS ? mvDrop(list, row, e.clientY) : null, roots = MV.roots;
    mvEnd();
    if (d) moveApply(roots, d.slot);
  }

  // "Add subtask": an input row one level in, right under the row the menu opened from (or atop
  // the item window's Subtasks for the window header); ui.sub = { item: parent, rk: that row's
  // key, val }. Title + Enter creates a task under the parent, its creator's like any task made here
  // (529), and keeps the row for the next sibling; Esc closes it and returns to the row.
  function subRowHtml(ind) {
    var it = VS.items[ui.sub.item];
    return '<div class="subrow" style="--ind:' + ind + '"><span class="ind">&#8627;</span><input type="text" id="tksub" data-keep autocomplete="off" value="' + esc(ui.sub.val) + '" placeholder="' + wsT("js.tk.sub.ph") + '" aria-label="' + esc(wsT("js.tk.sub.aria", it ? it.title : '')) + '">' +
      '<button type="button" class="ia"' + attr('act', 'sub-x') + ' aria-label="' + wsT("js.tk.dlg.cancel") + '"' + tipAttr(wsT("js.tk.dlg.cancel")) + '><svg class="i"><use href="#tki-x"/></svg></button></div>';
  }
  // after a render: the subtask row goes under its anchor (the item window draws its own)
  function placeSub() {
    if (!ui.sub) return;
    if (!VS.items[ui.sub.item]) { ui.sub = null; return; }
    if (ui.sub.rk === 'iw:' + ui.sub.item) return;
    var at = document.querySelector('.tk:not(#tkmenu) [data-rk="' + CSS.escape(ui.sub.rk) + '"]');
    if (!at) return;
    var ie = at.style.getPropertyValue('--ind') ? at : at.querySelector('[style*="--ind"]');
    at.insertAdjacentHTML('afterend', subRowHtml((ie ? Number(ie.style.getPropertyValue('--ind')) || 0 : 0) + 1));
  }
  function closeSub() {
    var rk = ui.sub && ui.sub.rk;
    ui.sub = null; render();
    var el = rk && document.querySelector('.tk [data-rk="' + CSS.escape(rk) + '"]');
    if (el && !el.matches('[tabindex], button, a[href]')) el = el.querySelector('[tabindex], button, a[href]');
    if (el) el.focus();
  }
  function createSub() {
    var s = ui.sub, title = $('tksub').value.trim();
    if (!s || !title) return;
    commit([['item.create', { kind: 'task', title: title, parent: s.item }]], null, function () { s.val = ''; });
  }
  // The edit mode's label picker: every label of the store's list, each a toggle; the picked
  // ids live in ui.iedit.labels so a re-render keeps them.
  function labelPickHtml(ed) {
    var ls = VS.labels || [];
    if (!ls.length) return '';
    return '<div class="lpick" role="group" aria-label="' + esc(wsT("js.tk.form.labels")) + '"><span class="muted">' + wsT("js.tk.form.labels") + '</span>' + ls.map(function (l) {
      var on = ed.labels.indexOf(l.id) >= 0;
      return labelToggle(l, on, 'ilabel', ' aria-pressed="' + on + '"');
    }).join('') + '</div>';
  }
  // One label toggle chip (the edit mode's and the labels step's); aria is its state attribute.
  function labelToggle(l, on, act, aria) {
    return '<button type="button" class="chip lbl' + (on ? ' on' : '') + '"' + attr('act', act) + attr('label', l.id) + aria + '><span class="ldot" style="background:' + esc(l.color) + '"></span>' + esc(l.name) + '</button>';
  }
  // The item menu's labels step (a list row's label icon, the property card's labels button): the
  // quick-add picker's checklist (labelChecklist) over the item's current labels with the step's
  // toggles laid over (MN.lset: label id -> wanted on, labelsOver). A toggle only records the
  // user's pick (m-ltog -> labelStepRedraw); the toggles are one write when the menu closes
  // (labelPending, called by closeMenu), applied to the item's labels as they are then, none
  // without a toggle or when they change nothing. So a label another viewer adds while the step is
  // open, or a write still in flight from the last close, is kept: only the picked labels move. A
  // refused write leaves the item as the server holds it, the row never drew the pick. With no
  // labels in the store it says so, and an admin gets the store settings' label dialog.
  function labelStepHtml(it) {
    if (!(VS.labels || []).length) return '<p class="mempty">' + wsT("js.tk.labels.empty") + '</p>' + (VS.viewer.admin ? msep() + mi('m-ladd', esc(wsT("js.tk.new.labels.add")), {}, { icon: 'plus' }) : '');
    return labelChecklist(labelsOver(labelBase(it), MN.lset));
  }
  // [store, item id] -> each in-flight write's own label picks, laid over the live labels.
  // Settling one write removes only its picks, leaving any others still in flight.
  var LPEND = {};
  function labelBase(it) { return (LPEND[JSON.stringify([ui.store, it.id])] || []).reduce(function (ls, set) { return labelsOver(ls, set); }, it.labels); }
  // A labels step's write (labelPending's events): pending for its item until it lands or is refused.
  function labelWrite(ev, then) {
    var id = ev[0][1].item, key = JSON.stringify([ui.store, id]), set = labelPicks(labelBase(VS.items[id]), ev[0][1].labels);
    var pending = LPEND[key] || (LPEND[key] = []);
    pending.push(set);
    function settled() { pending.splice(pending.indexOf(set), 1); if (!pending.length) delete LPEND[key]; }
    commit(ev, then, settled, settled);
  }
  // Labels cur with the picks set (label id -> wanted on) laid over, in the store's list order
  // (labels no longer listed drop).
  function labelsOver(cur, set) {
    return (VS.labels || []).map(function (l) { return l.id; }).filter(function (x) {
      return set && Object.prototype.hasOwnProperty.call(set, x) ? !!set[x] : (cur || []).indexOf(x) >= 0;
    });
  }
  // Picks set with lid flipped from how the step draws it over labels cur (labelsOver).
  function labelFlip(set, cur, lid) {
    set = set || {};
    set[lid] = labelsOver(cur, set).indexOf(lid) < 0;
    return set;
  }
  // The picks (labelsOver's set) that turn labels from into labels to: the ones added and dropped.
  function labelPicks(from, to) {
    var set = {};
    (from || []).forEach(function (x) { if ((to || []).indexOf(x) < 0) set[x] = false; });
    (to || []).forEach(function (x) { if ((from || []).indexOf(x) < 0) set[x] = true; });
    return set;
  }
  // Whether labels a and b hold the same listed labels.
  function sameLabels(a, b) {
    function key(l) { return (l || []).filter(function (x) { return !!labelOf(x); }).sort().join(' '); }
    return key(a) === key(b);
  }
  // The write closing menu m owes: its toggles over the item's current labels, null when it has
  // none, they change nothing, or the item or the edit right is gone.
  function labelPending(m) {
    var it = m.kind === 'item' && m.step === 'labels' && m.lset && VS && VS.items[m.item];
    if (!it || !canEdit(it)) return null;
    var base = labelBase(it), picked = labelsOver(base, m.lset);
    return sameLabels(picked, base) ? null : [['item.edit', { item: it.id, labels: picked }]];
  }
  // The store label dialog from the labels step: the pick is written first, the dialog opens once
  // that write returns (a written batch closes any open dialog).
  function labelDialog(arg) {
    var ev = labelPending(MN);
    MN.lset = null;
    closeMenu(false);
    if (ev) labelWrite(ev, function () { openDialog('slabel', arg); }); else openDialog('slabel', arg);
  }
  // The labels step after a write: the property card drew again, so the step re-anchors on its new
  // button, redraws over the written item, and keeps focus on the toggled chip. It closes when the
  // item or the viewer's edit right is gone.
  function labelStepRedraw() {
    // the opener drew again: the property card's #iw-plabels, or a list row's label icon inside the row MN.back names
    var it = VS.items[MN.item], bk = MN.back && document.querySelector(MN.back);
    if (bk && !bk.matches('[data-act="labels"]')) bk = bk.querySelector('[data-act="labels"]');
    if (!bk || !it || !canEdit(it)) return closeMenu(false);
    // expanded first: a row's label icon shows only while hovered or expanded, and the rect needs it shown
    bk.setAttribute('aria-expanded', 'true');
    MN.backEl = bk; MN.rect = bk.getBoundingClientRect();
    $('tkmenu').innerHTML = menuHtml();
    placeMenu();
    var f = (MN.lab && $('tkmenu').querySelector('[data-act="m-ltog"][data-label="' + CSS.escape(MN.lab) + '"]')) || $('tkmenu').querySelector('[data-mi]');
    if (f) f.focus({ preventScroll: true });
  }
  // Each draft has its own key so other items and stores cannot overwrite it. Storage may
  // be disabled or full; the cached copy still works for the lifetime of this page.
  function draftBucket(store) { return ui.itemDrafts[store] || (ui.itemDrafts[store] = Object.create(null)); }
  function draftKey(store, item) { return PFX + 'itemDraft.' + encodeURIComponent(JSON.stringify([store, item])); }
  function removeItemDraft(store, item) {
    draftBucket(store)[item] = null;
    try { localStorage.removeItem(draftKey(store, item)); } catch (err) { /* storage unavailable */ }
  }
  function validItemDraft(d, item) {
    return d && d.item === item && typeof d.title === 'string' && typeof d.origTitle === 'string' &&
      typeof d.body === 'string' && typeof d.seen === 'string' && typeof d.project === 'string' &&
      typeof d.origProject === 'string' && Array.isArray(d.base) && Array.isArray(d.labels) &&
      Array.isArray(d.lorig) && Array.isArray(d.mpick) && (!d.attachments || Array.isArray(d.attachments));
  }
  function keepItemDraft() {
    var e = ui.iedit;
    if (!e || !ui.store) return;
    var bucket = draftBucket(ui.store);
    if (e.title !== e.origTitle || e.body !== e.seen || e.project !== e.origProject || !sameLabels(e.labels, e.lorig)) {
      e.attachments = (ui.eatt['iw-ebody'] || []).slice();
      bucket[e.item] = JSON.parse(JSON.stringify(e));
      try { localStorage.setItem(draftKey(ui.store, e.item), JSON.stringify(bucket[e.item])); } catch (err) { /* storage unavailable */ }
    } else removeItemDraft(ui.store, e.item);
  }
  function restoreItemDraft(store, item) {
    var bucket = draftBucket(store);
    if (!Object.prototype.hasOwnProperty.call(bucket, item)) {
      var saved = null;
      try { saved = JSON.parse(localStorage.getItem(draftKey(store, item))); } catch (err) { /* storage unavailable or corrupt */ }
      bucket[item] = validItemDraft(saved, item) ? saved : null;
    }
    var d = bucket[item];
    if (!d) return null;
    var e = JSON.parse(JSON.stringify(d));
    e.restored = true;
    ui.eatt['iw-ebody'] = (e.attachments || []).slice();
    return e;
  }
  // The item window's edit mode and a comment's edit in place.
  function startEdit(id) {
    if (AD.detailReady && !AD.detailReady(ui.store, id)) {
      var store = ui.store;
      showItem(id);
      AD.detail(store, [id], function () {
        if (ui.store === store && ui.win && ui.item === id) { render(); startEdit(id); }
      });
      return;
    }
    var it = VS.items[id];
    if (!it) return;
    if (!(ui.win && ui.item === id)) showItem(id);
    // seen and base pin the body revision the editor started from; body follows the textarea
    ui.iedit = { item: id, title: it.title, origTitle: it.title, body: it.body || '', seen: it.body || '', base: (it.bodyRev || []).slice(), project: it.project || '', origProject: it.project || '', labels: (it.labels || []).slice(), lorig: (it.labels || []).slice(), mpick: [] };
    delete ui.edpv['iw-ebody']; delete ui.eatt['iw-ebody'];
    render();
    if ($('iw-etitle')) $('iw-etitle').focus();
  }
  function endEdit() { if (ui.iedit) removeItemDraft(ui.store, ui.iedit.item); ui.iedit = null; render(); var b = $('tkwinbody').querySelector('.iw-more'); if (b) b.focus(); }
  function saveEdit() {
    var e = ui.iedit, it = e && VS.items[e.item];
    if (!it) return;
    var ep = { item: it.id }, cur = { title: $('iw-etitle').value, body: $('iw-ebody').value, project: $('iw-eproj').value };
    ['title', 'project'].forEach(function (f) { if (cur[f] !== (it[f] || '')) ep[f] = cur[f]; });
    // the body is judged against the revision loaded at startEdit, not the live one a concurrent
    // edit may have moved; sent with base, the store merges it three-way with edits since
    if (cur.body !== e.seen) { ep.body = cur.body; if (e.base.length) ep.base = e.base; }
    // the edit's label picks (what it added and dropped since startEdit) over the item's labels as
    // they are now, as the row edit's save: a label another viewer wrote meanwhile is kept; labels
    // the list no longer holds are dropped, so an edit never writes one
    var picked = labelsOver(it.labels, labelPicks(e.lorig, e.labels));
    if (!sameLabels(picked, it.labels)) ep.labels = picked;
    if (!('title' in ep) && !('body' in ep) && !('project' in ep) && !('labels' in ep)) { toast(wsT("js.tk.toast.unchanged")); return endEdit(); }
    if ('body' in ep) {
      var km = keptMentions(withPicks(it.mentions, e.mpick), ep.body), ers = refsIn(ep.body);
      if (km.length) ep.mentions = km;
      if (ers.length) ep.refs = ers;
      var eas = savedAtts('iw-ebody', ep.body);
      if (eas.length) ep.attachments = eas;
    }
    keepItemDraft();
    var store = ui.store, submitted = JSON.stringify(e);
    commit([['item.edit', ep]], null, function (results) {
      if (!results.length || results.some(function (r) { return r.status !== 'applied'; })) return;
      var bucket = draftBucket(store), d = bucket[e.item];
      if (d && JSON.stringify(d) === submitted) removeItemDraft(store, e.item);
      if (ui.iedit === e && JSON.stringify(e) === submitted) { removeItemDraft(store, e.item); ui.iedit = null; }
    });
  }
  function startCedit(cid) {
    var c = VS.comments[cid];
    if (!c) return;
    ui.cedit = { cid: cid, body: c.body, mpick: [] };
    delete ui.edpv.tkcedit; delete ui.eatt.tkcedit;
    render();
    var t = $('tkcedit');
    if (t) { t.focus(); t.setSelectionRange(t.value.length, t.value.length); }
  }
  function endCedit() {
    var cid = ui.cedit && ui.cedit.cid;
    ui.cedit = null; render();
    var b = cid && $('tkwinbody').querySelector('[data-act="cedit"][data-cid="' + CSS.escape(cid) + '"]');
    if (b) b.focus();
  }
  function saveCedit() {
    var e = ui.cedit, ocm = e && VS.comments[e.cid];
    if (!ocm) return;
    var cep = { comment: e.cid, body: $('tkcedit').value };
    if (cep.body === ocm.body) { toast(wsT("js.tk.toast.unchanged")); return endCedit(); }
    var ckm = keptMentions(withPicks(ocm.mentions, e.mpick), cep.body), cers = refsIn(cep.body);
    if (ckm.length) cep.mentions = ckm;
    if (cers.length) cep.refs = cers;
    var ceas = savedAtts('tkcedit', cep.body);
    if (ceas.length) cep.attachments = ceas;
    var store = ui.store, item = ui.item;
    commit([['comment.edit', cep]], null, function (results) {
      if (e.body !== cep.body || results.some(function (r) { return r.status !== 'applied'; })) return;
      if (ui.cedit === e) ui.cedit = null;
      var view = storeViews.get(store), parked = view && view.drafts.get(item);
      if (parked && parked.cedit === e) {
        parked.cedit = null; parked.edits = null;
        if (!hasThreadDraft(parked)) view.drafts.delete(item);
      }
    });
  }

  // Kanban drop: only the viewer's own live assignment moves, by the own status menu's rules
  // (ownStatusOpts: done closes, a refused choice says why); an org superior's wrap-up of someone
  // else's card goes through that card's menu.
  function dropOn(item, col) {
    var v = memberOf(viewerOf(ui.store)), r = VS.items[item] && VS.items[item].assignments.map(A).filter(function (x) { return x.to === v && x.state === 'live'; })[0];
    if (!r) return toast(wsT("js.tk.toast.notmine"));
    // a topic has no status to move; a hidden item offers no status actions (canStatus)
    if (col === r.status || VS.items[item].kind === 'topic' || VS.items[item].hidden) return;
    var o = ownStatusOpts(r).filter(function (x) { return x.s === col; })[0];
    if (!o) return toast(wsT("js.tk.toast.notstatus", esc(stLabel(col))));
    if (o.dis) return toast(esc(o.why));
    if (col === 'done') return commit([['item.close', { item: item }]]);
    commit([['item.status', { item: item, status: col }]]);
  }

  // --------------------------------------------------------------- sync actions

  // The apply path (panel collapse, leaving the page, switching stores, the Sync button):
  // the adapter closes the open batch, pushes, and fetches; `quiet` skips the toast.
  function syncNow(name, quiet, then) {
    AD.sync(name, function (r) {
      r = r || {};
      if (!quiet) {
        var got = r.received || 0;
        if (r.error) toast(wsT("js.tk.toast.syncfail", esc(r.error)));
        else if (r.noRemote) toast(wsT("js.tk.toast.noremote"));
        else if (r.offline) toast(wsT("js.tk.toast.offline"));
        else toast(got ? wsTn("js.tk.toast.synced.late", got, r.pushed || 0) : wsT("js.tk.toast.synced", r.pushed || 0));
      }
      if (then) then(r);
    });
  }
  // The immediate check when a store comes on screen (its drawer opens, its page is entered,
  // its viewer changes); what it brings arrives through onChange, and done() runs once it
  // landed.
  function checkNow(name, done) { AD.check(name, done); }

