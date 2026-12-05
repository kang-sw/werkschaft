// Event-driven weather bridge for the terrace launcher.
(function () {
  function feed() {
    var W = typeof window !== "undefined" && window;
    if (W && W.WsWeatherFeed) return W.WsWeatherFeed;
    if (typeof module !== "undefined" && module.exports) {
      var path = './dashboard-weather-feed.js';
      return require(path);
    }
    return null;
  }
  function adaptState(raw) { var coordinator = feed(); return coordinator ? coordinator.adaptState(raw) : null; }
  function attach(o) {
    var W = typeof window !== "undefined" && window, D = typeof document !== "undefined" && document;
    if (!W || !D || !o.host.classList || !o.host.classList.contains("gal-plus")) return null;
    var active = false, dead = false, handle = null, pending, known = false, hint, unsubscribe;
    function apply() { if (known && handle && handle.applyWeatherState) handle.applyWeatherState(pending); }
    function showHint(value) {
      if (value && !hint) {
        hint = D.createElement("a"); hint.className = "gl-weather-hint";
        hint.setAttribute("href", "/settings?section=appearance#settings-weather-card"); hint.textContent = "☀"; hint.title = o.t("js.weather.hint"); hint.setAttribute("aria-label", hint.title);
        o.bar.appendChild(hint);
      }
      if (hint && hint.hidden !== !value) hint.hidden = !value;
    }
    var coordinator = feed();
    function receive(snapshot) {
      if (!active || dead) return;
      pending = snapshot ? snapshot.adapted : null; known = true; apply();
      showHint(Boolean(snapshot && snapshot.raw && (snapshot.raw.enabled === false || snapshot.raw.locationUnset === true)));
    }
    return {
      sync: function (value, mounted) {
        var was = active, changed = handle !== mounted;
        active = !!value; handle = mounted;
        if (!active) { if (unsubscribe) { unsubscribe(); unsubscribe = null; } showHint(false); return; }
        if (changed) apply();
        if (!was && coordinator) unsubscribe = coordinator.subscribe(receive);
      },
      dispose: function () {
        dead = true; active = false; handle = null;
        if (unsubscribe) unsubscribe();
        if (hint) { if (hint.remove) hint.remove(); else hint.hidden = true; }
      }
    };
  }
  var api = {attach:attach, adaptState:adaptState};
  if (typeof window !== "undefined") window.WsGalLaunchWeather = api;
  if (typeof module !== "undefined" && module.exports) module.exports = api;
})();
