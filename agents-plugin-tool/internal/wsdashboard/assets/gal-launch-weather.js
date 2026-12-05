// Event-driven weather bridge for the terrace launcher.
(function () {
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
    return out;
  }
  function attach(o) {
    var W = typeof window !== "undefined" && window, D = typeof document !== "undefined" && document;
    if (!W || !D || !o.host.classList || !o.host.classList.contains("gal-plus")) return null;
    var active = false, dead = false, handle = null, pending, known = false, generation = 0, hint, channel;
    function apply() { if (known && handle && handle.applyWeatherState) handle.applyWeatherState(pending); }
    function showHint(value) {
      if (value && !hint) {
        hint = D.createElement("a"); hint.className = "gl-weather-hint";
        hint.setAttribute("href", "/settings?section=appearance#settings-weather-card"); hint.textContent = "☀"; hint.title = o.t("js.weather.hint"); hint.setAttribute("aria-label", hint.title);
        o.bar.appendChild(hint);
      }
      if (hint && hint.hidden !== !value) hint.hidden = !value;
    }
    function refresh() {
      if (!active || dead || typeof W.fetch !== "function") return;
      var stamp = ++generation, tz = "";
      try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch (_) {}
      Promise.resolve().then(function () {
        if (!active || dead || stamp !== generation) return null;
        return W.fetch("/api/weather/state" + (tz ? "?tz=" + encodeURIComponent(tz) : ""), {cache:"no-store"});
      }).then(function (r) { return r && r.ok ? r.json() : null; }).then(function (state) {
        if (!state || !active || dead || stamp !== generation) return;
        pending = adaptState(state); known = true; apply();
        showHint(state.enabled === false || state.locationUnset === true);
      }).catch(function () {});
    }
    function storage(e) { if (e.key === "ws.weather.config.changed.v1" || e.key === null) refresh(); }
    W.addEventListener("storage", storage);
    try { if (W.BroadcastChannel) { channel = new W.BroadcastChannel("ws-weather-config"); channel.onmessage = refresh; } } catch (_) {}
    return {
      sync: function (value, mounted) {
        var was = active, changed = handle !== mounted;
        active = !!value; handle = mounted;
        if (!active) { if (was) generation++; showHint(false); return; }
        if (changed) apply();
        if (!was) refresh();
      },
      dispose: function () {
        dead = true; active = false; generation++; handle = null;
        W.removeEventListener("storage", storage);
        if (channel) { channel.onmessage = null; channel.close(); }
        if (hint) { if (hint.remove) hint.remove(); else hint.hidden = true; }
      }
    };
  }
  var api = {attach:attach, adaptState:adaptState};
  if (typeof window !== "undefined") window.WsGalLaunchWeather = api;
  if (typeof module !== "undefined" && module.exports) module.exports = api;
})();
