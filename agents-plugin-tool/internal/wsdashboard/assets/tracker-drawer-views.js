  // ------------------------------------------------------------- view modes

  // The kanban, activity timeline, due timeline, and calendar renderers draw the
  // body of the Items panel for one scope (its own rows; "all" keeps its filters), or of
  // the Activity card. The panel is the wide main zone, so no mode spans rows.
  function modeBody(key, m, v) {
    if (m === 'kanban') return kanbanBody(key, v);
    if (m === 'gantt') return ganttBody(key, dueRows(key, v));
    if (m === 'calendar') return calendarBody(key, dueRows(key, v));
    if (m === 'activity') return activityBody();
    return '';
  }
  // The assignment records a scope shows: mine (live plus pending to me), given (what I
  // assigned or handed to others, live or pending), team (followers' open and unaccepted work).
  // A Today filter keeps only its records. A topic record (its holder) has no status, so no scope shows it here.
  function assignRecs(key, v) {
    var recs;
    if (key === 'mine') {
      recs = VS.my.assignments.concat(VS.my.received.pending).map(A);
      // my.* lists exclude hidden items (view.go viewerLists); Show hidden adds their live and pending records to me
      if (showHidden()) VS.itemOrder.forEach(function (id) {
        var it = VS.items[id];
        if (it && it.hidden) it.assignments.forEach(function (a) { var r = A(a); if (r && r.to === v && (r.state === 'live' || r.state === 'pending')) recs.push(r); });
      });
    }
    else if (key === 'given') recs = [].concat.apply([], VS.my.given.map(function (id) {
      return VS.items[id].assignments.map(A).filter(function (r) { return (r.by === v || r.sender === v) && r.to !== v && (r.state === 'live' || r.state === 'pending'); });
    }));
    else recs = [].concat.apply([], VS.my.team.map(function (p) { return p.open.concat(p.pending); })).map(A);
    return recs.filter(function (r) { return keepRec(r) && VS.items[r.item].kind !== 'topic'; });
  }

  // Kanban: columns by status. Assignment scopes: cards are assignments (with the
  // pending column); "all": cards are items by item status, whose idea column's header "+"
  // opens an input row atop it (knewRowHtml). Dragging moves only the viewer's own
  // live assignment (item.status, or item.close on the done column).
  var KCOLS = { assign: ['pending', 'idea', 'todo', 'doing', 'blocked', 'in-review', 'done', 'dropped'],
    items: ['pending', 'idea', 'todo', 'doing', 'blocked', 'in-review', 'done', 'dropped'] };
  function kanbanBody(key, v) {
    var cols = KCOLS[key === 'all' ? 'items' : 'assign'], buckets = {};
    cols.forEach(function (c) { buckets[c] = []; });
    if (key === 'all') {
      var sh = showHidden();
      VS.itemOrder.forEach(function (id) {
        var it = VS.items[id];
        // the columns already are the statuses, so the status filter would only empty them: kind filter only
        if ((!sh && it.hidden) || it.kind === 'topic' || !buckets[it.status] || !kindFilter(it) || !keepItem(id)) return;
        var mineR = it.assignments.map(A).filter(function (r) { return r.to === v && r.state === 'live'; })[0];
        buckets[it.status].push({ item: id, drag: !it.hidden && mineR && !wrapped(mineR.status) ? id : null,
          sub: (it.assignments.map(A).filter(function (r) { return r.state === 'live' || r.state === 'pending'; }).map(function (r) { return r.to + (r.state === 'pending' ? '?' : ''); }).join(', ') || wsT("js.tk.common.nobody")) });
      });
    } else {
      assignRecs(key, v).forEach(function (r) {
        var col = r.state === 'pending' ? 'pending' : r.status;
        if (!buckets[col]) return;
        // a hidden item has no status actions (canStatus), so its card does not drag
        buckets[col].push({ item: r.item, rec: r, drag: !VS.items[r.item].hidden && r.to === v && r.state === 'live' && !wrapped(r.status) ? r.item : null,
          who: key !== 'mine' ? r.to : null, sub: (key !== 'mine' ? esc(nm(r.to)) + ' &middot; ' : '') + source(r) });
      });
    }
    Object.keys(buckets).forEach(function (c) {
      buckets[c].sort(function (x, y) { var a = VS.items[x.item], b = VS.items[y.item]; return b.priorityLevel - a.priorityLevel || ((a.due || '9') < (b.due || '9') ? -1 : 1); });
    });
    var h = '<div class="toolbar">' + (key === 'all' ? itemFilterBar(true) : '') +
      '<span class="muted">' + wsT("js.tk.kanban.hint") + '</span></div><div class="kanban">';
    h += cols.map(function (c) {
      var rv = key === 'all' && c === 'idea', kn = rv && ui.knew[ui.store];
      return '<div class="kcol"' + attr('kcol', c) + '><div class="khead">' + stIcon(c) + '<b>' + esc(SI.info(c).label) + '</b> <span class="muted">' + buckets[c].length + '</span>' +
        (rv ? '<span class="grow"></span>' + ia('knew', 'plus', wsT("js.tk.kanban.new"), {}) : '') + '</div>' + (kn ? knewRowHtml(kn) : '') +
        buckets[c].map(function (x) {
          // quiet cards: title, then initials (the record's assignee off "mine"), priority, due; the source on hover
          var it = VS.items[x.item];
          return '<div class="kcard' + (x.drag ? ' drag' : '') + (it.hidden ? ' tk-hidden' : '') + '"' + (x.drag ? ' draggable="true"' + attr('drag', x.drag) : '') + attr('item', x.item) + attr('rk', 'k:' + c + ':' + (x.rec ? x.rec.id : x.item)) + tipHtml(x.sub) + '>' +
            '<div class="kc-t">' + titleRef(x.item) + (it.hidden ? ' <span class="chip hid">' + wsT("js.tk.chip.hidden") + '</span>' : '') + '</div>' + moreBtn(x.item, 'kmore', true) + '<div class="kc-m">' + warnHtml(it) + dotHtml(it) + (x.who ? '<span class="who">' + avHtml(x.who) + '</span>' : whoHtml(it)) +
            '<span class="grow"></span>' + priHtml(it) + dueHtml(it, x.rec ? stKey(it, x.rec) : c) + '</div></div>';
        }).join('') + '</div>';
    }).join('');
    return h + '</div>' + lastWrite();
  }

  var FAMILIES = [['all', "js.tk.family.all"], ['item', "js.tk.family.item"], ['assign', "js.tk.family.assign"], ['comment', "js.tk.family.comment"], ['roles', "js.tk.family.roles"]];
  function family(t) {
    if (/^(roles|member)\./.test(t)) return 'roles';
    if (/^comment\./.test(t)) return 'comment';
    if (/^item\.(assign|accept|decline|return|handoff|unassign)$/.test(t)) return 'assign';
    return 'item';
  }
  function historyLoading() {
    var error = AD.historyError && AD.historyError(ui.store);
    return '<p role="status">' + esc(error || wsT('js.tk.loading')) + '</p>' + (error && AD.retryHistory ? btn('history-retry', wsT('js.preview.reload'), {}) : '');
  }
  function activityBody() {
    if (AD.history && !AD.history(ui.store)) return historyLoading();
    var f = ui.act, rows = (VS.historyEvents || VS.events).filter(function (n) {
      return (f.family === 'all' || family(n.type) === f.family) && (f.member === 'all' || n.member === f.member) &&
        (!f.flagged || n.status !== 'applied') && (!f.conc || n.markers.length);
    }).slice().sort(function (a, b) { return String(b.ts) < String(a.ts) ? -1 : String(b.ts) > String(a.ts) ? 1 : 0; });
    var people = [['all', wsT("js.tk.activity.everyone")]].concat(Object.keys(VS.members).map(function (id) { return [id, nmo(id)]; }));
    var h = '<div class="toolbar">' + sel('a-family', f.family, FAMILIES.map(function (x) { return [x[0], wsT(x[1])]; })) + sel('a-member', f.member, people) +
      actChips() + '<span class="grow"></span><span class="muted">' + wsT("js.tk.activity.count", rows.length) + '</span></div>';
    var day = null;
    h += '<ul class="plain atl">' + rows.map(function (n) {
      var d = String(n.ts).slice(0, 10), x = '';
      if (d !== day) { day = d; x = '<li class="day">' + esc(d) + '</li>'; }
      return x + evLine(n, false);
    }).join('') + '</ul>';
    return lastWrite() + h;
  }

  function dayNum(d) { return Math.floor(Date.parse(String(d).slice(0, 10) + 'T00:00:00Z') / 86400000); }
  function dayStr(n) { return new Date(n * 86400000).toISOString().slice(0, 10); }
  // The dated rows a due timeline or calendar draws for a scope: one per item on
  // "all" (its filters apply), one per assignment record on an assignment scope,
  // with the record's own state and, off "mine", the assignee. Render keys must
  // include that record's identity: several siblings can represent one item.
  function dueRows(key, v) {
    var sh = showHidden();
    function dated(it) { return it && it.due && (!it.hidden || sh) && it.kind !== 'topic'; }
    if (key === 'all') return VS.itemOrder.map(function (id) { return VS.items[id]; }).filter(function (it) { return dated(it) && itemFilter(it) && keepItem(it.id); })
      .map(function (it) { return { item: it.id, status: it.status, rec: null, who: '' }; });
    return assignRecs(key, v).filter(function (r) { return dated(VS.items[r.item]); }).map(function (r) {
      return { item: r.item, status: stKey(null, r), rec: r, who: key === 'mine' ? '' : nm(r.to) };
    });
  }
  function whoTag(x) { return x.who ? '<span class="muted">' + esc(x.who) + '</span>' : ''; }
  // [first day, day after the last] of an item's own gantt bar, or null without a due date: from
  // its start date, else its first doing, else its creation, to its due day. A start after the due
  // (concurrent edits can fold one) gives a one-day bar at the due.
  function ganttSpan(it) {
    if (!it.due || it.kind === 'topic') return null;
    var e = dayNum(it.due) + 1;
    return [Math.min(dayNum(it.start || it.started || it.ts), e - 1), e];
  }
  // Due-date timeline: the scope's dated rows as the same context tree the list draws (the
  // fold state is shared with it). A row's bar runs from the item's start (ganttSpan) to its due day. A node with children also draws a thin summary bar spanning the
  // range of every dated item below it, whether they show or are folded away; a parent without
  // a due date of its own (a context row, say) is placed by that summary bar alone.
  function ganttBody(key, rows) {
    var bar = key === 'all' ? itemFilterBar() : '';
    if (!rows.length) return '<div class="toolbar">' + bar + '</div><div class="empty">' + wsT("js.tk.gantt.empty") + '</div>';
    var ents = ctxTree(rows, key === 'all' ? { keep: keepKind } : null), below = {};
    // [first day, day after the last] of an item's own bar, or null without a due date
    function own(id) { return ganttSpan(VS.items[id]); }
    function join(a, b) { return !a ? b : !b ? a : [Math.min(a[0], b[0]), Math.max(a[1], b[1])]; }
    function sub(id) { // the range of every dated item below id
      if (!(id in below)) below[id] = kidsShown(id).reduce(function (r, k) { return join(join(r, own(k)), sub(k)); }, null);
      return below[id];
    }
    var t0 = dayNum(today()), lo = t0, hi = t0 + 1;
    ents.forEach(function (e) { var r = e.k === 'node' && join(own(e.id), sub(e.id)); if (r) { lo = Math.min(lo, r[0]); hi = Math.max(hi, r[1]); } });
    var span = hi - lo, pct = function (d) { return ((d - lo) / span * 100).toFixed(2) + '%'; }, wid = function (r) { return (Math.max(1, r[1] - r[0]) / span * 100).toFixed(2) + '%'; };
    var axis = '';
    for (var d = lo; d < hi; d++) axis += '<span class="gtick' + (d === t0 ? ' now' : '') + '" style="left:' + pct(d) + '">' + (new Date(d * 86400000).getUTCDay() === 1 || d === lo ? esc(dayStr(d).slice(5)) : '') + '</span>';
    var h = '<div class="toolbar">' + bar + '<span class="muted">' + wsT("js.tk.gantt.hint", rows.length, esc(today())) + '</span></div>' +
      '<div class="gantt"><div class="grow-axis"><div class="glabel"></div><div class="gtrack axis">' + axis + '</div></div>';
    // x: the dueRows entry of a match, null for a context row; c: the fold control; sm: draw the summary bar
    function row(e, x, c, sm) {
      var it = VS.items[e.id], st = x ? x.status : stKey(it), r = own(e.id), s = sm && e.n ? sub(e.id) : null, over = it.due && it.due < today() && !wrapped(st);
      return '<div class="grow-row click' + (ENDED[st] ? ' ended' : '') + (x ? '' : ' ctx') + (it.hidden ? ' tk-hidden' : '') + '"' + attr('item', it.id) + attr('rk', 'g:' + it.id + (x && x.rec ? ':a:' + x.rec.id : '')) + '><div class="glabel" style="--ind:' + e.depth + '">' + c.tw + stBtn(st, it, x && x.rec) + titleRef(it.id, true) + (it.hidden ? '<span class="chip hid">' + wsT("js.tk.chip.hidden") + '</span>' : '') + c.sub + (x ? whoTag(x) : '') + priHtml(it) + moreBtn(it.id, 'gmore', true) + '</div>' +
        '<div class="gtrack"><span class="gnow" style="left:' + pct(t0) + '"></span>' +
        (r ? '<span class="gbar st-' + esc(st) + (over ? ' over' : '') + '" style="left:' + pct(r[0]) + ';width:' + wid(r) + '" title="' +
          esc(it.start ? wsT("js.tk.gantt.bar.start", it.start, it.due) : wsT(it.started ? "js.tk.gantt.bar.started" : "js.tk.gantt.bar.created", String(it.started || it.ts).slice(0, 10), it.due)) + '">' + esc(it.due.slice(5)) + '</span>' : '') +
        (s ? '<span class="gsum" style="left:' + pct(s[0]) + ';width:' + wid(s) + '" title="' + esc(wsT("js.tk.gantt.sum", dayStr(s[0]), dayStr(s[1] - 1))) + '"></span>' : '') + '</div></div>';
    }
    h += ents.map(function (e) {
      if (e.k === 'more') return '<div class="grow-row"><div class="glabel" style="--ind:' + e.depth + '">' + moreRow({ id: e.id, n: e.n, depth: 0 }, 'g:') + '</div><div class="gtrack"></div></div>';
      var c = foldCtl(e, 'tfold', 'g:');
      if (!e.rows.length) return row(e, null, c, true);
      return e.rows.map(function (x, i) { return row(e, x, i ? { tw: '<span class="tw"></span>', sub: '' } : c, !i); }).join('');
    }).join('');
    return h + '</div>';
  }

  // the weekday heads, Sunday first: the calendar view and the range picker share them
  function calDow() {
    return [wsT("js.tk.cal.sun"), wsT("js.tk.cal.mon"), wsT("js.tk.cal.tue"), wsT("js.tk.cal.wed"), wsT("js.tk.cal.thu"), wsT("js.tk.cal.fri"), wsT("js.tk.cal.sat")];
  }
  function calendarBody(key, rows) {
    var m = ui.calMonth[key] || today().slice(0, 7), first = dayNum(m + '-01'), dow = new Date(first * 86400000).getUTCDay();
    var y = Number(m.slice(0, 4)), mo = Number(m.slice(5, 7)), days = new Date(Date.UTC(y, mo, 0)).getUTCDate();
    var byDay = {};
    rows.forEach(function (x) { var due = VS.items[x.item].due; (byDay[due] = byDay[due] || []).push(x); });
    var prev = new Date(Date.UTC(y, mo - 2, 1)).toISOString().slice(0, 7), next = new Date(Date.UTC(y, mo, 1)).toISOString().slice(0, 7);
    var n = Object.keys(byDay).filter(function (k) { return k.slice(0, 7) === m; }).reduce(function (s, k) { return s + byDay[k].length; }, 0);
    var h = '<div class="toolbar">' + btn('cal', '&lsaquo;', { month: prev, card: key }) + '<b>' + esc(m) + '</b>' + btn('cal', '&rsaquo;', { month: next, card: key }) +
      btn('cal', wsT("js.tk.cal.today"), { month: today().slice(0, 7), card: key }) + (key === 'all' ? itemFilterBar() : '') + '<span class="muted">' + wsT("js.tk.cal.count", n, esc(m)) + '</span></div>' +
      '<div class="cal">' + calDow().map(function (d) { return '<div class="cdow">' + d + '</div>'; }).join('');
    for (var i = 0; i < dow; i++) h += '<div class="cday off"></div>';
    for (var d = 1; d <= days; d++) {
      var ds = m + '-' + (d < 10 ? '0' : '') + d, list = byDay[ds] || [];
      h += '<div class="cday' + (ds === today() ? ' now' : '') + '"' + attr('day', ds) + '><div class="cnum">' + d + '</div>' + list.map(function (x) {
        var xit = VS.items[x.item];
        return '<div class="citem click' + (ENDED[x.status] ? ' ended' : '') + (xit && xit.hidden ? ' tk-hidden' : '') + '"' + attr('item', x.item) + attr('rk', 'c:' + ds + ':' + x.item + (x.rec ? ':a:' + x.rec.id : '')) + tipHtml(SI.info(x.status).label + ' · ' + xit.priorityName + (x.who ? ' · ' + esc(x.who) : '')) + '>' +
          stBtn(x.status, xit, x.rec) + titleRef(x.item) + moreBtn(x.item, 'cmore', true) + '</div>';
      }).join('') + '</div>';
    }
    return h + '</div>';
  }

  // ------------------------------------------------------- item reference card

  // A tracker card reference: an item rendered from the view state in a few lines,
  // opening its item window (a chat entry can carry one).
  function crefHtml(id) {
    var it = VS.items[id];
    var who = it.assignments.map(A).filter(function (r) { return r.state === 'live' || r.state === 'pending'; }).map(function (r) { return nm(r.to) + (r.state === 'pending' ? '?' : ''); });
    return '<div class="cref click"' + attr('item', id) + attr('cref', id) + ' title="' + wsT("js.tk.cref.tip") + '"><div class="r1">' + stChip(it.status) + prChip(it) + dueChip(it) +
      '<span class="grow"></span><span class="al">' + esc(it.alias) + '</span></div><div class="ct">' + esc(it.title) + '</div>' +
      '<div class="r2">&rarr; ' + esc(who.join(', ') || wsT("js.tk.common.nobody")) + '</div></div>';
  }

  // --------------------------------------------------------------- sync state

  // The store's sync state is one slim ribbon at the bottom of the Items card: a status dot,
  // a short text, and the apply button only while writes are pending; with nothing to do it
  // dims to a quiet line. A click opens the status popover (syncPopHtml) with the diagnostics.
  function unpushedN(vs) { return vs.sync.unpushed.reduce(function (a, c) { return a + c.events.length; }, 0); }
  // "synced N min ago" against the view state's clock
  function syncedAgo(ts) {
    if (!ts) return wsT("js.tk.rib.never");
    var m = Math.floor((Date.parse(VS.now) - Date.parse(ts)) / 60000);
    if (!(m >= 1)) return wsT("js.tk.rib.now");
    return m < 60 ? wsTn("js.tk.rib.min", m) : m < 1440 ? wsTn("js.tk.rib.hour", Math.floor(m / 60)) : wsTn("js.tk.rib.day", Math.floor(m / 1440));
  }
  // A wiki sync failure (a wiki fetch or push the ledger's sync went on without) leaves the
  // store online; it marks the line and keeps it from dimming while it stands.
  function wikiWarns(vs) { return vs.store.remote && vs.sync.wikiWarnings ? vs.sync.wikiWarnings : []; }
  function ribbonHtml() {
    var s = VS.sync, remote = VS.store.remote, n = unpushedN(VS), ww = wikiWarns(VS), tone, txt;
    if (!remote) { tone = n ? 'pend' : 'local'; txt = wsT("js.tk.rib.local") + (n ? ' &middot; ' + wsTn("js.tk.rib.pending", n) : ''); }
    else if (!s.online) { tone = 'off'; txt = wsT("js.tk.sync.offline") + (n ? ' &middot; ' + wsTn("js.tk.rib.topush", n) : ''); }
    else if (n) { tone = 'pend'; txt = wsTn("js.tk.rib.topush", n); }
    else { tone = 'ok'; txt = esc(syncedAgo(s.syncedAt)); }
    if (ww.length && s.online) { tone = 'pend'; txt += ' &middot; ' + wsT("js.tk.sync.wikiwarn"); }
    var open = !!(MN && MN.kind === 'sync');
    return '<div class="ribbon r-' + tone + (n || ww.length ? '' : ' idle') + '"><button type="button" class="rib-main"' + attr('act', 'rib') + attr('fk', 'rib') + ' aria-haspopup="dialog" aria-expanded="' + open + '"' +
      tipAttr(wsT("js.tk.rib.tip") + (!s.online && remote && s.error ? ' (' + s.error + ')' : '') + (ww.length ? ' (' + ww.join('; ') + ')' : '')) + '><span class="sdot"></span><span class="rt">' + txt + '</span></button>' +
      (n ? btn('sync', remote ? wsT("js.tk.sync.now") : wsT("js.tk.sync.closebatch"), {}, 'primary') : '') + '</div>';
  }
  // The status popover: the clone ref, the remote state, the store's counts, the unpushed
  // batch contents, the host's syncTools, and the apply button.
  function syncPopHtml() {
    if (AD.history) AD.history(ui.store);
    var vs = VS, s = vs.sync, remote = vs.store.remote, events = unpushedN(vs), tools = X.syncTools ? X.syncTools(ui.store, vs, H) || '' : '';
    var nMem = Object.keys(vs.members).filter(function (id) { return !vs.members[id].removed; }).length;
    var h = '<div class="mh"><b>' + esc(vs.store.label) + '</b></div><div class="spop">';
    h += '<div>' + wsT("js.tk.sync.clone", '<code>' + esc(refOf(vs.viewer.stream)) + '</code>') + '</div>';
    h += '<div>' + (remote ? '<b' + (!s.online && s.error ? tipAttr(s.error) : '') + '>' + (s.online ? wsT("js.tk.sync.online") : wsT("js.tk.sync.offline")) + '</b> &middot; ' +
      wsT("js.tk.sync.synced", esc(fmtTs(s.syncedAt))) + (s.online ? '' : ' &middot; ' + wsT("js.tk.sync.retry")) : wsT("js.tk.sync.noremote")) + '</div>';
    if (!s.online && remote && s.error) h += '<div class="err">' + esc(s.error) + '</div>';
    wikiWarns(vs).forEach(function (w) { h += '<div class="err">' + esc(w) + '</div>'; });
    h += '<div class="muted">' + wsT("js.tk.drawer.stats", nMem, vs.stats.events, vs.stats.commits, vs.stats.flagged) + '</div>';
    h += '<div' + (events ? ' class="unp"' : '') + '>' + wsT("js.tk.sync.unpushed", events) + '</div>';
    if (remote && s.upstream) h += '<div class="muted"' + tipAttr(wsT("js.tk.sync.upstream.tip")) + '>' + wsT("js.tk.sync.upstream", s.upstream) + '</div>';
    if (s.unpushed.length) {
      h += '<div class="sbatch"><b>' + wsT("js.tk.sync.list", s.unpushed.map(function (c) { return c.open ? wsT("js.tk.sync.openn", c.events.length) : wsT("js.tk.sync.commitn", c.events.length); }).join(', ')) + '</b><ul class="plain">' +
        s.unpushed.map(function (c) {
          return '<li><b>' + (c.open ? wsT("js.tk.flag.open") : wsT("js.tk.sync.closed")) + '</b> <span class="muted">' + esc(fmtTs(c.ts)) + '</span>: ' + c.events.map(function (id) {
            var n = EV[id] || (VS.historyEvents || []).filter(function (e) { return e.id === id; })[0]; return esc(alias(id)) + (n ? ' ' + esc(n.type) : '');
          }).join(', ') + '</li>';
        }).join('') + '</ul><p class="muted">' + wsT("js.tk.sync.batchnote") + '</p></div>';
    }
    return h + '</div><div class="mtools">' + btn('sync', remote ? wsT("js.tk.sync.now") : wsT("js.tk.sync.closebatch"), {}, events ? 'primary' : '') + tools + '</div>';
  }

  // The drawer layout, switched by the mounted sheet or page width (layoutOf):
  //   'a'      the Items panel (about two thirds) and one tab pane on the right holding
  //            Notifications, Support agent, Team, Activity, Data, one tab at a time;
  //   'd'      from about 1600px, three columns: Items | Notifications (always open) |
  //            the tab pane holding the remaining tabs;
  //   'narrow' below about 1000px, everything is one tab pane, Items first, with the
  //            Today chips at the top whatever tab is shown.
  // Only the shown tab is rendered. A hidden tab whose signature (tabSig) moved since it
  // was last shown carries a dot, like the dashboard's tab bar (`tdot`).
  // A tab is one icon button: the name is the tooltip and the aria-label, a dot rides its corner.
  // The host's extra tabs (ext.tabs) join the side tabs at mount (mergeTabs).
  // Built-in tab names are table keys (looked up in tabName); a host tab brings its own text.
  var TABS = { items: "js.tk.tab.items", wiki: "js.tk.wk.tab", notify: "js.tk.tab.notify", org: "js.tk.tab.org", activity: "js.tk.tab.activity" };
  var TAB_TIP = {};
  var TAB_ICON = { items: '#tki-tasks', wiki: '#tki-book', notify: '#tki-bell', org: '#tki-team', activity: '#tki-activity' };
  var SIDE = ['notify', 'org', 'activity'], XTAB = {};
  function mergeTabs() {
    (X.tabs || []).forEach(function (t) {
      XTAB[t.key] = t; TABS[t.key] = t.title; TAB_ICON[t.key] = t.icon;
      if (t.tip) TAB_TIP[t.key] = t.tip;
      var at = t.after ? SIDE.indexOf(t.after) : -1;
      if (at < 0) SIDE.push(t.key); else SIDE.splice(at + 1, 0, t.key);
    });
  }
  function tabName(k) { return XTAB[k] ? TABS[k] : wsT(TABS[k]); }
  function layoutOf(w = ui.width) { return w >= 1600 ? 'd' : w < 1000 ? 'narrow' : 'a'; }
  function tabState() { return (ui.tab[ui.store] = ui.tab[ui.store] || { side: 'notify', narrow: 'items' }); }
  function tabSig(k, v) {
    if (k === 'items') return VS.my.badge.join(',');
    if (k === 'notify') { var rm = readMap(); return feedEntries(v).filter(function (x) { return !rm[x.key]; }).map(function (x) { return x.key; }).join(','); }
    if (k === 'activity') return String(VS.stats.events);
    if (k === 'org') return JSON.stringify([VS.members, VS.orgs, VS.labels]);
    return '';
  }
  function tabSeen() { return (ui.tabSeen[seenKey(ui.store)] = ui.tabSeen[seenKey(ui.store)] || {}); }
  // The route owns the store while it is shown. A mounted gallery sheet
  // alone is insufficient for painting, fetching details or marking seen.
  function viewing() {
    if (ui.page) return ui.page === ui.store;
    return ui.docking ? ui.active && ui.dockStore === ui.store : !!ui.open && ui.open === ui.store;
  }
  // A managed thread replaces the tab area. The page's modal leaves it mounted.
  function viewingTabs() {
    return viewing() && (!ui.docking || (!document.hidden && (!!ui.page || !ui.win)));
  }
  function tabShown(k, v) { if (viewingTabs()) tabSeen()[k] = tabSig(k, v); }
  // Unread notifications count as new on first sight; every other tab starts as seen.
  // Only an open drawer shows or records anything (a closed one is not being looked at).
  function tabDot(k, v) {
    if (!viewingTabs()) return false;
    var seen = tabSeen(), sig = tabSig(k, v);
    if (!(k in seen)) seen[k] = k === 'notify' ? '' : sig;
    // notifications: only an unread entry not there when last shown (reading or answering one is not news)
    if (k === 'notify') { var was = seen[k].split(','); return sig.split(',').some(function (x) { return x && was.indexOf(x) < 0; }); }
    return !!sig && sig !== seen[k];
  }
  function paneHtml(tabs, active, v, specs, narrow) {
    var c = specs[active];
    var nav = '<nav class="ptabs" role="tablist" aria-label="' + wsT("js.tk.tab.aria") + '">' + tabs.map(function (k) {
      var on = k === active, dot = !on && tabDot(k, v);
      return '<button type="button" class="ptab" role="tab" aria-selected="' + on + '" aria-label="' + esc(dot ? wsT("js.tk.tab.new", tabName(k)) : tabName(k)) + '"' + attr('act', 'tab') + attr('tab', k) + tipAttr(TAB_TIP[k] || tabName(k)) + '>' +
        '<svg class="i"><use href="' + esc(TAB_ICON[k]) + '"/></svg><span class="tdot' + (dot ? ' on' : '') + '" aria-hidden="true"></span></button>';
    }).join('') + '</nav>';
    var tools = c.tools != null ? c.tools : (c.chip ? '<span class="chip">' + c.chip + '</span>' : '') + '<span class="grow"></span>' + c.extra;
    tabShown(active, v);
    return '<section class="card pane' + (c.cls ? ' ' + c.cls : '') + '" id="' + c.id + '"' + attr('tab', active) + (c.attrs || '') + (c.mode ? attr('view', c.mode) : '') + '><header>' + nav + '</header>' +
      (narrow && active === 'items' ? todayBar() : '') + '<div class="ptools">' + tools + '</div><div class="cbody' + (c.bodyCls ? ' ' + c.bodyCls : '') + '">' + c.body + '</div>' + (active === 'items' || active === 'wiki' ? ribbonHtml() : '') + '</section>';
  }
  // storeTitle is a store's display label with its id, "Label (id)", or
  // the id alone when the store has no label (StoreInfo.label then
  // repeats the name); storeTitleHtml mutes the id.
  function storeTitle(st) { return st.label && st.label !== st.name ? st.label + ' (' + st.name + ')' : st.name; }
  function storeTitleHtml(st) { return st.label && st.label !== st.name ? '<b>' + esc(st.label) + '</b> <span class="muted">(' + esc(st.name) + ')</span>' : '<b>' + esc(st.name) + '</b>'; }
  function dockTools(name) {
    if (!ui.docking || ui.page) return '';
    var global = ui.host === 'global', label = esc(global ? wsT("js.tk.drawer.float") : wsT("js.tk.drawer.dock"));
    var storeLabel = esc(wsT("js.tk.drawer.store"));
    return '<select id="tk-store-switch" aria-label="' + storeLabel + '" title="' + storeLabel + '">' +
      order.map(function (id) {
        return '<option value="' + esc(id) + '"' + (id === name ? ' selected' : '') + '>' +
          esc(vss[id] ? storeTitle(vss[id].store) : id) + '</option>';
      }).join('') + '</select><button type="button" class="btn" data-act="' + (global ? 'tk-float' : 'tk-dock') +
      '" title="' + label + '">' + label + '</button>';
  }
  function drawerHtml(name, v) {
    var vs = VS, L = ui.layout = layoutOf(), tabsVisible = viewingTabs();
    var title = !tabsVisible ?
      '<button type="button" class="btn tk-back" data-act="win-close"><svg class="i"><use href="#tki-back"/></svg>' + esc(wsT("js.tk.drawer.back")) + '</button>' :
      '<span class="tk-store-name">' + storeTitleHtml(vs.store) + '</span>';
    var h = '<div class="tk-title">' + title + storeMenuBtn(name) + '<span class="grow"></span>' + dockTools(name) +
      // the drawer links to the store page; the page links back to the session view
      (ui.page ? '<button class="btn" data-act="page-back"' + tipAttr(wsT("js.tk.drawer.back.tip")) + '><svg class="i"><use href="#tki-back"/></svg>' + wsT("js.tk.drawer.back") + '</button>' :
        '<a class="btn ib" href="#/' + esc(encodeURIComponent(name)) + '" aria-label="' + wsT("js.tk.drawer.page") + '"' + tipAttr(wsT("js.tk.drawer.page.tip", name)) + '><svg class="i"><use href="#tki-page"/></svg></a>') + '</div>';
    if (!vs.viewer.isMember) h += '<p class="err">' + wsT("js.tk.drawer.notmember", esc(v)) + '</p>';
    if (!tabsVisible) return h + '<div class="tk-zones" data-layout="' + L + '"></div>';
    var ts = tabState(), specs = {};
    // Narrow Items is always the list. Carry the last narrow Items/Wiki
    // choice to the wide switch even if a side tab was selected in between.
    var MAKE = { items: function (v) { return L !== 'narrow' && AD.wiki && wk().mode === 'wiki' ? cardWiki(v, false) : cardPanel(v); }, wiki: function (v) { return cardWiki(v, true); }, notify: cardNotify, org: cardTeam, activity: cardActivity };
    if (AD.wiki && (L === 'narrow' || ts.layout === 'narrow') && (ts.narrow === 'items' || ts.narrow === 'wiki')) wk().mode = ts.narrow;
    if (L !== 'narrow' && ts.layout === 'narrow' && SIDE.indexOf(ts.narrow) >= 0) ts.side = ts.narrow;
    ts.layout = L;
    if (ui.docking) {
      var primary = L === 'narrow' ? ts.narrow : AD.wiki ? wk().mode : 'items';
      if (primary !== 'wiki') wkPause(name);
      if (primary !== 'items' && ui.psr[name] && ui.psr[name].wantView) pauseSearch(name);
    }
    function make(k) { return (specs[k] = specs[k] || (MAKE[k] ? MAKE[k](v) : XTAB[k].make(name, VS, H))); }
    if (L === 'narrow') {
      var all = ['items'].concat(AD.wiki ? ['wiki'] : []).concat(SIDE), act = all.indexOf(ts.narrow) >= 0 ? ts.narrow : 'items';
      make(act);
      return h + '<div class="tk-zones" data-layout="narrow"><div class="tk-col">' + paneHtml(all, act, v, specs, true) + '</div></div>';
    }
    var tabs = L === 'd' ? SIDE.slice(1) : SIDE, active = tabs.indexOf(ts.side) >= 0 ? ts.side : tabs[0];
    make(active);
    h += '<div class="tk-zones" data-layout="' + L + '"><div class="tk-col tk-main">' + panelHtml(make('items'), true) + '</div>';
    if (L === 'd') { h += '<div class="tk-col">' + cardHtml(make('notify')) + '</div>'; tabShown('notify', v); }
    tabShown('items', v);
    return h + '<div class="tk-col">' + paneHtml(tabs, active, v, specs, false) + '</div></div>';
  }

