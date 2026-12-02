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

  function create(S, deps) {
    let mode = "bottom", shown = false;
    const crown = S.crown || null;
    const pinned = () => mode !== "bottom";
    S.sceneBay = BAY.fallback;
    const sizing = C.resizeControl(S.grip, S.options, () => S.sceneBay, deps.changed, {
      key: BAY.key,
      min: BAY.min,
      max: BAY.max,
      verticalOnly: true,
      active: () => deps.docked() && (mode === "scene-front" || mode === "menu-slot")
    });

    function syncCrown() {
      const hidden = !shown || !pinned();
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
      syncCrown();
      return true;
    }

    if (S.rail && typeof MutationObserver === "function") {
      const watch = new MutationObserver(() => { if (syncMode()) deps.changed(); });
      watch.observe(S.rail, { attributes: true, attributeFilter: ["data-companion-window-mode"] });
      S.options?.signal?.addEventListener("abort", () => watch.disconnect(), { once: true });
    }

    // Runs last in the layout pass, after its final read: the one read here
    // (the card rail's scrollbar width) lands on the layout those reads already
    // flushed, and the bay writes force no later read in the pass. Inline style
    // writes happen only when the value changes.
    function layout(railRect) {
      const raw = S.rail?.dataset?.companionWindowMode;
      const list = raw === "menu-slot" || raw === "menu-full" ? S.rail.querySelector?.("#rlist") : null;
      // Classic scrollbars take room from the card rail's right gutter; overlay
      // or hidden ones take none, so the CSS pads the difference back.
      const bar = list ? Math.max(0, list.offsetWidth - list.clientWidth) + "px" : "";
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
    }

    return {
      layout,
      // The rail grip sizes the character only outside the pinned modes; the
      // crown only inside them.
      drivesVrm(el) { return el === crown ? pinned() : !pinned(); },
      show(visible) { shown = !!visible; syncCrown(); },
      resizing() { return sizing.isActive(); },
      mode() { return mode; },
      reset() { sizing.reset(); }
    };
  }

  C.stageBay = { create, limits: BAY };
})(window.WsCompanion);
