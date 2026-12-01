// Tier routing editor (agent.tier_routing) for the settings page.
//
// The pointer DAG is drawn from the daemon's description of the graph
// (GET /api/config/tier-routing): every node's edges, depth, inbound
// references and per-size traces come from the daemon's own graph and
// resolver, so this page never re-implements resolution. An edit becomes a
// draft the daemon previews (POST .../preview) before it can be saved through
// /api/config/set, which validates again; a cycle or the hop limit shows
// inline and leaves the stored graph in force. The graph has two scopes: the
// global one (every worktree) and the project's own, which replaces the
// global one wholesale and alone may hold the `bare` size pointers. A project
// that stores nothing inherits the global graph; its first edit silently
// copies that graph into an override (undoable), and "reset" stages unsetting
// the override, which a save commits. A save carries the revision of the
// scope's own file, and the daemon refuses it once that file has changed
// (another tab saved meanwhile). Drafts live in this page only; nothing is
// stored in the browser but the caller harness (best effort).
//
// Modules: -model (pure helpers), -graph (DOM), -drag, -inspector.
(function () {
  "use strict";

  const M = window.WsTierModel, G = window.WsTierGraph;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn;
  const CALLER_KEY = "ws.settings.tierCaller";
  const NEW_GROUP_KEY = "ws.settings.tierNewGroup";

  async function call(path, body) {
    const opts = { credentials: "same-origin", cache: "no-store" };
    if (body !== undefined) {
      Object.assign(opts, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
    }
    let response, json = null;
    try { response = await fetch(path, opts); } catch (error) { return { ok: false, code: "config_error", error: "" }; }
    try { json = await response.json(); } catch (error) { /* an older daemon answers plain text */ }
    if (response.ok && json) return { ok: true, json };
    const failure = json && json.error;
    return { ok: false, code: failure && failure.code || (response.status === 404 ? "upgrade_required" : "config_error"), error: failure && failure.message || "" };
  }
  // The daemon's error codes the settings page has a message for; any other
  // code (a stale revision names itself in the daemon's message) reads as a
  // plain config error.
  const KNOWN = { config_error: 1, forbidden: 1, invalid_context: 1, invalid_request: 1, scope_unsupported: 1, target_not_found: 1, upgrade_required: 1 };
  const codeKey = (code) => "js.settings.error." + (KNOWN[code] ? code : "config_error");
  const failText = (result) => result.error || tr(codeKey(result.code));
  function storedCaller() {
    try { return localStorage.getItem(CALLER_KEY) || ""; } catch (error) { return ""; }
  }

  function render(ctx) {
    const editable = !!ctx.editable;
    const callerState = ctx.callerState || {};
    let triedSessionFallback = false;
    const sessionCaller = callerState.manual ? "" : ctx.sessionHarness || "";
    const blank = function () { return { saved: null, revision: "", cur: null, undo: [], label: "", base: null, notice: "" }; };
    const S = {
      scope: ctx.scope === "project" ? "project" : "global", harness: callerState.manual || sessionCaller || storedCaller(), view: null, loading: true, loadError: "",
      scopes: { global: blank(), project: blank() }, hover: null, selected: null, bundleDraft: null, drag: null,
      seq: 0, cseq: 0, saving: false, switching: false, groupInput: false, flash: "", late: false
    };
    const sc = () => S.scopes[S.scope];
    const card = el("section", "sgroup tr-card");
    card.dataset.configKey = ctx.entry.key;
    card.dataset.tierRouting = "1";
    const head = el("div", "tr-head"), status = el("span", "status");
    status.setAttribute("role", "status");
    const titleLine = el("div", "title-line");
    titleLine.append(el("b", "klabel title", ctx.label), el("code", "skey", ctx.entry.key), status);
    const scopeBar = el("div", "bar scope-bar"), toolBar = el("div", "bar tool-bar");
    head.append(titleLine, el("p", "kdesc", ctx.description), scopeBar, toolBar);
    const body = el("div", "body"), dock = el("div", "dock"), toastBox = el("div", "toast");
    toastBox.setAttribute("role", "status");
    card.append(head, body, dock, toastBox);
    let observer = null, toastTimer = 0;

    // ---- the draft
    const dirty = (scope) => !M.same(M.norm(S.scopes[scope].cur), M.norm(S.scopes[scope].saved));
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
      if (!editable || !S.view || S.saving || S.switching) return;
      const s = sc();
      s.undo.push({ cur: M.clone(s.cur), label: s.label });
      const routing = ensureCur();
      fn(routing);
      M.normalize(S.view, routing);
      s.label = label;
      S.flash = flash || (S.selected && S.selected.type === "node" ? S.selected.name : "");
      refresh();
    }
    function undo() {
      const s = sc();
      if (S.saving || S.switching || !s.undo.length) return;
      const u = s.undo.pop();
      s.cur = u.cur;
      s.label = u.label;
      refresh();
    }
    async function discard() {
      const s = sc();
      if (S.saving || S.switching || (!s.notice && !dirty(S.scope))) return;
      if (s.notice) {
        S.saving = true;
        renderDock();
        try { await loadScope(S.scope, true); }
        catch (error) { toast(error.message, "bad"); }
        S.saving = false;
        await refresh();
        return;
      }
      s.undo.push({ cur: M.clone(s.cur), label: s.label });
      s.cur = M.clone(s.saved);
      s.label = "";
      refresh();
    }
    // reset stages dropping the scope's whole value: a project then inherits
    // the global graph, the global scope the packaged defaults. Save commits.
    function resetScope() {
      const s = sc();
      if (S.saving || S.switching || M.norm(s.cur) === null) return;
      s.undo.push({ cur: M.clone(s.cur), label: s.label });
      s.cur = null;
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
    const selection = (scope) => ({ scope: scope, target: "", context: { worktree: "", session: "" } });
    function query(scope) {
      return "/api/config/tier-routing?scope=" + scope + "&harness=" + encodeURIComponent(S.harness || "");
    }
    // loadScope reads a scope's stored graph and its description; fresh also
    // restarts the draft from the stored value.
    async function loadScope(scope, fresh, stale) {
      const result = await call(query(scope));
      if (!result.ok) throw Object.assign(new Error(result.error), { code: result.code });
      if (stale && stale()) return null;
      const s = S.scopes[scope];
      s.base = result.json;
      if (fresh) {
        s.saved = result.json.stored || null;
        s.revision = result.json.revision || "";
        s.cur = M.clone(s.saved);
        s.undo = [];
        s.label = "";
        s.notice = "";
      }
      if (!triedSessionFallback && sessionCaller && !result.json.harnesses.includes(sessionCaller) && S.harness === sessionCaller) {
        triedSessionFallback = true;
        S.harness = storedCaller();
        return loadScope(scope, fresh, stale);
      }
      S.harness = result.json.harness;
      return result.json;
    }
    function consumePendingNewGroup() {
      if (!editable) return false;
      try {
        const pending = sessionStorage.getItem(NEW_GROUP_KEY);
        if (!pending) return false;
        sessionStorage.removeItem(NEW_GROUP_KEY);
        return pending === S.scope;
      } catch (error) {
        return false;
      }
    }
    async function init() {
      // Claim once before I/O; a failed load or another writable scope expires it.
      const pendingNewGroup = consumePendingNewGroup();
      S.loading = true;
      S.loadError = "";
      renderAll();
      try {
        await loadScope("global", true);
        await loadScope("project", true);
        if (!S.selected) S.selected = null;
        await refresh();
        if (pendingNewGroup) {
          S.groupInput = true;
          renderToolBar();
        }
      } catch (error) {
        S.loadError = error.code || "config_error";
        S.loading = false;
        renderAll();
      }
    }
    async function refresh() {
      const mine = ++S.seq, s = sc();
      let view = s.base;
      if (dirty(S.scope)) {
        const value = M.norm(s.cur);
        const result = await call("/api/config/tier-routing/preview", Object.assign(selection(S.scope), { harness: S.harness, value: value === null ? null : value }));
        if (mine !== S.seq) return true;
        if (!result.ok) { toast(failText(result), "bad"); return false; }
        view = result.json;
      }
      S.loading = false;
      S.view = view;
      if (S.selected?.type === "node" && !M.findNode(view, S.selected.name)) S.selected = null;
      if (S.selected?.type === "bundle") {
        const bundle = S.selected.legacy ? M.findBundle(view, S.selected.name) : M.findGlobalBundle(view, S.selected.name);
        if (!bundle || (S.selected.legacy && !bundle.legacy_project)) S.selected = null;
      }
      if (S.drag) S.late = true; else renderAll();
      return true;
    }
    async function save(rename) {
      const s = sc();
      if (S.saving || S.switching || !editable) return;
      S.saving = true;
      renderDock();
      const scope = S.scope, value = M.norm(s.cur);
      const request = Object.assign(selection(scope), { key: ctx.entry.key, selectors: {}, revision: s.revision || "" });
      if (value !== null) request.value = value;
      if (rename) request.bundle_rename = rename;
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
      // The other scope's description depends on this one (a project inherits
      // the global graph, the global view notes a project override): reread both.
      try { await Promise.all([loadScope(scope, true), loadScope(scope === "global" ? "project" : "global", false)]); } catch (error) { /* shown on the next load */ }
      S.saving = false;
      if (rename) S.selected = { type: "bundle", name: rename.to };
      const left = result.json.project_references_left || [];
      if (left.length) toast(tr("js.settings.tier_routing.matrix.rename_left", left.map(function (ref) { return (ref.node || "bare") + ":" + ref.selector; }).join(", ")), "warn");
      else toast(tr("js.settings.tier_routing.toast.saved", scope === "global" ? tr("js.settings.tier_routing.scope.global") : projectLabel(), s.revision), "ok");
      await refresh();
    }
    // A scope whose preview fails is not entered: the page stays on the scope
    // it was showing, so an edit never meets a view of the other scope.
    async function setScope(scope, selected) {
      if (S.scope === scope || S.switching || S.saving) return;
      const prior = { scope: S.scope, selected: S.selected, draft: S.bundleDraft };
      S.scope = scope;
      S.selected = selected || null;
      S.bundleDraft = null;
      S.hover = null;
      S.switching = true;
      const ok = await refresh();
      S.switching = false;
      if (ok === false) {
        S.scope = prior.scope;
        S.selected = prior.selected;
        S.bundleDraft = prior.draft;
        renderAll();
      }
    }
    async function setCaller(harness) {
      callerState.manual = harness;
      const mine = ++S.cseq;
      S.harness = harness;
      try { localStorage.setItem(CALLER_KEY, harness); } catch (error) { /* storage may be unavailable */ }
      try { await Promise.all(["global", "project"].map(function (k) { return loadScope(k, false, function () { return mine !== S.cseq; }); })); } catch (error) { /* shown on refresh */ }
      if (mine === S.cseq) refresh();
    }
    // The project config is not tied to one worktree, so the scope is named by
    // the plain word, not by a repository.
    function projectLabel() { return tr("js.settings.tier_routing.prec.project"); }

    // ---- selection, hover, drop
    function select(sel) {
      if (S.switching || S.saving) return;
      S.selected = sel;
      if (!sel || sel.type !== "newbundle") S.bundleDraft = null;
      renderBody();
      renderDock();
    }
    function toggleNode(name) { select(S.selected && S.selected.type === "node" && S.selected.name === name ? null : { type: "node", name: name }); }
    function setHover(focus) {
      if (JSON.stringify(focus) === JSON.stringify(S.hover)) return;
      S.hover = focus;
      applyFocus();
    }
    function newBundle() {
      if (!editable || S.scope !== "global" || S.saving || S.switching) return;
      S.bundleDraft = { name: "", slots: {} };
      select({ type: "newbundle" });
    }
    function applyDrop(src, res) {
      if (S.saving || S.switching) return;
      const name = src.type === "node" ? src.name : tr("js.settings.tier_routing.bare.title") + " " + src.size;
      const pointer = res.ptr || tr("js.settings.tier_routing.chip.caller");
      if (src.type === "node") edit(tr("js.settings.tier_routing.edit.pointer", src.name, pointer), function (r) { M.setPtr(r, src.name, "*", res.ptr); }, src.name);
      else setBare(src.size, res.ptr);
      toast(tr("js.settings.tier_routing.drop.done", name, pointer), "ok", true);
    }
    const groupControls = el("div", "tr-group-controls");
    const host = {
      groupControls: groupControls,
      S: S, root: card, editable: editable, edit: edit, toast: toast, select: select, setBare: setBare, setHover: setHover,
      newBundle: newBundle,
      editGlobal: function (name) {
        if (editable) setScope("global", name ? { type: "bundle", name: name } : null);
        else if (ctx.openScope && ctx.canOpenScope && ctx.canOpenScope("global")) ctx.openScope("global");
      },
      canEditGlobal: editable || Boolean(ctx.openScope && ctx.canOpenScope && ctx.canOpenScope("global")),
      renameBundle: function (from, to) {
        if (editable && S.scope === "global" && !S.switching && sc().cur && Object.hasOwn(sc().cur.bundles || {}, from)) save({ from: from, to: to });
      },
      toggleNode: toggleNode, applyDrop: applyDrop,
      afterDrag: function () { if (S.late) { S.late = false; renderAll(); } }
    };

    // ---- rendering
    function renderAll() { renderStatus(); renderScopeBar(); renderToolBar(); renderBody(); renderDock(); }
    function renderStatus() {
      const v = S.view;
      status.className = "status" + (v ? (v.error ? " bad" : " ok") : "");
      if (!v) { status.textContent = ""; return; }
      const depth = v.nodes.reduce(function (m, n) { return Math.max(m, n.depth); }, 1);
      status.textContent = v.error ? tr("js.settings.tier_routing.invalid", v.error) : tr("js.settings.tier_routing.valid", depth, v.max_hops);
    }
    function seg(items, value, pick, label) {
      const group = el("div", "seg");
      group.setAttribute("role", "group");
      group.setAttribute("aria-label", label);
      items.forEach(function (it) {
        const b = btn("", "", function () { pick(it.value); });
        b.append(el("span", "", it.label));
        if (it.dot) b.append(el("i", "dot-dirty"));
        b.setAttribute("aria-pressed", String(it.value === value));
        b.dataset.value = it.value;
        group.append(b);
      });
      return group;
    }
    function renderScopeBar() {
      scopeBar.replaceChildren();
      const proj = S.scopes.project, over = M.norm(proj.cur) !== null;
      const box = el("div", "scope-box");
      box.append(el("span", "blbl", tr("js.settings.tier_routing.scope.label")), seg([
        { value: "global", label: tr("js.settings.tier_routing.scope.global"), dot: dirty("global") },
        { value: "project", label: projectLabel(), dot: dirty("project") }
      ], S.scope, setScope, tr("js.settings.tier_routing.scope.label")));
      scopeBar.append(box);
      let badge;
      if (S.scope === "project") {
        badge = el("span", "scope-badge " + (over ? "over" : "inh"));
        badge.dataset.state = over ? "override" : "inherit";
        badge.append(el("i"), el("span", "", tr(over ? "js.settings.tier_routing.scope.override" : "js.settings.tier_routing.scope.inherit")));
      } else {
        badge = el("span", "scope-badge glob");
        badge.dataset.state = "global";
        badge.append(el("i"), el("span", "", tr("js.settings.tier_routing.scope")));
      }
      scopeBar.append(badge);
      if (S.scope === "global" && proj.saved) {
        const soft = el("span", "scope-badge over soft", "");
        soft.append(el("i"), el("span", "", tr("js.settings.tier_routing.scope.shadowed", projectLabel())));
        soft.title = tr("js.settings.tier_routing.scope.shadowed_hint");
        soft.dataset.tierShadowed = "1";
        scopeBar.append(soft);
      }
      const prec = el("span", "prec");
      prec.title = tr("js.settings.tier_routing.prec.hint");
      const activeProject = S.scope === "project" && over, activeGlobal = !activeProject;
      [["js.settings.tier_routing.prec.project", activeProject, false], ["js.settings.tier_routing.prec.global", activeGlobal, false], ["js.settings.tier_routing.prec.base", true, true]].forEach(function (c, i) {
        if (i) prec.append(el("span", "prec-arr", "›"));
        prec.append(el("span", "prec-step" + (c[1] ? " on" : "") + (c[2] ? " base" : ""), tr(c[0])));
      });
      scopeBar.append(prec);
      if (editable) {
        const project = S.scope === "project", has = M.norm(sc().cur) !== null;
        const reset = btn("btn ghost reset-scope", tr(project ? "js.settings.tier_routing.reset_project" : "js.settings.tier_routing.reset_all"), resetScope);
        reset.disabled = !has;
        reset.title = has ? tr(project ? "js.settings.tier_routing.reset_project.hint" : "js.settings.tier_routing.reset_all.hint") : tr(project ? "js.settings.tier_routing.reset_project.none" : "js.settings.tier_routing.reset_all.none");
        reset.dataset.tierReset = project ? "project" : "global";
        scopeBar.append(el("span", "sp"), reset);
      }
    }
    function renderToolBar() {
      toolBar.replaceChildren();
      groupControls.replaceChildren();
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
        toolBar.append(roNav);
      } else if (S.groupInput) {
        const form = el("form", "grp-form"), mainRow = el("div", "grp-main"), input = el("input", "inp mono"), err = el("span", "grp-err");
        err.setAttribute("role", "alert");
        input.type = "text";
        input.maxLength = 32;
        input.placeholder = tr("js.settings.tier_routing.group.placeholder");
        input.setAttribute("aria-label", tr("js.settings.tier_routing.group.placeholder"));
        const targetSel = el("select", "sel mono grp-target");
        targetSel.setAttribute("aria-label", tr("js.settings.tier_routing.group.initial_target"));
        const callerOpt = el("option", "", tr("js.settings.tier_routing.group.target_caller", S.view ? S.view.harness : ""));
        callerOpt.value = "";
        targetSel.append(callerOpt);
        const hGroup = document.createElement("optgroup");
        hGroup.label = tr("js.settings.tier_routing.group.harnesses");
        const harnesses = M.PALETTE.concat((S.view && S.view.harnesses ? S.view.harnesses : []).filter(function (h) {
          return M.PALETTE.indexOf(h) < 0 && h !== "pi";
        }));
        harnesses.forEach(function (h) {
          const o = el("option", "", h + ".*");
          o.value = h + ".*";
          hGroup.append(o);
        });
        targetSel.append(hGroup);
        if (S.view && S.view.bundles && S.view.bundles.length) {
          const bGroup = document.createElement("optgroup");
          bGroup.label = tr("js.settings.tier_routing.group.bundles");
          S.view.bundles.forEach(function (b) {
            const o = el("option", "", b.name);
            o.value = M.bundleTarget(b);
            bGroup.append(o);
          });
          targetSel.append(bGroup);
        }
        const hint = el("p", "grp-hint");
        function syncHint() {
          const v = targetSel.value, h = S.view ? S.view.harness : "";
          if (!v) hint.textContent = tr(S.scope === "project" ? "js.settings.tier_routing.group.caller_project_hint" : "js.settings.tier_routing.group.caller_hint", h);
          else hint.textContent = tr("js.settings.tier_routing.group.target_hint", v);
        }
        targetSel.addEventListener("change", syncHint);
        syncHint();
        const ok = btn("btn pri", tr("js.settings.tier_routing.group.add"));
        ok.type = "submit";
        mainRow.append(input, targetSel, ok, btn("btn ghost", tr("js.settings.tier_routing.cancel"), function () { S.groupInput = false; renderToolBar(); }), err);
        form.append(mainRow, hint);
        form.addEventListener("submit", function (ev) {
          ev.preventDefault();
          const name = input.value.trim(), why = S.view ? window.WsTierInspector.slug(host, name) : "";
          if (why) { err.textContent = why; input.focus(); return; }
          const ptr = targetSel.value;
          S.groupInput = false;
          S.selected = { type: "node", name: name };
          edit(tr("js.settings.tier_routing.edit.add_group", name), function (r) { M.setPtr(r, name, "*", ptr); }, name);
        });
        toolBar.append(form);
        setTimeout(function () { if (input.isConnected) input.focus(); }, 0);
      } else {
        const add = btn("btn ghost tr-add-group", tr("js.settings.tier_routing.group.new"), function () { S.groupInput = true; renderToolBar(); });
        add.disabled = !S.view;
        groupControls.append(add);
      }
      const view = S.view;
      if (view) {
        const callerBox = el("div", "caller");
        callerBox.append(el("span", "blbl", tr("js.settings.tier_routing.caller")), seg(view.harnesses.map(function (h) { return { value: h, label: h }; }), view.harness, setCaller, tr("js.settings.tier_routing.caller")));
        callerBox.title = tr("js.settings.tier_routing.caller_hint", view.harness);
        callerBox.querySelectorAll("button").forEach(function (b) { b.dataset.tierCaller = b.dataset.value; });
        toolBar.append(callerBox);
      }
      const legend = el("div", "legend");
      [["default", "js.settings.tier_routing.legend.default"], ["user", "js.settings.tier_routing.legend.user"], ["exc", "js.settings.tier_routing.legend.exception"], ["bundle", "js.settings.tier_routing.legend.bundle"], ["fall", "js.settings.tier_routing.legend.caller"]].forEach(function (p) {
        const item = el("span", "lg " + p[0]);
        item.append(el("i"), el("span", "", tr(p[1])));
        legend.append(item);
      });
      toolBar.append(legend);
    }
    function note(text, cls, role) {
      const n = el("p", "note " + cls, text);
      n.setAttribute("role", role);
      return n;
    }
    function renderBody() {
      body.replaceChildren();
      if (observer) { observer.disconnect(); observer = null; }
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
      const view = S.view, wrap = el("div", "stage-wrap" + (S.selected ? " has-insp" : "")), main = el("div", "main");
      if (sc().notice) main.append(note(sc().notice, "bad", "alert"));
      if (S.scope === "project" && view.inherits && M.norm(sc().cur) === null) main.append(note(tr("js.settings.tier_routing.inherit_note"), "info", "status"));
      if (view.collisions && view.collisions.length) main.append(note(tr("js.settings.tier_routing.collisions") + " " + view.collisions.join("; "), "", "status"));
      if (S.scope === "project" && view.bare) main.append(G.bareCard(host));
      const scroller = G.graph(host);
      main.append(scroller, G.bundleMatrix(host, false));
      if (S.scope === "project" && view.bundles.some(function (b) { return b.legacy_project; })) main.append(G.bundleMatrix(host, true));
      if (S.scope === "project" && view.global_error) main.append(note(view.global_error, "bad", "alert"));
      if (S.selected && S.selected.type !== "node") wrap.classList.add("has-bundle-insp");
      wrap.append(main);
      if (S.selected) wrap.append(window.WsTierInspector.render(host));
      if (!editable) wrap.querySelectorAll(".bare select, .bare .x").forEach(function (c) { c.disabled = true; });
      body.append(wrap);
      requestAnimationFrame(function () { G.drawWires(body, S.view); applyFocus(); flash(); });
      if (typeof ResizeObserver === "function") {
        observer = new ResizeObserver(function () { requestAnimationFrame(function () { G.drawWires(body, S.view); }); });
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
    function focusOf() { return S.hover || (S.selected && S.selected.type !== "newbundle" ? S.selected : null); }
    function applyFocus() {
      const wrap = body.querySelector(".stage-wrap");
      if (wrap && S.view) G.applyFocus(wrap, S.view, focusOf());
      renderTrace();
    }
    function renderTrace() {
      const trace = dock.querySelector(".trace");
      if (!trace) return;
      trace.replaceChildren(el("span", "tlbl", tr("js.settings.tier_routing.trace_caller", S.view ? S.view.harness : "")));
      const routes = S.view ? M.routesFor(S.view, focusOf()) : [];
      if (!routes.length) {
        trace.append(el("span", "hint", S.view && S.view.error ? tr("js.settings.tier_routing.trace_invalid") : tr("js.settings.tier_routing.trace_none")));
        return;
      }
      const lines = el("div", "tlines");
      routes.forEach(function (route) { const line = el("div", "tline"); line.append(G.routeChips(route, "")); lines.append(line); });
      trace.append(lines);
    }
    function renderDock() {
      dock.replaceChildren();
      const s = sc(), changed = dirty(S.scope), count = M.diffCount(M.norm(s.cur), M.norm(s.saved));
      dock.append(el("div", "trace"));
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
      card.style.setProperty("--dock-h", dock.offsetHeight + "px");
    }
    function toast(text, kind, withUndo) {
      toastBox.replaceChildren(el("span", "", text));
      toastBox.className = "toast on " + (kind || "");
      if (withUndo) toastBox.append(btn("btn ghost", tr("js.settings.tier_routing.dock.undo"), function () { undo(); toastBox.className = "toast"; }));
      clearTimeout(toastTimer);
      toastTimer = setTimeout(function () { toastBox.className = "toast"; }, kind === "bad" ? 5200 : 3200);
    }

    // ---- input
    function focusTarget(target) {
      const n = target.closest("[data-node]"), r = target.closest("[data-bare]");
      const term = target.closest(".term[data-id]");
      return n ? { type: "node", name: n.dataset.node }
        : r ? { type: "bare", size: r.dataset.bare }
        : term ? { type: "terminal", id: term.dataset.id } : null;
    }
    body.addEventListener("mouseover", function (e) {
      if (!S.drag) setHover(focusTarget(e.target));
    });
    body.addEventListener("mouseleave", function () { setHover(null); });
    body.addEventListener("focusin", function (e) {
      if (!S.drag) setHover(focusTarget(e.target));
    });
    body.addEventListener("focusout", function (e) {
      if (!S.drag) setHover(e.relatedTarget ? focusTarget(e.relatedTarget) : null);
    });
    body.addEventListener("click", function (e) {
      const b = e.target.closest("[data-bundle]");
      if (b && !S.drag) select({ type: "bundle", name: b.dataset.bundle, legacy: b.dataset.legacyProject === "1" });
    });
    body.addEventListener("keydown", function (e) {
      const n = e.target.closest && e.target.closest("[data-node]");
      const b = e.target.closest && e.target.closest("[data-bundle]");
      if (b && e.target === b && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); b.click(); }
      if (n && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); toggleNode(n.dataset.node); }
    });
    function onKey(e) {
      if (!card.isConnected) { window.removeEventListener("keydown", onKey); return; }
      if (e.key === "Escape" && !e.defaultPrevented && !S.drag && S.selected) select(null);
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "z" && editable && !(e.target.closest && e.target.closest("input, select, textarea"))) { e.preventDefault(); undo(); }
    }
    window.addEventListener("keydown", onKey);
    if (typeof ResizeObserver === "function") new ResizeObserver(function () { card.style.setProperty("--dock-h", dock.offsetHeight + "px"); }).observe(dock);
    window.WsTierDrag.attach(host);
    renderAll();
    init();
    return card;
  }

  window.WsSettingsTierRouting = { render: render };
})();
