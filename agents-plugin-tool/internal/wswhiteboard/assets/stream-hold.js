// Connected history rows retained while a fullscreen target is confirmed.
  var heldRows = new Map(), holdSequence = 0;
  function foldProtected(node) {
    var selector = '.entry-panel[data-max], [data-has-panel-max], [data-wb-held]';
    if (node.matches(selector) || node.querySelector(selector)) return true;
    var viewer = window.WsWhiteboardViewer, source = viewer && viewer.diagramSource && viewer.diagramSource();
    return !!(source && node.contains(source));
  }
  function heldCopy(row, h) {
    h = h || row.closest('.wb-history');
    var found = null;
    heldRows.forEach(function (record, held) {
      if (!held.isConnected) { heldRows.delete(held); return; }
      if (found || held.closest('.wb-history') !== h) return;
      var key = held.getAttribute('data-row'), entries = new Set(rowEntryIDs(row));
      if ((key && key === row.getAttribute('data-row')) || record.entries.some(function (id) {
        return entries.has(id) || !!row.querySelector('[id="' + id + '"]');
      })) found = held;
    });
    return found;
  }
  function releaseRow(row) {
    heldRows.delete(row);
    row.removeAttribute('data-wb-held');
    loadedRows.add(row);
  }
  function arriveRow(copy, row) {
    var record = heldRows.get(row);
    if (!record) return;
    if (record.arrive && record.arrive(copy) === true) {
      copy.remove();
      releaseRow(row);
      return;
    }
    // A rejected graft still confirms authoritative content. Install it at
    // the retained row's position, including copies arriving from inert gaps.
    var h = row.closest('.wb-history');
    row.replaceWith(copy);
    if (h) admitted(h);
    releaseRow(row);
    releaseRow(copy);
  }
  function holdRow(row, opts) {
    if (!row || !row.isConnected || !row.matches('.timeline-row') || !row.parentElement.matches('.history-live')) return false;
    if (heldRows.has(row)) return true;
    heldRows.set(row, { arrive: opts && opts.arrive, entries: rowEntryIDs(row) });
    row.setAttribute('data-wb-held', String(++holdSequence));
    loadedRows.delete(row);
    var h = row.closest('.wb-history'), copy = Array.from(row.parentElement.children).find(function (n) {
      return n !== row && n.matches('.timeline-row') && heldCopy(n, h) === row;
    });
    if (copy) { arriveRow(copy, row); return false; }
    gaps(h).some(function (gap) {
      copy = Array.from(payload(gap).children).find(function (n) { return heldCopy(n, h) === row; });
      if (!copy) return false;
      arriveRow(copy, row);
      refresh(gap);
      return true;
    });
    return !copy;
  }
  function targetOutcome(id) {
    var list = targets.get(id);
    if (!list || !list.length) return null;
    list.forEach(function (t) { t.claimed = true; });
    return Promise.all(list.map(function (t) {
      return t.promise.then(function (found) {
        if (t.unknown || t.epoch !== historyEpoch || t.failures !== fetchFailures) return 'unknown';
        return found ? 'found' : 'absent';
      }, function () { return 'unknown'; });
    })).then(function (outcomes) {
      return outcomes.indexOf('found') >= 0 ? 'found' : outcomes.indexOf('unknown') >= 0 ? 'unknown' : 'absent';
    });
  }

  // Only scalar HTML survives a swap. Keep a topic's entries together for
  // ledger pressure, but index by member so a different page cut can reuse
  // the same bodies. A changed topic or board never shares cached members.
  var foldCache = rowLedger ? rowLedger.createByteCache('whiteboard', {
    name: 'whiteboard-fold-html', maxBytes: 8 << 20
  }) : new Map();
  function foldBinding(topic) {
    var root = document.documentElement;
    return JSON.stringify([rangeBoard(), topic.getAttribute('data-topic'), topic.getAttribute('data-th'),
      historyStamp(), root.getAttribute('lang'), root.getAttribute('data-theme')]);
  }
  function cacheFold(topic, members, groups) {
    var name = topic.getAttribute('data-topic'), binding = foldBinding(topic), cache = foldCache.get(name);
    if (!cache || cache.binding !== binding) cache = { binding: binding, entries: new Map(), bytes: 0 };
    var entries = cache.entries;
    function drop(id) {
      cache.bytes -= entries.get(id).bytes;
      entries.delete(id);
    }
    groups.forEach(function (g, i) {
      var html = g.nodes.map(function (node) { return node.outerHTML; }).join('');
      var route = members[i].route, bytes = (html.length + route.length + g.id.length) * 2;
      if (entries.has(g.id)) drop(g.id);
      entries.set(g.id, { route: route, html: html, bytes: bytes });
      cache.bytes += bytes;
      while (entries.size > 1600 || cache.bytes > (2 << 20)) drop(entries.keys().next().value);
    });
    if (!rowLedger && !foldCache.has(name) && foldCache.size >= 4) foldCache.delete(foldCache.keys().next().value);
    foldCache.set(name, cache, { bytes: cache.bytes + binding.length * 2 });
    if (rowLedger && foldCache.size() > 32) foldCache.delete(foldCache.keys()[0]);
  }
  // A part owns a contiguous slice of exact IDs, including any CreatedRows
  // siblings. It is installed as a unit, in order among existing eager parts.
  function missingParts(fold) {
    var parts = [], part;
    foldMembers(fold).forEach(function (m) {
      if (!m.part || m.nodes.length) return;
      if (part !== m.part) { parts.push([]); part = m.part; }
      parts[parts.length - 1].push(m);
    });
    return parts;
  }
  function mountPart(fold, members, html, topic) {
    var tpl = document.createElement('template');
    tpl.innerHTML = html;
    var nodes = Array.from(tpl.content.children);
    if (!nodes.every(function (node) { return node.matches('.wb-entry[data-entry]'); })) return false;
    var groups = entryGroups(nodes);
    if (groups.length !== members.length || groups.some(function (g, i) {
      return g.id !== members[i].id || g.nodes[0].id !== g.id;
    })) return false;
    var ids = stubIDs(fold), at = ids.indexOf(members[0].id);
    var before = rangeEntries(fold).find(function (n) { return ids.indexOf(n.getAttribute('data-entry')) > at; });
    if (topic) cacheFold(topic, members, groups);
    nodes.forEach(function (n) { fold.insertBefore(n, before || null); });
    // A cut may have removed the log or single system event the server supplied a preview for.
    if (!fold.getAttribute('data-preview') && (+fold.getAttribute('data-log-count') || (+fold.getAttribute('data-count') || 0) === 1)) {
      var all = foldMembers(fold), logs = all.filter(function (m) { return m.log; });
      var singleSys = all.length === 1 && !logs.length && /^e[1-9][0-9]*$/.test(all[0].id);
      if (logs.length || singleSys) {
        var preview = logs.length ? logPreview(logs[logs.length - 1]) : logPreview(all[0]);
        if (preview) {
          fold.setAttribute('data-preview', preview);
          var pv = fold.querySelector('.wb-fpv');
          if (pv) {
            pv.textContent = preview;
            pv.classList.remove('wb-fpv-none');
          }
        }
      }
    }
    return true;
  }
  function restoreFold(fold) {
    if (!isStub(fold)) return true;
    var topic = fold.closest('.topic'), cache = topic && foldCache.get(topic.getAttribute('data-topic'));
    var parts = missingParts(fold);
    if (!parts.length) return true;
    if (!cache || cache.binding !== foldBinding(topic)) return false;
    return parts.every(function (members) {
      var records = members.map(function (m) { return cache.entries.get(m.id); });
      return records.every(function (r, i) { return r && r.route === members[i].route; }) &&
        mountPart(fold, members, records.map(function (r) { return r.html; }).join(''));
    });
  }
  function foldStatus(fold, state) {
    var status = fold.querySelector('.wb-fold-status');
    if (status) status.remove();
    if (!state) return;
    var failed = state === 'error', T = window.wsT;
    status = document.createElement(failed ? 'button' : 'div');
    status.className = 'wb-fold-status' + (failed ? ' wb-fold-retry' : '');
    if (failed) {
      status.type = 'button';
      status.textContent = T ? T('js.audit.err.retry') : 'Retry';
    } else {
      status.setAttribute('role', 'status');
      status.textContent = T ? T('js.loading') : 'Loading…';
    }
    fold.appendChild(status);
  }
  function cancelFold(fold) {
    var flight = rangeFlights.get(fold);
    if (flight) flight.cancel();
  }
  // One queued task per disclosure. Cancellation releases its node and
  // waiter immediately, but the transport keeps its slot until it settles.
  var foldQueue = new Set(), foldRunning = 0;
  function pumpFolds() {
    while (foldRunning < 3 && foldQueue.size) {
      var flight = foldQueue.values().next().value;
      foldQueue.delete(flight);
      flight.run();
    }
  }
  function releaseFoldSlot() { foldRunning--; pumpFolds(); }
  function expandFold(fold, valid, retry) {
    if (!isStub(fold)) return Promise.resolve(true);
    var h = fold.closest('.wb-history'), topic = fold.closest('.topic'), name = topic && topic.getAttribute('data-topic');
    if (!h || !name || !fold.isConnected || valid && !valid()) return Promise.resolve(false);
    var binding = foldBinding(topic), flight = rangeFlights.get(fold);
    if (flight && !flight.current()) { flight.cancel(); flight = null; }
    if (flight) { flight.gates.add(valid); return flight.done; }
    if (!retry && fold.querySelector('.wb-fold-retry')) return Promise.resolve(false);
    var row = fold.closest('.timeline-row'), owner = h._wbRollingOwner;
    function changed() {
      var rec = rollingHosts.get(h);
      if (rec) rec.dirty.add(row);
      admitted(h, true);
    }
    var count = fold.children.length;
    var restored = restoreFold(fold);
    if (fold.children.length !== count) changed();
    if (restored) {
      foldStatus(fold);
      return Promise.resolve(true);
    }
    flight = { gates: new Set([valid]), current: current, cancel: function () { finish(false); }, run: run };
    flight.done = new Promise(function (resolve) { flight.resolve = resolve; });
    startFlight(h, fold, flight);
    foldStatus(fold, 'loading');
    function placed() {
      return rangeFlights.get(fold) === flight && fold.isConnected && h._wbRollingOwner === owner &&
        fold.closest('.wb-history') === h && fold.closest('.topic') === topic && fold.closest('.timeline-row') === row &&
        isStub(fold);
    }
    function current() { return placed() && binding === foldBinding(topic); }
    // Only the topic hash or image stamp moved under a fold the reader still
    // has open. No toggle will ask again, so that flight ends in a retry.
    function outdated() {
      if (!fold.open || !placed()) return false;
      var was = JSON.parse(binding), now = JSON.parse(foldBinding(topic));
      return [0, 1, 4, 5].every(function (i) { return was[i] === now[i]; }) && (was[2] !== now[2] || was[3] !== now[3]);
    }
    function wanted() { return current() && Array.from(flight.gates).some(function (gate) { return !gate || gate(); }); }
    function finish(ok, error) {
      foldQueue.delete(flight);
      if (!endFlight(h, fold, flight)) return;
      foldStatus(fold, error ? 'error' : '');
      flight.resolve(ok);
    }
    function drop() { finish(false, outdated()); }
    function failure() { finish(false, wanted() || outdated()); }
    function run() {
      if (!wanted()) { drop(); return; }
      var members = missingParts(fold)[0];
      if (!members) { finish(true); return; }
      var first = members[0].id, last = members[members.length - 1].id;
      var query = 'name=' + encodeURIComponent(name) + '&fold=' + first + '&through=' + last +
        '&before=' + (+last.slice(1) + 1) + '&limit=200';
      foldRunning++;
      var read = flightRead(flight, query, owner + '\n' + binding);
      flight.transport.then(releaseFoldSlot);
      read.then(function (res) {
        if (!wanted()) { drop(); return; }
        var live = document.documentElement.getAttribute('data-board-incarnation') || '';
        if (!res || res.topic !== name || res.incarnation !== live || !res.fold ||
            res.fold.first !== first || res.fold.last !== last || res.first_seq !== +first.slice(1) ||
            res.last_seq !== +last.slice(1) || typeof res.rows_html !== 'string') { failure(); return; }
        // A seam may have gained another segment while this one was pending.
        var part = missingParts(fold).find(function (p) { return p[0].id === first; });
        if (!part || part.length !== members.length || !part.every(function (m, i) {
          return m.id === members[i].id && m.route === members[i].route;
        }) || !mountPart(fold, part, res.rows_html, topic)) { failure(); return; }
        changed();
        if (!missingParts(fold).length) finish(true);
        else { foldQueue.add(flight); pumpFolds(); }
      }).catch(failure);
    }
    foldQueue.add(flight);
    pumpFolds();
    return flight.done;
  }
  document.addEventListener('toggle', function (e) {
    var d = e.target;
    if (!d.matches || !d.matches('details.wb-lfold[data-stub="1"]')) return;
    if (d.open) expandFold(d);
    else { cancelFold(d); foldStatus(d); }
  }, true);
  document.addEventListener('click', function (e) {
    var retry = e.target.closest && e.target.closest('.wb-fold-retry');
    if (retry) expandFold(retry.closest('details.wb-lfold'), null, true);
  });
