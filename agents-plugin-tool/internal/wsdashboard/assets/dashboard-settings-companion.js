(function () {
  "use strict";

  var CORE_KEYS = [
    "dashboard.companion_enabled",
    "dashboard.companion_director",
    "dashboard.companion_agent_cooldown_seconds",
    "dashboard.companion_agent_hourly_cap"
  ];
  var COUPLED_KEYS = new Set([
    "dashboard.companion_agent_cooldown_seconds",
    "dashboard.companion_agent_hourly_cap"
  ]);

  // Persistent state across re-renders within the Settings session.
  var state = {
    catalog: null,        // { packs: [...], resolvedAuto: "..." }
    catalogLoading: false,
    catalogError: "",
    sourceListings: new Map(), // source -> { loading, error, listing, expanded }
    updateStatus: new Map(),   // packId -> { state: "checking"|"up-to-date"|"update"|"error", source, rev, message }
    pendingDeletePack: "",
    pendingRemoveSource: "",
    vrmAutoActivate: true,
    vrmBusy: false,
    vrmFeedback: null,    // { kind: "ok"|"err", text }
    sourceInput: "",
    sourceFeedback: null, // { kind: "ok"|"err", text }
    stageFeedback: "",
    advancedOpen: false,
    zipFile: null,
    zipValidating: false,
    zipImporting: false,
    zipListing: null,
    zipSelected: new Set(),
    zipFeedback: null,
    // Portable Soul & Local Episodes Memory Drawer state
    memoryTab: "soul",          // "soul" | "approvals" | "episodes" | "sync"
    memoryKey: "",
    soulData: null,
    soulLoading: false,
    soulError: "",
    personaDraft: "",
    profileDraft: "",
    personaDirty: false,
    profileDirty: false,
    soulSavingDoc: "",          // "" | "persona.md" | "profile.md"
    memoryFeedback: null,       // { kind: "ok"|"warn"|"err", text }
    pendingItems: null,
    pendingLoading: false,
    pendingDrafts: new Map(),   // id -> edited content
    pendingBusyId: 0,
    episodesData: null,         // { episodes, projects, total }
    episodesLoading: false,
    episodesQuery: "",
    episodesProject: "",
    episodesPruneConfirm: false,
    episodesBusy: false,
    soulExporting: false,
    soulImporting: false,
    soulImportOverwrite: false,
    syncFeedback: null
  };

  function splitTokens(raw) {
    return typeof raw === "string" ? raw.trim().split(/\s+/).filter(Boolean) : [];
  }

  async function fetchJson(url, opts) {
    var response = await fetch(url, Object.assign({ credentials: "same-origin", cache: "no-store" }, opts || {}));
    var data = null;
    try { data = await response.json(); } catch (e) { /* plain error */ }
    return { ok: response.ok, status: response.status, data: data };
  }

  function extractErrorMessage(res, fallback) {
    if (res && res.data) {
      if (typeof res.data.error === "string" && res.data.error) return res.data.error;
      if (res.data.error && typeof res.data.error.message === "string") return res.data.error.message;
      if (res.data.listing && Array.isArray(res.data.listing.errors) && res.data.listing.errors.length) {
        return res.data.listing.errors[0].message || fallback;
      }
    }
    return fallback;
  }

  function entryMap(entries) {
    var map = new Map();
    for (var entry of entries || []) map.set(entry.key, entry);
    return map;
  }

  function effectiveValue(ctx, key) {
    var entry = ctx.byKey.get(key);
    if (!entry) return undefined;
    if (ctx.scope === "builtin") return entry.default;
    var sel = ctx.selected(entry);
    return sel !== undefined ? sel : entry.value;
  }

  function canEditKey(ctx, key) {
    var entry = ctx.byKey.get(key);
    var spec = ctx.specFor(key);
    return !!(entry && spec && ctx.editable(entry, spec));
  }

  function resolveActivePack(ctx) {
    var rawPack = String(effectiveValue(ctx, "dashboard.companion_pack") || "").trim();
    var packs = state.catalog && Array.isArray(state.catalog.packs)
      ? state.catalog.packs.filter(function (p) { return p && p.renderer === "vrm"; })
      : [];
    var ra = state.catalog && state.catalog.resolvedAuto;
    var autoId = typeof ra === "string" ? ra : (ra && ra.packId) || "";
    var isAuto = rawPack === "auto";
    var active = isAuto
      ? ((autoId && packs.find(function (p) { return p.id === autoId; })) || packs[0] || null)
      : (rawPack ? (packs.find(function (p) { return p.id === rawPack; }) || null) : null);
    return { configured: rawPack, isAuto: isAuto, active: active, packs: packs };
  }

  function groupMatchesFilter(ctx, keys, extraTerms) {
    var term = ctx.searchTerm;
    if (ctx.filter !== "all") {
      return keys.some(function (key) {
        var entry = ctx.byKey.get(key);
        var spec = ctx.specFor(key);
        return entry && spec && ctx.matches(entry, spec);
      });
    }
    if (!term) return true;
    for (var key of keys) {
      var entry = ctx.byKey.get(key);
      var spec = ctx.specFor(key);
      if (entry && spec && ctx.matches(entry, spec)) return true;
    }
    var hay = (extraTerms || []).join(" ").toLocaleLowerCase();
    return hay.includes(term);
  }

  function ensureCatalog(rerender) {
    if (state.catalog || state.catalogLoading || state.catalogError) return;
    state.catalogLoading = true;
    state.catalogError = "";
    fetchJson("/api/companion/packs").then(function (res) {
      state.catalogLoading = false;
      if (res.ok && res.data && Array.isArray(res.data.packs)) {
        state.catalog = res.data;
      } else {
        state.catalogError = extractErrorMessage(res, "load_failed");
      }
      rerender();
    }).catch(function () {
      state.catalogLoading = false;
      state.catalogError = "load_failed";
      rerender();
    });
  }

  function makeGroup(ctx, id, iconName, titleKey, subKey, rightNode) {
    var section = ctx.el("section", "cs-group");
    section.dataset.companionGroup = id;
    var head = ctx.el("div", "cs-group-head");
    var left = ctx.append(ctx.el("div", "cs-group-head-left"),
      ctx.svgIcon(iconName),
      ctx.el("h3", "", ctx.tr(titleKey)),
      ctx.el("span", "cs-group-sub", ctx.tr(subKey)));
    head.append(left);
    if (rightNode) head.append(rightNode);
    section.append(head);
    return section;
  }

  function renderCoreGroup(ctx) {
    var visibleKeys = CORE_KEYS.filter(function (key) {
      var entry = ctx.byKey.get(key);
      var spec = ctx.specFor(key);
      return entry && spec && ctx.matches(entry, spec);
    });
    var showStageReset = ctx.filter === "all" && (!ctx.searchTerm ||
      [ctx.tr("js.settings.companion.stage_reset.label"), ctx.tr("js.settings.companion.stage_reset.description"), "reset", "size", "home"]
        .join(" ").toLocaleLowerCase().includes(ctx.searchTerm));
    // Companion Agents card (dashboard-settings-companion-agents.js).
    var agentsCard = window.WsSettingsCompanionAgents ? window.WsSettingsCompanionAgents.render(ctx) : null;
    if (!visibleKeys.length && !showStageReset && !agentsCard) return null;

    var rawEnabled = effectiveValue(ctx, "dashboard.companion_enabled");
    var enabledVal = rawEnabled === true || rawEnabled === "true";
    var statusPill = ctx.el("span", "cs-pill " + (enabledVal ? "ok" : "warn"),
      ctx.tr(enabledVal ? "js.settings.companion.status.on" : "js.settings.companion.status.off"));
    statusPill.dataset.companionStatusPill = enabledVal ? "on" : "off";

    var group = makeGroup(ctx, "core", "i-robot",
      "js.settings.companion.group.core.title",
      "js.settings.companion.group.core.sub",
      statusPill);

    if (!enabledVal) {
      var banner = ctx.el("div", "cs-disabled-banner", ctx.tr("js.settings.companion.disabled_banner"));
      banner.setAttribute("role", "status");
      banner.dataset.companionDisabledBanner = "1";
      group.append(banner);
    }

    var rowsWrap = ctx.el("div", "cs-core-rows");
    for (var key of visibleKeys) {
      var entry = ctx.byKey.get(key);
      var spec = ctx.specFor(key);
      var row = ctx.renderRow(entry, spec);
      if (COUPLED_KEYS.has(key)) row.classList.add("cs-coupled");
      rowsWrap.append(row);
    }

    if (showStageReset) {
      var resetRow = ctx.el("article", "srow krow");
      resetRow.dataset.companionStageReset = "1";
      var meta = ctx.append(ctx.el("div", "kmeta"),
        ctx.append(ctx.el("div", "klabel-line"), ctx.el("span", "klabel", ctx.tr("js.settings.companion.stage_reset.label"))),
        ctx.el("p", "kdesc", ctx.tr("js.settings.companion.stage_reset.description")));
      var feedback = ctx.el("span", "hint ok", state.stageFeedback || "");
      feedback.setAttribute("role", "status");
      var sizeBtn = ctx.button("cs-btn sm", ctx.tr("js.settings.companion.stage_reset.size"), function () {
        try {
          window.localStorage.removeItem("ws.companion.vrmHeight");
          window.localStorage.removeItem("ws.companion.size");
        } catch (e) { /* ignore */ }
        ctx.notifyStageAction("reset-size");
        state.stageFeedback = ctx.tr("js.settings.companion.stage_reset.done_size");
        feedback.textContent = state.stageFeedback;
      });
      sizeBtn.dataset.companionAction = "reset-size";
      var homeBtn = ctx.button("cs-btn sm", ctx.tr("js.settings.companion.stage_reset.home"), function () {
        ctx.notifyStageAction("return-home");
        state.stageFeedback = ctx.tr("js.settings.companion.stage_reset.done_home");
        feedback.textContent = state.stageFeedback;
      });
      homeBtn.dataset.companionAction = "return-home";
      var pair = ctx.append(ctx.el("div", "cs-action-pair"), sizeBtn, homeBtn);
      var rail = ctx.append(ctx.el("div", "sctl-rail"), ctx.append(ctx.el("div", "kctl-wrap"), pair, feedback));
      resetRow.append(meta, rail);
      rowsWrap.append(resetRow);
    }

    group.append(rowsWrap);
    if (agentsCard) group.append(agentsCard);
    return group;
  }

  window.WsSettingsCompanionShared = {
    state: state,
    fetchJson: fetchJson,
    extractErrorMessage: extractErrorMessage,
    entryMap: entryMap,
    effectiveValue: effectiveValue,
    canEditKey: canEditKey,
    resolveActivePack: resolveActivePack,
    groupMatchesFilter: groupMatchesFilter,
    ensureCatalog: ensureCatalog,
    makeGroup: makeGroup,
    splitTokens: splitTokens
  };

  function render(options) {
    var ctx = Object.assign({}, options, { byKey: entryMap(options.entries) });
    ensureCatalog(ctx.rerender);

    var panel = ctx.el("div", "cs-panel");
    panel.dataset.companionSettingsPanel = "1";

    var packsMod = window.WsSettingsCompanionPacks;
    var soulMod = window.WsSettingsCompanionSoul;
    var sourcesMod = window.WsSettingsCompanionSources;

    var groups = [
      renderCoreGroup(ctx),
      packsMod ? packsMod.renderAvatarGroup(ctx) : null,
      soulMod ? soulMod.renderMemoryGroup(ctx) : null,
      sourcesMod ? sourcesMod.renderSourcesGroup(ctx) : null,
      sourcesMod ? sourcesMod.renderAdvancedGroup(ctx) : null
    ].filter(Boolean);

    if (!groups.length) {
      return null;
    }
    panel.append(...groups);
    return panel;
  }

  window.WsSettingsCompanion = {
    render: render,
    resetState: function () {
      state.catalog = null;
      state.catalogLoading = false;
      state.catalogError = "";
      state.sourceListings.clear();
      state.updateStatus.clear();
      state.pendingDeletePack = "";
      state.pendingRemoveSource = "";
      state.vrmFeedback = null;
      state.sourceFeedback = null;
      state.stageFeedback = "";
      state.zipFile = null;
      state.zipListing = null;
      state.zipSelected.clear();
      state.zipFeedback = null;
      state.memoryTab = "soul";
      state.memoryKey = "";
      state.soulData = null;
      state.soulLoading = false;
      state.soulError = "";
      state.personaDraft = "";
      state.profileDraft = "";
      state.personaDirty = false;
      state.profileDirty = false;
      state.soulSavingDoc = "";
      state.memoryFeedback = null;
      state.pendingItems = null;
      state.pendingLoading = false;
      state.pendingDrafts.clear();
      state.pendingBusyId = 0;
      state.episodesData = null;
      state.episodesLoading = false;
      state.episodesQuery = "";
      state.episodesProject = "";
      state.episodesPruneConfirm = false;
      state.episodesBusy = false;
      state.soulExporting = false;
      state.soulImporting = false;
      state.soulImportOverwrite = false;
      state.syncFeedback = null;
      if (window.WsSettingsCompanionAgents) window.WsSettingsCompanionAgents.resetState();
    }
  };
})();
