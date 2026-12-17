  // Subtasks: the item's whole subtree, each row opening that item. Every node with children folds
  // with ▸/▾: the first level (the item's children) starts open, so their children show, and deeper
  // levels start folded. The fold state is the page's (ui.wfold), apart from the lists' stored one.
  // A node with children also carries its roll-up.
  // The section is drawn even without children when the viewer may add one (its "+" opens the
  // inline row here); a topic without children and without that right draws nothing.
  function subtasksHtml(it) {
    var add = ui.sub && ui.sub.rk === 'iw:' + it.id ? subRowHtml(0) : ''; // "add subtask" (header, menu, or the section's "+"): the input row tops the list
    var can = canSplit(it), sh = showHidden();
    function kids(id) { return (VS.items[id] ? VS.items[id].children : []).filter(function (k) { return VS.items[k] && (!VS.items[k].hidden || sh); }); }
    var topKids = kids(it.id);
    if (!topKids.length && !add && !can && it.kind === 'topic') return '';
    function rows(id, depth) {
      return kids(id).map(function (k) {
        var ki = VS.items[k], key = ui.store + '|' + k, subKids = kids(k), open = !!subKids.length && (key in ui.wfold ? ui.wfold[key] : depth === 0);
        var c = foldCtl({ id: k, n: subKids.length, open: open, to: '' }, 'wfold', 'w:');
        return '<div class="srow' + (wrapped(ki.status) ? ' gone' : '') + (ki.hidden ? ' tk-hidden' : '') + '"' + attr('item', k) + attr('rk', 'w:' + k) + ' style="--ind:' + depth + '">' + c.tw + stBtn(stKey(ki), ki) + titleRef(k) + c.sub + (ki.hidden ? '<span class="chip hid">' + wsT("js.tk.chip.hidden") + '</span>' : '') +
          '<span class="grow"></span>' + (ki.hidden ? moreBtn(k, '', true) : '') + rollupHtml(ki) + whoHtml(ki) + '</div>' + (open ? rows(k, depth + 1) : '');
      }).join('');
    }
    var plus = can ? '<span class="grow"></span><button type="button" class="ia"' + attr('act', 'hsub') + attr('item', it.id) + ' aria-label="' + esc(wsT("js.tk.menu.sub")) + '"' + tipAttr(wsT("js.tk.menu.sub")) + '><svg class="i"><use href="#tki-plus"/></svg></button>' : '';
    return '<section class="iw-sub"><h3 class="prom">' + wsT("js.tk.win.subtasks") + ' <span class="cnt">' + topKids.length + '</span>' + rollupHtml(it) + plus + '</h3>' +
      (add || topKids.length ? '<div class="srows">' + add + rows(it.id, 0) + '</div>' : '') + '</section>';
  }
  // "Referenced by" (531): the items, then the comments, whose text references this one with a
  // #<alias> token (view backrefs), drawn only when there are any. An item row opens that item;
  // a comment row opens its own item's window at the comment.
  function backrefsHtml(it) {
    var l = listOf(it.backrefs).filter(function (id) { return VS.items[id] || VS.comments[id]; });
    if (!l.length) return '';
    return '<section class="iw-brefs"><h3 class="prom">' + wsT("js.tk.win.backrefs") + ' <span class="cnt">' + l.length + '</span></h3><div class="brows">' + l.map(function (id) {
      var x = VS.items[id], c = !x && VS.comments[id], host = c && VS.items[c.item];
      if (x) return '<a href="#" class="brow"' + attr('item', id) + '>' + stIcon(stKey(x)) + '<span class="bt">' + esc(x.title) + '</span><code class="al">' + esc(x.alias) + '</code></a>';
      return '<a href="#" class="brow"' + attr('act', 'bref') + attr('item', c.item) + attr('cid', id) + '><span class="sti"><svg class="i"><use href="#tki-chat"/></svg></span>' +
        '<span class="bt">' + esc(host ? host.title : alias(c.item)) + '</span><span class="bs">' + wsT("js.tk.bref.cmt", esc(nm(c.author))) + ' ' + snippet(c.body) + '</span></a>';
    }).join('') + '</div></section>';
  }
  // Thread run grouping and compact system lines (item window only; evLine stays
  // unchanged for the activity feed and wiki).
  var SYS_KIND_KEY = {
    'item.create': "js.tk.tr.k.create", 'item.edit': "js.tk.tr.k.edit",
    'item.cc': "js.tk.tr.k.cc", 'item.uncc': "js.tk.tr.k.uncc",
    'item.cc_org': "js.tk.tr.k.cc", 'item.uncc_org': "js.tk.tr.k.uncc",
    'item.assign': "js.tk.tr.k.assign", 'item.accept': "js.tk.tr.k.accept",
    'item.decline': "js.tk.tr.k.decline", 'item.return': "js.tk.tr.k.return",
    'item.handoff': "js.tk.tr.k.handoff", 'item.unassign': "js.tk.tr.k.unassign",
    'item.claim': "js.tk.tr.k.claim", 'item.open': "js.tk.tr.k.open", 'item.unopen': "js.tk.tr.k.open",
    'item.request': "js.tk.tr.k.request", 'item.approve': "js.tk.tr.k.request", 'item.deny': "js.tk.tr.k.request", 'item.unrequest': "js.tk.tr.k.request",
    'item.close': "js.tk.tr.k.close", 'item.confirm': "js.tk.tr.k.confirm", 'item.reject': "js.tk.tr.k.reject", 'item.reopen': "js.tk.tr.k.reopen",
    'item.hide': "js.tk.tr.k.hide", 'item.unhide': "js.tk.tr.k.hide", 'item.move': "js.tk.tr.k.move",
    'comment.add': "js.tk.tr.k.comment", 'comment.edit': "js.tk.tr.k.comment", 'comment.hide': "js.tk.tr.k.comment", 'comment.unhide': "js.tk.tr.k.comment"
  };
  function isThreadComment(n, itemId) { return n.type === 'comment.add' && n.thread === itemId; }
  function isThreadStatusBreak(n) { return n.type === 'item.status'; }
  function groupThreadEvents(evs, itemId) {
    var out = [], buf = [];
    function flush() {
      if (buf.length >= 2) out.push({ kind: 'run', id: buf[0].id, events: buf });
      else if (buf.length === 1) out.push({ kind: 'single', ev: buf[0] });
      buf = [];
    }
    evs.forEach(function (n) {
      if (!n) return;
      if (isThreadComment(n, itemId)) { flush(); out.push({ kind: 'comment', ev: n }); }
      else if (isThreadStatusBreak(n)) { flush(); out.push({ kind: 'status', ev: n }); }
      else buf.push(n);
    });
    flush();
    return out;
  }
  function runHasAlert(events) { return events.some(function (n) { return n.status === 'flagged' || !!(n.markers && n.markers.length); }); }
  function runDefaultCollapsed(events) { return events.length >= 4 && !runHasAlert(events); }
  function isRunCollapsed(run, foldMap) {
    return foldMap && Object.prototype.hasOwnProperty.call(foldMap, run.id) ? !!foldMap[run.id] : runDefaultCollapsed(run.events);
  }
  function setRunCollapsed(foldMap, runId, collapsed) { foldMap[runId] = !!collapsed; }
  function setAllRunsCollapsed(groups, foldMap, collapsed) { groups.forEach(function (g) { if (g.kind === 'run') foldMap[g.id] = !!collapsed; }); }
  function hasCollapsedRun(groups, foldMap) { return groups.some(function (g) { return g.kind === 'run' && isRunCollapsed(g, foldMap); }); }
  function fmtTime(ts) { return ts ? fmtTs(ts).slice(6) : '-'; }
  function fmtRunRange(events, full) {
    if (!events.length) return '';
    var a = fmtTs(events[0].ts), b = fmtTs(events[events.length - 1].ts);
    if (a === '-' && b === '-') return '';
    var sameDay = a.slice(0, 5) === b.slice(0, 5);
    if (full) return sameDay ? (a === b ? a : a + '\u2013' + b.slice(6)) : a + '\u2013' + b;
    if (sameDay) { var t1 = a.slice(6), t2 = b.slice(6); return t1 === t2 ? t1 : t1 + '\u2013' + t2; }
    return a + '\u2013' + b;
  }
  function sysGlyph(type) {
    if (type === 'item.cc' || type === 'item.cc_org') return { ch: '+', cls: 'cc' };
    if (type === 'item.uncc' || type === 'item.uncc_org') return { ch: '\u2212', cls: 'cc' };
    if (/^item\.(assign|accept|decline|return|handoff|unassign|claim|request|approve|deny|unrequest)$/.test(type)) return { ch: '\u2192', cls: 'as' };
    if (type === 'item.edit' || type === 'comment.edit') return { ch: '\u270e', cls: 'ed' };
    return { ch: '\u25cf', cls: '' };
  }
  function sysKindKey(type) { return SYS_KIND_KEY[type] || "js.tk.tr.k.misc"; }
  function runAuthorsText(events) {
    var ids = [];
    events.forEach(function (n) { if (n.member && ids.indexOf(n.member) < 0) ids.push(n.member); });
    if (!ids.length) return '';
    return ids.length === 1 ? nm(ids[0]) : wsTn("js.tk.tr.others", ids.length - 1, nm(ids[0]));
  }
  function runKindsText(events) {
    var order = [], counts = {};
    events.forEach(function (n) {
      var k = sysKindKey(n.type);
      if (!counts[k]) order.push(k);
      counts[k] = (counts[k] || 0) + 1;
    });
    return order.map(function (k) { return wsT(k) + ' ' + counts[k]; }).join(', ');
  }
  function plainTextOfHtml(html) {
    return String(html || '').replace(/<[^>]+>/g, '').replace(/&quot;/g, '"').replace(/&#39;/g, "'")
      .replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&middot;/g, '\u00b7').replace(/&rarr;/g, '\u2192')
      .replace(/&ldquo;/g, '\u201c').replace(/&rdquo;/g, '\u201d').replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
  }
  function threadFoldMap(itemId) {
    var key = ui.store + '|' + itemId;
    ui.trfold = ui.trfold || {};
    return (ui.trfold[key] = ui.trfold[key] || Object.create(null));
  }
  function toggleThreadRun(runId) {
    var it = ui.item && VS && VS.items[ui.item];
    if (!it || !runId) return;
    var evs = it.thread.map(function (id) { return EV[id]; }).filter(Boolean);
    var run = groupThreadEvents(evs, it.id).filter(function (g) { return g.kind === 'run' && g.id === runId; })[0];
    if (!run) return;
    var fm = threadFoldMap(it.id);
    setRunCollapsed(fm, runId, !isRunCollapsed(run, fm));
    render();
  }
  function toggleThreadAll(wantOpen) {
    var it = ui.item && VS && VS.items[ui.item];
    if (!it) return;
    var evs = it.thread.map(function (id) { return EV[id]; }).filter(Boolean);
    setAllRunsCollapsed(groupThreadEvents(evs, it.id), threadFoldMap(it.id), !wantOpen);
    render();
  }
  function sysLineHtml(n, it, opts) {
    var desc = describe(n, n.parentThread === it.id ? 'parent' : true), gl = sysGlyph(n.type);
    var stCls = opts.statusBreak ? ' st-break' + (n.payload && n.payload.status ? ' tr-st-' + esc(n.payload.status) : '') : '';
    var cls = 'tr-sl' + (opts.inRun ? '' : ' wide') + (opts.sameAuthor ? ' same' : '') + stCls +
      (n.status !== 'applied' ? ' ' + n.status : '') + (n.markers && n.markers.length ? ' concm' : '') +
      (n.origin && n.origin !== 'human' ? ' agent' : '');
    var full = plainTextOfHtml(whoName(n.member) + ' ' + desc);
    return '<li class="' + cls + '"' + attr('ev', n.id) + tipAttr(n.alias) + '>' +
      '<span class="tr-t">' + esc(opts.inRun ? fmtTime(n.ts) : fmtTs(n.ts)) + '</span>' +
      '<span class="tr-g' + (gl.cls ? ' ' + gl.cls : '') + '" aria-hidden="true">' + gl.ch + '</span>' +
      '<span class="tr-x" title="' + esc(full) + '"><span class="tr-who">' + whoName(n.member) + '</span>' + originChip(n.origin) + desc + flags(n) + '</span>' +
      (n.reason ? '<span class="reason">' + esc(n.reason) + '</span>' : '') + markerHtml(n) + supHtml(n) + '</li>';
  }
  function threadRunHtml(run, it, foldMap) {
    var shut = isRunCollapsed(run, foldMap), cnt = wsTn("js.tk.tr.count", run.events.length);
    var who = runAuthorsText(run.events), kinds = runKindsText(run.events);
    var range = fmtRunRange(run.events, false), fullRange = fmtRunRange(run.events, true);
    var tip = wsT(shut ? "js.tk.tr.tip.open" : "js.tk.tr.tip.close", fullRange);
    var hdr = '<span class="tr-n">' + esc(cnt) + '</span>' + (fullRange ? ' &middot; <span class="tr-t">' + esc(fullRange) + '</span>' : '');
    var sum = ['<span class="tr-n">' + esc(cnt) + '</span>'];
    if (who) sum.push(esc(who));
    if (kinds) sum.push(esc(kinds));
    if (range) sum.push('<span class="tr-t">' + esc(range) + '</span>');
    var rows = run.events.map(function (n, idx) {
      return sysLineHtml(n, it, { inRun: true, sameAuthor: idx > 0 && run.events[idx - 1].member === n.member, statusBreak: false });
    }).join('');
    return '<li class="tr-run' + (shut ? ' shut' : '') + '"' + attr('run', run.id) + attr('n', run.events.length) + '>' +
      '<div class="tr-rs"><button type="button"' + attr('act', 'trfold') + attr('run', run.id) + ' aria-expanded="' + (!shut) + '"' + tipAttr(tip) + '>' +
      '<span class="tr-ar" aria-hidden="true">&#9656;</span><span class="tr-hdr">' + hdr + '</span><span class="tr-sum">' + sum.join(' &middot; ') + '</span>' +
      '<span class="grow"></span><span class="tr-tw"><span class="tr-lbl-open">' + wsT("js.tk.tr.expand") + '</span><span class="tr-lbl-close">' + wsT("js.tk.tr.collapse") + '</span></span>' +
      '</button></div><ul>' + rows + '</ul></li>';
  }
  function threadSectionHtml(v, it) {
    var evs = it.thread.map(function (id) { return EV[id]; }).filter(Boolean);
    var groups = groupThreadEvents(evs, it.id), fm = threadFoldMap(it.id);
    var hasRuns = groups.some(function (g) { return g.kind === 'run'; });
    var anyShut = hasRuns && hasCollapsedRun(groups, fm);
    var allBtn = hasRuns ? '<span class="grow"></span><button type="button" class="tr-all"' + attr('act', 'trfold-all') + attr('all', anyShut ? 'open' : 'shut') + '>' + wsT(anyShut ? "js.tk.tr.expandall" : "js.tk.tr.collapseall") + '</button>' : '';
    return '<section class="iw-thread"><h3 class="prom">' + wsT("js.tk.win.thread") + ' <span class="cnt">' + evs.length + '</span>' + allBtn + '</h3><ul class="timeline">' +
      groups.map(function (g) {
        if (g.kind === 'comment') return commentHtml(g.ev, v, it);
        if (g.kind === 'run') return threadRunHtml(g, it, fm);
        return sysLineHtml(g.ev, it, { inRun: false, sameAuthor: false, statusBreak: g.kind === 'status' });
      }).join('') + '</ul></section>';
  }
  // The edit mode (ui.iedit) turns the title and the body into fields in place: Enter in the
  // title or Cmd/Ctrl+Enter in the body saves, Esc cancels.
  function windowHtml(v, it) {
    var recs = it.assignments.map(A), up = ancestorsOf(it), ed = ui.iedit && ui.iedit.item === it.id ? ui.iedit : null;
    var delSum = itemDeletedOrgSummary(it, VS.rules, VS.orgs, v);
    var cleanupChip = delSum.needsCleanup ? '<span class="chip flt"' + tipAttr(wsT("js.tk.iw.cleanup.tip")) + '>' + esc(wsT("js.tk.iw.cleanup")) + '</span>' : '';
    var h = '<div class="iw-top">' + (up.length ? '<nav class="iw-crumb" aria-label="' + wsT("js.tk.win.parents") + '">' + up.map(function (k) { return '<a href="#"' + attr('item', k) + '>' + esc(VS.items[k].title) + '</a>'; }).join('<span aria-hidden="true">&rsaquo;</span>') + '</nav>' : '') +
      '<div class="iw-head"' + attr('mitem', it.id) + attr('rk', 'iw:' + it.id) + '>' + stBtn(stKey(it), it) +
      (ed ? '<h2 id="iw-title" class="iw-edt"><input type="text" id="iw-etitle" data-keep autocomplete="off" value="' + esc(ed.title) + '" aria-label="' + wsT("js.tk.form.title") + '"></h2>' : '<h2 id="iw-title">' + esc(it.title) + '</h2>') +
      headActs(it) + moreBtn(it.id, 'iw-more', true) +
      '<button type="button" class="ia iw-x" data-act="win-close" aria-label="' + wsT("js.tk.win.close") + '"' + tipAttr(wsT("js.tk.win.close")) + '><svg class="i"><use href="#tki-x"/></svg></button></div>' +
      '<div class="iw-chips">' + kindChip(it) + idCopyBtn(it) + (it.kind === 'topic' ? '' : stChip(it.status) + (canEdit(it) ? '' : prChip(it)) + dueChip(it) + rollupHtml(it)) + openChip(it) + cleanupChip + labelChips(it, 'lsearch') + warnHtml(it) + '</div></div>';
    h += '<div class="iw-grid"><div class="iw-main">';
    if (ed) h += '<div class="iw-body iw-edit">' + editorHtml('iw-ebody', { value: ed.body, rows: 5, label: wsT("js.tk.form.body"), pv: 'sh-body' }) +
      '<input type="text" id="iw-eproj" data-keep autocomplete="off" value="' + esc(ed.project) + '" placeholder="' + wsT("js.tk.form.project") + '" aria-label="' + wsT("js.tk.form.project") + '">' + labelPickHtml(ed) +
      (ed.restored ? '<div class="muted" role="status">Draft restored ' + btn('iedit-discard', 'Discard draft', {}) + '</div>' : '') +
      '<div class="tb">' + btn('iedit-save', wsT("js.tk.dlg.save"), {}, 'primary') + btn('iedit-x', wsT("js.tk.dlg.cancel"), {}) + '<span class="muted">' + wsT("js.tk.edit.hint") + '</span></div></div>';
    else if (it.body || it.mentions.length || it.attachments.length)
      h += '<div class="iw-body">' + (it.body ? textBlock('sh-body', 'items', it.id, it.body, attr('focus', 'body')) : '') + mentionChips(it.mentions) + attChips(it.attachments, true) + '</div>';
    h += subtasksHtml(it) + backrefsHtml(it);
    h += threadSectionHtml(v, it);

    // composer: a comment (optionally a quote reply); the status moved to the header's menu.
    // The box carries the @ button (bottom left) and the send button (bottom right); Cmd/Ctrl+Enter sends.
    // Typing @ (or the button) opens the member suggestion popup at the caret (see mentionSync).
    // The box is the shared editor (editorHtml) with the bar below its text.
    var rt = ui.replyTo && VS.comments[ui.replyTo] && VS.comments[ui.replyTo].item === it.id ? VS.comments[ui.replyTo] : null;
    var send = wsT("js.tk.composer.send", MAC ? '⌘Enter' : 'Ctrl+Enter');
    h += '<div class="composer2">' + (it.hidden ? '<span class="muted">' + wsT("js.tk.composer.hidden") + '</span>' : '') +
      (rt ? '<div class="replying">' + wsT("js.tk.composer.replying", esc(alias(rt.id)), esc(nm(rt.author)), esc(String(rt.body).slice(0, 70))) + ' ' + btn('reply-x', 'x', {}) + '</div>' : '') +
      draftHtml() +
      editorHtml('cbox', { value: ui.comment, cls: 'cbox', rows: 2, placeholder: wsT("js.tk.composer.placeholder", esc(nm(v))), pv: 'ctext', foot: '<div class="cbar">' +
      '<button type="button" id="cmention" class="cat"' + attr('act', 'mention') + ' aria-label="' + wsT("js.tk.composer.mention") + '"' + tipAttr(wsT("js.tk.composer.mention.tip")) + '>@</button>' +
      (CAPS.origin ? '<select id="corigin" title="' + wsT("js.tk.origin") + '"><option value="human">' + wsT("js.tk.origin.human") + '</option><option value="agent">' + wsT("js.tk.origin.agent") + '</option><option value="agent-auto">' + wsT("js.tk.origin.auto") + '</option></select>' : '') +
      '<span class="grow"></span><button type="button" class="csend" id="tkcsend"' + attr('act', 'comment') + attr('item', it.id) + ' aria-label="' + esc(send) + '"' + tipAttr(send) + '><svg class="i"><use href="#tki-send"/></svg></button></div>' }) +
      // with caps.attach, attachment metadata typed in by hand (a stand-in oid is computed)
      (CAPS.attach ? '<div class="cextra"><input id="catt-name" type="text" placeholder="' + wsT("js.tk.composer.attname") + '"><input id="catt-size" type="number" min="0" placeholder="' + wsT("js.tk.composer.attsize") + '">' +
      btn('att-add', wsT("js.tk.composer.attach"), {}) + '<span class="muted">' + wsT("js.tk.composer.limit", fmtSize(VS.attachments.max_bytes)) + '</span></div>' : '') + '</div>';
    h += '</div><div class="iw-side">' + propertyCard(it) + assigneesHtml(v, it, recs) + ccHtml(it) + takeHtml(v, it) + '</div></div>';
    return h;
  }
  // The header's common actions, left of the "⋯" menu: the viewer's status as a segmented control
  // (applies on click, no note; the menu keeps the status-with-note part), the priority chip (it
  // opens the menu's priority step; the chip row's read-only priority chip gives way to it), then
  // "add subtask" and "hand off" as icon buttons. Each shows under the same condition the menu uses.
  function headActs(it) {
    var mine = !it.hidden && mineLive(it), r = canStatus(it) && mine, h = '';
    if (r) {
      h += '<div class="iw-seg" role="group" aria-label="' + wsT("js.tk.prop.status") + '">' + ownStatusOpts(r).map(function (o) {
        // a disabled button shows no tooltip of its own, so the reason rides on a wrapper
        var b = '<button type="button" class="sg"' + attr('act', 'hstatus') + attr('item', it.id) + attr('status', o.s) + ' aria-pressed="' + (o.s === r.status) + '" aria-label="' + esc(o.label) + '"' + (o.dis ? ' disabled' : tipAttr(o.label)) + '>' +
          SI.svg(o.s) + '<span class="sl">' + esc(o.label) + '</span></button>';
        return o.dis ? '<span class="sgw"' + tipAttr(o.label + ': ' + o.why) + '>' + b + '</span>' : b;
      }).join('') + '</div>';
    }
    if (canEdit(it) && it.kind !== 'topic') {
      var lv = it.priorityLevel, d = VS.priority.default, pt = wsT("js.tk.win.pri", it.priorityName) + priStored(it);
      h += '<button type="button" class="hpri' + (lv > d ? ' hi' : lv < d ? ' lo' : '') + '"' + attr('act', 'pri') + attr('item', it.id) + ' aria-haspopup="menu" aria-label="' + esc(pt) + '"' + tipAttr(pt) + '>' +
        '<svg class="i"><use href="#tki-flag"/></svg><span>' + esc(it.priorityName) + '</span></button>';
    }
    if (canSplit(it)) h += '<button type="button" class="ia"' + attr('act', 'hsub') + attr('item', it.id) + ' aria-label="' + esc(wsT("js.tk.menu.sub")) + '"' + tipAttr(wsT("js.tk.menu.sub")) + '><svg class="i"><use href="#tki-plus"/></svg></button>';
    if (mine && !wrapped(mine.status) && !mine.fallback) h += '<button type="button" class="ia"' + attr('act', 'handoff') + attr('item', it.id) + ' aria-haspopup="menu" aria-label="' + esc(wsT("js.tk.act.handoff")) + '"' + tipAttr(wsT("js.tk.act.handoff")) + '><svg class="i"><use href="#tki-handoff"/></svg></button>';
    if (canUnhide(it)) h += btn('iunhide', esc(it.author === VS.viewer.member ? wsT("js.tk.act.unhide") : wsT("js.tk.act.unhide.admin")), { item: it.id }, 'primary');
    return h ? '<div class="iw-acts">' + h + '</div>' : '';
  }
  // The item window's id button: "<kind> ID" copies the item's id (its tooltip) and says so for a moment.
  function idCopyBtn(it) {
    return '<button type="button" class="idcopy"' + attr('act', 'idcopy') + attr('id', it.alias) + ' aria-label="' + wsT("js.tk.win.idcopy.aria", esc(kindName(it.kind)), esc(it.alias)) + '"' + tipAttr(it.alias) + '>' +
      '<svg class="i"><use href="#tki-copy"/></svg><span>' + wsT("js.tk.win.idcopy", esc(kindName(it.kind))) + '</span></button>';
  }
  // Clipboard write; a page served over plain http (LAN) has no navigator.clipboard, so a
  // selected textarea and execCommand stand in. near is where the textarea goes: the rest
  // of the page is inert while the item window is open.
  function copyText(text, near, done) {
    function legacy() {
      var ta = document.createElement('textarea');
      ta.value = text; ta.setAttribute('readonly', ''); ta.style.position = 'fixed'; ta.style.opacity = '0';
      near.appendChild(ta); ta.select();
      var ok = false;
      try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
      ta.remove(); near.focus();
      done(ok);
    }
    if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(text).then(function () { done(true); }, legacy);
    else legacy();
  }
  function copyId(a) {
    copyText(a.getAttribute('data-id'), a.parentNode, function (ok) {
      if (!ok) return toast(esc(wsT("js.tk.win.copyfail")));
      var span = a.querySelector('span'), was = span.innerHTML;
      span.textContent = wsT("js.tk.win.copied"); a.classList.add('done');
      setTimeout(function () { if (a.isConnected) { span.innerHTML = was; a.classList.remove('done'); } }, 1200);
    });
  }
  // the attachments drafted for the next post; a picked mention shows as its @id in the text itself
  function draftHtml() {
    if (!ui.adraft.length) return '';
    return '<div class="cdraft">' +
      ui.adraft.map(function (x, i) { return '<span class="chip att">' + wsT("js.tk.att.file", esc(x.name), fmtSize(x.size)) + '</span>' + btn('att-x', 'x', { idx: i }); }).join('') +
      '<span class="muted">' + wsT("js.tk.composer.draft") + '</span></div>';
  }
  // A stand-in for the sha256 of the content: the drafted attachment has no content, so it hashes
  // the name and size into 64 hex digits. The real client hashes the file.
  function mockOid(s) {
    var h = '', x = 2166136261;
    for (var r = 0; r < 8; r++) { for (var i = 0; i < s.length; i++) x = Math.imul(x ^ s.charCodeAt(i) ^ r, 16777619) >>> 0; h += ('0000000' + x.toString(16)).slice(-8); }
    return h;
  }
  var MIME = { png: 'image/png', jpg: 'image/jpeg', pdf: 'application/pdf', txt: 'text/plain', zip: 'application/zip', zst: 'application/zstd', md: 'text/markdown' };
  function mimeOf(name) { return MIME[String(name).split('.').pop().toLowerCase()] || 'application/octet-stream'; }
  // A token in a text: tok with no word character, dot, hyphen, @, or # joined before it, and no word
  // character, hyphen, or # (or a dot that goes on into a word) after it, so @maya is not kept
  // by @mayan and #maya.pc-5 is not #maya.pc-50, while a sentence's closing dot is not part of it.
  function hasToken(body, tok) {
    var s = String(body), i = -1;
    while ((i = s.indexOf(tok, i + 1)) >= 0) {
      var b = s.charAt(i - 1), a = s.charAt(i + tok.length);
      if (!/[\w.@#-]/.test(b) && !/[\w#-]/.test(a) && !(a === '.' && /\w/.test(s.charAt(i + tok.length + 1)))) return true;
    }
    return false;
  }
  // An edit of a body keeps the mentions whose @id is still in the text and every attachment.
  function keptMentions(ids, body) { return listOf(ids).filter(function (id) { return hasToken(body, '@' + id); }); }
  // the stored mentions plus the ones an edit picked with @, each once
  function withPicks(ids, picks) { var out = listOf(ids).slice(); listOf(picks).forEach(function (id) { if (out.indexOf(id) < 0) out.push(id); }); return out; }
  // (531) The items a text references: each #<alias> (or #<item id>) token that names an item of the
  // store, in text order. A write carries them as refs, so a ref lasts while its token stays in
  // the text; the composer's # popup only types the token. A token ending in dots or hyphens is
  // also tried without them (the sentence's own punctuation).
  var REF_TOK = /(^|[^\w.@#-])#(\w[\w.-]*(?:#\d+)?)/g;
  function refItem(k, map) {
    var id;
    while (!(id = k.indexOf('#') > 0 ? (VS.items[k] ? k : null) : map[k] || null) && /[.-]$/.test(k)) k = k.slice(0, -1);
    return id ? { id: id, tok: k } : null;
  }
  function aliasMap() { var m = {}; Object.keys(VS.items).forEach(function (id) { m[VS.items[id].alias] = id; }); return m; }
  function refsIn(text) {
    var out = [], map = aliasMap(), m;
    REF_TOK.lastIndex = 0;
    while ((m = REF_TOK.exec(String(text)))) { var r = refItem(m[2], map); if (r && out.indexOf(r.id) < 0) out.push(r.id); }
    return out;
  }
  // The same tokens in escaped text as links that open the item, its title as the tooltip.
  function refLinks(h) {
    var map = null;
    return h.replace(REF_TOK, function (m, pre, key) {
      var r = refItem(key, map = map || aliasMap());
      if (!r) return m;
      return pre + '<a href="#" class="iref"' + attr('item', r.id) + tipAttr(VS.items[r.id].title) + '>#' + esc(r.tok) + '</a>' + key.slice(r.tok.length);
    });
  }
  // In the daemon's rendered markdown: the text nodes outside links and code.
  function refLinksHtml(h) {
    if (h.indexOf('#') < 0) return h;
    var t = document.createElement('template'), w, n, ns = [];
    t.innerHTML = h;
    w = document.createTreeWalker(t.content, NodeFilter.SHOW_TEXT);
    while ((n = w.nextNode())) if (n.nodeValue.indexOf('#') >= 0 && !(n.parentElement && n.parentElement.closest('a, code, pre'))) ns.push(n);
    ns.forEach(function (x) {
      var e = esc(x.nodeValue), r = refLinks(e);
      if (r === e) return;
      var sp = document.createElement('span'), f = document.createDocumentFragment();
      sp.innerHTML = r;
      while (sp.firstChild) f.appendChild(sp.firstChild);
      x.parentNode.replaceChild(f, x);
    });
    return t.innerHTML;
  }

