  // Tracker search adapter for the unified Command Search + Mini-Assistant
  // modal's `!` prefix. The legacy 5-cell search palette is retired;
  // standalone tracker Items search inside store drawers remains independent.
  function trackerSearchAll(query, signal) {
    var q = String(query || '').trim();
    var qLow = q.toLowerCase();
    var seen = Object.create(null);
    var out = [];

    order.forEach(function (n) {
      var V = vss[n];
      if (!V || !V.itemOrder) return;
      var storeLabel = (V.store && V.store.label) || n;
      V.itemOrder.forEach(function (id) {
        var it = V.items[id];
        if (!it || it.hidden) return;
        var title = it.title || '';
        var alias = it.alias || '';
        var match = !qLow
          ? it.status === 'doing' || it.status === 'open'
          : title.toLowerCase().indexOf(qLow) >= 0 || alias.toLowerCase().indexOf(qLow) >= 0;
        if (match) {
          var key = n + '/' + id;
          seen[key] = true;
          out.push({
            store: n,
            storeLabel: storeLabel,
            item: id,
            alias: alias,
            title: title,
            status: it.kind === 'topic' ? 'topic' : it.status
          });
        }
      });
    });

    if (!q || !AD || typeof AD.search !== 'function' || !order.length) {
      return Promise.resolve(out);
    }

    var tasks = order.map(function (storeId) {
      return new Promise(function (resolve) {
        var V = vss[storeId];
        var storeLabel = (V && V.store && V.store.label) || storeId;
        AD.search(storeId, q, function (res) {
          var hits = [];
          if (res && res.ok && Array.isArray(res.hits)) {
            res.hits.slice(0, 8).forEach(function (h) {
              if (!h || h.hidden) return;
              var loaded = V && V.items && V.items[h.id];
              if (loaded && loaded.hidden) return;
              var key = storeId + '/' + h.id + ':' + (h.comment || '');
              if (seen[key]) return;
              seen[key] = true;
              hits.push({
                store: storeId,
                storeLabel: storeLabel,
                item: h.id,
                alias: h.alias || '',
                title: h.title || h.id,
                status: h.status || '',
                excerpt: h.text || '',
                comment: h.comment || ''
              });
            });
          }
          resolve(hits);
        }, { excerpts: true, signal: signal });
      });
    });

    return Promise.all(tasks).then(function (batches) {
      batches.forEach(function (b) { out = out.concat(b); });
      return out;
    });
  }

  // Compatibility alias for callers that inspect the shortcut matcher.
  function qShortcut(e) {
    return !!window.WsCommandShortcut?.matchShortcut(e, document);
  }

  // The immediate custom tooltip: one fixed element shown at once for whatever [data-tip]
  // the pointer or keyboard focus is on (the browser's title waits ~1s).
  var tipFor = null;
  function showTip(el) {
    var t = $('tktip');
    tipFor = el;
    trackerActivity();
    function current() { return tipFor === el && el.isConnected && !document.hidden; }
    function draw(parentTitle) {
      if (!current()) return;
      var parent = el.closest('dialog[open]') || document.body;
      if (t.parentNode !== parent) parent.appendChild(t);
      t.textContent = el.getAttribute('data-tip') + (parentTitle == null ? '' : '\n' + wsT("js.tk.link.parent", parentTitle));
      t.style.visibility = 'hidden'; t.hidden = false;
      window.wsReadPhase(function () {
        if (!current()) return;
        var r = el.getBoundingClientRect(), w = t.offsetWidth, h = t.offsetHeight;
        var x = Math.max(6, Math.min(r.left + r.width / 2 - w / 2, window.innerWidth - w - 6)), y = r.bottom + 6;
        if (y + h > window.innerHeight - 6) y = r.top - h - 6;
        window.wsWritePhase(function () {
          if (!current()) return;
          t.style.left = Math.round(x) + 'px'; t.style.top = Math.round(y) + 'px'; t.style.visibility = '';
        }, { owner: 'tracker', key: 'tip' });
      }, { owner: 'tracker', key: 'tip' });
    }
    if (!el.matches('.kcard, .citem')) { draw(); return; }
    window.wsReadPhase(function () {
      if (!current()) return;
      var title = parentTipTitle(el);
      window.wsWritePhase(function () { draw(title); }, { owner: 'tracker', key: 'tip-parent' });
    }, { owner: 'tracker', key: 'tip-parent' });
  }
  function hideTip() {
    var t = $('tktip');
    tipFor = null; t.hidden = true;
    trackerActivity();
    if (t.parentNode !== document.body) document.body.appendChild(t);
  }
  // Kanban and calendar cards stay independent tasks. Hovering or focusing one marks its direct
  // parent's and direct children's cards in the same view (lk-par, lk-kid); the card's tooltip
  // names the parent when its card is not on screen (another month, or scrolled out of view).
  var LK = null; // the card whose links are marked
  function linkCards(box, id) { return id ? box.querySelectorAll('.kcard[data-item="' + CSS.escape(id) + '"], .citem[data-item="' + CSS.escape(id) + '"]') : []; }
  function linkHi(card) {
    if (card === LK) return;
    if (LK && LK.isConnected) Array.prototype.forEach.call(LK.closest('.kanban, .cal').querySelectorAll('.lk-on, .lk-par, .lk-kid'), function (n) { n.classList.remove('lk-on', 'lk-par', 'lk-kid'); });
    LK = card || null;
    var box = card && card.closest('.kanban, .cal'), it = box && VS && VS.items[card.getAttribute('data-item')];
    if (!it) return;
    card.classList.add('lk-on');
    Array.prototype.forEach.call(linkCards(box, it.parent), function (n) { n.classList.add('lk-par'); });
    it.children.forEach(function (k) { Array.prototype.forEach.call(linkCards(box, k), function (n) { if (n !== card) n.classList.add('lk-kid'); }); });
  }
  function onScreen(n) {
    var r = n.getBoundingClientRect(), v = { left: 0, top: 0, right: window.innerWidth, bottom: window.innerHeight };
    for (var p = n.parentElement; p && !p.classList.contains('card'); p = p.parentElement) {
      if (window.getComputedStyle(p).overflow === 'visible') continue;
      var q = p.getBoundingClientRect();
      v = { left: Math.max(v.left, q.left), top: Math.max(v.top, q.top), right: Math.min(v.right, q.right), bottom: Math.min(v.bottom, q.bottom) };
    }
    return r.right > v.left && r.left < v.right && r.bottom > v.top && r.top < v.bottom;
  }
  function parentTipTitle(card) {
    var box = card.closest('.kanban, .cal'), it = box && VS && VS.items[card.getAttribute('data-item')], par = it && VS.items[it.parent];
    if (!par || Array.prototype.some.call(linkCards(box, par.id), onScreen)) return null;
    return par.title;
  }
  // A row's detail overlay (the quick preview; the item window holds the full view) is
  // fixed-positioned so a short, content-height card does not clip it: below the row, or
  // above when below would leave the open drawer and above has more room.
  function placeMore(row) {
    window.wsReadPhase(function () {
      if (!row.isConnected || document.hidden || (ui.docking && !viewingTabs())) return;
      placeShownMore();
    }, { owner: 'tracker', key: 'preview' });
  }
  function placeMoreOnScroll(row) {
    var m = row.querySelector(':scope > .ir-more');
    if (!m) return;
    var r = row.getBoundingClientRect(), c = $(ui.page ? 'tkpage' : ui.host === 'global' ? 'tkbody' : 'tkclip').getBoundingClientRect();
    var ind = Number(row.style.getPropertyValue('--ind')) || 0, left = r.left + 28 + ind * 16;
    // Scroll translates the row without changing the preview's established width.
    var h = m.offsetHeight, lo = Math.min(c.bottom, window.innerHeight) - 4, hi = Math.max(c.top, 0) + 4;
    var down = r.bottom - 3 + h <= lo || lo - r.bottom >= r.top - hi;
    return { el: m, left: Math.round(left) + 'px', width: Math.round(Math.max(220, r.right - 6 - left)) + 'px',
      top: Math.round(down ? r.bottom - 3 : r.top + 3 - h) + 'px' };
  }
  function placeShownMore() {
    var placements = Array.prototype.map.call(document.querySelectorAll('.tk .irow:hover, .tk .irow:focus-within, .tk .irow.sel'), placeMoreOnScroll);
    window.wsWritePhase(function () {
      if (document.hidden || (ui.docking && !viewingTabs())) return;
      placements.forEach(function (p) {
        if (!p) return;
        p.el.style.left = p.left; p.el.style.width = p.width; p.el.style.top = p.top;
      });
    }, { owner: 'tracker', key: 'shown-more' });
  }
  var lastPointer = 'mouse', lastInput = 'pointer'; // the focused row is restored after a re-render only for keyboard use

  var QUICK = { confirm: 1, unassign: 1, accept: 1, ihide: 1, iunhide: 1, chide: 1, cunhide: 1, comment: 1, claim: 1, unopen: 1, approve: 1, unrequest: 1, uncc: 1, 'uncc-org': 1 };
  // the item menu's steps an action button opens (in the menu, or a menu anchored to the button)
  var STEPS = { note: 1, handoff: 1, assign: 1, pri: 1, due: 1, labels: 1, move: 1, opening: 1, request: 1, wrap: 1, cc: 1 };

  // ------------------------------------------------------------- display state

  // Per-card view modes, the recently-closed fold, and the tree folds persist under
  // opts.storagePrefix; everything else lasts the page. Storage may throw (a locked-down
  // browser): then the values last the page.
  function dsLoad(k) {
    try { var m = JSON.parse(localStorage.getItem(PFX + k)); return m && typeof m === 'object' && !Array.isArray(m) ? m : {}; } catch (e) { return {}; }
  }
  function dsSave(k, m) { try { localStorage.setItem(PFX + k, JSON.stringify(m)); } catch (e) { /* storage off: the value lasts this page */ } }
