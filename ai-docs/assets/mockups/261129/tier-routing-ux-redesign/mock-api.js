/* mock-api.js — in-memory stand-in for the daemon's tier-routing endpoints.
 *
 * Mirrors (shape only, not code) the contracts the production editor uses:
 *   GET  /api/config/tier-routing?scope=&harness=            -> getTierRouting
 *   POST /api/config/tier-routing/preview {scope,harness,value} -> previewTierRouting
 *   POST /api/config/set | /api/config/reset {scope,value,revision} -> setTierRouting
 * Every call resolves to {ok:true,json} or {ok:false,code,error}, after a
 * simulated latency. The graph "description" (nodes, edges, depth, per-size
 * routes, inbound refs, error) is computed here, so app.js never re-implements
 * resolution — it only draws what the "daemon" returns. The one thing app.js
 * computes itself is drop-validity during a drag (it must be synchronous), and
 * it does so from the described edges.
 *
 * Model facts mirrored from wsconfig/tier_routing.go:
 *  - a stored value is {nodes, bundles, bare}; project scope REPLACES the
 *    global value wholesale (packaged defaults still overlay both);
 *  - `bare` re-points bare sizes and is project-only;
 *  - pointers: "<node>:<size|*>", "<harness>.<size|*>", "<bundle>", "" (none);
 *  - max 8 hops, cycles refused, retired `pi` is never offered.
 */
