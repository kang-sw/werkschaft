/* Option A CLI binary picker for Settings -> Account harness cards.
 * Renders the always-visible binary dropdown, custom path editor, amber
 * missing-override banner, and Rescan / Restore Auto controls.
 * Pure normalization, option building, validation, and error-key mapping live
 * in frontend/src/harness-binary-picker.ts (window.WsHarnessBinaryPicker). */
(function () {
  "use strict";

  function picker() {
    return window.WsHarnessBinaryPicker || null;
  }

  function hasInfo(item) {
    const m = picker();
    return m ? m.hasBinaryDiscovery(item) : false;
  }

  function normalize(item) {
    const m = picker();
    return m ? m.normalizeBinaryInfo(item) : null;
  }

  function create({el, append, t, h, accountRequest, onBinaryStatus, onRender}) {
    const busy = Object.create(null);    // harness -> "save" | "rescan"
    const custom = Object.create(null);  // harness -> {value, error}
    const flash = Object.create(null);   // harness -> {text, tone}
    const timers = Object.create(null);
    let rescanning = false;
    let pendingFocus = "";

    function clearFlashTimer(harness) {
      if (timers[harness]) {
        window.clearTimeout(timers[harness]);
        delete timers[harness];
      }
    }

    function setFlash(harness, text, tone) {
      clearFlashTimer(harness);
      flash[harness] = {text, tone: tone || ""};
      timers[harness] = window.setTimeout(() => {
        delete timers[harness];
        delete flash[harness];
        onRender();
      }, 3600);
    }

    function sourceLabel(source) {
      const m = picker();
      const key = m ? m.sourceLabelKey(source) : "";
      return key ? t(key) : "";
    }

    function binaryPill(label, tone, mono) {
      const cls = "acc-bin-pill" + (tone ? " " + tone : "") + (mono ? " mono" : "");
      return el("span", cls, label);
    }

    function spinner() {
      const s = el("span", "acc-bin-spin");
      s.setAttribute("aria-hidden", "true");
      return s;
    }

    function pathNode(text, extraCls) {
      const s = el("span", "acc-bin-path" + (extraCls ? " " + extraCls : ""), text || "—");
      if (text) s.title = text;
      return s;
    }

    function formatError(err, fallbackKey) {
      const m = picker();
      const code = err && err.code;
      const mapped = m && code ? m.binaryErrorKey(code) : "";
      const base = (mapped && mapped !== "js.settings.account.request_failed")
        ? t(mapped)
        : h.errorText(code, fallbackKey);
      const detail = err && typeof err.detail === "string" ? err.detail.trim() : "";
      if (detail && code === "binary_path_invalid") {
        return base + " (" + detail + ")";
      }
      return base;
    }

    async function selectBinary(harness, path, okMessage) {
      busy[harness] = "save";
      onRender();
      try {
        const nextStatus = await accountRequest("harness-binary/select", {harness, path});
        delete custom[harness];
        delete busy[harness];
        if (nextStatus && typeof nextStatus === "object") onBinaryStatus(nextStatus);
        setFlash(harness, okMessage || t("js.settings.account.binary_saved"), "ok");
      } catch (err) {
        delete busy[harness];
        const msg = formatError(err, "js.settings.account.binary_err_config_failed");
        if (custom[harness]) custom[harness].error = msg;
        else setFlash(harness, msg, "fail");
      }
      onRender();
    }

    async function rescanAll(triggerHarness, wasAvailable) {
      if (rescanning) return;
      rescanning = true;
      busy[triggerHarness] = "rescan";
      onRender();
      try {
        const nextStatus = await accountRequest("harness-binary/rescan", {});
        rescanning = false;
        delete busy[triggerHarness];
        if (nextStatus && typeof nextStatus === "object") {
          onBinaryStatus(nextStatus);
          const auths = Array.isArray(nextStatus.harness_auth) ? nextStatus.harness_auth : [];
          const updated = auths.find(i => i && i.harness === triggerHarness);
          const info = normalize(updated);
          const count = info ? info.discovered.length : 0;
          if (info && !wasAvailable && info.isAvailable && count > 0) {
            setFlash(triggerHarness, t("js.settings.account.binary_rescanned_found", count), "ok");
          } else {
            setFlash(triggerHarness, t("js.settings.account.binary_rescanned", count), info && info.isAvailable ? "ok" : "");
          }
        }
      } catch (err) {
        rescanning = false;
        delete busy[triggerHarness];
        setFlash(triggerHarness, formatError(err, "js.settings.account.binary_rescan_failed"), "fail");
      }
      onRender();
    }

    function openCustom(harness, initialValue) {
      custom[harness] = {value: initialValue || "", error: ""};
      pendingFocus = "custom-" + harness;
      onRender();
    }

    function closeCustom(harness) {
      if (!custom[harness]) return;
      delete custom[harness];
      onRender();
    }

    function renderHeaderActions(harness, item, container) {
      if (!hasInfo(item)) return;
      const info = normalize(item);
      if (!info) return;
      const isBusy = !!busy[harness] || rescanning;

      if (info.isMissingOverride) {
        const restoreBtn = h.ab(t("js.settings.account.binary_restore_auto"),
          () => selectBinary(harness, "", t("js.settings.account.binary_restored_auto")),
          {cls: "warn", title: t("js.settings.account.binary_restore_auto_title"), disabled: isBusy});
        restoreBtn.dataset.binaryRestoreAuto = harness;
        container.append(restoreBtn);
      }

      const isRescanBusy = busy[harness] === "rescan";
      const tone = (!info.isAvailable && !info.isMissingOverride) ? "warn" : "pri";
      const rescanBtn = h.ab(
        isRescanBusy ? t("js.settings.account.binary_rescanning") : t("js.settings.account.binary_rescan"),
        () => rescanAll(harness, info.isAvailable),
        {cls: tone, title: t("js.settings.account.binary_rescan_title"), disabled: isBusy}
      );
      rescanBtn.dataset.binaryRescan = harness;
      const lead = isRescanBusy ? spinner() : el("span", "acc-bin-ico", "↻");
      lead.setAttribute("aria-hidden", "true");
      rescanBtn.prepend(lead);
      container.append(rescanBtn);
    }

    function renderStatePill(info) {
      if (info.isMissingOverride) return binaryPill(t("js.settings.account.binary_state_missing_override"), "warn");
      if (info.binaryError) return binaryPill(t("js.settings.account.binary_unavailable"), "warn");
      if (info.isNotFound) return binaryPill(t("js.settings.account.binary_state_not_found"), "");
      if (info.stateKind === "explicit") return binaryPill(t("js.settings.account.binary_state_custom"), "pri");
      return binaryPill(t("js.settings.account.binary_state_auto"), "ok");
    }

    function renderCustomForm(harness, meta) {
      const m = picker();
      const state = custom[harness];
      const frag = document.createDocumentFragment();
      const form = el("form", "acc-bin-custom");
      form.dataset.binaryCustomForm = harness;

      const input = el("input", "acc-bin-inp");
      input.type = "text";
      input.id = "acc-bin-custom-" + harness;
      input.spellcheck = false;
      input.autocomplete = "off";
      input.placeholder = t("js.settings.account.binary_custom_placeholder", harness);
      input.value = state.value;
      input.dataset.binaryCustomInput = harness;
      input.setAttribute("aria-label", t("js.settings.account.binary_custom_aria", meta.title));
      if (state.error) input.setAttribute("aria-invalid", "true");

      input.addEventListener("input", () => {
        state.value = input.value;
        if (state.error) {
          state.error = "";
          input.removeAttribute("aria-invalid");
          const errNode = form.nextSibling;
          if (errNode && errNode.dataset && errNode.dataset.binaryError === harness) errNode.remove();
        }
      });
      input.addEventListener("keydown", e => {
        if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          closeCustom(harness);
        }
      });

      const applyBtn = h.ab(t("js.settings.account.binary_apply"), null, {
        cls: "solid", submit: true, disabled: busy[harness] === "save"
      });
      applyBtn.dataset.binaryCustomApply = harness;
      const cancelBtn = h.ab(t("js.settings.account.cancel"), () => closeCustom(harness), {
        disabled: busy[harness] === "save"
      });
      cancelBtn.dataset.binaryCustomCancel = harness;

      form.addEventListener("submit", e => {
        e.preventDefault();
        if (!m) return;
        const check = m.validateCustomPath(state.value);
        if (!check.ok) {
          state.error = t(check.errorKey);
          onRender();
          return;
        }
        selectBinary(harness, check.path, t("js.settings.account.binary_saved"));
      });

      append(form, input, applyBtn, cancelBtn);
      frag.append(form);
      if (state.error) {
        const errEl = el("div", "acc-bin-msg fail", state.error);
        errEl.dataset.binaryError = harness;
        errEl.setAttribute("role", "alert");
        frag.append(errEl);
      } else {
        frag.append(el("div", "acc-bin-msg", t("js.settings.account.binary_custom_hint")));
      }
      return frag;
    }

    function renderResolvedLine(info) {
      const row = el("div", "acc-bin-res");
      if (info.isAvailable) {
        row.append(binaryPill(t("js.settings.account.binary_in_use"), "ok"), pathNode(info.binaryPath));
        const src = sourceLabel(info.binarySource);
        if (src) row.append(binaryPill(src, ""));
        if (info.version) row.append(binaryPill(info.version, "", true));
      } else if (info.isMissingOverride) {
        row.append(binaryPill(t("js.settings.account.binary_unavailable"), "warn"), pathNode(info.configuredOverride, "strike"));
      } else if (info.binaryError && info.binaryPath) {
        row.append(binaryPill(t("js.settings.account.binary_unavailable"), "warn"), pathNode(info.binaryPath));
        const src = sourceLabel(info.binarySource);
        if (src) row.append(binaryPill(src, ""));
      } else {
        row.append(binaryPill(t("js.settings.account.binary_state_not_found"), ""),
          el("span", "acc-bin-path dim", t("js.settings.account.binary_not_found_detail")));
      }
      return row;
    }

    function renderMessageLine(harness, info) {
      const f = flash[harness];
      if (f) {
        const m = el("div", "acc-bin-msg flash" + (f.tone ? " " + f.tone : ""), f.text);
        m.dataset.binaryFlash = harness;
        m.setAttribute("role", "status");
        return m;
      }
      if (info.isMissingOverride) {
        const w = el("div", "acc-bin-msg warn", t("js.settings.account.binary_missing_override_warn"));
        w.dataset.binaryMissingWarn = harness;
        return w;
      }
      if (info.binaryError) {
        const w = el("div", "acc-bin-msg warn", info.binaryError);
        w.dataset.binaryLaunchError = harness;
        return w;
      }
      if (info.isNotFound) {
        return el("div", "acc-bin-msg", t("js.settings.account.binary_not_found_hint"));
      }
      return null;
    }

    function renderRow(harness, item, meta) {
      const m = picker();
      if (!m || !hasInfo(item)) return null;
      const info = normalize(item);
      if (!info) return null;
      const isBusy = !!busy[harness] || rescanning;
      const boxCls = "acc-bin" + ((info.isMissingOverride || info.binaryError) ? " is-broken" : info.isNotFound ? " is-missing" : "");
      const box = el("div", boxCls);
      box.dataset.binaryPicker = harness;
      box.dataset.binaryState = info.stateKind;

      const line = el("div", "acc-bin-line");
      line.append(el("span", "acc-bin-lbl", t("js.settings.account.binary_label")));

      const wrap = el("div", "acc-bin-sel" + (info.isMissingOverride ? " is-warn" : ""));
      const sel = el("select", "");
      sel.id = "acc-bin-sel-" + harness;
      sel.dataset.binarySelect = harness;
      sel.setAttribute("aria-label", t("js.settings.account.binary_select_aria", meta.title));

      const opts = m.buildSelectOptions(info, {
        auto: t("js.settings.account.binary_auto_option"),
        enterCustom: t("js.settings.account.binary_custom_option"),
        missingSuffix: t("js.settings.account.binary_suffix_missing"),
        customSuffix: t("js.settings.account.binary_suffix_custom"),
        recommended: t("js.settings.account.binary_recommended"),
        sourceLabel
      });
      for (const itemOpt of opts) {
        const opt = el("option", "", itemOpt.label);
        opt.value = itemOpt.value;
        sel.append(opt);
      }

      sel.value = custom[harness] ? m.CUSTOM_OPTION_VALUE : info.configuredOverride;
      sel.disabled = isBusy;
      sel.addEventListener("change", () => {
        if (sel.value === m.CUSTOM_OPTION_VALUE) {
          openCustom(harness, info.configuredOverride);
        } else {
          delete custom[harness];
          selectBinary(harness, sel.value, sel.value ? t("js.settings.account.binary_saved") : t("js.settings.account.binary_restored_auto"));
        }
      });
      wrap.append(sel);

      const customOpen = !!custom[harness];
      const customToggle = h.ab(t("js.settings.account.binary_custom_btn"), () => {
        if (customOpen) closeCustom(harness);
        else openCustom(harness, info.configuredOverride);
      }, {cls: customOpen ? "pri" : "", disabled: isBusy});
      customToggle.dataset.binaryCustomToggle = harness;
      customToggle.setAttribute("aria-expanded", String(customOpen));

      append(line, wrap, renderStatePill(info), customToggle);
      if (busy[harness] === "save") line.append(spinner());
      box.append(line);

      if (customOpen) {
        box.append(renderCustomForm(harness, meta));
      } else {
        box.append(renderResolvedLine(info));
        const msg = renderMessageLine(harness, info);
        if (msg) box.append(msg);
      }
      return box;
    }

    function applyPendingFocus(container) {
      if (!pendingFocus || !container) return;
      const id = pendingFocus.startsWith("custom-") ? "acc-bin-custom-" + pendingFocus.slice(7) : "";
      pendingFocus = "";
      if (!id) return;
      const target = container.querySelector("#" + id);
      if (target && typeof target.focus === "function") target.focus({preventScroll: true});
    }

    function summaryKey(item) {
      if (!hasInfo(item)) return "";
      const info = normalize(item);
      if (!info) return "";
      if (info.isMissingOverride) return "js.settings.account.binary_missing_override_summary";
      if (info.isNotFound) return "js.settings.account.binary_unavailable_summary";
      return "";
    }

    function closeEditors() {
      for (const k of Object.keys(custom)) delete custom[k];
    }

    function destroy() {
      for (const k of Object.keys(timers)) clearFlashTimer(k);
    }

    return {
      hasInfo,
      normalize,
      renderHeaderActions,
      renderRow,
      applyPendingFocus,
      summaryKey,
      closeEditors,
      destroy
    };
  }

  window.WsSettingsAccountBinary = {
    create,
    hasInfo,
    normalize,
    get CUSTOM() {
      const m = picker();
      return m ? m.CUSTOM_OPTION_VALUE : "__custom__";
    }
  };
}());
