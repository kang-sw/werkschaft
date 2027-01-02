// Tier routing editor: anchored floating inspectors and group creation form.
// A node shows its default pointer and, behind a switch, one row per size
// exception. Each pointer names a tier target (a group, harness slot, or bundle;
// options that would close a cycle or pass the hop limit are disabled) or a
// concrete harness, model, and effort, stored in this scope as a ws-pin-<id>
// bundle (tier-pins.ts). Below them sit the live trace and, for your own groups,
// delete. Every change is an edit of the draft through the host; nothing here
// writes or resolves. A choice that is not routing yet (a mode just picked,
// incomplete concrete input) waits in host.inspectorState.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const TB = window.WsTierBadges;
  const tr = (...args) => window.wsT(...args);
  const say = (key, fallback, ...args) => G.text(key, fallback, ...args);
  const el = G.el, btn = G.btn, dispHarness = G.dispHarness, dispToken = G.dispToken, pinLabel = G.pinLabel;
  const RETIRED = "pi";
  // Set while a panel is replaced by its own newer rendering, when losing focus
  // is not the user leaving a field.
  let rebuilding = false;
  // Dispose callbacks of the controls built by the panel render in progress
  // (rendering is synchronous), and the ones each finished panel owns. A panel
  // that is replaced or closed runs its callbacks, so the global choices hooks
  // of its model pickers do not pile up across rebuilds.
  let collecting = null;
  const panelDisposers = new WeakMap();
  function ownControls(controls) {
    if (collecting && controls && typeof controls.dispose === "function") collecting.push(controls.dispose);
    return controls;
  }
  function disposePanel(box) {
    const list = box && panelDisposers.get(box);
    if (!list) return;
    panelDisposers.delete(box);
    list.forEach(function (fn) { fn(); });
  }

  function option(value, text) {
    const node = el("option", "", text);
    node.value = value;
    return node;
  }
  // ctl names a control "<group>:<part>" so focus finds it again after a rebuild.
  function ctl(node, key) { node.dataset.inspCtl = key; return node; }
  function retiredLabel() { return RETIRED + " (" + tr("js.settings.tier_routing.retired_pi") + ")"; }
  function disabledTarget(h) { return M.harnessTarget ? M.harnessTarget(h) : (String(h || "").trim().toLowerCase() === "pi" ? "werk" : String(h || "").trim().toLowerCase()); }
  function disabledText(h) { return tr("js.settings.tier_routing.disabled.reference", dispHarness(disabledTarget(h) || h)); }
  function disabledOptionLabel(h) {
    const base = h === RETIRED ? retiredLabel() : dispHarness(h);
    return base + " (" + tr("js.settings.tier_routing.disabled.tag") + ")";
  }
  function slug(host, name) {
    const view = host.S.view, pins = window.WsTierPins;
    if (!M.SLUG.test(name)) return tr("js.settings.tier_routing.name.hint");
    if (M.RESERVED_TIERS && M.RESERVED_TIERS.indexOf(name) >= 0) return tr("js.settings.tier_routing.name_reserved", name);
    if (pins && pins.reservedNameError(name, { isNew: true })) return say("js.settings.tier_routing.modal.name_reserved_prefix", "Names starting with {0} are reserved. Pick another name.", pins.PIN_PREFIX);
    if (M.findNode(view, name) || M.findBundle(view, name)) return tr("js.settings.tier_routing.name_taken", name);
    const pr = host.S.scope === "global" && host.S.scopes && host.S.scopes.global ? host.S.scopes.global.pendingRename : null;
    if (pr && pr.from === name) return tr("js.settings.tier_routing.modal.pending_rename_from_taken", name);
    return "";
  }

  // ---- one pointer's state
  function own(map, key) { return Boolean(map) && Object.prototype.hasOwnProperty.call(map, key); }
  // overriddenSizes lists the stored size exceptions; a packaged default is none.
  function overriddenSizes(node) {
    const stored = node.kind === "user" ? node.pointers : node.overrides;
    return M.SIZES.filter(function (size) { return own(stored, size); });
  }
  function pointerLabel(node, selector) { return node.name + (selector === "*" ? "" : " " + M.sh(selector)); }
  // basisOf identifies what a row showed when a choice was held. Undo or another
  // edit changes it, and the held choice stops applying.
  function basisOf(pointer, slot) { return slot ? pointer + "\n" + JSON.stringify(window.WsTierPins.slotOf(slot)) : pointer; }
  function pointerState(host, node, selector) {
    const pins = window.WsTierPins, pointer = node.pointers[selector] || "";
    const pin = pins ? pins.pinForPointer(pointer, host.S.view.bundles) : null;
    const key = node.name + "\n" + selector, basis = basisOf(pointer, pin);
    const held = host.inspectorState.pending.get(key);
    const pending = held && held.basis === basis ? held : null;
    const stored = pin ? "concrete" : pointer || selector === "*" ? "tier" : "follow";
    return { key: key, pointer: pointer, pin: pin, basis: basis, pending: pending, stored: stored, mode: pending ? pending.mode : stored };
  }
  function forget(host, node) {
    ["*"].concat(M.SIZES).forEach(function (selector) { host.inspectorState.pending.delete(node.name + "\n" + selector); });
    host.inspectorState.expanded.delete(node.name);
  }

  // modeControl picks how a pointer is chosen. A pick alone only re-renders,
  // unless it drops a stored pointer: leaving a concrete model clears it rather
  // than writing an explicit caller, and following the default clears a size.
  function modeControl(host, node, selector, st) {
    const pins = window.WsTierPins, primary = selector === "*", held = host.inspectorState;
    if (primary && !pins) return null;
    const seg = el("div", "seg tr-mode");
    seg.setAttribute("role", "group");
    seg.setAttribute("aria-label", say("js.settings.tier_routing.insp.mode", "Target type") + " " + M.sh(selector));
    function add(mode, label, hint, pick) {
      const b = btn("", label, function () { if (st.mode !== mode) pick(); });
      b.title = hint;
      b.dataset.mode = mode;
      b.setAttribute("aria-pressed", String(st.mode === mode));
      seg.append(ctl(b, selector + ":mode-" + mode));
      return b;
    }
    function hold(mode) {
      const typed = st.pending && pins && pins.slotError(st.pending.slot) ? st.pending.slot : {};
      held.pending.set(st.key, { mode: mode, basis: st.basis, slot: typed });
      host.refreshInspector();
    }
    function clear(next) {
      const fallback = (node.defaults && node.defaults[selector]) || "";
      const fallbackLabel = dispToken(fallback);
      const label = primary || !hasDefault(node, selector)
        ? tr("js.settings.tier_routing.edit.pointer", pointerLabel(node, selector), fallbackLabel || tr("js.settings.tier_routing.caller.title"))
        : tr("js.settings.tier_routing.edit.follow", pointerLabel(node, selector));
      host.edit(label, function (r) {
        M.clearSel(r, node.name, selector);
        held.pending.delete(st.key);
        if (primary) return;
        held.expanded.add(node.name);
        if (next === "tier") held.pending.set(st.key, { mode: "tier", basis: fallback, slot: {} });
      });
    }
    if (!primary) {
      add("follow", say("js.settings.tier_routing.insp.mode.follow", "Follow default"), tr(hasDefault(node, selector) ? "js.settings.tier_routing.insp.follow" : "js.settings.tier_routing.insp.none"), function () {
        if (st.pointer) { clear("follow"); return; }
        held.pending.delete(st.key);
        host.refreshInspector();
      });
    }
    add("tier", say("js.settings.tier_routing.insp.mode.tier", "Tier"), say("js.settings.tier_routing.insp.mode.tier_hint", "Point at a group, harness slot, or bundle"), function () {
      if (st.stored === "concrete") clear("tier"); else hold("tier");
    });
    if (pins) {
      const concrete = add("concrete", say("js.settings.tier_routing.insp.mode.concrete", "Concrete"), say("js.settings.tier_routing.insp.mode.concrete_hint", "Pick a harness, model, and effort directly"), function () { hold("concrete"); });
      concrete.disabled = !canAuthor(host);
    }
    return seg;
  }
  function hasDefault(node, selector) {
    return Boolean(node.pointers["*"] || (node.defaults && (node.defaults["*"] || node.defaults[selector])));
  }
  function canAuthor(host) {
    return Boolean(host.editable && window.WsTierPins && typeof window.WsTierBundleModal?.buildSlotControls === "function");
  }

  // tierRow is one tier pointer: a target select and, for a node or harness
  // slot, whether it passes the requested size (*) or pins one.
  function tierRow(host, node, selector, st) {
    const view = host.S.view, primary = selector === "*", single = M.nodeIsSingleSource(node);
    const d = M.decode(st.pointer, view);
    const row = el("div", "prow");
    const target = ctl(el("select", "sel mono"), selector + ":target");
    target.setAttribute("aria-label", tr("js.settings.tier_routing.target") + " " + M.sh(selector));
    // "No pointer" is only expressible on "*" where the packaged graph has none.
    const noneOk = node.kind === "user" || !(node.defaults && node.defaults[selector]);
    if (primary) target.append(option("caller:", tr("js.settings.tier_routing.caller.title")));
    else if (!st.pointer) target.append(option("", say("js.settings.tier_routing.insp.choose_target", "Choose a target…")));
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
    const storedHarness = d.kind === "harness" ? d.name : "";
    const currentRoute = selector === "*" && single ? M.resolvedSingleRoute(node) : (node.routes || []).find(function (r) { return r.size === selector; });
    const routeDisabled = currentRoute ? M.routeDisabledHarness(view, currentRoute) : "";
    const storedRouteDisabled = Boolean(routeDisabled && storedHarness &&
      (M.harnessTarget(routeDisabled) === M.harnessTarget(storedHarness) || routeDisabled === storedHarness));
    const harnessDisabled = function (h) { return M.harnessDisabled(view, h) || (h === storedHarness && storedRouteDisabled); };
    const selectable = M.PALETTE.filter(function (h) { return !harnessDisabled(h); })
      .concat(view.harnesses.filter(function (h) {
        return M.PALETTE.indexOf(h) < 0 && d.kind === "harness" && d.name === h && !harnessDisabled(h);
      }));
    const storedDisabled = storedHarness && (storedHarness === RETIRED || harnessDisabled(storedHarness)) ? [storedHarness] : [];
    selectable.concat(storedDisabled)
      .filter(function (h, i, all) { return all.indexOf(h) === i; })
      .forEach(function (h) {
        const disabled = harnessDisabled(h);
        const opt = option("harness:" + h, disabled ? disabledOptionLabel(h) : h === RETIRED ? retiredLabel() : dispHarness(h));
        if (disabled) { opt.disabled = true; opt.dataset.tierDisabled = disabledTarget(h) || h; }
        harnesses.append(opt);
      });
    if (!primary) harnesses.append(option("caller:@caller", tr("js.settings.tier_routing.dynamic.caller")));
    harnesses.append(option("lead:@lead", tr("js.settings.tier_routing.dynamic.lead")));
    target.append(harnesses);
    const sourceSize = selector !== "*" ? selector : "";
    const storedBundle = d.kind === "bundle" ? d.name : "";
    const storedSize = d.size || "*";
    const storedBundleDisabled = storedBundle && M.bundleDisabledHarness ? M.bundleDisabledHarness(view, storedBundle, d.size, sourceSize) : "";
    function bundleOfferedDisabled(b) {
      if (!M.bundleDisabledHarness) return "";
      if (!b.slots) return M.bundleDisabledHarness(view, b, "", sourceSize);
      if (M.SIZES.some(function (s) { return !M.bundleDisabledHarness(view, b, s, sourceSize); })) return "";
      for (const s of M.SIZES) {
        const off = M.bundleDisabledHarness(view, b, s, sourceSize);
        if (off) return off;
      }
      return M.bundleDisabledHarness(view, b, "*", sourceSize);
    }
    const offered = M.visibleBundles(view.bundles);
    if (offered.length) {
      const bundles = document.createElement("optgroup");
      bundles.label = tr("js.settings.tier_routing.group.bundles");
      offered.forEach(function (b) {
        const isStored = storedBundle === b.name;
        const off = isStored && storedBundleDisabled ? storedBundleDisabled : bundleOfferedDisabled(b);
        if (off && !isStored) return;
        const o = option("bundle:" + b.name, off ? tr("js.settings.tier_routing.disabled.option", b.name) : b.name);
        if (off) { o.disabled = true; o.dataset.tierDisabled = disabledTarget(off) || off; o.title = disabledText(off); }
        bundles.append(o);
      });
      if (bundles.children.length) target.append(bundles);
    }
    const size = ctl(el("select", "sel mono sizesel"), selector + ":size");
    size.setAttribute("aria-label", tr("js.settings.tier_routing.insp.size_mode"));
    const want = primary && (d.kind === "none" || d.kind === "caller") ? "caller:" : st.pointer ? d.kind + ":" + d.name : "";
    if (!Array.from(target.options).some(function (o) { return o.value === want; })) {
      const fallback = option(want, st.pointer);
      if (d.kind === "bundle" && storedBundleDisabled) {
        fallback.textContent = tr("js.settings.tier_routing.disabled.option", st.pointer);
        fallback.disabled = true;
        fallback.dataset.tierDisabled = disabledTarget(storedBundleDisabled) || storedBundleDisabled;
        fallback.title = disabledText(storedBundleDisabled);
      }
      target.append(fallback);
    }
    target.value = want;
    size.value = d.size ? d.size : "*";
    // A native <option> cannot hold a span: the selected bundle's badge sits beside.
    const badge = TB ? TB.refCarrier() : null;
    function sync() {
      const [kind, name] = target.value.split(":");
      const bundle = kind === "bundle" && M.findBundle(view, name);
      const isStoredBundle = Boolean(bundle && storedBundle === name);
      const prev = size.value || storedSize;
      const choices = [["*", tr("js.settings.tier_routing.size.pass")]].concat(M.SIZES.map(function (s) { return [s, s]; }));
      const opts = [];
      choices.forEach(function (pair) {
        const val = pair[0], base = pair[1];
        const off = bundle && bundle.slots && M.bundleDisabledHarness ? M.bundleDisabledHarness(view, bundle, val, sourceSize) : "";
        if (off && !(isStoredBundle && val === storedSize)) return;
        const o = option(val, off ? tr("js.settings.tier_routing.disabled.option", base) : base);
        if (off) { o.disabled = true; o.dataset.tierDisabled = disabledTarget(off) || off; o.title = disabledText(off); }
        opts.push(o);
      });
      size.replaceChildren(...opts);
      const keep = opts.find(function (o) { return o.value === prev; });
      const chosen = keep || opts.find(function (o) { return o.value === "*" && !o.disabled; }) || opts.find(function (o) { return !o.disabled; }) || opts[0];
      size.value = chosen ? chosen.value : "";
      size.disabled = !target.value || (kind === "caller" && name === "" && d.kind !== "caller") || (kind === "bundle" && !bundle?.slots);
      if (size.disabled) size.value = "*";
      const pinned = !size.disabled && size.value !== "*" ? size.value : "";
      const effectiveSize = bundle && bundle.slots ? (pinned || sourceSize) : "";
      if (badge) TB.syncRef(badge, host.S, kind === "bundle" ? name : "", effectiveSize, bundle || null);
    }
    sync();
    function commit(sizeChanged) {
      sync();
      if (!target.value) return;
      const kind = target.value.split(":")[0], name = target.value.slice(kind.length + 1);
      let pointer, shown;
      if (primary && target.value === "caller:") {
        pointer = sizeChanged ? M.encode({ kind: "caller", name: "@caller", size: size.value }) : noneOk ? "" : "@caller.*";
        shown = pointer || tr("js.settings.tier_routing.caller.title");
      } else {
        pointer = M.encode({ kind: kind, name: name, size: kind === "bundle" && size.disabled ? "" : size.value });
        shown = dispToken(pointer);
      }
      host.edit(tr("js.settings.tier_routing.edit.pointer", pointerLabel(node, selector), shown), function (r) {
        M.setPtr(r, node.name, selector, pointer);
        host.inspectorState.pending.delete(st.key);
      });
    }
    target.addEventListener("change", function () { commit(); });
    size.addEventListener("change", function () { commit(true); });
    row.append(target);
    if (badge) row.append(badge);
    row.append(size);
    row.title = tr("js.settings.tier_routing.dynamic.bare_hint");
    const out = [row];
    const edge = node.edges.find(function (e) { return e.selector === selector && e.dangling; });
    if (edge) {
      const missing = tr("js.settings.tier_routing.matrix.dangling", edge.target || edge.to);
      row.classList.add("tr-dangling");
      target.title = missing;
      target.setAttribute("aria-invalid", "true");
      out.push(el("p", "tr-row-msg bad", missing));
    }
    const route = currentRoute;
    const bundleDisabled = d.kind === "bundle" && M.bundleDisabledHarness ? M.bundleDisabledHarness(view, d.name, d.size, sourceSize) : "";
    const disabledHarness = d.kind === "harness" && harnessDisabled(d.name) ? d.name : bundleDisabled || M.routeDisabledHarness(view, route);
    if (disabledHarness) {
      const msg = disabledText(disabledHarness);
      row.classList.add("tr-disabled");
      row.dataset.tierDisabled = disabledTarget(disabledHarness) || disabledHarness;
      target.title = msg;
      const note = el("p", "tr-row-msg tr-warning tr-disabled-ref", msg);
      note.dataset.tierDisabled = disabledTarget(disabledHarness) || disabledHarness;
      out.push(note);
    }
    return out;
  }

  // The effective view can hide a shadowed Global name. Keep both layers'
  // saved and working names reserved across edits, including a staged rename.
  function scopeNames(scope) {
    const names = new Set();
    for (const routing of [scope.saved, scope.cur]) {
      for (const name of Object.keys(routing?.nodes || {})) names.add(name);
      for (const name of Object.keys(routing?.bundles || {})) names.add(name);
    }
    if (scope.pendingRename) names.add(scope.pendingRename.from);
    return names;
  }

  // concreteRows edits one concrete model. Input that is not complete yet waits
  // in the editor state; once it is valid, the bundle and its pointer are one edit.
  function concreteRows(host, node, selector, st) {
    const pins = window.WsTierPins;
    if (!canAuthor(host)) {
      const value = el("p", "tr-cx-value mono", pinLabel(st.pin));
      value.title = value.textContent;
      return [value];
    }
    const S = host.S, active = S.scopes[S.scope], held = host.inspectorState.pending;
    const externalRefs = (name) => pins.externalRefs(S.view, name, S.scope);
    const draft = S.scope === "project" && S.view.inherits ? S.view.routing : active.cur;
    const refs = st.pin ? pins.countRefs(draft, st.pin.name) + externalRefs(st.pin.name) : 0;
    const slot = Object.assign({}, st.pending ? st.pending.slot : pins.slotOf(st.pin));
    let basis = st.basis, stored = st.pin ? JSON.stringify(pins.slotOf(st.pin)) : "";
    const msg = el("p", "tr-row-msg");
    msg.setAttribute("role", "status");
    let controls = null;
    const INVALID_SLOT_FIELD_KEYS = {
      invalid_harness: "js.settings.tier_routing.harness",
      invalid_model: "js.settings.tier_routing.model",
      invalid_effort: "js.settings.tier_routing.effort"
    };
    function sync() {
      const why = pins.slotError(slot);
      const invalidFieldKey = Object.prototype.hasOwnProperty.call(INVALID_SLOT_FIELD_KEYS, why) ? INVALID_SLOT_FIELD_KEYS[why] : "";
      const invalid = Boolean(invalidFieldKey);
      msg.hidden = !why;
      msg.classList.toggle("bad", invalid);
      msg.textContent = !why ? ""
        : invalid ? say("js.settings.tier_routing.insp.concrete.invalid", "{0}: this value cannot be used.", tr(invalidFieldKey))
        : tr(why === "missing_harness" ? "js.settings.tier_routing.modal.harness_required" : "js.settings.tier_routing.bundle.model_required") + " " + say("js.settings.tier_routing.insp.concrete.not_applied", "Not applied until complete.");
      [["harness", controls.harnessSel], ["model", controls.modelInput], ["effort", controls.effortSel]].forEach(function (pair) {
        if (why === "invalid_" + pair[0]) pair[1].setAttribute("aria-invalid", "true");
        else pair[1].removeAttribute("aria-invalid");
      });
    }
    function commit() {
      if (pins.slotError(slot)) return false;
      const value = JSON.stringify(pins.slotOf(slot));
      if (value === stored) { held.delete(st.key); return false; }
      let done = null;
      host.edit(tr("js.settings.tier_routing.edit.pointer", pointerLabel(node, selector), pinLabel(slot)), function (r) {
        const globalNames = scopeNames(S.scopes.global), taken = scopeNames(S.scopes.project);
        for (const bundle of S.view.global_bundles || []) globalNames.add(bundle.name);
        for (const name of globalNames) taken.add(name);
        for (const node of S.view.nodes) taken.add(node.name);
        for (const bundle of S.view.bundles || []) taken.add(bundle.name);
        done = pins.writePin(r, {
          node: node.name, selector: selector, slot: slot, scope: S.scope,
          view: S.view, globalNames, taken, externalRefs
        });
        // Further input before the daemon's preview arrives continues from here.
        basis = basisOf(done.name, r.bundles[done.name]);
        stored = JSON.stringify(pins.slotOf(r.bundles[done.name]));
        held.delete(st.key);
      });
      if (done && done.action === "copied" && refs > 1) host.toast(say("js.settings.tier_routing.insp.concrete.detached", "{0} now has its own copy. The other pointers keep the previous model.", pointerLabel(node, selector)), "ok", true);
      return Boolean(done);
    }
    controls = ownControls(window.WsTierBundleModal.buildSlotControls(slot, {
      size: selector,
      hasWerkCol: slot.harness === "werk",
      onChange: function (info) {
        held.set(st.key, { mode: "concrete", basis: basis, slot: Object.assign({}, slot) });
        sync();
        if (!(info.commit && commit()) && info.needsRebuild) host.refreshInspector();
      }
    }));
    // A typed model counts when the user leaves the field, also after a rebuild
    // replaced the input and its native change event with it.
    controls.modelInput.addEventListener("blur", function () { if (!rebuilding && held.has(st.key)) commit(); });
    const first = el("div", "tr-cx-line"), second = el("div", "tr-cx-line tr-cx-model");
    first.append(ctl(controls.harnessSel, selector + ":harness"));
    if (controls.providerWrap) first.append(ctl(controls.providerWrap, selector + ":provider"));
    ctl(controls.modelInput, selector + ":model");
    second.append(controls.modelCtl ? controls.modelCtl.node : controls.modelInput, ctl(controls.effortSel, selector + ":effort"));
    const box = el("div", "tr-cx");
    box.append(first, second);
    sync();
    const out = [box, msg];
    if (st.pin) {
      if (refs > 1) out.push(el("p", "hint tr-cx-shared", say("js.settings.tier_routing.insp.concrete.shared_hint", "{0} pointers use this model. Editing gives this one its own copy.", refs)));
      else if (S.scope === "global" && own(active.saved?.bundles, st.pin.name)) out.push(el("p", "hint tr-cx-saved", say("js.settings.tier_routing.insp.concrete.saved_hint", "Saved in Global. Edits also reach projects that point at it.")));
    }
    return out;
  }

  function pointerRows(host, node, selector, st) {
    return st.mode === "concrete" ? concreteRows(host, node, selector, st) : st.mode === "tier" ? tierRow(host, node, selector, st) : [];
  }

  // An explicit @caller or @lead target resolves through the launching
  // bundle first. The view's per-bundle preview (bundle.dynamic, resolved by
  // the backend) says which sizes stay on each bundle and which fall back to
  // the harness; the implicit caller sink stays harness-only and shows none.
  function bundleFirst(host, node) {
    const dynamic = (node.edges || []).some(function (e) { return e.kind === "@caller" || e.kind === "@lead"; });
    if (!dynamic) return [];
    const title = say("js.settings.tier_routing.dynamic.bundle_first.title", "Bundle first");
    const sect = el("section", "tr-dyn-bundles");
    sect.dataset.tierBundleFirst = "1";
    sect.setAttribute("aria-label", title);
    sect.append(el("div", "sect-lbl", title), el("p", "hint tr-dyn-hint", say("js.settings.tier_routing.dynamic.bundle_first.hint", "An agent launched from a bundle resolves @caller and @lead through that bundle first. A size without a slot falls back to the harness.")));
    const stays = say("js.settings.tier_routing.dynamic.bundle_first.stays", "On bundle");
    const fallback = say("js.settings.tier_routing.dynamic.bundle_first.fallback", "Harness fallback");
    function group(kind, label, entries) {
      const grp = el("span", "tr-dyn-grp " + (kind === "stays" ? "on" : "fall"));
      grp.dataset.tierBundleFirst = kind;
      grp.append(el("span", "tr-dyn-lbl", label));
      entries.forEach(function (d) {
        const hops = (d.route && d.route.hops) || [];
        const to = hops.length ? hops[hops.length - 1].to : "";
        const text = M.sh(d.size) + " → " + (d.bundle_hit ? [to, M.bindText(d.route)].filter(Boolean).join(" · ") : fallback);
        const sz = el("span", "sz tier-sz");
        sz.dataset.size = d.size;
        const ico = G.tierIcon(d.size, "", text);
        ico.setAttribute("role", "img");
        sz.append(ico);
        grp.append(sz);
      });
      return grp;
    }
    M.visibleBundles(host.S.view.bundles).forEach(function (b) {
      const rows = b.dynamic || [];
      if (!rows.length) return;
      const row = el("div", "tr-dyn-row");
      row.dataset.tierBundleFirstRow = b.name;
      row.append(el("code", "tr-dyn-name", b.name));
      const hit = rows.filter(function (d) { return d.bundle_hit; });
      const miss = rows.filter(function (d) { return !d.bundle_hit; });
      if (hit.length) row.append(group("stays", stays, hit));
      if (miss.length) row.append(group("fallback", fallback, miss));
      sect.append(row);
    });
    return [sect];
  }

  window.WsTierInspectorHelpers = {
    setRebuilding: function (v) { rebuilding = Boolean(v); },
    beginCollect: function () { const outer = collecting, owned = []; collecting = owned; return { outer: outer, owned: owned }; },
    endCollect: function (box, tok) { collecting = tok.outer; if (tok.owned.length) panelDisposers.set(box, tok.owned); },
    disposePanel,
    ctl, slug, overriddenSizes, pointerState, forget, modeControl, pointerRows, bundleFirst
  };
})();
