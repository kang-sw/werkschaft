  // --- top-level shell 1-click daemon confirmation banner --------------------
  // Renders mutating ws/daemon.* confirmation prompts in a dedicated top-level
  // shell slot ([data-daemon-confirm]) that never collides with the OpenAI
  // account consent banner ([data-openai-consent] / :root[data-account-banner]);
  // while an open Companion Messenger or conversation pane is visible the same
  // card docks there instead (see the inline docking block below).
  // Anti-self-approval: the entire section carries data-ws-dom-exclude="1" and
  // every decision button requires a real browser event (event.isTrusted === true).
  var dcBanner = doc.querySelector("section[data-daemon-confirm]");
  var dcActive = null, dcQueue = [], dcResize = null, dcTimerId = 0;

  // Inline docking: the ONE live card element (dcBanner, so its nonce, timer
  // and isTrusted handlers never fork) is hosted by the best visible surface:
  //   messenger - inside an open #companion-messenger, above its composer;
  //   pane      - a fixed overlay over the visible conversation pane (#convo of
  //               this document or of the same-origin active session frame);
  //   shell     - the original top-level slot, so a request is never invisible.
  // Only the card moves (never the Brain iframe). The observers and listeners
  // below exist only while a confirmation is active.
  var dcAnchor = null, dcDock = "", dcPaneHost = null, dcPaneKey = "", dcPaneEls = [];
  var dcWatching = false, dcMO = null, dcMOTarget, dcMOGrids = [], dcRO = null; // dcMOTarget: undefined = never bound (null = bound, no messenger)

  function dcMessengerOpen() {
    var m = doc.getElementById("companion-messenger");
    if (!m || m.hidden || (m.classList && m.classList.contains("is-closed")) || m.getAttribute("aria-hidden") === "true") return null;
    var r = m.getBoundingClientRect();
    return r.width > 0 && r.height > 0 ? m : null;
  }

  function dcPaneBox() {
    var frame = doc.querySelector(".frames .sframe.on"), cands = [{ el: doc.getElementById("convo"), dx: 0, dy: 0, fb: null, comp: doc.querySelector(".composer, .ccomp") }];
    try {
      var fd = frame && frame.contentDocument;
      if (fd) {
        var fr = frame.getBoundingClientRect();
        cands.push({ el: fd.getElementById("convo"), dx: fr.left, dy: fr.top, fb: fr, comp: fd.querySelector(".composer, .ccomp"), frame: frame });
      }
    } catch (e) {}
    for (var i = 0; i < cands.length; i++) {
      var c = cands[i];
      if (!c.el) continue;
      var r = c.el.getBoundingClientRect();
      var left = r.left + c.dx, top = r.top + c.dy, right = r.right + c.dx, bottom = r.bottom + c.dy;
      if (c.fb) {
        left = Math.max(left, c.fb.left); top = Math.max(top, c.fb.top);
        right = Math.min(right, c.fb.right); bottom = Math.min(bottom, c.fb.bottom);
      }
      var cr = c.comp && c.comp.getBoundingClientRect();
      if (cr && cr.height > 0 && cr.top + c.dy > top + 80) bottom = Math.min(bottom, cr.top + c.dy);
      left = Math.max(left, 0); top = Math.max(top, 0);
      right = Math.min(right, window.innerWidth || right); bottom = Math.min(bottom, window.innerHeight || bottom);
      if (right - left >= 200 && bottom - top >= 120) {
        return { left: left, top: top, width: right - left, height: bottom - top, els: c.frame ? [c.el, c.frame] : [c.el] };
      }
    }
    return null;
  }

  function dcLeaveHome() {
    if (dcAnchor || !dcBanner.parentNode) return;
    dcAnchor = doc.createComment("daemon-confirm-slot");
    dcBanner.parentNode.insertBefore(dcAnchor, dcBanner);
  }

  function dcGoHome() {
    if (!dcAnchor) return;
    if (dcAnchor.parentNode) dcAnchor.parentNode.insertBefore(dcBanner, dcAnchor);
    if (dcAnchor.parentNode) dcAnchor.parentNode.removeChild(dcAnchor);
    dcAnchor = null;
  }

  function dcDropPaneHost() {
    if (dcRO) dcRO.disconnect();
    dcPaneEls = [];
    dcPaneKey = "";
    if (dcPaneHost && dcPaneHost.parentNode) dcPaneHost.parentNode.removeChild(dcPaneHost);
    dcPaneHost = null;
  }

  function dcSyncShellSlot(on) {
    if (!on) {
      root.removeAttribute("data-daemon-confirm");
      if (dcResize) dcResize.disconnect();
      root.style.removeProperty("--daemon-confirm-height");
      return;
    }
    root.setAttribute("data-daemon-confirm", "");
    var rect = dcBanner.getBoundingClientRect ? dcBanner.getBoundingClientRect() : null;
    if (rect && rect.height > 0) root.style.setProperty("--daemon-confirm-height", Math.ceil(rect.height) + "px");
    if (typeof ResizeObserver === "function") {
      dcResize = dcResize || new ResizeObserver(function (entries) {
        var entry = entries && entries[0];
        if (!entry || dcBanner.hidden || dcDock !== "shell") return;
        var size = entry.borderBoxSize && entry.borderBoxSize[0] ? entry.borderBoxSize[0].blockSize : entry.contentRect.height;
        if (size > 0) root.style.setProperty("--daemon-confirm-height", Math.ceil(size) + "px");
      });
      dcResize.observe(dcBanner, { box: "border-box" });
    }
  }

  function dcElsChanged(a, b) {
    return a.length !== b.length || a.some(function (el, i) { return el !== b[i]; });
  }

  // dcPlace is idempotent: it only moves the card when the best host changed.
  function dcPlace() {
    if (!dcBanner || !dcActive || dcBanner.hidden) return;
    // An in-frame popover/modal lifts .frames above the pane overlay (z 60/70 vs
    // 40): never dock under it, fall back to the shell strip above .frames.
    var lifted = root.hasAttribute("data-fpopover") || root.hasAttribute("data-fdim");
    var m = dcMessengerOpen(), pane = m || lifted ? null : dcPaneBox();
    var kind = m ? "messenger" : pane ? "pane" : "shell";
    var keep = doc.activeElement && dcBanner.contains(doc.activeElement) ? doc.activeElement : null;
    if (kind === "shell") {
      dcGoHome();
      dcDropPaneHost();
    } else if (kind === "messenger") {
      if (dcBanner.parentNode !== m) {
        dcLeaveHome();
        var comp = m.querySelector(".ws-cm-composer");
        m.insertBefore(dcBanner, comp && comp.parentNode === m ? comp : null);
      }
      dcDropPaneHost();
    } else {
      if (!dcPaneHost) {
        dcPaneHost = doc.createElement("div");
        dcPaneHost.className = "dc-pane-host";
        dcPaneHost.setAttribute("data-ws-dom-exclude", "1");
        doc.body.appendChild(dcPaneHost);
      }
      if (dcBanner.parentNode !== dcPaneHost) { dcLeaveHome(); dcPaneHost.appendChild(dcBanner); }
      var key = [pane.left, pane.top, pane.width, pane.height].map(Math.round).join(",");
      if (key !== dcPaneKey) {
        dcPaneKey = key;
        dcPaneHost.style.left = Math.round(pane.left) + "px";
        dcPaneHost.style.top = Math.round(pane.top) + "px";
        dcPaneHost.style.width = Math.round(pane.width) + "px";
        dcPaneHost.style.height = Math.round(pane.height) + "px";
      }
      if (typeof ResizeObserver === "function" && dcElsChanged(pane.els, dcPaneEls)) {
        dcPaneEls = pane.els;
        dcRO = dcRO || new ResizeObserver(dcPlace);
        dcRO.disconnect();
        pane.els.forEach(function (el) { dcRO.observe(el); });
      }
    }
    if (kind === "shell") dcBanner.removeAttribute("data-dc-dock");
    else dcBanner.setAttribute("data-dc-dock", kind);
    if (kind !== dcDock) {
      dcDock = kind;
      dcSyncShellSlot(kind === "shell");
    }
    if (keep && doc.activeElement !== keep && keep.focus) keep.focus({ preventScroll: true });
  }

  // In-frame tab state of the visible conversation surfaces (#grid of this
  // document and of the active session frame): data-tab / data-ctab decide
  // whether #convo is shown, so a tab switch must re-host the card.
  function dcGrids() {
    var out = [], g = doc.getElementById("grid");
    if (g) out.push(g);
    try {
      var f = doc.querySelector(".frames .sframe.on"), fg = f && f.contentDocument && f.contentDocument.getElementById("grid");
      if (fg) out.push(fg);
    } catch (e) {}
    return out;
  }

  // One observer: body childList (messenger mount/dispose), the messenger's own
  // class/hidden/aria-hidden, root flags (popover/dim lift, rail shift) and the
  // conversation grids' tab attributes. Rebuilt only when a target changes.
  function dcObserve() {
    if (!dcMO) return;
    var m = doc.getElementById("companion-messenger"), grids = dcGrids();
    if (m === dcMOTarget && !dcElsChanged(grids, dcMOGrids)) return;
    dcMO.disconnect();
    dcMOTarget = m; dcMOGrids = grids;
    if (doc.body) dcMO.observe(doc.body, { childList: true });
    if (m) dcMO.observe(m, { attributes: true, attributeFilter: ["class", "hidden", "aria-hidden"] });
    dcMO.observe(root, { attributes: true, attributeFilter: ["data-fpopover", "data-fdim", "data-rail-collapsed", "style"] });
    grids.forEach(function (g) { dcMO.observe(g, { attributes: true, attributeFilter: ["data-tab", "data-ctab"] }); });
  }

  function dcOnChange() { dcObserve(); dcPlace(); }
  function dcOnLoad(e) {
    if (e && e.target && e.target.tagName && e.target.tagName !== "IFRAME") return;
    dcOnChange();
  }

  function dcWatch(on) {
    if (!on) {
      if (!dcWatching) return;
      dcWatching = false;
      if (dcMO) dcMO.disconnect();
      dcMO = null; dcMOTarget = undefined; dcMOGrids = [];
      if (dcRO) dcRO.disconnect();
      doc.removeEventListener("ws-shell-route", dcOnChange);
      doc.removeEventListener("load", dcOnLoad, true);
      doc.removeEventListener("pointerup", dcOnChange, true);
      window.removeEventListener("resize", dcOnChange);
      return;
    }
    if (dcWatching) return;
    dcWatching = true;
    doc.addEventListener("ws-shell-route", dcOnChange);
    doc.addEventListener("load", dcOnLoad, true);
    doc.addEventListener("pointerup", dcOnChange, true);
    window.addEventListener("resize", dcOnChange);
    if (typeof MutationObserver === "function") { dcMO = new MutationObserver(dcOnChange); dcObserve(); }
  }

  function setDaemonConfirmHidden(hidden) {
    if (!dcBanner) return;
    dcBanner.hidden = hidden;
    if (hidden) {
      dcWatch(false);
      dcGoHome();
      dcDropPaneHost();
      dcBanner.removeAttribute("data-dc-dock");
      dcDock = "";
      dcSyncShellSlot(false);
    } else {
      dcPlace();
      dcWatch(true);
    }
  }

  function stopDaemonConfirmTimer() {
    if (dcTimerId) {
      clearInterval(dcTimerId);
      dcTimerId = 0;
    }
  }

  function renderDaemonConfirm(req) {
    stopDaemonConfirmTimer();
    if (!dcBanner || !req) {
      dcActive = null;
      if (dcBanner) dcBanner.replaceChildren();
      setDaemonConfirmHidden(true);
      return;
    }
    dcActive = req;
    dcBanner.replaceChildren();
    dcBanner.setAttribute("data-request-id", req.request_id);

    var copy = doc.createElement("div");
    copy.className = "daemon-confirm-copy";
    var hd = doc.createElement("div");
    hd.className = "daemon-confirm-hd";
    var title = doc.createElement("strong");
    title.textContent = wsT("js.dc.confirm.title");
    hd.appendChild(title);

    var badgeText = "";
    if (req.method && req.path) badgeText = req.method + " " + req.path;
    else if (req.action) badgeText = req.action;
    else if (req.tool) badgeText = req.tool;
    if (badgeText) {
      var badge = doc.createElement("code");
      badge.className = "daemon-confirm-badge";
      badge.textContent = badgeText;
      hd.appendChild(badge);
    }

    var timerEl = doc.createElement("span");
    timerEl.className = "daemon-confirm-timer";
    var deadline = req.deadline || (Date.now() + (Number(req.expires_in_ms) > 0 ? Number(req.expires_in_ms) : 120000));
    function syncTimer() {
      var left = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
      timerEl.textContent = wsT("js.dc.confirm.expires", left);
      if (left <= 0) stopDaemonConfirmTimer();
    }
    syncTimer();
    dcTimerId = setInterval(syncTimer, 1000);
    hd.appendChild(timerEl);
    copy.appendChild(hd);

    var summaryParts = [];
    if (req.summary) summaryParts.push(String(req.summary));
    else {
      if (req.method && req.path) summaryParts.push(req.method + " " + req.path);
      if (req.target_label) summaryParts.push(String(req.target_label));
      if (req.fill_value) summaryParts.push(String(req.fill_value));
    }
    if (summaryParts.length) {
      var sum = doc.createElement("p");
      sum.className = "daemon-confirm-summary";
      sum.textContent = summaryParts.join(" · ");
      copy.appendChild(sum);
    }

    var errorEl = doc.createElement("p");
    errorEl.className = "daemon-confirm-error";
    errorEl.textContent = wsT("js.dc.confirm.failed");
    errorEl.hidden = true;
    errorEl.setAttribute("role", "alert");
    copy.appendChild(errorEl);
    dcBanner.appendChild(copy);

    var controls = doc.createElement("div");
    controls.className = "daemon-confirm-controls";
    var settled = false;

    function makeAction(key, decision, cls) {
      var btn = doc.createElement("button");
      btn.type = "button";
      btn.className = "btn" + (cls ? " " + cls : "");
      btn.setAttribute("data-daemon-confirm-action", decision);
      btn.textContent = wsT(key);
      btn.addEventListener("click", function (e) {
        if (!e || e.isTrusted !== true) return;
        if (settled || dcActive !== req) return;
        settled = true;
        errorEl.hidden = true;
        var buttons = controls.querySelectorAll("button");
        buttons.forEach(function (b) { b.disabled = true; });
        fetch("/api/daemon/bridge-reply", {
          method: "POST",
          credentials: "same-origin",
          cache: "no-store",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            request_id: req.request_id,
            nonce: req.nonce,
            tab_id: req.tab_id || daemonTabId,
            decision: decision
          })
        }).then(function (res) {
          if (res.ok || res.status === 409) {
            if (dcActive === req) advanceDaemonConfirm();
            return;
          }
          throw new Error("HTTP " + res.status);
        }).catch(function () {
          if (dcActive !== req) return;
          settled = false;
          errorEl.hidden = false;
          buttons.forEach(function (b) { b.disabled = false; });
        });
      });
      return btn;
    }

    var approveBtn = makeAction("js.dc.confirm.approve", "approve", "pri");
    var denyBtn = makeAction("js.dc.confirm.deny", "deny", "");
    var dismissBtn = makeAction("js.dc.confirm.dismiss", "dismiss", "daemon-confirm-close");
    dismissBtn.title = dismissBtn.textContent;
    dismissBtn.setAttribute("aria-label", dismissBtn.textContent);
    dismissBtn.textContent = "×";
    controls.append(approveBtn, denyBtn, dismissBtn);
    dcBanner.appendChild(controls);
    setDaemonConfirmHidden(false);
  }

  function advanceDaemonConfirm() {
    var next = dcQueue.length ? dcQueue.shift() : null;
    renderDaemonConfirm(next);
  }

  function showDaemonConfirm(event) {
    if (!dcBanner || !event || typeof event.request_id !== "string" || !event.request_id || typeof event.nonce !== "string" || !event.nonce) return;
    if (dcActive && dcActive.request_id === event.request_id) return;
    if (dcQueue.some(function (q) { return q.request_id === event.request_id; })) return;
    var req = {
      request_id: event.request_id,
      nonce: event.nonce,
      tab_id: typeof event.tab_id === "string" ? event.tab_id : "",
      tool: typeof event.tool === "string" ? event.tool : "",
      method: typeof event.method === "string" ? event.method : "",
      path: typeof event.path === "string" ? event.path : "",
      action: typeof event.action === "string" ? event.action : "",
      target_label: typeof event.target_label === "string" ? event.target_label : "",
      fill_value: typeof event.fill_value === "string" ? event.fill_value : "",
      summary: typeof event.summary === "string" ? event.summary : "",
      expires_in_ms: Number(event.expires_in_ms) || 120000,
      deadline: Date.now() + (Number(event.expires_in_ms) > 0 ? Number(event.expires_in_ms) : 120000)
    };
    if (!dcActive) renderDaemonConfirm(req);
    else dcQueue.push(req);
  }

  function clearDaemonConfirm(requestId) {
    if (!dcBanner) return;
    if (!requestId) {
      dcQueue = [];
      renderDaemonConfirm(null);
      return;
    }
    if (dcActive && dcActive.request_id === requestId) {
      advanceDaemonConfirm();
      return;
    }
    dcQueue = dcQueue.filter(function (q) { return q.request_id !== requestId; });
  }
