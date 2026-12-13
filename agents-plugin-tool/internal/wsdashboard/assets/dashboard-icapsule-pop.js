  // --- inline capsule detail popover (.icapsule-pop) ------------------------
  // Keeps rich multi-line mentions, selections, notes, picks, and consoles in
  // a viewport-clamped floating popover outside SSE-swapped regions.
  var icapsulePop = null, icapsuleActive = null, icapsulePinned = false, icapsuleLeaveTimer = 0;
  function icapsuleSource(el) {
    if (!el) return null;
    for (var i = 0; i < el.children.length; i++) {
      var c = el.children[i];
      if (c.tagName === "TEMPLATE" && c.classList.contains("icapsule-source")) return c;
    }
    return null;
  }
  function icapsuleTrigger(n) {
    if (!n || !n.closest) return null;
    if (n.closest(".unimg, .untxt")) return null;
    var cap = n.closest("[data-icapsule]");
    if (!cap) return null;
    var box = entriesBox(), held = region("convlive");
    if ((box && box.contains(cap)) || (held && held.contains(cap))) return cap;
    if ((typeof cimgs !== "undefined" && cimgs && cimgs.contains(cap)) || (typeof mimgs !== "undefined" && mimgs && mimgs.contains(cap))) return cap;
    return cap.closest(".selection-images") ? cap : null;
  }
  function icapsulePlace() {
    if (!icapsulePop || icapsulePop.hidden || !icapsuleActive) return;
    if (!icapsuleActive.isConnected || !icapsuleActive.getClientRects().length) { icapsuleClose(false); return; }
    var a = icapsuleActive.getBoundingClientRect();
    if (convo && convo.contains(icapsuleActive)) {
      var cr = convo.getBoundingClientRect();
      if (a.bottom < cr.top || a.top > cr.bottom) { icapsuleClose(false); return; }
    }
    var vw = root.clientWidth || window.innerWidth, vh = root.clientHeight || window.innerHeight;
    var m = 8, gap = 6, w = icapsulePop.offsetWidth, h = icapsulePop.offsetHeight;
    var left = Math.max(m, Math.min(a.left, vw - w - m));
    var top = a.bottom + gap;
    if (top + h > vh - m) top = a.top - gap - h >= m ? a.top - gap - h : Math.max(m, vh - h - m);
    icapsulePop.style.left = Math.round(left) + "px";
    icapsulePop.style.top = Math.round(top) + "px";
  }
  function icapsuleOpen(el, pin) {
    var src = icapsuleSource(el);
    if (!src) return;
    if (typeof convPopClose === "function") convPopClose(false);
    clearTimeout(icapsuleLeaveTimer);
    if (!icapsulePop) {
      icapsulePop = doc.createElement("div");
      icapsulePop.id = "icapsule-pop";
      icapsulePop.className = "icapsule-pop";
      icapsulePop.setAttribute("role", "dialog");
      icapsulePop.hidden = true;
      icapsulePop.addEventListener("mouseenter", function () { clearTimeout(icapsuleLeaveTimer); });
      icapsulePop.addEventListener("mouseleave", function () {
        if (!icapsulePinned) icapsuleScheduleClose();
      });
      doc.body.appendChild(icapsulePop);
    }
    if (icapsuleActive && icapsuleActive !== el) icapsuleActive.setAttribute("aria-expanded", "false");
    icapsuleActive = el;
    icapsulePinned = !!pin;
    el.setAttribute("aria-expanded", "true");
    // Clone inert <template> nodes directly so untrusted content never passes through innerHTML.
    if (src.content) icapsulePop.replaceChildren(src.content.cloneNode(true));
    else {
      icapsulePop.textContent = "";
      Array.prototype.forEach.call(src.children, function (c) { icapsulePop.appendChild(c.cloneNode(true)); });
    }
    icapsulePop.hidden = false;
    icapsulePlace();
    if (typeof loadTextFilePopover === "function") loadTextFilePopover(el, icapsulePop);
  }
  function icapsuleClose(refocus) {
    clearTimeout(icapsuleLeaveTimer);
    var prev = icapsuleActive;
    icapsuleActive = null;
    icapsulePinned = false;
    if (prev) prev.setAttribute("aria-expanded", "false");
    if (icapsulePop) icapsulePop.hidden = true;
    if (refocus && prev && prev.isConnected) prev.focus();
  }
  function icapsuleScheduleClose() {
    clearTimeout(icapsuleLeaveTimer);
    icapsuleLeaveTimer = setTimeout(function () {
      if (!icapsulePinned) icapsuleClose(false);
    }, 120);
  }
  doc.addEventListener("mouseover", function (e) {
    if (icapsulePinned) return;
    var cap = icapsuleTrigger(e.target);
    if (cap && !cap.hasAttribute("data-icapsule-click")) icapsuleOpen(cap, false);
    else if (icapsulePop && icapsulePop.contains(e.target)) clearTimeout(icapsuleLeaveTimer);
  });
  doc.addEventListener("mouseout", function (e) {
    if (icapsulePinned || !icapsuleActive) return;
    var to = e.relatedTarget;
    if (to && (icapsuleActive.contains(to) || (icapsulePop && icapsulePop.contains(to)))) return;
    if (icapsuleTrigger(e.target) === icapsuleActive) icapsuleScheduleClose();
  });
  doc.addEventListener("focusin", function (e) {
    if (icapsulePinned) return;
    var cap = icapsuleTrigger(e.target);
    if (cap && !cap.hasAttribute("data-icapsule-click")) icapsuleOpen(cap, false);
    else if (icapsulePop && !icapsulePop.contains(e.target) && icapsuleActive) icapsuleClose(false);
  });
  doc.addEventListener("focusout", function (e) {
    if (icapsulePinned || !icapsuleActive) return;
    var to = e.relatedTarget;
    if (to && (icapsuleActive.contains(to) || (icapsulePop && icapsulePop.contains(to)))) return;
    icapsuleScheduleClose();
  });
  doc.addEventListener("click", function (e) {
    var cap = icapsuleTrigger(e.target);
    if (cap) {
      var selection = window.getSelection && window.getSelection();
      if (selection && !selection.isCollapsed) return;
      e.preventDefault();
      if (icapsuleActive === cap && icapsulePinned && icapsulePop && !icapsulePop.hidden) icapsuleClose(false);
      else icapsuleOpen(cap, true);
      return;
    }
    if (icapsulePop && !icapsulePop.hidden && !icapsulePop.contains(e.target)) icapsuleClose(false);
  });
  doc.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && icapsulePop && !icapsulePop.hidden) {
      e.preventDefault();
      e.stopPropagation();
      icapsuleClose(true);
      return;
    }
    if ((e.key === "Enter" || e.key === " ") && !e.metaKey && !e.ctrlKey && !e.altKey) {
      var cap = icapsuleTrigger(e.target);
      if (cap) {
        e.preventDefault();
        if (icapsuleActive === cap && icapsulePinned && icapsulePop && !icapsulePop.hidden) icapsuleClose(false);
        else icapsuleOpen(cap, true);
      }
    }
  });
  window.addEventListener("resize", icapsulePlace);
  doc.addEventListener("scroll", function (e) {
    if (icapsulePop && !icapsulePop.hidden && e.target && icapsulePop.contains(e.target)) return;
    icapsulePlace();
  }, true);

  // --- shared floating conversation popup card (#d-conv-pop) ----------------
  // Displays multi-item turn audit lists, subagent reports/wakes, completed
  // reasoning summaries, exec notices, non-compaction boundary details, and
  // restore fold bodies without expanding <details> inline or shifting scroll.
  var convPop = null, convPopActive = null, convPopOwner = null, convPopOnClose = null;

  function convPopConvoEl() {
    if (typeof convo !== "undefined" && convo) return convo;
    if (typeof $ === "function") return $("convo");
    return doc.getElementById ? doc.getElementById("convo") : null;
  }

  function convPopEnsureDOM() {
    if (convPop) return convPop;
    convPop = doc.createElement("div");
    convPop.id = "d-conv-pop";
    convPop.className = "d-conv-pop";
    convPop.setAttribute("role", "dialog");
    convPop.setAttribute("aria-modal", "false");
    convPop.tabIndex = -1;
    convPop.hidden = true;

    var body = doc.createElement("div");
    body.className = "d-conv-pop-body";

    convPop.appendChild(body);
    convPop.addEventListener("click", function (e) {
      var t = e.target;
      if (!t || !t.closest) return;
      var jump = t.closest("[data-bg-exec-jump]");
      if (jump && !jump.hidden) {
        // Close the popup card while leaving the button unhidden/connected so
        // dashboard-bg-exec-monitor.js's document click handler handles the jump.
        convPopClose(false);
      }
    });
    doc.body.appendChild(convPop);
    return convPop;
  }

  function convPopPlace() {
    if (!convPop || convPop.hidden || !convPopActive) return;
    if (!convPopActive.isConnected || (convPopActive.getClientRects && !convPopActive.getClientRects().length)) {
      convPopClose(false);
      return;
    }
    var a = convPopActive.getBoundingClientRect ? convPopActive.getBoundingClientRect() : { left: 16, top: 64, bottom: 88, right: 200 };
    var convEl = convPopConvoEl();
    if (convEl && convEl.contains && convEl.contains(convPopActive) && convEl.getBoundingClientRect) {
      var cr = convEl.getBoundingClientRect();
      if (cr.height > 0 && (a.bottom < cr.top || a.top > cr.bottom)) {
        convPopClose(false);
        return;
      }
    }
    var vw = (root && root.clientWidth) || window.innerWidth || 1280;
    var vh = (root && root.clientHeight) || window.innerHeight || 800;
    var m = 8, gap = 6;
    var w = convPop.offsetWidth || 320;
    var h = convPop.offsetHeight || 200;
    var left = Math.max(m, Math.min(a.left, vw - w - m));
    var top = a.bottom + gap;
    if (top + h > vh - m) top = a.top - gap - h >= m ? a.top - gap - h : Math.max(m, vh - h - m);
    convPop.style.left = Math.round(left) + "px";
    convPop.style.top = Math.round(top) + "px";
  }

  function convPopRenderContent(opts) {
    var el = convPopEnsureDOM();
    var bodyEl = el.querySelector(".d-conv-pop-body");
    var ariaText = opts && (opts.ariaLabel || opts.title) ? String(opts.ariaLabel || opts.title) : "";
    el.setAttribute("aria-label", ariaText || "Details");
    if (opts && opts.kind) el.setAttribute("data-pop-kind", String(opts.kind));
    else el.removeAttribute("data-pop-kind");
    if (opts && opts.failed) el.setAttribute("data-pop-fail", "1");
    else el.removeAttribute("data-pop-fail");
    if (bodyEl) {
      bodyEl.textContent = "";
      if (opts && typeof opts.buildBody === "function") opts.buildBody(bodyEl);
    }
  }

  function convPopSetExpanded(triggerEl, ownerEl, expanded) {
    if (triggerEl && triggerEl.setAttribute) {
      if (expanded) triggerEl.setAttribute("aria-expanded", "true");
      else triggerEl.removeAttribute("aria-expanded");
    }
    var markEl = ownerEl || triggerEl;
    if (markEl && markEl.classList) markEl.classList.toggle("d-conv-pop-open", !!expanded);
  }

  function convPopOpen(triggerEl, opts) {
    if (!triggerEl || !opts) return false;
    icapsuleClose(false);
    if (window.WsAudit && typeof window.WsAudit.closeUnpinned === "function") {
      window.WsAudit.closeUnpinned();
    }
    if (convPopActive && (convPopActive !== triggerEl || convPopOwner !== (opts.ownerEl || triggerEl))) {
      convPopSetExpanded(convPopActive, convPopOwner, false);
      if (typeof convPopOnClose === "function") {
        var prevClose = convPopOnClose;
        convPopOnClose = null;
        prevClose();
      }
    }
    convPopActive = triggerEl;
    convPopOwner = opts.ownerEl || triggerEl;
    convPopOnClose = typeof opts.onClose === "function" ? opts.onClose : null;
    convPopSetExpanded(convPopActive, convPopOwner, true);
    convPopRenderContent(opts);
    convPop.hidden = false;
    convPopPlace();
    return true;
  }

  function convPopClose(refocus) {
    var prevTrigger = convPopActive;
    var prevOwner = convPopOwner;
    var prevClose = convPopOnClose;
    convPopActive = null;
    convPopOwner = null;
    convPopOnClose = null;
    convPopSetExpanded(prevTrigger, prevOwner, false);
    if (convPop) convPop.hidden = true;
    if (typeof prevClose === "function") prevClose();
    if (refocus && prevTrigger && prevTrigger.isConnected && typeof prevTrigger.focus === "function") {
      prevTrigger.focus();
    }
  }

  function convPopIsOpen(target) {
    if (!convPop || convPop.hidden || !convPopActive) return false;
    if (!target) return true;
    return convPopActive === target || convPopOwner === target;
  }

  function convPopToggle(triggerEl, opts) {
    if (convPopIsOpen(triggerEl) || (opts && opts.ownerEl && convPopIsOpen(opts.ownerEl))) {
      convPopClose(false);
      return false;
    }
    return convPopOpen(triggerEl, opts);
  }

  function convPopSyncIfOpen(ownerEl, buildOptsFn) {
    if (!ownerEl || !convPopIsOpen(ownerEl) || typeof buildOptsFn !== "function") return false;
    var nextOpts = buildOptsFn(ownerEl);
    if (!nextOpts) {
      convPopClose(false);
      return false;
    }
    var bodyEl = convPop.querySelector(".d-conv-pop-body");
    var scrollTop = bodyEl ? bodyEl.scrollTop : 0;
    convPopRenderContent(nextOpts);
    if (bodyEl) bodyEl.scrollTop = scrollTop;
    convPopPlace();
    return true;
  }

  doc.addEventListener("click", function (e) {
    if (!convPop || convPop.hidden) return;
    var t = e.target;
    if (t && convPop.contains(t)) return;
    // Let a click on the active trigger (outside any <a> link) reach its own
    // toggle() handler so clicking the trigger again cleanly toggles closed.
    if (t && convPopActive && convPopActive.contains && convPopActive.contains(t) &&
        !(t.closest && t.closest("a[href]"))) {
      return;
    }
    convPopClose(false);
  });

  doc.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && convPop && !convPop.hidden) {
      e.preventDefault();
      if (typeof e.stopImmediatePropagation === "function") e.stopImmediatePropagation();
      else e.stopPropagation();
      convPopClose(true);
    }
  }, true);

  window.addEventListener("resize", convPopPlace);
  doc.addEventListener("scroll", function (e) {
    if (convPop && !convPop.hidden && e.target && convPop.contains(e.target)) return;
    convPopPlace();
  }, true);

  if (typeof onSessionReset === "function") {
    onSessionReset(function () {
      icapsuleClose(false);
      convPopClose(false);
    });
  }

  window.WsConvPop = {
    open: convPopOpen,
    toggle: convPopToggle,
    close: convPopClose,
    isOpen: convPopIsOpen,
    syncIfOpen: convPopSyncIfOpen,
    place: convPopPlace,
    element: function () { return convPop; }
  };

