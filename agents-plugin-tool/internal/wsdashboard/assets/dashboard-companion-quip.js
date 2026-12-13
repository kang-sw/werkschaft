(function (C) {
  "use strict";

  // Stage speech bubble controller (.ws-companion-quip) for Puppeteer side-comments.
  // - Strict textContent-only assignment (zero innerHTML).
  // - Enforces the 140-rune (Unicode code point) cap matching companion_command.go.
  // - Head-relative anchoring on the per-frame head crown (rig.getHeadAnchor),
  //   else projected VRM bounds (rig.getCharacterBounds), else bodyBox / 2D
  //   coordinates, clamped inside the viewport and above .shell-bottom;
  //   device-pixel snapped with dirty-checked style writes.
  // - Computes --quip-tail-x so the CSS directional speech tail points directly at
  //   the character's head even when the bubble is clamped near a viewport edge.
  const MAX_RUNES = 140;
  const VIEWPORT_PAD = 8;
  const HEAD_GAP = 10;
  const TAIL_INSET = 14;
  const DEFAULT_WIDTH = 160;
  const DEFAULT_HEIGHT = 28;
  const DEFAULT_SHELL_BOTTOM = 32;

  function clamp(v, lo, hi) {
    if (hi < lo) return lo;
    return v < lo ? lo : v > hi ? hi : v;
  }

  // snapPx rounds a CSS px coordinate to the device pixel grid (DPR 1-2):
  // crisp text, and half-px steps at DPR 2 for smoother micro-motion.
  function boundsOk(pb) {
    return !!(pb && Number.isFinite(pb.viewportX) && Number.isFinite(pb.viewportY) && pb.width > 0 && pb.height > 0);
  }

  function snapPx(v) {
    const dpr = Math.max(1, Math.min(window.devicePixelRatio || 1, 2));
    return Math.round(v * dpr) / dpr;
  }

  function sanitize(raw) {
    if (typeof raw !== "string") return "";
    const folded = raw.replace(/[\u0000-\u001f\u007f]+/g, " ").replace(/\s+/g, " ").trim();
    if (!folded) return "";
    const runes = Array.from(folded);
    return runes.length > MAX_RUNES ? runes.slice(0, MAX_RUNES).join("") : folded;
  }

  function measureShellBottom(doc) {
    try {
      const bar = doc?.getElementById?.("shell-bottom") || doc?.querySelector?.(".shell-bottom");
      if (bar && !bar.hidden && typeof bar.getBoundingClientRect === "function") {
        const r = bar.getBoundingClientRect();
        if (r && Number.isFinite(r.height) && r.height > 0) return Math.ceil(r.height) + 6;
      }
    } catch (_) { /* fake DOM */ }
    return DEFAULT_SHELL_BOTTOM;
  }

  function create(parentNode, doc, onHide) {
    let el = null;
    let width = 0;
    let height = DEFAULT_HEIGHT;
    let currentText = "";
    let cachedBottom = DEFAULT_SHELL_BOTTOM;
    let cachedBottomVh = -1;
    let pendingBottomVh = -1;
    let sizeDirty = false;
    let measureJob = null;
    // Last written placement; reset whenever a fresh element is created.
    const last = { left: NaN, top: NaN, tailX: NaN, placement: "" };

    let measureLease = null;

    function cancelMeasure() {
      measureJob?.cancel?.(); measureJob = null;
      measureLease?.setResources({ raf: 0 });
    }

    function runMeasure() {
      measureJob = null;
      measureLease?.setResources({ raf: 0 });
      if (!el || el.hidden) return;
      if (sizeDirty || !width) {
        width = el.offsetWidth || DEFAULT_WIDTH;
        height = el.offsetHeight || DEFAULT_HEIGHT;
        sizeDirty = false;
      }
      if (pendingBottomVh > 0 && cachedBottomVh !== pendingBottomVh) {
        cachedBottom = measureShellBottom(doc);
        cachedBottomVh = pendingBottomVh;
      }
    }

    function scheduleMeasure() {
      if (doc?.hidden || (measureLease && !measureLease.isActive())) return;
      if (typeof window.wsReadPhase !== "function") {
        runMeasure();
        return;
      }
      if (measureJob) return;
      measureJob = window.wsReadPhase(runMeasure, { owner: "companion-quip", key: "measure" });
      measureLease?.setResources({ raf: measureJob?.queued ? 1 : 0 });
    }

    function ensureElement() {
      if (el || !parentNode || !doc) return el;
      el = doc.createElement("div");
      Object.assign(last, { left: NaN, top: NaN, tailX: NaN, placement: "above" });
      el.className = "ws-companion-quip";
      el.setAttribute("role", "status");
      el.setAttribute("aria-live", "polite");
      el.dataset.placement = "above";
      el.dataset.open = "0";
      el.hidden = true;
      parentNode.append(el);
      return el;
    }

    function set(rawText) {
      const text = sanitize(rawText);
      if (!text) {
        hide();
        return false;
      }
      const node = ensureElement();
      if (!node) return false;
      const changed = text !== currentText || node.hidden;
      currentText = text;
      // Strict textContent-only assignment: model output must never become HTML.
      node.textContent = text;
      node.hidden = false;
      node.dataset.open = "1";
      if (changed) {
        sizeDirty = true;
        cachedBottomVh = -1;
        if (typeof window.wsReadPhase === "function") {
          scheduleMeasure();
        } else {
          width = node.offsetWidth || 0;
          height = node.offsetHeight || DEFAULT_HEIGHT;
          sizeDirty = false;
        }
      }
      return true;
    }

    function hide() {
      const visible = !!el && !el.hidden;
      currentText = "";
      cancelMeasure();
      if (!el) return;
      el.dataset.open = "0";
      el.hidden = true;
      if (visible) onHide?.();
    }

    function position(ctx) {
      if (!el || el.hidden || !ctx) return null;
      const vw = Number.isFinite(ctx.vw) && ctx.vw > 0 ? ctx.vw : 1280;
      const vh = Number.isFinite(ctx.vh) && ctx.vh > 0 ? ctx.vh : 800;
      // Reuse dimensions measured via wsReadPhase (or sync fallback absent
      // scheduler) so steady-state frames avoid per-frame forced layout reads.
      if (typeof window.wsReadPhase === "function") {
        if (sizeDirty || !width) scheduleMeasure();
      } else if (!width) {
        width = el.offsetWidth || DEFAULT_WIDTH;
        height = el.offsetHeight || DEFAULT_HEIGHT;
        sizeDirty = false;
      }
      const w = width || DEFAULT_WIDTH;
      const h = height || DEFAULT_HEIGHT;

      let bottomReserve;
      if (Number.isFinite(ctx.bottomInset)) {
        bottomReserve = ctx.bottomInset;
      } else {
        if (cachedBottomVh !== vh) {
          pendingBottomVh = vh;
          if (typeof window.wsReadPhase === "function") {
            scheduleMeasure();
          } else {
            cachedBottom = measureShellBottom(doc);
            cachedBottomVh = vh;
          }
        }
        bottomReserve = cachedBottom;
      }
      let anchorX = Number.isFinite(ctx.position?.x) ? ctx.position.x : vw * 0.5;
      let anchorTop = 0;
      let anchorBottom = 0;

      // ctx.projectedBounds may be a lazy getter; with a head crown anchor it
      // is resolved only for the below-placement fallback.
      let lazyBounds = null;
      if (ctx.isVrm) {
        const ha = ctx.headAnchor;
        let pb = ctx.projectedBounds;
        const bb = ctx.bodyBox;
        if (ha && Number.isFinite(ha.viewportX) && Number.isFinite(ha.viewportY)) {
          // Per-frame head crown; the below-placement fallback still uses
          // the projected bounds' bottom (or the crown itself without them).
          anchorX = ha.viewportX;
          anchorTop = ha.viewportY;
          anchorBottom = ha.viewportY;
          lazyBounds = pb || null;
        } else if (boundsOk(pb = typeof pb === "function" ? pb() : pb)) {
          anchorX = pb.viewportX + pb.width * 0.5;
          anchorTop = pb.viewportY;
          anchorBottom = pb.viewportY + pb.height;
        } else if (bb && Number.isFinite(bb.x) && Number.isFinite(bb.y)) {
          anchorX = bb.x + (bb.width || 0) * 0.5;
          anchorTop = bb.y;
          anchorBottom = bb.y + (bb.height || ctx.vrmHeight || 0);
        } else {
          anchorTop = (ctx.position?.y || 120) - (ctx.vrmHeight || 160);
          anchorBottom = ctx.position?.y || 120;
        }
      } else {
        const charH = Number.isFinite(ctx.size) ? ctx.size : 96;
        anchorTop = (ctx.position?.y || 120) - charH * 0.95;
        anchorBottom = ctx.position?.y || 120;
      }

      const maxLeft = Math.max(VIEWPORT_PAD, vw - w - VIEWPORT_PAD);
      const left = snapPx(clamp(anchorX - w / 2, VIEWPORT_PAD, maxLeft));

      const maxTop = Math.max(VIEWPORT_PAD, vh - bottomReserve - h - VIEWPORT_PAD);
      let placement = "above";
      let rawTop = anchorTop - h - HEAD_GAP;
      if (rawTop < VIEWPORT_PAD && lazyBounds) {
        const pb = typeof lazyBounds === "function" ? lazyBounds() : lazyBounds;
        if (boundsOk(pb)) anchorBottom = Math.max(anchorBottom, pb.viewportY + pb.height);
      }
      if (rawTop < VIEWPORT_PAD && anchorBottom + HEAD_GAP <= maxTop) {
        placement = "below";
        rawTop = anchorBottom + HEAD_GAP;
      }
      const top = snapPx(clamp(rawTop, VIEWPORT_PAD, maxTop));
      const tailX = Math.round(clamp(anchorX - left, TAIL_INSET, Math.max(TAIL_INSET, w - TAIL_INSET)));

      // Dirty-checked writes: a steady bubble costs zero style mutations.
      if (placement !== last.placement) { last.placement = placement; el.dataset.placement = placement; }
      if (tailX !== last.tailX) { last.tailX = tailX; el.style.setProperty?.("--quip-tail-x", tailX + "px"); }
      if (left !== last.left || top !== last.top) {
        last.left = left;
        last.top = top;
        el.style.transform = "translate3d(" + left + "px," + top + "px,0)";
      }
      return { left, top, width: w, height: h, tailX, placement };
    }

    function dispose() {
      measureLease?.dispose();
      currentText = "";
      cancelMeasure();
      width = 0;
      height = DEFAULT_HEIGHT;
      sizeDirty = false;
      cachedBottom = DEFAULT_SHELL_BOTTOM;
      cachedBottomVh = -1;
      pendingBottomVh = -1;
      if (el) {
        el.remove?.();
        el = null;
      }
    }

    measureLease = window.wsActivityLease?.register({
      owner: "companion-quip", surface: "bubble-geometry",
      releaseCondition: "document or character hidden, rail inactive, or disposed",
      active: true, deferSync: true,
      onSuspend: cancelMeasure,
      onActive() {
        sizeDirty = true;
        if (el && !el.hidden) scheduleMeasure();
      }
    }) || null;
    measureLease?.sync();

    return {
      setActive(active) { measureLease?.setActive(active); if (!active) cancelMeasure(); },
      set,
      hide,
      position,
      dispose,
      element() { return el; },
      isVisible() { return !!(el && !el.hidden); }
    };
  }

  C.quip = {
    MAX_RUNES,
    sanitize,
    create
  };
})(window.WsCompanion);
