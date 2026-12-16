  // ------------------------------------------------------------------ render

  // The handle row's width (plus the 6px gap to the host's handle) and the header's bottom
  // edge, where the drawer hangs. Batch both reads before both writes to avoid a forced
  // reflow between --tkhw and O.header.getBoundingClientRect(); if --tkhw changes, recheck
  // --tktop on the next frame in case the header wrapped.
  var lastTkhw = '', lastTktop = '';
  function measure() {
    window.wsReadPhase(function () {
      var handles = $('tkhandles'), drawerEl = $('tkdrawer');
      var w = handles ? Math.ceil(handles.getBoundingClientRect().width) : 0;
      var top = O.header ? Math.max(0, Math.round(O.header.getBoundingClientRect().bottom)) : 0;
      var hwVal = (w ? w + 6 : 0) + 'px', topVal = top + 'px';
      window.wsWritePhase(function () {
        var hwChanged = hwVal !== lastTkhw;
        if (hwChanged) {
          lastTkhw = hwVal;
          document.documentElement.style.setProperty('--tkhw', hwVal);
        }
        if (drawerEl && topVal !== lastTktop) {
          lastTktop = topVal; drawerEl.style.setProperty('--tktop', topVal);
        }
        // Width changes can wrap the header; the next read follows this write.
        if (hwChanged && O.header && drawerEl) measure();
      }, { owner: 'tracker', key: 'measure' });
    }, { owner: 'tracker', key: 'measure' });
  }
  // Every store fills the available space below the header. A host can supply its
  // maximum (including composer clearance); standalone pages use the viewport.
  function drawerHeightRead() {
    return O.drawerHeight ? O.drawerHeight() : window.innerHeight - Math.max(0, Math.round(O.header.getBoundingClientRect().bottom));
  }
  function applyDrawerHeight(h) {
    $('tkdrawer').style.setProperty('--tkh', Math.max(0, h) + 'px');
  }
  function scheduleDrawerHeight() {
    window.wsReadPhase(function () {
      if (!ui.open || ui.page || document.hidden || (ui.docking && !ui.active)) return;
      var h = drawerHeightRead();
      window.wsWritePhase(function () {
        if (ui.open && !ui.page && !document.hidden && (!ui.docking || ui.active)) applyDrawerHeight(h);
      }, { owner: 'tracker', key: 'drawer-height' });
    }, { owner: 'tracker', key: 'drawer-height' });
  }

  // One handle per store, stacking leftward from the host's handle in stores() order, then
  // (with adapter.register) the "+ store" handle, also with no store at all; the row is
  // rebuilt when the store list changes. Each store's handle sits in a slot with its fold
  // button (tkf-<store>), which fills the slot while that store's drawer is open
  // (the handle stays hidden without changing its width) and closes the drawer.
  var handleSig = null;
  function syncHandles() {
    order = (AD.stores() || []).slice();
    var sig = order.join('\n');
    if (sig === handleSig) { if (AD.jobs) syncJobHandles(); return; }
    handleSig = sig;
    if (!ui.docking) storeViews.forEach(function (_, id) { if (order.indexOf(id) < 0) storeViews.delete(id); });
    var handles = $('tkhandles'), fragment = document.createElement('div');
    fragment.innerHTML = order.map(function (n) {
      return '<span class="tk-slot" data-tk-owned><button type="button" class="tk-fold" id="tkf-' + esc(n) + '"' + attr('fold', n) + ' aria-controls="tkbody" title="' + esc(wsT("js.tk.handle.fold")) +
        '" aria-label="' + esc(wsT("js.tk.handle.fold")) + '" hidden><svg class="i"><use href="#tki-up"/></svg></button>' +
        '<button class="tk-handle" id="tkh-' + esc(n) + '"' + attr('handle', n) + ' aria-controls="tkbody"><svg class="i"><use href="#tki-tasks"/></svg><span class="hl">' + esc(n) +
        '</span><span class="hoff" title="' + wsT("js.tk.handle.off") + '" hidden>&#8856;</span><span class="tk-badge" hidden></span></button></span>';
    }).join('') + (AD.register ? '<button class="tk-handle tk-add" id="tkadd" data-act="register" aria-haspopup="dialog" title="' + esc(wsT("js.tk.reg.handle.tip")) + '" aria-label="' + esc(wsT("js.tk.reg.handle.tip")) + '"><svg class="i"><use href="#tki-plus"/></svg></button>' : '');
    Array.prototype.forEach.call(handles.querySelectorAll('[data-tk-owned]'), function (n) { n.remove(); });
    var add = handles.querySelector('#tkadd');
    Array.prototype.slice.call(fragment.children).forEach(function (n) {
      if (n.id === 'tkadd') { if (!add) handles.appendChild(n); }
      else handles.insertBefore(n, handles.querySelector('.ec-handles') || add);
    });
    if (AD.jobs) syncJobHandles();
  }
  function renderHandles() {
    order.forEach(function (name) {
      var b = $('tkh-' + name), n = newKeys(name).length, badge = b.querySelector('.tk-badge'), vs = vss[name];
      b.className = 'tk-handle' + (ui.store === name ? ' on' : '') + (ui.open === name ? ' open' : '');
      b.setAttribute('aria-expanded', String(ui.open === name));
      $('tkf-' + name).hidden = !(ui.open === name && !ui.page);
      badge.hidden = !n; badge.textContent = n;
      if (!vs) { b.querySelector('.hoff').hidden = true; b.title = name + ' - ' + (AD.error(name) || wsT("js.tk.loading")); return; }
      b.querySelector('.hoff').hidden = !!(vs.store.remote && vs.sync.online);
      // A store with a display label shows the label, its id in the tooltip.
      b.querySelector('.hl').textContent = vs.store.label || name;
      b.title = storeTitle(vs.store) + (n ? wsT("js.tk.handle.new", n) : '') + (vs.store.remote ? (vs.sync.online ? '' : ' - ' + wsT("js.tk.sync.offline")) : ' - ' + wsT("js.tk.handle.noremote"));
    });
  }

  // The item window makes the rest of the page inert; the renderer remembers which of the
  // body's children it marked, so it releases only those.
  var inerted = [];
  function setInert(on) {
    if (!on) { inerted.forEach(function (el) { el.inert = false; }); inerted = []; return; }
    if (inerted.length) return;
    var keep = [$('tkwin'), $('tkdlg'), $('tkpm'), $('tktoast'), $('wstoasts'), $('tktip'), $('tkmenu')];
    Array.prototype.forEach.call(document.body.children, function (el) {
      if (keep.indexOf(el) < 0 && !el.inert) { el.inert = true; inerted.push(el); }
    });
  }

  // dropEditorState forgets the previews and uploads of editors that are gone; open says
  // whether the item window shows.
  function dropEditorState(open) {
    // an editor's preview ends with the editor: an edit saved or cancelled, a comment posted, another item
    if (!ui.iedit) { delete ui.edpv['iw-ebody']; delete ui.eatt['iw-ebody']; }
    if (!ui.cedit) { delete ui.edpv.tkcedit; delete ui.eatt.tkcedit; }
    // the wiki editor's preview and uploads go when no store's wiki edit is open (another store's edit keeps them)
    if (!Object.keys(ui.wiki).some(function (k) { return !!ui.wiki[k].edit; })) { delete ui.edpv['wk-ebody']; delete ui.eatt['wk-ebody']; }
    if (!open || (!ui.docking && ui.itemChanged) || ui.clearDraft) { delete ui.edpv.cbox; delete ui.eatt.cbox; }
  }
  // renderDue: a change notification asked for a render that has not run yet (see mount); any
  // render meets it, so a synchronous render() takes the pending one's place.
  var renderDue = false, changeTimer = 0, windowHold = null;
  // UNREADS: the rendered store's unread notifications as api.unread() returns them,
  // rebuilt by every render. afterRender runs the host's hooks once a render is done.
  var UNREADS = { store: null, ready: false, entries: [] };
  // Reconcile the keyed local model into existing DOM. Unchanged rows (and
  // their focus, scroll, editor and disclosure state) are never replaced.
  // Keys are sibling-scoped: the same item may appear in several panels.
  var trackerRowHTML = new WeakMap();
  function patchTrackerHTML(root, html) {
    var t = document.createElement('template'); t.innerHTML = html;
    function key(n) {
      if (n.nodeType !== 1) return '';
      var attrs = ['id', 'data-rk', 'data-nkey', 'data-rec', 'data-ev', 'data-kcol', 'data-tab'];
      for (var i = 0; i < attrs.length; i++) if (n.hasAttribute(attrs[i])) return n.nodeName + ':' + attrs[i] + ':' + n.getAttribute(attrs[i]);
      var cls = n.classList[0];
      if (cls === 'tked') return 'editor:' + n.getAttribute('data-ed');
      if (/^(tk-title|tk-zones|ptools|cbody|plist|prow2|psearch|composer2|iw-grid|iw-main|iw-thread|nrow|subrow)$/.test(cls)) return n.nodeName + ':' + cls;
      return '';
    }
    function compatible(a, b) { return a && a.nodeType === b.nodeType && a.nodeName === b.nodeName && key(a) === key(b); }
    function row(n) { return n.nodeType === 1 && (n.hasAttribute('data-rk') || n.hasAttribute('data-nkey')); }
    function remember(n) {
      if (n.nodeType !== 1) return;
      if (row(n)) trackerRowHTML.set(n, n.outerHTML);
      Array.prototype.forEach.call(n.querySelectorAll('[data-rk], [data-nkey]'), function (r) { trackerRowHTML.set(r, r.outerHTML); });
    }
    function children(a, b) {
      var keyed = new Map();
      Array.prototype.forEach.call(a.childNodes, function (n) { var k = key(n); if (k) keyed.set(k, n); });
      var cursor = a.firstChild;
      Array.prototype.forEach.call(b.childNodes, function (fresh) {
        var k = key(fresh), old = k ? keyed.get(k) : compatible(cursor, fresh) ? cursor : null;
        if (!compatible(old, fresh)) old = null;
        if (!old) { old = fresh.cloneNode(true); remember(old); a.insertBefore(old, cursor); }
        else {
          if (old !== cursor) a.insertBefore(old, cursor);
          // Compare canonical row markup, not the live DOM: positioning a
          // hover preview must not make an unchanged row look server-dirty.
          var rowHTML = row(fresh) ? fresh.outerHTML : null;
          if (rowHTML !== null && trackerRowHTML.get(old) === rowHTML) { cursor = old.nextSibling; return; }
          if (!old.isEqualNode(fresh)) {
            if (old.nodeType === 1) {
              Array.prototype.slice.call(old.attributes).forEach(function (x) { if (!fresh.hasAttribute(x.name)) old.removeAttribute(x.name); });
              Array.prototype.forEach.call(fresh.attributes, function (x) { if (old.getAttribute(x.name) !== x.value) old.setAttribute(x.name, x.value); });
              // An extension can own the live children of a renderer-owned slot.
              if (!fresh.hasAttribute('data-tk-owned-subtree')) children(old, fresh);
            } else if (old.nodeValue !== fresh.nodeValue) old.nodeValue = fresh.nodeValue;
          }
          if (rowHTML !== null) trackerRowHTML.set(old, rowHTML);
          if (old.nodeType === 1 && /^(INPUT|TEXTAREA|SELECT)$/.test(old.nodeName) && old.value !== fresh.value) old.value = fresh.value;
        }
        cursor = old.nextSibling;
      });
      while (cursor) { var next = cursor.nextSibling; a.removeChild(cursor); cursor = next; }
    }
    // The wide header and narrow toolbar have different parents. Reuse
    // their search input across the breakpoint, including its selection.
    var search = root.querySelector('#psearch, #wksearch');
    children(root, t.content);
    if (search && !root.contains(search)) {
      var next = root.querySelector('#' + search.id);
      if (next && next.isEqualNode(search) && next.value === search.value) next.replaceWith(search);
    }
  }
  // IntersectionObserver is clipped by the drawer/card scrollports. Merely
  // mounting handles never loads bodies; visible rows batch on the adapter's
  // next tick. Existing observed rows need re-requesting after a version delta.
  var detailObserver = null, detailNodes = new Set(), visibleDetails = new Set();
  function observeDetails(body) {
    if (!AD.detail || !VS || !VS.projection) return;
    if (!detailObserver && typeof IntersectionObserver === 'function') detailObserver = new IntersectionObserver(function (entries, observer) {
      if (observer !== detailObserver || !viewingTabs()) return;
      entries.forEach(function (entry) { if (detailNodes.has(entry.target) && entry.isIntersecting) visibleDetails.add(entry.target); else visibleDetails.delete(entry.target); });
      requestVisibleDetails();
    });
    detailNodes.forEach(function (n) { if (!n.isConnected || !body.contains(n)) { if (detailObserver) detailObserver.unobserve(n); detailNodes.delete(n); visibleDetails.delete(n); } });
    Array.prototype.forEach.call(body.querySelectorAll('.irow[data-item], .kcard[data-item], .citem[data-item]'), function (n) {
      if (detailNodes.has(n)) return;
      detailNodes.add(n);
      if (detailObserver) detailObserver.observe(n);
      // Older browsers still fetch an explicitly expanded item's detail.
    });
    requestVisibleDetails();
  }
  function requestVisibleDetails() {
    if (!AD.detail || !VS || !VS.projection || !viewingTabs()) return;
    var ids = {};
    visibleDetails.forEach(function (n) { if (n.isConnected) ids[n.getAttribute('data-item')] = true; });
    AD.detail(ui.store, Object.keys(ids));
  }
  function afterRender(name) {
    if (X.rendered) X.rendered(name, VS, H);
    if (O.onRender) O.onRender(UNREADS);
  }
  function placeItemWindow(inline, open) {
    var win = $('tkwin'), dialog = win.firstElementChild, sheet = $('tksheet');
    var parent = inline ? sheet : document.body;
    if (win.parentNode !== parent) parent.appendChild(win);
    sheet.classList.toggle('tk-detail', inline && open);
    win.hidden = !open;
    dialog.setAttribute('role', inline ? 'region' : 'dialog');
    dialog.setAttribute('aria-labelledby', 'iw-title');
    if (inline) dialog.removeAttribute('aria-modal');
    else dialog.setAttribute('aria-modal', 'true');
    setInert(open && !inline);
  }
  function render(scheduleView) {
    renderDue = false;
    syncHandles();
    order.forEach(function (n) { vss[n] = AD.view(n); });
    Object.keys(vss).forEach(function (n) { if (order.indexOf(n) < 0) delete vss[n]; });
    // An unavailable editor keeps its last model until the store returns
    // or the user closes it. Never submit against a fallback store.
    if (ui.docking && ui.store && !vss[ui.store] && ($('tkdlg').open || $('tkorged').open)) {
      renderHandles();
      return;
    }
    dropGone();
    var name = ui.store;
    VS = name ? vss[name] : null; EV = {};
    UNREADS = { store: name, ready: false, entries: [] };
    renderHandles();
    var tkd = $('tkdrawer'), tkOpen = !!ui.open;
    tkd.classList.toggle('open', tkOpen);
    if (tkd.hasAttribute('open') !== tkOpen) {
      if (tkOpen) tkd.setAttribute('open', ''); else tkd.removeAttribute('open');
    }

    // the store renders into the store page or the drawer, never both (the card ids are unique)
    var body = ui.page ? $('tkpage') : $('tkbody'), sb = $('tkwinbody');
    var paint = viewing() || (!ui.docking && ui.win);
    var inline = !!(ui.docking && !ui.page);
    var view = name && storeView(name);
    var top2 = view && view.winTop;
    var other = ui.page ? $('tkbody') : $('tkpage');
    $('tkpage').hidden = !ui.page; document.body.classList.toggle('tk-paged', !!ui.page);
    trackerActivity();
    if (ui.composing && !VS) return;
    if (other.firstChild) other.innerHTML = '';
    if (inline && $('tkwin').parentNode !== $('tksheet')) placeItemWindow(true, false);
    if (!VS) { // nothing to show yet: the store is loading, or its view could not be read
      hideTip();
      if (paint || !ui.docking) body.innerHTML = (ui.docking && !ui.page ? '<div class="tk-title">' + dockTools(name) + '</div>' : '') + '<div class="tk-wait">' + esc(name ? AD.error(name) || wsT("js.tk.loading") : wsT("js.tk.nostore")) + '</div>';
      if (paint && ui.docking) body.inert = false;
      if (!ui.docking) ui.win = false;
      placeItemWindow(inline, false);
      sb.innerHTML = '';
      afterRender(name);
      if (!ui.docking) measure();
      wkFrameSync(null);
      return;
    }
    var s = viewerOf(name), v = memberOf(s);
    VS.events.forEach(function (e) { EV[e.id] = e; });
    if (ui.item && !VS.items[ui.item]) {
      if (ui.docking) { keepItemDraft(); parkThread(); ui.iedit = null; }
      ui.item = null; ui.win = false;
    }
    // per-render row marks: flagged writes in an item's own thread, unread notification entries per item
    FLAGGED = VS.itemFlags || {}; UNREAD = {};
    if (!VS.projection) VS.events.forEach(function (e) { if (e.status === 'flagged' && e.thread && VS.items[e.thread]) FLAGGED[e.thread] = (FLAGGED[e.thread] || 0) + 1; });
    var rm = readMap();
    UNREADS.ready = true;
    feedEntries(v).forEach(function (x) {
      if (rm[x.key]) return;
      UNREAD[x.item] = (UNREAD[x.item] || 0) + 1;
      var src = x.ev && (VS.comments[x.ev] || EV[x.ev]), who = x.author || src && (src.author || src.member);
      UNREADS.entries.push({ store: name, item: x.item, ev: x.ev, key: x.key, kind: x.kind, label: wsT(NK[x.kind]), title: VS.items[x.item].title || alias(x.item), author: who ? nm(who) : '' });
    });
    // With no drawer, store page, or item window open, nothing of the store shows but its
    // handle: the marks above and the host's rendered hook stay current, the drawer is left as
    // it is (the render that opens it draws it), and nothing is measured but the handle row.
    if (ui.composing || (viewing() && (scheduleView || !ui.width || document.hidden))) {
      // A hidden document can pause frames between the notification and
      // paint. Urgent delivery must not wait for that frame.
      if (O.onRender) O.onRender(UNREADS);
      queueTrackerRender();
      return;
    }
    if (!paint && ui.docking) {
      setInert(false);
      afterRender(name);
      return;
    }
    if (!paint) {
      hideTip();
      insPar(null); HV = null;
      $('tkwin').hidden = true; setInert(false);
      if (sb.firstChild) sb.innerHTML = '';
      dropEditorState(false);
      if (MN && MN.kind === 'sync') { $('tkmenu').innerHTML = syncPopHtml(); placeMenu(); }
      else if (MN && mnStale()) closeMenu(false, true);
      ui.itemChanged = false; ui.clearDraft = false;
      afterRender(name);
      if (!ui.docking) measure();
      wkFrameSync(null);
      return;
    }

    if (ui.docking && sb.inert) $('tkbody').inert = sb.inert = false;
    if (windowHold && (windowHold.store !== name || windowHold.item !== ui.item || ui.itemChanged || ui.clearDraft)) windowHold = null;
    var draft = ui.clearDraft ? '' : windowHold ? windowHold.draft :
      !ui.itemChanged && paintedStore === name && $('cbox') ? $('cbox').value : (ui.docking || !ui.itemChanged) ? ui.comment || '' : '';
    // cards scroll inside; keep each card's scroll and the focused row across the re-render
    var scrolls = view.cards, fa = document.activeElement;
    if ((paintedStore !== name && body.contains(fa)) || ((paintedStore !== name || ui.itemChanged) && sb.contains(fa))) fa = null;
    var focusRk = fa && fa.closest && body.contains(fa) && fa.closest('[data-rk]');
    focusRk = focusRk && focusRk.getAttribute('data-rk');
    var focusSearch = fa && (fa.id === 'psearch' || fa.id === 'wksearch') ? [fa.id, fa.selectionStart, fa.selectionEnd, fa.selectionDirection] : null;
    // the wiki's page and tree scroll inside the card body; a page just opened starts at the top
    var wkScroll = view.wiki;
    // an inline input (new item, subtask, in-place edit, the composer) keeps focus and its caret
    var focusKeep = fa && fa.id && fa.hasAttribute('data-keep') ? [fa.id, fa.selectionStart, fa.selectionEnd, fa.selectionDirection] : null;
    // an editor's Write / Preview toggle keeps focus too (it has focus while the editor previews)
    var focusTab = fa && fa.classList && fa.classList.contains('tked-tab') ? '.tked-tab[data-ed="' + CSS.escape(fa.getAttribute('data-ed')) + '"][data-mode="' + fa.getAttribute('data-mode') + '"]' : null;
    var focusFk = fa && fa.closest && (body.contains(fa) || sb.contains(fa)) && fa.closest('[data-fk]'); // the fold buttons keep keyboard focus across their re-render
    focusFk = focusFk && focusFk.getAttribute('data-fk');
    hideTip();
    insPar(null); HV = null;
    var open = !!(ui.win && ui.item), tabs = viewingTabs();
    if (ui.docking && !tabs && paintedTabs) pauseTrackerTabs(name, ui.item);
    placeItemWindow(inline, open);
    if (viewing()) {
      var drawer = drawerHtml(name, v);
      if (VS.projection || ui.docking) patchTrackerHTML(body, drawer); else body.innerHTML = drawer;
      if (tabs) {
        if (!open) placeSub();
        placeNew();
        Array.prototype.forEach.call(body.querySelectorAll('.card[id] > .cbody'), function (c) {
          var top = scrolls[c.parentNode.id] || 0;
          if (top || paintedStore !== name) c.scrollTop = top;
        });
        body.scrollTop = view.top;
        wkAfterDraw(body, wkScroll);
        restoreTrackerAnchor(view);
        paintedTabs = name;
      }
      paintedStore = name;
      if (focusStore === name) {
        focusStore = null;
        var selected = document.activeElement;
        if (selected === document.body || $('tksheet').contains(selected) || selected === $('tkf-' + name)) {
          focusKeep = (open ? view.winField : view.field) || focusKeep;
        }
      }
      if (focusSearch && $(focusSearch[0])) { $(focusSearch[0]).focus({ preventScroll: true }); $(focusSearch[0]).setSelectionRange(focusSearch[1], focusSearch[2], focusSearch[3]); }
      var ff = focusFk && lastInput === 'key' && body.querySelector('[data-fk="' + CSS.escape(focusFk) + '"]');
      if (ff) ff.focus({ preventScroll: true });
      var fr = focusRk && lastInput === 'key' && body.querySelector('[data-rk="' + CSS.escape(focusRk) + '"]');
      if (fr) fr.focus({ preventScroll: true });
      var sr = ui.sel && body.querySelector('[data-rk="' + CSS.escape(ui.sel) + '"]');
      if (sr && !open) placeMore(sr);
    }
    dropEditorState(open);
    if (open) {
      paintedStore = name;
      var ready = !AD.detail || AD.detail(name, [ui.item]);
      // A summary invalidates the old detail before its replacement arrives.
      // Preserve the draft/caret/scroll across that loading gap, not just a
      // synchronous redraw. Item switches and successful posts still clear it.
      if (!ready && !windowHold) windowHold = { store: name, item: ui.item, draft: draft, focus: focusKeep, top: top2 };
      if (ready && windowHold) { draft = windowHold.draft; focusKeep = focusKeep || windowHold.focus; top2 = windowHold.top; windowHold = null; }
      ui.comment = draft;
      var windowBody = ready ? windowHtml(v, VS.items[ui.item]) :
        '<h2 id="iw-title">' + esc(VS.items[ui.item].title) + '</h2><p role="status">' + esc(AD.detailError && AD.detailError(name) || wsT('js.tk.loading')) + '</p>' +
        btn('detail-retry', wsT('js.preview.reload'), {}) + btn('win-close', wsT('js.tk.win.close'), {});
      if (VS.projection || ui.docking) patchTrackerHTML(sb, windowBody); else sb.innerHTML = windowBody;
      wkMarkLinks(sb);
      if (!ui.docking && ui.itemChanged) top2 = view.winTop = 0;
      sb.scrollTop = top2;
      // the notification's target: a thin mark stays while the window is open; the flash and the scroll happen once
      var fx = ui.focus && focusTarget(sb, ui.focus.ev);
      if (fx) {
        fx.classList.add('fx-mark');
        if (ui.focus.flash) { fx.classList.add('fx-flash'); fx.scrollIntoView({ block: 'center' }); }
      }
      if (ui.focus && ready) ui.focus.flash = false;
      var wf = focusFk && lastInput === 'key' && sb.querySelector('[data-fk="' + CSS.escape(focusFk) + '"]');
      if (wf) wf.focus({ preventScroll: true });
    } else { sb.innerHTML = ''; windowHold = null; }
    if (open) placeSub();
    var fk2 = focusKeep && $(focusKeep[0]);
    if (fk2 && fk2 !== document.activeElement) { fk2.focus({ preventScroll: true }); try { fk2.setSelectionRange(focusKeep[1], focusKeep[2], focusKeep[3]); } catch (x) { /* not a text field */ } }
    var ft = focusTab && document.querySelector(focusTab);
    if (ft) ft.focus({ preventScroll: true });
    if (MP) window.wsReadPhase(function () {
      if (MP && !document.hidden) mentionScroll();
    }, { owner: 'tracker', key: 'mention' });
    // the menu stays over the redraw: the status popover follows the store, an item menu closes with its item
    if (MN && MN.kind === 'sync') {
      var mIn = $('tkmenu').contains(document.activeElement);
      $('tkmenu').innerHTML = syncPopHtml(); placeMenu();
      if (mIn) { var mf = $('tkmenu').querySelector('button'); if (mf) mf.focus({ preventScroll: true }); }
    } else if (MN && mnStale()) closeMenu(false, true);
    ui.itemChanged = false; ui.clearDraft = false;
    if (ui.docking && view.menu && !MN) resumeMenu(view);
    if (tabs) observeDetails(body);
    afterRender(name);
    measure();
    wkFrameSync(tabs ? body : null); // after measure: the drawer hangs where the header ends
  }

  // A store comes on screen: the immediate check, then what is new is shown once. What
  // the check brings in is new on this showing too: when the check lands after this
  // returns (a network round trip), those keys join the fresh set and are marked seen
  // then, so they do not come back as a badge on the next open. A check that lands
  // synchronously is already in the view read below.
  function bringUp(name) {
    var now = true, shown;
    checkNow(name, function () {
      if (now || ui.store !== name || ui.fresh !== shown || !viewing()) return;
      vss[name] = AD.view(name);
      markSeen(name, true);
      if (ui.docking) queueTrackerRender(); else render();
    });
    now = false;
    vss[name] = AD.view(name);
    markSeen(name);
    shown = ui.fresh;
  }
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

