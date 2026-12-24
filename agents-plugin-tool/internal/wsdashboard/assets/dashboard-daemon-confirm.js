  // --- top-level shell 1-click daemon confirmation banner & TTL grants -------
  // Mutating ws/daemon.* single and bundle confirmations render in a top-level
  // shell slot ([data-daemon-confirm]) clear of the OpenAI consent banner, or
  // dock in a visible Companion Messenger / conversation pane. Timed grants
  // render as the pane's .convo-shell > .cbadges pill, the messenger's slim strip
  // or the shell fallback dock. Anti-self-approval: every surface carries
  // data-ws-dom-exclude="1"; every decision/revoke needs event.isTrusted.
  var dcBanner = doc.querySelector("section[data-daemon-confirm]");
  var dcActive = null, dcQueue = [], dcResize = null, dcTimerId = 0;

  // Inline docking: the ONE live card element (dcBanner, so its nonce, timer
  // and isTrusted handlers never fork) is hosted by the best visible surface:
  //   messenger - inside an open #companion-messenger, above its grant strip / composer;
  //   pane      - a fixed overlay over the visible conversation pane (#convo of
  //               this document or of the same-origin active session frame);
  //   shell     - the original top-level slot, so a request is never invisible.
  // Only the card moves (never the Brain iframe). Observers and listeners exist
  // only while a confirmation or active grant exists.
  var dcAnchor = null, dcDock = "", dcPaneHost = null, dcPaneKey = "", dcPaneEls = [];
  var dcWatching = false, dcMO = null, dcMOTarget, dcMOGrids = [], dcRO = null; // dcMOTarget: undefined = never bound (null = bound, no messenger)

  // Active timed auto-approval grants state (all sessions, visible on all surfaces).
  var dcGrants = [], dcGrantTimerId = 0;
  var dcGrantPopOpen = { pane: false, messenger: false, shell: false };
  var dcGrantContainers = { pane: null, messenger: null, shell: null };
  var dcGrantPaneParent = null;
  var dcGrantPopDocs = [];

  function dcTextNode(targetDoc, text) {
    if (targetDoc && typeof targetDoc.createTextNode === "function") return targetDoc.createTextNode(String(text));
    var span = (targetDoc || doc).createElement("span");
    span.textContent = String(text);
    return span;
  }

  function dcFmtMmSs(msLeft) {
    var sec = Math.max(0, Math.ceil(msLeft / 1000));
    var m = Math.floor(sec / 60);
    var s = sec % 60;
    return (m < 10 ? "0" : "") + m + ":" + (s < 10 ? "0" : "") + s;
  }

  function dcMaxGrantRemainingMs(grants, now) {
    var maxMs = 0;
    for (var i = 0; i < grants.length; i++) {
      var rem = grants[i].expires_at - now;
      if (rem > maxMs) maxMs = rem;
    }
    return maxMs;
  }

  function dcInferKind(obj) {
    if (obj && (obj.kind === "curl" || obj.kind === "ui" || obj.kind === "mcp")) return obj.kind;
    if (obj && typeof obj.scope === "string") {
      if (obj.scope.indexOf("daemon.curl:") === 0) return "curl";
      if (obj.scope.indexOf("daemon.ui:") === 0) return "ui";
      if (obj.scope.indexOf("mcp:") === 0) return "mcp";
    }
    if (obj && obj.method) return "curl";
    if (obj && obj.action) return "ui";
    return "mcp";
  }

  function dcHumanizeSource(source) {
    if (!source) return "";
    var rm = /^reactive_(\d+)m$/.exec(source);
    if (rm) return wsT("js.dc.grants.source_reactive", Number(rm[1]));
    var bm = /^bundle_(\d+)m$/.exec(source);
    if (bm) return wsT("js.dc.grants.source_bundle", Number(bm[1]));
    return source;
  }

  function dcMessengerOpen() {
    var m = doc.getElementById("companion-messenger");
    if (!m || m.hidden || (m.classList && m.classList.contains("is-closed")) || m.getAttribute("aria-hidden") === "true") return null;
    var r = m.getBoundingClientRect();
    return r.width > 0 && r.height > 0 ? m : null;
  }

  function dcFindPaneCbadges() {
    var frame = doc.querySelector(".frames .sframe.on");
    try {
      var fd = frame && frame.contentDocument;
      if (fd && typeof fd.querySelector === "function") {
        var fcb = fd.querySelector(".convo-shell > .cbadges") || fd.querySelector(".cbadges");
        if (fcb && !fcb.hidden) {
          var fhost = (typeof fcb.querySelector === "function" && fcb.querySelector(".sbwrap")) || fcb;
          return { cbadges: fcb, host: fhost, targetDoc: fcb.ownerDocument || fd };
        }
      }
    } catch (e) {}
    var cb = doc.querySelector(".convo-shell > .cbadges") || doc.querySelector(".cbadges");
    if (cb && !cb.hidden) {
      var host = (typeof cb.querySelector === "function" && cb.querySelector(".sbwrap")) || cb;
      return { cbadges: cb, host: host, targetDoc: cb.ownerDocument || doc };
    }
    return null;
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
      // A hidden Page 0 keeps its geometry; Brain compact keeps it shown.
      if (!c.el || c.el.closest("[data-cv-off]") && c.el.ownerDocument.documentElement.getAttribute("data-compact") !== "1") continue;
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

  function dcSyncPaneHostGrants() {
    if (!dcPaneHost) return;
    if (dcGrants.length > 0) dcPaneHost.setAttribute("data-has-grants", "1");
    else dcPaneHost.removeAttribute("data-has-grants");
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
    var lifted = root.hasAttribute("data-fpopover") || root.hasAttribute("data-fdim") || root.hasAttribute("data-dc-grant-pop");
    var m = dcMessengerOpen(), pane = m || lifted ? null : dcPaneBox();
    var kind = m ? "messenger" : pane ? "pane" : "shell";
    var keep = doc.activeElement && dcBanner.contains(doc.activeElement) ? doc.activeElement : null;
    if (kind === "shell") {
      dcGoHome();
      dcDropPaneHost();
      dcBanner.removeAttribute("data-dc-narrow");
    } else if (kind === "messenger") {
      var stripWrap = m.querySelector(".dc-grant-strip-wrap");
      var brain = m.querySelector(".ws-cm-brain-wrap");
      var ref = (stripWrap && stripWrap.parentNode === m) ? stripWrap : (brain && brain.parentNode === m ? brain.nextSibling : null);
      if (dcBanner.parentNode !== m || (ref !== dcBanner && dcBanner.nextSibling !== ref)) {
        dcLeaveHome();
        m.insertBefore(dcBanner, ref);
      }
      dcBanner.removeAttribute("data-dc-narrow");
      dcDropPaneHost();
    } else {
      if (!dcPaneHost) {
        dcPaneHost = doc.createElement("div");
        dcPaneHost.className = "dc-pane-host";
        dcPaneHost.setAttribute("data-ws-dom-exclude", "1");
        doc.body.appendChild(dcPaneHost);
      }
      dcSyncPaneHostGrants();
      if (dcBanner.parentNode !== dcPaneHost) { dcLeaveHome(); dcPaneHost.appendChild(dcBanner); }
      var key = [pane.left, pane.top, pane.width, pane.height].map(Math.round).join(",");
      if (key !== dcPaneKey) {
        dcPaneKey = key;
        dcPaneHost.style.left = Math.round(pane.left) + "px";
        dcPaneHost.style.top = Math.round(pane.top) + "px";
        dcPaneHost.style.width = Math.round(pane.width) + "px";
        dcPaneHost.style.height = Math.round(pane.height) + "px";
      }
      if (pane.width <= 400) dcBanner.setAttribute("data-dc-narrow", "1");
      else dcBanner.removeAttribute("data-dc-narrow");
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

  // #grid of this document and of the active session frame: data-tab and
  // #conv-gal data-cv-active decide whether #convo shows; a switch re-hosts.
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
    dcMO.observe(root, { attributes: true, attributeFilter: ["data-fpopover", "data-fdim", "data-dc-grant-pop", "data-rail-collapsed", "style"] });
    grids.forEach(function (g) {
      var v = g.ownerDocument.getElementById("conv-gal");
      dcMO.observe(g, { attributes: true, attributeFilter: ["data-tab"] });
      if (v) dcMO.observe(v, { attributes: true, attributeFilter: ["data-cv-active"] });
    });
  }

  function dcOnChange() {
    dcObserve();
    dcPlaceGrants(false);
    dcPlace();
  }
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

  function dcSyncWatch() {
    dcWatch(Boolean(dcActive) || dcGrants.length > 0);
  }

  function setDaemonConfirmHidden(hidden) {
    if (!dcBanner) return;
    dcBanner.hidden = hidden;
    if (hidden) {
      dcSyncWatch();
      dcGoHome();
      dcDropPaneHost();
      dcBanner.removeAttribute("data-dc-dock");
      dcBanner.removeAttribute("data-dc-narrow");
      dcDock = "";
      dcSyncShellSlot(false);
    } else {
      dcPlace();
      dcSyncWatch();
    }
  }

  function stopDaemonConfirmTimer() {
    if (dcTimerId) {
      clearInterval(dcTimerId);
      dcTimerId = 0;
    }
  }

  function dcSyncQueueBadge() {
    if (!dcBanner || !dcActive) return;
    var hd = dcBanner.querySelector(".daemon-confirm-hd");
    if (!hd) return;
    var badge = hd.querySelector(".dc-queue-badge");
    if (dcQueue.length > 0) {
      if (!badge) {
        badge = doc.createElement("span");
        badge.className = "dc-queue-badge";
        var timer = hd.querySelector(".daemon-confirm-timer");
        hd.insertBefore(badge, timer && timer.parentNode === hd ? timer : null);
      }
      badge.textContent = wsT("js.dc.confirm.queued", dcQueue.length);
    } else if (badge && badge.parentNode) {
      badge.parentNode.removeChild(badge);
    }
  }

  function renderDaemonConfirm(req) {
    stopDaemonConfirmTimer();
    if (!dcBanner || !req) {
      dcActive = null;
      if (dcBanner) {
        dcBanner.replaceChildren();
        dcBanner.removeAttribute("data-request-id");
        dcBanner.removeAttribute("data-dc-mode");
        dcBanner.removeAttribute("data-dc-narrow");
      }
      setDaemonConfirmHidden(true);
      return;
    }
    var isBundle = req.mode === "bundle";
    dcActive = req;
    dcBanner.replaceChildren();
    dcBanner.setAttribute("data-request-id", req.request_id);
    dcBanner.setAttribute("data-dc-mode", isBundle ? "bundle" : "single");
    dcBanner.setAttribute("data-ws-dom-exclude", "1");

    var copy = doc.createElement("div");
    copy.className = "daemon-confirm-copy";
    var hd = doc.createElement("div");
    hd.className = "daemon-confirm-hd";
    var title = doc.createElement("strong");
    title.textContent = wsT(isBundle ? "js.dc.confirm.bundle_title" : "js.dc.confirm.title");
    hd.appendChild(title);

    if (isBundle) {
      var reqMins = Math.max(1, Math.round((req.requested_ttl_sec || 900) / 60));
      var ttlPill = doc.createElement("span");
      ttlPill.className = "dc-ttl-pill";
      ttlPill.textContent = wsT("js.dc.confirm.bundle_duration", reqMins);
      hd.appendChild(ttlPill);
    }

    if (req.caller_label) {
      var callerEl = doc.createElement("span");
      callerEl.className = "dc-caller-badge";
      callerEl.textContent = req.caller_label;
      callerEl.title = req.caller_label;
      hd.appendChild(callerEl);
    }

    if (dcQueue.length > 0) {
      var qBadge = doc.createElement("span");
      qBadge.className = "dc-queue-badge";
      qBadge.textContent = wsT("js.dc.confirm.queued", dcQueue.length);
      hd.appendChild(qBadge);
    }

    var timerEl = doc.createElement("span");
    timerEl.className = "daemon-confirm-timer";
    var deadline = req.deadline || (Date.now() + (Number(req.expires_in_ms) > 0 ? Number(req.expires_in_ms) : 120000));
    timerEl.setAttribute("data-dc-timer", "1");
    timerEl.setAttribute("data-deadline", String(deadline));
    function syncTimer() {
      var left = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
      timerEl.textContent = wsT("js.dc.confirm.expires", left);
      if (left <= 20) timerEl.setAttribute("data-urgent", "1");
      else timerEl.removeAttribute("data-urgent");
      if (left <= 0) stopDaemonConfirmTimer();
    }
    syncTimer();
    dcTimerId = setInterval(syncTimer, 1000);
    hd.appendChild(timerEl);
    copy.appendChild(hd);

    if (isBundle) {
      if (req.reason) {
        var reasonEl = doc.createElement("p");
        reasonEl.className = "dc-reason-box";
        reasonEl.textContent = req.reason;
        copy.appendChild(reasonEl);
      }
      var scopeList = doc.createElement("div");
      scopeList.className = "dc-scope-list";
      var scopes = Array.isArray(req.scopes) ? req.scopes : [];
      for (var si = 0; si < scopes.length; si++) {
        var item = scopes[si];
        var chip = doc.createElement("code");
        chip.className = "dc-scope-chip";
        chip.title = item.label || item.scope;
        var sdot = doc.createElement("span");
        sdot.className = "dc-kind-dot";
        sdot.setAttribute("data-kind", item.kind || dcInferKind(item));
        chip.appendChild(sdot);
        chip.appendChild(dcTextNode(doc, item.scope));
        scopeList.appendChild(chip);
      }
      copy.appendChild(scopeList);
    } else {
      var badgeText = "";
      if (req.method && req.path) badgeText = req.method + " " + req.path;
      else if (req.scope_label) badgeText = req.scope_label;
      else if (req.action) badgeText = req.action;
      else if (req.tool) badgeText = req.tool;
      if (badgeText) {
        var targetRow = doc.createElement("div");
        targetRow.className = "dc-target-row";
        var badge = doc.createElement("code");
        badge.className = "daemon-confirm-badge";
        var kdot = doc.createElement("span");
        kdot.className = "dc-kind-dot";
        kdot.setAttribute("data-kind", dcInferKind(req));
        badge.appendChild(kdot);
        badge.appendChild(dcTextNode(doc, badgeText));
        targetRow.appendChild(badge);
        copy.appendChild(targetRow);
      }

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
    var primaryGroup = doc.createElement("div");
    primaryGroup.className = "dc-ctl-primary";
    var secondaryGroup = doc.createElement("div");
    secondaryGroup.className = "dc-ctl-secondary";
    var settled = false;

    function makeAction(label, decision, ttlSec, cls, actionAttr, ariaLabel) {
      var btn = doc.createElement("button");
      btn.type = "button";
      btn.className = "btn" + (cls ? " " + cls : "");
      btn.setAttribute("data-daemon-confirm-action", actionAttr || decision);
      if (ttlSec > 0) btn.setAttribute("data-ttl-sec", String(ttlSec));
      btn.textContent = label;
      if (ariaLabel) {
        btn.title = ariaLabel;
        btn.setAttribute("aria-label", ariaLabel);
      }
      btn.addEventListener("click", function (e) {
        if (!e || e.isTrusted !== true) return;
        if (settled || dcActive !== req) return;
        settled = true;
        errorEl.hidden = true;
        var buttons = controls.querySelectorAll("button");
        buttons.forEach(function (b) { b.disabled = true; });
        var body = {
          request_id: req.request_id,
          nonce: req.nonce,
          tab_id: req.tab_id || daemonTabId,
          decision: decision
        };
        if (decision === "approve" && ttlSec > 0) body.ttl_sec = ttlSec;
        fetch("/api/daemon/bridge-reply", {
          method: "POST",
          credentials: "same-origin",
          cache: "no-store",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body)
        }).then(function (res) {
          if (res.ok) {
            if (typeof res.json === "function") {
              return res.json().catch(function () { return null; }).then(function (data) {
                if (data && Array.isArray(data.auto_approved_ids) && data.auto_approved_ids.length) {
                  var autoSet = {};
                  for (var ai = 0; ai < data.auto_approved_ids.length; ai++) autoSet[data.auto_approved_ids[ai]] = true;
                  dcQueue = dcQueue.filter(function (q) { return !autoSet[q.request_id]; });
                }
                if (dcActive === req) advanceDaemonConfirm();
              });
            }
            if (dcActive === req) advanceDaemonConfirm();
            return;
          }
          if (res.status === 409) {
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

    var hintEl = doc.createElement("span");
    hintEl.className = "dc-ctl-hint";
    if (isBundle) {
      var fullSec = req.requested_ttl_sec > 0 ? req.requested_ttl_sec : 900;
      var fullMins = Math.max(1, Math.round(fullSec / 60));
      primaryGroup.appendChild(makeAction(wsT("js.dc.confirm.bundle_approve", fullMins), "approve", fullSec, "pri", "approve"));
      if (req.shorter_ttl_sec > 0) {
        var shortMins = Math.max(1, Math.round(req.shorter_ttl_sec / 60));
        primaryGroup.appendChild(makeAction(wsT("js.dc.confirm.bundle_shorter", shortMins), "approve", req.shorter_ttl_sec, "ttl", "approve-ttl"));
      }
      hintEl.textContent = wsT("js.dc.confirm.bundle_hint", (req.scopes || []).length);
    } else {
      primaryGroup.appendChild(makeAction(wsT("js.dc.confirm.approve"), "approve", 0, "pri", "approve"));
      primaryGroup.appendChild(makeAction(wsT("js.dc.confirm.ttl_preset", 5), "approve", 300, "ttl", "approve-ttl"));
      primaryGroup.appendChild(makeAction(wsT("js.dc.confirm.ttl_preset", 15), "approve", 900, "ttl", "approve-ttl"));
      hintEl.textContent = wsT("js.dc.confirm.single_hint");
    }

    var denyBtn = makeAction(wsT("js.dc.confirm.deny"), "deny", 0, "deny", "deny");
    var dismissBtn = makeAction("×", "dismiss", 0, "daemon-confirm-close", "dismiss", wsT("js.dc.confirm.dismiss"));
    secondaryGroup.append(hintEl, denyBtn, dismissBtn);
    controls.append(primaryGroup, secondaryGroup);
    dcBanner.appendChild(controls);
    setDaemonConfirmHidden(false);
  }

