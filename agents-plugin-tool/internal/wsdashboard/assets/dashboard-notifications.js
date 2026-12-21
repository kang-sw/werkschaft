  // --- notifications -------------------------------------------------------------
  // Rail scans notify only for blocking approval waits. Routine updates use rail indicators.
  var apSeen = null, apHeld = [];
  function notifAsk() {
    try {
      if (window.Notification && window.Notification.permission === "default") window.Notification.requestPermission();
    } catch (e) { /* no notifications in this browser */ }
  }
  // notifDeliver shows the notification n (title, lines, tag, go: what a
  // click opens, keep: whether a held one still applies at a later read)
  // once, never twice. A secondary Werkschaft window shows none, as its
  // main window does. The main window's shell shows it natively
  // (werkschaftNotify, injected after load, so read here); only when that
  // is missing, refused, or fails does the browser's show it, when the
  // user granted it (asked on a click that starts a session, answers an
  // approval, or sends a message on a hosted page, never on load), else a
  // toast, once the tab shows.
  function notifDeliver(n) {
    if (window.werkschaftSecondary === true) return;
    var shell = window.werkschaftNotify, shown;
    if (!shell || typeof shell.notify !== "function") { notifFallback(n); return; }
    try { shown = shell.notify(n.title, n.lines.join("\n"), n.tag); }
    catch (e) { notifFallback(n); return; }
    Promise.resolve(shown).then(function (ok) { if (ok !== true) notifFallback(n); }, function () { notifFallback(n); });
  }
  function notifFallback(n) {
    try {
      if (window.Notification && window.Notification.permission === "granted") {
        var b = new window.Notification(n.title, { body: n.lines.join("\n"), tag: n.tag });
        b.onclick = function () { window.focus(); b.close(); n.go(); };
        return;
      }
    } catch (e) { /* a browser that notifies only through a service worker */ }
    if (doc.hidden) apHeld.push(n);
    else notifToast(n);
  }
  function notifToast(n) {
    if (!window.WsToast) return;
    window.WsToast.show([n.title].concat(n.lines).join(" · "), { kind: "notice", onClick: n.go });
  }
  function notifViewed(id) { return id === rid && !doc.hidden && (!doc.hasFocus || doc.hasFocus()); }
  function notifGo(id) {
    if (id === rid) return;
    saveDraft();
    go("/s/" + encodeURIComponent(id));
  }
  function apKey(r) { return r.rid + "\n" + r.tool + "\n" + r.args; }
  function apRows(el) {
    return q("[data-ap]", el).map(function (row) {
      var g = row.closest(".rws, .project"), nm = g && g.querySelector(".nm, .pname");
      return { rid: row.getAttribute("data-rid") || "", tool: row.getAttribute("data-ap-tool") || "", args: row.getAttribute("data-ap-args") || "", project: nm ? nm.textContent : "" };
    });
  }
  // Approval baselines survive reconnects.
  function apScan(el, name, baseline) {
    // A framed page's shell notifies, from its rail.
    if (!el || framed) return;
    var now = {}, fresh = [];
    apRows(el).forEach(function (r) {
      var k = apKey(r);
      if (apSeen && !apSeen[k] && !now[k]) fresh.push(r);
      now[k] = true;
    });
    apSeen = now;
    apHeld = apHeld.filter(function (n) { return n.keep(now); });
    fresh.forEach(apNotify);
  }
  // apText is a wait's notification: the session in the title; the tool,
  // its arguments, and (away from the daemon's machine) where to answer in
  // the body's lines.
  function apText(r) {
    var lines = [toolLabel(r.tool) + (r.tool && r.args ? " · " : "") + r.args];
    if (!root.hasAttribute("data-sysopen")) lines.push(wsT("js.notif.lan"));
    return { title: wsT("js.notif.title", (r.project ? r.project + "/" : "") + r.rid), lines: lines.filter(Boolean) };
  }
  function apNotify(r) {
    if (notifViewed(r.rid)) return;
    var t = apText(r), k = apKey(r);
    notifDeliver({ title: t.title, lines: t.lines, tag: "ws-approval:" + k, go: function () { notifGo(r.rid); }, keep: function (now) { return !!now[k]; } });
  }
  doc.addEventListener("visibilitychange", function () {
    if (doc.hidden) return;
    var held = apHeld;
    apHeld = [];
    held.forEach(notifToast);
  });
  if (hostedPage) {
    doc.addEventListener("click", function (e) {
      var t = e.target;
      if (t && t.closest && t.closest("#csend")) notifAsk();
    });
  }
  // --- user-directed alerts (call_user / alarms) -------------------------------
  // Lazy-loads the TypeScript user-alert module (window.wsUserAlertModule) and
  // queues early reconnect/replay events until it resolves so no alert is lost.
  var userAlertApi = null, userAlertLoading = null, userAlertQueue = [], userAlertClickBound = false;
  function userAlertGo(sessionId, topic) {
    var t = typeof topic === "string" ? topic.trim() : "";
    if (!sessionId) return;
    if (t) {
      if (!shell && sessionId === rid && typeof focusTopicNote === "function") {
        // Same-session alert jump: reveal the topic only, never open its note editor.
        focusTopicNote(t, { revealOnly: true });
        return;
      }
      if (sessionId !== rid) saveDraft();
      go("/s/" + encodeURIComponent(sessionId) + "#ws-topic=" + encodeURIComponent(t));
      return;
    }
    notifGo(sessionId);
  }
  function userAlertBindNativeClick() {
    if (userAlertClickBound || framed || window.werkschaftSecondary === true) return;
    var bridge = window.werkschaftNotify;
    if (!bridge || typeof bridge.onClick !== "function") return;
    userAlertClickBound = true;
    bridge.onClick(userAlertClick);
  }
  function userAlertFlush(api) {
    var pending = userAlertQueue;
    userAlertQueue = [];
    pending.forEach(function (item) {
      if (item.kind === "alert") api.receiveAlert(item.payload);
      else if (item.kind === "dismiss") api.handleRemoteDismiss(item.alertId);
      else if (item.kind === "reopen") api.reopenSilent(item.payload);
      else if (item.kind === "command") api.handleCommandUpdate(item.payload);
      else if (item.kind === "click") api.handleNotificationClick(item.payload);
    });
  }
  function reportUserAlertMeta(meta) {
    var sm = window.WsCompanion && window.WsCompanion.stateMachine;
    if (sm && typeof sm.reportMetadata === "function") sm.reportMetadata({ alerts: meta });
  }
  function userAlertEnsure() {
    if (framed || window.werkschaftSecondary === true) return null;
    userAlertBindNativeClick();
    if (userAlertApi) return userAlertApi;
    if (userAlertLoading || !window.wsUserAlertModule) return null;
    userAlertLoading = import(window.wsUserAlertModule).then(function (mod) {
      userAlertLoading = null;
      if (!mod || typeof mod.mountUserAlerts !== "function") { userAlertQueue = []; return; }
      userAlertApi = mod.mountUserAlerts({ navigate: userAlertGo, localViewer: root.hasAttribute("data-sysopen"), onMetadata: reportUserAlertMeta });
      userAlertFlush(userAlertApi);
    }).catch(function () {
      userAlertLoading = null;
      userAlertQueue = [];
    });
    return null;
  }
  function userAlertReceive(ev) {
    if (framed || window.werkschaftSecondary === true) return;
    var api = userAlertEnsure();
    if (api) api.receiveAlert(ev);
    else userAlertQueue.push({ kind: "alert", payload: ev });
  }
  function userAlertReopen(payload) {
    var api = userAlertEnsure();
    if (api) api.reopenSilent(payload);
    else userAlertQueue.push({ kind: "reopen", payload: payload });
  }
  function userAlertCommandUpdate(payload) {
    var api = userAlertEnsure();
    if (api) api.handleCommandUpdate(payload);
    else userAlertQueue.push({ kind: "command", payload: payload });
  }
  function userAlertRemoteDismiss(alertId) {
    if (framed || window.werkschaftSecondary === true) return;
    var api = userAlertEnsure();
    if (api) api.handleRemoteDismiss(alertId);
    else userAlertQueue.push({ kind: "dismiss", alertId: alertId });
  }
  function userAlertClick(payload) {
    if (framed || window.werkschaftSecondary === true || !payload) return;
    var tag = typeof payload.tag === "string" ? payload.tag : "";
    if (tag.indexOf("ws-call-user:") !== 0) return;
    var api = userAlertEnsure();
    if (api) { api.handleNotificationClick(payload); return; }
    if (window.wsUserAlertModule) {
      userAlertQueue.push({ kind: "click", payload: payload });
      return;
    }
    if (payload.sessionId) userAlertGo(payload.sessionId, payload.topic || "");
    var id = tag.slice("ws-call-user:".length).trim();
    if (id && typeof fetch === "function") {
      fetch("/api/alerts/" + encodeURIComponent(id) + "/dismiss", { method: "POST", credentials: "same-origin" }).catch(function () {});
    }
  }
  // --- topbar alarm history (shell bell) --------------------------------------
  // The shell stream's alert-history {rev} lazy-loads the bell module once and
  // then wakes it; the module refetches only on a new revision.
  var alertHistoryApi = null, alertHistoryLoading = false, alertHistoryRev = null;
  function alertHistoryWake(rev) {
    alertHistoryRev = rev;
    if (alertHistoryApi) { alertHistoryApi.wake(rev); return; }
    var src = root.getAttribute("data-alert-history-module"), btn = doc.getElementById("ah-btn");
    if (alertHistoryLoading || !shell || !src || !btn) return;
    alertHistoryLoading = true;
    import(src).then(function (mod) {
      if (!mod || typeof mod.mountAlertHistory !== "function") return;
      alertHistoryApi = mod.mountAlertHistory({ doc: doc, button: btn, navigate: userAlertGo, reopenSilent: userAlertReopen, translate: wsT });
      alertHistoryApi.wake(alertHistoryRev);
    }).catch(function () {
      alertHistoryLoading = false;
    });
  }
  userAlertBindNativeClick();
  if (!framed && window.werkschaftSecondary !== true && !userAlertClickBound) {
    window.addEventListener("load", userAlertBindNativeClick, { once: true });
  }
  if (typeof daemonReloadToast === "function") {
    var origDaemonReloadToast = daemonReloadToast;
    daemonReloadToast = function () {
      var sm = window.WsCompanion && window.WsCompanion.stateMachine;
      if (sm && typeof sm.reportMetadata === "function") sm.reportMetadata({ "daemon:reloaded": {} });
      else if (sm && typeof sm.reportSignal === "function") sm.reportSignal("daemon:reloaded", {});
      return origDaemonReloadToast.apply(this, arguments);
    };
  }
