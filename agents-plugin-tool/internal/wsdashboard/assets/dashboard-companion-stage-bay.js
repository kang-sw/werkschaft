(function (C) {
  "use strict";

  // ============================================================================
  // Companion Rail Window Bay: scenic bay height and the character crown handle
  // ============================================================================
  // The pinned rail window modes (scene-front, menu-slot, menu-full) split the
  // scenic bay height (--companion-scene-bay) from the character height
  // (--companion-slot). In bottom, the rail grip keeps sizing the character.
  // In scene-front and menu-slot it sizes the bay instead; menu-full fills the
  // panel and hides the grip. The crown handle sizes the character in every
  // pinned mode.

  const PINNED = ["scene-front", "menu-slot", "menu-full"];
  const BAY_VAR = "--companion-scene-bay";
  const BAR_VAR = "--companion-list-scrollbar";
  const BAY = { key: "ws.companion.sceneBayHeight", min: 184, max: 480, fallback: 320 };
  const VRM = { min: 152, max: 360 };
  // Throttle geometry shared with the CSS: track top inset, length, knob height.
  const TRACK = { top: 8, h: 80, knob: 7 };

  function create(S, deps) {
    let mode = "bottom", shown = false, disposed = false;
    const crown = S.crown || null;
    const pinned = () => mode !== "bottom";
    S.sceneBay = BAY.fallback;
    const sizing = C.resizeControl(S.grip, S.options, () => S.sceneBay, deps.changed, {
      key: BAY.key,
      min: BAY.min,
      max: BAY.max,
      verticalOnly: true,
      track: TRACK,
      active: () => deps.docked() && (mode === "scene-front" || mode === "menu-slot")
    });
    // Throttle knobs (the grips): --v is each knob's 0..1 position on its track.
    const knobV = new Map();
    function setKnob(el, value, min, max) {
      if (!el?.style) return;
      const v = Math.min(1, Math.max(0, (value - min) / (max - min))).toFixed(3);
      if (knobV.get(el) !== v) { knobV.set(el, v); el.style.setProperty("--v", v); }
    }
    function labelGrip() {
      const text = typeof window.wsT === "function" ? window.wsT(mode === "scene-front" || mode === "menu-slot" ? "js.companion.resize_bay" : "js.companion.resize") : "";
      if (text && S.grip?.setAttribute) S.grip.setAttribute("aria-label", text);
    }

    function syncCrown() {
      // A scenery-only stage has no character for the crown to size.
      const hidden = !shown || !pinned() || !!S.characterHidden || !!S.sceneryOnly;
      if (crown && crown.hidden !== hidden) crown.hidden = hidden;
    }

    // Mirror the rail's active window mode onto the overlay. The rail sets the
    // attribute only while a scenic window is live; absent means no window.
    function syncMode() {
      const raw = S.rail?.dataset?.companionWindowMode || "";
      const next = PINNED.includes(raw) ? raw : "bottom";
      const attr = raw ? next : "";
      if ((S.node.dataset.windowMode || "") !== attr) {
        if (attr) S.node.dataset.windowMode = attr;
        else delete S.node.dataset.windowMode;
      }
      if (next === mode) return false;
      mode = next;
      labelGrip();
      syncCrown();
      return true;
    }

    const watch = S.rail && typeof MutationObserver === "function"
      ? new MutationObserver(() => { if (syncMode()) deps.changed(); })
      : null;

    // The stage takes this scrollbar snapshot alongside its other geometry
    // reads, before changing slot height or bay styles.
    function measure() {
      const raw = S.rail?.dataset?.companionWindowMode;
      const list = raw === "menu-slot" || raw === "menu-full" ? S.rail.querySelector?.("#rlist") : null;
      return list ? Math.max(0, list.offsetWidth - list.clientWidth) + "px" : "";
    }

    // The throttle pod is hidden at rest and revealed when the pointer comes
    // within NEAR px of a knob. This only sets a data attribute (the pod has no
    // hit area while hidden); rects are read once per frame after pointer
    // movement, never per event.
    const NEAR = 64;
    let ptr = null, frame = 0, nearNow = false;
    let readJob = null, readPending = false, writeJob = null, writePending = false;
    let bayLease = null;

    function syncBayResources() {
      if (!bayLease) return;
      const active = !disposed && bayLease.isActive();
      bayLease.setResources({
        raf: active && (frame || readJob || writeJob || readPending || writePending) ? 1 : 0,
        timers: 0
      });
    }
    function cancelGripFrame() {
      readPending = false;
      readJob?.cancel?.();
      readJob = null;
      writePending = false;
      writeJob?.cancel?.();
      writeJob = null;
      if (frame) {
        (S.doc?.defaultView || window).cancelAnimationFrame?.(frame);
        frame = 0;
      }
      syncBayResources();
    }
    function clearNear() {
      ptr = null;
      if (nearNow && S.node?.dataset) {
        nearNow = false;
        delete S.node.dataset.throttleNear;
      }
    }
    function readGripHit() {
      let hit = false;
      for (const el of [S.grip, crown]) {
        if (!ptr || !el || el.hidden) continue;
        const r = el.getBoundingClientRect();
        if (!r.width || !r.height) continue;
        if (ptr.x >= r.left - NEAR && ptr.x <= r.right + NEAR && ptr.y >= r.top - NEAR && ptr.y <= r.bottom + NEAR) hit = true;
      }
      return hit;
    }
    function applyGripHit(hit) {
      if (hit === nearNow) return;
      nearNow = hit;
      if (hit) S.node.dataset.throttleNear = "1"; else delete S.node.dataset.throttleNear;
    }
    function gripNear() {
      frame = 0;
      syncBayResources();
      applyGripHit(readGripHit());
    }
    function readGripNear() {
      readPending = false;
      readJob = null;
      if (disposed || (bayLease && !bayLease.isActive())) { syncBayResources(); return; }
      const hit = readGripHit();
      if (hit === nearNow) { syncBayResources(); return; }
      writePending = true;
      writeJob = window.wsWritePhase(() => {
        writePending = false;
        writeJob = null;
        syncBayResources();
        if (disposed || (bayLease && !bayLease.isActive())) return;
        applyGripHit(hit);
      }, { owner: "companion-stage-bay", key: "grip-near-write" });
      if (!writePending || !writeJob?.queued) { writePending = false; writeJob = null; }
      syncBayResources();
    }
    const schedule = () => {
      if (disposed || (bayLease && !bayLease.isActive())) return;
      if (window.wsReadPhase && window.wsWritePhase) {
        if (!readJob && !writeJob && !readPending && !writePending) {
          readPending = true;
          readJob = window.wsReadPhase(readGripNear, { owner: "companion-stage-bay", key: "grip-near" });
          if (!readPending || !readJob?.queued) { readPending = false; readJob = null; }
          syncBayResources();
        }
        return;
      }
      if (!frame) {
        frame = (S.doc.defaultView || window).requestAnimationFrame(gripNear);
        syncBayResources();
      }
    };

    bayLease = window.wsActivityLease?.register({
      owner: "companion-stage-bay",
      surface: "bay-controls",
      releaseCondition: "document hidden, companion overlay hidden, rail undocked, or disposed",
      cancelScheduler: true,
      deferSync: true,
      isActive: () => !disposed && shown && !!deps.docked?.(),
      onActive() {
        syncMode();
        syncCrown();
        syncBayResources();
      },
      onSuspend() {
        sizing.suspend();
        cancelGripFrame();
        clearNear();
        syncBayResources();
      }
    }) || null;

    if (watch) {
      const watchOpts = { attributes: true, attributeFilter: ["data-companion-window-mode"] };
      if (bayLease) bayLease.observe(watch, S.rail, watchOpts);
      else watch.observe(S.rail, watchOpts);
    }
    if (S.doc?.addEventListener && S.node?.dataset) {
      const onPointerMove = e => {
        if (disposed || (bayLease && !bayLease.isActive())) return;
        ptr = { x: e.clientX, y: e.clientY };
        schedule();
      };
      const onMouseOut = e => {
        if (disposed || (bayLease && !bayLease.isActive())) return;
        if (!e.relatedTarget) { ptr = null; schedule(); }
      };
      const moveOpts = { ...S.options, passive: true, capture: true };
      const outOpts = { ...S.options, passive: true };
      if (bayLease) {
        bayLease.addListener(S.doc, "pointermove", onPointerMove, moveOpts);
        bayLease.addListener(S.doc, "mouseout", onMouseOut, outOpts);
      } else {
        S.doc.addEventListener("pointermove", onPointerMove, moveOpts);
        S.doc.addEventListener("mouseout", onMouseOut, outOpts);
      }
    }
    S.options?.signal?.addEventListener("abort", () => {
      disposed = true;
      cancelGripFrame();
      bayLease?.dispose("abort");
      if (!bayLease) watch?.disconnect?.();
    }, { once: true });
    bayLease?.sync("init");

    // A supplied snapshot makes the stage's final bay pass write-only. Direct
    // callers retain the combined measure/layout seam.
    function layout(railRect, bar = measure()) {
      if (S.rail?.style && S.rail.style.getPropertyValue?.(BAR_VAR) !== bar) {
        if (bar) S.rail.style.setProperty(BAR_VAR, bar);
        else S.rail.style.removeProperty(BAR_VAR);
      }
      syncMode();
      const panelH = Math.max(0, Math.round(railRect?.height || 0));
      S.sceneBay = Math.round(sizing.value(BAY.fallback, Infinity, panelH + 24));
      const css = S.sceneBay + "px";
      for (const el of [S.rail, S.node]) {
        if (el?.style && el.style.getPropertyValue?.(BAY_VAR) !== css) el.style.setProperty(BAY_VAR, css);
      }
      const vrm = S.vrmHeight || 0;
      setKnob(S.grip, pinned() ? S.sceneBay : vrm, pinned() ? BAY.min : VRM.min, pinned() ? BAY.max : VRM.max);
      setKnob(crown, vrm, VRM.min, VRM.max);
      bayLease?.sync("layout");
    }

    return {
      measure,
      layout,
      // The rail grip sizes the character only outside the pinned modes; the
      // crown only inside them.
      drivesVrm(el) { return el === crown ? pinned() : !pinned(); },
      show(visible) { shown = !!visible; syncMode(); syncCrown(); bayLease?.sync(shown ? "show" : "hide"); },
      resizing() { return sizing.isActive(); },
      mode() { return mode; },
      reset() { sizing.reset(); }
    };
  }

  C.stageBay = { create, limits: BAY, TRACK };
})(window.WsCompanion);
