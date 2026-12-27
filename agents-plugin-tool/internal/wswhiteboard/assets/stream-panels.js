// Panel fold state, clocks, link menus, and history bindings.
  // Current panel folds follow pN; historical-version folds still use their
  // independent entry keys. The additive browser record is not board data.
  // A record exists only once the reader explicitly folds or unfolds a panel
  // (a fold control or header click, a paired head button): first sight,
  // capture, restore and server-closed defaults never write one, so the
  // server's default (every latest panel of an open topic opens) stands.
  // The v2 key drops the old auto-captured records once: those could not be
  // told from real folds, so earlier folds and read marks reset (8291).
  function panelStateKit(win) {
    var doc = win.document || document, html = doc.documentElement;
    var scope = html && html.getAttribute && (html.getAttribute('data-rid') || html.getAttribute('data-wb-reply'));
    function syncExpanded(panel, open) {
      var val = String(!!open);
      if (panel.tagName === 'DETAILS') {
        // Phase 1 keeps standalone .pmark aria-expanded in sync until Phase 2 removes its button role.
        var sum = panel.firstElementChild;
        if (sum && sum.tagName === 'SUMMARY') sum.querySelectorAll('.pmark, .pchev').forEach(function (b) { b.setAttribute('aria-expanded', val); });
        return;
      }
      var head = panel.querySelector(':scope > .entry-panel-head');
      if (head) head.setAttribute('aria-expanded', val);
      var chev = panel.querySelector(':scope > .entry-panel-tools > .pchev');
      if (chev) chev.setAttribute('aria-expanded', val);
    }
    function bindHeader(onIntend) {
      function panelHeader(e) {
        var target = e.target;
        if (target && target.nodeType === 3) target = target.parentElement;
        if (!target || !target.closest) return;
        var fold = target.closest('.pchev');
        var head = target.closest('summary, button.entry-panel-head');
        var panel = null;
        if (head) {
          var hp = head.parentElement;
          if (hp && ((head.tagName === 'SUMMARY' && hp.matches('details.entry-panel')) ||
                     (head.tagName === 'BUTTON' && hp.matches('div.entry-panel')))) {
            panel = hp;
          }
        }
        if (!panel && fold) {
          var tools = fold.closest('.entry-panel-tools');
          var tp = tools && tools.parentElement;
          if (tp && tp.matches('div.entry-panel')) {
            panel = tp;
            head = tp.querySelector(':scope > .entry-panel-head');
          }
        }
        if (!panel) return;
        // Phase 1 retains role="button" tabindex="0" on standalone .pmark until Phase 2 unifies templates.
        var mark = !fold && panel.tagName === 'DETAILS' && target.closest('.pmark');
        if (e.type === 'keydown') {
          // Native <button> converts Enter/Space into click; handle keydown only for summary/span controls.
          if ((head && head.tagName === 'BUTTON') || (fold && fold.tagName === 'BUTTON')) return;
          if ((e.key !== 'Enter' && e.key !== ' ') || (!fold && !mark && target !== head)) return;
        }
        // Native interactive children inside <summary> keep their own behavior.
        var nested = !fold && target.closest('a,button,input,textarea,select');
        if (nested && nested !== head) return;
        if (!fold && !mark && target.closest('[role="button"],.pmeta-actions,.d-zoom-grp,.ppin,.d-max,.d-min,.pfmention')) {
          if (e.type === 'click') e.preventDefault();
          return;
        }
        if (!fold) {
          var sel = window.getSelection && window.getSelection();
          if (sel && !sel.isCollapsed && head && head.contains(sel.anchorNode)) { e.preventDefault(); return; }
          if (e.type === 'click' && e.detail > 0 && head && head.tagName === 'SUMMARY') {
            var rects = [];
            head.querySelectorAll('.ppin,.d-zoom-grp,.d-max,.d-min,.pmeta-actions,.pfmention').forEach(function (b) {
              if (b.matches('.pchev') || b.closest('.pchev')) return;
              var r = b.getBoundingClientRect();
              if (r.width && r.height && getComputedStyle(b).visibility !== 'hidden') rects.push(r);
            });
            if (rects.length) {
              // Union both action rows: the gaps are as easy to misclick as their edges.
              var left = Math.min.apply(null, rects.map(function (r) { return r.left; }));
              var right = Math.max.apply(null, rects.map(function (r) { return r.right; }));
              var top = Math.min.apply(null, rects.map(function (r) { return r.top; }));
              var bottom = Math.max.apply(null, rects.map(function (r) { return r.bottom; }));
              var rtl = getComputedStyle(head).direction === 'rtl';
              var recap = head.querySelector('.entry-recap'), lines = [];
              if (recap) {
                var box = recap.getBoundingClientRect();
                var range = doc.createRange(); range.selectNodeContents(recap);
                Array.prototype.forEach.call(range.getClientRects(), function (r) {
                  var cl = Math.max(r.left, box.left);
                  var cr = Math.min(r.right, box.right);
                  var ct = Math.max(r.top, box.top);
                  var cb = Math.min(r.bottom, box.bottom);
                  if (cr <= cl || cb <= ct) return;
                  if (e.clientY >= ct && e.clientY <= cb) lines.push({ left: cl, right: cr, top: ct, bottom: cb });
                });
              }
              // Cap at the title line under the pointer rather than the wrapped union.
              var onTitle = lines.some(function (r) { return e.clientX >= r.left && e.clientX <= r.right; });
              if (rtl) {
                right = Math.min(right + 20, lines.length ? Math.max(right, Math.min.apply(null, lines.map(function (r) { return r.left; }))) : right + 20);
                left -= 12;
              } else {
                left = Math.max(left - 20, lines.length ? Math.min(left, Math.max.apply(null, lines.map(function (r) { return r.right; }))) : left - 20);
                right += 12;
              }
              if (!onTitle && e.clientX >= left && e.clientX <= right && e.clientY >= top - 12 && e.clientY <= bottom + 12) {
                e.preventDefault(); return;
              }
            }
          }
        }
        e.preventDefault();
        // Maximized panels stay open until d-min restores them; header body clicks scroll to top.
        if (panel.hasAttribute('data-max')) {
          if (!fold && typeof panel.scrollTo === 'function') panel.scrollTo({ top: 0, behavior: 'instant' });
          return;
        }
        if (panel.classList.contains('msg')) return;
        var open = isPanelOpen(panel);
        // Dedicated .pchev always folds/unfolds; header body only opens closed panels.
        if (fold || !open) {
          var next = !open;
          if (onIntend) onIntend(panel, next);
          setPanelOpen(panel, next);
          syncExpanded(panel, next);
          return;
        }
        var sel2 = window.getSelection && window.getSelection();
        if (sel2 && !sel2.isCollapsed) return;
        var sc = panel.parentElement;
        while (sc && !/auto|scroll/.test(getComputedStyle(sc).overflowY)) sc = sc.parentElement;
        sc = sc || doc.scrollingElement || doc.documentElement;
        var main = sc === doc.scrollingElement || sc === doc.documentElement;
        var topic = panel.closest('section.topic'), tophead = topic && topic.querySelector(':scope > .tophead');
        var clear = tophead ? (parseFloat(getComputedStyle(tophead).getPropertyValue('--wb-rail-top')) || 0) + tophead.offsetHeight : 0;
        var origin = main ? 0 : sc.getBoundingClientRect().top + (parseFloat(getComputedStyle(sc).paddingTop) || 0);
        // Use the natural article top: the header itself may already be sticky.
        var top = sc.scrollTop + panel.parentElement.getBoundingClientRect().top - origin - clear;
        if (window.WsBoardScroll && window.WsBoardScroll.owns(sc)) window.WsBoardScroll.jump(top, { behavior: 'instant', knownTop: sc.scrollTop, max: sc.scrollHeight - sc.clientHeight });
        else sc.scrollTo({ top: top, behavior: 'instant' });
      }
      doc.addEventListener('click', panelHeader, true);
      doc.addEventListener('keydown', panelHeader, true);
      doc.addEventListener('toggle', function (e) {
        var p = e.target;
        if (p && p.matches && p.matches('.entry-panel')) syncExpanded(p, isPanelOpen(p));
      }, true);
    }
    if (!scope) { bindHeader(null); return null; }
    var KEY = 'ws.whiteboard.panels.v2', OLD_KEY = 'ws.whiteboard.panels', CAP = 200, records = new Map(), loaded = new Set(), storage = null;
    try {
      storage = win.localStorage;
      if (storage.getItem(OLD_KEY) !== null) storage.removeItem(OLD_KEY);
      var saved = JSON.parse(storage.getItem(KEY) || '[]');
      if (Array.isArray(saved)) saved.forEach(function (r) {
        if (r && typeof r.key === 'string' && /\/p[1-9][0-9]*$/.test(r.key) && typeof r.folded === 'boolean' && /^e[1-9][0-9]*$/.test(r.read || '') && /^e[1-9][0-9]*$/.test(r.seen || '')) {
          records.set(r.key, r); loaded.add(r.key);
        }
      });
    } catch (_) {}
    function put(r) {
      records.delete(r.key); records.set(r.key, r);
      // Open-panel read marks must not evict the existing 200-fold budget.
      var same = Array.from(records.values()).filter(function (v) { return v.folded === r.folded; });
      same.slice(0, Math.max(0, same.length - CAP)).forEach(function (v) { records.delete(v.key); });
      try { if (storage) storage.setItem(KEY, JSON.stringify(Array.from(records.values()))); } catch (_) {}
    }
    function info(panel) {
      if (!panel || !panel.classList.contains('entry-panel')) return null;
      var article = panel.closest('.wb-entry[data-panel]');
      if (!article || article.classList.contains('historical')) return null;
      var id = article.getAttribute('data-panel'), entry = article.getAttribute('data-entry');
      if (!/^p[1-9][0-9]*$/.test(id || '') || !/^e[1-9][0-9]*$/.test(entry || '')) return null;
      return { panel: panel, article: article, id: id, entry: entry, key: scope + '/' + id };
    }
    // An explicit reader fold (open false) or unfold (open true) is the
    // only writer that may create a record.
    function chose(i, open) {
      var r = records.get(i.key) || { key: i.key, folded: !open, read: i.entry, seen: i.entry };
      r.folded = !open; r.seen = i.entry;
      if (open) r.read = i.entry;
      put(r);
      return r;
    }
    function badge(i, r) {
      var pending = !!r && r.folded && r.read !== i.entry, b = i.panel.querySelector('.wb-panel-updated');
      if (b) b.hidden = !pending;
      i.article.classList.toggle('wb-panel-pending', pending);
    }
    function restorePanel(panel) {
      var i = info(panel);
      if (!i) return false;
      var intent = panel._wbPanelIntent;
      if (intent && intent.entry === i.entry && intent.open === isPanelOpen(panel)) toggle(panel);
      var r = records.get(i.key);
      // No reader choice: the server's open/closed default stands untouched.
      if (!r) { badge(i, null); return true; }
      var changed = r.seen !== i.entry;
      r.seen = i.entry;
      if (!r.folded && r.read !== i.entry) { r.read = i.entry; changed = true; }
      if (isPanelOpen(panel) !== !r.folded) setPanelOpen(panel, !r.folded);
      badge(i, r);
      if (changed) put(r);
      return true;
    }
    function toggle(panel) {
      var i = info(panel);
      if (!i) return false;
      var r = records.get(i.key), intent = panel._wbPanelIntent, open = isPanelOpen(panel);
      // Native toggle is also emitted for programmatic attribute changes
      // (server defaults, morphs, restores). Only a matching explicit intent
      // reaches storage; a navigation open (no user mark) only updates a
      // choice the reader already made, so it acknowledges a pending fold.
      if (!intent || intent.entry !== i.entry || intent.open !== open || (!intent.user && !r)) {
        if (intent && intent.open === open) delete panel._wbPanelIntent;
        badge(i, r); return false;
      }
      delete panel._wbPanelIntent;
      badge(i, chose(i, open));
      return true;
    }
    function opened(panel) {
      var i = info(panel);
      if (!i) return;
      panel._wbPanelIntent = { entry: i.entry, open: true };
      setPanelOpen(panel, true);
      toggle(panel);
    }
    function panels(root) { return Array.from(root.querySelectorAll('.entry-panel[data-key]')).filter(function (p) { return !!info(p); }); }
    // A capture carries the reader's existing choices only; it never turns
    // a panel's current (server or transient) state into a record.
    function capturePanels(root) {
      var out = [];
      panels(root).forEach(function (p) {
        var i = info(p), r = records.get(i.key);
        if (r) out.push({ key: r.key, folded: r.folded, read: r.read, seen: i.entry });
      });
      return out;
    }
    function restoreSnapshot(root, saved) {
      // Entry-key `folds` without `panels` were whole-DOM states, server
      // defaults included: they are not reader choices and are ignored.
      if (!Array.isArray(saved.panels)) return;
      saved.panels.forEach(function (r) {
        if (r && typeof r.key === 'string' && r.key.indexOf(scope + '/') === 0 && !loaded.has(r.key) && typeof r.folded === 'boolean' && /^e[1-9][0-9]*$/.test(r.read || '') && /^e[1-9][0-9]*$/.test(r.seen || '')) put(Object.assign({}, r));
      });
    }

    // An explicit reader fold or open (a fold control or closed-header click).
    // Every panel carries the mark, historical versions too: the host's toggle
    // listener persists only marked toggles. A latest fold is written at once,
    // before any morph can replace the element.
    function intend(panel, open) {
      var i = info(panel), a = panel.closest && panel.closest('.wb-entry[data-entry]');
      panel._wbPanelIntent = { entry: i ? i.entry : a && a.getAttribute('data-entry'), open: open, user: true };
      if (i && !open) chose(i, false);
    }
    bindHeader(intend);
    // The dashboard already owns the toggle listener and calls this kit.
    // Standalone pages have no host listener, so bind the same policy here.
    // The dashboard's listener covers paired div cards as well as <details>.
    if (!html.getAttribute('data-rid')) doc.addEventListener('toggle', function (e) { toggle(e.target); }, true);
    return { restore: restorePanel, toggle: toggle, opened: opened, intend: intend, capture: capturePanels, snapshot: restoreSnapshot };
  }
  var kit = viewKit(window);
  var panelState = panelStateKit(window);
  window.wbHistory = { init: init, reset: resetHistory, capture: capture, prepare: prepare, restore: restore, loadTarget: loadTarget, seekPalette: seekPalette, hold: holdRow, release: releaseRow, releasePending: releasePending, target: targetOutcome, navigate: navigate, resolveTarget: resolveTarget, loading: loading, hydrateAll: hydrateAll, hydrateDetached: hydrateDetached, refreshImages: refreshImages,
    evictOffscreen: evictOffscreen, forgetTopic: forgetTopic,
    restorePanel: function (p) { return !!panelState && panelState.restore(p); },
    panelToggle: function (p) { return !!panelState && panelState.toggle(p); },
    watch: kit.watch, unwatch: kit.unwatch, sweep: sweepHistory, seen: kit.seen, keep: kit.keep, pin: kit.pin, pinning: kit.pinning, place: kit.place, keeping: kit.keeping, jump: kit.jump, bands: kit.bands, snapshot: kit.snapshot, rendered: kit.rendered, own: kit.own };
  // Keep the exact local timestamp visible on hover after live updates.
  document.addEventListener('mouseover', function (e) {
    var t = e.target && e.target.closest && e.target.closest('time.entry-at[data-at]');
    if (t && t.getAttribute('data-stamp')) t.title = t.getAttribute('data-stamp');
  });
  // re:#pN scrolls to and flashes the card it answers without unfolding it;
  // the pending chip names a panel that has not been posted and stays inert.
  // A pin may live in another topic (loaded, deferred, gap, lazy, or docked),
  // so delegate to the dashboard's board-wide jumper when present, else search
  // the whole whiteboard document as form.js/pill.js/panel-diff.js do.
  function chipJump(chip) {
    var id = chip.getAttribute('data-jump');
    if (window.wbBoardJump) { window.wbBoardJump(id, { quiet: true }); return; }
    var gate = window.wbPill && window.wbPill.beforeNavigate;
    if (gate && !gate(function () { chipJump(chip); })) return;
    // A dashboard card fold hides the whole topic; reveal it before geometry.
    loadTarget(document, id, window.WsCards && window.WsCards.unfoldTopic, false, { quiet: true });
  }
  document.addEventListener('click', function (e) {
    var chip = e.target.closest && e.target.closest('.wb-rechip');
    if (!chip) return;
    e.preventDefault();
    if (!chip.classList.contains('pending') && valid(chip.getAttribute('data-jump'))) chipJump(chip);
  }, true);
  document.addEventListener('click', function (e) {
    var mentionButton = e.target.closest && e.target.closest('button.pfmention');
    if (mentionButton) {
      e.preventDefault(); e.stopPropagation();
      if (window.wbOpenBoardNote) window.wbOpenBoardNote(mentionButton);
    }
  }, true);
  var bind = window.wbBindBoard;
  if (bind) {
    window.wbBindBoard = function (root) { bind(root); init(root); };
    window.wbBindBoard.wbHistoryBound = true;
  }
  init(document);
  refreshImages(document);
  // A fold that focus held back runs once focus leaves (collapse returns at
  // once for cards still in view or with nothing loaded).
  document.addEventListener('focusout', function () {
    window.setTimeout(function () { histories(document).forEach(collapse); }, 0);
  });
})();
