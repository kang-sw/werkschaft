// Tier routing editor: anchored floating inspectors and group creation form.
// A node shows its default pointer and, behind a switch, one row per size
// exception. Each pointer names a tier target (a group, harness slot, or bundle;
// options that would close a cycle or pass the hop limit are disabled) or a
// concrete harness, model, and effort, which Global stores as a ws-pin-<id>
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
  const SCOPE_HINT_ID = "tr-concrete-scope-hint";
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
      if (!canAuthor(host)) {
        concrete.disabled = true;
        if (host.S.scope === "project") concrete.setAttribute("aria-describedby", SCOPE_HINT_ID);
      }
    }
    return seg;
  }
  function hasDefault(node, selector) {
    return Boolean(node.pointers["*"] || (node.defaults && (node.defaults["*"] || node.defaults[selector])));
  }
  // Global alone may store bundles, so only its pointers can name a new concrete model.
  function canAuthor(host) {
    return Boolean(host.editable && host.S.scope === "global" && window.WsTierPins && window.WsTierBundleModal && window.WsTierBundleModal.buildSlotControls);
  }

  // tierRow is one tier pointer: a target select and, for a node or harness
  // slot, whether it passes the requested size (*) or pins one.
  function tierRow(host, node, selector, st) {
    const view = host.S.view, primary = selector === "*";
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
    const currentRoute = (node.routes || []).find(function (r) { return r.size === selector; });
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

  // concreteRows edits one concrete model. Input that is not complete yet waits
  // in the editor state; once it is valid, the bundle and its pointer are one edit.
  function concreteRows(host, node, selector, st) {
    const pins = window.WsTierPins;
    if (!canAuthor(host)) {
      const value = el("p", "tr-cx-value mono", pinLabel(st.pin));
      value.title = value.textContent;
      return [value];
    }
    const S = host.S, global = S.scopes.global, held = host.inspectorState.pending;
    const slot = Object.assign({}, st.pending ? st.pending.slot : pins.slotOf(st.pin));
    let basis = st.basis, stored = st.pin ? JSON.stringify(pins.slotOf(st.pin)) : "";
    const msg = el("p", "tr-row-msg");
    msg.setAttribute("role", "status");
    let controls = null;
    function sync() {
      const why = pins.slotError(slot), invalid = why.indexOf("invalid_") === 0;
      msg.hidden = !why;
      msg.classList.toggle("bad", invalid);
      msg.textContent = !why ? ""
        : invalid ? say("js.settings.tier_routing.insp.concrete.invalid", "{0}: this value cannot be used.", tr("js.settings.tier_routing." + why.slice("invalid_".length)))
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
        done = pins.writePin(r, {
          node: node.name, selector: selector, slot: slot,
          taken: S.view.nodes.map(function (n) { return n.name; })
            .concat(Object.keys((global.saved && global.saved.bundles) || {}), (S.view.bundles || []).map(function (b) { return b.name; }), global.pendingRename ? [global.pendingRename.from] : []),
          externalRefs: function (name) { return pins.externalRefs(S.view, name); }
        });
        // Further input before the daemon's preview arrives continues from here.
        basis = basisOf(done.name, r.bundles[done.name]);
        stored = JSON.stringify(pins.slotOf(r.bundles[done.name]));
        held.delete(st.key);
      });
      if (done && done.action === "copied") host.toast(say("js.settings.tier_routing.insp.concrete.detached", "{0} now has its own copy. The other pointers keep the previous model.", pointerLabel(node, selector)), "ok", true);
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
      const refs = pins.countRefs(global.cur, st.pin.name) + pins.externalRefs(S.view, st.pin.name);
      if (refs > 1) out.push(el("p", "hint tr-cx-shared", say("js.settings.tier_routing.insp.concrete.shared_hint", "{0} pointers use this model. Editing gives this one its own copy.", refs)));
      else if (own(global.saved && global.saved.bundles, st.pin.name)) out.push(el("p", "hint tr-cx-saved", say("js.settings.tier_routing.insp.concrete.saved_hint", "Saved in Global. Edits also reach projects that point at it.")));
    }
    return out;
  }

  function pointerRows(host, node, selector, st) {
    return st.mode === "concrete" ? concreteRows(host, node, selector, st) : st.mode === "tier" ? tierRow(host, node, selector, st) : [];
  }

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
    const single = M.isSingleSourceRole && M.isSingleSourceRole(node.name);
    const kindKey = single ? "" : node.kind === "role" ? "js.settings.tier_routing.kind.role" : node.kind === "user" ? "js.settings.tier_routing.kind.user" : "js.settings.tier_routing.kind.group";
    head.append(el("b", "mono iname", single ? G.roleTitle(node) : node.name));
    if (single) {
      head.append(el("span", "tag single-tag", say("js.settings.tier_routing.single_source.tag", "Single source")));
      if (node.preview) head.append(el("span", "tag preview-tag", say("js.settings.tier_routing.single_source.preview", "Preview")));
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
    if (node.preview) {
      // The synthesized decision preview is display-only: no picker is
      // rendered, so nothing about it can reach a saved routing value.
      const route = M.resolvedSingleRoute ? M.resolvedSingleRoute(node) : null;
      const resolved = route && route.model
        ? [route.harness, route.model, route.effort].filter(Boolean).join(" · ")
        : dispToken(node.pointers["*"] || "");
      body.append(starHead,
        el("p", "hint tr-preview-note", say("js.settings.tier_routing.single_source.preview_note", "Preview node — not included in saved settings. Default resolved target: {0}", resolved)),
        el("p", "hint tr-single-resolved", resolved));
    } else {
      body.append(starHead, ...pointerRows(host, node, "*", star));
    }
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
      const route = M.resolvedSingleRoute ? M.resolvedSingleRoute(node) : null;
      const resolved = route && route.model
        ? [route.harness, route.model, route.effort].filter(Boolean).join(" · ")
        : "";
      body.append(el("p", "hint tr-single-note", say("js.settings.tier_routing.single_source.note", "Single-source role — one target only, no per-size exceptions.")));
      if (resolved) body.append(el("p", "hint tr-single-resolved", resolved));
    } else {
      body.append(...exceptions(host, node));
    }
    const trace = el("div", "itrace");
    trace.append(el("b", "", tr("js.settings.tier_routing.live_trace")));
    const lines = el("div", "tlines");
    const traceRoutes = single
      ? (M.resolvedSingleRoute && M.resolvedSingleRoute(node) ? [M.resolvedSingleRoute(node)] : [])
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
    const outer = collecting, owned = [];
    collecting = owned;
    try {
      if (S.selected.type === "node") {
        const node = M.findNode(S.view, S.selected.name);
        if (node) nodePanel(host, box, head, close, node);
      } else if (S.selected.type === "newgroup") groupPanel(host, box, head, close);
    } finally {
      collecting = outer;
      if (owned.length) panelDisposers.set(box, owned);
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
      rebuilding = true;
      gone.remove();
      rebuilding = false;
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
