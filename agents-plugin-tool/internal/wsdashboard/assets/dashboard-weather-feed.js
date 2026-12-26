// Shared event-driven weather snapshots across dashboard panes.
(function () {
  var W = typeof window !== "undefined" ? window : null;
  function expose(api) {
    if (W) W.WsWeatherFeed = api;
    if (typeof module !== "undefined" && module.exports) module.exports = api;
  }
  if (W && W.WsWeatherFeed) { expose(W.WsWeatherFeed); return; }
  try { if (W && W.top && W.top !== W && W.top.WsWeatherFeed) { expose(W.top.WsWeatherFeed); return; } } catch (_) {}
  function adaptState(state) {
    if (!state || state.enabled === false || state.source === "disabled") return null;
    var out = {};
    function number(key, target, low, high, scale) {
      var value = state[key];
      if (typeof value === "number" && Number.isFinite(value))
        out[target] = Math.max(low, Math.min(high, value * (scale || 1)));
    }
    if (Number.isInteger(state.wmoCode) && state.wmoCode >= 0 && state.wmoCode <= 99) out.wmoCode = state.wmoCode;
    if (typeof state.weather === "string") out.weather = ({cloudy:"overcast",drizzle:"rain",storm:"thunderstorm"})[state.weather] || state.weather;
    number("cloudCover", "coverage", 0, 1, .01);
    number("windSpeed", "windSpeed", 0, 30);
    number("windDirection", "windAngleDeg", -Infinity, Infinity);
    number("snowCover", "snowCover", 0, 1);
    if (state.visibilityKm > 0) number("visibilityKm", "visibilityKm", 0, Infinity);
    if (state.precipitation > 0) number("precipitation", "precipIntensity", 0, 1, .1);
    if (["spring", "summer", "autumn", "winter"].indexOf(state.season) >= 0) out.season = state.season;
    // Provider and offline-solar timestamps carry the active location's clock and
    // RFC3339 offset; pass utcOffsetMin so runtime-blend evaluates Date in that same clock.
    var riseOff, setOff;
    ["sunrise", "sunset"].forEach(function (key) {
      var match = typeof state[key] === "string" && state[key].match(/T(\d{2}):(\d{2})(?::(\d{2}))?(?:(Z)|([+-])(\d{2}):(\d{2}))?/);
      if (match && +match[1] < 24 && +match[2] < 60 && +(match[3] || 0) < 60) {
        out[key + "Hour"] = +match[1] + +match[2] / 60 + +(match[3] || 0) / 3600;
        var off;
        if (match[4] === "Z") off = 0;
        else if (match[5] && +match[6] <= 14 && +match[7] < 60) {
          off = (match[5] === "-" ? -1 : 1) * (+match[6] * 60 + +match[7]);
          if (Math.abs(off) > 840) off = undefined;
        }
        if (key === "sunrise") riseOff = off; else setOff = off;
      }
    });
    if (riseOff !== undefined && setOff !== undefined && riseOff !== setOff && out.sunsetHour !== undefined) {
      out.sunsetHour = ((out.sunsetHour + (riseOff - setOff) / 60) % 24 + 24) % 24;
    }
    var utcOffsetMin = riseOff !== undefined ? riseOff : setOff;
    if (utcOffsetMin !== undefined) out.utcOffsetMin = utcOffsetMin;
    ["tod", "style", "archetype"].forEach(function (key) { if (typeof state[key] === "string") out[key] = state[key]; });
    ["sunriseHour", "sunsetHour", "utcOffsetMin", "precipIntensity", "precipitationIntensity", "precipType", "visibilityKm", "windAngleDeg", "coverage", "haze", "overcast", "fogBoost", "wetness", "sunElevationDeg", "sunAzimuthDeg", "seed", "cloudBaseM"].forEach(function (key) {
      if (typeof state[key] === "number" && Number.isFinite(state[key])) out[key] = state[key];
    });
    return out;
  }
  var listeners = new Set(), snapshot = null, flight = null, revision = 0, channel = null;
  function isLocalViewer() {
    return !!(W && typeof W.wsIsLocalViewer === "function" && W.wsIsLocalViewer(W.document));
  }
  function invalidate() { snapshot = null; revision++; return fetchState(); }
  function storage(e) { if (e.key === "ws.weather.config.changed.v1" || e.key === null) invalidate(); }
  function connect() {
    if (!W || !isLocalViewer()) return;
    W.addEventListener("storage", storage);
    try { if (W.BroadcastChannel) { channel = new W.BroadcastChannel("ws-weather-config"); channel.onmessage = invalidate; } } catch (_) {}
  }
  function disconnect() {
    if (W) W.removeEventListener("storage", storage);
    if (channel) { channel.close(); channel = null; }
  }
  function fetchState() {
    if (!listeners.size || !W || typeof W.fetch !== "function" || !isLocalViewer()) return Promise.resolve(null);
    if (flight) return flight;
    var stamp = revision, tz = "";
    try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch (_) {}
    flight = Promise.resolve().then(function () {
      if (!listeners.size) return null;
      return W.fetch("/api/weather/state" + (tz ? "?tz=" + encodeURIComponent(tz) : ""), {cache:"no-store"});
    }).then(function (r) { return r && r.ok ? r.json() : null; }).then(function (raw) {
      if (stamp !== revision || !listeners.size) return snapshot;
      if (raw) {
        snapshot = {raw:raw, adapted:adaptState(raw), fetchedAt:Date.now()};
        listeners.forEach(function (listener) { listener(snapshot); });
        return snapshot;
      }
      snapshot = null;
      var errSnap = {raw:null, adapted:null, error:true, fetchedAt:Date.now()};
      listeners.forEach(function (listener) { listener(errSnap); });
      return null;
    }).catch(function () {
      if (stamp === revision && listeners.size) {
        snapshot = null;
        var errSnap = {raw:null, adapted:null, error:true, fetchedAt:Date.now()};
        listeners.forEach(function (listener) { listener(errSnap); });
      }
      return null;
    }).finally(function () {
      flight = null;
      if (stamp !== revision && listeners.size) fetchState();
    });
    return flight;
  }
  function subscribe(listener) {
    // A wrapper makes subscriptions independent even when they share a callback.
    var entry = function (value) { listener(value); };
    listeners.add(entry);
    if (listeners.size === 1) connect();
    if (snapshot && (Date.now() - snapshot.fetchedAt < 60000)) entry(snapshot);
    else fetchState();
    return function () {
      listeners.delete(entry);
      if (!listeners.size) { revision++; disconnect(); }
    };
  }
  expose({subscribe:subscribe, refresh:invalidate, getSnapshot:function () { return snapshot; }, adaptState:adaptState,
    subscriberCount:function () { return listeners.size; },
    _resetForTest:function () { listeners.clear(); snapshot = null; revision++; disconnect(); }});
})();
