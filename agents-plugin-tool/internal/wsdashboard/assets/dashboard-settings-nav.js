/* Settings sidebar: a uniform two-depth tree. Every section sits under exactly one group header;
 * a group with no visible child renders nothing, and dividers are CSS (see .snav-group-lbl), so a
 * hidden group can never leave a dangling separator. Loaded before dashboard-settings.js. */
(function () {
  "use strict";
  // item: [section id, optional nav-label key]; no label key means the section's own title.
  var groups = [
    {id: "workflow", label: "js.settings.nav.workflow", items: [["workflow"], ["execution"], ["compaction"], ["review"], ["prompts"]]},
    {id: "appearance", label: "js.settings.nav.appearance", items: [["appearance"]]},
    {id: "agents-models", label: "js.settings.nav.agents_models", items: [["agents"], ["tier_routing"]]},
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

  window.WsSettingsNav = {groups: groups, order: order, render: render};
})();
