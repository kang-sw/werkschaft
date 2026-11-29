(function (C) {
  "use strict";

  function quickMenu(node, hit, menu, options, { returnHome, resetSize, mute, reloadPack, notice, openSettings, onOpen, extraTriggers }) {
    const doc = document, signal = options.signal;
    const triggers = [hit].concat(Array.isArray(extraTriggers) ? extraTriggers.filter(Boolean) : []);
    let width = 0, height = 0, activeTrigger = hit;
    function canWrite() { return doc.documentElement.hasAttribute("data-sysopen"); }
    function measure() { width = menu.offsetWidth; height = menu.offsetHeight; }
    // The trigger's aria-expanded belongs to the messenger dialog the body
    // toggles; this context menu never writes it.
    function close() { menu.hidden = true; }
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

    function rebuild() {
      menu.replaceChildren();
      function action(key, callback) {
        const button = doc.createElement("button");
        button.type = "button";
        button.textContent = wsT(key);
        button.addEventListener("click", callback);
        menu.append(button);
      }
      action("js.companion.return_home", returnHome);
      action("js.companion.reset_size", resetSize);
      action("js.companion.hide", mute);
      if (openSettings) action("js.companion.settings", () => { close(); openSettings(hit); });
      if (canWrite()) action("js.companion.reload", reload);
      if (!menu.hidden) measure();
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
