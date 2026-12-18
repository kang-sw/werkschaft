/* Settings -> System & Adapters -> Harness adapters: one-row hold chip bar. */
(function () {
  "use strict";

  const DISABLED_HARNESS_KEY = "agent.disabled_harnesses";
  const POLICY_HARNESSES = ["claude", "codex", "agy", "werk", "pi-rpc"];
  const POLICY_META = {
    claude: {title: "Claude Code", monogram: "C", iconClass: "adp-ic-claude"},
    codex: {title: "Codex CLI", monogram: "X", iconClass: "adp-ic-codex"},
    agy: {title: "Antigravity", monogram: "A", iconClass: "adp-ic-agy"},
    werk: {titleKey: "js.settings.section.werk", monogram: "W", iconClass: "adp-ic-werk"},
    "pi-rpc": {title: "Pi", monogram: "Pi", iconClass: "adp-ic-pirpc"}
  };
  const HOLD_MS = 1000;

  function create(ctx) {
    const {el, append, t, request, getScope} = ctx;
    let disabled = new Set();
    let loaded = false, loadFailed = false, busy = "";
    let writeError = "";
    let globalSnapshot = null, globalSnapshotLoad = null, globalSnapshotSeq = 0, globalSnapshotApplied = 0;

    const root = el("section", "adp-policy");
    root.dataset.adaptersHarnessPolicy = "1";
    root.dataset.settingsSearchTarget = "adapters-harness-policy";

    const head = el("div", "adp-policy-head");
    const headMain = append(el("div", "adp-policy-head-main"),
      el("h4", "adp-policy-title", t("js.settings.adapters.harness_policy_title")),
      el("p", "adp-policy-desc", t("js.settings.key.agent.disabled_harnesses.description")));
    const lock = el("span", "tag lock adp-policy-lock", t("js.settings.disabled.global_only"));
    lock.dataset.adaptersPolicyLock = "1";
    lock.hidden = true;
    head.append(headMain, lock);

    const bar = el("div", "adp-chip-bar");
    bar.setAttribute("role", "group");
    bar.setAttribute("aria-label", t("js.settings.adapters.harness_policy_title"));
    const loadNotice = el("div", "adp-policy-notice");
    loadNotice.dataset.harnessPolicyError = "1";
    loadNotice.hidden = true;
    const statusNote = el("p", "adp-policy-note");
    statusNote.dataset.harnessPolicyNote = "1";
    statusNote.hidden = true;
    root.append(head, bar, loadNotice, statusNote);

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
    const isGlobalScope = () => typeof getScope !== "function" || getScope() === "global";

    function canStart(name) {
      if (busy || !loaded || loadFailed || !isGlobalScope()) return false;
      if (!POLICY_HARNESSES.includes(name)) return false;
      const isDisabled = disabled.has(name);
      const enabledCount = POLICY_HARNESSES.length - disabled.size;
      if (!isDisabled && enabledCount <= 1) return false;
      return true;
    }

    const chips = {};
    const holds = [];
    for (const name of POLICY_HARNESSES) {
      const meta = POLICY_META[name];
      const chip = el("button", "adp-chip");
      chip.type = "button";
      chip.dataset.harnessChip = name;
      chip.dataset.harnessToggle = name;
      chip.setAttribute("role", "switch");
      chip.setAttribute("aria-checked", "false");
      const icon = el("span", "adp-chip-ic " + meta.iconClass, meta.monogram);
      icon.setAttribute("aria-hidden", "true");
      const label = el("span", "adp-chip-name", titleOf(name));
      chip.append(icon, label);
      bar.append(chip);
      chips[name] = {chip, icon, label};
      if (window.WsHoldConfirm && typeof window.WsHoldConfirm.attach === "function") {
        holds.push(window.WsHoldConfirm.attach(chip, {
          duration: HOLD_MS,
          mode: "bar",
          rejectText: function () { return t("js.settings.adapters.harness_hold_reject"); },
          shouldHold: function () { return true; },
          canStart: function () { return canStart(name); },
          onConfirm: function (_el, held) {
            if (held !== false) toggleHarness(name);
          }
        }));
      }
    }

    function updateSnapshotValue(names) {
      if (!globalSnapshot || !Array.isArray(globalSnapshot.entries)) return;
      const entry = globalSnapshot.entries.find(item => item && item.key === DISABLED_HARNESS_KEY);
      if (entry) entry.value = names.join(",");
    }

    function notifyChanged(names) {
      updateSnapshotValue(names);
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

    function sync() {
      const scopeGlobal = isGlobalScope();
      const enabledCount = POLICY_HARNESSES.length - disabled.size;
      const blocked = !loaded || loadFailed || !!busy;
      lock.hidden = scopeGlobal;
      root.dataset.scopeReadonly = String(!scopeGlobal);
      for (const name of POLICY_HARNESSES) {
        const item = chips[name];
        const isDisabled = disabled.has(name);
        const lastLeadLock = scopeGlobal && !isDisabled && enabledCount <= 1;
        const unavailable = !scopeGlobal || blocked || lastLeadLock;
        item.chip.dataset.disabled = String(isDisabled);
        item.chip.dataset.locked = String(lastLeadLock);
        item.chip.dataset.pending = String(busy === name);
        item.chip.setAttribute("aria-checked", String(!isDisabled));
        item.chip.setAttribute("aria-label", t(isDisabled ? "js.settings.adapters.harness_toggle_enable" : "js.settings.adapters.harness_toggle_disable", titleOf(name)));
        item.chip.title = t(isDisabled ? "js.settings.adapters.harness_toggle_enable" : "js.settings.adapters.harness_toggle_disable", titleOf(name)) +
          " · " + t("js.settings.adapters.harness_hold_hint");
        item.chip.disabled = unavailable;
        item.chip.setAttribute("aria-disabled", String(unavailable));
        item.chip.setAttribute("aria-busy", String(busy === name));
      }
      loadNotice.replaceChildren();
      loadNotice.hidden = !loadFailed;
      if (loadFailed) {
        const message = el("span", "adp-policy-msg fail", t("js.settings.adapters.harness_toggle_load_failed"));
        message.setAttribute("role", "alert");
        const retry = el("button", "btn pri adp-policy-retry", t("js.settings.account.retry"));
        retry.type = "button";
        retry.addEventListener("click", function () { loadPolicy(true); });
        loadNotice.append(message, " ", retry);
      }
      const showLastLead = scopeGlobal && loaded && !loadFailed && enabledCount <= 1;
      statusNote.hidden = !writeError && !showLastLead;
      if (writeError) {
        statusNote.textContent = t(writeError);
        statusNote.classList.add("fail");
        statusNote.classList.remove("warn");
        statusNote.setAttribute("role", "alert");
      } else if (showLastLead) {
        statusNote.textContent = t("js.settings.adapters.harness_disable_last_lead");
        statusNote.classList.remove("fail");
        statusNote.classList.add("warn");
        statusNote.setAttribute("role", "status");
      } else {
        statusNote.textContent = "";
        statusNote.classList.remove("fail", "warn");
        statusNote.removeAttribute("role");
      }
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
        applySnapshot(config);
        return config;
      }).finally(() => {
        if (globalSnapshotLoad === load) globalSnapshotLoad = null;
      });
      globalSnapshotLoad = load;
      return load;
    }

    function loadPolicy(force) {
      return loadGlobalSnapshot(!!force).then(() => {}, () => {
        loadFailed = true;
        sync();
      });
    }

    function toggleHarness(name) {
      if (!canStart(name)) return;
      const isDisabled = disabled.has(name);
      const next = new Set(disabled);
      if (isDisabled) next.delete(name); else next.add(name);
      const names = ordered(next);
      busy = name;
      writeError = "";
      sync();
      const base = {scope: "global", key: DISABLED_HARNESS_KEY, selectors: {}};
      let pending;
      try {
        pending = names.length === 0
          ? request("/api/config/reset", base)
          : request("/api/config/set", Object.assign({}, base, {value: names.join(",")}));
      } catch (_) {
        writeError = "js.settings.adapters.harness_toggle_failed";
        busy = "";
        sync();
        return;
      }
      Promise.resolve(pending).then(result => {
        const value = result && result.entry && typeof result.entry.value === "string" ? result.entry.value : null;
        disabled = value !== null ? parse(value) : next;
        loaded = true;
        loadFailed = false;
        writeError = "";
        const finalNames = ordered(disabled);
        notifyChanged(finalNames);
      }, () => {
        writeError = "js.settings.adapters.harness_toggle_failed";
      }).then(() => {
        busy = "";
        sync();
      });
    }

    function applySnapshot(config) {
      const entries = config && Array.isArray(config.entries) ? config.entries : [];
      const entry = entries.find(item => item && item.key === DISABLED_HARNESS_KEY);
      disabled = parse(entry ? entry.value : "");
      loaded = true;
      loadFailed = false;
      sync();
    }

    function applyNames(names) {
      disabled = parse(Array.isArray(names) ? names : []);
      loaded = true;
      loadFailed = false;
      writeError = "";
      updateSnapshotValue(ordered(disabled));
      sync();
    }

    sync();
    loadPolicy(false);

    return {
      element: root,
      sync,
      isLoaded: () => loaded,
      setLoadFailed() { loadFailed = true; sync(); },
      applySnapshot,
      applyNames,
      applyDisabledHarnesses: applyNames,
      orderedDisabled: () => ordered(disabled),
      destroy() {
        for (const hold of holds) {
          if (hold && typeof hold.destroy === "function") hold.destroy();
        }
      }
    };
  }

  window.WsSettingsAdapters = {create};
}());
