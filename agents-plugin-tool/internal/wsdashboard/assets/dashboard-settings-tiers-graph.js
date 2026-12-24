// Tier routing editor graph: node cards, bare card, palette, wires, and focus.
// Shared DOM/icon/chip helpers live in dashboard-settings-tiers-graph-layout.js.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const L = window.WsTierGraphLayout;
  const tr = (...args) => window.wsT(...args);
  const {
    text, dispHarness, dispToken, pinLabel, pinDisplay, disabledTarget, disabledText, routeDisabled, staleDisabledText, bundleOptionText,
    el, btn, svgEl, tierGlyphNodes, tierBadgeSvg, tierIcon, nodeIcon, harnessIcon, tierCube, harnessTierLit, bundleTierLit,
    isNodeSel, roleTitle, destLabel, dynamicRouteText, directTargetText, singleRouteReadout, resolvedSummary,
    routeChips, outputPins, inputPins, tierStrip, legacyPiToken, bareOptions
  } = L;

  function nodeCard(host, node) {
    const S = host.S, single = M.nodeIsSingleSource(node);
    const edges = single ? (node.edges || []).filter(function (e) { return e.selector === "*"; }) : (node.edges || []);
    const dest = M.destOfNode ? M.destOfNode(S.view, node) : "other";
    const card = el("div", "node kind-" + node.kind + " d-" + dest + (S.selected === node.name || isNodeSel(S, node.name) ? " sel" : ""));
    card.dataset.node = node.name;
    card.dataset.id = "n:" + node.name;
    card.tabIndex = 0;
    card.setAttribute("role", "button");
    const title = roleTitle(node);
    card.setAttribute("aria-label", title);
    const singleRoute = single ? M.resolvedSingleRoute(node) : null;
    const activeRoutes = single
      ? (singleRoute ? [singleRoute] : [])
      : node.size ? (node.routes || []).filter(function (r) { return r.size === node.size; }) : (node.routes || []);
    const disabledRoute = activeRoutes.find(function (r) { return routeDisabled(S.view, r); });
    const disabledHarness = disabledRoute ? routeDisabled(S.view, disabledRoute) : "";
    const unavail = !disabledRoute && activeRoutes.find(function (r) { return !(M.isDynamicRoute && M.isDynamicRoute(r)) && r.unavailable && !staleDisabledText(S.view, r.unavailable); });
    card.title = disabledRoute ? disabledText(disabledHarness) : unavail ? unavail.unavailable : node.name;
    if (disabledRoute) {
      card.classList.add("unavail", "tr-disabled");
      card.dataset.tierUnavailable = disabledHarness;
      card.dataset.tierDisabled = disabledTarget(disabledHarness) || disabledHarness;
    } else if (unavail) {
      card.classList.add("unavail");
      card.dataset.tierUnavailable = unavail.harness;
    }
    if (node.kind !== "role") card.dataset.drop = "node:" + node.name;
    const leafIcon = node.kind === "role"
      ? nodeIcon(single ? "circuit" : "person")
      : el("span", "dot");
    card.append(leafIcon, el("b", "nm", title));
    const missing = edges.find(function (e) { return e.dangling; });
    if (missing) card.append(unavailMark(tr("js.settings.tier_routing.matrix.dangling", missing.target || missing.to)));
    if (disabledRoute) {
      const tag = el("span", "tag warn tr-warning tr-disabled-tag", tr("js.settings.tier_routing.disabled.tag"));
      tag.title = disabledText(disabledHarness);
      card.append(tag);
    }
    if (node.shadows_global_bundle) card.append(el("span", "tag warn tr-warning", tr("js.settings.tier_routing.matrix.shadow")));
    const ports = M.nodePortSpec ? M.nodePortSpec(S.view, node) : { input: 0, output: 4 };
    if (single) {
      // Same clean face as regular playbooks: dot + title + tier insignia.
      // Badge/resolved detail lives in the inspector + tooltip.
      card.classList.add("single-source");
      card.dataset.singleSource = node.name;
      const resolved = singleRouteReadout(S.view, node);
      card.title = [title, resolved].filter(Boolean).join(" — ");
      const tier = M.singleSourceTier ? M.singleSourceTier(node) : ((singleRoute && singleRoute.size) || node.size || "small");
      card.append(tierIcon(tier, "szl single-szl"));
    }
    if (!single && node.kind === "role" && node.size) card.append(tierIcon(node.size, "szl"));
    else if (!single && (node.inbound || []).length) card.append(el("span", "cnt", String(node.inbound.length)));
    if (!single && node.kind !== "role") {
      const pinView = host.displayView ? host.displayView() : S.view;
      card.append(inputPins("n:" + node.name, { slotPrefix: "node:" + node.name, view: pinView }));
      card.append(tierStrip("drop", "node:" + node.name));
    }
    if (ports.singleOut) card.append(outputPins(node, { view: S.view, single: true }));
    else if (ports.output) {
      card.append(outputPins(node, { view: S.view }));
      if (!single) card.append(tierStrip("src"));
    }
    return card;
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
      const decoded = b.pointer ? M.decode(b.pointer, view) : null;
      let pointerDisabled = "";
      if (decoded && decoded.kind === "harness" && M.harnessDisabled && M.harnessDisabled(view, decoded.name)) pointerDisabled = decoded.name;
      else if (decoded && decoded.kind === "bundle" && M.bundleDisabledHarness) pointerDisabled = M.bundleDisabledHarness(view, decoded.name, decoded.size, b.size);
      const routeDisabledHarness = b.route ? routeDisabled(view, b.route) : "";
      const disabled = pointerDisabled || routeDisabledHarness;
      if (b.pointer && !Array.from(select.options).some(function (o) { return o.value === b.pointer; })) {
        const legacy = legacyPiToken(b.pointer);
        const label = legacy
          ? tr("js.settings.tier_routing.retired_pi") + " (" + legacy + (disabled ? " · " + tr("js.settings.tier_routing.disabled.tag") : "") + ")"
          : disabled ? tr("js.settings.tier_routing.disabled.option", bundleOptionText(b)) : bundleOptionText(b);
        const o = el("option", "", label);
        o.value = b.pointer;
        if (disabled) { o.disabled = true; o.dataset.tierDisabled = disabledTarget(disabled) || disabled; }
        select.append(o);
      }
      select.value = b.pointer;
      // A native <option> cannot hold a span: the selected bundle's badge sits beside.
      const badge = window.WsTierBadges ? window.WsTierBadges.refCarrier() : null;
      function syncBadge() {
        const d = select.value ? M.decode(select.value, view) : null;
        const bundle = d && d.kind === "bundle" ? M.findBundle(view, d.name) : null;
        const size = bundle && bundle.slots ? (M.SIZES.indexOf(d.size) >= 0 ? d.size : b.size) : "";
        if (badge) window.WsTierBadges.syncRef(badge, host.S, d && d.kind === "bundle" ? d.name : "", size, bundle || null);
      }
      syncBadge();
      select.addEventListener("change", function () { syncBadge(); host.setBare(b.size, select.value); });
      row.append(select);
      if (badge) row.append(badge);
      const dynamic = M.isDynamicRoute(b.route);
      const bound = dynamic ? dynamicRouteText(b.route) : M.bindText(b.route);
      const result = el("span", "bres", bound);
      result.title = bound;
      if (disabled) {
        const msg = disabledText(disabled);
        row.classList.add("unavail", "tr-disabled");
        row.dataset.tierUnavailable = disabled;
        row.dataset.tierDisabled = disabledTarget(disabled) || disabled;
        result.textContent = msg;
        result.title = msg;
        result.classList.add("tr-warning", "tr-disabled-ref");
        result.dataset.tierDisabled = disabledTarget(disabled) || disabled;
      } else if (!dynamic && b.route && b.route.unavailable && !staleDisabledText(view, b.route.unavailable)) {
        row.classList.add("unavail");
        row.dataset.tierUnavailable = b.route.harness;
        result.title = b.route.unavailable;
      }
      row.append(b.dangling ? el("span", "tr-warning", tr("js.settings.tier_routing.matrix.dangling", b.effective)) : result);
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
    const S = host.S, view = host.displayView ? host.displayView() : S.view, u = M.usage(view), bundles = M.visibleBundles(view.bundles);
    const caller = el("div", "term caller d-caller");
    caller.classList.add("has-drop-strip");
    caller.dataset.id = "caller";
    caller.tabIndex = 0;
    caller.dataset.drop = "caller";
    caller.dataset.tierCallerTerminal = "1";
    const head = el("div", "th");
    head.append(el("b", "tn", tr("js.settings.tier_routing.caller.title")), el("span", "tcnt", String(u.caller)));
    caller.append(inputPins("caller", { slotPrefix: "caller", dest: "caller", view: view }), head,
      el("span", "tsub", tr("js.settings.tier_routing.caller.sub")), tierStrip("drop", "caller"));
    col.append(caller);
    const lead = el("div", "term explicit-lead d-lead");
    lead.classList.add("has-drop-strip");
    lead.dataset.id = "@lead";
    lead.dataset.drop = "@lead";
    lead.dataset.tierDynamicTerminal = "@lead";
    lead.tabIndex = 0;
    const lh = el("div", "th");
    const leadName = el("b", "tn", tr("js.settings.tier_routing.dynamic.lead"));
    leadName.title = leadName.textContent;
    lh.append(leadName, el("code", "", "@lead"), el("span", "tcnt", String(u["@lead"])));
    lead.append(inputPins("@lead", { slotPrefix: "@lead", dest: "lead", view: view }), lh,
      el("span", "tsub", tr("js.settings.tier_routing.dynamic.lead_sub")), tierStrip("drop", "@lead"));
    col.append(lead);
    plan.terms.filter(function (id) { return id.indexOf("h:") === 0; }).forEach(function (id) {
      const h = id.slice(2), use = u.harness[h] || { total: 0 };
      const term = el("div", "term harness d-" + M.destKeyForHarness(h) + (use.total ? " used" : " unused"));
      term.classList.add("has-drop-strip");
      term.dataset.id = id;
      term.tabIndex = 0;
      term.dataset.drop = "harness:" + h + ":*";
      if (M.BUILTIN_HARNESSES && M.BUILTIN_HARNESSES.indexOf(h) >= 0) term.title = text("js.settings.tier_routing.harness.edit_hint", "Edit built-in harness tiers");
      const th = el("div", "th");
      th.append(el("b", "tn mono", dispHarness(h)));
      if (h === "pi") {
        const retired = el("span", "tag fall", tr("js.settings.tier_routing.retired_pi"));
        retired.dataset.tierRetired = h;
        th.append(retired);
      }
      const starHint = tr("js.settings.tier_routing.star.hint");
      const hIcon = harnessIcon(h, { size: "sm", used: Boolean(use["*"]), title: starHint });
      if (hIcon) {
        th.append(hIcon, el("span", "tcnt", use.total ? String(use.total) : ""));
      } else {
        const star = el("span", "star" + (use["*"] ? " used" : ""), "*");
        star.title = starHint;
        th.append(star, el("span", "tcnt", use.total ? String(use.total) : ""));
      }
      const whyKey = disabledTarget(h) || h;
      const rawWhy = view.unavailable && (view.unavailable[h] || view.unavailable[whyKey]);
      const disabled = (M.harnessDisabled && M.harnessDisabled(view, h)) ||
        (!Array.isArray(view.disabled_harnesses) && rawWhy && String(rawWhy).indexOf("disabled_harness") >= 0);
      const unknown = view.availability_unknown && view.availability_unknown[h];
      if (disabled) {
        const msg = disabledText(h);
        term.classList.add("unavail", "tr-disabled");
        term.dataset.tierUnavailable = h;
        term.dataset.tierDisabled = whyKey;
        term.title = msg;
        const mark = unavailMark(msg);
        mark.dataset.tierDisabled = whyKey;
        th.append(mark);
        const tag = el("span", "tag warn tr-warning tr-disabled-tag", tr("js.settings.tier_routing.disabled.tag"));
        tag.title = msg;
        th.append(tag);
      } else if (rawWhy && !staleDisabledText(view, rawWhy)) { term.classList.add("unavail"); term.dataset.tierUnavailable = h; th.append(unavailMark(rawWhy)); }
      else if (unknown) { term.dataset.tierAvailabilityUnknown = h; term.title = unknown; }
      term.append(inputPins(id, { slotPrefix: "harness:" + h, dest: M.destKeyForHarness(h), view: view }), th);
      th.append(tierCube(harnessTierLit(host, h, use), {
        drop: function (s) { return "harness:" + h + ":" + s; },
        tip: function (s) { return tr("js.settings.tier_routing.chip.pin", dispToken(h + "." + s)); }
      }));
      term.append(tierStrip("drop", "harness:" + h));
      col.append(term);
    });
    if (bundles.length) col.append(el("div", "sublbl", tr("js.settings.tier_routing.group.bundles")));
    bundles.forEach(function (b) {
      const term = el("div", "term bundle d-bundle" + (host.isBundleEditing && host.isBundleEditing(b.name, Boolean(b.legacy_project)) ? " sel" : ""));
      term.dataset.id = "b:" + b.name;
      term.dataset.drop = "bundle:" + b.name;
      term.dataset.bundle = b.name;
      term.tabIndex = 0;
      term.setAttribute("role", "button");
      if (b.legacy_project) term.dataset.legacyProject = "1";
      if (b.slots) {
        term.classList.add("has-drop-strip");
        term.append(inputPins("b:" + b.name, { slotPrefix: "bundle:" + b.name, dest: "bundle", view: view }));
      } else {
        term.append(inputPins("b:" + b.name, { single: true, dest: "bundle" }));
      }
      if (window.WsTierBadges) term.append(window.WsTierBadges.syncRef(window.WsTierBadges.refCarrier(), S, b.name, "", b));
      term.append(el("b", "tn mono", b.name));
      if (b.slots) {
        term.append(tierCube(bundleTierLit(b), {
          drop: function (size) { return "bundle:" + b.name + ":" + size; },
          tip: function (size) { return b.name + ":" + size; }
        }));
        term.append(tierStrip("drop", "bundle:" + b.name));
      } else {
        term.append(el("span", "tsub mono", [dispHarness(b.harness), b.model, b.effort].filter(Boolean).join(" · ")));
        term.append(tierCube(bundleTierLit(b), { multi: false }));
      }
      term.append(el("span", "tcnt", String(b.refs ?? u.bundle[b.name] ?? 0)));
      const bundleHarnesses = b.slots
        ? Object.keys(b.slots).map(function (size) { return b.slots[size] && b.slots[size].harness; }).filter(function (h, i, all) { return h && all.indexOf(h) === i; })
        : [b.harness];
      const disabledH = bundleHarnesses.find(function (h) {
        if (M.harnessDisabled && M.harnessDisabled(view, h)) return true;
        if (Array.isArray(view.disabled_harnesses)) return false;
        const why = view.unavailable && (view.unavailable[h] || view.unavailable[disabledTarget(h)]);
        return why && String(why).indexOf("disabled_harness") >= 0;
      });
      const why = view.unavailable && (view.unavailable[b.harness] || view.unavailable[disabledTarget(b.harness)]);
      if (disabledH) {
        const msg = disabledText(disabledH);
        term.classList.add("unavail", "tr-disabled");
        term.dataset.tierUnavailable = disabledH;
        term.dataset.tierDisabled = disabledTarget(disabledH) || disabledH;
        term.title = msg;
        term.append(el("span", "tag warn tr-warning tr-disabled-tag", tr("js.settings.tier_routing.disabled.tag")));
      } else if (why && !staleDisabledText(view, why)) { term.classList.add("unavail"); term.dataset.tierUnavailable = b.harness; term.title = why; }
      col.append(term);
    });
    col.querySelectorAll(".term").forEach(function (term) {
      term.classList.toggle("pinned", !!S.pinDest && M.destOfTerminal(term.dataset.id) === S.pinDest);
    });
  }

  // ---- the graph: columns, then wires
  function graph(host, plan) {
    const view = host.displayView ? host.displayView() : host.S.view;
    plan = plan || M.layout(view);
    const scroller = el("div", "gscroll"), frame = el("div", "frame"), grid = el("div", "graph");
    grid.style.gridTemplateColumns = "repeat(" + (plan.max + 1) + ", minmax(248px, 1fr))";
    // 248px per column keeps ticket-reviewer-completeness unclipped after the
    // role icon and padding landed; gaps and outer padding stay in the budget.
    grid.style.minWidth = ((plan.max + 1) * 248 + plan.max * 34 + 28) + "px";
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

  function wireAnchor(at, id, dir, tier, single) {
    const a = at[id];
    if (!a) return null;
    const pins = dir === "out" ? a.outs : a.ins;
    if (pins) {
      if (dir === "out" && single && pins.single) return pins.single;
      if (tier && pins[tier]) return pins[tier];
      if (pins.single) return pins.single;
    }
    // Wildcard fallbacks have no visible pin: they anchor at the outer card edge.
    return dir === "out" ? a.headOut : a.headIn;
  }
  function drawWires(ctx, view) {
    const root = ctx && ctx.S ? ctx.root : ctx;
    view = ctx && typeof ctx.displayView === "function" ? ctx.displayView() : (ctx && ctx.S ? ctx.S.view : view);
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
      const r = n.getBoundingClientRect();
      const outs = {}, ins = {};
      n.querySelectorAll("[data-pin-out]").forEach(function (p) {
        const pr = p.getBoundingClientRect();
        outs[p.dataset.pinOut] = { x: pr.left + pr.width / 2 - box.left, y: pr.top + pr.height / 2 - box.top };
      });
      n.querySelectorAll("[data-pin-in]").forEach(function (p) {
        const pr = p.getBoundingClientRect();
        ins[p.dataset.pinIn] = { x: pr.left + pr.width / 2 - box.left, y: pr.top + pr.height / 2 - box.top };
      });
      const centerY = r.top + r.height / 2 - box.top;
      at[n.dataset.id] = {
        outs: outs, ins: ins,
        headOut: { x: r.right - box.left, y: centerY },
        headIn: { x: r.left - box.left, y: centerY }
      };
    });
    // Calm neutral curves (wildcard fallback, fixed single-source routes) sit
    // below vivid exception curves so overrides always read on top.
    const gCalm = svgEl("g"), gVivid = svgEl("g"), gHit = svgEl("g"), gLabel = svgEl("g");
    gCalm.setAttribute("class", "gcalm");
    gVivid.setAttribute("class", "gvivid");
    gHit.setAttribute("class", "ghit");
    gLabel.setAttribute("class", "glbl");
    svg.append(gCalm, gVivid, gHit, gLabel);
    function curve(x1, y1, x2, y2) {
      const dx = Math.max(24, (x2 - x1) / 2);
      return "M" + x1 + "," + y1 + " C" + (x1 + dx) + "," + y1 + " " + (x2 - dx) + "," + y2 + " " + x2 + "," + y2;
    }
    view.nodes.forEach(function (node) {
      if (!at["n:" + node.name] || !M.wirePlan) return;
      M.wirePlan(view, node).lanes.forEach(function (lane) {
        const from = wireAnchor(at, lane.sourceId, "out", lane.sourcePin, lane.single);
        const to = wireAnchor(at, lane.targetId, "in", lane.targetTier, false);
        if (!from || !to) return;
        const d = curve(from.x, from.y, to.x, to.y);
        const edge = lane.edge;
        const classes = ["wire", "d-" + lane.dest, lane.kind, lane.neutral ? "neutral" : "vivid"];
        if (!lane.neutral) classes.push("exc");
        if (lane.single) classes.push("single-wire");
        if (lane.dynamic) classes.push("dash");
        classes.push(M.edgeClass(node, edge));
        const cls = classes.filter(Boolean).filter(function (c, i, all) { return all.indexOf(c) === i; }).join(" ");
        const path = svgEl("path");
        path.setAttribute("d", d);
        path.setAttribute("class", cls);
        path.dataset.key = lane.key;
        path.dataset.lane = lane.id;
        path.dataset.tier = lane.tier || lane.sourceTier;
        path.dataset.sourceTier = lane.sourceTier;
        path.dataset.targetTier = lane.targetTier;
        path.dataset.source = lane.sourceId;
        path.dataset.target = lane.targetId;
        path.dataset.kind = lane.kind;
        (lane.neutral ? gCalm : gVivid).append(path);
        const hit = svgEl("path");
        hit.setAttribute("d", d);
        hit.setAttribute("class", "whit");
        hit.dataset.key = lane.key;
        hit.dataset.lane = lane.id;
        hit.dataset.tier = lane.tier || lane.sourceTier;
        hit.dataset.source = lane.sourceId;
        hit.dataset.target = lane.targetId;
        hit.dataset.kind = lane.kind;
        const title = svgEl("title");
        const pinHint = tr("js.settings.tier_routing.legend.pin_hint");
        if (lane.kind === "exception") {
          const tier = lane.tier || lane.sourceTier;
          title.textContent = tr("js.settings.tier_routing.legend.exception") + (tier ? " " + M.sh(tier) : "") + " — " + pinHint;
        } else {
          title.textContent = pinHint;
        }
        hit.append(title);
        gHit.append(hit);
        if (lane.kind === "exception" || lane.kind === "fixed") {
          const mx = (from.x + to.x) / 2, my = (from.y + to.y) / 2;
          const label = svgEl("g");
          label.setAttribute("class", "wlabel d-" + lane.dest);
          label.setAttribute("transform", "translate(" + (mx - 5) + "," + (my - 7) + ")");
          label.dataset.key = lane.key;
          label.dataset.lane = lane.id;
          label.dataset.tier = lane.tier || lane.sourceTier;
          const bg = svgEl("circle");
          bg.setAttribute("cx", "5"); bg.setAttribute("cy", "5"); bg.setAttribute("r", "5.4");
          bg.setAttribute("class", "wlabel-bg");
          label.append(bg);
          tierGlyphNodes(label, lane.tier || lane.sourceTier);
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
    if (host) { focus = view; view = typeof host.displayView === "function" ? host.displayView() : S.view; }
    focusStates.set(root, { S: Object.assign({}, S, { view: view }), focus: focus });
    const lit = M.litFor(view, focus);
    root.classList.toggle("focusing", !!focus);
    root.querySelectorAll("[data-id]").forEach(function (n) { n.classList.toggle("lit", !!focus && !!lit.ids[n.dataset.id]); });
    function isLit(w) {
      if (!focus) return false;
      if (lit.keys[w.dataset.key]) return true;
      if (w.dataset.lane && lit.lanes && lit.lanes[w.dataset.lane]) return true;
      return false;
    }
    root.querySelectorAll(".wire, .wlabel").forEach(function (w) {
      const on = isLit(w);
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

  window.WsTierGraph = { roleTitle: roleTitle, bareOptions: bareOptions, destLabel: destLabel, dynamicRouteText: dynamicRouteText, directTargetText: directTargetText, resolvedSummary: resolvedSummary, roleDescription: roleDescription, text: text, el: el, btn: btn, svgEl: svgEl, nodeIcon: nodeIcon, harnessIcon: harnessIcon, tierCube: tierCube, harnessTierLit: harnessTierLit, bundleTierLit: bundleTierLit, graph: graph, bareCard: bareCard, drawWires: drawWires, applyFocus: applyFocus, routeChips: routeChips, pinDisplay: pinDisplay, pinLabel: pinLabel, dispHarness: dispHarness, dispToken: dispToken, unsupportedBanner: unsupportedBanner, tierIcon: tierIcon, tierBadgeSvg: tierBadgeSvg, tierGlyphNodes: tierGlyphNodes };
})();
