// One smart tooltip per routing card. Dismissal survives graph replacement;
// only physical pointer movement outside the dismissed node releases it.
(function () {
  "use strict";

  const M = window.WsTierModel, G = window.WsTierGraph;
  const tr = (...args) => window.wsT(...args);
  const el = G.el;

  const pinDisplay = G.pinDisplay;

  function create(options) {
    const tip = el("div", "tr-tip");
    tip.setAttribute("role", "tooltip");
    tip.hidden = true;
    options.card.append(tip);
    let active = "", activeAnchor = null, dismissed = "", disposed = false;
    let pointerX = 0, pointerY = 0, dismissedX = 0, dismissedY = 0;

    function nodeAnchor(anchor) {
      return anchor && anchor.closest ? anchor.closest("[data-node]") : null;
    }
    function nameOf(anchor) {
      const node = nodeAnchor(anchor);
      return node && node.dataset.node || "";
    }
    function move(e) {
      const changed = e.clientX !== dismissedX || e.clientY !== dismissedY;
      pointerX = e.clientX;
      pointerY = e.clientY;
      if (!dismissed || !changed || nameOf(e.target) === dismissed) return;
      dismissed = "";
    }
    window.addEventListener("pointermove", move);
    function hide() {
      tip.hidden = true;
      tip.classList.remove("on");
      active = "";
      activeAnchor = null;
    }
    function isDismissed(anchor) {
      return !!dismissed && nameOf(anchor) === dismissed;
    }
    function dismiss(anchor) {
      // Also accept a pointer event so a press can supply its exact position
      // before the first pointermove observed by this card.
      const event = anchor && anchor.target ? anchor : null;
      const target = event ? event.target : anchor || activeAnchor;
      dismissed = nameOf(target) || active;
      dismissedX = event && Number.isFinite(event.clientX) ? event.clientX : pointerX;
      dismissedY = event && Number.isFinite(event.clientY) ? event.clientY : pointerY;
      hide();
    }
    function pathText(route, node) {
      const parts = [pinDisplay(route, route.token || node.name)];
      (route.hops || []).forEach(function (hop) {
        // Terminal hop.to contains the server's fallback harness, which says
        // nothing about the caller that will eventually use this route.
        if (hop.via === "caller" || hop.via === "caller_sink") parts.push(tr("js.settings.tier_routing.caller.title"));
        else if (hop.via === "@caller" || hop.via === "@lead") parts.push(hop.via);
        else if (hop.to) parts.push(pinDisplay(route, hop.to));
      });
      return parts.join(" › ");
    }
    function show(node, anchor) {
      if (disposed) return;
      if (!node || !anchor || (options.isDragging && options.isDragging()) ||
          (options.isSelected && options.isSelected(node.name)) || dismissed === node.name) {
        hide();
        return;
      }
      if (active === node.name) return;
      const view = options.getView(), dest = M.destOfNode(view, node);
      const route = M.primaryRoute(node), edges = node.edges || [], single = M.nodeIsSingleSource(node);
      tip.className = "tr-tip d-" + dest;
      const head = el("div", "tt-hd");
      head.append(el("span", "sw k-" + node.kind), el("b", "", node.name));
      if (node.kind === "role" && (single || node.size)) {
        const sz = el("span", "sz tier-sz");
        sz.append(G.tierIcon(single && M.singleSourceTier ? M.singleSourceTier(node) : node.size));
        head.append(sz);
      }
      const kind = node.kind === "user" ? tr("js.settings.tier_routing.kind.user")
        : node.kind === "role" ? tr("js.settings.tier_routing.kind.role") : tr("js.settings.tier_routing.kind.group");
      head.append(el("span", "tt-kind", kind));
      tip.replaceChildren(head);
      const description = G.roleDescription(node);
      if (description) tip.append(el("p", "tt-desc", description));
      const summary = G.resolvedSummary(view, node), line = el("div", "tt-route");
      line.append(document.createTextNode(node.name + " → "), el("em", "", summary));
      const details = el("dl");
      function row(label, value) {
        const dd = el("dd");
        if (typeof value === "string") dd.textContent = value;
        else dd.append(value);
        details.append(el("dt", "", label), dd);
      }
      const final = el("span", "", M.isDynamicRoute(route) ? G.destLabel(dest) : (summary || G.destLabel(dest)));
      if (M.isDynamicRoute(route)) final.append(el("span", "tt-dynamic", " · " + tr("js.settings.tier_routing.dynamic.badge")));
      row(tr("js.settings.tier_routing.tip.final_dest"), final);
      row(tr("js.settings.tier_routing.tip.direct_target"), G.directTargetText(node, edges.find(function (e) { return e.selector === "*"; })));
      if (node.kind === "role") row(tr("js.settings.tier_routing.tip.req_size"), G.tierIcon(single && M.singleSourceTier ? M.singleSourceTier(node) : node.size));
      else row(tr("js.settings.tier_routing.tip.children"), String((node.inbound || []).length));
      const title = G.roleTitle(node);
      if (title !== node.name) row(tr("js.settings.tier_routing.tip.display_name"), title);
      if (!single) edges.filter(function (e) { return e.selector !== "*"; }).forEach(function (edge) {
        const resolved = (node.routes || []).find(function (r) { return r.size === edge.selector; });
        let value = G.directTargetText(node, edge);
        if (resolved && !M.isDynamicRoute(resolved)) {
          const hint = G.resolvedSummary(view, Object.assign({}, node, { size: edge.selector, routes: [resolved] }));
          if (hint && hint !== value) value += " → " + hint;
        }
        const dt = el("dt", "tier-dt");
        dt.append(document.createTextNode(tr("js.settings.tier_routing.tip.size_exc", "").trim() + " "), G.tierIcon(edge.selector));
        const dd = el("dd", "", value);
        details.append(dt, dd);
      });
      tip.append(line, details);
      if (route) tip.append(el("div", "tt-path", pathText(route, node)));
      tip.append(el("div", "tt-foot", tr("js.settings.tier_routing.tip.click_edit")));
      tip.hidden = false;
      tip.classList.add("on");
      active = node.name;
      activeAnchor = anchor;
      const r = anchor.getBoundingClientRect(), box = tip.getBoundingClientRect();
      const w = box.width || tip.offsetWidth || 0, h = box.height || tip.offsetHeight || 0;
      const x = Math.max(8, Math.min(r.left + 14, window.innerWidth - w - 8));
      let y = r.bottom + 6;
      if (y + h > window.innerHeight - 8) y = r.top - h - 6;
      y = Math.max(8, Math.min(y, window.innerHeight - h - 8));
      tip.style.left = Math.round(x) + "px";
      tip.style.top = Math.round(y) + "px";
    }
    function dispose() {
      window.removeEventListener("pointermove", move);
      hide();
      dismissed = "";
      pointerX = pointerY = dismissedX = dismissedY = 0;
      disposed = true;
    }
    return { show: show, hide: hide, dismiss: dismiss, isDismissed: isDismissed, dispose: dispose, el: tip };
  }

  window.WsTierTip = { create: create };
})();
