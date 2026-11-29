  // --- daemon guide hybrid tutorial: steps[] script, HUD, reflex bubbles -------
  // Extends ws/daemon.highlight (dashboard-daemon-guide.js) through its hook bag.
  // A show that carries step fields or a steps[] list becomes a script the
  // client runs without the model: static steps advance at 0ms from a Next
  // button, the target click and an off-target click answer with a local
  // bubble, and control returns to the brain (guide_step monitor event) only
  // for a real interaction step. Finishing, dismissing, or a missing target
  // ends the script with guide_finished. Every state change is also announced
  // on document as ws:guide-state for the companion reflexes. Text only, no
  // markup injection; timers, bubbles and the HUD are torn down with the script.
  if (shell && daemonBridgeEnabled && window.WsDaemonGuide && window.WsDaemonGuide.hooks) (function () {
    var G = window.WsDaemonGuide, I = G.internals, H = G.hooks;
    var MAX_STEPS = 12;
    var PREP_TIMEOUT_MS = 30000;
    var BUBBLE_MS = { after: 3300, off: 2700 };
    var BUBBLE_GAP = 12;
    var EDGE = 8;
    var EXTRA_KEYS = ["after_click_message", "off_target_message", "next_prep_message", "finish_label", "next_label", "interaction", "is_final"];
    var script = null; // {id, steps, i, hud, prep, busy, prepTimer}
    var bubbles = {}; // kind -> {el, timer}

    function str(v, max) { return String(v == null ? "" : v).slice(0, max); }
    function normStep(s) {
      s = s && typeof s === "object" ? s : {};
      return {
        target: s.target && typeof s.target === "object" ? s.target : null,
        style: str(s.style, 16) || "spotlight",
        message: str(s.message != null ? s.message : s.comment, 400),
        interaction: s.interaction === "click" || s.interaction === "next" ? s.interaction : "",
        nextLabel: str(s.next_label, 80),
        afterClick: str(s.after_click_message, 400),
        offTarget: str(s.off_target_message, 400),
        nextPrep: str(s.next_prep_message, 400),
        finishLabel: str(s.finish_label, 80),
        isFinal: s.is_final === true
      };
    }
    function hasExtras(p) { return EXTRA_KEYS.some(function (k) { return !!p[k]; }); }
    function cur() { return script ? script.steps[script.i] : null; }
    function multi() { return !!script && script.steps.length > 1; }
    // The last step of a multi-step script finishes the tutorial unless it is an
    // explicit click step, which hands control to the brain like any other.
    function isFinal(s) { return (multi() && script.i === script.steps.length - 1 && s.interaction !== "click") || s.isFinal || !!s.finishLabel; }
    function mode(s) { return s.interaction || (multi() ? "next" : "click"); }

    function announce(state, extra, s) {
      var o = s || script;
      var detail = { state: state, id: o ? o.id : "", step: o ? o.i + 1 : 0, total: o ? o.steps.length : 0, final: !!(o && isFinal(o.steps[o.i])) };
      if (extra) detail.reason = extra;
      try { doc.dispatchEvent(new CustomEvent("ws:guide-state", { detail: detail })); } catch (_) {}
    }

    // ---- bubbles: 0ms client reactions anchored at a viewport point ------------
    function dropBubble(kind) {
      var b = bubbles[kind];
      if (!b) return;
      delete bubbles[kind];
      clearTimeout(b.timer);
      b.el.remove();
    }
    function dropBubbles() { Object.keys(bubbles).forEach(dropBubble); }
    function showBubble(kind, text, pt) {
      dropBubble(kind);
      var el = doc.createElement("div");
      el.className = "dg-bubble";
      el.setAttribute("data-kind", kind);
      el.setAttribute("role", "status");
      var inner = doc.createElement("span");
      inner.className = "dg-bubble-in";
      inner.textContent = text;
      el.appendChild(inner);
      I.ensureLayer().appendChild(el);
      I.placeLayer();
      var vw = window.innerWidth, vh = window.innerHeight;
      var w = el.offsetWidth, h = el.offsetHeight;
      var left = Math.max(EDGE, Math.min(vw - w - EDGE, pt.x + BUBBLE_GAP));
      var top = pt.y - h - BUBBLE_GAP;
      if (top < EDGE) top = pt.y + BUBBLE_GAP + 4;
      top = Math.max(EDGE, Math.min(vh - h - EDGE, top));
      el.style.transform = "translate(" + Math.round(left) + "px," + Math.round(top) + "px)";
      var b = { el: el, timer: 0 };
      b.timer = setTimeout(function () {
        if (bubbles[kind] === b) { dropBubble(kind); I.syncHooks(); }
      }, BUBBLE_MS[kind] || 2700);
      bubbles[kind] = b;
      return el;
    }
    // pointOf converts a click to shell viewport coordinates (frame clicks carry
    // frame-local coordinates; a keyboard-activated click has none).
    function pointOf(e) {
      var x = Number(e.clientX) || 0, y = Number(e.clientY) || 0;
      var t = e.target, d = t && t.ownerDocument;
      if (d && d !== doc) {
        var scs = I.scopes();
        for (var i = 0; i < scs.length; i++) {
          if (scs[i].doc === d && scs[i].frameEl) {
            var fr = scs[i].frameEl.getBoundingClientRect();
            x += fr.left + scs[i].frameEl.clientLeft;
            y += fr.top + scs[i].frameEl.clientTop;
            break;
          }
        }
        if (e.detail === 0 && !e.clientX && !e.clientY && t.getBoundingClientRect) {
          var tr = t.getBoundingClientRect(), fr2 = scs.filter(function (sc) { return sc.doc === d && sc.frameEl; })[0];
          if (fr2) {
            var fb = fr2.frameEl.getBoundingClientRect();
            x = fb.left + tr.left + tr.width / 2;
            y = fb.top + tr.top;
          }
        }
      } else if (e.detail === 0 && !e.clientX && !e.clientY && t && t.getBoundingClientRect) {
        var r = t.getBoundingClientRect();
        x = r.left + r.width / 2;
        y = r.top;
      }
      return { x: x, y: y };
    }

    // ---- HUD: step badge, prep status, Next / Finish CTA ---------------------
    function button(cls, onClick) {
      var b = doc.createElement("button");
      b.type = "button";
      b.className = cls;
      b.addEventListener("click", function (e) { e.stopPropagation(); onClick(); });
      return b;
    }
    function buildHud() {
      var hud = doc.createElement("div");
      hud.className = "dg-hud";
      hud.setAttribute("role", "group");
      hud.setAttribute("aria-label", wsT("js.dc.guide.hud_label"));
      var badge = doc.createElement("span");
      badge.className = "dg-hud-badge";
      var status = doc.createElement("span");
      status.className = "dg-hud-status";
      status.setAttribute("role", "status");
      var dot = doc.createElement("span");
      dot.className = "dg-hud-dot";
      dot.setAttribute("aria-hidden", "true");
      var msg = doc.createElement("span");
      msg.className = "dg-hud-status-text";
      status.appendChild(dot);
      status.appendChild(msg);
      var prev = button("dg-hud-btn dg-hud-prev", onPrev);
      var next = button("dg-hud-btn dg-hud-next", onNext);
      var fin = button("dg-hud-btn dg-hud-finish", function () { finishScript("finished"); });
      var close = button("dg-hud-close", function () { finishScript("dismissed"); });
      close.setAttribute("aria-label", wsT("js.dc.guide.dismiss"));
      close.textContent = "×";
      [prev, badge, status, next, fin, close].forEach(function (n) { hud.appendChild(n); });
      I.ensureLayer().appendChild(hud);
      I.placeLayer();
      return { el: hud, badge: badge, status: status, msg: msg, prev: prev, next: next, fin: fin };
    }
    function renderHud() {
      if (!script) return;
      var s = cur(), total = script.steps.length, n = script.i + 1;
      var fin = isFinal(s) && !script.prep;
      var showNext = !script.prep && !fin && mode(s) === "next";
      var show = script.prep || total > 1 || fin || showNext;
      if (!show) {
        if (script.hud) script.hud.el.hidden = true;
        return;
      }
      var h = script.hud || (script.hud = buildHud());
      h.el.hidden = false;
      h.badge.hidden = total < 2;
      h.badge.textContent = wsT("js.dc.guide.step_counter", n, total);
      h.badge.setAttribute("aria-label", wsT("js.dc.guide.step_aria", n, total));
      h.status.hidden = !script.prep;
      if (script.prep) h.msg.textContent = s.nextPrep || wsT("js.dc.guide.preparing");
      h.prev.hidden = !!(script.prep || script.i === 0 || !multi());
      h.prev.textContent = wsT("js.dc.guide.previous");
      h.next.hidden = !showNext;
      h.next.textContent = s.nextLabel || wsT("js.dc.guide.next");
      h.fin.hidden = !fin;
      h.fin.textContent = s.finishLabel || wsT("js.dc.guide.finish");
      relayout();
    }
    // The HUD and monitor chip keep clear of the composer and the spotlight
    // (dashboard-daemon-guide-layout.js); a stub core without it is a no-op.
    function relayout() { if (typeof I.relayout === "function") I.relayout(); }

    // ---- script control ---------------------------------------------------------
    function showStep(i) {
      var s = script.steps[i];
      script.i = i;
      script.busy = true;
      var res;
      try {
        res = G.highlight({ action: "show", id: script.id, target: s.target, style: s.style, comment: s.message, internal_step: 1 });
      } finally { script.busy = false; }
      return res;
    }
    function teardown(keepSlot) {
      var s = script;
      if (!s) return null;
      script = null;
      clearTimeout(s.prepTimer);
      cancelFlight();
      dropBubbles();
      if (s.hud) s.hud.el.remove();
      relayout();
      if (!keepSlot) {
        s.busy = true;
        I.clearSlot(s.id, "script_end");
      }
      I.syncHooks();
      return s;
    }
    // endScript drops a script a later brain call supersedes. It sends nothing:
    // the brain that issued the call already knows.
    function endScript(keepSlot) {
      var s = teardown(keepSlot);
      if (s) announce("end", "superseded", s);
    }
    // finishScript concludes the overlay and reports to the monitor.
    function finishScript(reason) {
      var s = teardown(false);
      if (!s) return;
      var done = reason === "finished";
      var step = done ? s.steps.length : s.i + 1;
      I.emit("guide_finished", { highlight_id: s.id, step: step, total: s.steps.length, reason: reason });
      announce(done ? "finish" : "end", reason, s);
    }
    function enterPrep(reason) {
      var s = cur();
      I.emit("guide_step", { highlight_id: script.id, step: script.i + 1, total: script.steps.length, reason: reason });
      script.prep = true;
      cancelFlight();
      script.busy = true;
      I.clearSlot(script.id, "handoff");
      script.busy = false;
      renderHud();
      announce("prep", reason);
      script.prepTimer = setTimeout(function () { finishScript("timeout"); }, PREP_TIMEOUT_MS);
      I.syncHooks();
      return s;
    }
    // handoff returns control to the brain after an interaction step.
    function handoff(reason) {
      var s = cur();
      if (reason === "next" || multi() || s.nextPrep) { enterPrep(reason); return; }
      I.emit("guide_step", { highlight_id: script.id, step: script.i + 1, total: script.steps.length, reason: reason });
    }
    // ---- step flight: guide the eye from the old spotlight to the new one -----
    // The spotlight itself still moves synchronously. On a Next / Previous step
    // change one transient pointer-events:none ring flies from the previous spot
    // rect into the new one (WAAPI, transform and opacity only), then a short
    // focus flare locks onto the target. Rects come from the tracked projection
    // (slot.last), so no layout is read. A newer step, prep, or teardown cancels
    // it at once: at most one flight node, nothing left behind, no timers.
    // Reduced motion or a hidden page skips it.
    var FLY_MS = 360, FLY_AT = 0.82, FLARE_MS = 220, FLARE_DELAY = 250, NEAR_PX = 8;
    var EASE = "cubic-bezier(0.22, 1, 0.36, 1)";
    var PAD = I.pad || 4;
    var flight = null; // {el, anims, kind}
    function reduced() {
      try { return !!(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches); } catch (_) { return false; }
    }
    function spotBox() {
      var sl = script && I.slots && I.slots.get(script.id), p = sl && sl.last;
      if (!p || !p.visible || !sl.spot || sl.spot.hidden) return null;
      return { x: p.x - PAD, y: p.y - PAD, w: p.width + PAD * 2, h: p.height + PAD * 2 };
    }
    function cancelFlight() {
      var f = flight;
      if (!f) return;
      flight = null;
      f.anims.forEach(function (a) { a.onfinish = null; try { a.cancel(); } catch (_) {} });
      f.el.remove();
    }
    function at(b, s) { return "translate3d(" + b.x + "px," + b.y + "px,0) scale(" + s + ")"; }
    function part(f, cls, box, frames, opts) {
      var el = doc.createElement("div");
      el.className = cls;
      el.style.width = box.w + "px";
      el.style.height = box.h + "px";
      f.el.appendChild(el);
      var a = el.animate(frames, opts);
      f.anims.push(a);
      return a;
    }
    function fly(from, to) {
      cancelFlight();
      if (!to || reduced() || doc.hidden) return;
      var root = doc.createElement("div");
      if (typeof root.animate !== "function") return;
      root.className = "dg-step-flight";
      root.setAttribute("aria-hidden", "true");
      var f = flight = { el: root, anims: [], kind: "land" };
      I.ensureLayer().appendChild(root);
      var near = !from || Math.hypot(from.x + from.w / 2 - to.x - to.w / 2, from.y + from.h / 2 - to.y - to.h / 2) < NEAR_PX;
      try {
        if (!near) {
          f.kind = "fly";
          var sz = (from.w / to.w) + "," + (from.h / to.h);
          part(f, "dg-step-beam", to, [
            { transform: at(from, sz), opacity: 0.95, easing: EASE },
            { transform: at(to, "1,1"), opacity: 1, offset: FLY_AT },
            { transform: at(to, "1,1"), opacity: 0 }
          ], { duration: FLY_MS });
        }
        var last = part(f, "dg-step-flare", to, [
          { transform: at(to, 1.22), opacity: 0 },
          { transform: at(to, 1), opacity: 1, offset: 0.35 },
          { transform: at(to, 1.06), opacity: 0 }
        ], { duration: FLARE_MS, delay: near ? 0 : FLARE_DELAY, easing: "ease-out" });
        last.onfinish = function () { if (flight === f) cancelFlight(); };
      } catch (_) { cancelFlight(); }
    }

    // go shows step `to` at 0ms (Next or Previous) and launches the flight from
    // the spot it leaves; a vanished target ends the script at the old index.
    function go(to) {
      var from = script.i, box = spotBox();
      var res = showStep(to);
      if (res.error) {
        script.i = from;
        finishScript("target_not_found");
        return;
      }
      renderHud();
      announce("advance");
      fly(box, spotBox());
    }
    // onPrev steps back through the script history, mirroring onNext: the
    // previous step is shown again at 0ms and the companion hears an advance.
    function onPrev() {
      if (!script || script.busy || script.prep || script.i <= 0) return;
      go(script.i - 1);
    }
    function onNext() {
      if (!script || script.prep) return;
      var s = cur();
      if (multi() && script.i < script.steps.length - 1) { go(script.i + 1); return; }
      if (!isFinal(s)) handoff("next");
    }

    function startScript(p, id) {
      var list = Array.isArray(p.steps) && p.steps.length
        ? p.steps.slice(0, MAX_STEPS).map(normStep)
        : [normStep({ target: p.target, style: p.style, message: p.comment, interaction: p.interaction, next_label: p.next_label,
            after_click_message: p.after_click_message, off_target_message: p.off_target_message, next_prep_message: p.next_prep_message,
            finish_label: p.finish_label, is_final: p.is_final })];
      script = { id: id, steps: list, i: 0, hud: null, prep: false, busy: false, prepTimer: 0 };
      var res = showStep(0);
      if (res.error) {
        teardown(false);
        return res;
      }
      renderHud();
      announce("start");
      fly(entryBox(), spotBox());
      return res;
    }
    // entryBox is where the entry flight starts: the monitor chip (the intro card
    // just landed there) when mounted with a real rect, else a small point at the
    // top-center of the viewport.
    function entryBox() {
      try {
        var chip = I.chip && I.chip(), r = chip && !chip.hidden && chip.getBoundingClientRect();
        if (r && r.width > 0 && r.height > 0) return { x: r.left, y: r.top, w: r.width, h: r.height };
      } catch (_) {}
      var vw = window.innerWidth || 0;
      return vw > 0 ? { x: vw / 2 - 12, y: 8, w: 24, h: 24 } : null;
    }

    // ---- hooks ---------------------------------------------------------------
    H.script = function (p) {
      var action = String(p.action || "");
      var id = String(p.id || "default");
      if (action !== "show") {
        if (script && (action === "clear_all" || id === script.id)) endScript(true);
        return undefined;
      }
      var wants = (Array.isArray(p.steps) && p.steps.length > 0) || (hasExtras(p) && p.target && typeof p.target === "object");
      // A superseded same-id slot is kept only when a new script rebuilds it in
      // place; otherwise (and when that rebuild fails) it is cleared so a missed
      // target never strands the old spotlight or card.
      if (script && (script.prep || script.id === id || wants)) endScript(script.id === id && wants);
      return wants ? startScript(p, id) : undefined;
    };
    H.hold = function () { return !!(script && script.hud && !script.hud.el.hidden) || Object.keys(bubbles).length > 0; };
    // ESC with no spotlight up dismisses a HUD held in prep, like the × button.
    H.escape = function () {
      if (!script || !script.prep) return false;
      finishScript("dismissed");
      return true;
    };
    H.cleared = function (slot, reason) {
      if (!script || slot.id !== script.id || script.busy) return;
      if (reason === "dismissed") finishScript("dismissed");
      else endScript(true);
    };
    H.targetClick = function (slot, e) {
      if (!script || script.prep || slot.id !== script.id) return;
      var s = cur();
      if (s.afterClick) showBubble("after", s.afterClick, pointOf(e));
      announce("after_click");
      if (mode(s) === "click" && !isFinal(s)) handoff("click");
    };
    H.offTarget = function (e) {
      if (!script || script.prep) return;
      var s = cur();
      if (!s.offTarget) return;
      showBubble("off", s.offTarget, pointOf(e));
      announce("off_target");
    };
    G.script = function () { return script ? { id: script.id, step: script.i + 1, total: script.steps.length, prep: script.prep } : null; };
    G.flight = function () { return flight ? { kind: flight.kind, anims: flight.anims.length } : null; };
  })();
