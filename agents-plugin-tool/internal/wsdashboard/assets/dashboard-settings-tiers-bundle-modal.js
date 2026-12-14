// Tier routing centered native <dialog> bundle editor modal.
// Keeps edits modal-local until Apply (one undoable host.edit), stages single
// saved-bundle renames for save-time inversion, and uses canonical badges and
// WsTierBundleOps for all pure transformations.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const Ops = window.WsTierBundleOps;
  const TB = window.WsTierBadges;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn;
  const RETIRED = "pi";

  function option(value, text) {
    const node = el("option", "", text);
    node.value = value;
    return node;
  }

  function retiredLabel() {
    return RETIRED + " (" + tr("js.settings.tier_routing.retired_pi") + ")";
  }

  function harnessBadge(harness) {
    const h = String(harness || "");
    const hb = el("span", "hb sm");
    hb.dataset.h = h;
    hb.title = h;
    hb.setAttribute("aria-label", h);
    return hb;
  }

  function buildSlotControls(slot, opts) {
    opts = opts || {};
    const cb = window.WsSettingsCombobox;
    const size = opts.size || "";
    const readOnly = Boolean(opts.readOnly);
    const hasWerkCol = opts.hasWerkCol !== undefined ? Boolean(opts.hasWerkCol) : slot.harness === "werk";
    const sizeSuffix = size ? " " + M.sh(size) : "";

    const harnessSel = el("select", "sel mono tr-bundle-harness");
    const providerSel = el("select", "sel mono tr-bundle-provider");
    const effortSel = el("select", "sel mono tr-bundle-effort");
    const modelInput = el("input", "inp mono tr-bundle-model");

    harnessSel.setAttribute("aria-label", tr("js.settings.tier_routing.harness") + sizeSuffix);
    providerSel.setAttribute("aria-label", tr("js.settings.tier_routing.provider") + sizeSuffix);
    modelInput.setAttribute("aria-label", tr("js.settings.tier_routing.model") + sizeSuffix);
    effortSel.setAttribute("aria-label", tr("js.settings.tier_routing.effort") + sizeSuffix);

    [harnessSel, providerSel, effortSel, modelInput].forEach(function (control) {
      control.disabled = readOnly;
    });

    const harnesses = M.PALETTE.slice();
    if (!slot.harness) harnessSel.append(option("", "—"));
    if (slot.harness === RETIRED && harnesses.indexOf(RETIRED) < 0) harnesses.push(RETIRED);
    else if (slot.harness && harnesses.indexOf(slot.harness) < 0) harnesses.push(slot.harness);
    harnesses.forEach(function (h) {
      harnessSel.append(option(h, h === RETIRED ? retiredLabel() : h));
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

    const modelCtl = cb && !readOnly ? cb.attach(modelInput, {
      popupMinWidth: 380,
      getOptions: function () {
        return cb.modelOptions(harnessSel.value).filter(function (opt) {
          return harnessSel.value !== "werk" || !providerSel.value || cb.modelSelection(opt.id, "").provider === providerSel.value;
        });
      }
    }) : null;

    if (cb && !readOnly) {
      cb.loadChoices().then(function () {
        if (harnessSel.isConnected) syncChoices(providerSel.value, effortSel.value);
      });
      if (typeof cb.subscribe === "function") {
        let seenConnected = false;
        cb.subscribe(function () {
          if (harnessSel.isConnected) syncChoices(providerSel.value, effortSel.value);
        }, function () {
          if (harnessSel.isConnected) seenConnected = true;
          return seenConnected && !harnessSel.isConnected;
        });
      }
    }

    function emitChange(needsRebuild) {
      if (typeof opts.onChange === "function") {
        opts.onChange({ needsRebuild: Boolean(needsRebuild), slot: slot });
      }
    }

    function syncFromModelInput() {
      const typed = modelInput.value.trim();
      if (harnessSel.value === "werk" && cb) {
        const picked = cb.modelSelection(typed, providerSel.value);
        slot.model = picked.model;
        slot.provider = picked.provider;
        syncChoices(picked.provider, effortSel.value);
      } else {
        slot.model = typed;
        slot.provider = "";
        syncChoices("", effortSel.value);
      }
      slot.effort = effortSel.value;
      emitChange(false);
    }

    modelInput.addEventListener("input", syncFromModelInput);
    modelInput.addEventListener("change", syncFromModelInput);

    effortSel.addEventListener("change", function () {
      slot.effort = effortSel.value;
      emitChange(false);
    });

    providerSel.addEventListener("change", function () {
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
      emitChange(false);
    });

    let prevHarness = harnessSel.value;
    harnessSel.addEventListener("change", function () {
      const prevWasWerk = prevHarness === "werk";
      const nowIsWerk = harnessSel.value === "werk";
      prevHarness = harnessSel.value;
      slot.harness = harnessSel.value;
      slot.provider = "";
      slot.model = "";
      slot.effort = "";
      modelInput.value = "";
      syncChoices("", "");
      if (modelCtl) modelCtl.refresh();
      emitChange(prevWasWerk !== nowIsWerk);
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
    if (size) {
      const statusLine = el("div", "bm-row-status-inline");
      statusLine.append(el("span", "ok-dot", tr("js.settings.tier_routing.modal.row_ready")));
      modelWrap.append(statusLine);
    }

    return {
      harnessSel: harnessSel,
      providerSel: providerSel,
      providerWrap: providerWrap,
      modelInput: modelInput,
      modelCtl: modelCtl,
      modelWrap: modelWrap,
      effortSel: effortSel
    };
  }

  function create(host) {
    let dialog = null;
    let titleWrap = null, modeSeg = null, closeBtn = null, confirmBanner = null, bodyEl = null, footEl = null;
    let state = null;
    let activeCopyPop = null;
    let holdCtrl = null;

    function seedHarness() {
      const view = host.S.view;
      return (view && view.harnesses && view.harnesses.find(function (h) { return M.PALETTE.indexOf(h) >= 0; })) || M.PALETTE[0] || "claude";
    }

    function nodeNames() {
      const view = host.S.view;
      return view && Array.isArray(view.nodes) ? view.nodes.map(function (n) { return n.name; }) : [];
    }

    function currentBundleNames() {
      const s = host.S.scopes && host.S.scopes.global;
      if (s && s.cur && typeof s.cur === "object") return Object.keys(s.cur.bundles || {});
      if (s && s.cur === null && s.saved) return [];
      const list = (host.S.view && (host.S.view.global_bundles || host.S.view.bundles)) || [];
      return list.map(function (b) { return b.name; });
    }

    function savedBundleNames() {
      const s = host.S.scopes && host.S.scopes.global;
      if (s && s.saved && s.saved.bundles) return Object.keys(s.saved.bundles);
      return [];
    }

    function isNameTaken(candidate) {
      const c = String(candidate || "").trim();
      if (!c) return true;
      if ((M.RESERVED_TIERS || []).some(function (t) { return String(t).toLowerCase() === c.toLowerCase(); })) return true;
      if (nodeNames().indexOf(c) >= 0) return true;
      if (currentBundleNames().indexOf(c) >= 0) return true;
      const pr = host.S.scopes && host.S.scopes.global ? host.S.scopes.global.pendingRename : null;
      if (pr && pr.from === c) return true;
      return false;
    }

    function validationCtx() {
      return {
        reservedTiers: M.RESERVED_TIERS,
        nodeNames: nodeNames(),
        bundleNames: currentBundleNames(),
        savedBundleNames: savedBundleNames(),
        pendingRename: host.S.scopes && host.S.scopes.global ? host.S.scopes.global.pendingRename : null
      };
    }

    function nameErrorMessage(code, draftName) {
      const nm = String(draftName || "").trim();
      if (code === "empty") return tr("js.settings.tier_routing.modal.name_required");
      if (code === "slug") return tr("js.settings.tier_routing.name.hint");
      if (code === "reserved") return tr("js.settings.tier_routing.name_reserved", nm);
      if (code === "taken_node" || code === "taken_bundle") return tr("js.settings.tier_routing.name_taken", nm);
      if (code === "pending_rename_from_taken") return tr("js.settings.tier_routing.modal.pending_rename_from_taken", nm);
      if (code === "pending_rename_conflict") return tr("js.settings.tier_routing.modal.pending_rename_conflict");
      return "";
    }

    function slotErrorMessage(code) {
      if (code === "missing_harness") return tr("js.settings.tier_routing.modal.harness_required");
      if (code === "missing_model") return tr("js.settings.tier_routing.bundle.model_required");
      return "";
    }

    function generalErrorMessage(code) {
      if (code === "no_slots") return tr("js.settings.tier_routing.modal.no_slots");
      return "";
    }

    function validateState() {
      if (!state) return { ok: false, nameErrorCode: "", generalErrorCode: "", slotErrors: {} };
      const v = Ops.validate(state, validationCtx());
      if (TB && !TB.editorOk(state)) v.ok = false;
      return v;
    }

    function destroyHold() {
      if (holdCtrl) {
        holdCtrl.destroy();
        holdCtrl = null;
      }
    }

    function closeCopyMenu() {
      if (!activeCopyPop) return;
      const pop = activeCopyPop;
      activeCopyPop = null;
      if (pop.cleanup) pop.cleanup();
      if (pop.el && pop.el.parentNode) pop.el.parentNode.removeChild(pop.el);
    }

    function openCopyMenu(anchorBtn, sourceSize, onAction) {
      if (activeCopyPop && activeCopyPop.anchor === anchorBtn) {
        closeCopyMenu();
        return;
      }
      closeCopyMenu();
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive) cb.closeActive();

      const idx = M.SIZES.indexOf(sourceSize);
      const prevSize = idx > 0 ? M.SIZES[idx - 1] : null;
      const nextSize = idx < M.SIZES.length - 1 ? M.SIZES[idx + 1] : null;

      const pop = el("div", "bm-copy-pop");
      pop.setAttribute("role", "menu");
      pop.setAttribute("aria-label", tr("js.settings.tier_routing.modal.copy_menu", M.sh(sourceSize)));

      if (nextSize) {
        const downItem = btn("bm-copy-item", tr("js.settings.tier_routing.modal.copy_below"), function () {
          closeCopyMenu();
          onAction("copy-one", nextSize, true);
        });
        downItem.append(el("span", "bm-copy-sub", M.sh(sourceSize) + " → " + M.sh(nextSize)));
        pop.append(downItem);
      }
      if (prevSize) {
        const upItem = btn("bm-copy-item", tr("js.settings.tier_routing.modal.copy_above"), function () {
          closeCopyMenu();
          onAction("copy-one", prevSize, true);
        });
        upItem.append(el("span", "bm-copy-sub", M.sh(sourceSize) + " → " + M.sh(prevSize)));
        pop.append(upItem);
      }

      pop.append(el("div", "bm-copy-div"));
      pop.append(el("div", "bm-copy-sect-lbl", tr("js.settings.tier_routing.modal.fill_all_section")));

      const fillModelsOnly = btn("bm-copy-item", tr("js.settings.tier_routing.modal.fill_models_only"), function () {
        closeCopyMenu();
        onAction("fill-all", null, false);
      });
      fillModelsOnly.append(el("span", "bm-copy-sub", tr("js.settings.tier_routing.modal.keep_effort")));
      pop.append(fillModelsOnly);

      const fillWithEffort = btn("bm-copy-item", tr("js.settings.tier_routing.modal.fill_with_effort"), function () {
        closeCopyMenu();
        onAction("fill-all", null, true);
      });
      pop.append(fillWithEffort);

      pop.append(el("div", "bm-copy-div"));
      pop.append(el("div", "bm-copy-sect-lbl", tr("js.settings.tier_routing.modal.copy_to_tier")));
      const targets = el("div", "bm-copy-targets");
      M.SIZES.forEach(function (targetSize) {
        const tBtn = btn("bm-copy-tier-btn", M.sh(targetSize), function () {
          closeCopyMenu();
          onAction("copy-one", targetSize, true);
        });
        tBtn.disabled = targetSize === sourceSize;
        targets.append(tBtn);
      });
      pop.append(targets);

      // Mount inside the open <dialog> so the popover stays in the top layer.
      dialog.appendChild(pop);

      const rect = anchorBtn.getBoundingClientRect ? anchorBtn.getBoundingClientRect() : { right: 0, bottom: 0, top: 0 };
      const popRect = pop.getBoundingClientRect ? pop.getBoundingClientRect() : { width: 256, height: 200 };
      const vw = window.innerWidth || 1024;
      const vh = window.innerHeight || 768;
      const pw = popRect.width || 256;
      const ph = popRect.height || 200;
      const left = Math.max(12, Math.min(rect.right - pw, vw - pw - 12));
      const top = rect.bottom + 6 + ph <= vh - 12
        ? rect.bottom + 6
        : Math.max(12, rect.top - ph - 6);
      pop.style.left = Math.round(left) + "px";
      pop.style.top = Math.round(top) + "px";

      function onOutside(e) {
        if (!pop.contains(e.target) && !anchorBtn.contains(e.target)) closeCopyMenu();
      }
      dialog.addEventListener("pointerdown", onOutside, true);

      activeCopyPop = {
        el: pop,
        anchor: anchorBtn,
        cleanup: function () {
          dialog.removeEventListener("pointerdown", onOutside, true);
        }
      };
    }

    function handleEscapeStep(e) {
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive && cb.closeActive()) {
        if (e) { e.preventDefault(); e.stopPropagation(); }
        return;
      }
      if (activeCopyPop) {
        if (e) { e.preventDefault(); e.stopPropagation(); }
        closeCopyMenu();
        return;
      }
      if (state && !state.isNew && state.renamingInline) {
        if (e) { e.preventDefault(); e.stopPropagation(); }
        state.draftName = state.originalName;
        state.renamingInline = false;
        renderHeader();
        updateLiveFeedback();
        return;
      }
      if (e) { e.preventDefault(); e.stopPropagation(); }
      close();
    }

    function ensureDialog() {
      if (dialog && dialog.parentNode === host.root) return dialog;
      dialog = el("dialog", "bm-dialog");
      dialog.setAttribute("aria-modal", "true");

      const hd = el("header", "bm-modal-hd");
      titleWrap = el("div", "bm-modal-title-wrap");
      const hdRight = el("div", "bm-modal-hd-right");
      modeSeg = el("div", "seg bm-mode-seg");
      modeSeg.setAttribute("role", "group");
      modeSeg.setAttribute("aria-label", tr("js.settings.tier_routing.modal.mode"));
      closeBtn = btn("x bm-modal-close", "×", function () { close(); }, tr("js.settings.tier_routing.insp.close"));
      hdRight.append(modeSeg, closeBtn);
      hd.append(titleWrap, hdRight);

      confirmBanner = el("div", "bm-inline-confirm");
      confirmBanner.hidden = true;
      bodyEl = el("div", "bm-modal-body");
      footEl = el("footer", "bm-modal-foot");

      dialog.append(hd, confirmBanner, bodyEl, footEl);

      dialog.addEventListener("keydown", function (e) {
        if (!state || e.key !== "Escape" || e.isComposing) return;
        handleEscapeStep(e);
      }, true);
      dialog.addEventListener("cancel", function (e) {
        e.preventDefault();
        handleEscapeStep(null);
      });
      dialog.addEventListener("click", function (e) {
        if (e.target === dialog) close();
      });

      host.root.append(dialog);
      return dialog;
    }

    function renderSinglePreviewBar() {
      const bar = bodyEl && bodyEl.querySelector(".bm-single-preview");
      if (!state || !bar || state.mode !== "single") return;
      bar.replaceChildren();

      const slot = state.single || Ops.cleanSlot({});
      const v = validateState();
      const errMsg = slotErrorMessage(v.slotErrors["*"]);

      const left = el("div", "bm-single-preview-left");
      left.append(
        el("span", "bm-single-tiers-lbl", tr("js.settings.tier_routing.modal.single_preview_tiers")),
        el("span", "bm-single-arrow", "→"),
        TB ? TB.decorateModal(harnessBadge(slot.harness), host, state, slot.harness) : harnessBadge(slot.harness)
      );
      if (errMsg) {
        left.append(el("span", "bm-single-model dim", tr("js.settings.tier_routing.matrix.unset_model")));
      } else {
        left.append(el("span", "bm-single-model", slot.model));
        if (slot.provider) left.append(el("span", "bm-single-meta", slot.provider));
        if (slot.effort) left.append(el("span", "tag", slot.effort));
      }
      bar.append(left);
      bar.append(el("span", "tag " + (errMsg ? "bm-preview-err" : "bm-preview-ok"), errMsg || tr("js.settings.tier_routing.modal.row_ready")));
    }

    function updateLiveFeedback() {
      if (!state || !dialog) return;
      const v = validateState();
      const nameErr = nameErrorMessage(v.nameErrorCode, state.draftName);
      const generalErr = generalErrorMessage(v.generalErrorCode);

      const applyBtn = footEl && footEl.querySelector(".bm-apply-btn");
      if (applyBtn) {
        applyBtn.disabled = !v.ok;
        const firstSlotErr = Object.keys(v.slotErrors).length ? slotErrorMessage(v.slotErrors[Object.keys(v.slotErrors)[0]]) : "";
        const badgeErr = TB && TB.firstError ? TB.firstError(state) : "";
        applyBtn.title = v.ok ? "" : (nameErr || generalErr || firstSlotErr || badgeErr);
      }

      const nameErrEl = titleWrap && titleWrap.querySelector(".bm-name-err");
      if (nameErrEl) {
        nameErrEl.textContent = nameErr;
        nameErrEl.hidden = !nameErr;
      }
      const nameInp = titleWrap && titleWrap.querySelector(".bm-name-input");
      if (nameInp) nameInp.classList.toggle("is-invalid", Boolean(nameErr));

      const globalErrEl = bodyEl && bodyEl.querySelector(".bm-global-err");
      if (globalErrEl) {
        globalErrEl.textContent = generalErr;
        globalErrEl.hidden = !generalErr;
      }

      if (state.mode === "multi") {
        M.SIZES.forEach(function (size) {
          const row = bodyEl && bodyEl.querySelector('[data-editor-row="' + size + '"]');
          if (!row) return;
          const slot = state.slots[size];
          const msg = slotErrorMessage(v.slotErrors[size]);
          row.classList.toggle("is-invalid-row", Boolean(msg));
          const inp = row.querySelector(".tr-bundle-model");
          if (inp) inp.classList.toggle("is-invalid", Boolean(msg));
          const errNode = row.querySelector(".bm-row-err");
          if (errNode) {
            errNode.textContent = msg;
            errNode.hidden = !msg;
          }
          const okNode = row.querySelector(".bm-row-status-inline");
          if (okNode) okNode.hidden = Boolean(msg) || !slot;
        });
      } else {
        const singleRow = bodyEl && bodyEl.querySelector('[data-editor-row="*"]');
        const msg = slotErrorMessage(v.slotErrors["*"]);
        if (singleRow) {
          singleRow.classList.toggle("is-invalid-row", Boolean(msg));
          const inp = singleRow.querySelector(".tr-bundle-model");
          if (inp) inp.classList.toggle("is-invalid", Boolean(msg));
          const errNode = singleRow.querySelector(".bm-row-err");
          if (errNode) {
            errNode.textContent = msg;
            errNode.hidden = !msg;
          }
        }
        renderSinglePreviewBar();
      }
      if (TB) TB.sync(bodyEl, host, state);
    }

    function renderHeader() {
      titleWrap.replaceChildren();
      modeSeg.replaceChildren();
      const isMulti = state.mode === "multi";
      const readOnly = state.readOnly;

      dialog.setAttribute("aria-label", state.isNew
        ? tr("js.settings.tier_routing.modal.new_bundle")
        : tr("js.settings.tier_routing.modal.bundle", state.draftName || state.originalName));

      if (state.renamingInline && !readOnly) {
        const inlineWrap = el("div", "bm-name-edit-inline");
        if (state.isNew) {
          inlineWrap.append(el("span", "bm-modal-title", tr("js.settings.tier_routing.modal.new_bundle")));
        }
        const inp = el("input", "inp mono bm-name-input");
        inp.value = state.draftName;
        inp.placeholder = tr("js.settings.tier_routing.modal.name_placeholder");
        inp.setAttribute("aria-label", tr("js.settings.tier_routing.name"));
        inp.addEventListener("input", function () {
          state.draftName = inp.value;
          updateLiveFeedback();
        });
        let cancelBtn = null;
        function commitInlineRename() {
          if (state.isNew) return;
          const v = validateState();
          if (!v.nameErrorCode) {
            state.draftName = inp.value.trim();
            state.renamingInline = false;
            renderHeader();
            updateLiveFeedback();
          }
        }
        inp.addEventListener("keydown", function (e) {
          if (e.key === "Enter" && !state.isNew) {
            e.preventDefault();
            commitInlineRename();
          }
        });
        inp.addEventListener("blur", function (e) {
          if (state.isNew || !state.renamingInline) return;
          if (e.relatedTarget && cancelBtn && (e.relatedTarget === cancelBtn || cancelBtn.contains(e.relatedTarget))) return;
          // Footer actions already consume draftName. Redrawing the header on
          // their pointerdown moves the centered dialog before click can fire.
          if (e.relatedTarget && footEl && footEl.contains(e.relatedTarget)) return;
          commitInlineRename();
        });
        inlineWrap.append(inp);

        if (!state.isNew) {
          const okBtn = btn("btn sm pri", tr("js.settings.tier_routing.modal.confirm"), function () {
            const v = validateState();
            if (v.nameErrorCode) {
              updateLiveFeedback();
              inp.focus();
              return;
            }
            state.draftName = inp.value.trim();
            state.renamingInline = false;
            renderHeader();
            updateLiveFeedback();
          });
          cancelBtn = btn("btn sm ghost", tr("js.settings.tier_routing.cancel"), function () {
            state.draftName = state.originalName;
            state.renamingInline = false;
            renderHeader();
            updateLiveFeedback();
          });
          inlineWrap.append(okBtn, cancelBtn);
        }

        inlineWrap.append(el("span", "tag " + (isMulti ? "bundle" : "mine"), tr(isMulti ? "js.settings.tier_routing.matrix.multi" : "js.settings.tier_routing.matrix.single")));
        titleWrap.append(inlineWrap);
        const nameErr = el("div", "bm-row-err bm-name-err");
        nameErr.hidden = true;
        titleWrap.append(nameErr);

        setTimeout(function () {
          if (inp.isConnected && document.activeElement !== inp) {
            try { inp.focus({ preventScroll: true }); } catch (_) { inp.focus(); }
            if (state.selectNameOnFocus && typeof inp.select === "function") inp.select();
            state.selectNameOnFocus = false;
          }
        }, 0);
      } else {
        const titleEl = el("h2", "bm-modal-title mono", state.draftName || state.originalName);
        if (!readOnly && !state.isNew) {
          titleEl.style.cursor = "pointer";
          titleEl.title = tr("js.settings.tier_routing.matrix.rename");
          titleEl.addEventListener("click", function () {
            state.renamingInline = true;
            state.selectNameOnFocus = true;
            renderHeader();
            updateLiveFeedback();
          });
        }
        titleWrap.append(
          titleEl,
          el("span", "tag " + (isMulti ? "bundle" : "mine"), tr(isMulti ? "js.settings.tier_routing.matrix.multi" : "js.settings.tier_routing.matrix.single"))
        );
        const globalPending = !state.legacy && host.S.scopes && host.S.scopes.global ? host.S.scopes.global.pendingRename : null;
        if (!state.isNew && state.draftName !== state.originalName) {
          const fromLabel = globalPending && globalPending.to === state.originalName ? globalPending.from : state.originalName;
          const renTag = el("span", "tag bm-draft-rename", fromLabel + " → " + state.draftName);
          renTag.title = tr("js.settings.tier_routing.modal.staged_rename_hint");
          titleWrap.append(renTag);
        } else if (!state.isNew && globalPending && globalPending.to === state.originalName) {
          const renTag = el("span", "tag bm-draft-rename", globalPending.from + " → " + globalPending.to);
          renTag.title = tr("js.settings.tier_routing.modal.staged_rename_hint");
          titleWrap.append(renTag);
        }
        if (readOnly) {
          titleWrap.append(el("span", "tag", tr("js.settings.tier_routing.matrix.read_only")));
        } else if (!state.isNew) {
          titleWrap.append(btn("bm-rename-trigger", "✎ " + tr("js.settings.tier_routing.matrix.rename"), function () {
            state.renamingInline = true;
            state.selectNameOnFocus = true;
            renderHeader();
            updateLiveFeedback();
          }, tr("js.settings.tier_routing.modal.staged_rename_hint")));
        }
      }

      [
        { multi: false, label: tr("js.settings.tier_routing.matrix.single") },
        { multi: true, label: tr("js.settings.tier_routing.matrix.multi") }
      ].forEach(function (opt) {
        const b = btn("", opt.label, function () {
          if (readOnly || opt.multi === isMulti) return;
          handleModeSwitch(opt.multi);
        });
        b.setAttribute("aria-pressed", String(opt.multi === isMulti));
        b.disabled = readOnly;
        modeSeg.append(b);
      });
    }

    function handleModeSwitch(toMulti) {
      closeCopyMenu();
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive) cb.closeActive();

      if (toMulti) {
        const next = Ops.toMulti(state, seedHarness());
        state.mode = next.mode;
        state.single = next.single;
        state.slots = next.slots;
        state.pendingModeSwitch = null;
        renderModal();
        return;
      }

      const configured = Ops.configuredSizes(state.slots);
      if (configured.length <= 1) {
        const next = Ops.toSingle(state, configured[0] || "");
        state.mode = next.mode;
        state.single = next.single;
        state.slots = next.slots;
        state.pendingModeSwitch = null;
        if (TB && TB.clearAllTierSlots) TB.clearAllTierSlots(state);
        renderModal();
        return;
      }

      state.pendingModeSwitch = {
        choices: configured,
        selectedSize: Ops.defaultKeepTier(state.slots)
      };
      renderModeConfirmBanner();
    }

    function renderModeConfirmBanner() {
      if (!state || !state.pendingModeSwitch) {
        confirmBanner.hidden = true;
        confirmBanner.replaceChildren();
        return;
      }
      confirmBanner.hidden = false;
      confirmBanner.replaceChildren();

      const top = el("div", "bm-confirm-top");
      top.append(el("span", "bm-confirm-title", tr("js.settings.tier_routing.modal.switch_single_confirm", state.pendingModeSwitch.choices.length)));
      confirmBanner.append(top);

      const row = el("div", "bm-confirm-choices");
      state.pendingModeSwitch.choices.forEach(function (size) {
        const s = state.slots[size];
        const picked = state.pendingModeSwitch.selectedSize === size;
        const pill = el("label", "bm-choice-pill" + (picked ? " is-picked" : ""));
        const radio = el("input");
        radio.type = "radio";
        radio.name = "bm-keep-tier";
        radio.value = size;
        radio.checked = picked;
        radio.addEventListener("change", function () {
          state.pendingModeSwitch.selectedSize = size;
          renderModeConfirmBanner();
        });
        pill.append(radio, el("span", "", M.sh(size) + ": " + ((s && (s.model || s.harness)) || "")));
        row.append(pill);
      });

      const acts = el("div", "bm-confirm-acts");
      acts.append(
        btn("btn sm ghost", tr("js.settings.tier_routing.cancel"), function () {
          state.pendingModeSwitch = null;
          renderModeConfirmBanner();
        }),
        btn("btn sm pri", tr("js.settings.tier_routing.modal.switch_single_apply"), function () {
          const next = Ops.toSingle(state, state.pendingModeSwitch.selectedSize);
          state.mode = next.mode;
          state.single = next.single;
          state.slots = next.slots;
          state.pendingModeSwitch = null;
          if (TB && TB.clearAllTierSlots) TB.clearAllTierSlots(state);
          renderModal();
        })
      );
      row.append(acts);
      confirmBanner.append(row);
    }

    function renderBody() {
      closeCopyMenu();
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive) cb.closeActive();
      bodyEl.replaceChildren();

      const isMulti = state.mode === "multi";
      const readOnly = state.readOnly;
      const hasWerk = isMulti
        ? M.SIZES.some(function (s) { return state.slots[s] && state.slots[s].harness === "werk"; })
        : Boolean(state.single && state.single.harness === "werk");

      const scroll = el("div", "bm-edit-scroll");
      const grid = el("div", "bm-grid " + (isMulti ? "is-multi" : "is-single") + (hasWerk ? " has-werk" : ""));

      const headRow = el("div", "bm-grid-head");
      const cols = isMulti
        ? (hasWerk
          ? [tr("js.settings.tier_routing.matrix.tier"), tr("js.settings.tier_routing.harness"), tr("js.settings.tier_routing.provider"), tr("js.settings.tier_routing.model"), tr("js.settings.tier_routing.effort"), tr("js.settings.tier_routing.matrix.action")]
          : [tr("js.settings.tier_routing.matrix.tier"), tr("js.settings.tier_routing.harness"), tr("js.settings.tier_routing.model"), tr("js.settings.tier_routing.effort"), tr("js.settings.tier_routing.matrix.action")])
        : (hasWerk
          ? [tr("js.settings.tier_routing.harness"), tr("js.settings.tier_routing.provider"), tr("js.settings.tier_routing.model"), tr("js.settings.tier_routing.effort")]
          : [tr("js.settings.tier_routing.harness"), tr("js.settings.tier_routing.model"), tr("js.settings.tier_routing.effort")]);

      cols.forEach(function (label, idx) {
        const isLastAction = isMulti && idx === cols.length - 1;
        headRow.append(el("div", "bm-col-th" + (isLastAction ? " right" : ""), label));
      });
      grid.append(headRow);

      if (!isMulti) {
        if (!state.single) state.single = { harness: seedHarness(), provider: "", model: "", effort: "" };
        const singleRow = el("div", "bm-grid-row");
        singleRow.dataset.editorRow = "*";
        const ctrls = buildSlotControls(state.single, {
          size: "",
          hasWerkCol: hasWerk,
          readOnly: readOnly,
          onChange: function (info) {
            if (info && info.needsRebuild) renderBody();
            updateLiveFeedback();
          }
        });
        singleRow.append(ctrls.harnessSel);
        if (hasWerk) singleRow.append(ctrls.providerWrap);
        singleRow.append(ctrls.modelWrap, ctrls.effortSel);
        grid.append(singleRow);
      } else {
        M.SIZES.forEach(function (size, idx) {
          const slot = state.slots[size];
          const row = el("div", "bm-grid-row" + (slot ? "" : " is-unset") + (state.flashSizes[size] ? " row-flash" : ""));
          row.dataset.editorRow = size;
          row.append(el("span", "bm-tier-badge", M.sh(size)));

          if (!slot) {
            const unsetSpan = el("div", "bm-unset-span");
            unsetSpan.append(
              el("span", "tag caller-pill", "→ caller." + M.sh(size)),
              el("span", "bm-unset-hint", tr("js.settings.tier_routing.modal.unset_hint", M.sh(size)))
            );
            row.append(unsetSpan);

            const unsetActs = el("div", "bm-unset-actions");
            if (!readOnly) {
              const nearest = Ops.nearestConfigured(state.slots, size);
              if (nearest) {
                unsetActs.append(btn("btn sm ghost", tr("js.settings.tier_routing.modal.copy_from", M.sh(nearest)), function () {
                  state.slots = Ops.copyTo(state.slots, nearest, size);
                  state.flashSizes = {};
                  state.flashSizes[size] = true;
                  renderBody();
                  updateLiveFeedback();
                }));
              }
              unsetActs.append(btn("btn sm", tr("js.settings.tier_routing.matrix.assign"), function () {
                const h = nearest && state.slots[nearest] ? state.slots[nearest].harness : seedHarness();
                state.slots[size] = { harness: h, provider: "", model: "", effort: "" };
                state.flashSizes = {};
                state.flashSizes[size] = true;
                renderBody();
                updateLiveFeedback();
                const targetInput = bodyEl.querySelector('[data-editor-row="' + size + '"] .tr-bundle-model');
                if (targetInput) targetInput.focus();
              }));
            }
            row.append(unsetActs);
          } else {
            const ctrls = buildSlotControls(slot, {
              size: size,
              hasWerkCol: hasWerk,
              readOnly: readOnly,
              onChange: function (info) {
                if (info && info.needsRebuild) renderBody();
                updateLiveFeedback();
              }
            });
            row.append(ctrls.harnessSel);
            if (hasWerk) row.append(ctrls.providerWrap);
            row.append(ctrls.modelWrap, ctrls.effortSel);

            const rowActs = el("div", "bm-row-actions");
            if (!readOnly) {
              const upBtn = btn("bm-ibtn", "↑", function () {
                const prev = M.SIZES[idx - 1];
                state.slots = Ops.swap(state.slots, size, prev);
                state.flashSizes = {};
                state.flashSizes[size] = true;
                state.flashSizes[prev] = true;
                renderBody();
                updateLiveFeedback();
              }, tr("js.settings.tier_routing.modal.move_up", M.sh(size)));
              upBtn.disabled = idx === 0;

              const downBtn = btn("bm-ibtn", "↓", function () {
                const next = M.SIZES[idx + 1];
                state.slots = Ops.swap(state.slots, size, next);
                state.flashSizes = {};
                state.flashSizes[size] = true;
                state.flashSizes[next] = true;
                renderBody();
                updateLiveFeedback();
              }, tr("js.settings.tier_routing.modal.move_down", M.sh(size)));
              downBtn.disabled = idx === M.SIZES.length - 1;

              const copyBtn = btn("bm-copy-btn", tr("js.settings.tier_routing.modal.copy_btn") + " ▾", null, tr("js.settings.tier_routing.modal.copy_menu", M.sh(size)));
              copyBtn.addEventListener("click", function (e) {
                e.stopPropagation();
                openCopyMenu(copyBtn, size, function (action, targetSize, includeEffort) {
                  const src = state.slots[size];
                  if (!src) return;
                  if (action === "copy-one" && targetSize) {
                    state.slots = Ops.copyTo(state.slots, size, targetSize);
                    state.flashSizes = {};
                    state.flashSizes[targetSize] = true;
                  } else if (action === "fill-all") {
                    const supportedEfforts = !includeEffort && cb
                      ? cb.effortOptions(src.harness, src.model, src.provider).map(function (o) { return o.id; }).filter(Boolean)
                      : [];
                    state.slots = Ops.fillAll(state.slots, size, {
                      withEffort: Boolean(includeEffort),
                      supportedEfforts: supportedEfforts
                    });
                    state.flashSizes = {};
                    M.SIZES.forEach(function (ts) {
                      if (ts !== size) state.flashSizes[ts] = true;
                    });
                  }
                  renderBody();
                  updateLiveFeedback();
                });
              });

              const clearBtn = btn("bm-ibtn danger-ico", "×", function () {
                state.slots = Ops.clear(state.slots, size);
                if (TB && TB.clearTierSlot) TB.clearTierSlot(state, size);
                state.flashSizes = {};
                renderBody();
                updateLiveFeedback();
              }, tr("js.settings.tier_routing.matrix.reset", M.sh(size)));

              rowActs.append(upBtn, downBtn, copyBtn, clearBtn);
            }
            row.append(rowActs);
            if (TB && TB.mountSlot) TB.mountSlot(row, host, state, size, updateLiveFeedback);
          }

          grid.append(row);
        });
        state.flashSizes = {};
      }

      scroll.append(grid);
      bodyEl.append(scroll);

      const globalErr = el("p", "ierr bm-global-err");
      globalErr.setAttribute("role", "alert");
      globalErr.hidden = true;
      bodyEl.append(globalErr);
      if (TB) TB.mount(bodyEl, host, state, updateLiveFeedback);

      if (!isMulti) {
        bodyEl.append(el("div", "bm-single-preview"));
      }
    }

    function performDelete() {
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

    function renderFooter() {
      destroyHold();
      footEl.replaceChildren();

      const view = host.S.view;
      const bundleMeta = state.isNew
        ? null
        : state.legacy
          ? M.findBundle(view, state.originalName)
          : M.findGlobalBundle(view, state.originalName);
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
            holdCtrl = window.WsHoldConfirm.attach(delBtn, {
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
          const v = validateState();
          if (!v.ok) {
            updateLiveFeedback();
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
            { originalName: orig, finalName: finalName, savedBundleNames: savedBundleNames() }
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
      ensureDialog();
      renderHeader();
      renderModeConfirmBanner();
      renderBody();
      renderFooter();
      updateLiveFeedback();
      if (!dialog.open) {
        if (typeof dialog.showModal === "function") dialog.showModal();
        else dialog.open = true;
      }
    }

    function openEdit(name, opts) {
      opts = opts || {};
      const view = host.S.view;
      if (!view || host.S.saving) return;
      const legacy = Boolean(opts.legacy);
      const bundleMeta = legacy ? M.findBundle(view, name) : M.findGlobalBundle(view, name);
      const globalCurBundles = !legacy && host.S.scope === "global" && host.S.scopes && host.S.scopes.global && host.S.scopes.global.cur
        ? host.S.scopes.global.cur.bundles : null;
      const raw = (globalCurBundles && globalCurBundles[name]) || bundleMeta;
      if (!raw) return;

      const parsed = Ops.fromPersisted(raw);
      const readOnly = Boolean(opts.readOnly) || !host.editable || host.S.scope === "project" || legacy || Boolean(bundleMeta && bundleMeta.read_only);
      state = {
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

    function openNew(opts) {
      opts = opts || {};
      if (!host.editable || host.S.scope !== "global" || host.S.saving || !host.S.view) return;
      const mode = opts.mode === "multi" ? "multi" : "single";
      const h = seedHarness();
      state = {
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
      const candidate = Ops.cloneName(baseName, isNameTaken);
      state = {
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

    function close() {
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive) cb.closeActive();
      closeCopyMenu();
      destroyHold();
      const wasOpen = Boolean(state);
      state = null;
      if (dialog && dialog.open) {
        if (typeof dialog.close === "function") dialog.close();
        else dialog.open = false;
      }
      if (wasOpen && host.onModalStateChange) host.onModalStateChange();
    }

    function isOpen() {
      return Boolean(state && dialog && dialog.open);
    }

    function activeBundle() {
      return state && !state.isNew ? { name: state.originalName, legacy: state.legacy } : null;
    }

    function dispose() {
      close();
      if (dialog && dialog.parentNode) dialog.parentNode.removeChild(dialog);
      dialog = null;
    }

    return {
      openEdit: openEdit,
      openNew: openNew,
      openClone: openClone,
      close: close,
      isOpen: isOpen,
      activeBundle: activeBundle,
      dispose: dispose
    };
  }

  window.WsTierBundleModal = { create: create, buildSlotControls: buildSlotControls };
})();
