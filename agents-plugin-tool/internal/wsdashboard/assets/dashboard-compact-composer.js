// WsCompactComposer: the one compact chat composer (Variant A v3) that the
// Companion Messenger panel and the Tracker support chat both build. It owns
// the markup, the responsive toolbar (Mic > Harness > LTR suffix-ellipsis Model
// > progressive Effort), the context ring, the seam-straddling badge rail and
// the optional [Ag][+N] hierarchy overlay; the host owns what the controls do
// (send, pick, voice) through callbacks. Pure helpers are exported for tests.
//
// Performance contract (ai-docs/manuals/performance.md): no idle timers or
// frames. A refit is one rAF-coalesced pass (a ResizeObserver on the card plus
// explicit state changes feed it), writes text only when it changed, and costs
// a single forced layout; text is measured on a canvas, never by repeated
// layout probes. Nothing here touches storage.
(function (global) {
  "use strict";

  var RING_R = 8.5;
  var RING_C = 2 * Math.PI * RING_R;
  var SVGNS = "http://www.w3.org/2000/svg";
  var TIER_WIDE = 400, TIER_MEDIUM = 345;
  var EFFORT = {
    medium: { low: "lo", medium: "med", high: "hi", xhigh: "xh", max: "max" },
    narrow: { low: "L", medium: "M", high: "H", xhigh: "XH", max: "MX" }
  };
  var ICONS = {
    send: [["path", { d: "M2.5 8L13.5 2.8 10.6 13.4 7.6 9.1z" }], ["path", { d: "M7.6 9.1l5.9-6.3" }]],
    mic: [["rect", { x: "5.6", y: "2.2", width: "4.8", height: "7.4", rx: "2.4" }], ["path", { d: "M3.4 7.6a4.6 4.6 0 0 0 9.2 0M8 12.2v2M5.8 14.2h4.4" }]],
    agents: [["rect", { x: "3", y: "5.6", width: "10", height: "7.4", rx: "2" }], ["path", { d: "M8 5.6V3.4M1.6 8.6v2M14.4 8.6v2M6.2 11h3.6" }],
      ["circle", { cx: "8", cy: "2.6", r: "0.8" }], ["circle", { cx: "6", cy: "8.6", r: "0.7" }], ["circle", { cx: "10", cy: "8.6", r: "0.7" }]]
  };

  // Pointer dual-action shared by session and standalone composer Send buttons. Keyboard
  // activation remains the button's native click path; a primary pointer press
  // starts the visual whenever Send is clickable, including idle sessions.
  function attachComposerSendHold(button, opts) {
    opts = opts || {};
    var duration = Number(opts.duration) > 0 ? Number(opts.duration) : 750;
    var ownerDocument = opts.document || button.ownerDocument || (typeof document !== "undefined" ? document : null);
    var ownerWindow = opts.window || (ownerDocument && ownerDocument.defaultView) || (typeof window !== "undefined" ? window : null);
    var timer = null, hold = null, gesture = null, clickGuard = null, disabledObserver = null;
    function clearTimer() { if (timer !== null) { clearTimeout(timer); timer = null; } }
    function clearClickGuard() {
      if (!clickGuard) return;
      if (clickGuard.raf !== null && ownerWindow && typeof ownerWindow.cancelAnimationFrame === "function") ownerWindow.cancelAnimationFrame(clickGuard.raf);
      if (clickGuard.timeout !== null) clearTimeout(clickGuard.timeout);
      clickGuard = null;
    }
    function armClickGuard(pointerId) {
      clearClickGuard();
      var guard = { pointerId: pointerId, raf: null, timeout: null };
      var clear = function () { if (clickGuard === guard) clearClickGuard(); };
      clickGuard = guard;
      if (ownerWindow && typeof ownerWindow.requestAnimationFrame === "function") guard.raf = ownerWindow.requestAnimationFrame(clear);
      else guard.timeout = setTimeout(clear, 0);
    }
    function watchDisabled() {
      if (disabledObserver || typeof MutationObserver === "undefined") return;
      disabledObserver = new MutationObserver(function (records) {
        if (button.disabled || records.some(function (record) { return record.attributeName === "disabled"; })) cancel(true);
      });
      disabledObserver.observe(button, { attributes: true, attributeFilter: ["disabled"], attributeOldValue: true });
    }
    function disconnectDisabled() {
      if (!disabledObserver) return;
      disabledObserver.disconnect(); disabledObserver = null;
    }
    function resetVisuals() {
      clearTimer(); hold = null; disconnectDisabled();
      if (ownerDocument) ownerDocument.removeEventListener("pointermove", pointerMove);
      button.classList.remove("ws-csend-hold-active", "ws-csend-hold-armed");
      button.removeAttribute("data-ws-csend-hold");
    }
    function inside(event) {
      var rect = button.getBoundingClientRect();
      if (![event.clientX, event.clientY].every(function (n) { return typeof n === "number" && isFinite(n); })) return event.target === button || button.contains(event.target);
      return event.clientX >= rect.left && event.clientX <= rect.right && event.clientY >= rect.top && event.clientY <= rect.bottom;
    }
    function cancel(suppress) {
      if (suppress && gesture) gesture.cancelled = true;
      if (hold) resetVisuals();
    }
    function arm() {
      timer = null;
      if (!hold || button.disabled) { cancel(true); return; }
      hold.armed = true; button.classList.add("ws-csend-hold-armed"); button.setAttribute("data-ws-csend-hold", "armed");
    }
    function pointerDown(event) {
      var busy = opts.isBusy && opts.isBusy();
      if (event.button !== 0 || event.isPrimary === false || button.disabled || (busy && opts.sendWhileRunning === false)) return;
      clearClickGuard();
      gesture = { pointerId: event.pointerId, cancelled: false };
      hold = { pointerId: event.pointerId, armed: false };
      button.classList.add("ws-csend-hold-active"); button.setAttribute("data-ws-csend-hold", "progress");
      watchDisabled();
      if (ownerDocument) ownerDocument.addEventListener("pointermove", pointerMove);
      timer = setTimeout(arm, duration);
    }
    function pointerUp(event) {
      if (!gesture || (gesture.pointerId != null && event.pointerId != null && gesture.pointerId !== event.pointerId)) return;
      var activeHold = hold, armed = activeHold && activeHold.armed;
      var canSend = !!activeHold && !gesture.cancelled && inside(event) && !button.disabled;
      var pointerId = gesture.pointerId;
      resetVisuals(); armClickGuard(pointerId); gesture = null;
      if (!canSend) return;
      if (armed && opts.isBusy && opts.isBusy() && typeof opts.onSteer === "function") opts.onSteer();
      else if (typeof opts.onFollowUp === "function") opts.onFollowUp();
    }
    function pointerMove(event) {
      // Implicit touch/pen capture suppresses pointerleave while dragging.
      if (hold && event.pointerId === hold.pointerId && !inside(event)) cancel(true);
    }
    function pointerLeave() { cancel(true); }
    function pointerCancel(event) {
      if (!gesture || (gesture.pointerId != null && event.pointerId != null && gesture.pointerId !== event.pointerId)) return;
      cancel(true); gesture = null;
    }
    function blur() { cancel(true); }
    function click(event) {
      if (event.detail === 0 || event.pointerType === "" || !clickGuard) return;
      clearClickGuard(); event.preventDefault();
      if (event.stopImmediatePropagation) event.stopImmediatePropagation();
    }
    button.addEventListener("pointerdown", pointerDown);
    button.addEventListener("pointerleave", pointerLeave);
    button.addEventListener("click", click, true);
    if (ownerDocument) { ownerDocument.addEventListener("pointerup", pointerUp); ownerDocument.addEventListener("pointercancel", pointerCancel); }
    if (ownerWindow && ownerWindow.addEventListener) ownerWindow.addEventListener("blur", blur);
    return function detach() {
      resetVisuals(); gesture = null; clearClickGuard(); button.removeEventListener("pointerdown", pointerDown); button.removeEventListener("pointerleave", pointerLeave); button.removeEventListener("click", click, true);
      if (ownerDocument) { ownerDocument.removeEventListener("pointerup", pointerUp); ownerDocument.removeEventListener("pointercancel", pointerCancel); }
      if (ownerWindow && ownerWindow.removeEventListener) ownerWindow.removeEventListener("blur", blur);
    };
  }

  // --- pure helpers -------------------------------------------------------
  function compactTier(width) {
    var w = Number(width) || 0;
    return w >= TIER_WIDE ? "wide" : w >= TIER_MEDIUM ? "medium" : "narrow";
  }
  // effortLabel is the progressive effort word: the full word when wide, a
  // short word at medium width, a letter code when narrow.
  function effortLabel(effort, tier) {
    var e = String(effort == null ? "" : effort);
    if (!e || tier === "wide") return e;
    var map = EFFORT[tier === "medium" ? "medium" : "narrow"];
    return map[e] || (tier === "medium" ? e : e.slice(0, 2).toUpperCase());
  }
  // fitSuffix keeps the tail of full ("…claude-sonnet-4-6"): the longest
  // suffix for which fits(candidate) holds, binary searched.
  function fitSuffix(full, fits) {
    full = String(full == null ? "" : full);
    if (fits(full)) return full;
    var lo = 1, hi = full.length - 1, best = "…";
    while (lo <= hi) {
      var mid = (lo + hi) >> 1, cand = "…" + full.slice(-mid);
      if (fits(cand)) { best = cand; lo = mid + 1; } else hi = mid - 1;
    }
    return best;
  }
  // ringState maps a context percentage to the ring: tone ok/warn/fail (or
  // unknown for no number) and the stroke offset of the arc.
  function ringState(pct) {
    var n = Number(pct);
    if (pct == null || pct === "" || !isFinite(n)) return { pct: null, tone: "unknown", dash: RING_C, offset: RING_C };
    n = Math.min(100, Math.max(0, n));
    return { pct: Math.round(n), tone: n >= 80 ? "fail" : n >= 60 ? "warn" : "ok", dash: RING_C, offset: RING_C * (1 - n / 100) };
  }
  function tr(key, fallback) {
    var args = Array.prototype.slice.call(arguments, 2), s = key;
    if (typeof global.wsT === "function") {
      try { s = global.wsT.apply(null, [key].concat(args)); } catch (e) { s = key; }
    }
    if (!s || s === key) s = fallback;
    return String(s).replace(/\{(\d+)\}/g, function (m, i) { return args[Number(i)] != null ? String(args[Number(i)]) : m; });
  }

  // --- DOM helpers (basic APIs only) --------------------------------------
  function mk(doc, tag, cls, text) {
    var n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function btn(doc, cls, label) {
    var b = mk(doc, "button", cls);
    b.type = "button";
    if (label) { b.title = label; b.setAttribute("aria-label", label); }
    return b;
  }
  function icon(doc, name, size) {
    var s = doc.createElementNS(SVGNS, "svg");
    s.setAttribute("class", "i cc-i");
    s.setAttribute("viewBox", "0 0 16 16");
    s.setAttribute("fill", "none");
    s.setAttribute("stroke", "currentColor");
    s.setAttribute("stroke-width", "1.5");
    s.setAttribute("stroke-linecap", "round");
    s.setAttribute("stroke-linejoin", "round");
    s.setAttribute("aria-hidden", "true");
    if (size) { s.setAttribute("width", String(size)); s.setAttribute("height", String(size)); }
    (ICONS[name] || []).forEach(function (spec) {
      var p = doc.createElementNS(SVGNS, spec[0]);
      Object.keys(spec[1]).forEach(function (k) { p.setAttribute(k, spec[1][k]); });
      s.appendChild(p);
    });
    return s;
  }
  function setText(n, s) { if (n && n.textContent !== s) n.textContent = s; }

  // canvasMeasure builds the default text measurer from a canvas context.
  function canvasMeasure(doc) {
    var ctx = null;
    try { var c = doc.createElement("canvas"); ctx = c && c.getContext && c.getContext("2d"); } catch (e) { ctx = null; }
    return function (text, font) {
      if (!ctx) return String(text).length * 6.6;
      if (font && ctx.font !== font) ctx.font = font;
      return ctx.measureText(String(text)).width;
    };
  }

  // create builds one composer. o: { rootClass, wellClass, inputClass, sendClass,
  // placeholder, label, toolbar:{mic,harness,model,effort,ctx,stop,agents},
  // measure(text,font), raf(fn), onSend, onStop, onMic, onPick(kind), onCtx,
  // onAgents, isBusy(inst), onFollowUp(inst), onSteer(inst) }.
  function create(doc, o) {
    o = o || {};
    var tb = { mic: true, harness: true, model: true, effort: true, ctx: true, stop: false, agents: false };
    Object.keys(o.toolbar || {}).forEach(function (k) { tb[k] = !!o.toolbar[k]; });
    var win = doc.defaultView || global;
    var st = { harness: "", model: "", effort: "", pct: undefined, running: false, sub: 0, deep: 0, sending: false, w: -1, lastKey: "" };
    var inst = { state: st }, off = [], pending = false, disposed = false, ro = null;

    var el = inst.el = mk(doc, "div", "ccomp" + (o.rootClass ? " " + o.rootClass : ""));
    el.dataset.tier = "wide";

    // seam-straddling badge rail: out of flow, so idle costs 0px
    var badges = inst.badges = mk(doc, "div", "cbadges cc-badges");
    badges.hidden = true;
    var stop = inst.stopBtn = btn(doc, "ibadge cc-stop", tr("js.interrupt.title", "Interrupt"));
    stop.hidden = true;
    stop.append(mk(doc, "span", "istop"), mk(doc, "span", "ilabel", tr("js.interrupt", "Interrupt")));
    var sbw = mk(doc, "span", "sbwrap");
    var sub = inst.subBtn = btn(doc, "sbadge tnum cc-sub", tr("js.subagents.title", "Subagents"));
    sub.hidden = true;
    sub.setAttribute("aria-haspopup", "dialog");
    sub.append(mk(doc, "span", "spin"), icon(doc, "agents"), mk(doc, "span", "slabel"));
    inst.subLabel = sub.lastChild;
    sbw.append(sub);
    var stopHold = null, stopTarget, pendingStops = new Set();
    function syncStopBusy() {
      var busy = pendingStops.has(stopTarget);
      if (stop.disabled !== busy) {
        stop.disabled = busy;
        stop.classList.toggle("busy", busy);
      }
    }
    if (tb.stop) badges.append(stop);
    badges.append(sbw);

    // input row
    var row = mk(doc, "div", "crow cc-row");
    var well = inst.well = mk(doc, "div", "cc-well" + (o.wellClass ? " " + o.wellClass : ""));
    var ta = inst.ta = mk(doc, "textarea", "cc-input" + (o.inputClass ? " " + o.inputClass : ""));
    ta.rows = 1;
    if (o.placeholder) ta.placeholder = o.placeholder;
    if (o.label || o.placeholder) ta.setAttribute("aria-label", o.label || o.placeholder);
    well.append(ta);
    var sendLabel = o.sendLabel || tr("js.composer.send", "Send");
    var send = inst.sendBtn = btn(doc, "csend cc-send" + (o.sendClass ? " " + o.sendClass : ""), sendLabel);
    send.append(icon(doc, "send"));
    row.append(well, send);

    // single 24px micro-bar: Mic > Harness > Model·Effort | context ring
    var bar = mk(doc, "div", "cc-bar");
    var left = mk(doc, "div", "cc-left");
    var right = mk(doc, "div", "cc-right");
    var mic = inst.micBtn = btn(doc, "cc-mic", tr("js.voice.start", "Voice input"));
    mic.hidden = true;
    mic.setAttribute("aria-pressed", "false");
    mic.append(icon(doc, "mic", 13.5));
    var hb = inst.harnessBtn = btn(doc, "cc-harness");
    hb.hidden = true;
    hb.setAttribute("aria-haspopup", "dialog");
    hb.setAttribute("aria-expanded", "false");
    var emb = inst.emblem = mk(doc, "span", "hud-emblem hb cc-emblem");
    hb.append(emb);
    var mb = inst.modelBtn = btn(doc, "cc-model");
    mb.setAttribute("aria-haspopup", "dialog");
    mb.setAttribute("aria-expanded", "false");
    var nameEl = inst.nameEl = mk(doc, "span", "cc-name");
    nameEl.setAttribute("dir", "ltr");
    var sep = mk(doc, "span", "cc-sep", "·");
    sep.setAttribute("aria-hidden", "true");
    var effEl = inst.effortEl = mk(doc, "span", "cc-effort");
    mb.append(nameEl, sep, effEl);
    inst.sepEl = sep;
    if (tb.mic) left.append(mic);
    if (tb.harness) left.append(hb);
    if (tb.model || tb.effort) left.append(mb);
    mb.hidden = true;

    var ctx = inst.ctxBtn = btn(doc, "cc-ctx");
    ctx.hidden = true;
    var ring = doc.createElementNS(SVGNS, "svg");
    ring.setAttribute("class", "cc-ring");
    ring.setAttribute("viewBox", "0 0 24 24");
    ring.setAttribute("aria-hidden", "true");
    var track = doc.createElementNS(SVGNS, "circle"), arc = doc.createElementNS(SVGNS, "circle");
    [track, arc].forEach(function (c, i) {
      c.setAttribute("class", i ? "cc-ring-arc" : "cc-ring-track");
      c.setAttribute("cx", "12"); c.setAttribute("cy", "12"); c.setAttribute("r", String(RING_R));
    });
    arc.setAttribute("stroke-dasharray", RING_C.toFixed(2));
    ring.append(track, arc);
    var pctEl = inst.pctEl = mk(doc, "span", "cc-pct tnum");
    ctx.append(ring, pctEl);
    inst.arc = arc;
    if (tb.ctx) right.append(ctx);
    bar.append(left, right);

    // optional [Ag][+N] hierarchy overlay (top-right of the host's chat stage)
    if (tb.agents) {
      var ag = inst.agBox = mk(doc, "div", "cc-ag");
      ag.hidden = true;
      var agb = inst.agBtn = btn(doc, "cc-ag-pill", tr("js.subagents.title", "Subagents"));
      agb.setAttribute("aria-expanded", "false");
      var node = mk(doc, "span", "hud-node");
      node.dataset.state = "tool";
      var agEm = inst.agEmblem = mk(doc, "span", "hud-emblem hb");
      node.append(mk(doc, "span", "hud-ring"), agEm);
      var agN = inst.agCount = mk(doc, "span", "hud-folded tnum");
      agb.append(node, agN);
      var agPop = inst.agPop = mk(doc, "div", "cc-ag-pop");
      agPop.hidden = true;
      agPop.setAttribute("role", "dialog");
      ag.append(agb, agPop);
    }

    el.append(badges);
    el.append(row, bar);

    function on(node, type, fn) {
      if (!node || !node.addEventListener) return;
      node.addEventListener(type, fn);
      off.push(function () { if (node.removeEventListener) node.removeEventListener(type, fn); });
    }

    // --- state patchers (each writes only what changed) --------------------
    function syncBadges() {
      var any = (tb.stop && !stop.hidden) || !sub.hidden;
      if (badges.hidden === any) badges.hidden = !any;
      return any;
    }
    inst.syncBadges = syncBadges;
    // the 24px toolbar collapses while none of its controls is showing
    function syncBar() {
      var any = [mic, hb, mb, ctx].some(function (n) { return n.parentNode && !n.hidden; });
      if (bar.hidden === any) bar.hidden = !any;
    }
    bar.hidden = true;
    inst.setRunning = function (running, target) {
      var changed = st.running !== !!running;
      st.running = !!running;
      if (changed && win.parent !== win && win.location && /(?:^|[?&])studio=1(?:&|$)/.test(win.location.search)) {
        win.parent.postMessage({ wsCompanionCompact: "studio-state", busy: st.running }, win.location.origin);
      }
      if (tb.stop) {
        // An omitted target is the single-session default. Null suspends
        // only Stop, preserving the running state through modal close/reset.
        stop.hidden = !st.running || target === null;
        if (stopHold && (stop.hidden || target !== stopTarget)) stopHold.cancel();
        stopTarget = target;
        syncStopBusy();
      }
      var label = typeof o.onSteer === "function" && isBusy() && o.sendWhileRunning !== false ? tr("js.composer.send.busy", "Follow-up · hold 0.75s to Steer") : sendLabel;
      send.title = label; send.setAttribute("aria-label", label);
      if (el.dataset.running !== String(st.running)) el.dataset.running = String(st.running);
      syncBadges();
    };
    // setSubagents(n, deep, stay): the badge shows n or n(+deep); idle (0)
    // hides it unless stay.
    inst.setSubagents = function (n, deep, stay) {
      n = Number(n) || 0; deep = Number(deep) || 0;
      st.sub = n; st.deep = deep;
      var on_ = n + deep > 0 || !!stay;
      if (sub.hidden === on_) sub.hidden = !on_;
      if (on_) {
        var count = deep > 0 ? n + "(+" + deep + ")" : String(n);
        setText(inst.subLabel, count);
        var label = typeof global.wsTn === "function" ? global.wsTn("js.subagents", n + deep, count) : count;
        if (sub.getAttribute("aria-label") !== label) { sub.setAttribute("aria-label", label); sub.title = label; }
        sub.classList.toggle("idle", n + deep === 0);
      }
      if (tb.agents) inst.setAgents({ harness: st.harness, count: n + deep });
      syncBadges();
    };
    inst.setSelection = function (sel) {
      sel = sel || {};
      // A bundle badge can override the glyph, the background, or both.
      // A manual selection returns to the native harness badge.
      var bundle = String(sel.tier_bundle || ""), tier = bundle ? String(sel.tier_bundle_tier || "") : "", bdg = bundle && sel.badge ? sel.badge : null;
      var key = [sel.harness || "", sel.model || "", sel.effort || "", bundle, tier, bdg ? (bdg.text || "") + "\u0002" + (bdg.color || "") : ""].join("\u0001");
      if (key === st.lastKey) return;
      st.lastKey = key;
      st.harness = sel.harness || ""; st.model = sel.model || ""; st.effort = sel.effort || "";
      hb.hidden = !st.harness;
      if (st.harness) {
        emb.dataset.h = st.harness;
        var dispH = global.WsBundleBadge && typeof global.WsBundleBadge.displayHarness === "function" ? global.WsBundleBadge.displayHarness(st.harness) : st.harness;
        var hl = tr("js.cc.harness", "Harness: {0}", dispH);
        hb.title = hl; hb.setAttribute("aria-label", hl);
      }
      if (global.WsBundleBadge) global.WsBundleBadge.sync(emb, bundle, bdg, bdg ? tr("js.hb.bundle.title", "{0} bundle · runs on {1}", bundle, dispH || st.harness) : "", tier);
      mb.hidden = !(st.model || st.effort);
      effEl.hidden = !st.effort || !tb.effort;
      sep.hidden = effEl.hidden || !st.model;
      nameEl.hidden = !tb.model || !st.model;
      var ml = st.effort && st.model ? tr("js.cc.model", "Model {0} · effort {1}", st.model, st.effort) : (st.model || st.effort);
      mb.title = ml; mb.setAttribute("aria-label", ml);
      if (tb.agents) inst.setAgents({ harness: st.harness, count: st.sub + st.deep });
      syncBar();
      inst.schedule();
    };
    inst.setContext = function (pct, tip) {
      var s = ringState(pct), key = s.tone + ":" + s.pct + ":" + (tip || "");
      if (st.ctxKey === key) return;
      st.ctxKey = key;
      ctx.hidden = false;
      ctx.dataset.tone = s.tone;
      inst.arc.setAttribute("stroke-dashoffset", s.offset.toFixed(2));
      setText(pctEl, s.pct == null ? "?" : s.pct + "%");
      var label = s.pct == null ? tr("js.cc.ctx.unknown", "Context usage unknown") : tr("js.cc.ctx", "Context {0}%", s.pct);
      if (tip) label += " · " + tip;
      ctx.title = label; ctx.setAttribute("aria-label", label);
      syncBar();
    };
    inst.setSendDisabled = function (d) { if (send.disabled !== !!d) send.disabled = !!d; };
    inst.setMicAvailable = function (yes) { mic.hidden = !yes; syncBar(); };
    inst.setMicLive = function (live) {
      mic.classList.toggle("live", !!live);
      mic.setAttribute("aria-pressed", String(!!live));
      var l = live ? tr("js.voice.stop", "Stop recording") : tr("js.voice.start", "Voice input");
      mic.title = l; mic.setAttribute("aria-label", l);
    };
    inst.setPickerOpen = function (open) {
      open = !!open;
      [hb, mb].forEach(function (b) { b.setAttribute("aria-expanded", String(open)); });
    };
    // setAgents({harness, count, rows:[{name,state,harness,depth}]}) fills the
    // [Ag][+N] overlay; hidden when there is nothing running.
    inst.setAgents = function (a) {
      if (!tb.agents) return;
      var n = Number(a && a.count) || 0;
      inst.agBox.hidden = n <= 0;
      if (n <= 0) { inst.agPop.hidden = true; inst.agBtn.setAttribute("aria-expanded", "false"); return; }
      var h = (a && a.harness) || st.harness || "";
      inst.agEmblem.dataset.h = h;
      setText(inst.agCount, "+" + n);
      var rows = (a && a.rows) || [];
      if (!rows.length) { inst.agPop.replaceChildren && inst.agPop.replaceChildren(); return; }
      var nodes = rows.map(function (r) {
        var row_ = mk(doc, "div", "cc-ag-row" + (r.depth ? " child" : ""));
        var nd = mk(doc, "span", "hud-node mini");
        nd.dataset.state = r.state || "idle";
        var em = mk(doc, "span", "hud-emblem hb");
        em.dataset.h = r.harness || h;
        nd.append(mk(doc, "span", "hud-ring"), em);
        row_.append(nd, mk(doc, "span", "cc-ag-name", r.name || ""), mk(doc, "span", "cc-ag-state", r.state || ""));
        return row_;
      });
      inst.agPop.replaceChildren.apply(inst.agPop, nodes);
    };
    // A restored draft must not pin subsequent typing to a pixel height.
    // Without native field sizing, mirror the raw field in the same grid
    // cell so wrapping and shrinking need no synchronous layout reads.
    var sizeMirror;
    inst.grow = function () {
      if (disposed || ta.classList.contains("wsc-backing")) return;
      if (ta.style.height) ta.style.height = "";
      if (win.CSS && win.CSS.supports("field-sizing", "content")) return;
      if (!sizeMirror) {
        sizeMirror = mk(doc, "span", "cc-size-mirror");
        sizeMirror.setAttribute("aria-hidden", "true");
        well.append(sizeMirror);
        on(ta, "input", inst.grow);
      }
      // Keep a final empty line after a trailing newline.
      sizeMirror.textContent = ta.value + " ";
    };

    // --- refit: tier, effort word, suffix-ellipsis model -------------------
    var measure = o.measure || canvasMeasure(doc);
    var raf = o.raf || (win.requestAnimationFrame ? win.requestAnimationFrame.bind(win) : function (fn) { return setTimeout(fn, 16); });
    inst.refit = function () {
      pending = false;
      if (disposed) return;
      var w = el.clientWidth;
      if (!w) return;
      st.w = w;
      var tier = compactTier(w);
      if (el.dataset.tier !== tier) el.dataset.tier = tier;
      setText(effEl, effortLabel(st.effort, tier));
      if (!st.model || !tb.model) return;
      setText(nameEl, st.model);
      var budget = nameEl.clientWidth;
      if (budget > 0 && nameEl.scrollWidth > budget + 0.5) {
        var cs = win.getComputedStyle ? win.getComputedStyle(nameEl) : null;
        var font = cs ? (cs.font || [cs.fontStyle, cs.fontWeight, cs.fontSize, cs.fontFamily].join(" ")) : "";
        setText(nameEl, fitSuffix(st.model, function (c) { return measure(c, font) <= budget; }));
      }
    };
    inst.schedule = function () {
      if (pending || disposed) return;
      pending = true;
      raf(inst.refit);
    };
    if (typeof win.ResizeObserver === "function") {
      ro = new win.ResizeObserver(function (entries) {
        var cr = entries && entries[0] && entries[0].contentRect;
        if (cr && Math.round(cr.width) === st.w) return;
        inst.schedule();
      });
      ro.observe(el);
    }

    // --- events -----------------------------------------------------------
    function isBusy() { return o.isBusy ? !!o.isBusy(inst) : st.running; }
    function followUp() {
      if (send.disabled || (isBusy() && o.sendWhileRunning === false)) return;
      var fn = isBusy() && o.onFollowUp ? o.onFollowUp : o.onSend;
      if (fn) fn(inst);
    }
    off.push(attachComposerSendHold(send, {
      isBusy: function () { return isBusy(); },
      sendWhileRunning: o.sendWhileRunning,
      onFollowUp: followUp,
      onSteer: typeof o.onSteer === "function" ? function () { o.onSteer(inst); } : null
    }));
    on(send, "click", followUp);
    if (tb.stop && o.onStop && win.WsHoldConfirm?.attach) {
      stopHold = win.WsHoldConfirm.attach(stop, {
        duration: 500,
        rejectText: tr("js.interrupt.hold.reject", "Hold 0.5s to interrupt"),
        canStart: function () { return !disposed && st.running && !stop.hidden && !stop.disabled; },
        onConfirm: async function (el, held) {
          var target = stopTarget;
          if (!held || pendingStops.has(target)) return;
          pendingStops.add(target);
          syncStopBusy();
          try { await o.onStop(inst); }
          finally {
            pendingStops.delete(target);
            if (!disposed) syncStopBusy();
          }
        }
      });
      off.push(function () { stopHold.destroy(); });
    }
    on(mic, "click", function () { if (o.onMic) o.onMic(inst); });
    function pick(kind) {
      return function () {
        if (o.onPick) o.onPick(kind, inst);
      };
    }
    on(hb, "click", pick("harness"));
    on(mb, "click", pick("model"));
    on(ctx, "click", function () { if (o.onCtx) o.onCtx(inst); });
    on(sub, "click", function () { if (o.onSubagents) o.onSubagents(inst); });
    if (tb.agents) {
      on(inst.agBtn, "click", function () {
        var open = inst.agPop.hidden;
        if (open && !inst.agPop.firstChild) return;
        inst.agPop.hidden = !open;
        inst.agBtn.setAttribute("aria-expanded", String(open));
        if (o.onAgents) o.onAgents(inst, open);
      });
    }

    inst.setRunning(false);
    inst.destroy = function () {
      disposed = true;
      off.forEach(function (f) { f(); });
      off = [];
      if (ro) { ro.disconnect(); ro = null; }
      if (el.parentNode) el.parentNode.removeChild(el);
      if (inst.agBox && inst.agBox.parentNode) inst.agBox.parentNode.removeChild(inst.agBox);
    };
    return inst;
  }

  // adoptReal restyles the session page's own composer (the compact iframe) to
  // the same v3 card: the shared trigger carries the harness emblem, and
  // the real .sb-ctx meter becomes the 18px ring. The markup stays
  // the server's; only data attributes and one mirrored ring are added.
  // Returns { sync, destroy }; destroy undoes everything adoptReal added.
  function adoptReal(doc) {
    var composer = doc.getElementById && doc.getElementById("composer");
    if (!composer || composer.dataset.ccAdopted) return null;
    composer.dataset.ccAdopted = "1";
    composer.classList.add("ccomp-real");
    var win = doc.defaultView || global;
    var ringEl = null, arcEl = null, pctEl = null, meterEl = null, last = "", regionEl = null;
    function region() { return composer.querySelector('[data-region="ctx"]'); }
    function sync() {
      var r = region(), meter = (r || composer).querySelector(".sb-ctx");
      if (!meter) return;
      var s = ringState(meter.getAttribute("aria-valuenow"));
      var key = s.tone + ":" + s.pct;
      // a region patch replaces the meter (and the mirrored ring with it)
      if (!ringEl || ringEl.parentNode !== meter) {
        last = "";
        meterEl = meter;
        ringEl = doc.createElementNS(SVGNS, "svg");
        ringEl.setAttribute("class", "cc-ring cc-real-ring");
        ringEl.setAttribute("viewBox", "0 0 24 24");
        ringEl.setAttribute("aria-hidden", "true");
        var t = doc.createElementNS(SVGNS, "circle"); arcEl = doc.createElementNS(SVGNS, "circle");
        t.setAttribute("class", "cc-ring-track"); arcEl.setAttribute("class", "cc-ring-arc");
        [t, arcEl].forEach(function (c) { c.setAttribute("cx", "12"); c.setAttribute("cy", "12"); c.setAttribute("r", String(RING_R)); });
        arcEl.setAttribute("stroke-dasharray", RING_C.toFixed(2));
        ringEl.append(t, arcEl);
        pctEl = mk(doc, "span", "cc-pct tnum");
        meter.insertBefore(pctEl, meter.firstChild);
        meter.insertBefore(ringEl, meter.firstChild);
      }
      if (key === last) return;
      last = key;
      meter.dataset.tone = s.tone;
      arcEl.setAttribute("stroke-dashoffset", s.offset.toFixed(2));
      setText(pctEl, s.pct == null ? "?" : s.pct + "%");
    }
    sync();
    // Observe only the ctx region (meter value + meter replacement) and, without
    // a subtree, the composer's direct children (the region itself being
    // replaced): typing in the editor never reaches sync().
    var moRegion = null, moHost = null;
    function watchRegion() {
      var r = region();
      if (r === regionEl) return;
      if (moRegion) { moRegion.disconnect(); moRegion = null; }
      regionEl = r;
      if (r && typeof win.MutationObserver === "function") {
        moRegion = new win.MutationObserver(sync);
        moRegion.observe(r, { subtree: true, childList: true, attributes: true, attributeFilter: ["aria-valuenow"] });
      }
    }
    if (typeof win.MutationObserver === "function") {
      moHost = new win.MutationObserver(function () { watchRegion(); sync(); });
      moHost.observe(composer, { childList: true });
    }
    watchRegion();
    var ro = null, tierW = -1;
    if (typeof win.ResizeObserver === "function") {
      ro = new win.ResizeObserver(function () {
        var w = composer.clientWidth;
        if (w === tierW) return;
        tierW = w;
        var tier = compactTier(w);
        if (composer.dataset.ccTier !== tier) composer.dataset.ccTier = tier;
      });
      ro.observe(composer);
    }
    function rm(n) { if (n && n.parentNode) n.parentNode.removeChild(n); }
    function destroy() {
      if (moRegion) moRegion.disconnect();
      if (moHost) moHost.disconnect();
      if (ro) ro.disconnect();
      moRegion = moHost = ro = null;
      rm(ringEl); rm(pctEl);
      if (meterEl && meterEl.dataset) delete meterEl.dataset.tone;
      ringEl = arcEl = pctEl = meterEl = regionEl = null;
      composer.classList.remove("ccomp-real");
      delete composer.dataset.ccAdopted;
      delete composer.dataset.ccTier;
    }
    return { sync: sync, destroy: destroy };
  }

  global.WsCompactComposer = {
    create: create, adoptReal: adoptReal, attachSendHold: attachComposerSendHold,
    compactTier: compactTier, effortLabel: effortLabel, fitSuffix: fitSuffix,
    ringState: ringState, canvasMeasure: canvasMeasure,
    RING_CIRCUMFERENCE: RING_C
  };
})(typeof window !== "undefined" ? window : globalThis);
