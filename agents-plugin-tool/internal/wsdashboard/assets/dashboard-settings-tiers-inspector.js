// Tier routing editor: anchored floating inspectors and creation forms.
// A node shows its default pointer and one row per size exception (a pointer whose options
// that would close a cycle or pass the hop limit are disabled), its live
// trace, and, for your own groups, delete. A bundle edits its harness,
// provider, model and effort through the settings combobox. Every change is
// an edit of the draft through the host; nothing here writes or resolves.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn, matrixText = G.matrixText;
  const RETIRED = "pi";

  function option(value, text) {
    const node = el("option", "", text);
    node.value = value;
    return node;
  }
  function retiredLabel() { return RETIRED + " (" + tr("js.settings.tier_routing.retired_pi") + ")"; }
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
    const d = current === null ? { kind: "inherit", name: "", size: "*" } : M.decode(current, view);
    const row = el("div", "prow");
    const target = el("select", "sel mono");
    target.setAttribute("aria-label", tr("js.settings.tier_routing.target") + " " + M.sh(selector));
    const hasDefaultPtr = Boolean(node.pointers["*"] || (node.defaults && (node.defaults["*"] || node.defaults[selector])));
    // "No pointer" is only expressible on "*" where the packaged graph has none.
    const noneOk = node.kind === "user" || !(node.defaults && node.defaults[selector]);
    if (primary) target.append(option("caller:", tr("js.settings.tier_routing.caller.title")));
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
    if (!primary) harnesses.append(option("caller:@caller", tr("js.settings.tier_routing.dynamic.caller")));
    harnesses.append(option("lead:@lead", tr("js.settings.tier_routing.dynamic.lead")));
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
    const want = primary && (d.kind === "none" || d.kind === "caller") ? "caller:" : d.kind === "inherit" ? "inherit:" : d.kind === "none" ? "none:" : d.kind + ":" + d.name;
    if (!Array.from(target.options).some(function (o) { return o.value === want; })) target.append(option(want, current || want));
    target.value = want;
    size.value = d.size ? d.size : "*";
    function sync() {
      const [kind, name] = target.value.split(":");
      const bundle = kind === "bundle" && M.findBundle(view, name);
      size.disabled = kind === "none" || kind === "inherit" || (kind === "caller" && name === "" && d.kind !== "caller") || (kind === "bundle" && !bundle?.slots);
    }
    sync();
    function commit(sizeChanged) {
      sync();
      const kind = target.value.split(":")[0], name = target.value.slice(kind.length + 1);
      const label = node.name + (selector === "*" ? "" : " " + M.sh(selector));
      if (kind === "inherit") {
        const editLabel = hasDefaultPtr
          ? tr("js.settings.tier_routing.edit.follow", label)
          : tr("js.settings.tier_routing.edit.pointer", label, tr("js.settings.tier_routing.chip.caller"));
        host.edit(editLabel, function (r) { M.clearSel(r, node.name, selector); });
      } else if (primary && target.value === "caller:") {
        const pointer = sizeChanged ? M.encode({ kind: "caller", name: "@caller", size: size.value }) : noneOk ? "" : "@caller.*";
        host.edit(tr("js.settings.tier_routing.edit.pointer", label, pointer || tr("js.settings.tier_routing.caller.title")), function (r) { M.setPtr(r, node.name, "*", pointer); });
      } else if (kind === "none") host.edit(tr("js.settings.tier_routing.edit.pointer", label, tr("js.settings.tier_routing.chip.caller")), function (r) { M.setPtr(r, node.name, selector, ""); });
      else {
        const pointer = M.encode({ kind: kind, name: name, size: kind === "bundle" && size.disabled ? "" : size.value });
        host.edit(tr("js.settings.tier_routing.edit.pointer", label, pointer), function (r) { M.setPtr(r, node.name, selector, pointer); });
      }
    }
    target.addEventListener("change", function () { if (size.disabled) size.value = "*"; commit(); });
    size.addEventListener("change", function () { commit(true); });
    row.append(target, size);
    const edge = node.edges.find(function (e) { return e.selector === selector && e.dangling; });
    if (edge) {
      row.classList.add("tr-dangling");
      target.title = matrixText("dangling", edge.target || edge.to);
      target.setAttribute("aria-invalid", "true");
    }
    if (primary ? noneOk : true) row.title = tr("js.settings.tier_routing.dynamic.bare_hint");
    return row;
  }

  function nodePanel(host, box, head, close, node) {
    const view = host.S.view;
    const kindKey = node.kind === "role" ? "js.settings.tier_routing.kind.role" : node.kind === "user" ? "js.settings.tier_routing.kind.user" : "js.settings.tier_routing.kind.group";
    head.append(el("b", "mono iname", node.name), el("span", "tag" + (node.kind === "user" ? " mine" : ""), tr(kindKey)));
    if (node.size) head.append(el("span", "sz", M.sh(node.size)));
    head.append(el("span", "sp"), close);
    box.append(head);
    const description = G.roleDescription(node);
    if (description) box.append(el("p", "playbook-description", description));
    const body = el("div", "insp-body");
    if (node.defaults && node.defaults["*"]) body.append(el("p", "hint", tr("js.settings.tier_routing.default_was", node.defaults["*"])));
    body.append(el("div", "sect-lbl", tr("js.settings.tier_routing.target")));
    body.append(pointerRow(host, node, "*", true));
    const starDec = M.decode(node.pointers["*"] || "", view);
    const noneOk = node.kind === "user" || !(node.defaults && node.defaults["*"]);
    if (starDec.kind === "none" || starDec.kind === "caller") {
      const bypass = el("div", "tr-bare-bypass"), row = el("label", "tr-bare-bypass-row");
      const check = el("input", "tr-bare-bypass-chk");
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
        : tr("js.settings.tier_routing.bare_bypass.locked_hint", node.defaults["*"])));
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
        node.pointers["*"]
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
    trace.append(el("b", "", tr("js.settings.tier_routing.live_trace")));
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

  function slotFields(slot, size, readOnly, update) {
    const cb = window.WsSettingsCombobox;
    const harness = el("select", "sel mono tr-bundle-harness");
    const provider = el("select", "sel mono tr-bundle-provider");
    const effort = el("select", "sel mono tr-bundle-effort");
    const model = el("input", "inp mono tr-bundle-model");
    const modelCell = el("div", "bm-model-cell");
    const label = (key) => tr("js.settings.tier_routing." + key) + (size ? " " + M.sh(size) : "");
    [[harness, "harness"], [provider, "provider"], [effort, "effort"], [model, "model"]].forEach(function ([control, key]) {
      control.setAttribute("aria-label", label(key));
      control.disabled = readOnly;
    });
    M.PALETTE.concat(slot.harness === RETIRED ? [RETIRED] : []).forEach(function (h) {
      harness.append(option(h, h === RETIRED ? retiredLabel() : h));
    });
    harness.value = slot.harness;
    model.value = harness.value === "werk" && cb ? cb.modelKey(slot.model, slot.provider) : slot.model;
    function choices(select, values, selected, defaultLabel) {
      select.replaceChildren(option("", defaultLabel));
      Array.from(new Set(values.filter(Boolean).concat(selected ? [selected] : []))).forEach(function (value) {
        select.append(option(value, value));
      });
      select.value = selected || "";
    }
    function sync(p, e) {
      provider.hidden = harness.value !== "werk";
      choices(provider, cb ? cb.providerOptions("werk") : [], p, tr("js.settings.tier_routing.provider.default"));
      choices(effort, cb ? cb.effortOptions(harness.value, model.value.trim(), provider.value).map(function (v) { return v.id; }) : [], e, "—");
    }
    sync(slot.provider, slot.effort);
    const modelCtl = cb && !readOnly ? cb.attach(model, { getOptions: function () {
      return cb.modelOptions(harness.value).filter(function (opt) {
        return harness.value !== "werk" || !provider.value || cb.modelSelection(opt.id, "").provider === provider.value;
      });
    } }) : null;
    modelCell.append(provider, modelCtl ? modelCtl.node : model);
    if (cb && !readOnly) {
      cb.loadChoices().then(function () {
        if (harness.isConnected) sync(provider.value, effort.value);
      });
      if (typeof cb.subscribe === "function") {
        let seenHarness = false;
        cb.subscribe(function () {
          if (harness.isConnected) sync(provider.value, effort.value);
        }, function () {
          if (harness.isConnected) seenHarness = true;
          return seenHarness && !harness.isConnected;
        });
      }
    }
    function commit() {
      const typed = model.value.trim();
      if (!typed) return;
      const picked = harness.value === "werk" && cb ? cb.modelSelection(typed, provider.value) : { model: typed, provider: "" };
      if (!picked.model) return;
      const value = { harness: harness.value, model: picked.model };
      if (picked.provider) value.provider = picked.provider;
      if (effort.value) value.effort = effort.value;
      update(value);
    }
    model.addEventListener("change", function () {
      sync(provider.value, effort.value);
      commit();
    });
    effort.addEventListener("change", commit);
    provider.addEventListener("change", function () {
      if (cb && model.value.trim()) model.value = cb.modelKey(cb.modelSelection(model.value.trim(), "").model, provider.value);
      sync(provider.value, effort.value);
      if (modelCtl) modelCtl.refresh();
      commit();
    });
    let previous = harness.value;
    harness.addEventListener("change", function () {
      if (previous === "werk" && cb) model.value = cb.modelSelection(model.value.trim(), "").model;
      previous = harness.value;
      sync("", "");
      if (modelCtl) modelCtl.refresh();
      commit();
    });
    return [harness, modelCell, effort];
  }

  function slotRow(size, slot, fallback, readOnly, canClear, update) {
    const row = el("tr", "bm-slot");
    row.dataset.bundleSlot = size || "*";
    const tier = el("th", "mono", M.sh(size || "*"));
    tier.scope = "row";
    row.append(tier);
    const action = el("td", "bm-slot-action");
    function active(value) {
      row.replaceChildren(tier);
      slotFields(value, size, readOnly, function (updated) { slot = updated; update(updated); }).forEach(function (control) {
        const td = el("td");
        td.append(control);
        row.append(td);
      });
      action.replaceChildren();
      if (size && !readOnly) {
        const reset = btn("x", "×", function () {
          if (slot) update(null);
          slot = null;
          unset();
        }, matrixText("reset", M.sh(size)));
        reset.disabled = Boolean(slot) && !canClear;
        action.append(reset);
      }
      row.append(action);
    }
    function unset() {
      const sink = el("td", "is-sink mono", matrixText("caller_default", size));
      sink.colSpan = 3;
      action.replaceChildren();
      if (!readOnly) action.append(btn("btn ghost", matrixText("assign"), function () {
        active({ harness: fallback, model: "" });
        row.querySelector(".tr-bundle-model").focus();
      }));
      row.replaceChildren(tier, sink, action);
    }
    if (slot) active(slot); else unset();
    return row;
  }

  function bundlePanel(host, box, head, close, isNew) {
    const S = host.S, view = S.view, selected = S.selected;
    const seedHarness = (view.harnesses && view.harnesses[0]) || M.PALETTE[0];
    const legacyProject = Boolean(selected.legacy);
    const bundle = isNew ? S.bundleDraft : legacyProject ? M.findBundle(view, selected.name) : M.findGlobalBundle(view, selected.name);
    if (!bundle) return;
    box.setAttribute("aria-label", isNew ? tr("js.settings.tier_routing.kind.bundle") : tr("js.settings.tier_routing.modal.bundle", bundle.name));
    const readOnly = !host.editable || S.scope === "project" || bundle.read_only;
    const multi = Boolean(bundle.slots);
    head.append(el("b", "mono iname", isNew ? tr("js.settings.tier_routing.modal.new_bundle") : bundle.name),
      el("span", "tag " + (multi ? "bundle" : "mine"), matrixText(multi ? "multi" : "legacy")), el("span", "sp"));
    if (S.scope === "project" && !legacyProject && host.canEditGlobal) {
      const jump = btn("btn ghost", matrixText("edit_global"), function () { host.editGlobal(bundle.name); });
      jump.classList.add("bm-jump");
      head.append(jump);
    }
    head.append(close);
    box.append(head);

    const body = el("div", "insp-body");
    const err = el("p", "ierr");
    err.hidden = true;
    err.setAttribute("role", "alert");
    function fail(text) { err.textContent = text; err.hidden = !text; }
    const meta = el("div", "bm-meta-bar");
    const name = el("input", "inp mono");
    name.value = bundle.name;
    name.disabled = readOnly;
    name.setAttribute("aria-label", tr("js.settings.tier_routing.name"));
    name.addEventListener("input", function () { if (isNew) bundle.name = name.value; });
    meta.append(name);
    if (!readOnly && !isNew) {
      const rename = btn("btn ghost", matrixText("rename"), function () {
        const next = name.value.trim();
        if (next === bundle.name) return;
        const why = slug(host, next);
        if (why) { fail(why); return; }
        host.renameBundle(bundle.name, next);
      });
      meta.append(rename);
    }
    function store(value, rebuild) {
      if (isNew) {
        if (rebuild) {
          S.bundleDraft = Object.assign({ name: name.value }, value);
          host.select(selected);
        } else {
          Object.assign(bundle, value);
          renderPreview();
        }
      } else {
        host.edit(tr("js.settings.tier_routing.edit.edit_bundle", bundle.name), function (routing) {
          routing.bundles = routing.bundles || {};
          routing.bundles[bundle.name] = typeof value === "function" ? value(routing.bundles[bundle.name]) : value;
        });
      }
    }
    function singleSlot() {
      const { harness, model, provider, effort } = bundle;
      const value = { harness: harness || seedHarness, model: model || "" };
      if (provider) value.provider = provider;
      if (effort) value.effort = effort;
      return value;
    }
    if (!readOnly) {
      const modes = el("div", "seg bm-mode");
      [true, false].forEach(function (nextMulti) {
        const mode = btn(nextMulti === multi ? "on" : "", matrixText(nextMulti ? "multi" : "legacy"), function () {
          if (nextMulti === multi) return;
          if (nextMulti) {
            const slot = singleSlot();
            store({ slots: slot.model ? { large: slot } : {} }, true);
          } else store(bundle.slots.large || M.SIZES.map(function (size) { return bundle.slots[size]; }).find(Boolean) || { harness: seedHarness, model: "" }, true);
        });
        mode.setAttribute("aria-pressed", String(nextMulti === multi));
        modes.append(mode);
      });
      meta.append(modes);
    } else meta.append(el("span", "tag", matrixText("read_only")));
    body.append(meta);

    const scroll = el("div", "bm-edit-wrap"), table = el("table", "bm-edit-tbl");
    const thead = el("thead"), header = el("tr"), tbody = el("tbody");
    [matrixText("tier"), tr("js.settings.tier_routing.harness"), tr("js.settings.tier_routing.model"),
      tr("js.settings.tier_routing.effort"), matrixText("action")].forEach(function (text) {
      const th = el("th", "", text);
      th.scope = "col";
      header.append(th);
    });
    thead.append(header);
    const columns = el("colgroup");
    ["bm-tier-col", "bm-harness-col", "", "bm-effort-col", "bm-action-col"].forEach(function (className) {
      columns.append(el("col", className));
    });
    table.append(columns, thead, tbody);
    (multi ? M.SIZES : [""]).forEach(function (size) {
      tbody.append(slotRow(size, multi ? bundle.slots[size] : singleSlot(), seedHarness, readOnly,
        isNew || !multi || Object.keys(bundle.slots).length > 1, function (slot) {
          if (!multi) { store(slot); return; }
          function setSlot(current) {
            const slots = Object.assign({}, current.slots);
            if (slot) slots[size] = slot; else if (isNew || Object.keys(slots).length > 1) delete slots[size];
            return { slots: slots };
          }
          store(isNew ? setSlot(bundle) : setSlot);
        }));
    });
    scroll.append(table);
    body.append(scroll, err);
    const preview = el("div", "itrace bm-preview");
    const previewCells = el("div", "bm-preview-strip");
    preview.append(el("b", "", matrixText("preview")), previewCells);
    function renderPreview() {
      previewCells.replaceChildren();
      M.SIZES.forEach(function (size) {
        const slot = multi ? bundle.slots[size] : singleSlot();
        const route = isNew ? (slot?.model ? slot : {}) : (bundle.routes || []).find(function (r) { return r.size === size; }) || bundle.route || {};
        const sink = route.caller_sink || (multi && !slot) || M.isDynamicRoute(route);
        const cell = el("div", "bm-preview-cell" + (sink ? " bm-preview-sink" : ""));
        cell.append(el("b", "sz", M.sh(size)));
        if (sink) {
          const caller = el("span", "is-sink mono", "caller." + size);
          caller.title = caller.textContent;
          cell.append(caller);
        }
        if (!sink && route.harness) cell.append(G.slotChip(route));
        const summary = route.error || route.binding_error || (sink ? "" : G.slotSummary(route));
        if (summary) {
          const result = el("span", "bm-cell-txt mono", summary);
          result.title = summary;
          cell.append(result);
        }
        previewCells.append(cell);
      });
    }
    renderPreview();
    body.append(preview);
    const refs = bundle.inbound || [];
    if (refs.length) body.append(el("p", "hint tr-inbound", tr("js.settings.tier_routing.inbound", M.refsText(refs))));
    box.append(body);

    const foot = el("div", "insp-foot");
    if (isNew) {
      foot.append(btn("btn pri tr-save", tr("js.settings.tier_routing.bundle.add"), function () {
        const nm = name.value.trim(), why = slug(host, nm);
        if (why) { fail(why); return; }
        const value = multi ? { slots: bundle.slots } : singleSlot();
        if (multi ? !Object.keys(value.slots).length : !value.model) { fail(tr("js.settings.tier_routing.bundle.model_required")); return; }
        S.bundleDraft = null;
        S.selected = { type: "bundle", name: nm };
        host.edit(tr("js.settings.tier_routing.edit.add_bundle", nm), function (r) { r.bundles = r.bundles || {}; r.bundles[nm] = value; });
      }));
    } else if (!readOnly || (host.editable && legacyProject && S.scope === "project")) {
      foot.append(btn("btn danger tr-delete", matrixText("remove"), function () {
        if (!legacyProject && (bundle.refs || refs.length)) { fail(tr("js.settings.tier_routing.refused_delete", M.refsText(refs))); return; }
        host.select(null);
        host.edit(tr("js.settings.tier_routing.edit.delete_bundle", bundle.name), function (r) { delete r.bundles[bundle.name]; });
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
    }));
    harnesses.forEach(function (h) {
      const o = el("option", "", h + ".*");
      o.value = h + ".*";
      hGroup.append(o);
    });
    targetSel.append(hGroup);
    if (host.S.view && host.S.view.bundles && host.S.view.bundles.length) {
      const bGroup = document.createElement("optgroup");
      bGroup.label = tr("js.settings.tier_routing.group.bundles");
      host.S.view.bundles.forEach(function (b) {
        const o = el("option", "", b.name);
        o.value = M.bundleTarget(b);
        bGroup.append(o);
      });
      targetSel.append(bGroup);
    }
    const hint = el("p", "grp-hint");
    function syncHint() {
      const v = targetSel.value;
      if (!v) hint.textContent = tr(host.S.scope === "project" ? "js.settings.tier_routing.group.caller_project_hint" : "js.settings.tier_routing.group.caller_hint");
      else hint.textContent = tr("js.settings.tier_routing.group.target_hint", v);
    }
    targetSel.addEventListener("change", syncHint);
    syncHint();
    const ok = btn("btn pri", tr("js.settings.tier_routing.group.add"));
    ok.type = "submit";
    mainRow.append(input, targetSel, ok, btn("btn ghost", tr("js.settings.tier_routing.cancel"), function () { host.select(null); }), err);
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
    const close = btn("x close", "×", function () { host.select(null); }, tr("js.settings.tier_routing.insp.close"));
    if (S.selected.type === "node") {
      const node = M.findNode(S.view, S.selected.name);
      if (node) nodePanel(host, box, head, close, node);
    } else if (S.selected.type === "newgroup") groupPanel(host, box, head, close);
    else bundlePanel(host, box, head, close, S.selected.type === "newbundle");
    if (!host.editable) box.querySelectorAll("select, input, button:not(.close):not(.bm-jump)").forEach(function (c) { c.disabled = true; });
    return box;
  }

  // The panel stays under .tr-card for styling and scoped queries. Fixed
  // positioning escapes the graph's clipping without reserving canvas space.
  function floating(host) {
    let box = null, sizeObserver = null;
    function anchor() {
      const sel = host.S.selected;
      if (!sel) return null;
      if (sel.type === "newgroup") return host.root.querySelector(".tr-add-group");
      if (sel.type === "newbundle") return host.root.querySelector(".addb");
      const key = sel.name.replace(/["\\]/g, "\\$&");
      if (sel.type === "bundle") {
        const scoped = sel.legacy ? '[data-bundle-matrix="legacy"] ' : "";
        return host.root.querySelector(scoped + '[data-bundle="' + key + '"]') || host.root.querySelector('[data-bundle="' + key + '"]');
      }
      return host.root.querySelector('[data-node="' + key + '"]');
    }
    function position() {
      if (!box) return;
      if (!host.root.isConnected) { close(); return; }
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
      if (e.target.closest && e.target.closest(".scb-pop, [data-tier-transfer], [data-settings-transfer], dialog.settings-transfer")) return;
      const target = anchor();
      if (!box.contains(e.target) && !(target && target.contains(e.target))) host.select(null);
    }
    function scroll(e) {
      if (box && box.contains(e.target)) return;
      position();
    }
    function close() {
      if (!box) return;
      const cb = window.WsSettingsCombobox;
      if (box.querySelector('input[aria-expanded="true"]') && cb && cb.closeActive) cb.closeActive();
      if (sizeObserver) { sizeObserver.disconnect(); sizeObserver = null; }
      document.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("resize", position);
      window.removeEventListener("scroll", scroll, true);
      box.remove();
      box = null;
    }
    function open() {
      close();
      box = render(host);
      host.root.append(box);
      position();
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
