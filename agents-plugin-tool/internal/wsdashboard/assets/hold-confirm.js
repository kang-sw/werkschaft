(function () {
  var DEFAULT_DURATION = 1500;
  var active = null;
  var rejection = null;
  var cancelledPointer = null;
  var suppressedEl = null;
  var suppressedTimer = 0;
  var lastPointerCancelAt = 0;

  function isInside(el, e) {
    // Native pointers already have a hit-tested target. Keep the coordinate
    // path for window-dispatched events with no element target.
    if (e.target && e.target.nodeType === 1) return el.contains(e.target);
    var x = e.clientX, y = e.clientY;
    if (!el || typeof el.getBoundingClientRect !== "function") return false;
    var r = el.getBoundingClientRect();
    if (!r || (r.width === 0 && r.height === 0)) return false;
    return x >= r.left && x <= r.right && y >= r.top && y <= r.bottom;
  }

  function defaultCanStart(el) {
    return !!el && !el.disabled && el.getAttribute("aria-disabled") !== "true";
  }

  function defaultShouldHold() {
    return true;
  }

  function suppressClick(el) {
    suppressedEl = el;
    if (suppressedTimer) clearTimeout(suppressedTimer);
    suppressedTimer = setTimeout(function () {
      suppressedEl = null;
      suppressedTimer = 0;
    }, 80);
  }

  function clearSuppression() {
    suppressedEl = null;
    if (suppressedTimer) {
      clearTimeout(suppressedTimer);
      suppressedTimer = 0;
    }
  }

  function resetPointerSuppression(e) {
    if (e.isPrimary === false) return;
    if (cancelledPointer && cancelledPointer.pointerId !== undefined && e.pointerId !== undefined && e.pointerId !== cancelledPointer.pointerId) return;
    cancelledPointer = null;
    clearSuppression();
  }

  function durationFor(el, value) {
    // Browsers truncate timer delays to signed 32-bit integers. Never turn
    // an invalid delay into an immediate destructive confirmation.
    try {
      if (typeof value === "function") value = value(el);
    } catch (_) {
      return DEFAULT_DURATION;
    }
    return Number.isFinite(value) && value > 0 && value <= 2147483647 ? value : DEFAULT_DURATION;
  }

  function eligible(h) {
    var el = h.el;
    return el.isConnected && !el.hidden && !document.hidden &&
      (!h.opts.rejectText || (defaultCanStart(el) && (h.opts.shouldHold || defaultShouldHold)(el))) &&
      (!h.group || (h.group.container.contains(el) && el.closest(h.group.selector) === el)) &&
      (h.opts.canStart || defaultCanStart)(el);
  }

  function clearRejection() {
    if (!rejection) return;
    var h = rejection;
    rejection = null;
    clearTimeout(h.timer);
    if (h.observer) h.observer.disconnect();
    h.el.classList.remove("d-hold-rejected");
    h.badge.remove();
  }

  // Observe only the live target. This also retires a ready hold (no timer
  // left) when a render removes the button without destroying its controller.
  function watchTarget(h) {
    if (!window.IntersectionObserver) return;
    var fallback = h.badge && !window.CSS.supports("(position-area: top span-all) and (justify-self: anchor-center)");
    if (fallback) h.badge.style.visibility = "hidden";
    var observer = new window.IntersectionObserver(function (entries) {
      if (h.observer !== observer || (active !== h && rejection !== h)) return;
      var target = entries.find(function (entry) { return entry.target === h.el; });
      if (!target) return;
      if (!target.isIntersecting || !h.el.isConnected) {
        if (active === h) cancelActive(h.source === "pointer", "detached");
        else clearRejection();
        return;
      }
      // Older engines lack CSS anchors. Use the observer's initial pair of
      // boxes, including in standalone Studio, without forcing layout.
      if (!fallback) return;
      var badge = entries.find(function (entry) { return entry.target === h.badge; });
      if (!badge) return;
      var r = target.boundingClientRect, b = badge.boundingClientRect;
      var x = r.left + (r.width - b.width) / 2, y = r.top - b.height - 6;
      h.badge.style.left = "clamp(6px, " + x + "px, 100% - " + (b.width + 6) + "px)";
      h.badge.style.top = "clamp(6px, " + (y < 6 ? r.bottom + 6 : y) + "px, 100% - " + (b.height + 6) + "px)";
      h.badge.style.visibility = "visible";
    });
    h.observer = observer;
    observer.observe(h.el);
    if (fallback) observer.observe(h.badge);
  }

  function reject(h) {
    var text = h.opts.rejectText;
    if (typeof text === "function") text = text(h.el);
    if (typeof text !== "string" || !text.trim()) return;
    var badge = document.createElement("span");
    badge.className = "d-hold-reject-badge";
    badge.setAttribute("role", "status");
    badge.textContent = text;
    h.el.classList.add("d-hold-rejected");
    document.body.appendChild(badge);
    h.badge = badge;
    rejection = h;
    h.timer = setTimeout(clearRejection, 1600);
    watchTarget(h);
    try {
      if (window.navigator && window.navigator.vibrate) window.navigator.vibrate(40);
    } catch (_) { /* Haptics may be blocked by the host. */ }
  }

  function clearVisuals(h) {
    if (!h) return;
    if (h.observer) h.observer.disconnect();
    if (h.timer) {
      clearTimeout(h.timer);
      h.timer = 0;
    }
    if (h.el) {
      h.el.removeAttribute("data-hold-state");
      h.el.classList.remove("d-hold-active", "d-hold-ready", "d-hold-progress");
      if (h.el.style) h.el.style.removeProperty("--d-hold-dur");
    }
    if (h.row) h.row.classList.remove("d-holding");
  }

  function cancelActive(fromPointer, reason) {
    if (!active) return;
    var h = active;
    active = null;
    if (fromPointer) lastPointerCancelAt = Date.now();
    clearVisuals(h);
    if (reason === "early-release") reject(h);
    if (h.opts && typeof h.opts.onCancel === "function") h.opts.onCancel(h.el, reason || "cancel");
  }

  function startHold(el, opts, meta) {
    if (document.hidden || el.hidden || !el.isConnected) return;
    cancelActive(false, "replaced");
    clearRejection();
    var dur = durationFor(el, opts.duration);
    var row = el.closest ? (el.closest(".rs") || el.closest(".vrow") || el.closest(".vgroup")) : null;
    var h = {
      el: el,
      opts: opts,
      row: row,
      group: meta.group,
      source: meta.source,
      pointerId: meta.pointerId,
      key: meta.key,
      ready: false,
      timer: 0
    };
    active = h;
    el.setAttribute("data-hold-mode", opts.mode || "bar");
    el.setAttribute("data-hold-state", "holding");
    if (el.style) el.style.setProperty("--d-hold-dur", dur + "ms");
    el.classList.add("d-hold-active");
    if (opts.rejectText) el.classList.add("d-hold-progress");
    el.classList.remove("d-hold-ready");
    if (row) row.classList.add("d-holding");
    if (typeof opts.onStart === "function") opts.onStart(el);
    if (active !== h) return;
    watchTarget(h);
    h.timer = setTimeout(function () {
      if (active !== h) return;
      h.timer = 0;
      if (!eligible(h)) {
        cancelActive(h.source === "pointer", "detached");
        return;
      }
      h.ready = true;
      el.setAttribute("data-hold-state", "ready");
      el.classList.add("d-hold-ready");
      if (typeof opts.onReady === "function") opts.onReady(el);
    }, dur);
  }

  function finishHold(h) {
    active = null;
    clearVisuals(h);
    if (h.opts && typeof h.opts.onConfirm === "function") h.opts.onConfirm(h.el, true);
  }

  if (typeof window !== "undefined") {
    window.addEventListener("pointerdown", resetPointerSuppression, true);

    window.addEventListener("pointermove", function (e) {
      if (!active || active.source !== "pointer") return;
      if (active.pointerId !== undefined && e.pointerId !== undefined && e.pointerId !== active.pointerId) return;
      if (!eligible(active) || !isInside(active.el, e)) {
        cancelActive(true, "leave");
      }
    }, true);

    window.addEventListener("pointerup", function (e) {
      if (cancelledPointer && (cancelledPointer.pointerId === undefined || e.pointerId === undefined || e.pointerId === cancelledPointer.pointerId)) {
        var cancelled = cancelledPointer.el.deref();
        cancelledPointer = null;
        if (cancelled && cancelled.isConnected && isInside(cancelled, e)) suppressClick(cancelled);
      }
      if (!active || active.source !== "pointer") return;
      if (active.pointerId !== undefined && e.pointerId !== undefined && e.pointerId !== active.pointerId) return;
      var h = active;
      var inside = eligible(h) && isInside(h.el, e);
      suppressClick(h.el);
      if (h.ready && inside) {
        finishHold(h);
      } else {
        cancelActive(true, !h.ready && inside ? "early-release" : "leave");
      }
    }, true);

    window.addEventListener("pointercancel", function (e) {
      if (cancelledPointer && (cancelledPointer.pointerId === undefined || e.pointerId === undefined || e.pointerId === cancelledPointer.pointerId)) cancelledPointer = null;
      if (!active || active.source !== "pointer") return;
      if (active.pointerId !== undefined && e.pointerId !== undefined && e.pointerId !== active.pointerId) return;
      cancelActive(true, "cancel");
    }, true);

    window.addEventListener("keydown", function (e) {
      if (e.key !== "Escape") return;
      clearRejection();
      if (!active) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      cancelActive(false, "escape");
    }, true);

    window.addEventListener("keyup", function (e) {
      if (!active || active.source !== "key" || e.key !== active.key) return;
      e.preventDefault();
      var h = active;
      var alive = eligible(h);
      suppressClick(h.el);
      if (h.ready && alive) {
        finishHold(h);
      } else {
        cancelActive(false, !h.ready && alive ? "early-release" : "cancel");
      }
    }, true);

    window.addEventListener("blur", function () {
      onInactive("blur");
    });
  }

  if (typeof document !== "undefined") {
    document.addEventListener("visibilitychange", function () {
      if (document.hidden) onInactive("hidden");
    });
    document.addEventListener("blur", function (e) {
      if (rejection && e.target === rejection.el) clearRejection();
      if (active && e.target === active.el) cancelActive(false, "blur");
    }, true);
  }

  function onInactive(reason) {
    cancelledPointer = null;
    clearSuppression();
    clearRejection();
    cancelActive(false, reason);
  }

  function handlePointerDown(el, opts, e, group) {
    if (!el) return;
    if (typeof e.button === "number" && e.button !== 0) return;
    if (e.isPrimary === false) return;
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    var canStart = opts.canStart || defaultCanStart;
    if (!canStart(el)) return;
    var shouldHold = opts.shouldHold || defaultShouldHold;
    if (!shouldHold(el)) return;
    // Release implicit touch capture so leaving the button cancels the
    // gesture, including when the press began on an icon inside it.
    if (e.target && e.target.hasPointerCapture && e.target.hasPointerCapture(e.pointerId)) {
      e.target.releasePointerCapture(e.pointerId);
    }
    startHold(el, opts, { source: "pointer", pointerId: e.pointerId, group: group });
  }

  function handleKeyDown(el, opts, e, group) {
    if (!el) return;
    if (e.key !== " " && e.key !== "Enter") return;
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    var canStart = opts.canStart || defaultCanStart;
    if (!canStart(el)) return;
    var shouldHold = opts.shouldHold || defaultShouldHold;
    if (!shouldHold(el)) return;
    e.preventDefault();
    if (e.repeat) return;
    startHold(el, opts, { source: "key", key: e.key, group: group });
  }

  function handleClick(el, opts, e) {
    if (!el) return;
    if (suppressedEl === el) {
      clearSuppression();
      e.preventDefault();
      e.stopPropagation();
      return;
    }
    var canStart = opts.canStart || defaultCanStart;
    if (!canStart(el)) return;
    var shouldHold = opts.shouldHold || defaultShouldHold;
    if (shouldHold(el)) {
      e.preventDefault();
      e.stopPropagation();
      return;
    }
    e.preventDefault();
    if (typeof opts.onConfirm === "function") opts.onConfirm(el, false);
  }

  function attach(el, opts) {
    opts = opts || {};
    function cancel() {
      if (rejection && rejection.el === el) clearRejection();
      if (active && active.el === el) cancelActive(false);
    }
    function sync() {
      // Keep only a weak target until release so a trailing click cannot
      // undo sync when shouldHold switches to immediate activation.
      if (active && active.el === el && active.source === "pointer" && opts.shouldHold) {
        cancelledPointer = { el: new WeakRef(el), pointerId: active.pointerId };
      }
      cancel();
      var shouldHold = opts.shouldHold || defaultShouldHold;
      el.setAttribute("data-hold-mode", opts.mode || "bar");
      el.classList.toggle("d-hold-btn", !!shouldHold(el));
    }
    function onPointerDown(e) { resetPointerSuppression(e); handlePointerDown(el, opts, e); }
    function onPointerLeave() {
      if (active && active.el === el && active.source === "pointer") cancelActive(true, "leave");
    }
    function onKeyDown(e) { handleKeyDown(el, opts, e); }
    function onClick(e) { handleClick(el, opts, e); }

    sync();
    el.addEventListener("pointerdown", onPointerDown);
    el.addEventListener("pointerleave", onPointerLeave);
    el.addEventListener("keydown", onKeyDown);
    el.addEventListener("click", onClick);

    return {
      sync: sync,
      cancel: cancel,
      destroy: function () {
        if (cancelledPointer && cancelledPointer.el.deref() === el) cancelledPointer = null;
        if (suppressedEl === el) clearSuppression();
        cancel();
        el.removeEventListener("pointerdown", onPointerDown);
        el.removeEventListener("pointerleave", onPointerLeave);
        el.removeEventListener("keydown", onKeyDown);
        el.removeEventListener("click", onClick);
      }
    };
  }

  function delegate(container, selector, opts) {
    opts = opts || {};
    var group = { container: container, selector: selector };
    function cancel() {
      if (rejection && rejection.group === group) clearRejection();
      if (active && active.group === group) cancelActive(false);
    }
    function findTarget(t) {
      return t && t.closest ? t.closest(selector) : null;
    }
    function onPointerDown(e) {
      var el = findTarget(e.target);
      if (el && container.contains(el)) handlePointerDown(el, opts, e, group);
    }
    function onPointerOut(e) {
      if (!active || active.source !== "pointer") return;
      var el = findTarget(e.target);
      if (!el || el !== active.el) return;
      if (!e.relatedTarget || !el.contains(e.relatedTarget)) cancelActive(true, "leave");
    }
    function onKeyDown(e) {
      var el = findTarget(e.target);
      if (el && container.contains(el)) handleKeyDown(el, opts, e, group);
    }
    function onClick(e) {
      var el = findTarget(e.target);
      if (el && container.contains(el)) handleClick(el, opts, e);
    }

    container.addEventListener("pointerdown", onPointerDown);
    container.addEventListener("pointerout", onPointerOut);
    container.addEventListener("keydown", onKeyDown);
    container.addEventListener("click", onClick);

    return {
      cancel: cancel,
      destroy: function () {
        cancel();
        container.removeEventListener("pointerdown", onPointerDown);
        container.removeEventListener("pointerout", onPointerOut);
        container.removeEventListener("keydown", onKeyDown);
        container.removeEventListener("click", onClick);
      }
    };
  }

  var api = {
    DURATION: DEFAULT_DURATION,
    attach: attach,
    delegate: delegate,
    isHolding: function () { return !!active; },
    cancelAll: function () { clearRejection(); cancelActive(false); },
    wasJustCancelled: function () { return Date.now() - lastPointerCancelAt < 120; }
  };

  if (typeof window !== "undefined") window.WsHoldConfirm = api;
  if (typeof module !== "undefined" && module.exports) module.exports = api;
}());
