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
    // setLevel writes dashboard.companion_level (the daemon mirrors the
    // legacy enabled flag in the same write).
    function setLevel(want) {
      if (st.busy || st.disposed || want === st.level || LEVELS.indexOf(want) < 0) return;
      st.busy = true;
      render();
      ctx.setConfig(LEVEL_KEY, want).then(function (r) {
        if (st.disposed) return;
        st.busy = false;
        if (r.ok) {
          st.level = want;
          if (want !== "avatar") st.ready = ""; // "<Name> is your 3D companion now." no longer holds
          ctx.remember(LEVEL_KEY, want);
          ctx.notifyPacks(st.active);
        }
        else st.feedback = { kind: "err", text: t("js.onboarding.vrm.save_failed") };
        render();
      });
    }
    function picked(name) {
      st.ready = name;
      st.feedback = null;
    }
    function handleFile(file) {
      if (st.busy || st.disposed) return;
      var bad = validate(file);
      if (bad) {
        st.feedback = { kind: "err", text: t(bad) };
        render();
        return;
      }
      st.busy = true;
      st.feedback = { kind: "info", text: t("js.onboarding.vrm.importing", file.name) };
      render();
      ctx.api(importUrl(file), { method: "POST", headers: { "Content-Type": "model/gltf-binary" }, body: file }).then(function (res) {
        if (st.disposed) return null;
        if (!res.ok || !res.data || !res.data.id) {
          st.feedback = { kind: "err", text: errorText(res, t("js.onboarding.vrm.import_failed")) };
          return null;
        }
        var pack = res.data;
        return activate(pack.id).then(function (w) {
          if (st.disposed) return null;
          if (!w.ok) { st.feedback = { kind: "err", text: t("js.onboarding.vrm.save_failed") }; return null; }
          picked(pack.name || pack.id);
          st.byoId = pack.id;
          return reloadPacks(pack);
        });
      }).then(function () {
        st.busy = false;
        render();
      });
    }
    // official checks the official source and installs its first pack. An
    // empty catalog is not an error: the note points at the dropzone below.
    function official() {
      if (st.busy || st.disposed) return;
      st.busy = true;
      st.official = { state: "checking", text: t("js.onboarding.vrm.official_checking") };
      render();
      var fail = function (res) {
        st.official = { state: "error", text: errorText(res, t("js.onboarding.vrm.official_failed")) };
      };
      ctx.postJson("/api/companion/sources/fetch", { source: OFFICIAL }).then(function (res) {
        if (st.disposed) return null;
        var listing = res.data && res.data.listing;
        var pick = res.ok ? officialPick(listing) : null;
        if (!pick) {
          var none = res.ok && listing && Array.isArray(listing.packs) && listing.packs.length === 0 && !(listing.errors && listing.errors.length);
          if (none) st.official = { state: "empty", text: t("js.onboarding.vrm.official_empty") };
          else fail(res);
          return null;
        }
        var name = pick.name || pick.id;
        var installed = pick.status === "installed" ? Promise.resolve(true) : (function () {
          st.official = { state: "installing", text: t("js.onboarding.vrm.official_installing", name) };
          render();
          return ctx.postJson("/api/companion/sources/install", { source: OFFICIAL, ids: [pick.id] }).then(function (r) {
            if (r.ok && installedPack(r.data, pick.id)) return true;
            fail(r);
            return false;
          });
        })();
        return installed.then(function (ok) {
          if (!ok || st.disposed) return null;
          return activate(pick.id).then(function (w) {
            if (st.disposed) return null;
            if (!w.ok) { st.official = { state: "error", text: t("js.onboarding.vrm.save_failed") }; return null; }
            st.official = { state: "done", text: "" };
            st.officialId = pick.id;
            picked(name);
            return reloadPacks({ id: pick.id, name: name });
          });
        });
      }).then(function () {
        st.busy = false;
        render();
      });
    }

    function tier(id, label, dim) {
      var s = el("section", "wob-tier");
      s.setAttribute("data-tier", id);
      if (dim) {
        s.setAttribute("data-dim", "1");
        s.setAttribute("inert", "");
        s.setAttribute("aria-disabled", "true");
      }
      var head = el("p", "wob-tier-label");
      head.appendChild(el("span", "", t(label)));
      s.appendChild(head);
      return s;
    }
    function tierPill(s, text) {
      var pill = el("span", "wob-tier-pill", text);
      s.querySelector(".wob-tier-label").appendChild(pill);
      return pill;
    }
    function about() {
      var s = tier("about", "js.onboarding.vrm.tier_about", false);
      var ul = el("ul", "wob-feats");
      FEATURES.forEach(function (f) {
        var li = el("li", "wob-feat");
        li.setAttribute("data-feature", f[0]);
        var g = el("span", "wob-feat-glyph");
        g.setAttribute("aria-hidden", "true");
        li.appendChild(g);
        var body = el("span", "wob-feat-body");
        body.appendChild(el("strong", "wob-feat-title", t(f[1])));
        body.appendChild(el("span", "wob-feat-text", t(f[2])));
        li.appendChild(body);
        ul.appendChild(li);
      });
      s.appendChild(ul);
      return s;
    }
    // activeName answers the picked pack's display name, or "".
    function activeName() {
      if (st.ready) return st.ready;
      // "auto" speaks through the first installed pack.
      var p = st.active === "auto" ? st.packs[0] : st.packs.filter(function (x) { return x.id === st.active; })[0];
      return p ? (p.name || p.id) : st.active;
    }
    function ready(kind, text) {
      var box = el("div", "wob-ready");
      box.setAttribute("data-onboarding-ready", kind);
      box.setAttribute("role", "status");
      box.appendChild(el("p", "wob-ready-head", text));
      return box;
    }
    function messengerReady() {
      var box = ready("messenger", t("js.onboarding.vrm.messenger_ready"));
      var acts = el("div", "wob-ready-actions");
      if (ctx.shell && ctx.shell.available()) {
        var open = button("wob-link-pill", t("js.onboarding.vrm.open_messenger"), function () { ctx.shell.post("open-messenger", {}); });
        open.setAttribute("data-onboarding-open-messenger", "1");
        acts.appendChild(open);
      }
      var persona = button("wob-link-pill", t("js.onboarding.vrm.pick_persona"), function () { ctx.openSettings("/settings?section=companion_soul"); });
      persona.setAttribute("data-onboarding-persona", "1");
      acts.appendChild(persona);
      box.appendChild(acts);
      return box;
    }
    function choice() {
      var s = tier("enable", "js.onboarding.vrm.tier_enable", false);
      s.querySelector(".wob-tier-label").appendChild(el("code", "wob-tier-key", LEVEL_KEY));
      var seg = el("div", "wob-seg");
      seg.setAttribute("role", "radiogroup");
      seg.setAttribute("aria-label", t("js.onboarding.vrm.tier_enable"));
      LEVELS.forEach(function (id) {
        var b = button("wob-seg-btn", t(LEVEL_LABELS[id]), function () { setLevel(id); });
        b.setAttribute("role", "radio");
        b.setAttribute("aria-checked", st.level === id ? "true" : "false");
        b.setAttribute("data-onboarding-level", id);
        b.setAttribute("data-tier-choice", id);
        b.disabled = st.busy;
        seg.appendChild(b);
      });
      s.appendChild(seg);
      if (st.level === "off") s.appendChild(el("p", "wob-tier-note", t("js.onboarding.vrm.off_note")));
      else if (st.level === "messenger") s.appendChild(messengerReady());
      else if (st.active) s.appendChild(ready("avatar", t("js.onboarding.vrm.ready", activeName())));
      else s.appendChild(el("p", "wob-tier-note", t("js.onboarding.vrm.avatar_note")));
      if (st.level === "avatar") {
        var persona = el("div", "wob-persona");
        persona.setAttribute("data-onboarding-persona-note", "1");
        persona.appendChild(el("p", "wob-tier-note", t("js.onboarding.vrm.persona_note")));
        var pick = button("wob-link-pill", t("js.onboarding.vrm.pick_persona"), function () { ctx.openSettings("/settings?section=companion_soul"); });
        pick.setAttribute("data-onboarding-persona", "1");
        persona.appendChild(pick);
        s.appendChild(persona);
      }
      return s;
    }
    // optIn is the collapsed avatar tier below the avatar level: one dimmed,
    // inert note that the avatar level opens the cast and the upload.
    function optIn() {
      var s = tier("avatar", "js.onboarding.vrm.tier_avatar", true);
      tierPill(s, t("js.onboarding.vrm.avatar_optional"));
      s.appendChild(el("p", "wob-tier-note", t(st.level === "messenger" ? "js.onboarding.vrm.messenger_cast_note" : "js.onboarding.vrm.off_cast_note")));
      return s;
    }
    // tile draws the card's icon as an inline SVG (a sparkle for the official
    // cast, an upload arrow for your own file); a CSS data: URI would inline
    // an image into every page that ships this stylesheet.
    var SIL_PATHS = {
      official: ["M12 3l2.2 5.8L20 11l-5.8 2.2L12 19l-2.2-5.8L4 11l5.8-2.2z"],
      byo: ["M12 16V4M7 9l5-5 5 5", "M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2"]
    };
    function tile(kind) {
      var sil = el("span", "wob-sil");
      sil.setAttribute("data-sil", kind);
      sil.setAttribute("aria-hidden", "true");
      if (typeof document.createElementNS === "function") {
        var ns = "http://www.w3.org/2000/svg";
        var svg = document.createElementNS(ns, "svg");
        [["viewBox", "0 0 24 24"], ["fill", "none"], ["stroke", "currentColor"], ["stroke-width", "2"],
          ["stroke-linecap", "round"], ["stroke-linejoin", "round"]].forEach(function (a) { svg.setAttribute(a[0], a[1]); });
        (SIL_PATHS[kind] || []).forEach(function (d) {
          var path = document.createElementNS(ns, "path");
          path.setAttribute("d", d);
          svg.appendChild(path);
        });
        sil.appendChild(svg);
      }
      return sil;
    }
    // inUse answers whether the pack a card put in place is still the active
    // one at the avatar level.
    function inUse(id) {
      return st.level === "avatar" && !!id && st.active === id;
    }
    function castCard(kind, title, text) {
      var a = el("article", "wob-castcard");
      a.setAttribute("data-cast", kind);
      a.appendChild(tile(kind));
      var body = el("div", "wob-cast-body");
      body.appendChild(el("strong", "wob-cast-title", title));
      body.appendChild(el("span", "wob-cast-text", text));
      a.appendChild(body);
      return { card: a, body: body };
    }
    function castButton(on, label, run) {
      var b = button("wob-btn " + (on ? "wob-ghost" : "wob-primary") + " wob-cast-btn", on ? t("js.onboarding.vrm.in_use") : label, run);
      if (on) b.setAttribute("data-in-use", "1");
      return b;
    }
    function officialCard() {
      var o = st.official, on = inUse(st.officialId);
      var c = castCard("official", t("js.onboarding.vrm.official_title"), t("js.onboarding.vrm.official_text"));
      c.card.setAttribute("data-state", o.state);
      var get = castButton(on, t("js.onboarding.vrm.official_get"), official);
      get.setAttribute("data-onboarding-official", "1");
      get.disabled = on || st.busy || o.state === "empty";
      c.body.appendChild(get);
      return c.card;
    }
    // byoCard picks a .vrm through a file input; a file dropped on the card
    // imports the same way.
    function byoCard() {
      var on = inUse(st.byoId);
      var c = castCard("byo", t("js.onboarding.vrm.tier_byo"), t("js.onboarding.vrm.byo_text"));
      var z = c.card;
      z.setAttribute("data-onboarding-drop", "card");
      if (st.busy) z.setAttribute("aria-busy", "true");
      var input = el("input", "wob-sr");
      input.type = "file";
      input.accept = ".vrm";
      input.tabIndex = -1;
      input.setAttribute("aria-label", t("js.onboarding.vrm.choose"));
      input.setAttribute("data-onboarding-file", "1");
      input.addEventListener("change", function () {
        var f = input.files && input.files[0];
        input.value = "";
        if (f) handleFile(f);
      });
      z.appendChild(input);
      var apply = castButton(on, t("js.onboarding.vrm.byo_apply"), function () { if (!st.busy) input.click(); });
      apply.setAttribute("data-onboarding-byo", "1");
      apply.disabled = st.busy;
      c.body.appendChild(apply);
      var discovery = el("p", "wob-cast-text");
      window.WsVrmDiscovery.renderDiscovery(discovery, t("js.onboarding.vrm.discovery"), function (text) { return el("span", "", text); },
        function (label) { return el("a", "wob-link", label); });
      c.body.appendChild(discovery);
      z.addEventListener("dragover", function (e) {
        e.preventDefault();
        if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
        z.setAttribute("data-over", "1");
      });
      // Moving over the card's own children fires dragleave on the card; only
      // leaving the card itself clears the highlight.
      z.addEventListener("dragleave", function (e) {
        if (e && e.relatedTarget && z.contains(e.relatedTarget)) return;
        z.removeAttribute("data-over");
      });
      z.addEventListener("drop", function (e) {
        e.preventDefault();
        z.removeAttribute("data-over");
        var f = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0];
        if (f) handleFile(f);
      });
      return z;
    }
    function cast() {
      var s = tier("official", "js.onboarding.vrm.tier_avatar", false);
      tierPill(s, t("js.onboarding.vrm.avatar_active"));
      var grid = el("div", "wob-cast");
      grid.appendChild(officialCard());
      grid.appendChild(byoCard());
      s.appendChild(grid);
      var o = st.official;
      if (o.text) {
        var n = el("p", o.state === "error" ? "wob-feedback" : "wob-note", o.text);
        n.setAttribute("data-onboarding-official-note", o.state);
        n.setAttribute("role", o.state === "error" ? "alert" : "status");
        if (o.state === "error") n.setAttribute("data-kind", "err");
        s.appendChild(n);
      }
      return s;
    }
    function packCard(p) {
      var on = st.level === "avatar" && st.active === p.id;
      var c = el("article", "wob-pack");
      c.setAttribute("data-pack", p.id);
      if (on) c.setAttribute("data-active", "1");
      var g = el("span", "wob-glyph", String(p.name || p.id).charAt(0).toUpperCase());
      g.setAttribute("aria-hidden", "true");
      c.appendChild(g);
      c.appendChild(el("span", "wob-pack-name", p.name || p.id));
      var b = button("wob-btn " + (on ? "wob-ghost" : "wob-primary"), t(on ? "js.onboarding.vrm.in_use" : "js.onboarding.vrm.use"), function () {
        if (on || st.busy) return;
        st.busy = true;
        render();
        activate(p.id).then(function (w) {
          if (st.disposed) return;
          st.busy = false;
          if (w.ok) picked(p.name || p.id);
          else st.feedback = { kind: "err", text: t("js.onboarding.vrm.save_failed") };
          render();
        });
      });
      b.disabled = on || st.busy;
      b.setAttribute("data-onboarding-use", p.id);
      c.appendChild(b);
      return c;
    }
    // installed lists the VRM packs already on disk as quick picks; with none
    // the two cards above are the whole avatar tier.
    function installed() {
      var s = el("section", "wob-tier wob-installed");
      s.setAttribute("data-tier", "installed");
      s.appendChild(el("p", "wob-sub", t("js.onboarding.vrm.packs")));
      var list = el("div", "wob-packs");
      st.packs.forEach(function (p) { list.appendChild(packCard(p)); });
      s.appendChild(list);
      var link = button("wob-link", t("js.onboarding.vrm.settings_link"), function () { ctx.openSettings("/settings?section=companion_avatars"); });
      link.setAttribute("data-onboarding-settings", "companion");
      var acts = el("div", "wob-step-acts");
      acts.appendChild(link);
      s.appendChild(acts);
      return s;
    }
    function render() {
      if (st.disposed) return;
      root.textContent = "";
      root.setAttribute("data-level", st.level);
      root.appendChild(el("h3", "wob-step-title", t("js.onboarding.vrm.title")));
      root.appendChild(el("p", "wob-step-lead", t("js.onboarding.vrm.lead")));
      root.appendChild(about());
      if (st.loading) {
        var w = el("p", "wob-loading", t("js.onboarding.vrm.loading"));
        w.setAttribute("role", "status");
        root.appendChild(w);
        return;
      }
      root.setAttribute("data-state", st.packs.length ? "populated" : "empty");
      root.appendChild(choice());
      if (st.level !== "off") root.appendChild(agentControls());
      if (st.level === "avatar") {
        root.appendChild(cast());
        if (st.packs.length) root.appendChild(installed());
      } else {
        root.appendChild(optIn());
      }
      root.appendChild(weatherHost);
      if (st.feedback) {
        var f = el("p", "wob-feedback", st.feedback.text);
        f.setAttribute("data-kind", st.feedback.kind);
        f.setAttribute("role", st.feedback.kind === "err" ? "alert" : "status");
        root.appendChild(f);
      }
    }

    renderWeather();
    render();
    load();
    loadWeather();
    return {
      dispose: function () { st.disposed = true; agents.seq++; if (agents.channel) agents.channel.close(); root.remove(); },
      handleFile: handleFile,
      official: official,
      setLevel: setLevel
    };
  }

  NS.vrm = {
    mount: mount, readLevel: readLevel, validate: validate, stem: stem, vrmPacks: vrmPacks, errorText: errorText, importUrl: importUrl,
    officialPick: officialPick, installedPack: installedPack, MAX_BYTES: MAX_BYTES
  };
})();
