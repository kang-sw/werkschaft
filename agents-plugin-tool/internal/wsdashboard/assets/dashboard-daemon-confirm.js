  // --- top-level shell 1-click daemon confirmation banner & TTL grants -------
  // Renders mutating ws/daemon.* single and proactive bundle confirmation
  // prompts in a dedicated top-level shell slot ([data-daemon-confirm]) that
  // never collides with the OpenAI account consent banner ([data-openai-consent]
  // / :root[data-account-banner]); while an open Companion Messenger or
  // conversation pane is visible the same card docks there instead.
  // Active timed auto-approval grants render in the pane's .composer > .cbadges
  // pill, the Companion Messenger's slim strip above .ws-cm-brain-wrap, or the
  // shell fallback dock when neither is open.
  // Anti-self-approval: every banner, host, pill, strip, and popover carries
  // data-ws-dom-exclude="1" and every decision/revoke button requires a real
  // browser event (event.isTrusted === true).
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
        var fcb = fd.querySelector(".composer > .cbadges") || fd.querySelector(".cbadges");
        if (fcb && !fcb.hidden) {
          var fhost = (typeof fcb.querySelector === "function" && fcb.querySelector(".sbwrap")) || fcb;
          return { cbadges: fcb, host: fhost, targetDoc: fcb.ownerDocument || fd };
        }
      }
    } catch (e) {}
    var cb = doc.querySelector(".composer > .cbadges") || doc.querySelector(".cbadges");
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
      // Page 0 behind a conversation tab keeps its geometry (visibility only);
      // Brain compact (data-compact="1") keeps it shown.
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

  // In-frame tab state of the visible conversation surfaces (#grid of this
  // document and of the active session frame): data-tab and the conversation
  // gallery's page (#conv-gal data-cv-active) decide whether #convo is shown,
  // so a tab switch must re-host the card.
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
      dcMO.observe(g, { attributes: true, attributeFilter: ["data-tab", "data-ctab"] });
      var gal = g.ownerDocument.getElementById("conv-gal");
      if (gal) dcMO.observe(gal, { attributes: true, attributeFilter: ["data-cv-active"] });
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

  function advanceDaemonConfirm() {
    var next = dcQueue.length ? dcQueue.shift() : null;
    renderDaemonConfirm(next);
  }

  function showDaemonConfirm(event) {
    if (!dcBanner || !event || typeof event.request_id !== "string" || !event.request_id || typeof event.nonce !== "string" || !event.nonce) return;
    if (dcActive && dcActive.request_id === event.request_id) return;
    if (dcQueue.some(function (q) { return q.request_id === event.request_id; })) return;
    var scopes = [];
    if (Array.isArray(event.scopes)) {
      for (var i = 0; i < event.scopes.length; i++) {
        var sc = event.scopes[i];
        if (!sc || typeof sc.scope !== "string" || !sc.scope) continue;
        scopes.push({
          scope: sc.scope,
          kind: typeof sc.kind === "string" && sc.kind ? sc.kind : dcInferKind(sc),
          label: typeof sc.label === "string" ? sc.label : ""
        });
      }
    }
    var req = {
      request_id: event.request_id,
      nonce: event.nonce,
      tab_id: typeof event.tab_id === "string" ? event.tab_id : "",
      mode: event.mode === "bundle" ? "bundle" : "single",
      caller_session_id: typeof event.caller_session_id === "string" ? event.caller_session_id : "",
      caller_label: typeof event.caller_label === "string" ? event.caller_label : "",
      tool: typeof event.tool === "string" ? event.tool : "",
      kind: typeof event.kind === "string" ? event.kind : "",
      method: typeof event.method === "string" ? event.method : "",
      path: typeof event.path === "string" ? event.path : "",
      action: typeof event.action === "string" ? event.action : "",
      target_label: typeof event.target_label === "string" ? event.target_label : "",
      fill_value: typeof event.fill_value === "string" ? event.fill_value : "",
      scope: typeof event.scope === "string" ? event.scope : "",
      scope_label: typeof event.scope_label === "string" ? event.scope_label : "",
      requested_ttl_sec: Number(event.requested_ttl_sec) || 0,
      shorter_ttl_sec: Number(event.shorter_ttl_sec) || 0,
      reason: typeof event.reason === "string" ? event.reason : "",
      scopes: scopes,
      summary: typeof event.summary === "string" ? event.summary : "",
      expires_in_ms: Number(event.expires_in_ms) || 120000,
      deadline: Date.now() + (Number(event.expires_in_ms) > 0 ? Number(event.expires_in_ms) : 120000)
    };
    if (!dcActive) renderDaemonConfirm(req);
    else {
      dcQueue.push(req);
      dcSyncQueueBadge();
    }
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
    var before = dcQueue.length;
    dcQueue = dcQueue.filter(function (q) { return q.request_id !== requestId; });
    if (dcQueue.length !== before) dcSyncQueueBadge();
  }

  // --- active timed auto-approval grants (pill, slim strip, fallback, popover) ---
  function dcStopGrantTimer() {
    if (dcGrantTimerId) {
      clearInterval(dcGrantTimerId);
      dcGrantTimerId = 0;
    }
  }

  function dcUnmountGrantSurface(surface) {
    var node = dcGrantContainers[surface];
    if (node && node.parentNode) node.parentNode.removeChild(node);
    dcGrantContainers[surface] = null;
    if (surface === "pane") {
      dcGrantPaneParent = null;
      dcSyncGrantPopShellLift();
    }
  }

  function dcUnmountAllGrantSurfaces() {
    dcUnmountGrantSurface("pane");
    dcUnmountGrantSurface("messenger");
    dcUnmountGrantSurface("shell");
  }

  function dcOnGrantDocClick(e) {
    if (!dcGrantPopOpen.pane && !dcGrantPopOpen.messenger && !dcGrantPopOpen.shell) return;
    var target = e && e.target;
    var changed = false;
    var surfaces = ["pane", "messenger", "shell"];
    for (var i = 0; i < surfaces.length; i++) {
      var s = surfaces[i];
      if (!dcGrantPopOpen[s]) continue;
      var c = dcGrantContainers[s];
      if (!c || !target || !c.contains(target)) {
        dcGrantPopOpen[s] = false;
        changed = true;
      }
    }
    if (changed) {
      dcRenderAllGrantSurfaces();
      dcSyncGrantPopListeners();
    }
  }

  function dcOnGrantDocKeydown(e) {
    if (!e || e.key !== "Escape") return;
    if (!dcGrantPopOpen.pane && !dcGrantPopOpen.messenger && !dcGrantPopOpen.shell) return;
    dcGrantPopOpen.pane = false;
    dcGrantPopOpen.messenger = false;
    dcGrantPopOpen.shell = false;
    dcRenderAllGrantSurfaces();
    dcSyncGrantPopListeners();
  }

  function dcSyncGrantPopShellLift() {
    var paneNode = dcGrantContainers.pane;
    var inFrameOpen = Boolean(dcGrantPopOpen.pane && paneNode && paneNode.ownerDocument && paneNode.ownerDocument !== doc);
    var had = root.hasAttribute("data-dc-grant-pop");
    if (inFrameOpen) root.setAttribute("data-dc-grant-pop", "");
    else root.removeAttribute("data-dc-grant-pop");
    if (inFrameOpen !== had) dcPlace();
  }

  function dcSyncGrantPopListeners() {
    dcSyncGrantPopShellLift();
    for (var i = 0; i < dcGrantPopDocs.length; i++) {
      try {
        dcGrantPopDocs[i].removeEventListener("click", dcOnGrantDocClick);
        dcGrantPopDocs[i].removeEventListener("keydown", dcOnGrantDocKeydown);
      } catch (e) {}
    }
    dcGrantPopDocs = [];
    if (!dcGrantPopOpen.pane && !dcGrantPopOpen.messenger && !dcGrantPopOpen.shell) return;
    var needed = [doc];
    var paneNode = dcGrantContainers.pane;
    if (paneNode && paneNode.ownerDocument && paneNode.ownerDocument !== doc) needed.push(paneNode.ownerDocument);
    for (var j = 0; j < needed.length; j++) {
      try {
        needed[j].addEventListener("click", dcOnGrantDocClick);
        needed[j].addEventListener("keydown", dcOnGrantDocKeydown);
        dcGrantPopDocs.push(needed[j]);
      } catch (e) {}
    }
  }

  function dcRevokeGrants(payload) {
    if (!payload || typeof fetch !== "function") return;
    fetch("/api/daemon/grants/revoke", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload)
    }).then(function (res) {
      if (!res || !res.ok) return;
      if (payload.all) {
        setDaemonGrants([]);
      } else if (payload.grant_id) {
        setDaemonGrants(dcGrants.filter(function (g) { return g.grant_id !== payload.grant_id; }));
      }
    }).catch(function () {});
  }

  function dcBuildGrantPopover(targetDoc) {
    var d = targetDoc || doc;
    var pop = d.createElement("div");
    pop.className = "dc-grant-pop";
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-label", wsT("js.dc.grants.pop_aria"));
    pop.setAttribute("data-ws-dom-exclude", "1");

    var hd = d.createElement("div");
    hd.className = "dc-pop-hd";
    var titleEl = d.createElement("span");
    titleEl.className = "dc-pop-title";
    titleEl.textContent = wsT("js.dc.grants.pop_title");
    var countEl = d.createElement("span");
    countEl.className = "dc-pop-count";
    countEl.textContent = wsT("js.dc.grants.count", dcGrants.length);
    var allBtn = d.createElement("button");
    allBtn.type = "button";
    allBtn.className = "dc-pop-all-revoke";
    allBtn.textContent = wsT("js.dc.grants.revoke_all");
    allBtn.title = wsT("js.dc.grants.revoke_all_title");
    allBtn.addEventListener("click", function (e) {
      if (!e || e.isTrusted !== true) return;
      if (typeof e.stopPropagation === "function") e.stopPropagation();
      dcRevokeGrants({ all: true });
    });
    hd.append(titleEl, countEl, allBtn);
    pop.appendChild(hd);

    var list = d.createElement("div");
    list.className = "dc-pop-list";
    var now = Date.now();
    for (var i = 0; i < dcGrants.length; i++) {
      (function (g) {
        var remMs = g.expires_at - now;
        var row = d.createElement("div");
        row.className = "dc-pop-item";

        var meta = d.createElement("div");
        meta.className = "dc-pop-item-meta";
        var scopeEl = d.createElement("div");
        scopeEl.className = "dc-pop-item-scope";
        scopeEl.title = g.scope;
        var dot = d.createElement("span");
        dot.className = "dc-kind-dot";
        dot.setAttribute("data-kind", g.kind || dcInferKind(g));
        scopeEl.appendChild(dot);
        scopeEl.appendChild(dcTextNode(d, g.scope));
        meta.appendChild(scopeEl);

        var subParts = [];
        if (g.caller_label) subParts.push(g.caller_label);
        var srcLbl = dcHumanizeSource(g.source);
        if (srcLbl) subParts.push(srcLbl);
        if (g.label) subParts.push(g.label);
        if (subParts.length) {
          var subEl = d.createElement("div");
          subEl.className = "dc-pop-item-sub";
          subEl.textContent = subParts.join(" · ");
          subEl.title = subEl.textContent;
          meta.appendChild(subEl);
        }

        var ttlEl = d.createElement("span");
        ttlEl.className = "dc-pop-item-ttl";
        ttlEl.textContent = dcFmtMmSs(remMs);
        ttlEl.setAttribute("data-grant-exp", String(g.expires_at));
        if (remMs <= 60000) ttlEl.setAttribute("data-expiring", "1");

        var delBtn = d.createElement("button");
        delBtn.type = "button";
        delBtn.className = "dc-pop-item-revoke";
        delBtn.textContent = "×";
        delBtn.title = wsT("js.dc.grants.revoke_one_title");
        delBtn.setAttribute("aria-label", wsT("js.dc.grants.revoke_one_aria", g.scope));
        delBtn.addEventListener("click", function (e) {
          if (!e || e.isTrusted !== true) return;
          if (typeof e.stopPropagation === "function") e.stopPropagation();
          dcRevokeGrants({ grant_id: g.grant_id });
        });

        row.append(meta, ttlEl, delBtn);
        list.appendChild(row);
      })(dcGrants[i]);
    }
    pop.appendChild(list);

    var foot = d.createElement("div");
    foot.className = "dc-pop-foot";
    foot.textContent = wsT("js.dc.grants.foot");
    pop.appendChild(foot);
    return pop;
  }

  function dcRenderGrantContainer(surface, container, targetDoc) {
    if (!container) return;
    var d = targetDoc || container.ownerDocument || doc;
    container.replaceChildren();
    if (!dcGrants.length) return;

    var remMs = dcMaxGrantRemainingMs(dcGrants, Date.now());
    var expiring = remMs <= 60000;
    var isOpen = Boolean(dcGrantPopOpen[surface]);
    var isStrip = surface === "messenger";

    var shellEl = d.createElement("div");
    shellEl.className = isStrip ? "dc-grant-strip" : "dc-grant-pill";
    shellEl.setAttribute("data-ws-dom-exclude", "1");
    shellEl.setAttribute("data-grant-summary", surface);
    if (expiring) shellEl.setAttribute("data-expiring", "1");

    var trigger = d.createElement("button");
    trigger.type = "button";
    trigger.className = "dc-grant-trigger";
    trigger.setAttribute("aria-expanded", isOpen ? "true" : "false");
    trigger.setAttribute("aria-haspopup", "dialog");
    trigger.title = wsT("js.dc.grants.trigger_title");

    var dot = d.createElement("span");
    dot.className = "dc-grant-dot";
    var actSpan = d.createElement("span");
    actSpan.textContent = wsT("js.dc.grants.active");
    var sep1 = d.createElement("span");
    sep1.className = "dc-grant-sep";
    sep1.textContent = "·";
    var cntSpan = d.createElement("span");
    cntSpan.textContent = wsT("js.dc.grants.count", dcGrants.length);
    var sep2 = d.createElement("span");
    sep2.className = "dc-grant-sep";
    sep2.textContent = "·";
    var timeEl = d.createElement("span");
    timeEl.className = "dc-grant-time";
    timeEl.setAttribute("data-grant-max", "1");
    timeEl.textContent = dcFmtMmSs(remMs);
    var caret = d.createElement("span");
    caret.className = "dc-grant-caret";
    caret.textContent = "▴";

    trigger.append(dot, actSpan, sep1, cntSpan, sep2, timeEl, caret);
    trigger.addEventListener("click", function (e) {
      if (!e || e.isTrusted !== true) return;
      if (typeof e.stopPropagation === "function") e.stopPropagation();
      dcGrantPopOpen[surface] = !dcGrantPopOpen[surface];
      dcRenderAllGrantSurfaces();
      dcSyncGrantPopListeners();
    });

    var revokeBtn = d.createElement("button");
    revokeBtn.type = "button";
    revokeBtn.className = "dc-grant-revoke";
    revokeBtn.textContent = wsT("js.dc.grants.revoke");
    revokeBtn.title = wsT("js.dc.grants.revoke_all_title");
    revokeBtn.addEventListener("click", function (e) {
      if (!e || e.isTrusted !== true) return;
      if (typeof e.stopPropagation === "function") e.stopPropagation();
      dcRevokeGrants({ all: true });
    });

    shellEl.appendChild(trigger);
    if (!isStrip) {
      var div = d.createElement("span");
      div.className = "dc-grant-divider";
      shellEl.appendChild(div);
    }
    shellEl.appendChild(revokeBtn);
    container.appendChild(shellEl);

    if (isOpen) container.appendChild(dcBuildGrantPopover(d));
  }

  function dcRenderAllGrantSurfaces() {
    var surfaces = ["pane", "messenger", "shell"];
    for (var i = 0; i < surfaces.length; i++) {
      var s = surfaces[i];
      if (dcGrantContainers[s]) dcRenderGrantContainer(s, dcGrantContainers[s], dcGrantContainers[s].ownerDocument || doc);
    }
  }

  // dcPlaceGrants mounts/unmounts grant surfaces idempotently. When forceRender
  // is false (layout/pointerup ticks), already-mounted containers are NOT
  // rebuilt so active button clicks never lose their target mid-event.
  function dcPlaceGrants(forceRender) {
    dcSyncPaneHostGrants();
    if (!dcGrants.length) {
      dcUnmountAllGrantSurfaces();
      return;
    }

    var m = dcMessengerOpen();
    var paneTarget = dcFindPaneCbadges();

    // 1. Companion Messenger slim strip after the Brain wrap and banner
    if (m) {
      var mWrap = dcGrantContainers.messenger;
      var brain = m.querySelector(".ws-cm-brain-wrap");
      var anchor = dcBanner.parentNode === m ? dcBanner : brain;
      var mRef = anchor && anchor.parentNode === m ? anchor.nextSibling : null;
      var mCreated = false;
      if (!mWrap) {
        mWrap = doc.createElement("div");
        mWrap.className = "dc-grant-strip-wrap";
        mWrap.setAttribute("data-ws-dom-exclude", "1");
        dcGrantContainers.messenger = mWrap;
        mCreated = true;
      }
      if (mWrap.parentNode !== m || (mRef !== mWrap && mWrap.nextSibling !== mRef)) {
        m.insertBefore(mWrap, mRef);
      }
      if (mCreated || forceRender) dcRenderGrantContainer("messenger", mWrap, doc);
    } else if (dcGrantContainers.messenger) {
      dcGrantPopOpen.messenger = false;
      dcUnmountGrantSurface("messenger");
    }

    // 2. Regular Session Pane pill inside .composer > .cbadges (or its .sbwrap)
    if (paneTarget) {
      var pHost = paneTarget.host;
      var pDoc = paneTarget.targetDoc || doc;
      var pSlot = dcGrantContainers.pane;
      var pCreated = false;
      if (dcGrantPaneParent !== pHost) {
        dcUnmountGrantSurface("pane");
        pSlot = pDoc.createElement("div");
        pSlot.className = "dc-grant-slot";
        pSlot.setAttribute("data-ws-dom-exclude", "1");
        dcGrantContainers.pane = pSlot;
        dcGrantPaneParent = pHost;
        pHost.insertBefore(pSlot, pHost.firstChild || null);
        pCreated = true;
      } else if (pSlot && pSlot.parentNode !== pHost) {
        pHost.insertBefore(pSlot, pHost.firstChild || null);
      }
      if (pCreated || forceRender) dcRenderGrantContainer("pane", pSlot, pDoc);
    } else if (dcGrantContainers.pane) {
      dcGrantPopOpen.pane = false;
      dcUnmountGrantSurface("pane");
    }

    // 3. Shell fallback dock ONLY when neither messenger nor pane .cbadges is present
    if (!m && !paneTarget) {
      var sDock = dcGrantContainers.shell;
      var sCreated = false;
      if (!sDock) {
        sDock = doc.createElement("div");
        sDock.className = "dc-grant-fallback-dock";
        sDock.setAttribute("data-ws-dom-exclude", "1");
        dcGrantContainers.shell = sDock;
        sCreated = true;
      }
      if (doc.body && sDock.parentNode !== doc.body) doc.body.appendChild(sDock);
      if (sCreated || forceRender) dcRenderGrantContainer("shell", sDock, doc);
    } else if (dcGrantContainers.shell) {
      dcGrantPopOpen.shell = false;
      dcUnmountGrantSurface("shell");
    }
  }

  // In-place 1s grant countdown ticker: drops expired grants locally (no server
  // expiry broadcast) and updates remaining MM:SS text without rebuilding DOM.
  function dcTickGrants() {
    if (!dcGrants.length) {
      dcStopGrantTimer();
      return;
    }
    var now = Date.now();
    var alive = [];
    for (var i = 0; i < dcGrants.length; i++) {
      if (dcGrants[i].expires_at > now) alive.push(dcGrants[i]);
    }
    if (alive.length !== dcGrants.length) {
      setDaemonGrants(alive);
      return;
    }
    var maxMs = dcMaxGrantRemainingMs(dcGrants, now);
    var expiring = maxMs <= 60000;
    var formattedMax = dcFmtMmSs(maxMs);
    var surfaces = ["pane", "messenger", "shell"];
    for (var si = 0; si < surfaces.length; si++) {
      var c = dcGrantContainers[surfaces[si]];
      if (!c || typeof c.querySelectorAll !== "function") continue;
      var maxNodes = c.querySelectorAll("[data-grant-max]");
      for (var j = 0; j < maxNodes.length; j++) maxNodes[j].textContent = formattedMax;
      var sumNodes = c.querySelectorAll("[data-grant-summary]");
      for (var k = 0; k < sumNodes.length; k++) {
        if (expiring) sumNodes[k].setAttribute("data-expiring", "1");
        else sumNodes[k].removeAttribute("data-expiring");
      }
      var expNodes = c.querySelectorAll("[data-grant-exp]");
      for (var p = 0; p < expNodes.length; p++) {
        var exp = Number(expNodes[p].getAttribute("data-grant-exp")) || 0;
        var rem = exp - now;
        expNodes[p].textContent = dcFmtMmSs(rem);
        if (rem <= 60000) expNodes[p].setAttribute("data-expiring", "1");
        else expNodes[p].removeAttribute("data-expiring");
      }
    }
  }

  function setDaemonGrants(grants) {
    var now = Date.now();
    var list = [];
    if (Array.isArray(grants)) {
      for (var i = 0; i < grants.length; i++) {
        var g = grants[i];
        if (!g || typeof g.scope !== "string" || !g.scope) continue;
        var exp = Number(g.expires_at) || 0;
        if (exp <= now) continue;
        list.push({
          grant_id: typeof g.grant_id === "string" ? g.grant_id : "",
          caller_session_id: typeof g.caller_session_id === "string" ? g.caller_session_id : "",
          caller_label: typeof g.caller_label === "string" ? g.caller_label : "",
          scope: g.scope,
          kind: typeof g.kind === "string" && g.kind ? g.kind : dcInferKind(g),
          label: typeof g.label === "string" ? g.label : "",
          source: typeof g.source === "string" ? g.source : "",
          ttl_sec: Number(g.ttl_sec) || 0,
          created_at: Number(g.created_at) || 0,
          expires_at: exp
        });
      }
    }
    list.sort(function (a, b) {
      if (a.expires_at !== b.expires_at) return b.expires_at - a.expires_at;
      if (a.scope !== b.scope) return a.scope < b.scope ? -1 : 1;
      return a.caller_session_id < b.caller_session_id ? -1 : (a.caller_session_id > b.caller_session_id ? 1 : 0);
    });
    dcGrants = list;
    if (!dcGrants.length) {
      dcGrantPopOpen.pane = false;
      dcGrantPopOpen.messenger = false;
      dcGrantPopOpen.shell = false;
      dcStopGrantTimer();
      dcUnmountAllGrantSurfaces();
      dcSyncGrantPopListeners();
      dcSyncPaneHostGrants();
      dcSyncWatch();
      return;
    }
    dcPlaceGrants(true);
    dcPlace();
    dcSyncGrantPopListeners();
    if (!dcGrantTimerId) dcGrantTimerId = setInterval(dcTickGrants, 1000);
    dcSyncWatch();
  }

  function refreshDaemonGrants() {
    if (typeof fetch !== "function") return;
    fetch("/api/daemon/grants", {
      credentials: "same-origin",
      cache: "no-store"
    }).then(function (res) {
      if (!res || !res.ok || typeof res.json !== "function") return null;
      return res.json();
    }).then(function (data) {
      if (data && Array.isArray(data.grants)) setDaemonGrants(data.grants);
    }).catch(function () {});
  }

  function clearDaemonGrants() {
    setDaemonGrants([]);
  }
