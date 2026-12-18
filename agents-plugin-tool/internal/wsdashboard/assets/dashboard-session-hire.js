  // --- session hire approval ---------------------------------------------------
  // A root session whose "can request sessions" switch is on may ask the
  // owner to create a session for it. The rail marks each pending request
  // (the requester's chip, a pending ghost row under it, and the shell's
  // topbar badge); this fragment adds the arrival toast, the queue popover,
  // the approval modal, and the root switch (a card in the hosted session
  // menu, an item in a CLI lead row's menu). Its pure rules come from the
  // classic session-hire-model build (window.WsSessionHireModel); a page
  // without that build leaves the whole UI off. The queue (GET
  // /session-hire) and the switch (/s/<rid>/hiring) answer viewers on this
  // computer only: another machine's viewer gets a note instead.
  //
  // The toast never takes focus or opens anything by itself; it shows for
  // a request first seen after the page loaded (not for the ones already
  // pending), names the requester, and offers Review. One countdown timer
  // runs while the queue or the modal is open, and stops with them.
  var HIRE_MODEL = window.WsSessionHireModel || null;
  var HIRE_TOAST_MS = 8000;
  var HIRE_LABEL_MAX = 64;
  var hire = {
    now: function () { return Date.now(); },
    seen: new Set(), loaded: false, sig: "", frame: 0, obs: null,
    list: [], fetched: false, lan: false, gen: 0, tick: 0,
    toast: null, toastTimer: 0, queue: null, modal: null
  };
  function hireDisabledHarness(k) {
    if (typeof wsDisabledHarness === "function" && wsDisabledHarness(k)) return true;
    var list = typeof supChoices !== "undefined" && supChoices && Array.isArray(supChoices.disabled_harnesses) ? supChoices.disabled_harnesses : [];
    var key = String(k == null ? "" : k).trim().toLowerCase();
    if (key === "pi") key = "werk";
    return !!key && list.some(function (item) { return String(item == null ? "" : item).trim().toLowerCase() === key; });
  }
  function hireAccountChanged(event) {
    var detail = event && event.detail;
    if (detail && Array.isArray(detail.disabled_harnesses) && typeof wsSetDisabledHarnesses === "function") wsSetDisabledHarnesses(detail.disabled_harnesses);
    var M = hire.modal;
    if (!M || M.busy) return;
    hireModalDraw();
    var redraw = function () { if (hire.modal === M) hireModalDraw(); };
    if (typeof leadChoices === "function") leadChoices(redraw, redraw, function () { return hire.modal === M; });
  }
  if (HIRE_MODEL && typeof doc !== "undefined" && doc && typeof doc.addEventListener === "function") doc.addEventListener("ws-account-changed", hireAccountChanged);
  function hireRail() { return doc.getElementById("rail"); }
  function hireRow(rid) {
    var rail = hireRail();
    if (!rail || !rid) return null;
    var key = window.CSS && window.CSS.escape ? window.CSS.escape(rid) : String(rid).replace(/["\\]/g, "\\$&");
    return rail.querySelector('.rs[data-rid="' + key + '"]');
  }
  function hireName(rid) {
    var row = hireRow(rid);
    if (typeof railName === "function") return railName(row) || rid || "";
    var nm = row && row.querySelector(".rid");
    return (nm && nm.textContent) || rid || "";
  }
  function hireFind(id) {
    for (var i = 0; i < hire.list.length; i++) if (hire.list[i].id === id) return i;
    return -1;
  }
  function hireMs(v) { return HIRE_MODEL.timeMs(v); }

  // --- rail marks: arrivals and the badge --------------------------------------
  // hireScan reads the rail's ghost rows: the badge counts their distinct
  // requests, and a request not seen before (after the first scan) toasts.
  function hireScan() {
    hire.frame = 0;
    var rail = hireRail(), ghosts = rail ? Array.prototype.slice.call(rail.querySelectorAll(".d-hire-ghost")) : [];
    var ids = ghosts.map(function (g) { return g.getAttribute("data-hire-id") || ""; }).filter(Boolean);
    var fresh = HIRE_MODEL.newArrivals(hire.seen, ids, !hire.loaded);
    hire.loaded = true;
    ids.forEach(function (id) { hire.seen.add(id); });
    hireBadge(HIRE_MODEL.distinctCount(ids));
    var sig = ids.slice().sort().join("\n");
    if (sig === hire.sig) return;
    hire.sig = sig;
    if (fresh.length) hireArrived(fresh, ghosts);
    if (fresh.length || hire.queue || hire.modal) hireLoad();
  }
  function hireBadge(n) {
    var b = doc.getElementById("d-hire-badge");
    if (!b) return;
    var text = n ? wsTn("js.hire.badge", n) : "";
    if (b.textContent !== text) b.textContent = text;
    if (b.hidden !== !n) b.hidden = !n;
  }
  function hireTouches(nodes) {
    for (var i = 0; i < nodes.length; i++) {
      var n = nodes[i];
      if (n.nodeType === 1 && (n.classList.contains("d-hire-ghost") || n.querySelector(".d-hire-ghost"))) return true;
    }
    return false;
  }
  // hireWatch rescans once per frame after a rail re-render that adds or
  // removes ghost rows (a region swap or a row patch); other rail churn
  // (times, spinners) costs a node check and nothing more.
  function hireWatch() {
    var rail = hireRail();
    if (!rail) return;
    if (typeof MutationObserver === "function") {
      hire.obs = new MutationObserver(function (records) {
        if (hire.frame) return;
        for (var i = 0; i < records.length; i++) {
          if (hireTouches(records[i].addedNodes) || hireTouches(records[i].removedNodes)) {
            hire.frame = requestAnimationFrame(hireScan);
            return;
          }
        }
      });
      hire.obs.observe(rail, { childList: true, subtree: true });
    }
    hireScan();
  }
  function hireArrived(ids, ghosts) {
    var id = ids[ids.length - 1], g = null;
    for (var i = 0; i < ghosts.length; i++) if (ghosts[i].getAttribute("data-hire-id") === id) g = ghosts[i];
    var rid = g ? g.getAttribute("data-hire-requester") || "" : "";
    hireToastShow(id, hireName(rid), g ? g.textContent : "", ids.length - 1);
  }

  // --- toast ---------------------------------------------------------------------
  function hireToastShow(id, who, line, more) {
    hireToastHide();
    var t = mk("div", "d-hire-toast");
    t.setAttribute("role", "status");
    t.setAttribute("aria-live", "polite");
    t.setAttribute("data-hire-id", id);
    var hd = t.appendChild(mk("div", "d-hire-toast-hd"));
    hd.appendChild(mk("b", "d-hire-toast-title", wsT("js.hire.toast.title", who)));
    if (more > 0) hd.appendChild(mk("span", "d-hire-toast-more", wsTn("js.hire.toast.more", more)));
    var x = hd.appendChild(rpBtn("d-hire-x", "×"));
    x.setAttribute("aria-label", wsT("js.hire.close"));
    x.title = wsT("js.hire.close");
    x.addEventListener("click", hireToastHide);
    var ln = t.appendChild(mk("div", "d-hire-toast-line", line));
    var rv = t.appendChild(rpBtn("d-hire-toast-review", wsT("js.hire.toast.review")));
    rv.addEventListener("click", function () {
      hireToastHide();
      hireModalOpen(id, null);
    });
    doc.body.appendChild(t);
    hire.toast = { el: t, id: id, line: ln };
    hire.toastTimer = setTimeout(hireToastHide, HIRE_TOAST_MS);
    hireToastLine();
  }
  // hireToastLine fills the toast with the request's label and reason once
  // the queue is read.
  function hireToastLine() {
    var T = hire.toast, i = T ? hireFind(T.id) : -1;
    if (i < 0) return;
    var p = hire.list[i], label = p.label || "", why = HIRE_MODEL.snippet(p.reason, 80);
    var text = why ? wsT("js.hire.toast.line", label || hireName(p.requester), why) : label;
    if (text && T.line.textContent !== text) T.line.textContent = text;
  }
  function hireToastHide() {
    if (hire.toastTimer) clearTimeout(hire.toastTimer);
    hire.toastTimer = 0;
    if (hire.toast && hire.toast.el.parentNode) hire.toast.el.parentNode.removeChild(hire.toast.el);
    hire.toast = null;
  }

  // --- queue read and countdowns ---------------------------------------------------
  function hireLoad() {
    var gen = ++hire.gen;
    tkFetch("/session-hire", undefined, function (status, v) {
      if (gen !== hire.gen) return;
      if (status === 404) { hire.fetched = true; hire.lan = true; hire.list = []; }
      else if (status === 200 && Array.isArray(v)) { hire.fetched = true; hire.lan = false; hire.list = HIRE_MODEL.orderQueue(v); }
      hireToastLine();
      hireQueueDraw();
      hireModalSync(true);
    });
  }
  function hireTickSync() {
    var on = !!(hire.queue || hire.modal);
    if (on && !hire.tick) hire.tick = setInterval(hireTick, 1000);
    else if (!on && hire.tick) { clearInterval(hire.tick); hire.tick = 0; }
  }
  function hireCd(node, p) {
    var c = HIRE_MODEL.countdown(hireMs(p.expires_at), hire.now());
    var text = c.expired ? wsT("js.hire.expired") : c.text;
    if (node.textContent !== text) node.textContent = text;
    node.classList.toggle("soon", c.soon);
    return c;
  }
  function hireTick() {
    var Q = hire.queue, M = hire.modal;
    if (Q) Array.prototype.forEach.call(Q.list.children, function (r) {
      var i = hireFind(r.getAttribute("data-hire-id") || "");
      if (i >= 0) hireCd(r.querySelector(".d-hire-cd"), hire.list[i]);
    });
    if (M && M.p) hireModalExp();
  }

  // --- queue popover ---------------------------------------------------------------
  // The badge (all requests) or a requester's chip (its oldest request
  // picked and scrolled to) opens the one queue, oldest first.
  function hireQueueOpen(anchor, requester) {
    hireQueueClose(false);
    var q = mk("div", "d-hire-queue");
    q.setAttribute("role", "dialog");
    q.setAttribute("aria-label", wsT("js.hire.queue.title"));
    q.tabIndex = -1;
    var hd = q.appendChild(mk("div", "d-hire-q-hd"));
    hd.appendChild(mk("b", "d-hire-q-title", wsT("js.hire.queue.title")));
    hd.appendChild(mk("span", "d-hire-q-sub", wsT("js.hire.queue.sub")));
    var note = q.appendChild(mk("p", "d-hire-q-note"));
    var list = q.appendChild(mk("div", "d-hire-q-list"));
    list.setAttribute("role", "list");
    doc.body.appendChild(q);
    hire.queue = { el: q, list: list, note: note, anchor: anchor, requester: requester || "", picked: false, sig: null };
    hireQueuePlace();
    hireQueueDraw();
    hireLoad();
    hireTickSync();
    if (q.focus) q.focus();
  }
  function hireQueuePlace() {
    var Q = hire.queue;
    if (!Q || !Q.anchor || !Q.anchor.getBoundingClientRect) return;
    var r = Q.anchor.getBoundingClientRect(), w = Q.el.offsetWidth || 340, vw = window.innerWidth || 1024;
    // From the rail the popover opens beside it, so the requester's own
    // rows (the ghosts it lists) stay readable; elsewhere it drops below.
    var rail = hireRail(), inRail = rail && rail.contains(Q.anchor), rr = inRail ? rail.getBoundingClientRect() : null;
    Q.el.style.top = Math.round(inRail ? Math.max(8, r.top - 4) : r.bottom + 6) + "px";
    Q.el.style.left = Math.round(Math.max(8, Math.min(inRail ? rr.right + 8 : r.left, vw - w - 8))) + "px";
  }
  function hireQueueDraw() {
    var Q = hire.queue;
    if (!Q) return;
    var rows = hire.list;
    var note = hire.lan ? wsT("js.hire.lan") : !hire.fetched ? wsT("js.hire.loading") : !rows.length ? wsT("js.hire.queue.empty") : "";
    if (Q.note.textContent !== note) Q.note.textContent = note;
    Q.note.hidden = !note;
    Q.note.classList.toggle("lan", hire.lan);
    var sig = rows.map(function (p) { return p.id + "\u0000" + (p.label || "") + "\u0000" + (p.reason || ""); }).join("\n");
    if (Q.sig !== sig) {
      Q.sig = sig;
      Q.list.textContent = "";
      rows.forEach(function (p) {
        var r = Q.list.appendChild(rpBtn("d-hire-q-row", ""));
        r.setAttribute("role", "listitem");
        r.setAttribute("data-hire-id", p.id);
        var top = r.appendChild(mk("span", "d-hire-q-top"));
        top.appendChild(mk("span", "d-hire-q-who", hireName(p.requester) + (p.label ? " · " + p.label : "")));
        top.appendChild(mk("span", "d-hire-cd"));
        var why = HIRE_MODEL.snippet(p.reason, 120);
        if (why) r.appendChild(mk("span", "d-hire-q-why", why));
        r.addEventListener("click", function () { hireModalOpen(p.id, Q.anchor); });
      });
    }
    Array.prototype.forEach.call(Q.list.children, function (r, i) {
      hireCd(r.querySelector(".d-hire-cd"), rows[i]);
    });
    if (!Q.picked && Q.requester && hire.fetched) {
      Q.picked = true;
      var at = HIRE_MODEL.firstFrom(rows, Q.requester), sel = at >= 0 ? Q.list.children[at] : null;
      if (sel) {
        sel.classList.add("is-sel");
        if (sel.scrollIntoView) sel.scrollIntoView({ block: "nearest" });
        if (sel.focus) sel.focus();
      }
    }
  }
  function hireQueueClose(refocus) {
    var Q = hire.queue;
    if (!Q) return;
    hire.queue = null;
    if (Q.el.parentNode) Q.el.parentNode.removeChild(Q.el);
    hireTickSync();
    if (refocus && Q.anchor && Q.anchor.isConnected && Q.anchor.focus) Q.anchor.focus();
  }

  // --- approval modal --------------------------------------------------------------
  function hireDefaultMode(k) {
    var modes = leadModes(k), h = supHarness(k) || {};
    var preferred = h.default_permission_mode || { claude: "auto", codex: "danger-full-access", agy: "bypass", werk: "full-access" }[k];
    return modes.indexOf(preferred) >= 0 ? preferred : modes[0] || "";
  }
  // hireDefaults are the new-session popover's last picks for harness k
  // (its saved harness when k is empty).
  function hireDefaults(k) {
    var saved = {};
    try { saved = JSON.parse(localStorage.getItem("ws.dashboard.newSession")) || {}; } catch (_) { saved = {}; }
    if (!saved || typeof saved !== "object") saved = {};
    var harness = k || (typeof saved.harness === "string" && saved.harness) || "claude";
    if (!k && hireDisabledHarness(harness)) {
      var hs = typeof leadHarnesses === "function" ? leadHarnesses() : [];
      var enabled = null;
      for (var i = 0; i < hs.length; i++) if (hs[i] && hs[i].harness && !hireDisabledHarness(hs[i].harness)) { enabled = hs[i].harness; break; }
      harness = enabled || (hireDisabledHarness("claude") ? "" : "claude");
    }
    var by = saved.harnesses && typeof saved.harnesses === "object" ? saved.harnesses[harness] : null;
    if (!by || typeof by !== "object") by = {};
    return {
      harness: harness, provider: String(by.provider || ""), model: String(by.model || ""), effort: String(by.effort || ""),
      permission_mode: String(by.mode || "") || hireDefaultMode(harness), plugin_isolation: by.iso === "isolated" ? "isolated" : "default"
    };
  }
  function hirePrefill(p, harness, label) {
    var req = !harness || harness === p.harness ? p : { id: p.id, harness: harness };
    var f = HIRE_MODEL.prefill(req, hireDefaults(req.harness || ""));
    if (label !== undefined) f.label = label;
    return f;
  }
  function hireOff(k) {
    var h = supHarness(k);
    return hireDisabledHarness(k) || (!!h && (h.lead === true ? h.available !== true : h.available === false));
  }
  function hireModalBuild() {
    var M = { id: "", index: 0, p: null, form: null, drafts: Object.create(null), touched: false, busy: false, err: "", segSig: "", seg: Object.create(null), opener: null };
    var scrim = M.el = mk("div", "d-hire-scrim");
    var box = M.box = scrim.appendChild(mk("div", "d-hire-modal"));
    box.setAttribute("role", "dialog");
    box.setAttribute("aria-modal", "true");
    box.tabIndex = -1;
    var hd = box.appendChild(mk("div", "d-hire-m-hd"));
    var title = hd.appendChild(mk("h2", "d-hire-m-title", wsT("js.hire.modal.title")));
    title.id = rpId();
    box.setAttribute("aria-labelledby", title.id);
    var pg = hd.appendChild(mk("div", "d-hire-pager"));
    M.prev = pg.appendChild(rpBtn("d-hire-prev", "‹"));
    M.prev.setAttribute("aria-label", wsT("js.hire.prev"));
    M.pos = pg.appendChild(mk("span", "d-hire-pos"));
    M.next = pg.appendChild(rpBtn("d-hire-next", "›"));
    M.next.setAttribute("aria-label", wsT("js.hire.next"));
    M.exp = hd.appendChild(mk("span", "d-hire-exp"));
    var x = hd.appendChild(rpBtn("d-hire-x", "×"));
    x.setAttribute("aria-label", wsT("js.hire.close"));
    x.title = wsT("js.hire.close");
    M.note = box.appendChild(mk("p", "d-hire-m-note"));
    var body = M.body = box.appendChild(mk("div", "d-hire-m-body"));
    var from = body.appendChild(mk("div", "d-hire-from"));
    from.appendChild(mk("span", "d-hire-from-l", wsT("js.hire.from")));
    M.who = from.appendChild(mk("b", "d-hire-who"));
    M.rid = from.appendChild(mk("code", "d-hire-rid"));
    M.seen = from.appendChild(mk("span", "d-hire-seen"));
    var rs = body.appendChild(mk("div", "d-hire-sec"));
    rs.appendChild(mk("div", "d-hire-lbl", wsT("js.hire.reason")));
    M.reason = rs.appendChild(mk("div", "d-hire-reason"));
    M.ctx = body.appendChild(mk("details", "d-hire-ctx"));
    var sum = M.ctx.appendChild(mk("summary"));
    sum.appendChild(mk("span", null, wsT("js.hire.ctx")));
    M.ctxN = sum.appendChild(mk("span", "d-hire-ctx-n"));
    M.ctxBody = M.ctx.appendChild(mk("pre", "d-hire-ctx-body"));
    var grid = body.appendChild(mk("div", "d-hire-grid"));
    grid.appendChild(mk("div", "d-hire-lbl", wsT("js.sup.harness")));
    var seg = M.segEl = grid.appendChild(mk("div", "d-hire-hs spseg"));
    seg.setAttribute("role", "radiogroup");
    seg.setAttribute("aria-label", wsT("js.sup.harness"));
    var rbox = grid.appendChild(mk("div", "d-hire-rows"));
    M.rows = leadRows(rbox, function () {
      M.touched = true;
      M.form = hireFormRead();
      hireRowsSet();
      hireReqDraw();
    }, null, true);
    M.req = grid.appendChild(mk("p", "d-hire-req"));
    var ls = body.appendChild(mk("div", "d-hire-sec"));
    var ll = ls.appendChild(mk("label", "d-hire-lbl", wsT("js.hire.label")));
    M.label = ls.appendChild(mk("input", "d-hire-label"));
    M.label.type = "text";
    M.label.id = rpId();
    ll.htmlFor = M.label.id;
    M.label.maxLength = HIRE_LABEL_MAX;
    M.label.spellcheck = false;
    M.label.setAttribute("autocomplete", "off");
    M.label.placeholder = wsT("js.hire.label.placeholder");
    M.label.addEventListener("input", function (e) {
      M.touched = true;
      M.form = hireFormRead();
      if (!e.isComposing) hireLabelValid(M.label, true);
    });
    var ws = body.appendChild(mk("div", "d-hire-sec"));
    ws.appendChild(mk("div", "d-hire-lbl", wsT("js.hire.worktree")));
    var wt = ws.appendChild(mk("div", "d-hire-wt"));
    wt.appendChild(gIcon("lock"));
    M.path = wt.appendChild(mk("code", "d-hire-path"));
    M.same = wt.appendChild(mk("span", "d-hire-same"));
    M.info = body.appendChild(mk("p", "d-hire-info"));
    M.errEl = box.appendChild(mk("p", "d-hire-err"));
    M.errEl.setAttribute("role", "alert");
    var ft = M.foot = box.appendChild(mk("div", "d-hire-m-ft"));
    M.why = ft.appendChild(mk("input", "d-hire-rreason"));
    M.why.type = "text";
    M.why.spellcheck = false;
    M.why.setAttribute("autocomplete", "off");
    M.why.placeholder = wsT("js.hire.reject.placeholder");
    M.why.setAttribute("aria-label", wsT("js.hire.reject.placeholder"));
    M.reject = ft.appendChild(rpBtn("d-hire-reject", wsT("js.hire.reject")));
    M.approve = ft.appendChild(rpBtn("d-hire-approve", wsT("js.hire.approve")));
    M.prev.addEventListener("click", function () { hireModalStep(-1); });
    M.next.addEventListener("click", function () { hireModalStep(1); });
    x.addEventListener("click", function () { hireModalClose(); });
    scrim.addEventListener("click", function (e) { if (e.target === scrim) hireModalClose(); });
    scrim.addEventListener("keydown", function (e) {
      if (e.key !== "Escape" || e.isComposing) return;
      e.preventDefault();
      e.stopPropagation();
      hireModalClose();
    });
    M.approve.addEventListener("click", hireApprove);
    M.reject.addEventListener("click", hireReject);
    return M;
  }
  // hireModalOpen opens the modal on request id; opener gets focus back.
  function hireModalOpen(id, opener) {
    hireQueueClose(false);
    var M = hire.modal;
    if (!M) {
      M = hire.modal = hireModalBuild();
      doc.body.appendChild(M.el);
      M.opener = opener || doc.activeElement || null;
      var redraw = function () { if (hire.modal === M) hireModalDraw(); };
      if (typeof wsAdoptChoicesDisabled === "function" && supChoices && !supChoices.wsStale) wsAdoptChoicesDisabled(supChoices);
      leadChoices(redraw, redraw, function () { return hire.modal === M; });
    } else hireDraftSave();
    M.id = id;
    M.err = "";
    M.touched = false;
    M.form = null;
    M.p = null;
    hireModalSync(false);
    hireLoad();
    hireTickSync();
    if (M.box.focus) M.box.focus();
  }
  function hireModalClose() {
    var M = hire.modal;
    // inert while an approve/reject is in flight: its outcome lands in the open modal
    if (!M || M.busy) return;
    hire.modal = null;
    M.rows.picker?.dispose();
    if (M.el.parentNode) M.el.parentNode.removeChild(M.el);
    hireTickSync();
    if (M.opener && M.opener.isConnected && M.opener.focus) M.opener.focus();
  }
  // hireModalSync follows the queue: after a fresh read (loaded), a
  // request closed elsewhere moves the modal to the one now at its place
  // (and says so); none left closes it. Before it, a request the held
  // list lacks waits for the read.
  function hireModalSync(loaded) {
    var M = hire.modal;
    if (!M) return;
    if (hire.fetched && !hire.lan) {
      var i = hireFind(M.id);
      if (i < 0 && !loaded) M.p = null;
      else if (i < 0) {
        M.err = wsT("js.hire.closed");
        if (!hire.list.length) {
          var msg = M.err;
          hireModalClose();
          if (msg) toast(msg);
          return;
        }
        i = Math.min(M.index, hire.list.length - 1);
        hireModalShow(i);
      } else if (!M.p || M.p.id !== M.id) hireModalShow(i);
      else { M.index = i; M.p = hire.list[i]; }
    }
    hireModalDraw();
  }
  // hireDraftSave keeps the shown request's edits while the pager moves.
  function hireDraftSave() {
    var M = hire.modal;
    if (M.p && M.form) M.drafts[M.p.id] = { form: hireFormRead(), why: M.why.value, touched: M.touched };
  }
  function hireModalShow(i) {
    var M = hire.modal, p = hire.list[i];
    M.rows.picker?.close();
    hireDraftSave();
    M.index = i;
    M.id = p.id;
    M.p = p;
    var d = M.drafts[p.id];
    M.form = d ? d.form : hirePrefill(p);
    M.touched = d ? d.touched : false;
    M.why.value = d ? d.why : "";
    M.label.value = M.form.label;
    M.label.setAttribute("aria-invalid", String(M.label.value.includes("/")));
  }
  function hireModalStep(delta) {
    var M = hire.modal, pg = HIRE_MODEL.pager(M.index + delta, hire.list.length);
    if (pg.index < 0 || pg.index === M.index) return;
    M.err = "";
    hireModalShow(pg.index);
    hireModalDraw();
  }
  function hireFormRead() {
    var M = hire.modal, f = M.form || hirePrefill(M.p || { id: "" });
    var pick = leadModelPick(M.rows.model.value || "");
    return {
      harness: f.harness, provider: pick.provider, model: pick.model, effort: M.rows.effort.value || "",
      label: M.label.value, permission_mode: M.rows.free(), plugin_isolation: f.plugin_isolation
    };
  }
  function hireRowsSet() {
    var M = hire.modal, f = M.form;
    M.rows.set(f.harness, { model: leadModelKey(f.model, f.provider), effort: f.effort, mode: f.permission_mode, provider: f.provider });
    M.rows.disable(M.busy || hireDisabledHarness(f.harness));
  }
  function hirePickHarness(k) {
    var M = hire.modal;
    if (!M.p || M.busy || k === M.form.harness || hireDisabledHarness(k)) return;
    M.touched = true;
    M.form = hirePrefill(M.p, k, M.label.value);
    hireModalDraw();
  }
  function hireSegDraw() {
    var M = hire.modal, hs = leadHarnesses().map(function (h) { return h.harness; });
    if (M.form && hs.indexOf(M.form.harness) < 0) hs.push(M.form.harness);
    var sig = hs.join("\n");
    if (M.segSig !== sig) {
      M.segSig = sig;
      M.segEl.textContent = "";
      M.seg = Object.create(null);
      hs.forEach(function (k) {
        var b = M.seg[k] = M.segEl.appendChild(rpBtn("", ""));
        b.appendChild(mk("b", null, permHarness(k)));
        b.setAttribute("role", "radio");
        b.setAttribute("data-harness", k);
        b.addEventListener("click", function () { hirePickHarness(k); });
      });
    }
    hs.forEach(function (k) {
      var b = M.seg[k], off = hireOff(k), h = supHarness(k);
      b.setAttribute("aria-checked", String(!!M.form && M.form.harness === k));
      b.disabled = M.busy || off;
      b.title = off ? wsT("js.sup.unavail", k, (h && h.error) || "") : "";
    });
  }
  function hireReqDraw() {
    var M = hire.modal, p = M.p, asked = [p.harness, p.model, p.effort].filter(Boolean).join(" · ");
    var ch = HIRE_MODEL.changedFromRequest(p, M.form);
    var text = asked ? wsT("js.hire.requested", asked) + (ch.any ? " · " + wsT("js.hire.changed") : "") : "";
    if (M.req.textContent !== text) M.req.textContent = text;
    M.req.hidden = !text;
    M.req.classList.toggle("is-changed", ch.any);
  }
  function hireModalExp() {
    var M = hire.modal, c = HIRE_MODEL.countdown(hireMs(M.p.expires_at), hire.now());
    var text = c.expired ? wsT("js.hire.expired") : wsT("js.hire.expires", c.text);
    if (M.exp.textContent !== text) M.exp.textContent = text;
    M.exp.classList.toggle("soon", c.soon);
  }
  function hireModalDraw() {
    var M = hire.modal;
    if (!M) return;
    var ready = hire.fetched && !hire.lan && !!M.p;
    var note = hire.lan ? wsT("js.hire.lan") : !ready ? wsT("js.hire.loading") : "";
    if (M.note.textContent !== note) M.note.textContent = note;
    M.note.hidden = !note;
    M.note.classList.toggle("lan", hire.lan);
    M.body.hidden = !ready;
    M.foot.hidden = !ready;
    M.exp.hidden = !ready;
    var pg = HIRE_MODEL.pager(M.index, ready ? hire.list.length : 0);
    M.pos.textContent = pg.total ? wsT("js.hire.pager", pg.position, pg.total) : "";
    M.prev.disabled = M.busy || !pg.hasPrev;
    M.next.disabled = M.busy || !pg.hasNext;
    M.errEl.textContent = M.err;
    M.errEl.hidden = !M.err;
    if (!ready) { M.rows.picker?.close(); return; }
    var p = M.p, row = hireRow(p.requester || ""), who = hireName(p.requester);
    if (!M.touched && !M.drafts[p.id]) M.form = hirePrefill(p, "", M.label.value || p.label || "");
    M.who.textContent = who;
    M.rid.textContent = "id:" + (p.requester || "");
    var hb = row && row.querySelector(".hb"), model = row && row.querySelector(".rhc-mid");
    M.seen.textContent = [hb ? hb.getAttribute("data-h") || "" : "", model ? model.textContent : ""].filter(Boolean).join(" · ");
    M.seen.hidden = !M.seen.textContent;
    M.reason.textContent = p.reason || wsT("js.hire.reason.none");
    M.reason.classList.toggle("none", !p.reason);
    var ctx = p.recovery_context || "";
    M.ctx.hidden = !ctx;
    M.ctxN.textContent = ctx ? wsTn("js.hire.ctx.chars", Array.from(ctx).length) : "";
    if (M.ctxBody.textContent !== ctx) { M.ctxBody.textContent = ctx; M.ctx.open = false; }
    hireSegDraw();
    hireRowsSet();
    hireReqDraw();
    M.path.textContent = p.root || "";
    M.path.title = p.root || "";
    M.same.textContent = wsT("js.hire.worktree.same", who);
    M.info.textContent = wsT("js.hire.note", who);
    M.label.disabled = M.busy;
    M.why.disabled = M.busy;
    M.reject.disabled = M.busy;
    M.approve.disabled = M.busy || hireOff(M.form.harness);
    hireModalExp();
  }
  function hireBusy(on) {
    hire.modal.busy = on;
    hire.modal.box.classList.toggle("busy", on);
    hireModalDraw();
  }
  // hireDone drops a request the owner settled here and moves to the next.
  function hireDone(id) {
    var M = hire.modal, i = hireFind(id);
    if (i >= 0) hire.list.splice(i, 1);
    delete M.drafts[id];
    M.p = null;
    M.form = null;
    M.err = "";
    if (!hire.list.length) { hireModalClose(); hireLoad(); return; }
    var at = Math.min(M.index, hire.list.length - 1);
    M.id = hire.list[at].id;
    hireModalShow(at);
    hireModalDraw();
    hireLoad();
  }
  function hireFail(status, v, text) {
    var M = hire.modal;
    if (!M) return;
    if (status === 409 && v && v.id) { M.err = wsT("js.hire.closed"); hireModalDraw(); hireLoad(); return; }
    M.err = status ? String(text || "").trim() || "HTTP " + status : wsT("js.post.unreachable");
    hireModalDraw();
  }
  function hireSend(verb, body, ok) {
    var M = hire.modal;
    if (!M || !M.p || M.busy) return;
    var id = M.p.id;
    M.err = "";
    hireBusy(true);
    tkFetch("/session-hire/" + encodeURIComponent(id) + "/" + verb, body, function (status, v, _tag, text) {
      if (hire.modal !== M) return;
      hireBusy(false);
      if (status === 200) { ok(v); hireDone(id); }
      else hireFail(status, v, text);
    });
  }
  // Approval creates a new child, including when the label was prefilled.
  function hireLabelValid(input, typing) {
    var invalid = input.value.includes("/");
    if (invalid && (!typing || input.getAttribute("aria-invalid") !== "true")) toast(wsT("js.label.fail", "🚫 /"));
    input.setAttribute("aria-invalid", String(invalid));
    return !invalid;
  }
  function hireApprove() {
    var M = hire.modal;
    if (!M || !M.p || hireOff(M.form && M.form.harness) || !hireLabelValid(M.label)) return;
    var body = HIRE_MODEL.launchBody(hireFormRead());
    hireSend("approve", body, function (v) { toast(wsT("js.hire.created", body.label || (v && v.label) || (v && v.session) || "")); });
  }
  function hireReject() {
    var M = hire.modal;
    if (!M || !M.p) return;
    hireSend("reject", HIRE_MODEL.rejectBody(M.why.value), function () { toast(wsT("js.hire.rejected")); });
  }

  // --- root switch -----------------------------------------------------------------
  // hireFlag reads (enabled undefined) or sets a root session's switch.
  function hireFlag(rid, enabled, done) {
    tkFetch("/s/" + encodeURIComponent(rid) + "/hiring", enabled === undefined ? undefined : { enabled: !!enabled }, done);
  }
  function hireFlagErr(status, text) {
    return status ? String(text || "").trim() || "HTTP " + status : wsT("js.post.unreachable");
  }
  // hireToggleCard mounts the switch as a card in the hosted session menu
  // under host; open(rid) reads its state (the card stays hidden for a
  // session that cannot have one, or a viewer on another machine).
  function hireToggleCard(host) {
    if (!HIRE_MODEL) return null;
    var C = { gen: 0, rid: "", meta: null, busy: false, err: "" };
    var card = C.el = host.appendChild(mk("section", "lmenu-card lmenu-tog-card d-hire-root-card"));
    card.hidden = true;
    var row = card.appendChild(mk("div", "lmenu-tog-row"));
    var left = row.appendChild(mk("div", "lmenu-tog-left"));
    left.appendChild(mk("span", "lmenu-tog-title", wsT("js.hire.root.title")));
    var sw = row.appendChild(rpBtn("lmenu-sw d-hire-sw", ""));
    sw.setAttribute("role", "switch");
    sw.setAttribute("aria-label", wsT("js.hire.root.title"));
    var st = sw.appendChild(mk("span", "lmenu-sw-state"));
    sw.appendChild(mk("i"));
    var desc = card.appendChild(mk("p", "d-hire-root-desc", wsT("js.hire.root.desc")));
    var why = card.appendChild(mk("p", "d-hire-root-why"));
    desc.id = rpId();
    sw.setAttribute("aria-describedby", desc.id);
    function draw() {
      var v = HIRE_MODEL.toggleView(C.meta);
      sw.setAttribute("aria-checked", String(v.checked));
      st.textContent = wsT(v.checked ? "js.hire.root.on" : "js.hire.root.off");
      sw.disabled = C.busy || v.disabled;
      var text = C.err || (v.disabled ? wsT(v.reasonKey) : "");
      why.textContent = text;
      why.hidden = !text;
      why.classList.toggle("err", !!C.err);
      card.classList.toggle("is-locked", v.disabled);
    }
    sw.addEventListener("click", function () {
      var v = HIRE_MODEL.toggleView(C.meta), gen = C.gen;
      if (C.busy || v.disabled) return;
      C.busy = true;
      C.err = "";
      draw();
      hireFlag(C.rid, !v.checked, function (status, m, _tag, text) {
        if (gen !== C.gen) return;
        C.busy = false;
        if (status === 200) C.meta = { enabled: m.enabled === true, hired: m.hired === true, locked: (C.meta && C.meta.locked) || "" };
        else C.err = hireFlagErr(status, text);
        draw();
      });
    });
    C.open = function (rid) {
      var gen = ++C.gen;
      C.rid = rid;
      C.meta = null;
      C.busy = false;
      C.err = "";
      card.hidden = true;
      if (!rid) return;
      hireFlag(rid, undefined, function (status, m) {
        if (gen !== C.gen) return;
        card.hidden = status !== 200;
        if (status === 200) { C.meta = m; draw(); }
        if (typeof railPopPlace === "function") railPopPlace();
      });
    };
    C.close = function () { C.gen++; C.busy = false; };
    return C;
  }
  // hireMenuItem adds the switch to a CLI lead row's menu: add(icon, text,
  // fn) makes the item, live() says the menu still shows this row. The
  // item appears once the session's state is read.
  function hireMenuItem(add, rid, live) {
    if (!HIRE_MODEL) return null;
    var meta = null, busy = false;
    var b = add("", wsT("js.hire.root.title"), function () {
      var v = HIRE_MODEL.toggleView(meta);
      if (busy || v.disabled) return;
      busy = true;
      b.classList.add("busy");
      hireFlag(rid, !v.checked, function (status, m, _tag, text) {
        busy = false;
        b.classList.remove("busy");
        if (status === 200) meta = { enabled: m.enabled === true, hired: m.hired === true, locked: (meta && meta.locked) || "" };
        else toast(hireFlagErr(status, text));
        if (live()) draw();
      });
    });
    b.setAttribute("role", "menuitemcheckbox");
    b.classList.add("d-hire-mi");
    b.hidden = true;
    var pill = b.appendChild(mk("span", "d-hire-mi-sw"));
    var why = b.appendChild(mk("span", "d-hire-mi-why"));
    function draw() {
      var v = HIRE_MODEL.toggleView(meta);
      b.setAttribute("aria-checked", String(v.checked));
      pill.textContent = wsT(v.checked ? "js.hire.root.on" : "js.hire.root.off");
      pill.setAttribute("data-on", String(v.checked));
      if (v.disabled) b.setAttribute("aria-disabled", "true");
      else b.removeAttribute("aria-disabled");
      b.title = v.disabled ? wsT(v.reasonKey) : wsT("js.hire.root.desc");
      why.textContent = v.disabled ? wsT(v.reasonKey) : "";
      why.hidden = !v.disabled;
    }
    hireFlag(rid, undefined, function (status, m) {
      if (!live() || status !== 200) return;
      meta = m;
      b.hidden = false;
      draw();
      if (typeof railPopPlace === "function") railPopPlace();
    });
    return b;
  }

  // --- openers ---------------------------------------------------------------------
  function hireOpener(t) { return t && t.closest ? t.closest("[data-hire-open], .d-hire-ghost") : null; }
  function hireActivate(o) {
    if (o.classList.contains("d-hire-ghost")) { hireModalOpen(o.getAttribute("data-hire-id") || "", o); return; }
    if (hire.queue && hire.queue.anchor === o) { hireQueueClose(true); return; }
    hireQueueOpen(o, o.getAttribute("data-hire-open") || "");
  }
  function hireInit() {
    if (!HIRE_MODEL || !doc.body) return;
    doc.addEventListener("click", function (e) {
      var o = hireOpener(e.target);
      if (!o) return;
      e.preventDefault();
      e.stopPropagation();
      hireActivate(o);
    }, true);
    doc.addEventListener("keydown", function (e) {
      var t = e.target;
      if (hire.queue && e.key === "Escape" && !e.isComposing) {
        e.preventDefault();
        e.stopPropagation();
        hireQueueClose(true);
        return;
      }
      if ((e.key !== "Enter" && e.key !== " ") || !t || !t.classList || !t.classList.contains("d-hire-ghost")) return;
      e.preventDefault();
      e.stopPropagation();
      hireActivate(t);
    }, true);
    doc.addEventListener("pointerdown", function (e) {
      var Q = hire.queue;
      if (Q && !Q.el.contains(e.target) && !hireOpener(e.target)) hireQueueClose(false);
    }, true);
    window.addEventListener("resize", function () { if (hire.queue) hireQueuePlace(); });
    hireWatch();
  }
  hireInit();
