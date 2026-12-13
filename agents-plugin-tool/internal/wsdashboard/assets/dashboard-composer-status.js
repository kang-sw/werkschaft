// Composer interrupt, agent, and task status controls.
  // --- interrupt badge ---------------------------------------------------------
  // The badge on the border between the conversation and the composer shows
  // while the session has a live adapter and its lead works on a turn (the
  // convlive region's data-phase). One click stops the turn and takes every
  // held message back into the composer. It then stays disabled until that
  // turn ends, so a second click cannot cut the next turn: until the phase
  // leaves the working set or the region's data-turn (the server's
  // turn-start stamp) changes from the one seen at the click. The stamp is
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
    if (!on || leadTurn() !== interruptedTurn) interrupting = false;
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
  var agRO = typeof ResizeObserver === "function" ? new ResizeObserver(agObserved) : null;
  var agWatched = [], agBox, agDone = "";
  // agObserved re-measures only for a size the current mode depends on: the
  // compact HUD's canvas and scroller, the full popover, or the column.
  function agObserved(entries) {
    if (!agisland) return;
    var mode = agisland.getAttribute("data-mode");
    if (mode === "loading") return;
    // The full panel sizes itself in CSS (agFullBox), so nothing it observes
    // needs a measure.
    if (mode === "full") return;
    var hit = entries.some(function (e) {
      var t = e.target;
      return t === $("convo") || mode === "compact";
    });
    if (!hit) return;
    agDone = ""; agBox = undefined;
    agMeasure();
  }
  function agWatch() {
    if (!agRO) return;
    [agcompact && agcompact.querySelector && agcompact.querySelector(".hud-canvas"),
      agcompact && agcompact.querySelector && agcompact.querySelector(".hud-tree-scroll"), $("convo")].forEach(function (el) {
      if (el && agWatched.indexOf(el) < 0) { agWatched.push(el); agRO.observe(el); }
    });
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
        wsReadPhase(function () {
          agBootQueued = false;
          agMeasure(true);
          wsWritePhase(function () {
            // Let the destination box render with transitions disabled. The
            // first rAF may still run before initial boot's first paint.
            sessionRaf(function () { sessionRaf(agRestoreTransition); });
          });
        });
      }
      return;
    }
    if (!agRO) { agMeasure(); return; }
    agWatch();
    if (mode === "compact") {
      // The cache is empty on entering the mode (the observer ignored the
      // canvas meanwhile); a zero box is a hidden island, which the observer
      // reports again once it shows. Clear agDone so re-opening full/idle
      // re-measures instead of keeping compact's dimensions.
      agDone = "";
      if (agBox) agApplyCompact(agBox); else agMeasure();
      return;
    }
    agBox = undefined;
    if (agSig(mode) !== agDone) agMeasure();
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
  // agMeasure reads the island's sizes in one pass, before any write, and
  // applies them. It forces layout, so it runs from the observer callback
  // (clean layout) or, without a ResizeObserver, from every update.
  var agBootQueued = false, agBootTransition = null;
  function agRestoreTransition() {
    if (agBootTransition === null) return;
    if (agisland) agisland.style.transition = agBootTransition;
    agBootTransition = null;
  }
  function agMeasure(phased) {
    if (!agisland || agisland.hidden) return;
    var mode = agisland.getAttribute("data-mode");
    if (mode === "loading" || mode === "full") return;
    var view = mode === "compact" ? agcompact : agidle;
    if (agisland.getClientRects && !agisland.getClientRects().length) {
      if (mode === "compact") agBox = { hidden: true }; else agDone = agSig(mode);
      return;
    }
    if (mode === "compact" && view) {
      // Measure intrinsic rest size from .hud-canvas + .hud-tree-scroll padding
      // without mutating agisland/agcompact styles or interrupting hover.
      var scroll = view.querySelector ? view.querySelector(".hud-tree-scroll") : null;
      var canvas = view.querySelector ? view.querySelector(".hud-canvas") : null;
      var cs = scroll && typeof getComputedStyle === "function" ? getComputedStyle(scroll) : null;
      var cRect = canvas && canvas.getBoundingClientRect ? canvas.getBoundingClientRect() : null;
      var convo = $("convo");
      agBox = {
        padX: cs ? (parseFloat(cs.paddingLeft) || 0) + (parseFloat(cs.paddingRight) || 0) : (scroll ? 16 : 0),
        padY: cs ? (parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0) : (scroll ? 12 : 0),
        cw: canvas ? (cRect && cRect.width ? Math.ceil(cRect.width) : canvas.offsetWidth) : view.offsetWidth,
        ch: canvas ? (cRect && cRect.height ? Math.ceil(cRect.height) : canvas.offsetHeight) : view.offsetHeight,
        availW: convo && convo.getBoundingClientRect ? Math.floor(convo.getBoundingClientRect().width) - 16 : 0,
        sbH: scroll ? Math.max(0, (scroll.offsetHeight || 0) - (scroll.clientHeight || 0)) : 0
      };
      if (phased) { var measured = agBox; wsWritePhase(function () { agApplyCompact(measured); }); }
      else agApplyCompact(agBox);
      return;
    }
    // Measure at the destination width without painting the temporary auto
    // height. Restore the current interpolated box before setting pixel targets,
    // so both dimensions can transition even during a streaming update.
    agDone = agSig(mode);
    if (phased) {
      var finalWidth = Math.min(agisland.offsetWidth, view.offsetWidth);
      var finalHeight = view.offsetHeight;
      wsWritePhase(function () {
        agisland.style.width = finalWidth + "px";
        agisland.style.height = finalHeight + "px";
      });
      return;
    }
    var box = agisland.getBoundingClientRect(), transition = agisland.style.transition;
    agisland.style.transition = "none";
    agisland.style.width = "100%";
    agisland.style.height = "auto";
    var width = Math.min(agisland.offsetWidth, view.offsetWidth);
    var height = view.offsetHeight;
    agisland.style.width = box.width + "px";
    agisland.style.height = box.height + "px";
    void agisland.offsetWidth;
    agisland.style.transition = transition;
    agisland.style.width = width + "px";
    agisland.style.height = height + "px";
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
    agBootQueued = false;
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
    // opens or closes every running card. The stop (.aclose) is
    // dashboard-hud.js's.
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
      if (agpop.hidden || agPinned() || (agisland || agpop).contains(e.target) || sbadge.contains(e.target)) return;
      agOpen(false);
    }, true);
    window.addEventListener("resize", function () { agDone = ""; agBox = undefined; agSize(); });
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
    interruptedTurn = leadTurn();
    syncBadge();
    var originRow = rid, originLive = sessionCurrent(), originals = cancelOriginals(rid);
    post("/s/" + originRow + "/interrupt", {}, trackCancelResponse(function (ok, res) {
      try {
        if (!ok) { interrupting = false; syncBadge(); noteWarn(wsT("js.interrupt.fail", res)); return; }
        var list = res.held || [];
        if (!originLive() || !cancelRestoreBooted || list.some(hasWindowCapture)) {
          queueCancelRestoreList(originRow, list.map(function (item) { return { id: item.id, payload: item }; }), originals);
          if (originLive()) noteOk(wsT("js.interrupt.restored"));
          return;
        }
        if (!list.length) { noteOk(wsT("js.interrupt.ok")); return; }
        restoreHeld(list);
        noteOk(wsT("js.interrupt.restored"));
        ctext.focus();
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
    btn.disabled = true;
    var id = btn.getAttribute("data-steer");
    post("steer", { id: id }, function (ok, res) {
      if (!ok) { btn.disabled = false; noteWarn(wsT("js.steer.fail", res)); return; }
      outboxAdoptSteered(id, res && res.id);
    });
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
    var count = liveMode && doc.querySelectorAll ? doc.querySelectorAll("#r-convlive [data-steer]").length : 0;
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
    if (steerAllLive) new MutationObserver(function () { syncSteerAll(); }).observe(steerAllLive, { childList: true, subtree: true });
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
    var changedSent = [], sentHints = Object.create(null);
    index.forEach(function (recs, id) {
      var item = boardItem(id), head = item && item.querySelector(".head, .stext");
      if (!head) return;
      delete prevSent[id];
      changedSent.push(id);
      sentHints[id] = { openEl: item, skipVirtual: true };
      for (var r = 0; r < recs.length; r++) appendMark(item, head, recs[r]);
    });
    Object.keys(prevSent).forEach(function (id) {
      changedSent.push(id);
      sentHints[id] = { openEl: boardItem(id), skipVirtual: true };
    });
    if (changedSent.length && typeof syncWbUpdateItems === "function") syncWbUpdateItems(changedSent, sentHints);
  }
  if (typeof onSessionReset === "function") onSessionReset(function () {
    interrupting = false;
    interruptedTurn = "";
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
    if (typeof mode !== "undefined") liveMode = mode === "live";
  });

  // --- scheduled jobs (ws/cron) capsule --------------------------------------------
  // #cronbadge sits in .sbwrap just left of #ucmdbadge on hosted lead sessions:
  // a clock and the job count, dimmed at zero. It opens #cronpop, the job list
  // (GET /s/<rid>/cron), where a 1.5s hold cancels a job
  // (POST /s/<rid>/cron/<id>/delete). The stream's `cron` event re-reads it.
  // capT reads a catalog string and falls back to Korean or English while the
  // running daemon's catalog does not know the key yet.
  function capKo() { return /^ko/i.test((doc.documentElement && doc.documentElement.lang) || ""); }
  function capT(key, ko, en, arg) {
    var s = typeof wsT === "function" ? (arg === undefined ? wsT(key) : wsT(key, arg)) : key;
    if (typeof s === "string" && s && s !== key) return s;
    var t = capKo() ? ko : en;
    return arg === undefined ? t : t.split("{0}").join(String(arg));
  }
  var CAP_CLOCK = [["circle", Object.assign({ cx: "8", cy: "9", r: "5.25" }, CAP_LINE)], capLine("M8 6.5V9l1.75 1.25"), capLine("M2.25 3.75 4.25 2M13.75 3.75 11.75 2")];
  var CAP_X = [capLine("M4.5 4.5l7 7M11.5 4.5l-7 7")];
  var cronOn = false, cronJobs = [], cronRev = "", cronGen = 0, cronFetching = false, cronDirty = false, cronLoaded = false;
  var cronBadge = null, cronCnt = null, cronPop = null, cronHdN = null, cronListEl = null, cronEmpty = null, cronErr = null, cronFoot = null;
  var cronIsOpen = false, cronHold = null, cronTickT = 0, cronEtas = [];
  var cronExpanded = Object.create(null), cronBusy = Object.create(null);
  function cronEnabled() {
    return !!(typeof composer !== "undefined" && composer && composer.getAttribute && composer.getAttribute("data-cexec") === "1" && rid && window.fetch);
  }
  function cronTime(v) {
    if (typeof v === "number" && v > 0) return v < 1e12 ? v * 1000 : v;
    if (typeof v === "string" && v) { var t = Date.parse(v); return t === t ? t : 0; }
    return 0;
  }
  function cronPad(n) { return n < 10 ? "0" + n : String(n); }
  function cronClock(t) {
    var d = new Date(t), now = new Date(), hm = cronPad(d.getHours()) + ":" + cronPad(d.getMinutes());
    return d.toDateString() === now.toDateString() ? hm : (d.getMonth() + 1) + "/" + d.getDate() + " " + hm;
  }
  function cronDur(ms) {
    var s = Math.max(0, Math.round(ms / 1000)), ko = capKo();
    if (s < 60) return s + (ko ? "초" : "s");
    var m = Math.floor(s / 60);
    if (m < 60) return m + (ko ? "분" : "m");
    var h = Math.floor(m / 60), d = Math.floor(h / 24);
    if (d > 0) return d + (ko ? "일 " : "d ") + (h % 24) + (ko ? "시간" : "h");
    return h + (ko ? "시간 " : "h ") + (m % 60) + (ko ? "분" : "m");
  }
  function cronNext(j) { return cronTime(j.next_at) || cronTime(j.at); }
  function cronEta(j, now) {
    var t = cronNext(j);
    if (!t) return "";
    var ms = t - now;
    return ms <= 0 ? capT("js.cron.due", "곧 실행", "due now") : capT("js.cron.in", "{0} 후", "in {0}", cronDur(ms));
  }
  function cronSched(j) {
    if (j.once) {
      var at = cronTime(j.at) || cronTime(j.next_at);
      return capT("js.cron.once", "1회", "once") + (at ? " · " + cronClock(at) : "");
    }
    return String(j.expr || "") + (j.tz ? " · " + j.tz : "");
  }
  function cronEl(tag, cls, text) {
    var n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function cronEnsureUI() {
    if (cronBadge || !cronOn) return;
    var wrap = (composer.parentNode && composer.parentNode.querySelector(".cbadges .sbwrap")) || composer.querySelector(".cbadges .sbwrap");
    if (!wrap) return;
    cronBadge = cronEl("button", "cronbadge idle");
    cronBadge.type = "button";
    cronBadge.id = "cronbadge";
    cronBadge.setAttribute("aria-haspopup", "dialog");
    cronBadge.setAttribute("aria-expanded", "false");
    cronBadge.setAttribute("aria-controls", "cronpop");
    var ico = capSvg("cron-clock", CAP_CLOCK);
    if (ico) cronBadge.appendChild(ico);
    cronCnt = cronBadge.appendChild(cronEl("span", "blabel", "0"));
    // Left of the user-command pill, which stays rightmost whichever mounts first.
    var u = $("ucmdbadge");
    wrap.insertBefore(cronBadge, u && u.parentNode === wrap ? u : null);
    cronBadge.addEventListener("click", function () { cronSetOpen(!cronIsOpen); });

    cronPop = cronEl("div", "cronpop");
    cronPop.id = "cronpop";
    cronPop.setAttribute("role", "dialog");
    cronPop.setAttribute("aria-label", capT("js.cron.title", "예약 작업", "Scheduled jobs"));
    cronPop.hidden = true;
    var hd = cronPop.appendChild(cronEl("div", "cronp-hd"));
    var title = hd.appendChild(cronEl("span", "cronp-title"));
    var tico = capSvg("cron-clock", CAP_CLOCK);
    if (tico) title.appendChild(tico);
    title.appendChild(cronEl("span", "", capT("js.cron.title", "예약 작업", "Scheduled jobs")));
    cronHdN = hd.appendChild(cronEl("span", "cronp-n", "0"));
    cronListEl = cronPop.appendChild(cronEl("ul", "cronp-list"));
    cronEmpty = cronPop.appendChild(cronEl("div", "cronp-empty", capT("js.cron.empty", "예약된 작업이 없습니다", "No scheduled jobs")));
    cronEmpty.hidden = true;
    cronErr = cronPop.appendChild(cronEl("div", "cronp-err"));
    cronErr.setAttribute("role", "status");
    cronErr.hidden = true;
    cronFoot = cronPop.appendChild(cronEl("div", "cronp-foot"));
    cronFoot.hidden = true;
    composer.appendChild(cronPop);

    cronListEl.addEventListener("click", function (ev) {
      var p = ev.target && ev.target.closest ? ev.target.closest(".cronp-prompt") : null;
      if (p) cronTogglePrompt(p);
    });
    cronListEl.addEventListener("keydown", function (ev) {
      var p = ev.target && ev.target.closest ? ev.target.closest(".cronp-prompt") : null;
      if (p && (ev.key === "Enter" || ev.key === " ")) { ev.preventDefault(); cronTogglePrompt(p); }
    });
    if (window.WsHoldConfirm && typeof window.WsHoldConfirm.delegate === "function") {
      cronHold = window.WsHoldConfirm.delegate(cronListEl, ".cronp-del", {
        duration: 1500,
        mode: "radial",
        canStart: function (el) { return !el.disabled && cronIsOpen; },
        onConfirm: function (el) { cronDelete(el.getAttribute("data-cron-id")); }
      });
    }
    doc.addEventListener("mousedown", function (ev) {
      if (!cronIsOpen || (window.WsHoldConfirm && window.WsHoldConfirm.isHolding())) return;
      if (cronPop.contains(ev.target) || cronBadge.contains(ev.target)) return;
      cronSetOpen(false);
    });
    doc.addEventListener("keydown", function (ev) {
      if (!cronIsOpen || ev.key !== "Escape" || ev.isComposing) return;
      ev.preventDefault();
      ev.stopPropagation();
      cronSetOpen(false);
      cronBadge.focus();
    });
    if (typeof xhRo !== "undefined" && xhRo) xhRo.observe(cronBadge);
  }
  function cronTogglePrompt(p) {
    var id = p.getAttribute("data-cron-id"), open = !cronExpanded[id];
    if (open) cronExpanded[id] = true; else delete cronExpanded[id];
    p.classList.toggle("open", open);
    p.setAttribute("aria-expanded", open ? "true" : "false");
  }
  function cronSetOpen(open) {
    if (!cronPop || open === cronIsOpen) return;
    cronIsOpen = open;
    cronPop.hidden = !open;
    cronBadge.setAttribute("aria-expanded", open ? "true" : "false");
    cronBadge.classList.toggle("idle", !open && cronJobs.length === 0);
    clearInterval(cronTickT);
    cronTickT = 0;
    if (open) {
      if (!cronLoaded && !cronFetching) cronFetch();
      cronRenderPop();
      cronTickT = setInterval(function () { if (!doc.hidden) cronTick(); }, 1000);
    } else {
      if (cronHold) cronHold.cancel();
      cronErr.hidden = true;
    }
  }
  function cronRender() {
    if (!cronOn) { if (cronBadge) { cronSetOpen(false); cronBadge.hidden = true; } return; }
    cronEnsureUI();
    if (!cronBadge) return;
    var n = cronJobs.length, count = String(n), wide = cronCnt.textContent.length !== count.length;
    cronBadge.hidden = false;
    cronBadge.classList.toggle("idle", n === 0 && !cronIsOpen);
    cronBadge.classList.toggle("active", n > 0);
    if (cronCnt.textContent !== count) cronCnt.textContent = count;
    var label = capT("js.cron.badge", "예약 작업 {0}개", "{0} scheduled jobs", count);
    if (cronMock) label += " · " + (capKo() ? "임시 목 데이터 (BE 연결 전)" : "Temporary mock data (backend not connected)");
    if (cronBadge.getAttribute("aria-label") !== label) { cronBadge.setAttribute("aria-label", label); cronBadge.title = label; }
    if (wide && typeof xhLayout === "function") xhLayout();
    if (cronIsOpen) cronRenderPop();
  }
  function cronRenderPop() {
    var now = Date.now(), jobs = cronJobs.slice().sort(function (a, b) { return (cronNext(a) || Infinity) - (cronNext(b) || Infinity); });
    if (cronHold) cronHold.cancel();
    cronHdN.textContent = String(jobs.length);
    cronListEl.textContent = "";
    cronEtas = [];
    jobs.forEach(function (j) {
      var li = cronListEl.appendChild(cronEl("li", "cronp-row"));
      li.setAttribute("data-cron-id", j.id);
      var main = li.appendChild(cronEl("div", "cronp-main"));
      var top = main.appendChild(cronEl("div", "cronp-top"));
      var name = top.appendChild(cronEl("span", "cronp-name", j.name || j.id));
      name.title = j.name || j.id;
      top.appendChild(cronEl("span", "cronp-sched" + (j.once ? " cronp-once" : ""), cronSched(j)));
      if (j.pending) top.appendChild(cronEl("span", "cronp-flag cronp-pend", capT("js.cron.pending", "대기 중", "pending")));
      if (j.dropped > 0) top.appendChild(cronEl("span", "cronp-flag cronp-drop", capT("js.cron.dropped", "누락 {0}", "{0} dropped", String(j.dropped))));
      var when = main.appendChild(cronEl("div", "cronp-when"));
      var next = cronNext(j), eta = when.appendChild(cronEl("span", "cronp-eta", cronEta(j, now)));
      cronEtas.push({ el: eta, job: j });
      if (next) when.appendChild(cronEl("span", "cronp-at", cronClock(next)));
      var last = cronTime(j.last_at);
      if (last) when.appendChild(cronEl("span", "cronp-last", capT("js.cron.last", "마지막 {0}", "last {0}", cronClock(last))));
      if (j.prompt) {
        var p = main.appendChild(cronEl("div", "cronp-prompt" + (cronExpanded[j.id] ? " open" : ""), j.prompt));
        p.setAttribute("role", "button");
        p.setAttribute("tabindex", "0");
        p.setAttribute("data-cron-id", j.id);
        p.setAttribute("aria-expanded", cronExpanded[j.id] ? "true" : "false");
        p.title = capT("js.cron.prompt.toggle", "클릭해 전체 프롬프트 보기", "Click to show the full prompt");
      }
      var del = li.appendChild(cronEl("button", "cronp-del"));
      del.type = "button";
      del.setAttribute("data-cron-id", j.id);
      del.disabled = !!cronBusy[j.id];
      var dl = capT("js.cron.delete", "길게 눌러 예약 취소: {0}", "Hold to cancel: {0}", j.name || j.id);
      del.setAttribute("aria-label", dl);
      del.title = dl;
      var x = capSvg("cron-x", CAP_X);
      if (x) del.appendChild(x);
    });
    cronEmpty.hidden = jobs.length > 0;
    cronListEl.hidden = jobs.length === 0;
    cronFootRender();
  }
  function cronTick() {
    var now = Date.now();
    cronEtas.forEach(function (e) {
      var t = cronEta(e.job, now);
      if (e.el.textContent !== t) e.el.textContent = t;
    });
  }
  function cronShowErr(msg) {
    if (!cronErr) return;
    cronErr.textContent = msg;
    cronErr.hidden = !msg;
  }
  function cronFetch() {
    if (!cronOn || cronFetching) return;
    if (typeof sessionAuxiliaryReady === "function" && !sessionAuxiliaryReady("cron", cronFetch, cronIsOpen)) return;
    cronFetching = true;
    cronDirty = false;
    var gen = cronGen;
    fetch("/s/" + rid + "/cron", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (r.status === 404) return { missing: true };
      if (r.status === 401 || r.status === 403) return { denied: true };
      if (!r.ok) return null;
      return r.json();
    }).catch(function () { return null; }).then(function (body) {
      if (gen !== cronGen) return;
      cronFetching = false;
      if (body && body.missing) {
        cronMockLoad();
        cronLoaded = true;
      } else if (body && body.denied) {
        cronOn = false;
      } else if (body && Array.isArray(body.jobs)) {
        cronMock = false;
        cronJobs = body.jobs.filter(function (j) { return j && typeof j.id === "string" && j.id; });
        cronRev = typeof body.rev === "string" ? body.rev : "";
        cronLoaded = true;
      }
      cronRender();
      if (cronDirty) cronFetch();
    });
  }
  function cronRefresh() {
    if (cronFetching) cronDirty = true;
    else cronFetch();
  }
  // cronWake is the stream's `cron` event (dashboard-stream.js).
  function cronWake(rev) {
    if (!cronOn || (typeof rev === "string" && rev && rev === cronRev)) return;
    cronRefresh();
  }
  function cronDrop(id) {
    cronJobs = cronJobs.filter(function (j) { return j.id !== id; });
    delete cronExpanded[id];
  }
  function cronDelete(id) {
    if (!id || cronBusy[id]) return;
    if (cronMock) { cronDrop(id); cronRender(); return; }
    cronBusy[id] = true;
    cronShowErr("");
    if (cronIsOpen) cronRenderPop();
    var gen = cronGen;
    fetch("/s/" + rid + "/cron/" + encodeURIComponent(id) + "/delete", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: "{}"
    }).then(function (r) {
      if (!r.ok) return { failed: r.status };
      return r.json().catch(function () { return {}; });
    }).catch(function () { return { failed: 0 }; }).then(function (body) {
      if (gen !== cronGen) return;
      delete cronBusy[id];
      if (body && body.failed !== undefined) {
        cronShowErr(capT("js.cron.delete.failed", "예약을 취소하지 못했습니다", "Could not cancel the job") + (body.failed ? " (" + body.failed + ")" : ""));
        cronRender();
        return;
      }
      cronDrop(id);
      if (body && typeof body.rev === "string") cronRev = body.rev;
      cronRender();
      cronRefresh();
    });
  }

  // ===== TEMPORARY MOCK: remove once the daemon serves /s/<rid>/cron ===========
  // A daemon without the cron routes answers 404. Until the backend lands, the
  // live preview fills the capsule with three in-memory jobs: cancelling one
  // removes it, and the popover footer marks the data as a mock and offers
  // "show 0" / "restore" so the idle and active states can both be reviewed.
  // Nothing here reaches the server.
  var cronMock = false;
  function cronMockJobs() {
    var now = Date.now(), min = 60000, iso = function (t) { return new Date(t).toISOString(); };
    return [
      { id: "mock-review", name: "리뷰 워터마크 점검", expr: "*/30 * * * *", tz: "Asia/Seoul", once: false,
        next_at: iso(now + 14 * min), last_at: iso(now - 16 * min), created_at: iso(now - 3 * 60 * min),
        prompt: "review.marker로 리뷰 워터마크를 확인하고, 새 커밋이 쌓였으면 lite 리뷰 스윕을 시작해 결과를 요약해 주세요.", pending: false, dropped: 0 },
      { id: "mock-build", name: "빌드 완료 후 결과 확인", once: true, at: iso(now + 8 * min), next_at: iso(now + 8 * min),
        created_at: iso(now - 2 * min), prompt: "exec 작업 목록에서 방금 시작한 빌드가 끝났는지 확인하고, 실패했다면 마지막 에러 로그와 원인을 정리해 주세요.", pending: false, dropped: 0 },
      { id: "mock-nightly", name: "야간 테스트 상태 폴링", expr: "0 * * * *", tz: "Asia/Seoul", once: false,
        next_at: iso(now + 26 * min), last_at: iso(now - 34 * min), created_at: iso(now - 26 * 60 * min),
        prompt: "야간 통합 테스트 잡 상태를 확인하고, 실패한 패키지가 있으면 티켓 후보로 목록을 남겨 주세요.", pending: true, dropped: 1 }
    ];
  }
  function cronMockLoad() {
    // A re-read keeps in-memory edits; only the first 404 seeds the jobs.
    if (!cronMock) { cronMock = true; cronJobs = cronMockJobs(); }
    cronRev = "";
  }
  function cronMockFoot(foot) {
    foot.appendChild(cronEl("span", "cronp-mock", (capKo() ? "임시 목 데이터 (BE 연결 전)" : "Temporary mock data (backend not connected)")));
    var acts = foot.appendChild(cronEl("span", "cronp-mock-acts"));
    var zero = acts.appendChild(cronEl("button", "cronp-mock-btn", (capKo() ? "0건 보기" : "Show 0")));
    zero.type = "button";
    zero.addEventListener("click", function () { cronJobs = []; cronExpanded = Object.create(null); cronRender(); });
    var back = acts.appendChild(cronEl("button", "cronp-mock-btn", (capKo() ? "복원" : "Restore")));
    back.type = "button";
    back.addEventListener("click", function () { cronJobs = cronMockJobs(); cronRender(); });
  }
  // ===== END TEMPORARY MOCK ===================================================

  function cronFootRender() {
    if (!cronFoot) return;
    var want = cronMock;
    if (cronFoot.hidden === !want && (!want || cronFoot.firstChild)) return;
    cronFoot.textContent = "";
    if (want) cronMockFoot(cronFoot);
    cronFoot.hidden = !want;
  }
  cronOn = cronEnabled();
  cronRender();
  cronFetch();
  if (typeof onSessionReset === "function") onSessionReset(function () {
    cronGen++;
    cronFetching = false;
    cronDirty = false;
    cronLoaded = false;
    cronJobs = [];
    cronRev = "";
    cronMock = false;
    cronExpanded = Object.create(null);
    cronBusy = Object.create(null);
    cronSetOpen(false);
    cronShowErr("");
    cronFootRender();
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    cronOn = cronEnabled();
    cronRender();
    cronFetch();
  });
