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
  // Gallery-only city, weather and season override; "here" + "auto" + "auto" keeps the live feed untouched.
  var CITIES = [{id:"here", label:"js.pins.launch.scenery.city.here"}, {id:"seoul", label:"js.pins.launch.scenery.city.seoul", tz:"Asia/Seoul", lat:37.5665, lon:126.978}, {id:"tokyo", label:"js.pins.launch.scenery.city.tokyo", tz:"Asia/Tokyo", lat:35.6762, lon:139.6503},
    {id:"sydney", label:"js.pins.launch.scenery.city.sydney", tz:"Australia/Sydney", lat:-33.8688, lon:151.2093}, {id:"dubai", label:"js.pins.launch.scenery.city.dubai", tz:"Asia/Dubai", lat:25.2048, lon:55.2708},
    {id:"paris", label:"js.pins.launch.scenery.city.paris", tz:"Europe/Paris", lat:48.8566, lon:2.3522}, {id:"london", label:"js.pins.launch.scenery.city.london", tz:"Europe/London", lat:51.5074, lon:-0.1278},
    {id:"reykjavik", label:"js.pins.launch.scenery.city.reykjavik", tz:"Atlantic/Reykjavik", lat:64.1466, lon:-21.9426}, {id:"new-york", label:"js.pins.launch.scenery.city.new-york", tz:"America/New_York", lat:40.7128, lon:-74.006},
    {id:"los-angeles", label:"js.pins.launch.scenery.city.los-angeles", tz:"America/Los_Angeles", lat:34.0522, lon:-118.2437}];
  var CITY_IDS = CITIES.map(function (c) { return c.id; });
  var PRESETS = {auto:null, clear:"clear", partly:"partly_cloudy", cloudy:"overcast", rain:"rain", snow:"snow", fog:"fog", storm:"thunderstorm"}, PRESET_IDS = Object.keys(PRESETS);
  var SEASON_IDS = ["auto", "spring", "summer", "autumn", "winter"];
  var PLACE_KEYS = {city:"ws.gallery.sceneryCity.v1", weather:"ws.gallery.sceneryWeather.v1", season:"ws.gallery.scenerySeason.v1"};
  // Full keys, so the translation sweep sees each one.
  var LABELS = {city:{},
    weather:{auto:"js.pins.launch.scenery.weather.auto", clear:"js.pins.launch.scenery.weather.clear", partly:"js.pins.launch.scenery.weather.partly", cloudy:"js.pins.launch.scenery.weather.cloudy",
      rain:"js.pins.launch.scenery.weather.rain", snow:"js.pins.launch.scenery.weather.snow", fog:"js.pins.launch.scenery.weather.fog", storm:"js.pins.launch.scenery.weather.storm"},
    season:{auto:"js.pins.launch.scenery.season.auto", spring:"js.pins.launch.scenery.season.spring", summer:"js.pins.launch.scenery.season.summer", autumn:"js.pins.launch.scenery.season.autumn", winter:"js.pins.launch.scenery.season.winter"}};
  CITIES.forEach(function (c) { LABELS.city[c.id] = c.label; });
  // Reads (value == null) or stores a city/weather/season choice; unknown stored values read as the default.
  function placeIds(kind) { return kind === "city" ? CITY_IDS : kind === "season" ? SEASON_IDS : PRESET_IDS; }
  function placePreference(kind, value) {
    var ids = placeIds(kind);
    try {
      var store = typeof localStorage !== "undefined" && localStorage;
      if (value != null) { if (store && ids.indexOf(value) >= 0) store.setItem(PLACE_KEYS[kind], value); return value; }
      var v = store && store.getItem(PLACE_KEYS[kind]);
      return ids.indexOf(v) >= 0 ? v : ids[0];
    } catch (_) { return value != null ? value : ids[0]; }
  }
  // DST-correct offset of a time zone at date, in minutes east of UTC.
  function utcOffsetMin(tz, date) {
    try {
      var p = {};
      new Intl.DateTimeFormat("en-US", {timeZone:tz, hourCycle:"h23", year:"numeric", month:"numeric", day:"numeric", hour:"numeric", minute:"numeric"})
        .formatToParts(date).forEach(function (x) { p[x.type] = +x.value; });
      var off = Math.round((Date.UTC(p.year, p.month - 1, p.day, p.hour % 24, p.minute) - Math.floor(date.getTime() / 60000) * 60000) / 60000);
      return Number.isFinite(off) && Math.abs(off) <= 840 ? off : undefined;
    } catch (_) { return undefined; }
  }
  // NOAA general solar approximation for the city-local civil date; hours are city-local,
  // kept inside runtime-blend's 0 < sunrise < sunset < 24 window.
  function sunWindow(lat, lon, date, off) {
    var local = new Date(date.getTime() + off * 60000), y = local.getUTCFullYear(), rad = Math.PI / 180;
    var doy = (Date.UTC(y, local.getUTCMonth(), local.getUTCDate()) - Date.UTC(y, 0, 1)) / 86400000;
    var g = 2 * Math.PI / ((Date.UTC(y + 1, 0, 1) - Date.UTC(y, 0, 1)) / 86400000) * doy;
    var eq = 229.18 * (0.000075 + 0.001868 * Math.cos(g) - 0.032077 * Math.sin(g) - 0.014615 * Math.cos(2 * g) - 0.040849 * Math.sin(2 * g));
    var decl = 0.006918 - 0.399912 * Math.cos(g) + 0.070257 * Math.sin(g) - 0.006758 * Math.cos(2 * g) + 0.000907 * Math.sin(2 * g) - 0.002697 * Math.cos(3 * g) + 0.00148 * Math.sin(3 * g);
    var c = Math.cos(90.833 * rad) / (Math.cos(lat * rad) * Math.cos(decl)) - Math.tan(lat * rad) * Math.tan(decl);
    var ha = Math.acos(Math.max(-1, Math.min(1, c))) / rad, noon = (720 - 4 * lon - eq + off) / 60;
    var rise = Math.max(0.05, noon - ha / 15), set = Math.min(23.95, noon + ha / 15);
    if (set - rise < 0.1) { rise = noon - 0.05; set = noon + 0.05; }
    return {sunriseHour:rise, sunsetHour:set, month:local.getUTCMonth()};
  }
  var SOUTH = ["summer","summer","autumn","autumn","autumn","winter","winter","winter","spring","spring","spring","summer"];
  // Merges the gallery city/preset/season into an adapted feed payload (accepted adaptState fields only).
  // An explicit season is applied last: it beats the southern table and the live feed season.
  function localize(payload, cityId, presetId, date, seasonId) {
    var city = null, mode = PRESETS[presetId] || null, out = {}, season = seasonId !== "auto" && SEASON_IDS.indexOf(seasonId) > 0 ? seasonId : null;
    CITIES.forEach(function (c) { if (c.id === cityId && c.tz) city = c; });
    if (!city && !mode) {
      if (!season) return payload;
      // Season only: keep the live weather and overlay the season.
      if (payload) Object.keys(payload).forEach(function (k) { out[k] = payload[k]; });
      out.season = season;
      return out;
    }
    if (payload && typeof payload.style === "string") out.style = payload.style;
    if (!city) ["sunriseHour","sunsetHour","utcOffsetMin","season"].forEach(function (k) { if (payload && payload[k] !== undefined) out[k] = payload[k]; });
    else {
      var off = utcOffsetMin(city.tz, date);
      if (off !== undefined) {
        var sun = sunWindow(city.lat, city.lon, date, off);
        out.sunriseHour = sun.sunriseHour; out.sunsetHour = sun.sunsetHour; out.utcOffsetMin = off;
        if (city.lat < 0) out.season = SOUTH[sun.month];
      }
    }
    out.weather = mode || "clear";
    if (season) out.season = season;
    return out;
  }
  function attach(o) {
    var W = typeof window !== "undefined" && window, D = typeof document !== "undefined" && document;
    if (!W || !D || !o.host.classList || !o.host.classList.contains("gal-plus")) return null;
    var active = false, dead = false, handle = null, pending, known = false, hint, unsubscribe;
    function apply() {
      var p = o.place ? o.place() : null, local = p && (p.city !== "here" || p.weather !== "auto" || (p.season != null && p.season !== "auto"));
      if ((known || local) && handle && handle.applyWeatherState) handle.applyWeatherState(local ? localize(pending, p.city, p.weather, new Date(), p.season) : pending);
    }
    function showHint(value) {
      if (value && !hint) {
        hint = D.createElement("a"); hint.className = "gl-weather-hint";
        hint.setAttribute("href", "/settings?section=scenery#settings-weather-card"); hint.textContent = "☀"; hint.title = o.t("js.weather.hint"); hint.setAttribute("aria-label", hint.title);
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
        // Going inactive drops the owner's weather, and a remote viewer's feed never delivers it again.
        if (changed || !was) apply();
        if (!was && coordinator) unsubscribe = coordinator.subscribe(receive);
      },
      // A city/weather/season choice re-applies the last feed delivery; there is no timer.
      refresh: function () { if (active && !dead) apply(); },
      dispose: function () {
        dead = true; active = false; handle = null;
        if (unsubscribe) unsubscribe();
        if (hint) { if (hint.remove) hint.remove(); else hint.hidden = true; }
      }
    };
  }
  var api = {attach:attach, adaptState:adaptState, CITIES:CITIES, CITY_IDS:CITY_IDS, PRESET_IDS:PRESET_IDS, SEASON_IDS:SEASON_IDS, LABELS:LABELS,
    placeIds:placeIds, placePreference:placePreference, utcOffsetMin:utcOffsetMin, sunWindow:sunWindow, localize:localize};
  if (typeof window !== "undefined") window.WsGalLaunchWeather = api;
  if (typeof module !== "undefined" && module.exports) module.exports = api;
})();
