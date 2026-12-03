(function () {
  "use strict";

  var S = window.WsSettingsCompanionShared;
  var state = S.state;
  var fetchJson = S.fetchJson;
  var extractErrorMessage = S.extractErrorMessage;
  var attachHoldConfirm = S.attachHoldConfirm;

  function loadPendingItems(rerender, force, onAttentionChange) {
    if (!force && (state.pendingItems !== null || state.pendingLoading || state.pendingFailed)) return;
    state.pendingLoading = true;
    state.pendingFailed = false;
    var activeSoulId = (state.soulData && state.soulData.soulId) ? String(state.soulData.soulId) : "";
    var url = "/api/companion/memory/pending" + (activeSoulId ? "?soul=" + encodeURIComponent(activeSoulId) : "");
    fetchJson(url).then(function (res) {
      state.pendingLoading = false;
      if (res.ok && res.data && Array.isArray(res.data.items)) {
        state.pendingItems = res.data.items;
        state.pendingFailed = false;
        if (state.soulData) state.soulData.pendingCount = res.data.items.length;
      } else {
        state.pendingFailed = true;
      }
      if (typeof onAttentionChange === "function") onAttentionChange();
      rerender();
    }).catch(function () {
      state.pendingLoading = false;
      state.pendingFailed = true;
      if (typeof onAttentionChange === "function") onAttentionChange();
      rerender();
    });
  }

  function loadEpisodes(rerender, force) {
    if (!force && (state.episodesData !== null || state.episodesLoading)) return;
    state.episodesLoading = true;
    var qs = [];
    if (state.episodesQuery.trim()) qs.push("q=" + encodeURIComponent(state.episodesQuery.trim()));
    if (state.episodesProject) qs.push("project=" + encodeURIComponent(state.episodesProject));
    var url = "/api/companion/memory/episodes" + (qs.length ? "?" + qs.join("&") : "");
    fetchJson(url).then(function (res) {
      state.episodesLoading = false;
      if (res.ok && res.data) {
        state.episodesData = res.data;
        if (state.soulData && typeof res.data.total === "number") {
          state.soulData.episodeCount = res.data.total;
        }
      } else {
        state.episodesData = { episodes: [], projects: [], total: 0 };
      }
      rerender();
    }).catch(function () {
      state.episodesLoading = false;
      state.episodesData = { episodes: [], projects: [], total: 0 };
      rerender();
    });
  }

  function renderMemoryApprovalsTab(ctx, canManageMemory, soulKey) {
    var wrap = ctx.el("div", "cs-mem-pane");
    wrap.dataset.companionMemoryPane = "approvals";
    wrap.append(ctx.el("p", "cs-mem-hint", ctx.tr("js.settings.companion.memory.approvals_intro")));

    if (state.pendingLoading && state.pendingItems === null) {
      wrap.append(ctx.el("div", "cs-mem-empty", ctx.tr("js.settings.companion.memory.loading")));
      return wrap;
    }
    if (state.pendingFailed && state.pendingItems === null) {
      var failBox = ctx.el("div", "cs-feedback err");
      failBox.setAttribute("role", "alert");
      failBox.dataset.companionPendingError = "1";
      failBox.append(ctx.el("span", "", ctx.tr("js.settings.companion.memory.load_failed")));
      var retryBtn = ctx.button("cs-btn sm soft-pri", ctx.tr("js.settings.account.retry"), function () {
        loadPendingItems(ctx.rerender, true, ctx.onAttentionChange);
        ctx.rerender();
      });
      retryBtn.dataset.companionPendingRetry = "1";
      failBox.append(retryBtn);
      wrap.append(failBox);
      return wrap;
    }
    var items = Array.isArray(state.pendingItems) ? state.pendingItems : [];
    if (!items.length) {
      wrap.append(ctx.el("div", "cs-mem-empty", ctx.tr("js.settings.companion.memory.approvals_empty")));
      return wrap;
    }

    var list = ctx.el("div", "cs-mem-list");
    list.dataset.companionPendingList = "1";
    for (var item of items) {
      (function (it) {
        var card = ctx.el("div", "cs-mem-card cs-mem-pending-card");
        card.dataset.companionPendingId = String(it.id);

        var meta = ctx.el("div", "cs-mem-item-meta");
        meta.append(ctx.el("span", "cs-pill warn mono", it.target || "shard"));
        for (var f of (it.findings || [])) {
          meta.append(ctx.el("span", "cs-pill fail", f.category + (f.sample ? ": " + f.sample : "")));
        }
        if (it.createdAt) meta.append(ctx.el("span", "cs-mem-time mono", it.createdAt));

        var draftVal = state.pendingDrafts.has(it.id) ? state.pendingDrafts.get(it.id) : (it.content || "");
        var ta = ctx.el("textarea", "cs-mem-textarea mono");
        ta.rows = 3;
        ta.value = draftVal;
        ta.disabled = !canManageMemory || state.pendingBusyId === it.id;
        ta.dataset.companionPendingEditor = String(it.id);
        ta.addEventListener("input", function () { state.pendingDrafts.set(it.id, ta.value); });

        var actions = ctx.el("div", "cs-pack-actions");
        var approveBtn = ctx.button("cs-btn sm pri", ctx.tr("js.settings.companion.memory.approve"), async function () {
          if (!canManageMemory || state.pendingBusyId) return;
          state.pendingBusyId = it.id;
          state.memoryFeedback = null;
          ctx.rerender();
          try {
            var edited = state.pendingDrafts.has(it.id) ? state.pendingDrafts.get(it.id) : it.content;
            var res = await fetchJson("/api/companion/memory/pending/" + encodeURIComponent(it.id) + "/approve", {
              method: "POST",
              headers: { "Content-Type": "application/json" },
              body: JSON.stringify({ content: edited })
            });
            if (res.ok) {
              state.pendingDrafts.delete(it.id);
              state.memoryFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.memory.approved_ok") };
              loadPendingItems(ctx.rerender, true, ctx.onAttentionChange);
              if (window.WsSettingsCompanionSoul) {
                window.WsSettingsCompanionSoul.loadSoulState(soulKey, ctx.rerender, true, ctx.onAttentionChange);
              }
            } else {
              state.memoryFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
            }
          } catch (e) {
            state.memoryFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
          } finally {
            state.pendingBusyId = 0;
            ctx.rerender();
          }
        });
        approveBtn.disabled = !canManageMemory || state.pendingBusyId === it.id;
        approveBtn.dataset.companionPendingApprove = String(it.id);

        var discardLabel = ctx.tr("js.settings.companion.memory.discard");
        var discardBtn = ctx.button("cs-btn sm danger", discardLabel);
        discardBtn.title = discardLabel;
        discardBtn.disabled = !canManageMemory || state.pendingBusyId === it.id;
        discardBtn.dataset.companionPendingDiscard = String(it.id);
        attachHoldConfirm(ctx, discardBtn, {
          mode: "bar",
          onConfirm: async function () {
            if (!canManageMemory || state.pendingBusyId) return;
            state.pendingBusyId = it.id;
            state.memoryFeedback = null;
            ctx.rerender();
            try {
              var res = await fetchJson("/api/companion/memory/pending/" + encodeURIComponent(it.id) + "/discard", {
                method: "POST"
              });
              if (res.ok) {
                state.pendingDrafts.delete(it.id);
                state.memoryFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.memory.discarded_ok") };
                loadPendingItems(ctx.rerender, true, ctx.onAttentionChange);
              } else {
                state.memoryFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
              }
            } catch (e) {
              state.memoryFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
            } finally {
              state.pendingBusyId = 0;
              ctx.rerender();
            }
          }
        });

        actions.append(approveBtn, discardBtn);
        card.append(meta, ta, actions);
        list.append(card);
      })(item);
    }
    wrap.append(list);
    return wrap;
  }

  function renderMemoryEpisodesTab(ctx, canManageMemory) {
    var wrap = ctx.el("div", "cs-mem-pane");
    wrap.dataset.companionMemoryPane = "episodes";
    wrap.append(ctx.el("p", "cs-mem-hint", ctx.tr("js.settings.companion.memory.episodes_intro")));

    var searchForm = ctx.el("form", "cs-mem-search-row");
    var qInput = ctx.el("input", "inp");
    qInput.type = "search";
    qInput.value = state.episodesQuery;
    qInput.placeholder = ctx.tr("js.settings.companion.memory.episodes_search_placeholder");
    qInput.dataset.companionEpisodesSearch = "1";
    qInput.addEventListener("input", function () { state.episodesQuery = qInput.value; });

    var projSel = ctx.el("select", "sel");
    projSel.dataset.companionEpisodesProject = "1";
    var allOpt = ctx.el("option", "", ctx.tr("js.settings.companion.memory.episodes_all_projects"));
    allOpt.value = "";
    projSel.append(allOpt);
    var projects = (state.episodesData && Array.isArray(state.episodesData.projects)) ? state.episodesData.projects : [];
    for (var p of projects) {
      var opt = ctx.el("option", "", p);
      opt.value = p;
      projSel.append(opt);
    }
    projSel.value = state.episodesProject;
    projSel.addEventListener("change", function () {
      state.episodesProject = projSel.value;
      loadEpisodes(ctx.rerender, true);
      ctx.rerender();
    });

    var searchBtn = ctx.button("cs-btn sm soft-pri", ctx.tr("js.settings.companion.memory.episodes_search"));
    searchBtn.type = "submit";
    searchForm.addEventListener("submit", function (ev) {
      ev.preventDefault();
      loadEpisodes(ctx.rerender, true);
      ctx.rerender();
    });
    searchForm.append(qInput, projSel, searchBtn);
    wrap.append(searchForm);

    var episodes = (state.episodesData && Array.isArray(state.episodesData.episodes)) ? state.episodesData.episodes : [];
    if (state.episodesLoading && !state.episodesData) {
      wrap.append(ctx.el("div", "cs-mem-empty", ctx.tr("js.settings.companion.memory.loading")));
      return wrap;
    }

    if (!episodes.length) {
      wrap.append(ctx.el("div", "cs-mem-empty", ctx.tr("js.settings.companion.memory.episodes_empty")));
      return wrap;
    }

    var list = ctx.el("ul", "cs-mem-list");
    list.dataset.companionEpisodesList = "1";
    for (var ep of episodes) {
      (function (item) {
        var li = ctx.el("li", "cs-mem-item");
        li.dataset.companionEpisodeId = String(item.id);
        var top = ctx.el("div", "cs-mem-item-top");
        var meta = ctx.el("div", "cs-mem-item-meta");
        if (item.projectKey) meta.append(ctx.el("span", "cs-pill", item.projectKey));
        for (var tag of (item.tags || [])) {
          meta.append(ctx.el("span", "cs-mem-tag", "#" + tag));
        }
        if (item.createdAt) meta.append(ctx.el("span", "cs-mem-time mono", item.createdAt));
        var delLabel = ctx.tr("js.settings.companion.memory.episodes_delete");
        var delBtn = ctx.button("cs-ibtn danger", "");
        delBtn.append(ctx.svgIcon("i-trash"));
        delBtn.title = delLabel;
        delBtn.setAttribute("aria-label", delLabel);
        delBtn.disabled = !canManageMemory || state.episodesBusy;
        delBtn.dataset.companionEpisodeDelete = String(item.id);
        attachHoldConfirm(ctx, delBtn, {
          mode: "radial",
          onConfirm: async function () {
            if (!canManageMemory || state.episodesBusy) return;
            state.episodesBusy = true;
            ctx.rerender();
            try {
              var res = await fetchJson("/api/companion/memory/episodes/prune", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ id: item.id })
              });
              if (res.ok) {
                loadEpisodes(ctx.rerender, true);
              } else {
                state.memoryFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
              }
            } catch (e) {
              state.memoryFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
            } finally {
              state.episodesBusy = false;
              ctx.rerender();
            }
          }
        });
        top.append(meta, delBtn);
        li.append(top, ctx.el("div", "cs-mem-item-body", item.summary || ""));
        list.append(li);
      })(ep);
    }
    wrap.append(list);

    // Hold-to-confirm bulk prune action
    var footer = ctx.el("div", "cs-pack-actions");
    var pruneLabel = ctx.tr("js.settings.companion.memory.episodes_prune_all");
    var pruneBtn = ctx.button("cs-btn sm danger", pruneLabel);
    pruneBtn.title = pruneLabel;
    pruneBtn.disabled = !canManageMemory || state.episodesBusy;
    pruneBtn.dataset.companionEpisodesPrune = "1";
    attachHoldConfirm(ctx, pruneBtn, {
      mode: "bar",
      onConfirm: async function () {
        if (!canManageMemory || state.episodesBusy) return;
        state.episodesBusy = true;
        ctx.rerender();
        try {
          var payload = state.episodesProject ? { project: state.episodesProject } : { all: true };
          var res = await fetchJson("/api/companion/memory/episodes/prune", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(payload)
          });
          if (res.ok && res.data) {
            state.memoryFeedback = { kind: "ok", text: ctx.tr("js.settings.companion.memory.episodes_pruned", res.data.deleted || 0) };
            loadEpisodes(ctx.rerender, true);
          } else {
            state.memoryFeedback = { kind: "err", text: extractErrorMessage(res, ctx.tr("js.settings.error.config_error")) };
          }
        } catch (e) {
          state.memoryFeedback = { kind: "err", text: ctx.tr("js.settings.error.config_error") };
        } finally {
          state.episodesBusy = false;
          ctx.rerender();
        }
      }
    });
    footer.append(pruneBtn);
    wrap.append(footer);
    return wrap;
  }

  window.WsSettingsCompanionMemoryQueue = {
    loadPendingItems: loadPendingItems,
    loadEpisodes: loadEpisodes,
    renderMemoryApprovalsTab: renderMemoryApprovalsTab,
    renderMemoryEpisodesTab: renderMemoryEpisodesTab
  };
})();
