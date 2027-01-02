// Settings section navigation, row wiring, and scope/header helpers.
(function () {
  "use strict";

  function create(ctx) {
    var state = ctx.state;
    var {view, query, scopes, adapters, filterLabels, scopeLabels, sectionLabels, sectionNotes,
      buckets, warnings, openLayers, catalog, specs, families, extension, preferences, reviewRules, content, search,
      count, tr, el, button, append, send, navigate, workspaceName, globalContextWorktree,
      projectForWorktree, rememberedProject, effectiveWorkflowSnapshot, refreshWorkflowModeSnapshot,
      loadProjectWorkflowSnapshot, isCompanionSection, isMachineSection,
      renderContent, openTransfer} = ctx;

    function scopeHref(name) {
      if (name === "synced") return "";
      return window.WsShell.settingsScopeHref(name, state.selection, projectForWorktree, rememberedProject());
    }

    function scopeName(name) {
      return scopes.includes(name) ? tr(scopeLabels[name]) : name;
    }

    function contextMissing(name) {
      if (name !== "repo" && name !== "session") return false;
      if (state.snapshot && state.snapshot.entries.length) {
        return state.snapshot.entries[0].layers.some(function (layer) {
          return layer.scope === name && layer.status === "context_missing";
        });
      }
      return name === "repo" ? !state.selection.context.worktree : !state.selection.context.session;
    }

    function svgIcon(name) {
      var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
      svg.setAttribute("class", "i");
      svg.setAttribute("aria-hidden", "true");
      var use = document.createElementNS("http://www.w3.org/2000/svg", "use");
      use.setAttribute("href", "#" + name);
      svg.append(use);
      return svg;
    }

    function scopeButton(name) {
      var active = name === state.scope, planned = name === "synced";
      var href = scopeHref(name);
      var cls = "prec-node" + (planned ? " synced" : "") + (active ? " active " + name + "-mode" : "");
      var node = button(cls, scopeName(name), function () { navigate(scopeHref(name)); });
      node.dataset.settingsScope = name;
      node.setAttribute("aria-current", active ? "page" : "false");
      node.disabled = !href;
      if (planned) node.title = tr("js.settings.sync.planned");
      else if (contextMissing(name)) node.title = tr("js.settings.context_missing") + (!href ? " · " + tr("js.settings.target_required") : "");
      else if (!href) node.title = tr("js.settings.target_required");
      if (planned || contextMissing(name)) {
        node.append(el("span", "sub", planned ? tr("js.settings.sync.planned") : tr("js.settings.context_missing_short")));
      }
      return node;
    }

    function renderHeader() {
      var display = view.querySelector("[data-settings-target-display]");
      var machineActive = isMachineSection(state.activeSection);
      view.classList.toggle("account-active", machineActive);
      view.classList.toggle("appearance-active", state.activeSection === "appearance");
      display.className = "scope-target-pill" + (machineActive ? " scope-machine" : scopes.includes(state.scope) ? " scope-" + state.scope : "");
      var label = display.querySelector("span");
      var machine = display.querySelector(".i");
      label.textContent = machineActive ? tr("js.settings.account.machine_target") : scopeName(state.scope);
      if (machineActive && !machine) display.prepend(svgIcon("i-hosted"));
      if (!machineActive && machine) machine.remove();
      var path = display.querySelector("code");
      path.textContent = machineActive ? "" : state.snapshot && state.snapshot.path || (state.scope === "session" ? state.selection.target : "");
      path.title = path.textContent;
      path.hidden = !path.textContent;
      var strip = view.querySelector("[data-settings-precedence]");
      var filters = search.closest(".filter-bar");
      if (filters) filters.hidden = machineActive;
      strip.hidden = machineActive;
      if (machineActive) {
        strip.replaceChildren();
        return;
      }
      strip.replaceChildren(el("strong", "prec-lbl", tr("js.settings.precedence")));
      scopes.forEach(function (name, i) {
        if (i) {
          var arrow = el("span", "prec-arrow", "→");
          arrow.setAttribute("aria-hidden", "true");
          strip.append(arrow);
        }
        strip.append(scopeButton(name));
      });
      strip.append(el("span", "prec-hint", tr("js.settings.precedence_hint")));
    }

    function specFor(key) {
      return specs.get(key) || families.find(function (spec) { return key.startsWith(spec.key.slice(0, -1)); });
    }

    function enabledWhenMet(spec) {
      if (!spec || !spec.enabled_when) return true;
      var controller = state.snapshot && state.snapshot.entries && state.snapshot.entries.find(function (item) {
        return item.key === spec.enabled_when.key;
      });
      return !!controller && controller.value === spec.enabled_when.equals;
    }

    function baseEditable(entry) {
      if (isCompanionSection(state.activeSection)) {
        return entry.editable || entry.disabled_reason === "global_only" || entry.disabled_reason === "builtin_read_only" || entry.disabled_reason === "repo_read_only";
      }
      if (state.scope === "repo") {
        return entry.editable && !!extension.editable && extension.editable(entry, state.selection) === true;
      }
      return entry.editable;
    }

    function editable(entry, spec) {
      if (spec.control === "profile" || (!isCompanionSection(state.activeSection) && state.scope === "builtin")) return false;
      return baseEditable(entry) && enabledWhenMet(spec);
    }

    function sectionName(name) { return tr(sectionLabels[name]); }

    function shownValue(value, key) {
      if (key === "workflow.mode" && typeof value === "string" && window.WsWorkflowModeUI && typeof window.WsWorkflowModeUI.localizedModeTitle === "function") {
        return window.WsWorkflowModeUI.localizedModeTitle(effectiveWorkflowSnapshot(), tr, value);
      }
      var choiceKey = key && typeof value === "string" && wsSettingsChoiceLabels[key] && wsSettingsChoiceLabels[key][value];
      if (key === "dashboard.companion_stage_scene") choiceKey = window.WsSettingsCompanion?.stageSceneLabels?.[value];
      if (key === "dashboard.companion_stage_scene_quality") choiceKey = window.WsSettingsCompanion?.stageSceneQualityLabels?.[value];
      if (key === "dashboard.companion_stage_scene_tod") choiceKey = window.WsSettingsCompanion?.stageSceneTodLabels?.[value];
      if (key === "dashboard.companion_stage_scene_view") choiceKey = window.WsCompanionScenes?.viewLabelKey(value);
      if (key === "dashboard.companion_window_mode") choiceKey = window.WsSettingsCompanion?.windowModeLabels?.[value];
      if (choiceKey) return tr(choiceKey);
      if (value === null || value === undefined || value === "") return tr("js.settings.empty_value");
      if (typeof value === "object") {
        if ("backend" in value || "model" in value || "effort" in value) {
          return [value.backend, value.provider, value.model, value.effort].filter(Boolean).join(" · ") || tr("js.settings.empty_value");
        }
        return JSON.stringify(value);
      }
      if (value === true || value === "on") return tr("js.settings.on");
      if (value === false || value === "off") return tr("js.settings.off");
      return String(value);
    }

    async function request(path, body) {
      var opts = {credentials: "same-origin", cache: "no-store"};
      if (body) Object.assign(opts, {
        method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(Object.assign({}, body, {section: undefined}))
      });
      var response = await fetch(path, opts), result;
      try { result = await response.json(); } catch (error) { /* Older daemons send a plain 404. */ }
      if (response.ok && result) return result;
      var err = new Error();
      err.code = result && result.error && result.error.code ||
        (response.status === 404 ? "upgrade_required" : "config_error");
      throw err;
    }

    function sectionVisible(name) {
      return name === "account" ? !!state.account : name === "voice" ? !!state.voice : name === "extensions" ? !!state.extensionsPanel : name === "about" ? !!state.aboutPanel : name === "http_auth" ? !!state.httpAuthPanel : true;
    }

    function accountLink(label, action) {
      return append(button("account-link", tr(label), action), svgIcon("l-chevron-right"));
    }

    function selectSection(name, provider) { // provider doubles as the HTTP Auth focus target
      if (name === "profiles") name = "execution";
      if (name === "account" && provider === "voice") { name = "voice"; provider = ""; }
      if (!sectionVisible(name)) return;
      if (state.searchUI.query()) state.searchUI.clear(true);
      var wasAccount = state.activeSection === "account", wasVoice = state.activeSection === "voice";
      var wasAuth = wasAccount || wasVoice, wasMachine = isMachineSection(state.activeSection);
      var goingToAccount = name === "account", goingToVoice = name === "voice";
      var goingToAuth = goingToAccount || goingToVoice, goingToMachine = isMachineSection(name);
      if (wasAccount && !goingToAccount && state.account) state.account.closeEditors();
      if (wasVoice && !goingToVoice && state.voice) state.voice.closeEditors();
      if (state.activeSection === "appearance" && name !== "appearance" && state.appearancePanel) state.appearancePanel.closeDropdowns();
      if (!wasAuth && goingToAuth && state.account) { state.account.refreshStatus(); state.account.ensureEndpoints(true); }
      state.activeSection = name;
      view.classList.toggle("appearance-active", name === "appearance");
      window.WsShell.settingsSelect(state.selection, name, send);
      if (name !== "tiers") state.focusedTierProvider = "";
      view.querySelectorAll("[data-settings-section]").forEach(function (item) {
        item.setAttribute("aria-current", String(item.dataset.settingsSection === name));
      });
      if (wasMachine !== goingToMachine) renderHeader();
      probeCompanionAttention();
      renderContent();
      content.scrollTop = 0;
      if (goingToAccount && provider && state.account) state.account.focus(provider);
      if (goingToVoice && provider && state.voice) state.voice.focus(provider);
      if (name === "http_auth" && provider && state.httpAuthPanel) state.httpAuthPanel.focus(provider);
    }

    function showTierRouting() {
      search.value = "";
      state.filter = "all";
      view.querySelector("[data-settings-filters]").querySelectorAll("button").forEach(function (node, i) {
        node.setAttribute("aria-pressed", String(i === 0));
      });
      selectSection("tier_routing");
    }

    function showTiers(provider) {
      state.focusedTierProvider = provider;
      search.value = "";
      state.filter = "all";
      view.querySelector("[data-settings-filters]").querySelectorAll("button").forEach(function (node, i) {
        node.setAttribute("aria-pressed", String(i === 0));
      });
      buckets.set("agents.tier", "werk");
      selectSection("tiers");
      var row = content.querySelector("tr.account-focus");
      var tab = content.querySelector("[data-bucket-key='agents.tier'][data-settings-bucket='werk']");
      var destination = row || tab;
      if (destination) {
        destination.focus({preventScroll: true});
        destination.scrollIntoView({block: "nearest"});
      }
    }

    function syncAccountRemedy(remedy) {
      var provider = remedy.dataset.accountTierProvider;
      var issue = provider ? state.account.providerIssue(provider) : "";
      remedy.hidden = !issue;
      if (remedy.firstChild?.textContent === issue || (!issue && !remedy.firstChild)) return;
      remedy.replaceChildren();
      if (issue) remedy.append(el("span", "", issue), " ",
        accountLink("js.settings.account.manage", function () { selectSection("account", provider); }));
    }

    function matches(entry, spec) { return state.searchUI.matches(entry, spec); }

    function sectionEntries(name) {
      if (name === "appearance") return [];
      var sceneryKeys = window.WsSettingsCompanion && window.WsSettingsCompanion.sceneryKeys || [];
      if (name === "scenery") {
        return state.snapshot ? state.snapshot.entries.filter(function (entry) { return sceneryKeys.includes(entry.key); }) : [];
      }
      var target = name === "companion_avatars" || name === "companion_soul" ? "companion" : name;
      return state.snapshot ? state.snapshot.entries.filter(function (entry) {
        var spec = specFor(entry.key);
        if (target === "companion" && sceneryKeys.includes(entry.key)) return false;
        return spec && !spec.surface && (target === "adapters" ? adapters.includes(spec.section) : spec.section === target);
      }) : [];
    }

    // Weather rows stay catalog section "appearance" (T0 catalog); the Scenery
    // panel owns them, so they count there rather than under Appearance.
    function isWeatherKey(key) { return key.startsWith("dashboard.weather_"); }

    function renderCounts() {
      var n = state.snapshot ? state.snapshot.entries.filter(function (entry) { return state.rows.selected(entry) !== undefined; }).length : 0;
      count.textContent = state.snapshot ? tr("js.settings.override_count", n) : "";
      renderAccountCount();
      renderCompanionSoulCount();
      for (var node of view.querySelectorAll("[data-settings-section]")) {
        var sec = node.dataset.settingsSection;
        if (isMachineSection(sec) && sec !== "scenery") continue;
        var counted = sec === "scenery"
          ? (state.snapshot ? state.snapshot.entries.filter(function (entry) { return isWeatherKey(entry.key); }).concat(sectionEntries("scenery")) : [])
          : sec === "appearance"
          ? (state.snapshot ? state.snapshot.entries.filter(function (entry) {
            var spec = specFor(entry.key);
            return spec && !spec.surface && spec.section === "appearance" && !isWeatherKey(entry.key);
          }) : [])
          : sectionEntries(sec);
        var total = counted.filter(function (entry) { return state.rows.selected(entry) !== undefined; }).length;
        node.querySelector(".cnt").textContent = total || "";
        node.querySelector(".dot").classList.toggle("none", !total);
      }
    }

    function companionLevel() {
      var find = function (key) { return state.snapshot && state.snapshot.entries.find(function (e) { return e.key === key; }); };
      var level = find("dashboard.companion_level");
      if (level && ["off", "messenger", "avatar"].includes(level.value)) return level.value;
      var enabled = find("dashboard.companion_enabled");
      return enabled && (enabled.value === true || enabled.value === "true") ? "avatar" : "off";
    }

    function probeCompanionAttention() {
      if (companionLevel() !== "off" && window.WsSettingsCompanion && typeof window.WsSettingsCompanion.refreshAttention === "function") {
        window.WsSettingsCompanion.refreshAttention(renderCompanionSoulCount);
      }
    }

    function renderCompanionSoulCount() {
      var node = view.querySelector("[data-settings-section='companion_soul']");
      if (!node) return;
      var total = window.WsSettingsCompanion && typeof window.WsSettingsCompanion.attention === "function" ? window.WsSettingsCompanion.attention() : 0;
      node.querySelector(".cnt").textContent = total || "";
      node.querySelector(".dot").classList.toggle("none", !total);
    }

    function renderAccountCount() {
      if (!state.account) return;
      var node = view.querySelector("[data-settings-section='account']");
      if (!node) return;
      var total = state.account.attention();
      node.querySelector(".cnt").textContent = total || "";
      node.querySelector(".dot").classList.toggle("none", !total);
    }

    function renderSections() {
      var nav = view.querySelector("[data-settings-sections]");
      nav.replaceChildren(...window.WsSettingsNav.render({
        el, button, append, tr, sectionName, active: state.activeSection, select: selectSection, visible: sectionVisible
      }));
      var bar = view.querySelector("[data-settings-filters]");
      bar.replaceChildren(...Object.keys(filterLabels).map(function (name) {
        var node = button("fchip", tr(filterLabels[name]), function () {
          state.filter = name;
          for (var item of bar.children) item.setAttribute("aria-pressed", String(item === node));
          renderContent();
        });
        node.setAttribute("aria-pressed", String(name === state.filter));
        return node;
      }));
      renderCounts();
    }

    var legacyNoticeModule = null;
    var legacyNoticeHost;
    state.harnessInstructionsModule = null;
    state.harnessInstructionsHandle = null;
    function teardownHarnessInstructions() {
      if (state.harnessInstructionsHandle) {
        state.harnessInstructionsHandle.destroy();
        state.harnessInstructionsHandle = null;
      }
    }
    function refreshHarnessInstructionsAfterTransfer() {
      return state.harnessInstructionsHandle ? state.harnessInstructionsHandle.refresh(true) : false;
    }
    async function reloadSnapshot() {
      var loaded = await request("/api/config/snapshot" + (query.size ? "?" + query.toString() : ""));
      if (!Array.isArray(loaded.entries)) throw new Error();
      state.snapshot = loaded;
      state.selection = {scope: loaded.scope, target: loaded.target, context: loaded.context, section: state.activeSection};
      state.scope = state.selection.scope;
      await loadProjectWorkflowSnapshot();
      if (state.adapterPolicy && loaded.scope === "global" && typeof state.adapterPolicy.applySnapshot === "function") state.adapterPolicy.applySnapshot(loaded);
      renderHeader();
      renderLegacyNotice();
      renderCounts();
      renderContent();
    }
    function renderLegacyNotice() {
      if (!legacyNoticeHost) return;
      if (state.scope !== "project" || !state.snapshot || !state.snapshot.legacy_copy) {
        legacyNoticeHost.hidden = true;
        legacyNoticeHost.replaceChildren();
        return;
      }
      var url = view.dataset.settingsLegacyNoticeModule;
      if (!url) return;
      var snap = state.snapshot, sel = state.selection;
      Promise.resolve(legacyNoticeModule || import(url)).then(function (mod) {
        legacyNoticeModule = mod;
        if (state.snapshot !== snap) return;
        mod.renderLegacyCopyNotice({
          host: legacyNoticeHost, legacyCopy: snap.legacy_copy, scope: state.scope, selection: sel,
          tr: tr, request: request, statusText: state.rows.statusText, onResolved: reloadSnapshot
        });
      }).catch(function () {});
    }

    function init() {
      state.moduleCtx = {
        el, button, append, svgIcon, tr, request, navigate, scopeHref, scopeName, sectionName,
        workspaceName, globalContextWorktree,
        shownValue, enabledWhenMet, baseEditable, editable, matches, sectionEntries, isCompanionSection,
        renderCounts, renderContent, syncAccountRemedy, openTransfer, specFor, selectSection,
        visible: sectionVisible, callerState: {},
        extraSearchEntries: function () {
          var entries = window.WsSettingsAppearance && typeof window.WsSettingsAppearance.searchEntries === "function"
            ? window.WsSettingsAppearance.searchEntries(tr)
            : [];
          // Weather and ShaderPack dev folders live in the Scenery section.
          if (window.WsSettingsAppearanceWeather) entries = entries.concat(window.WsSettingsAppearanceWeather.searchEntries(tr));
          if (window.WsSettingsAppearanceShaderDev) entries = entries.concat(window.WsSettingsAppearanceShaderDev.searchEntries(tr));
          return entries;
        },
        view, search, catalog, content, buckets, warnings, openLayers, extension, preferences, reviewRules,
        adapters, scopes, filterLabels, sectionNotes,
        getScope: () => state.scope, getSelection: () => state.selection, getSnapshot: () => state.snapshot,
        getEffectiveWorkflowSnapshot: () => effectiveWorkflowSnapshot(),
        refreshWorkflowModeSnapshot,
        getActiveSection: () => state.activeSection, getAccount: () => state.account, getFilter: () => state.filter,
        getPreferenceEditor: () => state.preferenceEditor, getReviewRulesEditor: () => state.reviewRulesEditor, getFocusedTierProvider: () => state.focusedTierProvider,
        setFocusedTierProvider: v => { state.focusedTierProvider = v; },
        setAdapter: v => { state.adapter = v; state.adapterTouched = true; },
        setCompactionRole: v => { state.compactionRole = v; }
      };
      state.rows = window.WsSettingsRows.create(state.moduleCtx);
      state.moduleCtx.rows = state.rows;
      state.tierMatrix = window.WsSettingsTierMatrix.create(state.moduleCtx);
      state.moduleCtx.tierMatrix = state.tierMatrix;
      state.searchUI = window.WsSettingsSearch.create(state.moduleCtx);
      state.appearancePanel = window.WsSettingsAppearance && typeof window.WsSettingsAppearance.create === "function"
        ? window.WsSettingsAppearance.create({
          el, button, append, tr, view,
          setBadgeStyle: function (value) {
            window.WsBadgeStyle.save(value);
            send("badge-style", {badgeStyle: value});
          },
          getSnapshot: function () { return state.snapshot; },
          getScope: function () { return state.scope; },
          getSelection: function () { return state.selection; },
          getFailure: function () { return state.failure; },
          getRows: function () { return state.rows; },
          specFor: specFor,
          editable: editable
        })
        : null;

      legacyNoticeHost = view.querySelector("[data-settings-legacy-notice]");
    }

    return {
      init, scopeHref, scopeName, svgIcon, renderHeader, specFor, editable, sectionName, request,
      sectionVisible, accountLink, selectSection, showTierRouting, showTiers, syncAccountRemedy,
      matches, sectionEntries, renderCounts, probeCompanionAttention, renderCompanionSoulCount,
      renderAccountCount, renderSections, teardownHarnessInstructions,
      refreshHarnessInstructionsAfterTransfer, renderLegacyNotice,
    };
  }

  window.WsSettingsSections = {create: create};
})();
