  function railHome() {
    if (!shell) { saveDraft(); if (memoPad) memoPad.remember(); }
    railOpen(false);
    go("/");
  }
  // --- session rail ------------------------------------------------------------
  // The rail (r-rail) is one render shared by every session page, in the
  // order and tree of the daemon's rail layout (a drag or promotion posts
  // a layout op, and the rail swap shows it): the page marks
  // its own row, collapses the workspaces and parent rows the user
  // collapsed (rail.js keeps those in storage), and opens the add popovers
  // (the blocks after the drag's).
  // From 1600px the rail is a column, except below 2200px while the pinned
  // column shows (data-pincol on the root, the board cards block): the
  // pinned column takes its place. Otherwise the top-left arrow slides it
  // in over the page, and Esc, the scrim, or picking a session closes it.
  // The arrow stays a link to the sessions index for a modified click.
  var railEl = $("rail"), railBtn = $("railbtn"), rscrim = $("rscrim"), WsRail = window.WsRail;
  // Keep focus-within atomic while tabbing into initially hidden actions.
  // Pointer focus suppresses only focus reveals, not hover or held controls.
  doc.addEventListener("pointerdown", function () {
    doc.documentElement.setAttribute("data-rail-ptr", "");
  }, true);
  doc.addEventListener("keydown", function (e) {
    var text = e.target && e.target.closest && e.target.closest("input, textarea, select, [contenteditable]:not([contenteditable=false])");
    if (e.key === "Tab" || (!e.metaKey && !e.ctrlKey && !e.altKey && !text &&
        /^(ArrowUp|ArrowDown|ArrowLeft|ArrowRight|Home|End|PageUp|PageDown)$/.test(e.key))) {
      doc.documentElement.removeAttribute("data-rail-ptr");
    }
  }, true);
  // Clear pointer focus before a rail refresh can restore it as keyboard focus.
  // This also covers standalone navigation; keyboard activation keeps focus.
  if (railEl) railEl.addEventListener("click", function (e) {
    if (e.detail <= 0 || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    var a = e.target && e.target.closest && e.target.closest("a[href]");
    if (a && railEl.contains(a)) a.blur();
  }, true);
  var railDropAfterSwap = null;
  if (framed) window.WsRailDropHost = {
    framed: true,
    postFrameDrag: function (active, native) { if (typeof shPost === "function") shPost("rail-drop-drag", { active: !!active, native: !!native }); }
  };
  else if (railEl) window.WsRailDropHost = {
    framed: false,
    openDrawer: function () { railOpen(true); },
    isWide: railWide,
    isIdeCollapsed: function () { return !!(shell && railWide() && ideRailCollapsed); },
    expandIdeRail: function () { if (shell && railWide() && ideRailCollapsed) ideRailToggleCollapse(); },
    showToast: function (lines, ok) { railToast(lines, ok); },
    onAfterSwap: function (fn) { railDropAfterSwap = typeof fn === "function" ? fn : null; },
    revealRow: function (el) {
      if (!el) return;
      railRevealExpand(region("rail"), el);
      el.scrollIntoView({ block: "nearest", behavior: typeof reducedMotion === "function" && reducedMotion() ? "instant" : "smooth" });
    }
  };
  var railHoverUpdates = region("rail") && WsRail ? WsRail.hoverUpdates(region("rail")) : null;
  var railRendered = null; // last applied canonical server input, not client-marked DOM
  var railAttention = WsRail ? WsRail.attention({ paused: docHidden() || shHidden }) : null;
  var memoPad = railEl && $("memo-pad") && window.WsMemo ? window.WsMemo.mount(doc, railEl, $("memo-pad"), function (open) { railOpen(open === true); }) : null;
  var stopNeedsHold = new Set();
  // railStopNeedsHold is the rail's own 409 hold override: a rail 1-click
  // race flips only .drstop, never the context menu's single-process stop.
  var railStopNeedsHold = new Set();
  var railStore = { load: load, save: save }, railSets = WsRail ? WsRail.state(railStore) : null;
  var colSet = railSets && railSets.collapsed, kidSet = railSets && railSets.kids, wtColSet = railSets && railSets.wtcol;
  // rdrag is the press or drag in the rail (the drag block below);
  // railSaving counts the layout ops in flight, and railMinGen is the
  // layout generation the last one applied answered (a rail render below
  // it is stale); railGate holds the rail swaps back while a press lasts,
  // a row's rename is open, or an op posts.
  var rdrag = null, railRootKey = null, railSaving = 0, railMinGen = 0;
  function boardScrolling() {
    if (window.WsBoardAnchor && window.WsBoardAnchor.scrolling && window.WsBoardAnchor.scrolling()) return true;
    try {
      var cw = shell && shOn && shOn.el && shOn.el.contentWindow;
      if (cw && cw.WsBoardAnchor && cw.WsBoardAnchor.scrolling && cw.WsBoardAnchor.scrolling()) return true;
    } catch (_) {}
    return false;
  }
  var railGate = WsRail ? WsRail.swapGate(function () { return !!rdrag || !!railRootKey || (typeof remoteRailDrag !== "undefined" && !!remoteRailDrag) || railEditing() || railSaving > 0 || !!(window.WsRailVirtual && window.WsRailVirtual.busy && window.WsRailVirtual.busy()) || !!(window.WsHoldConfirm && window.WsHoldConfirm.isHolding()) || boardScrolling(); }) : null;
  var RAIL_WIDE = window.matchMedia ? window.matchMedia("(min-width: 1600px)") : null;
  var RAIL_SCROLL_KEY = "ws.dashboard.railscroll";
  // rp is the open rail popover (the next blocks): its controller P, kind,
  // what it concerns (ws: a workspace, the folder a new session starts in,
  // the viewed session, or a row menu's session), and the button it hangs
  // from (a row menu's: the row's link; at, where in the row it opened).
  var rp = { P: null, kind: "", ws: "", btn: null }, rpWs = null, rpWt = null, rpLead = null, rpSess = null, rpRow = null, rpUsage = null, rpIds = 0;
  // The plan usage handle is shell-owned like the rail: in shell-framed mode
  // it lives in #shell-bottom; unframed standalone renders keep it in .top.
  var topEl = doc.querySelector(".dwrap > .top");
  var botBarEl = $("shell-bottom");
  var usageHost = (botBarEl && botBarEl.querySelector(".usage-toggle")) ? botBarEl : topEl;
  var usageGutter = railEl && usageHost && window.WsUsage ? window.WsUsage.mount(doc, usageHost, {
    accountSwitcher: root.hasAttribute("data-sysopen"),
    openSettings: function (href, opener) {
      railPopClose(false);
      if (shell && typeof shOpenSettings === "function") shOpenSettings(new URL(href, location.origin), opener);
      else location.href = href;
    }
  }) : null;
  function railWide() { return !!(RAIL_WIDE && RAIL_WIDE.matches); }
  function railShown() { return root.classList.contains("rail-open"); }
  // Ctrl+` toggles rail + memos in overlay mode, memos alone beside a column;
  // a framed page hands it to the shell, which holds the rail. Home docks the
  // rail open (data-home-rail), so the key leaves ws.dashboard.railCollapsed be.
  function railKey() {
    if (shSettingsEntry || root.hasAttribute("data-home-rail")) return;
    if (window.WsOverview && window.WsOverview.holding()) { window.WsOverview.after(railKey); return; }
    if (framed) {
      if (typeof tkApi !== "undefined" && tkApi && tkApi.closeStore) tkApi.closeStore();
      if (window.WsExtChat) window.WsExtChat.close();
      shPost("key", { key: "rail" });
      return;
    }
    if (!railEl || !WsRail) return;
    if (typeof shell !== "undefined" && shell && railWide() && typeof ideRailToggleCollapse === "function") {
      ideRailToggleCollapse();
      return;
    }
    railOpen(!railShown());
  }
  function railOpen(open) {
    if (!railEl) return;
    if (open) {
      if (typeof tkApi !== "undefined" && tkApi && tkApi.closeStore) tkApi.closeStore();
      if (window.WsExtChat) window.WsExtChat.close();
      if (typeof shell !== "undefined" && shell && typeof shOn !== "undefined" && shOn) shSend(shOn, "rail-open");
    }
    root.classList.toggle("rail-open", !!open);
    if (!open && typeof rp !== "undefined" && rp && rp.P && rp.kind === "fold") railPopClose(false);
    if (memoPad) memoPad.open(!!open, railWide());
    if (railBtn) railBtn.setAttribute("aria-expanded", String(!!open || (railWide() && !(typeof shell !== "undefined" && shell && typeof ideRailCollapsed !== "undefined" && ideRailCollapsed))));
  }
  function railSettingsMark() {
    var settings = shSettingsEntry && new URL(shSettingsEntry.href, location.origin).searchParams;
    [region("rail"), railEl, botBarEl].forEach(function (scope) {
      if (!scope) return;
      q("[data-scope-entry]", scope).forEach(function (gear) {
        var active = settings && gear.dataset.scopeEntry === (settings.get("scope") || "global") &&
          (gear.dataset.settingsTarget || "") === (settings.get("target") || "");
        gear.setAttribute("aria-current", active ? "page" : "false");
      });
    });
  }
  var railScrollRaf = 0, railScrollTarget = null, railScrollBound = null;
  function cancelRailScroll() {
    if (railScrollRaf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(railScrollRaf);
    railScrollRaf = 0;
    railScrollTarget = null;
  }
  function bindRailScrollCancel(l) {
    if (!l || railScrollBound === l || !l.addEventListener) return;
    railScrollBound = l;
    l.addEventListener("wheel", cancelRailScroll, { passive: true });
    l.addEventListener("touchstart", cancelRailScroll, { passive: true });
    l.addEventListener("pointerdown", cancelRailScroll, { passive: true });
  }
  // --rail-list-scrollbar on #rail: the width a classic scrollbar takes from
  // #rlist (0 for overlay or hidden ones), so the default card gutters stay
  // symmetric in every Companion mode. One rAF-coalesced read per trigger
  // (rail swap or #rlist resize), written only when it changed.
  var railBarRaf = 0, railBarList = null, railBarRO = null;
  function railBarSync() {
    railBarRaf = 0;
    var r = region("rail"), l = $("rlist");
    if (!r || !r.style || !l) return;
    var w = Math.max(0, (l.offsetWidth || 0) - (l.clientWidth || 0)) + "px";
    if (r.style.getPropertyValue("--rail-list-scrollbar") !== w) r.style.setProperty("--rail-list-scrollbar", w);
  }
  function railBarQueue() {
    if (railBarRaf || typeof requestAnimationFrame !== "function") return;
    var l = $("rlist");
    if (l && l !== railBarList && typeof ResizeObserver === "function") {
      if (railBarRO) railBarRO.disconnect();
      railBarList = l;
      railBarRO = new ResizeObserver(railBarQueue);
      railBarRO.observe(l);
    }
    railBarRaf = requestAnimationFrame(railBarSync);
  }
  function railScrollTop() { var l = $("rlist"); return l ? l.scrollTop : null; }
  function restoreRailTop(l, top) {
    if (!l || top == null || l.scrollTop === top) return;
    l.scrollTop = top;
    globalThis.WsCompanion?.railScrollRestored?.(l);
  }
  function railScrollTo(top) {
    var l = $("rlist");
    if (!l || top == null) return;
    bindRailScrollCancel(l);
    if (typeof requestAnimationFrame !== "function") return restoreRailTop(l, top);
    // Defer layout until the next frame after rail DOM writes.
    railScrollTarget = top;
    if (railScrollRaf) return;
    railScrollRaf = requestAnimationFrame(function () {
      railScrollRaf = 0;
      var target = railScrollTarget;
      railScrollTarget = null;
      restoreRailTop($("rlist"), target);
    });
  }
  // Only streamed swaps change data-h. Client-side moves, folds and
  // permission redraws also call railMarks, but cannot establish a reopen.
  var railCloseHash = region("rail")?.getAttribute("data-h");
  function railCloseRows(r, rows, cold) {
    var hash = r.getAttribute("data-h");
    if (!hash || (!cold && hash === railCloseHash) || streamBaselines.rail?.hash !== hash) return;
    if (!cold) railCloseHash = hash;
    reconcileRailClosed(rows, cold && hash);
    var frame = shell && shOn && shOn.el.contentDocument;
    if (frame) frame.dispatchEvent(new CustomEvent("ws:rail-close-rows", { detail: { rows: rows, coldHash: cold && hash } }));
  }
  // railMarks applies the page's marks to the rail as rendered: after
  // load and after every rail swap.
  function railMarks() {
    var r = region("rail");
    if (!r || !WsRail) return;
    WsRail.marks(r, railSets, rid);
    if (typeof applyRailRemoteMarks === "function") applyRailRemoteMarks();
    var rows = q(".rs", r);
    railCloseRows(r, rows);
    railAttention.mark(rows, rid, wsT("js.rail.attention"));
    window.WsLabelFolders?.project(r, rid);
    WsRail.wtRollup(r);
    var selectedPath = location.pathname.indexOf("/w/") === 0 ? decodeURIComponent(location.pathname.slice(3)) : "";
    q(".wthd", r).forEach(function (hd) {
      var path = hd.closest(".rwt").getAttribute("data-g").replace(/\\/g, "/").replace(/^\//, "");
      hd.classList.toggle("worktree-selected", !!selectedPath && path === selectedPath);
    });
    railSettingsMark();
    if (typeof shWorkflowModeSync === "function") shWorkflowModeSync("rail");
    if (memoPad) memoPad.sync(rid);
    WsRail.markRevive(q(".rs", r), revBusy);
    q(".d-rarchive-trash", r).forEach(markArchiveTrash);
    q(".drarch", r).forEach(markArchiveButton);
    var railStopIds = new Set();
    q(".drstop", r).forEach(function (b) {
      var row = b.closest(".rs");
      var id = row && row.getAttribute("data-rid");
      if (id) railStopIds.add(id);
      b.classList.toggle("busy", !!stopBusy && id === stopBusy);
      if (!railStopNeedsHold.has(id)) return;
      if (b.getAttribute("data-safe") === "1") {
        b.setAttribute("data-safe", "0");
        b.classList.replace("d-stop-safe", "d-stop-unsafe");
        // Server-localized tree hint; older markup falls back to the generic client hint.
        var hint = b.getAttribute("data-hold-hint") || wsT("js.hold.hint");
        b.title = hint;
        b.setAttribute("aria-label", hint);
        b.replaceChildren(gIcon("stop"));
        b._railStopHold = id;
      } else if (b._railStopHold !== id) {
        // Fresh server markup already carries hold-to-stop; drop the stale override.
        railStopNeedsHold.delete(id);
      }
    });
    // Drop overrides for rows that left the rail or lost their stop button.
    railStopNeedsHold.forEach(function (id) {
      if (!railStopIds.has(id)) railStopNeedsHold.delete(id);
    });
    if (usageGutter && usageGutter.sync() && rp.P && rp.kind === "usage") rp.placeClean = false;
    admissionSync(true);
    railPopSync(true);
    railRevealApply(r, !!(railRevealState && !railRevealState.scrolled));
    railBarQueue();
    if (window.WsRailVirtual && typeof window.WsRailVirtual.reapply === "function") window.WsRailVirtual.reapply();
    if (railDropAfterSwap) {
      // The swap schedules scroll restoration after marks. Reveal on the
      // following frame so even an instant reduced-motion reveal wins.
      requestAnimationFrame(function () {
        requestAnimationFrame(function () {
          if (railDropAfterSwap) railDropAfterSwap(region("rail"));
        });
      });
    }
  }
  // conv-reveal highlight state: survives rail swaps for ~12s (or until click),
  // expands collapsed workspace/parent ancestors, scrolls the row into view,
  // pulses a compositor-friendly highlight, and shows a clickable Jump badge.
  var railRevealState = null, railRevealTimer = 0, RAIL_REVEAL_MS = 12000;
  function railRevealHref(id, entryId) {
    return "/s/" + encodeURIComponent(id) + (entryId ? "#entry=" + encodeURIComponent(entryId) : "");
  }
  function railRevealClear() {
    if (railRevealTimer) { clearTimeout(railRevealTimer); railRevealTimer = 0; }
    railRevealState = null;
    var r = region("rail");
    if (!r) return;
    q(".conv-reveal-pulse", r).forEach(function (n) { n.classList.remove("conv-reveal-pulse"); });
    q(".conv-reveal-jump", r).forEach(function (n) { n.remove(); });
  }
  // Expands collapsed workspace/parent/worktree ancestors.
  function railRevealExpand(r, row) {
    var changed = false;
    var ws = row.closest && row.closest(".rws");
    if (ws && ws.classList.contains("col") && colSet) {
      colSet.toggle(ws.getAttribute("data-ws") || "");
      ws.classList.remove("col");
      changed = true;
    }
    var box = row.parentNode;
    while (box && box.classList && box.classList.contains("rkids")) {
      var par = box.previousElementSibling;
      if (par && par.classList && par.classList.contains("kcol") && kidSet) {
        kidSet.toggle(par.getAttribute("data-rid") || "");
        par.classList.remove("kcol");
        changed = true;
      }
      box = par && par.parentNode;
    }
    var wt = row.closest && row.closest(".rwt");
    if (wt && wt.classList.contains("wtcol") && wtColSet) {
      wtColSet.put(wt.getAttribute("data-g") || "", false);
      wt.classList.remove("wtcol");
      changed = true;
    }
    if (changed && WsRail) WsRail.marks(r, railSets, rid);
    window.WsLabelFolders?.reveal(row);
  }
  function railRevealApply(r, shouldScroll) {
    if (!railRevealState || !r || !WsRail) return;
    q(".conv-reveal-pulse", r).forEach(function (n) {
      if (n.getAttribute("data-rid") !== railRevealState.rid) n.classList.remove("conv-reveal-pulse");
    });
    q(".conv-reveal-jump", r).forEach(function (n) {
      if (n.getAttribute("data-conv-reveal-rid") !== railRevealState.rid) n.remove();
    });
    var row = WsRail.refind(r, { cls: "rs", attr: "data-rid", val: railRevealState.rid });
    if (!row) return;
    railRevealExpand(r, row);
    row.classList.add("conv-reveal-pulse");
    var s1 = row.querySelector(".s1") || row;
    var badge = row.querySelector(".conv-reveal-jump");
    if (!badge) {
      badge = mk("a", "conv-reveal-jump", wsT("js.conv.reveal.jump"));
      var tail = s1.querySelector && s1.querySelector(".drtail");
      if (tail && tail.parentNode === s1) s1.insertBefore(badge, tail);
      else s1.appendChild(badge);
    }
    badge.href = railRevealState.href;
    badge.textContent = wsT("js.conv.reveal.jump");
    badge.title = railRevealState.reason || wsT("js.conv.reveal.jump");
    badge.setAttribute("data-conv-reveal-rid", railRevealState.rid);
    badge.setAttribute("data-conv-reveal-entry", railRevealState.entryId || "");
    if (shouldScroll) {
      railRevealState.scrolled = true;
      if ((railWide() || railShown()) && typeof row.scrollIntoView === "function") {
        row.scrollIntoView({ block: "nearest", behavior: typeof reducedMotion === "function" && reducedMotion() ? "instant" : "smooth" });
      }
    }
  }
  function railReveal(ev) {
    var id = ev && typeof ev.replyId === "string" ? ev.replyId.trim() : "";
    if (!id) return;
    var entryId = typeof ev.entryId === "string" ? ev.entryId.trim() : "";
    var reason = typeof ev.reason === "string" ? ev.reason.trim() : "";
    var href = railRevealHref(id, entryId);
    railRevealClear();
    railRevealState = { rid: id, entryId: entryId, reason: reason, href: href, scrolled: false };
    railRevealTimer = setTimeout(railRevealClear, RAIL_REVEAL_MS);
    railRevealApply(region("rail"), true);
    if (ev.focus === true) {
      var activeTab = !doc.hidden && (typeof doc.hasFocus !== "function" || doc.hasFocus());
      if (activeTab) {
        if (!shell) { saveDraft(); if (memoPad) memoPad.remember(); }
        railOpen(false);
        go(href);
      }
    }
  }
  // railFocus is what holds the focus in the rail before a swap replaces
  // every row: a row's link or one of its buttons, by the row's reply-id;
  // railRefocus puts it back on the new row after the swap, unless the
  // focus went elsewhere meanwhile. A keyboard move (Alt and an arrow)
  // lands its swap on the row it moved, so the next key still finds it.
  var RAIL_FOCUS = [".r-config-gear", ".rl", ".conv-reveal-jump", ".kidtog", ".rc-rail-more", ".drren", ".drcopy", ".drstop", ".drarch", ".d-rarchive-trash", ".rrev"];
  var railRefocusPending = null;
  function railFocus() {
    // Carry focus through consecutive swaps that land before the read phase.
    if (railRefocusPending && (!doc.activeElement || doc.activeElement === doc.body)) return railRefocusPending.focus;
    var a = doc.activeElement, row = a && railEl && WsRail && railEl.contains(a) && a.closest ? a.closest(".rs") : null;
    if (!row && a && railEl && railEl.contains(a) && a.matches(".rlabel-folder")) {
      return { path: a.dataset.folderPath, group: WsRail.groupKey(a) };
    }
    if (!row) return null;
    for (var i = 0; i < RAIL_FOCUS.length; i++) if (a.matches(RAIL_FOCUS[i])) return { rid: row.getAttribute("data-rid") || "", sel: RAIL_FOCUS[i] };
    return null;
  }
  function railRefocusClear() {
    if (railRefocusPending && railRefocusPending.row) railRefocusPending.row.classList.remove("d-rfocus");
    railRefocusPending = null;
  }
  function railRefocus(f) {
    railRefocusClear();
    var a = doc.activeElement, r = region("rail");
    if (!f || !r || (a && a !== doc.body)) return;
    var row = f.rid && WsRail.refind(r, { cls: "rs", attr: "data-rid", val: f.rid });
    var n = f.path ? q(".rlabel-folder", r).find(function (button) {
      return button.dataset.folderPath === f.path && WsRail.groupKey(button) === f.group;
    }) : row && row.querySelector(f.sel);
    if (!n) return;
    var rfocus = n.closest && n.closest(".d-rhover") ? row : null;
    if (rfocus) rfocus.classList.add("d-rfocus");
    var pending = railRefocusPending = { focus: f, row: rfocus };
    function current() {
      return railRefocusPending === pending && n.isConnected !== false && r === region("rail") && (!doc.activeElement || doc.activeElement === doc.body);
    }
    function apply(shown) {
      if (railRefocusPending !== pending) return;
      try { if (shown && current()) n.focus({ preventScroll: true }); }
      finally { railRefocusClear(); }
    }
    function measure() {
      if (railRefocusPending !== pending) return;
      var shown = current() && n.getClientRects().length > 0;
      wsWritePhase(function () { apply(shown); });
    }
    // Expose hover controls with the row writes, measure in the shared read
    // pass, then focus with preventScroll in its final write pass.
    wsReadPhase(measure);
  }
  if (typeof onSessionReset === "function") onSessionReset(railRefocusClear);
  // railSay says text in the rail's live line (rlive, made once outside
  // the rail region): what a keyboard or menu move did.
  var rliveEl = null;
  function railSay(text) { if (rliveEl) rliveEl.textContent = text; }
  function railName(row) {
    var api = row?.ownerDocument?.defaultView?.WsRail || (typeof WsRail !== "undefined" && WsRail);
    if (api?.fullName) return api.fullName(row);
    var nm = row && row.querySelector(".rid");
    return nm ? nm.textContent : "";
  }
  // kidFold collapses (fold) or expands the parent row's children, a view
  // preference kept per browser.
  function kidFold(row, fold) {
    var id = row.getAttribute("data-rid") || "";
    if (id && kidSet.has(id) !== fold) kidSet.toggle(id);
    railMarks();
  }
  // railRelease lands the rail swap held while a press, a rename, or a
  // layout op lasted, once none does.
  function railRelease() {
    var h = railGate && railGate.release();
    if (h) swap("rail", h.hash, h.html);
  }
  window.wsRailRelease = railRelease;
  if (doc && doc.addEventListener) doc.addEventListener("ws-board-scroll-idle", railRelease);
  if (shell) window.wsBoardScrollIdle = railRelease;
  function railEditing() { return !!(railEl && railEl.querySelector(".drinp, [data-vgroup-form]")); }
  // layoutPost posts body, one rail layout op, to POST /rail/layout;
  // done(status, answer) gets the HTTP status (0: the daemon was not
  // reached) and the parsed answer, {} when it is not JSON. The route
  // answers JSON ({applied, reason, gen}) for a refusal as for a success.
  // A post that has not answered in LAYOUT_WAIT ms is given up (as
  // unreachable): while one is in flight every rail swap waits, so a hung
  // request must not hold the rail.
  var LAYOUT_WAIT = 15000;
  function layoutPost(body, done) {
    if (!window.fetch) { done(0, {}); return; }
    var ac = window.AbortController ? new AbortController() : null;
    var timer = setTimeout(function () { finish(0, {}); if (ac) ac.abort(); }, LAYOUT_WAIT);
    function finish(status, v) {
      if (!timer) return;
      clearTimeout(timer);
      timer = 0;
      done(status, v);
    }
    fetch("/rail/layout", {
      method: "POST", credentials: "same-origin", cache: "no-store", signal: ac ? ac.signal : undefined,
      headers: { "Content-Type": "application/json" }, body: JSON.stringify(body)
    }).then(function (r) {
      return r.text().then(function (s) {
        var v = {};
        try { v = s ? JSON.parse(s) : {}; } catch (e) { v = {}; }
        finish(r.status, v && typeof v === "object" ? v : {});
      });
    }).catch(function () { finish(0, {}); });
  }
  // layoutSave posts a layout op the page already shows: the rail swaps
  // wait meanwhile, an applied op's generation marks every older render
  // stale and runs done, and a refused one runs undo (which puts the page
  // back). A two-step action owns its failure toast via failed(reason).
  function layoutSave(body, undo, done, failed) {
    railSaving++;
    layoutPost(body, function (status, v) {
      railSaving--;
      if (v.applied === true) {
        if (+v.gen > railMinGen) railMinGen = +v.gen;
        if (done) done();
      } else {
        if (undo) undo();
        var reason = status ? wsT(WsRail.layoutRefusal(v.reason)) : wsT("js.post.unreachable");
        if (failed) failed(reason);
        else toast(reason);
      }
      railRelease();
    });
  }
  // Admission drafts are browser-local, unlike the shared persisted result.
  // Never refresh a draft's evidence implicitly, including on a 409 or reload.
  var admissionStore = WsRail && WsRail.admissionDrafts(railStore);
  var admissionDraft = admissionStore ? admissionStore.load() : [];
  var admissionMessage = "", admissionDetail = "", admissionBusy = false;
  var ADMISSION_PROMPT = "ws.dashboard.worktree-admission.prompt";
  var admissionPrompt = null;
  try { admissionPrompt = JSON.parse(load(ADMISSION_PROMPT) || "null"); } catch (_) {}
  function admissionKey(s) { return JSON.stringify([s.repository, s.path]); }
  function admissionEvidence(row, action) {
    return { repository: row.getAttribute("data-repository") || "", path: row.getAttribute("data-path") || "",
      revision: row.getAttribute("data-revision") || "", action: action };
  }
  function admissionFind(s) { return admissionDraft.find(function (d) { return admissionKey(d) === admissionKey(s); }); }
  function admissionSave() { if (admissionStore) admissionStore.save(admissionDraft); admissionSync(); }
  function admissionClear(s) {
    admissionDraft = admissionDraft.filter(function (d) { return admissionKey(d) !== admissionKey(s); });
    admissionSave();
  }
  function admissionSync(phased) {
    var r = region("rail");
    if (!r) return;
    var seen = {}, correction = r.querySelector(".admission-corrections");
    if (!correction) return;
    correction.textContent = "";
    q(".rwt[data-admission]", r).forEach(function (row) {
      var s = admissionEvidence(row, ""), d = admissionFind(s), pending = row.getAttribute("data-admission") === "pending";
      seen[admissionKey(s)] = true;
      var stale = !!d && (d.stale || d.revision !== s.revision || (d.action === "undo" ? pending : !pending));
      row.classList.toggle("admission-stale", stale);
      row.classList.toggle("m-ap", !!d && d.action === "approve");
      row.classList.toggle("m-rj", !!d && d.action === "reject");
      q("[data-admission-action]", row).forEach(function (b) {
        b.setAttribute("aria-pressed", String(!!d && d.action === b.getAttribute("data-admission-action")));
        b.disabled = admissionBusy;
      });
      var tag = row.querySelector(".d-tag"), fix = row.querySelector(".admission-row-correction");
      if (tag) tag.textContent = d ? (d.action === "approve" ? wsT("js.admission.will.approve") : wsT("js.admission.will.reject")) : "";
      if (fix) fix.hidden = !stale;
      // Rejected rows have no pending correction markup. Their draft remains
      // visible in the correction list rather than becoming an invisible undo.
      if (stale && !fix) correctionRow(d, wsT("js.admission.fix.changed", d.path), row);
    });
    function correctionRow(d, reason, row) {
      var line = mk("div", "admission-missing", reason + " ");
      var clear = mk("button", "", wsT("js.admission.fix.clear")); clear.type = "button";
      clear.addEventListener("click", function () { admissionClear(d); }); line.appendChild(clear);
      if (row) {
        var review = mk("button", "", wsT("js.admission.fix.reselect")); review.type = "button";
        review.addEventListener("click", function () {
          var fresh = admissionEvidence(row, row.getAttribute("data-admission") === "rejected" ? "undo" : d.action);
          admissionClear(d); admissionDraft.push(fresh); admissionSave();
        }); line.appendChild(review);
      }
      correction.appendChild(line);
    }
    admissionDraft.forEach(function (d) { if (!seen[admissionKey(d)]) correctionRow(d, wsT("js.admission.fix.missing", d.path), null); });
    var wsCounts = typeof wsAdmissionDraft === "undefined" ? { approve: 0, reject: 0 } : wsAdmissionSync(phased);
    var cap = r.querySelector(".rcap"), ap = admissionDraft.filter(function (d) { return d.action === "approve"; }).length + wsCounts.approve;
    var reject = admissionDraft.filter(function (d) { return d.action === "reject"; }).length + wsCounts.reject;
    cap.hidden = !(admissionDraft.length + wsCounts.approve + wsCounts.reject); railEl.classList.toggle("capon", !cap.hidden);
    var ok = cap.querySelector(".ok"), no = cap.querySelector(".no");
    ok.hidden = !ap; ok.textContent = wsT("js.admission.cap.approve", ap); no.hidden = !reject; no.textContent = wsT("js.admission.cap.reject", reject);
    cap.querySelector("[data-admission-apply]").disabled = admissionBusy || !!wsAdmissionBusy;
    // A copied prompt needs no notice (Apply toasts it, and the rejected
    // list's header copies it again); only a failed copy stays, until its
    // close, which outlives a reload, or a later successful copy.
    var feedback = r.querySelector(".admission-feedback"), copy = r.querySelector(".admission-copy");
    var status = r.querySelector(".admission-status"), failed = !!(admissionPrompt && admissionPrompt.text && admissionPrompt.failed && !admissionPrompt.dismissed);
    copy.hidden = !failed;
    if (failed) copy.querySelector("textarea").value = admissionPrompt.text;
    status.textContent = admissionMessage || (failed ? wsT("js.admission.copyfailed") : "");
    status.title = admissionMessage ? admissionDetail : "";
    status.hidden = !status.textContent;
    r.querySelector("[data-admission-dismiss]").hidden = status.hidden;
    feedback.hidden = status.hidden && !correction.children.length;
  }
  // admissionCopy copies text quietly (copyText's failure toast would show
  // the whole prompt) and keeps it as the retained prompt: a failure shows
  // the retry notice again, even one closed before.
  function admissionCopy(text, done) {
    if (!text) return;
    var prompt = admissionPrompt = { text: text, failed: true };
    save(ADMISSION_PROMPT, JSON.stringify(prompt));
    return copyText(text, true).then(function (ok) {
      if (admissionPrompt === prompt) {
        prompt.failed = !ok;
        save(ADMISSION_PROMPT, JSON.stringify(prompt));
        admissionSync();
      }
      if (done) done(ok);
      else if (ok) toast(wsT("js.toast.copydone"));
    });
  }
  function admissionDismiss() {
    var r = region("rail"), f = r && r.querySelector(".admission-feedback");
    var refocus = f && f.contains(doc.activeElement);
    admissionMessage = ""; admissionDetail = "";
    if (admissionPrompt) { admissionPrompt.dismissed = true; save(ADMISSION_PROMPT, JSON.stringify(admissionPrompt)); }
    admissionSync();
    var next = refocus && r.querySelector(".rrej > summary");
    if (next) next.focus();
  }
  // admissionToast says what an applied batch did, the mockup's two lines:
  // the rejection and its copy first, the rest small beneath it. It hangs
  // on the rail itself, outside the swapped region, so a rail render while
  // it shows keeps it; it sits above the notice, the capsule, or the foot.
  var rtoastEl = null, rtoastTimer = 0;
  function admissionToast(n, copied) {
    var lines = [];
    if (n.reject) lines.push(wsT(copied ? "js.admission.toast.rejected" : "js.admission.toast.rejectfail", n.reject));
    if (n.approve) lines.push(wsT("js.admission.toast.approved", n.approve));
    if (n.undo) lines.push(wsT("js.admission.toast.undone", n.undo));
    railToast(lines, !n.reject);
  }
  function railToast(lines, ok) {
    if (!lines.length || !railEl) return;
    var r = region("rail"), anchor = null;
    ["admission-feedback", "rcap", "rfoot", "rail-companion-slot"].some(function (c) {
      var el = (r && r.querySelector("." + c)) || (railEl && railEl.querySelector("." + c));
      if (el && !el.hidden && el.offsetHeight) anchor = el;
      return !!anchor;
    });
    var bottom = anchor ? Math.round(railEl.getBoundingClientRect().bottom - anchor.getBoundingClientRect().top + 8) + "px" : "8px";
    if (!rtoastEl) {
      rtoastEl = mk("div", "rtoast");
      rtoastEl.setAttribute("role", "status");
      rtoastEl.setAttribute("aria-live", "polite");
    }
    if (rtoastEl.parentNode !== railEl) railEl.appendChild(rtoastEl);
    rtoastEl.textContent = lines[0];
    lines.slice(1).forEach(function (x) { rtoastEl.appendChild(mk("small", "", x)); });
    rtoastEl.className = "rtoast" + (ok ? " ok" : "");
    rtoastEl.style.bottom = bottom;
    void rtoastEl.offsetWidth;
    rtoastEl.classList.add("on");
    clearTimeout(rtoastTimer);
    rtoastTimer = setTimeout(function () { rtoastEl.classList.remove("on"); }, 5000);
  }
  function admissionSubmit(selections, report) {
    if (admissionBusy || !selections.length) return;
    admissionBusy = true; railSaving++; admissionMessage = wsT("js.admission.applying"); admissionDetail = ""; admissionSync();
    var ctl = window.AbortController ? new AbortController() : null;
    var timer = setTimeout(function () { if (ctl) ctl.abort(); }, LAYOUT_WAIT);
    fetch("/rail/worktrees/admission", { method: "POST", credentials: "same-origin", cache: "no-store",
      signal: ctl ? ctl.signal : undefined, headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ selections: selections.map(function (s) {
        return { repository: s.repository, path: s.path, revision: s.revision, action: s.action };
      }) }) }).then(function (res) { return res.json().then(function (v) { return { status: res.status, value: v }; }); })
      .then(function (answer) {
        var v = answer.value;
        if (v.applied === true && answer.status === 200) {
          railMinGen = Math.max(railMinGen, +v.gen || 0);
          admissionDraft = admissionDraft.filter(function (d) { return !selections.some(function (s) {
            return admissionKey(s) === admissionKey(d) && s.revision === d.revision && s.action === d.action;
          }); });
          admissionStore.save(admissionDraft);
          admissionMessage = "";
          // Server HTML, not optimistic DOM moves, is the committed authority.
          if (v.html) swap("rail", "admission:" + v.gen + ":" + Date.now(), v.html);
          var n = { approve: 0, reject: 0, undo: 0 };
          selections.forEach(function (s) { n[s.action] = (n[s.action] || 0) + 1; });
          // The rejection is already persisted; the copy comes after it (1101).
          if (v.prompt) admissionCopy(v.prompt, function (ok) { if (report) report(true); else admissionToast(n, ok); });
          else if (report) report(true);
          else admissionToast(n, true);
        } else {
          (v.stale || selections).forEach(function (s) {
            var d = admissionFind(s);
            if (d) d.stale = true;
            else admissionDraft.push({ repository: s.repository, path: s.path, revision: s.revision, action: s.action, stale: true });
          });
          admissionStore.save(admissionDraft);
          // The route's message is English diagnostics: the title keeps it.
          admissionMessage = wsT(answer.status === 409 ? "js.admission.stale" : answer.status === 400 ? "js.admission.invalid" : "js.admission.notwritten");
          admissionDetail = v.message || "";
          if (report) report(false);
        }
      }).catch(function () { admissionMessage = wsT("js.admission.unconfirmed"); admissionDetail = ""; if (report) report(false); })
      .then(function () { clearTimeout(timer); admissionBusy = false; railSaving--; admissionSync(); railRelease(); });
  }
  // railGearOpen opens the settings page of a rail gear: in the dialog when
  // the shell holds the rail, as a page otherwise.
  function railGearOpen(gear) {
    var href = shGearHref(gear);
    if (shell) shOpenSettings(new URL(href, location.href), gear);
    else go(href);
  }
  function admissionClick(t) {
    if (wsAdmissionClick(t)) return true;
    var b = t.closest && t.closest("[data-admission-action], [data-admission-clear], [data-admission-apply], [data-admission-copy], [data-admission-copy-all], [data-admission-dismiss], [data-admission-clear-row], [data-admission-reselect], .admission-undo");
    if (!b) return false;
    if (b.hasAttribute("data-admission-dismiss")) { admissionDismiss(); return true; }
    if (admissionBusy) return true;
    if (b.hasAttribute("data-admission-clear")) { admissionDraft = []; admissionMessage = ""; wsAdmissionClear(); admissionSave(); }
    else if (b.hasAttribute("data-admission-copy")) admissionCopy(admissionPrompt && admissionPrompt.text);
    else if (b.hasAttribute("data-admission-copy-all")) admissionCopy(b.getAttribute("data-copy"));
    else if (b.hasAttribute("data-admission-apply")) { if (wsAdmissionSelections().length) wsAdmissionApply(admissionDraft.slice()); else admissionSubmit(admissionDraft.slice()); }
    else {
      var row = b.closest(".rwt"), s = admissionEvidence(row, b.getAttribute("data-admission-action") || "undo"), old = admissionFind(s);
      if (b.hasAttribute("data-admission-clear-row")) admissionClear(s);
      else if (b.hasAttribute("data-admission-reselect")) {
        s.action = old ? old.action : "approve"; admissionClear(s); admissionDraft.push(s); admissionSave();
      } else if (b.classList.contains("admission-undo")) admissionSubmit([s]);
      else {
        // Switching actions retains the original evidence, even if stale.
        if (old && old.action !== s.action) { old.action = s.action; admissionSave(); }
        else { admissionClear(s); if (!old) { admissionDraft.push(s); admissionSave(); } }
      }
    }
    return true;
  }
  // layoutImport runs once on load: a browser that kept the rail's order
  // and stars locally before the daemon kept them imports them into an
  // empty layout, and drops them once the daemon answered (rail.js
  // legacyImport, legacyDone).
  function layoutImport() {
    var list = $("rlist"), body = list && WsRail.legacyImport(railStore, list.hasAttribute("data-layout-empty"));
    if (body) layoutPost(body, function (status, v) { WsRail.legacyDone(railStore, v); });
  }
  function railLabelDrop(item, request) {
    var busy = rdBusy(item);
    if (busy) { toast(busy); return; }
    var folders = window.WsLabelFolders;
    if (!folders) { toast(wsT("js.rail.layout.retry")); return; }
    var source = request.source, op = request.op;
    if (!item.isConnected || item.getAttribute("data-rid") !== source.rid ||
        (item.querySelector(".drren")?.dataset.label || "") !== source.label ||
        (item.closest(".rkids")?.dataset.parent || "") !== (source.parentRid || "")) {
      toast(wsT(WsRail.layoutRefusal("missing-source")));
      return;
    }
    if (!op && source.label === request.label) { toast(wsT("js.rail.drag.unchanged", railName(item))); return; }
    var refID = op && (op.after || op.before);
    var ref = refID && WsRail.refind(railEl, { cls: "rs", attr: "data-rid", val: refID });
    function available() {
      return ref && ref.isConnected && ref.parentNode === WsRail.homeRows(item) &&
        ref.getAttribute("data-rid") === refID && WsRail.rowSection(ref) === "active";
    }
    if (op && !available()) { toast(wsT(WsRail.layoutRefusal("missing-reference"))); return; }
    railSaving++;
    folders.commitLabelDrop(request, {
      timeout: LAYOUT_WAIT, post: railPost,
      layout: function (move, done) {
        // A label write can settle after the preview's reference has gone.
        if (!item.isConnected || !available()) {
          done(409, { reason: item.isConnected ? "missing-reference" : "missing-source" });
          return;
        }
        layoutPost(move, done);
      },
      message: wsT, refusal: WsRail.layoutRefusal, toast: toast,
      generation: function (gen) { railMinGen = Math.max(railMinGen, gen); },
      retain: railGate.retain,
      apply: function (label, op) {
        if (!item.isConnected || (op && !available())) {
          // Keep any matching server render retained by commitLabelDrop.
          toast(wsT(WsRail.layoutRefusal(item.isConnected ? "missing-reference" : "missing-source")));
          return false;
        }
        if (op) {
          WsRail.moveRow(item, ref, op.after ? "after" : "before");
          item.removeAttribute("data-g");
        }
        railSetLabel(item, label);
      },
      reconcile: function (html) {
        railGate.forget();
        // A hover-only patch would skip railMarks and leave local moves
        // in place. Install the authoritative snapshot on release.
        railRendered = null;
        railHoverUpdates = null;
        swap("rail", "reconcile:" + Date.now(), html);
      }
    }).catch(function () {
      railGate.forget();
      toast(wsT("js.rail.layout.invalid"));
    }).finally(function () { railSaving--; railRelease(); });
  }
  // Both editors and folder drops land the server's label before projection.
  function railSetLabel(row, label) {
    var id = row.getAttribute("data-rid"), pen = row.querySelector(".drren");
    var nm = row.querySelector(".rid"), cp = row.querySelector(".drcopy");
    if (!id || !pen || !nm) return;
    pen.setAttribute("data-label", label);
    nm.textContent = label || id;
    nm.classList.toggle("lbl", !!label);
    if (label) nm.setAttribute("title", label + " · " + id); else nm.removeAttribute("title");
    if (cp) labelCopy(cp, label);
    WsRail.restoreSources?.(row, "shp-source");
    var title = row.querySelector("template.shp-source")?.content?.querySelector(".rhc-title");
    if (title) title.textContent = label || id;
    // The shell mirrors the frame's header, but activeLead reads the frame.
    if (id === rid) {
      var sn = region("head")?.querySelector(".sname");
      if (sn && sn.getAttribute("data-label") !== label) labelShow(sn, label);
      var frame = typeof shOn !== "undefined" && shOn?.el?.contentDocument;
      if (frame && frame.documentElement.getAttribute("data-rid") === id) {
        var inner = frame.querySelector("#r-head .sname");
        if (inner && inner.getAttribute("data-label") !== label) labelShow(inner, label);
      }
    }
    railMarks();
  }
  if (shell && WsRail) WsRail.setLabel = railSetLabel;

  // railRename runs the head's rename (labelStart) on a rail row: the name,
  // its hosted mark and branch tag give way to the input before the row's
  // tail, which posts to that session's label route; a save shows the label
  // in the row and, for
  // the viewed session, in the head. The rail swap waits while it is open.
  function railRename(row) {
    if (!row || railEditing()) return;
    var id = row.getAttribute("data-rid") || "", s1 = row.querySelector(".s1"), nm = row.querySelector(".rid");
    var pen = row.querySelector(".drren"), list = $("rlist");
    var at = row.querySelector(".drtail");
    if (!id) return;
    // A virtual row is the visible representation while its physical row is
    // hidden, so edit the label inline there and keep the canonical ID route.
    if (window.WsRailVirtual && typeof window.WsRailVirtual.viewOn === "function" && window.WsRailVirtual.viewOn()) {
      var rv = region("rail"), vrows = rv ? q(".vrow[data-vrid]", rv) : [], vrow = null;
      for (var vi = 0; vi < vrows.length; vi++) {
        if (vrows[vi].getAttribute("data-vrid") === id && !vrows[vi].hidden) { vrow = vrows[vi]; break; }
      }
      var vnm = vrow && vrow.querySelector(".vrow-label"), vbox = vrow && vrow.querySelector(".vrow-line1");
      if (vrow && pen && vnm && vbox) {
        labelStart({
          box: vbox, at: vrow.querySelector(".holdbtn[data-vreturn]") || null, cls: "drinp", hide: [vnm], route: "/s/" + encodeURIComponent(id) + "/label",
          label: pen.getAttribute("data-label") || "", max: +(list && list.getAttribute("data-max")) || 64,
          ph: id, aria: pen.getAttribute("aria-label") || "",
          child: function () { return row.closest(".rkids"); },
          saved: function (label) { railSetLabel(row, label); },
          ended: railRelease
        });
        return;
      }
    }
    if (!s1 || !nm || !pen || !at) return;
    labelStart({
      box: s1, at: at, cls: "drinp", hide: [nm, row.querySelector(".sbn"), row.querySelector(".ebn"), row.querySelector(".ubn"), row.querySelector(".cbn"), row.querySelector(".rbt"), row.querySelector(".ract")], route: "/s/" + encodeURIComponent(id) + "/label",
      label: pen.getAttribute("data-label") || "", max: +(list && list.getAttribute("data-max")) || 64,
      ph: id, aria: pen.getAttribute("aria-label") || "",
      child: function () { return row.closest(".rkids"); },
      saved: function (label) { railSetLabel(row, label); },
      ended: railRelease
    });
  }
  // railMove shows the session row's move z (WsRail.keyMove's, or the row
  // menu's) at once, the focus kept on the row's link, and posts its op;
  // once the op applied the live line says what it did ("EXEC → under
  // 메인"), and a refused one goes back with the reason in a toast. A
  // collapsed parent the row goes under opens. A detach the page has no
  // row to show against (no z.zone) shows with the daemon's render.
