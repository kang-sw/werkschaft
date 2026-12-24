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
  // Shared #agisland tier insignia (the same 10x10 vector shapes as the HUD
  // badge in dashboard-hud.js): one circle for small, twin pips for medium,
  // a triangle for large, a ringed four-point star for xlarge.
  const TIER_LABELS = { small: "Small", medium: "Medium", large: "Large", xlarge: "Extra large" };
  const TIER_GLYPH_SPEC = {
    small: [{ tag: "circle", attrs: { cx: "5", cy: "5", r: "1.5", fill: "#b9c0cb" } }],
    medium: [
      { tag: "circle", attrs: { cx: "3.4", cy: "5", r: "1.25", fill: "#6cbcf5" } },
      { tag: "circle", attrs: { cx: "6.6", cy: "5", r: "1.25", fill: "#6cbcf5" } }
    ],
    large: [
      { tag: "circle", attrs: { cx: "5", cy: "3.1", r: "1.1", fill: "#f2bb4a" } },
      { tag: "circle", attrs: { cx: "3.2", cy: "6.2", r: "1.1", fill: "#f2bb4a" } },
      { tag: "circle", attrs: { cx: "6.8", cy: "6.2", r: "1.1", fill: "#f2bb4a" } }
    ],
    xlarge: [
      { tag: "circle", attrs: { cx: "5", cy: "5", r: "4.2", fill: "none", stroke: "#ffd36b", "stroke-width": ".7", opacity: ".8" } },
      { tag: "path", attrs: { d: "M5 1.4L6.08 3.92L8.6 5L6.08 6.08L5 8.6L3.92 6.08L1.4 5L3.92 3.92Z", fill: "#ffd36b" } }
    ]
  };
  function tierGlyphNodes(parent, size) {
    (TIER_GLYPH_SPEC[size] || []).forEach(function (spec) {
      const node = svgEl(spec.tag);
      Object.keys(spec.attrs).forEach(function (key) { node.setAttribute(key, spec.attrs[key]); });
      parent.append(node);
    });
    return parent;
  }
  function tierBadgeSvg(size) {
    const svg = svgEl("svg");
    svg.setAttribute("class", "tier-svg");
    svg.setAttribute("viewBox", "0 0 10 10");
    svg.setAttribute("width", "10");
    svg.setAttribute("height", "10");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("focusable", "false");
    svg.dataset.tierSvg = size;
    return tierGlyphNodes(svg, size);
  }
  function tierIcon(size, extra, title) {
    const wrap = el("span", "tier-ico" + (extra ? " " + extra : ""));
    wrap.dataset.tierIcon = size;
    const label = title || TIER_LABELS[size] || size || "";
    if (label) { wrap.title = label; wrap.setAttribute("aria-label", label); }
    wrap.append(tierBadgeSvg(size));
    return wrap;
  }
  // Leaf-card markers: single-source built-ins read as circuit chips,
  // replaceable playbooks as person/agent silhouettes. Both inherit the
  // card's destination accent via currentColor (the --h custom property).
  function nodeIcon(kind) {
    const wrap = el("span", "node-ico " + kind);
    wrap.dataset.nodeIcon = kind;
    const svg = svgEl("svg");
    svg.setAttribute("viewBox", "0 0 16 16");
    svg.setAttribute("width", "14");
    svg.setAttribute("height", "14");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("focusable", "false");
    function path(d) { const p = svgEl("path"); p.setAttribute("d", d); svg.append(p); return p; }
    if (kind === "circuit") {
      svg.setAttribute("fill", "none");
      svg.setAttribute("stroke", "currentColor");
      svg.setAttribute("stroke-width", "1.4");
      const die = svgEl("rect");
      die.setAttribute("x", "5"); die.setAttribute("y", "5");
      die.setAttribute("width", "6"); die.setAttribute("height", "6");
      die.setAttribute("rx", "1");
      svg.append(die);
      path("M5 6.5H2.8M5 9.5H2.8M11 6.5h2.2M11 9.5h2.2M8 5V2.8M6.5 5V3.2M9.5 5V3.2M8 11v2.2M6.5 11v1.8M9.5 11v1.8").setAttribute("stroke-linecap", "round");
    } else {
      svg.setAttribute("fill", "none");
      svg.setAttribute("stroke", "currentColor");
      svg.setAttribute("stroke-width", "1.4");
      const head = svgEl("circle");
      head.setAttribute("cx", "8"); head.setAttribute("cy", "5"); head.setAttribute("r", "2.7");
      svg.append(head);
      path("M3.2 13.6c.8-2.5 2.6-3.8 4.8-3.8s4 1.3 4.8 3.8").setAttribute("stroke-linecap", "round");
    }
    wrap.append(svg);
    return wrap;
  }

  // Canonical harness brand marks, drawn on the same 16px grid as nodeIcon.
  // They inherit the destination accent (--h) through currentColor so the
  // modal header, matrix identity cells, and Depth-0 cards read as one family.
  const HARNESS_GLYPHS = {
    claude: {
      paths: ["M8 2.1v11.8", "M2.1 8h11.8", "M3.8 3.8l8.4 8.4", "M12.2 3.8l-8.4 8.4"]
    },
    codex: {
      paths: [
        "M8 1.7 13.4 4.7v6.6L8 14.3 2.6 11.3V4.7z",
        "M6.1 6.1 8.2 8 6.1 9.9",
        "M9.2 9.9h2.4"
      ]
    },
    agy: {
      shapes: [
        { tag: "ellipse", attrs: { cx: "8", cy: "8", rx: "6.1", ry: "2.7", transform: "rotate(-28 8 8)" } },
        { tag: "circle", attrs: { cx: "8", cy: "8", r: "2", fill: "currentColor", stroke: "none" } }
      ]
    },
    werk: {
      paths: ["M2.8 4.5 5.2 11.5 8 6.2l2.8 5.3 2.4-7"]
    },
    "pi-rpc": {
      paths: ["M3.4 5.2c1.4-.4 2.9-.6 4.6-.6s3.2.2 4.6.6", "M6 5.4v5.9", "M10 5.4v5.9"]
    },
    pi: {
      paths: ["M3.4 5.2c1.4-.4 2.9-.6 4.6-.6s3.2.2 4.6.6", "M6 5.4v5.9", "M10 5.4v5.9"]
    }
  };
  function harnessIcon(name, opts) {
    opts = opts || {};
    const h = String(name || "").trim().toLowerCase();
    const glyph = HARNESS_GLYPHS[h];
    if (!glyph) return null;
    const wrap = el("span", "harness-ico" + (opts.size ? " " + opts.size : "") + (opts.used ? " used" : ""));
    wrap.dataset.h = h;
    if (opts.title) wrap.title = opts.title;
    const svg = svgEl("svg");
    svg.setAttribute("viewBox", "0 0 16 16");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("focusable", "false");
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "1.5");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    (glyph.paths || []).forEach(function (d) {
      const p = svgEl("path");
      p.setAttribute("d", d);
      svg.append(p);
    });
    (glyph.shapes || []).forEach(function (spec) {
      const node = svgEl(spec.tag);
      Object.keys(spec.attrs || {}).forEach(function (key) {
        node.setAttribute(key, String(spec.attrs[key]));
      });
      svg.append(node);
    });
    wrap.append(svg);
    return wrap;
  }

  // Tier cube: a compact text-free depth-0 indicator. Multi-tier cards render
  // a 2x2 split cube (S/M/L/XL quadrants, lit when the slot is configured);
  // single-tier cards render one undivided 1x1 cube in the same footprint.
  function tierCubeLabel(lit, multi) {
    const states = M.SIZES.map(function (s) { return M.SHORT[s] + (lit && lit[s] ? " ✓" : " ✕"); }).join(" · ");
    const kind = multi
      ? text("js.settings.tier_routing.matrix.multi", "Multi-tier")
      : text("js.settings.tier_routing.matrix.single", "Single model");
    return kind + " — " + states;
  }
  function tierCube(lit, opts) {
    opts = opts || {};
    const multi = opts.multi !== false;
    const wrap = el("span", "tcube " + (multi ? "multi" : "single"));
    const list = M.SIZES.filter(function (s) { return Boolean(lit && lit[s]); });
    wrap.dataset.tierCube = multi ? "multi" : "single";
    wrap.dataset.lit = list.join(",");
    if (!multi) wrap.classList.add(list.length ? "on" : "off");
    const label = tierCubeLabel(lit || {}, multi);
    wrap.title = label;
    wrap.setAttribute("role", "img");
    wrap.setAttribute("aria-label", label);
    if (multi) {
      M.SIZES.forEach(function (s) {
        const on = Boolean(lit && lit[s]);
        const q = el("i", "tcq q-" + s + (on ? " on" : " off"));
        q.dataset.size = s;
        q.setAttribute("aria-hidden", "true");
        if (opts.drop) q.dataset.drop = opts.drop(s);
        if (opts.tip) q.title = opts.tip(s);
        wrap.append(q);
      });
    }
    return wrap;
  }
  // Built-in harnesses light a quadrant when that harness has a configured
  // agents.tier slot for the size (harnessTierSnapshot exposes the resolved
  // slot; an empty model is an unset tier, matching HarnessTiers). Without a
  // snapshot (detached/unit fixtures) fall back to reference usage counts.
  function harnessTierLit(host, h, use) {
    const snap = host && typeof host.harnessTierSnapshot === "function" ? host.harnessTierSnapshot() : null;
    const slots = snap && hasOwn(snap, h) ? snap[h] : null;
    const out = {};
    if (slots) {
      M.SIZES.forEach(function (s) { out[s] = Boolean(slots[s] && String(slots[s].model || "").trim()); });
    } else if (snap && Object.keys(snap).length) {
      M.SIZES.forEach(function (s) { out[s] = false; });
    } else {
      M.SIZES.forEach(function (s) { out[s] = Boolean(use && use[s]); });
    }
    return out;
  }
  // Bundles light each quadrant when that tier slot exists; a single-tier
  // bundle lights its 1x1 cube when it carries a harness/model.
  function bundleTierLit(b) {
    const out = {};
    if (b && b.slots) M.SIZES.forEach(function (s) { out[s] = Boolean(b.slots[s]); });
    else {
      const on = Boolean(b && (b.harness || b.model));
      M.SIZES.forEach(function (s) { out[s] = on; });
    }
    return out;
  }

  const isNodeSel = (S, name) => !!S.selected && S.selected.type === "node" && S.selected.name === name;

  function roleTitle(node) {
    const key = node.kind === "role" && ({
      "worker-supervisor-triage": "js.settings.tier_routing.role.worker_supervisor_triage",
      "worker-supervisor-alert": "js.settings.tier_routing.role.worker_supervisor_alert",
      "compaction-summary": "js.settings.tier_routing.role.compaction_summary"
    })[node.name];
    if (key) return tr(key);
    return node.name;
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
  function singleRouteReadout(view, node) {
    const route = M.resolvedSingleRoute ? M.resolvedSingleRoute(node) : null;
    if (!route) return "";
    if (route.error) return route.error;
    const disabled = routeDisabled(view, route);
    const disabledBinding = String(route.binding_error || "").indexOf("disabled_harness") >= 0;
    if (route.model) {
      const value = [dispHarness(route.harness), route.model, route.effort].filter(Boolean).join(" · ");
      const notes = [];
      if (disabled) notes.push(disabledText(disabled));
      if (route.unavailable && !staleDisabledText(view, route.unavailable) && route.unavailable !== route.binding_error && !(disabled && String(route.unavailable).indexOf("disabled_harness") >= 0)) notes.push(route.unavailable);
      if (route.binding_error && !staleDisabledText(view, route.binding_error) && !(disabled && disabledBinding)) notes.push(route.binding_error);
      if (route.availability_unknown && !staleDisabledText(view, route.availability_unknown)) notes.push(route.availability_unknown);
      return [value].concat(notes).filter(Boolean).join(" · ");
    }
    if (M.isDynamicRoute(route)) {
      const dyn = dynamicRouteText(route);
      return disabled ? dyn + " · " + disabledText(disabled) : dyn;
    }
    const evidence = [];
    if (disabled) evidence.push(disabledText(disabled));
    if (route.binding_error && !staleDisabledText(view, route.binding_error) && !(disabled && disabledBinding)) evidence.push(route.binding_error);
    if (route.unavailable && !staleDisabledText(view, route.unavailable) && route.unavailable !== route.binding_error && !(disabled && String(route.unavailable).indexOf("disabled_harness") >= 0)) evidence.push(route.unavailable);
    if (route.availability_unknown && !staleDisabledText(view, route.availability_unknown)) evidence.push(route.availability_unknown);
    if (evidence.length) return evidence.join(" · ");
    if (!route.harness) return "";
    const size = route.resolved || route.size || (M.singleSourceTier ? M.singleSourceTier(node) : "");
    return dispHarness(route.harness) + (size ? "." + size : "");
  }
  function resolvedSummary(view, node) {
    if (M.nodeIsSingleSource && M.nodeIsSingleSource(node)) return singleRouteReadout(view, node);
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

  // ---- tier pins, horizontal 4-split strips, and node cards
  // Multi-tier cards cluster four centered S/M/L/XL zones (25/42/58/75%).
  // An explicit tier override reveals the full four-tooth output comb: mapped
  // teeth are vivid (.on) and unmapped teeth stay dim (.dim) so every tier is
  // grabbable in fixed order. Zero-mapped cards keep a clean face; the
  // surrounding outer card margin is the wildcard "*" grab/drop surface with
  // no visible star pin or segment. Single-source roles and 1x1 bundles keep
  // one centered pin and a unified whole-card interaction.
  const PIN_ORDER = ["small", "medium", "large", "xlarge"];
  function outputPins(node, opts) {
    opts = opts || {};
    const view = opts.view;
    const wrap = el("span", "opins" + (opts.single ? " single" : ""));
    if (opts.single) {
      const pin = el("span", "pin single on");
      pin.dataset.pinOut = "single";
      pin.dataset.tierPin = "out";
      pin.dataset.pinIo = "out";
      pin.dataset.pinTier = "single";
      pin.dataset.pinOwner = "n:" + node.name;
      pin.dataset.port = "1";
      pin.title = tr("js.settings.tier_routing.drop.port");
      wrap.append(pin);
      return wrap;
    }
    const state = M.sourcePinState ? M.sourcePinState(view, node) : {};
    const edges = node.edges || [];
    const comb = PIN_ORDER.some(function (tier) { return !!state[tier]; });
    if (!comb) return wrap;
    PIN_ORDER.forEach(function (tier) {
      const edge = edges.find(function (e) { return e.selector === tier; });
      const mapped = !!(state[tier] && edge);
      const dest = mapped ? M.destOfEdge(view, node, edge) : (M.destOfNode ? M.destOfNode(view, node) : "other");
      const pin = el("span", "pin sat " + (mapped ? "on" : "dim") + " d-" + dest);
      pin.dataset.selector = tier;
      pin.dataset.pinOut = tier;
      pin.dataset.tierPin = "out";
      pin.dataset.pinIo = "out";
      pin.dataset.pinTier = tier;
      pin.dataset.pinOwner = "n:" + node.name;
      pin.dataset.port = "1";
      if (mapped) {
        pin.title = M.sh(tier) + " → " + directTargetText(node, edge, view);
        const disabled = edgeDisabled(view, node, edge);
        if (disabled) {
          pin.classList.add("tr-disabled");
          pin.dataset.tierDisabled = disabledTarget(disabled) || disabled;
        }
      } else {
        pin.title = M.sh(tier) + " — " + tr("js.settings.tier_routing.drop.port");
      }
      wrap.append(pin);
    });
    return wrap;
  }
  function inputPins(owner, opts) {
    opts = opts || {};
    const wrap = el("span", "ipins" + (opts.single ? " single" : ""));
    if (opts.single) {
      const pin = el("span", "ipin pin single on" + (opts.dest ? " d-" + opts.dest : ""));
      pin.dataset.pinIn = "single";
      pin.dataset.tierPin = "in";
      pin.dataset.pinIo = "in";
      pin.dataset.pinTier = "single";
      pin.dataset.pinOwner = owner;
      pin.title = tr("js.settings.tier_routing.drop.port");
      wrap.append(pin);
      return wrap;
    }
    const state = opts.view && M.targetPinState ? M.targetPinState(opts.view, owner) : {};
    const comb = PIN_ORDER.some(function (tier) { return !!state[tier]; });
    PIN_ORDER.forEach(function (tier) {
      const active = !!state[tier];
      const pin = el("span", "ipin pin" + (opts.dest ? " d-" + opts.dest : "") + (active ? " on" : comb ? " dim" : " off"));
      pin.dataset.pinIn = tier;
      pin.dataset.tierPin = "in";
      pin.dataset.pinIo = "in";
      pin.dataset.pinTier = tier;
      pin.dataset.pinOwner = owner;
      if (opts.slotPrefix) pin.dataset.dropSlot = opts.slotPrefix + ":" + tier;
      pin.title = TIER_LABELS[tier] || tier;
      wrap.append(pin);
    });
    return wrap;
  }
  function tierStrip(mode, prefix) {
    const strip = el("div", "tstrip " + mode);
    M.SIZES.forEach(function (tier) {
      const seg = el("span", "tseg");
      if (mode === "src") {
        seg.dataset.tierGrab = tier;
        seg.title = M.sh(tier) + " — " + tr("js.settings.tier_routing.drop.port");
      } else {
        seg.dataset.dropSlot = prefix + ":" + tier;
        seg.dataset.dropTier = tier;
        seg.title = (TIER_LABELS[tier] || tier) + " → " + M.sh(tier);
      }
      seg.append(tierIcon(tier));
      strip.append(seg);
    });
    return strip;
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

  window.WsTierGraphLayout = {
    text, dispHarness, dispToken, pinLabel, pinDisplay, disabledTarget, disabledText, routeDisabled, staleDisabledText, bundleOptionText,
    el, btn, svgEl, tierGlyphNodes, tierBadgeSvg, tierIcon, nodeIcon, harnessIcon, tierCube, harnessTierLit, bundleTierLit,
    isNodeSel, roleTitle, destLabel, dynamicRouteText, directTargetText, singleRouteReadout, resolvedSummary,
    routeChips, outputPins, inputPins, tierStrip, legacyPiToken, bareOptions
  };
})();
