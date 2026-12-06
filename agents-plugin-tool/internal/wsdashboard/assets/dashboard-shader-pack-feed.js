// Shared, lazy ShaderPack transport for dashboard slots.
(function () {
  var frame = typeof window !== "undefined" ? window : null, W = frame;
  function expose(api) {
    if (frame) frame.WsShaderPackFeed = api;
    if (W) W.WsShaderPackFeed = api;
    if (typeof module !== "undefined" && module.exports) module.exports = api;
  }
  if (W && W.WsShaderPackFeed) { expose(W.WsShaderPackFeed); return; }
  try {
    if (W && W.top) {
      if (W.top.WsShaderPackFeed) { expose(W.top.WsShaderPackFeed); return; }
      W = W.top;
    }
  } catch (_) {}

  var listeners = new Set(), snapshot = null, flight = null, loads = new Map();
  var acquired = 0, channel = null, stream = null, broadcastPending = false, catalogEpoch = 0;
  function notify(value) {
    listeners.forEach(function (listener) { try { listener(value); } catch (_) {} });
  }
  function backgroundRefresh() { catalogEpoch++; fetchCatalog(false).catch(function () {}); }
  function ensureCatalog() { if (!snapshot) fetchCatalog(false).catch(function () {}); }
  function newChannel() {
    try { if (W && W.BroadcastChannel) return new W.BroadcastChannel("ws-shader-pack-catalog"); } catch (_) {}
    return null;
  }
  function broadcast() {
    var target = channel || newChannel();
    if (!target) return;
    try { target.postMessage({type:"catalog"}); } catch (_) {}
    if (target !== channel) target.close();
  }
  function reconcileChannel() {
    if (listeners.size || acquired) {
      if (!channel) {
        channel = newChannel();
        if (channel) channel.onmessage = backgroundRefresh;
      }
    } else if (channel) {
      channel.close(); channel = null;
    }
  }
  var retry = null, retryDelay = 1000, reconnect = false;
  function reconcileStream() {
    if (!acquired || !snapshot || snapshot.devFolders <= 0) {
      if (retry !== null) { W.clearTimeout(retry); retry = null; }
      var previous = stream; stream = null;
      // Closing CONNECTING sockets produces a browser console error. Retire
      // ownership now and close after the handshake, without consuming events.
      if (previous) {
        if (previous.readyState === 0) previous.onopen = function () { previous.close(); };
        else previous.close();
      }
      retryDelay = 1000; reconnect = false;
      return;
    }
    if (stream || retry !== null || !W || !W.WebSocket) return;
    var source;
    function drop() {
      if (source && stream !== source) return;
      stream = null;
      if (source) source.close();
      reconnect = true;
      retry = W.setTimeout(function () { retry = null; reconcileStream(); }, retryDelay);
      retryDelay = Math.min(30000, retryDelay * 2);
    }
    try {
      source = new W.WebSocket((W.location.protocol === "https:" ? "wss://" : "ws://") + W.location.host + "/api/scenery/packs/events");
    } catch (_) { drop(); return; }
    stream = source;
    source.onmessage = function (e) {
      if (stream !== source) return;
      var message;
      try { message = JSON.parse(e.data); } catch (_) { return; }
      if (!message || typeof message.event !== "string") return;
      if (message.event === "ping") {
        try { source.send('{"event":"pong"}'); } catch (_) { drop(); }
        return;
      }
      var event = message.data;
      if (!event || typeof event !== "object" || Array.isArray(event)) return;
      if (message.event === "scenery-pack") {
        // Revision files are a delta, never an inventory. Keep the old snapshot
        // on failure; a later catalog event or reconnect reconciles it.
        catalogEpoch++;
        fetchCatalog(false).then(function (catalog) {
          if (catalog.packs.some(function (entry) {
            return entry.id === event.id && entry.rev === event.rev && entry.layer === event.layer;
          })) notify({type:"revision", event:event});
        }).catch(function () {});
      } else if (message.event === "scenery-pack-error") {
        notify({type:"error", event:event});
      } else if (message.event === "scenery-pack-catalog") backgroundRefresh();
    };
    source.onerror = source.onclose = drop;
    source.onopen = function () {
      if (stream !== source) return;
      retryDelay = 1000;
      if (reconnect) { reconnect = false; backgroundRefresh(); }
    };
  }
  function responseOK(response, id, moved) {
    if (response.ok) return response;
    if (response.status === 409 && id) moved();
    return Promise.resolve().then(function () { return response.json(); }).catch(function () { return null; }).then(function (body) {
      var message = body && body.error || "Shader pack request failed (" + response.status + ")";
      throw new Error(id ? "Shader pack " + id + ": " + message : message);
    });
  }
  function fetchCatalog(publicRefresh) {
    if (publicRefresh) broadcastPending = true;
    if (flight) return flight;
    function request() {
      var epoch = catalogEpoch;
      return Promise.resolve().then(function () {
        return W.fetch("/api/scenery/packs", {cache:"no-store"});
      }).then(function (response) { return responseOK(response); }).then(function (response) {
        return response.json();
      }).then(function (catalog) {
        // An event can overtake an in-flight response. Keep the shared flight,
        // but fetch again before publishing so its waiters see fresh inventory.
        if (epoch !== catalogEpoch) return request();
        snapshot = catalog;
        reconcileStream();
        notify({type:"catalog", catalog:catalog});
        if (broadcastPending) broadcast();
        return catalog;
      }, function (error) {
        if (epoch !== catalogEpoch) return request();
        throw error;
      });
    }
    flight = request().finally(function () { flight = null; broadcastPending = false; });
    return flight;
  }
  function decodeImage(blob) {
    if (W.createImageBitmap) return W.createImageBitmap(blob, {premultiplyAlpha:"none", colorSpaceConversion:"none"});
    return new Promise(function (resolve, reject) {
      var url = W.URL.createObjectURL(blob), image;
      function finish(error) {
        W.URL.revokeObjectURL(url);
        if (error) reject(error); else resolve(image);
      }
      try {
        image = new W.Image();
        image.onload = function () { finish(); };
        image.onerror = function () { finish(new Error("Shader pack image failed to decode")); };
        image.src = url;
      } catch (error) { finish(error); }
    });
  }
  function load(entry) {
    var id = entry.id, rev = entry.rev, layer = entry.layer, cached = loads.get(id), inventory = JSON.stringify(entry.files.slice().sort());
    if (cached && cached.rev === rev && cached.layer === layer && cached.inventory === inventory) return cached.promise;
    var base = "/api/scenery/packs/" + encodeURIComponent(id), query = "?rev=" + encodeURIComponent(rev);
    var refreshed = false;
    function moved() { if (!refreshed) { refreshed = true; backgroundRefresh(); } }
    function get(path) {
      return Promise.resolve().then(function () { return W.fetch(path + query); }).then(function (response) {
        return responseOK(response, id, moved);
      });
    }
    var files = entry.files.slice(), record = {rev:rev, layer:layer, inventory:inventory, promise:null};
    record.promise = get(base + "/shader-pack.json").then(function (response) { return response.text(); }).then(function (manifestText) {
      var result = {id:id, layer:layer, rev:rev, manifest:JSON.parse(manifestText), manifestText:manifestText, text:{}, images:{}};
      return Promise.all(files.filter(function (file) { return file !== "shader-pack.json"; }).map(function (file) {
        return get(base + "/files/" + encodeURIComponent(file)).then(function (response) {
          if (/\.(png|webp)$/.test(file)) {
            return response.blob().then(decodeImage).then(function (image) { result.images[file] = image; });
          }
          return response.text().then(function (text) { result.text[file] = text; });
        });
      })).then(function () { return result; });
    }).catch(function (error) {
      if (loads.get(id) === record) loads.delete(id);
      throw error;
    });
    // Identical bytes can move between layers; keep the source identity current.
    loads.set(id, record);
    return record.promise;
  }
  function subscribe(listener) {
    var entry = function (value) { listener(value); };
    listeners.add(entry);
    reconcileChannel(); ensureCatalog();
    var released = false;
    return function () {
      if (released) return;
      released = true; listeners.delete(entry); reconcileChannel();
    };
  }
  function acquire() {
    acquired++; reconcileChannel(); reconcileStream(); ensureCatalog();
    var released = false;
    return function () {
      if (released) return;
      released = true; acquired--; reconcileStream(); reconcileChannel();
    };
  }
  expose({
    resolve:function (slot, scene) {
      ensureCatalog();
      if (!snapshot) return undefined;
      return snapshot.packs.find(function (entry) { return entry.id === scene && entry.slots.indexOf(slot) >= 0; }) || null;
    },
    load:load,
    refresh:function () { return fetchCatalog(true); },
    subscribe:subscribe,
    acquire:acquire,
    catalog:function () { return snapshot; }
  });
})();
