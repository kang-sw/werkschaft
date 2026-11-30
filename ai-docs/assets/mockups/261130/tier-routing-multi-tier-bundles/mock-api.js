/* mock-api.js — In-memory adapter mirroring /api/config/tier-routing,
   /api/config/tier-routing/preview, /api/config/set, /api/config/reset, and
   /support/choices for the v0.55.0 Multi-Tier Global Bundles feature.

   Key settled rules enforced by this adapter:
   1. Global-only bundle storage: bundles live exclusively in Global config.
      Project scope inherits Global bundles read-only and may only store
      project `nodes` and `bare` pointers.
   2. Multi-tier bundle subset mapping: a multi-tier bundle maps any subset of
      [small, medium, large, xlarge] independently to {harness, provider?, model, effort?}.
   3. Caller default sink rule: any size NOT explicitly configured inside a
      multi-tier bundle always sinks to caller.<requested-size>.
   4. Legacy single-slot bundle compatibility: single-slot bundles resolve all
      requested sizes to one fixed {harness, provider?, model, effort?}.
   5. pi-rpc is always present in the harness catalog & palette. */
(function () {
  "use strict";

  var SIZES = ["small", "medium", "large", "xlarge"];
  var MAX_HOPS = 8;
  var PALETTE_HARNESSES = ["claude", "codex", "agy", "werk", "pi-rpc"];

  var HARNESS_CATALOG = {
    claude: {
      id: "claude",
      label: "Claude",
      efforts: ["", "low", "medium", "high"],
      models: ["haiku", "sonnet", "opus", "claude-sonnet-4-6", "claude-opus-4-6"],
      defaults: {
        small:  { harness: "claude", model: "haiku",  effort: "high" },
        medium: { harness: "claude", model: "sonnet", effort: "medium" },
        large:  { harness: "claude", model: "sonnet", effort: "high" },
        xlarge: { harness: "claude", model: "opus",   effort: "high" }
      }
    },
    codex: {
      id: "codex",
      label: "Codex",
      efforts: ["", "low", "medium", "high", "xhigh"],
      models: ["gpt-5.6-luna", "gpt-6.1-terra", "gpt-6.2-sol", "gpt-5.4"],
      defaults: {
        small:  { harness: "codex", model: "gpt-5.6-luna",  effort: "high" },
        medium: { harness: "codex", model: "gpt-6.1-terra", effort: "high" },
        large:  { harness: "codex", model: "gpt-6.2-sol",   effort: "high" },
        xlarge: { harness: "codex", model: "gpt-6.2-sol",   effort: "xhigh" }
      }
    },
    agy: {
      id: "agy",
      label: "AgY",
      efforts: ["", "low", "medium", "high", "xhigh"],
      models: ["gemini-4-hydrogen", "gemini-4-neon", "claude-opus-4-6-thinking"],
      defaults: {
        small:  { harness: "agy", model: "gemini-4-hydrogen", effort: "medium" },
        medium: { harness: "agy", model: "gemini-4-hydrogen", effort: "high" },
        large:  { harness: "agy", model: "gemini-4-neon",     effort: "high" },
        xlarge: { harness: "agy", model: "gemini-4-neon",     effort: "xhigh" }
      }
    },
    werk: {
      id: "werk",
      label: "Werk",
      providers: ["openrouter", "openai", "anthropic", "local/ollama"],
      efforts: ["", "low", "medium", "high", "xhigh"],
      models: [
        "openrouter openai/gpt-6-luna-pro",
        "openrouter openai/gpt-5.6-luna",
        "openrouter anthropic/claude-sonnet-4.6",
        "openai gpt-6.2-sol",
        "local/ollama qwen3-coder:32b"
      ],
      defaults: {
        small:  { harness: "werk", provider: "openrouter", model: "openai/gpt-5.6-luna",       effort: "medium" },
        medium: { harness: "werk", provider: "openrouter", model: "anthropic/claude-sonnet-4.6", effort: "medium" },
        large:  { harness: "werk", provider: "openrouter", model: "openai/gpt-6-luna-pro",     effort: "high" },
        xlarge: { harness: "werk", provider: "openrouter", model: "openai/gpt-6-luna-pro",     effort: "xhigh" }
      }
    },
    "pi-rpc": {
      id: "pi-rpc",
      label: "Pi",
      efforts: ["", "low", "medium", "high", "xhigh"],
      models: [
        "openai-codex/gpt-5.6-luna",
        "openai-codex/gpt-6.1-terra",
        "anthropic/claude-sonnet-4-6",
        "google/gemini-4-neon"
      ],
      defaults: {
        small:  { harness: "pi-rpc", model: "openai-codex/gpt-5.6-luna",   effort: "medium" },
        medium: { harness: "pi-rpc", model: "openai-codex/gpt-6.1-terra",  effort: "medium" },
        large:  { harness: "pi-rpc", model: "anthropic/claude-sonnet-4-6", effort: "high" },
        xlarge: { harness: "pi-rpc", model: "google/gemini-4-neon",        effort: "high" }
      }
    }
  };

  // Built-in Level-1 role groups and Level-2 playbook role nodes.
  var BUILTIN_GROUPS = ["implement", "explore", "review", "plan", "docs"];
  var BUILTIN_ROLES = [
    { name: "ticket-worker",         size: "large",  defaultPtr: "implement:*" },
    { name: "codebase-explorer",     size: "small",  defaultPtr: "explore:*" },
    { name: "code-reviewer-design",  size: "large",  defaultPtr: "review:*" },
    { name: "architect-planner",     size: "xlarge", defaultPtr: "plan:*" },
    { name: "docs-sync-writer",      size: "small",  defaultPtr: "docs:*" }
  ];

  var SLUG_RE = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
  var RESERVED_TIERS = ["small", "light", "haiku", "medium", "core", "sonnet", "large", "deep", "opus", "xlarge"];

  var state = null;
  var listeners = { call: [] };
  var failMode = false;

  function clone(v) { return v === undefined ? undefined : JSON.parse(JSON.stringify(v)); }

  function initialFixture() {
    return {
      global: {
        revision: "g-v55-04",
        stored: {
          nodes: {
            implement: { "*": "codex.*" },
            explore:   { "*": "cost-saver:*", small: "pi-fast-mix:small" },
            review:    { "*": "opus-max" },
            docs:      { "*": "claude.medium" }
          },
          bundles: {
            "cost-saver": {
              mode: "multi",
              slots: {
                small:  { harness: "claude", model: "haiku",        effort: "low" },
                medium: { harness: "codex",  model: "gpt-5.6-luna", effort: "medium" },
                xlarge: { harness: "agy",    model: "gemini-4-neon", effort: "high" }
              }
            },
            "pi-fast-mix": {
              mode: "multi",
              slots: {
                small: { harness: "pi-rpc", model: "openai-codex/gpt-5.6-luna", effort: "low" },
                large: { harness: "werk", provider: "openrouter", model: "openai/gpt-6-luna-pro", effort: "high" }
              }
            },
            "opus-max": {
              mode: "single",
              harness: "claude",
              model: "opus",
              effort: "high"
            }
          }
        }
      },
      project: {
        revision: "p-v55-02",
        stored: {
          nodes: {
            implement: { "*": "cost-saver:*" },
            explore:   { "*": "pi-fast-mix:*" },
            review:    { "*": "opus-max", large: "pi-fast-mix:large" },
            plan:      { "*": "cost-saver:*", xlarge: "opus-max" }
          },
          bare: {
            small:  "pi-fast-mix:small",
            large:  "cost-saver:large"
          }
        }
      }
    };
  }

  function ensureInit() {
    if (!state) state = initialFixture();
  }

  function emitCall(method, path, payload, status, ok) {
    var entry = {
      id: Date.now() + "-" + Math.random().toString(16).slice(2, 6),
      method: method,
      path: path,
      payload: payload ? clone(payload) : null,
      status: status,
      ok: ok,
      at: new Date().toLocaleTimeString("ko-KR", { hour12: false })
    };
    listeners.call.forEach(function (fn) { try { fn(entry); } catch (_) {} });
  }

  function delay(ms) {
    return new Promise(function (resolve) { setTimeout(resolve, ms); });
  }

  // Decode pointer:
  //   ""                   -> none (caller fallthrough)
  //   "<node>:<size|*>"    -> node or bundle (if bundleName matches!)
  //   "<harness>.<size|*>" -> harness
  //   "<bundle>"           -> bundle (implicit :*)
  function decodePointer(pointer, bundleMap) {
    if (!pointer) return { kind: "none", name: "", size: "*" };
    var colon = pointer.indexOf(":");
    if (colon >= 0) {
      var left = pointer.slice(0, colon);
      var right = pointer.slice(colon + 1) || "*";
      if (bundleMap && Object.prototype.hasOwnProperty.call(bundleMap, left)) {
        return { kind: "bundle", name: left, size: right };
      }
      return { kind: "node", name: left, size: right };
    }
    var dot = pointer.indexOf(".");
    if (dot >= 0) {
      return { kind: "harness", name: pointer.slice(0, dot), size: pointer.slice(dot + 1) || "*" };
    }
    if (bundleMap && Object.prototype.hasOwnProperty.call(bundleMap, pointer)) {
      return { kind: "bundle", name: pointer, size: "*" };
    }
    return { kind: "bundle", name: pointer, size: "*" };
  }

  function encodePointer(target) {
    if (!target || target.kind === "none" || target.kind === "inherit") return "";
    if (target.kind === "harness") return target.name + "." + (target.size || "*");
    if (target.kind === "node") return target.name + ":" + (target.size || "*");
    if (target.kind === "bundle") {
      var sz = target.size || "*";
      return sz === "*" ? target.name + ":*" : target.name + ":" + sz;
    }
    return "";
  }

  function normalizeBundle(raw) {
    if (!raw || typeof raw !== "object") return { mode: "multi", slots: {} };
    if (raw.mode === "single" || (!raw.slots && raw.harness)) {
      return {
        mode: "single",
        harness: raw.harness || "claude",
        provider: raw.harness === "werk" ? (raw.provider || "") : "",
        model: raw.model || "",
        effort: raw.effort || ""
      };
    }
    var slots = {};
    var rawSlots = raw.slots || {};
    SIZES.forEach(function (sz) {
      var s = rawSlots[sz];
      if (s && s.harness && s.model) {
        var entry = { harness: s.harness, model: s.model };
        if (s.harness === "werk" && s.provider) entry.provider = s.provider;
        if (s.effort) entry.effort = s.effort;
        slots[sz] = entry;
      }
    });
    return { mode: "multi", slots: slots };
  }

  function effectiveGraph(scope, overrideValue) {
    ensureInit();
    var gStored = (scope === "global" && overrideValue !== undefined)
      ? (overrideValue || {})
      : (state.global.stored || {});
    var globalBundles = {};
    Object.keys(gStored.bundles || {}).forEach(function (name) {
      globalBundles[name] = normalizeBundle(gStored.bundles[name]);
    });

    var projStored = (scope === "project" && overrideValue !== undefined)
      ? (overrideValue || {})
      : (state.project.stored || {});

    var isProject = scope === "project";
    var hasProjectOverride = isProject && overrideValue !== undefined
      ? Boolean(overrideValue && (Object.keys(overrideValue.nodes || {}).length || Object.keys(overrideValue.bare || {}).length))
      : Boolean(state.project.stored && (Object.keys(state.project.stored.nodes || {}).length || Object.keys(state.project.stored.bare || {}).length));

    var activeSource = isProject
      ? (hasProjectOverride ? projStored : gStored)
      : gStored;

    return {
      scope: scope,
      inherits: isProject && !hasProjectOverride,
      bundles: globalBundles,
      nodes: clone(activeSource.nodes || {}),
      bare: isProject ? clone((projStored && projStored.bare) || {}) : {}
    };
  }

  function harnessBinding(harnessId, size) {
    var h = HARNESS_CATALOG[harnessId] || HARNESS_CATALOG.codex;
    var def = (h.defaults && h.defaults[size]) || { harness: harnessId, model: "default", effort: "" };
    return clone(def);
  }

  function resolveBundleSize(bundleName, bundle, reqSize, callerHarness, hops) {
    var targetSize = reqSize || "large";
    if (!bundle) {
      return {
        token: bundleName + ":" + targetSize,
        size: targetSize,
        error: "알 수 없는 번들 \"" + bundleName + "\"",
        hops: hops
      };
    }
    if (bundle.mode === "single") {
      hops.push({
        from: bundleName + ":" + targetSize,
        to: bundleName + " (단일)",
        via: "bundle_single"
      });
      return {
        token: bundleName + ":" + targetSize,
        size: targetSize,
        bundle: bundleName,
        bundleMode: "single",
        resolutionSource: "bundle_single",
        harness: bundle.harness,
        provider: bundle.provider || "",
        model: bundle.model,
        effort: bundle.effort || "",
        hops: hops
      };
    }
    var slot = bundle.slots && bundle.slots[targetSize];
    if (slot) {
      hops.push({
        from: bundleName + ":" + targetSize,
        to: slot.harness + "." + targetSize,
        via: "bundle_slot"
      });
      return {
        token: bundleName + ":" + targetSize,
        size: targetSize,
        bundle: bundleName,
        bundleMode: "multi",
        slotSize: targetSize,
        resolutionSource: "bundle_slot",
        harness: slot.harness,
        provider: slot.provider || "",
        model: slot.model,
        effort: slot.effort || "",
        hops: hops
      };
    }
    // Settled Default Sink Rule: unset size inside a multi-tier bundle ALWAYS sinks to caller.<requested-size>.
    var callerBound = harnessBinding(callerHarness, targetSize);
    hops.push({
      from: bundleName + ":" + targetSize,
      to: "caller." + targetSize + " (" + callerHarness + ")",
      via: "caller_sink"
    });
    return {
      token: bundleName + ":" + targetSize,
      size: targetSize,
      bundle: bundleName,
      bundleMode: "multi",
      slotSize: targetSize,
      resolutionSource: "caller_sink",
      caller_fallthrough: true,
      harness: callerBound.harness,
      provider: callerBound.provider || "",
      model: callerBound.model,
      effort: callerBound.effort || "",
      hops: hops
    };
  }

  function buildView(scope, callerHarness, overrideValue) {
    ensureInit();
    var caller = HARNESS_CATALOG[callerHarness] ? callerHarness : "codex";
    var eff = effectiveGraph(scope, overrideValue);
    var bundlesMap = eff.bundles;
    var rawNodes = eff.nodes || {};
    var bareMap = eff.bare || {};

    // Build node definitions map
    var nodeMap = {};
    var nodeOrder = [];

    function addNodeDef(def) {
      nodeMap[def.name] = def;
      nodeOrder.push(def.name);
    }

    BUILTIN_GROUPS.forEach(function (name) {
      var own = rawNodes[name] ? clone(rawNodes[name]) : {};
      addNodeDef({
        name: name,
        kind: "group",
        size: "",
        defaults: {},
        overrides: own,
        pointers: clone(own)
      });
    });

    Object.keys(rawNodes).sort().forEach(function (name) {
      if (BUILTIN_GROUPS.indexOf(name) >= 0) return;
      if (BUILTIN_ROLES.some(function (r) { return r.name === name; })) return;
      var own = clone(rawNodes[name] || {});
      addNodeDef({
        name: name,
        kind: "user",
        size: "",
        defaults: {},
        overrides: clone(own),
        pointers: clone(own)
      });
    });

    BUILTIN_ROLES.forEach(function (role) {
      var own = rawNodes[role.name] ? clone(rawNodes[role.name]) : {};
      var ptrs = Object.assign({ "*": role.defaultPtr }, own);
      addNodeDef({
        name: role.name,
        kind: "role",
        size: role.size,
        defaults: { "*": role.defaultPtr },
        overrides: own,
        pointers: ptrs
      });
    });

    // Build edges + inbound references
    var inboundMap = {};
    nodeOrder.forEach(function (n) { inboundMap[n] = []; });
    var bundleInbound = {};
    Object.keys(bundlesMap).forEach(function (b) { bundleInbound[b] = []; });

    nodeOrder.forEach(function (name) {
      var node = nodeMap[name];
      var edges = [];
      var selectors = ["*"].concat(SIZES);
      selectors.forEach(function (sel) {
        if (sel !== "*" && !Object.prototype.hasOwnProperty.call(node.pointers, sel)) return;
        var ptr = node.pointers[sel] || "";
        if (!ptr) {
          if (sel === "*") {
            edges.push({ selector: "*", target: "", kind: "caller", to: "caller", size: "*" });
          } else {
            edges.push({ selector: sel, target: "", kind: "caller", to: "caller", size: sel });
          }
          return;
        }
        var d = decodePointer(ptr, bundlesMap);
        if (d.kind === "node") {
          edges.push({ selector: sel, target: ptr, kind: "node", to: d.name, size: d.size });
          if (inboundMap[d.name]) inboundMap[d.name].push(name + " " + sel);
        } else if (d.kind === "harness") {
          edges.push({ selector: sel, target: ptr, kind: "harness", to: d.name, size: d.size });
        } else if (d.kind === "bundle") {
          var normPtr = d.size === "*" ? d.name + ":*" : d.name + ":" + d.size;
          edges.push({ selector: sel, target: normPtr, kind: "bundle", to: d.name, size: d.size });
          if (bundleInbound[d.name]) bundleInbound[d.name].push(name + " " + sel);
        }
      });
      node.edges = edges;
    });

    // Check bare inbound references (project scope only)
    SIZES.forEach(function (sz) {
      var ptr = bareMap[sz];
      if (!ptr) return;
      var d = decodePointer(ptr, bundlesMap);
      if (d.kind === "bundle" && bundleInbound[d.name]) {
        bundleInbound[d.name].push("bare " + sz);
      }
    });

    // Also inspect project inbound references when viewing global bundles (for safe deletion warning)
    var globalExtraInbound = {};
    if (scope === "global" && state.project.stored && state.project.stored.nodes) {
      Object.keys(state.project.stored.nodes).forEach(function (nName) {
        var ptrs = state.project.stored.nodes[nName] || {};
        Object.keys(ptrs).forEach(function (sel) {
          var d = decodePointer(ptrs[sel], bundlesMap);
          if (d.kind === "bundle") {
            globalExtraInbound[d.name] = globalExtraInbound[d.name] || [];
            globalExtraInbound[d.name].push("project:" + nName + " " + sel);
          }
        });
      });
      Object.keys((state.project.stored && state.project.stored.bare) || {}).forEach(function (sz) {
        var d = decodePointer(state.project.stored.bare[sz], bundlesMap);
        if (d.kind === "bundle") {
          globalExtraInbound[d.name] = globalExtraInbound[d.name] || [];
          globalExtraInbound[d.name].push("project:bare " + sz);
        }
      });
    }

    // Compute DAG depth & detect errors
    var graphError = "";
    var depthMemo = {};
    function computeDepth(name, stack) {
      if (stack.indexOf(name) >= 0) {
        graphError = "순환 참조 감지: " + stack.concat([name]).join(" → ");
        return 1;
      }
      if (depthMemo[name] !== undefined) return depthMemo[name];
      var node = nodeMap[name];
      if (!node) return 1;
      var maxChild = 0;
      node.edges.forEach(function (e) {
        if (e.kind === "node") {
          if (!nodeMap[e.to]) {
            graphError = "알 수 없는 노드 \"" + e.to + "\"";
          } else {
            maxChild = Math.max(maxChild, computeDepth(e.to, stack.concat([name])));
          }
        } else if (e.kind === "bundle" && !bundlesMap[e.to]) {
          graphError = "알 수 없는 번들 \"" + e.to + "\"";
        }
      });
      var d = 1 + maxChild;
      if (d > MAX_HOPS) graphError = "최대 홉(" + MAX_HOPS + ") 초과";
      depthMemo[name] = d;
      return d;
    }
    nodeOrder.forEach(function (n) { computeDepth(n, []); });

    // Resolve route for a node + requested size
    function resolveNodeRoute(startNode, reqSize) {
      var curName = startNode;
      var curSize = reqSize;
      var hops = [];
      var seen = {};
      for (var step = 0; step < MAX_HOPS; step++) {
        var stateKey = curName + ":" + curSize;
        if (seen[stateKey]) {
          return { token: startNode + ":" + reqSize, size: reqSize, error: "순환 참조", hops: hops };
        }
        seen[stateKey] = true;
        var node = nodeMap[curName];
        if (!node) {
          return { token: startNode + ":" + reqSize, size: reqSize, error: "알 수 없는 노드: " + curName, hops: hops };
        }
        var ptr = Object.prototype.hasOwnProperty.call(node.pointers, curSize)
          ? node.pointers[curSize]
          : (node.pointers["*"] || "");
        if (!ptr) {
          // Check bare in project scope before caller fallthrough
          if (scope === "project" && bareMap[curSize]) {
            var barePtr = bareMap[curSize];
            var bd = decodePointer(barePtr, bundlesMap);
            hops.push({ from: stateKey, to: "bare." + curSize, via: "fallthrough" });
            if (bd.kind === "harness") {
              var bSize = bd.size === "*" ? curSize : bd.size;
              var bound = harnessBinding(bd.name, bSize);
              hops.push({ from: "bare." + curSize, to: bd.name + "." + bSize, via: "bare" });
              return {
                token: startNode + ":" + reqSize,
                size: reqSize,
                resolutionSource: "bare_harness",
                harness: bound.harness,
                provider: bound.provider || "",
                model: bound.model,
                effort: bound.effort || "",
                hops: hops
              };
            }
            if (bd.kind === "bundle") {
              var bTargetSize = bd.size === "*" ? curSize : bd.size;
              var r = resolveBundleSize(bd.name, bundlesMap[bd.name], bTargetSize, caller, hops);
              r.token = startNode + ":" + reqSize;
              return r;
            }
          }
          var callerBound = harnessBinding(caller, curSize);
          hops.push({ from: stateKey, to: "caller." + curSize + " (" + caller + ")", via: "caller" });
          return {
            token: startNode + ":" + reqSize,
            size: reqSize,
            resolutionSource: "caller_fallthrough",
            caller_fallthrough: true,
            harness: callerBound.harness,
            provider: callerBound.provider || "",
            model: callerBound.model,
            effort: callerBound.effort || "",
            hops: hops
          };
        }

        var d = decodePointer(ptr, bundlesMap);
        var nextSize = d.size === "*" ? curSize : d.size;
        if (d.kind === "node") {
          hops.push({ from: stateKey, to: d.name + ":" + nextSize, via: "pointer" });
          curName = d.name;
          curSize = nextSize;
          continue;
        }
        if (d.kind === "harness") {
          var boundH = harnessBinding(d.name, nextSize);
          hops.push({ from: stateKey, to: d.name + "." + nextSize, via: "harness" });
          return {
            token: startNode + ":" + reqSize,
            size: reqSize,
            resolutionSource: "harness",
            harness: boundH.harness,
            provider: boundH.provider || "",
            model: boundH.model,
            effort: boundH.effort || "",
            hops: hops
          };
        }
        if (d.kind === "bundle") {
          var resB = resolveBundleSize(d.name, bundlesMap[d.name], nextSize, caller, hops);
          resB.token = startNode + ":" + reqSize;
          return resB;
        }
      }
      return { token: startNode + ":" + reqSize, size: reqSize, error: "최대 홉 초과", hops: hops };
    }

    var nodes = nodeOrder.map(function (name) {
      var n = nodeMap[name];
      var routes = SIZES.map(function (sz) { return resolveNodeRoute(name, sz); });
      return {
        name: n.name,
        kind: n.kind,
        size: n.size,
        depth: depthMemo[name] || 1,
        defaults: n.defaults,
        overrides: n.overrides,
        pointers: n.pointers,
        edges: n.edges,
        inbound: inboundMap[name] || [],
        routes: routes
      };
    });

    var bundles = Object.keys(bundlesMap).sort().map(function (name) {
      var b = bundlesMap[name];
      var routes = SIZES.map(function (sz) {
        return resolveBundleSize(name, b, sz, caller, []);
      });
      var combinedInbound = (bundleInbound[name] || []).concat(globalExtraInbound[name] || []);
      return {
        name: name,
        mode: b.mode,
        harness: b.harness || "",
        provider: b.provider || "",
        model: b.model || "",
        effort: b.effort || "",
        slots: clone(b.slots || {}),
        inbound: bundleInbound[name] || [],
        allInbound: combinedInbound,
        routes: routes,
        route: routes[2] // large representative
      };
    });

    var bare = SIZES.map(function (sz) {
      var ptr = bareMap[sz] || "";
      var route;
      if (!ptr) {
        var cBound = harnessBinding(caller, sz);
        route = {
          token: sz,
          size: sz,
          resolutionSource: "caller_fallthrough",
          caller_fallthrough: true,
          harness: cBound.harness,
          provider: cBound.provider || "",
          model: cBound.model,
          effort: cBound.effort || "",
          hops: [{ from: sz, to: "caller." + sz + " (" + caller + ")", via: "caller" }]
        };
      } else {
        var d = decodePointer(ptr, bundlesMap);
        if (d.kind === "harness") {
          var nextSz = d.size === "*" ? sz : d.size;
          var hBound = harnessBinding(d.name, nextSz);
          route = {
            token: sz,
            size: sz,
            resolutionSource: "harness",
            harness: hBound.harness,
            provider: hBound.provider || "",
            model: hBound.model,
            effort: hBound.effort || "",
            hops: [{ from: sz, to: d.name + "." + nextSz, via: "harness" }]
          };
        } else if (d.kind === "bundle") {
          var bSz = d.size === "*" ? sz : d.size;
          route = resolveBundleSize(d.name, bundlesMap[d.name], bSz, caller, []);
          route.token = sz;
        } else {
          route = { token: sz, size: sz, error: "잘못된 포인터", hops: [] };
        }
      }
      return {
        size: sz,
        pointer: ptr,
        effective: ptr || (caller + "." + sz),
        route: route
      };
    });

    return {
      scope: scope,
      harness: caller,
      harnesses: PALETTE_HARNESSES.slice(),
      max_hops: MAX_HOPS,
      inherits: eff.inherits,
      revision: state[scope].revision,
      stored: clone(state[scope].stored),
      nodes: nodes,
      bundles: bundles,
      bare: bare,
      error: graphError
    };
  }

  // Validate global-only bundle rules & slug rules before saving
  function validateRoutingValue(scope, value) {
    if (!value) return "";
    if (scope === "project" && value.bundles && Object.keys(value.bundles).length > 0) {
      return "번들은 전역(Global) 범위에서만 저장할 수 있습니다. 프로젝트 범위에서는 전역 번들을 읽기 전용으로 상속합니다.";
    }
    if (scope === "global" && value.bare && Object.keys(value.bare).length > 0) {
      return "기본 크기(bare) 설정은 프로젝트 범위에서만 저장할 수 있습니다.";
    }
    var bundles = value.bundles || {};
    var bNames = Object.keys(bundles);
    for (var i = 0; i < bNames.length; i++) {
      var bn = bNames[i];
      if (!SLUG_RE.test(bn)) return "번들 이름 \"" + bn + "\" 형식이 올바르지 않습니다 (소문자·숫자·하이픈).";
      if (RESERVED_TIERS.indexOf(bn) >= 0) return "\"" + bn + "\"은(는) 예약된 크기 이름입니다.";
      if (BUILTIN_GROUPS.indexOf(bn) >= 0) return "\"" + bn + "\"은(는) 기본 그룹 이름입니다.";
      var b = bundles[bn];
      if (b.mode === "single") {
        if (!b.model || !String(b.model).trim()) return "단일 슬롯 번들 \"" + bn + "\"에 모델이 필요합니다.";
      } else if (b.mode === "multi") {
        var slots = b.slots || {};
        var slotKeys = Object.keys(slots);
        for (var j = 0; j < slotKeys.length; j++) {
          var sk = slotKeys[j];
          if (SIZES.indexOf(sk) < 0) return "알 수 없는 슬롯 크기: " + sk;
          if (!slots[sk] || !slots[sk].model || !String(slots[sk].model).trim()) {
            return "번들 \"" + bn + "\"의 " + sk + " 슬롯에 모델이 필요합니다.";
          }
        }
      }
    }
    return "";
  }

  function nextRev(scope) {
    var cur = state[scope].revision || (scope === "global" ? "g-v55-00" : "p-v55-00");
    var m = /^(.*?)(\d+)$/.exec(cur);
    if (!m) return cur + "-1";
    var n = String(Number(m[2]) + 1).padStart(m[2].length, "0");
    return m[1] + n;
  }

  // Public API
  var MockTierApi = {
    SIZES: SIZES,
    PALETTE_HARNESSES: PALETTE_HARNESSES,
    HARNESS_CATALOG: HARNESS_CATALOG,
    decodePointer: decodePointer,
    encodePointer: encodePointer,
    normalizeBundle: normalizeBundle,
    harnessBinding: harnessBinding,
    setFailMode: function (on) { failMode = Boolean(on); },
    getFailMode: function () { return failMode; },
    on: function (event, fn) {
      if (listeners[event]) listeners[event].push(fn);
    },
    resetDemo: function () {
      state = initialFixture();
      emitCall("POST", "/mock/reset-demo", null, 200, true);
    },
    getChoices: async function () {
      await delay(40);
      return { ok: true, status: 200, json: { harnesses: clone(HARNESS_CATALOG) } };
    },
    getTierRouting: async function (opts) {
      var scope = (opts && opts.scope === "project") ? "project" : "global";
      var harness = (opts && opts.harness) || "codex";
      await delay(80);
      if (failMode) {
        var err = { code: "config_error", message: "시뮬레이션 오류: 설정 서버 응답 지연(503)" };
        emitCall("GET", "/api/config/tier-routing?scope=" + scope + "&harness=" + harness, null, 503, false);
        return { ok: false, status: 503, error: err };
      }
      var view = buildView(scope, harness, undefined);
      emitCall("GET", "/api/config/tier-routing?scope=" + scope + "&harness=" + harness, null, 200, true);
      return { ok: true, status: 200, json: view };
    },
    previewTierRouting: async function (opts) {
      var scope = (opts && opts.scope === "project") ? "project" : "global";
      var harness = (opts && opts.harness) || "codex";
      var value = opts ? opts.value : null;
      await delay(45);
      if (failMode) {
        var err = { code: "config_error", message: "시뮬레이션 오류: 미리보기 검증 실패(503)" };
        emitCall("POST", "/api/config/tier-routing/preview", { scope: scope, harness: harness }, 503, false);
        return { ok: false, status: 503, error: err };
      }
      var valErr = validateRoutingValue(scope, value);
      if (valErr) {
        emitCall("POST", "/api/config/tier-routing/preview", { scope: scope, value: value }, 400, false);
        return { ok: false, status: 400, error: { code: "invalid_request", message: valErr } };
      }
      var view = buildView(scope, harness, value);
      emitCall("POST", "/api/config/tier-routing/preview", { scope: scope, harness: harness }, 200, true);
      return { ok: true, status: 200, json: view };
    },
    saveTierRouting: async function (opts) {
      ensureInit();
      var scope = (opts && opts.scope === "project") ? "project" : "global";
      var value = opts ? opts.value : null;
      await delay(140);
      if (failMode) {
        var err = { code: "config_error", message: "시뮬레이션 오류: 저장 요청 실패(503)" };
        emitCall("POST", "/api/config/set", { scope: scope, key: "agent.tier_routing" }, 503, false);
        return { ok: false, status: 503, error: err };
      }
      var valErr = validateRoutingValue(scope, value);
      if (valErr) {
        emitCall("POST", "/api/config/set", { scope: scope, key: "agent.tier_routing" }, 400, false);
        return { ok: false, status: 400, error: { code: "invalid_request", message: valErr } };
      }
      // Enforce project-scope strips bundles just in case
      var cleanValue = value ? clone(value) : null;
      if (cleanValue && scope === "project") delete cleanValue.bundles;
      // If a bundle was renamed in global, callers may pass updated project references too, handled cleanly by UI/host
      state[scope].stored = cleanValue;
      state[scope].revision = nextRev(scope);
      var path = cleanValue === null ? "/api/config/reset" : "/api/config/set";
      emitCall("POST", path, { scope: scope, key: "agent.tier_routing", revision: state[scope].revision }, 200, true);
      return { ok: true, status: 200, json: { revision: state[scope].revision, stored: clone(cleanValue) } };
    },
    renameBundleReferences: async function (oldName, newName) {
      ensureInit();
      // When a global bundle is renamed, update project stored pointers that point to oldName so project overrides stay consistent.
      var pStored = state.project.stored;
      if (!pStored) return { ok: true, updatedProjectRefs: 0 };
      var count = 0;
      function rewrite(ptr) {
        if (!ptr) return ptr;
        if (ptr === oldName) { count++; return newName + ":*"; }
        if (ptr.indexOf(oldName + ":") === 0) { count++; return newName + ptr.slice(oldName.length); }
        return ptr;
      }
      Object.keys(pStored.nodes || {}).forEach(function (n) {
        Object.keys(pStored.nodes[n]).forEach(function (sel) {
          pStored.nodes[n][sel] = rewrite(pStored.nodes[n][sel]);
        });
      });
      Object.keys(pStored.bare || {}).forEach(function (sz) {
        pStored.bare[sz] = rewrite(pStored.bare[sz]);
      });
      if (count > 0) state.project.revision = nextRev("project");
      return { ok: true, updatedProjectRefs: count };
    }
  };

  window.MockTierApi = MockTierApi;
})();
