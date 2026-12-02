(function (C) {
  "use strict";

  // ============================================================================
  // Companion Stage Dock, Resize, Breakout Geometry, Hit-Boxes & Interactions
  // ============================================================================

  const { clamp } = C;
  const { RAIL_MIN_WIDTH, VRM_SPLITTER_TRIM_PX, tOr } = C.stageInternals;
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
    function finish(commit) {
      if (!active) return;
      const previous = active.preferred, id = active.id, el = active.el;
      if (commit) flush();
      else { if (frame) cancelAnimationFrame(frame); frame = 0; pending = null; preferred = previous; }
      active = null;
      root?.removeAttribute?.("data-companion-resizing");
      el.releasePointerCapture?.(id);
      changed();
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

  function create(S, deps) {
    let controls = null;
    let vrmSizing = null, bay = null;
    let railResize = null;
    let railChanges = null;
    let observed = [];
    let lastHitW = "", lastHitH = "", lastHitTransform = "";
    let lastSlotLeft = "", lastSlotTop = "", lastSlotW = "", lastSlotH = "";
    let lastBodyHit = "", bodyDown = null, lastTipX = "", lastTipY = "";

    function isDockedVrm() {
      return deps.isVrm() && S.vrmRailVisible && !S.hit.hidden;
    }

    // Docked rail: the empty slot around the character stays pointer-events:
    // none so .rlist rows beside it stay clickable; only a pointer over the
    // silhouette sets data-body-hit, which lets CSS hand the body the click.
    // keepDown: a touch release clears the hover before its click resolves.
    // A touch/pen lift fires pointerup, pointerout and pointerleave before that
    // click, so none of them may disarm the press.
    const isLift = event => !!event?.pointerType && event.pointerType !== "mouse";
    const stamp = e => e.timeStamp ?? performance.now(), drift = (e, d) => Math.hypot(e.clientX - d.x, e.clientY - d.y);
    // Touch adjustment moves only the click: the press's own pointer drifting
    // >6px is a drag. A release refreshes the press's short lifetime.
    function trackDown(event, up) {
      const d = bodyDown;
      if (!d || (d.id != null && event.pointerId !== d.id)) return;
      if (drift(event, d) > 6) bodyDown = null; else if (up) d.at = stamp(event);
    }
    function setBodyHit(on, keepDown) {
      if (!on && !keepDown) bodyDown = null;
      const next = on ? "1" : "0";
      if (next === lastBodyHit) return;
      lastBodyHit = next;
      if (on) placeBodyTip();
      S.node.dataset.bodyHit = next;
    }

    // The silhouette claims only what would land on the rail behind it: never
    // a scrim, popover, menu, dialog, the messenger or another companion control.
    const OVERLAYS = ".rpop, dialog, [role=dialog], [role=menu], #gmenu, #companion-messenger, .ws-cm-popup, #workflow-settings, .frames";
    function isRailBehind(el) {
      if (!el || deps.isModalDimActive()) return false;
      if (isCompanionTarget(el)) return isCharacterSurfaceTarget(el);
      return !!(S.rail?.contains?.(el) || el.contains?.(S.rail)) && !el.closest?.(OVERLAYS);
    }

    // The hover pill sits above the head: anchor it from the cached bounds
    // (hit-local, no layout read) once per hover entry, writing only changes.
    function placeBodyTip() {
      const b = S.rig?.getCharacterBounds?.(), box = S.bodyBox;
      if (!b) return;
      const view = Number.isFinite(b.viewportX) && Number.isFinite(b.viewportY);
      const lx = view ? b.viewportX - box.x : b.x, ly = view ? b.viewportY - box.y : b.y;
      if (![lx, ly, b.width].every(Number.isFinite)) return;
      const x = Math.round(lx + b.width / 2) + "px", y = Math.round(ly) + "px";
      const style = S.character.style;
      if (x !== lastTipX) { style?.setProperty?.("--companion-tip-x", x); lastTipX = x; }
      if (y !== lastTipY) { style?.setProperty?.("--companion-tip-y", y); lastTipY = y; }
    }

    function syncBodyLabel(isOpen) {
      const label = isOpen ? tOr("js.companion.messenger.body_close", "Close messenger") : tOr("js.companion.messenger.body_open", "Open messenger");
      S.character.dataset.tip = label;
      S.character.setAttribute("aria-label", label);
      if (lastBodyHit === "1") placeBodyTip();
    }

    function syncBodyHit(clientX, clientY, target) {
      const area = isDockedVrm() && isPointInCompanionSlot(clientX, clientY) ? hitTestVrmPoint(clientX, clientY) : null;
      setBodyHit(area === "character" && isRailBehind(target));
      return area;
    }

    // railDocked answers whether the rail stands as a column the slot can
    // live in: from 1600px with the rail expanded, and on Home at every width
    // (data-home-rail, dashboard-home-rail.css docks the rail open there).
    function railDocked(vw) {
      if (S.root?.getAttribute?.("data-rail-collapsed") === "true") return false;
      if (S.root?.hasAttribute?.("data-home-rail")) return true;
      return vw >= RAIL_MIN_WIDTH && (!S.wideMq || S.wideMq.matches) && S.root?.getAttribute?.("data-rail-collapsed") !== "true";
    }

    function setOverlayVisible(visible) {
      const hidden = !visible;
      S.stageOverlay.hidden = hidden;
      S.hit.hidden = hidden;
      S.dock.hidden = hidden;
      S.grip.hidden = hidden;
      bay?.show(visible);
    }

    // The messenger entry's rect while it shows (no docked body), otherwise
    // null so the rail slot or character anchors the popup.
    function narrowEntryRect() {
      if (S.entry && typeof S.entry.anchorRect === "function") return S.entry.anchorRect();
      if (typeof S.narrowBtn?.getBoundingClientRect !== "function") return null;
      const r = S.narrowBtn.getBoundingClientRect();
      return r && r.width > 0 && r.height > 0 ? r : null;
    }

    function syncSlotVars(left, top, width, height) {
      const lStr = left + "px", tStr = top + "px", wStr = width + "px", hStr = height + "px";
      if (lStr !== lastSlotLeft) { S.node.style.setProperty("--companion-slot-left", lStr); lastSlotLeft = lStr; }
      if (tStr !== lastSlotTop) { S.node.style.setProperty("--companion-slot-top", tStr); lastSlotTop = tStr; }
      if (wStr !== lastSlotW) { S.node.style.setProperty("--companion-slot-width", wStr); lastSlotW = wStr; }
      if (hStr !== lastSlotH) { S.node.style.setProperty("--companion-slot-height", hStr); lastSlotH = hStr; }
    }

    function placeMenu() {
      if (S.menu.hidden) return;
      controls.measure();
      const rightEdge = S.position.x + (S.bodyBox.width || S.size) / 2 + 6;
      const bottomEdge = (Number.isFinite(S.bodyBox.y) ? S.bodyBox.y : S.position.y - S.vrmHeight) + (S.bodyBox.height || S.vrmHeight);
      controls.place(rightEdge, bottomEdge, S.vw, S.vh);
    }

    function activeVrmRenderMode() {
      return S.rig?.getRenderMode?.() || S.rig?.getRenderMetrics?.()?.mode || "docked";
    }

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

    function abortVrmBreakout(reason) {
      if (!deps.isVrm()) return false;
      const was = !!S.rig?.abortBreakout?.(reason);
      S.vrmBreakoutActive = false;
      S.node.dataset.renderMode = "docked";
      if (S.vrmRailVisible && S.size > 0 && S.vrmHeight > 0) {
        S.bodyBox.width = Math.max(0, Math.round(S.size) - VRM_SPLITTER_TRIM_PX);
        S.bodyBox.height = S.vrmHeight;
        S.bodyBox.x = S.home.x - S.size / 2;
        S.bodyBox.y = S.home.y - S.vrmHeight;
        const wStr = S.bodyBox.width + "px", hStr = S.bodyBox.height + "px";
        const tStr = "translate3d(" + S.bodyBox.x + "px," + S.bodyBox.y + "px,0) rotate(0rad) scale(1,1)";
        if (wStr !== lastHitW) { S.hit.style.width = wStr; lastHitW = wStr; }
        if (hStr !== lastHitH) { S.hit.style.height = hStr; lastHitH = hStr; }
        if (tStr !== lastHitTransform) { S.hit.style.transform = tStr; lastHitTransform = tStr; }
      }
      syncLaptopHit();
      return was;
    }

    function resetSize() {
      vrmSizing.reset();
      controls.close();
    }

    function setHitArea(area) {
      const next = area || "";
      if (S.hitArea === next) return;
      S.hitArea = next;
      if (next) S.hit.dataset.area = next;
      else S.hit.removeAttribute("data-area");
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

    function isCharacterSurfaceTarget(el) {
      return !!(el && (el === S.character || S.character.contains(el) || el === S.hit));
    }

    function trackVrmPointerMove(event) {
      if (!S.vrmPointer || (Number.isFinite(S.vrmPointer.id) && event.pointerId !== S.vrmPointer.id)) return;
      if (!S.vrmPointer.moved && Math.hypot(event.clientX - S.vrmPointer.startX, event.clientY - S.vrmPointer.startY) > 6) {
        S.vrmPointer.moved = true;
      }
    }

    function finishVrmPointerUp(event) {
      if (!S.vrmPointer || (Number.isFinite(S.vrmPointer.id) && event.pointerId !== S.vrmPointer.id)) return;
      const endX = Number.isFinite(event.clientX) ? event.clientX : S.vrmPointer.startX;
      const endY = Number.isFinite(event.clientY) ? event.clientY : S.vrmPointer.startY;
      const dist = Math.hypot(endX - S.vrmPointer.startX, endY - S.vrmPointer.startY);
      S.lastVrmPointer = {
        moved: S.vrmPointer.moved || dist > 6,
        downArea: S.vrmPointer.downArea,
        button: S.vrmPointer.button
      };
      S.vrmPointer = null;
    }

    function cancelVrmPointer(event) {
      bodyDown = null;
      if (!S.vrmPointer || (Number.isFinite(S.vrmPointer.id) && event.pointerId !== S.vrmPointer.id)) return;
      S.vrmPointer = null;
      S.lastVrmPointer = { moved: true, downArea: null, button: 0 };
    }

    function isCompanionTarget(el) {
      return !!(el && el !== S.node && S.node.contains(el));
    }

    function isPointInCompanionSlot(clientX, clientY) {
      if (!Number.isFinite(clientX) || !Number.isFinite(clientY) || S.hit.hidden) return false;
      if (!Number.isFinite(S.bodyBox.x) || !Number.isFinite(S.bodyBox.y) || !(S.bodyBox.width > 0) || !(S.bodyBox.height > 0)) return false;
      return clientX >= S.bodyBox.x && clientX <= S.bodyBox.x + S.bodyBox.width &&
        clientY >= S.bodyBox.y && clientY <= S.bodyBox.y + S.bodyBox.height;
    }

    function setCompanionHover(next) {
      const flag = !!next;
      if (S.companionHover === flag) return;
      S.companionHover = flag;
      S.node.dataset.hover = flag ? "1" : "0";
      if (deps.isVrm() && S.vrmRailVisible) {
        deps.markVrmActivity();
        deps.schedule();
      }
    }

    // clearRailDock also drops the messenger entry's hold on the slot, then
    // lets the entry take it back while no VRM can dock there.
    function clearRailDock() {
      S.rail?.removeAttribute("data-companion-dock");
      S.rail?.style.removeProperty("--companion-slot");
      const slotEl = S.rail?.querySelector("#rail-companion-slot");
      if (slotEl) {
        slotEl.hidden = true;
        if (slotEl.dataset) delete slotEl.dataset.companionEntry;
      }
      S.entry?.refresh?.();
    }

    function hideVrmForNarrow() {
      abortVrmBreakout(S.root?.getAttribute?.("data-rail-collapsed") === "true" ? "rail-collapsed" : "narrow-viewport");
      clearRailDock();
      S.vrmRailVisible = false;
      S.vrmPointer = null;
      S.lastVrmPointer = null;
      bodyDown = null;
      setHitArea("");
      setBodyHit(false);
      S.node.dataset.dock = "hidden";
      S.node.dataset.avoiding = "0";
      S.entry?.refresh?.();
      setOverlayVisible(false);
      syncLaptopHit();
      controls.close();
      if (S.decoration) S.decoration.hidden = true;
      deps.signals.clearDialogue();
      S.alertCtrl?.hide?.();
      if (S.frame) { cancelAnimationFrame(S.frame); S.frame = 0; }
      if (S.idleTimer) { clearTimeout(S.idleTimer); S.idleTimer = 0; }
      S.last = 0;
      S.lastVrmRenderAt = -Infinity;
      S.rig?.pause?.();
    }

    function computeRailVrmHeight(railRect) {
      const railH = Math.max(0, railRect?.height || S.vh);
      let targetH = clamp(Math.round(S.vh * 0.255), 184, 256);
      if (railH > 0) {
        targetH = Math.min(targetH, Math.max(152, Math.round(railH * 0.34)));
      }
      return Math.round(targetH);
    }

    function layout() {
      S.dirty = false;
      S.markedRid = undefined;
      S.vw = window.innerWidth;
      S.vh = window.innerHeight;
      S.dpr = window.devicePixelRatio || 1;
      S.frameBox = S.frameElement?.getBoundingClientRect();
      if (!S.menu.hidden) controls.measure();
      if (!deps.isVrm()) {
        clearRailDock();
        S.vrmRailVisible = false;
        setBodyHit(false);
        setOverlayVisible(false);
        S.node.dataset.dock = "hidden";
        S.node.dataset.avoiding = "0";
        S.home = { x: 0, y: 0, vrm: false, rail: false, hidden: true, avoiding: false };
        S.entry?.refresh?.();
        syncLaptopHit();
        return;
      }
      const wide = railDocked(S.vw);
      const railRect = S.rail?.getBoundingClientRect();
      const slotEl = S.rail?.querySelector("#rail-companion-slot");
      const railStyle = S.rail && typeof getComputedStyle === "function" ? getComputedStyle(S.rail) : null;
      const railShown = !!(wide && S.rail && slotEl && railRect && railRect.width > 0 && railRect.height > 0 &&
        (!railStyle || (railStyle.visibility !== "hidden" && railStyle.display !== "none")));
      if (!railShown) {
        hideVrmForNarrow();
        S.home = { x: 0, y: 0, vrm: true, rail: false, hidden: true, avoiding: false };
        return;
      }
      const wasVisible = S.vrmRailVisible;
      S.vrmRailVisible = true;
      const defaultH = computeRailVrmHeight(railRect);
      const maxRailH = Math.max(152, Math.min(360, Math.round((railRect?.height || S.vh) * 0.48)));
      const targetH = Math.round(vrmSizing.value(defaultH, Math.max(S.vw, 400), maxRailH + 24));
      const slotCss = targetH + "px";
      if (S.rail.style.getPropertyValue("--companion-slot") !== slotCss) S.rail.style.setProperty("--companion-slot", slotCss);
      if (S.rail.dataset.companionDock !== "rail-slot") S.rail.dataset.companionDock = "rail-slot";
      if (slotEl.hidden) slotEl.hidden = false;
      const slotRect = slotEl.getBoundingClientRect();
      const nextW = Math.max(160, Math.round(slotRect.width || railRect.width));
      const nextH = Math.max(140, Math.round(vrmSizing.hasPreferred() ? targetH : (slotRect.height || targetH)));
      const nextVw = Math.max(64, Math.round(S.vw));
      const nextVh = Math.max(64, Math.round(S.vh));
      const nextDpr = Math.min(S.dpr, 2);
      const anchorLeft = Number.isFinite(slotRect.left) && slotRect.width > 0 ? slotRect.left : railRect.left;
      const anchorBottom = Number.isFinite(slotRect.bottom) && slotRect.height > 0 ? slotRect.bottom : railRect.bottom;
      const anchorTop = anchorBottom - nextH;
      const prevHomeX = S.home.x;
      const prevHomeY = S.home.y;
      let slotChanged = false;
      S.size = nextW;
      S.vrmHeight = nextH;
      const viewportChanged = nextVw !== S.lastVrmVw || nextVh !== S.lastVrmVh || nextDpr !== S.lastVrmDpr;
      const anchorChanged = nextW !== S.lastVrmW || nextH !== S.lastVrmH ||
        !Number.isFinite(S.lastVrmAnchorLeft) || Math.abs(anchorLeft - S.lastVrmAnchorLeft) > 0.5 ||
        !Number.isFinite(S.lastVrmAnchorTop) || Math.abs(anchorTop - S.lastVrmAnchorTop) > 0.5;
      if (typeof S.rig?.setViewport === "function" && typeof S.rig?.setAnchorRect === "function") {
        if (viewportChanged) {
          S.lastVrmVw = nextVw;
          S.lastVrmVh = nextVh;
          S.lastVrmDpr = nextDpr;
          S.rig.setViewport(nextVw, nextVh, nextDpr);
          slotChanged = true;
        }
        if (anchorChanged) {
          S.lastVrmW = nextW;
          S.lastVrmH = nextH;
          S.lastVrmAnchorLeft = anchorLeft;
          S.lastVrmAnchorTop = anchorTop;
          S.rig.setAnchorRect({ left: anchorLeft, top: anchorTop, width: nextW, height: nextH });
          slotChanged = true;
        }
      } else if (nextW !== S.lastVrmW || nextH !== S.lastVrmH || nextDpr !== S.lastVrmDpr) {
        S.lastVrmW = nextW;
        S.lastVrmH = nextH;
        S.lastVrmDpr = nextDpr;
        S.rig?.resize?.(S.size, S.vrmHeight, nextDpr);
        slotChanged = true;
      }
      S.home = { x: anchorLeft + S.size / 2, y: anchorBottom, vrm: true, rail: true, hidden: false, avoiding: false };
      if (Math.abs(S.home.x - prevHomeX) > 0.5 || Math.abs(S.home.y - prevHomeY) > 0.5) slotChanged = true;
      S.position.x = S.home.x;
      S.position.y = S.home.y;
      S.node.dataset.dock = "rail-slot";
      S.node.dataset.avoiding = "0";
      if (!wasVisible) S.entry?.refresh?.();
      if (slotChanged && wasVisible && !S.doc.hidden) {
        deps.markVrmActivity();
        S.lastVrmRenderAt = -Infinity;
      }
      if (!wasVisible) {
        setOverlayVisible(true);
        if (!S.doc.hidden) {
          S.rig?.resume?.();
          deps.markVrmActivity();
        }
      }
      const slotTrimW = Math.max(0, Math.round(S.size) - VRM_SPLITTER_TRIM_PX);
      const slotTop = anchorBottom - S.vrmHeight;
      syncSlotVars(anchorLeft, slotTop, slotTrimW, S.vrmHeight);
      if (S.latestPhoneSnap && !C.reflex?.suppressPhoneSnapshot?.(S.latestPhoneSnap)) S.rig?.setPhoneState?.(S.latestPhoneSnap);
      if (slotChanged || !wasVisible) {
        S.bodyBox.width = slotTrimW;
        S.bodyBox.height = S.vrmHeight;
        S.bodyBox.x = anchorLeft;
        S.bodyBox.y = slotTop;
        syncLaptopHit();
      }
      window.WsCompanionMessenger?.reposition?.();
      bay?.layout(railRect);
    }

    function invalidated() {
      S.dirty = true;
      if (deps.isVrm() && !S.doc.hidden && !S.cancel.signal.aborted) {
        const wideNow = railDocked(window.innerWidth);
        if (wideNow !== S.vrmRailVisible) {
          layout();
        }
      }
      // The slot rect is read once, in the scheduled frame: S.dirty makes
      // animate() run layout(), which reads it after the switch's style writes
      // and marks the activity (slotChanged), so a switch burst forces no layout here.
      deps.schedule();
    }

    function observeRailLayout() {
      const nodes = S.rail ? [S.rail, ...S.rail.querySelectorAll(".rail-session-panel, .rlist, .rfoot, .rws-unreg, #rail-companion-slot")] : [];
      if (nodes.length === observed.length && nodes.every((item, i) => item === observed[i])) return;
      railResize.disconnect();
      nodes.forEach(el => railResize.observe(el));
      observed = nodes;
    }

    function measureCharacter() {
      if (activeVrmRenderMode() === "roam") {
        const cb = S.rig?.getCharacterBounds?.();
        if (cb && Number.isFinite(cb.viewportX) && Number.isFinite(cb.viewportY) && cb.width > 0 && cb.height > 0) {
          S.bodyBox.x = cb.viewportX;
          S.bodyBox.y = cb.viewportY;
          S.bodyBox.width = cb.width;
          S.bodyBox.height = cb.height;
          return;
        }
      }
      // Trim 4px on the right so Variant D .rail-splitter (left: calc(--rail-w - 4px)) is never blocked.
      S.bodyBox.width = Math.max(0, Math.round(S.size) - VRM_SPLITTER_TRIM_PX);
      S.bodyBox.height = S.vrmHeight;
      S.bodyBox.x = S.position.x - S.size / 2;
      S.bodyBox.y = S.position.y - S.vrmHeight;
    }

    function placeCharacter(seconds, extra) {
      S.rig.setGaze?.(S.gaze);
      S.view.render(seconds, S.gaze, null, extra);
      // Re-read bodyBox after view.render so a natural roam->docked or modalDim
      // transition inside coLead.step() updates hit geometry on the exact same frame.
      const { x, y, width, height } = S.bodyBox;
      const wStr = width + "px";
      const hStr = height + "px";
      const tStr = "translate3d(" + x + "px," + y + "px,0) rotate(0rad) scale(1,1)";
      if (wStr !== lastHitW) { S.hit.style.width = wStr; lastHitW = wStr; }
      if (hStr !== lastHitH) { S.hit.style.height = hStr; lastHitH = hStr; }
      if (tStr !== lastHitTransform) { S.hit.style.transform = tStr; lastHitTransform = tStr; }
      controls.place(S.position.x + width / 2 + 6, y + height, S.vw, S.vh);
    }

    function captureCursor() {
      S.frameInput?.abort();
      S.frameInput = null;
      const body = S.frameElement?.contentDocument;
      if (S.doc.hidden || !body) return;
      S.frameInput = new AbortController();
      body.addEventListener("pointermove", event => {
        S.cursorSeen = true;
        S.cursor.x = event.clientX + (S.frameBox?.left || 0);
        S.cursor.y = event.clientY + (S.frameBox?.top || 0);
        setCompanionHover(false);
        if (deps.isVrm() && S.vrmRailVisible) {
          deps.markVrmActivity();
          deps.schedule();
        }
      }, { signal: S.frameInput.signal, passive: true });
    }

    function trackFrame(element) {
      S.frameElement = element;
      S.frameBox = element?.getBoundingClientRect();
      captureCursor();
    }

    function returnHome() {
      abortVrmBreakout("return-home");
      S.runner.clear();
      deps.signals.clearDialogue();
      controls.close();
      invalidated();
    }

    // A body click both knocks and toggles the messenger, on open and close alike.
    function activateBody(fxX, fxY) {
      controls.close();
      deps.markVrmActivity();
      deps.signals.knockBody(fxX, fxY);
      window.WsCompanionMessenger?.toggle?.(S.character);
      deps.schedule();
    }

    function bindLayout(menuControls) {
      controls = menuControls;
      const docked = () => deps.isVrm() && S.vrmRailVisible && railDocked(S.vw) && S.root?.getAttribute?.("data-rail-collapsed") !== "true";
      const resized = () => { deps.markVrmActivity(); invalidated(); };
      bay = C.stageBay?.create(S, { docked, changed: resized }) || null;
      vrmSizing = resizeControl(bay ? [S.grip, S.crown] : S.grip, S.options, () => S.vrmHeight, resized, {
        key: "ws.companion.vrmHeight",
        min: 152,
        max: 360,
        verticalOnly: true,
        track: C.stageBay?.TRACK,
        active: el => docked() && (!bay || bay.drivesVrm(el))
      });
      railResize = new ResizeObserver(invalidated);
      railChanges = new MutationObserver(() => {
        if (deps.isModalDimActive()) { abortVrmBreakout("modal-dim"); setBodyHit(false); }
        observeRailLayout();
        invalidated();
      });
      if (S.rail) {
        railChanges.observe(S.rail, { childList: true, subtree: true, attributes: true, attributeFilter: ["open", "class"] });
        S.rail.addEventListener("scroll", event => { if (!event.target?.closest?.("#rlist")) invalidated(); }, { ...S.options, capture: true });
        S.rail.addEventListener("transitionend", invalidated, S.options);
        observeRailLayout();
      }
      railChanges.observe(S.root, { attributes: true, attributeFilter: ["class", "data-rail-collapsed", "data-fdim", "data-home-rail"] });
      window.addEventListener("resize", invalidated, S.options);
      S.wideMq?.addEventListener?.("change", invalidated, S.options);

      S.doc.addEventListener("visibilitychange", () => {
        captureCursor();
        if (S.doc.hidden) {
          abortVrmBreakout("hidden");
          cancelAnimationFrame(S.frame);
          if (S.idleTimer) { clearTimeout(S.idleTimer); S.idleTimer = 0; }
          S.frame = 0;
          S.last = 0;
          S.lastVrmRenderAt = -Infinity;
          deps.signals.clearDialogue();
          S.alertCtrl?.hide?.();
          S.rig?.pause?.();
        } else {
          if (deps.isVrm() && S.vrmRailVisible) {
            S.rig?.resume?.();
            deps.markVrmActivity();
          }
          invalidated();
        }
      }, S.options);
      S.node.addEventListener("pointerover", event => {
        if (isCompanionTarget(event.target)) setCompanionHover(true);
      }, { ...S.options, passive: true });
      S.node.addEventListener("pointerout", event => {
        if (isCompanionTarget(event.relatedTarget)) return;
        setBodyHit(false, isLift(event));
        if (!isPointInCompanionSlot(event.clientX, event.clientY)) {
          setCompanionHover(false);
          setHitArea("");
        }
      }, { ...S.options, passive: true });
      S.doc.addEventListener("pointermove", event => {
        if (vrmSizing?.isActive() || bay?.resizing()) return;
        S.cursorSeen = true;
        S.cursor.x = event.clientX;
        S.cursor.y = event.clientY;
        trackVrmPointerMove(event);
        trackDown(event);
        setCompanionHover(isCompanionTarget(event.target) || isPointInCompanionSlot(event.clientX, event.clientY));
        if (deps.isVrm() && S.vrmRailVisible) {
          const area = syncBodyHit(event.clientX, event.clientY, event.target);
          setHitArea(area === "character" || isCharacterSurfaceTarget(event.target) ? area : "");
          deps.markVrmActivity();
          deps.schedule();
        } else {
          setBodyHit(false);
          setHitArea("");
        }
      }, { ...S.options, passive: true });
      // A press refreshes data-body-hit before its click resolves, so a touch
      // tap or a click under a stale hover still lands on the silhouette.
      S.doc.addEventListener("pointerdown", event => {
        bodyDown = null;
        if (event.button !== 0 || !isDockedVrm()) return;
        syncBodyHit(event.clientX, event.clientY, event.target);
        // A tap on the body itself is armed too: its lift drops the hover, so
        // the click may land on the row beneath instead of the body.
        if (lastBodyHit === "1" && (isLift(event) || !isCompanionTarget(event.target))) bodyDown = { x: event.clientX, y: event.clientY, lift: isLift(event), id: event.pointerId, at: stamp(event) };
      }, { ...S.options, capture: true, passive: true });
      // That press began on a rail row. The click then targets the common
      // ancestor (mouse: the release hit the body) or stays on the row (a touch
      // tap); either way route it to the body and keep the row's default off.
      S.doc.addEventListener("click", event => {
        const down = bodyDown;
        bodyDown = null;
        // A keyboard click (detail 0) or a stale press is never the body's.
        if (!down || event.detail === 0 || stamp(event) - down.at > 600 || !isDockedVrm() || (event.button ?? 0) !== 0 || isCompanionTarget(event.target) || !isRailBehind(event.target)) return;
        // Touch adjustment snaps a tap's click onto a nearby rail control's
        // center, so a lift is judged at its press; a mouse >6px is a drag.
        if (drift(event, down) > (down.lift ? 48 : 6)) return;
        const x = down.lift ? down.x : event.clientX, y = down.lift ? down.y : event.clientY;
        if (hitTestVrmPoint(x, y) !== "character") return;
        event.preventDefault();
        event.stopPropagation();
        activateBody(x, y);
      }, { ...S.options, capture: true });
      // A touch has no hover to leave: release the silhouette on lift so the
      // next swipe over it scrolls #rlist (the tap's click still routes).
      S.doc.addEventListener("pointerup", event => {
        finishVrmPointerUp(event);
        trackDown(event, true);
        if (isLift(event)) setBodyHit(false, true);
      }, { ...S.options, passive: true });
      S.doc.addEventListener("contextmenu", () => { bodyDown = null; }, S.options);
      S.doc.addEventListener("pointercancel", event => {
        cancelVrmPointer(event);
        if (isLift(event)) setBodyHit(false);
      }, { ...S.options, passive: true });
      S.doc.documentElement?.addEventListener?.("pointerleave", event => {
        setCompanionHover(false);
        setHitArea("");
        setBodyHit(false, isLift(event));
      }, { ...S.options, passive: true });
      // The captured silhouette must not swallow the wheel: scroll the rail list.
      S.character.addEventListener("wheel", event => {
        if (!isDockedVrm() || activeVrmRenderMode() === "roam") return;
        const list = S.rail?.querySelector?.("#rlist");
        if (typeof list?.scrollBy !== "function") return;
        event.preventDefault();
        const unit = event.deltaMode === 1 ? 16 : (event.deltaMode === 2 ? (list.clientHeight || 400) : 1);
        list.scrollBy(event.deltaX * unit, event.deltaY * unit);
      }, { ...S.options, passive: false });

      S.character.addEventListener("pointerdown", event => {
        if (event.button !== 0) return;
        controls.close();
        if (!deps.isVrm() || !S.home.rail) return;
        S.vrmPointer = {
          id: event.pointerId,
          button: event.button,
          startX: event.clientX,
          startY: event.clientY,
          moved: false,
          downArea: hitTestVrmPoint(event.clientX, event.clientY)
        };
        S.lastVrmPointer = null;
      }, S.options);
      S.character.addEventListener("pointermove", event => {
        if (!deps.isVrm() || !S.home.rail) return;
        trackVrmPointerMove(event);
        setHitArea(hitTestVrmPoint(event.clientX, event.clientY));
      }, S.options);
      function drop(event) {
        if (!deps.isVrm() || !S.home.rail) return;
        if (event.type === "pointerup") finishVrmPointerUp(event);
        else cancelVrmPointer(event);
      }
      for (const name of ["pointerup", "pointercancel", "lostpointercapture"]) S.character.addEventListener(name, drop, S.options);
      S.character.addEventListener("click", event => {
        const ptr = S.lastVrmPointer;
        S.lastVrmPointer = null;
        if (!deps.isVrm() || !S.home.rail) return;
        deps.markVrmActivity();
        if (event?.button !== undefined && event.button !== 0) return;
        if (ptr && (ptr.moved || ptr.button !== 0)) return;
        const x = event?.clientX, y = event?.clientY;
        // Enter/Space and element.click() report detail 0 and may carry no
        // coordinates: they activate the body without hit-testing.
        const keyboard = !ptr && (event?.detail === 0 || !Number.isFinite(x) || !Number.isFinite(y));
        let area = keyboard ? "character" : (ptr ? ptr.downArea : hitTestVrmPoint(x, y));
        if (!keyboard && activeVrmRenderMode() === "roam" && typeof S.rig?.raycastAt === "function") {
          area = S.rig.raycastAt(x, y)?.hit ? "character" : null;
        }
        if (area === "messenger") {
          // A bounds-less rig, or a click that drifted off the silhouette: toggle only.
          controls.close();
          window.WsCompanionMessenger?.toggle?.(S.character);
          deps.schedule();
          return;
        }
        if (area === "character") activateBody(keyboard ? undefined : x, keyboard ? undefined : y);
      }, S.options);
      S.character.addEventListener("dblclick", () => { deps.markVrmActivity(); returnHome(); }, S.options);
      // Tab or an Escape return shows the pill via :focus-visible; seat it over the head.
      S.character.addEventListener("focus", placeBodyTip, S.options);

      if (window.WsCompanionMessenger && typeof window.WsCompanionMessenger.mount === "function") {
        window.WsCompanionMessenger.mount({
          getAnchorRect() {
            const slotEl = S.rail?.querySelector("#rail-companion-slot");
            if (slotEl && !slotEl.hidden && typeof slotEl.getBoundingClientRect === "function") {
              const r = slotEl.getBoundingClientRect();
              if (r && r.width > 0 && r.height > 0) return r;
            }
            const narrow = narrowEntryRect();
            if (narrow) return narrow;
            return typeof S.hit.getBoundingClientRect === "function" ? S.hit.getBoundingClientRect() : null;
          },
          // Without a docked body the entry lays the popup out from its own place.
          placePopup(viewport, size) { return isDockedVrm() ? null : (S.entry?.placePopup?.(viewport, size) || null); },
          // The docked body is the trigger; otherwise the narrow entry is.
          getChatButton() { return isDockedVrm() ? S.character : S.narrowBtn; },
          isToggleTarget(target, event) {
            // Each trigger toggles on its own click; pointerdown must not close first.
            if (target && [S.character, S.laptopHit, S.unreadPop, S.narrowBtn].some(el => el && (el === target || el.contains?.(target)))) return true;
            const x = event?.clientX, y = event?.clientY;
            if (!isDockedVrm() || !isRailBehind(target) || !Number.isFinite(x) || !Number.isFinite(y)) return false;
            // A silhouette press still targeting a rail row (stale hover, touch).
            return isPointInCompanionSlot(x, y) && hitTestVrmPoint(x, y) === "character";
          },
          openSettings: deps.openSettings || null,
          onOpenChange(isOpen) {
            C.messengerPresence?.set?.(isOpen);
            const flag = isOpen ? "true" : "false";
            S.character.setAttribute("aria-expanded", flag);
            syncBodyLabel(isOpen);
            S.entry?.setOpen?.(isOpen);
            S.laptopHit?.setAttribute("aria-expanded", flag);
            S.laptopHit?.setAttribute("aria-pressed", flag);
            S.unreadPop?.setAttribute("aria-expanded", flag);
            // Any open path (laptop, body, Shift+Space, pop) reads the Brain replies.
            if (isOpen) deps.signals.markBrainRead?.();
            if (deps.isVrm() && S.vrmRailVisible) {
              deps.markVrmActivity();
              deps.schedule();
            }
          },
          onSnapshot(snap) {
            deps.signals.phoneState(snap);
          }
        });
      }
    }

    function dispose() {
      railChanges?.disconnect();
      railResize?.disconnect();
      clearRailDock();
    }

    return {
      placeMenu,
      setOverlayVisible,
      activeVrmRenderMode,
      syncLaptopHit,
      syncUnreadPop,
      abortVrmBreakout,
      resetSize,
      setHitArea,
      setBodyHit,
      clearRailDock,
      layout,
      invalidated,
      measureCharacter,
      placeCharacter,
      trackFrame,
      returnHome,
      bindLayout,
      dispose
    };
  }

  C.stageLayout = { create };
  Object.assign(C, { resizeControl });
})(window.WsCompanion);
