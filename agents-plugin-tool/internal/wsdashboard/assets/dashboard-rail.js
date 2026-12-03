  function railHome() {
    if (!shell) { saveDraft(); if (memoPad) memoPad.remember(); }
    railOpen(false);
    go("/");
  }
  // --- session rail ------------------------------------------------------------
  // The rail (r-rail) is one render shared by every session page, in the
  // order, tree, and with the stars of the daemon's rail layout (a drag or
  // a star posts a layout op, and the rail swap shows it): the page marks
  // its own row, collapses the workspaces and parent rows the user
  // collapsed (rail.js keeps those in storage), and opens the add popovers
  // (the blocks after the drag's).
  // From 1600px the rail is a column, except below 2200px while the pinned
  // column shows (data-pincol on the root, the board cards block): the
  // pinned column takes its place. Otherwise the top-left arrow slides it
  // in over the page, and Esc, the scrim, or picking a session closes it.
  // The arrow stays a link to the sessions index for a modified click.
  var railEl = $("rail"), railBtn = $("railbtn"), rscrim = $("rscrim"), WsRail = window.WsRail;
  var railHoverUpdates = region("rail") && WsRail ? WsRail.hoverUpdates(region("rail")) : null;
  var railRendered = null; // last applied canonical server input, not client-marked DOM
  var railAttention = WsRail ? WsRail.attention({ paused: docHidden() || shHidden }) : null;
  var memoPad = railEl && $("memo-pad") && window.WsMemo ? window.WsMemo.mount(doc, railEl, $("memo-pad"), function (open) { railOpen(open === true); }) : null;
  var stopNeedsHold = new Set();
  var railStore = { load: load, save: save }, railSets = WsRail ? WsRail.state(railStore) : null;
  var colSet = railSets && railSets.collapsed, kidSet = railSets && railSets.kids;
  // rdrag is the press or drag in the rail (the drag block below);
  // railSaving counts the layout ops in flight, and railMinGen is the
  // layout generation the last one applied answered (a rail render below
  // it is stale); railGate holds the rail swaps back while a press lasts,
  // a row's rename is open, or an op posts.
  var rdrag = null, railSaving = 0, railMinGen = 0;
  function boardScrolling() {
    if (window.WsBoardAnchor && window.WsBoardAnchor.scrolling && window.WsBoardAnchor.scrolling()) return true;
    try {
      var cw = shell && shOn && shOn.el && shOn.el.contentWindow;
      if (cw && cw.WsBoardAnchor && cw.WsBoardAnchor.scrolling && cw.WsBoardAnchor.scrolling()) return true;
    } catch (_) {}
    return false;
  }
  var railGate = WsRail ? WsRail.swapGate(function () { return !!rdrag || (typeof remoteRailDrag !== "undefined" && !!remoteRailDrag) || railEditing() || railSaving > 0 || !!(window.WsHoldConfirm && window.WsHoldConfirm.isHolding()) || boardScrolling(); }) : null;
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
  // railMarks applies the page's marks to the rail as rendered: after
  // load and after every rail swap.
  function railMarks() {
    var r = region("rail");
    if (!r || !WsRail) return;
    WsRail.marks(r, railSets, rid);
    if (typeof applyRailRemoteMarks === "function") applyRailRemoteMarks();
    railAttention.mark(q(".rs", r), rid, wsT("js.rail.attention"));
    var selectedPath = location.pathname.indexOf("/w/") === 0 ? decodeURIComponent(location.pathname.slice(3)) : "";
    q(".wthd", r).forEach(function (hd) {
      var path = hd.closest(".rwt").getAttribute("data-g").replace(/\\/g, "/").replace(/^\//, "");
      hd.classList.toggle("worktree-selected", !!selectedPath && path === selectedPath);
    });
    railSettingsMark();
    if (memoPad) memoPad.sync(rid);
    WsRail.markRevive(q(".rs", r), revBusy);
    q(".drarch", r).forEach(function (b) {
      var row = b.closest(".rs");
      b.classList.toggle("busy", !!archBusy && !!row && row.getAttribute("data-rid") === archBusy);
    });
    q(".drstop", r).forEach(function (b) {
      var row = b.closest(".rs");
      var id = row && row.getAttribute("data-rid");
      b.classList.toggle("busy", !!stopBusy && id === stopBusy);
      if (stopNeedsHold.has(id) && b.getAttribute("data-safe") === "1") {
        b.setAttribute("data-safe", "0");
        b.classList.replace("d-stop-safe", "d-stop-unsafe");
        var hint = wsT("js.lead.stop") + " · " + wsT("js.hold.hint");
        b.title = hint;
        b.setAttribute("aria-label", hint);
        b.replaceChildren(gIcon("stop"));
      }
    });
    if (usageGutter && usageGutter.sync() && rp.P && rp.kind === "usage") rp.placeClean = false;
    admissionSync();
    railPopSync();
    railRevealApply(r, !!(railRevealState && !railRevealState.scrolled));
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
    if (changed && WsRail) WsRail.marks(r, railSets, rid);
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
  var RAIL_FOCUS = [".r-config-gear", ".rl", ".conv-reveal-jump", ".kidtog", ".drren", ".drcopy", ".drstop", ".drarch", ".rrev"];
  function railFocus() {
    var a = doc.activeElement, row = a && railEl && WsRail && railEl.contains(a) && a.closest ? a.closest(".rs") : null;
    if (!row) return null;
    for (var i = 0; i < RAIL_FOCUS.length; i++) if (a.matches(RAIL_FOCUS[i])) return { rid: row.getAttribute("data-rid") || "", sel: RAIL_FOCUS[i] };
    return null;
  }
  function railRefocus(f) {
    var a = doc.activeElement, r = region("rail");
    if (!f || !r || (a && a !== doc.body)) return;
    var row = WsRail.refind(r, { cls: "rs", attr: "data-rid", val: f.rid }), n = row && row.querySelector(f.sel);
    if (n && n.getClientRects().length) n.focus({ preventScroll: true });
  }
  // railSay says text in the rail's live line (rlive, made once outside
  // the rail region): what a keyboard or menu move did.
  var rliveEl = null;
  function railSay(text) { if (rliveEl) rliveEl.textContent = text; }
  // railName is a session row's name as shown: its label, else its
  // reply-id.
  function railName(row) {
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
  if (doc && doc.addEventListener) doc.addEventListener("ws-board-scroll-idle", railRelease);
  if (shell) window.wsBoardScrollIdle = railRelease;
  function railEditing() { return !!(railEl && railEl.querySelector(".drinp")); }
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
  // back) and toasts the reason.
  function layoutSave(body, undo, done) {
    railSaving++;
    layoutPost(body, function (status, v) {
      railSaving--;
      if (v.applied === true) {
        if (+v.gen > railMinGen) railMinGen = +v.gen;
        if (done) done();
      } else {
        if (undo) undo();
        toast(status ? wsT(WsRail.layoutRefusal(v.reason)) : wsT("js.post.unreachable"));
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
  function admissionSync() {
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
    var wsCounts = typeof wsAdmissionDraft === "undefined" ? { approve: 0, reject: 0 } : wsAdmissionSync();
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
    if (!lines.length || !railEl) return;
    if (!rtoastEl) {
      rtoastEl = mk("div", "rtoast");
      rtoastEl.setAttribute("role", "status");
      rtoastEl.setAttribute("aria-live", "polite");
    }
    if (rtoastEl.parentNode !== railEl) railEl.appendChild(rtoastEl);
    rtoastEl.textContent = lines[0];
    lines.slice(1).forEach(function (x) { rtoastEl.appendChild(mk("small", "", x)); });
    rtoastEl.className = "rtoast" + (n.reject ? "" : " ok");
    var r = region("rail"), anchor = null;
    ["admission-feedback", "rcap", "rfoot", "rail-companion-slot"].some(function (c) {
      var el = (r && r.querySelector("." + c)) || (railEl && railEl.querySelector("." + c));
      if (el && !el.hidden && el.offsetHeight) anchor = el;
      return !!anchor;
    });
    rtoastEl.style.bottom = anchor ? Math.round(railEl.getBoundingClientRect().bottom - anchor.getBoundingClientRect().top + 8) + "px" : "8px";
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
  // railRename runs the head's rename (labelStart) on a rail row: the name,
  // its hosted mark and branch tag give way to the input before the row's
  // tail, which posts to that session's label route; a save shows the label
  // in the row and, for
  // the viewed session, in the head. The rail swap waits while it is open.
  function railRename(row) {
    if (!row || railEditing()) return;
    var id = row.getAttribute("data-rid") || "", s1 = row.querySelector(".s1"), nm = row.querySelector(".rid");
    var pen = row.querySelector(".drren"), cp = row.querySelector(".drcopy"), list = $("rlist");
    var at = row.querySelector(".drtail");
    if (!id || !s1 || !nm || !pen || !at) return;
    labelStart({
      box: s1, at: at, cls: "drinp", hide: [nm, row.querySelector(".hosted"), row.querySelector(".rbt")], route: "/s/" + encodeURIComponent(id) + "/label",
      label: pen.getAttribute("data-label") || "", max: +(list && list.getAttribute("data-max")) || 64,
      ph: id, aria: pen.getAttribute("aria-label") || "",
      saved: function (label) {
        pen.setAttribute("data-label", label);
        nm.textContent = label || id;
        nm.classList.toggle("lbl", !!label);
        if (label) nm.setAttribute("title", id); else nm.removeAttribute("title");
        if (cp) labelCopy(cp, label);
        var h = region("head"), sn = id === rid && h ? h.querySelector(".sname") : null;
        if (sn) labelShow(sn, label);
      },
      ended: railRelease
    });
  }
  function railParallelToggle(btn) {
    if (!btn || !window.fetch || btn.disabled) return;
    var wtPath = btn.getAttribute("data-path") || "";
    if (!wtPath) return;
    var was = btn.getAttribute("aria-pressed") === "true";
    var next = !was;
    function apply(on) {
      btn.classList.toggle("on", on);
      btn.setAttribute("aria-pressed", on ? "true" : "false");
      var label = btn.getAttribute(on ? "data-title-on" : "data-title-off") || "";
      if (label) {
        btn.title = label;
        btn.setAttribute("aria-label", label);
      }
    }
    apply(next);
    btn.disabled = true;
    railSaving++;
    fetch("/api/worktree/parallel-mode", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path: wtPath, enabled: next })
    }).then(function (r) {
      return r.text().then(function (s) {
        var v = {};
        try { v = s ? JSON.parse(s) : {}; } catch (_) { v = {}; }
        return { ok: r.ok && v.ok === true, enabled: !!v.enabled, status: r.status };
      });
    }).then(function (res) {
      btn.disabled = false;
      railSaving--;
      if (res.ok) {
        apply(res.enabled);
        railSay(wsT(res.enabled ? "js.rail.wt.parallel.enabled" : "js.rail.wt.parallel.disabled"));
      } else {
        apply(was);
        toast(res.status ? wsT("js.rail.wt.parallel.failed") : wsT("js.post.unreachable"));
      }
      railRelease();
    }).catch(function () {
      btn.disabled = false;
      railSaving--;
      apply(was);
      toast(wsT("js.post.unreachable"));
      railRelease();
    });
  }
  // Favorite changes show the badge immediately; the existing layout op
  // moves the row on the next rail render. A refusal restores the badge.
  function railStar(row, on) {
    if (!row || !row.hasAttribute("data-star")) return;
    function show(value) {
      row.setAttribute("data-star", value ? "1" : "0");
      var badge = row.querySelector(".hstar"), wrap = row.querySelector(".hiw");
      if (value && !badge && wrap) {
        badge = wrap.appendChild(mk("span", "hstar"));
        badge.setAttribute("role", "img");
        badge.setAttribute("aria-label", wsT("js.rail.starred"));
        badge.title = wsT("js.rail.starred");
        badge.appendChild(gIcon("pin"));
      } else if (!value && badge) badge.remove();
    }
    var was = WsRail.starred(row);
    show(on);
    layoutSave({ op: on ? "star" : "unstar", rid: row.getAttribute("data-rid") || "" }, function () { show(was); });
  }
  // railMove shows the session row's move z (WsRail.keyMove's, or the row
  // menu's) at once, the focus kept on the row's link, and posts its op;
  // once the op applied the live line says what it did ("EXEC → under
  // 메인"), and a refused one goes back with the reason in a toast. A
  // collapsed parent the row goes under opens. A detach the page has no
  // row to show against (no z.zone) shows with the daemon's render.
  function railMove(row, z) {
    var o = z.op, name = railName(row), undo = null, link = row.querySelector(".rl");
    var ref = z.ref ? WsRail.refind(railEl, { cls: "rs", attr: "data-rid", val: z.ref }) : null;
    var text = o.op === "attach" ? wsT("js.rail.moved.under", name, railName(WsRail.refind(railEl, { cls: "rs", attr: "data-rid", val: o.parent })))
      : o.op === "detach" ? wsT("js.rail.moved.top", name)
      : o.before ? wsT("js.rail.moved.before", name, railName(ref)) : wsT("js.rail.moved.after", name, railName(ref));
    if (ref && z.zone) {
      if (z.zone === "child" && ref.classList.contains("kcol")) kidFold(ref, false);
      undo = WsRail.moveRow(row, ref, z.zone, function () {
        var b = doc.createElement("div");
        b.className = "rkids";
        return b;
      });
      railMarks();
    }
    if (link) link.focus();
    layoutSave(o, function () {
      if (!undo) return;
      undo();
      railMarks();
      if (link && link.isConnected && (!doc.activeElement || doc.activeElement === doc.body)) link.focus();
    }, function () { railSay(text); });
  }
  if (railEl && WsRail) {
    // The live line the keyboard path and the row menu say their moves in.
    rliveEl = doc.body.appendChild(mk("div", "rlive"));
    rliveEl.setAttribute("role", "status");
    rliveEl.setAttribute("aria-live", "polite");
    if (railBtn) railBtn.addEventListener("click", function (e) {
      if (e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      if (typeof shell !== "undefined" && shell && railWide() && typeof ideRailToggleCollapse === "function") {
        ideRailToggleCollapse();
        return;
      }
      railOpen(!railShown());
    });
    if (rscrim) rscrim.addEventListener("click", function () { railOpen(false); });
    // Esc inside the admission notice closes the notice, not the rail.
    railEl.addEventListener("keydown", function (e) {
      if (e.key !== "Escape" || !e.target.closest || !e.target.closest(".admission-feedback")) return;
      e.preventDefault(); e.stopPropagation(); admissionDismiss();
    });
    doc.addEventListener("keydown", function (e) { if (e.key === "Escape" && railShown()) railOpen(false); });
    // Ctrl+` (the physical key, so any layout) also opens memos beside
    // the permanent rail column.
    // A topic body frame holding the focus hands the key over ({wbDoc:
    // "rail"}, the frame listener above).
    doc.addEventListener("keydown", function (e) {
      if (e.code !== "Backquote" || !e.ctrlKey || e.altKey || e.metaKey || e.shiftKey || e.isComposing) return;
      e.preventDefault();
      railKey();
    });
    if (RAIL_WIDE && RAIL_WIDE.addEventListener) RAIL_WIDE.addEventListener("change", function () { railOpen(false); });
    if (topEl) {
      topEl.addEventListener("click", function (e) {
        var usage = e.target.closest && e.target.closest(".usage-toggle");
        if (usage && usageGutter) { e.preventDefault(); railPopOpen("usage", usage); }
      });
      WsRail.topWatch(topEl);
    }
    if (botBarEl) {
      botBarEl.addEventListener("click", function (e) {
        var t = e.target;
        var usage = t.closest && t.closest(".usage-toggle");
        if (usage && usageGutter) { e.preventDefault(); railPopOpen("usage", usage); return; }
        var settings = t.closest && t.closest(".settings-toggle");
        if (settings && gmenu) { e.preventDefault(); railPopOpen("settings", settings); return; }
        var ephemeral = t.closest && t.closest(".ep-trigger");
        if (ephemeral) { e.preventDefault(); railPopOpen("ephemeral", ephemeral); return; }
        var holders = t.closest && t.closest(".hd-trigger");
        if (holders) { e.preventDefault(); railPopOpen("holders", holders); return; }
        var gear = t.closest && t.closest("[data-scope-entry]");
        if (gear && root.hasAttribute("data-can-control")) {
          e.preventDefault();
          e.stopPropagation();
          railGearOpen(gear);
          return;
        }
        var home = t.closest && t.closest(".rail-home");
        if (home) {
          e.preventDefault();
          railHome();
          return;
        }
        var memo = t.closest && t.closest(".memo-count");
        if (memo) {
          e.preventDefault();
          if (memoPad && memoPad.toggle) memoPad.toggle();
          return;
        }
      });
      if (WsRail.botWatch) WsRail.botWatch(botBarEl);
    }
    if (window.WsHoldConfirm) {
      window.WsHoldConfirm.delegate(railEl, ".drstop", {
        mode: "radial",
        shouldHold: function (el) { return el.getAttribute("data-safe") !== "1"; },
        canStart: function (el) { return !el.disabled && !el.classList.contains("busy") && root.hasAttribute("data-sysopen"); },
        onConfirm: function (el, held) { railStop(el, held); railRelease(); },
        onCancel: function () { railRelease(); }
      });
    }
    railEl.addEventListener("click", function (e) {
      var t = e.target;
      var gear = t.closest && t.closest("[data-scope-entry]");
      if (gear && root.hasAttribute("data-can-control")) {
        e.preventDefault();
        e.stopPropagation();
        railGearOpen(gear);
        return;
      }
      if (admissionClick(t)) { e.preventDefault(); return; }
      var kt = t.closest && t.closest(".kidtog");
      if (kt) {
        e.preventDefault();
        var kr = kt.closest(".rs");
        if (kr) kidFold(kr, !kr.classList.contains("kcol"));
        return;
      }
      var settings = t.closest && t.closest(".settings-toggle");
      if (settings && gmenu) { e.preventDefault(); railPopOpen("settings", settings); return; }
      var add = t.closest && t.closest(".radd, .rail-empty-add");
      if (add) {
        e.preventDefault();
        railPopOpen(add.getAttribute("data-add"), add);
        return;
      }
      var forget = t.closest && t.closest(".rforget");
      if (forget) {
        e.preventDefault();
        railForgetHint();
        return;
      }
      var rev = t.closest && t.closest(".rrev");
      if (rev) {
        e.preventDefault();
        railRevive(rev);
        return;
      }
      var fresh = t.closest && t.closest(".rnew");
      if (fresh) {
        e.preventDefault();
        railPopOpen("lead", fresh);
        return;
      }
      var pwt = t.closest && t.closest(".rpwt");
      if (pwt) {
        e.preventDefault();
        railParallelToggle(pwt);
        return;
      }
      var init = t.closest && t.closest(".rgit");
      if (init) {
        e.preventDefault();
        railGitInit(init);
        return;
      }
      var del = t.closest && t.closest(".rdel");
      if (del) {
        e.preventDefault();
        railDelete(del);
        return;
      }
      var sleep = t.closest && t.closest("#railsleep");
      if (sleep) {
        e.preventDefault();
        railSleep(sleep);
        return;
      }
      var fold = t.closest && t.closest(".rfh");
      if (fold) {
        e.preventDefault();
        if (!fold.disabled) railPopOpen("fold", fold);
        return;
      }
      var stopBtn = t.closest && t.closest(".drstop");
      if (stopBtn) {
        e.preventDefault();
        return;
      }
      var arch = t.closest && t.closest(".drarch");
      if (arch) {
        e.preventDefault();
        railArchive(arch);
        return;
      }
      var ren = t.closest && t.closest(".drren");
      if (ren) {
        e.preventDefault();
        railRename(ren.closest(".rs"));
        return;
      }
      var cp = t.closest && t.closest(".drcopy");
      if (cp) {
        e.preventDefault();
        copyText(cp.getAttribute("data-copy") || "");
        return;
      }
      // The whole bar toggles the workspace's collapse; its toggle button
      // (.wstog) is the keyboard's way to it.
      var bar = t.closest && t.closest(".wsbar");
      if (bar) {
        var ws = bar.closest(".rws");
        if (ws) colSet.toggle(ws.getAttribute("data-ws") || "");
        railMarks();
        return;
      }
      var ref = t.closest && t.closest("#railref");
      if (ref) {
        if (!window.fetch || ref.classList.contains("busy")) return;
        ref.classList.add("busy");
        fetch("/rail/refresh", { method: "POST", credentials: "same-origin" }).then(function () { ref.classList.remove("busy"); }, function () { ref.classList.remove("busy"); });
        return;
      }
      // Picking a session navigates; the draft is saved first and the
      // overlay closes, so a back navigation finds the page as it was. The
      // shell keeps its page (and the memo pad's state) and shows the
      // session's frame (the shell's link clicks, below). Picking the open
      // session again does nothing; the footer's Home button returns to
      // the index. A modified click keeps the link's own behaviour.
      var home = t.closest && t.closest(".rail-home");
      if (home) {
        e.preventDefault();
        railHome();
        return;
      }
      var revealJump = t.closest && t.closest(".conv-reveal-jump");
      if (revealJump && !e.button && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey) {
        e.preventDefault();
        var jumpHref = revealJump.getAttribute("href") || "";
        railRevealClear();
        if (!shell) { saveDraft(); if (memoPad) memoPad.remember(); }
        railOpen(false);
        if (jumpHref) go(jumpHref);
        return;
      }
      var pick = t.closest && t.closest("a[href]");
      if (pick) {
        var prow = pick.closest(".rs");
        if (prow && rid && prow.getAttribute("data-rid") === rid && !e.button && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey) {
          e.preventDefault();
          return;
        }
        if (!shell) { saveDraft(); if (memoPad) memoPad.remember(); }
        if (pick.closest(".rfpop")) railPopClose(false);
        railOpen(false);
      }
    });
    // Left and Right on a focused parent row collapse and expand it (with
    // Alt they are the keyboard path's, not this).
    railEl.addEventListener("keydown", function (e) {
      if ((e.key !== "ArrowLeft" && e.key !== "ArrowRight") || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey || e.isComposing) return;
      var t = e.target, row = t.closest && !t.closest("input, textarea, .rfpop") ? t.closest(".rs") : null;
      if (!row || !row.querySelector(".kidtog")) return;
      e.preventDefault();
      kidFold(row, e.key === "ArrowLeft");
    });
    // The keyboard path: Alt and an arrow on a focused row move it
    // (WsRail.keyMove; railMove): Up and Down past the next row of its
    // level, Right under the top-level row above it as its last child,
    // Left out of its parent. One move posts at a time (another key
    // meanwhile does nothing, as two posts in flight could land out of
    // order), and a refused one toasts the route's reason. Alt+Left and
    // Alt+Right are also the browser's Back and Forward (Windows, Linux;
    // under the iframe shell a Back would pop the shell's history), so the
    // row takes them even when they move nothing. Shift+F10 and the
    // ContextMenu key open the row's menu (railRowMenu).
    var RAIL_KEYS = { ArrowUp: "up", ArrowDown: "down", ArrowRight: "in", ArrowLeft: "out" };
    railEl.addEventListener("keydown", function (e) {
      var t = e.target, row = t.closest && !t.closest("input, textarea, .rfpop") ? t.closest(".rs") : null;
      if (!row || e.ctrlKey || e.metaKey || e.isComposing) return;
      if (!e.altKey && ((e.key === "F10" && e.shiftKey) || e.key === "ContextMenu")) {
        e.preventDefault();
        railRowMenu(row, null);
        return;
      }
      var dir = RAIL_KEYS[e.key];
      if (!dir || !e.altKey || e.shiftKey) return;
      e.preventDefault();
      if (railSaving > 0 || rdrag || railEditing()) return;
      var z = WsRail.keyMove(row, dir);
      if (z && z.refusal) toast(wsT(WsRail.layoutRefusal(z.refusal)));
      else if (z) railMove(row, z);
    });
    // The rail list keeps its scroll across navigations.
    var savedRailTop = parseInt(load(RAIL_SCROLL_KEY), 10);
    window.addEventListener("pagehide", function () { var top = railScrollTop(); if (top !== null) save(RAIL_SCROLL_KEY, String(Math.round(top))); });
    railMarks();
    if (isFinite(savedRailTop)) railScrollTo(savedRailTop);
    railOpen(!!(memoPad && memoPad.resume()));
    layoutImport();
  }

  // --- rail drag: sessions in their tree, workspaces among themselves ---
  // A live session row drags by its grip (the gutter left of its harness
  // icon) or, with a mouse or pen, by its whole body, a parent with its
  // children; a workspace section drags by its bar among the sections.
  // Over a live row its halves are a line before or after it at its
  // level (WsRail.dropZone with halves), which reorders, attaches among a
  // parent's children, or detaches a child to the top level of its own
  // group; a top-level row takes a parent with its shown children as one
  // unit (rdUnit), so it lands top-level before or after that unit and
  // joins children only by the dwell below. The pointer held still
  // RD_NEST in a valid parent's middle half
  // instead attaches the row as its last child (the parent outlined, no
  // line). The child zone is never armed by a pass alone: it once took the
  // middle half of every top-level row at once, so a drop aimed at a row
  // nested under it, and its quarters left 7px for a reorder on a
  // one-line row. Anywhere else in its own
  // group the drop takes the nearest place among its top-level peers on
  // its side of the stars. A line shows where it lands, clamped to the
  // list's edge when that place is scrolled out of view, and the drop
  // shows at once and posts its op to the rail layout (layoutSave), which
  // the next rail swap shows; a refused op goes back to where it stood,
  // with the reason in a toast. Over a place it cannot land (another
  // workspace or worktree, the other side of the stars, an ended row, too
  // deep) the cursor says no and a hint says why. A press that never moves past
  // RD_SLOP stays a click (a row's link opens). A row's buttons and rename
  // field never drag, nor does a touch on a row off its grip; a
  // touch on a grip drags with no hold, while a touch on a bar drags only
  // after holding still for RD_HOLD, so a swipe still scrolls the list. No
  // drag starts from a button in a bar (+, forget); the bar's own toggle is
  // the bar. A link's native drag would take the pointer away, so it is
  // cancelled. Every rail swap waits from the press until it ends
  // (railGate), and a node replaced anyway is found again by its reply-id
  // or path.
  var RD_SLOP = 5, RD_HOLD = 380, RD_EDGE = 48, RD_NEST = 600;
  var rdragged = false, rdLineEl = null, rdHintEl = null, rdKidEl = null, rdRaf = 0;
  function rdPeers(item) {
    var ws = item.classList.contains("rws"), wt = item.classList.contains("rwt");
    return Array.prototype.filter.call(item.parentNode.children, function (c) {
      return ws ? c.classList.contains("rws") : wt ? c.classList.contains("rwt") : c.classList.contains("rs") && !c.classList.contains("ended") && WsRail.starred(c) === WsRail.starred(item);
    });
  }
  function rdLine(box) {
    if (!box) { if (rdLineEl) rdLineEl.hidden = true; return; }
    if (!rdLineEl) {
      rdLineEl = doc.body.appendChild(doc.createElement("div"));
      rdLineEl.className = "rdrop";
      rdLineEl.setAttribute("aria-hidden", "true");
    }
    rdLineEl.style.left = box.left + "px";
    rdLineEl.style.width = box.width + "px";
    rdLineEl.style.top = box.top + "px";
    rdLineEl.hidden = false;
  }
  // rdHint shows why a drop is refused (why, a WsRail.dropRefusal value)
  // beside the pointer, with the not-allowed cursor; an empty why hides it.
  function rdHint(why, x, y) {
    root.classList.toggle("drno", !!why);
    if (!why) { if (rdHintEl) rdHintEl.hidden = true; return; }
    if (!rdHintEl) {
      rdHintEl = doc.body.appendChild(doc.createElement("div"));
      rdHintEl.className = "drhint";
      rdHintEl.setAttribute("role", "status");
    }
    rdHintEl.textContent = wsT(WsRail.layoutRefusal(why));
    rdHintEl.style.left = Math.round(x + 14) + "px";
    rdHintEl.style.top = Math.round(y + 16) + "px";
    rdHintEl.hidden = false;
  }
  // rdKid outlines row, the parent a drop would attach to (the child
  // zone); none clears it.
  function rdKid(row) {
    if (rdKidEl === row) return;
    if (rdKidEl) rdKidEl.classList.remove("rdkid");
    rdKidEl = row || null;
    if (rdKidEl) rdKidEl.classList.add("rdkid");
  }
  // rdBottom is the bottom of row's unit: its children's box while it shows.
  function rdBottom(row) {
    var k = row.nextElementSibling, b = row.getBoundingClientRect().bottom;
    return k && k.classList.contains("rkids") && !row.classList.contains("kcol") ? Math.max(b, k.getBoundingClientRect().bottom) : b;
  }
  // rdUnit is the parent whose shown children make one unit with it, for
  // row: row itself when its children show, its parent when it is one of
  // them; else null.
  function rdUnit(row) {
    var box = row.parentNode, kids = row.nextElementSibling;
    if (box && box.classList.contains("rkids")) {
      var p = box.previousElementSibling;
      return p && p.classList.contains("rs") && !p.classList.contains("ended") ? p : null;
    }
    return kids && kids.classList.contains("rkids") && !row.classList.contains("kcol") && kids.children.length ? row : null;
  }
  // rdHomePeers are a dragged row's top-level peers for a drop over no
  // row: the live rows of its own group's list (WsRail.homeRows), those on
  // its side of the stars for a top-level row.
  function rdHomePeers(item) {
    var box = WsRail.homeRows(item), kid = item.parentNode.classList.contains("rkids");
    return box ? Array.prototype.filter.call(box.children, function (c) {
      return c.classList.contains("rs") && !c.classList.contains("ended") && (kid || WsRail.starred(c) === WsRail.starred(item));
    }) : [];
  }
  // rdRow places a session row's drop (rdOver): d.z the zone and op, or
  // none with no line (no drop there, or one that changes nothing) or the
  // hint (refused).
  function rdRow(d, over, x, y, lr) {
    var row = over && over.closest ? over.closest(".rs") : null, z = null, ref = null;
    // Left of a child row (a grip held at the top-level indent) the
    // pointer is over its indent: the row is the one at its height.
    if (!row && lr) {
      var mid = doc.elementFromPoint(lr.left + lr.width / 2, y);
      row = mid && mid.closest ? mid.closest(".rs") : null;
    }
    if (row && (!railEl.contains(row) || row.classList.contains("ended"))) row = null;
    if (row) {
      var rr = row.getBoundingClientRect(), df = WsRail.rowFacts(d.item), tf0 = WsRail.rowFacts(row);
      var frac = rr.height ? (y - rr.top) / rr.height : 0.5, kz = WsRail.dropZone(df, tf0, frac);
      // The child zone (a valid parent's middle half) arms only once the
      // pointer has dwelt there RD_NEST: a pass over a row on the way is a
      // line at its halves, the same line the drop lands on.
      if (kz && kz.zone === "child") rdDwell(d, tf0.rid);
      else rdDwell(d, "");
      var unit = !df.parent ? rdUnit(row) : null;
      if (kz && kz.zone === "child" && d.nest === tf0.rid) z = kz;
      else if (unit) {
        // A top-level row lands among top-level units: over a parent whose
        // children show, or over one of those children, the parent with
        // its children splits in halves, before the parent or after its
        // last child. The seam under a last child (where the line would
        // also be the next row's top) is otherwise a child's place, and a
        // top-level row aimed between two top-level rows nested there.
        var ut = unit.getBoundingClientRect().top, ub = rdBottom(unit), uf = WsRail.rowFacts(unit);
        uf.first = "";
        z = WsRail.dropZone(df, uf, ub > ut ? (y - ut) / (ub - ut) : 0.5, true);
        row = unit;
      } else z = WsRail.dropZone(df, tf0, frac, true);
      ref = row;
      if (z && z.ref !== row.getAttribute("data-rid")) ref = row.nextElementSibling && row.nextElementSibling.firstElementChild;
    } else {
      rdDwell(d, "");
      var why = WsRail.dropRefusal(d.item, over);
      if (why) z = { refusal: why };
      else {
        var peers = rdHomePeers(d.item), at = peers.length, i;
        for (i = 0; i < peers.length; i++) {
          var pr = peers[i].getBoundingClientRect();
          if (y < pr.top + pr.height / 2) { at = i; break; }
        }
        if (peers.length) {
          ref = peers[Math.min(at, peers.length - 1)];
          var tf = WsRail.rowFacts(ref);
          tf.first = "";
          z = WsRail.dropZone(WsRail.rowFacts(d.item), tf, at < peers.length ? 0 : 1);
        }
      }
    }
    rdHint(z && z.refusal ? z.refusal : "", x, y);
    if (!z || z.refusal || !ref || WsRail.dropNoop(d.item, z)) { rdLine(null); return; }
    d.z = z;
    d.noop = false;
    if (z.zone === "child") { rdKid(ref); rdLine(null); return; }
    var box = ref.getBoundingClientRect(), top = Math.round((z.zone === "after" ? rdBottom(ref) : box.top) - 1);
    if (lr) top = Math.max(Math.round(lr.top), Math.min(Math.round(lr.bottom) - 2, top));
    rdLine({ left: box.left, width: box.width, top: top });
  }
  // rdDwell tracks the pointer over a valid parent's child zone (rid, ""
  // for none): RD_NEST after it entered that zone, without leaving it,
  // d.nest arms it and the drop is redrawn; leaving it disarms.
  function rdDwell(d, rid) {
    if (d.dwell === rid) return;
    clearTimeout(d.dwellTimer);
    d.dwell = rid;
    d.nest = "";
    if (!rid) return;
    d.dwellTimer = setTimeout(function () {
      if (rdrag !== d || !d.on || d.dwell !== rid) return;
      d.nest = rid;
      rdOver(d.x, d.y);
    }, RD_NEST);
  }
  // rdItem keeps the press on its item: a node a swap replaced anyway is
  // found again (WsRail.refind) and takes the drag's marks. False when it is
  // gone.
  function rdItem(d) {
    if (d.item.isConnected) return true;
    var n = WsRail.refind(railEl, d.key);
    if (!n) return false;
    d.item = n;
    if (d.on) {
      n.classList.add("rdrag");
      if (d.lifeEligible && n.classList.contains("rs")) {
        var dm = WsRail.rowMeta(n);
        if (dm && dm.box) dm.box.classList.add("d-rlife-src");
      }
      try { n.setPointerCapture(d.id); } catch (x) { /* no capture: the moves still land on the document */ }
    }
    return true;
  }
  var rdLifeEl = null, rdLifeCls = "", lifeBusy = {};
  function rdLifeMark(el, sec, kind) {
    var cls = !el ? "" : (kind === "rfh" ? (sec === "del" ? "d-rdrop-del" : "d-rdrop-arch") : "d-rdrop-list");
    if (rdLifeEl === el && rdLifeCls === cls) return;
    if (rdLifeEl && rdLifeCls) rdLifeEl.classList.remove(rdLifeCls);
    rdLifeEl = el || null;
    rdLifeCls = cls;
    if (rdLifeEl && rdLifeCls) rdLifeEl.classList.add(rdLifeCls);
  }
  function rdClearLifeUI() {
    rdLifeMark(null);
    root.classList.remove("rdragging-life");
    q(".rsessions.d-rlife-src", railEl).forEach(function (b) { b.classList.remove("d-rlife-src"); });
  }
  function rdLifeHit(x, y, over, dm) {
    var i, els, r;
    els = railEl.querySelectorAll(".rfh");
    for (i = 0; i < els.length; i++) {
      r = els[i].getBoundingClientRect();
      if (r.width > 0 && r.height > 0 && x >= r.left && x <= r.right && y >= r.top && y <= r.bottom) {
        return { section: els[i].getAttribute("data-k") === "del" ? "del" : "arch", groupKey: WsRail.groupKey(els[i]), targetEl: els[i], kind: "rfh" };
      }
    }
    if (dm && (dm.section === "arch" || dm.section === "del")) {
      var row = over && over.closest ? over.closest(".rs") : null;
      if (!row && railEl.contains(over)) {
        var lr = railEl.getBoundingClientRect();
        if (x >= lr.left && x <= lr.right) {
          var mid = doc.elementFromPoint(lr.left + lr.width / 2, y);
          row = mid && mid.closest ? mid.closest(".rs") : null;
        }
      }
      if (row && railEl.contains(row) && WsRail.rowSection(row) === "active") {
        var rr = row.getBoundingClientRect();
        return {
          section: "active",
          groupKey: WsRail.groupKey(row),
          targetRow: row,
          frac: rr.height > 0 ? Math.max(0, Math.min(1, (y - rr.top) / rr.height)) : 0.5,
          box: WsRail.activeRowsBox(row)
        };
      }
      var grp = over && over.closest ? over.closest(".rwt, .rws") : null;
      if (grp && railEl.contains(grp)) {
        var box = WsRail.activeRowsBox(grp);
        if (box) {
          {
            var topRows = WsRail.activeTopRows(box);
            var frac = 0;
            if (topRows.length) {
              var firstR = topRows[0].getBoundingClientRect();
              frac = y < firstR.top ? 0 : 1;
            }
            return { section: "active", groupKey: WsRail.groupKey(grp), targetRow: null, frac: frac, box: box };
          }
        } else if (grp.classList.contains("rws") && (grp.getAttribute("data-ws") || "") !== dm.ws) {
          return { section: "active", groupKey: (grp.getAttribute("data-ws") || "") + "\0ws", targetRow: null, frac: 0, box: null };
        }
      }
    }
    return null;
  }
  function rdRestoreLine(rp, box, lr) {
    if (!rp || (!rp.ref && !rp.boxTop)) { rdLine(null); return; }
    var left, width, top;
    if (rp.ref) {
      var rr = rp.ref.getBoundingClientRect();
      left = rr.left; width = rr.width;
      top = Math.round((rp.after ? rdBottom(rp.ref) : rr.top) - 1);
    } else if (box) {
      var br = box.getBoundingClientRect();
      left = br.left; width = br.width;
      top = Math.round(br.top - 1);
    } else {
      rdLine(null);
      return;
    }
    if (lr) top = Math.max(Math.round(lr.top), Math.min(Math.round(lr.bottom) - 2, top));
    rdLine({ left: left, width: width, top: top });
  }
  function rdRowOrLife(d, over, x, y, lr) {
    var dm = WsRail.rowMeta(d.item), canCtrl = root.hasAttribute("data-can-control");
    var hit = dm ? rdLifeHit(x, y, over, dm) : null;
    if (dm && dm.section === "active" && (!hit || hit.section === "active")) {
      rdLifeMark(null);
      d.life = null;
      rdRow(d, over, x, y, lr);
      return;
    }
    var activeRows = hit && hit.box ? WsRail.activeTopRows(hit.box) : (dm && dm.box ? WsRail.activeTopRows(dm.box) : []);
    var res = WsRail.lifecycleDrop(dm, hit, { canControl: canCtrl, activeRows: activeRows });
    if (!res) {
      rdLifeMark(null); rdLine(null); rdHint(""); d.life = null; d.noop = true;
      return;
    }
    if (res.refusal) {
      rdLifeMark(null); rdLine(null); d.life = null; d.noop = true;
      rdHint(res.refusal, x, y);
      return;
    }
    if (res.noop) {
      rdLifeMark(null); rdLine(null); rdHint(""); d.life = null; d.noop = true;
      return;
    }
    rdHint("");
    d.life = res;
    d.noop = false;
    if (res.targetSection === "active") {
      rdLifeMark(null);
      rdRestoreLine(res.restore, hit && hit.box ? hit.box : (dm ? dm.box : null), lr);
    } else {
      rdLine(null);
      rdLifeMark(hit.targetEl, res.targetSection, hit.kind);
    }
  }
  // rdOver places the drop at the pointer (x, y): a session row's by
  // rdRow, a workspace's before the first section whose middle is below y,
  // else after the last. A drop that would leave the item where it stands
  // shows no line, and one the pointer's place refuses shows the hint
  // instead. Near the list's top or bottom edge the list scrolls, and
  // keeps scrolling while the pointer stays there.
  function rdOver(x, y) {
    var d = rdrag, list = $("rlist");
    if (!d || !d.on || d.releaseTimer) return;
    d.x = x;
    d.y = y;
    var lr = list ? list.getBoundingClientRect() : null;
    d.edge = lr ? (y < lr.top + RD_EDGE ? -1 : y > lr.bottom - RD_EDGE ? 1 : 0) : 0;
    if (d.edge && !rdRaf) rdRaf = requestAnimationFrame(rdScroll);
    d.noop = true;
    d.z = null;
    d.life = null;
    rdKid(null);
    if (!rdItem(d)) { rdHint(""); rdLine(null); rdLifeMark(null); return; }
    if (d.item.classList.contains("rs")) { rdRowOrLife(d, doc.elementFromPoint(x, y), x, y, lr); return; }
    var wt = d.item.classList.contains("rwt");
    var why = wt ? WsRail.dropRefusal(d.item, doc.elementFromPoint(x, y)) : "";
    rdHint(why, x, y);
    if (why) { rdLine(null); return; }
    var peers = rdPeers(d.item), at = peers.length, i;
    for (i = 0; i < peers.length; i++) {
      var r = (wt ? peers[i].querySelector(".wthd") : peers[i]).getBoundingClientRect();
      if (y < r.top + r.height / 2) { at = i; break; }
    }
    var me = peers.indexOf(d.item);
    d.noop = at === me || at === me + 1;
    d.ref = at < peers.length ? peers[at] : peers[peers.length - 1];
    d.after = at === peers.length;
    if (d.noop) { rdLine(null); return; }
    var rr = d.ref.getBoundingClientRect(), top = d.after ? rr.bottom : rr.top;
    if (!d.after && at > 0) top = (peers[at - 1].getBoundingClientRect().bottom + rr.top) / 2;
    top = Math.round(top - 1);
    if (lr) top = Math.max(Math.round(lr.top), Math.min(Math.round(lr.bottom) - 2, top));
    rdLine({ left: rr.left, width: rr.width, top: top });
  }
  function rdScroll() {
    rdRaf = 0;
    var d = rdrag, list = $("rlist");
    if (!d || !d.on || d.releaseTimer || !d.edge || !list) return;
    var was = list.scrollTop;
    list.scrollTop += d.edge * 8;
    if (list.scrollTop === was) return;
    rdOver(d.x, d.y);
  }
  function rdStart(e) {
    if (rdrag || !e.isPrimary || (e.button !== undefined && e.button !== 0)) return;
    var t = e.target, item, grip = t.closest && t.closest(".drgrip");
    if (!t.closest || t.closest(".rfpop")) return;
    // A mouse or pen press drags a live row from anywhere on it but its
    // buttons and its rename field; a touch drags by the grip alone (on
    // the rest of the row it scrolls the list or holds for the row menu).
    var body = !grip && e.pointerType !== "touch" && !t.closest("button, input, textarea, select, [contenteditable]") ? t.closest(".rs") : null;
    if (t.closest("[data-scope-entry]")) return;
    if (grip || body) {
      item = (grip || body).closest(".rs");
      if (!item || !railEl.contains(item)) return;
      var folded = item.classList.contains("ended") || item.classList.contains("archived") || !!item.parentNode.closest(".rended");
      if (folded) {
        var gEl = item.querySelector(".drgrip");
        if (e.pointerType === "touch" && !(gEl && gEl.getAttribute("data-drag") === "1" && root.hasAttribute("data-can-control"))) return;
      }
    } else {
      var b = t.closest("button"), hd = t.closest(".wthd"), bar = hd || t.closest(".wsbar");
      if ((b && (hd || !b.classList.contains("wstog"))) || !bar || !railEl.contains(bar)) return;
      item = bar.closest(hd ? ".rwt" : ".rws");
      if (!item || rdPeers(item).length < 2) return;
    }
    var touch = e.pointerType === "touch";
    rdrag = { item: item, key: WsRail.itemKey(item), id: e.pointerId, x0: e.clientX, y0: e.clientY, x: e.clientX, y: e.clientY, on: false, nativeCandidate: shell && !grip && !touch && !!rcRailPayload(t), touch: touch, hold: touch && !grip, timer: 0, ref: null, after: false, z: null, life: null, lifeEligible: false, noop: true, edge: 0, dwell: "", dwellTimer: 0, nest: "" };
    if (rdrag.hold) rdrag.timer = setTimeout(function () { if (rdrag && !rdrag.on) rdBegin(); }, RD_HOLD);
  }
  function rdBegin() {
    var d = rdrag;
    if (!rdItem(d)) { rdEnd(null); return; }
    d.on = true;
    // an open archived/deleted popup would cover the rows and the fold
    // buttons the drag aims at
    if (rp.P && rp.kind === "fold") railPopClose(false);
    try { d.item.setPointerCapture(d.id); } catch (x) { /* no capture: the moves still land on the document */ }
    d.item.classList.add("rdrag");
    root.classList.add("rdragging");
    if (d.item.classList.contains("rs")) {
      var dm = WsRail.rowMeta(d.item), elig = WsRail.lifecycleEligibility(dm, root.hasAttribute("data-can-control"));
      d.lifeEligible = elig.eligible;
      if (elig.eligible && dm && dm.box) {
        root.classList.add("rdragging-life");
        dm.box.classList.add("d-rlife-src");
      }
    }
    var sel = window.getSelection && window.getSelection();
    if (sel && sel.removeAllRanges) sel.removeAllRanges();
    rdOver(d.x, d.y);
  }
  function rdMove(e) {
    var d = rdrag;
    if (!d || e.pointerId !== d.id) return;
    // Trackpads can clear the button bit just before delivering pointerup.
    if (e.pointerType === "mouse" && e.buttons !== undefined && (e.buttons & 1) === 0) {
      if (!d.on) { rdEnd(null); return; }
      if (!d.releaseTimer) d.releaseTimer = setTimeout(function () { if (rdrag === d) rdEnd(null); }, 100);
      return;
    }
    clearTimeout(d.releaseTimer);
    d.releaseTimer = 0;
    if (!d.on) {
      if (Math.abs(e.clientX - d.x0) <= RD_SLOP && Math.abs(e.clientY - d.y0) <= RD_SLOP) return;
      // Horizontal body drags stay native for crossing into the chat drawer.
      // Vertical moves and grip presses retain pointer-based rail reordering.
      if (d.nativeCandidate && Math.abs(e.clientX - d.x0) > Math.abs(e.clientY - d.y0)) return;
      // A touch on a bar that moves before its hold is a scroll.
      if (d.hold) { rdEnd(null); return; }
      d.x = e.clientX;
      d.y = e.clientY;
      rdBegin();
      if (!rdrag) return;
    }
    e.preventDefault();
    rdOver(e.clientX, e.clientY);
  }
  // rdEnd ends the press or drag; only a release drops (a cancel, or a
  // release this page never heard, leaves the rail as it stood). A drop
  // moves the item at once and posts its op (rdDrop for a session row,
  // rdSave for a workspace). A drag's click is
  // swallowed (the capture listener below), and the rail swap held since
  // the press lands after it, or after the move's answer.
  function rdEnd(e) {
    var d = rdrag;
    if (!d || (e && e.pointerId !== d.id)) return;
    clearTimeout(d.releaseTimer);
    d.releaseTimer = 0;
    if (d.on && !d.item.isConnected) rdOver(d.x, d.y);
    rdrag = null;
    clearTimeout(d.timer);
    clearTimeout(d.dwellTimer);
    if (d.on) {
      d.item.classList.remove("rdrag");
      root.classList.remove("rdragging");
      if (typeof rdClearLifeUI === "function") rdClearLifeUI();
      rdLine(null);
      rdHint("");
      rdKid(null);
      rdragged = true;
      setTimeout(function () { rdragged = false; }, 0);
      if (e && e.type === "pointerup" && !d.noop && d.item.isConnected) {
        if (d.life) rdDropLife(d.item, d.life); else if (d.z) rdDrop(d.item, d.z); else rdSave(d.item, d.ref, d.after);
      }
      railMarks();
    }
    // The press's click lands first, on the nodes it pressed.
    setTimeout(railRelease, 0);
  }
  var LIFE_RISKS = { proc: "js.rail.confirm.risk.proc", kids: "js.rail.confirm.risk.kids", bg: "js.rail.confirm.risk.bg" };
  function lifeErr(act, status, text) {
    if (act === "archive") return archErr("hide", status, text);
    if (act === "unarchive") return archErr("unhide", status, text);
    return leadErr(status, text);
  }
  function railExecLife(plan) {
    if (!plan || !plan.rid || lifeBusy[plan.rid]) return;
    lifeBusy[plan.rid] = plan.action;
    var heldSwap = plan.targetSection === "active";
    if (heldSwap) railSaving++;
    railPost(plan.url, plan.body || {}, function (status, v, s) {
      delete lifeBusy[plan.rid];
      if (status < 200 || status >= 300) {
        if (heldSwap) railSaving--;
        toast(lifeErr(plan.action, status, s));
        if (heldSwap) railRelease();
        return;
      }
      if (heldSwap) {
        var moveOp = plan.restore && plan.restore.op;
        if (moveOp) {
          layoutSave(moveOp, function () {});
        }
        railSaving--;
        if (!moveOp) railRelease();
      }
    });
  }
  function rdDropLife(item, plan) {
    if (plan.risks && plan.risks.length) {
      var del = plan.targetSection === "del";
      var nm = item.querySelector(".rid");
      railConfirmOpen({
        rid: plan.rid,
        label: nm ? nm.textContent : plan.rid,
        targetSection: plan.targetSection,
        title: wsT(del ? "js.rail.confirm.del.title" : "js.rail.confirm.arch.title"),
        note: wsT(del ? "js.lead.close.note" : "js.lead.archive.note"),
        acceptLabel: wsT(del ? "js.lead.close" : "js.lead.archive"),
        risks: plan.risks.map(function (k) { return LIFE_RISKS[k]; }).filter(Boolean),
        onConfirm: function () { railExecLife(plan); }
      }, item.querySelector(".rl") || item);
      return;
    }
    railExecLife(plan);
  }
  // rdDrop shows a session row's drop (z, from WsRail.dropZone) at once
  // (WsRail.moveRow) and posts its op, with an undo that puts the rows back.
  function rdDrop(item, z) {
    var ref = WsRail.refind(railEl, { cls: "rs", attr: "data-rid", val: z.ref });
    if (!ref) return;
    var undo = WsRail.moveRow(item, ref, z.zone, function () {
      var b = doc.createElement("div");
      b.className = "rkids";
      return b;
    });
    railMarks();
    layoutSave(z.op, function () { undo(); railMarks(); });
  }
  // rdSave drops a workspace or complete worktree group next to ref and
  // posts wsmove/wtmove, with an undo that restores the whole subtree.
  function rdSave(item, ref, after) {
    var box = item.parentNode, next = item.nextSibling;
    if (!WsRail.drop(item, ref, after)) return;
    railMarks();
    var wt = item.classList.contains("rwt"), attr = wt ? "data-g" : "data-ws";
    var body = { op: wt ? "wtmove" : "wsmove", path: item.getAttribute(attr) || "" };
    if (wt) body.workspace = item.closest(".rws").getAttribute("data-ws") || "";
    body[after ? "after" : "before"] = ref.getAttribute(attr) || "";
    layoutSave(body, function () {
      if (box.isConnected && item.isConnected) box.insertBefore(item, next && next.parentNode === box ? next : null);
      railMarks();
    });
  }
  if (railEl && WsRail) {
    function openWorktree(e) {
      if (!root.hasAttribute("data-sysopen") || e.defaultPrevented || rdragged || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
      if (e.type === "keydown" && e.key !== "Enter") return;
      var hd = e.target.closest && e.target.closest(".wthd");
      if (!hd || e.target.closest("button, a") || (e.type === "keydown" && e.target !== hd)) return;
      var path = hd.closest(".rwt").getAttribute("data-g").replace(/\\/g, "/").replace(/^\//, "");
      go("/w/" + path.split("/").map(encodeURIComponent).join("/").replace(/^([A-Za-z])%3A/, "$1:"));
      e.preventDefault();
    }
    railEl.addEventListener("click", openWorktree);
    railEl.addEventListener("keydown", openWorktree);
    railEl.addEventListener("pointerdown", rdStart);
    doc.addEventListener("pointermove", rdMove);
    doc.addEventListener("pointerup", rdEnd);
    doc.addEventListener("pointercancel", rdEnd);
    doc.addEventListener("keydown", function (e) { if (e.key === "Escape") rdEnd(null); });
    // A press the window loses (another window took the focus) ends there,
    // so a release it never hears does not hold the rail's swaps. Focusing
    // a session iframe also blurs the parent window while the document
    // still has focus; that must not cancel a drag over the rail.
    window.addEventListener("blur", function () { if (!doc.hasFocus()) rdEnd(null); });
    railEl.addEventListener("click", function (e) { if (rdragged) { e.preventDefault(); e.stopPropagation(); } }, true);
    railEl.addEventListener("dragstart", function (e) {
      var source = e.target.closest && e.target.closest(".rs, .wsbar, .wthd");
      if (!source) return;
      var origin = rcDragOrigin && source && source.contains(rcDragOrigin) ? rcDragOrigin : e.target;
      var payload = shell && rcRailPayload(origin);
      if (!payload || !e.dataTransfer || (rdrag && (rdrag.on || !rdrag.nativeCandidate))) { e.preventDefault(); return; }
      rdEnd(null);
      e.dataTransfer.setData("application/x-ws-drag", JSON.stringify(payload));
      e.dataTransfer.effectAllowed = "copy";
      if (typeof rmCancel === "function") rmCancel(null);
      rcStartRailDrag(payload);
    });
    railEl.addEventListener("dragend", function () { if (shell) rcEndRailDrag(); });
    railEl.addEventListener("pointerdown", function (e) { rcDragOrigin = e.target; }, true);
    // A dragged touch is a drag, not a scroll or the long-press menu.
    railEl.addEventListener("touchmove", function (e) { if (rdrag && rdrag.on) e.preventDefault(); }, { passive: false });
    railEl.addEventListener("contextmenu", function (e) { if (rdrag && rdrag.touch) e.preventDefault(); });
  }

