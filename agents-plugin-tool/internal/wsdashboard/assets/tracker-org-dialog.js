  // ------------------------------------------------ admin org-chart editor modal

  function orgEdErrText(err) {
    if (!err) return '';
    if (typeof err === 'string') return err;
    switch (err.code) {
      case 'stale_base': return wsT("js.tk.org.err.stale");
      case 'removed_member': return wsT("js.tk.org.err.removed");
      case 'removed_target': return wsT("js.tk.org.err.removedlead", err.target || '');
      case 'removed_org': return wsT("js.tk.org.err.removedorg");
      case 'removed_head': return wsT("js.tk.org.err.removedhead", err.target || '');
      case 'org_exists': return wsT("js.tk.org.err.orgexists");
      case 'blank_name': return wsT("js.tk.org.err.blankname");
      case 'dup_name': return wsT("js.tk.org.err.dupname");
      case 'already_head': return wsT("js.tk.org.err.alreadyhead", err.target || '');
      case 'cycle': return wsT("js.tk.org.err.cycle");
      case 'last_admin': return wsT("js.tk.org.err.lastadmin");
      case 'not_admin': return wsT("js.tk.org.err.notadmin");
      default: return err.reason || wsT("js.tk.toast.refused");
    }
  }
  function openOrgEditor() {
    if (!VS || !ui.store) return;
    var v = memberOf(viewerOf(ui.store)), me = VS.members[v];
    if (!me || me.removed || !me.admin) return;
    ui.orged = orgEdInit(VS.members, v, VS.orgs);
    ui.orged.store = ui.store;
    var dl = $('tkorged');
    if (!dl) return;
    renderOrgEditor();
    if (!dl.open) dl.showModal();
  }
  async function closeOrgEditor(force, opener) {
    var ed = ui.orged, dl = $('tkorged'), store = ui.store;
    if (!force && !ed) return false;
    if (!force && orgEdCloseNeedsConfirm(ed)) {
      var changes = JSON.stringify(orgEdChanges(ed));
      if (!(await window.wsConfirm(wsTn("js.tk.org.discard", orgEdCount(ed)), { opener: opener }))) return false;
      if (ui.store !== store || ui.orged !== ed || !dl || !dl.open || JSON.stringify(orgEdChanges(ed)) !== changes) return false;
    }
    hideTip();
    ui.orged = null;
    if (dl && dl.open) dl.close();
    return true;
  }
  function orgEdRefuseHtml(refuseOrDrag, targetId) {
    if (refuseOrDrag && typeof refuseOrDrag === 'object') {
      var r = refuseOrDrag, tm0 = VS && VS.members[r.target];
      if (r.kind === 'org_head') {
        return '<div class="tk-oe-refuse" role="alert">' + wsT("js.tk.org.refuse.head", esc(tm0 ? tm0.name : r.target), esc(r.target), esc(r.otherName || ''), esc(r.orgName || '')) + '</div>';
      }
      var dm0 = VS && VS.members[r.member];
      return '<div class="tk-oe-refuse" role="alert">' + wsT("js.tk.org.refuse.cycle", esc(tm0 ? tm0.name : r.target), esc(r.target), esc(dm0 ? dm0.name : r.member), esc(r.member)) + '</div>';
    }
    var dm = VS && VS.members[refuseOrDrag], tm = VS && VS.members[targetId];
    return '<div class="tk-oe-refuse" role="alert">' + wsT("js.tk.org.refuse.cycle", esc(tm ? tm.name : targetId), esc(targetId), esc(dm ? dm.name : refuseOrDrag), esc(refuseOrDrag)) + '</div>';
  }
  function orgEdCommitRename(ed, orgId, val) {
    if (!ed || !orgId) return;
    var res = orgEdRenameOrg(ed, orgId, val);
    if (!res.ok) {
      ed.errors._batch = orgEdErrText({ code: res.reason });
    } else {
      delete ed.errors._batch;
      ed.editingOrg = null;
    }
    renderOrgEditor();
  }
  function orgEdOrgsHtml(ed, oi, liveIds, refs) {
    var disp = orgEdAllDisplayOrgs(ed);
    var liveCount = Object.keys(orgEdProjectedOrgs(ed)).length;
    function headOpts(o) {
      var cur = o.head || '';
      var h = '<option value=""' + (!cur ? ' selected' : '') + '>' + esc(wsT("js.tk.org.head.vacant")) + '</option>';
      liveIds.forEach(function (cand) {
        var cm = VS.members[cand], held = oi.headToOrg[cand];
        var taken = !!(held && held.id !== o.id);
        var label = taken ? wsT("js.tk.org.head.taken", cand, held.name) : cand + (cm && cm.name && cm.name !== cand ? ' ' + cm.name : '');
        h += '<option value="' + esc(cand) + '"' + (cur === cand ? ' selected' : '') + (taken ? ' disabled' : '') + '>' + esc(label) + '</option>';
      });
      return h;
    }
    var rows = disp.map(function (o) {
      var isDel = o.staged === 'delete', isVac = !o.head && !isDel, isRen = ed.editingOrg === o.id && !isDel;
      var cls = 'tk-oe-og' + (isDel ? ' del' : o.staged ? ' pend' : '') + (isVac ? ' vac' : '');
      var nameEl = isRen
        ? '<input type="text" class="tk-oe-rn" id="tk-oe-rn" value="' + esc(o.name) + '"' + attr('oe-rn', o.id) + ' autocomplete="off" spellcheck="false" aria-label="' + esc(wsT("js.tk.org.rename.aria")) + '">'
        : '<span class="tk-org-badge' + (isDel ? ' del' : o.staged ? ' pend' : '') + '">' + esc(o.name) + '</span>';
      var meta = isDel ? '<span class="tk-org-dtag">' + esc(wsT("js.tk.org.tag.delstaged")) + '</span>'
        : isVac ? '<span class="tk-org-vac">' + esc(wsT("js.tk.org.tag.vacant")) + '</span>'
        : '<span class="sz">' + esc(wsTn("js.tk.org.sec.size", oi.sizeOf(o.id))) + '</span>';
      var acts = isDel
        ? '<button type="button" class="btn mini"' + attr('act', 'oe-undo') + attr('key', 'org:' + o.id) + '>&#8630; ' + esc(wsT("js.tk.org.undo")) + '</button>'
        : '<button type="button" class="btn mini"' + attr('act', 'oe-org-ren') + attr('org', o.id) + '>' + esc(wsT("js.tk.org.btn.rename")) + '</button>' +
          '<button type="button" class="btn mini danger"' + attr('act', 'oe-org-del') + attr('org', o.id) + '>' + esc(wsT("js.tk.org.btn.delete")) + '</button>';
      var warn = '';
      if (isDel && refs[o.id] && refs[o.id].count > 0) {
        warn = '<div class="tk-oe-owarn">' + esc(wsTn("js.tk.org.del.refs", refs[o.id].count)) + '</div>';
      } else if (isVac) {
        warn = '<div class="tk-oe-owarn vac">' + esc(wsT("js.tk.org.vacant.note")) + '</div>';
      }
      return '<div class="tk-oe-ogi"><div class="' + cls + '"' + attr('oe-org', o.id) + '>' + nameEl + meta + '<span class="grow"></span>' +
        '<select class="tk-oe-hsel"' + attr('oe-head', o.id) + (isDel ? ' disabled' : '') + ' aria-label="' + esc(wsT("js.tk.org.head.aria")) + '">' + headOpts(o) + '</select>' +
        acts + '</div>' + warn + '</div>';
    }).join('');
    var goneRef = [], goneUnref = [];
    (ed.baseOrgOrder || []).forEach(function (id) {
      var o = ed.baseOrgs[id];
      if (!o || !o.removed) return;
      if (refs[id] && refs[id].count > 0) goneRef.push(o);
      else goneUnref.push(o);
    });
    var goneHtml = '';
    if (goneRef.length || goneUnref.length) {
      goneHtml = '<div class="tk-oe-dz">' + goneRef.map(function (o) {
        var ref = refs[o.id], open = !!ed.goneOpen[o.id], info = orgEventInfo(o.removed);
        var when = info ? (info.ts ? esc(fmtTs(info.ts).split(' ')[0]) : '') + (info.by ? ' &middot; ' + esc(nm(info.by)) : '') : '';
        var list = open ? '<ul class="tk-oe-rl">' + ref.items.map(function (it) {
          var tags = (it.assign ? '<span class="chip sm">' + esc(wsT("js.tk.org.gone.asg")) + '</span>' : '') +
            (it.cc ? '<span class="chip sm">' + esc(wsT("js.tk.org.gone.cc")) + '</span>' : '');
          return '<li><code>' + esc(it.alias) + '</code><button type="button" class="tk-oe-rla"' + attr('act', 'oe-gone-open') + attr('item', it.id) + '>' + esc(it.title) + '</button>' + tags + (it.status ? stChip(it.status) : '') + '</li>';
        }).join('') + '</ul>' : '';
        return '<div class="tk-oe-ogi"><div class="tk-oe-og gone">' +
          '<span class="tk-org-badge gone">' + esc(o.name) + '</span><span class="tk-org-dtag">' + esc(wsT("js.tk.org.tag.deleted")) + '</span>' +
          (when ? '<span class="sz">' + when + '</span>' : '') + '<span class="grow"></span>' +
          '<button type="button" class="tk-oe-gtog"' + attr('act', 'oe-gone-tog') + attr('org', o.id) + ' aria-expanded="' + (open ? 'true' : 'false') + '">' + esc(wsTn("js.tk.org.gone.items", ref.count)) + (open ? ' &#9662;' : ' &#9656;') + '</button>' +
          '</div>' + list + '</div>';
      }).join('') + (goneUnref.length ? '<details class="tk-oe-dzc"><summary>' + esc(wsTn("js.tk.org.gone.unref", goneUnref.length)) + '</summary><div class="tk-oe-dzl">' +
        goneUnref.map(function (o) { return '<span class="tk-org-badge gone">' + esc(o.name) + '</span>'; }).join(' ') + '</div></details>' : '') + '</div>';
    }
    return '<div class="tk-oe-os"><h4>' + esc(wsT("js.tk.org.sec.title")) + ' <span class="cnt">' + esc(wsTn("js.tk.org.sec.count", liveCount)) + '</span><span class="grow"></span>' +
      '<button type="button" class="btn mini"' + attr('act', 'oe-org-new') + '>+ ' + esc(wsT("js.tk.org.sec.add")) + '</button></h4>' +
      (rows || '<p class="hint">' + esc(wsT("js.tk.org.sec.empty")) + '</p>') + goneHtml + '</div>';
  }
  function renderOrgEditor() {
    var dl = $('tkorged'), body = $('tkorged-body') || dl, ed = ui.orged;
    if (!dl || !ed || ed.store !== ui.store || !VS) return;
    var hadSearch = document.activeElement && document.activeElement.id === 'tk-oe-q';
    var selStart = hadSearch ? document.activeElement.selectionStart : null;
    var selEnd = hadSearch ? document.activeElement.selectionEnd : null;
    var leads = orgEdProjectedLeads(ed), admins = orgEdProjectedAdmins(ed);
    var projOrgs = orgEdProjectedOrgs(ed), dispOrgs = orgEdAllDisplayOrgs(ed);
    var oi = orgIndex(Object.keys(projOrgs).map(function (k) { return projOrgs[k]; }), VS.members, leads);
    var ot = oi.tree;
    var refs = orgItemRefs(VS.orgs, VS.items, VS.rules, VS.itemOrder);
    var delByHead = {};
    dispOrgs.forEach(function (o) { if (o.staged === 'delete' && o.head) delByHead[o.head] = o; });
    var changes = orgEdChanges(ed), nChg = changes.length;
    var q = String(ed.q || '').trim().toLowerCase();
    var liveIds = Object.keys(ed.baseLeads).sort();
    var stagedRmIds = Object.keys(ed.stagedAdmins).filter(function (id) { return ed.stagedAdmins[id] === false; }).sort();
    var adminCnt = orgEdAdminCount(ed);
    function matchId(id) {
      if (!q) return true;
      var m = VS.members[id], hd = oi.headToOrg[id], nr = hd ? null : oi.nearestOrg(id);
      var text = (id + ' ' + (m ? m.name + ' ' + ((m.profile && m.profile.org) || '') : '') +
        (hd ? ' ' + hd.name : '') + (nr ? ' ' + nr.name : '')).toLowerCase();
      return text.indexOf(q) >= 0;
    }
    function subtreeMatch(n) {
      if (matchId(n.id)) return true;
      return n.children.some(subtreeMatch);
    }
    function leadOpts(id) {
      var cur = leads[id] || '';
      var h = '<option value=""' + (!cur ? ' selected' : '') + '>' + esc(wsT("js.tk.org.sel.root")) + '</option>';
      liveIds.forEach(function (cand) {
        if (cand === id) return;
        var cm = VS.members[cand], cyc = orgEdIsInSubtree(leads, cand, id);
        var label = cyc ? wsT("js.tk.org.sel.cycle", cand) : cand + (cm && cm.name && cm.name !== cand ? ' ' + cm.name : '');
        h += '<option value="' + esc(cand) + '"' + (cur === cand ? ' selected' : '') + (cyc ? ' disabled' : '') + '>' + esc(label) + '</option>';
      });
      return h;
    }
    function admBtn(id) {
      var isAdm = !!admins[id], staged = Object.prototype.hasOwnProperty.call(ed.stagedAdmins, id);
      var locked = isAdm && adminCnt <= 1;
      var cls = 'tk-oe-adm' + (isAdm ? ' on' : '') + (staged ? ' pend' : '');
      var label = staged ? wsT(ed.stagedAdmins[id] ? "js.tk.org.adm.added" : "js.tk.org.adm.removed")
        : wsT(isAdm ? "js.tk.org.adm.on" : "js.tk.org.adm.set");
      var tip = locked ? (stagedRmIds.length ? wsT("js.tk.org.adm.last.why", stagedRmIds.join(', '), id) : wsT("js.tk.org.adm.last"))
        : (staged ? wsT(ed.stagedAdmins[id] ? "js.tk.org.adm.added.tip" : "js.tk.org.adm.removed.tip") : '');
      var b = '<button type="button" class="' + cls + '"' + attr('act', 'oe-adm') + attr('who', id) + (locked ? ' disabled' : '') + (tip && !locked ? tipAttr(tip) : '') + '>' + esc(label) + '</button>';
      if (locked) return '<span class="tk-oe-tipw"' + tipAttr(tip) + '>' + b + '</span>';
      return b;
    }
    function rowHtml(id, count, isLead, shut) {
      var m = VS.members[id] || { name: id, profile: {} };
      var leadStaged = Object.prototype.hasOwnProperty.call(ed.stagedLeads, id);
      var isDrag = ed.dragKind !== 'org' && ed.drag === id;
      var isBad = !!(ed.refuse && ed.refuse.target === id);
      var rowCls = 'tk-oe-row' + (leadStaged ? ' staged' : '') + (isDrag ? ' drag' : '') + (isBad ? ' bad' : '');
      var tg = isLead ? '<button type="button" class="tg"' + attr('act', 'oe-fold') + attr('who', id) + ' aria-expanded="' + (shut ? 'false' : 'true') + '" aria-label="' + esc(wsT(shut ? "js.tk.team.expand" : "js.tk.team.collapse")) + '">&#9662;</button>' : '<span></span>';
      var headed = oi.headToOrg[id], delOrg = delByHead[id];
      var orgBadge = headed
        ? '<span class="tk-org-badge' + (headed.staged ? ' pend' : '') + (ed.dragKind === 'org' && ed.drag === headed.id ? ' drag' : '') + '" draggable="true"' + attr('oe-org-drag', headed.id) + tipAttr(wsT("js.tk.org.badge.dragtip")) + '>' + esc(headed.name) + '</span>'
        : (delOrg ? '<span class="tk-org-badge del">' + esc(delOrg.name) + '</span>' : '');
      var meta = '';
      if (leadStaged) {
        var was = ed.baseLeads[id] || '';
        meta = '<span class="chip sm mv">' + esc(wsT(was ? "js.tk.org.moved" : "js.tk.org.placed")) + '</span>' +
          '<span class="was">' + esc(was ? wsT("js.tk.org.waslead", was) : wsT("js.tk.org.wasunplaced")) + '</span>';
      } else {
        var near = headed ? null : oi.nearestOrg(id);
        var otxt = near ? esc(near.name) + ' &middot; ' : (!headed ? '<i>' + esc(wsT("js.tk.org.noorg")) + '</i> &middot; ' : '');
        meta = '<span class="o">' + otxt + '<code>' + esc(id) + '</code></span>';
      }
      var cnt = isLead ? '<span class="cnt">' + esc(wsTn("js.tk.team.subcount", count)) + '</span>' : '';
      var you = id === ed.viewer ? '<span class="chip sm you">' + wsT("js.tk.team.you") + '</span>' : '';
      return '<div class="' + rowCls + '" draggable="true"' + attr('oe-id', id) + '>' +
        '<span class="hd" aria-hidden="true">&#10299;</span>' + tg + avHtml(id) +
        '<span class="tk-oe-who"><span class="nm">' + esc(m.name) + '</span>' + orgBadge + you + meta + cnt + '</span>' +
        '<span class="tk-oe-lead"><select class="tk-oe-sel"' + attr('oe-sel', id) + ' aria-label="' + esc(wsT("js.tk.org.sel.aria")) + '">' + leadOpts(id) + '</select></span>' +
        admBtn(id) + '</div>' + (isBad ? orgEdRefuseHtml(ed.refuse) : '');
    }
    function treeNode(n) {
      if (q && !subtreeMatch(n)) return '';
      var isLead = n.children.length > 0;
      var shut = isLead && !q && !!ed.fold[n.id];
      return '<li' + attr('oe-node', n.id) + (shut ? ' class="shut"' : '') + '>' + rowHtml(n.id, n.count, isLead, shut) +
        (isLead ? '<ul>' + n.children.map(treeNode).join('') + '</ul>' : '') + '</li>';
    }
    var treeHtml = ot.roots.map(treeNode).join('');
    var visUnplaced = ot.unplaced.filter(matchId);
    var unasHtml = visUnplaced.length
      ? '<div class="tk-oe-unas"><h4>' + esc(wsT("js.tk.team.unplaced")) + ' <span>' + esc(wsTn("js.tk.team.unplaced.short", visUnplaced.length)) + '</span></h4>' +
        visUnplaced.map(function (id) { return '<div class="tk-oe-uitem"' + attr('oe-node', id) + '>' + rowHtml(id, 0, false, false) + '</div>'; }).join('') + '</div>'
      : '<div class="tk-oe-unas empty">' + wsT("js.tk.org.unas.empty") + '</div>';
    var topErr = ed.errors._viewer || ed.errors._batch;
    var chgHtml = changes.length ? '<ol class="tk-oe-chg">' + changes.map(function (c) {
      var tyCls = 'lead', tyLbl = '', detail = '';
      if (c.kind === 'org_create') {
        tyCls = 'org'; tyLbl = wsT("js.tk.org.ty.orgnew");
        detail = '<b>' + esc(c.name) + '</b>' + (c.head ? '<br>' + esc(wsT("js.tk.org.chg.head", c.head)) : '<br><span class="hint">' + esc(wsT("js.tk.org.head.vacant")) + '</span>');
      } else if (c.kind === 'org_delete') {
        tyCls = 'rm'; tyLbl = wsT("js.tk.org.ty.orgdel");
        detail = '<b>' + esc(c.name) + '</b> <code>' + esc(c.org) + '</code>';
      } else if (c.kind === 'org_edit') {
        tyCls = 'org'; tyLbl = wsT("js.tk.org.ty.orgedit");
        var parts = [];
        if (c.fromName !== c.toName) parts.push(esc(c.fromName) + '<span class="arr">&rarr;</span><b>' + esc(c.toName) + '</b>');
        else parts.push('<b>' + esc(c.toName) + '</b>');
        if (c.fromHead !== c.toHead) {
          var fh = c.fromHead ? '<code>' + esc(c.fromHead) + '</code>' : '<span class="hint">' + esc(wsT("js.tk.org.head.vacant")) + '</span>';
          var th = c.toHead ? '<code>' + esc(c.toHead) + '</code>' : '<span class="hint">' + esc(wsT("js.tk.org.head.vacant")) + '</span>';
          parts.push(fh + '<span class="arr">&rarr;</span>' + th);
        }
        detail = parts.join('<br>');
      } else {
        var m = VS.members[c.member], nmTxt = m ? m.name : c.member;
        tyCls = c.kind === 'lead' ? 'lead' : c.kind === 'add_admin' ? 'add' : 'rm';
        tyLbl = c.kind === 'lead' ? wsT("js.tk.org.ty.lead") : c.kind === 'add_admin' ? wsT("js.tk.org.ty.add") : wsT("js.tk.org.ty.rm");
        detail = esc(nmTxt) + ' <code>' + esc(c.member) + '</code>';
        if (c.kind === 'lead') {
          var f = c.from ? '<code>' + esc(c.from) + '</code>' : '<span class="hint">' + esc(wsT("js.tk.org.none")) + '</span>';
          var t = c.to ? '<code>' + esc(c.to) + '</code>' : '<span class="hint">' + esc(wsT("js.tk.org.none")) + '</span>';
          detail += '<br>' + f + '<span class="arr">&rarr;</span>' + t;
        }
      }
      var errMsg = ed.errors[c.key] ? '<div class="tk-oe-cerr">' + esc(orgEdErrText(ed.errors[c.key])) + '</div>' : '';
      return '<li' + (errMsg ? ' class="err"' : '') + attr('oe-chg', c.key) + '><span class="ty ' + tyCls + '">' + esc(tyLbl) + '</span>' +
        '<button type="button" class="undo"' + attr('act', 'oe-undo') + attr('key', c.key) + tipAttr(wsT("js.tk.org.undo.tip")) + '>&#8630; ' + esc(wsT("js.tk.org.undo")) + '</button>' +
        '<span class="d">' + detail + errMsg + '</span></li>';
    }).join('') + '</ol>' : '<p class="hint">' + esc(wsT("js.tk.org.empty")) + '</p>';
    var closeTip = nChg ? wsTn("js.tk.org.close.dirty", nChg) : wsT("js.tk.org.close");
    var rolesLink = '<a href="#"' + attr('act', 'oe-roles') + '>' + esc(wsT("js.tk.team.adminbtn")) + '</a>';
    body.innerHTML = '<div class="tk-oe-in" role="document">' +
      '<div class="tk-oe-dh"><h2>' + esc(wsT("js.tk.org.title")) + '</h2><span class="sub">' + esc(wsT("js.tk.org.sub")) + '</span><span class="grow"></span>' +
        '<button type="button" class="x"' + attr('act', 'oe-close') + ' aria-label="' + esc(wsT("js.tk.org.close")) + '"' + tipAttr(closeTip) + '>&times;</button></div>' +
      '<div class="tk-oe-db">' +
        '<div class="tk-oe-left">' +
          '<div class="tk-oe-tb"><input type="search" id="tk-oe-q" value="' + esc(ed.q) + '" placeholder="' + esc(wsT("js.tk.org.search")) + '" autocomplete="off" spellcheck="false">' +
            '<button type="button" class="btn mini"' + attr('act', 'oe-expand') + '>' + esc(wsT("js.tk.org.expandall")) + '</button><span class="grow"></span>' +
            '<span class="hint">' + esc(wsT("js.tk.org.draghint")) + '</span></div>' +
          '<div class="tk-oe-rootz" data-oe-drop="">&#10514; ' + wsT("js.tk.org.rootzone") + '</div>' +
          (treeHtml ? '<ul class="tk-oe-org">' + treeHtml + '</ul>' : '') + unasHtml + orgEdOrgsHtml(ed, oi, liveIds, refs) +
        '</div>' +
        '<div class="tk-oe-right">' +
          '<h3>' + esc(wsT("js.tk.org.changes")) + ' <span class="n">' + esc(wsTn("js.tk.org.count", nChg)) + '</span><span class="grow"></span>' +
            (nChg ? '<button type="button" class="btn mini"' + attr('act', 'oe-undo-all') + tipAttr(wsT("js.tk.org.undoall.tip")) + '>' + esc(wsT("js.tk.org.undoall")) + '</button>' : '') + '</h3>' +
          (topErr ? '<div class="tk-oe-berr" role="alert">' + esc(orgEdErrText(topErr)) + '</div>' : '') +
          chgHtml +
          '<div class="tk-oe-note">' + wsT("js.tk.org.note") + '</div>' +
          '<span class="grow"></span>' +
          '<div class="hint tk-oe-roles">' + wsT("js.tk.org.otherlink", rolesLink) + '</div>' +
        '</div>' +
      '</div>' +
      '<div class="tk-oe-df"><span class="hint">' + esc(nChg ? wsTn("js.tk.org.footer.dirty", nChg) : wsT("js.tk.org.footer.clean")) + '</span><span class="grow"></span>' +
        '<button type="button" class="btn"' + attr('act', 'oe-close') + '>' + esc(wsT("js.tk.org.cancel")) + '</button>' +
        '<button type="button" class="btn primary' + (ed.saving ? ' busy' : '') + '"' + attr('act', 'oe-save') + (!nChg || ed.saving ? ' disabled' : '') + '>' + esc(nChg ? wsTn("js.tk.org.save.n", nChg) : wsT("js.tk.org.save")) + '</button></div>' +
    '</div>';
    if (hadSearch && $('tk-oe-q')) {
      $('tk-oe-q').focus();
      if (selStart != null) try { $('tk-oe-q').setSelectionRange(selStart, selEnd); } catch (e) {}
    }
  }
  function orgEdSave() {
    var ed = ui.orged;
    if (!ed || ed.saving || !editorAvailable(ed.store)) return;
    var curVS = AD.view(ed.store), v = memberOf(viewerOf(ed.store));
    var plan = orgEdPreflightAndBuild(ed, curVS && curVS.members, v, curVS && curVS.orgs);
    // Drop no-op staged changes already reflected in the current store view (Decision 8).
    var curParent = curVS && curVS.members ? orgTree(curVS.members).parentOf : {};
    var curOrgsById = {};
    listOf(curVS && curVS.orgs).forEach(function (o) { if (o && o.id) curOrgsById[o.id] = o; });
    plan.dropped.forEach(function (k) {
      var sep = k.indexOf(':'), kind = k.slice(0, sep), id = k.slice(sep + 1);
      if (kind === 'lead') { delete ed.stagedLeads[id]; ed.baseLeads[id] = curParent[id] || ''; }
      if (kind === 'admin') { delete ed.stagedAdmins[id]; ed.baseAdmins[id] = !!(curVS.members[id] && curVS.members[id].admin); }
      if (kind === 'org') {
        delete ed.stagedOrgs[id];
        if (curOrgsById[id]) ed.baseOrgs[id] = { id: id, name: curOrgsById[id].name || '', head: curOrgsById[id].head || '', removed: curOrgsById[id].removed || null };
      }
      delete ed.errors[k];
    });
    if (!plan.ok) {
      ed.errors = {};
      Object.keys(plan.errors).forEach(function (k) { ed.errors[k] = orgEdErrText(plan.errors[k]); });
      renderOrgEditor();
      return;
    }
    if (!plan.events.length) {
      closeOrgEditor(true);
      render();
      toast(esc(wsT("js.tk.org.noop")));
      return;
    }
    ed.saving = true;
    ed.errors = {};
    renderOrgEditor();
    AD.dispatch(ed.store, plan.events, function (res) {
      if (ui.orged !== ed || ui.store !== ed.store) return;
      ed.saving = false;
      if (!res || !res.ok) {
        var mapped = orgEdMapRefusal(plan.indexMap, res && res.refusal);
        ed.errors[mapped.key] = mapped.reason || (res && res.error) || wsT("js.tk.toast.refused");
        renderOrgEditor();
        return;
      }
      closeOrgEditor(true);
      wrote(res.results || []);
    });
  }
