    // admin org-chart editor modal: Escape discard confirm, search, lead select, and native HTML5 drag-and-drop
    var oed = $('tkorged');
    function oeClearHover() {
      Array.prototype.forEach.call(oed.querySelectorAll('.tk-oe-row.ok, .tk-oe-row.bad, .tk-oe-rootz.ok'), function (n) { n.classList.remove('ok', 'bad'); });
      Array.prototype.forEach.call(oed.querySelectorAll('.tk-oe-refuse'), function (n) { n.remove(); });
    }
    oed.addEventListener('cancel', function (e) { e.preventDefault(); closeOrgEditor(false); });
    function oeSearchInput(e) {
      if (e.isComposing || !e.target || e.target.id !== 'tk-oe-q' || !ui.orged) return;
      ui.orged.q = e.target.value; renderOrgEditor();
    }
    oed.addEventListener('input', oeSearchInput);
    oed.addEventListener('compositionend', oeSearchInput);
    oed.addEventListener('change', function (e) {
      if (!ui.orged) return;
      var hsel = e.target && e.target.closest && e.target.closest('select[data-oe-head]');
      if (hsel) {
        delete ui.orged.errors._batch;
        var hres = orgEdStageOrgHead(ui.orged, hsel.getAttribute('data-oe-head'), hsel.value);
        if (!hres.ok) ui.orged.errors._batch = orgEdErrText({ code: hres.reason, target: hsel.value });
        renderOrgEditor();
        return;
      }
      var sel = e.target && e.target.closest && e.target.closest('select[data-oe-sel]');
      if (!sel) return;
      delete ui.orged.errors._batch;
      orgEdStageLead(ui.orged, sel.getAttribute('data-oe-sel'), sel.value);
      renderOrgEditor();
    });
    oed.addEventListener('keydown', function (e) {
      var rn = e.target && e.target.closest && e.target.closest('.tk-oe-rn[data-oe-rn]');
      if (!rn || !ui.orged || e.isComposing || e.keyCode === 229) return;
      if (e.key === 'Enter') {
        e.preventDefault();
        orgEdCommitRename(ui.orged, rn.getAttribute('data-oe-rn'), rn.value);
      } else if (e.key === 'Escape') {
        e.preventDefault(); e.stopPropagation();
        ui.orged.editingOrg = null;
        renderOrgEditor();
      }
    });
    oed.addEventListener('focusout', function (e) {
      var rn = e.target && e.target.closest && e.target.closest('.tk-oe-rn[data-oe-rn]');
      if (!rn || !ui.orged) return;
      var oid = rn.getAttribute('data-oe-rn');
      if (ui.orged.editingOrg === oid) orgEdCommitRename(ui.orged, oid, rn.value);
    });
    oed.addEventListener('dragstart', function (e) {
      e.stopPropagation();
      if (!ui.orged || (e.target && e.target.closest && e.target.closest('select, button, input'))) { e.preventDefault(); return; }
      var badge = e.target && e.target.closest && e.target.closest('.tk-org-badge[data-oe-org-drag]');
      if (badge) {
        var oid = badge.getAttribute('data-oe-org-drag');
        ui.orged.drag = oid;
        ui.orged.dragKind = 'org';
        ui.orged.refuse = null;
        if (e.dataTransfer) { e.dataTransfer.setData('text/plain', 'org:' + oid); e.dataTransfer.effectAllowed = 'move'; }
        oeClearHover();
        badge.classList.add('drag');
        return;
      }
      var row = e.target && e.target.closest && e.target.closest('.tk-oe-row[data-oe-id]');
      if (!row) return;
      var id = row.getAttribute('data-oe-id');
      ui.orged.drag = id;
      ui.orged.dragKind = 'member';
      ui.orged.refuse = null;
      if (e.dataTransfer) { e.dataTransfer.setData('text/plain', id); e.dataTransfer.effectAllowed = 'move'; }
      oeClearHover();
      Array.prototype.forEach.call(oed.querySelectorAll('.tk-oe-row.drag'), function (n) { n.classList.remove('drag'); });
      row.classList.add('drag');
    });
    oed.addEventListener('dragover', function (e) {
      e.stopPropagation();
      var ed = ui.orged;
      if (!ed || !ed.drag) return;
      var z = e.target && e.target.closest && e.target.closest('.tk-oe-rootz');
      var row = e.target && e.target.closest && e.target.closest('.tk-oe-row[data-oe-id]');
      if (ed.dragKind === 'org') {
        if (!row) { oeClearHover(); return; }
        var otid = row.getAttribute('data-oe-id');
        var curOrg = orgEdProjectedOrgs(ed)[ed.drag];
        if (!curOrg || curOrg.head === otid) { oeClearHover(); return; }
        var held = orgEdHeadOf(ed, otid);
        if (held && held.id !== ed.drag) {
          if (!row.classList.contains('bad')) {
            oeClearHover();
            row.classList.add('bad');
            row.insertAdjacentHTML('afterend', orgEdRefuseHtml({ kind: 'org_head', target: otid, otherName: held.name, orgName: curOrg.name }));
          }
          return;
        }
        if (!row.classList.contains('ok')) { oeClearHover(); row.classList.add('ok'); }
        e.preventDefault();
        if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
        return;
      }
      if (z) {
        if (!z.classList.contains('ok')) { oeClearHover(); z.classList.add('ok'); }
        e.preventDefault();
        if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
        return;
      }
      if (!row) { oeClearHover(); return; }
      var tid = row.getAttribute('data-oe-id');
      if (tid === ed.drag) { oeClearHover(); return; }
      if (orgEdIsInSubtree(orgEdProjectedLeads(ed), tid, ed.drag)) {
        if (!row.classList.contains('bad')) {
          oeClearHover();
          row.classList.add('bad');
          row.insertAdjacentHTML('afterend', orgEdRefuseHtml(ed.drag, tid));
        }
        return; // omit preventDefault so the browser refuses the drop
      }
      if (!row.classList.contains('ok')) { oeClearHover(); row.classList.add('ok'); }
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
    });
    oed.addEventListener('drop', function (e) {
      e.stopPropagation();
      var ed = ui.orged;
      if (!ed || !ed.drag) return;
      e.preventDefault();
      var dragId = ed.drag, dragKind = ed.dragKind;
      ed.drag = null; ed.dragKind = null;
      var z = e.target && e.target.closest && e.target.closest('.tk-oe-rootz');
      var row = e.target && e.target.closest && e.target.closest('.tk-oe-row[data-oe-id]');
      if (dragKind === 'org') {
        if (row) {
          var otid = row.getAttribute('data-oe-id');
          var curOrg = orgEdProjectedOrgs(ed)[dragId];
          if (otid && curOrg && curOrg.head !== otid) {
            delete ed.errors._batch;
            var ores = orgEdStageOrgHead(ed, dragId, otid);
            if (!ores.ok && ores.reason === 'already_head') {
              ed.refuse = { kind: 'org_head', target: otid, otherName: ores.other.name, orgName: curOrg.name };
            }
          }
        }
        renderOrgEditor();
        return;
      }
      if (z) { delete ed.errors._batch; orgEdStageLead(ed, dragId, ''); }
      else if (row) {
        var tid = row.getAttribute('data-oe-id');
        if (tid && tid !== dragId) {
          delete ed.errors._batch;
          var res = orgEdStageLead(ed, dragId, tid);
          if (!res.ok && res.reason === 'cycle') ed.refuse = { member: dragId, target: tid };
        }
      }
      renderOrgEditor();
    });
    oed.addEventListener('dragend', function (e) {
      e.stopPropagation();
      if (!ui.orged) return;
      ui.orged.drag = null; ui.orged.dragKind = null;
      oeClearHover();
      Array.prototype.forEach.call(oed.querySelectorAll('.tk-oe-row.drag, .tk-org-badge.drag'), function (n) { n.classList.remove('drag'); });
    });
  }

  // The dashboard core owns the sheet. These hooks only mirror the host and
  // loan the renderer to the full-page route while that route is visible.
  var storeViews = new Map(), paintedStore = null, paintedTabs = null, needsCheck = false, focusStore = null;
  function storeView(id) {
    if (!storeViews.has(id)) storeViews.set(id, { cards: {}, wiki: {}, top: 0, winTop: 0, drafts: new Map() });
    return storeViews.get(id);
  }
  function rememberField(field) {
    if (!paintedStore || !field || !field.id || !field.matches('[data-keep], #psearch, #wksearch')) return;
    var view = storeView(paintedStore);
    if (field.id === 'cbox' && ui.win && !ui.itemChanged && ui.store === paintedStore) ui.comment = field.value;
    view[$('tkwin').contains(field) ? 'winField' : 'field'] = [field.id, field.selectionStart, field.selectionEnd, field.selectionDirection];
  }
  // Read only in the document scheduler. The store owning the DOM can lag
  // behind ui.store while a switch waits for its write.
  function readTrackerPositions() {
    if (paintedStore !== ui.store || document.hidden) return;
    if (ui.win && ui.store && !ui.itemChanged && !windowHold && (viewing() || !ui.docking)) storeView(ui.store).winTop = $('tkwinbody').scrollTop;
    if (!paintedStore || !viewingTabs()) return;
    var body = $(ui.page ? 'tkpage' : 'tkbody'), view = storeView(paintedStore);
    view.top = body.scrollTop;
    Array.prototype.forEach.call(body.querySelectorAll('.card[id] > .cbody'), function (c) {
      var id = c.parentNode.id, top = view.cards[id] = c.scrollTop;
      if (id !== 'card-items' || ui.win) return;
      view.anchor = null;
      if (!top) return;
      // A hit test bounds the work even for long lists. Keep the pixel
      // offset as fallback for a row removed or filtered while away.
      var rect = c.getBoundingClientRect();
      var hit = document.elementFromPoint(rect.left + rect.width / 2, rect.top + 2);
      var row = hit && hit.closest('[data-rk]');
      if (row && c.contains(row)) view.anchor = { row: row.getAttribute('data-rk'), y: row.getBoundingClientRect().top - rect.top, top: top };
    });
    ['wkpage', 'wktree'].forEach(function (k) { if ($(k)) view.wiki[k] = $(k).scrollTop; });
  }
  function restoreTrackerAnchor(view) {
    var anchor = view.anchor, store = ui.store;
    if (!anchor || ui.win) return;
    window.wsReadPhase(function () {
      if (!viewing() || ui.win || document.hidden || ui.store !== store || view.anchor !== anchor) return;
      var c = document.querySelector('#card-items > .cbody');
      var row = c && c.querySelector('[data-rk="' + CSS.escape(anchor.row) + '"]');
      if (!row || c.scrollTop !== anchor.top) return;
      var delta = row.getBoundingClientRect().top - c.getBoundingClientRect().top - anchor.y;
      if (Math.abs(delta) < 1) return;
      window.wsWritePhase(function () {
        if (viewing() && !ui.win && !document.hidden && ui.store === store && c.isConnected && view.anchor === anchor) {
          c.scrollTop = view.cards['card-items'] = anchor.top + delta;
        }
      }, { owner: 'tracker-view', key: 'anchor' });
    }, { owner: 'tracker-view', key: 'anchor' });
  }
  // The page borrows the same renderer. A new observer on each wake
  // fences stale deliveries even when a transfer reuses the same sheet.
  function installTrackerWidth() {
    var observer = null, target = null;
    function release() {
      if (observer) observer.disconnect();
      if (WKF.ro) WKF.ro.disconnect();
      observer = target = null;
      ui.width = 0;
      paintedStore = null;
      window.wsLayoutScheduler.cancelOwner('tracker-view');
    }
    function observe() {
      release();
      target = $(ui.page ? 'tkpage' : 'tksheet');
      if (!window.ResizeObserver) { queueTrackerRender(); return; }
      var current = observer = new ResizeObserver(function (entries) {
        if (observer !== current || !viewing() || document.hidden) return;
        entries.forEach(function (entry) {
          if (entry.target !== target) return;
          var boxes = entry.borderBoxSize, box = boxes && (boxes[0] || boxes);
          var width = box ? box.inlineSize : entry.contentRect.width;
          if (width === ui.width) return;
          var first = !ui.width;
          ui.width = width;
          if (!width) return;
          if (first || layoutOf() !== ui.layout) queueTrackerRender();
          else if (paintedStore && !ui.composing) restoreTrackerAnchor(storeView(paintedStore));
        });
      });
      observer.observe(target, { box: 'border-box' });
    }
    var lease = window.wsActivityLease.register({ owner: 'tracker-view', surface: 'mounted width',
      releaseCondition: 'store view hidden or closed | document hidden',
      isActive: viewing, onActive: observe, onSuspend: function () {
        // The page borrows the sheet independently of the core's card lease.
        if (ui.docking && ui.page && document.hidden) stopTrackerView();
        release();
      } });
    ui.syncWidth = function () {
      lease.sync('tracker-host');
      if (target && target !== $(ui.page ? 'tkpage' : 'tksheet')) observe();
    };
  }
  function queueTrackerRender() {
    if (!viewing() || ui.composing || document.hidden) return;
    window.wsReadPhase(function () {
      if (!viewing() || ui.composing || document.hidden) return;
      var width = window.ResizeObserver ? ui.width : $(ui.page ? 'tkpage' : 'tksheet').clientWidth;
      if (!width && !ui.width) return; // await the current observer's initial snapshot
      if (width && layoutOf(width) === ui.layout) readTrackerPositions();
      var name = ui.store, h = width && ui.open && !ui.page ? drawerHeightRead() : null;
      window.wsWritePhase(function () {
        if (!viewing() || name !== ui.store || ui.composing || document.hidden) return;
        if (!window.ResizeObserver) ui.width = width;
        if (!width) return;
        if (h !== null && ui.open) applyDrawerHeight(h);
        if (ui.navigation && followNavigation()) return;
        render();
      }, { owner: 'tracker-view', key: 'view' });
    }, { owner: 'tracker-view', key: 'view' });
  }
  // Only unsent fields survive switching threads. Keep the most recent
  // reading position separately so visiting rows does not grow the map.
  function parkThread() {
    if (!ui.win || !ui.item) return;
    rememberField(document.activeElement);
    var view = storeView(ui.store);
    if (paintedStore === ui.store && !ui.itemChanged && $('cbox')) ui.comment = $('cbox').value;
    var sub = ui.sub && ui.sub.rk === 'iw:' + ui.item ? ui.sub : null;
    var draft = { comment: ui.comment || '', commentPost: ui.commentPost, cedit: ui.cedit, replyTo: ui.replyTo,
      mdraft: ui.mdraft, adraft: ui.adraft, uploads: ui.eatt.cbox, edits: ui.eatt.tkcedit,
      sub: sub, field: view.winField, top: view.winTop };
    if (hasThreadDraft(draft)) view.drafts.set(ui.item, draft);
    else view.drafts.delete(ui.item);
    if (sub) ui.sub = null;
    ui.comment = ''; ui.commentPost = null; ui.mdraft = []; ui.adraft = []; ui.replyTo = ui.cedit = null;
    delete ui.eatt.cbox; delete ui.eatt.tkcedit;
    delete ui.edpv.cbox; delete ui.edpv.tkcedit;
    windowHold = null;
  }
  function hasThreadDraft(draft) {
    return draft.comment || draft.replyTo || draft.adraft.length || draft.cedit ||
      (draft.uploads && draft.uploads.length) || (draft.sub && draft.sub.val);
  }
  function resumeThread() {
    var view = storeView(ui.store), draft = view.drafts.get(ui.item);
    if (view.thread !== ui.item) {
      view.thread = ui.item; view.winField = null; view.winTop = 0;
    }
    if (!draft) return;
    view.drafts.delete(ui.item);
    ui.comment = draft.comment; ui.commentPost = draft.commentPost; ui.cedit = draft.cedit; ui.replyTo = draft.replyTo;
    ui.mdraft = draft.mdraft; ui.adraft = draft.adraft;
    if (draft.uploads) ui.eatt.cbox = draft.uploads;
    if (draft.edits) ui.eatt.tkcedit = draft.edits;
    if (draft.sub) ui.sub = draft.sub;
    view.winField = draft.field; view.winTop = draft.top;
  }
  // A native modal lives outside the moving sheet. Keep its store and
  // model together until close, even if the catalog retargets the card.
  function trackerModalOpen() {
    return $('tkdlg').open || $('tkorged').open || $('tkpm').open;
  }
  function trackerModalClosed() {
    if (trackerModalOpen()) return;
    if (ui.pendingRoute) { ui.pendingRoute = false; applyRoute(); }
    if (!ui.page && ui.dockStore && ui.store !== ui.dockStore) {
      changeStore(ui.dockStore);
      if (ui.active) startTrackerView();
    } else if (ui.store && (AD.stores() || []).indexOf(ui.store) < 0) render();
    else if (ui.navigation) queueTrackerRender();
  }
  function changeStore(id) {
    if (ui.store === id || trackerModalOpen()) return;
    if (ui.store) {
      keepItemDraft();
      parkThread();
      storeView(ui.store).state = { kind: ui.kind, status: ui.status, act: ui.act, sel: ui.sel,
        win: ui.win, item: ui.item, winReturn: ui.winReturn, focus: ui.focus, aopen: ui.aopen,
        sub: ui.sub, ned: ui.ned, edpv: ui.edpv, eatt: ui.eatt, calMonth: ui.calMonth };
    }
    var state = id && storeView(id).state;
    Object.assign(ui, state || { kind: 'all', status: 'open', act: { family: 'all', member: 'all', flagged: false, conc: false },
      win: false, item: null, winReturn: null, focus: null, aopen: null,
      sel: null, sub: null, ned: null, edpv: {}, eatt: {}, calMonth: {} });
    // The previous store's controls can survive until the first width snapshot.
    $('tkbody').inert = $('tkwinbody').inert = true;
    ui.storeVisit = {};
    ui.store = id; ui.iedit = ui.last = null;
    ui.itemChanged = false; windowHold = null;
    if (ui.win) {
      ui.iedit = restoreItemDraft(id, ui.item);
      resumeThread();
    }
    paintedStore = null;
    focusStore = id;
    VS = id ? AD.view(id) : null;
  }
  function pauseTrackerTabs(store, thread) {
    paintedTabs = null;
    if (detailObserver) detailObserver.disconnect();
    detailObserver = null; detailNodes.clear(); visibleDetails.clear();
    if (AD.releaseDetails) AD.releaseDetails(store, thread);
    pauseSearch(store);
    wkPause(store);
    LK = null;
    imageRetries.forEach(function (timer, img) {
      if (thread && $('tkwin').contains(img)) return;
      clearTimeout(timer);
      imageRetries.delete(img);
    });
  }
  function stopTrackerView() {
    rememberField(document.activeElement);
    if (paintedStore === ui.store && ui.win && !ui.itemChanged && $('cbox')) ui.comment = $('cbox').value;
    paintedStore = null;
    trackerActivity();
    pauseTrackerTabs(ui.store, null);
    trackerScrollTargets.clear();
    hideTip(); insHide();
    if (MV) mvEnd();
    if (MP) mentionClose();
    if (MN) suspendMenu();
    wkFrameSync(null);
    if (X.rendered) X.rendered(ui.store, VS, H);
  }
  // Final removal only. The page owns its separate body, the shared
  // thread and the active producers until that route returns the renderer.
  function releaseTrackerSheet() {
    $('tkbody').replaceChildren();
    if (ui.page) return;
    $('tksheet').classList.remove('tk-detail');
    $('tkwin').hidden = true;
    $('tkwinbody').replaceChildren();
    $('tkmpop').replaceChildren();
    windowHold = null;
    paintedStore = focusStore = null;
    if (X.releaseTabs) X.releaseTabs();
    ui.psr = {};
    Object.keys(ui.wiki).forEach(function (id) {
      var st = ui.wiki[id];
      st.list = st.pages = st.doc = null;
      st.listErr = st.pagesErr = st.docErr = null;
    });
  }
  function startTrackerView() {
    if (!viewing()) return;
    focusStore = ui.store;
    if (needsCheck) { needsCheck = false; bringUp(ui.store); }
    trackerActivity();
    queueTrackerRender();
  }
  function trackerDockRenderer() {
    var sheet = $('tksheet');
    [$('tkdlg'), $('tkorged'), $('tkpm')].forEach(function (dialog) {
      dialog.addEventListener('close', trackerModalClosed);
    });
    function beginComposition(e) {
      if (e.target.id === 'cbox') ui.commentPost = null;
      ui.composing = true;
    }
    function endComposition() {
      if (!ui.composing) return;
      ui.composing = false;
      if (ui.pendingRoute) { ui.pendingRoute = false; applyRoute(); }
      else queueTrackerRender();
    }
    [sheet, $('tkpage'), $('tkwin')].forEach(function (root) {
      root.addEventListener('focusout', function (e) { rememberField(e.target); });
      root.addEventListener('compositionstart', beginComposition);
      root.addEventListener('compositionend', endComposition);
      root.addEventListener('compositioncancel', endComposition);
    });
    function chrome(mode, id) {
      if (ui.navigation && ui.navigation.store !== id && ui.navigation.store === ui.dockStore) ui.navigation = null;
      var opening = mode === 'drawer' && ui.open !== id;
      ui.host = mode; ui.dockStore = id; ui.open = mode === 'drawer' ? id : null;
      sheet.classList.toggle('tk-global', mode === 'global');
      var drawer = $('tkdrawer');
      drawer.classList.toggle('open', !!ui.open);
      drawer.toggleAttribute('open', !!ui.open);
      renderHandles();
      if (opening) {
        scheduleDrawerHeight();
        document.dispatchEvent(new CustomEvent('tk:drawer-open', { detail: { store: id } }));
      }
    }
    return {
      root: sheet, clip: $('tkclip'),
      attach: function (mode, id) {
        if (id) {
          needsCheck = true;
          if (!ui.page) changeStore(id);
        }
        chrome(mode, id || ui.dockStore);
      },
      select: function (id) {
        var active = ui.active;
        if (!ui.page) {
          ui.active = false;
          stopTrackerView();
          changeStore(id);
        }
        if (ui.dockStore && order.indexOf(ui.dockStore) >= 0) syncNow(ui.dockStore, true);
        needsCheck = true;
        chrome(ui.host, id);
        ui.active = active;
        if (!ui.page && active) startTrackerView();
      },
      focus: function () {
        // Core focus precedes confirmation. A later reveal supersedes it.
        if (ui.navigation && ui.navigation.confirmed) ui.navigation = null;
        if (ui.page || ui.composing || trackerModalOpen() || MN) return;
        if (paintedStore === ui.store && sheet.contains(document.activeElement) && document.activeElement.matches('textarea, input, [contenteditable]')) return;
        focusStore = ui.dockStore;
        var fold = !ui.win && ui.open && $('tkf-' + ui.open);
        if (fold && document.activeElement === $('tkh-' + ui.open)) fold.focus({ preventScroll: true });
        else sheet.focus({ preventScroll: true });
        if (viewing()) queueTrackerRender();
      },
      shown: function () { ui.active = true; },
      resume: function () {
        if (!ui.page) startTrackerView();
        return function () {
          ui.active = false;
          if (!ui.page) stopTrackerView();
        };
      },
      hidden: function () { ui.active = false; trackerActivity(); },
      closing: function () { return !AD.wiki || ui.page || ui.store !== ui.dockStore || !ui.wiki[ui.store] ? true : wkLeaveOk(document.activeElement); },
      unmount: function () {
        var id = ui.dockStore;
        ui.navigation = null;
        ui.active = false;
        if (!ui.page) {
          if (ui.store === id && !trackerModalOpen()) ui.storeVisit = {};
          ui.composing = false;
          if (paintedStore || paintedTabs) stopTrackerView();
        }
        chrome(null, null);
        releaseTrackerSheet();
        if (id && (AD.stores() || []).indexOf(id) >= 0) syncNow(id, true);
        trackerActivity();
      }
    };
  }

  function mount(adapter, opts) {
    if (api) return api;
    AD = adapter; CAPS = adapter.caps || {}; X = adapter.ext || {}; O = opts || {};
    PFX = O.storagePrefix || 'ws.tracker.';
    ui.cmodes = dsLoad('card.modes'); ui.pmodes = dsLoad('panel.modes'); ui.closedOpen = dsLoad('closed'); ui.tfold = dsLoad('tree.fold');
    mergeTabs();
    H = { viewing: viewing, viewingTabs: viewingTabs, esc: esc, attr: attr, btn: btn, card: card, fld: fld, fmtTs: fmtTs, fmtSize: fmtSize, nm: nm, nmo: nmo, memberOpts: memberOpts,
      profileFields: profileFields, profileText: profileText, asciiId: asciiId, crefHtml: crefHtml, uiCommand: uiCommand,
      openDialog: openDialog, closeDialog: closeDialog, wrote: wrote, toast: toast,
      refresh: function (forget) { if (forget) ui.last = null; render(); } };
    buildDom();
    installTrackerWidth();
    listen();
    api = {
      refresh: function () { render(); },
      openStore: openStore,
      openRegister: openRegister,
      openSearch: function () { window.WsCommandModalOwner?.trigger('tracker', 'open'); },
      closeSearch: function () { window.WsCommandModalOwner?.close(); },
      searchAll: trackerSearchAll,
      openItem: function (store, item, opts) { return openItemWindow(store, item, opts); },
      closeStore: function () { ui.navigation = null; if (ui.open) collapse(); },
      openItemWindow: openItemWindow,
      leavePage: leavePage,
      viewerChanged: function (id) {
        ui.last = null;
        closeOrgEditor(true);
        if (id === ui.store && viewing()) bringUp(id);
        render();
      },
      toast: toast,
      unread: function () { return UNREADS; },
      openNotice: function (x) { if (x) openItemWindow(x.store, x.item, { focus: x.ev, notice: x.key }); },
      openNotify: openNotify
    };
    syncHandles();
    ui.store = order[0] || null;
    if (O.docking) {
      ui.docking = window.installTrackerDocking(O.docking, trackerDockRenderer());
      ui.docking.sync(order);
    }
    // A change notification renders (and re-reads the wiki shown) on the next timer tick, so
    // the notifications that arrive meanwhile land as one redraw. The views of a read of
    // several stores land in separate tasks, a tick apart or more, so a change with more to
    // come waits up to MORE_HOLD for the rest; the last one (or any other change) brings the
    // redraw forward to the next tick, and a store slower than the hold still draws the others
    // first. A timer, not an animation frame: a hidden tab pauses frames, and the handle badges
    // should still follow there.
    var MORE_HOLD = 100, changeAt = 0;
    AD.onChange(function (more) {
      renderDue = true;
      var at = Date.now() + (more ? MORE_HOLD : 0);
      if (changeTimer && changeAt <= at) return;
      clearTimeout(changeTimer);
      changeAt = at;
      changeTimer = setTimeout(function () {
        changeTimer = 0;
        if (ui.docking) {
          syncHandles();
          if (ui.navigation && order.indexOf(ui.navigation.store) < 0) ui.navigation = null;
          ui.docking.sync(order);
          if (ui.pendingStore) {
            var id = ui.pendingStore; ui.pendingStore = null;
            if (!ui.page && order.indexOf(id) >= 0) { ui.navigation = null; ui.docking.open(id); }
          }
        }
        if (viewingTabs()) wkRefresh();
        if (renderDue) render(viewing());
        openRouteItem();
      }, at - Date.now());
    });
    applyRoute();
    // read-only hook for scripted checks (headless verification); not part of the model
    window.__tracker = { ui: ui, vs: function () { return VS; }, openItemWindow: openItemWindow };
    // the entry point a later URL route uses to open an item from a link
    window.openItemWindow = openItemWindow;
    return api;
  }

  window.WsTracker = {
    mount: mount,
    searchAll: trackerSearchAll,
    openItem: function (store, item, opts) { return openItemWindow(store, item, opts); },
    searchKey: qShortcut
  };
})();
