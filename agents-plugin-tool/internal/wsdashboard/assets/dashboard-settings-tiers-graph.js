// Tier routing editor graph: the DOM half. It draws the daemon's description
// of the graph (compact node cards in columns by depth, the terminal palette
// on the right, wires between them, the project's bare-size card) and patches
// hover focus by toggling classes. Edits and drags live in the other modules;
// this one only reads host.S (the editor state) and calls the host back.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const tr = (...args) => window.wsT(...args);
  const SVG = "http://www.w3.org/2000/svg";

  function el(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined) node.textContent = text;
    return node;
  }
  function btn(cls, text, handler, title) {
    const node = el("button", cls, text);
    node.type = "button";
    if (handler) node.addEventListener("click", handler);
    if (title) { node.title = title; node.setAttribute("aria-label", title); }
    return node;
  }
  function svgEl(tag) { return document.createElementNS(SVG, tag); }

  const isNodeSel = (S, name) => !!S.selected && S.selected.type === "node" && S.selected.name === name;

  // chipText is one size exception: the size, then where it goes.
  function chipText(selector, edge) {
    const size = edge.size || "*";
    let to;
    if (edge.kind === "caller") to = tr("js.settings.tier_routing.chip.caller");
    else if (edge.kind === "harness") to = size === "*" ? edge.to + ".*" : (size === selector ? edge.to : edge.to + "." + M.sh(size));
    else to = edge.to + (edge.kind === "node" && size !== "*" ? ":" + M.sh(size) : "");
    return M.sh(selector) + "→" + to;
  }

  // ---- route chips (the dock, the inspector, a bare row's tooltip)
  function routeChips(route, empty) {
    const wrap = el("span", "route");
    if (!route) { wrap.append(el("span", "hint", empty || "")); return wrap; }
    if (route.error) { wrap.append(el("code", "hop", route.token || ""), el("span", "arrow", "→"), el("span", "err", route.error)); return wrap; }
    wrap.append(el("code", "hop start", route.token));
    const hops = route.hops || [];
    hops.forEach(function (hop, i) {
      wrap.append(el("span", "arrow", "→"));
      let text = hop.to;
      if (hop.via === "fallthrough") text += " · " + tr("js.settings.tier_routing.trace.bare");
      if (hop.via === "caller") text += " · " + tr("js.settings.tier_routing.trace.caller");
      if (hop.via === "alias") text += " · " + tr("js.settings.tier_routing.trace.alias") + " " + hop.from;
      const chip = el("code", "hop" + (hop.via === "caller" || hop.via === "fallthrough" ? " fall" : "") + (i === hops.length - 1 ? " end" : ""), text);
      chip.dataset.via = hop.via;
      wrap.append(chip);
    });
    if (route.bundle && !hops.length) wrap.lastChild.classList.add("end");
    const binding = route.binding_error ? el("span", "err", route.binding_error)
      : el("span", "binding", [route.harness, route.provider, route.model, route.effort].filter(Boolean).join(" · "));
    if (route.unavailable) binding.dataset.tierUnavailable = route.harness;
    wrap.append(binding);
    if (route.availability_unknown) {
      const note = el("span", "unknown", route.availability_unknown);
      note.dataset.tierAvailabilityUnknown = route.harness;
      wrap.append(note);
    }
    return wrap;
  }

  // ---- node cards
  function nodeCard(host, node) {
    const S = host.S, isRole = node.kind === "role";
    const own = node.overrides && Object.keys(node.overrides).length;
    const card = el("div", "node kind-" + node.kind + (own ? " over" : "") + (isNodeSel(S, node.name) ? " sel" : ""));
    card.dataset.node = node.name;
    card.dataset.id = "n:" + node.name;
    card.tabIndex = 0;
    card.setAttribute("role", "button");
    const title = isRole && node.name === "worker-supervisor-triage"
      ? tr("js.settings.tier_routing.role.worker_supervisor_triage")
      : isRole && node.name === "worker-supervisor-alert"
        ? tr("js.settings.tier_routing.role.worker_supervisor_alert")
        : isRole && node.name === "compaction-summary"
          ? tr("js.settings.tier_routing.role.compaction_summary") : node.name;
    card.setAttribute("aria-label", title);
    card.title = node.name;
    if (!isRole) card.dataset.drop = "node:" + node.name;
    card.append(el("span", "dot"), el("b", "nm", title));
    if (isRole) card.append(el("span", "sz", M.sh(node.size)));
    else card.append(el("span", "tag" + (node.kind === "user" ? " mine" : ""), tr(node.kind === "user" ? "js.settings.tier_routing.kind.user" : "js.settings.tier_routing.kind.group")));
    const starCaller = !isRole && (node.edges || []).some(function (e) { return e.selector === "*" && e.kind === "caller"; });
    if (starCaller) {
      const pill = el("span", "tag caller-pill", tr("js.settings.tier_routing.node.caller_pill"));
      pill.title = tr("js.settings.tier_routing.caller.sub", S.view.harness);
      card.append(pill);
    }
    const exceptions = node.edges.filter(function (e) { return e.selector !== "*"; });
    if (exceptions.length) {
      if (exceptions.length > 1) card.classList.add("has-multi");
      const chips = el("span", "ovs" + (exceptions.length > 1 ? " multi" : ""));
      exceptions.forEach(function (e) {
        const chip = el("span", "ov", chipText(e.selector, e));
        chip.title = M.sh(e.selector) + " → " + (e.target || tr("js.settings.tier_routing.chip.caller"));
        chips.append(chip);
      });
      card.append(chips);
    }
    if (!isRole && node.inbound.length) {
      const count = el("span", "cnt", String(node.inbound.length));
      count.title = tr("js.settings.tier_routing.refs", node.inbound.length);
      card.append(count);
    }
    const route = node.routes.find(function (r) { return r.size === (node.size || "large"); });
    if (route && route.unavailable) {
      card.classList.add("unavail");
      card.dataset.tierUnavailable = route.harness;
      card.title = route.unavailable;
    }
    const port = el("span", "port");
    port.dataset.port = "1";
    port.title = tr("js.settings.tier_routing.drop.port");
    card.append(port);
    return card;
  }

  // ---- the project's bare sizes
  function harnessNames(view) {
    return M.layout(view).terms.filter(function (id) { return id.indexOf("h:") === 0; }).map(function (id) { return id.slice(2); });
  }
  function bareOptions(host, select, size) {
    const view = host.S.view;
    select.replaceChildren();
    const none = el("option", "", tr("js.settings.tier_routing.bare.caller", view.harness + "." + size));
    none.value = "";
    select.append(none);
    harnessNames(view).forEach(function (h) {
      const group = document.createElement("optgroup");
      group.label = h;
      [["*", tr("js.settings.tier_routing.bare.keep", h)]].concat(M.SIZES.map(function (s) { return [s, h + "." + s]; })).forEach(function (pair) {
        const o = el("option", "", pair[1]);
        o.value = h + "." + pair[0];
        group.append(o);
      });
      select.append(group);
    });
    if (view.bundles.length) {
      const group = document.createElement("optgroup");
      group.label = tr("js.settings.tier_routing.group.bundles");
      view.bundles.forEach(function (b) { const o = el("option", "", b.name); o.value = b.name; group.append(o); });
      select.append(group);
    }
  }
  function bareCard(host) {
    const view = host.S.view;
    const card = el("div", "bare");
    card.dataset.tierBare = "1";
    const head = el("div", "bare-hd");
    head.append(el("b", "", tr("js.settings.tier_routing.bare.title")), el("code", "mono dim", "bare"), el("span", "tag proj", tr("js.settings.tier_routing.bare.badge")), el("span", "dim hint", tr("js.settings.tier_routing.bare.hint")));
    card.append(head);
    const rows = el("div", "bare-rows");
    view.bare.forEach(function (b) {
      const row = el("div", "brow" + (b.pointer ? " set" : ""));
      row.dataset.bare = b.size;
      row.dataset.id = "bare:" + b.size;
      row.append(el("span", "sz", M.sh(b.size)), el("span", "bn mono", b.size), el("span", "arr", "→"));
      const select = el("select", "sel bsel mono");
      select.setAttribute("aria-label", tr("js.settings.tier_routing.bare.target", b.size));
      bareOptions(host, select, b.size);
      if (b.pointer && !Array.from(select.options).some(function (o) { return o.value === b.pointer; })) {
        const o = el("option", "", b.pointer);
        o.value = b.pointer;
        select.append(o);
      }
      select.value = b.pointer;
      select.addEventListener("change", function () { host.setBare(b.size, select.value); });
      row.append(select);
      const bound = M.bindText(b.route);
      const result = el("span", "bres", bound);
      result.title = bound;
      row.append(result);
      const x = btn("x", "×", function () { host.setBare(b.size, ""); }, tr("js.settings.tier_routing.bare.reset", b.size));
      x.hidden = !b.pointer;
      row.append(x);
      const port = el("span", "port");
      port.dataset.port = "1";
      port.title = tr("js.settings.tier_routing.drop.port");
      row.append(port);
      rows.append(row);
    });
    card.append(rows);
    return card;
  }

  // ---- the terminal palette
  function unavailMark(why) {
    const mark = el("span", "unavail-mark", "!");
    mark.title = why;
    mark.setAttribute("aria-label", why);
    return mark;
  }
  function palette(host, col, plan) {
    const S = host.S, view = S.view, u = M.usage(view);
    const caller = el("div", "term caller");
    caller.dataset.id = "caller";
    caller.tabIndex = 0;
    caller.dataset.drop = "caller";
    caller.dataset.tierCallerTerminal = view.harness;
    const head = el("div", "th");
    head.append(el("b", "tn", tr("js.settings.tier_routing.caller.title", view.harness)), el("span", "tcnt", String(u.caller)));
    caller.append(head);
    caller.title = tr("js.settings.tier_routing.caller.sub", view.harness);
    col.append(caller);
    plan.terms.filter(function (id) { return id.indexOf("h:") === 0; }).forEach(function (id) {
      const h = id.slice(2), use = u.harness[h] || { total: 0 };
      const term = el("div", "term harness" + (use.total ? " used" : " unused"));
      term.dataset.id = id;
      term.tabIndex = 0;
      term.dataset.drop = "harness:" + h + ":*";
      const th = el("div", "th");
      th.append(el("i", "inport"), el("b", "tn mono", h));
      if (h === "pi") {
        const retired = el("span", "tag fall", tr("js.settings.tier_routing.retired_pi"));
        retired.dataset.tierRetired = h;
        th.append(retired);
      }
      const star = el("span", "star" + (use["*"] ? " used" : ""), "*");
      star.title = tr("js.settings.tier_routing.star.hint");
      th.append(star, el("span", "tcnt", use.total ? String(use.total) : ""));
      const why = view.unavailable && view.unavailable[h], unknown = view.availability_unknown && view.availability_unknown[h];
      if (why) { term.classList.add("unavail"); term.dataset.tierUnavailable = h; th.append(unavailMark(why)); }
      else if (unknown) { term.dataset.tierAvailabilityUnknown = h; term.title = unknown; }
      term.append(th);
      const chips = el("div", "tchips");
      M.SIZES.forEach(function (s) {
        const chip = el("span", "tchip" + (use[s] ? " used" : ""), M.SHORT[s]);
        chip.dataset.drop = "harness:" + h + ":" + s;
        chip.title = tr("js.settings.tier_routing.chip.pin", h + "." + s);
        chips.append(chip);
      });
      term.append(chips);
      col.append(term);
    });
    col.append(el("div", "sublbl", tr("js.settings.tier_routing.group.bundles")));
    view.bundles.forEach(function (b) {
      const term = el("div", "term bundle" + (S.selected && S.selected.type === "bundle" && S.selected.name === b.name ? " sel" : ""));
      term.dataset.id = "b:" + b.name;
      term.dataset.drop = "bundle:" + b.name;
      term.dataset.bundle = b.name;
      term.tabIndex = 0;
      term.setAttribute("role", "button");
      term.append(el("b", "tn mono", b.name), el("span", "tsub mono", [b.harness, b.model, b.effort].filter(Boolean).join(" · ")), el("span", "tcnt", String(u.bundle[b.name] || 0)));
      const why = view.unavailable && view.unavailable[b.harness];
      if (why) { term.classList.add("unavail"); term.dataset.tierUnavailable = b.harness; term.title = why; }
      col.append(term);
    });
    if (host.editable) col.append(btn("btn ghost addb", tr("js.settings.tier_routing.add_bundle"), host.newBundle));
  }

  // ---- the graph: columns, then wires
  function graph(host) {
    const view = host.S.view, plan = M.layout(view);
    const scroller = el("div", "gscroll"), frame = el("div", "frame"), grid = el("div", "graph");
    grid.style.gridTemplateColumns = (plan.max > 1 ? "minmax(0, 1fr) " : "") + "repeat(" + (plan.max > 1 ? plan.max - 1 : 1) + ", minmax(0, 1.08fr)) minmax(0, .95fr)";
    grid.style.minWidth = (plan.max * 195 + 230) + "px";
    const svg = svgEl("svg");
    svg.setAttribute("class", "wires");
    svg.setAttribute("aria-hidden", "true");
    for (let d = plan.max; d >= 0; d--) {
      const col = el("div", "col" + (d === 0 ? " pal" : ""));
      col.dataset.depth = String(d);
      const head = el("div", "colhd");
      if (d === 0) head.append(el("b", "", tr("js.settings.tier_routing.depth.terminal")), el("span", "", String(plan.terms.length)));
      else head.append(el("b", "", tr("js.settings.tier_routing.depth", d)), el("span", "", String(plan.cols[d].length)));
      col.append(head);
      if (d === 0) palette(host, col, plan);
      else {
        let prev = null;
        plan.cols[d].forEach(function (node) {
          const card = nodeCard(host, node);
          const key = node.edges.filter(function (e) { return e.selector === "*"; }).map(M.edgeTargetId).join();
          if (prev !== null && key !== prev) card.classList.add("gap-top");
          prev = key;
          col.append(card);
        });
      }
      if (d === 1 && host.groupControls) col.append(host.groupControls);
      grid.append(col);
    }
    frame.append(svg, grid);
    scroller.append(frame);
    return scroller;
  }

  function drawWires(root, view) {
    const grid = root && root.querySelector(".graph");
    if (!grid || !view || !grid.isConnected) return;
    const frame = grid.parentNode, svg = frame.querySelector(".wires");
    svg.setAttribute("width", "0");
    svg.setAttribute("height", "0");
    const box = grid.getBoundingClientRect();
    svg.setAttribute("width", String(Math.ceil(box.width)));
    svg.setAttribute("height", String(Math.ceil(box.height)));
    svg.replaceChildren();
    const at = {};
    grid.querySelectorAll("[data-id]").forEach(function (n) {
      const head = n.querySelector(".th"), r = n.getBoundingClientRect(), hr = head ? head.getBoundingClientRect() : r;
      at[n.dataset.id] = { left: r.left, right: r.right, y: hr.top + hr.height / 2 };
    });
    view.nodes.forEach(function (node) {
      const from = at["n:" + node.name];
      if (!from) return;
      node.edges.forEach(function (e) {
        const tid = M.edgeTargetId(e), to = at[tid];
        if (!to) return;
        const x1 = from.right - box.left, y1 = from.y - box.top, x2 = to.left - box.left, y2 = to.y - box.top;
        const dx = Math.max(24, (x2 - x1) / 2);
        const path = svgEl("path");
        path.setAttribute("d", "M" + x1 + "," + y1 + " C" + (x1 + dx) + "," + y1 + " " + (x2 - dx) + "," + y2 + " " + x2 + "," + y2);
        path.setAttribute("class", "wire " + M.edgeClass(node, e));
        path.dataset.key = node.name + ">" + tid;
        svg.append(path);
        if (e.selector !== "*") {
          const label = svgEl("text");
          label.setAttribute("x", String((x1 + x2) / 2));
          label.setAttribute("y", String((y1 + y2) / 2 - 3));
          label.setAttribute("class", "wlabel");
          label.textContent = M.sh(e.selector);
          label.dataset.key = node.name + ">" + tid;
          svg.append(label);
        }
      });
    });
  }

  // applyFocus dims everything off the focused node's (or bare row's) route.
  function applyFocus(root, view, focus) {
    if (!root) return;
    const lit = M.litFor(view, focus);
    root.classList.toggle("focusing", !!focus);
    root.querySelectorAll("[data-id]").forEach(function (n) { n.classList.toggle("lit", !!focus && !!lit.ids[n.dataset.id]); });
    root.querySelectorAll(".wire, .wlabel").forEach(function (w) { w.classList.toggle("lit", !!focus && !!lit.keys[w.dataset.key]); });
  }

  window.WsTierGraph = { el: el, btn: btn, svgEl: svgEl, graph: graph, bareCard: bareCard, drawWires: drawWires, applyFocus: applyFocus, routeChips: routeChips };
})();
