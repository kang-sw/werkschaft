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

    var localState = hasLocalFontsAPI() ? "idle" : "unavailable";
    var localFamilies = null;
    var localPromise = null;
    var openArea = null;
    var pendingArea = null;
    var pendingShowAll = false;
    var activeOptions = [];
    var activeIndex = -1;
    var cardRefs = {};
    var themeButtons = {};
    var resetAllBtn = null;
    var destroyed = false;

    function syncLocalAvailability() {
      var available = localState !== "unavailable" && hasLocalFontsAPI();
      if (!available) localState = "unavailable";
      AREA_ORDER.forEach(function (area) {
        var ref = cardRefs[area];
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
        if (themeButtons[mode]) {
          themeButtons[mode].setAttribute("aria-pressed", String(active === mode));
        }
      });
    }

    function setInvalid(area, show) {
      var ref = cardRefs[area];
      if (!ref) return;
      ref.card.classList.toggle("is-invalid", !!show);
      ref.input.setAttribute("aria-invalid", show ? "true" : "false");
      ref.errorEl.hidden = !show;
      ref.errorEl.textContent = show ? tr("js.settings.appearance.error.invalid_font") : "";
    }

    function syncCardUI(area, prefs, preserveInput) {
      var ref = cardRefs[area];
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
      if (resetAllBtn) resetAllBtn.disabled = !anyCustom;
    }

    function updateResetAll(prefs) {
      if (!resetAllBtn) return;
      var any = AREA_ORDER.some(function (area) {
        var ref = cardRefs[area];
        return !!(prefs[area] || (ref && ref.input.value.trim()));
      });
      resetAllBtn.disabled = !any;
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
        var ref = cardRefs[area];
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
      var wasOpen = openArea !== null;
      openArea = null;
      pendingArea = null;
      activeOptions = [];
      activeIndex = -1;
      AREA_ORDER.forEach(function (area) {
        var ref = cardRefs[area];
        if (!ref) return;
        ref.card.classList.remove("is-dropdown-open");
        ref.dropdown.hidden = true;
        ref.input.setAttribute("aria-expanded", "false");
        ref.input.removeAttribute("aria-activedescendant");
      });
      return wasOpen;
    }

    function setActiveOption(area, idx) {
      var ref = cardRefs[area];
      if (!ref) return;
      activeIndex = idx;
      var opts = ref.dropdown.querySelectorAll(".font-opt");
      for (var i = 0; i < opts.length; i++) {
        var isCur = i === activeIndex;
        opts[i].classList.toggle("is-highlighted", isCur);
        opts[i].setAttribute("aria-selected", String(isCur));
      }
      if (activeIndex >= 0 && opts[activeIndex]) {
        ref.input.setAttribute("aria-activedescendant", opts[activeIndex].id);
        if (typeof opts[activeIndex].scrollIntoView === "function") {
          opts[activeIndex].scrollIntoView({ block: "nearest" });
        }
      } else {
        ref.input.removeAttribute("aria-activedescendant");
      }
    }

    function selectFamily(area, family) {
      var ref = cardRefs[area];
      var value = formatFamilyValue(family);
      if (ref) ref.input.value = value;
      commitAreaFont(area, value, false);
      closeDropdowns();
    }

    function renderDropdown(area, query, showAll) {
      if (destroyed || localState !== "ready" || !Array.isArray(localFamilies) || !localFamilies.length) {
        return;
      }
      var ref = cardRefs[area];
      if (!ref) return;

      closeDropdowns();
      var q = showAll ? "" : String(query || "").trim();
      var matches = filterFamilies(q, localFamilies);
      activeOptions = matches;
      activeIndex = matches.length ? 0 : -1;

      ref.dropdown.replaceChildren();

      var head = el("div", "font-dd-head");
      head.append(
        el("span", "", tr("js.settings.appearance.combo.count", matches.length)),
        el("span", "", tr("js.settings.appearance.combo.nav_hint"))
      );
      ref.dropdown.append(head);

      var currentStored = readCurrentFonts()[area] || "";
      if (!matches.length) {
        ref.dropdown.append(el("div", "font-dd-empty", tr("js.settings.appearance.combo.empty")));
      } else {
        matches.forEach(function (family, idx) {
          var formatted = formatFamilyValue(family);
          var opt = document.createElement("button");
          opt.type = "button";
          opt.id = ref.listId + "-opt-" + idx;
          opt.className = "font-opt" + (idx === 0 ? " is-highlighted" : "") + (currentStored === formatted ? " is-selected" : "");
          opt.setAttribute("role", "option");
          opt.setAttribute("aria-selected", String(idx === 0));
          opt.dataset.fontFamily = family;

          var nameSpan = el("span", "font-opt-name");
          nameSpan.style.fontFamily = formatted;
          appendHighlightedFamily(nameSpan, family, q);
          opt.append(nameSpan);

          opt.addEventListener("mousedown", function (ev) {
            ev.preventDefault();
          });
          opt.addEventListener("click", function (ev) {
            ev.preventDefault();
            selectFamily(area, family);
          });
          ref.dropdown.append(opt);
        });
      }

      openArea = area;
      ref.card.classList.add("is-dropdown-open");
      ref.dropdown.hidden = false;
      ref.input.setAttribute("aria-expanded", "true");
      if (activeIndex >= 0) {
        ref.input.setAttribute("aria-activedescendant", ref.listId + "-opt-" + activeIndex);
      } else {
        ref.input.removeAttribute("aria-activedescendant");
      }
    }

    function openPickerFromActivation(area, showAll) {
      if (!hasLocalFontsAPI() || localState === "unavailable") {
        syncLocalAvailability();
        return;
      }
      var ref = cardRefs[area];
      if (!ref) return;
      if (localState === "ready") {
        renderDropdown(area, ref.input.value, showAll);
        return;
      }
      pendingArea = area;
      pendingShowAll = !!showAll;
      if (localState === "loading") return;

      localState = "loading";
      // Call loadLocalFamilies synchronously inside this user-activation handler
      // when the module is already loaded (normal browser path).
      var loader = fontsMod && typeof fontsMod.loadLocalFamilies === "function"
        ? fontsMod.loadLocalFamilies()
        : loadFontsModule().then(function (m) {
          if (m && typeof m.loadLocalFamilies === "function") return m.loadLocalFamilies();
          if (!hasLocalFontsAPI()) return null;
          return Promise.resolve().then(function () {
            return window.queryLocalFonts();
          }).then(function (items) {
            var seen = new Set();
            Array.from(items || []).forEach(function (f) {
              if (f && typeof f.family === "string" && f.family) seen.add(f.family);
            });
            return Array.from(seen).sort(function (a, b) { return a.localeCompare(b); });
          }).catch(function () { return null; });
        });

      localPromise = Promise.resolve(loader).then(function (list) {
        if (destroyed) return;
        if (!Array.isArray(list) || !list.length) {
          localState = "unavailable";
          localFamilies = null;
          syncLocalAvailability();
          return;
        }
        localState = "ready";
        localFamilies = list;
        if (pendingArea && cardRefs[pendingArea]) {
          var targetArea = pendingArea;
          var wantAll = pendingShowAll;
          pendingArea = null;
          renderDropdown(targetArea, cardRefs[targetArea].input.value, wantAll);
        }
      }).catch(function () {
        if (destroyed) return;
        localState = "unavailable";
        localFamilies = null;
        syncLocalAvailability();
      });
    }

    function buildSampleWell(area) {
      var well = el("div", "font-sample-well font-sample-" + area);
      well.dataset.fontSample = area;
      well.append(el("span", "sample-tag", tr("js.settings.appearance.preview")));

      if (area === "ui") {
        well.append(
          el("span", "sample-ui-pill", tr("js.settings.appearance.font.ui.sample_pill")),
          el("span", "sample-ui-txt", tr("js.settings.appearance.font.ui.sample"))
        );
      } else if (area === "chat") {
        var line = el("div", "sample-chat-line");
        line.append(
          el("span", "sample-chat-role", tr("js.settings.appearance.font.chat.sample_role")),
          el("span", "sample-chat-txt", tr("js.settings.appearance.font.chat.sample"))
        );
        well.append(line);
      } else if (area === "code") {
        var block = el("div", "sample-code-block");
        block.append(
          el("span", "diff-del", '- const font = "monospace";'),
          el("span", "diff-add", '+ const font = getComputedStyle(root).getPropertyValue("--ws-font-code"); // !== 0')
        );
        well.append(block);
      } else if (area === "term") {
        var tline = el("div", "sample-term-line");
        tline.append(
          el("span", "term-prompt", "~/project"),
          el("span", "term-branch", "(develop)"),
          el("span", "term-cmd", "$ npm test — PASS (0.42s)")
        );
        well.append(tline);
      } else if (area === "messenger") {
        well.append(el("span", "sample-msg-txt", tr("js.settings.appearance.font.messenger.sample")));
      }
      return well;
    }

    function buildFontCard(area) {
      var spec = AREA_SPECS[area];
      var listId = "ap-font-listbox-" + area;

      var card = el("article", "font-card");
      card.dataset.fontArea = area;
      card.dataset.settingsSearchTarget = spec.target;
      card.tabIndex = -1;

      var main = el("div", "font-card-main");
      var head = el("div", "font-card-head");
      var titleRow = el("div", "font-card-title");
      var ico = el("span", "font-area-ico");
      ico.append(makeIcon(spec.icon));
      titleRow.append(ico, el("strong", "", tr(spec.labelKey)), el("code", "skey", spec.cssVar));
      if (spec.badgeKey) {
        var badge = el("span", "nerd-badge", tr(spec.badgeKey));
        badge.title = tr(spec.badgeHintKey);
        titleRow.append(badge);
      }
      head.append(titleRow, el("p", "kdesc", tr(spec.descKey)));

      var controls = el("div", "font-controls");
      var presetsWrap = el("div", "font-presets");
      presetsWrap.setAttribute("role", "group");
      presetsWrap.setAttribute("aria-label", tr(spec.presetsAriaKey));

      var pills = [];
      spec.presets.forEach(function (preset) {
        var pill = button("fpill", preset.labelKey ? tr(preset.labelKey) : preset.label, function () {
          input.value = preset.value;
          commitAreaFont(area, preset.value, false);
          closeDropdowns();
        });
        pill.dataset.fontPreset = preset.value;
        pill.setAttribute("aria-pressed", String(preset.value === ""));
        pills.push(pill);
        presetsWrap.append(pill);
      });

      var inputRow = el("div", "font-input-row");
      var comboWrap = el("div", "font-combobox");
      comboWrap.dataset.fontCombobox = area;

      var input = document.createElement("input");
      input.type = "text";
      input.className = "inp mono font-input";
      input.maxLength = 256;
      input.setAttribute("maxlength", "256");
      input.autocomplete = "off";
      input.spellcheck = false;
      input.dataset.fontInput = area;
      input.setAttribute("role", "combobox");
      input.setAttribute("aria-autocomplete", "list");
      input.setAttribute("aria-expanded", "false");
      input.setAttribute("aria-controls", listId);
      input.setAttribute("aria-invalid", "false");
      input.setAttribute("aria-label", tr(spec.inputAriaKey));
      input.placeholder = spec.placeholderKey ? tr(spec.placeholderKey) : spec.placeholder;

      var toggleBtn = button("combo-toggle", "");
      toggleBtn.dataset.fontComboToggle = area;
      toggleBtn.tabIndex = -1;
      toggleBtn.title = tr("js.settings.appearance.combo.toggle");
      toggleBtn.setAttribute("aria-label", tr("js.settings.appearance.combo.toggle"));
      toggleBtn.append(makeIcon("chevron-down"));

      var dropdown = el("div", "font-dropdown");
      dropdown.id = listId;
      dropdown.setAttribute("role", "listbox");
      dropdown.setAttribute("aria-label", tr(spec.inputAriaKey));
      dropdown.hidden = true;

      comboWrap.append(input, toggleBtn, dropdown);

      var resetBtn = button("reset-icon-btn", "", function () {
        input.value = "";
        commitAreaFont(area, "", false);
        closeDropdowns();
      });
      resetBtn.dataset.fontReset = area;
      resetBtn.title = tr("js.settings.appearance.reset_default");
      resetBtn.setAttribute("aria-label", tr(spec.resetAriaKey));
      resetBtn.append(makeIcon("undo"));

      inputRow.append(comboWrap, resetBtn);

      var errorEl = el("p", "font-error");
      errorEl.dataset.fontError = area;
      errorEl.setAttribute("role", "alert");
      errorEl.hidden = true;

      controls.append(presetsWrap, inputRow, errorEl);
      main.append(head, controls);
      card.append(main, buildSampleWell(area));

      input.addEventListener("click", function () {
        if (openArea !== area) {
          var stored = readCurrentFonts()[area] || "";
          openPickerFromActivation(area, input.value.trim() === stored);
        }
      });

      input.addEventListener("input", function () {
        commitAreaFont(area, input.value, true);
        if (hasLocalFontsAPI() && localState !== "unavailable") {
          openPickerFromActivation(area, false);
        }
      });

      input.addEventListener("keydown", function (ev) {
        if (ev.isComposing) return;
        var isOpen = openArea === area && !dropdown.hidden;
        if (ev.key === "ArrowDown") {
          if (!hasLocalFontsAPI() || localState === "unavailable") return;
          ev.preventDefault();
          if (!isOpen) {
            var stored = readCurrentFonts()[area] || "";
            openPickerFromActivation(area, input.value.trim() === stored);
          } else if (activeOptions.length) {
            setActiveOption(area, activeIndex < 0 ? 0 : (activeIndex + 1) % activeOptions.length);
          }
        } else if (ev.key === "ArrowUp") {
          if (!isOpen) return;
          ev.preventDefault();
          if (activeOptions.length) {
            setActiveOption(area, activeIndex <= 0 ? activeOptions.length - 1 : activeIndex - 1);
          }
        } else if (ev.key === "Enter") {
          if (!isOpen) return;
          if (activeIndex >= 0 && activeOptions[activeIndex]) {
            ev.preventDefault();
            selectFamily(area, activeOptions[activeIndex]);
          }
        } else if (ev.key === "Escape") {
          if (isOpen || pendingArea === area) {
            ev.preventDefault();
            ev.stopPropagation();
            closeDropdowns();
          }
        }
      });

      toggleBtn.addEventListener("mousedown", function (ev) {
        ev.preventDefault();
      });

      toggleBtn.addEventListener("click", function (ev) {
        ev.preventDefault();
        if (openArea === area) {
          closeDropdowns();
        } else {
          if (typeof input.focus === "function") input.focus({ preventScroll: true });
          openPickerFromActivation(area, true);
        }
      });

      cardRefs[area] = {
        card: card,
        comboWrap: comboWrap,
        input: input,
        toggleBtn: toggleBtn,
        dropdown: dropdown,
        listId: listId,
        resetBtn: resetBtn,
        errorEl: errorEl,
        pills: pills
      };
      return card;
    }

    // Build root Appearance view
    var root = el("div", "appearance-view");
    root.dataset.appearanceView = "1";

    var localSection = el("section", "ap-section");
    localSection.dataset.appearanceSection = "local";
    localSection.setAttribute("aria-labelledby", "ap-local-title");

    var secHead = el("div", "ap-section-head");
    var titleWrap = el("div", "ap-section-title-wrap");
    var localTitle = el("h3", "", tr("js.settings.appearance.local.title"));
    localTitle.id = "ap-local-title";
    var scopeBadge = el("span", "scope-badge scope-local");
    scopeBadge.title = tr("js.settings.appearance.local.scope_hint");
    scopeBadge.append(makeIcon("device"), el("span", "", tr("js.settings.appearance.local.scope")));
    titleWrap.append(makeIcon("type"), localTitle, scopeBadge);

    var secActions = el("div", "ap-section-actions");
    resetAllBtn = button("btn-subtle", "", function () {
      writeCurrentFonts({});
      syncFonts();
      closeDropdowns();
    });
    resetAllBtn.dataset.appearanceResetAll = "1";
    resetAllBtn.title = tr("js.settings.appearance.reset_all_hint");
    resetAllBtn.append(makeIcon("undo"), el("span", "", tr("js.settings.appearance.reset_all")));
    secActions.append(resetAllBtn);

    secHead.append(titleWrap, secActions);

    // Theme control card
    var themeGroup = el("div", "sgroup ap-theme-group");
    themeGroup.dataset.settingsSearchTarget = "appearance-theme";
    themeGroup.tabIndex = -1;
    var themeRow = el("div", "srow ap-theme-row");
    var themeMeta = el("div", "kmeta");
    var themeLabelLine = el("div", "klabel-line");
    themeLabelLine.append(
      el("span", "klabel", tr("js.settings.appearance.theme.label")),
      el("code", "skey", "ws_dashboard_theme")
    );
    themeMeta.append(themeLabelLine, el("p", "kdesc", tr("js.settings.appearance.theme.description")));

    var themeRail = el("div", "sctl-rail");
    var themeSeg = el("div", "seg settings-choice theme-seg");
    themeSeg.setAttribute("role", "group");
    themeSeg.setAttribute("aria-label", tr("js.settings.appearance.theme.group_aria"));

    [
      ["dark", "moon", "js.settings.appearance.theme.dark"],
      ["light", "sun", "js.settings.appearance.theme.light"]
    ].forEach(function (pair) {
      var mode = pair[0], iconName = pair[1], labelKey = pair[2];
      var btn = button("", "", function () {
        if (window.WsAppearanceTheme && typeof window.WsAppearanceTheme.set === "function") {
          window.WsAppearanceTheme.set(mode);
        } else {
          document.documentElement.dataset.theme = mode;
        }
        syncTheme();
        if (messengerGallery && typeof messengerGallery.syncTheme === "function") {
          messengerGallery.syncTheme();
        }
      });
      btn.dataset.appearanceTheme = mode;
      btn.setAttribute("aria-pressed", "false");
      btn.append(makeIcon(iconName), el("span", "", tr(labelKey)));
      themeButtons[mode] = btn;
      themeSeg.append(btn);
    });
    themeRail.append(themeSeg);
    themeRow.append(themeMeta, themeRail);
    themeGroup.append(themeRow);

    var badgeGroup = el("div", "sgroup ap-badge-group");
    badgeGroup.dataset.settingsSearchTarget = "appearance-badge-style";
    badgeGroup.tabIndex = -1;
    var badgeLabel = tr("js.settings.appearance.badge.label");
    var badgeGrid = el("div", "ap-badge-grid");
    badgeGrid.setAttribute("role", "group");
    badgeGrid.setAttribute("aria-label", badgeLabel);
    var badgeButtons = BADGE_STYLES.map(function (preset) {
      var id = preset.id;
      var option = button("ap-badge-option", "", function () {
        ctx.setBadgeStyle(id);
      });
      option.dataset.appearanceBadgeStyle = id;
      var samples = el("span", "ap-badge-samples");
      samples.setAttribute("aria-hidden", "true");
      ["agy", "codex", "werk"].forEach(function (harness) {
        var sample = el("span", "hb");
        sample.dataset.h = harness;
        sample.dataset.hbStyle = id;
        samples.append(sample);
      });
      option.append(samples, el("span", "ap-badge-name", id.toUpperCase() + " · " + tr(preset.labelKey)),
        el("span", "ap-badge-desc", tr(preset.descKey)));
      badgeGrid.append(option);
      return option;
    });
    badgeGroup.append(el("span", "klabel", badgeLabel),
      el("p", "kdesc", tr("js.settings.appearance.badge.description")), badgeGrid);
    function syncBadgeStyle() {
      var active = document.documentElement.dataset.hbStyle || "s7";
      badgeButtons.forEach(function (option) {
        option.setAttribute("aria-pressed", String(option.dataset.appearanceBadgeStyle === active));
      });
    }

    // Five font-area cards in canonical order
    var fontCards = el("div", "font-cards");
    AREA_ORDER.forEach(function (area) {
      fontCards.append(buildFontCard(area));
    });

    // Browser-local alert sound toggle (default ON); mirrors the alert popover.
    var soundGroup = el("div", "sgroup ap-sound-group");
    soundGroup.dataset.settingsSearchTarget = "appearance-alert-sound";
    soundGroup.tabIndex = -1;
    var soundRow = el("div", "srow ap-sound-row");
    var soundMeta = el("div", "kmeta");
    var soundLabelLine = el("div", "klabel-line");
    soundLabelLine.append(
      el("span", "klabel", tr("js.settings.alertsound.label")),
      el("code", "skey", SOUND_PREF_KEY)
    );
    soundMeta.append(soundLabelLine, el("p", "kdesc", tr("js.settings.alertsound.description")));
    var soundRail = el("div", "sctl-rail");
    var soundCheck = el("input");
    soundCheck.type = "checkbox";
    soundCheck.dataset.appearanceAlertSound = "1";
    soundCheck.setAttribute("aria-label", tr("js.settings.alertsound.label"));
    soundCheck.addEventListener("change", function () {
      try { window.localStorage.setItem(SOUND_PREF_KEY, soundCheck.checked ? "1" : "0"); } catch (_) { /* the event still updates this tab */ }
      try {
        window.dispatchEvent(new CustomEvent(SOUND_PREF_EVENT, { detail: { enabled: soundCheck.checked } }));
      } catch (_) { /* CustomEvent unavailable */ }
    });
    soundRail.append(soundCheck);
    soundRow.append(soundMeta, soundRail);
    soundGroup.append(soundRow);
    function syncSound() { soundCheck.checked = readSoundEnabled(); }
    syncSound();

    localSection.append(secHead, themeGroup, soundGroup, badgeGroup, fontCards);

    // Companion messenger theme preset gallery below font cards.
    var messengerSlot = el("div", "ap-messenger-slot");
    messengerSlot.dataset.appearanceMessengerSlot = "1";
    var messengerGallery = window.WsSettingsAppearanceMessenger && typeof window.WsSettingsAppearanceMessenger.create === "function"
      ? window.WsSettingsAppearanceMessenger.create(ctx)
      : null;
    if (messengerGallery && messengerGallery.element) {
      messengerSlot.append(messengerGallery.element);
      messengerSlot.hidden = false;
    } else {
      messengerSlot.hidden = true;
    }

    root.append(localSection, messengerSlot);

    function onDocumentPointerDown(ev) {
      if (!openArea) return;
      var target = ev.target;
      if (target && target.closest && target.closest(".font-combobox")) return;
      closeDropdowns();
    }

    function onStorage(ev) {
      if (ev.key === "ws_dashboard_fonts" || ev.key === null) {
        syncFonts();
      }
      if (ev.key === SOUND_PREF_KEY || ev.key === null) syncSound();
    }
    function onSoundPref() { syncSound(); }
    window.addEventListener(SOUND_PREF_EVENT, onSoundPref);

    document.addEventListener("mousedown", onDocumentPointerDown);
    window.addEventListener("storage", onStorage);

    var themeObserver = null;
    if (typeof MutationObserver === "function" && document.documentElement) {
      themeObserver = new MutationObserver(function (changes) {
        if (changes.some(function (c) { return c.attributeName === "data-hb-style"; })) syncBadgeStyle();
        if (!changes.some(function (c) { return c.attributeName === "data-theme"; })) return;
        syncTheme();
        if (messengerGallery && typeof messengerGallery.syncTheme === "function") {
          messengerGallery.syncTheme();
        }
      });
      themeObserver.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ["data-theme", "data-hb-style"]
      });
    }

    function sync() {
      syncTheme();
      syncBadgeStyle();
      syncSound();
      syncFonts();
      syncLocalAvailability();
      if (messengerGallery && typeof messengerGallery.sync === "function") {
        messengerGallery.sync();
      }
    }

    function destroy() {
      destroyed = true;
      closeDropdowns();
      document.removeEventListener("mousedown", onDocumentPointerDown);
      window.removeEventListener("storage", onStorage);
      window.removeEventListener(SOUND_PREF_EVENT, onSoundPref);
      if (themeObserver) {
        themeObserver.disconnect();
        themeObserver = null;
      }
    }

    // Begin loading the ES module eagerly without touching queryLocalFonts.
    loadFontsModule().then(function () {
      if (!destroyed) sync();
    });
    sync();

    return {
      element: root,
      sync: sync,
      closeDropdowns: closeDropdowns,
      destroy: destroy,
      _readyForTest: function () { return localPromise || loadFontsModule(); }
    };
  }

  window.WsSettingsAppearance = {
    create: create,
    searchEntries: searchEntries,
    areas: AREA_ORDER.slice()
  };
})();
