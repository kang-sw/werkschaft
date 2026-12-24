// Tier routing editor: anchored floating inspectors and group creation form.
// Pointer builders and panel lifecycle helpers live in dashboard-settings-tiers-inspector-helpers.js.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const TB = window.WsTierBadges;
  const H = window.WsTierInspectorHelpers;
  const tr = (...args) => window.wsT(...args);
  const say = (key, fallback, ...args) => G.text(key, fallback, ...args);
  const el = G.el, btn = G.btn, dispToken = G.dispToken;
  const { SCOPE_HINT_ID, disposePanel, ctl, slug, overriddenSizes, pointerState, forget, modeControl, pointerRows, bundleFirst } = H;

  // exceptions puts the size rows behind a switch. Stored exceptions keep it on;
  // turning it off with any stored asks first, then clears them as one edit.
  function exceptions(host, node) {
    const held = host.inspectorState, sizes = overriddenSizes(node);
    const on = sizes.length > 0 || held.expanded.has(node.name);
    const head = el("div", "tr-exc-hd"), title = el("div", "sect-hd");
    title.append(el("b", "", tr("js.settings.tier_routing.exceptions")), el("span", "dim", tr("js.settings.tier_routing.insp.exc_hint")));
    const toggle = ctl(btn("tr-switch", "", function () {
      if (!on) {
        held.expanded.add(node.name);
        host.refreshInspector();
      } else if (sizes.length) {
        confirm.hidden = false;
        cancel.focus({ preventScroll: true });
      } else {
        forgetSizes();
        host.refreshInspector();
      }
    }), "exc:switch");
    toggle.setAttribute("role", "switch");
    toggle.setAttribute("aria-checked", String(on));
    toggle.setAttribute("aria-label", tr("js.settings.tier_routing.exceptions"));
    toggle.dataset.tierExceptions = "1";
    head.append(title, toggle);
    function forgetSizes() {
      M.SIZES.forEach(function (size) { held.pending.delete(node.name + "\n" + size); });
      held.expanded.delete(node.name);
    }
    const confirm = el("div", "tr-exc-confirm"), acts = el("div", "tr-exc-acts");
    const question = say("js.settings.tier_routing.insp.exc_confirm", "Turning this off clears the stored exceptions ({0}).", sizes.map(M.sh).join(", "));
    confirm.hidden = true;
    confirm.setAttribute("role", "group");
    confirm.setAttribute("aria-label", question);
    const cancel = ctl(btn("btn ghost", tr("js.settings.tier_routing.cancel"), function () {
      confirm.hidden = true;
      toggle.focus({ preventScroll: true });
    }), "exc:cancel");
    const ok = ctl(btn("btn danger tr-exc-clear", say("js.settings.tier_routing.insp.exc_confirm_ok", "Clear and turn off"), function () {
      host.edit(say("js.settings.tier_routing.edit.clear_exceptions", "{0}: clear size exceptions", node.name), function (r) {
        M.SIZES.forEach(function (size) { M.clearSel(r, node.name, size); });
        forgetSizes();
      });
    }), "exc:clear");
    acts.append(cancel, ok);
    confirm.append(el("p", "", question), acts);
    const out = [head, confirm];
    if (on) M.SIZES.forEach(function (size) {
      const st = pointerState(host, node, size), row = el("div", "erow"), line = el("div", "erow-hd");
      row.dataset.exception = size;
      const sz = el("span", "sz big tier-sz");
      sz.append(G.tierIcon(size));
      line.append(sz, modeControl(host, node, size, st));
      row.append(line, ...pointerRows(host, node, size, st));
      out.push(row);
    });
    return out;
  }

  function nodePanel(host, box, head, close, node) {
    const view = host.S.view;
    const single = M.nodeIsSingleSource(node);
    const kindKey = single ? "" : node.kind === "role" ? "js.settings.tier_routing.kind.role" : node.kind === "user" ? "js.settings.tier_routing.kind.user" : "js.settings.tier_routing.kind.group";
    head.append(el("b", "mono iname", single ? G.roleTitle(node) : node.name));
    if (single) {
      head.append(el("span", "tag single-tag", say("js.settings.tier_routing.single_source.tag", "Single source")));
    } else {
      head.append(el("span", "tag" + (node.kind === "user" ? " mine" : ""), tr(kindKey)));
      if (node.size) {
        const sz = el("span", "sz tier-sz");
        sz.append(G.tierIcon(node.size));
        head.append(sz);
      }
    }
    head.append(el("span", "sp"), close);
    box.append(head);
    const description = G.roleDescription(node);
    if (description) box.append(el("p", "playbook-description", description));
    const body = el("div", "insp-body");
    if (node.defaults && node.defaults["*"]) body.append(el("p", "hint", tr("js.settings.tier_routing.default_was", dispToken(node.defaults["*"]))));
    const star = pointerState(host, node, "*"), starHead = el("div", "tr-ptr-hd"), starMode = modeControl(host, node, "*", star);
    starHead.append(el("div", "sect-lbl", tr("js.settings.tier_routing.target")));
    if (starMode) starHead.append(starMode);
    body.append(starHead, ...pointerRows(host, node, "*", star));
    if (host.editable && host.S.scope === "project" && window.WsTierPins) {
      const hint = el("p", "hint tr-cx-scope", say("js.settings.tier_routing.insp.concrete.global_only", "Concrete models are set in Global scope."));
      hint.id = SCOPE_HINT_ID;
      if (host.canEditGlobal) hint.append(ctl(btn("btn ghost tr-open-scope", tr("js.settings.tier_routing.open_scope", tr("js.settings.tier_routing.scope.global")), function () { host.editGlobal(""); }), "scope:global"));
      body.append(hint);
    }
    if (!single && star.mode !== "concrete") {
      const starDec = M.decode(star.pointer, view);
      const noneOk = node.kind === "user" || !(node.defaults && node.defaults["*"]);
      if (starDec.kind === "none" || starDec.kind === "caller") {
        const bypass = el("div", "tr-bare-bypass"), row = el("label", "tr-bare-bypass-row");
        const check = ctl(el("input", "tr-bare-bypass-chk"), "*:bypass");
        check.type = "checkbox";
        check.dataset.tierBareBypass = "1";
        check.checked = !noneOk || starDec.kind === "caller";
        check.disabled = !noneOk || !host.editable;
        check.addEventListener("change", function () {
          const pointer = check.checked ? "@caller.*" : "";
          host.edit(tr("js.settings.tier_routing.edit.pointer", node.name, pointer || tr("js.settings.tier_routing.caller.title")), function (r) { M.setPtr(r, node.name, "*", pointer); });
        });
        row.append(check, el("span", "", tr("js.settings.tier_routing.bare_bypass.label")));
        bypass.append(row, el("p", "hint tr-bare-bypass-hint", noneOk
          ? tr("js.settings.tier_routing.dynamic.bare_hint")
          : tr("js.settings.tier_routing.bare_bypass.locked_hint", dispToken(node.defaults["*"]))));
        body.append(bypass);
      } else body.append(el("p", "hint tr-explicit-hint", tr("js.settings.tier_routing.dynamic.bare_hint")));
      const fallbackSize = node.size && !node.pointers[node.size]
        ? node.size
        : M.SIZES.find(function (s) { return !node.pointers[s]; });
      const starRoute = fallbackSize && node.routes
        ? node.routes.find(function (r) { return r.size === fallbackSize; })
        : null;
      if (!node.pointers["*"]) {
        body.append(el("p", "hint tr-caller-hint", tr(
          host.S.scope === "project" ? "js.settings.tier_routing.caller_node_project_hint" : "js.settings.tier_routing.caller_node_hint"
        )));
      } else if (starRoute && starRoute.caller_fallthrough) {
        body.append(el("p", "hint tr-caller-hint", tr(
          "js.settings.tier_routing.caller_parent_hint",
          dispToken(node.pointers["*"])
        )));
      }
    }
    if (single) {
      const resolved = G.resolvedSummary(view, node);
      const info = el("section", "tr-single-info");
      info.setAttribute("aria-label", say("js.settings.tier_routing.single_source.section", "Single-source roles"));
      info.append(
        el("div", "sect-lbl", say("js.settings.tier_routing.single_source.section", "Single-source roles")),
        el("p", "hint tr-single-note", say("js.settings.tier_routing.single_source.note", "Single-source role — one target only, no per-size exceptions.")));
      const readout = el("p", "hint tr-single-resolved");
      readout.setAttribute("role", "status");
      readout.append(el("span", "sect-lbl", say("js.settings.tier_routing.single_source.resolved", "Resolved concrete model")));
      if (resolved) readout.append(document.createTextNode(" " + resolved));
      else readout.dataset.tierSingleUnresolved = "1";
      info.append(readout);
      body.append(info);
    } else {
      body.append(...exceptions(host, node));
    }
    body.append(...bundleFirst(host, node));
    const trace = el("div", "itrace");
    trace.append(el("b", "", tr("js.settings.tier_routing.live_trace")));
    const lines = el("div", "tlines");
    const singleRoute = single ? M.resolvedSingleRoute(node) : null;
    const traceRoutes = single
      ? (singleRoute ? [singleRoute] : [])
      : (node.size ? node.routes.filter(function (r) { return r.size === node.size; }) : node.routes);
    traceRoutes.forEach(function (route) {
      const line = el("div", "tline");
      line.append(G.routeChips(route, "", view));
      lines.append(line);
    });
    trace.append(lines);
    body.append(trace);
    if (node.inbound.length) body.append(el("p", "hint tr-inbound", tr("js.settings.tier_routing.inbound", M.refsText(node.inbound))));
    box.append(body);
    const foot = el("div", "insp-foot");
    if (node.kind !== "user" && node.overrides && Object.keys(node.overrides).length) {
      foot.append(ctl(btn("btn tr-reset-node", tr("js.settings.tier_routing.reset_node"), function () {
        host.edit(tr("js.settings.tier_routing.edit.reset_node", node.name), function (r) { delete r.nodes[node.name]; forget(host, node); });
      }), "panel:reset"));
    }
    if (node.kind === "user") {
      foot.append(btn("btn danger tr-delete", tr("js.settings.tier_routing.delete"), function () {
        if (node.inbound.length) { host.toast(tr("js.settings.tier_routing.refused_delete", M.refsText(node.inbound)), "bad"); return; }
        host.select(null);
        host.edit(tr("js.settings.tier_routing.edit.delete", node.name), function (r) { delete r.nodes[node.name]; forget(host, node); });
      }));
    }
    box.append(foot);
  }

  function groupPanel(host, box, head, close) {
    head.append(el("b", "iname", tr("js.settings.tier_routing.group.new")), el("span", "sp"), close);
    box.append(head);
    const form = el("form", "grp-form insp-body"), mainRow = el("div", "grp-main"), input = el("input", "inp mono"), err = el("span", "grp-err");
    err.setAttribute("role", "alert");
    input.type = "text";
    input.maxLength = 32;
    input.placeholder = tr("js.settings.tier_routing.group.placeholder");
    input.setAttribute("aria-label", tr("js.settings.tier_routing.group.placeholder"));
    const targetSel = el("select", "sel mono grp-target");
    targetSel.setAttribute("aria-label", tr("js.settings.tier_routing.group.initial_target"));
    const callerOpt = el("option", "", tr("js.settings.tier_routing.group.target_caller"));
    callerOpt.value = "";
    targetSel.append(callerOpt);
    const hGroup = document.createElement("optgroup");
    hGroup.label = tr("js.settings.tier_routing.group.harnesses");
    const harnesses = M.PALETTE.concat((host.S.view && host.S.view.harnesses ? host.S.view.harnesses : []).filter(function (h) {
      return M.PALETTE.indexOf(h) < 0 && h !== "pi";
    })).filter(function (h) { return !M.harnessDisabled(host.S.view, h); });
    harnesses.forEach(function (h) {
      const o = el("option", "", dispToken(h + ".*"));
      o.value = h + ".*";
      hGroup.append(o);
    });
    targetSel.append(hGroup);
    const groupView = host.S.view;
    const offered = M.visibleBundles(groupView && groupView.bundles);
    if (offered.length) {
      const bGroup = document.createElement("optgroup");
      bGroup.label = tr("js.settings.tier_routing.group.bundles");
      offered.forEach(function (b) {
        if (M.bundleDisabledHarness(groupView, b, "*", "")) return;
        const o = el("option", "", b.name);
        o.value = M.bundleTarget(b);
        bGroup.append(o);
      });
      if (bGroup.children.length) targetSel.append(bGroup);
    }
    const hint = el("p", "grp-hint");
    const badge = TB ? TB.refCarrier() : null;
    function syncHint() {
      const v = targetSel.value;
      const d = v && host.S.view ? M.decode(v, host.S.view) : null;
      const bundle = d && d.kind === "bundle" ? M.findBundle(host.S.view, d.name) : null;
      if (badge) TB.syncRef(badge, host.S, d && d.kind === "bundle" ? d.name : "", "", bundle || null);
      if (!v) hint.textContent = tr(host.S.scope === "project" ? "js.settings.tier_routing.group.caller_project_hint" : "js.settings.tier_routing.group.caller_hint");
      else hint.textContent = tr("js.settings.tier_routing.group.target_hint", dispToken(v));
    }
    targetSel.addEventListener("change", syncHint);
    syncHint();
    const ok = btn("btn pri", tr("js.settings.tier_routing.group.add"));
    ok.type = "submit";
    mainRow.append(input, targetSel);
    if (badge) mainRow.append(badge);
    mainRow.append(ok, btn("btn ghost", tr("js.settings.tier_routing.cancel"), function () { host.select(null); }), err);
    form.append(mainRow, hint);
    form.addEventListener("submit", function (ev) {
      ev.preventDefault();
      const name = input.value.trim(), why = host.S.view ? window.WsTierInspector.slug(host, name) : "";
      if (why) { err.textContent = why; input.focus(); return; }
      const ptr = targetSel.value;
      host.S.selected = { type: "node", name: name };
      host.edit(tr("js.settings.tier_routing.edit.add_group", name), function (r) { M.setPtr(r, name, "*", ptr); }, name);
    });
    box.append(form);
    setTimeout(function () { if (input.isConnected) input.focus({ preventScroll: true }); }, 0);
  }

  function render(host) {
    const S = host.S;
    const box = el("aside", "insp");
    box.setAttribute("aria-label", tr("js.settings.tier_routing.insp.title"));
    box.dataset.tierInspector = S.selected.type;
    const head = el("div", "insp-hd");
    const close = ctl(btn("x close", "×", function () { host.select(null); }, tr("js.settings.tier_routing.insp.close")), "panel:close");
    const tok = H.beginCollect();
    try {
      if (S.selected.type === "node") {
        const node = M.findNode(S.view, S.selected.name);
        if (node) nodePanel(host, box, head, close, node);
      } else if (S.selected.type === "newgroup") groupPanel(host, box, head, close);
    } finally {
      H.endCollect(box, tok);
    }
    if (!host.editable) box.querySelectorAll("select, input, button:not(.close)").forEach(function (c) { c.disabled = true; });
    return box;
  }

  // The panel stays under .tr-card for styling and scoped queries. Fixed
  // positioning escapes the graph's clipping without reserving canvas space.
  function floating(host) {
    let box = null, shown = "", kept = null, sizeObserver = null;
    function anchor() {
      const sel = host.S.selected;
      if (!sel) return null;
      if (sel.type === "newgroup") return host.root.querySelector(".tr-add-group");
      if (sel.type !== "node") return null;
      const key = sel.name.replace(/["\\]/g, "\\$&");
      return host.root.querySelector('[data-node="' + key + '"]');
    }
    function position() {
      if (!box) return;
      if (!host.root.isConnected) { drop(true); return; }
      const target = anchor();
      if (!target) { host.select(null); return; }
      const rect = target.getBoundingClientRect(), panel = box.getBoundingClientRect();
      const vw = window.innerWidth, vh = window.innerHeight, margin = 8, gap = 6;
      const below = Math.max(margin, Math.min(rect.bottom + gap, vh - margin));
      const above = Math.max(margin, Math.min(rect.top - gap, vh - margin));
      const spaceBelow = Math.max(0, vh - margin - below), spaceAbove = Math.max(0, above - margin);
      const flip = Math.max(box.scrollHeight, panel.height) > spaceBelow && spaceAbove > spaceBelow;
      box.style.left = Math.max(margin, Math.min(rect.left, vw - panel.width - margin)) + "px";
      box.style.top = flip ? "auto" : below + "px";
      box.style.bottom = flip ? (vh - above) + "px" : "auto";
      box.style.maxHeight = (flip ? spaceAbove : spaceBelow) + "px";
    }
    function outside(e) {
      if (!box) return;
      // Transfer opens beside a live draft and refreshes it without replacing
      // unfinished inputs. Its triggers and modal must not dismiss the inspector.
      if (window.WsModelPicker?.owns(box, e.target)) return;
      if (e.target.closest && e.target.closest("[data-tier-transfer], [data-settings-transfer], dialog.settings-transfer, dialog.bm-dialog")) return;
      const target = anchor();
      if (!box.contains(e.target) && !(target && target.contains(e.target))) host.select(null);
    }
    function scroll(e) {
      if (box && (box.contains(e.target) || window.WsModelPicker?.owns(box, e.target))) return;
      position();
    }
    // keep notes what the user was on before the panel is rebuilt, so restore can
    // return focus to the same control, or to its row's chosen mode.
    function keep() {
      const active = document.activeElement, inside = active && box.contains(active) && active.dataset && active.dataset.inspCtl;
      kept = { node: shown, top: box.scrollTop, key: inside || "" };
      if (!inside || active.tagName !== "INPUT" || active.type === "checkbox") return;
      Object.assign(kept, { open: active.getAttribute("aria-expanded") === "true", start: active.selectionStart, end: active.selectionEnd });
    }
    function restore() {
      const was = kept;
      kept = null;
      if (!was || !box || was.node !== shown) return;
      box.scrollTop = was.top;
      if (!was.key) return;
      // A control inside the closed confirm banner cannot take focus.
      const usable = Array.from(box.querySelectorAll("[data-insp-ctl]")).filter(function (c) {
        for (let n = c; n && n !== box; n = n.parentNode) if (n.hidden) return false;
        return !c.disabled;
      });
      const group = usable.filter(function (c) { return c.dataset.inspCtl.split(":")[0] === was.key.split(":")[0]; });
      const target = usable.find(function (c) { return c.dataset.inspCtl === was.key; })
        || group.find(function (c) { return c.getAttribute("aria-pressed") === "true"; }) || group[0]
        || usable.find(function (c) { return c.dataset.inspCtl === "exc:switch"; });
      if (!target) return;
      target.focus({ preventScroll: true });
      if (target.dataset.inspCtl !== was.key || was.start === undefined) return;
      // Focusing a model field opens its list; keep the list as it was.
      const cb = window.WsSettingsCombobox;
      if (!was.open && cb && cb.closeActive) cb.closeActive();
      if (target.setSelectionRange) target.setSelectionRange(was.start, was.end);
    }
    // close(true) drops the panel only to rebuild it; otherwise the user left it,
    // which also ends typing in a field.
    function close(rebuild) {
      if (!rebuild) kept = null;
      else if (box) keep();
      drop(rebuild);
    }
    function drop(rebuild) {
      if (!box) return;
      const cb = window.WsSettingsCombobox;
      if (box.querySelector('input[aria-expanded="true"]') && cb && cb.closeActive) cb.closeActive();
      if (sizeObserver) { sizeObserver.disconnect(); sizeObserver = null; }
      document.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("resize", position);
      window.removeEventListener("scroll", scroll, true);
      const gone = box, active = document.activeElement;
      box = null;
      if (!rebuild && active && active.tagName === "INPUT" && gone.contains(active) && active.blur) active.blur();
      H.setRebuilding(true);
      gone.remove();
      H.setRebuilding(false);
      disposePanel(gone);
    }
    function open() {
      close(true);
      box = render(host);
      shown = host.S.selected.type === "node" ? host.S.selected.name : "";
      host.root.append(box);
      position();
      if (!box) return;
      restore();
      document.addEventListener("pointerdown", outside, true);
      window.addEventListener("resize", position);
      window.addEventListener("scroll", scroll, true);
      if (typeof ResizeObserver === "function") {
        sizeObserver = new ResizeObserver(position);
        sizeObserver.observe(box);
      }
    }
    return { open: open, close: close, position: position };
  }

  window.WsTierInspector = { render: render, slug: slug, floating: floating };
})();
