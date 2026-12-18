/* Machine-wide provider settings coordinator. Only password inputs hold unsaved keys. */
(function () {
  "use strict";

  const DISABLED_HARNESS_KEY = "agent.disabled_harnesses";
  const POLICY_HARNESSES = ["claude", "codex", "agy", "werk", "pi-rpc"];
  const POLICY_META = {
    claude: {title: "Claude Code", monogram: "C", iconClass: "ic-claude"},
    codex: {title: "Codex CLI", monogram: "X", iconClass: "ic-codex"},
    agy: {title: "Antigravity", monogram: "A", iconClass: "ic-agy"},
    werk: {titleKey: "js.settings.section.werk", monogram: "W", iconClass: "ic-werk"},
    "pi-rpc": {title: "Pi", monogram: "Pi", iconClass: "ic-pirpc"}
  };

  function createHarnessPolicy({el, button, append, t, h, request, onChanged, onRetry}) {
    let disabled = new Set();
    let loaded = false, loadFailed = false, busy = "";
    const errors = Object.create(null);
    const root = el("section", "acc-harness-policy");
    root.dataset.accountHarnessPolicy = "1";
    const head = append(el("div", "acc-harness-policy-head"),
      el("h4", "acc-harness-policy-title", t("js.settings.account.harness_policy_title")),
      el("p", "acc-harness-policy-desc", t("js.settings.key.agent.disabled_harnesses.description")));
    const loadNotice = el("div", "acc-harness-policy-notice");
    loadNotice.dataset.harnessPolicyError = "1";
    loadNotice.hidden = true;
    const list = el("div", "acc-harness-toggle-list");
    root.append(head, loadNotice, list);

    const titleOf = name => {
      const meta = POLICY_META[name];
      return meta.titleKey ? t(meta.titleKey) : meta.title;
    };
    const ordered = set => POLICY_HARNESSES.filter(name => set.has(name));
    const parse = value => {
      let raw = value;
      if (raw && typeof raw === "object" && !Array.isArray(raw)) raw = raw.value;
      const parts = Array.isArray(raw) ? raw : String(raw == null ? "" : raw).split(",");
      const out = new Set();
      for (const part of parts) {
        const name = String(part || "").trim().toLowerCase();
        if (POLICY_HARNESSES.includes(name)) out.add(name);
      }
      return out;
    };

    const rows = {};
    for (const name of POLICY_HARNESSES) {
      const meta = POLICY_META[name];
      const row = el("div", "acc-harness-toggle-row");
      row.dataset.accountRow = "harness-toggle-" + name;
      row.dataset.harnessToggleRow = name;
      const icon = el("span", "acc-mono-ic " + meta.iconClass, meta.monogram);
      icon.setAttribute("aria-hidden", "true");
      const title = el("b", "acc-harness-toggle-title", titleOf(name));
      const note = el("p", "hint account-message acc-harness-toggle-note", "");
      note.id = "account-harness-toggle-note-" + name;
      note.hidden = true;
      const main = append(el("div", "acc-harness-toggle-main"), title, note);
      const toggle = button("tg", "", () => toggleHarness(name));
      toggle.id = "account-harness-toggle-" + name;
      toggle.dataset.harnessToggle = name;
      toggle.setAttribute("role", "switch");
      toggle.setAttribute("aria-checked", "false");
      toggle.addEventListener("keydown", event => {
        if (event.key !== "Enter" && event.key !== " " && event.key !== "Spacebar" && event.code !== "Space") return;
        event.preventDefault();
        if (!toggle.disabled) toggle.click();
      });
      const word = el("span", "tgl", t("js.settings.off"));
      const ctl = append(el("div", "acc-harness-toggle-ctl"), toggle, word);
      row.append(icon, main, ctl);
      list.append(row);
      rows[name] = {row, toggle, word, note};
    }

    function sync() {
      const enabledCount = POLICY_HARNESSES.length - disabled.size;
      for (const name of POLICY_HARNESSES) {
        const item = rows[name];
        const isDisabled = disabled.has(name);
        const locked = !isDisabled && enabledCount <= 1;
        const blocked = !!busy || !loaded || loadFailed;
        item.row.dataset.disabled = String(isDisabled);
        item.row.dataset.locked = String(locked);
        item.row.dataset.pending = String(busy === name);
        item.toggle.setAttribute("aria-checked", String(!isDisabled));
        item.toggle.setAttribute("aria-label", titleOf(name));
        item.toggle.title = t(isDisabled ? "js.settings.account.harness_toggle_enable" : "js.settings.account.harness_toggle_disable", titleOf(name));
        item.toggle.disabled = blocked || locked;
        item.toggle.setAttribute("aria-disabled", String(blocked || locked));
        item.word.textContent = t(isDisabled ? "js.settings.off" : "js.settings.on");
        const errKey = errors[name];
        const noteText = errKey ? t(errKey) : locked ? t("js.settings.account.harness_disable_last_lead") : "";
        item.note.textContent = noteText;
        item.note.hidden = !noteText;
        item.note.classList.toggle("fail", !!errKey);
        item.note.classList.toggle("warn", !errKey && locked);
        item.note.setAttribute("role", errKey ? "alert" : "status");
        if (noteText) item.toggle.setAttribute("aria-describedby", item.note.id);
        else item.toggle.removeAttribute("aria-describedby");
      }
      loadNotice.replaceChildren();
      loadNotice.hidden = !loadFailed;
      if (loadFailed) {
        loadNotice.append(
          h.message(t("js.settings.account.harness_toggle_load_failed"), "fail"),
          " ",
          h.ab(t("js.settings.account.retry"), () => { if (typeof onRetry === "function") onRetry(); }, {cls: "pri"})
        );
      }
    }

    function toggleHarness(name) {
      if (busy || !loaded || loadFailed) return;
      const isDisabled = disabled.has(name);
      const enabledCount = POLICY_HARNESSES.length - disabled.size;
      if (!isDisabled && enabledCount <= 1) return;
      const next = new Set(disabled);
      if (isDisabled) next.delete(name); else next.add(name);
      const names = ordered(next);
      busy = name;
      delete errors[name];
      sync();
      const base = {scope: "global", key: DISABLED_HARNESS_KEY, selectors: {}};
      let pending;
      try {
        pending = names.length === 0
          ? request("/api/config/reset", base)
          : request("/api/config/set", Object.assign({}, base, {value: names.join(",")}));
      } catch (_) {
        errors[name] = "js.settings.account.harness_toggle_failed";
        busy = "";
        sync();
        return;
      }
      Promise.resolve(pending).then(result => {
        const value = result && result.entry && typeof result.entry.value === "string" ? result.entry.value : null;
        disabled = value !== null ? parse(value) : next;
        loaded = true;
        loadFailed = false;
        const finalNames = ordered(disabled);
        if (typeof onChanged === "function") onChanged(finalNames);
      }, () => {
        errors[name] = "js.settings.account.harness_toggle_failed";
      }).then(() => {
        busy = "";
        sync();
      });
    }

    sync();
    return {
      element: root,
      sync,
      isLoaded: () => loaded,
      setLoadFailed() { loadFailed = true; sync(); },
      applySnapshot(config) {
        const entries = config && Array.isArray(config.entries) ? config.entries : [];
        const entry = entries.find(item => item && item.key === DISABLED_HARNESS_KEY);
        disabled = parse(entry ? entry.value : "");
        loaded = true;
        loadFailed = false;
        sync();
      },
      applyNames(names) {
        disabled = parse(Array.isArray(names) ? names : []);
        loaded = true;
        loadFailed = false;
        sync();
      },
      orderedDisabled: () => ordered(disabled)
    };
  }

  function create({
    el, button, append, svgIcon, request, showTiers, onChange, endpointSpec,
    openVoice, isVoiceOpenRouterShared, onStatusChange, onConfigSnapshot, onBinaryChange
  }) {
    const shared = window.WsSettingsAccountShared;
    const t = window.wsT;
    const h = shared.createHelpers({el, button, append, svgIcon, t});
    const nav = {status: null, projection: null, isLoaded: false, error: false, endpointError: ""};
    let statusLoad = null, endpointLoad = null;
    let globalSnapshot = null, globalSnapshotLoad = null, globalSnapshotSeq = 0, globalSnapshotApplied = 0;
    let harnessPolicy = null;

    const panel = el("div", "account-panel");
    const providerNotice = el("p", "info-note");
    providerNotice.hidden = true;
    providerNotice.setAttribute("role", "status");

    function attention() {
      if (!nav.status) return 0;
      const {openrouter, openai, openai_ready, consent_prompt} = nav.status;
      return Number(!openrouter?.configured || openrouter.verification?.state === "rejected") +
        Number(!openai_ready || !!openai?.plan_paused) + Number(consent_prompt > 0);
    }

    function providerIssue(provider) {
      if (provider.startsWith("local/")) {
        const name = provider.slice(6);
        return nav.projection && !Object.hasOwn(nav.projection, name) ? t("js.settings.account.endpoint_missing", name) : "";
      }
      if (!nav.status) return "";
      if (provider === "openrouter") {
        if (!nav.status.openrouter?.configured) return t("js.settings.account.openrouter_missing");
        if (nav.status.openrouter.verification?.state === "rejected") return t("js.settings.account.openrouter_rejected");
      }
      if (provider === "openai") {
        const account = nav.status.openai;
        if (!account) return t("js.settings.account.openai_missing");
        if (!account.signed_in) return t("js.settings.account.reauth_required");
        if (!account.plan_enabled) return t("js.settings.account.plan_disabled");
        if (!nav.status.openai_ready) return t("js.settings.account.reauth_required");
      }
      return "";
    }

    let harnessGroup, runtimeGroup, pirpcGroup;

    function notifyHarnessPolicyChanged(names) {
      const value = names.join(",");
      if (globalSnapshot && Array.isArray(globalSnapshot.entries)) {
        const entry = globalSnapshot.entries.find(item => item && item.key === DISABLED_HARNESS_KEY);
        if (entry) entry.value = value;
      }
      if (window.WsSettingsCombobox && typeof window.WsSettingsCombobox.invalidateChoices === "function") {
        window.WsSettingsCombobox.invalidateChoices();
      }
      try {
        const doc = window.parent && window.parent !== window && window.parent.document ? window.parent.document : document;
        if (doc && typeof doc.dispatchEvent === "function") {
          const detail = {disabled_harnesses: names.slice()};
          const Ctor = typeof CustomEvent === "function" ? CustomEvent :
            (window.CustomEvent && typeof window.CustomEvent === "function" ? window.CustomEvent : null);
          const event = Ctor ? new Ctor("ws-account-changed", {detail}) : {type: "ws-account-changed", detail};
          doc.dispatchEvent(event);
        }
      } catch (_) {}
    }

    function loadGlobalSnapshot(force) {
      force = !!force;
      if (!force && globalSnapshot) return Promise.resolve(globalSnapshot);
      if (!force && globalSnapshotLoad) return globalSnapshotLoad;
      const seq = ++globalSnapshotSeq;
      const load = request("/api/config/snapshot?scope=global").then(config => {
        if (!config || !Array.isArray(config.entries)) throw new Error();
        if (seq !== globalSnapshotSeq) {
          if (globalSnapshotLoad) return globalSnapshotLoad;
          if (globalSnapshotApplied === globalSnapshotSeq) return globalSnapshot;
          throw new Error();
        }
        globalSnapshot = config;
        globalSnapshotApplied = seq;
        if (harnessPolicy) harnessPolicy.applySnapshot(config);
        return config;
      }).finally(() => {
        if (globalSnapshotLoad === load) globalSnapshotLoad = null;
      });
      globalSnapshotLoad = load;
      return load;
    }

    function loadHarnessPolicy(force) {
      return loadGlobalSnapshot(!!force).then(() => {}, () => {
        if (harnessPolicy) harnessPolicy.setLoadFailed();
      });
    }

    function applyExternalStatus(result, notifyBinary) {
      if (!result || typeof result !== "object") return;
      const before = nav.status;
      nav.status = result;
      nav.error = false;
      harnessGroup.applyStatus(before, result);
      runtimeGroup.applyStatus(before, result);
      if (pirpcGroup) pirpcGroup.applyStatus(before, result);
      if (typeof onStatusChange === "function" &&
          (JSON.stringify(before?.voice_keys) !== JSON.stringify(result.voice_keys) ||
           JSON.stringify(before?.openrouter) !== JSON.stringify(result.openrouter))) {
        onStatusChange(result);
      }
      if (notifyBinary) {
        if (window.WsSettingsCombobox && typeof window.WsSettingsCombobox.invalidateChoices === "function") {
          window.WsSettingsCombobox.invalidateChoices();
        }
        if (typeof window.dispatchEvent === "function" && typeof CustomEvent === "function") {
          window.dispatchEvent(new CustomEvent("ws-harness-binary-changed", {detail: {status: result}}));
        }
        try {
          if (window.parent && window.parent.document && typeof CustomEvent === "function") {
            window.parent.document.dispatchEvent(new CustomEvent("ws-account-changed"));
          }
        } catch (_) {}
        if (typeof onBinaryChange === "function") onBinaryChange(result);
      }
      onChange();
    }

    function refreshStatus() {
      if (statusLoad) return statusLoad;
      statusLoad = shared.accountRequest("status").then(result => {
        const before = nav.status;
        nav.status = result;
        nav.error = false;
        harnessGroup.applyStatus(before, result);
        runtimeGroup.applyStatus(before, result);
        if (pirpcGroup) pirpcGroup.applyStatus(before, result);
        if (typeof onStatusChange === "function" &&
            (JSON.stringify(before?.voice_keys) !== JSON.stringify(result.voice_keys) ||
             JSON.stringify(before?.openrouter) !== JSON.stringify(result.openrouter))) {
          onStatusChange(result);
        }
      }).catch(() => {
        nav.error = true;
      }).finally(() => {
        statusLoad = null;
        providerNotice.replaceChildren();
        providerNotice.hidden = !nav.error;
        if (nav.error) {
          providerNotice.append(t("js.settings.account.status_failed"), " ", h.btn(t("js.settings.account.retry"), refreshStatus));
        }
        onChange();
      });
      return statusLoad;
    }

    function loadEndpoints(force) {
      force = !!force;
      if (!force && endpointLoad) return endpointLoad;
      const load = loadGlobalSnapshot(force).then(config => {
        if (typeof onConfigSnapshot === "function") onConfigSnapshot(config);
        const entry = config.entries.find(item => item.key === shared.endpointKey);
        if (!entry) throw new Error();
        const value = typeof entry.value === "string" ? JSON.parse(entry.value.trim() || "{}") : entry.value;
        nav.projection = value && typeof value === "object" && !Array.isArray(value) ? value : {};
        nav.endpointError = "";
      }).catch(() => {
        nav.endpointError = t("js.settings.account.endpoints_failed");
        if (!globalSnapshot && harnessPolicy) harnessPolicy.setLoadFailed();
      }).finally(() => {
        nav.isLoaded = true;
        if (endpointLoad === load) endpointLoad = null;
        runtimeGroup.updateEndpoints();
        runtimeGroup.updateOpenRouter();
        onChange();
      });
      endpointLoad = load;
      return load;
    }

    harnessPolicy = createHarnessPolicy({
      el, button, append, t, h, request,
      onChanged: notifyHarnessPolicyChanged,
      onRetry: () => { loadHarnessPolicy(true); }
    });

    const ctx = {
      el, button, append, svgIcon, t, h, nav, endpointSpec,
      endpointKey: shared.endpointKey,
      accountRequest: shared.accountRequest,
      pending: shared.pending,
      showTiers, openVoice, isVoiceOpenRouterShared, onStatusChange,
      applyExternalStatus, refreshStatus, loadEndpoints, onChange,
      harnessPolicy
    };

    harnessGroup = window.WsSettingsAccountHarness.create(ctx);
    runtimeGroup = window.WsSettingsAccountRuntime.create(ctx);
    pirpcGroup = window.WsSettingsAccountPiRPC ? window.WsSettingsAccountPiRPC.create(ctx) : null;

    panel.append(
      el("p", "info-note", t("js.settings.account.machine_note")),
      providerNotice,
      harnessGroup.element,
      runtimeGroup.element
    );
    if (pirpcGroup) panel.append(pirpcGroup.element);
    harnessGroup.render();
    loadHarnessPolicy(false);

    return {
      panel,
      attention,
      providerIssue,
      refreshStatus,
      ensureEndpoints(force) { if (force || !nav.isLoaded) loadEndpoints(force); },
      refreshHarnessPolicy() { return loadHarnessPolicy(true); },
      applyDisabledHarnesses(names) { if (harnessPolicy) harnessPolicy.applyNames(names); },
      syncVoiceState() { runtimeGroup.updateOpenRouter(); },
      voiceDeps() {
        return {
          el, button, append, svgIcon, request,
          accountRequest: shared.accountRequest,
          hold: h.holdIcon,
          pill: h.pill,
          busyPill: h.busyPill,
          message: h.message,
          password: h.password,
          field: h.field,
          errorText: h.errorText,
          getStatus: () => nav.status,
          getEndpoints: () => nav.projection
        };
      },
      closeEditors() {
        harnessGroup.closeEditors();
        runtimeGroup.closeEditors();
        if (pirpcGroup) pirpcGroup.closeEditors();
      },
      focus(provider) {
        if (!provider) return;
        const harnessNode = harnessGroup.element.querySelector('[data-account-row="slots-' + provider + '"], [data-account-row="harness-auth-' + provider + '"]');
        if (harnessNode) {
          harnessNode.focus({preventScroll: true});
          harnessNode.scrollIntoView({block: "nearest"});
          return;
        }
        if (pirpcGroup && pirpcGroup.focus(provider)) return;
        runtimeGroup.focus(provider);
      },
      destroy() {
        harnessGroup.destroy();
        runtimeGroup.destroy();
        if (pirpcGroup) pirpcGroup.destroy();
      }
    };
  }

  window.WsSettingsAccount = {create};
}());
