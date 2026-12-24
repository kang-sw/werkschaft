(function (C) {
  "use strict";

  // ============================================================================
  // Companion Stage Dock, Resize, Breakout Geometry, Hit-Boxes & Interactions
  // ============================================================================

  const { clamp, resizeControl } = C;
  const { RAIL_MIN_WIDTH, VRM_SPLITTER_TRIM_PX, tOr } = C.stageInternals;

  function create(S, deps) {
    let controls = null;
    let vrmSizing = null, bay = null;
    let railResize = null;
    let railChanges = null;
    let observed = [];
    let layoutFrame = null, railNodesDirty = false;
    let layoutSnapshot = null, framePointerOff = null, wakeLease = null;
    let observerOff = [];
    let lastHitW = "", lastHitH = "", lastHitTransform = "";
    let lastSlotLeft = "", lastSlotTop = "", lastSlotW = "", lastSlotH = "", lastSlotFullW = "";
    let lastRecMode = "", lastRecW = "", lastRecH = "", lastRecTransform = "";
    let lastBodyHit = "", bodyDown = null, lastTipX = "", lastTipY = "";

    const geo = C.stageGeometry.create(S, deps, activeVrmRenderMode);
    const { syncLaptopHit, syncUnreadPop, hitTestVrmPoint, isPointInCompanionSlot } = geo;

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
      const hidden = !visible || S.characterHidden;
      S.stageOverlay.hidden = hidden;
      S.hit.hidden = hidden;
      S.dock.hidden = !visible;
      bay?.show(visible);
      S.grip.hidden = !visible || (S.characterHidden && (!bay || bay.drivesVrm(S.grip)));
      if (S.characterHidden) { setBodyHit(false); S.crown.hidden = true; }
      S.syncRecovery?.();
    }

    // The messenger entry's rect while it shows (no docked body), otherwise
    // null so the rail slot or character anchors the popup.
    function narrowEntryRect() {
      if (S.entry && typeof S.entry.anchorRect === "function") return S.entry.anchorRect();
      if (typeof S.narrowBtn?.getBoundingClientRect !== "function") return null;
      const r = S.narrowBtn.getBoundingClientRect();
      return r && r.width > 0 && r.height > 0 ? r : null;
    }

    function syncSlotVars(left, top, width, height, fullWidth) {
      const lStr = left + "px", tStr = top + "px", wStr = width + "px", hStr = height + "px";
      const fwStr = (Number.isFinite(fullWidth) ? fullWidth : width + VRM_SPLITTER_TRIM_PX) + "px";
      if (lStr !== lastSlotLeft) { S.node.style.setProperty("--companion-slot-left", lStr); lastSlotLeft = lStr; }
      if (tStr !== lastSlotTop) { S.node.style.setProperty("--companion-slot-top", tStr); lastSlotTop = tStr; }
      if (wStr !== lastSlotW) { S.node.style.setProperty("--companion-slot-width", wStr); lastSlotW = wStr; }
      if (hStr !== lastSlotH) { S.node.style.setProperty("--companion-slot-height", hStr); lastSlotH = hStr; }
      if (fwStr !== lastSlotFullW) { S.node.style.setProperty("--companion-slot-full-width", fwStr); lastSlotFullW = fwStr; }
    }

    // Track docked slot vs floating roam (S.bodyBox) geometry without layout reads.
    function syncRecoveryPlacement(force) {
      const slot = S.recoverySlot;
      if (!slot || (!force && slot.hidden)) return;
      const roam = activeVrmRenderMode() === "roam";
      const mode = roam ? "roam" : "docked";
      if (mode !== lastRecMode) {
        slot.dataset.mode = mode;
        lastRecMode = mode;
      }
      if (roam) {
        const { x, y, width, height } = S.bodyBox;
        if (Number.isFinite(x) && Number.isFinite(y) && width > 0 && height > 0) {
          const wStr = width + "px", hStr = height + "px";
          const tStr = "translate3d(" + x + "px," + y + "px,0)";
          if (wStr !== lastRecW) { slot.style.width = wStr; lastRecW = wStr; }
          if (hStr !== lastRecH) { slot.style.height = hStr; lastRecH = hStr; }
          if (tStr !== lastRecTransform) { slot.style.transform = tStr; lastRecTransform = tStr; }
          return;
        }
      }
      if (lastRecW !== "") { slot.style.width = ""; lastRecW = ""; }
      if (lastRecH !== "") { slot.style.height = ""; lastRecH = ""; }
      if (lastRecTransform !== "") { slot.style.transform = ""; lastRecTransform = ""; }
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
      syncRecoveryPlacement();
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

    // Scenery-only stage (no avatar, no VRM): it owns just the rail slot, the
    // window bay and the grip. The messenger entry stands down while it owns the
    // slot (C.sceneryDockOwned), and takes it back when this releases it.
    function setSceneryOwner(owned) {
      if (S.sceneryDocked === owned && C.sceneryDockOwned === owned) return;
      S.sceneryDocked = owned;
      C.sceneryDockOwned = owned;
      window.dispatchEvent(new Event("ws-companion-scenery-dock"));
    }

    function releaseSceneryDock() {
      if (!S.sceneryDocked) return;
      clearRailDock();
      setSceneryOwner(false);
    }

    function layoutScenery() {
      const scene = S.currentConfig?.stageScene;
      const wide = !!scene && scene !== "off" && railDocked(S.vw);
      const railRect = layoutSnapshot.railRect;
      const slotEl = S.rail?.querySelector("#rail-companion-slot");
      const railStyle = layoutSnapshot.railStyle;
      const railShown = !!(wide && S.rail && slotEl && railRect && railRect.width > 0 && railRect.height > 0 &&
        (!railStyle || (railStyle.visibility !== "hidden" && railStyle.display !== "none")));
      S.vrmRailVisible = false;
      setBodyHit(false);
      S.node.dataset.dock = "hidden";
      S.node.dataset.avoiding = "0";
      S.home = { x: 0, y: 0, vrm: false, rail: false, hidden: true, avoiding: false };
      S.stageOverlay.hidden = true;
      S.hit.hidden = true;
      S.dock.hidden = true;
      S.crown.hidden = true;
      syncLaptopHit();
      if (!railShown) {
        releaseSceneryDock();
        S.grip.hidden = true;
        bay?.show(false);
        return;
      }
      // The entry must let go of the slot before this writes its attributes.
      setSceneryOwner(true);
      const bayScrollbar = layoutSnapshot.bayScrollbar;
      const defaultH = computeRailVrmHeight(railRect);
      const maxRailH = Math.max(152, Math.min(360, Math.round((railRect.height || S.vh) * 0.48)));
      const targetH = Math.round(vrmSizing.value(defaultH, Math.max(S.vw, 400), maxRailH + 24));
      const slotCss = targetH + "px";
      const measuredSlot = layoutSnapshot.slotRect;
      if (S.rail.style.getPropertyValue("--companion-slot") !== slotCss) S.rail.style.setProperty("--companion-slot", slotCss);
      if (S.rail.dataset.companionDock !== "rail-slot") S.rail.dataset.companionDock = "rail-slot";
      if (slotEl.hidden) slotEl.hidden = false;
      if (!measuredSlot && window.wsReadPhase) {
        window.wsReadPhase(() => {
          const verified = slotEl.getBoundingClientRect();
          if (verified.width > 0) {
            layoutSnapshot.slotRect = verified;
            window.wsWritePhase(flushLayout, { owner: "companion-stage", key: "verify-slot-apply" });
          }
        }, { owner: "companion-stage", key: "verify-slot" });
      }
      const slotRect = measuredSlot?.width > 0 && measuredSlot?.height > 0 ? measuredSlot : { left: railRect.left, bottom: railRect.bottom, width: railRect.width, height: targetH };
      const width = Math.max(160, Math.round(slotRect.width || railRect.width));
      const anchorLeft = Number.isFinite(slotRect.left) && slotRect.width > 0 ? slotRect.left : railRect.left;
      const anchorBottom = Number.isFinite(slotRect.bottom) && slotRect.height > 0 ? slotRect.bottom : railRect.bottom;
      S.size = width;
      S.vrmHeight = targetH;
      syncSlotVars(anchorLeft, anchorBottom - targetH, Math.max(0, width - VRM_SPLITTER_TRIM_PX), targetH, width);
      bay?.show(true);
      S.grip.hidden = false;
      bay?.layout(railRect, bayScrollbar);
    }

    // The bay grip's stored height is forgotten and the stage re-lays out.
    function resetBay() {
      bay?.reset();
      invalidated();
    }

