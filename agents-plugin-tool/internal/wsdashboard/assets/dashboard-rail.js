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
  var railDropAfterSwap = null, railDropAfterSwapRaf = 0;
  // Private argument: only the reveal's first frame re-enters railMarks with it.
  var RAIL_DROP_REVEAL_FRAME = {};
  function cancelRailDropAfterSwap() {
    if (railDropAfterSwapRaf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(railDropAfterSwapRaf);
    railDropAfterSwapRaf = 0;
  }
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
    onAfterSwap: function (fn) {
      railDropAfterSwap = typeof fn === "function" ? fn : null;
      if (!railDropAfterSwap) cancelRailDropAfterSwap();
    },
    revealRow: function (el) {
      if (!el) return;
      railRevealExpand(region("rail"), el);
      cancelRailScroll(); // a queued restore would otherwise undo the reveal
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
        // The settings dialog survives a rail swap. Keep its return target
        // on the same project even if the user switches settings tabs.
        var opener = shSettingsEntry && shSettingsEntry.focus;
        if (opener && !opener.isConnected && opener.classList.contains("rmore") &&
            gear.classList.contains("rmore") && opener.dataset.settingsTarget === gear.dataset.settingsTarget) {
          shSettingsEntry.focus = gear;
        }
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
  function railMarks(arg) {
    if (arg && arg === RAIL_DROP_REVEAL_FRAME) {
      // Second reveal frame. Requested here, not nested in the first frame's
      // callback, so both acquisitions belong to railMarks.
      railDropAfterSwapRaf = requestAnimationFrame(function () {
        railDropAfterSwapRaf = 0;
        if (railDropAfterSwap) railDropAfterSwap(region("rail"));
      });
      return;
    }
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
      // A newer swap supersedes the previous one's pending reveal.
      cancelRailDropAfterSwap();
      railDropAfterSwapRaf = requestAnimationFrame(function () {
        railDropAfterSwapRaf = 0;
        if (railDropAfterSwap) railMarks(RAIL_DROP_REVEAL_FRAME);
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
    if (!row && a && railEl && railEl.contains(a) && a.matches(".rmore")) {
      return { ws: a.closest(".rws").getAttribute("data-ws") };
    }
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
    var n = f.ws ? WsRail.refind(r, { cls: "rws", attr: "data-ws", val: f.ws })?.querySelector(".rmore") :
      f.path ? q(".rlabel-folder", r).find(function (button) {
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
