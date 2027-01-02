// Tier routing editor state, scope/layer provenance helpers, policy overlay,
// draft/undo transitions, and data-flow requests. Split from
// dashboard-settings-tiers.js; paired with dashboard-settings-tiers-actions.js.
(function () {
  "use strict";

  const M = window.WsTierModel, G = window.WsTierGraph, Ops = window.WsTierBundleOps, TB = window.WsTierBadges;
  const tr = (...args) => window.wsT(...args);
  const NEW_GROUP_KEY = "ws.settings.tierNewGroup";
  const EDIT_BUNDLE_KEY = "ws.settings.tierEditBundle";
  const MAX_UNDO = 50;

  function transportMessage(error) {
    return error && typeof error === "object" && error.message ? String(error.message) : "";
  }
  async function call(path, body) {
    const opts = { credentials: "same-origin", cache: "no-store" };
    if (body !== undefined) {
      Object.assign(opts, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
    }
    let response, json = null;
    try { response = await fetch(path, opts); } catch (error) {
      return { ok: false, code: "config_error", error: transportMessage(error), transport: true };
    }
    try { json = await response.json(); } catch (error) { /* an older daemon answers plain text */ }
    if (response.ok) {
      if (json !== null && json !== undefined) return { ok: true, json, status: response.status };
      return { ok: false, status: response.status, code: "config_error", error: "", transport: true };
    }
    const failure = json && json.error;
    return {
      ok: false,
      status: response.status,
      code: failure && failure.code || (response.status === 404 ? "upgrade_required" : "config_error"),
      error: failure && failure.message || ""
    };
  }
  function tierField(value) { return typeof value === "string" ? value : ""; }
  // tierLeaf keeps only the stored/resolved fields that were actually present,
  // preserving presence of empty strings while a null leaf stays null.
  function tierLeaf(raw) {
    if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
    const out = {};
    ["backend", "model", "effort", "provider"].forEach(function (key) {
      if (Object.prototype.hasOwnProperty.call(raw, key) && typeof raw[key] === "string") out[key] = raw[key];
    });
    return out;
  }
  function tierFields(raw) {
    const src = raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
    return {
      backend: tierField(src.backend), model: tierField(src.model),
      effort: tierField(src.effort), provider: tierField(src.provider)
    };
  }
  function cloneTier(raw) { return tierLeaf(raw); }
  function hasSelectedLeaf(layer) {
    return Boolean(layer && Object.prototype.hasOwnProperty.call(layer, "selected") &&
      layer.selected !== null && layer.selected !== undefined);
  }
  function selectedLeafForScope(entry, scope) {
    const layers = Array.isArray(entry && entry.layers) ? entry.layers : [];
    const layer = layers.find(function (l) { return l && l.scope === scope; });
    return hasSelectedLeaf(layer) ? tierLeaf(layer.selected) : null;
  }
  function layerForScope(entry, scope) {
    const layers = Array.isArray(entry && entry.layers) ? entry.layers : [];
    return layers.find(function (l) { return l && l.scope === scope; }) || null;
  }
  function layerContributes(layer) {
    return Boolean(layer) && (hasSelectedLeaf(layer) || layer.legacy === true || layer.present === true);
  }
  // A legacy tier seed is a fallback bucket, not an explicit harness leaf: an
  // explicit Global alias leaf overlays it (the backend resolver merges stored
  // alias leaves over the seeded legacy tier). Only a selected Project alias or
  // a non-legacy Project explicit leaf always outranks the Global layer.
  function layerExplicitLeaf(layer) {
    return Boolean(layer) && (hasSelectedLeaf(layer) || (layer.present === true && layer.legacy !== true));
  }
  // Contextual precedence mirrors the backend resolver: a Project selected own
  // leaf (or explicit Project bucket leaf) wins; a legacy-only Project
  // contributor wins only when no explicit Global leaf exists.
  function projectWinsContextualTier(entry, scope) {
    if (scope !== "global") return false;
    const project = layerForScope(entry, "project");
    if (!layerContributes(project)) return false;
    if (hasSelectedLeaf(project)) return true;
    if (project.legacy === true) return !layerExplicitLeaf(layerForScope(entry, "global"));
    return true;
  }
  // A Global selection still carries the worktree context into the snapshot,
  // so any contributing Project layer can change the contextual value and
  // provenance. The Global editor, matrix, and atomic-save baselines must
  // instead read the Global layer.
  function globalReadsOwnTierLayer(entry, scope) {
    return scope === "global" && layerContributes(layerForScope(entry, "project"));
  }
  function layerValueFields(layer) {
    return layer && layer.value && typeof layer.value === "object" && !Array.isArray(layer.value)
      ? tierFields(layer.value) : null;
  }
  function sameTierFields(a, b) {
    return ["backend", "model", "effort", "provider"].every(function (key) {
      return tierField(a && a[key]) === tierField(b && b[key]);
    });
  }
  function healTierFields(harness, fields) {
    const out = Object.assign({}, fields);
    if (harness === "werk" && (out.backend === "" || out.backend === "werk") && out.provider === "") {
      out.provider = "openrouter";
    }
    if (harness === "pi-rpc" && out.backend === "" && out.model !== "") out.backend = "pi-rpc";
    return out;
  }
  // Global-only resolution from a contextual snapshot entry: own selected leaf,
  // otherwise the layer's bucket/legacy fallback, otherwise the builtin default.
  function globalTierSlot(entry, harness) {
    const layer = layerForScope(entry, "global");
    const stored = selectedLeafForScope(entry, "global");
    const dflt = tierFields(entry && entry.default);
    if (stored !== null) {
      const effective = layerValueFields(layer) || stored;
      return { stored: stored, resolved: healTierFields(harness, effective), source: "global", default: dflt };
    }
    if (harness !== "werk" && harness !== "pi-rpc" && layer && layer.present === true) {
      const effective = layerValueFields(layer);
      if (effective) return { stored: null, resolved: healTierFields(harness, effective), source: "global", default: dflt };
    }
    return { stored: null, resolved: dflt, source: "builtin", default: dflt };
  }
  // Source labels come from selected-layer presence and daemon provenance, never
  // from comparing the effective value with the built-in default.
  function inheritedOrigin(entry, scope) {
    if (!entry) return "builtin";
    if (entry.source_inherited) return "inherited";
    if (entry.source_scope === "inherited") return "inherited";
    if (entry.source_scope && entry.source_scope !== "builtin" && entry.source_scope !== scope) return entry.source_scope;
    const layers = Array.isArray(entry.layers) ? entry.layers : [];
    for (const layer of layers) {
      if (!layer || layer.scope === "builtin" || layer.scope === scope) continue;
      if (hasSelectedLeaf(layer) || layer.legacy || layer.present === true) return layer.scope;
    }
    const active = layers.find(function (l) { return l && l.scope === scope; });
    if (active && !hasSelectedLeaf(active) && (active.legacy || active.present === true)) return "inherited";
    return "builtin";
  }
  function slotSource(scope, stored, entry) {
    if (stored !== null) return scope;
    return inheritedOrigin(entry, scope) === "builtin" ? "builtin" : "inherited";
  }
  function selectionContextKey(selection) {
    const sel = selection || {}, ctx = sel.context || {};
    return [sel.scope || "", sel.target || "", ctx.worktree || "", ctx.session || ""].join("\u0001");
  }
  // The daemon's error codes the settings page has a message for; any other
  // code (a stale revision names itself in the daemon's message) reads as a
  // plain config error.
  const ERROR_KEYS = {
    config_error: "js.settings.error.config_error",
    forbidden: "js.settings.error.forbidden",
    invalid_context: "js.settings.error.invalid_context",
    invalid_request: "js.settings.error.invalid_request",
    scope_unsupported: "js.settings.error.scope_unsupported",
    target_not_found: "js.settings.error.target_not_found",
    upgrade_required: "js.settings.error.upgrade_required"
  };
  const codeKey = (code) => Object.prototype.hasOwnProperty.call(ERROR_KEYS, code) ? ERROR_KEYS[code] : "js.settings.error.config_error";
  const failText = (result) => result.error || tr(codeKey(result.code));

  function wfUI() { return window.WsWorkflowModeUI || null; }

  function create(rt) {
    const ctx = rt.ctx, pageSel = rt.pageSel, pageCtx = rt.pageCtx;
    const unsupported = rt.unsupported, editable = rt.editable, globalWorktree = rt.globalWorktree;
    const S = rt.S, inspectorState = rt.inspectorState;
    const harnessUnsupportedContexts = rt.harnessUnsupportedContexts;
    const sc = () => S.scopes[S.scope];

    function workflowSnapshot() {
      if (typeof ctx.workflowSnapshot === "function") return ctx.workflowSnapshot();
      return typeof ctx.snapshot === "function" ? ctx.snapshot() : null;
    }
    function displayView(view) {
      const w = wfUI();
      if (!view || !w || typeof w.filterTierRoutingView !== "function") return view;
      return w.filterTierRoutingView(view, S.modeFilter) || view;
    }
    // Account settings broadcasts the live disable list on ws-account-changed.
    // The editor overlays that policy on every loaded view so stale in-flight
    // loads/previews cannot restore old warnings, while drafts stay untouched.
    function normalizeDisabled(names) {
      const out = [];
      (Array.isArray(names) ? names : []).forEach(function (item) {
        const name = String(item == null ? "" : item).trim().toLowerCase();
        if (name && out.indexOf(name) < 0) out.push(name);
      });
      return out;
    }
    function policyView(list) { return { disabled_harnesses: list }; }
    function scrubDisabledRoute(route, list) {
      if (!route || typeof route !== "object") return;
      const text = String(route.binding_error || "") + " " + String(route.unavailable || "");
      if (text.indexOf("disabled_harness") < 0) return;
      let named = route.harness || "";
      if (!named) {
        const match = /harness "([^"]+)"/.exec(text);
        named = match ? match[1] : "";
      }
      if (named && M.harnessDisabled(policyView(list), named)) return;
      ["binding_error", "unavailable"].forEach(function (key) {
        if (route[key] && String(route[key]).indexOf("disabled_harness") >= 0) delete route[key];
      });
    }
    function applyPolicyToView(view, list) {
      if (!view || typeof view !== "object") return view;
      view.disabled_harnesses = list.slice();
      const policy = policyView(list);
      if (view.unavailable && typeof view.unavailable === "object") {
        Object.keys(view.unavailable).forEach(function (key) {
          if (String(view.unavailable[key] || "").indexOf("disabled_harness") >= 0 && !M.harnessDisabled(policy, key)) delete view.unavailable[key];
        });
      }
      (view.nodes || []).forEach(function (node) {
        scrubDisabledRoute(node.single_route, list);
        (node.routes || []).forEach(function (route) { scrubDisabledRoute(route, list); });
      });
      (view.bundles || []).forEach(function (bundle) { scrubDisabledRoute(bundle.route, list); (bundle.routes || []).forEach(function (route) { scrubDisabledRoute(route, list); }); });
      (view.global_bundles || []).forEach(function (bundle) { scrubDisabledRoute(bundle.route, list); (bundle.routes || []).forEach(function (route) { scrubDisabledRoute(route, list); }); });
      (view.bare || []).forEach(function (row) { scrubDisabledRoute(row.route, list); });
      return view;
    }
    function adoptViewPolicy(view) {
      if (rt.policyNames !== null) return applyPolicyToView(view, rt.policyNames);
      if (view && Array.isArray(view.disabled_harnesses)) applyPolicyToView(view, normalizeDisabled(view.disabled_harnesses));
      return view;
    }
    function clearInspectorState() { inspectorState.pending.clear(); inspectorState.expanded.clear(); }

    // ---- the draft
    const dirty = (scope) => !M.same(M.norm(S.scopes[scope].cur), M.norm(S.scopes[scope].saved)) || Boolean(S.scopes[scope].pendingRename) || (scope === "global" && Boolean(TB) && TB.dirty(S.scopes.global));
    // TB.stage and TB.reconcile replace badge maps immutably, so snapshots share
    // unchanged badges and tierBadges by identity while cloning mutable routing state.
    const snap = (s) => ({ cur: M.clone(s.cur), pendingRename: M.clone(s.pendingRename), label: s.label, badges: s.badges, tierBadges: s.tierBadges });
    function pushUndo(s) {
      s.undo.push(snap(s));
      if (s.undo.length > MAX_UNDO) s.undo.splice(0, s.undo.length - MAX_UNDO);
    }
    function ensureCur() {
      const s = sc();
      // The draft decides: S.view lags a Reset, Undo or clear until (or unless)
      // its preview lands. Only an untouched stored empty override stays as is.
      if (S.scope === "project" && !M.norm(s.cur) && (s.cur == null || S.view.inherits || !M.same(s.cur, s.saved))) {
        const inherited = (S.view.inherits && S.view.routing) || S.scopes.global.saved;
        s.cur = inherited?.nodes ? { nodes: M.clone(inherited.nodes) } : {};
      }
      if (!s.cur) s.cur = {};
      return s.cur;
    }
    function edit(label, fn, flash) {
      if (!editable || !S.view || S.saving) return;
      const s = sc();
      pushUndo(s);
      const routing = ensureCur();
      fn(routing, s);
      if (window.WsTierPins) window.WsTierPins.pruneDraftPins(routing, s.saved, S.scope, S.view);
      if (TB && S.scope === "global") TB.reconcile(s);
      M.normalize(S.view, routing);
      s.label = label;
      S.flash = flash || (S.selected && S.selected.type === "node" ? S.selected.name : "");
      refresh();
    }
    function undo() {
      const s = sc();
      if (S.saving || !s.undo.length) return;
      const u = s.undo.pop();
      s.cur = M.clone(u.cur);
      s.pendingRename = M.clone(u.pendingRename) || null;
      s.badges = u.badges;
      s.tierBadges = u.tierBadges;
      s.label = u.label;
      refresh();
    }
    async function discard() {
      const s = sc();
      if (S.saving || (!s.notice && !dirty(S.scope))) return;
      clearInspectorState();
      if (s.notice) {
        S.saving = true;
        rt.renderDock();
        try { await loadScope(S.scope, true); }
        catch (error) { rt.toast(error.message, "bad"); }
        S.saving = false;
        await refresh();
        return;
      }
      pushUndo(s);
      s.cur = M.clone(s.saved);
      s.pendingRename = null;
      s.badges = M.clone(s.savedBadges);
      s.tierBadges = M.clone(s.savedTierBadges);
      s.label = "";
      refresh();
    }
    // reset stages restoring the packaged routes. A project drops its whole
    // override to inherit global routing; Global clears nodes, bare entries and
    // unsaved pins while keeping custom bundles (and saved pins) with badges.
    // Save commits.
    function ownKey(map, key) {
      return Boolean(map && typeof map === "object" && Object.prototype.hasOwnProperty.call(map, key));
    }
    function globalResetEligible(s) {
      const cur = s && s.cur;
      if (!cur) return false;
      if (Object.keys(cur.nodes || {}).length || Object.keys(cur.bare || {}).length) return true;
      const pins = window.WsTierPins;
      if (!pins || typeof pins.isPin !== "function") return false;
      const bundles = cur.bundles || {}, saved = s.saved && s.saved.bundles;
      return Object.keys(bundles).some(function (name) {
        return pins.isPin(name, bundles[name]) && !ownKey(saved, name);
      });
    }
    function resetEligible(s) {
      return S.scope === "project" ? M.norm(s && s.cur) !== null : globalResetEligible(s);
    }
    function resetScope() {
      const s = sc();
      if (S.saving || !resetEligible(s)) return;
      clearInspectorState();
      pushUndo(s);
      if (S.scope === "project") {
        s.cur = null;
        s.pendingRename = null;
      } else {
        const bundles = s.cur && s.cur.bundles && typeof s.cur.bundles === "object" ? M.clone(s.cur.bundles) : {};
        if (window.WsTierPins && typeof window.WsTierPins.pruneDraftPins === "function") {
          window.WsTierPins.pruneDraftPins({ bundles: bundles }, s.saved);
        }
        s.cur = Object.keys(bundles).length ? { bundles: bundles } : null;
        s.pendingRename = s.pendingRename && ownKey(bundles, s.pendingRename.to) ? s.pendingRename : null;
        if (TB) TB.reconcile(s);
      }
      s.label = tr("js.settings.tier_routing.edit.reset_scope");
      S.selected = null;
      refresh();
    }
    function setBare(size, pointer) {
      edit(tr("js.settings.tier_routing.edit.bare", size, pointer || tr("js.settings.tier_routing.chip.caller")), function (r) {
        r.bare = r.bare || {};
        if (pointer) r.bare[size] = pointer; else delete r.bare[size];
      });
    }

    // ---- data flow
    function selectionFor(targetScope) {
      if (targetScope === "project") {
        return {
          scope: "project",
          target: pageSel.target || "",
          context: { worktree: pageCtx.worktree || "", session: pageCtx.session || "" }
        };
      }
      const sameWorktree = Boolean(pageCtx.worktree && globalWorktree === pageCtx.worktree);
      return {
        scope: "global",
        target: "",
        context: { worktree: globalWorktree, session: sameWorktree ? (pageCtx.session || "") : "" }
      };
    }
    function selectionQuery(sel) {
      const params = new URLSearchParams({ scope: sel.scope });
      if (sel.scope === "project" && sel.target) params.set("target", sel.target);
      if (sel.context && sel.context.worktree) params.set("worktree", sel.context.worktree);
      if (sel.context && sel.context.session) params.set("session", sel.context.session);
      return params.toString();
    }
    function query(targetScope) {
      return "/api/config/tier-routing?" + selectionQuery(selectionFor(targetScope));
    }
    function snapshotQuery(selection) {
      return "/api/config/snapshot?" + selectionQuery(selection);
    }
    function activeScopes() { return S.scope === "project" ? ["global", "project"] : ["global"]; }
    // loadScope reads a scope's stored graph and its description; fresh also
    // restarts the draft from the stored value.
    async function loadScope(scope, fresh, stale) {
      const result = await call(query(scope));
      if (!result.ok) throw Object.assign(new Error(result.error), { code: result.code });
      if (stale && stale()) return null;
      harnessUnsupportedContexts.delete(selectionContextKey(selectionFor(scope)));
      adoptViewPolicy(result.json);
      const s = S.scopes[scope];
      s.base = M.annotate(result.json);
      if (fresh) {
        s.saved = result.json.stored || null;
        s.revision = result.json.revision || "";
        s.cur = M.clone(s.saved);
        s.pendingRename = null;
        s.undo = [];
        s.label = "";
        s.notice = "";
        if (TB && scope === "global") TB.seed(s, result.json);
      }
      return result.json;
    }
    function consumePending(key, want) {
      if (!editable) return "";
      try {
        const pending = sessionStorage.getItem(key);
        if (!pending) return "";
        sessionStorage.removeItem(key);
        return want ? (pending === want ? pending : "") : pending;
      } catch (error) {
        return "";
      }
    }
    async function init() {
      if (unsupported) {
        S.loading = false;
        rt.renderAll();
        return;
      }
      // Claim once before I/O; a failed load or another writable scope expires it.
      const pendingNewGroup = Boolean(consumePending(NEW_GROUP_KEY, S.scope));
      const pendingBundle = S.scope === "global" ? consumePending(EDIT_BUNDLE_KEY) : "";
      S.loading = true;
      S.loadError = "";
      clearInspectorState();
      rt.renderAll();
      try {
        for (const scName of activeScopes()) {
          await loadScope(scName, true);
        }
        if (!S.selected) S.selected = null;
        await refresh();
        if (pendingNewGroup) {
          rt.actions.select({ type: "newgroup" });
        } else if (pendingBundle && S.view && M.findGlobalBundle(S.view, pendingBundle)) {
          rt.actions.bundleModal.openEdit(pendingBundle);
        }
      } catch (error) {
        S.loadError = error.code || "config_error";
        S.loading = false;
        rt.renderAll();
      }
    }
    async function refresh() {
      if (unsupported) return true;
      const mine = ++S.seq, s = sc();
      let view = s.base;
      if (dirty(S.scope)) {
        const value = M.norm(s.cur);
        const result = await call("/api/config/tier-routing/preview", Object.assign(selectionFor(S.scope), { value: value === null ? null : value }));
        if (mine !== S.seq) return true;
        if (!result.ok) { rt.toast(failText(result), "bad"); return false; }
        view = result.json;
      }
      if (rt.disposed) return false;
      S.loading = false;
      adoptViewPolicy(view);
      S.view = M.annotate(view);
      if (S.selected?.type === "node" && !M.findNode(view, S.selected.name)) S.selected = null;
      rt.reconcileModeSelection();
      if (S.drag) S.late = true; else rt.renderAll();
      return true;
    }
    async function save() {
      const s = sc();
      if (S.saving || !editable) return;
      S.saving = true;
      rt.renderDock();
      const scope = S.scope, value = M.norm(s.cur);
      const request = Object.assign(selectionFor(scope), { key: ctx.entry.key, selectors: {}, revision: s.revision || "" });
      if (value !== null) {
        if (scope === "global" && s.pendingRename && Ops) {
          request.value = Ops.invertForSave(value, s.pendingRename);
          request.bundle_rename = { from: s.pendingRename.from, to: s.pendingRename.to };
        } else {
          request.value = value;
        }
        const badges = scope === "global" && TB ? TB.saveBody(s) : undefined;
        if (badges) request.badges = badges;
        const tierBadges = scope === "global" && TB && TB.saveTierBody ? TB.saveTierBody(s) : undefined;
        if (tierBadges) request.tier_badges = tierBadges;
      }
      const result = await call("/api/config/" + (value === null ? "reset" : "set"), request);
      if (!result.ok) {
        const why = failText(result);
        rt.toast(why, "bad");
        if (result.code === "stale_revision") {
          s.notice = why;
          // The draft and its revision stay paired until Discard loads a fresh value.
          let latest;
          try { latest = await loadScope(scope, false); } catch (error) { /* keep the refusal and original revision */ }
          if (latest) rt.toast(tr("js.settings.tier_routing.toast.stale", latest.revision), "warn");
        }
        S.saving = false;
        await refresh();
        return;
      }
      if (ctx.onSaved) ctx.onSaved(result.json, scope);
      try {
        await Promise.all(activeScopes().map(function (k) { return loadScope(k, k === scope); }));
      } catch (error) { /* shown on the next load */ }
      S.saving = false;
      const left = result.json.project_references_left || [];
      if (left.length) rt.toast(tr("js.settings.tier_routing.matrix.rename_left", left.map(function (ref) { return (ref.node || "bare") + ":" + ref.selector; }).join(", ")), "warn");
      else rt.toast(tr("js.settings.tier_routing.toast.saved", scope === "global" ? tr("js.settings.tier_routing.scope.global") : projectLabel(), s.revision), "ok");
      await refresh();
    }
    function projectLabel() { return ctx.workspaceName || tr("js.settings.tier_routing.prec.project"); }
    async function reloadModels() {
      if (S.modelReload === "loading") return;
      S.modelReload = "loading";
      rt.renderHeader();
      S.modelReload = await window.WsSettingsCombobox.reloadModels();
      if (!rt.disposed) rt.renderHeader();
    }
    // Stay in sync with the Capability Tier Matrix reload button (shared in-flight state).
    let unsubscribeReload;
    if (window.WsSettingsCombobox && window.WsSettingsCombobox.onModelReload) {
      if (window.WsSettingsCombobox.modelReloadState() === "loading") S.modelReload = "loading";
      unsubscribeReload = window.WsSettingsCombobox.onModelReload(function (state) {
        if (rt.disposed || S.modelReload === state) return;
        S.modelReload = state;
        rt.renderHeader();
      }, function () { return rt.disposed; });
    }
    function disposeReload() { if (unsubscribeReload) unsubscribeReload(); }
    // Keep each dirty graph paired with the revision it was edited from.
    async function refreshAfterTransfer(preserveInputs) {
      if (unsupported) return false;
      let conflict = false;
      await Promise.all(activeScopes().map(async function (scope) {
        const preserve = preserveInputs || dirty(scope);
        await loadScope(scope, !preserve);
        if (!preserve && scope === S.scope) clearInspectorState();
        if (preserve) {
          conflict = true;
          S.scopes[scope].notice = tr("js.settings.transfer.draft_conflict");
        }
      }));
      if (!preserveInputs) await refresh();
      return conflict;
    }

    return {
      workflowSnapshot: workflowSnapshot,
      displayView: displayView,
      normalizeDisabled: normalizeDisabled,
      applyPolicyToView: applyPolicyToView,
      adoptViewPolicy: adoptViewPolicy,
      clearInspectorState: clearInspectorState,
      sc: sc,
      dirty: dirty,
      snap: snap,
      pushUndo: pushUndo,
      ensureCur: ensureCur,
      edit: edit,
      undo: undo,
      discard: discard,
      resetEligible: resetEligible,
      resetScope: resetScope,
      setBare: setBare,
      selectionFor: selectionFor,
      selectionQuery: selectionQuery,
      query: query,
      snapshotQuery: snapshotQuery,
      activeScopes: activeScopes,
      loadScope: loadScope,
      consumePending: consumePending,
      init: init,
      refresh: refresh,
      save: save,
      projectLabel: projectLabel,
      reloadModels: reloadModels,
      disposeReload: disposeReload,
      refreshAfterTransfer: refreshAfterTransfer
    };
  }

  window.WsSettingsTierRoutingState = {
    NEW_GROUP_KEY: NEW_GROUP_KEY,
    EDIT_BUNDLE_KEY: EDIT_BUNDLE_KEY,
    transportMessage: transportMessage,
    call: call,
    tierField: tierField,
    tierLeaf: tierLeaf,
    tierFields: tierFields,
    cloneTier: cloneTier,
    hasSelectedLeaf: hasSelectedLeaf,
    selectedLeafForScope: selectedLeafForScope,
    layerForScope: layerForScope,
    layerContributes: layerContributes,
    layerExplicitLeaf: layerExplicitLeaf,
    projectWinsContextualTier: projectWinsContextualTier,
    globalReadsOwnTierLayer: globalReadsOwnTierLayer,
    layerValueFields: layerValueFields,
    sameTierFields: sameTierFields,
    healTierFields: healTierFields,
    globalTierSlot: globalTierSlot,
    inheritedOrigin: inheritedOrigin,
    slotSource: slotSource,
    selectionContextKey: selectionContextKey,
    codeKey: codeKey,
    failText: failText,
    wfUI: wfUI,
    create: create
  };
})();
