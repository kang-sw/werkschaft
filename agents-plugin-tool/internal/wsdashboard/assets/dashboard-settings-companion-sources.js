(function () {
  "use strict";

  var S = window.WsSettingsCompanionShared;
  var state = S.state;
  var fetchJson = S.fetchJson;
  var extractErrorMessage = S.extractErrorMessage;
  var effectiveValue = S.effectiveValue;
  var canEditKey = S.canEditKey;
  var groupMatchesFilter = S.groupMatchesFilter;
  var makeGroup = S.makeGroup;
  var splitTokens = S.splitTokens;
  var attachHoldConfirm = S.attachHoldConfirm;

  var MAX_CUSTOM_SOURCES = 16;
  var AUTHORING_DOCS = [
    { key: "js.settings.companion.advanced.doc_guide", href: "/api/companion/authoring/guide.md" },
    { key: "js.settings.companion.advanced.doc_pack_schema", href: "/api/companion/authoring/pack.schema.json" },
    { key: "js.settings.companion.advanced.doc_market_schema", href: "/api/companion/authoring/marketplace.schema.json" }
  ];

  function ownerLabel(owner) {
    if (!owner) return "";
    if (typeof owner === "string") return owner;
    return owner.name || "";
  }

  function parseHttpsOrigin(raw) {
    var trimmed = (raw || "").trim();
    if (!trimmed) return { ok: false, origin: "" };
    try {
      var u = new URL(trimmed);
      if (u.protocol !== "https:" || !u.hostname || u.username || u.password) return { ok: false, origin: "" };
      if (!u.pathname || u.pathname === "/") return { ok: false, origin: "" };
      var isZip = u.pathname.toLowerCase().endsWith(".zip");
      if (!isZip && (u.search || u.hash)) return { ok: false, origin: "" };
      return { ok: true, origin: u.origin + u.pathname, normalized: trimmed };
    } catch (e) {
      return { ok: false, origin: "" };
    }
  }

  async function fetchSource(ctx, source, expand) {
    var prev = state.sourceListings.get(source) || {};
    state.sourceListings.set(source, Object.assign({}, prev, {
      loading: true, error: "", expanded: expand !== undefined ? expand : true
    }));
    ctx.rerender();
    try {
      var res = await fetchJson("/api/companion/sources/fetch", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ source: source })
      });
      if (res.ok && res.data && res.data.listing) {
        var errs = res.data.listing.errors || [];
        state.sourceListings.set(source, {
          loading: false,
          error: errs.length ? errs[0].message : "",
          listing: res.data.listing,
          expanded: true
        });
      } else {
        state.sourceListings.set(source, {
          loading: false,
          error: extractErrorMessage(res, ctx.tr("js.settings.companion.sources.fetch_failed")),
          listing: (res.data && res.data.listing) || null,
          expanded: true
        });
      }
    } catch (e) {
      state.sourceListings.set(source, {
        loading: false,
        error: ctx.tr("js.settings.companion.sources.fetch_failed"),
        listing: null,
        expanded: true
      });
    }
    ctx.rerender();
  }

  async function installFromSource(ctx, source, packId) {
    var prev = state.sourceListings.get(source) || {};
    state.sourceListings.set(source, Object.assign({}, prev, { installingId: packId }));
    ctx.rerender();
    try {
      var res = await fetchJson("/api/companion/sources/install", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ source: source, ids: [packId] })
      });
      if (res.ok && res.data) {
        if (res.data.catalog && Array.isArray(res.data.catalog.packs)) {
          state.catalog = res.data.catalog;
        } else {
          var fresh = await fetchJson("/api/companion/packs");
          if (fresh.ok && fresh.data && Array.isArray(fresh.data.packs)) state.catalog = fresh.data;
        }
        if (res.data.listing) {
          state.sourceListings.set(source, {
            loading: false,
            error: "",
            listing: res.data.listing,
            expanded: true,
            installingId: ""
          });
        }
        var failed = ((res.data.listing && res.data.listing.packs) || []).filter(function (p) { return p.error && p.error.message; });
        if (failed.length) {
          var detail = failed.map(function (p) { return p.id + ": " + p.error.message; }).join("; ");
          state.sourceFeedback = { kind: "err", text: detail };
        } else {
          state.updateStatus.delete(packId);
          state.sourceFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.sources.install_done", packId) };
          ctx.notifyPacksChanged();
        }
      } else {
        state.sourceListings.set(source, Object.assign({}, prev, { installingId: "" }));
        state.sourceFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
      }
    } catch (e) {
      state.sourceListings.set(source, Object.assign({}, prev, { installingId: "" }));
      state.sourceFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
    }
    ctx.rerender();
  }

  function renderSourcesGroup(ctx) {
    var sourcesEntry = ctx.byKey.get("dashboard.companion_sources");
    var sourcesSpec = ctx.specFor("dashboard.companion_sources");
    if (!groupMatchesFilter(ctx, ["dashboard.companion_sources"], [
      ctx.tr("js.settings.companion.group.sources.title"),
      ctx.tr("js.settings.companion.sources.official_name"),
      "source", "store", "official", "url"
    ])) return null;

    var canEditSources = ctx.scope === "global" && canEditKey(ctx, "dashboard.companion_sources");
    var customSources = splitTokens(effectiveValue(ctx, "dashboard.companion_sources"));

    var prov = sourcesEntry && sourcesSpec ? ctx.renderKeyProvenance(sourcesEntry, sourcesSpec) : null;
    var group = makeGroup(ctx, "sources", "i-plus",
      "js.settings.companion.group.add_avatar.title",
      "js.settings.companion.group.add_avatar.sub",
      prov ? prov.node : null);
    if (prov && prov.drawer) group.append(prov.drawer);

    var body = ctx.el("div", "cs-group-body");

    // Sub-block 1: Official & Remote Store Sources
    var storeBlock = ctx.el("div", "cs-sub-block");
    storeBlock.append(ctx.append(ctx.el("div", "cs-sub-heading"),
      ctx.el("h4", "", ctx.tr("js.settings.companion.group.sources.title")),
      ctx.el("span", "", ctx.tr("js.settings.companion.group.sources.sub"))));

    // Single calm trust notice
    var trust = ctx.el("div", "cs-trust-notice", ctx.tr("js.settings.companion.sources.trust_notice"));
    storeBlock.append(trust);

    // Inline add source bar with live origin preview
    var addBox = ctx.el("div", "cs-source-add-box");
    var addRow = ctx.el("form", "cs-source-add-row");
    var input = ctx.el("input", "inp mono");
    input.type = "url";
    input.value = state.sourceInput;
    input.placeholder = ctx.tr("js.settings.companion.sources.add_placeholder");
    input.disabled = !canEditSources;
    input.dataset.companionSourceInput = "1";
    input.setAttribute("aria-label", ctx.tr("js.settings.companion.sources.add"));

    var preview = ctx.el("span", "cs-source-preview");
    function updatePreview() {
      state.sourceInput = input.value;
      var parsed = parseHttpsOrigin(input.value);
      preview.textContent = parsed.ok ? ctx.tr("js.settings.companion.sources.preview", parsed.origin) : "";
    }
    input.addEventListener("input", updatePreview);
    updatePreview();

    var addBtn = ctx.button("cs-btn pri", ctx.tr("js.settings.companion.sources.add"));
    addBtn.type = "submit";
    addBtn.disabled = !canEditSources;
    addBtn.dataset.companionSourceAdd = "1";

    addRow.addEventListener("submit", async function (e) {
      e.preventDefault();
      if (!canEditSources || !sourcesEntry) return;
      var parsed = parseHttpsOrigin(input.value);
      if (!parsed.ok) {
        state.sourceFeedback = { kind: "err", text: ctx.tr("js.settings.companion.sources.invalid_url") };
        ctx.rerender();
        return;
      }
      if (customSources.includes(parsed.normalized)) {
        state.sourceFeedback = { kind: "err", text: ctx.tr("js.settings.companion.sources.duplicate") };
        ctx.rerender();
        return;
      }
      if (customSources.length >= MAX_CUSTOM_SOURCES) {
        state.sourceFeedback = { kind: "err", text: ctx.tr("js.settings.companion.sources.limit") };
        ctx.rerender();
        return;
      }
      var nextList = customSources.concat([parsed.normalized]).join(" ");
      state.sourceFeedback = null;
      var ok = await ctx.submitConfig(sourcesEntry, "set", nextList);
      if (ok) {
        state.sourceInput = "";
        ctx.rerender();
      }
    });

    addRow.append(input, addBtn);
    addBox.append(addRow, preview);
    if (state.sourceFeedback) {
      var sfb = ctx.el("div", "cs-feedback " + state.sourceFeedback.kind, state.sourceFeedback.text);
      sfb.setAttribute("role", "status");
      addBox.append(sfb);
    }
    storeBlock.append(addBox);

    // Sources list: Official first, then custom URLs
    var list = ctx.el("ul", "cs-source-list");
    list.dataset.companionSourceList = "1";
    list.append(renderSourceItem(ctx, "official", true, canEditSources, sourcesEntry, customSources));
    for (var url of customSources) {
      list.append(renderSourceItem(ctx, url, false, canEditSources, sourcesEntry, customSources));
    }
    storeBlock.append(list);
    body.append(storeBlock);

    // Sub-block 2: Direct .vrm file dropzone
    if (window.WsSettingsCompanionPacks && typeof window.WsSettingsCompanionPacks.renderVrmDropzone === "function") {
      var uploadBlock = ctx.el("div", "cs-sub-block");
      uploadBlock.append(ctx.append(ctx.el("div", "cs-sub-heading"),
        ctx.el("h4", "", ctx.tr("js.settings.companion.vrm.sub_heading"))));
      uploadBlock.append(window.WsSettingsCompanionPacks.renderVrmDropzone(ctx));
      body.append(uploadBlock);
    }

    group.append(body);
    return group;
  }

  function renderSourceItem(ctx, source, isOfficial, canEditSources, sourcesEntry, customSources) {
    var li = ctx.el("li", "cs-source-item");
    li.dataset.companionSourceItem = source;
    var entry = state.sourceListings.get(source);
    var expanded = !!(entry && entry.expanded);

    var head = ctx.el("div", "cs-source-head");
    var title = ctx.el("div", "cs-source-title");
    if (isOfficial) {
      title.append(
        ctx.el("strong", "", ctx.tr("js.settings.companion.sources.official_name")),
        ctx.el("span", "cs-pill official", ctx.tr("js.settings.companion.badge.official")));
    } else {
      title.append(ctx.el("span", "cs-source-url", source));
    }
    var info = ctx.append(ctx.el("div", "cs-source-info"), title);
    if (isOfficial) info.append(ctx.el("span", "cs-pack-meta", ctx.tr("js.settings.companion.sources.official_desc")));

    var actions = ctx.el("div", "cs-pack-actions");
    var browseLabel = entry && entry.loading
      ? ctx.tr("js.settings.companion.sources.fetching")
      : expanded
        ? ctx.tr("js.settings.companion.sources.refresh")
        : ctx.tr("js.settings.companion.sources.browse");
    var browseBtn = ctx.button("cs-btn sm " + (expanded ? "" : "soft-pri"), browseLabel, function () {
      fetchSource(ctx, source, true);
    });
    browseBtn.disabled = !!(entry && entry.loading);
    browseBtn.dataset.companionSourceFetch = source;
    actions.append(browseBtn);

    if (expanded) {
      var hideBtn = ctx.button("cs-btn sm ghost", ctx.tr("js.settings.companion.sources.hide"), function () {
        state.sourceListings.set(source, Object.assign({}, entry, { expanded: false }));
        ctx.rerender();
      });
      actions.append(hideBtn);
    }

    if (!isOfficial && canEditSources && sourcesEntry) {
      var rmLabel = ctx.tr("js.settings.companion.sources.remove");
      var rmBtn = ctx.button("cs-ibtn danger", "");
      rmBtn.append(ctx.svgIcon("i-trash"));
      rmBtn.title = rmLabel;
      rmBtn.setAttribute("aria-label", source + " " + rmLabel);
      rmBtn.disabled = !!state.sourceBusy;
      rmBtn.dataset.companionSourceRemove = source;
      attachHoldConfirm(ctx, rmBtn, {
        mode: "radial",
        onConfirm: function () { removeSource(ctx, source, sourcesEntry, customSources); }
      });
      actions.append(rmBtn);
    }

    head.append(info, actions);
    li.append(head);

    if (expanded && entry) {
      var cat = ctx.el("div", "cs-source-catalog");
      if (entry.loading && !entry.listing) {
        cat.append(ctx.el("span", "hint", ctx.tr("js.settings.companion.sources.fetching")));
      } else if (entry.error) {
        cat.append(ctx.el("div", "cs-feedback err", entry.error));
      }
      if (entry.listing) {
        var metaParts = [];
        if (entry.listing.name) metaParts.push(entry.listing.name);
        var owner = ownerLabel(entry.listing.owner);
        if (owner) metaParts.push(owner);
        if (entry.listing.commit) metaParts.push(ctx.tr("js.settings.companion.sources.commit", entry.listing.commit.slice(0, 10)));
        if (metaParts.length) {
          cat.append(ctx.el("div", "cs-catalog-meta", metaParts.join(" · ")));
        }
        var packs = entry.listing.packs || [];
        if (!packs.length) {
          cat.append(ctx.el("span", "hint", ctx.tr("js.settings.companion.sources.empty")));
        } else {
          var grid = ctx.el("div", "cs-catalog-grid");
          for (var item of packs) {
            grid.append(renderCatalogCard(ctx, source, item, entry.installingId === item.id, canEditSources));
          }
          cat.append(grid);
        }
      }
      li.append(cat);
    }

    return li;
  }

  async function removeSource(ctx, source, sourcesEntry, customSources) {
    if (state.sourceBusy) return;
    state.sourceBusy = source;
    state.sourceFeedback = null;
    ctx.rerender();
    try {
      var remaining = customSources.filter(function (s) { return s !== source; }).join(" ");
      var ok = await ctx.submitConfig(sourcesEntry, remaining ? "set" : "reset", remaining);
      if (ok === false) {
        state.sourceFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
        return;
      }
      state.sourceListings.delete(source);
    } catch (e) {
      state.sourceFeedback = { kind: "err", text: (e && e.message) || ctx.tr("js.settings.error.config_error") };
    } finally {
      state.sourceBusy = "";
      ctx.rerender();
    }
  }

  function renderCatalogCard(ctx, source, item, busy, canInstall) {
    var card = ctx.el("div", "cs-catalog-card");
    card.dataset.companionCatalogPack = item.id;
    var head = ctx.append(ctx.el("div", "cs-catalog-card-head"),
      ctx.el("strong", "", item.name || item.id));
    if (item.version) head.append(ctx.el("span", "cs-pill", "v" + item.version));

    card.append(head);
    card.append(ctx.el("span", "cs-catalog-card-meta", item.id));
    if (item.description) card.append(ctx.el("p", "cs-catalog-card-desc", item.description));
    if (item.error && item.error.message) {
      card.append(ctx.el("div", "cs-feedback err", item.error.message));
    }

    var foot = ctx.el("div", "cs-catalog-card-foot");
    var status = item.status || "available";
    if (status === "installed") {
      foot.append(ctx.el("span", "cs-pill ok", ctx.tr("js.settings.companion.sources.installed")));
    } else if (status === "manual") {
      foot.append(ctx.el("span", "cs-pill", ctx.tr("js.settings.companion.badge.local")));
    } else if (!item.error) {
      var isReplace = status === "replace" || status === "other";
      var labelKey = status === "update"
        ? "js.settings.companion.packs.update"
        : isReplace
          ? "js.settings.companion.sources.replace"
          : "js.settings.companion.sources.install";
      var btn = ctx.button(
        "cs-btn sm " + (isReplace ? "" : "pri"),
        busy ? ctx.tr("js.settings.companion.sources.installing") : ctx.tr(labelKey),
        function () { installFromSource(ctx, source, item.id); }
      );
      btn.disabled = busy || !canInstall;
      btn.dataset.companionSourceInstall = item.id;
      foot.append(btn);
    }
    card.append(foot);
    return card;
  }

  function renderAdvancedGroup(ctx) {
    if (ctx.filter !== "all") return null;
    if (ctx.searchTerm) {
      var hay = [
        ctx.tr("js.settings.companion.group.advanced.title"),
        ctx.tr("js.settings.companion.advanced.zip_title"),
        ctx.tr("js.settings.companion.advanced.docs_title"),
        "zip", "authoring", "schema", "bundle"
      ].join(" ").toLocaleLowerCase();
      if (!hay.includes(ctx.searchTerm)) return null;
    }

    var canManagePacks = ctx.scope === "global" && canEditKey(ctx, "dashboard.companion_pack");
    var group = ctx.el("section", "cs-group");
    group.dataset.companionGroup = "advanced";

    var trigger = ctx.button("cs-disclosure-trigger", "", function () {
      state.advancedOpen = !state.advancedOpen;
      ctx.rerender();
    });
    trigger.setAttribute("aria-expanded", String(state.advancedOpen));
    trigger.dataset.companionAdvancedToggle = "1";
    trigger.append(
      ctx.append(ctx.el("div", "cs-group-head-left"),
        ctx.svgIcon("i-gear"),
        ctx.el("h3", "", ctx.tr("js.settings.companion.group.advanced.title")),
        ctx.el("span", "cs-group-sub", ctx.tr("js.settings.companion.group.advanced.sub"))),
      ctx.el("span", "cs-disclosure-chev", "▾"));
    group.append(trigger);

    if (!state.advancedOpen) return group;

    var body = ctx.el("div", "cs-group-body");
    var advGrid = ctx.el("div", "cs-adv-grid");

    // Card 1: .zip bundle import (styled button, no raw file input)
    var zipCard = ctx.el("div", "cs-adv-card");
    zipCard.append(
      ctx.el("h4", "", ctx.tr("js.settings.companion.advanced.zip_title")),
      ctx.el("p", "", ctx.tr("js.settings.companion.advanced.zip_desc")));

    var zipInput = ctx.el("input", "cs-sr-only");
    zipInput.type = "file";
    zipInput.accept = ".zip,application/zip";
    zipInput.tabIndex = -1;
    zipInput.dataset.companionZipInput = "1";

    zipInput.addEventListener("change", async function () {
      var file = zipInput.files && zipInput.files[0];
      zipInput.value = "";
      if (!file || !canManagePacks) return;
      state.zipFile = file;
      state.zipValidating = true;
      state.zipListing = null;
      state.zipSelected = new Set();
      state.zipFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.advanced.zip_validating", file.name) };
      ctx.rerender();
      try {
        var res = await fetchJson("/api/companion/packs/validate?name=" + encodeURIComponent(file.name), {
          method: "POST",
          headers: { "Content-Type": "application/zip" },
          body: file
        });
        if (res.data && res.data.listing) {
          state.zipListing = res.data.listing;
          for (var p of (res.data.listing.packs || [])) {
            if (!p.error) state.zipSelected.add(p.id);
          }
          var errs = res.data.listing.errors || [];
          state.zipFeedback = errs.length ? { kind: "err", text: errs[0].message } : null;
        } else {
          state.zipFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
        }
      } catch (e) {
        state.zipFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
      } finally {
        state.zipValidating = false;
        ctx.rerender();
      }
    });

    var zipChoose = ctx.button("cs-btn sm soft-pri", ctx.tr("js.settings.companion.advanced.zip_choose"), function () {
      zipInput.click();
    });
    zipChoose.disabled = !canManagePacks || state.zipValidating || state.zipImporting;
    zipChoose.dataset.companionZipChoose = "1";
    zipCard.append(ctx.append(ctx.el("div", "cs-pack-actions"), zipChoose, zipInput));

    if (state.zipFeedback) {
      var zfb = ctx.el("div", "cs-feedback " + state.zipFeedback.kind, state.zipFeedback.text);
      zfb.setAttribute("role", state.zipFeedback.kind === "err" ? "alert" : "status");
      zipCard.append(zfb);
    }

    if (state.zipListing && Array.isArray(state.zipListing.packs) && state.zipListing.packs.length) {
      var preview = ctx.el("div", "cs-zip-preview");
      var zipMetaParts = [];
      if (state.zipListing.name) zipMetaParts.push(state.zipListing.name);
      if (state.zipListing.source) zipMetaParts.push(state.zipListing.source);
      if (zipMetaParts.length) {
        preview.append(ctx.el("div", "cs-catalog-meta", zipMetaParts.join(" · ")));
      }
      var zlist = ctx.el("ul", "cs-zip-list");
      for (var zp of state.zipListing.packs) {
        (function (packItem) {
          var row = ctx.el("li", "cs-zip-row");
          var chk = ctx.el("input");
          chk.type = "checkbox";
          chk.checked = state.zipSelected.has(packItem.id);
          chk.disabled = !!packItem.error || state.zipImporting;
          chk.addEventListener("change", function () {
            if (chk.checked) state.zipSelected.add(packItem.id);
            else state.zipSelected.delete(packItem.id);
            ctx.rerender();
          });
          var lbl = ctx.append(ctx.el("label", "cs-inline-check"), chk,
            ctx.el("span", "", (packItem.name || packItem.id) + " (" + packItem.id + ")"));
          row.append(lbl);
          if (packItem.error && packItem.error.message) {
            row.append(ctx.el("span", "cs-pill fail", packItem.error.message));
          }
          zlist.append(row);
        })(zp);
      }
      var importBtn = ctx.button("cs-btn sm pri",
        state.zipImporting
          ? ctx.tr("js.settings.companion.advanced.zip_importing")
          : ctx.tr("js.settings.companion.advanced.zip_import_selected", state.zipSelected.size),
        async function () {
          if (!state.zipFile || !state.zipSelected.size || state.zipImporting) return;
          state.zipImporting = true;
          ctx.rerender();
          try {
            var ids = Array.from(state.zipSelected);
            var qs = "name=" + encodeURIComponent(state.zipFile.name) +
              ids.map(function (id) { return "&id=" + encodeURIComponent(id); }).join("");
            var res = await fetchJson("/api/companion/packs/import?" + qs, {
              method: "POST",
              headers: { "Content-Type": "application/zip" },
              body: state.zipFile
            });
            if (res.ok && res.data) {
              if (res.data.catalog && Array.isArray(res.data.catalog.packs)) {
                state.catalog = res.data.catalog;
              } else {
                var freshCat = await fetchJson("/api/companion/packs");
                if (freshCat.ok && freshCat.data && Array.isArray(freshCat.data.packs)) state.catalog = freshCat.data;
              }
              var listingPacks = (res.data.listing && res.data.listing.packs) || [];
              var failedPacks = listingPacks.filter(function (p) { return p.error && p.error.message; });
              var writtenCount = listingPacks.filter(function (p) { return p.installed; }).length;
              state.zipListing = null;
              state.zipFile = null;
              state.zipSelected = new Set();
              if (failedPacks.length) {
                var errDetail = failedPacks.map(function (p) { return p.id + ": " + p.error.message; }).join("; ");
                state.zipFeedback = { kind: "err", text: writtenCount + "/" + ids.length + " — " + errDetail };
              } else {
                state.zipFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.advanced.zip_imported", writtenCount || ids.length) };
              }
              ctx.notifyPacksChanged();
            } else {
              state.zipFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
            }
          } catch (e) {
            state.zipFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
          } finally {
            state.zipImporting = false;
            ctx.rerender();
          }
        });
      importBtn.disabled = !state.zipSelected.size || state.zipImporting;
      importBtn.dataset.companionZipImport = "1";
      preview.append(zlist, ctx.append(ctx.el("div", "cs-pack-actions"), importBtn));
      zipCard.append(preview);
    }

    // Card 2: Authoring docs & schema links
    var docsCard = ctx.el("div", "cs-adv-card");
    docsCard.append(
      ctx.el("h4", "", ctx.tr("js.settings.companion.advanced.docs_title")),
      ctx.el("p", "", ctx.tr("js.settings.companion.advanced.docs_desc")));
    var links = ctx.el("div", "cs-doc-links");
    for (var doc of AUTHORING_DOCS) {
      var a = ctx.el("a", "cs-doc-link");
      a.href = doc.href;
      a.target = "_blank";
      a.rel = "noopener noreferrer";
      a.append(ctx.svgIcon("i-repo"), ctx.el("span", "", ctx.tr(doc.key)));
      links.append(a);
    }
    docsCard.append(links);

    advGrid.append(zipCard, docsCard);
    body.append(advGrid);
    group.append(body);
    return group;
  }

  window.WsSettingsCompanionSources = {
    fetchSource: fetchSource,
    installFromSource: installFromSource,
    renderSourcesGroup: renderSourcesGroup,
    renderAdvancedGroup: renderAdvancedGroup
  };
})();
