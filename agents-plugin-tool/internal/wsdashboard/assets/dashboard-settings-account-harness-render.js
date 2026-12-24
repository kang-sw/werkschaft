/* DOM renderer for Settings -> Account external CLI harness account blocks,
 * extracted from dashboard-settings-account-harness.js. */
(function () {
  "use strict";

  function create(deps) {
    const {
      HARNESS_ORDER, HARNESS_META, SLOTS_DESCRIPTION_KEY, LOGIN_CARRIERS, authPillOf,
      el, append, button, t, h, nav, pending, group, state, binaryCtrl,
      hasBinaryItem, hasHarnessAuth, changeSlot, closeModePicker, cancelSlotRename,
      openModePicker, toggleSlotAddEditor, openRename, changeHarnessAuth,
      slotDrawer, authDrawer, authAttemptOf, harnessAuthNotice
    } = deps;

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

      const signActive = pending(state.slotSignIn) && state.slotSignIn.harness === harness;
      const authAttempt = authAttemptOf(harness, statusSignIn);
      // The probe describes the active slot's account (default row when unknown).
      const reportedSlotID = authItem && authItem.slot_id ? authItem.slot_id : "default";
      const authRowSlotID = list.some(s => s.id === reportedSlotID) ? reportedSlotID : "default";
      const loopback = !!nav.status?.loopback_peer;
      const blocked = state.slotBusy || state.harnessAuthBusy || anySignActive;
      const binAvailable = !binaryItem || !binaryCtrl || binaryCtrl.normalize(binaryItem).isAvailable;
      // Header: binary actions only; login actions live on rows and the footer.
      if (binaryCtrl && binaryItem) binaryCtrl.renderHeaderActions(harness, binaryItem, block.acts);

      if (state.renameState && state.renameState.harness === harness &&
          (!list.some(s => s.id === state.renameState.slotId) ||
           (signActive && state.slotSignIn.reauth && state.slotSignIn.slot_id === state.renameState.slotId))) {
        state.renameState.form.remove();
        state.renameState = null;
      }
      if (state.modePicker && state.modePicker.harness === harness && (anySignActive || (state.modePicker.kind !== "add" &&
          !list.some(s => s.id === state.modePicker.slotId && (s.id === "default" || !!s.managed))))) {
        closeModePicker(false);
      }
      const pickerAt = (kind, slotId) => {
        if (!state.modePicker || state.modePicker.harness !== harness || state.modePicker.kind !== kind || state.modePicker.slotId !== slotId) return null;
        for (const b of state.modePicker.modeBtns) b.disabled = state.slotBusy || state.harnessAuthBusy;
        return state.modePicker.drawer;
      };

      const binRow = binaryCtrl && binaryItem ? binaryCtrl.renderRow(harness, binaryItem, meta) : null;
      if (binRow) block.kids.append(binRow);
      let placedSlotDrawer = false, placedAuthDrawer = false;
      for (const slot of list) {
        const isDefault = slot.id === "default";
        const isRenaming = !!(state.renameState && state.renameState.harness === harness && state.renameState.slotId === slot.id);
        const isReauthingSlot = !!(signActive && state.slotSignIn.reauth && state.slotSignIn.slot_id === slot.id);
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
            {cls: "pri", disabled: state.slotBusy}));
        }
        const main = el("div", "acc-row-main");
        if (isRenaming) {
          main.append(state.renameState.form);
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
              {disabled: state.harnessAuthBusy || authItem.probing || !loopback}));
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
            const rnBtn = h.ab(t("js.settings.account.slot_rename"), () => openRename(harness, slot), {disabled: state.slotBusy || isReauthingSlot});
            rnBtn.dataset.slotRename = slot.id;
            sec.append(rnBtn);
          }
          const rmBtn = h.holdBar(t("js.settings.account.remove_btn"), t("js.settings.account.slot_remove", label),
            () => changeSlot("slots/remove", {harness, slot_id: slot.id, delete_dir: !!slot.managed}),
            {disabled: state.slotBusy || isReauthingSlot});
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
        const newOpen = !!(state.modePicker && state.modePicker.harness === harness && state.modePicker.kind === "add") || (signActive && !state.slotSignIn.reauth);
        const addNew = button("acc-add-btn primary-subtle" + (newOpen ? " is-open" : ""), t("js.settings.account.slot_add_account"), () => {
          if (modes.length > 1) openModePicker(harness, "add", "", modes, "");
          else changeSlot("slots/sign-in/start", {harness, mode: modes[0] || "browser"});
        });
        addNew.dataset.slotAddNew = harness;
        addNew.disabled = blocked || !loopback;
        footer.append(addNew);
        // Antigravity slots are created by signing in; no importable folder.
        if (harness !== "agy") {
          const open = !!(state.slotAddForm && state.slotAddForm.harness === harness);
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
      if (state.slotAddForm && state.slotAddForm.harness === harness) block.kids.append(state.slotAddForm.form);

      const an = harnessAuthNotice(harness, statusSignIn, authAttempt, defaultLabel);
      let slotNotice = an.text, slotTone = an.tone;
      if (state.slotSignIn?.harness === harness && state.slotSignIn.state === "failed" && !pending(state.slotSignIn)) {
        slotNotice = h.errorText(state.slotSignIn.reason, "js.settings.account.slot_login_failed");
        slotTone = "fail";
      } else if (state.slotSignIn?.harness === harness && state.slotSignIn.state === "cancelled") {
        slotNotice = t("js.settings.account.sign_in_cancelled");
        slotTone = "";
      } else if (state.slotSignIn?.harness === harness && state.slotSignIn.reauth && state.slotSignIn.state === "succeeded") {
        const targetLabel = list.find(s => s.id === state.slotSignIn.slot_id)?.label || state.slotSignIn.label || state.slotSignIn.slot_id;
        slotNotice = t("js.settings.account.slot_reauth_succeeded", targetLabel);
        slotTone = "ok";
      }
      if (state.slotError && (!state.slotErrorHarness || state.slotErrorHarness === harness)) {
        slotNotice = state.slotError;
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
            {cls: "pri", icon: "l-external-link", disabled: state.harnessAuthBusy || pending(state.harnessAuthSignIn) || pending(state.slotSignIn) || !nav.status?.loopback_peer}));
        }
        block.acts.append(h.ab(t("js.settings.account.reverify"),
          () => changeHarnessAuth("harness-auth/reverify", {harness}),
          {disabled: state.harnessAuthBusy || item.probing || !nav.status?.loopback_peer}));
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
      group.root.hidden = !anyVisible;
      if (!anyVisible) {
        closeModePicker(false);
        group.body.replaceChildren();
        return;
      }
      if (state.modePicker && !harnesses.includes(state.modePicker.harness)) closeModePicker(false);

      const savedFocus = h.captureFocus(group.body);
      const existingPaste = group.body.querySelector("[data-slot-paste]");
      const preservedPaste = existingPaste && (existingPaste.dataset.attempt || "") === (state.slotSignIn?.attempt || "") ? existingPaste.value : "";
      const existingAuthPaste = group.body.querySelector("[data-harness-auth-paste]");
      const preservedAuthPaste = existingAuthPaste && (existingAuthPaste.dataset.attempt || "") === (state.harnessAuthSignIn?.attempt || "") ? existingAuthPaste.value : "";
      // Both managers are single-flight: any pending attempt disables every trigger.
      const anySignActive = pending(state.slotSignIn) || pending(state.harnessAuthSignIn) || allAuths.some(item => pending(item.sign_in));

      const nodes = [];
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

    return {render};
  }

  window.WsSettingsAccountHarnessRender = {create};
}());
