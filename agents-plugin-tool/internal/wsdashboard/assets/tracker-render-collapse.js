  // Collapsing the open drawer pushes (the apply path).
  function collapse() { ui.navigation = null; if (ui.docking) return ui.docking.close(ui.open); var n = ui.open; ui.open = null; syncNow(n, true); render(); }
  // foldStore is a click on store name's fold button: its open drawer closes as a click on
  // its handle closes it, and keyboard focus goes to that handle, since the button hides.
  function foldStore(name) {
    if (ui.open !== name) return;
    var kb = document.activeElement === $('tkf-' + name);
    if (ui.docking) {
      collapse().then(function (closed) { if (closed && kb && $('tkh-' + name)) $('tkh-' + name).focus(); });
      return;
    }
    openStore(name);
    if (kb && $('tkh-' + name)) $('tkh-' + name).focus();
  }
  function openStore(name) {
    ui.navigation = null;
    if (ui.open === name) { collapse(); return; }
    if (ui.docking) return ui.docking.open(name);
    var opener = $('tkh-' + name), kb = !!opener && document.activeElement === opener;
    if (ui.open) syncNow(ui.open, true); // switching to another store while one is open applies it
    if (ui.store !== name) { keepItemDraft(); ui.iedit = null; ui.item = null; ui.win = false; ui.last = null; ui.itemChanged = true; $('tkbody').scrollTop = 0; }
    ui.store = name; ui.open = name;
    bringUp(name);
    render();
    // the focused handle hides while its drawer is open: focus moves to the fold button in its
    // slot, unless the render already moved it elsewhere
    var fold = $('tkf-' + name);
    if (kb && fold && !fold.hidden && document.activeElement === opener) fold.focus();
    document.dispatchEvent(new CustomEvent('tk:drawer-open', { detail: { store: name } }));
  }
  // Core confirmation and the first visible frame may arrive in either
  // order. Only the latest request can run, on its own live, visible store.
  function needsReveal(store) {
    return ui.dockStore !== store || !viewing() || !ui.width || document.hidden || ui.composing || trackerModalOpen();
  }
  function requestNavigation(store, item, opts) {
    var request = ui.navigation = { store: store, item: item, opts: opts, confirmed: false };
    function finish(ok) {
      if (ui.navigation !== request) return;
      if (!ok || ui.page || ui.dockStore !== store || (AD.stores() || []).indexOf(store) < 0) {
        ui.navigation = null;
        return;
      }
      request.confirmed = true;
      queueTrackerRender();
    }
    ui.docking.open(store).then(finish, function () { finish(false); });
  }
  function followNavigation() {
    var request = ui.navigation;
    if (!request || !request.confirmed || ui.page || ui.store !== request.store || !viewing() || trackerModalOpen()) return false;
    ui.navigation = null;
    if ((AD.stores() || []).indexOf(request.store) < 0) return false;
    if (request.item) return openItemWindow(request.store, request.item, request.opts);
    return openNotify(request.store);
  }
  // openItemWindow(storeId, itemId): the one entry point that opens an item, from a row, a
  // notification, a chat reference, a subtask link, or (later) a URL route. It switches to
  // the store when needed (the drawer stays as it is, or closes when it shows another
  // store), replaces any open window, and moves focus into it. Returns false when the
  // store or the item is unknown to the current viewer.
  // `opts` is { focus: eventId, opener: element } (a bare element still means the opener): the
  // window then scrolls to and marks what the event refers to, and just opens when the
  // window has nothing for it. An event URL route would reuse exactly this.
  function openItemWindow(storeId, itemId, opts) {
    var opener = opts && opts.nodeType ? opts : opts && opts.opener, focus = opts && !opts.nodeType && opts.focus;
    if ((AD.stores() || []).indexOf(storeId) < 0) return false;
    var sv = AD.view(storeId);
    if (!sv || !sv.items[itemId]) return false;
    if (sv.items[itemId].hidden && !showHidden(storeId)) return false;
    // External notices return acceptance synchronously. A persisted switch
    // can fail later, so open and acknowledge only after core confirmation.
    ui.navigation = null;
    if (ui.docking && !ui.page && needsReveal(storeId)) {
      requestNavigation(storeId, itemId, opts);
      return true;
    }
    if (ui.docking && ui.page && (trackerModalOpen() || ui.composing)) return false;
    // Changing a page already parks the outgoing store. Only then decide
    // whether a different thread needs to replace the restored one.
    if (ui.page && ui.page !== storeId) { history.pushState(null, '', '#/' + encodeURIComponent(storeId)); applyRoute(); }
    var switching = !ui.win || ui.store !== storeId || ui.item !== itemId;
    if (switching) { keepItemDraft(); if (ui.docking) parkThread(); ui.iedit = null; }
    if (ui.store !== storeId) {
      if (ui.open) { syncNow(ui.open, true); ui.open = null; }
      ui.store = storeId; ui.last = null; ui.sel = null;
    }
    if (!ui.win) ui.winReturn = returnSel(opener || document.activeElement);
    if (ui.item !== itemId) { ui.iedit = null; ui.cedit = null; if (ui.sub && ui.sub.rk.indexOf('iw:') === 0) ui.sub = null; }
    if (MN) closeMenu(false);
    ui.item = itemId; ui.win = true;
    if (switching) {
      ui.itemChanged = true; ui.aopen = null; ui.replyTo = null; ui.mdraft = []; ui.adraft = [];
      ui.iedit = restoreItemDraft(storeId, itemId);
      if (ui.docking) { resumeThread(); focusStore = storeId; }
    }
    ui.focus = focus ? { ev: focus, flash: true } : null;
    render();
    if (!ui.docking || !$('tkwin').contains(document.activeElement)) $('tkwin').firstElementChild.focus({ preventScroll: true });
    if (opts && opts.notice) markRead([opts.notice]);
    return true;
  }
  // openNotify(storeId) brings a store's Notify tab up: on its store page when a store page
  // shows, else in its drawer, opened when it is not. The wide layout shows notifications
  // in a column of their own, which the side-tab choice leaves alone.
  function openNotify(storeId) {
    if ((AD.stores() || []).indexOf(storeId) < 0) return false;
    ui.navigation = null;
    if (ui.docking && !ui.page && needsReveal(storeId)) {
      requestNavigation(storeId, null, null);
      return true;
    }
    if (ui.docking && ui.page && trackerModalOpen()) return false;
    var ts = (ui.tab[storeId] = ui.tab[storeId] || { side: 'notify', narrow: 'items' });
    ts.side = 'notify'; ts.narrow = 'notify';
    if (ui.page) {
      if (ui.page !== storeId) { history.pushState(null, '', '#/' + encodeURIComponent(storeId)); applyRoute(); }
      else render();
    } else if (ui.docking) {
      if (ui.win) closeItemWindow(); else render();
    } else if (ui.open !== storeId) openStore(storeId);
    else render();
    return true;
  }
  function showItem(id, opener, focus) {
    if (!openItemWindow(ui.store, id, { opener: opener, focus: focus })) {
      var sv = AD.view(ui.store);
      if (sv && sv.items && sv.items[id] && sv.items[id].hidden) toast(wsT("js.tk.toast.hiddenitem"));
    }
  }
  // uiCommand performs a store support chat's UI command (h.uiCommand) on store id's view,
  // as the user's own operation would: search puts cmd.arg in the Items search box and
  // sends it at once (no typing debounce to wait out; searchFor), focus opens the item whose alias is cmd.arg
  // (at the thread comment whose alias is cmd.comment, when given), scope and view switch
  // the Items scope and view mode. Search, scope, and view bring the Items panel up: the
  // Items tab when narrow (where it replaces the chat's tab), the items side of the
  // Items | Wiki switch when wide. A command for a store other than the one shown, or one
  // the view cannot follow (an unknown item or comment, a scope or mode the panel does not
  // offer now), does nothing. Returns whether it acted.
  function uiCommand(id, cmd) {
    var sv = id === ui.store && AD.view(id);
    if (!sv || !cmd) return false;
    var findAlias = function (ids, a) { var hit = null; ids.some(function (k) { if (alias(k) === a) { hit = k; return true; } return false; }); return hit; };
    if (cmd.op === 'focus') {
      var iid = findAlias(Object.keys(sv.items), cmd.arg);
      if (!iid) return false;
      var cid = cmd.comment ? findAlias(listOf(sv.items[iid].thread).filter(function (k) { return sv.projection || sv.comments[k]; }), cmd.comment) : null;
      return openItemWindow(id, iid, cid ? { focus: cid } : null);
    }
    VS = sv; // scopeList reads the viewer's team from the shown view
    var ps = panelState();
    if (cmd.op === 'search') { ps.q = String(cmd.arg || ''); searchState(id).now = true; }
    else if (cmd.op === 'scope') {
      if (!scopeList().some(function (x) { return x[0] === cmd.arg; })) return false;
      ps.scope = cmd.arg;
    } else if (cmd.op === 'view') {
      var sc = scopeOf();
      if (!SCOPE_MODES[sc].some(function (x) { return x[0] === cmd.arg; })) return false;
      ps.modes[sc] = cmd.arg; dsSave('panel.modes', ui.pmodes);
    } else return false;
    tabState().narrow = 'items';
    if (ui.layout !== 'narrow' && AD.wiki) wk().mode = 'items';
    ui.sel = null;
    render();
    return true;
  }
  // A selector for the element focus returns to: the row, feed entry, or reference that
  // opened the window survives a re-render under the same data-rk / data-nkey / data-cref.
  function returnSel(el) {
    if (!el || el === document.body) return null;
    var k = ['rk', 'nkey', 'cref', 'handle'];
    for (var i = 0; i < k.length; i++) { var c = el.closest('[data-' + k[i] + ']'); if (c) return '[data-' + k[i] + '="' + CSS.escape(c.getAttribute('data-' + k[i])) + '"]'; }
    return el.id ? '#' + CSS.escape(el.id) : null;
  }
  function closeItemWindow() {
    ui.navigation = null;
    var back = ui.winReturn;
    keepItemDraft();
    if (ui.docking) parkThread();
    ui.win = false; ui.winReturn = null; ui.focus = null; ui.replyTo = null; ui.mdraft = []; ui.adraft = []; ui.iedit = null; ui.cedit = null;
    if (ui.sub && ui.sub.rk.indexOf('iw:') === 0) ui.sub = null;
    if (MN) closeMenu(false);
    render();
    var el = back && document.querySelector(back);
    if (el && !el.matches('a[href], button, [tabindex]')) el = el.querySelector('a[href], button, [tabindex]'); // a feed entry: its title link
    if (el) el.focus({ preventScroll: true });
    else if (ui.docking && !ui.page) $('tksheet').focus({ preventScroll: true });
  }

  // The store page: the route #/<storeId> shows that store full-page, with the same Items
  // panel and tab pane layout, in place of the conversation and the drawer. It is the only
  // route the renderer keeps. Entering a page checks and shows what is new, like opening
  // the drawer; leaving it pushes, like a collapse. Clearing the hash, the browser back
  // button, or "Back" returns to the host's own view. A hash that is not a #/ route is the
  // host page's and is left alone.
  // The link #/<storeId>/<itemId> (a tracker event hook's url, which points at this
  // machine's own daemon) enters that store page and opens the item once the store's view
  // holds it: applyRoute replaces it with the store page's route at once, so the item is not
  // a route of its own, and back leaves the page.
  function routeStore() {
    var m = /^#\/([^/]+)$/.exec(location.hash), id = m && decodeURIComponent(m[1]);
    return id && (AD.stores() || []).indexOf(id) >= 0 ? id : null;
  }
  function routeItem() {
    var m = /^#\/([^/]+)\/([^/]+)$/.exec(location.hash);
    if (!m) return null;
    try { return { store: decodeURIComponent(m[1]), item: decodeURIComponent(m[2]) }; } catch (e) { return null; }
  }
  // openRouteItem opens the item a link named (ui.routeItem) once its store's view has
  // arrived; an item the view does not hold is dropped.
  function openRouteItem() {
    var r = ui.routeItem, sv = r && AD.view(r.store);
    if (!sv) return;
    ui.routeItem = null;
    if (sv.items[r.item] && ui.page === r.store && !openItemWindow(r.store, r.item) && sv.items[r.item].hidden) toast(wsT("js.tk.toast.hiddenitem"));
  }
  function applyRoute() {
    ui.navigation = null;
    if (ui.composing || (ui.docking && trackerModalOpen())) { ui.pendingRoute = true; return; }
    var ri = routeItem();
    if (ri && (AD.stores() || []).indexOf(ri.store) >= 0) {
      ui.routeItem = ri;
      history.replaceState(null, '', location.pathname + location.search + '#/' + encodeURIComponent(ri.store));
    }
    var s = routeStore();
    if (/^#\/./.test(location.hash) && !s) toast(wsT("js.tk.toast.nostore", esc(location.hash.slice(2))));
    if (s !== ui.page) {
      if (ui.page) syncNow(ui.page, true);
      if (ui.docking) {
        if (ui.open && s) collapse();
        var next = s || ui.dockStore || ui.store;
        ui.page = null;
        var active = ui.active;
        ui.active = false;
        stopTrackerView();
        changeStore(next);
        paintedStore = null;
        ui.active = active;
        ui.page = s;
        if (s) bringUp(s);
        else if (ui.active) startTrackerView();
        else if (!ui.dockStore) releaseTrackerSheet();
      } else if (s) {
        if (ui.open) { syncNow(ui.open, true); ui.open = null; }
        if (ui.store !== s) { keepItemDraft(); ui.iedit = null; ui.item = null; ui.win = false; ui.last = null; ui.sel = null; ui.itemChanged = true; }
        ui.store = s;
        bringUp(s);
      }
      ui.page = s;
    }
    render();
    openRouteItem();
  }
  function leavePage() { history.pushState(null, '', location.pathname + location.search); applyRoute(); }

