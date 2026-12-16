  // --------------------------------------------------------- dialog forms

  function optsHtml(list, empty, cur) {
    if (!list.length) return '<option value="">(' + empty + ')</option>';
    return list.map(function (x) { return '<option value="' + esc(x[0]) + '"' + (String(x[0]) === String(cur) ? ' selected' : '') + '>' + esc(x[1]) + '</option>'; }).join('');
  }
  function memberOpts(cur, filter) {
    return optsHtml(Object.keys(VS.members).filter(function (id) { return !filter || filter(VS.members[id]); }).map(function (id) { return [id, nmo(id) + ' (' + id + ')']; }), wsT("js.tk.common.nobody"), cur);
  }
  function reachTag(v, id) { return id === v ? wsT("js.tk.ev.self") : VS.viewer.reach[id] ? wsT("js.tk.dlg.forced", VS.viewer.reach[id]) : wsT("js.tk.st.pending"); }
  function fld(label, inner) { return '<div class="fld"><span>' + label + '</span>' + inner + '</div>'; }
  // A person's earlier profiles are machine-local, never in the ledger: the adapter keeps
  // them (profiles / saveProfile). Editing your own profile saves the result as one.
  function saveProf(pr) {
    var one = { org: String(pr.org || '').trim(), family: String(pr.family || '').trim(), given: String(pr.given || '').trim() };
    if (one.given && AD.saveProfile) AD.saveProfile(one);
  }
  function profileText(pr) { return (pr.org ? pr.org + ' ' : '') + displayName({ org: pr.org, family: pr.family, given: pr.given }); }
  function profileFields(pr) {
    return '<div class="fld inline">' + fld(wsT("js.tk.profile.org"), '<input type="text" name="org" value="' + esc(pr.org) + '">') +
      fld(wsT("js.tk.profile.family"), '<input type="text" name="family" value="' + esc(pr.family) + '">') +
      fld(wsT("js.tk.profile.given"), '<input type="text" name="given" value="' + esc(pr.given) + '">') + '</div>' +
      '<div class="hint" id="pview"></div>';
  }
  function profileView(form) {
    var el = form.elements, pv = form.querySelector('#pview');
    if (!pv || !el.given) return;
    var pr = { org: el.org.value.trim(), family: el.family.value.trim(), given: el.given.value.trim() };
    pv.classList.toggle('warn', !pr.given);
    pv.textContent = pr.given ? (pr.org ? wsT("js.tk.profile.view.org", displayName(pr), pr.org, avatar(pr)) : wsT("js.tk.profile.view", displayName(pr), avatar(pr))) : wsT("js.tk.profile.required");
  }
  // The roles-event dialog's types, each under its readable name. The store settings
  // (priority levels, attachment limit) have their own dialogs (settingsHtml).
  var ROLE_TYPES = ['roles.add_member', 'roles.set_lead', 'roles.add_admin', 'roles.remove_admin', 'roles.add_key', 'roles.revoke_key', 'roles.remove_member'];
  var ROLE_NAME = { 'roles.add_member': "js.tk.rtype.addmember", 'roles.set_lead': "js.tk.rtype.setlead", 'roles.add_admin': "js.tk.rtype.addadmin", 'roles.remove_admin': "js.tk.rtype.removeadmin",
    'roles.add_key': "js.tk.rtype.addkey", 'roles.revoke_key': "js.tk.rtype.revokekey", 'roles.remove_member': "js.tk.rtype.removemember" };
  // a roles-event field, shown only while the type select names one of its types (rtypeShow)
  function rfld(types, label, inner) { return '<div class="fld"' + attr('rt', types) + '><span>' + label + '</span>' + inner + '</div>'; }
  function rtypeShow(form) {
    var t = form.elements.rtype && form.elements.rtype.value;
    if (!t) return;
    Array.prototype.forEach.call(form.querySelectorAll('[data-rt]'), function (el) { el.style.display = el.getAttribute('data-rt').split(' ').indexOf(t) >= 0 ? '' : 'none'; });
  }

  // the dialog kinds a data-act opens (a host adds its own through ext.dialogs); every item
  // action is the context menu's or inline, so only the store-wide forms stay modal
  // one priority-level row; labels count from 1, while the radio value and the field name stay 0-based
  var PRIO_MAX = 9;
  function prioRow(pi, name, checked) {
    return '<div class="fld inline plevel"><input type="radio" name="pdef" value="' + pi + '"' + (checked ? ' checked' : '') + ' aria-label="' + esc(wsT("js.tk.form.pdefault", pi + 1)) + '"' + tipAttr(wsT("js.tk.form.pdefault", pi + 1)) + '>' +
      '<input type="text" name="pname' + pi + '" value="' + esc(name) + '" placeholder="' + esc(wsT("js.tk.form.plevel", pi + 1)) + '" aria-label="' + esc(wsT("js.tk.form.plevel", pi + 1)) + '"></div>';
  }
  var DIALOGS = { profile: 1, admin: 1, sprio: 1, satt: 1, slabel: 1 };
  function dialogHtml(kind, d) {
    if (kind === 'register') return formHtml(kind, d, registerT(d)); // these need no store view
    if (kind === 'relabel') return formHtml(kind, d, relabelT(d));
    if (kind === 'unregister') return formHtml(kind, d, unregT(d));
    var v = memberOf(viewerOf(ui.store));
    var T;
    switch (kind) {
      case 'profile': {
        var pw = d.who || v, pm = VS.members[pw];
        T = [pw === v ? wsT("js.tk.dlg.profile.title") : wsT("js.tk.dlg.profile.title.admin", esc(nm(pw))),
          pw === v ? wsT("js.tk.dlg.profile.intro") : wsT("js.tk.dlg.profile.intro.admin"),
          profileFields(pm.profile) + '<input type="hidden" name="who" value="' + esc(pw) + '">', wsT("js.tk.dlg.save")];
        break;
      }
      case 'admin': {
        var mt = 'roles.set_lead roles.add_admin roles.remove_admin roles.add_key roles.revoke_key roles.remove_member';
        T = [wsT("js.tk.dlg.admin.title"), wsT("js.tk.dlg.admin.intro", esc(viewerOf(ui.store))),
          fld(wsT("js.tk.form.type"), '<select name="rtype">' + ROLE_TYPES.filter(function (t) { return CAPS.addMember || t !== 'roles.add_member'; }).map(function (t) { return '<option value="' + esc(t) + '">' + wsT(ROLE_NAME[t]) + '</option>'; }).join('') + '</select>') +
          rfld(mt, wsT("js.tk.form.member"), '<select name="member">' + memberOpts('') + '</select>') +
          rfld('roles.add_member roles.set_lead', wsT("js.tk.form.lead"), '<select name="lead"><option value="">' + wsT("js.tk.form.lead.none") + '</option>' + memberOpts(v) + '</select>') +
          rfld('roles.add_member roles.add_key roles.revoke_key', wsT("js.tk.form.key"), '<input type="text" name="key" placeholder="' + wsT("js.tk.form.key.ph") + '">') +
          (CAPS.addMember ? rfld('roles.add_member', wsT("js.tk.form.newmember"), '<div class="fld inline"><input type="text" name="nid" placeholder="' + wsT("js.tk.prop.id") + '"><input type="text" name="norg" placeholder="' + wsT("js.tk.field.org") + '"><input type="text" name="nfamily" placeholder="' + wsT("js.tk.field.family") + '"><input type="text" name="ngiven" placeholder="' + wsT("js.tk.field.given") + '"></div>') : ''),
          wsT("js.tk.dlg.admin.submit")];
        break;
      }
      case 'sprio': {
        // one row per level, lowest first, plus blank rows up to the 9-level cap; blank rows
        // are dropped on save, and the radio picks the default
        var pn = VS.priority.names, rows = '';
        for (var pi = 0; pi < Math.min(PRIO_MAX, pn.length + 2); pi++) rows += prioRow(pi, pn[pi] || '', pi === VS.priority.default);
        T = [wsT("js.tk.dlg.prio.title"), wsT("js.tk.dlg.prio.intro"), rows, wsT("js.tk.dlg.save")];
        break;
      }
      case 'slabel': {
        // add (no label) or rename / recolour one; the colour input gives #rrggbb in lowercase
        var el0 = d.label ? labelOf(d.label) : null;
        T = [wsT(el0 ? "js.tk.dlg.label.edit" : "js.tk.dlg.label.add"), wsT("js.tk.dlg.label.intro"),
          (el0 ? '<input type="hidden" name="label" value="' + esc(el0.id) + '">' : '') +
          fld(wsT("js.tk.form.lname"), '<input type="text" name="lname" autocomplete="off" value="' + esc(el0 ? el0.name : '') + '">') +
          fld(wsT("js.tk.form.lcolor"), '<input type="color" name="lcolor" value="' + esc(el0 ? el0.color : '#6b7280') + '">'), wsT("js.tk.dlg.save")];
        break;
      }
      case 'satt':
        T = [wsT("js.tk.dlg.att.title"), wsT("js.tk.dlg.att.intro", esc(fmtSize(VS.attachments.max_bytes))),
          fld(wsT("js.tk.form.maxbytes"), '<input type="number" name="maxbytes" min="1" step="1" value="' + esc(VS.attachments.max_bytes) + '">'), wsT("js.tk.dlg.save")];
        break;
      default: {
        // a host dialog (ext.dialogs)
        var xd = X.dialogs[kind].html(ui.store, VS, d, H);
        T = [xd.title, xd.intro, xd.body || '', xd.submit];
      }
    }
    return formHtml(kind, d, T);
  }
  // T = [title, intro, body, submit label]; no submit label leaves only a Close button.
  function formHtml(kind, d, T) {
    var btns = T[3] ? '<button type="button" class="btn" data-act="dlg-cancel">' + wsT("js.tk.dlg.cancel") + '</button><button type="submit" class="btn primary">' + T[3] + '</button>'
      : '<button type="button" class="btn primary" data-act="dlg-cancel">' + wsT("js.tk.dlg.close") + '</button>';
    return '<form' + attr('kind', kind) + attr('fitem', d.item || '') + attr('fcid', d.cid || '') + (d.store ? attr('fstore', d.store) : '') + '><h2>' + T[0] + '</h2><p>' + T[1] + '</p>' + T[2] +
      '<div class="btns">' + btns + '</div></form>';
  }

  // The register dialog ("+ store"): create a store (no remote, or an empty repository) or
  // join the store a remote holds. d = {profiles: {last, profiles}} as adapter.profiles
  // reads them, or {hostErr} when the host is unavailable (then it only says why). The
  // member profile defaults to the saved one used last; the host saves what is submitted
  // as the one used last (an edited profile becomes a new entry), so the dialog saves
  // nothing itself. No lead field: a self-join cannot set relations.
  var ID_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/;
  function registerT(d) {
    if (d.hostErr) return [wsT("js.tk.dlg.reg.title"), wsT("js.tk.dlg.reg.unavailable"), '<div class="hint warn">' + esc(d.hostErr) + '</div>', null];
    var ps = (d.profiles && d.profiles.profiles) || [], last = d.profiles && ps[d.profiles.last] ? d.profiles.last : -1;
    var p0 = last >= 0 ? ps[last] : { org: '', family: '', given: '' };
    var saved = '<select name="saved">' + ps.map(function (x, i) {
      var t = profileText(x);
      return '<option value="' + i + '" data-p="' + esc(JSON.stringify({ org: x.org || '', family: x.family || '', given: x.given || '' })) + '"' + (i === last ? ' selected' : '') + '>' + esc(i === last ? wsT("js.tk.dlg.reg.saved.last", t) : t) + '</option>';
    }).join('') + '<option value=""' + (last < 0 ? ' selected' : '') + '>' + (ps.length ? wsT("js.tk.dlg.reg.saved.edited") : wsT("js.tk.dlg.reg.saved.none")) + '</option></select>';
    return [wsT("js.tk.dlg.reg.title"), wsT("js.tk.dlg.reg.intro"),
      '<div class="fld inline">' + fld(wsT("js.tk.dlg.reg.id"), '<input type="text" name="sid" autocomplete="off" spellcheck="false">') +
        fld(wsT("js.tk.dlg.reg.label"), '<input type="text" name="label" autocomplete="off">') + '</div>' +
      fld(wsT("js.tk.dlg.reg.remote"), '<input type="text" name="remote" autocomplete="off" spellcheck="false" placeholder="' + esc(wsT("js.tk.dlg.reg.remote.ph")) + '">') +
      fld(wsT("js.tk.dlg.reg.saved"), saved) + profileFields(p0) +
      fld(wsT("js.tk.dlg.reg.member"), '<input type="text" name="nid" data-auto="1" autocomplete="off" spellcheck="false" value="' + esc(asciiId(p0.given)) + '">') +
      '<div class="hint" id="regmsg" role="status" hidden></div>' + regHiddenHtml(),
      wsT("js.tk.dlg.reg.submit")];
  }
  function openRegister() {
    var he = AD.hostError && AD.hostError();
    if (he) { openDialog('register', { hostErr: he }); return; }
    if (!AD.profiles) { openDialog('register', {}); return; }
    AD.profiles(function (p) { if (!ui.docking || !trackerModalOpen()) openDialog('register', { profiles: p }); });
  }
  function regMsg(form, text, warn) {
    var m = form.querySelector('#regmsg');
    m.textContent = text; m.hidden = !text; m.classList.toggle('warn', !!warn);
  }
  function submitRegister(form) {
    var el = form.elements, bt = form.querySelector('button[type="submit"]');
    if (!bt || bt.disabled) return;
    function val(n) { return el[n] ? el[n].value.trim() : ''; }
    var req = { id: val('sid'), label: val('label'), remote: val('remote'), member: val('nid'), profile: { org: val('org'), family: val('family'), given: val('given') } };
    var bad = !ID_RE.test(req.id) ? ['sid', wsT("js.tk.dlg.reg.bad.id")] : req.id === 'keys' ? ['sid', wsT("js.tk.dlg.reg.bad.keys")]
      : !req.profile.given ? ['given', wsT("js.tk.dlg.reg.bad.given")] : !ID_RE.test(req.member) ? ['nid', wsT("js.tk.dlg.reg.bad.member")] : null;
    if (bad) { regMsg(form, bad[1], true); el[bad[0]].focus(); return; }
    // Disable only through synchronous validation and job admission.
    var label = bt.textContent;
    bt.disabled = true; bt.textContent = wsT("js.tk.dlg.reg.busy");
    regMsg(form, wsT("js.tk.dlg.reg.wait"), false);
    AD.register(req, function (res) {
      var here = form.isConnected && $('tkdlg').open; // the dialog may have been closed (Escape) meanwhile
      if (!res || !res.ok) {
        if (!here) { toast(esc((res && res.error) || wsT("js.tk.toast.refused"))); return; }
        bt.disabled = false; bt.textContent = label;
        regMsg(form, (res && res.error) || wsT("js.tk.toast.refused"), true);
        return;
      }
      if (here) closeDialog();
      if (res.job) return; // progress and completion belong to the drawer handle
      var id = res.store || req.id;
      toast(res.creator ? wsT("js.tk.toast.reg.created", esc(id)) : wsT("js.tk.toast.reg.joined", esc(id), esc(req.member)));
      // the adapter answers after its store list holds the new store
      if (here && !ui.page && ui.open !== id && (AD.stores() || []).indexOf(id) >= 0) {
        if (ui.docking && order.indexOf(id) < 0) ui.pendingStore = id;
        else openStore(id);
      }
    });
  }

  // The store registry on this machine (adapter.unregister, relabel, setHidden, hidden, info).
  // The store menu (the "⋯" in a store's title row) relabels, hides, or unregisters the store
  // shown; the "+ store" dialog lists the hidden stores, each with show and unregister. None of
  // these writes to the store itself: relabel and hide change this machine's registry entry, and
  // unregister deletes the local copy (the remote keeps the store). Unregister never syncs
  // first: a sync in flight would make the host refuse it as busy. A store that leaves the list
  // (hidden or removed, here or by another process) is dropped from every state naming it on the
  // next render (dropGone), with no sync, toast, or retry.
  function regInfo(id) { return (AD.info && AD.info(id)) || { id: id, label: '', remote: '', hidden: false }; }
  function regTitle(id) { var s = regInfo(id); return s.label && s.label !== id ? s.label + ' (' + id + ')' : id; }
  function regKnown(id) { return order.indexOf(id) >= 0 || (AD.hidden ? AD.hidden() || [] : []).indexOf(id) >= 0; }
  function resError(res) { return (res && res.error) || wsT("js.tk.toast.refused"); }
  function storeMenuBtn(name) {
    if (!AD.unregister && !AD.relabel && !AD.setHidden) return '';
    return '<button type="button" class="ia"' + attr('act', 'store-menu') + attr('store', name) + ' aria-haspopup="menu" aria-label="' + esc(wsT("js.tk.store.menu")) + '"' +
      tipAttr(wsT("js.tk.store.menu")) + '><svg class="i"><use href="#tki-more"/></svg></button>';
  }
  function storeMenuHtml() {
    var h = '<div class="mh"><b>' + esc(regTitle(MN.store)) + '</b></div>';
    if (AD.relabel) h += mi('m-s-label', esc(wsT("js.tk.store.relabel")), {}, { icon: 'pen' });
    if (AD.setHidden) h += mi('m-s-hide', esc(wsT("js.tk.store.hide")), {}, { icon: 'minus' });
    if (AD.unregister) h += msep() + mi('m-s-unreg', esc(wsT("js.tk.store.unreg")), {}, { icon: 'x', cls: 'danger' });
    return h;
  }
  function storeAct(k) {
    var id = MN.store;
    closeMenu(false);
    if (k === 'm-s-hide') hideStore(id);
    else if (k === 'm-s-label') openDialog('relabel', { store: id });
    else if (k === 'm-s-unreg') openDialog('unregister', { store: id });
  }
  // Hiding the store on screen leaves it the way a collapse or leaving its page does (the
  // apply path), then the reload drops its handle.
  function hideStore(id) {
    if (ui.page === id) leavePage();
    else if (ui.docking && ui.dockStore === id) {
      if (ui.open) {
        collapse().then(function (closed) { if (closed) hideStore(id); });
        return;
      }
      syncNow(id, true);
    } else if (ui.open === id) collapse();
    AD.setHidden(id, true, function (res) {
      if (!res || !res.ok) { toast(esc(resError(res))); return; }
      toast(wsT("js.tk.toast.hidden", esc(id)));
    });
  }
  // "show" in the register dialog's hidden list: the handle comes back and the list redraws.
  function showStore(id) {
    AD.setHidden(id, false, function (res) {
      if (!res || !res.ok) { toast(esc(resError(res))); return; }
      var box = $('tkdlg').querySelector('.tkhid');
      if (box) box.outerHTML = regHiddenHtml();
    });
  }
  function regHiddenHtml() {
    var hs = AD.hidden ? AD.hidden() || [] : [];
    if (!hs.length) return '<div class="tkhid" hidden></div>';
    function b(act, label, id) { return '<button type="button" class="btn mini"' + attr('act', act) + attr('store', id) + '>' + label + '</button>'; }
    return '<div class="tkhid"><div class="tkhid-h">' + wsT("js.tk.dlg.reg.hidden") + '</div>' + hs.map(function (id) {
      return '<div class="tkhid-row"><span class="grow">' + esc(regTitle(id)) + '</span>' +
        (AD.setHidden ? b('store-show', wsT("js.tk.dlg.reg.show"), id) : '') + (AD.unregister ? b('store-unreg', wsT("js.tk.dlg.unreg.submit"), id) : '') + '</div>';
    }).join('') + '</div>';
  }
  // d.store, as the dialog's data-fstore; the label field starts at the registry label (empty: the id shows).
  function relabelT(d) {
    var s = regInfo(d.store);
    return [wsT("js.tk.dlg.relabel.title", esc(d.store)), wsT("js.tk.dlg.relabel.intro"),
      fld(wsT("js.tk.dlg.reg.label"), '<input type="text" name="label" maxlength="80" autocomplete="off" value="' + esc(s.label || '') + '">') +
      '<div class="hint" id="regmsg" role="status" hidden></div>', wsT("js.tk.dlg.save")];
  }
  function submitRelabel(form) {
    var id = form.getAttribute('data-fstore'), bt = form.querySelector('button[type="submit"]');
    if (!bt || bt.disabled) return;
    var label = form.elements.label.value.trim();
    if (label === (regInfo(id).label || '')) { closeDialog(); return; }
    bt.disabled = true;
    AD.relabel(id, label, function (res) {
      var here = form.isConnected && $('tkdlg').open;
      if (res && res.ok) { if (here) closeDialog(); return; }
      if (!here) { toast(esc(resError(res))); return; }
      bt.disabled = false;
      regMsg(form, resError(res), true);
    });
  }
  // A store with no remote holds its only copy here: its data is lost for good, so the store id
  // must be typed before the button enables, and goes to the host as the confirmation.
  function unregT(d) {
    var id = d.store, s = regInfo(id), t = esc(regTitle(id));
    var body = s.remote ? '' : '<div class="hint warn">' + wsT("js.tk.dlg.unreg.lost", t) + '</div>' +
      fld(wsT("js.tk.dlg.unreg.confirm", esc(id)), '<input type="text" name="confirm" autocomplete="off" spellcheck="false">');
    return [wsT("js.tk.dlg.unreg.title", t), s.remote ? wsT("js.tk.dlg.unreg.intro", t) : wsT("js.tk.dlg.unreg.intro.local", t),
      body + '<div class="hint" id="regmsg" role="status" hidden></div>', wsT("js.tk.dlg.unreg.submit")];
  }
  function unregReady(form) {
    var bt = form.querySelector('button[type="submit"]'), c = form.elements.confirm;
    if (bt && !form.hasAttribute('data-busy')) bt.disabled = !!c && c.value.trim() !== form.getAttribute('data-fstore');
  }
  // A refusal (busy, unpushed events, a stuck store) shows the host's sentence in the dialog.
  function submitUnregister(form) {
    var id = form.getAttribute('data-fstore'), bt = form.querySelector('button[type="submit"]'), c = form.elements.confirm;
    unregReady(form);
    if (!bt || bt.disabled) return;
    var label = bt.textContent;
    form.setAttribute('data-busy', '1');
    bt.disabled = true; bt.textContent = wsT("js.tk.dlg.unreg.busy");
    regMsg(form, '', false);
    AD.unregister(id, c ? c.value.trim() : '', function (res) {
      var here = form.isConnected && $('tkdlg').open;
      if (res && res.ok) { if (here) closeDialog(); toast(wsT("js.tk.toast.unreg", esc(id))); return; }
      if (!here) { toast(esc(resError(res))); return; }
      form.removeAttribute('data-busy');
      bt.textContent = label;
      unregReady(form);
      regMsg(form, resError(res), true);
    });
  }
  // dropGone runs first in every render, once order is the store list: a store no longer in it
  // stops being the one shown, open, or routed (the #/ route is cleared without a history entry,
  // so no "unknown store" notice follows), its menu and dialogs close, and its page-lifetime state
  // goes, so its wiki and search answers are dropped instead of retried. Nothing syncs: a hidden
  // store was applied by its hide, an unregistered one has nothing left to sync.
  var GONE_BY_STORE = ['wiki', 'psr', 'nrow', 'knew', 'tab', 'panel'], GONE_BY_KEY = ['tabSeen', 'loaded', 'mdet', 'ofold', 'wfold'];
  function dropGone() {
    function gone(n) { return !!n && order.indexOf(n) < 0; }
    var lost = gone(ui.store);
    if (lost && ui.docking) {
      if (PM) pmClose(false);
      stopTrackerView();
      changeStore(ui.dockStore && !gone(ui.dockStore) ? ui.dockStore : order[0] || null);
      paintedStore = null;
    } else if (lost) {
      keepItemDraft();
      ui.store = order[0] || null;
      ui.item = null; ui.win = false; ui.last = null; ui.sel = null; ui.sub = null; ui.iedit = null; ui.cedit = null; ui.replyTo = null; ui.itemChanged = true;
    } else if (!ui.store) ui.store = order[0] || null;
    if (gone(ui.open)) ui.open = null;
    if (gone(ui.page)) {
      ui.page = null;
      if (/^#\/./.test(location.hash)) history.replaceState(null, '', location.pathname + location.search);
    }
    if (MN && (MN.kind === 'store' ? gone(MN.store) : lost)) closeMenu(false, true);
    if (typeof PM !== 'undefined' && PM && lost) pmClose(false);
    var dl = $('tkdlg'), f = dl && dl.open && dl.querySelector('form');
    if (f) {
      var fs = f.getAttribute('data-fstore');
      if (fs ? !regKnown(fs) : lost && f.getAttribute('data-kind') !== 'register') closeDialog();
    }
    if (lost) closeOrgEditor(true);
    // An unavailable target can recover. Keep only unsent work and its
    // display state, releasing search generations and cached wiki documents.
    var drafts = new Set();
    if (ui.docking) storeViews.forEach(function (view, id) {
      if (!gone(id)) return;
      var wiki = ui.wiki[id], state = view.state;
      if (view.menu || view.drafts.size || ui.nrow[id] || ui.knew[id] || (wiki && (wiki.edit || wiki.creating)) || (state && (state.sub || state.ned))) {
        drafts.add(id);
        if (wiki) wiki.list = wiki.pages = wiki.doc = null;
      } else storeViews.delete(id);
    });
    GONE_BY_STORE.forEach(function (k) {
      Object.keys(ui[k]).forEach(function (n) {
        if (!gone(n) || (k !== 'psr' && drafts.has(n))) return;
        if (k === 'psr' && ui.psr[n]) clearTimeout(ui.psr[n].timer);
        delete ui[k][n];
      });
    });
    GONE_BY_KEY.forEach(function (k) {
      Object.keys(ui[k]).forEach(function (key) { if (gone(key.slice(0, key.indexOf('|')))) delete ui[k][key]; });
    });
  }

  function asciiId(given) { return String(given || '').toLowerCase().replace(/[^a-z0-9]+/g, '') || 'newcomer'; }
  function openDialog(kind, d) {
    var dl = $('tkdlg');
    dl.innerHTML = dialogHtml(kind, d || {});
    var f = dl.querySelector('form');
    if (kind !== 'register' && kind !== 'relabel' && kind !== 'unregister') f.setAttribute('data-fstore', ui.store);
    profileView(f);
    rtypeShow(f);
    if (kind === 'unregister') unregReady(f);
    if (!dl.open) dl.showModal();
    var first = f.querySelector('input[type="text"], textarea, select');
    if (first) first.focus();
  }
  function closeDialog() { var d = $('tkdlg'); if (d.open) d.close(); }

  // ---------------------------------------------------------------- actions

  var toastTimer = null;
  function toast(html) {
    if (window.WsToast) { window.WsToast.show(html, { html: true }); return; }
    var t = $('tktoast');
    if (!t) document.body.appendChild(t = el('div', { class: 'tk tk-toast', id: 'tktoast', hidden: '' }));
    t.innerHTML = html; t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.hidden = true; }, 6000);
  }
  // Only the original interaction can finish a write in the live renderer.
  // The dispatch callback can outlive a store switch, a menu or a modal.
  function writeOwner() {
    var dl = $('tkdlg'), form = dl.open && dl.querySelector('form');
    var store = ui.store, menu = MN, step = menu && menu.step, editor = ui.orged, picker = PM;
    var thread = ui.win && ui.item, visit = ui.storeVisit;
    var note = menu && $('tkmnote') && $('tkmnote').value;
    return function () {
      var current = ui.storeVisit === visit && (form || viewing()) && ui.store === store && (AD.stores() || []).indexOf(store) >= 0 &&
        (ui.win && ui.item) === thread &&
        (dl.open && dl.querySelector('form')) === form && ui.orged === editor && PM === picker &&
        MN === menu && (!menu || (menu.step === step && (!$('tkmnote') || $('tkmnote').value === note)));
      // A parked menu can settle even when the live visit belongs to another store.
      if (menu && !current) {
        var view = storeViews.get(store);
        if (view && view.menu && view.menu.state === menu && menu.step === step && step !== 'labels' && view.menu.note === note) view.menu = null;
        if (step === 'due') menu.rsent = false;
      }
      return current;
    };
  }
  function editorAvailable(store) {
    if (store && store === ui.store && VS && (AD.stores() || []).indexOf(store) >= 0 && AD.view(store)) return true;
    toast(esc(wsT("js.tk.toast.nostore", store)));
    return false;
  }
  // One write: events go to the viewer clone's journal (open batch). Events are not
  // pre-validated, so a form can deliberately produce a flagged event. An event of
  // the batch names an earlier one's id as "$N" (its 1-based position); the adapter
  // resolves it. `then(results)` runs after a written batch; a refused one keeps the
  // dialog, the menu, or the inline input open and toasts why.
  // `prep(results)` settles the submitted draft. False reports the verdict only.
  // 'refresh-thread' also updates the current thread without finishing a newer edit.
  function commit(events, then, prep, fail) {
    var store = ui.store, owner = ui.docking && writeOwner();
    AD.dispatch(store, events.map(function (e) { return { type: e[0], payload: e[1], origin: e[2] || 'human' }; }), function (res) {
      if (!res || !res.ok) { toast(esc((res && ((res.refusal && res.refusal.reason) || res.error)) || wsT("js.tk.toast.refused"))); if (fail) fail(); return; }
      var results = res.results || [];
      var outcome = prep && prep(results);
      var current = outcome !== false && (owner ? owner() : store === ui.store);
      var refresh = outcome === 'refresh-thread';
      wrote(results, !current || refresh);
      if (!current) return;
      if (refresh) {
        // Dispatch can evict detail and leave the next reload at 304. Fetch
        // before painting so the loading view never displaces the live input.
        // Missing detail notifies the renderer when it arrives.
        if (!document.hidden && (!AD.detail || AD.detail(store, [ui.item]))) render(true);
      } else if (then) then(results);
    });
  }
  // A written batch: the last-write line, the dialog or the item menu closed, a re-render, and
  // one toast line per event (a host write, such as a simulated join, reports through this too).
  function wrote(results) {
    // The public one-argument helper also serves host, picker and org writes.
    // A late dispatch can still report its verdict without disturbing the new UI.
    var reportOnly = arguments[1];
    if (!reportOnly) {
      ui.last = results;
      closeDialog();
      // the labels step stays open across toggles: it draws again over the written item; the range
      // picker stays open across a late write (an earlier close's), unless the write is its own back row's
      var keep = !!(MN && MN.kind === 'item' && (MN.step === 'labels' || (MN.step === 'due' && !MN.rsent)));
      var mb = MN && MN.kind === 'item' && !keep ? MN.back : null; // an item menu closes; focus goes back to its row once redrawn
      if (MN && MN.kind === 'item' && !keep) closeMenu(false);
      render();
      if (keep && MN && MN.step === 'labels') labelStepRedraw();
      var me = mb && document.querySelector(mb);
      if (me && !me.matches('a[href], button, input, [tabindex]')) me = me.querySelector('button, a[href], [tabindex]');
      if (me && !(document.activeElement && document.activeElement.hasAttribute('data-keep'))) me.focus({ preventScroll: true });
    }
    toast(results.map(function (n) {
      return esc(n.alias) + ' ' + esc(n.type) + ': ' + (n.status === 'applied' ? wsT("js.tk.activity.applied") : '<span class="tf">' + esc(String(n.status).toUpperCase()) + '</span> ' + esc(n.reason));
    }).join('<br>') + '<br><span class="muted">' + wsT("js.tk.toast.batch") + '</span>');
  }

  function submit(form) {
    var dl = $('tkdlg');
    if (!dl.open || dl.querySelector('form') !== form) return;
    if (form.getAttribute('data-kind') === 'register') return submitRegister(form);
    if (form.getAttribute('data-kind') === 'relabel') return submitRelabel(form);
    if (form.getAttribute('data-kind') === 'unregister') return submitUnregister(form);
    var store = form.getAttribute('data-fstore');
    if (!editorAvailable(store)) return;
    var kind = form.getAttribute('data-kind'), el = form.elements, v = memberOf(viewerOf(store));
    function val(n) { return el[n] ? el[n].value : ''; }
    var evs = [];
    switch (kind) {
      case 'profile': {
        var who = val('who') || v, pm = VS.members[who].profile, pp = {};
        PROFILE_FIELDS.forEach(function (f) { if (val(f).trim() !== pm[f]) pp[f] = val(f).trim(); });
        if (!Object.keys(pp).length) { closeDialog(); return toast(wsT("js.tk.toast.unchanged")); }
        var pe = { profile: pp };
        if (who !== v) pe.member = who;
        if (who === v) saveProf({ org: val('org'), family: val('family'), given: val('given') });
        evs.push(['member.profile', pe]);
        break;
      }
      case 'admin': {
        var t = val('rtype'), rp = {};
        if (t === 'roles.add_member' && !CAPS.addMember) return;
        if (t === 'roles.add_member') rp.member = { id: val('nid'), profile: { org: val('norg'), family: val('nfamily'), given: val('ngiven') }, keys: val('key') ? [val('key')] : [], leads: val('lead') ? [val('lead')] : [] };
        else {
          rp.member = val('member');
          if (t === 'roles.set_lead') rp.leads = val('lead') ? [val('lead')] : [];
          if (t === 'roles.add_key' || t === 'roles.revoke_key') rp.key = val('key');
        }
        evs.push([t, rp]);
        break;
      }
      case 'sprio': {
        var names = [], def = -1, picked = form.querySelector('input[name="pdef"]:checked');
        for (var i = 0; el['pname' + i]; i++) {
          var pname = val('pname' + i).trim();
          if (!pname) continue;
          if (picked && picked.value === String(i)) def = names.length;
          names.push(pname);
        }
        if (!names.length) return toast(wsT("js.tk.toast.prio.none"));
        if (def < 0) return toast(wsT("js.tk.toast.prio.default"));
        if (names.join('\n') === VS.priority.names.join('\n') && def === VS.priority.default) { closeDialog(); return toast(wsT("js.tk.toast.unchanged")); }
        evs.push(['roles.set_priority_levels', { names: names, default: def }]);
        break;
      }
      case 'slabel': {
        var lid = val('label'), ln = val('lname').trim(), lc = val('lcolor').toLowerCase(), cl = lid ? labelOf(lid) : null;
        if (!ln) return toast(wsT("js.tk.toast.label.name"));
        if (!lid) { evs.push(['roles.add_label', { name: ln, color: lc }]); break; }
        if (!cl) { closeDialog(); return; }
        var lp = { label: lid };
        if (ln !== cl.name) lp.name = ln;
        if (lc !== cl.color) lp.color = lc;
        if (!('name' in lp) && !('color' in lp)) { closeDialog(); return toast(wsT("js.tk.toast.unchanged")); }
        evs.push(['roles.edit_label', lp]);
        break;
      }
      case 'satt': {
        var mb = Number(val('maxbytes'));
        if (mb === VS.attachments.max_bytes) { closeDialog(); return toast(wsT("js.tk.toast.unchanged")); }
        evs.push(['roles.set_attachment_limit', { max_bytes: mb }]);
        break;
      }
      default: if (X.dialogs && X.dialogs[kind]) X.dialogs[kind].submit(store, form, H); return;
    }
    commit(evs);
  }

  function quick(k, a) {
    var item = a.getAttribute('data-item'), who = a.getAttribute('data-who'), cid = a.getAttribute('data-cid');
    var box = $('cbox'), origin = CAPS.origin && $('corigin') ? $('corigin').value : 'human';
    // a comment clears the composer once written
    function put(evs, extra) { commit(evs, null, extra); }
    switch (k) {
      case 'confirm': put([['item.confirm', { item: item, assignee: who }]]); break;
      case 'unassign': put([['item.unassign', a.hasAttribute('data-rule') ? { item: item, root: a.getAttribute('data-root'), rule: a.getAttribute('data-rule') } : { item: item, assignee: who }]]); break;
      case 'accept': put([['item.accept', { item: item }]]); break;
      case 'claim': put([['item.claim', { item: item }]]); break;
      case 'unopen': put([['item.unopen', { item: item }]]); break;
      case 'approve': put([['item.approve', { item: item, request: a.getAttribute('data-req') }]]); break;
      case 'unrequest': put([['item.unrequest', { item: item, request: a.getAttribute('data-req') }]]); break;
      case 'uncc': put([['item.uncc', { item: item, member: who }]]); break;
      case 'uncc-org': put([['item.uncc_org', { item: item, org: a.getAttribute('data-org') }]]); break;
      case 'ihide': put([['item.hide', { item: item }]]); break;
      case 'iunhide': put([['item.unhide', { item: item }]]); break;
      case 'chide': put([['comment.hide', { comment: cid }]]); break;
      case 'cunhide': put([['comment.unhide', { comment: cid }]]); break;
      case 'comment': {
        if (!box || !box.value.trim()) return toast(wsT("js.tk.toast.nocomment"));
        var cp = { item: item, body: box.value.trim() };
        if (ui.replyTo) cp.reply_to = ui.replyTo;
        var ms = keptMentions(ui.mdraft, cp.body), crs = refsIn(cp.body);
        if (ms.length) cp.mentions = ms;
        if (crs.length) cp.refs = crs;
        var cas = savedAtts('cbox', cp.body);
        if (cas.length) cp.attachments = cas;
        var store = ui.store, submitted = box.value, mentions = ui.mdraft;
        var post = ui.commentPost = {};
        put([['comment.add', cp, origin]], function (results) {
          if (results.length !== 1 || results[0].status !== 'applied') return false;
          // The post follows the draft across visits. Input invalidates it even
          // if the user replaces the text with an identical comment.
          var view = storeViews.get(store), parked = view && view.drafts.get(item);
          if (parked && parked.commentPost === post && parked.comment === submitted && parked.replyTo === (cp.reply_to || null)) {
            parked.comment = ''; parked.commentPost = null; parked.replyTo = null;
            parked.mdraft = []; parked.adraft = []; parked.uploads = null;
            if (!hasThreadDraft(parked)) view.drafts.delete(item);
            return false;
          }
          if (ui.store !== store || !ui.win || ui.item !== item) return false;
          var live = paintedStore === store && !ui.itemChanged && $('cbox');
          var held = windowHold && windowHold.store === store && windowHold.item === item;
          if (ui.commentPost !== post || ui.mdraft !== mentions || ui.replyTo !== (cp.reply_to || null) ||
              (live ? live.value : held ? windowHold.draft : ui.comment) !== submitted) return 'refresh-thread';
          // A later visit cannot run wrote's close/render path. Settle the
          // matching field now so no deferred reset can consume the next input.
          if (live) live.value = '';
          if (held) windowHold.draft = '';
          ui.comment = ''; ui.commentPost = null; ui.replyTo = null; ui.mdraft = []; ui.adraft = [];
          delete ui.edpv.cbox; delete ui.eatt.cbox;
        });
        break;
      }
    }
  }
