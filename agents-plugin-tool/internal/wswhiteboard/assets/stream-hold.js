// Connected history rows retained while a fullscreen target is confirmed.
  var heldRows = new Map(), holdSequence = 0;
  function foldProtected(node) {
    var selector = 'details.entry-panel[data-max], [data-has-panel-max], [data-wb-held]';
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
      var key = held.getAttribute('data-row');
      if ((key && key === row.getAttribute('data-row')) || record.entries.some(function (id) {
        return !!row.querySelector('[id="' + id + '"]');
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
    heldRows.set(row, { arrive: opts && opts.arrive, entries: Array.from(row.querySelectorAll('.wb-entry[id]')).map(function (n) { return n.id; }) });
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
        if (t.epoch !== historyEpoch || t.failures !== fetchFailures) return 'unknown';
        return found ? 'found' : 'absent';
      }, function () { return 'unknown'; });
    })).then(function (outcomes) {
      return outcomes.indexOf('found') >= 0 ? 'found' : outcomes.indexOf('unknown') >= 0 ? 'unknown' : 'absent';
    });
  }
