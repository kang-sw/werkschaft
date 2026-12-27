// Dashboard settings row controls, row rendering, bucket picker, and config
// submission helpers extracted from dashboard-settings-rows.js.
(function () {
  "use strict";

  function create(deps) {
    var ctx = deps.ctx;
    var el = deps.el;
    var button = deps.button;
    var append = deps.append;
    var buckets = deps.buckets;
    var warnings = deps.warnings;
    var content = deps.content;
    var extension = deps.extension;
    var tr = deps.tr;
    var getSnapshot = deps.getSnapshot;
    var getScope = deps.getScope;
    var getSelection = deps.getSelection;
    var getActiveSection = deps.getActiveSection;
    var isCompanionActive = deps.isCompanionActive;
    var rowScope = deps.rowScope;
    var rowSelection = deps.rowSelection;
    var entryID = deps.entryID;
    var selected = deps.selected;
    var selectedInScope = deps.selectedInScope;
    var bucketName = deps.bucketName;
    var statusText = deps.statusText;
    var buildLayerDrawer = deps.buildLayerDrawer;
    var provenance = deps.provenance;
    var localizedWarning = deps.localizedWarning;
    var makeSubmit = deps.makeSubmit;
    var reasonLabel = deps.reasonLabel;
    var textInput = deps.textInput;
    var harnessDisabled = deps.harnessDisabled;
    var sessionHarness = deps.sessionHarness;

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
        // enforce can be stored but not chosen: name what it does today.
        if (entry.key === "prepare.mode" && value === "enforce") {
          var enforceHint = el("div", "inline-warn", tr("js.settings.prepare_mode.enforce_hint"));
          enforceHint.setAttribute("role", "status");
          enforceHint.dataset.prepareEnforceHint = "1";
          meta.append(enforceHint);
        }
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
      scalarControl: scalarControl,
      bindForm: bindForm,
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

  window.WsSettingsRowsControls = { create: create };
})();
