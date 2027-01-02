  // Bounded history reads: lazy-gap pages (stream-navigation.js calls
  // rangeLoad first), automatic fill/restore pages, tail= and entry= reads.
  /* A fill or click asks at most four pages, including retries. Busy clicks
     keep one last-direction intent. Replaced gaps hand off only within the
     same board/session; image-only changes retry once per page. Automatic
     pages never hydrate a topic.
     Counts remain renderable counts, never the server's raw remaining.
     Adjacent folds merge across gap and SSR seams up to 200 members when the
     newer row carries no owner-input header.
     Range rows participate in scalar rolling eviction; lazy gaps retain
     cursors rather than payloads to fold those rows back into. */
  var rangeBusy = new Set(), rangeFlights = new WeakMap(), rangeRefused = new WeakSet();
  var ranging = new Map(), RANGE_PAGE = 50, RANGE_ASKS = 4;
  // A collapse releases removed children immediately. A swap can instead
  // reach the same teardown via the rolling host sweep.
  function releasePending(root) {
    // Collapse also removes whitespace text nodes, which contain no histories.
    if (!root || !root.querySelectorAll) return;
    histories(root).forEach(function (h) {
      var rec = rollingHosts.get(h);
      if (rec && h.isConnected === false) dropHost(rec, h);
      else releaseHistory(h);
    });
  }
  function releaseHistory(h) {
    (h._wbHistoryPending || []).forEach(function (op) {
      op.done = true;
      if (op.pin) { op.pin.end(); op.pin = null; }
      op.row = null;
    });
    h._wbHistoryPending = [];
    h._wbHistoryFilling = h._wbFillPending = false;
    h._wbFillBounds = null;
    h._wbRangeLeft = 0;
    resumeHistories.delete(h);
    if (h._wbFlights) h._wbFlights.forEach(function (flight) { flight.cancel(); });
    if (h._wbClearUnfilled) h._wbClearUnfilled();
    if (resumeActions.length) resumeActions = resumeActions.filter(function (item) {
      if (item.h !== h) return true;
      item.resolve(null);
      return false;
    });
    if (!resumeHistories.size && !resumeActions.length && resumeRafId && window.cancelAnimationFrame) {
      window.cancelAnimationFrame(resumeRafId);
      resumeRafId = 0;
      resumeFrame = false;
    }
    clearPlaceholder(h, true);
  }
  function startFlight(h, node, flight) {
    if (h) (h._wbFlights || (h._wbFlights = new Set())).add(flight);
    rangeFlights.set(node, flight);
    rangeBusy.add(node);
    node.setAttribute('data-loading', '1');
  }
  function endFlight(h, node, flight) {
    if (rangeFlights.get(node) !== flight) return false;
    if (h) h._wbFlights.delete(flight);
    rangeFlights.delete(node);
    rangeBusy.delete(node);
    node.removeAttribute('data-loading');
    if (flight.cancelRead) flight.cancelRead();
    if (flight.cancelApply) flight.cancelApply();
    return true;
  }
  // The transport can outlive the host. Its promise retains only a resolver
  // after teardown, and an old response cannot satisfy a replacement binding.
  function flightRead(flight, query, owner) {
    var key = readKey(query, owner), transport = flight.transport = rangeRead(query, owner);
    return new Promise(function (resolve) {
      flight.cancelRead = function () {
        if (ranging.get(key) === transport) ranging.delete(key);
        resolve(null);
      };
      transport.then(resolve);
    });
  }
  function gapButtonAt(gap, y) {
    var buttons = Array.from(gap.querySelectorAll('[data-load]')).filter(function (b) { return !b.hidden; });
    if (buttons.length === 1) return buttons[0];
    if (gap.getAttribute('data-gap-dir') !== 'both' || !buttons.length) return null;
    var nearest = null, distance = Infinity;
    buttons.forEach(function (button) {
      var r = button.getBoundingClientRect(), d = y < r.top ? r.top - y : y > r.bottom ? y - r.bottom : 0;
      if (d < distance) { nearest = button; distance = d; }
    });
    return nearest;
  }
  // Prefer frame geometry, but explicit input must also settle when a webview
  // withholds frames. The timer drains forced actions only, at most once.
  function forceResume(h, action) {
    resumeActions.forEach(function (item) { if (item.h === h && (!action || item.run === action)) item.force = true; });
    if (!pagePaused()) resume();
    var epoch = historyEpoch;
    function drainForced() {
      if (epoch !== historyEpoch) return;
      var actions = resumeActions.filter(function (item) { return item.force; });
      resumeActions = resumeActions.filter(function (item) { return !item.force; });
      actions.forEach(function (item) {
        try { item.resolve(item.run()); } catch (e) { item.reject(e); }
      });
    }
    if (pagePaused()) Promise.resolve().then(drainForced);
    else window.setTimeout(drainForced, 0);
  }
  // The shared explicit fallback also handles item-only 0/0 gaps and refused
  // pages. A complete answer may fill by index when a range cannot be cut.
  function gapFallback(h, gap, direction) {
    var epoch = historyEpoch;
    return hydrateTopic(h.closest('.topic'), { immediate: true }).then(function () {
      if (epoch !== historyEpoch) return;
      return resume(h, function () { if (!lazy(gap) && gap.isConnected) load(h, gap, direction, null, true); }, true);
    });
  }
  function rangeCursor(gap, name) {
    var v = gap.getAttribute(name);
    return /^(?:0|[1-9][0-9]*)$/.test(v || '') ? +v : -1;
  }
  function rangeIdentity(gap, stamp) {
    var root = document.documentElement;
    return [historyEpoch, root.getAttribute('data-rid'), root.getAttribute('data-board-incarnation'), arguments.length > 1 ? stamp : imageStamp,
      gap.getAttribute('data-after'), gap.getAttribute('data-before'), gap.getAttribute('data-count')].join('\n');
  }
  // A host that answers bounded reads (window.wbHistoryRange) also answers
  // tail= and entry=; without it every flow keeps its whole-topic shape.
  function bounded() { return typeof window.wbHistoryRange === 'function'; }
  // One bounded read per board, binding and query. Failures resolve null.
  function readKey(query, owner) { return rangeBoard() + '\n' + (owner || '') + '\n' + query; }
  function rangeRead(query, owner) {
    var key = readKey(query, owner);
    if (!ranging.has(key)) {
      var call;
      try { call = Promise.resolve(window.wbHistoryRange(query)); } catch (e) { call = Promise.reject(e); }
      function finish(res) {
        if (ranging.get(key) === result) ranging.delete(key);
        return res || null;
      }
      var result = call.then(finish, function () { return finish(null); });
      ranging.set(key, result);
    }
    return ranging.get(key);
  }
  function rangeLoad(h, gap, direction, budget) {
    return !rangeRefused.has(gap) && rangePage(h, gap, direction === 'up', RANGE_PAGE, null, true, budget);
  }
  function rangeBoard() {
    var root = document.documentElement;
    return [historyEpoch, root.getAttribute('data-rid'), root.getAttribute('data-board-incarnation')].join('\n');
  }
  function rangeBinding(h) {
    var topic = h.closest('.topic');
    return rangeBoard() + '\n' + (topic && topic.getAttribute('data-th') || '');
  }
  // Keep only the click and its cursors while the original transport drains.
  function deferHandoff(transport, board, key, after, before, intent) {
    transport.then(function () {
      if (board === rangeBoard()) rangeHandoff(key, after, before, intent);
    });
  }
  // Never reuse a detached answer. Find the same history and re-query an
  // equivalent or containing live gap, preferring exact request cursors.
  function rangeHandoff(key, after, before, intent) {
    var h = histories(document).find(function (n) { return n.getAttribute('data-history') === key; });
    if (!h) return;
    var list = Array.from(h.querySelectorAll('.history-gap[data-lazy]'));
    var exact = list.find(function (g) { return rangeCursor(g, 'data-after') === after && rangeCursor(g, 'data-before') === before; });
    var target = exact || list.find(function (g) {
      var a = rangeCursor(g, 'data-after'), b = rangeCursor(g, 'data-before');
      return a >= 0 && (b > a || a === 0 && b === 0) && a <= after && (b || Infinity) >= before;
    });
    if (target) replayClick(h, target, intent);
  }
  function replayClick(h, gap, intent) {
    var direction = intent.up ? 'up' : 'down';
    if (!rangeLoad(h, gap, direction, intent.budget)) gapFallback(h, gap, direction);
  }
  function rangePage(h, gap, up, limit, settle, explicit, budget) {
    if (!explicit && !autoHistory()) return false;
    var topic = h.closest('.topic'), name = topic && topic.getAttribute('data-topic');
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before');
    if (!bounded() || !name || after < 0 || before <= after) return false;
    // A session switch resets the stamp. Seed it from the mounted board
    // before taking a cursor snapshot, since a swap refreshes images only
    // after starting its restores. Later image edits still invalidate reads.
    if (imageStamp === null) refreshImages(document);
    budget = budget || { left: explicit ? RANGE_ASKS : 1, pixels: 0 };
    if (rangeBusy.has(gap)) {
      if (explicit) {
        var pending = rangeFlights.get(gap);
        pending.intent = { up: up, budget: budget };
        if (pending.action) forceResume(h, pending.action);
        // The answer may already have queued its layout steps (an automatic
        // resume frame ran the action): input settles those without frames.
        if (pending.force) pending.force();
      }
      return true;
    }
    var flight = { intent: null, action: null, budget: budget }, board = rangeBoard(), key = h.getAttribute('data-history');
    if (!explicit) flight.binding = rangeBinding(h);
    flight.cancel = function () { done(true); };
    startFlight(h, gap, flight);
    function current() {
      return rangeFlights.get(gap) === flight && board === rangeBoard() && (!budget.saved || flight.binding === rangeBinding(h));
    }
    function attached() { return h.isConnected !== false && gap.isConnected && gap.closest('.wb-history') === h; }
    function done(cancelled) {
      if (!endFlight(h, gap, flight)) return;
      var same = board === rangeBoard(), detached = !attached() && !flight.spent;
      var live = !cancelled && same && !detached && h.isConnected !== false;
      var intent = flight.intent;
      if (settle) settle(live, flight.more, flight.applied, intent);
      if (same && detached) {
        if (!intent && explicit && !flight.applied && budget.left) intent = { up: up, budget: budget };
        if (intent) deferHandoff(flight.transport, board, key, after, before, intent);
      } else if (live && intent && gap.isConnected && lazy(gap)) {
        replayClick(h, intent.up && flight.tail || gap, intent);
      } else if (live && explicit && h._wbHistoryFilling) {
        // A click may have owned the gap when the initial fill reached it.
        resume(h);
      }
    }
    function ask() {
      after = rangeCursor(gap, 'data-after');
      before = rangeCursor(gap, 'data-before');
      flight.applied = false;
      var images = imageStamp, state = rangeIdentity(gap);
      var cursor = budget.restore ? budget.restore.before : before;
      var query = 'name=' + encodeURIComponent(name) + (up ? '&before=' + cursor : '&after=' + after) + '&limit=' + limit + '&stubs=1';
      function read(retry) {
        budget.left--;
        flight.entries = rollingHosts.get(h)?.refresh?.done;
        return flightRead(flight, query, h._wbRollingOwner).then(function (res) {
          if (rangeFlights.get(gap) === flight && h.isConnected === false) releasePending(h);
          if (!current() || !attached()) return;
          // rangeRead removes its settled promise before this continuation,
          // so an image retry makes a fresh host call for the same query.
          if (explicit && retry && budget.left && gap.isConnected && images !== imageStamp && rangeIdentity(gap, images) === state) {
            images = imageStamp; state = rangeIdentity(gap);
            return read(false);
          }
          flight.action = function () {
            if (!current() || !attached()) return;
            if (!explicit && flight.intent === null && !autoHistory()) return;
            // A queued click forces this apply too: it settles without frames.
            var added = res && rangeApply(h, gap, up, name, state, res, explicit, explicit || flight.intent !== null, flight);
            function more(added) {
              // Empty scans also advance the raw cursor. A failed, stale or
              // non-advancing answer must leave the next request to input.
              if (typeof added !== 'number' || !budget.left || !current() || !attached() ||
                  !lazy(gap) || !(res.remaining > 0) || !autoHistory()) return;
              var a = rangeCursor(gap, 'data-after'), b = rangeCursor(gap, 'data-before');
              if (a < 0 || b <= a || (up ? b >= before : a <= after)) return;
              if (!explicit) flight.more = true;
              else if (!flight.intent && budget.pixels < WINDOW_PX) return ask();
            }
            if (added && added.then) return added.then(more);
            return more(added);
          };
          return resume(h, flight.action, explicit || flight.intent !== null);
        });
      }
      return read(true);
    }
    function finish() { done(false); }
    ask().then(finish, finish);
    return true;
  }
  /* Bounded automatic hydration. Nothing a page load or session switch
     starts without a click asks a topic's whole history:
     - the bottom-window fill measures the served rows first, then rechecks
       the visible window after each advancing before= page (rangeFill).
       Any remaining gap stays available for the next click;
     - a restore asks before= pages clamped to [RANGE_PAGE, 200], at
       the newest missing event in each run (rangeRestore);
     - deferred closed topics ask tail= sections (tailNames), never kept in
       the host history cache, which holds whole-topic answers only;
     - an earlier panel version asks its own body by entry= (entryLoad).
     A failed or 404 answer leaves the lazy node as it was: no flow falls
     back to a whole-topic read. Restored range rows, like ▲ rows, are not
     auto-folded. */
  function rangeAuto(h, gap, limit, after, saved, restore) {
    var budget = { left: after ? 1 : RANGE_ASKS, saved: saved, restore: restore };
    if (!after && h._wbRangeAuto) {
      if (h._wbRangeSettled !== rangeBinding(h)) return false;
      budget.left = h._wbRangeLeft;
    }
    if (!budget.left || rangeBusy.has(gap) || !rangePage(h, gap, true, limit, function (live, more, applied, intent) {
      h._wbRangeLeft = live && more ? budget.left : 0;
      if (after && after(live, applied, intent)) return;
      h._wbFillPending = false;
      clearPlaceholder(h, !live);
      h._wbHistoryFilling = live;
      if (live) resume(h);
    }, false, budget)) return false;
    h._wbRangeAuto = true;
    h._wbRangeLeft = 0;
    h._wbFillPending = true;
    mountPlaceholder(h);
    return true;
  }
  function rangeFill(h, gap) {
    if (rangeBusy.has(gap) || rangeAuto(h, gap, RANGE_PAGE)) return;
    h._wbRangeLeft = 0;
    h._wbHistoryFilling = false;
    if (!h._wbHistoryPending.length) { h._wbFillPending = false; clearPlaceholder(h, false); }
  }
  // Make a sorted work list once per restore. Popping IDs passed by the
  // raw cursor also handles entries that have since become hidden.
  function missingRange(h, saved) {
    var present = new Set(evictedEntries(h)), missing = [];
    h.querySelectorAll('.timeline-row').forEach(function (row) {
      rowEntryIDs(row).forEach(function (id) { present.add(id); });
    });
    var members = rememberSnapshot(h, saved);
    members.forEach(function (id) {
      if (/^e[1-9][0-9]*$/.test(id) && !present.has(id)) missing.push(+id.slice(1));
    });
    missing.sort(function (a, b) { return a - b; });
    // Any foldable run (stub or eager tail) returns as <=200-member stubs on
    // &stubs=1 restore, so each <=200 missing members costs one request unit.
    var folds = (saved.folds || []).map(function (f) { return f[1]; })
      .filter(function (v) { return v && v.first && v.last; })
      .sort(function (a, b) { return a.first - b.first; });
    var units = [], at = 0, previous, count = 0;
    missing.forEach(function (seq) {
      while (at < folds.length && folds[at].last < seq) at++;
      if (at < folds.length && folds[at].first <= seq) {
        if (previous === folds[at] && count < 200) { count++; return; }
        previous = folds[at]; count = 1;
      } else { previous = null; count = 0; }
      units.push(seq);
    });
    // Units size the request. Keep every member for cuts through a stub.
    return { missing: missing, units: units, members: members };
  }
  function rangeRestore(root, saved) {
    var h = bounded() && histories(root || document).find(function (n) { return n.getAttribute('data-history') === saved.key; });
    if (!h) return false;
    var list = Array.from(h.querySelectorAll('.history-live > .history-gap[data-lazy]'));
    var work = missingRange(h, saved), missing = work.missing, binding = rangeBinding(h);
    var legacy = !saved.board, sparse = false;
    // A pending keyed patch may have pruned members before capture. Allow
    // that count to size the first page only, never to drive a retry.
    var extra = Math.max(0, (saved.entryCount || 0) - (saved.entries || []).length);
    function clear() { if (unfilled.get(saved.key) === saved) unfilled.delete(saved.key); }
    function next() {
      while (list.length) {
        var gap = list[list.length - 1], before = rangeCursor(gap, 'data-before'), after = rangeCursor(gap, 'data-after');
        if (!gap.isConnected || !lazy(gap) || after < 0 || before <= after) { list.pop(); continue; }
        while (missing.length && missing[missing.length - 1] >= before) missing.pop();
        var target = missing[missing.length - 1];
        if (!extra && !(target > after)) { list.pop(); continue; }
        while (work.units.length && work.units[work.units.length - 1] >= before) work.units.pop();
        var limit = Math.min(200, Math.max(RANGE_PAGE, work.units.length + extra));
        // Nearby IDs fit even if every board event belongs to this topic.
        // Preserve the tail cursor for those pages and the initial legacy
        // snapshot read. Never walk down from a distant tail to a target.
        var plan = target > after ? {
          legacy: legacy, before: legacy || before - target <= RANGE_PAGE ? before : target + 1,
          target: target, members: work.members, oldest: missing[0], sparse: sparse
        } : null;
        extra = 0;
        legacy = false;
        return rangeAuto(h, gap, limit, function (live, applied, intent) {
          var current = live && binding === rangeBinding(h);
          if (current && applied && !(intent && plan && plan.legacy)) {
            // After the optional legacy tail read each validated page
            // consumes at least its target, including a hidden record.
            if (plan) {
              sparse = plan.sparse;
              while (missing.length && missing[missing.length - 1] >= plan.first) missing.pop();
            }
            if (next()) return true;
          }
          clear();
          // A canonical patch can overtake a page without replacing its
          // host. Replan once from the new binding, ignoring the old bytes.
          var rec = rollingHosts.get(h);
          if (live && !current && rec && rec.refresh && rec.refresh.binding === rangeBinding(h)) {
            rangeRestore(h, saved);
            if (unfilled.get(saved.key) === saved) return true;
          }
        }, saved, plan);
      }
      return false;
    }
    if (next()) unfilled.set(saved.key, saved);
    return true;
  }
  // Called in a layout read. Like rangeApply, edits settle on the same
  // scroller after layout and release the keep if the binding disappears.
  function historyWrite(h, flight, job, current, edit, done) {
    var lp = window.wsLayoutScheduler, kept = kit.keep(h);
    var held = flight.held = { kept: kept, board: dashboardScroller(kept.scroller) && window.WsBoardScroll.owns(kept.scroller) };
    function cancel() {
      if (flight.held) pageRelease(flight.held);
      flight.held = null;
    }
    lp.writePhase(function () {
      if (!current()) { cancel(); return; }
      try { edit(); } catch (err) { cancel(); throw err; }
      pageAfterWrite(job, held, {
        current: current,
        cancel: cancel,
        finish: function (hold) {
          flight.held = null;
          if (hold) hold();
          if (done) done();
        }
      });
    }, job);
  }
  // A keyed tail patch has no markup for older live entries. Consult the
  // existing rolling visibility reports, never the entire logical history.
  // A host owns one eager range read and no cached answer or detached node.
  var deferredHosts = new Map();
  function cancelEntryRefresh(h, rec) {
    deferredHosts.delete(h);
    var state = rec.refresh;
    rec.refresh = null;
    if (state && state.flight) {
      state.flight.cancelRead();
      if (state.flight.held) pageRelease(state.flight.held);
      state.flight.held = null;
    }
  }
  function deferredEntries() { return Array.from(deferredHosts.values()); }
  function retryEntries() {
    deferredHosts.forEach(function (_, h) {
      var rec = rollingHosts.get(h);
      if (!h.isConnected || !rec) { deferredHosts.delete(h); return; }
      rec.refresh.retry = true;
      queueEntryRefresh(h, rec);
    });
  }
  function refreshEntries(section, after, patch) {
    if (!bounded()) return;
    var h = section.querySelector('.wb-history'), rec = h && rollingHosts.get(h);
    if (!rec || topicKeyOf(h) !== after.name) return;
    if (!rec.refresh && rec.mountedTh && rec.mountedTh === after.th) return;
    var binding = rangeBinding(h);
    // Releasing a selected tail leaf can advance data-th to an already
    // requested revision. Keep its completed and deferred entry identities.
    if (rec.refresh && rec.refresh.th === after.th && rec.refresh.board === rangeBoard()) {
      rec.refresh.binding = binding;
    } else {
      cancelEntryRefresh(h, rec);
      rec.refresh = { name: after.name, th: after.th, board: rangeBoard(), binding: binding, patch: patch,
        tail: after.entries, done: new WeakSet(), deferred: new Set() };
    }
    queueEntryRefresh(h, rec);
  }
  // Record only the newly admitted nodes before a fold merges with an
  // older row. A newer revision owns a different WeakSet, even if a
  // deferred patch has left the section's data-th unchanged.
  function currentPageEntries(rows, done) {
    if (!done) return;
    rows.forEach(function (row) {
      row.querySelectorAll('.wb-entry[data-entry]').forEach(function (entry) { done.add(entry); });
    });
  }
  function queueEntryRefresh(h, rec) {
    var state = rec.refresh;
    if (!state || state.flight || state.queued) return;
    state.queued = true;
    var lp = window.wsLayoutScheduler, job = { owner: h._wbRollingOwner, key: 'refresh-entries' };
    function current() { return rec.refresh === state && h.isConnected && state.binding === rangeBinding(h); }
    function visible(visit) {
      var snap;
      rec.watches.forEach(function (_, row) {
        if (!row.isConnected || isSpacer(row) || !kit.seen(row, '0px')?.visible) return;
        var fold = rangeSystem(row);
        if (fold && !fold.open) return;
        row.querySelectorAll('.wb-entry[data-entry]').forEach(function (entry) {
          var id = entry.getAttribute('data-entry');
          if (!/^e[1-9][0-9]*$/.test(id) || state.tail[id] || state.done.has(entry)) return;
          if (fold && !(snap || (snap = kit.snapshot())).visible(entry)) return;
          visit(entry, id, row);
        });
      });
    }
    function apply(targets, html) {
      var tpl = document.createElement('template'), progress = false;
      tpl.innerHTML = html;
      tpl.content.querySelectorAll('.wb-entry[data-entry]').forEach(function (fresh) {
        var id = fresh.getAttribute('data-entry'), target = targets.get(id);
        if (!target || !h.contains(target.entry)) return;
        targets.delete(id);
        var change = state.patch(target.entry, fresh);
        progress = true;
        if (change.mutations) rec.dirty.add(target.row);
        if (change.deferred) state.deferred.add(id);
        else { state.deferred.delete(id); state.done.add(target.entry); }
      });
      if (state.deferred.size) deferredHosts.set(h, state.name);
      else deferredHosts.delete(h);
      if (rec.dirty.size) queueRolling(h);
      return progress;
    }
    lp.readPhase(function () {
      state.queued = false;
      if (!current()) return;
      var targets = new Map(), newest = 0;
      visible(function (_, id) {
        if (targets.size >= RANGE_PAGE || state.deferred.has(id) && !state.retry) return;
        targets.set(id, null);
        newest = Math.max(newest, +id.slice(1));
      });
      state.retry = false;
      if (!newest) return;
      var flight = state.flight = {};
      var query = 'name=' + encodeURIComponent(state.name) + '&before=' + (newest + 1) + '&limit=' + RANGE_PAGE;
      flightRead(flight, query, job.owner).then(function (res) {
        var incarnation = document.documentElement.getAttribute('data-board-incarnation');
        if (!current() || !res || res.topic !== state.name || typeof res.rows_html !== 'string' ||
            incarnation !== null && res.incarnation !== incarnation) { state.flight = null; return; }
        lp.readPhase(function () {
          if (!current()) return;
          // Resolve live identities after the read. No row travels with
          // the transport, and an entry may have rolled out in the interim.
          var found = false, progress;
          visible(function (entry, id, row) {
            if (!targets.has(id)) return;
            targets.set(id, { entry: entry, row: row });
            found = true;
          });
          if (!found) { state.flight = null; return; }
          historyWrite(h, flight, job, current, function () {
            progress = apply(targets, res.rows_html);
          }, function () {
            state.flight = null;
            if (progress || state.retry) queueEntryRefresh(h, rec);
          });
        }, job);
      });
    }, job);
  }
  // tailNames mirrors fetchNames for tail= sections: names asked within one
  // task share a request of at most 256 names, a name in flight joins it.
  var tailBatch = null, tailInFlight = new Map();
  function tailNames(names) {
    var list = Array.from(new Set((names || []).filter(Boolean))), missing = new Set(list), waits = new Set();
    list.forEach(function (name) {
      var flight = tailInFlight.get(name);
      if (!flight) {
        if (!tailBatch) tailBatch = tailStart();
        tailBatch.names.push(name);
        flight = tailBatch.promise;
        tailInFlight.set(name, flight);
      }
      waits.add(flight);
    });
    var promise = Promise.all(Array.from(waits)).then(function (all) {
      var seen = new Set();
      return [].concat.apply([], all).filter(function (t) { return t && missing.has(t.name) && !seen.has(t.name) && seen.add(t.name); });
    });
    return { promise: promise, missing: missing };
  }
  function tailStart() {
    var batch = { names: [] };
    batch.promise = Promise.resolve().then(function () {
      if (tailBatch === batch) tailBatch = null;
      var queries = [];
      for (var i = 0; i < batch.names.length; i += 256) queries.push(batch.names.slice(i, i + 256).map(function (n) { return 'name=' + encodeURIComponent(n); }).join('&') + '&tail=' + RANGE_PAGE);
      return Promise.all(queries.map(function (q) { return fetchTopics(q, true); }));
    }).then(function (all) {
      batch.names.forEach(function (n) { if (tailInFlight.get(n) === batch.promise) tailInFlight.delete(n); });
      return [].concat.apply([], all);
    });
    return batch;
  }
  function autoNames(names) { return bounded() ? tailNames(names) : fetchNames(names); }
  // A deferred template a tail= answer filled is no longer data-lazy, but
  // its section still holds lazy gaps and bodies a complete answer fills.
  function deferredPending(root, name) {
    return deferredTemplates(root, false, name).filter(function (t) { return lazy(t) || lazyIn(t.content); });
  }
  // entryLoad fills one lazy earlier-panel body from its entry= answer, with
  // the activation a hydrated topic gets (admitted). It drops the answer when
  // the node left, stopped being lazy, or the board incarnation moved.
  function entryLoad(body) { return !!entryRead(body); }
  // entryRead is that read's promise, or null where none can be asked. valid
  // gates a palette seek's install; a reader's own open of the same body
  // joins the flight and lifts the gate.
  function entryRead(body, valid) {
    var art = body.closest('article[data-entry]'), id = art && art.getAttribute('data-entry');
    var topic = body.closest('section.topic'), name = topic && topic.getAttribute('data-topic');
    if (!bounded() || !id || !name) return null;
    var flight = rangeBusy.has(body) && rangeFlights.get(body);
    if (flight) { flight.gates.push(valid); return flight.done; }
    var root = document.documentElement, board = rangeBoard(), host = body.closest('.wb-history');
    flight = { gates: [valid], done: null, cancel: done };
    startFlight(host, body, flight);
    function done() { endFlight(host, body, flight); }
    function wanted() { return flight.gates.some(function (gate) { return !gate || gate(); }); }
    flight.done = flightRead(flight, 'name=' + encodeURIComponent(name) + '&entry=' + encodeURIComponent(id), host && host._wbRollingOwner).then(function (res) {
      if (board !== rangeBoard() || rangeFlights.get(body) !== flight || !body.isConnected || !res) return null;
      var h = host || topic;
      return resume(h, function () {
        var live = root.getAttribute('data-board-incarnation');
        if (rangeFlights.get(body) !== flight || !wanted() || !body.isConnected || !lazy(body) || board !== rangeBoard() || live !== null && res.incarnation !== live ||
          res.topic !== name || res.entry !== id || typeof res.body_html !== 'string') return;
        body.innerHTML = res.body_html;
        body.removeAttribute('data-lazy');
        admitted(h);
      });
    }).then(done, done);
    return flight.done;
  }
  function rangeReset() {
    rangeBusy.forEach(function (node) { rangeFlights.get(node).cancel(); });
    rangeBusy.clear(); rangeFlights = new WeakMap();
    tailBatch = null; tailInFlight.clear(); ranging.clear(); foldCache.clear();
  }
  // unfilled holds, by history key, the snapshot a rehydrate is still
  // fetching for: a capture taken meanwhile (another update) merges it, so
  // rows the reader had loaded survive a second swap before the fill.
  var unfilled = new Map();
  function rehydrate(root, saved) {
    if (rangeRestore(root, saved)) return;
    var scope = root || document, epoch = historyEpoch;
    unfilled.set(saved.key, saved);
    var liveH = histories(scope).find(function (n) { return n.getAttribute('data-history') === saved.key; });
    function clearUnfilled() {
      if (unfilled.get(saved.key) === saved) unfilled.delete(saved.key);
      if (liveH && liveH._wbClearUnfilled === clearUnfilled) liveH._wbClearUnfilled = null;
    }
    if (liveH) liveH._wbClearUnfilled = clearUnfilled;
    var target = (liveH && liveH.closest && liveH.closest('section.topic')) || (!liveH && deferredTemplates(scope, true, saved.key)[0]) || scope;
    if (liveH) { liveH._wbFillPending = true; mountPlaceholder(liveH); }
    function afterHydrate(fn) {
      if (epoch !== historyEpoch) { clearUnfilled(); return; }
      return resume(liveH || scope, fn);
    }
    autoNames([saved.key]).promise.then(function (topics) {
      if (epoch !== historyEpoch || scope.isConnected === false || (liveH && liveH.isConnected === false) || (target && target.isConnected === false)) { clearUnfilled(); return; }
      enqueueHydrate(target, topics).then(function (filled) {
        return afterHydrate(function () {
          if (epoch !== historyEpoch || scope.isConnected === false || (liveH && liveH.isConnected === false) || (target && target.isConnected === false)) { clearUnfilled(); return; }
          var kept = liveH && liveH.isConnected !== false ? kit.keep(liveH) : null;
          // The first restore already ran this snapshot's pending loads.
          if (filled) restore(scope, [Object.assign({}, saved, { pending: [] })]);
          clearUnfilled();
          // Fetch failures resolve as an empty response; release this attempt's
          // overlay so the still-lazy topic can be retried on reveal.
          if (!filled && liveH && liveH.querySelector('.history-gap[data-lazy]')) {
            liveH._wbFillPending = false;
            clearPlaceholder(liveH, !!kept);
          }
          if (liveH && !liveH._wbHistoryPending.length && !liveH._wbHistoryFilling) { liveH._wbFillPending = false; clearPlaceholder(liveH, !!kept); }
          if (kept) kept.apply();
        });
      }, function () {
        return afterHydrate(function () {
          clearUnfilled();
          if (liveH) { liveH._wbFillPending = false; clearPlaceholder(liveH, false); }
        });
      });
    }, function () {
      return afterHydrate(function () {
        clearUnfilled();
        if (liveH) { liveH._wbFillPending = false; clearPlaceholder(liveH, false); }
      });
    });
  }
  function rangeSystem(row) {
    var kids = row && row.matches && row.matches('.timeline-row') ? Array.from(row.children) : [], i = 0;
    while (i < kids.length && kids[i].matches('.owner-input')) i++;
    return i === kids.length - 1 && kids[i].matches('details.system-run') ? kids[i] : null;
  }
  function rangeEntries(fold) { return Array.from(fold.children).filter(function (n) { return n.matches('.wb-entry'); }); }
  // A group's extra ask siblings travel with their one durable eN. A
  // serialized segment is a server-issued span (possibly clipped at a gap
  // edge). Eager groups in a mixed fold have no segment and never fetch.
  function entryGroups(entries) {
    var groups = [];
    entries.forEach(function (n) {
      var id = n.getAttribute('data-entry') || n.id;
      if (groups.length && /^ask:/.test(id)) groups[groups.length - 1].nodes.push(n);
      else groups.push({ id: id, nodes: [n] });
    });
    return groups;
  }
  function foldParts(fold) {
    if (!isStub(fold)) return [];
    var parts = fold.getAttribute('data-segments');
    return parts === null ? [[fold.getAttribute('data-first'), fold.getAttribute('data-last')]] :
      stubIDs(fold, 'data-segments').map(function (pair) { return pair.split(':'); });
  }
  function entryTime(node) {
    var time = node.querySelector('.entry-at'), stamp = time && time.getAttribute('data-stamp') || '';
    return { at: time && +time.getAttribute('data-at'), stamp: stamp, clock: stamp.slice(11) || (time && time.textContent || '').trim() };
  }
  function foldMembers(fold) {
    var groups = entryGroups(rangeEntries(fold));
    if (!isStub(fold)) return groups.map(function (g) {
      var node = g.nodes[0], time = entryTime(node), ms = time.at, stamp = time.stamp;
      var shown = Date.parse(stamp.replace(' ', 'T') + 'Z');
      g.clock = time.clock;
      g.at = ms; g.stamp = stamp;
      g.log = node.matches('.agent');
      g.items = [];
      g.nodes.forEach(function (e) {
        if (/^item-[1-9][0-9]*$/.test(e.id)) g.items.push(e.id);
        e.querySelectorAll('[id^="item-"]').forEach(function (n) { g.items.push(n.id); });
      });
      g.route = ms > 0 && isFinite(shown) ? ms + '@' + (shown / 60000 - Math.floor(ms / 60000)) : '0';
      if (g.log) g.route += 'l';
      if (g.items.length) g.route += ':' + g.items.map(function (id) { return id.slice(5); }).join(',');
      return g;
    });
    var mounted = new Map(groups.map(function (g) { return [g.id, g.nodes]; }));
    var routes = stubIDs(fold, 'data-routes'), parts = foldParts(fold), i = 0, part, lastLog;
    var members = stubIDs(fold).map(function (id, index) {
      if (parts[i] && parts[i][0] === id) part = parts[i++];
      var route = routes[index] || '0', fields = route.split(':'), log = fields[0].endsWith('l');
      var at = fields[0].replace(/l$/, '').split('@'), ms = +at[0], offset = +at[1] || 0;
      var stamp = ms > 0 ? new Date(ms + offset * 60000).toISOString().slice(0, 16).replace('T', ' ') : '';
      var items = fields[1] ? fields[1].split(',').map(function (v) { return 'item-' + v; }) : [];
      var g = { id: id, route: route, at: ms, stamp: stamp, clock: stamp.slice(11), log: log,
        items: items, part: part, nodes: mounted.get(id) || [] };
      if (log) lastLog = g;
      if (part && part[1] === id) part = null;
      return g;
    });
    if (lastLog) lastLog.preview = fold.getAttribute('data-preview');
    else if (members.length === 1) members[0].preview = fold.getAttribute('data-preview');
    return members;
  }
  function logPreview(log) {
    if (!log) return '';
    if (log.preview) return log.preview;
    var node = log.nodes.length && log.nodes[0];
    if (!node) return '';
    var text = node.querySelector('.entry-text');
    if (text) return rangeText(text);
    return node.getAttribute('data-fold-preview') || '';
  }
  function writeStub(fold, members, from, to) {
    var parts = [], current, items = [], logs = members.filter(function (m) { return m.log; });
    var singleSys = members.length === 1 && !logs.length && /^e[1-9][0-9]*$/.test(members[0].id);
    members.forEach(function (m) {
      if (m.part && current !== m.part) parts.push([m.id, m.id]);
      if (m.part) parts[parts.length - 1][1] = m.id;
      current = m.part;
      items.push.apply(items, m.items);
    });
    fold.setAttribute('data-stub', '1');
    fold.setAttribute('data-first', members[0].id);
    fold.setAttribute('data-last', members[members.length - 1].id);
    fold.setAttribute('data-count', members.length);
    fold.setAttribute('data-log-count', logs.length);
    fold.setAttribute('data-from', from);
    fold.setAttribute('data-to', to);
    fold.setAttribute('data-preview', logs.length ? logPreview(logs[logs.length - 1]) : singleSys ? logPreview(members[0]) : '');
    fold.setAttribute('data-items', items.join(' '));
    fold.setAttribute('data-entries', members.map(function (m) { return m.id; }).join(' '));
    fold.setAttribute('data-routes', members.map(function (m) { return m.route; }).join(' '));
    fold.setAttribute('data-segments', parts.map(function (p) { return p.join(':'); }).join(' '));
  }
  // Lightweight member descriptor for rangeLabel on eager folds: skips
  // Date.parse, item-id queries, and route encoding, reading entryTime only
  // for first and last.
  function foldLabelMembers(fold) {
    var groups = entryGroups(rangeEntries(fold));
    if (!groups.length) return groups;
    for (var i = 0; i < groups.length; i++) groups[i].log = groups[i].nodes[0].matches('.agent');
    var first = groups[0], firstTime = entryTime(first.nodes[0]);
    first.at = firstTime.at; first.stamp = firstTime.stamp; first.clock = firstTime.clock;
    var tail = groups[groups.length - 1];
    if (tail !== first && tail.nodes.length === 1) {
      var lastTime = entryTime(tail.nodes[0]);
      tail.at = lastTime.at; tail.stamp = lastTime.stamp; tail.clock = lastTime.clock;
    }
    return groups;
  }
  // Rebuild the same count, hover, preview and system toggle as node-fold.
  function rangeLabel(fold, from, to, members) {
    var head = Array.from(fold.children).find(function (n) { return n.matches('summary'); }), T = window.wsT;
    var label = head && head.querySelector('.lbl'), range = from === to ? from : from + '–' + to;
    members = members || (isStub(fold) ? foldMembers(fold) : foldLabelMembers(fold));
    // The label counts events, as the server does. The range's end and the
    // system toggle read every mounted sibling; an unmounted stub member is
    // its own only sibling.
    var n = members.filter(function (m) { return /^e[1-9][0-9]*$/.test(m.id); }).length;
    var logs = members.filter(function (m) { return m.log; });
    var singleSys = fold.matches('.wb-lfold') && members.length === 1 && n === 1 && !logs.length;
    var siblings = members.reduce(function (sum, m) { return sum + (m.nodes.length || 1); }, 0);
    var first = members[0], tail = members[members.length - 1];
    var last = tail && tail.nodes.length > 1 ? entryTime(tail.nodes[tail.nodes.length - 1]) : tail;
    if (label) {
      var rangeNode = fold.ownerDocument.createElement('span');
      rangeNode.className = 'wb-range-at';
      if (first && isFinite(first.at) && first.at > 0 && isFinite(last.at) && last.at > 0 && first.stamp && last.stamp) {
        rangeNode.setAttribute('data-from-at', first.at);
        rangeNode.setAttribute('data-to-at', last.at);
        rangeNode.title = first.stamp + ' – ' + (first.stamp.slice(0, 10) === last.stamp.slice(0, 10) ? last.stamp.slice(11) : last.stamp);
        if (T && window.wbAgoText) {
          var now = Date.now(), a = window.wbAgoText(first.at, now), b = window.wbAgoText(last.at, now);
          range = a === b ? a : a + '–' + b;
        }
      }
      rangeNode.textContent = range;
      label.textContent = singleSys ? '' : (T ? T('js.wb.fold.count', n, '') : n + ' · ');
      label.appendChild(rangeNode);
    }
    if (!fold.matches('.wb-lfold')) return;
    var pv = head && head.querySelector('.wb-fpv'), tools = Array.from(fold.children).find(function (c) { return c.matches('.wb-ftools'); });
    if (pv) {
      if (logs.length) {
        pv.textContent = logPreview(logs[logs.length - 1]) || '…';
        pv.classList.toggle('wb-fpv-none', false);
      } else if (singleSys) {
        var preview = logPreview(members[0]);
        pv.textContent = preview || (T ? T('js.wb.fold.empty') : '');
        pv.classList.toggle('wb-fpv-none', !preview);
      } else {
        pv.textContent = T ? T('js.wb.fold.empty') : '';
        pv.classList.toggle('wb-fpv-none', true);
      }
    }
    if (!logs.length || logs.length === siblings) { if (tools) tools.remove(); return; }
    if (!tools) {
      tools = fold.ownerDocument.createElement('div'); tools.className = 'wb-ftools';
      tools.innerHTML = '<button type="button" class="wb-fsys" aria-expanded="false"></button>';
      fold.insertBefore(tools, head.nextElementSibling);
    }
    if (window.wbFold) window.wbFold.sys(fold, fold.classList.contains('wb-show-sys'));
  }
  // A log row's preview text, as stream_render.go foldText derives it.
  function rangeText(text) {
    var copy = text.cloneNode(true);
    copy.querySelectorAll('.entry-at, .sep, .ptag, .entry-imported').forEach(function (n) { n.remove(); });
    var s = Array.from((copy.textContent || '').replace(/\s+/g, ' ').trim());
    return s.length > 120 ? s.slice(0, 120).join('') + '…' : s.join('');
  }
  // Merge two adjacent system rows a (older) and b (newer) across gap or SSR
  // seams, as the server's appendTimelineRow does: b must carry no owner
  // input, neither row may be held, and combined members stay <= 200. The
  // surviving node keeps its fold's open state; the other is detached.
  function rangeMerge(a, b, keepNewer) {
    if (!a || !b) return false;
    var fa = rangeSystem(a), fb = rangeSystem(b);
    if (!fa || !fb || b.firstElementChild !== fb) return false;
    if (a.hasAttribute('data-wb-held') || b.hasAttribute('data-wb-held')) return false;
    var count = (+a.getAttribute('data-count') || 1) + (+b.getAttribute('data-count') || 1);
    // Preserve separately expandable rows when a join would exceed one fold's
    // resident member budget (enforced unconditionally for eager and stub).
    if (count > 200) return false;
    var stub = isStub(fa) || isStub(fb);
    var members = foldMembers(fa).concat(foldMembers(fb));
    if (members.length > 200) return false;
    var keep = keepNewer ? b : a, fold = keepNewer ? fb : fa, open = fa.open || fb.open;
    if (fold.matches('.wb-lfold') && (fa.classList.contains('wb-show-sys') || fb.classList.contains('wb-show-sys'))) fold.classList.add('wb-show-sys');
    var from = a.getAttribute('data-from') || '', to = b.getAttribute('data-to') || '';
    if (stub) cancelFold(keepNewer ? fa : fb);
    var moved = rangeEntries(keepNewer ? fa : fb);
    if (keepNewer) {
      var first = rangeEntries(fb)[0] || null;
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
    if (stub) writeStub(fold, members, from, to);
    rangeLabel(fold, from, to, members);
    (keepNewer ? a : b).remove();
    if (stub && open && fold.isConnected) expandFold(fold);
    return true;
  }
