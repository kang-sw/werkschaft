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
// Modules: -model, -bundle-ops, -graph, -bundle-matrix, -bundle-modal, -tip, -drag, -inspector, -state, -actions.
(function () {
  "use strict";

  const M = window.WsTierModel, G = window.WsTierGraph;
  const ST = window.WsSettingsTierRoutingState, AC = window.WsSettingsTierRoutingActions;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn;
  const NEW_GROUP_KEY = ST.NEW_GROUP_KEY, codeKey = ST.codeKey, wfUI = ST.wfUI;

  function render(ctx) {
    const pageSel = ctx.selection || { scope: ctx.scope || "global", target: "", context: { worktree: "", session: "" } };
    const pageCtx = pageSel.context || { worktree: "", session: "" };
    const pageScope = ctx.scope || pageSel.scope || "global";
    const unsupported = pageScope === "repo" || pageScope === "session";
    const editable = !!ctx.editable && !unsupported && pageScope !== "builtin";
    const globalWorktree = ctx.globalContextWorktree || pageCtx.worktree || "";
    const blank = function () { return { saved: null, revision: "", cur: null, pendingRename: null, undo: [], label: "", base: null, notice: "" }; };
    const initModeFilter = (function () {
      const w = wfUI();
      const snap = typeof ctx.workflowSnapshot === "function" ? ctx.workflowSnapshot() : (typeof ctx.snapshot === "function" ? ctx.snapshot() : null);
      return w && typeof w.defaultTierModeFilter === "function" ? w.defaultTierModeFilter(snap) : "all";
    })();
    const S = {
      scope: pageScope === "project" ? "project" : "global", view: null, loading: !unsupported, loadError: "",
      scopes: { global: blank(), project: blank() }, hover: null, pinDest: null, pinEdge: null, selected: null, drag: null,
      modeFilter: initModeFilter,
      seq: 0, saving: false, flash: "", late: false, modelReload: ""
    };
    // Inspector choices that are not routing yet, kept outside its DOM because
    // every graph edit rebuilds it: incomplete concrete input and chosen modes by
    // pointer, and nodes whose size exceptions are open with none stored.
    const inspectorState = { pending: new Map(), expanded: new Set() };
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
    const groupControls = el("div", "tr-group-controls");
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
      if (!anchor || S.drag) { tip.hide(); return; }
      const node = S.view && M.findNode(S.view, anchor.dataset.node);
      node ? tip.show(node, anchor) : tip.hide();
    }
    let observer = null, dockObserver = null, dockSentinel = null, sentinelVisible = false, lifetime = null, toastTimer = 0, dragController = null;

    const rt = {
      ctx: ctx, pageSel: pageSel, pageCtx: pageCtx, pageScope: pageScope,
      unsupported: unsupported, editable: editable, globalWorktree: globalWorktree,
      S: S, inspectorState: inspectorState, policyNames: null, disposed: false,
      harnessUnsupportedContexts: new Set(),
      card: card, body: body, groupControls: groupControls, hideTip: hideTip,
      renderAll: renderAll, renderHeader: renderHeader, renderBody: renderBody, renderDock: renderDock,
      applyFocus: applyFocus, reconcileModeSelection: reconcileModeSelection, toast: toast,
      state: null, actions: null
    };
    const st = ST.create(rt);
    rt.state = st;
    const actions = AC.create(rt);
    rt.actions = actions;
    const host = actions.host, bundleModal = actions.bundleModal, floating = actions.floating;
    const sc = st.sc, dirty = st.dirty, resetEligible = st.resetEligible, resetScope = st.resetScope;
    const undo = st.undo, discard = st.discard, save = st.save, projectLabel = st.projectLabel, reloadModels = st.reloadModels;
    const select = actions.select, toggleNode = actions.toggleNode, setHover = actions.setHover;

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
    function renderAll() { if (rt.disposed) return; renderHeader(); renderModeFilter(); renderLegend(); renderBody(); renderDock(); }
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
      if (rt.disposed) return;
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
        body.append(note(tr(codeKey(S.loadError)), "bad", "alert"), btn("btn", tr("js.settings.tier_routing.retry"), st.init));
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
      requestAnimationFrame(function () { if (rt.disposed) return; G.drawWires({ root: card, S: S, displayView: host.displayView }); applyFocus(); flash(); floating.position(); });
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
      const view = st.displayView(S.view);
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
      if (rt.disposed) return;
      dock.classList.toggle("tr-dock-float", !unsupported && !dock.hidden && dirty(S.scope) && !sentinelVisible);
    }
    function toast(text, kind, withUndo) {
      if (rt.disposed) return;
      toastBox.replaceChildren(el("span", "", text));
      toastBox.className = "toast on " + (kind || "");
      if (withUndo) toastBox.append(btn("btn ghost", tr("js.settings.tier_routing.dock.undo"), function () { undo(); toastBox.className = "toast"; }));
      clearTimeout(toastTimer);
      toastTimer = setTimeout(function () { toastBox.className = "toast"; }, kind === "bad" ? 5200 : 3200);
    }

    card.wsRefreshAfterTransfer = st.refreshAfterTransfer;

    // ---- input
    function focusTarget(target) {
      if (!target || !target.closest) return null;
      const whit = target.closest(".whit[data-key]");
      const seg = target.closest(".tseg[data-tier-grab]"), own = seg && seg.closest("[data-id]");
      const n = target.closest("[data-node]"), r = target.closest("[data-bare]");
      const term = target.closest(".term[data-id]");
      return whit ? { type: "edge", key: whit.dataset.key }
        : own ? { type: "pin", owner: own.dataset.id, tier: seg.dataset.tierGrab, io: "out" }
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
      if (rt.disposed) return;
      const detail = event && event.detail;
      if (!detail || !Array.isArray(detail.disabled_harnesses)) return;
      rt.policyNames = st.normalizeDisabled(detail.disabled_harnesses);
      Object.keys(S.scopes).forEach(function (key) {
        const s = S.scopes[key];
        if (s && s.base) st.applyPolicyToView(s.base, rt.policyNames);
      });
      if (S.view) st.applyPolicyToView(S.view, rt.policyNames);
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
      if (rt.disposed) return;
      rt.disposed = true;
      accountDocs.forEach(function (doc) {
        if (doc && typeof doc.removeEventListener === "function") doc.removeEventListener("ws-account-changed", onAccountChanged);
      });
      st.disposeReload();
      tip.dispose();
      window.removeEventListener("scroll", hideTip, true);
      window.removeEventListener("resize", hideTip);
      actions.disposePan();
      if (dragController) dragController.cancel();
      floating.close(true);
      bundleModal.dispose();
      if (observer) observer.disconnect();
      if (dockObserver) dockObserver.disconnect();
      if (dockWriteHandle && typeof dockWriteHandle.cancel === "function") { dockWriteHandle.cancel(); dockWriteHandle = null; }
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
    var dockWriteHandle = null;
    if (typeof ResizeObserver === "function") {
      var lastDockH = -1, pendingDockH = -1, dockWriteQueued = false;
      var dockJob = { owner: "settings-tiers-dock", key: "dock-h" };
      function applyDockH() {
        dockWriteQueued = false;
        dockWriteHandle = null;
        if (!card.isConnected || pendingDockH < 0) return;
        card.style.setProperty("--dock-h", pendingDockH + "px");
      }
      dockObserver = new ResizeObserver(function (entries) {
        var entry = entries && entries[0];
        if (!entry) return;
        var box = entry.borderBoxSize && entry.borderBoxSize[0];
        var raw = box && typeof box.blockSize === "number" ? box.blockSize : (entry.contentRect && typeof entry.contentRect.height === "number" ? entry.contentRect.height : NaN);
        if (!isFinite(raw)) return;
        var h = Math.round(raw);
        if (h === lastDockH) return;
        lastDockH = h;
        pendingDockH = h;
        if (typeof window.wsWritePhase === "function") {
          dockWriteHandle = window.wsWritePhase(applyDockH, dockJob);
        } else if (!dockWriteQueued) {
          dockWriteQueued = true;
          if (typeof queueMicrotask === "function") queueMicrotask(applyDockH);
          else Promise.resolve().then(applyDockH);
        }
      });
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
    st.init();
    return card;
  }

  window.WsSettingsTierRouting = { render: render };
})();
