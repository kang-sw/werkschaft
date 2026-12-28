  /* rangeRows places, entry by entry, the answer's rows strictly between a
     gap's cursors that history h does not hold: a row whose entries are all
     missing as it is; a system fold that overlaps held entries (a page cut
     the run) as a copy cut at entry boundaries to its missing entries, with
     the server's count, clock range, key and label for that part. A cut
     keeps its older part only as the last row placed and its newer part
     only as the first, the edges a gap's seam merges with. Anything else (a
     row of several entries that is not a fold, a gap in the middle of a
     run) is refused whole: the gap stays as it was. Every entry is placed at
     most once. The result carries rows or a reason for one caller warning. */
  function rangeRows(h, list, after, before) {
    var present = new Set(), out = [], cuts = new Map(), refused = '';
    evictedEntries(h).forEach(function (key) { present.add(key); });
    if (after === 0 && before === 0) before = Infinity;
    h.querySelectorAll('.timeline-row[data-row], .wb-entry[data-entry]').forEach(function (n) {
      present.add(n.getAttribute(n.matches('.timeline-row') ? 'data-row' : 'data-entry'));
    });
    h.querySelectorAll('details.system-run[data-stub="1"]').forEach(function (fold) {
      stubIDs(fold).forEach(function (id) { present.add(id); });
    });
    function inside(id) {
      var m = /^e([1-9][0-9]*)$/.exec(id || '');
      return !!m && +m[1] > after && +m[1] < before && !present.has(id);
    }
    list.forEach(function (row) {
      if (refused || !row.matches('.timeline-row')) return;
      var held = heldCopy(row, h);
      if (held) { arriveRow(row, held); return; }
      var key = row.getAttribute('data-row') || '';
      var fold = rangeSystem(row), ids = fold ? rowEntryIDs(row) : Array.from(row.querySelectorAll('.wb-entry[data-entry]')).map(function (e) { return e.getAttribute('data-entry'); });
      // An ask ahead of every entry in a fold has no owner to travel with.
      // Only a fold that would fill this gap refuses it.
      var orphan = !!fold && rangeEntries(fold).slice(0, 1).some(function (e) { return /^ask:/.test(e.getAttribute('data-entry')); });
      if (!ids.length) {
        if (/^e[1-9]/.test(key) ? inside(key) : after === 0 && key && !present.has(key)) {
          if (orphan) { refused = 'orphan ask'; return; }
          present.add(key); out.push(row);
        }
        return;
      }
      // CreatedRows emits one numeric entry plus ask siblings for the same
      // turn. Their range belongs to that primary entry; distinct numeric
      // entries still go through the fold overlap guard below.
      var primary = ids.filter(function (id) { return /^e[1-9][0-9]*$/.test(id); });
      var asks = primary.length === 1 && inside(primary[0]) &&
        ids.every(function (id) { return id === primary[0] || /^ask:[1-9][0-9]*$/.test(id); });
      if (asks) {
        row.querySelectorAll('.wb-entry[data-entry]').forEach(function (entry) {
          if (present.has(entry.getAttribute('data-entry'))) entry.remove();
        });
      }
      var keep = ids.filter(function (id) { return inside(id) || asks && /^ask:[1-9][0-9]*$/.test(id) && !present.has(id); });
      if (asks) ids = keep.slice();
      if (!keep.length) return;
      if (orphan) { refused = 'orphan ask'; return; }
      // A fold's ids name entries only, so held asks leave by node.
      if (fold) rangeEntries(fold).forEach(function (e) {
        var id = e.getAttribute('data-entry');
        if (/^ask:/.test(id) && present.has(id)) e.remove();
      });
      if (keep.length < ids.length) {
        var lo = ids.indexOf(keep[0]);
        if (!keep.every(function (id, i) { return ids[lo + i] === id; })) { refused = 'misplaced cut'; return; }
        row = rangeCut(row, ids, lo, lo + keep.length);
        if (!row) { refused = 'non-fold multi-entry overlap'; return; }
        cuts.set(row, (lo > 0 ? 1 : 0) | (lo + keep.length < ids.length ? 2 : 0));
      }
      keep.forEach(function (id) { present.add(id); });
      out.push(row);
    });
    if (!refused && !out.every(function (row, i) {
      var cut = cuts.get(row) || 0;
      return !(cut & 1 && i > 0) && !(cut & 2 && i < out.length - 1);
    })) refused = 'misplaced cut';
    return { rows: refused ? null : out, reason: refused };
  }
  // rangeCut copies fold row to its entries [lo, hi), or null when row is not
  // a system fold of exactly those entries.
  function rangeCut(row, ids, lo, hi) {
    var fold = rangeSystem(row), members = fold ? foldMembers(fold) : [];
    if (members.length !== ids.length || members.some(function (m, i) { return m.id !== ids[i]; })) return null;
    var from = lo > 0 ? members[lo].clock : row.getAttribute('data-from') || '';
    var to = hi < ids.length ? members[hi - 1].clock : row.getAttribute('data-to') || '';
    var copy = row.cloneNode(true), cf = rangeSystem(copy), kept = members.slice(lo, hi);
    var keep = new Set(ids.slice(lo, hi));
    entryGroups(rangeEntries(cf)).forEach(function (group) {
      if (!keep.has(group.id)) group.nodes.forEach(function (e) { e.remove(); });
    });
    if (isStub(cf)) {
      cf.removeAttribute('data-loading');
      foldStatus(cf);
      writeStub(cf, kept, from, to);
    }
    if (lo > 0) {
      Array.from(copy.children).filter(function (n) { return n.matches('.owner-input'); }).forEach(function (n) { n.remove(); });
      cf.setAttribute('data-key', 'system:' + ids[lo]);
      cf.setAttribute('data-history-anchor', ids[lo]);
    }
    copy.setAttribute('data-row', ids[lo]);
    copy.setAttribute('data-count', hi - lo);
    copy.setAttribute('data-from', from);
    copy.setAttribute('data-to', to);
    rangeLabel(cf, from, to, kept);
    return copy;
  }
  // The answer's rows, in order: every complete gap's payload and the live
  // rows between them (a lazy render's gap can cover rows a complete render
  // shows live).
  function rangeSource(full, h) {
    var key = h.getAttribute('data-history'), lives = Array.from(full.querySelectorAll('.history-live')), rows = [];
    var mine = lives.filter(function (l) { var w = l.closest('.wb-history'); return w && w.getAttribute('data-history') === key; });
    (mine.length ? mine : lives).forEach(function (live) {
      Array.from(live.children).forEach(function (n) {
        if (!n.matches('.history-gap')) rows.push(n);
        else if (payload(n)) rows = rows.concat(Array.from(payload(n).children));
      });
    });
    return rows;
  }
  /* A page narrows its gap, so the gap no longer matches the complete
     render's (fillRoots); a complete answer still fills it, by its cursors
     (rangeRows). A cut part merges into the neighbouring fold this gap
     admitted, so the run reads as the server's one fold; an SSR or other
     gap's fold stays split at that seam (the server never folds across a
     gap edge). The gap holds the rest, or goes when nothing is left. It is
     marked complete only when every entry of its range the answer holds is
     placed exactly once; otherwise it stays lazy (0). Item-only 0/0 gaps
     span the whole history here, but cannot use the range endpoint. */
  function rangeFillGap(gap, full) {
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before'), held = payload(gap);
    var h = gap.closest('.wb-history') || gap.parentElement;
    if (after < 0 || before <= after && !(after === 0 && before === 0) || !held || !h) return 0;
    var result = rangeRows(h, rangeSource(full, h), after, before), rows = result.rows;
    if (!rows) rangeWarn(h, gap, result.reason);
    if (!rows || !rows.length) return 0;
    var older = gap.previousElementSibling, newer = gap.nextElementSibling;
    var kept = h.isConnected !== false && [older, newer].some(function (n) { return ownsRangeRow(gap, n); }) ? kit.keep(h) : null;
    rows.forEach(function (row) { ownRangeRow(row, gap); });
    if (rangeMerge(gap, rows[rows.length - 1], newer, true)) rows.pop();
    if (rows.length && rangeMerge(gap, older, rows[0], false)) rows.shift();
    rows.forEach(function (row) { held.appendChild(row); });
    gap.removeAttribute('data-lazy');
    if (rows.length) refresh(gap);
    else { gap.remove(); rangeMerge(gap, older, newer, false); }
    if (kept) kept.apply();
    return 1;
  }
  function rangeWarn(h, gap, reason) {
    var topic = h.closest('.topic');
    console.warn('History range refused', topic && topic.getAttribute('data-topic'),
      'after=' + rangeCursor(gap, 'data-after'), 'before=' + rangeCursor(gap, 'data-before'), reason);
  }
  function rangeApply(h, gap, up, name, state, res, explicit, forced, flight) {
    var root = document.documentElement, live = root.getAttribute('data-board-incarnation');
    if (!gap.isConnected || gap.closest('.wb-history') !== h || !lazy(gap) || rangeIdentity(gap) !== state) return;
    if (res.topic !== name || live !== null && res.incarnation !== live || typeof res.rows_html !== 'string') return;
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before');
    // A page with more history must narrow its cursor, even if all scanned
    // entries were hidden. Never move the gap backwards on a stale answer.
    if (res.remaining > 0 && (!Number.isSafeInteger(res.first_seq) || !Number.isSafeInteger(res.last_seq) ||
        res.first_seq <= 0 || res.first_seq > res.last_seq || (up ? res.first_seq >= before : res.last_seq <= after))) return;
    var tpl = document.createElement('template');
    tpl.innerHTML = res.rows_html;
    var result = rangeRows(h, Array.from(tpl.content.children), after, before), rows = result.rows;
    if (!rows) {
      rangeWarn(h, gap, result.reason);
      if (explicit) {
        rangeRefused.add(gap);
        function retryable() { if (lazy(gap)) rangeRefused.delete(gap); }
        return gapFallback(h, gap, up ? 'up' : 'down').then(retryable, function (e) { retryable(); throw e; });
      }
      return;
    }
    var added = rows.reduce(function (sum, row) { return sum + (+row.getAttribute('data-count') || 1); }, 0);
    // An answer lands from a fetch continuation, after other writes in the
    // same frame: its anchor and keep reads go through the session's read
    // phase, the row insertion through its write phase and the restore's
    // measurement through the post-write read, whose scroll writes land in
    // the trailing write round, so none of them forces a layout of its own.
    // A forced apply (input, possibly with frames withheld) flushes the
    // queued phases without waiting for a frame; without a scheduler they
    // run in order now.
    function capture() {
      return pageCapture(h, gap, rows, explicit && flight);
    }
    function insert() {
      var check = pageInsert(h, gap, up, res, rows, added, flight && flight.budget.saved);
      if (flight) {
        flight.applied = true;
        flight.spent = !gap.isConnected;
        // Virtualization can serialize the inserted rows before the scroll
        // settle. Only automatic admission latches the serialized binding.
        if (!explicit) h._wbRangeSettled = flight.binding;
      }
      return check;
    }
    var lp = window.wsLayoutScheduler;
    if (!lp || typeof lp.readPhase !== 'function' || typeof lp.postWriteRead !== 'function') {
      var held = capture();
      var check = insert();
      var hold = pageSettle(held, h);
      if (hold) hold();
      return check ? rangeCheck(h, gap, up, name, explicit, flight) : added;
    }
    var ran = false, job = flight && { owner: h._wbRollingOwner, key: gap };
    var promise = new Promise(function (resolve) {
      var held;
      function active() { return !flight || rangeFlights.get(gap) === flight; }
      function live() { return active() && gap.isConnected && gap.closest('.wb-history') === h && lazy(gap) && rangeIdentity(gap) === state; }
      // dropHost cancels this owner's scheduled steps. Settle their waiter
      // too, including a pin captured before a concurrent replacement.
      function cancel() {
        ran = true;
        if (held) pageRelease(held);
        held = null;
        resolve(undefined);
      }
      if (flight) flight.cancelApply = cancel;
      lp.readPhase(function () {
        ran = true;
        if (!live()) { lp.writePhase(cancel, job); return; }
        held = capture();
        lp.writePhase(function () {
          if (!live()) { cancel(); return; }
          var check = insert();
          lp.postWriteRead(function () {
            if (!active() || h.isConnected === false) { lp.writePhase(cancel, job); return; }
            var hold = pageSettle(held, h);
            // A sought gap counted to zero asks its one-row probe once the
            // page has settled (rangeCheck); the page's flight waits on it.
            function finish() {
              if (!active() || h.isConnected === false) { cancel(); return; }
              if (flight) flight.cancelApply = null;
              try { if (hold) hold(); }
              finally { resolve(check ? rangeCheck(h, gap, up, name, explicit, flight) : added); }
            }
            lp.writePhase(function () {
              // The board's writers run their own measured frame
              // (dashboard-board-gesture.js), never inside a scheduler
              // phase: its settle runs as soon as this flush returns.
              if (held && held.board) Promise.resolve().then(finish);
              else finish();
            }, job);
          }, job);
        }, job);
      }, job);
    });
    if (flight) flight.force = function () { forceFlush(lp, function () { return ran; }); };
    if (forced) forceFlush(lp, function () { return ran; });
    return promise;
  }
  // forceFlush settles queued page steps for input without frames (a
  // webview may withhold them): it flushes now and, while an earlier read
  // spent the scheduler's read budget before the page's own read ran, again
  // from later timer turns, at most RANGE_FLUSHES times and only within the
  // session epoch. Each flush keeps the scheduler's budgets.
  var RANGE_FLUSHES = 8;
  function forceFlush(lp, ran) {
    var epoch = historyEpoch, left = RANGE_FLUSHES;
    (function next() {
      if (ran() || epoch !== historyEpoch) return;
      lp.flush();
      if (!ran() && --left > 0) window.setTimeout(next, 0);
    })();
  }
  // Count only the click's new visible height from page rows mounted after
  // merging and the change to existing folds at the two gap edges.
  function pageHeight(parent, rows) {
    return rows.reduce(function (sum, row) {
      if (row.parentElement !== parent) return sum;
      var height = readyHeight(row);
      return sum + (height === null ? row.getBoundingClientRect().height : height);
    }, 0);
  }
  // Hold the first row the reader saw (the gap when no row shows) in place.
  // The board's keep is one center-anchor batch that suppresses its frames
  // until it closes, so it is not opened here: held open across the phases
  // it would also span every other writer of the same flush (a swap's or a
  // reading restore's scroll) and close by undoing them. The board batch
  // opens and closes around this page's settle instead (pageSettle).
  function pageCapture(h, gap, rows, flight) {
    var inspect = kit.keep(h, { capture: false }), parent = gap.parentElement, scroller = inspect && inspect.scroller;
    var b = window.WsBoardScroll, board = !!(scroller && b && b.owns && b.owns(scroller));
    // A prepended fold can gain an owner header on the next page. Keep
    // the reader's row for this click only, measuring its current position
    // each time. A detached handoff carries the budget but not the node.
    var budget = flight && flight.budget, anchor = flight && flight.anchor;
    if (!anchor || anchor.parentElement !== parent || !inspect.visible(anchor)) {
      anchor = Array.from(parent.children).find(function (n) { return n.matches('.timeline-row') && inspect.visible(n); });
      if (flight) flight.anchor = anchor;
    }
    if (!anchor && inspect.visible(gap)) anchor = gap;
    var growth;
    if (budget && budget.left && rows.length) {
      var edges = [gap.previousElementSibling, gap.nextElementSibling].filter(function (row) {
        return ownsRangeRow(gap, row) && rangeSystem(row);
      });
      growth = { budget: budget, parent: parent, rows: rows.concat(edges), before: pageHeight(parent, edges) };
    }
    return {
      growth: growth,
      inspect: inspect, anchor: anchor, board: board, from: board ? scroller.scrollTop : null,
      pin: anchor ? kit.pin(anchor) : null, kept: board ? null : kit.keep(h), top: anchor && anchor.getBoundingClientRect().top
    };
  }
  function pageRelease(held) {
    if (held.kept && held.kept.end) held.kept.end();
    if (held.pin && held.pin.end) held.pin.end();
  }
  // measureWrite takes a keep or pin handle's measurement and returns the
  // write it owes; a handle without the split applies in the write.
  function measureWrite(handle) {
    if (!handle) return null;
    if (typeof handle.measure === 'function') return handle.measure();
    return typeof handle.apply === 'function' ? function () { handle.apply(); } : null;
  }
  // pageSettle only measures: it returns the page's settle writes (null when
  // nothing is owed). Every hold is an absolute scroll target measured from
  // the post-insertion layout, so the writes of one flush's settles applied
  // in order equal settling one page at a time, the last hold of a shared
  // scroller winning.
  function pageSettle(held, h) {
    var growth = held.growth;
    if (growth) growth.budget.pixels += pageHeight(growth.parent, growth.rows) - growth.before;
    var scroller = held.inspect && held.inspect.scroller;
    if (held.board) {
      // Another writer moved the board between capture and settle (a swap
      // restore or a reading-anchor landing): it owns the place now, and a
      // hold measured from the capture would scroll it back.
      if (!scroller || Math.abs(scroller.scrollTop - held.from) > 0.5) { pageRelease(held); return null; }
      // Measured before the board's frame: that frame moves the board by its
      // center anchor's shift and leaves this row off by the rest, so the
      // row's place is the board's scroll plus its whole move now. A row
      // that did not move still holds (the board's current scroll): rows
      // landing between it and the center entry move the center, and the
      // frame follows that entry off this row.
      var hold = held.anchor ? rangeHold(held.anchor, held.top, scroller, true) : null;
      return function () {
        // Unchanged scroll keeps the board's held anchor from its last
        // frame, so closing this batch at once measures exactly this page's
        // growth. A later writer of the same flush owns the place instead.
        if (scroller.isConnected === false || Math.abs(scroller.scrollTop - held.from) > 0.5) { if (hold) hold.cancel(); return; }
        var kept = kit.keep(h);
        if (kept && kept.apply) kept.apply();
        // A landing destination (a reading restore, a jump) owns its offset
        // through later geometry until user motion: the frame above held it,
        // including growth the board had not measured before this capture,
        // and a row hold would drag the board back off the landed entry.
        // Otherwise the row hold settles this page's residual: through the
        // board's writer when #bcol scrolls, else (a board-only page scrolls
        // the document) on the document.
        var b = window.WsBoardScroll;
        if (hold) { if (b && typeof b.destination === 'function' && b.destination()) hold.cancel(); else hold(); }
      };
    }
    var writes = [measureWrite(held.kept), measureWrite(held.pin), held.anchor ? rangeHold(held.anchor, held.top, scroller) : null]
      .filter(Boolean);
    return writes.length ? function () { writes.forEach(function (write) { write(); }); } : null;
  }
  function pageInsert(h, gap, up, res, rows, added, saved) {
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before'), parent = gap.parentElement;
    var seam = up ? gap.nextElementSibling : gap.previousElementSibling;
    rows.forEach(function (row) {
      ownRangeRow(row, gap);
      parent.insertBefore(row, up ? seam : gap);
    });
    if (rows.length) rangeMerge(gap, up ? rows[rows.length - 1] : seam, up ? seam : rows[0], up);
    var first = res.first_seq, last = res.last_seq, count = (+gap.getAttribute('data-count') || 0) - added;
    var spent = typeof first !== 'number' || typeof last !== 'number' || !(res.remaining > 0) || (up ? first <= after : last >= before);
    // A split's counts are an estimate (seekRange): at zero with cursor room
    // left, a one-row read decides whether the gap goes.
    var check = !spent && count <= 0 && gap.hasAttribute('data-wb-sought');
    if (spent || count <= 0 && !check) rangeDrop(gap);
    else {
      gap.setAttribute(up ? 'data-before' : 'data-after', up ? first : last);
      if (rows.length) gap.setAttribute(up ? 'data-to' : 'data-from', '');
      rangeCount(gap, Math.max(1, count));
    }
    // Cache hits must contribute to this page's post-write anchor read.
    if (saved && rows.length) restoreSystems(h, new Map(saved.folds || []));
    if (rows.length) admitted(h);
    return check;
  }
  function rangeDrop(gap) {
    var older = gap.previousElementSibling, newer = gap.nextElementSibling;
    gap.remove();
    rangeMerge(gap, older, newer, false);
  }
  // One row from the gap's own cursor; the page's flight stays busy until it
  // settles. A failed or outdated answer keeps the gap: never lose rows.
  function rangeProbe(name, up, cursor) {
    return 'name=' + encodeURIComponent(name) + (up ? '&before=' : '&after=') + cursor + '&limit=1&stubs=1';
  }
  function rangeCheck(h, gap, up, name, explicit, flight) {
    // At the request ceiling leave the uncertain gap available for input.
    if (flight) {
      if (!flight.budget.left || !autoHistory()) return;
      flight.budget.left--;
    }
    var state = rangeIdentity(gap);
    var query = rangeProbe(name, up, rangeCursor(gap, up ? 'data-before' : 'data-after'));
    var read = flight ? flightRead(flight, query, h._wbRollingOwner) : rangeRead(query, h._wbRollingOwner);
    function current() { return (!flight || rangeFlights.get(gap) === flight) && gap.isConnected && lazy(gap) && rangeIdentity(gap) === state; }
    return read.then(function (res) {
      if (!current()) return;
      return resume(h, function () {
        if (!current() || rangeMore(gap, up, name, res)) return;
        var kept = kit.keep(h);
        rangeDrop(gap);
        if (flight) flight.spent = true;
        kept.apply();
      }, explicit);
    });
  }
  // Whether a probe leaves anything renderable before gap's far edge. Ending
  // inside the gap without a row means the server's scan budget ran out, so
  // more may follow unless no stored record is left.
  function rangeMore(gap, up, name, res) {
    var live = document.documentElement.getAttribute('data-board-incarnation');
    if (!res || res.topic !== name || live !== null && res.incarnation !== live) return true;
    var edge = up ? res.first_seq : res.last_seq;
    if (typeof edge !== 'number' || (up ? edge <= rangeCursor(gap, 'data-after') : edge >= rangeCursor(gap, 'data-before'))) return false;
    return res.remaining > 0 || /class="timeline-row"/.test(res.rows_html || '');
  }
  function rangeCount(gap, count) {
    gap.setAttribute('data-count', count);
    var from = gap.getAttribute('data-from') || '', to = gap.getAttribute('data-to') || '';
    gap.querySelector('.gap-label').textContent = window.wsT ? window.wsT('js.wb.timeline.gap', count) : '⋯ ' + count;
    var rangeNode = gap.querySelector('.gap-range');
    rangeNode.textContent = !from || !to ? '' : from === to ? from : from + '–' + to;
    if (!from || !to) {
      rangeNode.removeAttribute('data-from-at'); rangeNode.removeAttribute('data-to-at'); rangeNode.removeAttribute('title');
    }
    syncGapAttrs(gap);
  }
  /* A palette seek reads the page ending at its target and cuts it into the
     lazy gap around it: what is older stays in one gap, what is newer in
     another, each with its own exclusive cursors, so both sides page on
     without omission or overlap. remaining counts hidden records, so the
     newer count comes from the hit's visibleAfter less the rows already
     below the gap. That is an estimate once the board moved on: rows that
     arrived since the search make it low, rows the search saw and the page
     has not rendered yet make it high. So a side that counts to zero with
     cursor room left goes only after a one-row read finds it empty, here and
     on later pages (rangeCheck). */
  function seekGap(root, seq) {
    return Array.from(root.querySelectorAll('.history-gap[data-lazy]')).find(function (g) {
      var after = rangeCursor(g, 'data-after');
      return after >= 0 && after < seq && seq < rangeCursor(g, 'data-before');
    }) || null;
  }
  // seekRange resolves locate()'s node once the page is in: one read, plus
  // at most one probe per side.
  function seekRange(owner, seq, visibleAfter, ids, live, locate, retry) {
    var name = owner.getAttribute('data-topic'), gap = bounded() && name ? seekGap(owner, seq) : null;
    if (!gap) return Promise.resolve(null);
    var h = gap.closest('.wb-history'), state = rangeIdentity(gap), more = {};
    function ask(query, act) {
      return rangeRead(query, h._wbRollingOwner).then(function (res) {
        if (!live()) return null;
        return resume(h, function () {
          if (!live()) return null;
          if (gap.isConnected && lazy(gap) && rangeIdentity(gap) === state) return act(res);
          // Another page or an image edit moved the gap: ask the new one once.
          return locate() || (retry ? seekRange(owner, seq, visibleAfter, ids, live, locate, false) : null);
        }, true);
      });
    }
    function place(res) {
      var cut = seekCut(h, gap, seq, visibleAfter, name, ids, res, more);
      var side = !cut ? '' : cut.down && !cut.newer && more.newer === undefined ? 'newer' : cut.up && !cut.older && more.older === undefined ? 'older' : '';
      if (side) return ask(rangeProbe(name, side === 'older', side === 'older' ? cut.first : seq), function (next) {
        more[side] = rangeMore(gap, side === 'older', name, next);
        return place(res);
      });
      if (cut) seekSplit(h, gap, seq, cut);
      return locate();
    }
    return ask('name=' + encodeURIComponent(name) + '&before=' + (seq + 1) + '&limit=' + RANGE_PAGE + '&stubs=1', place);
  }
  // Renderable rows the history holds below gap. A held row whose
  // authoritative copy still sits in a lazy gap is in that gap's count.
  function seekBelow(h, gap) {
    var sum = 0;
    for (var n = gap.nextElementSibling; n; n = n.nextElementSibling) {
      if (!n.matches('.timeline-row, .wb-history-spacer, .history-gap')) continue;
      var m = n.hasAttribute('data-wb-held') && /^e([1-9][0-9]*)$/.exec(n.getAttribute('data-row') || '');
      if (!m || !seekGap(h, +m[1])) sum += +n.getAttribute('data-count') || 1;
    }
    return sum;
  }
  // The answer's rows and both sides' counts, or null when it does not hold
  // the target or no count can be derived. more holds the probed sides.
  function seekCut(h, gap, seq, visibleAfter, name, ids, res, more) {
    var live = document.documentElement.getAttribute('data-board-incarnation');
    if (!res || res.topic !== name || live !== null && res.incarnation !== live || typeof res.first_seq !== 'number') return null;
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before'), tpl = document.createElement('template');
    tpl.innerHTML = typeof res.rows_html === 'string' ? res.rows_html : '';
    var result = rangeRows(h, Array.from(tpl.content.children), after, before), rows = result.rows;
    if (!rows) { rangeWarn(h, gap, result.reason); return null; }
    if (!rows.some(function (row) { return ids.some(function (id) { return !!row.querySelector('[id="' + id + '"]') || !!stubTarget(row, id); }); })) return null;
    var left = rows.reduce(function (sum, row) { return sum - (+row.getAttribute('data-count') || 1); }, +gap.getAttribute('data-count') || 0);
    var up = res.remaining > 0 && res.first_seq > after + 1, down = seq + 1 < before, newer = down ? Math.max(0, left) : 0;
    if (up && down) {
      if (typeof visibleAfter !== 'number' || !(visibleAfter >= 0)) return null;
      newer = Math.min(newer, Math.max(0, visibleAfter - seekBelow(h, gap)));
    }
    if (more.newer) newer = Math.max(1, newer);
    return { rows: rows, first: res.first_seq, up: up, down: down, newer: newer, older: up ? Math.max(more.older ? 1 : 0, left - newer) : 0 };
  }
  function seekSplit(h, gap, seq, cut) {
    var parent = gap.parentElement, above = gap.previousElementSibling, below = gap.nextElementSibling, rows = cut.rows, kept = kit.keep(h);
    var tail = cut.newer > 0 ? cut.older > 0 ? shell(gap) : gap : null;
    rows.forEach(function (row) { ownRangeRow(row, gap); parent.insertBefore(row, below); });
    rangeRefused.delete(gap);
    if (tail) {
      parent.insertBefore(tail, below);
      tail.setAttribute('data-lazy', '');
      tail.setAttribute('data-after', seq);
      tail.setAttribute('data-from', '');
      tail.querySelector('[data-load="down"]').hidden = false;
      tail.setAttribute('data-wb-sought', '');
      rangeCount(tail, cut.newer);
    }
    if (cut.older > 0) {
      gap.setAttribute('data-before', cut.first);
      gap.setAttribute('data-to', '');
      gap.setAttribute('data-wb-sought', '');
      rangeCount(gap, cut.older);
      // Each seam keeps merging folds with the gap that now pages into it.
      if (tail) {
        if (rows.length > 1) ownRangeRow(rows[rows.length - 1], tail);
        if (ownsRangeRow(gap, below)) ownRangeRow(below, tail);
      }
    } else {
      if (!tail) gap.remove();
      if (rangeMerge(gap, above, rows[0], false)) rows[0] = above;
    }
    if (!tail) rangeMerge(gap, rows[rows.length - 1], below, true);
    admitted(h);
    kept.apply();
  }
  // Whatever keep/pin left: the board's center anchor holds its reading
  // entry (none at the top) and a board-only page scrolls the document, not
  // the #bcol keep and pin address. Scroll the element that does scroll by
  // the anchor's residual move, through the board's own writer when it owns it.
  // rangeHold only measures and returns that move as a write for the caller
  // (null when nothing moves): an absolute target from the measured scroll
  // position. Settles of one flush all read before those writes land, so a
  // later settle of the same scroller, even one whose own anchor stayed,
  // owes its target: the last one wins, as when settling one at a time.
  // board marks a board page's settle: the board's frame runs between this
  // measurement and the write and may move the board by its center
  // anchor's shift, so a board-owned scroller holds even an unmoved row,
  // and its write is an unforced set: the board writes nothing when its
  // frame already put the scroll at the row's place (the center entry
  // moved exactly as far as this row).
  var holdOwed = new Map();
  function rangeHold(anchor, top, scroller, board) {
    var d = anchor.isConnected ? anchor.getBoundingClientRect().top - top : 0, doc = document.scrollingElement || document.documentElement, s;
    if (!(Math.abs(d) >= 0.5) && !holdOwed.size && !board) return null;
    if (scroller && scroller.scrollHeight > scroller.clientHeight) {
      s = scroller;
    } else {
      for (s = anchor.parentElement; s && s !== doc; s = s.parentElement)
        if (s.scrollHeight > s.clientHeight && /auto|scroll|overlay/.test(window.getComputedStyle(s).overflowY)) break;
      s = s || doc;
    }
    var b = window.WsBoardScroll, owner = !!(b && b.owns && b.owns(s) && b.set);
    if (!(Math.abs(d) >= 0.5) && !holdOwed.has(s) && !(board && owner)) return null;
    var to = s.scrollTop + d, mark = {};
    holdOwed.set(s, mark);
    // cancel() drops a hold its caller skips (a landing took the place).
    function cancel() { if (holdOwed.get(s) === mark) holdOwed.delete(s); }
    var write = function () {
      cancel();
      if (owner) b.set(to, 'geometry', { force: !board });
      else s.scrollTop = to;
    };
    write.cancel = cancel;
    return write;
  }
