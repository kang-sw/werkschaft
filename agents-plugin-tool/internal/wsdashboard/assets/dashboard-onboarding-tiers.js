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
    large: { tag: "js.onboarding.tiers.large.tag", desc: "js.onboarding.tiers.large.desc", nonSwDesc: "js.onboarding.tiers.non_sw.large.desc" },
    xlarge: { tag: "js.onboarding.tiers.xlarge.tag", desc: "js.onboarding.tiers.xlarge.desc", nonSwDesc: "js.onboarding.tiers.non_sw.xlarge.desc" }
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

  function harnessTarget(name) {
    var key = String(name == null ? "" : name).trim().toLowerCase();
    return key === "pi" ? "werk" : key;
  }
  function harnessDisabled(harnessId, choices) {
    if (typeof wsDisabledHarness === "function" && wsDisabledHarness(harnessId)) return true;
    var list = choices && Array.isArray(choices.disabled_harnesses) ? choices.disabled_harnesses : [];
    var target = harnessTarget(harnessId);
    if (!target) return false;
    return list.some(function (item) { return harnessTarget(item) === target; });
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

  function modelChoicesFor(harnessId, hChoice, row, draft, choices) {
    var list = [], seen = new Set();
    function push(id, model) {
      if (!id || seen.has(id)) return;
      seen.add(id);
      list.push({
        harness: harnessId, id: id, label: model.display_name, provider: model.provider,
        thinking: model.thinking, available: model.available, isDefault: id === row.def.model || model.is_default
      });
    }
    if (!harnessDisabled(harnessId, choices)) {
      arr(hChoice && hChoice.models).forEach(function (m) {
        if (m && m.id) push(String(m.id), m);
      });
    }
    push(row.def.model, row.def);
    push(row.saved.model, row.saved);
    push(draft.model, draft);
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
    var ts = ctx.state.tierState;
    if (!ts) {
      ts = ctx.state.tierState = {
        drafts: {},
        revSeq: 0,
        busy: false,
        feedback: null,
        onMutated: null,
        activeSync: null
      };
    }
    if (opts.drafts && opts.drafts !== ts.drafts) {
      Object.keys(opts.drafts).forEach(function (k) {
        if (!(k in ts.drafts)) ts.drafts[k] = opts.drafts[k];
      });
    }
    if (typeof opts.onMutated === "function") ts.onMutated = opts.onMutated;
    var st = {
      disposed: false,
      harnessId: opts.harness || "claude",
      choices: opts.choices || null,
      harnesses: opts.harnesses || [],
      rowsUI: {},
      tabEls: {},
      saveBtn: null,
      statusEl: null
    };

    function keyOf(hId, tier) { return hId + ":" + tier; }
    function getDraft(hId, r) {
      return ts.drafts[keyOf(hId, r.tier)] || clone(r.saved);
    }
    function setDraft(hId, r, next) {
      var k = keyOf(hId, r.tier);
      next._rev = ++ts.revSeq;
      if (next.model === r.saved.model && next.effort === r.saved.effort) delete ts.drafts[k];
      else ts.drafts[k] = next;
    }
    function clearMatchingDraft(k, sentRev) {
      var cur = ts.drafts[k];
      if (!cur) return;
      if (sentRev && cur._rev === sentRev) delete ts.drafts[k];
    }
    function isDirty(hId, r) {
      var d = ts.drafts[keyOf(hId, r.tier)];
      return !!(d && (d.model !== r.saved.model || d.effort !== r.saved.effort));
    }

    function currentRows() { return readRows(ctx.state.snapshot, st.harnessId); }

    function populateSelect(sel, items, curVal, emptyLabel) {
      sel.textContent = "";
      items.forEach(function (item) {
        var opt = el("option", "", item === "" ? emptyLabel : item);
        opt.value = item;
        if (item === curVal) opt.selected = true;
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
      ui.modelSel.disabled = ts.busy || !r.editable;
      ui.picker?.refresh();
      ui.effortSel.disabled = ts.busy || !r.editable || (!draft.model && !ui.effortChoices.length);
      ui.resetBtn.disabled = ts.busy || !r.editable || (!dirty && !r.globalOverride);
    }

    function syncFooter(rows) {
      rows = rows || currentRows();
      var dirtyRows = rows.filter(function (r) { return isDirty(st.harnessId, r); });
      if (st.saveBtn) {
        st.saveBtn.disabled = ts.busy || dirtyRows.length === 0;
        st.saveBtn.textContent = ts.busy ? t("js.onboarding.tiers.saving") : t("js.onboarding.tiers.save");
      }
      if (st.statusEl) {
        var fb = ts.feedback && ts.feedback.harnessId === st.harnessId ? ts.feedback : null;
        if (ts.busy) {
          st.statusEl.textContent = t("js.onboarding.tiers.saving");
          st.statusEl.setAttribute("data-kind", "dirty");
        } else if (fb) {
          st.statusEl.textContent = fb.text;
          st.statusEl.setAttribute("data-kind", fb.kind);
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

    function notifyActive() {
      if (typeof ts.activeSync === "function") ts.activeSync();
    }

    function saveDirty() {
      var harnessId = st.harnessId;
      var rows = currentRows();
      var dirty = rows.filter(function (r) { return isDirty(harnessId, r); });
      if (!dirty.length || ts.busy) return Promise.resolve();
      ts.busy = true;
      ts.feedback = null;
      notifyActive();
      var chain = Promise.resolve({ ok: true });
      dirty.forEach(function (r) {
        chain = chain.then(function (prev) {
          if (!prev.ok) return prev;
          var k = keyOf(harnessId, r.tier);
          var d = getDraft(harnessId, r);
          var sentRev = d._rev || 0;
          var val = { backend: d.backend || harnessId, model: d.model, effort: d.effort };
          if (d.provider) val.provider = d.provider;
          return ctx.postJson("/api/config/set", {
            scope: "global",
            key: TIER_KEY,
            selectors: { harness: harnessId, tier: r.tier },
            value: val
          }).then(function (res) {
            if (!res.ok) return { ok: false, error: (res.data && res.data.error) || String(res.status || "error") };
            if (!ctx.state.snapshot) ctx.state.snapshot = { scope: "global", entries: [] };
            upsertSnapshotEntry(ctx.state.snapshot, harnessId, r.tier, val, false, res.data);
            clearMatchingDraft(k, sentRev);
            return { ok: true };
          });
        });
      });
      return chain.then(function (out) {
        ts.busy = false;
        ts.feedback = out.ok
          ? { harnessId: harnessId, kind: "ok", text: t("js.onboarding.tiers.saved") }
          : { harnessId: harnessId, kind: "err", text: t("js.onboarding.tiers.save_failed", out.error) };
        if (typeof ts.onMutated === "function") ts.onMutated();
        notifyActive();
      });
    }

    function resetRow(r) {
      var harnessId = st.harnessId;
      if (ts.busy || !r.editable) return Promise.resolve();
      var k = keyOf(harnessId, r.tier);
      var d = ts.drafts[k];
      var sentRev = d && d._rev ? d._rev : 0;
      var dirty = isDirty(harnessId, r);
      if (dirty && !r.globalOverride) {
        clearMatchingDraft(k, sentRev);
        ts.feedback = null;
        notifyActive();
        return Promise.resolve();
      }
      ts.busy = true;
      ts.feedback = null;
      notifyActive();
      return ctx.postJson("/api/config/reset", {
        scope: "global",
        key: TIER_KEY,
        selectors: { harness: harnessId, tier: r.tier }
      }).then(function (res) {
        ts.busy = false;
        if (!res.ok) {
          var err = (res.data && res.data.error) || String(res.status || "error");
          ts.feedback = { harnessId: harnessId, kind: "err", text: t("js.onboarding.tiers.reset_failed", err) };
          notifyActive();
          return;
        }
        if (ctx.state.snapshot) upsertSnapshotEntry(ctx.state.snapshot, harnessId, r.tier, null, true, res.data);
        clearMatchingDraft(k, sentRev);
        ts.feedback = { harnessId: harnessId, kind: "ok", text: t("js.onboarding.tiers.reset_done") };
        if (typeof ts.onMutated === "function") ts.onMutated();
        notifyActive();
      });
    }

    function isNonSW() {
      if (typeof ctx.isNonSWCopy === "function") return !!ctx.isNonSWCopy();
      var w = window.WsWorkflowModeUI;
      return !!(w && typeof w.isNonSWCopy === "function" && w.isNonSWCopy(ctx.state && (ctx.state.projectSnapshot || ctx.state.snapshot)));
    }

    function buildRow(r, allRows, hChoice) {
      var meta = TIER_META[r.tier];
      var nonSW = isNonSW();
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
      info.appendChild(el("p", "wob-ht-desc", t(nonSW && meta.nonSwDesc ? meta.nonSwDesc : meta.desc)));
      var defText = r.def.model
        ? t("js.onboarding.tiers.default_ref", r.def.model, r.def.effort || t("js.onboarding.tiers.effort_off"))
        : t("js.onboarding.tiers.default_unset");
      info.appendChild(el("p", "wob-ht-def", defText));
      if (!r.editable && r.disabledReason) info.appendChild(el("p", "wob-ht-locked-note", r.disabledReason));
      row.appendChild(info);

      var modelWrap = el("label", "wob-ht-ctrl");
      modelWrap.appendChild(el("span", "wob-ht-lbl", t("js.onboarding.tiers.model")));
      var modelSel = window.WsModelPicker ? button("wob-ht-select") : el("select", "wob-ht-select");
      modelSel.setAttribute("data-onboarding-tier-model", r.tier);
      modelSel.value = draft.model;
      var models = modelChoicesFor(st.harnessId, hChoice, r, draft, st.choices);
      var picker = window.WsModelPicker?.attach(modelSel, {
        label: r.tier + " " + t("js.onboarding.tiers.model"), tr: t,
        choices: function () { return models; },
        onPick: function () { modelSel.dispatchEvent(new Event("change", { bubbles: true })); }
      });
      if (!picker) {
        modelSel.setAttribute("aria-label", r.tier + " " + t("js.onboarding.tiers.model"));
        var ids = models.map(function (m) { return m.id; });
        if (!draft.model) ids.unshift("");
        populateSelect(modelSel, ids, draft.model, t("js.sup.default"));
      }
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

      st.rowsUI[r.tier] = { row: row, modelSel: modelSel, picker: picker, effortSel: effortSel, stateEl: stateEl, resetBtn: resetBtn, effortChoices: efforts };
      syncRowUI(r);

      modelSel.addEventListener("change", function () {
        var next = clone(getDraft(st.harnessId, r));
        next.model = String(modelSel.value || "");
        setDraft(st.harnessId, r, next);
        ts.feedback = null;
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
        ts.feedback = null;
        syncRowUI(r);
        syncFooter();
      });
      return row;
    }

    function visibleHarnesses() {
      return (st.harnesses || []).filter(function (h) {
        return h && h.id && !harnessDisabled(h.id, st.choices);
      });
    }

    function selectTab(harnessId, focusTab) {
      if (st.harnessId === harnessId || ts.busy) return;
      if (!visibleHarnesses().some(function (h) { return h.id === harnessId; })) return;
      st.harnessId = harnessId;
      ts.feedback = null;
      if (typeof opts.onSelect === "function") opts.onSelect(harnessId);
      render();
      if (focusTab && st.tabEls[harnessId]) st.tabEls[harnessId].focus();
    }

    function disposeRows() {
      Object.keys(st.rowsUI).forEach(function (tier) { st.rowsUI[tier].picker?.dispose(); });
      st.rowsUI = {};
    }

    function render() {
      if (st.disposed) return;
      disposeRows();
      host.textContent = "";
      st.tabEls = {};
      var panelId = "wob-ht-panel";
      var harnesses = visibleHarnesses();
      if (harnesses.length && !harnesses.some(function (h) { return h.id === st.harnessId; })) st.harnessId = harnesses[0].id;
      var activeTabId = "wob-ht-tab-" + st.harnessId;
      var drawer = el("section", "wob-ht-drawer");
      drawer.setAttribute("data-onboarding-tier-drawer", st.harnessId);

      var head = el("div", "wob-ht-head");
      var titleBox = el("div", "wob-ht-titlebox");
      titleBox.appendChild(el("h4", "wob-ht-title", t("js.onboarding.tiers.title")));
      head.appendChild(titleBox);

      var tabs = el("div", "wob-ht-tabs");
      tabs.setAttribute("role", "tablist");
      tabs.setAttribute("aria-label", t("js.onboarding.tiers.title"));
      harnesses.forEach(function (h, idx) {
        var active = h.id === st.harnessId;
        var label = HARNESS_NAME[h.id] ? t(HARNESS_NAME[h.id]) : h.id;
        var tab = button("wob-ht-tab", label, function () { selectTab(h.id, false); });
        tab.id = "wob-ht-tab-" + h.id;
        tab.setAttribute("role", "tab");
        tab.setAttribute("aria-selected", active ? "true" : "false");
        tab.setAttribute("aria-controls", panelId);
        tab.setAttribute("data-onboarding-tier-tab", h.id);
        tab.setAttribute("data-state", h.state);
        tab.tabIndex = active ? 0 : -1;
        if (active) tab.setAttribute("data-active", "true");
        tab.addEventListener("keydown", function (e) {
          if (ts.busy || e.altKey || e.ctrlKey || e.metaKey || !harnesses.length) return;
          var n = harnesses.length, nextIdx = -1;
          if (e.key === "ArrowRight") nextIdx = (idx + 1) % n;
          else if (e.key === "ArrowLeft") nextIdx = (idx - 1 + n) % n;
          else if (e.key === "Home") nextIdx = 0;
          else if (e.key === "End") nextIdx = n - 1;
          if (nextIdx < 0) return;
          e.preventDefault();
          selectTab(harnesses[nextIdx].id, true);
        });
        st.tabEls[h.id] = tab;
        tabs.appendChild(tab);
      });
      head.appendChild(tabs);

      var closeBtn = button("wob-btn wob-ghost wob-ht-close", t("js.onboarding.tiers.hide"), function () {
        if (typeof opts.onClose === "function") opts.onClose();
      });
      closeBtn.setAttribute("data-onboarding-tier-close", "1");
      head.appendChild(closeBtn);
      drawer.appendChild(head);

      var panel = el("div", "wob-ht-panel");
      panel.id = panelId;
      panel.setAttribute("role", "tabpanel");
      panel.setAttribute("aria-labelledby", activeTabId);

      panel.appendChild(el("p", "wob-ht-notice", t("js.onboarding.tiers.notice")));

      var hChoice = findHarnessChoice(st.choices, st.harnessId);
      if (!hChoice || !hChoice.available || !arr(hChoice.models).length) {
        panel.appendChild(el("p", "wob-ht-subnote", t("js.onboarding.tiers.no_choices")));
      }

      var rows = currentRows();
      var list = el("div", "wob-ht-rows");
      rows.forEach(function (r) { list.appendChild(buildRow(r, rows, hChoice)); });
      panel.appendChild(list);

      var foot = el("div", "wob-ht-foot");
      var statusEl = el("span", "wob-ht-status");
      statusEl.setAttribute("role", "status");
      st.statusEl = statusEl;
      foot.appendChild(statusEl);
      var footActs = el("div", "wob-ht-foot-acts");
      var settingsBtn = button("wob-link", t("js.onboarding.tiers.settings_link"), function () {
        ctx.openSettings("/settings?section=tiers");
      });
      settingsBtn.setAttribute("data-onboarding-tiers-settings", "1");
      footActs.appendChild(settingsBtn);
      var saveBtn = button("wob-btn wob-primary", t("js.onboarding.tiers.save"), saveDirty);
      saveBtn.setAttribute("data-onboarding-tier-save", "1");
      st.saveBtn = saveBtn;
      footActs.appendChild(saveBtn);
      foot.appendChild(footActs);

      syncFooter(rows);
      panel.appendChild(foot);
      drawer.appendChild(panel);
      host.appendChild(drawer);
    }

    var offSeen = ctx.onSeen(function (seen) {
      if (!seen) Object.keys(st.rowsUI).forEach(function (tier) { st.rowsUI[tier].picker?.close(); });
    });
    ts.activeSync = render;
    render();
    return {
      render: function (nextOpts) {
        if (st.disposed) return;
        if (nextOpts) {
          if (nextOpts.harness) st.harnessId = nextOpts.harness;
          if ("choices" in nextOpts) st.choices = nextOpts.choices;
          if (nextOpts.harnesses) st.harnesses = nextOpts.harnesses;
        }
        render();
      },
      dispose: function () {
        st.disposed = true;
        offSeen();
        disposeRows();
        if (ts.activeSync === render) ts.activeSync = null;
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
