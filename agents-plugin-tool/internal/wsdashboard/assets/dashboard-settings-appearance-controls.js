// Appearance settings DOM builder, font dropdown picker, and listener
// lifecycle helpers extracted from dashboard-settings-appearance.js.
(function () {
  "use strict";

  function create(deps) {
    var ctx = deps.ctx;
    var el = deps.el;
    var button = deps.button;
    var tr = deps.tr;
    var AREA_ORDER = deps.AREA_ORDER;
    var AREA_SPECS = deps.AREA_SPECS;
    var BADGE_STYLES = deps.BADGE_STYLES;
    var SOUND_PREF_KEY = deps.SOUND_PREF_KEY;
    var SOUND_PREF_EVENT = deps.SOUND_PREF_EVENT;
    var makeIcon = deps.makeIcon;
    var formatFamilyValue = deps.formatFamilyValue;
    var appendHighlightedFamily = deps.appendHighlightedFamily;
    var readSoundEnabled = deps.readSoundEnabled;
    var state = deps.state;
    var loadFontsModule = deps.loadFontsModule;
    var getFontsMod = deps.getFontsMod;
    var hasLocalFontsAPI = deps.hasLocalFontsAPI;
    var readCurrentFonts = deps.readCurrentFonts;
    var writeCurrentFonts = deps.writeCurrentFonts;
    var filterFamilies = deps.filterFamilies;
    var syncLocalAvailability = deps.syncLocalAvailability;
    var syncTheme = deps.syncTheme;
    var syncFonts = deps.syncFonts;
    var commitAreaFont = deps.commitAreaFont;
    var closeDropdowns = deps.closeDropdowns;
    var setActiveOption = deps.setActiveOption;
    var selectFamily = deps.selectFamily;

    function renderDropdown(area, query, showAll) {
      if (state.destroyed || state.localState !== "ready" || !Array.isArray(state.localFamilies) || !state.localFamilies.length) {
        return;
      }
      var ref = state.cardRefs[area];
      if (!ref) return;

      closeDropdowns();
      var q = showAll ? "" : String(query || "").trim();
      var matches = filterFamilies(q, state.localFamilies);
      state.activeOptions = matches;
      state.activeIndex = matches.length ? 0 : -1;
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

      state.openArea = area;
      ref.card.classList.add("is-dropdown-open");
      ref.dropdown.hidden = false;
      ref.input.setAttribute("aria-expanded", "true");
      if (state.activeIndex >= 0) {
        ref.input.setAttribute("aria-activedescendant", ref.listId + "-opt-" + state.activeIndex);
      } else {
        ref.input.removeAttribute("aria-activedescendant");
      }
    }

    function openPickerFromActivation(area, showAll) {
      if (!hasLocalFontsAPI() || state.localState === "unavailable") {
        syncLocalAvailability();
        return;
      }
      var ref = state.cardRefs[area];
      if (!ref) return;
      if (state.localState === "ready") {
        renderDropdown(area, ref.input.value, showAll);
        return;
      }
      state.pendingArea = area;
      state.pendingShowAll = !!showAll;
      if (state.localState === "loading") return;

      state.localState = "loading";
      // Call loadLocalFamilies synchronously inside this user-activation handler
      // when the module is already loaded (normal browser path).
      var fontsMod = getFontsMod();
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

      state.localPromise = Promise.resolve(loader).then(function (list) {
        if (state.destroyed) return;
        if (!Array.isArray(list) || !list.length) {
          state.localState = "unavailable";
          state.localFamilies = null;
          syncLocalAvailability();
          return;
        }
        state.localState = "ready";
        state.localFamilies = list;
        if (state.pendingArea && state.cardRefs[state.pendingArea]) {
          var targetArea = state.pendingArea;
          var wantAll = state.pendingShowAll;
          state.pendingArea = null;
          renderDropdown(targetArea, state.cardRefs[targetArea].input.value, wantAll);
        }
      }).catch(function () {
        if (state.destroyed) return;
        state.localState = "unavailable";
        state.localFamilies = null;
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
        if (state.openArea !== area) {
          var stored = readCurrentFonts()[area] || "";
          openPickerFromActivation(area, input.value.trim() === stored);
        }
      });

      input.addEventListener("input", function () {
        commitAreaFont(area, input.value, true);
        if (hasLocalFontsAPI() && state.localState !== "unavailable") {
          openPickerFromActivation(area, false);
        }
      });

      input.addEventListener("keydown", function (ev) {
        if (ev.isComposing) return;
        var isOpen = state.openArea === area && !dropdown.hidden;
        if (ev.key === "ArrowDown") {
          if (!hasLocalFontsAPI() || state.localState === "unavailable") return;
          ev.preventDefault();
          if (!isOpen) {
            var stored = readCurrentFonts()[area] || "";
            openPickerFromActivation(area, input.value.trim() === stored);
          } else if (state.activeOptions.length) {
            setActiveOption(area, state.activeIndex < 0 ? 0 : (state.activeIndex + 1) % state.activeOptions.length);
          }
        } else if (ev.key === "ArrowUp") {
          if (!isOpen) return;
          ev.preventDefault();
          if (state.activeOptions.length) {
            setActiveOption(area, state.activeIndex <= 0 ? state.activeOptions.length - 1 : state.activeIndex - 1);
          }
        } else if (ev.key === "Enter") {
          if (!isOpen) return;
          if (state.activeIndex >= 0 && state.activeOptions[state.activeIndex]) {
            ev.preventDefault();
            selectFamily(area, state.activeOptions[state.activeIndex]);
          }
        } else if (ev.key === "Escape") {
          if (isOpen || state.pendingArea === area) {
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
        if (state.openArea === area) {
          closeDropdowns();
        } else {
          if (typeof input.focus === "function") input.focus({ preventScroll: true });
          openPickerFromActivation(area, true);
        }
      });

      state.cardRefs[area] = {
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
    state.resetAllBtn = button("btn-subtle", "", function () {
      writeCurrentFonts({});
      syncFonts();
      closeDropdowns();
    });
    state.resetAllBtn.dataset.appearanceResetAll = "1";
    state.resetAllBtn.title = tr("js.settings.appearance.reset_all_hint");
    state.resetAllBtn.append(makeIcon("undo"), el("span", "", tr("js.settings.appearance.reset_all")));
    secActions.append(state.resetAllBtn);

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
      state.themeButtons[mode] = btn;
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
      if (!state.openArea) return;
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

    function teardown() {
      document.removeEventListener("mousedown", onDocumentPointerDown);
      window.removeEventListener("storage", onStorage);
      window.removeEventListener(SOUND_PREF_EVENT, onSoundPref);
      if (themeObserver) {
        themeObserver.disconnect();
        themeObserver = null;
      }
    }

    return {
      root: root,
      sync: sync,
      teardown: teardown
    };
  }

  window.WsSettingsAppearanceControls = { create: create };
})();
