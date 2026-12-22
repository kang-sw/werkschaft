// --- Home tutorial hub Chapters 5-7: Compaction, Worktree, Review Gates -----
// Chapter 5 (compaction): Soft -> Hard cadence overview, global mode controls
// (compaction.lead_mode, compaction.worker_mode, compaction.summary_mode with
// selectors: { harness: "*" }), and the shared WsCompactionWidget in hub mode.
// Chapter 6 (worktree): Isolation overview, profile summary, and live
// project-scoped controls (worktree_pool, worktree.nudge_stale_days,
// worktree.nudge_preserved_gb).
// Chapter 7 (review-gates): 3-stage quality pipeline overview and live
// project-scoped controls (sage_review_design, sage_review,
// ticket_review_auto_ack, review_phase, review.watermark_mode,
// review.watermark_merges, review.watermark_lines).
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};

  function setRowStatus(node, kind, text) {
    node.textContent = text || "";
    node.setAttribute("data-kind", kind || "");
    node.hidden = !text;
  }

  function readToggleOn(entry, fallback) {
    if (!entry || entry.value === undefined || entry.value === null) return !!fallback;
    return entry.value === true || entry.value === "true" || entry.value === "on";
  }

  function serializeToggle(entry, on) {
    if (entry && entry.type === "boolean") return !!on;
    return on ? "on" : "off";
  }

  function readChoice(entry, fallback) {
    if (entry && typeof entry.value === "string" && entry.value) return entry.value;
    return fallback;
  }

  function readInt(entry, fallback) {
    if (entry && entry.value !== undefined && entry.value !== null && entry.value !== "") {
      var n = Number(entry.value);
      if (Number.isSafeInteger(n)) return n;
    }
    return fallback;
  }

  function serializeInt(entry, n) {
    if (entry && entry.type && entry.type !== "integer") return String(n);
    return n;
  }

  function makeChoiceRow(ctx, isDisposed, spec) {
    var t = ctx.t, el = ctx.el, button = ctx.button;
    var scope = spec.scope || "global";
    var harness = spec.harness || "";
    var disabled = !!spec.disabled;
    var entry = ctx.entry(spec.key, harness, scope);
    var current = readChoice(entry, spec.fallback);

    var row = el("div", "wob-ctrl-row");
    row.setAttribute("data-wob-row", spec.key);
    var meta = el("div", "wob-ctrl-meta");
    var head = el("div", "wob-ctrl-head");
    head.appendChild(el("span", "wob-ctrl-title", t(spec.label)));
    head.appendChild(el("code", "wob-ctrl-key", spec.key));
    meta.appendChild(head);
    meta.appendChild(el("p", "wob-ctrl-desc", t(spec.desc)));

    var act = el("div", "wob-ctrl-act");
    var seg = el("div", "wob-seg");
    seg.setAttribute("role", "radiogroup");
    seg.setAttribute("aria-label", t(spec.label));
    seg.setAttribute("data-wob-config", spec.key);

    var status = el("span", "wob-row-status");
    status.setAttribute("role", "status");
    status.hidden = true;

    var btns = [];
    function sync(val, busy) {
      btns.forEach(function (pair) {
        pair.btn.setAttribute("aria-checked", String(pair.value === val));
        pair.btn.disabled = disabled || !!busy;
      });
    }

    spec.options.forEach(function (opt) {
      var b = button("wob-seg-btn", t(opt.label), function () {
        if (disabled || opt.value === current) return;
        var prev = current;
        current = opt.value;
        sync(current, true);
        setRowStatus(status, "busy", t("js.onboarding.saving"));
        var selectors = harness ? { harness: harness } : {};
        Promise.resolve(ctx.setConfigWith(spec.key, current, { scope: scope, selectors: selectors })).then(function (r) {
          if (isDisposed()) return;
          if (r && r.ok) {
            ctx.rememberBucket(spec.key, current, harness, scope);
            sync(current, false);
            setRowStatus(status, "ok", t("js.onboarding.saved"));
          } else {
            current = prev;
            sync(current, false);
            setRowStatus(status, "err", t("js.onboarding.save_failed"));
          }
        });
      });
      b.setAttribute("role", "radio");
      b.setAttribute("data-wob-choice", opt.value);
      seg.appendChild(b);
      btns.push({ value: opt.value, btn: b });
    });
    sync(current, false);

    act.appendChild(seg);
    act.appendChild(status);
    row.appendChild(meta);
    row.appendChild(act);
    return row;
  }

  function makeToggleRow(ctx, isDisposed, spec) {
    var t = ctx.t, el = ctx.el, button = ctx.button;
    var scope = spec.scope || "global";
    var harness = spec.harness || "";
    var disabled = !!spec.disabled;
    var entry = ctx.entry(spec.key, harness, scope);
    var on = readToggleOn(entry, spec.fallback);

    var row = el("div", "wob-ctrl-row");
    row.setAttribute("data-wob-row", spec.key);
    var meta = el("div", "wob-ctrl-meta");
    var head = el("div", "wob-ctrl-head");
    head.appendChild(el("span", "wob-ctrl-title", t(spec.label)));
    head.appendChild(el("code", "wob-ctrl-key", spec.key));
    meta.appendChild(head);
    meta.appendChild(el("p", "wob-ctrl-desc", t(spec.desc)));

    var act = el("div", "wob-ctrl-act");
    var seg = el("div", "wob-seg");
    seg.setAttribute("role", "radiogroup");
    seg.setAttribute("aria-label", t(spec.label));
    seg.setAttribute("data-wob-config", spec.key);

    var status = el("span", "wob-row-status");
    status.setAttribute("role", "status");
    status.hidden = true;

    var btns = [];
    function sync(stateOn, busy) {
      btns.forEach(function (pair) {
        pair.btn.setAttribute("aria-checked", String(pair.val === stateOn));
        pair.btn.disabled = disabled || !!busy;
      });
    }

    [
      { val: true, label: "js.onboarding.toggle.on", attr: "on" },
      { val: false, label: "js.onboarding.toggle.off", attr: "off" }
    ].forEach(function (choice) {
      var b = button("wob-seg-btn", t(choice.label), function () {
        if (disabled || choice.val === on) return;
        var prev = on;
        on = choice.val;
        sync(on, true);
        setRowStatus(status, "busy", t("js.onboarding.saving"));
        var wireVal = serializeToggle(entry, on);
        var selectors = harness ? { harness: harness } : {};
        Promise.resolve(ctx.setConfigWith(spec.key, wireVal, { scope: scope, selectors: selectors })).then(function (r) {
          if (isDisposed()) return;
          if (r && r.ok) {
            ctx.rememberBucket(spec.key, wireVal, harness, scope);
            sync(on, false);
            setRowStatus(status, "ok", t("js.onboarding.saved"));
          } else {
            on = prev;
            sync(on, false);
            setRowStatus(status, "err", t("js.onboarding.save_failed"));
          }
        });
      });
      b.setAttribute("role", "radio");
      b.setAttribute("data-wob-choice", choice.attr);
      seg.appendChild(b);
      btns.push({ val: choice.val, btn: b });
    });
    sync(on, false);

    act.appendChild(seg);
    act.appendChild(status);
    row.appendChild(meta);
    row.appendChild(act);
    return row;
  }

  function makeNumberRow(ctx, isDisposed, spec) {
    var t = ctx.t, el = ctx.el;
    var scope = spec.scope || "project";
    var disabled = !!spec.disabled;
    var entry = ctx.entry(spec.key, "", scope);
    var current = readInt(entry, spec.fallback);
    var min = entry && typeof entry.minimum === "number" ? entry.minimum : (spec.min != null ? spec.min : 1);
    var max = entry && typeof entry.maximum === "number" ? entry.maximum : (spec.max != null ? spec.max : 1000000);

    var row = el("div", "wob-ctrl-row");
    row.setAttribute("data-wob-row", spec.key);
    var meta = el("div", "wob-ctrl-meta");
    var head = el("div", "wob-ctrl-head");
    head.appendChild(el("span", "wob-ctrl-title", t(spec.label)));
    head.appendChild(el("code", "wob-ctrl-key", spec.key));
    meta.appendChild(head);
    meta.appendChild(el("p", "wob-ctrl-desc", t(spec.desc)));

    var act = el("div", "wob-ctrl-act");
    var wrap = el("div", "wob-num-wrap");
    var status = el("span", "wob-row-status");
    status.setAttribute("role", "status");
    status.hidden = true;

    var handle = null;
    var input;

    function commitNum(val) {
      if (disabled || val == null || val === current) return;
      var prev = current;
      current = val;
      input.disabled = true;
      setRowStatus(status, "busy", t("js.onboarding.saving"));
      var wireVal = serializeInt(entry, val);
      Promise.resolve(ctx.setConfigWith(spec.key, wireVal, { scope: scope, selectors: {} })).then(function (r) {
        if (isDisposed()) return;
        input.disabled = disabled;
        if (r && r.ok) {
          ctx.rememberBucket(spec.key, wireVal, "", scope);
          setRowStatus(status, "ok", t("js.onboarding.saved"));
        } else {
          current = prev;
          if (handle && typeof handle.setValue === "function") handle.setValue(prev);
          else input.value = String(prev);
          setRowStatus(status, "err", t("js.onboarding.save_failed"));
        }
      });
    }

    if (window.WsNumericInput && typeof window.WsNumericInput.create === "function") {
      handle = window.WsNumericInput.create({
        value: current,
        min: min,
        max: max,
        className: "wob-num-input",
        ariaLabel: t(spec.label),
        onCommit: commitNum
      });
      input = handle.input;
    } else {
      input = el("input", "ws-num-input wob-num-input");
      input.setAttribute("type", "text");
      input.setAttribute("inputmode", "numeric");
      input.setAttribute("aria-label", t(spec.label));
      input.value = String(current);
      input.addEventListener("change", function () {
        var n = Number(String(input.value || "").trim());
        if (Number.isSafeInteger(n) && n >= min && n <= max) commitNum(n);
        else input.value = String(current);
      });
    }
    input.setAttribute("data-wob-config", spec.key);
    input.disabled = disabled;
    wrap.appendChild(input);
    if (spec.unit) wrap.appendChild(el("span", "wob-num-unit", t(spec.unit)));

    act.appendChild(wrap);
    act.appendChild(status);
    row.appendChild(meta);
    row.appendChild(act);
    return row;
  }

  function makeTextRow(ctx, isDisposed, spec) {
    var t = ctx.t, el = ctx.el, button = ctx.button;
    var scope = spec.scope || "project";
    var disabled = !!spec.disabled;
    var entry = ctx.entry(spec.key, "", scope);
    var current = entry && typeof entry.value === "string" ? entry.value : (spec.fallback || "");

    var row = el("div", "wob-ctrl-row wob-ctrl-row-stack");
    row.setAttribute("data-wob-row", spec.key);
    var meta = el("div", "wob-ctrl-meta");
    var head = el("div", "wob-ctrl-head");
    head.appendChild(el("span", "wob-ctrl-title", t(spec.label)));
    head.appendChild(el("code", "wob-ctrl-key", spec.key));
    meta.appendChild(head);
    meta.appendChild(el("p", "wob-ctrl-desc", t(spec.desc)));

    var act = el("div", "wob-ctrl-act wob-ctrl-act-wide");
    var form = el("form", "wob-text-form");
    var input = el("input", "wob-input wob-text-input");
    input.setAttribute("type", "text");
    input.setAttribute("data-wob-config", spec.key);
    input.setAttribute("aria-label", t(spec.label));
    if (spec.placeholder) input.setAttribute("placeholder", spec.placeholder);
    input.value = current;
    input.disabled = disabled;

    var saveBtn = button("wob-btn wob-ghost wob-save-btn", t("js.onboarding.save"), null);
    saveBtn.type = "submit";
    saveBtn.disabled = true;

    var status = el("span", "wob-row-status");
    status.setAttribute("role", "status");
    status.hidden = true;

    input.addEventListener("input", function () {
      saveBtn.disabled = disabled || input.value === current;
    });

    form.addEventListener("submit", function (e) {
      if (e && typeof e.preventDefault === "function") e.preventDefault();
      if (disabled || input.value === current) return;
      var nextVal = input.value.trim();
      var prev = current;
      input.disabled = true;
      saveBtn.disabled = true;
      setRowStatus(status, "busy", t("js.onboarding.saving"));
      var req = nextVal === ""
        ? ctx.resetConfig(spec.key, { scope: scope, selectors: {} })
        : ctx.setConfigWith(spec.key, nextVal, { scope: scope, selectors: {} });
      Promise.resolve(req).then(function (r) {
        if (isDisposed()) return;
        input.disabled = disabled;
        if (r && r.ok) {
          current = nextVal;
          input.value = nextVal;
          ctx.rememberBucket(spec.key, nextVal, "", scope);
          setRowStatus(status, "ok", t("js.onboarding.saved"));
        } else {
          input.value = prev;
          saveBtn.disabled = disabled;
          setRowStatus(status, "err", t("js.onboarding.save_failed"));
        }
      });
    });

    form.appendChild(input);
    form.appendChild(saveBtn);
    act.appendChild(form);
    act.appendChild(status);
    row.appendChild(meta);
    row.appendChild(act);
    return row;
  }

  // ---- Chapter 5: Compaction & Context Management ---------------------------
  function mountCompaction(ctx, host) {
    var t = ctx.t, el = ctx.el;
    var disposed = false;
    var isDisposed = function () { return disposed; };
    var root = el("div", "wob-step wob-compaction");
    root.setAttribute("data-onboarding-step", "compaction");
    host.appendChild(root);

    function render() {
      if (disposed) return;
      var nonSW = typeof ctx.isNonSWCopy === "function"
        ? !!ctx.isNonSWCopy()
        : !!(window.WsWorkflowModeUI && typeof window.WsWorkflowModeUI.isNonSWCopy === "function" && window.WsWorkflowModeUI.isNonSWCopy(ctx.state.projectSnapshot || ctx.state.snapshot));
      root.textContent = "";
      root.appendChild(el("h3", "wob-step-title", t("js.onboarding.compaction.title")));
      root.appendChild(el("p", "wob-step-lead", t("js.onboarding.compaction.lead")));

      var cadence = el("div", "wob-cadence-grid");
      [
        { tone: "soft", badge: "70%", title: "js.onboarding.compaction.soft.title", body: "js.onboarding.compaction.soft.body" },
        { tone: "hard", badge: "80%", title: "js.onboarding.compaction.hard.title", body: "js.onboarding.compaction.hard.body" }
      ].forEach(function (card) {
        var box = el("article", "wob-cadence-card");
        box.setAttribute("data-tone", card.tone);
        var top = el("div", "wob-cadence-top");
        top.appendChild(el("span", "wob-cadence-badge", card.badge));
        top.appendChild(el("h4", "wob-overview-title", t(card.title)));
        box.appendChild(top);
        box.appendChild(el("p", "wob-overview-body", t(card.body)));
        cadence.appendChild(box);
      });
      root.appendChild(cadence);

      var modeSection = el("section", "wob-ctrl-section");
      modeSection.appendChild(el("p", "wob-sub", t("js.onboarding.compaction.modes_title")));
      var modeList = el("div", "wob-ctrl-list");
      modeList.appendChild(makeChoiceRow(ctx, isDisposed, {
        key: "compaction.lead_mode",
        scope: "global",
        harness: "*",
        label: nonSW ? "js.onboarding.compaction.non_sw.lead_mode.label" : "js.onboarding.compaction.lead_mode.label",
        desc: nonSW ? "js.onboarding.compaction.non_sw.lead_mode.desc" : "js.onboarding.compaction.lead_mode.desc",
        fallback: "ws",
        options: [
          { value: "ws", label: "js.onboarding.compaction.mode.ws" },
          { value: "native", label: "js.onboarding.compaction.mode.native" }
        ]
      }));
      modeList.appendChild(makeChoiceRow(ctx, isDisposed, {
        key: "compaction.worker_mode",
        scope: "global",
        harness: "*",
        label: nonSW ? "js.onboarding.compaction.non_sw.worker_mode.label" : "js.onboarding.compaction.worker_mode.label",
        desc: nonSW ? "js.onboarding.compaction.non_sw.worker_mode.desc" : "js.onboarding.compaction.worker_mode.desc",
        fallback: "ws",
        options: [
          { value: "ws", label: "js.onboarding.compaction.mode.ws" },
          { value: "native", label: "js.onboarding.compaction.mode.native" }
        ]
      }));
      modeSection.appendChild(modeList);
      root.appendChild(modeSection);

      var threshSection = el("section", "wob-ctrl-section");
      threshSection.appendChild(el("p", "wob-sub", t(nonSW ? "js.onboarding.compaction.non_sw.thresholds_title" : "js.onboarding.compaction.thresholds_title")));
      var slot = el("div", "wob-cmp-slot");
      slot.setAttribute("data-wob-cmp-slot", "1");

      function slotOf(key) {
        var e = ctx.entry(key, "*", "global");
        return {
          key: key,
          raw: e && typeof e.value === "string" ? e.value : undefined,
          editable: !e || e.editable !== false
        };
      }

      if (window.WsCompactionWidget && typeof window.WsCompactionWidget.render === "function") {
        var widget = window.WsCompactionWidget.render({
          mode: "hub",
          initialRole: "lead",
          values: {
            lead_advisory: slotOf("compaction.lead_advisory"),
            lead_hard: slotOf("compaction.lead_hard"),
            worker_advisory: slotOf("compaction.worker_advisory"),
            worker_hard: slotOf("compaction.worker_hard")
          },
          onSaveKey: function (key, formatted) {
            return Promise.resolve(ctx.setConfigWith(key, formatted, { scope: "global", selectors: { harness: "*" } })).then(function (r) {
              if (!r || !r.ok) throw new Error("save_failed");
              ctx.rememberBucket(key, formatted, "*", "global");
              return r;
            });
          },
          t: t
        });
        slot.appendChild(widget);
      }
      threshSection.appendChild(slot);
      root.appendChild(threshSection);
    }

    render();
    return {
      sync: render,
      dispose: function () { disposed = true; root.remove(); }
    };
  }

  // ---- Chapter 6: Worktree Management (Project Scope) -----------------------
  function discoverProfiles(projectSnap) {
    var names = ["full", "housekeeping"];
    var list = projectSnap && Array.isArray(projectSnap.entries) ? projectSnap.entries : [];
    for (var i = 0; i < list.length; i++) {
      var k = list[i] && list[i].key;
      if (typeof k === "string" && k.indexOf("worktree.profile.") === 0) {
        var nm = k.slice("worktree.profile.".length);
        if (nm && nm !== "*" && names.indexOf(nm) < 0) names.push(nm);
      }
    }
    return names;
  }

  function mountWorktree(ctx, host) {
    var t = ctx.t, el = ctx.el;
    var disposed = false;
    var isDisposed = function () { return disposed; };
    var root = el("div", "wob-step wob-worktree");
    root.setAttribute("data-onboarding-step", "worktree");
    host.appendChild(root);

    function render() {
      if (disposed) return;
      root.textContent = "";
      root.appendChild(el("h3", "wob-step-title", t("js.onboarding.worktree.title")));
      root.appendChild(el("p", "wob-step-lead", t("js.onboarding.worktree.lead")));

      var grid = el("div", "wob-overview-grid");
      [
        { tag: "01", title: "js.onboarding.worktree.card.isolation.title", body: "js.onboarding.worktree.card.isolation.body" },
        { tag: "02", title: "js.onboarding.worktree.card.lifecycle.title", body: "js.onboarding.worktree.card.lifecycle.body" },
        { tag: "03", title: "js.onboarding.worktree.card.profiles.title", body: "js.onboarding.worktree.card.profiles.body" }
      ].forEach(function (card) {
        var art = el("article", "wob-overview-card");
        art.appendChild(el("span", "wob-overview-tag", card.tag));
        art.appendChild(el("h4", "wob-overview-title", t(card.title)));
        art.appendChild(el("p", "wob-overview-body", t(card.body)));
        grid.appendChild(art);
      });
      root.appendChild(grid);

      var profRow = el("div", "wob-profile-bar");
      profRow.appendChild(el("span", "wob-profile-lbl", t("js.onboarding.worktree.profiles_label")));
      var chips = el("div", "wob-profile-chips");
      discoverProfiles(ctx.projectSnapshot()).forEach(function (name) {
        chips.appendChild(el("code", "wob-profile-chip", name));
      });
      profRow.appendChild(chips);
      root.appendChild(profRow);

      var projOk = ctx.projectAvailable();
      var section = el("section", "wob-ctrl-section");
      var subHead = el("div", "wob-sub-row");
      subHead.appendChild(el("p", "wob-sub", t("js.onboarding.worktree.controls_title")));
      subHead.appendChild(el("span", "wob-scope-pill", t("js.onboarding.scope.project")));
      section.appendChild(subHead);

      if (!projOk) {
        var warn = el("p", "wob-note wob-scope-banner", t("js.onboarding.project_scope_unavailable"));
        warn.setAttribute("data-wob-project-unavailable", "1");
        section.appendChild(warn);
      }

      var list = el("div", "wob-ctrl-list");
      list.appendChild(makeTextRow(ctx, isDisposed, {
        key: "worktree_pool",
        scope: "project",
        disabled: !projOk,
        label: "js.onboarding.worktree.pool.label",
        desc: "js.onboarding.worktree.pool.desc",
        placeholder: "$(GitRoot)/../.ws-worktrees/$(GitRootDirName)",
        fallback: ""
      }));
      list.appendChild(makeNumberRow(ctx, isDisposed, {
        key: "worktree.nudge_stale_days",
        scope: "project",
        disabled: !projOk,
        label: "js.onboarding.worktree.stale_days.label",
        desc: "js.onboarding.worktree.stale_days.desc",
        unit: "js.onboarding.unit.days",
        min: 1,
        max: 3650,
        fallback: 7
      }));
      list.appendChild(makeNumberRow(ctx, isDisposed, {
        key: "worktree.nudge_preserved_gb",
        scope: "project",
        disabled: !projOk,
        label: "js.onboarding.worktree.preserved_gb.label",
        desc: "js.onboarding.worktree.preserved_gb.desc",
        unit: "js.onboarding.unit.gb",
        min: 1,
        max: 10000,
        fallback: 1
      }));
      section.appendChild(list);
      root.appendChild(section);
    }

    render();
    return {
      sync: render,
      dispose: function () { disposed = true; root.remove(); }
    };
  }

  // ---- Chapter 7: Review & Quality Gates (Project Scope) --------------------
  function mountReviewGates(ctx, host) {
    var t = ctx.t, el = ctx.el;
    var disposed = false;
    var isDisposed = function () { return disposed; };
    var root = el("div", "wob-step wob-review-gates");
    root.setAttribute("data-onboarding-step", "review-gates");
    host.appendChild(root);

    function render() {
      if (disposed) return;
      root.textContent = "";
      root.appendChild(el("h3", "wob-step-title", t("js.onboarding.review.title")));
      root.appendChild(el("p", "wob-step-lead", t("js.onboarding.review.lead")));

      var grid = el("div", "wob-overview-grid");
      [
        { tag: "01", title: "js.onboarding.review.stage1.title", body: "js.onboarding.review.stage1.body" },
        { tag: "02", title: "js.onboarding.review.stage2.title", body: "js.onboarding.review.stage2.body" },
        { tag: "03", title: "js.onboarding.review.stage3.title", body: "js.onboarding.review.stage3.body" }
      ].forEach(function (card) {
        var art = el("article", "wob-overview-card");
        art.appendChild(el("span", "wob-overview-tag", card.tag));
        art.appendChild(el("h4", "wob-overview-title", t(card.title)));
        art.appendChild(el("p", "wob-overview-body", t(card.body)));
        grid.appendChild(art);
      });
      root.appendChild(grid);

      var projOk = ctx.projectAvailable();
      var section = el("section", "wob-ctrl-section");
      var subHead = el("div", "wob-sub-row");
      subHead.appendChild(el("p", "wob-sub", t("js.onboarding.review.controls_title")));
      subHead.appendChild(el("span", "wob-scope-pill", t("js.onboarding.scope.project")));
      section.appendChild(subHead);

      if (!projOk) {
        var warn = el("p", "wob-note wob-scope-banner", t("js.onboarding.project_scope_unavailable"));
        warn.setAttribute("data-wob-project-unavailable", "1");
        section.appendChild(warn);
      }

      var sageOpts = [
        { value: "off", label: "js.onboarding.review.posture.off" },
        { value: "ask", label: "js.onboarding.review.posture.ask" },
        { value: "auto", label: "js.onboarding.review.posture.auto" }
      ];

      var list = el("div", "wob-ctrl-list");
      list.appendChild(makeChoiceRow(ctx, isDisposed, {
        key: "sage_review_design",
        scope: "project",
        disabled: !projOk,
        label: "js.onboarding.review.sage_design.label",
        desc: "js.onboarding.review.sage_design.desc",
        fallback: "off",
        options: sageOpts
      }));
      list.appendChild(makeChoiceRow(ctx, isDisposed, {
        key: "sage_review",
        scope: "project",
        disabled: !projOk,
        label: "js.onboarding.review.sage_completeness.label",
        desc: "js.onboarding.review.sage_completeness.desc",
        fallback: "auto",
        options: sageOpts
      }));
      list.appendChild(makeToggleRow(ctx, isDisposed, {
        key: "ticket_review_auto_ack",
        scope: "project",
        disabled: !projOk,
        label: "js.onboarding.review.auto_ack.label",
        desc: "js.onboarding.review.auto_ack.desc",
        fallback: false
      }));
      list.appendChild(makeChoiceRow(ctx, isDisposed, {
        key: "review_phase",
        scope: "project",
        disabled: !projOk,
        label: "js.onboarding.review.phase.label",
        desc: "js.onboarding.review.phase.desc",
        fallback: "lite",
        options: [
          { value: "off", label: "js.onboarding.review.phase.off" },
          { value: "lite", label: "js.onboarding.review.phase.lite" },
          { value: "full", label: "js.onboarding.review.phase.full" }
        ]
      }));
      list.appendChild(makeChoiceRow(ctx, isDisposed, {
        key: "review.watermark_mode",
        scope: "project",
        disabled: !projOk,
        label: "js.onboarding.review.watermark_mode.label",
        desc: "js.onboarding.review.watermark_mode.desc",
        fallback: "nudge",
        options: [
          { value: "require", label: "js.onboarding.review.watermark.require" },
          { value: "nudge", label: "js.onboarding.review.watermark.nudge" },
          { value: "off", label: "js.onboarding.review.watermark.off" }
        ]
      }));
      list.appendChild(makeNumberRow(ctx, isDisposed, {
        key: "review.watermark_merges",
        scope: "project",
        disabled: !projOk,
        label: "js.onboarding.review.watermark_merges.label",
        desc: "js.onboarding.review.watermark_merges.desc",
        unit: "js.onboarding.unit.merges",
        min: 1,
        max: 10000,
        fallback: 10
      }));
      list.appendChild(makeNumberRow(ctx, isDisposed, {
        key: "review.watermark_lines",
        scope: "project",
        disabled: !projOk,
        label: "js.onboarding.review.watermark_lines.label",
        desc: "js.onboarding.review.watermark_lines.desc",
        unit: "js.onboarding.unit.lines",
        min: 1,
        max: 1000000,
        fallback: 30000
      }));
      section.appendChild(list);
      root.appendChild(section);
    }

    render();
    return {
      sync: render,
      dispose: function () { disposed = true; root.remove(); }
    };
  }

  NS.compaction = { mount: mountCompaction };
  NS.worktree = { mount: mountWorktree, discoverProfiles: discoverProfiles };
  NS["review-gates"] = { mount: mountReviewGates };
})();
