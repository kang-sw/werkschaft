// --- Home tutorial hub Chapter 4: Playbook Tier Routing ---------------------
// Pairs an interactive 3-stage architecture diagram (Playbook Request ->
// Routing Rule -> Ch. 1 Basic Tier) with the live single-source
// WsSettingsTierRouting editor lazy-loaded from window.wsTierRoutingAssets
// (/s/ immutable CSS + merge-i18n + JS bundle). Never duplicates agents.tier
// editors and never references js.settings.* literals directly.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var loadPromise = null;

  var SCENARIOS = [
    {
      id: "explore",
      pill: "js.onboarding.routing.sc.explore.pill",
      req: "playbook-explore:small",
      rule: "playbook-explore -> explore:*",
      tier: "small",
      note: "js.onboarding.routing.sc.explore.note"
    },
    {
      id: "triage",
      pill: "js.onboarding.routing.sc.triage.pill",
      req: "ticket-selector:small",
      rule: "ticket-selector -> triage:*",
      tier: "small",
      note: "js.onboarding.routing.sc.triage.note"
    },
    {
      id: "implement",
      pill: "js.onboarding.routing.sc.implement.pill",
      req: "ticket-worker:medium",
      rule: "ticket-worker -> implement:*",
      tier: "medium",
      note: "js.onboarding.routing.sc.implement.note"
    },
    {
      id: "orchestrate",
      pill: "js.onboarding.routing.sc.orchestrate.pill",
      req: "ticket-handler:large",
      rule: "ticket-handler -> orchestrate:*",
      tier: "large",
      note: "js.onboarding.routing.sc.orchestrate.note"
    },
    {
      id: "review",
      pill: "js.onboarding.routing.sc.review.pill",
      req: "reviewer:large",
      rule: "reviewer -> review:*",
      tier: "large",
      note: "js.onboarding.routing.sc.review.note"
    },
    {
      id: "critique",
      pill: "js.onboarding.routing.sc.critique.pill",
      req: "ticket-reviewer-design:large",
      rule: "ticket-reviewer-design -> critique:*",
      tier: "large",
      note: "js.onboarding.routing.sc.critique.note"
    },
    {
      id: "design",
      pill: "js.onboarding.routing.sc.design.pill",
      req: "mockup-writer:medium",
      rule: "mockup-writer -> design:*",
      tier: "medium",
      note: "js.onboarding.routing.sc.design.note"
    },
    {
      id: "ops",
      pill: "js.onboarding.routing.sc.ops.pill",
      req: "ops-runner:small",
      rule: "ops-runner -> ops:*",
      tier: "small",
      note: "js.onboarding.routing.sc.ops.note"
    }
  ];

  var NON_SW_SCENARIOS = [
    {
      id: "explore",
      pill: "js.onboarding.routing.sc.explore.pill",
      req: "playbook-explore:small",
      rule: "playbook-explore -> explore:*",
      tier: "small",
      note: "js.onboarding.routing.non_sw.sc.explore.note"
    },
    {
      id: "edit",
      pill: "js.onboarding.routing.non_sw.sc.edit.pill",
      req: "file-editor:small",
      rule: "file-editor -> implement:*",
      tier: "small",
      note: "js.onboarding.routing.non_sw.sc.edit.note"
    },
    {
      id: "design",
      pill: "js.onboarding.routing.non_sw.sc.design.pill",
      req: "prose-writer:medium",
      rule: "prose-writer -> design:*",
      tier: "medium",
      note: "js.onboarding.routing.non_sw.sc.design.note"
    },
    {
      id: "whiteboard",
      pill: "js.onboarding.routing.non_sw.sc.whiteboard.pill",
      req: "whiteboard-executor:medium",
      rule: "whiteboard-executor -> @lead.medium",
      tier: "medium",
      note: "js.onboarding.routing.non_sw.sc.whiteboard.note"
    },
    {
      id: "ops",
      pill: "js.onboarding.routing.non_sw.sc.ops.pill",
      req: "ops-runner:small",
      rule: "ops-runner -> ops:*",
      tier: "small",
      note: "js.onboarding.routing.non_sw.sc.ops.note"
    }
  ];

  function ensureCss(href) {
    if (!href || !document.head) return;
    var existing = document.querySelectorAll('link[rel="stylesheet"]');
    for (var i = 0; i < existing.length; i++) {
      if (existing[i].getAttribute("href") === href) return;
    }
    var link = document.createElement("link");
    link.setAttribute("rel", "stylesheet");
    link.setAttribute("href", href);
    document.head.appendChild(link);
  }

  function loadScript(src) {
    return new Promise(function (resolve, reject) {
      if (!src || !document.head) { reject(new Error("missing_script")); return; }
      var existing = document.querySelectorAll("script[src]");
      for (var i = 0; i < existing.length; i++) {
        if (existing[i].getAttribute("src") === src && existing[i].getAttribute("data-loaded") === "1") {
          resolve();
          return;
        }
      }
      var s = document.createElement("script");
      s.setAttribute("src", src);
      s.async = false;
      s.addEventListener("load", function () { s.setAttribute("data-loaded", "1"); resolve(); });
      s.addEventListener("error", function () { reject(new Error("script_load_failed")); });
      document.head.appendChild(s);
    });
  }

  function ensureLoaded() {
    if (window.WsSettingsTierRouting && typeof window.WsSettingsTierRouting.render === "function") {
      return Promise.resolve(window.WsSettingsTierRouting);
    }
    if (loadPromise) return loadPromise;
    var assets = window.wsTierRoutingAssets;
    if (!assets || !assets.js) {
      return Promise.reject(new Error("missing_assets"));
    }
    ensureCss(assets.css);
    var p = assets.i18n ? loadScript(assets.i18n) : Promise.resolve();
    loadPromise = p.then(function () {
      return loadScript(assets.js);
    }).then(function () {
      if (window.WsSettingsTierRouting && typeof window.WsSettingsTierRouting.render === "function") {
        return window.WsSettingsTierRouting;
      }
      loadPromise = null;
      throw new Error("renderer_unavailable");
    }).catch(function (err) {
      loadPromise = null;
      throw err;
    });
    return loadPromise;
  }

  function mount(ctx, host) {
    var t = ctx.t, el = ctx.el, button = ctx.button;
    var disposed = false;
    var activeIdx = 0;
    var diagramOpen = true;
    var nonSW = typeof ctx.isNonSWCopy === "function"
      ? !!ctx.isNonSWCopy()
      : !!(window.WsWorkflowModeUI && typeof window.WsWorkflowModeUI.isNonSWCopy === "function" && window.WsWorkflowModeUI.isNonSWCopy(ctx.state.projectSnapshot || ctx.state.snapshot));
    var scenarios = nonSW ? NON_SW_SCENARIOS : SCENARIOS;
    var root = el("div", "wob-step wob-routing");
    root.setAttribute("data-onboarding-step", "tier-routing");
    host.appendChild(root);

    root.appendChild(el("h3", "wob-step-title", t(nonSW ? "js.onboarding.routing.non_sw.title" : "js.onboarding.routing.title")));
    root.appendChild(el("p", "wob-step-lead", t(nonSW ? "js.onboarding.routing.non_sw.lead" : "js.onboarding.routing.lead")));

    // Interactive 3-stage architecture diagram (collapsible).
    var diagCard = el("section", "wob-rt-card");
    diagCard.setAttribute("data-wob-rt-diagram", "1");
    var diagHead = el("div", "wob-rt-head");
    diagHead.appendChild(el("span", "wob-rt-title", t(nonSW ? "js.onboarding.routing.non_sw.diagram_title" : "js.onboarding.routing.diagram_title")));
    var toggleBtn = button("wob-btn wob-ghost wob-rt-toggle", t("js.onboarding.routing.diagram_hide"), function () {
      diagramOpen = !diagramOpen;
      diagBody.hidden = !diagramOpen;
      toggleBtn.setAttribute("aria-expanded", String(diagramOpen));
      toggleBtn.textContent = t(diagramOpen ? "js.onboarding.routing.diagram_hide" : "js.onboarding.routing.diagram_show");
    });
    toggleBtn.setAttribute("aria-expanded", "true");
    toggleBtn.setAttribute("data-wob-diagram-toggle", "1");
    diagHead.appendChild(toggleBtn);
    diagCard.appendChild(diagHead);

    var diagBody = el("div", "wob-rt-body");
    var scBar = el("div", "wob-rt-scenarios");
    scBar.setAttribute("role", "tablist");
    scBar.setAttribute("aria-label", t("js.onboarding.routing.scenarios_aria"));
    var scBtns = [];
    var stageReq = el("code", "wob-rt-code");
    var stageRule = el("code", "wob-rt-code");
    var stageTier = el("code", "wob-rt-code");
    var explain = el("p", "wob-rt-explain");

    function selectScenario(idx) {
      activeIdx = idx;
      var sc = scenarios[idx] || scenarios[0];
      scBtns.forEach(function (b, k) {
        b.setAttribute("aria-selected", String(k === idx));
      });
      stageReq.textContent = sc.req;
      stageRule.textContent = sc.rule;
      stageTier.textContent = sc.tier;
      explain.textContent = t(sc.note);
    }

    scenarios.forEach(function (sc, idx) {
      var b = button("wob-rt-pill", t(sc.pill), function () { selectScenario(idx); });
      b.setAttribute("role", "tab");
      b.setAttribute("data-wob-scenario", sc.id);
      scBar.appendChild(b);
      scBtns.push(b);
    });
    diagBody.appendChild(scBar);

    var flow = el("div", "wob-rt-flow");
    function makeStage(num, labelKey, codeNode, extra) {
      var box = el("div", "wob-rt-stage");
      var top = el("div", "wob-rt-stage-top");
      top.appendChild(el("span", "wob-rt-stage-num", num));
      top.appendChild(el("span", "wob-rt-stage-lbl", t(labelKey)));
      box.appendChild(top);
      box.appendChild(codeNode);
      if (extra) box.appendChild(extra);
      return box;
    }
    var gotoCh1 = button("wob-link wob-rt-ch1-link", t("js.onboarding.routing.goto_ch1"), function () {
      ctx.openChapter("harness");
    });
    gotoCh1.setAttribute("data-wob-goto-harness", "1");

    var arr1 = el("span", "wob-rt-arr", "→");
    arr1.setAttribute("aria-hidden", "true");
    var arr2 = el("span", "wob-rt-arr", "→");
    arr2.setAttribute("aria-hidden", "true");

    flow.appendChild(makeStage("1", nonSW ? "js.onboarding.routing.non_sw.stage1" : "js.onboarding.routing.stage1", stageReq));
    flow.appendChild(arr1);
    flow.appendChild(makeStage("2", "js.onboarding.routing.stage2", stageRule));
    flow.appendChild(arr2);
    flow.appendChild(makeStage("3", "js.onboarding.routing.stage3", stageTier, gotoCh1));
    diagBody.appendChild(flow);
    diagBody.appendChild(explain);
    diagCard.appendChild(diagBody);
    root.appendChild(diagCard);
    selectScenario(0);

    // Live embedded WsSettingsTierRouting editor slot.
    var editorWrap = el("section", "wob-rt-editor-wrap");
    editorWrap.setAttribute("data-wob-tr-host", "1");
    root.appendChild(editorWrap);

    function mountEditor() {
      if (disposed) return;
      editorWrap.textContent = "";
      var loading = el("p", "wob-loading", t("js.onboarding.routing.loading"));
      loading.setAttribute("role", "status");
      editorWrap.appendChild(loading);
      ensureLoaded().then(function (api) {
        if (disposed) return;
        editorWrap.textContent = "";
        var entry = ctx.entry("agent.tier_routing") || {
          key: "agent.tier_routing",
          editable: true,
          scope: "global",
          selectors: {}
        };
        var snap = ctx.state.snapshot || {};
        var wsInfo = { target: "", name: "", worktree: "" };
        if (window.WsShell && typeof window.WsShell.railActiveWorkspace === "function") {
          try {
            var pdoc = window.parent && window.parent !== window ? window.parent.document : document;
            wsInfo = window.WsShell.railActiveWorkspace(pdoc);
          } catch (_) {}
        }
        var card = api.render({
          entry: entry,
          editable: entry.editable !== false,
          scope: "global",
          selection: { scope: "global", target: "", context: { worktree: wsInfo.worktree || "", session: "" } },
          workspaceName: wsInfo.name || "",
          globalContextWorktree: wsInfo.worktree || "",
          snapshotPath: snap.path || "",
          snapshot: function () {
            return typeof ctx.effectiveSnapshot === "function"
              ? ctx.effectiveSnapshot()
              : (ctx.state.projectSnapshot || ctx.state.snapshot || null);
          },
          label: t("js.onboarding.routing.editor_title"),
          description: t(nonSW ? "js.onboarding.routing.non_sw.editor_desc" : "js.onboarding.routing.editor_desc"),
          lockText: "",
          canOpenScope: function (sc) { return sc === "global" || (sc === "project" && Boolean(wsInfo.target)); },
          openScope: function (sc) {
            if (sc === "project") {
              if (!wsInfo.target) return false;
              ctx.openSettings("/settings?section=tier_routing&scope=project&target=" + encodeURIComponent(wsInfo.target));
              return true;
            }
            ctx.openSettings("/settings?section=tier_routing");
            return true;
          },
          onSaved: function () { ctx.revalidate(); }
        });
        editorWrap.appendChild(card);
      }).catch(function () {
        if (disposed) return;
        editorWrap.textContent = "";
        var fb = el("p", "wob-feedback", t("js.onboarding.routing.load_failed"));
        fb.setAttribute("data-kind", "err");
        fb.setAttribute("role", "alert");
        editorWrap.appendChild(fb);
        var acts = el("div", "wob-step-acts");
        acts.appendChild(button("wob-btn wob-ghost", t("js.onboarding.routing.retry"), mountEditor));
        editorWrap.appendChild(acts);
      });
    }

    mountEditor();
    return {
      dispose: function () {
        disposed = true;
        root.remove();
      }
    };
  }

  NS["tier-routing"] = {
    mount: mount,
    ensureLoaded: ensureLoaded,
    _resetLoaderForTest: function () { loadPromise = null; }
  };
})();
