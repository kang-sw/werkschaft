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
  const hasOwn = (obj, key) => Boolean(obj && typeof obj === "object" && Object.prototype.hasOwnProperty.call(obj, key));

  function text(key, fallback, ...args) {
    const value = tr(key, ...args);
    if (value !== key) return value;
    return String(fallback).replace(/\{(\d+)\}/g, function (_, index) {
      return args[Number(index)] === undefined ? "{" + index + "}" : String(args[Number(index)]);
    });
  }
  function dispHarness(h) {
    const B = window.WsBundleBadge, s = String(h || "");
    return B && typeof B.displayHarness === "function" ? B.displayHarness(s) : s;
  }
  function dispToken(t) {
    const B = window.WsBundleBadge, s = String(t || "");
    return B && typeof B.displayTierToken === "function" ? B.displayTierToken(s) : s;
  }
  function pinLabel(pin, fallback) {
    const pins = window.WsTierPins;
    if (pin && pins && typeof pins.label === "function") {
      const displayPin = pin.harness === "pi-rpc" ? Object.assign({}, pin, { harness: dispHarness(pin.harness) }) : pin;
      const value = pins.label(displayPin);
      if (value) return value;
    }
    return fallback || "";
  }
  // pinDisplay is the one text for a pin on a route: its readable label in place
  // of the generated bundle name, also for name:size, which picks the only slot
  // of that same bundle. The dock trace and the hover tooltip both use it.
  function pinDisplay(route, value) {
    const pins = window.WsTierPins;
    if (!value) return "";
    if (route && route.pin) {
      const bare = String(value).split(":")[0];
      if (bare === route.bundle || (pins && typeof pins.isPinToken === "function" && pins.isPinToken(bare))) {
        return pinLabel(route.pin, value);
      }
    }
    return dispToken(value);
  }
  function disabledTarget(h) {
    if (M.harnessTarget) return M.harnessTarget(h);
    const s = String(h || "").trim().toLowerCase();
    return s === "pi" ? "werk" : s;
  }
  function disabledText(h) {
    return tr("js.settings.tier_routing.disabled.reference", dispHarness(disabledTarget(h) || h));
  }
  function routeDisabled(view, route) {
    if (M.routeDisabledHarness) return M.routeDisabledHarness(view, route);
    const text = String(route && route.binding_error || "") + " " + String(route && route.unavailable || "");
    if (text.indexOf("disabled_harness") >= 0) return (route && route.harness) || "";
    return view && route && route.harness && M.harnessDisabled && M.harnessDisabled(view, route.harness) ? route.harness : "";
  }
  function staleDisabledText(view, value) {
    return Array.isArray(view && view.disabled_harnesses) && String(value || "").indexOf("disabled_harness") >= 0;
  }
  function edgeDisabled(view, node, edge) {
    if (!edge || edge.kind === "caller") return "";
    if (edge.kind === "harness" && M.harnessDisabled && M.harnessDisabled(view, edge.to)) return edge.to;
    if (edge.pin && M.harnessDisabled && M.harnessDisabled(view, edge.pin.harness)) return edge.pin.harness;
    const route = node && node.routes && node.routes.find(function (r) { return r.size === edge.selector; });
    return route ? routeDisabled(view, route) : "";
  }
  // A bare row's pointer reads as the pin's label; a dangling row has no pin and
  // keeps its raw pointer.
  function bundleOptionText(row) {
    return row.pin ? pinLabel(row.pin, row.pointer) : row.pointer || "";
  }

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
    return dispHarness(harness || dest);
  }
  function dynamicRouteText(route) {
    const kind = M.dynamicKind(route);
    if (kind === "caller") return tr("js.settings.tier_routing.caller.sub");
    if (kind === "@caller") return tr("js.settings.tier_routing.dynamic.caller_bypass");
    if (kind === "caller_sink") return tr("js.settings.tier_routing.dynamic.caller_sink");
    if (kind === "@lead") return tr("js.settings.tier_routing.dynamic.lead_sub");
    return "";
  }
  function directTargetText(node, edge, view) {
    if (!edge || edge.kind === "caller") return tr("js.settings.tier_routing.caller.sub");
    const disabled = view ? edgeDisabled(view, node, edge) : "";
    let base;
    if (edge.dangling) base = edge.target || edge.to || "";
    else if (edge.pin) base = pinLabel(edge.pin, edge.to || edge.target || "");
    else {
      const size = edge.size || "*";
      if (edge.kind === "@caller" || edge.kind === "@lead") base = edge.kind + "." + size;
      else if (edge.kind === "harness") base = dispToken(edge.to + "." + size);
      else base = (edge.to || edge.target || "") + (size !== "*" ? ":" + size : "");
    }
    return disabled ? base + " · " + disabledText(disabled) : base;
  }
  function resolvedSummary(view, node) {
    const route = M.primaryRoute(node);
    if (!route) return "";
    const disabled = routeDisabled(view, route);
    if (M.isDynamicRoute(route)) {
      const dyn = dynamicRouteText(route);
      return disabled ? dyn + " · " + disabledText(disabled) : dyn;
    }
    if (route.error) return route.error;
    const target = route.pin
      ? pinLabel(route.pin, route.bundle || "")
      : route.bundle || (route.harness ? dispToken(route.harness + "." + (route.resolved || route.size || node.size || "*")) : "");
    if (disabled) return target + (target ? " · " : "") + disabledText(disabled);
    const binding = route.pin ? "" : M.bindText(route);
    const unavailable = route.unavailable && !staleDisabledText(view, route.unavailable) ? " · " + route.unavailable : "";
    return target + (binding ? " (" + binding + ")" : "") + unavailable;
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
    return pinDisplay(route, hop.to || "");
  }

  // ---- route chips (the dock, the inspector, a bare row's tooltip)
  function routeChips(route, empty, view) {
    const wrap = el("span", "route");
    if (!route) { wrap.append(el("span", "hint", empty || "")); return wrap; }
    const dyn = M.dynamicKind(route), hops = route.hops || [];
    const start = route.token || (!hops.length ? route.bundle : "");
    if (route.error) { wrap.append(el("code", "hop", pinDisplay(route, start || "")), el("span", "arrow", "→"), el("span", "err", route.error)); return wrap; }
    wrap.append(el("code", "hop start", pinDisplay(route, start || "")));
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
    const disabled = routeDisabled(view, route);
    if (disabled) {
      const msg = disabledText(disabled);
      wrap.classList.add("tr-disabled");
      wrap.dataset.tierDisabled = disabledTarget(disabled);
      if (dyn) {
        const dynText = dynamicRouteText(route);
        wrap.append(el("span", "binding", dynText + " · " + msg));
      } else {
        const binding = el("span", "err tr-disabled-ref", msg);
        binding.dataset.tierDisabled = disabledTarget(disabled);
        wrap.append(binding);
      }
      if (route.availability_unknown) {
        const note = el("span", "unknown", route.availability_unknown);
        note.dataset.tierAvailabilityUnknown = route.harness;
        wrap.append(note);
      }
      return wrap;
    }
    if (dyn) {
      wrap.append(el("span", "binding", dynamicRouteText(route)));
    } else {
      const bindingError = staleDisabledText(view, route.binding_error) ? "" : route.binding_error;
      const binding = bindingError ? el("span", "err", bindingError)
        : route.pin ? null
        : el("span", "binding rmodel", [dispHarness(route.harness), route.provider, route.model, route.effort].filter(Boolean).join(" · "));
      if (binding) wrap.append(binding);
      // Backend availability is caller-independent today (no production
      // backend sets crossHarnessRefusal). It applies to concrete routes.
      if (route.unavailable && !staleDisabledText(view, route.unavailable)) {
        (binding || wrap).dataset.tierUnavailable = route.harness;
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
    card.append(el("span", "dot"), el("b", "nm", title));
    const missing = edges.find(function (e) { return e.dangling; });
    if (missing) card.append(unavailMark(tr("js.settings.tier_routing.matrix.dangling", missing.target || missing.to)));
    if (disabledRoute) {
      const tag = el("span", "tag warn tr-warning tr-disabled-tag", tr("js.settings.tier_routing.disabled.tag"));
      tag.title = disabledText(disabledHarness);
      card.append(tag);
    }
    if (node.shadows_global_bundle) card.append(el("span", "tag warn tr-warning", tr("js.settings.tier_routing.matrix.shadow")));
    edges.filter(function (e) { return e.selector !== "*"; }).forEach(function (e) {
      const pin = el("span", "pin d-" + (M.destOfEdge ? M.destOfEdge(S.view, node, e) : "other"));
      pin.dataset.selector = e.selector;
      pin.title = M.sh(e.selector) + " → " + directTargetText(node, e, S.view);
      const disabled = edgeDisabled(S.view, node, e);
      if (disabled) {
        pin.classList.add("tr-disabled");
        pin.dataset.tierDisabled = disabledTarget(disabled) || disabled;
      }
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
    return M.layout(view).terms.filter(function (id) {
      const h = id.indexOf("h:") === 0 ? id.slice(2) : "";
      return h && h !== "pi" && !(M.harnessDisabled && M.harnessDisabled(view, h));
    }).map(function (id) { return id.slice(2); });
  }
  function legacyPiToken(pointer) {
    const token = String(pointer || "");
    return token === "pi.*" || M.SIZES.some(function (size) { return token === "pi." + size; }) ? token : "";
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
        : h === "@lead" ? tr("js.settings.tier_routing.dynamic.lead") + " (@lead)" : dispHarness(h);
      const keepToken = dispToken(h + ".*");
      const keepArg = keepToken.endsWith(".*") ? keepToken.slice(0, -2) : h;
      [["*", tr("js.settings.tier_routing.bare.keep", keepArg)]].concat(M.SIZES.map(function (s) { return [s, dispToken(h + "." + s)]; })).forEach(function (pair) {
        const o = el("option", "", pair[1]);
        o.value = h + "." + pair[0];
        group.append(o);
      });
      select.append(group);
    });
    const bundles = M.visibleBundles(view.bundles);
    if (bundles.length) {
      const group = document.createElement("optgroup");
      group.label = tr("js.settings.tier_routing.group.bundles");
      let offered = 0;
      bundles.forEach(function (b) {
        [M.bundleTarget(b)].concat(b.slots ? M.SIZES.map(function (s) { return b.name + ":" + s; }) : []).forEach(function (ptr) {
          const sel = ptr === b.name ? "" : ptr.slice(b.name.length + 1);
          if (M.bundleDisabledHarness && M.bundleDisabledHarness(view, b, sel, size)) return;
          const o = el("option", "", ptr);
          o.value = ptr;
          group.append(o);
          offered++;
        });
      });
      if (offered) select.append(group);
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
    const S = host.S, view = S.view, u = M.usage(view), bundles = M.visibleBundles(view.bundles);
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
      th.append(el("i", "inport"), el("b", "tn mono", dispHarness(h)));
      if (h === "pi") {
        const retired = el("span", "tag fall", tr("js.settings.tier_routing.retired_pi"));
        retired.dataset.tierRetired = h;
        th.append(retired);
      }
      const star = el("span", "star" + (use["*"] ? " used" : ""), "*");
      star.title = tr("js.settings.tier_routing.star.hint");
      th.append(star, el("span", "tcnt", use.total ? String(use.total) : ""));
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
      term.append(th);
      const chips = el("div", "tchips");
      M.SIZES.forEach(function (s) {
        const chip = el("span", "tchip" + (use[s] ? " used" : ""), M.SHORT[s]);
        chip.dataset.drop = "harness:" + h + ":" + s;
        chip.title = tr("js.settings.tier_routing.chip.pin", dispToken(h + "." + s));
        chips.append(chip);
      });
      th.append(chips);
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
      term.append(el("i", "inport"));
      if (window.WsTierBadges) term.append(window.WsTierBadges.syncRef(window.WsTierBadges.refCarrier(), S, b.name, "", b));
      term.append(el("b", "tn mono", b.name));
      if (b.slots) {
        const chips = el("div", "tchips");
        const g = S && S.scopes && S.scopes.global;
        const bundleTiers = g && g.tierBadges && hasOwn(g.tierBadges, b.name) ? g.tierBadges[b.name] : null;
        M.SIZES.forEach(function (size) {
          const chip = el("span", "tchip" + (b.slots[size] ? " used" : ""), M.sh(size));
          chip.dataset.drop = "bundle:" + b.name + ":" + size;
          chip.title = b.name + ":" + size;
          if (b.slots[size] && window.WsTierBadges && bundleTiers && hasOwn(bundleTiers, size)) {
            const span = window.WsTierBadges.syncRef(window.WsTierBadges.refCarrier(), S, b.name, size, b);
            if (!span.hidden) chip.append(span);
          }
          chips.append(chip);
        });
        term.append(chips);
      } else term.append(el("span", "tsub mono", [dispHarness(b.harness), b.model, b.effort].filter(Boolean).join(" · ")));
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

  window.WsTierGraph = { roleTitle: roleTitle, bareOptions: bareOptions, destLabel: destLabel, dynamicRouteText: dynamicRouteText, directTargetText: directTargetText, resolvedSummary: resolvedSummary, roleDescription: roleDescription, text: text, el: el, btn: btn, svgEl: svgEl, graph: graph, bareCard: bareCard, drawWires: drawWires, applyFocus: applyFocus, routeChips: routeChips, pinDisplay: pinDisplay, pinLabel: pinLabel, dispHarness: dispHarness, dispToken: dispToken, unsupportedBanner: unsupportedBanner };
})();
