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
          entries: ctx.sectionEntries(activeSection), bucketState: bucketState, bucketTitle: bucketTitle});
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
        if (layer.bucket && layer.bucket !== entry.selectors.harness) from += " · " + bucketShort(layer.bucket);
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
      var bucketSuffix = entry.selectors.harness && entry.selectors.harness !== "default" ? bucketShort(entry.selectors.harness) : "";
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
        srcLabel += " · " + bucketShort(entry.source_bucket);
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
                bucketState: bucketState,
                bucketTitle: bucketTitle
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
        if (node) node.replaceWith((ctx.renderRow || renderRow)(depEntry, depSpec));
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

    function scalarControl(entry, spec, value, disabled) {
      var label = tr(spec.label);
      if (entry.key === "dashboard.companion_stage_scene_view") {
        var scene = getSnapshot()?.entries.find(function (item) { return item.key === "dashboard.companion_stage_scene"; });
        var views = window.WsCompanionScenes?.viewsFor(scene?.value) || [];
        var viewSelect = el("select", "sel");
        viewSelect.setAttribute("aria-label", label);
        viewSelect.disabled = disabled || !views.length;
        var resolved = views.find(function (v) { return v.id === value; }) || views[0];
        views.forEach(function (v) {
          var option = el("option", "", tr(v.labelKey));
          option.value = v.id;
          option.selected = v === resolved;
          viewSelect.append(option);
        });
        return { node: viewSelect, read: function () { return viewSelect.value; } };
      }
      if (spec.control === "toggle" && [true, false, "on", "off"].includes(value)) {
        var on = value === true || value === "on";
        var typedBoolean = entry.type === "boolean";
        var toggle = button("tg", "", function () {
          on = !on;
          display();
          toggle.dispatchEvent(new Event("input", {bubbles: true}));
        });
        var word = el("span", "tgl");
        function display() {
          toggle.setAttribute("aria-checked", String(on));
          word.textContent = tr(on ? "js.settings.on" : "js.settings.off");
        }
        toggle.setAttribute("role", "switch");
        toggle.setAttribute("aria-label", label);
        toggle.disabled = disabled;
        display();
        return {node: append(el("div", "ctl-row"), toggle, word), read: function () { return typedBoolean ? on : on ? "on" : "off"; }};
      }
      var choices = entry.enum || (spec.control === "toggle" && entry.type === "boolean" ? [true, false] : []);
      if (spec.control === "choice" && choices.length <= 3 && choices.includes(value)) {
        var current = value;
        var segment = el("div", "seg settings-choice");
        segment.setAttribute("role", "group");
        segment.setAttribute("aria-label", label);
        for (const choice of choices) {
          const option = button("", ctx.shownValue(choice, entry.key), function () {
            current = choice;
            for (const other of segment.children) other.setAttribute("aria-pressed", String(other === option));
            segment.dispatchEvent(new Event("input", {bubbles: true}));
          });
          option.dataset.settingsOption = String(choice);
          option.disabled = disabled;
          option.setAttribute("aria-pressed", String(choice === current));
          segment.append(option);
        }
        return {node: segment, read: function () { return current; }};
      }
      if (choices.length) {
        var select = el("select", "sel mono");
        select.setAttribute("aria-label", label);
        select.disabled = disabled;
        if (!choices.includes(value)) {
          var unknown = el("option", "", ctx.shownValue(value, entry.key));
          unknown.selected = true;
          unknown.disabled = true;
          select.append(unknown);
        }
        for (var option of choices) {
          var choice = el("option", "", ctx.shownValue(option, entry.key));
          choice.value = String(option);
          choice.selected = option === value;
          select.append(choice);
        }
        return {node: select, read: function () { return choices.find(function (choice) { return String(choice) === select.value; }); }};
      }
      var input = textInput(value, label, disabled, spec.control === "textarea" || spec.control === "prompt");
      if (spec.control === "threshold") input.placeholder = "70% · 200k · 70%|200k";
      if (spec.control === "number" && (value == null || value === "" || Number.isSafeInteger(Number(value)))) {
        if (window.WsNumericInput && typeof window.WsNumericInput.attach === "function") {
          var numOpts = {
            value: value == null || value === "" ? null : Number(value),
            allowEmpty: value == null || value === "",
            submitFormOnEnter: true,
            onCommit: function () {
              input.dispatchEvent(new Event("change", {bubbles: true}));
            }
          };
          if (entry.minimum !== undefined) numOpts.min = entry.minimum;
          if (entry.maximum !== undefined) numOpts.max = entry.maximum;
          window.WsNumericInput.attach(input, numOpts);
        } else {
          input.type = "text";
          input.inputMode = "numeric";
          input.autocomplete = "off";
          input.spellcheck = false;
        }
      }
      var node = input;
      if (spec.unit) node = append(el("div", "ctl-row has-unit"), input, el("span", "unit", tr(spec.unit)));
      return {node: node, read: function () {
        if (spec.control !== "number") return input.value;
        var n = window.WsNumericInput && typeof window.WsNumericInput.parseIntStrict === "function"
          ? window.WsNumericInput.parseIntStrict(input.value)
          : (input.value.trim() === "" ? null : Number(input.value));
        if (n === null || !Number.isSafeInteger(n) ||
            (entry.minimum !== undefined && n < entry.minimum) || (entry.maximum !== undefined && n > entry.maximum)) return undefined;
        return entry.type === "integer" ? n : String(n);
      }};
    }

    function bindForm(form, control, read, submit, status) {
      var save = el("button", "save-btn", tr("js.settings.save"));
      save.type = "submit";
      save.disabled = true;
      control.append(save);
      form.addEventListener("input", function () { save.disabled = false; });
      form.addEventListener("change", function () { save.disabled = false; });
      form.addEventListener("submit", function (event) {
        event.preventDefault();
        if (save.disabled) return;
        var value = read();
        if (value === undefined) {
          status.className = "hint err";
          status.textContent = tr("js.settings.error.invalid_request");
          return;
        }
        submit("set", value);
      });
    }

    function renderWarnings(entry) {
      return (warnings.get(entryID(entry)) || []).map(function (warning) {
        var node = el("div", "inline-warn", localizedWarning(warning));
        node.setAttribute("role", "status");
        return node;
      });
    }

    function rowClass(entry, canEdit) {
      return (selectedInScope(entry, rowScope()) !== undefined ? " overridden" : "") + (!canEdit ? " disabled" : "");
    }

    function renderRow(entry, spec) {
      var companion = isCompanionActive();
      var scope = rowScope();
      var selection = rowSelection();
      var activeSection = getActiveSection();
      var canEdit = ctx.editable(entry, spec);
      var row = el("article", "srow krow" + (spec.control === "textarea" ? " srow-multiline" : "") + rowClass(entry, canEdit));
      row.dataset.configKey = entry.key;
      var ctlWrap = el("div", "kctl-wrap");
      var form = el("form", "kctl");
      var status = el("span", "hint");
      status.setAttribute("role", "status");
      var submit = makeSubmit(entry, row, status, function (fresh, moveFocus) {
        var updated = renderRow(fresh, spec);
        if (moveFocus) {
          updated.tabIndex = -1;
          row.replaceWith(updated);
          updated.focus({preventScroll: true});
        } else row.replaceWith(updated);
      });
      var bucket = entry.selectors.harness;
      var keySuffix = bucket ? (bucket === "*" ? (entry.key.startsWith("compaction.") ? "" : ".all") : "." + bucket) : "";
      var label = append(el("div", "klabel-line"), el("span", "klabel", tr(spec.label)), el("code", "skey", entry.key + keySuffix));
      if (spec.selectors.includes("harness")) {
        label.append(el("span", "tag bucket", tr(activeSection === "compaction" ? "js.settings.layer_major_tag" : "js.settings.bucket.tag")));
      }
      if (!canEdit) label.append(el("span", "tag lock", reasonLabel(entry, spec)));
      var meta = append(el("div", "kmeta"), label, el("p", "kdesc", tr(spec.description)));
      if (entry.key === "workflow.mode" && window.WsWorkflowModeUI && typeof window.WsWorkflowModeUI.renderWorkflowModeSummary === "function") {
        var modeSnap = typeof ctx.getEffectiveWorkflowSnapshot === "function" ? ctx.getEffectiveWorkflowSnapshot() : getSnapshot();
        var modeSummary = window.WsWorkflowModeUI.renderWorkflowModeSummary({
          snapshot: modeSnap,
          entry: entry,
          scope: scope,
          scopeName: ctx.scopeName,
          t: tr,
          doc: document
        });
        if (modeSummary) meta.append(modeSummary);
      }
      if (spec.selectors.includes("harness") && activeSection !== "compaction") {
        var choices = group(entry.key);
        meta.append(append(el("div", "bucket-bar"), el("span", "blbl", tr("js.settings.bucket.label")), bucketPicker(entry.key, choices, "seg bucket-seg")));
      }
      meta.append(...renderWarnings(entry));
      var value = scope === "builtin" ? entry.default : selectedInScope(entry, scope);
      if (value === undefined) value = entry.value;
      if (!companion && extension.value) value = extension.value(entry, selection, value);
      if (spec.control === "profile") {
        form.append(el("span", "hint", tr("js.settings.profile_inspection")));
      } else if (spec.control === "harness_instructions") {
        var hiHost = el("div", "settings-harness-instructions");
        form.append(hiHost);
        var hiUrl = document.querySelector("[data-settings-view]")?.dataset.settingsHarnessInstructionsModule;
        if (hiUrl) {
          import(hiUrl).then(function (mod) {
            if (!hiHost.isConnected) return;
            mod.mountHarnessInstructionsSettings({
              host: hiHost,
              scope: scope,
              tr: tr,
              request: ctx.request,
              statusText: statusText
            });
          }).catch(function () {
            if (hiHost.isConnected) hiHost.append(el("p", "hint err", tr("js.settings.harness_instructions.load_failed")));
          });
        }
      } else {
        var field = scalarControl(entry, spec, value, !canEdit);
        form.append(field.node);
        if (canEdit) bindForm(form, form, field.read, submit, status);
      }
      ctlWrap.append(form, status);

      var drawerNode = null;
      function syncDrawer(expanded, drawerId) {
        prov.pill.querySelector(".chev").textContent = expanded ? "▴" : "▾";
        if (expanded) {
          if (!drawerNode) drawerNode = buildLayerDrawer(entry, spec, drawerId);
          drawerNode.hidden = false;
          if (!drawerNode.isConnected) row.append(drawerNode);
        } else if (drawerNode) {
          drawerNode.hidden = true;
        }
      }
      var prov = provenance(entry, spec, canEdit, function () { submit("reset"); }, syncDrawer);
      var rail = append(el("div", "sctl-rail"), ctlWrap, prov.node);
      row.append(meta, rail);
      if (prov.isOpen) syncDrawer(true, prov.drawerId);

      if (!companion && extension.renderRow) extension.renderRow({
        entry: entry, spec: spec, selection: selection, row: row,
        control: form, form: form, submit: submit, editable: canEdit,
        syncDrawer: function () {
          if (drawerNode && drawerNode.isConnected) {
            var fresh = buildLayerDrawer(entry, spec, prov.drawerId);
            fresh.hidden = drawerNode.hidden;
            drawerNode.replaceWith(fresh);
            drawerNode = fresh;
          }
        }
      });
      if (entry.key === "computer_use.gotto_hando_path") {
        import("/computer-use.mjs").then(function (mod) {
          mod.mountComputerUseSettings({ host: meta, tr: tr, override: function () {
            var current = getSnapshot().entries.find(function (e) { return e.key === entry.key; });
            return current && typeof current.value === "string" ? current.value : "";
          } });
        }).catch(function () { meta.append(el("p", "hint", tr("js.computer_use.failed"))); });
      }
      return row;
    }

    function group(key) {
      return getSnapshot().entries.filter(function (entry) { return entry.key === key; });
    }

    function harnessChoices(entries) {
      var order = ["*", "default", "claude", "codex", "agy", "werk", "pi-rpc"];
      return [...new Set(entries.map(function (entry) { return entry.selectors.harness; }).filter(function (h) {
        return Boolean(h) && !harnessDisabled(h);
      }))].sort(function (a, b) {
        return (order.indexOf(a) + order.length + 1) % (order.length + 1) - (order.indexOf(b) + order.length + 1) % (order.length + 1);
      });
    }

    function activeBucket(key, entries) {
      var choices = harnessChoices(entries), active = buckets.get(key);
      if (choices.includes(active)) return active;
      var h = sessionHarness(getSnapshot());
      var saved = entries.some(function (entry) {
        return entry.selectors.harness === h && entry.layers.some(function (layer) {
          return layer.scope !== "builtin" && layer.selected !== undefined;
        });
      });
      return choices.includes(h) && saved ? h : choices[0];
    }

    function bucketShort(name) {
      if (name === "*" || name === "all") return "*";
      return bucketName(name);
    }

    function bucketState(entries) {
      var scope = getScope();
      var selection = getSelection();
      if (scope === "repo" && extension.hasDraft && entries.some(function (e) { return extension.hasDraft(e, selection); })) {
        return {kind: "draft", scopes: ["repo"]};
      }
      if (scope !== "builtin" && entries.some(function (e) { return selected(e) !== undefined; })) {
        return {kind: "own", scopes: [scope]};
      }
      var other = [];
      for (var e of entries) {
        for (var layer of e.layers) {
          if (layer.scope !== "builtin" && layer.scope !== scope && layer.selected !== undefined && !other.includes(layer.scope)) {
            other.push(layer.scope);
          }
        }
      }
      return other.length ? {kind: "other", scopes: other} : {kind: "none", scopes: []};
    }

    function bucketTitle(choice, st) {
      var base = choice === "*" ? tr("js.settings.bucket.common") : bucketName(choice);
      if (st.kind === "draft") return base + " · " + tr("js.settings.proposal.queued");
      if (st.kind === "own" || st.kind === "other") {
        return base + " · " + tr("js.settings.bucket.overridden_in", st.scopes.map(ctx.scopeName).join(", "));
      }
      return base;
    }

    function bucketPicker(key, entries, cls) {
      var strip = el("div", cls || "seg bucket-seg"), choices = harnessChoices(entries), active = activeBucket(key, entries);
      strip.setAttribute("role", "group");
      strip.setAttribute("aria-label", tr("js.settings.bucket.label"));
      choices.forEach(function (choice) {
        var matching = entries.filter(function (entry) { return entry.selectors.harness === choice; });
        var st = bucketState(matching);
        var node = button("", bucketShort(choice), function () {
          buckets.set(key, choice);
          ctx.renderContent();
          var match = Array.from(content.querySelectorAll("[data-settings-bucket]")).find(function (other) {
            return other.dataset.settingsBucket === choice && other.dataset.bucketKey === key;
          });
          if (match) match.focus({preventScroll: true});
        });
        node.dataset.settingsBucket = choice;
        node.dataset.bucketKey = key;
        node.setAttribute("aria-pressed", String(choice === active));
        node.title = bucketTitle(choice, st);
        if (st.kind !== "none") {
          node.dataset.bucketOverride = st.kind;
          var dot = el("span", "bdot " + st.kind);
          dot.setAttribute("aria-hidden", "true");
          node.append(dot);
        }
        strip.append(node);
      });
      return strip;
    }

    function submitContext() {
      var sel = rowSelection();
      return {
        companion: isCompanionActive(),
        selection: {
          scope: sel.scope,
          target: sel.target,
          context: sel.context ? Object.assign({}, sel.context) : {}
        }
      };
    }

    function boundSubmit() {
      var captured = submitContext();
      return function (key, formatted, item) {
        return submitConfig(item.entry, "set", formatted, captured);
      };
    }

    async function submitConfig(entry, action, value, submitCtx) {
      var companion = submitCtx ? !!submitCtx.companion : isCompanionActive();
      var selection = (submitCtx && submitCtx.selection) || rowSelection();
      var snapshot = getSnapshot();
      var operation = { key: entry.key, selectors: entry.selectors || {}, action: action };
      if (action === "set") operation.value = value;
      var pending = !companion && extension.submit && extension.submit(operation, selection);
      var result = pending ? await pending :
        await ctx.request("/api/config/" + action, Object.assign({}, selection, {
          key: operation.key, selectors: operation.selectors, value: operation.value
        }));
      if (result && result.entry) {
        var affected = new Map((result.affected_entries || [result.entry]).map(function (item) { return [entryID(item), item]; }));
        snapshot.entries = snapshot.entries.map(function (item) { return affected.get(entryID(item)) || item; });
        warnings.set(entryID(entry), result.warnings || []);
        if (entry.key === "workflow.mode" && typeof ctx.refreshWorkflowModeSnapshot === "function") {
          try { await ctx.refreshWorkflowModeSnapshot(); } catch (_) { /* Keep updated entry on transient refresh failure. */ }
        }
        ctx.renderCounts();
        ctx.renderContent();
        if (!companion && extension.onMutate) {
          var section = getActiveSection();
          extension.onMutate({
            section: section,
            list: content.querySelector(".klist"),
            entries: ctx.sectionEntries(section),
            bucketState: bucketState,
            bucketTitle: bucketTitle
          });
        }
      }
      return result;
    }

    function renderKeyProvenance(entry, spec) {
      var canEdit = ctx.editable(entry, spec);
      var drawerNode = null;
      function syncDrawer(expanded, drawerId) {
        prov.pill.querySelector(".chev").textContent = expanded ? "▴" : "▾";
        if (expanded) {
          if (!drawerNode) drawerNode = buildLayerDrawer(entry, spec, drawerId);
          drawerNode.hidden = false;
          if (!drawerNode.isConnected) {
            var host = prov.node.closest("[data-config-key], .cs-group");
            if (host) {
              var groupHead = host.classList.contains("cs-group") ? host.querySelector(":scope > .cs-group-head") : null;
              if (groupHead) groupHead.after(drawerNode);
              else host.append(drawerNode);
            }
          }
        } else if (drawerNode) {
          drawerNode.hidden = true;
        }
      }
      var prov = provenance(entry, spec, canEdit, function () {
        submitConfig(entry, "reset", "");
      }, syncDrawer);
      if (prov.isOpen) {
        drawerNode = buildLayerDrawer(entry, spec, prov.drawerId);
        drawerNode.hidden = false;
      }
      return { node: prov.node, drawer: drawerNode };
    }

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
      renderWarnings: renderWarnings,
      rowClass: rowClass,
      renderRow: renderRow,
      group: group,
      bucketShort: bucketShort,
      bucketState: bucketState,
      bucketTitle: bucketTitle,
      bucketPicker: bucketPicker,
      activeBucket: activeBucket,
      submitConfig: submitConfig,
      boundSubmit: boundSubmit,
      renderKeyProvenance: renderKeyProvenance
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
