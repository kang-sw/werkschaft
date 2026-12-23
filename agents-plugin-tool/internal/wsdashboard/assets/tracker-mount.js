  // ---------------------------------------------------------------- mount

  // The icons the renderer draws, under its own ids (tki-*) so a host sprite never collides.
  var SPRITE = '<svg width="0" height="0" style="position:absolute" aria-hidden="true">' +
    '<symbol id="tki-back" viewBox="0 0 16 16"><path d="M10 3.5L5.5 8l4.5 4.5"/></symbol>' +
    '<symbol id="tki-trash" viewBox="0 0 16 16"><path d="M2.5 4.5h11M6.5 4.5V2.8h3v1.7M4 4.5l.7 8.7h6.6l.7-8.7M6.6 7v4M9.4 7v4"/></symbol>' +
    '<symbol id="tki-chev" viewBox="0 0 16 16"><path d="M4 6l4 4 4-4"/></symbol>' +
    '<symbol id="tki-up" viewBox="0 0 16 16"><path d="M4 10l4-4 4 4"/></symbol>' +
    '<symbol id="tki-tasks" viewBox="0 0 16 16"><path d="M2.5 4.2l1.4 1.4 2.4-2.6M2.5 10.2l1.4 1.4 2.4-2.6M8.5 4.6h5M8.5 10.6h5"/></symbol>' +
    '<symbol id="tki-plus" viewBox="0 0 16 16"><path d="M8 3v10M3 8h10"/></symbol>' +
    '<symbol id="tki-minus" viewBox="0 0 16 16"><path d="M4 8h8"/></symbol>' +
    '<symbol id="tki-x" viewBox="0 0 16 16"><path d="M4 4l8 8M12 4l-8 8"/></symbol>' +
    '<symbol id="tki-accept" viewBox="0 0 16 16"><path d="M3.2 8.4l3 3 6.6-7"/></symbol>' +
    '<symbol id="tki-decline" viewBox="0 0 16 16"><circle cx="8" cy="8" r="5.6"/><path d="M5.9 5.9l4.2 4.2M10.1 5.9l-4.2 4.2"/></symbol>' +
    '<symbol id="tki-chat" viewBox="0 0 16 16"><path d="M2.8 3.8h10.4v6.8H7.4l-2.8 2.4v-2.4H2.8z"/></symbol>' +
    '<symbol id="tki-confirm" viewBox="0 0 16 16"><path d="M1.8 8.6l2.8 2.8 5.6-6M7.6 11.2l.4.2 6.2-6.6"/></symbol>' +
    '<symbol id="tki-reject" viewBox="0 0 16 16"><path d="M5.6 4L2.8 6.8l2.8 2.8"/><path d="M2.8 6.8h6.6a3.6 3.6 0 0 1 0 7.2H6.6"/></symbol>' +
    '<symbol id="tki-return" viewBox="0 0 16 16"><path d="M13 13V9.4a2.8 2.8 0 0 0-2.8-2.8H3.4M6.4 3.6l-3 3 3 3"/></symbol>' +
    '<symbol id="tki-close" viewBox="0 0 16 16"><rect x="2.4" y="2.4" width="11.2" height="11.2" rx="2.4"/><path d="M5.2 8.2l2 2 3.6-3.8"/></symbol>' +
    '<symbol id="tki-split" viewBox="0 0 16 16"><circle cx="4" cy="3.6" r="1.6"/><circle cx="4" cy="12.4" r="1.6"/><circle cx="12" cy="8" r="1.6"/><path d="M4 5.2v5.6M4 7.2c0 1 1 1.6 2.4 1.2l4-.5"/></symbol>' +
    '<symbol id="tki-handoff" viewBox="0 0 16 16"><circle cx="5.6" cy="5" r="2.2"/><path d="M1.8 13.4c.4-2.6 2-3.8 3.8-3.8 1 0 1.9.3 2.6 1M9.6 9.8h4.8M12.4 7.8l2 2-2 2"/></symbol>' +
    '<symbol id="tki-status" viewBox="0 0 16 16"><circle cx="8" cy="8" r="5.6"/><path d="M8 2.4a5.6 5.6 0 0 1 0 11.2z" fill="currentColor"/></symbol>' +
    '<symbol id="tki-assign" viewBox="0 0 16 16"><circle cx="6.4" cy="5" r="2.4"/><path d="M2 13.6c.4-2.8 2.2-4 4.4-4s4 1.2 4.4 4M12.6 4.6v4M10.6 6.6h4"/></symbol>' +
    '<symbol id="tki-withdraw" viewBox="0 0 16 16"><path d="M3.2 8h9.6M6.4 4.8L3.2 8l3.2 3.2"/></symbol>' +
    '<symbol id="tki-warn" viewBox="0 0 16 16"><path d="M8 2.4l6 10.8H2z"/><path d="M8 6.6v3M8 11.4v.05"/></symbol>' +
    '<symbol id="tki-search" viewBox="0 0 16 16"><circle cx="7" cy="7" r="4.4"/><path d="M10.3 10.3l3.4 3.4"/></symbol>' +
    '<symbol id="tki-list" viewBox="0 0 16 16"><path d="M5.6 4h8M5.6 8h8M5.6 12h8M2.3 4h.1M2.3 8h.1M2.3 12h.1"/></symbol>' +
    '<symbol id="tki-tree" viewBox="0 0 16 16"><path d="M2.4 3.4h6M4.6 3.4v9.2M4.6 8h2.6M4.6 12.6h2.6M9 8h4.6M9 12.6h4.6"/></symbol>' +
    '<symbol id="tki-kanban" viewBox="0 0 16 16"><rect x="2" y="3" width="3.2" height="10" rx=".8"/><rect x="6.4" y="3" width="3.2" height="6.4" rx=".8"/><rect x="10.8" y="3" width="3.2" height="8.2" rx=".8"/></symbol>' +
    '<symbol id="tki-timeline" viewBox="0 0 16 16"><path d="M2 2.4v11.2M4.6 4.6h5M7.2 8h6.4M4.6 11.4h4"/></symbol>' +
    '<symbol id="tki-calendar" viewBox="0 0 16 16"><rect x="2.2" y="3.4" width="11.6" height="10.2" rx="1.6"/><path d="M2.2 6.8h11.6M5.4 2v2.8M10.6 2v2.8"/></symbol>' +
    '<symbol id="tki-bell" viewBox="0 0 16 16"><path d="M8 2.6a3.6 3.6 0 0 0-3.6 3.6v2.4L3 10.8h10l-1.4-2.2V6.2A3.6 3.6 0 0 0 8 2.6zM6.6 12.8a1.5 1.5 0 0 0 2.8 0"/></symbol>' +
    '<symbol id="tki-team" viewBox="0 0 16 16"><circle cx="5.6" cy="5.4" r="2.1"/><path d="M1.8 13c.3-2.4 1.8-3.6 3.8-3.6s3.5 1.2 3.8 3.6"/><circle cx="11.2" cy="6" r="1.7"/><path d="M10.6 9.6c1.8-.1 3.2.9 3.6 3"/></symbol>' +
    '<symbol id="tki-activity" viewBox="0 0 16 16"><path d="M1.8 8h3l1.6-4.6 3 9 1.6-4.4h3.2"/></symbol>' +
    '<symbol id="tki-more" viewBox="0 0 16 16"><circle cx="3.4" cy="8" r="1.3" fill="currentColor" stroke="none"/><circle cx="8" cy="8" r="1.3" fill="currentColor" stroke="none"/><circle cx="12.6" cy="8" r="1.3" fill="currentColor" stroke="none"/></symbol>' +
    '<symbol id="tki-send" viewBox="0 0 16 16"><path d="M2.5 8L13.5 2.8 10.6 13.4 7.6 9.1z"/><path d="M7.6 9.1l5.9-6.3"/></symbol>' +
    '<symbol id="tki-flag" viewBox="0 0 16 16"><path d="M3.6 14V2.6M3.6 3h8.4l-1.8 3 1.8 3H3.6"/></symbol>' +
    '<symbol id="tki-tag" viewBox="0 0 16 16"><path d="M2.6 2.6h5.2l5.8 5.8-5.2 5.2-5.8-5.8z"/><circle cx="5.6" cy="5.6" r="1.1"/></symbol>' +
    '<symbol id="tki-pen" viewBox="0 0 16 16"><path d="M10.6 2.8l2.6 2.6-7.6 7.6-3.2.6.6-3.2z"/></symbol>' +
    '<symbol id="tki-copy" viewBox="0 0 16 16"><rect x="5.5" y="5.5" width="8" height="8" rx="1.2"/><path d="M10.5 3.5v-.3a.7.7 0 0 0-.7-.7H3.2a.7.7 0 0 0-.7.7v6.6a.7.7 0 0 0 .7.7h.3"/></symbol>' +
    '<symbol id="tki-page" viewBox="0 0 16 16"><path d="M9.5 2.5h4v4M13.5 2.5L8 8M11.5 9.5v3.2a.8.8 0 0 1-.8.8H3.3a.8.8 0 0 1-.8-.8V5.3a.8.8 0 0 1 .8-.8h3.2"/></symbol>' +
    // the wiki (cardWiki)
    '<symbol id="tki-book" viewBox="0 0 16 16"><path d="M8 4.2C6.6 3 4.6 2.6 2.4 2.8v9.6c2.2-.2 4.2.2 5.6 1.4 1.4-1.2 3.4-1.6 5.6-1.4V2.8C11.4 2.6 9.4 3 8 4.2zM8 4.2v9.6"/></symbol>' +
    '<symbol id="tki-doc" viewBox="0 0 16 16"><path d="M4 2.4h5.2L12 5.2v8.4H4z"/><path d="M9 2.6v2.8h2.8M6 8.4h4M6 10.8h4"/></symbol>' +
    '<symbol id="tki-folder" viewBox="0 0 16 16"><path d="M2 4.2h4l1.4 1.6H14v6.7H2z"/></symbol>' +
    '<symbol id="tki-sidebar" viewBox="0 0 16 16"><rect x="2.2" y="2.8" width="11.6" height="10.4" rx="1.4"/><path d="M6.2 2.8v10.4"/></symbol>' +
    '<symbol id="tki-history" viewBox="0 0 16 16"><path d="M2.8 8a5.2 5.2 0 1 0 1.6-3.8"/><path d="M2.6 2.6v2.6h2.6M8 5.2V8l2 1.4"/></symbol>' +
    '<symbol id="tki-link" viewBox="0 0 16 16"><path d="M6.8 9.2a2.6 2.6 0 0 0 3.7 0l2-2a2.6 2.6 0 0 0-3.7-3.7l-.8.8M9.2 6.8a2.6 2.6 0 0 0-3.7 0l-2 2a2.6 2.6 0 0 0 3.7 3.7l.8-.8"/></symbol>' +
    '<symbol id="tki-reload" viewBox="0 0 16 16"><path d="M13 8a5 5 0 1 1-1.5-3.6"/><path d="M12 2v2.8H9.2"/></symbol>' +
    '<symbol id="tki-eye" viewBox="0 0 16 16"><path d="M1.6 8s2.4-4 6.4-4 6.4 4 6.4 4-2.4 4-6.4 4-6.4-4-6.4-4z"/><circle cx="8" cy="8" r="1.8"/></symbol>' +
    '</svg>';

  function el(tag, props, html) {
    var n = document.createElement(tag);
    Object.keys(props).forEach(function (k) { n.setAttribute(k, props[k]); });
    if (html) n.innerHTML = html;
    return n;
  }
  function buildDom() {
    var b = document.body;
    b.appendChild(el('div', { class: 'tk-sprite', 'aria-hidden': 'true' }, SPRITE));
    b.appendChild(el('div', { class: 'tk tk-drawer', id: 'tkdrawer' },
      '<div class="tk-dr-in"><div class="tk-dr-clip" id="tkclip"><div class="tk tk-dr-sheet" id="tksheet" tabindex="-1" role="region" aria-label="' + wsT("js.tk.aria.store") + '"><div class="tk-dr-body" id="tkbody"></div></div></div>' +
      '<div class="tk-handles" id="tkhandles"></div></div>'));
    O.pageParent.appendChild(el('main', { class: 'tk tk-spage', id: 'tkpage', role: 'region', 'aria-label': wsT("js.tk.aria.page"), hidden: '' }));
    b.appendChild(el('div', { class: 'tk tk-wkframe', id: 'tkframe', hidden: '' })); // an HTML wiki page's frame (wkFrameSync)
    b.appendChild(el('div', { class: 'tk tk-iwin-back', id: 'tkwin', hidden: '' }, '<div class="iwin" role="dialog" aria-modal="true" tabindex="-1"><div class="iwin-in" id="tkwinbody"></div></div>' +
      '<ul class="tk-mpop" id="tkmpop" role="listbox" aria-label="' + wsT("js.tk.composer.mention.tip") + '" hidden></ul>'));
    b.appendChild(el('dialog', { class: 'tk tk-dlg', id: 'tkdlg' }));
    b.appendChild(el('dialog', { class: 'tk tk-pm', id: 'tkpm' }));
    b.appendChild(el('dialog', { class: 'tk tk-dlg tk-orged', id: 'tkorged' }, '<div id="tkorged-body"></div>'));
    // a page without the shared toast stack (the tracker mockup) gets the renderer's own
    if (!window.WsToast) b.appendChild(el('div', { class: 'tk tk-toast', id: 'tktoast', hidden: '' }));
    b.appendChild(el('div', { class: 'tk tk-tip', id: 'tktip', role: 'tooltip', hidden: '' }));
    b.appendChild(el('div', { class: 'tk tk-menu', id: 'tkmenu', role: 'menu', hidden: '' }));
    // the range and label pickers' discard capsule: outside the menu, which clips its children
    b.appendChild(el('button', { type: 'button', class: 'tk tk-mcap', id: 'tkcap', hidden: '' }, '<svg class="i"><use href="#tki-trash"/></svg><span>' + wsT("js.tk.menu.discard") + '</span>'));
    if (O.qsSlot) O.qsSlot.appendChild(el('span', { class: 'tk tk-qswrap' },
      '<button class="btn tk-qsbtn" id="tkqs" title="' + wsT("js.tk.qs.tip") + ' (Ctrl+K / /)" aria-label="' + wsT("js.tk.qs.tip") + '" aria-controls="cq-modal" aria-expanded="false"><svg class="i"><use href="#tki-search"/></svg></button>'));
  }
  // Delegated handlers act only on the renderer's own nodes, so the host page's clicks,
  // changes, and keys stay the host's.
  function own(t) { return !!(t && t.closest && t.closest('.tk')); }
  // the editor (editorHtml's wrapper) a drag is over, when it is one
  function edDrop(e) { return e.target.closest ? e.target.closest('.tked[data-ed]') : null; }
  function hasFiles(e) { return !!e.dataTransfer && Array.prototype.indexOf.call(e.dataTransfer.types || [], 'Files') >= 0; }
  // the files a clipboard or a drop carries
  function filesOf(dt) {
    if (!dt) return [];
    if (dt.items && dt.items.length) return Array.prototype.map.call(dt.items, function (it) { return it.kind === 'file' ? it.getAsFile() : null; }).filter(Boolean);
    return Array.prototype.slice.call(dt.files || []);
  }

  // A store image (an attachment, or a wiki's image) fails while its store is busy: the daemon
  // answers 503 while a fetch or push holds the store, and a script never sees an image's
  // status. A failed one loads again after IMG_RETRY_MS, with a query the daemon ignores so
  // the browser does not reuse the failure, up to IMG_RETRIES times per element; an element a
  // redraw replaced meanwhile is left alone.
  var imageRetries = new Map();
  var IMG_RETRY_MS = 1500, IMG_RETRIES = 3;
  var IMG_ROUTE = /^\/tracker\/stores\/[^/]+\/(wiki\/[^/]+\/)?attachments\/[^/]+$/;
  function imgRetry(e) {
    var img = e.target;
    if (!img || img.tagName !== 'IMG') return;
    var u;
    try { u = new URL(img.src, location.href); } catch (x) { return; }
    if (u.origin !== location.origin || !IMG_ROUTE.test(u.pathname)) return;
    var n = +(img.getAttribute('data-tk-retry') || 0);
    if (n >= IMG_RETRIES) return;
    img.setAttribute('data-tk-retry', String(n + 1));
    var managed = ui.docking && ($('tksheet').contains(img) || $('tkpage').contains(img));
    if (managed && (!viewing() || imageRetries.has(img))) return;
    var timer = setTimeout(function () {
      if (managed) imageRetries.delete(img);
      if (!img.isConnected || (managed && !viewing())) return;
      u.searchParams.set('retry', String(n + 1));
      img.src = u.pathname + u.search;
    }, IMG_RETRY_MS);
    if (managed) imageRetries.set(img, timer);
  }

  // The scroll adapter follows any visible Tracker surface, including
  // the active global card and overlays. Only an uncovered drawer needs
  // the height observer. Wiki placement follows its live slot. These
  // document leases leave cleanup writes intact. The separate tracker-view
  // lease cancels pending sheet reads and writes on suspension.
  var trackerScrollLease = null, trackerDrawerLease = null, trackerWikiLease = null;
  function trackerSurfaceOpen() {
    return !!(ui.page || (ui.docking ? ui.active : ui.open || ui.win) || tipFor || HV || MP || MN);
  }
  function trackerActivity() {
    if (ui.syncWidth) ui.syncWidth();
    if (trackerScrollLease) trackerScrollLease.sync('tracker-surface');
    if (trackerDrawerLease) trackerDrawerLease.sync('tracker-surface');
    if (trackerWikiLease) trackerWikiLease.sync('tracker-surface');
  }
  function installTrackerLeases(drawerObserver, drawerTargets, onDrawerActive) {
    var L = window.wsActivityLease;
    trackerScrollLease = L.register({ owner: 'tracker', surface: 'scroll adapter',
      releaseCondition: 'every tracker surface closed | document hidden', isActive: trackerSurfaceOpen });
    trackerScrollLease.addListener(document, 'scroll', trackerScroll, true);
    if (drawerObserver) {
      trackerDrawerLease = L.register({ owner: 'tracker', surface: 'drawer observer',
        releaseCondition: 'drawer closed or covered by store page | document hidden',
        isActive: function () { return !!(ui.open && !ui.page && (!ui.docking || ui.active)); }, onActive: onDrawerActive });
      drawerTargets.forEach(function (target) { if (target) trackerDrawerLease.observe(drawerObserver, target); });
    }
    // any scroller moving the wiki frame's slot (capture: scroll does not bubble)
    trackerWikiLease = L.register({ owner: 'tracker', surface: 'wiki frame scroll',
      releaseCondition: 'wiki frame has no slot | drawer, store page and item window closed | document hidden',
      isActive: function () { return !!(WKF.slot && (ui.page || (ui.docking ? ui.active : ui.open || ui.win))); } });
    trackerWikiLease.addListener(window, 'scroll', wkFramePlace, true);
  }

  // Scroll adapters only record intent. Each concern shares the document scheduler.
  var trackerScrollTargets = new Set();
  function trackerScroll(e) {
    trackerScrollTargets.add(e.target);
    window.wsReadPhase(trackerScrollRead, { owner: 'tracker', key: 'scroll' });
  }
  function trackerScrollRead() {
    var targets = Array.from(trackerScrollTargets); trackerScrollTargets.clear();
    if (!document.hidden && (ui.width || (!ui.docking && ui.win)) && targets.some(function (t) {
      return t && t.nodeType === 1 && t.closest('.tk');
    })) readTrackerPositions();
    var menu = MN, close = !document.hidden && menu && menu.kind === 'item' &&
      targets.some(function (target) { return !(target.nodeType === 1 && $('tkmenu').contains(target)); }) && openerMoved();
    if (!document.hidden && (ui.docking ? viewingTabs() : ui.page || ui.open || ui.win)) placeShownMore();
    if (!document.hidden && MP) mentionScroll();
    window.wsWritePhase(function () {
      if (tipFor) hideTip();
      insHide();
      if (close && MN === menu) closeMenu(false);
    }, { owner: 'tracker', key: 'scroll-cleanup' });
  }

  function listen() {
    // A click outside the store drawer closes it; tracker overlays, handles,
    // dialogs, and confirmation modals count as inside. Skip while a tracker
    // menu is open so menuOutside handles that click first.
    document.addEventListener('click', function (e) {
      var t = e.target;
      if (!ui.open || MN || !t || !t.closest) return;
      if (ui.docking && t.closest('[data-launch], .gal-plus, .gal-dot.empty')) return;
      if (t.closest('#tkdrawer, #tkclip, #tkhandles, #tkmenu, #tkcap, #tkwin, #tkdlg, #tkpm, #tkorged, #tkqs, .ws-confirm, #harness-popover, .wsm-pop') || own(t)) return;
      var harness = $('harness-popover');
      if (harness && window.WsModelPicker?.owns(harness, t)) return;
      collapse();
    }, true);
    document.addEventListener('click', function (e) {
      var t = e.target;
      if (mentionBox(t)) mentionSync(); // a click into an @token opens it, elsewhere in the box closes it
      else if (MP && !(t.closest && t.closest('#tkmpop, #cmention'))) mentionClose();
      // a click outside the menu closes it; a click on its own opener toggles it shut (menuOutside)
      if (menuOutside(e, t)) return;
      if (!own(t)) return;
      if (t === $('tkwin') && (!ui.docking || ui.page)) { closeItemWindow(); return; } // the backdrop
      if (t === $('tkorged')) { closeOrgEditor(false); return; } // the org-editor backdrop
      if (t.closest('#tkqs')) { window.WsCommandModalOwner?.trigger('search-button', 'open'); return; }
      var h = t.closest('.tk-handle[data-handle]');
      if (h) { openStore(h.getAttribute('data-handle')); return; }
      var fb = t.closest('.tk-fold[data-fold]');
      if (fb) { foldStore(fb.getAttribute('data-fold')); return; }
      // a wiki: link in rendered text (the daemon marks it data-wiki / data-page) opens that page in the panel
      var wl = t.closest('a[data-wiki][data-page]');
      if (wl && AD.wiki) { e.preventDefault(); wkOpenLink(wl.getAttribute('data-wiki'), wl.getAttribute('data-page'), wl); return; }
      // the wiki's menus close on a click elsewhere in the tracker
      if (AD.wiki && ui.store && wk().pick && !t.closest('.wk-pickw')) { wk().pick = false; render(); }
      if (AD.wiki && ui.store && wk().more && !t.closest('.wk-more')) { wk().more = false; render(); }
      var a = t.closest('[data-act]');
      if (a) {
        e.preventDefault(); e.stopPropagation();
        var k = a.getAttribute('data-act'), d = { item: a.getAttribute('data-item'), who: a.getAttribute('data-who'), op: a.getAttribute('data-op'), req: a.getAttribute('data-req'), cid: a.getAttribute('data-cid'), label: a.getAttribute('data-label') };
        // selection mode: a row part's picker (partHtml) gives way to the row's own click, as the part did before it had one
        var prow = mselOn() && a.classList.contains('rp') && a.closest('#card-items .irow');
        if (prow) mselClick(prow, e);
        else if (k.indexOf('wk-') === 0) wkAct(k, a);
        else if (k === 'tk-dock') ui.docking.dock(ui.dockStore);
        else if (k === 'tk-float') ui.docking.float(ui.dockStore);
        else if (k === 'win-close') closeItemWindow();
        else if (k === 'detail-retry' && AD.retryDetail) AD.retryDetail(ui.store, ui.item);
        else if (k === 'history-retry' && AD.retryHistory) AD.retryHistory(ui.store);
        else if (k === 'page-back') leavePage();
        else if (k === 'afold') { ui.aopen = ui.aopen === ui.item ? null : ui.item; render(); }
        else if (k === 'menu') itemMenu(d.item, a);
        else if (k === 'mstatus') itemMenu(d.item, a, null, { statusOnly: true });
        else if (k.indexOf('m-') === 0) { if (MN) menuAct(k, a); }
        else if (STEPS[k]) itemMenu(d.item, a, null, { step: k, op: d.op, who: d.who, req: d.req });
        else if (k === 'edit') { closeMenu(false); startEdit(d.item); }
        else if (k === 'iedit-save') saveEdit();
        else if (k === 'ilabel' && ui.iedit) { var il = ui.iedit.labels, ix = il.indexOf(d.label); if (ix >= 0) il.splice(ix, 1); else il.push(d.label); keepItemDraft(); render(); }
        else if (k === 'lsearch') labelSearch(d.label);
        else if (k === 'tedit') startRowEdit(d.item, (a.closest('.irow') || a).getAttribute('data-rk'));
        else if (k === 'claimf') claimableFilter();
        else if (k === 'slabel-rm') labelRemove(d.label, a);
        else if (k === 'iedit-x' || k === 'iedit-discard') endEdit();
        else if (k === 'cedit') startCedit(d.cid);
        else if (k === 'cedit-save') saveCedit();
        else if (k === 'cedit-x') endCedit();
        else if (k === 'create') openNewRow();
        else if (k === 'ins') insOpen();
        else if (k === 'msel') { var mr = a.closest('.irow'); if (mr) mselClick(mr, e); }
        else if (k === 'msel-clear') { mselClear(); render(); }
        else if (k === 'mdet') { var mk = ui.store + '|' + d.who; ui.mdet[mk] = !ui.mdet[mk]; render(); }
        else if (k === 'ofold') { var ok = ui.store + '|' + d.who; ui.ofold[ok] = !ui.ofold[ok]; render(); }
        else if (k === 'org-edit') openOrgEditor();
        else if (k === 'oe-close') closeOrgEditor(false, a);
        else if (k === 'oe-expand') { if (ui.orged) { ui.orged.fold = {}; renderOrgEditor(); } }
        else if (k === 'oe-fold') { if (ui.orged && d.who) { ui.orged.fold[d.who] = !ui.orged.fold[d.who]; renderOrgEditor(); } }
        else if (k === 'oe-adm') { if (ui.orged && d.who) { delete ui.orged.errors._batch; orgEdToggleAdmin(ui.orged, d.who); renderOrgEditor(); } }
        else if (k === 'oe-undo') {
          if (ui.orged) {
            delete ui.orged.errors._batch;
            if (!orgEdUndo(ui.orged, a.getAttribute('data-key'))) {
              var ue = ui.orged.lastUndoErr;
              ui.orged.errors._batch = ue && ue.reason === 'already_head' ? wsT("js.tk.org.err.undo.head", ue.head, ue.other.name)
                : ue && ue.reason === 'dup_name' ? wsT("js.tk.org.err.undo.name", ue.other.name)
                : wsT("js.tk.org.err.undo.cycle");
            }
            renderOrgEditor();
          }
        }
        else if (k === 'oe-undo-all') { if (ui.orged) { orgEdUndoAll(ui.orged); renderOrgEditor(); } }
        else if (k === 'oe-save') orgEdSave();
        else if (k === 'oe-roles') {
          var rolesStore = ui.store;
          closeOrgEditor(false, a).then(function (closed) {
            if (closed && ui.store === rolesStore) openDialog('admin', {});
          });
        }
        else if (k === 'oe-org-new') {
          if (ui.orged) {
            var baseNm = wsT("js.tk.org.new.default"), tryNm = baseNm, nIdx = 2;
            while (orgEdNameClash(ui.orged, tryNm, '')) tryNm = baseNm + ' ' + (nIdx++);
            var cr = orgEdCreateOrg(ui.orged, tryNm, '');
            if (cr.ok) {
              delete ui.orged.errors._batch;
              ui.orged.editingOrg = cr.id;
              renderOrgEditor();
              var rni = $('tk-oe-rn');
              if (rni) { rni.focus(); rni.select(); }
            }
          }
        }
        else if (k === 'oe-org-ren') {
          if (ui.orged) {
            ui.orged.editingOrg = a.getAttribute('data-org');
            renderOrgEditor();
            var rni2 = $('tk-oe-rn');
            if (rni2) { rni2.focus(); rni2.select(); }
          }
        }
        else if (k === 'oe-org-del') {
          if (ui.orged) { delete ui.orged.errors._batch; orgEdDeleteOrg(ui.orged, a.getAttribute('data-org')); renderOrgEditor(); }
        }
        else if (k === 'oe-gone-tog') {
          if (ui.orged) { var goid = a.getAttribute('data-org'); ui.orged.goneOpen[goid] = !ui.orged.goneOpen[goid]; renderOrgEditor(); }
        }
        else if (k === 'oe-gone-open') {
          var itemStore = ui.store;
          if (d.item) closeOrgEditor(false, a).then(function (closed) {
            if (closed && ui.store === itemStore) showItem(d.item);
          });
        }
        else if (k === 'iw-ofold') {
          var fk0 = ui.store + '|' + d.item + '|' + a.getAttribute('data-key');
          ui.iwOrgFold[fk0] = a.getAttribute('aria-expanded') !== 'true';
          render();
        }
        else if (k === 'retarget-asg') {
          openPicker('assign', { item: d.item, retarget: { kind: 'assign', rule: a.getAttribute('data-rule'), root: a.getAttribute('data-root'), org: a.getAttribute('data-org') } }, a);
        }
        else if (k === 'retarget-cc') {
          openPicker('cc', { item: d.item, retarget: { kind: 'cc', org: a.getAttribute('data-org') } }, a);
        }
        else if (k === 'idcopy') copyId(a);
        else if (k === 'new-x') closeNewRow();
        else if (k === 'nchip') newMenu(a.getAttribute('data-step'), a, a.hasAttribute('data-ed'));
        else if (k === 'ned-x') endRowEdit();
        else if (k === 'nkind') { var nk0 = ui.nrow[ui.store]; if (nk0) nrowKind(nk0.kind === 'topic' ? 'task' : 'topic'); }
        else if (k === 'knew') openKnew();
        else if (k === 'knew-x') closeKnew();
        else if (k === 'sub-x') closeSub();
        else if (k === 'rib') openMenu({ kind: 'sync' }, a);
        else if (k === 'actf') { var af = a.getAttribute('data-f'); ui.act[af] = !ui.act[af]; render(); }
        else if (k === 'tab') {
          var tabs = tabState();
          tabs.narrow = a.getAttribute('data-tab');
          if (ui.layout !== 'narrow') tabs.side = tabs.narrow;
          ui.sel = null; render();
        }
        else if (k === 'today') {
          var ps = panelState(), set = a.getAttribute('data-set');
          ps.today = ps.today === set ? null : set;
          if (ps.today && !scopeHasToday(set, scopeOf(), panelMode(scopeOf()), memberOf(viewerOf(ui.store)))) ps.scope = TODAY_HOME[set];
          if (ui.layout === 'narrow') tabState().narrow = 'items';
          ui.sel = null; render();
        }
        else if (k === 'dlg-cancel') closeDialog();
        else if (k === 'open') showItem(d.item);
        else if (k === 'bref') showItem(d.item, a, d.cid);
        else if (k === 'tdrill') { // a team head's count: drill to that person's rows of it; the same count again, or the clear control, clears it
          var dps = panelState(), dset = a.getAttribute('data-set');
          dps.drill = !dset || (dps.drill && dps.drill.who === d.who && dps.drill.key === dset) ? null : { who: d.who, key: dset };
          ui.sel = null; render();
        }
        else if (k === 'scope') { panelState().scope = a.getAttribute('data-scope'); ui.sel = null; render(); }
        else if (k === 'pmode') { panelState().modes[scopeOf()] = a.getAttribute('data-mode'); dsSave('panel.modes', ui.pmodes); render(); }
        else if (k === 'rel-fold') { var rfs = panelState(), rk0 = a.getAttribute('data-set'); rfs.relFold = rfs.relFold || {}; rfs.relFold[rk0] = !rfs.relFold[rk0]; render(); }
        else if (k === 'closed-toggle') { var cps = panelState(); cps.closedOpen = !cps.closedOpen; ui.closedOpen[ui.store] = cps.closedOpen; dsSave('closed', ui.closedOpen); render(); }
        else if (k === 'tree-closed') { var to = panelState().treeOpen, pid = a.getAttribute('data-parent'); to[pid] = !to[pid]; render(); }
        else if (k === 'tfold') { var fk = ui.store + '|' + a.getAttribute('data-node'), fto = a.getAttribute('data-to'); if (fto) ui.tfold[fk] = fto; else delete ui.tfold[fk]; dsSave('tree.fold', ui.tfold); render(); }
        else if (k === 'wfold') { ui.wfold[ui.store + '|' + a.getAttribute('data-node')] = a.getAttribute('aria-expanded') !== 'true'; render(); }
        else if (k === 'trfold') { toggleThreadRun(a.getAttribute('data-run')); }
        else if (k === 'trfold-all') { toggleThreadAll(a.getAttribute('data-all') === 'open'); }
        else if (k === 'psearch-clear') { panelState().q = ''; render(); if ($('psearch')) $('psearch').focus(); }
        else if (k === 'show-hidden') { var sh = panelState(); sh.showHidden = !sh.showHidden; ui.sel = null; render(); }
        else if (k === 'cmode') { (ui.cmodes[ui.store] = ui.cmodes[ui.store] || {})[a.getAttribute('data-card')] = a.getAttribute('data-mode'); dsSave('card.modes', ui.cmodes); render(); }
        else if (k === 'cal') { ui.calMonth[a.getAttribute('data-card')] = a.getAttribute('data-month'); render(); }
        else if (k === 'sync') { syncNow(ui.store, false, function () { render(); }); }
        else if (k === 'reply') { ui.replyTo = d.cid; delete ui.edpv.cbox; render(); if ($('cbox')) $('cbox').focus(); }
        else if (k === 'reply-x') { ui.replyTo = null; render(); }
        else if (k === 'mention') mentionInsert();
        else if (k === 'ed-mode') edMode(a.getAttribute('data-ed'), a.getAttribute('data-mode'));
        else if (k === 'hstatus') setStatus(VS.items[d.item], a.getAttribute('data-status'), '');
        else if (k === 'hsub') startSub(d.item, 'iw:' + d.item);
        else if (k === 'asg-add') openAssign(d.item, a);
        else if (k === 'nread-all') { markRead(feedEntries(memberOf(viewerOf(ui.store))).map(function (x) { return x.key; })); render(); }
        else if (k === 'att-load') { if (CAPS.attach) { var lm = (ui.loaded[seenKey(ui.store)] = ui.loaded[seenKey(ui.store)] || {}), oid = a.getAttribute('data-oid'); lm[oid] = !lm[oid]; render(); } }
        else if (k === 'att-add') {
          var an = $('catt-name').value.trim(), asz = $('catt-size').value;
          if (!an || asz === '') return toast(wsT("js.tk.toast.attneeds"));
          ui.adraft.push({ oid: mockOid(an + '|' + asz), name: an, size: Number(asz), mime: mimeOf(an) }); render();
        }
        else if (k === 'att-x') { ui.adraft.splice(Number(a.getAttribute('data-idx')), 1); render(); }
        else if (k === 'register') openRegister();
        else if (k === 'store-menu') openMenu({ kind: 'store', store: a.getAttribute('data-store') }, a);
        else if (k === 'store-show') showStore(a.getAttribute('data-store'));
        else if (k === 'store-unreg') openDialog('unregister', { store: a.getAttribute('data-store') });
        else if (QUICK[k]) quick(k, a);
        else if (DIALOGS[k] || (X.dialogs && X.dialogs[k])) openDialog(k, d);
        else if (X.action) X.action(k, a, H);
        return;
      }
      // selection mode: a click on a list row toggles it, Shift adds a range (mselClick), rather than opening the item window
      var mrow = mselOn() && t.closest('#card-items .irow');
      if (mrow) { e.preventDefault(); mselClick(mrow, e); return; }
      // touch: a tap selects a row, which shows its actions and details as a hover would;
      // a tap on its title opens the item window
      var row = t.closest('.irow');
      if (row && lastPointer === 'touch' && !t.closest('a.title') && ui.sel !== row.getAttribute('data-rk')) {
        e.preventDefault(); ui.sel = row.getAttribute('data-rk'); render(); return;
      }
      if (row && !rowClick(row, t)) { e.preventDefault(); return; }
      var nk = t.closest('[data-nkey]');
      if (nk) markRead([nk.getAttribute('data-nkey')]); // a feed entry is read once clicked
      var it = clickItem(t);
      if (it) { e.preventDefault(); showItem(it.getAttribute('data-item'), t, nk && nk.getAttribute('data-nev')); return; }
      if (t.closest('a[href="#"]')) e.preventDefault();
      // a footnote link in rendered text scrolls to its note; following it would set the
      // hash, which is the store-page route (applyRoute)
      var fn = t.closest('.md a[href^="#"]');
      if (fn) { e.preventDefault(); var to = document.getElementById(decodeURIComponent(fn.getAttribute('href').slice(1))); if (to) to.scrollIntoView({ block: 'nearest' }); }
    });
