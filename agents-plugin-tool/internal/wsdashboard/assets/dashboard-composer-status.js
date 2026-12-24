// Composer interrupt, agent, and task status controls.
  // --- interrupt badge ---------------------------------------------------------
  // The badge on the border between the conversation and the composer shows
  // while the session has a live adapter and its lead works on a turn (the
  // convlive region's data-phase). A confirmed hold stops the turn and takes every
  // held message back into the composer. It then stays disabled until that
  // turn ends, so a second hold cannot cut the next turn: until the phase
  // leaves the working set or the region's data-turn (the server's
  // turn-start stamp) changes from the one seen at release. The stamp is
  // what catches a next turn that starts at once (held input or mail
  // delivered at turn end), which no page swap ever shows as idle.
  var ibadge = $("ibadge"), ilabel = ibadge && ibadge.querySelector(".ilabel");
  var WORKING = { thinking: 1, replying: 1, tool: 1, permission: 1 };
  var liveMode = mode === "live", interrupting = false, interruptedTurn = "";
  function leadWorking() {
    var c = doc.querySelector("#r-convlive .clive");
    return !!c && WORKING[c.getAttribute("data-phase")] === 1;
  }
  function leadTurn() {
    var c = doc.querySelector("#r-convlive .clive");
    return (c && c.getAttribute("data-turn")) || "";
  }
  var interruptHold = null, badgeTurn = "";
  if (ibadge && window.WsHoldConfirm?.attach) {
    interruptHold = window.WsHoldConfirm.attach(ibadge, {
      duration: 500,
      rejectText: wsT("js.interrupt.hold.reject"),
      canStart: function (el) {
        return !el.hidden && !el.disabled && !interrupting && liveMode && leadWorking() && badgeTurn === leadTurn();
      },
      onConfirm: function (el, held) { if (held) interruptTurn(); }
    });
    doc.addEventListener("ws-page-visibility", function () {
      if (shHidden) interruptHold.cancel();
    });
  }
  function syncBadge() {
    compactRelayAgentState();
    // The session page's badge opens the agents island's full view, so it shows there
    // whether or not the session is live and anything runs.
    var popover = !!$("agpop");
    subBadge(sbadge, popover ? doc.querySelector("#r-tree .ag-source") : doc.querySelector("#r-convlive .clive"), liveMode || popover, popover);
    bgBadge(doc.querySelector("#r-convlive .clive"));
    syncSteerAll();
    if (typeof syncSendButtonLabel === "function") syncSendButtonLabel();
    if (!ibadge) return;
    var on = liveMode && leadWorking();
    var turn = leadTurn();
    // Keep the request locked through a turn change until its POST settles.
    if (interruptedTurn !== null && (!on || turn !== interruptedTurn)) interrupting = false;
    if (interruptHold && (!on || interrupting || turn !== badgeTurn)) interruptHold.cancel();
    badgeTurn = turn;
    ibadge.hidden = !on;
    ibadge.disabled = interrupting;
    ibadge.classList.toggle("busy", interrupting);
    var label = wsT(interrupting ? "js.interrupt.busy" : "js.interrupt");
    if (ilabel && ilabel.textContent !== label) ilabel.textContent = label;
  }
  // --- subagent badge --------------------------------------------------------
  // Beside the interrupt badge: a spinner, the robot icon, and "N(+M)"
  // (the word "subagents" is the title and accessible name) while the session runs subagents, whether or not its lead
  // works. N is data-sub (its running direct children), M data-subdeep
  // (every running agent below them), counted by the
  // server. The session reads the tree source; tracker chat reads convlive.
  // "(+M)" shows only when M is above zero. on gates it: the
  // session page's live mode, or the support chat card's open conversation.
  // stay keeps it shown, quiet (idle), while nothing runs.
  var sbadge = $("sbadge");
  function subBadge(badge, clive, on, stay) {
    if (!badge) return;
    var n = clive ? Number(clive.getAttribute("data-sub")) || 0 : 0;
    var m = clive ? Number(clive.getAttribute("data-subdeep")) || 0 : 0;
    badge.hidden = !(on && (stay || n + m > 0));
    if (badge.hidden) return;
    animationSpinBlocks(badge.querySelector(".spin"));
    badge.classList.toggle("idle", n + m === 0);
    var count = m > 0 ? n + "(+" + m + ")" : String(n);
    var label = wsTn("js.subagents", n + m, count);
    var el = badge.querySelector(".slabel");
    if (el && el.textContent !== count) el.textContent = count;
    // The word moves to the accessible name and tooltip, like the clock badge.
    if (badge.getAttribute("aria-label") !== label) {
      if (badge.dataset.tip === undefined) badge.dataset.tip = badge.title;
      badge.setAttribute("aria-label", label);
      badge.title = label + (badge.dataset.tip ? " · " + badge.dataset.tip : "");
    }
  }
  // --- background-task badge ---------------------------------------------------
  // Separate harness-owned background and monitor pills follow subagents.
  // The live region carries counts for terminal and hosted sessions alike;
  // a missing count or a zero leaves its pill hidden.
  // Every pill shows an icon and a count only; its words are the title and the
  // accessible name. #bgbadge draws a terminal whose cursor blinks while work
  // runs (.active); #monbadge a pulse line, so neither reads as the cron clock.
  var bgbadge = $("bgbadge"), bgTitle = bgbadge ? bgbadge.title : "";
  var monbadge = $("monbadge"), monTitle = monbadge ? monbadge.title : "";
  var CAP_SVG_NS = "http://www.w3.org/2000/svg";
  function capSvg(cls, parts) {
    if (!doc.createElementNS) return null;
    var s = doc.createElementNS(CAP_SVG_NS, "svg");
    s.setAttribute("class", "i " + cls);
    s.setAttribute("viewBox", "0 0 16 16");
    s.setAttribute("width", "13");
    s.setAttribute("height", "13");
    s.setAttribute("aria-hidden", "true");
    s.setAttribute("focusable", "false");
    parts.forEach(function (p) {
      var el = doc.createElementNS(CAP_SVG_NS, p[0]);
      Object.keys(p[1]).forEach(function (k) { el.setAttribute(k, p[1][k]); });
      s.appendChild(el);
    });
    return s;
  }
  var CAP_LINE = { fill: "none", stroke: "currentColor", "stroke-width": "1.5", "stroke-linecap": "round", "stroke-linejoin": "round" };
  function capLine(d) { return ["path", Object.assign({ d: d }, CAP_LINE)]; }
  var CAP_TERM = [["rect", Object.assign({ x: "1.25", y: "2.25", width: "13.5", height: "11.5", rx: "2.5" }, CAP_LINE)],
    capLine("M4.5 6.25 6.75 8 4.5 9.75"), ["rect", { "class": "bg-cursor", x: "8.25", y: "9.25", width: "3.5", height: "1.5", rx: ".5", fill: "currentColor" }]];
  var CAP_PULSE = [capLine("M1.5 8.5h2.75L6 4l3 8 1.75-3.5h3.75")];
  function capIcon(badge, cls, parts) {
    if (!badge || !badge.querySelector || badge.querySelector("." + cls)) return;
    var s = capSvg(cls, parts), old = badge.querySelector("svg");
    if (!s) return;
    if (old && old.parentNode === badge) badge.replaceChild(s, old);
    else badge.insertBefore(s, badge.firstChild);
  }
  capIcon(bgbadge, "bg-term", CAP_TERM);
  capIcon(monbadge, "mon-pulse", CAP_PULSE);
  function taskBadge(badge, clive, attr, title) {
    if (!badge) return;
    var n = clive ? Number(clive.getAttribute(attr)) || 0 : 0;
    badge.hidden = !(liveMode && n > 0);
    if (badge.hidden) return;
    var label = attr === "data-bg" ? wsTn("js.bgtasks", n) : wsTn("js.monitors", n);
    var el = badge.querySelector(".blabel"), count = String(n);
    if (el && el.textContent !== count) el.textContent = count;
    if (badge.getAttribute("aria-label") !== label) {
      badge.setAttribute("aria-label", label);
      badge.title = label + (title ? " \u00b7 " + title : "");
    }
  }
  function bgBadge(clive) {
    if (bgbadge) {
      var bg = clive ? Number(clive.getAttribute("data-bg")) || 0 : 0;
      var execTotal = clive ? Number(clive.getAttribute("data-bg-exec")) || 0 : 0;
      var execSelf = clive ? Number(clive.getAttribute("data-bg-exec-self")) || 0 : 0;
      var execDesc = clive ? Number(clive.getAttribute("data-bg-exec-desc")) || 0 : 0;
      var n = bg + execTotal;
      var popOpen = typeof bgExecOpen === "function" && bgExecOpen();
      bgbadge.hidden = !liveMode;
      if (bgbadge.classList) {
        bgbadge.classList.toggle("idle", n === 0 && !popOpen);
        bgbadge.classList.toggle("active", n > 0);
        bgbadge.classList.toggle("has-exec", execTotal > 0);
      }
      var label = wsTn("js.bgtasks", n);
      var el = bgbadge.querySelector(".blabel"), count = String(n);
      if (el && el.textContent !== count) el.textContent = count;
      var tip = label;
      if (execTotal > 0) {
        var parts = [];
        if (execDesc > 0 && typeof wsT === "function") parts.push(wsT("js.bgexec.split", String(execSelf), String(execDesc)));
        if (bg > 0) parts.push(wsTn("js.bgtasks", bg));
        if (parts.length) tip = label + " (" + parts.join(" \u00b7 ") + ")";
        else if (bgbadge.tagName === "BUTTON") tip = label + " \u00b7 " + wsT("js.bgexec.badge.tip");
      } else if (bgTitle) {
        tip = label + " \u00b7 " + bgTitle;
      }
      if (bgbadge.getAttribute("aria-label") !== label) bgbadge.setAttribute("aria-label", label);
      if (bgbadge.title !== tip) bgbadge.title = tip;
    }
    taskBadge(monbadge, clive, "data-monitors", monTitle);
  }
  // --- agents island ---------------------------------------------------------
  // The streamed tree is authoritative; the compact HUD and full popover
  // project from it without moving tree nodes, preserving disclosure state.
  var agpop = $("agpop"), agpin = $("agpin"), agisland = $("agisland"), agcompact = $("agcompact"), agidle = $("agidle"), agloading = $("agloading");
  var AGPIN_KEY = "ws.dashboard.agpop.pin", agFull = {}, agRunning = 0, agSeen = false, agDismissed = false;
  // The expanded panel hangs below the strip at a user width (--agp-w, kept
  // per browser), dragged from its left edge within AGW_MIN..AGW_MAX.
  var AGW_KEY = "ws.dashboard.agpop.width", AGW_MIN = 480, AGW_MAX = 680, agCopied = {};
  function agClampW(w) { return Math.max(AGW_MIN, Math.min(AGW_MAX, Math.round(w))); }
  function agSetW(w) { if (agisland && agisland.style && agisland.style.setProperty) agisland.style.setProperty("--agp-w", w + "px"); }
  function ensureAgLoading() {
    if (agloading && (!agisland || agloading.parentNode === agisland)) return agloading;
    if (!agisland) return null;
    agloading = agisland.querySelector && agisland.querySelector(".agloading");
    if (!agloading && doc.createElement) {
      agloading = doc.createElement("div");
      agloading.id = "agloading";
      agloading.className = "agview agloading";
      agloading.setAttribute("aria-hidden", "true");
      var sp = doc.createElement("span");
      sp.className = "spin";
      agloading.appendChild(sp);
      if (agpop && agpop.parentNode === agisland) agisland.insertBefore(agloading, agpop);
      else agisland.appendChild(agloading);
    }
    return agloading;
  }
  function agClearInlineSize() {
    if (!agisland || !agisland.style) return;
    agisland.style.width = "";
    agisland.style.height = "";
    if (agisland.style.removeProperty) {
      agisland.style.removeProperty("--ag-cw");
      agisland.style.removeProperty("--ag-ch");
    } else {
      delete agisland.style["--ag-cw"];
      delete agisland.style["--ag-ch"];
    }
  }
  function agClearLoading() {
    agAwaitingBoot = false;
    if (sbadge) sbadge.disabled = false;
    if (!agisland || agisland.getAttribute("data-mode") !== "loading") return;
    if (agpop && !agpop.hidden) { agOpen(true); return; }
    var nextHidden = !agSeen;
    var nextMode = agRunning ? "compact" : "idle";
    if (agisland.hidden !== nextHidden) agisland.hidden = nextHidden;
    if (agisland.getAttribute("data-mode") !== nextMode) agisland.setAttribute("data-mode", nextMode);
    if (!nextHidden) agSize();
  }
  // agSize keeps the island's pixel size in step with its view. The streamed
  // tree swaps every second or so, so a routine update must not read layout:
  // a read right after the swap's DOM writes forces a synchronous layout of the
  // whole page. A ResizeObserver reports the sizes after the frame's own layout
  // instead. Its callback measures (agMeasure) and the compact view's numbers
  // stay cached (agBox) for the next call, which only compares and, when
  // something differs, writes. The idle and full views have no cheap
  // signature of their own beyond the mode, the idle label and the observed
  // sizes (agDone), so an update that changed none of them returns at once.
  var agPhaseOwner = {}, agRO = typeof ResizeObserver === "function" ? new ResizeObserver(agObserved) : null;
  var agWatched = [], agSizes = typeof WeakMap === "function" ? new WeakMap() : null;
  var agBox, agDone = "", agDirtyHidden = false, agMeasureGen = 0, agMeasureQueued = false;
  function agPageHidden() {
    return (typeof shHidden !== "undefined" && shHidden) || (typeof docHidden === "function" ? docHidden() : !!(doc && doc.hidden));
  }
  function agEntryBox(e) {
    if (!e) return null;
    var bbs = e.borderBoxSize;
    if (bbs) {
      var b = Array.isArray(bbs) || bbs.length ? bbs[0] : bbs;
      if (b && typeof b.inlineSize === "number" && typeof b.blockSize === "number") return { w: b.inlineSize, h: b.blockSize };
    }
    var cr = e.contentRect;
    if (cr && typeof cr.width === "number" && typeof cr.height === "number") return { w: cr.width, h: cr.height };
    return null;
  }
  // agObserved coalesces size-change notifications onto the frame scheduler,
  // skipping unchanged/sub-pixel jitter and hidden tabs.
  function agObserved(entries) {
    if (!agisland || agisland.hidden) return;
    var mode = agisland.getAttribute("data-mode");
    // The full panel sizes itself in CSS (agFullBox), so nothing it observes
    // needs a measure.
    if (mode === "loading" || mode === "full") return;
    if (agPageHidden()) { agDirtyHidden = true; return; }
    if (!entries || !entries.length) return;
    var convo = $("convo"), hit = false;
    for (var i = 0; i < entries.length; i++) {
      var e = entries[i], t = e && e.target;
      if (!t || t.isConnected === false) {
        if (t && agRO && agRO.unobserve) agRO.unobserve(t);
        if (t && agSizes) agSizes.delete(t);
        var idx = agWatched.indexOf(t);
        if (idx >= 0) agWatched.splice(idx, 1);
        continue;
      }
      if (t !== convo && mode !== "compact") continue;
      if (agWatched.length && agWatched.indexOf(t) < 0) continue;
      var box = agEntryBox(e);
      if (!box) {
        hit = true;
        if (agSizes) agSizes.delete(t);
        continue;
      }
      var prev = agSizes ? agSizes.get(t) : null;
      if (!prev || Math.abs(box.w - prev.w) >= 0.5 || Math.abs(box.h - prev.h) >= 0.5) {
        hit = true;
        if (agSizes) agSizes.set(t, box);
      }
    }
    if (!hit) return;
    agDone = ""; agBox = undefined;
    agScheduleMeasure();
  }
  function agWatch() {
    if (!agRO) return;
    var targets = [
      agcompact && agcompact.querySelector && agcompact.querySelector(".hud-canvas"),
      agcompact && agcompact.querySelector && agcompact.querySelector(".hud-tree-scroll"),
      $("convo")
    ].filter(function (el) { return el && el.isConnected !== false; });
    for (var i = agWatched.length - 1; i >= 0; i--) {
      var old = agWatched[i];
      if (targets.indexOf(old) < 0 || old.isConnected === false) {
        if (agRO.unobserve) agRO.unobserve(old);
        if (agSizes) agSizes.delete(old);
        agWatched.splice(i, 1);
      }
    }
    targets.forEach(function (el) {
      if (agWatched.indexOf(el) < 0) { agWatched.push(el); agRO.observe(el); }
    });
  }
  function agUnwatch() {
    if (agRO) {
      if (agRO.disconnect) agRO.disconnect();
      else if (agRO.unobserve) agWatched.forEach(function (el) { agRO.unobserve(el); });
    }
    agWatched = [];
    if (agSizes) agSizes = new WeakMap();
  }
  function agScheduleMeasure() {
    if (agMeasureQueued) return;
    agMeasureQueued = true;
    var gen = agMeasureGen;
    wsReadPhase(function () {
      agMeasureQueued = false;
      if (gen !== agMeasureGen) return;
      agMeasure(gen);
    }, { owner: agPhaseOwner, key: "measure", gen: gen });
  }
  function agSize() {
    if (!agisland || agisland.hidden) return;
    var mode = agisland.getAttribute("data-mode");
    if (mode === "loading") return;
    if (mode === "full") { agFullBox(); return; }
    if (typeof swapBoot !== "undefined" && swapBoot) {
      agWatch();
      // The new session replaces the loading island: measure at its final
      // width, without animating through an old session's dimensions.
      if (mode !== "compact") {
        if (agBootTransition === null) agBootTransition = agisland.style.transition || "";
        agisland.style.transition = "none";
        agisland.style.width = "100%";
        agisland.style.height = "auto";
      }
      if (!agBootQueued) {
        agBootQueued = true;
        var bootGen = agMeasureGen;
        wsReadPhase(function () {
          agBootQueued = false;
          if (bootGen !== agMeasureGen) return;
          agMeasure(bootGen, function () {
            // Let the destination box render with transitions disabled. The
            // first rAF may still run before initial boot's first paint.
            sessionRaf(function () { sessionRaf(agRestoreTransition); });
          });
        }, { owner: agPhaseOwner, key: "boot", gen: bootGen });
      }
      return;
    }
    if (agPageHidden()) { agDirtyHidden = true; return; }
    if (!agRO) { agScheduleMeasure(); return; }
    agWatch();
    if (mode === "compact") {
      // The cache is empty on entering the mode (the observer ignored the
      // canvas meanwhile); a zero box is a hidden island, which the observer
      // reports again once it shows. Clear agDone so re-opening full/idle
      // re-measures instead of keeping compact's dimensions.
      agDone = "";
      if (agBox) agApplyCompact(agBox); else agScheduleMeasure();
      return;
    }
    agBox = undefined;
    if (agSig(mode) !== agDone) agScheduleMeasure();
  }
  function agSig(mode) { return mode + "|" + (mode === "idle" && agidle ? agidle.textContent : ""); }
  // agFullBox drops the pixel box the other views animate through: the full
  // island is a CSS column (the strip, then the panel at --agp-w) that
  // stretches down the conversation cell, so it neither reads layout nor
  // writes per update.
  function agFullBox() {
    agBox = undefined;
    agDone = "";
    if (agisland.style.width) agisland.style.width = "";
    if (agisland.style.height) agisland.style.height = "";
  }
  // agMeasure reads the island's sizes strictly inside wsReadPhase (zero DOM
  // writes) and schedules the style update onto wsWritePhase.
  var agBootQueued = false, agBootTransition = null;
  function agRestoreTransition() {
    if (agBootTransition === null) return;
    if (agisland) agisland.style.transition = agBootTransition;
    agBootTransition = null;
  }
  function agMeasure(gen, afterWrite) {
    if (!agisland || agisland.hidden) {
      if (afterWrite) wsWritePhase(afterWrite, { owner: agPhaseOwner, key: "after", gen: gen });
      return;
    }
    var mode = agisland.getAttribute("data-mode");
    if (mode === "loading" || mode === "full") {
      if (afterWrite) wsWritePhase(afterWrite, { owner: agPhaseOwner, key: "after", gen: gen });
      return;
    }
    var view = mode === "compact" ? agcompact : agidle;
    if (agisland.getClientRects && !agisland.getClientRects().length) {
      if (mode === "compact") agBox = { hidden: true }; else agDone = agSig(mode);
      if (afterWrite) wsWritePhase(afterWrite, { owner: agPhaseOwner, key: "after", gen: gen });
      return;
    }
    if (mode === "compact" && view) {
      // Measure intrinsic rest size from .hud-canvas + .hud-tree-scroll padding
      // without mutating agisland/agcompact styles or interrupting hover.
      var scroll = view.querySelector ? view.querySelector(".hud-tree-scroll") : null;
      var canvas = view.querySelector ? view.querySelector(".hud-canvas") : null;
      var cs = scroll && window.getComputedStyle ? window.getComputedStyle(scroll) : null;
      var cRect = canvas && canvas.getBoundingClientRect ? canvas.getBoundingClientRect() : null;
      var convo = $("convo");
      var measured = {
        padX: cs ? (parseFloat(cs.paddingLeft) || 0) + (parseFloat(cs.paddingRight) || 0) : (scroll ? 16 : 0),
        padY: cs ? (parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0) : (scroll ? 12 : 0),
        cw: canvas ? (cRect && cRect.width ? Math.ceil(cRect.width) : canvas.offsetWidth) : view.offsetWidth,
        ch: canvas ? (cRect && cRect.height ? Math.ceil(cRect.height) : canvas.offsetHeight) : view.offsetHeight,
        availW: convo && convo.getBoundingClientRect ? Math.floor(convo.getBoundingClientRect().width) - 16 : 0,
        sbH: scroll ? Math.max(0, (scroll.offsetHeight || 0) - (scroll.clientHeight || 0)) : 0
      };
      agBox = measured;
      wsWritePhase(function () {
        if (gen !== undefined && gen !== agMeasureGen) return;
        agApplyCompact(measured);
        if (afterWrite) afterWrite();
      }, { owner: agPhaseOwner, key: "apply", gen: gen });
      return;
    }
    if (!view) {
      if (afterWrite) wsWritePhase(afterWrite, { owner: agPhaseOwner, key: "after", gen: gen });
      return;
    }
    // .agidle is absolutely positioned with intrinsic width/height; clamp to
    // #convo's inner width (or agisland's swap-boot 100% width) without
    // mutating inline styles or forcing synchronous reflow.
    agDone = agSig(mode);
    var convoEl = $("convo");
    var maxW = agBootTransition !== null ? agisland.offsetWidth : (convoEl && convoEl.getBoundingClientRect ? Math.floor(convoEl.getBoundingClientRect().width) - 16 : agisland.offsetWidth);
    var finalWidth = maxW > 0 ? Math.min(maxW, view.offsetWidth) : view.offsetWidth;
    var finalHeight = view.offsetHeight;
    wsWritePhase(function () {
      if (gen !== undefined && gen !== agMeasureGen) return;
      agApplyIdle(finalWidth, finalHeight);
      if (afterWrite) afterWrite();
    }, { owner: agPhaseOwner, key: "apply", gen: gen });
  }
  function agApplyIdle(width, height) {
    if (!agisland || !agisland.style) return;
    var wPx = width + "px", hPx = height + "px";
    if (agisland.style.width !== wPx) agisland.style.width = wPx;
    if (agisland.style.height !== hPx) agisland.style.height = hPx;
  }
  function agApplyCompact(m) {
    if (m.hidden) return;
    var naturalW = m.cw + m.padX;
    var width = m.availW > 0 ? Math.min(naturalW, m.availW) : naturalW;
    var height = m.ch + m.padY + (naturalW > width ? m.sbH : 0);
    var wPx = width + "px", hPx = height + "px";
    var prevW = agisland.style.getPropertyValue ? agisland.style.getPropertyValue("--ag-cw") : agisland.style["--ag-cw"];
    var prevH = agisland.style.getPropertyValue ? agisland.style.getPropertyValue("--ag-ch") : agisland.style["--ag-ch"];
    if (prevW === wPx && prevH === hPx && agisland.style.width === wPx && agisland.style.height === hPx) return;
    if (prevW !== wPx) agisland.style.setProperty("--ag-cw", wPx);
    if (prevH !== hPx) agisland.style.setProperty("--ag-ch", hPx);
    if (agisland.style.width !== wPx) agisland.style.width = wPx;
    if (agisland.style.height !== hPx) agisland.style.height = hPx;
  }
  var agAwaitingBoot = false;
  function agOpen(open) {
    if (!agpop || agAwaitingBoot) return;
    if (open && typeof hudHideTooltip === "function") hudHideTooltip();
    // The lazy agents list comes in on the first open (treeMaterialize).
    if (open && typeof treeMaterialize === "function") treeMaterialize();
    if (agpop.hidden !== !open) agpop.hidden = !open;
    if (agisland) {
      var nextHidden = !open && !agSeen;
      var nextMode = open ? "full" : agRunning ? "compact" : "idle";
      agMarkRun();
      if (agisland.hidden !== nextHidden) agisland.hidden = nextHidden;
      if (agisland.getAttribute("data-mode") !== nextMode) agisland.setAttribute("data-mode", nextMode);
    }
    var expanded = open ? "true" : "false";
    [sbadge, agcompact, agidle].forEach(function (el) {
      if (el && el.getAttribute("aria-expanded") !== expanded) el.setAttribute("aria-expanded", expanded);
    });
    agSize();
    // The strip stays above the open panel, so its connectors draw in both modes.
    if (agRunning && typeof hudScheduleConnectors === "function") hudScheduleConnectors();
  }
  // agMarkRun tells the CSS which strip the full island keeps above the
  // panel: the compact HUD while agents run, else the idle pill.
  function agMarkRun() {
    var run = agRunning > 0;
    if (agisland && agisland.classList.contains("agp-has-run") !== run) agisland.classList.toggle("agp-has-run", run);
  }
  function agPinned() { return agpin.getAttribute("aria-pressed") === "true"; }
  function agPin(on) {
    agpin.setAttribute("aria-pressed", on ? "true" : "false");
    save(AGPIN_KEY, on ? "1" : null);
  }
  function agProject() {
    if (!agisland || !agcompact || !agidle) return;
    var tree = region("tree");
    if (!tree) { agClearLoading(); return; }
    var info = hudProject(tree, agcompact, agidle, agpop, agOpen);
    var firstSeen = !agSeen && (info.visibleCount > 0 || q(".tgroup .agent", tree).length > 0);
    if (firstSeen) agSeen = true;
    agRunning = info.visibleCount;
    agMarkRun();
    if (firstSeen && agPinned() && !agDismissed && agpop.hidden) agOpen(true);
    else if (agpop.hidden) agOpen(false);
    else { agClearLoading(); agSize(); }
  }
  // agRunCards are the running section's direct cards, which the section's
  // expand-all button opens and closes together.
  function agRunCards() { return q(".tgroup.run > .agp-card > details[data-key]", agpop); }
  // agPanelState re-applies the panel's transient button states after a tree
  // swap replaced their nodes: a copied ID's check and the expand-all toggle.
  function agPanelState() {
    q("[data-agp-copy]", agpop).forEach(function (b) {
      var on = !!agCopied[b.getAttribute("data-agp-copy")];
      if (b.classList.contains("is-copied") !== on) b.classList.toggle("is-copied", on);
    });
    var all = agpop.querySelector("[data-agp-all]");
    if (all) {
      var cards = agRunCards(), pressed = cards.length > 0 && cards.every(function (d) { return d.open; }) ? "true" : "false";
      if (all.getAttribute("aria-pressed") !== pressed) all.setAttribute("aria-pressed", pressed);
    }
  }
  function agCopy(btn) {
    var rid = btn.getAttribute("data-agp-copy"), clip = navigator.clipboard;
    if (!rid) return;
    function copied() {
      if (agCopied[rid]) clearTimeout(agCopied[rid]);
      agCopied[rid] = setTimeout(function () { delete agCopied[rid]; agPanelState(); }, 1500);
      agPanelState();
    }
    if (clip && clip.writeText) { clip.writeText(rid).then(copied, function () {}); return; }
    // No async clipboard outside a secure context (plain-http LAN access):
    // copy through a transient selection instead.
    var ta = doc.createElement("textarea");
    ta.value = rid;
    ta.setAttribute("readonly", "");
    ta.style.cssText = "position:fixed;top:0;left:0;opacity:0;pointer-events:none";
    doc.body.appendChild(ta);
    ta.select();
    var ok = false;
    try { ok = doc.execCommand("copy"); } catch (_) { ok = false; }
    ta.remove();
    btn.focus();
    if (ok) copied();
  }
  function agSwapped() {
    agAwaitingBoot = false;
    if (sbadge) sbadge.disabled = false;
    if (!agpop) return;
    q("details[data-key]", agpop).forEach(function (d) { d.classList.toggle("d-full", !!agFull[d.getAttribute("data-key")]); });
    agPanelState();
    agProject();
    syncBadge();
  }
  function agReset() {
    agRestoreTransition();
    agMeasureGen++;
    agMeasureQueued = false;
    agBootQueued = false;
    agDirtyHidden = false;
    if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) window.wsLayoutScheduler.cancelOwner(agPhaseOwner);
    agUnwatch();
    agAwaitingBoot = true;
    if (sbadge) sbadge.disabled = true;
    if (agpop && !agpop.hidden) agpop.hidden = true;
    [sbadge, agcompact, agidle].forEach(function (el) {
      if (el && el.getAttribute("aria-expanded") !== "false") el.setAttribute("aria-expanded", "false");
    });
    agFull = {};
    Object.keys(agCopied).forEach(function (rid) { clearTimeout(agCopied[rid]); });
    agCopied = {};
    agRunning = 0;
    agSeen = false;
    agDismissed = false;
    agBox = undefined;
    agDone = "";
    if (typeof hudReset === "function") hudReset();
    agClearInlineSize();
    if (agisland) {
      var ld = ensureAgLoading();
      var sp = ld && ld.querySelector ? ld.querySelector(".spin") : null;
      if (sp) { sp.wsAnimationStamp = ""; if (sp.style) sp.style.animationDelay = ""; }
      if (agisland.hidden) agisland.hidden = false;
      if (agisland.getAttribute("data-mode") !== "loading") agisland.setAttribute("data-mode", "loading");
      if (typeof syncSpinnerPhases === "function") syncSpinnerPhases(ld || agisland);
    }
  }
  if (agpop && sbadge && agpin) {
    sbadge.addEventListener("click", function () { agDismissed = !agpop.hidden; agOpen(agpop.hidden); });
    if (agidle) {
      // The idle pill stays above the open panel, so it toggles like the strip.
      agidle.addEventListener("click", function () { agOpen(agpop.hidden); });
      agidle.addEventListener("keydown", function (e) { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); agOpen(agpop.hidden); } });
    }
    agpin.addEventListener("click", function () { agPin(!agPinned()); if (typeof treeMaterialize === "function") treeMaterialize(); });
    $("agclose").addEventListener("click", function () { agPin(false); agOpen(false); sbadge.focus(); });
    var agw = parseInt(load(AGW_KEY), 10);
    if (agw > 0) agSetW(agClampW(agw));
    var agGrip = $("agpgrip");
    if (agGrip && agisland) agGrip.addEventListener("pointerdown", function (e) {
      if (e.button !== 0) return;
      e.preventDefault();
      var x0 = e.clientX, w0 = agisland.getBoundingClientRect().width, w = agClampW(w0), moved = false, done = false;
      agGrip.classList.add("is-dragging");
      if (agGrip.setPointerCapture) agGrip.setPointerCapture(e.pointerId);
      function move(ev) {
        var next = agClampW(w0 + x0 - ev.clientX);
        if (next !== w) { w = next; moved = true; agSetW(w); }
      }
      // end runs once: on release, cancel, or a capture lost when the panel
      // hides mid-drag. Only a drag that changed the width is saved.
      function end() {
        if (done) return;
        done = true;
        agGrip.classList.remove("is-dragging");
        agGrip.removeEventListener("pointermove", move);
        agGrip.removeEventListener("pointerup", end);
        agGrip.removeEventListener("pointercancel", end);
        agGrip.removeEventListener("lostpointercapture", end);
        if (moved) save(AGW_KEY, String(w));
      }
      agGrip.addEventListener("pointermove", move);
      agGrip.addEventListener("pointerup", end);
      agGrip.addEventListener("pointercancel", end);
      agGrip.addEventListener("lostpointercapture", end);
    });
    // Card actions. A linked card's summary opens its session; any other
    // card's summary toggles its batches as a details does. The chevron
    // toggles without navigating, copy writes the reply-id, and expand-all
    // opens or closes every running card. dashboard-hud.js handles permanent close (.aclose).
    agpop.addEventListener("click", function (e) {
      var t = e.target && e.target.closest ? e.target : null;
      if (!t) return;
      var b = t.closest("[data-full]"), d = b && b.closest("details[data-key]");
      if (d) {
        agFull[d.getAttribute("data-key")] = true;
        d.classList.add("d-full");
        return;
      }
      var chev = t.closest("[data-agp-chev]");
      if (chev) {
        e.preventDefault();
        var cd = chev.closest("details");
        if (cd) cd.open = !cd.open;
        return;
      }
      var cp = t.closest("[data-agp-copy]");
      if (cp) { e.preventDefault(); agCopy(cp); return; }
      var all = t.closest("[data-agp-all]");
      if (all) {
        var open = all.getAttribute("aria-pressed") !== "true";
        agRunCards().forEach(function (rd) { if (rd.open !== open) rd.open = open; });
        all.setAttribute("aria-pressed", open ? "true" : "false");
        return;
      }
      var link = t.closest("a.agp-open");
      var card = !link && !t.closest("button, a") && t.closest("summary.agp-sum") ? t.closest(".agp-card") : null;
      var href = link ? link.getAttribute("href") : card && card.getAttribute("data-href");
      if (!href || e.button || e.altKey) return;
      if (e.ctrlKey || e.metaKey || e.shiftKey) {
        // The link keeps the browser's own new-tab handling; a card summary
        // opens the session in a new tab instead of toggling.
        if (card) { e.preventDefault(); window.open(href, "_blank", "noopener"); }
        return;
      }
      e.preventDefault();
      if (typeof go === "function") go(href);
      else if (window.location) window.location.href = href;
    });
    var agToggleT = 0;
    agpop.addEventListener("toggle", function () {
      if (agToggleT) return;
      agToggleT = setTimeout(function () { agToggleT = 0; agPanelState(); agSize(); }, 0);
    }, true);
    doc.addEventListener("keydown", function (e) {
      // A pinned panel stays open; its close button still closes it.
      if (e.key !== "Escape" || e.defaultPrevented || agpop.hidden || agPinned()) return;
      var inside = agpop.contains(doc.activeElement);
      agDismissed = true;
      agOpen(false);
      if (inside) sbadge.focus();
    });
    doc.addEventListener("pointerdown", function (e) {
      if (agpop.hidden || agPinned() || (agisland || agpop).contains(e.target) || sbadge.contains(e.target) ||
          e.target.closest?.("dialog.ws-confirm:has(.rail-close)")) return;
      agOpen(false);
    }, true);
    window.addEventListener("resize", function () { agDone = ""; agBox = undefined; agSize(); });
    if (doc && doc.addEventListener) {
      doc.addEventListener("ws-page-visibility", function () {
        if (!agPageHidden() && agDirtyHidden) { agDirtyHidden = false; agDone = ""; agBox = undefined; agSize(); }
      });
    }
    if (agisland) agisland.hidden = true;
    if (load(AGPIN_KEY) === "1") agPin(true);
    agProject();
    if (!agisland && agPinned()) agOpen(true);
  }
  if (typeof onSessionReset === "function") onSessionReset(agReset);
  if (typeof onSessionBoot === "function") onSessionBoot(agSwapped);
  function interruptTurn(done) {
    if (interrupting) { if (done) done(true, "", true); return; }
    interrupting = true;
    var turn = leadTurn();
    interruptedTurn = null;
    syncBadge();
    var originRow = rid, originLive = sessionCurrent(), originals = cancelOriginals(rid);
    post("/s/" + originRow + "/interrupt", {}, trackCancelResponse(function (ok, res) {
      try {
        if (originLive()) {
          interruptedTurn = turn;
          if (!ok) interrupting = false;
          syncBadge();
        }
        if (!ok) { noteWarn(wsT("js.interrupt.fail", res)); return; }
        var list = res.held || [];
        if (!list.length) {
          if (originLive()) noteOk(wsT("js.interrupt.ok"));
          return;
        }
        if (!originLive() || !cancelRestoreBooted || list.some(hasWindowCapture) ||
            list.length > 1 && heldFilePrefix(list) < list.length) {
          queueCancelRestoreList(originRow, list.map(function (item) { return { id: item.id, payload: item }; }), originals);
          return;
        }
        if (restoreHeld(list) !== false) {
          noteOk(wsT("js.interrupt.restored"));
          ctext.focus();
        }
      } finally {
        if (done) done(ok, ok ? "" : String(res || wsT("js.interrupt.fail", "")));
      }
    }));
  }
  if (typeof compact !== "undefined" && compact && window.parent && window.parent !== window) {
    window.addEventListener("message", function (e) {
      if (e.origin !== location.origin || e.source !== window.parent || !e.data) return;
      // The Messenger asks its Brain frame to show the model picker
      // (dashboard-leads.js owns it); it never opens on its own.
      if (e.data.wsCompanionCompact === "open-picker") {
        if (typeof companionRequestPicker === "function") companionRequestPicker();
        return;
      }
      if (e.data.wsCompanionCompact !== "interrupt") return;
      function completed(ok, error, pending) {
        var result = { wsCompanionCompact: "interrupt-result", rid: String(rid || ""), ok: !!ok, error: error || "" };
        if (pending) result.pending = true;
        window.parent.postMessage(result, location.origin);
        compactRelayAgentState();
      }
      if (!interrupting && (!liveMode || !leadWorking())) { completed(true, ""); return; }
      interruptTurn(completed);
    });
  }
  // steerHeld promotes a held message to steering: the session receives it
  // at its next tool call instead of when its turn ends. The convlive
  // region's next swap shows the steer marker in place of the button.
  function steerHeld(btn) {
    if (!composerCanSteer()) return;
    btn.disabled = true;
    var id = btn.getAttribute("data-steer");
    post("steer", { id: id }, function (ok, res) {
      if (!ok) { btn.disabled = false; noteWarn(wsT("js.steer.fail", res)); return; }
      outboxAdoptSteered(id, res && res.id);
    });
  }
  function composerCanSteer() {
    return doc.querySelector("#r-convlive .clive")?.getAttribute("data-can-steer") !== "0";
  }
  var steerAllBtn = $("convo-steer-all-btn");
  var steerAllLbl = steerAllBtn && steerAllBtn.querySelector ? steerAllBtn.querySelector(".d-convo-steer-all-lbl") : null;
  if (steerAllBtn) {
    var steerAllKbd = steerAllBtn.querySelector(".d-convo-steer-all-kbd");
    var steerAllShortcut = isMacPlatform ? "⌘⇧↵" : "Ctrl+Shift+↵";
    if (steerAllKbd) steerAllKbd.textContent = steerAllShortcut;
    steerAllBtn.title = wsT("js.steer_all.title") + " (" + steerAllShortcut + ")";
    steerAllBtn.setAttribute("aria-keyshortcuts", isMacPlatform ? "Meta+Shift+Enter" : "Control+Shift+Enter");
  }
  var steeringAll = false;
  function syncSteerAll() {
    if (!steerAllBtn) return;
    var count = liveMode && composerCanSteer() ? doc.querySelectorAll("#r-convlive [data-steer]").length : 0;
    if (count < 1) {
      steeringAll = false;
      if (!steerAllBtn.hidden) steerAllBtn.hidden = true;
      if (steerAllBtn.disabled) steerAllBtn.disabled = false;
      return;
    }
    var label = count === 1 ? wsT("js.steer_all") : wsT("js.steer_all.count", String(count));
    if (steerAllLbl) {
      if (steerAllLbl.textContent !== label) steerAllLbl.textContent = label;
    } else if (steerAllBtn.textContent !== label) {
      steerAllBtn.textContent = label;
    }
    if (steerAllBtn.hidden) steerAllBtn.hidden = false;
    if (steerAllBtn.disabled !== steeringAll) steerAllBtn.disabled = steeringAll;
  }
  function steerAllHeld(btn, onDone) {
    if (!composerCanSteer()) {
      syncSteerAll();
      if (onDone) onDone(false);
      return;
    }
    if (!btn || btn.disabled || steeringAll) { if (onDone) onDone(false); return; }
    steeringAll = true;
    btn.disabled = true;
    var heldBtns = doc.querySelectorAll ? Array.prototype.slice.call(doc.querySelectorAll("#r-convlive [data-steer]")) : [];
    heldBtns.forEach(function (b) { b.disabled = true; });
    var heldOutbox = outbox.filter(function (m) { return m.acked && m.el && m.el.querySelector("[data-steer]"); });
    post("steer-all", {}, function (ok, res) {
      steeringAll = false;
      if (!ok) {
        btn.disabled = false;
        heldBtns.forEach(function (b) { b.disabled = false; });
        noteWarn(wsT("js.steer_all.fail", res));
        syncSteerAll();
        if (onDone) onDone(false);
        return;
      }
      if (res && res.remapped && typeof res.remapped === "object") {
        Object.keys(res.remapped).forEach(function (id) { outboxAdoptSteered(id, res.remapped[id]); });
      } else {
        heldOutbox.forEach(outboxDrop);
        outboxSync();
      }
      syncSteerAll();
      if (onDone) onDone(true);
    });
  }
  if (steerAllBtn && typeof MutationObserver === "function") {
    var steerAllLive = $("r-convlive");
    if (steerAllLive) new MutationObserver(function () { syncSteerAll(); }).observe(steerAllLive, { childList: true, subtree: true, attributes: true, attributeFilter: ["data-can-steer"] });
  }
  // applySent marks each board item the session was sent an answer for, or
  // holds one for, from the inbox records the conversation region carries,
  // and dims the item's answer area (sent-sent, sent-held) until the board
  // re-renders it answered; each run recomputes both from scratch. A run
  // over the same records as the last (sentSig) leaves the board alone unless
  // a board swap asks (force): putting back the same classes would only wake
  // the open-question pill's class observer.
  var sentSig = null;
  var sentLive = doc.getElementsByClassName ? doc.getElementsByClassName("sentdata") : null;
  var sentIndex = new Map();
  var sentIndexBoxes = new Map();
  function sentIndexAdd(rows, el) {
    if (el.tagName !== "I") return;
    var id = el.getAttribute("data-id");
    if (!id) return;
    var rec = {
      el: el, id: id,
      state: el.getAttribute("data-state") || "",
      answer: el.getAttribute("data-answer") || "",
      note: el.getAttribute("data-note") || ""
    };
    rows.set(el, rec);
    var list = sentIndex.get(id);
    if (!list) { list = []; sentIndex.set(id, list); }
    var after = list.findIndex(function (other) { return el.compareDocumentPosition(other.el) & 4; });
    if (after < 0) list.push(rec);
    else list.splice(after, 0, rec);
  }
  function sentIndexRemove(rows, el) {
    var rec = rows.get(el);
    if (!rec) return;
    rows.delete(el);
    var list = sentIndex.get(rec.id);
    list.splice(list.indexOf(rec), 1);
    if (!list.length) sentIndex.delete(rec.id);
  }
  function sentIndexApplyRecords(box, rows, records) {
    var changed = new Set();
    records.forEach(function (record) {
      if (record.type === "attributes") changed.add(record.target);
      else if (record.target === box) {
        record.removedNodes.forEach(function (el) { changed.add(el); });
        record.addedNodes.forEach(function (el) { changed.add(el); });
      }
    });
    changed.forEach(function (el) {
      sentIndexRemove(rows, el);
      if (el.parentNode === box) sentIndexAdd(rows, el);
    });
  }
  // Conversation swaps reconcile sent boxes here. The observers handle row
  // edits between swaps, so hydrating a topic only reads the index.
  function sentIndexRefresh() {
    var boxes = new Set(sentLive || q(".sentdata"));
    sentIndexBoxes.forEach(function (entry, box) {
      if (!boxes.has(box)) {
        if (entry.observer) entry.observer.disconnect();
        entry.rows.forEach(function (_, el) { sentIndexRemove(entry.rows, el); });
        sentIndexBoxes.delete(box);
      }
    });
    boxes.forEach(function (box) {
      var entry = sentIndexBoxes.get(box);
      if (!entry) {
        var rows = new Map();
        var observer = window.MutationObserver && new MutationObserver(function (records) {
          sentIndexApplyRecords(box, rows, records);
        });
        sentIndexBoxes.set(box, { rows: rows, observer: observer });
        if (observer) observer.observe(box, {
          childList: true, subtree: true, attributes: true,
          attributeFilter: ["data-id", "data-state", "data-answer", "data-note"]
        });
        Array.prototype.forEach.call(box.children, function (el) { sentIndexAdd(rows, el); });
      } else if (entry.observer) {
        sentIndexApplyRecords(box, entry.rows, entry.observer.takeRecords());
      } else {
        entry.rows.forEach(function (_, el) { sentIndexRemove(entry.rows, el); });
        Array.prototype.forEach.call(box.children, function (el) { sentIndexAdd(entry.rows, el); });
      }
    });
  }
  function applySent(force) {
    var scope = arguments[1];
    var b = region("board");
    if (!b) return;
    function appendMark(item, head, rec) {
      var state = rec.state, m = doc.createElement("span");
      item.classList.add(state === "held" ? "sent-held" : "sent-sent");
      m.className = "sentmark " + state;
      m.textContent = state + " · " + (rec.answer || "note");
      m.title = wsT(state === "held" ? "js.sent.held.title" : "js.sent.sent.title") + (rec.note ? ": " + rec.note : "");
      var idEl = head.querySelector(".id");
      head.insertBefore(m, idEl ? idEl.nextSibling : head.firstChild);
    }
    var index;
    if (typeof sentIndexRefresh === "function") {
      if (!scope) sentIndexRefresh();
      index = sentIndex;
    } else {
      index = new Map();
      q(".sentdata i[data-id]").forEach(function (n) {
        var id = n.getAttribute("data-id");
        if (!id) return;
        var list = index.get(id);
        if (!list) { list = []; index.set(id, list); }
        list.push({ state: n.getAttribute("data-state") || "sent", answer: n.getAttribute("data-answer") || "", note: n.getAttribute("data-note") || "" });
      });
    }
    if (scope && scope.querySelectorAll) {
      var touched = Object.create(null), touchedList = [];
      function noteTouched(el) {
        var id = el && el.getAttribute && el.getAttribute("data-id");
        if (id && !touched[id]) { touched[id] = el; touchedList.push(id); }
      }
      q(".sentmark", scope).forEach(function (m) { if (m.parentNode) m.parentNode.removeChild(m); });
      q(".sent-sent, .sent-held", scope).forEach(function (el) { noteTouched(el); el.classList.remove("sent-sent", "sent-held"); });
      if (!index.size) {
        if (touchedList.length && typeof syncWbUpdateItems === "function") {
          var clearHints = Object.create(null);
          touchedList.forEach(function (k) { clearHints[k] = { openEl: touched[k], skipVirtual: true }; });
          syncWbUpdateItems(touchedList, clearHints);
        }
        return;
      }
      var scopedItems = new Map();
      q(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]", scope).forEach(function (item) {
        var id = item.getAttribute("data-id");
        if (id && !scopedItems.has(id)) scopedItems.set(id, item);
      });
      if (!scopedItems.size) return;
      scopedItems.forEach(function (item, id) {
        var recs = index.get(id);
        if (!recs || !recs.length) return;
        var head = item.querySelector(".head, .stext");
        if (!head) return;
        noteTouched(item);
        for (var r = 0; r < recs.length; r++) appendMark(item, head, recs[r]);
      });
      if (touchedList.length && typeof syncWbUpdateItems === "function") {
        var scopedHints = Object.create(null);
        touchedList.forEach(function (k) { scopedHints[k] = { openEl: touched[k], skipVirtual: true }; });
        syncWbUpdateItems(touchedList, scopedHints);
      }
      return;
    }
    var sigParts = [];
    index.forEach(function (recs, id) {
      for (var r = 0; r < recs.length; r++) {
        sigParts.push([id, recs[r].state, recs[r].answer, recs[r].note].join("\u0001"));
      }
    });
    var sig = sigParts.join("\u0002");
    if (!force && sig === sentSig) return;
    sentSig = sig;
    var prevSent = Object.create(null);
    boardQ(".sentmark").forEach(function (m) { m.parentNode.removeChild(m); });
    boardQ(".sent-sent, .sent-held").forEach(function (el) {
      var eid = el.getAttribute("data-id");
      if (eid) prevSent[eid] = true;
      el.classList.remove("sent-sent", "sent-held");
    });
    // One pass over the board finds every item; the first match per ID wins.
    var items = new Map();
    if (index.size || Object.keys(prevSent).length) boardQ(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]").forEach(function (item) {
      var id = item.getAttribute("data-id");
      if (id && !items.has(id)) items.set(id, item);
    });
    var changedSent = [], sentHints = Object.create(null);
    index.forEach(function (recs, id) {
      var item = items.get(id), head = item && item.querySelector(".head, .stext");
      if (!head) return;
      delete prevSent[id];
      changedSent.push(id);
      sentHints[id] = { openEl: item, skipVirtual: true };
      for (var r = 0; r < recs.length; r++) appendMark(item, head, recs[r]);
    });
    Object.keys(prevSent).forEach(function (id) {
      changedSent.push(id);
      sentHints[id] = { openEl: items.get(id) || null, skipVirtual: true };
    });
    if (changedSent.length && typeof syncWbUpdateItems === "function") syncWbUpdateItems(changedSent, sentHints);
  }
  if (typeof onSessionReset === "function") onSessionReset(function () {
    interrupting = false;
    interruptedTurn = badgeTurn = "";
    if (interruptHold) interruptHold.cancel();
    steeringAll = false;
    sentSig = null;
    if (ibadge) { ibadge.hidden = true; ibadge.disabled = false; if (ibadge.classList) ibadge.classList.remove("busy"); }
    if (bgbadge) {
      bgbadge.hidden = !liveMode;
      if (bgbadge.classList) { bgbadge.classList.add("idle"); bgbadge.classList.remove("has-exec", "active"); }
      var bgResetLabel = wsTn("js.bgtasks", 0), bgResetText = bgbadge.querySelector(".blabel");
      if (bgResetText) bgResetText.textContent = "0";
      bgbadge.setAttribute("aria-label", bgResetLabel);
      bgbadge.title = bgResetLabel;
    }
    if (monbadge) monbadge.hidden = true;
    if (steerAllBtn) { steerAllBtn.hidden = true; steerAllBtn.disabled = false; }
    if (sbadge && !sbadge.hidden) subBadge(sbadge, null, !!agpop, !!agpop);
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    if (interruptHold) interruptHold.cancel();
    if (typeof mode !== "undefined") liveMode = mode === "live";
  });
