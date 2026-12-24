/* Dedicated renderer for the Appearance settings section: per-device theme
 * segmented control, 5-area font cards with curated presets, lazy local-font
 * fuzzy combobox, free-text CSS font-family validation, and static search entries.
 * Loaded before dashboard-settings-search.js and dashboard-settings.js. */
(function () {
  "use strict";

  var SVG_NS = "http://www.w3.org/2000/svg";
  var AREA_ORDER = ["ui", "chat", "code", "term", "messenger"];
  var DROPDOWN_LIMIT = 60;

  // Literal i18n keys per area so wsi18n static key sweeps see every entry.
  var AREA_SPECS = {
    ui: {
      cssVar: "--ws-font-ui",
      target: "appearance-font-ui",
      icon: "monitor",
      labelKey: "js.settings.appearance.font.ui.label",
      descKey: "js.settings.appearance.font.ui.description",
      presetsAriaKey: "js.settings.appearance.font.ui.presets_aria",
      inputAriaKey: "js.settings.appearance.font.ui.input_aria",
      resetAriaKey: "js.settings.appearance.font.ui.reset_aria",
      searchKey: "js.settings.appearance.search.font_ui",
      placeholder: 'system-ui, -apple-system, "Segoe UI", "Noto Sans KR", sans-serif',
      presets: [
        { labelKey: "js.settings.appearance.preset.system_ui", value: "" },
        { label: "Pretendard", value: '"Pretendard", "Pretendard Variable", "Noto Sans KR", sans-serif' },
        { label: "Inter", value: '"Inter", "Noto Sans KR", sans-serif' },
        { label: "Segoe UI", value: '"Segoe UI", "Malgun Gothic", sans-serif' }
      ]
    },
    chat: {
      cssVar: "--ws-font-chat",
      target: "appearance-font-chat",
      icon: "chat",
      labelKey: "js.settings.appearance.font.chat.label",
      descKey: "js.settings.appearance.font.chat.description",
      presetsAriaKey: "js.settings.appearance.font.chat.presets_aria",
      inputAriaKey: "js.settings.appearance.font.chat.input_aria",
      resetAriaKey: "js.settings.appearance.font.chat.reset_aria",
      searchKey: "js.settings.appearance.search.font_chat",
      placeholder: 'system-ui, "Noto Sans KR", sans-serif',
      presets: [
        { labelKey: "js.settings.appearance.preset.system_ui", value: "" },
        { label: "Pretendard", value: '"Pretendard", "Noto Sans KR", sans-serif' },
        { label: "Noto Sans KR", value: '"Noto Sans KR", "Apple SD Gothic Neo", sans-serif' },
        { label: "Georgia (Serif)", value: 'Georgia, "Noto Serif KR", "Batang", serif' }
      ]
    },
    code: {
      cssVar: "--ws-font-code",
      target: "appearance-font-code",
      icon: "code",
      labelKey: "js.settings.appearance.font.code.label",
      descKey: "js.settings.appearance.font.code.description",
      presetsAriaKey: "js.settings.appearance.font.code.presets_aria",
      inputAriaKey: "js.settings.appearance.font.code.input_aria",
      resetAriaKey: "js.settings.appearance.font.code.reset_aria",
      searchKey: "js.settings.appearance.search.font_code",
      placeholder: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace",
      presets: [
        { labelKey: "js.settings.appearance.preset.system_mono", value: "" },
        { label: "JetBrains Mono", value: '"JetBrains Mono", "D2Coding", monospace' },
        { label: "Cascadia Code", value: '"Cascadia Code", Consolas, monospace' },
        { label: "Fira Code", value: '"Fira Code", Menlo, monospace' },
        { label: "Consolas", value: 'Consolas, "Courier New", monospace' }
      ]
    },
    term: {
      cssVar: "--ws-font-term",
      target: "appearance-font-term",
      icon: "terminal",
      labelKey: "js.settings.appearance.font.term.label",
      descKey: "js.settings.appearance.font.term.description",
      presetsAriaKey: "js.settings.appearance.font.term.presets_aria",
      inputAriaKey: "js.settings.appearance.font.term.input_aria",
      resetAriaKey: "js.settings.appearance.font.term.reset_aria",
      searchKey: "js.settings.appearance.search.font_term",
      placeholder: "ui-monospace, Menlo, Consolas, monospace",
      badgeKey: "js.settings.appearance.font.term.badge",
      badgeHintKey: "js.settings.appearance.font.term.badge_hint",
      presets: [
        { labelKey: "js.settings.appearance.preset.system_mono", value: "" },
        { label: "JetBrains Mono", value: '"JetBrains Mono", monospace' },
        { label: "MesloLGS NF", value: '"MesloLGS NF", "Hack Nerd Font", monospace' },
        { label: "D2Coding", value: '"D2Coding", "NanumGothicCoding", monospace' },
        { label: "Cascadia Mono", value: '"Cascadia Mono", Consolas, monospace' }
      ]
    },
    messenger: {
      cssVar: "--ws-font-messenger",
      target: "appearance-font-messenger",
      icon: "companion",
      labelKey: "js.settings.appearance.font.messenger.label",
      descKey: "js.settings.appearance.font.messenger.description",
      presetsAriaKey: "js.settings.appearance.font.messenger.presets_aria",
      inputAriaKey: "js.settings.appearance.font.messenger.input_aria",
      resetAriaKey: "js.settings.appearance.font.messenger.reset_aria",
      searchKey: "js.settings.appearance.search.font_messenger",
      placeholderKey: "js.settings.appearance.font.messenger.placeholder",
      presets: [
        { labelKey: "js.settings.appearance.preset.follow_ui", value: "" },
        { label: "Pretendard", value: '"Pretendard", "Noto Sans KR", sans-serif' },
        { label: "NanumSquareRound", value: '"NanumSquareRound", "Noto Sans KR", sans-serif' },
        { label: "Noto Sans KR", value: '"Noto Sans KR", "Malgun Gothic", sans-serif' }
      ]
    }
  };

  function makeIcon(name) {
    var svg = document.createElementNS(SVG_NS, "svg");
    svg.setAttribute("class", "i");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    function add(tag, attrs) {
      var n = document.createElementNS(SVG_NS, tag);
      Object.keys(attrs).forEach(function (k) { n.setAttribute(k, attrs[k]); });
      svg.append(n);
    }
    switch (name) {
      case "type":
        add("path", { d: "M4 7V4h16v3M9 20h6M12 4v16" });
        break;
      case "device":
        add("rect", { x: "3", y: "4", width: "18", height: "12", rx: "2" });
        add("path", { d: "M2 20h20" });
        break;
      case "sun":
        add("circle", { cx: "12", cy: "12", r: "4" });
        add("path", { d: "M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41" });
        break;
      case "moon":
        add("path", { d: "M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79Z" });
        break;
      case "monitor":
        add("rect", { x: "2", y: "3", width: "20", height: "14", rx: "2" });
        add("path", { d: "M8 21h8M12 17v4" });
        break;
      case "chat":
        add("path", { d: "M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2Z" });
        break;
      case "code":
        add("polyline", { points: "16 18 22 12 16 6" });
        add("polyline", { points: "8 6 2 12 8 18" });
        break;
      case "terminal":
        add("polyline", { points: "4 17 10 11 4 5" });
        add("line", { x1: "12", y1: "19", x2: "20", y2: "19" });
        break;
      case "companion":
        add("rect", { x: "4", y: "6", width: "16", height: "13", rx: "5" });
        add("path", { d: "M12 2v4" });
        add("circle", { cx: "9.5", cy: "12", r: "1.2", fill: "currentColor", stroke: "none" });
        add("circle", { cx: "14.5", cy: "12", r: "1.2", fill: "currentColor", stroke: "none" });
        add("path", { d: "M9.5 15.5c1 .8 4 .8 5 0" });
        break;
      case "undo":
        add("path", { d: "M3 7v6h6" });
        add("path", { d: "M21 17a9 9 0 0 0-9-9 9 9 0 0 0-6 2.3L3 13" });
        break;
      case "chevron-down":
        add("path", { d: "m6 9 6 6 6-6" });
        break;
    }
    return svg;
  }

  function fallbackSanitize(value) {
    if (window.WsAppearanceFonts && typeof window.WsAppearanceFonts.sanitize === "function") {
      return window.WsAppearanceFonts.sanitize(value);
    }
    if (typeof value !== "string") return "";
    var trimmed = value.trim();
    return trimmed.length > 256 || /[;{}<]|url\(/i.test(trimmed) ? "" : trimmed;
  }

  function formatFamilyValue(family) {
    var name = String(family || "").trim();
    if (!name) return "";
    if (/^[A-Za-z0-9-]+$/.test(name)) return name;
    return '"' + name.replace(/["\\]/g, "") + '"';
  }

  function matchIndices(query, candidate) {
    var q = String(query || "").trim().toLowerCase();
    if (!q) return [];
    var text = String(candidate || "").toLowerCase();
    var bestSpan = Infinity;
    var best = null;
    for (var first = 0; first < text.length; first++) {
      if (text[first] !== q[0]) continue;
      var pos = first;
      var idxs = [first];
      var i = 1;
      for (; i < q.length; i++) {
        pos = text.indexOf(q[i], pos + 1);
        if (pos < 0) break;
        idxs.push(pos);
      }
      if (i === q.length && pos - first < bestSpan) {
        bestSpan = pos - first;
        best = idxs;
      }
    }
    return best || [];
  }

  function appendHighlightedFamily(container, text, query) {
    var indices = matchIndices(query, text);
    if (!indices.length) {
      container.textContent = text;
      return;
    }
    var hitSet = new Set(indices);
    var buf = "";
    var inMark = false;
    function flush() {
      if (!buf) return;
      if (inMark) {
        var m = document.createElement("mark");
        m.textContent = buf;
        container.append(m);
      } else {
        container.append(document.createTextNode(buf));
      }
      buf = "";
    }
    for (var i = 0; i < text.length; i++) {
      var hit = hitSet.has(i);
      if (hit !== inMark) {
        flush();
        inMark = hit;
      }
      buf += text[i];
    }
    flush();
  }

  // Mirrors lib/user-alert-sound-pref.ts (the alert controller and the alert
  // history popover read the same key and listen for the same window event).
  var SOUND_PREF_KEY = "ws.userAlert.soundEnabled";
  var SOUND_PREF_EVENT = "ws-user-alert-sound-pref";

  function readSoundEnabled() {
    try { return window.localStorage.getItem(SOUND_PREF_KEY) !== "0"; } catch (_) { return true; }
  }

  var BADGE_STYLES = [
    { id: "s0", labelKey: "js.settings.appearance.badge.s0.label", descKey: "js.settings.appearance.badge.s0.description" },
    { id: "s1", labelKey: "js.settings.appearance.badge.s1.label", descKey: "js.settings.appearance.badge.s1.description" },
    { id: "s2", labelKey: "js.settings.appearance.badge.s2.label", descKey: "js.settings.appearance.badge.s2.description" },
    { id: "s3", labelKey: "js.settings.appearance.badge.s3.label", descKey: "js.settings.appearance.badge.s3.description" },
    { id: "s4", labelKey: "js.settings.appearance.badge.s4.label", descKey: "js.settings.appearance.badge.s4.description" },
    { id: "s5", labelKey: "js.settings.appearance.badge.s5.label", descKey: "js.settings.appearance.badge.s5.description" },
    { id: "s6", labelKey: "js.settings.appearance.badge.s6.label", descKey: "js.settings.appearance.badge.s6.description" },
    { id: "s7", labelKey: "js.settings.appearance.badge.s7.label", descKey: "js.settings.appearance.badge.s7.description" }
  ];

  function searchEntries(tr) {
    var entries = [{
      kind: "static",
      key: "ws_dashboard_theme",
      target: "appearance-theme",
      section: "appearance",
      label: tr("js.settings.appearance.theme.label"),
      description: tr("js.settings.appearance.theme.description"),
      keywords: tr("js.settings.appearance.search.theme")
    }, {
      kind: "static",
      key: "ws_dashboard_hb_style",
      target: "appearance-badge-style",
      section: "appearance",
      label: tr("js.settings.appearance.badge.label"),
      description: tr("js.settings.appearance.badge.description"),
      keywords: BADGE_STYLES.map(function (preset) {
        return preset.id + " " + tr(preset.labelKey);
      }).join(" ")
    }, {
      kind: "static",
      key: SOUND_PREF_KEY,
      target: "appearance-alert-sound",
      section: "appearance",
      label: tr("js.settings.alertsound.label"),
      description: tr("js.settings.alertsound.description"),
      keywords: "alert sound mute volume alarm chime audio"
    }];
    AREA_ORDER.forEach(function (area) {
      var spec = AREA_SPECS[area];
      entries.push({
        kind: "static",
        key: spec.cssVar,
        target: spec.target,
        section: "appearance",
        label: tr(spec.labelKey),
        description: tr(spec.descKey),
        keywords: tr(spec.searchKey)
      });
    });
    if (window.WsSettingsAppearanceMessenger && typeof window.WsSettingsAppearanceMessenger.searchEntry === "function") {
      entries.push(window.WsSettingsAppearanceMessenger.searchEntry(tr));
    }
    // Weather and ShaderPack dev folders moved to the Scenery section, which
    // owns their search entries.
    return entries;
  }

  function create(ctx) {
    var el = ctx.el;
    var button = ctx.button;
    var append = ctx.append;
    var tr = ctx.tr;
    var view = ctx.view;

    var moduleUrl = view && view.dataset ? (view.dataset.appearanceFontsModule || "") : "";
    var fontsMod = ctx.fontsModule || null;
    var fontsModPromise = null;

    function loadFontsModule() {
      if (fontsMod) return Promise.resolve(fontsMod);
      if (!moduleUrl) return Promise.resolve(null);
      if (!fontsModPromise) {
        // Eagerly import the pure-logic module without invoking queryLocalFonts(),
        // so user activation is preserved when the user later opens a picker.
        fontsModPromise = import(moduleUrl).then(function (m) {
          fontsMod = m;
          return m;
        }).catch(function () {
          return null;
        });
      }
      return fontsModPromise;
    }

    function hasLocalFontsAPI() {
      return typeof window.queryLocalFonts === "function";
    }

    function sanitize(value) {
      return fontsMod ? fontsMod.sanitizeFontFamily(value) : fallbackSanitize(value);
    }

    function readCurrentFonts() {
      if (fontsMod) return Object.assign({}, fontsMod.readFonts());
      if (window.WsAppearanceFonts && typeof window.WsAppearanceFonts.read === "function") {
        var raw = window.WsAppearanceFonts.read();
        var clean = {};
        AREA_ORDER.forEach(function (area) {
          var v = fallbackSanitize(raw[area]);
          if (v) clean[area] = v;
        });
        return clean;
      }
      return {};
    }

    function writeCurrentFonts(prefs) {
      if (fontsMod) {
        fontsMod.writeFonts(prefs);
        fontsMod.applyFonts(prefs, document.documentElement);
        return;
      }
      var clean = {};
      AREA_ORDER.forEach(function (area) {
        var v = fallbackSanitize(prefs[area]);
        if (v) clean[area] = v;
      });
      try {
        window.localStorage.setItem("ws_dashboard_fonts", JSON.stringify(clean));
      } catch (_) {}
      if (window.WsAppearanceFonts && typeof window.WsAppearanceFonts.apply === "function") {
        window.WsAppearanceFonts.apply(clean);
      } else {
        AREA_ORDER.forEach(function (area) {
          var key = "--ws-font-" + area;
          if (clean[area]) document.documentElement.style.setProperty(key, clean[area]);
          else document.documentElement.style.removeProperty(key);
        });
      }
    }

    function filterFamilies(query, candidates) {
      if (fontsMod && typeof fontsMod.fuzzyFilter === "function") {
        return fontsMod.fuzzyFilter(query, candidates, DROPDOWN_LIMIT);
      }
      var q = String(query || "").trim().toLowerCase();
      if (!q) return candidates.slice(0, DROPDOWN_LIMIT);
      return candidates.filter(function (c) {
        return matchIndices(q, c).length > 0;
      }).slice(0, DROPDOWN_LIMIT);
    }

    var state = {
      localState: hasLocalFontsAPI() ? "idle" : "unavailable",
      localFamilies: null,
      localPromise: null,
      openArea: null,
      pendingArea: null,
      pendingShowAll: false,
      activeOptions: [],
      activeIndex: -1,
      cardRefs: {},
      themeButtons: {},
      resetAllBtn: null,
      destroyed: false
    };

    function syncLocalAvailability() {
      var available = state.localState !== "unavailable" && hasLocalFontsAPI();
      if (!available) state.localState = "unavailable";
      AREA_ORDER.forEach(function (area) {
        var ref = state.cardRefs[area];
        if (!ref) return;
        ref.toggleBtn.hidden = !available;
        ref.comboWrap.classList.toggle("no-local-fonts", !available);
      });
      if (!available) closeDropdowns();
    }

    function currentTheme() {
      if (window.WsAppearanceTheme && typeof window.WsAppearanceTheme.get === "function") {
        return window.WsAppearanceTheme.get();
      }
      return document.documentElement.dataset.theme === "light" ? "light" : "dark";
    }

    function syncTheme() {
      var active = currentTheme();
      ["dark", "light"].forEach(function (mode) {
        if (state.themeButtons[mode]) {
          state.themeButtons[mode].setAttribute("aria-pressed", String(active === mode));
        }
      });
    }

    function setInvalid(area, show) {
      var ref = state.cardRefs[area];
      if (!ref) return;
      ref.card.classList.toggle("is-invalid", !!show);
      ref.input.setAttribute("aria-invalid", show ? "true" : "false");
      ref.errorEl.hidden = !show;
      ref.errorEl.textContent = show ? tr("js.settings.appearance.error.invalid_font") : "";
    }

    function syncCardUI(area, prefs, preserveInput) {
      var ref = state.cardRefs[area];
      if (!ref) return;
      var stored = prefs[area] || "";
      if (!preserveInput) {
        if (ref.input.value !== stored) ref.input.value = stored;
        setInvalid(area, false);
      }
      ref.card.classList.toggle("is-custom", stored !== "");
      ref.resetBtn.disabled = stored === "" && ref.input.value.trim() === "";
      ref.pills.forEach(function (pill) {
        pill.setAttribute("aria-pressed", String(pill.dataset.fontPreset === stored));
      });
    }

    function syncFonts() {
      var prefs = readCurrentFonts();
      var anyCustom = false;
      AREA_ORDER.forEach(function (area) {
        if (prefs[area]) anyCustom = true;
        syncCardUI(area, prefs, false);
      });
      if (state.resetAllBtn) state.resetAllBtn.disabled = !anyCustom;
    }

    function updateResetAll(prefs) {
      if (!state.resetAllBtn) return;
      var any = AREA_ORDER.some(function (area) {
        var ref = state.cardRefs[area];
        return !!(prefs[area] || (ref && ref.input.value.trim()));
      });
      state.resetAllBtn.disabled = !any;
    }

    function commitAreaFont(area, rawValue, preserveInput) {
      var prefs = readCurrentFonts();
      var trimmed = String(rawValue || "").trim();
      if (!trimmed) {
        delete prefs[area];
        setInvalid(area, false);
        writeCurrentFonts(prefs);
        syncCardUI(area, prefs, !!preserveInput);
        updateResetAll(prefs);
        return true;
      }
      var clean = sanitize(rawValue);
      if (!clean) {
        setInvalid(area, true);
        var ref = state.cardRefs[area];
        if (ref) ref.resetBtn.disabled = false;
        updateResetAll(prefs);
        return false;
      }
      setInvalid(area, false);
      prefs[area] = clean;
      writeCurrentFonts(prefs);
      syncCardUI(area, prefs, !!preserveInput);
      updateResetAll(prefs);
      return true;
    }

    function closeDropdowns() {
      var wasOpen = state.openArea !== null;
      state.openArea = null;
      state.pendingArea = null;
      state.activeOptions = [];
      state.activeIndex = -1;
      AREA_ORDER.forEach(function (area) {
        var ref = state.cardRefs[area];
        if (!ref) return;
        ref.card.classList.remove("is-dropdown-open");
        ref.dropdown.hidden = true;
        ref.input.setAttribute("aria-expanded", "false");
        ref.input.removeAttribute("aria-activedescendant");
      });
      return wasOpen;
    }

    function setActiveOption(area, idx) {
      var ref = state.cardRefs[area];
      if (!ref) return;
      state.activeIndex = idx;
      var opts = ref.dropdown.querySelectorAll(".font-opt");
      for (var i = 0; i < opts.length; i++) {
        var isCur = i === state.activeIndex;
        opts[i].classList.toggle("is-highlighted", isCur);
        opts[i].setAttribute("aria-selected", String(isCur));
      }
      if (state.activeIndex >= 0 && opts[state.activeIndex]) {
        ref.input.setAttribute("aria-activedescendant", opts[state.activeIndex].id);
        if (typeof opts[state.activeIndex].scrollIntoView === "function") {
          opts[state.activeIndex].scrollIntoView({ block: "nearest" });
        }
      } else {
        ref.input.removeAttribute("aria-activedescendant");
      }
    }

    function selectFamily(area, family) {
      var ref = state.cardRefs[area];
      var value = formatFamilyValue(family);
      if (ref) ref.input.value = value;
      commitAreaFont(area, value, false);
      closeDropdowns();
    }

    var controls = window.WsSettingsAppearanceControls.create({
      ctx: ctx,
      el: el,
      button: button,
      tr: tr,
      AREA_ORDER: AREA_ORDER,
      AREA_SPECS: AREA_SPECS,
      BADGE_STYLES: BADGE_STYLES,
      SOUND_PREF_KEY: SOUND_PREF_KEY,
      SOUND_PREF_EVENT: SOUND_PREF_EVENT,
      makeIcon: makeIcon,
      formatFamilyValue: formatFamilyValue,
      appendHighlightedFamily: appendHighlightedFamily,
      readSoundEnabled: readSoundEnabled,
      state: state,
      loadFontsModule: loadFontsModule,
      getFontsMod: function () { return fontsMod; },
      hasLocalFontsAPI: hasLocalFontsAPI,
      readCurrentFonts: readCurrentFonts,
      writeCurrentFonts: writeCurrentFonts,
      filterFamilies: filterFamilies,
      syncLocalAvailability: syncLocalAvailability,
      syncTheme: syncTheme,
      syncFonts: syncFonts,
      commitAreaFont: commitAreaFont,
      closeDropdowns: closeDropdowns,
      setActiveOption: setActiveOption,
      selectFamily: selectFamily
    });

    function destroy() {
      state.destroyed = true;
      closeDropdowns();
      controls.teardown();
    }

    // Begin loading the ES module eagerly without touching queryLocalFonts.
    loadFontsModule().then(function () {
      if (!state.destroyed) controls.sync();
    });
    controls.sync();

    return {
      element: controls.root,
      sync: controls.sync,
      closeDropdowns: closeDropdowns,
      destroy: destroy,
      _readyForTest: function () { return state.localPromise || loadFontsModule(); }
    };
  }

  window.WsSettingsAppearance = {
    create: create,
    searchEntries: searchEntries,
    areas: AREA_ORDER.slice()
  };
})();
