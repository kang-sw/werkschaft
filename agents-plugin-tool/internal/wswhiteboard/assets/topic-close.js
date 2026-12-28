// Delegated once: live topic swaps keep their header controls without rebinding.
;(function () {
  var d = document;
  // The composer may already be listening when a board mounts or rebinds.
  d.dispatchEvent(new CustomEvent("wb-topic-rubber-stamp-sync", {}));
  if (d._wbTopicClose) return;
  d._wbTopicClose = true;
  var active = null, pending = Object.create(null);

  // Scrolling brings headers under a stationary pointer before the frame's
  // reads. Change their flex allocation only in the shared write phase.
  var column = d.body.classList.contains("dash") && d.getElementById("bcol");
  if (column) {
    // Keep a tray already revealed by CSS while the board script loaded.
    var hovered = column.querySelector(".tophead:hover");
    if (hovered) hovered.classList.add("wb-tbar-hover");
    column.setAttribute("data-wb-phased-trays", "");
    function hoverTray(event) {
      if (event.pointerType === "touch") return;
      var head = event.target.closest(".tophead");
      if (!head || head.contains(event.relatedTarget)) return;
      var over = event.type === "pointerover";
      window.wsWritePhase(function () {
        head.classList.toggle("wb-tbar-hover", over && column.contains(head));
      }, { owner: head, key: "tray-hover" });
    }
    column.addEventListener("pointerover", hoverTray, true);
    column.addEventListener("pointerout", hoverTray, true);
  }

  function identity() {
    var root = d.documentElement;
    return {
      rid: root.getAttribute("data-rid") || root.getAttribute("data-wb-reply") || "",
      incarnation: root.getAttribute("data-board-incarnation")
    };
  }
  function requestStamp(button) {
    var topic = button.closest("section.topic");
    if (button.hidden || button.disabled || !topic || topic.classList.contains("closed")) return;
    var id = identity(), name = topic.getAttribute("data-topic");
    if (!id.rid || id.incarnation === null || !name) return;
    var title = topic.querySelector(":scope > .tophead > .tbar .tname");
    button.dispatchEvent(new CustomEvent("wb-topic-rubber-stamp", { bubbles: true, detail: {
      rid: id.rid, incarnation: id.incarnation, topic: name, title: title && title.textContent || name,
      on: button.getAttribute("data-stamp-committed") === "off"
    } }));
  }
  function same(view) {
    var now = identity();
    return now.rid === view.rid && now.incarnation === view.incarnation &&
      view.button.isConnected && !view.topic.classList.contains("closed");
  }
  function dismiss(focus) {
    if (!active) return;
    var view = active;
    active = null;
    if (view.observer) view.observer.disconnect();
    if (view.pop.hidePopover) {
      try { view.pop.hidePopover(); } catch (e) { /* already removed */ }
    }
    view.pop.remove();
    view.button.setAttribute("aria-expanded", "false");
    if (focus && view.button.isConnected) view.button.focus({ preventScroll: true });
  }
  function position(view) {
    // Two geometry reads per open/reposition; no frame loop or idle observer.
    var anchor = view.button.getBoundingClientRect(), box = view.pop.getBoundingClientRect();
    var left = Math.max(8, Math.min(anchor.right - box.width, window.innerWidth - box.width - 8));
    var top = anchor.bottom + 6;
    if (top + box.height > window.innerHeight - 8) top = anchor.top - box.height - 6;
    top = Math.max(8, Math.min(top, window.innerHeight - box.height - 8));
    view.pop.style.left = left + "px";
    view.pop.style.top = top + "px";
  }
  function element(tag, cls, text, parent) {
    var el = d.createElement(tag);
    el.className = cls;
    if (text) el.textContent = text;
    if (tag === "button") el.type = "button";
    parent.appendChild(el);
    return el;
  }
  function busy(view, on) {
    view.button.disabled = view.cancel.disabled = view.confirm.disabled = on;
    view.pop.setAttribute("aria-busy", on ? "true" : "false");
  }
  function admission(view, phase) {
    d.dispatchEvent(new CustomEvent("wb-topic-close-admission", { detail: {
      rid: view.rid, incarnation: view.incarnation, topic: view.name, phase: phase, attempt: view.closeAttempt
    } }));
  }
  function submit(view) {
    if (view.confirm.disabled) return;
    // A session swap or board replacement must never retarget an old dialog.
    if (!same(view)) { dismiss(false); return; }
    if (!view.rid || view.incarnation === null || !window.fetch) {
      view.error.hidden = false;
      return;
    }
    if (pending[view.key]) return;
    pending[view.key] = [view];
    view.error.hidden = true;
    busy(view, true);
    view.closeAttempt = {};
    admission(view, "start");
    Promise.resolve().then(function () {
      return window.fetch("/s/" + encodeURIComponent(view.rid) + "/board/close", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ topic: view.name, incarnation: view.incarnation })
      });
    }).then(function (response) {
      if (!response.ok) throw new Error("close failed");
      admission(view, "confirmed");
      // The streamed topic is authoritative. Keep its old X disabled until
      // that update replaces it, so another click cannot repeat the close.
      if (active && active.key === view.key) dismiss(false);
    }).catch(function () {
      admission(view, "cancel");
      pending[view.key].forEach(function (waiting) { waiting.button.disabled = false; });
      if (!active || active.key !== view.key || !same(active)) return;
      busy(active, false);
      active.error.hidden = false;
    }).then(function () {
      delete pending[view.key];
    });
  }
  function open(button) {
    if (button.disabled) return;
    if (active && active.button === button) { dismiss(true); return; }
    dismiss(false);
    var topic = button.closest("section.topic");
    if (!topic || topic.classList.contains("closed")) return;
    var id = identity(), pop = d.createElement("div");
    var view = {
      button: button, topic: topic, pop: pop, rid: id.rid,
      incarnation: id.incarnation, name: topic.getAttribute("data-topic")
    };
    view.key = JSON.stringify([view.rid, view.incarnation, view.name]);
    pop.className = "wb-topic-close-pop";
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-label", wsT("js.wb.topic.close.question"));
    pop.setAttribute("popover", "manual");
    element("p", "wb-topic-close-message", wsT("js.wb.topic.close.message"), pop);
    // The rendered count covers open policy/check asks, including held asks
    // and content detached by virtualization; technical acknowledgements are separate.
    var count = Number(button.getAttribute("data-open-ask-count")) || 0;
    var asks = element("p", "wb-topic-close-asks", wsT("js.wb.topic.close.asks", count), pop);
    asks.hidden = count === 0;
    view.error = element("p", "wb-topic-close-error", wsT("js.wb.topic.close.error"), pop);
    view.error.setAttribute("role", "alert");
    view.error.hidden = true;
    var actions = element("div", "wb-topic-close-actions", "", pop);
    view.cancel = element("button", "wb-topic-close-cancel", wsT("js.wb.topic.close.cancel"), actions);
    view.confirm = element("button", "wb-topic-close-confirm", wsT("js.wb.topic.close.confirm"), actions);
    view.cancel.addEventListener("click", function () { dismiss(true); });
    view.confirm.addEventListener("click", function () { submit(view); });
    d.body.appendChild(pop);
    active = view;
    button.setAttribute("aria-expanded", "true");
    if (pop.showPopover) {
      try { pop.showPopover(); } catch (e) { /* fixed-position fallback */ }
    }
    position(view);
    view.cancel.focus({ preventScroll: true });
    if (pending[view.key]) {
      pending[view.key].push(view);
      busy(view, true);
    }
    if (window.MutationObserver) {
      view.observer = new window.MutationObserver(function () {
        if (!same(view)) dismiss(false);
      });
      view.observer.observe(d.documentElement, { attributes: true, attributeFilter: ["data-rid", "data-wb-reply", "data-board-incarnation"] });
      view.observer.observe(topic, { attributes: true, attributeFilter: ["class"] });
      // Observe removals only while the confirmation is visible.
      view.observer.observe(d.body, { childList: true, subtree: true });
    }
  }
  // Dashboard decoration explicitly claims fold ownership before interaction.
  // Standalone pages use their local DOM state and the shared header contract.
  function standaloneFold(event) {
    var icon = event.target.closest && event.target.closest(".topic-state");
    var topic = icon && icon.closest("section.topic"), bar = topic && topic.querySelector(".tophead > .tbar");
    if (!topic || icon.parentNode !== bar || topic.getAttribute("data-wb-fold-owner") === "dashboard") return false;
    var on = topic.getAttribute("data-size") !== "fold";
    topic.setAttribute("data-wb-fold-owner", "standalone");
    topic.setAttribute("data-size", on ? "fold" : "base");
    icon.setAttribute("aria-expanded", String(!on));
    event.preventDefault();
    return true;
  }
  d.addEventListener("click", function (event) {
    if (standaloneFold(event)) return;
    var toggle = event.target.closest && event.target.closest("button.wb-tbar-toggle");
    if (toggle) {
      var head = toggle.closest(".tophead");
      Array.prototype.forEach.call(d.querySelectorAll(".tophead.wb-tbar-open"), function (other) {
        if (other === head) return;
        other.classList.remove("wb-tbar-open");
        other.querySelector(".wb-tbar-toggle").setAttribute("aria-expanded", "false");
      });
      var expanded = head.classList.toggle("wb-tbar-open");
      toggle.setAttribute("aria-expanded", String(expanded));
      event.preventDefault();
      return;
    }
    // A touch tray closes when the user leaves its header; its collapsed
    // chevron becomes the next tap target again.
    Array.prototype.forEach.call(d.querySelectorAll(".tophead.wb-tbar-open"), function (head) {
      if (head.contains(event.target)) return;
      head.classList.remove("wb-tbar-open");
      head.querySelector(".wb-tbar-toggle").setAttribute("aria-expanded", "false");
    });
    var button = event.target.closest && event.target.closest("button.wb-topic-close");
    if (button) {
      event.preventDefault();
      event.stopPropagation();
      open(button);
      return;
    }
    if (active && !active.pop.contains(event.target)) dismiss(false);
    var stamp = event.target.closest && event.target.closest("button.wb-topic-rubber-stamp");
    if (stamp) requestStamp(stamp);
  });
  d.addEventListener("keydown", function (event) {
    if ((event.key === "Enter" || event.key === " ") && standaloneFold(event)) return;
    if (!active) return;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      dismiss(true);
    } else if (event.key === "Tab") {
      // Keep keyboard confirmation inside its two explicit actions.
      var next = event.shiftKey ? active.confirm : active.cancel;
      if (d.activeElement === (event.shiftKey ? active.cancel : active.confirm)) {
        event.preventDefault();
        next.focus({ preventScroll: true });
      }
    }
  });
  function moved(event) {
    if (!active || (event && active.pop.contains(event.target))) return;
    dismiss(false);
  }
  // Dismiss on scrolling rather than schedule geometry work for every frame.
  d.addEventListener("scroll", function (event) {
    // Other panes can auto-follow output without moving this anchor.
    var target = event.target;
    if (active && (target === d || (target.contains && target.contains(active.button)))) moved(event);
  }, true);
  window.addEventListener("resize", moved);
})();
