// Meeting UI is independent of composer dictation; snapshots own all display timing.
(function () {
  "use strict";
  var labels = {
    start: "js.voice.meeting.start",
    settings: "js.settings.title",
    end: "js.voice.meeting.end",
    title: "js.voice.meeting.title",
    elapsed: "js.voice.meeting.elapsed",
    turns: "js.voice.meeting.turns",
    speakers: "js.voice.meeting.speakers",
    pause: "js.voice.meeting.pause",
    resume: "js.voice.meeting.resume",
    stop: "js.voice.meeting.stop",
    listening: "js.voice.meeting.listening",
    ended_elsewhere: "js.voice.meeting.ended_elsewhere",
    unavailable: "js.voice.meeting.unavailable",
    saturated: "js.voice.meeting.saturated",
    error: "js.voice.meeting.error"
  };
  function call(bridge, op, token) {
    try { return Promise.resolve(bridge && bridge[op] ? bridge[op](token) : null).catch(function () { return null; }); }
    catch (e) { return Promise.resolve(null); }
  }
  // Preload exposes the bridge only on the top window. Relay only for attached,
  // same-origin descendants, and bind heartbeat/stop to that frame's token.
  function createIndicator(win, doc) {
    var top = win.top === win, origin = win.location.origin, owner = null, observers = [];
    var serial = 0, next = 0, pending = new Map(), dead = false;
    function bridge() {
      var caps = win.WsDesktopCaps;
      return !(caps && caps.present() && !caps.has("meeting-recording.v1")) && win.werkschaftMeetingRecording;
    }
    function alive(record) {
      try { return record.frames.every(function (f) { return f.isConnected && f.parentNode; }) && record.iframe.contentWindow === record.source && !record.source.closed; }
      catch (e) { return false; }
    }
    function clearOwner() {
      observers.forEach(function (o) { o.disconnect(); }); observers = [];
      if (owner) owner.frames.forEach(function (f) { f.removeEventListener("load", releaseOwner); });
      owner = null;
    }
    function releaseOwner() {
      serial++;
      if (owner && owner.token) call(owner.bridge, "stop", owner.token);
      clearOwner();
    }
    function find(source) {
      function walk(document, ancestors, documents) {
        var frames = document.querySelectorAll("iframe");
        for (var i = 0; i < frames.length; i++) {
          try {
            var chain = ancestors.concat([frames[i]]);
            if (frames[i].contentWindow === source) return { iframe: frames[i], frames: chain, documents: documents, source: source };
            var child = frames[i].contentDocument;
            var found = child && walk(child, chain, documents.concat([child]));
            if (found) return found;
          } catch (e) {}
        }
        return null;
      }
      return source && source !== win ? walk(doc, [], [doc]) : null;
    }
    function invoke(op, token, record) {
      var api = bridge();
      if (dead || !api) return Promise.resolve(null);
      if (op !== "start") {
        if (record && (!owner || owner.source !== record.source || owner.token !== token)) return Promise.resolve(null);
        if (op === "stop" && owner && owner.token === token) { serial++; clearOwner(); }
        return call(api, op, token);
      }
      releaseOwner();
      var gen = ++serial;
      if (record) {
        record.bridge = api; record.token = null; owner = record;
        record.frames.forEach(function (f) { f.addEventListener("load", releaseOwner); });
        if (win.MutationObserver) record.documents.forEach(function (document) {
          var observer = new win.MutationObserver(function () { if (owner === record && !alive(record)) releaseOwner(); });
          observer.observe(document.body || document.documentElement, { childList: true, subtree: true });
          observers.push(observer);
        });
      }
      return call(api, "start").then(function (result) {
        var value = result && result.token;
        if (value && (dead || gen !== serial || (record && (owner !== record || !alive(record))))) {
          call(api, "stop", value); return null;
        }
        if (record && owner === record) { if (value) record.token = value; else clearOwner(); }
        return result;
      });
    }
    function settle(id, result) {
      var entry = pending.get(id);
      if (!entry) return;
      pending.delete(id); win.clearTimeout(entry.timer); entry.resolve(result);
    }
    function request(op, token) {
      if (dead) return Promise.resolve(null);
      if (top) return invoke(op, token);
      return new Promise(function (resolve) {
        var id = ++next;
        pending.set(id, { resolve: resolve, timer: win.setTimeout(function () { settle(id, null); }, 10000) });
        try { win.top.postMessage({ wsMeetingRecordingRelay: true, reqId: id, op: op, token: token }, origin); }
        catch (e) { settle(id, null); }
      });
    }
    function message(ev) {
      var msg = ev.data;
      if (dead || ev.origin !== origin || !msg || msg.wsMeetingRecordingRelay !== true) return;
      if (!top) {
        if (ev.source !== win.top || msg.type !== "reply") return;
        // A delayed start reply after a timeout must not strand an indicator.
        if (!pending.has(msg.reqId) && msg.op === "start" && msg.result && msg.result.token) request("stop", msg.result.token);
        else settle(msg.reqId, msg.result);
        return;
      }
      if (["start", "heartbeat", "stop"].indexOf(msg.op) < 0) return;
      var record = find(ev.source);
      if (!record) return;
      invoke(msg.op, msg.token, record).then(function (result) {
        try { ev.source.postMessage({ wsMeetingRecordingRelay: true, type: "reply", reqId: msg.reqId, op: msg.op, result: result }, origin); } catch (e) {}
      });
    }
    win.addEventListener("message", message);
    win.addEventListener("pagehide", releaseOwner);
    return {
      start: function () { return request("start"); },
      heartbeat: function (token) { return request("heartbeat", token); },
      stop: function (token) { return request("stop", token); },
      destroy: function () {
        releaseOwner(); dead = true;
        win.removeEventListener("message", message); win.removeEventListener("pagehide", releaseOwner);
        pending.forEach(function (entry, id) { settle(id, null); });
      }
    };
  }
  function attach(opts) {
    opts = opts || {};
    var win = opts.window || window, doc = opts.document || win.document, root = doc.documentElement;
    var composer = opts.composer || doc.getElementById("composer"), mic = opts.button || doc.getElementById("cvox");
    if (!composer || !mic) return null;
    var indicator = opts.indicator || defaultIndicator;
    var session = null, established = false, stopping = false, generation = 0, token = null, engaging = false, sessionGeneration = 0;
    var overlay = null, menu = null, notice = null, parts = {}, inert = [], menuGen = 0;
    var reportedMeetingVoice = false;
    function reportMeetingVoice(stage) {
      var voice = win.WsVoiceInput;
      if (!voice || typeof voice.reportVoiceActivity !== "function") return;
      var active = stage === "recording" || stage === "transcribing" || stage === "refining";
      if (!active && !reportedMeetingVoice) return;
      reportedMeetingVoice = active;
      var surf = voice.detectVoiceSurface ? voice.detectVoiceSurface(composer || mic, { window: win, document: doc, fallbackSurface: "main-composer" }) : "main-composer";
      var src = voice.detectVoiceSource ? voice.detectVoiceSource(null, { window: win, document: doc }) : "browser";
      voice.reportVoiceActivity(active ? stage : "idle", { source: src, surface: surf, target: composer || mic, window: win, document: doc });
    }
    var t = opts.t || function (key) { return wsT(labels[key]); };
    function eligible() {
      return root.hasAttribute("data-hosted") && root.hasAttribute("data-sysopen") &&
        !root.hasAttribute("data-child") && !root.hasAttribute("data-handed") &&
        win.isSecureContext === true && /^(localhost|127\.[\d.]+|\[::1\])$/.test(win.location.hostname) && !!(win.navigator.mediaDevices && win.navigator.mediaDevices.getUserMedia);
    }
    function closeMenu() { menuGen++; if (menu) menu.remove(); menu = null; }
    function showNotice(key) {
      if (!notice) { notice = doc.createElement("div"); notice.className = "voice-meeting-notice"; notice.setAttribute("role", "status"); composer.appendChild(notice); }
      notice.textContent = t(key);
    }
    function clearIndicator() {
      generation++; engaging = false;
      if (token !== null) indicator.stop(token);
      token = null;
    }
    function engage() {
      if (token !== null || engaging) return;
      engaging = true;
      var gen = ++generation;
      indicator.start().then(function (result) {
        if (gen !== generation) { if (result && result.token) indicator.stop(result.token); return; }
        engaging = false; token = result && result.token || null;
      });
    }
    function restore() {
      closeMenu(); clearIndicator();
      reportMeetingVoice("idle");
      composer.removeAttribute("data-ws-meeting-active");
      inert.forEach(function (r) { r[0].inert = r[1]; }); inert = [];
      if (overlay) overlay.remove();
      overlay = null; parts = {}; stopping = false;
    }
    function element(tag, cls, text, parent) {
      var node = doc.createElement(tag); node.className = cls;
      if (text) node.textContent = text;
      parent.appendChild(node); return node;
    }
    function makeOverlay() {
      if (overlay) return;
      if (notice) { notice.remove(); notice = null; }
      Array.prototype.forEach.call(composer.children, function (el) { inert.push([el, el.inert]); el.inert = true; });
      composer.setAttribute("data-ws-meeting-active", "1");
      overlay = element("div", "voice-meeting", "", composer);
      overlay.setAttribute("role", "region"); overlay.setAttribute("aria-label", t("title"));
      var stats = element("div", "voice-meeting-stats", "", overlay);
      ["elapsed", "turns", "speakers"].forEach(function (key) {
        var group = element("span", "voice-meeting-stat", "", stats);
        element("span", "voice-meeting-label", t(key), group);
        parts[key] = element("b", "", "", group);
      });
      parts.preview = element("div", "voice-meeting-preview", "", overlay);
      parts.error = element("div", "voice-meeting-error", "", overlay); parts.error.setAttribute("role", "status");
      var actions = element("div", "voice-meeting-actions", "", overlay);
      parts.pause = element("button", "voice-meeting-button", t("pause"), actions); parts.pause.type = "button";
      parts.stop = element("button", "voice-meeting-button voice-meeting-stop", t("stop"), actions); parts.stop.type = "button";
      parts.pause.addEventListener("click", function () {
        if (!session || stopping) return;
        if (session.snapshot().state === "active") session.pause();
        else session.resume().catch(function () {});
      });
      parts.stop.addEventListener("click", stop);
      overlay.addEventListener("contextmenu", contextMenu);
      parts.pause.focus();
    }
    function text(node, value) { if (node.textContent !== value) node.textContent = value; }
    function update(view) {
      if (view.state === "ended") {
        restore(); session = null;
        if (view.error === "ended-elsewhere") showNotice("ended_elsewhere");
        return;
      }
      if (view.state === "error" && !established) {
        restore(); showNotice(view.error === "unavailable" ? "unavailable" : "error"); return;
      }
      if (view.state === "idle") { reportMeetingVoice("idle"); return; }
      if (view.state === "active" && !stopping) { established = true; engage(); reportMeetingVoice("recording"); }
      else {
        clearIndicator();
        if (view.state === "starting") reportMeetingVoice(stopping ? "transcribing" : "recording");
        else if (view.state === "active" && stopping) reportMeetingVoice("transcribing");
        else if (view.state === "saturated") reportMeetingVoice("transcribing");
        else reportMeetingVoice("idle");
      }
      makeOverlay();
      var seconds = Math.floor(view.elapsedMs / 1000);
      text(parts.elapsed, String(Math.floor(seconds / 60)).padStart(2, "0") + ":" + String(seconds % 60).padStart(2, "0"));
      text(parts.turns, String(view.utterances));
      text(parts.speakers, view.speakers === null ? "—" : String(view.speakers));
      text(parts.preview, view.latestText || t("listening"));
      if (parts.preview.title !== view.latestText) parts.preview.title = view.latestText;
      text(parts.error, view.state === "saturated" ? t("saturated") : view.error ? t("error") : "");
      parts.error.hidden = !parts.error.textContent;
      text(parts.pause, t(view.state === "active" ? "pause" : "resume"));
      parts.pause.disabled = stopping || view.state === "starting";
      parts.stop.disabled = stopping;
      if (overlay.getAttribute("data-state") !== view.state) overlay.setAttribute("data-state", view.state);
    }
    function stop() {
      closeMenu();
      if (!session || stopping) return;
      stopping = true; clearIndicator(); update(session.snapshot());
      var current = session;
      current.stop().catch(function () {
        if (session !== current) return;
        stopping = false; update(current.snapshot());
      });
    }
    function start() {
      closeMenu();
      if (session || !eligible()) return;
      var chunker = win.WsVoiceChunker;
      if (!chunker || !chunker.createMeetingSession) { showNotice("unavailable"); return; }
      if (win.WsVoiceInput && win.WsVoiceInput.hasActiveRecorderLock()) { showNotice("error"); return; }
      established = false;
      var gen = ++sessionGeneration;
      var current = chunker.createMeetingSession({
        conversation: root.getAttribute("data-rid"), canCapture: eligible,
        onChange: function (view) { if (gen === sessionGeneration && session === current) update(view); },
        onHeartbeat: function () { if (gen === sessionGeneration && session === current && token !== null) indicator.heartbeat(token); }
      });
      session = current;
      current.start().catch(function () { if (session === current && !established) session = null; });
    }
    function contextMenu(e) {
      if (!eligible() || e.defaultPrevented) return;
      e.preventDefault(); closeMenu();
      var gen = menuGen;
      var capabilities = opts.capabilities || function () { return win.WsVoiceInput.discoverCapabilities(); };
      Promise.resolve(capabilities()).then(function (caps) {
        if (gen !== menuGen || !eligible() || !caps.eligible) return;
        menu = doc.createElement("div"); menu.className = "voice-meeting-menu"; menu.setAttribute("role", "menu");
        var action = element("button", "", t(session ? "end" : "start"), menu); action.type = "button"; action.setAttribute("role", "menuitem");
        action.addEventListener("click", session ? stop : start);
        var settings = element("button", "", t("settings"), menu); settings.type = "button"; settings.setAttribute("role", "menuitem");
        settings.addEventListener("click", function () {
          closeMenu();
          if (win.WsVoicePTT && win.WsVoicePTT.openVoiceSettings) win.WsVoicePTT.openVoiceSettings(win, mic);
          else if (typeof win.wsOpenSettings === "function") win.wsOpenSettings("/settings?section=voice", mic);
          else {
            // Meeting-only embeds can omit PTT and the shell settings helper.
            var target = "/settings?section=voice";
            var origin = (win.location && win.location.origin) || "";
            var href = origin ? origin + target : target;
            var isFramed = false;
            try { isFramed = !!(win.parent && win.parent !== win); } catch (e) {}
            if (isFramed && win.parent && typeof win.parent.postMessage === "function") {
              win.parent.postMessage({ wsShell: "nav", href: href }, origin || "*");
            } else if (win.location) win.location.href = target;
          }
        });
        menu.style.left = Math.max(4, Math.min(e.clientX, win.innerWidth - 240)) + "px";
        menu.style.bottom = Math.max(4, win.innerHeight - e.clientY) + "px";
        doc.body.appendChild(menu); action.focus();
      }).catch(function () {});
    }
    function outside(e) { if (menu && !menu.contains(e.target)) closeMenu(); }
    function key(e) {
      if (!menu) return;
      if (e.key === "Escape") {
        e.preventDefault(); closeMenu();
        (overlay ? parts.pause : mic).focus();
        return;
      }
      if (!menu.contains(e.target)) return;
      var items = Array.prototype.slice.call(menu.querySelectorAll('[role="menuitem"]'));
      var index = items.indexOf(doc.activeElement);
      if (e.key === "ArrowDown") index = (index + 1) % items.length;
      else if (e.key === "ArrowUp") index = (index + items.length - 1) % items.length;
      else if (e.key === "Home") index = 0;
      else if (e.key === "End") index = items.length - 1;
      else if (e.key === "Tab") { closeMenu(); return; }
      else return;
      e.preventDefault(); items[index].focus();
    }
    function pagehide() {
      sessionGeneration++;
      closeMenu();
      if (session) session.pagehide();
      session = null; restore();
    }
    mic.addEventListener("contextmenu", contextMenu);
    doc.addEventListener("pointerdown", outside); doc.addEventListener("keydown", key);
    win.addEventListener("pagehide", pagehide);
    return {
      reset: pagehide,
      destroy: function () {
        pagehide(); if (notice) notice.remove();
        mic.removeEventListener("contextmenu", contextMenu);
        doc.removeEventListener("pointerdown", outside); doc.removeEventListener("keydown", key);
        win.removeEventListener("pagehide", pagehide);
      }
    };
  }
  var defaultIndicator = createIndicator(window, document);
  window.WsVoiceMeeting = { attach: attach, createIndicator: createIndicator };
  var attached = attach();
  if (attached && typeof onSessionReset === "function") onSessionReset(attached.reset);
})();
