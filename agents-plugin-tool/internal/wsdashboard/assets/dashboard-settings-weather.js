/* Classic Settings fragment: weather controls share the panel's row contract. */
(function () {
  "use strict";
  var CHANNEL = "ws-weather-config", STORAGE = "ws.weather.config.changed.v1";
  var listeners = [], channel = null;
  function dispatch() { listeners.slice().forEach(function (fn) { fn(); }); }
  function openChannel() {
    if (!channel && typeof window.BroadcastChannel === "function") {
      try { channel = new window.BroadcastChannel(CHANNEL); channel.onmessage = dispatch; } catch (_) { channel = null; }
    }
  }
  window.WsWeatherNotify = {
    emit: function () {
      openChannel();
      try { if (channel) channel.postMessage({ changed: true }); } catch (_) {}
      try { window.localStorage.setItem(STORAGE, String(Date.now())); } catch (_) {}
      dispatch();
      if (!listeners.length && channel) { channel.close(); channel = null; }
    },
    subscribe: function (fn) {
      openChannel();
      listeners.push(fn);
      function storage(ev) { if (ev.key === STORAGE || ev.key === null) fn(); }
      window.addEventListener("storage", storage);
      return function () {
        listeners = listeners.filter(function (item) { return item !== fn; });
        window.removeEventListener("storage", storage);
        if (!listeners.length && channel) { channel.close(); channel = null; }
      };
    }
  };
  function searchEntries(tr) {
    return [{kind: "static", key: "dashboard.weather_enabled", target: "appearance-weather", section: "appearance",
      label: tr("js.settings.weather.title"), description: tr("js.settings.weather.description"), keywords: tr("js.settings.weather.search_keywords")}];
  }
  function create(ctx) {
    var el = ctx.el, button = ctx.button, tr = ctx.tr;
    var keys = {"title": "js.settings.weather.title", "description": "js.settings.weather.description", "enabled": "js.settings.weather.enabled", "auto": "js.settings.weather.auto", "manual": "js.settings.weather.manual", "city": "js.settings.weather.city", "search": "js.settings.weather.search", "save": "js.settings.weather.save", "refresh": "js.settings.weather.refresh", "disabled": "js.settings.weather.disabled", "unavailable": "js.settings.weather.unavailable", "error": "js.settings.weather.error", "saved": "js.settings.weather.saved", "loading": "js.settings.weather.loading", "empty": "js.settings.weather.empty", "stale": "js.settings.weather.stale", "fallback": "js.settings.weather.fallback", "updated": "js.settings.weather.updated", "cooldown": "js.settings.weather.cooldown", "search_keywords": "js.settings.weather.search_keywords", "global": "js.settings.weather.global", "clear": "js.settings.weather.clear", "partly_cloudy": "js.settings.weather.partly_cloudy", "cloudy": "js.settings.weather.cloudy", "fog": "js.settings.weather.fog", "drizzle": "js.settings.weather.drizzle", "snow": "js.settings.weather.snow", "storm": "js.settings.weather.storm", "rain": "js.settings.weather.rain", "provider": "js.settings.weather.provider", "cache": "js.settings.weather.cache", "fallback_clock": "js.settings.weather.fallback_clock", "location_unset": "js.settings.weather.location_unset"};
    function t(key) { return tr(keys[key]); }
    var root = el("section", "weather-card"), dead = false, busy = false, unavailable = false;
    root.id = "settings-weather-card";
    root.dataset.settingsKey = "dashboard.weather_enabled";
    root.dataset.settingsSearchTarget = "appearance-weather";
    root.setAttribute("tabindex", "-1");
    var title = el("h3", "", t("title"));
    var enabled = el("input"); enabled.type = "checkbox"; enabled.setAttribute("aria-label", t("enabled"));
    var enabledLabel = el("label", "weather-enable"); enabledLabel.append(enabled, el("span", "", t("enabled")));
    var modes = el("div", "weather-modes"), mode = "auto_tz", city = "", coords = "";
    var auto = button("weather-mode", t("auto"), function () { mode = "auto_tz"; save(); });
    var manual = button("weather-mode", t("manual"), function () { mode = "manual"; save(); });
    modes.append(auto, manual);
    var query = el("input", "weather-query"); query.type = "search";
    query.setAttribute("aria-label", t("city")); query.placeholder = t("city");
    var results = el("div", "weather-results"), search = button("weather-search", t("search"), searchCities);
    var picker = el("div", "weather-picker"); picker.append(query, search, results);
    var status = el("div", "weather-status"), message = el("div", "weather-message");
    status.setAttribute("role", "status"); message.setAttribute("role", "status");
    var saveButton = button("weather-save", t("save"), save);
    var refresh = button("weather-refresh", t("refresh"), function () { load(true); });
    var actions = el("div", "weather-actions"); actions.append(saveButton, refresh);
    root.append(title, el("p", "hint", t("description")), el("p", "hint", t("global")), enabledLabel, modes, picker, status, message, actions);
    var snapshotSeen = null, state = null, deadline = 0, timer = null, sequence = 0, searchSequence = 0;
    function entry(key) {
      var snap = ctx.getSnapshot();
      return snap && (snap.entries || []).find(function (row) { return row.key === "dashboard.weather_" + key; });
    }
    function read(key, fallback) { var row = entry(key); return row ? row.value : fallback; }
    function timezone() { try { return Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch (_) { return ""; } }
    async function request(url, options) {
      var response = await fetch(url, options);
      if (response.status === 404) { unavailable = true; throw new Error("unavailable"); }
      if (!response.ok) throw new Error("weather");
      return response.json();
    }
    function visible() {
      return !dead && root.isConnected && !document.hidden &&
        (!root.getClientRects || root.getClientRects().length > 0);
    }
    function countdown() {
      if (timer !== null) { clearInterval(timer); timer = null; }
      var seconds = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
      refresh.textContent = seconds ? t("cooldown") + " " + Math.floor(seconds / 60) + ":" + String(seconds % 60).padStart(2, "0") : t("refresh");
      refresh.disabled = busy || unavailable || !enabled.checked || seconds > 0;
      wasVisible = !!visible();
      if (seconds && enabled.checked && wasVisible) timer = setInterval(countdown, 1000);
    }
    function controls() {
      enabled.disabled = busy || unavailable || !entry("enabled");
      auto.disabled = manual.disabled = saveButton.disabled = busy || unavailable || !entry("enabled");
      auto.setAttribute("aria-pressed", String(mode === "auto_tz"));
      manual.setAttribute("aria-pressed", String(mode === "manual"));
      picker.hidden = mode !== "manual";
      query.disabled = busy || unavailable;
      search.disabled = busy || unavailable || !enabled.checked;
      countdown();
    }
    function renderState() {
      if (unavailable) status.textContent = t("unavailable");
      else if (!state) status.textContent = t("loading");
      else if (!state.enabled) status.textContent = t("disabled") + (state.cityLabel ? " · " + state.cityLabel : "");
      else {
        var parts = [t(state.weather || "clear"), state.cityLabel || t("location_unset"), t(state.source || "fallback_clock")];
        if (state.stale) parts.push(t("stale"));
        if (state.fallback) parts.push(t("fallback"));
        if (state.fetchedAt) parts.push(t("updated") + ": " + new Date(state.fetchedAt).toLocaleString());
        [state.sunrise, state.sunset].forEach(function (value, index) {
          if (!value) return;
          var date = new Date(value);
          if (!Number.isNaN(date.getTime())) parts.push((index ? "☀ ↓ " : "☀ ↑ ") + date.toLocaleTimeString([], {hour: "2-digit", minute: "2-digit"}));
        });
        status.textContent = parts.join(" · ");
      }
      controls();
    }
    async function load(force) {
      if (dead || unavailable || (force && refresh.disabled)) return;
      var seq = ++sequence;
      if (force) { busy = true; controls(); }
      try {
        var tz = timezone();
        var next = await request("/api/weather/" + (force ? "refresh" : "state") + "?tz=" + encodeURIComponent(tz),
          force ? {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify({tz: tz})} : undefined);
        if (dead || seq !== sequence) return;
        state = next;
        deadline = Date.now() + Math.max(0, next.cooldownRemainingSec || 0) * 1000;
      } catch (_) { if (!dead && seq === sequence) message.textContent = t(unavailable ? "unavailable" : "error"); }
      finally { if (!dead && seq === sequence) { busy = false; renderState(); } }
    }
    async function save() {
      if (dead || busy || unavailable) return;
      busy = true; message.textContent = ""; controls();
      try {
        var rows = ctx.getRows();
        var values = {enabled: !!enabled.checked, location_mode: mode, city: city, coords: coords};
        for (var key of Object.keys(values)) {
          var row = entry(key);
          if (row && row.value !== values[key]) {
            await rows.submitConfig(row, "set", values[key], {companion: false,
              selection: {scope: "global", target: "", context: {}}});
          }
        }
        if (dead) return;
        snapshotSeen = null;
        message.textContent = t("saved");
        window.WsWeatherNotify.emit();
      } catch (_) { if (!dead) message.textContent = t("error"); }
      finally { if (!dead) { busy = false; sync(); load(false); } }
    }
    async function searchCities(curated) {
      var initial = curated === true;
      if (dead || busy || unavailable || (!initial && (!enabled.checked || !query.value.trim()))) return;
      var seq = ++searchSequence;
      search.disabled = true;
      try {
        var data = await request("/api/weather/cities?q=" + encodeURIComponent(initial ? "" : query.value.trim()));
        if (dead || seq !== searchSequence) return;
        results.replaceChildren();
        (data.cities || []).forEach(function (candidate) {
          var pick = button("weather-city", candidate.label, function () {
            var lat = Number(candidate.lat), lon = Number(candidate.lon);
            if (!Number.isFinite(lat) || !Number.isFinite(lon) || Math.abs(lat) > 90 || Math.abs(lon) > 180) return;
            city = candidate.label; coords = lat.toFixed(1) + "," + lon.toFixed(1); mode = "manual";
            query.value = city; results.replaceChildren(); save();
          });
          results.append(pick);
        });
        if (!data.cities || !data.cities.length) results.append(el("span", "hint", t("empty")));
      } catch (_) { if (!dead) { message.textContent = t(unavailable ? "unavailable" : "error"); controls(); } }
      finally { if (!dead) controls(); }
    }
    enabled.addEventListener("change", save);
    query.addEventListener("keydown", function (ev) { if (ev.key === "Enter") { ev.preventDefault(); searchCities(); } });
    function sync() {
      if (dead) return;
      var snap = ctx.getSnapshot();
      if (snap && snap !== snapshotSeen && !busy) {
        snapshotSeen = snap;
        enabled.checked = read("enabled", false) === true || read("enabled", false) === "true";
        mode = read("location_mode", "auto_tz"); city = read("city", ""); coords = read("coords", ""); query.value = city;
      }
      controls();
    }
    var wasVisible = false;
    function visibility() { var next = !!visible(); if (next !== wasVisible) { wasVisible = next; countdown(); } }
    document.addEventListener("visibilitychange", visibility);
    window.addEventListener("ws-page-visibility", visibility);
    var observer = typeof MutationObserver === "function" ? new MutationObserver(visibility) : null;
    if (observer) observer.observe(document.documentElement, {subtree: true, childList: true, attributes: true, attributeFilter: ["hidden", "style", "class"]});
    var unsubscribe = window.WsWeatherNotify.subscribe(function () { load(false); });
    sync(); load(false); searchCities(true);
    return {element: root, sync: sync, destroy: function () {
      dead = true; sequence++; searchSequence++;
      if (timer !== null) clearInterval(timer);
      if (observer) observer.disconnect();
      document.removeEventListener("visibilitychange", visibility);
      window.removeEventListener("ws-page-visibility", visibility);
      unsubscribe();
    }};
  }
  window.WsSettingsAppearanceWeather = {create: create, searchEntries: searchEntries};
})();
