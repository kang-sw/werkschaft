// Tier routing bundle editor modal rendering: dialog shell, escape handling,
// header/rename UI, mode switching banner, live validation feedback, and body grid.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const Ops = window.WsTierBundleOps;
  const TB = window.WsTierBadges;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn, dispHarness = G.dispHarness;

  function create(ctx) {
    const host = ctx.host;
    const controls = ctx.controls;
    const harnessTarget = ctx.harnessTarget;
    const harnessBadge = ctx.harnessBadge;
    const iconBtn = ctx.iconBtn;
    const buildSlotControls = ctx.buildSlotControls;

    // Escape closes one layer at a time, innermost first.
    function handleEscapeStep(e) {
      const state = ctx.state;
      if (state && state.harnessMode && state.harnessPending) {
        if (e) { e.preventDefault(); e.stopPropagation(); }
        return;
      }
      const cb = window.WsSettingsCombobox;
      if (controls.cancelDrag() || (cb && cb.closeActive && cb.closeActive()) || controls.closeBadgePopover(true)) {
        if (e) { e.preventDefault(); e.stopPropagation(); }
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
      ctx.close();
    }

    function ensureDialog() {
      if (ctx.dialog && ctx.dialog.parentNode === host.root) return ctx.dialog;
      const dialog = el("dialog", "bm-dialog");
      dialog.setAttribute("aria-modal", "true");

      const hd = el("header", "bm-modal-hd");
      const titleWrap = el("div", "bm-modal-title-wrap");
      const hdRight = el("div", "bm-modal-hd-right");
      const modeSeg = el("div", "seg bm-mode-seg");
      modeSeg.setAttribute("role", "group");
      modeSeg.setAttribute("aria-label", tr("js.settings.tier_routing.modal.mode"));
      const closeBtn = btn("x bm-modal-close", "×", function () { ctx.close(); }, tr("js.settings.tier_routing.insp.close"));
      hdRight.append(modeSeg, closeBtn);
      hd.append(titleWrap, hdRight);

      const confirmBanner = el("div", "bm-inline-confirm");
      confirmBanner.hidden = true;
      const bodyEl = el("div", "bm-modal-body");
      const footEl = el("footer", "bm-modal-foot");
      // Outside bodyEl, so an announcement survives the row redraw it reports.
      const liveEl = el("div", "bm-live");
      liveEl.setAttribute("role", "status");
      liveEl.setAttribute("aria-live", "polite");

      dialog.append(hd, confirmBanner, bodyEl, footEl, liveEl);

      dialog.addEventListener("keydown", function (e) {
        if (!ctx.state || e.key !== "Escape" || e.isComposing) return;
        handleEscapeStep(e);
      }, true);
      dialog.addEventListener("cancel", function (e) {
        e.preventDefault();
        handleEscapeStep(null);
      });
      // A row dropped over the backdrop ends in a click on the dialog itself.
      dialog.addEventListener("pointerdown", function () { ctx.swallowClick = false; }, true);
      dialog.addEventListener("click", function (e) {
        if (e.target === dialog && !ctx.swallowClick) {
          if (ctx.state && ctx.state.harnessMode && ctx.state.harnessPending) return;
          ctx.close();
        }
      });

      ctx.dialog = dialog;
      ctx.titleWrap = titleWrap;
      ctx.modeSeg = modeSeg;
      ctx.closeBtn = closeBtn;
      ctx.confirmBanner = confirmBanner;
      ctx.bodyEl = bodyEl;
      ctx.footEl = footEl;
      ctx.liveEl = liveEl;
      host.root.append(dialog);
      return dialog;
    }

    function renderSinglePreviewBar() {
      const state = ctx.state;
      const bar = ctx.bodyEl && ctx.bodyEl.querySelector(".bm-single-preview");
      if (!state || !bar || state.mode !== "single") return;
      bar.replaceChildren();

      const slot = state.single || Ops.cleanSlot({});
      const v = controls.validateState();
      const errMsg = controls.slotErrorMessage(v.slotErrors["*"]);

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
      const state = ctx.state, dialog = ctx.dialog, footEl = ctx.footEl, bodyEl = ctx.bodyEl, titleWrap = ctx.titleWrap;
      if (!state || !dialog) return;
      const v = controls.validateState();
      const nameErr = controls.nameErrorMessage(v.nameErrorCode, state.draftName);
      const saveErr = state.harnessMode ? String(state.saveError || "") : "";
      const generalErr = saveErr || controls.generalErrorMessage(v.generalErrorCode);

      const applyBtn = footEl && footEl.querySelector(".bm-apply-btn");
      if (applyBtn) {
        const harnessBusy = Boolean(state.harnessMode && state.harnessPending);
        const harnessUnsupported = Boolean(state.harnessMode && state.harnessUnsupported);
        applyBtn.disabled = !v.ok || harnessBusy || harnessUnsupported;
        const firstSlotErr = Object.keys(v.slotErrors).length ? controls.slotErrorMessage(v.slotErrors[Object.keys(v.slotErrors)[0]]) : "";
        const badgeErr = TB && TB.firstError ? TB.firstError(state) : "";
        applyBtn.title = harnessUnsupported ? tr("js.settings.error.upgrade_required") : v.ok ? "" : (nameErr || generalErr || firstSlotErr || badgeErr);
      }
      const cancelBtn = footEl && footEl.querySelector(".bm-cancel-btn");
      if (cancelBtn) cancelBtn.disabled = Boolean(state.harnessMode && state.harnessPending);
      if (ctx.closeBtn) ctx.closeBtn.disabled = Boolean(state.harnessMode && state.harnessPending);
      const busy = Boolean(state.harnessMode && state.harnessPending);
      dialog.setAttribute("aria-busy", busy ? "true" : "false");
      dialog.classList.toggle("is-busy", busy);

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

      if (state.harnessMode) {
        M.SIZES.forEach(function (size) {
          const resetBtn = bodyEl && bodyEl.querySelector('[data-harness-reset="' + size + '"]');
          if (!resetBtn) return;
          const hasStored = Boolean(state.harnessStored && state.harnessStored[size]);
          const resetInactive = Boolean(state.harnessReset[size]) || (!hasStored && !state.harnessEdited[size]);
          resetBtn.disabled = Boolean(state.readOnly || state.harnessPending) || resetInactive;
          resetBtn.classList.toggle("is-default", resetInactive);
        });
      }

      if (state.mode === "multi") {
        M.SIZES.forEach(function (size) {
          const row = bodyEl && bodyEl.querySelector('[data-editor-row="' + size + '"]');
          if (!row) return;
          const msg = controls.slotErrorMessage(v.slotErrors[size]);
          row.classList.toggle("is-invalid-row", Boolean(msg));
          const inp = row.querySelector(".tr-bundle-model");
          if (inp) inp.classList.toggle("is-invalid", Boolean(msg));
          const errNode = row.querySelector(".bm-row-err");
          if (errNode) {
            errNode.textContent = msg;
            errNode.hidden = !msg;
          }
        });
      } else {
        const singleRow = bodyEl && bodyEl.querySelector('[data-editor-row="*"]');
        const msg = controls.slotErrorMessage(v.slotErrors["*"]);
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
      const state = ctx.state, dialog = ctx.dialog, titleWrap = ctx.titleWrap, modeSeg = ctx.modeSeg;
      titleWrap.replaceChildren();
      modeSeg.replaceChildren();
      if (state.harnessMode) {
        // Locked identity: no rename, no Single/Multi toggle. Clone/Delete
        // are likewise absent from the footer in this mode.
        dialog.setAttribute("aria-label", dispHarness(state.harness));
        dialog.dataset.harnessMode = state.harness;
        titleWrap.classList.add("is-harness-head");
        const headRow = el("div", "bm-harness-head");
        const mark = G.harnessIcon ? G.harnessIcon(state.harness, { size: "lg", title: dispHarness(state.harness) }) : harnessBadge(state.harness);
        if (mark) headRow.append(mark);
        headRow.append(
          el("h2", "bm-modal-title mono", dispHarness(state.harness)),
          el("span", "tag harness-mode-tag", G.text("js.settings.tier_routing.harness.builtin_badge", "Built-in Harness"))
        );
        if (state.readOnly) headRow.append(el("span", "tag", tr("js.settings.tier_routing.matrix.read_only")));
        titleWrap.append(headRow);
        const scopeName = host.S.scope === "project" ? tr("js.settings.tier_routing.prec.project") : tr("js.settings.tier_routing.scope.global");
        const scopeRow = el("div", "bm-harness-meta");
        scopeRow.append(
          el("span", "bm-harness-chip", M.SIZES.map(M.sh).join(" / ")),
          el("span", "bm-harness-chip bm-harness-chip-scope", scopeName)
        );
        scopeRow.title = G.text("js.settings.tier_routing.harness.scope_hint", "4 fixed slots (S/M/L/XL) · harness locked · scope: {0}", scopeName);
        titleWrap.append(scopeRow);
        return;
      }
      titleWrap.classList.remove("is-harness-head");
      delete dialog.dataset.harnessMode;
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
          const v = controls.validateState();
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
          if (e.relatedTarget && ctx.footEl && ctx.footEl.contains(e.relatedTarget)) return;
          commitInlineRename();
        });
        inlineWrap.append(inp);

        if (!state.isNew) {
          const okBtn = btn("btn sm pri", tr("js.settings.tier_routing.modal.confirm"), function () {
            const v = controls.validateState();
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
      const state = ctx.state;
      controls.closeBadgePopover(false);
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive) cb.closeActive();

      if (toMulti) {
        const next = Ops.toMulti(state, controls.seedHarness());
        state.mode = next.mode;
        state.single = next.single;
        state.slots = next.slots;
        state.pendingModeSwitch = null;
        ctx.renderModal();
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
        ctx.renderModal();
        return;
      }

      state.pendingModeSwitch = {
        choices: configured,
        selectedSize: Ops.defaultKeepTier(state.slots)
      };
      renderModeConfirmBanner();
    }

    function renderModeConfirmBanner() {
      const state = ctx.state, confirmBanner = ctx.confirmBanner;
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
        pill.append(radio, el("span", "", M.sh(size) + ": " + ((s && (s.model || dispHarness(s.harness))) || "")));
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
          ctx.renderModal();
        })
      );
      row.append(acts);
      confirmBanner.append(row);
    }

    function renderBody() {
      const state = ctx.state, bodyEl = ctx.bodyEl;
      controls.endDrag();
      controls.closeBadgePopover(false);
      const cb = window.WsSettingsCombobox;
      if (cb && cb.closeActive) cb.closeActive();
      controls.syncChoicePolicy();
      controls.disposeRows();
      bodyEl.replaceChildren();

      const isMulti = state.mode === "multi";
      const readOnly = state.readOnly;
      const busy = Boolean(state.harnessMode && state.harnessPending);
      const hasWerk = isMulti
        ? M.SIZES.some(function (s) { return state.slots[s] && state.slots[s].harness === "werk"; })
        : Boolean(state.single && state.single.harness === "werk");

      const scroll = el("div", "bm-edit-scroll");
      const grid = el("div", "bm-grid " + (isMulti ? "is-multi" : "is-single") + (hasWerk ? " has-werk has-provider" : "") + (state.harnessMode ? " is-harness" : ""));

      const headRow = el("div", "bm-grid-head");
      const cols = state.harnessMode
        ? [tr("js.settings.tier_routing.matrix.tier")].concat(hasWerk ? [tr("js.settings.tier_routing.provider")] : [], [tr("js.settings.tier_routing.model"), tr("js.settings.tier_routing.effort"), tr("js.settings.tier_routing.matrix.action")])
        : isMulti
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
        if (!state.single) state.single = { harness: controls.seedHarness(), provider: "", model: "", effort: "" };
        const singleRow = el("div", "bm-grid-row");
        singleRow.dataset.editorRow = "*";
        if (controls.modalHarnessDisabled(state.single.harness)) {
          singleRow.classList.add("tr-disabled");
          singleRow.dataset.tierDisabled = harnessTarget(state.single.harness) || state.single.harness;
        }
        const ctrls = buildSlotControls(state.single, {
          popupMinWidth: 380,
          size: "",
          hasWerkCol: hasWerk,
          readOnly: readOnly,
          view: host.S.view,
          isHarnessDisabled: controls.modalHarnessDisabled,
          onChange: function (info) {
            if (info && info.needsRebuild) renderBody();
            updateLiveFeedback();
          }
        });
        ctx.rowDisposers.push(ctrls.dispose);
        singleRow.append(ctrls.harnessSel);
        if (hasWerk) singleRow.append(ctrls.providerWrap);
        singleRow.append(ctrls.modelWrap, ctrls.effortSel);
        grid.append(singleRow);
      } else {
        M.SIZES.forEach(function (size) {
          const slot = state.slots[size];
          const row = el("div", "bm-grid-row" + (slot ? "" : " is-unset") + (state.flashSizes[size] ? " row-flash" : ""));
          row.dataset.editorRow = size;
          const lead = el("div", "bm-row-lead");
          if (!readOnly && !state.harnessMode) lead.append(controls.dragHandle(size));
          lead.append(el("span", "bm-tier-badge", M.sh(size)));
          if (state.harnessMode && state.harnessSources && state.harnessSources[size]) {
            const prov = el("span", "bm-prov-dot src-" + state.harnessSources[size], "●");
            prov.title = state.harnessSources[size];
            prov.dataset.harnessSource = size;
            lead.append(prov);
          }
          row.append(lead);

          if (!slot) {
            const unsetSpan = el("div", "bm-unset-span");
            const hint = el("span", "bm-unset-hint", tr("js.settings.tier_routing.modal.unset_hint", M.sh(size)));
            hint.title = hint.textContent;
            unsetSpan.append(el("span", "tag caller-pill", "→ caller." + M.sh(size)), hint);
            if (!readOnly) {
              unsetSpan.append(btn("btn sm bm-assign-btn", tr("js.settings.tier_routing.matrix.assign"), function () {
                const nearest = Ops.nearestConfigured(state.slots, size);
                state.slots[size] = { harness: nearest ? state.slots[nearest].harness : controls.seedHarness(), provider: "", model: "", effort: "" };
                controls.redrawRows([size], size, ".tr-bundle-model");
              }));
            }
            row.append(unsetSpan);
          } else {
            if (controls.modalHarnessDisabled(slot.harness)) {
              row.classList.add("tr-disabled");
              row.dataset.tierDisabled = harnessTarget(slot.harness) || slot.harness;
            }
            const ctrls = buildSlotControls(slot, {
              popupMinWidth: 380,
              size: size,
              hasWerkCol: hasWerk,
              readOnly: readOnly,
              busy: busy,
              lockHarness: Boolean(state.harnessMode),
              view: host.S.view,
              isHarnessDisabled: controls.modalHarnessDisabled,
              providerExplicit: Boolean(state.harnessProviderTouched && state.harnessProviderTouched[size]),
              onChange: function (info) {
                if (state.harnessMode) {
                  if (info && info.resetProviderIntent) state.harnessProviderTouched[size] = false;
                  else if (info && info.providerIntent) state.harnessProviderTouched[size] = true;
                  state.harnessReset[size] = false;
                  state.harnessEdited[size] = true;
                  if (!state.harnessUnsupported) state.saveError = "";
                }
                if (info && info.needsRebuild) renderBody();
                updateLiveFeedback();
              }
            });
            ctx.rowDisposers.push(ctrls.dispose);
            if (!state.harnessMode) row.append(ctrls.harnessSel);
            if (hasWerk) row.append(ctrls.providerWrap);
            row.append(ctrls.modelWrap, ctrls.effortSel);
            if (TB && TB.mountSlot && !state.harnessMode) TB.mountSlot(lead, host, state, size, updateLiveFeedback);
          }

          if (state.harnessMode) {
            const resetLabel = G.text("js.settings.tier_routing.harness.reset_slot", "Reset to default");
            const resetHint = G.text("js.settings.tier_routing.harness.reset_slot_hint", "Reset this slot to its built-in default");
            const hasStored = Boolean(state.harnessStored && state.harnessStored[size]);
            const resetInactive = Boolean(state.harnessReset[size]) || (!hasStored && !state.harnessEdited[size]);
            const reset = iconBtn("bm-ibtn bm-harness-reset", "reset", resetLabel, function () {
              if (!ctx.state || ctx.state.harnessPending || ctx.state.readOnly) return;
              const d = ctx.state.harnessDefaults && ctx.state.harnessDefaults[size];
              ctx.state.slots[size] = d ? Ops.cleanSlot(d) : { harness: ctx.state.harness, provider: "", model: "", effort: "" };
              ctx.state.harnessReset[size] = true;
              ctx.state.harnessEdited[size] = false;
              ctx.state.harnessProviderTouched[size] = false;
              if (!ctx.state.harnessUnsupported) ctx.state.saveError = "";
              renderBody();
              updateLiveFeedback();
            });
            reset.dataset.harnessReset = size;
            reset.title = resetHint;
            reset.setAttribute("aria-label", resetLabel);
            reset.disabled = readOnly || busy || resetInactive;
            reset.classList.toggle("is-default", resetInactive);
            const cell = el("div", "bm-row-actions bm-harness-actions");
            cell.append(reset);
            row.append(cell);
          } else {
            row.append(controls.rowActions(size, Boolean(slot)));
          }
          grid.append(row);
        });
        state.flashSizes = {};
      }

      scroll.append(grid);
      bodyEl.append(scroll);
      if (state.harnessMode && state.harness === "werk") {
        bodyEl.append(el("p", "hint bm-harness-werk-hint", G.text("js.settings.tier_routing.harness.werk_hint", "Werk: provider selector applies per slot; an openrouter/local route may need the account remedy from the tiers section.")));
      }

      const globalErr = el("p", "ierr bm-global-err");
      globalErr.setAttribute("role", "alert");
      globalErr.hidden = true;
      bodyEl.append(globalErr);
      if (TB && !state.harnessMode) TB.mount(bodyEl, host, state, updateLiveFeedback);

      if (!isMulti) {
        bodyEl.append(el("div", "bm-single-preview"));
      }
    }

    return {
      handleEscapeStep: handleEscapeStep,
      ensureDialog: ensureDialog,
      renderSinglePreviewBar: renderSinglePreviewBar,
      updateLiveFeedback: updateLiveFeedback,
      renderHeader: renderHeader,
      handleModeSwitch: handleModeSwitch,
      renderModeConfirmBanner: renderModeConfirmBanner,
      renderBody: renderBody
    };
  }

  window.WsTierBundleModalRender = { create: create };
})();
