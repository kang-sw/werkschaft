// Recap jumps and latest-agent arrival effects.

/* Recap jump: a topic recap's clock chip (.rat, a keyboard button) names the
   log row the recap summarizes (the recap's data-entry, its latest agent
   line). Activating the chip, or a plain click on the recap text, reveals
   that row through the shared history loader (opening its disclosures,
   clearing the sticky head), whose flash is the one highlight. A text click
   waits out a double-click so selecting a word never jumps; a drag, a
   selection, or a modified click is left alone, and controls inside the
   recap keep their own behavior. Document-level, so board swaps need no
   rebinding. */
(function () {
  if (window.wbRecapJump) return;
  // DOUBLE stands in for the platform double-click interval, which a page
  // cannot read; FLASH outlasts page.css .flash (1.6s).
  var CHIP = '.trecap[data-entry] > .rat[role="button"]', DOUBLE = 500, FLASH = 2000, press = null, pending = 0;
  function recapOf(n) {
    var recap = n && n.closest ? n.closest('.trecap[data-entry]') : null;
    return recap && recap.querySelector(':scope > .rat[role="button"]') ? recap : null;
  }
  function cancel() { window.clearTimeout(pending); pending = 0; }
  function selecting(recap) {
    var sel = window.getSelection && window.getSelection();
    return !!(sel && !sel.isCollapsed && sel.rangeCount && sel.getRangeAt(0).intersectsNode(recap));
  }
  function jump(recap) {
    cancel();
    var topic = recap.closest('.topic'), entry = recap.getAttribute('data-entry'), history = window.wbHistory;
    if (!topic || !history || !history.loadTarget) return null;
    var gate = window.wbPill && window.wbPill.beforeNavigate;
    if (gate && !gate(function () { jump(recap); }, { cancel: cancel })) return null;
    if (topic.isConnected === false) topic = topic.id ? document.getElementById(topic.id) : null;
    if (!topic) return null;
    // A dashboard card fold hides the whole topic; reveal it before geometry.
    var unfold = window.WsCards && window.WsCards.unfoldTopic;
    var row = history.loadTarget(topic, entry, unfold, false, gate ? { keep: true } : undefined);
    if (row) {
      // The arrival blink's more specific animation would mask the flash and
      // replay it when the blink ends, so neither may outlive this one.
      row.classList.remove('wb-log-blink');
      window.clearTimeout(row._wbRecapFlash);
      row._wbRecapFlash = window.setTimeout(function () { row.classList.remove('flash'); }, FLASH);
    }
    return row;
  }
  // Every press cancels a pending text jump: it may be a double-click's
  // second press, and its own click decides again.
  document.addEventListener('pointerdown', function (e) {
    cancel();
    press = recapOf(e.target) ? { x: e.clientX, y: e.clientY } : null;
  }, true);
  document.addEventListener('click', function (e) {
    var recap = recapOf(e.target), at = press;
    press = null;
    if (!recap || e.defaultPrevented || e.button || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    if (e.detail > 1) { cancel(); return; }
    var inner = e.target.closest('a[href], button, input, textarea, select, summary, label, [contenteditable]');
    if (inner && recap.contains(inner)) return;
    if (at && Math.abs(e.clientX - at.x) + Math.abs(e.clientY - at.y) > 4) return;
    if (selecting(recap)) return;
    var chip = e.target.closest('.rat[role="button"]');
    if (chip && recap.contains(chip)) { jump(recap); return; }
    pending = window.setTimeout(function () {
      pending = 0;
      if (recap.isConnected && !selecting(recap)) jump(recap);
    }, DOUBLE);
  });
  document.addEventListener('keydown', function (e) {
    if (e.defaultPrevented || (e.key !== 'Enter' && e.key !== ' ' && e.key !== 'Spacebar')) return;
    if (e.isComposing || e.repeat || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    if (!e.target || !e.target.matches || !e.target.matches(CHIP)) return;
    e.preventDefault();
    jump(e.target.parentElement);
  });
  window.wbRecapJump = { jump: jump };
})();

/* Latest agent arrival: state belongs to the page, not to replaceable board
   nodes. Initial content (including inert history) is never an arrival. */
(function () {
  if (!window.wbLatestLog) {
    var started = Date.now(), topics = new Set(), seen = new Set(), watched = new Map();
    // Seeing the header recap must not consume the lower log's first sight.
    var selector = '.wb-entry.agent.current';
    function key(node) {
      var topic = node.closest('.topic');
      return topic && topic.getAttribute('data-topic') + '\n' + node.getAttribute('data-entry');
    }
    function baseline(root) {
      root.querySelectorAll('[data-kind="agent"][data-entry]').forEach(function (node) {
        var k = key(node);
        if (k) seen.add(k);
      });
      root.querySelectorAll('template').forEach(function (t) { if (t.content) baseline(t.content); });
    }
    baseline(document);
    function reduced() { return window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches; }
    var observer = window.IntersectionObserver && new window.IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        var node = entry.target, k = watched.get(node);
        if (!entry.isIntersecting || !entry.intersectionRatio || !k || !node.isConnected) return;
        // The observer accounts for viewport and history-clip intersection;
        // closed disclosures must not consume a pending arrival either.
        for (var p = node.parentElement; p; p = p.parentElement) {
          if (p.tagName === 'DETAILS' && !p.open) return;
        }
        if (!seen.has(k)) {
          seen.add(k);
          if (!reduced()) {
            node.classList.add('wb-log-blink');
            window.setTimeout(function () { node.classList.remove('wb-log-blink'); }, 3000);
          }
        }
        observer.unobserve(node);
        watched.delete(node);
      });
    });
    function init() {
      var candidates = new Map();
      document.querySelectorAll(selector).forEach(function (node) {
        var k = key(node);
        if (!k) return;
        candidates.set(node, k);
        var name = node.closest('.topic').getAttribute('data-topic');
        if (!topics.has(name)) {
          // A closed topic fetched later is old content, not a new log. New
          // topics still qualify when their log was written since page load.
          var time = node.querySelector('time[datetime]');
          if (!time || !(Date.parse(time.getAttribute('datetime')) > started)) seen.add(k);
        }
      });
      candidates.forEach(function (k, node) {
        topics.add(node.closest('.topic').getAttribute('data-topic'));
      });
      watched.forEach(function (k, node) {
        if (!candidates.has(node) || candidates.get(node) !== k || seen.has(k)) {
          observer.unobserve(node);
          watched.delete(node);
          node.classList.remove('wb-log-blink');
        }
      });
      candidates.forEach(function (k, node) {
        if (!observer || seen.has(k) || watched.has(node)) return;
        watched.set(node, k);
        observer.observe(node);
      });
    }
    window.wbLatestLog = { init: init };
    // Board swaps normally bind explicitly; child-list changes also cover
    // history admission and deferred closed-topic insertion. Do not observe
    // classes: our own animation must not trigger another binding pass.
    if (window.MutationObserver) new window.MutationObserver(function (changes) {
      // Ignore unrelated host activity, such as streaming terminal output.
      if (changes.some(function (change) {
        if (change.target.closest && change.target.closest('.topic')) return true;
        return Array.from(change.addedNodes).concat(Array.from(change.removedNodes)).some(function (node) {
          return node.nodeType === 1 && (node.matches('.topic') || node.querySelector('.topic'));
        });
      })) init();
    }).observe(document.body, { childList: true, subtree: true });
  }
  var bind = window.wbBindBoard;
  if (bind && !bind.wbLatestLogBound) {
    window.wbBindBoard = function (root) { bind(root); window.wbLatestLog.init(); };
    window.wbBindBoard.wbLatestLogBound = true;
  }
  window.wbLatestLog.init();
})();

