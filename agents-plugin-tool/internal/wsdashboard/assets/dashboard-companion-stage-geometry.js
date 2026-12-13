(function (C) {
  "use strict";

  // ============================================================================
  // Companion Stage Geometry: resize control, laptop hit-zone, unread pop
  // placement and the docked silhouette hit-test. Pure over the stage state S.
  // ============================================================================

  const { clamp } = C;
  const { VRM_SPLITTER_TRIM_PX } = C.stageInternals;
  // Unread pop footprint (Option C: 26px tall pill, wider for "9+").
  const UNREAD_POP_W = 40, UNREAD_POP_WIDE_W = 46, UNREAD_POP_H = 26;
  const UNREAD_POP_GAP = 9, UNREAD_POP_INSET = 4;
  // Bottom band holding the 22px gear and resize grip at 4px insets.
  const UNREAD_POP_FOOTER = 30;

  // grip: one element or an array; limits.active(el) gates the grip an event hit.
  function resizeControl(grip, options, currentSize, changed, limits = {}) {
    const key = limits.key || "ws.companion.vrmHeight";
    const minSize = limits.min ?? 152;
    const maxSize = limits.max ?? 360;
    const isActive = limits.active || (() => true);
    const invertX = !!limits.invertX;
    const verticalOnly = !!limits.verticalOnly;
    // limits.track {top, h, knob}: the grip is a vertical throttle; drag moves
    // the value by (max - min) / h per pixel so the knob follows the pointer.
    const track = limits.track || null;
    const gain = track ? (maxSize - minSize) / track.h : 1;
    const grips = Array.isArray(grip) ? grip.filter(Boolean) : [grip];
    let preferred = null, active = null, cap = maxSize, frame = 0, pending = null;
    const root = grips[0]?.ownerDocument?.documentElement;
    function flush() {
      if (frame) cancelAnimationFrame(frame);
      frame = 0;
      if (pending !== null) { update(pending); pending = null; }
    }
    function finish(commit, notify = true) {
      if (!active) return;
      const previous = active.preferred, id = active.id, el = active.el;
      if (commit) flush();
      else { if (frame) cancelAnimationFrame(frame); frame = 0; pending = null; preferred = previous; }
      active = null;
      root?.removeAttribute?.("data-companion-resizing");
      el.releasePointerCapture?.(id);
      if (notify) changed();
      if (commit && preferred !== null) persist();
    }
    try {
      const saved = window.localStorage.getItem(key);
      const value = Number(saved);
      if (saved !== null && Number.isFinite(value) && value >= minSize && value <= maxSize) preferred = value;
    } catch (_) { /* Storage may be unavailable. */ }
    function persist() {
      try { window.localStorage.setItem(key, String(preferred)); } catch (_) { /* Storage may be unavailable. */ }
    }
    function update(value) {
      preferred = Math.round(clamp(value, Math.min(minSize, cap), cap));
      changed();
    }
    const mine = (el, event) => active?.el === el && active.id === event.pointerId;
    for (const el of grips) {
      el.addEventListener("pointerdown", event => {
        if (!isActive(el) || event.button !== 0 || active) return;
        event.preventDefault();
        active = { el, id: event.pointerId, x: event.clientX, y: event.clientY, size: currentSize(), preferred };
        if (track && el.getBoundingClientRect) {
          // Throttle track: a press off the knob jumps it under the pointer.
          const r = el.getBoundingClientRect(), now = (active.size - minSize) / (maxSize - minSize);
          const at = clamp(1 - (event.clientY - r.top - track.top) / track.h, 0, 1);
          if (r.height > 0 && Math.abs(at - now) * track.h > track.knob) { update(minSize + at * (maxSize - minSize)); active.size = preferred; }
        }
        root?.setAttribute?.("data-companion-resizing", "1");
        el.setPointerCapture(event.pointerId);
      }, options);
      el.addEventListener("pointermove", event => {
        if (!mine(el, event)) return;
        const dx = invertX ? active.x - event.clientX : event.clientX - active.x;
        const dy = active.y - event.clientY;
        pending = active.size + (verticalOnly ? dy : (Math.abs(dx) >= Math.abs(dy) ? dx : dy)) * gain;
        if (!frame) frame = requestAnimationFrame(() => { frame = 0; flush(); });
      }, options);
      el.addEventListener("pointerup", event => { if (mine(el, event)) finish(true); }, options);
      for (const name of ["pointercancel", "lostpointercapture"]) el.addEventListener(name, event => { if (mine(el, event)) finish(false); }, options);
      el.addEventListener("dblclick", () => { if (isActive(el)) { finish(false); control.reset(); } }, options);
      el.addEventListener("keydown", event => {
        if (event.key === "Escape") { finish(false); return; }
        if (!isActive(el) || active) return;
        if (["Home", "End", "Enter"].includes(event.key)) {
          event.preventDefault();
          update(event.key === "Home" ? minSize : event.key === "End" ? cap : currentSize());
          persist(); return;
        }
        const direction = { ArrowRight: 1, ArrowUp: 1, ArrowLeft: -1, ArrowDown: -1 }[event.key];
        if (!direction) return;
        event.preventDefault();
        update(currentSize() + direction * 4);
        persist();
      }, options);
    }
    window.addEventListener?.("blur", () => finish(false), options);
    options.signal?.addEventListener("abort", () => finish(false), { once: true });
    const control = {
      suspend() { finish(false, false); },
      isActive() { return !!active; },
      hasPreferred() { return preferred !== null; },
      value(fallback, width, height) {
        cap = Math.max(1, Math.min(maxSize, width - 24, height - 24));
        const value = Math.min(preferred ?? fallback, cap);
        // A grip shared by two controls reports only the one it drives now.
        for (const el of grips) {
          if (!isActive(el)) continue;
          el.setAttribute("aria-valuemin", String(Math.min(minSize, cap)));
          el.setAttribute("aria-valuemax", String(cap));
          el.setAttribute("aria-valuenow", String(Math.round(value)));
        }
        return value;
      },
      reset() {
        preferred = null;
        try { window.localStorage.removeItem(key); } catch (_) { /* Storage may be unavailable. */ }
        changed();
      }
    };
    return control;
  }

  // geometry(S, deps, activeVrmRenderMode) binds the placement helpers to one stage.
  function create(S, deps, activeVrmRenderMode) {
    function applyLaptopHitStyle(hidden, x, y, w, h, source) {
      if (hidden) {
        S.lastLaptopHitBox = null;
        if (!S.lastLaptopHitStyle.hidden) {
          S.laptopHit.hidden = true;
          S.lastLaptopHitStyle.hidden = true;
        }
        return;
      }
      const lStr = x + "px", tStr = y + "px", wStr = w + "px", hStr = h + "px";
      if (S.lastLaptopHitStyle.hidden) { S.laptopHit.hidden = false; S.lastLaptopHitStyle.hidden = false; }
      if (S.lastLaptopHitStyle.left !== lStr) { S.laptopHit.style.left = lStr; S.lastLaptopHitStyle.left = lStr; }
      if (S.lastLaptopHitStyle.top !== tStr) { S.laptopHit.style.top = tStr; S.lastLaptopHitStyle.top = tStr; }
      if (S.lastLaptopHitStyle.width !== wStr) { S.laptopHit.style.width = wStr; S.lastLaptopHitStyle.width = wStr; }
      if (S.lastLaptopHitStyle.height !== hStr) { S.laptopHit.style.height = hStr; S.lastLaptopHitStyle.height = hStr; }
      if (S.lastLaptopHitStyle.source !== source) { S.laptopHit.dataset.source = source; S.lastLaptopHitStyle.source = source; }
      S.lastLaptopHitBox = { x, y, width: w, height: h, source };
    }

    function syncLaptopHit(boundsOverride) {
      syncLaptopHitBox(boundsOverride);
      syncUnreadPop();
    }

    // The unread pop rides right of the laptop hit-zone (Option C mockup: 9px
    // gap, tail aimed at the lid's upper half). It never overlaps that zone:
    // when the right side is too narrow it lifts above the laptop instead, and
    // its top stays clear of the bottom gear/grip band.
    function syncUnreadPop() {
      const pop = S.unreadPop;
      if (!pop) return;
      const box = S.lastLaptopHitBox;
      const st = S.lastUnreadPopStyle;
      const hide = () => { if (!st.hidden) { pop.hidden = true; st.hidden = true; } };
      if (!box || !(S.unreadCount > 0) || S.hit.hidden) return hide();
      const hitW = S.laptopHitArea.w, hitH = S.laptopHitArea.h;
      const w = S.unreadCount > 9 ? UNREAD_POP_WIDE_W : UNREAD_POP_W;
      const maxTop = Math.max(UNREAD_POP_INSET, hitH - UNREAD_POP_H - UNREAD_POP_FOOTER);
      let side = "right";
      let left = box.x + box.width + UNREAD_POP_GAP;
      let top = clamp(box.y + Math.round(box.height * 0.42) - Math.round(UNREAD_POP_H / 2), UNREAD_POP_INSET, maxTop);
      if (left + w > hitW - UNREAD_POP_INSET) {
        side = "top";
        left = clamp(box.x + box.width - w, UNREAD_POP_INSET, Math.max(UNREAD_POP_INSET, hitW - w - UNREAD_POP_INSET));
        top = box.y - UNREAD_POP_H - 6;
        // No room above either: hide rather than cover the laptop trigger;
        // the next layout pass re-places it once the slot grows.
        if (top < UNREAD_POP_INSET) return hide();
      }
      const lStr = Math.round(left) + "px", tStr = Math.round(top) + "px";
      if (st.left !== lStr) { pop.style.left = lStr; st.left = lStr; }
      if (st.top !== tStr) { pop.style.top = tStr; st.top = tStr; }
      if (st.side !== side) { pop.dataset.side = side; st.side = side; }
      if (st.hidden) { pop.hidden = false; st.hidden = false; }
    }

    function syncLaptopHitBox(boundsOverride) {
      if (S.hit.hidden || !deps.isVrm() || !S.vrmRailVisible || activeVrmRenderMode() === "roam") {
        applyLaptopHitStyle(true, 0, 0, 0, 0, "");
        return;
      }
      const hitW = Math.max(0, Math.round(S.bodyBox.width > 0 ? S.bodyBox.width : Math.max(0, Math.round(S.size) - VRM_SPLITTER_TRIM_PX)));
      const hitH = Math.max(0, Math.round(S.bodyBox.height > 0 ? S.bodyBox.height : S.vrmHeight));
      S.laptopHitArea.w = hitW;
      S.laptopHitArea.h = hitH;
      if (hitW < 24 || hitH < 24) {
        applyLaptopHitStyle(true, 0, 0, 0, 0, "");
        return;
      }
      const b = boundsOverride !== undefined ? boundsOverride : S.rig?.getLaptopBounds?.();
      if (b && Number.isFinite(b.width) && Number.isFinite(b.height) && b.width > 0 && b.height > 0) {
        const pad = 4;
        const rawX = Number.isFinite(b.viewportX) && Number.isFinite(S.bodyBox.x) ? Math.round(b.viewportX - S.bodyBox.x) : Math.round(b.x || 0);
        const rawY = Number.isFinite(b.viewportY) && Number.isFinite(S.bodyBox.y) ? Math.round(b.viewportY - S.bodyBox.y) : Math.round(b.y || 0);
        const x1 = clamp(rawX - pad, 0, Math.max(0, hitW - 24));
        const y1 = clamp(rawY - pad, 0, Math.max(0, hitH - 20));
        const x2 = clamp(rawX + Math.round(b.width) + pad, x1 + 24, hitW);
        const y2 = clamp(rawY + Math.round(b.height) + pad, y1 + 20, hitH);
        applyLaptopHitStyle(false, x1, y1, x2 - x1, y2 - y1, "projected");
        return;
      }
      const fw = Math.min(hitW, Math.max(48, Math.round(hitW * 0.64)));
      const fh = Math.min(hitH, Math.max(32, Math.round(hitH * 0.24)));
      applyLaptopHitStyle(false, Math.round((hitW - fw) * 0.5), Math.max(0, hitH - fh - 2), fw, fh, "fallback");
    }

    function hitTestVrmPoint(clientX, clientY) {
      if (!deps.isVrm() || !S.vrmRailVisible || S.hit.hidden) return null;
      if (!Number.isFinite(clientX) || !Number.isFinite(clientY)) return null;
      const mode = activeVrmRenderMode();
      const bounds = S.rig?.getCharacterBounds?.();
      if (!bounds || !Number.isFinite(bounds.width) || !Number.isFinite(bounds.height) ||
          bounds.width <= 0 || bounds.height <= 0) {
        return mode === "roam" ? null : "messenger";
      }
      if (Number.isFinite(bounds.viewportX) && Number.isFinite(bounds.viewportY)) {
        const inside = clientX >= bounds.viewportX && clientX <= bounds.viewportX + bounds.width &&
          clientY >= bounds.viewportY && clientY <= bounds.viewportY + bounds.height;
        return inside ? "character" : (mode === "roam" ? null : "messenger");
      }
      if (!Number.isFinite(bounds.x) || !Number.isFinite(bounds.y)) return mode === "roam" ? null : "messenger";
      const bx = Number.isFinite(S.bodyBox.x) ? S.bodyBox.x : S.home.x - S.size / 2;
      const by = Number.isFinite(S.bodyBox.y) ? S.bodyBox.y : S.home.y - S.vrmHeight;
      const lx = clientX - bx;
      const ly = clientY - by;
      const inside = lx >= bounds.x && lx <= bounds.x + bounds.width &&
        ly >= bounds.y && ly <= bounds.y + bounds.height;
      return inside ? "character" : (mode === "roam" ? null : "messenger");
    }

    function isPointInCompanionSlot(clientX, clientY) {
      if (!Number.isFinite(clientX) || !Number.isFinite(clientY) || S.hit.hidden) return false;
      if (!Number.isFinite(S.bodyBox.x) || !Number.isFinite(S.bodyBox.y) || !(S.bodyBox.width > 0) || !(S.bodyBox.height > 0)) return false;
      return clientX >= S.bodyBox.x && clientX <= S.bodyBox.x + S.bodyBox.width &&
        clientY >= S.bodyBox.y && clientY <= S.bodyBox.y + S.bodyBox.height;
    }

    return { applyLaptopHitStyle, syncLaptopHit, syncUnreadPop, syncLaptopHitBox, hitTestVrmPoint, isPointInCompanionSlot };
  }

  C.stageGeometry = { create };
  Object.assign(C, { resizeControl });
})(window.WsCompanion);
