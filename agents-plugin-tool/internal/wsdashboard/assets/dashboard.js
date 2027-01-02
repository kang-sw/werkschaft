(function () {
  // The dashboard page script, shared by / and /s/<reply-id>. The server
  // renders every region; this script only swaps a region when an SSE event
  // names it (or, for the conversation entries, merges it by entry name),
  // loads older conversation entries when scrolled to the top, keeps the
  // browser-side view state across swaps (open details, scroll offsets,
  // board answers, layout and tab), and formats times. It never builds
  // region HTML itself.
  var doc = document, root = doc.documentElement;
  var bootingPanes = false, swapBoot = true, paneRevealQueued = false;
  window.wsDashboardBooting = true;
  // A module evaluation error can prevent lifecycle's normal boot cleanup.
  requestAnimationFrame(function () {
    if (!swapBoot) return;
    swapBoot = false; window.wsDashboardBooting = false;
    if (typeof wsLayoutFlush === "function") wsLayoutFlush(true);
  });
  // HTTP and stream failures must bring a stale local tab back to the gate.
  // Read only the auth error, on a clone: callers retain their response body.
  var loginReloading = false, loginProbing = false;
  var authFetch = window.fetch && window.fetch.bind(window);
  function loginLost() {
    if (loginReloading) return;
    loginReloading = true;
    try { window.top.location.reload(); } catch (e) { location.reload(); }
  }
  function loginResponse(response) {
    if (!root.hasAttribute("data-sysopen") || response.status !== 401 || typeof response.clone !== "function") return;
    response.clone().json().then(function (body) {
      if (body && body.error === "login_required") loginLost();
    }).catch(function () {});
  }
  if (authFetch) {
    window.fetch = function (input, options) {
      return authFetch(input, options).then(function (response) {
        var target;
        try { target = new URL(typeof input === "string" ? input : input.url || String(input), location.href); } catch (e) {}
        if (target && target.origin === location.origin) loginResponse(response);
        return response;
      });
    };
  }
  function probeLogin() {
    // A LAN tab has a different credential; the localhost status probe cannot
    // judge it. A failed network probe is not proof that a cookie was revoked.
    if (!authFetch || !root.hasAttribute("data-sysopen") || loginProbing || loginReloading) return;
    loginProbing = true;
    authFetch("/auth/status", {cache: "no-store"}).then(loginResponse).catch(function () {}).finally(function () { loginProbing = false; });
  }
  window.wsDashboardLoginProbe = probeLogin;
  function q(sel, el) { return Array.prototype.slice.call((el || doc).querySelectorAll(sel)); }
  function $(id) { return doc.getElementById(id); }
  var mode = root.getAttribute("data-mode");
  // svgEl's namespace, set ahead of the drawer, which draws its fold icon at
  // load (luIcon, below).
  var SVGNS = "http://www.w3.org/2000/svg";
  var rid = root.getAttribute("data-rid");
  // Freeze the rendered incarnation: live swaps must not re-label old chips.
  var boardIncarnation = root.getAttribute("data-board-incarnation");
  var worktree = root.getAttribute("data-worktree") || "", cardIdentity = worktree ? "wt:" + worktree : rid;
  // Browser identity and transport authority are deliberately separate.
  function browsePost(route, body, done) { post("/s/host0/" + route, body, done); }
  // The iframe shell (shell.js, the shell block below): shell marks the
  // shell page, which holds the rail and the top header and no page's own
  // content; framed marks a page the shell frames (?frame=1), which leaves
  // the rail and its header's items to the shell; neither holds for a page
  // standing alone. A framed page opened outside a frame goes to its shell.
  // shHidden is a framed page the shell hides: like a hidden tab, it holds
  // its region updates and skips the clock until it shows.
  var shell = root.hasAttribute("data-shell"), framed = root.hasAttribute("data-frame") && !!window.WsShell, compact = root.hasAttribute("data-compact"), hideComposer = root.hasAttribute("data-hide-composer"), shHidden = false;
  if (framed && window.parent === window) { location.replace(location.pathname + location.hash); return; }
  // A framed page is loaded by the shell before it is shown (a cold switch
  // loads it hidden, a preload stays hidden), so it is staged until its first
  // show: shStage holds the loads nobody sees before then (the tracker's
  // per-store views, the chat tabs' terminal replay) and the first show runs
  // them at once (shUnstage). What the first show paints stays immediate. A
  // page that is not framed (or is a compact Messenger embed) is never staged.
  var shStaged = framed && !compact, shStageList = [];
  function shHolding() { return shStaged; }
  function shStage(fn) { if (shStaged) shStageList.push(fn); else fn(); }
  function shUnstage() {
    if (!shStaged) return;
    shStaged = false;
    var held = shStageList;
    shStageList = [];
    held.forEach(function (fn) { try { fn(); } catch (e) { /* one deferred load never blocks the rest */ } });
  }
  // docHidden is the browser's hidden state, corrected for a stale
  // document.hidden === true that WKWebView can leave after a macOS
  // full-screen/Space transition with no visibilitychange to clear it.
  // A framed page the shell shows defers to the shell's top document
  // (same-origin; its corrected state when it exposes one). The top document
  // itself (topVisible) counts as visible while it has system focus, or while
  // the native macOS shell last reported its window visible (nativeVisible).
  // A truly hidden window has neither, so it stays hidden and pauses.
  var nativeVisible = false;
  function topVisible() {
    if (!doc.hidden || nativeVisible) return true;
    try { return typeof doc.hasFocus === "function" && doc.hasFocus() === true; } catch (e) { return false; }
  }
  function docHidden() {
    if (!doc.hidden) return false;
    if (typeof shHidden !== "undefined" && shHidden) return true;
    try {
      var top = typeof window !== "undefined" ? window.top : null;
      if (top && top !== window) {
        if (typeof top.wsTopVisible === "function") return !top.wsTopVisible();
        return !(top.document && top.document.hidden === false);
      }
      return !(typeof topVisible === "function" && topVisible());
    } catch (e) { /* a cross-origin top says nothing: the frame's own state holds */ }
    return true;
  }
  window.wsTopVisible = topVisible;
  function syncPageVisibility() {
    var paused = docHidden() || shHidden;
    if (root.hasAttribute("data-animation-paused") !== paused) root.toggleAttribute("data-animation-paused", paused);
    if (typeof railAttention !== "undefined" && railAttention && railAttention.setPaused) railAttention.setPaused(paused);
    if (window.wsActivityLease && typeof window.wsActivityLease.setDocumentActive === "function") window.wsActivityLease.setDocumentActive(!paused, "visibility");
    // Shell visibility can change while the browser tab is already hidden.
    doc.dispatchEvent(new CustomEvent("ws-page-visibility"));
  }
  // A visibilitychange is the browser's own fresh word: a real hide drops the
  // native override, so a minimized or backgrounded window pauses again.
  doc.addEventListener("visibilitychange", function () {
    if (doc.hidden) nativeVisible = false;
    syncPageVisibility();
  });
  syncPageVisibility();
  // Focus, a bfcache restore, a resize, a fullscreenchange and the native
  // shell's nudge are when a stale paused state would otherwise survive until
  // devtools opens: recheck it and flush the regions a hidden phase held. A
  // recovery, resize, fullscreenchange or nudge also reschedules the board
  // reveal (one coalesced double-rAF remeasure); a recovery or nudge reaches
  // the shell's shown frame (shNativeNudge). All idempotent and cheap; resize
  // coalesces to one frame.
  var visRecheckQueued = false, visRevealQueued = false;
  function recheckVisibility(reveal, nudge) {
    visRecheckQueued = false;
    if (visRevealQueued) { reveal = true; visRevealQueued = false; }
    var hidden = docHidden() || shHidden, recovered = false;
    if (root.hasAttribute("data-animation-paused") !== hidden) { syncPageVisibility(); recovered = !hidden; }
    if (hidden) return false;
    if (typeof hiddenRegions === "object" && hiddenRegions && Object.keys(hiddenRegions).length && typeof showRegions === "function") showRegions();
    if ((reveal === true || recovered) && typeof boardRevealSchedule === "function") boardRevealSchedule();
    if ((typeof nudge === "string" || recovered) && typeof shNativeNudge === "function") shNativeNudge(typeof nudge === "string" ? nudge : "recover", false);
    return true;
  }
  function queueVisibilityRecheck(reveal) {
    if (reveal === true) visRevealQueued = true;
    if (visRecheckQueued) return;
    visRecheckQueued = true;
    if (typeof requestAnimationFrame === "function") requestAnimationFrame(recheckVisibility); else recheckVisibility();
  }
  function queueVisibilityReveal() { queueVisibilityRecheck(true); }
  window.addEventListener("focus", recheckVisibility);
  window.addEventListener("pageshow", recheckVisibility);
  window.addEventListener("pagehide", function () { nativeVisible = false; });
  window.addEventListener("resize", queueVisibilityReveal);
  doc.addEventListener("fullscreenchange", queueVisibilityReveal);
  doc.addEventListener("webkitfullscreenchange", queueVisibilityReveal);
  // The native macOS shell (desktop/src/macos/visibility_nudge.rs) calls these
  // on the top document only: the nudge once its window is verified visible
  // after a full-screen/Space transition or occlusion change has settled, the
  // hidden call when it becomes occluded, minimized or hidden. Both are
  // idempotent, and reach the isolated browser's children (nativeRevive).
  function nativeRevive() {
    [window.WsNativeBrowser, window.WsWebNative].forEach(function (w) { if (w && w.revive) w.revive(); });
  }
  window.__wsNativeVisibilityNudge = function (reason) {
    if (window.top === window) nativeVisible = true;
    var on = recheckVisibility(true, typeof reason === "string" ? reason : "native");
    nativeRevive();
    return on;
  };
  window.__wsNativeVisibilityHidden = function (reason) {
    nativeVisible = false;
    recheckVisibility();
    nativeRevive();
    if (typeof shNativeNudge === "function") shNativeNudge(typeof reason === "string" ? reason : "native", true);
  };
  // shNativeNudge passes the shell's recovery, or the native nudge (lost: its
  // hidden call), to the shown frame only (shOn, dashboard-lifecycle.js);
  // hidden cached frames stay paused under shHidden. The frame rechecks,
  // flushes held regions and reschedules its board reveal; then one layout
  // read (shNudge) lets a frame WKWebView left composited blank paint now.
  // Writes before the read, nothing persists.
  function shNativeNudge(reason, lost) {
    var ent = shell && typeof shOn !== "undefined" ? shOn : null;
    if (!ent) return;
    try {
      var win = ent.el.contentWindow;
      var hook = win && (lost ? win.__wsNativeVisibilityHidden : win.__wsNativeVisibilityNudge);
      if (typeof hook === "function") hook(reason);
    } catch (e) { /* unloading or inaccessible */ }
    if (!lost && typeof shNudge === "function") shNudge(ent);
  }

  // --- browser storage: guarded, since a locked-down browser throws on access
  var store = null;
  try { store = window.localStorage; store.getItem("ws.dashboard.input"); } catch (e) { store = null; }
  function load(k) { try { return store ? store.getItem(k) : null; } catch (e) { return null; } }
  function save(k, v) {
    try {
      if (!store) return false;
      if (v === null) store.removeItem(k); else store.setItem(k, v);
      return true;
    } catch (e) { return false; /* full or denied */ }
  }
  var STAGE_FILL_KEY = "ws.dashboard.stageFill";
  function parseStageFill(v) { return v === null || typeof v === "undefined" || v === true || v === "1" || v === "true"; }
  var stageFill = parseStageFill(load(STAGE_FILL_KEY));
  if (stageFill) root.setAttribute("data-stage-fill", "");
  var EXTRA_MOTION_KEY = "ws.dashboard.extraMotion";
  function parseExtraMotion(v) { return !(v === false || v === "off" || v === "0" || v === "false"); }
  var extraMotion = parseExtraMotion(load(EXTRA_MOTION_KEY));
  root.setAttribute("data-extra-motion", extraMotion ? "on" : "off");

  // --- times: the server writes epoch ms; the page shows local or relative time
  function two(n) { return (n < 10 ? "0" : "") + n; }
  function dur(ms) {
    var s = Math.max(0, Math.round(ms / 1000));
    if (s < 60) return s + "s";
    var m = Math.floor(s / 60);
    if (m < 60) return m + "m " + (s % 60) + "s";
    return Math.floor(m / 60) + "h " + (m % 60) + "m";
  }
  // relAge is an age in one short unit: "now" under five seconds, then
  // seconds, minutes, hours, days (the session rail's last tool call).
  function relAge(ms) {
    var s = Math.max(0, Math.floor(ms / 1000));
    if (s < 5) return wsT("js.rel.now");
    if (s < 60) return wsT("js.rel.s", s);
    if (s < 3600) return wsT("js.rel.m", Math.floor(s / 60));
    if (s < 86400) return wsT("js.rel.h", Math.floor(s / 3600));
    return wsT("js.rel.d", Math.floor(s / 86400));
  }
  // relAgo is an always-relative elapsed time (never flips to an absolute
  // date): "just now" under a minute, then minutes, hours, days, months, years.
  function relAgo(ms) {
    var s = Math.max(0, Math.floor(ms / 1000));
    if (s < 60) return wsT("js.relago.now");
    if (s < 3600) return wsT("js.relago.m", Math.floor(s / 60));
    if (s < 86400) return wsT("js.relago.h", Math.floor(s / 3600));
    var d = Math.floor(s / 86400);
    if (d < 30) return wsT("js.relago.d", d);
    if (d < 365) return wsT("js.relago.mo", Math.floor(d / 30));
    return wsT("js.relago.y", Math.floor(d / 365));
  }
  var QUIET_THRESHOLD_MS = 30000;
  // A clock or weekday time and every time's title never change while the
  // page shows them, so each element formats them once (wsFmt marks it with
  // the language it used; only a language change formats it again). The
  // relative times update only when their displayed text changes.
  function fmtTime(t, now) {
    if (typeof tickTrack === "function") tickTrack(t, t.getAttribute("data-f"), now);
    var ms = +t.getAttribute("data-ms");
    if (!ms) return;
    var f = t.getAttribute("data-f"), rel = f === "quiet" || f === "since" || f === "ago" || f === "rel" || f === "relago" || f === "del";
    if (f === "user") {
      var at = t.getAttribute("datetime"), minutes = Math.max(0, Math.floor((now - ms) / 60000));
      // Absolute clocks and "today" use the envelope's sender offset, not
      // the viewer's zone. The full original date/time/offset stays on hover.
      var zone = at.slice(-6), offset = (+zone.slice(1, 3) * 60 + +zone.slice(4)) * (zone[0] === "-" ? -1 : 1);
      var today = new Date(now + offset * 60000).toISOString().slice(0, 10);
      var label = minutes < 60 ? wsT("js.user.minutes", minutes) : (at.slice(0, 10) === today ? "" : at.slice(5, 7) + "/" + at.slice(8, 10) + " ") + at.slice(11, 16);
      var key = at + label;
      if (t.wsFmt === key) return;
      t.wsFmt = key;
      t.textContent = label;
      t.title = at;
      return;
    }
    if (rel) {
      var s;
      if (f === "quiet") {
        s = sseOn && now - ms >= QUIET_THRESHOLD_MS ? wsT("js.convo.activity.quiet", dur(now - ms)) : "";
      } else if (f === "del") {
        // A pending deletion counts down to its prune time.
        s = ms > now ? wsT("js.rail.deletes", relAge(ms - now)) : wsT("js.rail.deletes.due");
      } else if (f === "since") s = dur(now - ms);
      else if (f === "rel") s = relAge(now - ms);
      else if (f === "relago") s = relAgo(now - ms);
      else s = wsT("js.ago", dur(now - ms));
      var textChanged = t.textContent !== s;
      if (textChanged) t.textContent = s;
      if (f === "del") t.classList.toggle("soon", ms - now < 86400000);
      if (f === "since" && (textChanged || t.wsFmt !== wsI18n.lang)) {
        var stl = t.getAttribute("data-tl"), sAt = wsDtf("t").format(ms);
        t.title = s + (stl || sAt ? " \u00b7 " + (stl ? stl + (sAt ? " \u00b7 " + sAt : "") : sAt) : "");
      }
    }
    if (t.wsFmt === wsI18n.lang) return;
    t.wsFmt = wsI18n.lang;
    if (f === "wd") t.textContent = wsDtf("wd").format(ms);
    else if (f === "dt") t.textContent = wsDtf("dt").format(ms);
    else if (!rel) { var d = new Date(ms); t.textContent = two(d.getHours()) + ":" + two(d.getMinutes()); }
    if (f === "since") return;
    // data-tl names what the time is; the title leads with it.
    var tl = t.getAttribute("data-tl");
    t.title = (tl ? tl + " \u00b7 " : "") + wsDtf("t").format(ms);
  }
  // fmtTimes formats every time under el, for content just put on the page.
  function fmtTimes(el) {
    var now = Date.now();
    q("time[data-ms]", el).forEach(function (t) { fmtTime(t, now); });
    q("em.u-pace[data-reset]", el).forEach(function (e) { pace(e, now); });
  }
  if (typeof window !== "undefined") window.wsFmtTimes = fmtTimes;
  // A usage limit's pace: its percent used against the straight line from
  // 0% at the window's start to 100% at its reset; negative is under pace,
  // nothing on the line.
  function pace(e, now) {
    if (typeof tickTrack === "function") tickTrack(e, "pace", now);
    var reset = +e.getAttribute("data-reset"), win = +e.getAttribute("data-win") * 1000, used = +e.getAttribute("data-pct");
    var text = "", cls = "u-pace";
    if (reset && win) {
      var elapsed = Math.max(0, Math.min(win, now - (reset - win)));
      var d = Math.trunc(used - elapsed / win * 100);
      if (d > 0) { text = " (+" + d + "%)"; cls += " pos"; }
      else if (d < 0) { text = " (\u2212" + -d + "%)"; cls += " neg"; }
    }
    if (e.textContent !== text) e.textContent = text;
    if (e.className !== cls) e.className = cls;
  }
  function region(name) { return $("r-" + name); }
  // The board frames' paced mount list and the viewport bands' state
  // (mountFramesPaced, frameNear: the lazy frames block), set here, before
  // the page load's first mount pass runs.
  var mountList = [], mountTask = false, NEAR = "100% 0px", FAR = "300% 0px", topicNear = {}, topicRO = null;
  // boardBoxes hold the board's topics: the board region and the cards
  // galleries (#bgal, #conv-pages), whose docked topics are the board's
  // too. boardQ queries them; inBoard tells whether a node is in one.
  function boardBoxes() {
    var b = region("board"), W = window.WsCards || {}, g = [W.gallery && W.gallery(), W.convo && W.convo.pages()];
    return (b ? [b] : []).concat(g.filter(function (x) { return x && x.isConnected && !(b && b.contains(x)); }));
  }
  function boardQ(sel) { return boardBoxes().reduce(function (a, b) { return a.concat(q(sel, b)); }, []); }
  function inBoard(n) { return !!n && boardBoxes().some(function (b) { return b.contains(n); }); }
  function boardRead(read) { var out = {}; boardBoxes().forEach(function (b) { var r = read(b); Object.keys(r).forEach(function (k) { out[k] = r[k]; }); }); return out; }
  function visible(el) { return !!el && el.getClientRects().length > 0; }

  var boardChoiceNoticeBound = false;
  function boardChoiceNoticeCard(target) {
    return target && target.closest && target.closest(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]");
  }
  function boardClearChoiceNotice(event) {
    var card = boardChoiceNoticeCard(event && event.target);
    if (!card) return;
    var notice = card.querySelector(":scope > .wb-csr-choice-notice");
    if (notice) notice.remove();
  }
  function boardBindChoiceNoticeClear() {
    if (boardChoiceNoticeBound) return;
    boardChoiceNoticeBound = true;
    ["pointerdown", "keydown", "input", "change", "compositionstart", "selectstart", "click"].forEach(function (type) {
      doc.addEventListener(type, boardClearChoiceNotice, true);
    });
    doc.addEventListener("ws-page-visibility", function () {
      if (typeof shHidden !== "undefined" && shHidden || doc.hidden) {
        boardQ(".wb-csr-choice-notice").forEach(function (notice) { notice.remove(); });
      }
    }, true);
  }
  function boardChoiceResetNotice(card) {
    if (!card || !card.isConnected) return;
    boardBindChoiceNoticeClear();
    var old = card.querySelector(":scope > .wb-csr-choice-notice");
    if (old) old.remove();
    var notice = doc.createElement("span");
    notice.className = "wb-csr-choice-notice";
    notice.setAttribute("role", "status");
    notice.textContent = wsT("js.wb.choice_reset");
    card.appendChild(notice);
  }

  // --- open details: data-key and panel state in memory, peers in storage ---
  // The toggle listener records what the user opened or closed; a swap only
  // re-applies it to the new elements.
  var openState = {};
  var PEER_KEY = "ws.dashboard.peer.";
  // A board panel the user folds by hand stays folded across a reload, a
  // session switch and a frame the shell evicted, none of which keep
  // openState. The folded panels are one capped LRU list in storage
  // (SHUT_KEY), each "<session>/<data-key>": the key names the entry, so an
  // overwrite (a new entry under the same panel id) is not matched and
  // opens by the server's default again. Opening the panel by hand removes
  // it; beyond SHUT_CAP the least recently folded is dropped. Only a toggle
  // the reader asked for (the panel's _wbPanelIntent mark, set by the
  // whiteboard's fold controls) is written: a server-closed default, a morph
  // or a restore never is. The v2 key drops the old list once, since it
  // mixed such programmatic folds with the reader's own (8291).
  var SHUT_KEY = "ws.dashboard.panelshut.v2", SHUT_OLD = "ws.dashboard.panelshut", SHUT_CAP = 200, shutSet = null;
  if (load(SHUT_OLD) !== null) save(SHUT_OLD, null);
  function isPanel(d) { return d.classList.contains("entry-panel") && d.hasAttribute("data-key"); }
  // A panel is a div.entry-panel, not a <details>; the board's
  // shared disclosure helper (stream.js, window.wbPanel) reads and drives both.
  // That helper is defined by the whiteboard form, which the first boot
  // restore and virtual sweep can precede: bind the form on that first use.
  function wbPanelApi() { if (!window.wbPanel && window.wbForm) window.wbForm(); return window.wbPanel; }
  function isFold(d) { return !!d && (d.tagName === "DETAILS" || d.tagName === "DIV" && d.classList.contains("entry-panel")); }
  function foldOpen(d) { return d.tagName === "DETAILS" ? d.open : wbPanelApi().isOpen(d); }
  function setFoldOpen(d, v) {
    if (d.tagName === "DETAILS") {
      var next = !!v;
      if (d.open !== next) { d._wbProgToggle = { open: next }; d.open = next; }
    } else {
      wbPanelApi().setOpen(d, v);
    }
  }
  function shutId(d) {
    var id = d.getAttribute("id");
    return rid + "/" + (/^p[1-9][0-9]*$/.test(id || "") ? "panel:" + id : d.getAttribute("data-key"));
  }
  function shutList() {
    try {
      var v = JSON.parse(load(SHUT_KEY) || "[]");
      return Array.isArray(v) ? v.filter(function (x) { return typeof x === "string"; }) : [];
    } catch (e) { return []; }
  }
  function shutHas(id) {
    if (!shutSet) { shutSet = {}; shutList().forEach(function (x) { shutSet[x] = true; }); }
    return !!shutSet[id];
  }
  function shutPut(id, on) {
    if (shutHas(id) === on && !on) return;
    var l = shutList().filter(function (x) { return x !== id; });
    if (on) l.push(id);
    save(SHUT_KEY, l.length ? JSON.stringify(l.slice(-SHUT_CAP)) : null);
    shutSet = null;
  }
  // Another tab or frame wrote the list; read it again.
  window.addEventListener("storage", function (e) { if (e.key === SHUT_KEY || e.key === null) shutSet = null; });
  function isPeer(d) { return d.classList.contains("peer") && d.hasAttribute("data-peer"); }
  function openKey(d) {
    // The rail's ended folds keep their state in storage (rail.js marks).
    if (d.classList.contains("rended")) return null;
    // The running turn's fold is transient (every live turn shares one key).
    if (d.classList.contains("d-turn-live")) return null;
    // Whole HISTORY is no longer a disclosure. Ignore only its obsolete
    // key; item/panel/version/system/run/topic folds keep their own owners.
    if ((d.getAttribute("data-key") || "").indexOf("history:") === 0) return null;
    // Latest panels carry pN as id; historical versions have only their
    // independent entry key. Republish changes eN, not this fold identity.
    if (d.classList.contains("entry-panel") && /^p[1-9][0-9]*$/.test(d.getAttribute("id") || "")) return "k:panel:" + d.getAttribute("id");
    if (d.hasAttribute("data-key")) return "k:" + d.getAttribute("data-key");
    if (d.classList.contains("panel") && d.id) return "p:" + d.id;
    return null;
  }
  function syncTurnAria(d) {
    if (!d || d.tagName !== "DETAILS" || d.classList.contains("turnline")) return;
    var sum = d.firstElementChild;
    if (sum && sum.hasAttribute("data-conv-turn-summary")) {
      sum.setAttribute("aria-expanded", d.open ? "true" : "false");
    }
  }
  doc.addEventListener("click", function (e) {
    var t = e && e.target;
    if (t && t.nodeType === 3) t = t.parentElement;
    if (!t || !t.closest) return;
    var sum = t.closest("summary"), det = sum && sum.parentElement;
    if (det && det.tagName === "DETAILS" && det._wbProgToggle) delete det._wbProgToggle;
  }, true);
  doc.addEventListener("toggle", function (e) {
    var d = e.target;
    if (!isFold(d)) return;
    if (typeof syncTurnAria === "function") syncTurnAria(d);
    if (isPeer(d)) { save(PEER_KEY + d.getAttribute("data-peer"), d.open ? "1" : null); return; }
    if (d.classList.contains("rended") && d.hasAttribute("data-key") && railSets) { railSets.ended.put(d.getAttribute("data-key"), d.open); return; }
    if (d.tagName === "DETAILS" && d._wbProgToggle) {
      var prog = d._wbProgToggle;
      delete d._wbProgToggle;
      if (prog.open === !!d.open) return;
    }
    // A graft's temporary open attribute is not an actual reader open.
    // Shared panel policy accepts folds, but acknowledges updates only on
    // explicit summary/navigation intent. Historical folds keep this path.
    // Read the reader's mark first: the shared policy consumes it.
    var intent = isPanel(d) ? d._wbPanelIntent : null;
    if (isPanel(d) && /^p[1-9][0-9]*$/.test(d.getAttribute("id") || "") && window.wbHistory && window.wbHistory.panelToggle && !window.wbHistory.panelToggle(d)) return;
    var k = openKey(d), open = foldOpen(d);
    if (k) openState[k] = open;
    var disc = typeof window !== "undefined" && window.wbHistory && window.wbHistory.disclosure;
    if (!isPanel(d)) {
      if (disc && typeof disc.keyOf === "function" && typeof disc.set === "function") {
        var ddk = disc.keyOf(d);
        if (ddk) disc.set(ddk, !!open);
      }
      return;
    }
    if (d._wbPanelIntent === intent) delete d._wbPanelIntent;
    if (intent && intent.user && intent.open === open) {
      shutPut(shutId(d), !open);
      if (disc && typeof disc.keyOf === "function" && typeof disc.set === "function") {
        var pdk = disc.keyOf(d);
        if (pdk) disc.set(pdk, !!open);
      }
    }
  }, true);
  function restoreOpenOne(d) {
    if (isPeer(d)) { d.open = load(PEER_KEY + d.getAttribute("data-peer")) === "1"; if (typeof syncTurnAria === "function") syncTurnAria(d); return; }
    var w = typeof window !== "undefined" && window.wbHistory;
    if (d.classList.contains("entry-panel") && w && w.restorePanel && w.restorePanel(d)) { if (typeof syncTurnAria === "function") syncTurnAria(d); return; }
    var disc = w && w.disclosure;
    var dk = disc && typeof disc.keyOf === "function" && typeof disc.get === "function" ? disc.keyOf(d) : null;
    var dv = dk ? disc.get(dk) : undefined;
    var open = foldOpen(d), k = openKey(d), v = k && Object.prototype.hasOwnProperty.call(openState, k) ? openState[k] : isPanel(d) && shutHas(shutId(d)) ? false : typeof dv === "boolean" ? dv : open;
    if (open !== v) setFoldOpen(d, v);
    if (typeof syncTurnAria === "function") syncTurnAria(d);
  }
  function restoreOpen(el) {
    if (isFold(el)) restoreOpenOne(el);
    q("details, div.entry-panel[data-key]", el).forEach(restoreOpenOne);
  }
  q('details[data-conv-turn="1"]').forEach(syncTurnAria);
  // forgetOpen drops what the user chose for non-panel keyed details inside el,
  // preserving explicitly session-opened entry panels on topic close.
  function forgetOpen(el) {
    q("details[data-key]", el).forEach(function (d) { delete openState[openKey(d)]; });
    var disc = typeof window !== "undefined" && window.wbHistory && window.wbHistory.disclosure;
    if (disc && typeof disc.forget === "function") disc.forget(el);
  }

  // --- scroll offsets -------------------------------------------------------
  // The panes that scroll on their own; the page itself scrolls on / and on
  // the board-first page. A pane hidden by the tabs view loses its offset, so
  // each pane's last visible offset is kept and put back when it shows again.
  var PANES = ["bcol", "r-tree", "convo"];
  // A scroll only marks its pane; the offset is read once per frame, in the
  // layout scheduler's read pass (one keyed job), so it lands before that
  // frame's residency writes instead of after them as a forced layout.
  // ResizeObserver caches whether each pane is laid out, so scroll callbacks
  // never probe its geometry.
  var paneScroll = {}, paneMoved = {}, paneVisible = {}, PANE_JOB = { owner: "pane-scroll", key: "note" };
  var paneObserver = window.ResizeObserver ? new ResizeObserver(function (entries) {
    var scheduleNote = false;
    entries.forEach(function (entry) {
      var el = entry.target;
      var box = entry.borderBoxSize && entry.borderBoxSize[0];
      var rw = box && typeof box.inlineSize === "number" ? box.inlineSize : (entry.contentRect ? entry.contentRect.width : 0);
      var rh = box && typeof box.blockSize === "number" ? box.blockSize : (entry.contentRect ? entry.contentRect.height : 0);
      var shown = rw > 0 && rh > 0 && !cvOff(el.id);
      paneVisible[el.id] = shown;
      if (shown && PANES.indexOf(el.id) >= 0 && !el.wbScrollOwner) {
        paneMoved[el.id] = true;
        scheduleNote = true;
      }
    });
    if (scheduleNote && typeof wsReadPhase === "function") wsReadPhase(notePanes, PANE_JOB);
  }) : null;
  function notePanes() {
    PANES.forEach(function (id) {
      if (!paneMoved[id]) return;
      paneMoved[id] = false;
      var el = $(id);
      if (el && !el.wbScrollOwner && (paneObserver ? paneVisible[id] : visible(el))) paneScroll[id] = el.scrollTop;
    });
  }
  PANES.forEach(function (id) {
    var el = $(id);
    if (!el) return;
    // The board column's scroll state is its current card's key (anchor).
    if (id === "bcol") el.wbScrollOwner = true;
    if (paneObserver) paneObserver.observe(el);
  });
  // Share the pane intent adapter with native slots and the shell's iframe.
  // Their clipping containers can scroll independently of the panes.
  var dashboardScroll = window.wsDashboardScroll = new Set();
  doc.addEventListener("scroll", function (event) {
    var target = event.target, id = target.id;
    if (PANES.indexOf(id) >= 0 && target === $(id)) {
      paneMoved[id] = true;
      wsReadPhase(notePanes, PANE_JOB);
    }
    dashboardScroll.forEach(function (notify) { notify(target); });
  }, { passive: true, capture: true });
  if (paneObserver && $("files")) paneObserver.observe($("files"));
  // Region messages that arrive in one frame (a warm switch's reconnect sends
  // every region that changed meanwhile) share the first one's snapshot: the
  // offsets read again after a swap's writes would force a layout per message
  // and restoreScroll keeps only the first offset of each scroller anyway.
  // The frame, or the owner's own input, ends the share.
  var scrollSnap = null;
  function scrollState() {
    if (scrollSnap) return scrollSnap;
    // The observer owns visibility. Snapshot offsets before swap writes,
    // without getClientRects/style probes or any reads of owned scrollers.
    var s = [];
    PANES.forEach(function (id) {
      var el = $(id);
      if (id !== "convo" && el && !el.wbScrollOwner && (paneObserver ? paneVisible[id] : visible(el))) s.push([el, el.scrollTop]);
    });
    if (doc.scrollingElement && !doc.scrollingElement.wbScrollOwner) s.push([doc.scrollingElement, doc.scrollingElement.scrollTop]);
    scrollSnap = s;
    requestAnimationFrame(function () { scrollSnap = null; });
    return s;
  }
  // Restore after the swap's writes; collect all current offsets before any
  // scroll write. Multiple messages share one read phase. Owner input wins.
  var scrollRestore = new Map(), scrollRestoreFrame = 0;
  function restoreScroll(s) {
    s.forEach(function (p) { if (!scrollRestore.has(p[0])) scrollRestore.set(p[0], p[1]); });
    if (scrollRestoreFrame) return;
    scrollRestoreFrame = requestAnimationFrame(function () {
      scrollRestoreFrame = 0;
      var kept = window.wbHistory && window.wbHistory.keeping, writes = [];
      scrollRestore.forEach(function (top, el) {
        if (el.isConnected !== false && !el.wbScrollOwner && !(kept && kept(el)) && el.scrollTop !== top) writes.push([el, top]);
      });
      scrollRestore.clear();
      writes.forEach(function (p) { p[0].scrollTop = p[1]; });
    });
  }
  ["wheel", "touchstart", "pointerdown", "keydown"].forEach(function (type) {
    window.addEventListener(type, function () { scrollRestore.clear(); scrollSnap = null; }, { capture: true, passive: true });
  });

