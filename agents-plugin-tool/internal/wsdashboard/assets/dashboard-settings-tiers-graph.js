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

  function roleTitle(node) {
    const key = node.kind === "role" && ({
      "worker-supervisor-triage": "js.settings.tier_routing.role.worker_supervisor_triage",
      "worker-supervisor-alert": "js.settings.tier_routing.role.worker_supervisor_alert",
      "compaction-summary": "js.settings.tier_routing.role.compaction_summary"
    })[node.name];
    return key ? tr(key) : node.name;
  }

  function destLabel(dest, harness) {
    if (dest === "caller") return tr("js.settings.tier_routing.caller.title");
    if (dest === "lead") return "@lead";
    if (dest === "bundle") return tr("js.settings.tier_routing.legend.bundle");
    if (dest === "other") return tr("js.settings.tier_routing.legend.other_dest");
    return harness || dest;
  }
  function dynamicRouteText(route) {
    const kind = M.dynamicKind(route);
    if (kind === "caller") return tr("js.settings.tier_routing.caller.sub");
    if (kind === "@caller") return tr("js.settings.tier_routing.dynamic.caller_bypass");
    if (kind === "caller_sink") return tr("js.settings.tier_routing.dynamic.caller_sink");
    if (kind === "@lead") return tr("js.settings.tier_routing.dynamic.lead_sub");
    return "";
  }
  function directTargetText(node, edge) {
    if (!edge || edge.kind === "caller") return tr("js.settings.tier_routing.caller.sub");
    if (edge.dangling) return edge.target || edge.to || "";
    const size = edge.size || "*";
    if (edge.kind === "@caller" || edge.kind === "@lead") return edge.kind + "." + size;
    if (edge.kind === "harness") return edge.to + "." + size;
    return (edge.to || edge.target || "") + (size !== "*" ? ":" + size : "");
  }
  function resolvedSummary(view, node) {
    const route = M.primaryRoute(node);
    if (!route) return "";
    if (M.isDynamicRoute(route)) return dynamicRouteText(route);
    if (route.error) return route.error;
    const target = route.bundle || (route.harness ? route.harness + "." + (route.resolved || route.size || node.size || "*") : "");
    const binding = M.bindText(route);
    return target + (binding ? " (" + binding + ")" : "") + (route.unavailable ? " · " + route.unavailable : "");
  }
  // Dynamic terminal hops contain a simulated backend harness in hop.to.
  // Only concrete hops may expose it; project bare remaps stay concrete.
  function hopText(hop, route) {
    if (hop.via === "caller") return tr("js.settings.tier_routing.caller.title");
    if (hop.via === "caller_sink") return tr("js.settings.tier_routing.dynamic.caller_sink");
    if (hop.via === "@caller" || hop.via === "@lead") {
      const size = String(hop.to || "").split(".").pop();
      return hop.via + "." + (M.SIZES.indexOf(size) >= 0 || size === "*" ? size : route.resolved || route.size || "*");
    }
    return hop.to || "";
  }

  // ---- route chips (the dock, the inspector, a bare row's tooltip)
  function routeChips(route, empty) {
    const wrap = el("span", "route");
    if (!route) { wrap.append(el("span", "hint", empty || "")); return wrap; }
    if (route.error) { wrap.append(el("code", "hop", route.token || ""), el("span", "arrow", "→"), el("span", "err", route.error)); return wrap; }
    wrap.append(el("code", "hop start", route.token));
    const dyn = M.dynamicKind(route), hops = route.hops || [];
    hops.forEach(function (hop, i) {
      wrap.append(el("span", "arrow", "→"));
      let text = hopText(hop, route);
      if (hop.via === "fallthrough") text += " · " + tr("js.settings.tier_routing.trace.bare");
      if (hop.via === "alias") text += " · " + tr("js.settings.tier_routing.trace.alias") + " " + hop.from;
      const chip = el("code", "hop" + (hop.via === "caller" || hop.via === "caller_sink" || hop.via === "fallthrough" ? " fall" : "") + (i === hops.length - 1 ? " end" : ""), text);
      chip.dataset.via = hop.via;
      if (hop.via === "@caller" || hop.via === "@lead") chip.classList.add("explicit-" + hop.via.slice(1));
      wrap.append(chip);
    });
    if (route.bundle && !hops.length) wrap.lastChild.classList.add("end");
    if (dyn) {
      wrap.append(el("span", "binding", dynamicRouteText(route)));
    } else {
      const binding = route.binding_error ? el("span", "err", route.binding_error)
        : el("span", "binding rmodel", [route.harness, route.provider, route.model, route.effort].filter(Boolean).join(" · "));
      wrap.append(binding);
      // Backend availability is caller-independent today (no production
      // backend sets crossHarnessRefusal). It applies to concrete routes.
      if (route.unavailable) {
        binding.dataset.tierUnavailable = route.harness;
        wrap.append(el("span", "err rerr", route.unavailable));
      }
      if (route.availability_unknown) {
        const note = el("span", "unknown", route.availability_unknown);
        note.dataset.tierAvailabilityUnknown = route.harness;
        wrap.append(note);
      }
    }
    return wrap;
  }

  // ---- node cards
  function nodeCard(host, node) {
    const S = host.S, edges = node.edges || [];
    const dest = M.destOfNode ? M.destOfNode(S.view, node) : "other";
    const card = el("div", "node kind-" + node.kind + " d-" + dest + (S.selected === node.name || isNodeSel(S, node.name) ? " sel" : ""));
    card.dataset.node = node.name;
    card.dataset.id = "n:" + node.name;
    card.tabIndex = 0;
    card.setAttribute("role", "button");
    const title = roleTitle(node);
    card.setAttribute("aria-label", title);
    const activeRoutes = node.size
      ? (node.routes || []).filter(function (r) { return r.size === node.size; })
      : (node.routes || []);
    const unavail = activeRoutes.find(function (r) { return !(M.isDynamicRoute && M.isDynamicRoute(r)) && r.unavailable; });
    card.title = unavail ? unavail.unavailable : node.name;
    if (unavail) {
      card.classList.add("unavail");
      card.dataset.tierUnavailable = unavail.harness;
    }
    if (node.kind !== "role") card.dataset.drop = "node:" + node.name;
    card.append(el("span", "dot"), el("b", "nm", title));
    const missing = edges.find(function (e) { return e.dangling; });
    if (missing) card.append(unavailMark(matrixText("dangling", missing.target || missing.to)));
    if (node.shadows_global_bundle) card.append(el("span", "tag warn tr-warning", matrixText("shadow")));
    edges.filter(function (e) { return e.selector !== "*"; }).forEach(function (e) {
      const pin = el("span", "pin d-" + (M.destOfEdge ? M.destOfEdge(S.view, node, e) : "other"));
      pin.dataset.selector = e.selector;
      pin.title = M.sh(e.selector) + " → " + directTargetText(node, e);
      card.append(pin);
    });
    if (node.kind === "role" && node.size) card.append(el("span", "szl", M.sh(node.size)));
    else if ((node.inbound || []).length) card.append(el("span", "cnt", String(node.inbound.length)));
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
    const none = el("option", "", tr("js.settings.tier_routing.bare.caller"));
    none.value = "";
    select.append(none);
    ["@caller", "@lead"].concat(harnessNames(view)).forEach(function (h) {
      const group = document.createElement("optgroup");
      group.label = h === "@caller"
        ? tr("js.settings.tier_routing.dynamic.caller") + " (@caller)"
        : h === "@lead" ? tr("js.settings.tier_routing.dynamic.lead") + " (@lead)" : h;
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
      view.bundles.forEach(function (b) {
        [M.bundleTarget(b)].concat(b.slots ? M.SIZES.map(function (s) { return b.name + ":" + s; }) : []).forEach(function (ptr) {
          const o = el("option", "", ptr);
          o.value = ptr;
          group.append(o);
        });
      });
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
      const dynamic = M.isDynamicRoute(b.route);
      const bound = dynamic ? dynamicRouteText(b.route) : M.bindText(b.route);
      const result = el("span", "bres", bound);
      result.title = bound;
      if (!dynamic && b.route && b.route.unavailable) {
        row.classList.add("unavail");
        row.dataset.tierUnavailable = b.route.harness;
        result.title = b.route.unavailable;
      }
      row.append(b.dangling ? el("span", "tr-warning", matrixText("dangling", b.effective)) : result);
      const x = btn("x", "×", function () { host.setBare(b.size, ""); }, tr("js.settings.tier_routing.bare.reset", b.size));
      x.hidden = !b.pointer;
      row.append(x);
      const port = el("span", "port");
      port.dataset.port = "1";
      port.title = tr("js.settings.tier_routing.drop.port");
      row.append(port);
      rows.append(row);
    });
    card.append(rows, el("p", "hint tr-explicit-hint", tr("js.settings.tier_routing.dynamic.bare_hint")));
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
    const caller = el("div", "term caller d-caller");
    caller.dataset.id = "caller";
    caller.tabIndex = 0;
    caller.dataset.drop = "caller";
    caller.dataset.tierCallerTerminal = "1";
    const head = el("div", "th");
    head.append(el("i", "inport"), el("b", "tn", tr("js.settings.tier_routing.caller.title")), el("span", "tcnt", String(u.caller)));
    caller.append(head, el("span", "tsub", tr("js.settings.tier_routing.caller.sub")));
    col.append(caller);
    const lead = el("div", "term explicit-lead d-lead");
    lead.dataset.id = "@lead";
    lead.dataset.drop = "@lead";
    lead.dataset.tierDynamicTerminal = "@lead";
    lead.tabIndex = 0;
    const lh = el("div", "th");
    lh.append(el("i", "inport"), el("b", "tn", tr("js.settings.tier_routing.dynamic.lead")), el("code", "", "@lead"), el("span", "tcnt", String(u["@lead"])));
    lead.append(lh, el("span", "tsub", tr("js.settings.tier_routing.dynamic.lead_sub")));
    col.append(lead);
    plan.terms.filter(function (id) { return id.indexOf("h:") === 0; }).forEach(function (id) {
      const h = id.slice(2), use = u.harness[h] || { total: 0 };
      const term = el("div", "term harness d-" + M.destKeyForHarness(h) + (use.total ? " used" : " unused"));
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
      th.append(chips);
      col.append(term);
    });
    if (view.bundles.length) col.append(el("div", "sublbl", tr("js.settings.tier_routing.group.bundles")));
    view.bundles.forEach(function (b) {
      const term = el("div", "term bundle d-bundle" + (S.selected && S.selected.type === "bundle" && S.selected.name === b.name ? " sel" : ""));
      term.dataset.id = "b:" + b.name;
      term.dataset.drop = "bundle:" + b.name;
      term.dataset.bundle = b.name;
      term.tabIndex = 0;
      term.setAttribute("role", "button");
      if (b.legacy_project) term.dataset.legacyProject = "1";
      term.append(el("i", "inport"), el("b", "tn mono", b.name));
      if (b.slots) {
        const chips = el("div", "tchips");
        M.SIZES.forEach(function (size) {
          const chip = el("span", "tchip" + (b.slots[size] ? " used" : ""), M.sh(size));
          chip.dataset.drop = "bundle:" + b.name + ":" + size;
          chip.title = b.name + ":" + size;
          chips.append(chip);
        });
        term.append(chips);
      } else term.append(el("span", "tsub mono", [b.harness, b.model, b.effort].filter(Boolean).join(" · ")));
      term.append(el("span", "tcnt", String(b.refs ?? u.bundle[b.name] ?? 0)));
      const why = view.unavailable && view.unavailable[b.harness];
      if (why) { term.classList.add("unavail"); term.dataset.tierUnavailable = b.harness; term.title = why; }
      col.append(term);
    });
    if (host.editable) col.append(btn("btn ghost addb", tr("js.settings.tier_routing.add_bundle"), host.newBundle));
    col.querySelectorAll(".term").forEach(function (term) {
      term.classList.toggle("pinned", !!S.pinDest && M.destOfTerminal(term.dataset.id) === S.pinDest);
    });


  }

  const matrixKeys = {
    title: "js.settings.tier_routing.matrix.title",
    legacy_project: "js.settings.tier_routing.matrix.legacy_project",
    bundle: "js.settings.tier_routing.matrix.bundle",
    refs: "js.settings.tier_routing.matrix.refs",
    edit_global: "js.settings.tier_routing.matrix.edit_global",
    legacy: "js.settings.tier_routing.matrix.legacy",
    shadow: "js.settings.tier_routing.matrix.shadow",
    shadowed: "js.settings.tier_routing.matrix.shadowed",
    dangling: "js.settings.tier_routing.matrix.dangling",
    tier: "js.settings.tier_routing.matrix.tier",
    action: "js.settings.tier_routing.matrix.action",
    multi: "js.settings.tier_routing.matrix.multi",
    assign: "js.settings.tier_routing.matrix.assign",
    reset: "js.settings.tier_routing.matrix.reset",
    caller: "js.settings.tier_routing.matrix.caller",
    caller_default: "js.settings.tier_routing.matrix.caller_default",
    preview: "js.settings.tier_routing.matrix.preview",
    empty: "js.settings.tier_routing.matrix.empty",
    rename: "js.settings.tier_routing.matrix.rename",
    remove: "js.settings.tier_routing.matrix.remove",
    read_only: "js.settings.tier_routing.matrix.read_only",
  };
  function matrixText(key, ...args) { return tr(matrixKeys[key], ...args); }

  function slotChip(slot) {
    if (M.isDynamicRoute(slot)) return el("span", "bm-chip d-" + M.destOfRoute(slot), dynamicRouteText(slot));
    const chip = el("span", "bm-chip", ({ claude: "Cl", codex: "Cx", agy: "Ag", werk: "Wk", "pi-rpc": "Pi", pi: "π" })[slot.harness] || slot.harness);
    chip.dataset.harness = slot.harness;
    chip.title = slot.harness;
    return chip;
  }

  function slotSummary(slot) {
    if (M.isDynamicRoute(slot)) return dynamicRouteText(slot);
    return [slot.provider && slot.provider + "/", slot.model].filter(Boolean).join("") + (slot.effort ? " · " + slot.effort : "");
  }

  function bundleMatrix(host, legacy) {
    const S = host.S, view = S.view, project = S.scope === "project";
    const bundles = legacy ? view.bundles.filter(function (b) { return b.legacy_project; }) : (view.global_bundles || view.bundles);
    const card = el("section", "bm-card");
    card.dataset.bundleMatrix = legacy ? "legacy" : "global";
    const head = el("div", "bm-hd");
    head.append(el("b", "", matrixText(legacy ? "legacy_project" : "title")));
    if (project || !host.editable) head.append(el("span", "tag", matrixText("read_only")));
    head.append(el("span", "sp"));
    if (!legacy && project && host.canEditGlobal) head.append(btn("btn ghost", matrixText("edit_global"), function () {
      const sel = S.selected && S.selected.type === "bundle" && M.findGlobalBundle(view, S.selected.name);
      host.editGlobal((sel || bundles[0])?.name);
    }));
    if (!project && host.editable) head.append(btn("btn ghost addb", tr("js.settings.tier_routing.add_bundle"), host.newBundle));
    card.append(head);
    const scroll = el("div", "bm-scroll"), table = el("table", "bm-tbl");
    const header = el("tr"), thead = el("thead"), tbody = el("tbody");
    [matrixText("bundle"), ...M.SIZES.map(M.sh), matrixText("refs")].forEach(function (label) {
      const th = el("th", "", label);
      th.scope = "col";
      header.append(th);
    });
    thead.append(header);
    table.append(thead, tbody);
    bundles.forEach(function (b) {
      const effective = M.findBundle(view, b.name);
      const shadowed = project && !legacy && (!effective || effective.legacy_project);
      const selected = S.selected && S.selected.type === "bundle" && S.selected.name === b.name && Boolean(S.selected.legacy) === legacy;
      const row = el("tr", "bm-row" + (selected ? " bm-selected" : ""));
      const name = el("td"), label = btn("btn ghost bm-name mono", b.name);
      label.dataset.bundle = b.name;
      if (legacy) label.dataset.legacyProject = "1";
      row.addEventListener("click", function (e) { if (e.target !== label) label.click(); });
      const nameCell = el("div", "bm-name-cell");
      const mode = matrixText(b.slots ? "multi" : "legacy");
      const badge = el("span", "tag " + (b.slots ? "bundle" : "mine"), mode);
      badge.title = mode;
      label.title = b.name;
      nameCell.append(label, badge);
      name.append(nameCell);
      if (shadowed || b.shadows_global_bundle) name.append(el("span", "tag tr-warning", matrixText(shadowed ? "shadowed" : "shadow")));
      row.append(name);
      (b.slots ? M.SIZES : ["*"]).forEach(function (size) {
        const slot = b.slots ? b.slots[size] : b;
        const td = el("td");
        if (!b.slots) td.colSpan = M.SIZES.length;
        if (slot) {
          const cell = el("span", b.slots ? "bm-cell" : "bm-cell bm-single-span");
          cell.title = slot.harness + " · " + slotSummary(slot);
          cell.append(slotChip(slot), el("span", "bm-cell-txt", slotSummary(slot)));
          td.append(cell);
        } else {
          const sink = el("span", "bm-cell is-sink", matrixText("caller"));
          sink.title = matrixText("caller_default", size);
          td.append(sink);
        }
        row.append(td);
      });
      row.append(el("td", "", String(b.refs ?? (b.inbound || []).length)));
      tbody.append(row);
    });
    if (!bundles.length) {
      const row = el("tr"), td = el("td", "dim", matrixText("empty"));
      td.colSpan = 6;
      row.append(td);
      tbody.append(row);
    }
    scroll.append(table);
    card.append(scroll);
    return card;
  }

  // ---- the graph: columns, then wires
  function graph(host, plan) {
    const view = host.S.view;
    plan = plan || M.layout(view);
    const scroller = el("div", "gscroll"), frame = el("div", "frame"), grid = el("div", "graph");
    grid.style.gridTemplateColumns = "repeat(" + plan.max + ", minmax(232px, 1fr)) minmax(200px, 1.1fr)";
    grid.style.minWidth = (plan.max * 232 + 200 + plan.max * 34 + 28) + "px";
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

  function drawWires(ctx, view) {
    const root = ctx && ctx.S ? ctx.root : ctx;
    view = ctx && ctx.S ? ctx.S.view : view;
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
    const gHit = svgEl("g"), gWire = svgEl("g"), gLabel = svgEl("g");
    gHit.setAttribute("class", "ghit");
    gWire.setAttribute("class", "gw");
    gLabel.setAttribute("class", "glbl");
    svg.append(gHit, gWire, gLabel);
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
        const key = M.edgeKey(node, e), dest = M.destOfEdge(view, node, e);
        path.setAttribute("class", "wire d-" + dest + (e.selector !== "*" ? " exc" : M.isDynamicEdge(view, node, e) ? " dash" : "") + " " + M.edgeClass(node, e));
        path.dataset.key = key;
        gWire.append(path);
        const hit = svgEl("path");
        hit.setAttribute("d", path.getAttribute("d"));
        hit.setAttribute("class", "whit");
        hit.dataset.key = key;
        gHit.append(hit);
        if (e.selector !== "*") {
          const label = svgEl("text");
          label.setAttribute("x", String((x1 + x2) / 2));
          label.setAttribute("y", String((y1 + y2) / 2 - 3));
          label.setAttribute("class", "wlabel d-" + dest);
          label.setAttribute("text-anchor", "middle");
          label.textContent = M.sh(e.selector);
          label.dataset.key = key;
          gLabel.append(label);
        }
      });
    });
    const last = focusStates.get(root);
    if (last) applyFocus({ root: root, S: last.S }, last.focus);

  }

  // Keep the last focus across wire-only redraws without retaining disposed roots.
  const focusStates = new WeakMap();
  function applyFocus(ctx, view, focus) {
    const host = ctx && ctx.S ? ctx : null, root = host ? host.root : ctx;
    if (!root) return;
    const S = host ? host.S : {};
    if (host) { focus = view; view = S.view; }
    focusStates.set(root, { S: Object.assign({}, S, { view: view }), focus: focus });
    const lit = M.litFor(view, focus);
    root.classList.toggle("focusing", !!focus);
    root.querySelectorAll("[data-id]").forEach(function (n) { n.classList.toggle("lit", !!focus && !!lit.ids[n.dataset.id]); });
    root.querySelectorAll(".wire, .wlabel").forEach(function (w) {
      const on = !!focus && !!lit.keys[w.dataset.key];
      w.classList.toggle("lit", on);
      if (on && w.parentNode && w.parentNode.appendChild) w.parentNode.appendChild(w);
    });
    root.querySelectorAll(".dlg").forEach(function (b) {
      b.classList.toggle("on", !!focus && focus.type === "dest" && focus.dest === b.dataset.dest);
      b.setAttribute("aria-pressed", String(S.pinDest === b.dataset.dest));
    });
    root.querySelectorAll(".term").forEach(function (t) {
      t.classList.toggle("pinned", !!S.pinDest && M.destOfTerminal(t.dataset.id) === S.pinDest);
    });
  }

  function roleDescription(node) {
    if (!node || node.kind !== "role" || typeof node.description !== "string" || !node.description.trim()) return "";
    const key = "js.tiers.playbook." + node.name + ".description", translated = window.wsT(key);
    return translated && translated !== key ? translated : node.description;
  }

  function unsupportedBanner(pageScope, projectLabel, ctx) {
    const tr = (...args) => window.wsT(...args);
    const banner = el("div", "tr-unsupported");
    banner.dataset.tierUnsupported = pageScope;
    banner.setAttribute("role", "status");
    const scopeKey = pageScope === "repo" ? "js.settings.scope.repo" : "js.settings.scope.session";
    banner.append(
      el("strong", "tr-unsupported-title", tr("js.settings.tier_routing.unsupported.title")),
      el("p", "tr-unsupported-body", tr("js.settings.tier_routing.unsupported.body", tr(scopeKey)))
    );
    const acts = el("div", "tr-unsupported-acts");
    function link(targetScope, label) {
      const a = el("a", "btn ghost tr-open-scope", label);
      a.href = (ctx.scopeHref && ctx.scopeHref(targetScope)) || "#";
      a.dataset.tierOpenScope = targetScope;
      a.addEventListener("click", function (e) {
        if (ctx.openScope) { e.preventDefault(); ctx.openScope(targetScope); }
      });
      return a;
    }
    if ((ctx.scopeHref && ctx.scopeHref("global")) || (ctx.canOpenScope && ctx.canOpenScope("global"))) {
      acts.append(link("global", tr("js.settings.tier_routing.open_scope", tr("js.settings.tier_routing.scope.global"))));
    }
    if ((ctx.scopeHref && ctx.scopeHref("project")) || (ctx.canOpenScope && ctx.canOpenScope("project"))) {
      acts.append(link("project", tr("js.settings.tier_routing.open_scope", projectLabel)));
    }
    if (acts.children.length) banner.append(acts);
    return banner;
  }

  window.WsTierGraph = { roleTitle: roleTitle, bareOptions: bareOptions, destLabel: destLabel, dynamicRouteText: dynamicRouteText, directTargetText: directTargetText, resolvedSummary: resolvedSummary, roleDescription: roleDescription, el: el, btn: btn, svgEl: svgEl, graph: graph, bundleMatrix: bundleMatrix, matrixText: matrixText, slotChip: slotChip, slotSummary: slotSummary, bareCard: bareCard, drawWires: drawWires, applyFocus: applyFocus, routeChips: routeChips, unsupportedBanner: unsupportedBanner };
})();
