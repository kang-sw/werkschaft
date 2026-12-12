(function (C) {
  "use strict";

  // ============================================================================
  // Companion Messenger entry (Variant A) and the Messenger-only host
  // ============================================================================
  // messengerEntry is the circular Messenger trigger wherever no docked VRM
  // body is: the whole entry at the messenger level, and the avatar stage's
  // fallback while it has no VRM on screen. It rides one of two visible places:
  //   rail  - inside #rail-companion-slot as a ~58px footer (the rail stands
  //           docked: from 1600px expanded, or on Home at every width), with a
  //           hover-revealed settings gear and remote control beside the icon;
  //   float - draggable 44x44 circular launcher (badge only; auxiliary controls
  //           hidden) anchored from measured visible layout coordinates, with
  //           separate one- and two-column positions persisted in localStorage.
  //
  // mountMessengerHost is the messenger level's whole frontend: the entry, the
  // WsCompanionMessenger popup and its presence report. It never builds the
  // VRM stage, the pack loader, a canvas or a frame loop, never wakes the
  // reflex layer, and never targets a session frame (companion-gate stays
  // inactive); the Brain handoff reaches the popup through the shell's
  // companion-brain-state listener (WsCompanionMessenger.onBrainChanged).

  const RAIL_SLOT_PX = 58;
  const FLOAT_GAP = 10;
  const MARGIN = 12;
  // The 26px #shell-bottom bar plus the 12px margin the popup keeps above it.
  const BOTTOM_CLEAR = 38;
  // In the rail footer the popup opens beside the slot with its foot 10px
  // above the slot's (36px over the viewport foot, as in the mockup).
  const RAIL_POPUP_LIFT = 10;

  function tOr(key, fallback) {
    if (typeof window.wsT === "function") {
      const val = window.wsT(key);
      if (val && val !== key) return val;
    }
    return fallback;
  }

  function svgIcon(doc, parts) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = doc.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    for (const [tag, attrs] of parts) {
      const node = doc.createElementNS(ns, tag);
      for (const [name, value] of attrs) node.setAttribute(name, value);
      svg.append(node);
    }
    return svg;
  }

  function chatIcon(doc) {
    return svgIcon(doc, [
      ["path", [["d", "M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z"],
        ["fill", "none"], ["stroke", "currentColor"], ["stroke-width", "2"], ["stroke-linecap", "round"], ["stroke-linejoin", "round"]]],
      ...["9.2", "12.5", "15.8"].map(cx => ["circle", [["cx", cx], ["cy", "11.5"], ["r", "1.05"], ["fill", "currentColor"]]])
    ]);
  }

  function gearIcon(doc) {
    return svgIcon(doc, [
      ["circle", [["cx", "12"], ["cy", "12"], ["r", "8"], ["fill", "none"], ["stroke", "currentColor"], ["stroke-width", "4"], ["stroke-dasharray", "3.14 3.14"]]],
      ["circle", [["cx", "12"], ["cy", "12"], ["r", "5"], ["fill", "none"], ["stroke", "currentColor"], ["stroke-width", "2.5"]]]
    ]);
  }

  function mq(win, query) {
    return typeof win.matchMedia === "function" ? win.matchMedia(query) : null;
  }

  // messengerEntry(o) -> entry. o: { doc, signal, onToggle(button),
  // openSettings(opener) | null, allowDock() (may claim the rail slot),
  // vrmDocked() (a docked VRM body is the trigger: stand down),
  // onPlace(place) (each place change, and "hidden" once on dispose) }.
  function messengerEntry(o) {
    const doc = o.doc || document, win = window, root = doc.documentElement;
    const allowDock = o.allowDock || (() => true);
    const vrmDocked = o.vrmDocked || (() => false);
    const signal = o.signal;
    const listen = signal ? { signal } : undefined;
    const wideMq = mq(win, "(min-width: 1600px)");
    const L = win.WsCompanionLauncher || null;
    let storage = null;
    try { storage = win.localStorage || null; } catch (_) { storage = null; }
    let place = "", open = false, disposed = false, claimed = null;
    let syncRaf = 0;
    let watchedFrame = null, watchedInnerDoc = null, frameLoadHandler = null;
    let innerMO = null, innerRO = null, framesObserver = null, shellRO = null;

    const box = doc.createElement("div");
    box.className = "ws-companion-entry";
    box.dataset.place = "hidden";

    const button = doc.createElement("button");
    button.type = "button";
    button.id = "companion-narrow-entry";
    button.className = "ws-companion-narrow-entry";
    button.setAttribute("aria-haspopup", "dialog");
    button.setAttribute("aria-expanded", "false");
    button.setAttribute("aria-pressed", "false");
    button.setAttribute("aria-controls", "companion-messenger");
    // The hover pill renders the label (no native title, so no second tooltip).
    const tip = doc.createElement("span");
    tip.className = "ws-companion-fab-tip";
    tip.setAttribute("aria-hidden", "true");
    const badge = doc.createElement("span");
    badge.className = "ws-companion-unread";
    badge.hidden = true;
    button.append(chatIcon(doc), tip, badge);

    function clearFrameWatch() {
      if (watchedFrame && frameLoadHandler) {
        watchedFrame.removeEventListener?.("load", frameLoadHandler);
      }
      watchedFrame = null;
      watchedInnerDoc = null;
      frameLoadHandler = null;
      innerMO?.disconnect?.();
      innerMO = null;
      innerRO?.disconnect?.();
      innerRO = null;
    }

    function observeResize(ro, el) {
      if (!ro || !el) return;
      try { ro.observe(el); } catch (_) { /* detached or unsupported */ }
    }

    function syncFrameWatch(frameEl, innerDoc) {
      if (disposed) return;
      if (frameEl === watchedFrame && innerDoc === watchedInnerDoc) return;
      clearFrameWatch();
      if (!frameEl) return;
      watchedFrame = frameEl;
      watchedInnerDoc = innerDoc || null;
      frameLoadHandler = () => {
        watchedInnerDoc = null;
        scheduleSync();
      };
      frameEl.addEventListener?.("load", frameLoadHandler);
      if (!innerDoc) return;
      if (typeof MutationObserver === "function") {
        innerMO = new MutationObserver(scheduleSync);
        try {
          if (innerDoc.documentElement) {
            innerMO.observe(innerDoc.documentElement, { attributes: true, attributeFilter: ["data-convow", "data-file-preview"] });
          }
          const grid = innerDoc.getElementById?.("grid");
          if (grid) {
            innerMO.observe(grid, { attributes: true, attributeFilter: ["data-layout", "data-tab", "data-has-composer", "class"] });
          }
          const badges = innerDoc.querySelector?.(".cbadges");
          if (badges) {
            innerMO.observe(badges, { subtree: true, attributes: true, attributeFilter: ["hidden", "class"], childList: true });
          }
          const steer = innerDoc.getElementById?.("convo-steer-all-btn");
          if (steer) {
            innerMO.observe(steer, { attributes: true, attributeFilter: ["hidden", "class"] });
          }
        } catch (_) { /* best effort */ }
      }
      if (typeof ResizeObserver === "function") {
        innerRO = new ResizeObserver(scheduleSync);
        observeResize(innerRO, innerDoc.getElementById?.("grid"));
        observeResize(innerRO, innerDoc.querySelector?.("#composer, .composer"));
        observeResize(innerRO, innerDoc.querySelector?.("#bcol, .bcol"));
        observeResize(innerRO, innerDoc.querySelector?.("#conv-gal, .convo-shell"));
        observeResize(innerRO, innerDoc.getElementById?.("conv-viewport"));
        observeResize(innerRO, innerDoc.querySelector?.(".d-board-dial"));
        observeResize(innerRO, innerDoc.querySelector?.(".board-toolbar"));
      }
    }

    function clearFloatStyle() {
      if (box.style.left) box.style.left = "";
      if (box.style.top) box.style.top = "";
      if (box.style.bottom) box.style.bottom = "";
      delete box.dataset.tipX;
      delete box.dataset.tipY;
      delete box.dataset.dragging;
      root?.removeAttribute?.("data-companion-dragging");
    }

    const dragController = L && typeof L.createDragController === "function"
      ? L.createDragController({
          button,
          doc,
          win,
          storage,
          isFloating() { return !disposed && place === "float"; },
          measure() {
            const m = L.measureShellAndFrame(doc, win);
            syncFrameWatch(m.frameElement, m.frameDocument);
            return m;
          },
          applyPosition(point, tipAlign) {
            const left = point.x + "px";
            const top = point.y + "px";
            if (box.style.left !== left) box.style.left = left;
            if (box.style.top !== top) box.style.top = top;
            if (box.style.bottom !== "auto") box.style.bottom = "auto";
            if (box.dataset.tipX !== tipAlign.x) box.dataset.tipX = tipAlign.x;
            if (box.dataset.tipY !== tipAlign.y) box.dataset.tipY = tipAlign.y;
          },
          onDragStateChange(dragging) {
            if (dragging) {
              box.dataset.dragging = "1";
              root?.setAttribute?.("data-companion-dragging", "1");
            } else {
              delete box.dataset.dragging;
              root?.removeAttribute?.("data-companion-dragging");
            }
          },
          onReposition() {
            if (open) win.WsCompanionMessenger?.reposition?.();
          }
        })
      : null;

    button.addEventListener("pointerdown", event => {
      dragController?.handlePointerDown(event);
    }, listen);
    button.addEventListener("keydown", event => {
      dragController?.handleKeyDown(event);
    }, listen);
    button.addEventListener("click", event => {
      event.stopPropagation?.();
      if (dragController?.shouldSuppressClick()) return;
      o.onToggle?.(button);
    }, listen);

    const gear = doc.createElement("button");
    gear.type = "button";
    gear.className = "ws-companion-entry-gear";
    gear.title = tOr("js.companion.settings", "Companion settings");
    gear.setAttribute("aria-label", gear.title);
    gear.append(gearIcon(doc));
    if (typeof o.openSettings === "function") {
      gear.addEventListener("click", event => {
        event.stopPropagation?.();
        o.openSettings(gear);
      }, listen);
    } else {
      gear.hidden = true;
    }
    box.append(button, gear);
    const remote = window.wsCompanionRemote?.mount(box, "ws-companion-entry-gear", signal, gear.hidden);
    doc.body.append(box);

    function syncLabel() {
      const label = open ? tOr("js.companion.messenger.body_close", "Close messenger") : tOr("js.companion.messenger.body_open", "Open messenger");
      if (button.getAttribute("aria-label") !== label) button.setAttribute("aria-label", label);
      if (tip.textContent !== label) tip.textContent = label;
    }

    function railEls() {
      const rail = doc.getElementById("rail");
      const slot = rail?.querySelector?.("#rail-companion-slot") || null;
      return rail && slot ? { rail, slot } : null;
    }

    // Use the persistent rail column; overlay drawers and collapsed rails float.
    function railDocked() {
      if (root?.hasAttribute?.("data-home-rail")) return true;
      const wide = wideMq ? wideMq.matches : (win.innerWidth || 0) >= 1600;
      return wide && root?.getAttribute?.("data-rail-collapsed") !== "true";
    }

    function want() {
      if (disposed) return "hidden";
      if (vrmDocked()) return "hidden";
      if (railDocked() && allowDock() && railEls()) return "rail";
      return "float";
    }

    function claim(els) {
      const { rail, slot } = els;
      if (box.parentNode !== slot) slot.append(box);
      // A scenery-only stage sizes and docks the slot for its window bay: the
      // entry only rides inside it and never writes the slot's attributes.
      if (C.sceneryDockOwned) {
        delete slot.dataset.companionEntry;
        claimed = els;
        return;
      }
      if (slot.dataset.companionEntry !== "1") slot.dataset.companionEntry = "1";
      const px = RAIL_SLOT_PX + "px";
      if (rail.style.getPropertyValue("--companion-slot") !== px) rail.style.setProperty("--companion-slot", px);
      if (rail.dataset.companionDock !== "rail-slot") rail.dataset.companionDock = "rail-slot";
      if (slot.hidden) slot.hidden = false;
      claimed = els;
    }

    // release hands the slot back: its attributes are undone only while this
    // entry still holds them (the stage's clearRailDock drops the marker
    // before a VRM docks there).
    function release() {
      const els = claimed || railEls();
      claimed = null;
      if (box.parentNode !== doc.body && !disposed) doc.body.append(box);
      if (!els || els.slot.dataset.companionEntry !== "1") return;
      delete els.slot.dataset.companionEntry;
      els.rail.removeAttribute("data-companion-dock");
      els.rail.style.removeProperty("--companion-slot");
      els.slot.hidden = true;
    }

    function refresh() {
      if (disposed) return;
      const next = want();
      const changed = next !== place;
      if (changed && place === "float") {
        dragController?.cancel(false);
        clearFrameWatch();
        clearFloatStyle();
      }
      if (next === "rail") claim(railEls());
      else release();
      if (changed) {
        place = next;
        box.dataset.place = next;
        o.onPlace?.(next);
      }
      if (place === "float") {
        dragController?.sync(changed);
      } else {
        clearFloatStyle();
      }
    }

    function onChange() {
      refresh();
      if (open) window.WsCompanionMessenger?.reposition?.();
    }

    function scheduleSync() {
      if (disposed || place !== "float") return;
      if (typeof requestAnimationFrame !== "function") {
        dragController?.sync();
        if (open) window.WsCompanionMessenger?.reposition?.();
        return;
      }
      if (syncRaf) return;
      syncRaf = requestAnimationFrame(() => {
        syncRaf = 0;
        if (disposed || place !== "float") return;
        dragController?.sync();
        if (open) window.WsCompanionMessenger?.reposition?.();
      });
    }

    wideMq?.addEventListener?.("change", onChange, listen);
    // The scenery stage takes or returns the rail slot (see stage-layout).
    win.addEventListener("ws-companion-scenery-dock", onChange, listen);
    win.addEventListener("resize", scheduleSync, listen);
    doc.addEventListener?.("ws-shell-route", scheduleSync, listen);

    let observer = null;
    if (typeof MutationObserver === "function" && root) {
      observer = new MutationObserver(onChange);
      observer.observe(root, {
        attributes: true,
        attributeFilter: ["data-home-rail", "data-rail-collapsed", "data-account-banner", "data-daemon-confirm", "data-dash-banner"]
      });
    }
    const framesEl = typeof doc.getElementById === "function" ? doc.getElementById("frames") : null;
    if (typeof MutationObserver === "function" && framesEl) {
      framesObserver = new MutationObserver(scheduleSync);
      framesObserver.observe(framesEl, { childList: true, subtree: true, attributes: true, attributeFilter: ["class"] });
    }
    if (typeof ResizeObserver === "function" && typeof doc.querySelector === "function") {
      shellRO = new ResizeObserver(scheduleSync);
      for (const sel of [".stage-well-bg", "#shell-bottom", ".dwrap > .top", ".dwrap > .account-banner", ".dwrap > .daemon-confirm-banner", ".dwrap > #dash-banner"]) {
        observeResize(shellRO, doc.querySelector(sel));
      }
    }
    syncLabel();

    // placePopup lays the messenger out in four directions around the floating
    // launcher; null leaves the beside-anchor layout (rail slot or docked body).
    function placePopup(viewport, size) {
      if (place !== "float") return null;
      const r = typeof button.getBoundingClientRect === "function" ? button.getBoundingClientRect() : null;
      if (!r || !(r.width > 0)) return null;
      if (L && typeof L.computeFloatingPopupRect === "function") {
        return L.computeFloatingPopupRect(r, viewport, size, dragController?.getPopupSafeArea?.() || null);
      }
      const vw = Math.max(320, Number(viewport?.width) || 1280);
      const vh = Math.max(320, Number(viewport?.height) || 800);
      const width = Math.min(Number(size?.width) || 360, vw - MARGIN * 2);
      const height = Math.min(Number(size?.height) || 540, Math.max(240, vh - BOTTOM_CLEAR - MARGIN));
      const left = Math.min(Math.max(MARGIN, Math.round(r.left)), vw - width - MARGIN);
      const top = r.top - FLOAT_GAP - height >= MARGIN
        ? Math.round(r.top - FLOAT_GAP - height)
        : Math.min(vh - BOTTOM_CLEAR - height, Math.round(r.bottom + FLOAT_GAP));
      return { left: Math.round(left), top: Math.max(MARGIN, top), width: Math.round(width), height: Math.round(height), caretSide: "none", caretBottom: 0 };
    }

    return {
      el: box,
      button,
      badge,
      gear,
      refresh,
      placePopup,
      place() { return place; },
      launcherState() { return dragController?.getState?.() || null; },
      contains(target) { return !!target && (target === box || !!box.contains?.(target)); },
      // anchorRect is the slot while the entry rides it (its foot lifted so
      // the popup clears #shell-bottom), else the icon.
      anchorRect() {
        const host = place === "rail" ? claimed?.slot : (place === "hidden" ? null : button);
        if (!host || typeof host.getBoundingClientRect !== "function") return null;
        const r = host.getBoundingClientRect();
        if (!r || !(r.width > 0) || !(r.height > 0)) return null;
        if (place !== "rail") return r;
        // A scenery stage sizes the slot for its bay (taller than the footer):
        // the entry sits at its foot, so anchor the popup to a footer-sized
        // strip there, as it would sit in the 58px slot.
        if (C.sceneryDockOwned) {
          const strip = Math.min(r.height, RAIL_SLOT_PX);
          return { left: r.left, top: r.bottom - strip, right: r.right, bottom: r.bottom - RAIL_POPUP_LIFT, width: r.width, height: Math.max(1, strip - RAIL_POPUP_LIFT) };
        }
        const height = Math.max(1, r.height - RAIL_POPUP_LIFT);
        return { left: r.left, top: r.top, right: r.right, bottom: r.top + height, width: r.width, height };
      },
      setOpen(isOpen) {
        open = !!isOpen;
        const flag = open ? "true" : "false";
        button.setAttribute("aria-expanded", flag);
        button.setAttribute("aria-pressed", flag);
        syncLabel();
      },
      setUnread(count) {
        const n = Number.isFinite(count) ? Math.max(0, Math.floor(count)) : 0;
        badge.hidden = n <= 0;
        badge.textContent = n > 9 ? "9+" : (n > 0 ? String(n) : "");
        button.dataset.unread = n > 0 ? "1" : "0";
      },
      dispose() {
        if (disposed) return;
        if (syncRaf && typeof cancelAnimationFrame === "function") {
          cancelAnimationFrame(syncRaf);
          syncRaf = 0;
        }
        dragController?.dispose();
        clearFloatStyle();
        clearFrameWatch();
        remote?.dispose();
        observer?.disconnect();
        framesObserver?.disconnect();
        shellRO?.disconnect();
        release();
        disposed = true;
        box.remove();
        if (place !== "hidden") {
          place = "hidden";
          o.onPlace?.("hidden");
        }
      }
    };
  }

  // mountMessengerHost(config, openSettings, onEntryPlace) mounts the
  // Messenger-only host (entry, popup and presence) without the VRM stage.
  function mountMessengerHost(config, openSettings, onEntryPlace) {
    const M = window.WsCompanionMessenger;
    const cancel = new AbortController();
    const entry = messengerEntry({
      doc: document,
      signal: cancel.signal,
      openSettings: typeof openSettings === "function" ? openSettings : null,
      onToggle(button) { M?.toggle?.(button); },
      onPlace: typeof onEntryPlace === "function" ? onEntryPlace : null
    });
    entry.refresh();
    if (M && typeof M.mount === "function") {
      M.mount({
        getAnchorRect: entry.anchorRect,
        placePopup: entry.placePopup,
        getChatButton() { return entry.button; },
        // The entry toggles on its own click; its pointerdown must not close first.
        isToggleTarget(target) { return entry.contains(target); },
        openSettings: typeof openSettings === "function" ? openSettings : null,
        // No body to animate: a send does not wake the reflex layer.
        reflex: false,
        onOpenChange(isOpen) {
          C.messengerPresence?.set?.(isOpen);
          entry.setOpen(isOpen);
        },
      });
    }
    let disposed = false, railFrame = 0;
    const api = {
      level: "messenger",
      apply() { entry.refresh(); },
      railSwapped() {
        if (disposed) return;
        entry.refresh();
        // The scenery stage synchronizes its bay in the preceding frame callback.
        if (railFrame) cancelAnimationFrame(railFrame);
        railFrame = requestAnimationFrame(() => {
          railFrame = 0;
          if (disposed) return;
          entry.refresh();
          M?.reposition?.();
        });
      },
      phoneState(snap) { entry.setUnread(snap?.unreadClient); },
      entry,
      dispose() {
        if (disposed) return;
        disposed = true;
        if (C.messengerHost === api) C.messengerHost = null;
        if (railFrame) cancelAnimationFrame(railFrame);
        M?.dispose?.();
        C.messengerPresence?.set?.(false);
        cancel.abort();
        entry.dispose();
      }
    };
    C.messengerHost = api;
    return api;
  }

  C.messengerEntry = messengerEntry;
  C.mountMessengerHost = mountMessengerHost;
})(window.WsCompanion);
