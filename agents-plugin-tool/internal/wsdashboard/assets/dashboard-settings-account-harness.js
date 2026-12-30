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

    const state = {
      slotSignIn: null, slotPollTimer: null, slotBusy: false, slotError: "", slotErrorHarness: "",
      slotAddForm: null, installer: null,
      modePicker: null, // {harness, kind: "add" | "default" | "managed", slotId, drawer, modeBtns, onWinKeyDown}
      renameState: null,
      harnessAuthSignIn: null, harnessAuthPollTimer: null, harnessAuthBusy: false,
      harnessAuthError: "", harnessAuthErrorHarness: ""
    };
    let renderer = null;
    const render = () => renderer.render();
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

    let disposed = false, accountVisible = false, installerLocal = false;

    // The installer patches its own controls. Keep progress and log updates
    // out of the picker and slot editors, including during a sign-in poll.
    function providerRows(items) {
      return JSON.stringify(items, function (key, value) {
        // An installed CLI may gain its first result button on another tab.
        if (key === "install_attempt") {
          return installerLocal && this.install?.can_run === true && this.available ? value?.state : undefined;
        }
        return value;
      });
    }

    function mergeProviders(providers) {
      if (disposed || !nav.status) return false;
      const changed = providerRows(nav.status.harness_auth) !== providerRows(providers);
      nav.status.harness_auth = providers;
      return changed;
    }

    function syncInstaller(providers) {
      if (disposed) return;
      const local = nav.status?.loopback_peer === true;
      if (state.installer && installerLocal !== local) {
        state.installer.destroy();
        state.installer = null;
      }
      if (!state.installer && window.WsHarnessInstall && providers.some(item => item?.install)) {
        installerLocal = local;
        state.installer = window.WsHarnessInstall.create({
          t, local, seen: () => accountVisible && group.root.isConnected,
          onSignIn: startDefaultLogin,
          onProviders(items) {
            if (!mergeProviders(items)) return;
            invalidateChoices();
            render();
          }
        });
      }
      state.installer?.sync(providers.filter(Boolean));
    }

    function startDefaultLogin(harness) {
      if (disposed || !nav.status?.loopback_peer) return;
      const slot = nav.status.slots?.[harness]?.find(item => item.id === "default");
      const modes = nav.status.slot_login_modes?.[harness] || [];
      const carrier = LOGIN_CARRIERS.includes(harness);
      const blocked = state.slotBusy || state.harnessAuthBusy || pending(state.slotSignIn) ||
        pending(state.harnessAuthSignIn) || nav.status.harness_auth?.some(item => pending(item.sign_in));
      if (blocked || (!carrier && slot && !slot.active)) {
        state.harnessAuthErrorHarness = harness;
        state.harnessAuthError = h.errorText(blocked ? "sign_in_in_progress" : "harness_auth_slot_active");
        render();
      } else if (slot && modes.length > 1) {
        openModePicker(harness, "default", slot.id, modes, t("js.settings.account.slot_default"));
      } else {
        changeHarnessAuth("harness-auth/start", carrier ? {harness, mode: modes[0] || "browser"} : {harness});
      }
    }

    function scheduleSlotPoll() {
      if (state.slotPollTimer || !pending(state.slotSignIn)) return;
      state.slotPollTimer = window.setTimeout(pollSlotSignIn, 900);
    }

    async function pollSlotSignIn() {
      state.slotPollTimer = null;
      if (!pending(state.slotSignIn)) return;
      try {
        const before = state.slotSignIn;
        const result = await accountRequest("slots/sign-in/status");
        if (before !== state.slotSignIn) return;
        if (JSON.stringify(result) === JSON.stringify(before) && !state.slotError) return;
        state.slotSignIn = result;
        state.slotError = "";
        state.slotErrorHarness = "";
        render();
        if (result.state === "succeeded") {
          invalidateChoices();
          await refreshStatus();
        }
      } catch (_) {
        if (!state.slotError) {
          state.slotError = t("js.settings.account.progress_failed");
          render();
        }
      } finally {
        scheduleSlotPoll();
      }
    }

    async function changeSlot(path, body) {
      if (state.slotBusy) return;
      state.slotBusy = true;
      state.slotError = "";
      state.slotErrorHarness = body?.harness || "";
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
          state.slotSignIn = result;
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
        state.slotError = h.errorText(error.code);
        state.slotErrorHarness = body?.harness || state.slotSignIn?.harness || "";
      } finally {
        state.slotBusy = false;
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
      if (!state.modePicker) return;
      const {harness, kind, slotId, drawer, onWinKeyDown} = state.modePicker;
      window.removeEventListener("keydown", onWinKeyDown, true);
      drawer.remove();
      state.modePicker = null;
      if (restoreToBtn) {
        render();
        const sel = kind === "add" ? '[data-slot-add-new="' + harness + '"]' : '[data-slot-refresh="' + slotId + '"]';
        const btn = group.body.querySelector('[data-account-row="slots-' + harness + '"] ' + sel);
        if (btn) btn.focus({preventScroll: true});
      }
    }

    function cancelSlotRename(harness, slotId) {
      if (state.renameState && state.renameState.harness === harness && state.renameState.slotId === slotId) {
        state.renameState.form.remove();
        state.renameState = null;
      }
    }

    // Login-mode picker beneath its trigger: slot row, Default row, or add footer.
    function openModePicker(harness, kind, slotId, modes, label) {
      if (state.slotBusy || state.harnessAuthBusy) return;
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
        if (event.key !== "Escape" || !state.modePicker) return;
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
        }, {cls: isPreferred ? "solid" : "pri", disabled: state.slotBusy || state.harnessAuthBusy});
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
      state.modePicker = {harness, kind, slotId, drawer, modeBtns, onWinKeyDown};
      render();
      (preferredBtn || modeBtns[0] || cancelBtn).focus({preventScroll: true});
    }

    function closeSlotAddEditor() {
      if (!state.slotAddForm) return;
      state.slotAddForm.form.remove();
      state.slotAddForm = null;
    }

    function toggleSlotAddEditor(harness) {
      if (state.slotAddForm && state.slotAddForm.harness === harness) {
        closeSlotAddEditor();
        render();
        return;
      }
      if (state.slotBusy) return;
      closeSlotAddEditor();
      closeModePicker(false);
      state.slotError = "";
      state.slotErrorHarness = "";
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
        if (!dir || state.slotBusy) return;
        changeSlot("slots/add", {harness, label: labelInp.value.trim(), config_dir: dir});
      });
      state.slotAddForm = {harness, form, labelInp, dirInp};
      render();
      labelInp.focus();
    }

    function cancelRename(restoreToBtn) {
      if (!state.renameState) return;
      const {harness, slotId, form} = state.renameState;
      form.remove();
      state.renameState = null;
      render();
      if (restoreToBtn) {
        const btn = group.body.querySelector('[data-account-row="slots-' + harness + '"] [data-slot-rename="' + slotId + '"]');
        if (btn) btn.focus({preventScroll: true});
      }
    }

    function openRename(harness, slot) {
      if (state.slotBusy || !slot || slot.id === "default") return;
      if (pending(state.slotSignIn) && state.slotSignIn.harness === harness && state.slotSignIn.reauth && state.slotSignIn.slot_id === slot.id) return;
      if (state.renameState) {
        state.renameState.form.remove();
        state.renameState = null;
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

      const editState = {harness, slotId: slot.id, form, input, saveBtn, cancelBtn, errEl, busy: false};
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
        if (editState.busy) return;
        const trimmed = input.value.trim();
        if (!trimmed) return showErr(t("js.settings.account.slot_label_required"));
        if (Array.from(trimmed).length > 80) return showErr(t("js.settings.account.slot_label_too_long"));
        editState.busy = true;
        input.disabled = saveBtn.disabled = cancelBtn.disabled = true;
        errEl.hidden = true;
        try {
          const updated = await accountRequest("slots/rename", {harness, slot_id: slot.id, label: trimmed});
          const list = nav.status?.slots?.[harness];
          if (Array.isArray(list)) {
            const target = list.find(item => item.id === slot.id);
            if (target) target.label = updated?.label || trimmed;
          }
          if (state.renameState === editState) {
            form.remove();
            state.renameState = null;
          }
          await refreshStatus();
          render();
          const btn = group.body.querySelector('[data-account-row="slots-' + harness + '"] [data-slot-rename="' + slot.id + '"]');
          if (btn) btn.focus({preventScroll: true});
        } catch (error) {
          editState.busy = false;
          if (state.renameState === editState) {
            input.disabled = saveBtn.disabled = cancelBtn.disabled = false;
            showErr(h.errorText(error.code));
          }
        }
      });

      state.renameState = editState;
      render();
      input.focus();
      if (typeof input.select === "function") input.select();
    }

    function scheduleHarnessAuthPoll() {
      if (disposed || state.harnessAuthPollTimer || !pending(state.harnessAuthSignIn)) return;
      state.harnessAuthPollTimer = window.setTimeout(pollHarnessAuth, 900);
    }

    async function pollHarnessAuth() {
      state.harnessAuthPollTimer = null;
      if (!pending(state.harnessAuthSignIn)) return;
      try {
        const before = state.harnessAuthSignIn;
        const result = await accountRequest("harness-auth/status");
        if (disposed || before !== state.harnessAuthSignIn) return;
        const nextSignIn = result?.sign_in || null;
        let rowsChanged = false;
        if (Array.isArray(result?.providers) && nav.status) {
          syncInstaller(result.providers);
          rowsChanged = mergeProviders(result.providers);
        }
        if (!rowsChanged && JSON.stringify(nextSignIn) === JSON.stringify(before) && !state.harnessAuthError) return;
        state.harnessAuthSignIn = nextSignIn;
        state.harnessAuthError = "";
        render();
        if (nextSignIn?.state === "succeeded") {
          invalidateChoices();
          await refreshStatus();
        }
      } catch (_) {
        if (!state.harnessAuthError) {
          state.harnessAuthError = t("js.settings.account.progress_failed");
          state.harnessAuthErrorHarness = state.harnessAuthSignIn?.harness || "";
          render();
        }
      } finally {
        scheduleHarnessAuthPoll();
      }
    }

    async function changeHarnessAuth(path, body) {
      if (state.harnessAuthBusy) return;
      state.harnessAuthBusy = true;
      state.harnessAuthError = "";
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
          state.harnessAuthSignIn = result;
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
        state.harnessAuthError = h.errorText(error.code);
        state.harnessAuthErrorHarness = body?.harness || "";
      } finally {
        state.harnessAuthBusy = false;
        render();
      }
    }

    const modeShort = mode => t(MODE_SHORT_KEY[mode] || MODE_SHORT_KEY.browser);

    function slotDrawer(harness, list, preservedPaste) {
      const a = state.slotSignIn;
      const target = a.reauth ? (list.find(s => s.id === a.slot_id)?.label || a.label || a.slot_id) : "";
      const isAgy = harness === "agy";
      return h.signInDrawer(a, {
        anchor: a.reauth ? a.slot_id : "new",
        tag: a.reauth ? target : t("js.settings.account.new_managed_slot_tag"),
        title: a.reauth
          ? t("js.settings.account.drawer_reauth_title", target, modeShort(a.mode))
          : t("js.settings.account.drawer_new_title", titleOf(harness), modeShort(a.mode)),
        pillKey: a.reauth ? "js.settings.account.slot_reauth_in_progress" : "js.settings.account.signing_in",
        busy: state.slotBusy,
        onCancel: () => changeSlot("slots/sign-in/cancel", {attempt: a.attempt}),
        notes: a.reauth
          ? [t("js.settings.account.slot_reauth_started", target), t("js.settings.account.slot_reauth_running_note")]
          : [t("js.settings.account.slot_login_started")],
        paste: {
          id: "account-slot-paste-" + harness, data: "slotPaste", value: preservedPaste,
          label: t(isAgy ? "js.settings.account.agy_slot_paste_label" : "js.settings.account.slot_callback_paste_label"),
          help: t(isAgy ? "js.settings.account.agy_slot_paste_help" : "js.settings.account.slot_callback_paste_help"),
          placeholder: isAgy ? t("js.settings.account.agy_slot_paste_placeholder") : "",
          isBusy: () => state.slotBusy,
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
        busy: state.harnessAuthBusy,
        onCancel: () => changeHarnessAuth("harness-auth/cancel", {harness, attempt: a.attempt}),
        notes: (card ? [] : [t("js.settings.account.default_reauth_note")])
          .concat(a.mode === "device_auth" ? [] : [t("js.settings.account.harness_auth_started")]),
        paste: {
          id: "account-harness-auth-paste-" + harness, data: "harnessAuthPaste", value: preservedAuthPaste,
          label: t("js.settings.account.harness_auth_paste_label"),
          help: t("js.settings.account.harness_auth_paste_help"),
          isBusy: () => state.harnessAuthBusy,
          onSubmit: val => changeHarnessAuth("harness-auth/complete", {harness, attempt: a.attempt, input: val})
        }
      });
    }

    function authAttemptOf(harness, statusSignIn) {
      if (pending(state.harnessAuthSignIn) && state.harnessAuthSignIn.harness === harness) return state.harnessAuthSignIn;
      return pending(statusSignIn) ? statusSignIn : null;
    }

    function harnessAuthNotice(harness, statusSignIn, activeAttempt, okLabel) {
      const lastAttempt = state.harnessAuthSignIn?.harness === harness ? state.harnessAuthSignIn : statusSignIn;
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
      if (state.harnessAuthError && (!state.harnessAuthErrorHarness || state.harnessAuthErrorHarness === harness)) {
        text = state.harnessAuthError;
        tone = "fail";
      }
      return {text, tone};
    }

    renderer = window.WsSettingsAccountHarnessRender.create({
      HARNESS_ORDER, HARNESS_META, SLOTS_DESCRIPTION_KEY, LOGIN_CARRIERS, authPillOf,
      el, append, button, t, h, nav, pending, group, state, binaryCtrl,
      hasBinaryItem, hasHarnessAuth, changeSlot, closeModePicker, cancelSlotRename,
      openModePicker, toggleSlotAddEditor, openRename, changeHarnessAuth, startDefaultLogin,
      slotDrawer, authDrawer, authAttemptOf, harnessAuthNotice
    });

    function applyStatus(before, result) {
      if (disposed) return;
      syncInstaller(Array.isArray(result.harness_auth) ? result.harness_auth : []);
      const prevSlot = state.slotSignIn;
      const prevAuth = state.harnessAuthSignIn;
      if (!state.slotBusy && result.slot_sign_in && JSON.stringify(state.slotSignIn) !== JSON.stringify(result.slot_sign_in)) {
        state.slotSignIn = result.slot_sign_in;
      }
      if (pending(state.slotSignIn)) scheduleSlotPoll();
      // Adopt a default-login attempt started elsewhere (reload, another tab).
      const activeHarnessAuth = Array.isArray(result.harness_auth)
        ? result.harness_auth.find(item => pending(item?.sign_in))?.sign_in ||
          result.harness_auth.find(item => item?.sign_in && item.sign_in.state && item.sign_in.state !== "idle")?.sign_in
        : null;
      const nextHarnessAuth = activeHarnessAuth || {state: "idle"};
      if (!state.harnessAuthBusy && JSON.stringify(state.harnessAuthSignIn) !== JSON.stringify(nextHarnessAuth)) {
        state.harnessAuthSignIn = nextHarnessAuth;
      }
      if (pending(state.harnessAuthSignIn)) scheduleHarnessAuthPoll();
      if (prevSlot !== state.slotSignIn || prevAuth !== state.harnessAuthSignIn || before?.loopback_peer !== result.loopback_peer ||
          JSON.stringify(before?.slots) !== JSON.stringify(result.slots) ||
          providerRows(before?.harness_auth) !== providerRows(result.harness_auth)) {
        render();
      }
    }

    return {
      element: group.root,
      render,
      applyStatus,
      visibility(visible) {
        accountVisible = visible;
        state.installer?.visibility();
      },
      closeEditors() {
        closeSlotAddEditor();
        closeModePicker(false);
        cancelRename(false);
        if (binaryCtrl) binaryCtrl.closeEditors();
        render();
      },
      destroy() {
        disposed = true;
        state.installer?.destroy();
        state.installer = null;
        closeModePicker(false);
        if (binaryCtrl) binaryCtrl.destroy();
        if (state.slotPollTimer) { window.clearTimeout(state.slotPollTimer); state.slotPollTimer = null; }
        if (state.harnessAuthPollTimer) { window.clearTimeout(state.harnessAuthPollTimer); state.harnessAuthPollTimer = null; }
      }
    };
  }

  window.WsSettingsAccountHarness = {create};
}());
