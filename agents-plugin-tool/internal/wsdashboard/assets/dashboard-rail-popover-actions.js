  // --- rail: the archived and deleted lists' popup -------------------------------
  // Worktrees open a list from its button, plain folders from the menu. The rows themselves stay in the rendered rail as a
  // hidden source (.rended, never shown); a click on a button opens this
  // popup, a header, the two lists as tabs, a live filter, and a bounded
  // scrolling list of copies of the source rows, so a long history never
  // pushes the live rows down. The popup sits in the rail but outside the
  // swapped region, so it survives a swap: railPopSync calls P.sync, which
  // redraws the list from the new render and keeps the filter, the scroll
  // position, and the focused row's button. The copies are plain rail rows
  // (the rail's click handling reaches them): a link opens the session, the
  // unarchive and revive buttons post as in the rail. They carry no grip,
  // rename, or children toggle, and no row menu or drag starts from them.
  var rpFold = null;
  function rpFoldMake() {
    var P = { f: null, k: "arch", q: "", rows: [] };
    var el = P.el = rpPop("");
    el.classList.add("rfpop");
    var hd = el.appendChild(mk("div", "rfphd"));
    var title = hd.appendChild(mk("b", "rfpt"));
    var x = hd.appendChild(rpBtn("rfx"));
    x.appendChild(gIcon("x"));
    x.title = wsT("js.rail.fold.close");
    x.setAttribute("aria-label", x.title);
    var tabs = el.appendChild(mk("div", "rftabs"));
    tabs.setAttribute("role", "tablist");
    var qin = el.appendChild(mk("input", "rfq"));
    qin.type = "search";
    qin.spellcheck = false;
    qin.setAttribute("autocomplete", "off");
    qin.placeholder = wsT("js.rail.fold.search");
    qin.setAttribute("aria-label", qin.placeholder);
    var list = el.appendChild(mk("div", "rflist"));
    var none = el.appendChild(mk("p", "rfnone", wsT("js.rail.fold.nomatch")));
    none.hidden = true;
    function half(k) { return P.f ? P.f.querySelector('.rfh[data-k="' + k + '"]') : null; }
    // head names the group: its workspace and, for a worktree, its branch.
    function head(btn) {
      var bar = btn.closest(".rws"), nm = bar && bar.querySelector(".nm"), br = btn.closest(".rwt"), b = br && br.querySelector(".wthd .br");
      var tag = b ? b.textContent.trim() : "";
      title.textContent = (nm ? nm.textContent : "") + (tag ? " · " + tag : "");
      el.setAttribute("aria-label", title.textContent);
    }
    // drawTabs sets the two tabs from the header's buttons (their icon,
    // label, and live count); a tab with no rows is disabled.
    function drawTabs() {
      ["arch", "del"].forEach(function (k) {
        var h = half(k), t = tabs.querySelector('[data-k="' + k + '"]');
        if (!t) {
          t = tabs.appendChild(rpBtn("rftab"));
          t.setAttribute("role", "tab");
          t.setAttribute("data-k", k);
        }
        t.setAttribute("aria-selected", String(k === P.k));
        t.disabled = !h;
        t.textContent = "";
        if (h) { t.appendChild(gIcon(k === "arch" ? "archive" : "trash")); t.appendChild(doc.createTextNode(h.getAttribute("data-label") + " " + h.getAttribute("data-count"))); }
      });
    }
    function filter() {
      var n = 0;
      P.rows.forEach(function (o) {
        var ok = WsRail.foldMatch(o.hay, P.q);
        o.el.hidden = !ok;
        if (ok) n++;
      });
      none.hidden = n > 0;
    }
    // fill redraws the list from the source of the open tab, keeping the
    // scroll position and the focused row's button.
    function fill() {
      var src = P.f && WsRail.foldSource(P.f, P.k), top = list.scrollTop, a = doc.activeElement, keep = null, frag = doc.createDocumentFragment();
      var ar = a && list.contains(a) && a.closest ? a.closest(".rs") : null;
      for (var i = 0; ar && i < RAIL_FOCUS.length; i++) if (a.matches(RAIL_FOCUS[i])) keep = { rid: ar.getAttribute("data-rid") || "", sel: RAIL_FOCUS[i] };
      P.rows = [];
      var rows = src ? q(".rs", src) : [];
      // Cold archive rows materialize only when their popup opens.
      if (P.k === "arch" && rows.length) railCloseRows(region("rail"), rows, true);
      rows.forEach(function (r) {
        var c = r.cloneNode(true), hb = r.querySelector(".hb[data-h]");
        if (P.k === "arch") {
          var name = railName(r);
          q(".drarch, .d-rarchive-trash", c).forEach(function (b) {
            b.title = wsT(b.classList.contains("drarch") ? "js.rail.unarchive.preview" : "js.rail.close.preview", name);
            b.setAttribute("aria-label", b.title);
          });
        }
        q("template, .drgrip, .drren, .kidtog", c).forEach(function (n) { n.parentNode.removeChild(n); });
        P.rows.push({ el: c, hay: (r.getAttribute("data-rid") || "") + " " + (hb ? hb.getAttribute("data-h") : "") + " " + r.textContent });
        frag.appendChild(c);
      });
      list.textContent = "";
      list.appendChild(frag);
      var els = P.rows.map(function (o) { return o.el; });
      WsRail.markCurrent(els, rid);
      WsRail.markRevive(els, revBusy);
      els.forEach(function (r) {
        q(".d-rarchive-trash", r).forEach(markArchiveTrash);
        q(".drarch", r).forEach(markArchiveButton);
      });
      filter();
      list.scrollTop = top;
      if (keep) {
        var row = WsRail.refind(list, { cls: "rs", attr: "data-rid", val: keep.rid }), n = row && row.querySelector(keep.sel);
        if (n) n.focus({ preventScroll: true });
      }
    }
    function setTab(k) {
      var b = half(k), old = half(P.k);
      if (!b || b.disabled || k === P.k) return;
      // A folder has one persistent opener for both tabs. Its .rfh spans
      // are drag targets and metadata only, never focus or placement anchors.
      if (!rp.btn.classList.contains("rmore")) {
        if (old) old.setAttribute("aria-expanded", "false");
        b.setAttribute("aria-expanded", "true");
        rp.ws = rpKey("fold", b);
        rp.btn = b;
      }
      P.k = k;
      drawTabs();
      fill();
      list.scrollTop = 0;
      railPopPlace();
    }
    x.addEventListener("click", function () { railPopClose(true); });
    tabs.addEventListener("click", function (e) {
      var t = e.target.closest && e.target.closest(".rftab");
      if (t && !t.disabled) setTab(t.getAttribute("data-k"));
    });
    tabs.addEventListener("keydown", function (e) {
      if ((e.key !== "ArrowLeft" && e.key !== "ArrowRight") || e.isComposing) return;
      e.preventDefault();
      setTab(P.k === "arch" ? "del" : "arch");
      var t = tabs.querySelector('[data-k="' + P.k + '"]');
      if (t) t.focus();
    });
    qin.addEventListener("input", function () {
      P.q = qin.value;
      filter();
      list.scrollTop = 0;
    });
    P.open = function (ws, name, btn, tab) {
      P.f = btn.closest(".rwt, .rws");
      P.k = (tab || btn.getAttribute("data-k")) === "del" ? "del" : "arch";
      P.q = qin.value = "";
      head(btn);
      drawTabs();
      fill();
      list.scrollTop = 0;
    };
    // sync is railPopSync's hook after a rail swap: b is the button the
    // popup belongs to in the new render. A list that emptied shows the
    // other one; both empty closes it (null).
    P.sync = function (b) {
      P.f = b.closest(".rwt, .rws");
      head(b);
      if (b.disabled) {
        var o = half(P.k === "arch" ? "del" : "arch");
        if (!o || o.disabled) return null;
        b = o;
        P.k = o.getAttribute("data-k") === "del" ? "del" : "arch";
        rp.ws = rpKey("fold", b);
      }
      rp.btn = b;
      if (!b.classList.contains("rmore")) {
        ["arch", "del"].forEach(function (k) { var h = half(k); if (h) h.setAttribute("aria-expanded", String(k === P.k)); });
      }
      drawTabs();
      fill();
      return b;
    };
    P.close = function () {};
    P.focus = function () { requestAnimationFrame(function () { if (rp.P === P) qin.focus({ preventScroll: true }); }); };
    return P;
  }
  // railPopOpen opens kind's popover ("ws", "wt", "lead": a new session,
  // "sess": the viewed session's menu, or a bottom-bar popover: "settings",
  // "usage", "holders") against the button btn; the open
  // popover's own button closes it instead.
  function railPopOpen(kind, btn, tab) {
    var bar = btn.closest(".rws"), ws = rpKey(kind, btn);
    if (rp.P && rp.kind === kind && rp.ws === ws) { railPopClose(true); return; }
    var anchor = btn.getBoundingClientRect();
    railPopClose(false);
    var P = kind === "settings" ? {
      el: gmenu,
      open: function () { root.setAttribute("data-settings-open", ""); q(".gmenu [data-layout]").forEach(function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-layout") === layoutMode)); }); setInput(inputMode); markTheme(); markLang(); },
      close: function () { root.removeAttribute("data-settings-open"); },
      focus: function () { gmenu.focus(); }
    } : kind === "ephemeral" ? epPop() : kind === "holders" ? hdPop() : kind === "fold" ? rpFold || (rpFold = rpFoldMake()) : kind === "usage" ? rpUsage || (rpUsage = usageGutter.makePopover(railPopPlace, function () { railPopClose(true); })) : kind === "wt" ? rpWt || (rpWt = rpWtMake()) : kind === "lead" ? rpLead || (rpLead = rpLeadMake()) : kind === "sess" ? rpSess || (rpSess = rpSessMake()) : rpWs || (rpWs = rpWsMake());
    if (kind === "lead") railPopScrim(true);
    // The fold popup lives in the rail (outside its swapped region), so the
    // rail's row styles and click handling reach its rows.
    if (!P.el.parentNode) (kind === "fold" ? railEl : doc.body).appendChild(P.el);
    rp = { P: P, kind: kind, ws: ws, btn: btn, placeClean: false };
    railPopRootState(true);
    btn.setAttribute("aria-expanded", "true");
    var nm = bar && bar.querySelector(".nm");
    P.open(ws, nm ? nm.textContent : ws, btn, tab);
    P.el.hidden = false;
    P.el.style.visibility = "hidden";
    wsReadPhase(function () {
      if (rp.P !== P) return;
      rp.anchor = anchor;
      railPopPlace();
      if (kind !== "fold") {
        P.el.style.visibility = "";
        rp.placeClean = true;
        P.focus();
      }
    });
  }
  // railRevive brings an ended row's session back by its entry's move (take
  // over a session a terminal ran, reopen a closed hosted one) and opens its
  // page. One post at a time: revBusy is the session posting, kept across
  // the rail's updates (railMarks marks its entry), and kept after a success
  // until the page goes. A blocked entry (aria-disabled) posts nothing; a
  // refusal shows the route's own text.
  var revBusy = "";
  function railRevive(btn) {
    var row = btn.closest(".rs"), id = row ? row.getAttribute("data-rid") || "" : "";
    var move = btn.getAttribute("data-revive") || "", route = WsRail.reviveRoute(move, id);
    if (!route || revBusy || btn.getAttribute("aria-disabled") === "true") return;
    // Popup copies have a flat name and no rename button.
    var name = row.querySelector(".rid")?.textContent || id;
    revBusy = id;
    railMarks();
    railPost(route, {}, function (status, v, s) {
      if (status === 200) {
        clearRailClosed(id);
        toast(wsT(move === "takeover" ? "js.rail.takeover.success" : "js.rail.reopen.success", name));
        saveDraft();
        if (id === rid) { if (shell) shReload(); else window.location.reload(); }
        else go("/s/" + encodeURIComponent(id));
        return;
      }
      revBusy = "";
      railMarks();
      toast(leadErr(status, s));
    });
  }
  // railStop stops a live hosted row from the rail hover button. Safe rows
  // run on single click; tree-active and unsafe rows require a 1.5s radial
  // hold enforced by WsHoldConfirm.delegate. Both requests ask for a tree stop.
  var stopBusy = "";
  function railStop(btn, held) {
    var row = btn && btn.closest ? btn.closest(".rs") : null;
    var id = row ? row.getAttribute("data-rid") || "" : "";
    if (!id || stopBusy || !root.hasAttribute("data-sysopen")) return;
    var body = held ? { tree: true } : { safe_only: true, tree: true };
    stopBusy = id;
    railMarks();
    railPost("/agents/" + encodeURIComponent(id) + "/stop", body, function (status, v, s) {
      stopBusy = "";
      if (status === 200) {
        var partial = !!(v && Array.isArray(v.failed) && v.failed.length > 0);
        if (v && v.tree_stopped === true && !partial) railStopNeedsHold.delete(id);
        if (!body.safe_only && (!v || v.tree_stopped !== true)) toast(wsT("js.rail.stop.tree.unsupported"));
        if (partial) toast(wsT("js.rail.stop.tree.partial", v.failed.length));
      } else if (!held && status === 409) {
        railStopNeedsHold.add(id);
        toast(wsT("js.hold.hint"));
      } else toast(leadErr(status, s));
      railMarks();
    });
  }
  var closeArchiveBusy = "", archBusy = "";
  function markArchiveButton(btn) {
    var active = archBusy && btn.closest(".rs").getAttribute("data-rid") === archBusy;
    // Keep the submitting button focusable through keyed popup replacements.
    btn.disabled = !!closeArchiveBusy || (!!archBusy && !active);
    btn.classList.toggle("busy", !!active);
    if (active) {
      btn.setAttribute("aria-disabled", "true");
      btn.setAttribute("aria-busy", "true");
    } else {
      btn.removeAttribute("aria-disabled");
      btn.removeAttribute("aria-busy");
    }
  }
  function syncArchiveControls() {
    if (railEl) {
      q(".drarch", railEl).forEach(markArchiveButton);
      q(".d-rarchive-trash", railEl).forEach(markArchiveTrash);
    }
    if (rp.kind === "row") rp.P.sess?.syncArchive();
    if (rp.kind === "sess") rp.P.syncArchive();
  }
  function markArchiveTrash(btn) {
    // The active opener must stay focusable on cancel, including after fill().
    var active = closeArchiveBusy && btn.closest(".rs").getAttribute("data-rid") === closeArchiveBusy;
    btn.disabled = !!archBusy || (!!closeArchiveBusy && !active);
    if (active) btn.setAttribute("aria-disabled", "true");
    else btn.removeAttribute("aria-disabled");
  }
  async function railArchiveClose(btn) {
    var row = btn.closest(".rs"), id = row && row.getAttribute("data-rid");
    if (!id || !row.classList.contains("archived") || btn.disabled || closeArchiveBusy || archBusy || !root.hasAttribute("data-sysopen")) return;
    closeArchiveBusy = id;
    try {
      syncArchiveControls();
      await requestRailClose(id, btn, function (target) {
        var dm = WsRail.rowMeta(railCloseRow(target));
        return root.hasAttribute("data-sysopen") && dm?.section === "arch" &&
          WsRail.lifecycleEligibility(dm, root.hasAttribute("data-can-control")).eligible;
      });
    } finally {
      closeArchiveBusy = "";
      syncArchiveControls();
    }
  }
  // A row menu needs its current keyed source. A session frame can also
  // have a layout parent in the shell, even for a hosted lead.
  function railArchiveTarget(id, st, inRow) {
    var owner = framed ? shParentDoc() : doc;
    var row = inRow ? railPopBtn()?.closest(".rs") : owner.querySelector('#r-rail .rs[data-rid="' + CSS.escape(id) + '"]');
    var section = st.hidden ? "arch" : "active";
    var dm = row ? WsRail.rowMeta(row) : { rid: id, section: section, hosted: !!st.lead, child: !!st.is_child };
    var name = row ? railName(row) : region("head")?.querySelector(".sname")?.getAttribute("data-label") || st.label || id;
    var child = !!st.is_child || dm.child;
    var eligibility = WsRail.lifecycleEligibility(dm, root.hasAttribute("data-can-control"));
    var reason = "";
    if (child) reason = "js.rail.archive.child";
    else if (!st.lead) reason = "js.rail.drag.hosted";
    else if (!eligibility.eligible) reason = WsRail.layoutRefusal(eligibility.refusal);
    else if ((inRow && !row) || dm.rid !== id || dm.section !== section) reason = "js.rail.layout.retry";
    return { dm: dm, name: name, child: child, reason: reason, busy: !!archBusy || !!closeArchiveBusy || stopBusy === id };
  }
  // Button restores have no placement intent. Only a drag supplies a layout op.
  function railToggleArchive(dm, name) {
    if (!dm || (dm.section !== "active" && dm.section !== "arch")) return;
    var target = { section: dm.section === "active" ? "arch" : "active" };
    var plan = WsRail.lifecycleDrop(dm, target, { canControl: root.hasAttribute("data-can-control") });
    if (plan.action !== "archive" && plan.action !== "unarchive") return;
    delete plan.restore;
    railExecLife(plan, name);
  }
  function railArchive(btn) {
    var row = btn.closest(".rs"), id = row && row.getAttribute("data-rid"), act = btn.getAttribute("data-act");
    if (!id || btn.disabled || btn.getAttribute("aria-disabled") === "true" || !root.hasAttribute("data-sysopen")) return;
    // Fold popup copies omit the grip and rename button. Read eligibility
    // and the unprojected label from the current source before posting.
    var source = railCloseRow(id), dm = WsRail.rowMeta(source);
    if (!dm || (act !== "hide" && act !== "unhide") || dm.section !== (act === "hide" ? "active" : "arch")) return;
    railToggleArchive(dm, railName(source));
  }
  // archErr is the message for a refused archive or unarchive. A 409 archive
  // is the runner's retryable "holder scan pending"; a 500 one is a holder
  // that refused to stop, after the runner rolled visibility back. Either
  // way the row stays where it was, and nothing retries.
  function archErr(act, status, text) {
    if (act === "hide" && status === 409) return wsT("js.rail.archive.busy");
    if (act === "hide" && status === 500) return wsT("js.rail.archive.failed");
    return leadErr(status, text);
  }
  // railForget takes the bar's stored workspace off the list.
  function railForget(btn) {
    var bar = btn.closest(".rws"), path = bar ? bar.getAttribute("data-ws") || "" : "", nm = bar && bar.querySelector(".nm");
    if (!path || btn.disabled) return;
    btn.disabled = true;
    railPost("/rail/workspaces/forget", { path: path }, function (status, v, s) {
      btn.disabled = false;
      toast(status >= 200 && status < 300 ? wsT("js.rail.forgot", nm ? nm.textContent : path) : railErr(status, s));
    });
  }
