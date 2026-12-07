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
  const REAUTH_MODE_KEY = "ws.account.codexReauthMode";
  const MODE_LABEL_KEY = {
    browser: "js.settings.account.slot_sign_in_browser",
    device_auth: "js.settings.account.slot_sign_in_device"
  };

  // Default (Keychain) login state of a harness_auth provider: label key, tone.
  function authPillOf(item) {
    if (item.auth_required) return {label: "js.settings.account.reauth_required", tone: "fail"};
    if (item.probed && !item.status) return {label: "js.settings.account.signed_in", tone: "ok"};
    return {label: "js.settings.account.status_unknown", tone: "unset"};
  }

  function orderedHarnesses(slotsMap) {
    if (!slotsMap || typeof slotsMap !== "object") return [];
    return HARNESS_ORDER.filter(name => Object.hasOwn(slotsMap, name));
  }

  function create(ctx) {
    const {el, append, svgIcon, t, h, nav, accountRequest, pending, refreshStatus} = ctx;
    const group = h.groupCard("1", t("js.settings.account.group_harness_title"), t("js.settings.account.group_harness_subtitle"));
    group.root.dataset.accountGroup = "harness";
    group.root.hidden = true;

    let slotSignIn = null, slotPollTimer = null, slotBusy = false, slotError = "", slotErrorHarness = "";
    let slotAddForm = null;
    let reauthPicker = null; // {harness, slotId, drawer, modeBtns, cancelBtn}
    let renameState = null; // {harness, slotId, form, input, saveBtn, cancelBtn, errEl, busy}
    let harnessAuthSignIn = null, harnessAuthPollTimer = null, harnessAuthBusy = false, harnessAuthError = "";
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
    const hasHarnessAuth = item => !!(item && (
      item.probed || item.probing || item.auth_required || item.status || pending(item.sign_in) ||
      (item.available && (item.single_slot || item.harness === "agy" || !hasBinaryItem(item)))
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
      if (path === "slots/sign-in/start") closeReauthPicker(false);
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
        slotErrorHarness = body?.harness || "";
      } finally {
        slotBusy = false;
        if (mutatedChoices) invalidateChoices();
        if (shouldRefresh) await refreshStatus();
        render();
      }
    }

    function readPreferredReauthMode(modes) {
      try {
        const saved = window.localStorage?.getItem(REAUTH_MODE_KEY);
        if (saved && modes.includes(saved)) return saved;
      } catch (_) {}
      return modes.includes("browser") ? "browser" : modes[0];
    }

    function savePreferredReauthMode(mode) {
      try { window.localStorage?.setItem(REAUTH_MODE_KEY, mode); } catch (_) {}
    }

    function closeReauthPicker(restoreToBtn) {
      if (!reauthPicker) return;
      const {harness, slotId, drawer, onWinKeyDown} = reauthPicker;
      if (onWinKeyDown) window.removeEventListener("keydown", onWinKeyDown, true);
      drawer.remove();
      reauthPicker = null;
      if (restoreToBtn) {
        render();
        const btn = group.body.querySelector('[data-account-row="slots-' + harness + '"] [data-slot-refresh="' + slotId + '"]');
        if (btn) btn.focus({preventScroll: true});
      }
    }

    function cancelSlotRename(harness, slotId) {
      if (renameState && renameState.harness === harness && renameState.slotId === slotId) {
        renameState.form.remove();
        renameState = null;
      }
    }

    function openReauthPicker(harness, slot, modes) {
      if (slotBusy || !slot || slot.id === "default" || !slot.managed) return;
      closeReauthPicker(false);
      const label = slot.label || slot.id;
      const preferred = readPreferredReauthMode(modes);
      const drawer = el("div", "acc-drawer");
      drawer.dataset.slotReauthPicker = slot.id;
      drawer.tabIndex = -1;
      const onKeyDown = event => {
        if (event.key === "Escape") {
          event.preventDefault();
          event.stopPropagation();
          closeReauthPicker(true);
        }
      };
      const onWinKeyDown = event => {
        if (event.key !== "Escape" || !reauthPicker) return;
        const active = document.activeElement;
        if (drawer.contains(event.target) || (active && drawer.contains(active))) {
          event.preventDefault();
          event.stopPropagation();
          closeReauthPicker(true);
        }
      };
      drawer.addEventListener("keydown", onKeyDown);
      window.addEventListener("keydown", onWinKeyDown, true);

      let preferredBtn = null;
      const modeBtns = modes.map(mode => {
        const isPreferred = mode === preferred;
        const btn = h.ab(
          MODE_LABEL_KEY[mode] ? t(MODE_LABEL_KEY[mode]) : mode,
          () => {
            savePreferredReauthMode(mode);
            closeReauthPicker(false);
            cancelSlotRename(harness, slot.id);
            changeSlot("slots/sign-in/start", {harness, slot_id: slot.id, mode, reauth: true});
          },
          {cls: isPreferred ? "solid" : "pri", disabled: slotBusy}
        );
        btn.id = "account-slot-reauth-" + harness + "-" + slot.id + "-" + mode;
        btn.dataset.reauthMode = mode;
        if (isPreferred) {
          btn.dataset.preferred = "1";
          preferredBtn = btn;
        }
        btn.addEventListener("keydown", onKeyDown);
        return btn;
      });

      const cancelBtn = h.ab(t("js.settings.account.cancel"), () => closeReauthPicker(true));
      cancelBtn.id = "account-slot-reauth-cancel-" + harness + "-" + slot.id;
      cancelBtn.addEventListener("keydown", onKeyDown);

      drawer.append(
        append(el("div", "acc-dr-t"), el("span", "", t("js.settings.account.slot_reauth_picker_title", label))),
        h.message(t("js.settings.account.slot_reauth_picker_help")),
        append(el("div", "acc-dr-foot"), cancelBtn, ...modeBtns)
      );
      reauthPicker = {harness, slotId: slot.id, drawer, modeBtns, cancelBtn, onWinKeyDown};
      render();
      (preferredBtn || modeBtns[0] || cancelBtn).focus({preventScroll: true});
    }

    function closeSlotAddEditor() {
      if (!slotAddForm) return;
      slotAddForm.form.remove();
      slotAddForm = null;
    }

    function showSlotAddEditor(harness) {
      if (slotBusy) return;
      closeSlotAddEditor();
      closeReauthPicker(false);
      slotError = "";
      slotErrorHarness = "";
      const form = el("form", "acc-drawer");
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
        append(el("div", "acc-dr-t"), el("span", "", t("js.settings.account.slot_add_existing"))),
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
        if (!trimmed) {
          errEl.textContent = t("js.settings.account.slot_label_required");
          errEl.hidden = false;
          input.setAttribute("aria-invalid", "true");
          input.focus();
          return;
        }
        if (Array.from(trimmed).length > 80) {
          errEl.textContent = t("js.settings.account.slot_label_too_long");
          errEl.hidden = false;
          input.setAttribute("aria-invalid", "true");
          input.focus();
          return;
        }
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
            errEl.textContent = h.errorText(error.code);
            errEl.hidden = false;
            input.setAttribute("aria-invalid", "true");
            input.focus();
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
      render();
      try {
        const result = await accountRequest(path, body);
        if (path === "harness-auth/reverify") {
          invalidateChoices();
          await refreshStatus();
        } else if (result) {
          harnessAuthSignIn = result;
          scheduleHarnessAuthPoll();
        }
      } catch (error) {
        harnessAuthError = h.errorText(error.code);
      } finally {
        harnessAuthBusy = false;
        render();
      }
    }

    function buildLinkCopyRow(url, labelText) {
      const inp = el("input", "inp mono acc-inp");
      inp.readOnly = true;
      inp.value = url;
      inp.addEventListener("focus", () => { if (typeof inp.select === "function") inp.select(); });
      const copyBtn = h.ab(t("js.settings.account.copy_link"), () => h.copyText(url, copyBtn), {cls: "pri"});
      const openLink = el("a", "acc-ab", t("js.settings.account.open_link"));
      openLink.href = url;
      openLink.target = "_blank";
      openLink.rel = "noopener noreferrer";
      openLink.append(svgIcon("l-external-link"));
      return append(el("div", "account-field"), el("label", "", labelText),
        append(el("div", "account-copy-row"), inp, copyBtn, openLink));
    }

    function renderSlotDrawer(harness, list, preservedPaste) {
      const drawer = el("div", "acc-drawer account-signin-drawer");
      if (slotSignIn.reauth) {
        const targetLabel = list.find(s => s.id === slotSignIn.slot_id)?.label || slotSignIn.label || slotSignIn.slot_id;
        drawer.append(
          h.message(t("js.settings.account.slot_reauth_started", targetLabel)),
          h.message(t("js.settings.account.slot_reauth_running_note"))
        );
      } else {
        drawer.append(h.message(t("js.settings.account.slot_login_started")));
      }
      if (slotSignIn.mode === "device_auth") {
        if (slotSignIn.verify_url) {
          drawer.append(buildLinkCopyRow(slotSignIn.verify_url, t("js.settings.account.slot_device_url_label")));
        }
        if (slotSignIn.user_code) {
          const copyCode = h.ab(t("js.settings.account.copy_code"), () => h.copyText(slotSignIn.user_code, copyCode), {cls: "pri"});
          const codeBox = append(el("div", "account-copy-row"),
            el("span", "account-device-code", slotSignIn.user_code), copyCode);
          drawer.append(append(el("div", "account-field"),
            el("label", "", t("js.settings.account.slot_device_code_label")),
            codeBox, h.message(t("js.settings.account.slot_device_help"))));
        }
      } else {
        if (slotSignIn.authorize_url) {
          drawer.append(buildLinkCopyRow(slotSignIn.authorize_url, t("js.settings.account.signin_url_label")));
        }
        if (slotSignIn.callback_ready || slotSignIn.stdin_ready || slotSignIn.authorize_url) {
          const cbForm = el("form", "account-form");
          cbForm.autocomplete = "off";
          const cbInp = el("input", "inp mono acc-inp");
          cbInp.id = "account-slot-paste-" + harness;
          cbInp.dataset.slotPaste = "1";
          cbInp.dataset.attempt = slotSignIn.attempt || "";
          cbInp.spellcheck = false;
          cbInp.autocomplete = "off";
          cbInp.value = preservedPaste;
          const isAgy = harness === "agy";
          if (isAgy) cbInp.placeholder = t("js.settings.account.agy_slot_paste_placeholder");
          const submit = h.ab(t("js.settings.account.signin_submit"), null, {cls: "solid", submit: true, disabled: slotBusy});
          cbForm.append(
            h.field(
              t(isAgy ? "js.settings.account.agy_slot_paste_label" : "js.settings.account.slot_callback_paste_label"),
              cbInp,
              h.message(t(isAgy ? "js.settings.account.agy_slot_paste_help" : "js.settings.account.slot_callback_paste_help"))),
            append(el("div", "account-actions"), submit));
          cbForm.addEventListener("submit", event => {
            event.preventDefault();
            const val = cbInp.value.trim();
            if (!val || slotBusy) return;
            cbInp.value = "";
            changeSlot("slots/sign-in/complete", {attempt: slotSignIn.attempt, input: val});
          });
          drawer.append(cbForm);
        }
      }
      return drawer;
    }

    // Pending default-login (harness-auth) attempt of a provider, if any.
    function authAttemptOf(item) {
      const harness = item.harness;
      return pending(harnessAuthSignIn) && harnessAuthSignIn.harness === harness
        ? harnessAuthSignIn : (pending(item.sign_in) ? item.sign_in : null);
    }

    function renderAuthDrawer(harness, activeAttempt, preservedAuthPaste) {
      const drawer = el("div", "acc-drawer account-signin-drawer");
      if (activeAttempt.browser_error) drawer.append(h.message(t("js.settings.account.signin_browser_fallback"), "warn"));
      drawer.append(h.message(t("js.settings.account.harness_auth_started")));
      if (activeAttempt.authorize_url) {
        drawer.append(buildLinkCopyRow(activeAttempt.authorize_url, t("js.settings.account.signin_url_label")));
      }
      if (activeAttempt.stdin_ready || activeAttempt.callback_ready || activeAttempt.authorize_url) {
        const pForm = el("form", "account-form");
        pForm.autocomplete = "off";
        const pInp = el("input", "inp mono acc-inp");
        pInp.id = "account-harness-auth-paste-" + harness;
        pInp.dataset.harnessAuthPaste = "1";
        pInp.dataset.attempt = activeAttempt.attempt || "";
        pInp.spellcheck = false;
        pInp.autocomplete = "off";
        pInp.value = preservedAuthPaste;
        const submit = h.ab(t("js.settings.account.signin_submit"), null, {cls: "solid", submit: true, disabled: harnessAuthBusy});
        pForm.append(
          h.field(t("js.settings.account.harness_auth_paste_label"), pInp, h.message(t("js.settings.account.harness_auth_paste_help"))),
          append(el("div", "account-actions"), submit));
        pForm.addEventListener("submit", event => {
          event.preventDefault();
          const val = pInp.value.trim();
          if (!val || harnessAuthBusy) return;
          pInp.value = "";
          changeHarnessAuth("harness-auth/complete", {harness, attempt: activeAttempt.attempt, input: val});
        });
        drawer.append(pForm);
      }
      return drawer;
    }

    function harnessAuthNotice(item, activeAttempt) {
      const lastAttempt = harnessAuthSignIn?.harness === item.harness ? harnessAuthSignIn : item.sign_in;
      let text = "", tone = "";
      if (lastAttempt?.state === "failed" && !activeAttempt) {
        text = h.errorText(lastAttempt.reason, "js.settings.account.slot_login_failed");
        tone = "fail";
      } else if (lastAttempt?.state === "cancelled" && !activeAttempt) {
        text = t("js.settings.account.sign_in_cancelled");
      }
      if (harnessAuthError) {
        text = harnessAuthError;
        tone = "fail";
      }
      return {text, tone};
    }

    // authItem is the harness_auth provider whose default (Keychain) login is
    // managed on this harness's implicit default slot, or null.
    function renderHarnessBlock(harness, list, modes, preservedPaste, authItem, preservedAuthPaste, binaryItem) {
      const meta = HARNESS_META[harness] || {title: harness, monogram: harness.slice(0, 1).toUpperCase(), iconClass: "ic-codex"};
      const activeSlot = list.find(s => s.active) || list[0];
      const activeLabel = activeSlot ? (activeSlot.id === "default" ? t("js.settings.account.slot_default") : (activeSlot.label || activeSlot.id)) : "";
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
      const authAttempt = authItem ? authAttemptOf(authItem) : null;
      // The provider's auth state describes the active slot's account, so it is
      // shown on that slot's row (the default row when the id is unknown).
      const reportedSlotID = authItem && authItem.slot_id ? authItem.slot_id : "default";
      const authRowSlotID = list.some(s => s.id === reportedSlotID) ? reportedSlotID : "default";
      const anySignActive = pending(slotSignIn) || !!authAttempt;
      const binAvailable = !binaryItem || !binaryCtrl || binaryCtrl.normalize(binaryItem).isAvailable;
      if (binaryCtrl && binaryItem) binaryCtrl.renderHeaderActions(harness, binaryItem, block.acts);
      if (authAttempt) {
        block.acts.append(h.busyPill(authAttempt.state === "cancelling" ? "js.settings.account.cancelling" : "js.settings.account.signing_in"));
        block.acts.append(h.ab(t("js.settings.account.cancel"),
          () => changeHarnessAuth("harness-auth/cancel", {harness: authItem.harness, attempt: authAttempt.attempt}),
          {disabled: harnessAuthBusy || authAttempt.state === "cancelling" || !authAttempt.attempt}));
      } else if (signActive) {
        block.acts.append(h.busyPill(slotSignIn.state === "cancelling"
          ? "js.settings.account.cancelling"
          : (slotSignIn.reauth ? "js.settings.account.slot_reauth_in_progress" : "js.settings.account.signing_in")));
        block.acts.append(h.ab(t("js.settings.account.cancel"), () => changeSlot("slots/sign-in/cancel", {attempt: slotSignIn.attempt}), {
          disabled: slotSignIn.state === "cancelling" || !slotSignIn.attempt
        }));
      } else if (binAvailable || list.length > 0) {
        if (modes.includes("browser")) {
          block.acts.append(h.ab(t("js.settings.account.slot_sign_in_browser"),
            () => changeSlot("slots/sign-in/start", {harness, mode: "browser"}),
            {cls: "pri", disabled: slotBusy || anySignActive || !nav.status?.loopback_peer}));
        }
        if (modes.includes("device_auth")) {
          block.acts.append(h.ab(t("js.settings.account.slot_sign_in_device"),
            () => changeSlot("slots/sign-in/start", {harness, mode: "device_auth"}),
            {cls: "pri", disabled: slotBusy || anySignActive || !nav.status?.loopback_peer}));
        }
        // An Antigravity slot is a managed home created by signing in; it has no importable folder.
        if (harness !== "agy") {
          block.acts.append(h.ab(t("js.settings.account.slot_add_existing"),
            () => showSlotAddEditor(harness),
            {disabled: slotBusy || anySignActive}));
        }
      }

      if (renameState && renameState.harness === harness &&
          (!list.some(s => s.id === renameState.slotId) ||
           (signActive && slotSignIn.reauth && slotSignIn.slot_id === renameState.slotId))) {
        renameState.form.remove();
        renameState = null;
      }
      if (reauthPicker && reauthPicker.harness === harness &&
          (anySignActive || !list.some(s => s.id === reauthPicker.slotId && s.id !== "default" && !!s.managed))) {
        closeReauthPicker(false);
      }

      const binRow = binaryCtrl && binaryItem ? binaryCtrl.renderRow(harness, binaryItem, meta) : null;
      if (binRow) block.kids.append(binRow);
      for (const slot of list) {
        const isRenaming = !!(renameState && renameState.harness === harness && renameState.slotId === slot.id);
        const isReauthingSlot = !!(signActive && slotSignIn.reauth && slotSignIn.slot_id === slot.id);
        const label = slot.id === "default" ? t("js.settings.account.slot_default") : (slot.label || slot.id);
        const row = el("div", "acc-row" + (slot.active ? " is-active" : ""));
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
        const kindTag = slot.id === "default"
          ? t("js.settings.account.slot_default")
          : t(slot.managed ? "js.settings.account.slot_managed" : "js.settings.account.slot_custom");
        main.append(el("span", "acc-tag", kindTag));
        if (slot.config_dir) {
          const pathEl = el("span", "acc-row-sub", slot.config_dir);
          pathEl.title = slot.config_dir;
          main.append(pathEl);
        }

        const acts = el("div", "acc-row-act");
        if (authItem && slot.id === authRowSlotID) {
          const pill = authPillOf(authItem);
          main.append(authItem.probing ? h.busyPill("js.settings.account.checking") : h.pill(t(pill.label), pill.tone, "", pill.tone === "ok"));
          row.dataset.harnessAuth = authItem.harness;
          if (!authAttempt) {
            // The CLI login targets the default (Keychain) account, so only offer it
            // while that account is the one being probed; a named slot just re-verifies.
            if (authRowSlotID === "default" && (authItem.auth_required || !authItem.probed || authItem.status)) {
              acts.append(h.ab(t(authItem.auth_required ? "js.settings.account.sign_in_again" : "js.settings.account.sign_in"),
                () => changeHarnessAuth("harness-auth/start", {harness: authItem.harness}),
                {cls: "pri", icon: "l-external-link", disabled: harnessAuthBusy || anySignActive || !nav.status?.loopback_peer}));
            }
            acts.append(h.ab(t("js.settings.account.reverify"),
              () => changeHarnessAuth("harness-auth/reverify", {harness: authItem.harness}),
              {disabled: harnessAuthBusy || authItem.probing || !nav.status?.loopback_peer}));
          }
        }
        if (slot.id !== "default") {
          if (slot.managed) {
            const rfBtn = h.ab(t("js.settings.account.slot_refresh_login"), () => {
              if (modes.length <= 1) {
                closeReauthPicker(false);
                cancelSlotRename(harness, slot.id);
                changeSlot("slots/sign-in/start", {harness, slot_id: slot.id, mode: modes[0] || "browser", reauth: true});
              } else {
                openReauthPicker(harness, slot, modes);
              }
            }, {disabled: slotBusy || anySignActive || !nav.status?.loopback_peer});
            rfBtn.dataset.slotRefresh = slot.id;
            acts.append(rfBtn);
          }
          if (!isRenaming) {
            const rnBtn = h.ab(t("js.settings.account.slot_rename"), () => openRename(harness, slot), {disabled: slotBusy || isReauthingSlot});
            rnBtn.dataset.slotRename = slot.id;
            acts.append(rnBtn);
          }
          const rmBtn = h.holdBar(t("js.settings.account.remove_btn"), t("js.settings.account.slot_remove", label),
            () => changeSlot("slots/remove", {harness, slot_id: slot.id, delete_dir: !!slot.managed}),
            {disabled: slotBusy || isReauthingSlot});
          rmBtn.dataset.slotRemove = slot.id;
          acts.append(rmBtn);
        }
        row.append(lead, main, acts);
        block.kids.append(row);
      }

      if (authAttempt && authAttempt.state !== "cancelling") {
        block.kids.append(renderAuthDrawer(authItem.harness, authAttempt, preservedAuthPaste));
      }
      if (signActive && slotSignIn.state !== "cancelling") {
        block.kids.append(renderSlotDrawer(harness, list, preservedPaste));
      }
      if (reauthPicker && reauthPicker.harness === harness) {
        for (const b of reauthPicker.modeBtns) b.disabled = slotBusy;
        block.kids.append(reauthPicker.drawer);
      }
      if (slotAddForm && slotAddForm.harness === harness) {
        block.kids.append(slotAddForm.form);
      }

      let slotNotice = "", slotTone = "";
      if (authItem) {
        const an = harnessAuthNotice(authItem, authAttempt);
        slotNotice = an.text;
        slotTone = an.tone;
      }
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

    // Fallback card for a harness_auth provider whose harness has no slot list.
    function renderSingleAuthBlock(item, preservedAuthPaste) {
      const harness = item.harness;
      const activeAttempt = authAttemptOf(item);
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

      if (activeAttempt) {
        block.acts.append(h.busyPill(activeAttempt.state === "cancelling" ? "js.settings.account.cancelling" : "js.settings.account.signing_in"));
        block.acts.append(h.ab(t("js.settings.account.cancel"),
          () => changeHarnessAuth("harness-auth/cancel", {harness, attempt: activeAttempt.attempt}),
          {disabled: harnessAuthBusy || activeAttempt.state === "cancelling" || !activeAttempt.attempt}));
      } else {
        if (item.auth_required || !item.probed || item.status) {
          block.acts.append(h.ab(t(item.auth_required ? "js.settings.account.sign_in_again" : "js.settings.account.sign_in"),
            () => changeHarnessAuth("harness-auth/start", {harness}),
            {cls: "pri", icon: "l-external-link", disabled: harnessAuthBusy || pending(harnessAuthSignIn) || !nav.status?.loopback_peer}));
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

      if (activeAttempt && activeAttempt.state !== "cancelling") {
        block.kids.append(renderAuthDrawer(harness, activeAttempt, preservedAuthPaste));
      }
      const an = harnessAuthNotice(item, activeAttempt);
      h.setNotice(block.noticeSlot, an.text, an.tone);
      return block.root;
    }

    function render() {
      const slotsMap = nav.status?.slots;
      const modesMap = nav.status?.slot_login_modes || {};
      const allAuths = Array.isArray(nav.status?.harness_auth) ? nav.status.harness_auth.filter(Boolean) : [];
      const binaryFor = harness => allAuths.find(item => item.harness === harness && hasBinaryItem(item)) || null;
      const authFor = harness => allAuths.find(item => item.harness === harness && hasHarnessAuth(item)) || null;
      const harnesses = HARNESS_ORDER.filter(harness => {
        if (binaryFor(harness)) return true;
        if (!slotsMap || typeof slotsMap !== "object" || !Object.hasOwn(slotsMap, harness)) return false;
        if (harness !== "agy") return true;
        const list = Array.isArray(slotsMap[harness]) ? slotsMap[harness] : [];
        return !!authFor(harness) || list.some(slot => slot && slot.id !== "default");
      });
      const standalone = allAuths.filter(item => hasHarnessAuth(item) && !harnesses.includes(item.harness));
      const anyVisible = harnesses.length > 0 || standalone.length > 0;
      group.root.hidden = !anyVisible;
      if (!anyVisible) {
        closeReauthPicker(false);
        group.body.replaceChildren();
        return;
      }
      if (reauthPicker && !harnesses.includes(reauthPicker.harness)) closeReauthPicker(false);

      const savedFocus = h.captureFocus(group.body);
      const existingPaste = group.body.querySelector("[data-slot-paste]");
      const preservedPaste = existingPaste && (existingPaste.dataset.attempt || "") === (slotSignIn?.attempt || "") ? existingPaste.value : "";
      const existingAuthPaste = group.body.querySelector("[data-harness-auth-paste]");
      const preservedAuthPaste = existingAuthPaste && (existingAuthPaste.dataset.attempt || "") === (harnessAuthSignIn?.attempt || "") ? existingAuthPaste.value : "";

      const nodes = [];
      for (const harness of harnesses) {
        const list = slotsMap && Array.isArray(slotsMap[harness]) ? slotsMap[harness] : [];
        const modes = Array.isArray(modesMap[harness]) && modesMap[harness].length ? modesMap[harness] : ["browser"];
        nodes.push(renderHarnessBlock(harness, list, modes, preservedPaste, authFor(harness), preservedAuthPaste, binaryFor(harness)));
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
      const activeHarnessAuth = Array.isArray(result.harness_auth)
        ? result.harness_auth.find(item => pending(item.sign_in))?.sign_in ||
          result.harness_auth.find(item => item.sign_in && item.sign_in.state && item.sign_in.state !== "idle")?.sign_in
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
        closeReauthPicker(false);
        cancelRename(false);
        if (binaryCtrl) binaryCtrl.closeEditors();
        render();
      },
      destroy() {
        closeReauthPicker(false);
        if (binaryCtrl) binaryCtrl.destroy();
        if (slotPollTimer) { window.clearTimeout(slotPollTimer); slotPollTimer = null; }
        if (harnessAuthPollTimer) { window.clearTimeout(harnessAuthPollTimer); harnessAuthPollTimer = null; }
      }
    };
  }

  window.WsSettingsAccountHarness = {create};
}());
