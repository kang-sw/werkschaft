  // --- rail: the archived and deleted lists' popup -------------------------------
  // A group's header holds a button for its archived rows and one
  // for its deleted ones. The rows themselves stay in the rendered rail as a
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
      (src ? q(".rs", src) : []).forEach(function (r) {
        var c = r.cloneNode(true), hb = r.querySelector(".hb[data-h]");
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
        q(".d-rarchive-trash", r).forEach(function (b) { b.disabled = !!closeArchiveBusy || !!archBusy; });
        var b = r.querySelector(".drarch");
        if (b) b.classList.toggle("busy", !!archBusy && r.getAttribute("data-rid") === archBusy);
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
      if (old) old.setAttribute("aria-expanded", "false");
      b.setAttribute("aria-expanded", "true");
      P.k = k;
      rp.ws = rpKey("fold", b);
      rp.btn = b;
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
    P.open = function (ws, name, btn) {
      P.f = btn.closest(".rwt, .rws");
      P.k = btn.getAttribute("data-k") === "del" ? "del" : "arch";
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
      ["arch", "del"].forEach(function (k) { var h = half(k); if (h) h.setAttribute("aria-expanded", String(k === P.k)); });
      drawTabs();
      fill();
      return b;
    };
    P.close = function () {};
    P.focus = function () { requestAnimationFrame(function () { if (rp.P === P) qin.focus({ preventScroll: true }); }); };
    return P;
  }
  var rpConf = null;
  function rpConfMake() {
    var P = { spec: null };
    var el = P.el = rpPop("");
    el.classList.add("d-rconf");
    var hd = el.appendChild(mk("div", "sphd"));
    var title = hd.appendChild(mk("span"));
    var ctx = hd.appendChild(mk("span", "spctx"));
    var note = el.appendChild(mk("p", "d-rconf-note"));
    var risks = el.appendChild(mk("ul", "d-rconf-risks"));
    var row = el.appendChild(mk("div", "d-rconf-row"));
    var cancel = row.appendChild(rpBtn("d-rconf-btn", wsT("js.confirm.cancel")));
    var ok = row.appendChild(rpBtn("d-rconf-btn", ""));
    cancel.addEventListener("click", function () { railPopClose(true); });
    ok.addEventListener("click", function () {
      var sp = P.spec;
      if (!sp) return;
      railPopClose(false);
      sp.onConfirm();
    });
    P.open = function (sp) {
      P.spec = sp;
      var del = sp.targetSection === "del";
      el.setAttribute("aria-label", sp.title);
      title.textContent = sp.title;
      ctx.textContent = sp.label || sp.rid || "";
      note.textContent = sp.note || "";
      note.hidden = !sp.note;
      risks.textContent = "";
      (sp.risks || []).forEach(function (k) { risks.appendChild(mk("li", null, wsT(k))); });
      risks.hidden = !(sp.risks && sp.risks.length);
      ok.textContent = sp.acceptLabel;
      ok.className = "d-rconf-btn " + (del ? "d-rconf-danger" : "go");
      cancel.textContent = wsT("js.confirm.cancel");
    };
    P.close = function () { P.spec = null; };
    P.focus = function () { var del = P.spec && P.spec.targetSection === "del"; requestAnimationFrame(function () { (del ? cancel : ok).focus(); }); };
    return P;
  }
  function railConfirmOpen(spec, anchorEl) {
    railPopClose(false);
    var P = rpConf || (rpConf = rpConfMake());
    if (!P.el.parentNode) doc.body.appendChild(P.el);
    rp = { P: P, kind: "confirm", ws: spec.rid, btn: anchorEl, placeClean: false };
    railPopRootState(true);
    P.open(spec);
    P.el.hidden = false;
    railPopPlace();
    rp.placeClean = true;
    P.focus();
  }
  // railPopOpen opens kind's popover ("ws", "wt", "lead": a new session,
  // "sess": the viewed session's menu, or a bottom-bar popover: "settings",
  // "usage", "holders") against the button btn; the open
  // popover's own button closes it instead.
  function railPopOpen(kind, btn) {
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
    P.open(ws, nm ? nm.textContent : ws, btn);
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
    var route = WsRail.reviveRoute(btn.getAttribute("data-revive") || "", id);
    if (!route || revBusy || btn.getAttribute("aria-disabled") === "true") return;
    revBusy = id;
    railMarks();
    railPost(route, {}, function (status, v, s) {
      if (status === 200) {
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
  // railStop stops a live hosted row's process from the rail hover button.
  // Safe-stop rows run on single click; unsafe rows require a 1.5s radial hold
  // enforced by WsHoldConfirm.delegate.
  var stopBusy = "";
  function railStop(btn, held) {
    var row = btn && btn.closest ? btn.closest(".rs") : null;
    var id = row ? row.getAttribute("data-rid") || "" : "";
    if (!id || stopBusy || !root.hasAttribute("data-sysopen")) return;
    stopBusy = id;
    railMarks();
    railPost("/agents/" + encodeURIComponent(id) + "/stop", held ? {} : { safe_only: true }, function (status, v, s) {
      stopBusy = "";
      if (status === 200) stopNeedsHold.delete(id);
      else if (!held && status === 409) {
        stopNeedsHold.add(id);
        toast(wsT("js.hold.hint"));
      } else toast(leadErr(status, s));
      railMarks();
    });
  }
  // Archived rows share the normal close route and its streamed rail update.
  var closeArchiveBusy = "";
  function railArchiveClose(btn) {
    var row = btn.closest(".rs"), id = row && row.getAttribute("data-rid");
    if (!id || !row.classList.contains("archived") || btn.disabled || closeArchiveBusy || archBusy || !root.hasAttribute("data-sysopen")) return;
    closeArchiveBusy = id;
    railMarks();
    railPost("/agents/" + encodeURIComponent(id) + "/close", {}, function (status, v, s) {
      closeArchiveBusy = "";
      railMarks();
      if (status !== 200) toast(leadErr(status, s));
    });
  }
  // Live-row archiving lives in the session menus behind a hold.
  var archBusy = "";
  function railArchive(btn) { // also the archived popup's rows (rpFoldMake)
    var row = btn.closest(".rs"), id = row ? row.getAttribute("data-rid") || "" : "", act = btn.getAttribute("data-act") || "";
    if (!id || archBusy || closeArchiveBusy || (act !== "hide" && act !== "unhide")) return;
    archBusy = id;
    railMarks();
    railPost("/agents/" + encodeURIComponent(id) + "/" + act, {}, function (status, v, s) {
      archBusy = "";
      railMarks();
      if (status !== 200) toast(archErr(act, status, s));
    });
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