(function () {
  "use strict";

  const SIZES = ["small", "medium", "large", "xlarge"];
  const SHORT = { small: "S", medium: "M", large: "L", xlarge: "XL" };
  const HARNESSES = ["claude", "codex", "agy", "werk", "pi-rpc"]; // retired "pi" omitted
  const MAX_HOPS = 8;

  // Packaged defaults: three groups (no pointer of their own -> caller) and the
  // playbook roles, each pointing at its group with its own requested size.
  const GROUPS = ["explore", "implement", "review"];
  const ROLES = [
    { name: "playbook-explore", parent: "explore", size: "small" },
    { name: "reference-discovery", parent: "explore", size: "small" },
    { name: "ticket-batch-selector", parent: "explore", size: "small" },
    { name: "ticket-classifier", parent: "explore", size: "small" },
    { name: "ticket-selector", parent: "explore", size: "small" },
    { name: "ticket-fact-populator", parent: "explore", size: "medium" },
    { name: "implementer", parent: "implement", size: "medium" },
    { name: "ticket-worker", parent: "implement", size: "medium" },
    { name: "delegate-implementer", parent: "implement", size: "large" },
    { name: "mockup-writer", parent: "implement", size: "large" },
    { name: "code-review-lite", parent: "review", size: "small" },
    { name: "ticket-reviewer", parent: "review", size: "medium" },
    { name: "code-reviewer", parent: "review", size: "large" },
    { name: "ticket-reviewer-design", parent: "review", size: "large" }
  ];

  // Fixture bindings (what a terminal slot launches). Illustrative only.
  const BINDINGS = {
    claude: { small: ["haiku-4.5", "medium"], medium: ["sonnet-5.5", "medium"], large: ["opus-5.5", "high"], xlarge: ["opus-5.5", "xhigh"] },
    codex: { small: ["gpt-5.6-luna", "high"], medium: ["gpt-5.6", "medium"], large: ["gpt-5.6", "high"], xlarge: ["gpt-5.6", "xhigh"] },
    agy: { small: ["gemini-3.5-flash", ""], medium: ["gemini-3.5-pro", ""], large: ["gemini-3.5-pro", "high"], xlarge: ["gemini-3.5-ultra", "high"] },
    werk: { small: ["openrouter/qwen3-coder", ""], medium: ["openrouter/glm-5", ""], large: ["openrouter/kimi-k3", "high"], xlarge: ["openrouter/kimi-k3", "xhigh"] },
    "pi-rpc": { small: ["pi/default-s", ""], medium: ["pi/default-m", ""], large: ["pi/default-l", ""], xlarge: ["pi/default-xl", ""] }
  };

  // ---- seed: the real devenv state -------------------------------------
  const seed = {
    global: {
      revision: "g-14",
      routing: { nodes: { explore: { "*": "claude.*" }, review: { "*": "claude.*" } } }
    },
    project: {
      revision: "p-3",
      routing: {
        nodes: {
          explore: { "*": "codex.*" },
          implement: { large: "claude.large" },
          review: { "*": "claude.*" },
          ui: { "*": "mockup-opus" },
          "mockup-writer": { "*": "ui:*" }
        },
        bundles: { "mockup-opus": { harness: "claude", model: "opus-5.5", effort: "high" } },
        bare: { small: "codex.small", large: "claude.large", xlarge: "claude.xlarge" }
      }
    }
  };
  const db = { global: clone(seed.global), project: clone(seed.project) };

  const sim = { latency: 70, failNextSave: false, staleNextSave: false };

  function clone(v) { return v === undefined ? undefined : JSON.parse(JSON.stringify(v)); }
  function wait(ms) { return new Promise(function (r) { setTimeout(r, ms); }); }
  async function reply(fn) {
    await wait(sim.latency);
    try { return { ok: true, json: fn() }; } catch (e) {
      return { ok: false, code: e.code || "config_error", error: e.message || "" };
    }
  }
  function fail(code, message) { const e = new Error(message); e.code = code; throw e; }

  // ---- pointer codec ----------------------------------------------------
  function decode(p) {
    if (!p) return { kind: "none", name: "", size: "*" };
    let i = p.indexOf(":");
    if (i >= 0) return { kind: "node", name: p.slice(0, i), size: p.slice(i + 1) };
    i = p.indexOf(".");
    if (i >= 0) return { kind: "harness", name: p.slice(0, i), size: p.slice(i + 1) };
    return { kind: "bundle", name: p, size: "" };
  }

  // ---- graph description ------------------------------------------------
  function buildNodes(routing) {
    const overrides = (routing && routing.nodes) || {};
    const nodes = {}, order = [];
    function add(name, kind, parent, size) {
      const defaults = parent ? { "*": parent + ":*" } : {};
      const own = overrides[name] || null;
      const pointers = Object.assign({}, defaults);
      if (own) Object.keys(own).forEach(function (sel) {
        if (own[sel] === "") delete pointers[sel]; else pointers[sel] = own[sel];
      });
      nodes[name] = { name: name, kind: kind, size: size || "", parent: parent || "", pointers: pointers, defaults: defaults, overrides: own, edges: [], depth: 0, routes: [], inbound: [] };
      order.push(name);
    }
    GROUPS.forEach(function (g) { add(g, "group"); });
    Object.keys(overrides).filter(function (n) { return !nodes[n] && !ROLES.some(function (r) { return r.name === n; }); })
      .sort().forEach(function (n) { add(n, "user"); });
    ROLES.forEach(function (r) { add(r.name, "role", r.parent, r.size); });
    return { nodes: nodes, order: order };
  }

  function describe(routing, ctx) {
    routing = routing || {};
    const bundlesIn = routing.bundles || {};
    const built = buildNodes(routing), nodes = built.nodes;
    let error = "";
    // edges
    built.order.forEach(function (name) {
      const n = nodes[name];
      ["*"].concat(SIZES).forEach(function (sel) {
        const ptr = n.pointers[sel];
        if (!ptr) return;
        const d = decode(ptr);
        if (d.kind === "node" && !nodes[d.name]) { error = error || "알 수 없는 노드: " + d.name; return; }
        if (d.kind === "bundle" && !bundlesIn[d.name]) { error = error || "알 수 없는 번들: " + d.name; return; }
        if (d.kind === "harness" && HARNESSES.indexOf(d.name) < 0) { error = error || "알 수 없는 하네스: " + d.name; return; }
        n.edges.push({ selector: sel, kind: d.kind, to: d.name, size: d.size, pointer: ptr });
      });
      if (!n.pointers["*"]) n.edges.push({ selector: "*", kind: "caller", to: "", size: "*", pointer: "" });
    });
    // cycles + depth
    const state = {}, stack = [];
    function visit(name) {
      if (state[name] === 2) return nodes[name].depth;
      if (state[name] === 1) {
        const loop = stack.slice(stack.indexOf(name)).concat(name);
        error = error || "순환: " + loop.join(" → ");
        return 0;
      }
      state[name] = 1; stack.push(name);
      let depth = 1;
      nodes[name].edges.forEach(function (e) { if (e.kind === "node") depth = Math.max(depth, 1 + visit(e.to)); });
      stack.pop(); state[name] = 2; nodes[name].depth = depth;
      return depth;
    }
    built.order.forEach(visit);
    const maxDepth = built.order.reduce(function (m, k) { return Math.max(m, nodes[k].depth); }, 1);
    if (maxDepth > MAX_HOPS) error = error || "깊이 " + maxDepth + "이(가) 최대 " + MAX_HOPS + "홉을 넘습니다";
    // inbound
    built.order.forEach(function (name) {
      nodes[name].edges.forEach(function (e) {
        if (e.kind === "node") nodes[e.to].inbound.push({ from: name, selector: e.selector });
      });
    });
    const bundles = Object.keys(bundlesIn).sort().map(function (name) {
      const b = bundlesIn[name], inbound = [];
      built.order.forEach(function (k) {
        nodes[k].edges.forEach(function (e) { if (e.kind === "bundle" && e.to === name) inbound.push({ from: k, selector: e.selector }); });
      });
      Object.keys(routing.bare || {}).forEach(function (s) { if (routing.bare[s] === name) inbound.push({ from: "bare", selector: s }); });
      return { name: name, harness: b.harness, provider: b.provider || "", model: b.model, effort: b.effort || "", inbound: inbound };
    });

    const scope = ctx.scope;
    const bareActive = scope === "project" ? (routing.bare || {}) : {};
    function bindingOf(harness, size) {
      const row = BINDINGS[harness] && BINDINGS[harness][size];
      return row ? { harness: harness, model: row[0], effort: row[1] } : { harness: harness, model: "", effort: "" };
    }
    // terminal for a stored "bare"/pointer string at a given size
    function terminalOf(ptr, size) {
      const d = decode(ptr);
      if (d.kind === "harness") { const s = d.size === "*" ? size : d.size; return { kind: "harness", harness: d.name, size: s, binding: bindingOf(d.name, s) }; }
      if (d.kind === "bundle") { const b = bundlesIn[d.name] || {}; return { kind: "bundle", bundle: d.name, harness: b.harness, size: size, binding: { harness: b.harness, model: b.model, effort: b.effort || "" } }; }
      return { kind: "caller", harness: ctx.harness, size: size, binding: bindingOf(ctx.harness, size) };
    }
    function resolve(name, size) {
      const hops = [], seen = {};
      let cur = name, sz = size;
      for (;;) {
        if (hops.length >= MAX_HOPS) return { size: size, error: "홉 한도(" + MAX_HOPS + ") 초과", hops: hops };
        const key = cur + ":" + sz;
        if (seen[key]) return { size: size, error: "순환: " + key, hops: hops };
        seen[key] = true;
        const node = nodes[cur], ptr = node.pointers[sz] || node.pointers["*"];
        if (!ptr) {
          const bare = bareActive[sz] || bareActive["*"];
          if (bare) {
            hops.push({ from: cur, via: "bare", pointer: "bare:" + sz, to: bare });
            return { size: size, hops: hops, terminal: terminalOf(bare, sz), via: "bare" };
          }
          hops.push({ from: cur, via: "caller", pointer: "", to: ctx.harness + "." + sz });
          return { size: size, hops: hops, terminal: terminalOf("", sz), via: "caller" };
        }
        const d = decode(ptr);
        if (d.kind === "node") {
          hops.push({ from: cur, via: "pointer", pointer: ptr, to: ptr });
          cur = d.name; sz = d.size === "*" ? sz : d.size;
          continue;
        }
        const t = terminalOf(ptr, sz);
        hops.push({ from: cur, via: "pointer", pointer: ptr, to: d.kind === "harness" ? d.name + "." + t.size : d.name });
        return { size: size, hops: hops, terminal: t, via: "pointer" };
      }
    }
    if (!error) built.order.forEach(function (k) {
      nodes[k].routes = SIZES.map(function (s) { const r = resolve(k, s); r.token = k + ":" + SHORT[s]; return r; });
    });
    const bare = scope === "project" ? SIZES.map(function (s) {
      const ptr = (routing.bare || {})[s] || "";
      const eff = ptr || (routing.bare || {})["*"] || "";
      return { size: s, pointer: ptr, effective: eff, terminal: terminalOf(eff, s) };
    }) : [];
    return {
      scope: scope, harness: ctx.harness, harnesses: HARNESSES.slice(), sizes: SIZES.slice(), max_hops: MAX_HOPS,
      revision: ctx.revision, project_override: ctx.projectOverride, inherits: ctx.inherits, error: error,
      routing: clone(routing), nodes: built.order.map(function (k) { return nodes[k]; }), bundles: bundles, bare: bare
    };
  }

  function effective(scope, value) {
    // project scope: a stored value replaces the global one wholesale; none = inherit global.
    if (scope === "project") {
      if (value) return { routing: value, inherits: false };
      return { routing: Object.assign({}, db.global.routing, { bare: undefined }), inherits: true };
    }
    return { routing: value || {}, inherits: false };
  }

  function view(scope, harness, value) {
    const eff = effective(scope, value);
    const v = describe(eff.routing, {
      scope: scope, harness: harness || "agy", inherits: eff.inherits,
      revision: db[scope].revision, projectOverride: !!db.project.routing
    });
    v.stored = clone(value || null); // what is actually stored in this scope (null = nothing, project inherits)
    return v;
  }

  function validateScope(scope, value) {
    if (scope === "global" && value && value.bare && Object.keys(value.bare).length)
      fail("invalid_routing", "agent.tier_routing: \"bare\"는 프로젝트 범위에서만 저장할 수 있습니다.");
    if (value && value.bare) Object.keys(value.bare).forEach(function (s) {
      const d = decode(value.bare[s]);
      if (d.kind === "node") fail("invalid_routing", "bare 선택자 \"" + s + "\"는 노드를 가리킬 수 없습니다.");
    });
  }

  // ---- public surface ---------------------------------------------------
  window.MockTierApi = {
    sim: sim,
    SIZES: SIZES, SHORT: SHORT, HARNESSES: HARNESSES, MAX_HOPS: MAX_HOPS, BINDINGS: BINDINGS,
    getTierRouting: function (req) {
      return reply(function () { const v = view(req.scope, req.harness, db[req.scope].routing); return v; });
    },
    previewTierRouting: function (req) {
      return reply(function () {
        validateScope(req.scope, req.value);
        return view(req.scope, req.harness, req.value);
      });
    },
    // value === null resets the scope (project: inherit global again).
    setTierRouting: function (req) {
      return reply(function () {
        if (sim.failNextSave) { sim.failNextSave = false; fail("config_error", "저장하지 못했습니다: 데몬이 응답하지 않습니다 (목 오류)."); }
        if (sim.staleNextSave || req.revision !== db[req.scope].revision) {
          sim.staleNextSave = false;
          fail("stale_revision", "다른 탭에서 이 그래프가 바뀌었습니다. 최신 그래프를 불러왔으니 다시 시도하세요.");
        }
        validateScope(req.scope, req.value);
        const eff = effective(req.scope, req.value || null);
        const v = describe(eff.routing, { scope: req.scope, harness: "agy", inherits: eff.inherits, revision: req.revision, projectOverride: true });
        if (v.error) fail("invalid_routing", "사용할 수 없음: " + v.error);
        db[req.scope].routing = req.value ? clone(req.value) : (req.scope === "project" ? undefined : {});
        if (req.scope === "project" && !req.value) delete db.project.routing;
        db[req.scope].revision = (req.scope === "global" ? "g-" : "p-") + (parseInt(db[req.scope].revision.slice(2), 10) + 1);
        return { revision: db[req.scope].revision };
      });
    },
    // dev helper for the mock toolbar: simulate another tab changing the graph.
    bumpRevision: function (scope) { db[scope].revision = (scope === "global" ? "g-" : "p-") + (parseInt(db[scope].revision.slice(2), 10) + 1); }
  };
})();
