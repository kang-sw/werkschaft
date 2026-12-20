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
  // Single-source dedicated roles ("단일 소스 역할"): each resolves to ONE
  // concrete target, never a per-size fan-out. The inspector hides the size
  // exception switch for them and the graph shows a single resolved model.
  // decision is not served by the daemon yet: it is synthesized below as a
  // read-only preview node so its eventual shape is visible without ever
  // being written into a saved routing value.
  const SINGLE_SOURCE_ROLES = {
    "decision": { ko: "판단기", en: "Decision", subKo: "프리라우터 · 알람 · 동적 분류기", subEn: "Pre-router · alarms · dynamic classifier", preview: true },
    "compaction-summary": { ko: "압축 요약기", en: "Compaction summarizer" },
    "worker-supervisor-triage": { ko: "감독관 1단계", en: "Stage 1 supervisor" },
    "worker-supervisor-alert": { ko: "감독관 2단계", en: "Stage 2 supervisor" },
    "whiteboard-executor": { ko: "화이트보드 사이드카", en: "Whiteboard sidecar" },
    "whiteboard-explore": { ko: "화이트보드 탐색", en: "Whiteboard explore" }
  };
  // Per-harness lightweight (small) builtin default models used only to
  // illustrate the decision preview's resolved target.
  const DECISION_SMALL_MODEL = { claude: "haiku", codex: "luna", agy: "hydrogen", werk: "", "pi-rpc": "" };
  function isSingleSourceRole(name) { return !!SINGLE_SOURCE_ROLES[name]; }
  function localeIsKo() {
    try { return String((typeof document !== "undefined" && document.documentElement.lang) || "").toLowerCase().indexOf("ko") === 0; }
    catch (_) { return false; }
  }
  function singleSourceLabel(name) { const r = SINGLE_SOURCE_ROLES[name]; return r ? (localeIsKo() ? r.ko : r.en) : String(name || ""); }
  function singleSourceSub(name) { const r = SINGLE_SOURCE_ROLES[name]; return r ? (localeIsKo() ? r.subKo : r.subEn) || "" : ""; }
  function decisionDefaultHarness(view) {
    return BUILTIN_HARNESSES.find(function (h) { return !harnessDisabled(view, h); }) || BUILTIN_HARNESSES[0];
  }
  function decisionPreviewNode(view) {
    const harness = decisionDefaultHarness(view);
    const pointer = harness + ".small";
    const model = DECISION_SMALL_MODEL[harness] || "";
    return {
      name: "decision", kind: "role", size: "small", depth: 2, preview: true,
      pointers: { "*": pointer }, defaults: { "*": pointer }, overrides: {},
      edges: [{ selector: "*", kind: "harness", to: harness, size: "small", target: pointer }],
      routes: [{ size: "small", harness: harness, resolved: "small", model: model, effort: "low", pointer: pointer }],
      inbound: []
    };
  }
  // withDecisionPreview inserts the synthesized decision node when the daemon
  // does not return one yet. It never touches the stored routing value, and
  // the preview flag keeps its inspector read-only so a save stays safe.
  function withDecisionPreview(view) {
    if (!view || !Array.isArray(view.nodes)) return view;
    if (view.nodes.some(function (n) { return n.name === "decision"; })) return view;
    view.nodes.push(decisionPreviewNode(view));
    return view;
  }
  function resolvedSingleRoute(node) {
    const routes = (node && node.routes) || [];
    if (!routes.length) return null;
    if (node.size) return routes.find(function (r) { return r.size === node.size; }) || routes[0];
    return routes.find(function (r) { return r.size === "medium"; }) || routes[0];
  }
  const RESERVED_TIERS = ["small", "light", "haiku", "medium", "core", "sonnet", "large", "deep", "opus", "xlarge"];
  const SLUG = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
  const KNOWN_DESTS = { caller: true, lead: true, codex: true, claude: true, agy: true, "pi-rpc": true, pi: true, werk: true, bundle: true };

  function annotate(view) {
    const annotated = window.WsTierPins ? window.WsTierPins.annotateView(view) : view;
    return withDecisionPreview(annotated);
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
      Object.keys(own).forEach(function (sel) { if (own[sel] === (node.defaults[sel] || "")) delete own[sel]; });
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
  function nodeIsSingleSource(node) { return !!node && node.kind === "role" && isSingleSourceRole(node.name); }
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
  function singleSourceTier(node) {
    const route = resolvedSingleRoute(node);
    if (route && route.size && SIZES.indexOf(route.size) >= 0) return route.size;
    if (node && node.size && SIZES.indexOf(node.size) >= 0) return node.size;
    return "small";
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
      const edge = edges.find(function (e) { return e.selector === "*"; }) || edges[0];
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

  // ---- drag validity, from the described edges
  function reachPath(view, from, to) {
    const prev = {}, queue = [from];
    prev[from] = null;
    while (queue.length) {
      const cur = queue.shift();
      if (cur === to) {
        const path = [];
        for (let x = cur; x; x = prev[x]) path.unshift(x);
        return path;
      }
      const node = findNode(view, cur);
      ((node && node.edges) || []).forEach(function (e) {
        if (e.kind === "node" && !(e.to in prev)) { prev[e.to] = cur; queue.push(e.to); }
      });
    }
    return null;
  }
  function ancestorDepth(view, name, memo) {
    memo = memo || {};
    if (name in memo) return memo[name];
    memo[name] = 0;
    let depth = 0;
    const node = findNode(view, name);
    ((node && node.inbound) || []).forEach(function (ref) { depth = Math.max(depth, 1 + ancestorDepth(view, refFrom(ref), memo)); });
    memo[name] = depth;
    return depth;
  }
  // nodeTargetCheck says whether node src's selector pointer may target node
  // target: not itself, no cycle, and the longest chain through it within the
  // hop limit.
  function nodeTargetCheck(view, src, target, selector) {
    if (src === target) return { ok: false, reason: tr("js.settings.tier_routing.drop.self") };
    const path = reachPath(view, target, src);
    if (path) return { ok: false, reason: tr("js.settings.tier_routing.drop.cycle", [src].concat(path).join(" → ")) };
    const from = findNode(view, src), to = findNode(view, target);
    if (!from || !to) return { ok: true };
    let other = 1;
    from.edges.forEach(function (e) {
      if (e.selector !== (selector || "*") && e.kind === "node") {
        const peer = findNode(view, e.to);
        other = Math.max(other, 1 + (peer ? peer.depth : 0));
      }
    });
    const total = ancestorDepth(view, src) + Math.max(1 + to.depth, other);
    const max = view.max_hops || MAX_HOPS;
    if (total > max) return { ok: false, reason: tr("js.settings.tier_routing.drop.depth", total, max) };
    return { ok: true };
  }
  // evalDrop is what dropping a dragged source (a node, or a bare size of the
  // project) on a zone would store, and whether it is allowed. Zones are
  // node:<name>[:<size>], harness:<h>:<size|*>, bundle:<name>[:<size>], caller
  // (unified caller card), and @caller / @lead (explicit). The bare card zones
  // (no size suffix) are the outer card margins and mean wildcard "*". A
  // source may carry a size selector.
  function evalDrop(view, src, zone) {
    const p = zone.split(":"), kind = p[0];
    const callerSlot = kind === "caller" ? (p[1] || "") : "";
    let pointer = "", text = "";
    if (kind === "@caller" || kind === "@lead") pointer = kind + "." + (p[1] || "*");
    else if (kind === "node") pointer = p[1] + ":" + (p[2] || "*");
    else if (kind === "harness") pointer = p[1] + "." + (p[2] || "*");
    else if (kind === "bundle") {
      const bundle = findBundle(view, p[1]);
      pointer = p[2] ? p[1] + ":" + p[2] : bundle ? bundleTarget(bundle) : p[1];
    } else if (kind === "caller" && callerSlot) pointer = "@caller." + callerSlot;
    if (kind === "caller") text = callerSlot ? pointer : tr("js.settings.tier_routing.drop.caller");
    else if (kind === "harness") text = tr((p[2] || "*") === "*" ? "js.settings.tier_routing.drop.keep_size" : "js.settings.tier_routing.drop.pin_size", pointer);
    else if (kind === "node") {
      const to = findNode(view, p[1]);
      const toCaller = to && (to.edges || []).some(function (e) { return e.selector === "*" && (e.kind === "caller" || e.kind === "@caller"); });
      text = toCaller ? tr("js.settings.tier_routing.drop.node_caller", pointer) : pointer;
    } else text = pointer;
    if (kind === "harness" && harnessDisabled(view, p[1])) {
      const target = harnessTarget(p[1]) || p[1];
      return { ok: false, reason: tr("js.settings.tier_routing.drop.disabled", target), ptr: pointer, text: text };
    }
    if (kind === "bundle") {
      const sourceSize = src.type === "bare" ? src.size : (src.selector && src.selector !== "*" ? src.selector : "");
      const size = p[2] && p[2] !== "*" ? p[2] : "";
      const disabledHarness = bundleDisabledHarness(view, p[1], size, sourceSize);
      if (disabledHarness) {
        const target = harnessTarget(disabledHarness) || disabledHarness;
        return { ok: false, reason: tr("js.settings.tier_routing.drop.disabled", target), ptr: pointer, text: text };
      }
    }
    if (src.type === "bare") {
      if (kind === "node") return { ok: false, reason: tr("js.settings.tier_routing.drop.bare_node"), ptr: pointer, text: text };
      return { ok: true, ptr: pointer, text: text };
    }
    if (kind === "node") return Object.assign({ ptr: pointer, text: text }, nodeTargetCheck(view, src.name, p[1], src.selector || "*"));
    if (kind === "caller" && !callerSlot) {
      // Size-exception drags onto unified Caller always store explicit @caller.*
      // (clearing an exception would inherit * instead of routing to Caller).
      // Primary * drags clear unless a built-in has a packaged * default.
      const sel = src.selector || "*";
      const from = findNode(view, src.name);
      if (sel !== "*" || (from && from.kind !== "user" && from.defaults && from.defaults[sel])) {
        pointer = "@caller." + (p[1] || "*");
        text = pointer;
      }
    }
    return { ok: true, ptr: pointer, text: text };
  }

  // ---- layout: columns by depth (deepest left), terminals on the right
  function terminalIds(view) {
    const ids = ["caller", "@lead"], used = {};
    (view.nodes || []).forEach(function (n) { (n.edges || []).forEach(function (e) { if (e.pin) used[e.pin.harness] = true; else if (e.kind === "harness") used[e.to] = true; }); });
    (view.bare || []).forEach(function (b) { const d = decode(b.effective); if (b.pin) used[b.pin.harness] = true; else if (d.kind === "harness") used[d.name] = true; });
    const harnesses = (view.harnesses || []).filter(function (h) { return !harnessDisabled(view, h); });
    const selectable = PALETTE.filter(function (h) { return !harnessDisabled(view, h); });
    const extra = Object.keys(used).filter(function (h) { return used[h] && selectable.indexOf(h) < 0; });
    selectable.concat(harnesses.filter(function (h) { return extra.indexOf(h) >= 0; }), extra.filter(function (h) { return harnesses.indexOf(h) < 0; }))
      .filter(function (h, i, all) { return all.indexOf(h) === i; })
      .forEach(function (h) { ids.push("h:" + h); });
    visibleBundles(view.bundles).forEach(function (b) { ids.push("b:" + b.name); });
    return ids;
  }
  function destFamilies(view) {
    if (!view) return [];
    const counts = {}, used = {};
    (view.nodes || []).forEach(function (n) {
      if (n.preview) return; // synthesized previews never count as destinations
      const d = destOfNode(view, n);
      counts[d] = (counts[d] || 0) + 1;
      used[d] = true;
      (n.edges || []).forEach(function (e) {
        const ed = destOfEdge(view, n, e);
        if (ed) used[ed] = true;
      });
    });
    (view.bare || []).forEach(function (b) {
      if (b.route) used[destOfRoute(b.route)] = true;
    });
    const out = [
      { key: "caller", dynamic: true, count: counts.caller || 0 },
      { key: "lead", dynamic: true, count: counts.lead || 0 }
    ];
    const seen = { caller: true, lead: true };
    terminalIds(view).forEach(function (tid) {
      if (tid.indexOf("h:") !== 0) return;
      const h = tid.slice(2), k = destKeyForHarness(h);
      if (seen[k]) return;
      if ((counts[k] || 0) > 0 || used[k]) {
        seen[k] = true;
        out.push({ key: k, harness: h, dynamic: false, count: counts[k] || 0 });
      }
    });
    if ((visibleBundles(view.bundles).length || counts.bundle || used.bundle) && !seen.bundle) {
      seen.bundle = true;
      out.push({ key: "bundle", dynamic: false, count: counts.bundle || 0 });
    }
    if ((counts.other || used.other) && !seen.other) {
      out.push({ key: "other", dynamic: false, count: counts.other || 0 });
    }
    return out;
  }
  function layout(view) {
    const terms = terminalIds(view), pos = {}, idx = {}, cols = [];
    terms.forEach(function (id, i) { pos[id] = (i + 0.5) / terms.length; });
    const max = view.nodes.reduce(function (m, n) { return Math.max(m, n.depth); }, 1);
    view.nodes.forEach(function (n, i) { idx[n.name] = i; });
    for (let d = 1; d <= max; d++) {
      const list = view.nodes.filter(function (n) { return n.depth === d; }), score = {};
      list.forEach(function (n) {
        const ys = n.edges.map(function (e) { return pos[edgeTargetId(e)]; }).filter(function (y) { return y !== undefined; });
        score[n.name] = ys.length ? ys.reduce(function (a, b) { return a + b; }, 0) / ys.length : 0.5;
      });
      list.sort(function (a, b) {
        const ka = a.kind === "role" ? 1 : 0, kb = b.kind === "role" ? 1 : 0;
        return (Math.round(score[a.name] * 1000) - Math.round(score[b.name] * 1000)) || (ka - kb) || (idx[a.name] - idx[b.name]);
      });
      list.forEach(function (n, i) { pos["n:" + n.name] = (i + 0.5) / list.length; });
      cols[d] = list;
    }
    return { max: max, cols: cols, terms: terms };
  }

  // ---- traces: the routes a hovered node or bare row follows
  function termId(route) {
    if (!route) return "";
    const dyn = dynamicKind(route);
    if (dyn === "@lead") return "@lead";
    if (dyn) return "caller";
    if (route.pin) return "h:" + route.pin.harness;
    if (route.bundle) return "b:" + route.bundle;
    return route.harness ? "h:" + route.harness : "";
  }
  function routesFor(view, focus) {
    if (!focus || !view) return [];
    if (focus.type === "bare") {
      const row = (view.bare || []).find(function (b) { return b.size === focus.size; });
      return row ? [Object.assign({ bareSize: focus.size }, row.route)] : [];
    }
    if (focus.type === "bundle") {
      const bundle = focus.legacy ? findBundle(view, focus.name) : findGlobalBundle(view, focus.name);
      return bundle?.routes || (bundle?.route ? [bundle.route] : []);
    }
    if (focus.type !== "node") return [];
    const node = findNode(view, focus.name);
    if (!node) return [];
    return node.size ? node.routes.filter(function (r) { return r.size === node.size; }) : node.routes;
  }
  // litFor lists the card ids and wire keys on the focused routes' paths.
  function litFor(view, focus) {
    const lit = { ids: {}, keys: {}, lanes: {} };
    if (!focus || !view) return lit;
    if (focus.type === "pin") {
      const owner = focus.owner || "", spec = ownerPortSpec(view, owner);
      lit.ids[owner] = true;
      (view.nodes || []).forEach(function (node) {
        wirePlan(view, node).lanes.forEach(function (lane) {
          let hit = false;
          if (focus.io === "out") {
            hit = lane.sourceId === owner && (spec.singleOut || focus.tier === "single" ? lane.single : lane.sourceTier === focus.tier);
          } else if (lane.targetId === owner) {
            hit = spec.singleIn || focus.tier === "single" ? true : lane.targetTier === focus.tier;
          }
          if (!hit) return;
          lit.lanes[lane.id] = true;
          lit.ids[lane.sourceId] = true;
          lit.ids[lane.targetId] = true;
        });
      });
      return lit;
    }
    const outgoing = new Map(), incoming = new Map(), allLinks = [];
    (view.nodes || []).forEach(function (node) {
      (node.edges || []).forEach(function (edge) {
        const from = "n:" + node.name, to = edgeTargetId(edge);
        const link = { from: from, to: to, key: edgeKey(node, edge), node: node, edge: edge };
        allLinks.push(link);
        if (!outgoing.has(from)) outgoing.set(from, []);
        if (!incoming.has(to)) incoming.set(to, []);
        outgoing.get(from).push(link);
        incoming.get(to).push(link);
      });
    });
    // Separate walks avoid highlighting siblings sharing a terminal.
    function walk(seeds, index, next, filter) {
      const visited = new Set(), pending = seeds.slice();
      while (pending.length) {
        const id = pending.pop();
        if (visited.has(id)) continue;
        visited.add(id);
        lit.ids[id] = true;
        (index.get(id) || []).forEach(function (link) {
          if (filter && !filter(id, link)) return;
          lit.keys[link.key] = true;
          lit.ids[link[next]] = true;
          pending.push(link[next]);
        });
      }
    }
    function addRoute(route) {
      if (route.bareSize) lit.ids["bare:" + route.bareSize] = true;
      (route.hops || []).forEach(function (hop) {
        const from = decode(hop.from), key = from.kind === "node" ? from.name : "";
        const source = key ? findNode(view, key) : null;
        const size = key ? String(hop.from).slice(key.length + 1) : "";
        const hopEdge = source && (source.edges.find(function (e) { return e.selector === size; }) || source.edges.find(function (e) { return e.selector === "*"; }));
        const sel = hopEdge ? hopEdge.selector : "*";
        if (hop.via === "fallthrough") {
          lit.ids["bare:" + hop.to] = true;
          if (key) { lit.keys[key + ">caller>" + sel] = true; lit.ids["n:" + key] = true; }
        } else if (hop.via === "caller" || hop.via === "caller_sink") {
          lit.ids.caller = true;
        } else if (hop.via === "@caller" || hop.via === "@lead") {
          const tid = hop.via === "@caller" ? "caller" : "@lead";
          lit.ids[tid] = true;
          if (key) { lit.keys[key + ">" + tid + ">" + sel] = true; lit.ids["n:" + key] = true; }
          else lit.ids["bare:" + hop.from] = true;
        } else if (key) {
          const to = decode(hop.to, view, hopEdge), id = hopEdge?.pin ? "h:" + hopEdge.pin.harness : to.kind === "node" ? "n:" + to.name : to.kind === "harness" ? "h:" + to.name : "b:" + to.name;
          lit.keys[key + ">" + id + ">" + sel] = true;
          lit.ids["n:" + key] = true;
          lit.ids[id] = true;
        } else if (hop.via !== "alias") {
          lit.ids["bare:" + hop.from] = true;
        }
      });
      const tid = termId(route);
      if (tid) lit.ids[tid] = true;
    }
    if (focus.type === "node" || focus.type === "bundle" || focus.type === "terminal") {
      const seed = focus.type === "node" ? "n:" + focus.name
        : focus.type === "bundle" ? "b:" + focus.name : focus.id;
      walk([seed], outgoing, "to");
      walk([seed], incoming, "from");
      if (focus.type === "terminal") {
        (view.bare || []).forEach(function (b) {
          if (b.route && termId(b.route) === seed) lit.ids["bare:" + b.size] = true;
        });
      }
    } else if (focus.type === "edge") {
      const target = allLinks.find(function (l) { return l.key === focus.key; });
      if (target) {
        lit.ids[target.from] = true;
        lit.ids[target.to] = true;
        lit.keys[target.key] = true;
        walk([target.from], incoming, "from");
        walk([target.to], outgoing, "to");
      }
    } else if (focus.type === "dest") {
      const want = focus.dest;
      const matchEdge = function (_, link) { return destOfEdge(view, link.node, link.edge) === want; };
      terminalIds(view).forEach(function (tid) {
        if (destOfTerminal(tid) === want) lit.ids[tid] = true;
      });
      (view.nodes || []).forEach(function (node) {
        const rs = node.size ? (node.routes || []).filter(function (r) { return r.size === node.size; }) : (node.routes || []);
        if (rs.length) {
          rs.forEach(function (route) {
            if (destOfRoute(route) !== want) return;
            lit.ids["n:" + node.name] = true;
            addRoute(route);
          });
          return;
        }
        // Fallback for synthetic fixtures without pre-resolved per-size routes.
        (outgoing.get("n:" + node.name) || []).forEach(function (link) {
          if (destOfEdge(view, link.node, link.edge) !== want) return;
          lit.ids[link.from] = true;
          lit.ids[link.to] = true;
          lit.keys[link.key] = true;
          walk([link.from], incoming, "from", matchEdge);
          walk([link.to], outgoing, "to", matchEdge);
        });
      });
      (view.bare || []).forEach(function (b) {
        if (b.route && destOfRoute(b.route) === want) {
          lit.ids["bare:" + b.size] = true;
          addRoute(b.route);
        }
      });
    }
    routesFor(view, focus).forEach(function (route) {
      addRoute(route);
      if (focus.type === "node") lit.ids["n:" + focus.name] = true;
    });
    return lit;
  }
  // usage counts, per terminal, the pointers that end there.
  function usage(view) {
    const u = { caller: 0, "@caller": 0, "@lead": 0, harness: {}, bundle: {} };
    function addH(h, sel) {
      u.harness[h] = u.harness[h] || { total: 0 };
      u.harness[h][sel] = (u.harness[h][sel] || 0) + 1;
      u.harness[h].total++;
    }
    (view.nodes || []).forEach(function (n) {
      if (n.preview) return; // synthesized previews never count as usage
      (n.edges || []).forEach(function (e) {
        if (e.pin) addH(e.pin.harness, e.selector || "*");
        else if (e.kind === "caller") u.caller++;
        else if (e.kind === "@caller") { u.caller++; u["@caller"]++; }
        else if (e.kind === "@lead") u["@lead"]++;
        else if (e.kind === "harness") addH(e.to, e.size === "*" ? "*" : e.size);
        else if (e.kind === "bundle") u.bundle[e.to] = (u.bundle[e.to] || 0) + 1;
      });
    });
    (view.bare || []).forEach(function (b) {
      const d = decode(b.pointer, view);
      if (b.pin) addH(b.pin.harness, b.size || "*");
      else if (d.kind === "caller") { u.caller++; u["@caller"]++; }
      else if (d.kind === "lead") u["@lead"]++;
      else if (d.kind === "harness") addH(d.name, d.size === "*" ? "*" : d.size);
      else if (d.kind === "bundle") u.bundle[d.name] = (u.bundle[d.name] || 0) + 1;
    });
    return u;
  }
  function bindText(route) {
    return route && route.model ? [route.model, route.effort].filter(Boolean).join(" / ") : "";
  }

  window.WsTierModel = {
    SIZES: SIZES, SHORT: SHORT, MAX_HOPS: MAX_HOPS, PALETTE: PALETTE, BUILTIN_HARNESSES: BUILTIN_HARNESSES,
    SINGLE_SOURCE_ROLES: SINGLE_SOURCE_ROLES, isSingleSourceRole: isSingleSourceRole, singleSourceLabel: singleSourceLabel, singleSourceSub: singleSourceSub,
    withDecisionPreview: withDecisionPreview, decisionPreviewNode: decisionPreviewNode, resolvedSingleRoute: resolvedSingleRoute, RESERVED_TIERS: RESERVED_TIERS, SLUG: SLUG,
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
