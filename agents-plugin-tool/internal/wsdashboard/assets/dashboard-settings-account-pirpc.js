/* Group 3 of Settings -> Account: Managed Pi (pi-rpc) runtime, native provider sign-in, and PTY fallback. */
(function () {
  "use strict";

  const HARNESS = "pi-rpc";
  const INSTALL_POLL_MS = 700;

  function formatMegabytes(bytes) {
    return (Math.max(0, Number(bytes) || 0) / (1024 * 1024)).toFixed(1);
  }

  function invalidateChoices() {
    if (window.WsSettingsCombobox && typeof window.WsSettingsCombobox.invalidateChoices === "function") {
      window.WsSettingsCombobox.invalidateChoices();
    }
  }

  function create(ctx) {
    const {el, append, t, h, nav, accountRequest, refreshStatus} = ctx;
    const group = h.groupCard("3", t("js.settings.account.pi_group_title"), t("js.settings.account.pi_group_subtitle"));
    group.root.dataset.accountGroup = "pirpc";
    group.root.hidden = true;

    let runtimeBusy = false;
    let runtimeError = "";
    let slotBusy = false;
    let recheckingSlot = null;
    let slotError = "";
    let installPollTimer = null;
    let renameState = null; // {slotId, form, input, saveBtn, cancelBtn, errEl, busy}
    let destroyed = false;

    function ptyAvailable() {
      return !!nav.status?.pi_runtime?.installed && nav.status?.loopback_peer !== false &&
        !!window.WsSettingsAccountPiPty.termScriptName();
    }

    const uiCtx = {
      el, append, t, h, accountRequest, refreshStatus, invalidateChoices,
      render: () => render(),
      canFallback: () => ptyAvailable() && !pty.isRunning(),
      fallback: (sel, opener) => startLogin({existing: !!sel.slotId, slot_id: sel.slotId, label: sel.label || sel.slotLabel}, opener)
    };
    const pty = window.WsSettingsAccountPiPty.create(uiCtx);
    const picker = window.WsSettingsAccountPiPicker.create(uiCtx);
    const native = window.WsSettingsAccountPiNative.create(uiCtx);

    function runtimeState() {
      return nav.status?.pi_runtime || null;
    }

    function loginSnapshot() {
      return nav.status?.pi_login || null;
    }

    function isLoginRunning() {
      return pty.isRunning() || native.isRunning() || loginSnapshot()?.state === "running";
    }

    function clearInstallPoll() {
      if (installPollTimer !== null) {
        window.clearTimeout(installPollTimer);
        installPollTimer = null;
      }
    }

    function scheduleInstallPoll() {
      if (destroyed || installPollTimer !== null) return;
      if (!runtimeState()?.installing) return;
      installPollTimer = window.setTimeout(async () => {
        installPollTimer = null;
        if (destroyed || !runtimeState()?.installing) return;
        try { await refreshStatus(); } catch (_) {}
        if (!destroyed && runtimeState()?.installing) scheduleInstallPoll();
      }, INSTALL_POLL_MS);
    }

    async function installRuntime() {
      if (runtimeBusy || runtimeState()?.installing || isLoginRunning()) return;
      runtimeBusy = true;
      runtimeError = "";
      render();
      try {
        const res = await accountRequest("pi/runtime/install", {});
        if (nav.status && res) nav.status.pi_runtime = res;
        if (res && !res.installing && res.installed) invalidateChoices();
        if (res?.installing) scheduleInstallPoll();
        else await refreshStatus();
      } catch (error) {
        runtimeError = h.errorText(error.code);
      } finally {
        runtimeBusy = false;
        render();
      }
    }

    async function uninstallRuntime() {
      if (runtimeBusy || runtimeState()?.installing || isLoginRunning()) return;
      runtimeBusy = true;
      runtimeError = "";
      render();
      try {
        const res = await accountRequest("pi/runtime/uninstall", {});
        if (nav.status && res) nav.status.pi_runtime = res;
        invalidateChoices();
        await refreshStatus();
      } catch (error) {
        runtimeError = h.errorText(error.code);
      } finally {
        runtimeBusy = false;
        render();
      }
    }

    async function mutateSlot(path, body) {
      if (slotBusy) return;
      slotBusy = true;
      slotError = "";
      render();
      try {
        await accountRequest(path, body);
        if (path === "slots/switch" || path === "slots/remove") invalidateChoices();
        await refreshStatus();
      } catch (error) {
        slotError = h.errorText(error.code);
      } finally {
        slotBusy = false;
        render();
      }
    }

    function cancelRename(restoreFocus) {
      if (!renameState) return;
      const slotId = renameState.slotId;
      renameState.form.remove();
      renameState = null;
      render();
      if (restoreFocus) {
        const btn = group.body.querySelector('[data-account-row="slots-pi-rpc"] [data-slot-rename="' + slotId + '"]');
        if (btn && typeof btn.focus === "function") btn.focus({preventScroll: true});
      }
    }

    function openRename(slot) {
      if (!slot || slot.id === "default" || slotBusy) return;
      if (renameState) {
        renameState.form.remove();
        renameState = null;
      }
      const form = el("form", "acc-rename-form");
      form.autocomplete = "off";
      const input = el("input", "inp acc-inp acc-rename-inp");
      input.type = "text";
      input.id = "account-slot-rename-pi-rpc-" + slot.id;
      input.maxLength = 80;
      input.value = slot.label || slot.id;
      input.setAttribute("aria-label", t("js.settings.account.slot_rename"));
      const saveBtn = h.ab(t("js.settings.save"), null, {cls: "pri", submit: true});
      const cancelBtn = h.ab(t("js.settings.account.cancel"), () => cancelRename(true));
      const errEl = el("span", "hint account-message fail acc-rename-err");
      errEl.setAttribute("role", "alert");
      errEl.hidden = true;
      form.append(input, saveBtn, cancelBtn, errEl);

      const state = {slotId: slot.id, form, input, saveBtn, cancelBtn, errEl, busy: false};
      input.addEventListener("input", () => {
        if (!errEl.hidden) {
          errEl.hidden = true;
          input.removeAttribute("aria-invalid");
        }
      });
      input.addEventListener("keydown", ev => {
        if (ev.key === "Escape") {
          ev.preventDefault();
          ev.stopPropagation();
          cancelRename(true);
        }
      });
      form.addEventListener("submit", async ev => {
        ev.preventDefault();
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
          const updated = await accountRequest("slots/rename", {harness: HARNESS, slot_id: slot.id, label: trimmed});
          const list = nav.status?.slots?.[HARNESS];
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
          const btn = group.body.querySelector('[data-account-row="slots-pi-rpc"] [data-slot-rename="' + slot.id + '"]');
          if (btn && typeof btn.focus === "function") btn.focus({preventScroll: true});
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

    async function startLogin(opts, opener) {
      if (slotBusy || runtimeBusy || isLoginRunning()) return;
      slotBusy = true;
      slotError = "";
      render();
      try {
        const body = {
          existing: !!opts.existing,
          rows: 24,
          cols: 80
        };
        if (opts.slot_id) body.slot_id = opts.slot_id;
        if (opts.label) body.label = opts.label;
        if (opts.provider) body.provider = opts.provider;
        const started = await accountRequest("pi/login/start", body);
        slotBusy = false;
        if (!started || started.state !== "running" || !started.ws_path) {
          if (started && started.state === "succeeded") {
            invalidateChoices();
          } else {
            slotError = h.errorText(started?.reason, "js.settings.account.request_failed");
          }
          await refreshStatus();
          render();
          return;
        }
        await pty.open(started, opener);
      } catch (error) {
        slotError = h.errorText(error.code);
        slotBusy = false;
        render();
      }
    }

    function openPicker(opts) {
      if (slotBusy || runtimeBusy || isLoginRunning()) return;
      picker.open(Object.assign({}, opts, {
        onPick: (sel, opener) => native.start(sel, opener)
      }));
    }

    async function logoutProvider(slot, prov) {
      if (slotBusy) return;
      slotBusy = true;
      slotError = "";
      render();
      try {
        await accountRequest("pi/native-login/logout", {slot_id: slot.id, provider: prov.id});
        invalidateChoices();
        await refreshStatus();
      } catch (error) {
        slotError = h.errorText(error.code, "js.settings.account.pi_native_logout_failed");
      } finally {
        slotBusy = false;
        render();
      }
    }

    async function recheckOpenRouter(slot, prov) {
      if (slotBusy || isLoginRunning() || nav.status?.loopback_peer === false) return;
      slotBusy = true;
      recheckingSlot = slot.id;
      slotError = "";
      render();
      try {
        const result = await accountRequest("pi/openrouter/recheck", {slot_id: slot.id});
        // Patch only the original provider. A concurrent sign-in may have
        // replaced the slot in nav.status while the request was in flight.
        if (result?.slot_id === slot.id && result.openrouter) prov.openrouter = result.openrouter;
      } catch (error) {
        prov.openrouter = {verification: "unverified"};
        slotError = h.errorText(error.code);
      } finally {
        try {
          // Refresh even on failure. The key may have been removed or rotated.
          if (!destroyed) await refreshStatus();
        } finally {
          slotBusy = false;
          recheckingSlot = null;
          if (!destroyed) render();
        }
      }
    }

    function openRouterResetCadence(value) {
      if (typeof value !== "string") return "";
      const trimmed = value.trim();
      if (!trimmed) return "";
      const known = trimmed.toLowerCase();
      const key = known === "daily" ? "js.usage.werk_reset_daily" :
        known === "weekly" ? "js.usage.werk_reset_weekly" :
          known === "monthly" ? "js.usage.werk_reset_monthly" : "";
      return key ? (t(key) || trimmed) : trimmed;
    }

    function openRouterResetTimestamp(value) {
      if (typeof value !== "string") return "";
      const trimmed = value.trim();
      if (!trimmed) return "";
      const date = new Date(trimmed);
      if (!Number.isFinite(date.getTime())) return "";
      try { return date.toLocaleString(document.documentElement.lang || undefined); } catch (_) { return date.toLocaleString(); }
    }

    function renderOpenRouter(chip, slot, prov, loginActive) {
      const summary = prov.openrouter;
      const verified = summary.verification === "verified";
      const rejected = summary.verification === "rejected";
      const checking = recheckingSlot === slot.id;
      const label = verified ? "js.settings.account.pi_openrouter_verified" :
        rejected ? "js.settings.account.rejected" : "js.settings.account.unverified";
      chip.dataset.verification = verified ? "verified" : rejected ? "rejected" : "unverified";
      const badge = checking ? h.busyPill("js.settings.account.checking") :
        h.pill(t(label), verified ? "ok" : rejected ? "fail" : "warn", "", verified);
      if (summary.checked_at && !checking) {
        const checked = new Date(summary.checked_at);
        badge.title = t("js.settings.account.checked_at", checked.toLocaleString(document.documentElement.lang || undefined));
      }
      chip.append(badge);
      if (!checking && !rejected) {
        const details = [];
        const usd = n => "$" + n.toFixed(n && Math.abs(n) < 0.01 ? 4 : 2);
        if (summary.credits_restricted) details.push(t("js.settings.account.pi_openrouter_restricted"));
        else if (Number.isFinite(summary.balance)) details.push(t("js.settings.account.pi_openrouter_balance", usd(summary.balance)));
        if (Number.isFinite(summary.limit_remaining)) details.push(t("js.settings.account.pi_openrouter_limit", usd(summary.limit_remaining)));
        const resetParts = [], cadence = openRouterResetCadence(summary.limit_reset), resetsAt = openRouterResetTimestamp(summary.resets_at);
        if (cadence) resetParts.push(cadence);
        if (resetsAt) resetParts.push(t("js.usage.tm_resets_at", resetsAt));
        if (resetParts.length) details.push(resetParts.join(" · "));
        if (details.length) chip.append(el("span", "acc-pv-balance", details.join(" · ")));
      }
      const action = t("js.settings.account.recheck");
      const button = h.ab(action, () => recheckOpenRouter(slot, prov), {
        ariaLabel: action + " · " + (prov.name || prov.id) + " · " + (slot.label || slot.id),
        disabled: (slotBusy && !checking) || loginActive || nav.status?.loopback_peer === false
      });
      button.dataset.piRecheck = slot.id;
      button.id = "pi-openrouter-recheck-" + slot.id;
      if (checking) button.setAttribute("aria-disabled", "true");
      chip.append(button);
    }

    function renderProviders(slot, loginActive) {
      const wrap = el("div", "acc-pv-list");
      wrap.dataset.piProviders = slot.id;
      const provs = Array.isArray(slot.pi_providers) ? slot.pi_providers : [];
      if (provs.length === 0) {
        wrap.append(el("span", "acc-pv-none", t("js.settings.account.pi_native_no_providers")));
        return wrap;
      }
      for (const prov of provs) {
        const name = prov.name || prov.id; // the server resolves catalog display names
        const chip = el("span", "acc-pv");
        chip.dataset.piProvider = prov.id;
        chip.dataset.piType = prov.type;
        chip.append(
          el("span", "acc-pv-id", name),
          el("span", "acc-pv-type", t(prov.type === "oauth" ? "js.settings.account.pi_native_pill_oauth" : "js.settings.account.pi_native_pill_api_key"))
        );
        if (prov.id === "openrouter" && prov.openrouter) {
          renderOpenRouter(chip, slot, prov, loginActive);
        }
        const out = h.holdBar(
          t("js.settings.account.pi_native_logout"),
          t("js.settings.account.pi_native_logout_aria", name),
          () => logoutProvider(slot, prov),
          {cls: "acc-pv-out", disabled: slotBusy || loginActive}
        );
        out.dataset.piLogout = slot.id + ":" + prov.id;
        chip.append(out);
        wrap.append(chip);
      }
      return wrap;
    }

    function phaseLabel(phase) {
      if (phase === "verify_manifest") return t("js.settings.account.pi_phase_verify");
      if (phase === "extract") return t("js.settings.account.pi_phase_extract");
      return t("js.settings.account.pi_phase_download");
    }

    function renderRuntimeBlock(rt, isLoopback) {
      const installing = !!rt.installing;
      const installed = !!rt.installed;
      const loginActive = isLoginRunning();
      const versionTag = rt.version ? "v" + rt.version : "";

      const block = h.providerBlock({
        rowName: "pi-runtime",
        iconClass: "ic-pirpc",
        monogram: "Pi",
        title: "Pi",
        tag: versionTag,
        subtitle: t("js.settings.account.pi_runtime_subtitle")
      });

      if (installing) {
        block.acts.append(h.busyPill("js.settings.account.pi_installing"));
      } else if (installed) {
        block.acts.append(h.pill(t("js.settings.account.pi_installed"), "ok", "", true));
      } else {
        block.acts.append(h.pill(t("js.settings.account.pi_not_installed"), ""));
      }

      const installBtn = h.ab(
        t(installed ? "js.settings.account.pi_reinstall" : "js.settings.account.pi_install"),
        installRuntime,
        {cls: installed ? "" : "solid", disabled: runtimeBusy || installing || loginActive || !isLoopback}
      );
      installBtn.dataset.piRuntimeInstall = "1";
      block.acts.append(installBtn);

      if (installed) {
        const uninstallBtn = h.holdBar(
          t("js.settings.account.pi_uninstall"),
          t("js.settings.account.pi_uninstall_aria"),
          uninstallRuntime,
          {disabled: runtimeBusy || installing || loginActive || !isLoopback}
        );
        uninstallBtn.dataset.piRuntimeUninstall = "1";
        block.acts.append(uninstallBtn);
      }

      if (installing) {
        const prog = rt.progress || {};
        const total = Number(prog.total) || 0;
        const downloaded = Number(prog.downloaded) || 0;
        const wrap = el("div", "acc-pi-prog-wrap");
        const head = el("div", "acc-pi-prog-head");
        head.append(el("span", "acc-pi-prog-phase", phaseLabel(prog.phase)));
        if (total > 0) {
          head.append(el("span", "acc-pi-prog-bytes", formatMegabytes(downloaded) + " / " + formatMegabytes(total) + " MB"));
        }
        const track = el("div", "acc-pi-prog");
        const bar = el("div", "acc-pi-prog-bar" + (total <= 0 ? " is-indeterminate" : ""));
        if (total > 0) {
          const ratio = Math.max(0, Math.min(1, downloaded / total));
          bar.style.setProperty("--p", ratio.toFixed(4));
        }
        track.append(bar);
        wrap.append(head, track);
        block.kids.append(wrap);
      }

      const errMsg = runtimeError || rt.error || "";
      h.setNotice(block.noticeSlot, errMsg, errMsg ? "fail" : "");
      return block.root;
    }

    function renderAccountsBlock(rt, slots, isLoopback) {
      const installed = !!rt.installed;
      const installing = !!rt.installing;
      const loginActive = isLoginRunning();
      const canPty = ptyAvailable();
      const canNative = installed && isLoopback;

      const block = h.providerBlock({
        rowName: "slots-pi-rpc",
        iconClass: "ic-pirpc",
        monogram: "Pi",
        title: t("js.settings.account.pi_accounts_title"),
        subtitle: t("js.settings.account.pi_accounts_subtitle")
      });

      const addBtn = h.ab(
        t("js.settings.account.pi_add_account"),
        () => { slotError = ""; openPicker({askLabel: true, opener: addBtn}); },
        {cls: "pri", disabled: !canNative || installing || loginActive || slotBusy}
      );
      addBtn.dataset.piAddAccount = "1";
      block.acts.append(addBtn);

      if (renameState && !slots.some(s => s.id === renameState.slotId)) {
        renameState.form.remove();
        renameState = null;
      }

      for (const slot of slots) {
        const isRenaming = !!(renameState && renameState.slotId === slot.id);
        const label = slot.id === "default" ? t("js.settings.account.slot_default") : (slot.label || slot.id);
        const row = el("div", "acc-row" + (slot.active ? " is-active" : ""));
        row.dataset.slotId = slot.id;

        const lead = el("div", "acc-lead");
        if (slot.active) {
          lead.append(h.pill(t("js.settings.account.active"), "on", "", true));
        } else {
          const swBtn = h.ab(
            t("js.settings.account.use_account"),
            () => mutateSlot("slots/switch", {harness: HARNESS, slot_id: slot.id}),
            {cls: "pri", disabled: slotBusy}
          );
          swBtn.dataset.slotSwitch = slot.id;
          lead.append(swBtn);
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
        const signinBtn = h.ab(
          t("js.settings.account.pi_native_signin"),
          () => openPicker({slotId: slot.id, slotLabel: label, opener: signinBtn}),
          {cls: "pri", disabled: !canNative || installing || loginActive || slotBusy}
        );
        signinBtn.dataset.piSlotSignin = slot.id;
        const manageBtn = h.ab(
          t("js.settings.account.pi_slot_manage_auth"),
          () => startLogin({existing: true, slot_id: slot.id, label}, manageBtn),
          {disabled: !canPty || installing || loginActive || slotBusy}
        );
        manageBtn.dataset.piSlotLogin = slot.id;
        acts.append(signinBtn, manageBtn);

        if (slot.id !== "default") {
          if (!isRenaming) {
            const rnBtn = h.ab(t("js.settings.account.slot_rename"), () => openRename(slot), {disabled: slotBusy});
            rnBtn.dataset.slotRename = slot.id;
            acts.append(rnBtn);
          }
          const busyTarget = loginActive && (pty.slotId() === slot.id || native.slotId() === slot.id || loginSnapshot()?.slot_id === slot.id);
          const rmBtn = h.holdBar(
            t("js.settings.account.remove_btn"),
            t("js.settings.account.pi_slot_remove_aria", label),
            () => mutateSlot("slots/remove", {harness: HARNESS, slot_id: slot.id, delete_dir: !!slot.managed}),
            {disabled: slotBusy || busyTarget}
          );
          rmBtn.dataset.slotRemove = slot.id;
          acts.append(rmBtn);
        }

        main.append(renderProviders(slot, loginActive));
        row.append(lead, main, acts);
        block.kids.append(row);
      }

      h.setNotice(block.noticeSlot, slotError, slotError ? "fail" : "");
      return block.root;
    }

    function render() {
      const rt = runtimeState();
      if (!rt) {
        group.root.hidden = true;
        group.body.replaceChildren();
        return;
      }
      group.root.hidden = false;
      const isLoopback = nav.status?.loopback_peer !== false;
      const piSlots = Array.isArray(nav.status?.slots?.[HARNESS]) ? nav.status.slots[HARNESS] : [];

      const savedFocus = h.captureFocus(group.body);
      const nodes = [renderRuntimeBlock(rt, isLoopback)];
      if (rt.installed || piSlots.length > 0) {
        nodes.push(renderAccountsBlock(rt, piSlots, isLoopback));
      }
      group.body.replaceChildren(...nodes);
      h.restoreFocus(group.body, savedFocus);
    }

    function applyStatus(before, result) {
      const prevRt = before?.pi_runtime || null;
      const nextRt = result?.pi_runtime || null;
      if (prevRt?.installing && nextRt && !nextRt.installing) {
        invalidateChoices();
      }
      if (nextRt?.installing) scheduleInstallPoll();
      else clearInstallPoll();

      const prevSlots = before?.slots?.[HARNESS];
      const nextSlots = result?.slots?.[HARNESS];
      if (JSON.stringify(prevRt) !== JSON.stringify(nextRt) ||
          JSON.stringify(before?.pi_login) !== JSON.stringify(result?.pi_login) ||
          JSON.stringify(prevSlots) !== JSON.stringify(nextSlots) ||
          before?.loopback_peer !== result?.loopback_peer) {
        render();
      }
    }

    function focus(provider) {
      if (provider !== HARNESS && provider !== "pi" && provider !== "pi-runtime") return false;
      if (group.root.hidden) return false;
      const target = group.body.querySelector('[data-account-row="slots-pi-rpc"]') ||
        group.body.querySelector('[data-account-row="pi-runtime"]');
      if (!target) return false;
      target.focus({preventScroll: true});
      if (typeof target.scrollIntoView === "function") target.scrollIntoView({block: "nearest"});
      return true;
    }

    return {
      element: group.root,
      render,
      applyStatus,
      focus,
      closeEditors() {
        cancelRename(false);
        picker.close(false);
        pty.cancel();
        native.cancel();
        render();
      },
      destroy() {
        destroyed = true;
        clearInstallPoll();
        picker.close(false);
        pty.teardown(false);
        native.abandon(); // page/section teardown while signing in: cancel the daemon attempt too
      }
    };
  }

  window.WsSettingsAccountPiRPC = {create};
}());