/* Fold Bar B controls. A log fold hides its system events until its inline
   toggle shows them; the topic's expand-all opens or closes every rendered
   log fold. Document-level delegation, so board swaps need no rebinding;
   state lives in classes and attributes, so no layout is read. */
(function () {
  if (window.wbFold) return;
  function t(key, n) { return window.wsT ? window.wsT(key, n) : null; }
  function sys(fold, on) {
    fold.classList.toggle('wb-show-sys', on);
    var b = fold.querySelector(':scope > .wb-ftools > .wb-fsys');
    if (!b) return;
    b.setAttribute('aria-expanded', on ? 'true' : 'false');
    var count = fold.getAttribute('data-stub') === '1' ? +fold.getAttribute('data-count') - +fold.getAttribute('data-log-count') :
      Array.from(fold.querySelectorAll(':scope > .wb-entry.system')).filter(function (n) {
        return !/^ask:/.test(n.getAttribute('data-entry'));
      }).length;
    var label = on ? t("js.wb.fold.system.hide") : t("js.wb.fold.system", count);
    if (label) b.textContent = label;
  }
  function folds(h) { return Array.from(h.querySelectorAll('.history-live details.wb-lfold')); }
  function sync(h) {
    var b = h && h.querySelector(':scope > .mhead > .wb-fall');
    if (!b) return;
    var list = folds(h), open = list.length > 0 && list.every(function (d) { return d.open; });
    b.setAttribute('aria-expanded', open ? 'true' : 'false');
    var label = t(open ? "js.wb.fold.all.close" : "js.wb.fold.all.open");
    if (label && b.textContent !== label) b.textContent = label;
  }
  window.wbFold = { sys: sys, sync: sync };
  document.addEventListener('click', function (e) {
    var b = e.target.closest && e.target.closest('.wb-fsys, .wb-fall');
    if (!b) return;
    if (b.matches('.wb-fsys')) { var fold = b.closest('.wb-lfold'); if (fold) sys(fold, !fold.classList.contains('wb-show-sys')); return; }
    var h = b.closest('.wb-history');
    if (!h) return;
    var list = folds(h), open = list.some(function (d) { return !d.open; });
    list.forEach(function (d) { if (d.open !== open) d.open = open; });
    sync(h);
  });
  // details toggle events do not bubble; listen in the capture phase.
  document.addEventListener('toggle', function (e) {
    var d = e.target;
    if (!d.matches || !d.matches('details.wb-lfold')) return;
    var s = d.querySelector(':scope > summary');
    if (s) s.setAttribute('aria-expanded', d.open ? 'true' : 'false');
    sync(d.closest('.wb-history'));
  }, true);
})();
