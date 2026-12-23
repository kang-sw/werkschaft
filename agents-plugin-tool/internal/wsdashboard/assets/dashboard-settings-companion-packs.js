(function () {
  "use strict";

  var S = window.WsSettingsCompanionShared;
  var state = S.state;
  var fetchJson = S.fetchJson;
  var extractErrorMessage = S.extractErrorMessage;
  var effectiveValue = S.effectiveValue;
  var canEditKey = S.canEditKey;
  var resolveActivePack = S.resolveActivePack;
  var groupMatchesFilter = S.groupMatchesFilter;
  var makeGroup = S.makeGroup;
  var attachHoldConfirm = S.attachHoldConfirm;

  function studioEligibility(pack) {
    if (!pack || pack.renderer !== "vrm") {
      return { ok: false, reasonKey: "js.settings.companion.open_studio_disabled_non_vrm" };
    }
    if (pack.id === "default" || pack.builtin === true || pack.source === "builtin" || pack.source === "embedded") {
      return { ok: false, reasonKey: "js.settings.companion.open_studio_disabled_builtin" };
    }
    if (pack.origin && pack.origin.kind && pack.origin.kind !== "local") {
      return { ok: true, reasonKey: "js.settings.companion.open_studio_readonly_tip" };
    }
    return { ok: true, reasonKey: "" };
  }

  function packVersion(pack) {
    if (!pack) return "";
    return pack.version || (pack.origin && pack.origin.version) || "";
  }

  function vrmDisplayStem(filename) {
    var base = (filename || "avatar.vrm").replace(/^.*[/\\]/, "");
    return base.replace(/\.vrm$/i, "").trim() || "avatar";
  }

  function avatarGlyph() {
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 36 36");
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "1.9");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    svg.setAttribute("aria-hidden", "true");
    var head = document.createElementNS(ns, "circle");
    head.setAttribute("cx", "18"); head.setAttribute("cy", "12"); head.setAttribute("r", "5.5");
    var body = document.createElementNS(ns, "path");
    body.setAttribute("d", "M8.5 30c1.4-6.2 5.2-9.5 9.5-9.5s8.1 3.3 9.5 9.5");
    var halo = document.createElementNS(ns, "path");
    halo.setAttribute("d", "M6 12c0-3.5 5.4-6 12-6s12 2.5 12 6");
    halo.setAttribute("opacity", "0.45");
    svg.append(halo, head, body);
    return svg;
  }

  function packOriginText(tr, pack) {
    var origin = pack && pack.origin;
    if (!origin) return tr("js.settings.companion.badge.local");
    if (origin.official) return tr("js.settings.companion.packs.origin_official");
    if (origin.kind === "local") return tr("js.settings.companion.packs.origin_local", origin.source || pack.id);
    if (origin.source) return tr("js.settings.companion.packs.origin_remote", origin.source);
    return tr("js.settings.companion.badge.local");
  }

  async function handleVrmFile(ctx, file, canManagePacks, packEntry, canWritePackKey) {
    if (!file || !canManagePacks || state.vrmBusy) return;
    if (!/\.vrm$/i.test(file.name || "")) {
      state.vrmFeedback = { kind: "err", text: ctx.tr("js.settings.companion.vrm.invalid_ext") };
      ctx.rerender();
      return;
    }
    state.vrmBusy = true;
    state.vrmFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.vrm.importing", file.name) };
    ctx.rerender();
    try {
      var stem = vrmDisplayStem(file.name);
      var url = "/api/companion/packs/import-vrm?name=" + encodeURIComponent(stem) +
        "&filename=" + encodeURIComponent(file.name);
      var res = await fetchJson(url, {
        method: "POST",
        headers: { "Content-Type": "model/gltf-binary" },
        body: file
      });
      if (!res.ok || !res.data || !res.data.id) {
        state.vrmFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
        return;
      }
      var imported = res.data;
      var freshCat = await fetchJson("/api/companion/packs");
      if (freshCat.ok && freshCat.data && Array.isArray(freshCat.data.packs)) {
        state.catalog = freshCat.data;
      }
      if (state.vrmAutoActivate && packEntry && canWritePackKey) {
        await ctx.submitConfig(packEntry, "set", imported.id);
      }
      ctx.notifyPacksChanged();
      state.vrmFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.vrm.imported", imported.name || imported.id) };
    } catch (e) {
      state.vrmFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
    } finally {
      state.vrmBusy = false;
      ctx.rerender();
    }
  }

  function renderVrmDropzone(ctx) {
    var packEntry = ctx.byKey.get("dashboard.companion_pack");
    var canManagePacks = ctx.scope === "global" && canEditKey(ctx, "dashboard.companion_pack");
    var canWritePackKey = canEditKey(ctx, "dashboard.companion_pack");

    var dropzone = ctx.el("div", "cs-vrm-dropzone");
    dropzone.dataset.companionVrmDropzone = "1";

    var fileInput = ctx.el("input", "cs-sr-only");
    fileInput.type = "file";
    fileInput.accept = ".vrm";
    fileInput.tabIndex = -1;
    fileInput.dataset.companionVrmInput = "1";

    fileInput.addEventListener("change", function () {
      var file = fileInput.files && fileInput.files[0];
      fileInput.value = "";
      if (file) handleVrmFile(ctx, file, canManagePacks, packEntry, canWritePackKey);
    });

    dropzone.addEventListener("dragover", function (e) {
      if (!canManagePacks) return;
      e.preventDefault();
      dropzone.dataset.drag = "over";
    });
    dropzone.addEventListener("dragleave", function (e) {
      if (!dropzone.contains(e.relatedTarget)) delete dropzone.dataset.drag;
    });
    dropzone.addEventListener("drop", function (e) {
      e.preventDefault();
      delete dropzone.dataset.drag;
      if (!canManagePacks) return;
      var file = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0];
      if (file) handleVrmFile(ctx, file, canManagePacks, packEntry, canWritePackKey);
    });

    var pickBtn = ctx.button("cs-btn pri", ctx.tr("js.settings.companion.vrm.choose"), function () {
      fileInput.click();
    });
    pickBtn.prepend(ctx.svgIcon("i-plus"));
    pickBtn.disabled = !canManagePacks || state.vrmBusy;
    pickBtn.dataset.companionVrmChoose = "1";

    var dropMain = ctx.append(ctx.el("div", "cs-vrm-drop-main"),
      ctx.append(ctx.el("div", "cs-vrm-drop-icon"), ctx.svgIcon("i-archive-restore")),
      ctx.append(ctx.el("div", "cs-vrm-drop-copy"),
        ctx.el("strong", "", ctx.tr("js.settings.companion.vrm.drop_title")),
        ctx.el("p", "", ctx.tr("js.settings.companion.vrm.drop_desc"))),
      ctx.append(ctx.el("div", "cs-vrm-drop-actions"), pickBtn),
      fileInput);

    var autoCheck = ctx.el("input");
    autoCheck.type = "checkbox";
    autoCheck.checked = state.vrmAutoActivate;
    autoCheck.disabled = !canManagePacks;
    autoCheck.addEventListener("change", function () { state.vrmAutoActivate = autoCheck.checked; });
    var checkLabel = ctx.append(ctx.el("label", "cs-inline-check"), autoCheck,
      ctx.el("span", "", ctx.tr("js.settings.companion.vrm.auto_activate")));

    var dropFoot = ctx.append(ctx.el("div", "cs-vrm-drop-foot"), checkLabel);
    if (!canManagePacks) {
      dropFoot.append(ctx.el("span", "hint", ctx.tr("js.settings.companion.vrm.readonly")));
    }
    dropzone.append(dropMain, dropFoot);
    var discovery = ctx.el("p", "hint");
    window.WsVrmDiscovery.renderDiscovery(discovery, ctx.tr("js.settings.companion.vrm.discovery"),
      function (text) { return ctx.el("span", "", text); },
      function (label) { return ctx.el("a", "", label); });
    dropzone.appendChild(discovery);

    if (state.vrmFeedback) {
      var fb = ctx.el("div", "cs-feedback " + state.vrmFeedback.kind, state.vrmFeedback.text);
      fb.setAttribute("role", "status");
      dropzone.append(fb);
    }
    return dropzone;
  }

  function renderAvatarGroup(ctx) {
    var packEntry = ctx.byKey.get("dashboard.companion_pack");
    var packSpec = ctx.specFor("dashboard.companion_pack");
    if (!groupMatchesFilter(ctx, ["dashboard.companion_pack"], [
      ctx.tr("js.settings.companion.group.avatar.title"),
      ctx.tr("js.settings.companion.vrm.drop_title"),
      ctx.tr("js.settings.companion.open_studio"),
      ctx.tr("js.settings.companion.open_studio_sm"),
      "state machine", "vrm", "avatar", "pack", "3d", "studio", "rig"
    ])) return null;

    var canManagePacks = ctx.scope === "global" && canEditKey(ctx, "dashboard.companion_pack");
    var canWritePackKey = canEditKey(ctx, "dashboard.companion_pack");
    var resolved = resolveActivePack(ctx);
    var active = resolved.active;
    var hasAnyVrm = resolved.packs.length > 0;
    var nodes = [];

    // 1. Flat top-level Active Avatar Hero Card (no nested card-in-card wrapper)
    var hero = ctx.el("section", "cs-avatar-hero" + (active ? "" : " is-empty"));
    hero.dataset.companionAvatarHero = "1";
    hero.dataset.activeRenderer = active ? "vrm" : "none";
    if (!active) {
      hero.dataset.companionVrmEmpty = "1";
      hero.dataset.companionWizardHook = "vrm-setup";
    }

    var emblem = ctx.el("div", "cs-avatar-emblem" + (active ? "" : " is-empty"));
    emblem.append(avatarGlyph());

    var info = ctx.el("div", "cs-avatar-info");
    var heroRight = ctx.el("div", "cs-avatar-hero-right");

    if (active) {
      var titleRow = ctx.append(ctx.el("div", "cs-avatar-title-row"),
        ctx.el("span", "cs-avatar-name", active.name || active.id));
      var activeVer = packVersion(active);
      if (activeVer) titleRow.append(ctx.el("span", "cs-pill", "v" + activeVer));
      if (resolved.isAuto) titleRow.append(ctx.el("span", "cs-pill ok", ctx.tr("js.settings.companion.badge.auto")));
      info.append(titleRow);
      var originLine = resolved.isAuto
        ? ctx.tr("js.settings.companion.hero.auto_hint", active.id) + " · " + packOriginText(ctx.tr, active)
        : packOriginText(ctx.tr, active);
      info.append(ctx.el("span", "cs-pack-meta", originLine));

      if (active.persona && (active.persona.name || active.persona.voice)) {
        var persona = ctx.el("div", "cs-avatar-persona");
        if (active.persona.name) persona.append(ctx.el("span", "cs-avatar-persona-name", active.persona.name));
        if (active.persona.voice) persona.append(ctx.el("span", "cs-avatar-persona-voice", active.persona.voice));
        info.append(persona);
      }

      var studioElig = studioEligibility(active);
      var studioBtn = ctx.button(
        "cs-btn sm " + (studioElig.ok ? "pri" : "ghost"),
        ctx.tr("js.settings.companion.open_studio"),
        function () {
          if (!studioElig.ok) return;
          window.open("/companion/studio?pack=" + encodeURIComponent(active.id), "_blank", "noopener");
        }
      );
      studioBtn.prepend(ctx.svgIcon("l-external-link"));
      studioBtn.disabled = !studioElig.ok;
      studioBtn.title = ctx.tr(studioElig.reasonKey || "js.settings.companion.open_studio_tip", active.id);
      studioBtn.dataset.companionOpenStudio = active.id || "";
      var studioSmBtn = ctx.button("cs-btn sm ghost", ctx.tr("js.settings.companion.open_studio_sm"), function () {
        if (!studioElig.ok) return;
        window.open("/companion/studio?pack=" + encodeURIComponent(active.id) + "&tab=sm", "_blank", "noopener");
      });
      studioSmBtn.disabled = !studioElig.ok;
      studioSmBtn.title = ctx.tr(studioElig.reasonKey || "js.settings.companion.open_studio_sm_tip", active.id);
      studioSmBtn.dataset.companionOpenStudioSm = active.id || "";
      heroRight.append(studioBtn, studioSmBtn);

      if (!resolved.isAuto && canWritePackKey && packEntry) {
        var autoBtn = ctx.button("cs-btn sm soft-pri", ctx.tr("js.settings.companion.hero.use_auto"), function () {
          ctx.submitConfig(packEntry, "set", "auto").then(function () {
            ctx.notifyPacksChanged();
          });
        });
        autoBtn.dataset.companionUseAuto = "1";
        heroRight.append(autoBtn);
      }
    } else {
      hero.dataset.companionEmptyState = "1";
      var emptyTitleRow = ctx.append(ctx.el("div", "cs-avatar-title-row"),
        ctx.el("span", "cs-avatar-name", ctx.tr("js.settings.companion.hero.empty_title")));
      info.append(emptyTitleRow, ctx.el("span", "cs-pack-meta", ctx.tr("js.settings.companion.hero.empty_desc")));
      if (hasAnyVrm && !resolved.isAuto && canWritePackKey && packEntry) {
        var useAutoBtn = ctx.button("cs-btn sm soft-pri", ctx.tr("js.settings.companion.hero.use_auto"), function () {
          ctx.submitConfig(packEntry, "set", "auto").then(function () {
            ctx.notifyPacksChanged();
          });
        });
        useAutoBtn.dataset.companionUseAuto = "1";
        heroRight.append(useAutoBtn);
      }
    }
    hero.append(emblem, info, heroRight);
    nodes.push(hero);

    // 2. Conditional Official 3D VRM Banner when no VRM pack is installed
    if (state.catalog && !hasAnyVrm) {
      var vrmBanner = ctx.el("div", "cs-official-vrm-banner");
      vrmBanner.dataset.companionOfficialVrmBanner = "1";
      var copy = ctx.append(ctx.el("div", "cs-official-vrm-copy"),
        ctx.append(ctx.el("div", "cs-official-vrm-head"),
          ctx.el("strong", "", ctx.tr("js.settings.companion.hero.official_vrm_title"))),
        ctx.el("p", "", ctx.tr("js.settings.companion.hero.official_vrm_desc")));
      var cta = ctx.button("cs-btn pri sm", ctx.tr("js.settings.companion.hero.official_vrm_cta"), function () {
        if (window.WsSettingsCompanionSources) {
          window.WsSettingsCompanionSources.fetchSource(ctx, "official", true);
        }
        var sourcesEl = document.querySelector("[data-companion-group='sources']");
        if (sourcesEl && sourcesEl.scrollIntoView) sourcesEl.scrollIntoView({ behavior: "smooth", block: "nearest" });
      });
      cta.dataset.companionOfficialVrmCta = "1";
      vrmBanner.append(copy, cta);
      nodes.push(vrmBanner);
    }

    // 3. Installed Packs List Group
    var packProv = packEntry && packSpec ? ctx.renderKeyProvenance(packEntry, packSpec) : null;
    var headRight = ctx.el("div", "cs-group-head-right");
    if (state.catalog) {
      headRight.append(ctx.el("span", "cs-pill", ctx.tr("js.settings.companion.packs.count", resolved.packs.length)));
    }
    if (packProv) headRight.append(packProv.node);

    var group = makeGroup(ctx, "avatar", "i-person",
      "js.settings.companion.packs.heading",
      "js.settings.companion.group.avatar.sub",
      headRight.children.length ? headRight : null);
    if (packProv && packProv.drawer) group.append(packProv.drawer);

    var body = ctx.el("div", "cs-group-body");
    if (state.catalogLoading && !state.catalog) {
      body.append(ctx.el("p", "hint", ctx.tr("js.settings.companion.packs.loading")));
    } else if (state.catalogError && !state.catalog) {
      body.append(ctx.el("div", "cs-feedback err", ctx.tr("js.settings.companion.packs.load_failed")));
    } else if (!resolved.packs.length) {
      var emptyPacks = ctx.el("div", "cs-mem-empty", ctx.tr("js.settings.companion.packs.empty"));
      emptyPacks.dataset.companionPackEmpty = "1";
      body.append(emptyPacks);
    } else {
      var list = ctx.el("ul", "cs-pack-list");
      list.dataset.companionPackList = "1";
      for (var pack of resolved.packs) {
        list.append(renderInstalledPackRow(ctx, pack, active, packEntry, canWritePackKey, canManagePacks));
      }
      body.append(list);
    }

    group.append(body);
    nodes.push(group);
    return nodes;
  }

  function renderInstalledPackRow(ctx, pack, active, packEntry, canWritePackKey, canManagePacks) {
    var isActive = active && active.id === pack.id;
    var li = ctx.el("li", "cs-pack-row" + (isActive ? " is-active" : ""));
    li.dataset.companionPackRow = pack.id;

    var title = ctx.append(ctx.el("div", "cs-pack-title"),
      ctx.el("strong", "", pack.name || pack.id));
    if (isActive) title.append(ctx.el("span", "cs-pill ok", ctx.tr("js.settings.companion.badge.active")));
    if (pack.origin && pack.origin.official) title.append(ctx.el("span", "cs-pill official", ctx.tr("js.settings.companion.badge.official")));

    var metaParts = [pack.id];
    var ver = packVersion(pack);
    if (ver) metaParts.push("v" + ver);
    metaParts.push(packOriginText(ctx.tr, pack));
    var main = ctx.append(ctx.el("div", "cs-pack-main"), title, ctx.el("span", "cs-pack-meta", metaParts.join(" · ")));
    var script = renderPackScript(ctx, pack, isActive, title);
    if (script) main.append(script);

    var actions = ctx.el("div", "cs-pack-actions");
    if (!isActive) {
      var applyBtn = ctx.button("cs-btn sm soft-pri", ctx.tr("js.settings.companion.packs.apply"), function () {
        if (!packEntry || !canWritePackKey) return;
        ctx.submitConfig(packEntry, "set", pack.id).then(function () {
          ctx.notifyPacksChanged();
        });
      });
      applyBtn.disabled = !canWritePackKey;
      applyBtn.dataset.companionPackApply = pack.id;
      actions.append(applyBtn);
    }

    // Update check / update for remote or official packs
    var originSource = pack.origin && (pack.origin.official ? "official" : (pack.origin.kind !== "local" ? pack.origin.source : ""));
    if (originSource && canManagePacks) {
      var up = state.updateStatus.get(pack.id);
      if (up && up.state === "update") {
        var updBtn = ctx.button("cs-btn sm pri", ctx.tr("js.settings.companion.packs.update"), function () {
          if (window.WsSettingsCompanionSources) {
            window.WsSettingsCompanionSources.installFromSource(ctx, originSource, pack.id);
          }
        });
        updBtn.dataset.companionPackUpdate = pack.id;
        actions.append(updBtn);
      } else {
        var chkLabel = up && up.state === "checking"
          ? ctx.tr("js.settings.companion.packs.checking")
          : up && up.state === "up-to-date"
            ? ctx.tr("js.settings.companion.packs.up_to_date")
            : ctx.tr("js.settings.companion.packs.check_update");
        var chkBtn = ctx.button("cs-ibtn" + (up && up.state === "up-to-date" ? " is-ok" : ""), "", function () {
          checkPackUpdate(ctx, pack, originSource);
        });
        chkBtn.append(ctx.svgIcon("i-refresh"));
        chkBtn.title = chkLabel;
        chkBtn.setAttribute("aria-label", chkLabel);
        chkBtn.disabled = !!(up && up.state === "checking");
        chkBtn.dataset.companionPackCheck = pack.id;
        actions.append(chkBtn);
      }
    }

    // Unified hold-to-confirm delete (28px radial icon button, zero window.confirm)
    if (canManagePacks) {
      var delLabel = ctx.tr("js.settings.companion.packs.delete");
      var delBtn = ctx.button("cs-ibtn danger", "");
      delBtn.append(ctx.svgIcon("i-trash"));
      delBtn.title = delLabel;
      delBtn.setAttribute("aria-label", (pack.name || pack.id) + " " + delLabel);
      delBtn.disabled = !!state.packBusyId;
      delBtn.dataset.companionPackDelete = pack.id;
      attachHoldConfirm(ctx, delBtn, {
        mode: "radial",
        onConfirm: function () { uninstallPack(ctx, pack, isActive, packEntry, canWritePackKey); }
      });
      actions.append(delBtn);
    }

    li.append(main, actions);
    return li;
  }

  // State-machine script controls. The per-pack "Use built-in engine"
  // preference lives in localStorage and is broadcast so the live stage (this
  // tab or another) attaches or detaches the script without a reload; the
  // stage answers with its live status, and a fallback offers Retry (which
  // broadcasts "retry" so the stage runs its full resetAndRetry reset,
  // replenishing exhausted budgets and clearing permanent latches). The
  // names mirror WsCompanion.stateMachine.CHANNEL / PREF (that bundle loads
  // with the stage, not with Settings); stage-integration.test.ts pins them.
  var SM_CHANNEL = "ws-companion-state-machine";
  var SM_PREF = "ws.companion.stateMachine.builtin.";
  var smStatus = { packId: "", status: "none", reason: "" };
  var smChannel = null;
  var smCtx = null;

  function smOpen() {
    if (smChannel || typeof BroadcastChannel !== "function") return smChannel;
    try {
      smChannel = new BroadcastChannel(SM_CHANNEL);
      smChannel.addEventListener("message", function (ev) {
        var data = ev && ev.data;
        if (!data || typeof data !== "object") return;
        if (data.type === "status") {
          var next = { packId: String(data.packId || ""), status: String(data.status || "none"), reason: String(data.reason || "") };
          if (next.packId === smStatus.packId && next.status === smStatus.status && next.reason === smStatus.reason) return;
          smStatus = next;
        } else if (data.type !== "engine") {
          return;
        }
        if (smCtx) smCtx.rerender();
      });
      smChannel.postMessage({ type: "status-request" });
    } catch (_) { smChannel = null; }
    return smChannel;
  }

  function smPost(message) {
    try { if (smOpen()) smChannel.postMessage(message); } catch (_) { /* the stage resyncs on its next attach */ }
  }

  function smBuiltin(packId) {
    try { return window.localStorage.getItem(SM_PREF + packId) === "1"; } catch (_) { return false; }
  }

  function renderPackScript(ctx, pack, isActive, title) {
    var sm = pack.stateMachine;
    if (!sm || typeof sm !== "object") return null;
    smCtx = ctx;
    smOpen();
    var kind = sm.error ? "error" : sm.missing ? "missing" : "ok";
    var badge = ctx.el("span", kind === "error" ? "cs-pill fail" : kind === "missing" ? "cs-pill warn" : "cs-pill",
      ctx.tr(kind === "error" ? "js.settings.companion.packs.script_error"
        : kind === "missing" ? "js.settings.companion.packs.script_missing" : "js.settings.companion.packs.script_badge"));
    badge.dataset.companionPackScript = kind;
    if (sm.error) badge.title = String(sm.error);
    else if (sm.path) badge.title = String(sm.path);
    title.append(badge);
    if (kind !== "ok") return null;

    var row = ctx.el("div", "cs-pack-script");
    var check = ctx.el("input");
    check.type = "checkbox";
    check.checked = smBuiltin(pack.id);
    check.dataset.companionPackBuiltin = pack.id;
    check.addEventListener("change", function () {
      try {
        if (check.checked) window.localStorage.setItem(SM_PREF + pack.id, "1");
        else window.localStorage.removeItem(SM_PREF + pack.id);
      } catch (_) { /* the broadcast still switches the live stage */ }
      smPost({ type: "engine", packId: pack.id, builtin: check.checked });
      ctx.rerender();
    });
    row.append(ctx.append(ctx.el("label", "cs-inline-check"), check,
      ctx.el("span", "", ctx.tr("js.settings.companion.packs.use_builtin"))));

    if (isActive && smStatus.packId === pack.id && smStatus.status === "fallback" && !check.checked) {
      var live = ctx.el("span", "cs-pill warn", ctx.tr("js.settings.companion.packs.script_fallback"));
      live.dataset.companionPackScriptStatus = "fallback";
      if (smStatus.reason) live.title = smStatus.reason;
      var retry = ctx.button("cs-btn sm", ctx.tr("js.settings.companion.packs.script_retry"), function () {
        smPost({ type: "retry", packId: pack.id });
      });
      retry.dataset.companionPackRetry = pack.id;
      row.append(live, retry);
    }
    return row;
  }

  async function checkPackUpdate(ctx, pack, source) {
    state.updateStatus.set(pack.id, { state: "checking", source: source });
    ctx.rerender();
    var res = await fetchJson("/api/companion/sources/fetch", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ source: source })
    });
    if (res.ok && res.data && res.data.listing) {
      var listed = (res.data.listing.packs || []).find(function (item) { return item.id === pack.id; });
      if (listed && (listed.status === "update" || (listed.rev && listed.rev !== pack.rev))) {
        state.updateStatus.set(pack.id, { state: "update", source: source, rev: listed.rev });
      } else {
        state.updateStatus.set(pack.id, { state: "up-to-date", source: source });
      }
    } else {
      state.updateStatus.set(pack.id, { state: "error", source: source, message: extractErrorMessage(res, "") });
    }
    ctx.rerender();
  }

  async function uninstallPack(ctx, pack, wasActive, packEntry, canWritePackKey) {
    if (state.packBusyId) return;
    state.packBusyId = pack.id;
    ctx.rerender();
    try {
      var res = await fetchJson("/api/companion/packs/" + encodeURIComponent(pack.id) + "/uninstall", { method: "POST" });
      if (!res.ok) {
        state.vrmFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
        return;
      }
      if (res.data && Array.isArray(res.data.packs)) {
        state.catalog = res.data;
      } else {
        var fresh = await fetchJson("/api/companion/packs");
        if (fresh.ok && fresh.data) state.catalog = fresh.data;
      }
      ctx.notifyPacksChanged();
      if (wasActive && packEntry && canWritePackKey) {
        var remaining = (state.catalog && Array.isArray(state.catalog.packs) ? state.catalog.packs : [])
          .filter(function (p) { return p && p.renderer === "vrm"; });
        await ctx.submitConfig(packEntry, remaining.length ? "set" : "reset", remaining.length ? "auto" : "");
      }
      state.vrmFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.packs.deleted", pack.name || pack.id) };
    } catch (e) {
      state.vrmFeedback = { kind: "err", text: (e && e.message) || ctx.tr("js.settings.error.config_error") };
    } finally {
      state.packBusyId = "";
      ctx.rerender();
    }
  }

  window.WsSettingsCompanionPacks = {
    studioEligibility: studioEligibility,
    renderVrmDropzone: renderVrmDropzone,
    renderAvatarGroup: renderAvatarGroup
  };
})();
