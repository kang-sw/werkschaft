/* Settings sidebar: a uniform two-depth tree. Every section sits under exactly one group header;
 * a group with no visible child renders nothing, and dividers are CSS (see .snav-group-lbl), so a
 * hidden group can never leave a dangling separator. Loaded before dashboard-settings.js. */
(function () {
  "use strict";
  // item: [section id, optional nav-label key]; no label key means the section's own title.
  var groups = [
    {id: "workflow", label: "js.settings.nav.workflow", items: [["workflow"], ["execution"], ["compaction"], ["review"], ["prompts"]]},
    {id: "appearance", label: "js.settings.nav.appearance", items: [["appearance"]]},
    {id: "scenery", label: "js.settings.nav.scenery", items: [["scenery"]]},
    {id: "agents-models", label: "js.settings.nav.agents_models", items: [["tiers"], ["tier_routing"], ["agents"]]},
    {id: "account-auth", label: "js.settings.nav.account_auth", items: [["account"], ["voice"]]},
    {id: "companion", label: "js.settings.nav.companion", items: [
      ["companion", "js.settings.nav.companion_general"], ["companion_avatars"], ["companion_soul"]
    ]},
    {id: "system-adapters", label: "js.settings.nav.system_adapters", items: [["hosted"], ["adapters"], ["extensions"]]}
  ];
  var order = [];
  groups.forEach(function (group) { group.items.forEach(function (item) { order.push(item[0]); }); });

  // ctx: {el, button, append, tr, sectionName, active, visible(name), select(name)}
  function render(ctx) {
    var nodes = [];
    groups.forEach(function (group) {
      var shown = group.items.filter(function (item) { return ctx.visible(item[0]); });
      if (!shown.length) return;
      var label = ctx.el("div", "snav-group-lbl", ctx.tr(group.label));
      label.dataset.settingsNavGroup = group.id;
      label.setAttribute("aria-hidden", "true");
      nodes.push(label);
      shown.forEach(function (item) {
        var name = item[0];
        var node = ctx.button("snav-btn", "", function () { ctx.select(name); });
        node.dataset.settingsSection = name;
        node.setAttribute("aria-current", String(name === ctx.active));
        var kids = [ctx.el("span", "dot none")];
        if (item[1]) {
          // The short label loses its group when headers are hidden (narrow, screen readers): keep the full title.
          node.setAttribute("aria-label", ctx.sectionName(name) + " \u00b7 " + ctx.tr(item[1]));
          kids.push(ctx.el("span", "snav-lbl-sub", ctx.tr(item[1])), ctx.el("span", "snav-lbl-full", ctx.sectionName(name)));
        } else kids.push(ctx.el("span", "", ctx.sectionName(name)));
        kids.push(ctx.el("span", "cnt"));
        nodes.push(ctx.append.apply(null, [node].concat(kids)));
      });
    });
    return nodes;
  }

  function cloudIcon() {
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", "i");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    var path = document.createElementNS("http://www.w3.org/2000/svg", "path");
    path.setAttribute("d", "M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z");
    svg.append(path);
    return svg;
  }

  function syncCard(ctx) {
    var toggle = ctx.button("tg", "");
    toggle.disabled = true;
    toggle.setAttribute("role", "switch");
    toggle.setAttribute("aria-checked", "false");
    toggle.setAttribute("aria-label", ctx.tr("js.settings.sync.title"));
    var sync = ctx.button("btn", ctx.tr("js.settings.sync.disabled"));
    sync.disabled = true;
    return ctx.append(ctx.el("div", "sync-card"), ctx.append(ctx.el("div", "sync-card-left"),
      ctx.append(ctx.el("div", "sync-card-title"), cloudIcon(), ctx.el("strong", "", ctx.tr("js.settings.sync.title")), ctx.el("span", "tag", ctx.tr("js.settings.sync.planned"))),
      ctx.el("div", "sync-card-desc", ctx.tr("js.settings.sync.description"))),
      ctx.append(ctx.el("div", "settings-sync-actions"), toggle, sync));
  }

  function buildCompactionWidget(ctx, items, byKey, compactionRole) {
    if (!window.WsCompactionWidget) return null;
    var rows = ctx.rows, scope = ctx.getScope(), selection = ctx.getSelection();
    var bucket = rows.activeBucket("compaction", items);
    var slotMap = [
      ["lead_advisory", "compaction.lead_advisory"],
      ["lead_hard", "compaction.lead_hard"],
      ["worker_advisory", "compaction.worker_advisory"],
      ["worker_hard", "compaction.worker_hard"]
    ];
    var found = {}, leadMatched = false, workerMatched = false;
    slotMap.forEach(function (pair) {
      var slot = pair[0], key = pair[1];
      var listRows = byKey.get(key) || [];
      var cur = listRows.find(function (e) { return e.selectors.harness === bucket; });
      var kSpec = ctx.specFor(key);
      if (!cur || !kSpec) return;
      found[slot] = { entry: cur, spec: kSpec };
      if (ctx.matches(cur, kSpec)) {
        if (slot.startsWith("lead_")) leadMatched = true;
        else workerMatched = true;
      }
    });
    if (!leadMatched && !workerMatched) return null;
    var initialRole = compactionRole;
    if (workerMatched && !leadMatched) initialRole = "worker";
    else if (leadMatched && !workerMatched) initialRole = "lead";
    var widgetValues = {};
    slotMap.forEach(function (pair) {
      var slot = pair[0], info = found[slot];
      if (!info) return;
      var entry = info.entry, kSpec = info.spec, canEdit = ctx.editable(entry, kSpec);
      var val = scope === "builtin" ? entry.default : rows.selected(entry);
      if (val === undefined) val = entry.value;
      if (ctx.extension.value) val = ctx.extension.value(entry, selection, val);
      var hBucket = entry.selectors && entry.selectors.harness;
      var keySuffix = hBucket && hBucket !== "*" ? "." + hBucket : "";
      widgetValues[slot] = {
        key: entry.key, raw: val, defaultRaw: entry.default, keyLabel: entry.key + keySuffix,
        description: ctx.tr(kSpec.description), editable: canEdit,
        lockReason: !canEdit ? rows.reasonLabel(entry, kSpec) : "",
        overridden: rows.selected(entry) !== undefined,
        hasDraft: !!(ctx.extension.hasDraft && ctx.extension.hasDraft(entry, selection)),
        entry: entry, spec: kSpec, warnings: rows.renderWarnings(entry),
        renderProvenance: function () { return rows.renderKeyProvenance(entry, kSpec); },
        onMountField: function (fieldEl) {
          if (ctx.extension.renderRow) {
            ctx.extension.renderRow({
              entry: entry, spec: kSpec, selection: selection, row: fieldEl, control: fieldEl, form: fieldEl, editable: canEdit,
              syncDrawer: function () {
                var existing = fieldEl.querySelector(".layer-drawer");
                if (existing && existing.isConnected) {
                  var fresh = rows.buildLayerDrawer(entry, kSpec, existing.id);
                  fresh.hidden = existing.hidden;
                  existing.replaceWith(fresh);
                }
              }
            });
          }
        }
      };
    });
    return window.WsCompactionWidget.render({
      mode: "settings", queueKey: scope + ":" + (selection.target || "") + ":" + bucket,
      initialRole: initialRole, onRoleChange: ctx.setCompactionRole,
      values: widgetValues, onSaveKey: rows.boundSubmit(), t: ctx.tr
    });
  }

  window.WsSettingsNav = {groups: groups, order: order, render: render, syncCard: syncCard, buildCompactionWidget: buildCompactionWidget};
})();
