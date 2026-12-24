  // The wiki as the Items panel's card spec (panelHtml), or the narrow layout's Wiki tab (paneHtml).
  function cardWiki(v, narrow) {
    var st = wk();
    if (st.paused) {
      st.paused = false;
      // Refresh only previously loaded content. A missing page needs
      // wkPull's initial read so a 404 can still open the new-page editor.
      if (st.list !== null) {
        wkReread(st, ui.store, 'list');
        if (st.pages) wkReread(st, ui.store, 'pages');
        if (st.doc || st.docErr) wkReread(st, ui.store, 'doc');
      }
    }
    wkPull(st);
    var none = st.list !== null && !st.list.length && !(st.edit && st.edit.newWiki), body;
    if (narrow) {
      body = none ? wkEmptyHtml(false) : !st.name ? '<div class="wk-empty"><p class="muted">' + esc(wsT("js.tk.loading")) + '</p></div>' :
        '<div class="wk-nartree"><button type="button" class="wk-tsel"' + attr('act', 'wk-ntree') + ' aria-expanded="' + st.ntree + '">' + wkIc('tree') + '<span>' + esc(wsT("js.tk.wk.tree.aria")) + '</span><code>' + esc(st.edit && st.edit.isNew ? wsT("js.tk.wk.new.title") : st.page || '') + '</code>' + wkIc('chev', 'cv') + '</button>' +
        (st.ntree ? '<nav class="wk-tree" id="wktree" aria-label="' + esc(wsT("js.tk.wk.tree.aria")) + '">' + wkTreeHtml() + '</nav>' : '') + '</div><div class="wk-page" id="wkpage">' + wkPageHtml() + '</div>';
      return { tools: wkTools(true), body: body, id: 'card-wiki', cls: '', bodyCls: 'wk-nbody' };
    }
    if (none) return { tools: wkTools(false), body: wkEmptyHtml(false), id: 'card-items', cls: 'panel', bodyCls: 'wk-body notree' };
    if (!st.name) return { tools: wkTools(false), body: '<div class="wk-empty"><p class="muted">' + esc(wsT("js.tk.loading")) + '</p></div>', id: 'card-items', cls: 'panel', bodyCls: 'wk-body notree' };
    body = '<nav class="wk-tree" id="wktree" aria-label="' + esc(wsT("js.tk.wk.tree.aria")) + '">' + wkTreeHtml() + '</nav><div class="wk-page" id="wkpage">' + wkPageHtml() + '</div>';
    return { tools: wkTools(false), body: body, id: 'card-items', cls: 'panel', bodyCls: 'wk-body' + (st.tree ? '' : ' notree') + (ui.page ? ' wide' : '') };
  }
  // After a draw: the page and tree keep their scroll (a page just opened starts at the top), a
  // wiki: link in any rendered text gets its mark, and the flash runs once.
  function wkAfterDraw(body, scroll) {
    var st = ui.store ? wk() : null;
    ['wkpage', 'wktree'].forEach(function (k) { if ($(k)) {
      if (st && st.top && k === 'wkpage') scroll[k] = 0;
      if (scroll[k] || ui.docking) $(k).scrollTop = scroll[k] || 0;
    } });
    wkMarkLinks(body);
    if (st) { st.flash = false; st.top = false; }
  }
  function wkMarkLinks(root) {
    if (!AD.wiki || !root) return;
    var st = ui.store ? wk() : null;
    Array.prototype.forEach.call(root.querySelectorAll('a[data-wiki][data-page]'), function (a) {
      var name = a.getAttribute('data-wiki'), path = a.getAttribute('data-page'), miss = !!(st && st.name === name && st.pages && !wkHas(st, path));
      a.classList.add('wlink'); a.classList.toggle('miss', miss);
      if (!a.querySelector('svg.i')) a.insertAdjacentHTML('afterbegin', wkIc('book'));
      a.setAttribute('title', 'wiki:' + name + '/' + path + (miss ? ' (' + wsT("js.tk.wk.missing") + ')' : ''));
    });
  }
  // An HTML page (kind html) shows in the daemon's sandboxed iframe markup (doc.html, inserted
  // as given: the sandbox attribute is the host's), kept in the layer #tkframe outside the
  // subtree render() replaces. An iframe reloads whenever it is detached, so a frame drawn into
  // the page would restart the page's scripts on every draw. The read view leaves an empty
  // slot (.wk-fslot) in the page area instead, and after every draw wkFrameSync puts the layer
  // over it. The frame belongs to one key (store, wiki, path, commit): a draw that keeps the
  // key keeps the same iframe element; a draw without the slot (the item window, the editor or
  // refused-save view, the drawer closed, another panel, or the page's own menus open over it)
  // hides the layer. Standalone keeps that frame until the key changes. A managed
  // sheet releases the browsing context when hidden so scripts cannot outlive
  // the visible wiki. The next visible draw uses the same host markup. Nothing listens for
  // the frame's messages: the host takes none from a wiki page.
  var WKF = { key: '', slot: null, ro: null };
  function wkFrameKey() {
    var st = ui.store && ui.wiki[ui.store], d = st && st.doc;
    return d && d.kind === 'html' && d.html ? JSON.stringify([ui.store, st.name, d.path, d.commit]) : '';
  }
  // root: the subtree the draw filled, or null when nothing of the store shows
  function wkFrameSync(root) {
    var L = $('tkframe'), key = wkFrameKey(), st = key ? wk() : null, slot = null;
    if (key && root && !ui.win && !st.more && !st.pick) slot = root.querySelector('.wk-fslot');
    if (slot && slot.getAttribute('data-fkey') !== key) slot = null;
    if (ui.docking && !slot) key = '';
    if (WKF.key !== key && WKF.key) { L.innerHTML = ''; WKF.key = ''; }
    if (slot && !WKF.key) { L.innerHTML = st.doc.html; WKF.key = key; }
    WKF.slot = slot;
    L.hidden = !slot;
    // the slot moves and resizes with the drawer's opening, the layout, and the window
    // (an outer frame resizing this page fires its resize), not only with a draw
    if (WKF.ro) WKF.ro.disconnect();
    if (!slot) WKF.ro = null;
    if (slot && window.ResizeObserver) {
      WKF.ro = WKF.ro || new ResizeObserver(wkFramePlace);
      for (var n = slot; n && n !== document.body; n = n.parentElement) WKF.ro.observe(n);
    }
    wkFramePlace();
    trackerActivity(); // every render ends here: the drawer, page and window flags are settled
  }
  function wkClips(n) { var cs = window.getComputedStyle(n); return cs.overflowX !== 'visible' || cs.overflowY !== 'visible'; }
  // The layer covers the slot's box, clipped to what its scrolling and clipping ancestors show
  // (the drawer's clip while it opens).
  function wkFramePlace() {
    if (!WKF.slot || !(ui.page || (ui.docking ? ui.active : ui.open || ui.win))) return;
    window.wsReadPhase(wkFrameRead, { owner: 'tracker', key: 'wiki-frame' });
  }
  function wkFrameRead() {
    if (!(ui.page || (ui.docking ? ui.active : ui.open || ui.win))) return;
    var L = $('tkframe'), s = WKF.slot;
    if (!s || L.hidden) return;
    var r = s.getBoundingClientRect(), t = r.top, l = r.left, b = r.bottom, rt = r.right;
    for (var n = s.parentElement; n && n !== document.body; n = n.parentElement) {
      if (!wkClips(n)) continue;
      var q = n.getBoundingClientRect();
      t = Math.max(t, q.top); l = Math.max(l, q.left); b = Math.min(b, q.bottom); rt = Math.min(rt, q.right);
    }
    window.wsWritePhase(function () {
      if (WKF.slot !== s) return;
      var S = L.style;
      S.left = r.left + 'px'; S.top = r.top + 'px'; S.width = r.width + 'px'; S.height = r.height + 'px';
      S.clipPath = b > t && rt > l ? 'inset(' + (t - r.top) + 'px ' + (r.right - rt) + 'px ' + (r.bottom - b) + 'px ' + (l - r.left) + 'px)' : 'inset(50%)';
    }, { owner: 'tracker', key: 'wiki-frame' });
  }
  // The panel shows the wiki: the Items | Wiki switch in the wide layouts, the Wiki tab when narrow.
  function wkShow() { if (ui.layout === 'narrow') { tabState().narrow = 'wiki'; } else wk().mode = tabState().narrow = 'wiki'; }
  // An edit is dirty when its text left where it started: the page's text, the seeded heading of
  // a new page (seed; orig stays '' as the conflict view's merge base), or the refused-save
  // "theirs" text after Edit again.
  function wkDirty(ed) { return !!ed && ed.text !== (ed.seed !== undefined ? ed.seed : ed.orig); }
  // Asked before a navigation that drops the wiki edit; false keeps the editor, draft, and page.
  // Cancel, Esc, and taking theirs drop the draft on purpose and do not ask.
  async function wkLeaveOk(opener) {
    var store = ui.store, open = ui.open, page = ui.page, st = wk(), ed = st.edit;
    if (!wkDirty(ed)) return true;
    var text = ed.text, path = ed.newPath, mode = st.mode, selected = tabState().narrow, conflict = st.conflict;
    if (!(await window.wsConfirm(wsT("js.tk.wk.leave"), { opener: opener }))) return false;
    return ui.store === store && ui.open === open && ui.page === page && wk() === st &&
      st.mode === mode && tabState().narrow === selected && st.conflict === conflict &&
      st.edit === ed && ed.text === text && ed.newPath === path;
  }
  async function wkOpenPage(name, path, opener) {
    if (await wkLeaveOk(opener)) wkGoPage(name, path);
  }
  function wkGoPage(name, path) {
    var st = wk();
    path = wkCanon(path); // the page list and the read answer the canonical path
    st.creating = false; st.edit = null; st.conflict = null; st.more = false; st.pick = false; st.ntree = false;
    if (st.name !== name) { st.name = name; st.pages = null; st.q = ''; }
    st.page = path; st.doc = null; st.docErr = null; st.flash = true; st.top = true;
    // a link into a wiki the store does not have yet starts that wiki with this page
    if (st.list && !st.list.some(function (w) { return w.name === name; })) { st.pages = { paths: [], commit: '' }; wkStartEdit(path, true, true); return; }
    if (st.pages && !wkHas(st, path)) { wkStartEdit(path, true, false); return; }
    wkShow();
    render();
  }
  async function wkOpenLink(name, path, opener) {
    var win = ui.win, item = ui.item;
    if (!(await wkLeaveOk(opener)) || ui.win !== win || ui.item !== item) return;
    if (win) closeItemWindow();
    wkGoPage(name, path);
  }
  function wkStartEdit(path, isNew, newWiki) {
    var st = wk();
    st.creating = false; st.conflict = null; st.more = false; st.pick = false; st.ntree = false;
    delete ui.edpv['wk-ebody']; delete ui.eatt['wk-ebody'];
    var seed = wkSeed(path);
    if (isNew) st.edit = { path: path, isNew: true, newWiki: !!newWiki, base: st.pages ? st.pages.commit : '', text: seed, orig: '', seed: seed, newPath: path, note: false };
    else st.edit = { path: path, isNew: false, newWiki: false, base: st.doc.commit, text: st.doc.content, orig: st.doc.content, newPath: '', note: false };
    wkShow();
    render();
    var f = $(isNew && (!path || path.slice(-1) === '/') ? 'wk-epath' : 'wk-ebody');
    if (f) {
      f.focus({ preventScroll: true });
      var at = f.value.length, body = isNew && wkIsHtml(path) ? f.value.indexOf('\n</body>') : -1;
      if (body >= 0) at = body;
      if (f.id === 'wk-ebody') { try { f.setSelectionRange(at, at); } catch (x) { /* not a text field */ } }
    }
  }
  function wkCancel() {
    var st = wk();
    if (!st.edit) return;
    var ed = st.edit;
    st.edit = null; st.conflict = null;
    if (ed.newWiki) { st.name = null; st.page = null; st.pages = null; st.doc = null; st.list = null; }
    else if (ed.isNew) { st.page = wkHas(st, 'index') ? 'index' : (st.pages && st.pages.paths[0]) || null; st.doc = null; }
    render();
  }
  function wkCreate(opener) {
    var st = wk(), name = ($('wk-wname') ? $('wk-wname').value : st.wname).trim(), first = ($('wk-wfirst') ? $('wk-wfirst').value : st.wfirst).trim().replace(/^\/+|\/+$/g, '') || 'index';
    st.wname = name; st.wfirst = first;
    if (!WK_NAME.test(name) || name.length > WK_NAME_MAX) return toast(esc(wsT("js.tk.wk.toast.name")));
    if (st.list && st.list.some(function (w) { return w.name === name; })) return wkOpenPage(name, first, opener);
    st.name = name; st.pages = { paths: [], commit: '' }; st.page = first; st.doc = null; st.docErr = null;
    wkStartEdit(first, true, true);
  }
  function wkSave() {
    var st = wk(), ed = st.edit, store = ui.store, name = st.name;
    if (!ed || st.saving || !name) return;
    var box = $('wk-ebody');
    if (box) ed.text = box.value;
    var path = ed.isNew ? wkNewPath($('wk-epath') ? $('wk-epath').value : ed.newPath) : ed.path;
    if (!path) return toast(esc(wsT("js.tk.wk.toast.path")));
    if (ed.isNew && wkHas(st, path)) return toast(esc(wsT("js.tk.wk.toast.exists", path)));
    st.saving = true; render();
    AD.wiki.save(store, name, { base: ed.newWiki ? '' : ed.base, newWiki: !!ed.newWiki, op: 'write', path: path, content: ed.text, attachments: wkIsHtml(path) ? [] : savedAtts('wk-ebody', ed.text) }, function (res) {
      st.saving = false;
      var live = ui.wiki[store] === st && st.edit === ed; // the editor this save left from still shows
      if (res.ok) {
        toast(esc(wsT(res.merged ? "js.tk.wk.saved.merged" : "js.tk.wk.saved", wkSha(res.commit))) + (res.warnings || []).map(function (w) { return '<br>' + esc(w); }).join(''));
        if (live) { st.edit = null; st.conflict = null; st.page = path; st.flash = true; st.top = true; }
        // what the save changed is re-read on the next draw of this store's wiki
        st.list = null; st.pages = null; st.doc = null; st.docErr = null;
        render(); return;
      }
      if (!live) { if (!res.conflict) toast(esc(wsT("js.tk.wk.toast.fail", res.error))); return; }
      if (res.conflict) { st.conflict = { c: res.conflict, mine: ed.text, orig: ed.orig }; st.full = false; render(); return; }
      toast(esc(wsT("js.tk.wk.toast.fail", res.error))); render();
    });
  }
  async function wkAct(k, a) {
    var st = wk();
    if (k === 'wk-mode') { st.mode = tabState().narrow = a.getAttribute('data-mode'); st.pick = st.more = false; render(); }
    else if (k === 'wk-pickopen') { st.pick = !st.pick; st.more = false; render(); }
    else if (k === 'wk-pick') {
      var name = a.getAttribute('data-wiki');
      if (name !== st.name) {
        if (!(await wkLeaveOk(a))) return;
        st.name = name; st.pages = null; st.page = null; st.doc = null; st.docErr = null; st.edit = null; st.conflict = null; st.q = ''; st.creating = false;
      }
      st.pick = false; render();
    }
    else if (k === 'wk-newwiki') {
      if (!(await wkLeaveOk(a))) return;
      st.pick = false; st.creating = true; st.edit = null; st.conflict = null; st.wname = '';
      render(); if ($('wk-wname')) $('wk-wname').focus();
    }
    else if (k === 'wk-cancelnew') { st.creating = false; render(); }
    else if (k === 'wk-create') return wkCreate(a);
    else if (k === 'wk-open') return wkOpenPage(st.name, a.getAttribute('data-path'), a);
    else if (k === 'wk-fold') { var fk = st.name + ':' + a.getAttribute('data-dir'); st.closed[fk] = !st.closed[fk]; render(); }
    else if (k === 'wk-tree') { st.tree = !st.tree; render(); }
    else if (k === 'wk-ntree') { st.ntree = !st.ntree; render(); }
    else if (k === 'wk-qclear') { st.q = ''; render(); if ($('wksearch')) $('wksearch').focus(); }
    else if (k === 'wk-more') { st.more = !st.more; st.pick = false; render(); }
    else if (k === 'wk-edit') { if (st.doc) wkStartEdit(st.page, false, false); }
    else if (k === 'wk-newpage') { if (st.name) wkStartEdit(st.page && st.page.indexOf('/') >= 0 ? st.page.slice(0, st.page.lastIndexOf('/') + 1) : '', true, false); }
    else if (k === 'wk-save') wkSave();
    else if (k === 'wk-cancel') wkCancel();
    else if (k === 'wk-copy' || k === 'wk-copymine') {
      var text = k === 'wk-copymine' ? st.conflict.mine : a.getAttribute('data-text');
      st.more = false;
      copyText(text, a.parentNode, function (ok) { toast(esc(ok ? wsT("js.toast.copied", k === 'wk-copymine' ? wsT("js.tk.wk.yours") : text) : wsT("js.tk.win.copyfail"))); if (k === 'wk-copy') render(); });
    }
    else if (k === 'wk-agent') {
      st.more = false;
      if (XTAB.chat) { if (ui.layout === 'narrow') tabState().narrow = 'chat'; else tabState().side = 'chat'; }
      else toast(esc(wsT("js.tk.wk.history.tools")));
      render();
    }
    else if (k === 'wk-theirs') { var c = st.conflict.c; st.conflict = null; st.edit = null; st.doc = null; st.docErr = null; toast(esc(wsT("js.tk.wk.reloaded", wkSha(c.theirs)))); wkReload(st); render(); }
    else if (k === 'wk-again') {
      var cf = st.conflict;
      st.conflict = null;
      st.edit = { path: cf.c.path || st.page, isNew: !cf.c.theirs, newWiki: !cf.c.theirs, base: cf.c.theirs || '', text: cf.mine, orig: cf.c.theirsText || '', newPath: cf.c.path || st.page, note: !!cf.c.theirs };
      delete ui.edpv['wk-ebody'];
      render();
      if ($('wk-ebody')) $('wk-ebody').focus();
    }
    else if (k === 'wk-full') { st.full = !st.full; render(); }
  }

  // The store settings: the store-wide values that are not roles, apart from the roles-event
  // dialog so they can be found. Every member reads them here; an admin's Edit opens the
  // setting's own dialog.
  function settingsHtml(admin) {
    function row(label, value, act) {
      return '<div class="srow"><span class="slabel">' + label + '</span><span class="sval">' + value + '</span>' + (admin ? btn(act, wsT("js.tk.act.edit"), {}) : '') + '</div>';
    }
    var prio = VS.priority.names.map(function (x, i) { return i === VS.priority.default ? wsT("js.tk.team.default", esc(x)) : esc(x); }).join(' &lt; ');
    var ls = VS.labels || [];
    var labels = '<div class="srow"><span class="slabel">' + wsT("js.tk.set.labels") + '</span><span class="sval">' + (ls.length ? '' : '<span class="muted">' + wsT("js.tk.set.labels.none") + '</span>') + '</span>' +
      (admin ? btn('slabel', wsT("js.tk.set.labels.add"), {}) : '') + '</div>' + (ls.length ? '<ul class="slabels">' + ls.map(function (l) {
        return '<li>' + labelChip(l) + (admin ? '<span class="grow"></span>' + btn('slabel', wsT("js.tk.act.edit"), { label: l.id }) + btn('slabel-rm', wsT("js.tk.set.labels.remove"), { label: l.id }) : '') + '</li>';
      }).join('') + '</ul>' : '');
    return '<div class="tkset"><h3>' + wsT("js.tk.set.title") + '</h3><p class="muted">' + (admin ? wsT("js.tk.set.intro.admin") : wsT("js.tk.set.intro.member")) + '</p>' +
      row(wsT("js.tk.set.prio"), prio, 'sprio') + row(wsT("js.tk.set.att"), esc(fmtSize(VS.attachments.max_bytes)), 'satt') + labels + '</div>';
  }

  function cardTeam(v) {
    var me = VS.members[v] || {}, R = VS.viewer.reach, levels = {}, oi = orgIndex(VS.orgs, VS.members), ot = oi.tree;
    Object.keys(R).forEach(function (k) { levels[R[k]] = (levels[R[k]] || 0) + 1; });
    var summary = wsT("js.tk.team.summary", esc(VS.admins.join(', ')), VS.viewer.lead ? wsT("js.tk.team.lead", esc(VS.viewer.lead)) : wsT("js.tk.team.root"),
      Object.keys(R).length ? wsT("js.tk.team.reach", Object.keys(levels).map(function (d) { return wsT("js.tk.team.reachat", levels[d], d); }).join(', ')) : wsT("js.tk.team.nofollowers"));
    function shortKey(k) {
      var w = String(k).split(/\s+/), b = w[1] || w[0];
      if (String(k).length <= 32) return String(k);
      return (w[1] ? w[0] + ' ' : '') + b.slice(0, 8) + '\u2026' + b.slice(-8);
    }
    function keyLine(k, rev) {
      return '<div class="kline' + (rev ? ' rev' : '') + '"><code' + tipAttr(k) + '>' + esc(shortKey(k)) + '</code>' + (rev ? '<span class="chip sm flag">' + wsT("js.tk.team.key.revoked") + '</span>' : '') +
        '<button type="button" class="idcopy"' + attr('act', 'idcopy') + attr('id', k) + ' aria-label="' + esc(wsT("js.tk.team.key.copy.aria")) + '"' + tipAttr(k) + '><svg class="i"><use href="#tki-copy"/></svg><span>' + wsT("js.tk.team.key.copy") + '</span></button></div>';
    }
    function rowHtml(id, descCount, shut) {
      var m = VS.members[id], open = !!ui.mdet[ui.store + '|' + id], isLead = descCount > 0;
      var headed = oi.headToOrg[id], near = headed ? null : oi.nearestOrg(id);
      var orgBadge = headed ? '<span class="chip sm tk-org-badge">' + esc(headed.name) + '</span>' : '';
      var chips = orgBadge + (id === v ? '<span class="chip sm you">' + wsT("js.tk.team.you") + '</span>' : '') +
        (m.admin ? '<span class="chip sm admin">' + wsT("js.tk.team.admin") + '</span>' : '') +
        (id === VS.viewer.lead ? '<span class="chip sm">' + wsT("js.tk.team.yourlead") + '</span>' : '') +
        (R[id] ? '<span class="chip sm" title="' + wsT("js.tk.team.levels.tip") + '">L' + R[id] + '</span>' : '') +
        (m.joined ? '<span class="chip sm" title="' + wsT("js.tk.team.joined.tip", esc(alias(m.joined))) + '">' + wsT("js.tk.team.joined") + '</span>' : '') +
        (m.revoked.length ? '<span class="chip sm flag" title="' + wsT("js.tk.team.revoked.tip") + '">' + wsT("js.tk.team.revoked", m.revoked.length) + '</span>' : '') +
        ((VS.clones[id] || []).length > 1 ? '<span class="chip sm" title="' + wsT("js.tk.team.clones.tip") + '">' + wsT("js.tk.team.clones", VS.clones[id].length) + '</span>' : '');
      var cnt = isLead ? '<span class="tk-org-cnt">' + esc(shut ? wsTn("js.tk.team.subcount.shut", descCount) : wsTn("js.tk.team.subcount", descCount)) + '</span>' : '';
      var tg = isLead ? '<button type="button" class="tk-org-tg"' + attr('act', 'ofold') + attr('who', id) + ' aria-expanded="' + (shut ? 'false' : 'true') + '" aria-label="' + esc(wsT(shut ? "js.tk.team.expand" : "js.tk.team.collapse")) + '"><svg viewBox="0 0 12 12"><path d="M2 4l4 4 4-4"/></svg></button>' : '<span></span>';
      var l2Parts = [];
      if (near) l2Parts.push('<span class="unit">' + esc(near.name) + '</span>');
      if (m.profile && m.profile.org && (!headed || m.profile.org !== headed.name) && (!near || m.profile.org !== near.name)) {
        l2Parts.push(isLead && !near ? '<span class="unit">' + esc(m.profile.org) + '</span>' : esc(m.profile.org));
      }
      var org = l2Parts.length ? l2Parts.join(' &middot; ') + ' &middot; ' : '';
      return '<div class="tk-org-nd' + (id === v ? ' me' : '') + '">' + tg + avHtml(id) +
        '<span class="tk-org-l1"><span class="nm">' + esc(m.name) + '</span>' + chips + '</span>' +
        '<span class="tk-org-rt">' + cnt + '<button type="button" class="ia mdet"' + attr('act', 'mdet') + attr('who', id) + ' aria-expanded="' + (open ? 'true' : 'false') + '" aria-label="' + esc(wsT("js.tk.team.details")) + '"' + tipAttr(wsT("js.tk.team.details")) + '><svg class="i"><use href="#tki-more"/></svg></button></span>' +
        '<span class="tk-org-l2">' + org + '<code>' + esc(id) + '</code></span></div>' +
        (open ? '<div class="mdetails">' + m.keys.map(function (k) { return keyLine(k, false); }).join('') + m.revoked.map(function (x) { return keyLine(x.key, true); }).join('') +
          (id === v || me.admin ? '<div>' + btn('profile', wsT("js.tk.team.editprofile"), { who: id }) + '</div>' : '') + '</div>' : '');
    }
    function node(n) {
      if (n.cycle) return '<li>' + wsT("js.tk.team.cycle", esc(n.id)) + '</li>';
      var shut = n.children.length > 0 && !!ui.ofold[ui.store + '|' + n.id];
      return '<li' + (shut ? ' class="shut"' : '') + '>' + rowHtml(n.id, n.count, shut) +
        (n.children.length ? '<ul>' + n.children.map(node).join('') + '</ul>' : '') + '</li>';
    }
    var h = '<p class="r2" style="margin:0 0 8px">' + summary + '</p>';
    if (VS.rolesProblems.length) h += '<p class="err">' + wsT("js.tk.team.problems", esc(VS.rolesProblems.join('; '))) + '</p>';
    if (ot.roots.length) h += '<ul class="tk-org">' + ot.roots.map(node).join('') + '</ul>';
    if (ot.unplaced.length) {
      h += '<div class="tk-unas"><h4>' + esc(wsT("js.tk.team.unplaced")) + ' <span>' + esc(me.admin ? wsTn("js.tk.team.unplaced.count", ot.unplaced.length) : wsTn("js.tk.team.unplaced.short", ot.unplaced.length)) + '</span></h4>' +
        ot.unplaced.map(function (id) { return rowHtml(id, 0, false); }).join('') + '</div>';
    }
    if (ot.removed.length) h += '<p class="r2 tk-org-gone">' + wsT("js.tk.team.removed", esc(ot.removed.join(', '))) + '</p>';
    if (ot.unreachable.length) h += '<p class="err">' + wsT("js.tk.team.unreachable", esc(ot.unreachable.join(', '))) + '</p>';
    var adminBtn = me.admin ? '<button type="button" class="btn mini"' + attr('act', 'admin') + tipAttr(wsT("js.tk.team.adminbtn.tip")) + '>' + wsT("js.tk.team.adminbtn") + '</button>' : '';
    h += '<div class="toolbar tk-org-tb">' + adminBtn + (X.teamTools ? X.teamTools(ui.store, VS, H) : '') +
      '<span class="muted">' + (me.admin ? wsT("js.tk.team.isadmin") : wsT("js.tk.team.notadmin")) + '</span></div>';
    h += settingsHtml(!!me.admin);
    var nMem = Object.keys(VS.members).filter(function (id) { return !VS.members[id].removed; }).length;
    var spec = card(wsT("js.tk.tab.org"), wsTn("js.tk.team.members", nMem), h, '', 'card-org');
    if (me.admin) {
      spec.tools = '<span class="chip">' + spec.chip + '</span>' +
        '<button type="button" class="btn mini tk-org-edit"' + attr('act', 'org-edit') + tipAttr(wsT("js.tk.team.editorg.tip")) + '><svg class="i"><use href="#tki-pen"/></svg>' + esc(wsT("js.tk.team.editorg")) + '</button>' +
        '<span class="grow"></span>';
    }
    return spec;
  }

  function kindFilter(it) { return ui.kind === 'request' ? !!it.pending.length : ui.kind === 'claimable' ? !!it.claimable : ui.kind === 'all' || it.kind === ui.kind; }
  function itemFilter(it) {
    if (!kindFilter(it)) return false;
    var s = it.status;
    if (ui.status === 'hidden') return it.hidden;
    if (it.hidden && !showHidden()) return false;
    if (ui.status === 'open') return it.hidden || !wrapped(s);
    if (ui.status === 'done' || ui.status === 'in-review' || ui.status === 'dropped') return s === ui.status;
    if (ui.status === 'blocked') return s === 'blocked' || it.rollup.blocked.length;
    if (ui.status === 'idea') return s === 'idea';
    return true;
  }
  function sel(id, val, list) {
    return '<select id="' + id + '">' + list.map(function (x) {
      var k = Array.isArray(x) ? x[0] : x, l = Array.isArray(x) ? x[1] : x;
      return '<option value="' + esc(k) + '"' + (k === val ? ' selected' : '') + '>' + esc(l) + '</option>';
    }).join('') + '</select>';
  }
  function itemFilterBar(kindOnly) {
    return wsT("js.tk.filter.kind") + ' ' + sel('f-kind', ui.kind, [['all', wsT("js.tk.filter.all")], ['task', kindName('task')], ['topic', kindName('topic')], ['request', wsT("js.tk.filter.request")], ['claimable', wsT("js.tk.filter.claimable")]]) +
      (kindOnly ? '' : ' ' + wsT("js.tk.filter.status") + ' ' + sel('f-status', ui.status, [['all', wsT("js.tk.filter.all")], ['open', wsT("js.tk.filter.open")], ['idea', stLabel('idea')], ['blocked', stLabel('blocked')], ['in-review', stLabel('in-review')], ['done', stLabel('done')], ['dropped', stLabel('dropped')], ['hidden', wsT("js.tk.chip.hidden")]]));
  }
  function cardActivity() {
    if (AD.history && !AD.history(ui.store)) return card(wsT('js.tk.tab.activity'), '', historyLoading(), '', 'card-activity');
    var chip = wsT("js.tk.activity.chip", VS.stats.events, VS.stats.flagged) + (VS.stats.concurrent ? ', ' + wsT("js.tk.row.nconcurrent", VS.stats.concurrent) : ''), m = modeOf('activity');
    if (m !== 'list') return card(wsT("js.tk.tab.activity"), chip, modeBody('activity', m), picker('activity'), 'card-activity', m);
    var rows = (VS.historyEvents || VS.events).filter(function (n) { return (!ui.act.flagged || n.status !== 'applied') && (!ui.act.conc || n.markers.length); }), cap = 50, shown = rows.slice(-cap).reverse();
    var h = lastWrite();
    h += '<div class="toolbar">' + actChips() + '<span class="grow"></span><span class="muted">' + wsT("js.tk.activity.shown", shown.length, rows.length) + '</span></div>';
    h += shown.length ? '<ul class="plain">' + shown.map(function (n) { return evLine(n, false); }).join('') + '</ul>' : '<div class="empty">' + wsT("js.tk.activity.empty") + '</div>';
    return card(wsT("js.tk.tab.activity"), chip, h, picker('activity'), 'card-activity', m);
  }
  // The Activity filters "flagged only" and "concurrent only": toggle chips with the look of the
  // card's mode chips (list / activity timeline), the accent when on.
  function actChips() {
    return [['flagged', "js.tk.activity.flagged"], ['conc', "js.tk.activity.conc"]].map(function (x) {
      var on = !!ui.act[x[0]];
      return '<button type="button" class="btn mini' + (on ? ' primary' : '') + '" aria-pressed="' + on + '"' + attr('act', 'actf') + attr('f', x[0]) + attr('fk', 'actf:' + x[0]) + '>' + wsT(x[1]) + '</button>';
    }).join('');
  }
  function lastWrite() {
    if (!ui.last) return '';
    return '<div class="lastact">' + wsT("js.tk.activity.last", ui.last.map(function (n) {
      return esc(n.alias) + ' ' + esc(n.type) + ' ' + (n.status === 'applied' ? '<span class="chip st-done">' + wsT("js.tk.activity.applied") + '</span>' : '<span class="chip flag">' + esc(n.status) + '</span> ' + esc(n.reason));
    }).join('; ')) + '</div>';
  }

