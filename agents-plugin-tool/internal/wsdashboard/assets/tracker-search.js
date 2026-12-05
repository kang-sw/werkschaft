  // One palette: five result slots (board, files, content, tracker, tracker
  // content), with an optional host-owned answer column. The host
  // supplies the board rows and their picker (O.searchRows, O.searchPick) and
  // the file hooks (O.fileFind, O.fileSearch, O.fileList, O.filePreview,
  // O.fileOpen), so the renderer never reaches a page's file routes itself.
  // Every query is a generation: a keystroke aborts every request in flight,
  // and a batch from an older generation is dropped. Local slots answer at
  // once; files, content, and tracker content wait out QDEBOUNCE, and their
  // previous rows stay, dimmed, until the new generation's first batch.
  var QSLOTS = ['board', 'files', 'content', 'tracker', 'tnote'], QASYNC = ['files', 'content', 'tnote'];
  // the Tab order of each layout step: medium runs the name column, then the text column
  var QORDER = { narrow: ['all'].concat(QSLOTS), medium: ['board', 'files', 'tracker', 'content', 'tnote'], wide: QSLOTS };
  // QMAX caps the rows a slot draws and navigates; QTNOTE_CAP the tracker content hits per store
  var QDEBOUNCE = 80, QMAX = 100, QTNOTE_CAP = 8;
  function qSlot0() { return { rows: [], state: 'idle', stale: false, more: false, err: '', ms: 0, t0: 0, wait: 0 }; }
  // cur is a result slot or the narrow layout's 'all' tab. Selection is a
  // row key so async batches cannot move an explicitly armed result.
  var qs = { open: false, back: null, rows: [], q: '', gen: 0, timer: 0, ctl: [], step: 'narrow', cur: 'all', sel: {}, path: null, S: {} };
  QSLOTS.forEach(function (k) { qs.S[k] = qSlot0(); });
  // Fuzzy subsequence score. Try each first match so a scattered early match
  // cannot hide a compact later one. Long prose needs a reasonably dense span.
  function qScore(text, query, prose) {
    var s = String(text || '').toLowerCase(), q = query.toLowerCase(), best = null;
    if (!q) return { score: 0, start: 0, end: 0 };
    for (var start = s.indexOf(q[0]); start >= 0; start = s.indexOf(q[0], start + 1)) {
      var pos = start, score = 10 - start * 0.05, run = 1, ok = true;
      for (var i = 1; i < q.length; i++) {
        var next = s.indexOf(q[i], pos + 1);
        if (next < 0) { ok = false; break; }
        if (next === pos + 1) { run++; score += 10 + run * 4; }
        else { run = 1; score += 10 - (next - pos - 1) * 2; }
        pos = next;
      }
      if (ok && (!prose || pos - start + 1 <= Math.max(24, q.length * 6)) && (!best || score > best.score)) best = { score: score, start: start, end: pos + 1 };
    }
    return best;
  }
  // The layout step follows the palette's own width, not the viewport's.
  function qStepOf(w) { return w < 600 ? 'narrow' : w < 1000 ? 'medium' : 'wide'; }
  // The board slot: (n) is exactly item n, one hit; a bare number matches item ids, prefix
  // matches first; other text matches topics, bodies, items, answers and entries. With no query it
  // lists topics, then items, newest first.
  function qBoard(rows, t) {
    var ex = /^\((\d+)\)$/.exec(t), hits = [];
    var items = rows.filter(function (x) { return x.kind === 'board-item'; });
    if (ex) return items.filter(function (x) { return x.id === ex[1]; }).slice(0, 1);
    if (/^\d+$/.test(t)) {
      items.forEach(function (x) { var m = qScore(x.id, t); if (m) hits.push({ row: x, pre: x.id.indexOf(t) === 0, score: m.score }); });
      hits.sort(function (a, b) { return (b.pre - a.pre) || b.score - a.score || Number(a.row.id) - Number(b.row.id); });
      return hits.map(function (x) { return x.row; });
    }
    rows.forEach(function (x, i) {
      if (!x.group || (!t && x.group !== 1 && x.group !== 3)) return;
      var m = qScore(x.text || x.title, t, x.group === 2 || x.group === 4 || x.group === 5);
      if (m) hits.push({ row: x, score: m.score, order: i });
    });
    hits.sort(function (a, b) {
      return (t ? b.score - a.score || a.row.group - b.row.group : a.row.group - b.row.group || (b.row.at || 0) - (a.row.at || 0)) || a.order - b.order;
    });
    return hits.map(function (x) { return x.row; });
  }
  // The tracker slot: a fuzzy title or alias match over the loaded store views, with no
  // search grammar (the tracker content slot sends that); with no query, the items in
  // progress.
  function qTracker(t) {
    var hits = [];
    order.forEach(function (n) {
      var V = vss[n];
      if (!V) return;
      V.itemOrder.forEach(function (id) {
        var it = V.items[id];
        if (!it || it.hidden) return;
        var m = t ? qScore(it.title, t) : it.status === 'doing' ? { score: 0 } : null, a = t && it.alias ? qScore(it.alias, t) : null;
        if (a && (!m || a.score > m.score)) m = a;
        if (m) hits.push({ row: { store: n, item: id, title: it.title, alias: it.alias, st: it.kind === 'topic' ? 'topic' : it.status, key: n + '/' + id }, score: m.score, order: hits.length });
      });
    });
    hits.sort(function (a, b) { return b.score - a.score || a.order - b.order; });
    return hits.map(function (x) { return x.row; });
  }
  function qKeyOf(k, r) {
    if (k === 'board') return r.kind + ':' + (r.entry ? r.topic + ':' + r.entry : r.id || r.topic || r.title);
    return r.key;
  }
  // qView lists one slot's rows or each slot's top three in the 'all' tab.
  function qView(v) {
    var out = [];
    (v === 'all' ? QSLOTS : [v]).forEach(function (k) {
      qs.S[k].rows.slice(0, v === 'all' ? 3 : QMAX).forEach(function (r) { out.push({ slot: k, row: r, key: k + '|' + qKeyOf(k, r) }); });
    });
    return out;
  }
  // Only arrow movement arms a result. Late batches keep that key, never
  // silently select a replacement when the selected row disappeared.
  function qIdx(v) {
    var list = qView(v);
    for (var j = 0; j < list.length; j++) if (list[j].key === qs.sel[v]) return j;
    return -1;
  }
  function qSave() { if (O.searchState) O.searchState.save({ query: qs.q, slot: qs.cur }); }
  function qFixCur() {
    var ord = QORDER[qs.step];
    if (ord.indexOf(qs.cur) < 0) { qs.cur = ord[0]; qs.sel = {}; }
  }
  // qAbsPath mirrors the daemon's root check (fs_routes.go browseRootParam): an absolute
  // POSIX path or a Windows drive path. A network path (//host, \\host), a device
  // namespace (\\?\, \\.\), a Windows device name, ~/, and a relative path are not. The
  // daemon's refusal stays the authority.
  function qAbsPath(t) {
    if (!t || t.indexOf('\u0000') >= 0 || /^[\\/]{2}/.test(t)) return false;
    if (t.charAt(0) === '/') return true;
    if (!/^[A-Za-z]:[\\/]/.test(t)) return false;
    return !t.slice(3).split(/[\\/]/).some(function (e) { return /^(con|prn|aux|nul|com[0-9]|lpt[0-9])\s*([.:].*)?$/i.test(e); });
  }
  // qPathOf: an absolute path typed by a browser on the daemon's machine switches the files
  // slot to path mode, one directory deep: a trailing separator lists that directory, else
  // its parent filtered by the last segment.
  function qPathOf(t) {
    if (!O.fileList || !O.fileLocal || !O.fileLocal() || !qAbsPath(t)) return null;
    var i = Math.max(t.lastIndexOf('/'), t.lastIndexOf('\\'));
    return { dir: t.slice(0, i + 1), leaf: t.slice(i + 1), sep: t.charAt(i) };
  }
  function qPathRows(a, p) {
    var leaf = p.leaf.toLowerCase(), pre = [], fz = [];
    ((a && a.entries) || []).forEach(function (x, i) {
      // a deleted file (gone) has nothing to open; a link is never opened or descended
      if (x.gone || x.link) return;
      var r = { name: x.name, dir: !!x.dir, key: x.name };
      if (x.name.toLowerCase().indexOf(leaf) === 0) pre.push(r);
      else { var m = qScore(x.name, leaf); if (m) fz.push({ row: r, score: m.score, order: i }); }
    });
    fz.sort(function (a, b) { return b.score - a.score || a.order - b.order; });
    return pre.concat(fz.map(function (x) { return x.row; }));
  }
  // qHitRows turns a store search's excerpt hits into tracker content rows: hidden items
  // dropped unless the query asks for them (as the Items panel does), at most QTNOTE_CAP.
  function qHitRows(n, hits, wantHidden) {
    var V = vss[n], rows = [];
    hits.forEach(function (h) {
      var hidden = h.hidden || (V && V.items[h.id] && V.items[h.id].hidden);
      if (hidden && !wantHidden) return;
      rows.push({ store: n, item: h.id, title: h.title, alias: h.alias, st: h.kind === 'topic' ? 'topic' : h.status, field: h.field, comment: h.comment || '', text: h.text || '',
        key: n + '/' + h.id + '/' + (h.comment || h.field) });
    });
    return { rows: rows.slice(0, QTNOTE_CAP), more: rows.length > QTNOTE_CAP };
  }
  function qErrText(err) {
    if (err && (err.text || err.message)) return String(err.text || err.message);
    return err && err.status ? 'HTTP ' + err.status : wsT("js.tk.qs.st.error");
  }
  function qAbort() {
    qs.ctl.forEach(function (c) { c.abort(); });
    qs.ctl = [];
    clearTimeout(qs.timer); qs.timer = 0;
  }
  function qDone(rows) { var s = qSlot0(); s.rows = rows; s.state = 'done'; return s; }
  // qRun starts a generation for the input's text: the local slots answer at
  // once, the async slots after QDEBOUNCE.
  function qRun() {
    var q = $('tkqin').value, t = q.trim(), gen = ++qs.gen, now = Date.now();
    qAbort();
    var wasPath = !!qs.path;
    qs.q = q; qs.sel = {}; qs.path = qPathOf(t);
    // path rows ({name, dir}) and found files ({path}) draw differently: never keep one as the other's stale rows
    if (!!qs.path !== wasPath) qs.S.files = qSlot0();
    qs.S.board = qDone(qBoard(qs.rows, t));
    qs.S.tracker = qDone(qTracker(t));
    var on = { files: !!t && !!(qs.path ? O.fileList : O.fileFind), content: !!t && !qs.path && !!O.fileSearch, tnote: !!t && !!AD.search && order.length > 0 };
    QASYNC.forEach(function (k) {
      var s = qs.S[k];
      if (!on[k]) { qs.S[k] = qSlot0(); return; }
      s.stale = s.rows.length > 0; s.state = 'run'; s.more = false; s.err = ''; s.t0 = now; s.wait = 0;
    });
    if (/^\(\d+\)$/.test(t) && qs.S.board.rows.length) qs.cur = qs.step === 'narrow' ? 'all' : 'board';
    qRender();
    if (on.files || on.content || on.tnote) qs.timer = setTimeout(function () { qs.timer = 0; if (gen === qs.gen) qFetch(gen, t, on); }, QDEBOUNCE);
  }
  // qLocal re-ranks the local slots for the same query, after the host's rows
  // changed (an older board page loaded); the async slots are left as they are.
  function qLocal() {
    var t = $('tkqin').value.trim();
    qs.S.board = qDone(qBoard(qs.rows, t));
    qs.S.tracker = qDone(qTracker(t));
    qs.sel = {};
    qRender();
  }
  function qFetch(gen, t, on) {
    function signal() {
      if (typeof AbortController !== 'function') return undefined;
      var c = new AbortController();
      qs.ctl.push(c);
      return c.signal;
    }
    if (on.files && qs.path) {
      var p = qs.path;
      O.fileList(p.dir, signal()).then(function (a) { qBatch(gen, 'files', qPathRows(a, p), true); }, function (err) { qFail(gen, 'files', qErrText(err)); });
    } else if (on.files) O.fileFind(t, signal()).then(function (a) {
      qBatch(gen, 'files', ((a && a.items) || []).filter(function (x) { return !x.dir; }).map(function (x) { return { path: x.path, key: x.path }; }), true);
    }, function (err) { qFail(gen, 'files', qErrText(err)); });
    if (on.content) O.fileSearch(t, signal()).then(function (a) {
      var rows = [];
      ((a && a.files) || []).forEach(function (f) {
        (f.matches || []).forEach(function (m) { rows.push({ path: f.path, line: m.line, pre: m.pre || '', hit: m.hit || '', post: m.post || '', key: f.path + ':' + m.line }); });
      });
      qBatch(gen, 'content', rows, true, !!(a && a.more));
    }, function (err) { qFail(gen, 'content', qErrText(err)); });
    if (on.tnote) {
      // every registered store, loaded or not, one request each; a 400 is the grammar's
      // refusal, the same for every store, and puts only this slot in its error state
      var wantHidden = /(^|\s)status:hidden(\s|$)/i.test(t), ids = order.slice();
      qs.S.tnote.wait = ids.length;
      ids.forEach(function (n) {
        AD.search(n, t, function (res) {
          var s = qs.S.tnote;
          if (gen !== qs.gen || !qs.open || s.state === 'err') return;
          if (!res.ok && res.status === 400) { qFail(gen, 'tnote', res.error); return; }
          s.wait--;
          var hr = res.ok ? qHitRows(n, res.hits || [], wantHidden) : { rows: [], more: false };
          qBatch(gen, 'tnote', hr.rows, s.wait <= 0, hr.more);
        }, { excerpts: true, signal: signal() });
      });
    }
  }
  function qBatch(gen, k, rows, done, more) {
    if (gen !== qs.gen || !qs.open) return;
    var s = qs.S[k];
    if (s.stale) { s.rows = []; s.stale = false; }
    s.rows = s.rows.concat(rows);
    if (more) s.more = true;
    if (done) { s.state = 'done'; s.ms = Date.now() - s.t0; }
    qRender();
  }
  function qFail(gen, k, msg) {
    if (gen !== qs.gen || !qs.open) return;
    var s = qs.S[k];
    s.rows = []; s.stale = false; s.state = 'err'; s.err = msg;
    qRender();
  }

  function qLabel(k) {
    return k === 'board' ? wsT("js.tk.qs.slot.board") : k === 'files' ? wsT("js.tk.qs.slot.files") : k === 'content' ? wsT("js.tk.qs.slot.content") :
      k === 'tracker' ? wsT("js.tk.qs.tracker") : k === 'tnote' ? wsT("js.tk.qs.slot.tnote") : wsT("js.tk.qs.all");
  }
  function qState(k) {
    var s = qs.S[k];
    if (k === 'content' && qs.path) return wsT("js.tk.qs.st.path");
    if (s.state === 'idle') return wsT("js.tk.qs.st.idle");
    if (s.state === 'run') return wsT("js.tk.qs.st.run", s.stale ? '…' : String(s.rows.length));
    if (s.state === 'err') return wsT("js.tk.qs.st.error");
    if (!s.rows.length) return wsT("js.tk.qs.st.none");
    return s.more ? wsT("js.tk.qs.st.cap", String(s.rows.length)) : wsT("js.tk.qs.st.done", String(s.rows.length), (s.ms / 1000).toFixed(1));
  }
  function qExcerpt(text, query) {
    var m = qScore(text, query.trim(), true), start = m ? Math.max(0, m.start - 35) : 0;
    return (start ? '…' : '') + text.slice(start, start + 150) + (text.length > start + 150 ? '…' : '');
  }
  function qSplit(p) { var i = p.lastIndexOf('/'); return { dir: p.slice(0, i + 1), name: p.slice(i + 1) }; }
  function qRowHtml(k, r) {
    var q = qs.q.trim();
    if (k === 'board') return '<span class="tk-qid">' + esc(r.id ? '(' + r.id + ')' : '#') + '</span><span class="qboard"><b>' + esc(r.group === 2 || r.group === 4 || r.group === 5 ? qExcerpt(r.title, q) : r.title) + '</b><span class="muted">' + esc(r.hint || '') + '</span></span><span class="grow"></span>' +
      (/^\(\d+\)$/.test(q) ? '<span class="qk tk-qexact">' + wsT("js.tk.qs.exact") + '</span>' : '');
    if (k === 'tracker') return '<span class="sti">' + SI.svg(r.st) + '</span><span class="qt">' + esc(r.title) + '</span><span class="grow"></span><code class="al">' + esc(r.alias) + '</code><span class="qk">' + esc(r.store) + '</span>';
    if (k === 'files' && qs.path) return '<svg class="i"><use href="#tki-' + (r.dir ? 'folder' : 'doc') + '"/></svg><span class="qt">' + esc(r.name + (r.dir ? qs.path.sep : '')) + '</span>';
    if (k === 'files') { var p = qSplit(r.path); return '<svg class="i"><use href="#tki-doc"/></svg><span class="qt">' + esc(p.name) + '</span><span class="muted">' + esc(p.dir) + '</span>'; }
    if (k === 'content') return '<span class="muted">' + esc(r.path + ':' + r.line) + '</span><code class="tk-qcode">' + esc(r.pre) + '<mark>' + esc(r.hit) + '</mark>' + esc(r.post) + '</code>';
    var f = r.field === 'comment' ? wsT("js.tk.qs.comment") : r.field === 'body' ? wsT("js.tk.qs.body") : '';
    return '<span class="tk-qline"><span class="sti">' + SI.svg(r.st) + '</span><span class="qt">' + esc(r.title) + '</span><span class="muted">' + esc((f ? f + ' · ' : '') + r.alias + ' · ' + r.store) + '</span></span>' +
      (r.text ? '<span class="muted tk-qx">' + esc(r.text) + '</span>' : '');
  }
  function qOpt(k, r, i, on) {
    return '<li class="qopt' + (k === 'content' || k === 'tnote' ? ' tk-qtall' : '') + (on ? ' on' : '') + '" role="option" id="tkqopt-' + k + '-' + i + '" aria-selected="' + on + '"' + attr('qs', k) + attr('qi', i) + '>' + qRowHtml(k, r) + '</li>';
  }
  // qList draws slot k's rows, at most max; sel is the index of the selected row, or -1.
  function qList(k, max, sel) {
    var s = qs.S[k], h = '';
    if (s.state === 'err') h = '<li class="qnone tk-qerr" role="presentation">' + esc(k === 'files' ? wsT("js.tk.qs.listfail", s.err) : s.err) + '</li>';
    else if (!s.rows.length) h = s.state === 'run' ? '<li class="tk-qskel" role="presentation"></li>' : s.state === 'done' ? '<li class="qnone" role="presentation">' + wsT("js.tk.qs.none") + '</li>' : '';
    else {
      s.rows.slice(0, max).forEach(function (r, i) { h += qOpt(k, r, i, i === sel); });
      if (s.rows.length > max) h += '<li class="tk-qmore" role="presentation">' + wsT("js.tk.qs.more", String(s.rows.length - max)) + '</li>';
    }
    return '<ul role="group" aria-label="' + esc(qLabel(k)) + '"' + (s.stale ? ' class="tk-qstale"' : '') + '>' + h + '</ul>';
  }
  function qHead(k, focus) {
    var s = qs.S[k];
    return '<div class="tk-qsh' + (focus ? ' tk-qcur' : '') + '"' + attr('qslot', k) + '><span>' + esc(qLabel(k)) + '</span><kbd>Alt+' + (QSLOTS.indexOf(k) + 1) + '</kbd><span class="tk-qst">' +
      (s.state === 'run' ? '<span class="tk-qspin"></span>' : '') + esc(qState(k)) + '</span></div>';
  }
  function qEmpty(k) { var s = qs.S[k]; return !s.rows.length && s.state !== 'run' && s.state !== 'err'; }
  function qRender() {
    if (!qs.open) return;
    qFixCur();
    qSave();
    var d = $('tkqpop'), list = $('tkqlist'), st = qs.step, v = qs.cur, h = '', keep = {};
    var si = qIdx(qs.cur), selE = qView(qs.cur)[si];
    function on(k, i) { return !!selE && selE.slot === k && selE.row === qs.S[k].rows[i]; }
    function rows(k, max) { var i = -1; for (var j = 0; j < Math.min(max, qs.S[k].rows.length); j++) if (on(k, j)) i = j; return qList(k, max, i); }
    d.setAttribute('data-step', st);
    $('tkqtabs').hidden = st !== 'narrow';
    if (st === 'narrow') $('tkqtabs').innerHTML = QORDER.narrow.map(function (k) {
      var s = qs.S[k], a = k === v, n = k === 'all' || s.state === 'idle' || s.state === 'err' ? '' : s.stale ? '…' : s.rows.length + (s.more ? '+' : '');
      return '<span class="tk-qtab' + (a ? ' on' : '') + (k !== 'all' && qEmpty(k) && s.state === 'done' ? ' tk-qzero' : '') + '" role="tab" aria-selected="' + a + '"' + attr('qslot', k) + '>' + esc(qLabel(k)) +
        (s && s.state === 'run' ? '<span class="tk-qspin"></span>' : '') + (n !== '' ? '<span class="tk-qcnt">' + n + '</span>' : '') + '</span>';
    }).join('');
    if (st === 'narrow' && v === 'all') {
      var shown = 0, busy = false;
      QSLOTS.forEach(function (k) {
        var s = qs.S[k];
        if (s.state === 'run') busy = true;
        if (qEmpty(k)) return;
        shown++;
        h += '<div class="tk-qsec">' + qHead(k, false) + rows(k, 3) + '</div>';
      });
      if (!shown && !busy) h = '<p class="qnone">' + wsT("js.tk.qs.none") + '</p>';
      h = '<div class="tk-qpane tk-qsingle" data-pane="all"><div class="tk-qscroll">' + h + '</div></div>';
    } else if (st === 'narrow') h = '<div class="tk-qpane tk-qsingle" data-pane="' + v + '">' + qHead(v, true) + '<div class="tk-qscroll">' + rows(v, QMAX) + '</div></div>';
    else if (st === 'medium') h = [['names', ['board', 'files', 'tracker']], ['texts', ['content', 'tnote']]].map(function (p) {
      return '<div class="tk-qpane' + (p[1].indexOf(v) >= 0 ? ' tk-qfocus' : '') + '" data-pane="' + p[0] + '"><div class="tk-qscroll">' + p[1].map(function (k) {
        return '<div class="tk-qsec' + (k === v ? ' tk-qopen' : '') + '">' + qHead(k, k === v) + (qEmpty(k) && k !== v ? '' : rows(k, k === v ? QMAX : 3)) + '</div>';
      }).join('') + '</div></div>';
    }).join('');
    else h = QSLOTS.map(function (k) {
      return '<div class="tk-qpane' + (k === v ? ' tk-qfocus' : '') + '" data-pane="' + k + '">' + qHead(k, k === v) + '<div class="tk-qscroll">' + rows(k, QMAX) + '</div></div>';
    }).join('');
    // a redraw keeps each pane where it was scrolled; the selection then comes into view
    Array.prototype.forEach.call(list.querySelectorAll('.tk-qpane[data-pane]'), function (p) { var sx = p.querySelector('.tk-qscroll'); if (sx) keep[p.getAttribute('data-pane')] = sx.scrollTop; });
    list.innerHTML = h;
    Array.prototype.forEach.call(list.querySelectorAll('.tk-qpane[data-pane]'), function (p) { var sx = p.querySelector('.tk-qscroll'), y = keep[p.getAttribute('data-pane')]; if (sx && y) sx.scrollTop = y; });
    var cur = selE ? 'tkqopt-' + selE.slot + '-' + qs.S[selE.slot].rows.indexOf(selE.row) : '';
    $('tkqin').setAttribute('aria-activedescendant', cur && $(cur) ? cur : '');
    var o = cur && $(cur);
    if (o && o.scrollIntoView) o.scrollIntoView({ block: 'nearest' });
  }
  // Hover is CSS-only: it never arms Enter to open a result.
  function qHover(o) {}
  function qOpener() { return $('tkqs') || $('shandle'); }
  function qOpen() {
    if (qs.open) return;
    qs.open = true; qs.back = document.activeElement;
    qs.rows = O.searchRows ? O.searchRows(function (rows) { if (qs.open) { qs.rows = rows; qLocal(); } }) : [];
    var d = $('tkqpop');
    d.hidden = false;
    if (O.searchHost) O.searchHost.setOpen(true);
    var qsBtn = $('tkqs');
    if (qsBtn) qsBtn.setAttribute('aria-expanded', 'true');
    qs.step = qStepOf(d.getBoundingClientRect ? d.getBoundingClientRect().width : 0);
    if (!qs.loaded && O.searchState) {
      var saved = O.searchState.load() || {};
      qs.q = typeof saved.query === 'string' ? saved.query : '';
      qs.cur = saved.slot || qs.cur;
    }
    qs.loaded = true;
    $('tkqin').value = qs.q; qRun(); $('tkqin').focus();
    if ($('tkqin').select) $('tkqin').select();
  }
  function qClose() {
    if (!qs.open) return;
    qs.open = false; qAbort(); qs.gen++;
    $('tkqpop').hidden = true;
    var qsBtn = $('tkqs');
    if (qsBtn) qsBtn.setAttribute('aria-expanded', 'false');
    if (O.searchHost) O.searchHost.setOpen(false);
    var b = qs.back; qs.back = null;
    if (b && b.isConnected) b.focus({ preventScroll: true });
    else { var op = qOpener(); if (op) op.focus({ preventScroll: true }); }
  }
  // Esc clears a query first and closes the palette on an empty one.
  function qEsc() { if ($('tkqin').value) { $('tkqin').value = ''; qRun(); } else qClose(); }
  function qTab(dir) {
    var ord = QORDER[qs.step], i = ord.indexOf(qs.cur);
    for (var n = 0; n < ord.length; n++) {
      i = (i + dir + ord.length) % ord.length;
      if (ord[i] === 'all' || qs.S[ord[i]].rows.length) { qs.cur = ord[i]; qs.sel = {}; qRender(); return; }
    }
  }
  // a tracker content hit opens its item window at the comment; a store with no loaded view
  // takes the item link's route (#/<store>/<item>), which loads it and opens the item
  function qOpenHit(r) {
    var V = AD.view(r.store);
    if (V && V.items && V.items[r.item]) {
      var op = qOpener();
      if (!openItemWindow(r.store, r.item, r.comment ? { focus: r.comment, opener: op } : { opener: op })) toast(wsT("js.tk.toast.hiddenitem"));
    } else location.hash = '#/' + encodeURIComponent(r.store) + '/' + encodeURIComponent(r.item);
  }
  // qPick opens row i of view v. keep (Ctrl+Enter) opens it under the palette, which stays
  // open with the focus in its input.
  function qPick(v, i, keep) { qPickEntry(qView(v)[i], keep); }
  function qPickEntry(e, keep) {
    if (!e || !e.row) return;
    var k = e.slot, r = e.row, p = qs.path;
    if (k === 'files' && p) {
      if (r.dir) { $('tkqin').value = p.dir + r.name + p.sep; qRun(); return; }
      if (keep) { if (O.fileOpen) O.fileOpen(r.name, p.dir); $('tkqin').focus(); return; }
      qClose();
      if (O.filePreview) O.filePreview(r.name, { root: p.dir });
      return;
    }
    if (!keep) qClose();
    if (k === 'board') { if (ui.win) closeItemWindow(); if (O.searchPick) O.searchPick(r, { keep: !!keep }); }
    else if (k === 'tracker') { if (!openItemWindow(r.store, r.item, { opener: qOpener() })) toast(wsT("js.tk.toast.hiddenitem")); }
    else if (k === 'tnote') qOpenHit(r);
    else if (O.filePreview) O.filePreview(r.path, k === 'content' ? { line: r.line } : {});
    if (keep) $('tkqin').focus();
  }
  // qKey: the input's keys. The focus stays in the input; Alt+digit is matched on e.code,
  // since macOS Option changes e.key.
  function qKey(e) {
    if (e.isComposing || e.keyCode === 229) return;
    var k = e.key, v = qs.cur, d = /^Digit([1-5])$/.exec(e.code || '');
    // AltGr (Ctrl+Alt on Windows) types characters on some layouts; it stays typing
    if (e.altKey && !e.ctrlKey && d) { e.preventDefault(); qs.cur = QSLOTS[d[1] - 1]; qs.sel = {}; qRender(); return; }
    if (k === 'Tab') { e.preventDefault(); qTab(e.shiftKey ? -1 : 1); return; }
    if (k === 'ArrowDown' || k === 'ArrowUp') {
      e.preventDefault();
      var list = qView(v), i = qIdx(v);
      if (!list.length) return;
      i = i < 0 ? 0 : Math.max(0, Math.min(list.length - 1, i + (k === 'ArrowDown' ? 1 : -1)));
      qs.sel[v] = list[i].key; qRender();
      return;
    }
    if (k === 'Enter') {
      e.preventDefault();
      if (!$('tkqin').value.trim()) return;
      var selected = qIdx(v);
      if (selected >= 0) qPick(v, selected, e.ctrlKey || e.metaKey);
      return;
    }
    if (k === 'Escape') { e.preventDefault(); e.stopPropagation(); qEsc(); }
  }
  // Ctrl+K and Cmd+K open search outside terminals; / stays typed in editors.
  function qShortcut(e) {
    if (e.isComposing || e.keyCode === 229 || e.altKey) return false;
    var t = e.target && e.target.closest ? e.target : null, k = (e.key || '').toLowerCase() === 'k';
    if (e.ctrlKey || e.metaKey) return !e.shiftKey && (e.metaKey ? !e.ctrlKey && k : k) &&
      !(t && t.closest('.xterm'));
    return e.key === '/' && !(t && t.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"])'));
  }

  // The immediate custom tooltip: one fixed element shown at once for whatever [data-tip]
  // the pointer or keyboard focus is on (the browser's title waits ~1s).
  var tipFor = null;
  function showTip(el) {
    var t = $('tktip'), up = el.matches('.kcard, .citem') ? parentTip(el) : '';
    var parent = (el.closest && el.closest('dialog[open]')) || document.body;
    if (t.parentNode !== parent) parent.appendChild(t);
    tipFor = el; t.textContent = el.getAttribute('data-tip') + (up ? '\n' + up : ''); t.hidden = false;
    var r = el.getBoundingClientRect(), w = t.offsetWidth, h = t.offsetHeight;
    var x = Math.max(6, Math.min(r.left + r.width / 2 - w / 2, window.innerWidth - w - 6)), y = r.bottom + 6;
    if (y + h > window.innerHeight - 6) y = r.top - h - 6;
    t.style.left = Math.round(x) + 'px'; t.style.top = Math.round(y) + 'px';
  }
  function hideTip() {
    var t = $('tktip');
    tipFor = null; t.hidden = true;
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
      if (getComputedStyle(p).overflow === 'visible') continue;
      var q = p.getBoundingClientRect();
      v = { left: Math.max(v.left, q.left), top: Math.max(v.top, q.top), right: Math.min(v.right, q.right), bottom: Math.min(v.bottom, q.bottom) };
    }
    return r.right > v.left && r.left < v.right && r.bottom > v.top && r.top < v.bottom;
  }
  function parentTip(card) {
    var box = card.closest('.kanban, .cal'), it = box && VS && VS.items[card.getAttribute('data-item')], par = it && VS.items[it.parent];
    if (!par || Array.prototype.some.call(linkCards(box, par.id), onScreen)) return '';
    return wsT("js.tk.link.parent", par.title);
  }
  // A row's detail overlay (the quick preview; the item window holds the full view) is
  // fixed-positioned so a short, content-height card does not clip it: below the row, or
  // above when below would leave the open drawer and above has more room.
  function placeMore(row) {
    var m = row.querySelector(':scope > .ir-more');
    if (!m) return;
    var r = row.getBoundingClientRect(), c = $(ui.page ? 'tkpage' : 'tkclip').getBoundingClientRect(), ind = Number(row.style.getPropertyValue('--ind')) || 0;
    var left = r.left + 28 + ind * 16;
    m.style.left = Math.round(left) + 'px'; m.style.width = Math.round(Math.max(220, r.right - 6 - left)) + 'px';
    var h = m.offsetHeight, lo = Math.min(c.bottom, window.innerHeight) - 4, hi = Math.max(c.top, 0) + 4;
    var down = r.bottom - 3 + h <= lo || lo - r.bottom >= r.top - hi;
    m.style.top = Math.round(down ? r.bottom - 3 : r.top + 3 - h) + 'px';
  }
  function placeShownMore() { Array.prototype.forEach.call(document.querySelectorAll('.tk .irow:hover, .tk .irow:focus-within, .tk .irow.sel'), placeMore); }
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

