/* Group 1 of Settings -> Account: External CLI Harness Accounts (Claude Code, Codex CLI, Antigravity). */
(function () {
  "use strict";

  const HARNESS_ORDER = ["claude", "codex", "agy"];
  const HARNESS_META = {
    claude: {title: "Claude Code", monogram: "C", iconClass: "ic-claude"},
    codex: {title: "Codex CLI", monogram: "X", iconClass: "ic-codex"},
    agy: {title: "Antigravity", monogram: "A", iconClass: "ic-agy"}
  };
  const SLOTS_DESCRIPTION_KEY = {
    claude: "js.settings.account.claude_slots_description",
    codex: "js.settings.account.codex_slots_description",
    agy: "js.settings.account.agy_slots_description"
  };
  // harness_auth only carries their Default login attempt (no probe, pill, Re-verify
  // or card); env-isolated slots let the Default refresh run while another is active.
  const LOGIN_CARRIERS = ["claude", "codex"];
  const REAUTH_MODE_KEY = "ws.account.codexReauthMode";
  const MODE_LABEL_KEY = {
    browser: "js.settings.account.slot_sign_in_browser",
    device_auth: "js.settings.account.slot_sign_in_device"
  };
  const MODE_SHORT_KEY = {
    browser: "js.settings.account.mode_browser_short",
    device_auth: "js.settings.account.mode_device_short"
  };

  function authPillOf(item) {
    if (item.auth_required) return {label: "js.settings.account.reauth_required", tone: "fail"};
    if (item.probed && !item.status) return {label: "js.settings.account.signed_in", tone: "ok"};
    return {label: "js.settings.account.status_unknown", tone: "unset"};
  }

  function create(ctx) {
    const {el, append, button, t, h, nav, accountRequest, pending, refreshStatus} = ctx;
    const group = h.groupCard("1", t("js.settings.account.group_harness_title"), t("js.settings.account.group_harness_subtitle"));
    group.root.dataset.accountGroup = "harness";
    group.root.hidden = true;
    const policyNode = ctx.harnessPolicy && ctx.harnessPolicy.element ? ctx.harnessPolicy.element : null;

    let slotSignIn = null, slotPollTimer = null, slotBusy = false, slotError = "", slotErrorHarness = "";
    let slotAddForm = null;
    let modePicker = null; // {harness, kind: "add" | "default" | "managed", slotId, drawer, modeBtns, onWinKeyDown}
    let renameState = null;
    let harnessAuthSignIn = null, harnessAuthPollTimer = null, harnessAuthBusy = false;
    let harnessAuthError = "", harnessAuthErrorHarness = "";
    const binaryCtrl = window.WsSettingsAccountBinary
      ? window.WsSettingsAccountBinary.create({
          el, append, t, h, accountRequest,
          onBinaryStatus: result => {
            if (typeof ctx.applyExternalStatus === "function") ctx.applyExternalStatus(result, true);
            else refreshStatus();
          },
          onRender: () => render()
        })
      : null;
    const hasBinaryItem = item => !!(binaryCtrl && binaryCtrl.hasInfo(item));
    const invalidateChoices = () => {
      if (window.WsSettingsCombobox && typeof window.WsSettingsCombobox.invalidateChoices === "function") {
        window.WsSettingsCombobox.invalidateChoices();
      }
    };
    const titleOf = harness => (HARNESS_META[harness] || {}).title || harness;
    // A probed auth provider (agy); default-login carriers are not.
    const hasHarnessAuth = item => !!(item && (
      item.probed || item.probing || item.auth_required || item.status || item.single_slot ||
      (!LOGIN_CARRIERS.includes(item.harness) &&
        (pending(item.sign_in) || (item.available && (item.harness === "agy" || !hasBinaryItem(item)))))
    ));

    function scheduleSlotPoll() {
      if (slotPollTimer || !pending(slotSignIn)) return;
      slotPollTimer = window.setTimeout(pollSlotSignIn, 900);
    }

    async function pollSlotSignIn() {
      slotPollTimer = null;
      if (!pending(slotSignIn)) return;
      try {
        const before = slotSignIn;
        const result = await accountRequest("slots/sign-in/status");
        if (before !== slotSignIn) return;
        if (JSON.stringify(result) === JSON.stringify(before) && !slotError) return;
        slotSignIn = result;
        slotError = "";
        slotErrorHarness = "";
        render();
        if (result.state === "succeeded") {
          invalidateChoices();
          await refreshStatus();
        }
      } catch (_) {
        if (!slotError) {
          slotError = t("js.settings.account.progress_failed");
          render();
        }
      } finally {
        scheduleSlotPoll();
      }
    }

    async function changeSlot(path, body) {
      if (slotBusy) return;
      slotBusy = true;
      slotError = "";
      slotErrorHarness = body?.harness || "";
      if (path === "slots/sign-in/start") {
        closeModePicker(false);
        closeSlotAddEditor();
      }
      render();
      let shouldRefresh = path === "slots/switch" || path === "slots/add" || path === "slots/remove";
      let mutatedChoices = false;
      try {
        const result = await accountRequest(path, body);
        if (path.startsWith("slots/sign-in/")) {
          slotSignIn = result;
          scheduleSlotPoll();
          if (path === "slots/sign-in/complete" && result?.state === "succeeded") {
            shouldRefresh = true;
            mutatedChoices = true;
          }
        } else if (path === "slots/switch" || path === "slots/add" || path === "slots/remove") {
          mutatedChoices = true;
        }
        if (path === "slots/add") closeSlotAddEditor();
      } catch (error) {
        slotError = h.errorText(error.code);
        slotErrorHarness = body?.harness || slotSignIn?.harness || "";
      } finally {
        slotBusy = false;
        if (mutatedChoices) invalidateChoices();
        if (shouldRefresh) await refreshStatus();
        render();
      }
    }

    function savedReauthMode(modes) {
      try {
        const saved = window.localStorage?.getItem(REAUTH_MODE_KEY);
        if (saved && modes.includes(saved)) return saved;
      } catch (_) {}
      return "";
    }

    function savePreferredReauthMode(mode) {
      try { window.localStorage?.setItem(REAUTH_MODE_KEY, mode); } catch (_) {}
    }

    function closeModePicker(restoreToBtn) {
      if (!modePicker) return;
      const {harness, kind, slotId, drawer, onWinKeyDown} = modePicker;
      window.removeEventListener("keydown", onWinKeyDown, true);
      drawer.remove();
      modePicker = null;
      if (restoreToBtn) {
        render();
        const sel = kind === "add" ? '[data-slot-add-new="' + harness + '"]' : '[data-slot-refresh="' + slotId + '"]';
        const btn = group.body.querySelector('[data-account-row="slots-' + harness + '"] ' + sel);
        if (btn) btn.focus({preventScroll: true});
      }
    }

    function cancelSlotRename(harness, slotId) {
      if (renameState && renameState.harness === harness && renameState.slotId === slotId) {
        renameState.form.remove();
        renameState = null;
      }
    }

    // Login-mode picker beneath its trigger: slot row, Default row, or add footer.
    function openModePicker(harness, kind, slotId, modes, label) {
      if (slotBusy || harnessAuthBusy) return;
      closeModePicker(false);
      closeSlotAddEditor();
      const isNew = kind === "add", isDefault = kind === "default";
      const pickerID = isNew ? "new" : slotId;
      const saved = savedReauthMode(modes);
      const preferred = saved || (modes.includes("browser") ? "browser" : modes[0]);
      const drawer = el("div", "acc-drawer");
      if (isNew) drawer.dataset.slotAddPicker = harness;
      else drawer.dataset.slotReauthPicker = slotId;
      drawer.tabIndex = -1;
      const onKeyDown = event => {
        if (event.key === "Escape") {
          event.preventDefault();
          event.stopPropagation();
          closeModePicker(true);
        }
      };
      const onWinKeyDown = event => {
        if (event.key !== "Escape" || !modePicker) return;
        const active = document.activeElement;
        if (drawer.contains(event.target) || (active && drawer.contains(active))) onKeyDown(event);
      };
      drawer.addEventListener("keydown", onKeyDown);
      window.addEventListener("keydown", onWinKeyDown, true);

      let preferredBtn = null;
      const modeBtns = modes.map(mode => {
        const isPreferred = mode === preferred;
        const btn = h.ab(MODE_LABEL_KEY[mode] ? t(MODE_LABEL_KEY[mode]) : mode, () => {
          savePreferredReauthMode(mode);
          closeModePicker(false);
          if (isDefault) {
            changeHarnessAuth("harness-auth/start", {harness, mode});
          } else if (isNew) {
            changeSlot("slots/sign-in/start", {harness, mode});
          } else {
            cancelSlotRename(harness, slotId);
            changeSlot("slots/sign-in/start", {harness, slot_id: slotId, mode, reauth: true});
          }
        }, {cls: isPreferred ? "solid" : "pri", disabled: slotBusy || harnessAuthBusy});
        btn.id = "account-slot-reauth-" + harness + "-" + pickerID + "-" + mode;
        btn.dataset.reauthMode = mode;
        if (isPreferred) {
          btn.dataset.preferred = "1";
          preferredBtn = btn;
          if (saved) btn.append(el("span", "acc-mode-badge", t("js.settings.account.mode_recent")));
        }
        btn.addEventListener("keydown", onKeyDown);
        return btn;
      });

      const cancelBtn = h.ab(t("js.settings.account.cancel"), () => closeModePicker(true));
      cancelBtn.id = "account-slot-reauth-cancel-" + harness + "-" + pickerID;
      cancelBtn.addEventListener("keydown", onKeyDown);
      const title = isNew
        ? t("js.settings.account.new_account_picker_title", titleOf(harness))
        : t("js.settings.account.slot_reauth_picker_title", label);
      const help = isNew ? "js.settings.account.new_account_picker_help"
        : (isDefault ? "js.settings.account.default_reauth_picker_help" : "js.settings.account.slot_reauth_picker_help");
      drawer.append(
        h.drawerHead(isNew ? t("js.settings.account.new_account_tag") : label, title),
        h.message(t(help)),
        append(el("div", "acc-mode-grid"), append(el("div", "acc-mode-btns"), ...modeBtns), cancelBtn)
      );
      modePicker = {harness, kind, slotId, drawer, modeBtns, onWinKeyDown};
      render();
      (preferredBtn || modeBtns[0] || cancelBtn).focus({preventScroll: true});
    }

    function closeSlotAddEditor() {
      if (!slotAddForm) return;
      slotAddForm.form.remove();
      slotAddForm = null;
    }

    function toggleSlotAddEditor(harness) {
      if (slotAddForm && slotAddForm.harness === harness) {
        closeSlotAddEditor();
        render();
        return;
      }
      if (slotBusy) return;
      closeSlotAddEditor();
      closeModePicker(false);
      slotError = "";
      slotErrorHarness = "";
      const form = el("form", "acc-drawer");
      form.dataset.slotAddForm = harness;
      form.autocomplete = "off";
      const labelInp = el("input", "inp acc-inp");
      labelInp.id = "account-slot-label-" + harness;
      labelInp.placeholder = t("js.settings.account.slot_label_placeholder");
      labelInp.maxLength = 80;
      const dirInp = el("input", "inp mono acc-inp");
      dirInp.id = "account-slot-dir-" + harness;
      dirInp.placeholder = t("js.settings.account.slot_dir_placeholder");
      dirInp.spellcheck = false;
      dirInp.required = true;
      const dirHint = h.message(t("js.settings.account.slot_dir_help"));
      const save = h.ab(t("js.settings.account.add"), null, {cls: "solid", submit: true});
      const cancel = h.ab(t("js.settings.account.cancel"), () => {
        closeSlotAddEditor();
        render();
      });
      form.append(
        h.drawerHead(t("js.settings.account.slot_custom"), t("js.settings.account.slot_add_existing")),
        append(el("div", "account-slot-form-grid"),
          h.field(t("js.settings.account.slot_label"), labelInp),
          h.field(t("js.settings.account.slot_dir_label"), dirInp, dirHint)),
        append(el("div", "acc-dr-foot"), cancel, save)
      );
      form.addEventListener("submit", event => {
        event.preventDefault();
        const dir = dirInp.value.trim();
        if (!dir || slotBusy) return;
        changeSlot("slots/add", {harness, label: labelInp.value.trim(), config_dir: dir});
      });
      slotAddForm = {harness, form, labelInp, dirInp};
      render();
      labelInp.focus();
    }

    function cancelRename(restoreToBtn) {
      if (!renameState) return;
      const {harness, slotId, form} = renameState;
      form.remove();
      renameState = null;
      render();
      if (restoreToBtn) {
        const btn = group.body.querySelector('[data-account-row="slots-' + harness + '"] [data-slot-rename="' + slotId + '"]');
        if (btn) btn.focus({preventScroll: true});
      }
    }

    function openRename(harness, slot) {
      if (slotBusy || !slot || slot.id === "default") return;
      if (pending(slotSignIn) && slotSignIn.harness === harness && slotSignIn.reauth && slotSignIn.slot_id === slot.id) return;
      if (renameState) {
        renameState.form.remove();
        renameState = null;
      }
      const form = el("form", "acc-row-edit");
      form.autocomplete = "off";
      const input = el("input", "inp acc-inp");
      input.id = "account-slot-rename-" + harness + "-" + slot.id;
      input.dataset.slotRenameInput = "1";
      input.maxLength = 80;
      input.value = slot.label || slot.id;
      input.setAttribute("aria-label", t("js.settings.account.slot_rename_label"));
      const saveBtn = h.ab(t("js.settings.save"), null, {cls: "pri", submit: true});
      const cancelBtn = h.ab(t("js.settings.account.cancel"), () => cancelRename(true));
      const errEl = h.message("", "fail");
      errEl.classList.add("acc-rename-err");
      errEl.hidden = true;
      form.append(input, saveBtn, cancelBtn, errEl);

      const state = {harness, slotId: slot.id, form, input, saveBtn, cancelBtn, errEl, busy: false};
      const showErr = text => {
        errEl.textContent = text;
        errEl.hidden = false;
        input.setAttribute("aria-invalid", "true");
        input.focus();
      };

      input.addEventListener("input", () => {
        errEl.hidden = true;
        errEl.textContent = "";
        input.removeAttribute("aria-invalid");
      });
      input.addEventListener("keydown", event => {
        if (event.key === "Escape") {
          event.preventDefault();
          event.stopPropagation();
          cancelRename(true);
        }
      });
      form.addEventListener("submit", async event => {
        event.preventDefault();
        if (state.busy) return;
        const trimmed = input.value.trim();
        if (!trimmed) return showErr(t("js.settings.account.slot_label_required"));
        if (Array.from(trimmed).length > 80) return showErr(t("js.settings.account.slot_label_too_long"));
        state.busy = true;
        input.disabled = saveBtn.disabled = cancelBtn.disabled = true;
        errEl.hidden = true;
        try {
          const updated = await accountRequest("slots/rename", {harness, slot_id: slot.id, label: trimmed});
          const list = nav.status?.slots?.[harness];
          if (Array.isArray(list)) {
            const target = list.find(item => item.id === slot.id);
            if (target) target.label = updated?.label || trimmed;
          }
          if (renameState === state) {
            form.remove();
            renameState = null;
          }
          await refreshStatus();
          render();
          const btn = group.body.querySelector('[data-account-row="slots-' + harness + '"] [data-slot-rename="' + slot.id + '"]');
          if (btn) btn.focus({preventScroll: true});
        } catch (error) {
          state.busy = false;
          if (renameState === state) {
            input.disabled = saveBtn.disabled = cancelBtn.disabled = false;
            showErr(h.errorText(error.code));
          }
        }
      });

      renameState = state;
      render();
      input.focus();
      if (typeof input.select === "function") input.select();
    }

    function scheduleHarnessAuthPoll() {
      if (harnessAuthPollTimer || !pending(harnessAuthSignIn)) return;
      harnessAuthPollTimer = window.setTimeout(pollHarnessAuth, 900);
    }

    async function pollHarnessAuth() {
      harnessAuthPollTimer = null;
      if (!pending(harnessAuthSignIn)) return;
      try {
        const before = harnessAuthSignIn;
        const result = await accountRequest("harness-auth/status");
        if (before !== harnessAuthSignIn) return;
        const nextSignIn = result?.sign_in || null;
        if (Array.isArray(result?.providers) && nav.status) nav.status.harness_auth = result.providers;
        if (JSON.stringify(nextSignIn) === JSON.stringify(before) && !harnessAuthError) return;
        harnessAuthSignIn = nextSignIn;
        harnessAuthError = "";
        render();
        if (nextSignIn?.state === "succeeded") {
          invalidateChoices();
          await refreshStatus();
        }
      } catch (_) {
        if (!harnessAuthError) {
          harnessAuthError = t("js.settings.account.progress_failed");
          harnessAuthErrorHarness = harnessAuthSignIn?.harness || "";
          render();
        }
      } finally {
        scheduleHarnessAuthPoll();
      }
    }

    async function changeHarnessAuth(path, body) {
      if (harnessAuthBusy) return;
      harnessAuthBusy = true;
      harnessAuthError = "";
      if (path === "harness-auth/start") {
        closeModePicker(false);
        closeSlotAddEditor();
      }
      render();
      try {
        const result = await accountRequest(path, body);
        if (path === "harness-auth/reverify") {
          invalidateChoices();
          await refreshStatus();
        } else if (result) {
          harnessAuthSignIn = result;
          // Keep the status copy in step so a settled attempt does not linger.
          for (const item of nav.status?.harness_auth || []) {
            if (item && item.harness === result.harness) item.sign_in = result;
          }
          scheduleHarnessAuthPoll();
          if (result.state === "succeeded") {
            invalidateChoices();
            await refreshStatus();
          }
        }
      } catch (error) {
        harnessAuthError = h.errorText(error.code);
        harnessAuthErrorHarness = body?.harness || "";
      } finally {
        harnessAuthBusy = false;
        render();
      }
    }

    const modeShort = mode => t(MODE_SHORT_KEY[mode] || MODE_SHORT_KEY.browser);

    function slotDrawer(harness, list, preservedPaste) {
      const a = slotSignIn;
      const target = a.reauth ? (list.find(s => s.id === a.slot_id)?.label || a.label || a.slot_id) : "";
      const isAgy = harness === "agy";
      return h.signInDrawer(a, {
        anchor: a.reauth ? a.slot_id : "new",
        tag: a.reauth ? target : t("js.settings.account.new_managed_slot_tag"),
        title: a.reauth
          ? t("js.settings.account.drawer_reauth_title", target, modeShort(a.mode))
          : t("js.settings.account.drawer_new_title", titleOf(harness), modeShort(a.mode)),
        pillKey: a.reauth ? "js.settings.account.slot_reauth_in_progress" : "js.settings.account.signing_in",
        busy: slotBusy,
        onCancel: () => changeSlot("slots/sign-in/cancel", {attempt: a.attempt}),
        notes: a.reauth
          ? [t("js.settings.account.slot_reauth_started", target), t("js.settings.account.slot_reauth_running_note")]
          : [t("js.settings.account.slot_login_started")],
        paste: {
          id: "account-slot-paste-" + harness, data: "slotPaste", value: preservedPaste,
          label: t(isAgy ? "js.settings.account.agy_slot_paste_label" : "js.settings.account.slot_callback_paste_label"),
          help: t(isAgy ? "js.settings.account.agy_slot_paste_help" : "js.settings.account.slot_callback_paste_help"),
          placeholder: isAgy ? t("js.settings.account.agy_slot_paste_placeholder") : "",
          isBusy: () => slotBusy,
          onSubmit: val => changeSlot("slots/sign-in/complete", {attempt: a.attempt, input: val})
        }
      });
    }

    // Default-account login drawer; `card` marks the standalone card.
    function authDrawer(harness, a, preservedAuthPaste, label, card) {
      return h.signInDrawer(a, {
        anchor: "default",
        tag: card ? "" : label,
        title: card ? label : t("js.settings.account.drawer_reauth_title", label, modeShort(a.mode)),
        pillKey: card ? "js.settings.account.signing_in" : "js.settings.account.slot_reauth_in_progress",
        busy: harnessAuthBusy,
        onCancel: () => changeHarnessAuth("harness-auth/cancel", {harness, attempt: a.attempt}),
        notes: (card ? [] : [t("js.settings.account.default_reauth_note")])
          .concat(a.mode === "device_auth" ? [] : [t("js.settings.account.harness_auth_started")]),
        paste: {
          id: "account-harness-auth-paste-" + harness, data: "harnessAuthPaste", value: preservedAuthPaste,
          label: t("js.settings.account.harness_auth_paste_label"),
          help: t("js.settings.account.harness_auth_paste_help"),
          isBusy: () => harnessAuthBusy,
          onSubmit: val => changeHarnessAuth("harness-auth/complete", {harness, attempt: a.attempt, input: val})
        }
      });
    }

    function authAttemptOf(harness, statusSignIn) {
      if (pending(harnessAuthSignIn) && harnessAuthSignIn.harness === harness) return harnessAuthSignIn;
      return pending(statusSignIn) ? statusSignIn : null;
    }

    function harnessAuthNotice(harness, statusSignIn, activeAttempt, okLabel) {
      const lastAttempt = harnessAuthSignIn?.harness === harness ? harnessAuthSignIn : statusSignIn;
      let text = "", tone = "";
      if (lastAttempt?.state === "failed" && !activeAttempt) {
        text = h.errorText(lastAttempt.reason, "js.settings.account.slot_login_failed");
        tone = "fail";
      } else if (lastAttempt?.state === "cancelled" && !activeAttempt) {
        text = t("js.settings.account.sign_in_cancelled");
      } else if (lastAttempt?.state === "succeeded" && okLabel) {
        text = t("js.settings.account.slot_reauth_succeeded", okLabel);
        tone = "ok";
      }
      if (harnessAuthError && (!harnessAuthErrorHarness || harnessAuthErrorHarness === harness)) {
        text = harnessAuthError;
        tone = "fail";
      }
      return {text, tone};
    }

    // authItem: probed provider (agy) or null; statusSignIn: harness_auth sign_in copy.
    function renderHarnessBlock(harness, list, modes, s) {
      const {authItem, binaryItem, statusSignIn, preservedPaste, preservedAuthPaste, anySignActive} = s;
      const meta = HARNESS_META[harness] || {title: harness, monogram: harness.slice(0, 1).toUpperCase(), iconClass: "ic-codex"};
      const defaultLabel = t("js.settings.account.slot_default");
      const activeSlot = list.find(s => s.active) || list[0];
      const activeLabel = activeSlot ? (activeSlot.id === "default" ? defaultLabel : (activeSlot.label || activeSlot.id)) : "";
      const binSummaryKey = binaryCtrl && binaryItem ? binaryCtrl.summaryKey(binaryItem) : "";
      const summary = list.length && activeLabel
        ? t("js.settings.account.harness_summary", activeLabel, list.length)
        : (binSummaryKey ? t(binSummaryKey) : t("js.settings.account.slot_count", list.length));
      const block = h.providerBlock({
        rowName: "slots-" + harness,
        iconClass: meta.iconClass,
        monogram: meta.monogram,
        title: meta.title,
        subtitle: summary
      });
      block.subEl.title = t(SLOTS_DESCRIPTION_KEY[harness] || SLOTS_DESCRIPTION_KEY.codex);

      const signActive = pending(slotSignIn) && slotSignIn.harness === harness;
      const authAttempt = authAttemptOf(harness, statusSignIn);
      // The probe describes the active slot's account (default row when unknown).
      const reportedSlotID = authItem && authItem.slot_id ? authItem.slot_id : "default";
      const authRowSlotID = list.some(s => s.id === reportedSlotID) ? reportedSlotID : "default";
      const loopback = !!nav.status?.loopback_peer;
      const blocked = slotBusy || harnessAuthBusy || anySignActive;
      const binAvailable = !binaryItem || !binaryCtrl || binaryCtrl.normalize(binaryItem).isAvailable;
      // Header: binary actions only; login actions live on rows and the footer.
      if (binaryCtrl && binaryItem) binaryCtrl.renderHeaderActions(harness, binaryItem, block.acts);

      if (renameState && renameState.harness === harness &&
          (!list.some(s => s.id === renameState.slotId) ||
           (signActive && slotSignIn.reauth && slotSignIn.slot_id === renameState.slotId))) {
        renameState.form.remove();
        renameState = null;
      }
      if (modePicker && modePicker.harness === harness && (anySignActive || (modePicker.kind !== "add" &&
          !list.some(s => s.id === modePicker.slotId && (s.id === "default" || !!s.managed))))) {
        closeModePicker(false);
      }
      const pickerAt = (kind, slotId) => {
        if (!modePicker || modePicker.harness !== harness || modePicker.kind !== kind || modePicker.slotId !== slotId) return null;
        for (const b of modePicker.modeBtns) b.disabled = slotBusy || harnessAuthBusy;
        return modePicker.drawer;
      };

      const binRow = binaryCtrl && binaryItem ? binaryCtrl.renderRow(harness, binaryItem, meta) : null;
      if (binRow) block.kids.append(binRow);
      let placedSlotDrawer = false, placedAuthDrawer = false;
      for (const slot of list) {
        const isDefault = slot.id === "default";
        const isRenaming = !!(renameState && renameState.harness === harness && renameState.slotId === slot.id);
        const isReauthingSlot = !!(signActive && slotSignIn.reauth && slotSignIn.slot_id === slot.id);
        const picker = pickerAt(isDefault ? "default" : "managed", slot.id);
        const authHere = isDefault && !!authAttempt;
        const drawerOpen = !!picker || isReauthingSlot || authHere;
        const label = isDefault ? defaultLabel : (slot.label || slot.id);
        const row = el("div", "acc-row" + (slot.active ? " is-active" : "") + (drawerOpen ? " is-drawer-open" : ""));
        row.dataset.slotId = slot.id;
        const lead = el("div", "acc-lead");
        if (slot.active) {
          lead.append(h.pill(t("js.settings.account.active"), "on", "", true));
        } else {
          lead.append(h.ab(t("js.settings.account.use_account"),
            () => changeSlot("slots/switch", {harness, slot_id: slot.id}),
            {cls: "pri", disabled: slotBusy}));
        }
        const main = el("div", "acc-row-main");
        if (isRenaming) {
          main.append(renameState.form);
        } else {
          main.append(el("span", "acc-row-name", label));
        }
        const kindTag = isDefault
          ? defaultLabel
          : t(slot.managed ? "js.settings.account.slot_managed" : "js.settings.account.slot_custom");
        main.append(el("span", "acc-tag", kindTag));
        if (slot.config_dir) {
          const pathEl = el("span", "acc-row-sub", slot.config_dir);
          pathEl.title = slot.config_dir;
          main.append(pathEl);
        }

        const pri = el("div", "acc-act-primary");
        const sec = el("div", "acc-act-secondary");
        if (authItem && slot.id === authRowSlotID) {
          const pill = authPillOf(authItem);
          main.append(authItem.probing ? h.busyPill("js.settings.account.checking") : h.pill(t(pill.label), pill.tone, "", pill.tone === "ok"));
          row.dataset.harnessAuth = authItem.harness;
          if (!authAttempt) {
            sec.append(h.ab(t("js.settings.account.reverify"),
              () => changeHarnessAuth("harness-auth/reverify", {harness: authItem.harness}),
              {disabled: harnessAuthBusy || authItem.probing || !loopback}));
          }
        }
        if (isDefault || slot.managed) {
          // A probed provider's native login is refused while a named slot is active.
          const lockedOut = isDefault && !LOGIN_CARRIERS.includes(harness) && !slot.active;
          const tip = lockedOut ? t("js.settings.account.agy_default_refresh_blocked") : "";
          const rfBtn = h.ab(t("js.settings.account.slot_refresh_login"), () => {
            if (modes.length > 1) {
              openModePicker(harness, isDefault ? "default" : "managed", slot.id, modes, label);
            } else if (isDefault) {
              changeHarnessAuth("harness-auth/start", LOGIN_CARRIERS.includes(harness) ? {harness, mode: modes[0] || "browser"} : {harness});
            } else {
              cancelSlotRename(harness, slot.id);
              changeSlot("slots/sign-in/start", {harness, slot_id: slot.id, mode: modes[0] || "browser", reauth: true});
            }
          }, {cls: drawerOpen ? "is-selected" : "", title: tip, disabled: blocked || !loopback || lockedOut});
          rfBtn.dataset.slotRefresh = slot.id;
          if (tip) pri.title = tip; // disabled buttons ignore pointer events
          pri.append(rfBtn);
        }
        if (!isDefault) {
          if (!isRenaming) {
            const rnBtn = h.ab(t("js.settings.account.slot_rename"), () => openRename(harness, slot), {disabled: slotBusy || isReauthingSlot});
            rnBtn.dataset.slotRename = slot.id;
            sec.append(rnBtn);
          }
          const rmBtn = h.holdBar(t("js.settings.account.remove_btn"), t("js.settings.account.slot_remove", label),
            () => changeSlot("slots/remove", {harness, slot_id: slot.id, delete_dir: !!slot.managed}),
            {disabled: slotBusy || isReauthingSlot});
          rmBtn.dataset.slotRemove = slot.id;
          sec.append(rmBtn);
        }
        row.append(lead, main, append(el("div", "acc-row-act acc-act-cols"), pri, sec));
        block.kids.append(row);

        if (picker) block.kids.append(picker);
        if (authHere) {
          block.kids.append(authDrawer(harness, authAttempt, preservedAuthPaste, label, false));
          placedAuthDrawer = true;
        }
        if (isReauthingSlot) {
          block.kids.append(slotDrawer(harness, list, preservedPaste));
          placedSlotDrawer = true;
        }
      }

      if (binAvailable || list.length > 0) {
        const footer = el("div", "acc-add-footer");
        footer.dataset.slotFooter = harness;
        const newOpen = !!(modePicker && modePicker.harness === harness && modePicker.kind === "add") || (signActive && !slotSignIn.reauth);
        const addNew = button("acc-add-btn primary-subtle" + (newOpen ? " is-open" : ""), t("js.settings.account.slot_add_account"), () => {
          if (modes.length > 1) openModePicker(harness, "add", "", modes, "");
          else changeSlot("slots/sign-in/start", {harness, mode: modes[0] || "browser"});
        });
        addNew.dataset.slotAddNew = harness;
        addNew.disabled = blocked || !loopback;
        footer.append(addNew);
        // Antigravity slots are created by signing in; no importable folder.
        if (harness !== "agy") {
          const open = !!(slotAddForm && slotAddForm.harness === harness);
          const addDir = button("acc-add-btn secondary-subtle" + (open ? " is-open" : ""), t("js.settings.account.slot_add_existing"),
            () => toggleSlotAddEditor(harness));
          addDir.dataset.slotAddExisting = harness;
          addDir.disabled = blocked;
          footer.append(addDir);
        }
        block.kids.append(footer);
      }
      const newPicker = pickerAt("add", "");
      if (newPicker) block.kids.append(newPicker);
      if (signActive && !placedSlotDrawer) block.kids.append(slotDrawer(harness, list, preservedPaste));
      if (authAttempt && !placedAuthDrawer) block.kids.append(authDrawer(harness, authAttempt, preservedAuthPaste, defaultLabel, false));
      if (slotAddForm && slotAddForm.harness === harness) block.kids.append(slotAddForm.form);

      const an = harnessAuthNotice(harness, statusSignIn, authAttempt, defaultLabel);
      let slotNotice = an.text, slotTone = an.tone;
      if (slotSignIn?.harness === harness && slotSignIn.state === "failed" && !pending(slotSignIn)) {
        slotNotice = h.errorText(slotSignIn.reason, "js.settings.account.slot_login_failed");
        slotTone = "fail";
      } else if (slotSignIn?.harness === harness && slotSignIn.state === "cancelled") {
        slotNotice = t("js.settings.account.sign_in_cancelled");
        slotTone = "";
      } else if (slotSignIn?.harness === harness && slotSignIn.reauth && slotSignIn.state === "succeeded") {
        const targetLabel = list.find(s => s.id === slotSignIn.slot_id)?.label || slotSignIn.label || slotSignIn.slot_id;
        slotNotice = t("js.settings.account.slot_reauth_succeeded", targetLabel);
        slotTone = "ok";
      }
      if (slotError && (!slotErrorHarness || slotErrorHarness === harness)) {
        slotNotice = slotError;
        slotTone = "fail";
      }
      h.setNotice(block.noticeSlot, slotNotice, slotTone);
      return block.root;
    }

    // Card for a probed provider whose harness has no slot list.
    function renderSingleAuthBlock(item, preservedAuthPaste) {
      const harness = item.harness;
      const activeAttempt = authAttemptOf(harness, item.sign_in);
      const pill = authPillOf(item);
      const block = h.providerBlock({
        rowName: "harness-auth-" + harness,
        iconClass: "ic-agy",
        monogram: (item.label || harness || "A").slice(0, 1).toUpperCase(),
        title: item.label || harness,
        tag: t("js.settings.account.single_slot_tag"),
        subtitle: t(pill.label)
      });
      block.root.classList.toggle("account-configured", !!item.probed && !item.auth_required && !item.status && !activeAttempt);

      if (!activeAttempt) {
        if (item.auth_required || !item.probed || item.status) {
          block.acts.append(h.ab(t(item.auth_required ? "js.settings.account.sign_in_again" : "js.settings.account.sign_in"),
            () => changeHarnessAuth("harness-auth/start", {harness}),
            {cls: "pri", icon: "l-external-link", disabled: harnessAuthBusy || pending(harnessAuthSignIn) || pending(slotSignIn) || !nav.status?.loopback_peer}));
        }
        block.acts.append(h.ab(t("js.settings.account.reverify"),
          () => changeHarnessAuth("harness-auth/reverify", {harness}),
          {disabled: harnessAuthBusy || item.probing || !nav.status?.loopback_peer}));
      }

      const row = el("div", "acc-row");
      const lead = append(el("div", "acc-lead"), h.pill(t("js.settings.account.single_tag"), "on"));
      const statePill = item.probing ? h.busyPill("js.settings.account.checking") : h.pill(t(pill.label), pill.tone, "", pill.tone === "ok");
      const main = append(el("div", "acc-row-main"),
        el("span", "acc-row-name", item.label || harness),
        statePill,
        el("span", "acc-row-sub", t("js.settings.account.agy_auth_description")));
      row.append(lead, main);
      block.kids.append(row);

      if (activeAttempt) block.kids.append(authDrawer(harness, activeAttempt, preservedAuthPaste, item.label || harness, true));
      const an = harnessAuthNotice(harness, item.sign_in, activeAttempt, "");
      h.setNotice(block.noticeSlot, an.text, an.tone);
      return block.root;
    }

    function render() {
      const slotsMap = nav.status?.slots;
      const modesMap = nav.status?.slot_login_modes || {};
      const allAuths = Array.isArray(nav.status?.harness_auth) ? nav.status.harness_auth.filter(Boolean) : [];
      const binaryFor = harness => allAuths.find(item => item.harness === harness && hasBinaryItem(item)) || null;
      const authFor = harness => allAuths.find(item => item.harness === harness && hasHarnessAuth(item)) || null;
      const signInFor = harness => allAuths.find(item => item.harness === harness && item.sign_in && item.sign_in.state &&
        item.sign_in.state !== "idle")?.sign_in || null;
      const harnesses = HARNESS_ORDER.filter(harness => {
        if (binaryFor(harness)) return true;
        if (!slotsMap || typeof slotsMap !== "object" || !Object.hasOwn(slotsMap, harness)) return false;
        if (harness !== "agy") return true;
        const list = Array.isArray(slotsMap[harness]) ? slotsMap[harness] : [];
        return !!authFor(harness) || list.some(slot => slot && slot.id !== "default");
      });
      const standalone = allAuths.filter(item => hasHarnessAuth(item) && !harnesses.includes(item.harness));
      const anyVisible = harnesses.length > 0 || standalone.length > 0;
      group.root.hidden = !anyVisible && !policyNode;
      if (!anyVisible && !policyNode) {
        closeModePicker(false);
        group.body.replaceChildren();
        return;
      }
      if (modePicker && !harnesses.includes(modePicker.harness)) closeModePicker(false);

      const savedFocus = h.captureFocus(group.body);
      const existingPaste = group.body.querySelector("[data-slot-paste]");
      const preservedPaste = existingPaste && (existingPaste.dataset.attempt || "") === (slotSignIn?.attempt || "") ? existingPaste.value : "";
      const existingAuthPaste = group.body.querySelector("[data-harness-auth-paste]");
      const preservedAuthPaste = existingAuthPaste && (existingAuthPaste.dataset.attempt || "") === (harnessAuthSignIn?.attempt || "") ? existingAuthPaste.value : "";
      // Both managers are single-flight: any pending attempt disables every trigger.
      const anySignActive = pending(slotSignIn) || pending(harnessAuthSignIn) || allAuths.some(item => pending(item.sign_in));

      const nodes = policyNode ? [policyNode] : [];
      for (const harness of harnesses) {
        const list = slotsMap && Array.isArray(slotsMap[harness]) ? slotsMap[harness] : [];
        const modes = Array.isArray(modesMap[harness]) && modesMap[harness].length ? modesMap[harness] : ["browser"];
        nodes.push(renderHarnessBlock(harness, list, modes, {
          authItem: authFor(harness), binaryItem: binaryFor(harness), statusSignIn: signInFor(harness),
          preservedPaste, preservedAuthPaste, anySignActive
        }));
      }
      for (const item of standalone) {
        nodes.push(renderSingleAuthBlock(item, preservedAuthPaste));
      }
      group.body.replaceChildren(...nodes);
      h.restoreFocus(group.body, savedFocus);
      if (binaryCtrl) binaryCtrl.applyPendingFocus(group.body);
    }

    function applyStatus(before, result) {
      const prevSlot = slotSignIn;
      const prevAuth = harnessAuthSignIn;
      if (!slotBusy && result.slot_sign_in && JSON.stringify(slotSignIn) !== JSON.stringify(result.slot_sign_in)) {
        slotSignIn = result.slot_sign_in;
      }
      if (pending(slotSignIn)) scheduleSlotPoll();
      // Adopt a default-login attempt started elsewhere (reload, another tab).
      const activeHarnessAuth = Array.isArray(result.harness_auth)
        ? result.harness_auth.find(item => pending(item?.sign_in))?.sign_in ||
          result.harness_auth.find(item => item?.sign_in && item.sign_in.state && item.sign_in.state !== "idle")?.sign_in
        : null;
      const nextHarnessAuth = activeHarnessAuth || {state: "idle"};
      if (!harnessAuthBusy && JSON.stringify(harnessAuthSignIn) !== JSON.stringify(nextHarnessAuth)) {
        harnessAuthSignIn = nextHarnessAuth;
      }
      if (pending(harnessAuthSignIn)) scheduleHarnessAuthPoll();
      if (prevSlot !== slotSignIn || prevAuth !== harnessAuthSignIn || before?.loopback_peer !== result.loopback_peer ||
          JSON.stringify(before?.slots) !== JSON.stringify(result.slots) ||
          JSON.stringify(before?.harness_auth) !== JSON.stringify(result.harness_auth)) {
        render();
      }
    }

    return {
      element: group.root,
      render,
      applyStatus,
      closeEditors() {
        closeSlotAddEditor();
        closeModePicker(false);
        cancelRename(false);
        if (binaryCtrl) binaryCtrl.closeEditors();
        render();
      },
      destroy() {
        closeModePicker(false);
        if (binaryCtrl) binaryCtrl.destroy();
        if (slotPollTimer) { window.clearTimeout(slotPollTimer); slotPollTimer = null; }
        if (harnessAuthPollTimer) { window.clearTimeout(harnessAuthPollTimer); harnessAuthPollTimer = null; }
      }
    };
  }

  window.WsSettingsAccountHarness = {create};
}());
