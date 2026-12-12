(function (C) {
  "use strict";

  // Prop environment and epoch-checked laptop appearance commits. Body and
  // phone choreography belong to clips; breakouts belong to the rig actuator.
  const { DEFAULT_ACCENT, SESSION_ACCENT_PALETTE, normalizeHexColor, sessionAccentForKey, findPaletteEntryByHex, createCoLeadProps } = C.vrmCoLeadProps;

  function createVrmCoLead(opts = {}) {
    const props = createCoLeadProps(opts);
    let accentHex = DEFAULT_ACCENT, targetAccentHex = DEFAULT_ACCENT, accentId = "sapphire";
    let activeSessionId = "", laptopSeed = 0, updatePathActive = false;
    let pendingLaptopSwap = false, pendingLaptopSwapEpoch = 0;
    let pendingAtSec = 0, pendingWallMs = 0, clockSec = 0;
    let sessionSwitchCallback = null;
    const targetOffset = { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 };
    const phoneTarget = { x: 0, y: 0, z: 0, rx: -46 * Math.PI / 180, ry: -12 * Math.PI / 180, rz: -6 * Math.PI / 180 };
    const visuals = { dt: 0, accentHex, targetOffset, phoneTarget, targetPhoneGlow: 0.05, targetBuzzRingAlpha: 0, targetGlow: 0.13, emblemTarget: 0.88 };

    function wallMs() {
      const now = typeof performance !== "undefined" ? performance.now() : 0;
      return Number.isFinite(now) && now > 0 ? now : 0;
    }

    function layoutProp(framing, camera) {
      props.layoutProp(framing, camera, { accentHex });
    }

    function step(ctx) {
      const dt = Number.isFinite(ctx.dt) && ctx.dt > 0 ? Math.min(ctx.dt, 0.2) : 0.016;
      clockSec += dt;
      const now = wallMs();
      const age = pendingWallMs > 0 && now > 0 ? (now - pendingWallMs) / 1000 : clockSec - pendingAtSec;
      if (pendingLaptopSwap && (props.isLaptopHidden() || age >= 1.5)) commitLaptopSwap(pendingLaptopSwapEpoch);
      const pm = props.getMetrics();
      Object.assign(phoneTarget, pm.phoneRestPos);
      visuals.dt = dt;
      visuals.accentHex = accentHex;
      props.updateVisuals(visuals);
    }

    function setLaptopAccent(hex) {
      const norm = normalizeHexColor(hex);
      if (!norm) return accentHex;
      accentHex = targetAccentHex = norm;
      accentId = findPaletteEntryByHex(norm)?.id || "custom";
      props.applyAccentVisuals(accentHex, true);
      return accentHex;
    }

    function setLaptopSeed(seed) {
      laptopSeed = Number.isFinite(seed) ? seed >>> 0 : 0;
      props.applyLaptopVariant(laptopSeed);
      return props.getMetrics().laptopLook;
    }

    function syncInitialSession(sessionId) {
      const rid = typeof sessionId === "string" ? sessionId.trim() : "";
      if (!rid || activeSessionId) return getCoLeadState();
      activeSessionId = rid;
      const entry = sessionAccentForKey(rid);
      accentHex = targetAccentHex = entry.hex;
      accentId = entry.id;
      props.applyAccentVisuals(accentHex, true);
      laptopSeed = props.laptopSeedForSession(rid, true);
      props.applyLaptopVariant(laptopSeed);
      return getCoLeadState();
    }

    function commitLaptopSwap(epoch) {
      if (!pendingLaptopSwap || epoch !== pendingLaptopSwapEpoch) return false;
      accentHex = targetAccentHex;
      props.applyAccentVisuals(accentHex, false);
      props.applyLaptopVariant(laptopSeed);
      pendingLaptopSwap = false;
      return true;
    }

    function onSessionSwitch(sessionId) {
      const rid = typeof sessionId === "string" ? sessionId.trim() : "";
      if (!rid || rid === activeSessionId) return getCoLeadState();
      if (!activeSessionId) return syncInitialSession(rid);
      activeSessionId = rid;
      const entry = sessionAccentForKey(rid);
      targetAccentHex = entry.hex;
      accentId = entry.id;
      laptopSeed = props.laptopSeedForSession(rid, false);
      const changed = targetAccentHex !== accentHex || laptopSeed !== props.getLaptopSeed();
      // Later switches replace the epoch without extending the first deadline.
      if (!pendingLaptopSwap && changed) {
        pendingAtSec = clockSec;
        pendingWallMs = wallMs();
      }
      pendingLaptopSwap = changed;
      ++pendingLaptopSwapEpoch;
      sessionSwitchCallback?.(changed);
      return getCoLeadState();
    }

    function getCoLeadState() {
      const pm = props.getMetrics();
      return {
        activeSessionId, updatePathActive, pendingLaptopSwap, pendingLaptopSwapEpoch,
        laptopAccent: accentHex, targetLaptopAccent: targetAccentHex, laptopAccentId: accentId,
        laptopSeed, laptopVariant: pm.laptopLook?.variant || "", laptopColorway: pm.laptopLook?.colorway || "",
        laptopStickers: pm.laptopLook?.stickers?.length || 0, laptopHidden: props.isLaptopHidden(),
        liveLaptopOffsetY: Number(pm.liveLaptopOffset.dy.toFixed(4)),
        liveLaptopOffsetX: Number(pm.liveLaptopOffset.dx.toFixed(4)),
        screenGlow: Number(pm.screenGlow.toFixed(3)), hasLaptopProp: pm.hasLaptopProp,
        hasPhoneProp: pm.hasPhoneProp, phoneHidden: pm.phoneRestHidden === true,
        phoneScreenGlow: Number(pm.phoneScreenGlow.toFixed(3)),
        laptopTopViewportPct: Number(pm.lidTopViewportPct.toFixed(2)),
        elbowViewportPct: pm.elbowViewportPct === null ? null : Number(pm.elbowViewportPct.toFixed(2)),
        keyboardBaseViewportPct: pm.keyboardBaseViewportPct === null ? null : Number(pm.keyboardBaseViewportPct.toFixed(2)),
        chinViewportPct: Number(pm.chinViewportPct.toFixed(2)), headViewportPct: Number(pm.headViewportPct.toFixed(2))
      };
    }

    return {
      layoutProp, step, setLaptopAccent, setLaptopSeed, syncInitialSession, onSessionSwitch,
      setUpdatePathActive(active) { updatePathActive = active === true; },
      setSessionSwitchCallback(callback) { sessionSwitchCallback = typeof callback === "function" ? callback : null; },
      commitLaptopSwap, getCoLeadState, debugState: getCoLeadState,
      setCalibration: props.setCalibration, getPropAnchorWorld: props.getPropAnchorWorld,
      getPhoneScale: props.getPhoneScale, readKeyboardWorld: props.readKeyboardWorld,
      getLaptopObject: props.getLaptopObject, projectLaptopBounds: props.projectLaptopBounds,
      getPropRestWorld: props.getPropRestWorld, getPropObjects: props.getPropObjects,
      getPropObject: props.getPropObject, dispose: props.dispose
    };
  }

  Object.assign(C, {
    createVrmCoLead, sessionAccentForKey,
    vrmCoLeadMath: { SESSION_ACCENT_PALETTE, sessionAccentForKey, normalizeHexColor,
      computeCoLeadTargets: C.vrmCoLeadPose.computeCoLeadTargets,
      mirrorLR: C.vrmCoLeadPose.mirrorLR, dampAlpha: C.vrmCoLeadPose.dampAlpha }
  });
})(window.WsCompanion);
