  // Bounded lazy-gap reveal (stream-navigation.js calls rangeLoad first).
  /* An owner's explicit load on a lazy gap reads one raw page of the topic
     through the host's window.wbHistoryRange(query) instead of hydrating the
     whole topic: ▲ asks before=<data-before> and inserts at the gap's newer
     edge, ▼ asks after=<data-after> and inserts at its older edge. The gap
     keeps its renderable data-count (minus inserted entries), never the
     server's raw remaining. Pages fold system runs per page, so a run cut at
     a page seam arrives as its own fold; folds this gap admitted merge back
     at the seam, leaving the eager gap rows. SSR rows and other gaps' rows
     never merge: the server never folds across a gap edge. A response
     applies only to the same gap node, attributes, session, board
     incarnation and image stamp it was asked for; anything else drops it,
     and the next click asks again. Range rows are not auto-folded
     (loadedRows): a lazy gap has no payload to fold them back into. */
  var rangeOwner = new WeakMap(), rangeBusy = new WeakSet(), ranging = new Map();
  function rangeCursor(gap, name) {
    var v = gap.getAttribute(name);
    return /^(?:0|[1-9][0-9]*)$/.test(v || '') ? +v : -1;
  }
  function rangeIdentity(gap) {
    var root = document.documentElement;
    return [historyEpoch, root.getAttribute('data-rid'), root.getAttribute('data-board-incarnation'), imageStamp,
      gap.getAttribute('data-after'), gap.getAttribute('data-before'), gap.getAttribute('data-count')].join('\n');
  }
  function rangeLoad(h, gap, direction) {
    var topic = h.closest('.topic'), name = topic && topic.getAttribute('data-topic');
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before');
    if (typeof window.wbHistoryRange !== 'function' || !name || after < 0 || before <= after) return false;
    if (rangeBusy.has(gap)) return true;
    var up = direction === 'up', state = rangeIdentity(gap), epoch = historyEpoch;
    var query = 'name=' + encodeURIComponent(name) + (up ? '&before=' + before : '&after=' + after) + '&limit=50';
    var key = epoch + '\n' + query;
    if (!ranging.has(key)) {
      var call;
      try { call = Promise.resolve(window.wbHistoryRange(query)); } catch (e) { call = Promise.reject(e); }
      ranging.set(key, call.then(function (res) { ranging.delete(key); return res; }, function () { ranging.delete(key); return null; }));
    }
    rangeBusy.add(gap);
    gap.setAttribute('data-loading', '1');
    function done() { rangeBusy.delete(gap); gap.removeAttribute('data-loading'); }
    ranging.get(key).then(function (res) {
      if (epoch !== historyEpoch || !res) return null;
      return resume(h, function () { rangeApply(h, gap, up, name, state, res); });
    }).then(done, done);
    return true;
  }
  function rangeSystem(row) {
    var kids = row && row.matches && row.matches('.timeline-row') ? Array.from(row.children) : [], i = 0;
    while (i < kids.length && kids[i].matches('.owner-input')) i++;
    return i === kids.length - 1 && kids[i].matches('details.system-run') ? kids[i] : null;
  }
  // Merge two adjacent system rows a (older) and b (newer) this gap admitted,
  // as the server's appendTimelineRow does: b must carry no owner input. The
  // node already on the page survives (its fold keeps its open state).
  function rangeMerge(gap, a, b, keepNewer) {
    if (!a || !b || rangeOwner.get(a) !== gap || rangeOwner.get(b) !== gap) return;
    var fa = rangeSystem(a), fb = rangeSystem(b);
    if (!fa || !fb || b.firstElementChild !== fb) return;
    var keep = keepNewer ? b : a, fold = keepNewer ? fb : fa, open = fa.open || fb.open;
    var count = (+a.getAttribute('data-count') || 1) + (+b.getAttribute('data-count') || 1);
    var from = a.getAttribute('data-from') || '', to = b.getAttribute('data-to') || '';
    var moved = Array.from((keepNewer ? fa : fb).children).filter(function (n) { return n.tagName !== 'SUMMARY'; });
    if (keepNewer) {
      var first = fb.querySelector(':scope > summary').nextSibling;
      moved.forEach(function (n) { fb.insertBefore(n, first); });
      Array.from(a.children).filter(function (n) { return n.matches('.owner-input'); }).forEach(function (n) { b.insertBefore(n, fb); });
      ['data-row', 'data-from'].forEach(function (k) { b.setAttribute(k, a.getAttribute(k) || ''); });
      ['data-key', 'data-history-anchor'].forEach(function (k) { fb.setAttribute(k, fa.getAttribute(k) || ''); });
    } else {
      moved.forEach(function (n) { fa.appendChild(n); });
      a.setAttribute('data-to', to);
    }
    keep.setAttribute('data-count', count);
    if (fold.open !== open) fold.open = open;
    var label = fold.querySelector(':scope > summary .lbl'), range = from === to ? from : from + '–' + to;
    var n = fold.querySelectorAll(':scope > .wb-entry').length;
    if (label) label.textContent = window.wsT ? window.wsT('js.wb.stream.system', n, range) : n + ' · ' + range;
    (keepNewer ? a : b).remove();
  }
  function rangeApply(h, gap, up, name, state, res) {
    var root = document.documentElement, live = root.getAttribute('data-board-incarnation');
    if (!gap.isConnected || gap.closest('.wb-history') !== h || !lazy(gap) || rangeIdentity(gap) !== state) return;
    if (res.topic !== name || live !== null && res.incarnation !== live) return;
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before');
    var present = new Set();
    h.querySelectorAll('.timeline-row[data-row], .wb-entry[data-entry]').forEach(function (n) {
      present.add(n.getAttribute(n.matches('.timeline-row') ? 'data-row' : 'data-entry'));
    });
    var tpl = document.createElement('template');
    tpl.innerHTML = typeof res.rows_html === 'string' ? res.rows_html : '';
    var rows = Array.from(tpl.content.children).filter(function (row) {
      var key = row.getAttribute('data-row') || '', m = /^e([1-9][0-9]*)$/.exec(key);
      if (!row.matches('.timeline-row') || !(m ? +m[1] > after && +m[1] < before : after === 0 && key)) return false;
      return !present.has(key) && !Array.from(row.querySelectorAll('.wb-entry[data-entry]')).some(function (e) { return present.has(e.getAttribute('data-entry')); });
    });
    var added = rows.reduce(function (sum, row) { return sum + (+row.getAttribute('data-count') || 1); }, 0);
    // Hold the first row the reader saw (the gap when no row shows) in place.
    var inspect = kit.keep(h, { capture: false }), parent = gap.parentElement;
    var anchor = Array.from(parent.children).find(function (n) { return n.matches('.timeline-row') && inspect.visible(n); }) ||
      (inspect.visible(gap) ? gap : null);
    var pin = anchor ? kit.pin(anchor) : null, kept = kit.keep(h), top = anchor && anchor.getBoundingClientRect().top;
    var seam = up ? gap.nextElementSibling : gap.previousElementSibling;
    rows.forEach(function (row) {
      rangeOwner.set(row, gap);
      parent.insertBefore(row, up ? seam : gap);
    });
    if (rows.length) rangeMerge(gap, up ? rows[rows.length - 1] : seam, up ? seam : rows[0], up);
    var first = res.first_seq, last = res.last_seq, count = (+gap.getAttribute('data-count') || 0) - added;
    if (typeof first !== 'number' || typeof last !== 'number' || !(res.remaining > 0) || (up ? first <= after : last >= before) || count <= 0) {
      var older = gap.previousElementSibling, newer = gap.nextElementSibling;
      gap.remove();
      rangeMerge(gap, older, newer, false);
    } else {
      gap.setAttribute(up ? 'data-before' : 'data-after', up ? first : last);
      gap.setAttribute('data-count', count);
      if (rows.length) gap.setAttribute(up ? 'data-to' : 'data-from', '');
      var from = gap.getAttribute('data-from') || '', to = gap.getAttribute('data-to') || '';
      gap.querySelector('.gap-label').textContent = window.wsT ? window.wsT('js.wb.timeline.gap', count) : '⋯ ' + count;
      gap.querySelector('.gap-range').textContent = !from || !to ? '' : from === to ? from : from + '–' + to;
      syncGapAttrs(gap);
    }
    if (rows.length) admitted(h);
    kept.apply();
    if (pin) pin.apply();
    if (anchor) rangeHold(anchor, top);
  }
  // Whatever keep/pin left: the board's center anchor holds its reading
  // entry (none at the top) and a board-only page scrolls the document, not
  // the #bcol keep and pin address. Scroll the element that does scroll by
  // the anchor's residual move, through the board's own writer when it owns it.
  function rangeHold(anchor, top) {
    var d = anchor.isConnected ? anchor.getBoundingClientRect().top - top : 0, doc = document.scrollingElement || document.documentElement, s;
    if (!(Math.abs(d) >= 0.5)) return;
    for (s = anchor.parentElement; s && s !== doc; s = s.parentElement)
      if (s.scrollHeight > s.clientHeight && /auto|scroll|overlay/.test(getComputedStyle(s).overflowY)) break;
    s = s || doc;
    var b = window.WsBoardScroll;
    if (b && b.owns && b.owns(s) && b.set) b.set(s.scrollTop + d, 'geometry', { force: true });
    else s.scrollTop += d;
  }
