// Settings content rendering, transfer refresh, and page loading.
(function () {
  "use strict";

  function create(ctx, sectionUI) {
    var state = ctx.state;
    var {syncShell, view, query, requestedProvider, adapters, sectionNotes, compactionThresholdKeys,
      buckets, catalog, extension, preferences, reviewRules, content, search, tr, el, button, append, send,
      navigate, transferProjectInfo, workflowContextInfo, loadProjectWorkflowSnapshot,
      projectWorkflowRequestUrl, isCompanionSection} = ctx;
    var {scopeHref, scopeName, svgIcon, renderHeader, specFor, editable, sectionName, request,
      accountLink, selectSection, showTierRouting, matches, sectionEntries, renderCounts,
      probeCompanionAttention, renderCompanionSoulCount, renderSections, teardownHarnessInstructions,
      refreshHarnessInstructionsAfterTransfer, renderLegacyNotice} = sectionUI;

    function renderContent() {
      state.tierMatrix.dispose();
      if (state.activeSection !== "extensions" && state.extensionsPanel && typeof state.extensionsPanel.teardownPanels === "function") {
        state.extensionsPanel.teardownPanels();
      }
      if ((state.activeSection !== "about" || state.searchUI.query()) && state.aboutPanel) state.aboutPanel.teardown();
      if ((state.activeSection !== "http_auth" || state.searchUI.query()) && state.httpAuthPanel) state.httpAuthPanel.teardown();
      if (state.activeSection !== "appearance" && state.appearancePanel && typeof state.appearancePanel.closeDropdowns === "function") {
        state.appearancePanel.closeDropdowns();
      }
      if (state.searchUI.query()) {
        state.preferenceEditor = null;
        state.reviewRulesEditor = null;
        teardownHarnessInstructions();
        state.searchUI.renderResults();
        return;
      }
      state.searchUI.syncNav();
      if (state.activeSection === "appearance" && state.appearancePanel) {
        if (!state.appearancePanel.element.isConnected) {
          state.preferenceEditor = null;
          state.reviewRulesEditor = null;
          teardownHarnessInstructions();
          content.replaceChildren(append(el("header", "sec-head"), el("h2", "", sectionName("appearance")),
            el("p", "", tr(sectionNotes.appearance))), state.appearancePanel.element);
        }
        state.appearancePanel.sync();
        state.searchUI.reapplyJump();
        return;
      }
      if (state.activeSection === "account") {
        if (!state.account.panel.isConnected) {
          state.preferenceEditor = null;
          state.reviewRulesEditor = null;
          teardownHarnessInstructions();
          content.replaceChildren(append(el("header", "sec-head"), el("h2", "", sectionName("account")),
            el("p", "", tr(sectionNotes.account))), state.account.panel);
        }
        state.account.ensureEndpoints();
        return;
      }
      if (state.activeSection === "voice" && state.voice && state.voicePanel) {
        if (!state.voicePanel.isConnected) {
          state.preferenceEditor = null;
          state.reviewRulesEditor = null;
          teardownHarnessInstructions();
          content.replaceChildren(append(el("header", "sec-head"), el("h2", "", sectionName("voice")),
            el("p", "", tr(sectionNotes.voice))), state.voicePanel);
        }
        if (state.account) state.account.ensureEndpoints();
        return;
      }
      if (state.activeSection === "extensions" && state.extensionsPanel) {
        if (!state.extensionsPanel.element.isConnected) {
          state.preferenceEditor = null;
          state.reviewRulesEditor = null;
          teardownHarnessInstructions();
          content.replaceChildren(append(el("header", "sec-head"), el("h2", "", sectionName("extensions")),
            el("p", "", tr(sectionNotes.extensions))), state.extensionsPanel.element);
          state.extensionsPanel.refresh();
        }
        return;
      }
      if (state.activeSection === "http_auth" && state.httpAuthPanel) {
        if (!state.httpAuthPanel.element.isConnected) {
          state.preferenceEditor = null;
          state.reviewRulesEditor = null;
          teardownHarnessInstructions();
          content.replaceChildren(append(el("header", "sec-head"), el("h2", "", sectionName("http_auth")),
            el("p", "", tr(sectionNotes.http_auth))), state.httpAuthPanel.element);
          state.httpAuthPanel.open();
        }
        return;
      }
      if (state.activeSection === "about" && state.aboutPanel) {
        if (!state.aboutPanel.element.isConnected) {
          state.preferenceEditor = null;
          state.reviewRulesEditor = null;
          teardownHarnessInstructions();
          content.replaceChildren(append(el("header", "sec-head"), el("h2", "", sectionName("about")),
            el("p", "", tr(sectionNotes.about))), state.aboutPanel.element);
          state.aboutPanel.open();
        }
        return;
      }
      state.preferenceEditor = null;
      state.reviewRulesEditor = null;
      teardownHarnessInstructions();
      content.replaceChildren();
      if (!state.snapshot) {
        var note = el("p", "info-note", state.failure ? state.rows.statusText(state.failure) : tr("js.settings.loading"));
        note.setAttribute("role", state.failure ? "alert" : "status");
        content.append(note);
        return;
      }
      if (!isCompanionSection(state.activeSection)) {
        if (state.scope === "project") content.append(el("p", "info-note", tr("js.settings.project_path")));
        if (state.scope === "repo" || state.scope === "builtin") {
          var banner = state.scope + "-banner";
          var left = el("div", banner + "-left");
          left.append(
            append(el("div", banner + "-title"), svgIcon("i-lock"), el("b", "", tr(state.scope === "repo" ? "js.settings.repo_title" : "js.settings.builtin_title"))),
            el("span", banner + "-desc", tr(state.scope === "builtin" ? "js.settings.builtin_description" : extension.editable ? "js.settings.repo_proposal_description" : "js.settings.repo_description"))
          );
          content.append(append(el("div", banner), left));
        }
      }
      var heading = append(el("header", "sec-head"), el("h2", "", sectionName(state.activeSection)),
        el("p", "", tr(sectionNotes[state.activeSection])));
      if (state.activeSection === "workflow" && state.scope === "global") content.append(window.WsSettingsNav.syncCard(state.moduleCtx));
      content.append(heading);
      if (state.activeSection === "appearance") return;
      if (state.activeSection === "tiers" && state.account) content.append(append(el("p", "info-note account-tier-note"),
        tr("js.settings.account.tiers_note"), " ", accountLink("js.settings.account.manage", function () { selectSection("account"); })));
      if (state.activeSection === "tier_routing") {
        var aliasesBanner = state.tierMatrix.tierAliasesBanner();
        if (aliasesBanner) content.append(aliasesBanner);
      }
      if (state.activeSection === "adapters") {
        if (!state.adapterTouched) {
          var sessionAdapter = window.WsSettingsRows.sessionHarness(state.snapshot);
          state.adapter = adapters.includes(requestedProvider) ? requestedProvider :
            (["claude", "agy"].includes(sessionAdapter) ? sessionAdapter : "claude");
        }
        if (state.adapterPolicy) {
          state.adapterPolicy.sync();
          content.append(state.adapterPolicy.element);
        }
        var tabs = append(el("div", "subtabs"), ...adapters.map(function (name) {
          var tab = button("subtab", sectionName(name), function () {
            state.adapterTouched = true;
            state.adapter = name;
            renderContent();
            content.querySelector(".subtab[aria-pressed=true]").focus();
          });
          tab.setAttribute("aria-pressed", String(state.adapter === name));
          var size = catalog.filter(function (spec) { return spec.section === name && !spec.surface; }).length;
          return append(tab, el("span", "scnt", size));
        }));
        content.append(tabs);
      }
      var entries = sectionEntries(state.activeSection);
      if (state.activeSection === "compaction") {
        var compaction = entries.filter(function (entry) { return entry.key.startsWith("compaction."); });
        content.append(append(el("div", "info-note compaction-buckets"), el("span", "", tr("js.settings.compaction_precedence")),
          state.rows.bucketPicker("compaction", compaction, "seg bucket-seg")));
      }
      var byKey = new Map();
      for (var entry of entries) {
        if (!byKey.has(entry.key)) byKey.set(entry.key, []);
        byKey.get(entry.key).push(entry);
      }
      var list = el("div", "klist");
      if (isCompanionSection(state.activeSection) && window.WsSettingsCompanion) {
        var companionPanel = window.WsSettingsCompanion.render({
          section: state.activeSection,
          el: el, button: button, append: append, svgIcon: svgIcon, tr: tr,
          scope: "global", entries: entries, specFor: specFor,
          selectSection: selectSection,
          getSnapshot: function () { return state.snapshot; },
          getRows: function () { return state.rows; },
          matches: function () { return true; }, editable: editable, selected: state.rows.selectedGlobal,
          filter: "all", searchTerm: "",
          renderRow: state.rows.renderRow,
          renderKeyProvenance: state.rows.renderKeyProvenance,
          submitConfig: state.rows.submitConfig,
          rerender: renderContent,
          onAttentionChange: renderCompanionSoulCount,
          notifyPacksChanged: function () { send("companion-packs-changed", {}); },
          notifyStageAction: function (action) { send("companion-stage-action", { action: action }); }
        });
        if (companionPanel) list.append(companionPanel);
        content.append(list.children.length ? list : el("p", "info-note", tr("js.settings.no_results")));
        state.searchUI.reapplyJump();
        return;
      }
      if (state.activeSection === "prompts" && preferences) {
        state.preferenceEditor = preferences.render({
          selection: state.selection, entries: () => sectionEntries("prompts"),
          matches: entry => matches(entry, specFor(entry.key)),
          unfiltered: state.filter === "all" && !search.value.trim(),
          targetFor: state.rows.preferenceTarget, scopeName, scopeHref, navigate, submit: state.rows.changePreferences, statusText: state.rows.statusText,
          pending: entry => extension.hasDraft(entry, state.selection),
          drafts: () => extension.operations(state.selection),
          discard: entry => extension.discard(entry, state.selection)
        });
        if (state.preferenceEditor) list.append(state.preferenceEditor.card);
      }
      if (state.activeSection === "prompts") {
        var showHarnessInstructions = state.filter === "all" ||
          (state.filter === "editable" && state.scope === "global") ||
          (state.filter === "overridden" && entries.some(function (entry) {
            return entry.key.startsWith("agent.harness_instructions.") && state.rows.selected(entry) !== undefined;
          }));
        if (showHarnessInstructions) {
          var hiCard = el("section", "settings-harness-instructions");
          hiCard.dataset.settingsPromptCard = "agent.harness_instructions.*";
          hiCard.dataset.configKey = "agent.harness_instructions.*";
          hiCard.append(el("p", "hi-status-note", tr("js.settings.harness_instructions.loading")));
          list.append(hiCard);
          var hiUrl = view.dataset.settingsHarnessInstructionsModule;
          if (hiUrl) {
            var hiScope = state.scope;
            Promise.resolve(state.harnessInstructionsModule || import(hiUrl)).then(function (mod) {
              state.harnessInstructionsModule = mod;
              if (!hiCard.isConnected) return;
              teardownHarnessInstructions();
              state.harnessInstructionsHandle = mod.mountHarnessInstructionsSettings({
                host: hiCard,
                scope: hiScope,
                tr: tr,
                request: request,
                statusText: state.rows.statusText,
                onEditGlobal: function () {
                  var href = scopeHref("global");
                  navigate(href + (href.includes("?") ? "&" : "?") + "prompt=" + encodeURIComponent("agent.harness_instructions.*"));
                },
                onChanged: function () {
                  void request("/api/config/snapshot" + (query.size ? "?" + query.toString() : "")).then(function (loaded) {
                    if (!Array.isArray(loaded.entries)) return;
                    state.snapshot = loaded;
                    renderCounts();
                    if (extension.onMutate) {
                      extension.onMutate({
                        section: state.activeSection,
                        list: content.querySelector(".klist"),
                        entries: sectionEntries(state.activeSection),
                        bucketState: state.rows.bucketState,
                        bucketTitle: state.rows.bucketTitle
                      });
                    }
                  }).catch(function () {});
                }
              });
            }).catch(function () {
              if (!hiCard.isConnected) return;
              var err = el("p", "hi-status-note err", tr("js.settings.harness_instructions.load_failed"));
              err.setAttribute("role", "alert");
              hiCard.replaceChildren(err);
            });
          }
        }
      }
      var grouper = state.searchUI.createGrouper(list);
      var cmpMounted = false;
      var reviewRulesMounted = false;
      for (var spec of catalog) {
        if (spec.section !== (state.activeSection === "adapters" ? state.adapter : state.activeSection)) continue;
        if (spec.control === "harness_instructions") continue;
        if (spec.key === "review.rules.*" && reviewRules) {
          if (!reviewRulesMounted) {
            reviewRulesMounted = true;
            state.reviewRulesEditor = reviewRules.render({
              selection: state.selection, entries: () => sectionEntries("review"),
              matches: entry => matches(entry, specFor(entry.key)),
              unfiltered: state.filter === "all" && !search.value.trim(),
              targetFor: state.rows.preferenceTarget, scopeName, scopeHref, navigate,
              submit: state.rows.changePreferences, statusText: state.rows.statusText,
              pending: entry => extension.hasDraft(entry, state.selection),
              drafts: () => extension.operations(state.selection),
              discard: entry => extension.discard(entry, state.selection)
            });
            if (state.reviewRulesEditor) grouper.add(spec, state.reviewRulesEditor.card, "block");
          }
          continue;
        }
        for (var [key, listRows] of byKey) {
          if (specFor(key) !== spec) continue;
          if (preferences && preferences.replaces(key, listRows)) continue;
          if (reviewRules && reviewRules.replaces(key, listRows)) continue;
          if (state.activeSection === "compaction" && compactionThresholdKeys.includes(key) && window.WsCompactionWidget) {
            if (!cmpMounted) {
              cmpMounted = true;
              var cmp = window.WsSettingsNav.buildCompactionWidget(state.moduleCtx, compaction, byKey, state.compactionRole);
              if (cmp) grouper.add(spec, cmp, "block");
            }
            continue;
          }
          if (spec.control === "tier") {
            if (listRows.some(function (entry) { return matches(entry, spec); })) {
              grouper.add(spec, state.tierMatrix.renderTier(listRows, spec), "block");
            }
            continue;
          }
          var groupKey = state.activeSection === "compaction" ? "compaction" : key;
          var bucket = state.rows.activeBucket(groupKey, state.activeSection === "compaction" ? compaction : listRows);
          var selectedRow = listRows.find(function (entry) { return entry.selectors.harness === bucket; });
          if (selectedRow && matches(selectedRow, spec)) {
            if (spec.control === "tier_routing" && window.WsSettingsTierRouting) {
              grouper.add(spec, state.tierMatrix.tierRoutingRow(selectedRow, spec), "block");
            } else if (spec.control === "profile" || spec.control === "prompt") {
              grouper.add(spec, state.rows.renderRow(selectedRow, spec), "block");
            } else {
              grouper.add(spec, state.rows.renderRow(selectedRow, spec), "row");
              if (key === "agent.worker_supervisor") {
                grouper.add(spec, append(el("div", "info-note"), accountLink("js.settings.supervisor.tier_routing", showTierRouting), el("span", "", " " + tr("js.settings.supervisor.stages"))), "note");
              }
            }
          }
        }
      }
      if (extension.afterRender) extension.afterRender({section: state.activeSection, list, entries, bucketState: state.rows.bucketState, bucketTitle: state.rows.bucketTitle});
      content.append(list.children.length ? list : el("p", "info-note", tr("js.settings.no_results")));
    }

    var transferModule;
    var transferLoading = false;
    var transferDraftSelector = "input, textarea, select, .tg, .settings-choice";
    var transferDraftInputs = new WeakSet();
    async function refreshAfterTransfer() {
      var cards = Array.from(content.querySelectorAll("[data-tier-routing]"));
      var graphConflicts = await Promise.all(cards.map(function (card) {
        var inputDraft = Array.from(card.querySelectorAll(transferDraftSelector)).some(function (input) { return transferDraftInputs.has(input); });
        return card.wsRefreshAfterTransfer ? card.wsRefreshAfterTransfer(inputDraft) : false;
      }));
      var projInfo = typeof transferProjectInfo === "function" ? transferProjectInfo() : {target: state.selection.scope === "project" ? state.selection.target : "", worktree: state.selection.context.worktree || ""};
      var refreshScopes = ["global"].concat(projInfo.target || state.selection.context.worktree ? ["project"] : []);
      var loadedEntries = await Promise.all(refreshScopes.map(function (targetScope) {
        var params = new URLSearchParams({scope: targetScope});
        if (targetScope === "project" && projInfo.target) params.set("target", projInfo.target);
        var wt = state.selection.context.worktree || (targetScope === "global" ? "" : projInfo.worktree);
        if (wt) params.set("worktree", wt);
        var sess = state.selection.context.session && wt === state.selection.context.worktree ? state.selection.context.session : "";
        if (sess) params.set("session", sess);
        return request("/api/config/snapshot?" + params).then(function (item) {
          return {
            scope: targetScope,
            target: targetScope === "project" ? (projInfo.target || "") : "",
            worktree: wt || "",
            session: sess,
            snapshot: item
          };
        });
      }));
      var hiDraftConflict = typeof refreshHarnessInstructionsAfterTransfer === "function" ? await refreshHarnessInstructionsAfterTransfer() : false;
      var drafts = hiDraftConflict || graphConflicts.some(Boolean) ||
        Array.from(content.querySelectorAll(transferDraftSelector)).some(function (input) { return transferDraftInputs.has(input); }) ||
        !!(extension.operations && extension.operations(state.selection).length);
      var currentEntry = loadedEntries.find(function (entry) { return entry.snapshot && entry.snapshot.scope === state.scope; });
      var current = currentEntry ? currentEntry.snapshot : null;
      if (!current) {
        current = await request("/api/config/snapshot" + (query.size ? "?" + query.toString() : ""));
      }
      state.snapshot = current;
      var preloadedProject = loadedEntries.find(function (entry) { return entry.scope === "project"; }) || null;
      await loadProjectWorkflowSnapshot(workflowContextInfo(projInfo), undefined, preloadedProject);
      if (typeof renderLegacyNotice === "function") renderLegacyNotice();
      renderCounts();
      if (!drafts) renderContent();
      var notice = view.querySelector("[data-settings-transfer-notice]");
      if (!notice) {
        notice = el("p", "settings-transfer-notice");
        notice.dataset.settingsTransferNotice = "1";
        notice.setAttribute("role", "status");
        view.querySelector(".shd").append(notice);
      }
      notice.hidden = !drafts;
      notice.textContent = drafts ? tr("js.settings.transfer.draft_conflict") : "";
      return drafts;
    }
    async function openTransfer(mode, initialCategories, trigger) {
      if (transferLoading) return;
      transferLoading = true;
      try {
        var url = view.dataset.settingsTransferModule;
        if (!url) throw new Error();
        transferModule = transferModule || await import(url);
        var projInfo = transferProjectInfo();
        var wt = state.selection.context.worktree || projInfo.worktree || "";
        await transferModule.openSettingsTransfer({
          mode: mode,
          selection: {scope: state.scope === "project" ? "project" : "global", target: state.scope === "project" ? (state.selection.target || projInfo.target) : "",
            context: {worktree: wt, session: wt === state.selection.context.worktree ? (state.selection.context.session || "") : ""}},
          projectTarget: projInfo.target || "",
          initialCategories: initialCategories, trigger: trigger,
          onApplied: refreshAfterTransfer
        });
      } catch (error) {
        state.failure = "config_error";
        var notice = view.querySelector("[data-settings-transfer-notice]");
        if (!notice) {
          notice = el("p", "settings-transfer-notice");
          notice.dataset.settingsTransferNotice = "1";
          notice.setAttribute("role", "alert");
          view.querySelector(".shd").append(notice);
        }
        notice.hidden = false;
        notice.textContent = tr("js.settings.transfer.error");
      } finally { transferLoading = false; }
    }
    function hasUnsavedDrafts() {
      return Boolean(state.harnessInstructionsHandle && state.harnessInstructionsHandle.hasDrafts()) ||
        Array.from(content.querySelectorAll(transferDraftSelector)).some(function (input) { return transferDraftInputs.has(input); }) ||
        Array.from(content.querySelectorAll(".save-btn")).some(function (btn) { return !btn.disabled; }) ||
        !!(extension.operations && extension.operations(state.selection).length);
    }
    var companionRefreshing = true, companionPending = false;
    async function syncCompanion() {
      if (companionRefreshing) { companionPending = true; return; }
      companionRefreshing = true;
      try {
        do {
          companionPending = false;
          var loaded = await request("/api/config/snapshot" + (query.size ? "?" + query.toString() : ""));
          if (Array.isArray(loaded.entries)) {
            state.snapshot = loaded;
            renderCounts();
            if (isCompanionSection(state.activeSection) && !hasUnsavedDrafts()) renderContent();
            else if (state.activeSection === "appearance" && state.appearancePanel) state.appearancePanel.sync();
          }
        } while (companionPending);
      } catch (_) { /* Keep the last snapshot on a transient failure. */ }
      finally { companionRefreshing = false; }
    }
    async function load() {
      renderHeader();
      renderSections();
      renderContent();
      window.addEventListener("pagehide", teardownHarnessInstructions);
      if (state.extensionsPanel && typeof state.extensionsPanel.destroy === "function") {
        window.addEventListener("pagehide", function () {
          state.extensionsPanel.destroy();
        });
      }
      if (state.httpAuthPanel) {
        window.addEventListener("pagehide", function () {
          state.httpAuthPanel.destroy();
        });
      }
      if (state.aboutPanel) {
        window.addEventListener("pagehide", function () {
          state.aboutPanel.destroy();
        });
      }
      if (state.appearancePanel && typeof state.appearancePanel.destroy === "function") {
        window.addEventListener("pagehide", function () {
          state.appearancePanel.destroy();
        });
      }
      if (window.WsSettingsCompanion && typeof window.WsSettingsCompanion.destroy === "function") {
        window.addEventListener("pagehide", function () {
          window.WsSettingsCompanion.destroy();
        });
      }
      if (state.account || state.adapterPolicy) {
        var onAccountChanged = function (event) {
          if (state.account) state.account.refreshStatus();
          var detail = event && event.detail;
          if (detail && Array.isArray(detail.disabled_harnesses)) {
            if (state.adapterPolicy && typeof state.adapterPolicy.applyDisabledHarnesses === "function") state.adapterPolicy.applyDisabledHarnesses(detail.disabled_harnesses);
            if (state.snapshot && Array.isArray(state.snapshot.entries)) {
              var policyEntry = state.snapshot.entries.find(function (item) { return item && item.key === "agent.disabled_harnesses"; });
              if (policyEntry) policyEntry.value = detail.disabled_harnesses.join(",");
              renderCounts();
            }
          }
        };
        if (state.account) state.account.refreshStatus();
        if (state.account) window.parent.document.addEventListener("ws-openai-consent", state.account.refreshStatus);
        window.parent.document.addEventListener("ws-account-changed", onAccountChanged);
        window.addEventListener("pagehide", function () {
          if (state.account) window.parent.document.removeEventListener("ws-openai-consent", state.account.refreshStatus);
          window.parent.document.removeEventListener("ws-account-changed", onAccountChanged);
          if (state.account && typeof state.account.destroy === "function") state.account.destroy();
          if (state.adapterPolicy && typeof state.adapterPolicy.destroy === "function") state.adapterPolicy.destroy();
          if (state.voice && typeof state.voice.destroy === "function") state.voice.destroy();
        });
        if (state.activeSection === "account" && requestedProvider && state.account) state.account.focus(requestedProvider);
        if (state.activeSection === "voice" && state.voice && requestedProvider) state.voice.focus(requestedProvider);
      }
      try {
        var loaded = await request("/api/config/snapshot" + (query.size ? "?" + query.toString() : ""));
        if (!Array.isArray(loaded.entries)) throw new Error();
        state.snapshot = loaded;
        state.selection = {scope: loaded.scope, target: loaded.target, context: loaded.context, section: state.activeSection};
        state.scope = state.selection.scope;
        var wfInfo = workflowContextInfo();
        var wfUrl = projectWorkflowRequestUrl(wfInfo);
        if (wfUrl) await loadProjectWorkflowSnapshot(wfInfo, wfUrl);
        else { state.projectWorkflowSnapshot = null; }
      } catch (error) {
        state.failure = error.code || "config_error";
      }
      probeCompanionAttention();
      renderHeader();
      renderLegacyNotice();
      renderCounts();
      renderContent();
      if (extension.mount && state.snapshot) extension.mount({
        proposal: view.querySelector("[data-settings-proposal]"), selection: state.selection, snapshot: state.snapshot, rerender: renderContent
      });
    }

    function start() {
      content.addEventListener("input", function (event) {
        if (event.target.matches(transferDraftSelector)) transferDraftInputs.add(event.target);
      });
      view.querySelectorAll("[data-settings-transfer]").forEach(function (control) {
        control.addEventListener("click", function () { openTransfer(control.dataset.settingsTransfer, undefined, control); });
      });

      content.addEventListener("change", function (event) {
        if (event.target && event.target.matches && event.target.matches(transferDraftSelector)) transferDraftInputs.add(event.target);
      });
      if (window.parent && window.parent !== window) {
        window.parent.document.addEventListener("ws-companion-config", syncCompanion);
        window.addEventListener("pagehide", function () {
          window.parent.document.removeEventListener("ws-companion-config", syncCompanion);
        });
      }

      search.addEventListener("input", renderContent);
      syncShell();
      load().finally(function () {
        companionRefreshing = false;
        if (companionPending) syncCompanion();
      });
    }

    return {start, renderContent, openTransfer, load, syncCompanion};
  }

  window.WsSettingsRender = {create: create};
})();
