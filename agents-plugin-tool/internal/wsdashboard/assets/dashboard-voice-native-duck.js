// Audio ducking bridge/relay and recording duck guard (companion to dashboard-voice-native.js).
(function () {
  "use strict";

  function normalizePercent(value) {
    return typeof value === "number" && Number.isFinite(value) ? Math.max(0, Math.min(100, Math.round(value))) : 15;
  }
  function duckToken(result) {
    var token = typeof result === "number" ? result : result && result.ok === true && result.token;
    return Number.isInteger(token) && token > 0 ? token : null;
  }
  function duckNoop() { return { ok: false, token: null }; }
  // A failed optional bridge must never interrupt capture or restoration.
  function duckCall(bridge, op, value) {
    try { return Promise.resolve(bridge[op](value)).catch(duckNoop); }
    catch (e) { return Promise.resolve(duckNoop()); }
  }

  function createAudioDuck(opts) {
    opts = opts || {};
    var win = opts.window || window, doc = opts.document || win.document;
    var isTop = typeof opts.isTop === "boolean" ? opts.isTop : win.top === win;
    var setT = opts.setTimeout || function (fn, ms) { return setTimeout(fn, ms); };
    var clearT = opts.clearTimeout || function (id) { clearTimeout(id); };
    var pending = new Map(), reqId = 0, serial = 0, owner = null, observer = null, destroyed = false;
    var origin = win.location && win.location.origin;
    function duckGated() {
      var caps = win.WsDesktopCaps;
      return !!(caps && caps.present() && !caps.has("audio-duck.v1"));
    }
    function getBridge() { return !duckGated() && win.werkschaftAudioDuck; }
    function clearOwner() {
      owner = null;
      if (observer) observer.forEach(function (item) { item.disconnect(); });
      observer = null;
    }
    function alive(record) {
      var iframe = record.iframe;
      try { return !!(record.frames.every(function (frame) { return frame.isConnected && frame.parentNode; }) && iframe.contentWindow === record.source && !record.source.closed); }
      catch (e) { return false; }
    }
    function checkOwner() {
      if (!owner || alive(owner)) return;
      var dead = owner;
      clearOwner();
      if (dead.token !== null) duckCall(dead.bridge, "restore", dead.token);
    }
    function watchOwningFrame(record) {
      if (typeof win.MutationObserver !== "function") return;
      observer = [];
      record.documents.forEach(function (document) {
        var target = document.body || document.documentElement;
        if (!target) return;
        var item = new win.MutationObserver(checkOwner);
        item.observe(target, { childList: true, subtree: true });
        observer.push(item);
      });
    }
    function findChildFrame(source) {
      if (!source || source === win || !doc || !doc.querySelectorAll) return null;
      function search(document, ancestors, documents) {
        var frames = document.querySelectorAll("iframe");
        for (var i = 0; i < frames.length; i++) {
          try {
            var chain = ancestors.concat([frames[i]]);
            if (frames[i].contentWindow === source) {
              return { iframe: frames[i], frames: chain, documents: documents };
            }
            // Cross-origin documents are inaccessible and never traversed.
            var child = frames[i].contentDocument;
            if (child && child.querySelectorAll) {
              var found = search(child, chain, documents.concat([child]));
              if (found) return found;
            }
          } catch (e) {}
        }
        return null;
      }
      return search(doc, [], [doc]);
    }
    function invoke(op, value, record) {
      var bridge = getBridge();
      if (!bridge || destroyed) return Promise.resolve(duckNoop());
      checkOwner();
      if (op !== "duck") {
        if (op === "restore" && owner && owner.token === value) clearOwner();
        return duckCall(bridge, op, value);
      }
      var gen = ++serial;
      if (record) {
        clearOwner();
        record.token = null;
        record.bridge = bridge;
        owner = record;
        watchOwningFrame(record);
      }
      return duckCall(bridge, op, normalizePercent(value)).then(function (result) {
        var token = duckToken(result);
        if (token !== null) {
          // Retain the request's owner even when it detached before IPC replied.
          if (destroyed || gen !== serial || (record && (owner !== record || !alive(record)))) {
            duckCall(bridge, "restore", token);
            if (owner === record) clearOwner();
            return duckNoop();
          }
          if (record) record.token = token;
          else clearOwner();
        } else if (record && owner === record) clearOwner();
        return result;
      });
    }
    function settle(id, result) {
      var entry = pending.get(id);
      if (!entry) return;
      pending.delete(id);
      clearT(entry.timer);
      entry.resolve(result);
    }
    function request(op, value) {
      if (destroyed) return Promise.resolve(duckNoop());
      if (isTop) return invoke(op, value);
      return new Promise(function (resolve) {
        var id = ++reqId;
        var payload = { wsAudioDuckRelay: true, reqId: id, op: op };
        payload[op === "duck" ? "percent" : "token"] = value;
        pending.set(id, { resolve: resolve, timer: setT(function () { settle(id, duckNoop()); }, opts.timeoutMs || 10000) });
        try { win.top.postMessage(payload, origin || "*"); }
        catch (e) { settle(id, duckNoop()); }
      });
    }
    function onMessage(ev) {
      if (destroyed || !ev || !ev.data || ev.data.wsAudioDuckRelay !== true || (origin && ev.origin !== origin)) return;
      var msg = ev.data;
      if (!isTop) {
        if (ev.source === win.top && msg.type === "reply") settle(msg.reqId, msg.result);
        return;
      }
      var iframe = findChildFrame(ev.source);
      if (!iframe || ["duck", "heartbeat", "restore"].indexOf(msg.op) < 0) return;
      var record = msg.op === "duck" ? iframe : null;
      if (record) record.source = ev.source;
      invoke(msg.op, msg.op === "duck" ? msg.percent : msg.token, record).then(function (result) {
        try { ev.source.postMessage({ wsAudioDuckRelay: true, type: "reply", reqId: msg.reqId, result: result }, origin || "*"); } catch (e) {}
      });
    }
    function releaseOwner() {
      serial++;
      if (owner && owner.token !== null) duckCall(owner.bridge, "restore", owner.token);
      clearOwner();
    }
    if (win.addEventListener) {
      win.addEventListener("message", onMessage);
      ["pagehide", "beforeunload", "blur"].forEach(function (name) { win.addEventListener(name, releaseOwner); });
    }
    return {
      available: function () { return !destroyed && (isTop ? !!getBridge() : !!win.top); },
      duck: function (percent) { return request("duck", percent); },
      heartbeat: function (token) { return request("heartbeat", token); },
      restore: function (token) { return request("restore", token); },
      destroy: function () {
        if (destroyed) return;
        destroyed = true;
        if (owner && owner.token !== null) duckCall(owner.bridge, "restore", owner.token);
        clearOwner();
        if (win.removeEventListener) {
          win.removeEventListener("message", onMessage);
          ["pagehide", "beforeunload", "blur"].forEach(function (name) { win.removeEventListener(name, releaseOwner); });
        }
        pending.forEach(function (entry, id) { settle(id, duckNoop()); });
      }
    };
  }

  function createDuckGuard(opts, getPercent, isRecording) {
    opts = opts || {};
    var win = opts.win || opts.window || window, doc = opts.doc || opts.document || win.document;
    var transport = opts.bridge || opts.audioDuck || win.WsVoiceAudioDuck;
    var readPercent = getPercent || opts.getPercent;
    var checkRecording = isRecording || opts.isRecording;
    var setI = opts.setInterval || function (fn, ms) { return win.setInterval(fn, ms); };
    var clearI = opts.clearInterval || function (id) { win.clearInterval(id); };
    var duckGen = 0, activeToken = null, hbTimer = null, destroyed = false;
    function clearHeartbeat() {
      if (hbTimer !== null) clearI(hbTimer);
      hbTimer = null;
    }
    function release() {
      duckGen++;
      clearHeartbeat();
      if (activeToken === null) return;
      var token = activeToken;
      activeToken = null;
      duckCall(transport, "restore", token);
    }
    function engage() {
      var percent = normalizePercent(readPercent());
      if (destroyed || percent >= 100 || !checkRecording()) return;
      var myGen = ++duckGen;
      clearHeartbeat();
      duckCall(transport, "duck", percent).then(function (result) {
        var token = duckToken(result);
        if (token === null) return;
        if (destroyed || myGen !== duckGen || !checkRecording()) {
          duckCall(transport, "restore", token);
          return;
        }
        activeToken = token;
        hbTimer = setI(function () {
          if (myGen === duckGen && checkRecording() && activeToken === token) duckCall(transport, "heartbeat", token);
        }, opts.heartbeatMs || 5000);
      });
    }
    function onVisibility() { if (doc.hidden) release(); }
    if (doc && doc.addEventListener) doc.addEventListener("visibilitychange", onVisibility);
    if (win.addEventListener) {
      win.addEventListener("pagehide", release);
      win.addEventListener("beforeunload", release);
    }
    return {
      engage: engage, release: release,
      destroy: function () {
        if (destroyed) return;
        destroyed = true;
        release();
        if (doc && doc.removeEventListener) doc.removeEventListener("visibilitychange", onVisibility);
        if (win.removeEventListener) {
          win.removeEventListener("pagehide", release);
          win.removeEventListener("beforeunload", release);
        }
      }
    };
  }

  var defaultDuck = null;
  function ensureDuck() { return defaultDuck || (defaultDuck = createAudioDuck()); }
  window.WsVoiceAudioDuck = {
    create: createAudioDuck,
    normalizePercent: normalizePercent,
    createGuard: createDuckGuard,
    available: function () { return ensureDuck().available(); },
    duck: function (percent) { return ensureDuck().duck(percent); },
    heartbeat: function (token) { return ensureDuck().heartbeat(token); },
    restore: function (token) { return ensureDuck().restore(token); }
  };

  if (typeof window !== "undefined" && typeof document !== "undefined" && !window.__wsVoiceNativeNoAuto) {
    ensureDuck();
  }
})();
