(function () {
  "use strict";

  var LEVEL_KEY = "dashboard.companion_level";
  var LEVELS = ["off", "messenger", "avatar"];
  // The Puppeteer (Body) card's rows below its tier selector; they act only
  // at the avatar level.
  var BODY_KEYS = [
    "dashboard.companion_director",
    "dashboard.companion_agent_cooldown_seconds",
    "dashboard.companion_agent_hourly_cap"
  ];
  var COUPLED_KEYS = new Set([
    "dashboard.companion_agent_cooldown_seconds",
    "dashboard.companion_agent_hourly_cap"
  ]);
  // The Scenery section's stage rows. The 3D stage runs at any companion
  // level, so none of them follows the level (see renderSceneryStage).
  var SCENE_KEY = "dashboard.companion_stage_scene";
  var SCENERY_KEYS = [
    SCENE_KEY,
    "dashboard.companion_window_mode",
    "dashboard.companion_stage_scene_view",
    "dashboard.companion_stage_scene_tod",
    "dashboard.companion_stage_scene_quality"
  ];
  var BAY_HEIGHT_STORAGE_KEY = "ws.companion.sceneBayHeight";
  // [ko, en] fallbacks for strings the daemon's wsi18n tables do not carry
  // yet; dashboard-settings.js applies them whenever wsT echoes the key.
  var SCENERY_TEXT = {
    "js.settings.section.scenery": ["풍경", "Scenery"],
    "js.settings.nav.scenery": ["풍경", "Scenery"],
    "js.settings.section_note.scenery": [
      "3D 무대 풍경과 창 모드, 날씨 배경, ShaderPack 개발 폴더를 한곳에서 설정합니다. 동반자 수준과 상관없이 적용됩니다.",
      "Set the 3D stage scenery and window mode, the weather backdrop, and ShaderPack dev folders in one place. Applies at any companion level."
    ],
    "js.settings.search.panel.scenery": [
      "풍경 무대 장면 창 모드 날씨 셰이더 scenery stage scene window mode weather shader ShaderPack",
      "scenery stage scene window mode weather shader ShaderPack 풍경 날씨"
    ],
    "js.settings.scenery.group.stage.title": ["3D 무대 풍경 · 창 모드", "3D stage scenery & window mode"],
    "js.settings.scenery.group.stage.sub": ["동반자 수준과 무관하게 동작", "Runs at any companion level"],
    "js.settings.scenery.group.weather.title": ["날씨 배경", "Weather backdrop"],
    "js.settings.scenery.group.weather.sub": ["풍경에 반영되는 날씨", "Weather shown in the scenery"],
    "js.settings.scenery.group.shader.title": ["ShaderPack 개발 폴더", "ShaderPack dev folders"],
    "js.settings.scenery.group.shader.sub": ["개발 중인 셰이더 팩 위치", "Where shader packs under development live"],
    "js.settings.scenery.bay_reset.label": ["무대 창 높이 초기화", "Reset stage window height"],
    "js.settings.scenery.bay_reset.description": [
      "끌어서 바꾼 무대 창 높이를 기본값으로 되돌립니다.",
      "Return the stage window height you dragged to its default."
    ],
    "js.settings.scenery.bay_reset.button": ["높이 초기화", "Reset height"],
    "js.settings.scenery.bay_reset.done": ["기본 높이로 되돌렸습니다.", "Height reset to default."],
    "js.settings.companion.scenery_hint.text": [
      "3D 무대 풍경과 창 모드는 이제 풍경 섹션에서 설정합니다.",
      "The 3D stage scenery and window mode now live in the Scenery section."
    ],
    "js.settings.companion.scenery_hint.button": ["풍경 열기", "Open Scenery"]
  };

  // Singletons for the Scenery panel's Weather and ShaderPack cards: Weather
  // owns timers and observers, so build each once and re-attach on re-render.
  var sceneryCards = { weather: null, shader: null };

  // Persistent state across re-renders within the Settings session.
  var state = {
    catalog: null,        // { packs: [...], resolvedAuto: "..." }
    catalogLoading: false,
    catalogError: "",
    sourceListings: new Map(), // source -> { loading, error, listing, expanded }
    updateStatus: new Map(),   // packId -> { state: "checking"|"up-to-date"|"update"|"error", source, rev, message }
    vrmAutoActivate: true,
    vrmBusy: false,
    packBusyId: "",
    vrmFeedback: null,    // { kind: "ok"|"err", text }
    sourceInput: "",
    sourceBusy: "",
    sourceFeedback: null, // { kind: "ok"|"err", text }
    stageFeedback: "",
    bayFeedback: "",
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
    attentionRequested: false,
    levelBusy: false,
    levelError: false,
    personaDraft: "",
    profileDraft: "",
    personaDirty: false,
    profileDirty: false,
    soulSavingDoc: "",          // "" | "persona.md" | "profile.md"
    memoryFeedback: null,       // { kind: "ok"|"warn"|"err", text }
    pendingItems: null,
    pendingLoading: false,
    pendingFailed: false,
    pendingDrafts: new Map(),   // id -> edited content
    pendingBusyId: 0,
    episodesData: null,         // { episodes, projects, total }
    episodesLoading: false,
    episodesQuery: "",
    episodesProject: "",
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

  function attachHoldConfirm(ctx, btn, opts) {
    if (window.WsHoldConfirm && typeof window.WsHoldConfirm.attach === "function") {
      var hint = ctx.tr("js.settings.account.hold_hint");
      btn.title = btn.title ? btn.title + " · " + hint : hint;
      window.WsHoldConfirm.attach(btn, opts);
    } else if (opts && typeof opts.onConfirm === "function") {
      btn.addEventListener("click", opts.onConfirm);
    }
  }

  // levelOf reads the Companion activation level from the snapshot entry of
  // dashboard.companion_level; a missing or unknown value falls back as
  // WsCompanion.levelOf does (the legacy enabled flag: on = avatar).
  function levelOf(ctx) {
    var raw = effectiveValue(ctx, LEVEL_KEY);
    if (LEVELS.indexOf(raw) >= 0) return raw;
    var enabled = effectiveValue(ctx, "dashboard.companion_enabled");
    return enabled === true || enabled === "true" ? "avatar" : "off";
  }

  // dim greys a card or block the current level does not run: the approved
  // mockup's tonal fade, and inert so neither pointer nor keyboard reaches
  // a control that would act on a tier that is off.
  function dim(node, on) {
    if (!node || !on) return node;
    node.dataset.dim = "1";
    node.setAttribute("inert", "");
    node.setAttribute("aria-disabled", "true");
    return node;
  }

  function canEditLevel(ctx) {
    return canEditKey(ctx, LEVEL_KEY);
  }

  // setLevel writes dashboard.companion_level (global; the daemon mirrors
  // the legacy companion_enabled/companion_mode in the same file write).
  function setLevel(ctx, level) {
    ctx.notifyStageAction("show-character");
    var entry = ctx.byKey.get(LEVEL_KEY);
    if (!entry || state.levelBusy || !canEditLevel(ctx) || levelOf(ctx) === level) return;
    state.levelBusy = true;
    state.levelError = false;
    ctx.rerender();
    Promise.resolve(ctx.submitConfig(entry, "set", level)).catch(function () {
      state.levelError = true;
    }).then(function () {
      state.levelBusy = false;
      ctx.rerender();
    });
  }

  var SWITCH_LABELS = {
    messenger: "js.settings.companion.switch.messenger",
    avatar: "js.settings.companion.switch.avatar"
  };

  // switchButton is the 1-click move to another level (the mockup's
  // buildSwitchToAvatarBtn).
  function switchButton(ctx, target) {
    var btn = ctx.button("cs-btn soft-pri sm", ctx.tr(SWITCH_LABELS[target]), function () { setLevel(ctx, target); });
    btn.dataset.companionSwitchLevel = target;
    btn.disabled = state.levelBusy || !canEditLevel(ctx);
    return btn;
  }

  // callout is the tonal banner above a sub-page the level leaves off.
  function callout(ctx, tone, textKey, target) {
    var box = ctx.el("div", "cs-callout" + (tone ? " " + tone : ""));
    box.setAttribute("role", "status");
    var copy = ctx.append(ctx.el("div", "cs-callout-copy"), ctx.svgIcon("i-power"), ctx.el("span", "", ctx.tr(textKey)));
    box.append(copy);
    if (target) box.append(switchButton(ctx, target));
    return box;
  }

  var LEVEL_HINTS = {
    off: "js.settings.companion.level.hint.off",
    messenger: "js.settings.companion.level.hint.messenger",
    avatar: "js.settings.companion.level.hint.avatar"
  };
  var LEVEL_LABELS = {
    off: "js.settings.key.dashboard.companion_level.off",
    messenger: "js.settings.key.dashboard.companion_level.messenger",
    avatar: "js.settings.key.dashboard.companion_level.avatar"
  };

  function levelText(ctx, level) {
    return ctx.tr(LEVEL_LABELS[level]) + " (" + level + ")";
  }

  // renderLevelGroup is the top card of the companion sub-page: the 3-way
  // segmented radio bound to dashboard.companion_level, which takes effect on
  // the click (no Save step), and the off banner.
  function renderLevelGroup(ctx) {
    var level = levelOf(ctx);
    var entry = ctx.byKey.get(LEVEL_KEY);
    var spec = ctx.specFor(LEVEL_KEY);
    // Like every other settings card, the level card follows the panel's
    // search term and filter chip (a non-matching search hides it).
    if (!entry || !spec || !ctx.matches(entry, spec)) return null;
    var statusPill = ctx.el("span", "cs-pill" + (level === "off" ? "" : " ok"), levelText(ctx, level));
    statusPill.dataset.companionStatusPill = level;
    var group = makeGroup(ctx, "core", "i-power",
      "js.settings.companion.group.core.title",
      "js.settings.companion.group.core.sub",
      statusPill);
    group.dataset.companionLevel = level;

    var row = ctx.el("article", "srow cs-level-row");
    row.dataset.configKey = LEVEL_KEY;
    var label = ctx.append(ctx.el("div", "klabel-line"),
      ctx.el("span", "klabel", ctx.tr(spec ? spec.label : "js.settings.key.dashboard.companion_level.label")),
      ctx.el("code", "skey", LEVEL_KEY),
      ctx.el("span", "cs-pill", ctx.tr("js.settings.companion.level.default_pill")));
    var meta = ctx.append(ctx.el("div", "kmeta"), label, ctx.el("p", "kdesc", ctx.tr(LEVEL_HINTS[level])));
    if (state.levelError) {
      var err = ctx.el("p", "cs-feedback err", ctx.tr("js.settings.error.config_error"));
      err.setAttribute("role", "alert");
      meta.append(err);
    }
    var seg = ctx.el("div", "seg cs-level-seg");
    seg.setAttribute("role", "radiogroup");
    seg.setAttribute("aria-label", ctx.tr("js.settings.key.dashboard.companion_level.label"));
    var editable = !!entry && canEditLevel(ctx);
    LEVELS.forEach(function (id) {
      var btn = ctx.button("", ctx.tr(LEVEL_LABELS[id]), function () { setLevel(ctx, id); });
      btn.setAttribute("role", "radio");
      btn.setAttribute("aria-checked", String(id === level));
      btn.dataset.tierChoice = id;
      btn.dataset.companionLevelChoice = id;
      btn.disabled = !editable || state.levelBusy;
      seg.append(btn);
    });
    if (state.levelBusy) seg.setAttribute("aria-busy", "true");
    row.append(meta, ctx.append(ctx.el("div", "sctl-rail"), seg));
    group.append(row);

    if (level === "off") {
      var banner = callout(ctx, "warn", "js.settings.companion.disabled_banner", "messenger");
      banner.classList.add("cs-level-banner");
      banner.dataset.companionDisabledBanner = "1";
      group.append(banner);
    }
    return group;
  }

  function roleBlock(ctx, id) {
    var agents = window.WsSettingsCompanionAgents;
    return agents && typeof agents.renderRoleBlock === "function" ? agents.renderRoleBlock(ctx, id) : null;
  }

  // renderBrainGroup holds the Brain (companion-work) tier: it runs at both
  // the messenger and avatar levels, so only off dims it.
  function renderBrainGroup(ctx, level) {
    var block = roleBlock(ctx, "work");
    if (!block) return null;
    var pill = ctx.el("span", "cs-pill" + (level === "off" ? "" : " ok"),
      ctx.tr(level === "off" ? "js.settings.companion.brain.pill_off" : "js.settings.companion.brain.pill_on"));
    var group = makeGroup(ctx, "brain", "i-chat",
      "js.settings.companion.group.brain.title",
      "js.settings.companion.group.brain.sub",
      pill);
    group.append(ctx.append(ctx.el("div", "cs-group-body cs-brain-body"), ...block));
    return dim(group, level === "off");
  }

  // stageResetVisible keeps the pre-level gating: the reset row is not a
  // config key, so it shows only under the "all" filter and a matching search.
  function stageResetVisible(ctx) {
    return ctx.filter === "all" && (!ctx.searchTerm ||
      [ctx.tr("js.settings.companion.stage_reset.label"), ctx.tr("js.settings.companion.stage_reset.description"), "reset", "size", "home"]
        .join(" ").toLocaleLowerCase().includes(ctx.searchTerm));
  }

  function renderStageReset(ctx) {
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
    return resetRow;
  }

  // sceneryHint points the General page at the Scenery section the 3D stage
  // rows moved to.
  function renderSceneryHint(ctx) {
    if (typeof ctx.selectSection !== "function") return null;
    var box = ctx.el("div", "cs-callout cs-scenery-hint");
    box.dataset.companionSceneryHint = "1";
    var copy = ctx.append(ctx.el("div", "cs-callout-copy"), ctx.svgIcon("i-image"),
      ctx.el("span", "", ctx.tr("js.settings.companion.scenery_hint.text")));
    var go = ctx.button("cs-btn soft-pri sm", ctx.tr("js.settings.companion.scenery_hint.button"), function () { ctx.selectSection("scenery"); });
    go.dataset.companionOpenScenery = "1";
    box.append(copy, go);
    return box;
  }

  // renderBayReset clears the dragged stage window height; the stage re-reads
  // it on the reset-size action.
  function renderBayReset(ctx) {
    var row = ctx.el("article", "srow krow");
    row.dataset.sceneryBayReset = "1";
    var meta = ctx.append(ctx.el("div", "kmeta"),
      ctx.append(ctx.el("div", "klabel-line"), ctx.el("span", "klabel", ctx.tr("js.settings.scenery.bay_reset.label"))),
      ctx.el("p", "kdesc", ctx.tr("js.settings.scenery.bay_reset.description")));
    var feedback = ctx.el("span", "hint ok", state.bayFeedback || "");
    feedback.setAttribute("role", "status");
    var btn = ctx.button("cs-btn sm", ctx.tr("js.settings.scenery.bay_reset.button"), function () {
      try { window.localStorage.removeItem(BAY_HEIGHT_STORAGE_KEY); } catch (e) { /* ignore */ }
      ctx.notifyStageAction("reset-bay");
      state.bayFeedback = ctx.tr("js.settings.scenery.bay_reset.done");
      feedback.textContent = state.bayFeedback;
    });
    btn.dataset.companionAction = "reset-bay";
    row.append(meta, ctx.append(ctx.el("div", "sctl-rail"), ctx.append(ctx.el("div", "kctl-wrap"), btn, feedback)));
    return row;
  }

  // renderSceneryStage lists the 3D stage rows. They ignore the companion
  // level: only the stage's own coupling dims a row (a scene with one view,
  // time of day and quality for the shader scenes, window mode with no scene).
  function renderSceneryStage(ctx) {
    var rowNodes = [];
    for (var key of SCENERY_KEYS) {
      var entry = ctx.byKey.get(key);
      var spec = ctx.specFor(key);
      if (!entry || !spec || !ctx.matches(entry, spec)) continue;
      var row = ctx.renderRow(entry, spec);
      var scene = effectiveValue(ctx, SCENE_KEY);
      if (key === "dashboard.companion_stage_scene_view") {
        var views = window.WsCompanionScenes?.viewsFor(scene) || [];
        row.classList.add("cs-coupled");
        dim(row, views.length <= 1);
      }
      if (key === "dashboard.companion_window_mode") {
        row.classList.add("cs-coupled");
        dim(row, scene === "off");
      }
      if (key === "dashboard.companion_stage_scene_tod" || key === "dashboard.companion_stage_scene_quality") {
        row.classList.add("cs-coupled");
        dim(row, scene !== "colosseum" && scene !== "moraine");
      }
      rowNodes.push(row);
    }
    if (!rowNodes.length) return null;
    var group = makeGroup(ctx, "scenery-stage", "i-image",
      "js.settings.scenery.group.stage.title",
      "js.settings.scenery.group.stage.sub");
    var wrap = ctx.el("div", "cs-core-rows cs-scenery-rows");
    wrap.dataset.scenerySceneRows = "1";
    wrap.append(...rowNodes);
    wrap.append(renderBayReset(ctx));
    group.append(wrap);
    return group;
  }

  // sceneryCard builds one singleton card (Weather, ShaderPack dev folders)
  // and wraps it in a group; the card's own element is re-attached each render.
  function sceneryCard(ctx, name, mod, id, icon, titleKey, subKey) {
    if (!mod || typeof mod.create !== "function") return null;
    if (!sceneryCards[name]) sceneryCards[name] = mod.create(ctx);
    var card = sceneryCards[name];
    if (typeof card.sync === "function") card.sync();
    var group = makeGroup(ctx, id, icon, titleKey, subKey);
    group.append(card.element);
    return group;
  }

  function renderSceneryGroups(ctx) {
    return [
      renderSceneryStage(ctx),
      sceneryCard(ctx, "weather", window.WsSettingsAppearanceWeather, "scenery-weather", "i-hosted",
        "js.settings.scenery.group.weather.title", "js.settings.scenery.group.weather.sub"),
      sceneryCard(ctx, "shader", window.WsSettingsAppearanceShaderDev, "scenery-shader-dev", "i-folder",
        "js.settings.scenery.group.shader.title", "js.settings.scenery.group.shader.sub")
    ].filter(Boolean);
  }

  // renderBodyGroup is the Puppeteer (Body) and 3D stage card. Below the
  // avatar level its header stays crisp with the avatar-only badge and the
  // 1-click switch while its controls dim; at the avatar level the cooldown
  // and hourly cap follow the Puppeteer opt-in.
  function renderBodyGroup(ctx, level) {
    var avatar = level === "avatar";
    var block = roleBlock(ctx, "body");
    var bodyRows = [];
    for (var key of BODY_KEYS) {
      var entry = ctx.byKey.get(key);
      var spec = ctx.specFor(key);
      if (!entry || !spec || !ctx.matches(entry, spec)) continue;
      var row = ctx.renderRow(entry, spec);
      if (COUPLED_KEYS.has(key)) row.classList.add("cs-coupled");
      bodyRows.push(row);
    }
    var showReset = stageResetVisible(ctx);
    if (!block && !bodyRows.length && !showReset) return null;
    var right = ctx.el("div", "cs-group-head-right");
    var pill = ctx.el("span", "cs-pill " + (avatar ? "ok" : "official"),
      ctx.tr(avatar ? "js.settings.companion.body.active" : "js.settings.companion.body.avatar_only"));
    pill.dataset.companionAvatarOnly = avatar ? "0" : "1";
    right.append(pill);
    if (!avatar) right.append(switchButton(ctx, "avatar"));
    var group = makeGroup(ctx, "body", "i-layers",
      "js.settings.companion.group.body.title",
      "js.settings.companion.group.body.sub",
      right);

    var inner = ctx.el("div", "cs-dim-block cs-body-rows");
    inner.dataset.companionBodyControls = "1";
    if (block) inner.append(ctx.append(ctx.el("div", "cs-group-body cs-body-tier"), ...block));
    var rowsWrap = ctx.el("div", "cs-core-rows");
    rowsWrap.append(...bodyRows);
    if (showReset) rowsWrap.append(renderStageReset(ctx));
    inner.append(rowsWrap);
    group.append(dim(inner, !avatar));
    return group;
  }

  function attention() {
    if (state.pendingItems !== null) return state.pendingItems.length;
    return state.soulData && typeof state.soulData.pendingCount === "number" ? state.soulData.pendingCount : 0;
  }

  function refreshAttention(onUpdate) {
    if (state.soulData || state.soulLoading || state.attentionRequested || typeof fetch !== "function") return;
    state.attentionRequested = true;
    fetchJson("/api/companion/soul").then(function (res) {
      if (res.ok && res.data) {
        state.soulData = res.data;
        if (!state.personaDirty) state.personaDraft = res.data.persona || "";
        if (!state.profileDirty) state.profileDraft = res.data.profile || "";
        if (typeof onUpdate === "function") onUpdate();
      } else {
        state.attentionRequested = false;
      }
    }).catch(function () {
      state.attentionRequested = false;
    });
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
    splitTokens: splitTokens,
    attachHoldConfirm: attachHoldConfirm,
    levelOf: levelOf
  };

  function render(options) {
    var section = options.section || "companion";
    var ctx = Object.assign({}, options, { section: section, byKey: entryMap(options.entries) });

    var panel = ctx.el("div", "cs-panel");
    panel.dataset.companionSettingsPanel = "1";
    panel.dataset.subpage = section;

    var packsMod = window.WsSettingsCompanionPacks;
    var soulMod = window.WsSettingsCompanionSoul;
    var sourcesMod = window.WsSettingsCompanionSources;
    var groups = [];
    var level = levelOf(ctx);
    panel.dataset.companionLevel = level;

    if (section === "companion") {
      groups = [
        renderLevelGroup(ctx),
        renderBrainGroup(ctx, level),
        renderBodyGroup(ctx, level),
        renderSceneryHint(ctx)
      ].filter(Boolean);
    } else if (section === "scenery") {
      // Never dimmed by the companion level: the stage runs at off and
      // messenger too.
      groups = renderSceneryGroups(ctx);
    } else if (section === "companion_avatars") {
      ensureCatalog(ctx.rerender);
      var avatarNodes = packsMod ? packsMod.renderAvatarGroup(ctx) : null;
      if (Array.isArray(avatarNodes)) groups.push(...avatarNodes.filter(Boolean));
      else if (avatarNodes) groups.push(avatarNodes);
      if (sourcesMod) {
        var sourcesGroup = sourcesMod.renderSourcesGroup(ctx);
        if (sourcesGroup) groups.push(sourcesGroup);
        var advGroup = sourcesMod.renderAdvancedGroup(ctx);
        if (advGroup) groups.push(advGroup);
      }
    } else if (section === "companion_soul") {
      var memGroup = soulMod ? soulMod.renderMemoryGroup(ctx) : null;
      if (memGroup) groups.push(memGroup);
    }

    if (!groups.length) {
      return null;
    }
    // Avatars & Packs acts only at the avatar level and Soul & Memory at
    // messenger or avatar; below that a tonal callout with the 1-click
    // switch sits above the dimmed cards.
    var lead = null;
    if (section === "companion_avatars" && level !== "avatar") {
      lead = callout(ctx, "", level === "messenger"
        ? "js.settings.companion.avatars.callout_messenger"
        : "js.settings.companion.avatars.callout_off", "avatar");
      lead.dataset.companionAvatarCallout = level;
      groups.forEach(function (node) { dim(node, true); });
    } else if (section === "companion_soul" && level === "off") {
      lead = callout(ctx, "warn", "js.settings.companion.soul.callout_off", "messenger");
      lead.dataset.companionSoulCallout = level;
      groups.forEach(function (node) { dim(node, true); });
    }
    if (lead) panel.append(lead);
    panel.append(...groups);
    return panel;
  }

  window.WsSettingsCompanion = {
    stageSceneLabels: window.WsCompanionScenes?.SCENE_LABELS || {
      off: "js.settings.key.dashboard.companion_stage_scene.off",
      ocean: "js.settings.key.dashboard.companion_stage_scene.ocean",
      midwater: "js.settings.key.dashboard.companion_stage_scene.midwater",
      meadow: "js.settings.key.dashboard.companion_stage_scene.meadow",
      city: "js.settings.key.dashboard.companion_stage_scene.city",
      cloud: "js.settings.key.dashboard.companion_stage_scene.cloud",
      forest: "js.settings.key.dashboard.companion_stage_scene.forest",
      earth: "js.settings.key.dashboard.companion_stage_scene.earth",
      colosseum: "js.settings.key.dashboard.companion_stage_scene.colosseum",
      moraine: "js.settings.key.dashboard.companion_stage_scene.moraine"
    },
    windowModeLabels: {
      bottom: "js.settings.key.dashboard.companion_window_mode.bottom",
      "scene-front": "js.settings.key.dashboard.companion_window_mode.scene-front",
      "menu-slot": "js.settings.key.dashboard.companion_window_mode.menu-slot",
      "menu-full": "js.settings.key.dashboard.companion_window_mode.menu-full"
    },
    stageSceneTodLabels: {
      auto: "js.settings.key.dashboard.companion_stage_scene_tod.auto",
      day: "js.settings.key.dashboard.companion_stage_scene_tod.day",
      golden: "js.settings.key.dashboard.companion_stage_scene_tod.golden",
      blue: "js.settings.key.dashboard.companion_stage_scene_tod.blue"
    },
    stageSceneQualityLabels: {
      low: "js.settings.key.dashboard.companion_stage_scene_quality.low",
      balanced: "js.settings.key.dashboard.companion_stage_scene_quality.balanced",
      high: "js.settings.key.dashboard.companion_stage_scene_quality.high"
    },
    sceneryKeys: SCENERY_KEYS,
    sceneryText: SCENERY_TEXT,
    destroy: function () {
      Object.keys(sceneryCards).forEach(function (name) {
        var card = sceneryCards[name];
        if (card && typeof card.destroy === "function") card.destroy();
        sceneryCards[name] = null;
      });
    },
    render: render,
    attention: attention,
    refreshAttention: refreshAttention,
    resetState: function () {
      state.catalog = null;
      state.catalogLoading = false;
      state.catalogError = "";
      state.sourceListings.clear();
      state.updateStatus.clear();
      state.vrmFeedback = null;
      state.packBusyId = "";
      state.sourceBusy = "";
      state.sourceFeedback = null;
      state.stageFeedback = "";
      state.bayFeedback = "";
      state.levelBusy = false;
      state.levelError = false;
      state.zipFile = null;
      state.zipListing = null;
      state.zipSelected.clear();
      state.zipFeedback = null;
      state.memoryTab = "soul";
      state.memoryKey = "";
      state.soulData = null;
      state.soulLoading = false;
      state.soulError = "";
      state.attentionRequested = false;
      state.personaDraft = "";
      state.profileDraft = "";
      state.personaDirty = false;
      state.profileDirty = false;
      state.soulSavingDoc = "";
      state.memoryFeedback = null;
      state.pendingItems = null;
      state.pendingLoading = false;
      state.pendingFailed = false;
      state.pendingDrafts.clear();
      state.pendingBusyId = 0;
      state.episodesData = null;
      state.episodesLoading = false;
      state.episodesQuery = "";
      state.episodesProject = "";
      state.episodesBusy = false;
      state.soulExporting = false;
      state.soulImporting = false;
      state.soulImportOverwrite = false;
      state.syncFeedback = null;
      if (window.WsSettingsCompanionAgents) window.WsSettingsCompanionAgents.resetState();
    }
  };
})();
