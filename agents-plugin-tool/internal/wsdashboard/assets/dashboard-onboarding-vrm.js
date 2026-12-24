// --- Home onboarding Setup 2: the Companion -------------------------------------
// (1) What the Companion is: the Companion Messenger chat, an optional 3D VRM
// Co-Lead in the session rail, and a guide that spotlights the UI. (2) The
// 3-way activation level, dashboard.companion_level (/api/config/set): off
// leaves the step unfinished; messenger finishes it at once (no avatar needed)
// with quick links to open the Messenger and pick a persona; avatar finishes
// it once a VRM pack is picked. Below the avatar level the avatar tiers stay
// one collapsed, dimmed, inert opt-in note. At the avatar level two cards
// side by side: (3) the official cast, the official pack source (POST
// /api/companion/sources/fetch, then /install with the picked ID, both
// {source: "official"}) checked only on a click, with an honest note while the
// catalog is empty; (4) bring your own .vrm, a file picker (the card also
// takes a drop) importing the same way Settings does (POST
// /api/companion/packs/import-vrm, raw model/gltf-binary body, 32 MB) and
// activating the new pack. Each card reads "In use" once its pack is the
// active one. Installed VRM packs follow as quick picks, with a link to the
// avatar settings. Picking an avatar sets the avatar level with it and tells
// open pages through the "ws-companion-packs" channel. The step never loads
// the companion brain.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var PACK_KEY = "dashboard.companion_pack";
  var LEVEL_KEY = "dashboard.companion_level";
  var ENABLED_KEY = "dashboard.companion_enabled";
  var LEVELS = ["off", "messenger", "avatar"];
  var LEVEL_LABELS = {
    off: "js.onboarding.vrm.level_off",
    messenger: "js.onboarding.vrm.level_messenger",
    avatar: "js.onboarding.vrm.level_avatar"
  };
  var OFFICIAL = "official";
  // The daemon refuses a larger upload (companionVrmAssetCap); checking here
  // spares the transfer.
  var MAX_BYTES = 32 << 20;
  var INSTALLABLE = ["available", "update", "other", "installed"];
  var FEATURES = [
    ["chat", "js.onboarding.vrm.feat_chat", "js.onboarding.vrm.feat_chat_text"],
    ["avatar", "js.onboarding.vrm.feat_avatar", "js.onboarding.vrm.feat_avatar_text"],
    ["guide", "js.onboarding.vrm.feat_guide", "js.onboarding.vrm.feat_guide_text"]
  ];

  // readLevel answers the stored level, else (an older daemon) the legacy
  // enabled flag, on meaning avatar.
  function readLevel(level, enabled) {
    if (LEVELS.indexOf(level) >= 0) return level;
    return enabled === true || enabled === "true" ? "avatar" : "off";
  }

  function vrmPacks(catalog) {
    var packs = catalog && Array.isArray(catalog.packs) ? catalog.packs : [];
    return packs.filter(function (p) { return p && p.renderer === "vrm" && p.id; });
  }
  // validate answers the i18n key of the reason a file is refused, or "".
  function validate(file) {
    if (!file) return "js.onboarding.vrm.invalid_ext";
    if (!/\.vrm$/i.test(String(file.name || ""))) return "js.onboarding.vrm.invalid_ext";
    if (typeof file.size === "number" && file.size > MAX_BYTES) return "js.onboarding.vrm.too_large";
    return "";
  }
  function stem(filename) {
    var base = String(filename || "avatar.vrm").replace(/^.*[/\\]/, "");
    return base.replace(/\.vrm$/i, "").trim() || "avatar";
  }
  function errorText(res, fallback) {
    var d = res && res.data;
    if (d) {
      if (typeof d.error === "string" && d.error) return d.error;
      if (d.error && typeof d.error.message === "string" && d.error.message) return d.error.message;
      if (d.listing && Array.isArray(d.listing.errors) && d.listing.errors.length) return d.listing.errors[0].message || fallback;
    }
    return fallback;
  }
  function importUrl(file) {
    return "/api/companion/packs/import-vrm?name=" + encodeURIComponent(stem(file.name)) +
      "&filename=" + encodeURIComponent(String(file.name || ""));
  }
  // officialPick answers the official listing's first pack an install can
  // take (a hand-made directory holding the ID refuses one), or null.
  function officialPick(listing) {
    var packs = listing && Array.isArray(listing.packs) ? listing.packs : [];
    for (var i = 0; i < packs.length; i++) {
      if (packs[i] && packs[i].id && INSTALLABLE.indexOf(packs[i].status) >= 0) return packs[i];
    }
    return null;
  }
  // installedPack answers whether an install result wrote (or already held)
  // the pack id, with no error on it.
  function installedPack(result, id) {
    var packs = result && result.listing && Array.isArray(result.listing.packs) ? result.listing.packs : [];
    for (var i = 0; i < packs.length; i++) {
      var p = packs[i];
      if (p && p.id === id) return !p.error && (p.installed === true || p.status === "installed");
    }
    return false;
  }

  function mount(ctx, host) {
    var t = ctx.t, el = ctx.el, button = ctx.button;
    var st = { disposed: false, loading: true, packs: [], active: "", level: "off", busy: false, feedback: null, ready: "", official: { state: "idle", text: "" }, officialId: "", byoId: "" };
    var agents = { data: null, loading: false, error: false, seq: 0, saving: false, values: {}, channel: null };
    // A Brain choice saved in the Messenger's picker re-reads this step's
    // readback while it stays open; the older one shows until then.
    try {
      if (typeof window.BroadcastChannel === "function") {
        agents.channel = new window.BroadcastChannel("ws-companion-choice");
        agents.channel.onmessage = function () {
          if (st.disposed || agents.saving) return;
          loadAgents();
          render(); // marks the kept readback as re-reading
        };
      }
    } catch (_) { agents.channel = null; }
    var root = el("div", "wob-step wob-vrm");
    root.setAttribute("data-onboarding-step", "vrm");
    host.appendChild(root);

    // Weather is optional and never contributes to the chapter facts.
    var weather = { loading: true, available: false, enabled: false, city: "", saving: false, error: "" };
    var weatherHost = el("section", "wob-tier wob-weather");
    weatherHost.setAttribute("data-onboarding-weather", "1");
    function notifyWeather() {
      if (window.WsWeatherNotify && typeof window.WsWeatherNotify.emit === "function") {
        window.WsWeatherNotify.emit();
        return;
      }
      try {
        var ch = new window.BroadcastChannel("ws-weather-config");
        ch.postMessage({ type: "weather-config-changed" });
        ch.close();
      } catch (_) {}
      try { window.localStorage.setItem("ws.weather.config.changed.v1", String(Date.now())); } catch (_) {}
    }
    function loadWeather() {
      var tz = "";
      try { tz = window.Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch (_) {}
      return ctx.api("/api/weather/state" + (tz ? "?tz=" + encodeURIComponent(tz) : "")).then(function (res) {
        if (st.disposed) return;
        weather.loading = false;
        weather.available = !!(res.ok && res.data && typeof res.data.enabled === "boolean");
        if (weather.available) {
          weather.enabled = res.data.enabled;
          weather.city = res.data.cityLabel || "";
        }
        renderWeather();
      });
    }
    function renderWeather() {
      if (st.disposed) return;
      weatherHost.textContent = "";
      weatherHost.appendChild(el("h4", "wob-sub", t("js.weather.onboarding_title")));
      weatherHost.appendChild(el("p", "wob-note", t("js.weather.onboarding_hint")));
      weatherHost.appendChild(el("p", "wob-note", weather.city || t("js.weather.onboarding_city_unset")));
      var toggle = button("wob-btn wob-ghost", t("js.weather.onboarding_enable"), function () {
        if (!weather.available || weather.saving) return;
        var enabled = !weather.enabled;
        weather.saving = true;
        weather.error = "";
        renderWeather();
        ctx.setConfig("dashboard.weather_enabled", enabled).then(function (res) {
          if (res.ok) notifyWeather();
          if (st.disposed) return;
          weather.saving = false;
          if (res.ok) {
            weather.enabled = enabled;
            renderWeather();
            loadWeather();
          } else {
            weather.error = t("js.weather.onboarding_save_failed");
            renderWeather();
          }
        });
      });
      toggle.setAttribute("role", "switch");
      toggle.setAttribute("aria-checked", String(weather.enabled));
      toggle.setAttribute("data-onboarding-weather-toggle", "1");
      toggle.disabled = weather.loading || !weather.available || weather.saving;
      weatherHost.appendChild(toggle);
      var link = button("wob-link", t("js.weather.onboarding_settings"), function () {
        ctx.openSettings("/settings?section=scenery");
      });
      link.setAttribute("data-onboarding-weather-settings", "1");
      weatherHost.appendChild(link);
      if (weather.error || (!weather.loading && !weather.available)) {
        var note = el("p", "wob-note wob-weather-feedback", weather.error || t("js.weather.onboarding_unavailable"));
        note.setAttribute("role", weather.error ? "alert" : "status");
        weatherHost.appendChild(note);
      }
    }

    function load() {
      return Promise.all([ctx.api("/api/companion/packs"), ctx.config(PACK_KEY), ctx.config(LEVEL_KEY), ctx.config(ENABLED_KEY), ctx.config("dashboard.companion_work_tier"), ctx.config("dashboard.companion_body_tier")]).then(function (r) {
        if (st.disposed) return;
        st.loading = false;
        st.packs = r[0].ok ? vrmPacks(r[0].data) : [];
        st.active = typeof r[1] === "string" ? r[1] : "";
        st.level = readLevel(r[2], r[3]);
        agents.values.work = normalizedTier(r[4]);
        agents.values.body = normalizedTier(r[5]);
        render();
      });
    }

    function normalizedTier(value) {
      return typeof value === "string" && value.trim().toLowerCase() !== "auto" ? value.trim().toLowerCase() : "";
    }
    function loadAgents() {
      var seq = ++agents.seq;
      agents.loading = true;
      agents.error = false;
      return ctx.api("/api/companion/agents").then(function (r) {
        if (st.disposed || seq !== agents.seq) return;
        agents.loading = false;
        agents.data = r.ok && r.data && r.data.resolved_agents || null;
        agents.error = !agents.data;
        render();
      });
    }
    function saveAgent(id, key, value) {
      if (st.disposed || agents.saving) return;
      var previous = agents.values[id];
      agents.seq++; // An earlier GET must not publish during or after this write.
      agents.loading = false;
      agents.saving = true; // Serialize writes across both roles.
      agents.values[id] = value;
      render();
      (value ? ctx.setConfig(key, value) : ctx.resetConfig(key)).then(function (r) {
        if (st.disposed) return;
        agents.saving = false;
        if (r.ok) {
          ctx.remember(key, value || "auto");
          loadAgents();
        } else {
          agents.values[id] = previous;
          st.feedback = { kind: "err", text: t("js.onboarding.vrm.save_failed") };
        }
        render();
      });
    }
    function agentReadback(id, res) {
      var kind = "", text = t("js.settings.companion.agents.loading");
      if (agents.error) {
        kind = "warn";
        text = t("js.settings.companion.agents.load_failed");
      } else if (res) {
        kind = !res.available ? "fail" : res.fallback_reason ? "warn" : "ok";
        text = res.available
          // A direct choice names its raw provider: model IDs repeat across them.
          ? [res.harness, res.model || t("js.settings.companion.agents.default_model"), res.direct ? res.provider : "", res.effort].filter(Boolean).join(" · ")
          : t("js.settings.companion.agents.unavailable");
      }
      // A re-read keeps the last readback, marked as refreshing.
      var refreshing = !!(res && agents.loading && !agents.error);
      var pill = el("span", "wob-agent-readback" + (kind ? " " + kind : "") + (refreshing ? " is-pending" : ""), text);
      pill.setAttribute("data-companion-agent-readback", id);
      pill.setAttribute("role", "status");
      if (refreshing) pill.setAttribute("aria-busy", "true");
      if (res && res.bundle) pill.title = res.bundle;
      return pill;
    }
    // The shell's link to the Messenger's model picker, when this step is
    // framed by a shell whose Messenger is mounted (a click opens it).
    function pickerHost() {
      try {
        var host = window.parent && window.parent !== window ? window.parent.WsCompanionPicker : null;
        return host && typeof host.open === "function" && typeof host.available === "function" && host.available() ? host : null;
      } catch (_) { return null; }
    }
    // The saved choice behind the readback: direct, a listed preset, or auto.
    // The stored selector is never shown (it may be a private pairing marker).
    function workSource(res, options) {
      if (!res || agents.error) return "";
      if (res.direct) return t("js.settings.companion.agents.direct");
      var configured = typeof res.configured === "string" ? res.configured.trim().toLowerCase() : "";
      var hit = !res.fallback_reason && configured && configured !== "auto" && options.find(function (o) {
        return o && o.kind !== "auto" && o.value === configured;
      });
      if (!hit) return t("js.settings.companion.agents.auto");
      return hit.kind === "alias" && hit.target ? hit.value + " → " + hit.target : hit.value;
    }
    function workRow(row, role, res, options) {
      row.classList.add("wob-agent-readonly");
      row.setAttribute("data-companion-agent-readonly", "1");
      row.appendChild(el("span", "wob-agent-label", t(role[2])));
      row.appendChild(el("p", "wob-tier-note", t(role[3])));
      var line = el("div", "wob-agent-line");
      var source = workSource(res, options);
      if (source) {
        var src = el("span", "wob-agent-source", source);
        src.setAttribute("data-companion-agent-source", "work");
        line.appendChild(src);
      }
      line.appendChild(agentReadback("work", res));
      var host = pickerHost();
      if (host) {
        var open = button("wob-link-pill", t("js.settings.companion.agents.open_picker"), function () { host.open(); });
        open.setAttribute("data-companion-agent-open", "work");
        line.appendChild(open);
      }
      row.appendChild(line);
      if (!agents.error && res && res.fallback_reason) {
        var reason = el("p", "wob-tier-note", t("js.settings.companion.agents.fallback", res.fallback_reason));
        reason.setAttribute("data-companion-agent-fallback", "work");
        row.appendChild(reason);
      }
      if (!agents.error && res && res.available === true && !res.direct && options.length === 1 &&
          (options[0].kind === "auto" || options[0].value === "auto")) {
        var hint = el("p", "wob-tier-note", t("js.onboarding.vrm.agents_default_hint"));
        hint.setAttribute("data-onboarding-agent-default", "work");
        var settings = button("wob-link", t("js.onboarding.view_in_settings"), function () { ctx.openSettings("/settings?section=tiers"); });
        settings.setAttribute("data-onboarding-agent-settings", "work");
        hint.appendChild(settings);
        row.appendChild(hint);
      }
      return row;
    }
    function agentControls() {
      if (!agents.data && !agents.loading && !agents.error && !agents.saving) loadAgents();
      var section = tier("agents", "js.settings.companion.agents.title", false);
      section.appendChild(el("p", "wob-tier-text", t("js.settings.companion.agents.sub")));
      var options = agents.data && Array.isArray(agents.data.options) ? agents.data.options : [];
      var roles = [
        ["work", "dashboard.companion_work_tier", "js.settings.key.dashboard.companion_work_tier.label", "js.settings.companion.agents.work_hint"]
      ];
      if (st.level === "avatar") roles.push(
        ["body", "dashboard.companion_body_tier", "js.settings.key.dashboard.companion_body_tier.label", "js.settings.companion.agents.body_hint"]);
      var terms = false;
      roles.forEach(function (role) {
        var id = role[0], key = role[1], current = agents.values[id] || "";
        var row = el("div", "wob-agent");
        row.setAttribute("data-companion-agent-role", id);
        if (id === "work") {
          // The Brain choice reads back only; its picker lives in the Messenger.
          var work = agents.data && agents.data.work;
          section.appendChild(workRow(row, role, work, options));
          // Only an explicit choice (direct or a preset) is consent; auto is not.
          var explicit = work && (work.direct || (!work.fallback_reason && normalizedTier(work.configured)));
          if (explicit && work.available && work.harness === "agy") terms = true;
          return;
        }
        var label = el("label", "wob-agent-label", t(role[2]));
        var select = el("select", "wob-agent-select");
        select.setAttribute("data-onboarding-agent", id);
        select.setAttribute("aria-label", t(role[2]));
        select.disabled = agents.saving;
        // Always offer auto, even when an older daemon omits it.
        var auto = el("option", "", t("js.settings.companion.agents.auto"));
        auto.value = "";
        select.appendChild(auto);
        options.forEach(function (option) {
          if (!option || typeof option.value !== "string" || option.kind === "auto" || option.value === "auto" || !option.value) return;
          var name = option.kind === "alias" && option.target ? option.value + " → " + option.target : option.value;
          var text = [option.model || t("js.settings.companion.agents.default_model"), option.effort].filter(Boolean).join(" · ");
          var item = el("option", "", name + " — " + text);
          item.value = option.value;
          select.appendChild(item);
        });
        if (current && !Array.from(select.options).some(function (o) { return o.value === current; })) {
          var custom = el("option", "", t("js.settings.companion.agents.custom", current));
          custom.value = current;
          select.appendChild(custom);
        }
        select.value = current; // Snapshot/local save owns selection, never an older readback.
        select.addEventListener("change", function () { saveAgent(id, key, select.value); });
        label.appendChild(select);
        row.appendChild(label);
        row.appendChild(el("p", "wob-tier-note", t(role[3])));
        var res = agents.data && agents.data[id];
        row.appendChild(agentReadback(id, res));
        if (!agents.error && res && res.fallback_reason) {
          var reason = el("p", "wob-tier-note", t("js.settings.companion.agents.fallback", res.fallback_reason));
          reason.setAttribute("data-companion-agent-fallback", id);
          row.appendChild(reason);
        }
        if (!agents.error && res && res.available === true && !current && options.length === 1 &&
            (options[0].kind === "auto" || options[0].value === "auto")) {
          var hint = el("p", "wob-tier-note", t("js.onboarding.vrm.agents_default_hint"));
          hint.setAttribute("data-onboarding-agent-default", id);
          var settings = button("wob-link", t("js.onboarding.view_in_settings"), function () { ctx.openSettings("/settings?section=tiers"); });
          settings.setAttribute("data-onboarding-agent-settings", id);
          hint.appendChild(settings);
          row.appendChild(hint);
        }
        // Options identify aliases/bundles; a missing explicit slot still targets its prefix.
        var option = options.find(function (o) { return o && o.value === current; });
        if (current && (option ? option.harness : current.split(".")[0]) === "agy") terms = true;
        section.appendChild(row);
      });
      if (terms) {
        var notice = el("p", "wob-tier-note", t("js.lead.agy.terms"));
        notice.setAttribute("data-companion-agent-terms", "1");
        notice.setAttribute("role", "note");
        section.appendChild(notice);
      }
      return section;
    }

    function reloadPacks(extra) {
      return ctx.api("/api/companion/packs").then(function (r) {
        if (st.disposed) return;
        if (r.ok) st.packs = vrmPacks(r.data);
        if (extra && !st.packs.some(function (p) { return p.id === extra.id; })) st.packs.push({ id: extra.id, name: extra.name, renderer: "vrm" });
      });
    }
    // activate points the companion at a pack and sets the avatar level; the
    // shell hears the change from the daemon's companion push.
    function activate(id) {
      return ctx.setConfig(PACK_KEY, id).then(function (a) {
        if (!a.ok) return a;
        return ctx.setConfig(LEVEL_KEY, "avatar");
      }).then(function (b) {
        if (st.disposed) return b;
        if (b.ok) {
          st.active = id;
          st.level = "avatar";
          ctx.remember(PACK_KEY, id);
          ctx.remember(LEVEL_KEY, "avatar");
          ctx.notifyPacks(id);
        }
        return b;
      });
    }
