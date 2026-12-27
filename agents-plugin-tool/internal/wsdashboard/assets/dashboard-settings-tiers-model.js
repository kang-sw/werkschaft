// Tier routing editor model (agent.tier_routing): the pure half of the graph
// editor. Everything here reads the daemon's description of the graph (edges,
// depth, inbound references, per-size routes: GET /api/config/tier-routing)
// and the routing value being edited; nothing touches the DOM or the network.
// Resolution itself stays the daemon's: a drag is validated here only because
// the answer must be synchronous while the pointer moves, and the daemon
// validates every preview and save again.
(function () {
  "use strict";

  const tr = (...args) => window.wsT(...args);
  const SIZES = ["small", "medium", "large", "xlarge"];
  const SHORT = { small: "S", medium: "M", large: "L", xlarge: "XL" };
  const MAX_HOPS = 8;
  // The harness cards always offered as pointer targets (pi-rpc is a full
  // worker-capable harness in the default palette). Any other harness (such as
  // retired pi) shows only while a stored route uses it.
  const PALETTE = ["claude", "codex", "agy", "werk", "pi-rpc"];
  // The five built-in harnesses: fixed identity, four tier slots each. The
  // Tier Routing harness matrix and Harness Mode edit these (agents.tier).
  const BUILTIN_HARNESSES = PALETTE.slice();
  // Single-slot roles are identified only by the daemon's DTO field
  // single_slot === true; their nominal_tier (which may carry a qualified
  // suffix such as @lead.medium) and authoritative single_route come from the
  // same view. Legacy views without these fields keep the multi-tier
  // presentation built from routes and size.
  function nodeIsSingleSource(node) { return !!node && node.single_slot === true; }
  function resolvedSingleRoute(node) {
    return node && node.single_slot === true && node.single_route && typeof node.single_route === "object" ? node.single_route : null;
  }
  function nominalTierSize(value) {
    const raw = String(value || "").trim();
    if (!raw) return "";
    const dot = raw.lastIndexOf(".");
    const size = dot >= 0 ? raw.slice(dot + 1) : raw;
    return SIZES.indexOf(size) >= 0 ? size : "";
  }
  function singleSourceTier(node) {
    const nominal = nominalTierSize(node && node.nominal_tier);
    if (nominal) return nominal;
    const route = resolvedSingleRoute(node);
    if (route && !route.error) {
      const size = nominalTierSize(route.size) || nominalTierSize(route.resolved);
      if (size) return size;
    }
    return nominalTierSize(node && node.size) || "small";
  }
  const RESERVED_TIERS = ["small", "light", "haiku", "medium", "core", "sonnet", "large", "deep", "opus", "xlarge"];
  const SLUG = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
  const KNOWN_DESTS = { caller: true, lead: true, codex: true, claude: true, agy: true, "pi-rpc": true, pi: true, werk: true, bundle: true };

  function annotate(view) {
    return window.WsTierPins ? window.WsTierPins.annotateView(view) : view;
  }
  function visibleBundles(bundles) { return window.WsTierPins ? window.WsTierPins.visibleBundles(bundles) : (bundles || []); }

  // Stored legacy Pi redirects run on werk; explicit pi-rpc stays its own
  // builtin. Bundle editors and the graph share this policy predicate.
  function harnessTarget(name) {
    const h = String(name || "").trim().toLowerCase();
    return h === "pi" ? "werk" : h;
  }
  function harnessDisabled(view, name) {
    const list = view && Array.isArray(view.disabled_harnesses) ? view.disabled_harnesses : [];
    if (!list.length) return false;
    const target = harnessTarget(name);
    if (!target) return false;
    return list.some(function (item) { return harnessTarget(item) === target; });
  }
  // bundleDisabledHarness returns the disabled harness a concrete bundle
  // selector resolves to, or "". Mirrors TierBundle.slot: a multi-slot bundle
  // looks up the requested size, and :* takes the source size when it is
  // known. A missing slot stays dynamic (caller sink), not disabled. Without
  // a concrete size a multi-slot bundle is disabled only when all its stored
  // slots are disabled.
  function bundleDisabledHarness(view, bundle, size, sourceSize) {
    if (typeof bundle === "string") bundle = findBundle(view, bundle);
    if (!bundle) return "";
    const disabled = function (h) { return h && harnessDisabled(view, h) ? h : ""; };
    if (bundle.slots && typeof bundle.slots === "object") {
      const key = size && size !== "*" ? size : (sourceSize && sourceSize !== "*" ? sourceSize : "");
      if (key) {
        const slot = bundle.slots[key];
        return slot ? disabled(slot.harness) : "";
      }
      const names = Object.keys(bundle.slots).map(function (k) { return bundle.slots[k] && bundle.slots[k].harness; }).filter(Boolean);
      if (!names.length) return "";
      const off = names.filter(function (h) { return harnessDisabled(view, h); });
      return off.length === names.length ? off[0] : "";
    }
    return disabled(bundle.harness);
  }
  function routeDisabledHarness(view, route) {
    if (!route) return "";
    const text = String(route.binding_error || "") + " " + String(route.unavailable || "");
    const mentions = text.indexOf("disabled_harness") >= 0;
    if (mentions) {
      let named = route.harness || "";
      if (!named) {
        const match = /harness "([^"]+)"/.exec(text);
        named = match ? match[1] : "";
      }
      // A live policy list supersedes a stale backend refusal: re-enabling a
      // harness clears the warning without waiting for a reload.
      if (view && Array.isArray(view.disabled_harnesses)) return named && harnessDisabled(view, named) ? named : "";
      return named;
    }
    return route.harness && harnessDisabled(view, route.harness) ? route.harness : "";
  }

  function clone(value) { return value === undefined ? undefined : JSON.parse(JSON.stringify(value)); }
  function canon(value) {
    if (Array.isArray(value)) return value.map(canon);
    if (value && typeof value === "object") {
      const out = {};
      Object.keys(value).sort().forEach(function (key) { out[key] = canon(value[key]); });
      return out;
    }
    return value;
  }
  function same(a, b) { return JSON.stringify(canon(a)) === JSON.stringify(canon(b)); }
  function sh(size) { return size === "*" ? "*" : (SHORT[size] || size); }

  // A colon target can be a node or a bundle. A legacy bundle may share a
  // group's name, so the source node's described edge (edge, the daemon's
  // resolution of that selector) decides; without one a stored pointer keeps
  // bundle precedence.
  function decode(pointer, view, edge) {
    if (!pointer) return { kind: "none", name: "", size: "*" };
    const dynamic = /^@(caller|lead)\.(\*|small|medium|large|xlarge)$/.exec(pointer);
    if (dynamic) return { kind: dynamic[1], name: "@" + dynamic[1], size: dynamic[2] };
    let i = pointer.indexOf(":");
    if (i >= 0) {
      const name = pointer.slice(0, i);
      const bundle = edge && edge.to === name ? edge.kind === "bundle" : !!findBundle(view, name);
      return { kind: bundle ? "bundle" : "node", name: name, size: pointer.slice(i + 1) };
    }
    i = pointer.indexOf(".");
    if (i >= 0) return { kind: "harness", name: pointer.slice(0, i), size: pointer.slice(i + 1) };
    return { kind: "bundle", name: pointer, size: "" };
  }
  function encode(target) {
    if (target.kind === "caller" || target.kind === "lead") return "@" + target.kind + "." + (target.size || "*");
    if (target.kind === "node") return target.name + ":" + (target.size || "*");
    if (target.kind === "harness") return target.name + "." + (target.size || "*");
    return target.kind === "bundle" ? target.name + (target.size ? ":" + target.size : "") : "";
  }

  // ---- the routing value being edited
  function emptyRouting(routing) {
    return !routing || !["nodes", "bundles", "bare"].some(function (k) { return Object.keys(routing[k] || {}).length; });
  }
  // norm is the canonical form a scope stores: an empty graph is no value.
  function norm(routing) { return emptyRouting(routing) ? null : routing; }
  function flat(routing) {
    const out = {};
    if (!routing) return out;
    Object.keys(routing.nodes || {}).forEach(function (name) {
      const own = routing.nodes[name];
      if (!Object.keys(own).length) out["n:" + name] = "{}";
      Object.keys(own).forEach(function (sel) { out["n:" + name + ":" + sel] = own[sel] || "(none)"; });
    });
    Object.keys(routing.bundles || {}).forEach(function (b) { out["b:" + b] = JSON.stringify(routing.bundles[b]); });
    Object.keys(routing.bare || {}).forEach(function (s) { out["bare:" + s] = routing.bare[s]; });
    return out;
  }
  // diffCount is how many pointers, bundles, and bare entries differ.
  function diffCount(a, b) {
    const fa = flat(a), fb = flat(b), keys = Object.keys(fa).concat(Object.keys(fb));
    let n = keys.filter(function (k, i) { return keys.indexOf(k) === i && fa[k] !== fb[k]; }).length;
    if ((a && !b) || (!a && b)) n = Math.max(n, 1);
    return n;
  }
  function setPtr(routing, name, sel, pointer) {
    routing.nodes = routing.nodes || {};
    routing.nodes[name] = routing.nodes[name] || {};
    // No pointer is no key (the stored value refuses an empty target): the
    // node falls through to the caller, or to its packaged default.
    if (pointer) routing.nodes[name][sel] = pointer; else delete routing.nodes[name][sel];
  }
  function clearSel(routing, name, sel) { if (routing.nodes && routing.nodes[name]) delete routing.nodes[name][sel]; }
  // normalize drops what the packaged defaults already say, so an edit that
  // returns a built-in node to its default stores nothing for it.
  function normalize(view, routing) {
    routing.nodes = routing.nodes || {};
    Object.keys(routing.nodes).forEach(function (name) {
      const node = findNode(view, name), own = routing.nodes[name];
      if (!node || node.kind === "user") return;
      Object.keys(own).forEach(function (sel) {
        if (nodeIsSingleSource(node) && sel !== "*") return;
        if (own[sel] === (node.defaults[sel] || "")) delete own[sel];
      });
      if (!Object.keys(own).length) delete routing.nodes[name];
    });
    if (!Object.keys(routing.nodes).length) delete routing.nodes;
    ["bundles", "bare"].forEach(function (k) { if (routing[k] && !Object.keys(routing[k]).length) delete routing[k]; });
  }

  // ---- lookups in the daemon's description
  function findNode(view, name) { return view && view.nodes.find(function (n) { return n.name === name; }); }
  function findBundle(view, name) { return view && view.bundles?.find(function (b) { return b.name === name; }); }
  function bundleTarget(bundle) { return bundle.name + (bundle.slots ? ":*" : ""); }
  function findGlobalBundle(view, name) {
    return view && (view.global_bundles || view.bundles).find(function (b) { return b.name === name; });
  }
  function refFrom(ref) { return String(ref).split(" ")[0]; }
  function refSel(ref) { return String(ref).split(" ")[1] || "*"; }
  function refsText(refs) { return refs.map(function (r) { return refSel(r) === "*" ? refFrom(r) : refFrom(r) + "·" + sh(refSel(r)); }).join(", "); }
  function edgeTargetId(edge) {
    if (edge.kind === "@lead") return "@lead";
    if (edge.kind === "@caller" || edge.kind === "caller") return "caller";
    if (edge.dangling) return "missing:" + edge.to;
    // A hidden packaged role (stored pointer at a deprecated redirect role)
    // has no card: the edge keeps its raw-target label and draws no wire.
    if (edge.hidden_target) return "hidden:" + edge.to;
    if (edge.pin) return "h:" + edge.pin.harness;
    if (edge.kind === "node") return "n:" + edge.to;
    if (edge.kind === "harness") return "h:" + edge.to;
    return edge.kind === "bundle" ? "b:" + edge.to : "caller";
  }
  function edgeKey(node, edge) {
    return (typeof node === "string" ? node : node.name) + ">" + edgeTargetId(edge) + ">" + (edge.selector || "*");
  }
  // dynamicKind classifies a resolved route per-route from its hops and flags
  // so project bare-remapped concrete routes stay concrete rather than dynamic.
  function dynamicKind(route) {
    if (!route) return "";
    const hops = route.hops || [];
    for (let i = hops.length - 1; i >= 0; i--) {
      const via = hops[i] && hops[i].via;
      if (via === "@lead" || via === "@caller" || via === "caller_sink" || via === "caller") return via;
    }
    if (route.caller_sink) return "caller_sink";
    if (route.caller_fallthrough) return "caller";
    return "";
  }
  function isDynamicRoute(route) { return !!dynamicKind(route); }
  function destKeyForHarness(h) {
    const k = String(h || "").toLowerCase();
    return KNOWN_DESTS[k] ? k : "other";
  }
  function destOfRoute(route) {
    if (!route || route.error) return "other";
    const dyn = dynamicKind(route);
    if (dyn === "@lead") return "lead";
    if (dyn) return "caller";
    if (route.pin) return destKeyForHarness(route.pin.harness);
    if (route.bundle) return "bundle";
    return route.harness ? destKeyForHarness(route.harness) : "other";
  }
  function destOfTerminal(id) {
    if (id === "caller" || id === "@caller") return "caller";
    if (id === "@lead") return "lead";
    if (id && id.indexOf("b:") === 0) return "bundle";
    if (id && id.indexOf("h:") === 0) return destKeyForHarness(id.slice(2));
    return "other";
  }
  function primaryRoute(node) {
    if (nodeIsSingleSource(node)) return resolvedSingleRoute(node);
    const routes = (node && node.routes) || [];
    if (!routes.length) return null;
    if (node.size) {
      return routes.find(function (r) { return r.size === node.size; }) || routes[0];
    }
    const exc = {};
    ((node && node.edges) || []).forEach(function (e) {
      if (e.selector && e.selector !== "*") exc[e.selector] = true;
    });
    const base = routes.filter(function (r) { return !exc[r.size]; });
    const pool = base.length ? base : routes;
    return pool.find(function (r) { return r.size === "medium"; }) || pool[0];
  }
  function destOfNode(view, node, seen) {
    if (!node) return "caller";
    if (nodeIsSingleSource(node)) {
      const route = resolvedSingleRoute(node);
      return route ? destOfRoute(route) : "other";
    }
    const routes = node.routes || [];
    if (routes.length) {
      if (node.size) {
        const r = routes.find(function (x) { return x.size === node.size; }) || routes[0];
        return destOfRoute(r);
      }
      const exc = {};
      (node.edges || []).forEach(function (e) {
        if (e.selector && e.selector !== "*") exc[e.selector] = true;
      });
      const base = routes.filter(function (r) { return !exc[r.size]; });
      const pool = base.length ? base : routes;
      const counts = {};
      let best = "", bestN = -1;
      pool.forEach(function (r) {
        const d = destOfRoute(r);
        counts[d] = (counts[d] || 0) + 1;
        if (counts[d] > bestN) { best = d; bestN = counts[d]; }
      });
      if (best) return best;
    }
    const visited = seen || {};
    if (visited[node.name]) return "other";
    visited[node.name] = true;
    const star = (node.edges || []).find(function (e) { return e.selector === "*"; });
    return star ? destOfEdge(view, node, star, visited) : "caller";
  }
  function destOfEdge(view, node, edge, seen) {
    if (!edge || edge.dangling) return "other";
    if (edge.pin) return destKeyForHarness(edge.pin.harness);
    if (edge.selector && edge.selector !== "*" && node && node.routes && node.routes.length) {
      const r = node.routes.find(function (x) { return x.size === edge.selector; });
      if (r) return destOfRoute(r);
    }
    if (edge.selector === "*" && node && node.routes && node.routes.length) {
      return destOfNode(view, node, seen);
    }
    if (edge.kind === "@lead") return "lead";
    if (edge.kind === "@caller" || edge.kind === "caller") return "caller";
    if (edge.kind === "bundle") return "bundle";
    if (edge.kind === "harness") return destKeyForHarness(edge.to);
    if (edge.kind === "node") {
      const target = findNode(view, edge.to);
      if (target && target !== node) return destOfNode(view, target, seen);
    }
    return "other";
  }
  function isDynamicEdge(view, node, edge) {
    if (!edge || edge.dangling) return false;
    const d = destOfEdge(view, node, edge);
    return d === "caller" || d === "lead";
  }
  // edgeClass names how an edge is drawn: the caller fallthrough, a size
  // exception, a pointer to a bundle, the user's own pointer, or a default.
  function edgeClass(node, edge) {
    if (edge.kind === "caller") return "fall";
    if (edge.kind === "@caller" || edge.kind === "@lead") return "explicit-" + edge.kind.slice(1) + (edge.selector !== "*" ? " exc" : "");
    if (edge.selector !== "*") return "exc";
    if (edge.pin) return "user";
    if (edge.kind === "bundle") return "bundle";
    return node.overrides && Object.prototype.hasOwnProperty.call(node.overrides, edge.selector) ? "user" : "default";
  }

  // ---- tier ports and wire lanes: the v2 multiplex graph
  // Single-source built-ins resolve to one concrete target (one centered
  // output pin); multi-tier leaf roles and groups carry four centered tier
  // slots. Active output satellites show explicit tier overrides only; the
  // surrounding card margin is the wildcard "*" drag surface, and fallback
  // wires anchor at the card edge center instead of a visible star pin.
  // Multi-tier anchors top-to-bottom: S 25%, M 42%, L 58%, XL 75%.
  const PIN_ANCHOR = { small: 0.25, medium: 0.42, large: 0.58, xlarge: 0.75, single: 0.5 };
  function pinAnchor(tier) {
    return Object.prototype.hasOwnProperty.call(PIN_ANCHOR, tier) ? PIN_ANCHOR[tier] : 0.5;
  }
  function effectiveEdges(node) {
    if (!node) return [];
    if (nodeIsSingleSource(node)) {
      const star = (node.edges || []).find(function (e) { return e.selector === "*"; });
      return star ? [star] : [];
    }
    return node.edges || [];
  }
  function nodePortSpec(view, node) {
    if (!node) return { input: 0, output: 0, singleIn: false, singleOut: false };
    if (nodeIsSingleSource(node)) return { input: 0, output: 1, singleIn: false, singleOut: true };
    if (node.kind === "role") return { input: 0, output: 4, singleIn: false, singleOut: false };
    return { input: 4, output: 4, singleIn: false, singleOut: false };
  }
  // Depth-0 terminals: harnesses, multi-slot bundles and the dynamic Caller /
  // @lead cards carry tier slots; a 1x1 single-model bundle has one centered pin.
  function terminalPortSpec(view, id) {
    if (!id) return { input: 4, single: false };
    if (id === "caller" || id === "@lead" || id.indexOf("h:") === 0) return { input: 4, single: false };
    if (id.indexOf("b:") === 0) {
      const bundle = findBundle(view, id.slice(2)) || findGlobalBundle(view, id.slice(2));
      return bundle && !bundle.slots ? { input: 1, single: true } : { input: 4, single: false };
    }
    return { input: 4, single: false };
  }
  function ownerPortSpec(view, owner) {
    if (!owner) return { singleIn: false, singleOut: false };
    if (owner.indexOf("n:") === 0) {
      const p = nodePortSpec(view, findNode(view, owner.slice(2)));
      return { singleIn: p.singleIn, singleOut: p.singleOut };
    }
    const t = terminalPortSpec(view, owner);
    return { singleIn: t.single, singleOut: false };
  }
  function edgeForTier(node, tier) {
    const edges = (node && node.edges) || [];
    return edges.find(function (e) { return e.selector === tier; }) || edges.find(function (e) { return e.selector === "*"; }) || null;
  }
  // edgeTargetSlot is the tier slot an edge lands on: a concrete pointer size
  // pins it, otherwise the requested source tier is preserved.
  function edgeTargetSlot(edge, sourceTier) {
    if (!edge) return "";
    if (edge.size && edge.size !== "*") return edge.size;
    return sourceTier && sourceTier !== "*" ? sourceTier : "*";
  }
  function laneId(nodeName, sourceTier, targetId) { return nodeName + ">" + targetId + ">" + sourceTier; }
  // sourcePinState lists the output pins a node shows at rest: one "single"
  // pin for a single-source role, and S/M/L/XL satellites only for explicit
  // tier selectors. Wildcard fallback routes use the outer card margin and
  // card-edge anchor, so they never add a visible "*" pin.
  function sourcePinState(view, node) {
    const out = {};
    if (!node) return out;
    if (nodeIsSingleSource(node)) { out.single = true; return out; }
    (node.edges || []).forEach(function (e) {
      if (SIZES.indexOf(e.selector) >= 0) out[e.selector] = true;
    });
    return out;
  }
  // targetPinState lists the input pins a 4-slot target shows at rest: one
  // satellite per concrete tier that any incoming lane targets. Wildcard
  // fallbacks land at the card-edge center, so they add no "*" pin.
  function targetPinState(view, targetId) {
    const out = {};
    if (!view || !targetId) return out;
    (view.nodes || []).forEach(function (node) {
      wirePlan(view, node).lanes.forEach(function (lane) {
        if (lane.targetId !== targetId) return;
        if (SIZES.indexOf(lane.targetTier) >= 0) out[lane.targetTier] = true;
      });
    });
    return out;
  }
  // wirePlan turns a node's edges into drawable lanes. Kinds:
  // - single: a single-source role's one concrete target (calm neutral curve)
  // - fallback: the unoverridden "* -> target.*" route (one calm center curve)
  // - fixed: "* -> target.<slot>" converging every tier on a target slot (vivid)
  // - exception: explicit "<tier> -> target[.<slot>]" override (vivid, source
  //   tier hue, crossing to the destination slot when the override pins one)
  function wirePlan(view, node) {
    const single = nodeIsSingleSource(node);
    const edges = (node || {}).edges || [];
    const lanes = [];
    function addLane(tier, edge, kind, neutral) {
      const targetId = edgeTargetId(edge);
      const targetTier = edgeTargetSlot(edge, tier);
      const colorTier = kind === "single" ? tier : kind === "fixed" ? targetTier : kind === "fallback" ? "*" : tier;
      lanes.push({
        id: laneId(node.name, tier, targetId),
        sourceId: "n:" + node.name,
        sourceTier: tier, sourcePin: single ? "single" : tier,
        targetId: targetId, targetTier: targetTier, targetPin: targetTier,
        edge: edge, key: edgeKey(node, edge),
        kind: kind,
        passThrough: kind === "single" || kind === "fallback",
        exception: kind === "fixed" || kind === "exception",
        neutral: neutral, single: single,
        dynamic: isDynamicEdge(view, node, edge),
        dest: destOfEdge(view, node, edge), dangling: !!edge.dangling,
        colorTier: colorTier, tier: colorTier
      });
    }
    if (single) {
      const edge = effectiveEdges(node)[0];
      if (edge) addLane(singleSourceTier(node), edge, "single", true);
      return { lanes: lanes, groups: [] };
    }
    const star = edges.find(function (e) { return e.selector === "*"; });
    if (star) {
      const fixed = !!(star.size && star.size !== "*");
      addLane("*", star, fixed ? "fixed" : "fallback", !fixed);
    }
    SIZES.forEach(function (tier) {
      const edge = edges.find(function (e) { return e.selector === tier; });
      if (edge) addLane(tier, edge, "exception", false);
    });
    return { lanes: lanes, groups: [] };
  }


  const {
    nodeTargetCheck, evalDrop, destFamilies, layout, termId, routesFor, litFor, usage, bindText
  } = window.WsTierModelReach.create({
    MAX_HOPS, PALETTE, bundleDisabledHarness, bundleTarget, decode, destKeyForHarness,
    destOfEdge, destOfNode, destOfRoute, destOfTerminal, dynamicKind, edgeKey, edgeTargetId,
    effectiveEdges, findBundle, findGlobalBundle, findNode, harnessDisabled, harnessTarget,
    nodeIsSingleSource, ownerPortSpec, refFrom, resolvedSingleRoute, tr, visibleBundles, wirePlan
  });

  window.WsTierModel = {
    SIZES: SIZES, SHORT: SHORT, MAX_HOPS: MAX_HOPS, PALETTE: PALETTE, BUILTIN_HARNESSES: BUILTIN_HARNESSES,
    resolvedSingleRoute: resolvedSingleRoute, RESERVED_TIERS: RESERVED_TIERS, SLUG: SLUG,
    annotate: annotate, visibleBundles: visibleBundles, clone: clone, same: same, sh: sh, decode: decode, encode: encode,
    emptyRouting: emptyRouting, norm: norm, diffCount: diffCount, setPtr: setPtr, clearSel: clearSel, normalize: normalize,
    findNode: findNode, findBundle: findBundle, findGlobalBundle: findGlobalBundle, bundleTarget: bundleTarget, refFrom: refFrom, refSel: refSel, refsText: refsText,
    edgeTargetId: edgeTargetId, edgeKey: edgeKey, edgeClass: edgeClass,
    dynamicKind: dynamicKind, isDynamicRoute: isDynamicRoute, destKeyForHarness: destKeyForHarness, destOfRoute: destOfRoute,
    destOfTerminal: destOfTerminal, primaryRoute: primaryRoute, destOfNode: destOfNode, destOfEdge: destOfEdge, isDynamicEdge: isDynamicEdge,
    destFamilies: destFamilies,
    nodeTargetCheck: nodeTargetCheck, evalDrop: evalDrop, layout: layout,
    nodeIsSingleSource: nodeIsSingleSource, nodePortSpec: nodePortSpec, terminalPortSpec: terminalPortSpec,
    ownerPortSpec: ownerPortSpec, edgeForTier: edgeForTier, edgeTargetSlot: edgeTargetSlot,
    singleSourceTier: singleSourceTier, laneId: laneId, wirePlan: wirePlan,
    pinAnchor: pinAnchor, sourcePinState: sourcePinState, targetPinState: targetPinState,
    harnessTarget: harnessTarget, harnessDisabled: harnessDisabled, bundleDisabledHarness: bundleDisabledHarness, routeDisabledHarness: routeDisabledHarness,
    routesFor: routesFor, litFor: litFor, usage: usage, termId: termId, bindText: bindText
  };
})();
