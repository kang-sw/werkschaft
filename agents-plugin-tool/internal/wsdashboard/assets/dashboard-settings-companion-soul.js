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
  var attachHoldConfirm = S.attachHoldConfirm;

  var MEMORY_KEYS = [
    "dashboard.companion_soul",
    "dashboard.companion_soul_dir"
  ];

  function loadSoulState(soulKey, rerender, force, onAttentionChange) {
    if (!force && state.memoryKey === soulKey && (state.soulData || state.soulLoading || state.soulError)) return;
    if (state.memoryKey !== soulKey) {
      state.pendingItems = null;
      state.pendingFailed = false;
    }
    state.memoryKey = soulKey;
    state.soulLoading = true;
    state.soulError = "";
    fetchJson("/api/companion/soul").then(function (res) {
      state.soulLoading = false;
      if (res.ok && res.data) {
        state.soulData = res.data;
        if (typeof onAttentionChange === "function") onAttentionChange();
        if (!state.personaDirty || force) {
          state.personaDraft = res.data.persona || "";
          state.personaDirty = false;
        }
        if (!state.profileDirty || force) {
          state.profileDraft = res.data.profile || "";
          state.profileDirty = false;
        }
        if (state.memoryTab === "approvals" && state.pendingItems === null && window.WsSettingsCompanionMemoryQueue) {
          window.WsSettingsCompanionMemoryQueue.loadPendingItems(rerender, true, onAttentionChange);
        }
      } else {
        state.soulError = extractErrorMessage(res, "load_failed");
      }
      rerender();
    }).catch(function () {
      state.soulLoading = false;
      state.soulError = "load_failed";
      rerender();
    });
  }

  function renderMemoryGroup(ctx) {
    if (!groupMatchesFilter(ctx, MEMORY_KEYS, [
      ctx.tr("js.settings.companion.group.memory.title"),
      ctx.tr("js.settings.companion.group.memory.sub"),
      "soul", "memory", "persona", "profile", "episodes", "approval", "scrubber", "zip"
    ])) return null;

    var activeSoulVal = String(effectiveValue(ctx, "dashboard.companion_soul") || "");
    var activeDirVal = String(effectiveValue(ctx, "dashboard.companion_soul_dir") || "");
    var soulKey = activeSoulVal + "\n" + activeDirVal;
    loadSoulState(soulKey, ctx.rerender, false, ctx.onAttentionChange);

    var canManageMemory = ctx.scope === "global" && canEditKey(ctx, "dashboard.companion_soul");
    var pendingCount = state.pendingItems !== null
      ? state.pendingItems.length
      : (state.soulData && typeof state.soulData.pendingCount === "number" ? state.soulData.pendingCount : 0);

    // The Soul serves the Brain, which runs at the messenger and avatar levels.
    var rightPill = ctx.el("span", "cs-group-head-right");
    if (typeof S.levelOf === "function" && S.levelOf(ctx) !== "off") {
      var livePill = ctx.el("span", "cs-pill ok", ctx.tr("js.settings.companion.brain.pill_on"));
      livePill.dataset.companionSoulLive = "1";
      rightPill.append(livePill);
    }
    if (pendingCount > 0) {
      var pendingPill = ctx.el("span", "cs-pill warn", ctx.tr("js.settings.companion.memory.pending_badge", pendingCount));
      pendingPill.dataset.companionMemoryPendingBadge = String(pendingCount);
      rightPill.append(pendingPill);
    }
    if (!rightPill.children.length) rightPill = null;

    var group = makeGroup(ctx, "memory", "i-repo",
      "js.settings.companion.group.memory.title",
      "js.settings.companion.group.memory.sub",
      rightPill);

    // Render only dashboard.companion_soul at top; companion_soul_dir lives exclusively in Sync & Backup tab.
    var soulEntry = ctx.byKey.get("dashboard.companion_soul");
    var soulSpec = ctx.specFor("dashboard.companion_soul");
    if (soulEntry && soulSpec && ctx.matches(soulEntry, soulSpec)) {
      var rowsWrap = ctx.el("div", "cs-core-rows");
      rowsWrap.append(ctx.renderRow(soulEntry, soulSpec));
      group.append(rowsWrap);
    }

    var body = ctx.el("div", "cs-group-body cs-memory-body");

    if (!canManageMemory) {
      body.append(ctx.el("div", "cs-trust-notice", ctx.tr("js.settings.companion.memory.readonly")));
    }

    var memQueue = window.WsSettingsCompanionMemoryQueue;

    // Segmented tab bar (borderless Material tonal pills)
    var tabBar = ctx.el("div", "cs-mem-tabs");
    tabBar.setAttribute("role", "tablist");
    var tabs = [
      { id: "soul", label: ctx.tr("js.settings.companion.memory.tab.soul") },
      { id: "approvals", label: ctx.tr("js.settings.companion.memory.tab.approvals"), badge: pendingCount },
      { id: "episodes", label: ctx.tr("js.settings.companion.memory.tab.episodes") },
      { id: "sync", label: ctx.tr("js.settings.companion.memory.tab.sync") }
    ];
    for (var tab of tabs) {
      (function (t) {
        var btn = ctx.button("cs-mem-tab" + (state.memoryTab === t.id ? " active" : ""), "", function () {
          state.memoryTab = t.id;
          if (t.id === "approvals" && memQueue) memQueue.loadPendingItems(ctx.rerender, true, ctx.onAttentionChange);
          if (t.id === "episodes" && memQueue) memQueue.loadEpisodes(ctx.rerender, true);
          ctx.rerender();
        });
        btn.append(ctx.el("span", "", t.label));
        if (t.badge > 0) btn.append(ctx.el("span", "cs-mem-badge", String(t.badge)));
        btn.setAttribute("role", "tab");
        btn.setAttribute("aria-selected", String(state.memoryTab === t.id));
        btn.dataset.companionMemoryTab = t.id;
        tabBar.append(btn);
      })(tab);
    }
    var refreshBtn = ctx.button("cs-btn sm cs-mem-refresh", ctx.tr("js.settings.companion.memory.refresh"), function () {
      state.memoryFeedback = null;
      state.syncFeedback = null;
      loadSoulState(soulKey, ctx.rerender, true, ctx.onAttentionChange);
      if (state.memoryTab === "approvals" && memQueue) memQueue.loadPendingItems(ctx.rerender, true, ctx.onAttentionChange);
      if (state.memoryTab === "episodes" && memQueue) memQueue.loadEpisodes(ctx.rerender, true);
      ctx.rerender();
    });
    refreshBtn.dataset.companionMemoryRefresh = "1";
    var tabHeader = ctx.append(ctx.el("div", "cs-mem-bar"), tabBar, refreshBtn);
    body.append(tabHeader);

    if (state.memoryFeedback) {
      var mfb = ctx.el("div", "cs-feedback " + state.memoryFeedback.kind, state.memoryFeedback.text);
      mfb.setAttribute("role", state.memoryFeedback.kind === "err" ? "alert" : "status");
      mfb.dataset.companionMemoryFeedback = state.memoryFeedback.kind;
      body.append(mfb);
    }

    if (state.soulLoading && !state.soulData) {
      body.append(ctx.el("div", "cs-mem-empty", ctx.tr("js.settings.companion.memory.loading")));
      group.append(body);
      return group;
    }
    if (state.soulError && !state.soulData) {
      body.append(ctx.el("div", "cs-feedback err", ctx.tr("js.settings.companion.memory.load_failed")));
      group.append(body);
      return group;
    }

    if (state.memoryTab === "soul") {
      body.append(renderMemorySoulTab(ctx, canManageMemory, soulKey));
    } else if (state.memoryTab === "approvals" && memQueue) {
      memQueue.loadPendingItems(ctx.rerender, false, ctx.onAttentionChange);
      body.append(memQueue.renderMemoryApprovalsTab(ctx, canManageMemory, soulKey));
    } else if (state.memoryTab === "episodes" && memQueue) {
      memQueue.loadEpisodes(ctx.rerender, false);
      body.append(memQueue.renderMemoryEpisodesTab(ctx, canManageMemory));
    } else if (state.memoryTab === "sync") {
      body.append(renderMemorySyncTab(ctx, canManageMemory, soulKey));
    }

    group.append(body);
    return group;
  }

  // presetLabel picks a preset label for the dashboard locale from a
  // {locale: text} map (exact, case-insensitive, Chinese script, then base
  // language), falling back to the English text.
  function presetLabel(byLang, fallback) {
    if (!byLang || typeof byLang !== "object") return fallback || "";
    var root = document.documentElement || {};
    var lang = String(root.lang || (root.dataset && root.dataset.lang) || "en").replace(/_/g, "-");
    var lower = lang.toLowerCase();
    var keys = Object.keys(byLang);
    var find = function (pred) {
      for (var i = 0; i < keys.length; i++) {
        if (pred(keys[i].toLowerCase()) && byLang[keys[i]]) return byLang[keys[i]];
      }
      return "";
    };
    var hit = find(function (k) { return k === lower; });
    if (!hit && /^(zh|yue)\b/.test(lower)) {
      var hant = lower.indexOf("yue") === 0 || /-(hant|tw|hk|mo)\b/.test(lower);
      hit = find(function (k) { return k === (hant ? "zh-hant" : "zh-hans"); });
    }
    if (!hit) {
      var base = lower.split("-")[0];
      hit = find(function (k) { return k.split("-")[0] === base; });
    }
    return hit || fallback || "";
  }

  // renderPersonaPresets renders the embedded official persona presets as
  // one-click picks. Picking one replaces a custom persona.md, so while the
  // persona is customized each pick needs the shared hold-to-confirm.
  function renderPersonaPresets(ctx, canManageMemory, soulKey, personaSource) {
    var presets = (state.soulData && Array.isArray(state.soulData.presets)) ? state.soulData.presets : [];
    if (!presets.length) return null;
    var activeId = String((state.soulData && state.soulData.activePresetId) || presets[0].id || "");
    var custom = personaSource === "user";
    // A pack persona is in effect: no preset is the one speaking.
    var packOwned = personaSource === "pack";
    var row = ctx.el("div", "cs-mem-presets");
    row.dataset.companionPersonaPresets = "1";
    row.append(ctx.el("span", "cs-mem-presets-title", ctx.tr("js.settings.companion.memory.persona_presets_title")));
    var list = ctx.el("div", "cs-mem-preset-list");
    presets.forEach(function (p) {
      if (!p || !p.id) return;
      var title = presetLabel(p.titleByLang, p.title || p.name || p.id);
      var summary = presetLabel(p.summaryByLang, p.summary || "");
      var active = !custom && !packOwned && p.id === activeId;
      var btn = ctx.button("cs-btn sm cs-mem-preset" + (active ? " active" : ""), "");
      btn.textContent = "";
      btn.append(ctx.el("span", "cs-mem-preset-title", title));
      if (summary) btn.append(ctx.el("span", "cs-mem-preset-sub", summary));
      btn.dataset.companionPersonaPreset = p.id;
      btn.setAttribute("aria-pressed", active ? "true" : "false");
      var pick = async function () {
        if (!canManageMemory || state.soulSavingDoc || active) return;
        state.soulSavingDoc = "persona.md:preset";
        state.memoryFeedback = null;
        ctx.rerender();
        try {
          var res = await fetchJson("/api/companion/soul", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              action: "preset",
              soulId: (state.soulData && state.soulData.soulId) || "",
              presetId: p.id
            })
          });
          if (res.ok) {
            state.personaDirty = false;
            state.memoryFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.memory.persona_preset_done", title) };
            loadSoulState(soulKey, ctx.rerender, true, ctx.onAttentionChange);
          } else {
            state.memoryFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
          }
        } catch (e) {
          state.memoryFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
        } finally {
          state.soulSavingDoc = "";
          ctx.rerender();
        }
      };
      if (custom) {
        if (summary) btn.title = summary;
        attachHoldConfirm(ctx, btn, { mode: "bar", onConfirm: pick });
      } else {
        if (summary) btn.title = summary;
        btn.addEventListener("click", pick);
      }
      btn.disabled = !canManageMemory || !!state.soulSavingDoc;
      list.append(btn);
    });
    row.append(list);
    if (custom) {
      row.append(ctx.el("p", "cs-mem-hint cs-mem-preset-warn", ctx.tr("js.settings.companion.memory.persona_preset_replaces_custom")));
    }
    return row;
  }

  // PERSONA_LAUNCH_BUDGET_BYTES mirrors CompanionLaunchSheetBudgetBytes: the
  // Brain launch prompt embeds at most this many UTF-8 bytes of the sheet.
  var PERSONA_LAUNCH_BUDGET_BYTES = 8192;

  // utf8ByteLength counts s as UTF-8 bytes (the server's budget unit), with a
  // manual fallback where TextEncoder is unavailable.
  function utf8ByteLength(s) {
    s = String(s == null ? "" : s);
    if (typeof TextEncoder === "function") return new TextEncoder().encode(s).length;
    var n = 0;
    for (var i = 0; i < s.length; i++) {
      var c = s.charCodeAt(i);
      if (c < 0x80) n += 1;
      else if (c < 0x800) n += 2;
      else if (c >= 0xd800 && c <= 0xdbff && i + 1 < s.length) {
        // Only a real pair is 4 bytes; a lone high surrogate encodes as
        // U+FFFD (3 bytes) and the next unit is counted on its own.
        var next = s.charCodeAt(i + 1);
        if (next >= 0xdc00 && next <= 0xdfff) { n += 4; i++; }
        else n += 3;
      }
      else n += 3;
    }
    return n;
  }

  function personaBudgetBytes() {
    var b = state.soulData && Number(state.soulData.launchSheetBudgetBytes);
    return b > 0 ? b : PERSONA_LAUNCH_BUDGET_BYTES;
  }

  // personaSheetBytes estimates the launch-prompt size of the editor value.
  // The server measures the stored persona as embedded (parsed, quoted,
  // comment-neutralized); an edit shifts that by its raw byte delta, so the
  // meter starts exact and tracks typing. Without a server measurement it
  // falls back to the raw byte count.
  function personaSheetBytes(data, value) {
    var raw = utf8ByteLength(value);
    var sheet = data && Number(data.launchSheetBytes);
    if (!(sheet >= 0) || !data || typeof data.persona !== "string") return raw;
    return Math.max(0, sheet + raw - utf8ByteLength(data.persona));
  }

  // renderPersonaByteMeter returns the persona.md byte meter, its non-blocking
  // over-budget warning, and an update(value) that refreshes both in place.
  function renderPersonaByteMeter(ctx) {
    var meter = ctx.el("div", "cs-mem-bytes mono");
    meter.dataset.companionPersonaBytes = "1";
    meter.setAttribute("aria-live", "polite");
    var warn = ctx.el("p", "cs-mem-bytes-warn");
    warn.dataset.companionPersonaBytesWarn = "1";
    var update = function (value) {
      var budget = personaBudgetBytes();
      var n = personaSheetBytes(state.soulData, value);
      var over = n > budget;
      meter.textContent = ctx.tr("js.settings.companion.memory.persona_bytes",
        n.toLocaleString(), budget.toLocaleString());
      meter.classList.toggle("over", over);
      meter.dataset.bytes = String(n);
      warn.textContent = over ? ctx.tr("js.settings.companion.memory.persona_bytes_over", budget.toLocaleString()) : "";
      warn.hidden = !over;
    };
    return { meter: meter, warn: warn, update: update };
  }

  function renderMemorySoulTab(ctx, canManageMemory, soulKey) {
    var wrap = ctx.el("div", "cs-mem-pane");
    wrap.dataset.companionMemoryPane = "soul";

    var editorsGrid = ctx.el("div", "cs-mem-doc-grid");
    var docs = [
      {
        target: "persona.md",
        titleKey: "js.settings.companion.memory.persona_title",
        hintKey: "js.settings.companion.memory.persona_hint",
        getValue: function () { return state.personaDraft; },
        setValue: function (v) { state.personaDraft = v; state.personaDirty = true; }
      },
      {
        target: "profile.md",
        titleKey: "js.settings.companion.memory.profile_title",
        hintKey: "js.settings.companion.memory.profile_hint",
        getValue: function () { return state.profileDraft; },
        setValue: function (v) { state.profileDraft = v; state.profileDirty = true; }
      }
    ];

    for (var doc of docs) {
      (function (d) {
        var card = ctx.el("div", "cs-mem-card");
        var head = ctx.el("div", "cs-mem-card-head");
        head.append(ctx.el("h4", "mono", ctx.tr(d.titleKey)));
        var isPersona = d.target === "persona.md";
        var personaSource = isPersona && state.soulData ? String(state.soulData.personaSource || "") : "";
        var personaInherited = isPersona && !!(state.soulData && state.soulData.personaInherited);
        var personaSourceKey = {
          official: "js.settings.companion.memory.persona_source_official",
          preset: "js.settings.companion.memory.persona_source_preset",
          pack: "js.settings.companion.memory.persona_source_pack",
          user: "js.settings.companion.memory.persona_source_user"
        }[personaSource];
        if (personaSourceKey) {
          var sourcePill = ctx.el("span", "cs-pill cs-mem-persona-source" + (personaInherited ? "" : " ok"),
            ctx.tr(personaSourceKey));
          sourcePill.dataset.companionPersonaSource = personaSource;
          head.append(sourcePill);
        }
        // Reset to default drops both a custom persona.md and a picked preset.
        if (isPersona && (personaSource === "user" || personaSource === "preset")) {
          var resetLabel = ctx.tr("js.settings.companion.memory.persona_reset");
          var resetBtn = ctx.button("cs-btn sm ghost cs-mem-reset",
            state.soulSavingDoc === "persona.md:reset"
              ? ctx.tr("js.settings.companion.memory.saving")
              : resetLabel);
          var doReset = async function () {
            if (!canManageMemory || state.soulSavingDoc) return;
            state.soulSavingDoc = "persona.md:reset";
            state.memoryFeedback = null;
            ctx.rerender();
            try {
              var res = await fetchJson("/api/companion/soul", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({
                  action: "reset",
                  soulId: (state.soulData && state.soulData.soulId) || "",
                  target: "persona.md"
                })
              });
              if (res.ok) {
                state.personaDirty = false;
                state.memoryFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.memory.persona_reset_done") };
                loadSoulState(soulKey, ctx.rerender, true, ctx.onAttentionChange);
              } else {
                state.memoryFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
              }
            } catch (e) {
              state.memoryFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
            } finally {
              state.soulSavingDoc = "";
              ctx.rerender();
            }
          };
          resetBtn.title = resetLabel;
          attachHoldConfirm(ctx, resetBtn, { mode: "bar", onConfirm: doReset });
          resetBtn.disabled = !canManageMemory || !!state.soulSavingDoc;
          resetBtn.dataset.companionPersonaReset = "1";
          head.append(resetBtn);
        }
        var saveBtn = ctx.button("cs-btn sm pri",
          state.soulSavingDoc === d.target
            ? ctx.tr("js.settings.companion.memory.saving")
            : ctx.tr("js.settings.companion.memory.save_doc"),
          async function () {
            if (!canManageMemory || state.soulSavingDoc) return;
            state.soulSavingDoc = d.target;
            state.memoryFeedback = null;
            ctx.rerender();
            try {
              var res = await fetchJson("/api/companion/soul", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({
                  soulId: (state.soulData && state.soulData.soulId) || "",
                  target: d.target,
                  content: d.getValue()
                })
              });
              if (res.ok && res.data) {
                if (res.data.status === "held_pending") {
                  state.memoryFeedback = { kind: "warn", text: ctx.tr("js.settings.companion.memory.held_notice") };
                  if (window.WsSettingsCompanionMemoryQueue) {
                    window.WsSettingsCompanionMemoryQueue.loadPendingItems(ctx.rerender, true, ctx.onAttentionChange);
                  }
                } else {
                  if (d.target === "persona.md") state.personaDirty = false;
                  else state.profileDirty = false;
                  state.memoryFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.memory.saved", d.target) };
                  loadSoulState(soulKey, ctx.rerender, true, ctx.onAttentionChange);
                }
              } else {
                state.memoryFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
              }
            } catch (e) {
              state.memoryFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
            } finally {
              state.soulSavingDoc = "";
              ctx.rerender();
            }
          });
        // An untouched inherited persona is not saved: saving would pin the
        // live default into a user-owned persona.md.
        saveBtn.disabled = !canManageMemory || !!state.soulSavingDoc || (personaInherited && !state.personaDirty);
        saveBtn.dataset.companionSoulSave = d.target;
        head.append(saveBtn);

        var ta = ctx.el("textarea", "cs-mem-textarea mono");
        ta.rows = 6;
        ta.value = d.getValue();
        ta.disabled = !canManageMemory;
        ta.dataset.companionSoulEditor = d.target;
        // The byte meter updates on input; load, preset pick, and reset all
        // rerender, which seeds it from the current value. Over budget only
        // warns: saving stays allowed up to the server's doc cap.
        var bytes = isPersona ? renderPersonaByteMeter(ctx) : null;
        ta.addEventListener("input", function () {
          d.setValue(ta.value);
          if (bytes) bytes.update(ta.value);
          if (personaInherited) saveBtn.disabled = !canManageMemory || !!state.soulSavingDoc;
        });

        card.append(head, ctx.el("p", "cs-mem-hint", ctx.tr(d.hintKey)));
        if (isPersona) {
          var presetRow = renderPersonaPresets(ctx, canManageMemory, soulKey, personaSource);
          if (presetRow) card.append(presetRow);
        }
        card.append(ta);
        if (bytes) {
          bytes.update(ta.value);
          card.append(bytes.meter, bytes.warn);
        }
        editorsGrid.append(card);
      })(doc);
    }
    wrap.append(editorsGrid);

    // Recent Soul shards panel
    var shardCard = ctx.el("div", "cs-mem-card");
    var recent = (state.soulData && Array.isArray(state.soulData.recentEntries)) ? state.soulData.recentEntries : [];
    var totalEntries = (state.soulData && state.soulData.totalEntries) || recent.length;
    var shardCount = (state.soulData && state.soulData.shardCount) || 0;
    var shardHead = ctx.append(ctx.el("div", "cs-mem-card-head"),
      ctx.el("h4", "", ctx.tr("js.settings.companion.memory.shards_title")),
      ctx.el("span", "cs-group-sub", ctx.tr("js.settings.companion.memory.shards_meta", totalEntries, shardCount)));
    shardCard.append(shardHead);

    if (!recent.length) {
      shardCard.append(ctx.el("div", "cs-mem-empty", ctx.tr("js.settings.companion.memory.shards_empty")));
    } else {
      var list = ctx.el("ul", "cs-mem-list");
      list.dataset.companionSoulShards = "1";
      for (var item of recent) {
        var li = ctx.el("li", "cs-mem-item");
        var meta = ctx.el("div", "cs-mem-item-meta");
        if (item.kind) meta.append(ctx.el("span", "cs-pill", item.kind));
        if (item.machine_id) meta.append(ctx.el("span", "cs-mem-tag mono", item.machine_id));
        if (item.ts) meta.append(ctx.el("span", "cs-mem-time mono", item.ts));
        li.append(meta, ctx.el("div", "cs-mem-item-body", item.content || ""));
        list.append(li);
      }
      shardCard.append(list);
    }
    wrap.append(shardCard);
    return wrap;
  }

  function renderMemorySyncTab(ctx, canManageMemory, soulKey) {
    var wrap = ctx.el("div", "cs-mem-pane");
    wrap.dataset.companionMemoryPane = "sync";

    var dirEntry = ctx.byKey.get("dashboard.companion_soul_dir");
    var dirSpec = ctx.specFor("dashboard.companion_soul_dir");
    if (dirEntry && dirSpec) {
      var dirCard = ctx.el("div", "cs-mem-card cs-sync-dir-card");
      dirCard.append(ctx.renderRow(dirEntry, dirSpec));
      wrap.append(dirCard);
    }

    var infoCard = ctx.el("div", "cs-mem-card");
    var dirVal = (state.soulData && (state.soulData.soulDir || state.soulData.defaultSoulDir)) || "~/.ws/companion-soul";
    var machineVal = (state.soulData && state.soulData.machineId) || "—";
    var kv = ctx.el("div", "cs-mem-kv");
    kv.append(
      ctx.append(ctx.el("div", "cs-mem-kv-row"),
        ctx.el("span", "cs-group-sub", ctx.tr("js.settings.companion.memory.sync_dir_label")),
        ctx.el("code", "mono", dirVal)),
      ctx.append(ctx.el("div", "cs-mem-kv-row"),
        ctx.el("span", "cs-group-sub", ctx.tr("js.settings.companion.memory.sync_machine_label")),
        ctx.el("code", "mono", machineVal)));
    infoCard.append(kv, ctx.el("p", "cs-mem-hint", ctx.tr("js.settings.companion.memory.sync_note")));
    wrap.append(infoCard);

    var actionCard = ctx.el("div", "cs-mem-card");
    var actions = ctx.el("div", "cs-pack-actions");

    var exportBtn = ctx.button("cs-btn sm soft-pri",
      state.soulExporting
        ? ctx.tr("js.settings.companion.memory.exporting")
        : ctx.tr("js.settings.companion.memory.export_zip"),
      async function () {
        if (!canManageMemory || state.soulExporting) return;
        state.soulExporting = true;
        state.syncFeedback = null;
        ctx.rerender();
        try {
          var soulId = (state.soulData && state.soulData.soulId) || "default";
          var resp = await fetch("/api/companion/soul/export?soul=" + encodeURIComponent(soulId), {
            method: "POST",
            credentials: "same-origin",
            cache: "no-store"
          });
          if (!resp.ok) {
            var errData = null;
            try { errData = await resp.json(); } catch (e) { /* ignore */ }
            state.syncFeedback = { kind: "err", text: extractErrorMessage({ data: errData }, ctx.tr("js.settings.error.config_error")) };
          } else {
            var blob = await resp.blob();
            var filename = "companion-soul-" + soulId + ".zip";
            var url = URL.createObjectURL(blob);
            var a = document.createElement("a");
            a.href = url;
            a.download = filename;
            document.body.appendChild(a);
            a.click();
            a.remove();
            setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
            state.syncFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.memory.exported", filename) };
          }
        } catch (e) {
          state.syncFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
        } finally {
          state.soulExporting = false;
          ctx.rerender();
        }
      });
    exportBtn.disabled = !canManageMemory || state.soulExporting;
    exportBtn.dataset.companionSoulExport = "1";

    var importInput = ctx.el("input", "cs-sr-only");
    importInput.type = "file";
    importInput.accept = ".zip,application/zip";
    importInput.tabIndex = -1;
    importInput.dataset.companionSoulImportInput = "1";
    importInput.addEventListener("change", async function () {
      var file = importInput.files && importInput.files[0];
      importInput.value = "";
      if (!file || !canManageMemory || state.soulImporting) return;
      state.soulImporting = true;
      state.syncFeedback = null;
      ctx.rerender();
      try {
        var soulId = (state.soulData && state.soulData.soulId) || "";
        var qs = "overwrite=" + (state.soulImportOverwrite ? "1" : "0") +
          (soulId ? "&soul=" + encodeURIComponent(soulId) : "");
        var res = await fetchJson("/api/companion/soul/import?" + qs, {
          method: "POST",
          headers: { "Content-Type": "application/zip" },
          body: file
        });
        if (res.ok && res.data) {
          state.syncFeedback = {
            kind: "ok",
            text: ctx.tr("js.settings.companion.memory.imported", res.data.soulId || "default", res.data.mergedEntries || 0)
          };
          loadSoulState(soulKey, ctx.rerender, true, ctx.onAttentionChange);
        } else {
          state.syncFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
        }
      } catch (e) {
        state.syncFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
      } finally {
        state.soulImporting = false;
        ctx.rerender();
      }
    });

    var importBtn = ctx.button("cs-btn sm pri",
      state.soulImporting
        ? ctx.tr("js.settings.companion.memory.importing")
        : ctx.tr("js.settings.companion.memory.import_zip"),
      function () { importInput.click(); });
    importBtn.disabled = !canManageMemory || state.soulImporting;
    importBtn.dataset.companionSoulImport = "1";

    var owChk = ctx.el("input");
    owChk.type = "checkbox";
    owChk.checked = state.soulImportOverwrite;
    owChk.disabled = !canManageMemory || state.soulImporting;
    owChk.addEventListener("change", function () { state.soulImportOverwrite = owChk.checked; });
    var owLabel = ctx.append(ctx.el("label", "cs-inline-check"), owChk,
      ctx.el("span", "", ctx.tr("js.settings.companion.memory.import_overwrite")));

    actions.append(exportBtn, importBtn, importInput);
    actionCard.append(actions, owLabel);

    if (state.syncFeedback) {
      var sfb = ctx.el("div", "cs-feedback " + state.syncFeedback.kind, state.syncFeedback.text);
      sfb.setAttribute("role", state.syncFeedback.kind === "err" ? "alert" : "status");
      actionCard.append(sfb);
    }

    wrap.append(actionCard);
    return wrap;
  }

  window.WsSettingsCompanionSoul = {
    loadSoulState: loadSoulState,
    renderMemoryGroup: renderMemoryGroup,
    renderPersonaByteMeter: renderPersonaByteMeter,
    utf8ByteLength: utf8ByteLength,
    personaSheetBytes: personaSheetBytes,
    PERSONA_LAUNCH_BUDGET_BYTES: PERSONA_LAUNCH_BUDGET_BYTES
  };
})();
