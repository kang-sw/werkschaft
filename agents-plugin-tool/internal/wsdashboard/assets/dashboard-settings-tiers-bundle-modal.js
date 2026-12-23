// Tier routing centered native <dialog> bundle editor modal.
// Keeps edits modal-local until Apply (one undoable host.edit), stages single
// saved-bundle renames for save-time inversion, and uses canonical badges and
// WsTierBundleOps for all pure transformations. Split helpers live in
// dashboard-settings-tiers-bundle-modal-{controls,render}.js.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const Ops = window.WsTierBundleOps;
  const TB = window.WsTierBadges;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn, dispHarness = G.dispHarness;
  const RETIRED = "pi";

  function option(value, text) {
    const node = el("option", "", text);
    node.value = value;
    return node;
  }

  function retiredLabel() {
    return RETIRED + " (" + tr("js.settings.tier_routing.retired_pi") + ")";
  }

  function harnessTarget(name) {
    if (M.harnessTarget) return M.harnessTarget(name);
    const s = String(name || "").trim().toLowerCase();
    return s === RETIRED ? "werk" : s;
  }
  function disabledText(name) {
    return tr("js.settings.tier_routing.disabled.reference", dispHarness(harnessTarget(name) || name));
  }
  function disabledOptionLabel(name) {
    const base = name === RETIRED ? retiredLabel() : dispHarness(name);
    return base + " (" + tr("js.settings.tier_routing.disabled.tag") + ")";
  }
  function normalizeDisabled(names) {
    const out = [];
    (Array.isArray(names) ? names : []).forEach(function (item) {
      const name = String(item == null ? "" : item).trim().toLowerCase();
      if (name && out.indexOf(name) < 0) out.push(name);
    });
    return out;
  }
  function viewDisabled(view, name) {
    if (M.harnessDisabled) return Boolean(M.harnessDisabled(view, name));
    const list = view && Array.isArray(view.disabled_harnesses) ? normalizeDisabled(view.disabled_harnesses) : [];
    const target = harnessTarget(name);
    return !!target && list.some(function (item) { return harnessTarget(item) === target; });
  }

  // buildSlotControls edits `slot` in place and reports each change through
  // opts.onChange({ needsRebuild, slot, commit }). commit is false only while
  // the user is still typing a model; a pick or a finished edit reports true.
  // Retained in this entry module so standalone callers loading only
  // model/graph/bundle-ops/bundle-modal can construct slot controls directly.
  function buildSlotControls(slot, opts) {
    opts = opts || {};
    const cb = window.WsSettingsCombobox;
    const size = opts.size || "";
    const readOnly = Boolean(opts.readOnly);
    const busy = Boolean(opts.busy);
    const inactive = readOnly || busy;
    const view = opts.view || (opts.host && opts.host.S && opts.host.S.view) || null;
    const disabled = typeof opts.isHarnessDisabled === "function"
      ? opts.isHarnessDisabled
      : function (h) { return viewDisabled(view, h); };
    const hasWerkCol = opts.hasWerkCol !== undefined ? Boolean(opts.hasWerkCol) : slot.harness === "werk";
    const sizeSuffix = size ? " " + M.sh(size) : "";
    let providerExplicit = Boolean(opts.providerExplicit);

    const harnessSel = el("select", "sel mono tr-bundle-harness");
    const providerSel = el("select", "sel mono tr-bundle-provider");
    const effortSel = el("select", "sel mono tr-bundle-effort");
    const modelInput = el("input", "inp mono tr-bundle-model");

    harnessSel.setAttribute("aria-label", tr("js.settings.tier_routing.harness") + sizeSuffix);
    providerSel.setAttribute("aria-label", tr("js.settings.tier_routing.provider") + sizeSuffix);
    modelInput.setAttribute("aria-label", tr("js.settings.tier_routing.model") + sizeSuffix);
    effortSel.setAttribute("aria-label", tr("js.settings.tier_routing.effort") + sizeSuffix);

    [harnessSel, providerSel, effortSel, modelInput].forEach(function (control) {
      control.disabled = inactive;
    });
    // Harness Mode locks each slot's harness selector to the built-in
    // harness identity; model/effort (and werk provider) stay editable.
    if (opts.lockHarness) {
      harnessSel.disabled = true;
      harnessSel.classList.add("locked");
      harnessSel.dataset.harnessLocked = slot.harness || "";
      harnessSel.title = G.text("js.settings.tier_routing.harness.locked", "Built-in harness — identity locked");
    }

    const harnesses = M.PALETTE.filter(function (h) { return !disabled(h); });
    if (!slot.harness) harnessSel.append(option("", "—"));
    if (slot.harness && harnesses.indexOf(slot.harness) < 0) harnesses.push(slot.harness);
    harnesses.forEach(function (h) {
      const off = disabled(h);
      const opt = option(h, off ? disabledOptionLabel(h) : (h === RETIRED ? retiredLabel() : dispHarness(h)));
      if (off) {
        opt.disabled = true;
        opt.dataset.tierDisabled = harnessTarget(h) || h;
        opt.title = disabledText(h);
      }
      harnessSel.append(opt);
    });
    harnessSel.value = slot.harness || "";
    slot.harness = harnessSel.value;

    modelInput.value = harnessSel.value === "werk" && cb
      ? cb.modelKey(slot.model || "", slot.provider || "")
      : (slot.model || "");
    modelInput.placeholder = tr("js.settings.tier_routing.modal.model_placeholder");

    function fillChoices(select, values, selected, defaultLabel) {
      select.replaceChildren(option("", defaultLabel));
      Array.from(new Set(values.filter(Boolean).concat(selected ? [selected] : []))).forEach(function (val) {
        select.append(option(val, val));
      });
      select.value = selected || "";
    }

    function syncChoices(providerValue, effortValue) {
      providerSel.hidden = harnessSel.value !== "werk";
      fillChoices(providerSel, cb ? cb.providerOptions("werk") : [], providerValue, tr("js.settings.tier_routing.provider.default"));
      const effortValues = cb
        ? cb.effortOptions(harnessSel.value, modelInput.value.trim(), providerSel.value).map(function (v) { return v.id; })
        : [];
      fillChoices(effortSel, effortValues, effortValue, "—");
    }

    syncChoices(slot.provider || "", slot.effort || "");

    let unsubscribeChoices = null;
    if (!inactive) {
      let seenConnected = false;
      const anchorConnected = function () {
        // harnessSel is intentionally not mounted in Harness Mode, so follow
        // any mounted control instead to keep choices synced on the row.
        return harnessSel.isConnected || modelInput.isConnected || providerSel.isConnected || effortSel.isConnected;
      };
      unsubscribeChoices = cb.subscribe(function () {
        if (anchorConnected()) syncChoices(providerSel.value, effortSel.value);
      }, function () {
        if (anchorConnected()) seenConnected = true;
        return seenConnected && !anchorConnected();
      });
      cb.loadChoices();
    }

    // The modal and inspector both replace their controls during editing.
    function dispose() {
      if (unsubscribeChoices) unsubscribeChoices();
      unsubscribeChoices = null;
      if (modelCtl) modelCtl.dispose();
    }

    function emitChange(needsRebuild, commit, detail) {
      if (typeof opts.onChange === "function") {
        opts.onChange(Object.assign({ needsRebuild: Boolean(needsRebuild), slot: slot, commit: commit !== false }, detail || {}));
      }
    }

    function syncFromModelInput(commit) {
      if (inactive) return;
      const typed = modelInput.value.trim();
      let detail = null;
      if (harnessSel.value === "werk" && cb) {
        const picked = cb.modelSelection(typed, providerSel.value);
        slot.model = picked.model;
        if (providerExplicit) {
          slot.provider = providerSel.value;
          syncChoices(slot.provider, effortSel.value);
        } else {
          slot.provider = picked.provider;
          syncChoices(picked.provider, effortSel.value);
        }
      } else {
        slot.model = typed;
        slot.provider = "";
        syncChoices("", effortSel.value);
      }
      slot.effort = effortSel.value;
      emitChange(false, commit, detail);
    }

    modelInput.addEventListener("input", function () { syncFromModelInput(false); });
    modelInput.addEventListener("change", function () { syncFromModelInput(true); });

    // Parse a typed provider before the picker filters this input event.
    const modelCtl = !inactive ? cb.attach(modelInput, {
      popupMinWidth: opts.popupMinWidth,
      modelHarness: function () { return harnessSel.value; },
      modelProvider: function () { return providerSel.value; }
    }) : null;

    effortSel.addEventListener("change", function () {
      if (inactive) return;
      slot.effort = effortSel.value;
      emitChange(false);
    });

    providerSel.addEventListener("change", function () {
      if (inactive) return;
      providerExplicit = true;
      const nextProv = providerSel.value;
      if (cb && modelInput.value.trim()) {
        const parsed = cb.modelSelection(modelInput.value.trim(), "");
        modelInput.value = cb.modelKey(parsed.model, nextProv);
        slot.model = parsed.model;
      }
      slot.provider = nextProv;
      syncChoices(nextProv, effortSel.value);
      slot.effort = effortSel.value;
      if (modelCtl) modelCtl.refresh();
      emitChange(false, true, { providerIntent: true });
    });

    let prevHarness = harnessSel.value;
    harnessSel.addEventListener("change", function () {
      if (inactive) return;
      if (harnessSel.value !== prevHarness && disabled(harnessSel.value)) {
        harnessSel.value = prevHarness;
        return;
      }
      const prevWasWerk = prevHarness === "werk";
      const nowIsWerk = harnessSel.value === "werk";
      prevHarness = harnessSel.value;
      slot.harness = harnessSel.value;
      slot.provider = "";
      slot.model = "";
      slot.effort = "";
      providerExplicit = false;
      modelInput.value = "";
      syncChoices("", "");
      if (modelCtl) modelCtl.refresh();
      emitChange(prevWasWerk !== nowIsWerk, true, { resetProviderIntent: true });
    });

    let providerWrap = null;
    if (hasWerkCol) {
      if (harnessSel.value === "werk") {
        providerWrap = providerSel;
      } else {
        providerWrap = el("span", "bm-provider-na", "—");
        providerWrap.title = tr("js.settings.tier_routing.modal.provider_werk_only");
      }
    }

    const modelWrap = el("div", "bm-model-wrap");
    const rowErr = el("div", "bm-row-err");
    rowErr.hidden = true;
    modelWrap.append(modelCtl ? modelCtl.node : modelInput, rowErr);

    return {
      harnessSel: harnessSel,
      providerSel: providerSel,
      providerWrap: providerWrap,
      modelInput: modelInput,
      modelCtl: modelCtl,
      modelWrap: modelWrap,
      effortSel: effortSel,
      dispose: dispose
    };
  }

  function create(host) {
    // Resolved lazily so standalone buildSlotControls callers do not need the
    // sibling control/render helper scripts loaded.
    const Controls = window.WsTierBundleModalControls;
    const Render = window.WsTierBundleModalRender;
    const copyTierLeaf = Controls.copyTierLeaf;
    const applyHarnessAuthoritative = Controls.applyHarnessAuthoritative;
    const ctx = {
      host: host,
      dialog: null,
      titleWrap: null,
      modeSeg: null,
      closeBtn: null,
      confirmBanner: null,
      bodyEl: null,
      footEl: null,
      liveEl: null,
      state: null,
      policyNames: null,
      holdCtrl: null,
      // Row clipboard { slot, badge }: lives while the dialog is open.
      clip: null,
      // Active row drag, and whether its trailing click on the backdrop is ignored.
      drag: null,
      swallowClick: false,
      // dispose callbacks of the row controls on screen; run whenever the rows are
      // rebuilt and when the modal closes, so no global hook outlives its row.
      rowDisposers: [],
      // Monotonic request fence: a completion from an older modal/draft must not
      // repaint a later selection or a disposed host.
      requestSeq: 0,
      harnessTarget: harnessTarget,
      normalizeDisabled: normalizeDisabled,
      viewDisabled: viewDisabled,
      harnessBadge: Controls.harnessBadge,
      iconBtn: Controls.iconBtn,
      buildSlotControls: buildSlotControls
    };
    const controls = Controls.create(ctx);
    ctx.controls = controls;
    const view = Render.create(ctx);
    ctx.renderBody = view.renderBody;
    ctx.updateLiveFeedback = view.updateLiveFeedback;
    ctx.renderHeader = view.renderHeader;
    ctx.renderModal = renderModal;
    ctx.close = close;

    function performDelete() {
      const state = ctx.state;
      if (!state || state.isNew) return;
      const targetName = state.originalName;
      const isLegacy = state.legacy;
      close();
      host.edit(tr("js.settings.tier_routing.edit.delete_bundle", targetName), function (r, s) {
        if (r.bundles) delete r.bundles[targetName];
        if (!isLegacy && host.S.scope === "global") {
          s.pendingRename = Ops.dropRenameOnDelete(s.pendingRename, targetName);
        }
      });
    }

    function applyHarnessSave() {
      const state = ctx.state;
      if (!state || !state.harnessMode || state.harnessPending || state.harnessUnsupported || state.readOnly || !host.editable) return;
      if (typeof host.saveHarnessTiers !== "function") return;
      const opState = state;
      const op = ++ctx.requestSeq;
      const harness = state.harness;
      const slots = {}, resets = {}, edited = {}, providerTouched = {}, stored = {};
      M.SIZES.forEach(function (size) {
        const draft = Ops.cleanSlot(state.slots[size]) || { harness: harness, provider: "", model: "", effort: "" };
        slots[size] = draft;
        resets[size] = Boolean(state.harnessReset[size]);
        edited[size] = Boolean(state.harnessEdited[size]);
        providerTouched[size] = Boolean(state.harnessProviderTouched[size]);
        stored[size] = state.harnessStored && state.harnessStored[size] ? copyTierLeaf(state.harnessStored[size]) : null;
      });
      state.harnessPending = true;
      state.saveError = "";
      renderModal();
      let pending;
      try {
        pending = host.saveHarnessTiers(harness, {
          slots: slots, resets: resets, edited: edited,
          providerTouched: providerTouched, stored: stored
        });
      } catch (error) {
        pending = Promise.resolve({ ok: false, error: String(error && error.message || error || "") });
      }
      Promise.resolve(pending).then(function (result) {
        if (op !== ctx.requestSeq || ctx.state !== opState || !ctx.dialog) return;
        ctx.state.harnessPending = false;
        if (result && result.authoritative) applyHarnessAuthoritative(ctx.state, result.authoritative);
        if (result && result.ok) {
          ctx.state.saveError = "";
          close(true);
          return;
        }
        if (result && result.unsupported) {
          ctx.state.harnessUnsupported = true;
          ctx.state.saveError = result.error || tr("js.settings.error.upgrade_required");
        } else {
          ctx.state.saveError = result && result.error ? result.error : tr("js.settings.error.config_error");
        }
        if (op !== ctx.requestSeq || ctx.state !== opState || !ctx.dialog) return;
        renderModal();
      }, function (error) {
        if (op !== ctx.requestSeq || ctx.state !== opState || !ctx.dialog) return;
        ctx.state.harnessPending = false;
        ctx.state.saveError = String(error && error.message || error || tr("js.settings.error.config_error"));
        if (op !== ctx.requestSeq || ctx.state !== opState || !ctx.dialog) return;
        renderModal();
      });
    }

    function renderFooter() {
      const state = ctx.state, footEl = ctx.footEl;
      controls.destroyHold();
      footEl.replaceChildren();
      if (state && state.harnessMode) {
        const busy = Boolean(state.harnessPending);
        const refsWrap = el("div", "bm-foot-refs");
        refsWrap.append(el("span", "", G.text("js.settings.tier_routing.harness.foot", "agents.tier · {0} · {1} slots", dispHarness(state.harness), host.S.scope === "project" ? tr("js.settings.tier_routing.prec.project") : tr("js.settings.tier_routing.scope.global"))));
        const acts = el("div", "bm-foot-acts");
        const cancelBtn = btn("btn ghost bm-cancel-btn", tr("js.settings.tier_routing.cancel"), function () { if (busy) return; close(); });
        cancelBtn.disabled = busy;
        acts.append(cancelBtn);
        if (!state.readOnly) {
          const applyBtn = btn("btn pri bm-apply-btn bm-harness-apply", tr("js.settings.tier_routing.modal.apply"), function () {
            applyHarnessSave();
          });
          applyBtn.disabled = busy || Boolean(state.harnessUnsupported) || !controls.validateState().ok;
          if (state.harnessUnsupported) applyBtn.title = tr("js.settings.error.upgrade_required");
          acts.append(applyBtn);
        }
        footEl.append(refsWrap, acts);
        return;
      }

      const viewData = host.S.view;
      const bundleMeta = state.isNew
        ? null
        : state.legacy
          ? M.findBundle(viewData, state.originalName)
          : M.findGlobalBundle(viewData, state.originalName);
      const inbound = (bundleMeta && bundleMeta.inbound) || [];
      const refCount = bundleMeta && bundleMeta.refs !== undefined && bundleMeta.refs !== null ? bundleMeta.refs : inbound.length;

      const refsWrap = el("div", "bm-foot-refs");
      if (state.isNew) {
        refsWrap.append(el("span", "", tr(state.fromClone ? "js.settings.tier_routing.modal.foot_clone" : "js.settings.tier_routing.modal.foot_new")));
      } else if (refCount > 0 || inbound.length > 0) {
        refsWrap.append(el("span", "", tr("js.settings.tier_routing.modal.foot_refs")));
        inbound.forEach(function (r) {
          refsWrap.append(el("span", "bm-ref-chip", M.refsText([r])));
        });
      } else {
        refsWrap.append(el("span", "", tr("js.settings.tier_routing.matrix.refs_none")));
      }
      footEl.append(refsWrap);

      const acts = el("div", "bm-foot-acts");

      if (host.S.scope === "project" && !state.legacy && host.canEditGlobal && !state.isNew) {
        const jump = btn("btn ghost bm-jump", tr("js.settings.tier_routing.matrix.edit_global"), function () {
          const target = state.originalName;
          close();
          host.editGlobal(target);
        });
        acts.append(jump);
      }

      if (!state.readOnly && !state.isNew) {
        acts.append(btn("btn ghost bm-clone-btn", tr("js.settings.tier_routing.matrix.clone"), function () {
          const baseName = state.draftName.trim() || state.originalName;
          const clonedPersisted = Ops.toPersisted(state);
          openCloneDraft(baseName, clonedPersisted);
        }));
      }

      const canDelete = !state.isNew && ((!state.readOnly) || (host.editable && state.legacy && host.S.scope === "project"));
      if (canDelete) {
        const delWrap = el("div", "bm-delete-wrap");
        const delBtn = el("button", "btn danger tr-delete", tr("js.settings.tier_routing.modal.hold_delete"));
        delBtn.type = "button";
        if (refCount > 0 || inbound.length > 0) {
          const reason = tr("js.settings.tier_routing.refused_delete", M.refsText(inbound));
          delBtn.disabled = true;
          delBtn.title = reason;
          delWrap.append(delBtn, el("span", "bm-delete-reason", reason));
        } else {
          delBtn.title = tr("js.settings.tier_routing.modal.hold_delete_hint");
          if (window.WsHoldConfirm && typeof window.WsHoldConfirm.attach === "function") {
            ctx.holdCtrl = window.WsHoldConfirm.attach(delBtn, {
              duration: 1500,
              mode: "bar",
              onConfirm: performDelete,
              onCancel: function (_el, reason) {
                if (reason === "early-release") {
                  host.toast(tr("js.settings.tier_routing.modal.hold_delete_hint"), "warn");
                }
              }
            });
          } else {
            delBtn.addEventListener("click", performDelete);
          }
          delWrap.append(delBtn);
        }
        acts.append(delWrap);
      }

      acts.append(btn("btn ghost bm-cancel-btn", tr("js.settings.tier_routing.cancel"), function () { close(); }));

      if (!state.readOnly) {
        const applyBtn = btn("btn pri bm-apply-btn", tr(state.isNew ? "js.settings.tier_routing.bundle.add" : "js.settings.tier_routing.modal.apply"), function () {
          const v = controls.validateState();
          if (!v.ok) {
            view.updateLiveFeedback();
            return;
          }
          const finalName = state.draftName.trim();
          const persisted = Ops.toPersisted(state);
          const badge = TB ? TB.take(state) : undefined;
          const tiers = TB && TB.takeTiers ? TB.takeTiers(state) : undefined;
          if (state.isNew) {
            close();
            host.edit(tr("js.settings.tier_routing.edit.add_bundle", finalName), function (r, s) {
              r.bundles = r.bundles || {};
              r.bundles[finalName] = persisted;
              if (TB) TB.stage(s, "", finalName, badge, tiers);
            });
            return;
          }
          const orig = state.originalName;
          const nextPending = Ops.applyRenameState(
            host.S.scopes && host.S.scopes.global ? host.S.scopes.global.pendingRename : null,
            { originalName: orig, finalName: finalName, savedBundleNames: controls.savedBundleNames() }
          );
          close();
          host.edit(tr("js.settings.tier_routing.edit.edit_bundle", finalName), function (r, s) {
            r.bundles = r.bundles || {};
            if (finalName !== orig) {
              const renamed = Ops.applyRenameToRouting(r, orig, finalName);
              if (renamed.nodes) r.nodes = renamed.nodes; else delete r.nodes;
              r.bundles = renamed.bundles || {};
              if (renamed.bare) r.bare = renamed.bare; else delete r.bare;
              r.bundles[finalName] = persisted;
              s.pendingRename = nextPending;
            } else {
              r.bundles[finalName] = persisted;
            }
            if (TB) TB.stage(s, orig, finalName, badge, tiers);
          });
        });
        acts.append(applyBtn);
      }

      footEl.append(acts);
    }

    function renderModal() {
      const dialog = view.ensureDialog();
      view.renderHeader();
      view.renderModeConfirmBanner();
      view.renderBody();
      renderFooter();
      view.updateLiveFeedback();
      if (!dialog.open) {
        if (typeof dialog.showModal === "function") dialog.showModal();
        else dialog.open = true;
      }
    }

    function openEdit(name, opts) {
      opts = opts || {};
      const viewData = host.S.view;
      if (!viewData || host.S.saving) return;
      const legacy = Boolean(opts.legacy);
      const bundleMeta = legacy ? M.findBundle(viewData, name) : M.findGlobalBundle(viewData, name);
      const globalCurBundles = !legacy && host.S.scope === "global" && host.S.scopes && host.S.scopes.global && host.S.scopes.global.cur
        ? host.S.scopes.global.cur.bundles : null;
      const raw = (globalCurBundles && globalCurBundles[name]) || bundleMeta;
      if (!raw) return;

      const parsed = Ops.fromPersisted(raw);
      ctx.requestSeq++;
      const readOnly = Boolean(opts.readOnly) || !host.editable || host.S.scope === "project" || legacy || Boolean(bundleMeta && bundleMeta.read_only);
      ctx.state = {
        isNew: false,
        fromClone: false,
        legacy: legacy,
        readOnly: readOnly,
        originalName: name,
        draftName: name,
        renamingInline: false,
        selectNameOnFocus: false,
        mode: parsed.mode,
        single: parsed.single,
        slots: parsed.slots,
        pendingModeSwitch: null,
        flashSizes: {}
      };
      renderModal();
      if (host.onModalStateChange) host.onModalStateChange();
    }

    // Harness Mode: the unified modal with locked built-in identity and
    // four fixed agents.tier slots hydrated from the live snapshot.
    function openHarness(harness, opts) {
      opts = opts || {};
      const viewData = host.S.view;
      if (!viewData || host.S.saving) return;
      const h = String(harness || "").trim().toLowerCase();
      if (!h || (M.BUILTIN_HARNESSES && M.BUILTIN_HARNESSES.indexOf(h) < 0)) return;
      const snap = typeof host.harnessTierSnapshot === "function" ? (host.harnessTierSnapshot()[h] || {}) : {};
      const slots = {}, defaults = {}, sources = {}, resets = {}, stored = {}, edited = {}, providerTouched = {};
      M.SIZES.forEach(function (size) {
        const cur = snap[size] || {};
        const dflt = cur.default || {};
        const curResolved = cur.resolved && typeof cur.resolved === "object" ? cur.resolved : cur;
        stored[size] = cur.stored && typeof cur.stored === "object" ? copyTierLeaf(cur.stored) : null;
        slots[size] = Ops.cleanSlot({ harness: h, provider: curResolved.provider || "", model: curResolved.model || "", effort: curResolved.effort || "" });
        defaults[size] = Ops.cleanSlot({ harness: h, provider: dflt.provider || "", model: dflt.model || "", effort: dflt.effort || "" });
        sources[size] = cur.source || "builtin";
        resets[size] = false;
        edited[size] = false;
        providerTouched[size] = false;
      });
      const metadataAvailable = typeof host.harnessMetadataAvailable === "function" ? host.harnessMetadataAvailable() : true;
      const unsupported = typeof host.harnessAtomicUnsupported === "function" ? host.harnessAtomicUnsupported() : false;
      const readOnly = Boolean(opts.readOnly) || !host.editable || host.S.scope === "builtin" || !metadataAvailable;
      ctx.requestSeq++;
      ctx.state = {
        isNew: false,
        fromClone: false,
        legacy: false,
        readOnly: readOnly,
        harnessMode: true,
        harness: h,
        harnessDefaults: defaults,
        harnessSources: sources,
        harnessReset: resets,
        harnessStored: stored,
        harnessEdited: edited,
        harnessProviderTouched: providerTouched,
        harnessPending: false,
        harnessUnsupported: unsupported,
        harnessMetadataMissing: !metadataAvailable,
        saveError: unsupported ? tr("js.settings.error.upgrade_required") : "",
        originalName: h,
        draftName: h,
        renamingInline: false,
        selectNameOnFocus: false,
        mode: "multi",
        single: null,
        slots: slots,
        pendingModeSwitch: null,
        flashSizes: {}
      };
      renderModal();
    }

    function openNew(opts) {
      opts = opts || {};
      if (!host.editable || host.S.scope !== "global" || host.S.saving || !host.S.view) return;
      const mode = opts.mode === "multi" ? "multi" : "single";
      const h = controls.seedHarness();
      ctx.requestSeq++;
      ctx.state = {
        isNew: true,
        fromClone: false,
        legacy: false,
        readOnly: false,
        originalName: "",
        draftName: "",
        renamingInline: true,
        selectNameOnFocus: false,
        mode: mode,
        single: mode === "single" ? { harness: h, provider: "", model: "", effort: "" } : null,
        slots: mode === "multi" ? Ops.emptySlots() : Ops.emptySlots(),
        pendingModeSwitch: null,
        flashSizes: {}
      };
      renderModal();
      if (host.onModalStateChange) host.onModalStateChange();
    }

    function openCloneDraft(baseName, persistedSource) {
      if (!host.editable || host.S.scope !== "global" || host.S.saving || !host.S.view) return;
      const parsed = Ops.fromPersisted(persistedSource);
      const candidate = Ops.cloneName(baseName, controls.isNameTaken);
      ctx.requestSeq++;
      ctx.state = {
        isNew: true,
        fromClone: true,
        legacy: false,
        readOnly: false,
        originalName: "",
        draftName: candidate,
        renamingInline: true,
        selectNameOnFocus: true,
        mode: parsed.mode,
        single: parsed.single,
        slots: parsed.slots,
        pendingModeSwitch: null,
        flashSizes: {}
      };
      renderModal();
      if (host.onModalStateChange) host.onModalStateChange();
    }

    function openClone(sourceName) {
      if (!host.editable || host.S.scope !== "global" || host.S.saving || !host.S.view) return;
      const globalCurBundles = host.S.scopes && host.S.scopes.global && host.S.scopes.global.cur
        ? host.S.scopes.global.cur.bundles : null;
      const raw = (globalCurBundles && globalCurBundles[sourceName]) || M.findGlobalBundle(host.S.view, sourceName);
      if (!raw) return;
      openCloneDraft(sourceName, raw);
    }

    function close(force) {
      if (ctx.state && ctx.state.harnessMode && ctx.state.harnessPending && !force) return false;
      ctx.requestSeq++;
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive) cb.closeActive();
      controls.endDrag();
      controls.closeBadgePopover(false);
      controls.disposeRows();
      ctx.clip = null;
      controls.announce("");
      controls.destroyHold();
      const wasOpen = Boolean(ctx.state);
      ctx.state = null;
      if (ctx.dialog && ctx.dialog.open) {
        if (typeof ctx.dialog.close === "function") ctx.dialog.close();
        else ctx.dialog.open = false;
      }
      if (wasOpen && host.onModalStateChange) host.onModalStateChange();
      return true;
    }

    function isOpen() {
      return Boolean(ctx.state && ctx.dialog && ctx.dialog.open);
    }

    function activeBundle() {
      return ctx.state && !ctx.state.isNew && !ctx.state.harnessMode ? { name: ctx.state.originalName, legacy: ctx.state.legacy } : null;
    }

    function dispose() {
      controls.disposeListeners();
      close(true);
      if (ctx.dialog && ctx.dialog.parentNode) ctx.dialog.parentNode.removeChild(ctx.dialog);
      ctx.dialog = null;
    }

    return {
      openEdit: openEdit,
      openNew: openNew,
      openClone: openClone,
      openHarness: openHarness,
      close: close,
      isOpen: isOpen,
      activeBundle: activeBundle,
      dispose: dispose
    };
  }

  window.WsTierBundleModal = { create: create, buildSlotControls: buildSlotControls };
})();
