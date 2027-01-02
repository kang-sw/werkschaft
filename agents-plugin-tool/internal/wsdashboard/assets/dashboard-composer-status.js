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
            sessionRaf(function () { sessionRaf(agRestoreTransition, "agRestoreTransition"); }, "agRestoreTransition:outer");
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
