// Composer input sizing and write request helper.
  // The contenteditable capsule editor is a normal block: CSS min/max-height
  // and overflow size it naturally, including its placeholder. Never reset its
  // height and read scrollHeight here: that forces document layout per input.
  // Plain textareas use field-sizing where supported. Only older browsers
  // need a hidden .chl copy, measured once per frame without resetting the
  // visible field's height. Width/font/placeholder changes take the same path.
  var cmeasure = null, ctextFrame = 0, ctextPhaseQueued = false;
  var composerInputEpoch = 0;
  var ROUTER_DIAG_KEYS = ["compact_no_dock", "assets_skewed", "not_live", "router_unavailable", "file_send", "direct_send"];
  var routerDiagSent = 0;
  var routerDiagSkips = Object.create(null);
  function resetRouterDiagnostics() {
    routerDiagSent = 0;
    for (var i = 0; i < ROUTER_DIAG_KEYS.length; i++) routerDiagSkips[ROUTER_DIAG_KEYS[i]] = 0;
  }
  function routerDiagIsCompact() {
    if (typeof compact !== "undefined" && compact) return true;
    var el = (typeof root !== "undefined" && root) || (typeof doc !== "undefined" && doc && doc.documentElement);
    return !!(el && typeof el.hasAttribute === "function" && el.hasAttribute("data-compact"));
  }
  function routerDiagHasDock() {
    var d = typeof doc !== "undefined" ? doc : (typeof document !== "undefined" ? document : null);
    return !!(d && typeof d.getElementById === "function" && d.getElementById("erouter-dock"));
  }
  resetRouterDiagnostics();
  if (typeof onSessionReset === "function") onSessionReset(function () { composerInputEpoch++; });
  if (typeof onSessionReset === "function") onSessionReset(function () { ctextPhaseQueued = false; });
  if (typeof onSessionReset === "function") onSessionReset(resetRouterDiagnostics);
  if (window && typeof window.addEventListener === "function") window.addEventListener("pagehide", resetRouterDiagnostics);
  if (window) {
    window.WsRouterDiagnostics = Object.freeze({
      snapshot: function () {
        var skips = {};
        for (var i = 0; i < ROUTER_DIAG_KEYS.length; i++) skips[ROUTER_DIAG_KEYS[i]] = routerDiagSkips[ROUTER_DIAG_KEYS[i]];
        return { sent: routerDiagSent, skips: skips };
      }
    });
  }
  var ctextFieldSizing = !!(window.CSS && window.CSS.supports("field-sizing", "content"));
  function prepareCtextMeasure() {
    if (!ctext.parentNode) return false;
    if (!cmeasure) {
      cmeasure = doc.createElement("div");
      cmeasure.className = "chl chm";
      cmeasure.setAttribute("aria-hidden", "true");
      ctext.parentNode.appendChild(cmeasure);
    }
    var paddingRight = chl ? chl.style.paddingRight : "";
    if (cmeasure.style.paddingRight !== paddingRight) cmeasure.style.paddingRight = paddingRight;
    // A trailing newline needs a final line even in a pre-wrap measuring div.
    var text = ctext.value || ctext.getAttribute("placeholder") || "";
    if (text.slice(-1) === "\n" || !text) text += "\u200b";
    if (cmeasure.textContent !== text) cmeasure.textContent = text;
    return true;
  }
  function ctextHeight() {
    return prepareCtextMeasure() ? cmeasure.offsetHeight : 0;
  }
  function grow() {
    if (!ctext || ctext.wsc || ctextFieldSizing) return;
    if (typeof swapBoot !== "undefined" && swapBoot) {
      if (ctextFrame) cancelAnimationFrame(ctextFrame);
      ctextFrame = 0;
      var ready = prepareCtextMeasure();
      if (ctextPhaseQueued) return;
      ctextPhaseQueued = true;
      wsReadPhase(function () {
        ctextPhaseQueued = false;
        var height = Math.min(160, Math.max(38, ready ? cmeasure.offsetHeight : 0)) + "px";
        wsWritePhase(function () { if (ctext.style.height !== height) ctext.style.height = height; });
      });
      return;
    }
    if (ctextFrame) return;
    ctextFrame = requestAnimationFrame(function () {
      ctextFrame = 0;
      var height = Math.min(160, Math.max(38, ctextHeight())) + "px";
      if (ctext.style.height !== height) ctext.style.height = height;
    });
  }
  // CSS-sized fields need no resize observer or font-ready measurement.
  function growCtext() { if (ctext) grow(); }
  if (ctext && !ctext.wsc && !ctextFieldSizing) {
    var ctextW = -1;
    if (window.ResizeObserver) new ResizeObserver(function () {
      var w = ctext.offsetWidth;
      if (w === ctextW) return;
      ctextW = w;
      grow();
    }).observe(ctext);
    if (doc.fonts && doc.fonts.ready) doc.fonts.ready.then(growCtext);
    growCtext();
  }
  function preRouterHasItems(value) {
    return Array.isArray(value) ? value.length > 0 : !!value;
  }
  // Keep attachment-bearing sends (images, files, picks, consoles) on the
  // direct Lead route and ordinary 30s watchdog without pre-router inference.
  function preRouterBodyHasAttachments(body) {
    if (!body || typeof body !== "object") return false;
    return preRouterHasItems(body.images) ||
      preRouterHasItems(body.refs) ||
      preRouterHasItems(body.refNums) ||
      preRouterHasItems(body.textFiles) ||
      preRouterHasItems(body.textFileRefs) ||
      preRouterHasItems(body.files) ||
      preRouterHasItems(body.fileRefs) ||
      preRouterHasItems(body.picks) ||
      preRouterHasItems(body.consoles);
  }
  function preRouterBodyIsNonRouter(body) {
    if (!body || typeof body !== "object") return false;
    if (body.command || body.args) return true;
    if (typeof body.text === "string") {
      var trimmed = body.text.trim();
      if (trimmed.charAt(0) === "/" || trimmed.charAt(0) === "!") return true;
      if (trimmed.indexOf("<textref") >= 0 || trimmed.indexOf("<textfile") >= 0 ||
          trimmed.indexOf('<file id="#') >= 0 || trimmed.indexOf("<ws:") >= 0 ||
          trimmed.indexOf("<ws-") >= 0) return true;
    }
    return false;
  }
  function preRouterSessionEnabled() {
    var d = typeof doc !== "undefined" ? doc : (typeof document !== "undefined" ? document : null);
    var trigger = d && typeof d.getElementById === "function" ? d.getElementById("session-controls-trigger") : null;
    return !!(trigger && typeof trigger.getAttribute === "function" && trigger.getAttribute("data-pre-router") === "1");
  }
  function preRouterEligible(body) {
    if (preRouterBodyHasAttachments(body) || preRouterBodyIsNonRouter(body)) return false;
    if (typeof liveMode === "undefined" || !liveMode) return false;
    if (typeof assetsSkewed !== "undefined" && assetsSkewed) return false;
    if (!preRouterSessionEnabled()) return false;
    return !!(typeof routerStack !== "undefined" && routerStack && typeof routerStack.available === "function" && routerStack.available(rid));
  }
  // post sends a write route's JSON body; done(ok, answer) gets the parsed
  // answer, or the server's refusal text. The third argument is true when
  // transport failed before a full response. A route is the session's own
  // unless it starts with "/", a daemon-wide route.
  function post(route, body, done, fromOutbox = false, routerEligible) {
    if ((route === "steer" || route === "steer-all") && typeof boardIncarnation === "string") body.boardIncarnation = boardIncarnation;
    if (!window.fetch) { done(false, wsT("js.post.nobrowser")); return; }
    // Direct command sends also use /message, but have no routed receipt path.
    var headers = { "Content-Type": "application/json" };
    if (route === "message") {
      var eligible = typeof routerEligible === "boolean" ? (fromOutbox && routerEligible) : (fromOutbox && preRouterEligible(body));
      if (eligible) {
        headers["X-WS-Router"] = "1";
        routerDiagSent++;
      } else if (!fromOutbox) {
        routerDiagSkips[preRouterBodyHasAttachments(body) ? "file_send" : "direct_send"]++;
      } else if (preRouterBodyHasAttachments(body)) {
        routerDiagSkips.file_send++;
      } else if (preRouterBodyIsNonRouter(body)) {
        routerDiagSkips.direct_send++;
      } else if (typeof assetsSkewed !== "undefined" && assetsSkewed) {
        routerDiagSkips.assets_skewed++;
      } else if (typeof liveMode === "undefined" || !liveMode) {
        routerDiagSkips.not_live++;
      } else if (routerDiagIsCompact() && !routerDiagHasDock()) {
        routerDiagSkips.compact_no_dock++;
      } else {
        routerDiagSkips.router_unavailable++;
      }
    }
    fetch(route.charAt(0) === "/" ? route : "/s/" + rid + "/" + route, {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: headers, body: JSON.stringify(body)
    }).then(function (r) {
      return r.text().then(function (s) {
        if (!r.ok) {
          var refusal = s.trim() || "HTTP " + r.status;
          done(false, refusal, false, r.status);
          if ((route === "steer" || route === "steer-all") && refusal === "board-replaced") {
            saveDraft(); clearTimeout(draftTimer); window.location.reload();
          }
          return;
        }
        var v = {};
        try { v = JSON.parse(s); } catch (e) { v = {}; }
        done(true, v);
      }, function () { done(false, wsT("js.post.unreachable"), true); });
    }, function () { done(false, wsT("js.post.unreachable"), true); });
  }
