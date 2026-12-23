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
    lh.append(el("b", "tn", tr("js.settings.tier_routing.dynamic.lead")), el("code", "", "@lead"), el("span", "tcnt", String(u["@lead"])));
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
