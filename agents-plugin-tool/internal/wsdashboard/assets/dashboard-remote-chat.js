  // Shell-owned state stays mounted while session frames swap.
  var mountedRemoteChat = null, remoteChatMount = null, remoteRailDrag = null;
  var remoteBindingByRid = new Map(), remoteBindingRevision = 0, remoteBindingBusy = new Set();
  var rcScrim = shell && $("rc-scrim");
  var rcDrawer = shell && $("rc-drawer"), rcHost = shell && $("rc-drawer-host");
  var rcTrigger = shell && $("rc-trigger-btn"), rcBadge = shell && $("rc-trigger-badge");
  function applyRailRemoteMarks() {
    if (!shell || !remoteBindingByRid || !railEl) return;
    var boundLabel = wsT("js.remote.rail.bound");
    q(".rs[data-rid]", railEl).forEach(function (row) {
      var binding = remoteBindingByRid.get(row.getAttribute("data-rid")) || "unbound";
      if (row.getAttribute("data-remote-binding") !== binding) row.setAttribute("data-remote-binding", binding);
      var hiw = row.querySelector(".hiw");
      if (!hiw) return;
      var dot = hiw.querySelector(".remote-dot");
      if (binding === "remote_bound") {
        if (!dot) {
          dot = mk("span", "remote-dot");
          dot.setAttribute("role", "img");
          hiw.appendChild(dot);
        }
        if (dot.getAttribute("title") !== boundLabel) dot.setAttribute("title", boundLabel);
        if (dot.getAttribute("aria-label") !== boundLabel) dot.setAttribute("aria-label", boundLabel);
      } else if (dot) {
        dot.remove();
      }
    });
    if (rp && rp.kind === "row" && rp.P && rp.P.remoteSync) rp.P.remoteSync();
  }
  function rcDirectory(entries) {
    var next = new Map();
    (entries || []).forEach(function (entry) {
      if (entry && typeof entry.session_reply_id === "string" && ["remote_bound", "local_only", "unbound"].indexOf(entry.binding_mode) >= 0) next.set(entry.session_reply_id, entry.binding_mode);
    });
    remoteBindingByRid = next;
    remoteBindingRevision++;
    applyRailRemoteMarks();
    rcNotify();
  }
  var rcObservers = new Set(), rcRefreshPromise = null;
  function rcNotify() { rcObservers.forEach(function (fn) { fn(); }); }
  function rcRefreshDirectory(force) {
    if (typeof window.wsIsLocalViewer !== "function" || !window.wsIsLocalViewer(typeof doc !== "undefined" ? doc : undefined)) return Promise.resolve();
    if (!force && rcRefreshPromise) return rcRefreshPromise;
    var startRev = remoteBindingRevision;
    var pending = fetch("/api/remote/sessions", { credentials: "same-origin", cache: "no-store" }).then(function (response) {
      if (!response.ok) throw new Error("Directory request refused");
      return response.json();
    }).then(function (body) {
      if (Array.isArray(body && body.entries) && remoteBindingRevision === startRev) rcDirectory(body.entries);
    }).catch(function () {}).finally(function () {
      if (rcRefreshPromise === pending) rcRefreshPromise = null;
    });
    rcRefreshPromise = pending;
    return pending;
  }
  window.wsRemoteBinding = {
    get: function (id) { return remoteBindingByRid.get(id); },
    observe: function (fn, signal) {
      rcObservers.add(fn);
      signal?.addEventListener("abort", function () { rcObservers.delete(fn); }, { once: true });
      return function () { rcObservers.delete(fn); };
    },
    refresh: rcRefreshDirectory,
    set: rcSetBinding
  };
  function rcReport() { toast(wsT("js.remote.error")); }
  function rcLoad() {
    if (!shell || !rcHost || !window.wsRemoteChatModule) return Promise.reject(new Error("Remote chat module unavailable"));
    if (remoteChatMount) return remoteChatMount;
    rcHost.setAttribute("aria-busy", "true");
    rcHost.textContent = wsT("js.remote.loading");
    var loadedModule;
    remoteChatMount = import(window.wsRemoteChatModule).then(function (module) {
      loadedModule = module;
      var strings = {}, prefix = "js.remote.text.";
      Object.keys(window.wsI18n.t).forEach(function (key) {
        if (key.indexOf(prefix) === 0) strings[key.slice(prefix.length)] = window.wsI18n.t[key];
      });
      rcHost.textContent = "";
      rcHost.removeAttribute("aria-busy");
      return module.bootstrapDesktopRemoteChat(rcHost, {
        locale: window.wsI18n.lang, strings: strings, onClose: function () { rcSetOpen(false); },
        onUnreadChange: function (count) { rcBadge.textContent = String(count); rcBadge.hidden = !count; },
        onLocalDirectoryChange: rcDirectory
      });
    }).then(function (mounted) {
      mountedRemoteChat = mounted;
      mounted.setVisible(!rcDrawer.hidden);
      mounted.setRailDragState(remoteRailDrag);
      return mounted;
    }).catch(function (error) {
      remoteChatMount = null;
      rcHost.removeAttribute("aria-busy");
      var text = [error && error.name, error && error.message, typeof error === "string" ? error : ""].join(" ");
      var offline = navigator.onLine === false;
      var kind = loadedModule && loadedModule.classifyBootstrapError
        ? loadedModule.classifyBootstrapError(error, { offline: offline })
        : /indexeddb|quotaexceedederror|securityerror|invalidstateerror|storage|database/i.test(text) ? "storage"
        : offline || /network|offline|fetch|dynamic(?:ally)?[ -]import|dynamically imported module|timeout|timed out|ERR_INTERNET_DISCONNECTED/i.test(text) ? "network" : "init";
      var message = wsT(kind === "storage" ? "js.remote.error.storage" : kind === "network" ? "js.remote.error.network" : "js.remote.error.init");
      rcHost.textContent = "";
      var panel = doc.createElement("div"), label = doc.createElement("p"), retry = doc.createElement("button");
      panel.className = "rc-drawer-error";
      label.textContent = message;
      retry.type = "button";
      retry.textContent = wsT("js.remote.text.다시 시도");
      retry.addEventListener("click", function () { rcLoad().catch(function () {}); });
      panel.appendChild(label); panel.appendChild(retry); rcHost.appendChild(panel);
      toast(message);
      throw error;
    });
    return remoteChatMount;
  }
  function rcSetOpen(open) {
    if (!rcDrawer || !rcTrigger) return;
    var hadFocus = rcDrawer.contains(doc.activeElement);
    rcDrawer.hidden = !open;
    if (rcScrim) rcScrim.hidden = !open;
    rcTrigger.setAttribute("aria-expanded", String(!!open));
    if (mountedRemoteChat) mountedRemoteChat.setVisible(!!open);
    if (open) rcLoad().then(function () {
      if (!rcDrawer.hidden) { var first = rcHost.querySelector("button"); if (first) first.focus(); }
    }).catch(function () {});
    else if (hadFocus) rcTrigger.focus();
  }
  function rcToggle() { if (shell && rcDrawer) rcSetOpen(rcDrawer.hidden); }
  function rcRailPayload(target) {
    if (!shell || !target || !target.closest || target.closest("input, textarea, select, [contenteditable], button:not(.wstog)")) return null;
    var source = target.closest(".rs, .wthd, .wsbar");
    if (!source || !railEl || !railEl.contains(source)) return null;
    var kind = source.classList.contains("rs") ? "session" : source.classList.contains("wthd") ? "branch" : "workspace";
    var box = kind === "session" ? source : source.closest(kind === "branch" ? ".rwt" : ".rws");
    if (!box) return null;
    var rows = kind === "session" ? [source] : q(".rs[data-rid]", box);
    var ids = [];
    rows.forEach(function (row) {
      var id = row.getAttribute("data-rid");
      if (id && !row.classList.contains("stopped") && !row.classList.contains("ended") && !row.classList.contains("archived") && ids.indexOf(id) < 0) ids.push(id);
    });
    var label = kind === "session" && typeof railName === "function" ? railName(source)
      : source.querySelector(kind === "session" ? ".rid" : kind === "branch" ? ".br" : ".nm")?.textContent.trim();
    return ids.length ? { kind: kind, label: label || "", sessionIds: ids } : null;
  }
  function rcStartRailDrag(payload) {
    remoteRailDrag = payload;
    if (mountedRemoteChat) mountedRemoteChat.setRailDragState(payload);
    else rcLoad().catch(function () {});
  }
  function rcEndRailDrag() {
    remoteRailDrag = null;
    if (mountedRemoteChat) mountedRemoteChat.setRailDragState(null);
  }
  // Coordinate hit testing works even while the rail owns pointer capture.
  function rcPointerOver(x, y) {
    var hit = doc.elementFromPoint(x, y);
    if (rcTrigger && hit && rcTrigger.contains(hit)) rcSetOpen(true);
    return mountedRemoteChat ? mountedRemoteChat.moveRailPointer(x, y) : !!(rcDrawer && !rcDrawer.hidden && hit && rcDrawer.contains(hit));
  }
  function rcPointerDrop(x, y) {
    return mountedRemoteChat ? mountedRemoteChat.dropRailPointer(x, y) : false;
  }
  function rcToggleBinding(row) {
    var id = row.getAttribute("data-rid");
    if (!id || remoteBindingBusy.has(id)) return;
    var enabled = remoteBindingByRid.get(id) !== "remote_bound";
    var belongs = mountedRemoteChat && mountedRemoteChat.broker.listConversations().some(function (room) {
      return room.members.some(function (member) {
        return member.session_reply_id === id && mountedRemoteChat.broker.listHosts().some(function (host) { return host.is_local && host.host_id === member.host_id; });
      });
    });
    var binding = enabled ? "remote_bound" : belongs ? "local_only" : "unbound";
    rcSetBinding(id, binding).then(function () {
      toast(wsT(enabled ? "js.remote.rail.enabled" : "js.remote.rail.disabled"));
    }).catch(rcReport);
  }
  function rcSetBinding(id, binding) {
    if (remoteBindingBusy.has(id)) return Promise.reject(new Error("Binding busy"));
    remoteBindingBusy.add(id);
    return fetch("/api/remote/sessions/" + encodeURIComponent(id) + "/binding", {
      method: "PUT", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify({ binding_mode: binding })
    }).then(function (response) {
      if (!response.ok) {
        var error = new Error("Binding update refused");
        error.status = response.status;
        return response.json().catch(function () { return null; }).then(function (body) {
          if (body && body.error && typeof body.error.code === "string") error.code = body.error.code;
          throw error;
        });
      }
      return response.json();
    }).then(function (body) {
      var entry = body.entry;
      if (!entry || typeof entry.session_reply_id !== "string" || !entry.session_reply_id || !["unbound", "local_only", "remote_bound"].includes(entry.binding_mode) ||
          entry.session_reply_id !== id && (binding !== "unbound" || entry.binding_mode !== "unbound")) throw new Error("Invalid binding response");
      if (entry.session_reply_id !== id) remoteBindingByRid.delete(id);
      remoteBindingByRid.set(entry.session_reply_id, entry.binding_mode);
      remoteBindingRevision++;
      applyRailRemoteMarks();
      rcNotify();
      if (mountedRemoteChat) {
        var host = mountedRemoteChat.broker.listHosts().find(function (host) { return host.is_local; });
        if (host) mountedRemoteChat.broker.receive(host.host_id, { v: 1, type: "directory_delta", upsert: [entry], remove: [], ts: new Date().toISOString() }).catch(rcReport);
        if (rcHost.querySelector('.rc-rail-btn[aria-pressed="true"][data-rc-tab="serve"]')) mountedRemoteChat.refreshServe().catch(rcReport);
      }
    }).finally(function () { remoteBindingBusy.delete(id); });
  }
  function rcVisibleModal() {
    if (doc.querySelectorAll) {
      var nodes = doc.querySelectorAll('dialog[open], [aria-modal="true"]:not([hidden])');
      for (var i = 0; i < nodes.length; i++) {
        if (!nodes[i].closest || !nodes[i].closest("[hidden]")) return nodes[i];
      }
      return null;
    }
    var node = doc.querySelector('dialog[open], [aria-modal="true"]:not([hidden])');
    return node && (!node.closest || !node.closest("[hidden]")) ? node : null;
  }
  function rcEscape() {
    if (!rcDrawer || rcDrawer.hidden || rcVisibleModal()) return false;
    rcSetOpen(false);
    return true;
  }
  function rcEditableTarget(target) {
    return !!target && (/^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName) || target.isContentEditable
      || (target.closest && target.closest('[contenteditable="true"], [contenteditable=""]')));
  }
  if (rcScrim) rcScrim.addEventListener("click", function () { rcSetOpen(false); });
  if (shell && rcTrigger) {
    rcTrigger.addEventListener("click", rcToggle);
    doc.addEventListener("keydown", function (event) {
      if (event.defaultPrevented || event.isComposing) return;
      if (event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey && (event.code === "KeyR" || event.key.toLowerCase() === "r")) {
        if (rcEditableTarget(event.target) || rcEditableTarget(doc.activeElement)) return;
        event.preventDefault(); rcToggle();
      } else if (event.key === "Escape" && event.keyCode !== 229 && rcEscape()) {
        event.preventDefault();
      }
    });
    // Initial marks do not load IndexedDB, crypto, or a WebSocket.
    if (typeof window.wsIsLocalViewer === "function" && window.wsIsLocalViewer(doc) && doc.getElementById("rc-trigger-wrap")?.dataset.remoteBridge === "1") rcRefreshDirectory();
  }
