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
