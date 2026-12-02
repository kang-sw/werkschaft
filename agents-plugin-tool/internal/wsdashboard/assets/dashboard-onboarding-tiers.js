// --- Home onboarding Step 1: inline 4-tier & effort mapping drawer --------
// Option A drawer mounted inside Step 1 Harnesses: lets users inspect and
// customize global agents.tier defaults (small, medium, large, xlarge) per
// harness using the already-loaded /api/config/snapshot?scope=global and
// /support/choices responses, saving via /api/config/set and resetting rows
// via /api/config/reset.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var TIERS = ["small", "medium", "large", "xlarge"];
  var TIER_KEY = "agents.tier";
  var TIER_META = {
    small: { tag: "js.onboarding.tiers.small.tag", desc: "js.onboarding.tiers.small.desc" },
    medium: { tag: "js.onboarding.tiers.medium.tag", desc: "js.onboarding.tiers.medium.desc" },
    large: { tag: "js.onboarding.tiers.large.tag", desc: "js.onboarding.tiers.large.desc" },
    xlarge: { tag: "js.onboarding.tiers.xlarge.tag", desc: "js.onboarding.tiers.xlarge.desc" }
  };
  var HARNESS_NAME = {
    claude: "js.onboarding.harness.name.claude",
    codex: "js.onboarding.harness.name.codex",
    agy: "js.onboarding.harness.name.agy"
  };

  function arr(v) { return Array.isArray(v) ? v : []; }
  function clone(v) {
    if (!v || typeof v !== "object") return {};
    var out = {};
    Object.keys(v).forEach(function (k) { out[k] = v[k]; });
    return out;
  }

  function findTierEntry(snapshot, harnessId, tier) {
    var list = arr(snapshot && snapshot.entries);
    for (var i = 0; i < list.length; i++) {
      var e = list[i];
      if (!e || e.key !== TIER_KEY || !e.selectors) continue;
      if (e.selectors.harness === harnessId && e.selectors.tier === tier) return e;
    }
    return null;
  }

  function hasGlobalOverride(entry) {
    if (!entry) return false;
    if (entry.source_scope === "global") return true;
    var layers = arr(entry.layers);
    for (var i = 0; i < layers.length; i++) {
      if (layers[i] && layers[i].scope === "global" && layers[i].selected !== undefined) return true;
    }
    return false;
  }

  function findHarnessChoice(choices, harnessId) {
    var sources = [arr(choices && choices.harnesses), arr(choices && choices.pickers)];
    for (var s = 0; s < sources.length; s++) {
      for (var i = 0; i < sources[s].length; i++) {
        var h = sources[s][i];
        if (h && h.harness === harnessId) return h;
      }
    }
    return null;
  }

  function rowFromEntry(harnessId, tier, entry) {
    var rawVal = entry && entry.value && typeof entry.value === "object" ? entry.value : null;
    var rawDef = entry && entry.default && typeof entry.default === "object" ? entry.default : null;
    var backend = (rawVal && rawVal.backend) || (rawDef && rawDef.backend) || harnessId;
    var model = rawVal && typeof rawVal.model === "string" ? rawVal.model : (rawDef && typeof rawDef.model === "string" ? rawDef.model : "");
    var effort = rawVal && typeof rawVal.effort === "string" ? rawVal.effort : (rawDef && typeof rawDef.effort === "string" ? rawDef.effort : "");
    var provider = (rawVal && typeof rawVal.provider === "string" ? rawVal.provider : (rawDef && typeof rawDef.provider === "string" ? rawDef.provider : "")) || "";
    var defModel = rawDef && typeof rawDef.model === "string" ? rawDef.model : "";
    var defEffort = rawDef && typeof rawDef.effort === "string" ? rawDef.effort : "";
    return {
      tier: tier,
      entry: entry,
      saved: { backend: backend, model: model, effort: effort, provider: provider },
      def: { backend: (rawDef && rawDef.backend) || harnessId, model: defModel, effort: defEffort },
      globalOverride: hasGlobalOverride(entry),
      editable: entry ? entry.editable !== false : true,
      disabledReason: (entry && entry.disabled_reason) || ""
    };
  }

  function readRows(snapshot, harnessId) {
    return TIERS.map(function (tier) {
      return rowFromEntry(harnessId, tier, findTierEntry(snapshot, harnessId, tier));
    });
  }

  function summarize(harnessId, snapshot) {
    var rows = readRows(snapshot, harnessId);
    var models = [], seen = {}, overrides = 0;
    rows.forEach(function (r) {
      if (r.globalOverride) overrides++;
      if (r.saved.model && !seen[r.saved.model]) {
        seen[r.saved.model] = true;
        models.push(r.saved.model);
      }
    });
    return { overrideCount: overrides, models: models, text: models.join(" · ") };
  }

  function upsertSnapshotEntry(snapshot, harnessId, tier, nextValue, isReset, resData) {
    if (!snapshot) return null;
    if (!Array.isArray(snapshot.entries)) snapshot.entries = [];
    var incoming = [];
    if (resData && Array.isArray(resData.affected_entries)) incoming = resData.affected_entries.slice();
    if (resData && resData.entry && !incoming.length) incoming.push(resData.entry);
    if (incoming.length) {
      incoming.forEach(function (fresh) {
        if (!fresh || !fresh.key) return;
        var idx = -1;
        for (var i = 0; i < snapshot.entries.length; i++) {
          var cur = snapshot.entries[i];
          if (!cur || cur.key !== fresh.key) continue;
          if (JSON.stringify(cur.selectors || null) === JSON.stringify(fresh.selectors || null)) { idx = i; break; }
        }
        if (idx >= 0) snapshot.entries[idx] = fresh;
        else snapshot.entries.push(fresh);
      });
      return snapshot;
    }
    var existing = findTierEntry(snapshot, harnessId, tier);
    if (existing) {
      var nextVal = isReset ? clone(existing.default) : clone(nextValue);
      existing.value = nextVal;
      existing.source_scope = isReset ? "builtin" : "global";
      var kept = arr(existing.layers).filter(function (l) { return l && l.scope !== "global"; });
      if (!isReset) kept.push({ scope: "global", selected: clone(nextVal) });
      existing.layers = kept;
    } else if (!isReset) {
      snapshot.entries.push({
        key: TIER_KEY,
        selectors: { harness: harnessId, tier: tier },
        value: clone(nextValue),
        default: clone(nextValue),
        editable: true,
        source_scope: "global",
        layers: [{ scope: "global", selected: clone(nextValue) }]
      });
    }
    return snapshot;
  }

  function modelChoicesFor(hChoice, row, draft) {
    var list = [], seen = {};
    function push(id, label, thinking) {
      if (!id || seen[id]) return;
      seen[id] = true;
      list.push({ id: id, label: label || id, thinking: thinking });
    }
    arr(hChoice && hChoice.models).forEach(function (m) {
      if (!m || !m.id) return;
      var text = m.display_name && m.display_name !== m.id ? m.display_name + " (" + m.id + ")" : m.id;
      push(String(m.id), text, m.thinking);
    });
    if (row.def.model) push(row.def.model, row.def.model);
    if (row.saved.model) push(row.saved.model, row.saved.model);
    if (draft && draft.model) push(draft.model, draft.model);
    return list;
  }

  function findModelChoice(models, id) {
    for (var i = 0; i < models.length; i++) if (models[i].id === id) return models[i];
    return null;
  }

  function effortChoicesFor(hChoice, allRows, row, draft, selectedModel) {
    var list = [], seen = {};
    function push(id) {
      if (id == null || seen[id]) return;
      seen[id] = true;
      list.push(id);
    }
    arr(hChoice && hChoice.efforts).forEach(function (e) { if (e) push(String(e)); });
    if (!list.length) {
      allRows.forEach(function (r) {
        if (r.def.effort) push(r.def.effort);
        if (r.saved.effort) push(r.saved.effort);
      });
    }
    if (row.def.effort) push(row.def.effort);
    if (row.saved.effort) push(row.saved.effort);
    if (draft && draft.effort) push(draft.effort);
    var cur = draft ? draft.effort : row.saved.effort;
    if (cur === "" && !seen[""]) list.unshift("");
    if (selectedModel && selectedModel.thinking === false && !seen[""] && !seen.off) push("off");
    return list;
  }

  function mount(ctx, host, opts) {
    opts = opts || {};
    var t = ctx.t, el = ctx.el, button = ctx.button;
    var drafts = opts.drafts || {};
    var st = {
      harnessId: opts.harness || "claude",
      choices: opts.choices || null,
      harnesses: opts.harnesses || [],
      busy: false,
      feedback: null,
      rowsUI: {},
      saveBtn: null,
      statusEl: null
    };

    function keyOf(hId, tier) { return hId + ":" + tier; }
    function getDraft(hId, r) {
      return drafts[keyOf(hId, r.tier)] || clone(r.saved);
    }
    function setDraft(hId, r, next) {
      if (next.model === r.saved.model && next.effort === r.saved.effort) delete drafts[keyOf(hId, r.tier)];
      else drafts[keyOf(hId, r.tier)] = next;
    }
    function isDirty(hId, r) {
      var d = drafts[keyOf(hId, r.tier)];
      return !!(d && (d.model !== r.saved.model || d.effort !== r.saved.effort));
    }

    function currentRows() { return readRows(ctx.state.snapshot, st.harnessId); }

    function populateSelect(sel, items, curVal, emptyLabel) {
      sel.textContent = "";
      items.forEach(function (item) {
        var val = typeof item === "string" ? item : item.id;
        var text = typeof item === "string" ? (item === "" ? emptyLabel : item) : item.label;
        var opt = el("option", "", text);
        opt.value = val;
        if (val === curVal) opt.selected = true;
        sel.appendChild(opt);
      });
      if (!items.length) {
        var blank = el("option", "", emptyLabel || "—");
        blank.value = "";
        blank.selected = true;
        sel.appendChild(blank);
      }
      sel.value = curVal;
    }

    function syncRowUI(r) {
      var ui = st.rowsUI[r.tier];
      if (!ui) return;
      var dirty = isDirty(st.harnessId, r);
      var draft = getDraft(st.harnessId, r);
      ui.row.setAttribute("data-dirty", dirty ? "true" : "false");
      ui.row.setAttribute("data-custom", r.globalOverride ? "true" : "false");
      var label = !r.editable ? t("js.onboarding.tiers.state_locked")
        : dirty ? t("js.onboarding.tiers.state_modified")
        : r.globalOverride ? t("js.onboarding.tiers.state_custom")
        : t("js.onboarding.tiers.state_default");
      var tone = !r.editable ? "locked" : dirty ? "dirty" : r.globalOverride ? "custom" : "default";
      ui.stateEl.textContent = label;
      ui.stateEl.setAttribute("data-tone", tone);
      ui.modelSel.disabled = st.busy || !r.editable;
      ui.effortSel.disabled = st.busy || !r.editable || (!draft.model && !ui.effortChoices.length);
      ui.resetBtn.disabled = st.busy || !r.editable || (!dirty && !r.globalOverride);
    }

    function syncFooter(rows) {
      rows = rows || currentRows();
      var dirtyRows = rows.filter(function (r) { return isDirty(st.harnessId, r); });
      if (st.saveBtn) {
        st.saveBtn.disabled = st.busy || dirtyRows.length === 0;
        st.saveBtn.textContent = st.busy ? t("js.onboarding.tiers.saving") : t("js.onboarding.tiers.save");
      }
      if (st.statusEl) {
        if (st.feedback) {
          st.statusEl.textContent = st.feedback.text;
          st.statusEl.setAttribute("data-kind", st.feedback.kind);
        } else if (dirtyRows.length > 0) {
          st.statusEl.textContent = t("js.onboarding.tiers.dirty_count", dirtyRows.length);
          st.statusEl.setAttribute("data-kind", "dirty");
        } else {
          var custom = rows.filter(function (r) { return r.globalOverride; }).length;
          st.statusEl.textContent = custom > 0 ? t("js.onboarding.tiers.override_count", custom) : t("js.onboarding.tiers.all_default");
          st.statusEl.setAttribute("data-kind", "idle");
        }
      }
    }

    function saveDirty() {
      var rows = currentRows();
      var dirty = rows.filter(function (r) { return isDirty(st.harnessId, r); });
      if (!dirty.length || st.busy) return Promise.resolve();
      st.busy = true;
      st.feedback = null;
      render();
      var chain = Promise.resolve({ ok: true });
      dirty.forEach(function (r) {
        chain = chain.then(function (prev) {
          if (!prev.ok) return prev;
          var d = getDraft(st.harnessId, r);
          var val = { backend: d.backend || st.harnessId, model: d.model, effort: d.effort };
          if (d.provider) val.provider = d.provider;
          return ctx.postJson("/api/config/set", {
            scope: "global",
            key: TIER_KEY,
            selectors: { harness: st.harnessId, tier: r.tier },
            value: val
          }).then(function (res) {
            if (!res.ok) return { ok: false, error: (res.data && res.data.error) || String(res.status || "error") };
            if (!ctx.state.snapshot) ctx.state.snapshot = { scope: "global", entries: [] };
            upsertSnapshotEntry(ctx.state.snapshot, st.harnessId, r.tier, val, false, res.data);
            delete drafts[keyOf(st.harnessId, r.tier)];
            return { ok: true };
          });
        });
      });
      return chain.then(function (out) {
        st.busy = false;
        st.feedback = out.ok
          ? { kind: "ok", text: t("js.onboarding.tiers.saved") }
          : { kind: "err", text: t("js.onboarding.tiers.save_failed", out.error) };
        if (typeof opts.onMutated === "function") opts.onMutated();
        render();
      });
    }

    function resetRow(r) {
      if (st.busy || !r.editable) return Promise.resolve();
      var dirty = isDirty(st.harnessId, r);
      if (dirty && !r.globalOverride) {
        delete drafts[keyOf(st.harnessId, r.tier)];
        st.feedback = null;
        render();
        return Promise.resolve();
      }
      st.busy = true;
      st.feedback = null;
      render();
      return ctx.postJson("/api/config/reset", {
        scope: "global",
        key: TIER_KEY,
        selectors: { harness: st.harnessId, tier: r.tier }
      }).then(function (res) {
        st.busy = false;
        if (!res.ok) {
          var err = (res.data && res.data.error) || String(res.status || "error");
          st.feedback = { kind: "err", text: t("js.onboarding.tiers.reset_failed", err) };
          render();
          return;
        }
        if (ctx.state.snapshot) upsertSnapshotEntry(ctx.state.snapshot, st.harnessId, r.tier, null, true, res.data);
        delete drafts[keyOf(st.harnessId, r.tier)];
        st.feedback = { kind: "ok", text: t("js.onboarding.tiers.reset_done") };
        if (typeof opts.onMutated === "function") opts.onMutated();
        render();
      });
    }

    function buildRow(r, allRows, hChoice) {
      var meta = TIER_META[r.tier];
      var draft = getDraft(st.harnessId, r);
      var row = el("div", "wob-ht-row");
      row.setAttribute("data-onboarding-tier-row", r.tier);

      var info = el("div", "wob-ht-info");
      var top = el("div", "wob-ht-top");
      var badge = el("span", "wob-ht-badge", r.tier);
      badge.setAttribute("data-tier", r.tier);
      top.appendChild(badge);
      top.appendChild(el("span", "wob-ht-tag", t(meta.tag)));
      info.appendChild(top);
      info.appendChild(el("p", "wob-ht-desc", t(meta.desc)));
      var defText = r.def.model
        ? t("js.onboarding.tiers.default_ref", r.def.model, r.def.effort || t("js.onboarding.tiers.effort_off"))
        : t("js.onboarding.tiers.default_unset");
      info.appendChild(el("p", "wob-ht-def", defText));
      if (!r.editable && r.disabledReason) info.appendChild(el("p", "wob-ht-locked-note", r.disabledReason));
      row.appendChild(info);

      var modelWrap = el("label", "wob-ht-ctrl");
      modelWrap.appendChild(el("span", "wob-ht-lbl", t("js.onboarding.tiers.model")));
      var modelSel = el("select", "wob-ht-select");
      modelSel.setAttribute("data-onboarding-tier-model", r.tier);
      modelSel.setAttribute("aria-label", r.tier + " " + t("js.onboarding.tiers.model"));
      var models = modelChoicesFor(hChoice, r, draft);
      populateSelect(modelSel, models, draft.model, "—");
      modelWrap.appendChild(modelSel);
      row.appendChild(modelWrap);

      var effortWrap = el("label", "wob-ht-ctrl");
      effortWrap.appendChild(el("span", "wob-ht-lbl", t("js.onboarding.tiers.effort")));
      var effortSel = el("select", "wob-ht-select wob-ht-select-sm");
      effortSel.setAttribute("data-onboarding-tier-effort", r.tier);
      effortSel.setAttribute("aria-label", r.tier + " " + t("js.onboarding.tiers.effort"));
      var chosen = findModelChoice(models, draft.model);
      var efforts = effortChoicesFor(hChoice, allRows, r, draft, chosen);
      populateSelect(effortSel, efforts, draft.effort, t("js.onboarding.tiers.effort_off"));
      effortWrap.appendChild(effortSel);
      row.appendChild(effortWrap);

      var acts = el("div", "wob-ht-acts");
      var stateEl = el("span", "wob-ht-state");
      acts.appendChild(stateEl);
      var resetBtn = button("wob-btn wob-ghost wob-ht-reset", "↺", function () { resetRow(r); });
      resetBtn.setAttribute("data-onboarding-tier-reset", r.tier);
      resetBtn.setAttribute("aria-label", t("js.onboarding.tiers.reset_row"));
      resetBtn.title = t("js.onboarding.tiers.reset_row");
      acts.appendChild(resetBtn);
      row.appendChild(acts);

      st.rowsUI[r.tier] = { row: row, modelSel: modelSel, effortSel: effortSel, stateEl: stateEl, resetBtn: resetBtn, effortChoices: efforts };
      syncRowUI(r);

      modelSel.addEventListener("change", function () {
        var next = clone(getDraft(st.harnessId, r));
        next.model = String(modelSel.value || "");
        setDraft(st.harnessId, r, next);
        st.feedback = null;
        var nextChosen = findModelChoice(models, next.model);
        var nextEfforts = effortChoicesFor(hChoice, allRows, r, next, nextChosen);
        st.rowsUI[r.tier].effortChoices = nextEfforts;
        populateSelect(effortSel, nextEfforts, next.effort, t("js.onboarding.tiers.effort_off"));
        syncRowUI(r);
        syncFooter();
      });
      effortSel.addEventListener("change", function () {
        var next = clone(getDraft(st.harnessId, r));
        next.effort = String(effortSel.value || "");
        setDraft(st.harnessId, r, next);
        st.feedback = null;
        syncRowUI(r);
        syncFooter();
      });
      return row;
    }

    function render() {
      host.textContent = "";
      st.rowsUI = {};
      var drawer = el("section", "wob-ht-drawer");
      drawer.setAttribute("data-onboarding-tier-drawer", st.harnessId);

      var head = el("div", "wob-ht-head");
      var titleBox = el("div", "wob-ht-titlebox");
      titleBox.appendChild(el("h4", "wob-ht-title", t("js.onboarding.tiers.title")));
      head.appendChild(titleBox);

      var tabs = el("div", "wob-ht-tabs");
      tabs.setAttribute("role", "tablist");
      tabs.setAttribute("aria-label", t("js.onboarding.tiers.title"));
      st.harnesses.forEach(function (h) {
        var active = h.id === st.harnessId;
        var label = HARNESS_NAME[h.id] ? t(HARNESS_NAME[h.id]) : h.id;
        var tab = button("wob-ht-tab", label, function () {
          if (st.harnessId === h.id || st.busy) return;
          st.harnessId = h.id;
          st.feedback = null;
          if (typeof opts.onSelect === "function") opts.onSelect(h.id);
          render();
        });
        tab.setAttribute("role", "tab");
        tab.setAttribute("aria-selected", active ? "true" : "false");
        tab.setAttribute("data-onboarding-tier-tab", h.id);
        tab.setAttribute("data-state", h.state);
        if (active) tab.setAttribute("data-active", "true");
        tabs.appendChild(tab);
      });
      head.appendChild(tabs);

      var closeBtn = button("wob-btn wob-ghost wob-ht-close", t("js.onboarding.tiers.hide"), function () {
        if (typeof opts.onClose === "function") opts.onClose();
      });
      closeBtn.setAttribute("data-onboarding-tier-close", "1");
      head.appendChild(closeBtn);
      drawer.appendChild(head);

      drawer.appendChild(el("p", "wob-ht-notice", t("js.onboarding.tiers.notice")));

      var hChoice = findHarnessChoice(st.choices, st.harnessId);
      if (!hChoice || !hChoice.available || !arr(hChoice.models).length) {
        drawer.appendChild(el("p", "wob-ht-subnote", t("js.onboarding.tiers.no_choices")));
      }

      var rows = currentRows();
      var list = el("div", "wob-ht-rows");
      rows.forEach(function (r) { list.appendChild(buildRow(r, rows, hChoice)); });
      drawer.appendChild(list);

      var foot = el("div", "wob-ht-foot");
      var statusEl = el("span", "wob-ht-status");
      statusEl.setAttribute("role", "status");
      st.statusEl = statusEl;
      foot.appendChild(statusEl);
      var footActs = el("div", "wob-ht-foot-acts");
      var settingsBtn = button("wob-link", t("js.onboarding.tiers.settings_link"), function () {
        ctx.openSettings("/settings?section=agents");
      });
      settingsBtn.setAttribute("data-onboarding-tiers-settings", "1");
      footActs.appendChild(settingsBtn);
      var saveBtn = button("wob-btn wob-primary", t("js.onboarding.tiers.save"), saveDirty);
      saveBtn.setAttribute("data-onboarding-tier-save", "1");
      st.saveBtn = saveBtn;
      footActs.appendChild(saveBtn);
      foot.appendChild(footActs);
      drawer.appendChild(foot);

      syncFooter(rows);
      host.appendChild(drawer);
    }

    render();
    return {
      render: function (nextOpts) {
        if (nextOpts) {
          if (nextOpts.harness) st.harnessId = nextOpts.harness;
          if ("choices" in nextOpts) st.choices = nextOpts.choices;
          if (nextOpts.harnesses) st.harnesses = nextOpts.harnesses;
        }
        render();
      }
    };
  }

  NS.tiers = {
    TIERS: TIERS,
    mount: mount,
    readRows: readRows,
    summarize: summarize,
    upsertSnapshotEntry: upsertSnapshotEntry,
    hasGlobalOverride: hasGlobalOverride
  };
})();
