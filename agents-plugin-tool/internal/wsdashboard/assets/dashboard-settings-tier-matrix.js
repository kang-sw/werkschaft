(function () {
  "use strict";

  var tierHarnessOrder = ["claude", "codex", "agy", "werk", "pi-rpc"];
  var tierLabels = {
    name: "js.settings.tier.name",
    backend: "js.settings.tier.backend",
    model: "js.settings.tier.model",
    effort: "js.settings.tier.effort",
    source: "js.settings.tier.source"
  };

  // agent.tier_aliases is deprecated in favor of agent.tier_routing: its
  // catalog row has the deprecated surface, so no tab renders a control or
  // counts it. A stored (non-builtin) value surfaces only here, as a banner
  // on the tier routing page that clears it.
  var tierAliasesKey = "agent.tier_aliases";

  function create(ctx) {
    var el = ctx.el;
    var button = ctx.button;
    var append = ctx.append;
    var buckets = ctx.buckets;
    var rowControls = new Map();
    var unsubscribeReload;
    var generation = 0;
    var liveDisabled = null;
    var liveUpdater = null;

    function disposeRow(group) {
      var controls = rowControls.get(group);
      if (!controls) return;
      rowControls.delete(group);
      controls.forEach(function (control) { control.dispose(); });
    }

    function dispose() {
      generation++;
      liveUpdater = null;
      accountDocs.forEach(function (doc) {
        if (doc && typeof doc.removeEventListener === "function") doc.removeEventListener("ws-account-changed", onAccountChanged);
      });
      rowControls.forEach(function (_, group) { disposeRow(group); });
      if (unsubscribeReload) unsubscribeReload();
      unsubscribeReload = null;
    }

    function tr() {
      return ctx.tr ? ctx.tr.apply(null, arguments) : window.wsT.apply(window, arguments);
    }

    function normalizeDisabled(names) {
      var out = [];
      (Array.isArray(names) ? names : []).forEach(function (item) {
        var name = String(item == null ? "" : item).trim().toLowerCase();
        if (name && out.indexOf(name) < 0) out.push(name);
      });
      return out;
    }
    function snapshotDisabled() {
      var snapshot = getSnapshot();
      var entries = snapshot && Array.isArray(snapshot.entries) ? snapshot.entries : null;
      if (!entries) return null;
      for (var i = 0; i < entries.length; i++) {
        var entry = entries[i];
        if (!entry || entry.key !== "agent.disabled_harnesses") continue;
        var raw = entry.value;
        if (raw && typeof raw === "object" && !Array.isArray(raw)) raw = raw.value;
        if (Array.isArray(raw)) return normalizeDisabled(raw);
        return normalizeDisabled(String(raw == null ? "" : raw).split(","));
      }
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
    function harnessTarget(name) {
      if (window.WsTierModel && window.WsTierModel.harnessTarget) return window.WsTierModel.harnessTarget(name);
      var s = String(name || "").trim().toLowerCase();
      return s === "pi" ? "werk" : s;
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
      if (typeof liveUpdater === "function") liveUpdater();
    }
    accountDocs.forEach(function (doc) {
      if (doc && typeof doc.addEventListener === "function") doc.addEventListener("ws-account-changed", onAccountChanged);
    });

    function getScope() { return ctx.getScope ? ctx.getScope() : ctx.scope; }
    function getSelection() { return ctx.getSelection ? ctx.getSelection() : ctx.selection; }
    function getSnapshot() { return ctx.getSnapshot ? ctx.getSnapshot() : ctx.snapshot; }
    function getAccount() { return ctx.getAccount ? ctx.getAccount() : ctx.account; }
    function getFocusedTierProvider() { return ctx.getFocusedTierProvider ? ctx.getFocusedTierProvider() : ""; }
    function setFocusedTierProvider(v) { if (ctx.setFocusedTierProvider) ctx.setFocusedTierProvider(v); }

    function currentSessionHarness() {
      return window.WsSettingsRows.sessionHarness(getSnapshot());
    }

    function tierHarnessChoices(entries) {
      var seen = new Set(entries.map(function (entry) { return entry.selectors.harness; }).filter(function (h) {
        return h && h !== "default" && !harnessDisabled(h);
      }));
      return tierHarnessOrder.filter(function (h) { return seen.has(h); }).concat(
        [...seen].filter(function (h) { return !tierHarnessOrder.includes(h); }).sort()
      );
    }

    function activeTierBucket(entries) {
      var choices = tierHarnessChoices(entries);
      var active = buckets.get("agents.tier");
      if (choices.includes(active)) return active;
      var sessionH = currentSessionHarness();
      if (sessionH && choices.includes(sessionH)) return sessionH;
      return choices[0] || "";
    }

    function isTierUnconfigured(entry) {
      if (!entry || entry.key !== "agents.tier") return false;
      var scope = getScope();
      var val = scope === "builtin" ? entry.default : (ctx.rows.selected(entry) ?? entry.value);
      return !val || (!val.backend && !val.model);
    }

    function tierHarnessSummary(harness, entries) {
      var scope = getScope();
      var matching = entries.filter(function (entry) { return entry.selectors.harness === harness; });
      var ownCount = 0;
      var otherScopes = [];
      var otherCount = 0;
      var allUnset = matching.length > 0;
      var models = [];
      var cb = window.WsSettingsCombobox;
      for (var entry of matching) {
        if (!isTierUnconfigured(entry)) allUnset = false;
        var val = scope === "builtin" ? entry.default : (ctx.rows.selected(entry) ?? entry.value);
        if (val && val.model) {
          var modelText = cb ? cb.modelKey(val.model, val.provider) : val.model;
          if (modelText && !models.includes(modelText)) models.push(modelText);
        }
        if (scope !== "builtin" && ctx.rows.selected(entry) !== undefined) {
          ownCount++;
        } else {
          var hasOther = false;
          for (var layer of entry.layers) {
            if (layer.scope !== "builtin" && layer.scope !== scope && layer.selected !== undefined) {
              hasOther = true;
              if (!otherScopes.includes(layer.scope)) otherScopes.push(layer.scope);
            }
          }
          if (hasOther) otherCount++;
        }
      }
      var badgeKind = "builtin";
      var badgeText = tr("js.settings.builtin_title");
      var overrideCount = ownCount > 0 ? ownCount : otherCount;
      var overrideScopes = ownCount > 0 ? [scope] : otherScopes;
      if (overrideCount > 0) {
        badgeKind = "ov";
        badgeText = overrideScopes.length === 1
          ? tr("js.settings.tier.badge_overrides", ctx.scopeName(overrideScopes[0]), overrideCount)
          : tr("js.settings.tier.badge_overrides_multi", overrideCount);
      } else if (allUnset) {
        badgeKind = "unset";
        badgeText = tr("js.settings.tier.unconfigured");
      }
      return {
        badgeKind: badgeKind,
        badgeText: badgeText,
        overrideCount: overrideCount,
        overrideScopes: overrideScopes,
        allUnset: allUnset,
        modelsText: models.length ? models.join(" · ") : tr("js.settings.tier.model_required")
      };
    }

    function legacyDefaultOverrides(entries) {
      var items = [];
      for (var entry of entries) {
        if (entry.selectors.harness !== "default") continue;
        for (var layer of entry.layers) {
          if (layer.scope === "builtin" || layer.selected === undefined) continue;
          items.push({
            entry: entry,
            tier: entry.selectors.tier,
            scope: layer.scope,
            value: layer.selected
          });
        }
      }
      return items;
    }

    function formatLegacyOverride(item) {
      var val = item.value || {};
      var target = [val.backend, val.model].filter(Boolean).join(" / ") || ctx.shownValue(val, item.entry.key);
      return item.tier + " → " + target + " (" + ctx.scopeName(item.scope) + ")";
    }

    function tierRow(entry, spec, onMutated) {
      var scope = getScope();
      var account = getAccount();
      var rows = ctx.rows;
      var canEdit = ctx.editable(entry, spec), group = el("tbody", "tier-entry" + rows.rowClass(entry, canEdit));
      group.dataset.configKey = entry.key;
      group.dataset.settingsTier = entry.selectors.tier;
      var unset = isTierUnconfigured(entry);
      if (unset) group.dataset.tierUnconfigured = "1";
      var row = el("tr", "tier-main-row"), secondary = el("tr", "tier-secondary");
      var cell = el("td", "tname", entry.selectors.tier);
      var fields = ["backend", "model", "effort"];
      var value = (scope === "builtin" ? entry.default : rows.selected(entry) ?? entry.value) || {};
      var combos = {};
      var cb = window.WsSettingsCombobox;
      function backend() {
        return inputs[0].value.trim().toLowerCase() || entry.selectors.harness;
      }
      var inputs = fields.map(function (field) {
        var input = rows.textInput(field === "model" ? cb.modelKey(value.model, value.provider) : value[field], entry.selectors.tier + " · " + tr(tierLabels[field]), !canEdit);
        if (unset) {
          if (field === "backend") input.placeholder = entry.selectors.harness;
          else if (field === "model") {
            input.placeholder = tr("js.settings.tier.unset_model_placeholder");
            input.classList.add("is-unset");
          } else if (field === "effort") input.placeholder = "—";
        }
        return input;
      });
      fields.forEach(function (field, i) {
        var input = inputs[i];
        var combo = cb.attach(input, field === "model" ? { modelHarness: backend } : {
          getOptions: function () {
            if (field === "backend") return cb.backendOptions();
            return cb.effortOptions(backend(), inputs[1].value.trim(), value.provider, input.value);
          }
        });
        combos[field] = combo;
        row.append(el("td"));
        row.lastChild.append(combo.node);
      });
      rowControls.set(group, Object.values(combos));
      inputs[0].addEventListener("input", function () {
        combos.model.refresh();
        combos.effort.refresh();
      });
      inputs[1].addEventListener("input", function () { combos.effort.refresh(); });
      row.prepend(cell);
      if (account && entry.selectors.harness === "werk") {
        var remedy = el("div", "account-tier-remedy");
        var modelCell = row.children[2];
        modelCell.append(remedy);
        function syncProvider() {
          var focusedTierProvider = getFocusedTierProvider();
          var model = cb.modelSelection(inputs[1].value, value.provider);
          var provider = backend() === "werk" && model.model ? model.provider || "openrouter" : "";
          remedy.dataset.accountTierProvider = provider;
          ctx.syncAccountRemedy(remedy);
          var highlighted = !!focusedTierProvider && (provider === focusedTierProvider ||
            focusedTierProvider === "local" && provider.startsWith("local/"));
          row.classList.toggle("account-focus", highlighted);
          if (highlighted) row.tabIndex = -1;
          else row.removeAttribute("tabindex");
        }
        inputs[0].addEventListener("input", syncProvider);
        inputs[1].addEventListener("input", syncProvider);
        syncProvider();
      }
      var status = el("span", "hint");
      status.setAttribute("role", "status");
      var submit = rows.makeSubmit(entry, group, status, function (fresh) {
        disposeRow(group);
        group.replaceWith(tierRow(fresh, spec, onMutated));
        if (onMutated) onMutated();
      });
      var layerTr = null;
      function syncTierDrawer(expanded, drawerId) {
        prov.pill.querySelector(".chev").textContent = expanded ? "▴" : "▾";
        if (expanded) {
          if (!layerTr) {
            layerTr = el("tr", "layer-tr");
            var td = el("td");
            td.colSpan = 5;
            td.append(rows.buildLayerDrawer(entry, spec, drawerId));
            layerTr.append(td);
          }
          layerTr.hidden = false;
          if (!layerTr.isConnected) row.after(layerTr);
        } else if (layerTr) {
          layerTr.hidden = true;
        }
      }
      var prov = rows.provenance(entry, spec, canEdit, function () { submit("reset"); }, syncTierDrawer);
      var provCell = el("div", "tier-prov-cell");
      var save = null;
      function syncSecondary() {
        secondary.hidden = !status.textContent && !secondary.querySelector(".inline-warn");
      }
      if (canEdit) {
        save = button("save-btn", tr("js.settings.save"), function () {
          var next = Object.fromEntries(fields.map(function (field, i) { return [field, inputs[i].value]; }));
          var selection = cb.modelSelection(next.model, value.provider);
          if (entry.selectors.harness !== "werk" || backend() !== "werk") selection.provider = "";
          Object.assign(next, selection);
          submit("set", next).then(syncSecondary, syncSecondary);
        });
        save.disabled = true;
        group.addEventListener("input", function () {
          save.disabled = false;
        });
        provCell.append(save);
      }
      provCell.append(prov.node);
      row.append(append(el("td"), provCell));

      var actions = append(el("td"), status, ...rows.renderWarnings(entry));
      actions.colSpan = 5;
      secondary.append(actions);
      syncSecondary();
      group.append(row);
      if (prov.isOpen) syncTierDrawer(true, prov.drawerId);
      group.append(secondary);
      return group;
    }

    // Header "Reload Models" button; shares one in-flight request and state with Tier Routing.
    function reloadModelsButton() {
      var cb = window.WsSettingsCombobox;
      var btn = button("btn ghost tier-reload-models", tr("js.settings.tier_routing.reload_models"), function () {
        if (cb && cb.reloadModels) cb.reloadModels();
      });
      btn.dataset.tierMatrixReloadModels = "1";
      function sync(state) {
        var key = "js.settings.tier_routing.reload_models";
        if (state === "loading" || state === "success" || state === "error") key += "." + state;
        btn.textContent = tr(key);
        btn.title = tr(state ? key : key + "_hint");
        btn.disabled = state === "loading";
        if (state === "loading") btn.setAttribute("aria-busy", "true");
        else btn.removeAttribute("aria-busy");
      }
      if (!cb || !cb.reloadModels) { btn.disabled = true; return btn; }
      btn.title = tr("js.settings.tier_routing.reload_models_hint");
      // A fresh render mirrors an in-flight refresh, otherwise starts idle.
      sync(cb.modelReloadState() === "loading" ? "loading" : "");
      if (cb.onModelReload) unsubscribeReload = cb.onModelReload(sync, function () {
        return !btn.isConnected;
      });
      return btn;
    }

    function renderTier(entries, spec) {
      var scope = getScope();
      var selection = getSelection();
      var rows = ctx.rows;
      var wrapper = el("div", "tier-section");
      var rendered = generation;
      var currentEntries = function () { return rows.group(spec.key); };
      var choices = tierHarnessChoices(entries);
      var active = activeTierBucket(entries);
      var sessionH = currentSessionHarness();
      var card = el("div", "sgroup tier-group" + (!entries.some(function (e) { return ctx.editable(e, spec); }) ? " disabled" : ""));
      var headingLine = append(el("div", "klabel-line"), el("b", "klabel", tr(spec.label)),
        el("code", "skey", spec.key), el("span", "tag bucket", tr("js.settings.bucket.tag")));
      var firstVisible = entries.find(function (entry) { return entry.selectors.harness === active && ctx.matches(entry, spec); });
      if (firstVisible && !ctx.editable(firstVisible, spec)) {
        headingLine.append(el("span", "tag lock", rows.reasonLabel(firstVisible, spec)));
      }
      var heading = append(el("div", "kmeta"), headingLine, el("p", "kdesc", tr(spec.description)));

      var tabBar = el("div", "tier-htabs");
      tabBar.setAttribute("role", "tablist");
      tabBar.setAttribute("aria-label", tr("js.settings.tier.harness_select"));
      var tabNodes = new Map();

      function buildTabs() {
        tabNodes.clear();
        tabBar.replaceChildren();
        choices.forEach(function (choice) {
          var badgeEl = el("span", "tier-htab-badge");
          var subEl = el("div", "tier-htab-sub");
          var hBadge = el("span", "hb");
          hBadge.dataset.h = choice;
          hBadge.setAttribute("aria-hidden", "true");
          var tab = button("tier-htab", "", function () {
            if (choice === active) return;
            active = choice;
            setFocusedTierProvider("");
            buckets.set(spec.key, choice);
            syncTabSelection();
            syncActiveBar();
            syncTable();
          });
          tab.setAttribute("role", "tab");
          tab.dataset.bucketKey = spec.key;
          tab.dataset.settingsBucket = choice;
          tab.append(
            append(el("div", "tier-htab-top"), append(el("span", "tier-htab-id"), hBadge, rows.bucketName(choice)), badgeEl),
            subEl
          );
          tabNodes.set(choice, { tab: tab, badge: badgeEl, sub: subEl });
          tabBar.append(tab);
        });
      }
      function refreshTabs() {
        buildTabs();
        choices.forEach(syncTabCard);
        syncTabSelection();
      }
      buildTabs();

      var reload = reloadModelsButton();
      var top = append(el("div", "tier-group-head"), append(el("div", "tier-head-top"), heading, reload), tabBar);
      var activeBar = el("div", "tier-active-bar");
      var activeBarBadge = el("span", "hb");
      activeBarBadge.setAttribute("aria-hidden", "true");
      var activeBarTitle = el("strong", "");
      var activeBarNote = el("span", "tier-active-note");
      activeBar.append(append(el("span", "tier-active-title"), activeBarBadge, activeBarTitle), activeBarNote);

      var table = el("table", "tier-tbl");
      var colgroup = el("colgroup");
      ["78px", "120px", "", "108px", "232px"].forEach(function (w) {
        var col = el("col");
        if (w) col.style.width = w;
        colgroup.append(col);
      });
      var headers = ["name", "backend", "model", "effort", "source"].map(function (key) {
        var th = el("th", "", tr(tierLabels[key]));
        th.scope = "col";
        return th;
      });
      table.append(colgroup, append(el("thead"), append(el("tr"), ...headers)));

      function syncTabCard(choice) {
        var refs = tabNodes.get(choice);
        if (!refs) return;
        var sum = tierHarnessSummary(choice, currentEntries());
        refs.badge.className = "tier-htab-badge " + sum.badgeKind;
        refs.badge.textContent = sum.badgeText;
        refs.sub.textContent = sum.modelsText;
        refs.sub.title = sum.modelsText;
      }

      function syncTabSelection() {
        tabNodes.forEach(function (refs, choice) {
          refs.tab.setAttribute("aria-selected", String(choice === active));
        });
      }

      function syncActiveBar() {
        if (!active) {
          activeBar.hidden = true;
          return;
        }
        activeBar.hidden = false;
        activeBarBadge.dataset.h = active;
        activeBarTitle.textContent = tr("js.settings.tier.matrix_title", rows.bucketName(active));
        var sum = tierHarnessSummary(active, currentEntries());
        var parts = [];
        if (sessionH && sessionH === active) parts.push(tr("js.settings.tier.current_session"));
        if (sum.allUnset) {
          parts.push(tr("js.settings.tier.unconfigured_hint"));
        } else if (sum.overrideCount > 0) {
          parts.push(tr("js.settings.tier.overrides_active", sum.overrideScopes.map(ctx.scopeName).join(", "), sum.overrideCount));
        } else {
          parts.push(tr("js.settings.tier.builtin_active"));
        }
        activeBarNote.textContent = parts.join(" · ");
      }

      function onTierMutated() {
        syncTabCard(active);
        syncActiveBar();
        syncLegacyBanner();
      }

      function syncTable() {
        // Clearing legacy overrides can finish after the section changed.
        if (rendered !== generation) return;
        var account = getAccount();
        if (account && active === "werk") account.ensureEndpoints();
        Array.from(table.querySelectorAll("tbody")).forEach(function (tb) {
          disposeRow(tb);
          tb.remove();
        });
        var visible = currentEntries().filter(function (entry) {
          return entry.selectors.harness === active && ctx.matches(entry, spec);
        });
        visible.forEach(function (entry) {
          table.append(tierRow(entry, spec, onTierMutated));
        });
      }

      function legacyClearTarget(itemScope) {
        return rows.preferenceTarget(itemScope);
      }

      var legacyBanner = null;
      function syncLegacyBanner() {
        var items = legacyDefaultOverrides(currentEntries());
        if (!items.length) {
          if (legacyBanner) {
            legacyBanner.remove();
            legacyBanner = null;
          }
          return;
        }
        var banner = el("div", "tier-legacy");
        banner.setAttribute("role", "status");
        banner.dataset.settingsTierLegacy = "1";
        var summary = items.map(formatLegacyOverride).join(", ");
        var text = el("span", "tier-legacy-text", tr("js.settings.tier.legacy_default_banner", items.length, summary));
        var clearable = items.filter(function (item) { return Boolean(legacyClearTarget(item.scope)); });
        var errHint = el("span", "hint err");
        var clearBtn = button("tier-legacy-btn", tr("js.settings.tier.legacy_default_clear"), async function () {
          if (clearBtn.disabled) return;
          clearBtn.disabled = true;
          clearBtn.textContent = tr("js.settings.tier.legacy_default_clearing");
          errHint.textContent = "";
          var mutated = false;
          var snapshot = getSnapshot();
          try {
            for (var item of clearable) {
              var target = legacyClearTarget(item.scope);
              if (!target) continue;
              var result = await ctx.request("/api/config/reset", Object.assign({}, target, {
                key: spec.key,
                selectors: { tier: item.tier, harness: "default" }
              }));
              if (result && result.entry) {
                mutated = true;
                var affected = new Map((result.affected_entries || [result.entry]).map(function (it) { return [rows.entryID(it), it]; }));
                snapshot.entries = snapshot.entries.map(function (it) {
                  var fresh = affected.get(rows.entryID(it));
                  return fresh ? Object.assign({}, fresh, { editable: it.editable, disabled_reason: it.disabled_reason }) : it;
                });
              }
            }
            ctx.renderCounts();
            choices.forEach(syncTabCard);
            syncActiveBar();
            syncTable();
            syncLegacyBanner();
          } catch (error) {
            if (mutated) {
              ctx.renderCounts();
              choices.forEach(syncTabCard);
              syncActiveBar();
              syncTable();
            }
            clearBtn.disabled = false;
            clearBtn.textContent = tr("js.settings.tier.legacy_default_clear");
            errHint.textContent = rows.statusText(error.code);
          }
        });
        clearBtn.dataset.settingsTierLegacyClear = "1";
        clearBtn.disabled = scope === "builtin" || !clearable.length;
        banner.append(text, clearBtn);
        if (errHint) banner.append(errHint);
        if (legacyBanner) legacyBanner.replaceWith(banner);
        else wrapper.append(banner);
        legacyBanner = banner;
      }

      choices.forEach(syncTabCard);
      syncTabSelection();
      syncActiveBar();
      syncTable();
      card.append(top, activeBar, append(el("div", "tier-scroll"), table));
      wrapper.append(card);
      syncLegacyBanner();
      liveUpdater = function () {
        if (rendered !== generation) return;
        var entriesNow = currentEntries();
        var nextChoices = tierHarnessChoices(entriesNow);
        var sameChoices = nextChoices.join(",") === choices.join(",");
        choices = nextChoices;
        var previous = active;
        if (!choices.includes(active)) active = activeTierBucket(entriesNow);
        if (active) buckets.set(spec.key, active);
        refreshTabs();
        syncActiveBar();
        if (!sameChoices || active !== previous) syncTable();
        syncLegacyBanner();
      };
      return wrapper;
    }

    // tierRoutingRow is the agent.tier_routing graph editor
    // (dashboard-settings-tiers.js). It follows the page's active scope
    // selection (Global or Project); Repo and Session render a read-only
    // guidance banner without requesting the graph, and Built-in is read-only.
    function tierRoutingRow(entry, spec) {
      var rows = ctx.rows;
      var pageScope = getScope();
      var sel = getSelection();
      var snapshot = getSnapshot();
      var open = (entry.editable || entry.disabled_reason === "global_only") && (pageScope === "global" || pageScope === "project") && ctx.enabledWhenMet(spec);
      return window.WsSettingsTierRouting.render({
        openTransfer: ctx.openTransfer,
        entry: entry, editable: open, scope: pageScope, selection: sel,
        workspaceName: ctx.workspaceName ? ctx.workspaceName() : "",
        globalContextWorktree: ctx.globalContextWorktree ? ctx.globalContextWorktree() : (sel && sel.context && sel.context.worktree) || "",
        snapshotPath: (snapshot && snapshot.path) || "",
        snapshot: function () { return getSnapshot(); },
        workflowSnapshot: function () {
          return ctx.getEffectiveWorkflowSnapshot ? ctx.getEffectiveWorkflowSnapshot() : getSnapshot();
        },
        scopeHref: ctx.scopeHref,
        label: tr(spec.label), description: tr(spec.description),
        lockText: rows.reasonLabel(entry, spec),
        canOpenScope: function (targetScope) {
          return Boolean(ctx.scopeHref && ctx.scopeHref(targetScope));
        },
        openScope: function (targetScope) {
          if (!ctx.scopeHref || !ctx.navigate) return false;
          var href = ctx.scopeHref(targetScope);
          if (!href) return false;
          ctx.navigate(href);
          return true;
        },
        onSaved: function (result, written) {
          if (!result || !result.entry || (written && written !== pageScope)) return;
          var snap = getSnapshot();
          var affected = new Map((result.affected_entries || [result.entry]).map(item => [rows.entryID(item), item]));
          snap.entries = snap.entries.map(item => affected.get(rows.entryID(item)) || item);
          ctx.renderCounts();
        }
      });
    }

    function tierAliasOverrides() {
      var snapshot = getSnapshot();
      var items = [];
      for (var entry of snapshot ? snapshot.entries : []) {
        if (entry.key !== tierAliasesKey) continue;
        for (var layer of entry.layers) {
          if (layer.scope === "builtin" || layer.selected === undefined) continue;
          items.push({entry: entry, scope: layer.scope, value: layer.selected});
        }
      }
      return items;
    }

    function tierAliasesBanner() {
      var scope = getScope();
      var rows = ctx.rows;
      var items = tierAliasOverrides();
      if (!items.length) return null;
      var banner = el("div", "tier-legacy tier-aliases-legacy");
      banner.setAttribute("role", "status");
      banner.dataset.settingsTierAliases = "1";
      var summary = items.map(function (item) {
        return ctx.shownValue(item.value, item.entry.key) + " (" + ctx.scopeName(item.scope) + ")";
      }).join(", ");
      var text = el("span", "tier-legacy-text", tr("js.settings.tier_routing.aliases_banner", summary));
      var clearable = items.filter(function (item) { return Boolean(rows.preferenceTarget(item.scope)); });
      var errHint = el("span", "hint err");
      var clearBtn = button("tier-legacy-btn", tr("js.settings.tier_routing.aliases_clear"), async function () {
        if (clearBtn.disabled) return;
        clearBtn.disabled = true;
        clearBtn.textContent = tr("js.settings.tier.legacy_default_clearing");
        errHint.textContent = "";
        var snapshot = getSnapshot();
        try {
          for (var item of clearable) {
            var result = await ctx.request("/api/config/reset", Object.assign({}, rows.preferenceTarget(item.scope), {
              key: tierAliasesKey, selectors: item.entry.selectors
            }));
            if (!result || !result.entry) continue;
            var affected = new Map((result.affected_entries || [result.entry]).map(function (it) { return [rows.entryID(it), it]; }));
            snapshot.entries = snapshot.entries.map(function (it) {
              var fresh = affected.get(rows.entryID(it));
              return fresh ? Object.assign({}, fresh, {editable: it.editable, disabled_reason: it.disabled_reason}) : it;
            });
          }
          ctx.renderCounts();
          var next = tierAliasesBanner();
          if (next) banner.replaceWith(next);
          else banner.remove();
        } catch (error) {
          ctx.renderCounts();
          clearBtn.disabled = false;
          clearBtn.textContent = tr("js.settings.tier_routing.aliases_clear");
          errHint.textContent = rows.statusText(error.code);
        }
      });
      clearBtn.dataset.settingsTierAliasesClear = "1";
      clearBtn.disabled = scope === "builtin" || !clearable.length;
      banner.append(text, clearBtn, errHint);
      return banner;
    }

    return {
      isTierUnconfigured: isTierUnconfigured,
      renderTier: renderTier,
      dispose: dispose,
      reloadModelsButton: reloadModelsButton,
      tierRoutingRow: tierRoutingRow,
      tierAliasesBanner: tierAliasesBanner
    };
  }

  window.WsSettingsTierMatrix = { create: create };
})();
