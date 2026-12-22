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

    function readLayout() {
      const slotEl = S.rail?.querySelector("#rail-companion-slot");
      if (!S.menu.hidden) controls.measure();
      const css = S.rail && window.getComputedStyle ? window.getComputedStyle(S.rail) : null;
      return {
        railRect: S.rail?.getBoundingClientRect(),
        railStyle: css ? { visibility: css.visibility, display: css.display } : null,
        slotRect: slotEl && !slotEl.hidden ? slotEl.getBoundingClientRect() : null,
        frameBox: S.frameElement?.getBoundingClientRect(),
        bayScrollbar: bay?.measure?.()
      };
    }

    function layout() {
      if (S.doc.hidden || S.cancel.signal.aborted) return;
      if (!window.wsReadPhase) { layoutSnapshot = readLayout(); applyLayout(); S.syncActivity?.(); S.syncWindow?.(); return; }
      if (layoutFrame) return;
      S.layoutScheduled = true;
      S.accountFrames?.();
      layoutFrame = window.wsReadPhase(() => {
        layoutSnapshot = readLayout();
        layoutFrame = window.wsWritePhase(flushLayout, { owner: "companion-stage", key: "layout-apply" });
      }, { owner: "companion-stage", key: "layout-read" });
    }

    function applyLayout() {
      if (railNodesDirty) { railNodesDirty = false; observeRailLayout(); }
      S.dirty = false;
      S.markedRid = undefined;
      S.vw = window.innerWidth;
      S.vh = window.innerHeight;
      S.dpr = window.devicePixelRatio || 1;
      S.frameBox = layoutSnapshot.frameBox;
      if (S.sceneryOnly) {
        layoutScenery();
        // A replaced rail slot has its final geometry only after scenery layout.
        const messenger = window.WsCompanionMessenger;
        if (messenger?.isOpen?.()) {
          if (typeof messenger.repositionPhased === "function") messenger.repositionPhased();
          else messenger.reposition?.();
        }
        return;
      }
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
      const railRect = layoutSnapshot.railRect;
      const slotEl = S.rail?.querySelector("#rail-companion-slot");
      const railStyle = layoutSnapshot.railStyle;
      const railShown = !!(wide && S.rail && slotEl && railRect && railRect.width > 0 && railRect.height > 0 &&
        (!railStyle || (railStyle.visibility !== "hidden" && railStyle.display !== "none")));
      if (!railShown) {
        hideVrmForNarrow();
        S.home = { x: 0, y: 0, vrm: true, rail: false, hidden: true, avoiding: false };
        return;
      }
      const bayScrollbar = layoutSnapshot.bayScrollbar;
      const wasVisible = S.vrmRailVisible;
      S.vrmRailVisible = true;
      const defaultH = computeRailVrmHeight(railRect);
      const maxRailH = Math.max(152, Math.min(360, Math.round((railRect?.height || S.vh) * 0.48)));
      const targetH = Math.round(vrmSizing.value(defaultH, Math.max(S.vw, 400), maxRailH + 24));
      const slotCss = targetH + "px";
      const heightChanged = S.rail.style.getPropertyValue("--companion-slot") !== slotCss;
      // Once docked the slot is absolute bottom:0. Measure before the height
      // write and derive its new top from that same bottom, avoiding a flush
      // on every resize drag. Initial docking derives the slot from the rail.
      const measuredSlot = layoutSnapshot.slotRect;
      if (heightChanged) S.rail.style.setProperty("--companion-slot", slotCss);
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
      const nextW = Math.max(160, Math.round(slotRect.width || railRect.width));
      const nextH = Math.max(140, Math.round(vrmSizing.hasPreferred() || (heightChanged && slotRect === measuredSlot) ? targetH : (slotRect.height || targetH)));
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
      setOverlayVisible(true);
      if (S.characterHidden) S.rig?.pause?.();
      if (!S.characterHidden && (!wasVisible || S.characterRestorePending)) {
        S.characterRestorePending = false;
        if (!S.doc.hidden) {
          S.rig?.resume?.();
          deps.markVrmActivity();
        }
      }
      const slotTrimW = Math.max(0, Math.round(S.size) - VRM_SPLITTER_TRIM_PX);
      const slotTop = anchorBottom - S.vrmHeight;
      syncSlotVars(anchorLeft, slotTop, slotTrimW, S.vrmHeight, Math.round(S.size));
      syncRecoveryPlacement();
      if (S.latestPhoneSnap && !C.reflex?.suppressPhoneSnapshot?.(S.latestPhoneSnap)) S.rig?.setPhoneState?.(S.latestPhoneSnap);
      if (slotChanged || !wasVisible) {
        S.bodyBox.width = slotTrimW;
        S.bodyBox.height = S.vrmHeight;
        S.bodyBox.x = anchorLeft;
        S.bodyBox.y = slotTop;
        syncLaptopHit();
      }
      const messenger = window.WsCompanionMessenger;
      if (messenger?.isOpen?.()) {
        if (typeof messenger.repositionPhased === "function") messenger.repositionPhased();
        else messenger.reposition?.();
      }
      bay?.layout(railRect, bayScrollbar);
      if (S.characterHidden) S.crown.hidden = true;
    }

    function flushLayout() {
      layoutFrame = null;
      S.layoutScheduled = false; S.accountFrames?.();
      if (S.cancel.signal.aborted || S.doc.hidden) return;
      const started = performance.now();
      S.layoutApplying = true;
      try { applyLayout(); S.syncActivity?.(); S.syncWindow?.(); }
      finally { S.layoutApplying = false; }
      const elapsed = performance.now() - started;
      if (elapsed > 16 && typeof WsJank !== "undefined" && WsJank) WsJank.stage?.("companion", "layout.flush", started, elapsed);
      deps.schedule();
    }

    function invalidated() {
      S.dirty = true;
      // Active animation consumes dirty geometry. A separate one-shot covers
      // hidden characters and an undocked rail without starting a render loop.
      deps.schedule();
      layout();
    }

    function observeRailLayout() {
      const nodes = S.rail ? [S.rail, ...S.rail.querySelectorAll(".rail-session-panel, .rlist, .rfoot, .rws-unreg, #rail-companion-slot")] : [];
      if (nodes.length === observed.length && nodes.every((item, i) => item === observed[i])) return;
      observerOff.forEach(off => off()); observerOff = [];
      railResize.disconnect();
      // A scenery-only stage never activates the VRM lease; its slot geometry
      // follows the rail whenever the document is visible.
      const lease = (S.sceneryOnly && wakeLease) || S.stageLease;
      nodes.forEach(el => {
        if (lease) observerOff.push(lease.observe(railResize, el));
        else railResize.observe(el);
      });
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
      // transition inside the rig breakout actuator updates hit geometry on the exact same frame.
      const { x, y, width, height } = S.bodyBox;
      const wStr = width + "px";
      const hStr = height + "px";
      const tStr = "translate3d(" + x + "px," + y + "px,0) rotate(0rad) scale(1,1)";
      if (wStr !== lastHitW) { S.hit.style.width = wStr; lastHitW = wStr; }
      if (hStr !== lastHitH) { S.hit.style.height = hStr; lastHitH = hStr; }
      if (tStr !== lastHitTransform) { S.hit.style.transform = tStr; lastHitTransform = tStr; }
      syncRecoveryPlacement();
      controls.place(S.position.x + width / 2 + 6, y + height, S.vw, S.vh);
    }

    function captureCursor() {
      framePointerOff?.(); framePointerOff = null;
      S.frameInput?.abort();
      S.frameInput = null;
      const body = S.frameElement?.contentDocument;
      if (S.doc.hidden || !body || (S.stageLease && !S.stageLease.isActive())) return;
      S.frameInput = new AbortController();
      const capture = S.stageLease ? S.stageLease.addListener.bind(S.stageLease) : (target, name, fn, options) => target.addEventListener(name, fn, options);
      framePointerOff = capture(body, "pointermove", event => {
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
      invalidated();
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
      const docked = () => (deps.isVrm() && S.vrmRailVisible || S.sceneryDocked) && railDocked(S.vw) && S.root?.getAttribute?.("data-rail-collapsed") !== "true";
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
      railChanges = new MutationObserver(function onRailLayoutMutation() {
        if (deps.isModalDimActive()) { abortVrmBreakout("modal-dim"); setBodyHit(false); }
        railNodesDirty = true;
        invalidated();
      });
      if (S.rail) {
        if (S.stageLease) S.stageLease.observe(railChanges, S.rail, { childList: true, subtree: true, attributes: true, attributeFilter: ["open", "class"] });
        else railChanges.observe(S.rail, { childList: true, subtree: true, attributes: true, attributeFilter: ["open", "class"] });
        const onScroll = event => {
          if (!event.target?.closest?.("#rlist") && !S.doc.hidden) window.wsWritePhase?.(invalidated, { owner: "companion-stage", key: "rail-scroll" });
        };
        if (S.stageLease) S.stageLease.addListener(S.rail, "scroll", onScroll, { passive: true });
        else S.rail.addEventListener("scroll", onScroll, { ...S.options, passive: true });
        S.rail.addEventListener("transitionend", invalidated, S.options);
        if (!S.stageLease) observeRailLayout();
        else if (S.sceneryOnly) railNodesDirty = true;
      }
      const rootChanges = new MutationObserver(() => {
        if (deps.isModalDimActive()) { abortVrmBreakout("modal-dim"); setBodyHit(false); }
        invalidated();
      });
      wakeLease = window.wsActivityLease?.register({
        owner: "companion-stage-wake", surface: "rail-state", releaseCondition: "document hidden or stage disposed", active: true,
        onActive() { invalidated(); },
        onSuspend() {
          layoutFrame?.cancel?.(); layoutFrame = null;
          S.layoutScheduled = false; S.accountFrames?.();
          window.wsLayoutScheduler?.cancelOwner("companion-stage");
        }
      });
      const rootOptions = { attributes: true, attributeFilter: ["class", "data-rail-collapsed", "data-fdim", "data-home-rail"] };
      if (wakeLease) {
        wakeLease.observe(rootChanges, S.root, rootOptions);
        wakeLease.addListener(window, "resize", invalidated, S.options);
        if (S.wideMq) wakeLease.addListener(S.wideMq, "change", invalidated, S.options);
      } else {
        rootChanges.observe(S.root, rootOptions);
        window.addEventListener("resize", invalidated, S.options);
        S.wideMq?.addEventListener?.("change", invalidated, S.options);
        S.cancel.signal.addEventListener("abort", () => rootChanges.disconnect(), { once: true });
      }
      S.doc.addEventListener("visibilitychange", () => {
        S.syncActivity?.();
        if (!S.doc.hidden) invalidated();
      }, S.options);
      const listen = S.stageLease ? S.stageLease.addListener.bind(S.stageLease) : (target, name, fn, options) => target.addEventListener(name, fn, options);
      listen(S.node, "pointerover", event => {
        if (isCompanionTarget(event.target)) setCompanionHover(true);
      }, { ...S.options, passive: true });
      listen(S.node, "pointerout", event => {
        if (isCompanionTarget(event.relatedTarget)) return;
        setBodyHit(false, isLift(event));
        if (!isPointInCompanionSlot(event.clientX, event.clientY)) {
          setCompanionHover(false);
          setHitArea("");
        }
      }, { ...S.options, passive: true });
      listen(S.doc, "pointermove", event => {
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
      listen(S.doc, "pointerdown", event => {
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
      listen(S.doc, "click", event => {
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
      listen(S.doc, "pointerup", event => {
        finishVrmPointerUp(event);
        trackDown(event, true);
        if (isLift(event)) setBodyHit(false, true);
      }, { ...S.options, passive: true });
      listen(S.doc, "contextmenu", () => { bodyDown = null; }, S.options);
      listen(S.doc, "pointercancel", event => {
        cancelVrmPointer(event);
        if (isLift(event)) setBodyHit(false);
      }, { ...S.options, passive: true });
      S.doc.documentElement?.addEventListener?.("pointerleave", event => {
        setCompanionHover(false);
        setHitArea("");
        setBodyHit(false, isLift(event));
      }, { ...S.options, passive: true });
      // The captured silhouette must not swallow the wheel: scroll the rail list.
      listen(S.character, "wheel", event => {
        if (!isDockedVrm() || activeVrmRenderMode() === "roam") return;
        const list = S.rail?.querySelector?.("#rlist");
        if (typeof list?.scrollBy !== "function") return;
        event.preventDefault();
        const unit = event.deltaMode === 1 ? 16 : (event.deltaMode === 2 ? (list.clientHeight || 400) : 1);
        list.scrollBy(event.deltaX * unit, event.deltaY * unit);
      }, { ...S.options, passive: false });

      listen(S.character, "pointerdown", event => {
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
      listen(S.character, "pointermove", event => {
        if (!deps.isVrm() || !S.home.rail) return;
        trackVrmPointerMove(event);
        setHitArea(hitTestVrmPoint(event.clientX, event.clientY));
      }, S.options);
      function drop(event) {
        if (!deps.isVrm() || !S.home.rail) return;
        if (event.type === "pointerup") finishVrmPointerUp(event);
        else cancelVrmPointer(event);
      }
      for (const name of ["pointerup", "pointercancel", "lostpointercapture"]) listen(S.character, name, drop, S.options);
      listen(S.character, "click", event => {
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
      listen(S.character, "dblclick", () => { deps.markVrmActivity(); returnHome(); }, S.options);
      // Tab or an Escape return shows the pill via :focus-visible; seat it over the head.
      listen(S.character, "focus", placeBodyTip, S.options);

      // A scenery-only stage has no body: the messenger host owns the popup.
      if (!S.sceneryOnly && window.WsCompanionMessenger && typeof window.WsCompanionMessenger.mount === "function") {
        window.WsCompanionMessenger.mount({
          getAnchorRect() {
            const slotEl = S.rail?.querySelector("#rail-companion-slot");
            if (slotEl && !slotEl.hidden && typeof slotEl.getBoundingClientRect === "function") {
              const r = slotEl.getBoundingClientRect();
              if (r && r.width > 0 && r.height > 0) {
                const laptop = isDockedVrm() ? S.laptopHit?.getBoundingClientRect?.() : null;
                if (laptop && laptop.width > 0 && laptop.height > 0 &&
                    laptop.left >= r.left && laptop.right <= r.right &&
                    laptop.top >= r.top && laptop.bottom <= r.bottom) {
                  return { left: r.left, right: laptop.right, top: r.top, bottom: r.bottom,
                    width: laptop.right - r.left, height: r.height };
                }
                return r;
              }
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
        });
      }
    }

    function dispose() {
      layoutFrame?.cancel?.(); layoutFrame = null;
      wakeLease?.dispose();
      framePointerOff?.(); framePointerOff = null;
      observerOff.forEach(off => off());
      railChanges?.disconnect();
      railResize?.disconnect();
      // The messenger host's entry may hold the slot beside a scenery stage.
      if (S.sceneryOnly) releaseSceneryDock();
      else clearRailDock();
    }

    return {
      setActive(active) {
        framePointerOff?.(); framePointerOff = null;
        S.frameInput?.abort(); S.frameInput = null;
        if (!active) {
          vrmSizing?.suspend();
          window.wsLayoutScheduler?.cancelOwner("companion-stage");
          layoutFrame?.cancel?.(); layoutFrame = null;
          S.layoutScheduled = false; S.accountFrames?.();
          railResize?.disconnect(); railChanges?.disconnect(); observed = [];
        } else {
          observeRailLayout(); captureCursor();
          // A rail/pack wake can happen inside the layout pass that revealed it.
          if (!S.layoutApplying) { S.dirty = true; layout(); }
        }
      },
      placeMenu,
      setOverlayVisible,
      activeVrmRenderMode,
      syncLaptopHit,
      syncUnreadPop,
      syncRecoveryPlacement,
      abortVrmBreakout,
      resetSize,
      resetBay,
      setHitArea,
      setBodyHit,
      clearRailDock,
      layout,
      invalidated,
      railSwapped() { railNodesDirty = true; invalidated(); },
      measureCharacter,
      placeCharacter,
      trackFrame,
      returnHome,
      bindLayout,
      dispose
    };
  }

  C.stageLayout = { create };
})(window.WsCompanion);
