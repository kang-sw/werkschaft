// Tier routing editor inspector: the panel docked beside the graph (a bottom
// sheet on a narrow page) for the selected node or bundle. A node shows its
// default pointer and one row per size exception (a pointer whose options
// that would close a cycle or pass the hop limit are disabled), its live
// trace, and, for your own groups, delete. A bundle edits its harness,
// provider, model and effort through the settings combobox. Every change is
// an edit of the draft through the host; nothing here writes or resolves.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn;
  const RETIRED = "pi";

  function option(value, text) {
    const node = el("option", "", text);
    node.value = value;
    return node;
  }
  function retiredLabel() { return RETIRED + " (" + tr("js.settings.tier_routing.retired_pi") + ")"; }
  function field(label, control) {
    const wrap = el("label", "field");
    wrap.append(el("span", "flbl", label), control);
    return wrap;
  }
  function slug(host, name) {
    const view = host.S.view;
    if (!M.SLUG.test(name)) return tr("js.settings.tier_routing.name.hint");
    if (M.RESERVED_TIERS && M.RESERVED_TIERS.indexOf(name) >= 0) return tr("js.settings.tier_routing.name_reserved", name);
    if (M.findNode(view, name) || M.findBundle(view, name)) return tr("js.settings.tier_routing.name_taken", name);
    return "";
  }

  // pointerRow is one pointer: a target select and, for a node or harness
  // slot, whether it passes the requested size (*) or pins one.
  function pointerRow(host, node, selector, primary) {
    const view = host.S.view;
    const current = node.pointers[selector] !== undefined ? node.pointers[selector] : (selector === "*" ? "" : null);
    const d = current === null ? { kind: "inherit", name: "", size: "*" } : M.decode(current);
    const row = el("div", "prow");
    const target = el("select", "sel mono");
    target.setAttribute("aria-label", tr("js.settings.tier_routing.target") + " " + M.sh(selector));
    const hasDefaultPtr = Boolean(node.pointers["*"] || (node.defaults && (node.defaults["*"] || node.defaults[selector])));
    // "No pointer" is only expressible on "*" where the packaged graph has none.
    const noneOk = node.kind === "user" || !(node.defaults && node.defaults[selector]);
    if (primary) { if (noneOk) target.append(option("none:", tr("js.settings.tier_routing.none", view.harness))); }
    else target.append(option("inherit:", tr(hasDefaultPtr ? "js.settings.tier_routing.insp.follow" : "js.settings.tier_routing.insp.none")));
    const nodes = document.createElement("optgroup");
    nodes.label = tr("js.settings.tier_routing.group.nodes");
    view.nodes.filter(function (x) { return x.kind !== "role" && x.name !== node.name; }).forEach(function (x) {
      const check = M.nodeTargetCheck(view, node.name, x.name, selector);
      const meta = [];
      if (x.kind === "user") meta.push(tr("js.settings.tier_routing.kind.user"));
      if (!(x.pointers && x.pointers["*"])) meta.push(tr("js.settings.tier_routing.chip.caller"));
      const label = x.name + (meta.length ? " (" + meta.join(" · ") + ")" : "") + (check.ok ? "" : "  ✕");
      const o = option("node:" + x.name, label);
      o.disabled = !check.ok;
      if (!check.ok) o.title = check.reason;
      nodes.append(o);
    });
    if (nodes.children.length) target.append(nodes);
    const harnesses = document.createElement("optgroup");
    harnesses.label = tr("js.settings.tier_routing.group.harnesses");
    M.PALETTE.concat(view.harnesses.filter(function (h) { return M.PALETTE.indexOf(h) < 0 && d.kind === "harness" && d.name === h; }))
      .concat(d.kind === "harness" && d.name === RETIRED ? [RETIRED] : [])
      .filter(function (h, i, all) { return all.indexOf(h) === i; })
      .forEach(function (h) { harnesses.append(option("harness:" + h, h === RETIRED ? retiredLabel() : h)); });
    target.append(harnesses);
    if (view.bundles.length) {
      const bundles = document.createElement("optgroup");
      bundles.label = tr("js.settings.tier_routing.group.bundles");
      view.bundles.forEach(function (b) { bundles.append(option("bundle:" + b.name, b.name)); });
      target.append(bundles);
    }
    const size = el("select", "sel mono sizesel");
    size.setAttribute("aria-label", tr("js.settings.tier_routing.insp.size_mode"));
    size.append(option("*", tr("js.settings.tier_routing.size.pass")));
    M.SIZES.forEach(function (s) { size.append(option(s, s)); });
    const want = d.kind === "inherit" ? "inherit:" : d.kind === "none" ? "none:" : d.kind + ":" + d.name;
    if (!Array.from(target.options).some(function (o) { return o.value === want; })) target.append(option(want, current || want));
    target.value = want;
    size.value = d.size ? d.size : "*";
    function sync() {
      const kind = target.value.split(":")[0];
      size.disabled = kind === "none" || kind === "inherit" || kind === "bundle";
    }
    sync();
    function commit() {
      sync();
      const kind = target.value.split(":")[0], name = target.value.slice(kind.length + 1);
      const label = node.name + (selector === "*" ? "" : " " + M.sh(selector));
      if (kind === "inherit") {
        const editLabel = hasDefaultPtr
          ? tr("js.settings.tier_routing.edit.follow", label)
          : tr("js.settings.tier_routing.edit.pointer", label, tr("js.settings.tier_routing.chip.caller"));
        host.edit(editLabel, function (r) { M.clearSel(r, node.name, selector); });
      } else if (kind === "none") host.edit(tr("js.settings.tier_routing.edit.pointer", label, tr("js.settings.tier_routing.chip.caller")), function (r) { M.setPtr(r, node.name, selector, ""); });
      else {
        const pointer = M.encode({ kind: kind, name: name, size: size.value });
        host.edit(tr("js.settings.tier_routing.edit.pointer", label, pointer), function (r) { M.setPtr(r, node.name, selector, pointer); });
      }
    }
    target.addEventListener("change", commit);
    size.addEventListener("change", commit);
    row.append(target, size);
    return row;
  }

  function nodePanel(host, box, head, close, node) {
    const view = host.S.view;
    const kindKey = node.kind === "role" ? "js.settings.tier_routing.kind.role" : node.kind === "user" ? "js.settings.tier_routing.kind.user" : "js.settings.tier_routing.kind.group";
    head.append(el("b", "mono iname", node.name), el("span", "tag" + (node.kind === "user" ? " mine" : ""), tr(kindKey)));
    if (node.size) head.append(el("span", "sz", M.sh(node.size)));
    head.append(el("span", "sp"), close);
    box.append(head);
    const body = el("div", "insp-body");
    if (node.defaults && node.defaults["*"]) body.append(el("p", "hint", tr("js.settings.tier_routing.default_was", node.defaults["*"])));
    body.append(el("div", "sect-lbl", tr("js.settings.tier_routing.target")));
    body.append(pointerRow(host, node, "*", true));
    const fallbackSize = node.size && !node.pointers[node.size]
      ? node.size
      : M.SIZES.find(function (s) { return !node.pointers[s]; });
    const starRoute = fallbackSize && node.routes
      ? node.routes.find(function (r) { return r.size === fallbackSize; })
      : null;
    if (!node.pointers["*"]) {
      body.append(el("p", "hint tr-caller-hint", tr(
        host.S.scope === "project" ? "js.settings.tier_routing.caller_node_project_hint" : "js.settings.tier_routing.caller_node_hint",
        view.harness
      )));
    } else if (starRoute && starRoute.caller_fallthrough) {
      body.append(el("p", "hint tr-caller-hint", tr(
        "js.settings.tier_routing.caller_parent_hint",
        node.pointers["*"],
        view.harness
      )));
    }
    const sect = el("div", "sect-hd");
    sect.append(el("b", "", tr("js.settings.tier_routing.exceptions")), el("span", "dim", tr("js.settings.tier_routing.insp.exc_hint")));
    body.append(sect);
    M.SIZES.forEach(function (s) {
      const row = el("div", "erow");
      row.dataset.exception = s;
      row.append(el("span", "sz big", M.SHORT[s]), pointerRow(host, node, s, false));
      body.append(row);
    });
    const trace = el("div", "itrace");
    trace.append(el("b", "", tr("js.settings.tier_routing.live_trace", view.harness)));
    const lines = el("div", "tlines");
    (node.size ? node.routes.filter(function (r) { return r.size === node.size; }) : node.routes).forEach(function (route) {
      const line = el("div", "tline");
      line.append(G.routeChips(route, ""));
      lines.append(line);
    });
    trace.append(lines);
    body.append(trace);
    if (node.inbound.length) body.append(el("p", "hint tr-inbound", tr("js.settings.tier_routing.inbound", M.refsText(node.inbound))));
    box.append(body);
    const foot = el("div", "insp-foot");
    if (node.kind !== "user" && node.overrides && Object.keys(node.overrides).length) {
      foot.append(btn("btn tr-reset-node", tr("js.settings.tier_routing.reset_node"), function () {
        host.edit(tr("js.settings.tier_routing.edit.reset_node", node.name), function (r) { delete r.nodes[node.name]; });
      }));
    }
    if (node.kind === "user") {
      foot.append(btn("btn danger tr-delete", tr("js.settings.tier_routing.delete"), function () {
        if (node.inbound.length) { host.toast(tr("js.settings.tier_routing.refused_delete", M.refsText(node.inbound)), "bad"); return; }
        host.select(null);
        host.edit(tr("js.settings.tier_routing.edit.delete", node.name), function (r) { delete r.nodes[node.name]; });
      }));
    }
    box.append(foot);
  }

  function bundlePanel(host, box, head, close, isNew) {
    const S = host.S, view = S.view;
    const bundle = isNew ? S.bundleDraft : M.findBundle(view, S.selected.name);
    if (!bundle) return;
    const cb = window.WsSettingsCombobox || null;
    head.append(el("b", "iname", isNew ? tr("js.settings.tier_routing.modal.new_bundle") : tr("js.settings.tier_routing.modal.bundle", bundle.name)),
      el("span", "tag bundle", tr("js.settings.tier_routing.kind.bundle")), el("span", "sp"), close);
    box.append(head);
    const body = el("div", "insp-body");
    const name = el("input", "inp mono");
    name.type = "text";
    name.value = bundle.name;
    name.disabled = !isNew;
    name.setAttribute("aria-label", tr("js.settings.tier_routing.name"));
    const harness = el("select", "sel mono tr-bundle-harness");
    M.PALETTE.concat(view.harnesses.filter(function (h) { return M.PALETTE.indexOf(h) < 0; }), bundle.harness === RETIRED ? [RETIRED] : [])
      .filter(function (h, i, all) { return all.indexOf(h) === i; })
      .forEach(function (h) { harness.append(option(h, h === RETIRED ? retiredLabel() : h)); });
    harness.value = bundle.harness;
    harness.setAttribute("aria-label", tr("js.settings.tier_routing.harness"));
    let previous = harness.value;
    const provider = el("select", "sel mono tr-bundle-provider");
    provider.setAttribute("aria-label", tr("js.settings.tier_routing.provider"));
    function ensureProvider(value) {
      if (value && !Array.from(provider.options).some(function (o) { return o.value === value; })) provider.append(option(value, value));
    }
    function providers(selected) {
      const current = selected !== undefined ? selected : provider.value;
      provider.replaceChildren(option("", tr("js.settings.tier_routing.provider.default")));
      (cb && cb.providerOptions ? cb.providerOptions("werk") : ["openrouter", "openai"]).forEach(function (p) { provider.append(option(p, p)); });
      ensureProvider(current);
      provider.value = current || "";
    }
    providers(harness.value === "werk" ? (bundle.provider || "") : "");
    const providerField = field(tr("js.settings.tier_routing.provider"), provider);
    providerField.hidden = harness.value !== "werk";
    const model = el("input", "inp mono tr-bundle-model");
    model.type = "text";
    model.value = harness.value === "werk" && cb ? cb.modelKey(bundle.model, bundle.provider) : bundle.model;
    model.setAttribute("aria-label", tr("js.settings.tier_routing.model"));
    const effort = el("input", "inp mono tr-bundle-effort");
    effort.type = "text";
    effort.value = bundle.effort || "";
    effort.setAttribute("aria-label", tr("js.settings.tier_routing.effort"));
    const modelCtl = cb ? cb.attach(model, { getOptions: function () { return cb.modelOptions(harness.value); } }) : null;
    const effortCtl = cb ? cb.attach(effort, { getOptions: function () { return cb.effortOptions(harness.value); } }) : null;
    if (cb && cb.loadChoices) cb.loadChoices().then(function () { if (box.isConnected && harness.value === "werk") providers(provider.value); });
    function value() {
      let m = model.value.trim(), p = "";
      if (harness.value === "werk") {
        const picked = cb ? cb.modelSelection(m, provider.value) : { model: m, provider: provider.value };
        m = picked.model;
        p = picked.provider;
      }
      const v = { harness: harness.value, model: m };
      if (p) v.provider = p;
      if (effort.value.trim()) v.effort = effort.value.trim();
      return v;
    }
    model.addEventListener("input", function () {
      if (harness.value !== "werk" || !cb) return;
      const picked = cb.modelSelection(model.value.trim(), "");
      if (picked.provider) { ensureProvider(picked.provider); provider.value = picked.provider; }
    });
    provider.addEventListener("change", function () {
      if (harness.value !== "werk" || !cb) return;
      const bare = cb.modelSelection(model.value.trim(), "").model;
      if (bare) model.value = cb.modelKey(bare, provider.value);
    });
    harness.addEventListener("change", function () {
      providerField.hidden = harness.value !== "werk";
      if (harness.value === "werk") providers(provider.value);
      else {
        if (previous === "werk" && cb) model.value = cb.modelSelection(model.value.trim(), "").model;
        provider.value = "";
      }
      previous = harness.value;
      if (modelCtl) modelCtl.refresh();
      if (effortCtl) effortCtl.refresh();
    });
    const err = el("p", "ierr");
    err.hidden = true;
    err.setAttribute("role", "alert");
    function fail(text) { err.textContent = text; err.hidden = !text; }
    if (isNew) body.append(field(tr("js.settings.tier_routing.name"), name));
    body.append(field(tr("js.settings.tier_routing.harness"), harness), providerField,
      field(tr("js.settings.tier_routing.model"), modelCtl ? modelCtl.node : model),
      field(tr("js.settings.tier_routing.effort"), effortCtl ? effortCtl.node : effort), err);
    if (!isNew && bundle.inbound.length) body.append(el("p", "hint tr-inbound", tr("js.settings.tier_routing.inbound", M.refsText(bundle.inbound))));
    if (!isNew) {
      const trace = el("div", "itrace");
      trace.append(el("b", "", tr("js.settings.tier_routing.live_trace", view.harness)), G.routeChips(bundle.route, ""));
      body.append(trace);
    }
    box.append(body);
    const foot = el("div", "insp-foot");
    if (isNew) {
      foot.append(btn("btn pri tr-save", tr("js.settings.tier_routing.bundle.add"), function () {
        const nm = name.value.trim(), why = slug(host, nm);
        if (why) { fail(why); return; }
        if (!model.value.trim()) { fail(tr("js.settings.tier_routing.bundle.model_required")); return; }
        const v = value();
        S.bundleDraft = null;
        S.selected = { type: "bundle", name: nm };
        host.edit(tr("js.settings.tier_routing.edit.add_bundle", nm), function (r) { r.bundles = r.bundles || {}; r.bundles[nm] = v; });
      }));
    } else {
      function change() { host.edit(tr("js.settings.tier_routing.edit.edit_bundle", bundle.name), function (r) { r.bundles = r.bundles || {}; r.bundles[bundle.name] = value(); }); }
      [harness, provider, model, effort].forEach(function (c) { c.addEventListener("change", change); });
      foot.append(btn("btn danger tr-delete", tr("js.settings.tier_routing.delete"), function () {
        if (bundle.inbound.length) { fail(tr("js.settings.tier_routing.refused_delete", M.refsText(bundle.inbound))); return; }
        host.select(null);
        host.edit(tr("js.settings.tier_routing.edit.delete_bundle", bundle.name), function (r) { delete r.bundles[bundle.name]; });
      }));
    }
    box.append(foot);
  }

  function render(host) {
    const S = host.S;
    const box = el("aside", "insp");
    box.setAttribute("aria-label", tr("js.settings.tier_routing.insp.title"));
    box.dataset.tierInspector = S.selected.type;
    const head = el("div", "insp-hd");
    const close = btn("x close", "×", function () { host.select(null); }, tr("js.settings.tier_routing.insp.close"));
    if (S.selected.type === "node") {
      const node = M.findNode(S.view, S.selected.name);
      if (node) nodePanel(host, box, head, close, node);
    } else bundlePanel(host, box, head, close, S.selected.type === "newbundle");
    if (!host.editable) box.querySelectorAll("select, input, button:not(.close)").forEach(function (c) { c.disabled = true; });
    return box;
  }

  window.WsTierInspector = { render: render, slug: slug };
})();
