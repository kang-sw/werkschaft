(function (C) {
  "use strict";

  function quickMenu(node, hit, menu, options, { returnHome, resetSize, mute, reloadPack, notice, openSettings, onOpen, extraTriggers, getConfig, setConfig, getActiveVrmPackId, getCharacterHidden }) {
    const doc = document, signal = options.signal;
    const triggers = [hit].concat(Array.isArray(extraTriggers) ? extraTriggers.filter(Boolean) : []);
    let width = 0, height = 0, activeTrigger = hit, pendingFocusKey = "";
    function canWrite() { return doc.documentElement.hasAttribute("data-sysopen"); }
    function measure() { width = menu.offsetWidth; height = menu.offsetHeight; }
    // The trigger's aria-expanded belongs to the messenger dialog the body
    // toggles; this context menu never writes it.
    function close() { pendingFocusKey = ""; menu.hidden = true; }
    function openMenu(event) {
      event.preventDefault();
      activeTrigger = event.currentTarget || hit;
      rebuild();
      menu.hidden = false;
      measure();
      onOpen?.();
      menu.querySelector("button")?.focus({ preventScroll: true });
    }
    for (const trig of triggers) {
      trig.addEventListener("contextmenu", openMenu, options);
      trig.addEventListener("keydown", event => {
        if (event.key === "ContextMenu" || event.key === "F10" && event.shiftKey) openMenu(event);
      }, options);
    }
    doc.addEventListener("pointerdown", event => { if (!node.contains(event.target)) close(); }, options);
    doc.addEventListener("keydown", event => {
      if (event.key === "Escape" && !menu.hidden) { close(); (activeTrigger || hit).focus({ preventScroll: true }); }
    }, options);

    async function reload() {
      close();
      if (!canWrite()) return;
      try {
        await reloadPack();
      } catch (error) {
        if (!signal.aborted) notice(error.status === 403 || error.status === 404 ? "reload_denied" : "reload_failed");
      }
    }

    function rebuild(restoreKey) {
      const active = doc.activeElement;
      const focusKey = restoreKey || pendingFocusKey || (active && menu.contains(active) && active.dataset?.configKey) || "";
      const selects = Object.create(null);
      menu.replaceChildren();
      function action(key, callback) {
        const button = doc.createElement("button");
        button.type = "button";
        button.textContent = wsT(key);
        button.addEventListener("click", callback);
        menu.append(button);
      }
      const registry = window.WsCompanionScenes;
      if (canWrite() && registry && getConfig && setConfig) {
        const cfg = getConfig() || {}, scene = cfg.stageScene || "off";
        function selector(key, labelKey, choices, selected) {
          const label = doc.createElement("label"), select = doc.createElement("select");
          select.dataset.configKey = key;
          selects[key] = select;
          label.textContent = wsT(labelKey);
          for (const view of choices) {
            const option = doc.createElement("option");
            option.value = view.id;
            option.textContent = wsT(view.labelKey);
            option.selected = view.id === selected;
            select.append(option);
          }
          select.value = selected;
          select.addEventListener("change", async () => {
            if (!canWrite()) { rebuild(); return; }
            const hadFocus = doc.activeElement === select;
            if (hadFocus) pendingFocusKey = key;
            select.disabled = true;
            let ok = false;
            try { await setConfig(key, select.value); ok = true; }
            catch (_) {
              if (window.WsToast) window.WsToast.show(wsT("js.companion.settings_failed"), { kind: "error" });
              else notice?.("settings_failed");
            }
            if (signal.aborted) return;
            pendingFocusKey = "";
            if (!ok) { rebuild(hadFocus ? key : ""); return; }
            if (menu.contains(select)) {
              select.disabled = false;
              if (hadFocus && !menu.hidden) select.focus({ preventScroll: true });
            }
          });
          label.append(select);
          menu.append(label);
        }
        selector("dashboard.companion_stage_scene", "js.settings.key.dashboard.companion_stage_scene.label", registry.SCENES.map(id => ({ id, labelKey: registry.SCENE_LABELS[id] })), scene);
        const views = registry.viewsFor(scene);
        if (views.length > 1) selector("dashboard.companion_stage_scene_view", "js.settings.key.dashboard.companion_stage_scene_view.label", views, registry.resolveView(scene, cfg.stageSceneView).id);
        if (scene !== "off") selector("dashboard.companion_window_mode", "js.settings.key.dashboard.companion_window_mode.label", [
          { id: "bottom", labelKey: "js.settings.key.dashboard.companion_window_mode.bottom" },
          { id: "scene-front", labelKey: "js.settings.key.dashboard.companion_window_mode.scene-front" },
          { id: "menu-slot", labelKey: "js.settings.key.dashboard.companion_window_mode.menu-slot" },
          { id: "menu-full", labelKey: "js.settings.key.dashboard.companion_window_mode.menu-full" }
        ], cfg.windowMode || "bottom");
      }
      action("js.companion.return_home", returnHome);
      action("js.companion.reset_size", resetSize);
      action(getCharacterHidden?.() ? "js.companion.show" : "js.companion.hide", mute);
      if (openSettings) action("js.companion.settings", () => { close(); openSettings(hit); });
      if (canWrite() && getActiveVrmPackId?.()) action("js.companion.open_studio_sm", () => {
        close();
        const packId = getActiveVrmPackId();
        if (canWrite() && packId) window.open("/companion/studio?pack=" + encodeURIComponent(packId) + "&tab=sm", "_blank", "noopener");
      });
      if (canWrite()) action("js.companion.reload", reload);
      if (!menu.hidden) {
        measure();
        if (focusKey) {
          const target = selects[focusKey] || selects["dashboard.companion_stage_scene"] || menu.querySelector("button");
          target?.focus({ preventScroll: true });
        }
      }
    }

    return { close, rebuild, measure,
      place(x, bottom, vw, vh) {
        if (menu.hidden) return;
        const left = C.clamp(x, 6, Math.max(6, vw - width - 6));
        const top = C.clamp(bottom - height, 6, Math.max(6, vh - height - 6));
        menu.style.transform = "translate3d(" + left + "px," + top + "px,0)";
      }
    };
  }

  C.quickMenu = quickMenu;
})(window.WsCompanion);
