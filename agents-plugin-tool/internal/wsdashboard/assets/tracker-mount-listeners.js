    document.addEventListener('submit', function (e) {
      var f = e.target;
      if (f.closest && f.closest('#tkdlg, #tkmenu')) { e.preventDefault(); submit(f); }
      else if (f.closest && f.closest('.wk-form')) { e.preventDefault(); wkCreate(); }
    });
    // the search box filters as you type; the render rebuilds the panel, so focus and the caret are put back (see render),
    // and an IME composition (Korean, Japanese) is left alone until it commits
    function searchInput(e) {
      if (e.isComposing || !own(e.target)) return;
      if (e.target.id === 'psearch') { panelState().q = e.target.value; render(); }
      else if (e.target.id === 'wksearch') { wk().q = e.target.value; render(); }
      else if (e.target.id === 'wk-wname') wkNameInput(e.target);
    }
    document.addEventListener('input', searchInput);
    document.addEventListener('compositionend', searchInput);
    document.addEventListener('change', function (e) {
      var t = e.target;
      if (!own(t)) return;
      if (t.id === 'tk-store-switch') {
        var nextStore = t.value;
        t.value = ui.dockStore; // reflect a new selection only once the core accepts it
        ui.navigation = null;
        ui.docking.open(nextStore);
      }
      else if (t.id === 'f-kind') { ui.kind = t.value; render(); }
      else if (t.id === 'f-status') { ui.status = t.value; render(); }
      else if (t.id === 'a-family') { ui.act.family = t.value; render(); }
      else if (t.id === 'a-member') { ui.act.member = t.value; render(); }
      else if (t.closest('#tkdlg form')) {
        var df = t.closest('form');
        if (t.name === 'saved') { // picking a saved profile fills the fields
          var o = t.options[t.selectedIndex], sp = o && o.getAttribute('data-p');
          if (sp) { var pr = JSON.parse(sp); df.elements.org.value = pr.org; df.elements.family.value = pr.family; df.elements.given.value = pr.given; if (df.elements.nid) df.elements.nid.value = asciiId(pr.given); }
        }
        if (t.name === 'rtype') rtypeShow(df);
        profileView(df);
      }
    });
    // the inline inputs keep their text in ui, so a re-render draws it back
    document.addEventListener('input', function (e) {
      var t = e.target;
      if (!own(t)) return;
      if (t.id === 'cbox') { ui.commentPost = null; ui.comment = t.value; }
      else if (t.id === 'tknew' && ui.nrow[ui.store]) ui.nrow[ui.store].val = t.value;
      else if (t.id === 'tkknew' && ui.knew[ui.store]) ui.knew[ui.store].val = t.value;
      else if (t.id === 'tksub' && ui.sub) ui.sub.val = t.value;
      else if (t.id === 'tkned' && ui.ned) ui.ned.val = t.value;
      else if (t.id === 'tkaq' && MN && MN.step === 'assign') { var as = asgState(); as.q = t.value; as.idx = 0; asgDraw(); }
      else if (t.id === 'tkmq' && MN) { MN.q = t.value; var ml = $('tkmenu').querySelector('.mlist'); if (ml) ml.innerHTML = mqList(VS.items[MN.item]); }
      else if (t.id === 'tkmvq' && MN && MN.mv) { MN.q = t.value; var mvl = $('tkmenu').querySelector('.mlist'); if (mvl) mvl.innerHTML = moveList(MN.mv); }
      else edKeep(t);
      if (mentionBox(t)) mentionSync(); // also mid-composition: the popup filters on the composing text
    });
    document.addEventListener('input', function (e) {
      var t = e.target, df = t.closest && t.closest('#tkdlg form');
      if (!df || !df.elements.given) return;
      if (df.elements.saved && PROFILE_FIELDS.indexOf(t.name) >= 0) df.elements.saved.value = '';
      // the register dialog's member id follows the given name until it is typed in
      if (df.getAttribute('data-kind') === 'register' && df.elements.nid) {
        if (t.name === 'nid') df.elements.nid.removeAttribute('data-auto');
        else if (t.name === 'given' && df.elements.nid.hasAttribute('data-auto')) df.elements.nid.value = asciiId(t.value);
      }
      profileView(df);
    });
    // typing into the last priority row opens the next blank one, up to PRIO_MAX
    document.addEventListener('input', function (e) {
      var pf = e.target.closest && e.target.closest('#tkdlg form[data-kind="sprio"]');
      if (!pf || !/^pname\d+$/.test(e.target.name) || !e.target.value.trim()) return;
      var pn = 0;
      while (pf.elements['pname' + pn]) pn++;
      if (e.target.name !== 'pname' + (pn - 1) || pn >= PRIO_MAX) return;
      e.target.parentNode.insertAdjacentHTML('afterend', prioRow(pn, '', false));
    });
    document.addEventListener('input', function (e) {
      var f = e.target.closest && e.target.closest('#tkdlg form[data-kind="unregister"]');
      if (f) unregReady(f);
    });
    document.addEventListener('dragstart', function (e) {
      var c = own(e.target) && e.target.closest('[data-drag]');
      if (!c) return;
      e.dataTransfer.setData('text/plain', c.getAttribute('data-drag'));
      e.dataTransfer.effectAllowed = 'move';
    });
    document.addEventListener('dragover', function (e) {
      if (own(e.target) && (e.target.closest('[data-kcol]') || (edDrop(e) && hasFiles(e)))) e.preventDefault();
    });
    // the list's move drag (mvStart): its own listeners, apart from the kanban's above
    document.addEventListener('dragstart', function (e) {
      var row = own(e.target) && e.target.closest && e.target.closest('#card-items .irow[draggable="true"]');
      if (row && VS) mvStart(e, row);
    });
    document.addEventListener('dragover', mvOver);
    document.addEventListener('dragleave', function (e) { if (MVS && !(e.relatedTarget && MVS.list.contains(e.relatedTarget))) mvHide(); });
    document.addEventListener('drop', mvDropped);
    document.addEventListener('dragend', function () { if (MV) mvEnd(); });
    // an image pasted into an editor's textarea, or dropped on an editor (edImages); a paste that
    // also carries text (a copied web page) still pastes its text
    document.addEventListener('paste', function (e) {
      var t = mentionBox(e.target), files = t ? filesOf(e.clipboardData) : [];
      if (!files.length) return;
      if (Array.prototype.indexOf.call(e.clipboardData.types || [], 'text/plain') < 0) e.preventDefault();
      edImages(t.id, files, false);
    });
    document.addEventListener('drop', function (e) {
      var wrap = own(e.target) && edDrop(e);
      if (!wrap || !hasFiles(e)) return;
      e.preventDefault();
      edImages(wrap.getAttribute('data-ed'), filesOf(e.dataTransfer), true);
    });
    document.addEventListener('drop', function (e) {
      var col = own(e.target) && e.target.closest('[data-kcol]');
      if (!col) return;
      e.preventDefault();
      var item = e.dataTransfer.getData('text/plain');
      if (item) dropOn(item, col.getAttribute('data-kcol'));
    });
    document.addEventListener('error', imgRetry, true); // an image's error does not bubble
    document.addEventListener('pointerdown', function (e) { lastPointer = e.pointerType || 'mouse'; lastInput = 'pointer'; }, true);
    document.addEventListener('mouseover', function (e) {
      var tt = own(e.target) && e.target.closest('[data-tip]');
      if (tt && tt !== tipFor) showTip(tt); else if (!tt && tipFor) hideTip();
      var row = own(e.target) && e.target.closest('.irow');
      if (row && !row.contains(e.relatedTarget)) placeMore(row);
      linkHi(own(e.target) && e.target.closest('.kcard, .citem'));
    });
    document.addEventListener('focusin', function (e) {
      if (MP && e.target.id !== MP.box) mentionClose();
      var row = own(e.target) && e.target.closest('.irow'), card = own(e.target) && e.target.closest('.kcard, .citem');
      if (row) placeMore(row);
      linkHi(card);
      if (own(e.target) && e.target.matches('button[data-tip]')) showTip(e.target); else if (card) showTip(card); else if (tipFor) hideTip();
    });
    document.addEventListener('mousemove', insMove);
    // a right-click on a row, card, entry, or the item window header opens its menu at the pointer
    document.addEventListener('contextmenu', function (e) {
      var t = e.target;
      if (!own(t) || t.closest('#tkmenu, #tkdlg, #tkpm, input, textarea, select, a[href]:not([href="#"])')) return;
      var m = t.closest('[data-mitem], [data-item]');
      if (!m) return;
      e.preventDefault();
      itemMenu(m.getAttribute('data-mitem') || m.getAttribute('data-item'), m, { x: e.clientX, y: e.clientY });
    });
    document.addEventListener('mouseout', function (e) { if (!e.relatedTarget && tipFor) hideTip(); });
    // the caret moved without an edit (arrow keys, Home/End): the popup follows the token under it
    document.addEventListener('keyup', function (e) {
      if (mentionBox(e.target) && /^(ArrowLeft|ArrowRight|Home|End)$/.test(e.key)) mentionSync();
    });
    // the shared CC / assign picker modal (#tkpm): clicks, search input, IME commit, keyboard, and backdrop/Esc close
    $('tkpm').addEventListener('click', pmClick);
    $('tkpm').addEventListener('input', pmInput);
    $('tkpm').addEventListener('compositionend', pmInput);
    $('tkpm').addEventListener('keydown', pmKey);
    $('tkpm').addEventListener('cancel', function (e) { e.preventDefault(); pmClose(true); });
    // the assign popover's rows and chip buttons act on click without taking focus from its search field
    $('tkmenu').addEventListener('mousedown', function (e) { if (e.target.closest('.ap-list .aopt, .ap-chips .ax')) e.preventDefault(); });
    // focus leaving the labels step or the range picker applies the pick (menuFocusOut); focus going
    // to the capsule stays inside, and focus leaving the capsule counts as leaving the menu
    $('tkmenu').addEventListener('focusout', menuFocusOut);
    $('tkcap').addEventListener('focusout', menuFocusOut);
    // the capsule discards on its own click (the [data-act] dispatch would apply first) and keeps focus where it is
    $('tkcap').addEventListener('click', function (e) { e.preventDefault(); e.stopPropagation(); menuDiscard(); });
    $('tkcap').addEventListener('mousedown', function (e) { e.preventDefault(); });
    // the range picker: handle drags, a tap on an empty grid, typed dates
    $('tkmenu').addEventListener('pointerdown', rangeDown);
    $('tkmenu').addEventListener('pointermove', rangeMove);
    $('tkmenu').addEventListener('pointerup', rangeUp);
    $('tkmenu').addEventListener('pointercancel', rangeUp);
    $('tkmenu').addEventListener('input', function (e) { if (e.target.hasAttribute && e.target.hasAttribute('data-rin')) rangeInput(e.target); });
    $('tkmenu').addEventListener('mousemove', function (e) {
      var o = e.target.closest('.aopt[data-ai]'), i = o && Number(o.getAttribute('data-ai'));
      if (!o || !MN || !MN.as || i === MN.as.idx) return;
      MN.as.idx = i;
      Array.prototype.forEach.call($('tkalist').querySelectorAll('.aopt'), function (x) { x.classList.toggle('on', x === o); });
      $('tkaq').setAttribute('aria-activedescendant', o.id);
    });
    // a row is picked on mousedown, so the box keeps focus and its caret
    $('tkmpop').addEventListener('mousedown', function (e) {
      e.preventDefault();
      var o = e.target.closest('[data-mp]');
      if (o) mentionPick(Number(o.getAttribute('data-mp')));
    });
    $('tkmpop').addEventListener('mousemove', function (e) {
      var o = e.target.closest('[data-mp]'), i = o && Number(o.getAttribute('data-mp'));
      if (o && MP && i !== MP.idx) { MP.idx = i; mentionDraw($(MP.box)); }
    });
    document.addEventListener('keydown', function (e) {
      lastInput = 'key';
      var t = e.target, id = t.id, chord = e.key === 'Enter' && (e.metaKey || e.ctrlKey) && !e.isComposing, plain = e.key === 'Enter' && !e.isComposing && !e.shiftKey && !e.metaKey && !e.ctrlKey;
      if (ui.composing || e.isComposing || e.keyCode === 229) return;
      if (MN && menuHas(t)) { menuKey(e); return; }
      // Shift+F10 or the menu key opens the focused row's menu under it
      if ((e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) && own(t) && !t.closest('#tkdlg, input, textarea, select')) {
        var mk = t.closest('[data-mitem], [data-item]');
        if (mk) { e.preventDefault(); itemMenu(mk.getAttribute('data-mitem') || mk.getAttribute('data-item'), t.closest('[data-rk]') && !t.matches('button') ? t.closest('[data-rk]') : t); }
        return;
      }
      // an editor showing its preview (focus on its toggle or the pane): Cmd/Ctrl+Enter saves or
      // sends as in its textarea, and Esc goes back to writing rather than closing the window
      var edw = own(t) && t.closest && t.closest('.tked-tabs, .tked-pv') && t.closest('.tked'), eid = edw && edw.getAttribute('data-ed');
      if (eid && ui.edpv[eid] && (chord || e.key === 'Escape')) {
        e.preventDefault();
        if (e.key === 'Escape') edMode(eid, 'write');
        else if (eid === 'iw-ebody') saveEdit();
        else if (eid === 'tkcedit') saveCedit();
        else if (eid === 'wk-ebody') wkSave();
        else if (eid === 'cbox' && $('tkcsend')) quick('comment', $('tkcsend'));
        return;
      }
      // the inline inputs: Enter (or Cmd/Ctrl+Enter in a multi-line field) writes, Esc leaves
      if (own(t) && t.hasAttribute && t.hasAttribute('data-keep')) {
        var esc1 = e.key === 'Escape';
        if (id === 'tknew') { if (plain) { e.preventDefault(); createNew(); } else if (esc1) { e.preventDefault(); closeNewRow(); } return; }
        if (id === 'tkknew') { if (plain) { e.preventDefault(); createKnew(); } else if (esc1) { e.preventDefault(); closeKnew(); } return; }
        if (id === 'tkned') { if (plain) { e.preventDefault(); saveRowEdit(); } else if (esc1) { e.preventDefault(); endRowEdit(); } return; }
        if (id === 'tksub') { if (plain) { e.preventDefault(); createSub(); } else if (esc1) { e.preventDefault(); closeSub(); } return; }
        if (id === 'iw-etitle' || id === 'iw-eproj') { if (plain || chord) { e.preventDefault(); saveEdit(); } else if (esc1) { e.preventDefault(); endEdit(); } return; }
        if (t.hasAttribute('data-mention')) {
          // an editor: the Enter that commits an IME composition neither picks, saves, nor sends;
          // while the popup is open, its keys come first and Esc closes it, not the editor
          if (e.isComposing || e.keyCode === 229) return;
          var mp = MP && MP.box === id;
          if (mp && MP.ids.length) {
            if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); MP.idx = (MP.idx + (e.key === 'ArrowDown' ? 1 : MP.ids.length - 1)) % MP.ids.length; mentionDraw(t); return; }
            if ((e.key === 'Enter' || e.key === 'Tab') && !e.shiftKey) { e.preventDefault(); mentionPick(MP.idx); return; }
          }
          if (mp && esc1) { e.preventDefault(); mentionClose(); return; }
        }
        if (id === 'iw-ebody') { if (chord) { e.preventDefault(); saveEdit(); } else if (esc1) { e.preventDefault(); endEdit(); } return; }
        if (id === 'tkcedit') { if (chord) { e.preventDefault(); saveCedit(); } else if (esc1) { e.preventDefault(); endCedit(); } return; }
        if (id === 'wk-ebody') { if (chord) { e.preventDefault(); wkSave(); } else if (esc1) { e.preventDefault(); wkCancel(); } return; }
        if (id === 'wk-epath') { if (plain || chord) { e.preventDefault(); wkSave(); } else if (esc1) { e.preventDefault(); wkCancel(); } return; }
        if (id === 'wk-wname' || id === 'wk-wfirst') { if (plain) { e.preventDefault(); wkCreate(t); } else if (esc1 && wk().creating) { e.preventDefault(); wk().creating = false; render(); } return; }
        if (id === 'cbox' && chord) { e.preventDefault(); if ($('tkcsend')) quick('comment', $('tkcsend')); return; }
      }
      // Esc in the search box clears it first; with it empty, Esc goes on to close the window or the drawer
      if (e.key === 'Escape' && e.target.id === 'psearch' && e.target.value && own(e.target)) { e.preventDefault(); panelState().q = ''; render(); if ($('psearch')) $('psearch').focus(); return; }
      if (e.key === 'Escape' && e.target.id === 'wksearch' && e.target.value && own(e.target)) { e.preventDefault(); wk().q = ''; render(); if ($('wksearch')) $('wksearch').focus(); return; }
      // Esc closes an open wiki menu before anything else
      if (e.key === 'Escape' && own(t) && AD.wiki && ui.store && (wk().pick || wk().more)) { e.preventDefault(); wk().pick = wk().more = false; render(); return; }
      // keyboard: a focused row shows its actions and details; Enter opens its item window
      if (e.key === 'Enter' && e.target.classList && e.target.classList.contains('irow') && own(e.target)) { e.preventDefault(); showItem(e.target.getAttribute('data-item')); return; }
      // ArrowRight unfolds a focused tree row, ArrowLeft folds it
      if ((e.key === 'ArrowRight' || e.key === 'ArrowLeft') && e.target.classList && e.target.classList.contains('irow') && own(e.target)) {
        var tw = e.target.querySelector(':scope > .ir-main > .tw[data-act]');
        if (tw && (tw.getAttribute('aria-expanded') === 'true') === (e.key === 'ArrowLeft')) { e.preventDefault(); tw.click(); }
        return;
      }
      // a host that handled this Esc itself (its own menu, say) marks it defaultPrevented
      if (e.key !== 'Escape' || e.defaultPrevented || $('tkdlg').open || $('tkorged').open || ($('tkpm') && $('tkpm').open)) return;
      if (ui.win && (ui.page || !ui.docking || (viewing() && own(t)))) closeItemWindow();
      else if (viewing() && mselOn()) { e.preventDefault(); mselClear(); render(); }
      else if (ui.open) collapse();
    });
    // Width belongs to the mounted sheet or page. The window can still
    // change the drawer's available height without resizing its contents.
    window.addEventListener('resize', function () {
      if (document.hidden || !(viewing() || (!ui.docking && ui.win))) return;
      if (MN) closeMenu(false);
      if (MP) window.wsReadPhase(function () { if (MP && !document.hidden) mentionScroll(); }, { owner: 'tracker', key: 'mention' });
      if (ui.open) scheduleDrawerHeight();
      if (!window.ResizeObserver) queueTrackerRender();
      measure(); wkFramePlace();
    });
    // Header wrapping and composer resize/display changes need no window resize.
    // Measure outside the observer callback: header padding can itself resize it.
    // The handle row shows with every surface closed (its width is --tkhw), so its
    // observer stays attached; the header and composer boundary only place an open
    // drawer, so their observer is lease-managed and detaches while it is closed.
    var drawerObserver = null, drawerSizes = new Map(), drawerSkip = new Set();
    if (window.ResizeObserver) {
      new ResizeObserver(function () { measure(); }).observe($('tkhandles'));
      drawerObserver = new ResizeObserver(function (entries) {
        var changed = false;
        entries.forEach(function (entry) {
          var box = entry.borderBoxSize, size = box && (box[0] || box), key = size ? size.inlineSize + 'x' + size.blockSize : '';
          var skip = drawerSkip.delete(entry.target);
          if (key && drawerSizes.get(entry.target) === key) return;
          drawerSizes.set(entry.target, key);
          if (!skip) changed = true;
        });
        if (!changed) return;
        window.wsReadPhase(function () {
          if (document.hidden || !ui.open || ui.page || (ui.docking && !ui.active)) return;
          measure();
          scheduleDrawerHeight();
          wkFramePlace();
        }, { owner: 'tracker', key: 'drawer-observer' });
      });
    }
    // Reattaching reports every target once. Waking refreshes once instead: an open
    // renders and measures, so the keyed measure below coalesces with it, and the
    // reattach delivery only records sizes. Opening therefore measures once.
    var drawerTargets = [O.header, O.drawerBoundary].filter(Boolean);
    installTrackerLeases(drawerObserver, drawerTargets, function () {
      drawerSkip = new Set(drawerTargets);
      measure();
      scheduleDrawerHeight();
    });
    // the store page route: reload on #/<storeId> restores the page; back and forward follow the hash
    window.addEventListener('pagehide', function () {
      keepItemDraft(); trackerScrollTargets = new Set();
      window.wsLayoutScheduler.cancelOwner('tracker');
    });
    window.addEventListener('hashchange', applyRoute);
    window.addEventListener('popstate', function () { if (routeStore() !== ui.page) applyRoute(); });
    // the host opened its own drawer: an open store collapses (and so syncs)
    document.addEventListener('ws:drawer-open', function () { if (ui.open) collapse(); });
