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

  function studioEligibility(pack) {
    if (!pack || pack.renderer !== "vrm") {
      return { ok: false, reasonKey: "js.settings.companion.open_studio_disabled_non_vrm" };
    }
    if (pack.origin && pack.origin.kind && pack.origin.kind !== "local") {
      return { ok: false, reasonKey: "js.settings.companion.open_studio_disabled_remote" };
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

  function renderAvatarGroup(ctx) {
    var packEntry = ctx.byKey.get("dashboard.companion_pack");
    var packSpec = ctx.specFor("dashboard.companion_pack");
    if (!groupMatchesFilter(ctx, ["dashboard.companion_pack"], [
      ctx.tr("js.settings.companion.group.avatar.title"),
      ctx.tr("js.settings.companion.vrm.drop_title"),
      ctx.tr("js.settings.companion.open_studio"),
      "vrm", "avatar", "pack", "3d", "studio", "rig"
    ])) return null;

    var canManagePacks = ctx.scope === "global" && canEditKey(ctx, "dashboard.companion_pack");
    var canWritePackKey = canEditKey(ctx, "dashboard.companion_pack");
    var resolved = resolveActivePack(ctx);
    var active = resolved.active;
    var hasAnyVrm = resolved.packs.length > 0;

    var packProv = null;
    if (packEntry && packSpec) {
      packProv = ctx.renderKeyProvenance(packEntry, packSpec);
    }

    var group = makeGroup(ctx, "avatar", "i-person",
      "js.settings.companion.group.avatar.title",
      "js.settings.companion.group.avatar.sub",
      packProv ? packProv.node : null);

    if (packProv && packProv.drawer) group.append(packProv.drawer);

    var body = ctx.el("div", "cs-group-body");

    // 1. Active Avatar Hero Card (or clean VRM-empty state with wizard hook)
    var hero = ctx.el("div", "cs-avatar-hero" + (active ? "" : " is-empty"));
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
        ctx.el("span", "cs-avatar-name", active.name || active.id),
        ctx.el("span", "cs-pill vrm", ctx.tr("js.settings.companion.badge.vrm")));
      if (resolved.isAuto) {
        titleRow.append(ctx.el("span", "cs-pill ok", ctx.tr("js.settings.companion.badge.auto")));
      }
      var activeVer = packVersion(active);
      if (activeVer) {
        titleRow.append(ctx.el("span", "cs-pill", "v" + activeVer));
      }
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
        "cs-btn sm " + (studioElig.ok ? "soft-pri" : "ghost"),
        ctx.tr("js.settings.companion.open_studio"),
        function () {
          if (!studioElig.ok) return;
          window.open("/companion/studio?pack=" + encodeURIComponent(active.id), "_blank", "noopener");
        }
      );
      studioBtn.prepend(ctx.svgIcon("l-external-link"));
      studioBtn.disabled = !studioElig.ok;
      studioBtn.title = ctx.tr(studioElig.ok ? "js.settings.companion.open_studio_tip" : studioElig.reasonKey);
      studioBtn.dataset.companionOpenStudio = active.id || "";
      heroRight.append(studioBtn);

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
        ctx.el("span", "cs-avatar-name", ctx.tr("js.settings.companion.hero.empty_title")),
        ctx.el("span", "cs-pill vrm", ctx.tr("js.settings.companion.badge.vrm")));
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
    body.append(hero);

    // 2. Conditional Official 3D VRM Banner when no VRM pack is installed
    if (state.catalog && !hasAnyVrm) {
      var vrmBanner = ctx.el("div", "cs-official-vrm-banner");
      vrmBanner.dataset.companionOfficialVrmBanner = "1";
      var copy = ctx.append(ctx.el("div", "cs-official-vrm-copy"),
        ctx.append(ctx.el("div", "cs-official-vrm-head"),
          ctx.el("span", "cs-pill vrm", ctx.tr("js.settings.companion.badge.vrm")),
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
      body.append(vrmBanner);
    }

    // 3. Borderless tonal .vrm dropzone + styled file picker (no raw file input)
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

    if (state.vrmFeedback) {
      var fb = ctx.el("div", "cs-feedback " + state.vrmFeedback.kind, state.vrmFeedback.text);
      fb.setAttribute("role", "status");
      dropzone.append(fb);
    }
    body.append(dropzone);

    // 4. Installed Packs List
    var subHead = ctx.append(ctx.el("div", "cs-sub-heading"),
      ctx.el("h4", "", ctx.tr("js.settings.companion.packs.heading")),
      ctx.el("span", "", state.catalog ? ctx.tr("js.settings.companion.packs.count", resolved.packs.length) : ""));
    body.append(subHead);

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
    return group;
  }

  function renderInstalledPackRow(ctx, pack, active, packEntry, canWritePackKey, canManagePacks) {
    var isActive = active && active.id === pack.id;
    var li = ctx.el("li", "cs-pack-row" + (isActive ? " is-active" : ""));
    li.dataset.companionPackRow = pack.id;

    var title = ctx.append(ctx.el("div", "cs-pack-title"),
      ctx.el("strong", "", pack.name || pack.id),
      ctx.el("span", "cs-pill vrm", ctx.tr("js.settings.companion.badge.vrm")));
    if (isActive) title.append(ctx.el("span", "cs-pill ok", ctx.tr("js.settings.companion.badge.active")));
    if (pack.origin && pack.origin.official) title.append(ctx.el("span", "cs-pill official", ctx.tr("js.settings.companion.badge.official")));
    else if (pack.origin && pack.origin.kind === "local") title.append(ctx.el("span", "cs-pill", ctx.tr("js.settings.companion.badge.local")));

    var metaParts = [pack.id];
    var ver = packVersion(pack);
    if (ver) metaParts.push("v" + ver);
    metaParts.push(packOriginText(ctx.tr, pack));
    var main = ctx.append(ctx.el("div", "cs-pack-main"), title, ctx.el("span", "cs-pack-meta", metaParts.join(" · ")));

    var actions = ctx.el("div", "cs-pack-actions");
    var applyBtn = ctx.button(
      "cs-btn sm " + (isActive ? "ghost" : "soft-pri"),
      ctx.tr(isActive ? "js.settings.companion.packs.applied" : "js.settings.companion.packs.apply"),
      function () {
        if (!packEntry || !canWritePackKey || isActive) return;
        ctx.submitConfig(packEntry, "set", pack.id).then(function () {
          ctx.notifyPacksChanged();
        });
      }
    );
    applyBtn.disabled = isActive || !canWritePackKey;
    applyBtn.dataset.companionPackApply = pack.id;
    actions.append(applyBtn);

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
        var chkBtn = ctx.button("cs-btn sm ghost", chkLabel, function () {
          checkPackUpdate(ctx, pack, originSource);
        });
        chkBtn.disabled = !!(up && up.state === "checking");
        chkBtn.dataset.companionPackCheck = pack.id;
        actions.append(chkBtn);
      }
    }

    // Inline 2-step delete (no window.confirm)
    if (canManagePacks) {
      if (state.pendingDeletePack === pack.id) {
        var confirmBox = ctx.el("span", "cs-confirm-inline");
        confirmBox.dataset.companionPackConfirm = pack.id;
        var yesBtn = ctx.button("cs-btn sm danger-solid", ctx.tr("js.settings.companion.packs.confirm"), function () {
          uninstallPack(ctx, pack, isActive, packEntry, canWritePackKey);
        });
        yesBtn.dataset.companionPackConfirmYes = pack.id;
        var noBtn = ctx.button("cs-btn sm ghost", ctx.tr("js.settings.companion.packs.cancel"), function () {
          state.pendingDeletePack = "";
          ctx.rerender();
        });
        confirmBox.append(ctx.el("span", "", ctx.tr("js.settings.companion.packs.delete_prompt")), yesBtn, noBtn);
        actions.append(confirmBox);
      } else {
        var delBtn = ctx.button("cs-btn sm danger", ctx.tr("js.settings.companion.packs.delete"), function () {
          state.pendingDeletePack = pack.id;
          ctx.rerender();
        });
        delBtn.dataset.companionPackDelete = pack.id;
        actions.append(delBtn);
      }
    }

    li.append(main, actions);
    return li;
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
    state.pendingDeletePack = "";
    var res = await fetchJson("/api/companion/packs/" + encodeURIComponent(pack.id) + "/uninstall", { method: "POST" });
    if (!res.ok) {
      state.vrmFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
      ctx.rerender();
      return;
    }
    if (res.data && Array.isArray(res.data.packs)) {
      state.catalog = res.data;
    } else {
      var fresh = await fetchJson("/api/companion/packs");
      if (fresh.ok && fresh.data) state.catalog = fresh.data;
    }
    if (wasActive && packEntry && canWritePackKey) {
      var remaining = (state.catalog && Array.isArray(state.catalog.packs) ? state.catalog.packs : [])
        .filter(function (p) { return p && p.renderer === "vrm"; });
      await ctx.submitConfig(packEntry, remaining.length ? "set" : "reset", remaining.length ? "auto" : "");
    }
    state.vrmFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.packs.deleted", pack.name || pack.id) };
    ctx.notifyPacksChanged();
    ctx.rerender();
  }

  window.WsSettingsCompanionPacks = {
    studioEligibility: studioEligibility,
    renderAvatarGroup: renderAvatarGroup
  };
})();
