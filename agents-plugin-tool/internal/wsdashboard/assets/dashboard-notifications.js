  // --- notifications -------------------------------------------------------------
  // Only the page that owns the rail notifies (a framed page's shell does),
  // from each read of the rail's rows (the live region, or a hidden tab's
  // held update); a row's first read only sets its baseline. It notifies
  // of three things. A row carries data-ap while its hosted session waits
  // on a tool approval: a wait the read before did not have is one. A
  // top-level session that finished work of its own (data-active), once
  // nothing of it runs any more (no child, background task, or exec job;
  // the server's data-busy), is one, and a child finishing under a busy
  // parent is none. A board question a
  // row's data-asks opened since the read before is one. The viewed
  // session's own, in a tab the user is looking at, is in front of them
  // and is none. One tag per event keeps several open tabs, and the
  // Werkschaft shell, to one notification. A page not on the daemon's
  // machine cannot answer a wait, and its notification says so.
  var apSeen = null, apHeld = [], railNotices = WsRail ? WsRail.notices() : null;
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
  // notifWho is the session as a notification's title names it: its
  // workspace or project, then its reply ID.
  function notifWho(row) {
    var g = row.closest(".rws, .project"), nm = g && g.querySelector(".nm, .pname");
    return (nm ? nm.textContent + "/" : "") + (row.getAttribute("data-rid") || "");
  }
  function apKey(r) { return r.rid + "\n" + r.tool + "\n" + r.args; }
  function apRows(el) {
    return q("[data-ap]", el).map(function (row) {
      var g = row.closest(".rws, .project"), nm = g && g.querySelector(".nm, .pname");
      return { rid: row.getAttribute("data-rid") || "", tool: row.getAttribute("data-ap-tool") || "", args: row.getAttribute("data-ap-args") || "", project: nm ? nm.textContent : "" };
    });
  }
  // apScan reads the rows of el, the region name ("rail", or the index's
  // "sessions", whose rows carry approvals only). baseline (a reconnect's
  // first full rail) records the rail's finishes and questions without
  // notifying, as attention does: a restarted daemon re-derives every
  // row's state, and what happened while the stream was down is not news.
  // Waits keep their baseline across reconnects.
  function apScan(el, name, baseline) {
    // A framed page's shell notifies, from its rail.
    if (!el || framed) return;
    var now = {}, fresh = [], rows = null, events = [];
    apRows(el).forEach(function (r) {
      var k = apKey(r);
      if (apSeen && !apSeen[k] && !now[k]) fresh.push(r);
      now[k] = true;
    });
    apSeen = now;
    if (name === "rail" && railNotices) {
      var list = q(".rs[data-rid]", el);
      rows = {};
      list.forEach(function (row) { rows[row.getAttribute("data-rid")] = row; });
      events = railNotices.read(list, !!baseline);
    }
    apHeld = apHeld.filter(function (n) { return n.keep(now, rows); });
    fresh.forEach(apNotify);
    events.forEach(railNotify);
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
  // railNotify is a rail event's notification (WsRail.notices): a finish
  // names the row's last message, a question how many opened. A held one
  // is dropped once its row is gone, a finished session works again, or
  // every question it names has closed.
  function railNotify(e) {
    if (notifViewed(e.rid)) return;
    var who = notifWho(e.row), title, lines = [], keep;
    if (e.kind === "idle") {
      var source = e.row.querySelector(".drbody"), text = source ? source.getAttribute("data-notify-message") : null;
      // Older rails carry their message in the visible preview instead.
      if (text === null) {
        var msg = e.row.querySelector(".drmsg .s2"), by = msg && msg.querySelector(".who");
        text = msg ? msg.textContent : "";
        if (by && text.indexOf(by.textContent) === 0) text = by.textContent + " · " + text.slice(by.textContent.length);
      }
      // bounded to 200 code points, so an emoji is never cut in half
      var chars = Array.from(text.replace(/\s+/g, " ").trim());
      if (chars.length) lines.push(chars.length > 200 ? chars.slice(0, 199).join("") + "…" : chars.join(""));
      title = wsT("js.notif.idle.title", who);
      keep = function (now, rows) {
        var r = rows ? rows[e.rid] : e.row;
        return !!r && r.getAttribute("data-busy") !== "1" && !r.classList.contains("ended");
      };
    } else {
      lines.push(wsTn("js.notif.ask.body", e.ids.length));
      title = wsT("js.notif.ask.title", who);
      keep = function (now, rows) {
        var r = rows ? rows[e.rid] : e.row, open = r && WsRail.rowAsks(r);
        return !!open && e.ids.some(function (id) { return open.has(id); });
      };
    }
    notifDeliver({ title: title, lines: lines, tag: e.tag, go: function () { notifGo(e.rid); }, keep: keep });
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
        focusTopicNote(t);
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
