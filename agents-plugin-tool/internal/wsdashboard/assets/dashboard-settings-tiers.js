// Tier routing editor (agent.tier_routing) for the settings page.
//
// The pointer DAG is drawn from the daemon's description of the graph
// (GET /api/config/tier-routing): every node's edges, depth, inbound
// references and per-size traces come from the daemon's own graph and
// resolver, so this page never re-implements resolution. An edit becomes a
// draft the daemon previews (POST .../preview) before it can be saved through
// /api/config/set, which validates again; a cycle or hop limit shows an error.
// The graph follows the Settings page scope: global (machine-wide) or the
// selected workspace's project scope (which replaces global routes while
// inheriting global bundles and alone may hold `bare` size pointers). Repo and
// session scopes show read-only guidance without requesting the graph. A
// project that stores nothing inherits the global graph; its first edit
// silently copies that graph into an override (undoable), and "reset" stages
// unsetting the override, which a save commits. A save carries the revision of
// the scope's own file, and the daemon refuses it once that file has changed
// (another tab saved meanwhile). Drafts live in this page only.
//
// Modules: -model, -bundle-ops, -graph, -bundle-matrix, -bundle-modal, -tip, -drag, -inspector.
(function () {
  "use strict";

  const M = window.WsTierModel, G = window.WsTierGraph, Ops = window.WsTierBundleOps, TB = window.WsTierBadges;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn;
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
  const KNOWN = { config_error: 1, forbidden: 1, invalid_context: 1, invalid_request: 1, scope_unsupported: 1, target_not_found: 1, upgrade_required: 1 };
  const codeKey = (code) => "js.settings.error." + (KNOWN[code] ? code : "config_error");
  const failText = (result) => result.error || tr(codeKey(result.code));
  function render(ctx) {
    const pageSel = ctx.selection || { scope: ctx.scope || "global", target: "", context: { worktree: "", session: "" } };
    const pageCtx = pageSel.context || { worktree: "", session: "" };
    const pageScope = ctx.scope || pageSel.scope || "global";
    const unsupported = pageScope === "repo" || pageScope === "session";
    const editable = !!ctx.editable && !unsupported && pageScope !== "builtin";
    const globalWorktree = ctx.globalContextWorktree || pageCtx.worktree || "";
    const blank = function () { return { saved: null, revision: "", cur: null, pendingRename: null, undo: [], label: "", base: null, notice: "" }; };
    const harnessUnsupportedContexts = new Set();
    const harnessAmbiguousRequests = new Set();
    let harnessFallbackSaved = null;
    function wfUI() { return window.WsWorkflowModeUI || null; }
    function workflowSnapshot() {
      if (typeof ctx.workflowSnapshot === "function") return ctx.workflowSnapshot();
      return typeof ctx.snapshot === "function" ? ctx.snapshot() : null;
    }
    const initModeFilter = (function () {
      const w = wfUI();
      return w && typeof w.defaultTierModeFilter === "function" ? w.defaultTierModeFilter(workflowSnapshot()) : "all";
    })();
    const S = {
      scope: pageScope === "project" ? "project" : "global", view: null, loading: !unsupported, loadError: "",
      scopes: { global: blank(), project: blank() }, hover: null, pinDest: null, pinEdge: null, selected: null, drag: null,
      modeFilter: initModeFilter,
      seq: 0, saving: false, flash: "", late: false, modelReload: ""
    };
    const sc = () => S.scopes[S.scope];
    function displayView(view) {
      const w = wfUI();
      if (!view || !w || typeof w.filterTierRoutingView !== "function") return view;
      return w.filterTierRoutingView(view, S.modeFilter) || view;
    }
    // Account settings broadcasts the live disable list on ws-account-changed.
    // The editor overlays that policy on every loaded view so stale in-flight
    // loads/previews cannot restore old warnings, while drafts stay untouched.
    let policyNames = null;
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
      if (policyNames !== null) return applyPolicyToView(view, policyNames);
      if (view && Array.isArray(view.disabled_harnesses)) applyPolicyToView(view, normalizeDisabled(view.disabled_harnesses));
      return view;
    }
    // Inspector choices that are not routing yet, kept outside its DOM because
    // every graph edit rebuilds it: incomplete concrete input and chosen modes by
    // pointer, and nodes whose size exceptions are open with none stored.
    const inspectorState = { pending: new Map(), expanded: new Set() };
    function clearInspectorState() { inspectorState.pending.clear(); inspectorState.expanded.clear(); }
    const card = el("section", "sgroup tr-card");
    card.dataset.configKey = ctx.entry.key;
    card.dataset.tierRouting = "1";
    const head = el("div", "tr-head"), status = el("span", "status");
    status.setAttribute("role", "status");
    const titleLine = el("div", "title-line tr-slim-head");
    const modeFilterBar = el("div", "bar tr-mode-filter-bar");
    modeFilterBar.dataset.tierModeFilterBar = "1";
    modeFilterBar.hidden = true;
    const legendBar = el("div", "bar legend-bar");
    head.append(titleLine, modeFilterBar, legendBar);
    const body = el("div", "body"), traceEl = el("div", "trace"), dock = el("div", "dock"), toastBox = el("div", "toast");
    const sentinelEl = el("div", "tr-dock-sentinel");
    sentinelEl.setAttribute("aria-hidden", "true");
    toastBox.setAttribute("role", "status");
    card.append(head, body, traceEl, dock, sentinelEl, toastBox);
    const tip = window.WsTierTip ? window.WsTierTip.create({
      card: card,
      getView: function () { return S.view; },
      isDragging: function () { return !!S.drag; },
      isSelected: function (name) { return !!(S.selected && S.selected.type === "node" && S.selected.name === name); }
    }) : { show: function () {}, hide: function () {}, dismiss: function () {}, isDismissed: function () { return false; }, dispose: function () {} };
    function hideTip() { tip.hide(); }
    function dismissTip(e) { tip.dismiss(e); }
    function showTip(e) {
      const anchor = e.target.closest && e.target.closest("[data-node]");
      if (!anchor || S.drag || (e.target.closest && e.target.closest("[data-port]"))) { tip.hide(); return; }
      const node = S.view && M.findNode(S.view, anchor.dataset.node);
      node ? tip.show(node, anchor) : tip.hide();
    }
    let observer = null, dockObserver = null, dockSentinel = null, sentinelVisible = false, lifetime = null, disposed = false, toastTimer = 0, dragController = null;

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
      if (s.cur === null || s.cur === undefined) {
        // The first edit of an inheriting project copies the global graph: a
        // project value replaces routes while inheriting global bundles.
        s.cur = M.clone(S.scope === "project" ? S.scopes.global.saved : null) || {};
        delete s.cur.bare;
        if (S.scope === "project") delete s.cur.bundles;
      }
      return s.cur;
    }
    function edit(label, fn, flash) {
      if (!editable || !S.view || S.saving) return;
      const s = sc();
      pushUndo(s);
      const routing = ensureCur();
      fn(routing, s);
      if (window.WsTierPins && S.scope === "global") window.WsTierPins.pruneDraftPins(routing, s.saved);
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
        renderDock();
        try { await loadScope(S.scope, true); }
        catch (error) { toast(error.message, "bad"); }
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
        renderAll();
        return;
      }
      // Claim once before I/O; a failed load or another writable scope expires it.
      const pendingNewGroup = Boolean(consumePending(NEW_GROUP_KEY, S.scope));
      const pendingBundle = S.scope === "global" ? consumePending(EDIT_BUNDLE_KEY) : "";
      S.loading = true;
      S.loadError = "";
      clearInspectorState();
      renderAll();
      try {
        for (const scName of activeScopes()) {
          await loadScope(scName, true);
        }
        if (!S.selected) S.selected = null;
        await refresh();
        if (pendingNewGroup) {
          select({ type: "newgroup" });
        } else if (pendingBundle && S.view && M.findGlobalBundle(S.view, pendingBundle)) {
          bundleModal.openEdit(pendingBundle);
        }
      } catch (error) {
        S.loadError = error.code || "config_error";
        S.loading = false;
        renderAll();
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
        if (!result.ok) { toast(failText(result), "bad"); return false; }
        view = result.json;
      }
      if (disposed) return false;
      S.loading = false;
      adoptViewPolicy(view);
      S.view = M.annotate(view);
      if (S.selected?.type === "node" && !M.findNode(view, S.selected.name)) S.selected = null;
      reconcileModeSelection();
      if (S.drag) S.late = true; else renderAll();
      return true;
    }
    async function save() {
      const s = sc();
      if (S.saving || !editable) return;
      S.saving = true;
      renderDock();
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
        toast(why, "bad");
        if (result.code === "stale_revision") {
          s.notice = why;
          // The draft and its revision stay paired until Discard loads a fresh value.
          let latest;
          try { latest = await loadScope(scope, false); } catch (error) { /* keep the refusal and original revision */ }
          if (latest) toast(tr("js.settings.tier_routing.toast.stale", latest.revision), "warn");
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
      if (left.length) toast(tr("js.settings.tier_routing.matrix.rename_left", left.map(function (ref) { return (ref.node || "bare") + ":" + ref.selector; }).join(", ")), "warn");
      else toast(tr("js.settings.tier_routing.toast.saved", scope === "global" ? tr("js.settings.tier_routing.scope.global") : projectLabel(), s.revision), "ok");
      await refresh();
    }
    async function reloadModels() {
      if (S.modelReload === "loading") return;
      S.modelReload = "loading";
      renderHeader();
      S.modelReload = await window.WsSettingsCombobox.reloadModels();
      if (!disposed) renderHeader();
    }
    // Stay in sync with the Capability Tier Matrix reload button (shared in-flight state).
    let unsubscribeReload;
    if (window.WsSettingsCombobox && window.WsSettingsCombobox.onModelReload) {
      if (window.WsSettingsCombobox.modelReloadState() === "loading") S.modelReload = "loading";
      unsubscribeReload = window.WsSettingsCombobox.onModelReload(function (state) {
        if (disposed || S.modelReload === state) return;
        S.modelReload = state;
        renderHeader();
      }, function () { return disposed; });
    }
    function projectLabel() { return ctx.workspaceName || tr("js.settings.tier_routing.prec.project"); }

    // ---- selection, hover, drop
    function select(sel) {
      hideTip();
      if (S.saving) return;
      S.selected = sel;
      if (sel) {
        renderBody();
        renderDock();
      } else {
        floating.close();
        body.querySelectorAll(".node.sel").forEach(function (n) { n.classList.remove("sel"); });
        // Preserve outside pointerdown targets, including the Save dock.
        applyFocus();
      }
    }
    function toggleNode(name) { select(S.selected && S.selected.type === "node" && S.selected.name === name ? null : { type: "node", name: name }); }
    function setHover(focus) {
      if (S.drag || !focus) hideTip();
      if (JSON.stringify(focus) === JSON.stringify(S.hover)) return;
      S.hover = focus;
      applyFocus();
    }
    function applyDrop(src, res) {
      if (S.saving) return;
      const name = src.type === "node" ? src.name : tr("js.settings.tier_routing.bare.title") + " " + src.size;
      const pointer = res.ptr || tr("js.settings.tier_routing.chip.caller");
      if (src.type === "node") edit(tr("js.settings.tier_routing.edit.pointer", src.name, pointer), function (r) { M.setPtr(r, src.name, src.selector || "*", res.ptr); }, src.name);
      else setBare(src.size, res.ptr);
      toast(tr("js.settings.tier_routing.drop.done", name, pointer), "ok", true);
    }
    const groupControls = el("div", "tr-group-controls");
    const host = {
      groupControls: groupControls,
      S: S, root: card, editable: editable, inspectorState: inspectorState,
      displayView: function () { return displayView(S.view); },
      refreshInspector: function () { if (!disposed && S.selected && S.view) floating.open(); },
      edit: edit, toast: toast, select: select, setBare: setBare, setHover: setHover,
      editGlobal: function (name) {
        if (!ctx.openScope || !ctx.canOpenScope || !ctx.canOpenScope("global")) return;
        if (name) { try { sessionStorage.setItem(EDIT_BUNDLE_KEY, name); } catch (error) { /* best effort */ } }
        let ok = false;
        try { ok = ctx.openScope("global") !== false; } catch (error) { ok = false; }
        if (!ok && name) { try { sessionStorage.removeItem(EDIT_BUNDLE_KEY); } catch (error) { /* best effort */ } }
      },
      canEditGlobal: Boolean(ctx.openScope && ctx.canOpenScope && ctx.canOpenScope("global")),
      toggleNode: toggleNode, applyDrop: applyDrop,
      afterDrag: function () { if (S.late) { S.late = false; renderAll(); } }
    };

    const bundleModal = window.WsTierBundleModal.create(host);
    host.openBundleModal = function (name, opts) { select(null); bundleModal.openEdit(name, opts); };
    host.openBundleNew = function (opts) { select(null); bundleModal.openNew(opts); };
    host.openBundleClone = function (name) { select(null); bundleModal.openClone(name); };
    host.openHarnessModal = function (harness) { select(null); bundleModal.openHarness(harness); };
    // harnessTierSnapshot hydrates Harness Mode and the Built-in Harnesses
    // matrix from the live agents.tier snapshot entries. Each slot keeps the
    // selected-layer stored leaf (nullable) separate from the effective
    // resolved leaf so untouched inherited values are never copied into saves.
    host.harnessTierSnapshot = function () {
      const snap = ctx.snapshot ? ctx.snapshot() : null;
      const allEntries = (snap && snap.entries) || [];
      const out = {};
      allEntries.forEach(function (entry) {
        if (!entry || entry.key !== "agents.tier" || !entry.selectors) return;
        const h = entry.selectors.harness, size = entry.selectors.tier;
        if (!h || !size || M.SIZES.indexOf(size) < 0) return;
        const ownLayer = globalReadsOwnTierLayer(entry, S.scope);
        const global = ownLayer ? globalTierSlot(entry, h) : null;
        const stored = ownLayer ? global.stored : selectedLeafForScope(entry, S.scope);
        const resolved = ownLayer ? global.resolved : tierFields(entry.value);
        const dflt = tierFields(entry.default);
        out[h] = out[h] || {};
        out[h][size] = {
          model: resolved.model, effort: resolved.effort, provider: resolved.provider,
          backend: resolved.backend || h, source: ownLayer ? global.source : slotSource(S.scope, stored, entry), default: dflt,
          stored: stored, resolved: resolved
        };
      });
      if (typeof ctx.onSaved !== "function" && harnessFallbackSaved) {
        const key = selectionContextKey(selectionFor(S.scope));
        if (harnessFallbackSaved.key === key) {
          const h = harnessFallbackSaved.harness;
          out[h] = out[h] || {};
          M.SIZES.forEach(function (size) {
            const slot = harnessFallbackSaved.slots[size] || {};
            const resolved = tierFields(slot.resolved);
            const stored = slot.stored === null || slot.stored === undefined ? null : tierLeaf(slot.stored);
            const prev = out[h][size] || {};
            const prevEntry = allEntries.find(function (entry) {
              return entry && entry.key === "agents.tier" && entry.selectors &&
                entry.selectors.harness === h && entry.selectors.tier === size;
            }) || null;
            const ownLayer = globalReadsOwnTierLayer(prevEntry, S.scope);
            const fallbackSource = ownLayer
              ? (stored !== null ? "global" : (h !== "werk" && h !== "pi-rpc" && !sameTierFields(tierFields(resolved), tierFields(prevEntry && prevEntry.default)) ? "global" : "builtin"))
              : slotSource(S.scope, stored, prevEntry);
            out[h][size] = Object.assign({}, prev, {
              model: resolved.model, effort: resolved.effort, provider: resolved.provider,
              backend: resolved.backend || h, source: fallbackSource,
              default: prev.default || {}, stored: stored, resolved: resolved
            });
          });
        }
      }
      return out;
    };
    host.harnessMetadataAvailable = function () {
      const view = S.view;
      return Boolean(view && Array.isArray(view.nodes) && view.nodes.some(function (node) {
        return node && typeof node === "object" && Object.prototype.hasOwnProperty.call(node, "single_slot");
      }));
    };
    host.harnessAtomicUnsupported = function () {
      return harnessUnsupportedContexts.has(selectionContextKey(selectionFor(S.scope)));
    };
    function normalizeHarnessSlots(raw) {
      if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
      const out = {};
      for (const size of M.SIZES) {
        const slot = raw[size];
        if (!slot || typeof slot !== "object" || Array.isArray(slot)) return null;
        const stored = slot.stored === null || slot.stored === undefined ? null : cloneTier(slot.stored);
        if (slot.stored !== null && slot.stored !== undefined && stored === null) return null;
        const resolved = cloneTier(slot.resolved);
        if (resolved === null) return null;
        out[size] = { stored: stored, resolved: resolved };
      }
      return out;
    }
    function adaptHarnessEntries(harness, scope, slots) {
      const snap = ctx.snapshot ? ctx.snapshot() : null;
      const all = (snap && Array.isArray(snap.entries)) ? snap.entries : [];
      const bySize = {};
      all.forEach(function (entry) {
        if (!entry || entry.key !== "agents.tier" || !entry.selectors) return;
        if (entry.selectors.harness !== harness) return;
        const size = entry.selectors.tier;
        if (M.SIZES.indexOf(size) >= 0) bySize[size] = entry;
      });
      return M.SIZES.map(function (size) {
        const slot = slots[size];
        const stored = slot.stored === null ? null : tierLeaf(slot.stored);
        const resolved = tierLeaf(slot.resolved) || {};
        const sourceEntry = bySize[size];
        let entry;
        if (sourceEntry) {
          entry = Object.assign({}, sourceEntry, {
            selectors: Object.assign({}, sourceEntry.selectors || {}),
            layers: (Array.isArray(sourceEntry.layers) ? sourceEntry.layers : []).map(function (l) {
              return l && typeof l === "object" ? Object.assign({}, l) : l;
            })
          });
        } else {
          entry = {
            key: "agents.tier", selectors: { harness: harness, tier: size }, default: {}, value: {},
            source_scope: "builtin", source_bucket: "", conditional: false, layers: [],
            editable: true, disabled_reason: "", type: "object"
          };
        }
        entry.key = "agents.tier";
        entry.selectors = Object.assign({}, entry.selectors || {}, { harness: harness, tier: size });
        if (!entry.default || typeof entry.default !== "object") entry.default = {};
        if (!Array.isArray(entry.layers)) entry.layers = [];
        const previousLayer = entry.layers.find(function (l) { return l && l.scope === scope; }) || null;
        const wasLegacy = Boolean(previousLayer && previousLayer.legacy === true);
        const wasSelected = hasSelectedLeaf(previousLayer);
        const wasExplicitFallback = Boolean(previousLayer) && !wasLegacy && !wasSelected &&
          previousLayer.present === true && previousLayer.bucket !== harness;
        let layer = previousLayer;
        if (!layer) {
          layer = { scope: scope, bucket: harness, evaluated: true, status: stored !== null ? "override" : "default" };
          entry.layers.push(layer);
        }
        const resolvedLeaf = tierLeaf(resolved);
        if (stored !== null) {
          layer.selected = tierLeaf(stored);
          layer.value = resolvedLeaf || tierLeaf(stored);
          layer.present = true;
          layer.bucket = harness;
          delete layer.legacy;
        } else if (wasLegacy) {
          delete layer.selected;
          layer.value = (resolvedLeaf && Object.keys(resolvedLeaf).length ? resolvedLeaf : null) || tierLeaf(layer.value) || {};
          layer.present = true;
          layer.bucket = layer.bucket || "tiers";
          layer.legacy = true;
        } else if (wasExplicitFallback) {
          delete layer.selected;
          layer.value = (resolvedLeaf && Object.keys(resolvedLeaf).length ? resolvedLeaf : null) || tierLeaf(layer.value) || {};
          layer.present = true;
          delete layer.legacy;
        } else {
          delete layer.selected;
          delete layer.value;
          layer.present = false;
          if (layer.bucket === undefined) layer.bucket = harness;
          delete layer.legacy;
        }
        if (projectWinsContextualTier(entry, scope)) {
          const projectLayer = layerForScope(entry, "project");
          entry.value = tierLeaf(projectLayer && projectLayer.value) ||
            tierLeaf(projectLayer && projectLayer.selected) ||
            tierLeaf(sourceEntry && sourceEntry.value) || {};
          entry.source_scope = "project";
          entry.source_bucket = projectLayer && projectLayer.legacy === true
            ? harness : ((projectLayer && projectLayer.bucket) || harness);
          entry.source_inherited = false;
        } else {
          entry.value = resolved;
          if (stored !== null) {
            entry.source_scope = scope;
            entry.source_bucket = harness;
            entry.source_inherited = false;
          } else {
            const origin = inheritedOrigin(sourceEntry, scope);
            entry.source_scope = origin;
            const originScope = origin === "inherited" ? scope : origin;
            const originLayer = entry.layers.find(function (l) {
              return l && l.scope === originScope && (hasSelectedLeaf(l) || l.legacy || l.present === true);
            });
            entry.source_bucket = origin === "builtin" ? "" : (originLayer && originLayer.bucket) ||
              (sourceEntry && sourceEntry.source_bucket) || (origin === "inherited" ? "" : harness);
            entry.source_inherited = origin !== scope && origin !== "builtin";
          }
        }
        return entry;
      });
    }
    async function refreshAuthoritativeAfterAmbiguous(scope, selection, harness) {
      const selectionKey = selectionContextKey(selection);
      const stale = function () {
        return disposed || S.scope !== scope || selectionContextKey(selectionFor(S.scope)) !== selectionKey;
      };
      const snapResult = await call(snapshotQuery(selection));
      if (stale()) return { ok: false, stale: true };
      if (!snapResult.ok || !snapResult.json || !Array.isArray(snapResult.json.entries)) {
        return { ok: false, code: snapResult.code || "config_error", error: snapResult.error || "" };
      }
      const bySize = {};
      snapResult.json.entries.forEach(function (entry) {
        if (!entry || entry.key !== "agents.tier" || !entry.selectors) return;
        if (entry.selectors.harness !== harness || M.SIZES.indexOf(entry.selectors.tier) < 0) return;
        bySize[entry.selectors.tier] = entry;
      });
      if (!M.SIZES.every(function (size) { return bySize[size]; })) {
        return { ok: false, code: "config_error", error: "" };
      }
      const entries = M.SIZES.map(function (size) { return bySize[size]; });
      const authoritative = {};
      M.SIZES.forEach(function (size) {
        const entry = bySize[size];
        if (globalReadsOwnTierLayer(entry, scope)) {
          const global = globalTierSlot(entry, harness);
          authoritative[size] = { stored: global.stored, resolved: global.resolved, source: global.source };
          return;
        }
        const stored = selectedLeafForScope(entry, scope);
        authoritative[size] = {
          stored: stored,
          resolved: tierFields(entry.value),
          source: slotSource(scope, stored, entry)
        };
      });
      if (typeof ctx.onSaved === "function") {
        try {
          ctx.onSaved({ entry: entries[0], affected_entries: entries }, scope);
        } catch (error) {
          return { ok: false, code: "config_error", error: "" };
        }
      } else {
        const fallbackSlots = {};
        M.SIZES.forEach(function (size) {
          const item = authoritative[size];
          fallbackSlots[size] = {
            stored: item.stored === null ? null : tierLeaf(item.stored),
            resolved: tierFields(item.resolved)
          };
        });
        harnessFallbackSaved = { key: selectionKey, harness: harness, slots: fallbackSlots };
      }
      try {
        await loadScope(scope, false, stale);
        if (stale()) return { ok: true, authoritative: authoritative };
        await refresh();
      } catch (error) {
        return { ok: false, code: "config_error", error: transportMessage(error) };
      }
      return { ok: true, authoritative: authoritative };
    }
    // saveHarnessTiers sends ONE atomic POST /api/config/harness-tiers for the
    // active scope from the modal's captured draft/reset/provider intent,
    // adapts all four stored/resolved pairs to the settings snapshot contract,
    // then reloads this graph's authoritative base so a clean scope updates.
    host.saveHarnessTiers = async function (harness, intent) {
      if (!editable) return { ok: false, error: tr("js.settings.error.forbidden") };
      if (S.saving) return { ok: false, error: "" };
      if (!intent || typeof intent !== "object") return { ok: false, error: tr("js.settings.error.invalid_request") };
      const scope = S.scope;
      const selection = selectionFor(scope);
      const selectionKey = selectionContextKey(selection);
      if (harnessUnsupportedContexts.has(selectionKey)) {
        return { ok: false, unsupported: true, error: tr("js.settings.error.upgrade_required") };
      }
      const slotsMap = intent.slots || {}, resetsMap = intent.resets || {};
      const editedMap = intent.edited || {}, providerMap = intent.providerTouched || {};
      const storedMap = intent.stored || {};
      const requestKey = selectionKey + "\u0002" + harness;
      S.saving = true;
      renderDock();
      let authoritative = null;
      const failResult = function (result) {
        if (authoritative) result.authoritative = authoritative;
        return result;
      };
      try {
        if (harnessAmbiguousRequests.has(requestKey)) {
          const refreshed = await refreshAuthoritativeAfterAmbiguous(scope, selection, harness);
          if (refreshed.stale) return { ok: false, stale: true };
          if (!refreshed.ok) {
            const why = refreshed.error || tr(codeKey(refreshed.code || "config_error"));
            toast(why, "bad");
            return { ok: false, error: why, code: refreshed.code };
          }
          if (disposed || S.scope !== scope || selectionContextKey(selectionFor(S.scope)) !== selectionKey) {
            return { ok: false, stale: true };
          }
          authoritative = refreshed.authoritative || null;
        }
        if (disposed) return { ok: false, stale: true };
        const slotsPayload = {};
        for (const size of M.SIZES) {
          const draft = slotsMap[size] || {};
          let stored = null;
          if (authoritative && authoritative[size]) {
            stored = authoritative[size].stored === null ? null : tierLeaf(authoritative[size].stored);
          } else if (Object.prototype.hasOwnProperty.call(storedMap, size)) {
            const storedRaw = storedMap[size];
            stored = storedRaw && typeof storedRaw === "object" ? tierLeaf(storedRaw) : null;
          }
          const reset = Boolean(resetsMap[size]);
          const edited = Boolean(editedMap[size]);
          if (reset || (stored === null && !edited)) {
            slotsPayload[size] = { action: "reset" };
          } else if (!edited) {
            const action = { action: "set" };
            ["backend", "model", "effort", "provider"].forEach(function (key) {
              if (Object.prototype.hasOwnProperty.call(stored, key)) action[key] = stored[key];
            });
            slotsPayload[size] = action;
          } else {
            const action = {
              action: "set", backend: harness,
              model: String(draft.model == null ? "" : draft.model).trim(),
              effort: String(draft.effort == null ? "" : draft.effort).trim()
            };
            if (harness === "werk" && providerMap[size]) action.provider = String(draft.provider == null ? "" : draft.provider).trim();
            slotsPayload[size] = action;
          }
        }
        const request = Object.assign({}, selection, { harness: harness, slots: slotsPayload });
        const result = await call("/api/config/harness-tiers", request);
        if (disposed || S.scope !== scope || selectionContextKey(selectionFor(S.scope)) !== selectionKey) {
          return { ok: false, stale: true };
        }
        if (!result.ok) {
          if (result.transport) {
            harnessAmbiguousRequests.add(requestKey);
            const why = failText(result);
            toast(why, "bad");
            return failResult({ ok: false, transport: true, error: why, status: result.status });
          }
          if (result.status === 404 || result.status === 405) {
            harnessUnsupportedContexts.add(selectionKey);
            harnessAmbiguousRequests.delete(requestKey);
            const why = result.error || tr("js.settings.error.upgrade_required");
            toast(why, "bad");
            return failResult({ ok: false, unsupported: true, status: result.status, error: why });
          }
          harnessAmbiguousRequests.delete(requestKey);
          const why = failText(result);
          toast(why, "bad");
          return failResult({ ok: false, error: why, code: result.code, status: result.status });
        }
        const normalized = normalizeHarnessSlots(result.json && result.json.slots);
        if (!normalized) {
          harnessAmbiguousRequests.add(requestKey);
          const why = tr("js.settings.error.config_error");
          toast(why, "bad");
          return failResult({ ok: false, error: why });
        }
        harnessAmbiguousRequests.delete(requestKey);
        let refreshFailed = false;
        if (typeof ctx.onSaved === "function") {
          try {
            const adapted = adaptHarnessEntries(harness, scope, normalized);
            ctx.onSaved({ entry: adapted[0], affected_entries: adapted }, scope);
          } catch (error) { refreshFailed = true; }
        } else {
          harnessFallbackSaved = { key: selectionKey, harness: harness, slots: normalized };
        }
        const staleAfterSave = function () {
          return disposed || S.scope !== scope || selectionContextKey(selectionFor(S.scope)) !== selectionKey;
        };
        try {
          await loadScope(scope, false, staleAfterSave);
          if (staleAfterSave()) return { ok: true, savedButRefreshFailed: refreshFailed };
          const refreshedView = await refresh();
          if (!refreshedView) refreshFailed = true;
        } catch (error) { refreshFailed = true; }
        if (disposed) return { ok: true, savedButRefreshFailed: refreshFailed };
        if (staleAfterSave()) return { ok: true, savedButRefreshFailed: refreshFailed };
        if (refreshFailed) {
          renderAll();
          const why = tr("js.settings.transfer.refresh_error");
          toast(why, "warn");
          return { ok: true, savedButRefreshFailed: true, message: why };
        }
        toast(G.text("js.settings.tier_routing.harness.saved", "Built-in harness tiers saved ({0})", harness), "ok");
        return { ok: true, savedButRefreshFailed: false };
      } finally {
        if (S.saving) {
          S.saving = false;
          if (!disposed) renderDock();
        }
      }
    };
    host.isBundleEditing = function (name, legacy) {
      const active = bundleModal.activeBundle();
      return Boolean(active && active.name === name && Boolean(active.legacy) === Boolean(legacy));
    };
    host.onModalStateChange = function () {
      const active = bundleModal.activeBundle();
      body.querySelectorAll(".bm-row").forEach(function (r) {
        r.classList.toggle("bm-selected", Boolean(active && r.dataset.bundleRow === active.name && (r.dataset.legacyProject === "1") === Boolean(active.legacy)));
      });
      body.querySelectorAll(".term.bundle").forEach(function (t) {
        t.classList.toggle("sel", Boolean(active && t.dataset.bundle === active.name && (t.dataset.legacyProject === "1") === Boolean(active.legacy)));
      });
    };

    const floating = window.WsTierInspector.floating(host);

    // Keep the graph's native horizontal scroll contract while allowing a
    // mouse to pan its background. Foreground controls retain their own
    // pointer behavior, and touch remains the browser's native swipe path.
    const panBlocked = ".node, .brow, .term, .tcube, .port, .pin, .whit, .dlg, button, select, option, input, textarea, a, .insp, .colhd, .sublbl, [role=\"listbox\"], [role=\"option\"]";
    let pan = null, suppressPanClickUntil = 0, suppressPanClickTarget = null;
    function clearPan(e) {
      if (!pan || (e && e.pointerId !== pan.pointerId)) return;
      const current = pan;
      pan = null;
      current.gscroll.classList.remove("tr-gscroll-panning");
      if (current.moved && e && e.type === "pointerup") {
        suppressPanClickUntil = Date.now() + 500;
        suppressPanClickTarget = current.gscroll;
      } else if (e && (e.type === "pointercancel" || e.type === "lostpointercapture")) {
        suppressPanClickUntil = 0;
        suppressPanClickTarget = null;
      }
      if (e && typeof current.gscroll.hasPointerCapture === "function" && current.gscroll.hasPointerCapture(current.pointerId)) {
        try { current.gscroll.releasePointerCapture(current.pointerId); } catch (error) { /* pointer already gone */ }
      }
    }
    function cancelPan(e) {
      if (!pan) {
        suppressPanClickUntil = 0;
        suppressPanClickTarget = null;
        return;
      }
      clearPan(e);
    }
    function panMove(e) {
      if (!pan || e.pointerId !== pan.pointerId) return;
      const dx = e.clientX - pan.startX, dy = e.clientY - pan.startY;
      if (!pan.active && (Math.abs(dx) >= 4 || Math.hypot(dx, dy) >= 4)) {
        pan.active = true;
        pan.moved = true;
        pan.gscroll.classList.add("tr-gscroll-panning");
        try { pan.gscroll.setPointerCapture(pan.pointerId); } catch (error) { /* synthetic pointer or pointer already gone */ }
      }
      if (pan.active) {
        e.preventDefault();
        pan.gscroll.scrollLeft = pan.startScrollLeft - dx;
        pan.gscroll.scrollTop = pan.startScrollTop - dy;
      }
    }
    function panDown(e) {
      const downGscroll = e.target.closest && e.target.closest(".gscroll");
      if (suppressPanClickUntil && (downGscroll !== suppressPanClickTarget || (e.target.closest && e.target.closest(panBlocked)))) {
        suppressPanClickUntil = 0;
        suppressPanClickTarget = null;
      }
      if (e.button !== 0 || (e.pointerType !== "mouse" && e.pointerType !== "pen")) return;
      const gscroll = e.target.closest && e.target.closest(".gscroll");
      if (!gscroll || !body.contains(gscroll) || (gscroll.scrollWidth <= gscroll.clientWidth && gscroll.scrollHeight <= gscroll.clientHeight) || e.target.closest(panBlocked)) return;
      if (e.target === gscroll) {
        const rect = gscroll.getBoundingClientRect();
        if (e.clientX < rect.left || e.clientX >= rect.left + gscroll.clientWidth || e.clientY < rect.top || e.clientY >= rect.top + gscroll.clientHeight) return;
      }
      pan = { gscroll: gscroll, pointerId: e.pointerId, startX: e.clientX, startY: e.clientY, startScrollLeft: gscroll.scrollLeft, startScrollTop: gscroll.scrollTop, active: false, moved: false };
    }
    function panClick(e) {
      if (!suppressPanClickUntil) return;
      if (Date.now() > suppressPanClickUntil || !suppressPanClickTarget || !e.target.closest || e.target.closest(".gscroll") !== suppressPanClickTarget) {
        suppressPanClickUntil = 0;
        suppressPanClickTarget = null;
        return;
      }
      suppressPanClickUntil = 0;
      suppressPanClickTarget = null;
      e.preventDefault();
      e.stopPropagation();
    }
    function lostPanCapture(e) { clearPan(e); }
    body.addEventListener("pointerdown", panDown);
    window.addEventListener("pointermove", panMove);
    window.addEventListener("pointerup", clearPan);
    window.addEventListener("pointercancel", cancelPan);
    body.addEventListener("click", panClick, true);
    body.addEventListener("lostpointercapture", lostPanCapture);

    // ---- rendering
    function reconcileModeSelection() {
      const w = wfUI();
      if (!S.view || !w) return;
      if (S.selected && S.selected.type === "node" && typeof w.isTierNodeVisibleInView === "function" && !w.isTierNodeVisibleInView(S.view, S.selected.name, S.modeFilter)) {
        S.selected = null;
        floating.close(true);
      }
      if (S.hover && typeof w.isTierFocusVisible === "function" && !w.isTierFocusVisible(S.view, S.hover, S.modeFilter)) {
        S.hover = null;
      }
      if (S.pinEdge && typeof w.isTierEdgeKeyVisible === "function" && !w.isTierEdgeKeyVisible(S.view, S.pinEdge, S.modeFilter)) {
        S.pinEdge = null;
      }
    }
    function setModeFilter(next) {
      const w = wfUI();
      if (!w || typeof w.normalizeTierModeFilter !== "function") return;
      const mode = w.normalizeTierModeFilter(next, S.modeFilter);
      if (mode === S.modeFilter) return;
      S.modeFilter = mode;
      hideTip();
      reconcileModeSelection();
      renderAll();
    }
    function renderModeFilter() {
      const w = wfUI();
      if (unsupported || !S.view || !w || typeof w.renderTierModeFilterBar !== "function") {
        modeFilterBar.replaceChildren();
        modeFilterBar.hidden = true;
        return;
      }
      w.renderTierModeFilterBar({
        container: modeFilterBar,
        view: S.view,
        active: S.modeFilter,
        t: tr,
        onChange: setModeFilter,
        doc: document
      });
    }
    function renderAll() { if (disposed) return; renderHeader(); renderModeFilter(); renderLegend(); renderBody(); renderDock(); }
    function renderHeader() {
      const focused = head.contains(document.activeElement) ? document.activeElement : null;
      titleLine.replaceChildren();
      groupControls.replaceChildren();
      if (!unsupported) {
        const ident = el("span", "tr-scope-ident");
        ident.dataset.tierScopeIdent = S.scope;
        ident.tabIndex = 0;
        ident.title = tr("js.settings.tier_routing.prec.hint");
        ident.append(document.createTextNode(S.scope === "project"
          ? (ctx.workspaceName ? tr("js.settings.tier_routing.header.project", ctx.workspaceName) : tr("js.settings.tier_routing.prec.project"))
          : tr("js.settings.tier_routing.header.global")));
        const info = el("span", "tr-prec-i", "ⓘ");
        info.setAttribute("aria-hidden", "true");
        ident.append(info);
        titleLine.append(ident);
      }
      titleLine.append(el("code", "skey", ctx.entry.key));
      const savePath = (S.view && S.view.path) || ctx.snapshotPath || "";
      if (!unsupported && savePath) {
        const path = el("code", "tr-scope-path", savePath);
        path.dataset.tierSavePath = "1";
        path.title = savePath;
        titleLine.append(path);
      }
      if (!unsupported && S.scope === "project" && M.norm(S.scopes.project.cur) !== null) {
        const badge = el("span", "scope-badge over");
        badge.dataset.state = "override";
        badge.dataset.tierAttention = "override";
        badge.append(el("i"), el("span", "", tr("js.settings.tier_routing.scope.override")));
        titleLine.append(badge);
      }
      if (!unsupported && S.scope === "global" && S.view && S.view.project_override) {
        const badge = el("span", "scope-badge over soft");
        badge.dataset.tierShadowed = "1";
        badge.dataset.tierAttention = "shadowed";
        badge.title = tr("js.settings.tier_routing.scope.shadowed_hint");
        badge.append(el("i"), el("span", "", tr("js.settings.tier_routing.scope.shadowed", projectLabel())));
        titleLine.append(badge);
      }
      status.className = "status" + (S.view && S.view.error ? " bad" : "");
      status.textContent = S.view && S.view.error ? tr("js.settings.tier_routing.invalid", S.view.error) : "";
      titleLine.append(status);
      const acts = el("div", "tr-head-acts");
      acts.hidden = unsupported;
      titleLine.append(acts);
      if (unsupported) return;
      if (!editable) {
        const canGlobal = Boolean(ctx.canOpenScope && ctx.canOpenScope("global"));
        const canProject = Boolean(ctx.canOpenScope && ctx.canOpenScope("project"));
        const canSwitch = ctx.scope === "builtin" && Boolean(ctx.openScope) && (canGlobal || canProject);
        const jumpScope = S.scope === "project" && canProject ? "project" : (canGlobal ? "global" : "project");
        const add = btn("btn ghost tr-add-group" + (canSwitch ? " tr-add-group-ro" : ""), tr("js.settings.tier_routing.group.new"), canSwitch ? function () {
          try { sessionStorage.setItem(NEW_GROUP_KEY, jumpScope); } catch (error) { /* storage may be unavailable */ }
          try {
            if (ctx.openScope(jumpScope, { openGroup: true }) !== false) return;
          } catch (error) { /* failed navigation expires the handoff */ }
          try { sessionStorage.removeItem(NEW_GROUP_KEY); } catch (error) { /* storage may be unavailable */ }
        } : null);
        if (canSwitch) {
          add.title = tr("js.settings.tier_routing.group.new_hint", jumpScope === "project" ? projectLabel() : tr("js.settings.tier_routing.scope.global"));
        } else {
          add.disabled = true;
          add.title = ctx.lockText || tr("js.settings.tier_routing.read_only");
        }
        const roNav = el("div", "ro-nav");
        groupControls.append(add);
        roNav.append(el("span", "hint", tr(canSwitch ? "js.settings.tier_routing.read_only_discover" : "js.settings.tier_routing.read_only")));
        if (canSwitch && canGlobal) {
          const gbtn = btn("btn ghost tr-open-scope", tr("js.settings.tier_routing.open_scope", tr("js.settings.tier_routing.scope.global")), function () { ctx.openScope("global"); });
          gbtn.dataset.tierOpenScope = "global";
          roNav.append(gbtn);
        }
        if (canSwitch && canProject) {
          const pbtn = btn("btn ghost tr-open-scope", tr("js.settings.tier_routing.open_scope", projectLabel()), function () { ctx.openScope("project"); });
          pbtn.dataset.tierOpenScope = "project";
          roNav.append(pbtn);
        }
        acts.append(roNav);
      } else {
        const add = btn("btn ghost tr-add-group", tr("js.settings.tier_routing.group.new"), function () { select({ type: "newgroup" }); });
        add.disabled = !S.view;
        groupControls.append(add);
      }
      if (ctx.openTransfer) {
        const transfer = btn("btn ghost tr-transfer", tr("js.settings.transfer.shortcut"), function () {
          ctx.openTransfer("export", ["tier_routing", "fixed_tiers"], transfer);
        });
        transfer.dataset.tierTransfer = "1";
        acts.append(transfer);
      }
      const reloadModelsButton = btn("btn ghost tr-reload-models", tr("js.settings.tier_routing.reload_models"), reloadModels);
      reloadModelsButton.dataset.tierReloadModels = "1";
      if (S.modelReload === "loading") {
        reloadModelsButton.textContent = tr("js.settings.tier_routing.reload_models.loading");
        reloadModelsButton.title = tr("js.settings.tier_routing.reload_models.loading");
        reloadModelsButton.disabled = true;
        reloadModelsButton.setAttribute("aria-busy", "true");
      } else if (S.modelReload === "success") {
        reloadModelsButton.textContent = tr("js.settings.tier_routing.reload_models.success");
        reloadModelsButton.title = tr("js.settings.tier_routing.reload_models.success");
      } else if (S.modelReload === "error") {
        reloadModelsButton.textContent = tr("js.settings.tier_routing.reload_models.error");
        reloadModelsButton.title = tr("js.settings.tier_routing.reload_models.error");
      } else {
        reloadModelsButton.title = tr("js.settings.tier_routing.reload_models_hint");
      }
      acts.append(reloadModelsButton);
      if (editable) {
        const project = S.scope === "project", has = resetEligible(sc());
        const reset = btn("btn ghost reset-scope", tr(project ? "js.settings.tier_routing.reset_project" : "js.settings.tier_routing.reset_all"), resetScope);
        reset.disabled = !has;
        reset.title = has ? tr(project ? "js.settings.tier_routing.reset_project.hint" : "js.settings.tier_routing.reset_all.hint") : tr(project ? "js.settings.tier_routing.reset_project.none" : "js.settings.tier_routing.reset_all.none");
        reset.dataset.tierReset = project ? "project" : "global";
        acts.append(reset);
      }
      // Async init may replace the focused control after Transfer dismisses.
      if (focused && !focused.isConnected) {
        const replacement = Array.from(head.querySelectorAll("button")).find(function (node) {
          return node.textContent === focused.textContent && JSON.stringify(node.dataset) === JSON.stringify(focused.dataset);
        });
        if (replacement) replacement.focus();
      }
    }
    function renderLegend() {
      // Owner directive: the destination filter/legend row is removed.
      // Hover preview still works via focusTarget on graph cards/terminals;
      // clicking a terminal no longer pins a destination filter.
      legendBar.replaceChildren();
      legendBar.hidden = true;
    }
    function note(text, cls, role) {
      const n = el("p", "note " + cls, text);
      n.setAttribute("role", role);
      return n;
    }
    function renderBody() {
      hideTip();
      if (disposed) return;
      const oldScroll = body.querySelector(".gscroll");
      const scrollLeft = oldScroll ? oldScroll.scrollLeft : 0;
      const scrollTop = oldScroll ? oldScroll.scrollTop : 0;
      if (dragController) { S.late = false; dragController.cancel(); }
      floating.close(true);
      body.replaceChildren();
      if (observer) { observer.disconnect(); observer = null; }
      if (unsupported) {
        body.append(G.unsupportedBanner(pageScope, projectLabel(), ctx));
        return;
      }
      if (S.loadError) {
        body.append(note(tr(codeKey(S.loadError)), "bad", "alert"), btn("btn", tr("js.settings.tier_routing.retry"), init));
        return;
      }
      if (S.loading || !S.view) {
        const skeleton = el("div", "skel");
        for (let i = 0; i < 6; i++) skeleton.append(el("i"));
        body.append(skeleton, note(tr("js.settings.tier_routing.loading"), "", "status"));
        return;
      }
      const view = S.view, wrap = el("div", "stage-wrap"), main = el("div", "main");
      if (sc().notice) main.append(note(sc().notice, "bad", "alert"));
      if (S.scope === "project" && view.inherits && M.norm(sc().cur) === null) main.append(note(tr("js.settings.tier_routing.inherit_note"), "info", "status"));
      if (view.collisions && view.collisions.length) main.append(note(tr("js.settings.tier_routing.collisions") + " " + view.collisions.join("; "), "", "status"));
      if (S.scope === "project" && view.bare) main.append(G.bareCard(host));
      const scroller = G.graph(host);
      main.append(scroller, window.WsTierBundleMatrix.render(host, false));
      if (S.scope === "project" && view.bundles.some(function (b) { return b.legacy_project; })) main.append(window.WsTierBundleMatrix.render(host, true));
      if (S.scope === "project" && view.global_error) main.append(note(view.global_error, "bad", "alert"));
      wrap.append(main);
      if (!editable) wrap.querySelectorAll(".bare select, .bare .x").forEach(function (c) { c.disabled = true; });
      body.append(wrap);
      scroller.scrollLeft = scrollLeft;
      scroller.scrollTop = scrollTop;
      if (S.selected) floating.open();
      requestAnimationFrame(function () { if (disposed) return; G.drawWires({ root: card, S: S, displayView: host.displayView }); applyFocus(); flash(); floating.position(); });
      if (typeof ResizeObserver === "function") {
        observer = new ResizeObserver(function () { requestAnimationFrame(function () { G.drawWires({ root: card, S: S, displayView: host.displayView }); }); });
        observer.observe(scroller.querySelector(".graph"));
      }
    }
    function flash() {
      if (!S.flash) return;
      const key = typeof CSS !== "undefined" && CSS.escape ? CSS.escape(S.flash) : S.flash.replace(/["\\]/g, "\\$&");
      const n = body.querySelector('[data-node="' + key + '"]');
      if (n) { n.classList.remove("flash"); void n.offsetWidth; n.classList.add("flash"); }
      S.flash = "";
    }
    function focusOf() { return S.hover || (S.pinDest ? { type: "dest", dest: S.pinDest } : S.pinEdge ? { type: "edge", key: S.pinEdge } : (S.selected && S.selected.type !== "newgroup" ? S.selected : null)); }
    function applyFocus() {
      if (S.view) G.applyFocus({ root: card, S: S, displayView: host.displayView }, focusOf());
      renderTrace();
    }
    function renderTrace() {
      traceEl.replaceChildren(el("span", "tlbl", tr("js.settings.tier_routing.trace_caller")));
      const view = displayView(S.view);
      const routes = view ? M.routesFor(view, focusOf()) : [];
      if (!routes.length) {
        traceEl.append(el("span", "hint", S.view && S.view.error ? tr("js.settings.tier_routing.trace_invalid") : tr("js.settings.tier_routing.trace_none")));
        return;
      }
      const lines = el("div", "tlines");
      routes.forEach(function (route) { const line = el("div", "tline"); line.append(G.routeChips(route, "", view)); lines.append(line); });
      traceEl.append(lines);
    }
    function renderDock() {
      dock.replaceChildren();
      if (unsupported) {
        dock.hidden = true;
        traceEl.hidden = true;
        return;
      }
      dock.hidden = false;
      traceEl.hidden = false;
      const s = sc(), changed = dirty(S.scope), rawCount = M.diffCount(M.norm(s.cur), M.norm(s.saved)), count = changed ? Math.max(1, rawCount) : rawCount;
      const bar = el("div", "dirty" + (changed ? " on" : ""));
      const info = el("span", "dinfo");
      const where = S.scope === "global" ? tr("js.settings.tier_routing.scope.global") : projectLabel();
      if (changed) info.append(el("i", "pulse"), el("b", "", tr("js.settings.tier_routing.dock.changes", count)), el("span", "dim dl", s.label ? " · " + s.label : ""));
      else info.append(el("span", "dim", tr("js.settings.tier_routing.dock.saved", where, s.revision || "…")));
      bar.append(info, el("span", "sp"));
      if (editable) {
        const undoBtn = btn("btn ghost tr-undo", tr("js.settings.tier_routing.dock.undo") + (s.undo.length ? " (" + s.undo.length + ")" : ""), undo, tr("js.settings.tier_routing.dock.undo_hint"));
        undoBtn.disabled = !s.undo.length;
        const discardBtn = btn("btn ghost tr-discard", tr("js.settings.tier_routing.dock.discard"), discard, tr("js.settings.tier_routing.dock.discard_hint"));
        discardBtn.disabled = S.saving || (!changed && !s.notice);
        const saveBtn = btn("btn pri tr-save", S.saving ? tr("js.settings.tier_routing.dock.saving") : tr("js.settings.tier_routing.save"), function () { save(); });
        saveBtn.disabled = !changed || S.saving || !!(S.view && S.view.error);
        if (S.view && S.view.error && changed) saveBtn.title = tr("js.settings.tier_routing.dock.invalid_hint");
        bar.append(undoBtn, discardBtn, saveBtn);
      }
      dock.append(bar);
      renderTrace();
      updateDockFloat();
      card.style.setProperty("--dock-h", dock.offsetHeight + "px");
    }
    // The save bar only floats while the dirty capsule would otherwise rest
    // below the .scontent fold; once the 1px bottom sentinel becomes visible
    // the bar docks flat in its natural slot. The capsule height is identical
    // in both states, so the handoff never jumps the scroll (0-dH).
    function updateDockFloat() {
      if (disposed) return;
      dock.classList.toggle("tr-dock-float", !unsupported && !dock.hidden && dirty(S.scope) && !sentinelVisible);
    }
    function toast(text, kind, withUndo) {
      if (disposed) return;
      toastBox.replaceChildren(el("span", "", text));
      toastBox.className = "toast on " + (kind || "");
      if (withUndo) toastBox.append(btn("btn ghost", tr("js.settings.tier_routing.dock.undo"), function () { undo(); toastBox.className = "toast"; }));
      clearTimeout(toastTimer);
      toastTimer = setTimeout(function () { toastBox.className = "toast"; }, kind === "bad" ? 5200 : 3200);
    }

    // Keep each dirty graph paired with the revision it was edited from.
    card.wsRefreshAfterTransfer = async function (preserveInputs) {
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
    };

    // ---- input
    function focusTarget(target) {
      if (!target || !target.closest) return null;
      const whit = target.closest(".whit[data-key]");
      const pin = target.closest("[data-tier-pin]");
      const n = target.closest("[data-node]"), r = target.closest("[data-bare]");
      const term = target.closest(".term[data-id]");
      return whit ? { type: "edge", key: whit.dataset.key }
        : pin ? { type: "pin", owner: pin.dataset.pinOwner, tier: pin.dataset.pinTier, io: pin.dataset.pinIo }
        : n ? { type: "node", name: n.dataset.node }
        : r ? { type: "bare", size: r.dataset.bare }
        : term ? { type: "terminal", id: term.dataset.id } : null;
    }
    function togglePinEdge(key) {
      if (!key) return;
      S.pinDest = null;
      S.pinEdge = S.pinEdge === key ? null : key;
      applyFocus();
    }
    body.addEventListener("mouseover", function (e) {
      if (!S.drag) setHover(focusTarget(e.target));
      showTip(e);
    });
    body.addEventListener("mouseleave", function () { setHover(null); });
    body.addEventListener("pointerover", showTip);
    card.addEventListener("pointerdown", dismissTip, true);
    card.addEventListener("click", dismissTip, true);
    window.addEventListener("scroll", hideTip, true);
    window.addEventListener("resize", hideTip);
    body.addEventListener("focusin", function (e) {
      if (!S.drag) setHover(focusTarget(e.target));
    });
    body.addEventListener("focusout", function (e) {
      if (!S.drag) setHover(focusTarget(e.relatedTarget));
    });
    body.addEventListener("click", function (e) {
      const whit = e.target.closest(".whit[data-key]");
      if (whit && !S.drag) { togglePinEdge(whit.dataset.key); return; }
      const n = !editable && e.target.closest("[data-node]");
      if (n && !S.drag) toggleNode(n.dataset.node);
      const b = e.target.closest("[data-bundle]");
      if (b && !S.drag) { host.openBundleModal(b.dataset.bundle, { legacy: b.dataset.legacyProject === "1" }); return; }
      const term = e.target.closest(".term[data-id]");
      if (term && !term.dataset.bundle && !S.drag) {
        const hid = term.dataset.id && term.dataset.id.indexOf("h:") === 0 ? term.dataset.id.slice(2) : "";
        if (hid && M.BUILTIN_HARNESSES && M.BUILTIN_HARNESSES.indexOf(hid) >= 0) host.openHarnessModal(hid);
      }
    });
    body.addEventListener("keydown", function (e) {
      if (S.drag || (e.key !== "Enter" && e.key !== " ")) return;
      const n = e.target.closest && e.target.closest("[data-node]");
      const b = e.target.closest && e.target.closest("[data-bundle]");
      const term = e.target.closest && e.target.closest(".term[data-id]");
      if (b && e.target === b) { e.preventDefault(); b.click(); }
      else if (term && !term.dataset.bundle && e.target === term) {
        const hid = term.dataset.id && term.dataset.id.indexOf("h:") === 0 ? term.dataset.id.slice(2) : "";
        if (hid && M.BUILTIN_HARNESSES && M.BUILTIN_HARNESSES.indexOf(hid) >= 0) { e.preventDefault(); host.openHarnessModal(hid); }
      }
      else if (n) { e.preventDefault(); toggleNode(n.dataset.node); }
    });
    function onKey(e) {
      if (!card.isConnected) { dispose(); return; }
      if (document.querySelector("dialog.settings-transfer[open], dialog.bm-dialog[open]") || bundleModal.isOpen()) return;
      if (e.key === "Escape" && !e.defaultPrevented && !e.isComposing && !S.drag && (S.selected || S.pinDest || S.pinEdge)) {
        e.preventDefault();
        e.stopPropagation();
        const cb = window.WsSettingsCombobox;
        if (cb && cb.closeActive && cb.closeActive()) return;
        if (S.selected) select(null);
        else { S.pinDest = null; S.pinEdge = null; applyFocus(); }
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "z" && editable && !(e.target.closest && e.target.closest("input, select, textarea"))) { e.preventDefault(); undo(); }
    }
    function onAccountChanged(event) {
      if (disposed) return;
      const detail = event && event.detail;
      if (!detail || !Array.isArray(detail.disabled_harnesses)) return;
      policyNames = normalizeDisabled(detail.disabled_harnesses);
      Object.keys(S.scopes).forEach(function (key) {
        const s = S.scopes[key];
        if (s && s.base) applyPolicyToView(s.base, policyNames);
      });
      if (S.view) applyPolicyToView(S.view, policyNames);
      if (S.drag) S.late = true;
      else { renderAll(); if (S.selected && S.view) floating.open(); }
    }
    const accountDocs = [];
    try {
      if (window.parent && window.parent !== window && window.parent.document) accountDocs.push(window.parent.document);
    } catch (error) { /* cross-origin parent: fall back to this document */ }
    if (typeof document !== "undefined" && document && accountDocs.indexOf(document) < 0) accountDocs.push(document);
    accountDocs.forEach(function (doc) {
      if (doc && typeof doc.addEventListener === "function") doc.addEventListener("ws-account-changed", onAccountChanged);
    });
    function dispose() {
      if (disposed) return;
      disposed = true;
      accountDocs.forEach(function (doc) {
        if (doc && typeof doc.removeEventListener === "function") doc.removeEventListener("ws-account-changed", onAccountChanged);
      });
      if (unsubscribeReload) unsubscribeReload();
      tip.dispose();
      window.removeEventListener("scroll", hideTip, true);
      window.removeEventListener("resize", hideTip);
      body.removeEventListener("pointerdown", panDown);
      window.removeEventListener("pointermove", panMove);
      window.removeEventListener("pointerup", clearPan);
      window.removeEventListener("pointercancel", cancelPan);
      body.removeEventListener("click", panClick, true);
      body.removeEventListener("lostpointercapture", lostPanCapture);
      if (dragController) dragController.cancel();
      floating.close(true);
      bundleModal.dispose();
      if (observer) observer.disconnect();
      if (dockObserver) dockObserver.disconnect();
      if (dockSentinel) dockSentinel.disconnect();
      if (lifetime) lifetime.disconnect();
      clearTimeout(toastTimer);
      window.removeEventListener("keydown", onKey, true);
      window.removeEventListener("pagehide", dispose);
    }
    window.addEventListener("keydown", onKey, true);
    window.addEventListener("pagehide", dispose);
    if (typeof MutationObserver === "function") {
      // Settings replaces its section subtree; detach global listeners in the
      // same mutation delivery, including when the session frame is removed.
      lifetime = new MutationObserver(function () { if (!card.isConnected) dispose(); });
      lifetime.observe(document.body, { childList: true, subtree: true });
    }
    if (typeof ResizeObserver === "function") {
      dockObserver = new ResizeObserver(function () { card.style.setProperty("--dock-h", dock.offsetHeight + "px"); });
      dockObserver.observe(dock);
    }
    if (typeof IntersectionObserver === "function") {
      // The sentinel marks the card bottom; while it stays out of the .scontent
      // viewport the dirty bar floats, and the first visible frame docks it.
      dockSentinel = new IntersectionObserver(function (entries) {
        for (const entry of entries) sentinelVisible = entry.isIntersecting;
        updateDockFloat();
      }, { root: card.closest(".scontent") || null, threshold: 0 });
      dockSentinel.observe(sentinelEl);
    }
    dragController = window.WsTierDrag.attach(host);
    renderAll();
    init();
    return card;
  }

  window.WsSettingsTierRouting = { render: render };
})();
