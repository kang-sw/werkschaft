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
  const RESERVED_TIERS = ["small", "light", "haiku", "medium", "core", "sonnet", "large", "deep", "opus", "xlarge"];
  const SLUG = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;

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
    if (edge.kind === "@caller" || edge.kind === "@lead") return edge.kind;
    if (edge.dangling) return "missing:" + edge.to;
    if (edge.kind === "node") return "n:" + edge.to;
    if (edge.kind === "harness") return "h:" + edge.to;
    return edge.kind === "bundle" ? "b:" + edge.to : "caller";
  }
  // edgeClass names how an edge is drawn: the caller fallthrough, a size
  // exception, a pointer to a bundle, the user's own pointer, or a default.
  function edgeClass(node, edge) {
    if (edge.kind === "caller") return "fall";
    if (edge.kind === "@caller" || edge.kind === "@lead") return "explicit-" + edge.kind.slice(1) + (edge.selector !== "*" ? " exc" : "");
    if (edge.selector !== "*") return "exc";
    if (edge.kind === "bundle") return "bundle";
    return node.overrides && Object.prototype.hasOwnProperty.call(node.overrides, edge.selector) ? "user" : "default";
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
  // node:<name>, harness:<h>:<size|*>, bundle:<name>, caller (clear),
  // and @caller / @lead (explicit). A source may carry a size selector.
  function evalDrop(view, src, zone, callerHarness) {
    const p = zone.split(":"), kind = p[0];
    let pointer = "", text = "";
    if (kind === "@caller" || kind === "@lead") pointer = kind + "." + (p[1] || "*");
    else if (kind === "node") pointer = p[1] + ":*";
    else if (kind === "harness") pointer = p[1] + "." + p[2];
    else if (kind === "bundle") {
      const bundle = findBundle(view, p[1]);
      pointer = p[2] ? p[1] + ":" + p[2] : bundle ? bundleTarget(bundle) : p[1];
    }
    if (kind === "caller") text = tr("js.settings.tier_routing.drop.caller", callerHarness + ".*");
    else if (kind === "harness") text = tr(p[2] === "*" ? "js.settings.tier_routing.drop.keep_size" : "js.settings.tier_routing.drop.pin_size", pointer);
    else if (kind === "node") {
      const to = findNode(view, p[1]);
      const toCaller = to && (to.edges || []).some(function (e) { return e.selector === "*" && e.kind === "caller"; });
      text = toCaller ? tr("js.settings.tier_routing.drop.node_caller", pointer, callerHarness + ".*") : pointer;
    } else text = pointer;
    if (src.type === "bare") {
      if (kind === "node") return { ok: false, reason: tr("js.settings.tier_routing.drop.bare_node"), ptr: pointer, text: text };
      return { ok: true, ptr: pointer, text: text };
    }
    if (kind === "node") return Object.assign({ ptr: pointer, text: text }, nodeTargetCheck(view, src.name, p[1], src.selector || "*"));
    if (kind === "caller") {
      // Clearing restores packaged defaults; override those explicitly.
      const from = findNode(view, src.name);
      if (from && from.kind !== "user" && from.defaults && from.defaults[src.selector || "*"]) {
        pointer = "@caller.*";
        text = pointer;
      }
    }
    return { ok: true, ptr: pointer, text: text };
  }

  // ---- layout: columns by depth (deepest left), terminals on the right
  function terminalIds(view) {
    const ids = ["caller", "@caller", "@lead"], used = {};
    view.nodes.forEach(function (n) { n.edges.forEach(function (e) { if (e.kind === "harness") used[e.to] = true; }); });
    (view.bare || []).forEach(function (b) { const d = decode(b.effective); if (d.kind === "harness") used[d.name] = true; });
    const extra = Object.keys(used).filter(function (h) { return used[h] && PALETTE.indexOf(h) < 0; });
    PALETTE.concat(view.harnesses.filter(function (h) { return extra.indexOf(h) >= 0; }), extra.filter(function (h) { return view.harnesses.indexOf(h) < 0; }))
      .filter(function (h, i, all) { return all.indexOf(h) === i; })
      .forEach(function (h) { ids.push("h:" + h); });
    view.bundles.forEach(function (b) { ids.push("b:" + b.name); });
    return ids;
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
    if (route.bundle) return "b:" + route.bundle;
    const dynamic = (route.hops || []).find(function (hop) { return hop.via === "@caller" || hop.via === "@lead"; });
    return dynamic ? dynamic.via : route.caller_fallthrough ? "caller" : "h:" + route.harness;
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
    const node = findNode(view, focus.name);
    if (!node) return [];
    return node.size ? node.routes.filter(function (r) { return r.size === node.size; }) : node.routes;
  }
  // litFor lists the card ids and wire keys on the focused routes' paths.
  function litFor(view, focus) {
    const lit = { ids: {}, keys: {} };
    if (!focus) return lit;
    const seed = focus.type === "node" ? "n:" + focus.name
      : focus.type === "bundle" ? "b:" + focus.name
      : focus.type === "terminal" ? focus.id : null;
    if (seed) {
      const outgoing = new Map(), incoming = new Map();
      view.nodes.forEach(function (node) {
        node.edges.forEach(function (edge) {
          const from = "n:" + node.name, to = edgeTargetId(edge);
          const link = { from: from, to: to, key: node.name + ">" + to };
          if (!outgoing.has(from)) outgoing.set(from, []);
          if (!incoming.has(to)) incoming.set(to, []);
          outgoing.get(from).push(link);
          incoming.get(to).push(link);
        });
      });
      // Separate walks avoid highlighting siblings sharing a terminal.
      function walk(index, next) {
        const visited = new Set(), pending = [seed];
        while (pending.length) {
          const id = pending.pop();
          if (visited.has(id)) continue;
          visited.add(id);
          lit.ids[id] = true;
          (index.get(id) || []).forEach(function (link) {
            lit.keys[link.key] = true;
            pending.push(link[next]);
          });
        }
      }
      walk(outgoing, "to");
      walk(incoming, "from");
    }
    routesFor(view, focus).forEach(function (route) {
      if (route.bareSize) lit.ids["bare:" + route.bareSize] = true;
      (route.hops || []).forEach(function (hop) {
        const from = decode(hop.from), key = from.kind === "node" ? from.name : "";
        if (hop.via === "fallthrough") {
          lit.ids["bare:" + hop.to] = true;
          if (key) lit.keys[key + ">caller"] = true;
        } else if (hop.via === "caller" || hop.via === "caller_sink") {
          lit.ids.caller = true;
        } else if (hop.via === "@caller" || hop.via === "@lead") {
          lit.ids[hop.via] = true;
          if (key) { lit.keys[key + ">" + hop.via] = true; lit.ids["n:" + key] = true; }
          else lit.ids["bare:" + hop.from] = true;
        } else if (key) {
          const size = String(hop.from).slice(key.length + 1), source = findNode(view, key);
          const hopEdge = source && (source.edges.find(function (e) { return e.selector === size; }) || source.edges.find(function (e) { return e.selector === "*"; }));
          const to = decode(hop.to, view, hopEdge), id = to.kind === "node" ? "n:" + to.name : to.kind === "harness" ? "h:" + to.name : "b:" + to.name;
          lit.keys[key + ">" + id] = true;
          lit.ids["n:" + key] = true;
          lit.ids[id] = true;
        } else if (hop.via !== "alias") {
          lit.ids["bare:" + hop.from] = true;
        }
      });
      if (route.harness || route.bundle) lit.ids[termId(route)] = true;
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
    view.nodes.forEach(function (n) {
      n.edges.forEach(function (e) {
        if (e.kind === "caller") u.caller++;
        else if (e.kind === "@caller" || e.kind === "@lead") u[e.kind]++;
        else if (e.kind === "harness") addH(e.to, e.size === "*" ? "*" : e.size);
        else if (e.kind === "bundle") u.bundle[e.to] = (u.bundle[e.to] || 0) + 1;
      });
    });
    (view.bare || []).forEach(function (b) {
      const d = decode(b.pointer, view);
      if (d.kind === "caller" || d.kind === "lead") u["@" + d.kind]++;
      else if (d.kind === "harness") addH(d.name, d.size === "*" ? "*" : d.size);
      else if (d.kind === "bundle") u.bundle[d.name] = (u.bundle[d.name] || 0) + 1;
    });
    return u;
  }
  function bindText(route) {
    return route && route.model ? [route.model, route.effort].filter(Boolean).join(" / ") : "";
  }

  window.WsTierModel = {
    SIZES: SIZES, SHORT: SHORT, MAX_HOPS: MAX_HOPS, PALETTE: PALETTE, RESERVED_TIERS: RESERVED_TIERS, SLUG: SLUG,
    clone: clone, same: same, sh: sh, decode: decode, encode: encode,
    emptyRouting: emptyRouting, norm: norm, diffCount: diffCount, setPtr: setPtr, clearSel: clearSel, normalize: normalize,
    findNode: findNode, findBundle: findBundle, findGlobalBundle: findGlobalBundle, bundleTarget: bundleTarget, refFrom: refFrom, refSel: refSel, refsText: refsText,
    edgeTargetId: edgeTargetId, edgeClass: edgeClass,
    nodeTargetCheck: nodeTargetCheck, evalDrop: evalDrop, layout: layout,
    routesFor: routesFor, litFor: litFor, usage: usage, termId: termId, bindText: bindText
  };
})();
