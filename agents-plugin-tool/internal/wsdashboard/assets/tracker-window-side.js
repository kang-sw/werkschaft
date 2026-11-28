  // ------------------------------------------------------------ item window

  function commentHtml(n, v, it) {
    var p = n.payload, c = VS.comments[n.id] || {}, body = c.body != null ? c.body : p.body, reply = '', sh = showHidden(), hidShown = !!(c.hidden && sh);
    if (p.reply_to) {
      var q = VS.comments[p.reply_to] || (EV[p.reply_to] && { author: EV[p.reply_to].member, body: EV[p.reply_to].payload.body });
      reply = '<div class="quote"' + tipAttr(alias(p.reply_to)) + '>&#8617; ' + (q ? '<b>' + whoName(q.author) + '</b>: ' + (q.hidden && !sh ? '<i>' + wsT("js.tk.cmt.hiddenq") + '</i>' : esc(String(q.body).slice(0, 90))) : '') + '</div>';
    }
    var acts = '';
    if (n.status === 'applied' && !c.hidden && !it.hidden) {
      acts += btn('reply', wsT("js.tk.cmt.reply"), { cid: n.id });
      if (n.member === v) acts += btn('cedit', wsT("js.tk.cmt.edit"), { cid: n.id }) + btn('chide', wsT("js.tk.cmt.hide"), { cid: n.id });
    } else if (hidShown && n.status === 'applied' && c.canUnhide) {
      acts += btn('cunhide', wsT("js.tk.cmt.unhide"), { cid: n.id }, 'tk-unhide');
    }
    var live = n.status === 'applied' && !!VS.comments[n.id], ed = ui.cedit && ui.cedit.cid === n.id && live && !c.hidden;
    if (ed) acts = '';
    // an own comment being edited in place (ui.cedit): Cmd/Ctrl+Enter saves, Esc cancels
    var txt = ed ? '<div class="cedit">' + editorHtml('tkcedit', { value: ui.cedit.body, rows: 3, label: wsT("js.tk.cmt.edit"), pv: 'ctext' }) + '<div class="tb">' +
      btn('cedit-save', wsT("js.tk.dlg.save"), {}, 'primary') + btn('cedit-x', wsT("js.tk.dlg.cancel"), {}) + '<span class="muted">' + wsT("js.tk.cedit.hint", MAC ? '⌘Enter' : 'Ctrl+Enter') + '</span></div></div>' + mentionChips(c.mentions) + attChips(c.attachments, true) : (c.hidden && !sh) ? '<div class="hiddenc">' + wsT("js.tk.cmt.hidden", esc(alias(c.hidden))) + '<details><summary>' + wsT("js.tk.cmt.history") + '</summary>' + esc(body) + '</details></div>' :
      textBlock('ctext', 'comments', n.id, body) + mentionChips(live ? c.mentions : p.mentions) + attChips(live ? c.attachments : p.attachments, live);
    return '<li class="cmt' + (n.status !== 'applied' ? ' ' + n.status : '') + (n.markers.length ? ' concm' : '') + (n.member === v ? ' mine' : '') + (hidShown ? ' tk-hidden' : '') + '"' + attr('ev', n.id) + tipAttr(n.alias) + '>' +
      '<div class="ch"><b>' + whoName(n.member) + '</b>' + originChip(n.origin) + '<span class="when">' + esc(fmtTs(n.ts)) + '</span>' +
      (hidShown ? '<span class="chip hid">' + wsT("js.tk.chip.hidden") + '</span>' : '') +
      (c.edited ? '<span class="chip">' + wsT("js.tk.cmt.edited") + '</span>' : '') + flags(n) + '<span class="grow"></span>' + acts + '</div>' + reply + txt +
      (n.reason ? '<span class="reason">' + esc(n.reason) + '</span>' : '') + markerHtml(n) + supHtml(n) + '</li>';
  }

  // The item window: what the thread sheet and the row detail overlay held, in a
  // centred window over the page. Its actions are the header's context menu (the "⋯"
  // button, a right-click on the header, the status icon); no button row stands between
  // the header and the body. The assignees table keeps its per-assignee actions.
  // What an event refers to inside the open item window, found by the event's type:
  // a comment (added, edited, or hidden) -> that comment; a status, close, confirm, reject,
  // or reopen -> that assignee's row in Assignees; an assignment or handoff -> the holders
  // line of the property card; an accept -> the accepter's row; a decline, return, or unassign ->
  // the assignees row that ended (the holders line no longer lists it), or that member's row when
  // the list hid the ended record (visibleRecs); a CC add or removal -> that member's CC row, else
  // the CC section; a body edit or the
  // item's creation -> the body; an edit that only adds attachments -> the first new chip.
  // Anything else falls back to its own line in the thread, and null when the window has none.
  function focusTarget(root, evId) {
    var e = EV[evId];
    if (!e) return null;
    var p = e.payload || {}, by = function (sel, id) { return root.querySelector('[' + sel + '="' + CSS.escape(id) + '"]'); }, holders = root.querySelector('[data-focus="holders"]'), el = null;
    if (e.type === 'comment.add') el = by('data-ev', e.id);
    else if (e.type === 'comment.edit' || e.type === 'comment.hide' || e.type === 'comment.unhide') el = by('data-ev', p.comment);
    else if (STATUS_EV[e.type]) el = by('data-hmember', assigneeOf(e)) || holders;
    else if (e.type === 'item.assign' || e.type === 'item.handoff' || e.type === 'item.claim' || e.type === 'item.approve') el = holders;
    else if (e.type === 'item.request' || e.type === 'item.deny' || e.type === 'item.unrequest') el = by('data-req', e.type === 'item.request' ? e.id : p.request);
    else if (e.type === 'item.open' || e.type === 'item.unopen') el = root.querySelector('[data-focus="opening"]');
    else if (e.type === 'item.cc' || e.type === 'item.uncc') el = by('data-ccmember', p.member) || root.querySelector('[data-focus="cc"]');
    else if (e.type === 'item.cc_org' || e.type === 'item.uncc_org') el = by('data-ccorg', p.org) || root.querySelector('[data-focus="cc"]');
    else if (e.type === 'item.accept') el = by('data-hmember', e.member) || holders;
    else if (e.type === 'item.decline' || e.type === 'item.return' || e.type === 'item.unassign') {
      var gone = vals(VS.assignments).filter(function (r) { return r.ended && r.ended.id === e.id; })[0];
      el = gone && (by('data-rec', gone.id) || by('data-hmember', gone.to));
    }
    else if (e.type === 'item.create' || e.type === 'item.edit') {
      var atts = listOf(p.attachments).filter(function (x) { return x && x.oid; });
      el = !('body' in p) && atts.length ? by('data-oid', atts[0].oid) : root.querySelector('[data-focus="body"]');
    }
    el = el || by('data-ev', e.id);
    if (el && el.closest('.arow.more') && ui.aopen !== ui.item) { // the target sits in the folded rows: expand them
      ui.aopen = ui.item;
      var lst = root.querySelector('.alist'), tg = root.querySelector('[data-act="afold"]');
      if (lst) lst.classList.remove('folded');
      if (tg) tg.textContent = wsT("js.tk.asg.fewer");
    }
    var grpEl = el && el.closest('.arow.grp.shut');
    if (grpEl) { // the target sits inside a collapsed org group: expand it
      var gkey = grpEl.getAttribute('data-orgkey');
      if (gkey && ui.item) ui.iwOrgFold[ui.store + '|' + ui.item + '|' + gkey] = true;
      grpEl.classList.remove('shut');
      var gb = grpEl.querySelector('.tk-iw-fold');
      if (gb) gb.setAttribute('aria-expanded', 'true');
    }
    var runEl = el && el.closest('.tr-run.shut');
    if (runEl) { // the target sits in a collapsed thread run: expand it
      var rid = runEl.getAttribute('data-run');
      if (rid && ui.item) setRunCollapsed(threadFoldMap(ui.item), rid, false);
      runEl.classList.remove('shut');
      var rb = runEl.querySelector('.tr-rs button');
      if (rb) rb.setAttribute('aria-expanded', 'true');
    }
    return el;
  }
  // The item window's parts. The window is a header (title, chips, actions) over two
  // columns: the main one (body, subtasks, thread, composer) and a narrow side one (the property
  // card, the assignees). Below 820px of window width it is one column, in the order header ->
  // property card -> body -> subtasks -> assignees -> thread -> composer (CSS `order`).
  // How far up the lead chain a member is: 0 for a root, 1 for a root's follower, and so on.
  function leadDepth(id) {
    var d = 0, m = VS.members[id];
    while (m && (m.leads || [])[0] && d < 50) { d++; m = VS.members[m.leads[0]]; }
    return d;
  }
  var A_SHOWN = 4; // assignee rows shown before the "N more" toggle
  // The holders in one line: the count, then the live statuses other than todo, then pending.
  function holdersSummary(it) {
    var hs = holders(it), c = {}, parts = [];
    if (!hs.length) return '<span class="muted">' + wsT("js.tk.row.unassigned") + '</span>';
    hs.forEach(function (r) { var k = r.state === 'pending' ? 'pending' : r.status; c[k] = (c[k] || 0) + 1; });
    ['blocked', 'doing', 'in-review', 'done', 'dropped', 'pending'].forEach(function (k) { if (c[k]) parts.push(esc(SI.info(k).label) + ' ' + c[k]); });
    return '<b>' + hs.length + '</b>' + parts.map(function (x) { return ' <span class="muted">&middot;</span> ' + x; }).join('');
  }
  function ancestorsOf(it) {
    var out = [], cur = it.parent;
    while (cur && VS.items[cur] && out.length < 50) { out.unshift(cur); cur = VS.items[cur].parent; }
    return out;
  }
  // The property card's labels: an editor's are a button that opens the item menu's labels step
  // (labelStepHtml), where a toggle writes at once; anyone else's only show.
  function labelsProp(it) {
    var cs = labelChips(it);
    if (!canEdit(it)) return cs || '<span class="muted">-</span>';
    var names = (it.labels || []).map(labelOf).filter(Boolean).map(function (l) { return l.name; }).join(', '), t = wsT("js.tk.prop.labels.edit");
    return '<button type="button" class="plab" id="iw-plabels"' + attr('act', 'labels') + attr('item', it.id) + ' aria-haspopup="menu" aria-label="' + esc(names ? t + ': ' + names : t) + '"' + tipAttr(t) + '>' +
      (cs || '<span class="muted">' + wsT("js.tk.prop.labels.add") + '</span>') + '</button>';
  }
  function propertyCard(it) {
    var hs = holders(it), topic = it.kind === 'topic';
    return '<section class="pcard" aria-label="' + wsT("js.tk.prop.aria") + '"><h3>' + wsT("js.tk.prop.title") + '</h3><dl>' +
      '<dt>' + wsT("js.tk.prop.status") + '</dt><dd>' + (topic ? '<span class="muted">' + wsT("js.tk.prop.topic") + '</span>' : esc(SI.info(it.status).label) + ' <span class="muted">' + esc(SI.info(it.status).desc) + '</span>') + '</dd>' +
      '<dt>' + wsT("js.tk.prop.kind") + '</dt><dd>' + esc(kindName(it.kind)) + (it.pending.length ? ' <span class="muted">' + wsT("js.tk.prop.pending") + '</span>' : '') + (it.hidden ? ' <span class="muted">' + wsT("js.tk.prop.hidden") + '</span>' : '') + '</dd>' +
      (topic ? '<dt>' + wsT("js.tk.prop.holder") + '</dt><dd' + attr('focus', 'holders') + '>' + (holderNames(it) || '<span class="muted">' + wsT("js.tk.row.unassigned") + '</span>') + '</dd>' :
        '<dt>' + wsT("js.tk.prop.holders") + '</dt><dd' + attr('focus', 'holders') + '>' + holdersSummary(it) + '</dd>') +
      (it.chain.length > 1 ? '<dt>' + wsT("js.tk.prop.path") + '</dt><dd>' + esc(it.chain.join(' > ')) + '</dd>' : '') +
      (topic ? '' : '<dt>' + wsT("js.tk.prop.due") + '</dt><dd>' + (it.due || it.start ? esc(it.start && it.due ? it.start + ' – ' + it.due : it.due || wsT("js.tk.due.from", it.start)) : '<span class="muted">-</span>') + '</dd>') +
      '<dt>' + wsT("js.tk.prop.creator") + '</dt><dd>' + whoName(it.author) + (VS.members[it.author] && VS.members[it.author].admin ? ' <span class="chip admin">' + wsT("js.tk.team.admin") + '</span>' : '') + '</dd>' +
      '<dt>' + wsT("js.tk.prop.project") + '</dt><dd>' + (it.project ? esc(it.project) : '<span class="muted">-</span>') + '</dd>' +
      '<dt>' + wsT("js.tk.prop.labels") + '</dt><dd>' + labelsProp(it) + '</dd>' +
      '<dt>' + wsT("js.tk.prop.parent") + '</dt><dd>' + (it.parent ? itemRef(it.parent) + ' ' + esc((VS.items[it.parent] || {}).title || '') : '<span class="muted">-</span>') + '</dd>' +
      '<dt>' + wsT("js.tk.prop.id") + '</dt><dd><code>' + esc(it.id) + '</code></dd>' +
      '<dt>' + wsT("js.tk.prop.dates") + '</dt><dd>' + wsT("js.tk.row.created", esc(fmtTs(it.ts))) + (it.edited ? '<br>' + wsT("js.tk.row.edited", esc(fmtTs(it.edited.ts))) : '') + '<br>' + wsT("js.tk.row.activity", esc(fmtTs(it.lastActivity))) + '</dd></dl></section>';
  }
  // Assignees: at most A_SHOWN rows, the highest in the lead chain first (shallowest lead depth;
  // then live before ended, then display name, then assignment order). What every row shares (the
  // provenance text and the close rule) is written once in the header; a row adds only what
  // differs. The rows past A_SHOWN are in the markup, hidden until the "N more" toggle (ui.aopen).
  // The assignees card's "+": who may assign sees it (the menu's rule: the creator, and on a topic
  // only while nobody holds it, as the store refuses a second holder). It opens the assign
  // popover (asgHtml, the item menu's assign step) anchored at itself.
  function canAssign(it, v) { return it.author === v && !it.hidden && (it.kind !== 'topic' || !holders(it).length); }
  function assignAddBtn(it, v) {
    if (!canAssign(it, v)) return '';
    return '<button type="button" class="ia a-add"' + attr('act', 'asg-add') + attr('item', it.id) + ' aria-haspopup="dialog" aria-label="' + esc(wsT("js.tk.act.assign")) + '"' + tipAttr(wsT("js.tk.act.assign")) + '><svg class="i"><use href="#tki-plus"/></svg></button>';
  }
  function openAssign(id, anchor) { itemMenu(id, anchor, null, { step: 'assign' }); }
  // A remove-a-person action on an assignee row (unassign, withdraw): a small red minus badge.
  function rmBadge(label, r) {
    return '<button type="button" class="rmb"' + attr('act', 'unassign') + attr('item', r.item) + attr('who', r.to) + ' aria-label="' + esc(label) + '"' + tipAttr(label) + '><svg class="i"><use href="#tki-minus"/></svg></button>';
  }
  // The records the assignees list shows: every live or pending record, and for a member who
  // holds neither only that member's latest ended record (latest by the parsed end time, ties to
  // the later record), so unassigning and reassigning never stacks rows. The member is the
  // record's `to`. The fold keeps every ended record; only this list hides them.
  function visibleRecs(recs) {
    var on = {}, last = {};
    recs.forEach(function (r) { if (r.state === 'live' || r.state === 'pending') on[r.to] = true; });
    recs.forEach(function (r, i) {
      if (r.state === 'live' || r.state === 'pending' || on[r.to]) return;
      var t = Date.parse(r.ended && r.ended.ts), b = last[r.to];
      if (isNaN(t)) t = -Infinity;
      if (!b || t >= b.t) last[r.to] = { r: r, t: t };
    });
    return recs.filter(function (r) { return r.state === 'live' || r.state === 'pending' || (last[r.to] && last[r.to].r === r); });
  }
  function asgOrgGroupHtml(it, g, gRows, renderRecRow) {
    var gkey = 'a:' + g.rule.id, fk = ui.store + '|' + it.id + '|' + gkey;
    var isOpen = fk in ui.iwOrgFold ? ui.iwOrgFold[fk] : g.deleted;
    var tag = g.deleted ? '<span class="tk-org-dtag">' + esc(wsT("js.tk.org.tag.deleted")) + '</span>'
      : g.vacant ? '<span class="tk-org-vac">' + esc(wsT("js.tk.org.tag.vacant")) + '</span>'
      : g.pending ? '<span class="chip sm pend">' + esc(wsT("js.tk.st.pending")) + '</span>' : '';
    var rmTip = g.stayed.length
      ? wsT("js.tk.iw.asg.rmorg.keep", g.onlyThrough.length, g.stayed.length)
      : wsTn("js.tk.iw.asg.rmorg.tip", g.onlyThrough.length, g.org.name);
    var root = g.rule.assignRoot || g.rule.root || '';
    var rmBtn = g.canRemove
      ? '<button type="button" class="rmb"' + attr('act', 'unassign') + attr('item', it.id) + attr('rule', g.rule.id) + attr('root', root) + ' aria-label="' + esc(wsT("js.tk.iw.asg.rmorg.aria", g.org.name)) + '"' + tipAttr(rmTip) + '><svg class="i"><use href="#tki-minus"/></svg></button>'
      : '';
    var foldBtn = '<button type="button" class="tk-iw-fold"' + attr('act', 'iw-ofold') + attr('item', it.id) + attr('key', gkey) + ' aria-expanded="' + (isOpen ? 'true' : 'false') + '">' +
      esc(wsTn("js.tk.iw.org.members", gRows.length)) + ' <span class="arw">' + (isOpen ? '&#9662;' : '&#9656;') + '</span></button>';
    var delBar = '';
    if (g.deleted) {
      var noteTxt = g.canRemove ? wsT("js.tk.iw.org.del.asg") : wsT("js.tk.iw.org.del.asg.byother", nm(g.rule.by));
      var acts = (g.canRetarget ? '<button type="button" class="btn mini primary"' + attr('act', 'retarget-asg') + attr('item', it.id) + attr('rule', g.rule.id) + attr('root', root) + attr('org', g.orgId) + '>' + esc(wsT("js.tk.iw.retarget")) + '</button>' : '') +
        (g.canRemove ? '<button type="button" class="btn mini"' + attr('act', 'unassign') + attr('item', it.id) + attr('rule', g.rule.id) + attr('root', root) + '>' + esc(wsT("js.tk.iw.asg.rmrule")) + '</button>' : '');
      delBar = '<div class="ar-diff muted">' + esc(noteTxt) + '</div>' + (acts ? '<div class="atb">' + acts + '</div>' : '');
    }
    var sub = gRows.length ? '<ul class="tk-iw-sub">' + gRows.map(function (x) { return renderRecRow(x, false, false); }).join('') + '</ul>' : '';
    return '<li class="arow grp' + (g.deleted ? ' float' : '') + (isOpen ? '' : ' shut') + '"' + attr('orgkey', gkey) + attr('asgorg', g.orgId) + '>' +
      '<div class="ar-main"><span class="tk-org-badge' + (g.deleted ? ' gone' : '') + '">' + esc(g.org.name) + '</span>' + tag + '<span class="grow"></span>' + foldBtn + rmBtn + '</div>' +
      delBar + sub + '</li>';
  }
  function assigneesHtml(v, it, recs) {
    recs = visibleRecs(recs);
    if (!recs.length) {
      if (!itemOrgRules(it, VS.rules).length) return '<section class="iw-asg"><h3>' + wsT("js.tk.asg.title") + '<span class="grow"></span>' + assignAddBtn(it, v) + '</h3><div class="empty">' + wsT("js.tk.asg.none") + '</div></section>';
    }
    var topic = it.kind === 'topic'; // a topic's record is its holder: no completion, no status
    var orgGroups = itemOrgAssignInfo(it, VS.rules, VS.assignments, VS.orgs, VS.members, v, canAssign(it, v));
    var rows = recs.map(function (r, i) { return { r: r, i: i, d: leadDepth(r.to), on: r.state === 'live' || r.state === 'pending', src: source(r), cm: topic ? null : complText(r.completion) }; });
    rows.sort(function (a, b) { return (b.on - a.on) || (a.d - b.d) || nm(a.r.to).localeCompare(nm(b.r.to)) || (a.i - b.i); });
    function common(key) { // the most frequent value, when at least two rows hold it
      var n = {}, best = null;
      rows.forEach(function (x) { n[x[key]] = (n[x[key]] || 0) + 1; if (n[x[key]] > 1 && (best === null || n[x[key]] > n[best])) best = x[key]; });
      return best;
    }
    var cs = common('src'), cc = common('cm'), open = ui.aopen === it.id, hid = rows.length - A_SHOWN, reqT = {};
    reqTargets(it).forEach(function (r) { reqT[r.id] = true; });
    var head = cs !== null || cc !== null ? '<div class="a-common muted">' + [cs, cc].filter(function (x) { return x !== null; }).join(' &middot; ') + '</div>' : '';
    function renderRecRow(x, foldMore, personalTag) {
      var r = x.r, b = '', rm = '';
      if (r.state === 'live' && topic && r.to === v) {
        // the holder releases the topic (unassigns their own record) or hands it off
        if (!it.hidden) b += btn('unassign', wsT("js.tk.act.release"), { item: r.item, who: v }) + btn('handoff', esc(wsT("js.tk.act.handoff")), { item: r.item });
      } else if (r.state === 'live') {
        if ((r.by === v || r.to === v) && wrapped(r.status)) b += btn('note', wsT("js.tk.asg.reopen"), { item: r.item, who: r.to, op: 'item.reopen' });
        if (!it.hidden && canReview(r)) b += btn('confirm', esc(wsT("js.tk.act.confirm", nm(r.to))), { item: r.item, who: r.to }, 'primary') + btn('note', esc(wsT("js.tk.act.reject", nm(r.to))), { item: r.item, who: r.to, op: 'item.reject' });
        var wa = wrapAuth(it, r);
        if (wa) b += btn('wrap', esc(wsT(wa === 'sup' ? "js.tk.act.wrap" : "js.tk.act.drop", nm(r.to))), { item: r.item, who: r.to });
        var departed = (VS.members[r.to] || {}).removed || (VS.members[r.by] || {}).removed;
        // a fallback holding (nobody else holds the task) is not unassigned or handed off: assign instead
        if (!r.fallback && (r.by === v || (departed && VS.viewer.admin))) rm = rmBadge(r.by === v ? wsT("js.tk.asg.unassign") : wsT("js.tk.asg.unassign.admin"), r);
        if (VS.viewer.admin && r.to !== v && !wrapped(r.status) && !r.fallback && !it.hidden) b += btn('handoff', wsT("js.tk.asg.handoff.admin"), { item: r.item, who: r.to });
        if (reqT[r.id]) b += btn('request', esc(wsT("js.tk.asg.request")), { item: r.item, who: r.to });
      } else if (r.state === 'pending' && r.to === v && (r.by === v || r.sender === v)) rm = rmBadge(wsT("js.tk.asg.withdraw"), r);
      var note = r.note || r.answerNote, diff = [];
      if (x.src !== cs) diff.push(cs !== null && x.src.indexOf(cs) === 0 ? x.src.slice(cs.length).trim() : x.src);
      if (x.cm !== cc && x.cm !== null) diff.push(x.cm);
      return '<li class="arow' + (!x.on ? ' gone' : '') + (foldMore ? ' more' : '') + '"' + attr('rec', r.id) + attr('hmember', r.to) + '>' +
        '<div class="ar-main">' + avHtml(r.to, r.state === 'pending') + '<span class="ar-name">' + whoName(r.to) + '</span>' +
        (personalTag ? '<span class="ar-tag muted">' + esc(wsT("js.tk.iw.asg.personal")) + '</span>' : '') +
        '<span class="ar-st">' + (topic && r.state === 'live' && !r.ended ? '<span class="chip">' + wsT("js.tk.asg.holder") + '</span>' : recChip(r)) + (r.ended ? ' <span class="muted">' + esc(alias(r.ended.id)) + endedBy(r) + '</span>' : '') + rm + '</span></div>' +
        (note ? '<div class="ar-note">&ldquo;' + esc(note) + '&rdquo;</div>' : '') +
        (diff.length ? '<div class="ar-diff muted">' + diff.join(' &middot; ') + '</div>' : '') +
        (b ? '<div class="tb">' + b + '</div>' : '') + '</li>';
    }
    var list = '', delCnt = 0;
    if (!orgGroups.length) {
      list = rows.map(function (x, k) { return renderRecRow(x, k >= A_SHOWN, false); }).join('');
    } else {
      hid = 0;
      var byRule = {}, groupedRec = {};
      orgGroups.forEach(function (g) { byRule[g.rule.id] = []; if (g.deleted) delCnt++; });
      rows.forEach(function (x) {
        if (x.on && x.r.rule && byRule[x.r.rule]) { byRule[x.r.rule].push(x); groupedRec[x.r.id] = true; }
      });
      list = orgGroups.map(function (g) { return asgOrgGroupHtml(it, g, byRule[g.rule.id], renderRecRow); }).join('') +
        rows.filter(function (x) { return !groupedRec[x.r.id]; }).map(function (x) { return renderRecRow(x, false, !x.r.rule && x.on); }).join('');
    }
    var delChip = delCnt ? ' <span class="chip flt">' + esc(wsTn("js.tk.iw.org.delcnt", delCnt)) + '</span>' : '';
    return '<section class="iw-asg"><h3>' + wsT("js.tk.asg.title") + ' <span class="cnt">' + rows.length + '</span>' + delChip + '<span class="grow"></span>' + assignAddBtn(it, v) + '</h3>' + head +
      '<ul class="alist' + (open || orgGroups.length ? '' : ' folded') + '">' + list + '</ul>' +
      (hid > 0 ? '<div class="a-fold">' + btn('afold', open ? wsT("js.tk.asg.fewer") : wsT("js.tk.asg.more", hid), {}) + '</div>' : '') + '</section>';
  }
  function ccOrgSectionHtml(it, cc, live) {
    var groups = itemOrgCCInfo(it, VS.orgs, VS.members), delCnt = 0, inOrg = {};
    var srcs = it.ccSources || {};
    groups.forEach(function (g) {
      if (g.deleted) delCnt++;
      g.added.forEach(function (m) { inOrg[m] = true; });
    });
    var add = live ? '<button type="button" class="ia a-add"' + attr('act', 'cc') + attr('item', it.id) + ' aria-haspopup="dialog" aria-label="' + esc(wsT("js.tk.cc.add")) + '"' + tipAttr(wsT("js.tk.cc.add")) + '><svg class="i"><use href="#tki-plus"/></svg></button>' : '';
    var delChip = delCnt ? ' <span class="chip flt">' + esc(wsTn("js.tk.iw.org.delcnt", delCnt)) + '</span>' : '';
    var rowsHtml = groups.map(function (g) {
      var gkey = 'c:' + g.orgId, fk = ui.store + '|' + it.id + '|' + gkey;
      var isOpen = fk in ui.iwOrgFold ? ui.iwOrgFold[fk] : g.deleted;
      var tag = g.deleted ? '<span class="tk-org-dtag">' + esc(wsT("js.tk.org.tag.deleted")) + '</span>'
        : g.vacant ? '<span class="tk-org-vac">' + esc(wsT("js.tk.org.tag.vacant")) + '</span>' : '';
      var rmTip = g.stayed.length
        ? wsT("js.tk.iw.cc.rmorg.keep", g.onlyThrough.length, g.stayed.length)
        : wsTn("js.tk.iw.cc.rmorg.tip", g.onlyThrough.length, g.org.name);
      var rmBtn = live ? '<button type="button" class="rmb"' + attr('act', 'uncc-org') + attr('item', it.id) + attr('org', g.orgId) + ' aria-label="' + esc(wsT("js.tk.iw.cc.rmorg.aria", g.org.name)) + '"' + tipAttr(rmTip) + '><svg class="i"><use href="#tki-minus"/></svg></button>' : '';
      var foldBtn = '<button type="button" class="tk-iw-fold"' + attr('act', 'iw-ofold') + attr('item', it.id) + attr('key', gkey) + ' aria-expanded="' + (isOpen ? 'true' : 'false') + '">' +
        esc(wsTn("js.tk.iw.org.members", g.added.length)) + ' <span class="arw">' + (isOpen ? '&#9662;' : '&#9656;') + '</span></button>';
      var delBar = g.deleted ? '<div class="ar-diff muted">' + esc(wsT("js.tk.iw.org.del.cc")) + '</div>' +
        (live ? '<div class="atb"><button type="button" class="btn mini primary"' + attr('act', 'retarget-cc') + attr('item', it.id) + attr('org', g.orgId) + '>' + esc(wsT("js.tk.iw.retarget")) + '</button>' +
          '<button type="button" class="btn mini"' + attr('act', 'uncc-org') + attr('item', it.id) + attr('org', g.orgId) + '>' + esc(wsT("js.tk.iw.cc.rmorg.btn")) + '</button></div>' : '') : '';
      var sub = g.added.length ? '<ul class="tk-iw-sub">' + g.added.map(function (id) {
        var rmt = wsT("js.tk.iw.cc.uncc.excl", nm(id));
        var rm = live ? '<button type="button" class="rmb"' + attr('act', 'uncc') + attr('item', it.id) + attr('who', id) + ' aria-label="' + esc(wsT("js.tk.cc.remove", nm(id))) + '"' + tipAttr(rmt) + '><svg class="i"><use href="#tki-minus"/></svg></button>' : '';
        return '<li class="arow"' + attr('ccmember', id) + '><div class="ar-main">' + avHtml(id) + '<span class="ar-name">' + whoName(id) + '</span><span class="ar-st">' + rm + '</span></div></li>';
      }).join('') + '</ul>' : '';
      return '<li class="arow grp' + (g.deleted ? ' float' : '') + (isOpen ? '' : ' shut') + '"' + attr('orgkey', gkey) + attr('ccorg', g.orgId) + '>' +
        '<div class="ar-main"><span class="tk-org-badge' + (g.deleted ? ' gone' : '') + '">' + esc(g.org.name) + '</span>' + tag + '<span class="grow"></span>' + foldBtn + rmBtn + '</div>' +
        delBar + sub + '</li>';
    }).join('');
    var personal = cc.filter(function (id) { return (srcs[id] && srcs[id].personal) || !inOrg[id]; });
    rowsHtml += personal.map(function (id) {
      var rmt = wsT("js.tk.iw.cc.uncc.excl", nm(id));
      var rm = live ? '<button type="button" class="rmb"' + attr('act', 'uncc') + attr('item', it.id) + attr('who', id) + ' aria-label="' + esc(wsT("js.tk.cc.remove", nm(id))) + '"' + tipAttr(rmt) + '><svg class="i"><use href="#tki-minus"/></svg></button>' : '';
      return '<li class="arow"' + attr('ccmember', id) + '><div class="ar-main">' + avHtml(id) + '<span class="ar-name">' + whoName(id) + '</span><span class="ar-tag muted">' + esc(wsT("js.tk.iw.cc.personal")) + '</span><span class="ar-st">' + rm + '</span></div></li>';
    }).join('');
    return '<section class="iw-asg iw-cc"' + attr('focus', 'cc') + '><h3>' + wsT("js.tk.cc.title") + ' <span class="cnt">' + cc.length + '</span>' + delChip + '<span class="grow"></span>' + add + '</h3><ul class="alist">' + rowsHtml + '</ul></section>';
  }
  // CC in the item window: the item's CC'd members (it.cc, in CC order), each with a remove
  // badge, and a "+" that opens the item menu's people step (item.cc). Any member may add or
  // remove anyone; a hidden item takes neither, and shows its list only when it has one.
  function ccHtml(it) {
    var cc = listOf(it.cc), orgCC = listOf(it.orgCC), live = !it.hidden;
    if (orgCC.length) return ccOrgSectionHtml(it, cc, live);
    if (!cc.length && !live) return '';
    var add = live ? '<button type="button" class="ia a-add"' + attr('act', 'cc') + attr('item', it.id) + ' aria-haspopup="dialog" aria-label="' + esc(wsT("js.tk.cc.add")) + '"' + tipAttr(wsT("js.tk.cc.add")) + '><svg class="i"><use href="#tki-plus"/></svg></button>' : '';
    return '<section class="iw-asg iw-cc"' + attr('focus', 'cc') + '><h3>' + wsT("js.tk.cc.title") + (cc.length ? ' <span class="cnt">' + cc.length + '</span>' : '') + '<span class="grow"></span>' + add + '</h3>' +
      (cc.length ? '<ul class="alist">' + cc.map(function (id) {
        var rm = live ? '<button type="button" class="rmb"' + attr('act', 'uncc') + attr('item', it.id) + attr('who', id) + ' aria-label="' + esc(wsT("js.tk.cc.remove", nm(id))) + '"' + tipAttr(wsT("js.tk.cc.remove", nm(id))) + '><svg class="i"><use href="#tki-minus"/></svg></button>' : '';
        return '<li class="arow"' + attr('ccmember', id) + '><div class="ar-main">' + avHtml(id) + '<span class="ar-name">' + whoName(id) + '</span><span class="ar-st">' + rm + '</span></div></li>';
      }).join('') + '</ul>' : '<div class="empty">' + wsT("js.tk.cc.none") + '</div>') + '</section>';
  }
  // Taking work in the item window: the opening (scope, opener, and Claim / Withdraw when the
  // viewer may) and the take requests on the item, pending first, each with the answers the
  // viewer may give. Drawn only when the item is open or has requests.
  var REQ_ST = { pending: "js.tk.req.st.pending", approved: "js.tk.req.st.approved", denied: "js.tk.req.st.denied", withdrawn: "js.tk.req.st.withdrawn", lapsed: "js.tk.req.st.lapsed" };
  function takeHtml(v, it) {
    var o = it.open, qs = reqsOf(it).slice().sort(function (a, b) { return (b.state === 'pending') - (a.state === 'pending') || (a.ts < b.ts ? 1 : a.ts > b.ts ? -1 : 0); });
    if (!o && !qs.length) return '';
    var h = '<section class="iw-asg iw-take"><h3>' + wsT("js.tk.take.title") + (qs.length ? ' <span class="cnt">' + qs.length + '</span>' : '') + '</h3><ul class="alist">';
    if (o) {
      var b = (it.claimable ? btn('claim', esc(wsT("js.tk.act.claim")), { item: it.id }, 'primary') : '') + (canUnopen(it) ? btn('unopen', esc(wsT("js.tk.act.unopen")), { item: it.id }) : '');
      h += '<li class="arow"' + attr('focus', 'opening') + '><div class="ar-main">' + openChip(it) + '<span class="ar-name">' + (o.scope === 'store' ? wsT("js.tk.take.open.store", whoName(o.by)) : wsT("js.tk.take.open.team", whoName(o.by))) + '</span>' +
        '<span class="ar-st muted">' + esc(fmtTs(o.ts)) + '</span></div>' + (!it.claimable && o.by !== v ? '<div class="ar-diff muted">' + wsT("js.tk.open.tip.notmine") + '</div>' : '') + (b ? '<div class="tb">' + b + '</div>' : '') + '</li>';
    }
    h += qs.map(function (q) {
      var b = '';
      if (canApprove(it, q)) b += btn('approve', esc(wsT("js.tk.req.approve")), { item: it.id, req: q.id }, 'primary');
      if (canAnswer(it, q)) b += btn('note', esc(wsT("js.tk.req.deny")), { item: it.id, who: q.by, req: q.id, op: 'item.deny' });
      if (q.state === 'pending' && q.by === v) b += btn('unrequest', esc(wsT("js.tk.req.withdraw")), { item: it.id, req: q.id });
      return '<li class="arow' + (q.state === 'pending' ? '' : ' gone') + '"' + attr('req', q.id) + '><div class="ar-main">' + avHtml(q.by, q.state === 'pending') +
        '<span class="ar-name">' + wsT("js.tk.req.line", whoName(q.by), whoName(q.assignee)) + '</span><span class="ar-st"><span class="chip' + (q.state === 'pending' ? ' req' : ' ended') + '">' + esc(wsT(REQ_ST[q.state] || "js.tk.req.st.pending")) + '</span>' +
        (q.ended ? ' <span class="muted">' + esc(alias(q.ended.id)) + '</span>' : '') + '</span></div>' +
        (q.note ? '<div class="ar-note">&ldquo;' + esc(q.note) + '&rdquo;</div>' : '') + (q.answerNote ? '<div class="ar-note muted">&ldquo;' + esc(q.answerNote) + '&rdquo; (' + esc(nm(q.ended ? q.ended.by : '')) + ')</div>' : '') +
        (b ? '<div class="tb">' + b + '</div>' : '') + '</li>';
    }).join('');
    return h + '</ul></section>';
  }
