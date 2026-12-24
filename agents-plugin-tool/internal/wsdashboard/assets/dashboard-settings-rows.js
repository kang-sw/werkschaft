(function () {
  "use strict";

  var reasons = {
    global_only: "js.settings.disabled.global_only",
    builtin_read_only: "js.settings.disabled.builtin_read_only",
    profile_read_only: "js.settings.disabled.profile_read_only",
    setting_read_only: "js.settings.disabled.setting_read_only",
    tier_scope: "js.settings.disabled.tier_scope",
    repo_read_only: "js.settings.disabled.repo_read_only",
    scope_unsupported: "js.settings.disabled.scope_unsupported",
    dependency_unmet: "js.settings.disabled.dependency_unmet",
    requires_native_subagent_off: "js.settings.disabled.requires_native_subagent_off",
    requires_companion_agent_director: "js.settings.disabled.requires_companion_agent_director"
  };

  var errors = {
    invalid_request: "js.settings.error.invalid_request",
    invalid_context: "js.settings.error.invalid_context",
    target_not_found: "js.settings.error.target_not_found",
    forbidden: "js.settings.error.forbidden",
    scope_unsupported: "js.settings.error.scope_unsupported",
    upgrade_required: "js.settings.error.upgrade_required",
    config_error: "js.settings.error.config_error"
  };

  function create(ctx) {
    var el = ctx.el;
    var button = ctx.button;
    var append = ctx.append;
    var svgIcon = ctx.svgIcon;
    var catalog = ctx.catalog;
    var content = ctx.content;
    var buckets = ctx.buckets;
    var warnings = ctx.warnings;
    var openLayers = ctx.openLayers;
    var extension = ctx.extension || {};
    var preferences = ctx.preferences;
    var adapters = ctx.adapters || ["claude", "agy", "dashboard"];
    var scopes = ctx.scopes || ["builtin", "synced", "global", "repo", "project", "session"];

    if (typeof window.addEventListener === "function") {
      window.addEventListener("ws-harness-binary-changed", function (ev) {
        var bp = window.WsHarnessBinaryPicker, snap = getSnapshot();
        var auths = ev && ev.detail && ev.detail.status && ev.detail.status.harness_auth;
        if (bp && snap && bp.applyHarnessBinaryStatusToSnapshot(snap.entries, auths)) ctx.renderCounts();
      });
    }

    function tr() {
      return ctx.tr ? ctx.tr.apply(null, arguments) : window.wsT.apply(window, arguments);
    }

    var liveDisabled = null;
    function normalizeDisabled(names) {
      var out = [];
      (Array.isArray(names) ? names : String(names == null ? "" : names).split(",")).forEach(function (item) {
        var name = String(item == null ? "" : item).trim().toLowerCase();
        if (name && out.indexOf(name) < 0) out.push(name);
      });
      return out;
    }
    function harnessTarget(name) {
      var key = String(name == null ? "" : name).trim().toLowerCase();
      return key === "pi" ? "werk" : key;
    }
    function snapshotDisabled() {
      var snapshot = getSnapshot();
      var entries = snapshot && Array.isArray(snapshot.entries) ? snapshot.entries : null;
      if (entries) {
        for (var i = 0; i < entries.length; i++) {
          var entry = entries[i];
          if (!entry || entry.key !== "agent.disabled_harnesses") continue;
          var raw = entry.value;
          if (raw && typeof raw === "object" && !Array.isArray(raw)) raw = raw.value;
          return normalizeDisabled(raw);
        }
      }
      if (snapshot && Array.isArray(snapshot.disabled_harnesses)) return normalizeDisabled(snapshot.disabled_harnesses);
      return null;
    }
    function disabledNames() {
      if (liveDisabled !== null) return liveDisabled;
      var snap = snapshotDisabled();
      if (snap !== null) return snap;
      var cb = window.WsSettingsCombobox;
      if (cb && typeof cb.disabledHarnesses === "function") return normalizeDisabled(cb.disabledHarnesses());
      return [];
    }
    function harnessDisabled(name) {
      if (!name || name === "default" || name === "*") return false;
      var target = harnessTarget(name);
      return disabledNames().some(function (item) { return harnessTarget(item) === target; });
    }
    var accountDocs = [];
    try {
      if (window.parent && window.parent !== window && window.parent.document) accountDocs.push(window.parent.document);
    } catch (error) { /* cross-origin parent: fall back to this document */ }
    if (typeof document !== "undefined" && document && accountDocs.indexOf(document) < 0) accountDocs.push(document);
    function onAccountChanged(event) {
      var detail = event && event.detail;
      if (!detail || !Array.isArray(detail.disabled_harnesses)) return;
      liveDisabled = normalizeDisabled(detail.disabled_harnesses);
    }
    function releaseAccountListeners() {
      accountDocs.forEach(function (doc) {
        if (doc && typeof doc.removeEventListener === "function") doc.removeEventListener("ws-account-changed", onAccountChanged);
      });
    }
    accountDocs.forEach(function (doc) {
      if (doc && typeof doc.addEventListener === "function") doc.addEventListener("ws-account-changed", onAccountChanged);
    });
    function onPageHide() {
      releaseAccountListeners();
      if (typeof window.removeEventListener === "function") window.removeEventListener("pagehide", onPageHide);
    }
    if (typeof window.addEventListener === "function") window.addEventListener("pagehide", onPageHide);

    function getScope() { return ctx.getScope ? ctx.getScope() : ctx.scope; }
    function getSelection() { return ctx.getSelection ? ctx.getSelection() : ctx.selection; }
    function getSnapshot() { return ctx.getSnapshot ? ctx.getSnapshot() : ctx.snapshot; }
    function getActiveSection() { return ctx.getActiveSection ? ctx.getActiveSection() : ctx.activeSection; }
    function getPreferenceEditor() { return ctx.getPreferenceEditor ? ctx.getPreferenceEditor() : null; }
    function isCompanionActive() { return ctx.isCompanionSection ? ctx.isCompanionSection(getActiveSection()) : false; }
    function rowScope() { return isCompanionActive() ? "global" : getScope(); }
    function rowSelection() {
      var sel = getSelection();
      return isCompanionActive() ? {scope: "global", target: "", context: sel.context} : sel;
    }
    function isTierUnconfigured(entry) {
      if (ctx.tierMatrix) return ctx.tierMatrix.isTierUnconfigured(entry);
      return ctx.isTierUnconfigured ? ctx.isTierUnconfigured(entry) : false;
    }

    function entryID(entry) {
      return JSON.stringify([entry.key, entry.selectors.harness || "", entry.selectors.tier || ""]);
    }

    function selectedInScope(entry, sc) {
      var layer = entry.layers.find(function (layer) { return layer.scope === sc; });
      return sc !== "builtin" && layer ? layer.selected : undefined;
    }

    function selected(entry) { return selectedInScope(entry, getScope()); }
    function selectedGlobal(entry) { return selectedInScope(entry, "global"); }

    function bucketName(name) {
      if (name === "*" || name === "all") return tr("js.settings.bucket.common");
      if (adapters.includes(name)) return ctx.sectionName(name);
      if (name === "codex") return "Codex";
      if (name === "pi-rpc") return "Pi";
      if (name === "werk") return tr("js.settings.section.werk");
      if (name === "default") return tr("js.settings.bucket.default");
      return name;
    }

    function source(entry) {
      var scopeLabel = entry.source_inherited ? tr("js.settings.inherited_session") : ctx.scopeName(entry.source_scope);
      return scopeLabel + (entry.source_bucket ? " · " + bucketName(entry.source_bucket) : "");
    }

    function shadowed(entry, sc) {
      var scope = sc || getScope();
      if (entry.source_scope === scope) {
        var bucket = entry.selectors.harness;
        var selectedBucket = bucket === "*" ? (entry.key.startsWith("compaction.") ? "" : "all") : (bucket || "");
        return selectedInScope(entry, scope) !== undefined && selectedBucket !== entry.source_bucket;
      }
      return selectedInScope(entry, scope) !== undefined || scopes.indexOf(entry.source_scope) > scopes.indexOf(scope);
    }

    function statusText(code) {
      return tr(Object.hasOwn(errors, code) ? errors[code] : errors.config_error);
    }

    function preferenceTarget(name) {
      var scope = getScope();
      var selection = getSelection();
      if (name === scope) return selection;
      var href = ctx.scopeHref(name);
      if (!href) return null;
      var params = new URL(href, location.origin).searchParams;
      return {scope: name, target: params.get("target") || "", context: selection.context};
    }

    async function changePreferences(operations, target) {
      var scope = getScope();
      var snapshot = getSnapshot();
      var activeSection = getActiveSection();
      try {
        if (target.scope === "repo") {
          extension.queue(operations, target);
          return;
        }
        for (var operation of operations) {
          var result = await ctx.request("/api/config/" + operation.action, Object.assign({}, target, {
            key: operation.key, selectors: operation.selectors, value: operation.value
          }));
          var affected = new Map((result.affected_entries || [result.entry]).map(item => [entryID(item), item]));
          snapshot.entries = snapshot.entries.map(function (entry) {
            var id = entryID(entry), fresh = affected.get(id);
            affected.delete(id);
            return fresh ? Object.assign({}, fresh, {editable: entry.editable, disabled_reason: entry.disabled_reason}) : entry;
          });
          for (var fresh of affected.values()) {
            // A new slot is writable in every settings scope except built-in.
            snapshot.entries.push(Object.assign({}, fresh, {editable: scope !== "builtin"}));
          }
        }
      } finally {
        ctx.renderCounts();
        extension.onMutate({section: activeSection, list: content.querySelector(".klist"),
          entries: ctx.sectionEntries(activeSection), bucketState: controls.bucketState, bucketTitle: controls.bucketTitle});
      }
    }

    function buildLayerDrawer(entry, spec, drawerId) {
      var scope = rowScope();
      var selection = rowSelection();
      var drawer = el("div", "layer-drawer");
      drawer.id = drawerId;
      drawer.setAttribute("role", "region");
      drawer.setAttribute("aria-label", tr("js.settings.layers") + " · " + entry.key);
      drawer.append(el("span", "layer-drawer-lbl", tr("js.settings.layers")));
      var chain = el("div", "layer-chain");
      var ordered = entry.layers.slice().reverse();
      var draft = scope === "repo" && extension.hasDraft && extension.hasDraft(entry, selection);
      ordered.forEach(function (layer, idx) {
        if (idx) {
          var arrow = el("span", "larrow", "→");
          arrow.setAttribute("aria-hidden", "true");
          chain.append(arrow);
        }
        var chip = el("button", "lchip");
        chip.type = "button";
        chip.dataset.settingsLayer = layer.scope;
        chip.dataset.layerStatus = layer.status;
        var from = layer.inherited ? tr("js.settings.inherited_session") : ctx.scopeName(layer.scope);
        if (layer.bucket && layer.bucket !== entry.selectors.harness) from += " · " + controls.bucketShort(layer.bucket);
        var isWinner = !draft && !isTierUnconfigured(entry) && layer.scope === entry.source_scope && (!layer.bucket || layer.bucket === entry.source_bucket);
        var isDraftLayer = draft && layer.scope === "repo";
        var valText, isEmpty = false;
        if (isDraftLayer) {
          valText = draft.action === "reset" ? tr("js.settings.proposal.reset") : ctx.shownValue(draft.value, entry.key);
        } else if (layer.status === "context_missing") {
          valText = tr("js.settings.context_missing_short");
          isEmpty = true;
        } else if (!layer.evaluated) {
          valText = tr("js.settings.not_applicable");
          isEmpty = true;
        } else if (layer.present) {
          valText = ctx.shownValue(layer.value, entry.key);
        } else {
          valText = "—";
          isEmpty = true;
        }
        if (isEmpty && !isWinner) chip.classList.add("is-empty");
        if (isWinner) chip.classList.add("is-winner");
        if (isDraftLayer) chip.classList.add("is-draft");
        if (layer.scope === scope) chip.classList.add("is-active-scope");

        chip.append(el("span", "lscope", from), el("span", "lsep", "·"), el("span", "lval", valText));
        if (isWinner || isDraftLayer) {
          var mark = el("span", "lmark", "✓");
          mark.setAttribute("aria-hidden", "true");
          chip.append(mark);
        }
        var href = layer.scope !== scope ? ctx.scopeHref(layer.scope) : "";
        if (href) {
          chip.title = (layer.status === "context_missing" ? tr("js.settings.context_missing") :
            !layer.present && layer.evaluated ? tr("js.settings.no_override") : from + " · " + valText);
          chip.addEventListener("click", function () { ctx.navigate(href); });
        } else {
          chip.disabled = true;
          chip.title = layer.status === "context_missing" ? tr("js.settings.context_missing") :
            layer.legacy ? tr("js.settings.legacy_tier") :
            (!layer.present && layer.evaluated ? tr("js.settings.no_override") : valText);
        }
        chain.append(chip);
      });
      drawer.append(chain);
      var noteText = draft ? tr("js.settings.proposal.queued") :
        isTierUnconfigured(entry) ? tr("js.settings.tier.unconfigured_hint") :
        shadowed(entry, scope) ? tr(entry.conditional ? "js.settings.shadow_conditional" : "js.settings.shadow", source(entry)) :
        scope === "builtin" ? tr("js.settings.builtin_value", ctx.shownValue(entry.default, entry.key)) :
        selectedInScope(entry, scope) !== undefined ? tr("js.settings.override", ctx.shownValue(selectedInScope(entry, scope), entry.key)) :
        tr(entry.conditional ? "js.settings.value_conditional" : "js.settings.value_effective", ctx.shownValue(entry.value, entry.key));
      if (entry.layers.some(function (l) { return l.legacy && l.scope === scope; })) {
        noteText = tr("js.settings.legacy_tier");
      }
      drawer.append(el("span", "layer-drawer-note", noteText));
      return drawer;
    }

    function resetIconButton(cls, label, handler, hiddenPlaceholder) {
      var btn = button("reset-icon-btn reset-btn" + (cls ? " " + cls : "") + (hiddenPlaceholder ? " placeholder" : ""), "", handler);
      btn.title = label;
      btn.setAttribute("aria-label", label);
      btn.append(svgIcon("i-undo"));
      if (hiddenPlaceholder) {
        btn.disabled = true;
        btn.tabIndex = -1;
        btn.setAttribute("aria-hidden", "true");
      }
      return btn;
    }

    function originPillState(entry) {
      var scope = rowScope();
      var here = selectedInScope(entry, scope) !== undefined;
      var bucketSuffix = entry.selectors.harness && entry.selectors.harness !== "default" ? controls.bucketShort(entry.selectors.harness) : "";
      if (isTierUnconfigured(entry)) {
        return {
          text: tr("js.settings.tier.unconfigured"),
          style: "unset",
          title: tr("js.settings.tier.unconfigured_hint") + " · " + tr("js.settings.layers"),
          lock: scope === "builtin"
        };
      }
      if (scope === "builtin") {
        return {
          text: ctx.scopeName("builtin"),
          style: "lock",
          title: tr("js.settings.layers") + " · " + tr("js.settings.builtin_value", ctx.shownValue(entry.default, entry.key)),
          lock: true
        };
      }
      if (here) {
        var target = ctx.scopeName(scope) + (bucketSuffix ? " · " + bucketSuffix : "");
        return {
          text: target,
          style: shadowed(entry, scope) ? "shadowed" : "here",
          title: (shadowed(entry, scope) ? tr(entry.conditional ? "js.settings.shadow_conditional" : "js.settings.shadow", source(entry)) : tr("js.settings.override_scope", target)) + " · " + tr("js.settings.layers"),
          lock: false
        };
      }
      var srcLabel = entry.source_inherited ? tr("js.settings.inherited_session") : ctx.scopeName(entry.source_scope);
      if (entry.source_bucket && entry.source_bucket !== "default" && entry.source_bucket !== "*") {
        srcLabel += " · " + controls.bucketShort(entry.source_bucket);
      }
      return {
        text: srcLabel,
        style: shadowed(entry, scope) ? "shadowed" : "",
        title: tr(entry.conditional ? "js.settings.source_conditional" : "js.settings.source", source(entry)) + " · " + tr("js.settings.layers"),
        lock: false
      };
    }

    function provenance(entry, spec, canEdit, reset, onToggleLayer) {
      var node = el("div", "kprov");
      var id = entryID(entry);
      var st = originPillState(entry);
      var isOpen = openLayers.has(id);
      var drawerId = "layer-" + id.replace(/[^a-z0-9_-]+/gi, "-");
      var pill = button("origin-pill" + (st.style ? " " + st.style : ""), "", function () {
        if (openLayers.has(id)) openLayers.delete(id);
        else openLayers.add(id);
        var expanded = openLayers.has(id);
        pill.setAttribute("aria-expanded", String(expanded));
        onToggleLayer(expanded, drawerId);
      });
      if (st.lock) pill.append(svgIcon("i-lock"));
      pill.append(el("span", "lbl", st.text), el("span", "chev", isOpen ? "▴" : "▾"));
      pill.title = st.title;
      pill.setAttribute("aria-expanded", String(isOpen));
      pill.setAttribute("aria-controls", drawerId);
      pill.setAttribute("aria-label", st.text + " — " + tr("js.settings.layers"));
      pill.dataset.settingsOriginPill = "1";
      node.append(pill);

      var here = selectedInScope(entry, rowScope()) !== undefined;
      node.append(resetIconButton("", tr("js.settings.reset"), reset, !(here && canEdit)));
      return {node: node, drawerId: drawerId, isOpen: isOpen, pill: pill};
    }

    function localizedWarning(warning) {
      return tr(warning.code === "unverified_harness" ? "js.settings.warning.unverified_harness" : "js.settings.warning.generic");
    }

    function makeSubmit(entry, row, status, replace) {
      return async function (action, value) {
        if (row.getAttribute("aria-busy") === "true") return;
        var companion = isCompanionActive();
        var selection = rowSelection();
        var snapshot = getSnapshot();
        var hadFocus = row.contains(document.activeElement);
        var id = entryID(entry), operation = {key: entry.key, selectors: entry.selectors, action: action};
        if (action === "set") operation.value = value;
        row.setAttribute("aria-busy", "true");
        status.textContent = tr("js.settings.saving");
        status.className = "hint";
        var inputs = Array.from(row.querySelectorAll("input, select, textarea, button")).filter(function (node) {
          return !node.disabled;
        });
        inputs.forEach(function (node) { node.disabled = true; });
        var queued = false;
        try {
          var pending = !companion && extension.submit && extension.submit(operation, selection);
          var result = pending ? await pending :
            await ctx.request("/api/config/" + action, Object.assign({}, selection, {key: operation.key, selectors: operation.selectors, value: operation.value}));
          if (result.entry) {
            var affected = new Map((result.affected_entries || [result.entry]).map(item => [entryID(item), item]));
            snapshot.entries = snapshot.entries.map(item => affected.get(entryID(item)) || item);
            warnings.set(id, result.warnings || []);
            if (entry.key === "workflow.mode" && typeof ctx.refreshWorkflowModeSnapshot === "function") {
              try { await ctx.refreshWorkflowModeSnapshot(); } catch (_) { /* Keep updated entry on transient refresh failure. */ }
            }
            if ((entry.key === "dashboard.companion_level" || entry.key === "dashboard.companion_director" || entry.key === "dashboard.companion_stage_scene") && companion) {
              ctx.renderCounts();
              ctx.renderContent();
            } else {
              var activeEl = document.activeElement;
              var keepFocus = hadFocus && (!activeEl || activeEl === document.body || activeEl === document.documentElement || row.contains(activeEl));
              if (row.isConnected) replace(result.entry, keepFocus);
              refreshDependentRows(entry.key);
              ctx.renderCounts();
            }
            var bp = window.WsHarnessBinaryPicker;
            if (bp && typeof bp.isHarnessBinaryConfigKey === "function" && bp.isHarnessBinaryConfigKey(entry.key)) {
              if (window.WsSettingsCombobox && typeof window.WsSettingsCombobox.invalidateChoices === "function") {
                window.WsSettingsCombobox.invalidateChoices();
              }
              var acc = ctx.getAccount && ctx.getAccount();
              if (acc && typeof acc.refreshStatus === "function") acc.refreshStatus();
            }
            if (!companion && extension.onMutate) {
              var section = getActiveSection();
              extension.onMutate({
                section: section,
                list: content.querySelector(".klist"),
                entries: ctx.sectionEntries(section),
                bucketState: controls.bucketState,
                bucketTitle: controls.bucketTitle
              });
            }
          } else {
            queued = !!pending;
            status.textContent = "";
          }
        } catch (error) {
          status.className = "hint err";
          status.textContent = statusText(error.code);
        } finally {
          inputs.forEach(function (node) { node.disabled = queued && node.classList.contains("save-btn"); });
          row.removeAttribute("aria-busy");
          if (entry.key === preferences?.legacyKey) getPreferenceEditor()?.sync();
        }
      };
    }

    function refreshDependentRows(controllerKey) {
      var snapshot = getSnapshot();
      var existing = new Map();
      content.querySelectorAll(".krow").forEach(function (node) {
        if (node.dataset.configKey) existing.set(node.dataset.configKey, node);
      });
      for (var depSpec of catalog) {
        if (!depSpec.enabled_when || depSpec.enabled_when.key !== controllerKey) continue;
        var depEntry = snapshot && snapshot.entries && snapshot.entries.find(function (item) {
          return item.key === depSpec.key;
        });
        if (!depEntry) continue;
        var node = existing.get(depSpec.key);
        if (Boolean(node) !== ctx.matches(depEntry, depSpec)) {
          ctx.renderContent();
          return;
        }
        if (node) node.replaceWith((ctx.renderRow || controls.renderRow)(depEntry, depSpec));
      }
    }

    function rowReason(entry, spec) {
      var companion = isCompanionActive();
      var scope = rowScope();
      if (scope === "builtin") return "builtin_read_only";
      if (spec.control === "profile") return "profile_read_only";
      if (!companion && entry.disabled_reason) return entry.disabled_reason;
      if (!ctx.baseEditable(entry)) return scope === "repo" ? "repo_read_only" : "scope_unsupported";
      if (!ctx.enabledWhenMet(spec)) return (spec.enabled_when && spec.enabled_when.reason) || "dependency_unmet";
      return scope === "repo" ? "repo_read_only" : "scope_unsupported";
    }

    function reasonLabel(entry, spec) {
      return tr(reasons[rowReason(entry, spec)] || reasons.scope_unsupported);
    }

    function textInput(value, label, disabled, multiline) {
      var input = el(multiline ? "textarea" : "input", multiline ? "ta-inline" : "inp mono");
      if (!multiline) input.type = "text";
      input.value = value == null ? "" : value;
      input.setAttribute("aria-label", label);
      input.disabled = disabled;
      return input;
    }

    var controls = window.WsSettingsRowsControls.create({
      ctx: ctx,
      el: el,
      button: button,
      append: append,
      buckets: buckets,
      warnings: warnings,
      content: content,
      extension: extension,
      tr: tr,
      getSnapshot: getSnapshot,
      getScope: getScope,
      getSelection: getSelection,
      getActiveSection: getActiveSection,
      isCompanionActive: isCompanionActive,
      rowScope: rowScope,
      rowSelection: rowSelection,
      entryID: entryID,
      selected: selected,
      selectedInScope: selectedInScope,
      bucketName: bucketName,
      statusText: statusText,
      buildLayerDrawer: buildLayerDrawer,
      provenance: provenance,
      localizedWarning: localizedWarning,
      makeSubmit: makeSubmit,
      reasonLabel: reasonLabel,
      textInput: textInput,
      harnessDisabled: harnessDisabled,
      sessionHarness: sessionHarness
    });

    return {
      entryID: entryID,
      selected: selected,
      selectedGlobal: selectedGlobal,
      shadowed: shadowed,
      bucketName: bucketName,
      statusText: statusText,
      preferenceTarget: preferenceTarget,
      changePreferences: changePreferences,
      buildLayerDrawer: buildLayerDrawer,
      provenance: provenance,
      makeSubmit: makeSubmit,
      refreshDependentRows: refreshDependentRows,
      rowReason: rowReason,
      reasonLabel: reasonLabel,
      textInput: textInput,
      renderWarnings: controls.renderWarnings,
      rowClass: controls.rowClass,
      renderRow: controls.renderRow,
      group: controls.group,
      bucketShort: controls.bucketShort,
      bucketState: controls.bucketState,
      bucketTitle: controls.bucketTitle,
      bucketPicker: controls.bucketPicker,
      activeBucket: controls.activeBucket,
      submitConfig: controls.submitConfig,
      boundSubmit: controls.boundSubmit,
      renderKeyProvenance: controls.renderKeyProvenance
    };
  }

  // A completed snapshot is authoritative: omission means no live session.
  function sessionHarness(snapshot) {
    var h = snapshot && snapshot.session_harness;
    if (!h && !snapshot) {
      try {
        var id = new URLSearchParams(window.location.search).get("session");
        var row = id && window.parent !== window && window.parent.document.querySelector(".rail .rs.cur");
        if (row && row.getAttribute("data-rid") === id) {
          var badge = row.querySelector(".hb[data-h]") || window.parent.document.querySelector(".tph-id[data-h]");
          h = badge && badge.getAttribute("data-h");
        }
      } catch (error) { /* Ignore inaccessible parents. */ }
    }
    h = typeof h === "string" ? h.trim().toLowerCase() : "";
    return ["claude", "codex", "agy", "werk", "pi-rpc"].includes(h) ? h : "";
  }

  window.WsSettingsRows = { create: create, sessionHarness: sessionHarness };
})();
